package nif

import "testing"

func TestMaskKeepsOnlyTheLastFourCharacters(t *testing.T) {
	cases := map[string]string{
		"00000001R": "•••••001R",
		"X0000001R": "•••••001R",
		"B0000000J": "•••••000J",
		"abc":       "•••••",
		"":          "•••••",
	}
	for in, want := range cases {
		if got := Mask(in); got != want {
			t.Errorf("Mask(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestValidFormat(t *testing.T) {
	valid := []string{"00000001R", "X0000001R", "B0000000J", "Q0000000A", "K0000001R"}
	invalid := []string{"", "0000001R", "000000001R", "00000001r", "0000000-R", "00000001R ", "<0000001R", "ÑÑÑÑÑÑÑÑÑ"}
	for _, s := range valid {
		if !Valid(s) {
			t.Errorf("Valid(%q) = false", s)
		}
	}
	for _, s := range invalid {
		if Valid(s) {
			t.Errorf("Valid(%q) = true", s)
		}
	}
}

func TestCheckControlCharacter(t *testing.T) {
	// Fictitious identifiers with a correct or a wrong control character.
	valid := []string{
		"00000001R", "00000002W", "12345678Z", // DNI
		"K0000001R", "L0000001R", "M0000001R", // K, L, M: DNI rule on the 7 digits
		"X0000001R", "Y0000000Z", "Z0000000M", // NIE: X, Y, Z stand for 0, 1, 2
		"B00000000", "A58818501", "Q2826000H", "P0000000J", "G00000000", "G0000000J", // CIF
	}
	invalid := []string{
		"00000001A", "X0000001A", "K0000001A",
		"B0000000J", "A5881850J", "Q28260008", "P00000000", "G00000001",
		"I0000001R", "0000001R", "00000001r", "",
	}
	for _, s := range valid {
		if !Check(s) {
			t.Errorf("Check(%q) = false", s)
		}
	}
	for _, s := range invalid {
		if Check(s) {
			t.Errorf("Check(%q) = true", s)
		}
	}
}

func TestNameIsCheckedAndInCapitals(t *testing.T) {
	ok := map[string]string{
		"  español  español  maría ": "ESPAÑOL ESPAÑOL MARÍA",
		"O'Brien-Smith, Ana":         "O'BRIEN-SMITH, ANA",
		"Ejemplo & Cía. S.L.":        "EJEMPLO & CÍA. S.L.",
		"Calle 1º 2ª":                "CALLE 1º 2ª",
		"A":                          "A",
	}
	for in, want := range ok {
		got, valid := Name(in)
		if !valid || got != want {
			t.Errorf("Name(%q) = %q, %v; want %q", in, got, valid, want)
		}
	}
	long := make([]byte, 121)
	for i := range long {
		long[i] = 'A'
	}
	for _, in := range []string{"", "   ", `ANA "X"`, "ANA\nX", "ANA <X>", "ANA;X", "ANA/X", string(long)} {
		if got, valid := Name(in); valid {
			t.Errorf("Name(%q) = %q, valid", in, got)
		}
	}
}

func TestDNIControlLetter(t *testing.T) {
	if got := ControlLetter(1); got != 'R' {
		t.Fatalf("ControlLetter(1) = %c", got)
	}
	if got := ControlLetter(2); got != 'W' {
		t.Fatalf("ControlLetter(2) = %c", got)
	}
}
