// Package system reads facts about this machine for setup and doctor: the
// users, the ways a user can become root, the TPM, disk encryption, the
// systemd version, the file system of a path and the network addresses.
// It changes nothing.
package system

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// Paths of the machine that the facts come from.
const (
	PasswdFile    = "/etc/passwd"
	GroupFile     = "/etc/group"
	LoginDefsFile = "/etc/login.defs"
	MountInfoFile = "/proc/self/mountinfo"
	SysRoot       = "/sys"
	// DockerSocket is the socket of the root Docker daemon. A rootless
	// daemon has its socket under /run/user and gives no root.
	DockerSocket = "/var/run/docker.sock"
)

// Runner runs a command with stdin and returns its standard output.
type Runner interface {
	Run(ctx context.Context, stdin []byte, name string, args ...string) ([]byte, error)
}

// Exec runs commands on this machine.
type Exec struct{}

// maxStderr bounds the standard error kept in an error.
const maxStderr = 512

// commandEnv is the whole environment of a command: system folders on
// PATH and the C locale, since this program reads the output. Nothing
// comes from the caller, whose environment root must not trust.
var commandEnv = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LC_ALL=C"}

// trustedBinDirs are the fixed root-owned system directories searched
// when a system tool is named without a full path. Exec never searches
// PATH so a caller's environment cannot hijack a tool run as root.
var trustedBinDirs = []string{"/usr/bin", "/bin", "/usr/sbin", "/sbin"}

// ErrUntrustedTool is returned when a system tool is absent from
// trustedBinDirs but exists somewhere on PATH. Callers must not treat it as
// "not installed" (for example, doctor must report the check as skipped,
// never OK).
var ErrUntrustedTool = errors.New("tool found on PATH outside trusted system directories")

// resolveTool returns an absolute path for name, looking only in
// trustedBinDirs when name is not already absolute. If the tool is absent
// from trustedBinDirs but found on PATH, resolveTool returns ErrUntrustedTool
// instead of exec.ErrNotFound so callers can distinguish "not installed"
// from "installed outside trusted folders".
func resolveTool(name string) (string, error) {
	if filepath.IsAbs(name) {
		return name, nil
	}
	if strings.ContainsRune(name, filepath.Separator) {
		return "", fmt.Errorf("%s: %w", name, exec.ErrNotFound)
	}
	for _, dir := range trustedBinDirs {
		p := filepath.Join(dir, name)
		info, err := os.Stat(p)
		if err == nil && !info.IsDir() && info.Mode().Perm()&0o111 != 0 {
			return p, nil
		}
	}
	if found, err := exec.LookPath(name); err == nil {
		return "", fmt.Errorf("%s (%s): %w", name, found, ErrUntrustedTool)
	}
	return "", fmt.Errorf("%s: %w", name, exec.ErrNotFound)
}

// Run runs name with args, in the C locale. A failure carries the first
// bytes of standard error, which the commands of this package never fill
// with secrets. System tools are resolved only in trustedBinDirs, never
// through PATH.
func (Exec) Run(ctx context.Context, stdin []byte, name string, args ...string) ([]byte, error) {
	bin, err := resolveTool(name)
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = slices.Clone(commandEnv)
	for _, k := range passEnv {
		if v, ok := os.LookupEnv(k); ok {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
	}
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if len(msg) > maxStderr {
			msg = msg[:maxStderr]
		}
		if msg != "" {
			return stdout.Bytes(), fmt.Errorf("%s: %w: %s", name, err, msg)
		}
		return stdout.Bytes(), fmt.Errorf("%s: %w", name, err)
	}
	return stdout.Bytes(), nil
}

// NotInstalled reports whether err says that the command does not exist.
func NotInstalled(err error) bool {
	return errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist)
}

// Host reads the facts of one machine.
type Host struct {
	Run          Runner
	DockerSocket string // empty: DockerSocket
}

// Local is the Host of this machine.
func Local() Host { return Host{Run: Exec{}} }

func (h Host) dockerSocket() string {
	if h.DockerSocket != "" {
		return h.DockerSocket
	}
	return DockerSocket
}
