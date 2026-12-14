package i18n

import (
	"reflect"
	"testing"
	"time"
)

func TestResolveOrder(t *testing.T) {
	cases := []struct {
		name             string
		flag, env, saved string
		want             Lang
		source           Source
		wantErr          bool
	}{
		{name: "Spanish by default", want: ES, source: SourceDefault},
		{name: "the saved choice", saved: "en", want: EN, source: SourceSaved},
		{name: "AEAT_LANG over the saved choice", env: "es", saved: "en", want: ES, source: SourceEnv},
		{name: "the flag over everything", flag: "en", env: "es", saved: "es", want: EN, source: SourceFlag},
		{name: "case and spaces do not matter", flag: " EN ", want: EN, source: SourceFlag},
		{name: "an unknown flag is an error", flag: "fr", wantErr: true},
		{name: "an unknown AEAT_LANG is an error", env: "fr", wantErr: true},
		{name: "an unknown saved value falls back to Spanish", saved: "fr", want: ES, source: SourceDefault},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, source, err := Resolve(tc.flag, tc.env, tc.saved)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("want an error, got %s", got)
				}
				return
			}
			if err != nil || got != tc.want || source != tc.source {
				t.Fatalf("got %s from %s (%v), want %s from %s", got, source, err, tc.want, tc.source)
			}
		})
	}
}

func TestDates(t *testing.T) {
	d := time.Date(2026, time.December, 7, 23, 30, 0, 0, time.UTC)
	cases := []struct {
		lang Lang
		date string
		days map[int]string
	}{
		{ES, "7 dic 2026", map[int]string{1: "1 día", 21: "21 días", 0: "0 días"}},
		{EN, "7 Dec 2026", map[int]string{1: "1 day", 21: "21 days", 0: "0 days"}},
	}
	for _, tc := range cases {
		if got := tc.lang.Date(d); got != tc.date {
			t.Errorf("%s: date %q, want %q", tc.lang, got, tc.date)
		}
		for n, want := range tc.days {
			if got := tc.lang.Days(n); got != want {
				t.Errorf("%s: %d days gave %q, want %q", tc.lang, n, got, want)
			}
		}
	}
	months := map[time.Month]string{time.January: "ene", time.May: "may", time.August: "ago", time.September: "sep"}
	for m, want := range months {
		if got := ES.Date(time.Date(2027, m, 1, 0, 0, 0, 0, time.UTC)); got != "1 "+want+" 2027" {
			t.Errorf("month %s: %q", m, got)
		}
	}
}

func TestFilingsCount(t *testing.T) {
	for _, tc := range []struct {
		lang Lang
		n    int
		want string
	}{{ES, 1, "1 declaración"}, {ES, 3, "3 declaraciones"}, {EN, 1, "1 filing"}, {EN, 3, "3 filings"}} {
		if got := tc.lang.Filings(tc.n); got != tc.want {
			t.Errorf("%s %d: %q", tc.lang, tc.n, got)
		}
	}
}

// Every text of the catalog exists in both languages: a text left empty
// would print a blank line instead of a message.
func TestEveryTextHasBothLanguages(t *testing.T) {
	for _, l := range []Lang{ES, EN} {
		for _, v := range []reflect.Value{reflect.ValueOf(*l.T()), reflect.ValueOf(*l.S()), reflect.ValueOf(*l.Sec())} {
			for i := 0; i < v.NumField(); i++ {
				if v.Field(i).String() == "" {
					t.Errorf("%s: %s is empty", l, v.Type().Field(i).Name)
				}
			}
		}
	}
	if *ES.T() == *EN.T() || *ES.S() == *EN.S() || *ES.Sec() == *EN.Sec() {
		t.Fatal("the two catalogs are the same")
	}
}
