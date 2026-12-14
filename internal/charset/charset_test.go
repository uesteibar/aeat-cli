package charset

import "testing"

func TestDecodeReadsTheBytesOfEachCharset(t *testing.T) {
	for _, tc := range []struct {
		label string
		in    string
		want  string
	}{
		{"ISO-8859-15", "Gen\xe9rico MU\xd1OZ \xa4\xa6\xa8\xb4\xb8\xbc\xbd\xbe", "Genérico MUÑOZ €ŠšŽžŒœŸ"},
		{"iso-8859-1", "Gen\xe9rico \xa4\xa6\xbc\x80", "Genérico ¤¦¼\u0080"},
		{"Windows-1252", "Gen\xe9rico \xa4\x80\x93x\x94\x81", "Genérico ¤€“x”\u0081"},
		{"UTF-8", "Genérico", "Genérico"},
		{"", "Genérico", "Genérico"},
		{"koi8-r", "plain", "plain"},
	} {
		got, ok := Decode([]byte(tc.in), tc.label)
		if !ok || string(got) != tc.want {
			t.Errorf("Decode(%q, %q) = %q, %v; want %q", tc.in, tc.label, got, ok, tc.want)
		}
	}
}

func TestDecodeRefusesBytesItCannotRead(t *testing.T) {
	for _, label := range []string{"UTF-8", "", "koi8-r"} {
		if got, ok := Decode([]byte("Gen\xe9rico"), label); ok {
			t.Errorf("Decode with %q = %q, want a refusal", label, got)
		}
	}
}

func TestEncodeIsTheReverseOfDecode(t *testing.T) {
	all := make([]byte, 256)
	for i := range all {
		all[i] = byte(i)
	}
	for _, label := range []string{ISO88591, ISO885915, Windows1252} {
		text, ok := Decode(all, label)
		if !ok {
			t.Fatalf("%s: decode", label)
		}
		back, ok := Encode(string(text), label)
		if !ok || back != string(all) {
			t.Errorf("%s: the round trip changed the bytes", label)
		}
	}
}

func TestEncodeRefusesACharacterTheCharsetHasNot(t *testing.T) {
	for _, tc := range []struct{ label, s string }{
		{ISO885915, "a ¤ b"}, // ISO-8859-15 has the euro sign there
		{ISO88591, "a € b"},
		{Windows1252, "ő"},
		{ISO885915, "bad \xff"},
	} {
		if got, ok := Encode(tc.s, tc.label); ok {
			t.Errorf("Encode(%q, %s) = %q, want a refusal", tc.s, tc.label, got)
		}
	}
	if got, ok := Encode("Muñoz ő", UTF8); !ok || got != "Muñoz ő" {
		t.Errorf("UTF-8 takes every character: %q %v", got, ok)
	}
}
