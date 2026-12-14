package main

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/uesteibar/aeat-cli/internal/aeat"
	"github.com/uesteibar/aeat-cli/internal/client"
	"github.com/uesteibar/aeat-cli/internal/fakeaeat"
	"github.com/uesteibar/aeat-cli/internal/i18n"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/setup"
)

const (
	keyCertificates = "certificates.request"
	switchOn        = "on"
)

// certificateRequests are the three sample certificate requests: each saves a PDF.
var certificateRequests = [][]string{
	{"corriente"},
	{"irpf", "--year", yearIncome},
	{"residencia", "--country", "francia"},
}

// savedCertificate is the part of the --json result the scenarios read.
type savedCertificate struct {
	Type      string `json:"type"`
	Reference string `json:"reference"`
	CSV       string `json:"csv"`
	Status    string `json:"status"`
	File      string `json:"file"`
	Reused    bool   `json:"reused"`
	Result    string `json:"result"`
}

// requestCertificate runs one certificates request as user on m and checks
// that the PDF is on m.
func (s *sc) requestCertificate(m *box, user, out string, args []string, outputs *[]result) savedCertificate {
	res := m.aeat(user, append(append([]string{"certificates", "request"}, args...), "--out", out, jsonFlag)...)
	*outputs = append(*outputs, res)
	var c savedCertificate
	if s.decode(res, &c) {
		head, _ := m.quiet("head", "-c", fmt.Sprint(len(pdfMagic)), c.File)
		s.check(c.Status == proto.CertificateIssued && c.CSV != "" && head == pdfMagic, "%s is issued with CSV and %s is a PDF", args[0], filepath.Base(c.File))
	}
	return c
}

// certificates: setup keeps requests off (Enter at the question), a request
// is refused with nothing at the Sede; root turns them on, the caller gets
// three PDFs, a request the AEAT refuses does not count, a denial is not a
// certificate, and the 11th request of the day is rate_limited.
func certificates(s *sc) {
	m := s.machine("", machineOptions{fake: true})
	f := m.startFake()
	m.cert(fakeaeat.ClientRSA)
	res := m.setup([]string{password}, setupFlags(f, "--caller", userAgent, "--comparecer", comparecerOff)...)
	if !s.ok(res, "setup") {
		m.journal()
		s.fatal("setup failed")
	}
	en := i18n.EN.S()
	s.check(strings.Contains(res.stdout, en.CertificatesQuestion) &&
		strings.Contains(res.stdout, fmt.Sprintf(en.CertificatesChosen, en.ComparecerDenied)),
		"setup asked about certificate requests; Enter kept them off")
	m.sh("cat " + setup.ConfigPath)
	out := "/home/" + userAgent + "/certificates"
	m.as(userAgent, "mkdir", "-p", out)
	m.calls(f)

	var outputs []result
	off := m.aeat(userAgent, "certificates", "request", "corriente", "--out", out, jsonFlag)
	outputs = append(outputs, off)
	s.refused(off, proto.CodeCertificatesRequestOff, "requests are off after the default answer")
	m.aeat(userAgent, "certificates", "request", "corriente", "--out", out)
	s.check(m.calls(f)[aeat.ServiceSede] == 0, "no Sede call reached the fake AEAT")
	var policy proto.PolicyResult
	if s.decode(m.aeat(userAgent, "policy", jsonFlag), &policy) {
		s.check(policy.CertificatesRequest == comparecerOff, "policy: certificate requests are off")
	}

	s.note("root turns certificate requests on")
	s.failed(m.aeat(userAgent, "config", "set", keyCertificates, switchOn), "agent cannot turn them on")
	s.ok(m.aeat(userRoot, "config", "set", keyCertificates, switchOn), "root turns them on")
	var first savedCertificate
	for i, args := range certificateRequests {
		c := s.requestCertificate(m, userAgent, out, args, &outputs)
		if i == 0 {
			first = c
		}
	}
	m.as(userAgent, "ls", "-l", out)
	s.check(m.calls(f)[aeat.ServiceSede] > 0, "the requests reached the Sede of the fake AEAT")
	text := m.aeat(userAgent, "certificates", "request", "corriente", "--out", out)
	outputs = append(outputs, text)
	s.ok(text, "a fourth request, in text")

	s.note("the AEAT refuses a request before anything is signed: it does not count")
	m.fault(f, fakeaeat.Fault{Operation: aeat.ServiceSede, Kind: fakeaeat.FaultSedeRefused, Count: 1})
	refusal := m.aeat(userAgent, "certificates", "request", "resumen-190", "--year", yearIncome, "--out", out, jsonFlag)
	outputs = append(outputs, refusal)
	s.refused(refusal, proto.CodeCertificateRefused, "a refused request")

	s.note("the AEAT denies a certificate in a PDF that looks like any other")
	m.fault(f, fakeaeat.Fault{Operation: aeat.ServiceSede, Kind: fakeaeat.FaultSedeDeniedPDF, Count: 1})
	deny := m.aeat(userAgent, "certificates", "request", "arrendadores", "--out", out, jsonFlag)
	outputs = append(outputs, deny)
	s.refused(deny, proto.CodeCertificateDenied, "a denial")
	var denial savedCertificate
	if deny.resp != nil && s.check(json.Unmarshal(deny.resp.Result, &denial) == nil, "the denial has a result beside the error") {
		head, _ := m.quiet("head", "-c", fmt.Sprint(len(pdfMagic)), denial.File)
		s.check(denial.Result == proto.CertificateDenied && denial.Reference != "" &&
			strings.HasSuffix(denial.File, "-denegado.pdf") && head == pdfMagic,
			"denied, with a reference, and the PDF is saved as %s", filepath.Base(denial.File))
	}
	m.as(userAgent, "mkdir", "-p", out+"-denied")
	denied := m.aeat(userAgent, "certificates", "download", denial.Reference, "--out", out+"-denied", jsonFlag)
	outputs = append(outputs, denied)
	s.refused(denied, proto.CodeCertificateDenied, "downloading the denied request says the same")

	s.note("requests up to %d, then one more", proto.CertificatesPerDay)
	// The text request and the denial counted; the refusal did not.
	for n := len(certificateRequests) + 2; n < proto.CertificatesPerDay; n++ {
		// Its own folder: the AEAT gives the corriente of today again, and
		// a file that exists is not written over.
		dir := fmt.Sprintf("%s-%d", out, n+1)
		m.as(userAgent, "mkdir", "-p", dir)
		c := s.requestCertificate(m, userAgent, dir, certificateRequests[0], &outputs)
		s.check(c.Reused && c.Reference == "", "request %d gives the certificate of today again", n+1)
	}
	m.calls(f)
	over := m.aeat(userAgent, "certificates", "request", "corriente", "--out", out, jsonFlag)
	outputs = append(outputs, over)
	if e := s.refused(over, proto.CodeRateLimited, fmt.Sprintf("request %d", proto.CertificatesPerDay+1)); e != nil {
		s.check(e.Detail == proto.DetailCertificates && e.RetryAt != "", "rate_limited for certificates, with retry_at")
	}
	s.check(m.calls(f)[aeat.ServiceSede] == 0, "the refused request made no Sede call")

	s.note("download is read only: it is not counted")
	again := out + "-again"
	m.as(userAgent, "mkdir", "-p", again)
	var got savedCertificate
	down := m.aeat(userAgent, "certificates", "download", first.Reference, "--out", again, jsonFlag)
	outputs = append(outputs, down)
	if s.decode(down, &got) {
		s.check(got.Status == proto.CertificateIssued && got.Reference == first.Reference && got.CSV == first.CSV, "the first certificate downloads again")
	}
}

// certificatesRemote: the three requests from a remote caller of a
// dedicated device (lever 2).
func certificatesRemote(s *sc) {
	device, agent, f, address, _ := dedicatedDevice(s)
	agent.as(userRoot, "install", "-m", "0755", installer, setup.BinaryPath)
	var pending client.ConnectStatus
	if !s.decode(agent.aeat(userAgent, "connect", address, "--no-wait", jsonFlag), &pending) || pending.Code == "" {
		s.fatal("connect gave no request code")
	}
	s.ok(device.aeat(userRoot, "callers", "approve", pending.Code), "root on the device approves the code")
	s.ok(agent.aeat(userAgent, "connect", address), "agent is connected")
	out := "/home/" + userAgent + "/certificates"
	agent.as(userAgent, "mkdir", "-p", out)
	device.calls(f)

	var outputs []result
	off := agent.aeat(userAgent, "certificates", "request", "corriente", "--out", out, jsonFlag)
	outputs = append(outputs, off)
	s.refused(off, proto.CodeCertificatesRequestOff, "requests are off on the device")
	s.check(device.calls(f)[aeat.ServiceSede] == 0, "no Sede call reached the fake AEAT")

	s.ok(device.aeat(userRoot, "config", "set", keyCertificates, switchOn), "root on the device turns requests on")
	for _, args := range certificateRequests {
		s.requestCertificate(agent, userAgent, out, args, &outputs)
	}
	agent.as(userAgent, "ls", "-l", out)
	s.check(device.calls(f)[aeat.ServiceSede] > 0, "the requests reached the Sede of the fake AEAT from the device")
}
