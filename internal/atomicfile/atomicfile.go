// Package atomicfile replaces a file so that no reader sees it half
// written.
package atomicfile

import (
	"io/fs"
	"os"
	"path/filepath"
)

// Owner is the owner a written file gets.
type Owner struct{ UID, GID uint32 }

// Write writes data to a temporary file next to path and renames it over
// path. The temporary file gets mode, and owner unless it is nil, before
// the data is in it. The file is synced before the rename, the folder
// after it.
func Write(path string, data []byte, mode fs.FileMode, owner *Owner) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	done := false
	defer func() {
		if !done {
			f.Close()
			os.Remove(tmp)
		}
	}()
	if owner != nil {
		if err := f.Chown(int(owner.UID), int(owner.GID)); err != nil {
			return err
		}
	}
	if err := f.Chmod(mode); err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	done = true
	if d, err := os.Open(dir); err == nil {
		d.Sync()
		d.Close()
	}
	return nil
}
