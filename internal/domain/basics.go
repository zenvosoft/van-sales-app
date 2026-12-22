package domain

import (
	"math"
	"strconv"
	"strings"
	"time"
)

const dayLayout = "2006-01-02"

// Day is a calendar date without a time zone, kept as YYYY-MM-DD. Days compare
// correctly as text, and "" means that there is no date.
type Day string

// Today is the date on the clock of the server.
func Today() Day { return DayOf(time.Now()) }

// DayOf returns the local date of a moment; the zero time gives "".
func DayOf(t time.Time) Day {
	if t.IsZero() {
		return ""
	}
	return Day(t.Local().Format(dayLayout))
}

// ParseDay reads YYYY-MM-DD in a sensible range of years.
func ParseDay(s string) (Day, bool) {
	t, err := time.Parse(dayLayout, strings.TrimSpace(s))
	if err != nil || t.Year() < 2000 || t.Year() > 2100 {
		return "", false
	}
	return Day(t.Format(dayLayout)), true
}

func (d Day) time() time.Time {
	t, _ := time.Parse(dayLayout, string(d))
	return t
}

// Add moves the date by a number of days.
func (d Day) Add(days int) Day { return Day(d.time().AddDate(0, 0, days).Format(dayLayout)) }

// AddMonths moves the date by months and stays inside the month it lands in:
// 31 January plus one month is the last day of February.
func (d Day) AddMonths(months int) Day {
	t := d.time()
	first := time.Date(t.Year(), t.Month()+time.Month(months), 1, 0, 0, 0, 0, time.UTC)
	last := first.AddDate(0, 1, -1).Day()
	return Day(first.AddDate(0, 0, min(t.Day(), last)-1).Format(dayLayout))
}

// MonthEnd is the last day of the month.
func (d Day) MonthEnd() Day {
	t := d.time()
	return Day(time.Date(t.Year(), t.Month()+1, 0, 0, 0, 0, 0, time.UTC).Format(dayLayout))
}

// Month is the month as YYYY-MM.
func (d Day) Month() string {
	if len(d) < 7 {
		return ""
	}
	return string(d[:7])
}

// ISO returns YYYY-MM-DD for forms, exports and the API.
func (d Day) ISO() string { return string(d) }

// String shows the date to people.
func (d Day) String() string {
	if d == "" {
		return "–"
	}
	return d.time().Format("2 Jan 2006")
}

// DaysUntil counts the days from d to o; it is negative when o is earlier.
func (d Day) DaysUntil(o Day) int { return int(math.Round(o.time().Sub(d.time()).Hours() / 24)) }

// Money is an amount in hundredths of the currency, so that sums are exact.
type Money int64

// MoneyOf rounds an amount to the nearest hundredth.
func MoneyOf(v float64) Money { return Money(math.Round(v * 100)) }

// Plain formats the amount for forms and exports, such as 1234.50.
func (m Money) Plain() string { return strconv.FormatFloat(m.Float(), 'f', 2, 64) }

// Float returns the amount for the JSON API.
func (m Money) Float() float64 { return float64(m) / 100 }

// String shows the amount to people, such as 1,234.50.
func (m Money) String() string {
	s := m.Plain()
	sign := ""
	if m < 0 {
		sign, s = "-", s[1:]
	}
	return sign + thousands(s[:len(s)-3]) + s[len(s)-3:]
}

// thousands puts a comma between groups of three digits.
func thousands(s string) string {
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
