package sede_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/uesteibar/aeat-cli/internal/aeat"
	"github.com/uesteibar/aeat-cli/internal/fakeaeat"
	"github.com/uesteibar/aeat-cli/internal/sede"
)

// statusWire records the status post, and can change the status form before
// the flow reads it, or the answer of the query.
type statusWire struct {
	sede.Fetcher
	edit   func(page string) string
	answer func(page string) string
	// unfiltered drops the code from the post, as an AEAT that gives every
	// request of the days.
	unfiltered bool
	posted     url.Values
}

func (w *statusWire) Get(ctx context.Context, target, referer string) ([]byte, string, error) {
	body, contentType, err := w.Fetcher.Get(ctx, target, referer)
	if w.edit != nil && strings.HasPrefix(target, sede.PathStatus+"?") {
		body = []byte(w.edit(string(body)))
	}
	return body, contentType, err
}

func (w *statusWire) Post(ctx context.Context, target string, form url.Values, referer string) ([]byte, string, error) {
	if target != sede.PathStatus {
		return w.Fetcher.Post(ctx, target, form, referer)
	}
	w.posted = form
	if w.unfiltered {
		form = maps.Clone(form)
		form.Set("fCodSolicitud", "")
	}
	body, contentType, err := w.Fetcher.Post(ctx, target, form, referer)
	if w.answer != nil {
		body = []byte(w.answer(string(body)))
	}
	return body, contentType, err
}

func (r *rig) wire(edit func(string) string) *statusWire {
	w := &statusWire{Fetcher: r.flow.Fetch, edit: edit}
	r.flow.Fetch = w
	return w
}

// The status query posts what a browser posts: every field of its form, and
// no button but Enviar.
func TestTheStatusQueryPostsEveryFieldOfItsForm(t *testing.T) {
	r := newRig(t)
	w := r.wire(nil)
	res, err := r.flow.Request(context.Background(), mustType(t, "irpf"), sede.Args{sede.FlagYear: "2025"})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for name := range w.posted {
		names = append(names, name)
	}
	slices.Sort(names)
	want := "Enviar,fAccion,fCodSolicitud,fFecSolDesde,fFecSolHasta,fIdioma,fNifT,fNombreT,fRepresenta,fTipoPet,fTramite"
	if got := strings.Join(names, ","); got != want {
		t.Fatalf("posted %s, want %s", got, want)
	}
	if w.posted.Get("fRepresenta") != "1" || w.posted.Get("fNifT") != "" || w.posted.Get("fNombreT") != "" || w.posted.Get("fCodSolicitud") != res.CSV {
		t.Fatalf("posted %v", w.posted)
	}
}

// The collect link has the code of the certificate, which is not the code of
// the request.
func TestTheCertificateIsCollectedThoughItsCodeIsNotTheRequests(t *testing.T) {
	r := newRig(t)
	ty := mustType(t, "irpf")
	res, err := r.flow.Request(context.Background(), ty, sede.Args{sede.FlagYear: "2025"})
	if err != nil {
		t.Fatal(err)
	}
	made := r.fake.SedeRequests()[0]
	if made.CSV != res.CSV || made.DocumentCSV == made.CSV {
		t.Fatalf("codes %q and %q, result %q", made.CSV, made.DocumentCSV, res.CSV)
	}
	if res.Status != sede.StatusIssued || !bytes.HasPrefix(res.PDF, []byte("%PDF")) {
		t.Fatalf("result %+v", res)
	}
	if pdf, err := r.flow.Collect(context.Background(), ty, res.CSV, res.RequestedAt); err != nil || !bytes.HasPrefix(pdf, []byte("%PDF")) {
		t.Fatalf("collect: %v", err)
	}
}

func TestOnlyTheResultOfTheRequestIsTaken(t *testing.T) {
	r := newRig(t)
	ty := mustType(t, "irpf")
	var results []sede.Result
	for _, year := range []string{"2024", "2025"} {
		res, err := r.flow.Request(context.Background(), ty, sede.Args{sede.FlagYear: year})
		if err != nil {
			t.Fatal(err)
		}
		results = append(results, res)
	}
	w := r.wire(nil)
	w.unfiltered = true
	for i, res := range results {
		pdf, err := r.flow.Collect(context.Background(), ty, res.CSV, res.RequestedAt)
		if err != nil || !bytes.Contains(pdf, []byte(res.Reference)) {
			t.Fatalf("request %d: %v", i, err)
		}
	}
	before := len(r.fake.Calls())
	_, err := r.flow.Collect(context.Background(), ty, "ZZZZ9999ZZZZ9999", results[0].RequestedAt)
	var pe *sede.PendingError
	if !errors.As(err, &pe) || !errors.Is(err, sede.ErrPending) || pe.Why != "no block with the request code" {
		t.Fatalf("an unknown code among others: %#v", err)
	}
	if n := len(r.fake.Calls()) - before; n != 2 {
		t.Fatalf("%d calls, want the form and the query", n)
	}
}

func TestARequestNotIssuedYetIsPending(t *testing.T) {
	r := newRig(t)
	if err := r.fake.SetFault(fakeaeat.Fault{Operation: aeat.ServiceSede, Kind: fakeaeat.FaultSedeProcessing, Count: 2}); err != nil {
		t.Fatal(err)
	}
	ty := mustType(t, "irpf")
	res, err := r.flow.Request(context.Background(), ty, sede.Args{sede.FlagYear: "2025"})
	if err != nil {
		t.Fatal(err)
	}
	const why = "state En tramitación"
	if res.Status != sede.StatusPending || res.PDF != nil || res.Waiting != why {
		t.Fatalf("result %+v", res)
	}
	_, err = r.flow.Collect(context.Background(), ty, res.CSV, res.RequestedAt)
	var pe *sede.PendingError
	if !errors.As(err, &pe) || !errors.Is(err, sede.ErrPending) || pe.Why != why {
		t.Fatalf("collect: %#v", err)
	}
	if steps := strings.Join(r.steps(), ","); strings.Contains(steps, "collect") {
		t.Fatalf("steps %s", steps)
	}
}

// A result of the request that the flow cannot read the whole of is not the
// page it knows.
func TestAnIssuedResultWithoutItsLinkIsUnexpected(t *testing.T) {
	link := regexp.MustCompile(`<a id="infraDS_enlace_[^>]*>`)
	replace := func(re *regexp.Regexp, new string) func(string) string {
		return func(page string) string { return re.ReplaceAllString(page, new) }
	}
	for name, edit := range map[string]func(string) string{
		"no link":                 replace(link, ""),
		"a link of no code":       replace(regexp.MustCompile(`CSV=[A-Za-z0-9]+`), "CSV=short"),
		"a link to another":       replace(regexp.MustCompile(`catalogo\.vis\.Visualiza\?`), "catalogo.vis.Otra?"),
		"no state of the request": replace(regexp.MustCompile(`Estado de tramitaci`), "Otra cosa "),
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			w := r.wire(nil)
			w.answer = edit
			res, err := r.flow.Request(context.Background(), mustType(t, "corriente"), sede.Args{})
			var se *sede.Error
			if !errors.As(err, &se) || se.Code != sede.CodeUnexpectedPage {
				t.Fatalf("err %#v", err)
			}
			if got := sede.StepOf(err); got != sede.StepStatus {
				t.Fatalf("step %q", got)
			}
			made := r.fake.SedeRequests()[0]
			if res.Reference != made.Reference || se.Page == nil {
				t.Fatalf("result %+v, error %+v", res, se)
			}
			told := se.Message + fmt.Sprintf("%+v", *se.Page)
			for _, code := range []string{made.CSV, made.DocumentCSV} {
				if strings.Contains(told, code) {
					t.Errorf("the error holds a code: %s", told)
				}
			}
		})
	}
}

// A status form the flow does not understand is not sent.
func TestAStatusFormTheFlowDoesNotKnowIsNotSent(t *testing.T) {
	replace := func(old, new string) func(string) string {
		return func(page string) string { return strings.Replace(page, old, new, 1) }
	}
	for name, edit := range map[string]func(string) string{
		"a new text field":         replace(`</form>`, `<input type="text" name="fOtro" value="" /></form>`),
		"a new checkbox":           replace(`</form>`, `<input type="checkbox" name="fOtro" value="1" /></form>`),
		"a new submit":             replace(`</form>`, `<input type="submit" name="Borrar" value="Borrar" /></form>`),
		"another label":            replace(`En nombre propio<`, `En nombre de otro<`),
		"no radio":                 func(page string) string { return strings.ReplaceAll(page, `name="fRepresenta"`, `data-was="x"`) },
		"no name of a third party": replace(`name="fNombreT"`, `data-was="x"`),
		"a code that is a list":    replace(`type="text" id="fCodSolicitud"`, `type="radio" id="fCodSolicitud"`),
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			w := r.wire(edit)
			res, err := r.flow.Request(context.Background(), mustType(t, "corriente"), sede.Args{})
			var se *sede.Error
			if !errors.As(err, &se) || se.Code != sede.CodeUnexpectedPage {
				t.Fatalf("err %#v", err)
			}
			if got := sede.StepOf(err); got != sede.StepStatus {
				t.Fatalf("step %q", got)
			}
			if w.posted != nil {
				t.Fatalf("posted %v", w.posted)
			}
			if res.Reference == "" {
				t.Fatal("the request is lost")
			}
		})
	}
}

// The AEAT error page comes with HTTP 299. Its text reaches the caller; the
// codes it gives for support do not.
func TestTheErrorPageOfTheAEATGivesItsText(t *testing.T) {
	for _, tc := range []struct {
		kind fakeaeat.FaultKind
		step string
	}{
		{fakeaeat.FaultSedeStatus299, sede.StepStatus},
		{fakeaeat.FaultSedeCollect299, sede.StepCollect},
	} {
		t.Run(string(tc.kind), func(t *testing.T) {
			r := newRig(t)
			if err := r.fake.SetFault(fakeaeat.Fault{Operation: aeat.ServiceSede, Kind: tc.kind, Count: 1}); err != nil {
				t.Fatal(err)
			}
			res, err := r.flow.Request(context.Background(), mustType(t, "corriente"), sede.Args{})
			var se *sede.Error
			if !errors.As(err, &se) || se.Code != sede.CodeAEAT {
				t.Fatalf("err %#v", err)
			}
			if got := sede.StepOf(err); got != tc.step {
				t.Fatalf("step %q, want %q", got, tc.step)
			}
			if res.Reference == "" {
				t.Fatal("the request is lost")
			}
			for _, s := range []string{se.AEATMessage, se.Message} {
				if !strings.Contains(s, fakeaeat.SedeTextErrorPage) {
					t.Errorf("no AEAT text in %q", s)
				}
				if strings.Contains(s, fakeaeat.SedeErrorCode) || strings.Contains(s, fakeaeat.SedeErrorRef) {
					t.Errorf("a support code in %q", s)
				}
			}
		})
	}
}

// A 299 page without an error block is a page the flow does not know.
func TestAnErrorPageWithoutAnErrorBlockIsUnexpectedPage(t *testing.T) {
	r := newRig(t)
	r.flow.Fetch = emptyErrorPage{r.flow.Fetch}
	_, err := r.flow.Request(context.Background(), mustType(t, "corriente"), sede.Args{})
	var se *sede.Error
	if !errors.As(err, &se) || se.Code != sede.CodeUnexpectedPage {
		t.Fatalf("err %#v", err)
	}
}

// emptyErrorPage answers the form of a type as an error page that says nothing.
type emptyErrorPage struct{ sede.Fetcher }

func (emptyErrorPage) Get(context.Context, string, string) ([]byte, string, error) {
	return []byte("<html><body></body></html>"), "text/html; charset=ISO-8859-15", &aeat.StatusError{Status: fakeaeat.SedeStatusErrorPage}
}
