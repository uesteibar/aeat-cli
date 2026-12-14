package aeat

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/uesteibar/aeat-cli/internal/fakeaeat/testpki"
	"github.com/uesteibar/aeat-cli/internal/soap"
)

const testCSV = "TESTCSV0000000001"

var testFiling = soap.Filing{Year: "2025", Model: "100", Period: "0A", NIF: holderNIF, CSV: testCSV,
	File: "2025100000000000000000001", Receipt: "1000000000001", FiledAt: time.Date(2026, 5, 4, 10, 0, 0, 0, soap.Madrid)}

func tracedDevClient(t *testing.T, endpoint string, seen *[]Exchange) *Client {
	t.Helper()
	c := clients[testpki.RSA]
	cl, err := New(Config{Environment: Dev, Endpoint: endpoint, RootCAs: testPKI(t).Pool(), Chain: c.Chain(), Signer: c.Key,
		Trace: func(e Exchange) { *seen = append(*seen, e) }})
	if err != nil {
		t.Fatal(err)
	}
	return cl
}

func TestConsultaExtPostsAFormOverMutualTLS(t *testing.T) {
	var form url.Values
	var path, contentType, holder string
	s := server(t, func(w http.ResponseWriter, r *http.Request) {
		path, contentType, holder = r.URL.Path, r.Header.Get("Content-Type"), holderOf(r)
		body, _ := io.ReadAll(r.Body)
		form, _ = url.ParseQuery(string(body))
		w.Write(soap.EncodeConsultaExtResponse([]soap.Filing{testFiling}, ""))
	})
	var seen []Exchange
	cl := tracedDevClient(t, s.URL, &seen)
	got, err := cl.ConsultaExt(context.Background(), soap.DeclarationsQuery{NIF: holderNIF, Name: "Español Juan", Model: "100", Year: "2025"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Receipt != testFiling.Receipt || got[0].CSV != testCSV {
		t.Fatalf("filings %+v", got)
	}
	if path != PathConsultaExt || contentType != soap.FormContentType || holder != holderNIF {
		t.Fatalf("request %s %q, holder seen %v", path, contentType, holder == holderNIF)
	}
	if form.Get("NIF") != holderNIF || form.Get("ANR") != "ESPAÑOL JUAN" || form.Get("MOD") != "100" || form.Get("EJF") != "2025" {
		t.Fatalf("form %v", form)
	}
	if len(seen) != 1 || strings.Contains(string(seen[0].Response), testCSV) || !strings.Contains(string(seen[0].Response), testFiling.Receipt) {
		t.Fatalf("trace response %q", seen[0].Response)
	}
}

func TestConsultaExtCertificateRefusedRedirect(t *testing.T) {
	s := server(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/static_files/common/internet/errores/erro40.html", http.StatusFound)
	})
	_, err := devClient(t, s.URL, testpki.RSA).ConsultaExt(context.Background(), soap.DeclarationsQuery{NIF: holderNIF, Name: "JUAN", Model: "100", Year: "2025"})
	if !errors.Is(err, ErrCertificateRefused) || soap.StableCode(err) != CodeCertificateRefused {
		t.Fatalf("got %v", err)
	}
}

func TestVNifOverMutualTLS(t *testing.T) {
	var path, action, holder string
	s := server(t, func(w http.ResponseWriter, r *http.Request) {
		path, action, holder = r.URL.Path, r.Header.Get("SOAPAction"), holderOf(r)
		body, _ := io.ReadAll(r.Body)
		req, err := soap.ParseVNifRequest(body)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Write(soap.EncodeVNifResponse(req.NIF, "ESPAÑOL ESPAÑOL JUAN", "NO IDENTIFICADO-SIMILAR"))
	})
	got, err := devClient(t, s.URL, testpki.RSA).VNif(context.Background(), soap.VNifRequest{NIF: "00000002W", Name: "español juan"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Result != soap.VNifSimilar || got.Name != "ESPAÑOL ESPAÑOL JUAN" {
		t.Fatalf("got %+v", got)
	}
	if path != PathVNif || action != `""` || holder != holderNIF {
		t.Fatalf("request %s %q", path, action)
	}
}

// receiptServer answers like the receipt host: it asks for no client
// certificate and records whether one came.
func receiptServer(t *testing.T, h func(w http.ResponseWriter, r *http.Request)) (endpoint string, certSent *bool) {
	sent := false
	s := server(t, func(w http.ResponseWriter, r *http.Request) {
		sent = sent || len(r.TLS.PeerCertificates) > 0
		h(w, r)
	}, func(c *tls.Config) { c.ClientAuth = tls.RequestClientCert })
	return s.URL, &sent
}

func TestReceiptWithoutClientCertificate(t *testing.T) {
	var path, query string
	endpoint, certSent := receiptServer(t, func(w http.ResponseWriter, r *http.Request) {
		path, query = r.URL.Path, r.URL.RawQuery
		if r.URL.Query().Get("CSV") == testCSV {
			w.Write([]byte("%PDF-1.4 JUSTIFICANTE DE PRUEBA"))
			return
		}
		w.Write([]byte("<html><body>CSV " + r.URL.Query().Get("CSV") + ". El CSV no existe</body></html>"))
	})
	var seen []Exchange
	cl := tracedDevClient(t, endpoint, &seen)
	pdf, err := cl.Receipt(context.Background(), testCSV)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(pdf), "%PDF") || *certSent {
		t.Fatalf("pdf %q, certificate sent %v", pdf, *certSent)
	}
	if path != PathReceipt || query != "COMPLETA=SI&ORIGEN=D&CSV="+testCSV {
		t.Fatalf("request %s?%s", path, query)
	}
	const other = "TESTCSV0000000002"
	if _, err := cl.Receipt(context.Background(), other); soap.StableCode(err) != soap.CodeReceiptNotFound {
		t.Fatalf("unknown CSV: %v", err)
	}
	for _, e := range seen {
		for _, csv := range []string{testCSV, other} {
			if strings.Contains(e.URL+string(e.Request)+string(e.Response), csv) {
				t.Fatalf("the trace holds the CSV: %+v", e)
			}
		}
	}
}

func TestReceiptErrorsHideTheCSV(t *testing.T) {
	endpoint, _ := receiptServer(t, func(w http.ResponseWriter, r *http.Request) {})
	var seen []Exchange
	cl := tracedDevClient(t, endpoint, &seen)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := cl.Receipt(ctx, testCSV)
	if err == nil || strings.Contains(err.Error(), testCSV) || soap.StableCode(err) != CodeNetwork {
		t.Fatalf("got %v", err)
	}
	if len(seen) != 1 || strings.Contains(seen[0].Err.Error(), testCSV) {
		t.Fatalf("trace %+v", seen)
	}
}

func TestReceiptIsNotCalledInPreproduction(t *testing.T) {
	called := false
	endpoint, _ := receiptServer(t, func(w http.ResponseWriter, r *http.Request) { called = true })
	c := clients[testpki.RSA]
	cl, err := New(Config{Environment: Preproduction, Chain: c.Chain(), Signer: c.Key,
		TestTarget: &TestTarget{Endpoint: endpoint, RootCAs: testPKI(t).Pool()}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.Receipt(context.Background(), testCSV); !errors.Is(err, ErrNotInPreproduction) || called {
		t.Fatalf("got %v, called %v", err, called)
	}
}

func TestDeclarationURLs(t *testing.T) {
	testPKI(t)
	c := clients[testpki.RSA]
	cl, err := New(Config{Environment: Production, Chain: c.Chain(), Signer: c.Key})
	if err != nil {
		t.Fatal(err)
	}
	for s, want := range map[soap.Service]string{
		soap.ServiceConsultaExt: "https://www1.agenciatributaria.gob.es/wlpl/SCEJ-MANT/ConsultaExt",
		soap.ServiceVNif:        "https://www1.agenciatributaria.gob.es/wlpl/BURT-JDIT/ws/VNifV2SOAP",
		soap.ServiceReceipt:     "https://www2.agenciatributaria.gob.es/wlpl/inwinvoc/es.aeat.dit.adu.eeca.catalogo.VisualizaSc",
	} {
		if got := cl.URL(s); got != want {
			t.Errorf("%s: %s", s, got)
		}
	}
}
