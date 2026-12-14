package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/uesteibar/aeat-cli/internal/i18n"
	"github.com/uesteibar/aeat-cli/internal/setup"
)

// ttyPath is the terminal of the process, even when standard input and
// output are redirected.
const ttyPath = "/dev/tty"

const (
	markOK       = "✓ "
	questionMark = "› "
	indent       = "  "
	defaultMark  = "* "
	checked      = "[x] "
	unchecked    = "[ ] "
	lineCap      = 256 // first size of a line buffer; a password fits
)

// Answers to a yes or no question, in both languages.
var (
	yesWords = []string{"y", "yes", "s", "si", "sí"}
	noWords  = []string{"n", "no"}
)

// lineUI is the screen of setup and the admin commands on a plain
// terminal. Events are lines; a question is a numbered list answered on the
// terminal. Failed lines go to errOut.
type lineUI struct {
	out    io.Writer
	errOut io.Writer
	in     io.Reader // the terminal; nil without one
	prompt io.Writer // where questions go: the terminal
	tty    *os.File  // the terminal, for the echo of the password
	t      *i18n.Setup
	failed []string     // texts of the failed lines, for the JSON message
	asked  setup.Secret // the last password question, so a retry does not repeat it
}

// openTTY opens the terminal of the process.
func openTTY() (*os.File, error) { return os.OpenFile(ttyPath, os.O_RDWR, 0) }

// readPassword asks for the password of the certificate on the terminal,
// with its echo off. Never from the arguments, the environment or standard
// input: an agent that runs the command cannot type it.
func (r *runner) readPassword(action string) (string, error) {
	open := r.env.TTY
	if open == nil {
		open = openTTY
	}
	f, err := open()
	if err != nil {
		return "", err
	}
	defer f.Close()
	u := &lineUI{in: f, prompt: f}
	if isTerminal(f) {
		u.tty = f
	}
	fmt.Fprintf(f, r.t.ApprovalPrompt+" ", action)
	line, err := u.secret(r.ctx)
	fmt.Fprintln(f)
	defer clear(line)
	if err != nil {
		return "", err
	}
	return strings.TrimSuffix(string(line), "\r"), nil
}

func markOf(m setup.Mark) string {
	switch m {
	case setup.MarkOK:
		return markOK
	case setup.MarkFailed:
		return markFailed
	case setup.MarkWarning:
		return markWarning
	}
	return ""
}

// Show writes one event.
func (u *lineUI) Show(e setup.Event) {
	e = shownEvent(e)
	w := u.out
	if e.Mark == setup.MarkFailed {
		w = u.errOut
		u.failed = append(u.failed, e.Text)
		u.failed = append(u.failed, e.Lines...)
	}
	switch e.Kind {
	case setup.KindBanner:
		writeLines(w, e.Lines)
		return
	case setup.KindBox:
		// Text to copy as is: no indent.
		fmt.Fprintln(w)
		fmt.Fprintln(w, e.Text)
		fmt.Fprintln(w)
		writeLines(w, e.Lines)
		fmt.Fprintln(w)
		return
	case setup.KindCommands:
		fmt.Fprintln(w)
		fmt.Fprintln(w, e.Text)
		for _, l := range e.Lines {
			fmt.Fprintln(w, indent+l)
		}
		return
	case setup.KindParagraph:
		fmt.Fprintln(w)
		fmt.Fprintln(w, e.Text)
		return
	}
	line := markOf(e.Mark) + e.Text
	if e.Detail != "" {
		line += indent + e.Detail
	}
	if e.Hint != "" && len(e.Lines) == 0 {
		line += indent + hintMark + e.Hint
	}
	fmt.Fprintln(w, line)
	for _, l := range e.Lines {
		fmt.Fprintln(w, indent+l)
	}
	if e.Hint != "" && len(e.Lines) > 0 {
		fmt.Fprintln(w, hintMark+e.Hint)
	}
}

// heading is the line of a question: its step and its text, or the
// prompt mark and its text when it stands alone.
func heading(step, text string) string {
	if step == "" {
		return questionMark + text
	}
	return step + indent + text
}

// Ask asks one question on the terminal until the answer fits its kind.
func (u *lineUI) Ask(ctx context.Context, q setup.Question) (setup.Answer, error) {
	if u.in == nil {
		return setup.Answer{}, setup.ErrNoTerminal
	}
	p := u.prompt
	if q.Kind == setup.AskConfirm {
		return u.confirm(ctx, q)
	}
	fmt.Fprintln(p)
	if q.Kind == setup.AskText {
		fmt.Fprint(p, heading(q.Step, q.Text)+" ")
		line, err := u.readLine(ctx)
		if err != nil {
			return setup.Answer{}, err
		}
		return setup.Answer{Text: strings.TrimSpace(string(line))}, nil
	}
	fmt.Fprintln(p, heading(q.Step, q.Text))
	for _, l := range q.Lines {
		fmt.Fprintln(p, indent+l)
	}
	return u.choose(ctx, q)
}

// confirm asks on one line, right below what came before it (onboarding,
// section 4).
func (u *lineUI) confirm(ctx context.Context, q setup.Question) (setup.Answer, error) {
	yes, no, _ := strings.Cut(u.t.AskYesNo, "/")
	if q.DefaultYes {
		yes = strings.ToUpper(yes)
	} else {
		no = strings.ToUpper(no)
	}
	for {
		// A yes/no closes the line shown right before it, so it stands under it.
		fmt.Fprintf(u.prompt, "%s%s [%s/%s]: ", indent, q.Text, yes, no)
		line, err := u.readLine(ctx)
		if err != nil {
			return setup.Answer{}, err
		}
		switch a := strings.ToLower(strings.TrimSpace(string(line))); {
		case a == "":
			return setup.Answer{Yes: q.DefaultYes}, nil
		case slices.Contains(yesWords, a):
			return setup.Answer{Yes: true}, nil
		case slices.Contains(noWords, a):
			return setup.Answer{}, nil
		}
	}
}

func (u *lineUI) choose(ctx context.Context, q setup.Question) (setup.Answer, error) {
	multi := q.Kind == setup.AskMulti
	selected := 1
	for i, o := range q.Options {
		lead, box := indent, ""
		switch {
		case multi && o.Marked:
			box = checked
		case multi:
			box = unchecked
		case o.Value == q.Default:
			lead, selected = defaultMark, i+1
		}
		row := fmt.Sprintf("%s%d) %s%s", lead, i+1, box, o.Label)
		if q.Prompt {
			row = fmt.Sprintf("%s%d  %s", indent+indent, i+1, o.Label)
		}
		if o.Note != "" {
			row += indent + o.Note
		}
		if o.Warning != "" {
			row += indent + markWarning + o.Warning
		}
		fmt.Fprintln(u.prompt, row)
	}
	span := fmt.Sprintf("1-%d", len(q.Options))
	ask := fmt.Sprintf(u.t.AskNumber, span)
	switch {
	case multi:
		ask = fmt.Sprintf(u.t.AskNumbers, span)
	case q.Prompt: // onboarding, section 5
		ask = fmt.Sprintf("%s[%d]: ", indent, selected)
	}
	for {
		fmt.Fprint(u.prompt, ask)
		line, err := u.readLine(ctx)
		if err != nil {
			return setup.Answer{}, err
		}
		fields := strings.Fields(string(line))
		if values, ok := pick(q, fields); ok {
			return setup.Answer{Values: values}, nil
		}
		if multi && len(fields) == 0 && q.Empty != "" {
			fmt.Fprintln(u.prompt, indent+q.Empty)
		} else {
			fmt.Fprintln(u.prompt, indent+fmt.Sprintf(u.t.AskAgain, span))
		}
	}
}

// pick turns the numbers typed into the values of the options. No number
// keeps the selection: the default of a choice, the marked options of a
// multiple choice.
func pick(q setup.Question, fields []string) ([]string, bool) {
	multi := q.Kind == setup.AskMulti
	if len(fields) == 0 {
		if !multi {
			switch {
			case q.Default != "":
				return []string{q.Default}, true
			case len(q.Options) > 0:
				return []string{q.Options[0].Value}, true
			}
			return nil, false
		}
		var marked []string
		for _, o := range q.Options {
			if o.Marked {
				marked = append(marked, o.Value)
			}
		}
		return marked, len(marked) > 0
	}
	if !multi && len(fields) > 1 {
		return nil, false
	}
	var values []string
	for _, f := range fields {
		n, err := strconv.Atoi(f)
		if err != nil || n < 1 || n > len(q.Options) {
			return nil, false
		}
		if v := q.Options[n-1].Value; !slices.Contains(values, v) {
			values = append(values, v)
		}
	}
	return values, true
}

// Password reads a line without echo. The caller clears it. The heading,
// the warning and the rule are written once; a retry asks with why the last
// try failed and the prompt.
func (u *lineUI) Password(ctx context.Context, q setup.Secret) ([]byte, error) {
	if u.in == nil {
		return nil, setup.ErrNoTerminal
	}
	// A new prompt under the same heading, such as "repeat it", does not
	// show the heading again.
	head := q
	head.Prompt, head.Failure = "", ""
	if head != u.asked {
		u.asked = head
		fmt.Fprintln(u.prompt)
		fmt.Fprintln(u.prompt, heading(q.Step, q.Text))
		if q.Warning != "" {
			fmt.Fprintln(u.prompt, indent+markWarning+q.Warning)
		}
		if q.Rule != "" {
			fmt.Fprintln(u.prompt, indent+q.Rule)
		}
	}
	if q.Failure != "" {
		fmt.Fprintln(u.prompt, indent+markFailed+q.Failure)
	}
	fmt.Fprint(u.prompt, indent+q.Prompt+" ")
	line, err := u.secret(ctx)
	fmt.Fprintln(u.prompt)
	return line, err
}

// secret reads a line from the terminal with its echo off. The caller
// clears it.
func (u *lineUI) secret(ctx context.Context) ([]byte, error) {
	if u.in == nil {
		return nil, setup.ErrNoTerminal
	}
	if u.tty != nil {
		restore, err := noEcho(u.tty)
		if err != nil {
			return nil, setup.ErrNoTerminal
		}
		defer restore()
	}
	return u.readLine(ctx)
}

// readLine reads up to the end of the line, one byte at a time, so that
// no buffer keeps what follows. It returns the error of ctx when ctx ends
// first. A buffer that grows is cleared, so no copy of a password stays.
func (u *lineUI) readLine(ctx context.Context) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	type read struct {
		line []byte
		err  error
	}
	done := make(chan read, 1)
	go func() {
		line := make([]byte, 0, lineCap)
		b := make([]byte, 1)
		for {
			n, err := u.in.Read(b)
			if n == 1 && b[0] == '\n' {
				done <- read{line, nil}
				return
			}
			if n == 1 {
				if len(line) == cap(line) {
					bigger := make([]byte, len(line), 2*cap(line))
					copy(bigger, line)
					clear(line)
					line = bigger
				}
				line = append(line, b[0])
			}
			if err != nil {
				if err == io.EOF && len(line) > 0 {
					err = nil
				}
				done <- read{line, err}
				return
			}
		}
	}()
	select {
	case r := <-done:
		if n := len(r.line); n > 0 && r.line[n-1] == '\r' {
			r.line[n-1] = 0
			r.line = r.line[:n-1]
		}
		return r.line, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
