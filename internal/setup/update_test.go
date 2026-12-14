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
)

// The service unit as a version before this one wrote it: its sandbox
// lacks one directive.
const directiveOfThisVersion = "NoNewPrivileges=yes\n"

var restartUnits = "systemctl restart " + strings.Join(unitNames, " ")

// units reads the installed unit files, by name.
func (e *env) units() map[string]string {
	e.t.Helper()
	out := map[string]string{}
	for _, name := range unitNames {
		out[name] = string(e.read(filepath.Join(UnitDir, name)))
	}
	return out
}

// olderVersion turns the installation into one of an older version: a
// service unit with less sandbox, and a binary that its group can change.
func (e *env) olderVersion() {
	e.t.Helper()
	p := e.path(filepath.Join(UnitDir, ServiceUnit))
	now := string(e.read(filepath.Join(UnitDir, ServiceUnit)))
	old := strings.Replace(now, directiveOfThisVersion, "", 1)
	if old == now {
		e.t.Fatalf("the service unit has no %q", directiveOfThisVersion)
	}
	if err := os.WriteFile(p, []byte(old), modeUnit); err != nil {
		e.t.Fatal(err)
	}
	e.chmod(BinaryPath, 0o775)
}

func TestUpdateWritesTheUnitsAndTheBinaryOfThisVersion(t *testing.T) {
	cases := map[string]func(e *env) Options{
		"sudo aeat setup --update": func(*env) Options { return Options{Lang: i18n.EN, Update: true} },
		"the choice of the menu": func(e *env) Options {
			e.ui.answers[QuestionAction] = []Answer{{Values: []string{ValueUpdate}}}
			return Options{Lang: i18n.EN, Interactive: true}
		},
	}
	for name, options := range cases {
		t.Run(name, func(t *testing.T) {
			e := installed(t)
			fresh := e.units()
			e.olderVersion()
			if err := Run(context.Background(), e.deps(), options(e)); err != nil {
				t.Fatalf("%v\n%s", err, e.ui.screen())
			}
			for name, want := range fresh {
				if got := e.units()[name]; got != want {
					t.Errorf("%s is not the unit of this version:\n%s", name, got)
				}
			}
			if got := e.mode(BinaryPath); got != modeBinary {
				t.Errorf("the binary has mode %v", got)
			}
			if want := []string{"systemctl daemon-reload", restartUnits}; !slices.Equal(e.run.lines(), want) {
				t.Errorf("commands %v, want %v", e.run.lines(), want)
			}
			if !strings.Contains(e.ui.screen(), "✓ "+i18n.EN.S().Updated) || len(e.ui.prompts) != 0 {
				t.Errorf("password prompts %v, screen:\n%s", e.ui.prompts, e.ui.screen())
			}
		})
	}
}

// unsavedCertificates turns the installation into one from before the
// certificates switch: its configuration has no certificates.request.
func (e *env) unsavedCertificates() {
	e.t.Helper()
	st := e.settings()
	st.CertificatesRequest = ""
	data, err := st.Render()
	if err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(e.path(ConfigPath), data, 0o644); err != nil {
		e.t.Fatal(err)
	}
}

// An update of an installation without a saved certificates value asks
// once, or takes --certificates. Without either it saves nothing.
func TestUpdateSavesTheCertificatesSwitchWhenItHasNoValue(t *testing.T) {
	cases := []struct {
		name   string
		o      Options
		answer string
		want   string
		screen string
	}{
		{"asked, yes", Options{Lang: i18n.EN, Update: true, Interactive: true}, config.CertificatesRequestOn,
			config.CertificatesRequestOn, "! " + i18n.EN.S().CertificatesWarning},
		{"asked, no", Options{Lang: i18n.EN, Update: true, Interactive: true}, config.CertificatesRequestOff,
			config.CertificatesRequestOff, "✓ Certificates  no"},
		{"the flag", Options{Lang: i18n.EN, Update: true, Certificates: config.CertificatesRequestOn}, "",
			config.CertificatesRequestOn, "✓ Certificates  yes"},
		{"no terminal, no flag", Options{Lang: i18n.EN, Update: true}, "",
			"", i18n.EN.S().CertificatesUnsaved},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := installed(t)
			e.unsavedCertificates()
			if tc.answer != "" {
				e.ui.answers[QuestionCertificates] = []Answer{{Values: []string{tc.answer}}}
			}
			if err := Run(context.Background(), e.deps(), tc.o); err != nil {
				t.Fatalf("%v\n%s", err, e.ui.screen())
			}
			if got := e.settings().CertificatesRequest; got != tc.want {
				t.Fatalf("certificates.request %q, want %q", got, tc.want)
			}
			if tc.answer != "" && !slices.Equal(e.ui.asked, []QuestionID{QuestionCertificates}) {
				t.Fatalf("asked %v", e.ui.asked)
			}
			if !strings.Contains(e.ui.screen(), tc.screen) {
				t.Fatalf("the screen lacks %q:\n%s", tc.screen, e.ui.screen())
			}
		})
	}
}

// A saved value stays: an update asks nothing and ignores the flag.
func TestUpdateKeepsTheSavedCertificatesSwitch(t *testing.T) {
	e := installed(t)
	o := Options{Lang: i18n.EN, Update: true, Interactive: true, Certificates: config.CertificatesRequestOn}
	if err := Run(context.Background(), e.deps(), o); err != nil {
		t.Fatalf("%v\n%s", err, e.ui.screen())
	}
	if got := e.settings().CertificatesRequest; got != config.CertificatesRequestOff || len(e.ui.asked) != 0 {
		t.Fatalf("certificates.request %q, asked %v", got, e.ui.asked)
	}
}

// The broker does not answer with the new units: the old ones come back.
func TestAFailedUpdatePutsTheOldUnitsAndBinaryBack(t *testing.T) {
	e := installed(t)
	e.olderVersion()
	old := e.units()
	e.b.statusErr = &proto.Error{Code: proto.CodeBrokerDown, Message: "no answer"}
	err := Run(context.Background(), e.deps(), Options{Lang: i18n.EN, Update: true})
	wantError(t, err, proto.CodeBrokerDown)
	for name, want := range old {
		if got := e.units()[name]; got != want {
			t.Errorf("%s is not the unit that was there:\n%s", name, got)
		}
	}
	if got := e.mode(BinaryPath); got != 0o775 {
		t.Errorf("the binary has mode %v, want the mode that was there", got)
	}
	want := []string{"systemctl daemon-reload", restartUnits, "systemctl daemon-reload", restartUnits}
	if !slices.Equal(e.run.lines(), want) {
		t.Errorf("commands %v, want %v", e.run.lines(), want)
	}
	if !strings.Contains(e.ui.screen(), i18n.EN.S().NothingChanged) {
		t.Errorf("screen:\n%s", e.ui.screen())
	}
}

func TestUpdateNeedsAnInstallation(t *testing.T) {
	e := newEnv(t)
	err := Run(context.Background(), e.deps(), Options{Lang: i18n.EN, Update: true})
	wantError(t, err, proto.CodeNotSetUp)
	if len(e.files()) != 0 || len(e.run.calls) != 0 {
		t.Fatalf("files %v, commands %v", e.files(), e.run.lines())
	}
}

// An update installs nothing while another user can change a folder on
// the way to the binary.
func TestUpdateRefusesAFolderOfTheBinaryThatOthersCanChange(t *testing.T) {
	e := installed(t)
	e.olderVersion()
	old := e.units()
	e.chmod(filepath.Dir(BinaryPath), 0o777)
	err := Run(context.Background(), e.deps(), Options{Lang: i18n.EN, Update: true})
	wantError(t, err, proto.CodeInvalidArgument)
	if got := e.units()[ServiceUnit]; got != old[ServiceUnit] || len(e.run.calls) != 0 {
		t.Fatalf("commands %v, service unit:\n%s", e.run.lines(), got)
	}
}

func TestTheStateSaysThatTheUnitsAreOfAnOlderVersion(t *testing.T) {
	e := installed(t)
	want := "! " + i18n.EN.S().UnitsOutdated
	Run(context.Background(), e.deps(), Options{Lang: i18n.EN})
	if strings.Contains(e.ui.screen(), want) {
		t.Fatalf("a fresh installation gets the warning:\n%s", e.ui.screen())
	}
	e.olderVersion()
	e.ui = &fakeUI{answers: map[QuestionID][]Answer{}}
	Run(context.Background(), e.deps(), Options{Lang: i18n.EN})
	if !strings.Contains(e.ui.screen(), want) {
		t.Fatalf("no %q:\n%s", want, e.ui.screen())
	}
}

func TestDoctorComparesTheUnitsWithThoseOfThisVersion(t *testing.T) {
	s := i18n.EN.Sec()
	e := newEnv(t)
	e.configure(hereSettings(userAgent))
	if got := e.doctor(DoctorOptions{}).check(t, CheckUnits); got.State != StateOK {
		t.Fatalf("fresh units: %+v", got)
	}
	e.olderVersion()
	got := e.doctor(DoctorOptions{}).check(t, CheckUnits)
	if got.State != StateWarning || !strings.Contains(got.Text, ServiceUnit) || strings.Contains(got.Text, SocketUnit) {
		t.Fatalf("older service unit: %+v", got)
	}
	if got.Reason != s.UnitsWhy || got.Fix != s.UnitsFix {
		t.Errorf("reason %q, fix %q", got.Reason, got.Fix)
	}
	if err := os.Remove(e.path(filepath.Join(UnitDir, SocketUnit))); err != nil {
		t.Fatal(err)
	}
	got = e.doctor(DoctorOptions{}).check(t, CheckUnits)
	if got.State != StateWarning || !strings.Contains(got.Text, SocketUnit) {
		t.Fatalf("missing socket unit: %+v", got)
	}
}

// dropIn writes a file in a drop-in folder, as systemctl edit does.
func (e *env) dropIn(dir, folder, name string) string {
	e.t.Helper()
	path := e.path(filepath.Join(dir, folder, name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("[Service]\nProtectSystem=no\n"), modeUnit); err != nil {
		e.t.Fatal(err)
	}
	return path
}

// systemd adds the files of a drop-in folder to a unit. The unit file
// stays the one of this version, and the sandbox is another.
func TestDoctorWarnsAboutDropInsOfTheUnits(t *testing.T) {
	const (
		runDir     = "/run/systemd/system"
		controlDir = "/etc/systemd/system.control"
		override   = "override.conf"
	)
	cases := map[string]struct{ dir, folder string }{
		"the service, as systemctl edit writes it": {UnitDir, ServiceUnit + ".d"},
		"the caller socket":                        {UnitDir, SocketUnit + ".d"},
		"the admin socket":                         {UnitDir, AdminSocketUnit + ".d"},
		"until the next boot":                      {runDir, ServiceUnit + ".d"},
		"as systemctl set-property writes it":      {controlDir, ServiceUnit + ".d"},
		"all services that start with aeat-":       {UnitDir, "aeat-.service.d"},
		"all sockets that start with aeat-broker-": {runDir, "aeat-broker-.socket.d"},
		"every service":                            {UnitDir, "service.d"},
		"every socket":                             {runDir, "socket.d"},
		"the folder of the packages":               {"/usr/lib/systemd/system", ServiceUnit + ".d"},
		"the folder of local packages":             {"/usr/local/lib/systemd/system", SocketUnit + ".d"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.configure(hereSettings(userAgent))
			path := e.dropIn(tc.dir, tc.folder, override)
			r := e.doctor(DoctorOptions{})
			got := r.check(t, CheckDropIns)
			if got.State != StateWarning || !strings.Contains(got.Text, path) {
				t.Fatalf("drop-in %s: %+v", path, got)
			}
			if s := i18n.EN.Sec(); got.Reason != s.DropInsWhy || got.Fix != s.DropInsFix {
				t.Errorf("reason %q, fix %q", got.Reason, got.Fix)
			}
			if units := r.check(t, CheckUnits); units.State != StateOK {
				t.Errorf("the unit files are those of this version: %+v", units)
			}
		})
	}
}

func TestDoctorNamesEachDropInOnce(t *testing.T) {
	e := newEnv(t)
	e.configure(hereSettings(userAgent))
	// One folder holds for both sockets.
	shared := e.dropIn(UnitDir, "aeat-.socket.d", "10-shared.conf")
	other := e.dropIn(UnitDir, ServiceUnit+".d", "20-other.conf")
	got := e.doctor(DoctorOptions{}).check(t, CheckDropIns)
	if got.State != StateWarning || strings.Count(got.Text, shared) != 1 || strings.Count(got.Text, other) != 1 {
		t.Fatalf("two drop-ins: %+v", got)
	}
}

func TestDoctorFindsNoDropIn(t *testing.T) {
	cases := map[string]func(e *env){
		"no folder": func(*env) {},
		"an empty folder": func(e *env) {
			if err := os.MkdirAll(e.path(filepath.Join(UnitDir, ServiceUnit+".d")), 0o755); err != nil {
				e.t.Fatal(err)
			}
		},
		// systemd reads only the files that end in .conf.
		"a file that systemd does not read": func(e *env) { e.dropIn(UnitDir, ServiceUnit+".d", "override.conf.bak") },
		"a folder of another unit":          func(e *env) { e.dropIn(UnitDir, "aeat-brokerage.service.d", "override.conf") },
	}
	for name, prepare := range cases {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.configure(hereSettings(userAgent))
			prepare(e)
			if got := e.doctor(DoctorOptions{}).check(t, CheckDropIns); got.State != StateOK {
				t.Fatalf("%+v", got)
			}
		})
	}
}

// What doctor cannot read, it does not call clean.
func TestDoctorWarnsAboutADropInFolderItCannotRead(t *testing.T) {
	e := newEnv(t)
	e.configure(hereSettings(userAgent))
	// A file where the folder goes: the read fails for every user.
	if err := os.WriteFile(e.path(filepath.Join(UnitDir, ServiceUnit+".d")), nil, modeUnit); err != nil {
		t.Fatal(err)
	}
	got := e.doctor(DoctorOptions{}).check(t, CheckDropIns)
	if got.State != StateWarning || got.Fix == "" {
		t.Fatalf("%+v", got)
	}
}
