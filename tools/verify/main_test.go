package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var at = time.Date(2026, 12, 11, 9, 30, 0, 0, time.UTC)

// gitRepo makes a repository with one commit in a temporary directory.
func gitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, args := range [][]string{
		{"init", "-q"},
		{"-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-q", "--allow-empty", "-m", "first"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return dir
}

func readRecord(t *testing.T, dir string) record {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, manifestFile))
	if err != nil {
		t.Fatal(err)
	}
	var r record
	if err := json.Unmarshal(data, &r); err != nil {
		t.Fatal(err)
	}
	return r
}

func sh(name, script string) step {
	return step{Name: name, Args: []string{"sh", "-c", script}}
}

func TestPassingRunWritesTheRecord(t *testing.T) {
	root := gitRepo(t)
	var out bytes.Buffer
	dir, ok, err := verify(context.Background(), config{Root: root, Now: at, Steps: []step{sh("one", "echo first step"), sh("two", "true")}}, &out)
	if err != nil || !ok {
		t.Fatalf("ok %v, err %v\n%s", ok, err, out.String())
	}
	if filepath.Dir(dir) != filepath.Join(root, recordRoot) || !strings.HasPrefix(filepath.Base(dir), "20261211T093000Z-") {
		t.Fatalf("record directory %s", dir)
	}
	r := readRecord(t, dir)
	if len(r.Revision) != 40 || r.Dirty || !strings.HasPrefix(r.GoVersion, "go") || !r.Passed {
		t.Fatalf("record %+v", r)
	}
	if !strings.HasSuffix(dir, "-"+r.Revision[:len(strings.TrimPrefix(filepath.Base(dir), "20261211T093000Z-"))]) {
		t.Fatalf("directory %s does not name revision %s", dir, r.Revision)
	}
	if len(r.Steps) != 2 || r.Steps[0].Command != "sh -c echo first step" || r.Steps[0].ExitCode != 0 {
		t.Fatalf("steps %+v", r.Steps)
	}
	log, err := os.ReadFile(filepath.Join(dir, r.Steps[0].Log))
	if err != nil || !strings.Contains(string(log), "first step") || !strings.Contains(out.String(), "first step") {
		t.Fatalf("log %q, stdout %q, %v", log, out.String(), err)
	}
	summary, err := os.ReadFile(filepath.Join(dir, summaryFile))
	if err != nil || !strings.Contains(string(summary), r.Revision) || !strings.Contains(string(summary), "| one |") {
		t.Fatalf("summary:\n%s\n%v", summary, err)
	}
}

func TestFailingStepFailsTheRunAndTheOthersStillRun(t *testing.T) {
	root := gitRepo(t)
	dir, ok, err := verify(context.Background(), config{Root: root, Now: at, Steps: []step{sh("bad", "exit 3"), sh("after", "true")}}, &bytes.Buffer{})
	if err != nil || ok {
		t.Fatalf("ok %v, err %v", ok, err)
	}
	r := readRecord(t, dir)
	if r.Passed || len(r.Steps) != 2 || r.Steps[0].ExitCode != 3 || r.Steps[1].ExitCode != 0 {
		t.Fatalf("record %+v", r)
	}
	summary, _ := os.ReadFile(filepath.Join(dir, summaryFile))
	if !strings.Contains(string(summary), "FAILED") {
		t.Fatalf("summary:\n%s", summary)
	}
}

func TestUncommittedChangesMarkTheRunDirty(t *testing.T) {
	root := gitRepo(t)
	if err := os.WriteFile(filepath.Join(root, "new.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir, _, err := verify(context.Background(), config{Root: root, Now: at, Steps: []step{sh("one", "true")}}, &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	if r := readRecord(t, dir); !r.Dirty {
		t.Fatalf("record %+v", r)
	}
}

func TestStepWhoseNeedIsMissingIsSkippedAndTheSummarySaysWhy(t *testing.T) {
	root := gitRepo(t)
	ran := filepath.Join(root, "ran")
	s := sh("system", "touch "+ran)
	s.Needs = &need{Args: []string{"sh", "-c", "exit 1"}, Missing: "Docker does not answer"}
	dir, ok, err := verify(context.Background(), config{Root: root, Now: at, Steps: []step{s, sh("after", "true")}}, &bytes.Buffer{})
	if err != nil || !ok {
		t.Fatalf("ok %v, err %v", ok, err)
	}
	if _, err := os.Stat(ran); !os.IsNotExist(err) {
		t.Fatalf("the skipped step ran: %v", err)
	}
	r := readRecord(t, dir)
	if !r.Passed || len(r.Steps) != 2 || !r.Steps[0].Skipped || r.Steps[0].Reason != "Docker does not answer" || r.Steps[1].Skipped {
		t.Fatalf("record %+v", r)
	}
	summary, _ := os.ReadFile(filepath.Join(dir, summaryFile))
	if !strings.Contains(string(summary), "Skipped: system: Docker does not answer") {
		t.Fatalf("summary:\n%s", summary)
	}
}

func TestStepWhoseNeedIsMetRuns(t *testing.T) {
	root := gitRepo(t)
	s := sh("system", "exit 4")
	s.Needs = &need{Args: []string{"true"}, Missing: "Docker does not answer"}
	dir, ok, err := verify(context.Background(), config{Root: root, Now: at, Steps: []step{s}}, &bytes.Buffer{})
	if err != nil || ok {
		t.Fatalf("ok %v, err %v", ok, err)
	}
	if r := readRecord(t, dir); r.Steps[0].Skipped || r.Steps[0].ExitCode != 4 {
		t.Fatalf("record %+v", r)
	}
}

func TestStepThatCannotStartFails(t *testing.T) {
	root := gitRepo(t)
	dir, ok, err := verify(context.Background(), config{Root: root, Now: at, Steps: []step{{Name: "missing", Args: []string{"no-such-command-aeat"}}}}, &bytes.Buffer{})
	if err != nil || ok {
		t.Fatalf("ok %v, err %v", ok, err)
	}
	if r := readRecord(t, dir); r.Steps[0].ExitCode == 0 {
		t.Fatalf("record %+v", r)
	}
}
