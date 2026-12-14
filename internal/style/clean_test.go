package style

import "testing"

func TestClean(t *testing.T) {
	cases := map[string]struct{ in, want string }{
		"plain text stays":            {"Requerimiento de información, 1.250,00 €", "Requerimiento de información, 1.250,00 €"},
		"lines and columns stay":      {"a\tb\nc\n", "a\tb\nc\n"},
		"an escape sequence":          {"a\x1b[2Jb", "ab"},
		"a color of the toolkit":      {"ro\x1b[31mjo", "rojo"},
		"a title change":              {"a\x1b]0;root\x07b", "ab"},
		"a link":                      {"a\x1b]8;;https://x.example\x1b\\b\x1b]8;;\x1b\\c", "abc"},
		"another escape":              {"a\x1bcb\x1b", "ab"},
		"carriage return, backspace":  {"real\rfake\b\b", "realfake"},
		"null and delete":             {"a\x00b\x7fc", "abc"},
		"C1 as characters":            {"a\u009b2Jb\u0085c\u0080d\u009fe", "a2Jbcde"},
		"C1 as bytes that are no UTF": {"a\x9b2Jb", "a�2Jb"},
		"the character after C1":      {"a b", "a b"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := Clean(tc.in); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// A character that sets the direction of text makes a terminal show a row
// in another order than it has. The letters of a script that goes from
// right to left stay, and so do the characters next to each range.
func TestCleanDropsTheDirectionCharacters(t *testing.T) {
	dropped := []rune{
		0x061c,         // Arabic letter mark
		0x200e, 0x200f, // left-to-right and right-to-left mark
		0x202a, 0x202b, 0x202c, 0x202d, 0x202e, // embeddings, overrides, and their end
		0x2066, 0x2067, 0x2068, 0x2069, // isolates, and their end
	}
	for _, r := range dropped {
		if got := Clean("a" + string(r) + "b"); got != "ab" {
			t.Errorf("U+%04X stays: %q", r, got)
		}
	}
	kept := []rune{
		0x061b, 0x061d, 0x200d, 0x2010, 0x2029, 0x202f, 0x2065, 0x206a,
		0x05e9, 0x0633, // a Hebrew and an Arabic letter
	}
	for _, r := range kept {
		in := "a" + string(r) + "b"
		if got := Clean(in); got != in {
			t.Errorf("U+%04X is gone: %q", r, got)
		}
	}
}

// A field of one line, such as a name or a code, stays on its line.
func TestLine(t *testing.T) {
	cases := map[string]struct{ in, want string }{
		"plain text stays":      {"Peña y Muñoz, S.L.", "Peña y Muñoz, S.L."},
		"a new line is a space": {"rojo\n✓ falso", "rojo ✓ falso"},
		"a tab is a space":      {"a\tb", "a b"},
		"an escape sequence":    {"ro\x1b[31mjo\r", "rojo"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := Line(tc.in); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
