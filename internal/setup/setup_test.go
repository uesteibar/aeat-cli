package setup

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/uesteibar/aeat-cli/internal/aeat"
	"github.com/uesteibar/aeat-cli/internal/broker"
	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/i18n"
	"github.com/uesteibar/aeat-cli/internal/p12"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/soap"
	"github.com/uesteibar/aeat-cli/internal/system"
)

func TestScriptedSetupInstallsTheBroker(t *testing.T) {
	e := newEnv(t)
	if err := Run(context.Background(), e.deps(), e.flags()); err != nil {
		t.Fatalf("%v\n%s", err, e.ui.screen())
	}
	if len(e.ui.asked) != 0 {
		t.Fatalf("a scripted setup asked %v", e.ui.asked)
	}

	// The certificate went to systemd-creds through stdin, with the TPM.
	enc := e.run.ran("systemd-creds encrypt")
	if enc == nil || !strings.Contains(enc.line, "--with-key=host+tpm2") || !strings.Contains(enc.line, "--name="+broker.CredentialName) {
		t.Fatalf("encrypt: %+v\n%v", enc, e.run.lines())
	}
	id, err := p12.LoadPEM(enc.stdin, testNow)
	if err != nil || id.Summary.MaskedNIF != "•••••001R" {
		t.Fatalf("stdin of systemd-creds is not the identity: %v", err)
	}
	credential := filepath.Join(CredentialDir, broker.CredentialName)
	if string(e.read(credential)) != string(sealed(broker.CredentialName, enc.stdin)) {
		t.Fatal("the credential file is not the output of systemd-creds")
	}
	if e.mode(credential) != 0o600 || e.mode(CredentialDir) != 0o700 {
		t.Fatalf("credential mode %v, directory %v", e.mode(credential), e.mode(CredentialDir))
	}

	c, err := config.Parse(e.read(ConfigPath), e.lookup)
	if err != nil {
		t.Fatal(err)
	}
	if c.Environment != aeat.Production || c.Comparecer || len(c.Callers.Local) != 1 || c.Callers.Local[0].User != userAgent || c.Listen.Network != "" {
		t.Fatalf("config %+v", c)
	}
	if st := e.settings(); st.CertificatesRequest != config.CertificatesRequestOff {
		t.Fatalf("certificates.request %q, want a saved off", st.CertificatesRequest)
	}
	if e.mode(ConfigPath) != 0o644 || e.mode(BinaryPath) != 0o755 {
		t.Fatalf("config mode %v, binary mode %v", e.mode(ConfigPath), e.mode(BinaryPath))
	}

	service := e.unit(ServiceUnit)
	for key, want := range map[string]string{
		"DynamicUser": "yes", "LoadCredentialEncrypted": broker.CredentialName, "NoNewPrivileges": "yes",
		"ProtectSystem": "strict", "ProtectHome": "yes", "PrivateTmp": "yes", "MemoryDenyWriteExecute": "yes",
		"LimitCORE": "0", "MemorySwapMax": "0", "RestrictAddressFamilies": "AF_UNIX AF_INET AF_INET6",
		"StateDirectory": "aeat-broker", "StateDirectoryMode": "0700",
	} {
		if !slices.Contains(service[key], want) {
			t.Errorf("%s: %s=%v, want %s", ServiceUnit, key, service[key], want)
		}
	}
	socket := e.unit(SocketUnit)
	if socket["SocketGroup"][0] != GroupName || socket["SocketMode"][0] != "0660" || socket["FileDescriptorName"][0] != broker.FDNameBroker {
		t.Fatalf("%s: %v", SocketUnit, socket)
	}
	admin := e.unit(AdminSocketUnit)
	if admin["SocketMode"][0] != "0600" || admin["FileDescriptorName"][0] != broker.FDNameAdmin {
		t.Fatalf("%s: %v", AdminSocketUnit, admin)
	}

	for _, want := range []string{"groupadd --system " + GroupName, "gpasswd --add agent " + GroupName, "systemctl daemon-reload", "systemctl enable --now"} {
		if e.run.ran(want) == nil {
			t.Errorf("did not run %q: %v", want, e.run.lines())
		}
	}
	if e.b.selftests != 1 {
		t.Fatalf("%d selftests", e.b.selftests)
	}
	if _, err := os.Stat(e.cert); !os.IsNotExist(err) {
		t.Fatalf("the .p12 is still there: %v", err)
	}
	screen := e.ui.screen()
	for _, want := range []string{
		"✓ Pueden usar aeat  agent",
		"✓ Comparecer  no",
		"✓ Certificados  no",
		"Certificados: no  → sudo aeat config set certificates.request on",
		"✓ Certificado  ESPAÑOL ESPAÑOL JUAN  •••••001R · caduca el",
		"✓ Certificado cifrado con el TPM",
		"✓ Prueba con la AEAT  2 notificaciones pendientes; la primera vence el 17 dic",
		"✓ .p12 borrado",
		"aeat notifications list --pending",
	} {
		if !strings.Contains(screen, want) {
			t.Errorf("the screen lacks %q:\n%s", want, screen)
		}
	}
	if strings.Contains(screen, certPassword) {
		t.Fatal("the password reached the screen")
	}
}

// The two moments of section 9 reach the front end as data, with the
// same final text as the plain lines.
func TestTheAhaMomentsCarryTheirData(t *testing.T) {
	cases := []struct {
		name    string
		pending proto.SelftestResult
		want    Pending
		final   string
	}{
		{
			name:    "two",
			pending: proto.SelftestResult{Pending: 2, FirstDeadline: "2026-12-17"},
			want: Pending{Count: 2, One: "1 notificación pendiente", Many: "%d notificaciones pendientes",
				Deadline: "la primera vence el 17 dic"},
			final: "2 notificaciones pendientes; la primera vence el 17 dic",
		},
		{
			name:    "one, next year",
			pending: proto.SelftestResult{Pending: 1, FirstDeadline: "2027-01-08"},
			want: Pending{Count: 1, One: "1 notificación pendiente", Many: "%d notificaciones pendientes",
				Deadline: "vence el 8 ene 2027"},
			final: "1 notificación pendiente; vence el 8 ene 2027",
		},
		{
			name:  "none",
			want:  Pending{One: "1 notificación pendiente", Many: "%d notificaciones pendientes"},
			final: "nada pendiente",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			e.b.selftest = tc.pending
			if err := Run(context.Background(), e.deps(), e.flags()); err != nil {
				t.Fatalf("%v\n%s", err, e.ui.screen())
			}
			reached := e.ui.find(func(ev Event) bool { return ev.Pending != nil })
			if reached == nil || *reached.Pending != tc.want || reached.Text != i18n.ES.S().Reached ||
				reached.Detail != tc.final {
				t.Fatalf("aha event %+v", reached)
			}
			deleted := e.ui.find(func(ev Event) bool { return ev.Deleted != nil })
			if deleted == nil || deleted.Deleted.Path != e.cert || deleted.Text != i18n.ES.S().Deleted ||
				deleted.Deleted.Deleting != "Borrando %s" {
				t.Fatalf("deletion event %+v", deleted)
			}
		})
	}
}

func TestNoDeletionEventWhenTheDeletionFails(t *testing.T) {
	e := newEnv(t)
	dir := filepath.Dir(e.cert)
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	if err := Run(context.Background(), e.deps(), e.flags()); err != nil {
		t.Fatalf("%v\n%s", err, e.ui.screen())
	}
	if ev := e.ui.find(func(ev Event) bool { return ev.Deleted != nil }); ev != nil {
		t.Fatalf("a deletion event after a failed deletion: %+v", ev)
	}
	if !strings.Contains(e.ui.screen(), "! No se ha podido borrar "+e.cert) {
		t.Fatalf("no warning:\n%s", e.ui.screen())
	}
}

// Setup runs as root and wipes the .p12 minutes after it read it. A link
// at that path would make root write zeros into the target.
func TestALinkAsTheCertificateStopsBeforeInstalling(t *testing.T) {
	e := newEnv(t)
	link := filepath.Join(t.TempDir(), "enlace.p12")
	if err := os.Symlink(e.cert, link); err != nil {
		t.Fatal(err)
	}
	o := e.flags()
	o.CertFile = link
	err := Run(context.Background(), e.deps(), o)
	wantError(t, err, proto.CodeInvalidArgument)
	want := "✗ " + fmt.Sprintf(i18n.ES.S().CertNotRegular, link)
	if !strings.Contains(e.ui.screen(), want) || len(e.files()) != 0 || len(e.run.calls) != 0 || !e.certKept() {
		t.Fatalf("files %v, commands %v, kept %v, screen:\n%s", e.files(), e.run.lines(), e.certKept(), e.ui.screen())
	}
}

// Setup runs as root and reads the whole .p12 into memory. A path that
// names a huge file must not take the memory of the machine.
func TestACertificateFileOverTheSizeLimitStopsBeforeInstalling(t *testing.T) {
	e := newEnv(t)
	big := filepath.Join(t.TempDir(), "grande.p12")
	if err := os.WriteFile(big, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(big, maxCertFile+1); err != nil {
		t.Fatal(err)
	}
	o := e.flags()
	o.CertFile = big
	err := Run(context.Background(), e.deps(), o)
	wantError(t, err, proto.CodeInvalidArgument)
	want := "✗ " + fmt.Sprintf(i18n.ES.S().CertTooLarge, big, maxCertFile>>20)
	if !strings.Contains(e.ui.screen(), want) || len(e.files()) != 0 || len(e.run.calls) != 0 {
		t.Fatalf("files %v, commands %v, screen:\n%s", e.files(), e.run.lines(), e.ui.screen())
	}
	if info, err := os.Stat(big); err != nil || info.Size() != maxCertFile+1 {
		t.Fatalf("the file was changed: %v", err)
	}
}

// The .p12 path is swapped while setup asks its questions and tests the
// broker. The wipe at the end must write nothing and keep the warning.
func TestTheWipeWritesNothingIntoAFileSwappedInAfterTheRead(t *testing.T) {
	cases := map[string]func(cert, victim string) error{
		"a symbolic link": func(cert, victim string) error {
			if err := os.Remove(cert); err != nil {
				return err
			}
			return os.Symlink(victim, cert)
		},
		"another regular file": func(cert, victim string) error {
			if err := os.Remove(cert); err != nil {
				return err
			}
			return os.Link(victim, cert)
		},
	}
	for name, swap := range cases {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			victim := filepath.Join(t.TempDir(), "shadow")
			secret := []byte("root:$y$j9T$secret:20000:0:99999:7:::\n")
			if err := os.WriteFile(victim, secret, 0o600); err != nil {
				t.Fatal(err)
			}
			e.b.onSelftest = func() {
				if err := swap(e.cert, victim); err != nil {
					t.Error(err)
				}
			}
			if err := Run(context.Background(), e.deps(), e.flags()); err != nil {
				t.Fatalf("%v\n%s", err, e.ui.screen())
			}
			if data, err := os.ReadFile(victim); err != nil || string(data) != string(secret) {
				t.Fatalf("the victim file changed: %q, %v", data, err)
			}
			if _, err := os.Lstat(e.cert); err != nil {
				t.Fatalf("the swapped path was removed: %v", err)
			}
			if ev := e.ui.find(func(ev Event) bool { return ev.Deleted != nil }); ev != nil {
				t.Fatalf("a deletion event after a refused wipe: %+v", ev)
			}
			es := i18n.ES.S()
			want := "! " + fmt.Sprintf(es.DeleteFailed, e.cert, es.CertReplaced)
			if !strings.Contains(e.ui.screen(), want) {
				t.Fatalf("the screen lacks %q:\n%s", want, e.ui.screen())
			}
		})
	}
}

func TestAFailedTestRemovesEverythingAndKeepsTheCertificate(t *testing.T) {
	cases := []struct {
		name  string
		err   *proto.Error
		lines []string
	}{
		{
			name:  "revoked",
			err:   &proto.Error{Code: proto.CodeCertRejected, Detail: soap.CodeCertificateRevoked},
			lines: []string{"✗ La AEAT ha rechazado este certificado: está revocado.", "Se ha quitado lo que instaló setup. " + certName + " NO se ha borrado."},
		},
		{
			name:  "no answer",
			err:   &proto.Error{Code: proto.CodeAEATUnreachable, Detail: proto.DetailTimeout},
			lines: []string{"✗ La AEAT no ha respondido en 30 s.", "Prueba más tarde: sudo aeat setup --cert "},
		},
		{
			name:  "NIF unknown",
			err:   &proto.Error{Code: proto.CodeAEATError, AEATCode: "01"},
			lines: []string{"✗ La AEAT no conoce el NIF de este certificado (código 01)."},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			e.b.selftestErr = tc.err
			err := Run(context.Background(), e.deps(), e.flags())
			wantError(t, err, tc.err.Code)
			if files := e.files(); len(files) != 0 {
				t.Fatalf("left behind: %v", files)
			}
			if !e.certKept() {
				t.Fatal("the .p12 was changed or deleted")
			}
			for _, want := range []string{"systemctl disable --now", "gpasswd --delete agent " + GroupName, "groupdel " + GroupName} {
				if e.run.ran(want) == nil {
					t.Errorf("rollback did not run %q: %v", want, e.run.lines())
				}
			}
			for _, want := range tc.lines {
				if !strings.Contains(e.ui.screen(), want) {
					t.Errorf("the screen lacks %q:\n%s", want, e.ui.screen())
				}
			}
		})
	}
}

func TestAFailedInstallStepRollsBack(t *testing.T) {
	e := newEnv(t)
	e.run.fail = map[string]error{"systemctl enable": os.ErrPermission}
	err := Run(context.Background(), e.deps(), e.flags())
	wantError(t, err, proto.CodeInternal)
	if files := e.files(); len(files) != 0 || !e.certKept() || e.b.selftests != 0 {
		t.Fatalf("left %v, kept the .p12 %v, %d selftests", files, e.certKept(), e.b.selftests)
	}
}

func TestInterruptedSetupRollsBack(t *testing.T) {
	e := newEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e.b.onSelftest = cancel
	e.b.selftestErr = &proto.Error{Code: proto.CodeBrokerDown}
	err := Run(ctx, e.deps(), e.flags())
	wantError(t, err, CodeInterrupted)
	if files := e.files(); len(files) != 0 || !e.certKept() {
		t.Fatalf("left %v, kept the .p12 %v", files, e.certKept())
	}
	if !strings.Contains(e.ui.screen(), "✗ Interrumpido.") {
		t.Fatalf("screen:\n%s", e.ui.screen())
	}
}

func TestThreeWrongPasswordsStopBeforeInstalling(t *testing.T) {
	e := newEnv(t)
	e.ui.passwords = []string{"uno", "dos", "tres", certPassword}
	err := Run(context.Background(), e.deps(), e.flags())
	wantError(t, err, proto.CodeInvalidArgument)
	if n := e.ui.count(MarkFailed, i18n.ES.S().WrongPassword); n != 3 {
		t.Fatalf("%d wrong password lines", n)
	}
	if len(e.ui.prompts) != 3 || len(e.files()) != 0 || len(e.run.calls) != 0 || !e.certKept() {
		t.Fatalf("prompts %d, files %v, commands %v", len(e.ui.prompts), e.files(), e.run.lines())
	}
}

func TestWithoutATerminalThereIsNoPassword(t *testing.T) {
	e := newEnv(t)
	e.ui.noTerminal = true
	err := Run(context.Background(), e.deps(), e.flags())
	wantError(t, err, proto.CodeInvalidArgument)
	if !strings.Contains(e.ui.screen(), "✗ "+i18n.ES.S().NeedTerminal) || len(e.run.calls) != 0 || !e.certKept() {
		t.Fatalf("commands %v, screen:\n%s", e.run.lines(), e.ui.screen())
	}
}

func TestBadCertificatesStopBeforeInstalling(t *testing.T) {
	e := newEnv(t)
	expired, _ := e.newCert(testNow.AddDate(0, -9, 0))
	notP12 := filepath.Join(t.TempDir(), "notes.p12")
	if err := os.WriteFile(notP12, []byte("not a certificate"), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct{ file, want string }{
		"expired":      {expired, "✗ Este certificado caducó el 11 mar 2026."},
		"not a .p12":   {notP12, "✗ Este archivo no es un certificado .p12 que aeat sepa leer."},
		"no such file": {filepath.Join(t.TempDir(), "nada.p12"), "✗ No se puede leer "},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			o := e.flags()
			o.CertFile = tc.file
			err := Run(context.Background(), e.deps(), o)
			wantError(t, err, proto.CodeInvalidArgument)
			if !strings.Contains(e.ui.screen(), tc.want) || len(e.files()) != 0 {
				t.Fatalf("files %v, screen:\n%s", e.files(), e.ui.screen())
			}
		})
	}
}

func TestPreflightAndCallerChecks(t *testing.T) {
	cases := []struct {
		name    string
		change  func(e *env, o *Options)
		code    string // empty: setup succeeds
		screen  []string
		encrypt string
	}{
		{
			name:   "no TPM",
			change: func(e *env, o *Options) { e.m.tpm = os.ErrNotExist },
			code:   proto.CodeInvalidArgument,
			screen: []string{"✗ No hay chip TPM2: sin él, una copia de este disco es una copia de tu clave.  → sudo aeat setup --cert "},
		},
		{
			name:    "no TPM, accepted",
			change:  func(e *env, o *Options) { e.m.tpm = os.ErrNotExist; o.NoTPM = true },
			screen:  []string{"! Sin chip TPM2 (--no-tpm)", "! Certificado cifrado con una clave de esta máquina, sin TPM"},
			encrypt: "--with-key=host ",
		},
		{
			name:   "unknown user",
			change: func(e *env, o *Options) { o.Callers = []string{"agnet"} },
			code:   proto.CodeInvalidArgument,
			screen: []string{"✗ No hay ningún usuario llamado agnet. aeat no crea usuarios. Créalo primero."},
		},
		{
			name:   "docker user with the daemon up",
			change: func(e *env, o *Options) { o.Callers = []string{userDocker} },
			code:   proto.CodeInvalidArgument,
			screen: []string{"✗ dockerista puede hacerse root sin contraseña: está en el grupo docker y el demonio de Docker responde.", "--accept-root-risk"},
		},
		{
			name:   "sudo without a password",
			change: func(e *env, o *Options) { o.Callers = []string{userSudo} },
			code:   proto.CodeInvalidArgument,
			screen: []string{"✗ sudoer puede hacerse root sin contraseña: puede usar sudo sin contraseña."},
		},
		{
			name:   "root risk accepted",
			change: func(e *env, o *Options) { o.Callers = []string{userSudo}; o.AcceptRootRisk = true },
			screen: []string{"! sudoer puede hacerse root: la clave no está protegida de los programas que corran como ese usuario.  → aeat security"},
		},
		{
			name: "docker user with the daemon down",
			change: func(e *env, o *Options) {
				o.Callers = []string{userDocker}
				e.m.risks[userDocker] = system.RootRisk{Paths: []system.RootPath{{Group: system.GroupDocker}}}
			},
			screen: []string{"! dockerista: en el grupo docker; el demonio de Docker no responde ahora"},
		},
		{
			name:   "old systemd",
			change: func(e *env, o *Options) { e.m.systemd = 249 },
			code:   proto.CodeInvalidArgument,
			screen: []string{"✗ systemd 249 es demasiado antiguo"},
		},
		{
			name: "plain disk, certificate on disk",
			change: func(e *env, o *Options) {
				e.m.enc.Encrypted = false
				e.m.fs.Memory, e.m.fs.Name = false, "btrfs"
			},
			screen: []string{"! El disco no está cifrado.", "! " + certName + " está en disco (btrfs)."},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			o := e.flags()
			tc.change(e, &o)
			err := Run(context.Background(), e.deps(), o)
			if tc.code != "" {
				wantError(t, err, tc.code)
				if len(e.files()) != 0 || !e.certKept() {
					t.Fatalf("a refused setup left %v", e.files())
				}
			} else if err != nil {
				t.Fatalf("%v\n%s", err, e.ui.screen())
			}
			for _, want := range tc.screen {
				if !strings.Contains(e.ui.screen(), want) {
					t.Errorf("the screen lacks %q:\n%s", want, e.ui.screen())
				}
			}
			if tc.encrypt != "" {
				if c := e.run.ran("systemd-creds encrypt"); c == nil || !strings.Contains(c.line+" ", tc.encrypt) {
					t.Fatalf("encrypt: %+v", c)
				}
			}
		})
	}
}

func TestMissingFlags(t *testing.T) {
	cases := []struct {
		name string
		o    Options
		want []string
	}{
		{"nothing", Options{}, []string{FlagCert, FlagHere + " | " + FlagDedicated + " " + FlagListen + " ADDRESS", FlagCaller + " USER | " + FlagAllUsers, FlagYesDeleteCert}},
		{"here without callers", Options{CertFile: "c.p12", Location: LocationHere, YesDeleteCert: true}, []string{FlagCaller + " USER | " + FlagAllUsers}},
		{"dedicated without an address", Options{CertFile: "c.p12", Location: LocationDedicated, YesDeleteCert: true}, []string{FlagListen + " ADDRESS"}},
		{"dedicated needs no local caller", Options{CertFile: "c.p12", Location: LocationDedicated, Listen: "10.0.0.2", YesDeleteCert: true}, nil},
		{"comparecer is off by default", Options{CertFile: "c.p12", Location: LocationHere, AllUsers: true, YesDeleteCert: true}, nil},
	}
	for _, tc := range cases {
		if got := Missing(tc.o); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

// The text for the agent covers aeat as a whole in at most 4 lines, sends
// the agent to its guide, and names certificate requests only when the
// broker allows them.
func TestTheAgentTextFollowsTheCertificateSwitch(t *testing.T) {
	for _, lang := range []i18n.Lang{i18n.ES, i18n.EN} {
		for _, certificates := range []string{config.CertificatesRequestOff, config.CertificatesRequestOn} {
			t.Run(string(lang)+" "+certificates, func(t *testing.T) {
				tx := lang.S()
				e := newEnv(t)
				o := e.flags()
				o.Lang, o.Certificates = lang, certificates
				if err := Run(context.Background(), e.deps(), o); err != nil {
					t.Fatalf("%v\n%s", err, e.ui.screen())
				}
				i := slices.IndexFunc(e.ui.events, func(ev Event) bool { return ev.Kind == KindBox })
				if i < 0 {
					t.Fatalf("no text for the agent:\n%s", e.ui.screen())
				}
				lines := e.ui.events[i].Lines
				if len(lines) > 4 || !strings.Contains(lines[0], agentGuideCommand) {
					t.Fatalf("text for the agent:\n%s", strings.Join(lines, "\n"))
				}
				if !slices.Contains(lines, tx.AgentComparecer) || lines[len(lines)-1] != tx.AgentNever {
					t.Fatalf("the rules are missing:\n%s", strings.Join(lines, "\n"))
				}
				if got, want := slices.Contains(lines, tx.AgentCertificates), certificates == config.CertificatesRequestOn; got != want {
					t.Fatalf("certificates %s, rule shown %v:\n%s", certificates, got, strings.Join(lines, "\n"))
				}
			})
		}
	}
}

func TestInteractiveSetupAsksTheMissingAnswers(t *testing.T) {
	e := newEnv(t)
	e.ui.answers = map[QuestionID][]Answer{
		QuestionLanguage:     {{Values: []string{string(i18n.EN)}}},
		QuestionLocation:     {{Values: []string{string(LocationHere)}}},
		QuestionCallers:      {{Values: []string{userDocker}}, {Values: []string{userAgent, userBob}}},
		QuestionRootRisk:     {{Yes: false}},
		QuestionComparecer:   {{Values: []string{config.ComparecerOn}}},
		QuestionCertificates: {{Values: []string{config.CertificatesRequestOn}}},
	}
	o := Options{Lang: i18n.ES, AskLang: true, Interactive: true, CertFile: e.cert}
	if err := Run(context.Background(), e.deps(), o); err != nil {
		t.Fatalf("%v\n%s", err, e.ui.screen())
	}
	want := []QuestionID{QuestionLanguage, QuestionLocation, QuestionCallers, QuestionRootRisk, QuestionCallers, QuestionComparecer, QuestionCertificates}
	if !slices.Equal(e.ui.asked, want) {
		t.Fatalf("asked %v, want %v", e.ui.asked, want)
	}
	if q := e.ui.questions[3]; q.Kind != AskConfirm || q.DefaultYes || q.Text != "Allow dockerista anyway?" {
		t.Fatalf("root risk question %+v", q)
	}
	if q := e.ui.questions[6]; q.Default != config.CertificatesRequestOff || q.Step != "4/5" {
		t.Fatalf("certificates question %+v", q)
	}
	for i, step := range []string{"", "1/5", "2/5", "", "2/5", "3/5"} {
		if got := e.ui.questions[i].Step; got != step {
			t.Errorf("question %d (%s) is step %q, want %q", i, e.ui.asked[i], got, step)
		}
	}
	if got := e.ui.secrets[0].Step; got != "5/5" {
		t.Errorf("the password is step %q, want 5/5", got)
	}
	if e.settings().CertificatesRequest != config.CertificatesRequestOn {
		t.Fatal("the yes answer did not turn certificate requests on")
	}
	callers := e.ui.questions[2]
	var warned bool
	for _, opt := range callers.Options {
		if opt.Value == userDocker && strings.Contains(opt.Warning, "can become root (group docker)") {
			warned = true
		}
	}
	if !warned {
		t.Fatalf("the list does not warn about %s: %+v", userDocker, callers.Options)
	}
	if q := e.ui.secrets; len(q) != 1 || q[0].Strong == "" || !strings.HasPrefix(q[0].Warning, q[0].Strong) {
		t.Fatalf("the password does not come after the deletion warning: %+v", q)
	}
	c, err := config.Parse(e.read(ConfigPath), e.lookup)
	if err != nil || !c.Comparecer || len(c.Callers.Local) != 2 {
		t.Fatalf("config %+v, %v", c, err)
	}
	screen := e.ui.screen()
	for _, want := range []string{
		"! dockerista can become root (group docker).\nA program that runs as dockerista could take the key. aeat cannot stop it.\n",
		"✓ Can use aeat  agent, bob",
		"! Any authorized user, and any program that runs as one, will be able to open notifications without asking you.",
		"! Any authorized user, and any program that runs as one, will be able to request AEAT certificates in your name, up to 10 a day.",
	} {
		if !strings.Contains(screen, want) {
			t.Errorf("the screen lacks %q:\n%s", want, screen)
		}
	}
}

// A setup against the AEAT test environment writes it to the configuration
// and says it under the banner and in the state, in the chosen language.
func TestSetupAgainstPreproduction(t *testing.T) {
	const (
		markerES = "Entorno de pruebas de la AEAT (preproducción)"
		markerEN = "AEAT test environment (pre-production)"
	)
	e := newEnv(t)
	e.ui.answers = map[QuestionID][]Answer{
		QuestionLanguage:     {{Values: []string{string(i18n.EN)}}},
		QuestionLocation:     {{Values: []string{string(LocationHere)}}},
		QuestionCallers:      {{Values: []string{userAgent}}},
		QuestionComparecer:   {{Values: []string{config.ComparecerOn}}},
		QuestionCertificates: {{Values: []string{config.CertificatesRequestOff}}},
	}
	o := Options{Lang: i18n.ES, AskLang: true, Interactive: true, CertFile: e.cert, Env: aeat.Preproduction}
	if err := Run(context.Background(), e.deps(), o); err != nil {
		t.Fatalf("%v\n%s", err, e.ui.screen())
	}
	c, err := config.Parse(e.read(ConfigPath), e.lookup)
	if err != nil || c.Environment != aeat.Preproduction || c.Dev != nil {
		t.Fatalf("config %+v, %v", c, err)
	}
	if e.exists(DevCAPath) {
		t.Fatal("pre-production wrote the CA of a fake AEAT")
	}
	if next := e.ui.events[1]; next.Mark != MarkWarning || !strings.Contains(next.Text, markerES) {
		t.Fatalf("after the banner: %+v", next)
	}

	// Run again, it shows the state with the marker; it refuses to move
	// the installation to another environment.
	e.ui = &fakeUI{answers: map[QuestionID][]Answer{}}
	if err := Run(context.Background(), e.deps(), Options{Lang: i18n.EN}); err == nil {
		t.Fatal("a run without a terminal on an installation succeeded")
	}
	if !strings.Contains(e.ui.screen(), markerEN) {
		t.Fatalf("the state lacks the marker:\n%s", e.ui.screen())
	}
	e.ui = &fakeUI{answers: map[QuestionID][]Answer{}}
	err = Run(context.Background(), e.deps(), Options{Lang: i18n.EN, Interactive: true, Env: aeat.Production})
	if err == nil || len(e.ui.asked) != 0 {
		t.Fatalf("moved to production: %v, asked %v", err, e.ui.asked)
	}
	if !strings.Contains(e.ui.screen(), "sudo aeat uninstall") {
		t.Fatalf("the refusal does not say how:\n%s", e.ui.screen())
	}
}

// After the test, setup checks the name of the certificate with the
// holder NIF at the census once, and keeps the name declarations send. A
// failure never fails setup.
func TestSetupLearnsTheCensusName(t *testing.T) {
	const (
		certName   = "ESPAÑOL ESPAÑOL JUAN"
		censusName = "ESPAÑOL ESPAÑOL JUAN CARLOS"
		flagName   = "OTRO APELLIDO ANA"
	)
	unreachable := &proto.Error{Code: proto.CodeAEATUnreachable, Message: "no route"}
	for _, tc := range []struct {
		name       string
		env        aeat.Environment
		flag       string
		result     proto.NIFCheckResult
		err        *proto.Error
		wantAsked  []string
		wantConfig string // empty: no key, the name of the certificate
		wantFix    bool   // the summary gives the config set command
	}{
		{name: "identified without a name", result: proto.NIFCheckResult{Result: proto.NIFIdentified}, wantAsked: []string{certName}},
		{name: "identified keeps the name of the census", result: proto.NIFCheckResult{Result: proto.NIFIdentified, CensusName: censusName}, wantAsked: []string{certName}, wantConfig: censusName},
		{name: "similar", result: proto.NIFCheckResult{Result: proto.NIFSimilar, CensusName: censusName}, wantAsked: []string{certName}, wantConfig: censusName},
		{name: "not identified", result: proto.NIFCheckResult{Result: proto.NIFNotIdentified}, wantAsked: []string{certName}, wantFix: true},
		{name: "failure", err: unreachable, wantAsked: []string{certName}, wantFix: true},
		{name: "flag skips the lookup", flag: flagName, wantConfig: flagName},
		{name: "pre-production", env: aeat.Preproduction},
		{name: "pre-production with the flag", env: aeat.Preproduction, flag: flagName, wantConfig: flagName},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			e.b.census, e.b.censusErr = tc.result, tc.err
			o := e.flags()
			o.Lang, o.Env, o.CensusName = i18n.EN, tc.env, tc.flag
			if err := Run(context.Background(), e.deps(), o); err != nil {
				t.Fatalf("%v\n%s", err, e.ui.screen())
			}
			if !slices.Equal(e.b.censusAsked, tc.wantAsked) {
				t.Fatalf("asked %q, want %q", e.b.censusAsked, tc.wantAsked)
			}
			c, err := config.Parse(e.read(ConfigPath), e.lookup)
			if err != nil || c.CensusName != tc.wantConfig {
				t.Fatalf("census name %q, %v", c.CensusName, err)
			}
			screen := e.ui.screen()
			if got := strings.Contains(screen, "sudo aeat config set "+KeyCensusName); got != tc.wantFix {
				t.Fatalf("the command in the summary: %v\n%s", got, screen)
			}
			// A name given with the flag is not repeated back.
			if want := cmp.Or(tc.wantConfig, certName); tc.flag == "" && !strings.Contains(screen, want) {
				t.Fatalf("the summary lacks the name %q:\n%s", want, screen)
			}
		})
	}
}

// The protection of each choice is in the options (output design,
// section 3): the dedicated device says it is safer, and all users ends
// the summary with a warning that points to aeat security.
func TestTheChoicesSayWhatTheyProtect(t *testing.T) {
	e := newEnv(t)
	e.ui.answers = map[QuestionID][]Answer{
		QuestionLocation: {{Values: []string{string(LocationHere)}}},
		QuestionCallers:  {{Values: []string{ValueAll}}},
	}
	o := e.flags()
	o.Location, o.Callers, o.Interactive, o.Certificates = "", nil, true, config.CertificatesRequestOff
	if err := Run(context.Background(), e.deps(), o); err != nil {
		t.Fatalf("%v\n%s", err, e.ui.screen())
	}
	tx := i18n.ES.S()
	notes := map[string]string{}
	for _, q := range e.ui.questions {
		for _, opt := range q.Options {
			notes[opt.Value] = opt.Note
		}
	}
	if notes[string(LocationDedicated)] != tx.LocationDedicatedNote {
		t.Errorf("the dedicated device says %q", notes[string(LocationDedicated)])
	}
	if line := "! " + tx.AllUsersExposed + "  → aeat security\n"; !strings.Contains(e.ui.screen(), line) {
		t.Errorf("the screen lacks %q:\n%s", line, e.ui.screen())
	}
}

// A user that can become root may be chosen once the person allows it:
// setup installs it and the final block says the key is exposed.
func TestARootCapableCallerCanBeAllowed(t *testing.T) {
	e := newEnv(t)
	e.ui.answers = map[QuestionID][]Answer{
		QuestionLocation: {{Values: []string{string(LocationHere)}}},
		QuestionCallers:  {{Values: []string{userDocker}}},
		QuestionRootRisk: {{Yes: true}},
	}
	o := e.flags()
	o.Location, o.Callers, o.Interactive, o.Certificates = "", nil, true, config.CertificatesRequestOff
	if err := Run(context.Background(), e.deps(), o); err != nil {
		t.Fatalf("%v\n%s", err, e.ui.screen())
	}
	if c := e.settings(); !slices.Equal(c.Local, []string{userDocker}) {
		t.Fatalf("callers %v", c.Local)
	}
	tx := i18n.ES.S()
	if line := "! " + fmt.Sprintf(tx.RootRiskAccepted, userDocker) + "  → aeat security\n"; !strings.Contains(e.ui.screen(), line) {
		t.Errorf("the screen lacks %q:\n%s", line, e.ui.screen())
	}
}

// Typing the password is the consent to delete the .p12: stopping at the
// password leaves the machine as it was.
func TestStoppingAtThePasswordChangesNothing(t *testing.T) {
	e := newEnv(t)
	o := e.flags()
	o.YesDeleteCert, o.Interactive, o.Certificates = false, true, config.CertificatesRequestOff
	e.ui.passwords = nil
	if err := Run(context.Background(), e.deps(), o); err == nil {
		t.Fatal("setup went on without a password")
	}
	if len(e.files()) != 0 || len(e.run.calls) != 0 || len(e.ui.prompts) != 1 || !e.certKept() {
		t.Fatalf("files %v, commands %v", e.files(), e.run.lines())
	}
}

func TestDedicatedDevice(t *testing.T) {
	e := newEnv(t)
	e.m.tailscale.Name, e.m.tailscale.Addresses = "broker-pi.tailnet.ts.net", []string{"100.64.0.12"}
	e.m.addrs = []string{"192.168.1.40"}
	e.ui.answers = map[QuestionID][]Answer{
		QuestionLocation: {{Values: []string{string(LocationDedicated)}}},
		QuestionAddress:  {{Values: []string{"broker-pi.tailnet.ts.net"}}},
		QuestionCallers:  {{}},
		// Flow B asks the certificates question too.
		QuestionCertificates: {{Values: []string{config.CertificatesRequestOn}}},
	}
	o := e.flags()
	o.Interactive, o.Location, o.Callers = true, "", nil
	o.Dev = &Dev{Endpoint: "https://127.0.0.1:8443", CA: e.binary}
	if err := Run(context.Background(), e.deps(), o); err != nil {
		t.Fatalf("%v\n%s", err, e.ui.screen())
	}
	address := e.ui.questions[1]
	var values []string
	for _, opt := range address.Options {
		values = append(values, opt.Value)
	}
	if !slices.Equal(values, []string{"broker-pi.tailnet.ts.net", "100.64.0.12", "192.168.1.40", ValueOther}) {
		t.Fatalf("address options %v", values)
	}
	c, err := config.Parse(e.read(ConfigPath), e.lookup)
	if err != nil {
		t.Fatal(err)
	}
	if name, ok := c.Listen.ServerCredential(); !ok || name != TLSCredential || c.Listen.Network != "broker-pi.tailnet.ts.net:7443" {
		t.Fatalf("listen %+v", c.Listen)
	}
	if c.Environment != aeat.Dev || c.Dev.CAFile != DevCAPath || c.Dev.IdentityFile != "" || len(c.Callers.Local) != 0 || c.Callers.LocalAll || !c.CertificatesRequest {
		t.Fatalf("config %+v, dev %+v", c, c.Dev)
	}
	if string(e.read(DevCAPath)) != "#!aeat binary\n" {
		t.Fatal("the dev CA was not copied")
	}
	if !slices.Contains(e.unit(ServiceUnit)["LoadCredentialEncrypted"], TLSCredential) {
		t.Fatalf("service: %v", e.unit(ServiceUnit))
	}
	tls := filepath.Join(CredentialDir, TLSCredential)
	if e.mode(tls) != 0o600 || e.run.ran("gpasswd") != nil {
		t.Fatalf("TLS credential mode %v, commands %v", e.mode(tls), e.run.lines())
	}
	for _, want := range []string{
		"✓ Dirección  broker-pi.tailnet.ts.net:7443  TLS, cada máquina que llame necesita un certificado de cliente",
		"aeat connect broker-pi.tailnet.ts.net",
		"→ sudo aeat callers approve <CODE>",
		i18n.ES.S().DeviceLoginNote,
	} {
		if !strings.Contains(e.ui.screen(), want) {
			t.Errorf("the screen lacks %q:\n%s", want, e.ui.screen())
		}
	}
}

func TestAllUsersOpensTheSocket(t *testing.T) {
	e := newEnv(t)
	o := e.flags()
	o.Callers, o.AllUsers = nil, true
	if err := Run(context.Background(), e.deps(), o); err != nil {
		t.Fatalf("%v\n%s", err, e.ui.screen())
	}
	if mode := e.unit(SocketUnit)["SocketMode"]; !slices.Equal(mode, []string{"0666"}) {
		t.Fatalf("SocketMode %v", mode)
	}
	c, err := config.Parse(e.read(ConfigPath), e.lookup)
	if err != nil || !c.Callers.LocalAll || e.run.ran("gpasswd") != nil {
		t.Fatalf("config %+v, %v, commands %v", c, err, e.run.lines())
	}
	if !strings.Contains(e.ui.screen(), i18n.ES.S().AllUsersExposed) {
		t.Fatalf("screen:\n%s", e.ui.screen())
	}
}

// The .p12 grows after setup read it. The wipe writes zeros only over
// what setup read, a fixed amount, and then removes the file.
func TestTheWipeOverwritesOnlyWhatWasRead(t *testing.T) {
	dir := t.TempDir()
	cert := filepath.Join(dir, "cert.p12")
	read := bytes.Repeat([]byte{0xA5}, 3*wipeChunk+7)
	if err := os.WriteFile(cert, read, 0o600); err != nil {
		t.Fatal(err)
	}
	_, info, err := readRegular(cert)
	if err != nil {
		t.Fatal(err)
	}
	same := filepath.Join(dir, "same")
	if err := os.Link(cert, same); err != nil {
		t.Fatal(err)
	}
	tail := []byte("written later")
	f, err := os.OpenFile(cert, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(tail); err != nil {
		t.Fatal(err)
	}
	f.Close()

	if err := wipe(cert, info); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(cert); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the file is still there: %v", err)
	}
	got, err := os.ReadFile(same)
	if err != nil {
		t.Fatal(err)
	}
	want := append(make([]byte, len(read)), tail...)
	if !bytes.Equal(got, want) {
		t.Fatalf("after the wipe: %d bytes, zeros %v, tail %q", len(got),
			bytes.Count(got[:min(len(got), len(read))], []byte{0}) == len(read), got[min(len(got), len(read)):])
	}
}
