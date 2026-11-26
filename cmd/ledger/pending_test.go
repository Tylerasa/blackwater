package main

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Tylerasa/blackwater/internal/pipeline"
	"github.com/Tylerasa/blackwater/internal/spec"
	"github.com/Tylerasa/blackwater/internal/store"
)

// The round trip a phone-shared message takes when no spec knows its
// shape yet: serve queues it, generate --db finds it, a spec gets cached,
// ingest --pending stores it and empties the queue.
func TestPendingQueueRoundTrip(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "ledger.db")
	templatesPath := filepath.Join(dir, "templates.json")
	const sender = "MobileMoney"
	const body = "Payment for GHS3.00 to JOHN DOE. Transaction Id: 50000000001."

	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	res := pipeline.IngestOne(ctx, spec.NewStore(), db, sender, body, "2025-02-09T09:57:48Z")
	db.Close()
	if res.Outcome != pipeline.OutcomeUnmatched {
		t.Fatalf("setup: got %v, want unmatched", res.Outcome)
	}

	// generate --db sees the queued message as a candidate.
	it, err := openGenerateSource(ctx, generateOpts{dbPath: dbPath})
	if err != nil {
		t.Fatal(err)
	}
	candidates, _, _, err := collectCandidates(it, spec.NewStore(), collectOpts{})
	if err != nil {
		t.Fatal(err)
	}
	if len(candidates) != 1 || candidates[0].sample != body {
		t.Fatalf("candidates: got %+v, want the queued message", candidates)
	}

	// Stand in for the LLM: cache a spec for that fingerprint.
	specs := spec.NewStore()
	specs.Put(spec.Spec{
		Fingerprint: candidates[0].hash,
		Sender:      sender,
		Direction:   spec.DirectionDebit,
		Pattern:     `^Payment for GHS(?P<amount>[0-9.]+) to (?P<counterparty>.+?)\. Transaction Id: (?P<reference>\d+)\.$`,
		Fields: map[string]spec.Field{
			"amount":       {Kind: spec.KindAmount},
			"counterparty": {Kind: spec.KindCounterparty},
			"reference":    {Kind: spec.KindReference},
		},
		Version: 1,
	})
	if err := specs.Save(templatesPath); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	if err := runIngest(ctx, &out, ingestOpts{templates: templatesPath, dbPath: dbPath, pending: true}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "inserted       : 1") {
		t.Errorf("ingest --pending output:\n%s", out.String())
	}

	db, err = store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if n, _ := db.Count(ctx); n != 1 {
		t.Errorf("transactions: got %d, want 1", n)
	}
	if n, _ := db.PendingCount(ctx); n != 0 {
		t.Errorf("pending: got %d, want 0", n)
	}
	var ts string
	if err := db.DB().QueryRow(`SELECT timestamp FROM transactions`).Scan(&ts); err != nil {
		t.Fatal(err)
	}
	if ts != "2025-02-09T09:57:48Z" {
		t.Errorf("timestamp should come from the phone's capturedAt, got %q", ts)
	}
}

func TestIngestNeedsExactlyOneSource(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "ledger.db")
	for _, o := range []ingestOpts{
		{dbPath: dbPath},
		{dbPath: dbPath, input: "dump.xml", pending: true},
	} {
		err := runIngest(context.Background(), new(bytes.Buffer), o)
		if err == nil || !strings.Contains(err.Error(), "either --input or --pending") {
			t.Errorf("%+v: got %v, want a source error", o, err)
		}
	}
}
