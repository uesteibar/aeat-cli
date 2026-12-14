package setup

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/fakeaeat/testpki"
	"github.com/uesteibar/aeat-cli/internal/i18n"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/system"
)

var testNow = time.Date(2026, time.December, 11, 10, 0, 0, 0, time.UTC)

const (
	certPassword = "contraseña de prueba"
	certName     = "mi-certificado.p12"
	userAgent    = "agent"
	userBob      = "bob"
	userDocker   = "dockerista"
	userSudo     = "sudoer"
)

var errNoAnswer = errors.New("fake UI: no answer for this question")

// call is one command the engine ran.
type call struct {
	line  string // name and arguments, joined by spaces
	stdin []byte
}

// fakeRunner records commands. systemd-creds encrypt seals its input into
// a value that names the credential and the hash of the input; decrypt
// gives back the input of a file that encrypt sealed.
type fakeRunner struct {
	calls    []call
	fail     map[string]error  // by the start of the line
	failOnce map[string]error  // as fail, for the first line that matches
	plain    map[string][]byte // the input of each sealed value
	out      map[string][]byte // the output of a command, by the start of the line
	// answer gives the output of a command from its input; nil leaves the
	// command to the rest of the fake.
	answer func(line string, stdin []byte) []byte
}

func (r *fakeRunner) Run(_ context.Context, stdin []byte, name string, args ...string) ([]byte, error) {
	line := strings.Join(append([]string{name}, args...), " ")
	r.calls = append(r.calls, call{line: line, stdin: slices.Clone(stdin)})
	for prefix, err := range r.failOnce {
		if strings.HasPrefix(line, prefix) {
			delete(r.failOnce, prefix)
			return nil, err
		}
	}
	for prefix, err := range r.fail {
		if strings.HasPrefix(line, prefix) {
			return r.out[prefix], err
		}
	}
	if r.answer != nil {
		if out := r.answer(line, stdin); out != nil {
			return out, nil
		}
	}
	for prefix, out := range r.out {
		if strings.HasPrefix(line, prefix) {
			return slices.Clone(out), nil
		}
	}
	if name == cmdSystemdCreds && len(args) > 0 && args[0] == "encrypt" {
		out := sealed(credentialArg(args), stdin)
		if r.plain == nil {
			r.plain = map[string][]byte{}
		}
		r.plain[string(out)] = slices.Clone(stdin)
		return out, nil
	}
	if name == cmdSystemdCreds && len(args) > 2 && args[0] == "decrypt" {
		data, err := os.ReadFile(args[2])
		if err != nil {
			return nil, err
		}
		plain, ok := r.plain[string(data)]
		if !ok {
			return nil, errors.New("fake systemd-creds: not a sealed credential")
		}
		return slices.Clone(plain), nil
	}
	// A fake aeat binary is a file that holds what its --version prints.
	if len(args) == 1 && args[0] == "--version" {
		return os.ReadFile(name)
	}
	return nil, nil
}

func sealed(name string, plain []byte) []byte {
	sum := sha256.Sum256(plain)
	return []byte("sealed:" + name + ":" + hex.EncodeToString(sum[:]))
}

func credentialArg(args []string) string {
	for _, a := range args {
		if v, ok := strings.CutPrefix(a, "--name="); ok {
			return v
		}
	}
	return ""
}

func (r *fakeRunner) lines() []string {
	out := make([]string, len(r.calls))
	for i, c := range r.calls {
		out[i] = c.line
	}
	return out
}

func (r *fakeRunner) ran(prefix string) *call {
	for i := range r.calls {
		if strings.HasPrefix(r.calls[i].line, prefix) {
			return &r.calls[i]
		}
	}
	return nil
}

type fakeMachine struct {
	invoker   string // the person who ran setup
	home      string // their home
	systemd   int
	tpm       error
	enc       system.Encryption
	fs        system.FileSystem
	users     []system.User
	groups    []system.Group
	risks     map[string]system.RootRisk
	tailscale system.Tailscale
	addrs     []string

	root            system.User
	sshd            bool
	sshdErr         error
	keys            map[string]int // authorized keys by home directory
	tailscaleSSH    bool
	tailscaleSSHErr error
}

func (m *fakeMachine) SSHRunning(context.Context) (bool, error) { return m.sshd, m.sshdErr }
func (m *fakeMachine) AuthorizedKeys(home string) int           { return m.keys[home] }
func (m *fakeMachine) TailscaleSSH(context.Context) (bool, error) {
	return m.tailscaleSSH, m.tailscaleSSHErr
}

func (m *fakeMachine) SystemdVersion(context.Context) (int, error) { return m.systemd, nil }
func (m *fakeMachine) TPM(context.Context) error                   { return m.tpm }
func (m *fakeMachine) RootEncryption() (system.Encryption, error)  { return m.enc, nil }
func (m *fakeMachine) FileSystemOf(string) (system.FileSystem, error) {
	return m.fs, nil
}
func (m *fakeMachine) LoginUsers() ([]system.User, error) { return m.users, nil }
func (m *fakeMachine) LookupUser(name string) (system.User, bool, error) {
	if m.root.Name != "" && name == m.root.Name {
		return m.root, true, nil
	}
	for _, u := range m.users {
		if u.Name == name {
			return u, true, nil
		}
	}
	return system.User{}, false, nil
}
func (m *fakeMachine) Invoker() (*user.User, error) {
	return &user.User{Username: m.invoker, HomeDir: m.home}, nil
}
func (m *fakeMachine) Groups() ([]system.Group, error) { return m.groups, nil }
func (m *fakeMachine) RootRisk(_ context.Context, u system.User) system.RootRisk {
	r := m.risks[u.Name]
	r.User = u.Name
	return r
}
func (m *fakeMachine) GroupRisk(_ context.Context, u system.User) system.RootRisk {
	return system.RootRisk{User: u.Name, Paths: m.risks[u.Name].Paths}
}
func (m *fakeMachine) Tailscale(context.Context) (system.Tailscale, error) {
	return m.tailscale, nil
}
func (m *fakeMachine) LocalAddresses() ([]string, error) { return m.addrs, nil }

type fakeBroker struct {
	selftest    proto.SelftestResult
	selftestErr *proto.Error
	onSelftest  func()
	selftests   int
	status      proto.StatusResult
	statusErr   *proto.Error
	reloads     int
	census      proto.NIFCheckResult
	censusErr   *proto.Error
	censusAsked []string // the names of each admin.census_name
	// approvals of each self-test and census name, in order.
	approvals []*proto.Approval
}

func (b *fakeBroker) CensusName(_ context.Context, name string, a *proto.Approval) (proto.NIFCheckResult, *proto.Error) {
	b.censusAsked = append(b.censusAsked, name)
	b.approvals = append(b.approvals, a)
	return b.census, b.censusErr
}

func (b *fakeBroker) Selftest(_ context.Context, a *proto.Approval) (proto.SelftestResult, *proto.Error) {
	b.selftests++
	b.approvals = append(b.approvals, a)
	if b.onSelftest != nil {
		b.onSelftest()
	}
	return b.selftest, b.selftestErr
}

func (b *fakeBroker) Status(context.Context) (proto.StatusResult, *proto.Error) {
	return b.status, b.statusErr
}

func (b *fakeBroker) Reload(context.Context) *proto.Error {
	b.reloads++
	return nil
}

func (b *fakeBroker) Pending(context.Context) (proto.PendingResult, *proto.Error) {
	return proto.PendingResult{}, nil
}

type fakeUI struct {
	events     []Event
	answers    map[QuestionID][]Answer
	asked      []QuestionID
	questions  []Question
	passwords  []string
	prompts    []string
	secrets    []Secret
	noTerminal bool
}

func (u *fakeUI) Show(e Event) { u.events = append(u.events, e) }

func (u *fakeUI) Ask(_ context.Context, q Question) (Answer, error) {
	u.asked = append(u.asked, q.ID)
	u.questions = append(u.questions, q)
	queue := u.answers[q.ID]
	if len(queue) == 0 {
		return Answer{}, errNoAnswer
	}
	u.answers[q.ID] = queue[1:]
	return queue[0], nil
}

func (u *fakeUI) Password(_ context.Context, q Secret) ([]byte, error) {
	u.prompts = append(u.prompts, q.Prompt)
	u.secrets = append(u.secrets, q)
	if u.noTerminal {
		return nil, ErrNoTerminal
	}
	if len(u.passwords) == 0 {
		return nil, errNoAnswer
	}
	pw := u.passwords[0]
	u.passwords = u.passwords[1:]
	return []byte(pw), nil
}

var markText = map[Mark]string{MarkOK: "✓ ", MarkFailed: "✗ ", MarkWarning: "! "}

// screen is what a plain screen would show: one line per text and line.
func (u *fakeUI) screen() string {
	var b strings.Builder
	for _, e := range u.events {
		line := e.Text
		if e.Detail != "" {
			line += "  " + e.Detail
		}
		if e.Hint != "" {
			line += "  → " + e.Hint
		}
		if line != "" {
			b.WriteString(markText[e.Mark] + line + "\n")
		}
		for _, l := range e.Lines {
			b.WriteString(l + "\n")
		}
	}
	return b.String()
}

// find returns the first event that matches, or nil.
func (u *fakeUI) find(match func(Event) bool) *Event {
	for i := range u.events {
		if match(u.events[i]) {
			return &u.events[i]
		}
	}
	return nil
}

func (u *fakeUI) count(m Mark, text string) int {
	n := 0
	for _, e := range u.events {
		if e.Mark == m && e.Text == text {
			n++
		}
	}
	return n
}

// env is one machine for the engine: a file root, a certificate and the
// fakes.
type env struct {
	t        *testing.T
	root     string
	cert     string
	certData []byte
	binary   string
	owner    Owner
	ui       *fakeUI
	m        *fakeMachine
	run      *fakeRunner
	b        *fakeBroker
	clock    time.Time
	tpm      *TPMDevice // nil: no TPM can hold the key
}

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{
		t:     t,
		root:  t.TempDir(),
		owner: testOwner(),
		ui:    &fakeUI{answers: map[QuestionID][]Answer{}, passwords: []string{certPassword}},
		run:   &fakeRunner{},
		clock: testNow,
		m: &fakeMachine{
			systemd: 257,
			enc:     system.Encryption{Known: true, Encrypted: true, FSType: "ext4"},
			fs:      system.FileSystem{Name: "tmpfs", Memory: true},
			users: []system.User{
				{Name: userAgent, UID: 1001, GID: 1001, Home: "/home/agent", Shell: "/bin/bash"},
				{Name: userBob, UID: 1002, GID: 1002, Home: "/home/bob", Shell: "/bin/bash"},
				{Name: userDocker, UID: 1003, GID: 1003, Home: "/home/dockerista", Shell: "/bin/bash"},
				{Name: userSudo, UID: 1004, GID: 1004, Home: "/home/sudoer", Shell: "/bin/bash"},
			},
			groups: []system.Group{{Name: system.GroupDocker, GID: 970, Members: []string{userDocker}}},
			risks: map[string]system.RootRisk{
				userDocker: {Paths: []system.RootPath{{Group: system.GroupDocker, Active: true}}},
				userSudo:   {Sudo: system.SudoNoPassword},
			},
		},
		b: &fakeBroker{
			selftest: proto.SelftestResult{Pending: 2, FirstDeadline: "2026-12-17",
				Certificate: proto.Certificate{Holder: "•••••001R", NotAfter: "2028-10-30"}},
			census: proto.NIFCheckResult{NIF: "•••••001R", Result: proto.NIFIdentified},
			status: proto.StatusResult{Comparecer: config.ComparecerOff,
				Certificate: proto.Certificate{Holder: "•••••001R", NotAfter: "2028-10-30"}},
		},
	}
	// The root stands for "/": only its owner writes there, whatever the
	// umask of the test run is.
	if err := os.Chmod(e.root, 0o755); err != nil {
		t.Fatal(err)
	}
	e.cert, e.certData = e.newCert(testNow.AddDate(2, 0, 0))
	e.binary = filepath.Join(t.TempDir(), "aeat")
	if err := os.WriteFile(e.binary, []byte("#!aeat binary\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return e
}

// newCert writes a fake FNMT-like .p12 to a directory of its own.
func (e *env) newCert(notAfter time.Time) (string, []byte) {
	return e.newCertKey(notAfter, testpki.ECDSA)
}

// newCertKey is newCert with a key of the type key.
func (e *env) newCertKey(notAfter time.Time, key testpki.KeyType) (string, []byte) {
	e.t.Helper()
	pki, err := testpki.New(testNow)
	if err != nil {
		e.t.Fatal(err)
	}
	c, err := pki.Issue(testpki.ClientOptions{
		NIF: "00000001R", GivenName: "JUAN", Surname: "ESPAÑOL ESPAÑOL", Key: key,
		NotBefore: testNow.AddDate(-1, 0, 0), NotAfter: notAfter,
	})
	if err != nil {
		e.t.Fatal(err)
	}
	data, err := c.PKCS12(testpki.Modern, certPassword)
	if err != nil {
		e.t.Fatal(err)
	}
	path := filepath.Join(e.t.TempDir(), certName)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		e.t.Fatal(err)
	}
	return path, data
}

func (e *env) deps() Deps {
	return Deps{
		UI: e.ui, Machine: e.m, Run: e.run, Broker: e.b,
		Root: e.root, Owner: e.owner, Binary: e.binary,
		Now: func() time.Time { return e.clock }, TPM: e.tpm, OS: OSLinux,
	}
}

// flags is a scripted setup of flow A with lever 1.
func (e *env) flags() Options {
	return Options{
		Lang: i18n.ES, CertFile: e.cert, Location: LocationHere, Callers: []string{userAgent},
		Comparecer: config.ComparecerOff, YesDeleteCert: true,
	}
}

func (e *env) path(p string) string { return filepath.Join(e.root, p) }

func (e *env) read(p string) []byte {
	e.t.Helper()
	data, err := os.ReadFile(e.path(p))
	if err != nil {
		e.t.Fatal(err)
	}
	return data
}

func (e *env) mode(p string) os.FileMode {
	e.t.Helper()
	info, err := os.Stat(e.path(p))
	if err != nil {
		e.t.Fatal(err)
	}
	return info.Mode().Perm()
}

// files lists the regular files under the root.
func (e *env) files() []string {
	e.t.Helper()
	var out []string
	err := filepath.WalkDir(e.root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			rel, _ := filepath.Rel(e.root, p)
			out = append(out, "/"+rel)
		}
		return nil
	})
	if err != nil {
		e.t.Fatal(err)
	}
	return out
}

func (e *env) lookup(name string) (uint32, error) {
	u, ok, err := e.m.LookupUser(name)
	if err != nil || !ok {
		return 0, errors.New("no such user")
	}
	return u.UID, nil
}

func (e *env) certKept() bool {
	data, err := os.ReadFile(e.cert)
	return err == nil && string(data) == string(e.certData)
}

// unit reads a unit file into its keys; a key can repeat.
func (e *env) unit(name string) map[string][]string {
	e.t.Helper()
	keys := map[string][]string{}
	sc := bufio.NewScanner(strings.NewReader(string(e.read(filepath.Join(UnitDir, name)))))
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), "=")
		if ok && !strings.HasPrefix(k, "#") {
			keys[k] = append(keys[k], v)
		}
	}
	return keys
}

func wantError(t *testing.T, err error, code string) {
	t.Helper()
	var se *Error
	if !errors.As(err, &se) || se.Code != code {
		t.Fatalf("error %v, want code %s", err, code)
	}
}
