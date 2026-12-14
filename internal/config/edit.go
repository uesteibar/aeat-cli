package config

import (
	"bytes"
	"fmt"
	"os"
	"syscall"

	"github.com/uesteibar/aeat-cli/internal/atomicfile"
)

// AddRemoteCaller appends rc to the [[callers.remote]] list of the file at
// path. It checks the whole new file with Parse before it writes, so a
// repeated name or fingerprint changes nothing, and it replaces the file
// atomically with the same mode and owner. Comments and the order of the
// existing keys are kept: the new caller is a text block at the end.
//
// The broker never calls it: sudo aeat callers approve does, as root,
// after the admin channel approved a request.
func AddRemoteCaller(path string, rc RemoteCaller, lookup LookupUser) error {
	checked, err := checkRemote(remoteFile(rc))
	if err != nil {
		return fmt.Errorf("config: new remote caller: %w", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	var buf bytes.Buffer
	buf.Write(data)
	if len(data) > 0 && data[len(data)-1] != '\n' {
		buf.WriteByte('\n')
	}
	// The values passed checkRemote: no quote, backslash or line break.
	fmt.Fprintf(&buf, "\n[[callers.remote]]\nname = %q\nfingerprint = %q\napproved = %q\n",
		checked.Name, checked.Fingerprint, checked.Approved)
	if _, err := Parse(buf.Bytes(), lookup); err != nil {
		return fmt.Errorf("%s: with the new caller: %w", path, err)
	}
	return replaceFile(path, info, buf.Bytes())
}

// replaceFile replaces path with data, with the mode and owner of info.
func replaceFile(path string, info os.FileInfo, data []byte) error {
	var owner *atomicfile.Owner
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		owner = &atomicfile.Owner{UID: st.Uid, GID: st.Gid}
	}
	if err := atomicfile.Write(path, data, info.Mode().Perm(), owner); err != nil {
		return fmt.Errorf("config: %w", err)
	}
	return nil
}
