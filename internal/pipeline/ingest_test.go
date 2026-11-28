package pipeline

import (
	"context"
	"testing"

	"github.com/Tylerasa/blackwater/internal/spec"
	"github.com/Tylerasa/blackwater/internal/store"
)

// The pipeline is small enough that these tests double as documentation
// of every branch. If you change Outcome semantics, update these first.

func newSetup(t *testing.T) (*spec.Store, *store.Store) {
	t.Helper()
	specStore := spec.NewStore()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return specStore, db
}

// A tiny spec that matches "hello <name>, you got GHS <amount>." bodies.
func helloSpec() spec.Spec {
	return spec.Spec{
		Fingerprint: "will-be-overwritten",
		Sender:      "Test",
		Direction:   spec.DirectionBalance,
		Pattern:     `^hello (?P<name>\w+), you got GHS (?P<amount>[0-9.]+)\.$`,
		Fields:      map[string]spec.Field{"name": {Kind: spec.KindOther}, "amount": {Kind: spec.KindAmount}},
		Version:     1,
	}
}

func TestIngestOneUnmatched(t *testing.T) {
	specStore, db := newSetup(t)
	res := IngestOne(context.Background(), specStore, db, "Test", "hello world, you got GHS 5.00.", "")
	if res.Outcome != OutcomeUnmatched {
		t.Fatalf("outcome: got %v, want unmatched", res.Outcome)
	}
	if res.Fingerprint == "" {
		t.Error("fingerprint should still be populated for unmatched messages")
	}
	pending, err := db.Pending(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 || pending[0].Body != "hello world, you got GHS 5.00." || pending[0].Reason != "unmatched" {
		t.Errorf("unmatched message should be queued, got %+v", pending)
	}
}

func TestIngestOneInsertedThenDuplicate(t *testing.T) {
	specStore, db := newSetup(t)
	sample := "hello world, you got GHS 5.00."

	// Set up a spec whose fingerprint matches this message.
	sp := helloSpec()
	// Compute what the fingerprint of "Test" + sample will be by running
	// once; then attach the spec under that fingerprint.
	first := IngestOne(context.Background(), specStore, db, "Test", sample, "")
	if first.Outcome != OutcomeUnmatched {
		t.Fatalf("expected first pass to be unmatched, got %v", first.Outcome)
	}
	sp.Fingerprint = first.Fingerprint
	specStore.Put(sp)

	// Second pass — now spec is cached, insert should happen.
	second := IngestOne(context.Background(), specStore, db, "Test", sample, "")
	if second.Outcome != OutcomeInserted {
		t.Fatalf("outcome: got %v, want inserted", second.Outcome)
	}
	if second.RowID == 0 {
		t.Error("expected non-zero row id on insert")
	}
	if second.Direction != spec.DirectionBalance {
		t.Errorf("direction: got %q, want balance", second.Direction)
	}
	if second.Fields["name"] != "world" {
		t.Errorf("fields not populated: %+v", second.Fields)
	}
	if n, _ := db.PendingCount(context.Background()); n != 0 {
		t.Errorf("stored message should leave the pending queue, %d left", n)
	}

	// Third pass — hash collides, insert-or-ignore drops it.
	third := IngestOne(context.Background(), specStore, db, "Test", sample, "")
	if third.Outcome != OutcomeDuplicate {
		t.Fatalf("outcome: got %v, want duplicate", third.Outcome)
	}
}

func TestIngestOneExecuteFailed(t *testing.T) {
	specStore, db := newSetup(t)
	// A spec keyed under the fingerprint of "won't match", whose pattern
	// won't match anything sensible.
	bad := spec.Spec{
		Sender:    "Test",
		Direction: spec.DirectionDebit,
		Pattern:   `^this will never match$`,
		Fields:    map[string]spec.Field{},
		Version:   1,
	}
	// Learn the fingerprint the runtime will compute for our test body.
	first := IngestOne(context.Background(), specStore, db, "Test", "different body", "")
	bad.Fingerprint = first.Fingerprint
	specStore.Put(bad)

	res := IngestOne(context.Background(), specStore, db, "Test", "different body", "")
	if res.Outcome != OutcomeExecuteFailed {
		t.Fatalf("outcome: got %v, want execute_failed", res.Outcome)
	}
	if res.Err == nil {
		t.Error("expected Err to be set")
	}
	pending, err := db.Pending(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 || pending[0].Reason != "execute_failed" || pending[0].Error == "" {
		t.Errorf("failed message should be queued with its error, got %+v", pending)
	}
}

func TestIngestOneIgnoresInfo(t *testing.T) {
	specStore, db := newSetup(t)
	ctx := context.Background()
	body := "hello world, you got GHS 5.00."
	first := IngestOne(ctx, specStore, db, "Test", body, "")
	sp := helloSpec()
	sp.Fingerprint = first.Fingerprint
	sp.Direction = spec.DirectionInfo
	specStore.Put(sp)

	res := IngestOne(ctx, specStore, db, "Test", body, "")
	if res.Outcome != OutcomeIgnored {
		t.Fatalf("outcome: got %v, want ignored", res.Outcome)
	}
	if n, _ := db.Count(ctx); n != 0 {
		t.Errorf("info message stored as %d transaction(s)", n)
	}
	if n, _ := db.PendingCount(ctx); n != 0 {
		t.Errorf("recognised info message should leave the pending queue, %d left", n)
	}
}

func TestIngestOneStoreFailed(t *testing.T) {
	specStore, db := newSetup(t)
	db.Close() // every query now fails

	res := IngestOne(context.Background(), specStore, db, "Test", "hello world, you got GHS 5.00.", "")
	if res.Outcome != OutcomeStoreFailed {
		t.Fatalf("outcome: got %v, want store_failed", res.Outcome)
	}
	if res.Err == nil {
		t.Error("expected Err to be set")
	}
}

func TestIngestOneSkipsMessagesWithoutAmount(t *testing.T) {
	specStore, db := newSetup(t)
	ctx := context.Background()
	res := IngestOne(ctx, specStore, db, "MobileMoney", "Your one-time code is 482913. Do not share it.", "")
	if res.Outcome != OutcomeIgnored {
		t.Fatalf("a message with no amount can't be a transaction: got %v, want ignored", res.Outcome)
	}
	if n, _ := db.PendingCount(ctx); n != 0 {
		t.Errorf("it should not wait for a template, pending = %d", n)
	}
	// A bare decimal could be an amount, so that one still waits.
	if res := IngestOne(ctx, specStore, db, "MobileMoney", "You sent 50.00 to JOHN DOE.", ""); res.Outcome != OutcomeUnmatched {
		t.Errorf("bare decimal: got %v, want unmatched", res.Outcome)
	}
}
