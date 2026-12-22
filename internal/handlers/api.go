package handlers

import (
	"math"
	"strings"

	"zenvosoft.com/van-sales-app/internal/domain"
	"zenvosoft.com/van-sales-app/internal/platform/fault"
	"zenvosoft.com/van-sales-app/internal/platform/store"
	"zenvosoft.com/van-sales-app/internal/platform/web"
)

func saleJSON(x domain.Sale) map[string]any {
	lines := []map[string]any{}
	for _, l := range x.Lines {
		lines = append(lines, map[string]any{"product": l.Code, "quantity": l.Qty, "price": l.Price.Float(), "discount_percent": l.Discount.Float(), "tax_percent": l.Rate.Float(), "net": l.Net.Float(), "tax": l.Tax.Float()})
	}
	return map[string]any{"id": x.ID, "number": x.Number, "date": x.Date, "due": x.Due, "customer": x.Buyer.Name, "paid": x.Pay, "net": x.Net.Float(), "tax": x.Tax.Float(), "total": x.Total.Float(), "lines": lines}
}

// apiSell writes an invoice for another program. ref makes it safe to send the
// same sale again after a lost answer.
func (s *server) apiSell(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	var in struct {
		Ref      string `json:"ref"`
		Customer string `json:"customer"`
		Pay      string `json:"paid"`
		Lines    []struct {
			Product  string  `json:"product"`
			Quantity int     `json:"quantity"`
			Discount float64 `json:"discount_percent"`
		} `json:"lines"`
	}
	if err := c.ReadJSON(&in); err != nil {
		return err
	}
	if in.Ref = strings.TrimSpace(in.Ref); in.Ref == "" || len(in.Ref) > 60 {
		return fault.Invalid("ref", "Send a ref of 1 to 60 characters that is different for each sale.")
	}
	if len(in.Lines) > 500 {
		return fault.Invalid("lines", "Send at most 500 lines.")
	}
	customer, err := s.svc.CustomerByCode(in.Customer)
	if err != nil {
		return fault.Invalid("customer", "There is no customer %.20s.", in.Customer)
	}
	list, err := s.svc.Products("", true)
	if err != nil {
		return err
	}
	order := domain.SaleInput{CustomerID: customer.ID, Pay: in.Pay, Key: "api:" + in.Ref}
	for _, l := range in.Lines {
		if !(l.Discount >= 0 && l.Discount <= 100) || math.Abs(l.Discount*100-math.Round(l.Discount*100)) > 1e-6 {
			return fault.Invalid("lines", "The discount must be from 0 to 100 with at most two decimals.")
		}
		i := 0
		for i < len(list) && !strings.EqualFold(list[i].Code, strings.TrimSpace(l.Product)) {
			i++
		}
		if i == len(list) {
			return fault.Invalid("lines", "There is no active product %.20s.", l.Product)
		}
		order.Lines = append(order.Lines, domain.SaleLine{ProductID: list[i].ID, Qty: l.Quantity, Discount: domain.Rate(domain.MoneyOf(l.Discount))})
	}
	sale, again, err := s.svc.Sell(who(c), id, order)
	if err != nil {
		return err
	}
	v, err := s.svc.SaleByID(who(c), sale)
	if err != nil {
		return err
	}
	out, status := saleJSON(v.Sale), 201
	if again {
		status = 200
	}
	out["sent_before"] = again
	return c.JSON(status, out)
}

func (s *server) apiStock(c *web.Ctx) error {
	vans, err := s.svc.Vans(false)
	if err != nil {
		return err
	}
	for _, x := range vans {
		if !strings.EqualFold(x.Code, c.R.PathValue("code")) {
			continue
		}
		v, err := s.svc.VanByID(x.ID)
		if err != nil {
			return err
		}
		rows := []map[string]any{}
		for _, r := range v.Stock {
			rows = append(rows, map[string]any{"product": r.Code, "name": r.Name, "good": r.Good, "damaged": r.Bad})
		}
		return c.JSON(200, map[string]any{"van": v.Code, "stock": rows})
	}
	return store.ErrNotFound
}

func (s *server) apiAccount(c *web.Ctx) error {
	r, err := s.svc.CustomerByCode(c.R.PathValue("code"))
	if err != nil {
		return err
	}
	open := []map[string]any{}
	for _, d := range r.Open {
		open = append(open, map[string]any{"invoice": d.Number, "due": d.Due, "open": d.Left.Float(), "days_late": d.Late})
	}
	return c.JSON(200, map[string]any{"customer": r.Code, "balance": r.Balance.Float(), "overdue": r.Overdue.Float(), "limit": r.Limit.Float(), "free": r.Free(r.Limit).Float(), "open": open})
}

// apiInvoices returns the documents of a period for the accounts.
func (s *server) apiInvoices(c *web.Ctx) error {
	from, to := queryDay(c, "from", domain.Today()), queryDay(c, "to", domain.Today())
	sales, err := s.svc.Sales("", 0, from, to)
	if err != nil {
		return err
	}
	credits, err := s.svc.CreditsBetween(0, from, to)
	if err != nil {
		return err
	}
	invoices, notes := []map[string]any{}, []map[string]any{}
	for _, x := range sales {
		invoices = append(invoices, saleJSON(x))
	}
	for _, x := range credits {
		notes = append(notes, map[string]any{"number": x.Number, "invoice": x.SaleNumber, "date": x.Date, "paid": x.Pay, "net": x.Net.Float(), "tax": x.Tax.Float(), "total": x.Total.Float()})
	}
	return c.JSON(200, map[string]any{"from": from, "to": to, "invoices": invoices, "credit_notes": notes})
}
