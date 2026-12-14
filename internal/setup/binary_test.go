package setup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/uesteibar/aeat-cli/internal/i18n"
	"github.com/uesteibar/aeat-cli/internal/proto"
)

// testOwner is the user that runs the tests. What setup installs in a
// test belongs to it, as it belongs to root on a real machine.
func testOwner() Owner { return Owner{UID: uint32(os.Getuid()), GID: uint32(os.Getgid())} }

// stranger is a user that is not the one that runs the tests.
func stranger() Owner { return Owner{UID: uint32(os.Getuid()) + 1, GID: uint32(os.Getgid()) + 1} }

// installBinary puts the aeat binary at its place under the root.
func (e *env) installBinary(mode os.FileMode) string {
	e.t.Helper()
	p := e.path(BinaryPath)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("#!aeat binary\n"), mode); err != nil {
		e.t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil {
		e.t.Fatal(err)
	}
	return p
}

func (e *env) chmod(p string, mode os.FileMode) {
	e.t.Helper()
	if err := os.Chmod(e.path(p), mode); err != nil {
		e.t.Fatal(err)
	}
}

// The one-line install can leave a binary that a user can change. Setup
// runs from that same file: it must still put a new file of root there.
func TestSetupInstallsTheBinaryItRunsFromAsANewFile(t *testing.T) {
	e := newEnv(t)
	e.binary = e.installBinary(0o775)
	before, err := os.Stat(e.binary)
	if err != nil {
		t.Fatal(err)
	}
	if err := Run(context.Background(), e.deps(), e.flags()); err != nil {
		t.Fatalf("setup: %v\n%s", err, e.ui.screen())
	}
	after, err := os.Lstat(e.binary)
	if err != nil {
		t.Fatal(err)
	}
	if os.SameFile(before, after) {
		t.Error("the binary is still the file that was there")
	}
	if got := after.Mode(); got != modeBinary {
		t.Errorf("mode %v, want %v", got, os.FileMode(modeBinary))
	}
	if got := string(e.read(BinaryPath)); got != "#!aeat binary\n" {
		t.Errorf("content %q", got)
	}
}

// The broker runs /usr/local/bin/aeat with the certificate. Setup installs
// nothing while a user other than root can change a folder on the way.
func TestSetupRefusesAFolderOfTheBinaryThatOthersCanChange(t *testing.T) {
	binDir := filepath.Dir(BinaryPath)
	s := i18n.ES.S()
	cases := map[string]struct {
		prepare func(e *env)
		owner   Owner
		text    string
		dir     string
	}{
		"the group can write in the folder": {
			prepare: func(e *env) { e.chmod(binDir, 0o775) },
			owner:   testOwner(), text: s.BinaryDirWritable, dir: binDir,
		},
		"everybody can write in a parent": {
			prepare: func(e *env) { e.chmod(filepath.Dir(binDir), 0o777) },
			owner:   testOwner(), text: s.BinaryDirWritable, dir: filepath.Dir(binDir),
		},
		"the folder belongs to another user": {
			prepare: func(*env) {},
			owner:   stranger(), text: s.BinaryDirOwner, dir: "/",
		},
		"the folder is a link to one that everybody can write in": {
			prepare: func(e *env) {
				open := e.path("/srv/open")
				if err := os.MkdirAll(open, 0o755); err != nil {
					e.t.Fatal(err)
				}
				e.chmod("/srv/open", 0o777)
				if err := os.Remove(e.path(binDir)); err != nil {
					e.t.Fatal(err)
				}
				if err := os.Symlink(open, e.path(binDir)); err != nil {
					e.t.Fatal(err)
				}
			},
			owner: testOwner(), text: s.BinaryDirWritable, dir: "/srv/open",
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			if err := os.MkdirAll(e.path(binDir), 0o755); err != nil {
				t.Fatal(err)
			}
			c.prepare(e)
			e.owner = c.owner
			before := e.files()
			err := Run(context.Background(), e.deps(), e.flags())
			wantError(t, err, proto.CodeInvalidArgument)
			want := "✗ " + fmt.Sprintf(c.text, e.path(c.dir))
			if !strings.Contains(e.ui.screen(), want) {
				t.Errorf("no %q on the screen:\n%s", want, e.ui.screen())
			}
			if !slices.Equal(e.files(), before) || len(e.run.calls) != 0 || !e.certKept() {
				t.Errorf("files %v, commands %v, certificate kept %v", e.files(), e.run.lines(), e.certKept())
			}
		})
	}
}

func TestDoctorChecksWhoCanChangeTheBinary(t *testing.T) {
	binDir := filepath.Dir(BinaryPath)
	s := i18n.EN.Sec()
	cases := map[string]struct {
		prepare func(e *env)
		state   CheckState
		text    string
		path    string
	}{
		"only root": {
			prepare: func(*env) {},
			state:   StateOK, text: s.BinaryOK, path: BinaryPath,
		},
		"the group can write to the binary": {
			prepare: func(e *env) { e.chmod(BinaryPath, 0o775) },
			state:   StateFailed, text: s.BinaryWritable, path: BinaryPath,
		},
		"the binary belongs to another user": {
			prepare: func(e *env) { e.owner = stranger() },
			state:   StateFailed, text: s.BinaryOwner, path: "/",
		},
		"everybody can write in the folder": {
			prepare: func(e *env) { e.chmod(binDir, 0o777) },
			state:   StateFailed, text: s.BinaryWritable, path: binDir,
		},
		"the binary is a link": {
			prepare: func(e *env) {
				other := filepath.Join(e.t.TempDir(), "aeat")
				if err := os.Rename(e.path(BinaryPath), other); err != nil {
					e.t.Fatal(err)
				}
				if err := os.Symlink(other, e.path(BinaryPath)); err != nil {
					e.t.Fatal(err)
				}
			},
			state: StateFailed, text: s.BinaryNotFile, path: BinaryPath,
		},
		"no binary": {
			prepare: func(e *env) {
				if err := os.Remove(e.path(BinaryPath)); err != nil {
					e.t.Fatal(err)
				}
			},
			state: StateFailed, text: s.BinaryMissing, path: BinaryPath,
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.configure(hereSettings(userAgent))
			c.prepare(e)
			got := e.doctor(DoctorOptions{}).check(t, CheckBinary)
			if got.State != c.state || got.Text != fmt.Sprintf(c.text, e.path(c.path)) {
				t.Fatalf("check %+v, want %s %q", got, c.state, fmt.Sprintf(c.text, e.path(c.path)))
			}
			if c.state == StateFailed && (got.Reason != s.BinaryWhy || got.Fix == "") {
				t.Errorf("reason %q, fix %q", got.Reason, got.Fix)
			}
		})
	}
}

// A link on the way to a folder that does not exist yet leads through
// other folders. Who can change those can change the folder too.
func TestUnsafeDirFollowsALinkOnTheWayToAFolderNotMadeYet(t *testing.T) {
	for name, target := range map[string]func(root, lib string) string{
		"absolute": func(_, lib string) string { return lib },
		"relative": func(string, string) string { return "../../srv/open/lib" },
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			open := filepath.Join(root, "srv", "open")
			lib := filepath.Join(open, "lib")
			if err := os.MkdirAll(lib, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(open, 0o777); err != nil {
				t.Fatal(err)
			}
			local := filepath.Join(root, filepath.Dir(filepath.Dir(LibDir)))
			if err := os.MkdirAll(local, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target(root, lib), filepath.Join(local, "lib")); err != nil {
				t.Fatal(err)
			}
			u, err := unsafeDir(root, LibDir, testOwner())
			if err != nil || u == nil || u.Path != open || u.Fault != faultWritable {
				t.Fatalf("unsafeDir = %+v, %v; want %s writable by others", u, err, open)
			}
		})
	}
}

// Root reads files that another user may have grown: the read stops at
// a limit instead of filling the memory.
func TestReadFileNoFollowHasALimit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "salt")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(maxReadNoFollow + 1); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if _, err := readFileNoFollow(path); !errors.Is(err, errTooLarge) {
		t.Fatalf("readFileNoFollow of a file over the limit: %v, want errTooLarge", err)
	}
}
