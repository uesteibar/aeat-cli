package setup

import (
	"bytes"
	"context"
	"crypto"
	"encoding/binary"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/go-tpm/tpm2"
	"github.com/google/go-tpm/tpm2/transport"
	"github.com/google/go-tpm/tpm2/transport/simulator"

	"github.com/uesteibar/aeat-cli/internal/broker"
	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/i18n"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/tpmkey"
)

// The simulator is one per process.
var (
	simOnce sync.Once
	simTPM  transport.TPMCloser
	simErr  error
)

type noClose struct{ transport.TPM }

func (noClose) Close() error { return nil }

const (
	tpmGroup = "tss"
	tpmNode  = "/dev/tpmrm0"
)

// simulated is a TPM that can hold the key, as the TPM of a laptop.
func simulated(t *testing.T) *TPMDevice {
	t.Helper()
	simOnce.Do(func() { simTPM, simErr = simulator.OpenSimulator() })
	if simErr != nil {
		t.Fatal(simErr)
	}
	return &TPMDevice{
		Open:  func() (transport.TPMCloser, error) { return noClose{simTPM}, nil },
		Group: tpmGroup,
	}
}

// refusesImport is a TPM that does not have TPM2_Import.
type refusesImport struct{ transport.TPM }

// rcCommandCode is TPM_RC_COMMAND_CODE: the TPM does not know the command.
const rcCommandCode = 0x143

func (r refusesImport) Send(cmd []byte) ([]byte, error) {
	if len(cmd) >= 10 && binary.BigEndian.Uint32(cmd[6:10]) == uint32(tpm2.TPMCCImport) {
		rsp := make([]byte, 10)
		binary.BigEndian.PutUint16(rsp[0:], uint16(tpm2.TPMSTNoSessions))
		binary.BigEndian.PutUint32(rsp[2:], 10)
		binary.BigEndian.PutUint32(rsp[6:], rcCommandCode)
		return rsp, nil
	}
	return r.TPM.Send(cmd)
}

func (refusesImport) Close() error { return nil }

// tpmKey reads the key file and the auth value that setup sealed, and
// checks that the TPM signs with them.
func (e *env) tpmKey() *tpmkey.Signer {
	e.t.Helper()
	chain, blob, err := tpmkey.DecodeFile(e.read(KeyPath))
	if err != nil {
		e.t.Fatal(err)
	}
	var enc *call
	for i := range e.run.calls {
		if strings.HasPrefix(e.run.calls[i].line, "systemd-creds encrypt --with-key=host+tpm2 --name="+broker.KeyAuthCredential) {
			enc = &e.run.calls[i]
		}
	}
	if enc == nil {
		e.t.Fatalf("the auth value was not sealed: %v", e.run.lines())
	}
	s, err := tpmkey.NewSigner(e.tpm.Open, blob, enc.stdin)
	if err != nil {
		e.t.Fatal(err)
	}
	if err := s.Check(); err != nil {
		e.t.Fatalf("the key in the TPM does not sign with the sealed auth value: %v", err)
	}
	if !s.Public().(interface{ Equal(crypto.PublicKey) bool }).Equal(chain[0].PublicKey) {
		e.t.Fatal("the key in the TPM is not the key of the certificate")
	}
	return s
}

func TestInstallKeepsTheKeyInTheTPM(t *testing.T) {
	e := newEnv(t)
	e.tpm = simulated(t)
	if err := Run(context.Background(), e.deps(), e.flags()); err != nil {
		t.Fatalf("%v\n%s", err, e.ui.screen())
	}
	if _, err := os.Stat(e.path(filepath.Join(CredentialDir, CertCredential))); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the PEM credential is on disk: %v", err)
	}
	for _, c := range e.run.calls {
		if bytes.Contains(c.stdin, []byte("PRIVATE KEY")) {
			t.Fatalf("the private key went to %s", c.line)
		}
	}
	if e.mode(KeyPath) != 0o600 || e.mode(KeyDir) != 0o700 {
		t.Fatalf("key file mode %v, directory %v", e.mode(KeyPath), e.mode(KeyDir))
	}
	e.tpmKey()

	c, err := config.Parse(e.read(ConfigPath), e.lookup)
	if err != nil {
		t.Fatal(err)
	}
	if c.Key.Storage != config.KeyStorageTPM || c.Key.Approval != config.ApprovalAgent {
		t.Fatalf("key %+v", c.Key)
	}
	service := e.unit(ServiceUnit)
	for key, want := range map[string][]string{
		"LoadCredential":          {broker.KeyCredential + ":" + KeyPath},
		"LoadCredentialEncrypted": {broker.KeyAuthCredential},
		"SupplementaryGroups":     {tpmGroup},
		"DeviceAllow":             {tpmNode + " rw"},
		"DevicePolicy":            {"closed"},
		"PrivateDevices":          nil,
	} {
		if !slices.Equal(service[key], want) {
			t.Errorf("%s: %s=%v, want %v", ServiceUnit, key, service[key], want)
		}
	}
	if !strings.Contains(e.ui.screen(), "✓ "+i18n.ES.S().KeyInTPM) {
		t.Fatalf("the screen does not say where the key is:\n%s", e.ui.screen())
	}
}

func TestATPMThatCannotHoldTheKeyKeepsTheEncryptedCertificate(t *testing.T) {
	sim := simulated(t)
	cases := map[string]*TPMDevice{
		"no TPM device":      nil,
		"no TPM2_Import":     {Open: func() (transport.TPMCloser, error) { return refusesImport{simTPM}, nil }, Group: tpmGroup},
		"no group to use it": {Open: sim.Open},
	}
	for name, tpm := range cases {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.tpm = tpm
			if err := Run(context.Background(), e.deps(), e.flags()); err != nil {
				t.Fatalf("%v\n%s", err, e.ui.screen())
			}
			if _, err := os.Stat(e.path(KeyPath)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("a key file without a TPM to hold it: %v", err)
			}
			if e.run.ran("systemd-creds encrypt --with-key=host+tpm2 --name="+CertCredential) == nil {
				t.Fatalf("the certificate was not sealed as before: %v", e.run.lines())
			}
			if st := e.settings(); st.KeyStorage != "" {
				t.Fatalf("key storage %q", st.KeyStorage)
			}
			screen := e.ui.screen()
			for _, want := range []string{"! " + i18n.ES.S().KeyTPMFallback, "✓ " + i18n.ES.S().Encrypted} {
				if !strings.Contains(screen, want) {
					t.Errorf("the screen lacks %q:\n%s", want, screen)
				}
			}
		})
	}
}

func TestNoTPMLeavesTheTPMAlone(t *testing.T) {
	e := newEnv(t)
	e.m.tpm = errors.New("no TPM")
	opened := false
	e.tpm = &TPMDevice{Open: func() (transport.TPMCloser, error) { opened = true; return nil, errors.New("no TPM") }}
	o := e.flags()
	o.NoTPM = true
	if err := Run(context.Background(), e.deps(), o); err != nil {
		t.Fatalf("%v\n%s", err, e.ui.screen())
	}
	if opened || strings.Contains(e.ui.screen(), i18n.ES.S().KeyTPMFallback) {
		t.Fatalf("--no-tpm looked for a TPM to hold the key:\n%s", e.ui.screen())
	}
}

// The settings say how systemd-creds seals the key credential, so doctor
// and aeat security never claim a TPM that --no-tpm left out.
func TestTheSettingsSayHowTheCredentialIsSealed(t *testing.T) {
	noTPM := newEnv(t)
	noTPM.m.tpm = errors.New("no TPM")
	o := noTPM.flags()
	o.NoTPM = true
	if err := Run(context.Background(), noTPM.deps(), o); err != nil {
		t.Fatalf("%v\n%s", err, noTPM.ui.screen())
	}
	if st := noTPM.settings(); st.KeySealed != config.SealedHost {
		t.Errorf("--no-tpm: sealed %q", st.KeySealed)
	}
	withTPM := newEnv(t)
	if err := Run(context.Background(), withTPM.deps(), withTPM.flags()); err != nil {
		t.Fatalf("%v\n%s", err, withTPM.ui.screen())
	}
	if st := withTPM.settings(); st.KeySealed != config.SealedTPM {
		t.Errorf("TPM: sealed %q", st.KeySealed)
	}
	if st := inTPM(t).settings(); st.KeySealed != "" {
		t.Errorf("key in the TPM: sealed %q", st.KeySealed)
	}
}

// inTPM is a machine set up with the key in the TPM.
func inTPM(t *testing.T) *env {
	t.Helper()
	e := newEnv(t)
	e.tpm = simulated(t)
	if err := Run(context.Background(), e.deps(), e.flags()); err != nil {
		t.Fatalf("%v\n%s", err, e.ui.screen())
	}
	e.ui = &fakeUI{answers: map[QuestionID][]Answer{}}
	e.run.calls = nil
	return e
}

func TestRenewalPutsTheNewKeyInTheTPM(t *testing.T) {
	e := inTPM(t)
	old := string(e.read(KeyPath))
	if err := Run(context.Background(), e.deps(), e.renewal()); err != nil {
		t.Fatalf("%v\n%s", err, e.ui.screen())
	}
	if string(e.read(KeyPath)) == old {
		t.Fatal("the key file was not replaced")
	}
	e.tpmKey()
	if e.exists(filepath.Join(CredentialDir, CertCredential)) {
		t.Fatal("the renewal wrote a PEM credential")
	}
}

func TestFailedRenewalKeepsTheOldKeyInTheTPM(t *testing.T) {
	e := inTPM(t)
	before := e.snapshot()
	e.b.selftestErr = &proto.Error{Code: proto.CodeCertRejected}
	err := Run(context.Background(), e.deps(), e.renewal())
	wantError(t, err, proto.CodeCertRejected)
	after := e.snapshot()
	delete(after, e.cert) // the new .p12 is kept: it is not a file of root
	if !maps.Equal(before, after) {
		t.Fatalf("the files changed:\nbefore %v\nafter  %v", slices.Sorted(maps.Keys(before)), slices.Sorted(maps.Keys(after)))
	}
}

func TestUninstallRemovesTheKeyInTheTPM(t *testing.T) {
	e := inTPM(t)
	o := adminOptions()
	o.Yes = true
	if removed, err := Uninstall(context.Background(), e.deps(), o); err != nil || !removed {
		t.Fatalf("removed %t, %v\n%s", removed, err, e.ui.screen())
	}
	if files := e.files(); len(files) != 0 {
		t.Fatalf("left behind: %v", files)
	}
	if e.exists(KeyDir) {
		t.Errorf("%s is still there", KeyDir)
	}
}

func sealedWith(sealed string) config.Settings {
	st := hereSettings(userAgent)
	st.KeySealed = sealed
	return st
}

func TestDoctorSaysWhereTheKeyIs(t *testing.T) {
	sec := i18n.EN.Sec()
	inside := hereSettings(userAgent)
	inside.KeyStorage, inside.Approval = config.KeyStorageTPM, config.ApprovalAgent
	cases := []struct {
		name  string
		st    config.Settings
		tpm   bool
		root  bool
		state CheckState
		text  string
	}{
		{"in the TPM", inside, true, true, StateOK, sec.KeyInTPM},
		{"encrypted, and the TPM could hold it", sealedWith(config.SealedTPM), true, true, StateWarning, sec.KeyExportable},
		{"encrypted, and no TPM could hold it", sealedWith(config.SealedTPM), false, true, StateOK, sec.KeyExportable},
		{"encrypted, without root to ask the TPM", sealedWith(config.SealedTPM), true, false, StateOK, sec.KeyExportable},
		{"sealed with the host key only", sealedWith(config.SealedHost), false, true, StateWarning, sec.KeyHostOnly},
		{"sealing not recorded", hereSettings(userAgent), false, true, StateOK, sec.KeySealUnknown},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			if tc.tpm {
				e.tpm = simulated(t)
			}
			e.configure(tc.st)
			o := DoctorOptions{Root: tc.root, Status: notCaller}
			c := e.doctor(o).check(t, CheckKey)
			if c.State != tc.state || c.Text != tc.text {
				t.Fatalf("%+v", c)
			}
			if c.State == StateWarning && tc.tpm && !strings.Contains(c.Fix, FlagTPMKey) {
				t.Fatalf("the fix does not move the key: %+v", c)
			}
		})
	}
}

// Root on the machine can take an encrypted key, but only use a key in the
// TPM: the risks of doctor say which.
func TestDoctorRiskOfRootFollowsWhereTheKeyIs(t *testing.T) {
	sec := i18n.EN.Sec()
	inside := hereSettings(userAgent)
	inside.KeyStorage, inside.Approval = config.KeyStorageTPM, config.ApprovalAgent
	for _, tc := range []struct {
		name string
		st   config.Settings
		risk string
	}{
		{"in the TPM", inside, sec.RiskMoveTPM},
		{"encrypted", hereSettings(userAgent), sec.RiskMove},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			e.tpm = simulated(t)
			e.configure(tc.st)
			r := e.doctor(DoctorOptions{Root: true, Status: notCaller})
			if !slices.Contains(r.Risks, tc.risk) {
				t.Fatalf("risks %q, want %q", r.Risks, tc.risk)
			}
		})
	}
}

// oldStyle is a machine set up before the key could live in the TPM.
func oldStyle(t *testing.T) *env {
	t.Helper()
	e := newEnv(t)
	if err := Run(context.Background(), e.deps(), e.flags()); err != nil {
		t.Fatalf("%v\n%s", err, e.ui.screen())
	}
	e.ui = &fakeUI{answers: map[QuestionID][]Answer{}}
	e.tpm = simulated(t)
	return e
}

// snapshot is every file under the root with its content.
func (e *env) snapshot() map[string]string {
	e.t.Helper()
	out := map[string]string{}
	for _, f := range e.files() {
		out[f] = string(e.read(f))
	}
	return out
}

func TestTheMenuMovesTheKeyIntoTheTPM(t *testing.T) {
	e := oldStyle(t)
	e.ui.answers[QuestionAction] = []Answer{{Values: []string{ValueTPMKey}}}
	if err := Run(context.Background(), e.deps(), Options{Lang: i18n.ES, Interactive: true}); err != nil {
		t.Fatalf("%v\n%s", err, e.ui.screen())
	}
	e.tpmKey()
	if e.exists(filepath.Join(CredentialDir, CertCredential)) {
		t.Fatal("the PEM credential is still on disk")
	}
}

func TestMoveTheKeyIntoTheTPM(t *testing.T) {
	e := oldStyle(t)
	if err := Run(context.Background(), e.deps(), Options{Lang: i18n.ES, TPMKey: true}); err != nil {
		t.Fatalf("%v\n%s", err, e.ui.screen())
	}
	if len(e.ui.asked) != 0 || len(e.ui.prompts) != 0 {
		t.Fatalf("--tpm-key asked %v %v", e.ui.asked, e.ui.prompts)
	}
	e.tpmKey()
	if _, err := os.Stat(e.path(filepath.Join(CredentialDir, CertCredential))); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the PEM credential is still on disk: %v", err)
	}
	if st := e.settings(); st.KeyStorage != config.KeyStorageTPM {
		t.Fatalf("key storage %q", st.KeyStorage)
	}
	if e.unit(ServiceUnit)["LoadCredential"] == nil || e.run.ran("systemctl restart "+ServiceUnit) == nil {
		t.Fatalf("the broker was not restarted on the new unit: %v", e.run.lines())
	}
	if e.b.selftests != 2 {
		t.Fatalf("%d self-tests, want the one of the move", e.b.selftests-1)
	}
	if !strings.Contains(e.ui.screen(), "✓ "+i18n.ES.S().KeyMoved) {
		t.Fatalf("the screen:\n%s", e.ui.screen())
	}

	// The menu no longer offers the move, and --tpm-key has nothing to move.
	e.ui = &fakeUI{answers: map[QuestionID][]Answer{QuestionAction: {{Values: []string{ValueNothing}}}}}
	if err := Run(context.Background(), e.deps(), Options{Lang: i18n.ES, Interactive: true}); err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(e.ui.questions[0].Options, func(o Option) bool { return o.Value == ValueTPMKey }) {
		t.Fatal("the menu offers to move a key that is in the TPM")
	}
	e.ui = &fakeUI{answers: map[QuestionID][]Answer{}}
	err := Run(context.Background(), e.deps(), Options{Lang: i18n.ES, TPMKey: true})
	if err != nil || !strings.Contains(e.ui.screen(), i18n.ES.S().KeyAlreadyInTPM) {
		t.Fatalf("%v\n%s", err, e.ui.screen())
	}
}

func TestAFailedMoveLeavesTheMachineAsItWas(t *testing.T) {
	cases := map[string]func(e *env){
		"the self-test fails": func(e *env) {
			e.b.selftestErr = &proto.Error{Code: proto.CodeCertRejected, Message: "rejected"}
		},
		"the restart fails": func(e *env) {
			e.run.fail = map[string]error{"systemctl restart": errors.New("unit failed")}
		},
		"the TPM has no TPM2_Import": func(e *env) {
			e.tpm = &TPMDevice{Open: func() (transport.TPMCloser, error) { return refusesImport{simTPM}, nil }, Group: tpmGroup}
		},
	}
	for name, breakIt := range cases {
		t.Run(name, func(t *testing.T) {
			e := oldStyle(t)
			before := e.snapshot()
			breakIt(e)
			err := Run(context.Background(), e.deps(), Options{Lang: i18n.ES, TPMKey: true})
			if err == nil {
				t.Fatalf("the move went on:\n%s", e.ui.screen())
			}
			if after := e.snapshot(); !maps.Equal(before, after) {
				t.Fatalf("the files changed:\nbefore %v\nafter  %v", slices.Sorted(maps.Keys(before)), slices.Sorted(maps.Keys(after)))
			}
			if !strings.Contains(e.ui.screen(), i18n.ES.S().KeyNotMoved) {
				t.Fatalf("the screen:\n%s", e.ui.screen())
			}
		})
	}
}
