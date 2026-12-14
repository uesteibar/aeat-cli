package broker

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/uesteibar/aeat-cli/internal/aeat"
	"github.com/uesteibar/aeat-cli/internal/soap"
)

// The SOAP trace: while the configuration has trace = "on", every AEAT
// exchange is one file in TraceDirName of the state directory of the unit
// (StateDirectory=, so systemd sets STATE_DIRECTORY). The folder is 0700
// and the files 0600, owned by the broker user; root reads them. The
// request is kept as sent; in the response, every base64 document is
// replaced by its size and SHA-256.
const (
	EnvState      = "STATE_DIRECTORY"
	TraceDirName  = "trace"
	TraceInfoFile = "broker.json"
	// TraceTimeLayout is the start of a trace file name: the UTC time of
	// the end of the call, to the millisecond, with a Z after it.
	TraceTimeLayout = "20060102T150405.000"
	traceDirMode    = 0o700
	traceFileMode   = 0o600
)

// TraceInfo is TraceInfoFile: what aeat trace export puts in its README.
type TraceInfo struct {
	Holder      string `json:"holder"` // full NIF of the certificate
	Version     string `json:"version"`
	Environment string `json:"environment"`
}

var (
	traceCode      = regexp.MustCompile(`CodRespuesta>\s*([0-9A-Za-z]{1,8})\s*<`)
	traceOperacion = regexp.MustCompile(`Operacion>\s*([CD])\s*<`)
	// traceDocumentOpen is the opening tag of an element that holds a
	// document, with any prefix: all of its content goes, whatever it is.
	traceDocumentOpen = regexp.MustCompile(`<((?:[A-Za-z_][A-Za-z0-9_.-]*:)?(?:DocumentoPDF|CertificacionPDF))(?:\s[^>]*)?>`)
	// traceDocumentCSVOpen is the opening tag of the CSV of a document.
	traceDocumentCSVOpen = regexp.MustCompile(`<((?:[A-Za-z_][A-Za-z0-9_.-]*:)?CSV(?:DocumentoPDF|CertificacionPDF))(?:\s[^>]*)?>`)
	// traceDocument is the text of any other element that may be a
	// document: the base64 alphabet and white space. It is the second
	// net, for an element that this code does not know.
	traceDocument = regexp.MustCompile(`>([A-Za-z0-9+/=\s]{64,})<`)
)

// traceMinDocument is the least base64 characters, white space aside,
// that the second net takes for a document.
const traceMinDocument = 64

// trace writes one exchange when the configuration has trace on. A
// failure is logged and never fails the call.
func (b *Broker) trace(ex aeat.Exchange) {
	cfg, _ := b.snapshot()
	if !cfg.Trace {
		return
	}
	if err := b.writeTrace(ex, cfg.Environment); err != nil {
		b.log.Printf("trace: %v", err)
	}
}

func (b *Broker) writeTrace(ex aeat.Exchange, env aeat.Environment) error {
	state, _, _ := strings.Cut(b.opts.Getenv(EnvState), ":")
	if state == "" {
		return fmt.Errorf("%s is not set: no trace", EnvState)
	}
	dir := filepath.Join(state, TraceDirName)
	if err := os.MkdirAll(dir, traceDirMode); err != nil {
		return err
	}
	if err := os.Chmod(dir, traceDirMode); err != nil {
		return err
	}
	info, err := json.MarshalIndent(TraceInfo{Holder: b.holder, Version: b.opts.Version, Environment: string(env)}, "", "  ")
	if err != nil {
		return err
	}
	b.traceMu.Lock()
	defer b.traceMu.Unlock()
	if err := os.WriteFile(filepath.Join(dir, TraceInfoFile), append(info, '\n'), traceFileMode); err != nil {
		return err
	}
	now := b.opts.Clock().UTC()
	base := now.Format(TraceTimeLayout) + "Z-" + traceOperation(ex) + "-" + traceResult(ex)
	text := traceText(ex, now)
	for n := 1; ; n++ {
		name := base + ".txt"
		if n > 1 {
			name = base + "-" + strconv.Itoa(n) + ".txt"
		}
		f, err := os.OpenFile(filepath.Join(dir, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, traceFileMode)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return err
		}
		_, err = f.Write(text)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		return err
	}
}

// traceOperation is the service, and for Acceso its operation C or D.
func traceOperation(ex aeat.Exchange) string {
	op := string(ex.Service)
	if ex.Service == soap.ServiceAcceso {
		if m := traceOperacion.FindSubmatch(ex.Request); m != nil {
			op += "-" + string(m[1])
		}
	}
	return op
}

// traceResult is the response code of the AEAT, else the HTTP status,
// else the stable code of the error.
func traceResult(ex aeat.Exchange) string {
	if m := traceCode.FindSubmatch(ex.Response); m != nil {
		return string(m[1])
	}
	if ex.Status != 0 && ex.Status != 200 {
		return "http-" + strconv.Itoa(ex.Status)
	}
	if code := soap.StableCode(ex.Err); code != "" {
		return code
	}
	if ex.Err != nil {
		return "error"
	}
	return "none"
}

func traceText(ex aeat.Exchange, at time.Time) []byte {
	var b bytes.Buffer
	line := func(key, value string) { fmt.Fprintf(&b, "%s: %s\n", key, value) }
	line("time", at.Format(TraceTimeLayout)+"Z")
	line("service", string(ex.Service))
	line("url", ex.URL)
	status, version, cipher := "none", "none", "none"
	if ex.Status != 0 {
		status = strconv.Itoa(ex.Status)
	}
	if ex.TLS != nil {
		version, cipher = tls.VersionName(ex.TLS.Version), tls.CipherSuiteName(ex.TLS.CipherSuite)
	}
	line("http_status", status)
	line("tls_version", version)
	line("tls_cipher", cipher)
	line("result", traceResult(ex))
	if ex.Err != nil {
		line("error", strings.ReplaceAll(ex.Err.Error(), "\n", " "))
	}
	b.WriteString("\n=== request ===\n")
	b.Write(ex.Request)
	b.WriteString("\n\n=== response ===\n")
	if errors.Is(ex.Err, aeat.ErrResponseTooLarge) {
		// The body was cut at the limit, maybe inside a document.
		fmt.Fprintf(&b, "[respuesta de más de %d bytes, no guardada]", aeat.MaxResponseBytes)
	} else {
		b.Write(redactDocuments(ex.Response))
	}
	b.WriteString("\n")
	return b.Bytes()
}

// redactDocuments takes the documents out of a response. The content of
// a document element goes whole, closed or not: "[documento de N bytes,
// sha256 HEX]" when it is base64, else a note with its size. The text of
// any other element that decodes as base64, white space aside, goes the
// same way.
//
// The CSV of a document goes too (soap.Redacted): it retrieves the
// document from the AEAT, so it is a way to the PDF.
func redactDocuments(resp []byte) []byte {
	resp = replaceContent(resp, traceDocumentOpen, func(content []byte) string {
		if note, ok := documentNote(content); ok {
			return note
		}
		return fmt.Sprintf("[contenido de %d bytes, no es base64 completo]", len(content))
	})
	resp = replaceContent(resp, traceDocumentCSVOpen, func([]byte) string { return soap.Redacted })
	return traceDocument.ReplaceAllFunc(resp, func(m []byte) []byte {
		note, ok := documentNote(m[1 : len(m)-1])
		if !ok {
			return m
		}
		return fmt.Appendf(nil, ">%s<", note)
	})
}

// replaceContent replaces the content of each element that open matches
// with note(content): up to its closing tag, or to the end when there is
// none. Content of white space alone stays out. The first group of open
// is the name of the element.
func replaceContent(resp []byte, open *regexp.Regexp, note func(content []byte) string) []byte {
	var out []byte
	for {
		at := open.FindSubmatchIndex(resp)
		if at == nil {
			return append(out, resp...)
		}
		tag, name := resp[at[0]:at[1]], resp[at[2]:at[3]]
		out = append(out, resp[:at[1]]...)
		resp = resp[at[1]:]
		if bytes.HasSuffix(tag, []byte("/>")) {
			continue // an empty element has no content
		}
		content, rest := resp, []byte(nil)
		if end := bytes.Index(resp, append([]byte("</"), name...)); end >= 0 {
			content, rest = resp[:end], resp[end:]
		}
		if len(bytes.TrimSpace(content)) > 0 {
			out = append(out, note(content)...)
		}
		resp = rest
	}
}

// documentNote is the note for text that is a base64 document of at
// least traceMinDocument characters, white space aside.
func documentNote(text []byte) (string, bool) {
	compact := bytes.Join(bytes.Fields(text), nil)
	if len(compact) < traceMinDocument {
		return "", false
	}
	doc := make([]byte, base64.StdEncoding.DecodedLen(len(compact)))
	n, err := base64.StdEncoding.Decode(doc, compact)
	if err != nil {
		return "", false
	}
	sum := sha256.Sum256(doc[:n])
	return fmt.Sprintf("[documento de %d bytes, sha256 %s]", n, hex.EncodeToString(sum[:])), true
}
