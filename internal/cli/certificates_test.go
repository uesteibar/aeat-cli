package cli_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/uesteibar/aeat-cli/internal/aeat"
	"github.com/uesteibar/aeat-cli/internal/broker"
	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/devinstance"
	"github.com/uesteibar/aeat-cli/internal/fakeaeat"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/sede"
)

// certificateFile is the JSON result of certificates request and download.
type certificateFile struct {
	Type        string `json:"type"`
	Code        string `json:"code"`
	Reference   string `json:"reference"`
	RequestedAt string `json:"requested_at"`
	Office      string `json:"office"`
	CSV         string `json:"csv"`
	Status      string `json:"status"`
	File        string `json:"file"`
	Reused      bool   `json:"reused"`
}

// certificateTypes is the JSON result of certificates types.
type certificateTypes struct {
	Types []certificateType `json:"types"`
}

type certificateType struct {
	Name  string `json:"name"`
	Code  string `json:"code"`
	Help  string `json:"help"`
	Flags []struct {
		Flag     string   `json:"flag"`
		Required bool     `json:"required"`
		Boolean  bool     `json:"boolean"`
		Values   []string `json:"values"`
		Help     string   `json:"help"`
	} `json:"flags"`
}

// The dev clock of the broker: every request is of this day.
const (
	certificateDay = "20261201"
	certificateAt  = "2026-12-01T10:00:00+01:00"
	fakeOffice     = "DELEGACION DE PRUEBA DE LA AEAT"
)

func certificatesOn(t *testing.T, s devinstance.Settings) *devinstance.Local {
	t.Helper()
	s.Certificates = config.CertificatesRequestOn
	return start(t, s)
}

func sedeFault(t *testing.T, l *devinstance.Local, kind fakeaeat.FaultKind, code string) {
	t.Helper()
	if err := l.Fake.SetFault(fakeaeat.Fault{Operation: aeat.ServiceSede, Kind: kind, Code: code, Count: 1}); err != nil {
		t.Fatal(err)
	}
}

func sedeCalls(l *devinstance.Local) int {
	n := 0
	for _, c := range l.Fake.Calls() {
		if c.Operation == aeat.ServiceSede {
			n++
		}
	}
	return n
}

// lastReference is the reference of the last request the fake answered.
func lastReference(t *testing.T, l *devinstance.Local) string {
	t.Helper()
	reqs := l.Fake.SedeRequests()
	if len(reqs) == 0 {
		t.Fatal("the fake got no request")
	}
	return reqs[len(reqs)-1].Reference
}

func wantPDF(t *testing.T, path string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil || !bytes.HasPrefix(b, []byte("%PDF")) {
		t.Fatalf("%s: %v", path, err)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Fatalf("%s: mode %v", path, info.Mode())
	}
}

func TestCertificatesRequestSavesThePDF(t *testing.T) {
	l := certificatesOn(t, devinstance.Settings{})
	c := callerOf(t, l.Dir.Client())
	out := t.TempDir()

	res := decodeResult[certificateFile](t, c.run("certificates", "request", "irpf", "--year", "2025", "--out", out, "--json").response(t))
	want := filepath.Join(out, "irpf-"+certificateDay+"-"+res.Reference+".pdf")
	if res.Type != "irpf" || res.Code != "G306" || res.Status != proto.CertificateIssued || res.File != want ||
		res.RequestedAt != certificateAt || res.Office != fakeOffice || res.Reference == "" {
		t.Fatalf("json: %+v", res)
	}
	wantPDF(t, want)

	r := c.run("certificates", "request", "corriente", "--out", out, "--lang", "en")
	wantExit(t, r, 0)
	ref := lastReference(t, l)
	path := filepath.Join(out, "corriente-"+certificateDay+"-"+ref+".pdf")
	wantPDF(t, path)
	for _, s := range []string{"corriente", ref, fakeOffice, path} {
		if !strings.Contains(r.out, s) {
			t.Fatalf("no %q in:\n%s", s, r.out)
		}
	}
	wantExit(t, c.run("certificates", "request", "residencia", "--country", "francia", "--out", out), 0)

	// The broker checks the arguments before any Sede call.
	before := sedeCalls(l)
	for _, args := range [][]string{
		{"certificates", "request", "irpf"},
		{"certificates", "request", "nope"},
		{"certificates", "request", "corriente", "--purpose", "otra"},
		{"certificates", "request", "corriente", "--year", "2025"},
		{"certificates", "request"},
		{"certificates", "request", "corriente", "extra"},
	} {
		wantExit(t, c.run(append(args, "--out", out)...), proto.ExitUsage)
	}
	wantExit(t, c.run("certificates", "request", "corriente", "--out", filepath.Join(out, "missing")), proto.ExitUsage)
	if n := sedeCalls(l); n != before {
		t.Fatalf("%d Sede calls for refused arguments", n-before)
	}
	if entries, _ := os.ReadDir(out); len(entries) != 3 {
		t.Fatalf("files: %v", entries)
	}
}

func TestASimilarRequestOfTodaySavesTheSameCertificate(t *testing.T) {
	l := certificatesOn(t, devinstance.Settings{})
	c := callerOf(t, l.Dir.Client())
	out := t.TempDir()
	wantExit(t, c.run("certificates", "request", "corriente", "--out", out), 0)
	today := filepath.Join(out, "corriente-"+certificateDay+"-today.pdf")

	r := c.run("certificates", "request", "corriente", "--out", out)
	wantExit(t, r, 0)
	wantPDF(t, today)
	if !strings.HasPrefix(r.out, "✓ La AEAT ya había expedido hoy un certificado igual; este es ese mismo.\n") ||
		!strings.Contains(r.out, today) {
		t.Fatalf("reused:\n%s", r.out)
	}

	// Never over a file, and there is no reference to get it again with.
	r = c.run("certificates", "request", "corriente", "--out", out, "--lang", "en")
	wantExit(t, r, proto.ExitUsage)
	if !strings.Contains(r.err, today) || strings.Contains(r.err, "certificates download") {
		t.Fatalf("file exists:\n%s", r.err)
	}

	other := t.TempDir()
	r = c.run("certificates", "request", "corriente", "--out", other, "--lang", "en")
	wantExit(t, r, 0)
	if !strings.HasPrefix(r.out, "✓ The AEAT had already issued the same certificate today; this is that one.\n") {
		t.Fatalf("reused:\n%s", r.out)
	}
	res := decodeResult[certificateFile](t, c.run("certificates", "request", "corriente", "--out", t.TempDir(), "--json").response(t))
	if !res.Reused || res.Status != proto.CertificateIssued || res.Reference != "" || res.RequestedAt != "" ||
		res.Type != "corriente" || res.Code != "G304" || !strings.HasSuffix(res.File, "corriente-"+certificateDay+"-today.pdf") {
		t.Fatalf("json: %+v", res)
	}
}

func TestCertificatesRequestOff(t *testing.T) {
	l := start(t, devinstance.Settings{})
	c := callerOf(t, l.Dir.Client())
	r := c.run("certificates", "request", "corriente", "--lang", "en")
	wantExit(t, r, proto.ExitDenied)
	if r.err != "✗ Certificate requests are off on this broker.\n"+
		"→ sudo aeat config set certificates.request on\n" {
		t.Fatalf("off:\n%q", r.err)
	}
	// download reads only: the switch does not stop it.
	wantExit(t, c.run("certificates", "download", "20267000001"), proto.ExitNotFound)
	if n := sedeCalls(l); n != 0 {
		t.Fatalf("%d Sede calls", n)
	}
}

func TestAPendingCertificateIsDownloadedLater(t *testing.T) {
	l := certificatesOn(t, devinstance.Settings{})
	c := callerOf(t, l.Dir.Client())
	out := t.TempDir()

	sedeFault(t, l, fakeaeat.FaultSedePending, "")
	r := c.run("certificates", "request", "corriente", "--out", out, "--lang", "en")
	wantExit(t, r, 0)
	ref := lastReference(t, l)
	if !strings.HasPrefix(r.out, "! Requested, not issued yet · reference "+ref+"\n") ||
		!strings.HasSuffix(r.out, "→ aeat certificates download "+ref+" --type corriente\n") {
		t.Fatalf("pending:\n%s", r.out)
	}
	if entries, _ := os.ReadDir(out); len(entries) != 0 {
		t.Fatalf("files of a pending request: %v", entries)
	}

	sedeFault(t, l, fakeaeat.FaultSedePending, "")
	res := decodeResult[certificateFile](t, c.run("certificates", "request", "irpf", "--year", "2025", "--out", out, "--json").response(t))
	if res.Status != proto.CertificatePending || res.File != "" || res.Reference == "" {
		t.Fatalf("pending json: %+v", res)
	}

	r = c.run("certificates", "download", ref, "--out", out, "--lang", "en")
	wantExit(t, r, 0)
	path := filepath.Join(out, "corriente-"+certificateDay+"-"+ref+".pdf")
	wantPDF(t, path)
	got := decodeResult[certificateFile](t, c.run("certificates", "download", res.Reference, "--type", "irpf", "--date", "2026-12-01", "--out", out, "--json").response(t))
	if got.Status != proto.CertificateIssued || got.File != filepath.Join(out, "irpf-"+certificateDay+"-"+res.Reference+".pdf") || got.Code != "G306" {
		t.Fatalf("download json: %+v", got)
	}

	// Never over a file; the hint says how to get it again.
	r = c.run("certificates", "download", ref, "--out", out, "--lang", "en")
	wantExit(t, r, proto.ExitUsage)
	if !strings.Contains(r.err, path) || !strings.Contains(r.err, "aeat certificates download "+ref+" --out") {
		t.Fatalf("file exists:\n%s", r.err)
	}
	r = c.run("certificates", "download", "20269999999", "--out", out, "--lang", "en")
	wantExit(t, r, proto.ExitNotFound)
	if !strings.Contains(r.err, "20269999999") {
		t.Fatalf("not found:\n%s", r.err)
	}
	wantExit(t, c.run("certificates", "download", ref, "--type", "irpf", "--out", t.TempDir()), proto.ExitNotFound)
	wantExit(t, c.run("certificates", "download", ref, "--date", "1-12-2026", "--out", t.TempDir()), proto.ExitUsage)
	wantExit(t, c.run("certificates", "download", "--out", out), proto.ExitUsage)
}

func TestADeniedCertificateIsSavedAndReported(t *testing.T) {
	l := certificatesOn(t, devinstance.Settings{})
	c := callerOf(t, l.Dir.Client())
	out := t.TempDir()

	sedeFault(t, l, fakeaeat.FaultSedeDenied, fakeaeat.DenialDebts)
	r := c.run("certificates", "request", "corriente", "--out", out, "--json")
	wantExit(t, r, proto.ExitAEAT)
	ref := lastReference(t, l)
	path := filepath.Join(out, "corriente-"+certificateDay+"-"+ref+"-denegado.pdf")
	e := r.response(t).Error
	if e == nil || e.Code != proto.CodeCertificateDenied || e.ID != ref || !strings.Contains(e.AEATMessage, "deudas") || !strings.Contains(e.Message, path) {
		t.Fatalf("denied json: %+v", e)
	}
	wantPDF(t, path) // a refusal is a document too

	sedeFault(t, l, fakeaeat.FaultSedeDenied, fakeaeat.DenialReturns)
	r = c.run("certificates", "request", "corriente", "--out", out, "--lang", "en")
	wantExit(t, r, proto.ExitAEAT)
	ref = lastReference(t, l)
	if !strings.HasPrefix(r.err, "✗ The AEAT refused the certificate corriente · reference "+ref+"\n") || !strings.Contains(r.err, "declaraciones") ||
		!strings.Contains(r.err, filepath.Join(out, "corriente-"+certificateDay+"-"+ref+"-denegado.pdf")) {
		t.Fatalf("denied:\n%s", r.err)
	}
}

// deniedResult is the result that comes beside the error of a denial.
func deniedResult(t *testing.T, r result) (got struct{ Result, Status, Type, Reference, File string }) {
	t.Helper()
	wantExit(t, r, proto.ExitAEAT)
	resp := r.response(t)
	if resp.OK || resp.Error == nil || resp.Error.Code != proto.CodeCertificateDenied {
		t.Fatalf("denied: %s", r.out)
	}
	if err := json.Unmarshal(resp.Result, &got); err != nil {
		t.Fatalf("result: %v: %s", err, r.out)
	}
	return got
}

// The AEAT can issue a request whose PDF is the denial: only the PDF says so.
func TestADenialThatLooksLikeSuccessIsReportedAsDenied(t *testing.T) {
	l := certificatesOn(t, devinstance.Settings{})
	c := callerOf(t, l.Dir.Client())
	out := t.TempDir()
	request := func(args ...string) result {
		return c.run(append([]string{"certificates"}, args...)...)
	}

	sedeFault(t, l, fakeaeat.FaultSedeDeniedPDF, "")
	r := request("request", "arrendadores", "--out", out)
	wantExit(t, r, proto.ExitAEAT)
	ref := lastReference(t, l)
	path := filepath.Join(out, "arrendadores-"+certificateDay+"-"+ref+"-denegado.pdf")
	want := "✗ La AEAT ha denegado el certificado arrendadores · referencia " + ref + "\n  El motivo está en el PDF: " + path + "\n"
	if r.err != want || r.out != "" {
		t.Fatalf("es:\n%q\nwant\n%q", r.out+r.err, want)
	}
	wantPDF(t, path)

	got := deniedResult(t, request("download", ref, "--out", t.TempDir(), "--json"))
	if got.Result != proto.CertificateDenied || got.Status != proto.CertificateDenied || got.Reference != ref || got.Type != "arrendadores" ||
		filepath.Base(got.File) != filepath.Base(path) {
		t.Fatalf("download: %+v", got)
	}
	wantPDF(t, got.File)

	// The same request again that day: the AEAT offers the same PDF.
	again := t.TempDir()
	got = deniedResult(t, request("request", "arrendadores", "--out", again, "--json"))
	if got.Result != proto.CertificateDenied || got.Reference != "" || got.File != filepath.Join(again, "arrendadores-"+certificateDay+"-today-denegado.pdf") {
		t.Fatalf("reused: %+v", got)
	}
	wantPDF(t, got.File)
}

func TestARefusedCertificateRequestSaysWhyAndThatNothingWasSent(t *testing.T) {
	l := certificatesOn(t, devinstance.Settings{})
	c := callerOf(t, l.Dir.Client())
	request := func(flags ...string) result {
		sedeFault(t, l, fakeaeat.FaultSedeRefused, "")
		r := c.run(append([]string{"certificates", "request", "resumen-190", "--year", "2025", "--out", t.TempDir()}, flags...)...)
		wantExit(t, r, proto.ExitAEAT)
		return r
	}
	if r := request("--lang", "es"); r.err != "✗ La AEAT no expide este certificado: No consta declaración.\n  No se ha enviado nada.\n" || r.out != "" {
		t.Fatalf("es:\n%s%s", r.out, r.err)
	}
	if r := request("--lang", "en"); r.err != "✗ The AEAT does not issue this certificate: No consta declaración.\n  Nothing was sent.\n" {
		t.Fatalf("en:\n%s", r.err)
	}
	e := request("--lang", "es", "--json").response(t).Error
	if e == nil || e.Code != proto.CodeCertificateRefused || e.AEATMessage != fakeaeat.SedeTextNoReturn ||
		e.Message != "La AEAT no expide este certificado: No consta declaración.\nNo se ha enviado nada." {
		t.Fatalf("json: %+v", e)
	}
}

func TestAnUnknownSedePageBeforeTheFirmaSaysNothingWasSent(t *testing.T) {
	l := certificatesOn(t, devinstance.Settings{})
	c := callerOf(t, l.Dir.Client())
	request := func(lang string) result {
		r := c.run("certificates", "request", "corriente", "--out", t.TempDir(), "--lang", lang)
		wantExit(t, r, proto.ExitAEAT)
		return r
	}
	sedeFault(t, l, fakeaeat.FaultSedeLabel, "")
	r := request("es")
	if !strings.HasPrefix(r.err, "✗ La página de la Sede no es como aeat la conoce (paso: formulario). No se ha enviado nada.\n") || strings.Contains(r.err, "→") {
		t.Fatalf("form:\n%s", r.err)
	}
	sedeFault(t, l, fakeaeat.FaultSedeError, "")
	r = request("en")
	if !strings.HasPrefix(r.err, "✗ The Sede page is not as aeat knows it (step: review). Nothing was sent.\n") ||
		!strings.Contains(lineWith(r.err, "  The AEAT says:"), "Inténtelo de nuevo") {
		t.Fatalf("review:\n%s", r.err)
	}
	sedeFault(t, l, fakeaeat.FaultSedeError, "")
	e := c.run("certificates", "request", "corriente", "--out", t.TempDir(), "--lang", "en", "--json").response(t).Error
	if e == nil || e.Code != proto.CodeUnexpectedPage || e.Detail != proto.CodeUnexpectedPage || e.Step != sede.StepReview ||
		e.AEATMessage == "" || !strings.Contains(e.Message, "review") {
		t.Fatalf("json: %+v", e)
	}
}

func TestAnUnknownSedePageAfterTheFirmaSaysWhatToDo(t *testing.T) {
	l := certificatesOn(t, devinstance.Settings{})
	c := callerOf(t, l.Dir.Client())
	out := t.TempDir()

	// No reference: only the Sede can say whether the request is there.
	sedeFault(t, l, fakeaeat.FaultSedeAnswer, "")
	r := c.run("certificates", "request", "corriente", "--out", out, "--lang", "es")
	wantExit(t, r, proto.ExitAEAT)
	if !strings.HasPrefix(r.err, "✗ La AEAT ha recibido la petición, pero su respuesta no es como aeat la conoce (paso: respuesta).\n") ||
		!strings.Contains(r.err, "  Comprueba en la Sede si la petición está registrada antes de repetirla.\n") || strings.Contains(r.err, "→") {
		t.Fatalf("answer:\n%s", r.err)
	}

	wantExit(t, c.run("certificates", "request", "censal", "--out", out), 0)
	ref := lastReference(t, l)
	sedeFault(t, l, fakeaeat.FaultSedeStatus, "")
	r = c.run("certificates", "download", ref, "--out", t.TempDir(), "--lang", "en")
	wantExit(t, r, proto.ExitAEAT)
	if !strings.HasPrefix(r.err, "✗ The AEAT received the request, but its answer is not as aeat knows it (step: status query).\n") ||
		!strings.Contains(r.err, "→ aeat certificates download "+ref+"\n") || strings.Contains(r.err, "registered") {
		t.Fatalf("status:\n%s", r.err)
	}
	sedeFault(t, l, fakeaeat.FaultSedeCollect, "")
	e := c.run("certificates", "download", ref, "--out", t.TempDir(), "--json").response(t).Error
	if e == nil || e.Step != sede.StepCollect || e.ID != ref || !strings.Contains(e.Message, "aeat certificates download "+ref) {
		t.Fatalf("collect json: %+v", e)
	}
}

func TestTheErrorPageOfTheSedeShowsWhatTheAEATSays(t *testing.T) {
	l := certificatesOn(t, devinstance.Settings{})
	c := callerOf(t, l.Dir.Client())
	said := func(s string) {
		t.Helper()
		if !strings.Contains(s, fakeaeat.SedeTextErrorPage) || strings.Contains(s, fakeaeat.SedeErrorCode) || strings.Contains(s, fakeaeat.SedeErrorRef) {
			t.Fatalf("message:\n%s", s)
		}
	}

	// No reference: only the Sede can say whether the request is there.
	sedeFault(t, l, fakeaeat.FaultSedeAnswer299, "")
	r := c.run("certificates", "request", "corriente", "--out", t.TempDir(), "--lang", "es")
	wantExit(t, r, proto.ExitAEAT)
	said(r.err)
	if !strings.HasPrefix(r.err, "✗ La Sede de la AEAT ha respondido con una página de error (paso: respuesta).\n") ||
		!strings.Contains(r.err, "  Comprueba en la Sede si la petición está registrada antes de repetirla.\n") {
		t.Fatalf("answer:\n%s", r.err)
	}

	wantExit(t, c.run("certificates", "request", "censal", "--out", t.TempDir()), 0)
	ref := lastReference(t, l)
	sedeFault(t, l, fakeaeat.FaultSedeStatus299, "")
	r = c.run("certificates", "download", ref, "--out", t.TempDir(), "--lang", "en")
	wantExit(t, r, proto.ExitAEAT)
	said(r.err)
	if !strings.HasPrefix(r.err, "✗ The AEAT Sede answered with an error page (step: status query).\n") ||
		!strings.Contains(r.err, "→ aeat certificates download "+ref+"\n") {
		t.Fatalf("status:\n%s", r.err)
	}
	sedeFault(t, l, fakeaeat.FaultSedeCollect299, "")
	e := c.run("certificates", "download", ref, "--out", t.TempDir(), "--json").response(t).Error
	if e == nil || e.Code != proto.CodeAEATError || e.Step != sede.StepCollect || e.ID != ref {
		t.Fatalf("collect json: %+v", e)
	}
	said(e.AEATMessage)
}

func TestCertificateTypes(t *testing.T) {
	c := callerOf(t, t.TempDir()) // no broker: the table is in the CLI
	r := c.run("certificates", "types")
	wantExit(t, r, 0)
	for _, name := range sede.Names() {
		if lineWith(r.out, name) == "" {
			t.Fatalf("no %s in:\n%s", name, r.out)
		}
	}
	en := c.run("certificates", "types", "--lang", "en")
	typeLine := func(out, name string) string {
		for _, l := range strings.Split(out, "\n") {
			if strings.HasPrefix(l, name+" ") {
				return l
			}
		}
		t.Fatalf("no line of %s in:\n%s", name, out)
		return ""
	}
	for _, ty := range sede.Types {
		if strings.Contains(typeLine(r.out, ty.Name), ty.Help) {
			t.Errorf("%s: the Spanish text has the English description %q", ty.Name, ty.Help)
		}
		if !strings.Contains(typeLine(en.out, ty.Name), ty.Help) {
			t.Errorf("%s: the English text lacks %q", ty.Name, ty.Help)
		}
	}
	res := decodeResult[certificateTypes](t, c.run("certificates", "types", "--json").response(t))
	if len(res.Types) != len(sede.Types) {
		t.Fatalf("%d types", len(res.Types))
	}
	for i, ty := range sede.Types {
		if res.Types[i].Help != ty.Help {
			t.Errorf("%s: JSON help %q, want the English %q", ty.Name, res.Types[i].Help, ty.Help)
		}
	}
	corriente := res.Types[slices.IndexFunc(res.Types, func(x certificateType) bool { return x.Name == "corriente" })]
	if corriente.Code != "G304" || len(corriente.Flags) != 1 || corriente.Flags[0].Flag != "--purpose" ||
		corriente.Flags[0].Required || !slices.Contains(corriente.Flags[0].Values, "generico") {
		t.Fatalf("corriente: %+v", corriente)
	}
}

// TestCertificatesKeepTracesAndLogsRedacted runs requests, a pending
// request and its download, and a refusal, with the trace on, and verifies
// that the holder's full NIF stays out of all output, logs and traces, and
// that the CSV stays out of the broker log, audit journal and trace files.
func TestCertificatesKeepTracesAndLogsRedacted(t *testing.T) {
	l := certificatesOn(t, devinstance.Settings{Trace: true})
	c := callerOf(t, l.Dir.Client())
	var cliOut, logAndTrace strings.Builder
	run := func(args ...string) {
		r := c.run(append(args, "--out", t.TempDir())...)
		cliOut.WriteString(r.out + r.err)
	}
	run("certificates", "request", "corriente")
	run("certificates", "request", "irpf", "--year", "2025", "--json")
	sedeFault(t, l, fakeaeat.FaultSedePending, "")
	run("certificates", "request", "residencia", "--country", "francia", "--json")
	pending := lastReference(t, l)
	run("certificates", "download", pending)
	run("certificates", "download", pending, "--json")
	sedeFault(t, l, fakeaeat.FaultSedeDenied, fakeaeat.DenialBoth)
	run("certificates", "request", "censal", "--json")
	// The same certificate again today: the AEAT gives the earlier PDF.
	run("certificates", "request", "corriente", "--json")
	run("certificates", "request", "corriente")

	for _, p := range []string{l.Dir.BrokerLog(), l.Dir.Audit()} {
		b, _ := os.ReadFile(p)
		logAndTrace.Write(b)
	}
	dir := filepath.Join(l.Dir.State(), broker.TraceDirName)
	traces, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	sedeTraces := 0
	for _, e := range traces {
		if e.Name() == broker.TraceInfoFile { // names the holder for trace export, by design
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(b, []byte("/wlpl/")) {
			sedeTraces++
		}
		logAndTrace.Write(b)
	}
	if sedeTraces < 10 {
		t.Fatalf("%d Sede exchanges in the trace", sedeTraces)
	}
	reqs := l.Fake.SedeRequests()
	if len(reqs) != 4 {
		t.Fatalf("%d requests", len(reqs))
	}
	for _, req := range reqs {
		if req.CSV == "" || strings.Contains(logAndTrace.String(), req.CSV) {
			t.Errorf("the CSV of %s is in logs or traces", req.Reference)
		}
	}
	if strings.Contains(cliOut.String()+logAndTrace.String(), fullNIF) {
		t.Error("the full NIF of the holder is visible")
	}
}
