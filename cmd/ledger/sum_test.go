package main

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Tylerasa/blackwater/internal/normalize"
	"github.com/Tylerasa/blackwater/internal/report"
	"github.com/Tylerasa/blackwater/internal/spec"
	"github.com/Tylerasa/blackwater/internal/store"
)

// sum must count like the dashboard: transfers to yourself go to "between
// your accounts", excluded rows count nowhere, and the range is by day.
func TestSumCountsLikeTheDashboard(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "ledger.db")
	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	at := func(day string) time.Time {
		ts, err := time.ParseInLocation("2006-01-02 15:04", day+" 12:00", time.Local)
		if err != nil {
			t.Fatal(err)
		}
		return ts
	}
	rows := []normalize.Transaction{
		{Sender: "MobileMoney", Timestamp: at("2026-01-05"), Direction: spec.DirectionDebit, Amount: 10000, Fee: 50, Counterparty: "City Shop"},
		{Sender: "MobileMoney", Timestamp: at("2026-01-06"), Direction: spec.DirectionCredit, Amount: 25000, Counterparty: "Employer Ltd"},
		{Sender: "Ecobank", Timestamp: at("2026-01-07"), Direction: spec.DirectionDebit, Amount: 40000, Fee: 100, Counterparty: "JOHN DOE"},
		{Sender: "MobileMoney", Timestamp: at("2026-01-08"), Direction: spec.DirectionDebit, Amount: 9900, Counterparty: "City Shop"},
		{Sender: "MobileMoney", Timestamp: at("2026-02-01"), Direction: spec.DirectionDebit, Amount: 70000, Counterparty: "Landlord Ltd"},
	}
	for i, tx := range rows {
		tx.Currency = "GHS"
		tx.Fingerprint = "fp"
		res, err := db.Insert(ctx, string(rune('a'+i)), tx)
		if err != nil {
			t.Fatal(err)
		}
		if i == 3 { // the owner said not to count this one
			if err := db.SetExcluded(ctx, res.ID, true); err != nil {
				t.Fatal(err)
			}
		}
	}
	db.Close()

	var out bytes.Buffer
	err = runSum(ctx, &out, sumOpts{dbPath: dbPath, since: "2026-01-01", until: "2026-01-31", owner: report.ParseOwner("John Doe")})
	if err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{
		"2026-01-01 to 2026-01-31: 4 transactions",
		"spent                  GHS         101.50", // 100.00 + its fee, and the transfer's fee
		"received               GHS         250.00",
		"net                    GHS         148.50",
		"charges (in spent)     GHS           1.50",
		"between your accounts  GHS         400.00",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}

	if err := runSum(ctx, &out, sumOpts{dbPath: dbPath, since: "January"}); err == nil {
		t.Error("a bad --since was accepted")
	}
}

func TestGHS(t *testing.T) {
	for p, want := range map[int64]string{0: "0.00", 5: "0.05", 123456789: "1,234,567.89", -100050: "-1,000.50"} {
		if got := ghs(p); got != want {
			t.Errorf("ghs(%d) = %q, want %q", p, got, want)
		}
	}
}
