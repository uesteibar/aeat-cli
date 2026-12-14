// Command system runs the system scenarios in Docker containers that boot
// systemd as PID 1, with a software TPM. Each scenario gets fresh machines
// and writes a transcript to .verify/system/<time>-<rev>/<scenario>.md. The
// binaries of this checkout are built on the host and copied in. Every
// Docker resource is named aeat-sys-*, and the command removes only those.
// Run it as: just system [scenario...]
package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

const (
	prefix     = "aeat-sys-"
	image      = prefix + "base:latest"
	network    = prefix + "net"
	contextDir = "test/system"
	recordDir  = ".verify/system"
	timeLayout = "20060102T150405Z"
	noRevision = "unknown"
	allNames   = "all"

	exitOK    = 0
	exitFail  = 1
	exitUsage = 2
)

// binaries built on the host for the containers.
type binaries struct {
	dir  string
	aeat string
	hook string // aeat with the aeattesthook tag: pre-production goes to the fake
	fake string
	// aeat with the aeattesthook tag and the versions of two releases, for
	// the update scenarios: it reads its releases from the fake release
	// server.
	older, newer string
}

// Versions of the two releases of the update scenarios.
const (
	olderVersion = "v0.1.0"
	newerVersion = "v0.2.0"
)

// testHookTag sends pre-production calls to the fake that aeat.HookFile names.
const testHookTag = "aeattesthook"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Stdout))
}

func run(ctx context.Context, args []string, out io.Writer) int {
	picked, err := pick(args)
	if err != nil {
		fmt.Fprintln(out, "system:", err)
		return exitUsage
	}
	root, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(out, "system:", err)
		return exitFail
	}
	if !hostMac {
		if _, err := docker(ctx, "version", "--format", "{{.Server.Version}}"); err != nil {
			fmt.Fprintln(out, "system: Docker does not answer:", err)
			return exitFail
		}
	}
	revision := git(root, "rev-parse", "--short", "HEAD")
	if revision == "" {
		revision = noRevision
	}
	if git(root, "status", "--porcelain") != "" {
		revision += "-dirty"
	}
	bins, err := build(ctx, root, revision)
	if err != nil {
		fmt.Fprintln(out, "system: build:", err)
		return exitFail
	}
	defer os.RemoveAll(bins.dir)
	if !hostMac {
		fmt.Fprintln(out, "system: image", image)
		if err := buildImage(ctx, root); err != nil {
			fmt.Fprintln(out, "system: image:", err)
			return exitFail
		}
	}
	dir := filepath.Join(root, recordDir, time.Now().UTC().Format(timeLayout)+"-"+revision)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		fmt.Fprintln(out, "system:", err)
		return exitFail
	}
	var results []outcome
	for i, s := range picked {
		fmt.Fprintf(out, "system: %s: %s\n", s.name, s.title)
		o := play(ctx, s, i+1, bins, dir, revision)
		results = append(results, o)
		fmt.Fprintf(out, "system: %s: %s, %d checks, %d failed, %.0fs\n", s.name, o.verdict(), o.checks, o.failures, o.seconds)
		if ctx.Err() != nil {
			break
		}
	}
	if err := os.WriteFile(filepath.Join(dir, summaryFile), []byte(summary(results, revision)), 0o600); err != nil {
		fmt.Fprintln(out, "system:", err)
		return exitFail
	}
	rel, _ := filepath.Rel(root, dir)
	if slices.ContainsFunc(results, func(o outcome) bool { return !o.passed() }) || len(results) < len(picked) {
		fmt.Fprintf(out, "system: FAILED, transcripts in %s\n", rel)
		return exitFail
	}
	fmt.Fprintf(out, "system: passed, transcripts in %s\n", rel)
	return exitOK
}

// pick returns the scenarios of this system named in args, or all of
// them: the Docker ones on Linux, the macos-* ones on a Mac.
func pick(args []string) ([]scenario, error) {
	all, known := scenarios, slices.Concat(scenarios, demos)
	if hostMac {
		all, known = macScenarios, macScenarios
	}
	if len(args) == 0 || slices.Contains(args, allNames) {
		return all, nil
	}
	var out []scenario
	for _, a := range args {
		i := slices.IndexFunc(known, func(s scenario) bool { return s.name == a })
		if i < 0 {
			var names []string
			for _, s := range known {
				names = append(names, s.name)
			}
			return nil, fmt.Errorf("unknown scenario %q; the scenarios are: %s", a, strings.Join(names, " "))
		}
		out = append(out, known[i])
	}
	return out, nil
}

// build compiles aeat and the fake AEAT: static binaries for the
// containers, with cgo on a Mac, where the keychain needs it.
func build(ctx context.Context, root, revision string) (binaries, error) {
	cgo := "CGO_ENABLED=0"
	if hostMac {
		cgo = "CGO_ENABLED=1"
	}
	dir, err := os.MkdirTemp("", "aeat-sys-bin-")
	if err != nil {
		return binaries{}, err
	}
	b := binaries{dir: dir, aeat: filepath.Join(dir, "aeat"), hook: filepath.Join(dir, "aeat-testhook"), fake: filepath.Join(dir, "aeat-fake"),
		older: filepath.Join(dir, "aeat-"+olderVersion), newer: filepath.Join(dir, "aeat-"+newerVersion)}
	for _, p := range []struct{ out, pkg, ldflags, tags string }{
		{b.aeat, "./cmd/aeat", "-X main.version=" + revision, testHookTag},
		{b.hook, "./cmd/aeat", "-X main.version=" + revision, testHookTag},
		{b.older, "./cmd/aeat", "-X main.version=" + olderVersion, testHookTag},
		{b.newer, "./cmd/aeat", "-X main.version=" + newerVersion, testHookTag},
		{b.fake, "./cmd/aeat-fake", "", ""},
	} {
		cmd := exec.CommandContext(ctx, "go", "build", "-trimpath", "-tags", p.tags, "-ldflags", p.ldflags, "-o", p.out, p.pkg)
		cmd.Dir = root
		cmd.Env = append(os.Environ(), cgo)
		if out, err := cmd.CombinedOutput(); err != nil {
			os.RemoveAll(dir)
			return binaries{}, fmt.Errorf("%s: %v\n%s", p.pkg, err, out)
		}
	}
	return b, nil
}

// buildImage builds the base image. When the build replaces an older one,
// the older one is removed by its ID: it was ours.
func buildImage(ctx context.Context, root string) error {
	old, _ := docker(ctx, "image", "inspect", "--format", "{{.Id}}", image)
	if out, err := docker(ctx, "build", "--quiet", "--tag", image, filepath.Join(root, contextDir)); err != nil {
		return fmt.Errorf("%v\n%s", err, out)
	}
	current, err := docker(ctx, "image", "inspect", "--format", "{{.Id}}", image)
	if err != nil {
		return err
	}
	if old = strings.TrimSpace(old); old != "" && old != strings.TrimSpace(current) {
		_, _ = docker(ctx, "image", "rm", old)
	}
	return nil
}

// docker runs the docker command and returns its combined output.
func docker(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "docker", args...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return out.String(), fmt.Errorf("docker %s: exit %d: %s", args[0], ee.ExitCode(), strings.TrimSpace(out.String()))
	}
	return out.String(), err
}

// git returns the trimmed output of a git command, or "" when it fails.
func git(root string, args ...string) string {
	cmd := exec.Command("git", args...)
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
