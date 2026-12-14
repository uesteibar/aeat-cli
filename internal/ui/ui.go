// Package ui is the terminal interface of aeat setup and the admin
// commands, drawn with Charm (onboarding, sections 2, 3 and 9). The broker
// never imports it.
package ui

import (
	"context"
	"io"
	"os"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/uesteibar/aeat-cli/internal/setup"
)

// defaultWidth is the width when the terminal does not say.
const defaultWidth = 80

// Control sequences that take the last rows off the screen: the cursor
// goes up n rows to the start of the row, then the screen is cleared
// below it.
const (
	csi       = "\x1b["
	eraseUp   = "F" // after the number of rows
	eraseDown = "J"
)

// Options are what the interface draws on and reads from.
type Options struct {
	In  *os.File  // the terminal: keys come from it
	Out io.Writer // the screen
	// Password reads one line from the terminal without echo. Its bytes
	// never pass through Charm.
	Password func(ctx context.Context) ([]byte, error)
	// Cancel stops setup: Ctrl-C arrives as a key while a question is open.
	Cancel context.CancelFunc
	Motion bool       // play the two moments
	Color  bool       // styles; without them every frame is plain text
	Width  func() int // columns of the terminal; 0 when it does not say
	// Frames, when set, receives every frame left on the screen and the
	// first frame of each question, without styles: a transcript for
	// development.
	Frames io.Writer
}

// UI implements setup.UI.
type UI struct {
	o    Options
	run  func(ctx context.Context, m tea.Model) error
	last last
}

// last is what the screen ended with, to space lines out.
type last int

const (
	lastNothing last = iota
	lastLine         // a line with nothing below it, or a question collapsed to one
	lastBlock        // a banner, paragraph, list of commands or line with lines below
	lastBlank        // text to copy, which ends with its own empty line
)

// New is an interface on a terminal.
func New(o Options) *UI {
	u := &UI{o: o}
	u.run = u.program
	return u
}

// program runs one model on the terminal until it quits.
func (u *UI) program(ctx context.Context, m tea.Model) error {
	p := tea.NewProgram(m, tea.WithInput(u.o.In), tea.WithOutput(u.o.Out),
		tea.WithContext(ctx), tea.WithoutSignalHandler())
	_, err := p.Run()
	return err
}

func (u *UI) renderer() renderer {
	w := defaultWidth
	if u.o.Width != nil && u.o.Width() > 0 {
		w = u.o.Width()
	}
	return renderer{p: newPalette(u.o.Color), width: w}
}

// print leaves lines on the screen.
func (u *UI) print(lines []string) {
	if len(lines) == 0 {
		return
	}
	text := strings.Join(lines, "\n") + "\n"
	_, _ = lipgloss.Fprint(u.o.Out, text)
	u.transcript(lines)
}

func (u *UI) transcript(lines []string) {
	if u.o.Frames != nil && len(lines) > 0 {
		_, _ = io.WriteString(u.o.Frames, strip(strings.Join(lines, "\n"))+"\n")
	}
}

// Show draws one event. The welcome and the aha moment play first when
// motion is on; every event ends on its static frame.
func (u *UI) Show(e setup.Event) {
	r := u.renderer()
	lines := r.event(e)
	line := e.Kind == setup.KindLine || e.Kind == setup.KindNote
	block := len(e.Lines) > 0 || (e.Hint != "" && !r.inline(e))
	if line && u.spaced(block) {
		lines = append([]string{""}, lines...)
	}
	if a := moment(r, e); a != nil && u.o.Motion && u.o.In != nil {
		a.final = lines
		_ = u.run(context.Background(), a)
		if a.stop && u.o.Cancel != nil {
			u.o.Cancel()
		}
	}
	u.print(lines)
	u.last = lastBlock
	switch {
	case e.Kind == setup.KindBox:
		u.last = lastBlank
	case line && !block:
		u.last = lastLine
	}
}

// spaced reports whether a line needs a blank line above it: one after a
// block does, and a block does unless a blank line is already there.
// Short lines in a row belong together.
func (u *UI) spaced(block bool) bool {
	switch u.last {
	case lastBlock:
		return true
	case lastLine:
		return block
	}
	return false
}

// Ask asks one question on the terminal.
func (u *UI) Ask(ctx context.Context, q setup.Question) (setup.Answer, error) {
	if u.o.In == nil {
		return setup.Answer{}, setup.ErrNoTerminal
	}
	m := newQuestion(q, u.renderer())
	// The blank line under a block stays when the question goes, so that
	// the answer's line follows the question as it does after a line.
	if u.last == lastBlock && q.Kind != setup.AskConfirm {
		u.print([]string{""})
		u.last = lastBlank
	}
	m.spaced = u.last == lastBlank
	u.transcript(m.lines())
	err := u.run(ctx, m)
	switch {
	case ctx.Err() != nil:
		return setup.Answer{}, ctx.Err()
	case m.state == stopped:
		if u.o.Cancel != nil {
			u.o.Cancel()
		}
		return setup.Answer{}, context.Canceled
	case err != nil:
		return setup.Answer{}, err
	case m.state != answered:
		return setup.Answer{}, setup.ErrNoTerminal
	}
	if lines := m.lines(); len(lines) > 0 {
		u.print(lines)
		u.last = lastLine
	}
	return m.answer(), nil
}

// Password asks for a password. The terminal shows nothing as it is
// typed, not even its length. Once read, the block leaves the screen:
// the engine shows the certificate it opened, or why it did not.
func (u *UI) Password(ctx context.Context, q setup.Secret) ([]byte, error) {
	if u.o.In == nil || u.o.Password == nil {
		return nil, setup.ErrNoTerminal
	}
	r := u.renderer()
	block := []string{"", title(r, q.Step, q.Text)}
	if q.Warning != "" {
		block = append(block, wrap(r.text(), indent+r.mark(setup.MarkWarning), indent+indent, r.strong(q.Warning, q.Strong, lipgloss.NewStyle())...)...)
	}
	if q.Rule != "" {
		block = append(block, wrap(r.text(), indent, indent, r.strong(q.Rule, "", lipgloss.NewStyle())...)...)
	}
	if q.Failure != "" {
		block = append(block, wrap(r.text(), indent+r.mark(setup.MarkFailed), indent+indent, r.strong(q.Failure, "", lipgloss.NewStyle())...)...)
	}
	block = append(block, indent+q.Prompt+" ")
	_, _ = lipgloss.Fprint(u.o.Out, strings.Join(block, "\n"))
	u.transcript(block)
	pw, err := u.o.Password(ctx)
	_, _ = io.WriteString(u.o.Out, "\n")
	if err == nil {
		_, _ = io.WriteString(u.o.Out, csi+strconv.Itoa(r.rows(block))+eraseUp+csi+eraseDown)
	}
	return pw, err
}

// rows are the rows lines take on the terminal, a line longer than the
// terminal taking more than one.
func (r renderer) rows(lines []string) int {
	n := 0
	for _, l := range lines {
		n += max(1, (lipgloss.Width(l)+r.width-1)/r.width)
	}
	return n
}

var _ setup.UI = (*UI)(nil)
