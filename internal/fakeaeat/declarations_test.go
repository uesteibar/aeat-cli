package fakeaeat

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net/http"
	"testing"

	"github.com/uesteibar/aeat-cli/internal/aeat"
	"github.com/uesteibar/aeat-cli/internal/soap"
)

const holderCensusName = "APELLIDO APELLIDO NOMBRE"

func TestConsultaExtAnswersFromTheScenario(t *testing.T) {
	s, f := start(t)
	cl := clientFor(t, s, f.juan)
	ask := func(q soap.DeclarationsQuery) ([]soap.Filing, error) {
		q.NIF = nifJuan
		if q.Name == "" {
			q.Name = holderCensusName
		}
		return cl.ConsultaExt(context.Background(), q)
	}

	got, err := ask(soap.DeclarationsQuery{Model: "100", Year: "2025"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[1].PreviousReceipt != got[0].Receipt || got[0].CSV == "" {
		t.Fatalf("model 100: %+v", got)
	}
	got, err = ask(soap.DeclarationsQuery{Model: "303", Year: "2026", Period: "2T"})
	if err != nil || len(got) != 1 || got[0].Period != "2T" {
		t.Fatalf("one period: %+v %v", got, err)
	}
	got, err = ask(soap.DeclarationsQuery{Model: "036", Year: "2026"})
	if err != nil || len(got) != 1 || got[0].Model != "036" {
		t.Fatalf("036 as C36: %+v %v", got, err)
	}
	if got, err = ask(soap.DeclarationsQuery{Model: "720", Year: "2025"}); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("no filing: %+v %v", got, err)
	}

	var de *soap.DeclarationsError
	if _, err := ask(soap.DeclarationsQuery{Model: "100", Year: "2025", Name: "APELLIDO NOMBRE"}); !errors.As(err, &de) || de.Code != soap.DeclarationsCensusName {
		t.Fatalf("another name: %v", err)
	}
	if _, err := ask(soap.DeclarationsQuery{Model: "840", Year: "2025"}); !errors.As(err, &de) || de.Code != soap.DeclarationsModelNotSupported {
		t.Fatalf("model 840: %v", err)
	}
	last := s.Calls()[len(s.Calls())-1]
	if last.Operation != soap.ServiceConsultaExt || last.Result != soap.DeclarationsModelNotSupported {
		t.Fatalf("call log: %+v", last)
	}
}

func TestReceiptTakesNoClientCertificate(t *testing.T) {
	s, f := start(t)
	cl := clientFor(t, s, f.juan)
	filings, err := cl.ConsultaExt(context.Background(), soap.DeclarationsQuery{NIF: nifJuan, Name: holderCensusName, Model: "100", Year: "2025"})
	if err != nil {
		t.Fatal(err)
	}
	pdf, err := cl.Receipt(context.Background(), filings[0].CSV)
	if err != nil || !bytes.HasPrefix(pdf, []byte("%PDF")) {
		t.Fatalf("receipt: %v", err)
	}
	if _, err := cl.Receipt(context.Background(), "ZZZZZZZZZZZZZZZZ"); !errors.As(err, new(soap.ReceiptNotFoundError)) {
		t.Fatalf("unknown CSV: %v", err)
	}
	for _, c := range s.Calls() {
		if c.Operation == soap.ServiceReceipt && c.HolderNIF != "" {
			t.Fatalf("the receipt host saw a certificate: %+v", c)
		}
	}

	// The receipt host refuses a client certificate, and the other
	// services refuse a call without one.
	cert := tls.Certificate{Certificate: [][]byte{f.juan.Cert.Raw}, PrivateKey: f.juan.Key}
	withCert := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: f.pki.Pool(), Certificates: []tls.Certificate{cert}}}}
	noCert := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: f.pki.Pool()}}}
	status := func(c *http.Client, method, path string) int {
		req, err := http.NewRequest(method, s.URL()+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		return resp.StatusCode
	}
	receiptPath := aeat.PathReceipt + "?" + soap.ReceiptQuery(filings[0].CSV)
	if got := status(withCert, http.MethodGet, receiptPath); got != http.StatusBadRequest {
		t.Fatalf("receipt with a certificate: HTTP %d", got)
	}
	if got := status(noCert, http.MethodPost, aeat.PathConsulta); got != http.StatusForbidden {
		t.Fatalf("Consulta without a certificate: HTTP %d", got)
	}
}
