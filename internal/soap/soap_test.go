package soap

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func madrid(t *testing.T, s string) time.Time {
	t.Helper()
	ts, err := time.ParseInLocation("2006-01-02T15:04:05", s, Madrid)
	if err != nil {
		t.Fatal(err)
	}
	return ts
}

// --- Consulta ---------------------------------------------------------------

func validConsulta() ConsultaRequest {
	return ConsultaRequest{
		NIF:       "00000001R",
		TipoEnvio: TipoTodos,
		Estado:    EstadoTodos,
		From:      Date{2023, time.January, 2},
		To:        Date{2023, time.January, 4},
	}
}

func TestEncodeConsultaRoundTripsThroughTheServerParser(t *testing.T) {
	req := validConsulta()
	req.ClavePaginacion = "1"
	body, err := EncodeConsulta(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := ParseConsultaRequest(body)
	if err != nil {
		t.Fatal(err)
	}
	want := RawConsultaRequest{Version: ConsultaVersion, Nif: "00000001R", TipoEnvio: "T", Estado: "T", FechaInicio: "02-01-2023", FechaFin: "04-01-2023", ClavePaginacion: "1"}
	if raw != want {
		t.Fatalf("got %+v, want %+v", raw, want)
	}
}

func TestEncodeConsultaFirstPageSendsKeyZero(t *testing.T) {
	body, err := EncodeConsulta(validConsulta())
	if err != nil {
		t.Fatal(err)
	}
	raw, err := ParseConsultaRequest(body)
	if err != nil {
		t.Fatal(err)
	}
	if raw.ClavePaginacion != FirstPageKey {
		t.Fatalf("first page key %q", raw.ClavePaginacion)
	}
}

func TestEncodeConsultaRejectsInvalidInput(t *testing.T) {
	cases := map[string]func(*ConsultaRequest){
		"bad nif":            func(r *ConsultaRequest) { r.NIF = "1234" },
		"nif with markup":    func(r *ConsultaRequest) { r.NIF = "0000<0001" },
		"bad tipo":           func(r *ConsultaRequest) { r.TipoEnvio = "X" },
		"empty tipo":         func(r *ConsultaRequest) { r.TipoEnvio = "" },
		"bad estado":         func(r *ConsultaRequest) { r.Estado = "Z" },
		"bad from":           func(r *ConsultaRequest) { r.From = Date{2023, time.February, 30} },
		"zero to":            func(r *ConsultaRequest) { r.To = Date{} },
		"to before from":     func(r *ConsultaRequest) { r.From, r.To = r.To, r.From },
		"range over 90 days": func(r *ConsultaRequest) { r.To = Date{2023, time.April, 3} },
		"key with space":     func(r *ConsultaRequest) { r.ClavePaginacion = "a b" },
		"key too long":       func(r *ConsultaRequest) { r.ClavePaginacion = strings.Repeat("1", 257) },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			r := validConsulta()
			mutate(&r)
			_, err := EncodeConsulta(r)
			var ve *ValidationError
			if !errors.As(err, &ve) {
				t.Fatalf("got %v, want a ValidationError", err)
			}
			if StableCode(err) != CodeInvalidRequest {
				t.Fatalf("stable code %q", StableCode(err))
			}
		})
	}
}

// TestConsultaRangeFollowsThePreproductionEvidence checks the 90-day range
// limit of AEAT Consulta (docs/aeat-contract.md): at most 90 days between
// FechaInicio and FechaFin, whatever the calendar months.
func TestConsultaRangeFollowsThePreproductionEvidence(t *testing.T) {
	cases := []struct {
		from, to string
		accepted bool
	}{
		{"11-09-2026", "11-12-2026", false},
		{"12-09-2026", "11-12-2026", true},
		{"31-12-2025", "31-03-2026", true},
		{"01-01-2026", "31-03-2026", true},
		{"01-03-2026", "31-05-2026", false},
		{"28-02-2026", "31-05-2026", false},
		{"31-08-2026", "30-11-2026", false},
		{"01-09-2026", "30-11-2026", true},
		{"05-03-2023", "05-03-2023", true},
	}
	for _, c := range cases {
		r := validConsulta()
		var err error
		if r.From, err = ParseDate(c.from); err != nil {
			t.Fatal(err)
		}
		if r.To, err = ParseDate(c.to); err != nil {
			t.Fatal(err)
		}
		_, err = EncodeConsulta(r)
		if got := err == nil; got != c.accepted {
			t.Errorf("%s to %s: accepted %v, want %v (err %v)", c.from, c.to, got, c.accepted, err)
		}
	}
}

func TestAddDays(t *testing.T) {
	cases := []struct {
		d    Date
		n    int
		want Date
	}{
		{Date{2026, time.December, 11}, -MaxRangeDays, Date{2026, time.September, 12}},
		{Date{2026, time.March, 31}, -MaxRangeDays, Date{2025, time.December, 31}},
		{Date{2028, time.February, 28}, 1, Date{2028, time.February, 29}},
	}
	for _, c := range cases {
		if got := c.d.AddDays(c.n); got != c.want {
			t.Errorf("%v + %d: got %v, want %v", c.d, c.n, got, c.want)
		}
	}
}

func TestParseConsultaOfficialExampleWithPagination(t *testing.T) {
	resp, err := ParseConsultaResponse(fixture(t, "consulta-v13-page.xml"))
	if err != nil {
		t.Fatal(err)
	}
	if !resp.More() || resp.ClavePaginacion != "1" {
		t.Fatalf("pagination: more=%v key=%q", resp.More(), resp.ClavePaginacion)
	}
	if len(resp.Envios) != 2 {
		t.Fatalf("%d envios", len(resp.Envios))
	}
	first := resp.Envios[0]
	want := Envio{
		NumeroCertificado:      "2319486500018",
		Rol:                    RolAutorizado,
		Estado:                 EstadoAccedido,
		TipoEnvio:              TipoNotificacion,
		FechaPuestaDisposicion: madrid(t, "2023-01-02T10:34:53"),
		Asunto:                 "Notificación administrativa",
		NifTitular:             "00000001R",
		NifDestinatario:        "00000002W",
	}
	if !first.FechaPuestaDisposicion.Equal(want.FechaPuestaDisposicion) {
		t.Fatalf("date %v", first.FechaPuestaDisposicion)
	}
	first.FechaPuestaDisposicion = want.FechaPuestaDisposicion
	if first != want {
		t.Fatalf("got %+v\nwant %+v", first, want)
	}
	if second := resp.Envios[1]; second.Rol != RolTitular || second.Estado != EstadoPendiente || second.TipoEnvio != TipoComunicacion {
		t.Fatalf("second %+v", second)
	}
}

func TestParseConsultaWithoutPaginationKeyMeansLastPage(t *testing.T) {
	resp, err := ParseConsultaResponse(fixture(t, "consulta-v11.xml"))
	if err != nil {
		t.Fatal(err)
	}
	if resp.More() || len(resp.Envios) != 2 {
		t.Fatalf("more=%v envios=%d", resp.More(), len(resp.Envios))
	}
	if resp.Envios[0].NifTitular != "" {
		t.Fatalf("v1.1 has no NifTitular, got %q", resp.Envios[0].NifTitular)
	}
}

func TestParseConsultaEmptyKeyMeansLastPage(t *testing.T) {
	body := EncodeConsultaResponse(ConsultaResponse{Code: "00", Message: "Respuesta correcta"})
	body = bytes.Replace(body, []byte("<rc:CodRespuesta>"), []byte("<rc:ClavePaginacion/><rc:CodRespuesta>"), 1)
	resp, err := ParseConsultaResponse(body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.More() || len(resp.Envios) != 0 {
		t.Fatalf("more=%v envios=%d", resp.More(), len(resp.Envios))
	}
}

func TestConsultaResponseRoundTrip(t *testing.T) {
	in := ConsultaResponse{
		ClavePaginacion: "abc",
		Envios: []Envio{{
			NumeroCertificado:      "1000000000001",
			Rol:                    RolTitular,
			Estado:                 EstadoPendiente,
			TipoEnvio:              TipoNotificacion,
			FechaPuestaDisposicion: madrid(t, "2026-07-01T09:00:00"),
			Asunto:                 "Asunto <con> & marcas",
			NifTitular:             "00000001R",
			NifDestinatario:        "00000001R",
		}},
		Code:    "00",
		Message: "Respuesta correcta",
	}
	out, err := ParseConsultaResponse(EncodeConsultaResponse(in))
	if err != nil {
		t.Fatal(err)
	}
	if out.ClavePaginacion != in.ClavePaginacion || len(out.Envios) != 1 || out.Envios[0].Asunto != in.Envios[0].Asunto ||
		!out.Envios[0].FechaPuestaDisposicion.Equal(in.Envios[0].FechaPuestaDisposicion) {
		t.Fatalf("got %+v", out)
	}
}

// --- Response codes -----------------------------------------------------------

func TestEveryResponseCodeMapsToAStableError(t *testing.T) {
	type tc struct {
		code, stable string
	}
	services := []struct {
		name   string
		encode func(code string) []byte
		parse  func([]byte) error
		cases  []tc
	}{
		{
			name: "consulta",
			encode: func(c string) []byte {
				return EncodeConsultaResponse(ConsultaResponse{Code: c, Message: "mensaje " + c})
			},
			parse: func(b []byte) error { _, err := ParseConsultaResponse(b); return err },
			cases: []tc{
				{"01", "consulta_nif_not_in_census"},
				{"02", "consulta_invalid_tipo_envio"},
				{"03", "consulta_invalid_estado"},
				{"04", "consulta_invalid_fecha_inicio"},
				{"05", "consulta_invalid_fecha_fin"},
				{"06", "consulta_fecha_fin_before_inicio"},
				{"07", "consulta_range_too_long"},
				{"08", "consulta_not_authorized"},
				{"09", "consulta_server_error"},
				{"10", CodeUnknownResponse},
			},
		},
		{
			name: "acceso",
			encode: func(c string) []byte {
				return EncodeAccesoResponse(AccesoResponse{NumeroCertificado: "1000000000001", DocumentoPDF: []byte("%PDF"), Code: c, Message: "mensaje " + c})
			},
			parse: func(b []byte) error { _, err := ParseAccesoResponse(b); return err },
			cases: []tc{
				{"01", "acceso_invalid_operacion"},
				{"02", "acceso_not_authorized"},
				{"03", "acceso_already_accessed"},
				{"04", "acceso_not_accessed"},
				{"05", "acceso_cannot_comparecer_communication"},
				{"06", "acceso_communication_annulled"},
				{"07", "acceso_dating_error"},
				{"08", "acceso_diligence_error"},
				{"09", "acceso_server_error"},
				{"99", CodeUnknownResponse},
			},
		},
		{
			name: "autorizados",
			encode: func(c string) []byte {
				return EncodeAutorizadosResponse(AutorizadosResponse{Code: c, Message: "mensaje " + c})
			},
			parse: func(b []byte) error { _, err := ParseAutorizadosResponse(b); return err },
			cases: []tc{
				{"01", "autorizados_server_error"},
				{"02", CodeUnknownResponse},
			},
		},
	}
	for _, s := range services {
		if err := s.parse(s.encode("00")); err != nil {
			t.Fatalf("%s 00: %v", s.name, err)
		}
		for _, c := range s.cases {
			t.Run(fmt.Sprintf("%s_%s", s.name, c.code), func(t *testing.T) {
				err := s.parse(s.encode(c.code))
				var re *ResponseError
				if !errors.As(err, &re) {
					t.Fatalf("got %v, want ResponseError", err)
				}
				if re.Code != c.code || re.Message != "mensaje "+c.code || string(re.Service) != s.name {
					t.Fatalf("got %+v", re)
				}
				if StableCode(err) != c.stable {
					t.Fatalf("stable %q, want %q", StableCode(err), c.stable)
				}
			})
		}
	}
}

// --- Acceso ---------------------------------------------------------------------

func TestEncodeAccesoRoundTripsAndValidates(t *testing.T) {
	for _, op := range []Operacion{Comparecer, Descargar} {
		body, err := EncodeAcceso(AccesoRequest{NumeroCertificado: "2219114600010", Operacion: op})
		if err != nil {
			t.Fatal(err)
		}
		raw, err := ParseAccesoRequest(body)
		if err != nil {
			t.Fatal(err)
		}
		if raw.NumeroCertificado != "2219114600010" || raw.Operacion != string(op) {
			t.Fatalf("got %+v", raw)
		}
	}
	for _, bad := range []AccesoRequest{
		{NumeroCertificado: "221911460001", Operacion: Descargar},
		{NumeroCertificado: "22191146000100", Operacion: Descargar},
		{NumeroCertificado: "221911460001A", Operacion: Descargar},
		{NumeroCertificado: "2219114600010", Operacion: "X"},
		{NumeroCertificado: "2219114600010"},
	} {
		if _, err := EncodeAcceso(bad); StableCode(err) != CodeInvalidRequest {
			t.Fatalf("%+v: got %v", bad, err)
		}
	}
}

func TestParseAccesoOfficialExampleDecodesDocumentsAndTrims(t *testing.T) {
	resp, err := ParseAccesoResponse(fixture(t, "acceso-comparecer.xml"))
	if err != nil {
		t.Fatal(err)
	}
	if resp.NumeroCertificado != "2219114600010" {
		t.Fatalf("id %q", resp.NumeroCertificado)
	}
	if !bytes.Contains(resp.DocumentoPDF, []byte("DOCUMENTO DE PRUEBA")) || !bytes.HasPrefix(resp.DocumentoPDF, []byte("%PDF-")) {
		t.Fatalf("document %q", resp.DocumentoPDF)
	}
	if !bytes.Contains(resp.CertificacionPDF, []byte("CERTIFICACION DE PRUEBA")) {
		t.Fatalf("certification %q", resp.CertificacionPDF)
	}
	m := resp.Metadatos
	if m == nil {
		t.Fatal("no metadata")
	}
	if m.ClaveAplicacion != "QZA28012022000105001" || m.Modelo != "" || m.Periodo != "" || m.Importe != "12345" {
		t.Fatalf("trim: %+v", m)
	}
	if m.NombreOficinaRemitente != "DEPENDENCIA REGIONAL DE ADUANAS E II.EE. DE MADRID" {
		t.Fatalf("office %q", m.NombreOficinaRemitente)
	}
	if !m.FechaAcceso.Equal(madrid(t, "2023-01-04T10:56:23")) || !m.FechaEmision.Equal(madrid(t, "2022-11-16T00:00:00")) {
		t.Fatalf("dates %v %v", m.FechaEmision, m.FechaAcceso)
	}
}

func TestParseAccesoWithoutCertification(t *testing.T) {
	in := AccesoResponse{NumeroCertificado: "1000000000001", Metadatos: &MetadatosPrivados{NifTitular: "00000001R"}, DocumentoPDF: []byte("%PDF-1.4 x"), Code: "00", Message: "Respuesta correcta"}
	body := EncodeAccesoResponse(in)
	out, err := ParseAccesoResponse(body)
	if err != nil {
		t.Fatal(err)
	}
	if out.CertificacionPDF != nil || string(out.DocumentoPDF) != "%PDF-1.4 x" {
		t.Fatalf("got %+v", out)
	}
}

func TestParseAccesoBadBase64IsMalformed(t *testing.T) {
	body := EncodeAccesoResponse(AccesoResponse{NumeroCertificado: "1000000000001", DocumentoPDF: []byte("x"), Code: "00"})
	body = bytes.Replace(body, []byte("eA=="), []byte("JVBERi0xLjQKJfbkK"), 1)
	if _, err := ParseAccesoResponse(body); StableCode(err) != CodeMalformedResponse {
		t.Fatalf("got %v", err)
	}
}

// --- Autorizados ------------------------------------------------------------------

func TestEncodeAutorizadosIsParsedByTheServer(t *testing.T) {
	if err := ParseAutorizadosRequest(EncodeAutorizados()); err != nil {
		t.Fatal(err)
	}
	if err := ParseAutorizadosRequest(EncodeAutorizadosResponse(AutorizadosResponse{Code: "00"})); err == nil {
		t.Fatal("a response is not a request")
	}
}

func TestParseAutorizadosOfficialExample(t *testing.T) {
	resp, err := ParseAutorizadosResponse(fixture(t, "autorizados.xml"))
	if err != nil {
		t.Fatal(err)
	}
	want := []Autorizado{
		{NIF: "B0000000J", Nombre: "EMPRESA DE PRUEBA SL", Tipo: Apoderado},
		{NIF: "00000002W", Nombre: "PRUEBA TITULAR DOS", Tipo: Sucesor},
	}
	if len(resp.Autorizados) != len(want) {
		t.Fatalf("got %+v", resp.Autorizados)
	}
	for i := range want {
		if resp.Autorizados[i] != want[i] {
			t.Fatalf("%d: got %+v", i, resp.Autorizados[i])
		}
	}
}

// --- Faults and malformed input ------------------------------------------------------

func TestRevokedCertificateFault(t *testing.T) {
	_, err := ParseConsultaResponse(fixture(t, "fault-revoked.xml"))
	var f *Fault
	if !errors.As(err, &f) {
		t.Fatalf("got %v, want Fault", err)
	}
	if f.Code != "env:Client" || f.HTTPStatus() != 401 {
		t.Fatalf("got %+v status %d", f, f.HTTPStatus())
	}
	if StableCode(err) != CodeCertificateRevoked {
		t.Fatalf("stable %q", StableCode(err))
	}
}

func TestFaultRoundTripAndGenericFault(t *testing.T) {
	body := EncodeFault("env:Server", "Error interno")
	_, err := ParseAutorizadosResponse(body)
	var f *Fault
	if !errors.As(err, &f) || f.String != "Error interno" || f.HTTPStatus() != 0 {
		t.Fatalf("got %v", err)
	}
	if StableCode(err) != CodeSOAPFault {
		t.Fatalf("stable %q", StableCode(err))
	}
	if StableCode(func() error { _, e := ParseAccesoResponse(EncodeFault(FaultClient, RevokedFaultString)); return e }()) != CodeCertificateRevoked {
		t.Fatal("encoded revoked fault not recognised")
	}
}

func TestMalformedResponses(t *testing.T) {
	cases := map[string][]byte{
		"not xml":              []byte("<html>error</html"),
		"empty":                nil,
		"official typo":        []byte(strings.Replace(string(fixture(t, "consulta-v13-page.xml")), "1</rc:ClavePaginacion>", "1</pc:ClavePaginacion>", 1)),
		"wrong body":           EncodeAutorizadosResponse(AutorizadosResponse{Code: "00"}),
		"no code":              []byte(strings.Replace(string(EncodeConsultaResponse(ConsultaResponse{Code: "00"})), "<rc:CodRespuesta>00</rc:CodRespuesta>", "", 1)),
		"bad date":             []byte(strings.Replace(string(fixture(t, "consulta-v11.xml")), "2023-01-02T10:34:53", "02-01-2023", 1)),
		"bad enum":             []byte(strings.Replace(string(fixture(t, "consulta-v11.xml")), "<rc:Rol>A</rc:Rol>", "<rc:Rol>Z</rc:Rol>", 1)),
		"bad identifier":       []byte(strings.Replace(string(fixture(t, "consulta-v11.xml")), "2319486500018", "23194865", 1)),
		"html instead of soap": []byte("<!DOCTYPE html><html><body>Mantenimiento</body></html>"),
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := ParseConsultaResponse(body)
			if StableCode(err) != CodeMalformedResponse {
				t.Fatalf("got %v (%q)", err, StableCode(err))
			}
		})
	}
}

func TestDateParsing(t *testing.T) {
	d, err := ParseDate("02-01-2023")
	if err != nil || d != (Date{2023, time.January, 2}) {
		t.Fatalf("got %v %v", d, err)
	}
	if d.String() != "02-01-2023" {
		t.Fatalf("string %q", d.String())
	}
	for _, bad := range []string{"2023-01-02", "31-02-2023", "1-1-2023", "", "aa-bb-cccc"} {
		if _, err := ParseDate(bad); err == nil {
			t.Fatalf("%q accepted", bad)
		}
	}
}
