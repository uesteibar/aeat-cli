package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/uesteibar/aeat-cli/internal/client"
	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/devinstance"
	"github.com/uesteibar/aeat-cli/internal/fakeaeat"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/soap"
)

// Items of the default scenario of the fake AEAT, for the identity rsa. On
// its clock (2026-12-01):
const (
	itemPending       = "0000000000001" // a notification inside its 10 days
	itemRejected      = "0000000000002" // a notification past its 10 days
	itemOpened        = "0000000000003" // a notification already opened
	itemCommunication = "0000000000004" // a communication
	itemUnknown       = "0000000000099" // not in the scenario
)

// Response codes of the AEAT (CodRespuesta) that the scenarios inject, and
// the stable codes the broker gives them. The fake answers only the codes
// it has a text for: Acceso 07 and 08 are not among them.
const (
	accesoAlreadyAccessed   = "03"
	consultaRangeTooLong    = "07"
	consultaNotAuthorized   = "08"
	detailRangeTooLong      = "consulta_range_too_long"
	detailNotAuthorized     = "consulta_not_authorized"
	detailCertificateRevoke = soap.CodeCertificateRevoked
)

const (
	loopback        = "127.0.0.1:0"
	listenerNetwork = "network" // the listener field of the audit log
	pdfMagic        = "%PDF-"
	rateScenario    = 3
	aeatTimeout     = 2 * time.Second
)

// files is the "files" field of download and comparecer.
type files struct {
	Document    string `json:"document"`
	Metadata    string `json:"metadata"`
	Certificate string `json:"certificate"`
}

type documentResult struct {
	Item  proto.Item `json:"item"`
	Files files      `json:"files"`
}

func scenarioList(s *sc) {
	in := s.up(devinstance.Settings{}, "")
	res := s.aeat(in.local, "notifications", "list", "--json")
	s.ok(res)
	var lr proto.ListResult
	if s.decode(res, &lr) {
		states := map[string]int{}
		deadlines := true
		for _, it := range lr.Items {
			states[it.State]++
			opened := it.State == proto.StateAccessed
			if it.Type == proto.KindNotification && opened == (it.Deadline != nil) {
				deadlines = false
			}
		}
		s.check(states[proto.StatePending] > 0 && states[proto.StateRejected] > 0 && states[proto.StateAccessed] > 0,
			"items in the three states: %d pending, %d rejected, %d accessed",
			states[proto.StatePending], states[proto.StateRejected], states[proto.StateAccessed])
		s.check(deadlines, "every notification that is not opened has a deadline, and no other item has one")
	}
	s.ok(s.aeat(in.local, "notifications", "list"))
	s.ok(s.aeat(in.local, "notifications", "list", "--pending", "--type", proto.TypeNotifications, "--lang", "en"))
	calls := s.calls(in, 1)
	s.check(count(calls, soap.ServiceConsulta) > 0 && count(calls, soap.ServiceAcceso) == 0,
		"only Consulta: a list opens nothing")
}

func scenarioShow(s *sc) {
	in := s.up(devinstance.Settings{}, "")
	s.ok(s.aeat(in.local, "notifications", "show", itemPending))
	res := s.aeat(in.local, "notifications", "show", itemOpened, "--json")
	s.ok(res)
	var it proto.Item
	if s.decode(res, &it) {
		s.check(it.ID == itemOpened && it.State == proto.StateAccessed, "item %s, accessed", itemOpened)
	}
	e := s.refused(s.aeat(in.local, "notifications", "show", itemUnknown, "--json"), proto.CodeNotFound)
	s.check(e.ID == itemUnknown, "error.id %s", itemUnknown)
	calls := s.calls(in, 1)
	s.check(count(calls, soap.ServiceAcceso) == 0, "no Acceso: show opens nothing")
}

func scenarioDownloadCommunication(s *sc) {
	in := s.up(devinstance.Settings{}, "")
	out := s.outDir("out")
	s.ok(s.aeat(in.local, "notifications", "download", itemCommunication, "--out", out))
	s.wantFiles(out, itemCommunication+".pdf", itemCommunication+".json")
	s.wantPDF(filepath.Join(out, itemCommunication+".pdf"))
	calls := s.calls(in, 1)
	s.check(count(calls, soap.ServiceAcceso) == 1 && accessed(calls, itemCommunication),
		"one Acceso, for %s", itemCommunication)

	s.note("again, into the same folder")
	s.refused(s.aeat(in.local, "notifications", "download", itemCommunication, "--out", out), proto.CodeInvalidArgument)
	calls = s.calls(in, 0)
	s.check(len(calls) == 0, "no call: the CLI refuses to overwrite before it asks the broker")
}

func scenarioDownloadOpened(s *sc) {
	in := s.up(devinstance.Settings{}, "")
	out := s.outDir("out")
	res := s.aeat(in.local, "notifications", "download", itemOpened, "--out", out, "--json")
	s.ok(res)
	var dr documentResult
	if s.decode(res, &dr) {
		s.check(dr.Item.State == proto.StateAccessed, "the item is accessed")
		s.check(dr.Files.Document == filepath.Join(out, itemOpened+".pdf"), "files.document is %s.pdf in the folder", itemOpened)
	}
	names := []string{itemOpened + ".pdf", itemOpened + ".json"}
	if dr.Files.Certificate != "" {
		names = append(names, filepath.Base(dr.Files.Certificate))
	}
	s.wantFiles(out, names...)
	s.wantPDF(filepath.Join(out, itemOpened+".pdf"))
	calls := s.calls(in, 1)
	s.check(count(calls, soap.ServiceAcceso) == 1 && accessed(calls, itemOpened), "one Acceso, for %s", itemOpened)
}

func scenarioDownloadNotOpened(s *sc) {
	in := s.up(devinstance.Settings{}, "")
	out := s.outDir("out")
	e := s.refused(s.aeat(in.local, "notifications", "download", itemPending, "--out", out, "--json"), proto.CodeNotOpened)
	s.check(e.ID == itemPending && e.Comparecer == config.ComparecerOff, "error.id %s, error.comparecer off", itemPending)
	s.refused(s.aeat(in.local, "notifications", "download", itemRejected, "--out", out), proto.CodeNotOpened)
	s.wantNoFiles(out)
	calls := s.calls(in, 1)
	s.check(count(calls, soap.ServiceAcceso) == 0, "no Acceso in the log of the fake AEAT")
}

func scenarioComparecerOff(s *sc) {
	in := s.up(devinstance.Settings{}, "")
	out := s.outDir("out")
	e := s.refused(s.aeat(in.local, "notifications", "comparecer", itemPending, "--out", out, "--json"), proto.CodeComparecerOff)
	s.check(e.ID == itemPending, "error.id %s", itemPending)
	s.refused(s.aeat(in.local, "notifications", "comparecer", itemPending, "--out", out), proto.CodeComparecerOff)
	s.wantNoFiles(out)
	calls := s.calls(in, 0)
	s.check(len(calls) == 0, "no call at all to the fake AEAT")
}

func scenarioComparecerOn(s *sc) {
	in := s.up(devinstance.Settings{Comparecer: config.ComparecerOn}, "")
	first := s.outDir("first")
	res := s.aeat(in.local, "notifications", "comparecer", itemPending, "--out", first, "--json")
	s.ok(res)
	var dr documentResult
	if s.decode(res, &dr) {
		s.check(dr.Item.State == proto.StateAccessed && dr.Item.Deadline == nil, "the item is accessed now, with no deadline")
	}
	s.wantFiles(first, itemPending+".pdf", itemPending+".json")
	calls := s.calls(in, 1)
	s.check(count(calls, soap.ServiceAcceso) == 1 && accessed(calls, itemPending), "one Acceso, for %s", itemPending)

	s.note("a second comparecer of the same notification")
	again := s.outDir("again")
	e := s.refused(s.aeat(in.local, "notifications", "comparecer", itemPending, "--out", again, "--json"), proto.CodeAlreadyOpened)
	s.check(e.ID == itemPending, "error.id %s", itemPending)
	s.wantNoFiles(again)
	calls = s.calls(in, 1)
	s.check(count(calls, soap.ServiceAcceso) == 0, "no Acceso: the broker saw in the list that it is opened")

	s.note("download works now")
	s.ok(s.aeat(in.local, "notifications", "download", itemPending, "--out", again))
	calls = s.calls(in, 1)
	s.check(count(calls, soap.ServiceAcceso) == 1, "one Acceso")

	s.fault(in, fakeaeat.Fault{Operation: soap.ServiceAcceso, Kind: fakeaeat.FaultCode, Code: accesoAlreadyAccessed, Count: 2},
		"the next 2 Acceso answer 03, as when the notification was opened elsewhere after the list")
	stale := s.outDir("stale")
	s.refused(s.aeat(in.local, "notifications", "comparecer", itemRejected, "--out", stale), proto.CodeAlreadyOpened)
	e = s.refused(s.aeat(in.local, "notifications", "comparecer", itemRejected, "--out", stale, "--json"), proto.CodeAlreadyOpened)
	s.check(e.AEATCode == accesoAlreadyAccessed && e.ID == itemRejected, "error.aeat_code %s, error.id %s", accesoAlreadyAccessed, itemRejected)
	s.wantNoFiles(stale)
	calls = s.calls(in, 2)
	s.check(count(calls, soap.ServiceAcceso) == 2, "two Acceso, both answered 03")
}

// The result of notifications check, and its reasons.
type checkResult struct {
	Pending int `json:"pending"`
	Items   []struct {
		Reason string `json:"reason"`
		proto.Item
	} `json:"items"`
}

const (
	reasonNew      = "new"
	reasonExpiring = "expiring"
	expiringLast   = "2026-12-09" // the last day of itemPending
	seenFile       = "seen.json"  // the state of check, in AEAT_CONFIG_DIR
)

// expiringNow is 2 days before the last day of itemPending.
var expiringNow = time.Date(2026, 12, 7, 10, 0, 0, 0, time.FixedZone("CET", 3600))

// checkRun runs notifications check with --json and checks its exit code.
func (s *sc) checkRun(in *instance, exit int) checkResult {
	res := s.aeat(in.local, "notifications", "check", "--json")
	var r checkResult
	s.check(res.code == exit && res.resp != nil && res.resp.OK, "exit %d", exit)
	s.decode(res, &r)
	return r
}

func scenarioCheck(s *sc) {
	in := s.up(devinstance.Settings{}, "")

	s.note("the first check: every pending item is new")
	r := s.checkRun(in, proto.ExitNew)
	s.check(r.Pending > 0 && len(r.Items) == r.Pending, "%d pending, %d reported", r.Pending, len(r.Items))
	for _, it := range r.Items {
		s.check(it.Reason == reasonNew, "%s is %s", it.ID, reasonNew)
	}
	s.wantSeenFile(in)

	s.note("the second check: nothing new")
	r = s.checkRun(in, proto.ExitOK)
	s.check(len(r.Items) == 0, "no item reported")
	s.aeat(in.local, "notifications", "check")

	s.note("the clock moves to %s: %s has 2 days left", expiringNow.Format(time.RFC3339), itemPending)
	if err := devinstance.SetNow(s.ctx, in.Manifest, expiringNow); err != nil {
		s.fatal("move the clock: %v", err)
	}
	s.note("broker restarted, PID %d", in.Broker.PID)
	r = s.checkRun(in, proto.ExitNew)
	if s.check(len(r.Items) == 1 && r.Items[0].ID == itemPending && r.Items[0].Reason == reasonExpiring,
		"only %s, reason %s", itemPending, reasonExpiring) {
		d := r.Items[0].Deadline
		s.check(d != nil && d.LastDay == expiringLast && d.DaysLeft == 2, "last day %s, 2 days left", expiringLast)
	}

	s.note("again: reported once only")
	r = s.checkRun(in, proto.ExitOK)
	s.check(len(r.Items) == 0, "no item reported")
	s.aeat(in.local, "notifications", "check", "--all")

	calls := s.calls(in, 1)
	s.check(count(calls, soap.ServiceAcceso) == 0, "no Acceso: check never downloads or opens")
}

// wantSeenFile checks that the state of check is private to its user.
func (s *sc) wantSeenFile(in *instance) {
	path := filepath.Join(in.local.dir, seenFile)
	fi, err := os.Stat(path)
	if err != nil {
		s.check(false, "%s: %v", seenFile, err)
		return
	}
	s.check(fi.Mode().Perm() == 0o600, "%s has mode %v", seenFile, fi.Mode().Perm())
}

func scenarioNotCaller(s *sc) {
	in := s.up(devinstance.Settings{Callers: []string{devinstance.CallerOther}}, "")
	e := s.refused(s.aeat(in.local, "notifications", "list", "--json"), proto.CodeNotCaller)
	s.check(e.Caller == s.user, "error.caller is the user the broker saw")
	s.refused(s.aeat(in.local, "status"), proto.CodeNotCaller)
	calls := s.calls(in, 0)
	s.check(len(calls) == 0, "no call to the fake AEAT")
}

func scenarioRemoteEnrollment(s *sc) {
	in := s.up(devinstance.Settings{Network: loopback}, "")
	agent := s.remote("agent")
	st := s.enroll(in, agent)
	res := s.aeat(agent, "status", "--json")
	s.ok(res)
	var sr proto.StatusResult
	if s.decode(res, &sr) {
		s.check(sr.Caller == st.Name, "the broker knows the agent as %s", st.Name)
	}
	s.ok(s.aeat(agent, "notifications", "list", "--pending"))
	calls := s.calls(in, 1)
	s.check(count(calls, soap.ServiceConsulta) > 0, "the list reached the fake AEAT")
	s.audit(in, func(e auditLine) bool { return e.Listener == listenerNetwork && e.Verb == proto.VerbList },
		"the audit log has the list, from the network listener, with the name of the agent")
}

func scenarioRemoteUnknownKey(s *sc) {
	in := s.up(devinstance.Settings{Network: loopback}, "")
	a := s.remote("agent-a")
	sa := s.enroll(in, a)
	b := s.remote("agent-b")
	sb := s.connect(b, in.Network)
	s.check(sb.CallerFingerprint != sa.CallerFingerprint, "agent-b has a key of its own")
	src := filepath.Join(a.dir, client.BrokerFile)
	data, err := os.ReadFile(src)
	if err != nil {
		s.fatal("read %s: %v", src, err)
	}
	if err := os.WriteFile(filepath.Join(b.dir, client.BrokerFile), data, 0o600); err != nil {
		s.fatal("write %s: %v", client.BrokerFile, err)
	}
	s.note("agent-b takes the %s of agent-a: it trusts the broker, the broker does not know its key", client.BrokerFile)
	e := s.refused(s.aeat(b, "notifications", "list", "--json"), proto.CodeNotCaller)
	s.check(e.Caller == sb.CallerFingerprint, "error.caller is the key of agent-b")
	s.refused(s.aeat(b, "status"), proto.CodeNotCaller)
	calls := s.calls(in, 0)
	s.check(len(calls) == 0, "no call to the fake AEAT")
}

func scenarioMITM(s *sc) {
	in := s.up(devinstance.Settings{Network: loopback}, "")
	m, err := devinstance.StartMITM(loopback, in.Network)
	if err != nil {
		s.fatal("start the machine in the middle: %v", err)
	}
	s.closers = append(s.closers, func() { _ = m.Close() })
	s.note("a machine in the middle listens on %s, shows its own certificate and its own key, and relays to %s", m.Addr(), in.Network)
	agent := s.remote("agent")
	st := s.connect(agent, m.Addr())
	p := s.pending(in)
	if len(p) != 1 {
		s.fatal("one pending request, got %d", len(p))
	}
	s.check(p[0].Code != st.Code, "the codes differ: the agent shows %s, the broker %s", st.Code, p[0].Code)
	s.check(p[0].Fingerprint != st.CallerFingerprint, "the broker saw another key than the one of the agent")
	perr := s.approve(in, st.Code)
	s.check(perr != nil && perr.Code == proto.CodeNotFound, "the code of the agent approves nothing (%s)", proto.CodeNotFound)
	s.refused(s.aeat(agent, "status"), proto.CodeNotSetUp)
	calls := s.calls(in, 0)
	s.check(len(calls) == 0, "no call to the fake AEAT")
}

func scenarioRateLimit(s *sc) {
	in := s.up(devinstance.Settings{Rate: rateScenario}, "")
	for i := 0; i < rateScenario; i++ {
		s.ok(s.aeat(in.local, "notifications", "show", itemPending))
	}
	calls := s.calls(in, rateScenario)
	s.check(count(calls, soap.ServiceConsulta) >= rateScenario, "%d requests reached the fake AEAT", rateScenario)
	e := s.refused(s.aeat(in.local, "notifications", "show", itemPending, "--json"), proto.CodeRateLimited)
	s.check(e.Detail == proto.DetailRequests && e.RetryAfterSeconds > 0, "error.detail %s, error.retry_after_seconds %d", proto.DetailRequests, e.RetryAfterSeconds)
	s.refused(s.aeat(in.local, "notifications", "list"), proto.CodeRateLimited)
	calls = s.calls(in, 0)
	s.check(len(calls) == 0, "no call to the fake AEAT after the limit")
}

func scenarioAEAT07(s *sc) {
	in := s.up(devinstance.Settings{}, "")
	s.fault(in, fakeaeat.Fault{Operation: soap.ServiceConsulta, Kind: fakeaeat.FaultCode, Code: consultaRangeTooLong, Count: 2},
		"the next 2 Consulta answer 07")
	s.refused(s.aeat(in.local, "notifications", "list"), proto.CodeAEATError)
	e := s.refused(s.aeat(in.local, "notifications", "list", "--json"), proto.CodeAEATError)
	s.check(e.AEATCode == consultaRangeTooLong && e.Detail == detailRangeTooLong, "error.aeat_code %s, error.detail %s", consultaRangeTooLong, detailRangeTooLong)
	calls := s.calls(in, 2)
	s.check(results(calls, soap.ServiceConsulta, consultaRangeTooLong) == 2, "two Consulta, both answered 07")
}

func scenarioAEAT08(s *sc) {
	in := s.up(devinstance.Settings{}, "")
	s.fault(in, fakeaeat.Fault{Operation: soap.ServiceConsulta, Kind: fakeaeat.FaultCode, Code: consultaNotAuthorized, Count: 2},
		"the next 2 Consulta answer 08")
	s.refused(s.aeat(in.local, "notifications", "list"), proto.CodeAEATError)
	out := s.outDir("out")
	e := s.refused(s.aeat(in.local, "notifications", "download", itemCommunication, "--out", out, "--json"), proto.CodeAEATError)
	s.check(e.AEATCode == consultaNotAuthorized && e.Detail == detailNotAuthorized && e.ID == itemCommunication,
		"error.aeat_code %s, error.detail %s, error.id %s", consultaNotAuthorized, detailNotAuthorized, itemCommunication)
	s.wantNoFiles(out)
	calls := s.calls(in, 2)
	s.check(results(calls, soap.ServiceConsulta, consultaNotAuthorized) == 2 && count(calls, soap.ServiceAcceso) == 0,
		"two Consulta, both answered 08, and no Acceso: the broker looks the item up first")
}

func scenarioCertRevoked(s *sc) {
	in := s.up(devinstance.Settings{}, fakeaeat.ClientRevoked)
	s.refused(s.aeat(in.local, "notifications", "list"), proto.CodeCertRejected)
	e := s.refused(s.aeat(in.local, "notifications", "list", "--json"), proto.CodeCertRejected)
	s.check(e.Detail == detailCertificateRevoke, "error.detail %s", detailCertificateRevoke)
	calls := s.calls(in, 2)
	s.check(results(calls, soap.ServiceConsulta, resultRevoked) == len(calls) && len(calls) > 0, "the fake AEAT refused every call with a 401 fault")
}

func scenarioAEATTimeout(s *sc) {
	in := s.up(devinstance.Settings{AEATTimeout: aeatTimeout}, "")
	s.fault(in, fakeaeat.Fault{Operation: soap.ServiceConsulta, Kind: fakeaeat.FaultNoAnswer, Count: 1}, "the next Consulta gets no answer")
	start := time.Now()
	e := s.refused(s.aeat(in.local, "notifications", "list", "--json"), proto.CodeAEATUnreachable)
	took := time.Since(start)
	s.check(e.Detail == proto.DetailTimeout, "error.detail %s", proto.DetailTimeout)
	s.check(took >= aeatTimeout && took < commandTimeout/2, "the broker gave up after its timeout of %s", aeatTimeout)
	calls := s.calls(in, 1)
	s.check(results(calls, soap.ServiceConsulta, resultNoAnswer) == 1, "the fake AEAT logged the call it did not answer")
	s.note("the next request works")
	s.ok(s.aeat(in.local, "notifications", "list", "--pending"))
	s.calls(in, 1)
}

func scenarioNoBroker(s *sc) {
	nobody := s.remote("nobody")
	e := s.refused(s.aeat(nobody, "notifications", "list", "--json"), proto.CodeNotSetUp)
	s.check(e.Detail == proto.DetailNoBroker, "error.detail %s", proto.DetailNoBroker)
	s.refused(s.aeat(nobody, "status"), proto.CodeNotSetUp)

	in := s.up(devinstance.Settings{}, "")
	brokerOnly := *in.Manifest
	brokerOnly.Fake = devinstance.Process{}
	if err := devinstance.Down(&brokerOnly); err != nil {
		s.fatal("stop the broker: %v", err)
	}
	s.note("the broker of %s is stopped", in.label)
	s.refused(s.aeat(in.local, "notifications", "list", "--json"), proto.CodeBrokerDown)
	s.refused(s.aeat(in.local, "status"), proto.CodeBrokerDown)
	calls := s.calls(in, 0)
	s.check(len(calls) == 0, "no call to the fake AEAT")
}

func scenarioIsolation(s *sc) {
	a := s.up(devinstance.Settings{}, "")
	b := s.up(devinstance.Settings{Comparecer: config.ComparecerOn}, "")
	s.check(a.Socket != b.Socket && a.Ports.FakeService != b.Ports.FakeService && a.Ports.FakeControl != b.Ports.FakeControl,
		"two sockets, and the fakes on ports %d and %d", a.Ports.FakeService, b.Ports.FakeService)
	s.ok(s.aeat(a.local, "notifications", "list", "--pending"))
	s.check(count(s.calls(a, 1), soap.ServiceConsulta) > 0, "%s answered", a.label)
	s.check(len(s.calls(b, 0)) == 0, "%s saw nothing", b.label)

	s.ok(s.aeat(b.local, "notifications", "comparecer", itemPending, "--out", s.outDir("b")))
	s.check(count(s.calls(b, 1), soap.ServiceAcceso) == 1, "%s opened %s", b.label, itemPending)
	s.check(len(s.calls(a, 0)) == 0, "%s saw nothing", a.label)

	res := s.aeat(a.local, "notifications", "show", itemPending, "--json")
	var it proto.Item
	if s.decode(res, &it) {
		s.check(it.State == proto.StatePending, "%s is still pending on %s", itemPending, a.label)
	}
	s.calls(a, 1)
}

// Results of the fake AEAT besides the response codes.
const (
	resultRevoked  = "revoked"
	resultNoAnswer = "fault:" + string(fakeaeat.FaultNoAnswer)
)

func accessed(calls []call, id string) bool {
	for _, c := range calls {
		if c.Operation == soap.ServiceAcceso && c.Identifier == id {
			return true
		}
	}
	return false
}

func results(calls []call, op soap.Service, result string) int {
	n := 0
	for _, c := range calls {
		if c.Operation == op && c.Result == result {
			n++
		}
	}
	return n
}

func (s *sc) wantPDF(path string) {
	b, err := os.ReadFile(path)
	s.check(err == nil && bytes.HasPrefix(b, []byte(pdfMagic)), "%s is a PDF", filepath.Base(path))
}

// auditLine is the part of an audit entry that the scenarios check.
type auditLine struct {
	Listener string `json:"listener"`
	Caller   string `json:"caller"`
	Verb     string `json:"verb"`
	Result   string `json:"result"`
}

// audit writes the audit entries of the instance that match, and checks
// there is one.
func (s *sc) audit(in *instance, match func(auditLine) bool, what string) {
	f, err := os.Open(devinstance.Dir(in.Dir).Audit())
	if err != nil {
		s.fatal("audit log: %v", err)
	}
	defer f.Close()
	found := 0
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var e auditLine
		if json.Unmarshal(sc.Bytes(), &e) != nil || !match(e) {
			continue
		}
		found++
		s.note("audit: %s", strings.TrimSpace(sc.Text()))
	}
	s.check(found > 0, "%s", what)
}
