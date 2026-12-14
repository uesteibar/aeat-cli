// Package soap builds and parses the SOAP messages of the three AEAT web
// services for notifications: Consulta, Acceso and Autorizados.
//
// Requests come from fixed templates; every input is checked against a closed
// set before it reaches a template. Responses are parsed strictly: a value
// outside the documented shape is a malformed response, never a guess.
//
// The package has both sides of each exchange. The client encodes requests
// and parses responses; the fake AEAT parses requests and encodes responses.
package soap

import (
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // Madrid time must work on hosts without a zone database.
)

// Namespaces of the official document, section 4 to 6.
const (
	NSEnvelope = "http://schemas.xmlsoap.org/soap/envelope/"
	nsBase     = "https://www2.agenciatributaria.gob.es/static_files/common/dep/aduanas/es/aeat/gnno/jdit/ws/"

	NSPeticionConsulta     = nsBase + "PeticionConsulta.xsd"
	NSRespuestaConsulta    = nsBase + "RespuestaConsulta.xsd"
	NSPeticionAcceso       = nsBase + "PeticionAcceso.xsd"
	NSRespuestaAcceso      = nsBase + "RespuestaAcceso.xsd"
	NSPeticionAutorizados  = nsBase + "PeticionAutorizados.xsd"
	NSRespuestaAutorizados = nsBase + "RespuestaAutorizados.xsd"
)

// ContentType is the HTTP content type of every request and response.
const ContentType = "text/xml; charset=UTF-8"

// CodeOK is the response code of a correct answer in all three services.
const CodeOK = "00"

// Stable error codes that do not depend on a service.
const (
	CodeInvalidRequest     = "invalid_request"
	CodeMalformedResponse  = "malformed_response"
	CodeUnknownResponse    = "unknown_response_code"
	CodeCertificateRevoked = "certificate_revoked"
	CodeSOAPFault          = "soap_fault"
)

// Madrid is the time zone of the dates in AEAT responses, which carry no zone.
var Madrid = mustLoad("Europe/Madrid")

func mustLoad(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return loc
}

const dateTimeLayout = "2006-01-02T15:04:05"

// Service names one of the three web services.
type Service string

const (
	ServiceConsulta    Service = "consulta"
	ServiceAcceso      Service = "acceso"
	ServiceAutorizados Service = "autorizados"
)

// StableCode returns the stable error code of err, or "" when err carries none.
func StableCode(err error) string {
	if err == nil {
		return ""
	}
	var s interface{ StableCode() string }
	if errors.As(err, &s) {
		return s.StableCode()
	}
	return ""
}

// ValidationError is an input that the client refuses to send.
type ValidationError struct {
	Field  string
	Reason string
}

func (e *ValidationError) Error() string {
	return fmt.Sprintf("soap: invalid %s: %s", e.Field, e.Reason)
}

func (e *ValidationError) StableCode() string { return CodeInvalidRequest }

// MalformedError is a response that does not have the documented shape.
type MalformedError struct {
	Reason string
}

func (e *MalformedError) Error() string { return "soap: malformed response: " + e.Reason }

func (e *MalformedError) StableCode() string { return CodeMalformedResponse }

func malformed(format string, args ...any) error {
	return &MalformedError{Reason: fmt.Sprintf(format, args...)}
}

// ResponseError is a response whose CodRespuesta is not 00.
type ResponseError struct {
	Service Service
	Code    string // CodRespuesta, for example "07"
	Message string // MsgRespuesta as the AEAT sent it
}

func (e *ResponseError) Error() string {
	return fmt.Sprintf("aeat %s: %s (%s): %s", e.Service, e.StableCode(), e.Code, e.Message)
}

func (e *ResponseError) StableCode() string {
	if s, ok := responseCodes[e.Service][e.Code]; ok {
		return s
	}
	return CodeUnknownResponse
}

// responseCodes maps each documented CodRespuesta to a stable code.
var responseCodes = map[Service]map[string]string{
	ServiceConsulta: {
		"01": "consulta_nif_not_in_census",
		"02": "consulta_invalid_tipo_envio",
		"03": "consulta_invalid_estado",
		"04": "consulta_invalid_fecha_inicio",
		"05": "consulta_invalid_fecha_fin",
		"06": "consulta_fecha_fin_before_inicio",
		"07": "consulta_range_too_long",
		"08": "consulta_not_authorized",
		"09": "consulta_server_error",
	},
	ServiceAcceso: {
		"01": "acceso_invalid_operacion",
		"02": "acceso_not_authorized",
		"03": "acceso_already_accessed",
		"04": "acceso_not_accessed",
		"05": "acceso_cannot_comparecer_communication",
		"06": "acceso_communication_annulled",
		"07": "acceso_dating_error",
		"08": "acceso_diligence_error",
		"09": "acceso_server_error",
	},
	ServiceAutorizados: {
		"01": "autorizados_server_error",
	},
}

func checkCode(s Service, code, msg string) error {
	if code == "" {
		return malformed("no CodRespuesta")
	}
	if code != CodeOK {
		return &ResponseError{Service: s, Code: code, Message: msg}
	}
	return nil
}

// Fault strings the AEAT uses.
const (
	FaultClient        = "env:Client"
	FaultServer        = "env:Server"
	RevokedFaultString = "Codigo[401].Certificado revocado"
)

// Fault is a SOAP fault. The AEAT sends one, for example, for a revoked
// certificate: faultstring "Codigo[401].Certificado revocado".
type Fault struct {
	Code   string
	String string
}

func (f *Fault) Error() string { return fmt.Sprintf("soap fault %s: %s", f.Code, f.String) }

var faultStatus = regexp.MustCompile(`^Codigo\[(\d{3})\]`)

// HTTPStatus returns the status in a "Codigo[NNN]" prefix, or 0.
func (f *Fault) HTTPStatus() int {
	m := faultStatus.FindStringSubmatch(f.String)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

func (f *Fault) StableCode() string {
	if f.HTTPStatus() == 401 && strings.Contains(strings.ToLower(f.String), "revocado") {
		return CodeCertificateRevoked
	}
	return CodeSOAPFault
}

// EncodeFault builds a SOAP fault envelope in the shape the AEAT uses.
func EncodeFault(code, text string) []byte {
	return []byte(`<env:Envelope xmlns:env="` + NSEnvelope + `"><env:Body><env:Fault><faultcode>` +
		esc(code) + `</faultcode><faultstring>` + esc(text) + `</faultstring></env:Fault></env:Body></env:Envelope>`)
}

type faultXML struct {
	Code   string `xml:"faultcode"`
	String string `xml:"faultstring"`
}

// envelope is a response envelope whose body holds a fault or a T.
type envelope[T any] struct {
	XMLName xml.Name `xml:"http://schemas.xmlsoap.org/soap/envelope/ Envelope"`
	Body    struct {
		Fault   *faultXML `xml:"http://schemas.xmlsoap.org/soap/envelope/ Fault"`
		Content *T
	} `xml:"http://schemas.xmlsoap.org/soap/envelope/ Body"`
}

// decode parses an envelope and returns its content, a *Fault, or a
// MalformedError.
func decode[T any](b []byte) (*T, error) {
	var env envelope[T]
	if err := xml.Unmarshal(b, &env); err != nil {
		return nil, malformed("%v", err)
	}
	if f := env.Body.Fault; f != nil {
		return nil, &Fault{Code: strings.TrimSpace(f.Code), String: strings.TrimSpace(f.String)}
	}
	if env.Body.Content == nil {
		return nil, malformed("no expected element in body")
	}
	return env.Body.Content, nil
}

// clean trims a text field and joins the lines of wrapped values.
func clean(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

var xmlEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;")

func esc(s string) string { return xmlEscaper.Replace(s) }

func decodeBase64(field, s string) ([]byte, error) {
	s = strings.Join(strings.Fields(s), "")
	if s == "" {
		return nil, nil
	}
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return nil, malformed("%s: %v", field, err)
	}
	return b, nil
}

func parseDateTime(field, s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, nil
	}
	t, err := time.ParseInLocation(dateTimeLayout, s, Madrid)
	if err != nil {
		return time.Time{}, malformed("%s: %q is not a date", field, s)
	}
	return t, nil
}

func formatDateTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.In(Madrid).Format(dateTimeLayout)
}

var identifierPattern = regexp.MustCompile(`^[0-9]{13}$`)

// ValidIdentifier reports whether s is a NumeroCertificado: 13 digits.
func ValidIdentifier(s string) bool { return identifierPattern.MatchString(s) }

func envelopeOpen(prefix, ns string) string {
	return `<?xml version="1.0" encoding="UTF-8"?>` +
		`<env:Envelope xmlns:env="` + NSEnvelope + `" xmlns:` + prefix + `="` + ns + `"><env:Header/><env:Body>`
}

const envelopeClose = `</env:Body></env:Envelope>`

// element writes <prefix:name>value</prefix:name>, escaping the value.
func element(sb *strings.Builder, prefix, name, value string) {
	sb.WriteString("<" + prefix + ":" + name + ">" + esc(value) + "</" + prefix + ":" + name + ">")
}

func optional(sb *strings.Builder, prefix, name, value string) {
	if value != "" {
		element(sb, prefix, name, value)
	}
}
