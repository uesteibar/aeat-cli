// Package style is the one place for the look of the text for people: bold,
// dim, red for errors and passed deadlines, green for the ✓ mark only; the
// marks; the key-value block; the table; the date without the current year;
// the hint line. Every command writes its text with it; no command writes
// its own escape codes. A plain Style writes the same layout without escape
// codes.
package style

import (
	"strings"
	"time"
	"unicode/utf8"

	"github.com/uesteibar/aeat-cli/internal/i18n"
)

// The marks at the start of a line.
const (
	MarkOK   = "✓"
	MarkWarn = "!"
	MarkFail = "✗"
	MarkNext = "→"
	// Ellipsis ends a cell cut to the width.
	Ellipsis = "…"
	// Gap separates two table columns, and a label from its value.
	Gap = "  "
)

// The escape codes of the toolkit: the only ones its text ever holds.
const (
	bold      = "\x1b[1m"
	dim       = "\x1b[2m"
	normal    = "\x1b[22m" // ends bold and dim
	red       = "\x1b[31m"
	green     = "\x1b[32m"
	noColor   = "\x1b[39m"
	escape    = '\x1b'
	sgrEnd    = 'm'
	sgrPrefix = "\x1b["
)

var codes = []string{bold, dim, normal, red, green, noColor}

// The environment that turns the escape codes off.
const (
	EnvNoColor = "NO_COLOR"
	EnvTerm    = "TERM"
	TermDumb   = "dumb"
)

// minFit is the narrowest a cut column may be before the table drops it.
const minFit = 12

// Enabled tells whether text for a writer gets escape codes: the writer is
// a terminal, NO_COLOR is not set and TERM is not dumb.
func Enabled(terminal bool, getenv func(string) string) bool {
	return terminal && getenv(EnvNoColor) == "" && getenv(EnvTerm) != TermDumb
}

// Style writes text with or without escape codes.
type Style struct{ on bool }

// New returns a Style that writes escape codes when on is true.
func New(on bool) Style { return Style{on: on} }

// On tells whether the Style writes escape codes.
func (s Style) On() bool { return s.on }

func (s Style) wrap(start, end, x string) string {
	if !s.on || x == "" {
		return x
	}
	return start + x + end
}

// Bold is for the thing to see first: the result, an ID to act on, a close
// deadline.
func (s Style) Bold(x string) string { return s.wrap(bold, normal, x) }

// Dim is for secondary text: labels, ranges, paths, hints, legal notes.
func (s Style) Dim(x string) string { return s.wrap(dim, normal, x) }

// Red is for an error or a deadline that has passed, and nothing else.
func (s Style) Red(x string) string { return s.wrap(red, noColor, x) }

// OK is a line that says something was done: a green ✓ and the text.
func (s Style) OK(text string) string { return s.wrap(green, noColor, MarkOK) + " " + text }

// Warn is a line that asks for attention.
func (s Style) Warn(text string) string { return MarkWarn + " " + text }

// Fail is a line that says something failed: a red ✗ and the text.
func (s Style) Fail(text string) string { return s.Red(MarkFail) + " " + text }

// Hint is the line with the next command to run: a dim arrow, then the
// command as it is, so it can be copied.
func (s Style) Hint(command string) string { return s.Dim(MarkNext) + " " + command }

// Row is one line of a key-value block. An empty label continues the value
// of the row above.
type Row struct{ Label, Value string }

// KV writes a key-value block: the labels dim, the values in one column two
// spaces after the longest label.
func (s Style) KV(rows []Row) []string {
	longest := 0
	for _, r := range rows {
		longest = max(longest, Width(r.Label))
	}
	out := make([]string, len(rows))
	for i, r := range rows {
		pad := strings.Repeat(" ", longest-Width(r.Label))
		out[i] = s.Dim(r.Label) + pad + Gap + r.Value
	}
	return out
}

// Table is a table for people. The cells may hold the escape codes of a
// Style; the header is plain text in lowercase words.
type Table struct {
	Header []string
	Rows   [][]string
	// Width is the number of columns to fit in; 0 is no limit.
	Width int
	// Fit is the column cut with … to the width left, the last one; -1 for
	// none.
	Fit int
	// Drop lists the columns that go, in this order, when Fit would be
	// narrower than Want. When they are gone and Fit is still narrower
	// than minFit, Fit goes too.
	Drop []int
	// Want is the width of Fit worth more than the Drop columns; below
	// minFit it is minFit.
	Want int
}

// Table writes the header, dim, and the rows. Columns are two spaces
// apart and no line ends with a space.
func (s Style) Table(t Table) []string {
	shown := make([]bool, len(t.Header))
	for i := range shown {
		shown[i] = true
	}
	widths := make([]int, len(t.Header))
	for i, h := range t.Header {
		widths[i] = Width(h)
		for _, row := range t.Rows {
			widths[i] = max(widths[i], Width(row[i]))
		}
	}
	fit := -1
	if t.Width > 0 && t.Fit >= 0 {
		fit = t.fitWidth(widths, shown)
	}
	lines := make([]string, 0, len(t.Rows)+1)
	lines = append(lines, s.Dim(t.line(t.Header, widths, shown, fit)))
	for _, row := range t.Rows {
		lines = append(lines, t.line(row, widths, shown, fit))
	}
	return lines
}

// fitWidth hides the columns that do not fit and returns the width of the
// Fit column, or -1 when it needs no cut.
func (t Table) fitWidth(widths []int, shown []bool) int {
	left := func() int {
		used := 0
		for i, w := range widths {
			if shown[i] && i != t.Fit {
				used += w + len(Gap)
			}
		}
		return t.Width - used
	}
	if left() >= widths[t.Fit] {
		return -1
	}
	want := min(max(t.Want, minFit), widths[t.Fit])
	for _, d := range t.Drop {
		if left() >= want {
			break
		}
		shown[d] = false
	}
	if w := left(); w >= minFit || w >= widths[t.Fit] {
		return min(w, widths[t.Fit])
	}
	shown[t.Fit] = false
	return -1
}

func (t Table) line(cells []string, widths []int, shown []bool, fit int) string {
	var b strings.Builder
	last := -1
	for i := range cells {
		if shown[i] {
			last = i
		}
	}
	for i, c := range cells {
		if !shown[i] {
			continue
		}
		if b.Len() > 0 {
			b.WriteString(Gap)
		}
		w := widths[i]
		if i == t.Fit && fit >= 0 {
			c, w = Cut(c, fit), fit
		}
		b.WriteString(c)
		if i != last {
			b.WriteString(strings.Repeat(" ", w-Width(c)))
		}
	}
	return b.String()
}

// Wrap breaks plain text between words into lines of at most width
// columns, each after indent; 0 is no limit. A word longer than a line
// stays whole.
func Wrap(text string, width int, indent string) []string {
	var lines []string
	line := ""
	for _, word := range strings.Fields(text) {
		switch {
		case line == "":
			line = indent + word
		case width > 0 && Width(line)+1+Width(word) > width:
			lines = append(lines, line)
			line = indent + word
		default:
			line += " " + word
		}
	}
	if line != "" {
		lines = append(lines, line)
	}
	return lines
}

// Cut shortens the text of x to w columns, the last one …. The escape
// codes of x go.
func Cut(x string, w int) string {
	plain := Strip(x)
	if utf8.RuneCountInString(plain) <= w {
		return x
	}
	runes := []rune(plain)
	return strings.TrimRight(string(runes[:max(w-1, 0)]), " ") + Ellipsis
}

// Width is the number of columns x takes on a terminal, without its escape
// codes.
func Width(x string) int { return utf8.RuneCountInString(Strip(x)) }

// Strip removes the escape codes of the toolkit from x.
func Strip(x string) string {
	for _, c := range codes {
		x = strings.ReplaceAll(x, c, "")
	}
	return x
}

// spanDash separates the two dates of a span.
const spanDash = " – "

// Span writes a range of days with the year once when both days share it:
// "2 sep – 1 dic 2026".
func Span(l i18n.Lang, from, to time.Time) string {
	return Day(l, from, to) + spanDash + l.Date(to)
}

// Day writes a date for a table or a line: without the year when it is
// the year of now.
func Day(l i18n.Lang, t, now time.Time) string {
	if t.Year() == now.Year() {
		return l.DayMonth(t)
	}
	return l.Date(t)
}
