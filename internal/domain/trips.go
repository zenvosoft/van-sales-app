package domain

import (
	"fmt"
	"sort"

	"zenvosoft.com/van-sales-app/internal/platform/audit"
	"zenvosoft.com/van-sales-app/internal/platform/fault"
	"zenvosoft.com/van-sales-app/internal/platform/store"
)

// trip reads a trip and checks that the person may see it.
func (s *Service) trip(tx *store.Tx, who Who, id int64) (Trip, error) {
	t, err := s.trips.Get(tx, id)
	if err == nil && !who.Office && t.Driver != who.Name {
		return t, fault.Denied("This is the trip of another driver.")
	}
	return t, err
}

// onRoad is a trip on which something can be sold, collected or spent.
func (s *Service) onRoad(tx *store.Tx, who Who, id int64) (Trip, error) {
	t, err := s.trip(tx, who, id)
	if err == nil && t.Status != TripOpen {
		return t, fault.Invalid("", "The van is not on the road. Status of the trip: %s.", t.StatusText())
	}
	return t, err
}

// StartTrip opens a trip for a van. Goods follow with a load.
func (s *Service) StartTrip(actor string, vanID int64, date Day, change Money) (int64, error) {
	var t Trip
	err := s.db.Update(func(tx *store.Tx) error {
		v, err := s.vans.Get(tx, vanID)
		if err != nil {
			return err
		}
		if days := Today().DaysUntil(date); days < -7 || days > 7 {
			return fault.Invalid("date", "The date of a trip is at most a week away.")
		}
		if !v.Active {
			return fault.Invalid("van_id", "This van is not active.")
		}
		if x, busy := s.trips.First(tx, func(x Trip) bool { return x.Status != TripSettled && (x.VanID == vanID || x.Driver == v.Driver) }); busy {
			return fault.Invalid("van_id", "The trip of %s with %s is not settled yet.", x.Date, x.Driver)
		}
		t = Trip{VanID: vanID, Driver: v.Driver, Date: date, Status: TripLoading, Float: change}
		if err := s.trips.Insert(tx, &t); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "opened", "trip", t.ID, fmt.Sprintf("van %s, driver %s, cash for change %s", v.Code, v.Driver, change))
	})
	return t.ID, err
}

// CancelTrip removes a trip that has not left.
func (s *Service) CancelTrip(actor string, id int64) error {
	return s.db.Update(func(tx *store.Tx) error {
		t, err := s.trips.Get(tx, id)
		if err != nil {
			return err
		}
		if t.Status != TripLoading {
			return fault.Invalid("", "The van has left already.")
		}
		for _, l := range s.loads.List(tx, func(l Load) bool { return l.TripID == id }) {
			if err := s.loads.Delete(tx, l.ID); err != nil {
				return err
			}
		}
		if err := s.trips.Delete(tx, id); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "cancelled", "trip", id, t.Date.ISO())
	})
}

// LoadRow is a product on the load form.
type LoadRow struct {
	Product
	Good    int // on the van
	Suggest int
}

// LoadList returns all products with a suggestion from the last trips.
func (s *Service) LoadList(id int64) (TripView, []LoadRow, error) {
	var v TripView
	var out []LoadRow
	err := s.db.View(func(tx *store.Tx) (err error) {
		if v, err = s.tripView(tx, Who{Office: true}, id); err != nil {
			return err
		}
		last := latest(s.trips.List(tx, func(t Trip) bool { return t.VanID == v.VanID && t.Status == TripSettled }), 4)
		use := map[int64]bool{}
		for _, t := range last {
			use[t.ID] = true
		}
		sold := map[int64]int{}
		for _, m := range s.moves.List(tx, func(m Move) bool { return use[m.TripID] && m.Kind == "sold" }) {
			sold[m.ProductID] -= m.Qty
		}
		good, _ := s.onVan(tx, v.VanID)
		for _, l := range v.Loads {
			if l.AcceptedBy == "" {
				for _, x := range l.Lines {
					good[x.ProductID] += x.Qty
				}
			}
		}
		for _, p := range s.productList(tx, "", true) {
			out = append(out, LoadRow{p, good[p.ID], suggest(sold[p.ID], len(last), good[p.ID], p.Case)})
		}
		return nil
	})
	return v, out, err
}

// AddLoad prepares goods for the van.
func (s *Service) AddLoad(actor string, id int64, lines []Item) error {
	return s.db.Update(func(tx *store.Tx) error {
		t, err := s.trips.Get(tx, id)
		if err != nil {
			return err
		}
		if t.Status != TripLoading && t.Status != TripOpen {
			return fault.Invalid("", "The van is back. Goods can be loaded for the next trip.")
		}
		if len(lines) == 0 {
			return fault.Invalid("", "Enter a quantity for at least one product.")
		}
		pieces := 0
		for _, x := range lines {
			p, err := s.products.Get(tx, x.ProductID)
			if err != nil {
				return err
			}
			if !p.Active || x.Qty < 1 || x.Qty > MaxQty {
				return fault.Invalid("", "%s: this quantity cannot be loaded.", p.Code)
			}
			pieces += x.Qty
		}
		l := Load{TripID: id, By: actor, Lines: lines}
		if err := s.loads.Insert(tx, &l); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "prepared a load", "trip", id, fmt.Sprintf("load %d, pieces: %d", l.ID, pieces))
	})
}

// load reads a load that waits for the driver.
func (s *Service) load(tx *store.Tx, who Who, id int64) (Load, Trip, error) {
	l, err := s.loads.Get(tx, id)
	if err != nil {
		return l, Trip{}, err
	}
	t, err := s.trip(tx, who, l.TripID)
	if err == nil && l.AcceptedBy != "" {
		err = fault.Invalid("", "This load was accepted already.")
	}
	return l, t, err
}

// AcceptLoad puts the goods on the van. The person who prepared the load
// cannot accept it. The first load starts the trip.
func (s *Service) AcceptLoad(who Who, id int64) (int64, error) {
	var t Trip
	err := s.db.Update(func(tx *store.Tx) error {
		l, x, err := s.load(tx, who, id)
		if err != nil {
			return err
		}
		t = x
		if l.By == who.Name {
			return fault.Invalid("", "You prepared this load. The driver, or somebody else, has to count and accept it.")
		}
		if t.Status != TripLoading && t.Status != TripOpen {
			return fault.Invalid("", "The van is back already.")
		}
		for _, x := range l.Lines {
			if err := s.move(tx, t, x.ProductID, x.Qty, false, "loaded", fmt.Sprintf("load %d", l.ID)); err != nil {
				return err
			}
		}
		l.AcceptedBy = who.Name
		if err := s.loads.Update(tx, &l); err != nil {
			return err
		}
		if t.Status == TripLoading {
			t.Status = TripOpen
			if err := s.trips.Update(tx, &t); err != nil {
				return err
			}
		}
		return s.audit.Add(tx, who.Name, "accepted a load", "trip", t.ID, fmt.Sprintf("load %d", id))
	})
	return t.ID, err
}

// Leave starts a trip without a new load, with the goods that stayed on the van.
func (s *Service) Leave(who Who, id int64) error {
	return s.db.Update(func(tx *store.Tx) error {
		t, err := s.trip(tx, who, id)
		if err != nil {
			return err
		}
		if t.Status != TripLoading {
			return fault.Invalid("", "The van has left already.")
		}
		if l, ok := s.loads.First(tx, func(l Load) bool { return l.TripID == id }); ok {
			return fault.Invalid("", "Load %d still waits. Accept or reject it first.", l.ID)
		}
		if len(s.stock(tx, t.VanID)) == 0 {
			return fault.Invalid("", "The van is empty. Prepare a load first.")
		}
		t.Status = TripOpen
		if err := s.trips.Update(tx, &t); err != nil {
			return err
		}
		return s.audit.Add(tx, who.Name, "left without a new load", "trip", id, "")
	})
}

// WithdrawLoad removes a load that nobody accepted, for example because the
// driver counted another quantity.
func (s *Service) WithdrawLoad(who Who, id int64) (int64, error) {
	var t Trip
	err := s.db.Update(func(tx *store.Tx) error {
		_, x, err := s.load(tx, who, id)
		if err != nil {
			return err
		}
		t = x
		if err := s.loads.Delete(tx, id); err != nil {
			return err
		}
		return s.audit.Add(tx, who.Name, "rejected a load", "trip", t.ID, fmt.Sprintf("load %d", id))
	})
	return t.ID, err
}

func (s *Service) move(tx *store.Tx, t Trip, product int64, qty int, bad bool, kind, doc string) error {
	if qty == 0 {
		return nil
	}
	return s.moves.Insert(tx, &Move{VanID: t.VanID, TripID: t.ID, ProductID: product, Qty: qty, Bad: bad, Kind: kind, Doc: doc})
}

// Stop is a customer on the round of today.
type Stop struct {
	Customer
	Sold   Money
	Bought bool
	Skip   string
	Extra  bool // not planned
}

// Done tells if the van was there.
func (x Stop) Done() bool { return x.Bought || x.Skip != "" }

// StockLine is the way of a product through the trip.
type StockLine struct {
	Product
	Start, Loaded, Sold, Back, Left, Bad int
}

// CountRow is a count with its product.
type CountRow struct {
	Count
	Product Product
}

// TripView is a trip with everything that happened on it.
type TripView struct {
	Trip
	Van      Van
	Stops    []Stop
	Visited  int // planned stops that are done
	Planned  int
	Loads    []Load
	Pending  int
	Names    map[int64]Product
	Lines    []StockLine
	Sales    []Sale
	Credits  []Credit
	Receipts []Receipt
	Expenses []Expense
	Money    Cash
	Sold     Money // invoices less credit notes, with tax
	Rows     []CountRow
	History  []audit.Entry
}

func (s *Service) tripView(tx *store.Tx, who Who, id int64) (TripView, error) {
	var v TripView
	t, err := s.trip(tx, who, id)
	if err != nil {
		return v, err
	}
	v.Trip = t
	if v.Van, err = s.vans.Get(tx, t.VanID); err != nil {
		return v, err
	}
	v.Loads = s.loads.List(tx, func(l Load) bool { return l.TripID == id })
	for _, l := range v.Loads {
		if l.AcceptedBy == "" {
			v.Pending++
		}
	}
	v.Sales = latest(s.sales.List(tx, func(x Sale) bool { return x.TripID == id }), 100_000)
	v.Credits = latest(s.credits.List(tx, func(x Credit) bool { return x.TripID == id }), 100_000)
	v.Receipts = latest(s.receipts.List(tx, func(x Receipt) bool { return x.TripID == id }), 100_000)
	v.Expenses = s.expenses.List(tx, func(x Expense) bool { return x.TripID == id })
	v.Money = Cash{Float: t.Float}
	stops := map[int64]*Stop{}
	visit := func(customer int64) *Stop {
		if stops[customer] == nil {
			stops[customer] = &Stop{}
		}
		return stops[customer]
	}
	for _, x := range v.Sales {
		v.Sold += x.Total
		if x.Pay == PayCash {
			v.Money.Sales += x.Total
		}
		st := visit(x.CustomerID)
		st.Sold, st.Bought = st.Sold+x.Total, true
	}
	for _, x := range v.Credits {
		v.Sold -= x.Total
		if x.Pay == PayCash {
			v.Money.Refunds += x.Total
		}
		st := visit(x.CustomerID)
		st.Sold -= x.Total
	}
	for _, x := range v.Receipts {
		if x.Pay == PayCash {
			v.Money.Receipts += x.Amount
		}
		visit(x.CustomerID)
	}
	for _, x := range v.Expenses {
		v.Money.Expenses += x.Amount
	}
	for _, x := range s.skips.List(tx, func(x Skip) bool { return x.TripID == id }) {
		visit(x.CustomerID).Skip = x.Reason
	}
	for _, c := range s.customers.List(tx, nil) {
		plan := c.Active && c.VanID == t.VanID && c.Planned(t.Date)
		st := stops[c.ID]
		if !plan && st == nil {
			continue
		}
		x := Stop{Extra: !plan}
		if st != nil {
			x.Sold, x.Bought, x.Skip = st.Sold, st.Bought, st.Skip
		}
		x.Customer = c
		if plan {
			v.Planned++
			if x.Done() {
				v.Visited++
			}
		}
		v.Stops = append(v.Stops, x)
	}
	sort.SliceStable(v.Stops, func(a, b int) bool {
		x, y := v.Stops[a], v.Stops[b]
		if x.Extra != y.Extra {
			return !x.Extra
		}
		if x.Position != y.Position {
			return x.Position < y.Position
		}
		return x.Code < y.Code
	})
	v.Names = map[int64]Product{}
	for _, p := range s.products.List(tx, nil) {
		v.Names[p.ID] = p
	}
	v.Lines = s.stockLines(tx, t, v.Names)
	for _, c := range t.Counts {
		v.Rows = append(v.Rows, CountRow{c, v.Names[c.ProductID]})
	}
	v.History = s.audit.For(tx, "trip", id)
	return v, nil
}

// stockLines follows each product through a trip. Moves of later trips are not
// part of it.
func (s *Service) stockLines(tx *store.Tx, t Trip, names map[int64]Product) []StockLine {
	lines := map[int64]*StockLine{}
	for _, m := range s.moves.List(tx, func(m Move) bool { return m.VanID == t.VanID && m.TripID <= t.ID }) {
		l := lines[m.ProductID]
		if l == nil {
			l = &StockLine{Product: names[m.ProductID]}
			lines[m.ProductID] = l
		}
		if m.TripID < t.ID {
			if !m.Bad {
				l.Start += m.Qty
			}
			continue
		}
		switch m.Kind {
		case "loaded":
			l.Loaded += m.Qty
		case "sold":
			l.Sold -= m.Qty
		case "returned":
			if m.Bad {
				l.Bad += m.Qty
			} else {
				l.Back += m.Qty
			}
		}
	}
	var out []StockLine
	for _, l := range lines {
		l.Left = l.Start + l.Loaded - l.Sold + l.Back
		if l.Start != 0 || l.Loaded != 0 || l.Sold != 0 || l.Back != 0 || l.Bad != 0 {
			out = append(out, *l)
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Code < out[b].Code })
	return out
}

// TripByID returns a trip for a driver or the office.
func (s *Service) TripByID(who Who, id int64) (TripView, error) {
	var v TripView
	err := s.db.View(func(tx *store.Tx) (err error) {
		v, err = s.tripView(tx, who, id)
		return err
	})
	return v, err
}

// Trips lists trips, the latest first.
func (s *Service) Trips(who Who, vanID int64, unsettled bool) ([]TripView, error) {
	var out []TripView
	err := s.db.View(func(tx *store.Tx) error {
		for _, t := range latest(s.trips.List(tx, func(t Trip) bool {
			return (who.Office || t.Driver == who.Name) && (vanID == 0 || t.VanID == vanID) && (!unsettled || t.Status != TripSettled)
		}), 1000) {
			v := TripView{Trip: t}
			v.Van, _ = s.vans.Get(tx, t.VanID)
			for _, x := range s.sales.List(tx, func(x Sale) bool { return x.TripID == t.ID }) {
				v.Sold += x.Total
			}
			for _, x := range s.credits.List(tx, func(x Credit) bool { return x.TripID == t.ID }) {
				v.Sold -= x.Total
			}
			out = append(out, v)
		}
		return nil
	})
	return out, err
}

// ReturnTrip ends the sales: the van is back and can be counted.
func (s *Service) ReturnTrip(who Who, id int64) error {
	return s.db.Update(func(tx *store.Tx) error {
		t, err := s.onRoad(tx, who, id)
		if err != nil {
			return err
		}
		if l, ok := s.loads.First(tx, func(l Load) bool { return l.TripID == id && l.AcceptedBy == "" }); ok {
			return fault.Invalid("", "Load %d still waits. Accept or reject it first.", l.ID)
		}
		t.Status = TripReturned
		if err := s.trips.Update(tx, &t); err != nil {
			return err
		}
		return s.audit.Add(tx, who.Name, "returned", "trip", id, "")
	})
}

// ResumeTrip sends a van out again that was reported back by mistake.
func (s *Service) ResumeTrip(actor string, id int64) error {
	return s.db.Update(func(tx *store.Tx) error {
		t, err := s.trips.Get(tx, id)
		if err != nil {
			return err
		}
		if t.Status != TripReturned || t.Counted {
			return fault.Invalid("", "Only a trip that is back and not counted can go on.")
		}
		t.Status = TripOpen
		if err := s.trips.Update(tx, &t); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "sent out again", "trip", id, "")
	})
}

// CountTrip records what was found on the van: good and damaged goods and the
// cash. Products without an entry count as zero.
func (s *Service) CountTrip(actor string, id int64, found map[int64]Count, cash Money) error {
	return s.db.Update(func(tx *store.Tx) error {
		v, err := s.tripView(tx, Who{Office: true}, id)
		if err != nil {
			return err
		}
		t := v.Trip
		if t.Status != TripReturned {
			return fault.Invalid("", "A trip is counted when the van is back and before the settlement.")
		}
		if t.Driver == actor {
			return fault.Invalid("", "This is your own trip. Somebody else has to count.")
		}
		good, bad := s.onVan(tx, t.VanID)
		t.Counts = nil
		for _, p := range s.productList(tx, "", false) {
			f := found[p.ID]
			if f.Good < 0 || f.Bad < 0 || f.Good > MaxQty || f.Bad > MaxQty {
				return fault.Invalid("", "%s: this quantity cannot be right.", p.Code)
			}
			if f.Good != 0 || f.Bad != 0 || good[p.ID] != 0 || bad[p.ID] != 0 {
				t.Counts = append(t.Counts, Count{ProductID: p.ID, Good: f.Good, Bad: f.Bad, DueGood: good[p.ID], DueBad: bad[p.ID], Price: p.Price})
			}
		}
		again := "counted"
		if t.Counted {
			again = "counted again"
		}
		t.Counted, t.CountedBy, t.Cash, t.CashDue = true, actor, cash, v.Money.Due()
		if err := s.trips.Update(tx, &t); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, again, "trip", id, fmt.Sprintf("cash %s, difference %s, goods difference %s", cash, t.CashDiff(), t.StockDiff()))
	})
}

// SettleTrip closes a trip after the count. Differences are booked, damaged
// goods leave the van, and good ones too unless they stay for the next trip.
func (s *Service) SettleTrip(actor string, id int64, keep bool, note string) error {
	return s.db.Update(func(tx *store.Tx) error {
		t, err := s.trips.Get(tx, id)
		if err != nil {
			return err
		}
		if t.Status != TripReturned || !t.Counted {
			return fault.Invalid("", "Count the goods and the cash first.")
		}
		if actor == t.Driver || actor == t.CountedBy {
			return fault.Invalid("", "Somebody other than the driver and the person who counted has to settle the trip.")
		}
		if t.Differs() && note == "" {
			return fault.Invalid("", "Something is missing or left over. Write down how it is handled.")
		}
		for _, c := range t.Counts {
			moves := []Move{{Qty: c.Good - c.DueGood, Kind: "difference"}, {Qty: c.Bad - c.DueBad, Bad: true, Kind: "difference"}, {Qty: -c.Bad, Bad: true, Kind: "unloaded"}}
			if !keep {
				moves = append(moves, Move{Qty: -c.Good, Kind: "unloaded"})
			}
			for _, m := range moves {
				if err := s.move(tx, t, c.ProductID, m.Qty, m.Bad, m.Kind, fmt.Sprintf("trip %d", id)); err != nil {
					return err
				}
			}
		}
		t.Status, t.SettledBy, t.SettledOn, t.Kept, t.Note = TripSettled, actor, Today(), keep, note
		if err := s.trips.Update(tx, &t); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "settled", "trip", id, fmt.Sprintf("cash difference %s, goods difference %s, goods stay on the van %t", t.CashDiff(), t.StockDiff(), keep))
	})
}
