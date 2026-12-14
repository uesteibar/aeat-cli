// Package sede requests tax certificates on the AEAT Sede and collects
// their PDFs. It knows the forms and pages; the HTTP calls go through a
// Fetcher, which the broker builds on its mTLS client. It never imports a
// UI package.
package sede

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/uesteibar/aeat-cli/internal/nif"
)

// Kinds of form field, as the type attribute of the input names them.
const (
	KindRadio  = "radio"
	KindSelect = "select"
	KindText   = "text"
	KindHidden = "hidden"
	KindSubmit = "submit"
	KindButton = "button"
)

// Sources: where the value of a param comes from.
const (
	SourceChoice  = "choice"  // a caller value among Choices; Choices[0] is the default
	SourceFixed   = "fixed"   // always Choices[0]
	SourceEmpty   = "empty"   // a text field, always sent empty
	SourceYear    = "year"    // --year, one of the years the live form offers
	SourceCountry = "country" // a name or code among the live options
	SourceText    = "text"    // free text from the caller, checked by Check
)

// Flags of the CLI, without dashes. Args are keyed by them.
const (
	FlagPurpose        = "purpose"
	FlagYear           = "year"
	FlagModel          = "model"
	FlagCountry        = "country"
	FlagEUCountry      = "eu-country"
	FlagEpigrafe       = "epigrafe"
	FlagSection        = "section"
	FlagHistory        = "history"
	FlagNoRecipients   = "no-recipients"
	FlagContractorNIF  = "contractor-nif"
	FlagContractorName = "contractor-name"
)

// FlagSet is the value of a bool flag that is given.
const FlagSet = "true"

// CountryNone is the caller value that picks "no treaty" or "no country".
const CountryNone = "none"

// The fields every request form has, and what a request in one's own name
// sends in them.
const (
	FieldRepresentation    = "fTipoRepresentacion"
	RepresentationOwn      = "1"
	RepresentationOwnLabel = "En nombre propio"
	FieldThirdNIF          = "fNifT"
	FieldThirdName         = "fNombreT"
	ButtonValidate         = "validarSolicitud"
)

// Choice is one value the CLI can send in a field, with the label the live
// form must show for it. A request never sends a value whose label differs.
type Choice struct {
	Flag  string // the caller value; empty for a fixed value or a bool flag left out
	Value string
	Label string
	// Echo is what the review page writes in the hidden field for this
	// choice, when it is neither the value nor the label. Empty when it is
	// one of them.
	Echo string
}

// Param is one field of a form that a request fills.
type Param struct {
	Field    string
	Kind     string // KindRadio, KindSelect or KindText
	Source   string
	Flag     string // empty: the caller cannot set it
	Bool     bool   // the flag takes no value
	Required bool
	Choices  []Choice
	// None is the option that CountryNone picks; Default is the option
	// sent when the flag is left out (eu-country).
	None, Default *Choice
	Check         func(string) error // SourceText only
	// ReviewRow, when set, is a row of the review page that must show the
	// label of the chosen value.
	ReviewRow string
	Help      string // English, one line
}

// Type is one certificate.
type Type struct {
	Name   string // the CLI name
	Code   string // the AEAT procedure code
	Path   string // the form; its action is the same path
	Status string // fTramite of the status query
	Help   string // English: what the certificate shows
	Params []Param
}

var (
	fechaActual  = Choice{Value: "1", Label: "En la fecha actual"}
	momentoParam = Param{Field: "fMomentoDeterminacionEcot", Kind: KindRadio, Source: SourceFixed, Choices: []Choice{fechaActual}}
	fechaPasada  = Param{Field: "fFechaPasada", Kind: KindText, Source: SourceEmpty}
	yearParam    = Param{Field: "fEjercicio", Kind: KindSelect, Source: SourceYear, Flag: FlagYear, Required: true,
		Help: "the tax year, one of the years the form offers"}
)

// Types is the table of the 13 certificates (checked against
// internal/fakeaeat/sede_forms.json).
var Types = []Type{
	{Name: "corriente", Code: "G304", Path: "/wlpl/EMCE-JDIT/ECOTInternetCiudadanosServlet", Status: "G3042",
		Help: "up to date with tax obligations",
		Params: []Param{
			{Field: "fTipoCertificado", Kind: KindRadio, Source: SourceChoice, Flag: FlagPurpose, ReviewRow: "Tipo de Certificado",
				Help: "what the certificate is for",
				Choices: []Choice{
					{Flag: "generico", Value: "G1", Label: "Encontrarse al corriente de las obligaciones tributarias. Genérico (finalidad distinta de las 4 anteriores)"},
					{Flag: "sector-publico", Value: "C1", Label: "Encontrarse al corriente de las obligaciones tributarias para contratar con el sector público"},
					{Flag: "subvenciones", Value: "B1", Label: "Encontrarse al corriente de las obligaciones tributarias para obtener subvenciones públicas"},
					{Flag: "transporte", Value: "T1", Label: "Encontrarse al corriente de las obligaciones tributarias para obtener autorizaciones de transporte"},
					{Flag: "extranjeria", Value: "E1", Label: "Encontrarse al corriente de las obligaciones tributarias para obtener autorizaciones de trabajo/residencia por extranjeros"},
				}},
			momentoParam,
			fechaPasada,
		}},
	{Name: "irpf", Code: "G306", Path: "/wlpl/CERE-EMCE/InternetServlet", Status: "G3060",
		Help:   "income tax (IRPF) return of one year",
		Params: []Param{yearParam}},
	{Name: "residencia", Code: "G305", Path: "/wlpl/EMCE-JDIT/ServletResFiscalInternet", Status: "G3050",
		Help: "tax residence in Spain, for a tax treaty",
		Params: []Param{
			{Field: "fModelo", Kind: KindRadio, Source: SourceChoice, Flag: FlagModel, Help: "general, or directive (article 2 of Directive 2011/96/EU)",
				Choices: []Choice{
					{Flag: "general", Value: "R1", Label: "General"},
					{Flag: "directive", Value: "R2", Label: "Específico para el artículo 2 de la Directiva 2011/96/UE"},
				}},
			{Field: "fPais", Kind: KindSelect, Source: SourceCountry, Flag: FlagCountry, Required: true,
				Help: "the treaty country, by name or AEAT code, or none",
				None: &Choice{Value: "000", Label: "Sin Convenio"}},
			{Field: "fPaisUE", Kind: KindSelect, Source: SourceCountry, Flag: FlagEUCountry,
				Help:    "an EU member country, by name or AEAT code (default none)",
				None:    &Choice{Value: "000", Label: "Sin País"},
				Default: &Choice{Value: "000", Label: "Sin País"}},
		}},
	{Name: "censal", Code: "G313", Path: "/wlpl/EMCE-JDIT/ServletSitCenInternet", Status: "G3130",
		Help: "census registration (identification, address, activities)",
		Params: []Param{
			{Field: "fTipoModelo", Kind: KindRadio, Source: SourceChoice, Flag: FlagModel, Help: "general, or reseller (art. 84.Uno.2º LIVA)",
				Choices: []Choice{
					{Flag: "general", Value: "C", Label: "General"},
					{Flag: "reseller", Value: "R", Label: "Específico para acreditar la condición de Revendedor (art. 84. Uno. 2º LIVA)"},
				}},
		}},
	{Name: "iae", Code: "G309", Path: "/wlpl/EMCE-JDIT/ServletAaeeGralnternet", Status: "G3090",
		Help:   "business activities tax (IAE) of one year",
		Params: []Param{yearParam}},
	{Name: "sujeto-pasivo-iva", Code: "G311", Path: "/wlpl/EMCE-JDIT/ServletSolSpivaInternet", Status: "G3110",
		Help: "VAT taxable person for one activity heading",
		Params: []Param{
			{Field: "fEpigrafe", Kind: KindText, Source: SourceText, Flag: FlagEpigrafe, Required: true, Check: checkEpigrafe,
				Help: "the activity heading (epígrafe): digits and dots, at most 10"},
			{Field: "fSeccionTarifa", Kind: KindSelect, Source: SourceChoice, Flag: FlagSection, Required: true,
				Help: "the section of the tariff",
				Choices: []Choice{
					{Flag: "empresarial", Value: "1", Label: "Empresarial"},
					{Flag: "profesional", Value: "2", Label: "Profesional"},
					{Flag: "artistica", Value: "3", Label: "Artística"},
					{Flag: "no-economica", Value: "4", Label: "No económica"},
				}},
		}},
	{Name: "roi", Code: "G312", Path: "/wlpl/EMCE-JDIT/ServletRoiInternet", Status: "G3120",
		Help: "registration as an intra-community operator (ROI)",
		Params: []Param{
			{Field: "fTipoModelo", Kind: KindRadio, Source: SourceChoice, Flag: FlagHistory, Bool: true, Help: "the history of registrations and removals",
				Choices: []Choice{
					// The review page of the history is not measured: it has no
					// Echo, so a text of its own stops the request.
					{Value: "O", Label: "De operador intracomunitario", Echo: "OPERADOR_INTRACOMUNITARIO"},
					{Flag: FlagSet, Value: "H", Label: "De operador intracomunitario histórico (ALTAS/BAJAS)"},
				}},
		}},
	{Name: "iva", Code: "G307", Path: "/wlpl/EMCE-JDIT/ServletIvaInternet", Status: "G3070",
		Help:   "VAT returns of one year",
		Params: []Param{yearParam}},
	{Name: "autoliquidaciones", Code: "G318", Path: "/wlpl/EMCE-JDIT/ServletSolAutPeriodicasInternet", Status: "G3180",
		Help:   "periodic self-assessments of one year",
		Params: []Param{yearParam}},
	{Name: "ingresos", Code: "RA16", Path: "/wlpl/EMCE-JDIT/ServletSolAutIngresoInternet", Status: "RA160",
		Help:   "payments made in one year",
		Params: []Param{yearParam}},
	{Name: "resumen-190", Code: "G316", Path: "/wlpl/EMCE-JDIT/ServletSol190Internet", Status: "G3160",
		Help: "the annual withholding summary (model 190) of one year",
		Params: []Param{
			{Field: "fTipoCert", Kind: KindRadio, Source: SourceChoice, Flag: FlagNoRecipients, Bool: true, Help: "without the list of recipients",
				Choices: []Choice{
					{Value: "RI0", Label: "Con relación de perceptores"},
					{Flag: FlagSet, Value: "RI1", Label: "Sin relación de perceptores"},
				}},
			yearParam,
		}},
	{Name: "contratistas", Code: "G303", Path: "/wlpl/EMCE-JDIT/ContratistasInternetServlet", Status: "G3030",
		Help: "contractors and subcontractors (art. 43.1.f LGT)",
		Params: []Param{
			{Field: "fNifContratista", Kind: KindText, Source: SourceText, Flag: FlagContractorNIF, Required: true, Check: checkNIF,
				Help: "the NIF of the contractor"},
			{Field: "fNombreContratista", Kind: KindText, Source: SourceText, Flag: FlagContractorName, Check: checkName,
				Help: "the name of the contractor"},
			momentoParam,
			fechaPasada,
		}},
	{Name: "arrendadores", Code: "G325", Path: "/wlpl/EMCE-JDIT/ServletAaeeArrInternet", Status: "G3250",
		Help: "exemption from withholding for landlords"},
}

// Lookup finds a type by its CLI name.
func Lookup(name string) (Type, bool) {
	i := slices.IndexFunc(Types, func(t Type) bool { return t.Name == name })
	if i < 0 {
		return Type{}, false
	}
	return Types[i], true
}

// Names lists the CLI names, in the order of the table.
func Names() []string {
	names := make([]string, len(Types))
	for i, t := range Types {
		names[i] = t.Name
	}
	return names
}

// Flags lists the flags the caller can give for t.
func (t Type) Flags() []Param {
	var out []Param
	for _, p := range t.Params {
		if p.Flag != "" {
			out = append(out, p)
		}
	}
	return out
}

var (
	epigrafeRe = regexp.MustCompile(`^[0-9][0-9.]{0,9}$`)
	yearRe     = regexp.MustCompile(`^[0-9]{4}$`)
)

const maxNameLen = 125

func checkEpigrafe(s string) error {
	if !epigrafeRe.MatchString(s) {
		return fmt.Errorf("--%s takes digits and dots, at most 10", FlagEpigrafe)
	}
	return nil
}

func checkNIF(s string) error {
	if !nif.Check(s) {
		return fmt.Errorf("--%s must be a NIF, NIE or CIF with its right control character", FlagContractorNIF)
	}
	return nil
}

func checkName(s string) error {
	if len([]rune(s)) > maxNameLen || strings.ContainsAny(s, "\r\n\t<>") {
		return fmt.Errorf("--%s takes one line of at most %d characters", FlagContractorName, maxNameLen)
	}
	return nil
}

// Args are the caller values, keyed by flag. A bool flag that is given has
// the value FlagSet.
type Args map[string]string

// Validate checks args against t before any call: unknown flags, missing
// required flags, values outside the fixed choices, and the shape of years
// and texts. Years and countries are checked against the live form later.
func Validate(t Type, args Args) error {
	flags := map[string]Param{}
	for _, p := range t.Flags() {
		flags[p.Flag] = p
	}
	for f, v := range args {
		if v == "" {
			continue
		}
		if _, ok := flags[f]; !ok {
			return invalid("--%s does not apply to %s", f, t.Name)
		}
	}
	for _, p := range t.Flags() {
		v := args[p.Flag]
		if v == "" {
			if p.Required {
				return invalid("%s needs --%s: %s", t.Name, p.Flag, p.Help)
			}
			continue
		}
		if !encodable(v) {
			return invalid("--%s has a character the Sede cannot take: its forms are in ISO-8859-15", p.Flag)
		}
		switch p.Source {
		case SourceChoice:
			if _, ok := p.choice(v); !ok {
				if p.Bool {
					return invalid("--%s takes no value", p.Flag)
				}
				return invalid("--%s must be one of: %s", p.Flag, strings.Join(p.Values(), ", "))
			}
		case SourceYear:
			if !yearRe.MatchString(v) {
				return invalid("--%s takes a year of 4 digits", p.Flag)
			}
		case SourceCountry:
			if strings.TrimSpace(v) == "" || len(v) > 60 {
				return invalid("--%s takes a country name or AEAT code", p.Flag)
			}
		case SourceText:
			if err := p.Check(v); err != nil {
				return invalid("%s", err.Error())
			}
		}
	}
	return nil
}

// choice returns the choice for a caller value; an empty value is the
// default, Choices[0].
func (p Param) choice(v string) (Choice, bool) {
	if v == "" {
		return p.Choices[0], true
	}
	i := slices.IndexFunc(p.Choices, func(c Choice) bool { return c.Flag == v })
	if i < 0 {
		return Choice{}, false
	}
	return p.Choices[i], true
}

// Values lists the values the caller can give for a choice param; nil for
// any other param and for a bool flag.
func (p Param) Values() []string {
	if p.Source != SourceChoice || p.Bool {
		return nil
	}
	var out []string
	for _, c := range p.Choices {
		if c.Flag != "" {
			out = append(out, c.Flag)
		}
	}
	return out
}
