package domain

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"

	"zenvosoft.com/van-sales-app/internal/platform/audit"
	"zenvosoft.com/van-sales-app/internal/platform/fault"
	"zenvosoft.com/van-sales-app/internal/platform/store"
)

// Limits for values that people enter.
const (
	MaxPrice = Money(1_000_000_00)
	MaxQty   = 100_000
)

func code(s string) string { return strings.ToUpper(strings.TrimSpace(s)) }

func (s *Service) config(tx *store.Tx) Settings {
	x, ok := s.settings.First(tx, nil)
	if !ok {
		x = Settings{TaxLabel: "Tax", BlockOverdue: true}
	}
	return x
}

// Settings returns the settings of the company.
func (s *Service) Settings() (Settings, error) {
	var x Settings
	err := s.db.View(func(tx *store.Tx) error { x = s.config(tx); return nil })
	return x, err
}

// SaveSettings changes the settings.
func (s *Service) SaveSettings(actor string, in Settings) error {
	return s.db.Update(func(tx *store.Tx) error {
		in.Meta = s.config(tx).Meta
		var err error
		if in.ID == 0 {
			err = s.settings.Insert(tx, &in)
		} else {
			err = s.settings.Update(tx, &in)
		}
		if err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "changed", "settings", in.ID, fmt.Sprintf("discount up to %s, stop at overdue invoices %t", in.MaxDiscount, in.BlockOverdue))
	})
}

// Products lists products by code.
func (s *Service) Products(q string, activeOnly bool) ([]Product, error) {
	var out []Product
	err := s.db.View(func(tx *store.Tx) error { out = s.productList(tx, q, activeOnly); return nil })
	return out, err
}

func (s *Service) productList(tx *store.Tx, q string, activeOnly bool) []Product {
	q = strings.ToLower(q)
	out := s.products.List(tx, func(p Product) bool {
		return (p.Active || !activeOnly) && strings.Contains(strings.ToLower(p.Label()), q)
	})
	sort.Slice(out, func(a, b int) bool { return out[a].Code < out[b].Code })
	return out
}

// ProductByID returns a product.
func (s *Service) ProductByID(id int64) (Product, error) {
	var p Product
	err := s.db.View(func(tx *store.Tx) (err error) {
		p, err = s.products.Get(tx, id)
		return err
	})
	return p, err
}

// SaveProduct adds (id 0) or changes a product.
func (s *Service) SaveProduct(actor string, id int64, in Product) error {
	return s.db.Update(func(tx *store.Tx) error { return s.saveProduct(tx, actor, id, in) })
}

func (s *Service) saveProduct(tx *store.Tx, actor string, id int64, in Product) error {
	in.Code = code(in.Code)
	if _, dup := s.products.First(tx, func(x Product) bool { return x.Code == in.Code && x.ID != id }); dup {
		return fault.Invalid("code", "There is already a product with the code %s.", in.Code)
	}
	detail := fmt.Sprintf("%s, price %s, tax %s, active %t", in.Code, in.Price, in.Tax, in.Active)
	if id == 0 {
		if err := s.products.Insert(tx, &in); err != nil {
			return err
		}
	} else {
		x, err := s.products.Get(tx, id)
		if err != nil {
			return err
		}
		if x.Price != in.Price {
			detail += fmt.Sprintf(", price before %s", x.Price)
		}
		in.Meta = x.Meta
		if err := s.products.Update(tx, &in); err != nil {
			return err
		}
	}
	return s.audit.Add(tx, actor, "saved", "product", in.ID, detail)
}

// Vans lists vans by code.
func (s *Service) Vans(activeOnly bool) ([]Van, error) {
	var out []Van
	err := s.db.View(func(tx *store.Tx) error {
		out = s.vans.List(tx, func(v Van) bool { return v.Active || !activeOnly })
		return nil
	})
	sort.Slice(out, func(a, b int) bool { return out[a].Code < out[b].Code })
	return out, err
}

// SaveVan adds (id 0) or changes a van.
func (s *Service) SaveVan(actor string, id int64, in Van) (int64, error) {
	err := s.db.Update(func(tx *store.Tx) error {
		in.Code, in.Driver = code(in.Code), strings.ToLower(in.Driver)
		if _, dup := s.vans.First(tx, func(x Van) bool { return x.Code == in.Code && x.ID != id }); dup {
			return fault.Invalid("code", "There is already a van with this code.")
		}
		if x, dup := s.vans.First(tx, func(x Van) bool { return x.Driver == in.Driver && x.ID != id && x.Active && in.Active }); dup {
			return fault.Invalid("driver", "This driver has the van %s.", x.Label())
		}
		if id == 0 {
			if err := s.vans.Insert(tx, &in); err != nil {
				return err
			}
			id = in.ID
		} else {
			x, err := s.vans.Get(tx, id)
			if err != nil {
				return err
			}
			if x.Code != in.Code && x.Invoices+x.Credits+x.Receipts > 0 {
				return fault.Invalid("code", "Documents were written with this code. It cannot change.")
			}
			if _, busy := s.trips.First(tx, func(t Trip) bool { return t.VanID == id && t.Status != TripSettled }); busy && !in.Active {
				return fault.Invalid("active", "The trip of this van is not settled yet.")
			}
			in.Meta, in.Invoices, in.Credits, in.Receipts = x.Meta, x.Invoices, x.Credits, x.Receipts
			if err := s.vans.Update(tx, &in); err != nil {
				return err
			}
		}
		return s.audit.Add(tx, actor, "saved", "van", id, fmt.Sprintf("%s, driver %s, active %t", in.Code, in.Driver, in.Active))
	})
	return id, err
}

// StockRow is the stock of a product on a van.
type StockRow struct {
	Product
	Good, Bad int
}

// Value of the good stock at the price without tax.
func (r StockRow) Value() Money { return Money(r.Good) * r.Price }

// onVan returns what is on a van, by product.
func (s *Service) onVan(tx *store.Tx, vanID int64) (good, bad map[int64]int) {
	good, bad = map[int64]int{}, map[int64]int{}
	for _, m := range s.moves.List(tx, func(m Move) bool { return m.VanID == vanID }) {
		if m.Bad {
			bad[m.ProductID] += m.Qty
		} else {
			good[m.ProductID] += m.Qty
		}
	}
	return good, bad
}

func (s *Service) stock(tx *store.Tx, vanID int64) []StockRow {
	good, bad := s.onVan(tx, vanID)
	var out []StockRow
	for _, p := range s.productList(tx, "", false) {
		if good[p.ID] != 0 || bad[p.ID] != 0 {
			out = append(out, StockRow{p, good[p.ID], bad[p.ID]})
		}
	}
	return out
}

// VanView is a van with its stock and latest trips.
type VanView struct {
	Van
	Stock   []StockRow
	Trips   []Trip
	Value   Money
	History []audit.Entry
}

// VanByID returns a van and what is on it.
func (s *Service) VanByID(id int64) (VanView, error) {
	var v VanView
	err := s.db.View(func(tx *store.Tx) (err error) {
		if v.Van, err = s.vans.Get(tx, id); err != nil {
			return err
		}
		v.Stock = s.stock(tx, id)
		for _, r := range v.Stock {
			v.Value += r.Value()
		}
		v.Trips = s.trips.List(tx, func(t Trip) bool { return t.VanID == id })
		sort.Slice(v.Trips, func(a, b int) bool { return v.Trips[a].ID > v.Trips[b].ID })
		v.Trips = v.Trips[:min(10, len(v.Trips))]
		v.History = s.audit.For(tx, "van", id)
		return nil
	})
	return v, err
}

// CustomerRow is a customer with the account.
type CustomerRow struct {
	Customer
	Van Van
	Account
}

// account adds up what a customer owes. A return on account lowers its own
// invoice first; everything else pays the invoices that are due first.
func (s *Service) account(tx *store.Tx, c Customer) Account {
	back := map[int64]Money{}
	var paid Money
	for _, x := range s.credits.List(tx, func(x Credit) bool { return x.CustomerID == c.ID && x.Pay == PayCredit }) {
		back[x.SaleID] += x.Total
	}
	var list []Due
	if c.Opening > 0 {
		list = append(list, Due{Number: "Opening balance", Date: c.OpeningDay, Due: c.OpeningDay, Amount: c.Opening})
	}
	for _, x := range s.sales.List(tx, func(x Sale) bool { return x.CustomerID == c.ID }) {
		if x.Pay == PayCredit {
			list = append(list, Due{SaleID: x.ID, Number: x.Number, Date: x.Date, Due: x.Due, Amount: x.Total - back[x.ID]})
		} else {
			paid += back[x.ID]
		}
	}
	for _, x := range s.receipts.List(tx, func(x Receipt) bool { return x.CustomerID == c.ID }) {
		paid += x.Amount
	}
	return settle(list, paid, Today())
}

// Customers lists customers by code.
func (s *Service) Customers(q string, vanID int64, owing bool) ([]CustomerRow, error) {
	var out []CustomerRow
	q = strings.ToLower(q)
	err := s.db.View(func(tx *store.Tx) error {
		for _, c := range s.customers.List(tx, func(c Customer) bool {
			return (vanID == 0 || c.VanID == vanID) && strings.Contains(strings.ToLower(c.Label()+" "+c.Address), q)
		}) {
			r := CustomerRow{Customer: c, Account: s.account(tx, c)}
			if owing && r.Balance <= 0 {
				continue
			}
			r.Van, _ = s.vans.Get(tx, c.VanID)
			out = append(out, r)
		}
		return nil
	})
	sort.Slice(out, func(a, b int) bool { return out[a].Code < out[b].Code })
	return out, err
}

// CustomerView is a customer with the latest documents.
type CustomerView struct {
	CustomerRow
	Sales    []Sale
	Credits  []Credit
	Receipts []Receipt
	History  []audit.Entry
}

func (s *Service) customerView(tx *store.Tx, id int64, limit int) (CustomerView, error) {
	var v CustomerView
	c, err := s.customers.Get(tx, id)
	if err != nil {
		return v, err
	}
	v.Customer, v.Account = c, s.account(tx, c)
	v.Van, _ = s.vans.Get(tx, c.VanID)
	v.Sales = latest(s.sales.List(tx, func(x Sale) bool { return x.CustomerID == id }), limit)
	v.Credits = latest(s.credits.List(tx, func(x Credit) bool { return x.CustomerID == id }), limit)
	v.Receipts = latest(s.receipts.List(tx, func(x Receipt) bool { return x.CustomerID == id }), limit)
	v.History = s.audit.For(tx, "customer", id)
	return v, nil
}

// latest turns a list around and cuts it. Records come in the order of entry.
func latest[T any](list []T, limit int) []T {
	out := make([]T, 0, min(limit, len(list)))
	for i := len(list) - 1; i >= 0 && len(out) < limit; i-- {
		out = append(out, list[i])
	}
	return out
}

// CustomerByID returns a customer with the account.
func (s *Service) CustomerByID(id int64) (CustomerView, error) {
	var v CustomerView
	err := s.db.View(func(tx *store.Tx) (err error) {
		v, err = s.customerView(tx, id, 25)
		return err
	})
	return v, err
}

// CustomerByCode finds a customer for the API.
func (s *Service) CustomerByCode(c string) (CustomerRow, error) {
	var r CustomerRow
	err := s.db.View(func(tx *store.Tx) error {
		x, ok := s.customers.First(tx, func(x Customer) bool { return x.Code == code(c) })
		if !ok {
			return store.ErrNotFound
		}
		r.Customer, r.Account = x, s.account(tx, x)
		return nil
	})
	return r, err
}

// SaveCustomer adds (id 0) or changes a customer. The opening balance is only
// read for a new one.
func (s *Service) SaveCustomer(actor string, id int64, in Customer) (int64, error) {
	err := s.db.Update(func(tx *store.Tx) (err error) {
		id, err = s.saveCustomer(tx, actor, id, in)
		return err
	})
	return id, err
}

func (s *Service) saveCustomer(tx *store.Tx, actor string, id int64, in Customer) (int64, error) {
	in.Code = code(in.Code)
	if _, dup := s.customers.First(tx, func(x Customer) bool { return x.Code == in.Code && x.ID != id }); dup {
		return id, fault.Invalid("code", "There is already a customer with the code %s.", in.Code)
	}
	if in.VanID != 0 {
		if _, err := s.vans.Get(tx, in.VanID); err != nil {
			return id, err
		}
	}
	detail := fmt.Sprintf("%s, credit limit %s, terms %d days, active %t", in.Code, in.Limit, in.Terms, in.Active)
	if id == 0 {
		in.OpeningDay = Today()
		if err := s.customers.Insert(tx, &in); err != nil {
			return id, err
		}
		if in.Opening > 0 {
			detail += ", opening balance " + in.Opening.String()
		}
	} else {
		x, err := s.customers.Get(tx, id)
		if err != nil {
			return id, err
		}
		if x.Erased {
			return id, fault.Invalid("", "The data of this customer was erased.")
		}
		if x.Limit != in.Limit {
			detail += ", limit before " + x.Limit.String()
		}
		in.Meta, in.Opening, in.OpeningDay = x.Meta, x.Opening, x.OpeningDay
		if err := s.customers.Update(tx, &in); err != nil {
			return id, err
		}
	}
	return in.ID, s.audit.Add(tx, actor, "saved", "customer", in.ID, detail)
}

// EraseCustomer removes the personal data of a customer, also from the
// documents. Amounts stay.
func (s *Service) EraseCustomer(actor string, id int64) error {
	err := s.db.Update(func(tx *store.Tx) error {
		c, err := s.customers.Get(tx, id)
		if err != nil {
			return err
		}
		if c.Active || c.Erased {
			return fault.Invalid("", "Only the data of a customer that is not active can be erased, and only once.")
		}
		if a := s.account(tx, c); a.Balance != 0 {
			return fault.Invalid("", "The account is not balanced. It shows %s.", a.Balance)
		}
		gone := Buyer{Name: "Erased"}
		for _, x := range s.sales.List(tx, func(x Sale) bool { return x.CustomerID == id }) {
			x.Buyer = gone
			if err := s.sales.Update(tx, &x); err != nil {
				return err
			}
		}
		for _, x := range s.credits.List(tx, func(x Credit) bool { return x.CustomerID == id }) {
			x.Buyer = gone
			if err := s.credits.Update(tx, &x); err != nil {
				return err
			}
		}
		for _, x := range s.receipts.List(tx, func(x Receipt) bool { return x.CustomerID == id }) {
			x.Buyer, x.Ref = gone, ""
			if err := s.receipts.Update(tx, &x); err != nil {
				return err
			}
		}
		c.Name, c.Address, c.Phone, c.TaxNo, c.Days, c.Erased = "Erased", "", "", "", "", true
		if err := s.customers.Update(tx, &c); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "erased personal data", "customer", id, c.Code)
	})
	if err != nil {
		return err
	}
	return s.db.Purge()
}

// Columns of the import files.
const (
	ProductColumns  = "code,name,unit,case,price,tax"
	CustomerColumns = "code,name,address,phone,tax_no,van,days,position,limit,terms,opening"
)

// ImportProducts adds products and changes those with a known code.
func (s *Service) ImportProducts(actor string, raw []byte) (added, changed int, err error) {
	rows, err := readCSV(raw, ProductColumns)
	if err != nil {
		return 0, 0, err
	}
	err = s.db.Update(func(tx *store.Tx) error {
		for i, r := range rows {
			l := reader{row: r, at: i + 1}
			p := Product{Code: l.text(0, 20, true), Name: l.text(1, 100, true), Unit: l.text(2, 20, false), Case: l.whole(3, 1, 10_000, 1),
				Price: l.money(4, MaxPrice), Tax: Rate(l.money(5, 100_00)), Active: true}
			if l.err != nil {
				return l.err
			}
			if p.Unit == "" {
				p.Unit = "piece"
			}
			old, ok := s.products.First(tx, func(x Product) bool { return x.Code == code(p.Code) })
			if ok {
				p.Active = old.Active
				changed++
			} else {
				added++
			}
			if err := s.saveProduct(tx, actor, old.ID, p); err != nil {
				return err
			}
		}
		return nil
	})
	return added, changed, err
}

// ImportCustomers adds customers and changes those with a known code.
func (s *Service) ImportCustomers(actor string, raw []byte) (added, changed int, err error) {
	rows, err := readCSV(raw, CustomerColumns)
	if err != nil {
		return 0, 0, err
	}
	err = s.db.Update(func(tx *store.Tx) error {
		for i, r := range rows {
			l := reader{row: r, at: i + 1}
			c := Customer{Code: l.text(0, 20, true), Name: l.text(1, 100, true), Address: l.text(2, 200, false), Phone: l.text(3, 40, false), TaxNo: l.text(4, 40, false),
				Position: l.whole(7, 0, 9999, 0), Limit: l.money(8, MaxPrice), Terms: l.whole(9, 0, 365, 0), Opening: l.money(10, MaxPrice), Active: true}
			for _, d := range l.text(6, 7, false) {
				if d < '1' || d > '7' {
					l.fail("write days as numbers, 1 for Monday to 7 for Sunday, such as 135")
					break
				}
				if k := strconv.Itoa(int(d-'0') % 7); !strings.Contains(c.Days, k) {
					c.Days += k
				}
			}
			if v := code(l.text(5, 20, false)); v != "" {
				van, ok := s.vans.First(tx, func(x Van) bool { return x.Code == v })
				if !ok {
					l.fail(fmt.Sprintf("there is no van %s", v))
				}
				c.VanID = van.ID
			}
			if l.err != nil {
				return l.err
			}
			old, ok := s.customers.First(tx, func(x Customer) bool { return x.Code == code(c.Code) })
			if ok {
				c.Active = old.Active
				changed++
			} else {
				added++
			}
			if _, err := s.saveCustomer(tx, actor, old.ID, c); err != nil {
				return err
			}
		}
		return nil
	})
	return added, changed, err
}

// reader takes the fields of one line and keeps the first error.
type reader struct {
	row []string
	at  int
	err error
}

func (l *reader) fail(m string) {
	if l.err == nil {
		l.err = fault.Invalid("text", "Line %d: %s.", l.at, m)
	}
}

func (l *reader) text(i, limit int, required bool) string {
	v := l.row[i]
	if required && v == "" {
		l.fail("code and name are needed")
	}
	if len([]rune(v)) > limit {
		l.fail(fmt.Sprintf("%.20s… is longer than %d characters", v, limit))
	}
	return v
}

func (l *reader) whole(i, low, high, otherwise int) int {
	if l.row[i] == "" {
		return otherwise
	}
	n, err := strconv.Atoi(l.row[i])
	if err != nil || n < low || n > high {
		l.fail(fmt.Sprintf("%q must be a whole number from %d to %d", l.row[i], low, high))
	}
	return n
}

func (l *reader) money(i int, limit Money) Money {
	if l.row[i] == "" {
		return 0
	}
	v, err := strconv.ParseFloat(l.row[i], 64)
	if err != nil || !(v >= 0 && v <= limit.Float()) || math.Abs(v*100-math.Round(v*100)) > 1e-4 {
		l.fail(fmt.Sprintf("%q must be a number from 0 to %s with at most two decimals, such as 12.50", l.row[i], limit))
		return 0
	}
	return MoneyOf(v)
}

// readCSV returns the lines below the names of the columns, which must be the
// ones given. Comma or semicolon separates the columns.
func readCSV(raw []byte, columns string) ([][]string, error) {
	text := strings.ReplaceAll(strings.ReplaceAll(strings.TrimPrefix(string(raw), "\ufeff"), "\r\n", "\n"), "\r", "\n")
	r := csv.NewReader(strings.NewReader(text))
	r.TrimLeadingSpace = true
	if head, _, _ := strings.Cut(text, "\n"); strings.Count(head, ";") > strings.Count(head, ",") {
		r.Comma = ';'
	}
	var rows [][]string
	for {
		row, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fault.Invalid("text", "The file cannot be read: %v.", err)
		}
		for i := range row {
			row[i] = strings.TrimSpace(row[i])
		}
		if rows = append(rows, row); len(rows) > 20_001 {
			return nil, fault.Invalid("text", "Send at most 20000 lines in one file.")
		}
	}
	if len(rows) < 2 || strings.ToLower(strings.Join(rows[0], ",")) != columns {
		return nil, fault.Invalid("text", "The first line must be: %s. At least one line must follow.", columns)
	}
	return rows[1:], nil
}
