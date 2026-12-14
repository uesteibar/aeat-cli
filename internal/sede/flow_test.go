package sede_test

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/uesteibar/aeat-cli/internal/aeat"
	"github.com/uesteibar/aeat-cli/internal/charset"
	"github.com/uesteibar/aeat-cli/internal/fakeaeat"
	"github.com/uesteibar/aeat-cli/internal/fakeaeat/testpki"
	"github.com/uesteibar/aeat-cli/internal/nif"
	"github.com/uesteibar/aeat-cli/internal/sede"
	"github.com/uesteibar/aeat-cli/internal/soap"
)

const (
	holderNIF  = "00000001R"
	holderName = "ESPAÑOL ESPAÑOL JUAN"
)

type rig struct {
	fake  *fakeaeat.Server
	flow  *sede.Flow
	trace []aeat.Exchange
}

// newRig starts the fake AEAT and a flow that talks to it over mutual TLS.
func newRig(t *testing.T) *rig {
	t.Helper()
	now := time.Now()
	p, err := testpki.New(now)
	if err != nil {
		t.Fatal(err)
	}
	c, err := p.Issue(testpki.ClientOptions{NIF: holderNIF, GivenName: "JUAN", Surname: "ESPAÑOL ESPAÑOL", Key: testpki.RSA, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	fake, err := fakeaeat.Start(fakeaeat.Options{PKI: p})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { fake.Close() })
	r := &rig{fake: fake}
	cl, err := aeat.New(aeat.Config{Environment: aeat.Dev, Endpoint: fake.URL(), RootCAs: p.Pool(), Chain: c.Chain(), Signer: c.Key,
		Trace: func(e aeat.Exchange) { r.trace = append(r.trace, e) }})
	if err != nil {
		t.Fatal(err)
	}
	ses, err := cl.Sede(holderNIF, holderName)
	if err != nil {
		t.Fatal(err)
	}
	r.flow = &sede.Flow{Fetch: ses, Holder: sede.Holder{NIF: holderNIF, Name: holderName}, Now: time.Now, Location: soap.Madrid, MaxPDF: aeat.MaxResponseBytes, Origin: ses.Origin()}
	return r
}

func (r *rig) steps() []string {
	var out []string
	for _, c := range r.fake.Calls() {
		if c.Operation == aeat.ServiceSede {
			out = append(out, strings.Fields(c.Identifier + " -")[0])
		}
	}
	return out
}

func mustType(t *testing.T, name string) sede.Type {
	t.Helper()
	ty, ok := sede.Lookup(name)
	if !ok {
		t.Fatalf("no type %s", name)
	}
	return ty
}

// minimal holds the fewest flags each type needs.
var minimal = map[string]sede.Args{
	"corriente":         {},
	"irpf":              {sede.FlagYear: "2025"},
	"residencia":        {sede.FlagCountry: "francia"},
	"censal":            {},
	"iae":               {sede.FlagYear: "2025"},
	"sujeto-pasivo-iva": {sede.FlagEpigrafe: "631", sede.FlagSection: "empresarial"},
	"roi":               {},
	"iva":               {sede.FlagYear: "2025"},
	"autoliquidaciones": {sede.FlagYear: "2025"},
	"ingresos":          {sede.FlagYear: "2025"},
	"resumen-190":       {sede.FlagYear: "2025"},
	"contratistas":      {sede.FlagContractorNIF: "00000002W"},
	"arrendadores":      {},
}

func TestRequestEveryTypeOnTheFake(t *testing.T) {
	for _, name := range sede.Names() {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			ty := mustType(t, name)
			args, ok := minimal[name]
			if !ok {
				t.Fatalf("no minimal args for %s", name)
			}
			res, err := r.flow.Request(context.Background(), ty, args)
			if err != nil {
				t.Fatal(err)
			}
			made := r.fake.SedeRequests()
			if len(made) != 1 {
				t.Fatalf("requests at the fake: %d", len(made))
			}
			if res.Status != sede.StatusIssued || res.Reference != made[0].Reference || res.CSV != made[0].CSV || res.Code != ty.Code {
				t.Fatalf("result %+v, fake %+v", res, made[0])
			}
			if !bytes.HasPrefix(res.PDF, []byte("%PDF")) {
				t.Fatal("no PDF")
			}
			if got, want := strings.Join(r.steps(), ","), "form,validar,firma,status,status,collect"; got != want {
				t.Fatalf("steps %s, want %s", got, want)
			}
		})
	}
}

// A denial can look like success: the AEAT issues a request whose PDF says
// it is denied.
func TestAnIssuedRequestWithADenialPDFIsDenied(t *testing.T) {
	r := newRig(t)
	if err := r.fake.SetFault(fakeaeat.Fault{Operation: aeat.ServiceSede, Kind: fakeaeat.FaultSedeDeniedPDF, Count: 1}); err != nil {
		t.Fatal(err)
	}
	res, err := r.flow.Request(context.Background(), mustType(t, "arrendadores"), minimal["arrendadores"])
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != sede.StatusDenied || res.Reference == "" || !bytes.HasPrefix(res.PDF, []byte("%PDF")) || bytes.Contains(res.PDF, []byte("DENEGACION")) {
		t.Fatalf("result %+v", res)
	}
}

func TestCorrienteWithoutPurposeIsTheGenericCertificate(t *testing.T) {
	for _, tc := range []struct {
		args sede.Args
		want string
	}{
		{sede.Args{}, "G1"},
		{sede.Args{sede.FlagPurpose: "sector-publico"}, "C1"},
		{sede.Args{sede.FlagPurpose: "subvenciones"}, "B1"},
	} {
		r := newRig(t)
		if _, err := r.flow.Request(context.Background(), mustType(t, "corriente"), tc.args); err != nil {
			t.Fatal(err)
		}
		f := r.fake.SedeRequests()[0].Fields
		if f.Get("fTipoCertificado") != tc.want || f.Get("fMomentoDeterminacionEcot") != "1" || f.Get("fFechaPasada") != "" {
			t.Fatalf("%v sent %v, want type %s", tc.args, f, tc.want)
		}
	}
}

func TestFlagsReachTheForm(t *testing.T) {
	r := newRig(t)
	args := sede.Args{sede.FlagModel: "directive", sede.FlagCountry: "43", sede.FlagEUCountry: "alemania"}
	if _, err := r.flow.Request(context.Background(), mustType(t, "residencia"), args); err != nil {
		t.Fatal(err)
	}
	f := r.fake.SedeRequests()[0].Fields
	if f.Get("fModelo") != "R2" || f.Get("fPais") != "43" || f.Get("fPaisUE") != "4" {
		t.Fatalf("sent %v", f)
	}
}

func TestArgumentsTheLiveFormRefusesStopBeforeAnyPost(t *testing.T) {
	for _, tc := range []struct {
		name string
		args sede.Args
		in   string
	}{
		{"irpf", sede.Args{sede.FlagYear: "2019"}, "2025"},
		{"residencia", sede.Args{sede.FlagCountry: "atlantida"}, "atlantida"},
		{"residencia", sede.Args{sede.FlagCountry: "guinea"}, "GUINEA"},
	} {
		r := newRig(t)
		_, err := r.flow.Request(context.Background(), mustType(t, tc.name), tc.args)
		if soap.StableCode(err) != sede.CodeInvalidArgument || !strings.Contains(strings.ToUpper(err.Error()), strings.ToUpper(tc.in)) {
			t.Fatalf("%s %v: %v", tc.name, tc.args, err)
		}
		if got := strings.Join(r.steps(), ","); got != "form" {
			t.Fatalf("steps %s", got)
		}
	}
}

func TestPagesThatDoNotMatchStopTheRequest(t *testing.T) {
	for _, tc := range []struct {
		kind  fakeaeat.FaultKind
		steps string
		text  string
		step  string // the step of the flow the error names
	}{
		{fakeaeat.FaultSedeLabel, "form", "", sede.StepForm},
		{fakeaeat.FaultSedeNoFirma, "form,validar", "", sede.StepReview},
		{fakeaeat.FaultSedeError, "form,validar", "Inténtelo de nuevo", sede.StepReview},
	} {
		t.Run(string(tc.kind), func(t *testing.T) {
			r := newRig(t)
			if err := r.fake.SetFault(fakeaeat.Fault{Operation: aeat.ServiceSede, Kind: tc.kind, Count: 1}); err != nil {
				t.Fatal(err)
			}
			_, err := r.flow.Request(context.Background(), mustType(t, "corriente"), sede.Args{})
			var se *sede.Error
			if !errors.As(err, &se) || se.Code != sede.CodeUnexpectedPage {
				t.Fatalf("err %#v", err)
			}
			// Only an error block of the AEAT is its message: a page with
			// none has no message.
			if (tc.text == "") != (se.AEATMessage == "") || !strings.Contains(se.AEATMessage, tc.text) {
				t.Fatalf("AEAT message %q", se.AEATMessage)
			}
			if got := strings.Join(r.steps(), ","); got != tc.steps {
				t.Fatalf("steps %s, want %s", got, tc.steps)
			}
			if len(r.fake.SedeRequests()) != 0 {
				t.Fatal("a request was made")
			}
			if got := sede.StepOf(err); got != tc.step {
				t.Fatalf("step %q, want %q", got, tc.step)
			}
		})
	}
}

// answerValidar puts body in place of the answer to validar.
type answerValidar struct {
	sede.Fetcher
	body string
}

func (a answerValidar) Post(ctx context.Context, target string, form url.Values, referer string) ([]byte, string, error) {
	got, contentType, err := a.Fetcher.Post(ctx, target, form, referer)
	if err == nil && form.Has(sede.ButtonValidate) {
		got, contentType = []byte(a.body), "text/html; charset=UTF-8"
	}
	return got, contentType, err
}

// The AEAT says why it does not issue a certificate on the form, shown
// again, or on a review page with nothing to sign. Nothing is sent.
func TestARefusalOfTheAEATStopsBeforeTheFirma(t *testing.T) {
	alert := func(text string) string {
		return `<div id='idDivAlertas' class='AEAT_bloque_errores bloque'><ul><li><span class='raquo'></span>` + text + `</li></ul></div>`
	}
	for _, tc := range []struct {
		name, body, message string
	}{
		{"the form again", "", fakeaeat.SedeTextNoReturn},
		{"a review page with no form", "<h2>" + fakeaeat.SedeTextReview + "</h2>" + alert("No consta&#27; declaraci&oacute;n de 00000002W. "),
			"No consta declaración de " + nif.Mask("00000002W") + "."},
		{"a long message", "<p>" + fakeaeat.SedeTextReview + "</p>" + alert(strings.Repeat("a", 1000)), strings.Repeat("a", 300) + "…"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			if tc.body != "" {
				r.flow.Fetch = answerValidar{r.flow.Fetch, tc.body}
			} else if err := r.fake.SetFault(fakeaeat.Fault{Operation: aeat.ServiceSede, Kind: fakeaeat.FaultSedeRefused, Count: 1}); err != nil {
				t.Fatal(err)
			}
			_, err := r.flow.Request(context.Background(), mustType(t, "resumen-190"), sede.Args{sede.FlagYear: "2025"})
			var se *sede.Error
			if !errors.As(err, &se) || se.Code != sede.CodeRefused || se.AEATMessage != tc.message {
				t.Fatalf("err %#v", err)
			}
			if got := strings.Join(r.steps(), ","); got != "form,validar" {
				t.Fatalf("steps %s", got)
			}
			if len(r.fake.SedeRequests()) != 0 {
				t.Fatal("a request was made")
			}
		})
	}
}

// reshow changes the text of one hidden field of the review page. The firma
// must send that text back; the fake then gets its own text again.
type reshow struct {
	sede.Fetcher
	t                  *testing.T
	field, fake, shown string // in ISO-8859-15, as on the wire
}

func (r reshow) Post(ctx context.Context, target string, form url.Values, referer string) ([]byte, string, error) {
	firma := form.Get("FIR") != ""
	if firma {
		if got := form.Get(r.field); got != r.shown {
			r.t.Errorf("the firma sends %s %q, the page shows %q", r.field, got, r.shown)
		}
		form = maps.Clone(form)
		form.Set(r.field, r.fake)
	}
	body, contentType, err := r.Fetcher.Post(ctx, target, form, referer)
	if form.Has(sede.ButtonValidate) { // the answer is the review page
		hidden := func(value string) []byte {
			return []byte(`name="` + r.field + `" value="` + value + `"`)
		}
		if err == nil && !bytes.Contains(body, hidden(r.fake)) {
			r.t.Errorf("the review page has no %s %q", r.field, r.fake)
		}
		body = bytes.Replace(body, hidden(r.fake), hidden(r.shown), 1)
	}
	return body, contentType, err
}

// The review page of the Sede holds display text in its hidden fields. A
// text passes when it names the chosen option and no other one.
func TestAHiddenFieldOfTheReviewPageNamesTheChosenOption(t *testing.T) {
	latin := func(s string) string {
		out, ok := charset.Encode(s, charset.ISO885915)
		if !ok {
			t.Fatalf("%q is not ISO-8859-15", s)
		}
		return out
	}
	const all = "Encontrarse al corriente de las obligaciones tributarias"
	generico := mustType(t, "corriente").Params[0].Choices[0].Label
	subvenciones := mustType(t, "corriente").Params[0].Choices[2].Label
	for _, tc := range []struct {
		name, purpose, field, fake, shown string
		ok                                bool
	}{
		{"the code sent", "generico", "fTipoCertificado", "Genérico", "G1", true},
		{"the label", "generico", "fTipoCertificado", "Genérico", generico, true},
		{"a short form", "generico", "fTipoCertificado", "Genérico", "Genérico", true},
		{"case and accents aside", "generico", "fTipoCertificado", "Genérico", "GENERICO", true},
		{"a short form of another purpose", "subvenciones", "fTipoCertificado", subvenciones, "subvenciones", true},
		{"a short form of a fixed value", "generico", "fMomentoDeterminacionEcot", "En la fecha actual", "fecha actual", true},
		{"too short", "generico", "fTipoCertificado", "Genérico", "Ge", false},
		{"nothing", "generico", "fTipoCertificado", "Genérico", "", false},
		{"in every label", "generico", "fTipoCertificado", "Genérico", all, false},
		{"the label of another choice", "generico", "fTipoCertificado", "Genérico", subvenciones, false},
		{"a short form of another choice", "generico", "fTipoCertificado", "Genérico", "subvenciones", false},
		{"another code", "generico", "fTipoCertificado", "Genérico", "C1", false},
		{"in no label", "generico", "fTipoCertificado", "Genérico", "otra cosa", false},
		{"the other date", "generico", "fMomentoDeterminacionEcot", "En la fecha actual", "En una fecha pasada", false},
		{"in both dates", "generico", "fMomentoDeterminacionEcot", "En la fecha actual", "fecha", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			r.flow.Fetch = reshow{r.flow.Fetch, t, tc.field, latin(tc.fake), latin(tc.shown)}
			_, err := r.flow.Request(context.Background(), mustType(t, "corriente"), sede.Args{sede.FlagPurpose: tc.purpose})
			if tc.ok {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if soap.StableCode(err) != sede.CodeUnexpectedPage || sede.StepOf(err) != sede.StepReview {
				t.Fatalf("step %q, err %v", sede.StepOf(err), err)
			}
			if got := strings.Join(r.steps(), ","); got != "form,validar" {
				t.Fatalf("steps %s", got)
			}
		})
	}
}

// The ROI review page writes a name of its own for the plain model. It does
// not pass for the history.
func TestTheROIEchoOfOneModelDoesNotPassForTheOther(t *testing.T) {
	history, ok := charset.Encode(mustType(t, "roi").Params[0].Choices[1].Label, charset.ISO885915)
	if !ok {
		t.Fatal("the label is not ISO-8859-15")
	}
	r := newRig(t)
	r.flow.Fetch = reshow{r.flow.Fetch, t, "fTipoModelo", history, "OPERADOR_INTRACOMUNITARIO"}
	_, err := r.flow.Request(context.Background(), mustType(t, "roi"), sede.Args{sede.FlagHistory: sede.FlagSet})
	if soap.StableCode(err) != sede.CodeUnexpectedPage || sede.StepOf(err) != sede.StepReview {
		t.Fatalf("step %q, err %v", sede.StepOf(err), err)
	}
	if len(r.fake.SedeRequests()) != 0 {
		t.Fatal("a request was made")
	}
}

func TestAMismatchOnTheReviewPageShowsNoNIFInFull(t *testing.T) {
	const sent, shown = "00000002W", "00000003A"
	r := newRig(t)
	r.flow.Fetch = reshow{r.flow.Fetch, t, "fNifContratista", sent, shown}
	_, err := r.flow.Request(context.Background(), mustType(t, "contratistas"),
		sede.Args{sede.FlagContractorNIF: sent, sede.FlagContractorName: "PEÑA"})
	if soap.StableCode(err) != sede.CodeUnexpectedPage || strings.Contains(err.Error(), shown) {
		t.Fatalf("err %v", err)
	}
	// The report has not even the masked value: only its length.
	var se *sede.Error
	if !errors.As(err, &se) || se.Page == nil || !strings.Contains(se.Page.Reason, `"[9]"`) || strings.Contains(se.Page.Reason, shown[5:]) {
		t.Fatalf("report of %v", err)
	}
}

// After the firma the AEAT has the request: the step says so.
func TestAPageThatDoesNotMatchAfterTheFirmaNamesItsStep(t *testing.T) {
	for _, tc := range []struct {
		kind      fakeaeat.FaultKind
		step      string
		reference bool // the result still names the request
	}{
		{fakeaeat.FaultSedeAnswer, sede.StepAnswer, false},
		{fakeaeat.FaultSedeStatus, sede.StepStatus, true},
		{fakeaeat.FaultSedeCollect, sede.StepCollect, true},
	} {
		t.Run(string(tc.kind), func(t *testing.T) {
			r := newRig(t)
			if err := r.fake.SetFault(fakeaeat.Fault{Operation: aeat.ServiceSede, Kind: tc.kind, Count: 1}); err != nil {
				t.Fatal(err)
			}
			res, err := r.flow.Request(context.Background(), mustType(t, "corriente"), sede.Args{})
			var se *sede.Error
			if !errors.As(err, &se) || se.Code != sede.CodeUnexpectedPage {
				t.Fatalf("err %#v", err)
			}
			if got := sede.StepOf(err); got != tc.step {
				t.Fatalf("step %q, want %q", got, tc.step)
			}
			if (res.Reference != "") != tc.reference {
				t.Fatalf("reference %q", res.Reference)
			}
			if len(r.fake.SedeRequests()) != 1 {
				t.Fatal("the fake has no request")
			}
		})
	}
}

func TestADeniedRequestKeepsTheReasonAndThePDF(t *testing.T) {
	r := newRig(t)
	if err := r.fake.SetFault(fakeaeat.Fault{Operation: aeat.ServiceSede, Kind: fakeaeat.FaultSedeDenied, Code: fakeaeat.DenialBoth, Count: 1}); err != nil {
		t.Fatal(err)
	}
	res, err := r.flow.Request(context.Background(), mustType(t, "corriente"), sede.Args{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != sede.StatusDenied || !strings.Contains(res.Reason, "deudas") || !strings.Contains(res.Reason, "declaraciones") || res.Reference == "" {
		t.Fatalf("result %+v", res)
	}
	if !bytes.HasPrefix(res.PDF, []byte("%PDF")) {
		t.Fatal("no PDF")
	}
}

func TestAPendingCertificateIsCollectedLater(t *testing.T) {
	r := newRig(t)
	if err := r.fake.SetFault(fakeaeat.Fault{Operation: aeat.ServiceSede, Kind: fakeaeat.FaultSedePending, Count: 1}); err != nil {
		t.Fatal(err)
	}
	ty := mustType(t, "irpf")
	res, err := r.flow.Request(context.Background(), ty, sede.Args{sede.FlagYear: "2025"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != sede.StatusPending || res.PDF != nil || res.CSV == "" {
		t.Fatalf("result %+v", res)
	}
	pdf, err := r.flow.Collect(context.Background(), ty, res.CSV, res.RequestedAt)
	if err != nil || !bytes.HasPrefix(pdf, []byte("%PDF")) {
		t.Fatalf("collect: %v", err)
	}
	if _, err := r.flow.Collect(context.Background(), ty, "ZZZZ9999ZZZZ9999", res.RequestedAt); !errors.Is(err, sede.ErrPending) {
		t.Fatalf("an unknown code: %v", err)
	}
}

func TestTheTraceHasNoSecret(t *testing.T) {
	r := newRig(t)
	res, err := r.flow.Request(context.Background(), mustType(t, "corriente"), sede.Args{})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.trace) == 0 {
		t.Fatal("no trace")
	}
	for _, e := range r.trace {
		all := e.URL + string(e.Request) + string(e.Response)
		// The pages and the posts carry the name in the charset of the Sede.
		latin, _ := charset.Encode(holderName, charset.ISO885915)
		for _, secret := range []string{res.CSV, holderNIF, holderName, "ESPAÑOL", latin, url.QueryEscape(latin)} {
			if strings.Contains(all, secret) {
				t.Fatalf("%s holds a secret: %q", e.URL, secret)
			}
		}
	}
}

// keeper notes the values the flow keeps out of the trace.
type keeper struct {
	sede.Fetcher
	kept *[]string
}

func (k keeper) AddSecret(v string) {
	*k.kept = append(*k.kept, v)
	k.Fetcher.AddSecret(v)
}

// The flow keeps the name it sends and every CSV it learns out of the trace.
func TestTheFlowKeepsWhatItLearnsOutOfTheTrace(t *testing.T) {
	r := newRig(t)
	var kept []string
	r.flow.Fetch = keeper{r.flow.Fetch, &kept}
	const contractor = "Construcciones Peña y Muñoz, S.L."
	args := sede.Args{sede.FlagContractorNIF: "00000002W", sede.FlagContractorName: contractor}
	res, err := r.flow.Request(context.Background(), mustType(t, "contratistas"), args)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{contractor, res.CSV, r.fake.SedeRequests()[0].DocumentCSV} {
		if !slices.Contains(kept, v) {
			t.Errorf("%q is not kept out of the trace: %q", v, kept)
		}
	}
	latin, _ := charset.Encode(contractor, charset.ISO885915)
	for _, e := range r.trace {
		all := e.URL + string(e.Request) + string(e.Response)
		for _, secret := range []string{contractor, strings.ToUpper(contractor), latin, url.QueryEscape(latin)} {
			if strings.Contains(all, secret) {
				t.Fatalf("%s holds the contractor name: %q", e.URL, secret)
			}
		}
	}
}

// errorBlock answers every page as an error page of the AEAT with this text.
type errorBlock struct {
	sede.Fetcher
	text string
}

func (e errorBlock) Get(context.Context, string, string) ([]byte, string, error) {
	page := `<html><body><div class="AEAT_bloque_errores"><ul><li>` + e.text + `</li></ul></div></body></html>`
	return []byte(page), "text/html; charset=utf-8", &aeat.StatusError{Status: fakeaeat.SedeStatusErrorPage}
}

// The text of an error page is masked before it is cut, so no part of a name
// stays at the cut. Names are masked in any case, and control characters do
// not reach the caller.
func TestTheErrorPageTextIsMaskedBeforeItIsCut(t *testing.T) {
	const contractor = "Construcciones Peña y Muñoz, S.L."
	for _, tc := range []struct{ name, text, hidden string }{
		{"a name at the cut", strings.Repeat("x", 290) + " " + holderName, "ESPAÑOL"},
		{"the holder name in another case", "Español Español Juan no puede", "Español"},
		{"the contractor name in another case", strings.ToUpper(contractor) + " no consta", "MUÑOZ"},
		{"a control character", "error \x1b[2J grave", "\x1b"},
		{"a CSV with no digit", "El CSV: ABCDEFGHJKLMNPQR no existe", "ABCDEFGHJKLMNPQR"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			r.flow.Fetch = errorBlock{r.flow.Fetch, tc.text}
			args := sede.Args{sede.FlagContractorNIF: "00000002W", sede.FlagContractorName: contractor}
			_, err := r.flow.Request(context.Background(), mustType(t, "contratistas"), args)
			var se *sede.Error
			if !errors.As(err, &se) || se.Code != sede.CodeAEAT {
				t.Fatalf("err %#v", err)
			}
			for _, s := range []string{se.Message, se.AEATMessage} {
				if strings.Contains(s, tc.hidden) {
					t.Errorf("%q holds %q", s, tc.hidden)
				}
			}
		})
	}
}

func TestAccentsReachTheSedeInItsCharset(t *testing.T) {
	r := newRig(t)
	const contractor = "CONSTRUCCIONES PEÑA Y MUÑOZ, S.L. 5€"
	args := sede.Args{sede.FlagContractorNIF: "00000002W", sede.FlagContractorName: contractor}
	if _, err := r.flow.Request(context.Background(), mustType(t, "contratistas"), args); err != nil {
		t.Fatal(err)
	}
	if got := r.fake.SedeRequests()[0].Fields; !slices.ContainsFunc(slices.Collect(maps.Values(got)), func(v []string) bool { return slices.Contains(v, contractor) }) {
		t.Fatalf("the Sede read %v, want %q", got, contractor)
	}
}

func TestAValueTheSedeCannotTakeStopsBeforeAnyCall(t *testing.T) {
	for _, tc := range []struct {
		name, holder, contractor string
	}{
		{"contractor-name", holderName, "ŁÓDŹ SP. Z O.O."},
		{"holder name", "WOŹNIAK ŁUKASZ", "PEÑA"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			r.flow.Holder.Name = tc.holder
			args := sede.Args{sede.FlagContractorNIF: "00000002W", sede.FlagContractorName: tc.contractor}
			_, err := r.flow.Request(context.Background(), mustType(t, "contratistas"), args)
			if soap.StableCode(err) != sede.CodeInvalidArgument || !strings.Contains(err.Error(), tc.name) {
				t.Fatalf("err %v", err)
			}
			if got := r.steps(); len(got) != 0 {
				t.Fatalf("calls %v", got)
			}
		})
	}
}

// relabel changes how the pages say their charset.
type relabel struct {
	sede.Fetcher
	contentType string
	meta        string // replaces the meta element of the fake pages
}

const fakeMeta = `<meta charset="ISO-8859-15">`

func (r relabel) rewrite(body []byte, contentType string, err error) ([]byte, string, error) {
	if err != nil || !strings.HasPrefix(contentType, "text/html") {
		return body, contentType, err
	}
	if r.meta != "" {
		body = bytes.Replace(body, []byte(fakeMeta), []byte(r.meta), 1)
	}
	return body, r.contentType, nil
}

func (r relabel) Get(ctx context.Context, target, referer string) ([]byte, string, error) {
	return r.rewrite(r.Fetcher.Get(ctx, target, referer))
}

func (r relabel) Post(ctx context.Context, target string, form url.Values, referer string) ([]byte, string, error) {
	return r.rewrite(r.Fetcher.Post(ctx, target, form, referer))
}

func TestThePageSaysItsCharsetWhenTheHeaderDoesNot(t *testing.T) {
	for _, tc := range []struct {
		name, contentType, meta string
		ok                      bool
	}{
		{"meta charset", "text/html", "", true},
		{"meta http-equiv", "text/html", `<META HTTP-EQUIV="Content-Type" CONTENT="text/html; charset=iso-8859-15">`, true},
		{"the header wins", "text/html; charset=ISO-8859-15", `<meta charset="utf-8">`, true},
		{"a charset the flow cannot read", "text/html; charset=koi8-r", "", false},
		{"no charset at all", "text/html", "<meta>", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			r.flow.Fetch = relabel{r.flow.Fetch, tc.contentType, tc.meta}
			_, err := r.flow.Request(context.Background(), mustType(t, "corriente"), sede.Args{})
			if tc.ok {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if soap.StableCode(err) != sede.CodeUnexpectedPage || !strings.Contains(err.Error(), "charset") {
				t.Fatalf("err %v", err)
			}
			if got := strings.Join(r.steps(), ","); got != "form" {
				t.Fatalf("steps %s", got)
			}
		})
	}
}
