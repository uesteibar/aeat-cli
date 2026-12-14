package cli_test

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/uesteibar/aeat-cli/internal/client"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/setup"
)

// staleSession is a caller of the local broker whose session started
// before the caller got the group of the socket: a socket that refuses
// this process, a configuration that lists the user and a group database
// with the user in the group.
func staleSession(t *testing.T) *caller {
	t.Helper()
	dir := shortDir(t)
	socket := filepath.Join(dir, "broker.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	// The owner bits come first: none for the owner refuses this process.
	if err := os.Chmod(socket, 0o060); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(socket)
	if err != nil {
		t.Fatal(err)
	}
	gid := info.Sys().(*syscall.Stat_t).Gid

	session := &client.Session{
		ConfigPath: filepath.Join(dir, "config.toml"),
		GroupFile:  filepath.Join(dir, "group"),
		User:       func() (string, uint32, error) { return "alice", 4242, nil },
		Groups:     func() ([]int, error) { return []int{4242}, nil },
	}
	configDir := filepath.Join(dir, "aeat")
	if err := os.Mkdir(configDir, 0o700); err != nil {
		t.Fatal(err)
	}
	for path, content := range map[string]string{
		session.ConfigPath:                          fmt.Sprintf("[callers]\nlocal = [\"alice\"]\n[listen]\nsocket = %q\n", socket),
		session.GroupFile:                           fmt.Sprintf("aeat:x:%d:alice\n", gid),
		filepath.Join(configDir, client.BrokerFile): fmt.Sprintf("socket = %q\n", socket),
	} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	c := callerOf(t, configDir)
	c.session = session
	return c
}

func TestCallerWhoseSessionLacksTheGroup(t *testing.T) {
	c := staleSession(t)
	const (
		es = "✗ Setup te ha añadido al grupo aeat, pero tu sesión abierta aún no lo tiene.\n→ "
		en = "✗ Setup added you to the group aeat, but your open session does not have it yet.\n→ "
	)
	for _, tc := range []struct{ os, lang, want string }{
		{setup.OSLinux, "es", es + "cierra sesión y vuelve a entrar\n"},
		{setup.OSLinux, "en", en + "log out and log in again\n"},
		{setup.OSDarwin, "es", es + "abre una ventana o pestaña nueva de Terminal\n"},
		{setup.OSDarwin, "en", en + "open a new Terminal window or tab\n"},
	} {
		c.os = tc.os
		r := c.run("notifications", "list", "--lang", tc.lang)
		wantExit(t, r, proto.ExitDenied)
		if r.err != tc.want || r.out != "" {
			t.Errorf("%s %s: stderr\n%q\nwant\n%q\nstdout %q", tc.os, tc.lang, r.err, tc.want, r.out)
		}
	}

	c.os = setup.OSLinux
	r := c.run("status", "--json", "--lang", "en")
	wantExit(t, r, proto.ExitDenied)
	want := proto.Error{
		Code: proto.CodeSessionNeedsGroup, Caller: "alice",
		Message: "Setup added you to the group aeat, but your open session does not have it yet.\nLog out and log in again.",
	}
	if e := r.response(t).Error; e == nil || *e != want {
		t.Fatalf("JSON error %+v", e)
	}
}

// doctor warns: the installation is fine, this session is not yet.
func TestDoctorFromASessionThatLacksTheGroup(t *testing.T) {
	c := staleSession(t)
	m := newMachine(t).installed(allUsers())
	m.host, m.euid, m.session = host{}, 1000, c.session
	m.env = c.env

	r := m.run("doctor", "--json")
	wantExit(t, r, proto.ExitOK)
	var got doctorResult
	if err := json.Unmarshal(r.response(t).Result, &got); err != nil {
		t.Fatal(err)
	}
	want := setup.Check{
		ID: setup.CheckBroker, State: setup.StateWarning,
		Text:   "Your session does not have the group aeat yet",
		Reason: "It was already open when its user joined the group, so it cannot call the broker.",
		Fix:    "Log out and log in again.",
	}
	var broker setup.Check
	for _, check := range got.Checks {
		if check.ID == setup.CheckBroker {
			broker = check
		}
	}
	if broker != want {
		t.Fatalf("broker check %+v, want %+v", broker, want)
	}

	r = m.run("doctor")
	wantExit(t, r, proto.ExitOK)
	if line := lineWith(r.out, want.Text); line != "! "+want.Text {
		t.Fatalf("line %q:\n%s", line, r.out)
	}
	// A fix in words stays a sentence, as every such fix of doctor.
	if line := lineWith(r.out, want.Fix); line != "  "+want.Fix {
		t.Fatalf("fix %q:\n%s", line, r.out)
	}
}
