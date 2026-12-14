package aeat

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/uesteibar/aeat-cli/internal/fakeaeat/testpki"
	"github.com/uesteibar/aeat-cli/internal/soap"
)

const sedeCSV = "ABCD1234EFGH5678"

func TestSedeSessionKeepsCookiesFollowsRedirectsAndRedacts(t *testing.T) {
	var referers, forms []string
	s := server(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/form":
			http.SetCookie(w, &http.Cookie{Name: "S", Value: "1", Path: "/"})
			io.WriteString(w, "<p>holder "+holderNIF+" JUAN ESPAÑOL</p>")
		case "/send":
			if c, err := r.Cookie("S"); err != nil || c.Value != "1" {
				http.Error(w, "no session", http.StatusForbidden)
				return
			}
			referers = append(referers, r.Referer())
			r.ParseForm()
			forms = append(forms, r.PostForm.Encode())
			http.Redirect(w, r, "/answer", http.StatusFound)
		case "/answer":
			if r.Method != http.MethodGet {
				http.Error(w, "the redirect keeps the POST", http.StatusBadRequest)
				return
			}
			io.WriteString(w, "<p>Código: "+sedeCSV+"</p>")
		case "/pdf":
			io.WriteString(w, "%PDF-1.4 CSV "+sedeCSV)
		}
	})
	c := clients[testpki.RSA]
	var seen []Exchange
	cl, err := New(Config{Environment: Dev, Endpoint: s.URL, RootCAs: testPKI(t).Pool(), Chain: c.Chain(), Signer: c.Key,
		Trace: func(e Exchange) { seen = append(seen, e) }})
	if err != nil {
		t.Fatal(err)
	}
	ses, err := cl.Sede(holderNIF, "JUAN ESPAÑOL")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, _, err := ses.Get(ctx, "/form", ""); err != nil {
		t.Fatal(err)
	}
	body, contentType, err := ses.Post(ctx, "/send", url.Values{"FIRNIF": {holderNIF}, "FIRNOMBRE": {"JUAN ESPAÑOL"}}, "/form")
	if err != nil || !strings.Contains(string(body), sedeCSV) || !strings.HasPrefix(contentType, "text/html") {
		t.Fatalf("post: %q %q %v", body, contentType, err)
	}
	if pdf, _, err := ses.Get(ctx, "/pdf?CSV="+sedeCSV, ""); err != nil || !strings.HasPrefix(string(pdf), "%PDF") {
		t.Fatalf("pdf: %v", err)
	}
	if len(referers) != 1 || referers[0] != s.URL+"/form" {
		t.Errorf("referers %q", referers)
	}
	if len(forms) != 1 || !strings.Contains(forms[0], holderNIF) {
		t.Errorf("the server did not get the form: %q", forms)
	}
	if len(seen) != 4 {
		t.Fatalf("%d exchanges, want 4: form, send, its redirect, pdf", len(seen))
	}
	for _, ex := range seen {
		all := ex.URL + string(ex.Request) + string(ex.Response)
		for _, secret := range []string{holderNIF, "JUAN ESPAÑOL", url.QueryEscape("JUAN ESPAÑOL"), sedeCSV} {
			if strings.Contains(all, secret) {
				t.Errorf("the trace of %s holds %q: %s", ex.URL, secret, all)
			}
		}
		if ex.Service != ServiceSede {
			t.Errorf("service %s", ex.Service)
		}
	}
}

// A CSV is any 16 letters and digits: one with no digit is a secret too,
// in the address of a page and in the request that follows it.
func TestSedeTraceHidesTheCSVOfAnAddress(t *testing.T) {
	const csv = "ABCDEFGHJKLMNPQR"
	s := server(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/page" {
			io.WriteString(w, `<script>window.open("https://example.test/cotejo?CSV=`+csv+`");</script>`)
		}
	})
	c := clients[testpki.RSA]
	var seen []Exchange
	cl, err := New(Config{Environment: Dev, Endpoint: s.URL, RootCAs: testPKI(t).Pool(), Chain: c.Chain(), Signer: c.Key,
		Trace: func(e Exchange) { seen = append(seen, e) }})
	if err != nil {
		t.Fatal(err)
	}
	ses, err := cl.Sede(holderNIF, "JUAN ESPAÑOL")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/page", "/cotejo?CSV=" + csv} {
		if _, _, err := ses.Get(context.Background(), path, ""); err != nil {
			t.Fatal(err)
		}
	}
	// The status query posts the code of the request.
	if _, _, err := ses.Post(context.Background(), "/status", url.Values{"fCodSolicitud": {csv}, "fTipoPet": {"2"}}, ""); err != nil {
		t.Fatal(err)
	}
	for _, ex := range seen {
		if all := ex.URL + string(ex.Request) + string(ex.Response); strings.Contains(all, csv) {
			t.Errorf("the trace of %s holds the CSV: %s", ex.URL, all)
		}
	}
	if len(seen) != 3 {
		t.Fatalf("%d exchanges", len(seen))
	}
}

// A secret is hidden in any case, in UTF-8 and in the charset of the Sede,
// and a CSV with no digit is hidden where the page says it is a CSV.
func TestSedeTraceHidesSecretsInAnyCase(t *testing.T) {
	const csv = "ABCDEFGHJKLMNPQR"
	pages := map[string]string{
		"/utf8":  "<p>Juan Español, juan español, Juan ESPAÑOL</p><p>CSV: " + csv + "</p>",
		"/latin": "<p>Juan Espa\xf1ol, juan espa\xf1ol, Juan ESPA\xd1OL</p><strong>C\xf3digo electr\xf3nico de la solicitud</strong> " + csv,
	}
	s := server(t, func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, pages[r.URL.Path])
	})
	c := clients[testpki.RSA]
	var seen []Exchange
	cl, err := New(Config{Environment: Dev, Endpoint: s.URL, RootCAs: testPKI(t).Pool(), Chain: c.Chain(), Signer: c.Key,
		Trace: func(e Exchange) { seen = append(seen, e) }})
	if err != nil {
		t.Fatal(err)
	}
	ses, err := cl.Sede(holderNIF, "JUAN ESPAÑOL")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, path := range []string{"/utf8", "/latin", "/doc?csv=" + csv} {
		if _, _, err := ses.Get(ctx, path, ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := ses.Post(ctx, "/send", url.Values{"FIRNOMBRE": {"jUAN eSPAÑOL"}}, ""); err != nil {
		t.Fatal(err)
	}
	written := []string{"Juan Español", "juan español", "Juan ESPAÑOL", "Juan Espa\xf1ol", "juan espa\xf1ol", "Juan ESPA\xd1OL",
		url.QueryEscape("jUAN eSPAÑOL"), csv}
	for _, ex := range seen {
		all := ex.URL + string(ex.Request) + string(ex.Response)
		for _, w := range written {
			if strings.Contains(all, w) {
				t.Errorf("the trace of %s holds %q: %q", ex.URL, w, all)
			}
		}
	}
	if len(seen) != 4 {
		t.Fatalf("%d exchanges", len(seen))
	}
}

func TestSedeRedirects(t *testing.T) {
	s := server(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/refused":
			http.Redirect(w, r, "/errores/erro403.html", http.StatusFound)
		case "/away":
			http.Redirect(w, r, "https://example.org/x", http.StatusFound)
		case "/loop":
			http.Redirect(w, r, "/loop", http.StatusFound)
		}
	})
	ses, err := devClient(t, s.URL, testpki.RSA).Sede()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, _, err := ses.Get(ctx, "/refused", ""); !errors.Is(err, ErrCertificateRefused) {
		t.Errorf("refused: %v", err)
	}
	for _, p := range []string{"/away", "/loop"} {
		if _, _, err := ses.Get(ctx, p, ""); soap.StableCode(err) != CodeRedirect {
			t.Errorf("%s: %v", p, err)
		}
	}
	if _, _, err := ses.Get(ctx, "https://example.org/", ""); !errors.Is(err, ErrConfig) {
		t.Errorf("a full URL is not a target: %v", err)
	}
}

func TestSedeIsNotInPreproduction(t *testing.T) {
	c := clients[testpki.RSA]
	var calls int
	s := server(t, func(http.ResponseWriter, *http.Request) { calls++ })
	cl, err := New(Config{Environment: Preproduction, Chain: c.Chain(), Signer: c.Key,
		TestTarget: &TestTarget{Endpoint: s.URL, RootCAs: testPKI(t).Pool()}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.Sede(); !errors.Is(err, ErrNotInPreproduction) || calls != 0 {
		t.Fatalf("got %v and %d calls", err, calls)
	}
}

// aeatHosts stands for the hosts of the AEAT: it answers every call with h
// and notes the host of each. No call leaves the test.
type aeatHosts struct {
	h    http.HandlerFunc
	seen []string
}

func (x *aeatHosts) RoundTrip(r *http.Request) (*http.Response, error) {
	x.seen = append(x.seen, r.URL.Host)
	rec := httptest.NewRecorder()
	x.h(rec, r)
	return rec.Result(), nil
}

// In production a redirect leads to a Sede host only, on port 443, with no
// user in the address, and a 307 or 308 POST stays on its host.
func TestSedeRedirectsInProduction(t *testing.T) {
	const (
		www1 = "www1.agenciatributaria.gob.es"
		www2 = "www2.agenciatributaria.gob.es"
	)
	for _, tc := range []struct {
		name, method, location string
		status                 int
		follow                 string // the host of the second call; "" when refused
	}{
		{"another Sede host", http.MethodGet, "https://" + www2 + "/x", http.StatusFound, www2},
		{"a host in capitals", http.MethodGet, "https://WWW2.AgenciaTributaria.gob.es/x", http.StatusFound, www2},
		{"port 443", http.MethodGet, "https://" + www2 + ":443/x", http.StatusFound, www2 + ":443"},
		{"a POST that turns into a GET", http.MethodPost, "https://" + www2 + "/x", http.StatusFound, www2},
		{"a 307 POST on its host", http.MethodPost, "/x", http.StatusTemporaryRedirect, www1},
		{"a 307 POST to another host", http.MethodPost, "https://" + www2 + "/x", http.StatusTemporaryRedirect, ""},
		{"a 308 POST to another host", http.MethodPost, "https://" + www2 + "/x", http.StatusPermanentRedirect, ""},
		{"another port", http.MethodGet, "https://" + www2 + ":8443/x", http.StatusFound, ""},
		{"a user", http.MethodGet, "https://u:p@" + www2 + "/x", http.StatusFound, ""},
		{"the bare domain", http.MethodGet, "https://agenciatributaria.gob.es/x", http.StatusFound, ""},
		{"another AEAT host", http.MethodGet, "https://evil.agenciatributaria.gob.es/x", http.StatusFound, ""},
		{"plain http", http.MethodGet, "http://" + www2 + "/x", http.StatusFound, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hosts := &aeatHosts{h: func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/start" {
					w.Header().Set("Location", tc.location)
					w.WriteHeader(tc.status)
					return
				}
				io.WriteString(w, "ok")
			}}
			hc := &http.Client{Transport: hosts, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
			ses := &SedeSession{c: &conn{env: Production, base: ProductionBaseURL}, http: hc}
			var err error
			if tc.method == http.MethodPost {
				_, _, err = ses.Post(context.Background(), "/start", url.Values{"FIRNIF": {holderNIF}}, "")
			} else {
				_, _, err = ses.Get(context.Background(), "/start", "")
			}
			if tc.follow == "" {
				if soap.StableCode(err) != CodeRedirect || len(hosts.seen) != 1 {
					t.Fatalf("err %v, calls to %q", err, hosts.seen)
				}
				return
			}
			if err != nil || len(hosts.seen) != 2 || hosts.seen[1] != tc.follow {
				t.Fatalf("err %v, calls to %q", err, hosts.seen)
			}
		})
	}
}
