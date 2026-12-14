package cli_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/uesteibar/aeat-cli/internal/broker"
	"github.com/uesteibar/aeat-cli/internal/devinstance"
	"github.com/uesteibar/aeat-cli/internal/fakeaeat"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/soap"
)

// receiptFile is the result of declarations receipt with --json.
type receiptFile struct {
	Filing proto.Filing `json:"filing"`
	File   string       `json:"file"`
}

func TestDeclarationsList(t *testing.T) {
	l := start(t, devinstance.Settings{})
	c := callerOf(t, l.Dir.Client())

	r := c.run("declarations", "list", "--model", "100", "--year", "2025", "--lang", "en")
	wantExit(t, r, 0)
	if !strings.HasPrefix(r.out, "2 filings · model 100 · 2025\n") || !strings.Contains(lineWith(r.out, "1002025000022"), "1002025000011") {
		t.Fatalf("list:\n%s", r.out)
	}
	res := decodeResult[proto.DeclarationsResult](t, c.run("declarations", "list", "--model", "303", "--year", "2026", "--period", "2T", "--json").response(t))
	if len(res.Filings) != 1 || res.Filings[0].Receipt != "3032026000024" {
		t.Fatalf("json: %+v", res)
	}
	r = c.run("declarations", "list", "--model", "720", "--year", "2025", "--lang", "es")
	wantExit(t, r, 0)
	if r.out != "Sin declaraciones · modelo 720 · 2025\n" {
		t.Fatalf("empty: %q", r.out)
	}
	wantExit(t, c.run("declarations", "list", "--model", "100"), proto.ExitUsage)
	wantExit(t, c.run("declarations", "list", "--model", "999", "--year", "2025"), proto.ExitUsage)
}

func TestDeclarationsListEveryModel(t *testing.T) {
	l := start(t, devinstance.Settings{})
	c := callerOf(t, l.Dir.Client())

	r := c.run("declarations", "list", "--year", "2025", "--lang", "en")
	wantExit(t, r, 0)
	if !strings.HasPrefix(r.out, "3 filings · 2025\n") || !strings.Contains(lineWith(r.out, "5002025000014"), "111") || !strings.Contains(lineWith(r.out, "1002025000022"), "100") {
		t.Fatalf("list:\n%s", r.out)
	}
	if strings.Index(r.out, "5002025000014") > strings.Index(r.out, "1002025000011") {
		t.Fatalf("not oldest first:\n%s", r.out)
	}
	res := decodeResult[proto.DeclarationsResult](t, c.run("declarations", "list", "--year", "2026", "--period", "0A", "--json").response(t))
	if len(res.Filings) != 1 || res.Filings[0].Model != "036" || res.Model != "" {
		t.Fatalf("json: %+v", res)
	}
	r = c.run("declarations", "list", "--year", "2024", "--lang", "es")
	wantExit(t, r, 0)
	if r.out != "Sin declaraciones · 2024\n" {
		t.Fatalf("empty: %q", r.out)
	}
	wantExit(t, c.run("declarations", "list"), proto.ExitUsage)
}

func TestDeclarationsCensusMismatch(t *testing.T) {
	l := start(t, devinstance.Settings{CensusName: "OTRO NOMBRE"})
	c := callerOf(t, l.Dir.Client())
	r := c.run("declarations", "list", "--model", "100", "--year", "2025", "--lang", "en")
	wantExit(t, r, proto.ExitAEAT)
	if !strings.Contains(r.err, `sudo aeat config set identity.census_name "SURNAMES NAME"`) {
		t.Fatalf("stderr:\n%s", r.err)
	}
}

func TestDeclarationsReceipt(t *testing.T) {
	l := start(t, devinstance.Settings{})
	c := callerOf(t, l.Dir.Client())
	out := t.TempDir()

	r := c.run("declarations", "receipt", "3032026000024", "--out", out, "--lang", "en")
	wantExit(t, r, 0)
	path := filepath.Join(out, "2026-2T-303-3032026000024.pdf")
	pdf, err := os.ReadFile(path)
	if err != nil || !bytes.HasPrefix(pdf, []byte("%PDF")) || !strings.Contains(r.out, path) {
		t.Fatalf("file %s: %v\n%s", path, err, r.out)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", info.Mode())
	}

	// Never over an existing file.
	r = c.run("declarations", "receipt", "3032026000024", "--year", "2026", "--out", out)
	wantExit(t, r, proto.ExitUsage)

	other := t.TempDir()
	// A past year, found without --year.
	res := decodeResult[receiptFile](t, c.run("declarations", "receipt", "1002025000011", "--out", other, "--json").response(t))
	if res.File != filepath.Join(other, "2025-0A-100-1002025000011.pdf") || res.Filing.Receipt != "1002025000011" {
		t.Fatalf("json: %+v", res)
	}
	// The receipt does not start with its model: the file name has the
	// model of the filing.
	res = decodeResult[receiptFile](t, c.run("declarations", "receipt", "5002025000014", "--year", "2025", "--out", other, "--json").response(t))
	if res.File != filepath.Join(other, "2025-4T-111-5002025000014.pdf") {
		t.Fatalf("json: %+v", res)
	}

	r = c.run("declarations", "receipt", "9999999999999", "--year", "2026", "--out", out, "--lang", "en")
	wantExit(t, r, proto.ExitNotFound)
	if !strings.Contains(r.err, "9999999999999") {
		t.Fatalf("not found:\n%s", r.err)
	}
	wantExit(t, c.run("declarations", "receipt", "../x", "--out", out), proto.ExitUsage)
	wantExit(t, c.run("declarations", "receipt", "3032026000024", "--year", "26", "--out", out), proto.ExitUsage)
	// --model and --period are not flags of receipt any more.
	wantExit(t, c.run("declarations", "receipt", "3032026000024", "--model", "303", "--out", out), proto.ExitUsage)
	wantExit(t, c.run("declarations", "receipt", "3032026000024", "--period", "2T", "--out", out), proto.ExitUsage)
	entries, _ := os.ReadDir(out)
	if len(entries) != 1 {
		t.Fatalf("files in the folder: %v", entries)
	}
}

// TestDeclarationsKeepTheCSVSecret runs a list and a receipt with the
// trace on, and looks for every CSV of the scenario in what a person or an
// agent can see: standard output and error, the JSON, the broker log and
// the trace files that trace export copies.
func TestDeclarationsKeepTheCSVSecret(t *testing.T) {
	l := start(t, devinstance.Settings{Trace: true})
	c := callerOf(t, l.Dir.Client())
	var seen strings.Builder
	for _, args := range [][]string{
		{"declarations", "list", "--model", "100", "--year", "2025"},
		{"declarations", "list", "--year", "2025", "--json"},
		{"declarations", "list", "--year", "2026"},
		{"declarations", "receipt", "1002025000022", "--out", t.TempDir()},
		{"declarations", "receipt", "1002025000011", "--year", "2025", "--out", t.TempDir(), "--json"},
		{"declarations", "receipt", "5002025000014", "--out", t.TempDir(), "--json"},
		{"declarations", "receipt", "1002025000099", "--out", t.TempDir(), "--json"},
	} {
		r := c.run(args...)
		seen.WriteString(r.out + r.err)
	}
	for _, p := range []string{l.Dir.BrokerLog(), l.Dir.Audit()} {
		b, _ := os.ReadFile(p)
		seen.Write(b)
	}
	traces, err := os.ReadDir(filepath.Join(l.Dir.State(), broker.TraceDirName))
	if err != nil || len(traces) < 5 {
		t.Fatalf("trace files: %d, %v", len(traces), err)
	}
	for _, e := range traces {
		b, err := os.ReadFile(filepath.Join(l.Dir.State(), broker.TraceDirName, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		seen.Write(b)
	}
	if !strings.Contains(seen.String(), "CSV="+soap.Redacted) {
		t.Fatal("no receipt call in the trace")
	}
	for _, f := range fakeaeat.Default().Filings {
		if strings.Contains(seen.String(), f.CSV) {
			t.Errorf("the CSV of %s is visible", f.Receipt)
		}
	}
}
