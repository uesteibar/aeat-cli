// Command scenario runs the CLI scenarios. Each scenario starts a
// fresh development instance (the fake AEAT and a broker in development
// mode, as processes, like just up), runs the real aeat binary of this
// revision, and proves each refusal with the call log of the fake. The
// transcript goes to standard output and to
// .dev/scenarios/<time>-<rev>/transcript.md.
//
//	just scenario all
//	just scenario list mitm
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"os/user"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/uesteibar/aeat-cli/internal/client"
	"github.com/uesteibar/aeat-cli/internal/devinstance"
	"github.com/uesteibar/aeat-cli/internal/fakeaeat"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/soap"
	"github.com/uesteibar/aeat-cli/internal/update"
)

const (
	scenariosDir   = ".dev/scenarios"
	instancesDir   = ".dev/instances"
	transcriptFile = "transcript.md"
	timeLayout     = "20060102T150405Z"
	commandTimeout = time.Minute
	controlTimeout = 10 * time.Second
	callsWait      = 5 * time.Second
	pollInterval   = 50 * time.Millisecond
	shortRevision  = 7
	all            = "all"

	exitOK     = 0
	exitFailed = 1
	exitUsage  = 2
)

type scenario struct {
	name  string
	title string
	run   func(*sc)
}

// scenarios run in this order with all.
var scenarios = []scenario{
	{"list", "List items in the three states", scenarioList},
	{"show", "Show one item, and an unknown one", scenarioShow},
	{"download-communication", "Download a communication", scenarioDownloadCommunication},
	{"download-opened", "Download a notification that is already opened", scenarioDownloadOpened},
	{"download-not-opened", "Download of a notification that is not opened is refused with no Acceso", scenarioDownloadNotOpened},
	{"comparecer-off", "comparecer is refused while the switch is off, with no call to the AEAT", scenarioComparecerOff},
	{"comparecer-on", "comparecer opens a notification once; again is refused; the AEAT's 03 is explained", scenarioComparecerOn},
	{"check", "check reports new items once, and an expiring item once more", scenarioCheck},
	{"not-caller", "A local user that is not in the list of callers", scenarioNotCaller},
	{"remote-enrollment", "A remote caller over mutual TLS, approved through enrollment", scenarioRemoteEnrollment},
	{"remote-unknown-key", "A remote caller with a key that the broker does not know", scenarioRemoteUnknownKey},
	{"mitm", "A machine in the middle with another broker certificate makes the codes differ", scenarioMITM},
	{"rate-limit", "The rate limit of a caller", scenarioRateLimit},
	{"aeat-07", "The AEAT answers 07 to a Consulta", scenarioAEAT07},
	{"aeat-08", "The AEAT answers 08 to a Consulta, also the one before a download", scenarioAEAT08},
	{"cert-revoked", "The AEAT refuses the certificate with a 401 fault", scenarioCertRevoked},
	{"aeat-timeout", "The AEAT does not answer", scenarioAEATTimeout},
	{"no-broker", "No broker set up, and a broker that is down", scenarioNoBroker},
	{"isolation", "Two instances at the same time do not see each other", scenarioIsolation},
	{"declarations-list", "List the filings of a year (every model), of a period, of a model and of a model with none; no CSV in the output", scenarioDeclarationsList},
	{"declarations-census-name", "A census name that the AEAT does not accept, with the command that fixes it", scenarioDeclarationsCensusName},
	{"declarations-receipt", "Save receipts by number alone (this year, a past year, a number that does not start with its model); an unknown number is not found, with no GET", scenarioDeclarationsReceipt},
	{"nif-check", "NIF check: identified, similar with the census name, not identified", scenarioNIFCheck},
	{"nif-check-limits", "NIF check: the hourly limit, and the check turned off", scenarioNIFCheckLimits},
	{"preprod-runbook", "The sequence of the pre-production runbook, against a batch of 10 notifications and 10 communications", scenarioPreprodRunbook},
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	root, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, "scenario:", err)
		os.Exit(exitFailed)
	}
	os.Exit(run(ctx, root, os.Args[1:], os.Stdout, os.Stderr))
}

func run(ctx context.Context, root string, args []string, stdout, stderr io.Writer) int {
	selected, err := choose(args)
	if err != nil {
		fmt.Fprintln(stderr, "scenario:", err)
		return exitUsage
	}
	r, err := newRunner(ctx, root, stdout)
	if err != nil {
		fmt.Fprintln(stderr, "scenario:", err)
		return exitFailed
	}
	defer r.file.Close()
	r.header(len(selected))
	type outcome struct {
		name    string
		passed  bool
		seconds float64
		kept    []string
	}
	var outcomes []outcome
	for i, def := range selected {
		start := time.Now()
		passed, kept := r.scenario(i+1, def)
		outcomes = append(outcomes, outcome{def.name, passed, time.Since(start).Seconds(), kept})
		if ctx.Err() != nil {
			break
		}
	}
	failed := 0
	fmt.Fprint(r.out, "\n## Summary\n\n")
	for _, o := range outcomes {
		mark := "PASS"
		if !o.passed {
			mark, failed = "FAIL", failed+1
		}
		fmt.Fprintf(r.out, "- %s %s (%.1fs)\n", mark, o.name, o.seconds)
		for _, k := range o.kept {
			fmt.Fprintf(stderr, "scenario: %s: files kept in %s\n", o.name, k)
		}
	}
	fmt.Fprintf(r.out, "\n%d scenarios, %d passed, %d failed.\n", len(outcomes), len(outcomes)-failed, failed)
	rel, _ := filepath.Rel(root, r.file.Name())
	fmt.Fprintf(stderr, "scenario: transcript in %s\n", rel)
	if failed > 0 || len(outcomes) < len(selected) {
		return exitFailed
	}
	return exitOK
}

func choose(args []string) ([]scenario, error) {
	if len(args) == 0 {
		return nil, fmt.Errorf("name a scenario, or all: %s", names())
	}
	if len(args) == 1 && args[0] == all {
		return scenarios, nil
	}
	var out []scenario
	for _, a := range args {
		found := false
		for _, s := range scenarios {
			if s.name == a {
				out, found = append(out, s), true
			}
		}
		if !found {
			return nil, fmt.Errorf("no scenario %q; the scenarios are: %s", a, names())
		}
	}
	return out, nil
}

func names() string {
	var n []string
	for _, s := range scenarios {
		n = append(n, s.name)
	}
	return strings.Join(n, ", ")
}

// runner holds what every scenario shares: the binaries, a fresh home for
// the CLI, and the transcript.
type runner struct {
	ctx      context.Context
	root     string
	dir      string // the directory of this run
	home     string // HOME of every aeat process
	bin      devinstance.Binaries
	revision string
	dirty    bool
	user     string
	host     string
	file     *os.File
	out      io.Writer
}

func newRunner(ctx context.Context, root string, stdout io.Writer) (*runner, error) {
	rev, dirty, version := devinstance.Revision(root)
	short := rev
	if len(short) > shortRevision {
		short = short[:shortRevision]
	}
	dir := filepath.Join(root, scenariosDir, time.Now().UTC().Format(timeLayout)+"-"+short)
	home := filepath.Join(dir, "home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		return nil, err
	}
	bin, err := devinstance.Build(ctx, root, filepath.Join(dir, "bin"), version)
	if err != nil {
		return nil, err
	}
	me, err := user.Current()
	if err != nil {
		return nil, err
	}
	host, err := os.Hostname()
	if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, transcriptFile), os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	return &runner{
		ctx: ctx, root: root, dir: dir, home: home, bin: bin, revision: rev, dirty: dirty,
		user: me.Username, host: host, file: f, out: io.MultiWriter(stdout, f),
	}, nil
}

func (r *runner) header(n int) {
	state := "clean"
	if r.dirty {
		state = "with uncommitted changes"
	}
	fmt.Fprintf(r.out, `# Scenarios

Revision %s (%s), %d scenarios. Each scenario starts a fresh instance: the
fake AEAT and a broker in development mode, each a process of its own.
`+"`aeat`"+` is the real binary of this revision. Lines that start with `+"`#`"+` are
the harness: what it did, what the fake AEAT logged, and the checks.

Placeholders: $INSTANCE is the instance directory, $TMP the directory of the
scenario, $HOME the fresh home of the CLI, $USER and $HOST the local user and
host names. The tools mask every NIF.
`, r.revision, state, n)
}

type abort struct{}

// sc is one running scenario.
type sc struct {
	*runner
	n         int
	tmp       string
	instances []*instance
	closers   []func()
	failures  int
	redact    []string // old, new pairs, longest first
}

type instance struct {
	*devinstance.Manifest
	label string
	local caller
}

// caller is the configuration directory of a CLI user.
type caller struct {
	label string
	dir   string
}

type result struct {
	stdout string
	stderr string
	code   int
	resp   *proto.Response // set when the command had --json
}

// scenario runs one scenario and cleans up after it. It returns whether it
// passed, and the directories it kept because it failed.
func (r *runner) scenario(n int, def scenario) (passed bool, kept []string) {
	s := &sc{runner: r, n: n, tmp: filepath.Join(r.dir, def.name)}
	if err := os.MkdirAll(s.tmp, 0o700); err != nil {
		fmt.Fprintf(r.out, "\n## %s\n\n# ✗ FAILED: %v\n", def.name, err)
		return false, nil
	}
	s.addRedaction(r.root, "$REPO")
	s.addRedaction(r.home, "$HOME")
	s.addRedaction(s.tmp, "$TMP")
	fmt.Fprintf(r.out, "\n## %s\n\n%s.\n\n```console\n", def.name, def.title)
	func() {
		defer func() {
			if p := recover(); p != nil {
				if _, ok := p.(abort); !ok {
					panic(p)
				}
			}
		}()
		def.run(s)
	}()
	fmt.Fprint(r.out, "```\n")
	for i := len(s.closers) - 1; i >= 0; i-- {
		s.closers[i]()
	}
	passed = s.failures == 0
	for _, in := range s.instances {
		if err := devinstance.Down(in.Manifest); err != nil {
			fmt.Fprintf(r.out, "\n# ✗ FAILED: take %s down: %v\n", in.label, err)
			passed = false
		}
	}
	if !passed {
		for _, in := range s.instances {
			kept = append(kept, in.Dir)
		}
		return false, append(kept, s.tmp)
	}
	for _, in := range s.instances {
		_ = os.RemoveAll(in.Dir)
	}
	return true, nil
}

func (s *sc) addRedaction(old, label string) {
	if old == "" {
		return
	}
	s.redact = append(s.redact, old, label)
	pairs := make([][2]string, 0, len(s.redact)/2)
	for i := 0; i < len(s.redact); i += 2 {
		pairs = append(pairs, [2]string{s.redact[i], s.redact[i+1]})
	}
	sort.SliceStable(pairs, func(i, j int) bool { return len(pairs[i][0]) > len(pairs[j][0]) })
	s.redact = s.redact[:0]
	for _, p := range pairs {
		s.redact = append(s.redact, p[0], p[1])
	}
}

var wordCache = map[string]*regexp.Regexp{}

// clean replaces paths, the user name and the host name with their
// placeholders.
func (s *sc) clean(text string) string {
	text = strings.NewReplacer(s.redact...).Replace(text)
	for name, label := range map[string]string{s.host: "$HOST", s.user: "$USER"} {
		re, ok := wordCache[name]
		if !ok {
			re = regexp.MustCompile(`\b` + regexp.QuoteMeta(name) + `\b`)
			wordCache[name] = re
		}
		text = re.ReplaceAllLiteralString(text, label)
	}
	return text
}

func (s *sc) printf(format string, args ...any) {
	fmt.Fprint(s.out, s.clean(fmt.Sprintf(format, args...)))
}

// note writes a line of the harness.
func (s *sc) note(format string, args ...any) {
	s.printf("# "+format+"\n", args...)
}

// check records a check. It returns ok.
func (s *sc) check(ok bool, format string, args ...any) bool {
	if ok {
		s.note("✓ "+format, args...)
	} else {
		s.failures++
		s.note("✗ FAILED: "+format, args...)
	}
	return ok
}

// fatal records a failure and ends the scenario.
func (s *sc) fatal(format string, args ...any) {
	s.check(false, format, args...)
	panic(abort{})
}

// up starts an instance. identity is a client of the fake test PKI; empty
// means the default.
func (s *sc) up(settings devinstance.Settings, identity string) *instance {
	letter := string(rune('a' + len(s.instances)))
	b := make([]byte, 2)
	if _, err := rand.Read(b); err != nil {
		s.fatal("random id: %v", err)
	}
	id := fmt.Sprintf("s%02d%s-%s", s.n, letter, hex.EncodeToString(b))
	d := devinstance.Dir(filepath.Join(s.root, instancesDir, id))
	m, err := devinstance.Up(s.ctx, devinstance.Options{
		Dir: d, ID: id, Bin: s.bin, Identity: identity, Settings: settings, Revision: s.revision, Dirty: s.dirty,
	})
	if err != nil {
		s.fatal("start instance %s: %v", d, err)
	}
	label := "$INSTANCE"
	if len(s.instances) > 0 {
		label += "_" + strings.ToUpper(letter)
	}
	in := &instance{Manifest: m, label: label, local: caller{label: "local", dir: m.ClientDir}}
	if len(s.instances) > 0 {
		in.local.label += "-" + letter
	}
	s.instances = append(s.instances, in)
	s.addRedaction(m.Dir, label)
	desc := fmt.Sprintf("comparecer %s, identity %s", m.Comparecer, m.Identity)
	if settings.Rate > 0 {
		desc += fmt.Sprintf(", %d requests per minute", settings.Rate)
	}
	if settings.AEATTimeout > 0 {
		desc += fmt.Sprintf(", AEAT timeout %s", settings.AEATTimeout)
	}
	if settings.Callers != nil {
		desc += fmt.Sprintf(", local callers %v", settings.Callers)
	}
	if m.Network != "" {
		desc += ", network " + m.Network
	}
	s.note("instance %s: fake AEAT PID %d, broker PID %d (%s)", label, m.Fake.PID, m.Broker.PID, desc)
	return in
}

// remote is a CLI user with its own configuration directory.
func (s *sc) remote(name string) caller {
	return caller{label: name, dir: filepath.Join(s.tmp, name)}
}

// aeat runs the real CLI as c and writes the command and its output.
func (s *sc) aeat(c caller, args ...string) result {
	ctx, cancel := context.WithTimeout(s.ctx, commandTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, s.bin.Aeat, args...)
	// No update check: a scenario never calls GitHub.
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + s.home, client.EnvConfigDir + "=" + c.dir,
		update.EnvNoCheck + "=1"}
	cmd.Dir = s.tmp
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	res := result{stdout: stdout.String(), stderr: stderr.String()}
	var ee *exec.ExitError
	switch {
	case errors.As(err, &ee):
		res.code = ee.ExitCode()
	case err != nil:
		s.fatal("run aeat %s: %v", strings.Join(args, " "), err)
	}
	s.printf("%s$ aeat %s\n", c.label, quote(args))
	s.printf("%s", res.stdout)
	if res.stderr != "" {
		s.printf("[stderr]\n%s", res.stderr)
	}
	s.printf("[exit %d]\n", res.code)
	for _, a := range args {
		if a == "--json" {
			res.resp = s.parse(res.stdout)
		}
	}
	return res
}

func quote(args []string) string {
	out := make([]string, len(args))
	for i, a := range args {
		if a == "" || strings.ContainsAny(a, " \t'\"$") {
			a = fmt.Sprintf("%q", a)
		}
		out[i] = a
	}
	return strings.Join(out, " ")
}

// parse checks that stdout is one JSON response and nothing else.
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
func (s *sc) ok(res result) {
	good := res.code == proto.ExitOK && (res.resp == nil || res.resp.OK)
	s.check(good, "exit 0")
}

// refused checks the exit code of a refusal and, with --json, its code. It
// returns the error of the JSON response.
func (s *sc) refused(res result, code string) *proto.Error {
	exit := proto.ExitCode(code)
	if res.resp == nil {
		s.check(res.code == exit, "exit %d (%s)", exit, code)
		return &proto.Error{}
	}
	got := ""
	if res.resp.Error != nil {
		got = res.resp.Error.Code
	}
	s.check(res.code == exit && !res.resp.OK && got == code, "exit %d, error.code %s", exit, code)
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

// call is the part of an entry of the call log of the fake that the
// transcript shows: never the NIFs.
type call struct {
	Operation  soap.Service `json:"operation"`
	Identifier string       `json:"identifier"`
	Result     string       `json:"result"`
}

func (c call) String() string {
	if c.Identifier != "" {
		return string(c.Operation) + " " + c.Identifier + " → " + c.Result
	}
	return string(c.Operation) + " → " + c.Result
}

func count(calls []call, op soap.Service) int {
	n := 0
	for _, c := range calls {
		if c.Operation == op {
			n++
		}
	}
	return n
}

var httpClient = &http.Client{Timeout: controlTimeout}

func (s *sc) control(in *instance, method, path string, body any) []byte {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			s.fatal("encode: %v", err)
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(s.ctx, method, in.FakeControl+path, rd)
	if err != nil {
		s.fatal("control: %v", err)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		s.fatal("control %s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		s.fatal("control %s %s: %v", method, path, err)
	}
	if resp.StatusCode >= http.StatusMultipleChoices {
		s.fatal("control %s %s: %s: %s", method, path, resp.Status, strings.TrimSpace(string(data)))
	}
	return data
}

func (s *sc) readCalls(in *instance) []call {
	var calls []call
	if err := json.Unmarshal(s.control(in, http.MethodGet, "/calls", nil), &calls); err != nil {
		s.fatal("calls: %v", err)
	}
	return calls
}

// calls writes the calls of the fake since the last time and clears its
// log. It waits up to callsWait for at least min calls: a call that times
// out is logged when the broker closes its connection.
func (s *sc) calls(in *instance, min int) []call {
	calls := s.readCalls(in)
	for deadline := time.Now().Add(callsWait); len(calls) < min && time.Now().Before(deadline); {
		time.Sleep(pollInterval)
		calls = s.readCalls(in)
	}
	s.control(in, http.MethodDelete, "/calls", nil)
	if len(calls) == 0 {
		s.note("fake AEAT of %s: no calls", in.label)
		return nil
	}
	parts := make([]string, len(calls))
	for i, c := range calls {
		parts[i] = c.String()
	}
	s.note("fake AEAT of %s: %s", in.label, strings.Join(parts, "; "))
	return calls
}

// fault makes the next calls of the fake fail.
func (s *sc) fault(in *instance, f fakeaeat.Fault, why string) {
	s.control(in, http.MethodPost, "/faults", f)
	s.note("fake AEAT: %s", why)
}

// pending lists the enrollment requests through the admin socket.
func (s *sc) pending(in *instance) []proto.PendingRequest {
	p, perr := client.Pending(s.ctx, in.AdminSocket)
	if perr != nil {
		s.fatal("admin: pending requests: %v", perr)
	}
	if len(p.Requests) == 0 {
		s.note("admin: no pending requests")
	}
	for _, r := range p.Requests {
		s.note("admin: pending request %s from %s/%s, key %s", r.Code, r.Host, r.User, r.Fingerprint)
	}
	return p.Requests
}

// approve approves a request through the admin socket, as
// sudo aeat callers approve CODE will.
func (s *sc) approve(in *instance, code string) *proto.Error {
	r, perr := client.Approve(s.ctx, client.Approval{AdminSocket: in.AdminSocket, ConfigPath: in.Config}, code)
	if perr != nil {
		s.note("admin: approve %s → %s: %s", code, perr.Code, perr.Message)
		return perr
	}
	s.note("admin: approve %s → %s/%s is a caller now", code, r.Host, r.User)
	return nil
}

// connect starts an enrollment and returns what the CLI computed.
func (s *sc) connect(c caller, address string) client.ConnectStatus {
	res := s.aeat(c, "connect", address, "--no-wait", "--json")
	s.ok(res)
	var st client.ConnectStatus
	s.decode(res, &st)
	return st
}

// enroll runs the whole enrollment of c with the instance, and returns the
// status of the approved caller.
func (s *sc) enroll(in *instance, c caller) client.ConnectStatus {
	s.ok(s.aeat(c, "connect", in.Network, "--no-wait"))
	st := s.connect(c, in.Network)
	p := s.pending(in)
	s.check(len(p) == 1 && p[0].Code == st.Code && p[0].Fingerprint == st.CallerFingerprint,
		"the broker computed the same code, %s, for the same key", st.Code)
	if perr := s.approve(in, st.Code); perr != nil {
		s.fatal("approval")
	}
	s.ok(s.aeat(c, "connect", in.Network))
	res := s.aeat(c, "connect", in.Network, "--json")
	s.ok(res)
	var done client.ConnectStatus
	s.decode(res, &done)
	s.check(done.State == proto.EnrollApproved && done.Name != "" &&
		done.CallerFingerprint == st.CallerFingerprint && done.Fingerprint == st.Fingerprint,
		"approved as %s, with the same keys", done.Name)
	return done
}

func (s *sc) wantFiles(dir string, names ...string) {
	for _, n := range names {
		info, err := os.Stat(filepath.Join(dir, n))
		if !s.check(err == nil, "%s written", n) {
			continue
		}
		s.check(info.Mode().Perm() == 0o600, "%s has mode 0600 (%d bytes)", n, info.Size())
	}
}

func (s *sc) wantNoFiles(dir string) {
	entries, _ := os.ReadDir(dir)
	s.check(len(entries) == 0, "no file written in %s", dir)
}

func (s *sc) outDir(name string) string {
	d := filepath.Join(s.tmp, name)
	if err := os.MkdirAll(d, 0o700); err != nil {
		s.fatal("mkdir: %v", err)
	}
	return d
}
