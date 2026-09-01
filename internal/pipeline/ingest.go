// Package pipeline runs one raw SMS through the full parsing chain:
// fingerprint → spec lookup → spec.Execute → normalize → store.Insert.
//
// Extracted so both `ledger ingest` (bulk over a dump) and `ledger serve`
// (single message over HTTP) can share the exact same code path. Anything
// else that later drops a message into the ledger — Android app, cron job,
// whatever — should call IngestOne too.
package pipeline

import (
	"context"
	"fmt"

	"github.com/Tylerasa/blackwater/internal/fingerprint"
	"github.com/Tylerasa/blackwater/internal/normalize"
	"github.com/Tylerasa/blackwater/internal/spec"
	"github.com/Tylerasa/blackwater/internal/store"
)

// Outcome describes what IngestOne did with a single message.
type Outcome int

const (
	// OutcomeUnmatched means no cached spec matches the fingerprint.
	OutcomeUnmatched Outcome = iota
	// OutcomeExecuteFailed means the spec matched by fingerprint but its
	// regex did not match the body (drift between generation and now).
	OutcomeExecuteFailed
	// OutcomeNormalizeFailed means fields extracted but normalisation
	// choked (e.g. unparseable amount for a required field).
	OutcomeNormalizeFailed
	// OutcomeInserted means a new transaction row was persisted.
	OutcomeInserted
	// OutcomeDuplicate means the message hash was already in the DB.
	OutcomeDuplicate
)

func (o Outcome) String() string {
	switch o {
	case OutcomeUnmatched:
		return "unmatched"
	case OutcomeExecuteFailed:
		return "execute_failed"
	case OutcomeNormalizeFailed:
		return "normalize_failed"
	case OutcomeInserted:
		return "inserted"
	case OutcomeDuplicate:
		return "duplicate"
	default:
		return "unknown"
	}
}

// Result carries everything an ingest call learned about one message.
// Callers may present it to the user (CLI summary, HTTP response) without
// leaking raw body content back out — Skeleton is safe to log.
type Result struct {
	Outcome     Outcome
	Fingerprint string
	Skeleton    string
	Err         error // set for OutcomeExecuteFailed / OutcomeNormalizeFailed

	// Populated only on OutcomeInserted or OutcomeDuplicate.
	RowID       int64
	Direction   spec.Direction
	Fields      map[string]string
}

// IngestOne is the workhorse. Given a spec store, a db store, and one raw
// (sender, body, capturedAt) triple, it fingerprints, looks up a spec,
// executes it, normalises the fields, and INSERT-OR-IGNOREs into the DB.
//
// capturedAt is the ISO-8601 timestamp the message was received on the
// user's phone — used as a timestamp fallback when the message body has
// no date/time captures of its own. Empty string is allowed.
func IngestOne(
	ctx context.Context,
	specStore *spec.Store,
	db *store.Store,
	sender, body, capturedAt string,
) Result {
	h, skeleton := fingerprint.Fingerprint(sender, body)
	res := Result{Fingerprint: h, Skeleton: skeleton}

	sp, ok := specStore.Get(h)
	if !ok {
		res.Outcome = OutcomeUnmatched
		return res
	}
	fields, err := spec.Execute(sp, body)
	if err != nil {
		res.Outcome = OutcomeExecuteFailed
		res.Err = err
		return res
	}
	tx, err := normalize.Normalize(sp, fields, capturedAt)
	if err != nil {
		res.Outcome = OutcomeNormalizeFailed
		res.Err = err
		return res
	}
	insertRes, err := db.Insert(ctx, store.MessageHash(sender, body), tx)
	if err != nil {
		// db errors are infra failures, not per-message issues — bubble up.
		res.Outcome = OutcomeExecuteFailed
		res.Err = fmt.Errorf("insert: %w", err)
		return res
	}
	res.Direction = tx.Direction
	res.Fields = fields
	if insertRes.Inserted {
		res.Outcome = OutcomeInserted
		res.RowID = insertRes.ID
	} else {
		res.Outcome = OutcomeDuplicate
	}
	return res
}

