package broker

import (
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/uesteibar/aeat-cli/internal/fakeaeat"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/selfsigned"
)

func TestSocketModeFollowsTheCallerList(t *testing.T) {
	cases := []struct {
		local string
		mode  os.FileMode
	}{
		{`local = ["me"]`, 0o600},
		{`local = ["me", "other"]`, 0o666},
		{`local_all = true`, 0o666},
	}
	for _, c := range cases {
		h := start(t, setup{local: c.local})
		info, err := os.Stat(h.socket)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode()&os.ModeSocket == 0 || info.Mode().Perm() != c.mode {
			t.Errorf("%s: socket mode %v, want %v", c.local, info.Mode(), c.mode)
		}
	}
}

// activatedSocket makes a listening socket as systemd does for socket
// activation, and returns its path and a file descriptor for the broker.
func activatedSocket(t *testing.T) (string, int) {
	t.Helper()
	path := filepath.Join(shortDir(t), "activated.sock")
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	ul := l.(*net.UnixListener)
	ul.SetUnlinkOnClose(false) // systemd keeps the path; the test closes only its copy
	f, err := ul.File()
	if err != nil {
		t.Fatal(err)
	}
	fd, err := syscall.Dup(int(f.Fd()))
	f.Close()
	l.Close()
	if err != nil {
		t.Fatal(err)
	}
	return path, fd
}

func TestSocketActivation(t *testing.T) {
	path, fd := activatedSocket(t)
	h := start(t, setup{activation: fd})
	if _, err := os.Stat(h.socket); !os.IsNotExist(err) {
		t.Fatalf("the broker bound the configured path too: %v", err)
	}
	st := decode[proto.StatusResult](t, roundTrip(t, dialUnix(t, path), request(t, proto.VerbStatus, nil)))
	if st.Caller != userMe {
		t.Fatalf("status: %+v", st)
	}
}

// The socket unit sets the mode and the group of an activated socket. The
// broker must not change them, at start or at reload, even when its caller
// list would give another mode.
func TestActivatedSocketKeepsItsMode(t *testing.T) {
	const unitMode = 0o660
	path, fd := activatedSocket(t)
	if err := os.Chmod(path, unitMode); err != nil {
		t.Fatal(err)
	}
	h := start(t, setup{activation: fd, local: `local = ["me", "other"]`})
	checkMode := func(when string) {
		t.Helper()
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != unitMode {
			t.Fatalf("%s: mode %v, want %v", when, info.Mode().Perm(), os.FileMode(unitMode))
		}
	}
	checkMode("start")
	h.editConfig(`local = ["me", "other"]`, `local_all = true`)
	decode[proto.ReloadResult](t, h.callAdmin(proto.VerbAdminReload, nil))
	checkMode("reload")
}

// In production the broker reads its identity and its TLS key from the
// systemd credentials. A dev broker without identity_file does the same.
func TestIdentitiesFromCredentials(t *testing.T) {
	credentials := shortDir(t)
	_, caller := newKey(t, shortDir(t), "caller")
	bundle, err := selfsigned.Generate("server", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(credentials, "aeat-broker-tls"), bundle, 0o600); err != nil {
		t.Fatal(err)
	}
	server, err := selfsigned.Load(bundle)
	if err != nil {
		t.Fatal(err)
	}
	s, nw := networkSetup(t, setup{credential: true, env: map[string]string{envCredentials: credentials}}, caller)
	s.listen = fmt.Sprintf("network = %q\nserver_identity = \"credential:aeat-broker-tls\"", nw.addr)
	h := start(t, s)

	conn, seen := dialTLS(t, nw.addr, &tls.Config{Certificates: []tls.Certificate{caller}})
	if seen != fingerprint(server) {
		t.Fatalf("broker fingerprint %s, want the key of the credential %s", seen, fingerprint(server))
	}
	decode[proto.ListResult](t, roundTrip(t, conn, request(t, proto.VerbList, proto.ListArgs{})))
	st := decode[proto.StatusResult](t, h.call(proto.VerbStatus, nil))
	if st.Certificate.Holder == "" {
		t.Fatalf("status: %+v", st)
	}
}

func TestBindReplacesOnlyStaleSockets(t *testing.T) {
	dir := shortDir(t)
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := bindUnix(file, modeOwnerOnly); err == nil {
		t.Error("bound over a regular file")
	}

	live := filepath.Join(dir, "live.sock")
	other, err := net.Listen("unix", live)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if _, err := bindUnix(live, modeOwnerOnly); err == nil {
		t.Error("bound over a socket that another process answers on")
	}

	stale := filepath.Join(dir, "stale.sock")
	old, err := net.Listen("unix", stale)
	if err != nil {
		t.Fatal(err)
	}
	old.(*net.UnixListener).SetUnlinkOnClose(false)
	old.Close()
	l, err := bindUnix(stale, modeOwnerOnly)
	if err != nil {
		t.Fatalf("stale socket: %v", err)
	}
	l.Close()
}

func TestActivationRefusesUnknownNames(t *testing.T) {
	env := map[string]string{"LISTEN_PID": strconv.Itoa(os.Getpid()), "LISTEN_FDS": "1", "LISTEN_FDNAMES": "other"}
	if _, err := activated(func(k string) string { return env[k] }, 3); err == nil {
		t.Fatal("no error")
	}
	env["LISTEN_PID"] = "1"
	if got, err := activated(func(k string) string { return env[k] }, 3); err != nil || len(got) != 0 {
		t.Fatalf("activation for another process: %v %v", got, err)
	}
}

// freePort asks the system for a free loopback port.
func freePort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", fakeaeat.LoopbackAddr)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}

func newKey(t *testing.T, dir, name string) (path string, cert tls.Certificate) {
	t.Helper()
	bundle, err := selfsigned.Generate(name, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	path = filepath.Join(dir, name+".pem")
	if err := os.WriteFile(path, bundle, 0o600); err != nil {
		t.Fatal(err)
	}
	cert, err = selfsigned.Load(bundle)
	if err != nil {
		t.Fatal(err)
	}
	return path, cert
}

func fingerprint(c tls.Certificate) string {
	return proto.FormatFingerprint(proto.Fingerprint(c.Leaf))
}

type network struct {
	addr     string
	serverFP string
}

// networkSetup adds a network listener and one approved remote caller.
func networkSetup(t *testing.T, s setup, caller tls.Certificate) (setup, network) {
	t.Helper()
	dir := shortDir(t)
	serverPath, server := newKey(t, dir, "server")
	addr := freePort(t)
	s.listen = fmt.Sprintf("network = %q\nserver_identity = %q", addr, serverPath)
	s.remote = fmt.Sprintf("[[callers.remote]]\nname = \"laptop/agent\"\nfingerprint = %q\napproved = \"2026-12-01\"\n", fingerprint(caller))
	return s, network{addr: addr, serverFP: fingerprint(server)}
}

// dialTLS connects to the network listener and returns the fingerprint of
// the broker key it saw.
func dialTLS(t *testing.T, addr string, cfg *tls.Config) (*tls.Conn, string) {
	t.Helper()
	cfg.InsecureSkipVerify = true // the test pins the fingerprint instead
	conn, err := tls.Dial("tcp", addr, cfg)
	if err != nil {
		t.Fatal(err)
	}
	return conn, proto.FormatFingerprint(proto.Fingerprint(conn.ConnectionState().PeerCertificates[0]))
}

func TestNetworkListener(t *testing.T) {
	_, caller := newKey(t, shortDir(t), "caller")
	s, nw := networkSetup(t, setup{}, caller)
	h := start(t, s)

	conn, seen := dialTLS(t, nw.addr, &tls.Config{Certificates: []tls.Certificate{caller}})
	if seen != nw.serverFP {
		t.Fatalf("broker fingerprint %s, want %s", seen, nw.serverFP)
	}
	if v := conn.ConnectionState().Version; v != tls.VersionTLS13 {
		t.Fatalf("TLS version %x", v)
	}
	st := decode[proto.StatusResult](t, roundTrip(t, conn, request(t, proto.VerbStatus, nil)))
	if st.Caller != "laptop/agent" {
		t.Fatalf("status: %+v", st)
	}
	conn, _ = dialTLS(t, nw.addr, &tls.Config{Certificates: []tls.Certificate{caller}})
	decode[proto.ListResult](t, roundTrip(t, conn, request(t, proto.VerbList, proto.ListArgs{})))
	if entry := h.lastAudit(); entry["caller"] != "laptop/agent" || entry["key"] != fingerprint(caller) || entry["remote"] == "" {
		t.Fatalf("audit: %v", entry)
	}
}

// holdConn opens a TCP connection from the loopback address from and sends
// nothing, as a slow client that never starts its TLS handshake.
func holdConn(t *testing.T, addr, from string) net.Conn {
	t.Helper()
	d := &net.Dialer{Timeout: 5 * time.Second, LocalAddr: &net.TCPAddr{IP: net.ParseIP(from)}}
	conn, err := d.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

// waitClosed waits for the broker to close conn.
func waitClosed(t *testing.T, conn net.Conn, what string) {
	t.Helper()
	conn.SetReadDeadline(time.Now().Add(safetyNet))
	_, err := conn.Read(make([]byte, 1))
	var ne net.Error
	if err == nil || errors.As(err, &ne) && ne.Timeout() {
		t.Fatalf("the broker did not close %s: %v", what, err)
	}
}

// lateClock puts the deadlines of the connections an hour from now: a
// connection that the broker holds does not end by itself during a test.
func lateClock() *testClock {
	c := &testClock{}
	c.advance(time.Hour)
	return c
}

// While the held connections cannot end, what the broker closes is over the
// cap, and what it answers does not wait for them.
func TestOneAddressCannotHoldTheNetworkListener(t *testing.T) {
	_, caller := newKey(t, shortDir(t), "caller")
	s, nw := networkSetup(t, setup{clock: lateClock()}, caller)
	start(t, s)
	const flooder = "127.0.0.2"

	held := make([]net.Conn, maxConns)
	for i := range held {
		held[i] = holdConn(t, nw.addr, flooder)
	}
	waitClosed(t, holdConn(t, nw.addr, flooder), "a connection over the cap of its address")

	st := decode[proto.StatusResult](t, sendFrom(t, nw.addr, "127.0.0.3", caller, proto.VerbStatus, nil))
	if st.Caller != "laptop/agent" {
		t.Fatalf("an approved caller from another address got %+v", st)
	}
}

// A connection without a TLS handshake ends before the deadline of a
// request. The witness opens first and sends nothing: it outlives the
// silent connection only when the handshake deadline is the shorter one.
func TestAConnectionWithoutAHandshakeEndsAtItsOwnDeadline(t *testing.T) {
	_, caller := newKey(t, shortDir(t), "caller")
	s, nw := networkSetup(t, setup{}, caller)
	h := start(t, s)

	witness := dialUnix(t, h.socket)
	waitClosed(t, holdConn(t, nw.addr, "127.0.0.2"), "a connection without a handshake")
	decode[proto.StatusResult](t, roundTrip(t, witness, request(t, proto.VerbStatus, nil)))
}

// answered sends a status request on conn and says whether the broker
// answered it: false when it closed the connection instead.
func answered(t *testing.T, conn net.Conn) bool {
	t.Helper()
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(safetyNet))
	if _, err := conn.Write(request(t, proto.VerbStatus, nil)); err != nil {
		return false
	}
	conn.(interface{ CloseWrite() error }).CloseWrite()
	resp, err := proto.ReadResponse(conn, proto.MaxResponseBytes)
	return err == nil && resp.OK
}

// One user may not hold every slot of the caller socket: connections that
// send nothing stay open until the read deadline.
func TestOneUserCannotHoldTheCallerSocket(t *testing.T) {
	h := start(t, setup{clock: lateClock()})
	held := make([]net.Conn, maxUIDConns)
	for i := range held {
		held[i] = dialUnix(t, h.socket)
		t.Cleanup(func() { held[i].Close() })
	}
	waitClosed(t, dialUnix(t, h.socket), "a connection over the cap of its user")

	// A place that the user frees is theirs again. The broker frees it
	// after it closes the connection, so a first try may still be one too
	// many.
	decode[proto.StatusResult](t, roundTrip(t, held[0], request(t, proto.VerbStatus, nil)))
	for end := time.Now().Add(safetyNet); !answered(t, dialUnix(t, h.socket)); {
		if time.Now().After(end) {
			t.Fatal("no place for the user after one of their connections ended")
		}
	}
}

func TestNetworkRefusesUnknownKeys(t *testing.T) {
	dir := shortDir(t)
	_, caller := newKey(t, dir, "caller")
	_, stranger := newKey(t, dir, "stranger")
	s, nw := networkSetup(t, setup{comparecer: "on"}, caller)
	h := start(t, s)

	for _, verb := range []string{proto.VerbList, proto.VerbComparecer, proto.VerbStatus} {
		conn, _ := dialTLS(t, nw.addr, &tls.Config{Certificates: []tls.Certificate{stranger}})
		e := wantError(t, roundTrip(t, conn, request(t, verb, proto.ItemArgs{ID: idPendingInPeriod})), proto.CodeNotCaller)
		if e.Caller != fingerprint(stranger) {
			t.Fatalf("caller %q", e.Caller)
		}
	}
	if entry := h.lastAudit(); entry["result"] != proto.CodeNotCaller || entry["key"] != fingerprint(stranger) {
		t.Fatalf("audit: %v", entry)
	}

	// Without a client certificate, or with TLS 1.2, there is no request.
	for name, cfg := range map[string]*tls.Config{
		"no certificate": {},
		"TLS 1.2":        {Certificates: []tls.Certificate{caller}, MaxVersion: tls.VersionTLS12},
	} {
		cfg.InsecureSkipVerify = true
		conn, err := tls.Dial("tcp", nw.addr, cfg)
		if err == nil {
			conn.SetDeadline(time.Now().Add(safetyNet))
			conn.Write(request(t, proto.VerbStatus, nil))
			conn.CloseWrite()
			_, err = proto.ReadResponse(conn, proto.MaxResponseBytes)
			conn.Close()
		}
		if err == nil {
			t.Errorf("%s: the broker answered", name)
		}
	}
	if ops := h.operations(); len(ops) != 0 {
		t.Fatalf("calls to the AEAT: %v", ops)
	}
}

func TestNewRefusesUnsafeStarts(t *testing.T) {
	k := sharedKit(t)
	dir := shortDir(t)
	write := func(name string, data []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	valid := write("valid.pem", pemBundle(t, k.Clients[fakeaeat.ClientRSA]))
	expired := write("expired.pem", pemBundle(t, k.Clients[fakeaeat.ClientExpired]))
	devConfig := func(endpoint, identity string) string {
		return fmt.Sprintf("environment = \"dev\"\n[dev]\nendpoint = %q\nca = %q\nidentity_file = %q\n[notifications]\ncomparecer = \"off\"\n[callers]\nlocal = [\"me\"]\n[listen]\nsocket = %q\nadmin_socket = %q\n",
			endpoint, k.Manifest.CA, identity, filepath.Join(dir, "b.sock"), filepath.Join(dir, "a.sock"))
	}
	production := fmt.Sprintf("environment = \"production\"\n[notifications]\ncomparecer = \"off\"\n[callers]\nlocal = [\"me\"]\n[listen]\nsocket = %q\nadmin_socket = %q\n",
		filepath.Join(dir, "b.sock"), filepath.Join(dir, "a.sock"))

	credentials := shortDir(t)
	if err := os.WriteFile(filepath.Join(credentials, "aeat-cert"), pemBundle(t, k.Clients[fakeaeat.ClientRSA]), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		config string
		env    map[string]string
		want   string // part of the error; empty: New works
	}{
		{"dev with a remote endpoint", devConfig("https://192.0.2.1:443", valid), nil, "loopback"},
		{"expired identity", devConfig("https://127.0.0.1:1", expired), nil, "expired"},
		{"identity file missing", devConfig("https://127.0.0.1:1", filepath.Join(dir, "none.pem")), nil, "none.pem"},
		{"production without credentials", production, nil, "CREDENTIALS_DIRECTORY"},
		{"production with credentials", production, map[string]string{"CREDENTIALS_DIRECTORY": credentials}, ""},
		{"dev credential without credentials", devConfig("https://127.0.0.1:1", ""), nil, "CREDENTIALS_DIRECTORY"},
		{"server credential without credentials", devConfig("https://127.0.0.1:1", valid) + "network = \"127.0.0.1:7443\"\nserver_identity = \"credential:aeat-broker-tls\"\n", nil, "CREDENTIALS_DIRECTORY"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			path := write("config.toml", []byte(c.config))
			_, err := New(Options{ConfigPath: path, Lookup: testUsers, Getenv: func(k string) string { return c.env[k] }})
			switch {
			case c.want == "" && err != nil:
				t.Fatal(err)
			case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
				t.Fatalf("error %v, want %q", err, c.want)
			}
		})
	}
}
