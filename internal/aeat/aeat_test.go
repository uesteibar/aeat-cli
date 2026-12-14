package aeat

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/uesteibar/aeat-cli/internal/fakeaeat/testpki"
	"github.com/uesteibar/aeat-cli/internal/p12"
	"github.com/uesteibar/aeat-cli/internal/soap"
)

const (
	holderNIF  = "00000001R"
	identifier = "0000000000001"
)

var (
	pkiOnce sync.Once
	pki     *testpki.PKI
	clients map[testpki.KeyType]*testpki.Client
)

func testPKI(t *testing.T) *testpki.PKI {
	t.Helper()
	pkiOnce.Do(func() {
		now := time.Now()
		p, err := testpki.New(now)
		if err != nil {
			t.Fatal(err)
		}
		pki = p
		clients = map[testpki.KeyType]*testpki.Client{}
		for _, k := range []testpki.KeyType{testpki.RSA, testpki.ECDSA} {
			c, err := p.Issue(testpki.ClientOptions{NIF: holderNIF, GivenName: "JUAN", Surname: "ESPAÑOL", Key: k, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour)})
			if err != nil {
				t.Fatal(err)
			}
			clients[k] = c
		}
	})
	if pki == nil {
		t.Fatal("test PKI failed")
	}
	return pki
}

// server starts a mutual TLS server with HTTP/2 enabled, like a real one.
func server(t *testing.T, h http.HandlerFunc, tweak ...func(*tls.Config)) *httptest.Server {
	t.Helper()
	p := testPKI(t)
	cert, err := p.ServerCertificate(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	s := httptest.NewUnstartedServer(h)
	s.EnableHTTP2 = true
	s.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: p.Pool()}
	for _, f := range tweak {
		f(s.TLS)
	}
	s.StartTLS()
	t.Cleanup(s.Close)
	return s
}

func devClient(t *testing.T, endpoint string, key testpki.KeyType) *Client {
	t.Helper()
	p := testPKI(t)
	c := clients[key]
	cl, err := New(Config{Environment: Dev, Endpoint: endpoint, RootCAs: p.Pool(), Chain: c.Chain(), Signer: c.Key})
	if err != nil {
		t.Fatal(err)
	}
	return cl
}

func holderOf(r *http.Request) string {
	if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 {
		return ""
	}
	return p12.HolderNIF(r.TLS.PeerCertificates[0])
}

func TestConsultaOverMutualTLS(t *testing.T) {
	for _, key := range []testpki.KeyType{testpki.RSA, testpki.ECDSA} {
		t.Run(string(key), func(t *testing.T) {
			var seen struct {
				method, path, contentType, action, holder, proto string
				hasAction                                        bool
				req                                              soap.RawConsultaRequest
			}
			s := server(t, func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				seen.method, seen.path, seen.proto = r.Method, r.URL.Path, r.Proto
				seen.contentType = r.Header.Get("Content-Type")
				_, seen.hasAction = r.Header["Soapaction"]
				seen.action = r.Header.Get("SOAPAction")
				seen.holder = holderOf(r)
				seen.req, _ = soap.ParseConsultaRequest(body)
				w.Write(soap.EncodeConsultaResponse(soap.ConsultaResponse{Code: soap.CodeOK, Envios: []soap.Envio{{
					NumeroCertificado: identifier, Rol: soap.RolTitular, Estado: soap.EstadoPendiente,
					TipoEnvio: soap.TipoNotificacion, Asunto: "Asunto de prueba", NifTitular: holderNIF,
				}}}))
			})
			cl := devClient(t, s.URL, key)
			from, _ := soap.ParseDate("01-01-2026")
			to, _ := soap.ParseDate("31-01-2026")
			resp, err := cl.Consulta(context.Background(), soap.ConsultaRequest{NIF: holderNIF, TipoEnvio: soap.TipoNotificacion, Estado: soap.EstadoPendiente, From: from, To: to})
			if err != nil {
				t.Fatal(err)
			}
			if len(resp.Envios) != 1 || resp.Envios[0].NumeroCertificado != identifier {
				t.Fatalf("response %+v", resp)
			}
			if seen.method != http.MethodPost || seen.path != PathConsulta || seen.proto != "HTTP/1.1" {
				t.Fatalf("request %s %s %s", seen.method, seen.path, seen.proto)
			}
			if seen.contentType != soap.ContentType || !seen.hasAction || seen.action != `""` {
				t.Fatalf("headers: %q %q", seen.contentType, seen.action)
			}
			if seen.holder != holderNIF {
				t.Fatal("the server did not see the holder certificate")
			}
			if seen.req.FechaInicio != "01-01-2026" || seen.req.FechaFin != "31-01-2026" {
				t.Fatalf("server parsed %+v", seen.req)
			}
		})
	}
}

func TestAccesoAndAutorizados(t *testing.T) {
	s := server(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch r.URL.Path {
		case PathAcceso:
			req, err := soap.ParseAccesoRequest(body)
			if err != nil || req.NumeroCertificado != identifier || req.Operacion != string(soap.Descargar) {
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			w.Write(soap.EncodeAccesoResponse(soap.AccesoResponse{Code: soap.CodeOK, NumeroCertificado: identifier,
				Metadatos: &soap.MetadatosPrivados{NifTitular: holderNIF}, DocumentoPDF: []byte("%PDF DOCUMENTO DE PRUEBA")}))
		case PathAutorizados:
			if err := soap.ParseAutorizadosRequest(body); err != nil {
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			w.Write(soap.EncodeAutorizadosResponse(soap.AutorizadosResponse{Code: soap.CodeOK, Autorizados: []soap.Autorizado{{NIF: "B0000000J", Nombre: "EMPRESA DE PRUEBA", Tipo: soap.Apoderado}}}))
		default:
			http.NotFound(w, r)
		}
	})
	cl := devClient(t, s.URL, testpki.ECDSA)
	acc, err := cl.Acceso(context.Background(), soap.AccesoRequest{NumeroCertificado: identifier, Operacion: soap.Descargar})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(acc.DocumentoPDF), "DOCUMENTO DE PRUEBA") {
		t.Fatalf("document %q", acc.DocumentoPDF)
	}
	aut, err := cl.autorizados(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(aut.Autorizados) != 1 || aut.Autorizados[0].NIF != "B0000000J" {
		t.Fatalf("autorizados %+v", aut)
	}
}

func TestTraceSeesEachExchange(t *testing.T) {
	s := server(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == PathAutorizados {
			w.WriteHeader(http.StatusInternalServerError)
			w.Write(soap.EncodeFault(soap.FaultServer, "Error interno"))
			return
		}
		w.Write(soap.EncodeAccesoResponse(soap.AccesoResponse{Code: soap.CodeOK, NumeroCertificado: identifier,
			Metadatos: &soap.MetadatosPrivados{NifTitular: holderNIF}, DocumentoPDF: []byte("%PDF DOCUMENTO DE PRUEBA")}))
	})
	c := clients[testpki.RSA]
	var seen []Exchange
	cl, err := New(Config{Environment: Dev, Endpoint: s.URL, RootCAs: testPKI(t).Pool(), Chain: c.Chain(), Signer: c.Key,
		Trace: func(e Exchange) { seen = append(seen, e) }})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.Acceso(context.Background(), soap.AccesoRequest{NumeroCertificado: identifier, Operacion: soap.Descargar}); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.autorizados(context.Background()); err == nil {
		t.Fatal("the fault is not an error")
	}
	s.Close()
	if _, err := cl.autorizados(context.Background()); err == nil {
		t.Fatal("a closed server is not an error")
	}

	if len(seen) != 3 {
		t.Fatalf("%d exchanges, want 3", len(seen))
	}
	ok, fault, down := seen[0], seen[1], seen[2]
	if ok.Service != soap.ServiceAcceso || ok.URL != s.URL+PathAcceso || ok.Status != http.StatusOK || ok.Err != nil {
		t.Fatalf("acceso: %+v", ok)
	}
	if !strings.Contains(string(ok.Request), identifier) || !strings.Contains(string(ok.Response), "CodRespuesta") {
		t.Fatalf("acceso request %q, response %q", ok.Request, ok.Response)
	}
	if ok.TLS == nil || ok.TLS.Version < tls.VersionTLS12 || ok.TLS.CipherSuite == 0 {
		t.Fatalf("acceso TLS %+v", ok.TLS)
	}
	if fault.Service != soap.ServiceAutorizados || fault.Status != http.StatusInternalServerError || fault.Err == nil ||
		!strings.Contains(string(fault.Response), "Error interno") {
		t.Fatalf("fault: %+v", fault)
	}
	if down.Status != 0 || down.Response != nil || down.TLS != nil || soap.StableCode(down.Err) != CodeNetwork {
		t.Fatalf("closed server: %+v", down)
	}
}

func TestReadOnlyClient(t *testing.T) {
	var paths []string
	s := server(t, func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		switch r.URL.Path {
		case PathConsulta:
			w.Write(soap.EncodeConsultaResponse(soap.ConsultaResponse{Code: soap.CodeOK}))
		case PathAutorizados:
			w.Write(soap.EncodeAutorizadosResponse(soap.AutorizadosResponse{Code: soap.CodeOK}))
		default:
			http.NotFound(w, r)
		}
	})
	c := clients[testpki.RSA]
	ro, err := NewReadOnly(Config{Environment: Dev, Endpoint: s.URL, RootCAs: testPKI(t).Pool(), Chain: c.Chain(), Signer: c.Key})
	if err != nil {
		t.Fatal(err)
	}
	from, _ := soap.ParseDate("01-01-2026")
	to, _ := soap.ParseDate("31-01-2026")
	if _, err := ro.Consulta(context.Background(), soap.ConsultaRequest{NIF: holderNIF, TipoEnvio: soap.TipoTodos, Estado: soap.EstadoTodos, From: from, To: to}); err != nil {
		t.Fatal(err)
	}
	if _, err := ro.Autorizados(context.Background()); err != nil {
		t.Fatal(err)
	}
	if strings.Join(paths, " ") != PathConsulta+" "+PathAutorizados {
		t.Fatalf("paths: %v", paths)
	}
	if _, err := NewReadOnly(Config{Environment: Dev, Endpoint: "https://192.0.2.1", RootCAs: testPKI(t).Pool(), Chain: c.Chain(), Signer: c.Key}); !errors.Is(err, ErrConfig) {
		t.Fatalf("non-loopback dev endpoint: %v", err)
	}
}

func TestInvalidRequestIsNotSent(t *testing.T) {
	called := false
	s := server(t, func(w http.ResponseWriter, r *http.Request) { called = true })
	cl := devClient(t, s.URL, testpki.RSA)
	_, err := cl.Acceso(context.Background(), soap.AccesoRequest{NumeroCertificado: "123", Operacion: soap.Descargar})
	if soap.StableCode(err) != soap.CodeInvalidRequest || called {
		t.Fatalf("got %v, called %v", err, called)
	}
}

func TestErrorResponses(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   []byte
		check  func(error) bool
		stable string
	}{
		{"revoked fault with 401", http.StatusUnauthorized, soap.EncodeFault(soap.FaultClient, soap.RevokedFaultString),
			func(err error) bool {
				var f *soap.Fault
				return errors.As(err, &f) && f.HTTPStatus() == http.StatusUnauthorized
			}, soap.CodeCertificateRevoked},
		{"server fault with 500", http.StatusInternalServerError, soap.EncodeFault(soap.FaultServer, "Error interno"),
			func(err error) bool { var f *soap.Fault; return errors.As(err, &f) }, soap.CodeSOAPFault},
		{"500 without a fault", http.StatusInternalServerError, []byte("<html>error</html>"),
			func(err error) bool {
				var s *StatusError
				return errors.As(err, &s) && s.Status == http.StatusInternalServerError
			}, CodeHTTPStatus},
		{"malformed XML with 200", http.StatusOK, []byte("<env:Envelope"),
			func(err error) bool { var m *soap.MalformedError; return errors.As(err, &m) }, soap.CodeMalformedResponse},
		{"response code", http.StatusOK, soap.EncodeAutorizadosResponse(soap.AutorizadosResponse{Code: "01", Message: "Error"}),
			func(err error) bool { var r *soap.ResponseError; return errors.As(err, &r) }, "autorizados_server_error"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := server(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				w.Write(tc.body)
			})
			_, err := devClient(t, s.URL, testpki.RSA).autorizados(context.Background())
			if !tc.check(err) || soap.StableCode(err) != tc.stable {
				t.Fatalf("got %v (%s)", err, soap.StableCode(err))
			}
		})
	}
}

func TestRedirectIsAnError(t *testing.T) {
	followed := false
	var s *httptest.Server
	s = server(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/elsewhere" {
			followed = true
			return
		}
		http.Redirect(w, r, s.URL+"/elsewhere", http.StatusFound)
	})
	_, err := devClient(t, s.URL, testpki.RSA).autorizados(context.Background())
	var se *StatusError
	if !errors.As(err, &se) || se.Status != http.StatusFound || soap.StableCode(err) != CodeRedirect || followed {
		t.Fatalf("got %v, followed %v", err, followed)
	}
}

// The limit is for every call of the client: the services that take the
// certificate and the receipt host alike.
func TestMaxCallsLimitsTheCallsInFlight(t *testing.T) {
	const limit, calls = 2, 6
	var mu sync.Mutex
	inFlight, peak := 0, 0
	s := server(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		inFlight++
		peak = max(peak, inFlight)
		mu.Unlock()
		time.Sleep(50 * time.Millisecond)
		mu.Lock()
		inFlight--
		mu.Unlock()
		w.WriteHeader(http.StatusInternalServerError)
	}, func(c *tls.Config) { c.ClientAuth = tls.VerifyClientCertIfGiven }) // the receipt call has no certificate
	c := clients[testpki.RSA]
	cl, err := New(Config{Environment: Dev, Endpoint: s.URL, RootCAs: testPKI(t).Pool(), Chain: c.Chain(), Signer: c.Key, MaxCalls: limit})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := range calls {
		wg.Go(func() {
			if i%2 == 0 {
				cl.autorizados(context.Background())
			} else {
				cl.Receipt(context.Background(), "FICTITIOUS0000001")
			}
		})
	}
	wg.Wait()
	if peak != limit {
		t.Fatalf("%d calls at the same time, want %d", peak, limit)
	}
}

// A call that finds no free place waits as long as its context lets it,
// and then it has not gone to the AEAT: there is nothing to trace.
func TestCallOverTheLimitDoesNotOutliveItsContext(t *testing.T) {
	entered, release := make(chan struct{}, 2), make(chan struct{})
	s := server(t, func(w http.ResponseWriter, r *http.Request) {
		entered <- struct{}{}
		<-release
		w.WriteHeader(http.StatusInternalServerError)
	})
	var mu sync.Mutex
	traced := 0
	c := clients[testpki.RSA]
	cl, err := New(Config{Environment: Dev, Endpoint: s.URL, RootCAs: testPKI(t).Pool(), Chain: c.Chain(), Signer: c.Key, MaxCalls: 1,
		Trace: func(Exchange) { mu.Lock(); traced++; mu.Unlock() }})
	if err != nil {
		t.Fatal(err)
	}
	first := make(chan struct{})
	go func() {
		defer close(first)
		cl.autorizados(context.Background())
	}()
	<-entered

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err = cl.autorizados(ctx)
	if !errors.Is(err, context.DeadlineExceeded) || soap.StableCode(err) != CodeNetwork {
		t.Fatalf("got %v", err)
	}
	close(release)
	<-first
	mu.Lock()
	defer mu.Unlock()
	if len(entered) != 0 || traced != 1 {
		t.Fatalf("%d more requests reached the server, %d calls traced; want 0 and 1", len(entered), traced)
	}
}

func TestResponseSizeLimit(t *testing.T) {
	s := server(t, func(w http.ResponseWriter, r *http.Request) {
		chunk := make([]byte, 1<<20)
		for written := 0; written <= MaxResponseBytes; written += len(chunk) {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
	})
	c := clients[testpki.RSA]
	var seen []Exchange
	cl, err := New(Config{Environment: Dev, Endpoint: s.URL, RootCAs: testPKI(t).Pool(), Chain: c.Chain(), Signer: c.Key,
		Trace: func(e Exchange) { seen = append(seen, e) }})
	if err != nil {
		t.Fatal(err)
	}
	_, err = cl.autorizados(context.Background())
	if !errors.Is(err, ErrResponseTooLarge) || soap.StableCode(err) != CodeResponseTooLarge {
		t.Fatalf("got %v", err)
	}
	// The body was cut at the limit, maybe inside a document that no
	// redaction would recognize: the trace gets none of it.
	if len(seen) != 1 || seen[0].Response != nil || !errors.Is(seen[0].Err, ErrResponseTooLarge) {
		t.Fatalf("the trace got %d exchanges, a response of %d bytes", len(seen), len(seen[0].Response))
	}
}

func TestOldTLSIsRefused(t *testing.T) {
	s := server(t, func(w http.ResponseWriter, r *http.Request) {}, func(c *tls.Config) {
		c.MinVersion, c.MaxVersion = tls.VersionTLS10, tls.VersionTLS11
	})
	_, err := devClient(t, s.URL, testpki.RSA).autorizados(context.Background())
	if err == nil || soap.StableCode(err) != CodeNetwork {
		t.Fatalf("got %v", err)
	}
}

func TestServerWithUnknownCAIsRefused(t *testing.T) {
	s := server(t, func(w http.ResponseWriter, r *http.Request) {})
	other, err := testpki.New(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	c := clients[testpki.RSA]
	cl, err := New(Config{Environment: Dev, Endpoint: s.URL, RootCAs: other.Pool(), Chain: c.Chain(), Signer: c.Key})
	if err != nil {
		t.Fatal(err)
	}
	var unknown x509.UnknownAuthorityError
	if _, err := cl.autorizados(context.Background()); !errors.As(err, &unknown) {
		t.Fatalf("got %v", err)
	}
}

func TestContextCancelStopsTheCall(t *testing.T) {
	release := make(chan struct{})
	s := server(t, func(w http.ResponseWriter, r *http.Request) { <-release })
	defer close(release)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	_, err := devClient(t, s.URL, testpki.RSA).autorizados(ctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v", err)
	}
}

func TestTransportIgnoresProxyVariables(t *testing.T) {
	// Go never proxies loopback hosts, so a request cannot show this; the
	// transport must simply have no proxy function.
	cl := devClient(t, "https://127.0.0.1:1", testpki.RSA)
	if cl.transport.Proxy != nil {
		t.Fatal("the transport reads a proxy")
	}
}

func TestConfigValidation(t *testing.T) {
	p := testPKI(t)
	c := clients[testpki.RSA]
	ok := func(env Environment, endpoint string) Config {
		cfg := Config{Environment: env, Endpoint: endpoint, Chain: c.Chain(), Signer: c.Key}
		if env == Dev {
			cfg.RootCAs = p.Pool()
		}
		return cfg
	}
	accepted := []Config{
		ok(Dev, "https://127.0.0.1:8443"),
		ok(Dev, "https://[::1]:8443"),
		ok(Dev, "https://localhost:8443"),
		ok(Dev, "https://LOCALHOST:8443/"),
		ok(Production, ""),
		ok(Preproduction, ""),
	}
	for _, cfg := range accepted {
		if _, err := New(cfg); err != nil {
			t.Errorf("%s %q: %v", cfg.Environment, cfg.Endpoint, err)
		}
	}
	noCA := ok(Dev, "https://127.0.0.1:8443")
	noCA.RootCAs = nil
	noIdentity := ok(Dev, "https://127.0.0.1:8443")
	noIdentity.Signer = nil
	wrongKey := ok(Dev, "https://127.0.0.1:8443")
	wrongKey.Signer = clients[testpki.ECDSA].Key
	prodCA := ok(Production, "")
	prodCA.RootCAs = p.Pool()
	refused := []Config{
		ok(Dev, ""),
		ok(Dev, "https://example.com"),
		ok(Dev, "https://www1.agenciatributaria.gob.es"),
		ok(Dev, "https://10.0.0.1:8443"),
		ok(Dev, "https://127.0.0.2:8443"),
		ok(Dev, "https://localhost.example.com"),
		ok(Dev, "http://127.0.0.1:8443"),
		ok(Dev, "https://user@127.0.0.1:8443"),
		ok(Dev, "https://127.0.0.1:8443/otra/ruta"),
		ok(Dev, "https://127.0.0.1:8443?x=1"),
		ok(Production, "https://127.0.0.1:8443"),
		ok(Preproduction, "https://127.0.0.1:8443"),
		ok("staging", ""),
		noCA, noIdentity, wrongKey, prodCA,
	}
	for _, cfg := range refused {
		if _, err := New(cfg); !errors.Is(err, ErrConfig) {
			t.Errorf("%s %q: got %v", cfg.Environment, cfg.Endpoint, err)
		}
	}
}

// In a test binary, a test target sends the pre-production calls to a
// server on loopback; the real host is never named.
func TestPreproductionGoesToTheTestTarget(t *testing.T) {
	p := testPKI(t)
	c := clients[testpki.RSA]
	var path string
	s := server(t, func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		w.Write(soap.EncodeConsultaResponse(soap.ConsultaResponse{Code: soap.CodeOK}))
	})
	cl, err := New(Config{Environment: Preproduction, Chain: c.Chain(), Signer: c.Key,
		TestTarget: &TestTarget{Endpoint: s.URL, RootCAs: p.Pool()}})
	if err != nil {
		t.Fatal(err)
	}
	if got := cl.URL(soap.ServiceConsulta); !strings.HasPrefix(got, s.URL) {
		t.Fatalf("URL %s", got)
	}
	from, _ := soap.ParseDate("01-01-2026")
	to, _ := soap.ParseDate("31-01-2026")
	if _, err := cl.Consulta(context.Background(), soap.ConsultaRequest{NIF: holderNIF, TipoEnvio: soap.TipoTodos, Estado: soap.EstadoTodos, From: from, To: to}); err != nil {
		t.Fatal(err)
	}
	if path != PathConsulta {
		t.Fatalf("the test server saw %q", path)
	}

	refused := map[string]Config{
		"production":   {Environment: Production, TestTarget: &TestTarget{Endpoint: s.URL, RootCAs: p.Pool()}},
		"dev":          {Environment: Dev, Endpoint: s.URL, RootCAs: p.Pool(), TestTarget: &TestTarget{Endpoint: s.URL, RootCAs: p.Pool()}},
		"not loopback": {Environment: Preproduction, TestTarget: &TestTarget{Endpoint: PreproductionBaseURL, RootCAs: p.Pool()}},
		"no CA":        {Environment: Preproduction, TestTarget: &TestTarget{Endpoint: s.URL}},
	}
	for name, cfg := range refused {
		cfg.Chain, cfg.Signer = c.Chain(), c.Key
		if _, err := New(cfg); !errors.Is(err, ErrConfig) {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

func TestEnvironmentURLs(t *testing.T) {
	testPKI(t)
	c := clients[testpki.RSA]
	for env, want := range map[Environment]string{
		Production:    "https://www1.agenciatributaria.gob.es/wlpl/GNNO-JDIT/sede/descargas/ConsultaV1SOAP",
		Preproduction: "https://prewww1.aeat.es/wlpl/GNNO-JDIT/sede/descargas/ConsultaV1SOAP",
	} {
		cl, err := New(Config{Environment: env, Chain: c.Chain(), Signer: c.Key})
		if err != nil {
			t.Fatal(err)
		}
		if got := cl.URL(soap.ServiceConsulta); got != want {
			t.Errorf("%s: %s", env, got)
		}
	}
}
