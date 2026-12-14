package setup

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/uesteibar/aeat-cli/internal/broker"
	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/keychain"
	"github.com/uesteibar/aeat-cli/internal/p12"
	"github.com/uesteibar/aeat-cli/internal/system"
)

// Systems that setup installs on, as runtime.GOOS names them.
const (
	OSLinux  = "linux"
	OSDarwin = "darwin"
)

// Paths and names of an installation on macOS. Deps.Root prefixes every
// path. The configuration and the binary live where they live on Linux.
const (
	// MacStateDir belongs to ServiceUser alone: the keychain, its
	// password file or salt, the chain, the state and the trace.
	MacStateDir = "/var/db/aeat"
	// MacHomeDir is the HOME of ServiceUser: the keychain tools of macOS
	// want one, and nothing of aeat lives there.
	MacHomeDir   = MacStateDir + "/home"
	MacSocketDir = config.DarwinSocketDir
	MacLogPath   = MacStateDir + "/broker.log"
	MacTraceDir  = MacStateDir + "/" + broker.TraceDirName
	DaemonLabel  = "io.github.uesteibar.aeat-broker"
	DaemonPlist  = "/Library/LaunchDaemons/" + DaemonLabel + ".plist"
	// ServiceUser is the hidden user that runs the broker: the only one
	// that can open the keychain.
	ServiceUser = "_aeat"
)

// Commands that setup runs on macOS, by absolute path.
const (
	cmdDseditgroup = "/usr/sbin/dseditgroup"
	cmdLaunchctl   = "/bin/launchctl"
	cmdSudo        = "/usr/bin/sudo"
	cmdFdesetup    = "/usr/bin/fdesetup"
	cmdCsrutil     = "/usr/bin/csrutil"
	cmdChown       = "/usr/sbin/chown"
	cmdTmutil      = "/usr/bin/tmutil"
)

const (
	// minMacPassword is the least number of characters of a password at
	// each use on macOS: the keychain file holds the key encrypted with
	// a key derived from it, so a guess needs no broker and no TPM.
	minMacPassword = 16
	// serviceIDMin and serviceIDMax bound the id of ServiceUser and of the
	// groups setup creates: below 500, so macOS hides them from logins.
	serviceIDMin = 450
	serviceIDMax = 499
	// The folder of the sockets: the group aeat opens it, or everyone.
	modeSocketDir    = 0o750
	modeSocketDirAll = 0o755
	// macStartWait bounds the wait for a broker that launchd started.
	macStartWait = 15 * time.Second
	macStartPoll = 250 * time.Millisecond

	fileVaultOnText  = "FileVault is On."
	fileVaultOffText = "FileVault is Off."
	serviceShell     = "/usr/bin/false"
	serviceHome      = "/var/empty"
	noPassword       = "*"
	launchdDomain    = "system"
	macBinaryDirFix  = "sudo chown root:wheel %s && sudo chmod go-w %s"
	plistContentType = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
`
)

// System is the system aeat installs on, as runtime.GOOS names it: OS,
// or the system of this binary.
func (d Deps) System() string {
	if d.OS == "" {
		return runtime.GOOS
	}
	return d.OS
}

// goos is the system setup installs on.
func (s *session) goos() string { return s.d.System() }

// mac says whether setup installs on macOS.
func (s *session) mac() bool { return s.goos() == OSDarwin }

// daemonTarget names the LaunchDaemon for launchctl bootout and kickstart.
func daemonTarget() string { return launchdDomain + "/" + DaemonLabel }

// macChecks reads a Mac: FileVault, the folder of the binary, any
// existing service user, and the .p12. There is no systemd and no TPM to
// check.
func (s *session) macChecks(ctx context.Context) error {
	return s.checked(ctx, s.fileVault,
		func(context.Context) error { return s.binaryDir(s.t.NothingInstalled) },
		func(context.Context) error {
			u, ok, err := s.d.Machine.LookupUser(ServiceUser)
			if err != nil || !ok {
				return err
			}
			if err := s.checkServiceUser(u); err != nil {
				s.line(MarkFailed, err.Error(), s.t.NothingInstalled)
				return err
			}
			return nil
		},
		s.readCert)
}

// fileVault warns when the disk of the Mac is not encrypted: the keychain
// file is encrypted, but with what the state folder holds.
func (s *session) fileVault(ctx context.Context) error {
	out, err := s.d.Run.Run(ctx, nil, cmdFdesetup, "status")
	switch {
	case err != nil:
		s.report(Event{Mark: MarkWarning, Text: fmt.Sprintf(s.t.FileVaultUnknown, err)})
	case statusIs(out, fileVaultOnText):
		s.pass(s.t.FileVaultOn)
	case statusIs(out, fileVaultOffText):
		s.report(Event{Mark: MarkWarning, Text: s.t.FileVaultOff})
	default:
		s.report(Event{Mark: MarkWarning, Text: fmt.Sprintf(s.t.FileVaultUnknown, statusText(out))})
	}
	return nil
}

// statusIs says whether the output of fdesetup or csrutil status is the
// line text and nothing more: each adds to it while FileVault encrypts or
// decrypts, or when SIP is only partly on.
func statusIs(out []byte, text string) bool {
	return strings.TrimSpace(string(out)) == text
}

// statusText is the output of a status command on one line.
func statusText(out []byte) string {
	return strings.Join(strings.Fields(string(out)), " ")
}

// macKey refuses a key the keychain of aeat does not take: the import
// and the signer handle RSA only.
func (s *session) macKey(id *p12.Identity) error {
	if _, ok := id.Signer.Public().(*rsa.PublicKey); ok {
		return nil
	}
	s.line(MarkFailed, s.t.MacRSAOnly, s.t.NothingInstalled)
	return refuse("the key is not RSA")
}

// applyMac installs the broker on macOS. Each step registers its undo in c.
func (s *session) applyMac(ctx context.Context, c *changes, id *p12.Identity) error {
	conf, err := s.settings().Render()
	if err != nil {
		return err
	}
	if _, err := config.Parse(conf, s.lookupUID); err != nil {
		return err
	}
	ids, err := freeIDs(ctx, s.d.Run)
	if err != nil {
		return err
	}
	if err := s.serviceUser(ctx, c, ids); err != nil {
		return err
	}
	groups, err := s.d.Machine.Groups()
	if err != nil {
		return err
	}
	if err := c.macGroup(ctx, groups, s.callers, ids); err != nil {
		return err
	}
	if err := c.copyBinary(s.d.Binary, s.d.Owner); err != nil {
		return err
	}
	if err := s.storeKeychain(ctx, c, id); err != nil {
		return err
	}
	if err := s.socketDir(ctx, c); err != nil {
		return err
	}
	if err := c.mkdir(ConfigDir, modeConfigDir); err != nil {
		return err
	}
	if d := s.o.Dev; d != nil {
		ca, err := os.ReadFile(d.CA)
		if err != nil {
			return err
		}
		if err := c.write(DevCAPath, ca, modeConfig); err != nil {
			return err
		}
	}
	if err := c.write(ConfigPath, conf, modeConfig); err != nil {
		return err
	}
	if err := c.startDaemon(ctx); err != nil {
		return err
	}
	if err := s.waitBroker(ctx); err != nil {
		return err
	}
	s.line(MarkOK, s.t.Running)
	return nil
}

// freeIDs are the ids from serviceIDMin to serviceIDMax that no user and
// no group has, lowest first.
func freeIDs(ctx context.Context, run system.Runner) ([]uint32, error) {
	used := map[uint32]bool{}
	for _, list := range [][]string{
		{system.DsclUsers, system.DsclUniqueID},
		{system.DsclGroups, system.DsclPrimaryGroupID},
	} {
		out, err := run.Run(ctx, nil, system.CmdDscl, ".", "-list", list[0], list[1])
		if err != nil {
			return nil, fmt.Errorf("%s -list %s: %w", system.CmdDscl, list[0], err)
		}
		sc := bufio.NewScanner(bytes.NewReader(out))
		for sc.Scan() {
			f := strings.Fields(sc.Text())
			if len(f) < 2 {
				continue
			}
			if id, err := strconv.ParseUint(f[len(f)-1], 10, 32); err == nil {
				used[uint32(id)] = true
			}
		}
	}
	var free []uint32
	for id := uint32(serviceIDMin); id <= serviceIDMax; id++ {
		if !used[id] {
			free = append(free, id)
		}
	}
	if len(free) < 2 {
		return nil, fmt.Errorf("no free id from %d to %d", serviceIDMin, serviceIDMax)
	}
	return free, nil
}

func dsclRecord(dir, name string) string { return dir + "/" + name }

// serviceUser creates ServiceUser and its group with ids[0], unless the
// user exists and passes the uid, shell and group checks. Undo deletes
// both records.
func (s *session) serviceUser(ctx context.Context, c *changes, ids []uint32) error {
	if u, ok, err := s.d.Machine.LookupUser(ServiceUser); err != nil {
		return err
	} else if ok {
		if err := s.checkServiceUser(u); err != nil {
			return err
		}
		s.serviceID = &Owner{UID: u.UID, GID: u.GID}
		return nil
	}
	id := strconv.FormatUint(uint64(ids[0]), 10)
	group := dsclRecord(system.DsclGroups, ServiceUser)
	user := dsclRecord(system.DsclUsers, ServiceUser)
	if err := c.command(ctx, []string{system.CmdDscl, ".", "-delete", group},
		system.CmdDscl, ".", "-create", group, system.DsclPrimaryGroupID, id); err != nil {
		return err
	}
	if err := c.command(ctx, []string{system.CmdDscl, ".", "-delete", user},
		system.CmdDscl, ".", "-create", user, system.DsclUniqueID, id); err != nil {
		return err
	}
	for _, attr := range [][2]string{
		{system.DsclPrimaryGroupID, id},
		{system.DsclUserShell, serviceShell},
		{system.DsclNFSHomeDirectory, serviceHome},
		{system.DsclPassword, noPassword},
		{system.DsclIsHidden, "1"},
	} {
		if err := c.command(ctx, nil, system.CmdDscl, ".", "-create", user, attr[0], attr[1]); err != nil {
			return err
		}
	}
	s.serviceID = &Owner{UID: ids[0], GID: ids[0]}
	return nil
}

// serviceOwner returns the UID/GID to assign to files owned by ServiceUser.
func (s *session) serviceOwner() (Owner, error) {
	if s.d.ServiceOwner != nil {
		return *s.d.ServiceOwner, nil
	}
	if s.serviceID != nil {
		return *s.serviceID, nil
	}
	u, ok, err := s.d.Machine.LookupUser(ServiceUser)
	if err != nil {
		return Owner{}, err
	}
	if !ok {
		return Owner{}, fmt.Errorf("user %s does not exist", ServiceUser)
	}
	return Owner{UID: u.UID, GID: u.GID}, nil
}

// checkServiceUser verifies an existing ServiceUser account before setup
// reuses it: it must have a hidden daemon uid, the nologin shell, and no
// group other than its own.
func (s *session) checkServiceUser(u system.User) error {
	return serviceUserFault(s.d.Machine, u)
}

// serviceUserFault says what is wrong with the account ServiceUser: a
// uid outside the hidden daemon range, a shell, or another group.
func serviceUserFault(m Machine, u system.User) error {
	if u.UID < serviceIDMin || u.UID > serviceIDMax {
		return refuse("existing user %s has uid %d (expected %d-%d)", ServiceUser, u.UID, serviceIDMin, serviceIDMax)
	}
	if u.Shell != serviceShell {
		return refuse("existing user %s has shell %q (expected %q)", ServiceUser, u.Shell, serviceShell)
	}
	groups, err := m.Groups()
	if err != nil {
		return err
	}
	for _, g := range system.GroupsOf(u, groups) {
		if g != ServiceUser {
			return refuse("existing user %s belongs to unexpected group %q", ServiceUser, g)
		}
	}
	return nil
}

// macGroup creates the group aeat, if missing, with the first of ids that
// ServiceUser does not take, and adds the users that are not in it yet.
func (c *changes) macGroup(ctx context.Context, groups []system.Group, users []string, ids []uint32) error {
	var members []string
	exists := false
	for _, g := range groups {
		if g.Name == GroupName {
			exists, members = true, g.Members
		}
	}
	if !exists {
		record := dsclRecord(system.DsclGroups, GroupName)
		gid := strconv.FormatUint(uint64(ids[1]), 10)
		if err := c.command(ctx, []string{system.CmdDscl, ".", "-delete", record},
			system.CmdDscl, ".", "-create", record, system.DsclPrimaryGroupID, gid); err != nil {
			return err
		}
	}
	for _, u := range users {
		if slices.Contains(members, u) {
			continue
		}
		if err := c.command(ctx, groupEdit("-d", u), cmdDseditgroup, groupEdit("-a", u)[1:]...); err != nil {
			return err
		}
	}
	return nil
}

// groupEdit is the dseditgroup line that adds (-a) or removes (-d) user
// from the group aeat.
func groupEdit(op, user string) []string {
	return []string{cmdDseditgroup, "-o", "edit", op, user, "-t", "user", GroupName}
}

// storeKeychain makes the keychain of the broker: the password (random,
// or from the password at each use and a salt), the chain, then the
// child that imports the key as ServiceUser.
func (s *session) storeKeychain(ctx context.Context, c *changes, id *p12.Identity) error {
	if err := c.stateDir(ctx, s.d.Owner); err != nil {
		return err
	}
	if err := c.command(ctx, nil, cmdTmutil, "addexclusion", "-p", c.path(MacStateDir)); err != nil {
		return err
	}
	return s.newKeychain(ctx, c, id)
}

// stateDir creates MacStateDir and the home of ServiceUser, checking that
// the parent of MacStateDir belongs to root and refusing symlinks. Each
// folder is given to ServiceUser once, right when it is created. Undo
// removes the state folder with what the keychain child put there.
func (c *changes) stateDir(ctx context.Context, owner Owner) error {
	if u, err := unsafeDir(c.root, filepath.Dir(MacStateDir), owner); err != nil {
		return err
	} else if u != nil {
		return fmt.Errorf("%s is not safe for %s", u.Path, MacStateDir)
	}
	state := c.path(MacStateDir)
	info, err := os.Lstat(state)
	created := errors.Is(err, fs.ErrNotExist)
	if err != nil && !created {
		return err
	}
	if !created && !info.IsDir() {
		return fmt.Errorf("%s: not a directory", state)
	}
	if err := c.mkdir(MacStateDir, modeCredentialDir); err != nil {
		return err
	}
	if created {
		c.onUndo(func(context.Context) error { return os.RemoveAll(state) })
	}
	home := c.path(MacHomeDir)
	hinfo, herr := os.Lstat(home)
	homeCreated := errors.Is(herr, fs.ErrNotExist)
	if herr != nil && !homeCreated {
		return herr
	}
	if !homeCreated && !hinfo.IsDir() {
		return fmt.Errorf("%s: not a directory", home)
	}
	if err := c.mkdir(MacHomeDir, modeCredentialDir); err != nil {
		return err
	}
	if homeCreated {
		if err := c.command(ctx, nil, cmdChown, "-h", ServiceUser+":"+ServiceUser, home); err != nil {
			return err
		}
	}
	// The state folder goes to ServiceUser last: root makes nothing inside
	// a folder that ServiceUser already controls.
	if created {
		if err := c.command(ctx, nil, cmdChown, "-h", ServiceUser+":"+ServiceUser, state); err != nil {
			return err
		}
	}
	return nil
}

// keychainChild runs a keychain request as ServiceUser, through the
// installed binary: the access list of the key names that binary. The
// request, with its secrets, goes on standard input.
func (s *session) keychainChild(ctx context.Context, req keychain.Request) error {
	return keychainRun(ctx, s.d, BinaryPath, req)
}

// keychainRun runs req as ServiceUser through the binary at bin.
func keychainRun(ctx context.Context, d Deps, bin string, req keychain.Request) error {
	in, err := json.Marshal(req)
	if err != nil {
		return err
	}
	defer clear(in)
	args := append([]string{"-u", ServiceUser, "HOME=" + filepath.Join(d.Root, MacHomeDir), filepath.Join(d.Root, bin)}, keychain.Command...)
	out, err := d.Run.Run(ctx, in, cmdSudo, args...)
	var resp keychain.Response
	jerr := json.Unmarshal(bytes.TrimSpace(out), &resp)
	if jerr == nil {
		if rerr := resp.Err(); rerr != nil {
			return rerr
		}
	}
	if err != nil {
		return fmt.Errorf("%s: %w", strings.Join(keychain.Command, " "), err)
	}
	if jerr != nil {
		return fmt.Errorf("%s: %w", strings.Join(keychain.Command, " "), jerr)
	}
	return nil
}

// socketDir creates the folder of the sockets: ServiceUser binds them,
// and the group aeat (or everyone) may open the folder. It is chowned once
// when created.
func (s *session) socketDir(ctx context.Context, c *changes) error {
	mode := fs.FileMode(modeSocketDir)
	if s.allUsers {
		mode = modeSocketDirAll
	}
	sockDir := c.path(MacSocketDir)
	info, err := os.Lstat(sockDir)
	created := errors.Is(err, fs.ErrNotExist)
	if err != nil && !created {
		return err
	}
	if !created && !info.IsDir() {
		return fmt.Errorf("%s: not a directory", sockDir)
	}
	if err := c.mkdir(MacSocketDir, mode); err != nil {
		return err
	}
	if created {
		return c.command(ctx, nil, cmdChown, "-h", ServiceUser+":"+GroupName, sockDir)
	}
	return nil
}

// startDaemon writes the LaunchDaemon and loads it. Undo unloads it
// first: a failed load can leave it loaded.
func (c *changes) startDaemon(ctx context.Context) error {
	if err := c.mkdir(filepath.Dir(DaemonPlist), modeParentDir); err != nil {
		return err
	}
	if err := c.write(DaemonPlist, []byte(daemonPlist()), modeUnit); err != nil {
		return err
	}
	c.onUndo(func(ctx context.Context) error {
		_, err := c.run.Run(ctx, nil, cmdLaunchctl, "bootout", daemonTarget())
		return err
	})
	return c.command(ctx, nil, cmdLaunchctl, "bootstrap", launchdDomain, c.path(DaemonPlist))
}

// daemonPlist is the LaunchDaemon: aeat broker run as ServiceUser, with
// its state folder, restarted when it stops on a failure, its output in
// MacLogPath.
func daemonPlist() string {
	var b strings.Builder
	b.WriteString(plistContentType)
	b.WriteString("<plist version=\"1.0\">\n<dict>\n")
	key := func(k string) { fmt.Fprintf(&b, "\t<key>%s</key>\n", k) }
	str := func(indent, v string) { fmt.Fprintf(&b, "%s<string>%s</string>\n", indent, v) }
	key("Label")
	str("\t", DaemonLabel)
	key("UserName")
	str("\t", ServiceUser)
	key("GroupName")
	str("\t", ServiceUser)
	key("ProgramArguments")
	b.WriteString("\t<array>\n")
	for _, a := range []string{BinaryPath, "broker", "run", "--config", ConfigPath} {
		str("\t\t", a)
	}
	b.WriteString("\t</array>\n")
	key("EnvironmentVariables")
	b.WriteString("\t<dict>\n")
	fmt.Fprintf(&b, "\t\t<key>%s</key>\n", broker.EnvState)
	str("\t\t", MacStateDir)
	b.WriteString("\t\t<key>HOME</key>\n")
	str("\t\t", MacHomeDir)
	b.WriteString("\t</dict>\n")
	key("RunAtLoad")
	b.WriteString("\t<true/>\n")
	key("KeepAlive")
	b.WriteString("\t<dict>\n\t\t<key>SuccessfulExit</key>\n\t\t<false/>\n\t</dict>\n")
	key("Umask")
	b.WriteString("\t<integer>63</integer>\n")
	key("StandardOutPath")
	str("\t", MacLogPath)
	key("StandardErrorPath")
	str("\t", MacLogPath)
	b.WriteString("</dict>\n</plist>\n")
	return b.String()
}

// waitBroker waits until the broker that launchd started answers: launchd
// gives no sign that it listens.
func (s *session) waitBroker(ctx context.Context) error {
	wait := s.d.StartWait
	if wait == 0 {
		wait = macStartWait
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	for {
		_, perr := s.d.Broker.Status(ctx)
		if perr == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return &Error{Code: perr.Code, Err: perr}
		case <-time.After(macStartPoll):
		}
	}
}

// passwordRule is what a new password at each use must be. On macOS it also
// says why it needs more characters than on Linux.
func (s *session) passwordRule() string {
	if s.mac() {
		return fmt.Sprintf(s.t.MacPasswordWhy, minMacPassword)
	}
	return fmt.Sprintf(s.t.PasswordRule, s.minPasswordLen())
}
