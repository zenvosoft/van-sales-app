package handlers

import (
	"crypto/rand"
	"fmt"
	"sort"

	"zenvosoft.com/van-sales-app/internal/domain"
	"zenvosoft.com/van-sales-app/internal/platform/fault"
	"zenvosoft.com/van-sales-app/internal/platform/web"
)

// newKey marks a form, so that sending it twice makes one document.
func newKey() string { return rand.Text() }

type listPage[T any] struct {
	F      *web.Form
	Rows   []T
	Pager  web.Pager
	Vans   []web.Option
	Export string
}

func (s *server) vanOptions(activeOnly bool) ([]web.Option, error) {
	list, err := s.svc.Vans(activeOnly)
	out := make([]web.Option, 0, len(list))
	for _, v := range list {
		out = append(out, web.Option{Value: whole(v.ID), Label: v.Label() + ", " + v.Driver})
	}
	return out, err
}

func (s *server) tripList(c *web.Ctx) error {
	list, err := s.svc.Trips(who(c), queryID(c, "van"), false)
	if err != nil {
		return err
	}
	d := listPage[domain.TripView]{F: filters(c, "van")}
	if d.Vans, err = s.vanOptions(false); err != nil {
		return err
	}
	d.Rows, d.Pager = web.Paginate(c, list, 30)
	return c.Render("trips", "Trips", d)
}

func (s *server) tripEditor() (editor, error) {
	vans, err := s.vanOptions(true)
	return editor{Title: "Open a trip", Action: "/trips/new", Back: "/trips", New: true, X: vans}, err
}

func (s *server) tripNew(c *web.Ctx) error {
	e, err := s.tripEditor()
	if err != nil {
		return err
	}
	e.F = web.NewForm(map[string]string{"van_id": c.Query("van"), "date": domain.Today().ISO(), "float": "0"})
	return c.Render("trip_form", e.Title, e)
}

func (s *server) tripCreate(c *web.Ctx) error {
	e, err := s.tripEditor()
	if err != nil {
		return err
	}
	return saveForm(c, "trip_form", e, "Trip opened. Now prepare the load.", func(f *web.Form) (string, error) {
		van, date, change := f.ID("van_id", "Van", true), readDay(f, "date", "Date", true), readMoney(f, "float", "Cash for change", false)
		if !f.OK() {
			return "", nil
		}
		id, err := s.svc.StartTrip(c.Actor(), van, date, change)
		return fmt.Sprintf("/trips/%d/load", id), err
	})
}

type tripPage struct {
	domain.TripView
	Shops    []web.Option
	Expense  []string
	Key      string
	Mine     bool
	Counting bool
}

func (s *server) tripView(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	return s.showTrip(c, id)
}

func (s *server) showTrip(c *web.Ctx, id int64) error {
	v, err := s.svc.TripByID(who(c), id)
	if err != nil {
		return err
	}
	d := tripPage{TripView: v, Expense: domain.ExpenseKinds, Key: newKey(), Mine: v.Driver == c.Actor()}
	if v.Status == domain.TripOpen {
		shops, err := s.svc.Shops(who(c), id)
		if err != nil {
			return err
		}
		sort.Slice(shops, func(a, b int) bool { return shops[a].Name < shops[b].Name })
		for _, x := range shops {
			d.Shops = append(d.Shops, web.Option{Value: whole(x.ID), Label: x.Name + " (" + x.Code + ")"})
		}
	}
	return c.Render("trip", v.Van.Code+", "+v.Date.String(), d)
}

func (s *server) tripCancel(c *web.Ctx) error {
	return action(c, "/trips", "Trip cancelled.", func(_ *web.Form, id int64) error {
		return s.svc.CancelTrip(c.Actor(), id)
	})
}

type loadPage struct {
	F    *web.Form
	Trip domain.TripView
	Rows []domain.LoadRow
}

func (s *server) loadPage(c *web.Ctx) (loadPage, error) {
	id, err := c.PathID()
	if err != nil {
		return loadPage{}, err
	}
	d := loadPage{F: web.NewForm(nil)}
	d.Trip, d.Rows, err = s.svc.LoadList(id)
	return d, err
}

func (s *server) loadNew(c *web.Ctx) error {
	d, err := s.loadPage(c)
	if err != nil {
		return err
	}
	return c.Render("load", "Load "+d.Trip.Van.Code, d)
}

func (s *server) loadCreate(c *web.Ctx) error {
	d, err := s.loadPage(c)
	if err != nil {
		return err
	}
	d.F = c.Form()
	var lines []domain.Item
	for _, r := range d.Rows {
		n := d.F.Int("cases_"+whole(r.ID), r.Code+", cases", 0, domain.MaxQty, false)*int64(max(1, r.Case)) + d.F.Int("pieces_"+whole(r.ID), r.Code+", pieces", 0, domain.MaxQty, false)
		if n > 0 {
			lines = append(lines, domain.Item{ProductID: r.ID, Qty: int(n)})
		}
	}
	if d.F.OK() {
		err := s.svc.AddLoad(c.Actor(), d.Trip.ID, lines)
		if err == nil {
			return c.Redirect(fmt.Sprintf("/trips/%d", d.Trip.ID), "ok", "Load prepared. The driver has to accept it.")
		}
		if !d.F.Absorb(err) {
			return err
		}
	}
	return c.RenderInvalid("load", "Load "+d.Trip.Van.Code, d)
}

func (s *server) loadAccept(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	trip, err := s.svc.AcceptLoad(who(c), id)
	if err != nil {
		return err
	}
	return c.Redirect(fmt.Sprintf("/trips/%d", trip), "ok", "Load accepted. The goods are on the van.")
}

func (s *server) loadReject(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	trip, err := s.svc.WithdrawLoad(who(c), id)
	if err != nil {
		return err
	}
	return c.Redirect(fmt.Sprintf("/trips/%d", trip), "ok", "Load removed. It can be prepared again.")
}

func (s *server) tripLeave(c *web.Ctx) error {
	return action(c, "/trips/%d", "The van is on the road.", func(_ *web.Form, id int64) error {
		return s.svc.Leave(who(c), id)
	})
}

func (s *server) tripReturn(c *web.Ctx) error {
	return action(c, "/trips/%d", "The van is back. Goods and cash can be counted.", func(_ *web.Form, id int64) error {
		return s.svc.ReturnTrip(who(c), id)
	})
}

func (s *server) tripResume(c *web.Ctx) error {
	return action(c, "/trips/%d", "The van is on the road again.", func(_ *web.Form, id int64) error {
		return s.svc.ResumeTrip(c.Actor(), id)
	})
}

func (s *server) spend(c *web.Ctx) error {
	return action(c, "/trips/%d", "Expense booked.", func(f *web.Form, id int64) error {
		x := domain.Expense{Kind: f.Choice("kind", "Expense", named(domain.ExpenseKinds), true), Amount: readMoney(f, "amount", "Amount", true),
			Note: f.Text("note", "Note", 100, false), Key: f.Text("key", "Key", 60, false)}
		if err := bad(f); err != nil {
			return err
		}
		return s.svc.Spend(who(c), id, x)
	})
}

type countPage struct {
	F     *web.Form
	Trip  domain.TripView
	Known []domain.Product // were on the van during the trip
	Other []domain.Product
}

func (s *server) countPage(c *web.Ctx) (countPage, error) {
	id, err := c.PathID()
	if err != nil {
		return countPage{}, err
	}
	d := countPage{F: web.NewForm(nil)}
	if d.Trip, err = s.svc.TripByID(who(c), id); err != nil {
		return d, err
	}
	if d.Trip.Status != domain.TripReturned {
		return d, fault.Invalid("", "A trip is counted when the van is back and before the settlement.")
	}
	known := map[int64]bool{}
	for _, l := range d.Trip.Lines {
		known[l.ID] = true
		d.Known = append(d.Known, l.Product)
	}
	list, err := s.svc.Products("", true)
	for _, p := range list {
		if !known[p.ID] {
			d.Other = append(d.Other, p)
		}
	}
	return d, err
}

func (s *server) countForm(c *web.Ctx) error {
	d, err := s.countPage(c)
	if err != nil {
		return err
	}
	return c.Render("count", "Count "+d.Trip.Van.Code, d)
}

func (s *server) count(c *web.Ctx) error {
	d, err := s.countPage(c)
	if err != nil {
		return err
	}
	d.F = c.Form()
	found := map[int64]domain.Count{}
	read := func(list []domain.Product, required bool) {
		for _, p := range list {
			found[p.ID] = domain.Count{Good: int(d.F.Int("good_"+whole(p.ID), p.Code, 0, domain.MaxQty, required)), Bad: int(d.F.Int("bad_"+whole(p.ID), p.Code+", damaged", 0, domain.MaxQty, false))}
		}
	}
	read(d.Known, true)
	read(d.Other, false)
	cash := readMoney(d.F, "cash", "Cash", true)
	if d.F.OK() {
		err := s.svc.CountTrip(c.Actor(), d.Trip.ID, found, cash)
		if err == nil {
			return c.Redirect(fmt.Sprintf("/trips/%d", d.Trip.ID), "ok", "Count saved.")
		}
		if !d.F.Absorb(err) {
			return err
		}
	}
	return c.RenderInvalid("count", "Count "+d.Trip.Van.Code, d)
}

func (s *server) tripSettle(c *web.Ctx) error {
	return action(c, "/trips/%d", "Trip settled.", func(f *web.Form, id int64) error {
		goods := f.Choice("goods", "The goods", []web.Option{{Value: "stay"}, {Value: "unload"}}, true)
		note := f.Text("note", "Note", 500, false)
		if err := bad(f); err != nil {
			return err
		}
		return s.svc.SettleTrip(c.Actor(), id, goods == "stay", note)
	})
}
