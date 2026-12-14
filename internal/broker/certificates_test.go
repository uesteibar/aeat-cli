package broker

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/uesteibar/aeat-cli/internal/aeat"
	"github.com/uesteibar/aeat-cli/internal/fakeaeat"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/soap"
)

// certificatesOn is the TOML that turns certificate requests on.
const certificatesOn = "[certificates]\nrequest = \"on\""

func TestARemoteCallerRequestsACertificate(t *testing.T) {
	_, caller := newKey(t, shortDir(t), "caller")
	s, nw := networkSetup(t, setup{extra: certificatesOn}, caller)
	h := start(t, s)
	conn, _ := dialTLS(t, nw.addr, &tls.Config{Certificates: []tls.Certificate{caller}})
	res := decode[proto.CertificateResult](t, roundTrip(t, conn, request(t, proto.VerbCertificatesRequest, proto.CertificateRequestArgs{Type: "irpf", Year: "2025"})))
	if res.Status != proto.CertificateIssued || res.Code != "G306" || len(res.Document) == 0 {
		t.Fatalf("result: %+v", res)
	}
	if entry := h.lastAudit(); entry["caller"] != "laptop/agent" || entry["verb"] != proto.VerbCertificatesRequest || entry["id"] != res.Reference {
		t.Fatalf("audit: %v", entry)
	}
}

func TestCertificatesRequestOffMakesNoCall(t *testing.T) {
	h := start(t, setup{})
	// The switch comes before the arguments: a bad type gets the same answer.
	for _, args := range []proto.CertificateRequestArgs{{Type: "corriente"}, {Type: "nope"}} {
		e := wantError(t, h.call(proto.VerbCertificatesRequest, args), proto.CodeCertificatesRequestOff)
		if !strings.Contains(e.Message, "sudo aeat config set certificates.request on") {
			t.Fatalf("error: %+v", e)
		}
	}
	if ops := h.operations(); len(ops) != 0 {
		t.Fatalf("calls to the AEAT: %v", ops)
	}
	entry := h.lastAudit()
	if entry["verb"] != proto.VerbCertificatesRequest || entry["result"] != proto.CodeCertificatesRequestOff {
		t.Fatalf("audit: %v", entry)
	}
	st := decode[proto.StatusResult](t, h.call(proto.VerbStatus, nil))
	p := decode[proto.PolicyResult](t, h.call(proto.VerbPolicy, nil))
	if st.Certificates != "off" || p.CertificatesRequest != "off" || p.CertificatesPerDay != 10 ||
		slices.Contains(p.Verbs, proto.VerbCertificatesRequest) || !slices.Contains(p.Verbs, proto.VerbCertificatesDownload) {
		t.Fatalf("status %+v, policy %+v", st, p)
	}
}

// holderFull is the NIF of the kit's RSA client, the broker's holder.
const holderFull = "00000001R"

// secretsOut fails when a secret is in any channel of the run: the
// audit log, the error log and every trace file of the state directory.
func secretsOut(t *testing.T, h *harness, state string, responses []proto.Response, holder string, traceSecrets ...string) {
	t.Helper()
	channels := map[string]string{"audit": h.audit.String(), "log": h.log.String()}
	filepath.WalkDir(state, func(path string, d fs.DirEntry, err error) error {
		// The trace info file names the holder for aeat trace export, by
		// design; it holds no exchange.
		if err != nil || d.IsDir() || filepath.Base(path) == CertificatesFile || filepath.Base(path) == TraceInfoFile {
			return err
		}
		b, _ := os.ReadFile(path)
		channels[path] = string(b)
		return nil
	})
	for name, text := range channels {
		for _, s := range append([]string{holder}, traceSecrets...) {
			if s != "" && strings.Contains(text, s) {
				t.Errorf("%s holds the secret %.4s…", name, s)
			}
		}
	}
	for i, r := range responses {
		b, _ := json.Marshal(r)
		if holder != "" && strings.Contains(string(b), holder) {
			t.Errorf("response %d holds the holder NIF", i)
		}
	}
}

func TestCertificatesRequestSavesNoSecret(t *testing.T) {
	state := shortDir(t)
	h := start(t, setup{extra: certificatesOn, trace: true, env: map[string]string{EnvState: state}})
	resp := h.call(proto.VerbCertificatesRequest, proto.CertificateRequestArgs{Type: "corriente"})
	res := decode[proto.CertificateResult](t, resp)
	made := h.fake.SedeRequests()
	if len(made) != 1 {
		t.Fatalf("%d requests at the fake", len(made))
	}
	if res.Type != "corriente" || res.Code != "G304" || res.Status != proto.CertificateIssued || res.Reference != made[0].Reference ||
		res.CSV != made[0].CSV || res.Office == "" || !bytes.HasPrefix(res.Document, []byte("%PDF")) {
		t.Fatalf("result %+v", res)
	}
	if _, err := time.Parse(time.RFC3339, res.RequestedAt); err != nil {
		t.Fatalf("requested_at %q", res.RequestedAt)
	}
	if got := made[0].Fields.Get("fTipoCertificado"); got != "G1" {
		t.Fatalf("sent type %s", got)
	}
	entry := h.lastAudit()
	if entry["verb"] != proto.VerbCertificatesRequest || entry["id"] != res.Reference || entry["certificate"] != "corriente" || entry["result"] != "ok" {
		t.Fatalf("audit: %v", entry)
	}
	traces, _ := os.ReadDir(filepath.Join(state, TraceDirName))
	if len(traces) == 0 {
		t.Fatal("no trace of the Sede calls")
	}
	secretsOut(t, h, state, []proto.Response{resp}, holderFull, made[0].CSV, made[0].DocumentCSV)
}

// A status query that shows the request but gives no PDF leaves a line that
// says why.
func TestAResultNotTakenLogsWhy(t *testing.T) {
	state := shortDir(t)
	h := start(t, setup{extra: certificatesOn, trace: true, env: map[string]string{EnvState: state}})
	if err := h.fake.SetFault(fakeaeat.Fault{Operation: aeat.ServiceSede, Kind: fakeaeat.FaultSedeProcessing, Count: 2}); err != nil {
		t.Fatal(err)
	}
	resp := h.call(proto.VerbCertificatesRequest, proto.CertificateRequestArgs{Type: "corriente"})
	res := decode[proto.CertificateResult](t, resp)
	if res.Status != proto.CertificatePending {
		t.Fatalf("result %+v", res)
	}
	want := "certificates: request " + res.Reference + ": not collected: state En tramitación\n"
	if log := h.log.String(); !strings.Contains(log, want) {
		t.Fatalf("log %q", log)
	}
	again := h.call(proto.VerbCertificatesDownload, proto.CertificateDownloadArgs{Reference: res.Reference})
	if got := decode[proto.CertificateResult](t, again); got.Status != proto.CertificatePending {
		t.Fatalf("download %+v", got)
	}
	want = "certificates: download " + res.Reference + ": not collected: state En tramitación\n"
	if log := h.log.String(); !strings.Contains(log, want) {
		t.Fatalf("log %q", log)
	}
	made := h.fake.SedeRequests()[0]
	secretsOut(t, h, state, []proto.Response{resp, again}, holderFull, made.CSV, made.DocumentCSV)
}

func TestCertificatesRequestChecksItsArgumentsBeforeAnyCall(t *testing.T) {
	h := start(t, setup{extra: certificatesOn})
	for _, args := range []proto.CertificateRequestArgs{
		{Type: "nope"},
		{Type: "irpf"},
		{Type: "irpf", Year: "25"},
		{Type: "corriente", Year: "2025"},
		{Type: "corriente", Purpose: "otra"},
		{Type: "contratistas", ContractorNIF: "12345678A"},
	} {
		wantError(t, h.call(proto.VerbCertificatesRequest, args), proto.CodeInvalidArgument)
	}
	if ops := h.operations(); len(ops) != 0 {
		t.Fatalf("calls to the AEAT: %v", ops)
	}
}

func TestCertificatesAreNotInPreproduction(t *testing.T) {
	h := start(t, setup{preprod: true, extra: certificatesOn})
	wantError(t, h.call(proto.VerbCertificatesRequest, proto.CertificateRequestArgs{Type: "corriente"}), proto.CodeNotInPreproduction)
	wantError(t, h.call(proto.VerbCertificatesDownload, proto.CertificateDownloadArgs{Reference: "20267000001"}), proto.CodeNotInPreproduction)
	if ops := h.operations(); len(ops) != 0 {
		t.Fatalf("calls to the AEAT: %v", ops)
	}
}

func TestCertificatesRequestLimitHoldsAcrossRestarts(t *testing.T) {
	clock := &testClock{}
	s := setup{clock: clock, extra: certificatesOn, env: map[string]string{EnvState: shortDir(t)}}
	h := start(t, s)
	for range proto.CertificatesPerDay {
		decode[proto.CertificateResult](t, h.call(proto.VerbCertificatesRequest, proto.CertificateRequestArgs{Type: "arrendadores"}))
	}
	e := wantError(t, h.call(proto.VerbCertificatesRequest, proto.CertificateRequestArgs{Type: "arrendadores"}), proto.CodeRateLimited)
	if e.Detail != proto.DetailCertificates || e.RetryAt == "" || e.RetryAfterSeconds < 23*3600 {
		t.Fatalf("error: %+v", e)
	}
	// The AEAT made one certificate and gave it again; each request counts.
	if n := len(h.fake.SedeRequests()); n != 1 {
		t.Fatalf("%d certificates at the AEAT", n)
	}
	again := start(t, s)
	wantError(t, again.call(proto.VerbCertificatesRequest, proto.CertificateRequestArgs{Type: "arrendadores"}), proto.CodeRateLimited)
	if ops := again.operations(); len(ops) != 0 {
		t.Fatalf("calls to the AEAT: %v", ops)
	}
	clock.advance(24*time.Hour + time.Second)
	decode[proto.CertificateResult](t, again.call(proto.VerbCertificatesRequest, proto.CertificateRequestArgs{Type: "arrendadores"}))
}

func TestAPendingCertificateIsDownloadedLaterEvenWithTheSwitchOff(t *testing.T) {
	state := shortDir(t)
	h := start(t, setup{extra: certificatesOn, env: map[string]string{EnvState: state}})
	if err := h.fake.SetFault(fakeaeat.Fault{Operation: aeat.ServiceSede, Kind: fakeaeat.FaultSedePending, Count: 1}); err != nil {
		t.Fatal(err)
	}
	var responses []proto.Response
	resp := h.call(proto.VerbCertificatesRequest, proto.CertificateRequestArgs{Type: "irpf", Year: "2025"})
	responses = append(responses, resp)
	res := decode[proto.CertificateResult](t, resp)
	if res.Status != proto.CertificatePending || res.Document != nil || res.Reference == "" {
		t.Fatalf("result %+v", res)
	}

	h.editConfig("request = \"on\"", "request = \"off\"")
	if err := h.broker.Reload(); err != nil {
		t.Fatal(err)
	}
	for _, args := range []proto.CertificateDownloadArgs{
		{Reference: "20269999999"},
		{Reference: res.Reference, Type: "corriente"},
		{Reference: res.Reference, Date: "2020-01-01"},
	} {
		resp := h.call(proto.VerbCertificatesDownload, args)
		responses = append(responses, resp)
		wantError(t, resp, proto.CodeNotFound)
	}
	wantError(t, h.call(proto.VerbCertificatesDownload, proto.CertificateDownloadArgs{Reference: "../x"}), proto.CodeInvalidArgument)
	before := len(h.fake.SedeRequests())
	resp = h.call(proto.VerbCertificatesDownload, proto.CertificateDownloadArgs{Reference: res.Reference, Type: "irpf"})
	responses = append(responses, resp)
	got := decode[proto.CertificateResult](t, resp)
	if got.Status != proto.CertificateIssued || got.Reference != res.Reference || got.Type != "irpf" || !bytes.HasPrefix(got.Document, []byte("%PDF")) {
		t.Fatalf("download %+v", got)
	}
	if len(h.fake.SedeRequests()) != before {
		t.Fatal("the download made a request")
	}
	// A new broker on the same state remembers the request. Its fake does
	// not show it, so the certificate is not ready there.
	again := start(t, setup{env: map[string]string{EnvState: state}})
	if got := decode[proto.CertificateResult](t, again.call(proto.VerbCertificatesDownload, proto.CertificateDownloadArgs{Reference: res.Reference})); got.Status != proto.CertificatePending {
		t.Fatalf("download from a new broker: %+v", got)
	}
	if info, err := os.Stat(filepath.Join(state, CertificatesFile)); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("records file: %v %v", info, err)
	}
	secretsOut(t, h, state, responses, holderFull, h.fake.SedeRequests()[0].CSV, h.fake.SedeRequests()[0].DocumentCSV)
}

func TestADeniedCertificateCarriesTheReason(t *testing.T) {
	h := start(t, setup{extra: certificatesOn})
	if err := h.fake.SetFault(fakeaeat.Fault{Operation: aeat.ServiceSede, Kind: fakeaeat.FaultSedeDenied, Code: fakeaeat.DenialDebts, Count: 1}); err != nil {
		t.Fatal(err)
	}
	res := decode[proto.CertificateResult](t, h.call(proto.VerbCertificatesRequest, proto.CertificateRequestArgs{Type: "corriente"}))
	if res.Status != proto.CertificateDenied || !strings.Contains(res.Reason, "deudas") || res.Reference == "" {
		t.Fatalf("result %+v", res)
	}
	if entry := h.lastAudit(); entry["result"] != proto.CertificateDenied {
		t.Fatalf("audit: %v", entry)
	}
}

// A denial that looks like success is denied, on the request and on every
// later download of it.
func TestADenialPDFIsDeniedOnRequestAndDownload(t *testing.T) {
	h := start(t, setup{extra: certificatesOn})
	if err := h.fake.SetFault(fakeaeat.Fault{Operation: aeat.ServiceSede, Kind: fakeaeat.FaultSedeDeniedPDF, Count: 1}); err != nil {
		t.Fatal(err)
	}
	res := decode[proto.CertificateResult](t, h.call(proto.VerbCertificatesRequest, proto.CertificateRequestArgs{Type: "arrendadores"}))
	if res.Status != proto.CertificateDenied || res.Reference == "" || len(res.Document) == 0 {
		t.Fatalf("result %+v", res)
	}
	if entry := h.lastAudit(); entry["result"] != proto.CertificateDenied {
		t.Fatalf("audit: %v", entry)
	}
	got := decode[proto.CertificateResult](t, h.call(proto.VerbCertificatesDownload, proto.CertificateDownloadArgs{Reference: res.Reference}))
	if got.Status != proto.CertificateDenied || !bytes.Equal(got.Document, res.Document) {
		t.Fatalf("download %+v", got)
	}
	if entry := h.lastAudit(); entry["result"] != proto.CertificateDenied {
		t.Fatalf("audit: %v", entry)
	}
}

// A request the AEAT refuses before the firma is an answer of the AEAT, not
// an unknown page. Nothing was sent, so it is not one of the requests of the
// day.
func TestARefusedRequestIsNotAnUnknownPageAndDoesNotCount(t *testing.T) {
	h := start(t, setup{extra: certificatesOn, env: map[string]string{EnvState: shortDir(t)}})
	args := proto.CertificateRequestArgs{Type: "resumen-190", Year: "2025"}
	for range proto.CertificatesPerDay {
		if err := h.fake.SetFault(fakeaeat.Fault{Operation: aeat.ServiceSede, Kind: fakeaeat.FaultSedeRefused, Count: 1}); err != nil {
			t.Fatal(err)
		}
		e := wantError(t, h.call(proto.VerbCertificatesRequest, args), proto.CodeCertificateRefused)
		if e.AEATMessage != fakeaeat.SedeTextNoReturn || !strings.Contains(e.Message, fakeaeat.SedeTextNoReturn) {
			t.Fatalf("error %+v", e)
		}
	}
	if entry := h.lastAudit(); entry["result"] != proto.CodeCertificateRefused || entry["certificate"] != "resumen-190" {
		t.Fatalf("audit: %v", entry)
	}
	if strings.Contains(h.audit.String(), `"event":"unexpected_page"`) {
		t.Fatal("a refusal is in the journal as an unknown page")
	}
	if res := decode[proto.CertificateResult](t, h.call(proto.VerbCertificatesRequest, args)); res.Status != proto.CertificateIssued {
		t.Fatalf("result %+v", res)
	}
}

func TestAnUnknownSedePageIsUnexpectedPage(t *testing.T) {
	h := start(t, setup{extra: certificatesOn})
	if err := h.fake.SetFault(fakeaeat.Fault{Operation: aeat.ServiceSede, Kind: fakeaeat.FaultSedeError, Count: 1}); err != nil {
		t.Fatal(err)
	}
	e := wantError(t, h.call(proto.VerbCertificatesRequest, proto.CertificateRequestArgs{Type: "corriente"}), proto.CodeUnexpectedPage)
	if !strings.Contains(e.AEATMessage, "Inténtelo de nuevo") {
		t.Fatalf("error %+v", e)
	}
	if err := h.fake.SetFault(fakeaeat.Fault{Operation: aeat.ServiceSede, Kind: fakeaeat.FaultSedeLabel, Count: 1}); err != nil {
		t.Fatal(err)
	}
	wantError(t, h.call(proto.VerbCertificatesRequest, proto.CertificateRequestArgs{Type: "corriente"}), proto.CodeUnexpectedPage)
	if n := len(h.fake.SedeRequests()); n != 0 {
		t.Fatalf("%d requests", n)
	}
}

// The error and the journal line say which step stopped.
func TestAnUnknownSedePageNamesItsStep(t *testing.T) {
	h := start(t, setup{extra: certificatesOn})
	fault := func(kind fakeaeat.FaultKind) {
		t.Helper()
		if err := h.fake.SetFault(fakeaeat.Fault{Operation: aeat.ServiceSede, Kind: kind, Count: 1}); err != nil {
			t.Fatal(err)
		}
	}
	corriente := proto.CertificateRequestArgs{Type: "corriente"}
	stopped := func(resp proto.Response, step, reference string) {
		t.Helper()
		e := wantError(t, resp, proto.CodeUnexpectedPage)
		if e.Step != step || e.ID != reference || e.Detail != proto.CodeUnexpectedPage {
			t.Fatalf("error %+v, want step %q of %q", e, step, reference)
		}
		if entry := h.lastAudit(); entry["result"] != proto.CodeUnexpectedPage || entry["step"] != step {
			t.Fatalf("audit: %v", entry)
		}
	}
	for _, tc := range []struct {
		kind fakeaeat.FaultKind
		step string
	}{
		{fakeaeat.FaultSedeLabel, "form"},
		{fakeaeat.FaultSedeNoFirma, "review"},
		{fakeaeat.FaultSedeAnswer, "answer"},
	} {
		fault(tc.kind)
		stopped(h.call(proto.VerbCertificatesRequest, corriente), tc.step, "")
	}

	// The status query and the PDF stop a download; a request that has its
	// reference is pending, not an error. Other types: a second corriente of
	// the day gives the first one again.
	res := decode[proto.CertificateResult](t, h.call(proto.VerbCertificatesRequest, proto.CertificateRequestArgs{Type: "irpf", Year: "2025"}))
	for _, tc := range []struct {
		kind fakeaeat.FaultKind
		step string
	}{
		{fakeaeat.FaultSedeStatus, "status"},
		{fakeaeat.FaultSedeCollect, "collect"},
	} {
		fault(tc.kind)
		stopped(h.call(proto.VerbCertificatesDownload, proto.CertificateDownloadArgs{Reference: res.Reference}), tc.step, res.Reference)
	}
	fault(fakeaeat.FaultSedeCollect)
	if res := decode[proto.CertificateResult](t, h.call(proto.VerbCertificatesRequest, proto.CertificateRequestArgs{Type: "censal"})); res.Status != proto.CertificatePending || res.Reference == "" {
		t.Fatalf("result %+v", res)
	}
	if entry := h.lastAudit(); entry["step"] != nil {
		t.Fatalf("audit: %v", entry)
	}
}

// The AEAT error page, HTTP 299, is an error of the AEAT with its text. The
// codes it gives for support stay out of the answer and the logs.
func TestTheAEATErrorPageOfACertificate(t *testing.T) {
	h := start(t, setup{extra: certificatesOn})
	fault := func(kind fakeaeat.FaultKind) {
		t.Helper()
		if err := h.fake.SetFault(fakeaeat.Fault{Operation: aeat.ServiceSede, Kind: kind, Count: 1}); err != nil {
			t.Fatal(err)
		}
	}
	noSupportCode := func(s string) {
		t.Helper()
		if strings.Contains(s, fakeaeat.SedeErrorCode) || strings.Contains(s, fakeaeat.SedeErrorRef) {
			t.Errorf("a support code in %s", s)
		}
	}
	answered := func(resp proto.Response, step, reference string) {
		t.Helper()
		e := wantError(t, resp, proto.CodeAEATError)
		if e.Step != step || e.ID != reference || e.Detail != proto.DetailSedeErrorPage || !strings.Contains(e.AEATMessage, fakeaeat.SedeTextErrorPage) {
			t.Fatalf("error %+v, want step %q of %q", e, step, reference)
		}
		noSupportCode(e.Message + e.AEATMessage)
		if entry := h.lastAudit(); entry["result"] != proto.CodeAEATError || entry["step"] != step {
			t.Fatalf("audit: %v", entry)
		}
	}

	fault(fakeaeat.FaultSedeAnswer299)
	answered(h.call(proto.VerbCertificatesRequest, proto.CertificateRequestArgs{Type: "censal"}), "answer", "")

	// A request that has its reference stays pending; the log says why.
	var pending proto.CertificateResult
	for _, tc := range []struct {
		kind fakeaeat.FaultKind
		step string
		args proto.CertificateRequestArgs
	}{
		{fakeaeat.FaultSedeStatus299, "status", proto.CertificateRequestArgs{Type: "irpf", Year: "2025"}},
		{fakeaeat.FaultSedeCollect299, "collect", proto.CertificateRequestArgs{Type: "corriente"}},
	} {
		before := len(h.log.String())
		fault(tc.kind)
		pending = decode[proto.CertificateResult](t, h.call(proto.VerbCertificatesRequest, tc.args))
		if pending.Status != proto.CertificatePending || pending.Reference == "" {
			t.Fatalf("result %+v", pending)
		}
		if log := h.log.String()[before:]; !strings.Contains(log, "step "+tc.step) || !strings.Contains(log, fakeaeat.SedeTextErrorPage) {
			t.Fatalf("log %s", log)
		}
		noSupportCode(h.log.String())
	}

	for _, tc := range []struct {
		kind fakeaeat.FaultKind
		step string
	}{
		{fakeaeat.FaultSedeStatus299, "status"},
		{fakeaeat.FaultSedeCollect299, "collect"},
	} {
		fault(tc.kind)
		answered(h.call(proto.VerbCertificatesDownload, proto.CertificateDownloadArgs{Reference: pending.Reference}), tc.step, pending.Reference)
	}
	noSupportCode(h.audit.String() + h.log.String())
	if strings.Contains(h.audit.String(), `"event":"unexpected_page"`) {
		t.Fatal("a known error page is in the journal as unknown")
	}

	// The same request is collected once the AEAT answers.
	res := decode[proto.CertificateResult](t, h.call(proto.VerbCertificatesDownload, proto.CertificateDownloadArgs{Reference: pending.Reference}))
	if res.Status != proto.CertificateIssued || len(res.Document) == 0 {
		t.Fatalf("result %+v", res)
	}
}

// An unknown page leaves one more journal line, with no value of the page.
func TestASimilarRequestOfTodayReturnsTheSameCertificate(t *testing.T) {
	state := shortDir(t)
	h := start(t, setup{extra: certificatesOn, trace: true, env: map[string]string{EnvState: state}})
	corriente := proto.CertificateRequestArgs{Type: "corriente"}
	first := decode[proto.CertificateResult](t, h.call(proto.VerbCertificatesRequest, corriente))

	resp := h.call(proto.VerbCertificatesRequest, corriente)
	res := decode[proto.CertificateResult](t, resp)
	if res.Status != proto.CertificateIssued || !res.Reused || res.Reference != "" || res.RequestedAt != "" ||
		res.Type != "corriente" || res.Code != "G304" || !bytes.Equal(res.Document, first.Document) {
		t.Fatalf("result %+v", res)
	}
	entry := h.lastAudit()
	if entry["certificate"] != "corriente" || entry["result"] != "ok" || entry["id"] != nil {
		t.Fatalf("audit: %v", entry)
	}
	secretsOut(t, h, state, []proto.Response{resp}, holderFull, h.fake.SedeRequests()[0].CSV)
}

func TestAnUnknownSedePageLeavesASkeletonInTheJournal(t *testing.T) {
	h := start(t, setup{extra: certificatesOn})
	fault := func(kind fakeaeat.FaultKind) {
		t.Helper()
		if err := h.fake.SetFault(fakeaeat.Fault{Operation: aeat.ServiceSede, Kind: kind, Count: 1}); err != nil {
			t.Fatal(err)
		}
	}
	seen := 0
	// line is the one journal line of an unknown page since the last call.
	line := func(step string) map[string]any {
		t.Helper()
		var lines []map[string]any
		for _, e := range h.auditEntries() {
			if e["event"] == "unexpected_page" {
				lines = append(lines, e)
			}
		}
		if len(lines) != seen+1 {
			t.Fatalf("%d lines of an unknown page, had %d", len(lines), seen)
		}
		seen++
		got := lines[len(lines)-1]
		if got["step"] != step || got["http_status"] != float64(http.StatusOK) || got["time"] == "" || got["length"].(float64) <= 0 ||
			got["certificate"] != "corriente" || !strings.HasPrefix(fmt.Sprint(got["content_type"]), "text/html") {
			t.Fatalf("line %v, want step %s", got, step)
		}
		return got
	}
	corriente := proto.CertificateRequestArgs{Type: "corriente"}

	fault(fakeaeat.FaultSedeAnswer)
	wantError(t, h.call(proto.VerbCertificatesRequest, corriente), proto.CodeUnexpectedPage)
	got := line("answer")
	if got["reason"] != "the answer to the corriente request is not the page of a request: an error block" || got["charset"] != "ISO-8859-15" ||
		!slices.Contains(got["rows"].([]any), any("Referencia")) || len(got["forms"].([]any)) != 1 ||
		!strings.Contains(fmt.Sprint(got["errors"]), "Inténtelo de nuevo") || !strings.HasPrefix(fmt.Sprint(got["skeleton"]), "<main id>") {
		t.Fatalf("line %v", got)
	}

	// A request that has its reference is pending, and still leaves the line.
	fault(fakeaeat.FaultSedeCollect)
	res := decode[proto.CertificateResult](t, h.call(proto.VerbCertificatesRequest, proto.CertificateRequestArgs{Type: "corriente", Purpose: "subvenciones"}))
	if res.Status != proto.CertificatePending {
		t.Fatalf("result %+v", res)
	}
	line("collect")
	fault(fakeaeat.FaultSedeStatus)
	wantError(t, h.call(proto.VerbCertificatesDownload, proto.CertificateDownloadArgs{Reference: res.Reference}), proto.CodeUnexpectedPage)
	line("status")

	// A good request leaves none.
	decode[proto.CertificateResult](t, h.call(proto.VerbCertificatesRequest, corriente))
	journal := h.audit.String() + h.log.String()
	if n := strings.Count(journal, `"event":"unexpected_page"`); n != seen {
		t.Fatalf("%d lines, want %d", n, seen)
	}
	for _, made := range h.fake.SedeRequests()[:2] {
		for _, secret := range []string{made.CSV, holderFull, "ESPAÑOL", "JUAN", made.At.In(soap.Madrid).Format("02-01-2006")} {
			if strings.Contains(journal, secret) {
				t.Errorf("the journal holds %.4s…", secret)
			}
		}
	}
	// The first request has no reference in the audit: it was never known.
	if first := h.fake.SedeRequests()[0].Reference; strings.Contains(journal, first) {
		t.Errorf("the journal holds the reference of the page")
	}
}

func TestCertificatesRequestOnShowsInStatusAndPolicy(t *testing.T) {
	h := start(t, setup{extra: certificatesOn})
	st := decode[proto.StatusResult](t, h.call(proto.VerbStatus, nil))
	p := decode[proto.PolicyResult](t, h.call(proto.VerbPolicy, nil))
	if st.Certificates != "on" || p.CertificatesRequest != "on" || !slices.Contains(p.Verbs, proto.VerbCertificatesRequest) {
		t.Fatalf("status %+v, policy %+v", st, p)
	}
}
