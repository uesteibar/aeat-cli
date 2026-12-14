package setup

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/uesteibar/aeat-cli/internal/atomicfile"
	"github.com/uesteibar/aeat-cli/internal/update"
)

// Owner is the user and the group that own what setup installs. The zero
// value is root, as on a real machine. Tests run without root and install
// as their own user.
type Owner = atomicfile.Owner

// othersWrite are the mode bits that let the group or other users write.
const othersWrite = 0o022

// pathFault says why a user other than the owner can change a path.
type pathFault int

const (
	faultNone     pathFault = iota
	faultOwner              // it belongs to another user
	faultWritable           // the group or other users can write to it
	faultNotFile            // it is a link or another thing that is not a file
	faultMissing
)

// unsafePath is a file or a folder that lets a user other than root change
// a program or state file that setup or the broker trusts.
type unsafePath struct {
	Path  string
	Fault pathFault
	Dir   bool
}

// maxLinks is how many links unsafeDir follows on one path, as the kernel.
const maxLinks = 40

// unsafeDir gives the first existing folder on the way to targetDir under
// root that a user other than owner can change, or nil. It walks the path
// one element at a time with Lstat and follows each link by hand, so the
// folders a link leads through are checked too, even when the last folder
// does not exist yet. A folder that does not exist yet is fine: setup
// makes it.
func unsafeDir(root, targetDir string, owner Owner) (*unsafePath, error) {
	top := filepath.Join(string(filepath.Separator), root)
	if u, err := checkDir(top, owner); u != nil || err != nil {
		return u, err
	}
	cur, todo, links := top, elements(targetDir), 0
	for len(todo) > 0 {
		name := todo[0]
		todo = todo[1:]
		if name == ".." {
			// Every folder above cur was checked on the way down.
			if cur != top {
				cur = filepath.Dir(cur)
			}
			continue
		}
		next := filepath.Join(cur, name)
		info, err := os.Lstat(next)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		if info.Mode()&fs.ModeSymlink == 0 {
			if u := dirFault(next, info, owner); u != nil {
				return u, nil
			}
			cur = next
			continue
		}
		if links++; links > maxLinks {
			return nil, &fs.PathError{Op: "lstat", Path: next, Err: syscall.ELOOP}
		}
		target, err := os.Readlink(next)
		if err != nil {
			return nil, err
		}
		rest := elements(target)
		if filepath.IsAbs(target) {
			// Under a test root, a link to a place inside it stays there.
			cur = string(filepath.Separator)
			if rel, err := filepath.Rel(top, target); err == nil && filepath.IsLocal(rel) {
				cur, rest = top, elements(rel)
			} else if u, err := checkDir(cur, owner); u != nil || err != nil {
				return u, err
			}
		}
		todo = append(rest, todo...)
	}
	return nil, nil
}

// elements splits a path into its names, without empty names and ".".
func elements(p string) []string {
	var out []string
	for _, e := range strings.Split(filepath.ToSlash(p), "/") {
		if e != "" && e != "." {
			out = append(out, e)
		}
	}
	return out
}

// checkDir checks with Stat a folder that unsafeDir starts from.
func checkDir(d string, owner Owner) (*unsafePath, error) {
	info, err := os.Stat(d)
	if err != nil {
		return nil, err
	}
	return dirFault(d, info, owner), nil
}

func dirFault(d string, info fs.FileInfo, owner Owner) *unsafePath {
	if !info.IsDir() {
		return &unsafePath{Path: d, Fault: faultNotFile, Dir: true}
	}
	if f := faultOf(info, owner); f != faultNone {
		return &unsafePath{Path: d, Fault: f, Dir: true}
	}
	return nil
}

// unsafeBinaryDir gives the first folder on the way to the binary that a
// user other than owner can change, or nil.
func unsafeBinaryDir(root string, owner Owner) (*unsafePath, error) {
	return unsafeDir(root, filepath.Dir(BinaryPath), owner)
}

// unsafeLibDir gives the first folder on the way to LibDir (including
// LibDir itself) that a user other than owner can change, or nil.
func unsafeLibDir(root string, owner Owner) (*unsafePath, error) {
	return unsafeDir(root, LibDir, owner)
}

// unsafeRegularFile checks with Lstat that path under root is a regular
// file owned by owner and not writable by others.
func unsafeRegularFile(root, path string, owner Owner) (*unsafePath, error) {
	p := filepath.Join(root, path)
	info, err := os.Lstat(p)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return &unsafePath{Path: p, Fault: faultMissing}, nil
	case err != nil:
		return nil, err
	case !info.Mode().IsRegular():
		return &unsafePath{Path: p, Fault: faultNotFile}, nil
	}
	if f := faultOf(info, owner); f != faultNone {
		return &unsafePath{Path: p, Fault: f}, nil
	}
	return nil, nil
}

// unsafeBinary checks the folders and then the installed binary itself.
func unsafeBinary(root string, owner Owner) (*unsafePath, error) {
	if u, err := unsafeBinaryDir(root, owner); u != nil || err != nil {
		return u, err
	}
	return unsafeRegularFile(root, BinaryPath, owner)
}

func faultOf(info fs.FileInfo, owner Owner) pathFault {
	st, ok := info.Sys().(*syscall.Stat_t)
	switch {
	case !ok || st.Uid != owner.UID:
		return faultOwner
	case info.Mode().Perm()&othersWrite != 0:
		return faultWritable
	}
	return faultNone
}

// maxReadNoFollow is the most readFileNoFollow reads: the size of the
// largest file it reads, the binary.
const maxReadNoFollow = update.MaxBinary

// readFileNoFollow opens path with O_NOFOLLOW, verifies it is a regular
// file, and returns its contents, up to maxReadNoFollow.
func readFileNoFollow(path string) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: not a regular file", path)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxReadNoFollow+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxReadNoFollow {
		return nil, fmt.Errorf("%s: %w", path, errTooLarge)
	}
	return data, nil
}

// binaryDirFix gives a folder (twice) to root, closed to other users.
const binaryDirFix = "sudo chown root:root %s && sudo chmod go-w %s"

// binaryDir refuses to install or update when another user can change a
// folder on the way to BinaryPath or LibDir: the broker or update would
// run what that user puts there. The last line of the refusal is nothing:
// what the run left as it was.
func (s *session) binaryDir(nothing string) error {
	for _, target := range []struct {
		dir   string
		label string
	}{
		{filepath.Dir(BinaryPath), BinaryPath},
		{LibDir, LibDir},
	} {
		if err := s.checkSafeDir(target.dir, target.label, nothing); err != nil {
			return err
		}
	}
	return nil
}

func (s *session) checkSafeDir(targetDir, label, nothing string) error {
	u, err := unsafeDir(s.d.Root, targetDir, s.d.Owner)
	if err != nil {
		s.report(Event{Mark: MarkFailed, Text: fmt.Sprintf(s.t.BinaryDirUnknown, err), Lines: []string{nothing}})
		return refuse("the folder of %s: %v", label, err)
	}
	if u == nil {
		return nil
	}
	text := s.t.BinaryDirWritable
	if u.Fault != faultWritable {
		text = s.t.BinaryDirOwner
	}
	fix := binaryDirFix
	if s.mac() {
		fix = macBinaryDirFix
	}
	s.report(Event{Mark: MarkFailed, Text: fmt.Sprintf(text, u.Path), Lines: []string{s.t.BinaryDirWhy},
		Hint: fmt.Sprintf(fix, u.Path, u.Path)})
	s.report(Event{Text: nothing})
	return refuse("the folder %s is not safe for %s", u.Path, label)
}
