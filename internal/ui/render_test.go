package ui

import (
	"strings"
	"testing"

	"github.com/uesteibar/aeat-cli/internal/i18n"
	"github.com/uesteibar/aeat-cli/internal/setup"
)

func show(r renderer, e setup.Event) string { return strip(strings.Join(r.event(e), "\n")) }

func TestACommandAtTheEndOfALineNeverBreaks(t *testing.T) {
	e := setup.Event{Kind: setup.KindLine, Text: "Comparecer: no permitido. Para cambiarlo: sudo aeat config set notifications.comparecer on"}
	got := show(plainRenderer(82), e)
	want := "Comparecer: no permitido. Para cambiarlo:\n  sudo aeat config set notifications.comparecer on"
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

// A choice shows as "label  answer": the gap stays.
func TestTheGapBetweenALabelAndItsAnswerStays(t *testing.T) {
	e := setup.Event{Kind: setup.KindLine, Mark: setup.MarkOK, Text: "Idioma  Español"}
	if got, want := show(plainRenderer(82), e), "✓ Idioma  Español"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestLinesThatFitKeepTheirSpacing(t *testing.T) {
	e := setup.Event{Kind: setup.KindLine, Mark: setup.MarkFailed, Text: "La prueba ha fallado.", Lines: []string{"1  Revisa la red.", "   sigue aquí."}}
	if got, want := show(plainRenderer(82), e), "✗ La prueba ha fallado.\n  1  Revisa la red.\n     sigue aquí."; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// The detail of a check uses the whole terminal; a sentence is prose and
// wraps at the text width.
func TestDetailsUseTheTerminalAndSentencesWrapLikeProse(t *testing.T) {
	data := setup.Event{Kind: setup.KindLine, Mark: setup.MarkOK, Text: "Certificado",
		Detail: "APELLIDO APELLIDO NOMBRE  •••••999R · AC FNMT Usuarios · RSA 2048 · caduca el 30 oct 2028"}
	prose := setup.Event{Kind: setup.KindLine, Mark: setup.MarkWarning,
		Text: "No se sabe si el disco está cifrado (overlay). Si no lo está, alguien con acceso físico puede arrancar otro sistema y descifrar el certificado."}
	if got := show(plainRenderer(120), data); strings.Count(got, "\n") != 0 {
		t.Fatalf("the detail wrapped:\n%s", got)
	}
	want := "! No se sabe si el disco está cifrado (overlay). Si no lo está, alguien con acceso\n" +
		"  físico puede arrancar otro sistema y descifrar el certificado."
	if got := show(plainRenderer(120), prose); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

func TestALongNumberedLineHangsUnderItsText(t *testing.T) {
	e := setup.Event{Kind: setup.KindLine, Mark: setup.MarkFailed, Text: "No se ha podido instalar.",
		Lines: []string{"2  Saca el broker a otro dispositivo: ni root en la máquina de los agentes puede llevarse la clave."}}
	want := "✗ No se ha podido instalar.\n" +
		"  2  Saca el broker a otro dispositivo: ni root en la máquina de los agentes puede\n" +
		"     llevarse la clave."
	if got := show(plainRenderer(82), e); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

func TestTheDetailMovesBelowTheTextWhenItDoesNotFit(t *testing.T) {
	es := i18n.ES.S()
	cases := []struct {
		width int
		want  string
	}{
		{82, "✓ " + es.Reached + "  2 notificaciones pendientes; la primera vence el 17 dic"},
		{60, "✓ " + es.Reached + "\n  2 notificaciones pendientes; la primera vence el 17 dic"},
	}
	for _, tc := range cases {
		if got := show(plainRenderer(tc.width), reached(es, 2)); got != tc.want {
			t.Errorf("width %d:\n%s", tc.width, got)
		}
	}
}

// A hint follows its line when it fits, so the line reads as one fact;
// else it takes a line of its own at the margin, whole.
func TestAHintFollowsItsLineWhenItFits(t *testing.T) {
	e := setup.Event{Kind: setup.KindNote, Text: "Comparecer: no", Hint: "sudo aeat config set notifications.comparecer on"}
	if got, want := show(plainRenderer(82), e), "Comparecer: no  → sudo aeat config set notifications.comparecer on"; got != want {
		t.Errorf("at 82: %q, want %q", got, want)
	}
	if got, want := show(plainRenderer(40), e), "Comparecer: no\n→ sudo aeat config set notifications.comparecer on"; got != want {
		t.Errorf("at 40: %q, want %q", got, want)
	}
}

// The text for the agent copies as is: no border, no indent, no wrapping,
// no escape sequences inside it, at any width.
func TestTheAgentTextCopiesAsIs(t *testing.T) {
	for _, lang := range []i18n.Lang{i18n.ES, i18n.EN} {
		tx := lang.S()
		prompt := setup.AgentText(tx, true)
		text := strings.Join(prompt, "\n")
		e := setup.Event{Kind: setup.KindBox, Text: tx.GiveAgent, Lines: prompt}
		for _, width := range []int{60, 82, 120} {
			r := renderer{p: newPalette(true), width: width}
			got := strip(strings.Join(r.event(e), "\n"))
			want := "\n" + tx.GiveAgent + "\n\n" + text + "\n"
			if got != want {
				t.Errorf("%s at %d:\ngot  %q\nwant %q", lang, width, got, want)
			}
			if !strings.Contains(strings.Join(r.event(e), "\n"), "\n"+text+"\n") {
				t.Errorf("%s at %d: the agent text has escape sequences", lang, width)
			}
		}
	}
}
