package report

import (
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/Tylerasa/blackwater/internal/normalize"
	"github.com/Tylerasa/blackwater/internal/spec"
)

// Money moving between the owner's own accounts isn't spending or income:
// it leaves one account and lands in another. Counting it as both made a
// year's "spent" several times what was really spent. Two rules find it:
//
//   - by name: a payment whose counterparty is the owner (the recipient of
//     money out, the sender of money in). The counterparty, not the whole
//     SMS, because banks also name the owner as the beneficiary of every
//     credit ("IFO <name>"), salary included.
//   - by pairing: money out of one account and the same amount into
//     another within transferWindow. Both sides are marked.
//
// The same SMS sometimes arrives twice for one payment. Those are only
// flagged (DuplicateOf); the owner decides, and an excluded row stays out
// of every total.

const (
	transferWindow  = 30 * time.Minute
	duplicateWindow = 3 * time.Minute
)

// Owner is the ledger owner's name; the zero value knows no name.
type Owner struct {
	words []*regexp.Regexp // one per name word of 3+ letters
}

// ParseOwner reads a name like "Sylvester Asare Sarpong".
func ParseOwner(name string) Owner {
	var o Owner
	for _, w := range strings.Fields(name) {
		if len([]rune(w)) >= 3 {
			o.words = append(o.words, regexp.MustCompile(`(?i)\b`+regexp.QuoteMeta(w)+`\b`))
		}
	}
	return o
}

// named reports whether text names the owner: at least two of their name
// words (one for a one-word name), as whole words, in any order.
func (o Owner) named(text string) bool {
	if len(o.words) == 0 || text == "" {
		return false
	}
	hits := 0
	for _, w := range o.words {
		if w.MatchString(text) {
			hits++
		}
	}
	return hits >= min(2, len(o.words))
}

// Class is what the report works out about a transaction from the others.
type Class struct {
	Transfer      bool   // money moving between the owner's own accounts
	TransferWith  string // the other account's name, when its side was found
	Paired        bool   // both sides of the transfer are in the ledger
	DuplicateOf   int64  // an earlier transaction this one probably repeats; 0 if none
	DuplicateTime string // that transaction's time, RFC 3339
}

// classify returns a Class per transaction in txs, which must be sorted by
// time.
func classify(txs []normalize.Transaction, owner Owner) []Class {
	cls := make([]Class, len(txs))
	moves := func(tx normalize.Transaction) bool {
		return !tx.Excluded && (tx.Direction == spec.DirectionDebit || tx.Direction == spec.DirectionCredit)
	}
	for i, tx := range txs {
		if moves(tx) && owner.named(tx.Counterparty) {
			cls[i].Transfer = true
		}
	}

	// Pair each debit with the nearest-in-time unpaired credit of the same
	// amount in a different account.
	credits := map[int64][]int{}
	for i, tx := range txs {
		if moves(tx) && tx.Direction == spec.DirectionCredit {
			credits[tx.Amount] = append(credits[tx.Amount], i)
		}
	}
	paired := map[int]bool{}
	for i, tx := range txs {
		if !moves(tx) || tx.Direction != spec.DirectionDebit || tx.Amount == 0 {
			continue
		}
		from, _ := accountOf(tx.Sender)
		best, bestGap := -1, transferWindow+1
		for _, j := range credits[tx.Amount] {
			to, _ := accountOf(txs[j].Sender)
			if paired[j] || to == from {
				continue
			}
			gap := txs[j].Timestamp.Sub(tx.Timestamp)
			if gap < 0 {
				gap = -gap
			}
			if gap <= transferWindow && gap < bestGap {
				best, bestGap = j, gap
			}
		}
		if best < 0 {
			continue
		}
		paired[best] = true
		_, fromName := accountOf(tx.Sender)
		_, toName := accountOf(txs[best].Sender)
		cls[i] = Class{Transfer: true, TransferWith: toName, Paired: true}
		cls[best] = Class{Transfer: true, TransferWith: fromName, Paired: true}
	}

	// Flag a repeat: same account, direction and amount within
	// duplicateWindow, from a different template or to the same party.
	for i, tx := range txs {
		if !moves(tx) || tx.Amount == 0 || tx.Confirmed {
			continue
		}
		for j := i - 1; j >= 0 && tx.Timestamp.Sub(txs[j].Timestamp) <= duplicateWindow; j-- {
			p := txs[j]
			if !moves(p) || cls[j].DuplicateOf != 0 || p.Sender != tx.Sender || p.Direction != tx.Direction || p.Amount != tx.Amount {
				continue
			}
			if p.Fingerprint != tx.Fingerprint || strings.EqualFold(p.Counterparty, tx.Counterparty) {
				cls[i].DuplicateOf = p.ID
				cls[i].DuplicateTime = p.Timestamp.UTC().Format(time.RFC3339)
				break
			}
		}
	}
	return cls
}

// ClassOf classifies txs (as store.Transactions returns them) and returns
// the Class of the transaction with the given ID.
func ClassOf(txs []normalize.Transaction, owner Owner, id int64) Class {
	dated := datedSorted(txs)
	cls := classify(dated, owner)
	for i, tx := range dated {
		if tx.ID == id {
			return cls[i]
		}
	}
	return Class{}
}

func datedSorted(txs []normalize.Transaction) []normalize.Transaction {
	dated := make([]normalize.Transaction, 0, len(txs))
	for _, tx := range txs {
		if !tx.Timestamp.IsZero() {
			dated = append(dated, tx)
		}
	}
	sort.SliceStable(dated, func(i, j int) bool { return dated[i].Timestamp.Before(dated[j].Timestamp) })
	return dated
}

// flows says what one transaction adds to the totals, given its class:
// money in and out (transfers and excluded rows left out; charges always
// counted, they're real costs), and money moved between own accounts.
func flows(tx normalize.Transaction, c Class) (in, out, charges, moved int64) {
	if tx.Excluded {
		return 0, 0, 0, 0
	}
	charges = fees(tx)
	out = tx.Fee + tx.Tax
	switch {
	case c.Transfer && tx.Direction == spec.DirectionDebit:
		moved = tx.Amount
	case c.Transfer && tx.Direction == spec.DirectionCredit:
		if !c.Paired { // its debit side isn't in the ledger, so count it here
			moved = tx.Amount
		}
	case tx.Direction == spec.DirectionCredit:
		in = tx.Amount
	case tx.Direction == spec.DirectionDebit || tx.Direction == spec.DirectionFee:
		out += tx.Amount
	}
	return in, out, charges, moved
}
