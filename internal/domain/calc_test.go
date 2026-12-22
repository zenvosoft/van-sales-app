package domain

import "testing"

func TestPrice(t *testing.T) {
	for _, x := range []struct {
		qty            int
		price          Money
		discount, rate Rate
		net, tax       Money
	}{
		{24, 1_25, 0, 5_00, 30_00, 1_50},
		{7, 99, 10_00, 7_50, 6_24, 47}, // 6.93 less 10% is 6.237; 7.5% of 6.24 is 0.468
		{1, 5, 50_00, 0, 3, 0},         // half a hundredth goes up
		{3, 10_00, 100_00, 20_00, 0, 0},
	} {
		l := price(Line{Qty: x.qty, Price: x.price, Discount: x.discount, Rate: x.rate})
		if l.Net != x.net || l.Tax != x.tax {
			t.Errorf("%d × %s: got %s + %s, want %s + %s", x.qty, x.price, l.Net, l.Tax, x.net, x.tax)
		}
	}
}

func TestGiveBackAddsUp(t *testing.T) {
	// Three pieces for 10.00 and 0.50 tax cannot be divided evenly.
	l := Line{Qty: 3, Net: 10_00, Tax: 50}
	want := []Money{3_33, 3_34, 3_33}
	var net, tax Money
	for i := range 3 {
		b := giveBack(l, i, 1)
		if b.Net != want[i] || b.Qty != 1 {
			t.Errorf("piece %d: got %s, want %s", i+1, b.Net, want[i])
		}
		net, tax = net+b.Net, tax+b.Tax
	}
	if net != l.Net || tax != l.Tax {
		t.Errorf("all pieces give %s + %s", net, tax)
	}
}

func TestSettle(t *testing.T) {
	list := []Due{{Number: "B", Due: "2026-03-20", Amount: 50_00}, {Number: "A", Due: "2026-03-10", Amount: 100_00}, {Number: "C", Due: "2026-04-10", Amount: 30_00}}
	a := settle(list, 120_00, "2026-03-25")
	// A is paid, 20 of B are paid, so 30 of B are 5 days late.
	if a.Balance != 60_00 || a.Overdue != 30_00 || len(a.Open) != 2 || a.Open[0].Number != "B" || a.Open[0].Late != 5 {
		t.Errorf("got %+v", a)
	}
	if a.Free(100_00) != 40_00 || a.Free(50_00) != 0 {
		t.Errorf("free: %s, %s", a.Free(100_00), a.Free(50_00))
	}
	if a := settle(nil, 15_00, "2026-03-25"); a.Balance != -15_00 || a.Free(0) != 15_00 {
		t.Errorf("money left: %+v", a)
	}
	if a := settle([]Due{{Due: "2026-03-25", Amount: 1}}, 0, "2026-03-25"); a.Overdue != 0 {
		t.Error("an invoice is not late on the day it is due")
	}
}

func TestCashAndDifferences(t *testing.T) {
	c := Cash{Float: 50_00, Sales: 420_50, Receipts: 100_00, Refunds: 12_25, Expenses: 30_00}
	if c.Due() != 528_25 {
		t.Errorf("due %s", c.Due())
	}
	trip := Trip{Cash: 528_00, CashDue: c.Due(), Counts: []Count{{Good: 10, DueGood: 12, Price: 1_50}, {Good: 5, Bad: 1, DueGood: 6, Price: 9_00}}}
	if trip.CashDiff() != -25 || trip.StockDiff() != -3_00 || !trip.Differs() {
		t.Errorf("cash %s, stock %s", trip.CashDiff(), trip.StockDiff())
	}
	swapped := Trip{Counts: []Count{{Good: 5, Bad: 1, DueGood: 6}}}
	if !swapped.Differs() || swapped.StockDiff() != 0 {
		t.Error("a damaged piece is a difference without a missing value")
	}
}

func TestSuggest(t *testing.T) {
	for _, x := range [][5]int{
		{100, 4, 5, 12, 24}, // 25 a trip, 20 missing, two cases
		{100, 4, 1, 12, 24}, // 24 missing are exactly two cases
		{10, 3, 0, 1, 4},
		{10, 3, 9, 1, 0},
		{10, 0, 0, 6, 0},
	} {
		if got := suggest(x[0], x[1], x[2], x[3]); got != x[4] {
			t.Errorf("suggest%v = %d", x[:4], got)
		}
	}
}

func TestPlannedDays(t *testing.T) {
	c := Customer{Days: "13"}
	// 2 March 2026 is a Monday.
	if !c.Planned("2026-03-02") || c.Planned("2026-03-03") || !c.Planned("2026-03-04") || c.DaysText() != "Mon, Wed" {
		t.Error(c.DaysText())
	}
	if p := (Product{Case: 12}); p.Cases(30) != "30 (cases: 2 + 6)" || p.Cases(24) != "24 (cases: 2)" || p.Cases(5) != "5" {
		t.Error(p.Cases(30), p.Cases(24), p.Cases(5))
	}
}
