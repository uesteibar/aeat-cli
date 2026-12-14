package broker

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/uesteibar/aeat-cli/internal/aeat"
	"github.com/uesteibar/aeat-cli/internal/fakeaeat"
	"github.com/uesteibar/aeat-cli/internal/fakeaeat/testpki"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/soap"
)

// Users of the test configurations: "me" is the user running the tests,
// "other" is a user ID that is not.
const (
	userMe    = "me"
	userOther = "other"
)

var errNoUser = errors.New("no such user")

func testUsers(name string) (uint32, error) {
	switch name {
	case userMe:
		return uint32(os.Getuid()), nil
	case userOther:
		return uint32(os.Getuid()) + 1, nil
	}
	return 0, errNoUser
}

var (
	kitOnce sync.Once
	kit     *fakeaeat.Kit
	kitErr  error
	kitDir  string
)

// sharedKit is one test PKI for the package: RSA keys are slow to make.
func sharedKit(t *testing.T) *fakeaeat.Kit {
	t.Helper()
	kitOnce.Do(func() {
		kitDir, kitErr = os.MkdirTemp("", "broker-kit")
		if kitErr == nil {
			kit, kitErr = fakeaeat.NewKit(kitDir, time.Now())
		}
	})
	if kitErr != nil {
		t.Fatal(kitErr)
	}
	return kit
}

func TestMain(m *testing.M) {
	code := m.Run()
	if kitDir != "" {
		os.RemoveAll(kitDir)
	}
	os.Exit(code)
}

// pemBundle writes the chain and the PKCS#8 key of c.
func pemBundle(t *testing.T, c *testpki.Client) []byte {
	t.Helper()
	var buf bytes.Buffer
	for _, cert := range c.Chain() {
		pem.Encode(&buf, &pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw})
	}
	key, err := x509.MarshalPKCS8PrivateKey(c.Key)
	if err != nil {
		t.Fatal(err)
	}
	pem.Encode(&buf, &pem.Block{Type: "PRIVATE KEY", Bytes: key})
	return buf.Bytes()
}

// shortDir is a temporary directory with a short path: a socket path has
// at most 107 bytes.
func shortDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "brk")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

// safetyNet ends a test that waits for something that never happens. It is
// not a time that a test expects anything to take.
const safetyNet = 30 * time.Second

// await waits for the next value of event.
func await(t *testing.T, event <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-event:
	case <-time.After(safetyNet):
		t.Fatalf("waited %s for %s", safetyNet, what)
	}
}

// lockedBuffer collects the audit log.
type lockedBuffer struct {
	mu   sync.Mutex
	buf  bytes.Buffer
	more chan struct{} // closed at the next Write; nil while nobody waits
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.more != nil {
		close(b.more)
		b.more = nil
	}
	return b.buf.Write(p)
}

// next is closed at the next Write.
func (b *lockedBuffer) next() <-chan struct{} {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.more == nil {
		b.more = make(chan struct{})
	}
	return b.more
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// setup describes one broker under test.
type setup struct {
	comparecer string // "on" or "off" (default)
	trace      bool   // trace = "on"
	local      string // TOML value of [callers]; default local = ["me"]
	identity   string // kit client; default fakeaeat.ClientRSA
	rate       int    // requests per minute; default 1000
	timeout    string // dev.aeat_timeout; default "5s"
	listen     string // more [listen] keys
	remote     string // [[callers.remote]] blocks
	activation int    // a listening socket passed as by systemd; 0: none
	clock      *testClock
	credential bool              // the identity is the aeat-cert credential, not dev.identity_file
	env        map[string]string // more environment of the broker
	scenario   *fakeaeat.Scenario
	brokerUser uint32    // the uid the broker runs as; 0: the test's own
	audit      io.Writer // where the audit log goes; nil: harness.audit
	extra      string    // more TOML at the end
	// preprod runs the broker in pre-production, with a test target on
	// the fake: no [dev], and the identity is a credential.
	preprod bool
	// tpm imports the key into the simulator: the identity is a TPM key
	// file, and the broker signs in the simulator.
	tpm *tpmSetup
}

// testClock is a real clock that a test can move forward.
type testClock struct {
	mu     sync.Mutex
	offset time.Duration
}

func (c *testClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return time.Now().Add(c.offset)
}

func (c *testClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.offset += d
}

type harness struct {
	t      *testing.T
	fake   *fakeaeat.Server
	dir    string
	config string
	socket string
	admin  string
	audit  *lockedBuffer
	log    *lockedBuffer
	broker *Broker
	stop   context.CancelFunc
	done   chan error
	gone   chan struct{} // one value for each caller that the broker found gone
}

// hold holds the calls of op at the fake AEAT until the test releases
// them, or ends.
func (h *harness) hold(op soap.Service) *fakeaeat.Gate {
	g := h.fake.Hold(op)
	h.t.Cleanup(g.Release)
	return g
}

func (s setup) toml(h *harness, k *fakeaeat.Kit, identity string) string {
	if s.comparecer == "" {
		s.comparecer = "off"
	}
	if s.local == "" {
		s.local = `local = ["me"]`
	}
	if s.rate == 0 {
		s.rate = 1000
	}
	if s.timeout == "" {
		s.timeout = "5s"
	}
	trace := "off"
	if s.trace {
		trace = "on"
	}
	head := fmt.Sprintf(`environment = "dev"
trace = %q

[dev]
endpoint = %q
ca = %q
identity_file = %q
now = 2026-12-01T10:00:00+01:00
aeat_timeout = %q
`, trace, h.fake.URL(), k.Manifest.CA, identity, s.timeout)
	if s.preprod {
		head = fmt.Sprintf("environment = %q\ntrace = %q\n", aeat.Preproduction, trace)
	}
	return head + fmt.Sprintf(`
[notifications]
comparecer = %q

[callers]
%s

[listen]
socket = %q
admin_socket = %q
%s

[limits]
requests_per_minute = %d
%s
%s
`, s.comparecer, s.local, h.socket, h.admin, s.listen, s.rate, s.remote, s.extra)
}

// start runs a fake AEAT and a broker in this process.
func start(t *testing.T, s setup) *harness {
	t.Helper()
	k := sharedKit(t)
	if s.preprod {
		s.credential = true
	}
	fake, err := fakeaeat.Start(fakeaeat.Options{PKI: k.PKI, Revoked: k.Revoked(), Scenario: s.scenario, Preproduction: s.preprod})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { fake.Close() })
	dir := shortDir(t)
	h := &harness{
		t:      t,
		fake:   fake,
		dir:    dir,
		config: filepath.Join(dir, "config.toml"),
		socket: filepath.Join(dir, "b.sock"),
		admin:  filepath.Join(dir, "a.sock"),
		audit:  &lockedBuffer{},
		log:    &lockedBuffer{},
		gone:   make(chan struct{}, maxConns),
	}
	if s.identity == "" {
		s.identity = fakeaeat.ClientRSA
	}
	env := map[string]string{}
	for k, v := range s.env {
		env[k] = v
	}
	identity := filepath.Join(dir, "identity.pem")
	if s.credential {
		if env[envCredentials] == "" {
			env[envCredentials] = shortDir(t)
		}
		identity = filepath.Join(env[envCredentials], CredentialName)
	}
	bundle := pemBundle(t, k.Clients[s.identity])
	if s.tpm != nil {
		if s.credential {
			identity = filepath.Join(env[envCredentials], KeyCredential)
		}
		bundle = s.tpm.keyFile(t, k.Clients[s.identity])
		s.extra += s.tpm.toml(t, dir, env[envCredentials], s.credential)
	}
	if err := os.WriteFile(identity, bundle, 0o600); err != nil {
		t.Fatal(err)
	}
	if s.credential {
		identity = ""
	}
	h.writeConfig(s.toml(h, k, identity))
	if s.activation != 0 {
		env["LISTEN_PID"], env["LISTEN_FDS"], env["LISTEN_FDNAMES"] = strconv.Itoa(os.Getpid()), "1", "broker"
	}
	getenv := func(k string) string { return env[k] }
	opts := Options{ConfigPath: h.config, Lookup: testUsers, Getenv: getenv, Audit: h.audit, Log: h.log, Version: "test"}
	if s.clock != nil {
		opts.Clock = s.clock.now
	}
	if s.audit != nil {
		opts.Audit = s.audit
	}
	if s.preprod {
		opts.AEATTestTarget = &aeat.TestTarget{Endpoint: fake.URL(), RootCAs: k.PKI.Pool()}
	}
	if s.tpm != nil {
		opts.OpenTPM = simOpener(t)
	}
	b, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	if s.activation != 0 {
		b.activationStart = s.activation
	}
	if s.brokerUser != 0 {
		b.adminUID = s.brokerUser
	}
	b.onCallerGone = func() {
		select {
		case h.gone <- struct{}{}:
		default:
		}
	}
	h.broker = b
	ctx, cancel := context.WithCancel(context.Background())
	h.stop, h.done = cancel, make(chan error, 1)
	ready := make(chan struct{})
	go func() { h.done <- b.Run(ctx, func() { close(ready) }) }()
	select {
	case <-ready:
	case err := <-h.done:
		t.Fatalf("broker stopped: %v", err)
	}
	t.Cleanup(func() {
		cancel()
		if err := <-h.done; err != nil {
			t.Errorf("broker: %v", err)
		}
	})
	return h
}

func (h *harness) writeConfig(s string) {
	h.t.Helper()
	if err := os.WriteFile(h.config, []byte(s), 0o600); err != nil {
		h.t.Fatal(err)
	}
}

// editConfig replaces old with new in the configuration file.
func (h *harness) editConfig(old, new string) {
	h.t.Helper()
	b, err := os.ReadFile(h.config)
	if err != nil {
		h.t.Fatal(err)
	}
	if !bytes.Contains(b, []byte(old)) {
		h.t.Fatalf("test setup: %q not in the configuration", old)
	}
	h.writeConfig(strings.Replace(string(b), old, new, 1))
}

// roundTrip sends one raw request on conn and reads the response.
func roundTrip(t *testing.T, conn net.Conn, raw []byte) proto.Response {
	t.Helper()
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(safetyNet))
	if _, err := conn.Write(raw); err != nil {
		t.Fatal(err)
	}
	if cw, ok := conn.(interface{ CloseWrite() error }); ok {
		cw.CloseWrite()
	}
	resp, err := proto.ReadResponse(conn, proto.MaxResponseBytes)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	return resp
}

func request(t *testing.T, verb string, args any) []byte {
	t.Helper()
	req, err := proto.NewRequest(verb, args)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func dialUnix(t *testing.T, path string) net.Conn {
	t.Helper()
	conn, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	return conn
}

// call sends one request on the caller socket.
func (h *harness) call(verb string, args any) proto.Response {
	h.t.Helper()
	return roundTrip(h.t, dialUnix(h.t, h.socket), request(h.t, verb, args))
}

// callAdmin sends one request on the admin socket.
func (h *harness) callAdmin(verb string, args any) proto.Response {
	h.t.Helper()
	return roundTrip(h.t, dialUnix(h.t, h.admin), request(h.t, verb, args))
}

func decode[T any](t *testing.T, r proto.Response) T {
	t.Helper()
	var v T
	if !r.OK {
		t.Fatalf("error response: %+v", r.Error)
	}
	if err := json.Unmarshal(r.Result, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func wantError(t *testing.T, r proto.Response, code string) *proto.Error {
	t.Helper()
	if r.OK || r.Error == nil || r.Error.Code != code {
		t.Fatalf("want error %s, got ok=%v error=%+v", code, r.OK, r.Error)
	}
	return r.Error
}

// operations lists the operations in the call log of the fake.
func (h *harness) operations() []string {
	var ops []string
	for _, c := range h.fake.Calls() {
		op := string(c.Operation)
		if c.Identifier != "" {
			op += " " + c.Identifier
		}
		ops = append(ops, op)
	}
	return ops
}

// accesoCalls counts the Acceso calls in the call log of the fake.
func (h *harness) accesoCalls() int {
	n := 0
	for _, c := range h.fake.Calls() {
		if c.Operation == soap.ServiceAcceso {
			n++
		}
	}
	return n
}

// auditEntries parses the audit log.
func (h *harness) auditEntries() []map[string]any {
	h.t.Helper()
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(h.audit.String()), "\n") {
		if line == "" {
			continue
		}
		var e map[string]any
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			h.t.Fatalf("audit line %q: %v", line, err)
		}
		out = append(out, e)
	}
	return out
}

func (h *harness) lastAudit() map[string]any {
	h.t.Helper()
	entries := h.auditEntries()
	if len(entries) == 0 {
		h.t.Fatal("empty audit log")
	}
	return entries[len(entries)-1]
}
