package style

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/uesteibar/aeat-cli/internal/i18n"
)

func env(vars map[string]string) func(string) string {
	return func(k string) string { return vars[k] }
}

func TestStyledOnlyOnATerminalThatWantsIt(t *testing.T) {
	cases := []struct {
		name     string
		terminal bool
		vars     map[string]string
		want     bool
	}{
		{"terminal", true, map[string]string{"TERM": "xterm-256color"}, true},
		{"not a terminal", false, map[string]string{"TERM": "xterm-256color"}, false},
		{"NO_COLOR", true, map[string]string{"TERM": "xterm", "NO_COLOR": "1"}, false},
		{"TERM=dumb", true, map[string]string{"TERM": "dumb"}, false},
	}
	for _, tc := range cases {
		if got := Enabled(tc.terminal, env(tc.vars)); got != tc.want {
			t.Errorf("%s: %v", tc.name, got)
		}
	}
}

func TestPlainHasTheSameTextWithoutEscapes(t *testing.T) {
	on, off := New(true), New(false)
	for _, f := range []func(Style) string{
		func(s Style) string { return s.Bold("a") + s.Dim("b") + s.Red("c") },
		func(s Style) string { return s.OK("hecho") + s.Fail("mal") + s.Warn("ojo") + s.Hint("aeat --help") },
	} {
		styled, plain := f(on), f(off)
		if strings.Contains(plain, "\x1b") {
			t.Fatalf("plain has an escape: %q", plain)
		}
		if !strings.Contains(styled, "\x1b[") {
			t.Fatalf("styled has no escape: %q", styled)
		}
		if Strip(styled) != plain {
			t.Fatalf("styled %q is not plain %q", Strip(styled), plain)
		}
	}
	if got := off.OK("Descargado") + "|" + off.Hint("aeat --help"); got != "✓ Descargado|→ aeat --help" {
		t.Fatalf("%q", got)
	}
}

func TestKeyValueAlignsTheValues(t *testing.T) {
	got := New(false).KV([]Row{{"Certificado", "A"}, {"", "B"}, {"Comparecer", "no"}})
	want := []string{"Certificado  A", "             B", "Comparecer   no"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("%q", got)
	}
	styled := New(true).KV([]Row{{"Rol", "titular"}, {"Último día", New(true).Bold("9 dic")}})
	if Strip(styled[0]) != "Rol         titular" || !strings.HasPrefix(styled[0], dim) {
		t.Fatalf("%q", styled)
	}
}

func TestTableFitsTheWidth(t *testing.T) {
	tb := Table{
		Header: []string{"id", "tipo", "estado", "asunto"},
		Rows: [][]string{
			{"0001", "notificación", "pendiente", "Requerimiento de información de prueba"},
			{"0002", "comunicación", New(true).Bold("abierta"), "Corto"},
		},
		Fit:  3,
		Drop: []int{1},
	}
	for _, width := range []int{0, 60, 50, 40, 25} {
		tb.Width = width
		lines := New(true).Table(tb)
		if len(lines) != 3 {
			t.Fatalf("%d: %q", width, lines)
		}
		for _, l := range lines {
			if width > 0 && Width(l) > width {
				t.Errorf("%d: line of %d: %q", width, Width(l), Strip(l))
			}
			if strings.HasSuffix(Strip(l), " ") {
				t.Errorf("%d: trailing space: %q", width, Strip(l))
			}
		}
	}
	tb.Width = 0
	plain := New(false).Table(tb)
	if plain[0] != "id    tipo          estado     asunto" || plain[1] != "0001  notificación  pendiente  Requerimiento de información de prueba" {
		t.Fatalf("%q", plain)
	}
	tb.Width = 50
	if got := New(false).Table(tb)[1]; got != "0001  notificación  pendiente  Requerimiento de i…" {
		t.Fatalf("cut: %q", got)
	}
	tb.Width = 40 // the type goes first, then the subject is cut
	if got := New(false).Table(tb)[1]; got != "0001  pendiente  Requerimiento de infor…" {
		t.Fatalf("dropped: %q", got)
	}
	tb.Width = 25 // no room for the subject
	if got := New(false).Table(tb); got[0] != "id    estado" || got[1] != "0001  pendiente" {
		t.Fatalf("no subject: %q", got)
	}
	tb.Width, tb.Want = 50, 30 // a subject narrower than Want makes the type go
	if got := New(false).Table(tb)[1]; got != "0001  pendiente  Requerimiento de información de…" {
		t.Fatalf("wanted: %q", got)
	}
	tb.Width = 34 // nothing left to drop: the subject is cut below Want
	if got := New(false).Table(tb)[1]; got != "0001  pendiente  Requerimiento de…" {
		t.Fatalf("below want: %q", got)
	}
}

func TestHeaderIsDim(t *testing.T) {
	lines := New(true).Table(Table{Header: []string{"id", "asunto"}, Rows: [][]string{{"1", "x"}}, Fit: -1})
	if !strings.HasPrefix(lines[0], dim) {
		t.Fatalf("%q", lines[0])
	}
}

func TestWrapBreaksBetweenWords(t *testing.T) {
	text := "--epigrafe EPIGRAFE --section empresarial|profesional"
	if got := Wrap(text, 0, "  "); len(got) != 1 || got[0] != "  "+text {
		t.Fatalf("no limit: %q", got)
	}
	want := []string{"  --epigrafe EPIGRAFE", "  --section", "  empresarial|profesional"}
	if got := Wrap(text, 24, "  "); !slices.Equal(got, want) {
		t.Fatalf("24: %q", got)
	}
	if got := Wrap("a-word-longer-than-the-width", 10, "  "); len(got) != 1 {
		t.Fatalf("a long word stays whole: %q", got)
	}
}

func TestSpanWritesTheYearOnce(t *testing.T) {
	sep := time.Date(2026, 9, 2, 0, 0, 0, 0, time.UTC)
	dec := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	if got := Span(i18n.ES, sep, dec); got != "2 sep – 1 dic 2026" {
		t.Errorf("one year: %q", got)
	}
	if got := Span(i18n.EN, sep.AddDate(-1, 0, 0), dec); got != "2 Sep 2025 – 1 Dec 2026" {
		t.Errorf("two years: %q", got)
	}
}

func TestDayDropsTheCurrentYear(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	cases := []struct {
		lang i18n.Lang
		day  time.Time
		want string
	}{
		{i18n.ES, time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC), "9 dic"},
		{i18n.ES, time.Date(2027, 1, 9, 0, 0, 0, 0, time.UTC), "9 ene 2027"},
		{i18n.EN, time.Date(2026, 10, 22, 0, 0, 0, 0, time.UTC), "22 Oct"},
		{i18n.EN, time.Date(2025, 10, 22, 0, 0, 0, 0, time.UTC), "22 Oct 2025"},
	}
	for _, tc := range cases {
		if got := Day(tc.lang, tc.day, now); got != tc.want {
			t.Errorf("%s %v: %q", tc.lang, tc.day, got)
		}
	}
}

func TestKeepStylesLetsOnlyTheToolkitEscapesThrough(t *testing.T) {
	s := New(true)
	text := s.Bold("a") + "\x1b[2J" + s.Red("b") + "\x1b]0;title\x07" + s.Dim("c")
	got := KeepStyles(text)
	if got != s.Bold("a")+s.Red("b")+s.Dim("c") {
		t.Fatalf("%q", got)
	}
}
