package handlers

import (
	"fmt"

	"zenvosoft.com/van-sales-app/internal/domain"
	"zenvosoft.com/van-sales-app/internal/platform/web"
)

type visitPage struct {
	domain.VisitView
	F       *web.Form
	Key     string
	Reasons []string
	Pay     []web.Option
}

var collectPay = []web.Option{{Value: domain.PayCash, Label: domain.PayText(domain.PayCash)}, {Value: domain.PayCard, Label: domain.PayText(domain.PayCard)}, {Value: domain.PayCheque, Label: domain.PayText(domain.PayCheque)}}

func (s *server) visitOpen(c *web.Ctx, customer int64) (visitPage, error) {
	id, err := c.PathID()
	if err != nil {
		return visitPage{}, err
	}
	d := visitPage{F: web.NewForm(nil), Key: newKey(), Reasons: domain.SkipReasons, Pay: collectPay}
	d.VisitView, err = s.svc.Visit(who(c), id, customer)
	return d, err
}

func (s *server) visit(c *web.Ctx) error {
	d, err := s.visitOpen(c, queryID(c, "customer"))
	if err != nil {
		return err
	}
	return c.Render("visit", d.Customer.Name, d)
}

// sellWays leaves out the account for customers who only buy for cash.
func sellWays(d domain.VisitView) []web.Option {
	out := []web.Option{{Value: domain.PayCash, Label: domain.PayText(domain.PayCash)}, {Value: domain.PayCard, Label: domain.PayText(domain.PayCard)}}
	if free := d.Customer.Free(d.Customer.Limit); free > 0 {
		out = append(out, web.Option{Value: domain.PayCredit, Label: fmt.Sprintf("On account, up to %s", free)})
	}
	return out
}

func (s *server) sellForm(c *web.Ctx) error {
	d, err := s.visitOpen(c, queryID(c, "customer"))
	if err != nil {
		return err
	}
	d.Pay = sellWays(d.VisitView)
	return c.Render("sell", "Sell to "+d.Customer.Name, d)
}

func (s *server) sell(c *web.Ctx) error {
	f := c.Form()
	id, err := c.PathID()
	if err != nil {
		return err
	}
	in := domain.SaleInput{CustomerID: f.ID("customer_id", "Customer", true), Key: f.Text("key", "Key", 60, true)}
	if err := bad(f); err != nil {
		return err
	}
	d, err := s.visitOpen(c, in.CustomerID)
	if err != nil {
		return err
	}
	d.Pay, d.F, d.Key = sellWays(d.VisitView), f, in.Key
	in.Pay = f.Text("pay", "How the customer pays", 10, true)
	list, err := s.svc.Products("", false)
	if err != nil {
		return err
	}
	// All products are read, not only those in stock: one that ran out since
	// the form was opened must be refused and not left out silently.
	for _, r := range list {
		qty := f.Int("qty_"+whole(r.ID), r.Code, 0, domain.MaxQty, false)
		disc := f.Float("disc_"+whole(r.ID), r.Code+", discount", 0, 100, false)
		if qty > 0 {
			in.Lines = append(in.Lines, domain.SaleLine{ProductID: r.ID, Qty: int(qty), Discount: domain.Rate(domain.MoneyOf(disc))})
		}
	}
	if f.OK() {
		sale, again, err := s.svc.Sell(who(c), id, in)
		if err == nil {
			text := "Invoice written."
			if again {
				text = "This invoice was written before. Nothing was booked twice."
			}
			return c.Redirect(fmt.Sprintf("/sales/%d", sale), "ok", text)
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return c.RenderInvalid("sell", "Sell to "+d.Customer.Name, d)
}

func (s *server) collect(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	customer, amount := f.ID("customer_id", "Customer", true), readMoney(f, "amount", "Amount", true)
	pay, ref, key := f.Choice("pay", "Paid by", collectPay, true), f.Text("ref", "Number of the cheque or payment", 60, false), f.Text("key", "Key", 60, false)
	if err := bad(f); err != nil {
		return err
	}
	receipt, err := s.svc.Collect(who(c), id, customer, amount, pay, ref, key)
	if err != nil {
		return err
	}
	return c.Redirect(fmt.Sprintf("/receipts/%d", receipt), "ok", "Payment booked.")
}

func (s *server) skip(c *web.Ctx) error {
	return action(c, "/trips/%d", "Stop noted.", func(f *web.Form, id int64) error {
		customer, reason := f.ID("customer_id", "Customer", true), f.Choice("reason", "Reason", named(domain.SkipReasons), true)
		if err := bad(f); err != nil {
			return err
		}
		return s.svc.SkipStop(who(c), id, customer, reason)
	})
}

func (s *server) saleRows(c *web.Ctx) ([]domain.Sale, error) {
	return s.svc.Sales(c.Query("q"), queryID(c, "van"), queryDay(c, "from", ""), queryDay(c, "to", ""))
}

func (s *server) saleList(c *web.Ctx) error {
	rows, err := s.saleRows(c)
	if err != nil {
		return err
	}
	d := listPage[domain.Sale]{F: filters(c, "q", "van", "from", "to"), Export: exportLink(c, "/sales/export.csv")}
	if d.Vans, err = s.vanOptions(false); err != nil {
		return err
	}
	d.Rows, d.Pager = web.Paginate(c, rows, 50)
	return c.Render("sales", "Invoices", d)
}

// saleExport writes one line for each line of an invoice or a credit note, with
// negative amounts for credit notes. The search text does not apply to them.
func (s *server) saleExport(c *web.Ctx) error {
	rows, err := s.saleRows(c)
	if err != nil {
		return err
	}
	var out [][]string
	add := func(kind, number, invoice string, d domain.Day, customer, pay string, lines []domain.Line, sign int) {
		for _, l := range lines {
			out = append(out, []string{kind, number, invoice, d.ISO(), customer, pay, l.Code, l.Name, whole(sign * l.Qty), l.Price.Plain(), l.Discount.Plain(), l.Rate.Plain(),
				(domain.Money(sign) * l.Net).Plain(), (domain.Money(sign) * l.Tax).Plain(), (domain.Money(sign) * l.Total()).Plain()})
		}
	}
	for _, x := range rows {
		add("invoice", x.Number, x.Number, x.Date, x.Buyer.Name, x.Pay, x.Lines, 1)
	}
	if c.Query("q") == "" {
		back, err := s.svc.CreditsBetween(queryID(c, "van"), queryDay(c, "from", ""), queryDay(c, "to", ""))
		if err != nil {
			return err
		}
		for _, x := range back {
			add("credit note", x.Number, x.SaleNumber, x.Date, x.Buyer.Name, x.Pay, x.Lines, -1)
		}
	}
	return c.CSV("invoices.csv", []string{"kind", "number", "invoice", "date", "customer", "paid", "product", "name", "quantity", "price", "discount_percent", "tax_percent", "net", "tax", "total"}, out)
}

type salePage struct {
	domain.SaleView
	F       *web.Form
	Key     string
	Ways    []web.Option
	CanBack bool
}

func (s *server) saleOpen(c *web.Ctx) (salePage, error) {
	id, err := c.PathID()
	if err != nil {
		return salePage{}, err
	}
	d := salePage{F: web.NewForm(nil), Key: newKey()}
	d.SaleView, err = s.svc.SaleByID(who(c), id)
	if d.Pay != domain.PayCredit {
		d.Ways = append(d.Ways, web.Option{Value: domain.PayCash, Label: "Pay back in cash"})
	}
	d.Ways = append(d.Ways, web.Option{Value: domain.PayCredit, Label: "Credit to the account"})
	for _, n := range d.Left {
		d.CanBack = d.CanBack || n > 0
	}
	return d, err
}

func (s *server) saleView(c *web.Ctx) error {
	d, err := s.saleOpen(c)
	if err != nil {
		return err
	}
	return c.Render("sale", "Invoice "+d.Number, d)
}

func (s *server) returnForm(c *web.Ctx) error {
	d, err := s.saleOpen(c)
	if err != nil {
		return err
	}
	return c.Render("return", "Return of "+d.Number, d)
}

func (s *server) takeBack(c *web.Ctx) error {
	d, err := s.saleOpen(c)
	if err != nil {
		return err
	}
	d.F = c.Form()
	d.Key = d.F.Text("key", "Key", 60, false)
	pay := d.F.Choice("pay", "The money", d.Ways, true)
	lines := make([]domain.ReturnLine, len(d.Lines))
	for i, l := range d.Lines {
		lines[i] = domain.ReturnLine{Good: int(d.F.Int(fmt.Sprintf("good_%d", i), l.Code, 0, domain.MaxQty, false)), Bad: int(d.F.Int(fmt.Sprintf("bad_%d", i), l.Code+", damaged", 0, domain.MaxQty, false))}
	}
	if d.F.OK() {
		id, err := s.svc.TakeBack(who(c), d.ID, lines, pay, d.Key)
		if err == nil {
			return c.Redirect(fmt.Sprintf("/credits/%d", id), "ok", "Credit note written.")
		}
		if !d.F.Absorb(err) {
			return err
		}
	}
	return c.RenderInvalid("return", "Return of "+d.Number, d)
}

func (s *server) creditView(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	p, err := s.svc.CreditByID(who(c), id)
	if err != nil {
		return err
	}
	return c.Render("credit", "Credit note "+p.Credit.Number, p)
}

func (s *server) receiptView(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	p, err := s.svc.ReceiptByID(who(c), id)
	if err != nil {
		return err
	}
	return c.Render("receipt", "Receipt "+p.Receipt.Number, p)
}
