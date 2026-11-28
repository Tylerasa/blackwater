// Package report turns stored transactions into the numbers the dashboard
// shows: current balance per account, a daily series, this month's totals
// and the latest transactions.
//
// Build is a pure function of the transactions and "now" so the web page,
// the iOS app and tests all see the same arithmetic. Money stays in
// pesewas; formatting is the client's job.
package report

import (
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
	Range       Range     `json:"range"`
	Bucket      string    `json:"bucket"` // what one bar covers: day, week or month
	// Days are the chart's bars, oldest first. The name predates ranges:
	// each covers a day, a week or a month (Bucket), from Date to To.
	Days    []Day  `json:"days"`
	Period  Totals `json:"period"` // the whole chart range
	Month   Totals `json:"month"`
	Recent  []Item `json:"recent"`
	Count   int    `json:"count"`   // all stored transactions
	Pending int    `json:"pending"` // messages waiting for a spec
	// DBPath is the ledger file the server reads, so clients can show the
	// exact `ledger generate --db <path>` command for the pending queue.
	DBPath string `json:"dbPath,omitempty"`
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
	Date    string `json:"date"` // first day covered, YYYY-MM-DD in the server's time zone
	To      string `json:"to"`   // last day covered (same as Date for daily bars)
	In      int64  `json:"in"`
	Out     int64  `json:"out"`
	Fees    int64  `json:"fees"`    // fees, charges and taxes; also counted in Out
	Balance *int64 `json:"balance"` // total at the end of the bar; nil before any balance is known
}

// Totals sums a period. Transfers between the owner's own accounts are in
// Moved, not In or Out.
type Totals struct {
	From  string `json:"from"`
	In    int64  `json:"in"`
	Out   int64  `json:"out"`
	Fees  int64  `json:"fees"`  // fees and taxes, also counted in Out
	Moved int64  `json:"moved"` // between the owner's own accounts
	Count int    `json:"count"`
}

// Item is one transaction in the recent list.
type Item struct {
	ID           int64  `json:"id"`   // for GET /api/transactions/{id}
	Time         string `json:"time"` // RFC 3339, "" if unknown
	Direction    string `json:"direction"`
	Amount       int64  `json:"amount"`
	Fee          int64  `json:"fee"`
	Tax          int64  `json:"tax"`
	Counterparty string `json:"counterparty"`
	Reference    string `json:"reference"`
	Account      string `json:"account"`
	Transfer     bool   `json:"transfer,omitempty"`     // between the owner's own accounts
	TransferWith string `json:"transferWith,omitempty"` // the other account, if known
	DuplicateOf  int64  `json:"duplicateOf,omitempty"`  // probably the same payment as this ID
	Excluded     bool   `json:"excluded,omitempty"`     // the owner chose not to count it
}

// Range is how far back the chart reaches.
type Range string

const (
	Range1M  Range = "1m"  // 30 daily bars
	Range3M  Range = "3m"  // 13 weekly bars
	Range1Y  Range = "1y"  // 52 weekly bars
	RangeAll Range = "all" // monthly bars back to the first transaction
)

// ParseRange reads a ?range= value; anything unknown is Range1M.
func ParseRange(v string) Range {
	switch r := Range(strings.ToLower(v)); r {
	case Range3M, Range1Y, RangeAll:
		return r
	}
	return Range1M
}

// Options tunes Build.
type Options struct {
	Range  Range // default Range1M
	Days   int   // daily bars instead of Range, when Range is empty
	Recent int   // items in the recent list; default 20
	Owner  Owner // recognises transfers by name; zero value: by pairing only
}

// moneyIn and moneyOut are an account's own flows: what entered and left
// it, transfers included (they really moved that account's balance). Fees
// and taxes are money out whatever the transaction's direction. The
// owner-level totals use flows instead, which leaves transfers out.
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
// store.Transactions returns them). Bars are bucketed in now's location.
func Build(txs []normalize.Transaction, now time.Time, opt Options) Summary {
	if opt.Recent <= 0 {
		opt.Recent = 20
	}
	if opt.Range == "" && opt.Days <= 0 {
		opt.Range = Range1M
	}
	loc := now.Location()
	today := dayStart(now, loc)
	monthStart := time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, loc)

	dated := datedSorted(txs)
	cls := classify(dated, opt.Owner)
	var firstTx time.Time
	if len(dated) > 0 {
		firstTx = dated[0].Timestamp.In(loc)
	}
	starts, end, bucket := buckets(opt, today, firstTx)
	n := len(starts)
	next := func(i int) time.Time {
		if i+1 < n {
			return starts[i+1]
		}
		return end
	}

	s := Summary{
		GeneratedAt: now.UTC().Format(time.RFC3339),
		Currency:    "GHS",
		Count:       len(txs),
		Accounts:    []Account{},
		Recent:      []Item{},
		Range:       opt.Range,
		Bucket:      bucket,
		Days:        make([]Day, n),
		Period:      Totals{From: starts[0].Format("2006-01-02")},
		Month:       Totals{From: monthStart.Format("2006-01-02")},
	}
	for i := range s.Days {
		s.Days[i].Date = starts[i].Format("2006-01-02")
		s.Days[i].To = next(i).AddDate(0, 0, -1).Format("2006-01-02")
	}

	// Walk transactions in time order, closing each bar as we pass it so
	// its balance is the value at its end. A balance of 0 means the message
	// didn't state one (see normalize.Transaction), so it never overwrites
	// a known balance.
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
	bar := 0
	closeBarsBefore := func(t time.Time) {
		for bar < n && !t.Before(next(bar)) {
			s.Days[bar].Balance = total()
			bar++
		}
	}
	for k, tx := range dated {
		local := tx.Timestamp.In(loc)
		closeBarsBefore(local)
		in, out, charges, moved := flows(tx, cls[k])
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
			if !tx.Excluded {
				a.MonthChange += moneyIn(tx) - moneyOut(tx)
			}
			addTotals(&s.Month, in, out, charges, moved)
		}
		if !local.Before(starts[0]) && local.Before(end) {
			addTotals(&s.Period, in, out, charges, moved)
			i := sort.Search(n, func(i int) bool { return starts[i].After(local) }) - 1
			s.Days[i].In += in
			s.Days[i].Out += out
			s.Days[i].Fees += charges
		}
	}
	for ; bar < n; bar++ {
		s.Days[bar].Balance = total()
	}
	s.Balance = total()

	// Change since the end of the first bar that had a balance.
	if s.Balance != nil {
		for i := 0; i < n-1; i++ {
			if b := s.Days[i].Balance; b != nil {
				s.Change = &Change{Amount: *s.Balance - *b, Since: s.Days[i].To}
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
		s.Recent = append(s.Recent, item(dated[i], cls[i]))
	}
	for _, tx := range txs {
		if tx.Timestamp.IsZero() && len(s.Recent) < opt.Recent {
			s.Recent = append(s.Recent, item(tx, Class{}))
		}
	}
	return s
}

func addTotals(t *Totals, in, out, charges, moved int64) {
	t.In += in
	t.Out += out
	t.Fees += charges
	t.Moved += moved
	t.Count++
}

// buckets returns the first day of each bar, the day after the last bar,
// and what one bar covers. The last bar always ends today.
func buckets(opt Options, today, firstTx time.Time) ([]time.Time, time.Time, string) {
	end := today.AddDate(0, 0, 1)
	stepped := func(count, days int) []time.Time {
		starts := make([]time.Time, count)
		for i := range starts {
			starts[i] = end.AddDate(0, 0, -days*(count-i))
		}
		return starts
	}
	switch opt.Range {
	case "":
		return stepped(opt.Days, 1), end, "day"
	case Range3M:
		return stepped(13, 7), end, "week"
	case Range1Y:
		return stepped(52, 7), end, "week"
	case RangeAll:
		first := time.Date(today.Year(), today.Month()-11, 1, 0, 0, 0, 0, today.Location())
		if !firstTx.IsZero() {
			first = time.Date(firstTx.Year(), firstTx.Month(), 1, 0, 0, 0, 0, today.Location())
		}
		last := time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, today.Location())
		if !first.Before(last) {
			first = last.AddDate(0, -1, 0) // at least two bars
		}
		var starts []time.Time
		for m := first; !m.After(last); m = m.AddDate(0, 1, 0) {
			starts = append(starts, m)
		}
		return starts, end, "month"
	default:
		return stepped(30, 1), end, "day"
	}
}

func item(tx normalize.Transaction, c Class) Item {
	it := Item{
		ID:           tx.ID,
		Transfer:     c.Transfer,
		TransferWith: c.TransferWith,
		DuplicateOf:  c.DuplicateOf,
		Excluded:     tx.Excluded,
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
