//go:build darwin && cgo

package keychain

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestANewKeychainLocksByItself: macOS locks the keychain on sleep and
// after a minute without use, so a broker that dies while it is unlocked
// does not leave it open.
func TestANewKeychainLocksByItself(t *testing.T) {
	path := filepath.Join(t.TempDir(), File)
	k, err := Create(path, []byte("a password of a test keychain"))
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	// security prints the settings on standard error.
	out, err := exec.Command("security", "show-keychain-info", path).CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	info := string(out)
	if !strings.Contains(info, "lock-on-sleep") || !strings.Contains(info, fmt.Sprintf("timeout=%ds", autoLockSeconds)) {
		t.Fatalf("keychain settings: %s", info)
	}
}
