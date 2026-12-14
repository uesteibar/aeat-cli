// Package aeat calls the AEAT web services for notifications over HTTPS with
// mutual TLS. The identity is a certificate chain and a crypto.Signer; the
// private key never leaves the Signer.
//
// Production and preproduction hosts are constants. The dev environment,
// used with the fake AEAT, takes its endpoint from the configuration, and
// only an https endpoint on a loopback host with its own CA is accepted.
package aeat

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/uesteibar/aeat-cli/internal/soap"
)

// Environment selects the AEAT hosts.
type Environment string

const (
	Production    Environment = "production"
	Preproduction Environment = "preproduction"
	Dev           Environment = "dev"
)

// Hosts and paths of the official document.
const (
	ProductionBaseURL    = "https://www1.agenciatributaria.gob.es"
	PreproductionBaseURL = "https://prewww1.aeat.es"

	PathConsulta    = "/wlpl/GNNO-JDIT/sede/descargas/ConsultaV1SOAP"
	PathAcceso      = "/wlpl/GNNO-JDIT/sede/descargas/AccesoV1SOAP"
	PathAutorizados = "/wlpl/GNNO-JDIT/sede/descargas/AutorizadosV1SOAP"
	PathConsultaExt = "/wlpl/SCEJ-MANT/ConsultaExt"
	PathVNif        = "/wlpl/BURT-JDIT/ws/VNifV2SOAP"

	// The receipt host takes no client certificate. In the dev
	// environment the fake AEAT stands in for it on the dev endpoint.
	ReceiptBaseURL = "https://www2.agenciatributaria.gob.es"
	PathReceipt    = "/wlpl/inwinvoc/es.aeat.dit.adu.eeca.catalogo.VisualizaSc"

	// refusedPath is in the redirect of ConsultaExt when the AEAT refuses
	// the certificate.
	refusedPath = "/errores/erro40"
)

// Limits of every call.
const (
	Timeout          = 30 * time.Second
	MaxResponseBytes = 32 << 20 // an Acceso response holds two PDFs in base64
	maxHeaderBytes   = 64 << 10
)

// loopbackHosts are the only hosts of a dev endpoint.
var loopbackHosts = []string{"127.0.0.1", "::1", "localhost"}

// Stable error codes of this package. The soap package has the others.
const (
	CodeHTTPStatus       = "http_status"
	CodeRedirect         = "redirect_refused"
	CodeResponseTooLarge = "response_too_large"
	CodeNetwork          = "network"
	// CodeCertificateRefused is the error page the AEAT redirects to when
	// it refuses the certificate outside SOAP.
	CodeCertificateRefused = "certificate_refused"
	CodeNotInPreproduction = "not_in_preproduction"
)

var (
	ErrConfig             = errors.New("aeat: invalid configuration")
	ErrResponseTooLarge   = errors.New("aeat: response too large")
	ErrCertificateRefused = errors.New("aeat: the AEAT refused the certificate")
	ErrNotInPreproduction = errors.New("aeat: the service does not exist in pre-production")
)

// StatusError is an HTTP status other than 200 without a SOAP fault.
type StatusError struct{ Status int }

func (e *StatusError) Error() string {
	return fmt.Sprintf("aeat: HTTP %d %s", e.Status, http.StatusText(e.Status))
}

// statusErrorPage is the status the AEAT gives its error pages. It is not a
// status of HTTP.
const statusErrorPage = 299

// ErrorPage says that the answer is an error page of the AEAT.
func (e *StatusError) ErrorPage() bool { return e.Status == statusErrorPage }

func (e *StatusError) StableCode() string {
	if e.Status >= 300 && e.Status < 400 {
		return CodeRedirect
	}
	return CodeHTTPStatus
}

type stableError struct {
	err  error
	code string
}

func (e *stableError) Error() string      { return e.err.Error() }
func (e *stableError) Unwrap() error      { return e.err }
func (e *stableError) StableCode() string { return e.code }

// Config of a Client.
type Config struct {
	Environment Environment
	Endpoint    string         // dev only: https://127.0.0.1:port
	RootCAs     *x509.CertPool // dev only, and required there
	Chain       []*x509.Certificate
	Signer      crypto.Signer
	// TestTarget sends the pre-production calls to a fake AEAT on
	// loopback. Only a test binary or a build with the aeattesthook tag
	// accepts it; any other build refuses the configuration.
	TestTarget *TestTarget
	// Trace, when set, sees every exchange once the call ends.
	Trace func(Exchange)
	// MaxCalls is the most calls of this client at the AEAT at the same
	// time, of every service together. The next call waits for a free
	// place, within its context. Zero is no limit.
	MaxCalls int
	// PerCallKey opens a new TLS connection for each call, so that the
	// key auth value of one call never serves another one. The Signer
	// then takes that value from the context of the call: see
	// ContextSigner.
	PerCallKey bool
}

// ContextSigner is a Signer that takes something of the call, such as the
// auth value of a key in a TPM, from the context of the TLS handshake.
type ContextSigner interface {
	ForContext(context.Context) crypto.Signer
}

// SchemeSigner is a Signer that signs only some TLS signature schemes.
// When none is RSA-PSS, an RSA key keeps the connection at TLS 1.2: TLS
// 1.3 signs with RSA-PSS only.
type SchemeSigner interface {
	SignatureSchemes() []tls.SignatureScheme
}

// Exchange is one call to the AEAT, as the SOAP trace keeps it.
type Exchange struct {
	Service  soap.Service
	URL      string
	Request  []byte
	Response []byte               // nil when no response came
	Status   int                  // HTTP status; 0 when no response came
	TLS      *tls.ConnectionState // nil when no response came
	Err      error                // the error of the call, if any
}

// HookFile names the fake AEAT of a build with the aeattesthook tag. A
// build without the tag never reads it.
const HookFile = "/etc/aeat-testhook.json"

// Hook is the content of HookFile.
type Hook struct {
	Endpoint string `json:"endpoint"` // https://<loopback host>:<port>
	CAPEM    string `json:"ca_pem"`   // the CA of the fake, in PEM
}

// TestTarget is a fake AEAT that stands in for the pre-production host.
type TestTarget struct {
	Endpoint string         // https://<loopback host>:<port>
	RootCAs  *x509.CertPool // the CA of the fake; required
}

// Client calls the three services. It is safe for concurrent use.
type Client struct{ *conn }

// ReadOnlyClient has Consulta and Autorizados only. Nothing outside this
// package can reach Acceso through it. The pre-production contract check
// uses it.
type ReadOnlyClient struct{ c *conn }

type conn struct {
	env         Environment
	base        string
	receiptBase string
	http        *http.Client
	transport   *http.Transport
	// receipt has no client certificate: the receipt host needs none.
	receipt *http.Client
	trace   func(Exchange)
	// places holds one value for each call in flight; nil is no limit.
	places chan struct{}
}

// enter takes a place for one call and gives the func that frees it. It
// waits while Config.MaxCalls calls are in flight, no longer than ctx.
func (c *conn) enter(ctx context.Context) (leave func(), err error) {
	if c.places == nil {
		return func() {}, nil
	}
	select {
	case c.places <- struct{}{}:
		return func() { <-c.places }, nil
	case <-ctx.Done():
		return nil, &stableError{fmt.Errorf("aeat: no free place for a call: %w", ctx.Err()), CodeNetwork}
	}
}

// New checks cfg and builds a client.
func New(cfg Config) (*Client, error) {
	c, err := newConn(cfg)
	if err != nil {
		return nil, err
	}
	return &Client{c}, nil
}

// NewReadOnly checks cfg and builds a read-only client.
func NewReadOnly(cfg Config) (*ReadOnlyClient, error) {
	c, err := newConn(cfg)
	if err != nil {
		return nil, err
	}
	return &ReadOnlyClient{c}, nil
}

func newConn(cfg Config) (*conn, error) {
	if cfg.Environment == Preproduction && cfg.TestTarget == nil {
		t, err := hookTarget()
		if err != nil {
			return nil, err
		}
		cfg.TestTarget = t
	}
	base, roots, err := baseURL(cfg)
	if err != nil {
		return nil, err
	}
	cert, err := clientCertificate(cfg.Chain, cfg.Signer)
	if err != nil {
		return nil, err
	}
	tlsConfig := &tls.Config{
		MinVersion: tls.VersionTLS12,
		MaxVersion: maxVersion(cert),
		RootCAs:    roots, // nil: the system roots
		GetClientCertificate: func(cri *tls.CertificateRequestInfo) (*tls.Certificate, error) {
			cs, ok := cfg.Signer.(ContextSigner)
			if !ok {
				return cert, nil
			}
			c := *cert
			c.PrivateKey = cs.ForContext(cri.Context())
			return &c, nil
		},
	}
	tr := transport(tlsConfig)
	tr.DisableKeepAlives = cfg.PerCallKey
	receiptBase := ReceiptBaseURL
	if cfg.Environment == Dev {
		receiptBase = base
	}
	var places chan struct{}
	if cfg.MaxCalls > 0 {
		places = make(chan struct{}, cfg.MaxCalls)
	}
	return &conn{
		env:         cfg.Environment,
		base:        base,
		receiptBase: receiptBase,
		transport:   tr,
		trace:       cfg.Trace,
		places:      places,
		http:        httpClient(tr),
		receipt:     httpClient(transport(&tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots})),
	}, nil
}

func transport(tlsConfig *tls.Config) *http.Transport {
	dialer := &net.Dialer{Timeout: Timeout}
	return &http.Transport{
		Proxy:                  nil, // never a proxy from the environment
		DialContext:            dialer.DialContext,
		TLSClientConfig:        tlsConfig,
		TLSHandshakeTimeout:    Timeout,
		ResponseHeaderTimeout:  Timeout,
		MaxResponseHeaderBytes: maxHeaderBytes,
		ForceAttemptHTTP2:      false,
		// A non-nil empty map turns HTTP/2 off: the AEAT speaks HTTP/1.1.
		TLSNextProto: map[string]func(string, *tls.Conn) http.RoundTripper{},
	}
}

// httpClient follows no redirect: a redirect is an answer to judge.
func httpClient(tr *http.Transport) *http.Client {
	return &http.Client{
		Transport: tr,
		Timeout:   Timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// baseURL returns the base of the services and the roots that verify the
// server; nil roots are the system roots.
func baseURL(cfg Config) (string, *x509.CertPool, error) {
	if cfg.TestTarget != nil && cfg.Environment != Preproduction {
		return "", nil, fmt.Errorf("%w: a test target stands in for pre-production only", ErrConfig)
	}
	switch cfg.Environment {
	case Production, Preproduction:
		if cfg.Endpoint != "" || cfg.RootCAs != nil {
			return "", nil, fmt.Errorf("%w: endpoint and CA are for the dev environment only", ErrConfig)
		}
		if cfg.Environment == Production {
			return ProductionBaseURL, nil, nil
		}
		if t := cfg.TestTarget; t != nil {
			return testTarget(t)
		}
		return PreproductionBaseURL, nil, nil
	case Dev:
		if !TestEnvironments() {
			return "", nil, fmt.Errorf("%w: the dev environment is not allowed in a release build", ErrConfig)
		}
		if cfg.RootCAs == nil {
			return "", nil, fmt.Errorf("%w: the dev environment needs its CA", ErrConfig)
		}
		base, err := devEndpoint(cfg.Endpoint)
		return base, cfg.RootCAs, err
	}
	return "", nil, fmt.Errorf("%w: unknown environment %q", ErrConfig, cfg.Environment)
}

// testTarget checks a fake AEAT that stands in for pre-production. Only a
// test binary or a test-hook build may use one: see TestEnvironments.
func testTarget(t *TestTarget) (string, *x509.CertPool, error) {
	if !TestEnvironments() {
		return "", nil, fmt.Errorf("%w: a test target in a release build", ErrConfig)
	}
	if t.RootCAs == nil {
		return "", nil, fmt.Errorf("%w: a test target needs its CA", ErrConfig)
	}
	base, err := devEndpoint(t.Endpoint)
	return base, t.RootCAs, err
}

// devEndpoint accepts https://<loopback host>[:port][/] and nothing else.
func devEndpoint(endpoint string) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" ||
		(u.Path != "" && u.Path != "/") {
		return "", fmt.Errorf("%w: the dev endpoint must be https://<loopback host>:<port>", ErrConfig)
	}
	host := strings.ToLower(u.Hostname())
	for _, h := range loopbackHosts {
		if host == h {
			return "https://" + strings.ToLower(u.Host), nil
		}
	}
	return "", fmt.Errorf("%w: the dev endpoint must be on 127.0.0.1, ::1 or localhost", ErrConfig)
}

func clientCertificate(chain []*x509.Certificate, signer crypto.Signer) (*tls.Certificate, error) {
	if len(chain) == 0 || signer == nil {
		return nil, fmt.Errorf("%w: no client certificate", ErrConfig)
	}
	pub, ok := signer.Public().(interface{ Equal(crypto.PublicKey) bool })
	if !ok || !pub.Equal(chain[0].PublicKey) {
		return nil, fmt.Errorf("%w: the key does not match the certificate", ErrConfig)
	}
	cert := &tls.Certificate{PrivateKey: signer, Leaf: chain[0]}
	for _, c := range chain {
		cert.Certificate = append(cert.Certificate, c.Raw)
	}
	if s, ok := signer.(SchemeSigner); ok {
		cert.SupportedSignatureAlgorithms = s.SignatureSchemes()
	}
	return cert, nil
}

// maxVersion is TLS 1.2 for an RSA key that cannot sign RSA-PSS, and no
// limit otherwise.
func maxVersion(cert *tls.Certificate) uint16 {
	if _, rsaKey := cert.Leaf.PublicKey.(*rsa.PublicKey); !rsaKey || cert.SupportedSignatureAlgorithms == nil {
		return 0
	}
	for _, s := range cert.SupportedSignatureAlgorithms {
		switch s {
		case tls.PSSWithSHA256, tls.PSSWithSHA384, tls.PSSWithSHA512:
			return 0
		}
	}
	return tls.VersionTLS12
}

// URL returns the address of a service.
func (c *conn) URL(s soap.Service) string {
	switch s {
	case soap.ServiceConsulta:
		return c.base + PathConsulta
	case soap.ServiceAcceso:
		return c.base + PathAcceso
	case soap.ServiceAutorizados:
		return c.base + PathAutorizados
	case soap.ServiceConsultaExt:
		return c.base + PathConsultaExt
	case soap.ServiceVNif:
		return c.base + PathVNif
	case soap.ServiceReceipt:
		return c.receiptBase + PathReceipt
	}
	return ""
}

// Consulta lists notifications and communications.
func (c *Client) Consulta(ctx context.Context, r soap.ConsultaRequest) (soap.ConsultaResponse, error) {
	return c.consulta(ctx, r)
}

// Acceso opens (C) or downloads (D) one item.
func (c *Client) Acceso(ctx context.Context, r soap.AccesoRequest) (soap.AccesoResponse, error) {
	body, err := soap.EncodeAcceso(r)
	if err != nil {
		return soap.AccesoResponse{}, err
	}
	return call(ctx, c.conn, c.soapRequest(soap.ServiceAcceso, body), soap.ParseAccesoResponse)
}

// ConsultaExt lists the holder's filings of one model, year and period.
// The CSV of each filing is a secret: the trace never sees it.
func (c *Client) ConsultaExt(ctx context.Context, q soap.DeclarationsQuery) ([]soap.Filing, error) {
	return c.consultaExt(ctx, q)
}

// VNif checks one NIF and name against the census.
func (c *Client) VNif(ctx context.Context, r soap.VNifRequest) (soap.VNifResponse, error) {
	return c.vnif(ctx, r)
}

// Receipt fetches the PDF of a filing by its CSV, from the receipt host
// and without the client certificate. The CSV never reaches the trace or
// an error. There is no receipt host in pre-production.
func (c *Client) Receipt(ctx context.Context, csv string) (_ []byte, err error) {
	if c.env == Preproduction {
		return nil, &stableError{ErrNotInPreproduction, CodeNotInPreproduction}
	}
	leave, err := c.enter(ctx)
	if err != nil {
		return nil, err
	}
	defer leave()
	r := request{service: soap.ServiceReceipt, method: http.MethodGet, url: c.URL(soap.ServiceReceipt) + "?" + soap.ReceiptQuery(csv)}
	ex := Exchange{Service: r.service, URL: c.URL(soap.ServiceReceipt) + "?" + soap.ReceiptQuery("") + soap.Redacted}
	if c.trace != nil {
		defer func() {
			ex.Err = err
			ex.Response = redactReceipt(ex.Response, csv)
			c.trace(ex)
		}()
	}
	resp, err := send(ctx, c.receipt, r, &ex)
	if err != nil {
		return nil, err
	}
	if resp.status != http.StatusOK {
		return nil, &StatusError{Status: resp.status}
	}
	return soap.ParseReceipt(resp.body)
}

// redactReceipt keeps a PDF out of the trace, and the CSV out of a page.
func redactReceipt(b []byte, csv string) []byte {
	if b == nil {
		return nil
	}
	if bytes.HasPrefix(b, []byte("%PDF")) {
		return fmt.Appendf(nil, "[PDF, %d bytes]", len(b))
	}
	for _, s := range []string{csv, url.QueryEscape(csv)} {
		b = bytes.ReplaceAll(b, []byte(s), []byte(soap.Redacted))
	}
	return b
}

// Consulta lists notifications and communications.
func (r *ReadOnlyClient) Consulta(ctx context.Context, req soap.ConsultaRequest) (soap.ConsultaResponse, error) {
	return r.c.consulta(ctx, req)
}

// ConsultaExt lists the holder's filings of one model, year and period.
func (r *ReadOnlyClient) ConsultaExt(ctx context.Context, q soap.DeclarationsQuery) ([]soap.Filing, error) {
	return r.c.consultaExt(ctx, q)
}

// VNif checks one NIF and name against the census.
func (r *ReadOnlyClient) VNif(ctx context.Context, req soap.VNifRequest) (soap.VNifResponse, error) {
	return r.c.vnif(ctx, req)
}

// Autorizados lists the people the holder may act for.
func (r *ReadOnlyClient) Autorizados(ctx context.Context) (soap.AutorizadosResponse, error) {
	return r.c.autorizados(ctx)
}

func (c *conn) consulta(ctx context.Context, r soap.ConsultaRequest) (soap.ConsultaResponse, error) {
	body, err := soap.EncodeConsulta(r)
	if err != nil {
		return soap.ConsultaResponse{}, err
	}
	return call(ctx, c, c.soapRequest(soap.ServiceConsulta, body), soap.ParseConsultaResponse)
}

func (c *conn) autorizados(ctx context.Context) (soap.AutorizadosResponse, error) {
	return call(ctx, c, c.soapRequest(soap.ServiceAutorizados, soap.EncodeAutorizados()), soap.ParseAutorizadosResponse)
}

func (c *conn) consultaExt(ctx context.Context, q soap.DeclarationsQuery) ([]soap.Filing, error) {
	body, err := soap.EncodeConsultaExt(q)
	if err != nil {
		return nil, err
	}
	r := request{service: soap.ServiceConsultaExt, method: http.MethodPost, url: c.URL(soap.ServiceConsultaExt),
		contentType: soap.FormContentType, body: body, redact: soap.RedactCSV, refusedAt: refusedPath}
	return call(ctx, c, r, soap.ParseConsultaExt)
}

func (c *conn) vnif(ctx context.Context, r soap.VNifRequest) (soap.VNifResponse, error) {
	body, err := soap.EncodeVNif(r)
	if err != nil {
		return soap.VNifResponse{}, err
	}
	return call(ctx, c, c.soapRequest(soap.ServiceVNif, body), soap.ParseVNifResponse)
}

// request is one HTTP request to the AEAT.
type request struct {
	service     soap.Service
	method      string
	url         string
	contentType string // empty: no body
	soapAction  bool
	referer     string // empty: no Referer header
	body        []byte
	// redact, when set, changes the response that the trace sees.
	redact func([]byte) []byte
	// refusedAt, when set, is part of the path of a redirect that means
	// the AEAT refused the certificate.
	refusedAt string
}

// soapRequest is a SOAP 1.1 call to a service.
func (c *conn) soapRequest(s soap.Service, payload []byte) request {
	return request{service: s, method: http.MethodPost, url: c.URL(s), contentType: soap.ContentType, soapAction: true, body: payload}
}

func call[T any](ctx context.Context, c *conn, r request, parse func([]byte) (T, error)) (_ T, err error) {
	var zero T
	// A call without a place has not gone to the AEAT: no trace of it.
	leave, err := c.enter(ctx)
	if err != nil {
		return zero, err
	}
	defer leave()
	ex := Exchange{Service: r.service, URL: r.url, Request: r.body}
	if c.trace != nil {
		defer func() {
			ex.Err = err
			if r.redact != nil && ex.Response != nil {
				ex.Response = r.redact(ex.Response)
			}
			c.trace(ex)
		}()
	}
	resp, err := send(ctx, c.http, r, &ex)
	if err != nil {
		return zero, err
	}
	switch {
	case resp.status == http.StatusOK:
		return parse(resp.body)
	case resp.status >= 300 && resp.status < 400:
		if r.refusedAt != "" && strings.Contains(resp.location, r.refusedAt) {
			return zero, &stableError{ErrCertificateRefused, CodeCertificateRefused}
		}
	default:
		var f *soap.Fault
		if _, err := parse(resp.body); errors.As(err, &f) {
			return zero, f
		}
	}
	return zero, &StatusError{Status: resp.status}
}

type response struct {
	status      int
	location    string
	contentType string
	body        []byte
}

// send makes one request and reads the response within the limits. It
// fills the status, TLS state and response of ex. Its errors never hold the
// URL, which may carry a secret.
func send(ctx context.Context, client *http.Client, r request, ex *Exchange) (response, error) {
	var body io.Reader
	if r.contentType != "" {
		body = bytes.NewReader(r.body)
	}
	req, err := http.NewRequestWithContext(ctx, r.method, r.url, body)
	if err != nil {
		return response{}, fmt.Errorf("aeat: bad request for %s", r.service)
	}
	if r.contentType != "" {
		req.Header.Set("Content-Type", r.contentType)
	}
	if r.soapAction {
		req.Header["SOAPAction"] = []string{`""`}
	}
	if r.referer != "" {
		req.Header.Set("Referer", r.referer)
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return response{}, &stableError{fmt.Errorf("aeat: %w", ctx.Err()), CodeNetwork}
		}
		var ue *url.Error
		if errors.As(err, &ue) {
			err = fmt.Errorf("aeat: %s %s: %w", r.method, r.service, ue.Err)
		}
		return response{}, &stableError{err, CodeNetwork}
	}
	defer resp.Body.Close()
	ex.Status, ex.TLS = resp.StatusCode, resp.TLS
	b, err := io.ReadAll(io.LimitReader(resp.Body, MaxResponseBytes+1))
	if err != nil {
		return response{}, &stableError{fmt.Errorf("aeat: reading the %s response: %w", r.service, err), CodeNetwork}
	}
	if len(b) > MaxResponseBytes {
		// The cut body is not for the trace: the cut may be inside a
		// document, where no redaction would know it.
		return response{}, &stableError{ErrResponseTooLarge, CodeResponseTooLarge}
	}
	ex.Response = b
	return response{status: resp.StatusCode, location: resp.Header.Get("Location"), contentType: resp.Header.Get("Content-Type"), body: b}, nil
}
