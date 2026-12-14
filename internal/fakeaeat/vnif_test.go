package fakeaeat

import (
	"context"
	"errors"
	"testing"

	"github.com/uesteibar/aeat-cli/internal/nif"
	"github.com/uesteibar/aeat-cli/internal/soap"
)

func TestVNifAnswersFromTheCensus(t *testing.T) {
	s, f := start(t)
	cl := clientFor(t, s, f.juan)
	cases := []struct {
		name     string
		nif      string
		person   string
		want     soap.VNifResult
		wantName string
	}{
		{"identified: the answer has the census name", nifMaria, "Prueba Prueba María", soap.VNifIdentified, "PRUEBA PRUEBA MARIA"},
		{"similar: same first surname", nifJuan, "APELLIDO NOMBRE", soap.VNifSimilar, "APELLIDO APELLIDO NOMBRE"},
		{"another name", nifMaria, "OTRA PERSONA", soap.VNifNotIdentified, ""},
		{"outside the census", nifOutside, "APELLIDO NOMBRE", soap.VNifNotIdentified, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := cl.VNif(context.Background(), soap.VNifRequest{NIF: c.nif, Name: c.person})
			if err != nil {
				t.Fatal(err)
			}
			if got.Result != c.want || (c.wantName != "" && got.Name != c.wantName) {
				t.Fatalf("got %+v, want %s %q", got, c.want, c.wantName)
			}
		})
	}
	last := s.Calls()[len(s.Calls())-1]
	if last.Operation != soap.ServiceVNif || last.NIF != nif.Mask(nifOutside) || last.Result != string(soap.VNifNotIdentified) {
		t.Fatalf("call log: %+v", last)
	}
}

func TestVNifInPreproductionIsTheFaultOfTheAEAT(t *testing.T) {
	f := shared(t)
	s, err := Start(Options{PKI: f.pki, Preproduction: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	_, err = clientFor(t, s, f.juan).VNif(context.Background(), soap.VNifRequest{NIF: nifMaria, Name: "PRUEBA PRUEBA MARIA"})
	var fault *soap.Fault
	if !errors.As(err, &fault) || fault.HTTPStatus() != 404 || fault.String != soap.VNifPreproductionFault {
		t.Fatalf("got %v", err)
	}
}
