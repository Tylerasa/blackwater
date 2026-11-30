// Package store persists normalised transactions in a local SQLite file.
//
// One DB file per user. Idempotency is enforced by hashing (sender, body)
// into message_hash and using INSERT OR IGNORE — running ingest twice on
// the same dump is a no-op, not a source of duplicates.
//
// modernc.org/sqlite (pure Go) is used deliberately: no CGO means
// cross-compiling for Android in milestone 5 stays trivial.
package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/Tylerasa/blackwater/internal/normalize"
	"github.com/Tylerasa/blackwater/internal/spec"
)

//go:embed schema.sql
var schemaSQL string

// currentSchemaVersion is bumped whenever schema.sql changes in a way that
// existing DBs need to migrate. Since we use CREATE TABLE IF NOT EXISTS,
// version 1 == "the schema currently in schema.sql". Additive changes go
// in numbered migrations added below; destructive changes need a real
// migration story we don't yet have.
//
// Version 2 added the pending table. It is a new CREATE TABLE IF NOT
// EXISTS, so applying schema.sql on open is the whole migration.
// Version 3 added transactions.body and version 4 transactions.excluded
// and .confirmed; migrate adds the columns to older DBs. Version 5 added
// the settings table, again just a CREATE TABLE IF NOT EXISTS.
const currentSchemaVersion = 5

// Store owns the *sql.DB and the transactional helpers around it.
type Store struct {
	db *sql.DB
}

// Open opens (or creates) a SQLite file and runs any pending migrations.
// Pass ":memory:" for a throwaway in-memory DB (used by tests).
func Open(path string) (*Store, error) {
	dsn := path
	if path != ":memory:" {
		// Foreign keys on, WAL for durability + concurrent readers.
		dsn = path + "?_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)"
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("store: open %s: %w", path, err)
	}
	// SQLite handles concurrency by serialising writes; a single
	// connection avoids surprises with in-memory DBs where each conn
	// gets its own database.
	db.SetMaxOpenConns(1)

	s := &Store{db: db}
	if err := s.migrate(context.Background()); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// Close releases the underlying DB.
func (s *Store) Close() error { return s.db.Close() }

// DB exposes the underlying *sql.DB for callers that need to run ad-hoc
// queries. Prefer the typed methods below.
func (s *Store) DB() *sql.DB { return s.db }

func (s *Store) migrate(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, schemaSQL); err != nil {
		return fmt.Errorf("store: apply schema: %w", err)
	}
	// CREATE TABLE IF NOT EXISTS leaves an existing table alone, so
	// columns added later have to be added to older DBs here.
	if err := s.addColumnIfMissing(ctx, "transactions", "body", "TEXT"); err != nil {
		return err
	}
	for _, col := range []string{"excluded", "confirmed"} {
		if err := s.addColumnIfMissing(ctx, "transactions", col, "INTEGER NOT NULL DEFAULT 0"); err != nil {
			return err
		}
	}
	// Record which schema version this DB is at. INSERT OR IGNORE so
	// re-opens are idempotent.
	if _, err := s.db.ExecContext(ctx,
		`INSERT OR IGNORE INTO schema_migrations(version) VALUES (?)`, currentSchemaVersion); err != nil {
		return fmt.Errorf("store: record schema version: %w", err)
	}
	return nil
}

func (s *Store) addColumnIfMissing(ctx context.Context, table, column, decl string) error {
	rows, err := s.db.QueryContext(ctx, `SELECT name FROM pragma_table_info(?)`, table)
	if err != nil {
		return fmt.Errorf("store: inspect %s: %w", table, err)
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return err
		}
		if name == column {
			return nil
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, fmt.Sprintf(`ALTER TABLE %s ADD COLUMN %s %s`, table, column, decl)); err != nil {
		return fmt.Errorf("store: add %s.%s: %w", table, column, err)
	}
	return nil
}

// MessageHash is the idempotency key. Two ingests of the same (sender,
// body) always produce the same hash. The sender is compared without case
// and both are trimmed, so one SMS shared from the phone as "Ecobank" and
// read from the Mac's Messages database as "ECOBANK" is stored once.
func MessageHash(sender, body string) string {
	h := sha256.New()
	h.Write([]byte(strings.ToUpper(strings.TrimSpace(sender))))
	h.Write([]byte{0})
	h.Write([]byte(strings.TrimSpace(body)))
	return hex.EncodeToString(h.Sum(nil))
}

// InsertResult reports whether Insert actually persisted a new row.
type InsertResult struct {
	Inserted bool
	ID       int64 // only valid if Inserted
}

// Insert persists tx into the store keyed by messageHash. If a row with
// the same messageHash already exists, Insert returns Inserted=false and
// no error — and gives that row tx.Body if it has no text yet, which is
// how rows stored before bodies were kept get theirs.
func (s *Store) Insert(ctx context.Context, messageHash string, tx normalize.Transaction) (InsertResult, error) {
	if messageHash == "" {
		return InsertResult{}, errors.New("store: messageHash required")
	}
	rawJSON, err := marshalRawFields(tx.RawFields)
	if err != nil {
		return InsertResult{}, err
	}
	var timestamp any
	if !tx.Timestamp.IsZero() {
		timestamp = tx.Timestamp.UTC().Format(time.RFC3339)
	}
	res, err := s.db.ExecContext(ctx, `
INSERT OR IGNORE INTO transactions (
    message_hash, fingerprint, sender, timestamp, direction,
    amount_pesewas, currency, counterparty, reference,
    balance_pesewas, fee_pesewas, tax_pesewas, raw_fields, body
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		messageHash, tx.Fingerprint, tx.Sender, timestamp, string(tx.Direction),
		tx.Amount, tx.Currency, nullIfEmpty(tx.Counterparty), nullIfEmpty(tx.Reference),
		tx.Balance, tx.Fee, tx.Tax, rawJSON, nullIfEmpty(tx.Body),
	)
	if err != nil {
		return InsertResult{}, fmt.Errorf("store: insert: %w", err)
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return InsertResult{}, err
	}
	if rows == 0 {
		if tx.Body != "" {
			if _, err := s.db.ExecContext(ctx,
				`UPDATE transactions SET body = ? WHERE message_hash = ? AND body IS NULL`,
				tx.Body, messageHash); err != nil {
				return InsertResult{}, fmt.Errorf("store: backfill body: %w", err)
			}
		}
		return InsertResult{Inserted: false}, nil
	}
	id, err := res.LastInsertId()
	if err != nil {
		return InsertResult{}, err
	}
	return InsertResult{Inserted: true, ID: id}, nil
}

// DirectionTotal is one row of the sum-by-direction aggregate.
type DirectionTotal struct {
	Direction    string
	Count        int
	TotalPesewas int64
}

// SumByDirection returns totals grouped by direction, optionally bounded
// by a time window. Pass zero-value times to skip a bound.
func (s *Store) SumByDirection(ctx context.Context, since, until time.Time) ([]DirectionTotal, error) {
	query := `SELECT direction, COUNT(*), COALESCE(SUM(amount_pesewas), 0)
	          FROM transactions WHERE 1=1`
	args := []any{}
	if !since.IsZero() {
		query += ` AND timestamp >= ?`
		args = append(args, since.UTC().Format(time.RFC3339))
	}
	if !until.IsZero() {
		query += ` AND timestamp <= ?`
		args = append(args, until.UTC().Format(time.RFC3339))
	}
	query += ` GROUP BY direction ORDER BY direction`
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("store: sum: %w", err)
	}
	defer rows.Close()
	var out []DirectionTotal
	for rows.Next() {
		var d DirectionTotal
		if err := rows.Scan(&d.Direction, &d.Count, &d.TotalPesewas); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// Count returns the total number of stored transactions. Handy for CLI
// summaries and tests.
func (s *Store) Count(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM transactions`).Scan(&n)
	return n, err
}

// Transactions returns every stored transaction, oldest first. Rows
// without a timestamp come first, with a zero Timestamp.
func (s *Store) Transactions(ctx context.Context) ([]normalize.Transaction, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT id, fingerprint, sender, COALESCE(timestamp, ''), direction,
       amount_pesewas, currency, COALESCE(counterparty, ''), COALESCE(reference, ''),
       balance_pesewas, fee_pesewas, tax_pesewas, excluded, confirmed
FROM transactions ORDER BY timestamp, id`)
	if err != nil {
		return nil, fmt.Errorf("store: transactions: %w", err)
	}
	defer rows.Close()
	var out []normalize.Transaction
	for rows.Next() {
		var tx normalize.Transaction
		var ts, dir string
		if err := rows.Scan(&tx.ID, &tx.Fingerprint, &tx.Sender, &ts, &dir,
			&tx.Amount, &tx.Currency, &tx.Counterparty, &tx.Reference,
			&tx.Balance, &tx.Fee, &tx.Tax, &tx.Excluded, &tx.Confirmed); err != nil {
			return nil, err
		}
		tx.Direction = spec.Direction(dir)
		if ts != "" {
			if tx.Timestamp, err = time.Parse(time.RFC3339, ts); err != nil {
				return nil, fmt.Errorf("store: transaction timestamp %q: %w", ts, err)
			}
		}
		out = append(out, tx)
	}
	return out, rows.Err()
}

// ErrNotFound means no transaction has the requested ID.
var ErrNotFound = errors.New("store: transaction not found")

// Transaction returns one stored transaction with everything kept about
// it: captured fields, the SMS text (if stored), and when it was imported.
func (s *Store) Transaction(ctx context.Context, id int64) (normalize.Transaction, string, error) {
	var tx normalize.Transaction
	var ts, dir, raw, importedAt string
	err := s.db.QueryRowContext(ctx, `
SELECT id, fingerprint, sender, COALESCE(timestamp, ''), direction,
       amount_pesewas, currency, COALESCE(counterparty, ''), COALESCE(reference, ''),
       balance_pesewas, fee_pesewas, tax_pesewas, COALESCE(raw_fields, ''),
       COALESCE(body, ''), imported_at, excluded, confirmed
FROM transactions WHERE id = ?`, id).Scan(&tx.ID, &tx.Fingerprint, &tx.Sender, &ts, &dir,
		&tx.Amount, &tx.Currency, &tx.Counterparty, &tx.Reference,
		&tx.Balance, &tx.Fee, &tx.Tax, &raw, &tx.Body, &importedAt, &tx.Excluded, &tx.Confirmed)
	if errors.Is(err, sql.ErrNoRows) {
		return tx, "", ErrNotFound
	}
	if err != nil {
		return tx, "", fmt.Errorf("store: transaction %d: %w", id, err)
	}
	tx.Direction = spec.Direction(dir)
	if ts != "" {
		if tx.Timestamp, err = time.Parse(time.RFC3339, ts); err != nil {
			return tx, "", fmt.Errorf("store: transaction timestamp %q: %w", ts, err)
		}
	}
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &tx.RawFields); err != nil {
			return tx, "", fmt.Errorf("store: transaction %d raw fields: %w", id, err)
		}
	}
	return tx, importedAt, nil
}

// SetExcluded records whether the owner wants a transaction left out of
// every total. Choosing to count it also marks it confirmed: the owner has
// looked at it, so it isn't flagged as a possible duplicate again.
func (s *Store) SetExcluded(ctx context.Context, id int64, excluded bool) error {
	res, err := s.db.ExecContext(ctx, `UPDATE transactions SET excluded = ?, confirmed = ? WHERE id = ?`, excluded, !excluded, id)
	if err != nil {
		return fmt.Errorf("store: set excluded: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Setting returns a value saved with SetSettingOnce, or "" if there is none.
func (s *Store) Setting(ctx context.Context, key string) (string, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("store: setting %s: %w", key, err)
	}
	return v, nil
}

// SetSettingOnce saves value under key unless the key already has one, and
// returns the value that ends up stored, so two programs starting at once
// agree on it.
func (s *Store) SetSettingOnce(ctx context.Context, key, value string) (string, error) {
	if _, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO settings(key, value) VALUES (?, ?)`, key, value); err != nil {
		return "", fmt.Errorf("store: save setting %s: %w", key, err)
	}
	return s.Setting(ctx, key)
}

// StoredMessage is the SMS behind a stored transaction.
type StoredMessage struct {
	Sender string
	Body   string
}

// StoredMessages returns up to limit SMS of transactions stored under
// fingerprint, newest first, and how many transactions it has in all.
// Rows stored before bodies were kept have no text and are skipped.
func (s *Store) StoredMessages(ctx context.Context, fingerprint string, limit int) ([]StoredMessage, int, error) {
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM transactions WHERE fingerprint = ?`, fingerprint).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("store: count %s: %w", fingerprint, err)
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT sender, body FROM transactions
WHERE fingerprint = ? AND body IS NOT NULL AND body != ''
ORDER BY id DESC LIMIT ?`, fingerprint, limit)
	if err != nil {
		return nil, 0, fmt.Errorf("store: messages of %s: %w", fingerprint, err)
	}
	defer rows.Close()
	var out []StoredMessage
	for rows.Next() {
		var m StoredMessage
		if err := rows.Scan(&m.Sender, &m.Body); err != nil {
			return nil, 0, err
		}
		out = append(out, m)
	}
	return out, total, rows.Err()
}

// PendingMessage is a message waiting in the pending table for a spec
// that can turn it into a transaction.
type PendingMessage struct {
	MessageHash string
	Fingerprint string
	Sender      string
	Body        string
	CapturedAt  string
	Reason      string
	Error       string
}

// Queue adds a message to the pending table. Queuing a message that is
// already there refreshes its fingerprint, reason and error but keeps the
// original queued_at.
func (s *Store) Queue(ctx context.Context, p PendingMessage) error {
	if p.MessageHash == "" {
		return errors.New("store: messageHash required")
	}
	_, err := s.db.ExecContext(ctx, `
INSERT INTO pending (message_hash, fingerprint, sender, body, captured_at, reason, error)
VALUES (?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(message_hash) DO UPDATE SET
    fingerprint = excluded.fingerprint,
    reason      = excluded.reason,
    error       = excluded.error`,
		p.MessageHash, p.Fingerprint, p.Sender, p.Body,
		nullIfEmpty(p.CapturedAt), p.Reason, nullIfEmpty(p.Error),
	)
	if err != nil {
		return fmt.Errorf("store: queue: %w", err)
	}
	return nil
}

// Dequeue removes a message from the pending table. Removing one that
// isn't there is not an error.
func (s *Store) Dequeue(ctx context.Context, messageHash string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM pending WHERE message_hash = ?`, messageHash); err != nil {
		return fmt.Errorf("store: dequeue: %w", err)
	}
	return nil
}

// Pending returns every queued message, oldest first.
func (s *Store) Pending(ctx context.Context) ([]PendingMessage, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT message_hash, fingerprint, sender, body,
       COALESCE(captured_at, ''), reason, COALESCE(error, '')
FROM pending ORDER BY queued_at, rowid`)
	if err != nil {
		return nil, fmt.Errorf("store: pending: %w", err)
	}
	defer rows.Close()
	var out []PendingMessage
	for rows.Next() {
		var p PendingMessage
		if err := rows.Scan(&p.MessageHash, &p.Fingerprint, &p.Sender, &p.Body,
			&p.CapturedAt, &p.Reason, &p.Error); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// PendingCount returns how many messages are waiting in the pending table.
func (s *Store) PendingCount(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pending`).Scan(&n)
	return n, err
}

func marshalRawFields(m map[string]string) (string, error) {
	if len(m) == 0 {
		return "", nil
	}
	b, err := json.Marshal(m)
	if err != nil {
		return "", fmt.Errorf("store: marshal raw fields: %w", err)
	}
	return string(b), nil
}

func nullIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}
