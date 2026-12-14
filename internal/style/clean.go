package style

import "strings"

// The control characters of Unicode: C0 and DEL, then C1.
const (
	c0Last  = 0x1f
	del     = 0x7f
	c1First = 0x80
	c1Last  = 0x9f
)

// The characters of Unicode that set the direction of text and show
// nothing themselves.
const (
	arabicLetterMark = 0x061c
	leftToRightMark  = 0x200e
	rightToLeftMark  = 0x200f
	embeddingFirst   = 0x202a // embeddings, overrides, and their end
	embeddingLast    = 0x202e
	isolateFirst     = 0x2066 // isolates, and their end
	isolateLast      = 0x2069
)

// Clean makes s safe to show on a terminal. The text of the AEAT (a
// subject, a name, an error message) and of a remote broker goes out as it
// came. This drops each escape sequence with what it carries, and the other
// control characters, so that text cannot move the cursor, clear the
// screen, set a color or rewrite a line. It keeps the new line and the
// tab, which the text for people uses itself. It also drops the characters
// that set the direction of text, so that a row cannot show in another
// order than it has; letters that go from right to left stay. A byte that
// is not UTF-8 goes out as U+FFFD. The JSON output does not pass here: JSON
// escapes the control characters, and an agent gets the text as it came.
func Clean(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t':
			return r
		case r <= c0Last || r == del || (r >= c1First && r <= c1Last):
			return -1
		case setsDirection(r):
			return -1
		}
		return r
	}, stripEscapes(s))
}

// Line is Clean for a field of one line, such as a name or a code: a new
// line or a tab in it becomes a space, so that it cannot start a line of
// its own.
func Line(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return ' '
		}
		return r
	}, Clean(s))
}

// The bytes that end a string sequence (OSC and the like).
const (
	bel = 0x07
	st  = '\\' // after ESC
)

// stripEscapes takes out terminal escape sequences with what they carry (an
// OSC sequence holds a title or a link): CSI up to its final byte, OSC and
// the other strings up to BEL or ESC \, and any other ESC with the byte
// after it.
func stripEscapes(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != escape {
			b.WriteByte(s[i])
			continue
		}
		if i+1 >= len(s) {
			break
		}
		switch s[i+1] {
		case '[':
			j := i + 2
			for j < len(s) && (s[j] < 0x40 || s[j] > 0x7e) {
				j++
			}
			i = j
		case ']', 'P', '_', '^', 'X':
			j := i + 2
			for j < len(s) && s[j] != bel && !(s[j] == escape && j+1 < len(s) && s[j+1] == st) {
				j++
			}
			if j < len(s) && s[j] == escape {
				j++
			}
			i = j
		default:
			i++
		}
	}
	return b.String()
}

// KeepStyles is Clean for a text written with a Style that writes escape
// codes: the escape codes of the toolkit stay, every other control
// character goes. Text from outside is cleaned where it enters a line
// (Clean), so it cannot bring these codes in either.
func KeepStyles(s string) string {
	var b strings.Builder
	for len(s) > 0 {
		if code := codeAt(s); code != "" {
			b.WriteString(code)
			s = s[len(code):]
			continue
		}
		i := strings.IndexByte(s[1:], escape) + 1
		if i == 0 {
			i = len(s)
		}
		b.WriteString(Clean(s[:i]))
		s = s[i:]
	}
	return b.String()
}

func codeAt(s string) string {
	if !strings.HasPrefix(s, sgrPrefix) {
		return ""
	}
	for _, c := range codes {
		if strings.HasPrefix(s, c) {
			return c
		}
	}
	return ""
}

func setsDirection(r rune) bool {
	switch {
	case r == arabicLetterMark, r == leftToRightMark, r == rightToLeftMark:
		return true
	case r >= embeddingFirst && r <= embeddingLast:
		return true
	case r >= isolateFirst && r <= isolateLast:
		return true
	}
	return false
}
