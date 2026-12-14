package soap

import (
	"fmt"
	"time"
)

// Date is a calendar date, as Consulta takes it: "dd-mm-aaaa".
type Date struct {
	Year  int
	Month time.Month
	Day   int
}

const dateLayout = "02-01-2006"

// ParseDate parses "dd-mm-aaaa".
func ParseDate(s string) (Date, error) {
	t, err := time.Parse(dateLayout, s)
	if err != nil {
		return Date{}, fmt.Errorf("date %q: want dd-mm-aaaa", s)
	}
	return DateOf(t), nil
}

// DateOf returns the calendar date of t in its own location.
func DateOf(t time.Time) Date {
	y, m, d := t.Date()
	return Date{y, m, d}
}

func (d Date) String() string { return d.time().Format(dateLayout) }

// Valid reports whether d is a real calendar date.
func (d Date) Valid() bool {
	return d.Year >= 1 && d.Year <= 9999 && DateOf(d.time()) == d
}

func (d Date) time() time.Time { return time.Date(d.Year, d.Month, d.Day, 0, 0, 0, 0, time.UTC) }

// Before reports whether d is before o.
func (d Date) Before(o Date) bool { return d.time().Before(o.time()) }

// AddDays adds n days.
func (d Date) AddDays(n int) Date { return DateOf(d.time().AddDate(0, 0, n)) }

// MaxRangeDays is the most days between FechaInicio and FechaFin that the
// AEAT accepts; one more gets code 07. It is a day count, not three
// calendar months (docs/aeat-contract.md).
const MaxRangeDays = 90

// DaysBetween counts the days from from to to: 90 from 12 September to
// 11 December.
func DaysBetween(from, to Date) int {
	return int(to.time().Sub(from.time()).Hours() / 24)
}

// RangeTooLong reports whether more than MaxRangeDays lie between from and to.
func RangeTooLong(from, to Date) bool {
	return DaysBetween(from, to) > MaxRangeDays
}
