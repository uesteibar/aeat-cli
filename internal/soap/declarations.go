package soap

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/uesteibar/aeat-cli/internal/nif"
)

// The declaration services are not SOAP: ConsultaExt takes a form and
// answers plain XML (consultas.xsd), and the receipt host answers a PDF or
// an HTML page. They live here for the shared checks and errors.
const (
	ServiceConsultaExt Service = "consulta_ext"
	ServiceReceipt     Service = "receipt"
)

// FormContentType is the content type of a ConsultaExt request.
const FormContentType = "application/x-www-form-urlencoded"

// Models that declarations list accepts. The AEAT names 036 and 037 C36
// and C37.
var Models = []string{"100", "714", "720", "303", "130", "131", "390", "349", "347", "111", "115", "123", "180", "190", "193", "840", "036", "037"}

var aeatModelNames = map[string]string{"036": "C36", "037": "C37"}

// FirstDeclarationYear is the first tax year that declarations list asks for.
const FirstDeclarationYear = 2012

var (
	yearPattern    = regexp.MustCompile(`^[0-9]{4}$`)
	periodPattern  = regexp.MustCompile(`^(0[1-9]|1[0-2]|[1-4]T|0A)$`)
	receiptPattern = regexp.MustCompile(`^[0-9]{13}$`)
	csvElement     = regexp.MustCompile(`(?s)<csv>.*?</csv>`)
)

// Stable codes of the declaration services.
const (
	DeclarationsCensusName        = "declarations_census_name"
	DeclarationsModelNotSupported = "declarations_model_not_supported"
	DeclarationsAEATError         = "declarations_error"
	CodeReceiptNotFound           = "receipt_not_found"
)

// Texts of ConsultaExt errors, compared without case. They stop before the
// accents, so a change of encoding does not break them.
const (
	textNoFiling        = "no ha presentado la declaraci"
	textCensusName      = "error en la identificaci"
	textModelNotSupport = "no están disponibles para esta consulta"
	textNoCSV           = "El CSV no existe"
)

// pdfMagic starts every PDF.
var pdfMagic = []byte("%PDF")

// DeclarationsError is an error element of ConsultaExt. Text is the
// descripcionError of the AEAT.
type DeclarationsError struct {
	Code string
	Text string
}

func (e *DeclarationsError) Error() string { return "aeat consulta_ext: " + e.Code + ": " + e.Text }

func (e *DeclarationsError) StableCode() string { return e.Code }

// ReceiptNotFoundError is the page of the receipt host for an unknown CSV.
type ReceiptNotFoundError struct{}

func (ReceiptNotFoundError) Error() string      { return "aeat receipt: the CSV does not exist" }
func (ReceiptNotFoundError) StableCode() string { return CodeReceiptNotFound }

// DeclarationsQuery is one ConsultaExt request. Model is in our form
// (036, not C36). Period is empty for the whole year.
type DeclarationsQuery struct {
	NIF    string
	Name   string // the census name (ANR)
	Model  string
	Year   string
	Period string
}

// Filing is one respuestaCorrecta. Model is in our form. CSV is a secret:
// it must not leave the broker.
type Filing struct {
	Year            string
	Model           string
	Period          string
	NIF             string
	CSV             string
	File            string // expediente
	Receipt         string // justificante
	PreviousReceipt string // just_anterior
	FiledAt         time.Time
}

// CheckDeclarationsQuery checks model, year and period of one ConsultaExt
// request. currentYear is the last year accepted.
func CheckDeclarationsQuery(model, year, period string, currentYear int) error {
	if model == "" {
		return &ValidationError{Field: "model", Reason: "one of " + strings.Join(Models, ", ")}
	}
	return CheckDeclarationsFilter(model, year, period, currentYear)
}

// CheckDeclarationsFilter checks what a caller asks for: an empty model
// means every model of the list.
func CheckDeclarationsFilter(model, year, period string, currentYear int) error {
	if model != "" && !slices.Contains(Models, model) {
		return &ValidationError{Field: "model", Reason: "one of " + strings.Join(Models, ", ")}
	}
	if err := CheckYear(year, currentYear); err != nil {
		return err
	}
	if period != "" && !periodPattern.MatchString(period) {
		return &ValidationError{Field: "period", Reason: "01 to 12, 1T to 4T, or 0A"}
	}
	return nil
}

// CheckYear checks a tax year: 4 digits from FirstDeclarationYear to
// currentYear.
func CheckYear(year string, currentYear int) error {
	y, err := strconv.Atoi(year)
	if !yearPattern.MatchString(year) || err != nil || y < FirstDeclarationYear || y > currentYear {
		return &ValidationError{Field: "year", Reason: fmt.Sprintf("4 digits from %d to %d", FirstDeclarationYear, currentYear)}
	}
	return nil
}

// ValidReceipt reports whether s is a receipt number: 13 digits.
func ValidReceipt(s string) bool { return receiptPattern.MatchString(s) }

// ModelOfReceipt is the model that the first 3 digits of a receipt number
// name, when they are a model of the list. That the receipt starts with
// its model is an assumption (docs/aeat-contract.md): callers must not
// rely on it alone.
func ModelOfReceipt(receipt string) (string, bool) {
	if !ValidReceipt(receipt) || !slices.Contains(Models, receipt[:3]) {
		return "", false
	}
	return receipt[:3], true
}

// EncodeConsultaExt builds the form of a request, fields in the documented
// order. The filing date and time fields go empty.
func EncodeConsultaExt(q DeclarationsQuery) ([]byte, error) {
	if !nif.Valid(q.NIF) {
		return nil, &ValidationError{Field: "NIF", Reason: "not a NIF"}
	}
	name, ok := nif.Name(q.Name)
	if !ok {
		return nil, &ValidationError{Field: "census name", Reason: fmt.Sprintf("1 to %d letters, digits, spaces or .,'-&ºª", nif.MaxNameLength)}
	}
	if err := CheckDeclarationsQuery(q.Model, q.Year, q.Period, 9999); err != nil {
		return nil, err
	}
	model := q.Model
	if m, ok := aeatModelNames[model]; ok {
		model = m
	}
	fields := [][2]string{{"NIF", q.NIF}, {"ANR", name}, {"MOD", model}, {"EJF", q.Year}, {"PER", q.Period},
		{"FED", ""}, {"FEH", ""}, {"HOD", ""}, {"HOH", ""}}
	parts := make([]string, len(fields))
	for i, f := range fields {
		parts[i] = f[0] + "=" + url.QueryEscape(f[1])
	}
	return []byte(strings.Join(parts, "&")), nil
}

// ParseConsultaExtRequest reads a request form (used by the fake AEAT).
func ParseConsultaExtRequest(b []byte) (DeclarationsQuery, error) {
	form, err := url.ParseQuery(string(b))
	if err != nil {
		return DeclarationsQuery{}, malformed("form: %v", err)
	}
	q := DeclarationsQuery{NIF: form.Get("NIF"), Name: form.Get("ANR"), Model: ourModel(form.Get("MOD")), Year: form.Get("EJF"), Period: form.Get("PER")}
	if q.NIF == "" || q.Name == "" || q.Model == "" || q.Year == "" {
		return q, malformed("form without NIF, ANR, MOD or EJF")
	}
	return q, nil
}

func ourModel(m string) string {
	for ours, theirs := range aeatModelNames {
		if m == theirs {
			return ours
		}
	}
	return m
}

type consultaExtXML struct {
	XMLName xml.Name `xml:"servicioConsultasDirectas"`
	Results []struct {
		Ejercicio    string `xml:"ejercicio"`
		Modelo       string `xml:"modelo"`
		Periodo      string `xml:"periodo"`
		Nif          string `xml:"nif"`
		Csv          string `xml:"csv"`
		Expediente   string `xml:"expediente"`
		Justificante string `xml:"justificante"`
		JustAnterior string `xml:"just_anterior"`
		Fecha        string `xml:"fechaYHoraPresentacion"`
	} `xml:"respuestaCorrecta"`
	Error *struct {
		Descripcion string `xml:"descripcionError"`
	} `xml:"error"`
}

// ParseConsultaExt reads an answer, sorted by filing time. "No filing" is
// an empty list. Other error elements are a *DeclarationsError. A result
// without period or CSV, or a body that is not the documented XML, is a
// *MalformedError.
func ParseConsultaExt(b []byte) ([]Filing, error) {
	var x consultaExtXML
	dec := xml.NewDecoder(bytes.NewReader(b))
	dec.CharsetReader = charsetReader
	if err := dec.Decode(&x); err != nil {
		return nil, malformed("%v", err)
	}
	if x.Error != nil {
		text := clean(x.Error.Descripcion)
		lower := strings.ToLower(text)
		switch {
		case strings.Contains(lower, textNoFiling):
			return []Filing{}, nil
		case strings.Contains(lower, textCensusName):
			return nil, &DeclarationsError{Code: DeclarationsCensusName, Text: text}
		case strings.Contains(lower, textModelNotSupport):
			return nil, &DeclarationsError{Code: DeclarationsModelNotSupported, Text: text}
		}
		return nil, &DeclarationsError{Code: DeclarationsAEATError, Text: text}
	}
	out := make([]Filing, 0, len(x.Results))
	for i, r := range x.Results {
		f := Filing{
			Year:            strings.TrimSpace(r.Ejercicio),
			Model:           ourModel(strings.TrimSpace(r.Modelo)),
			Period:          strings.TrimSpace(r.Periodo),
			NIF:             strings.TrimSpace(r.Nif),
			CSV:             strings.TrimSpace(r.Csv),
			File:            strings.TrimSpace(r.Expediente),
			Receipt:         strings.TrimSpace(r.Justificante),
			PreviousReceipt: strings.TrimSpace(r.JustAnterior),
		}
		if f.Period == "" || f.CSV == "" {
			return nil, malformed("result %d without periodo or csv", i+1)
		}
		t, err := parseXSDDateTime(r.Fecha)
		if err != nil {
			return nil, malformed("result %d: fechaYHoraPresentacion %q", i+1, strings.TrimSpace(r.Fecha))
		}
		f.FiledAt = t
		out = append(out, f)
	}
	slices.SortStableFunc(out, func(a, b Filing) int { return a.FiledAt.Compare(b.FiledAt) })
	return out, nil
}

// parseXSDDateTime reads an xs:dateTime; without a zone it is Madrid time.
func parseXSDDateTime(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t, nil
	}
	return time.ParseInLocation("2006-01-02T15:04:05.999999999", s, Madrid)
}

// charsetReader reads ISO-8859-1 as well as UTF-8.
func charsetReader(label string, in io.Reader) (io.Reader, error) {
	switch strings.ToLower(label) {
	case "iso-8859-1", "latin1", "iso8859-1":
		b, err := io.ReadAll(in)
		if err != nil {
			return nil, err
		}
		runes := make([]rune, len(b))
		for i, c := range b {
			runes[i] = rune(c)
		}
		return strings.NewReader(string(runes)), nil
	}
	return nil, fmt.Errorf("charset %q", label)
}

// EncodeConsultaExtResponse builds an answer: the filings, or one error
// with errText (used by the fake AEAT).
func EncodeConsultaExtResponse(filings []Filing, errText string) []byte {
	var sb strings.Builder
	sb.WriteString(`<?xml version="1.0" encoding="UTF-8"?><servicioConsultasDirectas>`)
	tag := func(name, value string) { sb.WriteString("<" + name + ">" + esc(value) + "</" + name + ">") }
	if errText != "" {
		sb.WriteString("<error>")
		tag("descripcionError", errText)
		sb.WriteString("</error>")
	}
	for _, f := range filings {
		model := f.Model
		if m, ok := aeatModelNames[model]; ok {
			model = m
		}
		sb.WriteString("<respuestaCorrecta>")
		tag("ejercicio", f.Year)
		tag("modelo", model)
		tag("periodo", f.Period)
		tag("nif", f.NIF)
		tag("csv", f.CSV)
		tag("expediente", f.File)
		tag("justificante", f.Receipt)
		if f.PreviousReceipt != "" {
			tag("just_anterior", f.PreviousReceipt)
		}
		tag("fechaYHoraPresentacion", f.FiledAt.In(Madrid).Format(dateTimeLayout))
		sb.WriteString("</respuestaCorrecta>")
	}
	sb.WriteString("</servicioConsultasDirectas>")
	return []byte(sb.String())
}

// Redacted replaces a CSV in the trace.
const Redacted = "[redacted]"

// RedactCSV replaces the text of every csv element with Redacted.
func RedactCSV(b []byte) []byte {
	return csvElement.ReplaceAll(b, []byte("<csv>"+Redacted+"</csv>"))
}

// ReceiptQuery is the query of the receipt host for one CSV.
func ReceiptQuery(csv string) string {
	return "COMPLETA=SI&ORIGEN=D&CSV=" + url.QueryEscape(csv)
}

// ParseReceipt accepts a PDF only. The page for an unknown CSV is a
// ReceiptNotFoundError; anything else is a *MalformedError.
func ParseReceipt(b []byte) ([]byte, error) {
	if bytes.HasPrefix(b, pdfMagic) {
		return b, nil
	}
	if bytes.Contains(b, []byte(textNoCSV)) {
		return nil, ReceiptNotFoundError{}
	}
	return nil, malformed("the receipt is not a PDF")
}
