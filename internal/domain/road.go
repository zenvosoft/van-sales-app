package domain

import (
	"fmt"

	"zenvosoft.com/van-sales-app/internal/platform/audit"
	"zenvosoft.com/van-sales-app/internal/platform/fault"
	"zenvosoft.com/van-sales-app/internal/platform/store"
)

// served reads a customer that this trip may sell to.
func (s *Service) served(tx *store.Tx, t Trip, id int64) (Customer, error) {
	c, err := s.customers.Get(tx, id)
	if err != nil {
		return c, err
	}
	if !c.Active {
		return c, fault.Invalid("", "This customer is not active.")
	}
	if c.VanID != 0 && c.VanID != t.VanID {
		return c, fault.Denied("This customer belongs to another van.")
	}
	return c, nil
}

func buyer(c Customer) Buyer { return Buyer{c.Name, c.Address, c.TaxNo} }

// VisitView is what a driver needs in front of a customer.
type VisitView struct {
	Trip     Trip
	Van      Van
	Customer CustomerView
	Stock    []StockRow // good stock of products on sale
	Settings Settings
	Cash     Money
}

// Visit opens a customer on a trip.
func (s *Service) Visit(who Who, tripID, customerID int64) (VisitView, error) {
	var v VisitView
	err := s.db.View(func(tx *store.Tx) error {
		t, err := s.onRoad(tx, who, tripID)
		if err != nil {
			return err
		}
		c, err := s.served(tx, t, customerID)
		if err != nil {
			return err
		}
		v.Trip, v.Settings = t, s.config(tx)
		if v.Van, err = s.vans.Get(tx, t.VanID); err != nil {
			return err
		}
		if v.Customer, err = s.customerView(tx, c.ID, 8); err != nil {
			return err
		}
		for _, r := range s.stock(tx, t.VanID) {
			if r.Good > 0 && r.Active {
				v.Stock = append(v.Stock, r)
			}
		}
		full, err := s.tripView(tx, who, tripID)
		v.Cash = full.Money.Due()
		return err
	})
	return v, err
}

// Shops lists the customers a trip may sell to.
func (s *Service) Shops(who Who, tripID int64) ([]Customer, error) {
	var out []Customer
	err := s.db.View(func(tx *store.Tx) error {
		t, err := s.trip(tx, who, tripID)
		if err != nil {
			return err
		}
		out = s.customers.List(tx, func(c Customer) bool { return c.Active && (c.VanID == 0 || c.VanID == t.VanID) })
		return nil
	})
	return out, err
}

// SaleInput is an order at the van.
type SaleInput struct {
	CustomerID int64
	Pay        string
	Key        string
	Lines      []SaleLine
}

// SaleLine is one product of an order.
type SaleLine struct {
	ProductID int64
	Qty       int
	Discount  Rate
}

// Sell writes an invoice and takes the goods from the van. If the same form
// arrives again, the invoice from the first time is returned.
func (s *Service) Sell(who Who, tripID int64, in SaleInput) (id int64, again bool, err error) {
	err = s.db.Update(func(tx *store.Tx) error {
		if in.Key != "" {
			if x, ok := s.sales.First(tx, func(x Sale) bool { return x.Key == in.Key && x.TripID == tripID }); ok {
				if _, err := s.trip(tx, who, tripID); err != nil {
					return err
				}
				id, again = x.ID, true
				return nil
			}
		}
		t, err := s.onRoad(tx, who, tripID)
		if err != nil {
			return err
		}
		c, err := s.served(tx, t, in.CustomerID)
		if err != nil {
			return err
		}
		if len(in.Lines) == 0 {
			return fault.Invalid("", "Enter a quantity for at least one product.")
		}
		set := s.config(tx)
		good, _ := s.onVan(tx, t.VanID)
		seen := map[int64]bool{}
		x := Sale{Key: in.Key, TripID: t.ID, VanID: t.VanID, CustomerID: c.ID, Date: Today(), Pay: in.Pay, By: who.Name, Buyer: buyer(c)}
		for _, l := range in.Lines {
			p, err := s.products.Get(tx, l.ProductID)
			if err != nil {
				return err
			}
			if !p.Active || l.Qty < 1 || l.Qty > MaxQty {
				return fault.Invalid("", "%s: this quantity cannot be sold.", p.Code)
			}
			if seen[p.ID] {
				return fault.Invalid("", "%s is on the invoice twice.", p.Code)
			}
			seen[p.ID] = true
			if good[p.ID] < l.Qty {
				return fault.Invalid("", "%s: only %d on the van.", p.Label(), good[p.ID])
			}
			good[p.ID] -= l.Qty
			if l.Discount < 0 || l.Discount > set.MaxDiscount {
				return fault.Invalid("", "%s: the discount can be at most %s.", p.Code, set.MaxDiscount)
			}
			x.Lines = append(x.Lines, price(Line{ProductID: p.ID, Code: p.Code, Name: p.Name, Unit: p.Unit, Qty: l.Qty, Price: p.Price, Discount: l.Discount, Rate: p.Tax}))
		}
		x.Net, x.Tax, x.Total = sums(x.Lines)
		x.Due = x.Date
		switch in.Pay {
		case PayCash, PayCard:
		case PayCredit:
			a := s.account(tx, c)
			if set.BlockOverdue && a.Overdue > 0 {
				return fault.Invalid("pay", "%s are overdue. Collect them first, or sell for cash.", a.Overdue)
			}
			if x.Total > a.Free(c.Limit) {
				return fault.Invalid("pay", "Only %s are free on the account, and this invoice is %s.", a.Free(c.Limit), x.Total)
			}
			x.Due = x.Date.Add(c.Terms)
		default:
			return fault.Invalid("pay", "Choose how the customer pays.")
		}
		v, err := s.vans.Get(tx, t.VanID)
		if err != nil {
			return err
		}
		v.Invoices++
		x.Number = fmt.Sprintf("%s-%06d", v.Code, v.Invoices)
		if err := s.vans.Update(tx, &v); err != nil {
			return err
		}
		if err := s.sales.Insert(tx, &x); err != nil {
			return err
		}
		for _, l := range x.Lines {
			if err := s.move(tx, t, l.ProductID, -l.Qty, false, "sold", x.Number); err != nil {
				return err
			}
		}
		if err := s.unskip(tx, t.ID, c.ID); err != nil {
			return err
		}
		id = x.ID
		return s.audit.Add(tx, who.Name, "sold", "sale", x.ID, fmt.Sprintf("%s, %s, %s", x.Number, x.Total, x.PayText()))
	})
	return id, again, err
}

// unskip forgets that a stop was without a sale.
func (s *Service) unskip(tx *store.Tx, tripID, customerID int64) error {
	for _, x := range s.skips.List(tx, func(x Skip) bool { return x.TripID == tripID && x.CustomerID == customerID }) {
		if err := s.skips.Delete(tx, x.ID); err != nil {
			return err
		}
	}
	return nil
}

// SaleView is an invoice with its credit notes.
type SaleView struct {
	Sale
	Settings Settings
	Van      Van
	Driver   string
	Sums     []TaxSum
	Credits  []Credit
	Left     []int // pieces of each line that can still come back
	History  []audit.Entry
}

func (s *Service) saleView(tx *store.Tx, who Who, id int64) (SaleView, error) {
	var v SaleView
	x, err := s.sales.Get(tx, id)
	if err != nil {
		return v, err
	}
	t, err := s.trips.Get(tx, x.TripID)
	if err != nil {
		return v, err
	}
	if !who.Office && t.Driver != who.Name {
		// Another driver may take goods back when the van is the same now.
		if _, ok := s.trips.First(tx, func(n Trip) bool { return n.VanID == x.VanID && n.Driver == who.Name && n.Status != TripSettled }); !ok {
			return v, fault.Denied("This is the invoice of another van.")
		}
	}
	v.Sale, v.Settings, v.Driver, v.Sums = x, s.config(tx), t.Driver, TaxSums(x.Lines)
	v.Van, _ = s.vans.Get(tx, x.VanID)
	v.Credits = s.credits.List(tx, func(c Credit) bool { return c.SaleID == id })
	for _, l := range x.Lines {
		v.Left = append(v.Left, l.Qty)
	}
	for _, c := range v.Credits {
		for _, l := range c.Lines {
			for i := range x.Lines {
				if x.Lines[i].ProductID == l.ProductID {
					v.Left[i] -= l.Qty
				}
			}
		}
	}
	v.History = s.audit.For(tx, "sale", id)
	return v, nil
}

// SaleByID returns an invoice.
func (s *Service) SaleByID(who Who, id int64) (SaleView, error) {
	var v SaleView
	err := s.db.View(func(tx *store.Tx) (err error) {
		v, err = s.saleView(tx, who, id)
		return err
	})
	return v, err
}

// Sales lists invoices, the latest first.
func (s *Service) Sales(q string, vanID int64, from, to Day) ([]Sale, error) {
	var out []Sale
	err := s.db.View(func(tx *store.Tx) error {
		out = latest(s.sales.List(tx, func(x Sale) bool {
			return (vanID == 0 || x.VanID == vanID) && x.Date >= from && (to == "" || x.Date <= to) && contains(x.Number+" "+x.Buyer.Name, q)
		}), 1_000_000)
		return nil
	})
	return out, err
}

// CreditsBetween lists credit notes for the export.
func (s *Service) CreditsBetween(vanID int64, from, to Day) ([]Credit, error) {
	var out []Credit
	err := s.db.View(func(tx *store.Tx) error {
		out = latest(s.credits.List(tx, func(x Credit) bool {
			return (vanID == 0 || x.VanID == vanID) && x.Date >= from && (to == "" || x.Date <= to)
		}), 1_000_000)
		return nil
	})
	return out, err
}

// ReturnLine is what came back of a line of an invoice.
type ReturnLine struct{ Good, Bad int }

// TakeBack writes a credit note. The goods return to the van that is on the
// road with this driver; damaged goods are kept apart. lines has one entry for
// each line of the invoice.
func (s *Service) TakeBack(who Who, saleID int64, lines []ReturnLine, pay, key string) (int64, error) {
	var id int64
	err := s.db.Update(func(tx *store.Tx) error {
		v, err := s.saleView(tx, who, saleID)
		if err != nil {
			return err
		}
		if key != "" {
			if x, ok := s.credits.First(tx, func(x Credit) bool { return x.Key == key && x.SaleID == saleID }); ok {
				id = x.ID
				return nil
			}
		}
		t, ok := s.trips.First(tx, func(t Trip) bool { return t.VanID == v.VanID && t.Status == TripOpen })
		if !ok {
			return fault.Invalid("", "The van %s is not on the road, so it cannot take goods back.", v.Van.Code)
		}
		if _, err := s.trip(tx, who, t.ID); err != nil {
			return err
		}
		if c, err := s.customers.Get(tx, v.CustomerID); err != nil {
			return err
		} else if c.Erased {
			return fault.Invalid("", "The data of this customer was erased.")
		}
		x := Credit{Key: key, SaleID: saleID, SaleNumber: v.Number, TripID: t.ID, VanID: t.VanID, CustomerID: v.CustomerID, Date: Today(), Pay: pay, By: who.Name, Buyer: v.Buyer}
		if len(lines) != len(v.Lines) {
			return fault.Invalid("", "The invoice has other lines.")
		}
		for i, r := range lines {
			n := r.Good + r.Bad
			if r.Good < 0 || r.Bad < 0 || n > v.Left[i] {
				return fault.Invalid("", "%s: at most %d can come back.", v.Lines[i].Code, v.Left[i])
			}
			if n == 0 {
				continue
			}
			l := giveBack(v.Lines[i], v.Lines[i].Qty-v.Left[i], n)
			l.Bad = r.Bad
			x.Lines = append(x.Lines, l)
		}
		if len(x.Lines) == 0 {
			return fault.Invalid("", "Enter what comes back.")
		}
		x.Net, x.Tax, x.Total = sums(x.Lines)
		switch {
		case pay == PayCash && v.Pay == PayCredit:
			return fault.Invalid("pay", "This invoice was sold on account, so the return is credited to the account.")
		case pay == PayCash:
			full, err := s.tripView(tx, who, t.ID)
			if err != nil {
				return err
			}
			if x.Total > full.Money.Due() {
				return fault.Invalid("pay", "There are only %s in cash on the van. Credit the account instead.", full.Money.Due())
			}
		case pay != PayCredit:
			return fault.Invalid("pay", "Choose how the customer gets the money.")
		}
		van := v.Van
		van.Credits++
		x.Number = fmt.Sprintf("%s-C%06d", van.Code, van.Credits)
		if err := s.vans.Update(tx, &van); err != nil {
			return err
		}
		if err := s.credits.Insert(tx, &x); err != nil {
			return err
		}
		for _, l := range x.Lines {
			if err := s.move(tx, t, l.ProductID, l.Qty-l.Bad, false, "returned", x.Number); err != nil {
				return err
			}
			if err := s.move(tx, t, l.ProductID, l.Bad, true, "returned", x.Number); err != nil {
				return err
			}
		}
		id = x.ID
		return s.audit.Add(tx, who.Name, "took goods back", "sale", saleID, fmt.Sprintf("%s, %s, %s", x.Number, x.Total, x.PayText()))
	})
	return id, err
}

// Paper is a credit note or a receipt with what is printed around it.
type Paper struct {
	Settings Settings
	Van      Van
	Credit   Credit
	Sums     []TaxSum
	Receipt  Receipt
	Balance  Money
}

func (s *Service) paper(tx *store.Tx, who Who, tripID int64) (Paper, error) {
	t, err := s.trip(tx, who, tripID)
	if err != nil {
		return Paper{}, err
	}
	v, err := s.vans.Get(tx, t.VanID)
	return Paper{Settings: s.config(tx), Van: v}, err
}

// CreditByID returns a credit note.
func (s *Service) CreditByID(who Who, id int64) (Paper, error) {
	var p Paper
	err := s.db.View(func(tx *store.Tx) error {
		x, err := s.credits.Get(tx, id)
		if err != nil {
			return err
		}
		p, err = s.paper(tx, who, x.TripID)
		p.Credit, p.Sums = x, TaxSums(x.Lines)
		return err
	})
	return p, err
}

// ReceiptByID returns a receipt.
func (s *Service) ReceiptByID(who Who, id int64) (Paper, error) {
	var p Paper
	err := s.db.View(func(tx *store.Tx) error {
		x, err := s.receipts.Get(tx, id)
		if err != nil {
			return err
		}
		if p, err = s.paper(tx, who, x.TripID); err != nil {
			return err
		}
		c, err := s.customers.Get(tx, x.CustomerID)
		p.Receipt, p.Balance = x, s.account(tx, c).Balance
		return err
	})
	return p, err
}

// Collect takes money for the account of a customer.
func (s *Service) Collect(who Who, tripID, customerID int64, amount Money, pay, ref, key string) (int64, error) {
	var id int64
	err := s.db.Update(func(tx *store.Tx) error {
		t, err := s.trip(tx, who, tripID)
		if err != nil {
			return err
		}
		if key != "" {
			if x, ok := s.receipts.First(tx, func(x Receipt) bool { return x.Key == key && x.TripID == tripID }); ok {
				id = x.ID
				return nil
			}
		}
		if t, err = s.onRoad(tx, who, tripID); err != nil {
			return err
		}
		c, err := s.served(tx, t, customerID)
		if err != nil {
			return err
		}
		if a := s.account(tx, c); amount <= 0 || amount > a.Balance {
			return fault.Invalid("amount", "The customer owes %s. Enter an amount up to that.", max(0, a.Balance))
		}
		if pay != PayCash && pay != PayCard && pay != PayCheque {
			return fault.Invalid("pay", "Choose how the customer pays.")
		}
		if pay == PayCheque && ref == "" {
			return fault.Invalid("ref", "Enter the number of the cheque.")
		}
		v, err := s.vans.Get(tx, t.VanID)
		if err != nil {
			return err
		}
		v.Receipts++
		x := Receipt{Number: fmt.Sprintf("%s-P%06d", v.Code, v.Receipts), Key: key, TripID: t.ID, VanID: t.VanID, CustomerID: c.ID, Date: Today(), Amount: amount, Pay: pay, Ref: ref, By: who.Name, Buyer: buyer(c)}
		if err := s.vans.Update(tx, &v); err != nil {
			return err
		}
		if err := s.receipts.Insert(tx, &x); err != nil {
			return err
		}
		id = x.ID
		return s.audit.Add(tx, who.Name, "collected", "trip", t.ID, fmt.Sprintf("%s, %s, %s", x.Number, amount, x.PayText()))
	})
	return id, err
}

// SkipStop notes why a customer did not buy. The last reason counts.
func (s *Service) SkipStop(who Who, tripID, customerID int64, reason string) error {
	return s.db.Update(func(tx *store.Tx) error {
		t, err := s.onRoad(tx, who, tripID)
		if err != nil {
			return err
		}
		c, err := s.served(tx, t, customerID)
		if err != nil {
			return err
		}
		if _, sold := s.sales.First(tx, func(x Sale) bool { return x.TripID == tripID && x.CustomerID == customerID }); sold {
			return fault.Invalid("", "This customer bought something on this trip.")
		}
		if err := s.unskip(tx, tripID, customerID); err != nil {
			return err
		}
		if err := s.skips.Insert(tx, &Skip{TripID: tripID, CustomerID: customerID, Reason: reason, By: who.Name}); err != nil {
			return err
		}
		return s.audit.Add(tx, who.Name, "stop without a sale", "trip", tripID, c.Code+": "+reason)
	})
}

// Spend books money that the driver paid from the cash of the van.
func (s *Service) Spend(who Who, tripID int64, in Expense) error {
	return s.db.Update(func(tx *store.Tx) error {
		if _, err := s.onRoad(tx, who, tripID); err != nil {
			return err
		}
		if _, dup := s.expenses.First(tx, func(x Expense) bool { return x.TripID == tripID && x.Key == in.Key && in.Key != "" }); dup {
			return nil
		}
		v, err := s.tripView(tx, who, tripID)
		if err != nil {
			return err
		}
		if in.Amount <= 0 || in.Amount > v.Money.Due() {
			return fault.Invalid("amount", "There are %s in cash on the van. Enter an amount up to that.", v.Money.Due())
		}
		in.TripID, in.By = tripID, who.Name
		if err := s.expenses.Insert(tx, &in); err != nil {
			return err
		}
		return s.audit.Add(tx, who.Name, "spent", "trip", tripID, fmt.Sprintf("%s: %s", in.Kind, in.Amount))
	})
}
