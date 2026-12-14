package system

import (
	"bufio"
	"context"
	"errors"
	"net"
	"runtime"
	"slices"
	"strings"
	"time"
)

// Groups whose members can become root.
const (
	GroupDocker = "docker"
	GroupLXD    = "lxd"
	GroupIncus  = "incus"
	// GroupIncusAdmin opens the socket of incus with full control.
	GroupIncusAdmin = "incus-admin"
	GroupLibvirt    = "libvirt"
	GroupDisk       = "disk"
)

// RootGroups are the groups whose members can become root without a
// password. docker counts only when the root daemon answers.
var RootGroups = []string{GroupDocker, GroupLXD, GroupIncus, GroupIncusAdmin, GroupLibvirt, GroupDisk}

// Sudo is what sudo lets a user do.
type Sudo int

const (
	SudoNone       Sudo = iota // no sudo rule
	SudoPassword               // rules that ask for the password of the user
	SudoNoPassword             // at least one NOPASSWD rule
)

func (s Sudo) String() string {
	switch s {
	case SudoPassword:
		return "password"
	case SudoNoPassword:
		return "nopasswd"
	}
	return "none"
}

// Texts of sudo -l in the C locale. The tags are sudoers syntax and are
// the same in every language; the two sentences are not.
const (
	sudoRulesHeader    = " may run the following commands on "
	sudoNoRules        = " is not allowed to run sudo on "
	sudoNoPasswd       = "NOPASSWD:"
	sudoNoAuthenticate = "!authenticate"
)

// ErrSudoOutput says that the output of sudo -l has a shape that this
// package does not know, so the sudo rules of the user are unknown.
var ErrSudoOutput = errors.New("system: sudo -l gave an output that is not known")

// ParseSudoList reads the output of sudo -l -n -U USER. Any NOPASSWD rule
// counts as root without a password, whatever command it names: many
// commands can start a shell, and the safe answer for the key is yes. So
// does a Defaults entry that turns authentication off, which shows no tag
// on the rules. An output without one of the two known sentences is
// ErrSudoOutput, never "no rule".
func ParseSudoList(out string) (Sudo, error) {
	switch {
	case strings.Contains(out, sudoNoPasswd), strings.Contains(out, sudoNoAuthenticate):
		return SudoNoPassword, nil
	case strings.Contains(out, sudoRulesHeader):
		return SudoPassword, nil
	case strings.Contains(out, sudoNoRules):
		return SudoNone, nil
	}
	return SudoNone, ErrSudoOutput
}

// RootPath is a group of RootGroups that the user is in.
type RootPath struct {
	Group  string
	Active bool // the group gives root now; false for docker when the daemon does not answer
}

// RootRisk lists the ways a user can become root.
type RootRisk struct {
	User    string
	Paths   []RootPath
	Sudo    Sudo
	SudoErr error // sudo -l failed: the sudo rules are unknown
}

// Exposed reports whether the user can become root without a password.
func (r RootRisk) Exposed() bool {
	if r.Sudo == SudoNoPassword {
		return true
	}
	for _, p := range r.Paths {
		if p.Active {
			return true
		}
	}
	return false
}

// RootPaths checks the groups of u and, with sudo -l as root, its sudo
// rules. A machine without sudo has no sudo rules.
func (h Host) RootPaths(ctx context.Context, u User, groups []Group) RootRisk {
	r := RootRisk{User: u.Name, Paths: h.GroupPaths(ctx, u, groups)}
	out, err := h.Run.Run(ctx, nil, "sudo", "-l", "-n", "-U", u.Name)
	switch {
	case err == nil:
		r.Sudo, r.SudoErr = ParseSudoList(string(out))
	case NotInstalled(err):
	default:
		r.SudoErr = err
	}
	return r
}

// GroupPaths checks only the groups of u. It needs no root.
func (h Host) GroupPaths(ctx context.Context, u User, groups []Group) []RootPath {
	var paths []RootPath
	for _, g := range GroupsOf(u, groups) {
		// Docker Desktop runs its daemon in a VM: on macOS the docker
		// group gives no root of this machine.
		if !slices.Contains(RootGroups, g) || (g == GroupDocker && runtime.GOOS == darwin) {
			continue
		}
		p := RootPath{Group: g, Active: true}
		if g == GroupDocker {
			p.Active = DockerAnswers(ctx, h.dockerSocket())
		}
		paths = append(paths, p)
	}
	return paths
}

// dockerTimeout bounds the ping of the Docker daemon.
const dockerTimeout = 3 * time.Second

const (
	dockerPing   = "GET /_ping HTTP/1.0\r\nHost: docker\r\n\r\n"
	httpStatusOK = " 200 "
)

// DockerAnswers reports whether the Docker daemon behind socket answers its
// ping. A daemon that is disabled leaves the user in the docker group
// without a way to root.
func DockerAnswers(ctx context.Context, socket string) bool {
	ctx, cancel := context.WithTimeout(ctx, dockerTimeout)
	defer cancel()
	var d net.Dialer
	c, err := d.DialContext(ctx, "unix", socket)
	if err != nil {
		return false
	}
	defer c.Close()
	if deadline, ok := ctx.Deadline(); ok {
		_ = c.SetDeadline(deadline)
	}
	if _, err := c.Write([]byte(dockerPing)); err != nil {
		return false
	}
	status, err := bufio.NewReader(c).ReadString('\n')
	if err != nil {
		return false
	}
	return strings.HasPrefix(status, "HTTP/") && strings.Contains(status, httpStatusOK)
}
