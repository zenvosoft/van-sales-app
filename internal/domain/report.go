package domain

import (
	"sort"
	"strings"

	"zenvosoft.com/van-sales-app/internal/platform/store"
)

func contains(text, q string) bool {
	return strings.Contains(strings.ToLower(text), strings.ToLower(q))
}

// Dashboard is the work of the office today.
type Dashboard struct {
	Trips   []TripView // not settled
	Sold    Money      // on these trips
	Cash    Money      // to be handed in
	Pending int        // loads that wait for a driver
	Late    []CustomerRow
	Overdue Money
	Owed    Money
}

// Dashboard collects the open trips and the customers who are late.
func (s *Service) Dashboard() (Dashboard, error) {
	var d Dashboard
	err := s.db.View(func(tx *store.Tx) error {
		for _, t := range s.trips.List(tx, func(t Trip) bool { return t.Status != TripSettled }) {
			v, err := s.tripView(tx, Who{Office: true}, t.ID)
			if err != nil {
				return err
			}
			d.Trips = append(d.Trips, v)
			d.Sold += v.Sold
			d.Cash += v.Money.Due()
			d.Pending += v.Pending
		}
		for _, c := range s.customers.List(tx, nil) {
			a := s.account(tx, c)
			d.Owed += max(0, a.Balance)
			d.Overdue += a.Overdue
			if a.Overdue > 0 {
				d.Late = append(d.Late, CustomerRow{Customer: c, Account: a})
			}
		}
		return nil
	})
	sort.Slice(d.Late, func(a, b int) bool { return d.Late[a].Overdue > d.Late[b].Overdue })
	d.Late = d.Late[:min(10, len(d.Late))]
	return d, err
}

// VanSum adds up the trips of a van.
type VanSum struct {
	Van                                 Van
	Trips, Planned, Visited, Bought     int
	Net, Tax, Cash, Card, Credit        Money // invoices less credit notes
	Collected, Expenses                 Money
	CashDiff, StockDiff, Damaged, Total Money
}

func (a *VanSum) add(b VanSum) {
	a.Trips, a.Planned, a.Visited, a.Bought = a.Trips+b.Trips, a.Planned+b.Planned, a.Visited+b.Visited, a.Bought+b.Bought
	a.Net, a.Tax, a.Total = a.Net+b.Net, a.Tax+b.Tax, a.Total+b.Total
	a.Cash, a.Card, a.Credit = a.Cash+b.Cash, a.Card+b.Card, a.Credit+b.Credit
	a.Collected, a.Expenses = a.Collected+b.Collected, a.Expenses+b.Expenses
	a.CashDiff, a.StockDiff, a.Damaged = a.CashDiff+b.CashDiff, a.StockDiff+b.StockDiff, a.Damaged+b.Damaged
}

// ProductSum adds up the sales of a product.
type ProductSum struct {
	Product   Product
	Sold      int
	Back, Bad int
	Net       Money
}

// Report is the result of a period, by the date of the trip.
type Report struct {
	Vans     []VanSum
	All      VanSum
	Products []ProductSum
}

// Report adds up trips from one date to another.
func (s *Service) Report(from, to Day) (Report, error) {
	var r Report
	err := s.db.View(func(tx *store.Tx) error {
		vans, products := map[int64]*VanSum{}, map[int64]*ProductSum{}
		product := func(id int64) *ProductSum {
			if products[id] == nil {
				p, _ := s.products.Get(tx, id)
				products[id] = &ProductSum{Product: p}
			}
			return products[id]
		}
		for _, t := range s.trips.List(tx, func(t Trip) bool { return t.Date >= from && t.Date <= to }) {
			v, err := s.tripView(tx, Who{Office: true}, t.ID)
			if err != nil {
				return err
			}
			x := VanSum{Van: v.Van, Trips: 1, Planned: v.Planned, Visited: v.Visited, Expenses: v.Money.Expenses, Total: v.Sold}
			for _, st := range v.Stops {
				if st.Bought {
					x.Bought++
				}
			}
			pay := func(how string, m Money) {
				switch how {
				case PayCash:
					x.Cash += m
				case PayCard:
					x.Card += m
				default:
					x.Credit += m
				}
			}
			for _, d := range v.Sales {
				x.Net, x.Tax = x.Net+d.Net, x.Tax+d.Tax
				pay(d.Pay, d.Total)
				for _, l := range d.Lines {
					p := product(l.ProductID)
					p.Sold, p.Net = p.Sold+l.Qty, p.Net+l.Net
				}
			}
			for _, d := range v.Credits {
				x.Net, x.Tax = x.Net-d.Net, x.Tax-d.Tax
				pay(d.Pay, -d.Total)
				for _, l := range d.Lines {
					p := product(l.ProductID)
					p.Back, p.Bad, p.Net = p.Back+l.Qty, p.Bad+l.Bad, p.Net-l.Net
				}
			}
			for _, d := range v.Receipts {
				x.Collected += d.Amount
			}
			if t.Status == TripSettled {
				x.CashDiff, x.StockDiff = t.CashDiff(), t.StockDiff()
			}
			for _, l := range v.Lines {
				x.Damaged += Money(l.Bad) * l.Price
			}
			if vans[t.VanID] == nil {
				vans[t.VanID] = &VanSum{Van: v.Van}
			}
			vans[t.VanID].add(x)
			r.All.add(x)
		}
		for _, x := range vans {
			r.Vans = append(r.Vans, *x)
		}
		for _, x := range products {
			r.Products = append(r.Products, *x)
		}
		return nil
	})
	sort.Slice(r.Vans, func(a, b int) bool { return r.Vans[a].Van.Code < r.Vans[b].Van.Code })
	sort.Slice(r.Products, func(a, b int) bool {
		if r.Products[a].Net != r.Products[b].Net {
			return r.Products[a].Net > r.Products[b].Net
		}
		return r.Products[a].Product.Code < r.Products[b].Product.Code
	})
	return r, err
}
