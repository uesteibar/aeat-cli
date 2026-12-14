package sede_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"testing"

	"github.com/uesteibar/aeat-cli/internal/aeat"
	"github.com/uesteibar/aeat-cli/internal/fakeaeat"
	"github.com/uesteibar/aeat-cli/internal/sede"
)

// issuedToday makes a corriente request, so that the next one is similar to
// a request of the same day.
func issuedToday(t *testing.T) (*rig, sede.Result) {
	t.Helper()
	r := newRig(t)
	res, err := r.flow.Request(context.Background(), mustType(t, "corriente"), sede.Args{})
	if err != nil {
		t.Fatal(err)
	}
	return r, res
}

func TestASimilarRequestOfTodayGivesItsPDF(t *testing.T) {
	r, first := issuedToday(t)
	ty := mustType(t, "corriente")
	before := len(r.steps())

	res, err := r.flow.Request(context.Background(), ty, sede.Args{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != sede.StatusIssued || !res.Reused || res.Reference != "" || !res.RequestedAt.IsZero() ||
		res.Type != "corriente" || res.Code != ty.Code || res.CSV != first.CSV || !bytes.Equal(res.PDF, first.PDF) {
		t.Fatalf("result %+v", res)
	}
	if got, want := strings.Join(r.steps()[before:], ","), "form,validar,firma,cotejo"; got != want {
		t.Fatalf("steps %s, want %s", got, want)
	}
	if n := len(r.fake.SedeRequests()); n != 1 {
		t.Fatalf("%d requests at the fake, want the one of before", n)
	}

	// Another purpose is another certificate.
	other, err := r.flow.Request(context.Background(), ty, sede.Args{sede.FlagPurpose: "subvenciones"})
	if err != nil {
		t.Fatal(err)
	}
	if other.Reused || other.Reference == "" || other.Reference == first.Reference {
		t.Fatalf("result %+v", other)
	}
}

var cotejoAddress = regexp.MustCompile(`https://[^"']*CotejoDocIdSv\?CSV=[A-Za-z0-9]+`)

func TestADownloadButtonThatLeadsElsewhereIsNotFollowed(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(page []byte, origin, csv string) []byte
	}{
		{"another host", address(func(_, csv string) string { return "https://example.test" + sede.PathCotejo + "?CSV=" + csv })},
		{"not https", address(func(origin, csv string) string {
			return "http" + strings.TrimPrefix(origin, "https") + sede.PathCotejo + "?CSV=" + csv
		})},
		{"another path", address(func(origin, csv string) string { return origin + "/wlpl/other?CSV=" + csv })},
		{"a short code", address(func(origin, _ string) string { return origin + sede.PathCotejo + "?CSV=ABC123" })},
		{"a second parameter", address(func(origin, csv string) string { return origin + sede.PathCotejo + "?CSV=" + csv + "&x=1" })},
		{"no window.open", func(page []byte, _, _ string) []byte {
			return bytes.ReplaceAll(page, []byte("window.open"), []byte("window.show"))
		}},
		{"a second address", func(page []byte, origin, _ string) []byte {
			return bytes.ReplaceAll(page, []byte("window.open("), []byte(`window.open("`+origin+`/wlpl/other");window.open(`))
		}},
		{"an error block", func(page []byte, _, _ string) []byte {
			return bytes.Replace(page, []byte("bloque oculto '></div>"), []byte("bloque '>Error</div>"), 1)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, first := issuedToday(t)
			origin := r.flow.Origin
			r.flow.Fetch = answerAs{Fetcher: r.flow.Fetch, edit: func(page []byte) []byte {
				edited := tc.edit(page, origin, first.CSV)
				if bytes.Equal(edited, page) {
					t.Error("the page was not changed")
				}
				return edited
			}}
			before := len(r.steps())
			res, err := r.flow.Request(context.Background(), mustType(t, "corriente"), sede.Args{})
			var se *sede.Error
			if !errors.As(err, &se) || se.Code != sede.CodeUnexpectedPage || sede.StepOf(err) != sede.StepAnswer || se.Page == nil {
				t.Fatalf("result %+v, err %v", res, err)
			}
			if got := strings.Join(r.steps()[before:], ","); got != "form,validar,firma" {
				t.Fatalf("steps %s", got)
			}
			report, _ := json.Marshal(se.Page)
			if text := err.Error() + string(report); strings.Contains(text, first.CSV) || strings.Contains(text, "example.test") {
				t.Fatalf("the error holds a value of the page: %s", text)
			}
		})
	}
}

// address changes the address of the download button.
func address(to func(origin, csv string) string) func([]byte, string, string) []byte {
	return func(page []byte, origin, csv string) []byte {
		return cotejoAddress.ReplaceAll(page, []byte(to(origin, csv)))
	}
}

func TestAnEarlierCertificateWithoutItsPDFIsUnexpectedPage(t *testing.T) {
	for _, tc := range []struct {
		name  string
		spoil func(t *testing.T, r *rig)
	}{
		{"a page instead", func(t *testing.T, r *rig) {
			if err := r.fake.SetFault(fakeaeat.Fault{Operation: aeat.ServiceSede, Kind: fakeaeat.FaultSedeCollect, Count: 1}); err != nil {
				t.Fatal(err)
			}
		}},
		{"too large", func(_ *testing.T, r *rig) { r.flow.MaxPDF = 10 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, first := issuedToday(t)
			tc.spoil(t, r)
			res, err := r.flow.Request(context.Background(), mustType(t, "corriente"), sede.Args{})
			var se *sede.Error
			if !errors.As(err, &se) || se.Code != sede.CodeUnexpectedPage || sede.StepOf(err) != sede.StepCollect || se.Page == nil {
				t.Fatalf("err %v (step %q)", err, sede.StepOf(err))
			}
			if se.Message != "the AEAT showed an earlier certificate of today but did not give its PDF" || se.Page.Reason != se.Message {
				t.Fatalf("message %q, reason %q", se.Message, se.Page.Reason)
			}
			if res.Reference != "" || res.PDF != nil {
				t.Fatalf("result %+v", res)
			}
			if report, _ := json.Marshal(se.Page); strings.Contains(string(report), first.CSV) {
				t.Fatalf("the report holds the CSV: %s", report)
			}
		})
	}
}
