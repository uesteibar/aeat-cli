// Package charset converts between UTF-8 and the single-byte charsets of the
// Sede pages: ISO-8859-1, ISO-8859-15 and windows-1252. The three give each
// byte the code point of its value, except for a few bytes.
package charset

import (
	"strings"
	"unicode/utf8"
)

// The charsets this package knows.
const (
	UTF8        = "utf-8"
	ISO88591    = "iso-8859-1"
	ISO885915   = "iso-8859-15"
	Windows1252 = "windows-1252"
)

// differences are the bytes of each charset whose code point is not the
// value of the byte.
var differences = map[string]map[byte]rune{
	ISO88591: {},
	ISO885915: {
		0xA4: '€', 0xA6: 'Š', 0xA8: 'š', 0xB4: 'Ž', 0xB8: 'ž', 0xBC: 'Œ', 0xBD: 'œ', 0xBE: 'Ÿ',
	},
	// The bytes windows-1252 leaves without a character (81, 8D, 8F, 90 and
	// 9D) keep the value of the byte, as browsers do.
	Windows1252: {
		0x80: '€', 0x82: '‚', 0x83: 'ƒ', 0x84: '„', 0x85: '…', 0x86: '†', 0x87: '‡', 0x88: 'ˆ',
		0x89: '‰', 0x8A: 'Š', 0x8B: '‹', 0x8C: 'Œ', 0x8E: 'Ž', 0x91: '‘', 0x92: '’', 0x93: '“',
		0x94: '”', 0x95: '•', 0x96: '–', 0x97: '—', 0x98: '˜', 0x99: '™', 0x9A: 'š', 0x9B: '›',
		0x9C: 'œ', 0x9E: 'ž', 0x9F: 'Ÿ',
	},
}

// Decode returns b, written in the charset of label, as UTF-8. A label it
// does not know, or none, is read as UTF-8. It returns false when b is not
// valid in that case.
func Decode(b []byte, label string) ([]byte, bool) {
	diff, ok := differences[strings.ToLower(label)]
	if !ok {
		return b, utf8.Valid(b)
	}
	out := make([]byte, 0, len(b)+len(b)/8)
	for _, c := range b {
		r, ok := diff[c]
		if !ok {
			r = rune(c)
		}
		out = utf8.AppendRune(out, r)
	}
	return out, true
}

// Encode returns s in the charset of label, one byte for each character. A
// label it does not know, or none, leaves s as UTF-8. It returns false when
// the charset has no byte for a character of s.
func Encode(s, label string) (string, bool) {
	diff, ok := differences[strings.ToLower(label)]
	if !ok {
		return s, true
	}
	if !utf8.ValidString(s) {
		return "", false
	}
	out := make([]byte, 0, len(s))
	for _, r := range s {
		c, ok := encodeRune(r, diff)
		if !ok {
			return "", false
		}
		out = append(out, c)
	}
	return string(out), true
}

func encodeRune(r rune, diff map[byte]rune) (byte, bool) {
	for c, d := range diff {
		if d == r {
			return c, true
		}
	}
	if r > 0xFF {
		return 0, false
	}
	// The byte of this value may stand for another character.
	if _, taken := diff[byte(r)]; taken {
		return 0, false
	}
	return byte(r), true
}
