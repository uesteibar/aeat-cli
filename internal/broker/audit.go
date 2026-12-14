package broker

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"sync"
	"time"
)

// auditResultOK is the result of a request that succeeded; otherwise the
// result is the error code.
const auditResultOK = "ok"

// Results of a connection that failed before a request.
const (
	auditHandshakeFailed = "handshake_failed"
	auditPeerUnknown     = "peer_unknown"
)

// auditCallerGone is the result of a verb that the broker stopped because
// its caller closed the connection.
const auditCallerGone = "caller_gone"

// maxAuditVerb bounds what a caller can put in the log as a verb.
const maxAuditVerb = 64

// auditEntry is one line of the audit log. It never holds a full NIF, a
// document or a key.
type auditEntry struct {
	Time      string  `json:"time"`
	Listener  string  `json:"listener"`
	Caller    string  `json:"caller,omitempty"`  // user name, remote caller name, or the fingerprint of an unknown key
	UID       *uint32 `json:"uid,omitempty"`     // local peers
	PID       int32   `json:"pid,omitempty"`     // local peers
	Process   string  `json:"process,omitempty"` // local peers: the command name of PID
	Remote    string  `json:"remote,omitempty"`  // network peers: address
	Key       string  `json:"key,omitempty"`     // network peers: certificate fingerprint
	Verb      string  `json:"verb,omitempty"`    // absent when the connection failed before a request
	ID        string  `json:"id,omitempty"`
	State     string  `json:"state,omitempty"` // the state of the item as the broker saw it before acting
	Result    string  `json:"result"`
	Step      string  `json:"step,omitempty"` // unexpected_page: where the Sede flow stopped
	AEATCode  string  `json:"aeat_code,omitempty"`
	Code      string  `json:"code,omitempty"`       // enrollment: the request code
	NIF       string  `json:"nif,omitempty"`        // NIF check: the masked NIF
	NIFResult string  `json:"nif_result,omitempty"` // NIF check: identified, not_identified or similar
	Model     string  `json:"model,omitempty"`      // declarations: the query; never the CSV
	Year      string  `json:"year,omitempty"`
	Period    string  `json:"period,omitempty"`
	// Certificate is the type of a certificate request; ID is its
	// reference. Never the code of the request (the CSV).
	Certificate string `json:"certificate,omitempty"`
	Holder      string `json:"holder"` // masked NIF of the certificate
}

// auditErrorEvery is the shortest time between two reports of lost lines.
const auditErrorEvery = time.Minute

type auditLog struct {
	mu   sync.Mutex
	w    io.Writer
	errs *log.Logger // standard error: where lost lines are reported
	now  func() time.Time

	lost    int       // lines lost since the last report
	lastErr error     // the error of the last lost line
	quiet   time.Time // no report before this time
}

func (a *auditLog) write(e auditEntry) {
	if len(e.Verb) > maxAuditVerb {
		e.Verb = e.Verb[:maxAuditVerb]
	}
	a.line(e)
}

// line writes v as one JSON line of the log. Markup is not escaped: the
// line of an unknown page is read as it is.
func (a *auditLog) line(v any) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, err := a.w.Write(b.Bytes()); err != nil {
		a.lost++
		a.lastErr = err
	}
	if now := a.now(); a.lost > 0 && !now.Before(a.quiet) {
		a.errs.Printf("audit log: %d %s lost, the last with: %v", a.lost, plural(a.lost, "line", "lines"), a.lastErr)
		a.lost, a.lastErr = 0, nil
		a.quiet = now.Add(auditErrorEvery)
	}
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
