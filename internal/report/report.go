// Package report turns stored transactions into the numbers the dashboard
// shows: current balance per account, a daily series, this month's totals
// and the latest transactions.
//
// Build is a pure function of the transactions and "now" so the web page,
// the iOS app and tests all see the same arithmetic. Money stays in
// pesewas; formatting is the client's job.
package report

import (
	"math"
	"sort"
	"strings"
	"time"

	"github.com/Tylerasa/blackwater/internal/normalize"
	"github.com/Tylerasa/blackwater/internal/spec"
)

// Summary is the JSON the dashboard reads from GET /api/summary.
type Summary struct {
	GeneratedAt string    `json:"generatedAt"`
	Currency    string    `json:"currency"`
	Sample      bool      `json:"sample"`
	Balance     *int64    `json:"balance"` // sum of each account's latest balance; nil if none known
	Change      *Change   `json:"change,omitempty"`
	Accounts    []Account `json:"accounts"`
	Days        []Day     `json:"days"`
	Month       Totals    `json:"month"`
	Recent      []Item    `json:"recent"`
	Count       int       `json:"count"`   // all stored transactions
	Pending     int       `json:"pending"` // messages waiting for a spec
}

// Change compares today's balance with the balance on an earlier day.
type Change struct {
	Amount int64  `json:"amount"`
	Since  string `json:"since"` // YYYY-MM-DD
}

// Account is one sender's running balance, e.g. MTN MoMo or Ecobank.
type Account struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Balance     int64  `json:"balance"`
	AsOf        string `json:"asOf"`
	Count       int    `json:"count"`
	MonthChange int64  `json:"monthChange"` // money in minus money out this month
}

// Day is one bar of the chart.
type Day struct {
	Date    string `json:"date"` // YYYY-MM-DD in the server's time zone
	In      int64  `json:"in"`
	Out     int64  `json:"out"`
	Balance *int64 `json:"balance"` // end-of-day total; nil before any balance is known
}

// Totals sums a period.
type Totals struct {
	From  string `json:"from"`
	In    int64  `json:"in"`
	Out   int64  `json:"out"`
	Fees  int64  `json:"fees"` // fees and taxes, also counted in Out
	Count int    `json:"count"`
}

// Item is one transaction in the recent list.
type Item struct {
	Time         string `json:"time"` // RFC 3339, "" if unknown
	Direction    string `json:"direction"`
	Amount       int64  `json:"amount"`
	Fee          int64  `json:"fee"`
	Tax          int64  `json:"tax"`
	Counterparty string `json:"counterparty"`
	Reference    string `json:"reference"`
	Account      string `json:"account"`
}

// Options tunes Build.
type Options struct {
	Days   int // bars in the chart; default 40
	Recent int // items in the recent list; default 20
}

// moneyIn and moneyOut define what counts as money in and out. Fees and
// taxes are money out whatever the transaction's direction.
func moneyIn(tx normalize.Transaction) int64 {
	if tx.Direction == spec.DirectionCredit {
		return tx.Amount
	}
	return 0
}

func moneyOut(tx normalize.Transaction) int64 {
	out := tx.Fee + tx.Tax
	if tx.Direction == spec.DirectionDebit || tx.Direction == spec.DirectionFee {
		out += tx.Amount
	}
	return out
}

func fees(tx normalize.Transaction) int64 {
	f := tx.Fee + tx.Tax
	if tx.Direction == spec.DirectionFee {
		f += tx.Amount
	}
	return f
}

// Build computes the dashboard from transactions sorted oldest first (as
// store.Transactions returns them). Days are bucketed in now's location.
func Build(txs []normalize.Transaction, now time.Time, opt Options) Summary {
	if opt.Days <= 0 {
		opt.Days = 40
	}
	if opt.Recent <= 0 {
		opt.Recent = 20
	}
	loc := now.Location()
	today := dayStart(now, loc)
	first := today.AddDate(0, 0, -(opt.Days - 1))
	monthStart := time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, loc)

	s := Summary{
		GeneratedAt: now.UTC().Format(time.RFC3339),
		Currency:    "GHS",
		Count:       len(txs),
		Accounts:    []Account{},
		Recent:      []Item{},
		Month:       Totals{From: monthStart.Format("2006-01-02")},
	}

	dated := make([]normalize.Transaction, 0, len(txs))
	for _, tx := range txs {
		if !tx.Timestamp.IsZero() {
			dated = append(dated, tx)
		}
	}
	sort.SliceStable(dated, func(i, j int) bool { return dated[i].Timestamp.Before(dated[j].Timestamp) })

	// Walk transactions in time order, closing each chart day as we pass
	// it so its balance is the end-of-day value. A balance of 0 means the
	// message didn't state one (see normalize.Transaction), so it never
	// overwrites a known balance.
	accounts := map[string]*Account{}
	var order []string
	latest := map[string]int64{}
	total := func() *int64 {
		if len(latest) == 0 {
			return nil
		}
		var t int64
		for _, b := range latest {
			t += b
		}
		return &t
	}
	s.Days = make([]Day, opt.Days)
	for i := range s.Days {
		s.Days[i].Date = first.AddDate(0, 0, i).Format("2006-01-02")
	}
	dayIdx := 0
	closeDaysBefore := func(t time.Time) {
		for dayIdx < opt.Days && !t.Before(first.AddDate(0, 0, dayIdx+1)) {
			s.Days[dayIdx].Balance = total()
			dayIdx++
		}
	}
	for _, tx := range dated {
		local := tx.Timestamp.In(loc)
		closeDaysBefore(local)
		id, name := accountOf(tx.Sender)
		a := accounts[id]
		if a == nil {
			a = &Account{ID: id, Name: name}
			accounts[id] = a
			order = append(order, id)
		}
		a.Count++
		if tx.Balance > 0 {
			a.Balance = tx.Balance
			a.AsOf = tx.Timestamp.UTC().Format(time.RFC3339)
			latest[id] = tx.Balance
		}
		if !local.Before(monthStart) {
			a.MonthChange += moneyIn(tx) - moneyOut(tx)
			s.Month.In += moneyIn(tx)
			s.Month.Out += moneyOut(tx)
			s.Month.Fees += fees(tx)
			s.Month.Count++
		}
		// Round, not truncate: a day is 23 or 25 hours across a DST change.
		if d := int(math.Round(dayStart(local, loc).Sub(first).Hours() / 24)); d >= 0 && d < opt.Days {
			s.Days[d].In += moneyIn(tx)
			s.Days[d].Out += moneyOut(tx)
		}
	}
	for ; dayIdx < opt.Days; dayIdx++ {
		s.Days[dayIdx].Balance = total()
	}
	s.Balance = total()

	// Change since the earliest chart day that had a balance, or 30 days
	// back if the chart reaches that far.
	if s.Balance != nil {
		from := opt.Days - 31
		if from < 0 {
			from = 0
		}
		for i := from; i < opt.Days-1; i++ {
			if b := s.Days[i].Balance; b != nil {
				s.Change = &Change{Amount: *s.Balance - *b, Since: s.Days[i].Date}
				break
			}
		}
	}

	for _, id := range order {
		if a := accounts[id]; a.AsOf != "" {
			s.Accounts = append(s.Accounts, *a)
		}
	}
	sort.SliceStable(s.Accounts, func(i, j int) bool { return s.Accounts[i].Balance > s.Accounts[j].Balance })

	// Most recent first; undated rows (rare) go last.
	for i := len(dated) - 1; i >= 0 && len(s.Recent) < opt.Recent; i-- {
		s.Recent = append(s.Recent, item(dated[i]))
	}
	for _, tx := range txs {
		if tx.Timestamp.IsZero() && len(s.Recent) < opt.Recent {
			s.Recent = append(s.Recent, item(tx))
		}
	}
	return s
}

func item(tx normalize.Transaction) Item {
	it := Item{
		Direction:    string(tx.Direction),
		Amount:       tx.Amount,
		Fee:          tx.Fee,
		Tax:          tx.Tax,
		Counterparty: tx.Counterparty,
		Reference:    tx.Reference,
	}
	if !tx.Timestamp.IsZero() {
		it.Time = tx.Timestamp.UTC().Format(time.RFC3339)
	}
	_, it.Account = accountOf(tx.Sender)
	return it
}

func dayStart(t time.Time, loc *time.Location) time.Time {
	t = t.In(loc)
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
}

// accountOf maps a sender ID to a stable account ID and display name.
// Several sender spellings belong to one account (MobileMoney, MTN MoMo).
func accountOf(sender string) (id, name string) {
	id = strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(sender), " ", ""))
	switch id {
	case "MOBILEMONEY", "MTNMOMO", "MOMO":
		return "MTNMOMO", "MTN MoMo"
	case "TELECELCASH", "TELECEL", "VODAFONECASH", "VODAFONE":
		return "TELECELCASH", "Telecel Cash"
	case "ATMONEY", "AIRTELTIGO", "AT":
		return "ATMONEY", "AT Money"
	case "ECOBANK":
		return id, "Ecobank"
	case "GCB", "GCBBANK":
		return "GCB", "GCB Bank"
	case "FIDELITY", "FIDELITYBANK":
		return "FIDELITY", "Fidelity Bank"
	case "STANBIC", "STANBICBANK":
		return "STANBIC", "Stanbic Bank"
	case "ABSA", "ABSABANK":
		return "ABSA", "Absa"
	case "GTBANK":
		return id, "GTBank"
	case "CALBANK":
		return id, "CalBank"
	}
	return id, strings.TrimSpace(sender)
}
