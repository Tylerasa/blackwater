package main

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Tylerasa/blackwater/internal/corpus"
	"github.com/Tylerasa/blackwater/internal/fingerprint"
	"github.com/Tylerasa/blackwater/internal/pipeline"
	"github.com/Tylerasa/blackwater/internal/spec"
	ledgerstore "github.com/Tylerasa/blackwater/internal/store"
)

func TestCollectCandidatesRefit(t *testing.T) {
	q := "Payment made for GHS 5.00 to JOHN DOE. Reference: Q. Transaction ID: 50000000001."
	w := "Payment made for GHS 7.50 to JANE DOE. Reference: W. Transaction ID: 50000000002."
	unseen := "GHS 50.00 Debited from ac ***0000 on 29-OCT-26."
	fp, _ := fingerprint.Fingerprint("MobileMoney", q)
	if fpW, _ := fingerprint.Fingerprint("MobileMoney", w); fpW != fp {
		t.Fatal("setup: both references should share a fingerprint")
	}
	store := spec.NewStore()
	store.Put(spec.Spec{ // hard-codes the reference, so it fits q but not w
		Fingerprint: fp, Sender: "MobileMoney", Direction: spec.DirectionDebit, Version: 1,
		Pattern: `^Payment made for GHS (?P<amount>[0-9.]+) to (?P<counterparty>.+?)\. Reference: Q\. Transaction ID: (?P<reference>\d+)\.$`,
		Fields: map[string]spec.Field{
			"amount": {Kind: spec.KindAmount}, "counterparty": {Kind: spec.KindCounterparty}, "reference": {Kind: spec.KindReference},
		},
	})
	records := func() *corpus.Iterator {
		return corpus.FromRecords([]corpus.Record{
			{Sender: "MobileMoney", Body: q}, {Sender: "MobileMoney", Body: q},
			{Sender: "MobileMoney", Body: w}, {Sender: "ECOBANK", Body: unseen},
			{Sender: "MobileMoney", Body: "Your one-time code is 482913. Do not share it."},
		})
	}

	got, st, err := collectCandidates(records(), store, collectOpts{refit: true})
	if err != nil {
		t.Fatal(err)
	}
	if st.total != 5 || st.misfits != 0 || st.noAmount != 1 || len(got) != 2 {
		t.Fatalf("stats %+v, candidates %d; want 5 read, 0 misfits, 1 without amount, 2 candidates", st, len(got))
	}
	var refit candidate
	for _, c := range got {
		if c.refit {
			refit = c
		}
	}
	if refit.hash != fp || refit.sample != w || refit.count != 1 || refit.total != 3 {
		t.Errorf("refit candidate should lead with the failing message: %+v", refit)
	}
	if len(refit.others) == 0 || refit.others[len(refit.others)-1] != q {
		t.Errorf("refit should also check a message the old spec fits, to avoid regressions: %q", refit.others)
	}

	if got, _, _ := collectCandidates(records(), store, collectOpts{refit: true, refitOnly: true}); len(got) != 1 || !got[0].refit {
		t.Errorf("--refit-only should return just the refit: %+v", got)
	}
	got, st, _ = collectCandidates(records(), store, collectOpts{})
	if len(got) != 1 || got[0].refit || st.misfits != 1 {
		t.Errorf("without refit: want only the unseen fingerprint and 1 misfit counted, got %d candidates, %d misfits", len(got), st.misfits)
	}
}

func TestReusableFindsAFittingSpec(t *testing.T) {
	broad := spec.Spec{
		Fingerprint: "broad", Sender: "ECOBANK", Direction: spec.DirectionCredit, Version: 1,
		Pattern: `^GHS (?P<amount>[0-9.,]+) Credited to ac \*\*\*\d+ .*? on (?P<date>\S+)\.`,
		Fields:  map[string]spec.Field{"amount": {Kind: spec.KindAmount}, "date": {Kind: spec.KindDate}},
	}
	promo := spec.Spec{ // fits anything; must never be borrowed
		Fingerprint: "promo", Sender: "ECOBANK", Direction: spec.DirectionInfo, Version: 1,
		Pattern: `(?P<all>.+)`, Fields: map[string]spec.Field{"all": {Kind: spec.KindOther}},
	}
	store := spec.NewStore()
	store.Put(broad)
	store.Put(promo)
	r := newReusable(store)

	cousin := candidate{hash: "new", sender: "Ecobank", // sender case differs on purpose
		sample: "GHS 20.00 Credited to ac ***0000 REF:AB1234 b/o JOHN DOE PARTNER on 01-NOV-26.",
		others: []string{"GHS 5.50 Credited to ac ***0000 REF:CD5678 b/o JANE DOE-FIDEL on 02-NOV-26."}}
	if sp, ok := r.find(cousin); !ok || sp.Fingerprint != "broad" {
		t.Errorf("a cousin shape the broad spec fits should reuse it, got %v %v", sp.Fingerprint, ok)
	}
	debit := candidate{hash: "new2", sender: "ECOBANK", sample: "GHS 20.00 Debited from ac ***0000 on 01-NOV-26."}
	if _, ok := r.find(debit); ok {
		t.Error("nothing but the info spec fits a debit, and info specs must not be reused")
	}
	other := cousin
	other.sender = "MobileMoney"
	if _, ok := r.find(other); ok {
		t.Error("specs are only reused within the same sender")
	}
}

// A spec reads a message only if ingest could store the result: matching
// isn't enough when a captured value can't be normalised.
func TestReadsNeedsValuesThatCanBeStored(t *testing.T) {
	sp := spec.Spec{
		Fingerprint: "fp", Sender: "Fidelity", Direction: spec.DirectionCredit, Version: 1,
		Pattern: `^Credit Alert, Amount: GHS(?P<amount>-?[0-9.]+)\.$`,
		Fields:  map[string]spec.Field{"amount": {Kind: spec.KindAmount}},
	}
	if err := reads(sp, "Credit Alert, Amount: GHS13.80."); err != nil {
		t.Errorf("plain credit: %v", err)
	}
	neg := "Credit Alert, Amount: GHS-13.80."
	if spec.Validate(sp, neg) != nil {
		t.Fatal("setup: the pattern should match the negative amount")
	}
	if reads(sp, neg) == nil {
		t.Error("a negative credit matches but can't be stored; reads should say so")
	}
	sp.Direction = spec.DirectionInfo
	if err := reads(sp, neg); err != nil {
		t.Errorf("info specs are never stored, so only the match counts: %v", err)
	}
}

// generate --db refits a cached spec that fails on a queued message, and
// checks the replacement against messages the ledger already stored under
// that fingerprint, which the queue doesn't hold.
func TestGenerateDBRefitsQueuedMessagesWithATemplate(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "ledger.db")
	q1 := "Payment made for GHS 5.00 to JOHN DOE. Reference: Q. Transaction ID: 50000000001."
	q2 := "Payment made for GHS 6.00 to JOHN DOE. Reference: Q. Transaction ID: 50000000003."
	w := "Payment made for GHS 7.50 to JANE DOE. Reference: W. Transaction ID: 50000000002."
	fp, _ := fingerprint.Fingerprint("MobileMoney", q1)
	specs := spec.NewStore()
	specs.Put(spec.Spec{ // hard-codes the reference, so it reads q1 and q2 but not w
		Fingerprint: fp, Sender: "MobileMoney", Direction: spec.DirectionDebit, Version: 1,
		Pattern: `^Payment made for GHS (?P<amount>[0-9.]+) to (?P<counterparty>.+?)\. Reference: Q\. Transaction ID: (?P<reference>\d+)\.$`,
		Fields: map[string]spec.Field{
			"amount": {Kind: spec.KindAmount}, "counterparty": {Kind: spec.KindCounterparty}, "reference": {Kind: spec.KindReference},
		},
	})
	db, err := ledgerstore.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	for body, want := range map[string]pipeline.Outcome{q1: pipeline.OutcomeInserted, q2: pipeline.OutcomeInserted, w: pipeline.OutcomeExecuteFailed} {
		if res := pipeline.IngestOne(ctx, specs, db, "MobileMoney", body, "2026-11-30T10:00:00Z"); res.Outcome != want {
			t.Fatalf("setup %q: got %v, want %v", body[:30], res.Outcome, want)
		}
	}
	db.Close()

	it, stored, err := openGenerateSource(ctx, generateOpts{dbPath: dbPath})
	if err != nil {
		t.Fatal(err)
	}
	got, _, err := collectCandidates(it, specs, collectOpts{refit: true, stored: stored})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || !got[0].refit || got[0].sample != w || got[0].count != 1 || got[0].total != 3 {
		t.Fatalf("want one refit led by the queued message, 1 of 3 messages failing; got %+v", got)
	}
	for _, body := range []string{q1, q2} {
		if !slices.Contains(got[0].others, body) {
			t.Errorf("the refit should also be checked against stored message %q", body[:30])
		}
	}
}
