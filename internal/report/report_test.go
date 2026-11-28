package report

import (
	"testing"
	"time"

	"github.com/Tylerasa/blackwater/internal/normalize"
	"github.com/Tylerasa/blackwater/internal/spec"
)

var accra = time.FixedZone("GMT", 0)

func tx(ts string, sender string, dir spec.Direction, amount, fee, balance int64, who string) normalize.Transaction {
	t, err := time.Parse(time.RFC3339, ts)
	if err != nil {
		panic(err)
	}
	return normalize.Transaction{Sender: sender, Timestamp: t, Direction: dir, Amount: amount, Fee: fee, Balance: balance, Counterparty: who}
}

func TestBuild(t *testing.T) {
	now := time.Date(2026, 11, 26, 18, 0, 0, 0, accra)
	txs := []normalize.Transaction{
		// Before the chart window: sets the opening MoMo balance.
		tx("2026-10-01T09:00:00Z", "MobileMoney", spec.DirectionCredit, 10_000, 0, 40_000, "JOHN DOE"),
		tx("2026-11-20T08:00:00Z", "ECOBANK", spec.DirectionCredit, 500_000, 0, 600_000, "ACME LTD"),
		// Two spellings of the same MoMo account.
		tx("2026-11-24T12:00:00Z", "MTN MoMo", spec.DirectionDebit, 5_000, 38, 34_962, "CORNER SHOP"),
		// A message without a stated balance must not wipe the known one.
		tx("2026-11-25T12:00:00Z", "MobileMoney", spec.DirectionFee, 100, 0, 0, ""),
		tx("2026-11-26T11:27:13Z", "MobileMoney", spec.DirectionDebit, 5_000, 38, 29_924, "JANE DOE"),
	}
	s := Build(txs, now, Options{Days: 10})

	if s.Balance == nil || *s.Balance != 600_000+29_924 {
		t.Fatalf("balance: got %v, want %d", s.Balance, 600_000+29_924)
	}
	if len(s.Accounts) != 2 || s.Accounts[0].Name != "Ecobank" || s.Accounts[1].Name != "MTN MoMo" {
		t.Fatalf("accounts: %+v", s.Accounts)
	}
	if s.Accounts[1].Count != 4 {
		t.Errorf("MobileMoney and MTN MoMo should be one account with 4 transactions, got %d", s.Accounts[1].Count)
	}

	if len(s.Days) != 10 || s.Days[0].Date != "2026-11-17" || s.Days[9].Date != "2026-11-26" {
		t.Fatalf("days: first %s last %s (len %d)", s.Days[0].Date, s.Days[len(s.Days)-1].Date, len(s.Days))
	}
	wantBal := map[string]int64{
		"2026-11-17": 40_000,           // opening MoMo balance carried in
		"2026-11-20": 40_000 + 600_000, // Ecobank appears
		"2026-11-24": 34_962 + 600_000,
		"2026-11-25": 34_962 + 600_000, // fee row stated no balance
		"2026-11-26": 29_924 + 600_000,
	}
	for _, d := range s.Days {
		if want, ok := wantBal[d.Date]; ok && (d.Balance == nil || *d.Balance != want) {
			t.Errorf("%s balance: got %v, want %d", d.Date, d.Balance, want)
		}
	}
	last := s.Days[9]
	if last.Out != 5_038 || last.In != 0 || last.Fees != 38 {
		t.Errorf("today in/out/fees: got %d/%d/%d, want 0/5038/38 (fees count as out too)", last.In, last.Out, last.Fees)
	}

	if s.Month.In != 500_000 || s.Month.Out != 5_038+100+5_038 || s.Month.Fees != 38+100+38 || s.Month.Count != 4 {
		t.Errorf("month: %+v", s.Month)
	}
	if s.Change == nil || s.Change.Since != "2026-11-17" || s.Change.Amount != 629_924-40_000 {
		t.Errorf("change: %+v", s.Change)
	}
	if len(s.Recent) != 5 || s.Recent[0].Counterparty != "JANE DOE" || s.Recent[0].Account != "MTN MoMo" {
		t.Errorf("recent should be newest first: %+v", s.Recent[0])
	}
}

func TestBuildEmpty(t *testing.T) {
	s := Build(nil, time.Date(2026, 11, 26, 0, 0, 0, 0, accra), Options{})
	if s.Balance != nil || s.Change != nil || len(s.Days) != 30 || s.Days[0].Balance != nil {
		t.Errorf("empty ledger should have no balance and empty days: %+v", s)
	}
	if s.Accounts == nil || s.Recent == nil {
		t.Error("lists must be empty, not null, so clients can iterate them")
	}
}

func TestDemoFillsTheChart(t *testing.T) {
	now := time.Date(2026, 11, 26, 18, 0, 0, 0, accra)
	a, b := Demo(now), Demo(now)
	if len(a) == 0 || len(a) != len(b) || a[len(a)-1].Balance != b[len(b)-1].Balance || !a[len(a)-1].Timestamp.Equal(b[len(b)-1].Timestamp) {
		t.Fatal("demo data must be non-empty and deterministic")
	}
	s := Build(a, now, Options{})
	if len(s.Accounts) != 2 || s.Balance == nil {
		t.Fatalf("demo should produce two accounts with balances: %+v", s.Accounts)
	}
	for _, d := range s.Days {
		if d.Balance == nil {
			t.Fatalf("%s has no balance", d.Date)
		}
	}
	if s.Month.Out == 0 || s.Month.In == 0 {
		t.Errorf("demo month should have money in and out: %+v", s.Month)
	}
}

func TestBuildRanges(t *testing.T) {
	now := time.Date(2026, 11, 26, 18, 0, 0, 0, accra)
	txs := []normalize.Transaction{
		tx("2025-02-09T09:00:00Z", "MobileMoney", spec.DirectionCredit, 10_000, 0, 10_000, "JOHN DOE"),
		tx("2026-11-20T08:00:00Z", "MobileMoney", spec.DirectionDebit, 2_000, 0, 8_000, "SHOP"),
		tx("2026-11-24T08:00:00Z", "MobileMoney", spec.DirectionDebit, 1_000, 0, 7_000, "SHOP"),
		tx("2026-11-26T08:00:00Z", "MobileMoney", spec.DirectionCredit, 500, 0, 7_500, "JANE DOE"),
	}
	cases := []struct {
		r      Range
		bucket string
		bars   int
		first  string
	}{
		{Range1M, "day", 30, "2026-10-28"},
		{Range3M, "week", 13, "2026-08-28"},
		{Range1Y, "week", 52, "2025-11-28"},
		{RangeAll, "month", 22, "2025-02-01"},
	}
	for _, c := range cases {
		s := Build(txs, now, Options{Range: c.r})
		if s.Bucket != c.bucket || len(s.Days) != c.bars || s.Days[0].Date != c.first {
			t.Errorf("%s: bucket %s, %d bars from %s; want %s, %d from %s", c.r, s.Bucket, len(s.Days), s.Days[0].Date, c.bucket, c.bars, c.first)
			continue
		}
		last := s.Days[len(s.Days)-1]
		if last.To != "2026-11-26" || last.Balance == nil || *last.Balance != 7_500 {
			t.Errorf("%s: the last bar should end today at the current balance: %+v", c.r, last)
		}
		// The three November transactions are inside every range.
		if s.Period.Out < 3_000 || s.Period.In < 500 {
			t.Errorf("%s: period totals %+v miss November", c.r, s.Period)
		}
	}

	week := Build(txs, now, Options{Range: Range3M})
	lastWeek := week.Days[len(week.Days)-1] // 20–26 Nov
	if lastWeek.Date != "2026-11-20" || lastWeek.Out != 3_000 || lastWeek.In != 500 {
		t.Errorf("last week should hold the 20, 24 and 26 Nov transactions: %+v", lastWeek)
	}
	all := Build(txs, now, Options{Range: RangeAll})
	if all.Days[0].In != 10_000 || all.Days[0].To != "2025-02-28" {
		t.Errorf("first month bar should hold February 2025's credit: %+v", all.Days[0])
	}
	if all.Period.In != 10_500 || all.Change == nil || all.Change.Since != "2025-02-28" {
		t.Errorf("All covers everything and measures change from the first month: %+v %+v", all.Period, all.Change)
	}
	if ParseRange("1Y") != Range1Y || ParseRange("bogus") != Range1M {
		t.Error("ParseRange should accept any case and default to 1m")
	}
}
