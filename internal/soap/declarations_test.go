package soap

import (
	"bytes"
	"errors"
	"net/url"
	"testing"
	"time"
)

// Fictitious filings, in the shape of consultas.xsd.
var testFilings = []Filing{
	{Year: "2025", Model: "303", Period: "2T", NIF: "00000001R", CSV: "TESTCSV2T0000002", File: "2025303000000000000000002",
		Receipt: "3030000000002", FiledAt: time.Date(2025, 7, 18, 10, 30, 0, 0, Madrid)},
	{Year: "2025", Model: "303", Period: "1T", NIF: "00000001R", CSV: "TESTCSV1T0000001", File: "2025303000000000000000001",
		Receipt: "3030000000001", FiledAt: time.Date(2025, 4, 15, 9, 0, 0, 0, Madrid)},
	{Year: "2025", Model: "303", Period: "1T", NIF: "00000001R", CSV: "TESTCSV1T0000003", Receipt: "3030000000003",
		PreviousReceipt: "3030000000001", FiledAt: time.Date(2025, 5, 2, 12, 0, 0, 0, Madrid)},
}

func TestConsultaExtRequestRoundTrip(t *testing.T) {
	q := DeclarationsQuery{NIF: "00000001R", Name: "español maría", Model: "036", Year: "2025"}
	body, err := EncodeConsultaExt(q)
	if err != nil {
		t.Fatal(err)
	}
	form, err := url.ParseQuery(string(body))
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"PER", "FED", "FEH", "HOD", "HOH"} {
		if v, ok := form[field]; !ok || v[0] != "" {
			t.Errorf("%s = %v, want present and empty", field, v)
		}
	}
	if form.Get("MOD") != "C36" || form.Get("ANR") != "ESPAÑOL MARÍA" {
		t.Errorf("form %v", form)
	}
	got, err := ParseConsultaExtRequest(body)
	if err != nil {
		t.Fatal(err)
	}
	if got != (DeclarationsQuery{NIF: "00000001R", Name: "ESPAÑOL MARÍA", Model: "036", Year: "2025"}) {
		t.Fatalf("got %+v", got)
	}
}

func TestDeclarationsQueryChecks(t *testing.T) {
	good := []DeclarationsQuery{
		{Model: "100", Year: "2012"},
		{Model: "037", Year: "2026", Period: "0A"},
		{Model: "303", Year: "2025", Period: "4T"},
		{Model: "111", Year: "2025", Period: "12"},
	}
	for _, q := range good {
		if err := CheckDeclarationsQuery(q.Model, q.Year, q.Period, 2026); err != nil {
			t.Errorf("%+v: %v", q, err)
		}
	}
	bad := []DeclarationsQuery{
		{Model: "721", Year: "2025"},
		{Model: "C36", Year: "2025"},
		{Model: "100", Year: "2011"},
		{Model: "100", Year: "2027"},
		{Model: "100", Year: "25"},
		{Model: "100", Year: "2025", Period: "5T"},
		{Model: "100", Year: "2025", Period: "13"},
		{Model: "100", Year: "2025", Period: "00"},
		{Model: "100", Year: "2025", Period: "1t"},
	}
	for _, q := range bad {
		var ve *ValidationError
		if err := CheckDeclarationsQuery(q.Model, q.Year, q.Period, 2026); !errors.As(err, &ve) {
			t.Errorf("%+v: err = %v, want a validation error", q, err)
		}
	}
}

func TestDeclarationsFilterTakesEveryModel(t *testing.T) {
	if err := CheckDeclarationsFilter("", "2025", "1T", 2026); err != nil {
		t.Fatalf("no model: %v", err)
	}
	for _, q := range []DeclarationsQuery{{Model: "721", Year: "2025"}, {Year: "2011"}, {Year: "2025", Period: "5T"}} {
		var ve *ValidationError
		if err := CheckDeclarationsFilter(q.Model, q.Year, q.Period, 2026); !errors.As(err, &ve) {
			t.Errorf("%+v: err = %v, want a validation error", q, err)
		}
	}
	if err := CheckDeclarationsQuery("", "2025", "", 2026); err == nil {
		t.Error("a query without a model passed")
	}
	if _, err := EncodeConsultaExt(DeclarationsQuery{NIF: "00000001R", Name: "NOMBRE", Year: "2025"}); err == nil {
		t.Error("a request without a model was built")
	}
}

func TestModelOfReceipt(t *testing.T) {
	cases := map[string]string{
		"3032026000024": "303",
		"0362026000017": "036",
		"1002025000011": "100",
		"5002025000014": "",
		"9992025000010": "",
	}
	for receipt, want := range cases {
		got, ok := ModelOfReceipt(receipt)
		if got != want || ok != (want != "") {
			t.Errorf("%s: %q, %v, want %q", receipt, got, ok, want)
		}
	}
}

func TestConsultaExtResultsSortedByFilingTime(t *testing.T) {
	got, err := ParseConsultaExt(EncodeConsultaExtResponse(testFilings, ""))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"3030000000001", "3030000000003", "3030000000002"}
	if len(got) != len(want) {
		t.Fatalf("got %d filings", len(got))
	}
	for i, f := range got {
		if f.Receipt != want[i] {
			t.Errorf("filing %d: receipt %s, want %s", i, f.Receipt, want[i])
		}
	}
	if got[1].PreviousReceipt != "3030000000001" || got[1].CSV != "TESTCSV1T0000003" || !got[1].FiledAt.Equal(testFilings[2].FiledAt) {
		t.Errorf("filing 1: %+v", got[1])
	}
}

func TestConsultaExtMapsTheModelBack(t *testing.T) {
	f := testFilings[0]
	f.Model = "C36"
	got, err := ParseConsultaExt(EncodeConsultaExtResponse([]Filing{f}, ""))
	if err != nil || got[0].Model != "036" {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestConsultaExtErrors(t *testing.T) {
	none, err := ParseConsultaExt(EncodeConsultaExtResponse(nil, "Usted no ha presentado la declaración solicitada"))
	if err != nil || len(none) != 0 {
		t.Fatalf("no filing: %v, %v", none, err)
	}
	cases := map[string]string{
		"Error en la identificación del NIF.":                              DeclarationsCensusName,
		"Los datos del modelo 721 no están disponibles para esta consulta": DeclarationsModelNotSupported,
		"Servicio no disponible":                                           DeclarationsAEATError,
	}
	for text, code := range cases {
		_, err := ParseConsultaExt(EncodeConsultaExtResponse(nil, text))
		var de *DeclarationsError
		if !errors.As(err, &de) || de.StableCode() != code || de.Text != text {
			t.Errorf("%q: err = %v, want %s", text, err, code)
		}
	}
}

func TestConsultaExtFormatChange(t *testing.T) {
	for _, field := range []string{"periodo", "csv"} {
		body := EncodeConsultaExtResponse(testFilings[:1], "")
		start := bytes.Index(body, []byte("<"+field+">"))
		end := bytes.Index(body, []byte("</"+field+">")) + len("</"+field+">")
		body = append(body[:start:start], body[end:]...)
		_, err := ParseConsultaExt(body)
		var me *MalformedError
		if !errors.As(err, &me) {
			t.Errorf("without %s: err = %v", field, err)
		}
	}
	var me *MalformedError
	if _, err := ParseConsultaExt([]byte("<html>Mantenimiento</html>")); !errors.As(err, &me) {
		t.Errorf("an HTML page: err = %v", err)
	}
}

func TestRedactCSV(t *testing.T) {
	body := RedactCSV(EncodeConsultaExtResponse(testFilings, ""))
	for _, f := range testFilings {
		if bytes.Contains(body, []byte(f.CSV)) {
			t.Fatalf("the CSV %s is still there:\n%s", f.CSV, body)
		}
	}
	if got := bytes.Count(body, []byte("<csv>[redacted]</csv>")); got != len(testFilings) {
		t.Fatalf("%d redacted, want %d", got, len(testFilings))
	}
}

func TestReceiptBody(t *testing.T) {
	pdf := []byte("%PDF-1.4 fictitious")
	if got, err := ParseReceipt(pdf); err != nil || !bytes.Equal(got, pdf) {
		t.Fatalf("a PDF: %v", err)
	}
	if _, err := ParseReceipt([]byte("<html><body>Cotejo de Documentos. El CSV no existe</body></html>")); StableCode(err) != CodeReceiptNotFound {
		t.Fatalf("no such CSV: err = %v", err)
	}
	var me *MalformedError
	if _, err := ParseReceipt([]byte("<html>Error</html>")); !errors.As(err, &me) {
		t.Fatalf("another page: err = %v", err)
	}
}
