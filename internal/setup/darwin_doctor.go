package setup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/keychain"
	"github.com/uesteibar/aeat-cli/internal/system"
)

// IDs of the checks of aeat doctor on macOS, part of the JSON contract.
const (
	CheckLinuxOnly   = "linux_only"      // the TPM and systemd checks, said in one line
	CheckDaemon      = "launchd"         // the LaunchDaemon loaded, running and of this version
	CheckServiceUser = "service_user"    // ServiceUser exists
	CheckSIP         = "sip"             // System Integrity Protection
	CheckFiles       = "files"           // the state folders belong to ServiceUser alone
	CheckKeychain    = "keychain"        // the installed binary may sign with the key
	CheckOffline     = "offline_guesses" // only with a password at each use
)

// The commands that doctor gives for a broker that keeps stopping.
const (
	FixMacDoctorRoot = "sudo aeat doctor"
	FixMacLog        = "sudo tail -n 20 " + MacLogPath
)

const (
	// macAdminGroup: its members may use sudo with their own password.
	macAdminGroup     = "admin"
	daemonRunningText = "state = running"
	sipEnabledText    = "System Integrity Protection status: enabled."
	sipDisabledText   = "System Integrity Protection status: disabled."
	macSetupUpdate    = "sudo aeat setup --update"
	othersAny         = 0o077
)

// macMachine checks the Mac of a broker: what Linux checks with systemd
// and the TPM, macOS has in launchd and the keychain.
func (doc *doctor) macMachine(ctx context.Context) {
	doc.add(CheckLinuxOnly, StateSkipped, doc.s.MacLinuxOnly, "", "")
	doc.daemon(ctx)
	doc.serviceUser()
	if doc.in.Settings.Approval == config.ApprovalHuman {
		doc.add(CheckApproval, StateWarning, doc.s.ApprovalNoTimer, doc.s.NoTimerWhy, "")
		doc.add(CheckOffline, StateWarning, doc.s.MacOffline, doc.s.MacOfflineWhy, "")
	}
	doc.fileVault(ctx)
	doc.sip(ctx)
	doc.binary()
	doc.stateFiles()
	doc.keychain(ctx)
}

// daemon asks launchd for the LaunchDaemon, and compares its file with
// the one of this version.
func (doc *doctor) daemon(ctx context.Context) {
	out, err := doc.d.Run.Run(ctx, nil, cmdLaunchctl, "print", daemonTarget())
	fix := fmt.Sprintf(doc.s.DaemonFix, DaemonPlist)
	switch {
	case err != nil:
		doc.add(CheckDaemon, StateFailed, fmt.Sprintf(doc.s.DaemonDown, DaemonLabel, err), doc.s.DaemonWhy, fix)
	case !bytes.Contains(out, []byte(daemonRunningText)):
		// Loaded and not running: launchd starts it, and it exits.
		doc.stops = true
		doc.add(CheckDaemon, StateFailed, fmt.Sprintf(doc.s.DaemonStops, DaemonLabel), doc.s.DaemonWhy, doc.stopsFix())
	case doc.daemonOutdated():
		doc.add(CheckDaemon, StateWarning, fmt.Sprintf(doc.s.DaemonOutdated, DaemonLabel), doc.s.DaemonOutdatedWhy, macSetupUpdate)
	default:
		doc.add(CheckDaemon, StateOK, fmt.Sprintf(doc.s.DaemonRunning, DaemonLabel), "", "")
	}
}

// stopsFix is where to find why the broker stops: doctor as root checks
// what it needs, and the log, which only root and ServiceUser read, says
// the rest.
func (doc *doctor) stopsFix() string {
	if doc.o.Root {
		return FixMacLog
	}
	return FixMacDoctorRoot
}

func (doc *doctor) daemonOutdated() bool {
	data, err := os.ReadFile(filepath.Join(doc.d.Root, DaemonPlist))
	return err != nil || string(data) != daemonPlist()
}

func firstLine(b []byte) string {
	line, _, _ := strings.Cut(strings.TrimSpace(string(b)), "\n")
	return line
}

func (doc *doctor) serviceUser() {
	u, ok, err := doc.d.Machine.LookupUser(ServiceUser)
	if err != nil || !ok {
		doc.add(CheckServiceUser, StateFailed, fmt.Sprintf(doc.s.ServiceUserMissing, ServiceUser), doc.s.ServiceUserWhy, doc.s.ServiceUserFix)
		return
	}
	if err := serviceUserFault(doc.d.Machine, u); err != nil {
		doc.add(CheckServiceUser, StateFailed, fmt.Sprintf(doc.s.ServiceUserWrong, ServiceUser, err), doc.s.ServiceUserWrongWhy, "")
		return
	}
	doc.add(CheckServiceUser, StateOK, fmt.Sprintf(doc.s.ServiceUserOK, ServiceUser), "", "")
}

// fileVault reads fdesetup status: without FileVault the keychain at rest
// is only as safe as the disk.
func (doc *doctor) fileVault(ctx context.Context) {
	out, err := doc.d.Run.Run(ctx, nil, cmdFdesetup, "status")
	switch {
	case err != nil:
		doc.add(CheckDisk, StateWarning, fmt.Sprintf(doc.s.FileVaultUnknown, err), doc.s.FileVaultWhy, doc.s.FileVaultFix)
	case statusIs(out, fileVaultOnText):
		doc.add(CheckDisk, StateOK, doc.s.FileVaultOn, "", "")
	case statusIs(out, fileVaultOffText):
		doc.add(CheckDisk, StateWarning, doc.s.FileVaultOff, doc.s.FileVaultWhy, doc.s.FileVaultFix)
	default:
		doc.add(CheckDisk, StateWarning, fmt.Sprintf(doc.s.FileVaultUnknown, statusText(out)), doc.s.FileVaultWhy, doc.s.FileVaultFix)
	}
}

func (doc *doctor) sip(ctx context.Context) {
	out, err := doc.d.Run.Run(ctx, nil, cmdCsrutil, "status")
	switch {
	case err != nil:
		doc.add(CheckSIP, StateWarning, fmt.Sprintf(doc.s.SIPUnknown, err), doc.s.SIPWhy, doc.s.SIPFix)
	case statusIs(out, sipEnabledText):
		doc.add(CheckSIP, StateOK, doc.s.SIPOn, "", "")
	case statusIs(out, sipDisabledText):
		doc.add(CheckSIP, StateWarning, doc.s.SIPOff, doc.s.SIPWhy, doc.s.SIPFix)
	default:
		doc.add(CheckSIP, StateWarning, fmt.Sprintf(doc.s.SIPUnknown, firstLine(out)), doc.s.SIPWhy, doc.s.SIPFix)
	}
}

// stateFiles checks that the folders of the keychain and its password
// belong to ServiceUser and that nobody else may open them. The folders
// are closed to other users, so it needs root.
func (doc *doctor) stateFiles() {
	if !doc.o.Root {
		doc.needsRoot(CheckFiles, doc.s.FilesCheck)
		return
	}
	u, ok, err := doc.d.Machine.LookupUser(ServiceUser)
	if err != nil || !ok {
		doc.add(CheckFiles, StateSkipped, fmt.Sprintf(doc.s.Unchecked, doc.s.FilesCheck), "", "")
		return
	}
	if u, err := unsafeDir(doc.d.Root, filepath.Dir(MacStateDir), doc.d.Owner); err != nil {
		doc.add(CheckFiles, StateFailed, fmt.Sprintf(doc.s.FilesUnknown, err), doc.s.FilesWhy, doc.s.ServiceUserFix)
		return
	} else if u != nil {
		fix := fmt.Sprintf(macBinaryDirFix, u.Path, u.Path)
		doc.add(CheckFiles, StateFailed, fmt.Sprintf(binaryFault(doc.s, u.Fault), u.Path), doc.s.FilesWhy, fix)
		return
	}
	owner := u.UID
	if doc.d.ServiceOwner != nil {
		owner = doc.d.ServiceOwner.UID
	}
	dirs := []string{MacStateDir, MacHomeDir}
	for _, dir := range dirs {
		fix := fmt.Sprintf(doc.s.FilesFix, ServiceUser, dir, dir)
		info, err := os.Lstat(filepath.Join(doc.d.Root, dir))
		if err != nil {
			doc.add(CheckFiles, StateFailed, fmt.Sprintf(doc.s.FilesUnknown, err), doc.s.FilesWhy, doc.s.ServiceUserFix)
			return
		}
		if !info.IsDir() {
			doc.add(CheckFiles, StateFailed, fmt.Sprintf(doc.s.FilesUnknown, fmt.Errorf("%s: not a directory", dir)), doc.s.FilesWhy, doc.s.ServiceUserFix)
			return
		}
		if perm := info.Mode().Perm(); perm&othersAny != 0 {
			doc.add(CheckFiles, StateFailed, fmt.Sprintf(doc.s.FilesOpen, dir, perm), doc.s.FilesWhy, fix)
			return
		}
		if st, ok := info.Sys().(*syscall.Stat_t); !ok || st.Uid != owner {
			doc.add(CheckFiles, StateFailed, fmt.Sprintf(doc.s.FilesOwner, dir, ServiceUser), doc.s.FilesWhy, fix)
			return
		}
	}
	doc.add(CheckFiles, StateOK, fmt.Sprintf(doc.s.FilesOK, ServiceUser, strings.Join(dirs, listSeparator)), "", "")
}

// keychain has the installed binary sign once through its keychain
// child, and reports both CheckKey and CheckKeychain from that real test.
// A keychain that needs the password at each use is not opened: doctor
// does not ask for it.
func (doc *doctor) keychain(ctx context.Context) {
	switch {
	case !doc.o.Root:
		doc.needsRoot(CheckKey, doc.s.KeychainCheck)
		doc.needsRoot(CheckKeychain, doc.s.KeychainCheck)
		return
	case doc.in.Settings.Approval == config.ApprovalHuman:
		doc.add(CheckKey, StateSkipped, doc.s.KeychainEachUse, "", "")
		doc.add(CheckKeychain, StateSkipped, doc.s.KeychainEachUse, "", "")
		return
	}
	err := keychainRun(ctx, doc.d, BinaryPath, keychain.Request{Op: keychain.OpCheck, Dir: filepath.Join(doc.d.Root, MacStateDir)})
	switch {
	case err == nil:
		doc.add(CheckKey, StateOK, doc.s.KeyInKeychain, "", "")
		doc.add(CheckKeychain, StateOK, fmt.Sprintf(doc.s.KeychainAuthorized, BinaryPath), "", "")
	case errors.Is(err, keychain.ErrNotAuthorized):
		fix := FixSetupCert
		if previousSigns(ctx, doc.d, nil) {
			fix = FixRollback
		}
		doc.add(CheckKey, StateFailed, doc.s.KeychainNotAuthorized, doc.s.KeychainWhy, fix)
		doc.add(CheckKeychain, StateFailed, doc.s.KeychainNotAuthorized, doc.s.KeychainWhy, fix)
	case errors.Is(err, keychain.ErrWrongPassword):
		// The broker cannot start: only a new keychain mends it.
		doc.add(CheckKey, StateFailed, doc.s.KeychainWrongPassword, doc.s.KeychainWhy, FixSetupCert)
		doc.add(CheckKeychain, StateFailed, doc.s.KeychainWrongPassword, doc.s.KeychainWhy, FixSetupCert)
	default:
		doc.add(CheckKey, StateFailed, fmt.Sprintf(doc.s.KeychainUnknown, err), doc.s.KeychainWhy, FixSetupCert)
		doc.add(CheckKeychain, StateFailed, fmt.Sprintf(doc.s.KeychainUnknown, err), doc.s.KeychainWhy, FixSetupCert)
	}
}

// previousSigns says whether aeat.previous may use the key: it checks
// that only root can change it first. password nil: the password file.
func previousSigns(ctx context.Context, d Deps, password []byte) bool {
	if _, err := previousBinary(d.Root, d.Owner); err != nil {
		return false
	}
	return binarySigns(ctx, d, PreviousPath, password) == nil
}

// binarySigns signs once through the keychain child of bin: nil when bin
// may use the key.
func binarySigns(ctx context.Context, d Deps, bin string, password []byte) error {
	req := keychain.Request{Op: keychain.OpCheck, Dir: filepath.Join(d.Root, MacStateDir), Password: password}
	return keychainRun(ctx, d, bin, req)
}

// macAdmins are the callers in the group admin: they may use sudo with
// their own password.
func (doc *doctor) macAdmins() []string {
	groups, err := doc.d.Machine.Groups()
	if err != nil {
		return nil
	}
	var admins []string
	for _, u := range doc.callerUsers() {
		if slices.Contains(system.GroupsOf(u, groups), macAdminGroup) {
			admins = append(admins, u.Name)
		}
	}
	return admins
}
