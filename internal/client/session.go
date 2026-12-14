package client

import (
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"syscall"

	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/system"
)

// groupWrite is the permission a member of the group needs to connect to a
// socket.
const groupWrite fs.FileMode = 0o020

// Session is what tells a user who may not call the broker from a caller
// whose session started before the user got the group of the socket. The
// zero value reads this machine.
type Session struct {
	ConfigPath string                         // the broker configuration; empty: config.DefaultPath
	GroupFile  string                         // the group database; empty: system.GroupFile
	User       func() (string, uint32, error) // the name and primary group; nil: the user of this process
	Groups     func() ([]int, error)          // nil: the groups of this process
}

// lacksGroup reports whether a new session of the user could open socket
// and this one cannot: the user is a caller in the configuration of this
// socket and a member of its group, and the process does not have that
// group. It returns the name of the user. Anything it cannot read, or
// does not expect, answers false. It decides only what the error says.
func (s *Session) lacksGroup(socket string) (string, bool) {
	if s == nil {
		s = &Session{}
	}
	data, err := os.ReadFile(orElse(s.ConfigPath, config.DefaultPath))
	if err != nil {
		return "", false
	}
	st, err := config.ReadSettings(data)
	if err != nil || filepath.Clean(orElse(st.Socket, config.DefaultSocket)) != filepath.Clean(socket) {
		return "", false
	}
	lookup := s.User
	if lookup == nil {
		lookup = processUser
	}
	name, primary, err := lookup()
	if err != nil || !st.LocalAll && !slices.Contains(st.Local, name) {
		return "", false
	}

	info, err := os.Stat(socket)
	if err != nil || info.Mode().Perm()&groupWrite == 0 {
		return "", false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !member(orElse(s.GroupFile, system.GroupFile), stat.Gid, name, primary) {
		return "", false
	}
	groups := s.Groups
	if groups == nil {
		groups = processGroups
	}
	have, err := groups()
	if err != nil || slices.Contains(have, int(stat.Gid)) {
		return "", false
	}
	return name, true
}

// member reports whether the group database has gid as the group of the
// callers and name in it.
func member(groupFile string, gid uint32, name string, primary uint32) bool {
	f, err := os.Open(groupFile)
	if err != nil {
		return false
	}
	defer f.Close()
	groups, err := system.ParseGroup(f)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(groups, func(g system.Group) bool {
		return g.GID == gid && g.Name == config.CallerGroup && (primary == gid || slices.Contains(g.Members, name))
	})
}

func processUser() (string, uint32, error) {
	u, err := user.Current()
	if err != nil {
		return "", 0, err
	}
	gid, err := strconv.ParseUint(u.Gid, 10, 32)
	return u.Username, uint32(gid), err
}

// processGroups are the effective and the supplementary groups of this
// process.
func processGroups() ([]int, error) {
	groups, err := os.Getgroups()
	return append(groups, os.Getegid()), err
}

func orElse(value, fallback string) string {
	if value != "" {
		return value
	}
	return fallback
}
