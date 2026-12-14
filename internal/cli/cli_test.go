package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/uesteibar/aeat-cli/internal/cli"
	"github.com/uesteibar/aeat-cli/internal/client"
	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/deadline"
	"github.com/uesteibar/aeat-cli/internal/devinstance"
	"github.com/uesteibar/aeat-cli/internal/fakeaeat"
	"github.com/uesteibar/aeat-cli/internal/i18n"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/setup"
	"github.com/uesteibar/aeat-cli/internal/soap"
	"github.com/uesteibar/aeat-cli/internal/update"
)

const (
	pendingN   = "0000000000001" // pending notification, last day 9 Dec 2026
	rejectedN  = "0000000000002" // notification past its period
	accessedN  = "0000000000003" // opened notification
	pendingC   = "0000000000004" // communication
	fullNIF    = "00000001R"
	maskedNIF  = "•••••001R"
	testVer    = "test"
	cliTimeout = 30 * time.Second
)

var kits sync.Map // time.Duration (age) -> *fakeaeat.Kit

var kitDirs []string

func kitAged(t *testing.T, age time.Duration) *fakeaeat.Kit {
	t.Helper()
	if k, ok := kits.Load(age); ok {
		return k.(*fakeaeat.Kit)
	}
	dir, err := os.MkdirTemp("", "cli-kit")
	if err != nil {
		t.Fatal(err)
	}
	kitDirs = append(kitDirs, dir)
	k, err := fakeaeat.NewKit(dir, time.Now().Add(-age))
	if err != nil {
		t.Fatal(err)
	}
	kits.Store(age, k)
	return k
}

func TestMain(m *testing.M) {
	code := m.Run()
	for _, d := range kitDirs {
		os.RemoveAll(d)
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

func startWith(t *testing.T, kit *fakeaeat.Kit, s devinstance.Settings) *devinstance.Local {
	t.Helper()
	l, err := devinstance.StartLocal(shortDir(t), kit, fakeaeat.ClientRSA, s)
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

func start(t *testing.T, s devinstance.Settings) *devinstance.Local {
	return startWith(t, kitAged(t, 0), s)
}

type result struct {
	code     int
	out, err string
}

// caller runs the CLI as one user, with its own environment.
type caller struct {
	t    *testing.T
	env  map[string]string
	now  func() time.Time // nil: the clock of the fake AEAT
	root bool             // the user that runs aeat can become root
	os   string           // empty: the system of the test run
	// session explains a socket that refuses; nil: this machine.
	session *client.Session
	// tty is the terminal; nil: none.
	tty func() (*os.File, error)
	// update answers the update check; nil: no check.
	update func(ctx context.Context, network bool) update.Result
	// hostname is the name of this machine; nil: os.Hostname.
	hostname func() (string, error)
	// styled writes the text for people as a terminal gets it.
	styled bool
}

func callerOf(t *testing.T, configDir string) *caller {
	return &caller{t: t, env: map[string]string{client.EnvConfigDir: configDir, "HOME": shortDir(t)}}
}

func (c *caller) with(k, v string) *caller {
	env := map[string]string{}
	for key, val := range c.env {
		env[key] = val
	}
	env[k] = v
	return &caller{t: c.t, env: env, now: c.now, root: c.root, update: c.update}
}

func (c *caller) run(args ...string) result {
	c.t.Helper()
	var out, errOut bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), cliTimeout)
	defer cancel()
	now := c.now
	if now == nil {
		now = func() time.Time { return fakeaeat.Default().Now }
	}
	tty := c.tty
	if tty == nil {
		tty = noTerminal
	}
	var styled func() bool
	if c.styled {
		styled = func() bool { return true }
	}
	var admin func() setup.Deps
	if c.os != "" {
		admin = func() setup.Deps { return setup.Deps{OS: c.os} }
	}
	code := cli.Run(ctx, cli.Env{
		Args:          args,
		Admin:         admin,
		Getenv:        func(k string) string { return c.env[k] },
		Stdout:        &out,
		Stderr:        &errOut,
		Version:       testVer,
		SystemSocket:  filepath.Join(c.t.TempDir(), "no-broker.sock"),
		Now:           now,
		CanBecomeRoot: func(context.Context, string) bool { return c.root },
		Session:       c.session,
		TTY:           tty,
		Update:        c.update,
		Hostname:      c.hostname,
		Styled:        styled,
	})
	return result{code, out.String(), errOut.String()}
}

func (r result) response(t *testing.T) proto.Response {
	t.Helper()
	var resp proto.Response
	dec := json.NewDecoder(strings.NewReader(r.out))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&resp); err != nil {
		t.Fatalf("stdout is not one response: %v\n%s", err, r.out)
	}
	if dec.More() {
		t.Fatalf("more than one JSON value on stdout:\n%s", r.out)
	}
	return resp
}

func decodeResult[T any](t *testing.T, resp proto.Response) T {
	t.Helper()
	var v T
	dec := json.NewDecoder(bytes.NewReader(resp.Result))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("result: %v\n%s", err, resp.Result)
	}
	return v
}

func wantExit(t *testing.T, r result, code int) {
	t.Helper()
	if r.code != code {
		t.Fatalf("exit %d, want %d\nstdout:\n%s\nstderr:\n%s", r.code, code, r.out, r.err)
	}
}

func lineWith(s, sub string) string {
	for _, l := range strings.Split(s, "\n") {
		if strings.Contains(l, sub) {
			return l
		}
	}
	return ""
}

func accesoCalls(l *devinstance.Local) int {
	n := 0
	for _, c := range l.Fake.Calls() {
		if c.Operation == soap.ServiceAcceso {
			n++
		}
	}
	return n
}

func me(t *testing.T) string {
	t.Helper()
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	return u.Username
}

// A broker set up for the AEAT test environment says so on status, and
// in the environment of the JSON. The test target sends its calls to the
// fake.
func TestPreproductionIsMarked(t *testing.T) {
	l := start(t, devinstance.Settings{Preproduction: true})
	c := callerOf(t, l.Dir.Client())
	for _, tc := range []struct{ lang, marker string }{
		{"es", "preproducción (pruebas de la AEAT)"},
		{"en", "pre-production (AEAT tests)"},
	} {
		r := c.run("--lang", tc.lang, "status")
		wantExit(t, r, proto.ExitOK)
		if first, _, _ := strings.Cut(r.out, "\n"); !strings.Contains(first, tc.marker) {
			t.Errorf("%s: the first line is %q\n%s", tc.lang, first, r.out)
		}
	}
	r := c.run("notifications", "list", "--json")
	wantExit(t, r, proto.ExitOK)
	res := decodeResult[proto.ListResult](t, r.response(t))
	if res.Environment != "preproduction" || len(res.Items) == 0 {
		t.Fatalf("list: %+v", res)
	}
	if len(l.Fake.Calls()) == 0 {
		t.Fatal("the fake AEAT got no call")
	}
}

func TestListShowsTheDeadlineOfEachNotification(t *testing.T) {
	l := start(t, devinstance.Settings{})
	c := callerOf(t, l.Dir.Client())
	cases := []struct {
		lang  string
		first string
		rows  map[string][]string
	}{
		{"es", "5 elementos · ", map[string][]string{
			pendingN:  {"notificación", "pendiente", "29 nov", "9 dic · 8 días", "Requerimiento de prueba"},
			rejectedN: {"rechazada", "26 nov · vencido"},
			accessedN: {"abierta"},
			pendingC:  {"comunicación", "pendiente"},
		}},
		{"en", "5 items · ", map[string][]string{
			pendingN:  {"notification", "pending", "29 Nov", "9 Dec · 8 days", "Requerimiento de prueba"},
			rejectedN: {"rejected", "26 Nov · passed"},
			accessedN: {"opened"},
			pendingC:  {"communication", "pending"},
		}},
	}
	for _, tc := range cases {
		t.Run(tc.lang, func(t *testing.T) {
			r := c.run("notifications", "list", "--lang", tc.lang)
			wantExit(t, r, 0)
			if !strings.HasPrefix(r.out, tc.first) {
				t.Fatalf("first line: %q", r.out)
			}
			for id, parts := range tc.rows {
				row := lineWith(r.out, id)
				for _, p := range parts {
					if !strings.Contains(row, p) {
						t.Errorf("row %s %q has no %q", id, row, p)
					}
				}
			}
			if strings.Contains(r.out, fullNIF) {
				t.Fatalf("full NIF in the output:\n%s", r.out)
			}
		})
	}
}

// A subject comes from the AEAT as it is. Control characters in it would
// drive the terminal of the user: move the cursor, hide or rewrite a row.
// A character that changes the direction of the text would show the row
// in another order than it has.
func TestTextForPeopleKeepsNoControlCharacterOfTheAEAT(t *testing.T) {
	const (
		csi     = "\u009b"             // the one-character form of ESC [
		rlo     = string(rune(0x202e)) // right-to-left override
		subject = "Aviso" + csi + "2J " + rlo + "falso"
	)
	l := start(t, devinstance.Settings{})
	c := callerOf(t, l.Dir.Client())
	sc := fakeaeat.Default()
	for i := range sc.Items {
		if sc.Items[i].ID == pendingN {
			sc.Items[i].Subject = subject
		}
	}
	if err := l.Fake.LoadScenario(sc); err != nil {
		t.Fatal(err)
	}

	r := c.run("notifications", "list", "--lang", "en")
	wantExit(t, r, 0)
	row := lineWith(r.out, pendingN)
	if strings.Contains(r.out, csi) || strings.Contains(r.out, rlo) || !strings.Contains(row, "Aviso2J falso") {
		t.Fatalf("row %q", row)
	}

	// An agent gets the text as the AEAT sent it: JSON escapes it.
	res := decodeResult[proto.ListResult](t, c.run("notifications", "list", "--json").response(t))
	i := slices.IndexFunc(res.Items, func(it proto.Item) bool { return it.ID == pendingN })
	if i < 0 || res.Items[i].Subject != subject {
		t.Fatalf("items in JSON: %+v", res.Items)
	}
}

func TestListJSONIsTheContract(t *testing.T) {
	l := start(t, devinstance.Settings{})
	r := callerOf(t, l.Dir.Client()).run("notifications", "list", "--pending", "--json")
	wantExit(t, r, 0)
	if r.err != "" {
		t.Fatalf("stderr: %q", r.err)
	}
	resp := r.response(t)
	if !resp.OK || resp.V != proto.Version {
		t.Fatalf("response %+v", resp)
	}
	list := decodeResult[proto.ListResult](t, resp)
	var found bool
	for _, it := range list.Items {
		if it.State == proto.StateAccessed {
			t.Errorf("--pending gave an opened item %s", it.ID)
		}
		if it.ID != pendingN {
			continue
		}
		found = true
		if it.Deadline == nil || it.Deadline.LastDay != "2026-12-09" || it.Deadline.DaysLeft != 8 {
			t.Errorf("deadline %+v", it.Deadline)
		}
		if it.Holder != maskedNIF {
			t.Errorf("holder %q", it.Holder)
		}
	}
	if !found {
		t.Fatalf("no %s in %+v", pendingN, list.Items)
	}
	if strings.Contains(r.out, fullNIF) {
		t.Fatal("full NIF in the JSON")
	}
}

func TestEmptyStates(t *testing.T) {
	l := start(t, devinstance.Settings{})
	c := callerOf(t, l.Dir.Client())

	r := c.run("notifications", "list", "--from", "2026-01-01", "--to", "2026-02-01", "--lang", "en")
	wantExit(t, r, 0)
	if r.out != "No notifications · 1 Jan – 1 Feb 2026\n" {
		t.Fatalf("explicit range: %q", r.out)
	}

	sc := fakeaeat.Default()
	sc.Items = nil
	if err := l.Fake.LoadScenario(sc); err != nil {
		t.Fatal(err)
	}
	window := decodeResult[proto.ListResult](t, c.run("notifications", "list", "--json").response(t))
	from, err := time.Parse(time.DateOnly, window.From)
	if err != nil {
		t.Fatal(err)
	}
	further := from.AddDate(0, 0, -90).Format(time.DateOnly)

	r = c.run("notifications", "list", "--lang", "en")
	wantExit(t, r, 0)
	head, hint, _ := strings.Cut(r.out, "\n")
	if !strings.HasPrefix(head, "No notifications · ") || hint != "→ aeat notifications list --from "+further+"\n" {
		t.Fatalf("empty list: %q", r.out)
	}
	for lang, want := range map[string]string{"en": "Nothing pending · ", "es": "Nada pendiente · "} {
		r = c.run("notifications", "list", "--pending", "--lang", lang)
		wantExit(t, r, 0)
		if !strings.HasPrefix(r.out, want) || strings.Count(r.out, "\n") != 1 {
			t.Errorf("%s: %q", lang, r.out)
		}
	}
}

// The text of a command spends one request of the caller's rate limit, as
// its JSON does: a caller allowed N a minute can show N notifications.
func TestShowSpendsOneRequest(t *testing.T) {
	const rate = 2
	l := start(t, devinstance.Settings{Rate: rate, Comparecer: config.ComparecerOn})
	c := callerOf(t, l.Dir.Client())
	for i := 0; i < rate; i++ {
		wantExit(t, c.run("notifications", "show", pendingN, "--lang", "en"), 0)
	}
}

func TestDownloadOfANotificationNotOpened(t *testing.T) {
	off := start(t, devinstance.Settings{})
	on := start(t, devinstance.Settings{Comparecer: config.ComparecerOn})
	cases := []struct {
		name string
		l    *devinstance.Local
		lang string
		id   string
		want string
	}{
		{"switch off", off, "en", pendingN, "✗ This notification is not opened yet, and comparecer is off on this broker.\n" +
			"→ sudo aeat config set notifications.comparecer on\n"},
		{"switch on", on, "en", pendingN, "✗ This notification is not opened yet.\n" +
			"→ aeat notifications comparecer " + pendingN + "\n"},
		{"rejected", on, "en", rejectedN, "✗ This notification is not opened yet.\n" +
			"→ aeat notifications comparecer " + rejectedN + "\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := t.TempDir()
			r := callerOf(t, tc.l.Dir.Client()).run("notifications", "download", tc.id, "--out", out, "--lang", tc.lang)
			wantExit(t, r, proto.ExitDenied)
			if r.err != tc.want || r.out != "" {
				t.Fatalf("stderr:\n%q\nwant\n%q\nstdout %q", r.err, tc.want, r.out)
			}
			if n := accesoCalls(tc.l); n != 0 {
				t.Fatalf("%d Acceso calls", n)
			}
			if files, _ := os.ReadDir(out); len(files) != 0 {
				t.Fatalf("files written: %v", files)
			}
		})
	}

	r := callerOf(t, off.Dir.Client()).run("notifications", "download", pendingN, "--json", "--lang", "en")
	wantExit(t, r, proto.ExitDenied)
	resp := r.response(t)
	e := resp.Error
	if resp.OK || e == nil || e.Code != proto.CodeNotOpened || e.ID != pendingN || e.Comparecer != config.ComparecerOff {
		t.Fatalf("JSON error %+v", e)
	}
	if want := "This notification is not opened yet.\nOpening it needs comparecer"; !strings.HasPrefix(e.Message, want) {
		t.Fatalf("message %q", e.Message)
	}
}

func TestComparecerOffMakesNoCall(t *testing.T) {
	l := start(t, devinstance.Settings{})
	c := callerOf(t, l.Dir.Client())
	for lang, want := range map[string]string{
		"en": "✗ comparecer is off on this broker.\n→ sudo aeat config set notifications.comparecer on\n",
		"es": "✗ comparecer está desactivado en este broker.\n→ sudo aeat config set notifications.comparecer on\n",
	} {
		r := c.run("notifications", "comparecer", pendingN, "--out", t.TempDir(), "--lang", lang)
		wantExit(t, r, proto.ExitDenied)
		if r.err != want {
			t.Errorf("%s:\n%q\nwant\n%q", lang, r.err, want)
		}
	}
	if len(l.Fake.Calls()) != 0 {
		t.Fatalf("calls to the AEAT: %+v", l.Fake.Calls())
	}
}

func TestComparecerOpensOnce(t *testing.T) {
	l := start(t, devinstance.Settings{Comparecer: config.ComparecerOn})
	c := callerOf(t, l.Dir.Client())
	out := t.TempDir()

	r := c.run("notifications", "comparecer", pendingN, "--out", out)
	wantExit(t, r, 0)
	if !strings.Contains(r.out, pendingN) {
		t.Fatalf("stdout %q", r.out)
	}
	for _, name := range []string{pendingN + ".pdf", pendingN + ".json", pendingN + "-certificate.pdf"} {
		info, err := os.Stat(filepath.Join(out, name))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Errorf("%s: mode %v", name, info.Mode().Perm())
		}
	}
	if n := accesoCalls(l); n != 1 {
		t.Fatalf("%d Acceso calls", n)
	}

	r = c.run("notifications", "comparecer", pendingN, "--out", t.TempDir(), "--lang", "en")
	wantExit(t, r, proto.ExitDenied)
	want := "✗ This notification is already opened.\n→ aeat notifications download " + pendingN + "\n"
	if r.err != want {
		t.Fatalf("second comparecer:\n%q\nwant\n%q", r.err, want)
	}
	if n := accesoCalls(l); n != 1 {
		t.Fatalf("%d Acceso calls after the second comparecer", n)
	}

	// The files of the first comparecer are still in the folder: the answer is
	// still that the item is opened, not that a file exists.
	r = c.run("notifications", "comparecer", pendingN, "--out", out, "--lang", "en")
	wantExit(t, r, proto.ExitDenied)
	if r.err != want {
		t.Fatalf("second comparecer with the files in place:\n%q\nwant\n%q", r.err, want)
	}
	if n := accesoCalls(l); n != 1 {
		t.Fatalf("%d Acceso calls after the second comparecer with the files in place", n)
	}

	// The AEAT itself answers 03 (already accessed): the same refusal, with its code.
	if err := l.Fake.SetFault(fakeaeat.Fault{Operation: soap.ServiceAcceso, Kind: fakeaeat.FaultCode, Code: "03", Count: 1}); err != nil {
		t.Fatal(err)
	}
	r = c.run("notifications", "comparecer", rejectedN, "--out", t.TempDir(), "--lang", "en")
	wantExit(t, r, proto.ExitDenied)
	want = "✗ This notification is already opened.\n→ aeat notifications download " + rejectedN + "\n"
	if r.err != want {
		t.Fatalf("03:\n%q\nwant\n%q", r.err, want)
	}
	if err := l.Fake.SetFault(fakeaeat.Fault{Operation: soap.ServiceAcceso, Kind: fakeaeat.FaultCode, Code: "03", Count: 1}); err != nil {
		t.Fatal(err)
	}
	r = c.run("notifications", "comparecer", rejectedN, "--out", t.TempDir(), "--json", "--lang", "en")
	if e := r.response(t).Error; e == nil || e.AEATCode != "03" || !strings.Contains(e.Message, "(code 03)") {
		t.Fatalf("03 in JSON: %+v", e)
	}
}

func TestDownloadNeverOverwrites(t *testing.T) {
	l := start(t, devinstance.Settings{})
	c := callerOf(t, l.Dir.Client())
	out := t.TempDir()

	r := c.run("notifications", "download", pendingC, "--out", out, "--json")
	wantExit(t, r, 0)
	type files struct {
		Document    string `json:"document"`
		Metadata    string `json:"metadata"`
		Certificate string `json:"certificate"`
	}
	got := decodeResult[struct {
		Item     proto.Item      `json:"item"`
		Metadata *proto.Metadata `json:"metadata"`
		Files    files           `json:"files"`
	}](t, r.response(t))
	if got.Item.ID != pendingC || got.Files.Document != filepath.Join(out, pendingC+".pdf") || got.Files.Metadata != filepath.Join(out, pendingC+".json") {
		t.Fatalf("result %+v", got)
	}
	pdf, err := os.ReadFile(got.Files.Document)
	if err != nil || !bytes.HasPrefix(pdf, []byte("%PDF")) {
		t.Fatalf("document: %v %.8q", err, pdf)
	}
	meta, err := os.ReadFile(got.Files.Metadata)
	if err != nil {
		t.Fatal(err)
	}
	var saved struct {
		Item     proto.Item      `json:"item"`
		Metadata *proto.Metadata `json:"metadata"`
	}
	dec := json.NewDecoder(bytes.NewReader(meta))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&saved); err != nil || saved.Item.ID != pendingC {
		t.Fatalf("%s: %v %+v", got.Files.Metadata, err, saved)
	}
	if bytes.Contains(meta, []byte(fullNIF)) {
		t.Fatal("full NIF in the metadata file")
	}
	calls := len(l.Fake.Calls())

	r = c.run("notifications", "download", pendingC, "--out", out, "--lang", "en")
	wantExit(t, r, proto.ExitUsage)
	if !strings.Contains(r.err, filepath.Join(out, pendingC+".pdf")) || !strings.Contains(r.err, "never overwrites") {
		t.Fatalf("stderr %q", r.err)
	}
	r = c.run("notifications", "download", accessedN, "--out", filepath.Join(out, "missing"))
	wantExit(t, r, proto.ExitUsage)
	if n := len(l.Fake.Calls()); n != calls {
		t.Fatalf("%d calls to the AEAT after refusals, want %d", n, calls)
	}

	t.Chdir(t.TempDir())
	r = c.run("notifications", "download", accessedN)
	wantExit(t, r, 0)
	if _, err := os.Stat(accessedN + ".pdf"); err != nil {
		t.Fatalf("no document in the current folder: %v", err)
	}
}

func TestCertificateWarningOnEveryCommand(t *testing.T) {
	kit := kitAged(t, 345*24*time.Hour)
	l := startWith(t, kit, devinstance.Settings{})
	c := callerOf(t, l.Dir.Client())
	notAfter := kit.Clients[fakeaeat.ClientRSA].Cert.NotAfter.In(soap.Madrid)
	days := deadline.DaysLeft(notAfter, time.Now())
	want := map[string]string{
		"es": fmt.Sprintf("! Tu certificado caduca el %s (%s). Renuévalo y después: sudo aeat setup", i18n.ES.Date(notAfter), i18n.ES.Days(days)),
		"en": fmt.Sprintf("! Your certificate expires on %s (%s). Renew it, then: sudo aeat setup", i18n.EN.Date(notAfter), i18n.EN.Days(days)),
	}
	for _, args := range [][]string{{"notifications", "list"}, {"notifications", "download", pendingN}} {
		for lang, line := range want {
			r := c.run(append(args, "--lang", lang)...)
			lines := strings.Split(strings.TrimSuffix(r.err, "\n"), "\n")
			if last := lines[len(lines)-1]; last != line {
				t.Errorf("%v %s: last line %q, want %q", args, lang, last, line)
			}
		}
	}
	// status says it in its block, with the command that renews.
	r := c.run("status", "--lang", "en")
	wantExit(t, r, 0)
	expires := fmt.Sprintf("expires on %s (%s)", i18n.EN.Date(notAfter), i18n.EN.Days(days))
	if r.err != "" || !strings.Contains(r.out, expires) || !strings.HasSuffix(r.out, "\n\n→ sudo aeat setup\n") {
		t.Fatalf("status:\n%s\nstderr:\n%s", r.out, r.err)
	}
	r = c.run("status", "--json", "--lang", "en")
	wantExit(t, r, 0)
	ws := r.response(t).Warnings
	if len(ws) != 1 || ws[0].Code != proto.WarningCertExpiring || ws[0].DaysLeft == nil || *ws[0].DaysLeft != days ||
		ws[0].Message != strings.TrimPrefix(want["en"], "! ") {
		t.Fatalf("warnings %+v", ws)
	}
}

func TestNotACallerOfTheLocalBroker(t *testing.T) {
	l := start(t, devinstance.Settings{Callers: []string{devinstance.CallerOther}})
	c := callerOf(t, l.Dir.Client())
	user := me(t)
	r := c.run("notifications", "list", "--lang", "en")
	wantExit(t, r, proto.ExitDenied)
	want := "✗ This user (" + user + ") is not a caller of the broker on this machine.\n" +
		"→ sudo aeat callers add " + user + "\n"
	if r.err != want {
		t.Fatalf("stderr:\n%q\nwant\n%q", r.err, want)
	}
	r = c.run("notifications", "list", "--json")
	if e := r.response(t).Error; e == nil || e.Code != proto.CodeNotCaller || e.Caller != user {
		t.Fatalf("JSON error %+v", e)
	}
	if len(l.Fake.Calls()) != 0 {
		t.Fatal("a refused caller reached the AEAT")
	}
}

func TestNoUsableBroker(t *testing.T) {
	empty := callerOf(t, shortDir(t))
	r := empty.run("notifications", "list", "--lang", "en")
	wantExit(t, r, proto.ExitBroker)
	if want := "✗ aeat is not set up on this machine.\n→ sudo aeat setup\n"; r.err != want {
		t.Fatalf("not set up:\n%q", r.err)
	}
	notSetUp := "aeat is not set up on this machine.\n" +
		"Set it up: sudo aeat setup --cert FILE\n" +
		"Or connect to a broker on another device: aeat connect ADDRESS\n"
	r = empty.run("status")
	if want := "✗ aeat no está configurado en esta máquina.\n"; !strings.HasPrefix(r.err, want) {
		t.Fatalf("Spanish: %q", r.err)
	}
	r = empty.run("status", "--json", "--lang", "en")
	wantExit(t, r, proto.ExitBroker)
	e := r.response(t).Error
	if e == nil || e.Code != proto.CodeNotSetUp || e.Detail != proto.DetailNoBroker || e.Message != strings.TrimSuffix(notSetUp, "\n") {
		t.Fatalf("JSON error %+v", e)
	}

	dir := shortDir(t)
	if err := client.WriteSocketConfig(dir, filepath.Join(dir, "gone.sock")); err != nil {
		t.Fatal(err)
	}
	r = callerOf(t, dir).run("status", "--lang", "en")
	wantExit(t, r, proto.ExitBroker)
	if want := "✗ The broker is not running.\n→ systemctl status aeat-broker\n"; r.err != want {
		t.Fatalf("broker down: %q", r.err)
	}
}

// Uninstall is its own command: setup names it in its help, and points at
// it when asked to uninstall.
func TestSetupPointsAtUninstall(t *testing.T) {
	c := callerOf(t, shortDir(t))
	for _, lang := range []string{"es", "en"} {
		r := c.with(i18n.EnvLang, lang).run("setup", "--uninstall")
		wantExit(t, r, proto.ExitUsage)
		if !strings.Contains(r.err, "--uninstall") || !strings.Contains(r.err, "→ sudo aeat uninstall") {
			t.Fatalf("%s: stderr %q", lang, r.err)
		}
	}
	if r := c.run("setup", "--help"); !strings.Contains(r.out, "sudo aeat uninstall") {
		t.Fatalf("setup help:\n%s", r.out)
	}
}

func TestUsageErrors(t *testing.T) {
	c := callerOf(t, shortDir(t)) // no broker: a call would end in exit 5
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"frobnicate"}, "Unknown command: frobnicate"},
		{[]string{"notifications", "frob"}, "Unknown command: notifications frob"},
		{[]string{"broker", "stop"}, "Unknown command: broker stop"},
		{[]string{"notifications", "list", "--frob"}, "Unknown flag: --frob"},
		{[]string{"status", "--out", "x"}, "Unknown flag: --out"},
		{[]string{"notifications", "list", "--from"}, "--from needs a value"},
		{[]string{"notifications", "list", "--pending=yes"}, "--pending takes no value"},
		{[]string{"notifications", "list", "--type", "x"}, "--type is n, c or all"},
		{[]string{"notifications", "list", "--from", "2026-13-01"}, `--from is a date YYYY-MM-DD, not "2026-13-01"`},
		{[]string{"notifications", "list", "--from", "2026-02-01", "--to", "2026-01-01"}, "--from is after --to"},
		{[]string{"notifications", "show"}, "An argument is missing"},
		{[]string{"notifications", "show", "123"}, `"123" is not an identifier`},
		{[]string{"notifications", "show", pendingN, "extra"}, "Unexpected argument: extra"},
		{[]string{"notifications", "download", "--", "--json"}, `"--json" is not an identifier`},
		{[]string{"connect"}, "An argument is missing"},
		{[]string{"lang", "fr"}, "Unknown language: fr"},
		{[]string{"doctor", "extra"}, "Unexpected argument: extra"},
		{[]string{"callers", "frob"}, "Unknown command: callers frob"},
		{[]string{"config", "get"}, "Unknown command: config get"},
		{[]string{"setup", "--yes"}, "Unknown flag: --yes"},
		{[]string{"--lang", "fr", "status"}, "Unknown language: fr"},
	}
	for _, tc := range cases {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			r := c.with(i18n.EnvLang, "en").run(tc.args...)
			wantExit(t, r, proto.ExitUsage)
			if r.out != "" || !strings.Contains(r.err, tc.want) {
				t.Fatalf("stdout %q\nstderr %q\nwant %q", r.out, r.err, tc.want)
			}
			r = c.run(append([]string{"--json"}, tc.args...)...)
			wantExit(t, r, proto.ExitUsage)
			if e := r.response(t).Error; e == nil || e.Code != proto.CodeInvalidArgument || r.err != "" {
				t.Fatalf("JSON error %+v, stderr %q", e, r.err)
			}
		})
	}
}

func TestLanguageChoice(t *testing.T) {
	dir := shortDir(t)
	c := callerOf(t, dir)
	wantLang := func(c *caller, args []string, sub string) {
		t.Helper()
		r := c.run(append(args, "frobnicate")...)
		if !strings.Contains(r.err, sub) {
			t.Fatalf("%v: stderr %q, want %q", args, r.err, sub)
		}
	}
	const es, en = "Comando desconocido", "Unknown command"
	wantLang(c, nil, es)

	r := c.run("lang", "en")
	wantExit(t, r, 0)
	file := filepath.Join(dir, "cli.toml")
	if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("saved choice: %v %v", err, info)
	}
	if !strings.Contains(r.out, "Language saved") {
		t.Fatalf("the answer is not in the new language: %q", r.out)
	}
	wantLang(c, nil, en)
	wantLang(c.with(i18n.EnvLang, "es"), nil, es)
	wantLang(c.with(i18n.EnvLang, "es"), []string{"--lang", "en"}, en)

	r = c.with(i18n.EnvLang, "ES").run("lang", "--json")
	wantExit(t, r, 0)
	got := decodeResult[struct {
		Lang   string `json:"lang"`
		Source string `json:"source"`
		File   string `json:"file"`
	}](t, r.response(t))
	if got.Lang != "es" || got.Source != string(i18n.SourceEnv) || got.File != file {
		t.Fatalf("lang --json: %+v", got)
	}

	if err := os.WriteFile(file, []byte("lang = \"fr\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	wantLang(c, nil, es)
}

func TestVersion(t *testing.T) {
	c := callerOf(t, shortDir(t))
	for _, args := range [][]string{{"--version"}, {"version"}} {
		r := c.run(args...)
		wantExit(t, r, 0)
		if r.out != "aeat "+testVer+"\n" {
			t.Fatalf("%v: %q", args, r.out)
		}
	}
	got := decodeResult[struct {
		Version string `json:"version"`
	}](t, c.run("version", "--json").response(t))
	if got.Version != testVer {
		t.Fatalf("version %q", got.Version)
	}
}

func TestStatusAndPolicy(t *testing.T) {
	l := start(t, devinstance.Settings{})
	c := callerOf(t, l.Dir.Client())
	r := c.run("status", "--lang", "en")
	wantExit(t, r, 0)
	if !strings.Contains(r.out, maskedNIF) || strings.Contains(r.out, fullNIF) {
		t.Fatalf("status:\n%s", r.out)
	}
	if line := lineWith(r.out, "Comparecer"); !strings.Contains(line, "off") {
		t.Fatalf("comparecer line %q", line)
	}
	if line := lineWith(r.out, "Certificates"); !strings.Contains(line, "off") {
		t.Fatalf("certificates line %q in:\n%s", line, r.out)
	}
	if strings.Contains(r.out, i18n.EN.T().CanBecomeRoot) {
		t.Fatalf("status warns about root:\n%s", r.out)
	}
	// A caller that can become root was allowed by the person: status says so.
	c.root = true
	if line := lineWith(c.run("status", "--lang", "en").out, "Caller"); !strings.HasSuffix(line, " ! "+i18n.EN.T().CanBecomeRoot) {
		t.Fatalf("caller line %q", line)
	}
	c.root = false
	r = c.run("policy")
	wantExit(t, r, 0)
	if line := lineWith(r.out, "Comparecer"); !strings.HasSuffix(line, " no") {
		t.Fatalf("policy:\n%s", r.out)
	}
	if line := lineWith(r.out, "Certificados"); !strings.HasSuffix(line, " no") {
		t.Fatalf("policy:\n%s", r.out)
	}
	p := decodeResult[proto.PolicyResult](t, c.run("policy", "--json").response(t))
	if p.Comparecer != config.ComparecerOff || p.Download != proto.DownloadOpenedOnly || p.CertificatesRequest != config.CertificatesRequestOff {
		t.Fatalf("policy %+v", p)
	}
	if len(l.Fake.Calls()) != 0 {
		t.Fatal("status or policy called the AEAT")
	}
}

func TestConnectOverMutualTLS(t *testing.T) {
	l := start(t, devinstance.Settings{Network: "127.0.0.1:0"})
	remote := callerOf(t, shortDir(t))

	r := remote.run("connect", l.Network, "--no-wait", "--json")
	wantExit(t, r, 0)
	st := decodeResult[client.ConnectStatus](t, r.response(t))
	if st.State != proto.EnrollPending || st.Code == "" || !st.KeyCreated {
		t.Fatalf("connect: %+v", st)
	}
	r = remote.run("status")
	wantExit(t, r, proto.ExitBroker) // not approved: no broker yet

	ctx, cancel := context.WithTimeout(context.Background(), cliTimeout)
	defer cancel()
	if _, perr := client.Approve(ctx, client.Approval{AdminSocket: l.Dir.AdminSocket(), ConfigPath: l.Dir.Config()}, st.Code); perr != nil {
		t.Fatal(perr)
	}

	r = remote.run("connect", l.Network, "--lang", "en")
	wantExit(t, r, 0)
	if !strings.HasPrefix(r.out, "✓ Reached "+l.Network+"\n") || !strings.Contains(r.out, "\n✓ Approved as ") ||
		!strings.HasSuffix(r.out, "\n\n→ aeat notifications list --pending\n") {
		t.Fatalf("connect output:\n%s", r.out)
	}
	r = remote.run("status", "--json")
	wantExit(t, r, 0)
	if s := decodeResult[statusJSON](t, r.response(t)); !strings.Contains(s.Caller, "/") {
		t.Fatalf("remote caller %q", s.Caller)
	}
	wantExit(t, remote.run("notifications", "list"), 0)
}

// A machine whose full name is longer than a caller name may be, such as
// a cloud Mac, connects with the first label of that name.
func TestConnectWithALongHostnameUsesItsFirstLabel(t *testing.T) {
	label := strings.Repeat("a", 61)
	l := start(t, devinstance.Settings{Network: "127.0.0.1:0"})
	remote := callerOf(t, shortDir(t))
	remote.hostname = func() (string, error) { return label + ".example.internal", nil }

	r := remote.run("connect", l.Network, "--no-wait", "--json")
	wantExit(t, r, 0)
	st := decodeResult[client.ConnectStatus](t, r.response(t))
	ctx, cancel := context.WithTimeout(context.Background(), cliTimeout)
	defer cancel()
	if _, perr := client.Approve(ctx, client.Approval{AdminSocket: l.Dir.AdminSocket(), ConfigPath: l.Dir.Config()}, st.Code); perr != nil {
		t.Fatal(perr)
	}
	r = remote.run("connect", l.Network, "--json")
	wantExit(t, r, 0)
	if st := decodeResult[client.ConnectStatus](t, r.response(t)); !strings.HasPrefix(st.Name, label+"/") {
		t.Fatalf("approved as %q, want %s/<user>", st.Name, label)
	}
}

func TestConnectSaysItMadeTheFolderPrivate(t *testing.T) {
	l := start(t, devinstance.Settings{Network: "127.0.0.1:0"})
	dir := shortDir(t)
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	r := callerOf(t, dir).run("connect", l.Network, "--no-wait", "--lang", "en")
	wantExit(t, r, 0)
	code := strings.TrimPrefix(lineWith(r.out, "Request code: "), "Request code: ")
	want := "✓ Reached " + l.Network + "\n" +
		"  Only you can open " + dir + " now (0700; it was 0755)\n" +
		"  Created this caller's key (" + filepath.Join(dir, client.CallerKeyFile) + ", only you can read it)\n" +
		"\n" +
		"Request code: " + code + "\n" +
		"Approve it on the broker device:\n" +
		"→ sudo aeat callers approve " + code + "\n" +
		"\n" +
		"! Not approved yet. Once it is, run again: aeat connect " + l.Network + "\n"
	if code == "" || r.out != want {
		t.Fatalf("connect output:\n%s\nwant:\n%s", r.out, want)
	}
}

func TestConnectSaysWhenTheRequestExpired(t *testing.T) {
	l := start(t, devinstance.Settings{Network: "127.0.0.1:0"})
	c := callerOf(t, shortDir(t))
	c.now = func() time.Time { return time.Now().Add(24 * time.Hour) } // past the expiry of any request
	r := c.run("connect", l.Network, "--lang", "en")
	wantExit(t, r, proto.ExitNotFound)
	if want := "✗ The request expired before it was approved.\n→ aeat connect " + l.Network + "\n"; r.err != want {
		t.Fatalf("stderr %q, want %q", r.err, want)
	}
}

func TestBrokerRunReloadsOnSIGHUP(t *testing.T) {
	kit := kitAged(t, 0)
	fake, err := fakeaeat.Start(fakeaeat.Options{PKI: kit.PKI, Revoked: kit.Revoked()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { fake.Close() })
	d := devinstance.Dir(shortDir(t))
	f := devinstance.Fake{Endpoint: fake.URL(), CA: kit.Manifest.CA, Now: fake.Now()}
	id, err := devinstance.KitIdentity(kit, fakeaeat.ClientRSA)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := devinstance.Write(d, id, f, devinstance.Settings{}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var audit, logs bytes.Buffer
	done := make(chan int, 1)
	go func() {
		done <- cli.Run(ctx, cli.Env{
			Args:   []string{"broker", "run", "--config", d.Config()},
			Getenv: func(string) string { return "" },
			Stdout: &audit, Stderr: &logs, Version: testVer,
		})
	}()
	c := callerOf(t, d.Client())
	policy := func() string {
		r := c.run("policy", "--json")
		if r.code != 0 {
			return ""
		}
		return decodeResult[proto.PolicyResult](t, r.response(t)).Comparecer
	}
	waitFor := func(want string) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			if policy() == want {
				return
			}
		}
		t.Fatalf("comparecer never became %q", want)
	}
	waitFor(config.ComparecerOff)

	cfg := devinstance.BrokerConfig(d, f, devinstance.Settings{Comparecer: config.ComparecerOn}, me(t))
	if err := os.WriteFile(d.Config(), cfg, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Kill(os.Getpid(), syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
	waitFor(config.ComparecerOn)

	cancel()
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("broker run: exit %d\n%s", code, logs.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("broker run did not stop")
	}
}
