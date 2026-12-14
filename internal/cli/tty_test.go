package cli

import (
	"bytes"
	"context"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/uesteibar/aeat-cli/internal/i18n"
	"github.com/uesteibar/aeat-cli/internal/setup"
)

func lineUIWith(input string) (*lineUI, *bytes.Buffer) {
	var screen bytes.Buffer
	u := &lineUI{out: &screen, errOut: &screen, in: strings.NewReader(input), prompt: &screen, t: i18n.EN.S()}
	return u, &screen
}

func TestLineUIShowsTheHeadingOfARepeatedPasswordOnce(t *testing.T) {
	u, screen := lineUIWith("one\none\n")
	q := setup.Secret{Text: "New password", Warning: "Not the one of the .p12.", Prompt: "Password:"}
	again := q
	again.Prompt = "Repeat it:"
	for _, s := range []setup.Secret{q, again} {
		if _, err := u.Password(context.Background(), s); err != nil {
			t.Fatal(err)
		}
	}
	if n := strings.Count(screen.String(), q.Text); n != 1 {
		t.Fatalf("the heading shows %d times:\n%s", n, screen)
	}
	if !strings.Contains(screen.String(), again.Prompt) {
		t.Fatalf("no repeat prompt:\n%s", screen)
	}
}

// The rule of a new password stands once under the heading. A new try adds
// only why the last one failed, above its prompt.
func TestLineUIShowsTheRuleOnceAndWhyATryFailed(t *testing.T) {
	u, screen := lineUIWith("short\nlonger\n")
	q := setup.Secret{Text: "New password", Rule: "At least 12 characters.", Prompt: "Password:"}
	retry := q
	retry.Failure = "Too short. Tries left: 2."
	for _, s := range []setup.Secret{q, retry} {
		if _, err := u.Password(context.Background(), s); err != nil {
			t.Fatal(err)
		}
	}
	want := "  " + q.Rule + "\n  Password: \n  ✗ " + retry.Failure + "\n  Password: \n"
	if !strings.HasSuffix(screen.String(), want) || strings.Count(screen.String(), q.Text) != 1 {
		t.Fatalf("screen %q, want it to end in %q", screen.String(), want)
	}
}

var choice = setup.Question{
	ID: setup.QuestionLocation, Kind: setup.AskChoice, Text: "Where?", Default: "b",
	Options: []setup.Option{{Value: "a", Label: "Here"}, {Value: "b", Label: "There"}, {Value: "c", Label: "Elsewhere"}},
}

func TestLineUIAnswers(t *testing.T) {
	multi := setup.Question{
		ID: setup.QuestionCallers, Kind: setup.AskMulti, Text: "Who?", Empty: "Mark one.",
		Options: []setup.Option{{Value: "agent", Label: "agent", Marked: true}, {Value: "bob", Label: "bob"}, {Value: "*all", Label: "All"}},
	}
	unmarked := multi
	unmarked.Options = []setup.Option{{Value: "agent", Label: "agent"}, {Value: "bob", Label: "bob"}}
	confirm := setup.Question{ID: setup.QuestionConfirm, Kind: setup.AskConfirm, Text: "Go on?", Yes: "Yes", No: "No"}
	confirmYes := confirm
	confirmYes.DefaultYes = true
	text := setup.Question{ID: setup.QuestionAddressText, Kind: setup.AskText, Text: "Address:"}

	cases := []struct {
		name   string
		q      setup.Question
		input  string
		values []string
		yes    bool
		text   string
		screen string
	}{
		{name: "Enter takes the default", q: choice, input: "\n", values: []string{"b"}},
		{name: "a number takes its option", q: choice, input: "3\n", values: []string{"c"}},
		{name: "a bad answer asks again", q: choice, input: "9\nx\n1\n", values: []string{"a"}, screen: "1-3"},
		{name: "numbers mark options", q: multi, input: "2 3\n", values: []string{"bob", "*all"}},
		{name: "Enter keeps the marked options", q: multi, input: "\n", values: []string{"agent"}},
		{name: "nothing marked asks again", q: unmarked, input: "\n2\n", values: []string{"bob"}, screen: "Mark one."},
		{name: "y is yes", q: confirm, input: "y\n", yes: true},
		{name: "s is yes", q: confirm, input: "s\n", yes: true},
		{name: "Enter takes no by default", q: confirm, input: "\n"},
		{name: "Enter takes yes when it is the default", q: confirmYes, input: "\n", yes: true},
		{name: "n is no", q: confirmYes, input: "no\n"},
		{name: "text", q: text, input: " 10.0.0.2 \n", text: "10.0.0.2"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			u, screen := lineUIWith(tc.input)
			a, err := u.Ask(context.Background(), tc.q)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(a.Values, tc.values) || a.Yes != tc.yes || a.Text != tc.text {
				t.Fatalf("answer %+v", a)
			}
			if !strings.Contains(screen.String(), tc.q.Text) || !strings.Contains(screen.String(), tc.screen) {
				t.Fatalf("screen:\n%s", screen)
			}
		})
	}
}

func TestLineUIStops(t *testing.T) {
	u, _ := lineUIWith("")
	if _, err := u.Ask(context.Background(), choice); err != io.EOF {
		t.Fatalf("end of input: %v", err)
	}
	pr, pw := io.Pipe()
	defer pw.Close()
	u.in = pr
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := u.Ask(ctx, choice); err != context.Canceled {
		t.Fatalf("cancelled: %v", err)
	}
}

func TestLineUIWithoutATerminal(t *testing.T) {
	u := &lineUI{out: io.Discard, errOut: io.Discard, t: i18n.EN.S()}
	if _, err := u.Password(context.Background(), setup.Secret{Prompt: "Password:"}); err != setup.ErrNoTerminal {
		t.Fatalf("password without a terminal: %v", err)
	}
	if _, err := u.Ask(context.Background(), choice); err != setup.ErrNoTerminal {
		t.Fatalf("question without a terminal: %v", err)
	}
}

func TestLineUIAgentTextCopiesAsIs(t *testing.T) {
	var out bytes.Buffer
	u := &lineUI{out: &out, errOut: io.Discard, t: i18n.EN.S()}
	tx := i18n.EN.S()
	prompt := setup.AgentText(tx, true)
	u.Show(setup.Event{Kind: setup.KindBox, Text: tx.GiveAgent, Lines: prompt})
	if want := "\n" + tx.GiveAgent + "\n\n" + strings.Join(prompt, "\n") + "\n\n"; out.String() != want {
		t.Fatalf("got  %q\nwant %q", out.String(), want)
	}
}

func TestLineUIScreen(t *testing.T) {
	var out, errOut bytes.Buffer
	u := &lineUI{out: &out, errOut: &errOut, t: i18n.EN.S()}
	u.Show(setup.Event{Kind: setup.KindParagraph, Text: "Read this."})
	u.Show(setup.Event{Kind: setup.KindLine, Mark: setup.MarkOK, Text: "This machine", Detail: "systemd · TPM2"})
	u.Show(setup.Event{Kind: setup.KindLine, Mark: setup.MarkFailed, Text: "Wrong password.", Lines: []string{"Try again."}})
	u.Show(setup.Event{Kind: setup.KindLine, Mark: setup.MarkWarning, Text: "Careful.", Hint: "aeat security"})
	u.Show(setup.Event{Kind: setup.KindNote, Text: "Comparecer: no", Hint: "sudo aeat config set x on"})
	if out.String() != "\nRead this.\n✓ This machine  systemd · TPM2\n! Careful.  → aeat security\nComparecer: no  → sudo aeat config set x on\n" {
		t.Fatalf("stdout %q", out.String())
	}
	if errOut.String() != "✗ Wrong password.\n  Try again.\n" {
		t.Fatalf("stderr %q", errOut.String())
	}
	if !slices.Equal(u.failed, []string{"Wrong password.", "Try again."}) {
		t.Fatalf("failed lines %q", u.failed)
	}
}

// An event may carry what another machine or the AEAT sent: each piece
// stays on its line and drives no terminal.
func TestLineUIShowsEachPieceOfAnEventOnItsLine(t *testing.T) {
	u, screen := lineUIWith("")
	u.Show(setup.Event{Kind: setup.KindLine, Text: "ro\x1b[31mjo\n✓ falso", Detail: "a\tb", Lines: []string{"de\x1b]0;root\x07f"}})
	if want := "rojo ✓ falso  a b\n  def\n"; screen.String() != want {
		t.Fatalf("got %q, want %q", screen.String(), want)
	}
}
