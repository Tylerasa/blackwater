package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/Tylerasa/blackwater/internal/corpus"
	"github.com/Tylerasa/blackwater/internal/fingerprint"
	"github.com/Tylerasa/blackwater/internal/normalize"
	"github.com/Tylerasa/blackwater/internal/spec"
	ledgerstore "github.com/Tylerasa/blackwater/internal/store"
	"github.com/spf13/cobra"
)

func newGenerateCmd() *cobra.Command {
	var (
		input       string
		dbPath      string
		templates   string
		allowlist   []string
		limit       int
		dryRun      bool
		yes         bool
		targetFP    string
		maxAttempts int
		llm         string
		refit       bool
		refitOnly   bool
	)
	cmd := &cobra.Command{
		Use:   "generate",
		Short: "Generate parsing specs for unseen fingerprints via Claude",
		Long: `generate finds every fingerprint in the dump that is NOT yet in the
templates cache, picks one sample body per fingerprint, sends the skeleton +
sample to Claude, validates the returned spec against the sample, and saves
it to templates.json.

Each unseen fingerprint costs one Claude request (or a small number if retries are
needed). Templates cached from previous runs are skipped for free.

A spec must read up to 10 messages of its fingerprint, not just the
sample: match, fill every required field, and give values that can be
stored. The others are checked locally, and one is shown to Claude only
when a retry needs it. A cached spec that fails on some messages of its
own fingerprint is refitted the same way (--refit, on by default), and
the replacement must also read messages the old spec handled.
--refit-only fixes such specs without adding new ones.

Pass --db instead of --input to work from a ledger DB's pending queue: the
messages ` + "`ledger serve`" + ` or ` + "`ledger ingest`" + ` could not store yet, whether
no spec exists for them or the cached one fails on them. For a refit, the
messages the old spec handled come from the transactions stored under
that fingerprint. A running ` + "`ledger serve`" + ` then stores the queued
messages within a minute; otherwise run ` + "`ledger ingest --pending --db <db>`" + `.

By default it reaches Claude through the Claude Code CLI on this machine,
using the Claude plan you are logged in with. --llm api (or LEDGER_LLM=api)
uses the API with ANTHROPIC_API_KEY instead. Model defaults to Claude Haiku
4.5; override with LEDGER_MODEL if you want Sonnet or Opus.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runGenerate(cmd.Context(), cmd.OutOrStdout(), generateOpts{
				input:       input,
				dbPath:      dbPath,
				templates:   templates,
				allowlist:   allowlist,
				limit:       limit,
				dryRun:      dryRun,
				assumeYes:   yes,
				targetFP:    targetFP,
				maxAttempts: maxAttempts,
				llm:         llm,
				refit:       refit,
				refitOnly:   refitOnly,
			})
		},
	}
	cmd.Flags().StringVar(&input, "input", "", "SMS dump, Messages database or JSON folder (format is detected)")
	cmd.Flags().StringVar(&dbPath, "db", "", "use this ledger DB's pending queue instead of --input")
	cmd.Flags().StringVar(&templates, "templates", "templates/templates.json", "path to templates cache")
	cmd.Flags().StringSliceVar(&allowlist, "allowlist", nil, "override sender allowlist")
	cmd.Flags().IntVar(&limit, "limit", 0, "send at most N Claude requests (0 = no limit); reusing an existing spec doesn't count")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "generate but do NOT persist to templates.json")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the pre-flight confirmation prompt")
	cmd.Flags().StringVar(&targetFP, "fingerprint", "", "only generate for this specific fingerprint (hash prefix ok)")
	cmd.Flags().IntVar(&maxAttempts, "max-attempts", 3, "retry limit per template")
	cmd.Flags().StringVar(&llm, "llm", defaultLLM(), "how to reach Claude: claude-code (your logged-in plan) or api (ANTHROPIC_API_KEY)")
	cmd.Flags().BoolVar(&refit, "refit", true, "also replace cached specs that fail on some messages of their own fingerprint")
	cmd.Flags().BoolVar(&refitOnly, "refit-only", false, "only refit cached specs; don't generate new ones")
	return cmd
}

type generateOpts struct {
	input       string
	dbPath      string
	templates   string
	allowlist   []string
	limit       int
	dryRun      bool
	assumeYes   bool
	targetFP    string
	maxAttempts int
	llm         string
	refit       bool
	refitOnly   bool
}

// candidate is one fingerprint that needs a spec: unseen, or (refit) its
// cached spec fails on some of its messages.
type candidate struct {
	hash     string
	skeleton string
	sender   string
	sample   string   // shown to the model
	others   []string // checked locally; shown only if a retry needs one
	count    int      // messages the new spec would cover that aren't covered now
	refit    bool
	total    int // refit: all messages with this fingerprint
}

// maxSamples caps the messages kept per fingerprint for validation.
const maxSamples = 10

func runGenerate(ctx context.Context, w io.Writer, o generateOpts) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if (o.input == "") == (o.dbPath == "") {
		return fmt.Errorf("pass either --input or --db")
	}
	store, err := spec.Load(o.templates)
	if err != nil {
		return err
	}
	client, desc, err := newSpecClient(o.llm)
	if err != nil {
		return err
	}
	fmt.Fprintf(w, "llm: %s\n", desc)

	it, stored, err := openGenerateSource(ctx, o)
	if err != nil {
		return err
	}
	candidates, stats, err := collectCandidates(it, store, collectOpts{
		targetFP: o.targetFP, refit: o.refit || o.refitOnly, refitOnly: o.refitOnly, stored: stored,
	})
	if err != nil {
		return err
	}
	if stats.misfits > 0 {
		fmt.Fprintf(w, "note: %d messages have a cached spec that doesn't fit them; --refit=false leaves those specs alone\n", stats.misfits)
	}
	if stats.noAmount > 0 {
		fmt.Fprintf(w, "skipping %d messages in %d fingerprints with no amount: they can't be transactions\n", stats.noAmount, stats.noAmountFPs)
	}
	if len(candidates) == 0 {
		fmt.Fprintf(w, "nothing to do: %d messages, every fingerprint has a spec that fits\n", stats.total)
		return nil
	}
	// Biggest coverage win first. That also lets small cousins of a big
	// shape reuse the spec just generated for it.
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].count != candidates[j].count {
			return candidates[i].count > candidates[j].count
		}
		return candidates[i].hash < candidates[j].hash
	})

	var unseen, refits, unseenMsgs, refitMsgs int
	for _, c := range candidates {
		if c.refit {
			refits++
			refitMsgs += c.count
		} else {
			unseen++
			unseenMsgs += c.count
		}
	}
	fmt.Fprintf(w, "found %d unseen fingerprints covering %d messages, and %d specs to refit covering %d more\n",
		unseen, unseenMsgs, refits, refitMsgs)
	if o.limit > 0 {
		fmt.Fprintf(w, "this will send at most %d Claude requests (plus retries on failure).\n", o.limit)
	} else {
		fmt.Fprintln(w, "this will send one Claude request per fingerprint (plus retries on failure).")
	}
	fmt.Fprintln(w, "a fingerprint an existing spec already fits reuses it, without a request.")
	fmt.Fprintln(w, "one real sample message per template is sent to Claude — see docs/how-it-works.md, Privacy.")
	if o.dryRun {
		fmt.Fprintln(w, "--dry-run set: specs will NOT be persisted.")
	}
	if !o.assumeYes {
		if !confirm(w, "proceed?") {
			fmt.Fprintln(w, "aborted.")
			return nil
		}
	}

	reusable := newReusable(store)
	generated, reused, failed, deferred := 0, 0, 0, 0
	for i, c := range candidates {
		sp, ok := reusable.find(c)
		if !ok && o.limit > 0 && generated+failed >= o.limit {
			deferred++
			continue
		}
		if c.refit {
			fmt.Fprintf(w, "\n[%d/%d] fp=%s refit: cached spec fails on %d of %d messages, sender=%s\n",
				i+1, len(candidates), c.hash[:10], c.count, c.total, c.sender)
		} else {
			fmt.Fprintf(w, "\n[%d/%d] fp=%s count=%d sender=%s\n",
				i+1, len(candidates), c.hash[:10], c.count, c.sender)
		}
		fmt.Fprintf(w, "  skeleton: %s\n", truncate(c.skeleton, 100))

		if ok {
			reused++
			fmt.Fprintf(w, "  reused spec %s: it fits all %d checked messages\n", sp.Fingerprint[:10], 1+len(c.others))
			sp.Fingerprint = c.hash
		} else {
			sp, err = spec.Generate(ctx, spec.GenerateOptions{
				Fingerprint: c.hash,
				Skeleton:    c.skeleton,
				Sample:      c.sample,
				Others:      c.others,
				Sender:      c.sender,
				MaxAttempts: o.maxAttempts,
				Client:      client,
				Check:       normalises,
			})
			if err != nil {
				failed++
				fmt.Fprintf(w, "  FAILED: %v\n", err)
				continue
			}
			generated++
			fields, _ := spec.Execute(sp, c.sample)
			printGeneratedSpec(w, sp, fields)
			reusable.add(sp)
		}

		if !o.dryRun {
			sp.Sender = store.SenderSpelling(sp.Sender)
			store.Put(sp)
			if err := store.Save(o.templates); err != nil {
				return fmt.Errorf("save after fp %s: %w", c.hash[:10], err)
			}
		}
	}

	fmt.Fprintf(w, "\ndone: %d generated, %d reused, %d failed", generated, reused, failed)
	if deferred > 0 {
		fmt.Fprintf(w, ", %d left for a later run (--limit)", deferred)
	}
	fmt.Fprintf(w, ". templates cached: %d\n", store.Len())
	if o.dryRun {
		fmt.Fprintln(w, "(dry-run: nothing written)")
	}
	return nil
}

// reusable holds the cached specs a new fingerprint may borrow, compiled
// once and grouped by sender. Info specs are left out: a promo pattern
// that happened to fit would hide a transaction.
type reusable map[string][]*spec.Matcher

func newReusable(store *spec.Store) reusable {
	r := reusable{}
	for _, fp := range store.Fingerprints() {
		sp, _ := store.Get(fp)
		r.add(sp)
	}
	return r
}

func (r reusable) add(sp spec.Spec) {
	if sp.Direction == spec.DirectionInfo {
		return
	}
	if m, err := spec.NewMatcher(sp); err == nil {
		key := strings.ToUpper(strings.TrimSpace(sp.Sender))
		r[key] = append(r[key], m)
	}
}

// find returns a spec from c's sender that fits c's sample and every other
// message checked for it.
func (r reusable) find(c candidate) (spec.Spec, bool) {
	for _, m := range r[strings.ToUpper(strings.TrimSpace(c.sender))] {
		if m.Spec.Fingerprint == c.hash || m.Check(c.sample) != nil || normalises(m.Spec, c.sample) != nil {
			continue
		}
		fits := true
		for _, body := range c.others {
			if m.Check(body) != nil || normalises(m.Spec, body) != nil {
				fits = false
				break
			}
		}
		if fits {
			return m.Spec, true
		}
	}
	return spec.Spec{}, false
}

// defaultLLM is LEDGER_LLM, or claude-code when that's unset.
func defaultLLM() string {
	if v := os.Getenv("LEDGER_LLM"); v != "" {
		return v
	}
	return "claude-code"
}

// newSpecClient picks how generate reaches Claude, and describes the
// choice for the run header.
func newSpecClient(llm string) (spec.Client, string, error) {
	switch llm {
	case "claude-code":
		c, err := spec.NewClaudeCodeClient()
		if err != nil {
			return nil, "", err
		}
		return c, "claude-code (logged-in plan), model " + c.Model, nil
	case "api":
		c, err := spec.NewAnthropicClient()
		if err != nil {
			return nil, "", err
		}
		return c, "api (ANTHROPIC_API_KEY), model " + c.Model, nil
	default:
		return nil, "", fmt.Errorf("--llm must be claude-code or api, got %q", llm)
	}
}

// openGenerateSource returns the messages to look for unseen fingerprints
// in: a dump file, or the pending queue of a ledger DB. For a queue it also
// returns, per queued fingerprint, messages already stored under it: a
// refit must keep reading those, and the queue only holds the failures.
func openGenerateSource(ctx context.Context, o generateOpts) (*corpus.Iterator, map[string]storedSet, error) {
	if o.dbPath == "" {
		it, _, err := corpus.Open(o.input, o.allowlist)
		return it, nil, err
	}
	db, err := ledgerstore.Open(o.dbPath)
	if err != nil {
		return nil, nil, err
	}
	defer db.Close()
	records, err := pendingRecords(ctx, db)
	if err != nil {
		return nil, nil, err
	}
	stored := map[string]storedSet{}
	for _, r := range records {
		fp, _ := fingerprint.Fingerprint(r.Sender, r.Body)
		if _, done := stored[fp]; done {
			continue
		}
		msgs, total, err := db.StoredMessages(ctx, fp, maxSamples/2)
		if err != nil {
			return nil, nil, err
		}
		set := storedSet{total: total}
		for _, m := range msgs {
			set.bodies = append(set.bodies, m.Body)
		}
		stored[fp] = set
	}
	return corpus.FromRecords(records), stored, nil
}

// storedSet is what the ledger already holds for one fingerprint.
type storedSet struct {
	bodies []string // a few of their texts, newest first
	total  int      // transactions stored under it, with or without text
}

// normalises checks that the values sp reads from body can be stored, as
// ingest does after matching. Info specs are never stored.
func normalises(sp spec.Spec, body string) error {
	if sp.Direction == spec.DirectionInfo {
		return nil
	}
	fields, err := spec.Execute(sp, body)
	if err != nil {
		return err
	}
	_, err = normalize.Normalize(sp, fields, "")
	return err
}

// reads checks that sp turns body into a transaction the way ingest does:
// the pattern matches, every required field is filled, and the values can
// be stored. A spec that only matches leaves the message stuck in the
// pending queue.
func reads(sp spec.Spec, body string) error {
	if err := spec.Validate(sp, body); err != nil {
		return err
	}
	return normalises(sp, body)
}

type collectOpts struct {
	targetFP  string // only this fingerprint (prefix ok)
	refit     bool   // also return cached specs that fail on some of their messages
	refitOnly bool   // only those
	// stored holds messages the ledger already stored per fingerprint
	// (generate --db). A refit must keep reading them.
	stored map[string]storedSet
}

// fpGroup accumulates what collectCandidates learns about one fingerprint.
type fpGroup struct {
	sender, skeleton string
	count            int
	cached           bool
	fits, fails      []string // samples the cached spec fits / doesn't (unseen: all go in fits)
	failCount        int
}

// collectStats reports what collectCandidates saw besides candidates.
type collectStats struct {
	total       int // messages read
	misfits     int // messages failing their cached spec, not returned because refitting is off
	noAmount    int // messages without a spec or an amount: not transactions, not returned
	noAmountFPs int
}

// collectCandidates walks the source once and returns the fingerprints
// that need a spec.
func collectCandidates(it *corpus.Iterator, store *spec.Store, o collectOpts) ([]candidate, collectStats, error) {
	var st collectStats
	groups := map[string]*fpGroup{}
	for {
		r, ok := it.Next()
		if !ok {
			break
		}
		st.total++
		h, sk := fingerprint.Fingerprint(r.Sender, r.Body)
		if o.targetFP != "" && !strings.HasPrefix(h, o.targetFP) {
			continue
		}
		g := groups[h]
		if g == nil {
			g = &fpGroup{sender: r.Sender, skeleton: sk}
			_, g.cached = store.Get(h)
			groups[h] = g
		}
		g.count++
		sp, cached := store.Get(h)
		// Info specs are never executed, so they can't misfit.
		if !cached || sp.Direction == spec.DirectionInfo {
			if len(g.fits) < maxSamples {
				g.fits = append(g.fits, r.Body)
			}
			continue
		}
		if reads(sp, r.Body) == nil {
			if len(g.fits) < maxSamples/2 {
				g.fits = append(g.fits, r.Body)
			}
		} else {
			g.failCount++
			if len(g.fails) < maxSamples/2 {
				g.fails = append(g.fails, r.Body)
			}
		}
	}
	if err := it.Err(); err != nil {
		return nil, st, err
	}
	var out []candidate
	for h, g := range groups {
		switch {
		case !g.cached && !fingerprint.HasAmount(g.skeleton):
			st.noAmount += g.count
			st.noAmountFPs++
		case !g.cached:
			if !o.refitOnly {
				out = append(out, candidate{hash: h, skeleton: g.skeleton, sender: g.sender,
					sample: g.fits[0], others: g.fits[1:], count: g.count})
			}
		case g.failCount > 0:
			if !o.refit {
				st.misfits += g.failCount
				continue
			}
			// Lead with a failing message so the model sees the variant; the
			// ones the old spec fits guard against regressions.
			others := append(append([]string{}, g.fails[1:]...), g.fits...)
			total := g.count
			if s, ok := o.stored[h]; ok {
				others = append(others, s.bodies...)
				total += s.total
			}
			out = append(out, candidate{hash: h, skeleton: g.skeleton, sender: g.sender,
				sample: g.fails[0], others: others, count: g.failCount, refit: true, total: total})
		}
	}
	return out, st, nil
}

func printGeneratedSpec(w io.Writer, s spec.Spec, fields map[string]string) {
	fmt.Fprintf(w, "  direction: %s\n", s.Direction)
	fmt.Fprintf(w, "  pattern:   %s\n", truncate(s.Pattern, 120))
	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(w, "    %-14s = %q\n", k, fields[k])
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n-3] + "..."
}

func confirm(w io.Writer, prompt string) bool {
	fmt.Fprintf(w, "%s [y/N]: ", prompt)
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil {
		return false
	}
	line = strings.ToLower(strings.TrimSpace(line))
	return line == "y" || line == "yes"
}
