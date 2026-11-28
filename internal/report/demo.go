package report

import (
	"fmt"
	"time"

	"github.com/Tylerasa/blackwater/internal/normalize"
	"github.com/Tylerasa/blackwater/internal/spec"
)

// Demo returns about four months of made-up transactions ending at now,
// so the dashboard can be seen working before the ledger has history.
// It is deterministic: the same now gives the same data. Every name is
// invented.
func Demo(now time.Time) []normalize.Transaction {
	r := lcg(20251126)
	loc := now.Location()
	start := dayStart(now, loc).AddDate(0, 0, -120)
	bal := map[string]int64{"MobileMoney": 42_500, "ECOBANK": 1_250_000}
	var out []normalize.Transaction

	add := func(t time.Time, sender string, dir spec.Direction, amount, fee int64, who string) {
		if t.After(now) {
			return
		}
		switch dir {
		case spec.DirectionCredit:
			bal[sender] += amount - fee
		default:
			if bal[sender] < amount+fee {
				return // can't spend money the account doesn't have
			}
			bal[sender] -= amount + fee
		}
		out = append(out, normalize.Transaction{
			ID:           int64(len(out) + 1),
			Body:         demoBody(sender, dir, amount, fee, bal[sender], who),
			Fingerprint:  "demo",
			Sender:       sender,
			Timestamp:    t.UTC(),
			Direction:    dir,
			Amount:       amount,
			Currency:     "GHS",
			Counterparty: who,
			Reference:    "DEMO",
			Balance:      bal[sender],
			Fee:          fee,
		})
	}
	at := func(day time.Time, hour int) time.Time {
		return day.Add(time.Duration(hour)*time.Hour + time.Duration(r.n(59))*time.Minute)
	}
	momoFee := func(amount int64) int64 { return min(amount*75/10_000, 1_000) }

	shops := []string{"Corner Shop", "City Supermarket", "Waakye Spot", "Ride Share", "Pharmacy"}
	people := []string{"JOHN DOE", "JANE DOE", "AMA DEMO", "KOFI SAMPLE"}
	for d := 0; d <= 120; d++ {
		day := start.AddDate(0, 0, d)
		if day.Day() == 25 {
			add(at(day, 9), "ECOBANK", spec.DirectionCredit, 650_000, 0, "ACME LTD PAYROLL")
		}
		if day.Day() == 26 || day.Day() == 10 {
			amt := int64(80_000 + r.n(40_000))
			add(at(day, 10), "ECOBANK", spec.DirectionDebit, amt, 0, "TRANSFER TO MOMO")
			add(at(day, 10), "MobileMoney", spec.DirectionCredit, amt, 0, "ECOBANK GHANA")
		}
		if day.Day() == 1 {
			add(at(day, 8), "ECOBANK", spec.DirectionDebit, 250_000, 0, "RENT STANDING ORDER")
		}
		if r.n(7) < 3 {
			add(at(day, 13), "ECOBANK", spec.DirectionDebit, int64(4_000+r.n(30_000)), 0, "POS "+shops[r.n(len(shops))])
		}
		for k := r.n(4); k > 0; k-- {
			amt := int64(500 + r.n(9_500))
			add(at(day, 7+r.n(14)), "MobileMoney", spec.DirectionDebit, amt, momoFee(amt), shops[r.n(len(shops))])
		}
		if r.n(10) == 0 {
			amt := int64(5_000 + r.n(45_000))
			add(at(day, 18), "MobileMoney", spec.DirectionDebit, amt, momoFee(amt), people[r.n(len(people))])
		}
		if r.n(12) == 0 {
			add(at(day, 16), "MobileMoney", spec.DirectionCredit, int64(2_000+r.n(30_000)), 0, people[r.n(len(people))])
		}
		if day.Day()%7 == 3 {
			add(at(day, 20), "MobileMoney", spec.DirectionDebit, 1_000, 0, "MTN Airtime")
		}
		if day.Day() == 15 {
			add(at(day, 19), "MobileMoney", spec.DirectionDebit, 20_000, momoFee(20_000), "ECG Prepaid")
		}
	}
	return out
}

// DemoTransaction returns the sample transaction with the given ID, as
// Demo(now) numbers them.
func DemoTransaction(now time.Time, id int64) (normalize.Transaction, bool) {
	txs := Demo(now)
	if id < 1 || id > int64(len(txs)) {
		return normalize.Transaction{}, false
	}
	return txs[id-1], true
}

// demoBody writes an SMS in the shape the real senders use, so the
// transaction view's Message tab has something to show.
func demoBody(sender string, dir spec.Direction, amount, fee, balance int64, who string) string {
	g := func(p int64) string { return pesewasToGHS(p) }
	if sender == "ECOBANK" {
		verb := "Debited from"
		if dir == spec.DirectionCredit {
			verb = "Credited to"
		}
		return fmt.Sprintf("GHS %s %s ac ***0000 REF:DEMO %s. Your Available Balance is GHS %s. NEVER Share your PIN/OTP/Card Details.",
			g(amount), verb, who, g(balance))
	}
	if dir == spec.DirectionCredit {
		return fmt.Sprintf("Payment received for GHS %s from %s. Current Balance: GHS %s. Transaction ID: 5000000000.",
			g(amount), who, g(balance))
	}
	return fmt.Sprintf("Payment made for GHS %s to %s. Current Balance: GHS %s. Transaction ID: 5000000000. Fee charged: GHS %s.",
		g(amount), who, g(balance), g(fee))
}

func pesewasToGHS(p int64) string { return fmt.Sprintf("%d.%02d", p/100, p%100) }

// lcg is a tiny deterministic random source; demo data must not change
// between runs.
type lcg uint64

func (l *lcg) n(max int) int {
	*l = *l*6364136223846793005 + 1442695040888963407
	return int(uint64(*l>>33) % uint64(max))
}
