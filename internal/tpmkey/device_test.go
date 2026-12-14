package tpmkey

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A file that is not a character device is not a TPM: opening it would
// send key material to whatever is there.
func TestOpenerRefusesAPathThatIsNotACharacterDevice(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "tpm")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink("/dev/null", link); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{file, link, dir} {
		tpm, err := Device{Path: path}.Opener()()
		if err == nil {
			tpm.Close()
			t.Fatalf("Opener(%s) opened it, want a refusal", path)
		}
		if !strings.Contains(err.Error(), "not a character device") {
			t.Errorf("Opener(%s) = %v, want a character device error", path, err)
		}
	}
}
