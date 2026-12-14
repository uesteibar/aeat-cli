// Package i18n holds the texts of the CLI in Spanish (the default) and
// English, and formats dates and counts ("30 oct 2028", "30 Oct 2028").
package i18n

import (
	"fmt"
	"strings"
	"time"
)

// Lang is a language of the CLI.
type Lang string

// The languages. Spanish is the default.
const (
	ES      Lang = "es"
	EN      Lang = "en"
	Default      = ES
)

// EnvLang names the environment variable that chooses the language.
const EnvLang = "AEAT_LANG"

// Source says where the language came from.
type Source string

// The sources, in the order Resolve tries them.
const (
	SourceFlag    Source = "flag"
	SourceEnv     Source = "env"
	SourceSaved   Source = "saved"
	SourceDefault Source = "default"
)

// Parse reads "es" or "en", in any case.
func Parse(s string) (Lang, bool) {
	switch l := Lang(strings.ToLower(strings.TrimSpace(s))); l {
	case ES, EN:
		return l, true
	}
	return "", false
}

// Resolve picks the language: the flag, then AEAT_LANG, then the choice the
// user saved, then Spanish. An unknown flag or AEAT_LANG is an error, since
// the user asked for it; an unknown saved value is ignored.
func Resolve(flag, env, saved string) (Lang, Source, error) {
	for _, c := range []struct {
		value  string
		source Source
	}{{flag, SourceFlag}, {env, SourceEnv}} {
		if c.value == "" {
			continue
		}
		l, ok := Parse(c.value)
		if !ok {
			return "", "", fmt.Errorf("unknown language %q", c.value)
		}
		return l, c.source, nil
	}
	if l, ok := Parse(saved); ok {
		return l, SourceSaved, nil
	}
	return Default, SourceDefault, nil
}

var monthsES = [12]string{"ene", "feb", "mar", "abr", "may", "jun", "jul", "ago", "sep", "oct", "nov", "dic"}

// Date writes the calendar date of t: "7 dic 2026" or "7 Dec 2026".
func (l Lang) Date(t time.Time) string {
	if l == EN {
		return t.Format("2 Jan 2006")
	}
	return fmt.Sprintf("%d %s %d", t.Day(), monthsES[t.Month()-1], t.Year())
}

// DayMonth writes the day and month of t, without the year: "7 dic" or
// "7 Dec".
func (l Lang) DayMonth(t time.Time) string {
	if l == EN {
		return t.Format("2 Jan")
	}
	return fmt.Sprintf("%d %s", t.Day(), monthsES[t.Month()-1])
}

// Days writes a number of days: "1 día", "21 días", "1 day", "21 days".
func (l Lang) Days(n int) string { return l.count(n, "día", "días", "day", "days") }

// Items writes a number of list items.
func (l Lang) Items(n int) string {
	return l.count(n, "elemento", "elementos", "item", "items")
}

// Filings writes "3 declaraciones", "1 declaración".
func (l Lang) Filings(n int) string {
	return l.count(n, "declaración", "declaraciones", "filing", "filings")
}

// Problems, Warnings and Checks count what aeat doctor found.
func (l Lang) Problems(n int) string {
	return l.count(n, "problema", "problemas", "problem", "problems")
}

func (l Lang) Warnings(n int) string { return l.count(n, "aviso", "avisos", "warning", "warnings") }

func (l Lang) Checks(n int) string {
	return l.count(n, "comprobación", "comprobaciones", "check", "checks")
}

func (l Lang) count(n int, es1, esN, en1, enN string) string {
	one, many := es1, esN
	if l == EN {
		one, many = en1, enN
	}
	if n == 1 || n == -1 {
		return fmt.Sprintf("%d %s", n, one)
	}
	return fmt.Sprintf("%d %s", n, many)
}

// Preproduction heads every screen of a broker that talks to the AEAT test
// environment: the CLI, setup and doctor all show this one text.
func (l Lang) Preproduction() string {
	if l == EN {
		return "AEAT test environment (pre-production)"
	}
	return "Entorno de pruebas de la AEAT (preproducción)"
}

// T returns the texts of the language; Spanish for an unknown one.
func (l Lang) T() *Text {
	if l == EN {
		return &en
	}
	return &es
}
