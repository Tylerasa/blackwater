package report

import (
	"testing"
	"time"

	"github.com/Tylerasa/blackwater/internal/normalize"
	"github.com/Tylerasa/blackwater/internal/spec"
)

func TestNewDetail(t *testing.T) {
	tx := normalize.Transaction{
		ID: 7, Sender: "MobileMoney", Direction: spec.DirectionDebit, Amount: 4_516, Fee: 33, Balance: 77_691,
		Currency: "GHS", Counterparty: "PHARMACY", Reference: "Q",
		Timestamp: time.Date(2026, 11, 28, 13, 19, 0, 0, time.UTC),
		RawFields: map[string]string{
			"amount": "45.16", "counterparty": "PHARMACY", "reference": "Q",
			"transaction_id": "50000000001", "available_balance": "776.91", "fee": "0.33",
		},
		Body: "Payment made for GHS 45.16 to PHARMACY.",
	}
	d := NewDetail(tx, "2026-11-28T13:20:00Z", Class{})
	if d.Total != 4_549 || d.Balance == nil || *d.Balance != 77_691 || d.Account != "MTN MoMo" || d.AccountID != "MTNMOMO" {
		t.Errorf("detail: %+v", d)
	}
	want := []Field{{"Available balance", "776.91"}, {"Transaction ID", "50000000001"}}
	if len(d.Fields) != len(want) || d.Fields[0] != want[0] || d.Fields[1] != want[1] {
		t.Errorf("extra fields should skip what has its own row, labelled: got %+v", d.Fields)
	}
	credit := NewDetail(normalize.Transaction{Direction: spec.DirectionCredit, Amount: 500, Fee: 10}, "", Class{})
	if credit.Total != 500 || credit.Balance != nil {
		t.Errorf("money in: total is the amount, no stated balance means nil: %+v", credit)
	}
}

func TestDemoTransactionsHaveIDsAndMessages(t *testing.T) {
	now := time.Date(2026, 11, 26, 18, 0, 0, 0, accra)
	tx, ok := DemoTransaction(now, 3)
	if !ok || tx.ID != 3 || tx.Body == "" {
		t.Errorf("demo transaction 3: %+v %v", tx, ok)
	}
	if _, ok := DemoTransaction(now, 0); ok {
		t.Error("ID 0 doesn't exist")
	}
}
