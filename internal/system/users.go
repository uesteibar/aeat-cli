package system

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"os"
	"path"
	"runtime"
	"slices"
	"strconv"
	"strings"
)

// User is an entry of /etc/passwd.
type User struct {
	Name  string
	UID   uint32
	GID   uint32
	Home  string
	Shell string
}

// Group is an entry of /etc/group.
type Group struct {
	Name    string
	GID     uint32
	Members []string
}

// LoginDefs holds the user ID range of /etc/login.defs.
type LoginDefs struct {
	UIDMin uint32
	UIDMax uint32
}

// The values login.defs(5) gives when the file does not set them.
const (
	DefaultUIDMin = 1000
	DefaultUIDMax = 60000
)

// Shells that do not let a person log in.
var noLoginShells = []string{"nologin", "false"}

const (
	passwdFields = 7
	groupFields  = 4
)

// ParsePasswd reads /etc/passwd. Lines it cannot read are skipped.
func ParsePasswd(r io.Reader) ([]User, error) {
	var users []User
	err := eachLine(r, func(line string) {
		f := strings.Split(line, ":")
		if len(f) != passwdFields {
			return
		}
		uid, err1 := strconv.ParseUint(f[2], 10, 32)
		gid, err2 := strconv.ParseUint(f[3], 10, 32)
		if f[0] == "" || err1 != nil || err2 != nil {
			return
		}
		users = append(users, User{Name: f[0], UID: uint32(uid), GID: uint32(gid), Home: f[5], Shell: f[6]})
	})
	return users, err
}

// ParseGroup reads /etc/group. Lines it cannot read are skipped.
func ParseGroup(r io.Reader) ([]Group, error) {
	var groups []Group
	err := eachLine(r, func(line string) {
		f := strings.Split(line, ":")
		if len(f) != groupFields {
			return
		}
		gid, err := strconv.ParseUint(f[2], 10, 32)
		if f[0] == "" || err != nil {
			return
		}
		g := Group{Name: f[0], GID: uint32(gid)}
		for _, m := range strings.Split(f[3], ",") {
			if m = strings.TrimSpace(m); m != "" {
				g.Members = append(g.Members, m)
			}
		}
		groups = append(groups, g)
	})
	return groups, err
}

// ParseLoginDefs reads UID_MIN and UID_MAX, with the defaults of
// login.defs(5) for a value that is missing or not a number.
func ParseLoginDefs(r io.Reader) LoginDefs {
	defs := LoginDefs{UIDMin: DefaultUIDMin, UIDMax: DefaultUIDMax}
	_ = eachLine(r, func(line string) {
		f := strings.Fields(line)
		if len(f) != 2 {
			return
		}
		n, err := strconv.ParseUint(f[1], 10, 32)
		if err != nil {
			return
		}
		switch f[0] {
		case "UID_MIN":
			defs.UIDMin = uint32(n)
		case "UID_MAX":
			defs.UIDMax = uint32(n)
		}
	})
	return defs
}

// LoginUsers keeps the accounts a person logs in as: a login shell and a
// user ID from UID_MIN to UID_MAX.
func LoginUsers(users []User, defs LoginDefs) []User {
	var out []User
	for _, u := range users {
		if u.UID >= defs.UIDMin && u.UID <= defs.UIDMax && loginShell(u.Shell) {
			out = append(out, u)
		}
	}
	return out
}

func loginShell(shell string) bool {
	return shell != "" && !slices.Contains(noLoginShells, path.Base(shell))
}

// GroupsOf lists the groups of u: its primary group and the groups that
// name it as a member, in the order of /etc/group.
func GroupsOf(u User, groups []Group) []string {
	var out []string
	for _, g := range groups {
		if g.GID == u.GID || slices.Contains(g.Members, u.Name) {
			out = append(out, g.Name)
		}
	}
	return out
}

// Users reads the login users of this machine.
func Users() ([]User, error) {
	all, err := readPasswd()
	if err != nil {
		return nil, err
	}
	if runtime.GOOS == darwin {
		return LoginUsers(all, DarwinLoginDefs), nil
	}
	defs := LoginDefs{UIDMin: DefaultUIDMin, UIDMax: DefaultUIDMax}
	if f, err := os.Open(LoginDefsFile); err == nil {
		defs = ParseLoginDefs(f)
		f.Close()
	}
	return LoginUsers(all, defs), nil
}

// LookupUser finds a user of /etc/passwd by name.
func LookupUser(name string) (User, bool, error) {
	all, err := readPasswd()
	if err != nil {
		return User{}, false, err
	}
	for _, u := range all {
		if u.Name == name {
			return u, true, nil
		}
	}
	return User{}, false, nil
}

// darwin is runtime.GOOS on macOS, where dscl replaces the files.
const darwin = "darwin"

// Groups reads /etc/group, or the groups of Directory Services on macOS.
func Groups() ([]Group, error) {
	if runtime.GOOS == darwin {
		out, err := DsclReadAll(context.Background(), Exec{}, DsclGroups)
		if err != nil {
			return nil, err
		}
		return ParseDsclGroups(bytes.NewReader(out))
	}
	f, err := os.Open(GroupFile)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return ParseGroup(f)
}

func readPasswd() ([]User, error) {
	if runtime.GOOS == darwin {
		out, err := DsclReadAll(context.Background(), Exec{}, DsclUsers)
		if err != nil {
			return nil, err
		}
		return ParseDsclUsers(bytes.NewReader(out))
	}
	f, err := os.Open(PasswdFile)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return ParsePasswd(f)
}

// eachLine calls fn for each line that is not empty or a comment.
func eachLine(r io.Reader, fn func(string)) error {
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fn(line)
	}
	return sc.Err()
}
