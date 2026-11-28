package report

import (
	"sort"
	"strings"
	"time"

	"github.com/Tylerasa/blackwater/internal/normalize"
	"github.com/Tylerasa/blackwater/internal/spec"
)

// Detail is GET /api/transactions/{id}: one transaction laid out for the
// app's transaction view.
type Detail struct {
	ID           int64   `json:"id"`
	Time         string  `json:"time"` // RFC 3339, "" if unknown
	Direction    string  `json:"direction"`
	Amount       int64   `json:"amount"`
	Fee          int64   `json:"fee"`
	Tax          int64   `json:"tax"`
	Total        int64   `json:"total"`   // what left the account (amount + fee + tax); the amount for money in
	Balance      *int64  `json:"balance"` // after this transaction; nil if the message stated none
	Currency     string  `json:"currency"`
	Counterparty string  `json:"counterparty"`
	Reference    string  `json:"reference"`
	Account      string  `json:"account"`
	AccountID    string  `json:"accountId"`
	Sender       string  `json:"sender"`
	Fields       []Field `json:"fields"` // other captured values, labelled
	Body         string  `json:"body"`   // the original SMS; "" if not stored
	ImportedAt   string  `json:"importedAt"`
	Transfer     bool    `json:"transfer"`               // between the owner's own accounts
	TransferWith string  `json:"transferWith,omitempty"` // the other account, if known
	DuplicateOf  int64   `json:"duplicateOf,omitempty"`  // probably the same payment as this ID
	// DuplicateTime is when that payment was notified, RFC 3339.
	DuplicateTime string `json:"duplicateTime,omitempty"`
	Excluded      bool   `json:"excluded"` // the owner chose not to count it
}

// Field is one labelled value in the transaction view.
type Field struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

// shownElsewhere are capture names the view already shows as their own
// rows, whatever template they came from.
var shownElsewhere = map[string]bool{
	"amount": true, "fee": true, "tax": true, "balance": true, "currency": true,
	"counterparty": true, "reference": true, "date": true, "time": true,
}

// NewDetail lays out tx for the transaction view; c is its Class among the
// other transactions (see ClassOf).
func NewDetail(tx normalize.Transaction, importedAt string, c Class) Detail {
	id, name := accountOf(tx.Sender)
	d := Detail{
		ID:            tx.ID,
		Direction:     string(tx.Direction),
		Amount:        tx.Amount,
		Fee:           tx.Fee,
		Tax:           tx.Tax,
		Total:         tx.Amount,
		Currency:      tx.Currency,
		Counterparty:  tx.Counterparty,
		Reference:     tx.Reference,
		Account:       name,
		AccountID:     id,
		Sender:        tx.Sender,
		Fields:        []Field{},
		Body:          tx.Body,
		ImportedAt:    importedAt,
		Transfer:      c.Transfer,
		TransferWith:  c.TransferWith,
		DuplicateOf:   c.DuplicateOf,
		DuplicateTime: c.DuplicateTime,
		Excluded:      tx.Excluded,
	}
	if tx.Direction != spec.DirectionCredit {
		d.Total += tx.Fee + tx.Tax
	}
	if !tx.Timestamp.IsZero() {
		d.Time = tx.Timestamp.UTC().Format(time.RFC3339)
	}
	if tx.Balance > 0 {
		b := tx.Balance
		d.Balance = &b
	}
	names := make([]string, 0, len(tx.RawFields))
	for k := range tx.RawFields {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		v := strings.TrimSpace(tx.RawFields[k])
		if v == "" || shownElsewhere[strings.ToLower(k)] || v == tx.Counterparty || v == tx.Reference {
			continue
		}
		d.Fields = append(d.Fields, Field{Label: label(k), Value: v})
	}
	return d
}

// label turns a capture name into a row label: "transaction_id" ->
// "Transaction ID", "available_balance" -> "Available balance".
func label(name string) string {
	words := strings.FieldsFunc(strings.ToLower(name), func(r rune) bool { return r == '_' || r == '-' || r == ' ' })
	for i, w := range words {
		switch {
		case w == "id" || w == "otp" || w == "pos" || w == "rrn" || w == "ussd":
			words[i] = strings.ToUpper(w)
		case i == 0:
			words[i] = strings.ToUpper(w[:1]) + w[1:]
		}
	}
	return strings.Join(words, " ")
}
