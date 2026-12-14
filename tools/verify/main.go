// Command verify runs the checks of the repository in order: just check, the
// static build, the end-to-end test against the fake AEAT, the scenarios,
// and the system scenarios when Docker answers (the summary says when it
// does not). It records each command, exit code and duration in
// .verify/<time>-<rev>/ and exits non-zero when a step fails. Run it as:
// just verify
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"time"
)

const (
	recordRoot   = ".verify"
	manifestFile = "manifest.json"
	summaryFile  = "summary.md"
	timeLayout   = "20060102T150405Z"
	noRevision   = "unknown"
	exitNoStart  = -1
)

type step struct {
	Name  string
	Args  []string
	Needs *need // nil: the step always runs
}

// need is a command that must succeed for a step to run. When it fails,
// the step is skipped, does not fail the run, and the summary says why.
type need struct {
	Args    []string
	Missing string // why the step was skipped
}

// defaultSteps are the steps of just verify.
var defaultSteps = []step{
	{Name: "check", Args: []string{"just", "check"}},
	{Name: "build", Args: []string{"just", "build"}},
	{Name: "e2e", Args: []string{"go", "test", "-tags", "e2e", "-count=1", "-v", "./test/e2e"}},
	{Name: "scenario", Args: []string{"just", "scenario", "all"}},
	{Name: "system", Args: []string{"just", "system", "all"}, Needs: &need{
		Args:    []string{"docker", "info", "--format", "{{.ServerVersion}}"},
		Missing: "Docker does not answer",
	}},
}

type config struct {
	Root  string
	Now   time.Time
	Steps []step
}

type stepResult struct {
	Name     string  `json:"name"`
	Command  string  `json:"command"`
	ExitCode int     `json:"exit_code"`
	Seconds  float64 `json:"duration_seconds"`
	Log      string  `json:"log"`
	Skipped  bool    `json:"skipped,omitempty"`
	Reason   string  `json:"reason,omitempty"` // why it was skipped
}

type record struct {
	Time      time.Time    `json:"time"`
	Revision  string       `json:"revision"`
	Dirty     bool         `json:"dirty"`
	GoVersion string       `json:"go_version"`
	Passed    bool         `json:"passed"`
	Steps     []stepResult `json:"steps"`
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	root, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	dir, ok, err := verify(ctx, config{Root: root, Now: time.Now(), Steps: defaultSteps}, os.Stdout)
	if err != nil {
		fmt.Fprintln(os.Stderr, "verify:", err)
		os.Exit(1)
	}
	rel, _ := filepath.Rel(root, dir)
	if !ok {
		fmt.Printf("verify: FAILED, record in %s\n", rel)
		os.Exit(1)
	}
	fmt.Printf("verify: passed, record in %s\n", rel)
}

// verify runs every step, even after one fails, and writes the record. ok
// reports whether all steps passed. err is set only when the record could
// not be written.
func verify(ctx context.Context, c config, out io.Writer) (dir string, ok bool, err error) {
	r := record{
		Time:      c.Now.UTC(),
		Revision:  git(c.Root, "rev-parse", "HEAD"),
		GoVersion: goVersion(c.Root),
		Passed:    true,
	}
	r.Dirty = git(c.Root, "status", "--porcelain") != ""
	if r.Revision == "" {
		r.Revision = noRevision
	}
	short := git(c.Root, "rev-parse", "--short", "HEAD")
	if short == "" {
		short = noRevision
	}
	dir = filepath.Join(c.Root, recordRoot, r.Time.Format(timeLayout)+"-"+short)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", false, err
	}

	for _, s := range c.Steps {
		res, err := runStep(ctx, c.Root, dir, s, out)
		if err != nil {
			return dir, false, err
		}
		r.Steps = append(r.Steps, res)
		if res.ExitCode != 0 {
			r.Passed = false
		}
	}

	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return dir, false, err
	}
	if err := os.WriteFile(filepath.Join(dir, manifestFile), append(data, '\n'), 0o600); err != nil {
		return dir, false, err
	}
	if err := os.WriteFile(filepath.Join(dir, summaryFile), []byte(summary(r)), 0o600); err != nil {
		return dir, false, err
	}
	return dir, r.Passed, nil
}

// runStep runs one step from root. Its output goes to out and to
// <name>.log in the record directory.
func runStep(ctx context.Context, root, dir string, s step, out io.Writer) (stepResult, error) {
	res := stepResult{Name: s.Name, Command: strings.Join(s.Args, " "), Log: s.Name + ".log"}
	log, err := os.OpenFile(filepath.Join(dir, res.Log), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return res, err
	}
	defer log.Close()
	w := io.MultiWriter(out, log)

	if s.Needs != nil {
		cmd := exec.CommandContext(ctx, s.Needs.Args[0], s.Needs.Args[1:]...)
		cmd.Dir = root
		if needOut, err := cmd.CombinedOutput(); err != nil {
			res.Skipped, res.Reason = true, s.Needs.Missing
			fmt.Fprintf(w, "verify: %s: skipped: %s (%s: %v)\n%s", s.Name, res.Reason, strings.Join(s.Needs.Args, " "), err, needOut)
			return res, nil
		}
	}

	fmt.Fprintf(out, "verify: %s: %s\n", s.Name, res.Command)
	start := time.Now()
	cmd := exec.CommandContext(ctx, s.Args[0], s.Args[1:]...)
	cmd.Dir, cmd.Stdout, cmd.Stderr = root, w, w
	runErr := cmd.Run()
	res.Seconds = time.Since(start).Round(time.Millisecond).Seconds()

	var exit *exec.ExitError
	switch {
	case runErr == nil:
	case errors.As(runErr, &exit):
		res.ExitCode = exit.ExitCode()
	default:
		res.ExitCode = exitNoStart
		fmt.Fprintf(w, "verify: %s did not start: %v\n", s.Name, runErr)
	}
	fmt.Fprintf(out, "verify: %s: exit %d in %.1fs\n", s.Name, res.ExitCode, res.Seconds)
	return res, nil
}

func summary(r record) string {
	var b strings.Builder
	result := "passed"
	if !r.Passed {
		result = "FAILED"
	}
	fmt.Fprintf(&b, "# Verification %s\n\n", r.Time.Format(time.RFC3339))
	fmt.Fprintf(&b, "- Result: %s\n- Revision: %s\n- Dirty: %t\n- Go: %s\n", result, r.Revision, r.Dirty, r.GoVersion)
	for _, s := range r.Steps {
		if s.Skipped {
			fmt.Fprintf(&b, "- Skipped: %s: %s\n", s.Name, s.Reason)
		}
	}
	b.WriteString("\n| Step | Command | Exit | Seconds | Log |\n| --- | --- | --- | --- | --- |\n")
	for _, s := range r.Steps {
		exit := fmt.Sprint(s.ExitCode)
		if s.Skipped {
			exit = "skipped"
		}
		fmt.Fprintf(&b, "| %s | `%s` | %s | %.1f | %s |\n", s.Name, s.Command, exit, s.Seconds, s.Log)
	}
	return b.String()
}

// git returns the trimmed output of a git command, or "" when it fails.
func git(root string, args ...string) string {
	cmd := exec.Command("git", args...)
	cmd.Dir = root
	var out bytes.Buffer
	cmd.Stdout = &out
	if cmd.Run() != nil {
		return ""
	}
	return strings.TrimSpace(out.String())
}

// goVersion is the version of the go command that the steps run.
func goVersion(root string) string {
	cmd := exec.Command("go", "env", "GOVERSION")
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		return noRevision
	}
	return strings.TrimSpace(string(out))
}
