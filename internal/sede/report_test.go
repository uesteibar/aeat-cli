package sede_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/uesteibar/aeat-cli/internal/aeat"
	"github.com/uesteibar/aeat-cli/internal/charset"
	"github.com/uesteibar/aeat-cli/internal/fakeaeat"
	"github.com/uesteibar/aeat-cli/internal/sede"
)

// answerAs changes the page after the firma.
type answerAs struct {
	sede.Fetcher
	contentType string // "": as served
	edit        func([]byte) []byte
}

func (a answerAs) Post(ctx context.Context, target string, form url.Values, referer string) ([]byte, string, error) {
	body, contentType, err := a.Fetcher.Post(ctx, target, form, referer)
	if err == nil && form.Get("FIR") != "" {
		body = a.edit(body)
		if a.contentType != "" {
			contentType = a.contentType
		}
	}
	return body, contentType, err
}

func latin9(t *testing.T, s string) []byte {
	t.Helper()
	b, ok := charset.Encode(s, charset.ISO885915)
	if !ok {
		t.Fatalf("not ISO-8859-15: %q", s)
	}
	return []byte(b)
}

// requestAnsweredBy makes a corriente request whose answer is the page given,
// and returns what the flow reports of it.
func requestAnsweredBy(t *testing.T, contentType string, edit func([]byte) []byte) (*sede.Error, *sede.PageReport) {
	t.Helper()
	r := newRig(t)
	r.flow.Fetch = answerAs{r.flow.Fetch, contentType, edit}
	_, err := r.flow.Request(context.Background(), mustType(t, "corriente"), sede.Args{})
	var se *sede.Error
	if !errors.As(err, &se) || se.Code != sede.CodeUnexpectedPage || sede.StepOf(err) != sede.StepAnswer {
		t.Fatalf("err %v (step %q)", err, sede.StepOf(err))
	}
	if se.Page == nil {
		t.Fatal("no report of the page")
	}
	return se, se.Page
}

func TestTheReportOfAnUnknownPageHoldsNoValueOfIt(t *testing.T) {
	const (
		ref  = "20261212345"
		csv  = "ABCD1234EFGH5678"
		date = "12-12-2026"
		hour = "10:41:22"
	)
	values := strings.Join([]string{holderNIF, holderName, "Juan Español", ref, csv, date, hour}, " ")
	body := latin9(t, `<!DOCTYPE html><html><head><meta charset="ISO-8859-15"><title>`+values+`</title><style>.a{}</style></head><body>`+
		`<div>`+values+`</div>`+
		`<main id="AEAT_contenedor_Main"><script>var v="`+values+`";</script><style>/* `+values+` */</style>`+
		`<div class="AEAT_bloque_errores"><p>Ya existe la solicitud: `+values+`.</p></div>`+
		`<ul><li><strong class="azul">Número de referencia:</strong> <span>`+ref+`</span></li>`+
		`<li><strong class="azul">Solicitud `+ref+` de `+holderName+` (`+holderNIF+`) `+csv+`:</strong> `+values+`</li></ul>`+
		`<form action="https://www1.example/wlpl/AAAA/Ver;jsessionid=SECRETSESSION?CSV=`+csv+`" method="post">`+
		`<input type="hidden" name="fNIF" value="`+holderNIF+`"/>`+
		`<input type="text" name="ref_`+ref+`" value="`+values+`" title="`+values+`"/></form>`+
		`<JUAN `+holderNIF+`="`+ref+`" data-`+csv+`>`+values+`</JUAN></ `+holderName+`>`+
		`<textarea>`+values+`</textarea><noscript>`+values+`</noscript><!-- `+values+` -->`+
		`<a href="/x?CSV=`+csv+`">`+csv+`</a></main></body></html>`)

	se, p := requestAnsweredBy(t, "", func([]byte) []byte { return body })

	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(p); err != nil {
		t.Fatal(err)
	}
	line := strings.ToLower(out.String())
	for _, secret := range []string{holderNIF, "00000001", "español", "juan", ref, csv, "abcd1234", date, "2026", "10:41", "secretsession"} {
		if strings.Contains(line, strings.ToLower(secret)) {
			t.Errorf("the report holds %q:\n%s", secret, out.String())
		}
	}

	for _, why := range []string{"no Referencia row", "no CSV row", "an error block"} {
		if !strings.Contains(p.Reason, why) || !strings.Contains(se.Message, why) {
			t.Errorf("the reason does not say %q: %q", why, p.Reason)
		}
	}
	if p.HTTPStatus != http.StatusOK || p.ContentType != "text/html; charset=ISO-8859-15" || p.Charset != "ISO-8859-15" || p.Length != len(body) {
		t.Errorf("status %d, content type %q, charset %q, length %d of %d", p.HTTPStatus, p.ContentType, p.Charset, p.Length, len(body))
	}
	if !slices.Contains(p.Rows, "Número de referencia") || len(p.Rows) != 2 {
		t.Errorf("rows %q", p.Rows)
	}
	if len(p.Forms) != 1 || p.Forms[0].Action != "/wlpl/AAAA/Ver" || !slices.Contains(p.Forms[0].Fields, "fNIF") || len(p.Forms[0].Fields) != 2 {
		t.Errorf("forms %+v", p.Forms)
	}
	if len(p.Errors) != 1 || !strings.HasPrefix(p.Errors[0], "Ya existe la solicitud:") {
		t.Errorf("errors %q", p.Errors)
	}
	s := p.Skeleton
	if !strings.HasPrefix(s, "<main id>") || !strings.Contains(s, "<form action method>") || !strings.Contains(s, "<strong class>[21]</strong>") {
		t.Errorf("skeleton %s", s)
	}
	for _, gone := range []string{"=", "<script", "<style", "AEAT_", "wlpl"} {
		if strings.Contains(s, gone) {
			t.Errorf("the skeleton holds %q: %s", gone, s)
		}
	}
}

// An option of the form that reads another thing is a value of the page too.
func TestTheReportOfAChangedOptionGivesOnlyItsLength(t *testing.T) {
	r := newRig(t)
	if err := r.fake.SetFault(fakeaeat.Fault{Operation: aeat.ServiceSede, Kind: fakeaeat.FaultSedeLabel, Count: 1}); err != nil {
		t.Fatal(err)
	}
	_, err := r.flow.Request(context.Background(), mustType(t, "corriente"), sede.Args{})
	var se *sede.Error
	if !errors.As(err, &se) || se.Page == nil {
		t.Fatalf("err %v", err)
	}
	if !strings.Contains(se.Message, "(modificado)") || strings.Contains(se.Page.Reason, "(modificado)") || !strings.Contains(se.Page.Reason, `reads "[`) {
		t.Fatalf("message %q, reason %q", se.Message, se.Page.Reason)
	}
}

// The contractor's name is the caller's, and hidden like the holder's.
func TestTheReportHidesTheNameOfTheContractor(t *testing.T) {
	r := newRig(t)
	r.flow.Fetch = answerAs{r.flow.Fetch, "", func([]byte) []byte {
		return []byte(`<main><div class="AEAT_bloque_errores">El contratista Zutano Perengano no consta.</div></main>`)
	}}
	_, err := r.flow.Request(context.Background(), mustType(t, "contratistas"),
		sede.Args{sede.FlagContractorNIF: "00000002W", sede.FlagContractorName: "PERENGANO ZUTANO"})
	var se *sede.Error
	if !errors.As(err, &se) || se.Page == nil || len(se.Page.Errors) != 1 || se.Page.Errors[0] != "El contratista # # no consta." {
		t.Fatalf("err %v, report %+v", err, se.Page)
	}
}

// The reason of an answer that is not one says what is missing or wrong.
func TestTheReasonNamesWhatTheAnswerLacks(t *testing.T) {
	const reference = `Referencia:</strong>&nbsp;<span class="notraducir">`
	const csv = `solicitud:</strong>&nbsp;<span class="notraducir">`
	for _, tc := range []struct {
		name, old, new string
		why            string // in the message and in the report
	}{
		{"no reference", "Referencia:", "Justificante:", "no Referencia row"},
		{"bad reference", reference, reference + "¿", "does not match"},
		{"no code", "Código electrónico de la solicitud", "Otro dato", "no CSV row"},
		{"bad code", csv, csv + "¿", "the CSV row does not match"},
		{"error block", "</main>", `<div class="AEAT_bloque_errores">Error</div></main>`, "an error block"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var served []byte
			se, p := requestAnsweredBy(t, "", func(body []byte) []byte {
				if !bytes.Contains(body, latin9(t, tc.old)) {
					t.Fatalf("the answer of the fake has no %q", tc.old)
				}
				served = bytes.Replace(body, latin9(t, tc.old), latin9(t, tc.new), 1)
				return served
			})
			if !strings.Contains(se.Message, tc.why) || !strings.Contains(p.Reason, tc.why) {
				t.Fatalf("message %q, reason %q", se.Message, p.Reason)
			}
			// Only what is wrong is named.
			if got := strings.Count(p.Reason, ", "); got != 0 {
				t.Fatalf("reason %q", p.Reason)
			}
		})
	}
}

func TestTheSkeletonOfALargePageIsCut(t *testing.T) {
	const limit = 16 * 1024
	_, p := requestAnsweredBy(t, "", func([]byte) []byte {
		return []byte("<html><body><ul>" + strings.Repeat(`<li class="a">x</li>`, 5000) + "</ul></body></html>")
	})
	if len(p.Skeleton) != limit || !strings.HasPrefix(p.Skeleton, "<html><body><ul><li class>[1]</li>") {
		t.Fatalf("%d bytes: %.60s", len(p.Skeleton), p.Skeleton)
	}
}

func TestTheReportOfAPageInAnUnreadableCharset(t *testing.T) {
	const contentType = "text/html; charset=utf-7"
	body := []byte("<html><main>\xd1 secreto</main></html>")
	_, p := requestAnsweredBy(t, contentType, func([]byte) []byte { return body })
	if p.ContentType != contentType || p.Charset != "utf-7" || p.Length != len(body) || p.Skeleton != "" || len(p.Rows) != 0 ||
		!strings.Contains(p.Reason, "charset") {
		t.Fatalf("report %+v", p)
	}
}
