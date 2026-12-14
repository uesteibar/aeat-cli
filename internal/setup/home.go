package setup

import (
	"os"
	"os/user"
	"path/filepath"
	"strings"
)

// envSudoUser names who ran sudo.
const envSudoUser = "SUDO_USER"

// Invoker is the person who ran setup.
func (Local) Invoker() (*user.User, error) {
	return invoker(os.Getenv(envSudoUser), user.Lookup, user.Current)
}

// invoker is sudoUser under sudo, and the current user without it. A
// sudoUser that cannot be looked up is an error: under sudo the current
// user is root, who is never meant.
func invoker(sudoUser string, lookup func(string) (*user.User, error), current func() (*user.User, error)) (*user.User, error) {
	if sudoUser != "" {
		return lookup(sudoUser)
	}
	return current()
}

// expandHome replaces a leading ~ of path as a shell does, which does not
// happen to a typed answer. ~name and a home that is not known stay as
// they are, and reading the file then says that it is not there.
func (s *session) expandHome(path string) string {
	rest, ok := strings.CutPrefix(path, "~")
	if !ok || (rest != "" && !strings.HasPrefix(rest, "/")) {
		return path
	}
	u, err := s.d.Machine.Invoker()
	if err != nil || u.HomeDir == "" {
		return path
	}
	return filepath.Join(u.HomeDir, rest)
}
