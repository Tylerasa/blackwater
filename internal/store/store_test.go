package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/Tylerasa/blackwater/internal/normalize"
	"github.com/Tylerasa/blackwater/internal/spec"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestMessageHashStable(t *testing.T) {
	h1 := MessageHash("MobileMoney", "hello world")
	h2 := MessageHash("MobileMoney", "hello world")
	h3 := MessageHash("MTN", "hello world")
	if h1 != h2 {
		t.Errorf("same input must hash equally")
	}
	if h1 == h3 {
		t.Errorf("different sender must hash differently")
	}
	if MessageHash("ECOBANK", "hello world\n") != MessageHash("Ecobank", "hello world") {
		t.Errorf("sender case and surrounding whitespace must not change the hash")
	}
	if len(h1) != 64 {
		t.Errorf("expected 64-char sha256 hex, got %d", len(h1))
	}
}

func TestOpenCreatesSchema(t *testing.T) {
	s := newStore(t)
	// A round-trip on schema_migrations proves migrate ran.
	var v int
	if err := s.db.QueryRow(`SELECT version FROM schema_migrations`).Scan(&v); err != nil {
		t.Fatal(err)
	}
	if v != currentSchemaVersion {
		t.Errorf("schema version: got %d want %d", v, currentSchemaVersion)
	}
}

func TestInsertIdempotent(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	tx := normalize.Transaction{
		Fingerprint: "fp1",
		Sender:      "MobileMoney",
		Direction:   spec.DirectionDebit,
		Amount:      300,
		Currency:    "GHS",
		Timestamp:   time.Date(2025, 2, 9, 9, 57, 48, 0, time.UTC),
		RawFields:   map[string]string{"amount": "3.00"},
	}
	hash := MessageHash("MobileMoney", "sample body 1")

	r1, err := s.Insert(ctx, hash, tx)
	if err != nil {
		t.Fatal(err)
	}
	if !r1.Inserted {
		t.Fatal("first insert should persist")
	}
	if r1.ID == 0 {
		t.Error("first insert should return a row ID")
	}

	// Same hash again — should not insert.
	r2, err := s.Insert(ctx, hash, tx)
	if err != nil {
		t.Fatal(err)
	}
	if r2.Inserted {
		t.Fatal("duplicate insert should be skipped")
	}

	n, err := s.Count(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("count after dup insert: got %d want 1", n)
	}
}

func TestInsertRequiresHash(t *testing.T) {
	s := newStore(t)
	_, err := s.Insert(context.Background(), "", normalize.Transaction{Direction: spec.DirectionDebit})
	if err == nil {
		t.Fatal("expected error for empty message hash")
	}
}

func TestSumByDirection(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()

	seed := []struct {
		body   string
		dir    spec.Direction
		amount int64
		when   time.Time
	}{
		{"a", spec.DirectionDebit, 300, time.Date(2025, 2, 1, 0, 0, 0, 0, time.UTC)},
		{"b", spec.DirectionDebit, 1000, time.Date(2025, 2, 15, 0, 0, 0, 0, time.UTC)},
		{"c", spec.DirectionCredit, 20000, time.Date(2025, 2, 20, 0, 0, 0, 0, time.UTC)},
		{"d", spec.DirectionDebit, 500, time.Date(2025, 3, 5, 0, 0, 0, 0, time.UTC)},
	}
	for _, x := range seed {
		_, err := s.Insert(ctx, MessageHash("MobileMoney", x.body), normalize.Transaction{
			Fingerprint: "fp", Sender: "MobileMoney",
			Direction: x.dir, Amount: x.amount, Currency: "GHS", Timestamp: x.when,
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	// no bounds — everything
	all, err := s.SumByDirection(ctx, time.Time{}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	byDir := map[string]DirectionTotal{}
	for _, d := range all {
		byDir[d.Direction] = d
	}
	if byDir["debit"].TotalPesewas != 1800 || byDir["debit"].Count != 3 {
		t.Errorf("unbounded debit: %+v", byDir["debit"])
	}
	if byDir["credit"].TotalPesewas != 20000 || byDir["credit"].Count != 1 {
		t.Errorf("unbounded credit: %+v", byDir["credit"])
	}

	// bounded to February only — drops the Mar 5 debit
	feb, err := s.SumByDirection(ctx,
		time.Date(2025, 2, 1, 0, 0, 0, 0, time.UTC),
		time.Date(2025, 2, 28, 23, 59, 59, 0, time.UTC),
	)
	if err != nil {
		t.Fatal(err)
	}
	bd := map[string]DirectionTotal{}
	for _, d := range feb {
		bd[d.Direction] = d
	}
	if bd["debit"].TotalPesewas != 1300 || bd["debit"].Count != 2 {
		t.Errorf("Feb debit: got %+v, want total=1300 count=2", bd["debit"])
	}
}

func TestInsertHandlesNilRawFields(t *testing.T) {
	// Confirms marshalRawFields returns empty for a nil map without error.
	s := newStore(t)
	_, err := s.Insert(context.Background(), MessageHash("x", "y"), normalize.Transaction{
		Fingerprint: "fp", Sender: "x", Direction: spec.DirectionBalance,
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestInsertZeroTimestampStoresNull(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	hash := MessageHash("x", "y")
	if _, err := s.Insert(ctx, hash, normalize.Transaction{
		Fingerprint: "fp", Sender: "x", Direction: spec.DirectionDebit,
	}); err != nil {
		t.Fatal(err)
	}
	var ts *string
	if err := s.db.QueryRowContext(ctx, `SELECT timestamp FROM transactions WHERE message_hash=?`, hash).Scan(&ts); err != nil {
		t.Fatal(err)
	}
	if ts != nil {
		t.Errorf("zero timestamp should store NULL, got %q", *ts)
	}
}

func TestPendingQueueDequeue(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	p := PendingMessage{
		MessageHash: MessageHash("MobileMoney", "unknown shape"),
		Fingerprint: "fp1",
		Sender:      "MobileMoney",
		Body:        "unknown shape",
		CapturedAt:  "2025-02-09T09:57:48Z",
		Reason:      "unmatched",
	}
	if err := s.Queue(ctx, p); err != nil {
		t.Fatal(err)
	}
	// Queuing again (e.g. a retry that still fails) refreshes the row
	// instead of erroring or duplicating it.
	p.Reason = "execute_failed"
	p.Error = "spec: pattern did not match body"
	if err := s.Queue(ctx, p); err != nil {
		t.Fatal(err)
	}

	got, err := s.Pending(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("pending: got %d rows, want 1", len(got))
	}
	if got[0] != p {
		t.Errorf("pending row: got %+v, want %+v", got[0], p)
	}

	if err := s.Dequeue(ctx, p.MessageHash); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.PendingCount(ctx); n != 0 {
		t.Errorf("after dequeue: %d pending, want 0", n)
	}
	// Dequeuing something that isn't there is fine.
	if err := s.Dequeue(ctx, p.MessageHash); err != nil {
		t.Errorf("second dequeue: %v", err)
	}
}

func TestTransactionKeepsBodyAndBackfills(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	tx := normalize.Transaction{
		Fingerprint: "fp", Sender: "MobileMoney", Direction: spec.DirectionDebit, Amount: 4_516, Fee: 33,
		Currency: "GHS", Timestamp: time.Date(2026, 11, 28, 13, 19, 0, 0, time.UTC),
		RawFields: map[string]string{"amount": "45.16", "transaction_id": "50000000001"},
	}
	hash := MessageHash("MobileMoney", "Payment for GHS 45.16 to PHARMACY.")

	// Stored before bodies were kept: no text.
	r, err := s.Insert(ctx, hash, tx)
	if err != nil {
		t.Fatal(err)
	}
	got, _, err := s.Transaction(ctx, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Body != "" || got.RawFields["transaction_id"] != "50000000001" || got.Fee != 33 {
		t.Fatalf("read back: %+v", got)
	}

	// The same message seen again with its text fills the gap.
	tx.Body = "Payment for GHS 45.16 to PHARMACY."
	if r2, err := s.Insert(ctx, hash, tx); err != nil || r2.Inserted {
		t.Fatalf("second insert should be a duplicate: %+v %v", r2, err)
	}
	if got, _, _ = s.Transaction(ctx, r.ID); got.Body != tx.Body {
		t.Errorf("body should be backfilled, got %q", got.Body)
	}
	if _, _, err := s.Transaction(ctx, r.ID+99); err != ErrNotFound {
		t.Errorf("missing ID: got %v, want ErrNotFound", err)
	}
}

func TestOpenAddsBodyColumnToOlderDB(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	// The version-2 transactions table, without body.
	if _, err := db.Exec(`CREATE TABLE transactions (
		id INTEGER PRIMARY KEY AUTOINCREMENT, message_hash TEXT NOT NULL UNIQUE,
		fingerprint TEXT NOT NULL, sender TEXT NOT NULL, timestamp TEXT, direction TEXT NOT NULL,
		amount_pesewas INTEGER NOT NULL DEFAULT 0, currency TEXT NOT NULL DEFAULT 'GHS',
		counterparty TEXT, reference TEXT, balance_pesewas INTEGER NOT NULL DEFAULT 0,
		fee_pesewas INTEGER NOT NULL DEFAULT 0, tax_pesewas INTEGER NOT NULL DEFAULT 0,
		raw_fields TEXT, imported_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')))`); err != nil {
		t.Fatal(err)
	}
	db.Close()

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.Insert(context.Background(), "h", normalize.Transaction{
		Fingerprint: "fp", Sender: "X", Direction: spec.DirectionDebit, Currency: "GHS", Body: "text",
	}); err != nil {
		t.Fatalf("insert with body into a migrated DB: %v", err)
	}
}

func TestSettingSavedOnce(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	if v, err := s.Setting(ctx, "k"); err != nil || v != "" {
		t.Fatalf("unset setting: got %q, %v", v, err)
	}
	if v, err := s.SetSettingOnce(ctx, "k", "first"); err != nil || v != "first" {
		t.Fatalf("first save: got %q, %v", v, err)
	}
	// A second program starting at the same time keeps the first value.
	if v, err := s.SetSettingOnce(ctx, "k", "second"); err != nil || v != "first" {
		t.Fatalf("second save: got %q, %v; want the first value kept", v, err)
	}
}

func TestStoredMessages(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	for i, body := range []string{"first", "", "third"} {
		tx := normalize.Transaction{Fingerprint: "fp", Sender: "MobileMoney", Direction: spec.DirectionDebit, Amount: 100, Currency: "GHS", Body: body}
		if _, err := s.Insert(ctx, string(rune('a'+i)), tx); err != nil {
			t.Fatal(err)
		}
	}
	msgs, total, err := s.StoredMessages(ctx, "fp", 10)
	if err != nil {
		t.Fatal(err)
	}
	if total != 3 || len(msgs) != 2 || msgs[0].Body != "third" || msgs[1].Body != "first" || msgs[0].Sender != "MobileMoney" {
		t.Errorf("got %d total, %+v; want 3 in all and the two with text, newest first", total, msgs)
	}
	if msgs, _, _ := s.StoredMessages(ctx, "fp", 1); len(msgs) != 1 {
		t.Errorf("limit 1: got %d", len(msgs))
	}
}
