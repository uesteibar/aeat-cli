package setup

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/i18n"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/system"
)

const remoteCaller = "portatil/agent"

func adminOptions() Options { return Options{Lang: i18n.EN} }

func (e *env) settings() config.Settings {
	e.t.Helper()
	st, err := config.ReadSettings(e.read(ConfigPath))
	if err != nil {
		e.t.Fatal(err)
	}
	return st
}

func (e *env) exists(p string) bool {
	_, err := os.Lstat(e.path(p))
	return err == nil
}

func TestUninstallRemovesWhatSetupInstalled(t *testing.T) {
	e := installed(t)
	e.m.groups = append(e.m.groups, system.Group{Name: GroupName, Members: []string{userAgent}})
	// The state directory of a DynamicUser= unit, as systemd lays it out.
	e.writeFile(filepath.Join(PrivateStateDir, "trace", "20261211T090000.000Z-consulta-00.txt"), "<consulta/>")
	if err := os.Symlink("private/aeat-broker", e.path(StateDir)); err != nil {
		t.Fatal(err)
	}
	o := adminOptions()
	o.Yes = true
	if removed, err := Uninstall(context.Background(), e.deps(), o); err != nil || !removed {
		t.Fatalf("removed %t, %v\n%s", removed, err, e.ui.screen())
	}
	if files := e.files(); len(files) != 0 {
		t.Fatalf("left behind: %v", files)
	}
	for _, dir := range []string{ConfigDir, CredentialDir, StateDir, PrivateStateDir} {
		if e.exists(dir) {
			t.Errorf("%s is still there", dir)
		}
	}
	for _, want := range []string{
		"systemctl disable --now " + strings.Join(unitNames, " "),
		"systemctl daemon-reload",
		"groupdel " + GroupName,
	} {
		if e.run.ran(want) == nil {
			t.Errorf("did not run %q: %v", want, e.run.lines())
		}
	}
	if !strings.Contains(e.ui.screen(), "✓ Removed the broker") {
		t.Fatalf("screen:\n%s", e.ui.screen())
	}
}

func TestUninstallAsksBeforeRemovingTheCredential(t *testing.T) {
	cases := []struct {
		name string
		o    Options
		code string
	}{
		{"the answer is no", Options{Lang: i18n.EN, Interactive: true}, CodeDeclined},
		{"no terminal and no --yes", Options{Lang: i18n.EN}, proto.CodeInvalidArgument},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := installed(t)
			before := e.files()
			e.ui.answers[QuestionConfirm] = []Answer{{Yes: false}}
			_, err := Uninstall(context.Background(), e.deps(), tc.o)
			wantError(t, err, tc.code)
			if len(e.run.calls) != 0 || !slices.Equal(e.files(), before) {
				t.Fatalf("commands %v", e.run.lines())
			}
		})
	}
}

func TestUninstallWithoutAnInstallation(t *testing.T) {
	e := newEnv(t)
	o := adminOptions()
	o.Yes = true
	if removed, err := Uninstall(context.Background(), e.deps(), o); err != nil || removed {
		t.Fatalf("removed %t, %v", removed, err)
	}
	if len(e.run.calls) != 0 || !strings.Contains(e.ui.screen(), "nothing to remove") {
		t.Fatalf("commands %v, screen:\n%s", e.run.lines(), e.ui.screen())
	}
}

func TestAddAndRemoveLocalCallers(t *testing.T) {
	e := installed(t)
	ctx := context.Background()
	if err := AddCaller(ctx, e.deps(), adminOptions(), userBob); err != nil {
		t.Fatalf("%v\n%s", err, e.ui.screen())
	}
	if got := e.settings().Local; !slices.Equal(got, []string{userAgent, userBob}) {
		t.Fatalf("callers %v", got)
	}
	if e.run.ran("gpasswd --add bob "+GroupName) == nil {
		t.Fatalf("commands %v", e.run.lines())
	}
	if err := RemoveCaller(ctx, e.deps(), adminOptions(), userAgent); err != nil {
		t.Fatalf("%v\n%s", err, e.ui.screen())
	}
	if got := e.settings().Local; !slices.Equal(got, []string{userBob}) {
		t.Fatalf("callers %v", got)
	}
	if e.run.ran("gpasswd --delete agent "+GroupName) == nil || e.b.reloads != 2 {
		t.Fatalf("commands %v, %d reloads", e.run.lines(), e.b.reloads)
	}
	screen := e.ui.screen()
	for _, want := range []string{"✓ bob can now call the broker.", "✓ agent can no longer call the broker.", "! bob must log out and back in to use aeat: a session that is already open does not have the group aeat."} {
		if !strings.Contains(screen, want) {
			t.Errorf("the screen lacks %q:\n%s", want, screen)
		}
	}
}

func TestCallerChangesThatAreRefused(t *testing.T) {
	cases := []struct {
		name   string
		change func(context.Context, Deps, Options) error
		code   string
		line   string
	}{
		{"a user with sudo without a password", func(ctx context.Context, d Deps, o Options) error {
			return AddCaller(ctx, d, o, userSudo)
		}, proto.CodeInvalidArgument, "✗ sudoer can become root without a password"},
		{"a user that does not exist", func(ctx context.Context, d Deps, o Options) error {
			return AddCaller(ctx, d, o, "nadie")
		}, proto.CodeInvalidArgument, "✗ There is no user called nadie."},
		{"removing a user that is not a caller", func(ctx context.Context, d Deps, o Options) error {
			return RemoveCaller(ctx, d, o, userBob)
		}, proto.CodeNotFound, "✗ bob is not a caller."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := installed(t)
			before := string(e.read(ConfigPath))
			wantError(t, tc.change(context.Background(), e.deps(), adminOptions()), tc.code)
			if string(e.read(ConfigPath)) != before || len(e.run.calls) != 0 || e.b.reloads != 0 {
				t.Fatalf("something changed: %v", e.run.lines())
			}
			if !strings.Contains(e.ui.screen(), tc.line) {
				t.Fatalf("the screen lacks %q:\n%s", tc.line, e.ui.screen())
			}
		})
	}
}

func TestAcceptedRootRiskAddsTheCaller(t *testing.T) {
	e := installed(t)
	o := adminOptions()
	o.AcceptRootRisk = true
	if err := AddCaller(context.Background(), e.deps(), o, userSudo); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(e.settings().Local, userSudo) || !strings.Contains(e.ui.screen(), "! sudoer can become root") {
		t.Fatalf("screen:\n%s", e.ui.screen())
	}
}

func TestAddingToAllUsersIsRefused(t *testing.T) {
	e := newEnv(t)
	o := e.flags()
	o.Callers, o.AllUsers = nil, true
	if err := Run(context.Background(), e.deps(), o); err != nil {
		t.Fatal(err)
	}
	e.ui = &fakeUI{answers: map[QuestionID][]Answer{}}
	wantError(t, AddCaller(context.Background(), e.deps(), adminOptions(), userBob), proto.CodeInvalidArgument)
	if !e.settings().LocalAll || len(e.settings().Local) != 0 {
		t.Fatalf("settings %+v", e.settings())
	}
}

func TestRemovingAnAgentMachine(t *testing.T) {
	e := installed(t)
	err := config.Edit(e.path(ConfigPath), e.lookup, func(st *config.Settings) error {
		st.Remote = append(st.Remote, config.RemoteCaller{Name: remoteCaller, Fingerprint: "SHA256:" + strings.Repeat("ab", 32), Approved: "2026-12-11"})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := RemoveCaller(context.Background(), e.deps(), adminOptions(), remoteCaller); err != nil {
		t.Fatalf("%v\n%s", err, e.ui.screen())
	}
	st := e.settings()
	if len(st.Remote) != 0 || !slices.Equal(st.Local, []string{userAgent}) || e.b.reloads != 1 || len(e.run.calls) != 0 {
		t.Fatalf("settings %+v, commands %v", st, e.run.lines())
	}
}

func TestSetComparecer(t *testing.T) {
	e := installed(t)
	if err := SetComparecer(context.Background(), e.deps(), adminOptions(), config.ComparecerOn); err != nil {
		t.Fatal(err)
	}
	if e.settings().Comparecer != config.ComparecerOn || e.b.reloads != 1 {
		t.Fatalf("settings %+v, %d reloads", e.settings(), e.b.reloads)
	}
	screen := e.ui.screen()
	if !strings.Contains(screen, "✓ notifications.comparecer = on.") || !strings.Contains(screen, "! Any authorized user") {
		t.Fatalf("screen:\n%s", screen)
	}
	wantError(t, SetComparecer(context.Background(), e.deps(), adminOptions(), "maybe"), proto.CodeInvalidArgument)
	if e.settings().Comparecer != config.ComparecerOn {
		t.Fatal("an invalid value changed the setting")
	}
}

func TestSetCertificatesRequest(t *testing.T) {
	e := installed(t)
	ctx := context.Background()
	if err := SetCertificatesRequest(ctx, e.deps(), adminOptions(), config.CertificatesRequestOn); err != nil {
		t.Fatal(err)
	}
	if e.settings().CertificatesRequest != config.CertificatesRequestOn || e.b.reloads != 1 {
		t.Fatalf("settings %+v, %d reloads", e.settings(), e.b.reloads)
	}
	screen := e.ui.screen()
	if !strings.Contains(screen, "✓ certificates.request = on.") || !strings.Contains(screen, "! Any authorized user") {
		t.Fatalf("screen:\n%s", screen)
	}
	wantError(t, SetCertificatesRequest(ctx, e.deps(), adminOptions(), "yes"), proto.CodeInvalidArgument)
	if e.settings().CertificatesRequest != config.CertificatesRequestOn {
		t.Fatal("an invalid value changed the setting")
	}
	if err := SetCertificatesRequest(ctx, e.deps(), adminOptions(), config.CertificatesRequestOff); err != nil {
		t.Fatal(err)
	}
	if e.settings().CertificatesRequest != config.CertificatesRequestOff {
		t.Fatalf("settings %+v", e.settings())
	}
}

func TestSetCensusNameAndNIFCheck(t *testing.T) {
	e := installed(t)
	ctx := context.Background()
	if err := SetCensusName(ctx, e.deps(), adminOptions(), "Español Español  María"); err != nil {
		t.Fatal(err)
	}
	if err := SetNIFCheck(ctx, e.deps(), adminOptions(), config.NIFCheckOff); err != nil {
		t.Fatal(err)
	}
	if err := SetNIFChecksPerHour(ctx, e.deps(), adminOptions(), "5"); err != nil {
		t.Fatal(err)
	}
	if err := SetNIFChecksPerDay(ctx, e.deps(), adminOptions(), "50"); err != nil {
		t.Fatal(err)
	}
	c, err := config.Parse(e.read(ConfigPath), e.lookup)
	if err != nil || e.b.reloads != 4 {
		t.Fatalf("%v, %d reloads", err, e.b.reloads)
	}
	if c.CensusName != "ESPAÑOL ESPAÑOL MARÍA" || c.NIFCheck != (config.NIFCheck{PerHour: 5, PerDay: 50}) {
		t.Fatalf("census name %q, nif check %+v", c.CensusName, c.NIFCheck)
	}
	if !strings.Contains(e.ui.screen(), "✓ identity.census_name = ESPAÑOL ESPAÑOL MARÍA.") {
		t.Fatalf("screen:\n%s", e.ui.screen())
	}

	wantError(t, SetCensusName(ctx, e.deps(), adminOptions(), "ANA <B>"), proto.CodeInvalidArgument)
	wantError(t, SetNIFCheck(ctx, e.deps(), adminOptions(), "maybe"), proto.CodeInvalidArgument)
	wantError(t, SetNIFChecksPerHour(ctx, e.deps(), adminOptions(), "many"), proto.CodeInvalidArgument)
	wantError(t, SetNIFChecksPerHour(ctx, e.deps(), adminOptions(), "60"), proto.CodeInvalidArgument) // over per_day
	if e.b.reloads != 4 {
		t.Fatalf("an invalid value reloaded the broker: %d reloads", e.b.reloads)
	}
}

func TestAdminCommandsNeedAnInstallation(t *testing.T) {
	e := newEnv(t)
	wantError(t, AddCaller(context.Background(), e.deps(), adminOptions(), userBob), proto.CodeNotSetUp)
	wantError(t, SetComparecer(context.Background(), e.deps(), adminOptions(), config.ComparecerOn), proto.CodeNotSetUp)
	if !strings.Contains(e.ui.screen(), "✗ aeat is not set up on this machine") {
		t.Fatalf("screen:\n%s", e.ui.screen())
	}
}
