package setup

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// dropInDirs are the folders where systemd reads drop-in folders of a
// system unit: systemctl edit writes below the first, systemctl edit
// --runtime below the second, systemctl set-property below the next two,
// and packages below the last two.
var dropInDirs = []string{
	UnitDir,
	"/run/systemd/system",
	"/etc/systemd/system.control",
	"/run/systemd/system.control",
	"/usr/local/lib/systemd/system",
	"/usr/lib/systemd/system",
}

const (
	dropInFolderSuffix = ".d"
	dropInFileSuffix   = ".conf" // systemd reads no other file of the folder
	unitNameDash       = "-"
)

// dropInFolders names the drop-in folders that systemd reads for a unit:
// that of its name, one for each start of the name that ends in a dash,
// and that of every unit of its type. For aeat-broker-admin.socket these
// are aeat-broker-admin.socket.d, aeat-broker-.socket.d, aeat-.socket.d
// and socket.d.
func dropInFolders(unit string) []string {
	kind := filepath.Ext(unit)
	name := strings.TrimSuffix(unit, kind)
	out := []string{unit + dropInFolderSuffix}
	for {
		i := strings.LastIndex(name, unitNameDash)
		if i < 0 {
			return append(out, strings.TrimPrefix(kind, ".")+dropInFolderSuffix)
		}
		name = name[:i]
		out = append(out, name+unitNameDash+kind+dropInFolderSuffix)
	}
}

// dropIns names the files that systemd adds to the units of the broker
// from drop-in folders. Setup writes none, so each one comes from
// somebody else, and each one can change a unit: the sandbox of the
// service, or who can connect to a socket.
func dropIns(root string) ([]string, error) {
	var out []string
	for _, dir := range dropInDirs {
		for _, unit := range unitNames {
			for _, folder := range dropInFolders(unit) {
				files, err := dropInFiles(filepath.Join(root, dir, folder))
				if err != nil {
					return nil, err
				}
				out = append(out, files...)
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

func dropInFiles(folder string) ([]string, error) {
	entries, err := os.ReadDir(folder)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), dropInFileSuffix) {
			out = append(out, filepath.Join(folder, e.Name()))
		}
	}
	return out, nil
}
