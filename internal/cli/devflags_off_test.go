//go:build !aeattesthook

package cli_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/uesteibar/aeat-cli/internal/proto"
)

// A release binary has no --dev-* flag: setup refuses each one as unknown
// and writes nothing at the path it names.
func TestReleaseSetupRefusesDevFlags(t *testing.T) {
	m := newMachine(t)
	target := filepath.Join(m.root, "victim")
	for _, flag := range []string{"--dev-frames", "--dev-endpoint", "--dev-ca", "--dev-now", "--dev-aeat-timeout"} {
		r := m.run("setup", flag, target)
		wantExit(t, r, proto.ExitUsage)
		if !strings.Contains(r.err, "Unknown flag: "+flag) {
			t.Errorf("setup %s: stderr %q", flag, r.err)
		}
	}
	if _, err := os.Lstat(target); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("setup wrote the --dev-frames file: %v", err)
	}
}
