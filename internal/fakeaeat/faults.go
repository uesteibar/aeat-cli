package fakeaeat

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/uesteibar/aeat-cli/internal/aeat"
	"github.com/uesteibar/aeat-cli/internal/soap"
)

// FaultKind is a way for the fake to fail.
type FaultKind string

const (
	FaultDelay     FaultKind = "delay"     // wait Delay, then answer normally
	FaultNoAnswer  FaultKind = "no_answer" // never answer; the client must time out
	FaultHTTP500   FaultKind = "http_500"  // HTTP 500 with a server SOAP fault
	FaultMalformed FaultKind = "malformed" // HTTP 200 with a body that is not XML
	FaultCode      FaultKind = "code"      // HTTP 200 with response code Code, for Consulta or Acceso
)

// malformedBody is the body of FaultMalformed.
const malformedBody = `<env:Envelope xmlns:env="http://schemas.xmlsoap.org/soap/envelope/"><env:Body><roto`

// Fault makes the next calls fail. An empty Operation matches every
// service. Count 0 means until the faults are cleared.
type Fault struct {
	Operation soap.Service `json:"operation,omitempty"`
	Kind      FaultKind    `json:"kind"`
	Delay     Duration     `json:"delay,omitempty"`
	Code      string       `json:"code,omitempty"` // FaultCode only: a code of Operation, not "00"
	Count     int          `json:"count,omitempty"`
}

// Duration is a time.Duration written as "300ms" in JSON.
type Duration time.Duration

func (d Duration) MarshalJSON() ([]byte, error) { return json.Marshal(time.Duration(d).String()) }

func (d *Duration) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	v, err := time.ParseDuration(s)
	if err != nil {
		return err
	}
	*d = Duration(v)
	return nil
}

func (f Fault) validate() error {
	switch f.Operation {
	case "", soap.ServiceConsulta, soap.ServiceAcceso, soap.ServiceAutorizados, soap.ServiceVNif, soap.ServiceConsultaExt, soap.ServiceReceipt, aeat.ServiceSede:
	default:
		return fmt.Errorf("fakeaeat: fault: operation %q", f.Operation)
	}
	switch f.Kind {
	case FaultDelay:
		if f.Delay <= 0 {
			return fmt.Errorf("fakeaeat: fault: a delay needs a positive delay")
		}
	case FaultCode:
		if f.Operation != soap.ServiceConsulta && f.Operation != soap.ServiceAcceso {
			return fmt.Errorf("fakeaeat: fault: a code needs operation %q or %q", soap.ServiceConsulta, soap.ServiceAcceso)
		}
		if message(f.Operation, f.Code) == "" {
			return fmt.Errorf("fakeaeat: fault: %q is not an error code of %s", f.Code, f.Operation)
		}
	case FaultNoAnswer, FaultHTTP500, FaultMalformed:
	case FaultSedeLabel, FaultSedeNoFirma, FaultSedeDeniedPDF, FaultSedePending, FaultSedeError, FaultSedeRefused, FaultSedeProcessing,
		FaultSedeAnswer, FaultSedeStatus, FaultSedeCollect, FaultSedeAnswer299, FaultSedeStatus299, FaultSedeCollect299:
		if f.Operation != aeat.ServiceSede {
			return fmt.Errorf("fakeaeat: fault: %s needs operation %q", f.Kind, aeat.ServiceSede)
		}
	case FaultSedeDenied:
		if f.Operation != aeat.ServiceSede || sedeDenials[f.Code] == "" {
			return fmt.Errorf("fakeaeat: fault: %s needs operation %q and code %s, %s or %s", f.Kind, aeat.ServiceSede, DenialDebts, DenialReturns, DenialBoth)
		}
	default:
		return fmt.Errorf("fakeaeat: fault: kind %q", f.Kind)
	}
	if f.Kind != FaultCode && f.Kind != FaultSedeDenied && f.Code != "" {
		return fmt.Errorf("fakeaeat: fault: code is for kind %q only", FaultCode)
	}
	if f.Count < 0 {
		return fmt.Errorf("fakeaeat: fault: count %d", f.Count)
	}
	return nil
}

// SetFault adds a fault. The first fault that matches a call applies.
func (s *Server) SetFault(f Fault) error {
	if err := f.validate(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.faults = append(s.faults, f)
	return nil
}

// ClearFaults removes every fault.
func (s *Server) ClearFaults() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.faults = nil
}

func (s *Server) takeFault(op soap.Service) (Fault, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, f := range s.faults {
		if f.Operation != "" && f.Operation != op || sedeFault(f.Kind) {
			continue
		}
		if f.Count > 0 {
			s.faults[i].Count--
			if s.faults[i].Count == 0 {
				s.faults = append(s.faults[:i], s.faults[i+1:]...)
			}
		}
		return f, true
	}
	return Fault{}, false
}

// apply runs the fault. It reports whether the call goes on normally. A
// FaultCode goes on: the service answers its code after it reads the request.
func (f Fault) apply(w http.ResponseWriter, r *http.Request) bool {
	switch f.Kind {
	case FaultCode:
		return true
	case FaultDelay:
		select {
		case <-time.After(time.Duration(f.Delay)):
			return true
		case <-r.Context().Done():
			return false
		}
	case FaultNoAnswer:
		waitForClose(r.Context())
	case FaultHTTP500:
		writeSOAP(w, http.StatusInternalServerError, soap.EncodeFault(soap.FaultServer, "Error interno del servidor de pruebas"))
	case FaultMalformed:
		writeSOAP(w, http.StatusOK, []byte(malformedBody))
	}
	return false
}
