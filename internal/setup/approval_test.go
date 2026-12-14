package setup

import (
	"context"
	"encoding/binary"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-tpm/tpm2"
	"github.com/google/go-tpm/tpm2/transport"

	"github.com/uesteibar/aeat-cli/internal/broker"
	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/i18n"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/tpmkey"
)

const (
	keyPassword   = "una frase larga de prueba"
	otherPassword = "otra frase larga distinta"
)

var authSealed = "systemd-creds encrypt --with-key=host+tpm2 --name=" + broker.KeyAuthCredential

// signsWith checks that the key file signs with the auth value of password.
func (e *env) signsWith(password string) {
	e.t.Helper()
	_, blob, err := tpmkey.DecodeFile(e.read(KeyPath))
	if err != nil {
		e.t.Fatal(err)
	}
	s, err := tpmkey.NewSigner(e.tpm.Open, blob, tpmkey.AuthFromPassword([]byte(password)))
	if err == nil {
		err = s.Check()
	}
	if err != nil {
		e.t.Fatalf("the key does not sign with the password: %v", err)
	}
}

// humanFlags is a scripted install that asks a password at each use.
func (e *env) humanFlags() Options {
	o := e.flags()
	o.Approval = config.ApprovalHuman
	e.ui.passwords = []string{keyPassword, keyPassword, certPassword}
	return o
}

func TestAPasswordAtEachUse(t *testing.T) {
	e := newEnv(t)
	e.tpm = simulated(t)
	if err := Run(context.Background(), e.deps(), e.humanFlags()); err != nil {
		t.Fatalf("%v\n%s", err, e.ui.screen())
	}
	e.signsWith(keyPassword)
	if e.run.ran(authSealed) != nil || e.exists(filepath.Join(CredentialDir, broker.KeyAuthCredential)) {
		t.Fatal("setup stored an auth value of a broker that asks a password")
	}
	if st := e.settings(); st.Approval != config.ApprovalHuman {
		t.Fatalf("approval %q", st.Approval)
	}
	if got := e.unit(ServiceUnit)["LoadCredentialEncrypted"]; got != nil {
		t.Fatalf("LoadCredentialEncrypted=%v", got)
	}
	if len(e.b.approvals) == 0 || e.b.approvals[0] == nil || e.b.approvals[0].Password != keyPassword {
		t.Fatalf("the self-test went without the password: %+v", e.b.approvals)
	}
	s := i18n.ES.S()
	if e.ui.secrets[0].Warning != s.ApprovalNotP12 {
		t.Fatalf("the password question does not say it is not the .p12 one: %+v", e.ui.secrets[0])
	}
}

func TestANewPasswordIsLongAndTypedTwice(t *testing.T) {
	e := newEnv(t)
	e.tpm = simulated(t)
	o := e.humanFlags()
	e.ui.passwords = []string{"corta", keyPassword, otherPassword, keyPassword, keyPassword, certPassword}
	if err := Run(context.Background(), e.deps(), o); err != nil {
		t.Fatalf("%v\n%s", err, e.ui.screen())
	}
	e.signsWith(keyPassword)
	// The rule stands above the prompt, and each new try says there why the
	// last one failed and how many are left.
	s := i18n.ES.S()
	rule := fmt.Sprintf(s.PasswordRule, minPassword)
	failures := []string{
		"",
		s.PasswordTooShort + " " + fmt.Sprintf(s.TriesLeft, 2),
		"", // the repetition
		s.PasswordsDiffer + " " + fmt.Sprintf(s.TriesLeft, 1),
		"",
	}
	for i, want := range failures {
		if q := e.ui.secrets[i]; q.Rule != rule || q.Failure != want {
			t.Errorf("question %d: rule %q, failure %q, want %q", i, q.Rule, q.Failure, want)
		}
	}
	if strings.Contains(e.ui.screen(), s.PasswordTooShort) || strings.Contains(e.ui.screen(), s.PasswordsDiffer) {
		t.Errorf("a failed try adds lines to the screen:\n%s", e.ui.screen())
	}
}

func TestAPasswordAtEachUseNeedsTheKeyInTheTPM(t *testing.T) {
	e := newEnv(t)
	err := Run(context.Background(), e.deps(), e.humanFlags())
	wantError(t, err, proto.CodeInvalidArgument)
	if e.exists(ConfigPath) || !strings.Contains(e.ui.screen(), i18n.ES.S().ApprovalNeedsTPM) {
		t.Fatalf("installed, or the screen does not say why:\n%s", e.ui.screen())
	}
}

func TestTheApprovalQuestion(t *testing.T) {
	for name, tpm := range map[string]bool{"with a TPM that holds the key": true, "without": false} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			if tpm {
				e.tpm = simulated(t)
			}
			o := e.flags()
			o.Interactive = true
			e.ui.answers[QuestionCertificates] = []Answer{{Values: []string{config.CertificatesRequestOff}}}
			e.ui.answers[QuestionApproval] = []Answer{{Values: []string{config.ApprovalAgent}}}
			if err := Run(context.Background(), e.deps(), o); err != nil {
				t.Fatalf("%v\n%s", err, e.ui.screen())
			}
			i := slices.Index(e.ui.asked, QuestionApproval)
			if tpm != (i >= 0) {
				t.Fatalf("asked %v", e.ui.asked)
			}
			if tpm && e.ui.questions[i].Step != "1/3" {
				t.Fatalf("step %q, want 1/3: approval, certificates, the .p12 password", e.ui.questions[i].Step)
			}
		})
	}
}

// changed runs setup on an installation to change the approval.
func (e *env) changed(to string, passwords ...string) error {
	e.ui = &fakeUI{answers: map[QuestionID][]Answer{}, passwords: passwords}
	e.run.calls = nil
	e.b.approvals = nil
	return Run(context.Background(), e.deps(), Options{Lang: i18n.ES, Approval: to})
}

func TestChangeTheApproval(t *testing.T) {
	e := inTPM(t)
	if err := e.changed(config.ApprovalHuman, keyPassword, keyPassword); err != nil {
		t.Fatalf("%v\n%s", err, e.ui.screen())
	}
	e.signsWith(keyPassword)
	if st := e.settings(); st.Approval != config.ApprovalHuman {
		t.Fatalf("approval %q", st.Approval)
	}
	if e.exists(filepath.Join(CredentialDir, broker.KeyAuthCredential)) || e.unit(ServiceUnit)["LoadCredentialEncrypted"] != nil {
		t.Fatal("the auth value of the permanent authorization stays")
	}
	if len(e.b.approvals) == 0 || e.b.approvals[0] == nil || e.b.approvals[0].Password != keyPassword {
		t.Fatalf("the self-test went without the password: %+v", e.b.approvals)
	}

	before := e.snapshot()
	err := e.changed(config.ApprovalAgent, otherPassword)
	wantError(t, err, proto.CodeApprovalWrong)
	resetLockout(t, e.tpm)
	if !maps.Equal(before, e.snapshot()) || !strings.Contains(e.ui.screen(), i18n.ES.S().ApprovalWrong) {
		t.Fatalf("a wrong password changed files, or the screen does not say it:\n%s", e.ui.screen())
	}

	if err := e.changed(config.ApprovalAgent, keyPassword); err != nil {
		t.Fatalf("%v\n%s", err, e.ui.screen())
	}
	e.tpmKey()
	if st := e.settings(); st.Approval == config.ApprovalHuman {
		t.Fatalf("approval %q", st.Approval)
	}
	if e.unit(ServiceUnit)["LoadCredentialEncrypted"] == nil {
		t.Fatal("the broker does not load the auth value of the permanent authorization")
	}
}

func TestTheMenuChangesTheApproval(t *testing.T) {
	e := inTPM(t)
	e.ui.answers[QuestionAction] = []Answer{{Values: []string{ValueApproval}}}
	e.ui.answers[QuestionApproval] = []Answer{{Values: []string{config.ApprovalHuman}}}
	e.ui.passwords = []string{keyPassword, keyPassword}
	if err := Run(context.Background(), e.deps(), Options{Lang: i18n.ES, Interactive: true}); err != nil {
		t.Fatalf("%v\n%s", err, e.ui.screen())
	}
	e.signsWith(keyPassword)
}

// refusesChange is a TPM without TPM2_ObjectChangeAuth.
type refusesChange struct{ transport.TPM }

func (r refusesChange) Send(cmd []byte) ([]byte, error) {
	if len(cmd) >= 10 && binary.BigEndian.Uint32(cmd[6:10]) == uint32(tpm2.TPMCCObjectChangeAuth) {
		rsp := make([]byte, 10)
		binary.BigEndian.PutUint16(rsp[0:], uint16(tpm2.TPMSTNoSessions))
		binary.BigEndian.PutUint32(rsp[2:], 10)
		binary.BigEndian.PutUint32(rsp[6:], rcCommandCode)
		return rsp, nil
	}
	return r.TPM.Send(cmd)
}

func (refusesChange) Close() error { return nil }

func TestATPMThatRefusesTheChangeNeedsTheCertificate(t *testing.T) {
	e := inTPM(t)
	before := e.snapshot()
	e.tpm = &TPMDevice{Open: func() (transport.TPMCloser, error) { return refusesChange{simTPM}, nil }, Group: tpmGroup}
	err := e.changed(config.ApprovalHuman, keyPassword, keyPassword)
	if err == nil || !maps.Equal(before, e.snapshot()) {
		t.Fatalf("%v: the change went on", err)
	}
	if !strings.Contains(e.ui.screen(), i18n.ES.S().ApprovalNeedsCert) {
		t.Fatalf("the screen does not say the certificate is needed:\n%s", e.ui.screen())
	}

	// With the certificate the key goes in again under the password.
	e.tpm = simulated(t)
	e.cert, e.certData = e.newCert(testNow.AddDate(3, 0, 0))
	e.ui = &fakeUI{answers: map[QuestionID][]Answer{}, passwords: []string{certPassword, keyPassword, keyPassword}}
	o := Options{Lang: i18n.ES, CertFile: e.cert, YesDeleteCert: true, Approval: config.ApprovalHuman}
	if err := Run(context.Background(), e.deps(), o); err != nil {
		t.Fatalf("%v\n%s", err, e.ui.screen())
	}
	e.signsWith(keyPassword)
	if st := e.settings(); st.Approval != config.ApprovalHuman {
		t.Fatalf("approval %q", st.Approval)
	}
}

func TestDoctorWithAPasswordAtEachUse(t *testing.T) {
	e := newEnv(t)
	e.tpm = simulated(t)
	if err := Run(context.Background(), e.deps(), e.humanFlags()); err != nil {
		t.Fatalf("%v\n%s", err, e.ui.screen())
	}
	sec := i18n.EN.Sec()
	r := e.doctor(DoctorOptions{Root: true, Status: notCaller})
	if c := r.check(t, CheckApproval); c.State != StateWarning || c.Text != sec.ApprovalNoTimer {
		t.Fatalf("approval: %+v", c)
	}
	if c := r.check(t, CheckLockout); c.State != StateOK {
		t.Fatalf("lockout: %+v", c)
	}

	// One wrong password locks a TPM that allows one failure.
	lockoutCommand(t, e.tpm, ccDAParameters, 1, daSeconds, daSeconds)
	t.Cleanup(func() {
		lockoutCommand(t, e.tpm, ccDAParameters, daTries, daSeconds, daSeconds)
		resetLockout(t, e.tpm)
	})
	_, blob, err := tpmkey.DecodeFile(e.read(KeyPath))
	if err != nil {
		t.Fatal(err)
	}
	s, err := tpmkey.NewSigner(e.tpm.Open, blob, tpmkey.AuthFromPassword([]byte(otherPassword)))
	if err == nil {
		err = s.Check()
	}
	if err == nil {
		t.Fatal("a wrong password signs")
	}
	c := e.doctor(DoctorOptions{Root: true, Status: notCaller}).check(t, CheckLockout)
	if c.State != StateFailed || !strings.Contains(c.Text, fmt.Sprintf(sec.LockoutWait, daSeconds/60)) {
		t.Fatalf("lockout: %+v", c)
	}

	if c := e.doctor(DoctorOptions{Status: notCaller}).check(t, CheckLockout); c.State != StateSkipped {
		t.Fatalf("lockout without root: %+v", c)
	}
}

// Commands of the lockout hierarchy that go-tpm does not have, and the
// dictionary attack protection the tests leave behind.
const (
	ccDAReset      = 0x00000139 // TPM2_DictionaryAttackLockReset
	ccDAParameters = 0x0000013A // TPM2_DictionaryAttackParameters
	daTries        = 32
	daSeconds      = 120
)

// resetLockout clears the failures that a wrong password counted.
func resetLockout(t *testing.T, d *TPMDevice) {
	t.Helper()
	lockoutCommand(t, d, ccDAReset)
}

// lockoutCommand runs cc with the empty lockout auth of the simulator and
// params, each a UINT32.
func lockoutCommand(t *testing.T, d *TPMDevice, cc uint32, params ...uint32) {
	t.Helper()
	tpm, err := d.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer tpm.Close()
	be := binary.BigEndian
	cmd := be.AppendUint16(nil, uint16(tpm2.TPMSTSessions))
	cmd = be.AppendUint32(cmd, 0) // size, below
	cmd = be.AppendUint32(cmd, cc)
	cmd = be.AppendUint32(cmd, uint32(tpm2.TPMRHLockout))
	cmd = be.AppendUint32(cmd, 9) // one password session, empty
	cmd = be.AppendUint32(cmd, uint32(tpm2.TPMRSPW))
	cmd = append(cmd, 0, 0, 0, 0, 0) // nonce, attributes, hmac
	for _, p := range params {
		cmd = be.AppendUint32(cmd, p)
	}
	be.PutUint32(cmd[2:], uint32(len(cmd)))
	rsp, err := tpm.Send(cmd)
	if err != nil {
		t.Fatal(err)
	}
	if rc := be.Uint32(rsp[6:10]); rc != 0 {
		t.Fatalf("command %#x: %v", cc, tpm2.TPMRC(rc))
	}
}
