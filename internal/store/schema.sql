-- Schema for the local transaction store. One file lives per user.
-- Money is always stored as INTEGER pesewas so downstream aggregates are
-- exact. Timestamps are TEXT in ISO-8601 UTC ("2006-01-02T15:04:05Z") so
-- ORDER BY and BETWEEN work correctly and SQLite datetime() understands
-- them.

CREATE TABLE IF NOT EXISTS transactions (
    id                INTEGER PRIMARY KEY AUTOINCREMENT,
    -- sha256(sender || \x00 || body). Deduplicates re-ingested dumps.
    message_hash      TEXT NOT NULL UNIQUE,
    -- The template fingerprint the spec came from — traceability.
    fingerprint       TEXT NOT NULL,
    sender            TEXT NOT NULL,
    -- Zero-value time.Time is stored as NULL, not "0001-01-01T...".
    timestamp         TEXT,
    direction         TEXT NOT NULL,
    amount_pesewas    INTEGER NOT NULL DEFAULT 0,
    currency          TEXT NOT NULL DEFAULT 'GHS',
    counterparty      TEXT,
    reference         TEXT,
    balance_pesewas   INTEGER NOT NULL DEFAULT 0,
    fee_pesewas       INTEGER NOT NULL DEFAULT 0,
    tax_pesewas       INTEGER NOT NULL DEFAULT 0,
    -- Full spec.Execute output as JSON, for debugging or re-normalising
    -- if the canonical shape ever changes.
    raw_fields        TEXT,
    -- The original SMS text, shown in the app's transaction view.
    body              TEXT,
    -- 1 when the owner chose not to count this row (e.g. the same payment
    -- notified twice). It stays in the ledger but out of every total.
    excluded          INTEGER NOT NULL DEFAULT 0,
    -- 1 when the owner confirmed it's a real, separate transaction, so it
    -- is never flagged as a possible duplicate again.
    confirmed         INTEGER NOT NULL DEFAULT 0,
    imported_at       TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);

CREATE INDEX IF NOT EXISTS idx_txn_timestamp    ON transactions(timestamp);
CREATE INDEX IF NOT EXISTS idx_txn_direction    ON transactions(direction);
CREATE INDEX IF NOT EXISTS idx_txn_counterparty ON transactions(counterparty);
CREATE INDEX IF NOT EXISTS idx_txn_fingerprint  ON transactions(fingerprint);

-- Messages that reached the ledger but could not become a transaction yet:
-- no cached spec, or the spec failed on this body. Kept so a message shared
-- from the phone is never lost; `ledger generate --db` writes specs for
-- them and `ledger ingest --pending` retries them. A row leaves this table
-- once the message is stored or recognised as info.
CREATE TABLE IF NOT EXISTS pending (
    message_hash TEXT PRIMARY KEY,
    fingerprint  TEXT NOT NULL,
    sender       TEXT NOT NULL,
    body         TEXT NOT NULL,
    captured_at  TEXT,
    -- pipeline outcome: unmatched, execute_failed or normalize_failed
    reason       TEXT NOT NULL,
    error        TEXT,
    queued_at    TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);

-- Small values the ledger keeps for its programs, such as the access token
-- `ledger serve` made on its first run.
CREATE TABLE IF NOT EXISTS settings (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS schema_migrations (
    version    INTEGER PRIMARY KEY,
    applied_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);
