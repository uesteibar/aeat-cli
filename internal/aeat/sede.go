package aeat

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/uesteibar/aeat-cli/internal/charset"
	"github.com/uesteibar/aeat-cli/internal/soap"
)

// ServiceSede names the pages of the Sede in the trace and the fake's log.
const ServiceSede soap.Service = "sede"

// sedeHosts are the hosts that Sede redirects may lead to in production.
var sedeHosts = []string{"www1.agenciatributaria.gob.es", "www2.agenciatributaria.gob.es", "sede.agenciatributaria.gob.es"}

// MaxSedeRedirects is the most redirects one page may take.
const MaxSedeRedirects = 10

// SedeSession is one visit to the Sede pages: its own cookies, the client
// certificate of the Client, redirects followed inside the AEAT. It keeps
// its secrets (the holder NIF and name, the CSV of a request) out of the
// trace. It is for one flow at a time.
type SedeSession struct {
	c    *conn
	http *http.Client

	mu      sync.Mutex
	secrets []string
}

// Sede opens a session. There is no Sede in pre-production that we know of:
// the session is refused there before any call.
func (c *Client) Sede(secrets ...string) (*SedeSession, error) {
	if c.env == Preproduction {
		return nil, &stableError{ErrNotInPreproduction, CodeNotInPreproduction}
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}
	hc := httpClient(c.transport)
	hc.Jar = jar
	s := &SedeSession{c: c.conn, http: hc}
	for _, v := range secrets {
		s.AddSecret(v)
	}
	return s, nil
}

// Origin is the scheme and host of the Sede, for example
// "https://www1.agenciatributaria.gob.es".
func (s *SedeSession) Origin() string { return s.c.base }

// AddSecret keeps one more value out of the trace.
func (s *SedeSession) AddSecret(v string) {
	if v == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !slices.Contains(s.secrets, v) {
		s.secrets = append(s.secrets, v)
	}
}

// Get fetches a page; target is a path with its query on the Sede host. It
// returns the body as received, with its Content-Type.
func (s *SedeSession) Get(ctx context.Context, target, referer string) ([]byte, string, error) {
	return s.do(ctx, http.MethodGet, target, nil, referer)
}

// Post sends a form, urlencoded, its values byte for byte.
func (s *SedeSession) Post(ctx context.Context, target string, form url.Values, referer string) ([]byte, string, error) {
	return s.do(ctx, http.MethodPost, target, []byte(form.Encode()), referer)
}

func (s *SedeSession) do(ctx context.Context, method, target string, body []byte, referer string) ([]byte, string, error) {
	if !strings.HasPrefix(target, "/") || strings.HasPrefix(target, "//") {
		return nil, "", fmt.Errorf("%w: a Sede target is a path", ErrConfig)
	}
	leave, err := s.c.enter(ctx)
	if err != nil {
		return nil, "", err
	}
	defer leave()
	u := s.c.base + target
	if referer != "" {
		referer = s.c.base + referer
	}
	for hop := 0; ; hop++ {
		r := request{service: ServiceSede, method: method, url: u, body: body, referer: referer}
		if method == http.MethodPost {
			r.contentType = soap.FormContentType
		}
		resp, err := s.send(ctx, r)
		if err != nil {
			return nil, "", err
		}
		switch {
		case resp.status == http.StatusOK:
			return resp.body, resp.contentType, nil
		case resp.status == statusErrorPage:
			// The caller reads the text of the page.
			return resp.body, resp.contentType, &StatusError{Status: resp.status}
		case resp.status >= 300 && resp.status < 400 && resp.location != "":
		default:
			return nil, "", &StatusError{Status: resp.status}
		}
		next, err := url.Parse(u)
		if err == nil {
			next, err = next.Parse(resp.location)
		}
		if err != nil {
			return nil, "", &stableError{fmt.Errorf("aeat: a Sede redirect that is not a URL"), CodeRedirect}
		}
		if strings.Contains(next.Path, refusedPath) {
			return nil, "", &stableError{ErrCertificateRefused, CodeCertificateRefused}
		}
		if !s.allowed(next) {
			return nil, "", &stableError{fmt.Errorf("aeat: a Sede redirect leaves the AEAT"), CodeRedirect}
		}
		next.Host = strings.ToLower(next.Host)
		if hop+1 > MaxSedeRedirects {
			return nil, "", &stableError{fmt.Errorf("aeat: more than %d Sede redirects", MaxSedeRedirects), CodeRedirect}
		}
		keepsBody := resp.status == http.StatusTemporaryRedirect || resp.status == http.StatusPermanentRedirect
		if keepsBody && method == http.MethodPost && next.Host != host(u) {
			return nil, "", &stableError{fmt.Errorf("aeat: a Sede redirect sends a form to another host"), CodeRedirect}
		}
		if !keepsBody {
			method, body = http.MethodGet, nil
		}
		referer = ""
		u = next.String()
	}
}

// allowed: https with no user, on the base host, or in production on a Sede
// host on port 443.
func (s *SedeSession) allowed(u *url.URL) bool {
	if u.Scheme != "https" || u.User != nil {
		return false
	}
	if base := host(s.c.base); base != "" && strings.ToLower(u.Host) == base {
		return true
	}
	if s.c.env != Production || (u.Port() != "" && u.Port() != "443") {
		return false
	}
	return slices.Contains(sedeHosts, strings.ToLower(u.Hostname()))
}

// host is the host of a URL in lower case, with its port; "" when it is not
// a URL.
func host(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Host)
}

func (s *SedeSession) send(ctx context.Context, r request) (_ response, err error) {
	ex := Exchange{Service: r.service, URL: string(s.redact([]byte(r.url))), Request: s.redact(r.body)}
	if s.c.trace != nil {
		defer func() {
			ex.Err = err
			ex.Response = s.redact(ex.Response)
			s.c.trace(ex)
		}()
	}
	return send(ctx, s.http, r, &ex)
}

var (
	// sedeNIF is a word with the shape of a NIF.
	sedeNIF = regexp.MustCompile(`\b[0-9A-Z][0-9]{7}[0-9A-Z]\b`)
	// sedeCode is a word of 16 letters and digits: maybe a CSV.
	sedeCode = regexp.MustCompile(`\b[A-Za-z0-9]{16}\b`)
	// sedeCSVParam is the CSV of an address, or the request code of the
	// status query, whatever its letters are.
	sedeCSVParam = regexp.MustCompile(`(?i)((?:CSV|fCodSolicitud)=)[A-Za-z0-9]+`)
	// sedeCSVNear is a code of 16 letters and digits where the page says it
	// is a CSV: after the word CSV, or after the label of a request code.
	// An accented letter is 1 to 8 characters: UTF-8, one byte of a
	// single-byte charset, or an HTML entity. Tags and entities may come
	// between the label and the code.
	sedeCSVNear = regexp.MustCompile(`(?i)(\bCSV\b|c.{1,8}digo (?:electr.{1,8}nico de la solicitud|seguro de verificaci.{1,8}n))` +
		`((?:<[^>]{0,40}>|&[a-z0-9#]{1,8};|[^A-Za-z0-9<&]){0,20})[A-Za-z0-9]{16}\b`)
)

// redact keeps the secrets of the session in any case, any NIF, any code that
// may be a CSV, and PDFs out of the trace.
func (s *SedeSession) redact(b []byte) []byte {
	if b == nil {
		return nil
	}
	if bytes.HasPrefix(b, []byte("%PDF")) {
		return fmt.Appendf(nil, "[PDF, %d bytes]", len(b))
	}
	s.mu.Lock()
	secrets := append([]string(nil), s.secrets...)
	s.mu.Unlock()
	folded := foldCase(b)
	for _, v := range secrets {
		for _, form := range sedeForms(v) {
			b, folded = replaceFolded(b, folded, form)
		}
	}
	b = sedeNIF.ReplaceAll(b, []byte(soap.Redacted))
	b = sedeCSVParam.ReplaceAll(b, []byte("${1}"+soap.Redacted))
	b = sedeCSVNear.ReplaceAll(b, []byte("${1}${2}"+soap.Redacted))
	return sedeCode.ReplaceAllFunc(b, func(w []byte) []byte {
		if bytes.ContainsAny(w, "0123456789") && bytes.ContainsAny(w, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") {
			return []byte(soap.Redacted)
		}
		return w
	})
}

// sedeForms are the ways a page or a post of the Sede writes v, case folded:
// in UTF-8 and in its single-byte charsets, plain and escaped. The escapes
// are taken as given, in upper case and in lower case.
func sedeForms(v string) [][]byte {
	var forms [][]byte
	add := func(s string) {
		if f := foldCase([]byte(s)); !slices.ContainsFunc(forms, func(g []byte) bool { return bytes.Equal(f, g) }) {
			forms = append(forms, f)
		}
	}
	for _, c := range []string{v, strings.ToUpper(v), strings.ToLower(v)} {
		written := []string{c}
		for _, label := range []string{charset.ISO885915, charset.ISO88591, charset.Windows1252} {
			if w, ok := charset.Encode(c, label); ok {
				written = append(written, w)
			}
		}
		for _, w := range written {
			add(w)
			add(url.QueryEscape(w))
			add(url.PathEscape(w))
		}
	}
	return forms
}

// foldCase lowers the ASCII letters and the letters of Latin-1, as one byte
// and in UTF-8, and keeps the length: the same text folds the same in UTF-8
// and in each single-byte charset of the Sede.
func foldCase(b []byte) []byte {
	out := bytes.Clone(b)
	for i := 0; i < len(out); i++ {
		c := out[i]
		switch {
		case 'A' <= c && c <= 'Z':
			out[i] = c + 'a' - 'A'
		case c == 0xc3 && i+1 < len(out) && latinUpper(out[i+1]+0x40):
			out[i+1] += 0x20 // À to Þ in UTF-8: C3 80 to C3 9E
			i++
		case latinUpper(c):
			out[i] = c + 0x20
		}
	}
	return out
}

// latinUpper reports whether c is an upper-case letter of Latin-1: À to Þ,
// but not ×.
func latinUpper(c byte) bool { return c >= 0xc0 && c <= 0xde && c != 0xd7 }

// replaceFolded replaces in b each place where folded holds form, and keeps
// folded in step with b.
func replaceFolded(b, folded, form []byte) ([]byte, []byte) {
	if len(form) == 0 || !bytes.Contains(folded, form) {
		return b, folded
	}
	var out, outFolded []byte
	for {
		i := bytes.Index(folded, form)
		if i < 0 {
			break
		}
		out = append(append(out, b[:i]...), soap.Redacted...)
		outFolded = append(append(outFolded, folded[:i]...), soap.Redacted...)
		b, folded = b[i+len(form):], folded[i+len(form):]
	}
	return append(out, b...), append(outFolded, folded...)
}
