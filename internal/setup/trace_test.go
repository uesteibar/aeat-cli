package setup

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/uesteibar/aeat-cli/internal/broker"
	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/i18n"
	"github.com/uesteibar/aeat-cli/internal/proto"
)

func TestSetTrace(t *testing.T) {
	e := installed(t)
	if err := SetTrace(context.Background(), e.deps(), adminOptions(), config.TraceOn); err != nil {
		t.Fatal(err)
	}
	if e.settings().Trace != config.TraceOn || e.b.reloads != 1 {
		t.Fatalf("settings %+v, %d reloads", e.settings(), e.b.reloads)
	}
	screen := e.ui.screen()
	if !strings.Contains(screen, "✓ trace = on.") || !strings.Contains(screen, "! "+TraceDir) {
		t.Fatalf("screen:\n%s", screen)
	}
	if err := SetTrace(context.Background(), e.deps(), adminOptions(), config.TraceOff); err != nil {
		t.Fatal(err)
	}
	c, err := config.Parse(e.read(ConfigPath), e.lookup)
	if err != nil || c.Trace || e.b.reloads != 2 {
		t.Fatalf("trace off: %+v, %v, %d reloads", c, err, e.b.reloads)
	}
	wantError(t, SetTrace(context.Background(), e.deps(), adminOptions(), "maybe"), proto.CodeInvalidArgument)
	if e.b.reloads != 2 {
		t.Fatal("an invalid value reloaded the broker")
	}
}

// traceFile writes a trace file of the broker, at the time in its name.
func (e *env) traceFile(at time.Time, rest, content string) string {
	e.t.Helper()
	name := at.UTC().Format(broker.TraceTimeLayout) + "Z-" + rest + ".txt"
	e.writeFile(filepath.Join(TraceDir, name), content)
	return name
}

func (e *env) writeFile(p, content string) {
	e.t.Helper()
	if err := os.MkdirAll(filepath.Dir(e.path(p)), 0o700); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(e.path(p), []byte(content), 0o600); err != nil {
		e.t.Fatal(err)
	}
}

func TestExportTrace(t *testing.T) {
	e := newEnv(t)
	info, _ := json.Marshal(broker.TraceInfo{Holder: "00000001R", Version: "v9.9.9", Environment: "preproduction"})
	e.writeFile(filepath.Join(TraceDir, broker.TraceInfoFile), string(info))
	since := time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)
	old := e.traceFile(since.Add(-time.Minute), "consulta-00", "old")
	newer := []string{
		e.traceFile(since.Add(time.Minute), "consulta-00", "<consulta/>"),
		e.traceFile(since.Add(2*time.Minute), "acceso-C-00", "<acceso/>"),
	}
	out := filepath.Join(t.TempDir(), "export")

	got, err := ExportTrace(context.Background(), e.deps(), Options{Lang: i18n.ES}, TraceExport{Since: since, Out: out})
	if err != nil {
		t.Fatalf("%v\n%s", err, e.ui.screen())
	}
	if got.Folder != out || got.Files != len(newer) {
		t.Fatalf("result %+v", got)
	}
	entries, err := os.ReadDir(out)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, en := range entries {
		names = append(names, en.Name())
		st, err := os.Stat(filepath.Join(out, en.Name()))
		if err != nil || st.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v, %v", en.Name(), st.Mode(), err)
		}
	}
	if want := append(slices.Clone(newer), TraceReadme); !sameSet(names, want) {
		t.Fatalf("exported %v, want %v (not %s)", names, want, old)
	}
	if st, err := os.Stat(out); err != nil || st.Mode().Perm() != 0o700 {
		t.Fatalf("export folder: %v, %v", st, err)
	}
	if b, _ := os.ReadFile(filepath.Join(out, newer[1])); string(b) != "<acceso/>" {
		t.Fatalf("copy %q", b)
	}
	readme, _ := os.ReadFile(filepath.Join(out, TraceReadme))
	for _, want := range []string{"00000001R", "v9.9.9", "preproduction", "2026-12-11T09:00:00Z"} {
		if !strings.Contains(string(readme), want) {
			t.Errorf("README has no %q:\n%s", want, readme)
		}
	}
	if strings.Contains(e.ui.screen(), "00000001R") {
		t.Fatalf("the full NIF is on the screen:\n%s", e.ui.screen())
	}

	wantError(t, func() error {
		_, err := ExportTrace(context.Background(), e.deps(), Options{Lang: i18n.EN}, TraceExport{Out: out})
		return err
	}(), proto.CodeInvalidArgument)
}

// The trace folder belongs to the broker user and root exports it. What a
// broken broker plants there must not reach the export: a link gives a
// file that only root reads, a pipe holds the export forever.
func TestExportTraceCopiesRegularFilesOnly(t *testing.T) {
	const secretNIF = "99999999R"
	e := newEnv(t)
	at := time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)
	kept := e.traceFile(at, "consulta-00", "<consulta/>")
	outside := t.TempDir()
	plant := func(d time.Duration, rest string, make func(path string) error) {
		t.Helper()
		name := at.Add(d).Format(broker.TraceTimeLayout) + "Z-" + rest + ".txt"
		if err := make(filepath.Join(e.path(TraceDir), name)); err != nil {
			t.Fatal(err)
		}
	}
	secret := filepath.Join(outside, "secret")
	if err := os.WriteFile(secret, []byte("only for root"), 0o600); err != nil {
		t.Fatal(err)
	}
	plant(time.Minute, "acceso-C-00", func(p string) error { return os.Symlink(secret, p) })
	plant(2*time.Minute, "acceso-D-00", func(p string) error { return syscall.Mkfifo(p, 0o600) })
	info, _ := json.Marshal(broker.TraceInfo{Holder: secretNIF})
	if err := os.WriteFile(filepath.Join(outside, "info"), info, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "info"), filepath.Join(e.path(TraceDir), broker.TraceInfoFile)); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "export")

	got, err := ExportTrace(context.Background(), e.deps(), Options{Lang: i18n.EN}, TraceExport{Out: out})
	if err != nil {
		t.Fatalf("%v\n%s", err, e.ui.screen())
	}
	if got.Files != 1 || got.Skipped != 2 {
		t.Fatalf("result %+v, want 1 file and 2 entries left out", got)
	}
	entries, err := os.ReadDir(out)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, en := range entries {
		names = append(names, en.Name())
	}
	if !sameSet(names, []string{kept, TraceReadme}) {
		t.Fatalf("exported %v", names)
	}
	if readme, _ := os.ReadFile(filepath.Join(out, TraceReadme)); strings.Contains(string(readme), secretNIF) {
		t.Fatalf("the README has the content of a link:\n%s", readme)
	}
	if !strings.Contains(e.ui.screen(), "2 entries of the trace folder") {
		t.Fatalf("the screen does not say what was left out:\n%s", e.ui.screen())
	}
}

func TestExportTraceRefusesATraceFolderThatLeavesTheStateFolder(t *testing.T) {
	e := newEnv(t)
	outside := t.TempDir()
	name := time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC).Format(broker.TraceTimeLayout) + "Z-consulta-00.txt"
	if err := os.WriteFile(filepath.Join(outside, name), []byte("only for root"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(e.path(StateDir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, e.path(TraceDir)); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "export")
	_, err := ExportTrace(context.Background(), e.deps(), Options{Lang: i18n.EN}, TraceExport{Out: out})
	wantError(t, err, proto.CodeInternal)
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatalf("the export folder exists: %v", err)
	}
}

func TestExportTraceWithoutATrace(t *testing.T) {
	e := newEnv(t)
	out := filepath.Join(t.TempDir(), "export")
	_, err := ExportTrace(context.Background(), e.deps(), Options{Lang: i18n.EN}, TraceExport{Out: out})
	wantError(t, err, proto.CodeNotFound)
	if !strings.Contains(e.ui.screen(), "sudo aeat config set trace on") {
		t.Fatalf("screen:\n%s", e.ui.screen())
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatalf("the export folder exists: %v", err)
	}
}

func sameSet(a, b []string) bool {
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}

// The broker user writes the trace files and root reads them: a file
// over the limit stops the export instead of filling the memory.
func TestExportTraceRefusesAFileOverTheLimit(t *testing.T) {
	e := newEnv(t)
	name := e.traceFile(time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC), "consulta-00", "")
	if err := os.Truncate(filepath.Join(e.path(TraceDir), name), maxTraceFile+1); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "export")
	if _, err := ExportTrace(context.Background(), e.deps(), Options{Lang: i18n.EN}, TraceExport{Out: out}); !errors.Is(err, errTooLarge) {
		t.Fatalf("export of a file over the limit: %v, want errTooLarge", err)
	}
}

// A Mac keeps the trace in its own folder, and the warning names that one.
func TestSetTraceOnAMacNamesItsFolder(t *testing.T) {
	e := macInstalled(t)
	if err := SetTrace(context.Background(), e.macDeps(), adminOptions(), config.TraceOn); err != nil {
		t.Fatalf("%v\n%s", err, e.ui.screen())
	}
	if screen := e.ui.screen(); !strings.Contains(screen, "! "+MacTraceDir) || strings.Contains(screen, TraceDir) {
		t.Fatalf("screen:\n%s", screen)
	}
}
