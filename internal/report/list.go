package report

import (
	"time"

	"github.com/Tylerasa/blackwater/internal/normalize"
	"github.com/Tylerasa/blackwater/internal/spec"
)

// ListFilter narrows GET /api/transactions to one of the dashboard's
// groups: a bar's dates, an account, or the kind behind a pill.
type ListFilter struct {
	From    string // first day, YYYY-MM-DD in the server's zone; "" = from the start
	To      string // last day, inclusive; "" = up to now
	Account string // account ID (as in Summary.Accounts); "" = every account
	Kind    string // "out" (spent), "in" (received), "fees" (charges), "moved" (transfers); "" = all
	Offset  int
	Limit   int // default 50
}

// List is one page of transactions, newest first, with totals for
// everything the filter matches (not just this page).
type List struct {
	Items  []Item `json:"items"`
	Count  int    `json:"count"`
	Totals Totals `json:"totals"`
	Next   int    `json:"next,omitempty"` // offset of the next page; 0 when there is none
}

// kindMatches says whether a transaction belongs to a pill's list. A
// transaction with a charge is also "fees", whatever else it is.
func kindMatches(kind string, tx normalize.Transaction, c Class) bool {
	switch kind {
	case "":
		return true
	case "moved":
		return c.Transfer
	case "in":
		return !c.Transfer && tx.Direction == spec.DirectionCredit
	case "out":
		return !c.Transfer && (tx.Direction == spec.DirectionDebit || tx.Direction == spec.DirectionFee)
	case "fees":
		return tx.Fee+tx.Tax > 0 || tx.Direction == spec.DirectionFee
	}
	return false
}

// BuildList filters txs (as store.Transactions returns them) the way the
// dashboard groups them. Excluded transactions are listed, marked, but
// left out of the totals, like everywhere else.
func BuildList(txs []normalize.Transaction, now time.Time, owner Owner, f ListFilter) List {
	if f.Limit <= 0 || f.Limit > 200 {
		f.Limit = 50
	}
	loc := now.Location()
	var from, to time.Time
	if t, err := time.ParseInLocation("2006-01-02", f.From, loc); err == nil {
		from = t
	}
	if t, err := time.ParseInLocation("2006-01-02", f.To, loc); err == nil {
		to = t.AddDate(0, 0, 1)
	}

	dated := datedSorted(txs)
	cls := classify(dated, owner)
	out := List{Items: []Item{}, Totals: Totals{From: f.From}}
	for i := len(dated) - 1; i >= 0; i-- { // newest first
		tx, c := dated[i], cls[i]
		local := tx.Timestamp.In(loc)
		if (!from.IsZero() && local.Before(from)) || (!to.IsZero() && !local.Before(to)) {
			continue
		}
		if id, _ := accountOf(tx.Sender); f.Account != "" && id != f.Account {
			continue
		}
		if !kindMatches(f.Kind, tx, c) {
			continue
		}
		in, o, charges, moved := flows(tx, c)
		addTotals(&out.Totals, in, o, charges, moved)
		if out.Count >= f.Offset && len(out.Items) < f.Limit {
			out.Items = append(out.Items, item(tx, c))
		}
		out.Count++
	}
	if f.Offset+len(out.Items) < out.Count {
		out.Next = f.Offset + len(out.Items)
	}
	return out
}
