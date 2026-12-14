// Package fakeaeat is a fake of the three AEAT notification services for
// tests and development. It listens on loopback only, with mutual TLS on the
// same paths as the AEAT, and keeps its state in a JSON scenario with a
// settable clock. It is not the AEAT: see docs/dev/verification.md.
package fakeaeat

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/uesteibar/aeat-cli/internal/aeat"
	"github.com/uesteibar/aeat-cli/internal/fakeaeat/testpki"
	"github.com/uesteibar/aeat-cli/internal/nif"
	"github.com/uesteibar/aeat-cli/internal/p12"
	"github.com/uesteibar/aeat-cli/internal/soap"
)

// LoopbackAddr is the default address of both listeners: a free port.
const LoopbackAddr = "127.0.0.1:0"

const (
	maxRequestBytes   = 1 << 20
	maxControlBytes   = 4 << 20
	readHeaderTimeout = 10 * time.Second
)

// Results of a call in the call log, besides the response code.
const (
	ResultRevoked    = "revoked"
	ResultBadRequest = "bad_request"
	ResultFault      = "fault"
	ResultAbandoned  = "abandoned" // a held call that the client gave up
)

// Call is one request to a service. NIFs are masked.
type Call struct {
	Time       time.Time    `json:"time"`
	Operation  soap.Service `json:"operation"`
	Identifier string       `json:"identifier,omitempty"`
	HolderNIF  string       `json:"holder_nif"`
	NIF        string       `json:"nif,omitempty"`
	Result     string       `json:"result"`
}

// Options of a Server.
type Options struct {
	PKI         *testpki.PKI
	Revoked     []*testpki.Client // the server answers these with a 401 fault
	Scenario    *Scenario         // nil means Default()
	ServiceAddr string            // loopback only; default LoopbackAddr
	ControlAddr string            // loopback only; default LoopbackAddr
	OnCall      func(Call)        // optional, called after each call
	// Preproduction answers as the AEAT pre-production does where it
	// differs: VNifV2 is off there.
	Preproduction bool
}

// Server is a running fake AEAT.
type Server struct {
	opts    Options
	service *http.Server
	control *http.Server
	svcLn   net.Listener
	ctlLn   net.Listener
	revoked map[string]bool // serial numbers

	mu     sync.Mutex
	st     state
	now    time.Time
	calls  []Call
	faults []Fault
	gates  []*Gate
	// inFlight and peak count the requests of each service that are being
	// answered now, and the most at the same time.
	inFlight map[soap.Service]int
	peak     map[soap.Service]int
	// sede holds the certificate requests made on the fake Sede, and
	// sedeSessions the server side of each Sede cookie.
	sede         []CertificateRequest
	sedeSessions map[string]*sedeSession
}

// Start listens on both addresses and serves in the background.
func Start(o Options) (*Server, error) {
	if o.PKI == nil {
		return nil, errors.New("fakeaeat: no PKI")
	}
	sc := o.Scenario
	if sc == nil {
		sc = Default()
	}
	if err := sc.Validate(); err != nil {
		return nil, err
	}
	cert, err := o.PKI.ServerCertificate(time.Now())
	if err != nil {
		return nil, err
	}
	s := &Server{opts: o, revoked: map[string]bool{}, inFlight: map[soap.Service]int{}, peak: map[soap.Service]int{}, sedeSessions: map[string]*sedeSession{}}
	s.setScenario(sc.clone())
	for _, c := range o.Revoked {
		s.revoked[serialKey(c.Cert.SerialNumber)] = true
	}

	quiet := log.New(io.Discard, "", 0)
	s.service = &http.Server{
		Handler:           http.HandlerFunc(s.serve),
		ReadHeaderTimeout: readHeaderTimeout,
		ErrorLog:          quiet,
		// An expired or unknown client certificate fails here, in the
		// handshake, so it never reaches the handler. The certificate is
		// optional in the handshake because the receipt host, on the same
		// listener, takes none; serve refuses the other paths without one.
		TLSConfig: &tls.Config{
			MinVersion:   tls.VersionTLS12,
			Certificates: []tls.Certificate{cert},
			ClientAuth:   tls.VerifyClientCertIfGiven,
			ClientCAs:    o.PKI.Pool(),
		},
		TLSNextProto: map[string]func(*http.Server, *tls.Conn, http.Handler){}, // HTTP/1.1, as the AEAT
	}
	s.control = &http.Server{Handler: s.controlHandler(), ReadHeaderTimeout: readHeaderTimeout, ErrorLog: quiet}

	if s.svcLn, err = listenLoopback(o.ServiceAddr); err != nil {
		return nil, err
	}
	if s.ctlLn, err = listenLoopback(o.ControlAddr); err != nil {
		s.svcLn.Close()
		return nil, err
	}
	go s.service.ServeTLS(s.svcLn, "", "")
	go s.control.Serve(s.ctlLn)
	return s, nil
}

func listenLoopback(addr string) (net.Listener, error) {
	if addr == "" {
		addr = LoopbackAddr
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("fakeaeat: address %q: %w", addr, err)
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		return nil, fmt.Errorf("fakeaeat: address %q is not a loopback IP", addr)
	}
	return net.Listen("tcp", addr)
}

func serialKey(n *big.Int) string { return n.Text(16) }

// URL is the base URL of the services, for aeat.Config.Endpoint.
func (s *Server) URL() string { return "https://" + s.svcLn.Addr().String() }

// ControlURL is the base URL of the control endpoint.
func (s *Server) ControlURL() string { return "http://" + s.ctlLn.Addr().String() }

// Close stops both listeners and drops open connections.
func (s *Server) Close() error {
	return errors.Join(s.service.Close(), s.control.Close())
}

// LoadScenario replaces the state and sets the clock to the scenario's now.
func (s *Server) LoadScenario(sc *Scenario) error {
	if err := sc.Validate(); err != nil {
		return err
	}
	s.setScenario(sc.clone())
	return nil
}

func (s *Server) setScenario(sc *Scenario) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.st = state{sc: sc}
	s.now = sc.Now
	if s.now.IsZero() {
		s.now = time.Now()
	}
}

// SetClock sets the fake's time. It does not move by itself.
func (s *Server) SetClock(t time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.now = t
}

// Now returns the fake's time.
func (s *Server) Now() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.now
}

// Item returns the current state of an item.
func (s *Server) Item(id string) (Item, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.st.sc.Items, func(it Item) bool { return it.ID == id })
	if i < 0 {
		return Item{}, false
	}
	return s.st.sc.Items[i], true
}

// Calls returns the call log.
func (s *Server) Calls() []Call {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.calls)
}

// PeakInFlight is the most requests of op that the fake answered at the
// same time.
func (s *Server) PeakInFlight(op soap.Service) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.peak[op]
}

// enter counts one request of op as in flight until the returned func.
func (s *Server) enter(op soap.Service) (leave func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.inFlight[op]++
	s.peak[op] = max(s.peak[op], s.inFlight[op])
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.inFlight[op]--
	}
}

// ClearCalls empties the call log.
func (s *Server) ClearCalls() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = nil
}

func (s *Server) record(c Call) {
	s.mu.Lock()
	c.Time = s.now
	s.calls = append(s.calls, c)
	s.mu.Unlock()
	if s.opts.OnCall != nil {
		s.opts.OnCall(c)
	}
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	var op soap.Service
	switch r.URL.Path {
	case aeat.PathConsulta:
		op = soap.ServiceConsulta
	case aeat.PathAcceso:
		op = soap.ServiceAcceso
	case aeat.PathAutorizados:
		op = soap.ServiceAutorizados
	case aeat.PathVNif:
		op = soap.ServiceVNif
	case aeat.PathConsultaExt:
		op = soap.ServiceConsultaExt
	case aeat.PathReceipt:
		s.serveReceipt(w, r)
		return
	default:
		if SedeIsPath(r.URL.Path) {
			defer s.enter(aeat.ServiceSede)()
			s.serveSede(w, r)
			return
		}
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	defer s.enter(op)()
	if len(r.TLS.PeerCertificates) == 0 {
		s.record(Call{Operation: op, Result: ResultBadRequest})
		http.Error(w, "a client certificate is required", http.StatusForbidden)
		return
	}
	leaf := r.TLS.PeerCertificates[0]
	holder := p12.HolderNIF(leaf)
	call := Call{Operation: op, HolderNIF: nif.Mask(holder)}

	if s.revoked[serialKey(leaf.SerialNumber)] {
		call.Result = ResultRevoked
		s.record(call)
		writeSOAP(w, http.StatusUnauthorized, soap.EncodeFault(soap.FaultClient, soap.RevokedFaultString))
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxRequestBytes))
	if err != nil {
		return
	}
	if g := s.gate(op); g != nil {
		g.arrived <- struct{}{}
		select {
		case <-g.open:
		case <-r.Context().Done():
			call.Result = ResultAbandoned
			s.record(call)
			g.abandoned <- struct{}{}
			return
		}
	}
	f, faulted := s.takeFault(op)
	if faulted && !f.apply(w, r) {
		call.Result = ResultFault + ":" + string(f.Kind)
		s.record(call)
		if f.Kind == FaultNoAnswer {
			// Returning would send an empty 200 as the client hangs up, and
			// a client whose deadline has just ended may still read it.
			panic(http.ErrAbortHandler)
		}
		return
	}
	if op == soap.ServiceVNif && s.opts.Preproduction {
		call.Result = ResultFault
		s.record(call)
		writeSOAP(w, http.StatusInternalServerError, soap.EncodeFault(soap.FaultServer, soap.VNifPreproductionFault))
		return
	}
	code := ""
	if faulted && f.Kind == FaultCode {
		code = f.Code
	}

	var resp []byte
	s.mu.Lock()
	switch op {
	case soap.ServiceConsulta:
		var req soap.RawConsultaRequest
		if req, err = soap.ParseConsultaRequest(body); err == nil {
			call.NIF = nif.Mask(req.Nif)
			out := soap.ConsultaResponse{Code: code, Message: message(op, code)}
			if code == "" {
				out = s.st.consulta(holder, req)
			}
			call.Result, resp = out.Code, soap.EncodeConsultaResponse(out)
		}
	case soap.ServiceAcceso:
		var req soap.RawAccesoRequest
		if req, err = soap.ParseAccesoRequest(body); err == nil {
			call.Identifier = req.NumeroCertificado
			out := soap.AccesoResponse{NumeroCertificado: req.NumeroCertificado, Code: code, Message: message(op, code)}
			if code == "" {
				out = s.st.acceso(holder, req, s.now)
			}
			call.Result, resp = out.Code, soap.EncodeAccesoResponse(out)
		}
	case soap.ServiceAutorizados:
		if err = soap.ParseAutorizadosRequest(body); err == nil {
			out := s.st.autorizados(holder)
			call.Result, resp = out.Code, soap.EncodeAutorizadosResponse(out)
		}
	case soap.ServiceVNif:
		var req soap.VNifRequest
		if req, err = soap.ParseVNifRequest(body); err == nil {
			call.NIF = nif.Mask(req.NIF)
			result, text, name := s.st.vnif(req)
			call.Result, resp = string(result), soap.EncodeVNifResponse(req.NIF, name, text)
		}
	case soap.ServiceConsultaExt:
		var q soap.DeclarationsQuery
		if q, err = soap.ParseConsultaExtRequest(body); err == nil {
			call.NIF = nif.Mask(q.NIF)
			call.Identifier = strings.TrimSpace(q.Model + " " + q.Year + " " + q.Period)
			filings, errText, result := s.st.consultaExt(holder, q)
			call.Result, resp = result, soap.EncodeConsultaExtResponse(filings, errText)
		}
	}
	s.mu.Unlock()

	if err != nil {
		call.Result = ResultBadRequest
		s.record(call)
		writeSOAP(w, http.StatusInternalServerError, soap.EncodeFault(soap.FaultClient, "Peticion no valida"))
		return
	}
	s.record(call)
	writeSOAP(w, http.StatusOK, resp)
}

// serveReceipt stands in for the receipt host: a GET by CSV, with no
// client certificate. It answers a PDF, or the page of an unknown CSV.
func (s *Server) serveReceipt(w http.ResponseWriter, r *http.Request) {
	call := Call{Operation: soap.ServiceReceipt}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	q := r.URL.Query()
	csv := q.Get("CSV")
	if len(r.TLS.PeerCertificates) > 0 || q.Get("COMPLETA") != "SI" || q.Get("ORIGEN") != "D" || csv == "" {
		call.Result = ResultBadRequest
		s.record(call)
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if f, faulted := s.takeFault(soap.ServiceReceipt); faulted && !f.apply(w, r) {
		call.Result = ResultFault + ":" + string(f.Kind)
		s.record(call)
		return
	}
	s.mu.Lock()
	pdf, ok := s.st.receipt(csv)
	s.mu.Unlock()
	if !ok {
		call.Result = soap.CodeReceiptNotFound
		s.record(call)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		io.WriteString(w, pageNoCSV)
		return
	}
	call.Result = msgOK
	s.record(call)
	w.Header().Set("Content-Type", "application/pdf")
	w.Write(pdf)
}

func writeSOAP(w http.ResponseWriter, status int, body []byte) {
	w.Header().Set("Content-Type", soap.ContentType)
	w.WriteHeader(status)
	w.Write(body)
}

func (s *Server) controlHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /clock", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Now time.Time `json:"now"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		if body.Now.IsZero() {
			http.Error(w, "now is required (RFC 3339)", http.StatusBadRequest)
			return
		}
		s.SetClock(body.Now)
		writeJSON(w, map[string]time.Time{"now": s.Now()})
	})
	mux.HandleFunc("POST /scenario", func(w http.ResponseWriter, r *http.Request) {
		var sc Scenario
		if !readJSON(w, r, &sc) {
			return
		}
		if err := s.LoadScenario(&sc); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /calls", func(w http.ResponseWriter, r *http.Request) {
		calls := s.Calls()
		if calls == nil {
			calls = []Call{}
		}
		writeJSON(w, calls)
	})
	mux.HandleFunc("DELETE /calls", func(w http.ResponseWriter, r *http.Request) {
		s.ClearCalls()
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /faults", func(w http.ResponseWriter, r *http.Request) {
		var f Fault
		if !readJSON(w, r, &f) {
			return
		}
		if err := s.SetFault(f); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("DELETE /faults", func(w http.ResponseWriter, r *http.Request) {
		s.ClearFaults()
		w.WriteHeader(http.StatusNoContent)
	})
	return mux
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(io.LimitReader(r.Body, maxControlBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		http.Error(w, "bad JSON: "+err.Error(), http.StatusBadRequest)
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

// waitForClose blocks until the request ends, for FaultNoAnswer.
func waitForClose(ctx context.Context) { <-ctx.Done() }
