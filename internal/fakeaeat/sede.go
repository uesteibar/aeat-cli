package fakeaeat

import (
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/uesteibar/aeat-cli/internal/aeat"
	"github.com/uesteibar/aeat-cli/internal/charset"
	"github.com/uesteibar/aeat-cli/internal/nif"
	"github.com/uesteibar/aeat-cli/internal/p12"
	"github.com/uesteibar/aeat-cli/internal/soap"
)

//go:embed sede_forms.json
var sedeFormsJSON []byte

// The fake Sede: the 13 certificate request forms (sede_forms.json), the
// review, firma and answer pages, the status query and the collect link.
// Every value is fictitious.

// Paths and texts of the Sede that the fake serves.
const (
	SedePathStatus  = "/wlpl/inwinvoc/es.aeat.dit.adu.emce.recogidaCertInt.RceAcciones"
	SedePathCollect = "/wlpl/inwinvoc/es.aeat.dit.adu.eeca.catalogo.vis.Visualiza"
	SedePathCotejo  = "/wlpl/KATA-APLI/cotejo/CotejoDocIdSv"
	sedeFirmaScript = "/static_files/common/internet/dep/aduanas/ayudas/FirmaBasica/MiniGeneraFirma.js"
	sedeRefused     = "/errores/erro403.html"
	sedeCookie      = "JSESSIONID"
	sedeOffice      = "DELEGACION DE PRUEBA DE LA AEAT"
	sedeHolderName  = "NOMBRE FICTICIO" // of every holder, in the status query
	sedeDateLayout  = "02-01-2006"
	sedeQueryDays   = 7

	SedeTextReview = "Revise los datos introducidos y en caso de estar conforme, firme y envíe la solicitud"
	SedeTextEmpty  = "No existe ninguna certificación con esta petición. Verifique los datos introducidos"
	SedeTextRange  = "El intervalo de fechas no puede sobrepasar de 7 días"
	SedeTextError  = "Se ha producido un error al procesar la solicitud. Inténtelo de nuevo más tarde."
	// Measured: resumen-190 for a year with no declaration.
	SedeTextNoReturn = "No consta declaración."
	SedeTextCollect  = "Pinche aquí para recoger el certificado"
	SedeTextSimilar  = "Hoy se ha recibido una solicitud similar que ya ha sido expedida. A continuación se muestra el documento PDF de dicha solicitud"

	// The error page of the AEAT: its status, its text and the two codes it
	// gives for support. The codes are made up.
	SedeStatusErrorPage = 299
	SedeTextErrorPage   = "Se ha producido un error en la Petición"
	SedeErrorCode       = "0a1b2c3d4e5f"
	SedeErrorRef        = "f5e4d3c2b1a0"
)

// Denials, as the AEAT help words them. The page shape of a real denial is
// not known: the fake shows the text on the answer page.
const (
	DenialDebts   = "debts"
	DenialReturns = "returns"
	DenialBoth    = "both"
)

var sedeDenials = map[string]string{
	DenialDebts:   "Se deniega el certificado por deudas del solicitante.",
	DenialReturns: "Se deniega el certificado por falta de presentación de declaraciones.",
	DenialBoth:    "Se deniega el certificado por deudas del solicitante y por falta de presentación de declaraciones.",
}

// Faults of the Sede (operation "sede").
const (
	FaultSedeLabel   FaultKind = "sede_label"    // the form shows other option labels
	FaultSedeNoFirma FaultKind = "sede_no_firma" // the review page has no FirmaBasica
	FaultSedeDenied  FaultKind = "sede_denied"   // the request is denied; Code: debts, returns or both
	FaultSedePending FaultKind = "sede_pending"  // the first status query does not show the request
	FaultSedeError   FaultKind = "sede_error"    // validar answers an AEAT error block, on a page with no form
	FaultSedeRefused FaultKind = "sede_refused"  // validar shows the form again, with why it issues none
	FaultSedeAnswer  FaultKind = "sede_answer"   // the request is made; the page after the firma is not of a request
	FaultSedeStatus  FaultKind = "sede_status"   // the status query answers an AEAT error block
	FaultSedeCollect FaultKind = "sede_collect"  // the collect link gives a page, not a PDF
	// The status query shows the request as not issued yet, with its link.
	FaultSedeProcessing FaultKind = "sede_processing"
	// The AEAT error page, with HTTP 299, in place of the page after the
	// firma (the request is made), of the status query or of the collect link.
	FaultSedeAnswer299  FaultKind = "sede_answer_299"
	FaultSedeStatus299  FaultKind = "sede_status_299"
	FaultSedeCollect299 FaultKind = "sede_collect_299"
	// The request is issued like any other, but its PDF is a denial, in a
	// compressed stream. Measured: arrendadores.
	FaultSedeDeniedPDF FaultKind = "sede_denied_pdf"
)

func sedeFault(k FaultKind) bool {
	switch k {
	case FaultSedeLabel, FaultSedeNoFirma, FaultSedeDenied, FaultSedeDeniedPDF, FaultSedePending, FaultSedeError, FaultSedeRefused, FaultSedeProcessing,
		FaultSedeAnswer, FaultSedeStatus, FaultSedeCollect, FaultSedeAnswer299, FaultSedeStatus299, FaultSedeCollect299:
		return true
	}
	return false
}

// Steps of a Sede call in the call log (Call.Identifier: "<step> <code>").
const (
	SedeStepForm    = "form"
	SedeStepValidar = "validar"
	SedeStepFirma   = "firma"
	SedeStepStatus  = "status"
	SedeStepCollect = "collect"
	SedeStepCotejo  = "cotejo" // the PDF of a CSV
)

type sedeOption struct {
	Value   string `json:"value"`
	Label   string `json:"label"`
	Checked bool   `json:"checked"`
}

type sedeField struct {
	Name     string       `json:"name"`
	Type     string       `json:"type"`
	Label    string       `json:"label"`
	ValueLen int          `json:"value_len"`
	Options  []sedeOption `json:"options"`
}

type sedeForm struct {
	Code    string      `json:"code"`
	Name    string      `json:"name"`
	Path    string      `json:"path"`
	Action  string      `json:"action"`
	Fields  []sedeField `json:"fields"`
	Buttons []string    `json:"buttons"`
}

// Status is the fTramite of the status query for the form.
func (f sedeForm) status() string { return sedeStatus[f.Code] }

var sedeStatus = map[string]string{
	"G304": "G3042", "G306": "G3060", "G305": "G3050", "G313": "G3130", "G309": "G3090", "G311": "G3110",
	"G312": "G3120", "G307": "G3070", "G318": "G3180", "RA16": "RA160", "G316": "G3160", "G303": "G3030", "G325": "G3250",
}

// sedeRowLabels are the review rows of the radio groups, which have no
// label of their own.
var sedeRowLabels = map[string]string{
	"fTipoCertificado":          "Tipo de Certificado",
	"fMomentoDeterminacionEcot": "Momento de determinación de estar al corriente de las obligaciones",
	"fModelo":                   "Modelo de certificado",
	"fTipoModelo":               "Modelo de certificado",
	"fTipoCert":                 "Modelo de certificado",
}

var commonFields = []string{"fTipoRepresentacion", "fNifT", "fNombreT", "fAccion", "fIslw"}

// sedeShortForms are the texts that the review page writes in a hidden
// field in place of the label of the option. Only these two are measured:
// the fake uses the label for the others.
var sedeShortForms = map[string]map[string]string{
	"fTipoCertificado": {"G1": "Genérico"},
	"fTipoModelo":      {"O": "OPERADOR_INTRACOMUNITARIO"},
}

// sedeFormRowLabels are the review rows that one form names in its own way.
var sedeFormRowLabels = map[string]map[string]string{"G312": {"fTipoModelo": "Modelo"}}

// The hidden fields of the review page hold display text, not the codes
// that were sent.
const (
	sedeCapacity = "Titular"
	sedeTramite  = "Solicitud"
)

func procedureText(form sedeForm) string {
	return "Expedición de certificados tributarios - " + form.Name
}

// shownValue is the text of a hidden field of the review page for the value
// that was sent in it.
func shownValue(f sedeField, value string) string {
	for _, o := range f.Options {
		if o.Value != value {
			continue
		}
		if short, ok := sedeShortForms[f.Name][value]; ok {
			return short
		}
		return o.Label
	}
	return value
}

func loadSedeForms() []sedeForm {
	var forms []sedeForm
	if err := json.Unmarshal(sedeFormsJSON, &forms); err != nil {
		panic("fakeaeat: forms.json: " + err.Error())
	}
	return forms
}

var sedeForms = loadSedeForms()

func sedeFormAt(path string) (sedeForm, bool) {
	i := slices.IndexFunc(sedeForms, func(f sedeForm) bool { return f.Path == path })
	if i < 0 {
		return sedeForm{}, false
	}
	return sedeForms[i], true
}

// SedeIsPath reports whether the fake serves path as a Sede page.
func SedeIsPath(path string) bool {
	_, ok := sedeFormAt(path)
	return ok || path == SedePathStatus || path == SedePathCollect || path == SedePathCotejo
}

// CertificateRequest is one request made on the fake Sede.
type CertificateRequest struct {
	Code      string `json:"code"`
	Status    string `json:"status"` // fTramite
	Label     string `json:"label"`
	Reference string `json:"reference"`
	CSV       string `json:"csv"` // the code of the request
	// DocumentCSV is the code of the certificate itself. The collect link
	// of the status query has it.
	DocumentCSV string    `json:"document_csv"`
	Holder      string    `json:"-"`
	At          time.Time `json:"at"`
	Denial      string    `json:"denial,omitempty"`
	Fields      url.Values
	hidden      int  // status queries left that do not show it
	processing  bool // the status query shows it as not issued
	deniedPDF   bool // its PDF is a denial
}

// sedeSession is the server side of one cookie.
type sedeSession struct {
	validated string     // the path of the form that passed validar
	values    url.Values // what validar got
}

// SedeRequests lists the requests made, the CSV included: a test reads it
// to grep the outputs for the secret.
func (s *Server) SedeRequests() []CertificateRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.sede)
}

func (s *Server) sedeNow() time.Time {
	s.mu.Lock()
	now := s.now
	s.mu.Unlock()
	if now.IsZero() {
		now = time.Now()
	}
	return now.In(soap.Madrid)
}

func (s *Server) serveSede(w http.ResponseWriter, r *http.Request) {
	call := Call{Operation: aeat.ServiceSede}
	if len(r.TLS.PeerCertificates) == 0 {
		call.Result = ResultBadRequest
		s.record(call)
		http.Error(w, "a client certificate is required", http.StatusForbidden)
		return
	}
	leaf := r.TLS.PeerCertificates[0]
	holder := p12.HolderNIF(leaf)
	call.HolderNIF = nif.Mask(holder)
	if s.revoked[serialKey(leaf.SerialNumber)] {
		call.Result = ResultRevoked
		s.record(call)
		http.Redirect(w, r, sedeRefused, http.StatusFound)
		return
	}
	if f, faulted := s.takeFault(aeat.ServiceSede); faulted && !f.apply(w, r) {
		call.Result = ResultFault + ":" + string(f.Kind)
		s.record(call)
		if f.Kind == FaultNoAnswer {
			panic(http.ErrAbortHandler)
		}
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBytes)
	switch {
	case r.URL.Path == SedePathStatus:
		s.sedeStatusQuery(w, r, holder, &call)
	case r.URL.Path == SedePathCollect:
		s.sedeCollect(w, r, holder, &call)
	case r.URL.Path == SedePathCotejo:
		s.sedeCotejo(w, r, &call)
	default:
		form, _ := sedeFormAt(r.URL.Path)
		s.sedeForm(w, r, form, holder, &call)
	}
	s.record(call)
}

func (s *Server) sedeForm(w http.ResponseWriter, r *http.Request, form sedeForm, holder string, call *Call) {
	switch r.Method {
	case http.MethodGet:
		call.Identifier, call.Result = SedeStepForm+" "+form.Code, msgOK
		id := randomHex(8)
		s.mu.Lock()
		s.sedeSessions[id] = &sedeSession{}
		s.mu.Unlock()
		http.SetCookie(w, &http.Cookie{Name: sedeCookie, Value: id, Path: "/", Secure: true, HttpOnly: true})
		_, changed := s.takeSedeFault(FaultSedeLabel)
		writeHTML(w, formPage(form, "", changed))
		return
	case http.MethodPost:
	default:
		call.Result = ResultBadRequest
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	v, err := postForm(r, charset.ISO885915)
	if err != nil {
		call.Result = ResultBadRequest
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	ses := s.sedeSession(r)
	if ses == nil {
		call.Result = ResultBadRequest
		http.Error(w, "no session", http.StatusForbidden)
		return
	}
	switch {
	case v.Has("validarSolicitud"):
		call.Identifier = SedeStepValidar + " " + form.Code
		if _, ok := s.takeSedeFault(FaultSedeError); ok {
			call.Result = ResultFault + ":" + string(FaultSedeError)
			writeHTML(w, errorPage(SedeTextError))
			return
		}
		if _, ok := s.takeSedeFault(FaultSedeRefused); ok {
			call.Result = ResultFault + ":" + string(FaultSedeRefused)
			writeHTML(w, formPage(form, SedeTextNoReturn, false))
			return
		}
		if msg := validateSede(form, v); msg != "" {
			call.Result = ResultBadRequest
			writeHTML(w, formPage(form, msg, false))
			return
		}
		s.mu.Lock()
		ses.validated, ses.values = form.Path, v
		name := s.st.sc.CensusName(holder)
		s.mu.Unlock()
		_, noFirma := s.takeSedeFault(FaultSedeNoFirma)
		call.Result = msgOK
		writeHTML(w, reviewPage(form, v, holder, name, !noFirma))
	case v.Get("FIR") != "":
		call.Identifier = SedeStepFirma + " " + form.Code
		if msg := s.checkFirma(form, ses, v, holder, p12.HolderName(r.TLS.PeerCertificates[0])); msg != "" {
			call.Result = ResultBadRequest
			writeHTML(w, errorPage(msg))
			return
		}
		if earlier, ok := s.similarToday(form, ses.values, holder); ok {
			call.Result = msgOK
			writeHTML(w, similarPage(form, "https://"+r.Host+SedePathCotejo+"?CSV="+earlier.CSV))
			return
		}
		req := s.newCertificateRequest(form, ses.values, holder)
		call.Result = msgOK
		if req.Denial != "" {
			call.Result = "denied"
		}
		if _, ok := s.takeSedeFault(FaultSedeAnswer299); ok {
			call.Result = ResultFault + ":" + string(FaultSedeAnswer299)
			writeErrorPage299(w)
			return
		}
		if _, ok := s.takeSedeFault(FaultSedeAnswer); ok {
			call.Result = ResultFault + ":" + string(FaultSedeAnswer)
			s.mu.Lock()
			name := s.st.sc.CensusName(holder)
			s.mu.Unlock()
			// The page of the request, with its values, and an error block.
			writeHTML(w, answerPage(form, req, SedeTextError, section("Datos del solicitante", row("NIF/NIE", holder), row("Apellidos y nombre / Razón social", name))))
			return
		}
		writeHTML(w, answerPage(form, req, ""))
	default:
		call.Result = ResultBadRequest
		writeHTML(w, errorPage(SedeTextError))
	}
}

func (s *Server) sedeSession(r *http.Request) *sedeSession {
	c, err := r.Cookie(sedeCookie)
	if err != nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sedeSessions[c.Value]
}

// validateSede checks the validar POST as the real form does, and what the
// fake requires of a request in one's own name. It returns the AEAT text of
// the first error.
func validateSede(form sedeForm, v url.Values) string {
	if v.Get("fTipoRepresentacion") != "1" || v.Get("fNifT") != "" || v.Get("fNombreT") != "" {
		return "Solo se admiten solicitudes en nombre propio en el servidor de pruebas"
	}
	for _, f := range form.Fields {
		if slices.Contains(commonFields, f.Name) {
			continue
		}
		got := v.Get(f.Name)
		switch f.Type {
		case "radio", "select":
			if !v.Has(f.Name) {
				return "El campo " + f.Name + " es obligatorio"
			}
			if got == "" && f.Name != "fPaisUE" {
				return "El campo " + f.Name + " es obligatorio"
			}
			if got != "" && !slices.ContainsFunc(f.Options, func(o sedeOption) bool { return o.Value == got }) {
				return "El valor del campo " + f.Name + " no es válido"
			}
		case "text":
			switch f.Name {
			case "fFechaPasada":
				if got != "" || v.Get("fMomentoDeterminacionEcot") != "1" {
					return "La fecha pasada no se admite en el servidor de pruebas"
				}
			case "fEpigrafe":
				if got == "" {
					return "El epígrafe es obligatorio"
				}
			case "fNifContratista":
				if !nif.Valid(got) {
					return "El NIF del contratista no es válido"
				}
			}
		}
	}
	return ""
}

func (s *Server) checkFirma(form sedeForm, ses *sedeSession, v url.Values, holder, name string) string {
	s.mu.Lock()
	validated := ses.validated
	s.mu.Unlock()
	switch {
	case validated != form.Path:
		return "No hay ninguna solicitud pendiente de firma"
	case v.Get("FIR") != "FirmaBasica":
		return "Tipo de firma no admitido"
	case v.Get("FIRNIF") != holder:
		return "El NIF del firmante no coincide con el del certificado"
	case v.Get("FIRNOMBRE") != name:
		return "El nombre del firmante no es válido"
	case v.Get("fProcedimiento") != procedureText(form):
		return "Faltan datos de la solicitud"
	}
	for k := range v {
		if strings.HasPrefix(k, "FirmayEnvia_") || k == "Volver" {
			return "Petición no válida"
		}
	}
	for _, f := range form.Fields {
		if !slices.Contains(commonFields, f.Name) && v.Get(f.Name) != shownValue(f, ses.values.Get(f.Name)) {
			return "Los datos firmados no coinciden con los validados"
		}
	}
	return ""
}

func (s *Server) newCertificateRequest(form sedeForm, values url.Values, holder string) CertificateRequest {
	now := s.sedeNow()
	denial, denied := s.takeSedeFault(FaultSedeDenied)
	_, pending := s.takeSedeFault(FaultSedePending)
	_, deniedPDF := s.takeSedeFault(FaultSedeDeniedPDF)
	s.mu.Lock()
	defer s.mu.Unlock()
	n := len(s.sede) + 1
	req := CertificateRequest{
		Code:        form.Code,
		Status:      form.status(),
		Label:       certificateLabel(form, values),
		Reference:   fmt.Sprintf("%04d%07d", now.Year(), 7000000+n),
		CSV:         fmt.Sprintf("FK%02dC%011d", n%100, 31337*n),
		DocumentCSV: fmt.Sprintf("FK%02dD%011d", n%100, 31337*n),
		Holder:      holder,
		At:          now,
		Fields:      values,
		deniedPDF:   deniedPDF,
	}
	if denied {
		req.Denial = sedeDenials[denial.Code]
	}
	if pending {
		req.hidden = 1
	}
	s.sede = append(s.sede, req)
	return req
}

// similarToday is an issued request of this day with the same form and the
// same choices: the Sede offers its PDF again and makes no new one.
func (s *Server) similarToday(form sedeForm, values url.Values, holder string) (CertificateRequest, bool) {
	day := s.sedeNow().Format(sedeDateLayout)
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.sede, func(c CertificateRequest) bool {
		if c.Code != form.Code || c.Holder != holder || c.Denial != "" || c.hidden > 0 || c.At.In(soap.Madrid).Format(sedeDateLayout) != day {
			return false
		}
		return !slices.ContainsFunc(form.Fields, func(f sedeField) bool {
			return f.Type != "hidden" && !slices.Contains(commonFields, f.Name) && c.Fields.Get(f.Name) != values.Get(f.Name)
		})
	})
	if i < 0 {
		return CertificateRequest{}, false
	}
	return s.sede[i], true
}

// certificateLabel is the "Tipo de Certificado" of a request: the label of
// the chosen option of the first radio group, or the form name.
func certificateLabel(form sedeForm, v url.Values) string {
	for _, f := range form.Fields {
		if f.Type != "radio" || slices.Contains(commonFields, f.Name) {
			continue
		}
		for _, o := range f.Options {
			if o.Value == v.Get(f.Name) {
				return o.Label
			}
		}
	}
	return "Certificado " + form.Name
}

func (s *Server) takeSedeFault(k FaultKind) (Fault, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, f := range s.faults {
		if f.Kind != k {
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

func (s *Server) sedeStatusQuery(w http.ResponseWriter, r *http.Request, holder string, call *Call) {
	switch r.Method {
	case http.MethodGet:
		q := r.URL.Query()
		call.Identifier, call.Result = SedeStepStatus+" "+q.Get("fTramite"), msgOK
		if q.Get("fAccion") != "1" || q.Get("fTipoPet") != "2" || q.Get("fTramite") == "" {
			call.Result = ResultBadRequest
			writeHTML(w, errorPage(SedeTextError))
			return
		}
		writePage(w, charset.ISO88591, statusPage(q.Get("fTramite"), "", nil, holder))
		return
	case http.MethodPost:
	default:
		call.Result = ResultBadRequest
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	v, err := postForm(r, charset.ISO88591)
	if err != nil {
		call.Result = ResultBadRequest
		return
	}
	tramite := v.Get("fTramite")
	call.Identifier = SedeStepStatus + " " + tramite
	// As measured: a post without the radio of the form gives the error page.
	if _, ok := s.takeSedeFault(FaultSedeStatus299); ok || v.Get("fRepresenta") != "1" {
		call.Result = ResultFault + ":" + string(FaultSedeStatus299)
		writeErrorPage299(w)
		return
	}
	if _, ok := s.takeSedeFault(FaultSedeStatus); ok {
		call.Result = ResultFault + ":" + string(FaultSedeStatus)
		writePage(w, charset.ISO88591, statusPage(tramite, SedeTextError, nil, holder))
		return
	}
	from, errFrom := time.ParseInLocation(sedeDateLayout, v.Get("fFecSolDesde"), soap.Madrid)
	to, errTo := time.ParseInLocation(sedeDateLayout, v.Get("fFecSolHasta"), soap.Madrid)
	msg := ""
	switch {
	case errFrom != nil:
		msg = "Fecha desde inválida"
	case errTo != nil:
		msg = "Fecha hasta inválida"
	case to.Before(from) || to.Sub(from) > sedeQueryDays*24*time.Hour:
		msg = SedeTextRange
	case v.Get("Enviar") == "":
		msg = SedeTextError
	}
	if msg != "" {
		call.Result = ResultBadRequest
		writePage(w, charset.ISO88591, statusPage(tramite, msg, nil, holder))
		return
	}
	var found []CertificateRequest
	code := v.Get("fCodSolicitud")
	s.mu.Lock()
	for i := range s.sede {
		req := &s.sede[i]
		day := req.At.In(soap.Madrid)
		day = time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, soap.Madrid)
		if req.Holder != holder || req.Status != tramite || day.Before(from) || day.After(to) || (code != "" && code != req.CSV) {
			continue
		}
		if req.hidden > 0 {
			req.hidden--
			continue
		}
		found = append(found, *req)
	}
	s.mu.Unlock()
	if len(found) > 0 {
		if _, ok := s.takeSedeFault(FaultSedeProcessing); ok {
			call.Result = ResultFault + ":" + string(FaultSedeProcessing)
			found[0].processing = true
			writePage(w, charset.ISO88591, statusPage(tramite, "", found, holder))
			return
		}
	}
	if len(found) == 0 {
		call.Result = "empty"
		writePage(w, charset.ISO88591, statusPage(tramite, SedeTextEmpty, nil, holder))
		return
	}
	call.Result = msgOK
	writePage(w, charset.ISO88591, statusPage(tramite, "", found, holder))
}

func (s *Server) sedeCollect(w http.ResponseWriter, r *http.Request, holder string, call *Call) {
	call.Identifier = SedeStepCollect
	q := r.URL.Query()
	s.mu.Lock()
	i := slices.IndexFunc(s.sede, func(c CertificateRequest) bool { return c.DocumentCSV == q.Get("CSV") && c.Holder == holder })
	var req CertificateRequest
	if i >= 0 {
		req = s.sede[i]
	}
	s.mu.Unlock()
	if r.Method != http.MethodGet || i < 0 || q.Get("NIF") != holder || q.Get("COMPLETA") != "SI" {
		call.Result = soap.CodeReceiptNotFound
		writeHTML(w, errorPage("No se ha encontrado el documento solicitado"))
		return
	}
	call.Identifier += " " + req.Code
	s.writeCertificate(w, req, call)
}

// sedeCotejo gives the PDF of a CSV: it needs no holder.
func (s *Server) sedeCotejo(w http.ResponseWriter, r *http.Request, call *Call) {
	call.Identifier = SedeStepCotejo
	csv := r.URL.Query().Get("CSV")
	s.mu.Lock()
	i := slices.IndexFunc(s.sede, func(c CertificateRequest) bool { return c.CSV == csv })
	var req CertificateRequest
	if i >= 0 {
		req = s.sede[i]
	}
	s.mu.Unlock()
	if r.Method != http.MethodGet || i < 0 {
		call.Result = soap.CodeReceiptNotFound
		writeHTML(w, errorPage("No se ha encontrado el documento solicitado"))
		return
	}
	call.Identifier += " " + req.Code
	s.writeCertificate(w, req, call)
}

// writeCertificate sends the PDF of a request, or the fault of the collect.
func (s *Server) writeCertificate(w http.ResponseWriter, req CertificateRequest, call *Call) {
	if _, ok := s.takeSedeFault(FaultSedeCollect299); ok {
		call.Result = ResultFault + ":" + string(FaultSedeCollect299)
		writeErrorPage299(w)
		return
	}
	if _, ok := s.takeSedeFault(FaultSedeCollect); ok {
		call.Result = ResultFault + ":" + string(FaultSedeCollect)
		writeHTML(w, errorPage(SedeTextError))
		return
	}
	call.Result = msgOK
	w.Header().Set("Content-Type", "application/pdf")
	lines := []string{"CERTIFICADO TRIBUTARIO " + req.Code, "REFERENCIA " + req.Reference, asciiOnly(req.Label)}
	if req.Denial != "" {
		lines = append(lines, asciiOnly(req.Denial))
	}
	if req.deniedPDF {
		w.Write(denialPDF(lines...))
		return
	}
	w.Write(testPDF(lines...))
}

func asciiOnly(s string) string {
	return strings.Map(func(r rune) rune {
		if r > 126 {
			return '?'
		}
		return r
	}, s)
}

func randomHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// The real Sede writes its pages in ISO-8859-15, except the status query,
// which is in ISO-8859-1.
func writeHTML(w http.ResponseWriter, page string) {
	writePage(w, charset.ISO885915, page)
}

// writePage sends the bytes of the charset; a character it has not goes as a
// numeric reference.
func writePage(w http.ResponseWriter, label, page string) {
	w.Header().Set("Content-Type", "text/html; charset="+strings.ToUpper(label))
	var b strings.Builder
	for _, r := range page {
		if c, ok := charset.Encode(string(r), label); ok {
			b.WriteString(c)
		} else {
			fmt.Fprintf(&b, "&#%d;", r)
		}
	}
	io.WriteString(w, b.String())
}

// postForm reads a posted form as the Sede does: in the charset of its page.
func postForm(r *http.Request, label string) (url.Values, error) {
	if err := r.ParseForm(); err != nil {
		return nil, err
	}
	out := url.Values{}
	for k, values := range r.PostForm {
		for _, v := range values {
			text, _ := charset.Decode([]byte(v), label)
			out.Add(k, string(text))
		}
	}
	return out, nil
}

// Pages. The markup follows the measured skeletons and mixes the quote
// styles and spacing of the real pages on purpose.

var esc = html.EscapeString

func pageHead(title string) string {
	return `<!DOCTYPE html><html lang="es"><head><meta charset="ISO-8859-15"><title>Agencia Tributaria</title>` +
		`<script src="/static_files/common/internet/dep/aduanas/js/comun.js"></script></head><body>` +
		sedeNoCookies + `<main id="AEAT_contenedor_Main"><div class="AEAT_aplicacion" id="acc-main"><script>var a=1;</script>` +
		`<h1 class="my-3">` + esc(title) + `</h1>`
}

const pageTail = `</div></main></body></html>`

// Every Sede page starts with a warning for browsers without JavaScript. It
// is an error block that only such a browser shows.
const sedeNoCookies = `<noscript><div tabindex="-1" role="dialog" class="ui-dialog noscript"><div id="avisoCookiesDesactivadas" class="ui-dialog-content noscript">` +
	`<div class="AEAT_bloque_errores"><p>Para el correcto funcionamiento de la sede Electrónica es necesario que su navegador permita la utilización de cookies.</p></div></div></div></noscript>`

func alerts(msg string) string {
	if msg == "" {
		return `<div id="idDivAlertas" class="AEAT_bloque_errores bloque oculto " ></div>`
	}
	return `<div id="idDivAlertas" class="AEAT_bloque_errores bloque" ><ul><li>` + esc(msg) + `</li></ul></div>`
}

func formPage(form sedeForm, msg string, changedLabels bool) string {
	var b strings.Builder
	b.WriteString(pageHead("Solicitud de certificado " + form.Code))
	b.WriteString(alerts(msg))
	fmt.Fprintf(&b, `<form id="Form" method="post" action="%s" class="fondo_blanco"><ul class="AEAT_form lista_espaciada">`, esc(form.Action))
	for _, f := range form.Fields {
		switch f.Type {
		case "hidden":
			fmt.Fprintf(&b, `<li class="oculto"><input type="hidden" id="%s" name="%s" value="%s"/></li>`, f.Name, f.Name, strings.Repeat("7", max(f.ValueLen, 1)))
		case "radio":
			b.WriteString(`<li><fieldset>`)
			for i, o := range f.Options {
				label := o.Label
				if changedLabels {
					label += " (modificado)"
				}
				checked := ""
				if o.Checked {
					checked = ` checked="checked"`
				}
				fmt.Fprintf(&b, `<input type="radio" id="%s%d" name="%s" value="%s"%sonclick="cambio(this)" required /><label for="%s%d" class="inline">%s</label>`,
					f.Name, i, f.Name, esc(o.Value), checked, f.Name, i, esc(label))
			}
			b.WriteString(`</fieldset></li>`)
		case "text":
			fmt.Fprintf(&b, `<li><label for="%s">%s</label><input  class="ancho_50" type="text" id="%s" name="%s" value="" /></li>`, f.Name, esc(f.Label), f.Name, f.Name)
		case "select":
			fmt.Fprintf(&b, `<li><label for='%s'>%s</label><select id=%s name=%s>`, f.Name, esc(f.Label), f.Name, f.Name)
			for _, o := range f.Options {
				label := o.Label
				if changedLabels && o.Value != "" {
					label += " (modificado)"
				}
				fmt.Fprintf(&b, `<option value='%s'>%s</option>`, esc(o.Value), esc(label))
			}
			b.WriteString(`</select></li>`)
		}
	}
	b.WriteString(`</ul><div class="AEAT_bloque_botones">`)
	b.WriteString(`<input type="button" id="Volver"  name="Volver" class="AEAT_boton" value="Volver"   />`)
	b.WriteString(`<input type="button" id="Limpiar" name="Limpiar" class="AEAT_boton" value="Limpiar" />`)
	b.WriteString(`<input type="submit" id="validarSolicitud" name="validarSolicitud" class="AEAT_boton_main" value="Validar solicitud"/>`)
	b.WriteString(`</div></form>`)
	b.WriteString(pageTail)
	return b.String()
}

func row(label, value string) string {
	return `<li  class="ancho_99"><strong class="azul">` + esc(label) + `:</strong>&nbsp;<span class="notraducir">` + esc(value) + `</span></li>`
}

func section(title string, rows ...string) string {
	return `<br /><h2 style="color:#000" >` + esc(title) + `</h2><div style="x"><div class=" conborde bloque_100"><ul class="AEAT_form lista_espaciada">` +
		strings.Join(rows, "") + `</ul></div></div>`
}

func procedureRows(form sedeForm) []string {
	return []string{row("Procedimiento", procedureText(form)), row("Trámite", sedeTramite)}
}

// certificateRows are the chosen values of the form's own fields.
func certificateRows(form sedeForm, v url.Values) []string {
	var rows []string
	for _, f := range form.Fields {
		if slices.Contains(commonFields, f.Name) || f.Type == "hidden" {
			continue
		}
		got := v.Get(f.Name)
		if got == "" {
			continue
		}
		label := f.Label
		if l, ok := sedeRowLabels[f.Name]; ok {
			label = l
		}
		if l, ok := sedeFormRowLabels[form.Code][f.Name]; ok {
			label = l
		}
		label = strings.TrimPrefix(label, "* ")
		value := got
		for _, o := range f.Options {
			if o.Value == got {
				value = o.Label
			}
		}
		rows = append(rows, row(label, value))
	}
	return rows
}

func reviewPage(form sedeForm, v url.Values, holder, name string, firma bool) string {
	var b strings.Builder
	b.WriteString(pageHead("Solicitud de certificado " + form.Code))
	b.WriteString(`<div class="AEAT_bloque_avisos"><h2>Avisos</h2><ul class="lista_espaciada"><li><span class="raquo"></span>` + esc(SedeTextReview) + `</li></ul></div>`)
	b.WriteString(alerts(""))
	b.WriteString(section("Datos del trámite", procedureRows(form)...))
	b.WriteString(section("Datos del solicitante", row("NIF/NIE", holder), row("Apellidos y nombre / Razón social", name), row("En calidad de", sedeCapacity)))
	b.WriteString(section("Datos del titular", row("NIF/NIE", holder), row("Apellidos y nombre / Razón social", name)))
	if rows := certificateRows(form, v); len(rows) > 0 {
		b.WriteString(section("Datos del certificado", rows...))
	}
	fmt.Fprintf(&b, `<form id="Form" method="post" action="%s" class="fondo_blanco"><ul class="oculto">`, esc(form.Action))
	hidden := func(name, value string) {
		fmt.Fprintf(&b, `<li class="oculto"><input type="hidden" id="%s" name="%s" value="%s" /></li>`, name, name, esc(value))
	}
	hidden("fProcedimiento", procedureText(form))
	hidden("fTramite", sedeTramite)
	hidden("fNifPeticionario", holder)
	hidden("fEnCalidadDe", sedeCapacity)
	hidden("fNifT", holder)
	for _, f := range form.Fields {
		if !slices.Contains(commonFields, f.Name) && f.Type != "hidden" {
			hidden(f.Name, shownValue(f, v.Get(f.Name)))
		}
	}
	hidden("fAccion", "2")
	hidden("fIslw", v.Get("fIslw"))
	b.WriteString(`</ul><div class="AEAT_bloque_botones ancho_100">`)
	if firma {
		b.WriteString(`<script src="` + sedeFirmaScript + `"></script>`)
	} else {
		b.WriteString(`<script src="/static_files/common/internet/dep/aduanas/ayudas/OtraFirma/Firma.js"></script>`)
	}
	b.WriteString(`<input type="hidden" id="FIRNIF" name="FIRNIF" value="" /><input type="hidden" id="FIRNOMBRE" name="FIRNOMBRE" value="" /><input type="hidden" id="FIR" name="FIR" value="" />`)
	b.WriteString(`<input class="AEAT_boton" type="button" name="FirmayEnvia_0000000000000000" id="FirmayEnvia_0000000000000000" value="Firmar y enviar" />`)
	if firma {
		b.WriteString(`<script>document.getElementById('FirmayEnvia_0000000000000000').onclick=function(){_firmaUrlEncoded(this.form,'FirmaBasica');};</script>`)
	}
	b.WriteString(`<input type="button" id="Volver"  name="Volver" class="AEAT_boton" accesskey="v" value="Volver"   /></div></form>`)
	b.WriteString(pageTail)
	return b.String()
}

func answerPage(form sedeForm, req CertificateRequest, alert string, sections ...string) string {
	var b strings.Builder
	at := req.At.In(soap.Madrid)
	b.WriteString(pageHead("Solicitud de certificado " + form.Code))
	b.WriteString(alerts(alert))
	b.WriteString(strings.Join(sections, ""))
	b.WriteString(section("Datos del trámite", procedureRows(form)...))
	if req.Denial != "" {
		b.WriteString(`<div class="AEAT_bloque_avisos"><ul class="lista_espaciada"><li>` + esc(req.Denial) + `</li></ul></div>`)
	}
	b.WriteString(section("Datos de su solicitud",
		row("Referencia", req.Reference),
		row("Fecha", at.Format(sedeDateLayout)),
		row("Hora", at.Format("15:04:05")),
		row("Código electrónico de la solicitud", req.CSV),
		row("Órgano competente", sedeOffice),
		row("Tipo de Certificado", req.Label),
		row("Momento de determinación", "En la fecha actual")))
	fmt.Fprintf(&b, `<form id="Form" method="post" action="%s" class="fondo_blanco"><br /><div class="AEAT_bloque_botones ancho_100">`, esc(form.Action))
	b.WriteString(`<input type="button" id="descarga"  name="descarga" class="AEAT_boton_main" value="Descargar justificante"   />`)
	b.WriteString(`<input type="button" id="rellenarNuevaSolicitud"  name="rellenarNuevaSolicitud" class="AEAT_boton" value="Rellenar una nueva solicitud"   /></div></form>`)
	b.WriteString(pageTail)
	return b.String()
}

// similarPage is the answer to a request like one of the same day, as
// measured: a notice, no rows, and a button whose script opens the PDF of
// the earlier certificate by its CSV.
func similarPage(form sedeForm, pdf string) string {
	var b strings.Builder
	b.WriteString(pageHead("Solicitud de certificado " + form.Code))
	b.WriteString(`<div class='AEAT_bloque_avisos'><h2>Avisos</h2><ul class='lista_espaciada'><li><span class="raquo"></span>` + esc(SedeTextSimilar) + `</li></ul></div>`)
	b.WriteString(`<div id='idDivAlertas' class='AEAT_bloque_errores bloque oculto '></div>`)
	b.WriteString(`<ol class="pasos"><li>1. Rellenar</li><li>2. Confirmar</li><li>3. Obtener certificado</li></ol>`)
	fmt.Fprintf(&b, `<form id="Form" method="post" action="%s" class="fondo_blanco"><div class="AEAT_bloque_botones ancho_100">`, esc(form.Action))
	b.WriteString(`<input type='button' id='descarga' name='descarga' class="AEAT_boton_main" value='Descargar documento' />`)
	b.WriteString(`<input type='button' id='rellenarNuevaSolicitud' name='rellenarNuevaSolicitud' class="AEAT_boton" value='Rellenar una nueva solicitud' /></div></form>`)
	fmt.Fprintf(&b, `<script charset='iso-8859-15'>document.getElementById('descarga').onclick=function(){window.open("%s");};</script>`, pdf)
	fmt.Fprintf(&b, `<script charset='iso-8859-15'>document.getElementById('rellenarNuevaSolicitud').onclick=function(){location.href='%s';};</script>`, form.Action)
	b.WriteString(pageTail)
	return b.String()
}

func statusPage(tramite, msg string, found []CertificateRequest, holder string) string {
	var b strings.Builder
	b.WriteString(pageHead("Recogida de certificados"))
	b.WriteString(alerts(msg))
	fmt.Fprintf(&b, `<form id="Form" method="post" action="%s" class="fondo_blanco"><ul class="lista_espaciada" >`, SedePathStatus)
	for _, h := range [][2]string{{"fAccion", "2"}, {"fTramite", tramite}, {"fIdioma", "es"}, {"fTipoPet", "2"}} {
		fmt.Fprintf(&b, `<li class="oculto"><input type="hidden" id="%s" name="%s" value="%s" /></li>`, h[0], h[0], esc(h[1]))
	}
	b.WriteString(`<li><input type="radio" id="fRepresenta0" name="fRepresenta" value="1"  checked="checked" /><label for="fRepresenta0" class="inline">En nombre propio</label>`)
	b.WriteString(`<input type="radio" id="fRepresenta1" name="fRepresenta" value="2"  /><label for="fRepresenta1" class="inline">En representación de terceros</label></li>`)
	b.WriteString(`<li><label for="fNifT">NIF del representado</label><input type="text" name="fNifT" id="fNifT" value="" maxlength="9" /></li>`)
	b.WriteString(`<li><label for="fNombreT">Apellidos y nombre del representado</label><input type="text" name="fNombreT" id="fNombreT" value="" maxlength="40" /></li>`)
	b.WriteString(`<li><label for="fCodSolicitud">Código electrónico</label><input type="text" id="fCodSolicitud" name="fCodSolicitud" value="" maxlength="16" /></li>`)
	b.WriteString(`<li><label for="fFecSolDesde">Fecha desde</label><input type="text" id="fFecSolDesde" name="fFecSolDesde" value="" /></li>`)
	b.WriteString(`<li><label for="fFecSolHasta">Fecha hasta</label><input type="text" id="fFecSolHasta" name="fFecSolHasta" value="" /></li></ul>`)
	for i, req := range found {
		at := req.At.In(soap.Madrid)
		// The state of a denied request is not measured: it is taken as
		// issued too, as its certificate is.
		state := "Emitido"
		if req.processing {
			state = "En tramitación"
		}
		now := time.Now().In(soap.Madrid)
		form, _ := sedeFormAtCode(req.Code)
		b.WriteString(`<h2 class="seccionSalida bloque_100">Datos del trámite</h2><div class="conborde bloque_100" ><ul class="AEAT_form lista_espaciada">` + strings.Join(procedureRows(form), "") + `</ul></div>`)
		b.WriteString(`<br /><h2 class="seccionSalida bloque_100">Datos de la certificación solicitada</h2><div class="conborde bloque_100" ><ul class="AEAT_form lista_espaciada">`)
		b.WriteString(row("Titular", holder+" - "+sedeHolderName) + row("Código electrónico de la solicitud", req.CSV) +
			row("Fecha de la solicitud", at.Format(sedeDateLayout)) + row("Hora de la solicitud", at.Format("15:04:05")) +
			row("Estado de tramitación", state) + row("Órgano competente", sedeOffice) + row("Forma de entrega", "Internet") +
			row("Fecha de la consulta", now.Format(sedeDateLayout)) + row("Hora de la consulta", now.Format("15:04:05")))
		b.WriteString(`</ul></div><br /><ul class="AEAT_form lista_espaciada"><li><img src="/static_files/common/internet/dep/aduanas//imagenes/acro.gif" alt="Documento PDF" width="16" height="16"/></li>`)
		q := url.Values{"CSV": {req.DocumentCSV}, "ANAGRAMA": {"FAKE"}, "COMPLETA": {"SI"}, "ORIGEN": {"C"}, "NIF": {holder}}
		fmt.Fprintf(&b, `<li><strong class="azul">Enlace</strong>&nbsp;<a id="infraDS_enlace_%d" class="ventanaNueva" href="%s?%s"><span class="notraducir">%s</span></a><script>x()</script></li></ul>`,
			1000000000000000+i, SedePathCollect, esc(q.Encode()), esc(SedeTextCollect))
	}
	b.WriteString(`<br /><div class="AEAT_bloque_botones"><input type="button" id="Volver" name="Volver" class="AEAT_boton" value="Volver"  /><input type="button" id="Limpiar" name="Limpiar" class="AEAT_boton" value="Limpiar"  /><input type="submit" id="Enviar" name="Enviar"  class="AEAT_boton_main" value="Enviar"  /></div></form>`)
	b.WriteString(pageTail)
	return b.String()
}

func sedeFormAtCode(code string) (sedeForm, bool) {
	i := slices.IndexFunc(sedeForms, func(f sedeForm) bool { return f.Code == code })
	if i < 0 {
		return sedeForm{}, false
	}
	return sedeForms[i], true
}

func errorPage(msg string) string {
	return pageHead("Error") + alerts(msg) + pageTail
}

// writeErrorPage299 answers the error page of the AEAT.
func writeErrorPage299(w http.ResponseWriter) {
	link := "https://www1.agenciatributaria.gob.es/soporteaeat/Formularios.nsf/soporteOnline.php?OpenForm&codigoError=99999&ref=" + SedeErrorRef
	w.Header().Set("Content-Type", "text/html; charset="+strings.ToUpper(charset.ISO885915))
	w.WriteHeader(SedeStatusErrorPage)
	writeHTML(w, pageHead("Error")+`<div class='AEAT_bloque_errores'><ul><li>`+SedeTextErrorPage+`</li><li>Identificacion del error: `+SedeErrorCode+
		`</li><li><a href="`+esc(link)+`">`+esc(link)+`</a></li></ul></div>`+pageTail)
}
