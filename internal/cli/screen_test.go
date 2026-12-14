package cli

import "testing"

func env(vars map[string]string) func(string) string {
	return func(k string) string { return vars[k] }
}

func TestSetupDrawsTheCharmInterfaceOnlyOnATerminalThatCan(t *testing.T) {
	xterm := map[string]string{"TERM": "xterm-256color"}
	cases := []struct {
		name      string
		vars      map[string]string
		terminals bool
		json      bool
		want      bool
	}{
		{"a terminal", xterm, true, false, true},
		{"input or output redirected", xterm, false, false, false},
		{"json", xterm, true, true, false},
		{"dumb terminal", map[string]string{"TERM": "dumb"}, true, false, false},
		{"no TERM", nil, true, false, false},
		{"forced lines", map[string]string{"TERM": "xterm", "AEAT_UI": "line"}, true, false, false},
		{"NO_COLOR keeps the interface, still", map[string]string{"TERM": "xterm", "NO_COLOR": "1"}, true, false, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := charm(env(c.vars), c.terminals, c.json); got != c.want {
				t.Fatalf("charm = %v, want %v", got, c.want)
			}
		})
	}
}

func TestMotionAndColorFollowTheEnvironment(t *testing.T) {
	cases := []struct {
		name          string
		vars          map[string]string
		motion, color bool
	}{
		{"default", nil, true, true},
		{"no animation", map[string]string{"AEAT_NO_ANIMATION": "1"}, false, true},
		{"no color", map[string]string{"NO_COLOR": "1"}, false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m, col := motionAndColor(env(c.vars))
			if m != c.motion || col != c.color {
				t.Fatalf("motion, color = %v, %v; want %v, %v", m, col, c.motion, c.color)
			}
		})
	}
}
