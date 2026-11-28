package report

import (
	"testing"
	"time"

	"github.com/Tylerasa/blackwater/internal/normalize"
	"github.com/Tylerasa/blackwater/internal/spec"
)

func TestBuildList(t *testing.T) {
	now := time.Date(2026, 11, 28, 18, 0, 0, 0, accra)
	owner := ParseOwner("John Kwame Doe")
	ts := func(s string) time.Time { v, _ := time.Parse(time.RFC3339, s); return v }
	txs := []normalize.Transaction{
		{ID: 1, Sender: "MobileMoney", Direction: spec.DirectionDebit, Amount: 1_000, Fee: 10, Counterparty: "SHOP", Timestamp: ts("2026-11-20T10:00:00Z")},
		{ID: 2, Sender: "Fidelity", Direction: spec.DirectionDebit, Amount: 5_000, Counterparty: "JOHN DOE", Timestamp: ts("2026-11-21T10:00:00Z")},
		{ID: 3, Sender: "ECOBANK", Direction: spec.DirectionCredit, Amount: 9_000, Counterparty: "ACME", Timestamp: ts("2026-11-26T09:00:00Z")},
		{ID: 4, Sender: "MobileMoney", Direction: spec.DirectionDebit, Amount: 2_000, Counterparty: "JANE ROE", Timestamp: ts("2026-11-27T09:00:00Z"), Excluded: true},
		{ID: 5, Sender: "MobileMoney", Direction: spec.DirectionDebit, Amount: 300, Counterparty: "SHOP", Timestamp: ts("2026-10-01T09:00:00Z")},
	}

	all := BuildList(txs, now, owner, ListFilter{})
	if all.Count != 5 || all.Items[0].ID != 4 || all.Items[4].ID != 5 {
		t.Fatalf("all, newest first: count %d, %+v", all.Count, all.Items)
	}
	if !all.Items[0].Excluded || all.Totals.Out != 1_000+10+300 || all.Totals.Moved != 5_000 || all.Totals.In != 9_000 {
		t.Errorf("excluded listed but not totalled, transfer moved: %+v", all.Totals)
	}

	week := BuildList(txs, now, owner, ListFilter{From: "2026-11-20", To: "2026-11-26"})
	if week.Count != 3 || week.Items[0].ID != 3 || week.Items[2].ID != 1 {
		t.Errorf("a bar's dates, inclusive: %+v", week.Items)
	}
	if momo := BuildList(txs, now, owner, ListFilter{Account: "MTNMOMO"}); momo.Count != 3 {
		t.Errorf("an account: got %d", momo.Count)
	}
	for kind, want := range map[string]int{"out": 3, "in": 1, "moved": 1, "fees": 1} {
		if got := BuildList(txs, now, owner, ListFilter{Kind: kind}); got.Count != want {
			t.Errorf("kind %s: got %d, want %d", kind, got.Count, want)
		}
	}

	page := BuildList(txs, now, owner, ListFilter{Limit: 2})
	if len(page.Items) != 2 || page.Next != 2 {
		t.Errorf("first page: %d items, next %d", len(page.Items), page.Next)
	}
	last := BuildList(txs, now, owner, ListFilter{Limit: 2, Offset: 4})
	if len(last.Items) != 1 || last.Next != 0 || last.Items[0].ID != 5 {
		t.Errorf("last page: %+v next %d", last.Items, last.Next)
	}
}
