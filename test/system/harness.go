package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/uesteibar/aeat-cli/internal/aeat"
	"github.com/uesteibar/aeat-cli/internal/fakeaeat"
	"github.com/uesteibar/aeat-cli/internal/fakeaeat/testpki"
	"github.com/uesteibar/aeat-cli/internal/i18n"
	"github.com/uesteibar/aeat-cli/internal/nif"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/soap"
	"github.com/uesteibar/aeat-cli/internal/update"
)

// Paths inside a container.
const (
	optDir     = "/opt/aeat-sys"
	installer  = optDir + "/aeat" // the binary as downloaded; setup copies it
	fakeBinary = optDir + "/aeat-fake"
	fakeDir    = optDir + "/fake"
	certPath   = "/tmp/cert.p12" // /tmp is a tmpfs
	fakeUnit   = "aeat-fake"
	swtpmUnit  = "swtpm"
	swtpmState = "/var/lib/swtpm"
	userRoot   = "root"
	userAgent  = "agent"
	userBob    = "bob"
)

const (
	summaryFile    = "summary.md"
	commandTimeout = 3 * time.Minute
	bootTimeout    = 2 * time.Minute
	waitStep       = 200 * time.Millisecond
	fakeTimeout    = 30 * time.Second
	stopTimeout    = "10"
	// echoSettle is the time the CLI needs between its password prompt
	// and turning the echo off; the prompt comes first.
	echoSettle = 500 * time.Millisecond
	// lineUI keeps setup on the line front end, which the scenarios read
	// line by line, even when a TERM reaches the pseudo terminal.
	lineUI       = "AEAT_UI=line"
	langFlag     = "--lang"
	lang         = "en"
	jsonFlag     = "--json"
	denied       = "Permission denied"
	notFound     = "No such file"
	journalLines = "40"
)

// scenario is one entry of the transcript set.
type scenario struct {
	name  string
	title string
	run   func(s *sc)
}

// outcome of a scenario.
type outcome struct {
	name, title, file string
	checks, failures  int
	aborted           bool
	seconds           float64
}

func (o outcome) passed() bool { return o.failures == 0 && !o.aborted }

func (o outcome) verdict() string {
	if o.passed() {
		return "passed"
	}
	return "FAILED"
}

// abort is the panic value of fatal.
type abort struct{}

// sc is the state of a running scenario.
type sc struct {
	ctx      context.Context
	name     string
	dir      string // .verify/system/<time>-<rev>, where the transcript goes
	bins     binaries
	out      bytes.Buffer
	checks   int
	failures int
	cleanup  []func()
	masks    map[string]string // full NIF to masked NIF, in the transcript
}

// play runs s on fresh machines and writes its transcript.
func play(ctx context.Context, s scenario, n int, bins binaries, dir, revision string) (o outcome) {
	start := time.Now()
	st := &sc{ctx: ctx, name: s.name, dir: dir, bins: bins}
	o = outcome{name: s.name, title: s.title, file: fmt.Sprintf("%02d-%s.md", n, s.name)}
	st.printf("# %s\n\nScenario `%s`, revision %s, %s. Each command runs in a container; `user@machine$` is who runs it.\n\n```\n",
		s.title, s.name, revision, start.UTC().Format(time.RFC3339))
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(abort); !ok {
				st.check(false, "the harness: %v", r)
			}
			o.aborted = true
		}
		for i := len(st.cleanup) - 1; i >= 0; i-- {
			st.cleanup[i]()
		}
		o.checks, o.failures = st.checks, st.failures
		o.seconds = time.Since(start).Seconds()
		st.printf("```\n\n%d checks, %d failed: %s.\n", o.checks, o.failures, o.verdict())
		_ = os.WriteFile(filepath.Join(dir, o.file), st.out.Bytes(), 0o600)
	}()
	s.run(st)
	return o
}

func summary(results []outcome, revision string) string {
	var b strings.Builder
	where := "Image: " + image
	if hostMac {
		where = "Machine: this Mac, " + runtime.GOARCH + ", no Docker"
	}
	fmt.Fprintf(&b, "# System scenarios\n\n- Revision: %s\n- %s\n\n", revision, where)
	b.WriteString("| Scenario | Result | Checks | Failed | Seconds | Transcript |\n| --- | --- | --- | --- | --- | --- |\n")
	for _, o := range results {
		fmt.Fprintf(&b, "| %s | %s | %d | %d | %.0f | %s |\n", o.title, o.verdict(), o.checks, o.failures, o.seconds, o.file)
	}
	return b.String()
}

func (s *sc) printf(format string, args ...any) {
	text := fmt.Sprintf(format, args...)
	for full, masked := range s.masks {
		text = strings.ReplaceAll(text, full, masked)
	}
	s.out.WriteString(text)
}

// maskNIF shows n masked in the rest of the transcript.
func (s *sc) maskNIF(n string) {
	if s.masks == nil {
		s.masks = map[string]string{}
	}
	s.masks[n] = nif.Mask(n)
}

// note writes a line of the harness.
func (s *sc) note(format string, args ...any) {
	s.printf("\n# "+format+"\n", args...)
}

// check records a check and returns ok.
func (s *sc) check(ok bool, format string, args ...any) bool {
	s.checks++
	if ok {
		s.printf("# ✓ "+format+"\n", args...)
	} else {
		s.failures++
		s.printf("# ✗ FAILED: "+format+"\n", args...)
	}
	return ok
}

// fatal records a failure and ends the scenario.
func (s *sc) fatal(format string, args ...any) {
	s.check(false, format, args...)
	panic(abort{})
}

// must ends the scenario when err is set.
func (s *sc) must(err error, what string) {
	if err != nil {
		s.fatal("%s: %v", what, err)
	}
}

// docker runs a docker command of the harness. It is not in the
// transcript.
func (s *sc) docker(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(s.ctx, commandTimeout)
	defer cancel()
	return docker(ctx, args...)
}

// network creates the Docker network of the scenario.
func (s *sc) network() {
	_, _ = s.docker("network", "rm", network)
	_, err := s.docker("network", "create", network)
	s.must(err, "create the network "+network)
	s.cleanup = append(s.cleanup, func() { _, _ = s.docker("network", "rm", network) })
}

// box is a machine: a container that boots systemd.
type box struct {
	s     *sc
	name  string // the container
	label string // the machine in the transcript
	mac   bool   // this Mac, through sudo, in place of a container
}

type machineOptions struct {
	network  bool   // join the network of the scenario
	fake     bool   // copy the fake AEAT in
	testHook bool   // install the aeat built with the aeattesthook tag
	bin      string // install this aeat of the host instead
}

// machine starts a fresh container with its own TPM volume and waits for
// systemd. label "" names the container after the scenario only.
func (s *sc) machine(label string, o machineOptions) *box {
	if hostMac {
		return s.hostMachine(o)
	}
	name := prefix + s.name
	host := s.name
	if label != "" {
		name += "-" + label
		host = label
	}
	volume := prefix + "tpm-" + strings.TrimPrefix(name, prefix)
	_, _ = s.docker("rm", "--force", name)
	_, _ = s.docker("volume", "rm", volume)
	_, err := s.docker("volume", "create", volume)
	s.must(err, "create the volume "+volume)
	s.cleanup = append(s.cleanup, func() { _, _ = s.docker("volume", "rm", volume) })
	args := []string{"run", "--detach", "--name", name, "--hostname", host,
		"--privileged", "--cgroupns=private", "--tmpfs", "/run", "--tmpfs", "/tmp",
		"--env", "container=docker", "--env", "SYSTEMD_TPM2_DEVICE=swtpm:path=/run/swtpm/sock",
		// No update check: a scenario never calls GitHub. The update scenarios
		// run aeat with the check on, against the fake release server.
		"--env", update.EnvNoCheck + "=1",
		"--volume", volume + ":" + swtpmState}
	if o.network {
		args = append(args, "--network", network)
	}
	_, err = s.docker(append(args, image)...)
	s.must(err, "start "+name)
	s.cleanup = append(s.cleanup, func() { _, _ = s.docker("rm", "--force", name) })
	b := &box{s: s, name: name, label: host}
	s.note("machine %s: container %s, TPM state in the volume %s", host, name, volume)
	b.boot()
	bin := s.bins.aeat
	if o.testHook {
		bin = s.bins.hook
		s.note("aeat is built with the tag %s: pre-production goes to the fake that %s names", testHookTag, aeat.HookFile)
	}
	if o.bin != "" {
		bin = o.bin
	}
	_, err = s.docker("cp", bin, name+":"+installer)
	s.must(err, "copy aeat")
	if o.fake {
		_, err = s.docker("cp", s.bins.fake, name+":"+fakeBinary)
		s.must(err, "copy aeat-fake")
	}
	return b
}

// boot waits until systemd finished its start.
func (b *box) boot() {
	deadline := time.Now().Add(bootTimeout)
	for {
		out, _ := b.quiet("systemctl", "is-system-running", "--wait")
		state := strings.TrimSpace(out)
		if state == "running" || state == "degraded" {
			if state == "degraded" {
				failed, _ := b.quiet("systemctl", "--failed", "--no-legend", "--plain")
				b.s.note("systemd is degraded: %s", strings.TrimSpace(failed))
			}
			active, _ := b.quiet("systemctl", "is-active", swtpmUnit)
			b.s.check(strings.TrimSpace(active) == "active", "systemd runs as PID 1 and swtpm.service is active")
			return
		}
		if time.Now().After(deadline) {
			b.s.fatal("systemd did not start in %s: %q", bootTimeout, state)
		}
		time.Sleep(waitStep)
	}
}

// restart is a simulated reboot: systemd stops, the container starts
// again with the same disk and TPM volume, and fresh /run and /tmp.
func (b *box) restart() {
	b.s.note("simulated reboot: docker restart %s", b.name)
	_, err := b.s.docker("restart", "--time", stopTimeout, b.name)
	b.s.must(err, "restart")
	b.boot()
}

// result of a command in a container.
type result struct {
	stdout, stderr string
	code           int
	resp           *proto.Response
}

// quiet runs a command as root without writing it to the transcript.
func (b *box) quiet(args ...string) (string, error) {
	if b.mac {
		return b.host(args...)
	}
	return b.s.docker(append([]string{"exec", b.name}, args...)...)
}

// as runs a command as user and writes it to the transcript.
func (b *box) as(user string, args ...string) result {
	ctx, cancel := context.WithTimeout(b.s.ctx, commandTimeout)
	defer cancel()
	cmd := b.command(ctx, user, false, nil, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	start := time.Now()
	err := cmd.Run()
	took := time.Since(start)
	res := result{stdout: stdout.String(), stderr: stderr.String()}
	var ee *exec.ExitError
	switch {
	case errors.As(err, &ee):
		res.code = ee.ExitCode()
	case err != nil:
		b.s.fatal("run %s: %v", strings.Join(args, " "), err)
	}
	b.s.printf("%s@%s$ %s\n%s", user, b.label, quote(args), res.stdout)
	if res.stderr != "" {
		b.s.printf("[stderr]\n%s", res.stderr)
	}
	b.s.printf("[exit %d, %.1fs]\n", res.code, took.Seconds())
	for _, a := range args {
		if a == jsonFlag {
			res.resp = b.s.parse(res.stdout)
		}
	}
	return res
}

// sh runs a shell line as root.
func (b *box) sh(line string) result { return b.as(userRoot, "sh", "-c", line) }

// detach starts a shell line as user in the background and writes it to
// the transcript.
func (b *box) detach(user, line string) {
	var err error
	if b.mac {
		err = b.command(b.s.ctx, user, false, nil, "sh", "-c", "nohup "+line+" > /dev/null 2>&1 < /dev/null &").Run()
	} else {
		_, err = b.s.docker("exec", "--detach", "--user", user, b.name, "sh", "-c", line)
	}
	b.s.must(err, "start in the background: "+line)
	b.s.printf("%s@%s$ sh -c %s &   (in the background)\n", user, b.label, quote([]string{line}))
}

// aeat runs the installed aeat as user, in English.
func (b *box) aeat(user string, args ...string) result {
	return b.as(user, append([]string{b.aeatBin(), langFlag, lang}, args...)...)
}

// exists reports whether path exists, as root.
func (b *box) exists(path string) bool {
	_, err := b.quiet("test", "-e", path)
	return err == nil
}

// setup runs aeat setup as root in a pseudo terminal (script), and types
// each password when its prompt shows, after the echo is off. It checks
// that no typed password shows on the terminal.
func (b *box) setup(passwords []string, args ...string) result {
	return b.setupFrom(installer, passwords, args...)
}

// setupFrom is setup with the aeat binary at bin.
func (b *box) setupFrom(bin string, passwords []string, args ...string) result {
	line := quote(append([]string{bin, langFlag, lang, "setup"}, args...))
	ctx, cancel := context.WithTimeout(b.s.ctx, commandTimeout)
	defer cancel()
	cmd := b.command(ctx, userRoot, true, []string{lineUI}, b.pty(line)...)
	stdin, err := cmd.StdinPipe()
	b.s.must(err, "stdin of script")
	var out syncBuffer
	cmd.Stdout, cmd.Stderr = &out, &out
	start := time.Now()
	b.s.must(cmd.Start(), "start script")
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	// The harness types passwords in order, one at each secret prompt: the
	// .p12, a new password for each use and its repeat, or the current one.
	t := i18n.EN.S()
	prompts := []string{fmt.Sprintf(t.PasswordPrompt, filepath.Base(certPath)),
		t.NewPasswordPrompt, t.RepeatPasswordPrompt, t.CurrentPassword}
	// Without --certificates or --approval, setup asks about them: the
	// harness presses Enter, which keeps the defaults, No and permanent.
	questions := []string{t.CertificatesQuestion, t.ApprovalQuestion}
	answered := map[string]bool{}
	typed, runErr, finished := 0, error(nil), false
	for !finished {
		select {
		case runErr = <-done:
			finished = true
		case <-time.After(waitStep):
			text := out.String()
			asked := 0
			for _, p := range prompts {
				asked += strings.Count(text, p)
			}
			if typed < len(passwords) && asked > typed {
				time.Sleep(echoSettle)
				_, _ = io.WriteString(stdin, passwords[typed]+"\n")
				typed++
			}
			for _, q := range questions {
				if !answered[q] && strings.Contains(text, q) {
					time.Sleep(echoSettle)
					_, _ = io.WriteString(stdin, "\n")
					answered[q] = true
				}
			}
			if b.ptyDone(text) {
				_ = stdin.Close()
			}
		}
	}
	text, code := b.ptyExit(strings.ReplaceAll(out.String(), "\r\n", "\n"), runErr)
	res := result{stdout: text, code: code}
	b.s.printf("root@%s$ %s   (in a pseudo terminal; the harness types the password)\n%s[exit %d, %.1fs]\n",
		b.label, line, text, res.code, time.Since(start).Seconds())
	for _, pw := range passwords[:typed] {
		b.s.check(!strings.Contains(text, pw), "the password typed at the prompt does not show on the terminal")
	}
	return res
}

// startFake starts the fake AEAT on the loopback of the machine, with a
// test PKI made now, and returns its manifest.
func (b *box) startFake() fakeaeat.Manifest {
	b.s.note("the fake AEAT starts on the loopback of %s, with a test PKI made now", b.label)
	b.s.must(b.background(fakeUnit, fakeLog, fakeBinary, "--dir", fakeDir), "start the fake AEAT")
	deadline := time.Now().Add(fakeTimeout)
	for {
		out, err := b.quiet("cat", filepath.Join(fakeDir, fakeaeat.ManifestFile))
		var m fakeaeat.Manifest
		if err == nil && json.Unmarshal([]byte(out), &m) == nil && m.ServiceURL != "" {
			b.s.printf("fake AEAT: services %s, control %s\n", m.ServiceURL, m.ControlURL)
			return m
		}
		if time.Now().After(deadline) {
			b.s.fatal("the fake AEAT wrote no manifest in %s", fakeTimeout)
		}
		time.Sleep(waitStep)
	}
}

// standInForPreproduction makes the fake AEAT stand in for pre-production,
// which has no [dev] now: the fake loads its default data moved to today,
// and aeat.HookFile names it. The transcript shows neither, as they hold
// NIFs and a CA.
func (b *box) standInForPreproduction(m fakeaeat.Manifest) {
	sc, err := json.Marshal(fakeaeat.Default().MovedTo(time.Now()))
	b.s.must(err, "encode the scenario")
	_, err = b.quiet("curl", "--silent", "--show-error", "--fail", "--data", string(sc), m.ControlURL+"/scenario")
	b.s.must(err, "load the scenario moved to today")
	ca, err := b.quiet("cat", m.CA)
	b.s.must(err, "read the CA of the fake")
	hook, err := json.Marshal(aeat.Hook{Endpoint: m.ServiceURL, CAPEM: ca})
	b.s.must(err, "encode the hook")
	f, err := os.CreateTemp(b.s.bins.dir, "hook-")
	b.s.must(err, "write the hook")
	defer os.Remove(f.Name())
	_, err = f.Write(hook)
	b.s.must(errors.Join(err, f.Close()), "write the hook")
	_, err = b.s.docker("cp", f.Name(), b.name+":"+aeat.HookFile)
	b.s.must(err, "copy the hook")
	// The broker runs as a dynamic user. The hook holds no secret.
	_, err = b.quiet("chmod", "0644", aeat.HookFile)
	b.s.must(err, "chmod the hook")
	b.s.note("the fake AEAT holds its default data moved to today, and %s names it", aeat.HookFile)
}

// cert puts a .p12 of the fake test PKI where setup reads it.
func (b *box) cert(client string) {
	b.sh(fmt.Sprintf("cp %s/%s.p12 %s && ls -l %s", fakeDir, client, certPath, certPath))
}

// devFlags point setup at the fake AEAT.
func devFlags(m fakeaeat.Manifest) []string {
	return []string{"--dev-endpoint", m.ServiceURL, "--dev-ca", m.CA, "--dev-now", fakeaeat.Default().Now.Format(time.RFC3339)}
}

// password is the test password of every .p12 of the fake PKI.
const password = testpki.TestPassword

// fault makes the fake AEAT fail.
func (b *box) fault(m fakeaeat.Manifest, f fakeaeat.Fault) {
	data, err := json.Marshal(f)
	b.s.must(err, "fault")
	b.as(userRoot, "curl", "--silent", "--show-error", "--fail", "--data", string(data), m.ControlURL+"/faults")
}

// clearFaults makes the fake AEAT answer as usual again.
func (b *box) clearFaults(m fakeaeat.Manifest) {
	b.as(userRoot, "curl", "--silent", "--show-error", "--fail", "--request", "DELETE", m.ControlURL+"/faults")
}

// calls counts the calls the fake AEAT received, by operation, and clears
// its log. The log holds NIFs, so the transcript shows only the counts.
func (b *box) calls(m fakeaeat.Manifest) map[soap.Service]int {
	out, err := b.quiet("curl", "--silent", "--show-error", "--fail", m.ControlURL+"/calls")
	b.s.must(err, "read the calls of the fake AEAT")
	var calls []struct {
		Operation soap.Service `json:"operation"`
	}
	b.s.must(json.Unmarshal([]byte(out), &calls), "decode the calls")
	_, err = b.quiet("curl", "--silent", "--show-error", "--fail", "--request", "DELETE", m.ControlURL+"/calls")
	b.s.must(err, "clear the calls")
	n := map[soap.Service]int{}
	for _, c := range calls {
		n[c.Operation]++
	}
	b.s.printf("fake AEAT calls since the last look: %d Consulta, %d Acceso, %d ConsultaExt, %d receipt, %d VNifV2, %d Sede\n",
		n[soap.ServiceConsulta], n[soap.ServiceAcceso], n[soap.ServiceConsultaExt], n[soap.ServiceReceipt], n[soap.ServiceVNif],
		n[aeat.ServiceSede])
	return n
}

// journal shows the last lines of the broker's journal, after a failure.
func (b *box) journal() {
	if b.mac {
		b.macJournal()
		return
	}
	b.as(userRoot, "journalctl", "--no-pager", "--lines", journalLines, "--unit", "aeat-broker*")
}

// brokerPID is the main process of the broker, or "".
func (b *box) brokerPID() string {
	if b.mac {
		return b.macBrokerPID()
	}
	out, _ := b.quiet("systemctl", "show", "--property", "MainPID", "--value", "aeat-broker.service")
	pid := strings.TrimSpace(out)
	if pid == "0" {
		return ""
	}
	return pid
}

func (s *sc) parse(stdout string) *proto.Response {
	dec := json.NewDecoder(strings.NewReader(stdout))
	dec.DisallowUnknownFields()
	var r proto.Response
	if err := dec.Decode(&r); err != nil {
		s.check(false, "stdout is one JSON response: %v", err)
		return nil
	}
	if _, err := dec.Token(); err != io.EOF {
		s.check(false, "stdout is one JSON response: more after it")
		return nil
	}
	return &r
}

// ok checks that a command succeeded.
func (s *sc) ok(res result, what string) bool {
	good := res.code == proto.ExitOK && (res.resp == nil || res.resp.OK)
	return s.check(good, "%s: exit 0", what)
}

// failed checks that a command did not succeed.
func (s *sc) failed(res result, what string) bool {
	return s.check(res.code != proto.ExitOK, "%s: exit %d", what, res.code)
}

// refused checks the exit code of a refusal and, with --json, its code.
func (s *sc) refused(res result, code, what string) *proto.Error {
	exit := proto.ExitCode(code)
	if res.resp == nil {
		s.check(res.code == exit, "%s: exit %d (%s)", what, exit, code)
		return &proto.Error{}
	}
	got := ""
	if res.resp.Error != nil {
		got = res.resp.Error.Code
	}
	s.check(res.code == exit && !res.resp.OK && got == code, "%s: exit %d, error.code %s", what, exit, code)
	if res.resp.Error == nil {
		return &proto.Error{}
	}
	return res.resp.Error
}

// decode decodes the result of a JSON response into v.
func (s *sc) decode(res result, v any) bool {
	if res.resp == nil || !res.resp.OK {
		return s.check(false, "a JSON result")
	}
	if err := json.Unmarshal(res.resp.Result, v); err != nil {
		return s.check(false, "decode the result: %v", err)
	}
	return true
}

// quote joins args as a shell line.
func quote(args []string) string {
	out := make([]string, len(args))
	for i, a := range args {
		if a == "" || strings.ContainsAny(a, " \t'\"$;&|<>*?(){}") {
			a = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
		}
		out[i] = a
	}
	return strings.Join(out, " ")
}

// syncBuffer is a buffer that the reader of a running command fills while
// the harness looks at it.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}
