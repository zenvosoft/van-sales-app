// Package domain holds the rules of selling from a van: what is on the van,
// what an invoice costs, what a customer owes, and what has to come back.
package domain

import (
	"fmt"
	"strings"

	"zenvosoft.com/van-sales-app/internal/platform/audit"
	"zenvosoft.com/van-sales-app/internal/platform/store"
)

// Settings of the company; there is one record.
type Settings struct {
	store.Meta
	Company, Address, TaxNo string
	TaxLabel, Currency      string
	Footer                  string
	MaxDiscount             Rate // what a driver may give on a line
	BlockOverdue            bool // no sale on credit while an invoice is overdue
}

// Rate is a percentage in hundredths, so 750 is 7.5%.
type Rate int64

// Plain formats the rate for forms and exports.
func (r Rate) Plain() string { return trimNumber(Money(r).Plain()) }

func (r Rate) String() string { return r.Plain() + "%" }

// Float returns the rate for the JSON API.
func (r Rate) Float() float64 { return float64(r) / 100 }

func trimNumber(s string) string {
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	return s
}

// Product is sold by the piece and loaded by case and piece.
type Product struct {
	store.Meta
	Code, Name string
	Unit       string // piece, bottle, kg bag
	Case       int    // pieces in a case, 1 when there are no cases
	Price      Money  // for one piece, without tax
	Tax        Rate
	Active     bool
}

// Label shows code and name.
func (p Product) Label() string { return p.Code + " " + p.Name }

// Cases shows a quantity as cases and pieces.
func (p Product) Cases(n int) string {
	if p.Case <= 1 || n < p.Case && n > -p.Case {
		return fmt.Sprintf("%d", n)
	}
	if n%p.Case == 0 {
		return fmt.Sprintf("%d (cases: %d)", n, n/p.Case)
	}
	return fmt.Sprintf("%d (cases: %d + %d)", n, n/p.Case, n%p.Case)
}

// Van is a moving warehouse with its own numbers for documents.
type Van struct {
	store.Meta
	Code, Name, Plate string
	Driver            string // username
	Active            bool
	Invoices          int // last number used
	Credits           int
	Receipts          int
}

// Label shows code and name.
func (v Van) Label() string { return strings.TrimSpace(v.Code + " " + v.Name) }

// Customer buys from a van.
type Customer struct {
	store.Meta
	Code, Name     string
	Address, Phone string
	TaxNo          string
	VanID          int64  // 0: every van may sell to this customer
	Days           string // planned weekdays, 0 is Sunday
	Position       int    // order of the stops
	Limit          Money  // 0: only cash
	Terms          int    // days until an invoice is due
	Opening        Money  // owed when the customer was entered
	OpeningDay     Day
	Active, Erased bool
}

// Label shows code and name.
func (c Customer) Label() string { return c.Code + " " + c.Name }

// Planned tells if the van stops here on a date.
func (c Customer) Planned(d Day) bool {
	return strings.Contains(c.Days, fmt.Sprintf("%d", int(d.time().Weekday())))
}

// DaysText names the planned weekdays.
func (c Customer) DaysText() string {
	var out []string
	for i := 1; i <= 7; i++ {
		if strings.Contains(c.Days, fmt.Sprintf("%d", i%7)) {
			out = append(out, WeekdayNames[i%7][:3])
		}
	}
	return strings.Join(out, ", ")
}

// WeekdayNames starts with Sunday, like time.Weekday.
var WeekdayNames = []string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"}

// Steps of a trip.
const (
	TripLoading  = "loading"
	TripOpen     = "open"
	TripReturned = "returned"
	TripSettled  = "settled"
)

// Trip is one round of a van: from loading to the settlement.
type Trip struct {
	store.Meta
	VanID     int64
	Driver    string
	Date      Day
	Status    string
	Float     Money // change the driver got
	Counts    []Count
	Counted   bool
	CountedBy string
	Cash      Money // counted
	CashDue   Money // expected at the time of the count
	SettledBy string
	SettledOn Day
	Kept      bool // the goods stayed on the van
	Note      string
}

// Count is what was found of a product at the end of a trip.
type Count struct {
	ProductID       int64
	Good, Bad       int
	DueGood, DueBad int
	Price           Money // for the value of a difference
}

// Diff is negative when goods are missing.
func (c Count) Diff() int { return c.Good + c.Bad - c.DueGood - c.DueBad }

// Value is the difference at the price of the product, without tax.
func (c Count) Value() Money { return Money(c.Diff()) * c.Price }

// CashDiff is negative when money is missing.
func (t Trip) CashDiff() Money { return t.Cash - t.CashDue }

// StockDiff is the value of all differences in goods.
func (t Trip) StockDiff() Money {
	var sum Money
	for _, c := range t.Counts {
		sum += c.Value()
	}
	return sum
}

// Differs tells if the count does not match, also when goods are only in
// another condition or one product was taken for another.
func (t Trip) Differs() bool {
	for _, c := range t.Counts {
		if c.Good != c.DueGood || c.Bad != c.DueBad {
			return true
		}
	}
	return t.CashDiff() != 0
}

// StatusText names the step for people.
func (t Trip) StatusText() string {
	switch {
	case t.Status == TripLoading:
		return "Loading"
	case t.Status == TripOpen:
		return "On the road"
	case t.Status == TripReturned && t.Counted:
		return "To settle"
	case t.Status == TripReturned:
		return "To count"
	}
	return "Settled"
}

// StatusKind is the color of the badge.
func (t Trip) StatusKind() string {
	switch t.Status {
	case TripLoading:
		return "muted"
	case TripOpen:
		return "info"
	case TripReturned:
		return "warn"
	}
	return "good"
}

// Load is a list of goods for the van. They count from the moment the driver
// accepts them.
type Load struct {
	store.Meta
	TripID     int64
	By         string
	AcceptedBy string
	Lines      []Item
}

// Item is a quantity of a product.
type Item struct {
	ProductID int64
	Qty       int
}

// Move changes the stock of a van. The sum of all moves is what is on it.
type Move struct {
	store.Meta
	VanID, TripID, ProductID int64
	Qty                      int
	Bad                      bool // damaged goods that came back
	Kind                     string
	Doc                      string
}

// Ways to pay.
const (
	PayCash   = "cash"
	PayCard   = "card"
	PayCheque = "cheque"
	PayCredit = "credit" // later, on account
)

// PayText names a way to pay.
func PayText(p string) string {
	switch p {
	case PayCash:
		return "Cash"
	case PayCard:
		return "Card or transfer"
	case PayCheque:
		return "Cheque"
	}
	return "On account"
}

// Line of an invoice or a credit note. Names and prices are kept as they were.
type Line struct {
	ProductID        int64
	Code, Name, Unit string
	Qty              int
	Price            Money
	Discount, Rate   Rate
	Net, Tax         Money
	Bad              int // pieces of a return that are damaged
}

// Total is the amount with tax.
func (l Line) Total() Money { return l.Net + l.Tax }

// Buyer is the customer as printed on a document.
type Buyer struct{ Name, Address, TaxNo string }

// Sale is an invoice. It is never changed; a return makes a credit note.
type Sale struct {
	store.Meta
	Number                    string
	Key                       string // recognizes a form that was sent twice
	TripID, VanID, CustomerID int64
	Date, Due                 Day
	Pay                       string
	Lines                     []Line
	Net, Tax, Total           Money
	By                        string
	Buyer                     Buyer
}

// PayText names how the invoice is paid.
func (s Sale) PayText() string { return PayText(s.Pay) }

// Credit is a credit note for goods that came back.
type Credit struct {
	store.Meta
	Number                    string
	Key                       string
	SaleID                    int64
	SaleNumber                string
	TripID, VanID, CustomerID int64
	Date                      Day
	Pay                       string // cash back, or credit for the account
	Lines                     []Line
	Net, Tax, Total           Money
	By                        string
	Buyer                     Buyer
}

// PayText names how the customer got the money.
func (c Credit) PayText() string {
	if c.Pay == PayCash {
		return "Paid back in cash"
	}
	return "Credited to the account"
}

// Receipt is money that a customer paid for the account.
type Receipt struct {
	store.Meta
	Number                    string
	Key                       string
	TripID, VanID, CustomerID int64
	Date                      Day
	Amount                    Money
	Pay                       string
	Ref                       string
	By                        string
	Buyer                     Buyer
}

// PayText names how the customer paid.
func (r Receipt) PayText() string { return PayText(r.Pay) }

// Expense was paid from the cash of the van.
type Expense struct {
	store.Meta
	Key    string
	TripID int64
	Kind   string
	Amount Money
	Note   string
	By     string
}

// Skip is a stop without a sale.
type Skip struct {
	store.Meta
	TripID, CustomerID int64
	Reason             string
	By                 string
}

// SkipReasons are the choices for a stop without a sale.
var SkipReasons = []string{"Closed", "Nobody could decide", "Has enough stock", "No money", "Bought elsewhere", "Not reached"}

// ExpenseKinds are the choices for money spent on the road.
var ExpenseKinds = []string{"Fuel", "Parking", "Toll", "Repair", "Other"}

// Service is the only way to the records.
type Service struct {
	db        *store.DB
	audit     *audit.Log
	settings  *store.Table[Settings, *Settings]
	products  *store.Table[Product, *Product]
	vans      *store.Table[Van, *Van]
	customers *store.Table[Customer, *Customer]
	trips     *store.Table[Trip, *Trip]
	loads     *store.Table[Load, *Load]
	moves     *store.Table[Move, *Move]
	sales     *store.Table[Sale, *Sale]
	credits   *store.Table[Credit, *Credit]
	receipts  *store.Table[Receipt, *Receipt]
	expenses  *store.Table[Expense, *Expense]
	skips     *store.Table[Skip, *Skip]
}

// New connects the service to the database.
func New(db *store.DB, log *audit.Log) *Service {
	return &Service{db: db, audit: log,
		settings:  store.NewTable[Settings](db, "settings"),
		products:  store.NewTable[Product](db, "products"),
		vans:      store.NewTable[Van](db, "vans"),
		customers: store.NewTable[Customer](db, "customers"),
		trips:     store.NewTable[Trip](db, "trips"),
		loads:     store.NewTable[Load](db, "loads"),
		moves:     store.NewTable[Move](db, "moves"),
		sales:     store.NewTable[Sale](db, "sales"),
		credits:   store.NewTable[Credit](db, "credits"),
		receipts:  store.NewTable[Receipt](db, "receipts"),
		expenses:  store.NewTable[Expense](db, "expenses"),
		skips:     store.NewTable[Skip](db, "skips"),
	}
}

// Who asks. A driver only reaches the own trips.
type Who struct {
	Name   string
	Office bool
}
