package cli_test

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/uesteibar/aeat-cli/internal/cli"
	"github.com/uesteibar/aeat-cli/internal/client"
	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/devinstance"
	"github.com/uesteibar/aeat-cli/internal/fakeaeat"
	"github.com/uesteibar/aeat-cli/internal/style"
)

var updateText = flag.Bool("update-text", false, "rewrite testdata/text from the current output")

// The terminal widths the text output is tested at.
const (
	narrow  = 60
	usual   = 82
	wide    = 120
	fakeOut = "OUT"
	// fakeUser stands for the user that runs the tests, in the goldens.
	fakeUser = "dev"
	// textRate keeps the rate limit of the broker out of the way: the
	// goldens run each table at three widths.
	textRate = 1000
)

// textCase is one command of the text goldens.
type textCase struct {
	name  string
	on    bool // comparecer and certificate requests allowed
	args  []string
	table bool // every line fits each width
}

var textCases = []textCase{
	{name: "status", args: []string{"status"}},
	{name: "policy", args: []string{"policy"}},
	{name: "list", args: []string{"notifications", "list"}, table: true},
	{name: "list-en", args: []string{"notifications", "list", "--lang", "en"}, table: true},
	{name: "list-pending", args: []string{"notifications", "list", "--pending"}, table: true},
	{name: "list-empty", args: []string{"notifications", "list", "--from", "2026-01-01", "--to", "2026-02-01"}},
	{name: "check", args: []string{"notifications", "check"}, table: true},
	{name: "show", args: []string{"notifications", "show", pendingN}},
	{name: "show-opened", args: []string{"notifications", "show", accessedN}},
	{name: "show-unknown", args: []string{"notifications", "show", "9999999999999"}},
	{name: "download", on: true, args: []string{"notifications", "download", accessedN, "--out", fakeOut}},
	{name: "download-not-opened", args: []string{"notifications", "download", pendingN, "--out", fakeOut}},
	{name: "download-not-opened-on", on: true, args: []string{"notifications", "download", pendingN, "--out", fakeOut}},
	{name: "comparecer", on: true, args: []string{"notifications", "comparecer", pendingN, "--out", fakeOut}},
	{name: "comparecer-off", args: []string{"notifications", "comparecer", pendingN, "--out", fakeOut}},
	{name: "nif-identified", args: []string{"nif", "check", censusNIF, "Prueba Prueba María"}},
	{name: "nif-not-identified", args: []string{"nif", "check", "00000003A", "ALGUIEN"}},
	{name: "declarations", args: []string{"declarations", "list", "--year", "2025"}, table: true},
	{name: "declarations-model", args: []string{"declarations", "list", "--model", "100", "--year", "2025"}, table: true},
	{name: "declarations-empty", args: []string{"declarations", "list", "--year", "2024"}},
	{name: "receipt", args: []string{"declarations", "receipt", "3032026000024", "--out", fakeOut}},
	{name: "receipt-unknown", args: []string{"declarations", "receipt", "9999999999999", "--year", "2026", "--out", fakeOut}},
	{name: "certificates-types", args: []string{"certificates", "types"}, table: true},
	{name: "certificates-off", args: []string{"certificates", "request", "corriente", "--out", fakeOut}},
	{name: "certificates-request", on: true, args: []string{"certificates", "request", "irpf", "--year", "2025", "--out", fakeOut}},
	{name: "certificates-download-unknown", on: true, args: []string{"certificates", "download", "20269999999", "--out", fakeOut}},
	{name: "unknown-command", args: []string{"notifications", "shwo"}},
	{name: "bad-flag", args: []string{"notifications", "list", "--pendng"}},
}

// textRun runs the CLI for the text goldens: a fixed width, plain unless
// styled.
func textRun(t *testing.T, l *devinstance.Local, out string, width int, styled bool, args []string) string {
	t.Helper()
	for i, a := range args {
		if a == fakeOut {
			args[i] = out
		}
	}
	var stdout, stderr bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), cliTimeout)
	defer cancel()
	vars := map[string]string{client.EnvConfigDir: l.Dir.Client(), "HOME": shortDir(t), "COLUMNS": fmt.Sprint(width), "TERM": "xterm-256color"}
	code := cli.Run(ctx, cli.Env{
		Args: args, Getenv: func(k string) string { return vars[k] },
		Stdout: &stdout, Stderr: &stderr, Version: testVer,
		SystemSocket:  filepath.Join(t.TempDir(), "no-broker.sock"),
		Styled:        func() bool { return styled },
		Now:           func() time.Time { return fakeaeat.Default().Now },
		CanBecomeRoot: func(context.Context, string) bool { return false },
	})
	var b strings.Builder
	shown := strings.ReplaceAll(strings.Join(args, " "), out, fakeOut)
	fmt.Fprintf(&b, "$ aeat %s\n%s%s", shown, stdout.String(), stderr.String())
	if code != 0 {
		fmt.Fprintf(&b, "[exit %d]\n", code)
	}
	text := strings.ReplaceAll(b.String(), out+string(filepath.Separator), fakeOut+string(filepath.Separator))
	text = certDaysLeft.ReplaceAllString(text, "${1}N días)")
	return strings.ReplaceAll(text, me(t), fakeUser)
}

// certDaysLeft is the days left of the certificate: the broker counts them
// on the real clock.
var certDaysLeft = regexp.MustCompile(`(caduca el [^(\n]+\()\d+ días\)`)

// TestTextForPeople keeps the text of each command at 82 columns, plain,
// and checks that the tables fit 60 and 120 columns.
func TestTextForPeople(t *testing.T) {
	kit := textKit(t)
	off := startWith(t, kit, devinstance.Settings{Rate: textRate})
	on := startWith(t, kit, devinstance.Settings{Rate: textRate, Comparecer: config.ComparecerOn, Certificates: config.CertificatesRequestOn})
	for _, tc := range textCases {
		t.Run(tc.name, func(t *testing.T) {
			l := off
			if tc.on {
				l = on
			}
			got := textRun(t, l, t.TempDir(), usual, false, append([]string(nil), tc.args...))
			sameText(t, tc.name+".txt", got)
			if !tc.table {
				return
			}
			for _, width := range []int{narrow, usual, wide} {
				text := textRun(t, l, t.TempDir(), width, false, append([]string(nil), tc.args...))
				for _, line := range strings.Split(text, "\n")[1:] {
					if style.Width(line) > width {
						t.Errorf("%d columns: a line of %d: %q", width, style.Width(line), line)
					}
				}
			}
		})
	}
}

// TestStyledList keeps the list as a terminal gets it, escape codes
// included, and proves that the plain text is the same without them.
func TestStyledList(t *testing.T) {
	l := startWith(t, textKit(t), devinstance.Settings{})
	args := []string{"notifications", "list"}
	styled := textRun(t, l, t.TempDir(), usual, true, append([]string(nil), args...))
	plain := textRun(t, l, t.TempDir(), usual, false, append([]string(nil), args...))
	sameText(t, "list-styled.txt", styled)
	if style.Strip(styled) != plain {
		t.Fatalf("the styled list is not the plain one:\n%s\n%s", style.Strip(styled), plain)
	}
}

// textKit is a test PKI made at the date of the fake, so that the dates of
// the certificate do not move from one day to the next.
func textKit(t *testing.T) *fakeaeat.Kit {
	t.Helper()
	k, err := fakeaeat.NewKit(shortDir(t), fakeaeat.Default().Now)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func sameText(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", "text", name)
	if *updateText {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Fatalf("the text differs from %s; run go test ./internal/cli -run %s -update-text and read the diff\n%s", path, t.Name(), got)
	}
}
