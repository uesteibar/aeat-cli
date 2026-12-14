package soap

import (
	"errors"
	"testing"
)

func TestVNifRequestRoundTrip(t *testing.T) {
	body, err := EncodeVNif(VNifRequest{NIF: "00000001R", Name: "  español  maría "})
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParseVNifRequest(body)
	if err != nil {
		t.Fatal(err)
	}
	if got.NIF != "00000001R" || got.Name != "ESPAÑOL MARÍA" {
		t.Fatalf("got %+v", got)
	}
}

func TestVNifRequestRefusesBadInput(t *testing.T) {
	for _, r := range []VNifRequest{
		{NIF: "00000001A", Name: "ANA"},          // wrong control letter
		{NIF: "00000001R", Name: ""},             // no name
		{NIF: "00000001R", Name: "ANA <b>X</b>"}, // markup
	} {
		_, err := EncodeVNif(r)
		var ve *ValidationError
		if !errors.As(err, &ve) {
			t.Errorf("EncodeVNif(%+v) = %v, want a validation error", r, err)
		}
	}
}

func TestVNifResults(t *testing.T) {
	cases := []struct {
		resultado string
		name      string
		want      VNifResult
	}{
		{"IDENTIFICADO", "ESPAÑOL MARÍA", VNifIdentified},
		{" Identificado ", "ESPAÑOL MARÍA", VNifIdentified},
		{"NO IDENTIFICADO", "ESPAÑOL MARÍA", VNifNotIdentified},
		{"No identificado", "ESPAÑOL MARÍA", VNifNotIdentified},
		{"NO IDENTIFICADO-SIMILAR", "ESPAÑOL ESPAÑOL MARIA", VNifSimilar},
	}
	for _, c := range cases {
		got, err := ParseVNifResponse(EncodeVNifResponse("00000001R", c.name, c.resultado))
		if err != nil {
			t.Fatalf("%q: %v", c.resultado, err)
		}
		if got.Result != c.want || got.NIF != "00000001R" || got.Name != c.name {
			t.Errorf("%q: got %+v", c.resultado, got)
		}
	}
}

func TestVNifUnexpectedResultKeepsTheText(t *testing.T) {
	_, err := ParseVNifResponse(EncodeVNifResponse("00000001R", "ANA", "IDENTIFICADO-BAJA"))
	var ue *UnexpectedError
	if !errors.As(err, &ue) || ue.Text != "IDENTIFICADO-BAJA" {
		t.Fatalf("err = %v", err)
	}
	// A similar answer must name someone.
	_, err = ParseVNifResponse(EncodeVNifResponse("00000001R", "", "NO IDENTIFICADO-SIMILAR"))
	if !errors.As(err, &ue) {
		t.Fatalf("similar without a name: err = %v", err)
	}
}

func TestVNifPreproductionFault(t *testing.T) {
	_, err := ParseVNifResponse(EncodeFault(FaultServer, VNifPreproductionFault))
	var f *Fault
	if !errors.As(err, &f) || f.HTTPStatus() != 404 {
		t.Fatalf("err = %v", err)
	}
}
