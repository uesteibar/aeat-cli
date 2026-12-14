package fakeaeat

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/uesteibar/aeat-cli/internal/aeat"
	"github.com/uesteibar/aeat-cli/internal/fakeaeat/testpki"
	"github.com/uesteibar/aeat-cli/internal/soap"
)

// NIFs of the default scenario.
const (
	nifJuan    = "00000001R" // holder with items, apoderado of the company
	nifMaria   = "00000002W" // holder with items
	nifOutside = "00000003A" // not in the census
	nifCompany = "B0000000J"
)

// Identifiers of the default scenario.
const (
	idPendingRecent  = "0000000000001" // N, pending, made available 2 days ago
	idPendingOld     = "0000000000002" // N, pending, made available 15 days ago
	idAccessed       = "0000000000003" // N, accessed
	idCommunication  = "0000000000004" // C, pending
	idAnnulled       = "0000000000005" // C, annulled
	idMariaPending   = "0000000000006" // N of Maria, pending
	idCompanyPending = "0000000000008" // N of the company, pending
	idUnknown        = "9999999999999"
)

type fixture struct {
	pki     *testpki.PKI
	juan    *testpki.Client
	maria   *testpki.Client
	revoked *testpki.Client
	expired *testpki.Client
}

var (
	fixOnce sync.Once
	fix     *fixture
	fixErr  error
)

func shared(t *testing.T) *fixture {
	t.Helper()
	fixOnce.Do(func() {
		now := time.Now()
		p, err := testpki.New(now)
		if err != nil {
			fixErr = err
			return
		}
		issue := func(n string, k testpki.KeyType, from, to time.Time) *testpki.Client {
			c, err := p.Issue(testpki.ClientOptions{NIF: n, GivenName: "NOMBRE", Surname: "APELLIDO", Key: k, NotBefore: from, NotAfter: to})
			if err != nil {
				fixErr = err
			}
			return c
		}
		valid := now.Add(time.Hour)
		fix = &fixture{
			pki:     p,
			juan:    issue(nifJuan, testpki.RSA, now.Add(-time.Hour), valid),
			maria:   issue(nifMaria, testpki.ECDSA, now.Add(-time.Hour), valid),
			revoked: issue(nifJuan, testpki.ECDSA, now.Add(-time.Hour), valid),
			expired: issue(nifMaria, testpki.ECDSA, now.Add(-48*time.Hour), now.Add(-24*time.Hour)),
		}
	})
	if fixErr != nil {
		t.Fatal(fixErr)
	}
	return fix
}

func start(t *testing.T) (*Server, *fixture) {
	t.Helper()
	f := shared(t)
	s, err := Start(Options{PKI: f.pki, Revoked: []*testpki.Client{f.revoked}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, f
}

func clientFor(t *testing.T, s *Server, c *testpki.Client) *aeat.Client {
	t.Helper()
	cl, err := aeat.New(aeat.Config{Environment: aeat.Dev, Endpoint: s.URL(), RootCAs: shared(t).pki.Pool(), Chain: c.Chain(), Signer: c.Key})
	if err != nil {
		t.Fatal(err)
	}
	return cl
}

// readOnlyFor is the client of the contract tool: Autorizados is only there.
func readOnlyFor(t *testing.T, s *Server, c *testpki.Client) *aeat.ReadOnlyClient {
	t.Helper()
	cl, err := aeat.NewReadOnly(aeat.Config{Environment: aeat.Dev, Endpoint: s.URL(), RootCAs: shared(t).pki.Pool(), Chain: c.Chain(), Signer: c.Key})
	if err != nil {
		t.Fatal(err)
	}
	return cl
}

func date(t *testing.T, s string) soap.Date {
	t.Helper()
	d, err := soap.ParseDate(s)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// consulta asks for every item of nif in the 90 days before the scenario's
// now.
func consultaRequest(t *testing.T, nif string) soap.ConsultaRequest {
	return soap.ConsultaRequest{NIF: nif, TipoEnvio: soap.TipoTodos, Estado: soap.EstadoTodos, From: date(t, "02-09-2026"), To: date(t, "01-12-2026")}
}

func ids(envios []soap.Envio) []string {
	var out []string
	for _, e := range envios {
		out = append(out, e.NumeroCertificado)
	}
	return out
}

func TestConsultaFiltersByHolderTypeAndState(t *testing.T) {
	s, f := start(t)
	cl := clientFor(t, s, f.juan)
	ctx := context.Background()

	all, err := cl.Consulta(ctx, consultaRequest(t, nifJuan))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(ids(all.Envios), ","); got != "0000000000005,0000000000003,0000000000002,0000000000004,0000000000001" {
		t.Fatalf("all items: %s", got)
	}
	for _, e := range all.Envios {
		if e.Rol != soap.RolTitular || e.NifTitular != nifJuan {
			t.Fatalf("item %+v", e)
		}
	}
	if all.More() {
		t.Fatal("a single page has a pagination key")
	}

	r := consultaRequest(t, nifJuan)
	r.TipoEnvio, r.Estado = soap.TipoNotificacion, soap.EstadoPendiente
	pending, err := cl.Consulta(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(ids(pending.Envios), ","); got != idPendingOld+","+idPendingRecent {
		t.Fatalf("pending notifications: %s", got)
	}

	r = consultaRequest(t, nifJuan)
	r.From, r.To = date(t, "25-11-2026"), date(t, "01-12-2026")
	recent, err := cl.Consulta(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(ids(recent.Envios), ","); got != idCommunication+","+idPendingRecent {
		t.Fatalf("date range: %s", got)
	}
}

func TestConsultaAsAuthorizedAndRefusals(t *testing.T) {
	s, f := start(t)
	ctx := context.Background()
	company, err := clientFor(t, s, f.juan).Consulta(ctx, consultaRequest(t, nifCompany))
	if err != nil {
		t.Fatal(err)
	}
	if len(company.Envios) != 1 || company.Envios[0].Rol != soap.RolAutorizado || company.Envios[0].NumeroCertificado != idCompanyPending {
		t.Fatalf("company items: %+v", company.Envios)
	}
	_, err = clientFor(t, s, f.maria).Consulta(ctx, consultaRequest(t, nifCompany))
	if soap.StableCode(err) != "consulta_not_authorized" {
		t.Fatalf("not authorized: %v", err)
	}
	_, err = clientFor(t, s, f.juan).Consulta(ctx, consultaRequest(t, nifOutside))
	if soap.StableCode(err) != "consulta_nif_not_in_census" {
		t.Fatalf("outside the census: %v", err)
	}
}

func TestConsultaPages(t *testing.T) {
	s, f := start(t)
	sc := Default()
	sc.PageSize = 2
	if err := s.LoadScenario(sc); err != nil {
		t.Fatal(err)
	}
	cl := clientFor(t, s, f.juan)
	r := consultaRequest(t, nifJuan)
	var pages [][]string
	for {
		resp, err := cl.Consulta(context.Background(), r)
		if err != nil {
			t.Fatal(err)
		}
		pages = append(pages, ids(resp.Envios))
		if !resp.More() {
			break
		}
		r.ClavePaginacion = resp.ClavePaginacion
		if len(pages) > 5 {
			t.Fatal("pagination does not end")
		}
	}
	if len(pages) != 3 || len(pages[0]) != 2 || len(pages[1]) != 2 || len(pages[2]) != 1 {
		t.Fatalf("pages: %v", pages)
	}
}

// rawPost sends a request the client would refuse to build.
func rawPost(t *testing.T, s *Server, c *testpki.Client, path string, body []byte) (int, []byte) {
	t.Helper()
	tr := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: shared(t).pki.Pool(), Certificates: []tls.Certificate{c.TLSCertificate()}}}
	defer tr.CloseIdleConnections()
	resp, err := (&http.Client{Transport: tr}).Post(s.URL()+path, soap.ContentType, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

func TestConsultaResponseCodesForBadRequests(t *testing.T) {
	s, f := start(t)
	valid, err := soap.EncodeConsulta(soap.ConsultaRequest{NIF: nifJuan, TipoEnvio: soap.TipoTodos, Estado: soap.EstadoTodos, From: date(t, "01-09-2026"), To: date(t, "30-11-2026")})
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct{ old, new, stable string }{
		{nifJuan, "1234", "consulta_nif_not_in_census"},
		{">T<", ">X<", "consulta_invalid_tipo_envio"},
		{"Estado>T<", "Estado>X<", "consulta_invalid_estado"},
		{"01-09-2026", "31-02-2026", "consulta_invalid_fecha_inicio"},
		{"30-11-2026", "2026-11-30", "consulta_invalid_fecha_fin"},
		{"01-09-2026", "01-12-2026", "consulta_fecha_fin_before_inicio"},
		{"01-09-2026", "01-08-2026", "consulta_range_too_long"},
		{">0<", ">no-es-una-clave<", "consulta_server_error"},
	}
	for _, tc := range cases {
		body := bytes.Replace(valid, []byte(tc.old), []byte(tc.new), 1)
		if bytes.Equal(body, valid) {
			t.Fatalf("%s: nothing replaced", tc.stable)
		}
		status, resp := rawPost(t, s, f.juan, aeat.PathConsulta, body)
		_, err := soap.ParseConsultaResponse(resp)
		if status != http.StatusOK || soap.StableCode(err) != tc.stable {
			t.Errorf("%s: status %d, got %v", tc.stable, status, err)
		}
	}
}

// TestConsultaRangeAsPreproductionAnswers sends the ranges recorded in
// docs/aeat-contract.md past the client's own check: 91 days get 07, 90 get 00.
func TestConsultaRangeAsPreproductionAnswers(t *testing.T) {
	s, f := start(t)
	const validFrom, validTo = "02-09-2026", "01-12-2026"
	valid, err := soap.EncodeConsulta(soap.ConsultaRequest{NIF: nifJuan, TipoEnvio: soap.TipoTodos, Estado: soap.EstadoTodos, From: date(t, validFrom), To: date(t, validTo)})
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		from, to, code string
	}{
		{"11-09-2026", "11-12-2026", "07"},
		{"12-09-2026", "11-12-2026", "00"},
		{"31-12-2025", "31-03-2026", "00"},
		{"01-01-2026", "31-03-2026", "00"},
		{"01-03-2026", "31-05-2026", "07"},
		{"28-02-2026", "31-05-2026", "07"},
		{"31-08-2026", "30-11-2026", "07"},
		{"01-09-2026", "30-11-2026", "00"},
	}
	for _, c := range cases {
		body := bytes.Replace(valid, []byte(validFrom), []byte(c.from), 1)
		body = bytes.Replace(body, []byte(validTo), []byte(c.to), 1)
		status, raw := rawPost(t, s, f.juan, aeat.PathConsulta, body)
		resp, err := soap.ParseConsultaResponse(raw)
		code := resp.Code
		var re *soap.ResponseError
		if errors.As(err, &re) {
			code = re.Code
		} else if err != nil {
			t.Fatalf("%s to %s: %v", c.from, c.to, err)
		}
		if status != http.StatusOK || code != c.code {
			t.Errorf("%s to %s: status %d, code %q, want %q", c.from, c.to, status, code, c.code)
		}
	}
}

func accesoCode(t *testing.T, cl *aeat.Client, id string, op soap.Operacion) (soap.AccesoResponse, string) {
	t.Helper()
	resp, err := cl.Acceso(context.Background(), soap.AccesoRequest{NumeroCertificado: id, Operacion: op})
	if err != nil {
		var re *soap.ResponseError
		if !errors.As(err, &re) {
			t.Fatalf("acceso %s %s: %v", id, op, err)
		}
		return resp, re.Code
	}
	return resp, resp.Code
}

func TestAccesoBehaviour(t *testing.T) {
	cases := []struct {
		name      string
		holder    func(*fixture) *testpki.Client
		id        string
		op        soap.Operacion
		code      string
		document  bool
		certified bool
		accessed  bool // the item is accessed afterwards
	}{
		{"C on a pending notification", juan, idPendingRecent, soap.Comparecer, "00", true, true, true},
		{"C on an accessed notification", juan, idAccessed, soap.Comparecer, "03", false, false, true},
		{"C on a communication", juan, idCommunication, soap.Comparecer, "05", false, false, false},
		{"D inside the 10 days", juan, idPendingRecent, soap.Descargar, "04", false, false, false},
		{"D past the 10 days", juan, idPendingOld, soap.Descargar, "00", true, false, true},
		{"D on an accessed notification", juan, idAccessed, soap.Descargar, "00", true, false, true},
		{"D on a communication", juan, idCommunication, soap.Descargar, "00", true, false, true},
		{"D on an annulled communication", juan, idAnnulled, soap.Descargar, "06", false, false, false},
		{"unknown identifier", juan, idUnknown, soap.Descargar, "09", false, false, false},
		{"item of another NIF", maria, idPendingRecent, soap.Comparecer, "02", false, false, false},
		{"item of a represented company", juan, idCompanyPending, soap.Comparecer, "00", true, true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, f := start(t)
			resp, code := accesoCode(t, clientFor(t, s, tc.holder(f)), tc.id, tc.op)
			if code != tc.code {
				t.Fatalf("code %s, want %s", code, tc.code)
			}
			if got := strings.Contains(string(resp.DocumentoPDF), pdfText); got != tc.document {
				t.Fatalf("document returned: %v", got)
			}
			if got := len(resp.CertificacionPDF) > 0; got != tc.certified {
				t.Fatalf("certification returned: %v", got)
			}
			if tc.document && (resp.Metadatos == nil || resp.Metadatos.NifTitular == "") {
				t.Fatal("no metadata with the document")
			}
			if item, ok := s.Item(tc.id); ok && (item.State == StateAccessed) != tc.accessed {
				t.Fatalf("state afterwards: %s", item.State)
			}
		})
	}
}

func juan(f *fixture) *testpki.Client  { return f.juan }
func maria(f *fixture) *testpki.Client { return f.maria }

func TestAccesoInvalidOperacion(t *testing.T) {
	s, f := start(t)
	body, _ := soap.EncodeAcceso(soap.AccesoRequest{NumeroCertificado: idPendingRecent, Operacion: soap.Descargar})
	body = bytes.Replace(body, []byte(">D<"), []byte(">X<"), 1)
	_, resp := rawPost(t, s, f.juan, aeat.PathAcceso, body)
	if _, err := soap.ParseAccesoResponse(resp); soap.StableCode(err) != "acceso_invalid_operacion" {
		t.Fatalf("got %v", err)
	}
}

func TestTenDayRuleFollowsTheClock(t *testing.T) {
	s, f := start(t)
	cl := clientFor(t, s, f.juan)
	item, _ := s.Item(idPendingRecent)
	madeAvailable := item.MadeAvailable.In(soap.Madrid)
	deadline := time.Date(madeAvailable.Year(), madeAvailable.Month(), madeAvailable.Day()+11, 0, 0, 0, 0, soap.Madrid)

	s.SetClock(deadline.Add(-time.Second))
	if _, code := accesoCode(t, cl, idPendingRecent, soap.Descargar); code != "04" {
		t.Fatalf("one second before the deadline: %s", code)
	}
	s.SetClock(deadline)
	resp, code := accesoCode(t, cl, idPendingRecent, soap.Descargar)
	if code != "00" || resp.Metadatos == nil || !resp.Metadatos.FechaAcceso.Equal(deadline) {
		t.Fatalf("at the deadline: %s %+v", code, resp.Metadatos)
	}
}

func TestAutorizados(t *testing.T) {
	s, f := start(t)
	got, err := readOnlyFor(t, s, f.juan).Autorizados(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Autorizados) != 1 || got.Autorizados[0].NIF != nifCompany || got.Autorizados[0].Tipo != soap.Apoderado {
		t.Fatalf("got %+v", got)
	}
	none, err := readOnlyFor(t, s, f.maria).Autorizados(context.Background())
	if err != nil || len(none.Autorizados) != 0 {
		t.Fatalf("got %+v %v", none, err)
	}
}

func TestRevokedAndExpiredCertificates(t *testing.T) {
	s, f := start(t)
	_, err := clientFor(t, s, f.revoked).Consulta(context.Background(), consultaRequest(t, nifJuan))
	var fault *soap.Fault
	if !errors.As(err, &fault) || fault.HTTPStatus() != http.StatusUnauthorized || soap.StableCode(err) != soap.CodeCertificateRevoked {
		t.Fatalf("revoked: %v", err)
	}
	_, err = readOnlyFor(t, s, f.expired).Autorizados(context.Background())
	if soap.StableCode(err) != aeat.CodeNetwork {
		t.Fatalf("expired: %v", err)
	}
	calls := s.Calls()
	if len(calls) != 1 || calls[0].Result != ResultRevoked {
		t.Fatalf("calls: %+v", calls)
	}
}

func TestFaultInjection(t *testing.T) {
	s, f := start(t)
	cl := clientFor(t, s, f.juan)
	ro := readOnlyFor(t, s, f.juan)
	ctx := context.Background()

	if err := s.SetFault(Fault{Operation: soap.ServiceAcceso, Kind: FaultHTTP500, Count: 1}); err != nil {
		t.Fatal(err)
	}
	_, err := cl.Acceso(ctx, soap.AccesoRequest{NumeroCertificado: idPendingRecent, Operacion: soap.Comparecer})
	if soap.StableCode(err) != soap.CodeSOAPFault {
		t.Fatalf("HTTP 500: %v", err)
	}
	if item, _ := s.Item(idPendingRecent); item.State != StatePending {
		t.Fatal("a failed call changed the state")
	}
	if _, code := accesoCode(t, cl, idPendingRecent, soap.Comparecer); code != "00" {
		t.Fatalf("the fault did not end after one call: %s", code)
	}

	s.SetFault(Fault{Kind: FaultMalformed})
	if _, err := ro.Autorizados(ctx); soap.StableCode(err) != soap.CodeMalformedResponse {
		t.Fatalf("malformed: %v", err)
	}
	s.ClearFaults()

	s.SetFault(Fault{Kind: FaultDelay, Delay: Duration(300 * time.Millisecond)})
	begin := time.Now()
	if _, err := ro.Autorizados(ctx); err != nil || time.Since(begin) < 300*time.Millisecond {
		t.Fatalf("delay: %v after %v", err, time.Since(begin))
	}
	s.ClearFaults()

	s.SetFault(Fault{Kind: FaultNoAnswer})
	short, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	if _, err := ro.Autorizados(short); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("no answer: %v", err)
	}
	s.ClearFaults()
	if _, err := ro.Autorizados(ctx); err != nil {
		t.Fatalf("after clearing: %v", err)
	}
}

func TestNoAnswerSendsNothingWhenTheClientHangsUp(t *testing.T) {
	s, f := start(t)
	s.SetFault(Fault{Kind: FaultNoAnswer})
	conn, err := tls.Dial("tcp", strings.TrimPrefix(s.URL(), "https://"), &tls.Config{
		RootCAs:      f.pki.Pool(),
		Certificates: []tls.Certificate{f.juan.TLSCertificate()},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(10 * time.Second))
	req, err := http.NewRequest(http.MethodPost, s.URL()+aeat.PathAutorizados, strings.NewReader("<x/>"))
	if err != nil {
		t.Fatal(err)
	}
	if err := req.Write(conn); err != nil {
		t.Fatal(err)
	}
	if err := conn.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	if got, _ := io.ReadAll(conn); len(got) != 0 {
		t.Fatalf("the fake answered: %q", got)
	}
	calls := s.Calls()
	if len(calls) != 1 || calls[0].Result != ResultFault+":"+string(FaultNoAnswer) {
		t.Fatalf("calls: %+v", calls)
	}
}

func TestFaultCodeAnswersTheGivenResponseCode(t *testing.T) {
	s, f := start(t)
	cl := clientFor(t, s, f.juan)
	ctx := context.Background()

	if err := s.SetFault(Fault{Operation: soap.ServiceConsulta, Kind: FaultCode, Code: "08", Count: 1}); err != nil {
		t.Fatal(err)
	}
	_, err := cl.Consulta(ctx, consultaRequest(t, f.juan.NIF))
	var re *soap.ResponseError
	if !errors.As(err, &re) || re.Code != "08" || re.Message == "" {
		t.Fatalf("consulta: %v", err)
	}
	if _, err := cl.Consulta(ctx, consultaRequest(t, f.juan.NIF)); err != nil {
		t.Fatalf("the fault did not end after one call: %v", err)
	}

	s.SetFault(Fault{Operation: soap.ServiceAcceso, Kind: FaultCode, Code: "03", Count: 1})
	if _, code := accesoCode(t, cl, idPendingRecent, soap.Comparecer); code != "03" {
		t.Fatalf("acceso: code %s", code)
	}
	if item, _ := s.Item(idPendingRecent); item.State != StatePending {
		t.Fatal("a faulted call changed the state")
	}
	calls := s.Calls()
	last := calls[len(calls)-1]
	if last.Operation != soap.ServiceAcceso || last.Identifier != idPendingRecent || last.Result != "03" {
		t.Fatalf("call log: %+v", last)
	}

	for _, bad := range []Fault{
		{Kind: FaultCode, Code: "08"},                                     // no operation
		{Operation: soap.ServiceAutorizados, Kind: FaultCode, Code: "01"}, // not for Autorizados
		{Operation: soap.ServiceConsulta, Kind: FaultCode, Code: "00"},    // not an error
		{Operation: soap.ServiceConsulta, Kind: FaultCode, Code: "42"},    // not a code of the service
		{Operation: soap.ServiceConsulta, Kind: FaultHTTP500, Code: "08"}, // a code on another kind
	} {
		if err := s.SetFault(bad); err == nil {
			t.Fatalf("SetFault(%+v) accepted", bad)
		}
	}
}

func TestControlEndpoint(t *testing.T) {
	s, f := start(t)
	ctl := func(method, path string, body any) *http.Response {
		t.Helper()
		var r io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			r = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, s.ControlURL()+path, r)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { resp.Body.Close() })
		if resp.StatusCode >= 300 {
			msg, _ := io.ReadAll(resp.Body)
			t.Fatalf("%s %s: %d %s", method, path, resp.StatusCode, msg)
		}
		return resp
	}
	cl := clientFor(t, s, f.juan)
	ro := readOnlyFor(t, s, f.juan)

	// Clock: move past the 10 days of the recent notification.
	ctl(http.MethodPost, "/clock", map[string]string{"now": "2026-12-20T10:00:00+01:00"})
	if _, code := accesoCode(t, cl, idPendingRecent, soap.Descargar); code != "00" {
		t.Fatalf("after moving the clock: %s", code)
	}

	// Calls: operation, identifier, masked NIFs only.
	var calls []Call
	json.NewDecoder(ctl(http.MethodGet, "/calls", nil).Body).Decode(&calls)
	if len(calls) != 1 || calls[0].Operation != soap.ServiceAcceso || calls[0].Identifier != idPendingRecent || calls[0].HolderNIF != "•••••001R" {
		t.Fatalf("calls: %+v", calls)
	}
	raw, _ := io.ReadAll(ctl(http.MethodGet, "/calls", nil).Body)
	if bytes.Contains(raw, []byte(nifJuan)) {
		t.Fatal("the call log shows a full NIF")
	}
	ctl(http.MethodDelete, "/calls", nil)
	if len(s.Calls()) != 0 {
		t.Fatal("calls not cleared")
	}

	// Scenario: a new one replaces the items.
	sc := Default()
	sc.Items = sc.Items[:1]
	ctl(http.MethodPost, "/scenario", sc)
	all, err := cl.Consulta(context.Background(), consultaRequest(t, nifJuan))
	if err != nil || len(all.Envios) != 1 {
		t.Fatalf("after loading a scenario: %d items, %v", len(all.Envios), err)
	}

	// Faults.
	ctl(http.MethodPost, "/faults", Fault{Kind: FaultHTTP500})
	if _, err := ro.Autorizados(context.Background()); soap.StableCode(err) != soap.CodeSOAPFault {
		t.Fatalf("fault: %v", err)
	}
	ctl(http.MethodDelete, "/faults", nil)
	if _, err := ro.Autorizados(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestScenarioValidation(t *testing.T) {
	bad := []func(*Scenario){
		func(s *Scenario) { s.Items[0].ID = "123" },
		func(s *Scenario) { s.Items[1].ID = s.Items[0].ID },
		func(s *Scenario) { s.Items[0].Type = "X" },
		func(s *Scenario) { s.Items[0].State = "X" },
		func(s *Scenario) { s.Items[0].NIF = nifOutside },
		func(s *Scenario) { s.Items[0].Annulled = true }, // a notification
		func(s *Scenario) { s.Authorizations[0].NIF = nifOutside },
		func(s *Scenario) { s.Census[0].NIF = "1234" },
	}
	for i, mutate := range bad {
		sc := Default()
		mutate(sc)
		if err := sc.Validate(); err == nil {
			t.Errorf("case %d: accepted", i)
		}
	}
	if err := Default().Validate(); err != nil {
		t.Fatal(err)
	}
}

// A scenario moved to another day keeps the age of every item in calendar
// days, so the same items are inside or past their ten days.
func TestScenarioMovedToAnotherDay(t *testing.T) {
	day := func(t time.Time) time.Time {
		y, m, d := t.In(soap.Madrid).Date()
		return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	}
	age := func(sc *Scenario, t time.Time) int {
		return int(day(sc.Now).Sub(day(t)).Hours() / 24)
	}
	orig := Default()
	target := time.Date(2027, 4, 2, 23, 30, 0, 0, time.UTC) // already 3 April in Madrid, after a DST change
	moved := orig.MovedTo(target)
	if !day(moved.Now).Equal(day(target)) {
		t.Fatalf("now %v, want the day of %v", moved.Now, target)
	}
	for i, it := range moved.Items {
		if got, want := age(moved, it.MadeAvailable), age(orig, orig.Items[i].MadeAvailable); got != want {
			t.Errorf("item %s: %d days old, want %d", it.ID, got, want)
		}
		if !orig.Items[i].AccessedAt.IsZero() && age(moved, it.AccessedAt) != age(orig, orig.Items[i].AccessedAt) {
			t.Errorf("item %s: accessed_at moved by another amount", it.ID)
		}
	}
	if err := moved.Validate(); err != nil {
		t.Fatal(err)
	}
	if !Default().Now.Equal(orig.Now) || orig.Items[0].MadeAvailable.Equal(moved.Items[0].MadeAvailable) {
		t.Fatal("the original scenario changed, or the items did not move")
	}
}

func TestPDFHasTheTestText(t *testing.T) {
	doc := testPDF("Notificacion " + idPendingRecent)
	if !bytes.HasPrefix(doc, []byte("%PDF-1.4")) || !bytes.Contains(doc, []byte(pdfText)) || !bytes.HasSuffix(bytes.TrimSpace(doc), []byte("%%EOF")) {
		t.Fatalf("not a test PDF:\n%s", doc)
	}
}
