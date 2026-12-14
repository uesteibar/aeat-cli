package ui

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/uesteibar/aeat-cli/internal/setup"
)

// Keys as the terminal sends them.
var (
	down      = tea.KeyPressMsg{Code: tea.KeyDown}
	up        = tea.KeyPressMsg{Code: tea.KeyUp}
	left      = tea.KeyPressMsg{Code: tea.KeyLeft}
	right     = tea.KeyPressMsg{Code: tea.KeyRight}
	enter     = tea.KeyPressMsg{Code: tea.KeyEnter}
	space     = tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
	backspace = tea.KeyPressMsg{Code: tea.KeyBackspace}
	ctrlC     = tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
	escape    = tea.KeyPressMsg{Code: tea.KeyEscape}
)

func letter(r rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: r, Text: string(r)} }

// press sends keys to a question and reports whether it quit.
func press(m *question, keys ...tea.KeyPressMsg) bool {
	quit := false
	for _, k := range keys {
		_, cmd := m.Update(k)
		quit = cmd != nil
	}
	return quit
}

// view is what the screen shows of a model, or what stays of it once it
// ends.
func view(m interface{ lines() []string }) string { return strip(strings.Join(m.lines(), "\n")) }

func plainRenderer(width int) renderer { return renderer{p: newPalette(false), width: width} }

func language() setup.Question {
	return setup.Question{ID: setup.QuestionLanguage, Kind: setup.AskChoice, Text: "Language / Idioma", Default: "es",
		Options: []setup.Option{{Value: "es", Label: "Español"}, {Value: "en", Label: "English"}}}
}

func callers() setup.Question {
	return setup.Question{ID: setup.QuestionCallers, Kind: setup.AskMulti, Text: "¿Qué usuarios pueden llamar al broker?",
		Hint: "espacio marca · a todos · enter sigue", Empty: "Marca al menos un usuario.",
		Lines: []string{"Cada proceso de un usuario marcado podrá listar y descargar tus notificaciones."},
		Options: []setup.Option{
			{Value: "agent", Label: "agent", Note: "uid 1001", Marked: true},
			{Value: "dev", Label: "dev", Note: "uid 1000", Warning: "puede ser root sin contraseña (grupo docker)"},
			{Value: "backup", Label: "backup", Note: "uid 1002"},
			{Value: setup.ValueAll, Label: "Todos los usuarios de esta máquina", Note: "sin protección", All: true},
		}}
}

func confirm() setup.Question {
	return setup.Question{ID: setup.QuestionConfirm, Kind: setup.AskConfirm, Text: "¿Permitir a dev igualmente?", Yes: "Sí", No: "No"}
}

func TestChoiceMovesWithArrowsAndJK(t *testing.T) {
	cases := []struct {
		name string
		keys []tea.KeyPressMsg
		want string
	}{
		{"the default", nil, "es"},
		{"down", []tea.KeyPressMsg{down}, "en"},
		{"j", []tea.KeyPressMsg{letter('j')}, "en"},
		{"down then up", []tea.KeyPressMsg{down, up}, "es"},
		{"j then k", []tea.KeyPressMsg{letter('j'), letter('k')}, "es"},
		{"stops at the end", []tea.KeyPressMsg{down, down, down}, "en"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := newQuestion(language(), plainRenderer(82))
			if press(m, tc.keys...) {
				t.Fatal("quit before enter")
			}
			if !press(m, enter) {
				t.Fatal("enter did not answer")
			}
			if a := m.answer(); !slices.Equal(a.Values, []string{tc.want}) {
				t.Fatalf("answer %v, want %s", a.Values, tc.want)
			}
		})
	}
}

func TestChoiceShowsTheCursorAndNotes(t *testing.T) {
	q := setup.Question{ID: setup.QuestionLocation, Kind: setup.AskChoice, Text: "¿Dónde va a correr el broker?", Default: "here",
		Options: []setup.Option{
			{Value: "here", Label: "En esta máquina, junto a los agentes", Note: "lo más sencillo"},
			{Value: "device", Label: "En un dispositivo dedicado", Note: "más seguro"},
		}}
	m := newQuestion(q, plainRenderer(82))
	want := "\n› ¿Dónde va a correr el broker?\n" +
		"  ▸ En esta máquina, junto a los agentes  lo más sencillo\n" +
		"    En un dispositivo dedicado            más seguro"
	if got := view(m); got != want {
		t.Fatalf("view\n%s\nwant\n%s", got, want)
	}
}

func TestDigitsPickANumberedChoice(t *testing.T) {
	q := setup.Question{ID: setup.QuestionAction, Kind: setup.AskChoice, Text: "¿Qué quieres hacer?", Default: "nothing",
		Options: []setup.Option{{Value: "renew", Label: "Cambiar el certificado"}, {Value: "callers", Label: "Cambiar los usuarios"}, {Value: "nothing", Label: "Nada, salir"}}}
	m := newQuestion(q, plainRenderer(82))
	if !strings.Contains(view(m), "  ▸ 3  Nada, salir") {
		t.Fatalf("no numbers:\n%s", view(m))
	}
	if !press(m, letter('2')) || m.answer().Values[0] != "callers" {
		t.Fatalf("2 answered %v", m.answer().Values)
	}
	if got := view(m); got != "✓ ¿Qué quieres hacer?  Cambiar los usuarios" {
		t.Fatalf("collapsed line %q", got)
	}
}

// A prompted choice is flow C of onboarding, section 5: numbers and the
// selected one in brackets, with no cursor.
func TestAPromptedChoiceShowsTheSelectedNumber(t *testing.T) {
	q := setup.Question{ID: setup.QuestionAction, Kind: setup.AskChoice, Text: "What do you want to do?", Default: "nothing", Prompt: true,
		Options: []setup.Option{{Value: "renew", Label: "Replace the certificate (renewal)"}, {Value: "callers", Label: "Change the callers"}, {Value: "nothing", Label: "Nothing, exit"}}}
	m := newQuestion(q, plainRenderer(82))
	want := "\n› What do you want to do?\n" +
		"    1  Replace the certificate (renewal)\n" +
		"    2  Change the callers\n" +
		"    3  Nothing, exit\n" +
		"  [3]:"
	if got := view(m); got != want {
		t.Fatalf("view\n%s\nwant\n%s", got, want)
	}
	press(m, up)
	if got := view(m); !strings.HasSuffix(got, "\n  [2]:") {
		t.Fatalf("after up:\n%s", got)
	}
	if !press(m, enter) || m.answer().Values[0] != "callers" {
		t.Fatalf("enter answered %v", m.answer().Values)
	}
}

func TestTextQuestionTakesAPaste(t *testing.T) {
	m := newQuestion(setup.Question{ID: setup.QuestionCertPath, Kind: setup.AskText, Text: "Ruta:"}, plainRenderer(82))
	press(m, letter('/'))
	// A terminal may end a pasted line with a newline: it must not
	// answer the question nor reach the path.
	if _, cmd := m.Update(tea.PasteMsg{Content: "home/ana/mi certificado.p12\r\n"}); cmd != nil {
		t.Fatal("the paste answered the question")
	}
	if got, want := m.answer().Text, "/home/ana/mi certificado.p12"; got != want {
		t.Fatalf("answer %q, want %q", got, want)
	}
	press(m, backspace)
	if got, want := m.answer().Text, "/home/ana/mi certificado.p1"; got != want {
		t.Fatalf("answer after backspace %q, want %q", got, want)
	}
}

func TestMultiChoiceMarksWithSpace(t *testing.T) {
	m := newQuestion(callers(), plainRenderer(82))
	// agent is marked when it opens; mark backup, unmark agent.
	press(m, down, down, space, up, up, space)
	if !press(m, enter) {
		t.Fatal("enter did not answer")
	}
	if a := m.answer(); !slices.Equal(a.Values, []string{"backup"}) {
		t.Fatalf("answer %v", a.Values)
	}
}

func TestTheAllOption(t *testing.T) {
	m := newQuestion(callers(), plainRenderer(82))
	press(m, down, down, down, space)
	if a := m.answer(); !slices.Equal(a.Values, []string{setup.ValueAll}) {
		t.Fatalf("marking all left %v", a.Values)
	}
	press(m, up, space)
	if a := m.answer(); !slices.Equal(a.Values, []string{"backup"}) {
		t.Fatalf("marking a user after all left %v", a.Values)
	}
	press(m, letter('a'))
	if a := m.answer(); !slices.Equal(a.Values, []string{setup.ValueAll}) {
		t.Fatalf("a left %v", a.Values)
	}
}

func TestMultiChoiceLayout(t *testing.T) {
	m := newQuestion(callers(), plainRenderer(82))
	press(m, down, down, down)
	// User notes form a column; the note of the "all" option follows it.
	want := "\n› ¿Qué usuarios pueden llamar al broker?     espacio marca · a todos · enter sigue\n" +
		"    ◉ agent   uid 1001\n" +
		"    ○ dev     uid 1000  ! puede ser root sin contraseña (grupo docker)\n" +
		"    ○ backup  uid 1002\n" +
		"  ▸ ○ Todos los usuarios de esta máquina  sin protección\n" +
		"  Cada proceso de un usuario marcado podrá listar y descargar tus notificaciones."
	if got := view(m); got != want {
		t.Fatalf("view\n%s\nwant\n%s", got, want)
	}
}

func TestEnterWithNothingMarkedChoosesTheOptionUnderTheCursor(t *testing.T) {
	m := newQuestion(callers(), plainRenderer(82))
	press(m, space, down, down) // unmark agent, stand on backup
	if !press(m, enter) {
		t.Fatal("enter did not answer")
	}
	if a := m.answer(); !slices.Equal(a.Values, []string{"backup"}) {
		t.Fatalf("answer %v", a.Values)
	}
}

func TestConfirm(t *testing.T) {
	cases := []struct {
		name       string
		defaultYes bool
		keys       []tea.KeyPressMsg
		yes        bool
	}{
		{"default no", false, []tea.KeyPressMsg{enter}, false},
		{"default yes", true, []tea.KeyPressMsg{enter}, true},
		{"right to yes", false, []tea.KeyPressMsg{right, enter}, true},
		{"left back to no", false, []tea.KeyPressMsg{right, left, enter}, false},
		{"l to yes", false, []tea.KeyPressMsg{letter('l'), enter}, true},
		{"h to no", true, []tea.KeyPressMsg{letter('h'), enter}, false},
		{"y", false, []tea.KeyPressMsg{letter('y')}, true},
		{"n", true, []tea.KeyPressMsg{letter('n')}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			q := confirm()
			q.DefaultYes = tc.defaultYes
			m := newQuestion(q, plainRenderer(82))
			if !press(m, tc.keys...) {
				t.Fatal("did not answer")
			}
			if m.answer().Yes != tc.yes {
				t.Fatalf("yes %v, want %v", m.answer().Yes, tc.yes)
			}
		})
	}
}

func TestConfirmLayout(t *testing.T) {
	m := newQuestion(confirm(), plainRenderer(82))
	// It closes the warning above it: no blank line, under the warning's
	// text. No comes first and is the default; the labels keep their columns.
	if got, want := view(m), "  ¿Permitir a dev igualmente?  ▸ No   Sí"; got != want {
		t.Fatalf("view %q, want %q", got, want)
	}
	press(m, right)
	if got, want := view(m), "  ¿Permitir a dev igualmente?    No ▸ Sí"; got != want {
		t.Fatalf("on yes %q, want %q", got, want)
	}
	press(m, enter)
	if got, want := view(m), "✓ ¿Permitir a dev igualmente?  Sí"; got != want {
		t.Fatalf("answered %q, want %q", got, want)
	}
}

func TestTextInput(t *testing.T) {
	q := setup.Question{ID: setup.QuestionCertPath, Kind: setup.AskText, Text: "Ruta del .p12:"}
	m := newQuestion(q, plainRenderer(82))
	for _, r := range "/dev/shm/x.p13" {
		press(m, letter(r))
	}
	press(m, backspace, letter('2'))
	if !press(m, enter) {
		t.Fatal("enter did not answer")
	}
	if got := m.answer().Text; got != "/dev/shm/x.p12" {
		t.Fatalf("text %q", got)
	}
	// Collapsed, the prompt is a label: its colon goes (design, "✓ label  answer").
	if got := view(m); got != "✓ Ruta del .p12  /dev/shm/x.p12" {
		t.Fatalf("answered %q", got)
	}
}

func TestAnsweredQuestionsTheEngineShowsLeaveNothing(t *testing.T) {
	approval := setup.Question{ID: setup.QuestionApproval, Kind: setup.AskChoice, Text: "¿Cómo se autoriza?", Default: "agent",
		Options: []setup.Option{{Value: "agent", Label: "Autorización permanente"}, {Value: "human", Label: "Contraseña en cada uso"}}}
	for _, q := range []setup.Question{language(), approval} {
		m := newQuestion(q, plainRenderer(82))
		press(m, enter)
		if got := view(m); got != "" {
			t.Fatalf("%s: answered view %q", q.ID, got)
		}
	}
}

func TestCtrlCStopsAQuestion(t *testing.T) {
	m := newQuestion(language(), plainRenderer(82))
	if press(m, escape) {
		t.Fatal("esc quit: the engine has no step back")
	}
	if !press(m, ctrlC) {
		t.Fatal("ctrl+c did not quit")
	}
	if m.state != stopped {
		t.Fatalf("state %v", m.state)
	}
}

func TestANoteThatDoesNotFitItsRowGoesUnderIt(t *testing.T) {
	const note = "esta solo guarda el certificado; ni root allí puede llevarse la clave"
	q := setup.Question{ID: setup.QuestionLocation, Kind: setup.AskChoice, Text: "¿Dónde quieres usar aeat-cli?",
		Default: "here", Options: []setup.Option{{Value: "here", Label: "En esta máquina"}, {Value: "dedicated", Label: "En otra máquina", Note: note}}}
	for _, width := range []int{120, 82, 40} {
		m := newQuestion(q, plainRenderer(width))
		shown := view(m)
		for _, l := range strings.Split(shown, "\n") {
			if w := len([]rune(l)); w > min(width, textWidth) {
				t.Fatalf("width %d: line of %d: %q", width, w, l)
			}
		}
		if got := strings.Join(strings.Fields(shown), " "); !strings.Contains(got, "En otra máquina "+note) {
			t.Fatalf("width %d: the note is not whole after its label:\n%s", width, shown)
		}
	}
}

func TestAQuestionLongerThanTheScreenWraps(t *testing.T) {
	const text = "¿En qué dirección quieres que aeat-cli llame a este broker?"
	m := newQuestion(setup.Question{ID: setup.QuestionAddress, Kind: setup.AskChoice, Step: "2/5", Text: text,
		Default: "a", Options: []setup.Option{{Value: "a", Label: "192.168.1.40"}}}, plainRenderer(40))
	shown := view(m)
	for _, l := range strings.Split(shown, "\n") {
		if w := len([]rune(l)); w > 40 {
			t.Fatalf("line of %d: %q", w, l)
		}
	}
	if got := strings.Join(strings.Fields(shown), " "); !strings.Contains(got, "2/5 "+text) {
		t.Fatalf("the question is not whole after its step:\n%s", shown)
	}
}

func TestNarrowTerminalsWrapTheExplanation(t *testing.T) {
	q := setup.Question{ID: setup.QuestionComparecer, Kind: setup.AskChoice, Text: "¿Permitir comparecer?", Default: "off",
		Lines:   []string{"Comparecer abre una notificación pendiente. Desde ese momento cuenta como notificada y empiezan a correr los plazos."},
		Options: []setup.Option{{Value: "off", Label: "No"}, {Value: "on", Label: "Sí"}}}
	for _, width := range []int{82, 40} {
		m := newQuestion(q, plainRenderer(width))
		for _, l := range strings.Split(view(m), "\n") {
			if w := len([]rune(l)); w > min(width, textWidth) {
				t.Fatalf("width %d: line of %d: %q", width, w, l)
			}
		}
	}
}
