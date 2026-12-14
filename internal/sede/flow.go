package sede

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/uesteibar/aeat-cli/internal/nif"
)

// Stable codes of an Error. They are the codes of the protocol.
const (
	CodeInvalidArgument = "invalid_argument"
	CodeUnexpectedPage  = "unexpected_page"
	CodeDenied          = "certificate_denied"
	// CodeRefused: the AEAT issues no certificate and says why, before the
	// firma. Nothing was sent.
	CodeRefused  = "certificate_refused"
	CodeNotFound = "not_found"
	CodeAEAT     = "aeat_error" // the AEAT answered its error page
)

// Error is a refusal or a page the flow does not know. Message is English
// for people and agents; AEATMessage is the text of the page, masked. Page
// reports the page that the flow does not know.
type Error struct {
	Code        string
	Message     string
	AEATMessage string
	Page        *PageReport
}

func (e *Error) Error() string      { return e.Message }
func (e *Error) StableCode() string { return e.Code }

func invalid(format string, a ...any) error {
	return &Error{Code: CodeInvalidArgument, Message: fmt.Sprintf(format, a...)}
}

// Pages the flow reads and links it follows.
const (
	PathStatus  = "/wlpl/inwinvoc/es.aeat.dit.adu.emce.recogidaCertInt.RceAcciones"
	PathCollect = "/wlpl/inwinvoc/es.aeat.dit.adu.eeca.catalogo.vis.Visualiza"
	// PathCotejo gives a PDF for its CSV.
	PathCotejo = "/wlpl/KATA-APLI/cotejo/CotejoDocIdSv"

	// SimilarMarker is in the answer to a request that is like one of the
	// same day: the AEAT makes no new certificate and offers that one.
	SimilarMarker  = "Hoy se ha recibido una solicitud similar que ya ha sido expedida"
	ButtonDownload = "descarga"

	ReviewMarker = "Revise los datos introducidos"
	FirmaBasica  = "FirmaBasica"
	CapacityRow  = "En calidad de"
	Titular      = "Titular"
	ProcedureRow = "Procedimiento"

	RowReference = "Referencia"
	RowDate      = "Fecha"
	RowTime      = "Hora"
	RowCSV       = "Código electrónico de la solicitud"
	RowOffice    = "Órgano competente"
	RowType      = "Tipo de Certificado"

	// The rows of a result of the status query.
	RowHolder   = "Titular" // the first one
	RowState    = "Estado de tramitación"
	StateIssued = "Emitido"

	DenialMarker = "Se deniega el certificado"
	StatusEmpty  = "No existe ninguna certificación con esta petición"

	CSVLength  = 16
	DateLayout = "02-01-2006" // the status query takes dd-mm-yyyy
	// QueryDays is the longest range of the status query, both days in.
	QueryDays = 7
)

// The firma fields: the AEAT's "firma no criptográfica".
const (
	FieldFIR       = "FIR"
	FieldFIRNIF    = "FIRNIF"
	FieldFIRNombre = "FIRNOMBRE"
	statusSubmit   = "Enviar"

	// Fields of the status query.
	fieldStatusRepresentation = "fRepresenta"
	fieldRequestCode          = "fCodSolicitud"
	fieldDateFrom             = "fFecSolDesde"
	fieldDateTo               = "fFecSolHasta"
)

// Statuses of a Result.
const (
	StatusIssued  = "issued"
	StatusPending = "pending"
	StatusDenied  = "denied"
)

// Fetcher makes the HTTP calls of a flow, in one session (cookies), on the
// Sede host. target is a path with its query. It returns the body as the
// Sede wrote it, with its Content-Type; the form values are sent byte for byte.
// A body comes back for a 200 answer, and for an error page of the AEAT,
// which comes with an error that is an errorPage.
type Fetcher interface {
	Get(ctx context.Context, target, referer string) (body []byte, contentType string, err error)
	Post(ctx context.Context, target string, form url.Values, referer string) (body []byte, contentType string, err error)
	// AddSecret keeps one more value out of the trace.
	AddSecret(v string)
}

// errorPageStatus is the status the AEAT gives its error pages.
const errorPageStatus = 299

// errorPage is the error of an answer that is an error page of the AEAT.
type errorPage interface {
	error
	ErrorPage() bool
}

// Holder is the person of the certificate in use.
type Holder struct {
	NIF  string
	Name string // as the certificate subject gives it, without " - NIF"
}

// Result is one request. CSV is the secret of the request: it never leaves
// the broker.
type Result struct {
	Type        string
	Code        string
	Status      string
	Reference   string
	RequestedAt time.Time
	Office      string
	CertType    string
	Reason      string // a denial: the AEAT text, masked
	CSV         string
	PDF         []byte
	// Reused: the AEAT gave the certificate of an earlier request of the
	// day. There is no Reference and no RequestedAt.
	Reused bool
	// Waiting says why the status query gave no PDF, when it showed results.
	// It is for the log of the broker.
	Waiting string
}

// Flow runs requests. Pause waits between steps; nil is no pause.
type Flow struct {
	Fetch    Fetcher
	Holder   Holder
	Now      func() time.Time
	Location *time.Location
	Pause    func(context.Context) error
	MaxPDF   int
	Origin   string // "https://host" of the Sede, for the addresses in its pages

	otherNames []string // names sent in this request, hidden in reports
	secrets    []string // values kept out of the trace and of every text
}

// keep keeps v out of the trace of the session and out of the AEAT texts the
// flow gives.
func (f *Flow) keep(v string) {
	if v == "" || slices.Contains(f.secrets, v) {
		return
	}
	f.secrets = append(f.secrets, v)
	f.Fetch.AddSecret(v)
}

func (f *Flow) pause(ctx context.Context) error {
	if f.Pause == nil {
		return ctx.Err()
	}
	return f.Pause(ctx)
}

// Request makes one request of t and collects its PDF when it is ready.
// The error is an *Error for a refusal or an unknown page, or the error of
// a call. A Result with a reference comes back even when the collect
// fails: the request exists at the AEAT.
func (f *Flow) Request(ctx context.Context, t Type, args Args) (Result, error) {
	if err := Validate(t, args); err != nil {
		return Result{}, err
	}
	if !encodable(f.Holder.Name) {
		return Result{}, invalid("the holder name of the certificate has a character the Sede cannot take: its forms are in ISO-8859-15")
	}
	f.otherNames = []string{args[FlagContractorName]}
	f.keep(args[FlagContractorName])
	formURL := t.Path
	page, err := f.get(ctx, t, t.Path, "")
	if err != nil {
		return Result{}, at(StepForm, err)
	}
	values, err := f.formValues(t, args, page)
	if err != nil {
		return Result{}, at(StepForm, err)
	}
	if err := f.pause(ctx); err != nil {
		return Result{}, err
	}
	review, err := f.post(ctx, t, page, t.Path, values, formURL)
	if err != nil {
		return Result{}, at(StepReview, err)
	}
	offered, _ := page.FormFor(t.Path) // formValues found it
	sign, err := f.firmaValues(t, args, offered, values, review)
	if err != nil {
		return Result{}, at(StepReview, err)
	}
	if err := f.pause(ctx); err != nil {
		return Result{}, err
	}
	answer, err := f.post(ctx, t, review, t.Path, sign, formURL)
	if err != nil {
		return Result{}, at(StepAnswer, err)
	}
	res, err := f.answer(t, answer)
	if err != nil {
		return res, at(StepAnswer, err)
	}
	if err := f.pause(ctx); err != nil {
		return res, err
	}
	if res.Reused {
		// Without a reference there is nothing to collect later: no PDF, no
		// result.
		if res.PDF, err = f.cotejo(ctx, t, res.CSV); err != nil {
			return Result{}, at(StepCollect, err)
		}
		if DeniedPDF(res.PDF) {
			res.Status = StatusDenied
		}
		return res, nil
	}
	pdf, err := f.collect(ctx, t, res.CSV, res.RequestedAt, 1)
	switch {
	case errors.Is(err, ErrPending):
		var pending *PendingError
		if errors.As(err, &pending) {
			res.Waiting = pending.Why
		}
		if res.Status == StatusIssued {
			res.Status = StatusPending
		}
		return res, nil
	case err != nil:
		return res, err
	}
	res.PDF = pdf
	if DeniedPDF(pdf) {
		res.Status = StatusDenied
	}
	return res, nil
}

// get fetches and reads one page of the flow of t.
func (f *Flow) get(ctx context.Context, t Type, target, referer string) (Page, error) {
	body, contentType, err := f.Fetch.Get(ctx, target, referer)
	if err != nil {
		return Page{}, f.fetchFailed(t, body, contentType, err)
	}
	return f.read(t, body, contentType)
}

// fetchFailed is the error of a failed call. An error page of the AEAT
// gives its text, masked.
func (f *Flow) fetchFailed(t Type, body []byte, contentType string, err error) error {
	var ep errorPage
	if !errors.As(err, &ep) || !ep.ErrorPage() {
		return err
	}
	page, err := f.read(t, body, contentType)
	if err != nil {
		return err
	}
	if len(page.Errors) == 0 {
		page.src.status = errorPageStatus
		return f.unexpected(page, "an error page of %s has no error block", t.Name)
	}
	text := f.pageMessage(page)
	return &Error{Code: CodeAEAT, Message: "the AEAT answered its error page: " + text, AEATMessage: text}
}

// post sends a form of the page from, in its charset, and reads the answer.
func (f *Flow) post(ctx context.Context, t Type, from Page, target string, form url.Values, referer string) (Page, error) {
	form, err := encodeForm(form, from.Charset)
	if err != nil {
		return Page{}, err
	}
	body, contentType, err := f.Fetch.Post(ctx, target, form, referer)
	if err != nil {
		return Page{}, f.fetchFailed(t, body, contentType, err)
	}
	return f.read(t, body, contentType)
}

func (f *Flow) read(t Type, body []byte, contentType string) (Page, error) {
	page, ok := readPage(body, contentType)
	if !ok {
		return Page{}, f.unexpected(page, "a page of %s is in a charset the flow cannot read", t.Name)
	}
	return page, nil
}

// formValues checks the form against the table and builds the validar POST.
func (f *Flow) formValues(t Type, args Args, page Page) (url.Values, error) {
	form, ok := page.FormFor(t.Path)
	if !ok {
		return nil, f.unexpected(page, "the form of %s is not on the page", t.Name)
	}
	v := url.Values{}
	for _, h := range form.Hidden {
		v.Add(h.Name, h.Value)
	}
	if err := wantOption(form, FieldRepresentation, KindRadio, Choice{Value: RepresentationOwn, Label: RepresentationOwnLabel}); err != nil {
		return nil, f.unexpected(page, "%s: %v", t.Name, err)
	}
	v.Set(FieldRepresentation, RepresentationOwn)
	for _, name := range []string{FieldThirdNIF, FieldThirdName} {
		if _, err := wantField(form, name, KindText); err != nil {
			return nil, f.unexpected(page, "%s: %v", t.Name, err)
		}
		v.Set(name, "")
	}
	for _, p := range t.Params {
		value, err := paramValue(form, p, args[p.Flag])
		if err != nil {
			var e *Error
			if errors.As(err, &e) {
				return nil, err
			}
			return nil, f.unexpected(page, "%s: %v", t.Name, err)
		}
		v.Set(p.Field, value)
	}
	button, err := wantField(form, ButtonValidate, KindSubmit)
	if err != nil {
		return nil, f.unexpected(page, "%s: %v", t.Name, err)
	}
	v.Set(ButtonValidate, button.Value)
	return v, nil
}

func wantField(form Form, name, kind string) (Field, error) {
	fl, ok := form.Field(name)
	if !ok {
		return Field{}, fmt.Errorf("no field %s", name)
	}
	if fl.Type != kind {
		return Field{}, mismatchf("field %s is %s, not %s", name, pageValue(fl.Type), kind)
	}
	return fl, nil
}

func wantOption(form Form, name, kind string, c Choice) error {
	fl, err := wantField(form, name, kind)
	if err != nil {
		return err
	}
	for _, o := range fl.Options {
		if o.Value == c.Value {
			if clean(o.Label) != c.Label {
				return mismatchf("option %s of %s reads %q, not %q", c.Value, name, pageValue(o.Label), c.Label)
			}
			return nil
		}
	}
	return fmt.Errorf("no option %s in %s", c.Value, name)
}

// paramValue is the value of one param, checked against the live form.
func paramValue(form Form, p Param, arg string) (string, error) {
	switch p.Source {
	case SourceChoice, SourceFixed:
		c := p.Choices[0]
		if p.Source == SourceChoice {
			c, _ = p.choice(arg)
		}
		return c.Value, wantOption(form, p.Field, p.Kind, c)
	case SourceEmpty:
		_, err := wantField(form, p.Field, p.Kind)
		return "", err
	case SourceText:
		_, err := wantField(form, p.Field, p.Kind)
		return arg, err
	case SourceYear:
		fl, err := wantField(form, p.Field, p.Kind)
		if err != nil {
			return "", err
		}
		var years []string
		for _, o := range fl.Options {
			if o.Value != "" {
				years = append(years, o.Value)
			}
		}
		if !slices.Contains(years, arg) {
			return "", invalid("--%s %s is not offered; the form offers: %s", p.Flag, arg, strings.Join(years, ", "))
		}
		return arg, wantOption(form, p.Field, p.Kind, Choice{Value: arg, Label: arg})
	case SourceCountry:
		fl, err := wantField(form, p.Field, p.Kind)
		if err != nil {
			return "", err
		}
		c, err := country(fl, p, arg)
		if err != nil {
			return "", err
		}
		return c.Value, wantOption(form, p.Field, p.Kind, c)
	}
	return "", fmt.Errorf("unknown source %s", p.Source)
}

// country picks an option by AEAT code or by name, accents and case aside:
// an exact name first, then the names that contain the text.
func country(fl Field, p Param, arg string) (Choice, error) {
	switch {
	case arg == "" && p.Default != nil:
		return *p.Default, nil
	case fold(arg) == CountryNone && p.None != nil:
		return *p.None, nil
	}
	var contains []Option
	for _, o := range fl.Options {
		if o.Value == "" {
			continue
		}
		if o.Value == arg || fold(o.Label) == fold(arg) {
			return Choice{Value: o.Value, Label: o.Label}, nil
		}
		if strings.Contains(fold(o.Label), fold(arg)) {
			contains = append(contains, o)
		}
	}
	switch len(contains) {
	case 1:
		return Choice{Value: contains[0].Value, Label: contains[0].Label}, nil
	case 0:
		return Choice{}, invalid("--%s %q matches no country of the form", p.Flag, arg)
	}
	names := make([]string, len(contains))
	for i, o := range contains {
		names[i] = o.Label
	}
	return Choice{}, invalid("--%s %q matches several countries: %s", p.Flag, arg, strings.Join(names, "; "))
}

// minShortForm is the fewest runes of a hidden value that can stand for a
// longer label.
const minShortForm = 3

// namesSent reports whether the text of a hidden field of the review page
// names the option that was sent, and no other one. The Sede writes there
// the label of the option or a short form of it, not its value. offered is
// the form as the Sede served it.
func namesSent(offered Form, field, sent, shown string) bool {
	fl, ok := offered.Field(field)
	if !ok {
		return false
	}
	i := slices.IndexFunc(fl.Options, func(o Option) bool { return o.Value == sent })
	if i < 0 {
		return false
	}
	label := clean(fl.Options[i].Label)
	if label != "" && clean(shown) == label {
		return true
	}
	short := fold(shown)
	if len([]rune(short)) < minShortForm || !strings.Contains(fold(label), short) {
		return false
	}
	return !slices.ContainsFunc(fl.Options, func(o Option) bool {
		return o.Value != sent && strings.Contains(fold(o.Label), short)
	})
}

// refusal is what the AEAT says on an answer to validar that has nothing to
// sign: the form shown again, or a page with the review notice. It is "" for
// any other page.
func (f *Flow) refusal(t Type, page Page) string {
	if len(page.Errors) == 0 {
		return ""
	}
	form, _ := page.FormFor(t.Path)
	if slices.ContainsFunc(form.Hidden, func(h Pair) bool { return h.Name == FieldFIR }) {
		return ""
	}
	_, again := form.Field(ButtonValidate)
	if !again && !strings.Contains(fold(page.Text), fold(ReviewMarker)) {
		return ""
	}
	return f.pageMessage(page)
}

// pageMessage is the text of the error blocks of a page, masked, with no
// control characters and at most maxErrorText long.
func (f *Flow) pageMessage(page Page) string {
	text := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, strings.Join(page.Errors, " "))
	return truncate(f.mask(text), maxErrorText)
}

// echoes reports whether shown is the Echo of the choice that was sent.
func (p Param) echoes(sent, shown string) bool {
	return slices.ContainsFunc(p.Choices, func(c Choice) bool { return c.Echo != "" && c.Value == sent && c.Echo == shown })
}

// firmaValues checks the review page and builds the firma POST. offered is
// the form that sent answers.
func (f *Flow) firmaValues(t Type, args Args, offered Form, sent url.Values, page Page) (url.Values, error) {
	if msg := f.refusal(t, page); msg != "" {
		return nil, &Error{Code: CodeRefused, Message: "the AEAT issues no " + t.Name + " certificate: " + msg, AEATMessage: msg}
	}
	if !strings.Contains(fold(page.Text), fold(ReviewMarker)) {
		also := ""
		if len(page.Errors) > 0 {
			also = ", an error block"
		}
		return nil, f.unexpected(page, "the answer to validar for %s is not the review page: no review notice%s", t.Name, also)
	}
	switch v, ok := page.Row(CapacityRow); {
	case !ok:
		return nil, f.unexpected(page, "the review page of %s has no %s row", t.Name, CapacityRow)
	case v != Titular:
		return nil, f.unexpected(page, "the review page of %s does not say %s: %s; it says %q", t.Name, CapacityRow, Titular, pageValue(v))
	}
	if v, _ := page.Row(ProcedureRow); v == "" {
		return nil, f.unexpected(page, "the review page of %s names no procedure", t.Name)
	}
	form, ok := page.FormFor(t.Path)
	if !ok {
		return nil, f.unexpected(page, "the review page of %s has no form to sign", t.Name)
	}
	hidden := map[string]string{}
	for _, h := range form.Hidden {
		hidden[h.Name] = h.Value
	}
	for _, p := range t.Params {
		if got, ok := hidden[p.Field]; ok && got != sent.Get(p.Field) && !p.echoes(sent.Get(p.Field), got) && !namesSent(offered, p.Field, sent.Get(p.Field), got) {
			return nil, f.unexpected(page, "the review page of %s shows %s %q, not the value sent", t.Name, p.Field, pageValue(got))
		}
		if p.ReviewRow != "" {
			c, _ := p.choice(args[p.Flag])
			if got, _ := page.Row(p.ReviewRow); clean(got) != c.Label {
				return nil, f.unexpected(page, "the review page of %s shows %s %q, not %q", t.Name, p.ReviewRow, pageValue(got), c.Label)
			}
		}
	}
	for _, name := range []string{FieldFIR, FieldFIRNIF, FieldFIRNombre} {
		if _, ok := hidden[name]; !ok {
			return nil, f.unexpected(page, "the review page of %s has no %s field", t.Name, name)
		}
	}
	if !slices.ContainsFunc(page.Scripts, func(s string) bool { return strings.Contains(s, FirmaBasica) }) {
		return nil, f.unexpected(page, "the review page of %s no longer offers %s; nothing was signed", t.Name, FirmaBasica)
	}
	v := url.Values{}
	for _, h := range form.Hidden {
		v.Add(h.Name, h.Value)
	}
	v.Set(FieldFIR, FirmaBasica)
	v.Set(FieldFIRNIF, f.Holder.NIF)
	v.Set(FieldFIRNombre, f.Holder.Name)
	return v, nil
}

var csvRe = regexp.MustCompile(`^[A-Za-z0-9]{16}$`)

// answer reads the page after the firma.
func (f *Flow) answer(t Type, page Page) (Result, error) {
	res := Result{Type: t.Name, Code: t.Code, Status: StatusIssued}
	res.Reference, _ = page.Row(RowReference)
	res.Office, _ = page.Row(RowOffice)
	res.CertType, _ = page.Row(RowType)
	csv, _ := page.Row(RowCSV)
	if csvRe.MatchString(csv) {
		res.CSV = csv
		f.keep(csv)
	}
	date, _ := page.Row(RowDate)
	hour, _ := page.Row(RowTime)
	res.RequestedAt = f.requestedAt(date, hour)

	if reason := f.denial(page); reason != "" {
		res.Status, res.Reason = StatusDenied, reason
		if res.Reference == "" || res.CSV == "" {
			return res, &Error{Code: CodeDenied, Message: "the AEAT denied the " + t.Name + " certificate", AEATMessage: reason}
		}
		return res, nil
	}
	if res.Reference == "" && strings.Contains(fold(page.Text), fold(SimilarMarker)) {
		return f.similar(t, page)
	}
	var wrong []string
	args := []any{t.Name}
	miss := func(format string, a ...any) {
		wrong = append(wrong, format)
		args = append(args, a...)
	}
	if len(page.Errors) > 0 {
		miss("an error block")
	}
	switch {
	case res.Reference == "":
		miss("no %s row", RowReference)
	case !referenceRe.MatchString(res.Reference):
		miss("%s %q does not match", RowReference, pageValue(res.Reference))
	}
	switch {
	case csv == "":
		miss("no CSV row")
	case res.CSV == "":
		miss("the CSV row does not match")
	}
	if len(wrong) > 0 {
		return Result{}, f.unexpected(page, "the answer to the %s request is not the page of a request: "+strings.Join(wrong, ", "), args...)
	}
	return res, nil
}

var referenceRe = regexp.MustCompile(`^[A-Za-z0-9 ./-]{1,40}$`)

// openedRe is a window.open of a script, with its address when it is a text.
var openedRe = regexp.MustCompile(`window\.open\(\s*(?:"([^"]*)"|'([^']*)')?`)

// similar reads the page of a similar request: the CSV of the earlier
// certificate is in the handler of the download button. Every window.open of
// that handler must be the address of the PDF in the Sede.
func (f *Flow) similar(t Type, page Page) (Result, error) {
	refuse := func(what string) (Result, error) {
		return Result{}, f.unexpected(page, "the answer to the %s request shows an earlier certificate, but %s", t.Name, what)
	}
	if len(page.Errors) > 0 {
		return refuse("also an error block")
	}
	csv := ""
	for _, script := range page.Scripts {
		if !strings.Contains(script, ButtonDownload) {
			continue
		}
		for _, m := range openedRe.FindAllStringSubmatch(script, -1) {
			got, ok := strings.CutPrefix(m[1]+m[2], f.Origin+PathCotejo+"?CSV=")
			if !ok || !csvRe.MatchString(got) || (csv != "" && got != csv) {
				return refuse("its download button does not lead to the PDF of the Sede")
			}
			csv = got
		}
	}
	if csv == "" {
		return refuse("its download button has no address")
	}
	f.keep(csv)
	return Result{Type: t.Name, Code: t.Code, Status: StatusIssued, CSV: csv, Reused: true}, nil
}

// noEarlierPDF is the message of a similar request whose PDF does not come.
const noEarlierPDF = "the AEAT showed an earlier certificate of today but did not give its PDF"

// cotejo fetches the PDF of a CSV.
func (f *Flow) cotejo(ctx context.Context, t Type, csv string) ([]byte, error) {
	target := PathCotejo + "?" + url.Values{"CSV": {csv}}.Encode()
	body, contentType, err := f.Fetch.Get(ctx, target, t.Path)
	if err != nil {
		return nil, f.fetchFailed(t, body, contentType, err)
	}
	switch {
	case !bytes.HasPrefix(body, []byte("%PDF")):
		// The page is for the report only: an unknown charset gives no text.
		page, _ := readPage(body, contentType)
		return nil, f.unexpected(page, noEarlierPDF)
	case f.MaxPDF > 0 && len(body) > f.MaxPDF:
		return nil, f.unexpected(Page{src: source{body: body, contentType: contentType}}, noEarlierPDF)
	}
	return body, nil
}

// denial returns the sentences of a denial, masked, or "".
func (f *Flow) denial(page Page) string {
	texts := append(slices.Clone(page.Errors), page.Text)
	for _, s := range texts {
		i := strings.Index(fold(s), fold(DenialMarker))
		if i < 0 {
			continue
		}
		// fold keeps the length of ASCII text only; find the marker in s.
		j := strings.Index(s, DenialMarker)
		if j < 0 {
			j = 0
		}
		out := s[j:]
		if k := strings.Index(out, "."); k >= 0 && k+1 < len(out) {
			// keep the sentences of the denial, up to 3
			parts := strings.SplitAfterN(out, ".", 4)
			if len(parts) > 3 {
				parts = parts[:3]
			}
			out = strings.Join(parts, "")
		}
		return f.mask(strings.TrimSpace(out))
	}
	return ""
}

func (f *Flow) requestedAt(date, hour string) time.Time {
	loc := f.Location
	if loc == nil {
		loc = time.UTC
	}
	date = strings.ReplaceAll(date, "/", "-")
	for _, layout := range []string{"02-01-2006 15:04:05", "02-01-2006 15:04"} {
		if t, err := time.ParseInLocation(layout, date+" "+hour, loc); err == nil {
			return t
		}
	}
	if t, err := time.ParseInLocation(DateLayout, date, loc); err == nil {
		return t
	}
	return f.Now().In(loc)
}

// ErrPending is a request whose PDF the status query does not show yet.
var ErrPending = errors.New("sede: the certificate is not ready")

// PendingError is ErrPending of an answer of the status query that has
// results the flow did not take. Why says why, with no value of the page but
// the state of the request.
type PendingError struct{ Why string }

func (e *PendingError) Error() string { return ErrPending.Error() + ": " + e.Why }

func (e *PendingError) Unwrap() error { return ErrPending }

const (
	whyNoResult  = "no block with the request code"
	whyState     = "state " // and the state
	maxStateText = 60
)

// Collect runs the status query of t for the 7 days that end on day and
// fetches the PDF of the request with this CSV.
func (f *Flow) Collect(ctx context.Context, t Type, csv string, day time.Time) ([]byte, error) {
	return f.collect(ctx, t, csv, day, QueryDays)
}

// collect queries the days that end on day. The request queries its own
// day only, as measured.
func (f *Flow) collect(ctx context.Context, t Type, csv string, day time.Time, days int) ([]byte, error) {
	f.keep(csv)
	link, err := f.status(ctx, t, csv, day, days)
	if err != nil {
		return nil, at(StepStatus, err)
	}
	if err := f.pause(ctx); err != nil {
		return nil, err
	}
	pdf, err := f.pdf(ctx, t, link)
	return pdf, at(StepCollect, err)
}

// status returns the collect link of the status query.
func (f *Flow) status(ctx context.Context, t Type, csv string, day time.Time, days int) (string, error) {
	start := PathStatus + "?" + url.Values{"fAccion": {"1"}, "fTramite": {t.Status}, "fTipoPet": {"2"}}.Encode()
	page, err := f.get(ctx, t, start, "")
	if err != nil {
		return "", err
	}
	form, ok := page.FormFor(PathStatus)
	if !ok {
		return "", f.unexpected(page, "the status query of %s has no form", t.Name)
	}
	v, err := statusValues(form)
	if err != nil {
		return "", f.unexpected(page, "the status query of %s: %v", t.Name, err)
	}
	loc := f.Location
	if loc == nil {
		loc = time.UTC
	}
	day = day.In(loc)
	v.Set(fieldRequestCode, csv)
	v.Set(fieldDateFrom, day.AddDate(0, 0, -(days-1)).Format(DateLayout))
	v.Set(fieldDateTo, day.Format(DateLayout))
	if err := f.pause(ctx); err != nil {
		return "", err
	}
	page, err = f.post(ctx, t, page, PathStatus, v, start)
	if err != nil {
		return "", err
	}
	return f.collectLinkOf(t, page, csv)
}

// collectLinkOf reads the answer of the status query: the collect link of the
// issued result that has the code of the request. The code of the link is
// that of the certificate, so it is not compared.
func (f *Flow) collectLinkOf(t Type, page Page, csv string) (string, error) {
	results := statusResults(page)
	for _, r := range results {
		if code, ok := r.row(RowCSV); ok && csvRe.MatchString(code) {
			f.keep(code)
		}
		f.keep(r.csv)
	}
	result, found := resultOf(results, csv)
	if !found {
		if !strings.Contains(fold(page.Text), fold(StatusEmpty)) && len(page.Errors) > 0 {
			return "", f.unexpected(page, "the status query of %s answered an error: an error block and no result of the request", t.Name)
		}
		if len(collectLinks(page)) > 0 {
			return "", &PendingError{Why: whyNoResult}
		}
		return "", ErrPending
	}
	state, ok := result.row(RowState)
	switch {
	case !ok:
		return "", f.unexpected(page, "the status query of %s shows the request with no state", t.Name)
	case fold(state) != fold(StateIssued):
		return "", &PendingError{Why: whyState + truncate(f.mask(state), maxStateText)}
	case result.link == "":
		return "", f.unexpected(page, "the status query of %s shows the request as issued, with no collect link", t.Name)
	}
	return result.link, nil
}

// pdf fetches the document of a collect link.
// statusValues is what a browser posts for the status form, without its
// dates: every field, for the holder of the certificate and every code. A
// field the flow does not know stops it.
func statusValues(form Form) (url.Values, error) {
	v := url.Values{}
	for _, h := range form.Hidden {
		v.Add(h.Name, h.Value)
	}
	if err := wantOption(form, fieldStatusRepresentation, KindRadio, Choice{Value: RepresentationOwn, Label: RepresentationOwnLabel}); err != nil {
		return nil, err
	}
	v.Set(fieldStatusRepresentation, RepresentationOwn)
	for _, name := range []string{FieldThirdNIF, FieldThirdName, fieldRequestCode, fieldDateFrom, fieldDateTo} {
		if _, err := wantField(form, name, KindText); err != nil {
			return nil, err
		}
		v.Set(name, "")
	}
	if _, err := wantField(form, statusSubmit, KindSubmit); err != nil {
		return nil, err
	}
	v.Set(statusSubmit, statusSubmit)
	for _, fl := range form.Fields {
		// A browser does not send a button that submits nothing.
		if fl.Type != KindButton && !v.Has(fl.Name) {
			return nil, mismatchf("the form has the unknown field %s", pageValue(fl.Name))
		}
	}
	return v, nil
}

func (f *Flow) pdf(ctx context.Context, t Type, link string) ([]byte, error) {
	pdf, contentType, err := f.Fetch.Get(ctx, link, PathStatus)
	if err != nil {
		return nil, f.fetchFailed(t, pdf, contentType, err)
	}
	if !bytes.HasPrefix(pdf, []byte("%PDF")) {
		// The text of the page is only for the message: a page in an unknown
		// charset gives none.
		page, _ := readPage(pdf, contentType)
		return nil, f.unexpected(page, "the collect link of %s gave no PDF", t.Name)
	}
	if f.MaxPDF > 0 && len(pdf) > f.MaxPDF {
		large := Page{src: source{body: pdf, contentType: contentType}}
		return nil, f.unexpected(large, "the PDF of %s is larger than the limit", t.Name)
	}
	return pdf, nil
}

// unexpected is an unknown page: AEATMessage keeps the text of its error
// blocks, masked. A page with no error block has no message of the AEAT.
// Values of the page in a are of type pageValue.
func (f *Flow) unexpected(page Page, format string, a ...any) error {
	message := render(func(v pageValue) string { return f.mask(string(v)) }, format, a)
	return &Error{
		Code:        CodeUnexpectedPage,
		Message:     message,
		AEATMessage: f.pageMessage(page),
		Page:        f.report(page, render(lengthOf, format, a)),
	}
}

var nifInText = regexp.MustCompile(`\b[0-9A-Z][0-9]{7}[0-9A-Z]\b`)

// supportCodeInText is a code the AEAT error page gives for its support: the
// identification of the error, and ref= in the link to the support form.
var supportCodeInText = regexp.MustCompile(`(?i)(identificaci[oó]n del error\s*:\s*|\bref=)[^\s&"'<>]+`)

// mask hides NIFs, the holder name and the kept values in any case, the
// support codes of an error page, any CSV that its context gives away and
// any 16-character code in an AEAT text.
func (f *Flow) mask(s string) string {
	s = replaceFold(s, f.Holder.Name, "[holder]")
	for _, v := range f.secrets {
		s = replaceFold(s, v, Redacted)
	}
	s = nifInText.ReplaceAllStringFunc(s, nif.Mask)
	s = supportCodeInText.ReplaceAllString(s, "${1}"+Redacted)
	s = csvNear.ReplaceAllString(s, "${1}${2}"+Redacted)
	return csvInText.ReplaceAllStringFunc(s, func(w string) string {
		if strings.ContainsAny(w, "0123456789") && strings.ContainsAny(w, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") {
			return Redacted
		}
		return w
	})
}

// Redacted stands for a secret in a text.
const Redacted = "[redacted]"

// csvInText is a word of 16 letters and digits; one with a digit and an
// upper-case letter may be a CSV.
var csvInText = regexp.MustCompile(`\b[A-Za-z0-9]{16}\b`)

// csvNear is a code of 16 letters and digits after the word CSV or the label
// of a request code: a CSV, whatever its letters.
var csvNear = regexp.MustCompile(`(?i)(\bCSV\b|c[oó]digo (?:electr[oó]nico de la solicitud|seguro de verificaci[oó]n))(\W{0,10})[A-Za-z0-9]{16}\b`)

// replaceFold replaces old in s, in any case.
func replaceFold(s, old, repl string) string {
	if old == "" {
		return s
	}
	return regexp.MustCompile("(?i)"+regexp.QuoteMeta(old)).ReplaceAllLiteralString(s, repl)
}
