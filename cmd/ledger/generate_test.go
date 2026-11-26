package main

import (
	"testing"

	"github.com/Tylerasa/blackwater/internal/corpus"
	"github.com/Tylerasa/blackwater/internal/fingerprint"
	"github.com/Tylerasa/blackwater/internal/spec"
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
		})
	}

	got, total, misfits, err := collectCandidates(records(), store, collectOpts{refit: true})
	if err != nil {
		t.Fatal(err)
	}
	if total != 4 || misfits != 0 || len(got) != 2 {
		t.Fatalf("total %d, misfits %d, candidates %d; want 4, 0, 2", total, misfits, len(got))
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

	if got, _, _, _ := collectCandidates(records(), store, collectOpts{refit: true, refitOnly: true}); len(got) != 1 || !got[0].refit {
		t.Errorf("--refit-only should return just the refit: %+v", got)
	}
	got, _, misfits, _ = collectCandidates(records(), store, collectOpts{})
	if len(got) != 1 || got[0].refit || misfits != 1 {
		t.Errorf("without refit: want only the unseen fingerprint and 1 misfit counted, got %d candidates, %d misfits", len(got), misfits)
	}
}
