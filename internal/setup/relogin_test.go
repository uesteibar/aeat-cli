package setup

import (
	"context"
	"strings"
	"testing"
)

// The group aeat does not reach a session that is already open. Setup
// says so to the person who ran it, when they are a caller.
func TestSetupTellsWhoRanItToStartANewSession(t *testing.T) {
	const prefix = "! Tu sesión abierta aún no tiene el grupo aeat: "
	for _, tc := range []struct {
		name, invoker string
		mac           bool
		want          string // empty: nothing about sessions
	}{
		{"a caller on Linux", userAgent, false, prefix + "cierra sesión y vuelve a entrar."},
		{"a caller on a Mac", userAgent, true, prefix + "abre otra ventana de Terminal."},
		{"someone who is not a caller", userAdmin, false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, deps := newEnv(t), (*env).deps
			if tc.mac {
				e, deps = newMacEnv(t), (*env).macDeps
			}
			e.m.invoker = tc.invoker
			if err := Run(context.Background(), deps(e), e.flags()); err != nil {
				t.Fatalf("%v\n%s", err, e.ui.screen())
			}
			screen := e.ui.screen()
			if tc.want == "" {
				if strings.Contains(screen, "sesión abierta") || strings.Contains(screen, "cierra sesión") {
					t.Fatalf("screen:\n%s", screen)
				}
				return
			}
			if !strings.Contains(screen, tc.want) {
				t.Fatalf("the screen lacks %q:\n%s", tc.want, screen)
			}
		})
	}
}
