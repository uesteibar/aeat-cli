package main

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/uesteibar/aeat-cli/internal/broker"
	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/fakeaeat"
	"github.com/uesteibar/aeat-cli/internal/i18n"
	"github.com/uesteibar/aeat-cli/internal/keychain"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/setup"
	"github.com/uesteibar/aeat-cli/internal/soap"
)

// The scenarios of a Mac: each one installs on the runner and uninstalls.
var macScenarios = []scenario{
	{"macos-install", "macOS: the LaunchDaemon as _aeat, mTLS signed in the Keychain, no way out for the key", macInstall},
	{"macos-update", "macOS: sudo aeat update keeps the keychain chain, and --rollback brings the older back", macUpdate},
	{"macos-broken-chain", "macOS: a binary copied by hand cannot sign; doctor names the fix and --rollback is it", macBrokenChain},
	{"macos-approval-human", "macOS: a password at each use, of 16 characters or more", macApprovalHuman},
	{"macos-uninstall", "macOS: uninstall leaves no user, group, daemon, keychain or file", macUninstall},
}

const (
	// shortUse has the 12 characters of Linux and not the 16 of macOS.
	shortUse       = "quince-letras15"
	macMinPassword = 16 // the least of a password at each use on macOS, as setup says
	unlocked       = "unlocked"
)

var (
	keychainPath = filepath.Join(setup.MacStateDir, keychain.File)
	passwordPath = filepath.Join(setup.MacStateDir, keychain.PasswordFile)
	agentFlags   = []string{"--caller", userAgent, "--comparecer", comparecerOff}
)

// macService checks that launchd runs the broker as ServiceUser.
func (s *sc) macService(m *box) {
	pid := m.waitBroker()
	if !s.check(pid != "", "launchd runs %s", setup.DaemonLabel) {
		m.journal()
		return
	}
	user := strings.TrimSpace(m.sh("ps -o user= -p " + pid).stdout)
	s.check(user == setup.ServiceUser, "the broker runs as %s: %q", setup.ServiceUser, user)
}

// apps is the access list of the key, as the installed binary reads it
// through its keychain child.
func (s *sc) apps(m *box) []string {
	req, err := json.Marshal(keychain.Request{Op: keychain.OpApps, Dir: setup.MacStateDir})
	s.must(err, "encode the request")
	res := m.sh("printf '%s' '" + string(req) + "' | sudo -u " + setup.ServiceUser + " HOME=" + setup.MacHomeDir + " " +
		setup.BinaryPath + " " + strings.Join(keychain.Command, " "))
	var resp keychain.Response
	if err := json.Unmarshal([]byte(strings.TrimSpace(res.stdout)), &resp); err != nil {
		s.check(false, "the keychain child answers in JSON: %v", err)
		return nil
	}
	s.check(resp.Code == "", "the keychain child lists the access list: %s", resp.Error)
	slices.Sort(resp.Apps)
	return resp.Apps
}

// signers checks that the access list names exactly paths.
func (s *sc) signers(m *box, paths ...string) {
	slices.Sort(paths)
	got := s.apps(m)
	s.check(slices.Equal(got, paths), "the access list of the key is %v: %v", paths, got)
}

func macInstall(s *sc) {
	m, _ := s.installedHere(agentFlags...)
	s.macService(m)
	s.listsAs(m, userAgent, "agent lists through the broker: mTLS signed in the Keychain")
	m.sh("ls -la " + setup.MacStateDir)
	s.check(m.owner(setup.MacStateDir) == setup.ServiceUser+":"+setup.ServiceUser+" 700", "%s is of %s alone", setup.MacStateDir, setup.ServiceUser)
	s.signers(m, setup.BinaryPath)
	r := s.doctorReport(m, userRoot)
	for _, id := range []string{setup.CheckDaemon, setup.CheckServiceUser, setup.CheckFiles, setup.CheckKeychain} {
		s.check(checkState(r, id) == setup.StateOK, "doctor: %s is ok: %s", id, checkText(r, id))
	}

	s.note("the user of the agents cannot open the keychain nor read its password")
	for _, p := range []string{keychainPath, passwordPath} {
		res := m.as(userAgent, "cat", p)
		s.check(res.code != 0 && strings.Contains(res.stderr, denied), "agent cannot read %s", p)
	}
	res := m.as(userAgent, "security", "show-keychain-info", keychainPath)
	s.failed(res, "agent cannot open the keychain with security")

	s.note("root unlocks the keychain with its password file: on macOS root can take the key, as the README says")
	res = m.sh("security unlock-keychain -p \"$(cat " + passwordPath + ")\" " + keychainPath + " && echo " + unlocked)
	s.check(strings.Contains(res.stdout, unlocked), "root unlocks the keychain")
}

func macUpdate(s *sc) {
	m := s.olderInstalled()
	s.signers(m, setup.BinaryPath)
	m.publish(newerVersion, s.release(s.bins.newer, newerNotes, nil))

	s.note("sudo aeat update --yes: the installed binary authorizes the new one, which takes the old entry out")
	res := m.aeat(userRoot, "update", "--yes")
	if !s.ok(res, "sudo aeat update --yes") {
		m.journal()
		s.fatal("the update failed")
	}
	s.check(strings.Contains(res.stdout+res.stderr, olderVersion+" → "+newerVersion), "update says %s → %s", olderVersion, newerVersion)
	s.check(m.version(setup.BinaryPath) == newerVersion, "%s is %s", setup.BinaryPath, newerVersion)
	s.check(m.version(setup.PreviousPath) == olderVersion, "%s is %s", setup.PreviousPath, olderVersion)
	s.check(m.owner(setup.BinaryPath) == macRootOwn, "%s is %s", setup.BinaryPath, macRootOwn)
	s.signers(m, setup.BinaryPath, setup.PreviousPath)
	s.macService(m)
	s.listsAs(m, userAgent, "agent lists through the broker of "+newerVersion)
	var st proto.StatusResult
	if s.decode(m.aeat(userAgent, "status", jsonFlag), &st) {
		s.check(st.Version == newerVersion, "the broker runs %s: %s", newerVersion, st.Version)
	}
	r := s.doctorReport(m, userRoot)
	s.check(checkState(r, setup.CheckKeychain) == setup.StateOK, "doctor: %s may sign", setup.BinaryPath)

	s.note("sudo aeat update --rollback brings %s back, and it may still sign", olderVersion)
	var got setup.SelfUpdated
	if s.decode(m.aeat(userRoot, "update", "--rollback", "--yes", jsonFlag), &got) {
		s.check(got.From == newerVersion && got.To == olderVersion && got.Changed, "update --rollback --json: %+v", got)
	}
	s.check(m.version(setup.BinaryPath) == olderVersion, "%s is %s", setup.BinaryPath, olderVersion)
	s.signers(m, setup.BinaryPath, setup.PreviousPath)
	s.listsAs(m, userAgent, "agent lists through the broker of "+olderVersion)
}

func macBrokenChain(s *sc) {
	m := s.olderInstalled()
	m.publish(newerVersion, s.release(s.bins.newer, newerNotes, nil))
	if !s.ok(m.aeat(userRoot, "update", "--yes"), "sudo aeat update --yes") {
		m.journal()
		s.fatal("the update failed")
	}

	s.note("a binary copied by hand over %s, and the broker started again", setup.BinaryPath)
	other := optDir + "/aeat-other"
	s.must(m.copyIn(s.bins.hook, other), "copy another aeat")
	m.sh("rm -f " + setup.BinaryPath + " && cp " + other + " " + setup.BinaryPath + " && chmod 0755 " + setup.BinaryPath +
		" && launchctl kickstart -k system/" + setup.DaemonLabel)
	s.failed(m.aeat(userAgent, "notifications", "list", jsonFlag), "agent cannot list")
	logged := m.sh("tail -n " + journalLines + " " + setup.MacLogPath).stdout
	s.check(strings.Contains(logged, broker.ErrKeychainNotAuthorized.Error()), "the broker says why in %s", setup.MacLogPath)
	r := s.doctorReport(m, userRoot)
	i := slices.IndexFunc(r.Checks, func(c setup.Check) bool { return c.ID == setup.CheckKeychain })
	if s.check(i >= 0, "doctor has the check %s", setup.CheckKeychain) {
		c := r.Checks[i]
		s.check(c.State == setup.StateFailed && c.Text == i18n.EN.Sec().KeychainNotAuthorized && c.Fix == setup.FixRollback,
			"doctor: %q, fix %q", c.Text, c.Fix)
	}
	m.aeat(userRoot, "doctor")

	s.note("sudo aeat update --rollback: %s is back, the keychain trusts it", olderVersion)
	if !s.ok(m.aeat(userRoot, "update", "--rollback", "--yes"), "sudo aeat update --rollback --yes") {
		m.journal()
	}
	s.check(m.version(setup.BinaryPath) == olderVersion, "%s is %s", setup.BinaryPath, olderVersion)
	s.macService(m)
	s.listsAs(m, userAgent, "agent lists again")
	r = s.doctorReport(m, userRoot)
	s.check(checkState(r, setup.CheckKeychain) == setup.StateOK, "doctor: %s may sign", setup.BinaryPath)
}

// macApprovalHuman is approvalHuman on a Mac: the keychain opens only
// with the password, which must have 16 characters.
func macApprovalHuman(s *sc) {
	m := s.machine("", machineOptions{fake: true})
	f := m.startFake()
	m.cert(fakeaeat.ClientRSA)
	res := m.setup([]string{shortUse, usePassword, usePassword, password},
		setupFlags(f, append(agentFlags, approvalFlag, config.ApprovalHuman)...)...)
	if !s.ok(res, "setup --approval human") {
		m.journal()
		s.fatal("setup failed")
	}
	t := i18n.EN.S()
	// The line wraps on the terminal: compare its words.
	s.check(strings.Contains(strings.Join(strings.Fields(res.stdout), " "), fmt.Sprintf(t.MacPasswordWhy, macMinPassword)), "setup says why macOS needs %d characters", macMinPassword)
	s.check(strings.Contains(res.stdout, t.PasswordTooShort), "setup refuses %d characters", len(shortUse))
	m.sh("ls -la " + setup.MacStateDir)
	s.check(!m.exists(passwordPath), "no password file: %s", passwordPath)
	s.macService(m)

	s.note("status needs no password; a verb without a terminal is refused")
	var st proto.StatusResult
	if s.decode(m.aeat(userAgent, "status", jsonFlag), &st) {
		s.check(st.Approval == proto.ApprovalHuman, "status: approval %q", st.Approval)
	}
	s.refused(m.aeat(userAgent, "notifications", "list", jsonFlag), proto.CodeApprovalRequired, "list without a terminal")

	s.note("a wrong password, typed in a terminal")
	s.refused(m.typing(userAgent, wrongUse, "notifications", "list", jsonFlag), proto.CodeApprovalWrong, "list with a wrong password")
	r := s.doctorReport(m, userRoot)
	s.check(checkState(r, setup.CheckApproval) == setup.StateWarning, "doctor: no timer can check")
	s.check(checkState(r, setup.CheckOffline) == setup.StateWarning, "doctor: the keychain file can be guessed offline")
	s.check(checkState(r, setup.CheckKeychain) == setup.StateSkipped, "doctor does not open a keychain that needs the password")

	s.note("the right password")
	var list proto.ListResult
	if s.decode(m.typing(userAgent, usePassword, "notifications", "list", jsonFlag), &list) {
		s.check(len(list.Items) > 0, "agent lists with the right password, %d items", len(list.Items))
	}
	s.refused(m.aeat(userAgent, "notifications", "list", jsonFlag), proto.CodeApprovalRequired, "the next use asks again")

	s.note("--remember keeps it; aeat lock forgets it")
	s.ok(m.typing(userAgent, usePassword, "notifications", "list", rememberFlag, rememberFor, jsonFlag), "list --remember "+rememberFor)
	s.listsAs(m, userAgent, "the next use, without a terminal, needs no password")
	var lock proto.LockResult
	if s.decode(m.aeat(userAgent, "lock", jsonFlag), &lock) {
		s.check(lock.Forgotten, "aeat lock forgot the password")
	}
	s.refused(m.aeat(userAgent, "notifications", "list", jsonFlag), proto.CodeApprovalRequired, "after aeat lock the use asks again")

	s.macChangesApproval(m, f)
}

// macChangesApproval changes the approval of a Mac set up with a password
// at each use: to agent, and back to human. The daemon stays in its own
// session, which keeps the keychain as it left it.
func (s *sc) macChangesApproval(m *box, f fakeaeat.Manifest) {
	t := i18n.EN.S()
	s.note("human → agent: a wrong current password changes nothing")
	res := m.setup([]string{wrongUse}, approvalFlag, config.ApprovalAgent)
	s.failed(res, "setup --approval agent with a wrong password")
	s.check(strings.Contains(res.stdout, t.ApprovalWrong), "setup says the password is wrong")

	s.note("human → agent with the right one")
	res = m.setup([]string{usePassword}, approvalFlag, config.ApprovalAgent)
	if !s.ok(res, "setup --approval agent") {
		m.journal()
	}
	s.check(strings.Contains(res.stdout, fmt.Sprintf(t.ApprovalChosen, t.ApprovalPermanent)), "setup: %s", t.ApprovalPermanent)
	s.listsAs(m, userAgent, "agent lists without a password")

	s.note("agent → human, and the test after the password change fails")
	m.fault(f, fakeaeat.Fault{Operation: soap.ServiceConsulta, Kind: fakeaeat.FaultHTTP500})
	res = m.setup([]string{usePassword, usePassword}, approvalFlag, config.ApprovalHuman)
	m.clearFaults(f)
	s.failed(res, "setup --approval human while the AEAT fails")
	s.check(strings.Contains(res.stdout, t.NothingChanged), "setup says %q", t.NothingChanged)
	s.check(m.exists(passwordPath), "the password file is back: %s", passwordPath)
	s.macService(m)
	s.listsAs(m, userAgent, "the broker still serves without a password")

	s.note("agent → human, while the daemon holds the keychain open")
	res = m.setup([]string{usePassword, usePassword}, approvalFlag, config.ApprovalHuman)
	if !s.ok(res, "setup --approval human on an agent broker") {
		m.journal()
	}
	s.check(strings.Contains(res.stdout, fmt.Sprintf(t.ApprovalChosen, t.ApprovalEachUse)), "setup: %s", t.ApprovalEachUse)
	s.check(!m.exists(passwordPath), "no password file: %s", passwordPath)
	s.refused(m.aeat(userAgent, "notifications", "list", jsonFlag), proto.CodeApprovalRequired, "list asks for the password again")
	var list proto.ListResult
	if s.decode(m.typing(userAgent, usePassword, "notifications", "list", jsonFlag), &list) {
		s.check(len(list.Items) > 0, "agent lists with the password of the change, %d items", len(list.Items))
	}
}

func macUninstall(s *sc) {
	m, _ := s.installedHere(agentFlags...)
	s.macService(m)
	s.refused(m.aeat(userAgent, "uninstall", "--yes", jsonFlag), proto.CodeNotAdmin, "agent cannot uninstall")
	s.ok(m.aeat(userRoot, "uninstall", "--yes"), "root uninstalls")

	m.sh("ls -la " + setup.MacStateDir + " " + setup.MacSocketDir + " " + setup.ConfigDir + " " + setup.LibDir + " " +
		setup.BinaryPath + " " + setup.DaemonPlist + " 2>&1; id " + userAgent)
	for _, p := range []string{setup.DaemonPlist, setup.MacStateDir, setup.MacSocketDir, setup.ConfigDir, setup.LibDir, setup.BinaryPath} {
		s.check(!m.exists(p), "%s is gone", p)
	}
	_, err := m.quiet("launchctl", "print", "system/"+setup.DaemonLabel)
	s.check(err != nil, "launchd does not know %s", setup.DaemonLabel)
	for _, rec := range []string{"/Users/" + setup.ServiceUser, "/Groups/" + setup.ServiceUser, "/Groups/" + setup.GroupName} {
		_, err := m.quiet("dscl", ".", "-read", rec)
		s.check(err != nil, "no record %s", rec)
	}
	groups, _ := m.quiet("id", "-Gn", userAgent)
	s.check(!slices.Contains(strings.Fields(groups), setup.GroupName), "agent is in no group of aeat")
	left, _ := m.quiet("sh", "-c", "pgrep -f '"+setup.BinaryPath+" broker' || true")
	s.check(strings.TrimSpace(left) == "", "no broker runs")
}
