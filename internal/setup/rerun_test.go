package setup

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/i18n"
	"github.com/uesteibar/aeat-cli/internal/proto"
)

// installed is a machine after a scripted setup, with a fresh screen and
// command log.
func installed(t *testing.T) *env {
	t.Helper()
	e := newEnv(t)
	if err := Run(context.Background(), e.deps(), e.flags()); err != nil {
		t.Fatalf("%v\n%s", err, e.ui.screen())
	}
	e.ui = &fakeUI{answers: map[QuestionID][]Answer{}}
	e.run.calls = nil
	e.b.selftests = 0
	return e
}

func TestRerunWithoutTerminalShowsTheState(t *testing.T) {
	e := installed(t)
	err := Run(context.Background(), e.deps(), Options{Lang: i18n.EN})
	wantError(t, err, proto.CodeInvalidArgument)
	for _, want := range []string{
		"aeat is already set up on this machine.",
		"Certificate   NIF •••••001R · valid until 30 Oct 2028",
		"Callers       agent",
		"comparecer    off",
		"certificates  off",
		"Levers        1 on · 2 off",
		"sudo aeat callers add USER",
	} {
		if !strings.Contains(e.ui.screen(), want) {
			t.Errorf("the screen lacks %q:\n%s", want, e.ui.screen())
		}
	}
	if len(e.run.calls) != 0 || len(e.ui.asked) != 0 {
		t.Fatalf("a re-run without a terminal ran %v and asked %v", e.run.lines(), e.ui.asked)
	}
}

func TestTheStateSaysComparecerInTheLanguage(t *testing.T) {
	e := installed(t)
	Run(context.Background(), e.deps(), Options{Lang: i18n.ES})
	for _, l := range strings.Split(e.ui.screen(), "\n") {
		if f := strings.Fields(l); len(f) > 0 && f[0] == "comparecer" {
			if want := []string{"comparecer", "desactivado"}; !slices.Equal(f, want) {
				t.Fatalf("comparecer row %q, want %q", l, strings.Join(want, "   "))
			}
			return
		}
	}
	t.Fatalf("no comparecer row:\n%s", e.ui.screen())
}

func (e *env) renewal() Options {
	e.cert, e.certData = e.newCert(testNow.AddDate(3, 0, 0))
	e.ui.passwords = []string{certPassword}
	e.ui.answers = map[QuestionID][]Answer{
		QuestionAction:   {{Values: []string{ValueRenew}}},
		QuestionCertPath: {{Text: e.cert}},
	}
	return Options{Lang: i18n.EN, Interactive: true}
}

func TestOnlyARenewalAsksForTheNewCertificate(t *testing.T) {
	pathQuestion := func(e *env, o Options) string {
		// The run may stop at a later question; only the first one matters.
		_ = Run(context.Background(), e.deps(), o)
		for _, q := range e.ui.questions {
			if q.ID == QuestionCertPath {
				return q.Text
			}
		}
		t.Fatalf("no path question:\n%s", e.ui.screen())
		return ""
	}
	for lang, want := range map[i18n.Lang]struct{ first, renewal string }{
		i18n.EN: {"Path of the certificate (.p12):", "Path of the new certificate (.p12):"},
		i18n.ES: {"Ruta del certificado (.p12):", "Ruta del nuevo certificado (.p12):"},
	} {
		e := newEnv(t)
		o := Options{Lang: lang, Interactive: true}
		e.ui.answers = map[QuestionID][]Answer{QuestionCertPath: {{Text: e.cert}}}
		if got := pathQuestion(e, o); got != want.first {
			t.Errorf("first setup asks %q, want %q", got, want.first)
		}

		e = installed(t)
		o = e.renewal()
		o.Lang = lang
		e.ui.questions = nil
		if got := pathQuestion(e, o); got != want.renewal {
			t.Errorf("renewal asks %q, want %q", got, want.renewal)
		}
	}
}

func TestRenewalReplacesTheCredential(t *testing.T) {
	e := installed(t)
	credential := filepath.Join(CredentialDir, CertCredential)
	old := string(e.read(credential))
	if err := Run(context.Background(), e.deps(), e.renewal()); err != nil {
		t.Fatalf("%v\n%s", err, e.ui.screen())
	}
	enc := e.run.ran("systemd-creds encrypt")
	if enc == nil || string(e.read(credential)) != string(sealed(CertCredential, enc.stdin)) || string(e.read(credential)) == old {
		t.Fatalf("the credential was not replaced: %v", e.run.lines())
	}
	if e.run.ran("systemctl restart "+ServiceUnit) == nil || e.b.selftests != 1 {
		t.Fatalf("commands %v, %d selftests", e.run.lines(), e.b.selftests)
	}
	if e.certKept() {
		t.Fatal("the new .p12 is still there")
	}
	if !strings.Contains(e.ui.screen(), "✓ Certificate replaced. The broker uses the new one.") {
		t.Fatalf("screen:\n%s", e.ui.screen())
	}
}

// The renewal the docs give, sudo aeat setup --cert NEW.p12, runs without
// a menu and without --approval: the approval stays as it was.
func TestRenewalWithTheCertificateFlagNeedsNoMenu(t *testing.T) {
	e := installed(t)
	credential := filepath.Join(CredentialDir, CertCredential)
	old, approval := string(e.read(credential)), e.settings().Approval
	o := e.renewal()
	e.ui.answers = nil
	o.Interactive, o.CertFile, o.YesDeleteCert = false, e.cert, true
	if err := Run(context.Background(), e.deps(), o); err != nil {
		t.Fatalf("%v\n%s", err, e.ui.screen())
	}
	if string(e.read(credential)) == old || e.certKept() {
		t.Fatalf("the certificate was not replaced:\n%s", e.ui.screen())
	}
	if got := e.settings().Approval; got != approval {
		t.Fatalf("approval %q, was %q", got, approval)
	}
}

func TestFailedRenewalKeepsTheOldCertificate(t *testing.T) {
	e := installed(t)
	credential := filepath.Join(CredentialDir, CertCredential)
	old := string(e.read(credential))
	e.b.selftestErr = &proto.Error{Code: proto.CodeCertRejected}
	err := Run(context.Background(), e.deps(), e.renewal())
	wantError(t, err, proto.CodeCertRejected)
	if string(e.read(credential)) != old || e.mode(credential) != 0o600 {
		t.Fatal("the old credential is not back")
	}
	var restarts int
	for _, l := range e.run.lines() {
		if l == "systemctl restart "+ServiceUnit {
			restarts++
		}
	}
	if restarts != 2 || !e.certKept() {
		t.Fatalf("%d restarts, the new .p12 kept: %v", restarts, e.certKept())
	}
	if !strings.Contains(e.ui.screen(), "The previous certificate is back. "+certName+" was NOT deleted.") {
		t.Fatalf("screen:\n%s", e.ui.screen())
	}
}

func TestChangingTheCallers(t *testing.T) {
	cases := []struct {
		name     string
		answer   []string
		local    []string
		all      bool
		mode     string
		commands []string
	}{
		{"another user", []string{userBob}, []string{userBob}, false, socketModeGroup,
			[]string{"gpasswd --add bob " + GroupName, "gpasswd --delete agent " + GroupName}},
		{"all users", []string{ValueAll}, nil, true, socketModeAll,
			[]string{"gpasswd --delete agent " + GroupName, "systemctl daemon-reload"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := installed(t)
			e.ui.answers = map[QuestionID][]Answer{
				QuestionAction:  {{Values: []string{ValueCallers}}},
				QuestionCallers: {{Values: tc.answer}},
			}
			if err := Run(context.Background(), e.deps(), Options{Lang: i18n.EN, Interactive: true}); err != nil {
				t.Fatalf("%v\n%s", err, e.ui.screen())
			}
			marked := e.ui.questions[1].Options[0]
			if marked.Value != userAgent || !marked.Marked {
				t.Fatalf("the list does not start from the current callers: %+v", e.ui.questions[1].Options)
			}
			c, err := config.Parse(e.read(ConfigPath), e.lookup)
			if err != nil {
				t.Fatal(err)
			}
			var local []string
			for _, l := range c.Callers.Local {
				local = append(local, l.User)
			}
			if !slices.Equal(local, tc.local) || c.Callers.LocalAll != tc.all {
				t.Fatalf("callers %+v", c.Callers)
			}
			if mode := e.unit(SocketUnit)["SocketMode"]; !slices.Equal(mode, []string{tc.mode}) {
				t.Fatalf("SocketMode %v", mode)
			}
			for _, want := range tc.commands {
				if e.run.ran(want) == nil {
					t.Errorf("did not run %q: %v", want, e.run.lines())
				}
			}
			if e.b.reloads != 1 || !strings.Contains(e.ui.screen(), "✓ Callers changed.") {
				t.Fatalf("%d reloads, screen:\n%s", e.b.reloads, e.ui.screen())
			}
		})
	}
}

func TestNothingToDoChangesNothing(t *testing.T) {
	e := installed(t)
	before := e.files()
	e.ui.answers[QuestionAction] = []Answer{{Values: []string{ValueNothing}}}
	if err := Run(context.Background(), e.deps(), Options{Lang: i18n.EN, Interactive: true}); err != nil {
		t.Fatal(err)
	}
	if len(e.run.calls) != 0 || !slices.Equal(e.files(), before) {
		t.Fatalf("commands %v", e.run.lines())
	}
}
