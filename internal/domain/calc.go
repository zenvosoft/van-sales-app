package domain

import "sort"

// divide rounds to the nearest whole number, halves upward. a is not negative.
func divide(a, b int64) int64 { return (a + b/2) / b }

// price fills the amounts of a line. Net and tax are rounded line by line.
func price(l Line) Line {
	l.Net = Money(divide(int64(l.Qty)*int64(l.Price)*int64(100_00-l.Discount), 100_00))
	l.Tax = Money(divide(int64(l.Net)*int64(l.Rate), 100_00))
	return l
}

// giveBack is the credit for n pieces of an invoice line after some pieces came
// back before. All returns of a line together give exactly its amount.
func giveBack(l Line, before, n int) Line {
	part := func(m Money, q int) Money { return Money(divide(int64(m)*int64(q), int64(l.Qty))) }
	out := l
	out.Qty = n
	out.Net = part(l.Net, before+n) - part(l.Net, before)
	out.Tax = part(l.Tax, before+n) - part(l.Tax, before)
	return out
}

func sums(lines []Line) (net, tax, total Money) {
	for _, l := range lines {
		net, tax = net+l.Net, tax+l.Tax
	}
	return net, tax, net + tax
}

// TaxSum is the tax of all lines with one rate.
type TaxSum struct {
	Rate     Rate
	Net, Tax Money
}

// TaxSums groups lines by tax rate, as an invoice shows them.
func TaxSums(lines []Line) []TaxSum {
	var out []TaxSum
	for _, l := range lines {
		i := 0
		for i < len(out) && out[i].Rate != l.Rate {
			i++
		}
		if i == len(out) {
			out = append(out, TaxSum{Rate: l.Rate})
		}
		out[i].Net += l.Net
		out[i].Tax += l.Tax
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Rate < out[b].Rate })
	return out
}

// Due is an invoice, or a part of it, that is not paid.
type Due struct {
	SaleID int64
	Number string
	Date   Day
	Due    Day
	Amount Money
	Left   Money
	Late   int // days
}

// Account is what a customer owes.
type Account struct {
	Balance Money // negative: the customer has money left
	Overdue Money
	Open    []Due
}

// Free is what can still be bought on account.
func (a Account) Free(limit Money) Money { return max(0, limit-a.Balance) }

// settle uses paid for the invoices that are due first.
func settle(list []Due, paid Money, today Day) Account {
	a := Account{Balance: -paid}
	sort.SliceStable(list, func(x, y int) bool { return list[x].Due < list[y].Due })
	for _, d := range list {
		a.Balance += d.Amount
		use := min(paid, d.Amount)
		paid -= use
		if d.Left = d.Amount - use; d.Left == 0 {
			continue
		}
		if d.Due < today {
			d.Late = d.Due.DaysUntil(today)
			a.Overdue += d.Left
		}
		a.Open = append(a.Open, d)
	}
	return a
}

// Cash is what the driver has to hand in.
type Cash struct {
	Float, Sales, Receipts, Refunds, Expenses Money
}

// Due is the sum.
func (c Cash) Due() Money { return c.Float + c.Sales + c.Receipts - c.Refunds - c.Expenses }

// suggest proposes a load: what a trip sells on average, less what is on the
// van, in full cases.
func suggest(sold, trips, onVan, perCase int) int {
	if trips == 0 {
		return 0
	}
	need := (sold+trips-1)/trips - onVan
	if need <= 0 {
		return 0
	}
	perCase = max(1, perCase)
	return (need + perCase - 1) / perCase * perCase
}
