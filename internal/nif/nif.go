// Package nif masks and checks Spanish tax identifiers (NIF, NIE, CIF).
// Text output and logs never show a full NIF: they show Mask(nif).
package nif

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

const maskPrefix = "•••••"

// Mask hides all but the last four characters: "•••••999R".
func Mask(s string) string {
	if len(s) < 4 || !ascii(s) {
		return maskPrefix
	}
	return maskPrefix + s[len(s)-4:]
}

// Valid reports whether s has the shape of a NIF: nine characters, upper-case
// ASCII letters and digits, with digits in positions 2 to 8. The AEAT checks
// the control character itself; this check only keeps the input closed.
func Valid(s string) bool {
	if len(s) != 9 {
		return false
	}
	for i := 0; i < 9; i++ {
		c := s[i]
		digit := c >= '0' && c <= '9'
		upper := c >= 'A' && c <= 'Z'
		if i >= 1 && i <= 7 {
			if !digit {
				return false
			}
		} else if !digit && !upper {
			return false
		}
	}
	return true
}

const (
	dniLetters   = "TRWAGMYFPDXBNJZSQVHLCKE"
	cifLetters   = "JABCDEFGHI"
	niePrefixes  = "XYZ"
	klmPrefixes  = "KLM"
	cifPrefixes  = "ABCDEFGHJNPQRSUVW"
	cifLetterOrg = "NPQRSW" // these always end in a letter
	cifDigitOrg  = "ABEH"   // these always end in a digit
)

// Check reports whether s is a NIF, NIE or CIF with a correct control
// character.
func Check(s string) bool {
	if !Valid(s) {
		return false
	}
	first, last := s[0], s[8]
	switch {
	case first >= '0' && first <= '9':
		return last == ControlLetter(atoi(s[:8]))
	case strings.IndexByte(niePrefixes, first) >= 0:
		return last == ControlLetter(strings.IndexByte(niePrefixes, first)*10_000_000+atoi(s[1:8]))
	case strings.IndexByte(klmPrefixes, first) >= 0:
		return last == ControlLetter(atoi(s[1:8]))
	case strings.IndexByte(cifPrefixes, first) >= 0:
		return cifControlOK(first, s[1:8], last)
	}
	return false
}

func cifControlOK(org byte, digits string, last byte) bool {
	sum := 0
	for i := 0; i < len(digits); i++ {
		d := int(digits[i] - '0')
		if i%2 == 0 {
			d *= 2
			d = d/10 + d%10
		}
		sum += d
	}
	control := (10 - sum%10) % 10
	asDigit := last == byte('0'+control)
	asLetter := last == cifLetters[control]
	switch {
	case strings.IndexByte(cifLetterOrg, org) >= 0:
		return asLetter
	case strings.IndexByte(cifDigitOrg, org) >= 0:
		return asDigit
	}
	return asDigit || asLetter
}

// MaxNameLength is the longest name or company name, in characters.
const MaxNameLength = 120

// nameMarks are the characters of a name besides letters, digits and spaces.
const nameMarks = ".,'-&ºª"

// Name checks a person's or company's name as the AEAT services take it:
// 1 to MaxNameLength characters after trimming, letters, digits, spaces and
// the marks .,'-&ºª only. It returns the name in capitals, with single
// spaces.
func Name(s string) (string, bool) {
	for _, r := range s {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != ' ' && !strings.ContainsRune(nameMarks, r) {
			return "", false
		}
	}
	s = strings.Join(strings.Fields(s), " ")
	if s == "" || utf8.RuneCountInString(s) > MaxNameLength {
		return "", false
	}
	return strings.ToUpper(s), true
}

// atoi reads ASCII digits; Valid has checked them.
func atoi(s string) int {
	n := 0
	for i := 0; i < len(s); i++ {
		n = n*10 + int(s[i]-'0')
	}
	return n
}

// ControlLetter returns the control letter of a DNI number.
func ControlLetter(n int) byte {
	return dniLetters[n%23]
}

func ascii(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}
