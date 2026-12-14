package fakeaeat

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/uesteibar/aeat-cli/internal/nif"
	"github.com/uesteibar/aeat-cli/internal/soap"
)

// Response codes and messages of the fake. The codes are those of the
// official document; the messages are the fake's own words.
// consultaMaxRangeDays is the most days between FechaInicio and FechaFin
// that AEAT Consulta accepts. The fake keeps its own value, apart from the
// client's check, so that the two are tested against docs/aeat-contract.md
// each on its own.
const consultaMaxRangeDays = 90

const (
	msgOK = "Correcto"

	consultaNotInCensus  = "01"
	consultaBadTipo      = "02"
	consultaBadEstado    = "03"
	consultaBadInicio    = "04"
	consultaBadFin       = "05"
	consultaFinBefore    = "06"
	consultaRangeTooLong = "07"
	consultaNotAllowed   = "08"
	consultaServerError  = "09"

	accesoBadOperacion  = "01"
	accesoNotAllowed    = "02"
	accesoAlreadyOpened = "03"
	accesoNotOpened     = "04"
	accesoCommunication = "05"
	accesoAnnulled      = "06"
	accesoUnknown       = "09"
)

var messages = map[string]string{
	"consulta" + consultaNotInCensus:  "El NIF no figura en el censo",
	"consulta" + consultaBadTipo:      "TipoEnvio no valido",
	"consulta" + consultaBadEstado:    "Estado no valido",
	"consulta" + consultaBadInicio:    "FechaInicio no valida",
	"consulta" + consultaBadFin:       "FechaFin no valida",
	"consulta" + consultaFinBefore:    "FechaFin anterior a FechaInicio",
	"consulta" + consultaRangeTooLong: "El rango máximo de consulta es de tres meses",
	"consulta" + consultaNotAllowed:   "No esta autorizado a consultar este NIF",
	"consulta" + consultaServerError:  "ClavePaginacion no valida",
	"acceso" + accesoBadOperacion:     "Operacion no valida",
	"acceso" + accesoNotAllowed:       "No esta autorizado a acceder a este envio",
	"acceso" + accesoAlreadyOpened:    "La notificacion ya ha sido comparecida",
	"acceso" + accesoNotOpened:        "La notificacion no ha sido comparecida",
	"acceso" + accesoCommunication:    "No se puede comparecer una comunicacion",
	"acceso" + accesoAnnulled:         "La comunicacion ha sido anulada",
	"acceso" + accesoUnknown:          "No existe el envio",
}

func message(s soap.Service, code string) string { return messages[string(s)+code] }

// rejectionDays is the legal period of a notification: after it the
// notification counts as rejected and a download no longer needs a C.
const rejectionDays = 10

// downloadableAt is the time from which D works on a pending notification:
// midnight in Madrid at the end of the tenth day after it was made available.
func downloadableAt(madeAvailable time.Time) time.Time {
	d := madeAvailable.In(soap.Madrid)
	return time.Date(d.Year(), d.Month(), d.Day()+rejectionDays+1, 0, 0, 0, 0, soap.Madrid)
}

// state is the scenario as the server changes it. The caller holds the lock.
type state struct {
	sc *Scenario
}

func (st *state) person(n string) (Person, bool) {
	name := st.sc.CensusName(n)
	return Person{NIF: n, Name: name}, name != ""
}

// mayActFor reports whether holder may see the items of n.
func (st *state) mayActFor(holder, n string) bool {
	if holder == n {
		return true
	}
	for _, a := range st.sc.Authorizations {
		if a.Holder == holder && a.NIF == n {
			return true
		}
	}
	return false
}

func (st *state) pageSize() int {
	if st.sc.PageSize > 0 {
		return st.sc.PageSize
	}
	return DefaultPageSize
}

func (st *state) consulta(holder string, r soap.RawConsultaRequest) soap.ConsultaResponse {
	fail := func(code string) soap.ConsultaResponse {
		return soap.ConsultaResponse{Code: code, Message: message(soap.ServiceConsulta, code)}
	}
	if _, ok := st.person(r.Nif); !ok || !nif.Valid(r.Nif) {
		return fail(consultaNotInCensus)
	}
	tipo := soap.TipoEnvio(r.TipoEnvio)
	if tipo != soap.TipoComunicacion && tipo != soap.TipoNotificacion && tipo != soap.TipoTodos {
		return fail(consultaBadTipo)
	}
	estado := soap.Estado(r.Estado)
	if estado != soap.EstadoAccedido && estado != soap.EstadoPendiente && estado != soap.EstadoTodos {
		return fail(consultaBadEstado)
	}
	from, err := soap.ParseDate(r.FechaInicio)
	if err != nil {
		return fail(consultaBadInicio)
	}
	to, err := soap.ParseDate(r.FechaFin)
	if err != nil {
		return fail(consultaBadFin)
	}
	if to.Before(from) {
		return fail(consultaFinBefore)
	}
	if soap.DaysBetween(from, to) > consultaMaxRangeDays {
		return fail(consultaRangeTooLong)
	}
	if !st.mayActFor(holder, r.Nif) {
		return fail(consultaNotAllowed)
	}
	offset := 0
	if r.ClavePaginacion != "" && r.ClavePaginacion != soap.FirstPageKey {
		offset, err = strconv.Atoi(r.ClavePaginacion)
		if err != nil || offset <= 0 {
			return fail(consultaServerError)
		}
	}

	rol := soap.RolTitular
	if holder != r.Nif {
		rol = soap.RolAutorizado
	}
	var found []Item
	for _, it := range st.sc.Items {
		day := soap.DateOf(it.MadeAvailable.In(soap.Madrid))
		if it.NIF != r.Nif || day.Before(from) || to.Before(day) {
			continue
		}
		if tipo != soap.TipoTodos && it.Type != string(tipo) {
			continue
		}
		if estado != soap.EstadoTodos && it.State != string(estado) {
			continue
		}
		found = append(found, it)
	}
	slices.SortStableFunc(found, func(a, b Item) int {
		if c := a.MadeAvailable.Compare(b.MadeAvailable); c != 0 {
			return c
		}
		return compareStrings(a.ID, b.ID)
	})
	if offset > len(found) {
		return fail(consultaServerError)
	}
	resp := soap.ConsultaResponse{Code: soap.CodeOK, Message: msgOK}
	end := min(offset+st.pageSize(), len(found))
	for _, it := range found[offset:end] {
		resp.Envios = append(resp.Envios, soap.Envio{
			NumeroCertificado:      it.ID,
			Rol:                    rol,
			Estado:                 soap.Estado(it.State),
			TipoEnvio:              soap.TipoEnvio(it.Type),
			FechaPuestaDisposicion: it.MadeAvailable,
			Asunto:                 it.Subject,
			NifTitular:             it.NIF,
			NifDestinatario:        it.NIF,
		})
	}
	if end < len(found) {
		resp.ClavePaginacion = strconv.Itoa(end)
	}
	return resp
}

func compareStrings(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func (st *state) acceso(holder string, r soap.RawAccesoRequest, now time.Time) soap.AccesoResponse {
	fail := func(code string) soap.AccesoResponse {
		return soap.AccesoResponse{NumeroCertificado: r.NumeroCertificado, Code: code, Message: message(soap.ServiceAcceso, code)}
	}
	op := soap.Operacion(r.Operacion)
	if op != soap.Comparecer && op != soap.Descargar {
		return fail(accesoBadOperacion)
	}
	i := slices.IndexFunc(st.sc.Items, func(it Item) bool { return it.ID == r.NumeroCertificado })
	if i < 0 {
		return fail(accesoUnknown)
	}
	it := &st.sc.Items[i]
	if !st.mayActFor(holder, it.NIF) {
		return fail(accesoNotAllowed)
	}
	certified := false
	switch {
	case it.Type == string(soap.TipoComunicacion) && op == soap.Comparecer:
		return fail(accesoCommunication)
	case it.Type == string(soap.TipoComunicacion) && it.Annulled:
		return fail(accesoAnnulled)
	case it.Type == string(soap.TipoNotificacion) && op == soap.Comparecer:
		if it.State == StateAccessed {
			return fail(accesoAlreadyOpened)
		}
		certified = true
	case it.Type == string(soap.TipoNotificacion) && it.State == StatePending:
		if now.Before(downloadableAt(it.MadeAvailable)) {
			return fail(accesoNotOpened)
		}
	}
	if it.State == StatePending {
		it.State = StateAccessed
		it.AccessedAt = now
	}
	return st.document(it, certified)
}

func (st *state) document(it *Item, certified bool) soap.AccesoResponse {
	p, _ := st.person(it.NIF)
	kind := "Notificacion"
	if it.Type == string(soap.TipoComunicacion) {
		kind = "Comunicacion"
	}
	resp := soap.AccesoResponse{
		Code:              soap.CodeOK,
		Message:           msgOK,
		NumeroCertificado: it.ID,
		Metadatos: &soap.MetadatosPrivados{
			NifTitular:             it.NIF,
			NombreTitular:          p.Name,
			NifDestinatario:        it.NIF,
			NombreDestinatario:     p.Name,
			FechaEmision:           it.MadeAvailable,
			FechaAcceso:            it.AccessedAt,
			NombreOficinaRemitente: "OFICINA DE PRUEBAS",
			Concepto:               it.Subject,
			CSVDocumentoPDF:        "PRUEBA" + it.ID,
		},
		DocumentoPDF: testPDF(kind+" "+it.ID, it.Subject),
	}
	if certified {
		resp.Metadatos.CSVCertificacionPDF = "CERTIF" + it.ID
		resp.CertificacionPDF = testPDF("Certificacion del acceso al envio "+it.ID, "Fecha de acceso "+it.AccessedAt.In(soap.Madrid).Format(time.DateTime))
	}
	return resp
}

func (st *state) autorizados(holder string) soap.AutorizadosResponse {
	resp := soap.AutorizadosResponse{Code: soap.CodeOK, Message: msgOK}
	for _, a := range st.sc.Authorizations {
		if a.Holder != holder {
			continue
		}
		p, _ := st.person(a.NIF)
		resp.Autorizados = append(resp.Autorizados, soap.Autorizado{NIF: a.NIF, Nombre: p.Name, Tipo: soap.TipoRepresentacion(a.Type)})
	}
	return resp
}

// vnif answers VNifV2 for one pair: identified (with the census name, as the
// AEAT manual says) when the name is the census
// name, similar (with the census name) when only the first word is the
// same, not identified otherwise. Accents do not count. These are the
// fake's own rules: the AEAT does not publish its own.
func (st *state) vnif(r soap.VNifRequest) (result soap.VNifResult, text, name string) {
	p, ok := st.person(r.NIF)
	got, want := strings.Fields(foldName(r.Name)), strings.Fields(foldName(p.Name))
	switch {
	case ok && slices.Equal(got, want):
		return soap.VNifIdentified, soap.VNifTextIdentified, p.Name
	case ok && len(got) > 0 && len(want) > 0 && got[0] == want[0]:
		return soap.VNifSimilar, soap.VNifTextSimilar, p.Name
	}
	return soap.VNifNotIdentified, soap.VNifTextNotIdentified, r.Name
}

// Texts of the fake's ConsultaExt errors and receipt page. They are the
// fake's own words, with the parts that the client looks for.
const (
	textNoFiling        = "No ha presentado la declaración para los datos indicados"
	textCensusName      = "Error en la identificación del NIF"
	textModelNotSupport = "Los datos de este modelo no están disponibles para esta consulta"
	textNotAllowed      = "No está autorizado a consultar este NIF"
	pageNoCSV           = "<html><body><p>El CSV no existe</p></body></html>"
)

// fakeUnsupportedModels give the "not available" error in the fake.
var fakeUnsupportedModels = []string{"840"}

// consultaExt answers one ConsultaExt query of holder: the filings, or the
// text of an error. result goes to the call log.
func (st *state) consultaExt(holder string, q soap.DeclarationsQuery) (filings []soap.Filing, errText, result string) {
	p, ok := st.person(q.NIF)
	switch {
	case !st.mayActFor(holder, q.NIF):
		return nil, textNotAllowed, soap.DeclarationsAEATError
	case !ok || !slices.Equal(strings.Fields(foldName(q.Name)), strings.Fields(foldName(p.Name))):
		return nil, textCensusName, soap.DeclarationsCensusName
	case slices.Contains(fakeUnsupportedModels, q.Model):
		return nil, textModelNotSupport, soap.DeclarationsModelNotSupported
	}
	for _, f := range st.sc.Filings {
		if f.NIF == q.NIF && f.Model == q.Model && f.Year == q.Year && (q.Period == "" || f.Period == q.Period) {
			filings = append(filings, soap.Filing{
				Year: f.Year, Model: f.Model, Period: f.Period, NIF: f.NIF, CSV: f.CSV,
				File: f.File, Receipt: f.Receipt, PreviousReceipt: f.PreviousReceipt, FiledAt: f.FiledAt,
			})
		}
	}
	if len(filings) == 0 {
		return nil, textNoFiling, msgOK
	}
	return filings, "", msgOK
}

// receipt is the PDF of the filing with this CSV.
func (st *state) receipt(csv string) ([]byte, bool) {
	for _, f := range st.sc.Filings {
		if f.CSV == csv {
			return testPDF("Justificante de presentacion de prueba", "Modelo "+f.Model+" ejercicio "+f.Year+" periodo "+f.Period, "Justificante "+f.Receipt), true
		}
	}
	return nil, false
}

// foldName is a name in capitals without accents.
func foldName(s string) string {
	return strings.Map(func(r rune) rune {
		if i := strings.IndexRune(accented, r); i >= 0 {
			return []rune(plain)[len([]rune(accented[:i]))]
		}
		return r
	}, strings.ToUpper(s))
}

const (
	accented = "ÁÀÄÉÈËÍÌÏÓÒÖÚÙÜ"
	plain    = "AAAEEEIIIOOOUUU"
)
