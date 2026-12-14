package setup

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/i18n"
	"github.com/uesteibar/aeat-cli/internal/keychain"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/system"
)

const (
	daemonRunning = "system/" + DaemonLabel + " = {\n\tstate = running\n\tpid = 412\n}\n"
	sipOn         = "System Integrity Protection status: enabled.\n"
	sipOff        = "System Integrity Protection status: disabled.\n"
)

// macDoctorEnv is a Mac with aeat installed as setup leaves it: the
// LaunchDaemon runs, FileVault and SIP are on, and the files of the
// state folder belong to ServiceUser.
func macDoctorEnv(t *testing.T, approval string) *env {
	t.Helper()
	e := macInstalledAs(t, approval)
	e.run.out[cmdLaunchctl+" print "+daemonTarget()] = []byte(daemonRunning)
	e.run.out[cmdCsrutil+" status"] = []byte(sipOn)
	return e
}

func (e *env) macDoctor() Report {
	e.t.Helper()
	return Doctor(context.Background(), e.macDeps(), DoctorOptions{Lang: i18n.EN, Root: true, Status: e.b.Status})
}

func TestMacDoctorChecksTheMac(t *testing.T) {
	e := macDoctorEnv(t, config.ApprovalAgent)
	r := e.macDoctor()
	want := map[string]CheckState{
		CheckLinuxOnly: StateSkipped, CheckDaemon: StateOK, CheckServiceUser: StateOK, CheckKey: StateOK,
		CheckDisk: StateOK, CheckSIP: StateOK, CheckBinary: StateOK, CheckFiles: StateOK, CheckKeychain: StateOK,
		CheckBroker: StateOK, CheckCallers: StateOK, CheckRootRisk: StateOK,
	}
	got := r.states()
	for id, state := range want {
		if got[id] != state {
			t.Errorf("%s: %s, want %s (%+v)", id, got[id], state, r.check(t, id))
		}
	}
	for _, id := range []string{CheckSystemd, CheckTPM, CheckUnits, CheckDropIns, CheckLockout} {
		if _, ok := got[id]; ok {
			t.Errorf("check %s of Linux on a Mac", id)
		}
	}
	if e.run.ran(keychainCommandPrefix(e)) == nil {
		t.Fatalf("doctor did not ask the keychain: %v", e.run.lines())
	}
}

// On macOS a new window is enough to get the group: no logout.
func TestMacDoctorFromASessionThatLacksTheGroup(t *testing.T) {
	e := macDoctorEnv(t, config.ApprovalAgent)
	status := func(context.Context) (proto.StatusResult, *proto.Error) {
		return proto.StatusResult{}, &proto.Error{Code: proto.CodeSessionNeedsGroup}
	}
	r := Doctor(context.Background(), e.macDeps(), DoctorOptions{Lang: i18n.EN, Status: status})
	want := "Open a new Terminal window or tab."
	if c := r.check(t, CheckBroker); c.State != StateWarning || c.Fix != want {
		t.Fatalf("broker check %+v, want a warning with the fix %q", c, want)
	}
}

func TestMacDoctorSaysWhatIsWrong(t *testing.T) {
	e := macDoctorEnv(t, config.ApprovalAgent)
	delete(e.run.out, cmdLaunchctl+" print "+daemonTarget())
	e.run.fail = map[string]error{cmdLaunchctl + " print": os.ErrNotExist}
	e.run.out[cmdFdesetup+" status"] = []byte("FileVault is Off.\n")
	e.run.out[cmdCsrutil+" status"] = []byte(sipOff)
	if err := os.Chmod(e.path(MacStateDir), 0o755); err != nil {
		t.Fatal(err)
	}
	r := e.macDoctor()
	for id, state := range map[string]CheckState{
		CheckDaemon: StateFailed, CheckDisk: StateWarning, CheckSIP: StateWarning, CheckFiles: StateFailed,
	} {
		c := r.check(t, id)
		if c.State != state || c.Reason == "" || c.Fix == "" {
			t.Errorf("%s: %+v, want %s with a reason and a fix", id, c, state)
		}
	}
}

// csrutil and fdesetup add to their line when SIP is only partly on or
// the disk is being encrypted or decrypted: doctor counts only the exact
// line as on.
func TestMacDoctorReadsTheStatusLinesExactly(t *testing.T) {
	for _, tc := range []struct {
		name, cmd, out, check string
	}{
		{"SIP with a custom configuration", cmdCsrutil, "System Integrity Protection status: enabled (Custom Configuration).\n\nConfiguration:\n\tFilesystem Protections: disabled\n", CheckSIP},
		{"FileVault while it decrypts", cmdFdesetup, "FileVault is On.\nDecryption in progress: Percent completed = 12.5\n", CheckDisk},
		{"FileVault while it encrypts", cmdFdesetup, "FileVault is On.\nEncryption in progress: Percent completed = 40.0\n", CheckDisk},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := macDoctorEnv(t, config.ApprovalAgent)
			e.run.out[tc.cmd+" status"] = []byte(tc.out)
			if c := e.macDoctor().check(t, tc.check); c.State != StateWarning {
				t.Fatalf("%+v, want a warning", c)
			}
		})
	}
}

// Doctor checks the service user as setup does before it reuses one.
func TestMacDoctorChecksTheServiceUser(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*env)
	}{
		{"a uid outside the daemon range", func(e *env) { e.serviceUser().UID = 501 }},
		{"a login shell", func(e *env) { e.serviceUser().Shell = "/bin/zsh" }},
		{"another group", func(e *env) {
			e.m.groups = append(e.m.groups, system.Group{Name: macAdminGroup, GID: 80, Members: []string{ServiceUser}})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := macDoctorEnv(t, config.ApprovalAgent)
			tc.change(e)
			c := e.macDoctor().check(t, CheckServiceUser)
			if c.State != StateFailed || c.Reason == "" {
				t.Fatalf("%+v, want a failure with a reason", c)
			}
		})
	}
}

func (e *env) serviceUser() *system.User {
	for i := range e.m.users {
		if e.m.users[i].Name == ServiceUser {
			return &e.m.users[i]
		}
	}
	e.t.Fatalf("no user %s", ServiceUser)
	return nil
}

func TestMacDoctorSaysTheBinaryIsNotAuthorized(t *testing.T) {
	for _, tc := range []struct {
		name     string
		previous *keychain.Response // nil: no aeat.previous
		fix      string
	}{
		{"the previous binary is", &keychain.Response{}, FixRollback},
		{"no binary is", &keychain.Response{Code: keychain.FailNotAuthorized, Error: "not authorized"}, FixSetupCert},
		{"there is no previous binary", nil, FixSetupCert},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := macDoctorEnv(t, config.ApprovalAgent)
			e.keychainAnswer(BinaryPath, keychain.Response{Code: keychain.FailNotAuthorized, Error: "not authorized"})
			if tc.previous != nil {
				e.put(PreviousPath, fakeBinary(oldVersion))
				e.keychainAnswer(PreviousPath, *tc.previous)
			}
			c := e.macDoctor().check(t, CheckKeychain)
			if c.State != StateFailed || c.Text != i18n.EN.Sec().KeychainNotAuthorized || c.Fix != tc.fix {
				t.Fatalf("%+v, want the line of a binary out of the keychain and %q", c, tc.fix)
			}
		})
	}
}

// launchd holds a daemon that exits at each start: no socket, so the
// client finds no broker.
func TestMacDoctorSaysTheBrokerKeepsStopping(t *testing.T) {
	const crashing = "system/" + DaemonLabel + " = {\n\tstate = spawn scheduled\n\truns = 46\n\tlast exit code = 1\n}\n"
	noBroker := func(context.Context) (proto.StatusResult, *proto.Error) {
		return proto.StatusResult{}, &proto.Error{Code: proto.CodeNotSetUp, Detail: proto.DetailNoBroker, Message: "no broker is set up: no socket"}
	}
	s := i18n.ES.Sec()
	for _, tc := range []struct {
		name string
		root bool
		fix  string
	}{
		{"as a person", false, FixMacDoctorRoot},
		{"as root", true, FixMacLog},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := macDoctorEnv(t, config.ApprovalAgent)
			e.run.out[cmdLaunchctl+" print "+daemonTarget()] = []byte(crashing)
			_, e.b.statusErr = noBroker(context.Background()) // what root asks
			r := Doctor(context.Background(), e.macDeps(), DoctorOptions{Lang: i18n.ES, Root: tc.root, Status: noBroker})
			daemon := r.check(t, CheckDaemon)
			if daemon.State != StateFailed || daemon.Text != fmt.Sprintf(s.DaemonStops, DaemonLabel) || daemon.Fix != tc.fix {
				t.Errorf("%+v, want a LaunchDaemon that keeps stopping and %q", daemon, tc.fix)
			}
			c := r.check(t, CheckBroker)
			if c.State != StateFailed || c.Text != fmt.Sprintf(s.BrokerDown, s.BrokerStops) || c.Fix != tc.fix {
				t.Errorf("%+v, want a broker that stops as it starts and %q", c, tc.fix)
			}
		})
	}
}

func TestDoctorSaysWhyTheBrokerDoesNotAnswer(t *testing.T) {
	s := i18n.ES.Sec()
	for _, tc := range []struct {
		name string
		err  *proto.Error
		why  string
	}{
		{"there is no socket", &proto.Error{Code: proto.CodeNotSetUp, Detail: proto.DetailNoBroker, Message: "no broker is set up"}, fmt.Sprintf(s.BrokerNoSocket, config.DefaultSocket)},
		{"nothing answers", &proto.Error{Code: proto.CodeBrokerDown, Message: "connection refused"}, s.BrokerSilent},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := macDoctorEnv(t, config.ApprovalAgent)
			status := func(context.Context) (proto.StatusResult, *proto.Error) { return proto.StatusResult{}, tc.err }
			r := Doctor(context.Background(), e.macDeps(), DoctorOptions{Lang: i18n.ES, Status: status})
			c := r.check(t, CheckBroker)
			if c.Text != fmt.Sprintf(s.BrokerDown, tc.why) || c.Detail != tc.err.Message {
				t.Errorf("%+v, want %q and the raw error in the detail", c, tc.why)
			}
		})
	}
}

func TestMacDoctorSaysTheKeychainDoesNotOpen(t *testing.T) {
	e := macDoctorEnv(t, config.ApprovalAgent)
	e.keychainAnswer(BinaryPath, keychain.Response{Code: keychain.FailWrongPassword, Error: "wrong password"})
	c := e.macDoctor().check(t, CheckKeychain)
	if c.State != StateFailed || c.Text != i18n.EN.Sec().KeychainWrongPassword || c.Fix != FixSetupCert {
		t.Fatalf("%+v, want a keychain that the password of this Mac does not open, and %q", c, FixSetupCert)
	}
}

func TestMacDoctorWithAPasswordAtEachUse(t *testing.T) {
	e := macDoctorEnv(t, config.ApprovalHuman)
	r := e.macDoctor()
	if c := r.check(t, CheckApproval); c.State != StateWarning {
		t.Errorf("approval %+v", c)
	}
	if c := r.check(t, CheckOffline); c.State != StateWarning || c.Reason == "" {
		t.Errorf("offline guesses %+v", c)
	}
	if c := r.check(t, CheckKeychain); c.State != StateSkipped {
		t.Errorf("the keychain needs the password at each use, and doctor does not ask it: %+v", c)
	}
	if e.run.ran(keychainCommandPrefix(e)) != nil {
		t.Fatalf("doctor opened the keychain without the password: %v", e.run.lines())
	}
}

func TestMacDoctorCountsTheAdminGroupAsSudo(t *testing.T) {
	e := macDoctorEnv(t, config.ApprovalAgent)
	e.m.groups = append(e.m.groups,
		system.Group{Name: macAdminGroup, GID: 80, Members: []string{userAgent}},
		system.Group{Name: system.GroupDocker, GID: 101, Members: []string{userAgent}})
	c := e.macDoctor().check(t, CheckRootRisk)
	if c.State != StateWarning || !strings.Contains(c.Text, userAgent) || !strings.Contains(c.Text, macAdminGroup) {
		t.Fatalf("a caller in admin can sudo: %+v", c)
	}
	if strings.Contains(c.Text, system.GroupDocker) {
		t.Fatalf("Docker Desktop runs in a VM, the group docker is no way to root here: %+v", c)
	}
}

func TestMacDoctorKeyCheckTestsRealSignature(t *testing.T) {
	t.Run("failed signature fails CheckKey", func(t *testing.T) {
		e := macDoctorEnv(t, config.ApprovalAgent)
		e.keychainAnswer(BinaryPath, keychain.Response{Code: keychain.FailNotAuthorized, Error: "not authorized"})
		r := e.macDoctor()
		if c := r.check(t, CheckKey); c.State != StateFailed {
			t.Fatalf("CheckKey = %+v, want failed", c)
		}
	})
	t.Run("without root CheckKey is skipped", func(t *testing.T) {
		e := macDoctorEnv(t, config.ApprovalAgent)
		r := Doctor(context.Background(), e.macDeps(), DoctorOptions{Lang: i18n.EN, Root: false, Status: e.b.Status})
		if c := r.check(t, CheckKey); c.State != StateSkipped {
			t.Fatalf("CheckKey = %+v, want skipped", c)
		}
	})
	t.Run("human approval skips CheckKey", func(t *testing.T) {
		e := macDoctorEnv(t, config.ApprovalHuman)
		r := e.macDoctor()
		if c := r.check(t, CheckKey); c.State != StateSkipped {
			t.Fatalf("CheckKey = %+v, want skipped", c)
		}
	})
	t.Run("writable parent of MacStateDir fails CheckFiles", func(t *testing.T) {
		e := macDoctorEnv(t, config.ApprovalAgent)
		parent := filepath.Dir(e.path(MacStateDir))
		if err := os.Chmod(parent, 0o777); err != nil {
			t.Fatal(err)
		}
		if c := e.macDoctor().check(t, CheckFiles); c.State != StateFailed {
			t.Fatalf("CheckFiles = %+v, want failed", c)
		}
	})
}
