package main

import (
	"bufio"
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The commands are tested in internal/cli; here only the version that the
// build sets.
func TestVersionPrintsTheBuildVersion(t *testing.T) {
	old := version
	version = "v9.9.9-test"
	t.Cleanup(func() { version = old })

	for _, args := range [][]string{{"--version"}, {"version"}} {
		var out, errOut bytes.Buffer
		code := run(context.Background(), args, func(string) string { return "" }, &out, &errOut)
		if code != 0 || out.String() != "aeat v9.9.9-test\n" {
			t.Fatalf("%v: exit %d, stdout %q, stderr %q", args, code, out.String(), errOut.String())
		}
	}
}

// A release binary (built without -tags aeattesthook) must refuse
// environment = "dev" in broker.toml.
func TestReleaseBinaryRefusesDevEnvironment(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "aeat")
	build := exec.Command("go", "build", "-o", bin, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	cfg := filepath.Join(dir, "broker.toml")
	data := `environment = "dev"
[dev]
endpoint = "https://127.0.0.1:8443"
ca = "/tmp/ca.pem"
[listen]
socket = "/tmp/broker.sock"
admin_socket = "/tmp/admin.sock"
[callers]
local_all = true
`
	if err := os.WriteFile(cfg, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(bin, "broker", "run", "--config", cfg).CombinedOutput()
	if err == nil {
		t.Fatalf("release binary accepted environment = dev:\n%s", out)
	}
	if !strings.Contains(string(out), "not allowed in a release build") {
		t.Fatalf("unexpected error:\n%s", out)
	}
}

// A release binary does not link the testing package: test-only paths
// hang on a build tag or on a switch that only tests turn on.
func TestReleaseBinaryDoesNotLinkTesting(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	for _, pkg := range strings.Fields(string(out)) {
		if pkg == "testing" {
			t.Fatal("the release binary links the testing package")
		}
	}
}

// THIRD_PARTY_NOTICES must include the Go standard library and runtime license
// and match the exact module set compiled into ./cmd/aeat on linux and darwin.
func TestThirdPartyNoticesMatchesDependencies(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "THIRD_PARTY_NOTICES"))
	if err != nil {
		t.Fatal(err)
	}
	const sep = "--------------------------------------------------------------------------------"
	var headers []string
	sc := bufio.NewScanner(bytes.NewReader(data))
	inHeader := false
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == sep {
			inHeader = !inHeader
			continue
		}
		if inHeader && line != "" {
			headers = append(headers, line)
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}

	const goStdHeader = "Go standard library and runtime"
	gotMods := map[string]bool{}
	hasGoStd := false
	for _, h := range headers {
		if h == goStdHeader {
			hasGoStd = true
			continue
		}
		gotMods[h] = true
	}
	if !hasGoStd {
		t.Fatalf("THIRD_PARTY_NOTICES lacks %q", goStdHeader)
	}

	wantMods := map[string]bool{}
	for _, target := range []struct{ goos, goarch string }{
		{"linux", "amd64"},
		{"darwin", "arm64"},
	} {
		cmd := exec.Command("go", "list", "-deps", "-f", "{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}}{{end}}{{end}}", ".")
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS="+target.goos, "GOARCH="+target.goarch)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("go list (%s/%s): %v\n%s", target.goos, target.goarch, err, out)
		}
		for _, line := range strings.Split(string(out), "\n") {
			if m := strings.TrimSpace(line); m != "" {
				wantMods[m] = true
			}
		}
	}

	var missing, extra []string
	for m := range wantMods {
		if !gotMods[m] {
			missing = append(missing, m)
		}
	}
	for m := range gotMods {
		if !wantMods[m] {
			extra = append(extra, m)
		}
	}
	slices.Sort(missing)
	slices.Sort(extra)
	if len(missing) > 0 || len(extra) > 0 {
		t.Fatalf("THIRD_PARTY_NOTICES out of sync with go list -deps ./cmd/aeat (linux+darwin):\nmissing: %v\nextra:   %v", missing, extra)
	}
}
