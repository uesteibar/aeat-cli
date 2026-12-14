package broker

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/uesteibar/aeat-cli/internal/aeat"
	"github.com/uesteibar/aeat-cli/internal/fakeaeat"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/soap"
)

var traceName = regexp.MustCompile(`^\d{8}T\d{6}\.\d{3}Z-(consulta|acceso-C|acceso-D)-[0-9A-Za-z_-]+\.txt$`)

func traceFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, e := range entries {
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		out[e.Name()] = string(b)
	}
	return out
}

func TestTraceKeepsEachExchangeWhileOn(t *testing.T) {
	state := shortDir(t)
	h := start(t, setup{comparecer: "on", env: map[string]string{EnvState: state}})
	dir := filepath.Join(state, TraceDirName)

	decode[proto.ListResult](t, h.call(proto.VerbList, proto.ListArgs{}))
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("trace off, and the trace folder exists: %v", err)
	}

	h.editConfig(`trace = "off"`, `trace = "on"`)
	if err := h.broker.Reload(); err != nil {
		t.Fatal(err)
	}
	before := len(h.fake.Calls())
	doc := decode[proto.DocumentResult](t, h.call(proto.VerbDownload, proto.ItemArgs{ID: idCommunication}))
	opened := decode[proto.DocumentResult](t, h.call(proto.VerbComparecer, proto.ItemArgs{ID: idPendingInPeriod}))
	wantError(t, h.call(proto.VerbDownload, proto.ItemArgs{ID: idPendingPast}), proto.CodeNotOpened)

	if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("trace folder: %v, %v", info, err)
	}
	files := traceFiles(t, dir)
	info, ok := files[TraceInfoFile]
	if !ok {
		t.Fatalf("no %s in %v", TraceInfoFile, files)
	}
	delete(files, TraceInfoFile)
	if len(files) != len(h.fake.Calls())-before {
		t.Fatalf("%d trace files for %d calls", len(files), len(h.fake.Calls())-before)
	}
	var about TraceInfo
	if err := json.Unmarshal([]byte(info), &about); err != nil || about.Holder != "00000001R" || about.Version != "test" || about.Environment != "dev" {
		t.Fatalf("trace info %q: %v", info, err)
	}

	var acceso []string
	for name, text := range files {
		if !traceName.MatchString(name) {
			t.Errorf("trace file name %q", name)
		}
		st, err := os.Stat(filepath.Join(dir, name))
		if err != nil || st.Mode().Perm() != 0o600 {
			t.Errorf("%s: mode %v, %v", name, st.Mode(), err)
		}
		for _, want := range []string{"http_status: 200", "tls_version: TLS 1.", "tls_cipher: TLS_", "=== request ===", "=== response ==="} {
			if !strings.Contains(text, want) {
				t.Errorf("%s has no %q:\n%s", name, want, text)
			}
		}
		if strings.Contains(name, "acceso") {
			acceso = append(acceso, text)
		}
	}
	if len(acceso) != 2 {
		t.Fatalf("%d Acceso traces, want 2", len(acceso))
	}
	all := strings.Join(acceso, "\n")
	for _, pdf := range [][]byte{doc.Document, opened.Document, opened.Certificate} {
		sum := sha256.Sum256(pdf)
		if want := fmt.Sprintf("[documento de %d bytes, sha256 %s]", len(pdf), hex.EncodeToString(sum[:])); !strings.Contains(all, want) {
			t.Errorf("no %q in the Acceso traces", want)
		}
		if strings.Contains(all, base64.StdEncoding.EncodeToString(pdf)[:40]) {
			t.Error("a document is in the trace in base64")
		}
	}
	for name, text := range traceFiles(t, dir) {
		for _, secret := range []string{"PRIVATE KEY", "BEGIN", sharedKit(t).Manifest.Password} {
			if strings.Contains(text, secret) {
				t.Errorf("%s holds %q", name, secret)
			}
		}
	}
}

// The trace must keep no document, whatever the shape the AEAT gives it:
// the parser of the broker accepts all of these.
func TestTraceKeepsNoDocumentInAnyShape(t *testing.T) {
	pdf := bytes.Repeat([]byte("%PDF-1.7 fictitious document "), 20)
	b64 := base64.StdEncoding.EncodeToString(pdf)
	sum := sha256.Sum256(pdf)
	placeholder := fmt.Sprintf("[documento de %d bytes, sha256 %s]", len(pdf), hex.EncodeToString(sum[:]))
	var lines []string
	for s := b64; len(s) > 0; {
		n := min(76, len(s))
		lines = append(lines, s[:n])
		s = s[n:]
	}
	indented := "\n      " + strings.Join(lines, "\n      ") + "\n    "
	spaced := strings.Join(lines, " \t ")
	cases := []struct {
		name     string
		response string
		want     string // in the trace; "" for no check
	}{
		{"one line", "<DocumentoPDF>" + b64 + "</DocumentoPDF>", "<DocumentoPDF>" + placeholder + "</DocumentoPDF>"},
		{"indented lines, with a prefix", "<ns2:DocumentoPDF>" + indented + "</ns2:DocumentoPDF>", "<ns2:DocumentoPDF>" + placeholder + "</ns2:DocumentoPDF>"},
		{"certificate in CDATA", "<CertificacionPDF><![CDATA[" + b64 + "]]></CertificacionPDF>", ""},
		{"cut before the closing tag", "<DocumentoPDF>" + b64[:len(b64)/2+1], ""},
		{"not base64", "<DocumentoPDF>" + b64[:len(b64)-3] + "</DocumentoPDF>", ""},
		{"spaces and tabs, in an element not known", "<Otro>" + spaced + "</Otro>", "<Otro>" + placeholder + "</Otro>"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			text := string(traceText(aeat.Exchange{Service: soap.ServiceAcceso, Response: []byte("<R>" + tc.response)}, time.Unix(0, 0)))
			if kept := lines[0][:32]; strings.Contains(text, kept) {
				t.Fatalf("the trace keeps the document:\n%.400s", text)
			}
			if tc.want != "" && !strings.Contains(text, tc.want) {
				t.Fatalf("want %q in the trace:\n%.400s", tc.want, text)
			}
		})
	}
}

func TestTraceKeepsTheTextAroundADocument(t *testing.T) {
	const subject = "<Concepto>Notificación de la resolución del procedimiento de comprobación limitada, ejercicio 2025.</Concepto>"
	b64 := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte("%PDF-1.7 "), 30))
	response := "<R>" + subject + "<DocumentoPDF>" + b64 + "</DocumentoPDF><CodRespuesta>00</CodRespuesta></R>"
	text := string(traceText(aeat.Exchange{Service: soap.ServiceAcceso, Response: []byte(response)}, time.Unix(0, 0)))
	for _, want := range []string{subject, "<CodRespuesta>00</CodRespuesta></R>"} {
		if !strings.Contains(text, want) {
			t.Fatalf("want %q in the trace:\n%s", want, text)
		}
	}
}

// The CSV of a document retrieves the document: the trace, which promises
// to hold no PDF, must not hold the way to one.
func TestTraceKeepsNoCSVOfADocument(t *testing.T) {
	const code = "PRUEBA0000000000003"
	cases := []struct {
		name     string
		response string
		want     string
	}{
		{"document", "<CSVDocumentoPDF>" + code + "</CSVDocumentoPDF>", "<CSVDocumentoPDF>" + soap.Redacted + "</CSVDocumentoPDF>"},
		{"certificate, with a prefix", "<ra:CSVCertificacionPDF>\n  " + code + "\n</ra:CSVCertificacionPDF>", "<ra:CSVCertificacionPDF>" + soap.Redacted + "</ra:CSVCertificacionPDF>"},
		{"in CDATA", "<CSVDocumentoPDF><![CDATA[" + code + "]]></CSVDocumentoPDF>", "<CSVDocumentoPDF>" + soap.Redacted + "</CSVDocumentoPDF>"},
		{"cut before the closing tag", "<CSVDocumentoPDF>" + code, "<CSVDocumentoPDF>" + soap.Redacted},
		{"empty", "<CSVDocumentoPDF></CSVDocumentoPDF>", "<CSVDocumentoPDF></CSVDocumentoPDF>"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			text := string(traceText(aeat.Exchange{Service: soap.ServiceConsulta, Response: []byte("<R>" + tc.response)}, time.Unix(0, 0)))
			if strings.Contains(text, code) || !strings.Contains(text, tc.want) {
				t.Fatalf("want %q and no code in the trace:\n%s", tc.want, text)
			}
		})
	}
}

// A response over the size limit is cut somewhere, maybe inside a
// document: the trace says its size and keeps none of it.
func TestTraceKeepsNothingOfAResponseOverTheLimit(t *testing.T) {
	ex := aeat.Exchange{Service: soap.ServiceAcceso, Status: 200, Err: fmt.Errorf("call: %w", aeat.ErrResponseTooLarge)}
	text := string(traceText(ex, time.Unix(0, 0)))
	want := fmt.Sprintf("[respuesta de más de %d bytes, no guardada]", aeat.MaxResponseBytes)
	if !strings.Contains(text, want) {
		t.Fatalf("want %q in the trace:\n%s", want, text)
	}
}

func TestTraceNamesTheResult(t *testing.T) {
	cases := []struct {
		name  string
		fault fakeaeat.Fault
		want  string // the end of the file name
	}{
		{"response code", fakeaeat.Fault{Operation: soap.ServiceConsulta, Kind: fakeaeat.FaultCode, Code: "07"}, "-consulta-07.txt"},
		{"HTTP 500", fakeaeat.Fault{Operation: soap.ServiceConsulta, Kind: fakeaeat.FaultHTTP500}, "-consulta-http-500.txt"},
		{"no answer", fakeaeat.Fault{Operation: soap.ServiceConsulta, Kind: fakeaeat.FaultNoAnswer}, "-consulta-network.txt"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			state := shortDir(t)
			s := setup{trace: true, env: map[string]string{EnvState: state}}
			if tc.fault.Kind == fakeaeat.FaultNoAnswer {
				s.timeout = "300ms" // only here: an answer must not have to be fast
			}
			h := start(t, s)
			if err := h.fake.SetFault(tc.fault); err != nil {
				t.Fatal(err)
			}
			if r := h.call(proto.VerbList, proto.ListArgs{}); r.OK {
				t.Fatal("the fault did not fail the list")
			}
			files := traceFiles(t, filepath.Join(state, TraceDirName))
			delete(files, TraceInfoFile)
			if len(files) != 1 {
				t.Fatalf("trace files %v", files)
			}
			for name, text := range files {
				if !strings.HasSuffix(name, tc.want) {
					t.Fatalf("name %q, want it to end in %q", name, tc.want)
				}
				if tc.fault.Kind == fakeaeat.FaultNoAnswer && (!strings.Contains(text, "http_status: none") || !strings.Contains(text, "error: ")) {
					t.Fatalf("no answer:\n%s", text)
				}
			}
		})
	}
}
