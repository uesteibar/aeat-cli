package setup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"unicode/utf8"

	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/tpmkey"
)

// minPassword is the least number of characters of a new password.
const minPassword = 12

// tpmFits says, once per run, whether the TPM could hold the key.
func (s *session) tpmFits() bool {
	if !s.fitsKnown {
		s.fits, s.fitsKnown = keyFitsTPM(s.d.TPM), true
	}
	return s.fits
}

// asksApproval says whether the install asks how the use is authorized.
func (s *session) asksApproval() bool {
	return s.o.Interactive && s.o.Approval == "" && (s.mac() || s.tpmFits())
}

// minPasswordLen is the least number of characters of a new password on
// this system.
func (s *session) minPasswordLen() int {
	if s.mac() {
		return minMacPassword
	}
	return minPassword
}

// human says whether the broker asks for a password at each use.
func (s *session) human() bool { return s.o.Approval == config.ApprovalHuman }

// approvalName is the approval a in the words of the screen.
func (s *session) approvalName(a string) string {
	if a == config.ApprovalHuman {
		return s.t.ApprovalEachUse
	}
	return s.t.ApprovalPermanent
}

// approvalReq is the approval that the verbs of setup send to the broker:
// the password of a broker that asks one, or nil.
func (s *session) approvalReq() *proto.Approval {
	if s.password == nil {
		return nil
	}
	return &proto.Approval{Password: string(s.password)}
}

// validApproval refuses a value of --approval that is not known.
func (s *session) validApproval() error {
	switch s.o.Approval {
	case "", config.ApprovalAgent, config.ApprovalHuman:
		return nil
	}
	return refuse("approval %q", s.o.Approval)
}

// approval is the install step that chooses how the use of the
// certificate is authorized. Without the key in the TPM only the
// permanent authorization exists.
func (s *session) approval(ctx context.Context) error {
	if err := s.validApproval(); err != nil {
		return err
	}
	if !s.keyTPM && !s.mac() {
		if s.human() {
			return s.needsTPM(s.t.NothingInstalled)
		}
		return nil
	}
	if s.asksApproval() {
		a, err := s.d.UI.Ask(ctx, s.approvalQuestion())
		if err != nil {
			return err
		}
		s.o.Approval = first(a.Values)
	}
	if s.o.Approval == "" {
		s.o.Approval = config.ApprovalAgent
	}
	s.line(MarkOK, fmt.Sprintf(s.t.ApprovalChosen, s.approvalName(s.o.Approval)))
	if s.human() {
		return s.newPassword(ctx)
	}
	return nil
}

func (s *session) approvalQuestion() Question {
	return Question{
		ID: QuestionApproval, Kind: AskChoice, Step: s.step(), Text: s.t.ApprovalQuestion, Hint: s.t.ChoiceHint,
		Default: config.ApprovalAgent,
		Options: []Option{
			{Value: config.ApprovalAgent, Label: s.t.ApprovalAgentLabel, Note: s.t.ApprovalAgentNote},
			{Value: config.ApprovalHuman, Label: s.t.ApprovalHumanLabel, Note: s.t.ApprovalHumanNote},
		},
	}
}

// needsTPM refuses a password at each use where the key cannot live in
// the TPM; nothing says that nothing was installed or changed.
func (s *session) needsTPM(nothing string) error {
	s.line(MarkFailed, s.t.ApprovalNeedsTPM, nothing)
	return refuse("approval %s needs the key in the TPM", config.ApprovalHuman)
}

// newPassword asks twice for the password of a broker that asks one at
// each use, up to three times, and keeps it in s.password.
func (s *session) newPassword(ctx context.Context) error {
	q := Secret{Text: s.t.NewPasswordQuestion, Warning: s.t.ApprovalNotP12, Prompt: s.t.NewPasswordPrompt}
	minLen := s.minPasswordLen()
	q.Rule = s.passwordRule()
	for try := 1; ; try++ {
		pw, err := s.password1(ctx, q)
		if err != nil {
			return err
		}
		again := q
		again.Prompt, again.Failure = s.t.RepeatPasswordPrompt, ""
		var repeat []byte
		if utf8.RuneCount(pw) >= minLen {
			if repeat, err = s.password1(ctx, again); err != nil {
				clear(pw)
				return err
			}
		}
		var why string
		switch {
		case utf8.RuneCount(pw) < minLen:
			why = s.t.PasswordTooShort
		case string(pw) != string(repeat):
			why = s.t.PasswordsDiffer
		default:
			clear(repeat)
			s.password = pw
			return nil
		}
		clear(pw)
		clear(repeat)
		if try == passwordTries {
			s.line(MarkFailed, why)
			s.line(MarkFailed, s.t.TooManyTries)
			return refuse("three bad new passwords")
		}
		// The next question says it above its prompt, in the same place.
		q.Failure = why + " " + fmt.Sprintf(s.t.TriesLeft, passwordTries-try)
	}
}

// password1 asks one password; without a terminal it refuses.
func (s *session) password1(ctx context.Context, q Secret) ([]byte, error) {
	pw, err := s.d.UI.Password(ctx, q)
	if errors.Is(err, ErrNoTerminal) {
		s.line(MarkFailed, s.t.NeedTerminal, s.t.NothingChanged)
		return nil, refuse("%v", err)
	}
	return pw, err
}

// keyAuth is the auth value of the key that storeKey imports: from the
// password, or random for a permanent authorization.
func (s *session) keyAuth() ([]byte, error) {
	if s.human() {
		return tpmkey.AuthFromPassword(s.password), nil
	}
	return tpmkey.RandomAuth()
}

// changeApproval changes how the use of the certificate is authorized on
// an installation with the key in the TPM: the TPM gives the key a new
// auth value, then the broker restarts and the self-test runs. A failure
// leaves the machine as it was.
func (s *session) changeApproval(ctx context.Context, old config.Settings) error {
	defer clear(s.password)
	if err := s.validApproval(); err != nil {
		return err
	}
	if s.mac() {
		return s.macChangeApproval(ctx, old)
	}
	from := old.Approval
	if from == "" {
		from = config.ApprovalAgent
	}
	if old.KeyStorage != config.KeyStorageTPM {
		if s.human() {
			return s.needsTPM(s.t.NothingChanged)
		}
		from = config.ApprovalAgent
	}
	if s.o.Approval == from {
		s.line(MarkOK, fmt.Sprintf(s.t.ApprovalSame, s.approvalName(from)))
		return nil
	}
	oldAuth, err := s.currentAuth(ctx, from)
	defer clear(oldAuth)
	if err != nil {
		return err
	}
	if s.human() {
		if err := s.newPassword(ctx); err != nil {
			return s.stopped(ctx, err)
		}
	}
	newAuth, err := s.keyAuth()
	defer clear(newAuth)
	if err != nil {
		return &Error{Code: proto.CodeInternal, Err: err}
	}
	data, err := os.ReadFile(s.path(KeyPath))
	if err != nil {
		s.line(MarkFailed, fmt.Sprintf(s.t.InstallFailed, err), s.t.NothingChanged)
		return &Error{Code: proto.CodeInternal, Err: err}
	}
	chain, blob, err := tpmkey.DecodeFile(data)
	if err == nil {
		blob, err = tpmkey.ChangeAuth(s.d.TPM.Open, blob, oldAuth, newAuth)
	}
	if err != nil {
		return s.authRefused(err)
	}
	file, err := tpmkey.EncodeFile(chain, blob)
	if err != nil {
		return &Error{Code: proto.CodeInternal, Err: err}
	}

	cur := old
	cur.Approval = s.o.Approval
	c := &changes{root: s.d.Root, run: s.d.Run}
	restart := []string{"restart", ServiceUnit}
	// Registered first, so it runs last: the old files are back by then.
	c.onUndo(func(ctx context.Context) error {
		_, err := s.d.Run.Run(ctx, nil, cmdSystemctl, restart...)
		return err
	})
	err = c.write(KeyPath, file, modeCredential)
	if err == nil && !s.human() {
		err = c.encrypt(ctx, KeyAuthCredential, newAuth, false)
	}
	if err == nil {
		err = s.editConfig(c, func(st *config.Settings) error {
			st.Approval = s.o.Approval
			return nil
		})
	}
	if err == nil {
		err = c.writeUnits(ctx, unitsOf(cur))
	}
	if err == nil {
		err = c.systemctl(ctx, nil, restart...)
	}
	if err != nil {
		s.line(MarkFailed, fmt.Sprintf(s.t.InstallFailed, err))
		return s.keepApproval(ctx, c, &Error{Code: proto.CodeInternal, Err: err})
	}
	if serr := s.selftest(ctx); serr != nil || ctx.Err() != nil {
		return s.keepApproval(ctx, c, serr)
	}
	if s.human() {
		if err := removeFile(s.path(filepath.Join(CredentialDir, KeyAuthCredential))); err != nil {
			s.line(MarkWarning, fmt.Sprintf(s.t.InstallFailed, err))
		}
	}
	s.line(MarkOK, fmt.Sprintf(s.t.ApprovalChosen, s.approvalName(s.o.Approval)))
	return nil
}

// currentAuth is the auth value the key has now: from the password a
// person types, or the credential of the permanent authorization.
func (s *session) currentAuth(ctx context.Context, from string) ([]byte, error) {
	if from == config.ApprovalHuman {
		pw, err := s.password1(ctx, Secret{Text: s.t.CurrentPasswordQ, Prompt: s.t.CurrentPassword})
		if err != nil {
			return nil, s.stopped(ctx, err)
		}
		defer clear(pw)
		return tpmkey.AuthFromPassword(pw), nil
	}
	credential := s.path(filepath.Join(CredentialDir, KeyAuthCredential))
	auth, err := s.d.Run.Run(ctx, nil, cmdSystemdCreds, "decrypt", "--name="+KeyAuthCredential, credential, "-")
	if err != nil {
		s.line(MarkFailed, fmt.Sprintf(s.t.InstallFailed, err), s.t.NothingChanged)
		return nil, &Error{Code: proto.CodeInternal, Err: err}
	}
	return auth, nil
}

// authRefused is the end of a change the TPM did not make.
func (s *session) authRefused(err error) error {
	switch {
	case errors.Is(err, tpmkey.ErrWrongAuth):
		s.line(MarkFailed, s.t.ApprovalWrong, s.t.NothingChanged)
		return fail(proto.CodeApprovalWrong, "%v", err)
	case errors.Is(err, tpmkey.ErrLockedOut):
		s.line(MarkFailed, s.t.ApprovalLockedOut, s.t.NothingChanged)
		return fail(proto.CodeTPMLockedOut, "%v", err)
	}
	s.show(Event{Kind: KindLine, Mark: MarkFailed, Text: s.t.ApprovalNeedsCert,
		Hint: fmt.Sprintf(s.t.ApprovalNeedsCertFix, s.o.Approval)})
	s.line(MarkNone, s.t.NothingChanged)
	return refuse("change the auth value: %v", err)
}

// keepApproval undoes a change of the approval that failed.
func (s *session) keepApproval(ctx context.Context, c *changes, err *Error) error {
	if ctx.Err() != nil {
		s.line(MarkFailed, s.t.Interrupted)
		err = &Error{Code: CodeInterrupted, Err: ctx.Err()}
	}
	if rerr := c.rollback(ctx); rerr != nil {
		s.line(MarkWarning, fmt.Sprintf(s.t.InstallFailed, rerr))
	}
	s.line(MarkNone, s.t.NothingChanged)
	return err
}
