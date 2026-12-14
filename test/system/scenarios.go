package main

import (
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/uesteibar/aeat-cli/internal/client"
	"github.com/uesteibar/aeat-cli/internal/fakeaeat"
	"github.com/uesteibar/aeat-cli/internal/i18n"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/setup"
	"github.com/uesteibar/aeat-cli/internal/soap"
	"github.com/uesteibar/aeat-cli/internal/system"
)

// Items of the default scenario of the fake AEAT.
const (
	itemPending       = "0000000000001"
	itemCommunication = "0000000000004"
)

const (
	userCarol     = "carol" // in the group docker
	userDave      = "dave"  // sudo without a password, and in the group disk
	groupDocker   = "docker"
	sudoersDave   = "/etc/sudoers.d/dave"
	brokerUnit    = setup.ServiceUnit
	brokerPort    = setup.DefaultPort
	hostKey       = "/var/lib/systemd/credential.secret"
	shortTimeout  = "3s"
	swapDelay     = 5 * time.Second
	comparecerOn  = "on"
	comparecerOff = "off"
)

var scenarios = []scenario{
	{"lever1", "Flow A, lever 1: the broker on the agent machine, one caller", lever1},
	{"all-users", "Flow A, every user of the machine may call", allUsers},
	{"root-risk", "Callers that can become root", rootRisk},
	{"revoked", "A revoked certificate: setup rolls back", revoked},
	{"wrong-password", "A wrong password three times", wrongPassword},
	{"no-tpm", "No TPM: setup stops unless --no-tpm", noTPM},
	{"aeat-down", "The AEAT does not answer: setup rolls back", aeatDown},
	{"comparecer-on", "Comparecer switched on after setup", comparecerSwitch},
	{"lever2", "Flow B, lever 2: the broker on a dedicated device", lever2},
	{"declarations", "Declarations and the NIF check from a remote caller of a dedicated device", declarations},
	{"certificates", "Certificate requests: off by default, three PDFs once on, the 11th of the day refused", certificates},
	{"certificates-remote", "Certificate requests from a remote caller of a dedicated device", certificatesRemote},
	{"uninstall", "Uninstall leaves nothing behind", uninstall},
	{"cert-swap", "The .p12 path becomes a link during setup: root writes nothing through it", certSwap},
	{"preproduction", "Setup for the AEAT test environment, with a SOAP trace of a list and a download", preproduction},
	{"install", "The one-line install, piped into sh, with sudo and a password", installOneLine},
	{"binary-owner", "A binary and a folder of a user: setup refuses the folder and installs the binary as root", binaryOwner},
	{"upgrade", "Units and a binary of an older version: sudo aeat setup --update brings both to this version", upgrade},
	{"update", "sudo aeat update installs a verified release from the release server, and --rollback brings the older back", updates},
	{"update-rollback", "A release whose setup --update fails: the older version is back and serves", updateRollback},
	{"update-bad-hash", "Releases with missing sums or another binary: nothing changes", updateBadHash},
	{"update-from-dir", "sudo aeat update --from DIR with no release server; a tampered folder is refused", updateFromDir},
	{"update-notice", "status tells of a new version from a daily cache; a security release after every command; the off switches", updateNotice},
	{"tpm-key", "A fresh setup imports the key into the TPM: no PEM credential, mTLS through the TPM", tpmKey},
	{"tpm-migrate", "A machine set up the old way moves the key into the TPM with --tpm-key", tpmMigrate},
	{"approval-human", "A password at each use: no terminal, a wrong one, the right one, --remember and aeat lock", approvalHuman},
	{"tpm-fallback", "A TPM that cannot sign with an imported key: the path of before, in one line", tpmFallback},
}

// setupFlags are the flags of a setup of the broker on this machine,
// pointed at the fake AEAT.
func setupFlags(f fakeaeat.Manifest, extra ...string) []string {
	flags := []string{"--cert", certPath, "--here", "--yes-delete-cert"}
	return append(append(flags, extra...), devFlags(f)...)
}

// installedHere starts the fake on a fresh machine and sets the broker up
// with the RSA certificate of the test PKI.
func (s *sc) installedHere(extra ...string) (*box, fakeaeat.Manifest) {
	m := s.machine("", machineOptions{fake: true})
	f := m.startFake()
	m.cert(fakeaeat.ClientRSA)
	if !s.ok(m.setup([]string{password}, setupFlags(f, extra...)...), "setup") {
		m.journal()
		s.fatal("setup failed")
	}
	s.check(!m.exists(certPath), "setup deleted the .p12")
	return m, f
}

// nothingInstalled checks that a failed setup left no trace and kept the
// .p12.
func (s *sc) nothingInstalled(m *box) {
	m.sh("ls -l " + certPath + "; ls -la " + setup.CredentialDir + " " + setup.ConfigDir + " " + setup.BinaryPath + " 2>&1; getent group " + setup.GroupName + " || true")
	s.check(m.exists(certPath), "the .p12 is kept")
	for _, p := range []string{
		filepath.Join(setup.UnitDir, brokerUnit),
		filepath.Join(setup.CredentialDir, setup.CertCredential),
		setup.ConfigPath,
		setup.BinaryPath,
	} {
		s.check(!m.exists(p), "%s does not exist", p)
	}
	_, err := m.quiet("getent", "group", setup.GroupName)
	s.check(err != nil, "the group %s does not exist", setup.GroupName)
}

func (s *sc) doctorReport(m *box, user string) setup.Report {
	var r struct {
		setup.Report
		Failed   int `json:"failed"`
		Warnings int `json:"warnings"`
	}
	res := m.aeat(user, "doctor", jsonFlag)
	s.decode(res, &r)
	return r.Report
}

func checkState(r setup.Report, id string) setup.CheckState {
	i := slices.IndexFunc(r.Checks, func(c setup.Check) bool { return c.ID == id })
	if i < 0 {
		return ""
	}
	return r.Checks[i].State
}

func checkText(r setup.Report, id string) string {
	i := slices.IndexFunc(r.Checks, func(c setup.Check) bool { return c.ID == id })
	if i < 0 {
		return ""
	}
	return r.Checks[i].Text
}

func lever1(s *sc) {
	m, _ := s.installedHere("--caller", userAgent, "--comparecer", comparecerOff)

	s.note("agent is a caller")
	var list proto.ListResult
	if s.decode(m.aeat(userAgent, "notifications", "list", jsonFlag), &list) {
		s.check(slices.ContainsFunc(list.Items, func(it proto.Item) bool { return it.ID == itemCommunication }),
			"agent lists the notifications and communications, %d items", len(list.Items))
	}
	s.ok(m.aeat(userAgent, "notifications", "list"), "agent lists as text")
	out := "/home/" + userAgent + "/out"
	m.as(userAgent, "mkdir", "-p", out)
	s.ok(m.aeat(userAgent, "notifications", "download", itemCommunication, "--out", out), "agent downloads a communication")
	head := m.as(userAgent, "head", "-c", "5", filepath.Join(out, itemCommunication+".pdf"))
	s.check(strings.HasPrefix(head.stdout, "%PDF-"), "the download is a PDF")
	s.refused(m.aeat(userAgent, "notifications", "download", itemPending, "--out", out, jsonFlag), proto.CodeNotOpened,
		"downloading a pending notification would open it")
	s.refused(m.aeat(userAgent, "notifications", "comparecer", itemPending, "--out", out, jsonFlag), proto.CodeComparecerOff,
		"comparecer is off")

	s.note("bob is not a caller")
	s.refused(m.aeat(userBob, "notifications", "list", jsonFlag), proto.CodeNotCaller, "bob")
	m.as(userBob, "id")

	s.note("what agent cannot read")
	m.sh("ls -l " + setup.CredentialDir + " " + hostKey + "; ls -ld /run/credentials/" + brokerUnit + " 2>&1 || true")
	pid := m.brokerPID()
	if pid == "" {
		s.fatal("the broker has no main process")
	}
	m.sh("ps -o user,pid,cmd -p " + pid)
	for _, p := range []string{
		filepath.Join(setup.CredentialDir, setup.CertCredential),
		"/run/credentials/" + brokerUnit + "/" + setup.CertCredential,
		hostKey,
		"/proc/" + pid + "/environ",
		"/proc/" + pid + "/mem",
		"/proc/" + pid + "/maps",
	} {
		res := m.as(userAgent, "dd", "if="+p, "of=/dev/null", "bs=1", "count=1", "status=none")
		s.check(res.code != 0 && (strings.Contains(res.stderr, denied) || strings.Contains(res.stderr, notFound)),
			"agent cannot read %s", p)
	}

	s.note("the sandbox of the broker")
	sec := m.as(userRoot, "systemd-analyze", "security", "--no-pager", brokerUnit)
	for line := range strings.SplitSeq(sec.stdout, "\n") {
		if strings.Contains(line, "Overall exposure level") {
			s.note("%s", strings.TrimSpace(line))
		}
	}

	s.note("doctor")
	r := s.doctorReport(m, userRoot)
	s.check(r.Role == setup.RoleHere && r.Levers.Isolate == setup.LeverOn, "doctor: the broker is here and lever 1 is on")
	s.check(checkState(r, setup.CheckTPM) == setup.StateOK, "doctor: the certificate is sealed with the TPM")
	m.aeat(userRoot, "doctor")
	m.aeat(userAgent, "doctor")

	// Before the reboot, which stops the fake AEAT.
	newCallerWithAnOldSession(s, m)

	s.note("a simulated reboot keeps the credential")
	var before, after proto.StatusResult
	s.decode(m.aeat(userAgent, "status", jsonFlag), &before)
	m.restart()
	s.check(m.brokerPID() != "", "the broker starts at boot")
	if s.decode(m.aeat(userAgent, "status", jsonFlag), &after) {
		s.check(after.Certificate.Holder != "" && after.Certificate == before.Certificate,
			"the broker is back with the same certificate, decrypted with the same TPM")
	}
	m.as(userRoot, "systemctl", "status", "--no-pager", "--lines", "0", brokerUnit)
}

// newCallerWithAnOldSession adds bob as a caller while a shell of bob
// runs. That shell does not have the group of the socket; a new login has.
func newCallerWithAnOldSession(s *sc, m *box) {
	const (
		added = "/tmp/bob-added"
		out   = "/tmp/bob-old.json"
		code  = "/tmp/bob-old.code"
		tries = 600 // of 0.1 s
	)
	wait := "for i in $(seq %d); do [ %s %s ] && break; sleep 0.1; done; "

	s.note("a shell of bob started before bob was a caller")
	m.detach(userBob, fmt.Sprintf(wait, tries, "-e", added)+
		"aeat "+langFlag+" "+lang+" notifications list "+jsonFlag+" > "+out+"; echo $? > "+code)
	s.ok(m.aeat(userRoot, "callers", "add", userBob), "callers add bob")
	m.sh("touch " + added + "; " + fmt.Sprintf(wait, tries, "-s", code) + "true")
	old := m.as(userBob, "cat", out)
	old.resp = s.parse(old.stdout)
	old.code, _ = strconv.Atoi(strings.TrimSpace(m.as(userBob, "cat", code).stdout))
	s.refused(old, proto.CodeSessionNeedsGroup, "bob in the old shell")

	s.note("a new login of bob has the group")
	s.ok(m.aeat(userBob, "notifications", "list", jsonFlag), "bob lists after a new login")
}

func allUsers(s *sc) {
	m, _ := s.installedHere("--all-users", "--comparecer", comparecerOff)
	s.ok(m.aeat(userAgent, "notifications", "list", jsonFlag), "agent lists")
	s.ok(m.aeat(userBob, "notifications", "list", jsonFlag), "bob lists too")
	r := s.doctorReport(m, userRoot)
	s.check(r.Levers.Isolate == setup.LeverOff, "doctor: lever 1 is off")
	m.aeat(userRoot, "doctor")
}

func rootRisk(s *sc) {
	m := s.machine("", machineOptions{fake: true})
	f := m.startFake()
	m.sh("groupadd --force " + groupDocker + " && useradd --create-home --groups " + groupDocker + " " + userCarol +
		" && useradd --create-home --groups " + system.GroupDisk + " " + userDave + " && echo '" + userDave + " ALL=(ALL) NOPASSWD: ALL' > " + sudoersDave +
		" && chmod 0440 " + sudoersDave + " && id " + userCarol + " && sudo -l -U " + userDave)
	m.cert(fakeaeat.ClientRSA)

	s.note("dave can become root without a password")
	res := m.setup([]string{password}, setupFlags(f, "--caller", userDave, "--comparecer", comparecerOff)...)
	s.failed(res, "setup refuses dave as a caller")
	s.nothingInstalled(m)

	s.note("carol is in the group docker, and no Docker daemon runs here")
	res = m.setup([]string{password}, setupFlags(f, "--caller", userCarol, "--comparecer", comparecerOff)...)
	s.ok(res, "setup with carol")
	s.check(strings.Contains(res.stdout, i18n.EN.S().CallerDockerIdle), "setup warns about carol and the group docker")
	s.ok(m.aeat(userCarol, "notifications", "list", jsonFlag), "carol lists")

	s.note("callers add needs --accept-root-risk for dave")
	s.failed(m.aeat(userRoot, "callers", "add", userDave), "callers add dave is refused")
	s.ok(m.aeat(userRoot, "callers", "add", userDave, "--accept-root-risk"), "callers add dave --accept-root-risk")
	m.aeat(userRoot, "callers", "list")

	s.note("dave was allowed: status and doctor warn, they do not fail")
	st := m.aeat(userDave, "status")
	s.ok(st, "dave runs status")
	// Without root, status sees the groups of dave, not sudo.
	s.check(strings.Contains(st.stdout, "! "+i18n.EN.T().CanBecomeRoot), "status: dave can become root")
	r := s.doctorReport(m, userRoot)
	s.check(checkState(r, setup.CheckRootRisk) == setup.StateWarning, "doctor: a caller can become root, as a warning")
	s.ok(m.aeat(userRoot, "doctor"), "doctor exits as for a warning")
}

func revoked(s *sc) {
	m := s.machine("", machineOptions{fake: true})
	f := m.startFake()
	m.cert(fakeaeat.ClientRevoked)
	res := m.setup([]string{password}, setupFlags(f, "--caller", userAgent, "--comparecer", comparecerOff)...)
	s.refused(res, proto.CodeCertRejected, "setup with a revoked certificate")
	s.nothingInstalled(m)
}

func wrongPassword(s *sc) {
	m := s.machine("", machineOptions{fake: true})
	f := m.startFake()
	m.cert(fakeaeat.ClientRSA)
	res := m.setup([]string{"wrong-one", "wrong-two", "wrong-three"}, setupFlags(f, "--caller", userAgent, "--comparecer", comparecerOff)...)
	s.failed(res, "setup after three wrong passwords")
	s.check(strings.Contains(res.stdout, i18n.EN.S().TooManyTries), "setup says three wrong passwords and nothing installed")
	s.nothingInstalled(m)
}

func noTPM(s *sc) {
	m := s.machine("", machineOptions{fake: true})
	f := m.startFake()
	m.cert(fakeaeat.ClientRSA)
	m.as(userRoot, "systemctl", "stop", swtpmUnit)
	res := m.setup([]string{password}, setupFlags(f, "--caller", userAgent, "--comparecer", comparecerOff)...)
	s.failed(res, "setup without a TPM")
	s.nothingInstalled(m)

	s.note("--no-tpm accepts a key of this machine instead")
	s.ok(m.setup([]string{password}, setupFlags(f, "--caller", userAgent, "--comparecer", comparecerOff, "--no-tpm")...), "setup --no-tpm")
	s.ok(m.aeat(userAgent, "notifications", "list", jsonFlag), "agent lists")
	r := s.doctorReport(m, userRoot)
	s.check(checkState(r, setup.CheckTPM) != setup.StateOK, "doctor: the certificate is not sealed with a TPM")
	m.aeat(userRoot, "doctor")
}

func aeatDown(s *sc) {
	m := s.machine("", machineOptions{fake: true})
	f := m.startFake()
	m.cert(fakeaeat.ClientRSA)
	m.fault(f, fakeaeat.Fault{Kind: fakeaeat.FaultNoAnswer})
	res := m.setup([]string{password}, setupFlags(f, "--caller", userAgent, "--comparecer", comparecerOff, "--dev-aeat-timeout", shortTimeout)...)
	s.refused(res, proto.CodeAEATUnreachable, "setup while the AEAT does not answer")
	s.nothingInstalled(m)
}

func comparecerSwitch(s *sc) {
	m, f := s.installedHere("--caller", userAgent, "--comparecer", comparecerOff)
	out := "/home/" + userAgent + "/out"
	m.as(userAgent, "mkdir", "-p", out)
	s.refused(m.aeat(userAgent, "notifications", "comparecer", itemPending, "--out", out, jsonFlag), proto.CodeComparecerOff, "comparecer is off")
	m.calls(f)
	s.failed(m.aeat(userAgent, "config", "set", "notifications.comparecer", comparecerOn), "agent cannot switch it on")
	s.ok(m.aeat(userRoot, "config", "set", "notifications.comparecer", comparecerOn), "root switches comparecer on")
	m.sh("cat " + setup.ConfigPath)
	s.ok(m.aeat(userAgent, "notifications", "comparecer", itemPending, "--out", out), "agent opens the pending notification")
	m.as(userAgent, "ls", "-l", out)
	for _, name := range []string{itemPending + ".pdf", itemPending + ".json", itemPending + "-certificate.pdf"} {
		s.check(m.exists(filepath.Join(out, name)), "%s is saved", name)
	}
	n := m.calls(f)
	s.check(n[soap.ServiceAcceso] == 1, "one Acceso call reached the AEAT")
	again := out + "-again"
	m.as(userAgent, "mkdir", "-p", again)
	s.refused(m.aeat(userAgent, "notifications", "comparecer", itemPending, "--out", again, jsonFlag), proto.CodeAlreadyOpened, "a second comparecer")
}

// dedicatedDevice starts a device and an agent machine on one network,
// and sets the broker up on the device for the network, pointed at the
// fake AEAT. It returns the setup result too.
func dedicatedDevice(s *sc) (device, agent *box, f fakeaeat.Manifest, address string, res result) {
	s.network()
	device = s.machine("device", machineOptions{network: true, fake: true})
	agent = s.machine("agent", machineOptions{network: true})
	ip, err := s.docker("inspect", "--format", "{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}", device.name)
	s.must(err, "the address of the device")
	address = strings.TrimSpace(ip) + ":" + brokerPort
	s.note("the device is at %s on the network %s", address, network)

	f = device.startFake()
	device.cert(fakeaeat.ClientRSA)
	flags := []string{"--cert", certPath, "--dedicated", "--listen", address, "--yes-delete-cert", "--comparecer", comparecerOff}
	res = device.setup([]string{password}, append(flags, devFlags(f)...)...)
	if !s.ok(res, "setup of the device") {
		device.journal()
		s.fatal("setup failed")
	}
	s.check(!device.exists(certPath), "setup deleted the .p12 on the device")
	return device, agent, f, address, res
}

func lever2(s *sc) {
	device, agent, _, address, _ := dedicatedDevice(s)
	r := s.doctorReport(device, userRoot)
	s.check(r.Role == setup.RoleDevice && r.Levers.Move == setup.LeverOn, "doctor on the device: a dedicated device, lever 2 is on")
	device.aeat(userRoot, "doctor")

	s.note("the agent machine gets the CLI only")
	agent.as(userRoot, "install", "-m", "0755", installer, setup.BinaryPath)
	var pending client.ConnectStatus
	if !s.decode(agent.aeat(userAgent, "connect", address, "--no-wait", jsonFlag), &pending) || pending.Code == "" {
		s.fatal("connect gave no request code")
	}
	s.check(pending.State == proto.EnrollPending, "agent asks to connect, code %s", pending.Code)
	device.aeat(userRoot, "callers", "list")
	s.ok(device.aeat(userRoot, "callers", "approve", pending.Code), "root on the device approves the code")
	var approved client.ConnectStatus
	if s.decode(agent.aeat(userAgent, "connect", address, jsonFlag), &approved) {
		s.check(approved.State == proto.EnrollApproved, "agent is connected")
	}
	var list proto.ListResult
	if s.decode(agent.aeat(userAgent, "notifications", "list", jsonFlag), &list) {
		s.check(len(list.Items) > 0, "agent lists from the device, %d items", len(list.Items))
	}
	agent.aeat(userAgent, "status")
	agent.aeat(userAgent, "doctor")

	s.note("no secret of the AEAT is on the agent machine")
	agent.sh("ls -la " + setup.CredentialDir + " " + hostKey + " 2>&1; find / -xdev \\( -name '*.p12' -o -name '*.pfx' \\) -print")
	creds, _ := agent.quiet("find", setup.CredentialDir, "-mindepth", "1", "-print")
	s.check(strings.TrimSpace(creds) == "", "the agent machine has no credential in %s", setup.CredentialDir)
	s.check(!agent.exists(hostKey), "the agent machine has no %s", hostKey)
	p12, _ := agent.quiet("find", "/", "-xdev", "(", "-name", "*.p12", "-o", "-name", "*.pfx", ")", "-print")
	s.check(strings.TrimSpace(p12) == "", "the agent machine has no .p12 or .pfx file")

	s.note("bob on the agent machine was not approved")
	var bob client.ConnectStatus
	if s.decode(agent.aeat(userBob, "connect", address, "--no-wait", jsonFlag), &bob) {
		s.check(bob.State == proto.EnrollPending, "bob asks and waits")
	}
	s.refused(agent.aeat(userBob, "notifications", "list", jsonFlag), proto.CodeNotSetUp, "bob has no approved broker")
	s.note("even with the broker file of agent, the device refuses the key of bob")
	bobDir := "/home/" + userBob + "/.config/aeat"
	agent.as(userRoot, "install", "-o", userBob, "-g", userBob, "-m", "0600",
		"/home/"+userAgent+"/.config/aeat/"+client.BrokerFile, filepath.Join(bobDir, client.BrokerFile))
	s.refused(agent.aeat(userBob, "notifications", "list", jsonFlag), proto.CodeNotCaller, "bob")
}

// Filings and people of the default scenario of the fake AEAT, for the
// declarations scenario.
const (
	yearIncome         = "2025"
	yearIncomeNumber   = 2025
	receiptIncome      = "1002025000022" // model 100, period 0A
	receiptWithholding = "5002025000014" // model 111: its first 3 digits are no model
	filingsIncomeYear  = 3               // two of model 100, one of model 111
	nifPerson          = "00000002W"
	namePerson         = "PRUEBA PRUEBA MARIA"
	pdfMagic           = "%PDF-"
)

// declarations runs the declaration and NIF check verbs from a remote
// caller of a dedicated device (lever 2). The kit certificate carries a
// shorter name than the census, so setup learns the census name.
func declarations(s *sc) {
	device, agent, f, address, res := dedicatedDevice(s)
	censusName := fakeaeat.Default().CensusName(fakeaeat.Default().Filings[0].NIF)
	s.check(strings.Contains(res.stdout, censusName), "setup learned the census name %s", censusName)
	device.calls(f)

	s.note("the agent machine gets the CLI only and connects")
	agent.as(userRoot, "install", "-m", "0755", installer, setup.BinaryPath)
	var pending client.ConnectStatus
	if !s.decode(agent.aeat(userAgent, "connect", address, "--no-wait", jsonFlag), &pending) || pending.Code == "" {
		s.fatal("connect gave no request code")
	}
	s.ok(device.aeat(userRoot, "callers", "approve", pending.Code), "root on the device approves the code")
	s.ok(agent.aeat(userAgent, "connect", address), "agent is connected")

	var outputs []result
	run := func(args ...string) result {
		r := agent.aeat(userAgent, args...)
		outputs = append(outputs, r)
		return r
	}
	s.ok(run("declarations", "list", "--year", yearIncome), "list of every model in text")
	var list proto.DeclarationsResult
	if s.decode(run("declarations", "list", "--year", yearIncome, jsonFlag), &list) {
		s.check(len(list.Filings) == filingsIncomeYear && list.Model == "", "%d filings of every model for %s", filingsIncomeYear, yearIncome)
	}
	out := "/home/" + userAgent + "/receipts"
	agent.as(userAgent, "mkdir", "-p", out)
	for _, args := range [][]string{
		{receiptIncome},
		{receiptWithholding, "--year", yearIncome},
	} {
		var saved struct {
			File string `json:"file"`
		}
		if s.decode(run(append(append([]string{"declarations", "receipt"}, args...), "--out", out, jsonFlag)...), &saved) {
			head, _ := agent.quiet("head", "-c", fmt.Sprint(len(pdfMagic)), saved.File)
			s.check(head == pdfMagic, "the agent machine has the receipt PDF %s", filepath.Base(saved.File))
		}
	}
	s.maskNIF(nifPerson)
	var check proto.NIFCheckResult
	if s.decode(run("nif", "check", nifPerson, namePerson, jsonFlag), &check) {
		s.check(check.Result == proto.NIFIdentified, "nif check: %s", proto.NIFIdentified)
	}
	leaked := false
	for _, r := range outputs {
		for _, filing := range fakeaeat.Default().Filings {
			leaked = leaked || strings.Contains(r.stdout+r.stderr, filing.CSV)
		}
	}
	s.check(!leaked, "no CSV in any output on the agent machine")
	// Two lists of every model; the receipt of model 100 asks each year
	// from this one back to 2025; the other receipt asks every model.
	yearsBack := time.Now().Year() - yearIncomeNumber + 1
	consultas := 3*len(soap.Models) + yearsBack
	n := device.calls(f)
	s.check(n[soap.ServiceConsultaExt] == consultas && n[soap.ServiceReceipt] == 2 && n[soap.ServiceVNif] == 1,
		"%d ConsultaExt, two receipts and one VNifV2 reached the AEAT", consultas)
}

// certSwap is the attack of finding M1 of the review: the agent owns the
// folder of the .p12 and, while setup runs as root, puts a link to a root
// file at its path. The fake AEAT delays the test request so the swap
// lands between the read and the wipe.
func certSwap(s *sc) {
	m := s.machine("", machineOptions{fake: true})
	f := m.startFake()
	cert := "/home/" + userAgent + "/" + filepath.Base(certPath)
	moved := cert + ".moved"
	const victim, content = "/etc/aeat-sys-victim", "only root may change this"
	m.sh(fmt.Sprintf("cp %s/%s.p12 %s && chown %s: %s && echo '%s' > %s && chmod 600 %s && ls -l %s %s",
		fakeDir, fakeaeat.ClientRSA, cert, userAgent, cert, content, victim, victim, cert, victim))
	m.fault(f, fakeaeat.Fault{Operation: soap.ServiceConsulta, Kind: fakeaeat.FaultDelay,
		Delay: fakeaeat.Duration(swapDelay), Count: 1})
	m.detach(userAgent, fmt.Sprintf("for i in $(seq 1200); do [ -e %s ] && break; sleep 0.1; done; mv %s %s && ln -s %s %s",
		setup.BinaryPath, cert, moved, victim, cert))

	flags := append([]string{"--cert", cert, "--here", "--yes-delete-cert", "--caller", userAgent, "--comparecer", comparecerOff}, devFlags(f)...)
	res := m.setup([]string{password}, flags...)
	s.ok(res, "setup finishes")
	m.sh("ls -l " + cert + " " + moved + " " + victim + "; cat " + victim)
	got, err := m.quiet("cat", victim)
	s.check(err == nil && strings.TrimSpace(got) == content, "root wrote nothing into the target of the link")
	link, _ := m.quiet("readlink", cert)
	s.check(strings.TrimSpace(link) == victim, "the link is still there; setup removed nothing")
	en := i18n.EN.S()
	s.check(strings.Contains(res.stdout, fmt.Sprintf(en.DeleteFailed, cert, en.CertReplaced)), "setup says it could not delete the path")
	s.check(!strings.Contains(res.stdout, en.Deleted), "setup does not say the certificate was deleted")
	s.ok(m.aeat(userAgent, "notifications", "list", jsonFlag), "the broker works")
}

func uninstall(s *sc) {
	m, _ := s.installedHere("--caller", userAgent, "--comparecer", comparecerOff)
	m.sh("ls -l " + setup.UnitDir + "/aeat-* " + setup.CredentialDir + " " + setup.BinaryPath + "; id " + userAgent)
	s.refused(m.aeat(userAgent, "uninstall", "--yes", jsonFlag), proto.CodeNotAdmin, "agent cannot uninstall")
	s.ok(m.aeat(userRoot, "uninstall", "--yes"), "root uninstalls")

	m.sh("ls -la " + setup.UnitDir + " " + setup.CredentialDir + " " + setup.ConfigDir + " " + setup.BinaryPath + " " +
		setup.RuntimeDir + " 2>&1; id " + userAgent + "; ls -l " + swtpmState)
	units, _ := m.quiet("sh", "-c", "ls "+setup.UnitDir+" | grep aeat || true")
	s.check(strings.TrimSpace(units) == "", "no unit of aeat is left")
	creds, _ := m.quiet("sh", "-c", "ls "+setup.CredentialDir+" 2>/dev/null | grep aeat || true")
	s.check(strings.TrimSpace(creds) == "", "no credential of aeat is left")
	for _, p := range []string{setup.ConfigDir, setup.BinaryPath, setup.RuntimeDir} {
		s.check(!m.exists(p), "%s is gone", p)
	}
	_, err := m.quiet("getent", "group", setup.GroupName)
	s.check(err != nil, "the group %s is gone", setup.GroupName)
	groups, _ := m.quiet("id", "--groups", "--name", userAgent)
	s.check(!slices.Contains(strings.Fields(groups), setup.GroupName), "agent is in no group of aeat")
	loaded, _ := m.quiet("systemctl", "show", "--property", "LoadState", "--value", brokerUnit)
	s.check(strings.TrimSpace(loaded) == "not-found", "systemd does not know %s", brokerUnit)
	state, _ := m.quiet("sh", "-c", "ls "+swtpmState)
	s.check(strings.TrimSpace(state) != "", "the TPM state is kept")
	s.check(m.brokerPID() == "", "no broker runs")
}
