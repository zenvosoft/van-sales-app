package handlers

import (
	"fmt"

	"zenvosoft.com/van-sales-app/internal/domain"
	"zenvosoft.com/van-sales-app/internal/platform/fault"
	"zenvosoft.com/van-sales-app/internal/platform/web"
)

// pasted returns the text of a form, or else the file that came with it.
func pasted(c *web.Ctx) ([]byte, error) {
	if text := c.Form().Get("text"); text != "" {
		return []byte(text), nil
	}
	return c.Upload("file")
}

// importPage is the form for a CSV file; X holds its columns.
func importPage(what, back, columns string) editor {
	return editor{F: web.NewForm(nil), Title: "Import " + what, Action: back + "/import", Back: back, X: columns}
}

func (s *server) runImport(c *web.Ctx, e editor, run func(actor string, raw []byte) (int, int, error)) error {
	e.F = c.Form()
	raw, err := pasted(c)
	if err == nil {
		var added, changed int
		if added, changed, err = run(c.Actor(), raw); err == nil {
			return c.Redirect(e.Back, "ok", fmt.Sprintf("Added: %d, changed: %d.", added, changed))
		}
	}
	if !e.F.Absorb(err) {
		return err
	}
	return c.RenderInvalid("import", e.Title, e)
}

func (s *server) customerImportForm(c *web.Ctx) error {
	return c.Render("import", "Import customers", importPage("customers", "/customers", domain.CustomerColumns))
}

func (s *server) customerImport(c *web.Ctx) error {
	return s.runImport(c, importPage("customers", "/customers", domain.CustomerColumns), s.svc.ImportCustomers)
}

func (s *server) productImportForm(c *web.Ctx) error {
	return c.Render("import", "Import products", importPage("products", "/products", domain.ProductColumns))
}

func (s *server) productImport(c *web.Ctx) error {
	return s.runImport(c, importPage("products", "/products", domain.ProductColumns), s.svc.ImportProducts)
}

func (s *server) productList(c *web.Ctx) error {
	list, err := s.svc.Products(c.Query("q"), false)
	if err != nil {
		return err
	}
	d := listPage[domain.Product]{F: filters(c, "q")}
	d.Rows, d.Pager = web.Paginate(c, list, 50)
	return c.Render("products", "Products", d)
}

func (s *server) productNew(c *web.Ctx) error {
	return c.Render("product_form", "Add product", editor{Title: "Add product", Action: "/products/new", Back: "/products", New: true,
		F: web.NewForm(map[string]string{"unit": "piece", "case": "1", "tax": "0", "active": web.Checked(true)})})
}

func (s *server) productSave(c *web.Ctx, e editor, id int64) error {
	return saveForm(c, "product_form", e, "Product saved.", func(f *web.Form) (string, error) {
		in := domain.Product{Code: f.Text("code", "Code", 20, true), Name: f.Text("name", "Name", 100, true), Unit: f.Text("unit", "Unit", 20, true),
			Case: int(f.Int("case", "Pieces in a case", 1, 10_000, true)), Price: readMoney(f, "price", "Price", true),
			Tax: domain.Rate(domain.MoneyOf(f.Float("tax", "Tax", 0, 100, true))), Active: f.Bool("active")}
		if in.Price > domain.MaxPrice {
			f.Fail("price", "The price is too high.")
		}
		if !f.OK() {
			return "", nil
		}
		return "/products", s.svc.SaveProduct(c.Actor(), id, in)
	})
}

func (s *server) productCreate(c *web.Ctx) error {
	return s.productSave(c, editor{Title: "Add product", Action: "/products/new", Back: "/products", New: true}, 0)
}

func (s *server) productOpen(c *web.Ctx) (editor, domain.Product, error) {
	id, err := c.PathID()
	if err != nil {
		return editor{}, domain.Product{}, err
	}
	p, err := s.svc.ProductByID(id)
	return editor{Title: "Edit " + p.Code, Action: fmt.Sprintf("/products/%d/edit", id), Back: "/products"}, p, err
}

func (s *server) productEdit(c *web.Ctx) error {
	e, p, err := s.productOpen(c)
	if err != nil {
		return err
	}
	e.F = web.NewForm(map[string]string{"code": p.Code, "name": p.Name, "unit": p.Unit, "case": whole(p.Case), "price": p.Price.Plain(), "tax": p.Tax.Plain(), "active": web.Checked(p.Active)})
	return c.Render("product_form", e.Title, e)
}

func (s *server) productUpdate(c *web.Ctx) error {
	e, p, err := s.productOpen(c)
	if err != nil {
		return err
	}
	return s.productSave(c, e, p.ID)
}

func (s *server) vanList(c *web.Ctx) error {
	list, err := s.svc.Vans(false)
	if err != nil {
		return err
	}
	return c.Render("vans", "Vans", list)
}

func (s *server) vanView(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.VanByID(id)
	if err != nil {
		return err
	}
	return c.Render("van", v.Label(), v)
}

func (s *server) vanNew(c *web.Ctx) error {
	return c.Render("van_form", "Add van", editor{Title: "Add van", Action: "/vans/new", Back: "/vans", New: true, F: web.NewForm(map[string]string{"active": web.Checked(true)})})
}

func (s *server) vanSave(c *web.Ctx, e editor, id int64) error {
	return saveForm(c, "van_form", e, "Van saved.", func(f *web.Form) (string, error) {
		in := domain.Van{Code: f.Text("code", "Code", 10, true), Name: f.Text("name", "Name", 60, false), Plate: f.Text("plate", "Number plate", 20, false),
			Driver: f.Text("driver", "Login of the driver", 60, true), Active: f.Bool("active")}
		if !f.OK() {
			return "", nil
		}
		id, err := s.svc.SaveVan(c.Actor(), id, in)
		return fmt.Sprintf("/vans/%d", id), err
	})
}

func (s *server) vanCreate(c *web.Ctx) error {
	return s.vanSave(c, editor{Title: "Add van", Action: "/vans/new", Back: "/vans", New: true}, 0)
}

func (s *server) vanOpen(c *web.Ctx) (editor, domain.Van, error) {
	id, err := c.PathID()
	if err != nil {
		return editor{}, domain.Van{}, err
	}
	v, err := s.svc.VanByID(id)
	return editor{Title: "Edit " + v.Code, Action: fmt.Sprintf("/vans/%d/edit", id), Back: fmt.Sprintf("/vans/%d", id)}, v.Van, err
}

func (s *server) vanEdit(c *web.Ctx) error {
	e, v, err := s.vanOpen(c)
	if err != nil {
		return err
	}
	e.F = web.NewForm(map[string]string{"code": v.Code, "name": v.Name, "plate": v.Plate, "driver": v.Driver, "active": web.Checked(v.Active)})
	return c.Render("van_form", e.Title, e)
}

func (s *server) vanUpdate(c *web.Ctx) error {
	e, v, err := s.vanOpen(c)
	if err != nil {
		return err
	}
	return s.vanSave(c, e, v.ID)
}

func (s *server) customerList(c *web.Ctx) error {
	list, err := s.svc.Customers(c.Query("q"), queryID(c, "van"), c.Query("owing") == "on")
	if err != nil {
		return err
	}
	d := listPage[domain.CustomerRow]{F: filters(c, "q", "van", "owing")}
	if d.Vans, err = s.vanOptions(false); err != nil {
		return err
	}
	d.Rows, d.Pager = web.Paginate(c, list, 50)
	return c.Render("customers", "Customers", d)
}

func (s *server) customerView(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.CustomerByID(id)
	if err != nil {
		return err
	}
	return c.Render("customer", v.Label(), v)
}

// weekday is a tick box, starting with Monday.
type weekday struct{ Field, Name string }

type customerChoices struct {
	Vans []web.Option
	Days []weekday
}

func (s *server) customerEditor(title, act, back string, isNew bool) (editor, error) {
	x := customerChoices{}
	for i := 1; i <= 7; i++ {
		x.Days = append(x.Days, weekday{fmt.Sprintf("day_%d", i%7), domain.WeekdayNames[i%7]})
	}
	var err error
	x.Vans, err = s.vanOptions(true)
	return editor{Title: title, Action: act, Back: back, New: isNew, X: x}, err
}

func (s *server) customerNew(c *web.Ctx) error {
	e, err := s.customerEditor("Add customer", "/customers/new", "/customers", true)
	if err != nil {
		return err
	}
	e.F = web.NewForm(map[string]string{"position": "0", "limit": "0", "terms": "0", "opening": "0", "active": web.Checked(true)})
	return c.Render("customer_form", e.Title, e)
}

func (s *server) customerSave(c *web.Ctx, e editor, id int64) error {
	return saveForm(c, "customer_form", e, "Customer saved.", func(f *web.Form) (string, error) {
		in := domain.Customer{Code: f.Text("code", "Code", 20, true), Name: f.Text("name", "Name", 100, true), Address: f.Text("address", "Address", 200, false),
			Phone: f.Text("phone", "Phone", 40, false), TaxNo: f.Text("tax_no", "Tax number", 40, false), VanID: f.ID("van_id", "Van", false),
			Position: int(f.Int("position", "Place in the round", 0, 9999, false)), Limit: readMoney(f, "limit", "Credit limit", false),
			Terms: int(f.Int("terms", "Days to pay", 0, 365, false)), Active: f.Bool("active")}
		for i := range 7 {
			if f.Bool(fmt.Sprintf("day_%d", i)) {
				in.Days += whole(i)
			}
		}
		if e.New {
			in.Opening = readMoney(f, "opening", "Opening balance", false)
		}
		if !f.OK() {
			return "", nil
		}
		id, err := s.svc.SaveCustomer(c.Actor(), id, in)
		return fmt.Sprintf("/customers/%d", id), err
	})
}

func (s *server) customerCreate(c *web.Ctx) error {
	e, err := s.customerEditor("Add customer", "/customers/new", "/customers", true)
	if err != nil {
		return err
	}
	return s.customerSave(c, e, 0)
}

func (s *server) customerOpen(c *web.Ctx) (editor, domain.Customer, error) {
	id, err := c.PathID()
	if err != nil {
		return editor{}, domain.Customer{}, err
	}
	v, err := s.svc.CustomerByID(id)
	if err != nil {
		return editor{}, v.Customer, err
	}
	if v.Erased {
		return editor{}, v.Customer, fault.Invalid("", "The data of this customer was erased.")
	}
	e, err := s.customerEditor("Edit "+v.Code, fmt.Sprintf("/customers/%d/edit", id), fmt.Sprintf("/customers/%d", id), false)
	return e, v.Customer, err
}

func (s *server) customerEdit(c *web.Ctx) error {
	e, x, err := s.customerOpen(c)
	if err != nil {
		return err
	}
	v := map[string]string{"code": x.Code, "name": x.Name, "address": x.Address, "phone": x.Phone, "tax_no": x.TaxNo, "van_id": web.IDString(x.VanID), "position": whole(x.Position),
		"limit": x.Limit.Plain(), "terms": whole(x.Terms), "active": web.Checked(x.Active)}
	for _, d := range x.Days {
		v["day_"+string(d)] = web.Checked(true)
	}
	e.F = web.NewForm(v)
	return c.Render("customer_form", e.Title, e)
}

func (s *server) customerUpdate(c *web.Ctx) error {
	e, x, err := s.customerOpen(c)
	if err != nil {
		return err
	}
	return s.customerSave(c, e, x.ID)
}

func (s *server) customerErase(c *web.Ctx) error {
	return action(c, "/customers/%d", "Personal data erased.", func(_ *web.Form, id int64) error {
		return s.svc.EraseCustomer(c.Actor(), id)
	})
}

func (s *server) settingsForm(c *web.Ctx) error {
	x, err := s.svc.Settings()
	if err != nil {
		return err
	}
	return c.Render("settings", "Settings", editor{Title: "Settings", F: web.NewForm(map[string]string{"company": x.Company, "address": x.Address, "tax_no": x.TaxNo,
		"tax_label": x.TaxLabel, "currency": x.Currency, "footer": x.Footer, "discount": x.MaxDiscount.Plain(), "block": web.Checked(x.BlockOverdue)})})
}

func (s *server) settingsSave(c *web.Ctx) error {
	return saveForm(c, "settings", editor{Title: "Settings"}, "Settings saved.", func(f *web.Form) (string, error) {
		in := domain.Settings{Company: f.Text("company", "Company", 100, true), Address: f.Text("address", "Address", 300, false), TaxNo: f.Text("tax_no", "Tax number", 40, false),
			TaxLabel: f.Text("tax_label", "Name of the tax", 20, true), Currency: f.Text("currency", "Currency", 10, false), Footer: f.Text("footer", "Text below invoices", 500, false),
			MaxDiscount: domain.Rate(domain.MoneyOf(f.Float("discount", "Highest discount", 0, 100, true))), BlockOverdue: f.Bool("block")}
		if !f.OK() {
			return "", nil
		}
		return "/settings", s.svc.SaveSettings(c.Actor(), in)
	})
}

type reportPage struct {
	domain.Report
	F        *web.Form
	From, To domain.Day
	Export   string
}

func (s *server) reportOpen(c *web.Ctx) (reportPage, error) {
	d := reportPage{From: queryDay(c, "from", domain.Today().Add(-29)), To: queryDay(c, "to", domain.Today().Add(7)), Export: exportLink(c, "/reports/export.csv")}
	d.F = web.NewForm(map[string]string{"from": d.From.ISO(), "to": d.To.ISO()})
	var err error
	d.Report, err = s.svc.Report(d.From, d.To)
	return d, err
}

func (s *server) report(c *web.Ctx) error {
	d, err := s.reportOpen(c)
	if err != nil {
		return err
	}
	return c.Render("report", "Report", d)
}

func (s *server) reportExport(c *web.Ctx) error {
	d, err := s.reportOpen(c)
	if err != nil {
		return err
	}
	out := [][]string{}
	for _, r := range d.Vans {
		out = append(out, []string{r.Van.Code, whole(r.Trips), whole(r.Planned), whole(r.Visited), whole(r.Bought), r.Net.Plain(), r.Tax.Plain(), r.Total.Plain(), r.Cash.Plain(), r.Card.Plain(), r.Credit.Plain(),
			r.Collected.Plain(), r.Expenses.Plain(), r.CashDiff.Plain(), r.StockDiff.Plain(), r.Damaged.Plain()})
	}
	return c.CSV("vans.csv", []string{"van", "trips", "planned_stops", "visited", "customers_bought", "net", "tax", "total", "cash", "card", "on_account", "collected", "expenses", "cash_difference", "goods_difference", "damaged"}, out)
}
