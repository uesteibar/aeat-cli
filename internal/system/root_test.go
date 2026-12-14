package system

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestParseSudoList(t *testing.T) {
	cases := []struct {
		name string
		out  string
		want Sudo
	}{
		{"not allowed", "User bob is not allowed to run sudo on box.\n", SudoNone},
		{"no password in a section that is not known", "Regles de box:\n(ALL) NOPASSWD: ALL\n", SudoNoPassword},
		{"with password", `Matching Defaults entries for ana on box:
    !lecture, env_reset

User ana may run the following commands on box:
    (ALL : ALL) ALL
`, SudoPassword},
		{"no password", `User agent may run the following commands on box:
    (ALL) NOPASSWD: ALL
`, SudoNoPassword},
		{"no password for one command", `User agent may run the following commands on box:
    (ALL) ALL
    (root) NOPASSWD: /usr/bin/systemctl restart x, PASSWD: /usr/bin/vim
`, SudoNoPassword},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := ParseSudoList(c.out)
			if err != nil || got != c.want {
				t.Errorf("ParseSudoList = %v, %v, want %v", got, err, c.want)
			}
		})
	}
}

// fakeDocker answers the ping of the Docker API on a Unix socket.
func fakeDocker(t *testing.T, status string) string {
	t.Helper()
	path := filepath.Join(shortTemp(t), "docker.sock")
	ln, err := net.Listen("unix", path)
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
			r := bufio.NewReader(c)
			line, _ := r.ReadString('\n')
			if strings.HasPrefix(line, "GET /_ping ") {
				c.Write([]byte("HTTP/1.1 " + status + "\r\nContent-Length: 2\r\n\r\nOK"))
			}
			c.Close()
		}
	}()
	return path
}

func TestDockerAnswers(t *testing.T) {
	ctx := context.Background()
	if !DockerAnswers(ctx, fakeDocker(t, "200 OK")) {
		t.Error("a daemon that answers the ping: want true")
	}
	if DockerAnswers(ctx, fakeDocker(t, "500 Internal Server Error")) {
		t.Error("a daemon that fails the ping: want false")
	}
	if DockerAnswers(ctx, filepath.Join(t.TempDir(), "none.sock")) {
		t.Error("no socket: want false")
	}
}

// fakeRunner answers commands from a map of "name arg..." to a result.
type fakeRunner struct {
	answers map[string]fakeAnswer
	calls   []string
}

type fakeAnswer struct {
	out []byte
	err error
	// echo returns stdin as the output, like a round trip of the TPM.
	echo bool
}

func (f *fakeRunner) Run(_ context.Context, stdin []byte, name string, args ...string) ([]byte, error) {
	line := strings.Join(append([]string{name}, args...), " ")
	f.calls = append(f.calls, line)
	a, ok := f.answers[line]
	if !ok {
		return nil, &exec.Error{Name: name, Err: exec.ErrNotFound}
	}
	if a.echo {
		return append([]byte(nil), stdin...), a.err
	}
	return a.out, a.err
}

func TestRootPaths(t *testing.T) {
	groups, err := ParseGroup(strings.NewReader(groupSample + "incus:x:972:carol\nincus-admin:x:973:dave\n"))
	if err != nil {
		t.Fatal(err)
	}
	run := &fakeRunner{answers: map[string]fakeAnswer{
		"sudo -l -n -U ana":   {out: []byte("User ana may run the following commands on box:\n    (ALL) ALL\n")},
		"sudo -l -n -U agent": {out: []byte("User agent is not allowed to run sudo on box.\n")},
		"sudo -l -n -U carol": {out: []byte("User carol may run the following commands on box:\n    (ALL) NOPASSWD: ALL\n")},
	}}
	daemon := filepath.Join(t.TempDir(), "none.sock")
	h := Host{Run: run, DockerSocket: daemon}
	ctx := context.Background()

	agent := h.RootPaths(ctx, User{Name: "agent", GID: 1001}, groups)
	if agent.Exposed() {
		t.Errorf("agent is in docker, but the daemon does not answer: %+v", agent)
	}
	h.DockerSocket = fakeDocker(t, "200 OK")
	answering := h.RootPaths(ctx, User{Name: "agent", GID: 1001}, groups)
	if runtime.GOOS == darwin {
		// Docker Desktop runs its daemon in a VM: no root of this Mac.
		if len(agent.Paths) != 0 || answering.Exposed() {
			t.Errorf("macOS: agent paths = %+v, with a daemon %+v: want none", agent.Paths, answering)
		}
	} else {
		if len(agent.Paths) != 1 || agent.Paths[0].Group != GroupDocker || agent.Paths[0].Active {
			t.Errorf("agent paths = %+v", agent.Paths)
		}
		if !answering.Exposed() {
			t.Error("agent is in docker and the daemon answers: want exposed")
		}
	}

	ana := h.RootPaths(ctx, User{Name: "ana", GID: 1000}, groups)
	if ana.Sudo != SudoPassword {
		t.Errorf("ana sudo = %v, want with password", ana.Sudo)
	}
	carol := h.RootPaths(ctx, User{Name: "carol", GID: 1005}, groups)
	if !carol.Exposed() || carol.Sudo != SudoNoPassword {
		t.Errorf("carol = %+v, want exposed by sudo and incus", carol)
	}
	// incus-admin opens the socket of incus that can do anything.
	dave := h.RootPaths(ctx, User{Name: "dave", GID: 1006}, groups)
	if !dave.Exposed() || len(dave.Paths) != 1 || dave.Paths[0].Group != GroupIncusAdmin {
		t.Errorf("dave = %+v, want exposed by incus-admin", dave)
	}
	backup := h.RootPaths(ctx, User{Name: "backup", GID: 1002}, groups)
	if !backup.Exposed() || backup.Paths[0].Group != "lxd" {
		t.Errorf("backup = %+v, want exposed by lxd", backup)
	}
}

// A sudo that answers in another language, or a rule set without a
// NOPASSWD tag, must never read as "no way to root".
func TestRootPathsReadsSudoOutputItDoesNotKnow(t *testing.T) {
	const (
		catalanNoPassword = "L'usuari agent pot executar les ordres següents a box:\n    (ALL) NOPASSWD: ALL\n"
		catalanPassword   = "L'usuari agent pot executar les ordres següents a box:\n    (ALL) ALL\n"
		noAuthenticate    = `Matching Defaults entries for agent on box:
    secure_path=/usr/local/sbin\:/usr/local/bin\:/usr/bin, !authenticate

User agent may run the following commands on box:
    (ALL) ALL
`
	)
	cases := []struct {
		name        string
		out         string
		wantExposed bool
		wantUnknown bool
	}{
		{"another language with a NOPASSWD rule", catalanNoPassword, true, false},
		{"another language without NOPASSWD", catalanPassword, false, true},
		{"no output", "", false, true},
		{"authentication off by default", noAuthenticate, true, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := Host{
				Run:          &fakeRunner{answers: map[string]fakeAnswer{"sudo -l -n -U agent": {out: []byte(c.out)}}},
				DockerSocket: filepath.Join(t.TempDir(), "none.sock"),
			}
			r := h.RootPaths(context.Background(), User{Name: "agent", GID: 1}, nil)
			if r.Exposed() != c.wantExposed {
				t.Errorf("exposed = %v, want %v (%+v)", r.Exposed(), c.wantExposed, r)
			}
			if (r.SudoErr != nil) != c.wantUnknown {
				t.Errorf("SudoErr = %v, want unknown %v", r.SudoErr, c.wantUnknown)
			}
		})
	}
}

// The commands whose output this package reads must not answer in the
// language of the user.
func TestExecRunsCommandsInTheCLocale(t *testing.T) {
	t.Setenv("LC_ALL", "ca_ES.UTF-8")
	t.Setenv("LANGUAGE", "ca")
	out, err := Exec{}.Run(context.Background(), nil, "sh", "-c", `printf '%s|%s' "$LC_ALL" "$LANGUAGE"`)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(out); got != "C|" {
		t.Errorf("LC_ALL|LANGUAGE of the command = %q, want %q", got, "C|")
	}
}

// A command that root runs gets a fixed environment, never the caller's.
func TestExecGivesCommandsAFixedEnvironment(t *testing.T) {
	t.Setenv("PATH", t.TempDir()+":"+os.Getenv("PATH"))
	t.Setenv("AEAT_CALLER_VALUE", "from the caller")
	t.Setenv("LD_LIBRARY_PATH", t.TempDir())
	out, err := Exec{}.Run(context.Background(), nil, "sh", "-c", `printf '%s|%s|%s' "$PATH" "${AEAT_CALLER_VALUE-unset}" "${LD_LIBRARY_PATH-unset}"`)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(out), "/usr/sbin:/usr/bin:/sbin:/bin|unset|unset"; got != want {
		t.Errorf("PATH|AEAT_CALLER_VALUE|LD_LIBRARY_PATH of the command = %q, want %q", got, want)
	}
}

// Exec must never execute a tool from PATH, and must report ErrUntrustedTool
// (not ErrNotFound) when the tool is absent from trustedBinDirs but on PATH.
func TestExecIgnoresPATH(t *testing.T) {
	dir := t.TempDir()
	fake := filepath.Join(dir, "aeat-fake-tool")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\necho hijacked\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	out, err := (Exec{}).Run(context.Background(), nil, "aeat-fake-tool")
	if !errors.Is(err, ErrUntrustedTool) {
		t.Fatalf("Exec on PATH-only tool: err=%v out=%q, want ErrUntrustedTool", err, out)
	}
	if NotInstalled(err) {
		t.Fatalf("NotInstalled(%v) = true, want false so doctor skips instead of reporting OK", err)
	}
	if len(out) != 0 {
		t.Fatalf("Exec ran untrusted tool from PATH: out=%q", out)
	}
	// A tool missing from both trustedBinDirs and PATH still reports NotInstalled.
	if _, err := (Exec{}).Run(context.Background(), nil, "aeat-definitely-missing-tool"); !NotInstalled(err) {
		t.Fatalf("missing tool err=%v, want NotInstalled", err)
	}
}

func TestUntrustedToolNotTreatedAsAbsent(t *testing.T) {
	untrusted := fmt.Errorf("tool (/usr/local/bin/tool): %w", ErrUntrustedTool)
	h := Host{
		Run: &fakeRunner{answers: map[string]fakeAnswer{
			"sudo -l -n -U agent":              {err: untrusted},
			"tailscale debug prefs":            {err: untrusted},
			"systemctl is-active sshd.service": {err: untrusted},
		}},
		DockerSocket: filepath.Join(t.TempDir(), "none.sock"),
	}
	if r := h.RootPaths(context.Background(), User{Name: "agent", GID: 1}, nil); !errors.Is(r.SudoErr, ErrUntrustedTool) {
		t.Errorf("RootPaths SudoErr = %v, want ErrUntrustedTool", r.SudoErr)
	}
	if _, err := h.TailscaleSSH(context.Background()); !errors.Is(err, ErrUntrustedTool) {
		t.Errorf("TailscaleSSH err = %v, want ErrUntrustedTool", err)
	}
	if _, err := h.SSHRunning(context.Background()); !errors.Is(err, ErrUntrustedTool) {
		t.Errorf("SSHRunning err = %v, want ErrUntrustedTool", err)
	}
}

func TestRootPathsWithoutSudo(t *testing.T) {
	h := Host{Run: &fakeRunner{}, DockerSocket: filepath.Join(t.TempDir(), "none.sock")}
	r := h.RootPaths(context.Background(), User{Name: "agent", GID: 1}, nil)
	if r.Exposed() || r.Sudo != SudoNone || r.SudoErr != nil {
		t.Errorf("no sudo installed: %+v", r)
	}
	h.Run = &fakeRunner{answers: map[string]fakeAnswer{"sudo -l -n -U agent": {err: errors.New("exit status 1")}}}
	r = h.RootPaths(context.Background(), User{Name: "agent", GID: 1}, nil)
	if r.SudoErr == nil {
		t.Error("a failed sudo -l: want SudoErr")
	}
}

// shortTemp is a temporary directory with a short path: a Unix socket path
// has at most 107 bytes.
func shortTemp(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "aeat-sys")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}
