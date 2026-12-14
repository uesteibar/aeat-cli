package main

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/uesteibar/aeat-cli/internal/aeat"
	"github.com/uesteibar/aeat-cli/internal/setup"
	"github.com/uesteibar/aeat-cli/internal/update"
)

// On macOS there is no Docker with systemd: the scenarios install for
// real on the Mac that runs the harness, a GitHub Actions runner where
// sudo needs no password. Every command runs through sudo, and each
// scenario uninstalls what it set up. Never run this on a Mac of a
// person: it creates users and a LaunchDaemon.
var hostMac = runtime.GOOS == setup.OSDarwin

const (
	macLabel  = "mac"
	cmdSudo   = "sudo"
	sudoBatch = "-n" // never ask for a password: the runner needs none
	// exitMarker carries the exit code of a command in a pseudo terminal:
	// script of macOS does not pass it on.
	exitMarker = "aeat-sys-exit="
	// The user that the agents run as, made with dscl on the runner.
	agentUID    = "7101"
	staffGID    = "20"
	agentHome   = "/Users/" + userAgent
	agentShell  = "/bin/zsh"
	fakeLog     = optDir + "/fake.log"
	releasesLog = optDir + "/releases.log"
	macRootOwn  = "root:wheel 755"
)

var exitLine = regexp.MustCompile(exitMarker + `(\d+)\r?\n?`)

// command is args run as user on the machine: docker exec in its
// container, or sudo on this Mac. interactive keeps stdin open.
func (b *box) command(ctx context.Context, user string, interactive bool, env []string, args ...string) *exec.Cmd {
	if b.mac {
		sudo := []string{sudoBatch, "-H"}
		if user != userRoot {
			sudo = append(sudo, "-u", user)
		}
		sudo = append(sudo, "env", update.EnvNoCheck+"=1")
		sudo = append(append(sudo, env...), args...)
		cmd := exec.CommandContext(ctx, cmdSudo, sudo...)
		cmd.Dir = "/"
		return cmd
	}
	d := []string{"exec"}
	if interactive {
		d = append(d, "--interactive")
	}
	d = append(d, "--user", user)
	for _, e := range env {
		d = append(d, "--env", e)
	}
	d = append(append(d, b.name), args...)
	return exec.CommandContext(ctx, "docker", d...)
}

// host runs a command on this Mac as root and returns its combined
// output; a command that fails is an error.
func (b *box) host(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(b.s.ctx, commandTimeout)
	defer cancel()
	out, err := b.command(ctx, userRoot, false, nil, args...).CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("%s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

// pty is line in a pseudo terminal: script of util-linux in a container,
// script of macOS here, which ends the output with the exit code.
func (b *box) pty(line string) []string {
	if b.mac {
		return []string{"script", "-q", "/dev/null", "sh", "-c", line + `; echo "` + exitMarker + `$?"`}
	}
	return []string{"script", "--quiet", "--return", "--flush", "--command", line, "/dev/null"}
}

// ptyDone says whether the output of a pseudo terminal on this Mac has
// its exit code: stdin may close.
func (b *box) ptyDone(text string) bool { return b.mac && exitLine.MatchString(text) }

// ptyExit is the output of a command in a pseudo terminal without the
// exit marker, and its exit code.
func (b *box) ptyExit(text string, runErr error) (string, int) {
	var ee *exec.ExitError
	if !b.mac {
		switch {
		case errors.As(runErr, &ee):
			return text, ee.ExitCode()
		case runErr != nil:
			b.s.fatal("run script: %v", runErr)
		}
		return text, 0
	}
	if runErr != nil && !errors.As(runErr, &ee) {
		b.s.fatal("run script: %v", runErr)
	}
	m := exitLine.FindStringSubmatchIndex(text)
	if m == nil {
		b.s.fatal("script gave no exit code: %v", runErr)
	}
	code, _ := strconv.Atoi(text[m[2]:m[3]])
	return text[:m[0]] + text[m[1]:], code
}

// aeatBin is how a command names the installed aeat: on the PATH of a
// container, by its path on the Mac, where sudo may reset the PATH.
func (b *box) aeatBin() string {
	if b.mac {
		return setup.BinaryPath
	}
	return "aeat"
}

// copyIn copies a file or folder of the host to dst on the machine.
func (b *box) copyIn(src, dst string) error {
	if b.mac {
		_, err := b.host("cp", "-R", src, dst)
		return err
	}
	_, err := b.s.docker("cp", src, b.name+":"+dst)
	return err
}

// background starts args as root and returns: a systemd unit in a
// container, a process of its own on the Mac, with its output in log.
func (b *box) background(unit, log string, args ...string) error {
	if !b.mac {
		_, err := b.quiet(append([]string{"systemd-run", "--unit", unit, "--quiet"}, args...)...)
		return err
	}
	_, err := b.host("sh", "-c", "nohup "+quote(args)+" > "+log+" 2>&1 < /dev/null &")
	return err
}

// hostMachine is this Mac, ready for a scenario: nothing of aeat
// installed, the user agent, and the binaries in optDir.
func (s *sc) hostMachine(o machineOptions) *box {
	b := &box{s: s, name: macLabel, label: macLabel, mac: true}
	s.note("machine %s: this Mac, a GitHub Actions runner; every command runs with sudo", macLabel)
	b.reset()
	s.cleanup = append(s.cleanup, b.reset)
	b.ensureAgent()
	_, err := b.host("mkdir", "-p", optDir)
	s.must(err, "make "+optDir)
	bin := s.bins.aeat
	if o.testHook {
		bin = s.bins.hook
	}
	if o.bin != "" {
		bin = o.bin
	}
	_, err = b.host("install", "-m", "0755", bin, installer)
	s.must(err, "copy aeat")
	if o.fake {
		_, err = b.host("install", "-m", "0755", s.bins.fake, fakeBinary)
		s.must(err, "copy aeat-fake")
	}
	return b
}

// reset takes away what a scenario left: the broker through aeat
// uninstall, the fakes, their files and the hooks.
func (b *box) reset() {
	_, _ = b.host("sh", "-c", "if [ -x "+setup.BinaryPath+" ]; then "+setup.BinaryPath+" uninstall --yes; "+
		"elif [ -x "+installer+" ]; then "+installer+" uninstall --yes; fi")
	_, _ = b.host("pkill", "-f", fakeBinary)
	_, _ = b.host("rm", "-rf", optDir, certPath, aeat.HookFile, update.HookFile)
}

// ensureAgent creates the user agent, once per runner.
func (b *box) ensureAgent() {
	if _, err := b.host("id", userAgent); err == nil {
		return
	}
	rec := "/Users/" + userAgent
	for _, kv := range [][]string{nil, {"UniqueID", agentUID}, {"PrimaryGroupID", staffGID},
		{"UserShell", agentShell}, {"NFSHomeDirectory", agentHome}} {
		_, err := b.host(append([]string{"dscl", ".", "-create", rec}, kv...)...)
		b.s.must(err, "create the user "+userAgent)
	}
	_, err := b.host("sh", "-c", "mkdir -p "+agentHome+" && chown "+userAgent+":staff "+agentHome+" && dscacheutil -flushcache")
	b.s.must(err, "the home of "+userAgent)
	b.s.note("the user %s (uid %s) exists now", userAgent, agentUID)
}

// macJournal shows the end of the log of the broker.
func (b *box) macJournal() {
	b.sh("tail -n " + journalLines + " " + setup.MacLogPath)
}

// macBrokerPID is the process of the LaunchDaemon, or "".
func (b *box) macBrokerPID() string {
	out, err := b.host("launchctl", "print", "system/"+setup.DaemonLabel)
	if err != nil {
		return ""
	}
	for _, l := range strings.Split(out, "\n") {
		if pid, ok := strings.CutPrefix(strings.TrimSpace(l), "pid = "); ok {
			return pid
		}
	}
	return ""
}

// waitBroker waits until the LaunchDaemon runs a broker, or gives up.
func (b *box) waitBroker() string {
	deadline := time.Now().Add(fakeTimeout)
	for time.Now().Before(deadline) {
		if pid := b.macBrokerPID(); pid != "" {
			return pid
		}
		time.Sleep(waitStep)
	}
	return ""
}
