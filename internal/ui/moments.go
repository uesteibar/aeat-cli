package ui

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/uesteibar/aeat-cli/internal/setup"
)

// Timing of the two moments (onboarding, section 9, direction C). Each one
// lasts at most 1.5 s.
const (
	frameInterval = 40 * time.Millisecond

	sweepTime  = 900 * time.Millisecond // the bright band crosses the logo
	sweepBand  = 1                      // columns either side of the band's centre
	sweepStart = -2.0                   // the band starts left of the logo
	fadeTime   = 400 * time.Millisecond // the tagline fades in

	countStep     = 160 * time.Millisecond
	maxCountSteps = 4 // so the count takes under 700 ms

	dissolvePause = 200 * time.Millisecond // "Borrando …" stays whole
	dissolveTime  = 450 * time.Millisecond
	dissolveBatch = 2 // characters that turn into dots at a time
	dissolveHold  = 120 * time.Millisecond

	// The dissolve order spreads over the path: (i*37) mod 11.
	dissolveStride = 37
	dissolveMod    = 11
)

// fadeGrays are the 256-color grays the tagline goes through as it fades in.
var fadeGrays = []string{"238", "242", "246", "250"}

// animation plays one moment and ends on its static frame. Any key skips
// to that frame.
type animation struct {
	frames  func(time.Duration) []string
	final   []string
	length  time.Duration
	now     func() time.Time
	start   time.Time
	elapsed time.Duration
	done    bool
	stop    bool // Ctrl-C: setup stops
}

type frameMsg struct{}

// moment is the animation of an event, or nil when the event does not move:
// only the welcome and the aha moment do.
func moment(r renderer, e setup.Event) *animation {
	a := &animation{final: r.event(e), now: time.Now}
	switch {
	case e.Kind == setup.KindBanner:
		a.frames, a.length = r.welcome(e.Lines), sweepTime+fadeTime
	case e.Kind == setup.KindLine && e.Pending != nil && e.Pending.Count > 0:
		steps := countSteps(e.Pending.Count)
		// One more step: the deadline comes after the last number.
		a.frames, a.length = r.counting(e, steps), time.Duration(len(steps)+1)*countStep
	case e.Kind == setup.KindLine && e.Deleted != nil:
		a.frames, a.length = r.dissolve(e.Deleted), dissolvePause+dissolveTime+dissolveHold
	default:
		return nil
	}
	return a
}

// frame is the frame d after the moment starts.
func (a *animation) frame(d time.Duration) []string {
	if d >= a.length {
		return a.final
	}
	return a.frames(max(d, 0))
}

func (a *animation) Init() tea.Cmd {
	a.start = a.now()
	return tick()
}

func tick() tea.Cmd {
	return tea.Tick(frameInterval, func(time.Time) tea.Msg { return frameMsg{} })
}

func (a *animation) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case frameMsg:
		a.elapsed = a.now().Sub(a.start)
		if a.elapsed >= a.length {
			a.done = true
			return a, tea.Quit
		}
		return a, tick()
	case tea.KeyPressMsg:
		a.done = true
		a.stop = msg.String() == keyCtrlC
		return a, tea.Quit
	}
	return a, nil
}

// lines are the frame on the screen now.
func (a *animation) lines() []string {
	if a.done {
		return a.final
	}
	return a.frame(a.elapsed)
}

// View is empty once the moment ends: the UI prints the final frame, since
// Charm erases the last line of a final view.
func (a *animation) View() tea.View {
	if a.done {
		return tea.NewView("")
	}
	return tea.NewView(strings.Join(a.lines(), "\n"))
}

func easeOutCubic(p float64) float64 { return 1 - math.Pow(1-p, 3) }

// welcome sweeps a bright band across the logo, then fades the tagline in.
func (r renderer) welcome(lines []string) func(time.Duration) []string {
	logo, tagline := lines[:min(len(setup.Logo), len(lines))], lines[len(setup.Logo):]
	columns := 0
	for _, l := range logo {
		columns = max(columns, len([]rune(l)))
	}
	taglineLines := len(r.banner(lines)) - 1 - len(logo)
	return func(d time.Duration) []string {
		out := []string{""}
		if d < sweepTime {
			x := sweepStart + easeOutCubic(float64(d)/float64(sweepTime))*float64(columns+3)
			for _, l := range logo {
				out = append(out, indent+r.sweep(l, x))
			}
			return append(out, make([]string, taglineLines)...)
		}
		for _, l := range logo {
			out = append(out, indent+l)
		}
		step := int((d - sweepTime) * time.Duration(len(fadeGrays)) / fadeTime)
		gray := lipgloss.NewStyle()
		if r.p.color {
			gray = gray.Foreground(lipgloss.Color(fadeGrays[min(step, len(fadeGrays)-1)]))
		}
		for _, l := range tagline {
			out = append(out, wrap(r.text(), indent, indent, span{text: l, style: gray})...)
		}
		return out
	}
}

// sweep paints a logo line with the band centred on the column nearest x:
// bright in the band, plain behind it, faint ahead of it. The band is
// always 2*sweepBand+1 columns.
func (r renderer) sweep(line string, x float64) string {
	centre := int(math.Round(x))
	var b strings.Builder
	for i, c := range []rune(line) {
		s := string(c)
		switch {
		case c == ' ':
		case i >= centre-sweepBand && i <= centre+sweepBand:
			s = r.p.sweep.Render(s)
		case i > centre:
			s = r.p.faint.Render(s)
		}
		b.WriteString(s)
	}
	return b.String()
}

// countSteps are the values the count shows after 0, one per countStep:
// one by one up to maxCountSteps, eased out above it.
func countSteps(n int) []int {
	steps := min(n, maxCountSteps)
	out := make([]int, 0, steps)
	prev := 0
	for k := 1; k <= steps; k++ {
		v := int(math.Round(float64(n) * easeOutCubic(float64(k)/float64(steps))))
		v = min(max(v, prev+1), n-(steps-k))
		out = append(out, v)
		prev = v
	}
	return out
}

// counting counts the pending notifications up from 0 and stays on the last
// value; the static frame adds the deadline one step later.
func (r renderer) counting(e setup.Event, steps []int) func(time.Duration) []string {
	return func(d time.Duration) []string {
		k := int(d / countStep)
		value := 0
		if k > 0 {
			value = steps[min(k, len(steps))-1]
		}
		frame := e
		frame.Detail = e.Pending.CountText(value)
		return r.event(frame)
	}
}

// dissolveOrder is the order the characters of a path of n characters
// turn into dots.
func dissolveOrder(n int) []int {
	order := make([]int, n)
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int {
		return (a*dissolveStride)%dissolveMod - (b*dissolveStride)%dissolveMod
	})
	return order
}

// dissolve turns the path of the deleted file into dots, two characters at
// a time, before the line becomes the deletion line.
func (r renderer) dissolve(del *setup.Deleted) func(time.Duration) []string {
	path := []rune(del.Path)
	order := dissolveOrder(len(path))
	steps := (len(path) + dissolveBatch - 1) / dissolveBatch
	return func(d time.Duration) []string {
		gone := 0
		if d >= dissolvePause {
			gone = min(len(path), dissolveBatch*(1+int((d-dissolvePause)*time.Duration(steps)/dissolveTime)))
		}
		shown := slices.Clone(path)
		for _, i := range order[:gone] {
			shown[i] = []rune(dissolved)[0]
		}
		line := r.p.dim.Render(dissolved) + " " + fmt.Sprintf(del.Deleting, r.p.faint.Render(string(shown)))
		return []string{line}
	}
}
