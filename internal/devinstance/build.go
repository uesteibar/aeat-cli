package devinstance

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// UnknownRevision is the revision outside a git checkout, for example in a
// clean export.
const UnknownRevision = "unknown"

// Build compiles aeat and aeat-fake of the module at root into dir. The
// version of aeat is the revision, so status shows what an instance runs.
func Build(ctx context.Context, root, dir, version string) (Binaries, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Binaries{}, err
	}
	b := Binaries{Aeat: filepath.Join(dir, "aeat"), Fake: filepath.Join(dir, "aeat-fake")}
	for _, t := range []struct{ out, pkg, ldflags, tags string }{
		{b.Aeat, "./cmd/aeat", "-X main.version=" + version, "aeattesthook"},
		{b.Fake, "./cmd/aeat-fake", "", ""},
	} {
		args := []string{"build"}
		if t.tags != "" {
			args = append(args, "-tags", t.tags)
		}
		args = append(args, "-ldflags", t.ldflags, "-o", t.out, t.pkg)
		cmd := exec.CommandContext(ctx, "go", args...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			return Binaries{}, fmt.Errorf("devinstance: go build %s: %v\n%s", t.pkg, err, out)
		}
	}
	return b, nil
}

// Revision returns the commit of the checkout at root, whether it has
// changes, and a version string for Build.
func Revision(root string) (revision string, dirty bool, version string) {
	revision = git(root, "rev-parse", "HEAD")
	if revision == "" {
		return UnknownRevision, false, "dev"
	}
	dirty = git(root, "status", "--porcelain") != ""
	version = git(root, "describe", "--tags", "--always", "--dirty")
	return revision, dirty, version
}

func git(root string, args ...string) string {
	cmd := exec.Command("git", args...)
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
