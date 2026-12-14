package setup

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/keychain"
	"github.com/uesteibar/aeat-cli/internal/p12"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/system"
	"github.com/uesteibar/aeat-cli/internal/update"
)

// oldSuffix marks the keychain of a renewal until the new one works.
const oldSuffix = ".old"

// linuxOnly refuses on macOS the flags that only mean something with a
// TPM, in one line that says why.
func (s *session) linuxOnly() error {
	if !s.mac() {
		return nil
	}
	flag := ""
	switch {
	case s.o.TPMKey:
		flag = FlagTPMKey
	case s.o.NoTPM:
		flag = FlagNoTPM
	default:
		return nil
	}
	s.line(MarkFailed, fmt.Sprintf(s.t.MacLinuxOnly, flag), s.t.NothingChanged)
	return refuse("%s on macOS", flag)
}

// brokerStateDir is the state folder of the broker on this system.
func (s *session) brokerStateDir() string {
	if s.mac() {
		return MacStateDir
	}
	return StateDir
}

// brokerTraceDir is the trace folder of the broker on this system.
func (s *session) brokerTraceDir() string {
	if s.mac() {
		return MacTraceDir
	}
	return TraceDir
}

// safeMacState checks that the parent of MacStateDir belongs to root and
// that MacStateDir itself is a real directory, not a link.
func (s *session) safeMacState() error {
	if u, err := unsafeDir(s.d.Root, filepath.Dir(MacStateDir), s.d.Owner); err != nil {
		return err
	} else if u != nil {
		return fmt.Errorf("%s is not safe for %s", u.Path, MacStateDir)
	}
	state := s.path(MacStateDir)
	info, err := os.Lstat(state)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s: not a directory", state)
	}
	return nil
}

// keychainPassword writes what the broker needs to open a keychain with
// the approval of this run, owned by owner on the open file before rename,
// and returns its password: a random password in the password file, or one
// from the password at each use and a new salt.
func (s *session) keychainPassword(c *changes, owner Owner) ([]byte, error) {
	if s.human() {
		salt, err := keychain.RandomSalt()
		if err != nil {
			return nil, err
		}
		rel := filepath.Join(MacStateDir, keychain.SaltFile)
		if err := c.writeAs(rel, salt, modeCredential, &owner); err != nil {
			return nil, err
		}
		return keychain.PasswordFrom(s.password, salt), nil
	}
	password, err := keychain.RandomPassword()
	if err != nil {
		return nil, err
	}
	rel := filepath.Join(MacStateDir, keychain.PasswordFile)
	if err := c.writeAs(rel, password, modeCredential, &owner); err != nil {
		clear(password)
		return nil, err
	}
	return password, nil
}

// macLeftovers removes the file of the other approval, once the broker
// works with this one.
func (s *session) macLeftovers() {
	other := keychain.SaltFile
	if s.human() {
		other = keychain.PasswordFile
	}
	if err := removeFile(s.path(filepath.Join(MacStateDir, other))); err != nil {
		s.line(MarkWarning, fmt.Sprintf(s.t.InstallFailed, err))
	}
}

// macRenew puts a new keychain with the key of the new certificate in
// place of the old one, and restarts the broker. A failed self-test puts
// the old keychain back. It also mends a keychain that no binary may use.
func (s *session) macRenew(ctx context.Context, old config.Settings) error {
	s.total = 1
	if s.o.CertFile == "" {
		s.total++
	}
	steps := []func(context.Context) error{
		s.newCertPath,
		func(ctx context.Context) error { return s.checked(ctx, s.readCert) },
		s.confirmDelete,
	}
	for _, step := range steps {
		if err := step(ctx); err != nil {
			return s.stopped(ctx, err)
		}
	}
	defer clear(s.password)
	if err := s.validApproval(); err != nil {
		return err
	}
	if s.o.Approval == "" {
		s.o.Approval = old.Approval
	}
	id, err := s.unlock(ctx)
	if err != nil {
		return s.stopped(ctx, err)
	}
	if err := s.macKey(id); err != nil {
		return err
	}
	if s.human() {
		if err := s.newPassword(ctx); err != nil {
			return s.stopped(ctx, err)
		}
	}

	c := &changes{root: s.d.Root, run: s.d.Run}
	aside := s.path(keychain.Path(MacStateDir)) + oldSuffix
	err = s.kickstartAfter(ctx, c, func() error {
		if err := s.safeMacState(); err != nil {
			return err
		}
		if err := s.keychainAside(c, aside); err != nil {
			return err
		}
		if err := s.newKeychain(ctx, c, id); err != nil {
			return err
		}
		return s.editConfig(c, func(st *config.Settings) error {
			s.keySettings(st)
			return nil
		})
	})
	if err != nil {
		s.line(MarkFailed, fmt.Sprintf(s.t.InstallFailed, err))
		return s.restoreOld(ctx, c, &Error{Code: proto.CodeInternal, Err: err})
	}
	if serr := s.selftest(ctx); serr != nil || ctx.Err() != nil {
		return s.restoreOld(ctx, c, serr)
	}
	if err := removeFile(aside); err != nil {
		s.line(MarkWarning, fmt.Sprintf(s.t.InstallFailed, err))
	}
	s.macLeftovers()
	s.deleteCert()
	s.line(MarkOK, s.t.Renewed)
	return nil
}

// kickstartAfter runs change, then restarts the broker and waits for it.
// Its undo, registered first so it runs last, restarts the broker with the
// restored files (writeAs already restores their ServiceUser owner).
func (s *session) kickstartAfter(ctx context.Context, c *changes, change func() error) error {
	args := []string{"kickstart", "-k", daemonTarget()}
	c.onUndo(func(ctx context.Context) error {
		_, err := s.d.Run.Run(ctx, nil, cmdLaunchctl, args...)
		return err
	})
	if err := change(); err != nil {
		return err
	}
	if err := c.command(ctx, nil, cmdLaunchctl, args...); err != nil {
		return err
	}
	return s.waitBroker(ctx)
}

// keychainAside moves the keychain file to aside: a keychain cannot be
// created over another. Undo puts it back in place of a new one.
func (s *session) keychainAside(c *changes, aside string) error {
	kc := s.path(keychain.Path(MacStateDir))
	info, err := os.Lstat(kc)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s: not a regular file", kc)
	}
	if ainfo, aerr := os.Lstat(aside); aerr == nil && !ainfo.Mode().IsRegular() {
		return fmt.Errorf("%s: not a regular file", aside)
	} else if aerr != nil && !errors.Is(aerr, fs.ErrNotExist) {
		return aerr
	}
	if err := os.Rename(kc, aside); err != nil {
		return err
	}
	c.onUndo(func(context.Context) error {
		if err := removeFile(kc); err != nil {
			return err
		}
		return os.Rename(aside, kc)
	})
	return nil
}

// newKeychain writes the password or salt and the chain of id, then the
// child creates the keychain with the key, as ServiceUser.
func (s *session) newKeychain(ctx context.Context, c *changes, id *p12.Identity) error {
	if err := s.safeMacState(); err != nil {
		return err
	}
	owner, err := s.serviceOwner()
	if err != nil {
		return err
	}
	key, err := keychain.KeyPEM(id.Signer)
	if err != nil {
		return err
	}
	defer clear(key)
	password, err := s.keychainPassword(c, owner)
	if err != nil {
		return err
	}
	defer clear(password)
	chainPath := filepath.Join(MacStateDir, keychain.ChainFile)
	if err := c.writeAs(chainPath, keychain.EncodeChain(id.Chain), modeCredential, &owner); err != nil {
		return err
	}
	err = s.keychainChild(ctx, keychain.Request{
		Op: keychain.OpCreate, Dir: s.path(MacStateDir), Password: password,
		Key: key, Certificate: id.Leaf().Raw, Apps: []string{s.path(BinaryPath)},
	})
	if err != nil {
		return err
	}
	s.line(MarkOK, s.t.KeyInKeychain)
	return nil
}

// macChangeApproval changes how the use of the certificate is authorized
// on a Mac: the keychain gets the password of the new approval, then the
// broker restarts and the self-test runs. A failure leaves the machine as
// it was.
func (s *session) macChangeApproval(ctx context.Context, old config.Settings) error {
	from := old.Approval
	if from == "" {
		from = config.ApprovalAgent
	}
	if s.o.Approval == from {
		s.line(MarkOK, fmt.Sprintf(s.t.ApprovalSame, s.approvalName(from)))
		return nil
	}
	oldPassword, err := s.macCurrentPassword(ctx, from)
	defer clear(oldPassword)
	if err != nil {
		return err
	}
	if s.human() {
		if err := s.newPassword(ctx); err != nil {
			return s.stopped(ctx, err)
		}
	}
	c := &changes{root: s.d.Root, run: s.d.Run}
	err = s.kickstartAfter(ctx, c, func() error {
		if err := s.safeMacState(); err != nil {
			return err
		}
		owner, err := s.serviceOwner()
		if err != nil {
			return err
		}
		newPassword, err := s.keychainPassword(c, owner)
		if err != nil {
			return err
		}
		if err := s.changeKeychainPassword(ctx, c, oldPassword, newPassword); err != nil {
			return err
		}
		return s.editConfig(c, func(st *config.Settings) error {
			st.Approval = s.o.Approval
			return nil
		})
	})
	if errors.Is(err, keychain.ErrWrongPassword) {
		if s.macRestore(ctx, c) {
			s.line(MarkFailed, s.t.ApprovalWrong, s.t.NothingChanged)
		} else {
			s.line(MarkFailed, s.t.ApprovalWrong)
		}
		return fail(proto.CodeApprovalWrong, "%v", err)
	}
	if err != nil {
		s.line(MarkFailed, fmt.Sprintf(s.t.InstallFailed, err))
		return s.macKeepApproval(ctx, c, &Error{Code: proto.CodeInternal, Err: err})
	}
	if serr := s.selftest(ctx); serr != nil || ctx.Err() != nil {
		return s.macKeepApproval(ctx, c, serr)
	}
	s.macLeftovers()
	s.line(MarkOK, fmt.Sprintf(s.t.ApprovalChosen, s.approvalName(s.o.Approval)))
	return nil
}

// macKeepApproval undoes a change of the approval that failed.
func (s *session) macKeepApproval(ctx context.Context, c *changes, err *Error) error {
	if ctx.Err() != nil {
		s.line(MarkFailed, s.t.Interrupted)
		err = &Error{Code: CodeInterrupted, Err: ctx.Err()}
	}
	if s.macRestore(ctx, c) {
		s.line(MarkNone, s.t.NothingChanged)
	}
	return err
}

// macRestore undoes the changes of c. It reports false, and says what to
// do, when the keychain does not open with its old password or the broker
// does not answer again: then "nothing changed" would be false.
func (s *session) macRestore(ctx context.Context, c *changes) bool {
	ctx = context.WithoutCancel(ctx)
	err := c.rollback(ctx)
	if err != nil {
		s.line(MarkWarning, fmt.Sprintf(s.t.InstallFailed, err))
	} else {
		err = s.waitBroker(ctx)
	}
	if err == nil {
		return true
	}
	s.show(Event{Kind: KindLine, Mark: MarkFailed, Text: s.t.ApprovalNotRestored,
		Hint: fmt.Sprintf(s.t.ApprovalNotRestoredFix, FixSetupCert)})
	return false
}

// changeKeychainPassword changes the password of the keychain from old to
// new. The undo is there even when the change fails for another reason
// than a wrong old password, for it may have happened: it puts old back
// and checks that old opens the keychain. It owns new and clears it after
// the undo.
func (s *session) changeKeychainPassword(ctx context.Context, c *changes, old, new []byte) error {
	back := slices.Clone(old)
	dir := s.path(MacStateDir)
	err := s.keychainChild(ctx, keychain.Request{Op: keychain.OpPasswd, Dir: dir, Password: old, NewPassword: new})
	if errors.Is(err, keychain.ErrWrongPassword) {
		clear(new)
		clear(back)
		return err
	}
	c.onUndo(func(ctx context.Context) error {
		defer clear(new)
		defer clear(back)
		changed := s.keychainChild(ctx, keychain.Request{Op: keychain.OpPasswd, Dir: dir, Password: new, NewPassword: back})
		if opens := s.keychainChild(ctx, keychain.Request{Op: keychain.OpCheck, Dir: dir, Password: back}); opens != nil {
			return errors.Join(changed, opens)
		}
		return nil
	})
	return err
}

// macCurrentPassword is the password the keychain has now: from the
// password a person types and the salt, or the password file.
func (s *session) macCurrentPassword(ctx context.Context, from string) ([]byte, error) {
	if err := s.safeMacState(); err != nil {
		s.line(MarkFailed, fmt.Sprintf(s.t.InstallFailed, err), s.t.NothingChanged)
		return nil, &Error{Code: proto.CodeInternal, Err: err}
	}
	if from != config.ApprovalHuman {
		pw, err := readFileNoFollow(s.path(filepath.Join(MacStateDir, keychain.PasswordFile)))
		if err != nil {
			s.line(MarkFailed, fmt.Sprintf(s.t.InstallFailed, err), s.t.NothingChanged)
			return nil, &Error{Code: proto.CodeInternal, Err: err}
		}
		return pw, nil
	}
	salt, err := readFileNoFollow(s.path(filepath.Join(MacStateDir, keychain.SaltFile)))
	if err != nil {
		s.line(MarkFailed, fmt.Sprintf(s.t.InstallFailed, err), s.t.NothingChanged)
		return nil, &Error{Code: proto.CodeInternal, Err: err}
	}
	pw, err := s.password1(ctx, Secret{Text: s.t.CurrentPasswordQ, Prompt: s.t.CurrentPassword})
	if err != nil {
		return nil, s.stopped(ctx, err)
	}
	defer clear(pw)
	return keychain.PasswordFrom(pw, salt), nil
}

// macChangeCallers is changeCallers on a Mac: dseditgroup for the group
// aeat, and the mode of the folder of the sockets for lever 1.
func (s *session) macChangeCallers(ctx context.Context, c *changes, old config.Settings) error {
	groups, err := s.d.Machine.Groups()
	if err != nil {
		return err
	}
	var ids []uint32
	if !slices.ContainsFunc(groups, func(g system.Group) bool { return g.Name == GroupName }) {
		if ids, err = freeIDs(ctx, s.d.Run); err != nil {
			return err
		}
	}
	if err := c.macGroup(ctx, groups, s.callers, ids); err != nil {
		return err
	}
	for _, u := range old.Local {
		if slices.Contains(s.callers, u) {
			continue
		}
		if err := c.command(ctx, groupEdit("-a", u), cmdDseditgroup, groupEdit("-d", u)[1:]...); err != nil {
			return err
		}
	}
	if err := s.editConfig(c, func(st *config.Settings) error {
		st.Local, st.LocalAll = s.callers, s.allUsers
		return nil
	}); err != nil {
		return err
	}
	if old.LocalAll == s.allUsers {
		return nil
	}
	mode := func(all bool) fs.FileMode {
		if all {
			return modeSocketDirAll
		}
		return modeSocketDir
	}
	dir := s.path(MacSocketDir)
	if err := os.Chmod(dir, mode(s.allUsers)); err != nil {
		return err
	}
	c.onUndo(func(context.Context) error { return os.Chmod(dir, mode(old.LocalAll)) })
	return nil
}

// macUpdate is update on a Mac: the binary and the LaunchDaemon of this
// version, loaded again. A broker that does not answer afterwards gets
// the old files back.
func (s *session) macUpdate(ctx context.Context, st config.Settings) error {
	certificates, err := s.unsavedCertificates(ctx, st)
	if err != nil {
		return s.stopped(ctx, err)
	}
	if err := s.binaryDir(s.t.NothingChanged); err != nil {
		return err
	}
	c := &changes{root: s.d.Root, run: s.d.Run}
	// Registered first, so it runs last: the old files are back by then.
	c.onUndo(func(ctx context.Context) error { return s.reloadDaemon(ctx) })
	if certificates != "" {
		err = s.editConfig(c, func(st *config.Settings) error {
			st.CertificatesRequest = certificates
			return nil
		})
	}
	if err == nil {
		err = c.copyBinary(s.d.Binary, s.d.Owner)
	}
	if err == nil {
		err = c.write(DaemonPlist, []byte(daemonPlist()), modeUnit)
	}
	if err == nil {
		err = s.reloadDaemon(ctx)
	}
	if err == nil {
		err = s.waitBroker(ctx)
	}
	if err != nil {
		var failed *Error
		if !errors.As(err, &failed) {
			s.line(MarkFailed, fmt.Sprintf(s.t.InstallFailed, err))
			failed = &Error{Code: proto.CodeInternal, Err: err}
		} else {
			why := fmt.Sprintf(s.t.BrokerFailed, err)
			var perr *proto.Error
			if errors.As(err, &perr) {
				if line, ok := BrokerLine(s.o.Lang, perr); ok {
					why = line
				}
			}
			s.line(MarkFailed, why)
		}
		return s.undoUpdate(ctx, c, failed)
	}
	s.show(Event{Kind: KindLine, Mark: MarkOK, Text: s.t.Updated,
		Lines: []string{fmt.Sprintf(s.t.UpdatedFiles, s.path(BinaryPath), s.path(DaemonPlist))}})
	return nil
}

// reloadDaemon loads the LaunchDaemon again, so launchd reads its file:
// kickstart alone keeps the old one. A daemon that was not loaded makes
// bootout fail; the bootstrap says whether the daemon runs.
func (s *session) reloadDaemon(ctx context.Context) error {
	_, _ = s.d.Run.Run(ctx, nil, cmdLaunchctl, "bootout", daemonTarget())
	if _, err := s.d.Run.Run(ctx, nil, cmdLaunchctl, "bootstrap", launchdDomain, s.path(DaemonPlist)); err != nil {
		return fmt.Errorf("%s bootstrap: %w", cmdLaunchctl, err)
	}
	return nil
}

// daemonOutdated says whether the LaunchDaemon file is not the one this
// version writes.
func (s *session) daemonOutdated() bool {
	data, err := os.ReadFile(s.path(DaemonPlist))
	return err != nil || string(data) != daemonPlist()
}

// macInstalled is what Uninstall finds on a Mac: the LaunchDaemon, the
// files and the folders setup made.
func (s *session) macInstalled() (daemon, files, states []string) {
	return s.existing([]string{DaemonPlist}),
		s.existing([]string{ConfigPath, DevCAPath, BinaryPath, PreviousPath, MarkerPath}),
		s.existing([]string{MacStateDir, MacSocketDir})
}

// macAccounts are the records of Directory Services that setup created
// and that exist: the group aeat, ServiceUser and its group.
func (s *session) macAccounts() ([]string, error) {
	var out []string
	groups, err := s.d.Machine.Groups()
	if err != nil {
		return nil, err
	}
	has := func(name string) bool {
		return slices.ContainsFunc(groups, func(g system.Group) bool { return g.Name == name })
	}
	if has(GroupName) {
		out = append(out, dsclRecord(system.DsclGroups, GroupName))
	}
	if _, ok, err := s.d.Machine.LookupUser(ServiceUser); err != nil {
		return nil, err
	} else if ok {
		out = append(out, dsclRecord(system.DsclUsers, ServiceUser))
	}
	if has(ServiceUser) {
		out = append(out, dsclRecord(system.DsclGroups, ServiceUser))
	}
	return out, nil
}

// removeMac is remove on a Mac: the LaunchDaemon unloaded, the files and
// folders removed, then the records of Directory Services.
func (s *session) removeMac(ctx context.Context, daemon, files, states []string) error {
	var errs []error
	if len(daemon) > 0 {
		// A daemon that is not loaded makes bootout fail: nothing to stop.
		_, _ = s.d.Run.Run(ctx, nil, cmdLaunchctl, "bootout", daemonTarget())
	}
	for _, p := range append(daemon, files...) {
		errs = append(errs, os.Remove(s.path(p)))
	}
	for _, p := range states {
		errs = append(errs, os.RemoveAll(s.path(p)))
	}
	for _, dir := range []string{ConfigDir, LibDir, filepath.Dir(update.SettingsPath)} {
		errs = append(errs, removeEmpty(s.path(dir)))
	}
	records, err := s.macAccounts()
	errs = append(errs, err)
	for _, r := range records {
		_, err := s.d.Run.Run(ctx, nil, system.CmdDscl, ".", "-delete", r)
		errs = append(errs, err)
	}
	if err := errors.Join(errs...); err != nil {
		s.line(MarkFailed, fmt.Sprintf(s.t.UninstallIncomplete, err))
		return &Error{Code: proto.CodeInternal, Err: err}
	}
	s.line(MarkOK, s.t.MacRemoved)
	return nil
}
