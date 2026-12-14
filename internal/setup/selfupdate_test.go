package setup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/uesteibar/aeat-cli/internal/i18n"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/update"
)

const (
	oldVersion = "v0.1.0"
	newVersion = "v0.2.0"
	preVersion = "v0.3.0-pre.1"
	testArch   = "amd64"
)

// fakeBinary is a fake aeat: a file that holds what its --version prints.
func fakeBinary(version string) []byte { return []byte("aeat " + version + "\n") }

// fakeReleases is a release source that answers from memory.
type fakeReleases struct {
	name      string // the name of the binary asset; empty: binaryName()
	list      []update.Release
	files     map[string][]byte // by the URL of the asset
	err       error
	downloads []string
}

func (f *fakeReleases) Releases(context.Context) ([]update.Release, error) { return f.list, f.err }

func (f *fakeReleases) Download(_ context.Context, a update.Asset, limit int64) ([]byte, error) {
	f.downloads = append(f.downloads, a.Name)
	data, ok := f.files[a.URL]
	if !ok {
		return nil, update.ErrNotFound
	}
	if int64(len(data)) > limit {
		return nil, update.ErrTooLarge
	}
	return data, nil
}

func binaryName() string { return "aeat_linux_" + testArch }

// sums is SHA256SUMS for one binary.
func sums(bin []byte) []byte { return sumsOf(binaryName(), bin) }

func sumsOf(name string, bin []byte) []byte {
	h := sha256.Sum256(bin)
	return []byte(hex.EncodeToString(h[:]) + "  " + name + "\n")
}

// add publishes a release of bin.
func (f *fakeReleases) add(tag string, bin []byte, notes string) {
	if f.files == nil {
		f.files = map[string][]byte{}
	}
	name := f.name
	if name == "" {
		name = binaryName()
	}
	s := sumsOf(name, bin)
	files := map[string][]byte{name: bin, update.SumsFile: s}
	r := update.Release{Tag: tag, Prerelease: strings.Contains(tag, "-"), Notes: notes}
	for name, data := range files {
		url := "https://example.invalid/" + tag + "/" + name
		f.files[url] = data
		r.Assets = append(r.Assets, update.Asset{Name: name, Size: int64(len(data)), URL: url})
	}
	f.list = append(f.list, r)
}

// updatable is a machine with a broker, aeat oldVersion installed by
// install.sh, and a release newVersion.
func updatable(t *testing.T) (*env, *fakeReleases) {
	t.Helper()
	e := installed(t)
	e.put(BinaryPath, fakeBinary(oldVersion))
	e.put(MarkerPath, []byte(MarkerInstallSh+"\n"))
	src := &fakeReleases{}
	src.add(newVersion, fakeBinary(newVersion), "Better notices.")
	return e, src
}

func (e *env) put(p string, data []byte) {
	e.t.Helper()
	full := e.path(p)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(full, data, 0o755); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) has(p string) bool {
	_, err := os.Stat(e.path(p))
	return err == nil
}

func (e *env) selfUpdate(src *fakeReleases, u SelfUpdate, o Options) (SelfUpdated, error) {
	return e.selfUpdateOn(e.deps(), src, u, o)
}

func (e *env) selfUpdateOn(d Deps, src *fakeReleases, u SelfUpdate, o Options) (SelfUpdated, error) {
	if u.Installed == "" {
		u.Installed = oldVersion
	}
	u.Arch, u.Source = testArch, src
	if o.Lang == "" {
		o.Lang = i18n.EN
	}
	return RunSelfUpdate(context.Background(), d, o, u)
}

var yes = Options{Yes: true}

func TestUpdateInstallsAVerifiedRelease(t *testing.T) {
	e, src := updatable(t)
	res, err := e.selfUpdate(src, SelfUpdate{}, yes)
	if err != nil {
		t.Fatalf("%v\n%s", err, e.ui.screen())
	}
	if got := string(e.read(BinaryPath)); got != string(fakeBinary(newVersion)) {
		t.Fatalf("installed binary %q", got)
	}
	if got := string(e.read(PreviousPath)); got != string(fakeBinary(oldVersion)) {
		t.Fatalf("previous binary %q", got)
	}
	if e.mode(BinaryPath) != 0o755 || e.mode(PreviousPath) != 0o755 {
		t.Fatalf("modes %v %v", e.mode(BinaryPath), e.mode(PreviousPath))
	}
	if e.run.ran(e.path(BinaryPath)+" --lang en setup --update") == nil {
		t.Fatalf("setup --update of the new binary did not run: %v", e.run.lines())
	}
	if e.b.selftests != 1 {
		t.Fatalf("self-tests %d, want 1", e.b.selftests)
	}
	want := SelfUpdated{From: oldVersion, To: newVersion, Changed: true, Channel: update.Stable}
	if res != want {
		t.Fatalf("result %+v, want %+v", res, want)
	}
	if strings.Contains(strings.Join(e.files(), " "), stagedName) {
		t.Fatalf("the staged binary stayed: %v", e.files())
	}
}

func TestUpdateShowsTheNotesWithoutEscapesAndTheChange(t *testing.T) {
	e, src := updatable(t)
	src.list[0].Notes = "\x1b]8;;https://evil.example\x07Fixes\x1b[31m red\x1b[0m\nline two"
	if _, err := e.selfUpdate(src, SelfUpdate{}, yes); err != nil {
		t.Fatal(err)
	}
	screen := e.ui.screen()
	if strings.ContainsRune(screen, 0x1b) || strings.ContainsRune(screen, 0x07) {
		t.Fatalf("escape sequences on the screen: %q", screen)
	}
	for _, want := range []string{"Fixes red", "line two", "Version: " + oldVersion + " → " + newVersion} {
		if !strings.Contains(screen, want) {
			t.Fatalf("screen lacks %q:\n%s", want, screen)
		}
	}
}

func TestUpdateAsksAndStopsAtNo(t *testing.T) {
	e, src := updatable(t)
	e.ui.answers[QuestionUpdate] = []Answer{{Yes: false}}
	_, err := e.selfUpdate(src, SelfUpdate{}, Options{Interactive: true})
	wantError(t, err, CodeDeclined)
	if q := e.ui.questions[0]; q.Kind != AskConfirm || q.DefaultYes || q.Text != "Update?" {
		t.Fatalf("question %+v", q)
	}
	if string(e.read(BinaryPath)) != string(fakeBinary(oldVersion)) || e.has(PreviousPath) {
		t.Fatal("a declined update changed the binary")
	}
}

func TestUpdateWithoutTerminalNeedsYes(t *testing.T) {
	e, src := updatable(t)
	_, err := e.selfUpdate(src, SelfUpdate{}, Options{})
	wantError(t, err, proto.CodeInvalidArgument)
	if len(e.ui.asked) != 0 || string(e.read(BinaryPath)) != string(fakeBinary(oldVersion)) {
		t.Fatal("it asked or changed the binary")
	}
}

func TestUpdateRefusesWhatFailsItsCheck(t *testing.T) {
	cases := []struct {
		name   string
		change func(src *fakeReleases)
		want   error
	}{
		{"a binary that is not the one SHA256SUMS lists", func(src *fakeReleases) {
			for url := range src.files {
				if strings.HasSuffix(url, binaryName()) {
					src.files[url] = fakeBinary("v6.6.6")
				}
			}
		}, update.ErrHashMismatch},
		{"SHA256SUMS does not list the binary", func(src *fakeReleases) {
			for url := range src.files {
				if strings.HasSuffix(url, "/"+update.SumsFile) {
					src.files[url] = []byte(strings.Repeat("0", 64) + "  other\n")
				}
			}
		}, update.ErrNotListed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e, src := updatable(t)
			tc.change(src)
			_, err := e.selfUpdate(src, SelfUpdate{}, yes)
			wantError(t, err, CodeUnverified)
			if !errors.Is(err, tc.want) {
				t.Fatalf("error %v, want %v", err, tc.want)
			}
			if string(e.read(BinaryPath)) != string(fakeBinary(oldVersion)) || e.has(PreviousPath) || e.has(stagedPath) {
				t.Fatalf("a refused download left a change: %v", e.files())
			}
			if e.b.selftests != 0 || len(e.run.calls) != 0 {
				t.Fatalf("it ran something: %v", e.run.lines())
			}
		})
	}
}

func TestUpdateRefusesABinaryOfAnotherVersion(t *testing.T) {
	e, src := updatable(t)
	src.list, src.files = nil, nil
	src.add(newVersion, fakeBinary("v0.9.0"), "")
	_, err := e.selfUpdate(src, SelfUpdate{}, yes)
	wantError(t, err, CodeUnverified)
	if string(e.read(BinaryPath)) != string(fakeBinary(oldVersion)) || e.has(stagedPath) {
		t.Fatal("the binary changed")
	}
}

func TestUpdateSaysUpToDateWithoutADownload(t *testing.T) {
	for _, installed := range []string{newVersion, newVersion + "-3-gabc1234", "v0.4.0"} {
		e, src := updatable(t)
		res, err := e.selfUpdate(src, SelfUpdate{Installed: installed}, yes)
		if err != nil || res.Changed || len(src.downloads) != 0 {
			t.Fatalf("%s: %v, %+v, downloads %v", installed, err, res, src.downloads)
		}
		if !strings.Contains(e.ui.screen(), "is the newest version of the stable channel") {
			t.Fatalf("%s: %s", installed, e.ui.screen())
		}
	}
}

func TestUpdateCheckTellsAndChangesNothing(t *testing.T) {
	e, src := updatable(t)
	e.put(MarkerPath, []byte("dpkg\n")) // --check needs no marker
	res, err := e.selfUpdate(src, SelfUpdate{Check: true}, Options{})
	if err != nil || res.Changed || res.To != newVersion || len(src.downloads) != 0 {
		t.Fatalf("%v, %+v, downloads %v", err, res, src.downloads)
	}
	if !strings.Contains(e.ui.screen(), "A new version is out: "+newVersion) {
		t.Fatal(e.ui.screen())
	}
}

func TestUpdateChannels(t *testing.T) {
	e, src := updatable(t)
	src.add(preVersion, fakeBinary(preVersion), "")
	res, err := e.selfUpdate(src, SelfUpdate{Check: true}, Options{})
	if err != nil || res.To != newVersion || res.Channel != update.Stable {
		t.Fatalf("stable: %v %+v", err, res)
	}
	res, err = e.selfUpdate(src, SelfUpdate{Channel: update.Pre}, yes)
	if err != nil || res.To != preVersion {
		t.Fatalf("pre: %v %+v\n%s", err, res, e.ui.screen())
	}
	st, err := update.LoadSettings(e.path(update.SettingsPath))
	if err != nil || st.Channel != update.Pre {
		t.Fatalf("saved %+v %v", st, err)
	}
	// A pre-release installed follows pre-releases by default.
	e2, src2 := updatable(t)
	src2.add(preVersion, fakeBinary(preVersion), "")
	res, err = e2.selfUpdate(src2, SelfUpdate{Installed: "v0.2.0-pre.4", Check: true}, Options{})
	if err != nil || res.To != preVersion || res.Channel != update.Pre {
		t.Fatalf("default for a pre-release: %v %+v", err, res)
	}
}

// --channel is kept when the update goes on, or when there is nothing newer
// to install on it; an update the user stops leaves the machine's choice.
func TestUpdateKeepsTheChannelOnlyWhenTheUpdateGoesOn(t *testing.T) {
	saved := func(e *env) update.Channel {
		t.Helper()
		st, err := update.LoadSettings(e.path(update.SettingsPath))
		if err != nil {
			t.Fatal(err)
		}
		return st.Channel
	}
	e, src := updatable(t)
	src.add(preVersion, fakeBinary(preVersion), "")
	e.ui.answers[QuestionUpdate] = []Answer{{Yes: false}}
	_, err := e.selfUpdate(src, SelfUpdate{Channel: update.Pre}, Options{Interactive: true})
	wantError(t, err, CodeDeclined)
	_, err = e.selfUpdate(src, SelfUpdate{Channel: update.Pre}, Options{})
	wantError(t, err, proto.CodeInvalidArgument)
	if got := saved(e); got != "" {
		t.Fatalf("an update that did not go on saved the channel %q", got)
	}

	e, src = updatable(t)
	if _, err := e.selfUpdate(src, SelfUpdate{Installed: newVersion, Channel: update.Stable}, Options{}); err != nil {
		t.Fatalf("%v\n%s", err, e.ui.screen())
	}
	if got := saved(e); got != update.Stable {
		t.Fatalf("up to date: saved %q", got)
	}
}

func TestUpdateToANamedVersion(t *testing.T) {
	e, src := updatable(t)
	src.add(preVersion, fakeBinary(preVersion), "")
	_, err := e.selfUpdate(src, SelfUpdate{Version: "v0.9.9"}, yes)
	wantError(t, err, CodeInvalidRelease)
	// A pre-release by name, outside the stable channel.
	res, err := e.selfUpdate(src, SelfUpdate{Version: preVersion}, yes)
	if err != nil || res.To != preVersion || string(e.read(BinaryPath)) != string(fakeBinary(preVersion)) {
		t.Fatalf("%v %+v", err, res)
	}
	// An older version by name: the way back to a known release.
	res, err = e.selfUpdate(src, SelfUpdate{Installed: preVersion, Version: newVersion}, yes)
	if err != nil || res.To != newVersion || string(e.read(BinaryPath)) != string(fakeBinary(newVersion)) {
		t.Fatalf("%v %+v", err, res)
	}
}

func TestUpdateGoesBackWhenTheSelftestFails(t *testing.T) {
	e, src := updatable(t)
	e.b.selftestErr = proto.Errorf(proto.CodeInternal, "broken broker")
	e.b.onSelftest = func() {
		if e.b.selftests == 2 {
			e.b.selftestErr = nil
		}
	}
	_, err := e.selfUpdate(src, SelfUpdate{}, yes)
	wantError(t, err, CodeRolledBack)
	if string(e.read(BinaryPath)) != string(fakeBinary(oldVersion)) {
		t.Fatalf("binary %q after the rollback", e.read(BinaryPath))
	}
	setups := 0
	for _, l := range e.run.lines() {
		if l == e.path(BinaryPath)+" --lang en setup --update" {
			setups++
		}
	}
	if setups != 2 || e.b.selftests != 2 {
		t.Fatalf("setup --update ran %d times, self-test %d times", setups, e.b.selftests)
	}
	if !strings.Contains(e.ui.screen(), "The self-test failed (") || !strings.Contains(e.ui.screen(), "aeat "+oldVersion+" is back.") {
		t.Fatal(e.ui.screen())
	}
}

func TestUpdateGoesBackWhenSetupFails(t *testing.T) {
	e, src := updatable(t)
	e.run.failOnce = map[string]error{e.path(BinaryPath) + " --lang en setup --update": errors.New("units")}
	_, err := e.selfUpdate(src, SelfUpdate{}, yes)
	wantError(t, err, CodeRolledBack)
	// The self-test ran once: on the old binary, after it was back.
	if string(e.read(BinaryPath)) != string(fakeBinary(oldVersion)) || e.b.selftests != 1 {
		t.Fatalf("binary %q, self-tests %d", e.read(BinaryPath), e.b.selftests)
	}
	if !strings.Contains(e.ui.screen(), "setup --update failed (") {
		t.Fatal(e.ui.screen())
	}
}

func TestUpdateOnAMachineWithoutBroker(t *testing.T) {
	e := newEnv(t)
	e.put(BinaryPath, fakeBinary(oldVersion))
	e.put(MarkerPath, []byte(MarkerInstallSh+"\n"))
	src := &fakeReleases{}
	src.add(newVersion, fakeBinary(newVersion), "")
	if _, err := e.selfUpdate(src, SelfUpdate{}, yes); err != nil {
		t.Fatalf("%v\n%s", err, e.ui.screen())
	}
	if e.b.selftests != 0 || e.run.ran(e.path(BinaryPath)+" --lang en setup") != nil {
		t.Fatalf("it touched a broker: %v", e.run.lines())
	}
	if string(e.read(BinaryPath)) != string(fakeBinary(newVersion)) {
		t.Fatal("not installed")
	}
}

func TestUpdateNeedsAnInstallByInstallSh(t *testing.T) {
	t.Run("an aeat from a package, not in /usr/local/bin", func(t *testing.T) {
		e, src := updatable(t)
		for _, p := range []string{BinaryPath, MarkerPath} {
			if err := os.Remove(e.path(p)); err != nil {
				t.Fatal(err)
			}
		}
		_, err := e.selfUpdate(src, SelfUpdate{}, yes)
		wantError(t, err, proto.CodeInvalidArgument)
		if !strings.Contains(e.ui.screen(), "→ update it with your package manager") || len(src.downloads) != 0 {
			t.Fatal(e.ui.screen())
		}
	})
	t.Run("an old install by install.sh, with no marker", func(t *testing.T) {
		e, src := updatable(t)
		if err := os.Remove(e.path(MarkerPath)); err != nil {
			t.Fatal(err)
		}
		if _, err := e.selfUpdate(src, SelfUpdate{}, yes); err != nil {
			t.Fatalf("%v\n%s", err, e.ui.screen())
		}
		if string(e.read(MarkerPath)) != MarkerInstallSh+"\n" {
			t.Fatal("no marker")
		}
	})
	t.Run("an old install with no marker, and a download that fails its check", func(t *testing.T) {
		e, src := updatable(t)
		if err := os.Remove(e.path(MarkerPath)); err != nil {
			t.Fatal(err)
		}
		src.files["https://example.invalid/"+newVersion+"/"+update.SumsFile] = []byte("tampered")
		_, err := e.selfUpdate(src, SelfUpdate{}, yes)
		wantError(t, err, CodeUnverified)
		if e.has(MarkerPath) {
			t.Fatal("a failed update wrote the marker")
		}
	})
	t.Run("no marker and a binary of another user", func(t *testing.T) {
		e, src := updatable(t)
		if err := os.Remove(e.path(MarkerPath)); err != nil {
			t.Fatal(err)
		}
		e.owner = stranger()
		_, err := e.selfUpdate(src, SelfUpdate{}, yes)
		wantError(t, err, proto.CodeInvalidArgument)
	})
}

// The marker of install.sh says nothing about who can change the binary:
// update and rollback check the binary itself before they read or run it.
func TestUpdateAndRollbackCheckTheInstalledBinary(t *testing.T) {
	spoil := map[string]func(e *env){
		"a link": func(e *env) {
			target := filepath.Join(e.t.TempDir(), "aeat")
			if err := os.WriteFile(target, fakeBinary(oldVersion), 0o755); err != nil {
				e.t.Fatal(err)
			}
			if err := os.Remove(e.path(BinaryPath)); err != nil {
				e.t.Fatal(err)
			}
			if err := os.Symlink(target, e.path(BinaryPath)); err != nil {
				e.t.Fatal(err)
			}
		},
		"writable by others": func(e *env) {
			if err := os.Chmod(e.path(BinaryPath), 0o777); err != nil {
				e.t.Fatal(err)
			}
		},
	}
	for name, spoil := range spoil {
		t.Run("update, "+name, func(t *testing.T) {
			e, src := updatable(t)
			spoil(e)
			_, err := e.selfUpdate(src, SelfUpdate{}, yes)
			wantError(t, err, proto.CodeInvalidArgument)
			if len(src.downloads) != 0 || len(e.run.calls) != 0 {
				t.Fatalf("it went on: downloads %v, calls %v", src.downloads, e.run.lines())
			}
			if !strings.Contains(e.ui.screen(), e.path(BinaryPath)) {
				t.Fatal(e.ui.screen())
			}
		})
		t.Run("rollback, "+name, func(t *testing.T) {
			e, src := updatable(t)
			if _, err := e.selfUpdate(src, SelfUpdate{}, yes); err != nil {
				t.Fatal(err)
			}
			e.run.calls = nil
			spoil(e)
			_, err := RollBack(context.Background(), e.deps(), Options{Lang: i18n.EN, Yes: true})
			wantError(t, err, proto.CodeInvalidArgument)
			if len(e.run.calls) != 0 || string(e.read(PreviousPath)) != string(fakeBinary(oldVersion)) {
				t.Fatalf("it went on: calls %v", e.run.lines())
			}
		})
	}
}

func TestUpdateFromAFolder(t *testing.T) {
	e, src := updatable(t)
	dir := t.TempDir()
	bin := fakeBinary(newVersion)
	s := sums(bin)
	for name, data := range map[string][]byte{binaryName(): bin, update.SumsFile: s} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	src.err = errors.New("no network")
	res, err := e.selfUpdate(src, SelfUpdate{From: dir}, yes)
	if err != nil || res.To != newVersion || string(e.read(BinaryPath)) != string(bin) {
		t.Fatalf("%v %+v\n%s", err, res, e.ui.screen())
	}
	// The same folder again: not newer.
	_, err = e.selfUpdate(src, SelfUpdate{From: dir, Installed: newVersion}, yes)
	wantError(t, err, CodeInvalidRelease)
}

func TestRollbackByHand(t *testing.T) {
	e, src := updatable(t)
	if _, err := e.selfUpdate(src, SelfUpdate{}, yes); err != nil {
		t.Fatal(err)
	}
	e.b.selftests = 0
	res, err := RollBack(context.Background(), e.deps(), Options{Lang: i18n.EN, Yes: true})
	if err != nil || res.To != oldVersion || !res.Changed {
		t.Fatalf("%v %+v\n%s", err, res, e.ui.screen())
	}
	if string(e.read(BinaryPath)) != string(fakeBinary(oldVersion)) || e.b.selftests != 1 {
		t.Fatal("the old binary is not back, or no self-test")
	}
	// The version it left is the previous one now.
	if string(e.read(PreviousPath)) != string(fakeBinary(newVersion)) {
		t.Fatal("the version left is not kept")
	}
}

func TestSetUpdateCheck(t *testing.T) {
	e := newEnv(t) // a machine with the CLI only can turn it off too
	ctx, o := context.Background(), Options{Lang: i18n.EN}
	if err := SetUpdateCheck(ctx, e.deps(), o, UpdateCheckOff); err != nil {
		t.Fatal(err)
	}
	st, err := update.LoadSettings(e.path(update.SettingsPath))
	if err != nil || st.Check == nil || *st.Check {
		t.Fatalf("off: %+v %v", st, err)
	}
	if err := SetUpdateCheck(ctx, e.deps(), o, UpdateCheckOn); err != nil {
		t.Fatal(err)
	}
	if st, _ = update.LoadSettings(e.path(update.SettingsPath)); st.Check == nil || !*st.Check {
		t.Fatalf("on: %+v", st)
	}
	wantError(t, SetUpdateCheck(ctx, e.deps(), o, "maybe"), proto.CodeInvalidArgument)
}

func TestRollbackNeedsAPreviousVersion(t *testing.T) {
	e, _ := updatable(t)
	_, err := RollBack(context.Background(), e.deps(), Options{Lang: i18n.EN, Yes: true})
	wantError(t, err, proto.CodeInvalidArgument)
	if !strings.Contains(e.ui.screen(), "no previous version") {
		t.Fatal(e.ui.screen())
	}
}

func TestUpdateAndRollbackRefuseWritableLibDir(t *testing.T) {
	t.Run("update refuses writable LibDir", func(t *testing.T) {
		e, src := updatable(t)
		if err := os.Chmod(e.path(LibDir), 0o777); err != nil {
			t.Fatal(err)
		}
		_, err := e.selfUpdate(src, SelfUpdate{}, yes)
		wantError(t, err, proto.CodeInvalidArgument)
		if len(e.run.calls) != 0 || string(e.read(BinaryPath)) != string(fakeBinary(oldVersion)) {
			t.Fatalf("update ran or changed binary: calls=%v", e.run.lines())
		}
	})
	t.Run("update refuses writable parent of LibDir", func(t *testing.T) {
		e, src := updatable(t)
		if err := os.Chmod(filepath.Dir(e.path(LibDir)), 0o777); err != nil {
			t.Fatal(err)
		}
		_, err := e.selfUpdate(src, SelfUpdate{}, yes)
		wantError(t, err, proto.CodeInvalidArgument)
	})
	t.Run("rollback refuses planted previous with writable LibDir", func(t *testing.T) {
		e := installed(t)
		e.put(BinaryPath, fakeBinary(oldVersion))
		e.put(PreviousPath, fakeBinary("v9.9.9-evil"))
		e.put(MarkerPath, []byte(MarkerInstallSh+"\n"))
		if err := os.Chmod(e.path(LibDir), 0o777); err != nil {
			t.Fatal(err)
		}
		_, err := RollBack(context.Background(), e.deps(), Options{Lang: i18n.EN, Yes: true})
		wantError(t, err, proto.CodeInvalidArgument)
		if len(e.run.calls) != 0 || string(e.read(BinaryPath)) != string(fakeBinary(oldVersion)) {
			t.Fatalf("rollback ran or installed planted binary: calls=%v", e.run.lines())
		}
	})
}

func TestUpdateRollsBackWhenWriteMarkerFails(t *testing.T) {
	e, src := updatable(t)
	// Plant a directory at MarkerPath right when setup --update runs so
	// writeMarker fails after activation.
	e.run.answer = func(line string, _ []byte) []byte {
		if strings.HasSuffix(line, " setup --update") {
			_ = os.Remove(e.path(MarkerPath))
			_ = os.Mkdir(e.path(MarkerPath), 0o755)
		}
		return nil
	}
	_, err := e.selfUpdate(src, SelfUpdate{}, yes)
	wantError(t, err, CodeRolledBack)
	if string(e.read(BinaryPath)) != string(fakeBinary(oldVersion)) {
		t.Fatalf("binary %q after writeMarker failure, want rollback to %s", e.read(BinaryPath), oldVersion)
	}
}
