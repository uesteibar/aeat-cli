package ui

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/i18n"
	"github.com/uesteibar/aeat-cli/internal/setup"
)

var update = flag.Bool("update", false, "rewrite the golden files")

// password is the password typed in the tests. It must never reach the
// screen.
const password = "s3cret-Contraseña"

// keyboard plays the keys of each question, and skips each moment with a
// key. It runs the models without a terminal and without waiting.
type keyboard struct {
	keys    map[setup.QuestionID][]tea.KeyPressMsg
	moments int
}

func (k *keyboard) run(_ context.Context, m tea.Model) error {
	m.Init()
	q, ok := m.(*question)
	if !ok {
		k.moments++
		m.Update(letter(' '))
		return nil
	}
	for _, key := range k.keys[q.q.ID] {
		m.Update(key)
	}
	return nil
}

type screen struct {
	ui       *UI
	out      bytes.Buffer
	frames   bytes.Buffer
	keys     *keyboard
	canceled bool
}

func newScreen(t *testing.T, width int, motion bool) *screen {
	t.Helper()
	tty, err := os.Open(os.DevNull) // a stand-in: the keyboard never reads it
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tty.Close() })
	s := &screen{keys: &keyboard{keys: map[setup.QuestionID][]tea.KeyPressMsg{}}}
	s.ui = New(Options{
		In: tty, Out: &s.out, Frames: &s.frames, Motion: motion, Color: true,
		Width:    func() int { return width },
		Password: func(context.Context) ([]byte, error) { return []byte(password), nil },
		Cancel:   func() { s.canceled = true },
	})
	s.ui.run = s.keys.run
	return s
}

// The rule of a new password and why the last try failed are part of the
// question, above the prompt, so a new try asks in the same place.
func TestAPasswordQuestionShowsItsRuleAndTheLastFailure(t *testing.T) {
	es := i18n.ES.S()
	s := newScreen(t, 82, true)
	rule := fmt.Sprintf(es.PasswordRule, 16)
	failure := es.PasswordTooShort + " " + fmt.Sprintf(es.TriesLeft, 2)
	q := setup.Secret{Text: es.NewPasswordQuestion, Rule: rule, Failure: failure, Prompt: es.NewPasswordPrompt}
	if _, err := s.ui.Password(context.Background(), q); err != nil {
		t.Fatal(err)
	}
	want := "\n  " + rule + "\n  ✗ " + failure + "\n  " + es.NewPasswordPrompt + " "
	if got := strip(s.frames.String()); !strings.Contains(got, want) {
		t.Fatalf("frames\n%s\nwant\n%s", got, want)
	}
	if got := plainScreen(s.out.String()); got != "" {
		t.Fatalf("the question stays: %q", got)
	}
}

// Every question collapses the same way: its last row is followed by the
// line that answers it, whether a paragraph or a line came before it. The
// blank line a paragraph needs below it stays on the screen.
func TestEveryQuestionCollapsesTheSameWay(t *testing.T) {
	tx := i18n.EN.S()
	s := newScreen(t, 82, false)
	s.keys.keys[setup.QuestionLocation] = []tea.KeyPressMsg{enter}
	s.keys.keys[setup.QuestionComparecer] = []tea.KeyPressMsg{enter}
	choice := func(id setup.QuestionID, step string) setup.Question {
		return setup.Question{ID: id, Kind: setup.AskChoice, Step: step, Text: tx.ComparecerQuestion, Default: "no",
			Options: []setup.Option{{Value: "no", Label: tx.No}, {Value: "yes", Label: tx.Yes}}}
	}
	u := s.ui
	u.Show(setup.Event{Kind: setup.KindParagraph, Text: tx.Protection})
	for _, q := range []setup.Question{choice(setup.QuestionLocation, "1/5"), choice(setup.QuestionComparecer, "2/5")} {
		if _, err := u.Ask(context.Background(), q); err != nil {
			t.Fatal(err)
		}
		u.Show(setup.Event{Kind: setup.KindLine, Mark: setup.MarkOK, Text: string(q.ID)})
	}

	frames := strings.Split(s.frames.String(), "\n")
	for i, l := range frames {
		if strings.HasPrefix(l, "✓ ") && frames[i-1] == "" {
			t.Errorf("%q does not follow the options of its question:\n%s", l, s.frames.String())
		}
	}
	screen := strings.Split(plainScreen(s.out.String()), "\n")
	if i := slices.IndexFunc(screen, func(l string) bool { return strings.HasPrefix(l, "✓ ") }); i < 1 || screen[i-1] != "" {
		t.Errorf("no blank line between the paragraph and the first answer:\n%s", strings.Join(screen, "\n"))
	}
}

func TestAskReturnsTheAnswerAndLeavesItsLine(t *testing.T) {
	s := newScreen(t, 82, true)
	s.keys.keys[setup.QuestionAction] = []tea.KeyPressMsg{down, enter}
	q := setup.Question{ID: setup.QuestionAction, Kind: setup.AskChoice, Text: "¿Qué quieres hacer?", Default: "a",
		Options: []setup.Option{{Value: "a", Label: "Uno"}, {Value: "b", Label: "Dos"}}}
	a, err := s.ui.Ask(context.Background(), q)
	if err != nil || !slices.Equal(a.Values, []string{"b"}) {
		t.Fatalf("answer %v, %v", a.Values, err)
	}
	if got := s.out.String(); got != "✓ ¿Qué quieres hacer?  Dos\n" {
		t.Fatalf("screen %q", got)
	}
}

func TestCtrlCInAQuestionStopsSetup(t *testing.T) {
	s := newScreen(t, 82, true)
	s.keys.keys[setup.QuestionLanguage] = []tea.KeyPressMsg{ctrlC}
	_, err := s.ui.Ask(context.Background(), language())
	if !errors.Is(err, context.Canceled) || !s.canceled {
		t.Fatalf("err %v, canceled %v", err, s.canceled)
	}
}

func TestNoTerminalNoQuestions(t *testing.T) {
	u := New(Options{Out: &bytes.Buffer{}})
	if _, err := u.Ask(context.Background(), language()); !errors.Is(err, setup.ErrNoTerminal) {
		t.Fatalf("ask: %v", err)
	}
	if _, err := u.Password(context.Background(), setup.Secret{Prompt: "Contraseña:"}); !errors.Is(err, setup.ErrNoTerminal) {
		t.Fatalf("password: %v", err)
	}
}

func TestWithoutMotionTheMomentsShowOnlyTheirFinalFrames(t *testing.T) {
	es := i18n.ES.S()
	s := newScreen(t, 82, false)
	for _, e := range []setup.Event{banner(es), reached(es, 2), deleted(es)} {
		s.ui.Show(e)
	}
	if s.keys.moments != 0 {
		t.Fatalf("%d moments played", s.keys.moments)
	}
	r := renderer{p: newPalette(true), width: 82}
	// A line after a block of several lines stands one empty line apart.
	want := final(r, banner(es)) + "\n\n" + final(r, reached(es, 2)) + "\n" + final(r, deleted(es)) + "\n"
	if got := strip(s.out.String()); got != want {
		t.Fatalf("screen\n%s\nwant\n%s", got, want)
	}
}

func TestWithMotionOnlyTheTwoMomentsPlay(t *testing.T) {
	es := i18n.ES.S()
	s := newScreen(t, 82, true)
	s.ui.Show(banner(es))
	s.ui.Show(setup.Event{Kind: setup.KindParagraph, Text: es.Protection})
	s.ui.Show(reached(es, 2))
	s.ui.Show(reached(es, 0))
	s.ui.Show(setup.Event{Kind: setup.KindLine, Mark: setup.MarkWarning, Text: fmt.Sprintf(es.DeleteFailed, certPath, "permission denied")})
	if s.keys.moments != 2 {
		t.Fatalf("%d moments before the deletion", s.keys.moments)
	}
	s.ui.Show(deleted(es))
	if s.keys.moments != 3 {
		t.Fatalf("the dissolve did not play after the deletion")
	}
	if !strings.Contains(strip(s.out.String()), "✓ "+es.Deleted) {
		t.Fatalf("no final frame:\n%s", s.out.String())
	}
}

func secret(tx *i18n.Setup, step string) setup.Secret {
	warning := fmt.Sprintf(tx.DeleteWarning, certPath)
	return setup.Secret{Step: step, Text: tx.CertQuestion, Warning: warning + " " + tx.DeleteExplain, Strong: warning,
		Prompt: fmt.Sprintf(tx.PasswordPrompt, filepath.Base(certPath))}
}

// The password question shows the warning right above the prompt, and
// goes once the password is read: the engine says what it unlocked.
func TestThePasswordNeverReachesTheScreen(t *testing.T) {
	es := i18n.ES.S()
	s := newScreen(t, 82, true)
	pw, err := s.ui.Password(context.Background(), secret(es, "5/5"))
	if err != nil || string(pw) != password {
		t.Fatalf("password %q, %v", pw, err)
	}
	for name, b := range map[string]string{"screen": s.out.String(), "frames": s.frames.String()} {
		if strings.Contains(b, password) || strings.Contains(b, "•") || strings.Contains(b, "*") {
			t.Fatalf("the %s shows the password or its length: %q", name, b)
		}
	}
	got := strip(s.frames.String())
	for _, want := range []string{
		"\n5/5  " + es.CertQuestion + "\n  ! " + fmt.Sprintf(es.DeleteWarning, certPath),
		"\n  " + fmt.Sprintf(es.PasswordPrompt, filepath.Base(certPath)) + " ",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("frames\n%s\nwant\n%s", got, want)
		}
	}
	if got := plainScreen(s.out.String()); got != "" {
		t.Fatalf("the question stays: %q", got)
	}
}

const configSet = "sudo aeat config set "

// flowA plays flow A of onboarding section 3 with the engine's texts and
// the keys a person would press.
func flowA(t *testing.T, lang i18n.Lang, width int) (frames, screen string) {
	t.Helper()
	s := newScreen(t, width, false)
	s.keys.keys = map[setup.QuestionID][]tea.KeyPressMsg{
		setup.QuestionLanguage:     {enter},
		setup.QuestionApproval:     {enter},
		setup.QuestionLocation:     {enter},
		setup.QuestionCallers:      {space, enter}, // mark agent
		setup.QuestionComparecer:   {enter},
		setup.QuestionCertificates: {enter},
	}
	tx := lang.S()
	u, ctx := s.ui, context.Background()
	line := func(m setup.Mark, text string) { u.Show(setup.Event{Kind: setup.KindLine, Mark: m, Text: text}) }
	ask := func(q setup.Question) setup.Answer {
		a, err := u.Ask(ctx, q)
		if err != nil {
			t.Fatalf("%s: %v", q.ID, err)
		}
		return a
	}

	u.Show(banner(tx))
	ask(setup.Question{ID: setup.QuestionLanguage, Kind: setup.AskChoice, Text: tx.LanguageQuestion, Default: string(lang),
		Options: []setup.Option{{Value: "es", Label: i18n.ES.S().LanguageName}, {Value: "en", Label: i18n.EN.S().LanguageName}}})
	line(setup.MarkOK, fmt.Sprintf(tx.LanguageChosen, tx.LanguageName))

	// The checks that pass make one line.
	u.Show(setup.Event{Kind: setup.KindLine, Mark: setup.MarkOK, Text: tx.ThisMachine,
		Detail: strings.Join([]string{fmt.Sprintf(tx.Systemd, 257), tx.TPM, tx.DiskEncrypted, tx.CertInMemory}, " · ")})
	u.Show(setup.Event{Kind: setup.KindParagraph, Text: tx.Protection + " " + tx.ProtectionStrong, Strong: tx.ProtectionStrong})

	ask(setup.Question{ID: setup.QuestionApproval, Kind: setup.AskChoice, Step: "1/6", Text: tx.ApprovalQuestion, Hint: tx.ChoiceHint,
		Default: config.ApprovalAgent,
		Options: []setup.Option{
			{Value: config.ApprovalAgent, Label: tx.ApprovalAgentLabel, Note: tx.ApprovalAgentNote},
			{Value: config.ApprovalHuman, Label: tx.ApprovalHumanLabel, Note: tx.ApprovalHumanNote},
		}})
	line(setup.MarkOK, fmt.Sprintf(tx.ApprovalChosen, tx.ApprovalPermanent))

	ask(setup.Question{ID: setup.QuestionLocation, Kind: setup.AskChoice, Step: "2/6", Text: tx.LocationQuestion, Hint: tx.ChoiceHint,
		Default: string(setup.LocationHere),
		Options: []setup.Option{
			{Value: string(setup.LocationHere), Label: tx.LocationHere},
			{Value: string(setup.LocationDedicated), Label: tx.LocationDedicated, Note: tx.LocationDedicatedNote},
		}})
	line(setup.MarkOK, tx.LocationChosenHere)

	a := ask(setup.Question{ID: setup.QuestionCallers, Kind: setup.AskMulti, Step: "3/6", Text: tx.CallersQuestion, Hint: tx.CallersHint,
		Empty: tx.CallersNone,
		Options: []setup.Option{
			{Value: "agent", Label: "agent", Note: "1001"},
			{Value: "dev", Label: "dev", Note: "1000", Warning: fmt.Sprintf(tx.CallerRootRisk, fmt.Sprintf(tx.RootShortGroup, "docker"))},
			{Value: "backup", Label: "backup", Note: "1002"},
			{Value: setup.ValueAll, Label: tx.CallersAll, All: true},
		}})
	line(setup.MarkOK, fmt.Sprintf(tx.CallersChosen, strings.Join(a.Values, ", ")))

	ask(setup.Question{ID: setup.QuestionComparecer, Kind: setup.AskChoice, Step: "4/6", Text: tx.ComparecerQuestion, Hint: tx.ChoiceHint,
		Lines: []string{tx.ComparecerExplain}, Default: config.ComparecerOff,
		Options: []setup.Option{{Value: config.ComparecerOff, Label: tx.No}, {Value: config.ComparecerOn, Label: tx.Yes}}})
	line(setup.MarkOK, fmt.Sprintf(tx.ComparecerChosen, tx.ComparecerDenied))

	ask(setup.Question{ID: setup.QuestionCertificates, Kind: setup.AskChoice, Step: "5/6", Text: tx.CertificatesQuestion, Hint: tx.ChoiceHint,
		Lines: []string{tx.CertificatesExplain}, Default: config.CertificatesRequestOff,
		Options: []setup.Option{{Value: config.CertificatesRequestOff, Label: tx.No}, {Value: config.CertificatesRequestOn, Label: tx.Yes}}})
	line(setup.MarkOK, fmt.Sprintf(tx.CertificatesChosen, tx.ComparecerDenied))

	pw, err := u.Password(ctx, secret(tx, "6/6"))
	if err != nil {
		t.Fatal(err)
	}
	clear(pw)
	until := time.Date(2028, 10, 30, 0, 0, 0, 0, time.UTC)
	u.Show(setup.Event{Kind: setup.KindLine, Mark: setup.MarkOK, Text: fmt.Sprintf(tx.CertChosen, "APELLIDO APELLIDO NOMBRE"),
		Detail: fmt.Sprintf(tx.CertDetail, "•••••999R", lang.Date(until))})

	line(setup.MarkOK, tx.KeyInTPM)
	line(setup.MarkOK, tx.Running)
	p := setup.Pending{Count: 2, One: tx.CountOne, Many: tx.CountMany,
		Deadline: fmt.Sprintf(tx.DeadlineMany, lang.DayMonth(time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC)))}
	u.Show(setup.Event{Kind: setup.KindLine, Mark: setup.MarkOK, Text: tx.Reached,
		Detail: p.CountText(2) + "; " + p.Deadline, Pending: &p})
	u.Show(setup.Event{Kind: setup.KindLine, Mark: setup.MarkOK, Text: tx.Deleted,
		Deleted: &setup.Deleted{Path: certPath, Deleting: tx.Deleting}})

	u.Show(setup.Event{Kind: setup.KindCommands, Text: tx.Done + " " + fmt.Sprintf(tx.NextAs, "agent"), Strong: tx.Done,
		Lines: []string{"aeat notifications list --pending"}})
	u.Show(setup.Event{Kind: setup.KindBox, Text: tx.GiveAgent, Lines: setup.AgentText(tx, false)})
	u.Show(setup.Event{Kind: setup.KindNote, Text: tx.ComparecerOffNote, Hint: configSet + setup.KeyComparecer + " " + config.ComparecerOn})
	u.Show(setup.Event{Kind: setup.KindNote, Text: tx.CertificatesOffNote, Hint: configSet + setup.KeyCertificatesRequest + " " + config.CertificatesRequestOn})
	line(setup.MarkWarning, tx.CallersReloginYou)

	if strings.Contains(s.out.String()+s.frames.String(), password) {
		t.Fatal("the password reached the screen")
	}
	return s.frames.String(), plainScreen(s.out.String())
}

// plainScreen is what stays on a terminal that received out: the styles
// go, and each erase of the last rows takes those rows away.
func plainScreen(out string) string {
	var screen string
	for {
		before, after, found := strings.Cut(out, csi)
		screen += strip(before)
		if !found {
			return screen
		}
		n, rest, _ := strings.Cut(after, eraseUp)
		up, err := strconv.Atoi(n)
		if err != nil {
			panic("not an erase: " + after)
		}
		// The cursor stands at the start of an empty row: the rows above it go.
		rows := strings.SplitAfter(screen, "\n")
		screen = strings.Join(rows[:len(rows)-1-up], "")
		out = strings.TrimPrefix(rest, csi+eraseDown)
	}
}

// screenRows is the most rows flow A leaves on a terminal of 82 columns
// when every check passes, from the logo to the last line.
const screenRows = 36

// TestFlowAFitsOnOneScreen counts the rows of the plain golden of the
// screen at 82 columns. A line longer than the terminal takes more rows.
func TestFlowAFitsOnOneScreen(t *testing.T) {
	const width = 82
	for _, lang := range []i18n.Lang{i18n.ES, i18n.EN} {
		data, err := os.ReadFile(filepath.Join("testdata", fmt.Sprintf("screen-a-%s-%d.txt", lang, width)))
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
		for len(lines) > 0 && lines[0] == "" { // the logo starts the count
			lines = lines[1:]
		}
		rows := 0
		for _, l := range lines {
			rows += max(1, (len([]rune(l))+width-1)/width)
		}
		if rows > screenRows {
			t.Errorf("%s: flow A takes %d rows at %d columns, more than %d", lang, rows, width, screenRows)
		}
	}
}

// TestFlowAGoldenFrames keeps the frames of flow A: the first frame of
// each question and everything left on the screen, with the final frames
// of the two moments; and the screen it leaves, in screen-a-*.txt.
func TestFlowAGoldenFrames(t *testing.T) {
	for _, lang := range []i18n.Lang{i18n.ES, i18n.EN} {
		for _, width := range []int{60, 82, 120} {
			t.Run(fmt.Sprintf("%s-%d", lang, width), func(t *testing.T) {
				frames, screen := flowA(t, lang, width)
				golden(t, fmt.Sprintf("flow-a-%s-%d.txt", lang, width), frames)
				golden(t, fmt.Sprintf("screen-a-%s-%d.txt", lang, width), screen)
				for _, l := range strings.Split(frames, "\n") {
					if w := len([]rune(l)); w > max(width, textWidth) && !strings.Contains(l, "aeat ") && !copyable(lang, l) {
						t.Errorf("line of %d columns: %q", w, l)
					}
				}
			})
		}
	}
}

// copyable reports a line of the text to copy, which never wraps.
func copyable(lang i18n.Lang, l string) bool {
	return slices.Contains(setup.AgentText(lang.S(), true), l)
}

func golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *update {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Fatalf("%s differs; run go test ./internal/ui -update and read the diff\n%s", path, got)
	}
}
