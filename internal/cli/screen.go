package cli

import (
	"context"
	"io"
	"os"
	"strconv"

	"github.com/uesteibar/aeat-cli/internal/setup"
	"github.com/uesteibar/aeat-cli/internal/style"
	"github.com/uesteibar/aeat-cli/internal/ui"
)

// The environment that chooses the front end of setup (onboarding,
// sections 3 and 9).
const (
	envTerm        = "TERM"
	envUI          = "AEAT_UI"
	envNoAnimation = "AEAT_NO_ANIMATION"
	envNoColor     = "NO_COLOR"
	termDumb       = "dumb"
	// uiLine in AEAT_UI forces the line front end. It is not in the help.
	uiLine = "line"
	// framesMode is the mode of the --dev-frames transcript.
	framesMode = 0o600
)

// charm tells whether setup gets the Charm front end: standard input and
// output are terminals, TERM can draw it, the output is for people and
// AEAT_UI does not ask for lines. NO_COLOR keeps it, without color or
// motion.
func charm(getenv func(string) string, terminals, json bool) bool {
	term := getenv(envTerm)
	return terminals && !json && term != "" && term != termDumb && getenv(envUI) != uiLine
}

// motionAndColor is the motion and the color of the Charm front end.
// NO_COLOR or AEAT_NO_ANIMATION show the final frames only.
func motionAndColor(getenv func(string) string) (motion, color bool) {
	color = getenv(envNoColor) == ""
	return color && getenv(envNoAnimation) == "", color
}

// envColumns gives the width of the text for people when it is set.
const envColumns = "COLUMNS"

// styles chooses the Style of standard output and standard error, and the
// width of standard output: COLUMNS, else the terminal's, else no limit.
func styles(env Env) (out, errs style.Style, width int) {
	terminal := func(w io.Writer) bool {
		if env.Styled != nil {
			return env.Styled()
		}
		f, ok := w.(*os.File)
		return ok && isTerminal(f)
	}
	out = style.New(style.Enabled(terminal(env.Stdout), env.Getenv))
	errs = style.New(style.Enabled(terminal(env.Stderr), env.Getenv))
	if n, err := strconv.Atoi(env.Getenv(envColumns)); err == nil && n > 0 {
		return out, errs, n
	}
	if f, ok := env.Stdout.(*os.File); ok && isTerminal(f) {
		width = termWidth(f)
	}
	return out, errs, width
}

// terminals tells whether standard input and output are terminals.
func (r *runner) terminals() bool {
	if r.env.Terminals != nil {
		return r.env.Terminals()
	}
	return isTerminal(os.Stdin) && isTerminal(os.Stdout)
}

// screen is the front end of setup: the Charm one on a terminal that can
// draw it, else the line one. cancel stops setup when Ctrl-C comes as a
// key. The returned function closes the --dev-frames transcript.
func (a *admin) screen(cancel context.CancelFunc) (setup.UI, func(), error) {
	r, tty := a.r, a.ui.tty
	if tty == nil || !charm(r.env.Getenv, r.terminals(), r.json) {
		return a.ui, func() {}, nil
	}
	motion, color := motionAndColor(r.env.Getenv)
	o := ui.Options{
		In: tty, Out: r.env.Stdout, Password: a.ui.secret, Cancel: cancel,
		Motion: motion, Color: color, Width: func() int { return termWidth(tty) },
	}
	done := func() {}
	if path := r.line.flags[flagDevFrames]; path != "" {
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, framesMode)
		if err != nil {
			return nil, nil, err
		}
		o.Frames, done = f, func() { f.Close() }
	}
	return cleanScreen{ui.New(o)}, done, nil
}

// cleanScreen is a screen whose events have their text cleaned.
type cleanScreen struct{ setup.UI }

func (s cleanScreen) Show(e setup.Event) { s.UI.Show(shownEvent(e)) }

// shownEvent is e with its text cleaned for a terminal: an event may carry
// what a remote caller, a broker or the AEAT sent. Its text is drawn
// styled, so it brings no escape code, and each piece stays on its line.
func shownEvent(e setup.Event) setup.Event {
	e.Text, e.Strong, e.Detail, e.Hint = style.Line(e.Text), style.Line(e.Strong), style.Line(e.Detail), style.Line(e.Hint)
	e.Lines = forScreen(e.Lines)
	return e
}
