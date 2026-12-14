package setup

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/keychain"
	"github.com/uesteibar/aeat-cli/internal/proto"
)

// The update chain of macOS: the keychain lets only the binaries on its
// access list use the key, by their code, so a new binary is denied until
// one on the list adds it. aeat update has the installed binary set the
// list to itself and the new one before the new one runs; after the
// self-test the new one sets it to itself and aeat.previous, so that
// --rollback works.

const (
	// CodeNotAuthorized: on macOS, the installed binary may not use the key
	// in the keychain, so it cannot authorize another one.
	CodeNotAuthorized = "keychain_not_authorized"

	// FixRollback brings back a previous binary that the keychain trusts.
	FixRollback = "sudo aeat update --rollback"
	// FixSetupCert makes a new keychain for the installed binary.
	FixSetupCert = "sudo aeat setup --cert FILE"
)

// macChain says whether this machine keeps the update chain: a Mac with a
// broker.
func (s *session) macChain() bool {
	if !s.mac() {
		return false
	}
	_, ok := s.configured()
	return ok
}

// chainReady refuses, before anything changes, an update that cannot open
// the keychain: a password at each use and no terminal to type it.
func (s *session) chainReady() error {
	if !s.macChain() {
		return nil
	}
	if st, _ := s.configured(); st.Approval == config.ApprovalHuman && s.password == nil {
		s.line(MarkFailed, s.t.MacUpdateNeedsPw, s.t.NothingChanged)
		return refuse("a password at each use and no terminal")
	}
	return nil
}

// chainPassword is the password of the keychain for a request: from the
// password at each use and the salt, or nil for the password file that
// the child reads.
func (s *session) chainPassword() ([]byte, error) {
	if st, _ := s.configured(); st.Approval != config.ApprovalHuman {
		return nil, nil
	}
	if err := s.safeMacState(); err != nil {
		return nil, err
	}
	salt, err := readFileNoFollow(s.path(filepath.Join(MacStateDir, keychain.SaltFile)))
	if err != nil {
		return nil, err
	}
	return keychain.PasswordFrom(s.password, salt), nil
}

// allow has the installed binary set the access list of the key to apps.
func (s *session) allow(ctx context.Context, apps ...string) error {
	pw, err := s.chainPassword()
	if err != nil {
		return err
	}
	defer clear(pw)
	full := make([]string, len(apps))
	for i, a := range apps {
		full[i] = s.path(a)
	}
	return s.keychainChild(ctx, keychain.Request{Op: keychain.OpAllow, Dir: s.path(MacStateDir), Password: pw, Apps: full})
}

// authorizeStaged adds the staged binary of version to the access list,
// next to the installed one, before either changes.
func (s *session) authorizeStaged(ctx context.Context, version string) error {
	if !s.macChain() {
		return nil
	}
	err := s.allow(ctx, BinaryPath, stagedPath)
	switch {
	case errors.Is(err, keychain.ErrNotAuthorized):
		return s.notAuthorized(ctx)
	case errors.Is(err, keychain.ErrWrongPassword):
		s.line(MarkFailed, s.t.ApprovalWrong, s.t.NothingChanged)
		return fail(proto.CodeApprovalWrong, "%v", err)
	case err != nil:
		s.line(MarkFailed, fmt.Sprintf(s.t.KeychainRefused, err), s.t.NothingChanged)
		return &Error{Code: proto.CodeInternal, Err: err}
	}
	s.line(MarkOK, fmt.Sprintf(s.t.MacAuthorized, version))
	return nil
}

// notAuthorized is the end of an update that the installed binary cannot
// authorize, with the fix: the previous binary when the keychain trusts
// it, else a new keychain.
func (s *session) notAuthorized(ctx context.Context) error {
	fix := FixSetupCert
	if s.previousAuthorized(ctx) {
		fix = FixRollback
	}
	s.fix(MarkFailed, s.t.MacNotAuthorized, fix)
	s.line(MarkNone, s.t.NothingChanged)
	return &Error{Code: CodeNotAuthorized, Err: keychain.ErrNotAuthorized}
}

// previousAuthorized says whether aeat.previous may use the key.
func (s *session) previousAuthorized(ctx context.Context) bool {
	pw, err := s.chainPassword()
	if err != nil {
		return false
	}
	defer clear(pw)
	return previousSigns(ctx, s.d, pw)
}

// keepCurrent says whether the installed binary may become aeat.previous
// on a rollback: on a Mac with a broker, only when it may use the key.
func (s *session) keepCurrent(ctx context.Context) (bool, error) {
	if !s.macChain() {
		return true, nil
	}
	pw, err := s.chainPassword()
	if err != nil {
		s.line(MarkFailed, fmt.Sprintf(s.t.KeychainRefused, err), s.t.NothingChanged)
		return false, &Error{Code: proto.CodeInternal, Err: err}
	}
	defer clear(pw)
	err = binarySigns(ctx, s.d, BinaryPath, pw)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, keychain.ErrWrongPassword):
		s.line(MarkFailed, s.t.ApprovalWrong, s.t.NothingChanged)
		return false, fail(proto.CodeApprovalWrong, "%v", err)
	}
	s.line(MarkWarning, s.t.MacNotKept)
	return false, nil
}

// relabel has the installed binary set the access list to apps, the
// binaries it authorized, by the paths they have now. The key works either
// way, so a failure is a warning.
func (s *session) relabel(ctx context.Context, apps ...string) {
	if !s.macChain() {
		return
	}
	if err := s.allow(ctx, apps...); err != nil {
		s.line(MarkWarning, fmt.Sprintf(s.t.MacAccessStale, err))
	}
}
