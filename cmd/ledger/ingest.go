package main

import (
	"context"
	"fmt"
	"io"
	"sort"

	"github.com/Tylerasa/blackwater/internal/corpus"
	"github.com/Tylerasa/blackwater/internal/pipeline"
	"github.com/Tylerasa/blackwater/internal/spec"
	"github.com/Tylerasa/blackwater/internal/store"
	"github.com/spf13/cobra"
)

func newIngestCmd() *cobra.Command {
	var (
		input     string
		templates string
		allowlist []string
		dbPath    string
		pending   bool
	)
	cmd := &cobra.Command{
		Use:   "ingest",
		Short: "Parse a dump and insert transactions into the SQLite store",
		Long: `ingest is the pipeline for putting messages into your personal ledger DB:
walk the dump, apply cached specs, normalise each match, and INSERT OR IGNORE
into the store. Re-running on the same dump is safe — the (sender, body) hash
key means duplicates are skipped, not appended.

Messages no spec can parse yet go to the DB's pending queue. After
` + "`ledger generate --db`" + ` has written specs for them, run with --pending
instead of --input to retry the queue.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runIngest(cmd.Context(), cmd.OutOrStdout(), ingestOpts{
				input: input, templates: templates, allowlist: allowlist, dbPath: dbPath, pending: pending,
			})
		},
	}
	cmd.Flags().StringVar(&input, "input", "", "SMS dump, Messages database or JSON folder (format is detected)")
	cmd.Flags().StringVar(&templates, "templates", "templates/templates.json", "path to templates cache")
	cmd.Flags().StringSliceVar(&allowlist, "allowlist", nil, "override sender allowlist")
	cmd.Flags().StringVar(&dbPath, "db", "", "path to SQLite ledger DB (will be created)")
	cmd.Flags().BoolVar(&pending, "pending", false, "retry the DB's pending queue instead of reading --input")
	_ = cmd.MarkFlagRequired("db")
	return cmd
}

type ingestOpts struct {
	input     string
	templates string
	allowlist []string
	dbPath    string
	pending   bool
}

func runIngest(ctx context.Context, w io.Writer, o ingestOpts) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if (o.input == "") == !o.pending {
		return fmt.Errorf("pass either --input or --pending")
	}
	specStore, err := spec.Load(o.templates)
	if err != nil {
		return err
	}
	if specStore.Len() == 0 {
		if o.pending {
			return fmt.Errorf("no cached specs; run `ledger generate --db %s` first", o.dbPath)
		}
		return fmt.Errorf("no cached specs; run `ledger generate --input %s` first", o.input)
	}

	db, err := store.Open(o.dbPath)
	if err != nil {
		return err
	}
	defer db.Close()

	var it *corpus.Iterator
	if o.pending {
		records, err := pendingRecords(ctx, db)
		if err != nil {
			return err
		}
		it = corpus.FromRecords(records)
	} else {
		it, _, err = corpus.Open(o.input, o.allowlist)
		if err != nil {
			return err
		}
	}

	var (
		total, matched, inserted, skipped, ignored int
		pipelineErrors                             []string
		unmatched                                  = map[string]int{}
	)
	for {
		r, ok := it.Next()
		if !ok {
			break
		}
		total++
		res := pipeline.IngestOne(ctx, specStore, db, r.Sender, r.Body, r.Date)
		switch res.Outcome {
		case pipeline.OutcomeUnmatched:
			unmatched[res.Fingerprint]++
		case pipeline.OutcomeExecuteFailed, pipeline.OutcomeNormalizeFailed:
			pipelineErrors = append(pipelineErrors,
				fmt.Sprintf("%s fp=%s: %v", res.Outcome, res.Fingerprint[:10], res.Err))
		case pipeline.OutcomeInserted:
			matched++
			inserted++
		case pipeline.OutcomeDuplicate:
			matched++
			skipped++
		case pipeline.OutcomeIgnored:
			ignored++
		case pipeline.OutcomeStoreFailed:
			return res.Err
		}
	}
	if err := it.Err(); err != nil {
		return err
	}

	fmt.Fprintf(w, "db             : %s\n", o.dbPath)
	fmt.Fprintf(w, "total messages : %d\n", total)
	fmt.Fprintf(w, "matched        : %d\n", matched)
	fmt.Fprintf(w, "inserted       : %d\n", inserted)
	fmt.Fprintf(w, "already stored : %d\n", skipped)
	fmt.Fprintf(w, "not transactions: %d\n", ignored)
	fmt.Fprintf(w, "unmatched      : %d messages across %d fingerprints\n",
		sumUnmatched(unmatched), len(unmatched))
	if len(pipelineErrors) > 0 {
		fmt.Fprintf(w, "pipeline errs  : %d\n", len(pipelineErrors))
		for _, e := range pipelineErrors {
			fmt.Fprintln(w, "  ", e)
		}
	}
	if n, err := db.Count(ctx); err == nil {
		fmt.Fprintf(w, "total in db    : %d\n", n)
	}
	if n, err := db.PendingCount(ctx); err == nil && n > 0 {
		fmt.Fprintf(w, "pending in db  : %d (run `ledger generate --db %s`, then `ledger ingest --pending --db %s`)\n",
			n, o.dbPath, o.dbPath)
	}
	if len(unmatched) > 0 {
		fmt.Fprintln(w, "unmatched fingerprints (top by frequency):")
		type kv struct {
			h string
			c int
		}
		xs := make([]kv, 0, len(unmatched))
		for h, c := range unmatched {
			xs = append(xs, kv{h, c})
		}
		sort.Slice(xs, func(i, j int) bool { return xs[i].c > xs[j].c })
		for i, x := range xs {
			if i >= 5 {
				break
			}
			fmt.Fprintf(w, "  %dx %s\n", x.c, x.h[:10])
		}
	}
	return nil
}

// pendingRecords reads the DB's pending queue as corpus records, so
// ingest and generate can walk it like any other dump.
func pendingRecords(ctx context.Context, db *store.Store) ([]corpus.Record, error) {
	ps, err := db.Pending(ctx)
	if err != nil {
		return nil, err
	}
	records := make([]corpus.Record, len(ps))
	for i, p := range ps {
		records[i] = corpus.Record{Sender: p.Sender, Body: p.Body, Date: p.CapturedAt}
	}
	return records, nil
}

func sumUnmatched(m map[string]int) int {
	n := 0
	for _, v := range m {
		n += v
	}
	return n
}
