package main

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"

	"github.com/uesteibar/aeat-cli/internal/fakerelease"
	"github.com/uesteibar/aeat-cli/internal/update"
)

// The asset of a release that the machines of the scenarios run: they
// have the architecture of the host, and on a Mac its system.
var releaseAsset = "aeat_" + runtime.GOOS + "_" + runtime.GOARCH

// hostRelease writes a release of bin into a new folder on the host:
// the binary as releaseAsset, SHA256SUMS and the notes. It returns the
// folder.
func (s *sc) hostRelease(bin, notes string) string {
	data, err := os.ReadFile(bin)
	s.must(err, "read "+bin)
	dir, err := os.MkdirTemp(s.bins.dir, "release-")
	s.must(err, "a release folder")
	sum := sha256.Sum256(data)
	sums := []byte(hex.EncodeToString(sum[:]) + "  " + releaseAsset + "\n")
	for name, content := range map[string][]byte{
		releaseAsset:          data,
		update.SumsFile:       sums,
		fakerelease.NotesFile: []byte(notes),
	} {
		mode := os.FileMode(0o644)
		if name == releaseAsset {
			mode = 0o755
		}
		s.must(os.WriteFile(filepath.Join(dir, name), content, mode), "write "+name)
	}
	return dir
}
