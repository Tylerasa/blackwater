package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/Tylerasa/blackwater/internal/report"
	"github.com/Tylerasa/blackwater/internal/store"
	"github.com/spf13/cobra"
)

func newSumCmd() *cobra.Command {
	var (
		dbPath string
		since  string
		until  string
		owner  string
	)
	cmd := &cobra.Command{
		Use:   "sum",
		Short: "Show what you spent, received and moved, as the dashboard counts it",
		Long: `sum prints the dashboard's totals for the whole ledger or a date range:
money spent, money received, charges, and money moved between your own
accounts (which is in neither spent nor received). Transactions you marked
"don't count" are left out, like on the dashboard.

--since / --until bound the range (inclusive), as 2025-02-01. Your name
(--owner or LEDGER_OWNER) lets transfers to and from you be recognised.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runSum(cmd.Context(), cmd.OutOrStdout(), sumOpts{
				dbPath: dbPath, since: since, until: until,
				owner: report.ParseOwner(firstNonEmpty(owner, os.Getenv("LEDGER_OWNER"))),
			})
		},
	}
	cmd.Flags().StringVar(&dbPath, "db", "", "path to SQLite ledger DB")
	cmd.Flags().StringVar(&since, "since", "", "first day (inclusive), e.g. 2025-02-01")
	cmd.Flags().StringVar(&until, "until", "", "last day (inclusive), e.g. 2025-02-28")
	cmd.Flags().StringVar(&owner, "owner", "", "your full name, to recognise transfers between your own accounts (or set LEDGER_OWNER)")
	_ = cmd.MarkFlagRequired("db")
	return cmd
}

type sumOpts struct {
	dbPath string
	since  string
	until  string
	owner  report.Owner
}

func runSum(ctx context.Context, w io.Writer, o sumOpts) error {
	if ctx == nil {
		ctx = context.Background()
	}
	for flag, v := range map[string]string{"--since": o.since, "--until": o.until} {
		if v == "" {
			continue
		}
		if _, err := time.Parse("2006-01-02", v); err != nil {
			return fmt.Errorf("%s: %q is not a date like 2025-02-01", flag, v)
		}
	}

	db, err := store.Open(o.dbPath)
	if err != nil {
		return err
	}
	defer db.Close()
	txs, err := db.Transactions(ctx)
	if err != nil {
		return err
	}
	l := report.BuildList(txs, time.Now(), o.owner, report.ListFilter{From: o.since, To: o.until, Limit: 1})
	t := l.Totals

	span := "all time"
	switch {
	case o.since != "" && o.until != "":
		span = o.since + " to " + o.until
	case o.since != "":
		span = "since " + o.since
	case o.until != "":
		span = "up to " + o.until
	}
	fmt.Fprintf(w, "%s: %d transactions\n\n", span, l.Count)
	fmt.Fprintf(w, "spent                  GHS %14s\n", ghs(t.Out))
	fmt.Fprintf(w, "received               GHS %14s\n", ghs(t.In))
	fmt.Fprintf(w, "net                    GHS %14s\n", ghs(t.In-t.Out))
	fmt.Fprintf(w, "charges (in spent)     GHS %14s\n", ghs(t.Fees))
	fmt.Fprintf(w, "between your accounts  GHS %14s\n", ghs(t.Moved))
	return nil
}

func ghs(p int64) string {
	sign := ""
	if p < 0 {
		sign = "-"
		p = -p
	}
	whole := fmt.Sprintf("%d", p/100)
	for i := len(whole) - 3; i > 0; i -= 3 {
		whole = whole[:i] + "," + whole[i:]
	}
	return fmt.Sprintf("%s%s.%02d", sign, whole, p%100)
}
