package ui

import (
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/uesteibar/aeat-cli/internal/i18n"
	"github.com/uesteibar/aeat-cli/internal/setup"
)

// maxMoment is the longest a moment may last (onboarding, section 9).
const maxMoment = 1500 * time.Millisecond

const certPath = "/dev/shm/mi-certificado.p12"

func colorRenderer() renderer { return renderer{p: newPalette(true), width: 120} }

func banner(t *i18n.Setup) setup.Event {
	return setup.Event{Kind: setup.KindBanner, Lines: append(slices.Clone(setup.Logo), i18n.Tagline)}
}

func reached(t *i18n.Setup, n int) setup.Event {
	p := setup.Pending{Count: n, One: t.CountOne, Many: t.CountMany, Deadline: "la primera vence el 17 dic"}
	final := t.PendingNone
	if n > 0 {
		final = p.CountText(n) + "; " + p.Deadline
	}
	return setup.Event{Kind: setup.KindLine, Mark: setup.MarkOK, Text: t.Reached, Detail: final, Pending: &p}
}

func deleted(t *i18n.Setup) setup.Event {
	return setup.Event{Kind: setup.KindLine, Mark: setup.MarkOK, Text: t.Deleted,
		Deleted: &setup.Deleted{Path: certPath, Deleting: t.Deleting}}
}

// frameAt is the frame of a moment d after it starts, without styles.
func frameAt(a *animation, d time.Duration) string { return strip(strings.Join(a.frame(d), "\n")) }

func final(r renderer, e setup.Event) string { return strip(strings.Join(r.event(e), "\n")) }

func TestEachMomentEndsOnItsStaticFrameWithinTheLimit(t *testing.T) {
	es := i18n.ES.S()
	r := colorRenderer()
	for name, e := range map[string]setup.Event{"welcome": banner(es), "count": reached(es, 2), "dissolve": deleted(es)} {
		t.Run(name, func(t *testing.T) {
			a := moment(r, e)
			if a == nil {
				t.Fatal("no animation")
			}
			if a.length > maxMoment {
				t.Fatalf("lasts %v", a.length)
			}
			if got, want := frameAt(a, a.length), final(r, e); got != want {
				t.Fatalf("last frame\n%s\nwant the static frame\n%s", got, want)
			}
			if got := frameAt(a, 0); got == final(r, e) {
				t.Fatal("the first frame is already the static frame")
			}
		})
	}
}

func TestOnlyTheTwoMomentsMove(t *testing.T) {
	es := i18n.ES.S()
	r := colorRenderer()
	still := []setup.Event{
		{Kind: setup.KindParagraph, Text: es.Protection},
		{Kind: setup.KindLine, Mark: setup.MarkOK, Text: es.Deleted}, // the deletion line without a deletion
		{Kind: setup.KindLine, Mark: setup.MarkWarning, Text: "No se ha podido borrar " + certPath},
		reached(es, 0), // nothing pending: no count
	}
	for _, e := range still {
		if moment(r, e) != nil {
			t.Errorf("%q animates", e.Text)
		}
	}
}

func TestTheWelcomeSweepsThenFadesTheTaglineIn(t *testing.T) {
	es := i18n.ES.S()
	r := colorRenderer()
	a := moment(r, banner(es))
	if a.length != sweepTime+fadeTime {
		t.Fatalf("length %v", a.length)
	}
	if got := frameAt(a, sweepTime/2); strings.Contains(got, "Hacienda") || !strings.Contains(got, setup.Logo[0]) {
		t.Fatalf("during the sweep:\n%s", got)
	}
	if got := frameAt(a, sweepTime+fadeTime/2); !strings.Contains(got, "Hacienda somos todos.") {
		t.Fatalf("during the fade:\n%s", got)
	}
	// The sweep paints the logo differently as it moves.
	if strings.Join(a.frame(sweepTime/4), "") == strings.Join(a.frame(sweepTime/2), "") {
		t.Fatal("the sweep does not move")
	}
}

func TestTheCountStepsUpThenShowsTheDeadline(t *testing.T) {
	es := i18n.ES.S()
	a := moment(colorRenderer(), reached(es, 2))
	// The deadline comes one step after the last number.
	want := []string{"0 notificaciones pendientes", "1 notificación pendiente", "2 notificaciones pendientes", "2 notificaciones pendientes; la primera"}
	for i, w := range want {
		got := frameAt(a, time.Duration(i)*countStep)
		if !strings.Contains(got, w) {
			t.Fatalf("step %d:\n%s\nwant %q", i, got, w)
		}
		if i < len(want)-1 && strings.Contains(got, "vence") {
			t.Fatalf("step %d: the deadline shows before the count stops:\n%s", i, got)
		}
	}
}

func TestTheSweepBandIsAlwaysThreeColumns(t *testing.T) {
	r := colorRenderer()
	line := strings.Repeat("█", 20)
	bright := r.p.sweep.Render("█")
	for step := 10; step <= 180; step++ { // the band's centre, in tenths of a column
		x := float64(step) / 10
		if n := strings.Count(r.sweep(line, x), bright); n != 3 {
			t.Fatalf("with the band at %.1f, %d columns are bright", x, n)
		}
	}
}

func TestLongCountsEaseOutUnder700ms(t *testing.T) {
	for _, n := range []int{1, 2, 4, 5, 6, 37, 1000} {
		steps := countSteps(n)
		if time.Duration(len(steps))*countStep >= 700*time.Millisecond {
			t.Errorf("%d: %d steps", n, len(steps))
		}
		if steps[len(steps)-1] != n || !slices.IsSorted(steps) || slices.Compact(slices.Clone(steps)) == nil || len(slices.Compact(slices.Clone(steps))) != len(steps) {
			t.Errorf("%d: steps %v", n, steps)
		}
		if n <= maxCountSteps && !slices.Equal(steps, seq(n)) {
			t.Errorf("%d: steps %v, want one by one", n, steps)
		}
	}
	// Ease out: the first step covers more than its share.
	if s := countSteps(1000); s[0] <= 1000/maxCountSteps {
		t.Errorf("1000: steps %v", s)
	}
}

func seq(n int) []int {
	var out []int
	for i := 1; i <= n; i++ {
		out = append(out, i)
	}
	return out
}

func TestThePathDissolvesTwoCharactersAtATime(t *testing.T) {
	es := i18n.ES.S()
	a := moment(colorRenderer(), deleted(es))
	if got := frameAt(a, 0); !strings.Contains(got, "Borrando "+certPath) {
		t.Fatalf("first frame %q", got)
	}
	last := 0
	order := dissolveOrder(len([]rune(certPath)))
	for d := dissolvePause; d < dissolvePause+dissolveTime; d += 10 * time.Millisecond {
		got := frameAt(a, d)
		path := strings.TrimPrefix(strings.TrimSpace(got), dissolved+" Borrando ")
		n := strings.Count(path, dissolved)
		if n < last || n > last+dissolveBatch || n%dissolveBatch != 0 && n != len(order) {
			t.Fatalf("at %v: %d dots after %d", d, n, last)
		}
		for _, i := range order[:n] {
			if string([]rune(path)[i]) != dissolved {
				t.Fatalf("at %v: %q, character %d should be gone first", d, path, i)
			}
		}
		last = n
	}
	if last != len(order) {
		t.Fatalf("%d of %d characters dissolved", last, len(order))
	}
	if got := frameAt(a, a.length); !strings.Contains(got, "✓ "+es.Deleted) {
		t.Fatalf("final %q", got)
	}
}

func TestAnyKeySkipsToTheFinalFrame(t *testing.T) {
	es := i18n.ES.S()
	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	a := moment(colorRenderer(), banner(es))
	a.now = func() time.Time { return now }
	a.Init()
	now = now.Add(100 * time.Millisecond)
	a.Update(frameMsg{})
	if a.done {
		t.Fatal("done after 100 ms")
	}
	_, cmd := a.Update(letter('x'))
	if cmd == nil || !a.done || a.stop {
		t.Fatalf("a key: done %v, stop %v", a.done, a.stop)
	}
	if got, want := view(a), final(colorRenderer(), banner(es)); got != want {
		t.Fatalf("after the key\n%s\nwant\n%s", got, want)
	}
}

func TestTheClockEndsAMoment(t *testing.T) {
	es := i18n.ES.S()
	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	a := moment(colorRenderer(), deleted(es))
	a.now = func() time.Time { return now }
	if a.Init() == nil {
		t.Fatal("no first tick")
	}
	for !a.done {
		now = now.Add(frameInterval)
		if _, cmd := a.Update(frameMsg{}); cmd == nil {
			t.Fatal("no next tick")
		}
		if now.Sub(a.start) > maxMoment {
			t.Fatal("still running after 1.5 s")
		}
	}
}

func TestCtrlCDuringAMomentStopsSetup(t *testing.T) {
	a := moment(colorRenderer(), banner(i18n.ES.S()))
	a.Init()
	a.Update(ctrlC)
	if !a.done || !a.stop {
		t.Fatalf("done %v, stop %v", a.done, a.stop)
	}
}

var _ tea.Model = (*animation)(nil)
