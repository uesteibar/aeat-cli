package deadline

import (
	"testing"
	"time"
)

var madrid = mustMadrid()

func mustMadrid() *time.Location {
	l, err := time.LoadLocation("Europe/Madrid")
	if err != nil {
		panic(err)
	}
	return l
}

func at(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

func TestLastDayIsTheTenthCalendarDayAfterTheDayMadeAvailable(t *testing.T) {
	cases := []struct {
		name          string
		madeAvailable string
		want          string
	}{
		{"morning", "2026-11-29T09:00:00+01:00", "2026-12-09"},
		{"late evening in Madrid", "2026-11-29T23:30:00+01:00", "2026-12-09"},
		{"UTC evening is the next day in Madrid", "2026-11-29T23:30:00Z", "2026-12-10"},
		{"across the change to summer time", "2026-03-25T12:00:00+01:00", "2026-04-04"},
		{"across the end of a year", "2026-12-28T10:00:00+01:00", "2027-01-07"},
		{"across February of a leap year", "2028-02-25T10:00:00+01:00", "2028-03-06"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := LastDay(at(c.madeAvailable))
			if got.Format(time.DateOnly) != c.want {
				t.Fatalf("LastDay = %s, want %s", got.Format(time.DateOnly), c.want)
			}
			if got.Location().String() != madrid.String() || got.Hour() != 0 {
				t.Fatalf("LastDay = %s, want midnight in Madrid", got)
			}
		})
	}
}

func TestDaysLeftCountsCalendarDaysInMadrid(t *testing.T) {
	last := LastDay(at("2026-11-29T09:00:00+01:00")) // 2026-12-09
	cases := []struct {
		now  string
		want int
	}{
		{"2026-12-01T10:00:00+01:00", 8},
		{"2026-12-09T00:00:00+01:00", 0},
		{"2026-12-09T23:59:59+01:00", 0},
		{"2026-12-09T23:30:00Z", -1}, // already 10 December in Madrid
		{"2026-12-10T00:00:00+01:00", -1},
		{"2026-12-20T12:00:00+01:00", -11},
	}
	for _, c := range cases {
		if got := DaysLeft(last, at(c.now)); got != c.want {
			t.Errorf("DaysLeft(%s) = %d, want %d", c.now, got, c.want)
		}
	}
}
