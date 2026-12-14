// Package proto is the JSON protocol between the aeat CLI and the broker.
// One connection carries one request and one response. The same messages go
// over the Unix socket, the admin socket and the network listener.
//
// docs/json-contract.md describes every verb, field and error code. Field
// names are part of the contract: change them only with a new Version.
package proto

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
)

// Version of the protocol. A peer refuses any other version.
const Version = 1

// Size limits of one message.
const (
	MaxRequestBytes  = 64 << 10
	MaxResponseBytes = 96 << 20 // a document response holds two PDFs in base64
)

// Verbs for callers.
const (
	VerbList       = "notifications.list"
	VerbShow       = "notifications.show"
	VerbDownload   = "notifications.download"
	VerbComparecer = "notifications.comparecer"
	VerbStatus     = "status"
	VerbPolicy     = "policy"
	// VerbLock makes the broker forget the password it keeps for the
	// caller.
	VerbLock   = "lock"
	VerbEnroll = "enroll.request" // network listener only, also for unknown keys
	VerbReveal = "enroll.reveal"  // network listener only, also for unknown keys

	VerbDeclarationsList    = "declarations.list"
	VerbDeclarationsReceipt = "declarations.receipt"
	VerbNIFCheck            = "nif.check"

	// VerbCertificatesRequest asks the Sede for a tax certificate of the
	// holder. The switch certificates.request turns it on.
	VerbCertificatesRequest = "certificates.request"
	// VerbCertificatesDownload collects a certificate requested before. It
	// only reads, so the switch does not apply.
	VerbCertificatesDownload = "certificates.download"
)

// CertificatesPerDay is the most certificate requests a day, of every
// caller together.
const CertificatesPerDay = 10

// Verbs of the admin socket.
const (
	VerbAdminPending = "admin.enroll.list"
	VerbAdminApprove = "admin.enroll.approve"
	VerbAdminReload  = "admin.reload"
	// VerbAdminSelftest makes one read-only Consulta of the pending
	// notifications: setup proves the installed broker with it.
	VerbAdminSelftest = "admin.selftest"
	// VerbAdminCensusName checks the holder NIF with the name of the
	// certificate once: setup keeps the census name it learns.
	VerbAdminCensusName = "admin.census_name"
)

// Error codes. The CLI adds broker_down, not_set_up, broker_untrusted and
// session_needs_group, which happen before a broker answers.
const (
	CodeInvalidArgument    = "invalid_argument"
	CodeUnsupportedVersion = "unsupported_version"
	CodeNotCaller          = "not_caller"
	// CodeSessionNeedsGroup: the user is a caller, but this process
	// started before the user got the group of the socket. CLI only.
	CodeSessionNeedsGroup = "session_needs_group"
	CodeNotAdmin          = "not_admin"
	CodeComparecerOff     = "comparecer_off"
	CodeNotOpened         = "not_opened"
	CodeAlreadyOpened     = "already_opened"
	CodeNotNotification   = "not_a_notification"
	CodeRateLimited       = "rate_limited"
	CodeNotFound          = "not_found"
	CodeBrokerDown        = "broker_down"
	CodeNotSetUp          = "not_set_up"
	CodeBrokerUntrusted   = "broker_untrusted"
	CodeAEATError         = "aeat_error"
	CodeAEATUnreachable   = "aeat_unreachable"
	CodeCertRejected      = "cert_rejected"
	CodeInternal          = "internal"
	// CodeCensusNameMismatch: the AEAT did not take the census name with
	// the holder NIF (declarations).
	CodeCensusNameMismatch = "census_name_mismatch"
	// CodeModelNotSupported: the AEAT gives no filings of this model.
	CodeModelNotSupported = "model_not_supported"
	// CodeUnexpected: the AEAT answered in a shape or with a value the
	// broker does not know.
	CodeUnexpected = "unexpected_response"
	// CodeNotInPreproduction: the AEAT has no such service in
	// pre-production; nothing was sent.
	CodeNotInPreproduction = "not_available_in_preproduction"
	// CodeNotAllowed: the policy of the broker turns the verb off.
	CodeNotAllowed = "not_allowed"
	// CodeCertificatesRequestOff: certificate requests are off on this
	// broker; nothing reached the AEAT.
	CodeCertificatesRequestOff = "certificates_request_off"
	// CodeCertificateDenied: the AEAT refused the certificate, for example
	// for debts; AEATMessage has its reason.
	CodeCertificateDenied = "certificate_denied"
	// CodeCertificateRefused: the AEAT answered the request with a message
	// in place of the page to sign. Nothing was sent.
	CodeCertificateRefused = "certificate_refused"
	// CodeUnexpectedPage: a Sede page is not as the broker knows it (a
	// format change); the broker stopped before the next step.
	CodeUnexpectedPage = "unexpected_page"
	// CodeApprovalRequired: the broker asks for a password at each use,
	// and the request has none. Nothing reached the AEAT.
	CodeApprovalRequired = "approval_required"
	// CodeApprovalWrong: the TPM refused the password. Nothing reached
	// the AEAT.
	CodeApprovalWrong = "approval_wrong"
	// CodeTPMLockedOut: the TPM refuses every password for a while after
	// too many wrong ones. RetryAfterSeconds is the wait, when known.
	CodeTPMLockedOut = "tpm_locked_out"
)

// Values of StatusResult.Approval.
const (
	ApprovalAgent = "agent" // the broker signs on its own
	ApprovalHuman = "human" // each use needs the password
)

// Exit codes of the CLI.
const (
	ExitOK       = 0
	ExitInternal = 1 // internal error, or an error code this CLI does not know
	ExitUsage    = 2 // bad command line or invalid argument
	ExitDenied   = 3 // the policy of the broker refused the request
	ExitNotFound = 4 // no such item
	ExitBroker   = 5 // no broker, broker down or not trusted
	ExitAEAT     = 6 // the AEAT answered with an error, or could not be reached
	// ExitNew is a success of aeat notifications check that reports new or
	// expiring items. It is far from the error codes, so a script can tell
	// them apart.
	ExitNew = 10
)

var exitCodes = map[string]int{
	CodeInvalidArgument:    ExitUsage,
	CodeUnsupportedVersion: ExitUsage,
	CodeNotCaller:          ExitDenied,
	CodeSessionNeedsGroup:  ExitDenied,
	CodeNotAdmin:           ExitDenied,
	CodeComparecerOff:      ExitDenied,
	CodeNotOpened:          ExitDenied,
	CodeAlreadyOpened:      ExitDenied,
	CodeNotNotification:    ExitDenied,
	CodeRateLimited:        ExitDenied,
	CodeNotFound:           ExitNotFound,
	CodeBrokerDown:         ExitBroker,
	CodeNotSetUp:           ExitBroker,
	CodeBrokerUntrusted:    ExitBroker,
	CodeAEATError:          ExitAEAT,
	CodeAEATUnreachable:    ExitAEAT,
	CodeCertRejected:       ExitAEAT,
	CodeInternal:           ExitInternal,
	CodeCensusNameMismatch: ExitAEAT,
	CodeModelNotSupported:  ExitAEAT,
	CodeUnexpected:         ExitAEAT,
	CodeNotInPreproduction: ExitDenied,
	CodeNotAllowed:         ExitDenied,

	CodeCertificatesRequestOff: ExitDenied,
	CodeCertificateDenied:      ExitAEAT,
	CodeCertificateRefused:     ExitAEAT,
	CodeUnexpectedPage:         ExitAEAT,

	CodeApprovalRequired: ExitDenied,
	CodeApprovalWrong:    ExitDenied,
	CodeTPMLockedOut:     ExitDenied,
}

// Codes is every error code of the protocol, sorted.
func Codes() []string {
	return slices.Sorted(maps.Keys(exitCodes))
}

// ExitCode is the exit code of the CLI for an error code.
func ExitCode(code string) int {
	if c, ok := exitCodes[code]; ok {
		return c
	}
	return ExitInternal
}

// Request is one call.
type Request struct {
	V    int             `json:"v"`
	Verb string          `json:"verb"`
	Args json.RawMessage `json:"args,omitempty"`
	// Approval is the password of a broker that asks for one at each
	// use. The CLI reads it from the terminal, never from argv, the
	// environment or stdin.
	Approval *Approval `json:"approval,omitempty"`
}

// Approval authorizes one use of a key that needs a password.
type Approval struct {
	Password string `json:"password"`
	// RememberSeconds keeps the password in the memory of the broker for
	// this caller, at most MaxRememberSeconds. Zero: this call only.
	RememberSeconds int `json:"remember_seconds,omitempty"`
}

// MaxRememberSeconds is the longest a broker keeps a password.
const MaxRememberSeconds = 3600

// NewRequest builds a request with args encoded. args may be nil.
func NewRequest(verb string, args any) (Request, error) {
	r := Request{V: Version, Verb: verb}
	if args != nil {
		b, err := json.Marshal(args)
		if err != nil {
			return r, err
		}
		r.Args = b
	}
	return r, nil
}

// Response is the answer to one request. Exactly one of Result and Error is
// set, as OK says.
type Response struct {
	V        int             `json:"v"`
	OK       bool            `json:"ok"`
	Result   json.RawMessage `json:"result,omitempty"`
	Error    *Error          `json:"error,omitempty"`
	Warnings []Warning       `json:"warnings,omitempty"`
}

// Error is a refusal or a failure.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`

	ID                string `json:"id,omitempty"`                  // the item, when the error is about one
	Caller            string `json:"caller,omitempty"`              // not_caller, session_needs_group: the user or key
	Comparecer        string `json:"comparecer,omitempty"`          // not_opened: the state of the switch
	AEATCode          string `json:"aeat_code,omitempty"`           // aeat_error: CodRespuesta, for example "07"
	AEATMessage       string `json:"aeat_message,omitempty"`        // aeat_error: the text of the AEAT
	Detail            string `json:"detail,omitempty"`              // a stable sub-code, for example "timeout"
	Step              string `json:"step,omitempty"`                // unexpected_page: where the Sede flow stopped
	RetryAfterSeconds int    `json:"retry_after_seconds,omitempty"` // rate_limited
	RetryAt           string `json:"retry_at,omitempty"`            // rate_limited by the NIF check limits: RFC 3339
}

// Values of Error.Detail besides the stable codes of the AEAT client
// (aeat_error).
const (
	DetailTimeout       = "timeout"         // aeat_unreachable: no answer in time
	DetailNetwork       = "network"         // aeat_unreachable: no connection
	DetailRequests      = "requests"        // rate_limited: too many requests
	DetailEnrollments   = "enrollments"     // rate_limited: too many enrollment requests
	DetailNIFChecks     = "nif_check"       // rate_limited: the hourly or daily NIF checks are spent; not_allowed: the NIF check is off
	DetailCertificates  = "certificates"    // rate_limited: the certificate requests of the day are spent
	DetailNoBroker      = "no_broker"       // not_set_up: no broker is configured, as opposed to a broken configuration
	DetailSedeErrorPage = "sede_error_page" // aeat_error: the Sede answered its error page
	DetailKeychain      = "keychain"        // approval_wrong or internal: the key is in a macOS keychain
	DetailTPM           = "tpm"             // approval_wrong or internal: the key is in a TPM
	DetailFutureDate    = "future_date"     // invalid_argument: a date is after today
	DetailDatesReversed = "dates_reversed"  // invalid_argument: to is before from
	DetailRangeTooLong  = "range_too_long"  // invalid_argument: more days than the AEAT accepts
)

func (e *Error) Error() string {
	if e.Message == "" {
		return e.Code
	}
	return e.Code + ": " + e.Message
}

// Errorf builds an Error with a formatted message.
func Errorf(code, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// Warning is information that does not stop the request.
type Warning struct {
	Code     string `json:"code"`
	Message  string `json:"message"`
	NotAfter string `json:"not_after,omitempty"` // cert_expiring: YYYY-MM-DD
	DaysLeft *int   `json:"days_left,omitempty"` // cert_expiring
}

// WarningCertExpiring: the certificate of the broker expires in less than
// CertWarningDays days.
const (
	WarningCertExpiring = "cert_expiring"
	CertWarningDays     = 30
)

// Success builds a response with result encoded.
func Success(result any) (Response, error) {
	b, err := json.Marshal(result)
	if err != nil {
		return Response{}, err
	}
	return Response{V: Version, OK: true, Result: b}, nil
}

// Fail builds an error response.
func Fail(e *Error) Response { return Response{V: Version, Error: e} }

// ReadRequest reads and checks one request. Its errors are *Error.
func ReadRequest(r io.Reader) (Request, error) {
	var req Request
	if err := decodeStrict(r, MaxRequestBytes, &req); err != nil {
		return req, err
	}
	if req.V != Version {
		return req, Errorf(CodeUnsupportedVersion, "protocol version %d, want %d", req.V, Version)
	}
	if req.Verb == "" {
		return req, Errorf(CodeInvalidArgument, "the request has no verb")
	}
	if len(req.Args) > 0 && !bytes.HasPrefix(bytes.TrimSpace(req.Args), []byte("{")) {
		return req, Errorf(CodeInvalidArgument, "args must be an object")
	}
	return req, nil
}

// DecodeArgs decodes the arguments into v. Unknown fields are an error.
func (r Request) DecodeArgs(v any) error {
	if len(r.Args) == 0 {
		return nil
	}
	return decodeStrict(bytes.NewReader(r.Args), MaxRequestBytes, v)
}

// WriteRequest writes one request.
func WriteRequest(w io.Writer, r Request) error { return json.NewEncoder(w).Encode(r) }

// WriteResponse writes one response.
func WriteResponse(w io.Writer, r Response) error {
	r.V = Version
	return json.NewEncoder(w).Encode(r)
}

// ReadResponse reads one response of at most limit bytes.
func ReadResponse(r io.Reader, limit int64) (Response, error) {
	var resp Response
	if err := decodeStrict(r, limit, &resp); err != nil {
		return resp, err
	}
	if resp.V != Version {
		return resp, Errorf(CodeUnsupportedVersion, "protocol version %d, want %d", resp.V, Version)
	}
	if !resp.OK && resp.Error == nil {
		return resp, Errorf(CodeInternal, "a failed response without an error")
	}
	return resp, nil
}

func decodeStrict(r io.Reader, limit int64, v any) error {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return Errorf(CodeInvalidArgument, "read: %v", err)
	}
	if int64(len(data)) > limit {
		return Errorf(CodeInvalidArgument, "the message is larger than %d bytes", limit)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return Errorf(CodeInvalidArgument, "invalid JSON: %v", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return Errorf(CodeInvalidArgument, "data after the JSON value")
	}
	return nil
}

// Arguments of the verbs.

// ListArgs of notifications.list. Dates are YYYY-MM-DD. Without dates the
// broker lists the last 90 days.
type ListArgs struct {
	Pending bool   `json:"pending,omitempty"`
	Type    string `json:"type,omitempty"` // "n", "c" or "all" (default)
	From    string `json:"from,omitempty"`
	To      string `json:"to,omitempty"`
}

// Values of ListArgs.Type.
const (
	TypeNotifications  = "n"
	TypeCommunications = "c"
	TypeAll            = "all"
)

// ItemArgs of notifications.show, download and comparecer.
type ItemArgs struct {
	ID string `json:"id"`
}

// EnrollArgs of enroll.request: who asks, as the agent machine says. With a
// commitment it starts a new request; without one it asks about the request
// of the key.
type EnrollArgs struct {
	Host       string `json:"host"`
	User       string `json:"user"`
	Commitment string `json:"commitment,omitempty"` // hex SHA-256 of the agent nonce
}

// RevealArgs of enroll.reveal: the agent nonce, in hex, sent only after the
// broker nonce is known.
type RevealArgs struct {
	Nonce string `json:"nonce"`
}

// ApproveArgs of admin.enroll.approve.
type ApproveArgs struct {
	Code string `json:"code"`
}

// Results of the verbs.

// Values of Item.Type.
const (
	KindNotification  = "notification"
	KindCommunication = "communication"
)

// Values of Item.State.
const (
	StatePending  = "pending"  // not opened; for a notification, inside its 10-day period
	StateRejected = "rejected" // a notification not opened after its 10-day period: by law it counts as rejected
	StateAccessed = "accessed" // opened
)

// Item is the public data of a notification or a communication.
type Item struct {
	ID            string    `json:"id"`
	Type          string    `json:"type"`
	State         string    `json:"state"`
	Subject       string    `json:"subject"`
	MadeAvailable string    `json:"made_available"` // RFC 3339
	Holder        string    `json:"holder"`         // masked NIF
	Recipient     string    `json:"recipient,omitempty"`
	Role          string    `json:"role,omitempty"`
	Deadline      *Deadline `json:"deadline,omitempty"` // notifications that are not opened
}

// Deadline of a notification that is not opened (Ley 39/2015, article 43.2).
type Deadline struct {
	LastDay  string `json:"last_day"`  // YYYY-MM-DD, the last day to open it
	DaysLeft int    `json:"days_left"` // 0 on the last day, negative after it
}

// ListResult of notifications.list.
type ListResult struct {
	From  string `json:"from"`
	To    string `json:"to"`
	Items []Item `json:"items"`
	// Environment is "preproduction" when the broker talks to the AEAT
	// test environment; absent otherwise.
	Environment string `json:"environment,omitempty"`
}

// DocumentResult of notifications.download and notifications.comparecer.
type DocumentResult struct {
	Item        Item      `json:"item"`
	Metadata    *Metadata `json:"metadata,omitempty"`
	Document    []byte    `json:"document_pdf"`              // base64 in JSON
	Certificate []byte    `json:"certificate_pdf,omitempty"` // the certificate of the act, base64
}

// Metadata is the private data of an item that Acceso returns. NIFs are
// masked.
type Metadata struct {
	ProcedureHolder     string `json:"procedure_holder,omitempty"`
	ProcedureHolderName string `json:"procedure_holder_name,omitempty"`
	Holder              string `json:"holder,omitempty"`
	HolderName          string `json:"holder_name,omitempty"`
	Recipient           string `json:"recipient,omitempty"`
	RecipientName       string `json:"recipient_name,omitempty"`
	Issued              string `json:"issued,omitempty"`   // RFC 3339
	Accessed            string `json:"accessed,omitempty"` // RFC 3339
	OfficeCode          string `json:"office_code,omitempty"`
	Office              string `json:"office,omitempty"`
	OfficeAddress       string `json:"office_address,omitempty"`
	Application         string `json:"application,omitempty"`
	Concept             string `json:"concept,omitempty"`
	ProcedureCode       string `json:"procedure_code,omitempty"`
	Procedure           string `json:"procedure,omitempty"`
	Year                string `json:"year,omitempty"`
	Model               string `json:"model,omitempty"`
	Period              string `json:"period,omitempty"`
	AmountCents         string `json:"amount_cents,omitempty"`
	DocumentCSV         string `json:"document_csv,omitempty"`
	CertificateCSV      string `json:"certificate_csv,omitempty"`
}

// Certificate describes the certificate of the broker without secrets.
type Certificate struct {
	HolderName string `json:"holder_name"`
	Holder     string `json:"holder"` // masked NIF
	Issuer     string `json:"issuer"`
	KeyType    string `json:"key_type"`
	NotAfter   string `json:"not_after"` // YYYY-MM-DD
	DaysLeft   int    `json:"days_left"`
}

// StatusResult of status.
type StatusResult struct {
	Version     string `json:"version"`
	Environment string `json:"environment"`
	Caller      string `json:"caller"`
	Comparecer  string `json:"comparecer"`
	// Certificates is the switch certificates.request: "off" or "on".
	Certificates string      `json:"certificates"`
	Certificate  Certificate `json:"certificate"`
	// Approval is ApprovalAgent or ApprovalHuman.
	Approval string `json:"approval"`
}

// LockResult of lock.
type LockResult struct {
	Forgotten bool `json:"forgotten"` // the broker kept a password of the caller
}

// PolicyResult of policy.
type PolicyResult struct {
	Comparecer        string `json:"comparecer"`          // "off" or "on"
	Download          string `json:"download"`            // "opened_only"
	RequestsPerMinute int    `json:"requests_per_minute"` // for each caller
	NIFCheck          string `json:"nif_check"`           // "off" or "on"
	NIFChecksPerHour  int    `json:"nif_checks_per_hour"` // for all callers together
	NIFChecksPerDay   int    `json:"nif_checks_per_day"`  // for all callers together
	// CertificatesRequest is the switch certificates.request: "off" or "on".
	CertificatesRequest string   `json:"certificates_request"`
	CertificatesPerDay  int      `json:"certificates_per_day"` // for all callers together
	Verbs               []string `json:"verbs"`
}

// DownloadOpenedOnly is the only download rule: communications and opened
// notifications.
const DownloadOpenedOnly = "opened_only"

// Values of EnrollResult.State.
const (
	EnrollPending  = "pending"
	EnrollApproved = "approved"
)

// EnrollResult of enroll.request and enroll.reveal. The broker never sends
// its code: the agent shows the code it computed itself.
type EnrollResult struct {
	State       string `json:"state"`
	Name        string `json:"name,omitempty"`         // approved: the caller name in the broker configuration
	ExpiresAt   string `json:"expires_at,omitempty"`   // pending: RFC 3339
	BrokerNonce string `json:"broker_nonce,omitempty"` // a new request: the broker nonce, in hex
}

// PendingRequest is an enrollment request that waits for approval.
type PendingRequest struct {
	Code        string `json:"code"`
	Host        string `json:"host"`
	User        string `json:"user"`
	Address     string `json:"address"` // source IP address
	Fingerprint string `json:"fingerprint"`
	RequestedAt string `json:"requested_at"`
	ExpiresAt   string `json:"expires_at"`
}

// PendingResult of admin.enroll.list.
type PendingResult struct {
	Requests []PendingRequest `json:"requests"`
	// Held counts the places of requests that cannot be approved: not
	// revealed yet, or dropped. They count against the limit of requests.
	Held          int    `json:"held"`
	HeldExpiresAt string `json:"held_expires_at,omitempty"` // RFC 3339: when the first of them frees its place
}

// ReloadResult of admin.reload.
type ReloadResult struct {
	Reloaded bool `json:"reloaded"`
}

// SelftestResult of admin.selftest.
type SelftestResult struct {
	Pending       int         `json:"pending"`                  // notifications in state pending
	FirstDeadline string      `json:"first_deadline,omitempty"` // YYYY-MM-DD: the earliest last_day among them
	Certificate   Certificate `json:"certificate"`
}

// DeclarationsArgs of declarations.list. Model is empty for every model of
// the list, Period for every period.
type DeclarationsArgs struct {
	Model  string `json:"model,omitempty"`
	Year   string `json:"year"`
	Period string `json:"period,omitempty"`
}

// ReceiptArgs of declarations.receipt. The broker finds the model and,
// without Year, the year of the filing.
type ReceiptArgs struct {
	Receipt string `json:"receipt"` // the 13-digit receipt number (justificante)
	Year    string `json:"year,omitempty"`
}

// Filing is one filed declaration. Its CSV never leaves the broker.
type Filing struct {
	Model           string `json:"model"`
	Year            string `json:"year"`
	Period          string `json:"period"`
	FiledAt         string `json:"filed_at"` // RFC 3339
	Receipt         string `json:"receipt"`
	PreviousReceipt string `json:"previous_receipt,omitempty"`
	FileNumber      string `json:"file_number,omitempty"`
}

// DeclarationsResult of declarations.list, sorted by filing time.
type DeclarationsResult struct {
	Model       string   `json:"model,omitempty"` // empty: every model
	Year        string   `json:"year"`
	Period      string   `json:"period,omitempty"`
	Filings     []Filing `json:"filings"`
	Environment string   `json:"environment,omitempty"` // as in ListResult
}

// ReceiptResult of declarations.receipt.
type ReceiptResult struct {
	Filing   Filing `json:"filing"`
	Document []byte `json:"document_pdf"` // base64 in JSON
}

// NIFCheckArgs of nif.check: one NIF and name.
type NIFCheckArgs struct {
	NIF  string `json:"nif"`
	Name string `json:"name"`
}

// CertificateRequestArgs of certificates.request: the type and the fields
// of its form. aeat certificates types lists which flag each type takes.
type CertificateRequestArgs struct {
	Type           string `json:"type"`
	Purpose        string `json:"purpose,omitempty"`    // corriente
	Year           string `json:"year,omitempty"`       // YYYY
	Model          string `json:"model,omitempty"`      // residencia: directive; censal: reseller
	Country        string `json:"country,omitempty"`    // residencia
	EUCountry      string `json:"eu_country,omitempty"` // residencia
	Epigrafe       string `json:"epigrafe,omitempty"`   // sujeto-pasivo-iva
	Section        string `json:"section,omitempty"`    // sujeto-pasivo-iva
	History        bool   `json:"history,omitempty"`    // roi
	NoRecipients   bool   `json:"no_recipients,omitempty"`
	ContractorNIF  string `json:"contractor_nif,omitempty"`
	ContractorName string `json:"contractor_name,omitempty"`
}

// CertificateDownloadArgs of certificates.download. Type and Date are
// optional: the broker remembers its requests; when given they must match.
type CertificateDownloadArgs struct {
	Reference string `json:"reference"`
	Type      string `json:"type,omitempty"`
	Date      string `json:"date,omitempty"` // YYYY-MM-DD, the day of the request
}

// The status of a certificate request.
const (
	CertificateIssued  = "issued"  // the PDF is in the result
	CertificatePending = "pending" // no PDF yet: certificates.download collects it later
	CertificateDenied  = "denied"  // the AEAT refused it; the PDF, if any, is the refusal
)

// CertificateResult of certificates.request and certificates.download.
type CertificateResult struct {
	Type        string `json:"type"`
	Code        string `json:"code"` // the AEAT procedure, for example "G304"
	Reference   string `json:"reference"`
	RequestedAt string `json:"requested_at"` // RFC 3339, Madrid time
	Office      string `json:"office,omitempty"`
	CSV         string `json:"csv,omitempty"`
	Status      string `json:"status"`
	Reason      string `json:"reason,omitempty"`       // denied: the AEAT text, masked
	Document    []byte `json:"document_pdf,omitempty"` // base64 in JSON
	// Reused: the AEAT gave the certificate of an earlier request of the
	// day. Reference and RequestedAt are empty.
	Reused bool `json:"reused,omitempty"`
}

// CensusNameArgs of admin.census_name: the name to check with the holder
// NIF, surnames first.
type CensusNameArgs struct {
	Name string `json:"name"`
}

// Values of NIFCheckResult.Result.
const (
	NIFIdentified    = "identified"
	NIFNotIdentified = "not_identified"
	NIFSimilar       = "similar"
)

// NIFCheckResult of nif.check and admin.census_name. The NIF is masked.
type NIFCheckResult struct {
	NIF        string `json:"nif"`
	Result     string `json:"result"`
	CensusName string `json:"census_name,omitempty"` // identified or similar: the name in the census, when the AEAT sends it
}

// Fingerprints and the enrollment code.

const fingerprintPrefix = "SHA256:"

// Fingerprint returns the SHA-256 of the public key of a certificate (its
// DER SubjectPublicKeyInfo). It names the key: a new certificate for the
// same key keeps the fingerprint.
func Fingerprint(c *x509.Certificate) []byte {
	sum := sha256.Sum256(c.RawSubjectPublicKeyInfo)
	return sum[:]
}

// FormatFingerprint writes a fingerprint as SHA256:<64 hex digits>.
func FormatFingerprint(fp []byte) string { return fingerprintPrefix + hex.EncodeToString(fp) }

// ParseFingerprint reads SHA256:<64 hex digits>, in any case.
func ParseFingerprint(s string) ([]byte, bool) {
	if len(s) != len(fingerprintPrefix)+64 || !strings.EqualFold(s[:len(fingerprintPrefix)], fingerprintPrefix) {
		return nil, false
	}
	b, err := hex.DecodeString(strings.ToLower(s[len(fingerprintPrefix):]))
	if err != nil {
		return nil, false
	}
	return b, true
}

// ShortFingerprint is SHA256:3f9a…e21c, for people.
func ShortFingerprint(formatted string) string {
	if len(formatted) < len(fingerprintPrefix)+8 {
		return formatted
	}
	h := formatted[len(fingerprintPrefix):]
	return fingerprintPrefix + h[:4] + "…" + h[len(h)-4:]
}

// codeAlphabet is Crockford base32: no I, L, O or U, so a person reads it
// without doubt.
const codeAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

var codeEncoding = base32.NewEncoding(codeAlphabet).WithPadding(base32.NoPadding)

const codeDomain = "aeat-cli enrollment v2\x00"

// NonceSize is the size of the agent nonce and of the broker nonce.
const NonceSize = 32

// NewNonce returns NonceSize fresh random bytes.
func NewNonce() []byte {
	b := make([]byte, NonceSize)
	rand.Read(b) // never fails: crypto/rand crashes the program instead
	return b
}

// Commitment is the SHA-256 of the agent nonce. The agent sends it first
// and the nonce only after it knows the broker nonce.
func Commitment(nonce []byte) []byte {
	sum := sha256.Sum256(nonce)
	return sum[:]
}

// EncodeNonce writes a nonce or a commitment in hex.
func EncodeNonce(b []byte) string { return hex.EncodeToString(b) }

// ParseNonce reads a nonce or a commitment: NonceSize bytes in hex, in any
// case.
func ParseNonce(s string) ([]byte, bool) {
	if len(s) != 2*NonceSize {
		return nil, false
	}
	b, err := hex.DecodeString(s)
	if err != nil {
		return nil, false
	}
	return b, true
}

// EnrollmentCode derives the request code from the key fingerprints of the
// caller and of the broker and from the two nonces. Each side computes it
// from what it saw. A machine in the middle shows each side another key, so
// the two codes differ. It cannot search for a pair of keys that gives the
// same code on both sides: it must choose its keys and its broker nonce
// before the agent reveals its nonce. Every input has 32 bytes, so the
// concatenation is unambiguous.
func EnrollmentCode(callerFP, brokerFP, agentNonce, brokerNonce []byte) string {
	h := sha256.New()
	h.Write([]byte(codeDomain))
	h.Write(callerFP)
	h.Write(brokerFP)
	h.Write(agentNonce)
	h.Write(brokerNonce)
	s := codeEncoding.EncodeToString(h.Sum(nil))[:8]
	return s[:4] + "-" + s[4:]
}

// NormalizeCode accepts a code as a person types it: any case, with or
// without the dash, with spaces around.
func NormalizeCode(s string) (string, bool) {
	s = strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(s), "-", ""))
	if len(s) != 8 {
		return "", false
	}
	for _, r := range s {
		if !strings.ContainsRune(codeAlphabet, r) {
			return "", false
		}
	}
	return s[:4] + "-" + s[4:], true
}
