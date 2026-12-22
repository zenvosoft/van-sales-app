package domain

import (
	"strings"
	"testing"

	"zenvosoft.com/van-sales-app/internal/platform/audit"
	"zenvosoft.com/van-sales-app/internal/platform/store"
)

// road prepares a van on the road with 100 pieces for 1.00 and 10% tax.
func road(t *testing.T) (*Service, Who, int64) {
	t.Helper()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	s := New(db, audit.New(db))
	if err := db.Load(); err != nil {
		t.Fatal(err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.SaveProduct("dan", 0, Product{Code: "A", Name: "Apple", Case: 1, Price: 1_00, Tax: 10_00, Active: true}))
	van, err := s.SaveVan("dan", 0, Van{Code: "V1", Driver: "kim", Active: true})
	must(err)
	_, err = s.SaveCustomer("amy", 0, Customer{Code: "C1", Name: "Shop", Limit: 100_00, Terms: 14, Opening: 40_00, Active: true})
	must(err)
	trip, err := s.StartTrip("amy", van, Today(), 0)
	must(err)
	must(s.AddLoad("amy", trip, []Item{{1, 100}}))
	kim := Who{Name: "kim"}
	_, err = s.AcceptLoad(kim, 1)
	must(err)
	return s, kim, trip
}

func TestOverdueStopsCredit(t *testing.T) {
	s, kim, trip := road(t)
	order := SaleInput{CustomerID: 1, Pay: PayCredit, Lines: []SaleLine{{ProductID: 1, Qty: 10}}}
	if _, _, err := s.Sell(kim, trip, order); err != nil {
		t.Fatalf("a debt that is due today is not late: %v", err)
	}
	err := s.db.Update(func(tx *store.Tx) error {
		c, err := s.customers.Get(tx, 1)
		if err != nil {
			return err
		}
		c.OpeningDay = Today().Add(-3)
		return s.customers.Update(tx, &c)
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Sell(kim, trip, order); err == nil || !strings.Contains(err.Error(), "40.00 are overdue") {
		t.Fatalf("got %v", err)
	}
	// The payment covers the oldest debt, so the account is open again.
	if _, err := s.Collect(kim, trip, 1, 40_00, PayCash, "", "k"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Sell(kim, trip, order); err != nil {
		t.Fatal(err)
	}
	r, err := s.CustomerByCode("c1")
	if err != nil || r.Balance != 22_00 || r.Overdue != 0 {
		t.Fatalf("balance %s, overdue %s, %v", r.Balance, r.Overdue, err)
	}
}

func TestSameFormTwice(t *testing.T) {
	s, kim, trip := road(t)
	order := SaleInput{CustomerID: 1, Pay: PayCash, Key: "x", Lines: []SaleLine{{ProductID: 1, Qty: 100}}}
	first, again, err := s.Sell(kim, trip, order)
	if err != nil || again {
		t.Fatal(again, err)
	}
	// All goods are sold now, and the second copy of the form still answers
	// with the first invoice, even after the van is back.
	if err := s.ReturnTrip(kim, trip); err != nil {
		t.Fatal(err)
	}
	second, again, err := s.Sell(kim, trip, order)
	if err != nil || !again || second != first {
		t.Fatal(first, second, again, err)
	}
	if _, _, err := s.Sell(Who{Name: "lee"}, trip, order); err == nil {
		t.Fatal("another driver got the invoice")
	}
}
