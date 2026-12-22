package handlers

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"zenvosoft.com/van-sales-app/internal/domain"
	"zenvosoft.com/van-sales-app/internal/platform/fault"
	"zenvosoft.com/van-sales-app/internal/platform/web"
)

const maxAmount = 1_000_000_000

// action runs a small form on the page of a record: do reads the form and does
// the work. Errors become a message on the page the form came from. back holds
// %d for the ID of the record.
func action(c *web.Ctx, back, done string, do func(f *web.Form, id int64) error) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	if err := do(c.Form(), id); err != nil {
		return err
	}
	if strings.Contains(back, "%d") {
		back = fmt.Sprintf(back, id)
	}
	return c.Redirect(back, "ok", done)
}

// bad turns the errors of a form into one message.
func bad(f *web.Form) error {
	if f.OK() {
		return nil
	}
	messages := make([]string, 0, len(f.Errors))
	for _, m := range f.Errors {
		messages = append(messages, m)
	}
	sort.Strings(messages)
	return fault.Invalid("", "%s", strings.Join(messages, " "))
}

// editor is a page with one form that adds or changes a record.
type editor struct {
	F      *web.Form
	Title  string
	Action string
	Back   string
	New    bool
	X      any // choices and other things the page needs
}

// saveForm handles a submitted editor: save reads the form, checks it with
// f.OK and stores the record. It returns the page to open next.
func saveForm(c *web.Ctx, page string, e editor, done string, save func(f *web.Form) (string, error)) error {
	e.F = c.Form()
	next, err := save(e.F)
	if err != nil && !e.F.Absorb(err) {
		return err
	}
	if e.F.OK() {
		return c.Redirect(next, "ok", done)
	}
	return c.RenderInvalid(page, e.Title, e)
}

func readDay(f *web.Form, name, label string, required bool) domain.Day {
	d := domain.DayOf(f.Date(name, label, required))
	if d == "" {
		return ""
	}
	if _, ok := domain.ParseDay(d.ISO()); !ok {
		f.Fail(name, label+" must be between 2000 and 2100.")
	}
	return d
}

func readMoney(f *web.Form, name, label string, required bool) domain.Money {
	v := f.Float(name, label, 0, maxAmount, required)
	if math.Abs(v*100-math.Round(v*100)) > 1e-4 {
		f.Fail(name, label+" has more than two decimals.")
	}
	return domain.MoneyOf(v)
}

func queryID(c *web.Ctx, name string) int64 {
	id, err := strconv.ParseInt(c.Query(name), 10, 64)
	if err != nil || id < 1 {
		return 0
	}
	return id
}

func queryDay(c *web.Ctx, name string, otherwise domain.Day) domain.Day {
	if d, ok := domain.ParseDay(c.Query(name)); ok {
		return d
	}
	return otherwise
}

// filters returns the form of a list filter, filled from the address.
func filters(c *web.Ctx, names ...string) *web.Form {
	v := map[string]string{}
	for _, n := range names {
		v[n] = c.Query(n)
	}
	return web.NewForm(v)
}

// exportLink keeps the filters of a list for its CSV file.
func exportLink(c *web.Ctx, path string) string {
	if c.R.URL.RawQuery == "" {
		return path
	}
	return path + "?" + c.R.URL.RawQuery
}

// named makes options whose value is also the text.
func named(list []string) []web.Option {
	out := make([]web.Option, 0, len(list))
	for _, x := range list {
		out = append(out, web.Option{Value: x, Label: x})
	}
	return out
}

func whole[T ~int | ~int64](n T) string { return strconv.FormatInt(int64(n), 10) }
