package setup

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/i18n"
	"github.com/uesteibar/aeat-cli/internal/keychain"
	"github.com/uesteibar/aeat-cli/internal/proto"
)

// macUpdatable is a Mac with a broker, aeat oldVersion installed by
// install.sh, and a release newVersion with the binary of macOS.
func macUpdatable(t *testing.T) (*env, *fakeReleases) {
	t.Helper()
	return macUpdatableAs(t, config.ApprovalAgent)
}

func macUpdatableAs(t *testing.T, approval string) (*env, *fakeReleases) {
	t.Helper()
	e := macInstalledAs(t, approval)
	e.put(BinaryPath, fakeBinary(oldVersion))
	e.put(MarkerPath, []byte(MarkerInstallSh+"\n"))
	src := &fakeReleases{name: "aeat_darwin_" + testArch}
	src.add(newVersion, fakeBinary(newVersion), "")
	return e, src
}

// keychainAnswer makes the keychain child that binary runs answer resp.
func (e *env) keychainAnswer(binary string, resp keychain.Response) {
	e.t.Helper()
	out, err := json.Marshal(resp)
	if err != nil {
		e.t.Fatal(err)
	}
	prefix := strings.Join([]string{cmdSudo, "-u", ServiceUser, "HOME=" + e.path(MacHomeDir), e.path(binary)}, " ")
	e.run.out[prefix] = append(out, '\n')
}

func (e *env) index(line string) int {
	return slices.IndexFunc(e.run.lines(), func(l string) bool { return strings.HasPrefix(l, line) })
}

func TestMacUpdateAuthorizesTheNewBinaryBeforeItRuns(t *testing.T) {
	e, src := macUpdatable(t)
	if _, err := e.selfUpdateOn(e.macDeps(), src, SelfUpdate{}, yes); err != nil {
		t.Fatalf("%v\n%s", err, e.ui.screen())
	}
	if got := string(e.read(BinaryPath)); got != string(fakeBinary(newVersion)) {
		t.Fatalf("installed binary %q", got)
	}
	reqs := e.keychainRequests()
	if len(reqs) != 2 {
		t.Fatalf("keychain requests %+v", reqs)
	}
	// Before: the installed binary lets itself and the new one sign. After
	// the self-test: the new one, and the previous one for --rollback.
	for i, want := range [][]string{
		{e.path(BinaryPath), e.path(stagedPath)},
		{e.path(BinaryPath), e.path(PreviousPath)},
	} {
		if reqs[i].Op != keychain.OpAllow || !slices.Equal(reqs[i].Apps, want) || len(reqs[i].Password) != 0 {
			t.Errorf("request %d: %+v, want allow %v", i, reqs[i], want)
		}
	}
	if first, setup := e.index(keychainCommandPrefix(e)), e.index(e.path(BinaryPath)+" --lang en setup --update"); first < 0 || setup < first {
		t.Fatalf("the new binary ran before it was authorized: %v", e.run.lines())
	}
	if e.b.selftests != 1 {
		t.Fatalf("self-tests %d", e.b.selftests)
	}
}

func TestMacUpdateWithAPasswordAtEachUse(t *testing.T) {
	e, src := macUpdatableAs(t, config.ApprovalHuman)
	_, err := e.selfUpdateOn(e.macDeps(), src, SelfUpdate{}, yes)
	wantError(t, err, proto.CodeInvalidArgument)
	if string(e.read(BinaryPath)) != string(fakeBinary(oldVersion)) || !strings.Contains(e.ui.screen(), i18n.EN.S().MacUpdateNeedsPw) {
		t.Fatalf("without a terminal it changed the binary, or did not say why:\n%s", e.ui.screen())
	}

	e.ui.passwords = []string{longPassword}
	if _, err := e.selfUpdateOn(e.macDeps(), src, SelfUpdate{}, Options{Yes: true, Interactive: true}); err != nil {
		t.Fatalf("%v\n%s", err, e.ui.screen())
	}
	want := keychain.PasswordFrom([]byte(longPassword), e.read(filepath.Join(MacStateDir, keychain.SaltFile)))
	reqs := e.keychainRequests()
	if len(reqs) != 2 {
		t.Fatalf("keychain requests %+v", reqs)
	}
	for _, r := range reqs {
		if string(r.Password) != string(want) {
			t.Fatalf("request %s without the password of the keychain", r.Op)
		}
	}
}

func TestMacUpdateStopsWhenTheInstalledBinaryIsNotAuthorized(t *testing.T) {
	refused := keychain.Response{Code: keychain.FailNotAuthorized, Error: "denied"}
	cases := []struct {
		name     string
		previous keychain.Response
		fix      string
	}{
		{"the previous binary is", keychain.Response{}, FixRollback},
		{"no binary is", refused, FixSetupCert},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e, src := macUpdatable(t)
			e.put(PreviousPath, fakeBinary("v0.0.9"))
			e.keychainAnswer(BinaryPath, refused)
			e.keychainAnswer(PreviousPath, tc.previous)
			_, err := e.selfUpdateOn(e.macDeps(), src, SelfUpdate{}, yes)
			wantError(t, err, CodeNotAuthorized)
			if string(e.read(BinaryPath)) != string(fakeBinary(oldVersion)) || string(e.read(PreviousPath)) != string(fakeBinary("v0.0.9")) {
				t.Fatal("a refused update changed the binaries")
			}
			screen := e.ui.screen()
			if !strings.Contains(screen, i18n.EN.S().MacNotAuthorized) || !strings.Contains(screen, tc.fix) {
				t.Fatalf("screen lacks the reason or %q:\n%s", tc.fix, screen)
			}
		})
	}
}

func TestMacRollbackRelabelsTheAccessList(t *testing.T) {
	e, _ := macUpdatable(t)
	e.put(BinaryPath, fakeBinary(newVersion))
	e.put(PreviousPath, fakeBinary(oldVersion))
	if _, err := RollBack(t.Context(), e.macDeps(), Options{Lang: i18n.EN, Yes: true}); err != nil {
		t.Fatalf("%v\n%s", err, e.ui.screen())
	}
	reqs := e.keychainRequests()
	if len(reqs) != 2 || reqs[0].Op != keychain.OpCheck || reqs[1].Op != keychain.OpAllow || !slices.Equal(reqs[1].Apps, []string{e.path(BinaryPath), e.path(PreviousPath)}) {
		t.Fatalf("keychain requests %+v", reqs)
	}
	if string(e.read(BinaryPath)) != string(fakeBinary(oldVersion)) || string(e.read(PreviousPath)) != string(fakeBinary(newVersion)) {
		t.Fatal("the binaries did not swap")
	}
}

// A binary copied over the installed one by hand may not use the key. The
// rollback does not keep it as aeat.previous, and the access list gets
// only the binary that comes back.
func TestMacRollbackDropsABinaryTheKeychainRefuses(t *testing.T) {
	e, _ := macUpdatable(t)
	e.put(BinaryPath, fakeBinary(newVersion))
	e.put(PreviousPath, fakeBinary(oldVersion))
	e.keychainByOp(func(req keychain.Request) keychain.Response {
		if req.Op == keychain.OpCheck {
			return keychain.Response{Code: keychain.FailNotAuthorized, Error: "denied"}
		}
		return keychain.Response{}
	})
	if _, err := RollBack(t.Context(), e.macDeps(), Options{Lang: i18n.EN, Yes: true}); err != nil {
		t.Fatalf("%v\n%s", err, e.ui.screen())
	}
	if string(e.read(BinaryPath)) != string(fakeBinary(oldVersion)) {
		t.Fatal("the previous binary is not back")
	}
	if e.exists(PreviousPath) {
		t.Fatalf("aeat.previous holds %q", e.read(PreviousPath))
	}
	reqs := e.keychainRequests()
	last := reqs[len(reqs)-1]
	if last.Op != keychain.OpAllow || !slices.Equal(last.Apps, []string{e.path(BinaryPath)}) {
		t.Fatalf("keychain requests %+v", reqs)
	}
}

func TestMacRollbackWithAPasswordAtEachUseNeedsATerminal(t *testing.T) {
	e, _ := macUpdatableAs(t, config.ApprovalHuman)
	e.put(BinaryPath, fakeBinary(newVersion))
	e.put(PreviousPath, fakeBinary(oldVersion))
	_, err := RollBack(t.Context(), e.macDeps(), Options{Lang: i18n.EN, Yes: true})
	wantError(t, err, proto.CodeInvalidArgument)
	if string(e.read(BinaryPath)) != string(fakeBinary(newVersion)) || string(e.read(PreviousPath)) != string(fakeBinary(oldVersion)) {
		t.Fatal("without a terminal the rollback changed the binaries")
	}
	if !strings.Contains(e.ui.screen(), i18n.EN.S().MacUpdateNeedsPw) {
		t.Fatalf("screen does not say why:\n%s", e.ui.screen())
	}
}
