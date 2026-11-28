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
	// OutcomeUnmatched means no cached spec matches the fingerprint. The
	// message is kept in the pending table.
	OutcomeUnmatched Outcome = iota
	// OutcomeExecuteFailed means the spec matched by fingerprint but its
	// regex did not match the body (drift between generation and now).
	// The message is kept in the pending table.
	OutcomeExecuteFailed
	// OutcomeNormalizeFailed means fields extracted but normalisation
	// choked (e.g. unparseable amount for a required field). The message
	// is kept in the pending table.
	OutcomeNormalizeFailed
	// OutcomeInserted means a new transaction row was persisted.
	OutcomeInserted
	// OutcomeDuplicate means the message hash was already in the DB.
	OutcomeDuplicate
	// OutcomeIgnored means the message isn't a transaction, so nothing was
	// stored: its spec marks the template as info (promo, login code,
	// notice), or it has no spec and no amount at all.
	OutcomeIgnored
	// OutcomeStoreFailed means the DB itself failed. Unlike the outcomes
	// above, this is an infra problem, not something about the message.
	OutcomeStoreFailed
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
	case OutcomeIgnored:
		return "ignored"
	case OutcomeStoreFailed:
		return "store_failed"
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
	Err         error // set for OutcomeExecuteFailed / OutcomeNormalizeFailed / OutcomeStoreFailed

	// RowID and Fields are populated on OutcomeInserted or
	// OutcomeDuplicate; Direction on those and OutcomeIgnored.
	RowID     int64
	Direction spec.Direction
	Fields    map[string]string
}

// IngestOne is the workhorse. Given a spec store, a db store, and one raw
// (sender, body, capturedAt) triple, it fingerprints, looks up a spec,
// executes it, normalises the fields, and INSERT-OR-IGNOREs into the DB.
// A message that can't become a transaction yet goes to the pending table
// instead; one that later succeeds is removed from it.
//
// capturedAt is the timestamp that came with the message (epoch ms from
// an XML dump, RFC 3339 from the phone, or the text export's date line) —
// used as a timestamp fallback when the message body has no date/time
// captures of its own. Empty string is allowed.
func IngestOne(
	ctx context.Context,
	specStore *spec.Store,
	db *store.Store,
	sender, body, capturedAt string,
) Result {
	h, skeleton := fingerprint.Fingerprint(sender, body)
	res := Result{Fingerprint: h, Skeleton: skeleton}
	msgHash := store.MessageHash(sender, body)

	// queue records a message we couldn't store so it isn't lost.
	queue := func(o Outcome, cause error) Result {
		p := store.PendingMessage{
			MessageHash: msgHash,
			Fingerprint: h,
			Sender:      sender,
			Body:        body,
			CapturedAt:  capturedAt,
			Reason:      o.String(),
		}
		if cause != nil {
			p.Error = cause.Error()
		}
		if err := db.Queue(ctx, p); err != nil {
			res.Outcome = OutcomeStoreFailed
			res.Err = err
			return res
		}
		res.Outcome = o
		res.Err = cause
		return res
	}

	// ignore records that the message isn't a transaction, clearing it from
	// the pending queue if an earlier pass put it there.
	ignore := func() Result {
		if err := db.Dequeue(ctx, msgHash); err != nil {
			res.Outcome = OutcomeStoreFailed
			res.Err = err
			return res
		}
		res.Outcome = OutcomeIgnored
		return res
	}

	sp, ok := specStore.Get(h)
	if !ok {
		if !fingerprint.HasAmount(skeleton) {
			// Without an amount it can't move money, so there is nothing to
			// wait for a template for.
			return ignore()
		}
		return queue(OutcomeUnmatched, nil)
	}
	if sp.Direction == spec.DirectionInfo {
		res.Direction = sp.Direction
		return ignore()
	}
	fields, err := spec.Execute(sp, body)
	if err != nil {
		return queue(OutcomeExecuteFailed, err)
	}
	tx, err := normalize.Normalize(sp, fields, capturedAt)
	if err != nil {
		return queue(OutcomeNormalizeFailed, err)
	}
	tx.Body = body
	insertRes, err := db.Insert(ctx, msgHash, tx)
	if err != nil {
		res.Outcome = OutcomeStoreFailed
		res.Err = fmt.Errorf("insert: %w", err)
		return res
	}
	if err := db.Dequeue(ctx, msgHash); err != nil {
		res.Outcome = OutcomeStoreFailed
		res.Err = err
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
