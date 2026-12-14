package setup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/i18n"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/system"
)

const (
	deviceAddress = "broker-pi.tailnet.ts.net:7443"
	userAdmin     = "admin"
	adminHome     = "/home/admin"
	rootHome      = "/root"
)

// configure writes the configuration of an installed broker, next to its
// binary and its units.
func (e *env) configure(st config.Settings) {
	e.t.Helper()
	e.installBinary(modeBinary)
	if err := os.MkdirAll(e.path(UnitDir), 0o755); err != nil {
		e.t.Fatal(err)
	}
	for _, u := range unitsOf(st).files() {
		if err := os.WriteFile(e.path(filepath.Join(UnitDir, u.name)), []byte(u.content), modeUnit); err != nil {
			e.t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Dir(e.path(ConfigPath)), 0o755); err != nil {
		e.t.Fatal(err)
	}
	data, err := st.Render()
	if err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(e.path(ConfigPath), data, 0o644); err != nil {
		e.t.Fatal(err)
	}
}

func hereSettings(callers ...string) config.Settings {
	return config.Settings{Environment: "production", Comparecer: config.ComparecerOff, Local: callers}
}

func deviceSettings() config.Settings {
	return config.Settings{Environment: "production", Comparecer: config.ComparecerOff, Network: "0.0.0.0:7443"}
}

func (e *env) doctor(o DoctorOptions) Report {
	e.t.Helper()
	if o.Lang == "" {
		o.Lang = i18n.EN
	}
	return Doctor(context.Background(), e.deps(), o)
}

func asRoot() DoctorOptions { return DoctorOptions{Root: true} }

// states maps each check to its state.
func (r Report) states() map[string]CheckState {
	m := map[string]CheckState{}
	for _, c := range r.Checks {
		m[c.ID] = c.State
	}
	return m
}

func (r Report) check(t *testing.T, id string) Check {
	t.Helper()
	for _, c := range r.Checks {
		if c.ID == id {
			return c
		}
	}
	t.Fatalf("no check %s in %+v", id, r.Checks)
	return Check{}
}

func TestDoctorOnAMachineWithLever1(t *testing.T) {
	e := newEnv(t)
	e.configure(hereSettings(userAgent))
	e.b.status.Certificate.DaysLeft = 600
	r := e.doctor(asRoot())
	if r.Role != RoleHere || r.Levers != (Levers{Isolate: LeverOn, Move: LeverOff}) {
		t.Fatalf("role %s, levers %+v", r.Role, r.Levers)
	}
	for _, id := range []string{CheckSystemd, CheckTPM, CheckDisk, CheckBroker, CheckCertificate, CheckComparecer, CheckCallers, CheckRootRisk} {
		if got := r.states()[id]; got != StateOK {
			t.Errorf("%s: %s, want ok (%+v)", id, got, r.Checks)
		}
	}
	if !strings.Contains(r.check(t, CheckCallers).Text, userAgent) {
		t.Errorf("callers: %+v", r.check(t, CheckCallers))
	}
	if len(r.Risks) != 1 || r.Risks[0] != i18n.EN.Sec().RiskMove {
		t.Fatalf("risks %q", r.Risks)
	}
}

// A broker of the AEAT test environment gets a warning; one of production
// has no environment line.
func TestDoctorWarnsAboutPreproduction(t *testing.T) {
	e := newEnv(t)
	e.configure(hereSettings(userAgent))
	if _, found := e.doctor(asRoot()).states()[CheckEnvironment]; found {
		t.Fatal("production has an environment check")
	}
	st := hereSettings(userAgent)
	st.Environment = "preproduction"
	e.configure(st)
	for _, lang := range []i18n.Lang{i18n.ES, i18n.EN} {
		c := e.doctor(DoctorOptions{Root: true, Lang: lang}).check(t, CheckEnvironment)
		if c.State != StateWarning || !strings.Contains(c.Text, lang.Preproduction()) || c.Reason == "" || c.Fix == "" {
			t.Fatalf("%s: %+v", lang, c)
		}
	}
}

func TestDoctorWarnsWhileTraceIsOn(t *testing.T) {
	e := newEnv(t)
	e.configure(hereSettings(userAgent))
	if _, found := e.doctor(asRoot()).states()[CheckTrace]; found {
		t.Fatal("trace off has a trace check")
	}
	st := hereSettings(userAgent)
	st.Trace = config.TraceOn
	e.configure(st)
	for _, lang := range []i18n.Lang{i18n.ES, i18n.EN} {
		c := e.doctor(DoctorOptions{Root: true, Lang: lang}).check(t, CheckTrace)
		if c.State != StateWarning || !strings.Contains(c.Text, TraceDir) || c.Reason == "" || !strings.Contains(c.Fix, "sudo aeat config set trace off") {
			t.Fatalf("%s: %+v", lang, c)
		}
	}
}

// Every check that is not ok gives a reason and a fix.
func TestDoctorFindsTheProblems(t *testing.T) {
	cases := []struct {
		name  string
		setup func(e *env)
		id    string
		state CheckState
	}{
		{"no TPM", func(e *env) { e.m.tpm = errors.New("no tpm2 device") }, CheckTPM, StateFailed},
		{"plain disk", func(e *env) { e.m.enc = system.Encryption{Known: true, FSType: "ext4"} }, CheckDisk, StateWarning},
		{"comparecer on", func(e *env) {
			st := hereSettings(userAgent)
			st.Comparecer = config.ComparecerOn
			e.configure(st)
		}, CheckComparecer, StateWarning},
		{"all users", func(e *env) { e.configure(config.Settings{Comparecer: config.ComparecerOff, LocalAll: true}) }, CheckCallers, StateWarning},
		// A caller that can become root was allowed by the person:
		// doctor warns, it does not fail.
		{"a caller in docker with the daemon on", func(e *env) { e.configure(hereSettings(userDocker)) }, CheckRootRisk, StateWarning},
		{"a caller with sudo without password", func(e *env) { e.configure(hereSettings(userSudo)) }, CheckRootRisk, StateWarning},
		{"a caller in docker with the daemon off", func(e *env) {
			e.configure(hereSettings(userDocker))
			e.m.risks[userDocker] = system.RootRisk{Paths: []system.RootPath{{Group: system.GroupDocker}}}
		}, CheckRootRisk, StateWarning},
		{"the broker does not answer", func(e *env) {
			e.b.statusErr = proto.Errorf(proto.CodeBrokerDown, "connection refused")
		}, CheckBroker, StateFailed},
		{"the certificate expires soon", func(e *env) { e.b.status.Certificate.DaysLeft = 10 }, CheckCertificate, StateWarning},
		{"the certificate expired", func(e *env) { e.b.status.Certificate.DaysLeft = -1 }, CheckCertificate, StateFailed},
		{"old systemd", func(e *env) { e.m.systemd = 249 }, CheckSystemd, StateFailed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			e.configure(hereSettings(userAgent))
			e.b.status.Certificate.DaysLeft = 600
			tc.setup(e)
			c := e.doctor(asRoot()).check(t, tc.id)
			if c.State != tc.state || c.Reason == "" || c.Fix == "" {
				t.Fatalf("%+v, want %s with a reason and a fix", c, tc.state)
			}
		})
	}
}

func TestDoctorSaysWhyComparecerOnMatters(t *testing.T) {
	for _, lang := range []i18n.Lang{i18n.EN, i18n.ES} {
		e := newEnv(t)
		st := hereSettings(userAgent)
		st.Comparecer = config.ComparecerOn
		e.configure(st)
		c := e.doctor(DoctorOptions{Root: true, Lang: lang}).check(t, CheckComparecer)
		// The reason is the law behind the warning; the command is only
		// in the fix, and the one there turns it off.
		if !strings.Contains(c.Reason, "39/2015") || strings.Contains(c.Reason, "aeat ") {
			t.Errorf("%s: reason %q", lang, c.Reason)
		}
		if want := "sudo aeat config set notifications.comparecer off"; c.Fix != want {
			t.Errorf("%s: fix %q, want %q", lang, c.Fix, want)
		}
	}
}

// A caller in docker with the daemon off whose sudo rules could not be
// read: doctor must say both, not only the first.
func TestDoctorKeepsTheUnknownSudoRulesOfACallerInDocker(t *testing.T) {
	e := newEnv(t)
	e.configure(hereSettings(userDocker))
	sudoFailed := errors.New("sudo: exit status 1")
	e.m.risks[userDocker] = system.RootRisk{Paths: []system.RootPath{{Group: system.GroupDocker}}, SudoErr: sudoFailed}
	c := e.doctor(asRoot()).check(t, CheckRootRisk)
	sec := i18n.EN.Sec()
	idle := fmt.Sprintf(sec.RootIdle, userDocker)
	unknown := fmt.Sprintf(sec.RootUnknown, userDocker, sudoFailed)
	if c.State != StateWarning || !strings.Contains(c.Text, idle) || !strings.Contains(c.Text, unknown) {
		t.Fatalf("%+v, want a warning with %q and %q", c, idle, unknown)
	}
}

// One caller that can become root must not hide the others: each risk
// of each caller is said.
func TestDoctorSaysEveryRiskOfTheCallers(t *testing.T) {
	e := newEnv(t)
	e.configure(hereSettings(userDocker, userAgent, userBob))
	e.m.risks[userAgent] = system.RootRisk{Sudo: system.SudoPassword}
	e.m.risks[userBob] = system.RootRisk{Paths: []system.RootPath{{Group: system.GroupDocker}}}
	c := e.doctor(asRoot()).check(t, CheckRootRisk)
	sec := i18n.EN.Sec()
	for _, want := range []string{
		fmt.Sprintf(sec.RootExposed, userDocker, sec.WayDocker),
		fmt.Sprintf(sec.RootSudoPassword, userAgent),
		fmt.Sprintf(sec.RootIdle, userBob),
	} {
		if c.State != StateWarning || !strings.Contains(c.Text, want) {
			t.Errorf("%+v, want a warning with %q", c, want)
		}
	}
}

func TestDoctorWithAllUsersSaysLever1IsOff(t *testing.T) {
	e := newEnv(t)
	e.configure(config.Settings{Comparecer: config.ComparecerOff, LocalAll: true})
	r := e.doctor(asRoot())
	if r.Levers.Isolate != LeverOff {
		t.Fatalf("levers %+v", r.Levers)
	}
	sec := i18n.EN.Sec()
	if len(r.Risks) != 2 || r.Risks[0] != sec.RiskIsolate || r.Risks[1] != sec.RiskMove {
		t.Fatalf("risks %q", r.Risks)
	}
	// With all users, every login user is a caller: dockerista and sudoer
	// can become root.
	if c := r.check(t, CheckRootRisk); c.State != StateWarning || !strings.Contains(c.Text, userDocker) || !strings.Contains(c.Text, userSudo) {
		t.Fatalf("%+v", c)
	}
}

// Without root, the checks that need root are skipped, and the broker is
// asked as this user.
func TestDoctorWithoutRoot(t *testing.T) {
	e := newEnv(t)
	e.configure(hereSettings(userAgent))
	asked := 0
	r := e.doctor(DoctorOptions{Status: func(context.Context) (proto.StatusResult, *proto.Error) {
		asked++
		return proto.StatusResult{}, &proto.Error{Code: proto.CodeNotCaller}
	}})
	if asked != 1 {
		t.Fatalf("status asked %d times", asked)
	}
	want := map[string]CheckState{CheckTPM: StateSkipped, CheckBroker: StateOK, CheckCertificate: StateSkipped}
	for id, state := range want {
		if got := r.states()[id]; got != state {
			t.Errorf("%s: %s, want %s", id, got, state)
		}
	}
	for _, c := range e.run.calls {
		if strings.HasPrefix(c.line, cmdSystemdCreds) {
			t.Fatalf("ran %s without root", c.line)
		}
	}
}

func TestDoctorOnADevice(t *testing.T) {
	e := newEnv(t)
	e.configure(deviceSettings())
	e.b.status.Certificate.DaysLeft = 600
	e.m.users = append(e.m.users, system.User{Name: userAdmin, UID: 1005, GID: 1005, Home: adminHome, Shell: "/bin/bash"})
	e.m.groups = append(e.m.groups, system.Group{Name: "wheel", GID: 998, Members: []string{userAdmin}})
	e.m.root = system.User{Name: "root", Home: rootHome, Shell: "/bin/bash"}
	e.m.sshd = true
	e.m.keys = map[string]int{rootHome: 1, adminHome: 2, "/home/agent": 3}
	e.m.tailscaleSSH = true

	r := e.doctor(asRoot())
	if r.Role != RoleDevice || r.Levers.Move != LeverOn {
		t.Fatalf("role %s, levers %+v", r.Role, r.Levers)
	}
	for _, id := range []string{CheckSSHServer, CheckSSHKeys, CheckTailscaleSSH} {
		c := r.check(t, id)
		if c.State != StateWarning || c.Fix == "" {
			t.Errorf("%+v", c)
		}
	}
	keys := r.check(t, CheckSSHKeys).Text
	if !strings.Contains(keys, "root") || !strings.Contains(keys, userAdmin) || strings.Contains(keys, userAgent) {
		t.Fatalf("keys: %s", keys)
	}
	if _, ok := r.states()[CheckRootRisk]; ok {
		t.Fatal("a device has no local callers to check")
	}

	// Without root, the keys of root are not readable: skipped.
	if got := e.doctor(DoctorOptions{Status: notCaller}).states()[CheckSSHKeys]; got != StateSkipped {
		t.Fatalf("keys without root: %s", got)
	}
}

func notCaller(context.Context) (proto.StatusResult, *proto.Error) {
	return proto.StatusResult{}, &proto.Error{Code: proto.CodeNotCaller}
}

func TestDoctorOnAnAgentMachine(t *testing.T) {
	e := newEnv(t)
	r := e.doctor(DoctorOptions{Remote: deviceAddress, Status: func(context.Context) (proto.StatusResult, *proto.Error) {
		return proto.StatusResult{Comparecer: config.ComparecerOff, Certificate: proto.Certificate{NotAfter: "2028-10-30", DaysLeft: 600}}, nil
	}})
	if r.Role != RoleAgent || r.Levers != (Levers{Isolate: LeverUnknown, Move: LeverOn}) {
		t.Fatalf("role %s, levers %+v", r.Role, r.Levers)
	}
	for _, id := range []string{CheckBroker, CheckCertificate, CheckComparecer} {
		if got := r.states()[id]; got != StateOK {
			t.Errorf("%s: %s", id, got)
		}
	}
	if len(e.run.calls) != 0 {
		t.Fatalf("ran %v", e.run.lines())
	}
}

// The certificates switch shows in both states; it is information, not a
// problem: a certificate has no tax effect.
func TestDoctorShowsTheCertificatesSwitch(t *testing.T) {
	for _, value := range []string{"", config.CertificatesRequestOff, config.CertificatesRequestOn} {
		e := newEnv(t)
		st := hereSettings(userAgent)
		st.CertificatesRequest = value
		e.configure(st)
		c := e.doctor(asRoot()).check(t, CheckCertificates)
		want := i18n.EN.Sec().CertificatesOff
		if value == config.CertificatesRequestOn {
			want = i18n.EN.Sec().CertificatesOn
		}
		if c.State != StateOK || c.Text != want {
			t.Errorf("%q: %+v", value, c)
		}
	}
	e := newEnv(t)
	r := e.doctor(DoctorOptions{Remote: deviceAddress, Status: func(context.Context) (proto.StatusResult, *proto.Error) {
		return proto.StatusResult{Comparecer: config.ComparecerOff, Certificates: config.CertificatesRequestOn, Certificate: proto.Certificate{DaysLeft: 600}}, nil
	}})
	if c := r.check(t, CheckCertificates); c.Text != i18n.EN.Sec().CertificatesOn {
		t.Errorf("agent machine: %+v", c)
	}
}

func TestDoctorWithNothingSetUp(t *testing.T) {
	r := newEnv(t).doctor(asRoot())
	if r.Role != RoleNone || len(r.Checks) != 1 || r.Checks[0].State != StateFailed || r.Checks[0].Fix == "" {
		t.Fatalf("%+v", r)
	}
}

func TestDoctorWarnsOnSudoWithPassword(t *testing.T) {
	e := newEnv(t)
	e.configure(hereSettings(userAgent))
	e.m.risks = map[string]system.RootRisk{
		userAgent: {Sudo: system.SudoPassword},
	}
	c := e.doctor(asRoot()).check(t, CheckRootRisk)
	if c.State != StateWarning || !strings.Contains(c.Text, userAgent) || !strings.Contains(c.Reason, "common ways to root") {
		t.Fatalf("CheckRootRisk = %+v, want warning for sudo with password", c)
	}
}

// When sudo, tailscale, or systemctl is absent from the trusted folders but
// present on PATH, doctor reports the check as skipped with the reason,
// never OK.
func TestDoctorSkipsChecksForUntrustedTools(t *testing.T) {
	untrusted := fmt.Errorf("tool (/usr/local/bin/tool): %w", system.ErrUntrustedTool)

	e := newEnv(t)
	e.configure(hereSettings(userAgent))
	e.m.risks = map[string]system.RootRisk{
		userAgent: {SudoErr: untrusted},
	}
	c := e.doctor(asRoot()).check(t, CheckRootRisk)
	if c.State != StateSkipped || c.Reason == "" {
		t.Fatalf("CheckRootRisk = %+v, want StateSkipped with reason", c)
	}

	e2 := newEnv(t)
	e2.configure(deviceSettings())
	e2.m.sshdErr = untrusted
	e2.m.tailscaleSSHErr = untrusted
	r := e2.doctor(asRoot())
	for _, id := range []string{CheckSSHServer, CheckTailscaleSSH} {
		chk := r.check(t, id)
		if chk.State != StateSkipped || chk.Reason == "" {
			t.Fatalf("%s = %+v, want StateSkipped with reason", id, chk)
		}
	}
}
