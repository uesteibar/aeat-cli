package ui

import (
	"bytes"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/uesteibar/aeat-cli/internal/setup"
)

// Widths of the screen (onboarding, sections 2 and 3).
const (
	textWidth = 82 // prose wraps here, or at the terminal width when it is narrower
	minWidth  = 20 // below this, lines wrap as if the terminal had this width
)

// Marks and pieces of the screen.
const (
	indent       = "  "
	gap          = "  " // between a label and its note, and before a detail
	markOK       = "✓"
	markFailed   = "✗"
	markWarning  = "!"
	markNext     = "→"
	questionMark = "›"
	cursorMark   = "▸"
	markedMark   = "◉"
	unmarkedMark = "○"
	dissolved    = "·"
	textCursor   = "█"
	numberGap    = "  " // between the number of an option and its label
	minNumbered  = 3    // a choice with this many options shows numbers
	sentenceEnd  = ". "
	stepGap      = "  " // between the step of a question and its text
	reasonStart  = " (" // the reason of a warning, shown dim
)

// ANSI colors: monochrome, green only for ✓ and red only for ✗. The welcome
// uses grays and the bright white of the terminal theme.
const (
	colorGreen  = "2"
	colorRed    = "1"
	colorBright = "15"
)

// palette is the styles of the screen. Without color every style is plain.
type palette struct {
	color                        bool
	ok, failed, dim, bold, sweep lipgloss.Style
	faint                        lipgloss.Style
}

func newPalette(color bool) palette {
	s := lipgloss.NewStyle()
	if !color {
		return palette{false, s, s, s, s, s, s}
	}
	return palette{
		color:  true,
		ok:     s.Foreground(lipgloss.Color(colorGreen)),
		failed: s.Foreground(lipgloss.Color(colorRed)),
		dim:    s.Faint(true),
		bold:   s.Bold(true),
		sweep:  s.Foreground(lipgloss.Color(colorBright)).Bold(true),
		faint:  s.Faint(true),
	}
}

// renderer draws events and questions at a width.
type renderer struct {
	p     palette
	width int
}

// text is the width prose wraps at.
func (r renderer) text() int { return max(min(r.width, textWidth), minWidth) }

// data is the width the lines of a check or a result wrap at: they read
// better whole, so they take the width of the terminal.
func (r renderer) data() int { return max(r.width, minWidth) }

func (r renderer) mark(m setup.Mark) string {
	switch m {
	case setup.MarkOK:
		return r.p.ok.Render(markOK) + " "
	case setup.MarkFailed:
		return r.p.failed.Render(markFailed) + " "
	case setup.MarkWarning:
		return markWarning + " "
	}
	return ""
}

// span is a piece of text in one style. A whole span never breaks across
// lines.
type span struct {
	text  string
	style lipgloss.Style
	whole bool
}

func (r renderer) plain(text string) span { return span{text: text, style: lipgloss.NewStyle()} }

// Commands at the end of a line ("Para cerrarlo: aeat security --palancas")
// stay on one line, so they can be copied.
var commandStarts = []string{"sudo aeat ", "aeat "}

const commandIntro = ": "

// prose splits a text before a command that ends it.
func (r renderer) prose(text string, style lipgloss.Style) []span {
	i := strings.LastIndex(text, commandIntro)
	if i >= 0 {
		cmd := text[i+len(commandIntro):]
		for _, start := range commandStarts {
			if strings.HasPrefix(cmd, start) {
				return []span{{text: text[:i+len(commandIntro)], style: style}, {text: cmd, style: style, whole: true}}
			}
		}
	}
	return []span{{text: text, style: style}}
}

// sentences shows the first sentence plain and the rest dim.
func (r renderer) sentences(text string) []span {
	first, rest, ok := strings.Cut(text, sentenceEnd)
	if !ok {
		return []span{r.plain(text)}
	}
	return []span{r.plain(first + strings.TrimSpace(sentenceEnd)), {text: rest, style: r.p.dim}}
}

// wrap lays the words of spans out in lines of at most width columns. The
// first line starts with first, the others with rest. A word longer than a
// line gets a line of its own.
func wrap(width int, first, rest string, spans ...span) []string {
	var lines []string
	line, used, count := first, lipgloss.Width(first), 0
	for _, s := range spans {
		for _, w := range words(s) {
			n := lipgloss.Width(w.text)
			sep := strings.Repeat(" ", w.spaces)
			if count > 0 && used+len(sep)+n > width {
				lines = append(lines, line)
				line, used, count = rest, lipgloss.Width(rest), 0
			}
			if count > 0 {
				line += sep
				used += len(sep)
			}
			line += s.style.Render(w.text)
			used += n
			count++
		}
	}
	return append(lines, line)
}

// word is a word of a span and the spaces before it: one, or more where
// the text keeps a gap ("Idioma  Español").
type word struct {
	text   string
	spaces int
}

// words splits a span into its words. A whole span is one word. The first
// word of a span follows the text before it with one space.
func words(s span) []word {
	if s.whole {
		return []word{{text: strings.TrimSpace(s.text), spaces: 1}}
	}
	var out []word
	empty := 0
	for _, part := range strings.Split(s.text, " ") {
		if part == "" {
			empty++
			continue
		}
		for _, f := range strings.Fields(part) {
			spaces := empty + 1
			if len(out) == 0 {
				spaces = 1
			}
			out = append(out, word{text: f, spaces: spaces})
			empty = 0
		}
	}
	return out
}

// listMarker is the number and spaces that start an item of a numbered
// list ("2  "), or "".
func listMarker(s string) string {
	digits := len(s) - len(strings.TrimLeft(s, "0123456789"))
	if digits == 0 {
		return ""
	}
	spaces := len(s[digits:]) - len(strings.TrimLeft(s[digits:], " "))
	if spaces == 0 {
		return ""
	}
	return s[:digits+spaces]
}

// leading is the spaces a line starts with.
func leading(l string) string { return l[:len(l)-len(strings.TrimLeft(l, " "))] }

// block puts lines of an explanation under lead. A line that fits stays as
// written; a longer one wraps and keeps its own indent.
func (r renderer) block(lead string, lines []string, style lipgloss.Style) []string {
	var out []string
	for _, l := range lines {
		for _, part := range strings.Split(l, "\n") {
			switch {
			case strings.TrimSpace(part) == "":
				out = append(out, "")
			case lipgloss.Width(lead+part) <= r.text():
				out = append(out, lead+style.Render(part))
			default:
				in := lead + leading(part)
				body := strings.TrimLeft(part, " ")
				marker := listMarker(body)
				hang := in + strings.Repeat(" ", len(marker))
				out = append(out, wrap(r.text(), in+marker, hang, r.prose(body[len(marker):], style)...)...)
			}
		}
	}
	return out
}

// event draws one event as its final frame.
func (r renderer) event(e setup.Event) []string {
	switch e.Kind {
	case setup.KindBanner:
		return r.banner(e.Lines)
	case setup.KindCommands:
		out := append([]string{""}, wrap(r.text(), "", indent, r.strong(e.Text, e.Strong, lipgloss.NewStyle())...)...)
		for _, l := range e.Lines {
			out = append(out, indent+l)
		}
		return out
	case setup.KindBox:
		return r.copyable(e.Text, e.Lines)
	case setup.KindNote:
		return r.line(e, r.p.dim)
	case setup.KindParagraph:
		return append([]string{""}, wrap(r.text(), "", "", r.strong(e.Text, e.Strong, lipgloss.NewStyle())...)...)
	}
	return r.line(e, lipgloss.NewStyle())
}

// line is a mark and a text, its detail dim after it, the lines below it
// and the hint: after the text when it all fits, else on its own line.
func (r renderer) line(e setup.Event, style lipgloss.Style) []string {
	out := wrap(r.text(), r.mark(e.Mark), indent, r.strong(e.Text, e.Strong, style)...)
	if e.Detail != "" {
		out = r.after(out, span{text: e.Detail, style: r.p.dim})
	}
	out = append(out, r.block(indent, e.Lines, style)...)
	if e.Hint == "" {
		return out
	}
	if r.inline(e) {
		last := len(out) - 1
		out[last] += gap + r.hint(e.Hint)
		return out
	}
	return append(out, r.hint(e.Hint))
}

// inline reports whether the hint of a line follows its text: a line with
// nothing below it that fits the text with the hint.
func (r renderer) inline(e setup.Event) bool {
	if e.Hint == "" || len(e.Lines) > 0 {
		return false
	}
	text := strip(strings.Join(r.line(setup.Event{Kind: e.Kind, Mark: e.Mark, Text: e.Text, Detail: e.Detail}, lipgloss.NewStyle()), "\n"))
	if strings.Contains(text, "\n") {
		return false
	}
	return lipgloss.Width(text+gap+markNext+" "+e.Hint) <= r.text()
}

// hint is "→ command": the arrow dim, the command plain and whole.
func (r renderer) hint(command string) string {
	return r.p.dim.Render(markNext) + " " + command
}

// after puts s after the last line, two spaces apart, when it fits the
// data width; else on lines of its own under the text.
func (r renderer) after(lines []string, s span) []string {
	last := len(lines) - 1
	if lipgloss.Width(lines[last]+gap+s.text) <= r.data() {
		lines[last] += gap + s.style.Render(s.text)
		return lines
	}
	return append(lines, wrap(r.data(), indent, indent, s)...)
}

// strong shows the part strong of text in bold, the rest in style. A
// command that ends the text stays whole.
func (r renderer) strong(text, strong string, style lipgloss.Style) []span {
	before, rest, ok := strings.Cut(text, strong)
	if strong == "" || !ok {
		return r.prose(text, style)
	}
	out := []span{}
	if before != "" {
		out = append(out, span{text: before, style: style})
	}
	out = append(out, span{text: strong, style: r.p.bold})
	if rest != "" {
		out = append(out, r.prose(rest, style)...)
	}
	return out
}

func (r renderer) banner(lines []string) []string {
	out := []string{""}
	for i, l := range lines {
		if i < len(setup.Logo) {
			out = append(out, indent+l)
			continue
		}
		out = append(out, wrap(r.text(), indent, indent, r.sentences(l)...)...)
	}
	return out
}

// copyable draws text to copy: the heading in bold, an empty line, the
// lines as they are at column 0, and an empty line. No border, no indent,
// no wrapping and no style on the lines, so a copy of them is the text; the
// terminal soft-wraps a long line.
func (r renderer) copyable(heading string, lines []string) []string {
	out := append([]string{"", r.p.bold.Render(heading), ""}, lines...)
	return append(out, "")
}

// strip removes the styles of a frame: a writer that is not a terminal
// gets no escape sequences.
func strip(s string) string {
	var b bytes.Buffer
	_, _ = lipgloss.Fprint(&b, s)
	return b.String()
}
