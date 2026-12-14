package setup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/uesteibar/aeat-cli/internal/atomicfile"
	"github.com/uesteibar/aeat-cli/internal/system"
)

// Commands that setup runs.
const (
	cmdSystemctl    = "systemctl"
	cmdSystemdCreds = "systemd-creds"
	cmdGroupadd     = "groupadd"
	cmdGroupdel     = "groupdel"
	cmdGpasswd      = "gpasswd"
)

// Modes of what setup writes.
const (
	modeCredentialDir = 0o700
	modeCredential    = 0o600
	modeConfigDir     = 0o755
	modeConfig        = 0o644
	modeUnit          = 0o644
	modeBinary        = 0o755
	modeParentDir     = 0o755
)

// Key choices of systemd-creds encrypt.
const (
	keyHostTPM = "host+tpm2"
	keyHost    = "host"
)

// changes applies steps to the machine and remembers how to undo each
// one. Undo runs them in reverse order and does not stop at a failure.
type changes struct {
	root string
	run  system.Runner
	undo []func(ctx context.Context) error
}

func (c *changes) path(p string) string { return filepath.Join(c.root, p) }

func (c *changes) onUndo(f func(ctx context.Context) error) { c.undo = append(c.undo, f) }

// rollback undoes every change. It ignores the end of ctx: a stop in the
// middle of setup must still clean up.
func (c *changes) rollback(ctx context.Context) error {
	ctx = context.WithoutCancel(ctx)
	var errs []error
	for i := len(c.undo) - 1; i >= 0; i-- {
		if err := c.undo[i](ctx); err != nil {
			errs = append(errs, err)
		}
	}
	c.undo = nil
	return errors.Join(errs...)
}

// command runs a command and remembers its undo command, if any.
func (c *changes) command(ctx context.Context, undo []string, name string, args ...string) error {
	if _, err := c.run.Run(ctx, nil, name, args...); err != nil {
		return fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	if undo != nil {
		c.onUndo(func(ctx context.Context) error {
			_, err := c.run.Run(ctx, nil, undo[0], undo[1:]...)
			return err
		})
	}
	return nil
}

// mkdir creates dir and its missing parents with mode. Undo removes the
// directories it created, when they are empty.
func (c *changes) mkdir(dir string, mode fs.FileMode) error {
	var created []string
	for d := c.path(dir); ; d = filepath.Dir(d) {
		if _, err := os.Stat(d); err == nil {
			break
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		created = append(created, d)
	}
	slices.Reverse(created)
	for i, d := range created {
		m := fs.FileMode(modeParentDir)
		if i == len(created)-1 {
			m = mode
		}
		if err := os.Mkdir(d, m); err != nil {
			return err
		}
		// Mkdir applies the umask; the mode must be exact.
		if err := os.Chmod(d, m); err != nil {
			return err
		}
		c.onUndo(func(context.Context) error { return removeEmpty(d) })
	}
	return nil
}

func removeEmpty(dir string) error {
	err := os.Remove(dir)
	if err == nil || errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if entries, rerr := os.ReadDir(dir); rerr == nil && len(entries) > 0 {
		return nil // something else lives there now
	}
	return err
}

// write replaces the file at p with data and mode, atomically. Undo puts
// back the previous content, or removes the file.
func (c *changes) write(p string, data []byte, mode fs.FileMode) error {
	return c.writeAs(p, data, mode, nil)
}

// writeAs is write for a file that must belong to owner. Without an
// owner, the file belongs to the user that runs setup.
func (c *changes) writeAs(p string, data []byte, mode fs.FileMode, owner *Owner) error {
	full := c.path(p)
	var old []byte
	var oldMode fs.FileMode
	existed := false
	info, err := os.Lstat(full)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return err
	case !info.Mode().IsRegular():
		return fmt.Errorf("%s: not a regular file", full)
	default:
		old, err = readFileNoFollow(full)
		if err != nil {
			return err
		}
		oldMode = info.Mode().Perm()
		existed = true
	}
	if err := atomicfile.Write(full, data, mode, owner); err != nil {
		return err
	}
	c.onUndo(func(context.Context) error {
		if existed {
			return atomicfile.Write(full, old, oldMode, owner)
		}
		return removeFile(full)
	})
	return nil
}

func removeFile(p string) error {
	if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// copyBinary installs the running binary as a new file of owner that only
// owner can change. It does so also when the running binary is the one at
// BinaryPath: that file can belong to a user, and the rename leaves no
// open handle of that user on the installed file.
func (c *changes) copyBinary(src string, owner Owner) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if err := c.mkdir(filepath.Dir(BinaryPath), modeParentDir); err != nil {
		return err
	}
	return c.writeAs(BinaryPath, data, modeBinary, &owner)
}

// encrypt seals plain with systemd-creds for the credential name. The
// secret goes through stdin; no file holds it in the clear.
func (c *changes) encrypt(ctx context.Context, name string, plain []byte, noTPM bool) error {
	key := keyHostTPM
	if noTPM {
		key = keyHost
	}
	out, err := c.run.Run(ctx, plain, cmdSystemdCreds, "encrypt", "--with-key="+key, "--name="+name, "-", "-")
	if err != nil {
		return fmt.Errorf("%s encrypt %s: %w", cmdSystemdCreds, name, err)
	}
	if len(bytes.TrimSpace(out)) == 0 {
		return fmt.Errorf("%s encrypt %s: no output", cmdSystemdCreds, name)
	}
	if err := c.mkdir(CredentialDir, modeCredentialDir); err != nil {
		return err
	}
	return c.write(filepath.Join(CredentialDir, name), out, modeCredential)
}

// systemctl runs systemctl with args.
func (c *changes) systemctl(ctx context.Context, undo []string, args ...string) error {
	if undo != nil {
		undo = append([]string{cmdSystemctl}, undo...)
	}
	return c.command(ctx, undo, cmdSystemctl, args...)
}

// startUnits enables and starts the units. Undo stops and disables them;
// it is registered first, as a failed start can leave some running.
func (c *changes) startUnits(ctx context.Context) error {
	c.onUndo(func(ctx context.Context) error {
		_, err := c.run.Run(ctx, nil, cmdSystemctl, append([]string{"disable", "--now"}, unitNames...)...)
		return err
	})
	return c.command(ctx, nil, cmdSystemctl, append([]string{"enable", "--now"}, unitNames...)...)
}

// writeUnits writes the unit files and reloads systemd. Undo removes them
// and reloads again.
func (c *changes) writeUnits(ctx context.Context, units unitSet) error {
	c.onUndo(func(ctx context.Context) error {
		_, err := c.run.Run(ctx, nil, cmdSystemctl, "daemon-reload")
		return err
	})
	if err := c.mkdir(UnitDir, modeParentDir); err != nil {
		return err
	}
	for _, u := range units.files() {
		if err := c.write(filepath.Join(UnitDir, u.name), []byte(u.content), modeUnit); err != nil {
			return err
		}
	}
	return c.command(ctx, nil, cmdSystemctl, "daemon-reload")
}

// group creates the group aeat, if missing, and adds the users that are
// not in it yet.
func (c *changes) group(ctx context.Context, groups []system.Group, users []string) error {
	var members []string
	exists := false
	for _, g := range groups {
		if g.Name == GroupName {
			exists, members = true, g.Members
		}
	}
	if !exists {
		if err := c.command(ctx, []string{cmdGroupdel, GroupName}, cmdGroupadd, "--system", GroupName); err != nil {
			return err
		}
	}
	for _, u := range users {
		if slices.Contains(members, u) {
			continue
		}
		if err := c.command(ctx, []string{cmdGpasswd, "--delete", u, GroupName}, cmdGpasswd, "--add", u, GroupName); err != nil {
			return err
		}
	}
	return nil
}
