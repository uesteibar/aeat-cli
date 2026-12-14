package cli_test

import (
	"flag"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/devinstance"
	"github.com/uesteibar/aeat-cli/internal/setup"
)

var updateJSON = flag.Bool("update-json", false, "rewrite testdata/json from the current output")

// volatile is what changes from one run to the next: the moment the test
// PKI was made, and the temporary folders.
var volatile = []struct {
	re   *regexp.Regexp
	with string
}{
	{regexp.MustCompile(`"(not_before|not_after|valid_from|valid_until|issued|expires)":"[^"]*"`), `"$1":"T"`},
	{regexp.MustCompile(`"days_left_cert":-?\d+`), `"days_left_cert":0`},
}

// realDates are the dates of a broker on the real clock: a pre-production
// broker has no fixed date, and the fake dates its notifications from today.
var realDates = regexp.MustCompile(`\d{4}-\d{2}-\d{2}(T\d{2}:\d{2}:\d{2}[+-]\d{2}:\d{2})?`)

// TestJSONOfEveryVerbStaysTheSame keeps the JSON of each verb on the fake
// byte for byte so that text changes never alter the JSON contract.
func TestJSONOfEveryVerbStaysTheSame(t *testing.T) {
	off := start(t, devinstance.Settings{})
	on := start(t, devinstance.Settings{Comparecer: config.ComparecerOn, Certificates: config.CertificatesRequestOn})
	pre := start(t, devinstance.Settings{Preproduction: true})
	out := t.TempDir()
	cases := []struct {
		name string
		l    *devinstance.Local
		args []string
	}{
		{"status", off, []string{"status"}},
		{"status-preproduction", pre, []string{"status"}},
		{"policy", off, []string{"policy"}},
		{"version", off, []string{"version"}},
		{"list", off, []string{"notifications", "list"}},
		{"list-pending", off, []string{"notifications", "list", "--pending"}},
		{"list-empty", off, []string{"notifications", "list", "--from", "2026-01-01", "--to", "2026-02-01"}},
		{"list-preproduction", pre, []string{"notifications", "list"}},
		{"check", off, []string{"notifications", "check"}},
		{"show", off, []string{"notifications", "show", pendingN}},
		{"show-unknown", off, []string{"notifications", "show", "9999999999999"}},
		{"download-not-opened", off, []string{"notifications", "download", pendingN, "--out", out}},
		{"download", on, []string{"notifications", "download", accessedN, "--out", out}},
		{"comparecer-off", off, []string{"notifications", "comparecer", pendingN, "--out", out}},
		{"comparecer", on, []string{"notifications", "comparecer", pendingN, "--out", out}},
		{"nif-identified", off, []string{"nif", "check", censusNIF, "Prueba Prueba María"}},
		{"nif-not-identified", off, []string{"nif", "check", "00000003A", "ALGUIEN"}},
		{"declarations", off, []string{"declarations", "list", "--year", "2025"}},
		{"declarations-model", off, []string{"declarations", "list", "--model", "100", "--year", "2025"}},
		{"declarations-empty", off, []string{"declarations", "list", "--year", "2024"}},
		{"receipt", off, []string{"declarations", "receipt", "3032026000024", "--out", out}},
		{"receipt-unknown", off, []string{"declarations", "receipt", "9999999999999", "--year", "2026", "--out", out}},
		{"certificates-types", off, []string{"certificates", "types"}},
		{"certificates-off", off, []string{"certificates", "request", "corriente", "--out", out}},
		{"certificates-request", on, []string{"certificates", "request", "irpf", "--year", "2025", "--out", out}},
		{"certificates-download-unknown", on, []string{"certificates", "download", "20269999999", "--out", out}},
		{"unknown-command", off, []string{"notifications", "shwo"}},
		{"bad-flag", off, []string{"notifications", "list", "--pendng"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := callerOf(t, tc.l.Dir.Client()).run(append(tc.args, "--json")...)
			got := strings.ReplaceAll(r.out, out, "OUT")
			got = strings.ReplaceAll(got, `"caller":"`+me(t)+`"`, `"caller":"CALLER"`)
			for _, v := range volatile {
				got = v.re.ReplaceAllString(got, v.with)
			}
			if tc.l == pre {
				got = realDates.ReplaceAllString(got, "DATE")
			}
			sameJSON(t, tc.name, got)
		})
	}
}

// TestJSONOfTheAdminVerbsStaysTheSame does the same for the admin verbs,
// on a machine of files with a broker that answers from memory.
func TestJSONOfTheAdminVerbsStaysTheSame(t *testing.T) {
	cases := []struct {
		name string
		args []string
		root bool
	}{
		{"doctor-not-set-up", []string{"doctor"}, false},
		{"callers-list", []string{"callers", "list"}, true},
		{"config-set", []string{"config", "set", setup.KeyComparecer, config.ComparecerOn}, true},
		{"config-set-unknown", []string{"config", "set", "nope", "on"}, true},
		{"callers-remove-unknown", []string{"callers", "remove", "nobody"}, true},
		{"not-root", []string{"callers", "list"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := newMachine(t)
			m.euid = 1000
			if tc.root {
				st := allUsers()
				st.Remote = []config.RemoteCaller{{Name: agentMachine, Fingerprint: agentKey, Approved: "2026-12-01"}}
				m.installed(st)
				m.euid = 0
			}
			r := m.run(append(tc.args, "--json")...)
			sameJSON(t, tc.name, strings.ReplaceAll(r.out, m.root, "ROOT"))
		})
	}
}

func sameJSON(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", "json", name+".json")
	if *updateJSON {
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
		t.Fatalf("the JSON of %s changed\ngot:\n%s\nwant:\n%s", name, got, want)
	}
}
