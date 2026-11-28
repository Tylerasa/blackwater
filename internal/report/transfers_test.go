package report

import (
	"testing"
	"time"

	"github.com/Tylerasa/blackwater/internal/normalize"
	"github.com/Tylerasa/blackwater/internal/spec"
)

func at(min int) time.Time { return time.Date(2026, 11, 20, 10, min, 0, 0, time.UTC) }

func TestClassifyTransfers(t *testing.T) {
	owner := ParseOwner("John Kwame Doe")
	txs := []normalize.Transaction{
		// 0: Fidelity -> own wallet, named; 1: its MoMo side from the bank.
		{ID: 1, Sender: "Fidelity", Direction: spec.DirectionDebit, Amount: 50_000, Counterparty: "JOHN DOE", Timestamp: at(0)},
		{ID: 2, Sender: "MobileMoney", Direction: spec.DirectionCredit, Amount: 50_000, Counterparty: "FIDELITY BANK", Timestamp: at(4)},
		// 2: paid to a stranger; 3: salary credit naming the owner only as beneficiary.
		{ID: 3, Sender: "MobileMoney", Direction: spec.DirectionDebit, Amount: 2_000, Counterparty: "JANE ROE", Timestamp: at(5)},
		{ID: 4, Sender: "ECOBANK", Direction: spec.DirectionCredit, Amount: 600_000, Counterparty: "ACME LTD", Timestamp: at(6)},
		// 4: same payment notified twice, two templates.
		{ID: 5, Sender: "MobileMoney", Direction: spec.DirectionDebit, Amount: 1_000, Counterparty: "SHOP", Fingerprint: "a", Timestamp: at(10)},
		{ID: 6, Sender: "MobileMoney", Direction: spec.DirectionDebit, Amount: 1_000, Counterparty: "SHOP", Fingerprint: "b", Timestamp: at(11)},
		// 6: an unpaired credit from the owner (an account we don't track).
		{ID: 7, Sender: "MobileMoney", Direction: spec.DirectionCredit, Amount: 3_000, Counterparty: "Doe John", Timestamp: at(20)},
		// 7: the same amount as a debit long after the window isn't paired.
		{ID: 8, Sender: "ECOBANK", Direction: spec.DirectionCredit, Amount: 2_000, Counterparty: "X", Timestamp: at(50)},
	}
	cls := classify(txs, owner)
	want := []bool{true, true, false, false, false, false, true, false}
	for i, w := range want {
		if cls[i].Transfer != w {
			t.Errorf("tx %d transfer = %v, want %v (%+v)", txs[i].ID, cls[i].Transfer, w, cls[i])
		}
	}
	if !cls[0].Paired || cls[0].TransferWith != "MTN MoMo" || cls[1].TransferWith != "Fidelity Bank" {
		t.Errorf("the two sides should be paired and name each other: %+v %+v", cls[0], cls[1])
	}
	if cls[5].DuplicateOf != 5 || cls[4].DuplicateOf != 0 {
		t.Errorf("the second notification should point at the first: %+v %+v", cls[4], cls[5])
	}
	confirmed := append([]normalize.Transaction{}, txs...)
	confirmed[5].Confirmed = true
	if c := classify(confirmed, owner); c[5].DuplicateOf != 0 {
		t.Errorf("a confirmed transaction is never flagged again: %+v", c[5])
	}

	// Totals: the transfer is moved, not spent or received; the unpaired
	// credit from the owner is moved too.
	var in, out, moved int64
	for i, tx := range txs {
		a, b, _, c := flows(tx, cls[i])
		in, out, moved = in+a, out+b, moved+c
	}
	if moved != 50_000+3_000 || out != 2_000+1_000+1_000 || in != 600_000+2_000 {
		t.Errorf("in %d, out %d, moved %d", in, out, moved)
	}

	// Without a name, pairing alone still finds the Fidelity -> MoMo move.
	if c := classify(txs, Owner{}); !c[0].Transfer || !c[1].Transfer || c[6].Transfer {
		t.Errorf("pairing without an owner: %+v %+v %+v", c[0], c[1], c[6])
	}
}

func TestExcludedLeavesTotals(t *testing.T) {
	tx := normalize.Transaction{Direction: spec.DirectionDebit, Amount: 1_000, Fee: 10, Excluded: true}
	if a, b, c, d := flows(tx, Class{}); a+b+c+d != 0 {
		t.Errorf("an excluded row must not count: %d %d %d %d", a, b, c, d)
	}
	if ParseOwner("Al").named("AL") {
		t.Error("name words under 3 letters are ignored")
	}
}
