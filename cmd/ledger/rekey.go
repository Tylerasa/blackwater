package main

import (
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/Tylerasa/blackwater/internal/corpus"
	"github.com/Tylerasa/blackwater/internal/fingerprint"
	"github.com/Tylerasa/blackwater/internal/spec"
	"github.com/spf13/cobra"
)

func newRekeyCmd() *cobra.Command {
	var (
		input     string
		templates string
		allowlist []string
		dryRun    bool
	)
	cmd := &cobra.Command{
		Use:   "rekey",
		Short: "Re-file cached specs under the current fingerprint rules",
		Long: `rekey is for after the fingerprint rules change. Cached specs are keyed by
fingerprint, so a rule change leaves them under keys no message produces
any more. rekey groups the messages in --input by their current
fingerprint and, for every group without a spec, looks for a cached spec
from the same sender whose pattern validates against every sample in the
group. A match is copied under the new key. Old keys that no message
produces any more and that were re-filed are removed.

Nothing leaves the machine; no LLM is involved.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runRekey(cmd.OutOrStdout(), input, templates, allowlist, dryRun)
		},
	}
	cmd.Flags().StringVar(&input, "input", "", "path to SMS dump (any format ledger reads)")
	cmd.Flags().StringVar(&templates, "templates", "templates/templates.json", "path to templates cache")
	cmd.Flags().StringSliceVar(&allowlist, "allowlist", nil, "override sender allowlist")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "report what would change without saving")
	_ = cmd.MarkFlagRequired("input")
	return cmd
}

// rekeySamples caps how many bodies of a group a spec must validate
// against; enough to catch a pattern that only fits one variant.
const rekeySamples = 10

type rekeyGroup struct {
	sender  string
	samples []string
	count   int
}

func runRekey(w io.Writer, input, templatesPath string, allowlist []string, dryRun bool) error {
	store, err := spec.Load(templatesPath)
	if err != nil {
		return err
	}
	it, _, err := corpus.Open(input, allowlist)
	if err != nil {
		return err
	}
	groups := map[string]*rekeyGroup{}
	total := 0
	for {
		r, ok := it.Next()
		if !ok {
			break
		}
		total++
		h, _ := fingerprint.Fingerprint(r.Sender, r.Body)
		g := groups[h]
		if g == nil {
			g = &rekeyGroup{sender: r.Sender}
			groups[h] = g
		}
		g.count++
		if len(g.samples) < rekeySamples {
			g.samples = append(g.samples, r.Body)
		}
	}
	if err := it.Err(); err != nil {
		return err
	}

	bySender := map[string][]spec.Spec{}
	for _, fp := range store.Fingerprints() {
		sp, _ := store.Get(fp)
		key := strings.ToUpper(strings.TrimSpace(sp.Sender))
		bySender[key] = append(bySender[key], sp)
	}

	coveredBefore := 0
	hashes := make([]string, 0, len(groups))
	for h, g := range groups {
		hashes = append(hashes, h)
		if _, ok := store.Get(h); ok {
			coveredBefore += g.count
		}
	}
	sort.Strings(hashes)

	used := map[string]bool{}
	rekeyed, rekeyedMsgs := 0, 0
	for _, h := range hashes {
		g := groups[h]
		if _, ok := store.Get(h); ok {
			continue
		}
		for _, sp := range bySender[strings.ToUpper(strings.TrimSpace(g.sender))] {
			if !fitsAll(sp, g.samples) {
				continue
			}
			moved := sp
			moved.Fingerprint = h
			store.Put(moved)
			used[sp.Fingerprint] = true
			rekeyed++
			rekeyedMsgs += g.count
			fmt.Fprintf(w, "rekey %s -> %s  %dx %s\n", sp.Fingerprint[:10], h[:10], g.count, g.sender)
			break
		}
	}
	removed := 0
	for old := range used {
		if groups[old] == nil {
			store.Delete(old)
			removed++
		}
	}

	fmt.Fprintf(w, "\nmessages        : %d in %d fingerprints\n", total, len(groups))
	fmt.Fprintf(w, "covered before  : %d (%.1f%%)\n", coveredBefore, pct(coveredBefore, total))
	fmt.Fprintf(w, "re-filed        : %d fingerprints covering %d messages\n", rekeyed, rekeyedMsgs)
	fmt.Fprintf(w, "covered after   : %d (%.1f%%)\n", coveredBefore+rekeyedMsgs, pct(coveredBefore+rekeyedMsgs, total))
	fmt.Fprintf(w, "stale keys gone : %d\n", removed)
	if dryRun {
		fmt.Fprintln(w, "(dry-run: nothing written)")
		return nil
	}
	return store.Save(templatesPath)
}

// fitsAll reports whether sp validates against every sample body.
func fitsAll(sp spec.Spec, samples []string) bool {
	for _, body := range samples {
		if spec.Validate(sp, body) != nil {
			return false
		}
	}
	return len(samples) > 0
}

func pct(n, total int) float64 {
	if total == 0 {
		return 0
	}
	return 100 * float64(n) / float64(total)
}
