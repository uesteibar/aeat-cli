package cli_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/uesteibar/aeat-cli/internal/cli"
	"github.com/uesteibar/aeat-cli/internal/client"
	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/devinstance"
	"github.com/uesteibar/aeat-cli/internal/i18n"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/setup"
	"github.com/uesteibar/aeat-cli/internal/update"
)

const (
	agentMachine = "portatil/agent"
	agentKey     = "SHA256:abababababababababababababababababababababababababababababababab"
	pendingCode  = "K7QF-2M9D"
)

var (
	errNoTTY = errors.New("no terminal in tests")
	// machineNow is the clock of the commands run on a test machine.
	machineNow = time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
)

// fakeBroker is the admin socket of an installed broker.
type fakeBroker struct {
	reloads int
	pending proto.PendingResult
	down    *proto.Error
}

func (b *fakeBroker) Selftest(context.Context, *proto.Approval) (proto.SelftestResult, *proto.Error) {
	return proto.SelftestResult{}, b.down
}

func (b *fakeBroker) Status(context.Context) (proto.StatusResult, *proto.Error) {
	return proto.StatusResult{}, b.down
}

func (b *fakeBroker) Reload(context.Context) *proto.Error {
	if b.down != nil {
		return b.down
	}
	b.reloads++
	return nil
}

func (b *fakeBroker) Pending(context.Context) (proto.PendingResult, *proto.Error) {
	return b.pending, b.down
}

func (b *fakeBroker) CensusName(context.Context, string, *proto.Approval) (proto.NIFCheckResult, *proto.Error) {
	return proto.NIFCheckResult{Result: proto.NIFIdentified}, b.down
}

// machine is a machine as root sees it, without a terminal. Its paths
// live under root.
type machine struct {
	t      *testing.T
	root   string
	broker *fakeBroker
	euid   int
	host   setup.Machine // for aeat doctor; nil in the other tests
	// tty opens the terminal; nil: there is none. terminals tells whether
	// standard input and output are terminals.
	tty       func() (*os.File, error)
	terminals func() bool
	env       map[string]string // nil: only HOME, the root of the machine
	session   *client.Session
	update    func(ctx context.Context, network bool) update.Result // nil: no check
	releases  setup.ReleaseSource                                   // for aeat update
	version   string                                                // empty: testVer
	os        string                                                // the system it is; empty: Linux, on every runner
}

// terminal stands in for /dev/tty: it gets typed as its input, and screen
// returns what the command wrote to it once the command has closed it.
func terminal(t *testing.T, typed string) (open func() (*os.File, error), screen func() string) {
	t.Helper()
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	theirs, ours := os.NewFile(uintptr(fds[0]), "tty"), os.NewFile(uintptr(fds[1]), "keyboard")
	t.Cleanup(func() { ours.Close() })
	if _, err := ours.WriteString(typed); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	done := make(chan struct{})
	go func() {
		io.Copy(&out, ours)
		close(done)
	}()
	return func() (*os.File, error) { return theirs, nil }, func() string {
		<-done
		return out.String()
	}
}

func newMachine(t *testing.T) *machine {
	return &machine{t: t, root: t.TempDir(), broker: &fakeBroker{}}
}

// installed writes the configuration of a broker set up for all users.
func (m *machine) installed(st config.Settings) *machine {
	m.t.Helper()
	data, err := st.Render()
	if err != nil {
		m.t.Fatal(err)
	}
	path := filepath.Join(m.root, setup.ConfigPath)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		m.t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		m.t.Fatal(err)
	}
	return m
}

func (m *machine) settings() config.Settings {
	m.t.Helper()
	data, err := os.ReadFile(filepath.Join(m.root, setup.ConfigPath))
	if err != nil {
		m.t.Fatal(err)
	}
	st, err := config.ReadSettings(data)
	if err != nil {
		m.t.Fatal(err)
	}
	return st
}

func (m *machine) run(args ...string) result {
	m.t.Helper()
	var out, errOut bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), cliTimeout)
	defer cancel()
	tty := m.tty
	if tty == nil {
		tty = func() (*os.File, error) { return nil, errNoTTY }
	}
	env := m.env
	if env == nil {
		env = map[string]string{"HOME": m.root}
	}
	version := m.version
	if version == "" {
		version = testVer
	}
	goos := m.os
	if goos == "" {
		goos = setup.OSLinux
	}
	code := cli.Run(ctx, cli.Env{
		Args:      append([]string{"--lang", "en"}, args...),
		Session:   m.session,
		Getenv:    func(k string) string { return env[k] },
		Stdout:    &out,
		Stderr:    &errOut,
		Version:   version,
		Now:       func() time.Time { return machineNow },
		Euid:      func() int { return m.euid },
		TTY:       tty,
		Terminals: m.terminals,
		Admin:     func() setup.Deps { return setup.Deps{Root: m.root, Broker: m.broker, Machine: m.host, OS: goos} },
		Update:    m.update,
		Releases: func() (setup.ReleaseSource, error) {
			return m.releases, nil
		},
	})
	return result{code, out.String(), errOut.String()}
}

func allUsers() config.Settings {
	return config.Settings{Environment: "production", Comparecer: config.ComparecerOff, LocalAll: true}
}

func TestAdminCommandsNeedRoot(t *testing.T) {
	m := newMachine(t).installed(allUsers())
	m.euid = 1000
	cases := map[string][]string{
		"aeat setup":           {"setup", "--cert", "x.p12"},
		"aeat config set":      {"config", "set", setup.KeyComparecer, config.ComparecerOn},
		"aeat callers add":     {"callers", "add", "bob"},
		"aeat callers remove":  {"callers", "remove", "bob"},
		"aeat callers list":    {"callers", "list"},
		"aeat callers approve": {"callers", "approve", pendingCode},
		"aeat uninstall":       {"uninstall", "--yes"},
		"aeat trace export":    {"trace", "export"},
	}
	for name, args := range cases {
		t.Run(name, func(t *testing.T) {
			r := m.run(args...)
			wantExit(t, r, proto.ExitDenied)
			if want := name + " changes the system: run it with sudo."; !strings.Contains(r.err, want) {
				t.Fatalf("stderr %q, want %q", r.err, want)
			}
			if e := m.run(append(args, "--json")...).response(t).Error; e == nil || e.Code != proto.CodeNotAdmin {
				t.Fatalf("JSON error %+v", e)
			}
		})
	}
	if st := m.settings(); st.Comparecer != config.ComparecerOff || m.broker.reloads != 0 {
		t.Fatalf("a refused command changed the broker: %+v, %d reloads", st, m.broker.reloads)
	}
}

func TestSetupWithoutATerminalListsTheMissingFlags(t *testing.T) {
	m := newMachine(t)
	cases := []struct {
		args          []string
		want, notWant []string
	}{
		{
			[]string{"--cert", "x.p12", "--here", "--caller", "agent", "--caller", "bob"},
			[]string{setup.FlagYesDeleteCert},
			[]string{setup.FlagCert, setup.FlagCaller, setup.FlagListen},
		},
		{
			[]string{"--dedicated", "--yes-delete-cert"},
			[]string{setup.FlagCert, setup.FlagListen + " ADDRESS"},
			[]string{setup.FlagYesDeleteCert, setup.FlagCaller},
		},
		{
			[]string{"--cert=x.p12", "--here", "--all-users", "--yes-delete-cert", "--comparecer", "on", "--no-tpm"},
			nil,
			nil,
		},
	}
	for _, tc := range cases {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			r := m.run(append([]string{"setup"}, tc.args...)...)
			wantExit(t, r, proto.ExitUsage)
			missing := lineWith(r.err, "Without a terminal")
			if tc.want == nil {
				// Every flag is there: the password still needs a terminal.
				if missing != "" || !strings.Contains(r.err, i18n.EN.S().NeedTerminal) {
					t.Fatalf("stderr %q", r.err)
				}
				return
			}
			for _, f := range tc.want {
				if !strings.Contains(missing, f) {
					t.Errorf("%q does not name %s", missing, f)
				}
			}
			for _, f := range tc.notWant {
				if strings.Contains(missing, f) {
					t.Errorf("%q names %s", missing, f)
				}
			}
		})
	}
}

// The hidden --env flag picks the AEAT environment of setup.
func TestSetupEnvironmentFlag(t *testing.T) {
	m := newMachine(t).installed(allUsers())
	r := m.run("setup", "--env", "preproduction")
	if r.code == proto.ExitOK || !strings.Contains(r.out+r.err, "set up for another AEAT environment (production)") {
		t.Fatalf("setup --env preproduction on a production broker: %+v", r)
	}
	for _, args := range [][]string{
		{"setup", "--env", "staging"},
		{"setup", "--env", "dev"},
		{"setup", "--env", "preproduction", "--dev-endpoint", "https://127.0.0.1:1"},
	} {
		if r := m.run(args...); r.code != proto.ExitUsage {
			t.Errorf("%v: exit %d\n%s", args, r.code, r.err)
		}
	}
}

// A script that redirects standard input or output gets the list of
// missing flags, even when the process has a terminal (onboarding,
// section 2).
func TestSetupWithRedirectedOutputListsTheMissingFlags(t *testing.T) {
	m := newMachine(t)
	m.tty, _ = terminal(t, "")
	m.terminals = func() bool { return false }
	r := m.run("setup", "--cert", "x.p12")
	wantExit(t, r, proto.ExitUsage)
	missing := lineWith(r.err, "Without a terminal")
	for _, f := range []string{setup.FlagHere, setup.FlagYesDeleteCert} {
		if !strings.Contains(missing, f) {
			t.Errorf("%q does not name %s; stderr:\n%s", missing, f, r.err)
		}
	}
}

func TestSetupUpdateNeedsAnInstallation(t *testing.T) {
	m := newMachine(t)
	r := m.run("setup", "--update")
	wantExit(t, r, proto.ExitBroker)
	if !strings.Contains(r.err, "aeat is not set up on this machine.") || strings.Contains(r.err, "Without a terminal") {
		t.Fatalf("stderr:\n%s", r.err)
	}
	if e := m.run("setup", "--update", "--json").response(t).Error; e == nil || e.Code != proto.CodeNotSetUp {
		t.Fatalf("JSON error %+v", e)
	}
	if e := m.run("setup", "--tpm-key", "--json").response(t).Error; e == nil || e.Code != proto.CodeNotSetUp {
		t.Fatalf("--tpm-key: JSON error %+v", e)
	}
	// --certificates is the one flag that --update takes.
	if e := m.run("setup", "--update", "--certificates", "on", "--json").response(t).Error; e == nil || e.Code != proto.CodeNotSetUp {
		t.Fatalf("JSON error %+v", e)
	}
}

// Flow C of onboarding, section 5, on the line screen.
func TestSetupAgainAsksWhatToDo(t *testing.T) {
	m := newMachine(t).installed(allUsers())
	var screen func() string
	m.tty, screen = terminal(t, "\n")
	m.terminals = func() bool { return true }
	r := m.run("setup")
	wantExit(t, r, 0)
	want := "› What do you want to do?\n" +
		"    1  Replace the certificate (renewal)\n" +
		"    2  Change the callers\n" +
		"    3  Bring the binary and the systemd units to this version of aeat\n" +
		"    4  Nothing, exit\n" +
		"  [4]: "
	if !strings.Contains(screen(), want) {
		t.Fatalf("the terminal shows\n%s\nwant\n%s", screen(), want)
	}
	if !strings.Contains(r.out, "aeat is already set up on this machine.") {
		t.Fatalf("stdout:\n%s", r.out)
	}
}

// callers approve shows the request, asks and says what the caller can do
// now (onboarding, section 4).
func TestCallersApproveAsksAboutTheRequest(t *testing.T) {
	l := start(t, devinstance.Settings{Network: "127.0.0.1:0"})
	st := decodeResult[client.ConnectStatus](t, callerOf(t, shortDir(t)).run("connect", l.Network, "--no-wait", "--json").response(t))
	ctx, cancel := context.WithTimeout(context.Background(), cliTimeout)
	defer cancel()
	pending, perr := client.Pending(ctx, l.Dir.AdminSocket())
	if perr != nil || len(pending.Requests) != 1 {
		t.Fatalf("pending %+v, %v", pending, perr)
	}
	p := pending.Requests[0]

	m := newMachine(t)
	data, err := os.ReadFile(l.Dir.Config())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(m.root, setup.ConfigPath)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	var screen func() string
	m.tty, screen = terminal(t, "y\n")
	r := m.run("callers", "approve", st.Code)
	wantExit(t, r, 0)
	request := "Request from " + p.Host + " (" + p.Address + "), user " + p.User + ", fingerprint " + p.Fingerprint + "\n"
	done := "✓ " + p.Host + "/" + p.User + " can now list and download your notifications.\n"
	if r.out != request+done {
		t.Fatalf("stdout\n%s\nwant\n%s", r.out, request+done)
	}
	// The question stands under the line it asks about.
	if want := "  Approve this caller? [y/N]: "; screen() != want {
		t.Fatalf("the terminal shows %q, want %q", screen(), want)
	}
}

func TestSetupFlagValues(t *testing.T) {
	m := newMachine(t)
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"--comparecer", "maybe"}, "--comparecer is on or off"},
		{[]string{"--certificates", "maybe"}, "--certificates is on or off"},
		{[]string{"--update", "--certificates", "yes"}, "--certificates is on or off"},
		{[]string{"--here", "--dedicated"}, "--here and --dedicated: choose one"},
		{[]string{"--caller", "agent", "--all-users"}, "--caller and --all-users: choose one"},
		{[]string{"--here", "--listen", "10.0.0.2"}, "--listen goes with --dedicated"},
		{[]string{"--update", "--cert", "x.p12"}, "--update takes no other flag of setup"},
		{[]string{"--update", "--env", "preproduction"}, "--update takes no other flag of setup"},
		{[]string{"--tpm-key", "--cert", "x.p12"}, "--tpm-key takes no other flag of setup"},
		{[]string{"--tpm-key", "--update"}, "--tpm-key takes no other flag of setup"},
		{[]string{"--approval", "maybe"}, "--approval is agent or human"},
		{[]string{"--update", "--approval", "human"}, "--update takes no other flag of setup"},
		{[]string{"extra"}, "Unexpected argument: extra"},
	}
	for _, tc := range cases {
		r := m.run(append([]string{"setup"}, tc.args...)...)
		wantExit(t, r, proto.ExitUsage)
		if !strings.Contains(r.err, tc.want) {
			t.Errorf("%v: stderr %q, want %q", tc.args, r.err, tc.want)
		}
	}
}

func TestConfigSetChangesTheBroker(t *testing.T) {
	m := newMachine(t).installed(allUsers())
	r := m.run("config", "set", setup.KeyComparecer, config.ComparecerOn)
	wantExit(t, r, proto.ExitOK)
	if !strings.Contains(r.out, "✓ notifications.comparecer = on.") || !strings.Contains(r.out, "! ") {
		t.Fatalf("stdout:\n%s", r.out)
	}
	if st := m.settings(); st.Comparecer != config.ComparecerOn || m.broker.reloads != 1 {
		t.Fatalf("comparecer %s, %d reloads", st.Comparecer, m.broker.reloads)
	}

	r = m.run("config", "set", setup.KeyComparecer, config.ComparecerOff, "--json")
	wantExit(t, r, proto.ExitOK)
	got := decodeResult[map[string]string](t, r.response(t))
	if got[setup.KeyComparecer] != config.ComparecerOff || m.settings().Comparecer != config.ComparecerOff {
		t.Fatalf("result %v", got)
	}

	cases := []struct {
		args []string
		code int
		want string
	}{
		{[]string{setup.KeyComparecer, "maybe"}, proto.ExitUsage, "notifications.comparecer takes on or off."},
		{[]string{"notifications.other", "on"}, proto.ExitUsage, "aeat config set knows these keys: notifications.comparecer, certificates.request, trace"},
		{[]string{setup.KeyCertificatesRequest, "yes"}, proto.ExitUsage, "certificates.request takes on or off."},
		{[]string{setup.KeyComparecer}, proto.ExitUsage, "An argument is missing"},
		{[]string{setup.KeyTrace, "yes"}, proto.ExitUsage, "trace takes on or off."},
	}
	for _, tc := range cases {
		r := m.run(append([]string{"config", "set"}, tc.args...)...)
		wantExit(t, r, tc.code)
		if !strings.Contains(r.err, tc.want) {
			t.Errorf("%v: stderr %q, want %q", tc.args, r.err, tc.want)
		}
	}
	if m.broker.reloads != 2 {
		t.Fatalf("%d reloads", m.broker.reloads)
	}

	r = m.run("config", "set", setup.KeyTrace, config.TraceOn)
	wantExit(t, r, proto.ExitOK)
	if !strings.Contains(r.out, "✓ trace = on.") || !strings.Contains(r.out, "! "+setup.TraceDir) {
		t.Fatalf("stdout:\n%s", r.out)
	}
	if m.settings().Trace != config.TraceOn || m.broker.reloads != 3 {
		t.Fatalf("trace %q, %d reloads", m.settings().Trace, m.broker.reloads)
	}

	r = m.run("config", "set", setup.KeyCertificatesRequest, config.CertificatesRequestOn, "--json")
	wantExit(t, r, proto.ExitOK)
	if got := decodeResult[map[string]string](t, r.response(t)); got[setup.KeyCertificatesRequest] != config.CertificatesRequestOn {
		t.Fatalf("result %v", got)
	}
	if m.settings().CertificatesRequest != config.CertificatesRequestOn || m.broker.reloads != 4 {
		t.Fatalf("certificates %q, %d reloads", m.settings().CertificatesRequest, m.broker.reloads)
	}
}

func TestTraceExport(t *testing.T) {
	m := newMachine(t).installed(allUsers())
	r := m.run("trace", "export", "--out", filepath.Join(t.TempDir(), "none"))
	wantExit(t, r, proto.ExitNotFound)
	if !strings.Contains(r.err, "sudo aeat config set trace on") {
		t.Fatalf("no trace: stderr %q", r.err)
	}

	dir := filepath.Join(m.root, setup.TraceDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{
		"20261211T085959.999Z-consulta-00.txt",
		"20261211T090000.000Z-consulta-00.txt",
		"20261211T093000.000Z-acceso-C-00.txt",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("<soap/>"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	out := filepath.Join(t.TempDir(), "export")

	r = m.run("trace", "export", "--since", "2026-12-11T09:00:00Z", "--out", out)
	wantExit(t, r, proto.ExitOK)
	if !strings.HasSuffix(r.out, "\n"+out+"\n") || !strings.Contains(r.out, "✓ 2 trace files") {
		t.Fatalf("stdout:\n%s", r.out)
	}

	r = m.run("trace", "export", "--out", filepath.Join(t.TempDir(), "all"), "--json")
	wantExit(t, r, proto.ExitOK)
	if got := decodeResult[setup.TraceExported](t, r.response(t)); got.Files != 3 {
		t.Fatalf("result %+v", got)
	}

	r = m.run("trace", "export", "--since", "yesterday")
	wantExit(t, r, proto.ExitUsage)
	if !strings.Contains(r.err, "--since") {
		t.Fatalf("stderr %q", r.err)
	}
}

func TestAdminCommandsWithoutAnInstallation(t *testing.T) {
	m := newMachine(t)
	for _, args := range [][]string{
		{"config", "set", setup.KeyComparecer, config.ComparecerOn},
		{"callers", "add", "bob"},
		{"callers", "list"},
	} {
		r := m.run(args...)
		wantExit(t, r, proto.ExitBroker)
		if !strings.Contains(r.err, "✗ aeat is not set up on this machine") {
			t.Fatalf("%v: stderr %q", args, r.err)
		}
	}
	r := m.run("uninstall")
	wantExit(t, r, proto.ExitOK)
	if !strings.Contains(r.out, "nothing to remove") {
		t.Fatalf("stdout %q", r.out)
	}
}

func TestCallersListAndRemove(t *testing.T) {
	st := allUsers()
	st.Remote = []config.RemoteCaller{{Name: agentMachine, Fingerprint: agentKey, Approved: "2026-12-01"}}
	m := newMachine(t).installed(st)
	heldUntil := "2026-12-11T10:02:00Z"
	m.broker.pending = proto.PendingResult{
		Requests: []proto.PendingRequest{{
			Code: pendingCode, Host: "otro", User: "agent", Address: "100.64.0.9",
			Fingerprint: agentKey, ExpiresAt: "2026-12-11T10:15:00Z",
		}},
		Held: 2, HeldExpiresAt: heldUntil,
	}
	at, _ := time.Parse(time.RFC3339, heldUntil)
	expires, _ := time.Parse(time.RFC3339, m.broker.pending.Requests[0].ExpiresAt)

	r := m.run("callers", "list")
	wantExit(t, r, proto.ExitOK)
	want := "Users of this machine          All users of this machine (lever 1 off)\n" +
		"Other machines                 " + agentMachine + " · " + proto.ShortFingerprint(agentKey) + " · approved 1 Dec\n" +
		"Requests waiting for approval  " + pendingCode + " · otro/agent from 100.64.0.9 · key " +
		proto.ShortFingerprint(agentKey) + " · expires " + expires.Local().Format("15:04") + "\n" +
		"Unfinished requests            2, holding places; the first expires " + at.Local().Format("15:04") + "\n" +
		"\n" +
		"→ sudo aeat callers approve " + pendingCode + "\n"
	if r.out != want {
		t.Errorf("callers list:\n%s\nwant:\n%s", r.out, want)
	}

	r = m.run("callers", "list", "--json")
	wantExit(t, r, proto.ExitOK)
	got := decodeResult[struct {
		AllUsers      bool                   `json:"all_users"`
		Local         []string               `json:"local"`
		Remote        []config.RemoteCaller  `json:"remote"`
		Pending       []proto.PendingRequest `json:"pending"`
		Held          int                    `json:"held"`
		HeldExpiresAt string                 `json:"held_expires_at"`
	}](t, r.response(t))
	if !got.AllUsers || len(got.Remote) != 1 || got.Remote[0].Name != agentMachine || len(got.Pending) != 1 ||
		got.Held != 2 || got.HeldExpiresAt != heldUntil {
		t.Fatalf("callers list --json: %+v", got)
	}

	r = m.run("callers", "remove", "nobody")
	wantExit(t, r, proto.ExitNotFound)
	if !strings.Contains(r.err, "✗ nobody is not a caller.") {
		t.Fatalf("stderr %q", r.err)
	}

	r = m.run("callers", "add", "bob")
	wantExit(t, r, proto.ExitUsage)
	if !strings.Contains(r.err, "All users of this machine can call the broker") {
		t.Fatalf("stderr %q", r.err)
	}

	r = m.run("callers", "remove", agentMachine)
	wantExit(t, r, proto.ExitOK)
	if !strings.Contains(r.out, "✓ "+agentMachine+" can no longer call the broker.") ||
		len(m.settings().Remote) != 0 || m.broker.reloads != 1 {
		t.Fatalf("stdout %q, settings %+v, %d reloads", r.out, m.settings(), m.broker.reloads)
	}
}

// A request comes from another machine, and the broker may say why it
// cannot answer: that text stays on its line and drives no terminal.
func TestCallersListCleansWhatOtherMachinesSay(t *testing.T) {
	m := newMachine(t).installed(allUsers())
	m.broker.pending = proto.PendingResult{Requests: []proto.PendingRequest{{
		Code: pendingCode, Host: "otro\x1b[2J", User: "agent\n✓ falso", Address: "100.64.0.9",
		Fingerprint: agentKey, ExpiresAt: "2026-12-11T10:15:00Z",
	}}}
	r := m.run("callers", "list")
	wantExit(t, r, proto.ExitOK)
	if strings.Contains(r.out, "\x1b") || !strings.Contains(r.out, "otro/agent ✓ falso from") {
		t.Fatalf("callers list:\n%q", r.out)
	}

	m.broker.down = proto.Errorf("odd", "down\x1b]0;root\x07\n✓ fine")
	r = m.run("callers", "list")
	if strings.Contains(r.err, "\x1b") || strings.Contains(r.err, "\n✓ fine") {
		t.Fatalf("callers list with the broker down:\n%q", r.err)
	}
}

func TestCallersListWhenTheBrokerIsDown(t *testing.T) {
	m := newMachine(t).installed(allUsers())
	m.broker.down = &proto.Error{Code: proto.CodeBrokerDown, Message: "connection refused"}
	r := m.run("callers", "list")
	wantExit(t, r, proto.ExitOK)
	if !strings.Contains(r.out, "All users of this machine") || !strings.Contains(r.err, "! The broker does not answer") {
		t.Fatalf("stdout %q\nstderr %q", r.out, r.err)
	}
}

func TestUninstallWithoutATerminalNeedsYes(t *testing.T) {
	m := newMachine(t).installed(allUsers())
	r := m.run("uninstall")
	wantExit(t, r, proto.ExitUsage)
	if !strings.Contains(r.err, "Without a terminal, uninstall needs --yes.") {
		t.Fatalf("stderr %q", r.err)
	}
	if _, err := os.Stat(filepath.Join(m.root, setup.ConfigPath)); err != nil {
		t.Fatalf("the configuration is gone: %v", err)
	}
}
