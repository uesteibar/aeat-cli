package client_test

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/uesteibar/aeat-cli/internal/client"
	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/devinstance"
	"github.com/uesteibar/aeat-cli/internal/fakeaeat"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/selfsigned"
)

var (
	kitOnce sync.Once
	kit     *fakeaeat.Kit
	kitErr  error
	kitDir  string
)

func sharedKit(t *testing.T) *fakeaeat.Kit {
	t.Helper()
	kitOnce.Do(func() {
		kitDir, kitErr = os.MkdirTemp("", "client-kit")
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

// shortDir keeps socket paths under the limit of 107 bytes.
func shortDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "cli")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

func startInstance(t *testing.T, s devinstance.Settings) *devinstance.Local {
	t.Helper()
	l, err := devinstance.StartLocal(shortDir(t), sharedKit(t), fakeaeat.ClientRSA, s)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := l.Close(); err != nil {
			t.Errorf("close: %v", err)
		}
	})
	return l
}

func env(vars map[string]string) func(string) string {
	return func(k string) string { return vars[k] }
}

func wantCode(t *testing.T, perr *proto.Error, code string) {
	t.Helper()
	if perr == nil || perr.Code != code {
		t.Fatalf("want error %s, got %+v", code, perr)
	}
}

func me(t *testing.T) string {
	t.Helper()
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	return u.Username
}

func writeFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

const brokerFP = "SHA256:" + "3f9a000000000000000000000000000000000000000000000000000000e21c00"

func TestLocateOrder(t *testing.T) {
	home := shortDir(t)
	explicit := filepath.Join(shortDir(t), "conf")
	system := filepath.Join(shortDir(t), "broker.sock")
	writeFile(t, system, "")

	cases := []struct {
		name   string
		vars   map[string]string
		files  map[string]string
		system string
		want   client.Target
		code   string
	}{
		{
			name:  "AEAT_CONFIG_DIR first",
			vars:  map[string]string{client.EnvConfigDir: explicit, "HOME": home},
			files: map[string]string{filepath.Join(explicit, client.BrokerFile): `socket = "/x/broker.sock"`},
			want:  client.Target{Dir: explicit, Socket: "/x/broker.sock"},
		},
		{
			name:   "AEAT_CONFIG_DIR without broker.toml: never the system socket",
			vars:   map[string]string{client.EnvConfigDir: filepath.Join(explicit, "empty"), "HOME": home},
			system: system,
			code:   proto.CodeNotSetUp,
		},
		{
			name: "the remote broker of the user",
			vars: map[string]string{"HOME": home},
			files: map[string]string{filepath.Join(home, ".config", "aeat", client.BrokerFile): `address = "broker.example:7443"
fingerprint = "` + brokerFP + `"
name = "workstation/agent"`},
			system: system,
			want:   client.Target{Dir: filepath.Join(home, ".config", "aeat"), Address: "broker.example:7443", Fingerprint: brokerFP, Name: "workstation/agent"},
		},
		{
			name:   "then the system socket",
			vars:   map[string]string{"HOME": shortDir(t)},
			system: system,
			want:   client.Target{Socket: system, System: true},
		},
		{
			name:   "nothing: not set up",
			vars:   map[string]string{"HOME": shortDir(t)},
			system: filepath.Join(shortDir(t), "missing.sock"),
			code:   proto.CodeNotSetUp,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for path, data := range tc.files {
				writeFile(t, path, data)
			}
			l := client.Locator{Getenv: env(tc.vars), SystemSocket: tc.system}
			got, perr := l.Locate()
			if tc.code != "" {
				wantCode(t, perr, tc.code)
				if perr.Detail != proto.DetailNoBroker {
					t.Fatalf("detail %q, want %q: nothing is set up", perr.Detail, proto.DetailNoBroker)
				}
				return
			}
			if perr != nil {
				t.Fatal(perr)
			}
			if tc.want.Dir == "" {
				tc.want.Dir = got.Dir
			}
			if got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestBrokerFileMustBeExact(t *testing.T) {
	for name, data := range map[string]string{
		"socket and address":   "socket = \"/x.sock\"\naddress = \"b:7443\"\nfingerprint = \"" + brokerFP + "\"",
		"relative socket":      `socket = "x.sock"`,
		"address without pin":  `address = "b:7443"`,
		"bad fingerprint":      "address = \"b:7443\"\nfingerprint = \"SHA256:12\"",
		"unknown key":          "socket = \"/x.sock\"\nlang = \"en\"",
		"address without port": "address = \"b\"\nfingerprint = \"" + brokerFP + "\"",
	} {
		t.Run(name, func(t *testing.T) {
			dir := shortDir(t)
			writeFile(t, filepath.Join(dir, client.BrokerFile), data)
			_, perr := client.Locator{Getenv: env(map[string]string{client.EnvConfigDir: dir})}.Locate()
			wantCode(t, perr, proto.CodeNotSetUp)
			if !strings.Contains(perr.Message, client.BrokerFile) {
				t.Fatalf("the message does not name the file: %q", perr.Message)
			}
			if perr.Detail == proto.DetailNoBroker {
				t.Fatal("a broken broker.toml is not a missing broker")
			}
		})
	}
}

func TestCallOverTheSocket(t *testing.T) {
	l := startInstance(t, devinstance.Settings{})
	target, perr := client.Locator{Getenv: env(map[string]string{client.EnvConfigDir: l.Dir.Client()})}.Locate()
	if perr != nil {
		t.Fatal(perr)
	}
	var st proto.StatusResult
	if _, perr := target.Do(context.Background(), proto.VerbStatus, nil, &st); perr != nil {
		t.Fatal(perr)
	}
	if st.Caller != me(t) || st.Environment != "dev" {
		t.Fatalf("status %+v", st)
	}

	_, perr = target.Do(context.Background(), proto.VerbShow, proto.ItemArgs{ID: "9999999999999"}, nil)
	wantCode(t, perr, proto.CodeNotFound)
}

func TestSocketFailures(t *testing.T) {
	dir := shortDir(t)

	stale := filepath.Join(dir, "stale.sock")
	ln, err := net.Listen("unix", stale)
	if err != nil {
		t.Fatal(err)
	}
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	ln.Close()

	closed := filepath.Join(dir, "closed.sock")
	ln, err = net.Listen("unix", closed)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	if err := os.Chmod(closed, 0); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name   string
		target client.Target
		code   string
	}{
		{"configured socket missing", client.Target{Socket: filepath.Join(dir, "none.sock")}, proto.CodeBrokerDown},
		{"system socket missing", client.Target{Socket: filepath.Join(dir, "none.sock"), System: true}, proto.CodeNotSetUp},
		{"nothing answers", client.Target{Socket: stale}, proto.CodeBrokerDown},
		{"no permission on the socket", client.Target{Socket: closed}, proto.CodeNotCaller},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, perr := tc.target.Do(context.Background(), proto.VerbStatus, nil, nil)
			wantCode(t, perr, tc.code)
			if tc.code == proto.CodeNotSetUp && perr.Detail != proto.DetailNoBroker {
				t.Fatalf("detail %q, want %q", perr.Detail, proto.DetailNoBroker)
			}
			if tc.code == proto.CodeNotCaller && perr.Caller != me(t) {
				t.Fatalf("caller %q, want %q", perr.Caller, me(t))
			}
		})
	}
}

// approval approves on the instance as its administrator would.
func approval(l *devinstance.Local) client.Approval {
	return client.Approval{AdminSocket: l.Dir.AdminSocket(), ConfigPath: l.Dir.Config(), Today: time.Now()}
}

// pending lists the requests that root can approve on l.
func pending(t *testing.T, l *devinstance.Local) []proto.PendingRequest {
	t.Helper()
	res, perr := client.Pending(context.Background(), l.Dir.AdminSocket())
	if perr != nil {
		t.Fatal(perr)
	}
	return res.Requests
}

func TestEnrollmentThenRemoteCalls(t *testing.T) {
	l := startInstance(t, devinstance.Settings{Network: "127.0.0.1:0"})
	home := filepath.Join(shortDir(t), "agent")
	connect := client.ConnectOptions{Dir: home, Address: l.Network, Host: "workstation", User: "agent"}

	first, perr := client.Connect(context.Background(), connect)
	if perr != nil {
		t.Fatal(perr)
	}
	if first.State != proto.EnrollPending || !first.KeyCreated || first.Address != l.Network {
		t.Fatalf("first contact: %+v", first)
	}
	for path, mode := range map[string]os.FileMode{home: 0o700, filepath.Join(home, client.CallerKeyFile): 0o600} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != mode {
			t.Fatalf("%s: mode %v, want %v", path, info.Mode().Perm(), mode)
		}
	}
	if _, err := os.Stat(filepath.Join(home, client.BrokerFile)); !os.IsNotExist(err) {
		t.Fatalf("broker.toml before approval: %v", err)
	}

	waiting := pending(t, l)
	if len(waiting) != 1 || waiting[0].Code != first.Code || waiting[0].Host != "workstation" || waiting[0].User != "agent" {
		t.Fatalf("pending %+v, agent code %s", waiting, first.Code)
	}

	// Running it again resumes the same request.
	resumed, perr := client.Connect(context.Background(), connect)
	if perr != nil {
		t.Fatal(perr)
	}
	if resumed.State != proto.EnrollPending || resumed.Code != first.Code || resumed.KeyCreated {
		t.Fatalf("resumed: %+v, first %+v", resumed, first)
	}
	if p := pending(t, l); len(p) != 1 || p[0] != waiting[0] {
		t.Fatalf("pending %+v, was %+v", p, waiting)
	}

	a := approval(l)
	var shown proto.PendingRequest
	a.Confirm = func(r proto.PendingRequest) bool { shown = r; return true }
	approved, perr := client.Approve(context.Background(), a, strings.ToLower(first.Code))
	if perr != nil {
		t.Fatal(perr)
	}
	if shown != waiting[0] || approved.Fingerprint != waiting[0].Fingerprint {
		t.Fatalf("confirmed %+v, approved %+v", shown, approved)
	}
	cfg, err := config.Load(l.Dir.Config(), config.SystemUsers)
	if err != nil {
		t.Fatal(err)
	}
	if rc, ok := cfg.RemoteCaller(approved.Fingerprint); !ok || rc.Name != "workstation/agent" {
		t.Fatalf("configuration has %+v", cfg.Callers.Remote)
	}

	again, perr := client.Connect(context.Background(), connect)
	if perr != nil {
		t.Fatal(perr)
	}
	if again.State != proto.EnrollApproved || again.Name != "workstation/agent" || again.KeyCreated || again.Code != first.Code {
		t.Fatalf("after approval: %+v", again)
	}
	if _, err := os.Stat(filepath.Join(home, client.ConnectFile)); !os.IsNotExist(err) {
		t.Fatalf("connect.toml after approval: %v", err)
	}

	target, perr := client.Locator{Getenv: env(map[string]string{client.EnvConfigDir: home})}.Locate()
	if perr != nil {
		t.Fatal(perr)
	}
	if target.Address != l.Network || target.Fingerprint != first.Fingerprint {
		t.Fatalf("target %+v", target)
	}
	var st proto.StatusResult
	if _, perr := target.Do(context.Background(), proto.VerbStatus, nil, &st); perr != nil {
		t.Fatal(perr)
	}
	if st.Caller != "workstation/agent" {
		t.Fatalf("caller %q", st.Caller)
	}
}

func TestConnectWaitsForApproval(t *testing.T) {
	l := startInstance(t, devinstance.Settings{Network: "127.0.0.1:0"})
	codes := make(chan string, 1)
	o := client.ConnectOptions{
		Dir: filepath.Join(shortDir(t), "agent"), Address: l.Network, Host: "workstation", User: "agent",
		Wait: true, Poll: 20 * time.Millisecond,
		OnCode: func(s client.ConnectStatus) { codes <- s.Code },
	}
	done := make(chan client.ConnectStatus, 1)
	go func() {
		s, perr := client.Connect(context.Background(), o)
		if perr != nil {
			t.Error(perr)
		}
		done <- s
	}()
	code := <-codes
	if _, perr := client.Approve(context.Background(), approval(l), code); perr != nil {
		t.Fatal(perr)
	}
	select {
	case s := <-done:
		if s.State != proto.EnrollApproved {
			t.Fatalf("state %+v", s)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("connect did not see the approval")
	}
}

func TestConnectStartsAgainWhenTheRequestIsGone(t *testing.T) {
	l := startInstance(t, devinstance.Settings{Network: "127.0.0.1:0"})
	first, perr := client.Connect(context.Background(), client.ConnectOptions{Dir: filepath.Join(shortDir(t), "a"), Address: l.Network, Host: "h", User: "a"})
	if perr != nil {
		t.Fatal(perr)
	}
	// Another user saved a request code that the broker does not know, as
	// after a restart of the broker.
	home := filepath.Join(shortDir(t), "b")
	writeFile(t, filepath.Join(home, client.ConnectFile),
		"address = \""+l.Network+"\"\nfingerprint = \""+first.Fingerprint+"\"\ncode = \"0000-0000\"\n")
	s, perr := client.Connect(context.Background(), client.ConnectOptions{Dir: home, Address: l.Network, Host: "h", User: "b"})
	if perr != nil {
		t.Fatal(perr)
	}
	if s.State != proto.EnrollPending || s.Code == "0000-0000" {
		t.Fatalf("status %+v", s)
	}
	waiting := pending(t, l)
	if len(waiting) != 2 || !slices.ContainsFunc(waiting, func(p proto.PendingRequest) bool { return p.Code == s.Code }) {
		t.Fatalf("pending %+v, agent code %s", waiting, s.Code)
	}
	resumed, perr := client.Connect(context.Background(), client.ConnectOptions{Dir: home, Address: l.Network, Host: "h", User: "b"})
	if perr != nil || resumed.Code != s.Code {
		t.Fatalf("resumed %+v %v, want code %s", resumed, perr, s.Code)
	}
}

func TestDeclinedApprovalKeepsTheRequest(t *testing.T) {
	l := startInstance(t, devinstance.Settings{Network: "127.0.0.1:0"})
	s, perr := client.Connect(context.Background(), client.ConnectOptions{Dir: filepath.Join(shortDir(t), "a"), Address: l.Network, Host: "h", User: "u"})
	if perr != nil {
		t.Fatal(perr)
	}
	a := approval(l)
	a.Confirm = func(proto.PendingRequest) bool { return false }
	_, perr = client.Approve(context.Background(), a, s.Code)
	wantCode(t, perr, client.CodeDeclined)
	if p := pending(t, l); len(p) != 1 {
		t.Fatalf("pending %+v", p)
	}
	_, perr = client.Approve(context.Background(), approval(l), "0000-0000")
	wantCode(t, perr, proto.CodeNotFound)
}

func TestManInTheMiddleGetsAnotherCode(t *testing.T) {
	l := startInstance(t, devinstance.Settings{Network: "127.0.0.1:0"})
	m, err := devinstance.StartMITM("127.0.0.1:0", l.Network)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close() })

	s, perr := client.Connect(context.Background(), client.ConnectOptions{Dir: filepath.Join(shortDir(t), "a"), Address: m.Addr(), Host: "workstation", User: "agent"})
	if perr != nil {
		t.Fatal(perr)
	}
	if p := pending(t, l); len(p) != 1 || p[0].Code == s.Code {
		t.Fatalf("agent code %s, broker sees %+v", s.Code, p)
	}
	_, perr = client.Approve(context.Background(), approval(l), s.Code)
	wantCode(t, perr, proto.CodeNotFound)
	cfg, err := config.Load(l.Dir.Config(), config.SystemUsers)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Callers.Remote) != 0 {
		t.Fatalf("a caller was added: %+v", cfg.Callers.Remote)
	}
}

// An active machine in the middle sees the broker nonce before it answers
// the agent, and may give the agent another one, or send the broker its
// own commitment. It has to choose before the agent reveals its nonce, so
// it cannot pick values that give both sides the same code.
func TestActiveManInTheMiddleGetsAnotherCode(t *testing.T) {
	for _, tc := range []struct {
		name string
		own  bool // the middle commits to its own nonce, and reveals it
		pick func(brokerNonce []byte) []byte
	}{
		{"same broker nonce", false, func(n []byte) []byte { return n }},
		{"new broker nonce", false, func([]byte) []byte { return proto.NewNonce() }},
		{"own nonce to the broker", true, func(n []byte) []byte { return n }},
		{"own nonce and new broker nonce", true, func([]byte) []byte { return proto.NewNonce() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := startInstance(t, devinstance.Settings{Network: "127.0.0.1:0"})
			own := proto.NewNonce()
			var mu sync.Mutex
			var verbs []string
			tamper := devinstance.Tamper{
				Request: func(req proto.Request) proto.Request {
					mu.Lock()
					verbs = append(verbs, req.Verb)
					mu.Unlock()
					if !tc.own {
						return req
					}
					var err error
					switch req.Verb {
					case proto.VerbEnroll:
						var args proto.EnrollArgs
						if err := req.DecodeArgs(&args); err != nil || args.Commitment == "" {
							return req
						}
						args.Commitment = proto.EncodeNonce(proto.Commitment(own))
						req, err = proto.NewRequest(req.Verb, args)
					case proto.VerbReveal:
						req, err = proto.NewRequest(req.Verb, proto.RevealArgs{Nonce: proto.EncodeNonce(own)})
					}
					if err != nil {
						t.Error(err)
					}
					return req
				},
				Response: func(req proto.Request, resp proto.Response) proto.Response {
					var res proto.EnrollResult
					if req.Verb != proto.VerbEnroll || !resp.OK || json.Unmarshal(resp.Result, &res) != nil || res.BrokerNonce == "" {
						return resp
					}
					n, ok := proto.ParseNonce(res.BrokerNonce)
					if !ok {
						t.Errorf("broker nonce %q", res.BrokerNonce)
					}
					res.BrokerNonce = proto.EncodeNonce(tc.pick(n))
					changed, err := proto.Success(res)
					if err != nil {
						t.Error(err)
					}
					return changed
				},
			}
			m, err := devinstance.StartActiveMITM("127.0.0.1:0", l.Network, tamper)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { m.Close() })

			s, perr := client.Connect(context.Background(), client.ConnectOptions{Dir: filepath.Join(shortDir(t), "a"), Address: m.Addr(), Host: "workstation", User: "agent"})
			if perr != nil {
				t.Fatal(perr)
			}
			mu.Lock()
			if want := []string{proto.VerbEnroll, proto.VerbReveal}; !slices.Equal(verbs, want) {
				t.Errorf("the middle saw %v, want %v", verbs, want)
			}
			mu.Unlock()
			if p := pending(t, l); len(p) != 1 || p[0].Code == s.Code {
				t.Fatalf("agent code %s, broker sees %+v", s.Code, p)
			}
			_, perr = client.Approve(context.Background(), approval(l), s.Code)
			wantCode(t, perr, proto.CodeNotFound)
			cfg, err := config.Load(l.Dir.Config(), config.SystemUsers)
			if err != nil {
				t.Fatal(err)
			}
			if len(cfg.Callers.Remote) != 0 {
				t.Fatalf("a caller was added: %+v", cfg.Callers.Remote)
			}
		})
	}
}

func TestPinnedBrokerMustNotChange(t *testing.T) {
	l := startInstance(t, devinstance.Settings{Network: "127.0.0.1:0"})
	m, err := devinstance.StartMITM("127.0.0.1:0", l.Network)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close() })
	home := filepath.Join(shortDir(t), "a")
	o := client.ConnectOptions{Dir: home, Address: l.Network, Host: "h", User: "u"}
	s, perr := client.Connect(context.Background(), o)
	if perr != nil {
		t.Fatal(perr)
	}

	// The broker that answered first is pinned while the request waits.
	pinned, err := os.ReadFile(filepath.Join(home, client.ConnectFile))
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(home, client.ConnectFile), strings.Replace(string(pinned), l.Network, m.Addr(), 1))
	o.Address = m.Addr()
	_, perr = client.Connect(context.Background(), o)
	wantCode(t, perr, proto.CodeBrokerUntrusted)

	// And after approval, in broker.toml.
	o.Address = l.Network
	os.Remove(filepath.Join(home, client.ConnectFile))
	s, perr = client.Connect(context.Background(), o)
	if perr != nil {
		t.Fatal(perr)
	}
	if _, perr := client.Approve(context.Background(), approval(l), s.Code); perr != nil {
		t.Fatal(perr)
	}
	if _, perr := client.Connect(context.Background(), o); perr != nil {
		t.Fatal(perr)
	}
	target := client.Target{Dir: home, Address: m.Addr(), Fingerprint: s.Fingerprint}
	_, perr = target.Do(context.Background(), proto.VerbStatus, nil, nil)
	wantCode(t, perr, proto.CodeBrokerUntrusted)
}

// fakeBroker answers every request with result, over TLS with its own key.
func fakeBroker(t *testing.T, result any) string {
	t.Helper()
	keyPEM, err := selfsigned.Generate("impostor", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	key, err := selfsigned.Load(keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{key}, ClientAuth: tls.RequireAnyClientCert})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			if _, err := proto.ReadRequest(c); err == nil {
				resp, _ := proto.Success(result)
				proto.WriteResponse(c, resp)
			}
			c.Close()
		}
	}()
	return ln.Addr().String()
}

func TestFirstContactCannotBeApproved(t *testing.T) {
	addr := fakeBroker(t, proto.EnrollResult{State: proto.EnrollApproved, Name: "h/u"})
	home := shortDir(t)
	_, perr := client.Connect(context.Background(), client.ConnectOptions{Dir: home, Address: addr, Host: "h", User: "u"})
	wantCode(t, perr, proto.CodeBrokerUntrusted)
	for _, f := range []string{client.BrokerFile, client.ConnectFile} {
		if _, err := os.Stat(filepath.Join(home, f)); !os.IsNotExist(err) {
			t.Errorf("%s: %v", f, err)
		}
	}
}

func TestCallerKeyOthersCanRead(t *testing.T) {
	l := startInstance(t, devinstance.Settings{Network: "127.0.0.1:0"})
	home := shortDir(t)
	s, perr := client.Connect(context.Background(), client.ConnectOptions{Dir: home, Address: l.Network, Host: "h", User: "u"})
	if perr != nil {
		t.Fatal(perr)
	}
	if err := os.Chmod(filepath.Join(home, client.CallerKeyFile), 0o640); err != nil {
		t.Fatal(err)
	}
	target := client.Target{Dir: home, Address: l.Network, Fingerprint: s.Fingerprint}
	_, perr = target.Do(context.Background(), proto.VerbStatus, nil, nil)
	wantCode(t, perr, proto.CodeNotSetUp)
	if !strings.Contains(perr.Message, "chmod 600") {
		t.Fatalf("message %q", perr.Message)
	}
}

func TestConnectMakesAnOpenFolderPrivate(t *testing.T) {
	l := startInstance(t, devinstance.Settings{Network: "127.0.0.1:0"})
	home := shortDir(t)
	if err := os.Chmod(home, 0o755); err != nil {
		t.Fatal(err)
	}
	o := client.ConnectOptions{Dir: home, Address: l.Network, Host: "h", User: "u"}
	s, perr := client.Connect(context.Background(), o)
	if perr != nil {
		t.Fatal(perr)
	}
	info, err := os.Stat(home)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o700 || s.DirModeWas != "0755" {
		t.Fatalf("folder mode %v, status %+v", info.Mode().Perm(), s)
	}
	if s, perr = client.Connect(context.Background(), o); perr != nil || s.DirModeWas != "" {
		t.Fatalf("second connect %+v %v", s, perr)
	}
}

func TestUnknownKeyIsNotACaller(t *testing.T) {
	l := startInstance(t, devinstance.Settings{Network: "127.0.0.1:0"})
	home := shortDir(t)
	s, perr := client.Connect(context.Background(), client.ConnectOptions{Dir: home, Address: l.Network, Host: "h", User: "u"})
	if perr != nil {
		t.Fatal(perr)
	}
	target := client.Target{Dir: home, Address: l.Network, Fingerprint: s.Fingerprint}
	_, perr = target.Do(context.Background(), proto.VerbStatus, nil, nil)
	wantCode(t, perr, proto.CodeNotCaller)
	if perr.Caller != s.CallerFingerprint {
		t.Fatalf("caller %q, want %q", perr.Caller, s.CallerFingerprint)
	}
}

func TestConnectKeepsAnotherBroker(t *testing.T) {
	home := shortDir(t)
	writeFile(t, filepath.Join(home, client.BrokerFile), `socket = "/run/x.sock"`)
	_, perr := client.Connect(context.Background(), client.ConnectOptions{Dir: home, Address: "127.0.0.1:1", Host: "h", User: "u"})
	wantCode(t, perr, proto.CodeInvalidArgument)
	if _, err := os.Stat(filepath.Join(home, client.CallerKeyFile)); !os.IsNotExist(err) {
		t.Fatalf("a key was created: %v", err)
	}
}

func TestConnectRefusesBadNames(t *testing.T) {
	_, perr := client.Connect(context.Background(), client.ConnectOptions{Dir: shortDir(t), Address: "127.0.0.1:1", Host: "my host", User: "u"})
	wantCode(t, perr, proto.CodeInvalidArgument)
}

func TestNormalizeAddress(t *testing.T) {
	for in, want := range map[string]string{
		"broker-pi.tailnet.ts.net": "broker-pi.tailnet.ts.net:" + client.DefaultPort,
		"100.64.0.12:9000":         "100.64.0.12:9000",
		"::1":                      "[::1]:" + client.DefaultPort,
		"[::1]:9000":               "[::1]:9000",
	} {
		got, perr := client.NormalizeAddress(in)
		if perr != nil || got != want {
			t.Errorf("%s: got %q %v, want %q", in, got, perr, want)
		}
	}
	for _, bad := range []string{"", "a b", "host:port", "host:0", "-h:1"} {
		if _, perr := client.NormalizeAddress(bad); perr == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
