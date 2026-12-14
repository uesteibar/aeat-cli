package setup

import (
	"context"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/uesteibar/aeat-cli/internal/broker"
	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/fakeaeat/testpki"
	"github.com/uesteibar/aeat-cli/internal/i18n"
	"github.com/uesteibar/aeat-cli/internal/keychain"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/system"
)

const fileVaultOn = "FileVault is On.\n"

// newMacEnv is a Mac: no systemd and no TPM, FileVault on, an RSA
// certificate, and a keychain child that succeeds.
func newMacEnv(t *testing.T) *env {
	t.Helper()
	e := newEnv(t)
	e.m.systemd = 0
	e.m.tpm = os.ErrNotExist
	e.m.groups = nil
	e.m.risks = nil
	e.cert, e.certData = e.newCertKey(testNow.AddDate(2, 0, 0), testpki.RSA)
	e.run.out = map[string][]byte{
		cmdFdesetup + " status":  []byte(fileVaultOn),
		keychainCommandPrefix(e): []byte("{}\n"),
	}
	return e
}

func (e *env) macDeps() Deps {
	d := e.deps()
	d.OS = OSDarwin
	owner := d.Owner
	d.ServiceOwner = &owner
	d.StartWait = time.Millisecond
	return d
}

func keychainCommandPrefix(e *env) string {
	return strings.Join([]string{cmdSudo, "-u", ServiceUser, "HOME=" + e.path(MacHomeDir), e.path(BinaryPath)}, " ")
}

// keychainRequests are the requests that setup sent to the keychain child.
func (e *env) keychainRequests() []keychain.Request {
	e.t.Helper()
	var out []keychain.Request
	for _, c := range e.run.calls {
		if !strings.HasPrefix(c.line, keychainCommandPrefix(e)) {
			continue
		}
		if !strings.HasSuffix(c.line, strings.Join(keychain.Command, " ")) {
			e.t.Fatalf("keychain child %q", c.line)
		}
		var req keychain.Request
		if err := json.Unmarshal(c.stdin, &req); err != nil {
			e.t.Fatal(err)
		}
		out = append(out, req)
	}
	return out
}

func TestMacSetupInstallsTheLaunchDaemon(t *testing.T) {
	e := newMacEnv(t)
	if err := Run(context.Background(), e.macDeps(), e.flags()); err != nil {
		t.Fatalf("%v\n%s", err, e.ui.screen())
	}
	for _, c := range e.run.lines() {
		if strings.HasPrefix(c, cmdSystemctl) || strings.HasPrefix(c, cmdSystemdCreds) || strings.HasPrefix(c, cmdGroupadd) {
			t.Errorf("a Mac ran %q", c)
		}
	}
	for _, want := range []string{
		system.CmdDscl + " . -create /Groups/" + ServiceUser + " PrimaryGroupID ",
		system.CmdDscl + " . -create /Users/" + ServiceUser + " UserShell /usr/bin/false",
		system.CmdDscl + " . -create /Users/" + ServiceUser + " IsHidden 1",
		system.CmdDscl + " . -create /Groups/" + GroupName + " PrimaryGroupID ",
		cmdDseditgroup + " -o edit -a " + userAgent + " -t user " + GroupName,
		cmdTmutil + " addexclusion -p " + e.path(MacStateDir),
		cmdChown + " -h " + ServiceUser + ":" + ServiceUser + " " + e.path(MacStateDir),
		cmdChown + " -h " + ServiceUser + ":" + ServiceUser + " " + e.path(MacHomeDir),
		cmdChown + " -h " + ServiceUser + ":" + GroupName + " " + e.path(MacSocketDir),
		cmdLaunchctl + " bootstrap system " + e.path(DaemonPlist),
	} {
		if e.run.ran(want) == nil {
			t.Errorf("did not run %q:\n%s", want, strings.Join(e.run.lines(), "\n"))
		}
	}
	lines := e.run.lines()
	chownHome := slices.Index(lines, cmdChown+" -h "+ServiceUser+":"+ServiceUser+" "+e.path(MacHomeDir))
	chownState := slices.Index(lines, cmdChown+" -h "+ServiceUser+":"+ServiceUser+" "+e.path(MacStateDir))
	if chownHome < 0 || chownState < chownHome {
		t.Errorf("the state folder went to %s before root made the home folder in it:\n%s", ServiceUser, strings.Join(lines, "\n"))
	}
	for _, c := range lines {
		if strings.Contains(c, "chown -R") {
			t.Errorf("must never run chown -R: %q", c)
		}
		if strings.HasPrefix(c, cmdChown) && (strings.Contains(c, keychain.ChainFile) || strings.Contains(c, keychain.PasswordFile) || strings.Contains(c, keychain.SaltFile)) {
			t.Errorf("must never chown files by path inside MacStateDir: %q", c)
		}
	}

	reqs := e.keychainRequests()
	if len(reqs) != 1 {
		t.Fatalf("%d keychain requests, want 1", len(reqs))
	}
	req := reqs[0]
	if req.Op != keychain.OpCreate || req.Dir != e.path(MacStateDir) || len(req.Apps) != 1 || req.Apps[0] != e.path(BinaryPath) {
		t.Fatalf("request op %q dir %q apps %q", req.Op, req.Dir, req.Apps)
	}
	if string(req.Password) != string(e.read(filepath.Join(MacStateDir, keychain.PasswordFile))) || len(req.Password) < 32 {
		t.Fatal("the keychain password is not the one in the password file")
	}
	block, _ := pem.Decode(req.Key)
	if block == nil {
		t.Fatal("the key is not PEM")
	}
	key, err := x509.ParsePKCS1PrivateKey(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(req.Certificate)
	if err != nil || !key.PublicKey.Equal(leaf.PublicKey.(*rsa.PublicKey)) {
		t.Fatalf("the certificate does not match the key: %v", err)
	}
	chain, err := keychain.DecodeChain(e.read(filepath.Join(MacStateDir, keychain.ChainFile)))
	if err != nil || !chain[0].Equal(leaf) {
		t.Fatalf("chain file: %v", err)
	}
	for p, want := range map[string]os.FileMode{
		MacStateDir: 0o700, MacHomeDir: 0o700, MacSocketDir: 0o750,
		filepath.Join(MacStateDir, keychain.PasswordFile): 0o600,
		filepath.Join(MacStateDir, keychain.ChainFile):    0o600,
		DaemonPlist: 0o644, ConfigPath: 0o644, BinaryPath: 0o755,
	} {
		if got := e.mode(p); got != want {
			t.Errorf("%s: mode %v, want %v", p, got, want)
		}
	}

	plist := string(e.read(DaemonPlist))
	for _, want := range []string{
		"<key>Label</key>\n\t<string>" + DaemonLabel + "</string>",
		"<key>UserName</key>\n\t<string>" + ServiceUser + "</string>",
		"<string>" + BinaryPath + "</string>\n\t\t<string>broker</string>\n\t\t<string>run</string>",
		"<key>" + broker.EnvState + "</key>\n\t\t<string>" + MacStateDir + "</string>",
		"<key>StandardErrorPath</key>\n\t<string>" + MacLogPath + "</string>",
	} {
		if !strings.Contains(plist, want) {
			t.Errorf("the plist lacks %q:\n%s", want, plist)
		}
	}

	st := e.settings()
	if st.KeyStorage != config.KeyStorageKeychain || st.Approval == config.ApprovalHuman {
		t.Fatalf("key storage %q approval %q", st.KeyStorage, st.Approval)
	}
	if e.b.selftests != 1 {
		t.Fatalf("%d selftests", e.b.selftests)
	}
	if _, err := os.Stat(e.cert); !os.IsNotExist(err) {
		t.Fatalf("the .p12 is still there: %v", err)
	}
	screen := e.ui.screen()
	for _, want := range []string{"FileVault activado", "✓ " + i18n.ES.S().KeyInKeychain} {
		if !strings.Contains(screen, want) {
			t.Errorf("the screen lacks %q:\n%s", want, screen)
		}
	}
}

func TestMacSetupHumanApprovalNeedsSixteenCharacters(t *testing.T) {
	const long = "una frase de dieciséis o más"
	e := newMacEnv(t)
	e.ui.passwords = []string{"doce letras!", long, long, certPassword}
	o := e.flags()
	o.Approval = config.ApprovalHuman
	if err := Run(context.Background(), e.macDeps(), o); err != nil {
		t.Fatalf("%v\n%s", err, e.ui.screen())
	}
	const reason = "En macOS esta contraseña cifra también el archivo del llavero, así que necesita al menos 16 caracteres."
	if q := e.ui.secrets[0]; q.Rule != reason {
		t.Fatalf("no reason for the minimum: %+v", q)
	}
	salt := e.read(filepath.Join(MacStateDir, keychain.SaltFile))
	reqs := e.keychainRequests()
	if len(reqs) != 1 || string(reqs[0].Password) != string(keychain.PasswordFrom([]byte(long), salt)) {
		t.Fatal("the keychain password does not come from the password and the salt")
	}
	if _, err := os.Stat(e.path(filepath.Join(MacStateDir, keychain.PasswordFile))); !os.IsNotExist(err) {
		t.Fatalf("a password file with approval on each use: %v", err)
	}
	if st := e.settings(); st.Approval != config.ApprovalHuman {
		t.Fatalf("approval %q", st.Approval)
	}
	if len(e.b.approvals) == 0 || e.b.approvals[0] == nil || e.b.approvals[0].Password != long {
		t.Fatal("the self-test did not carry the password")
	}
}

// macOS has no /dev/shm: the warning about a .p12 on disk says what the
// copies are without sending the person to a folder that is not there.
func TestMacSetupWarnsOfACertificateOnDiskWithoutDevShm(t *testing.T) {
	e := newMacEnv(t)
	e.m.fs = system.FileSystem{Name: "apfs"}
	if err := Run(context.Background(), e.macDeps(), e.flags()); err != nil {
		t.Fatalf("%v\n%s", err, e.ui.screen())
	}
	screen := e.ui.screen()
	if !strings.Contains(screen, "está en disco (apfs)") || strings.Contains(screen, "/dev/shm") {
		t.Fatalf("want the on-disk warning without /dev/shm:\n%s", screen)
	}
}

func TestMacSetupRefusesWhatNeedsLinux(t *testing.T) {
	t.Run("a dedicated device", func(t *testing.T) {
		e := newMacEnv(t)
		o := e.flags()
		o.Location, o.Callers, o.Listen = LocationDedicated, nil, "0.0.0.0:9443"
		wantError(t, Run(context.Background(), e.macDeps(), o), "invalid_argument")
		if !strings.Contains(e.ui.screen(), "un dispositivo dedicado necesita Linux") {
			t.Fatalf("screen:\n%s", e.ui.screen())
		}
	})
	t.Run("a key that is not RSA", func(t *testing.T) {
		e := newMacEnv(t)
		e.cert, e.certData = e.newCert(testNow.AddDate(2, 0, 0))
		wantError(t, Run(context.Background(), e.macDeps(), e.flags()), "invalid_argument")
		if !strings.Contains(e.ui.screen(), "En macOS la clave debe ser RSA") || !e.certKept() {
			t.Fatalf("screen:\n%s", e.ui.screen())
		}
		if len(e.keychainRequests()) != 0 {
			t.Fatal("an ECDSA key reached the keychain")
		}
	})
}

// macInstalled is a Mac after a scripted setup, with a fresh screen and
// command log, and the accounts that setup created.
func macInstalled(t *testing.T) *env { t.Helper(); return macInstalledAs(t, config.ApprovalAgent) }

// longPassword is a password at each use that macOS accepts.
const longPassword = "una frase de dieciséis o más"

// macInstalledAs is macInstalled with approval; a password at each use
// is longPassword.
func macInstalledAs(t *testing.T, approval string) *env {
	t.Helper()
	e := newMacEnv(t)
	o := e.flags()
	if approval == config.ApprovalHuman {
		o.Approval = approval
		e.ui.passwords = []string{longPassword, longPassword, certPassword}
	}
	if err := Run(context.Background(), e.macDeps(), o); err != nil {
		t.Fatalf("%v\n%s", err, e.ui.screen())
	}
	e.m.users = append(e.m.users, system.User{Name: ServiceUser, UID: serviceIDMin, GID: serviceIDMin, Home: serviceHome, Shell: serviceShell})
	e.m.groups = []system.Group{
		{Name: ServiceUser, GID: serviceIDMin},
		{Name: GroupName, GID: serviceIDMin + 1, Members: []string{userAgent}},
	}
	e.writeFile(keychain.Path(MacStateDir), "keychain")
	e.ui = &fakeUI{answers: map[QuestionID][]Answer{}}
	e.run.calls = nil
	e.b.selftests = 0
	e.b.approvals = nil
	return e
}

func TestMacUninstallLeavesNothing(t *testing.T) {
	e := macInstalled(t)
	e.writeFile(MacLogPath, "started")
	o := adminOptions()
	o.Yes = true
	if removed, err := Uninstall(context.Background(), e.macDeps(), o); err != nil || !removed {
		t.Fatalf("removed %t, %v\n%s", removed, err, e.ui.screen())
	}
	if files := e.files(); len(files) != 0 {
		t.Fatalf("left behind: %v", files)
	}
	// A Mac has no TPM and no credential.secret to leave behind.
	if screen := e.ui.screen(); !strings.Contains(screen, o.Lang.S().MacRemoved) || strings.Contains(screen, "TPM") {
		t.Fatalf("screen:\n%s", screen)
	}
	for _, dir := range []string{MacStateDir, MacSocketDir, ConfigDir} {
		if e.exists(dir) {
			t.Errorf("%s is still there", dir)
		}
	}
	for _, want := range []string{
		cmdLaunchctl + " bootout " + daemonTarget(),
		system.CmdDscl + " . -delete /Groups/" + GroupName,
		system.CmdDscl + " . -delete /Users/" + ServiceUser,
		system.CmdDscl + " . -delete /Groups/" + ServiceUser,
	} {
		if e.run.ran(want) == nil {
			t.Errorf("did not run %q: %v", want, e.run.lines())
		}
	}
	for _, c := range e.run.lines() {
		if strings.HasPrefix(c, cmdSystemctl) || strings.HasPrefix(c, cmdGroupdel) {
			t.Errorf("a Mac ran %q", c)
		}
	}
}

func TestMacRenewalMakesANewKeychain(t *testing.T) {
	e := macInstalled(t)
	oldPassword := string(e.read(filepath.Join(MacStateDir, keychain.PasswordFile)))
	o := e.renewal()
	e.cert, e.certData = e.newCertKey(testNow.AddDate(3, 0, 0), testpki.RSA)
	e.ui.answers[QuestionCertPath] = []Answer{{Text: e.cert}}
	if err := Run(context.Background(), e.macDeps(), o); err != nil {
		t.Fatalf("%v\n%s", err, e.ui.screen())
	}
	reqs := e.keychainRequests()
	if len(reqs) != 1 || reqs[0].Op != keychain.OpCreate {
		t.Fatalf("keychain requests %+v", reqs)
	}
	leaf, err := x509.ParseCertificate(reqs[0].Certificate)
	if err != nil {
		t.Fatal(err)
	}
	chain, err := keychain.DecodeChain(e.read(filepath.Join(MacStateDir, keychain.ChainFile)))
	if err != nil || !chain[0].Equal(leaf) {
		t.Fatalf("the chain file is not the new certificate: %v", err)
	}
	if string(e.read(filepath.Join(MacStateDir, keychain.PasswordFile))) == oldPassword {
		t.Fatal("the new keychain has the old password")
	}
	for _, c := range e.run.lines() {
		if strings.HasPrefix(c, cmdChown) {
			t.Errorf("approval change must not run chown by path: %q", c)
		}
	}
	if e.run.ran(cmdLaunchctl+" kickstart -k "+daemonTarget()) == nil || e.b.selftests != 1 {
		t.Fatalf("commands %v, %d selftests", e.run.lines(), e.b.selftests)
	}
	if files := e.files(); slices.ContainsFunc(files, func(f string) bool { return strings.HasSuffix(f, oldSuffix) }) {
		t.Fatalf("the old keychain stayed: %v", files)
	}
	if e.certKept() {
		t.Fatal("the new .p12 is still there")
	}
}

func TestMacFailedRenewalKeepsTheOldKeychain(t *testing.T) {
	e := macInstalled(t)
	oldPassword := string(e.read(filepath.Join(MacStateDir, keychain.PasswordFile)))
	oldChain := string(e.read(filepath.Join(MacStateDir, keychain.ChainFile)))
	o := e.renewal()
	e.cert, e.certData = e.newCertKey(testNow.AddDate(3, 0, 0), testpki.RSA)
	e.ui.answers[QuestionCertPath] = []Answer{{Text: e.cert}}
	e.b.selftestErr = &proto.Error{Code: proto.CodeCertRejected, Message: "refused"}
	if err := Run(context.Background(), e.macDeps(), o); err == nil {
		t.Fatal("a renewal with a failed self-test passed")
	}
	if string(e.read(keychain.Path(MacStateDir))) != "keychain" ||
		string(e.read(filepath.Join(MacStateDir, keychain.PasswordFile))) != oldPassword ||
		string(e.read(filepath.Join(MacStateDir, keychain.ChainFile))) != oldChain {
		t.Fatal("the old keychain is not back")
	}
	// writeAs sets the owner on the open file before rename, on both forward
	// writes and undo, so renewal and its rollback never run chown by path.
	lines := e.run.lines()
	for _, c := range lines {
		if strings.HasPrefix(c, cmdChown) {
			t.Errorf("renewal must not run chown by path: %q", c)
		}
	}
	wantLast := cmdLaunchctl + " kickstart -k " + daemonTarget()
	if len(lines) == 0 || lines[len(lines)-1] != wantLast {
		t.Fatalf("commands %v, want them to end with %q", lines, wantLast)
	}
	if !e.certKept() {
		t.Fatal("the new .p12 went away")
	}
}

func TestMacApprovalChangeChangesTheKeychainPassword(t *testing.T) {
	const long = "una frase de dieciséis o más"
	e := macInstalled(t)
	oldPassword := e.read(filepath.Join(MacStateDir, keychain.PasswordFile))
	e.ui.passwords = []string{long, long}
	o := adminOptions()
	o.Approval = config.ApprovalHuman
	if err := Run(context.Background(), e.macDeps(), o); err != nil {
		t.Fatalf("%v\n%s", err, e.ui.screen())
	}
	reqs := e.keychainRequests()
	if len(reqs) != 1 || reqs[0].Op != keychain.OpPasswd {
		t.Fatalf("keychain requests %+v", reqs)
	}
	salt := e.read(filepath.Join(MacStateDir, keychain.SaltFile))
	if string(reqs[0].Password) != string(oldPassword) || string(reqs[0].NewPassword) != string(keychain.PasswordFrom([]byte(long), salt)) {
		t.Fatal("the passwords of the change are not the old one and the one from the new password")
	}
	if e.exists(filepath.Join(MacStateDir, keychain.PasswordFile)) {
		t.Fatal("the password file stayed")
	}
	if st := e.settings(); st.Approval != config.ApprovalHuman || st.KeyStorage != config.KeyStorageKeychain {
		t.Fatalf("settings %+v", st)
	}
	for _, c := range e.run.lines() {
		if strings.HasPrefix(c, cmdChown) {
			t.Errorf("approval change must not run chown by path: %q", c)
		}
	}
	if e.run.ran(cmdLaunchctl+" kickstart -k "+daemonTarget()) == nil || e.b.selftests != 1 {
		t.Fatalf("commands %v, %d selftests", e.run.lines(), e.b.selftests)
	}
}

// keychainByOp makes the keychain child answer by the request it gets.
func (e *env) keychainByOp(answer func(req keychain.Request) keychain.Response) {
	e.run.answer = func(line string, stdin []byte) []byte {
		if !strings.HasPrefix(line, keychainCommandPrefix(e)) {
			return nil
		}
		var req keychain.Request
		if err := json.Unmarshal(stdin, &req); err != nil {
			e.t.Fatal(err)
		}
		out, err := json.Marshal(answer(req))
		if err != nil {
			e.t.Fatal(err)
		}
		return out
	}
}

// A step that fails after the keychain password changed puts the old
// password back. Setup says that nothing changed only once the old
// password opens the keychain and the broker answers.
func TestMacAFailedApprovalChangeRestoresTheKeychain(t *testing.T) {
	refused := &proto.Error{Code: proto.CodeApprovalWrong, Detail: proto.DetailKeychain}
	for _, tc := range []struct {
		name     string
		broken   func(e *env)
		restored bool
	}{
		{"the self-test refuses the password", func(e *env) { e.b.selftestErr = refused }, true},
		{"the change fails half way", func(e *env) {
			calls := 0
			e.keychainByOp(func(keychain.Request) keychain.Response {
				if calls++; calls == 1 {
					return keychain.Response{Code: keychain.FailOther, Error: "lost"}
				}
				return keychain.Response{}
			})
		}, true},
		{"the old password no longer opens the keychain", func(e *env) {
			e.b.selftestErr = refused
			e.keychainByOp(func(req keychain.Request) keychain.Response {
				if req.Op == keychain.OpCheck {
					return keychain.Response{Code: keychain.FailWrongPassword}
				}
				return keychain.Response{}
			})
		}, false},
		{"the broker does not come back", func(e *env) {
			e.b.selftestErr = refused
			e.b.onSelftest = func() { e.b.statusErr = &proto.Error{Code: proto.CodeBrokerDown} }
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := macInstalled(t)
			old := string(e.read(filepath.Join(MacStateDir, keychain.PasswordFile)))
			e.ui.passwords = []string{longPassword, longPassword}
			tc.broken(e)
			o := adminOptions()
			o.Approval = config.ApprovalHuman
			if err := Run(context.Background(), e.macDeps(), o); err == nil {
				t.Fatalf("the change succeeded:\n%s", e.ui.screen())
			}

			reqs := e.keychainRequests()
			if len(reqs) != 3 || reqs[1].Op != keychain.OpPasswd || string(reqs[1].NewPassword) != old ||
				reqs[2].Op != keychain.OpCheck || string(reqs[2].Password) != old {
				t.Fatalf("want the old password put back and checked: %+v", reqs)
			}
			if string(e.read(filepath.Join(MacStateDir, keychain.PasswordFile))) != old || e.settings().Approval == config.ApprovalHuman {
				t.Fatalf("the old setup is not back: %+v", e.settings())
			}
			screen := e.ui.screen()
			words := o.Lang.S()
			if strings.Contains(screen, words.NothingChanged) != tc.restored ||
				strings.Contains(screen, words.ApprovalNotRestored) == tc.restored ||
				strings.Contains(screen, FixSetupCert) == tc.restored {
				t.Fatalf("restored %v, screen:\n%s", tc.restored, screen)
			}
			// What the broker says reaches the person from the catalog.
			if line, _ := BrokerLine(o.Lang, refused); e.b.selftestErr == refused && !strings.Contains(screen, line) {
				t.Fatalf("want %q, screen:\n%s", line, screen)
			}
		})
	}
}

func TestMacChangingTheCallers(t *testing.T) {
	e := macInstalled(t)
	e.ui.answers = map[QuestionID][]Answer{
		QuestionAction:  {{Values: []string{ValueCallers}}},
		QuestionCallers: {{Values: []string{userBob}}},
	}
	if err := Run(context.Background(), e.macDeps(), Options{Lang: i18n.EN, Interactive: true}); err != nil {
		t.Fatalf("%v\n%s", err, e.ui.screen())
	}
	for _, want := range []string{
		strings.Join(groupEdit("-a", userBob), " "),
		strings.Join(groupEdit("-d", userAgent), " "),
	} {
		if e.run.ran(want) == nil {
			t.Errorf("did not run %q: %v", want, e.run.lines())
		}
	}
	for _, c := range e.run.lines() {
		if strings.HasPrefix(c, cmdGpasswd) || strings.HasPrefix(c, cmdSystemctl) {
			t.Errorf("a Mac ran %q", c)
		}
	}
	if st := e.settings(); !slices.Equal(st.Local, []string{userBob}) {
		t.Fatalf("callers %v", st.Local)
	}
}

func TestMacUpdateLoadsTheDaemonOfThisVersion(t *testing.T) {
	e := macInstalled(t)
	e.writeFile(DaemonPlist, "old daemon")
	e.writeFile(BinaryPath, "old binary")
	if err := Run(context.Background(), e.macDeps(), Options{Lang: i18n.EN, Update: true}); err != nil {
		t.Fatalf("%v\n%s", err, e.ui.screen())
	}
	if string(e.read(DaemonPlist)) != daemonPlist() || string(e.read(BinaryPath)) == "old binary" {
		t.Fatal("the daemon or the binary is not the one of this version")
	}
	want := []string{
		cmdLaunchctl + " bootout " + daemonTarget(),
		cmdLaunchctl + " bootstrap " + launchdDomain + " " + e.path(DaemonPlist),
	}
	if !slices.Equal(e.run.lines(), want) {
		t.Fatalf("commands %v, want %v", e.run.lines(), want)
	}
}

func TestMacFailedUpdateKeepsTheOldFiles(t *testing.T) {
	e := macInstalled(t)
	e.writeFile(DaemonPlist, "old daemon")
	e.writeFile(BinaryPath, "old binary")
	e.b.statusErr = &proto.Error{Code: proto.CodeInternal, Message: "down"}
	if err := Run(context.Background(), e.macDeps(), Options{Lang: i18n.EN, Update: true}); err == nil {
		t.Fatal("an update with a broker that does not answer passed")
	}
	if string(e.read(DaemonPlist)) != "old daemon" || string(e.read(BinaryPath)) != "old binary" {
		t.Fatal("the old files are not back")
	}
	if n := len(e.run.lines()); n < 4 {
		t.Fatalf("the old daemon was not loaded again: %v", e.run.lines())
	}
}

func TestMacRefusesTheFlagsOfLinux(t *testing.T) {
	for _, flag := range []string{FlagTPMKey, FlagNoTPM} {
		t.Run(flag, func(t *testing.T) {
			e := newMacEnv(t)
			o := e.flags()
			o.TPMKey, o.NoTPM = flag == FlagTPMKey, flag == FlagNoTPM
			wantError(t, Run(context.Background(), e.macDeps(), o), "invalid_argument")
			if !strings.Contains(e.ui.screen(), flag+" es solo para Linux") || len(e.run.calls) != 0 {
				t.Fatalf("screen:\n%s\ncommands %v", e.ui.screen(), e.run.lines())
			}
		})
	}
}

func TestMacSetupUndoesAFailedKeychain(t *testing.T) {
	e := newMacEnv(t)
	resp, _ := json.Marshal(keychain.Response{Code: keychain.FailOther, Error: "SecKeychainItemImport: -25300"})
	e.run.out[keychainCommandPrefix(e)] = resp
	e.run.fail = map[string]error{keychainCommandPrefix(e): os.ErrPermission}
	if err := Run(context.Background(), e.macDeps(), e.flags()); err == nil {
		t.Fatal("setup passed with a keychain that failed")
	}
	for _, p := range []string{MacStateDir, DaemonPlist, ConfigPath, BinaryPath} {
		if _, err := os.Stat(e.path(p)); !os.IsNotExist(err) {
			t.Errorf("%s is still there after the undo: %v", p, err)
		}
	}
	if e.run.ran(system.CmdDscl+" . -delete /Users/"+ServiceUser) == nil {
		t.Errorf("the service user stayed:\n%s", strings.Join(e.run.lines(), "\n"))
	}
	if !e.certKept() {
		t.Fatal("the .p12 went away")
	}
}

func TestMacSetupValidatesExistingServiceUser(t *testing.T) {
	cases := []struct {
		name   string
		user   system.User
		groups []system.Group
		wantOK bool
	}{
		{
			name:   "valid hidden daemon account",
			user:   system.User{Name: ServiceUser, UID: serviceIDMin, GID: serviceIDMin, Home: serviceHome, Shell: serviceShell},
			groups: []system.Group{{Name: ServiceUser, GID: serviceIDMin}},
			wantOK: true,
		},
		{
			name:   "uid out of hidden daemon range",
			user:   system.User{Name: ServiceUser, UID: 501, GID: serviceIDMin, Home: serviceHome, Shell: serviceShell},
			groups: []system.Group{{Name: ServiceUser, GID: serviceIDMin}},
		},
		{
			name:   "login shell",
			user:   system.User{Name: ServiceUser, UID: serviceIDMin, GID: serviceIDMin, Home: serviceHome, Shell: "/bin/zsh"},
			groups: []system.Group{{Name: ServiceUser, GID: serviceIDMin}},
		},
		{
			name:   "unexpected group membership",
			user:   system.User{Name: ServiceUser, UID: serviceIDMin, GID: serviceIDMin, Home: serviceHome, Shell: serviceShell},
			groups: []system.Group{{Name: ServiceUser, GID: serviceIDMin}, {Name: "admin", GID: 80, Members: []string{ServiceUser}}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newMacEnv(t)
			e.m.users = append(e.m.users, tc.user)
			e.m.groups = append(e.m.groups, tc.groups...)
			err := Run(context.Background(), e.macDeps(), e.flags())
			if tc.wantOK && err != nil {
				t.Fatalf("unexpected error: %v\n%s", err, e.ui.screen())
			}
			if !tc.wantOK {
				wantError(t, err, proto.CodeInvalidArgument)
			}
		})
	}
}

func TestMacSetupRefusesSymlinkAndUnsafeStateParent(t *testing.T) {
	t.Run("symlink at MacStateDir", func(t *testing.T) {
		e := newMacEnv(t)
		parent := filepath.Dir(e.path(MacStateDir))
		if err := os.MkdirAll(parent, 0o755); err != nil {
			t.Fatal(err)
		}
		target := t.TempDir()
		if err := os.Symlink(target, e.path(MacStateDir)); err != nil {
			t.Fatal(err)
		}
		if err := Run(context.Background(), e.macDeps(), e.flags()); err == nil {
			t.Fatal("setup followed symlink at MacStateDir")
		}
	})
	t.Run("world-writable parent of MacStateDir", func(t *testing.T) {
		e := newMacEnv(t)
		parent := filepath.Dir(e.path(MacStateDir))
		if err := os.MkdirAll(parent, 0o777); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(parent, 0o777); err != nil {
			t.Fatal(err)
		}
		if err := Run(context.Background(), e.macDeps(), e.flags()); err == nil {
			t.Fatal("setup accepted world-writable parent of MacStateDir")
		}
	})
}
