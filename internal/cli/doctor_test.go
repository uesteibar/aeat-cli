package cli_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/user"
	"slices"
	"strings"
	"testing"

	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/i18n"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/setup"
	"github.com/uesteibar/aeat-cli/internal/system"
)

// says reports whether a text shows a sentence, whatever its line breaks.
func says(text, sentence string) bool {
	return strings.Contains(strings.Join(strings.Fields(text), " "), strings.Join(strings.Fields(sentence), " "))
}

type doctorResult struct {
	setup.Report
	Failed   int `json:"failed"`
	Warnings int `json:"warnings"`
}

// aeat doctor reports what it found and exits 0: the checks ran.
func TestDoctorOnAMachineWithoutAeat(t *testing.T) {
	m := newMachine(t)
	m.euid = 1000
	r := m.run("doctor")
	wantExit(t, r, proto.ExitOK)
	sec := i18n.EN.Sec()
	if !strings.HasPrefix(r.out, "1 problem · ") {
		t.Fatalf("head:\n%s", r.out)
	}
	for _, want := range []string{sec.NotSetUp, sec.NotSetUpFix} {
		if !says(r.out, want) {
			t.Fatalf("stdout lacks %q:\n%s", want, r.out)
		}
	}

	r = m.run("doctor", "--json")
	wantExit(t, r, proto.ExitOK)
	var got doctorResult
	resp := r.response(t)
	if !resp.OK || json.Unmarshal(resp.Result, &got) != nil {
		t.Fatalf("%+v", resp)
	}
	if got.Role != setup.RoleNone || got.Failed != 1 || got.Checks[0].ID != setup.CheckSetup {
		t.Fatalf("%+v", got)
	}
}

// host is a machine with a recent systemd, an encrypted disk and nobody
// in it. Its TPM answers tpm.
type host struct{ tpm error }

func (host) SystemdVersion(context.Context) (int, error)         { return setup.MinSystemd, nil }
func (h host) TPM(context.Context) error                         { return h.tpm }
func (host) FileSystemOf(string) (system.FileSystem, error)      { return system.FileSystem{}, nil }
func (host) LoginUsers() ([]system.User, error)                  { return nil, nil }
func (host) LookupUser(string) (system.User, bool, error)        { return system.User{}, false, nil }
func (host) Invoker() (*user.User, error)                        { return &user.User{}, nil }
func (host) Groups() ([]system.Group, error)                     { return nil, nil }
func (host) Tailscale(context.Context) (system.Tailscale, error) { return system.Tailscale{}, nil }
func (host) LocalAddresses() ([]string, error)                   { return nil, nil }
func (host) SSHRunning(context.Context) (bool, error)            { return false, nil }
func (host) AuthorizedKeys(string) int                           { return 0 }
func (host) TailscaleSSH(context.Context) (bool, error)          { return false, nil }
func (host) RootEncryption() (system.Encryption, error) {
	return system.Encryption{Known: true, Encrypted: true}, nil
}
func (host) RootRisk(_ context.Context, u system.User) system.RootRisk {
	return system.RootRisk{User: u.Name}
}
func (host) GroupRisk(_ context.Context, u system.User) system.RootRisk {
	return system.RootRisk{User: u.Name}
}

// The output of the TPM tools is English noise of several lines: doctor
// says what failed in one line, and shows the output only when asked.
func TestDoctorSaysTheTPMFailureInOneLine(t *testing.T) {
	const raw = "encrypt with the TPM: systemd-creds: exit status 1: WARNING:tcti:src/tss2-tcti/tcti-device.c:451:Tss2_Tcti_Device_Init() No device found\n" +
		"ERROR:tcti:src/tss2-tcti/tctildr-dl.c:169:tcti_from_file() Could not initialize TCTI file: device\n" +
		"Failed to create TPM2 context"
	m := newMachine(t).installed(allUsers())
	m.host = host{tpm: errors.New(raw)}
	sec := i18n.EN.Sec()

	r := m.run("doctor")
	wantExit(t, r, proto.ExitOK)
	if line := lineWith(r.out, sec.TPMMissing); !strings.HasPrefix(line, "✗ ") || strings.Contains(r.out, "tcti") {
		t.Fatalf("TPM line %q in:\n%s", line, r.out)
	}
	// Only what is wrong, unless --verbose.
	if strings.Contains(r.out, "\n✓ ") {
		t.Fatalf("checks that passed:\n%s", r.out)
	}

	r = m.run("doctor", "--verbose")
	wantExit(t, r, proto.ExitOK)
	if !strings.Contains(r.out, "\n✓ ") {
		t.Fatalf("--verbose without the checks that passed:\n%s", r.out)
	}
	for _, l := range strings.Split(raw, "\n") {
		if !strings.Contains(r.out, l) {
			t.Fatalf("--verbose lacks %q:\n%s", l, r.out)
		}
	}

	r = m.run("doctor", "--json")
	wantExit(t, r, proto.ExitOK)
	var got doctorResult
	if err := json.Unmarshal(r.response(t).Result, &got); err != nil {
		t.Fatal(err)
	}
	for _, c := range got.Checks {
		if c.ID == setup.CheckTPM && (c.Text != sec.TPMMissing || c.Detail != raw) {
			t.Fatalf("TPM check %+v", c)
		}
	}
}

// doctor on a broker of the AEAT test environment warns of it.
func TestDoctorWarnsOfThePreproductionEnvironment(t *testing.T) {
	st := allUsers()
	st.Environment = "preproduction"
	m := newMachine(t).installed(st)
	m.host = host{}
	r := m.run("doctor")
	wantExit(t, r, proto.ExitOK)
	if line := lineWith(r.out, i18n.EN.Preproduction()); !strings.HasPrefix(line, "! ") {
		t.Fatalf("line %q:\n%s", line, r.out)
	}
}

type securityResult struct {
	Sections []struct {
		ID    string   `json:"id"`
		Title string   `json:"title"`
		Text  []string `json:"text"`
		Links []struct {
			Title string `json:"title"`
			URL   string `json:"url"`
		} `json:"links"`
	} `json:"sections"`
	Installation struct {
		Role         setup.Role   `json:"role"`
		Levers       setup.Levers `json:"levers"`
		Comparecer   string       `json:"comparecer"`
		Certificates string       `json:"certificates"`
		Key          string       `json:"key"`
		Approval     string       `json:"approval"`
	} `json:"installation"`
}

func (m *machine) security(t *testing.T, args ...string) securityResult {
	t.Helper()
	r := m.run(append([]string{"security", "--json"}, args...)...)
	wantExit(t, r, proto.ExitOK)
	var got securityResult
	if err := json.Unmarshal(r.response(t).Result, &got); err != nil {
		t.Fatal(err)
	}
	return got
}

func (s securityResult) ids() []string {
	var ids []string
	for _, sec := range s.Sections {
		ids = append(ids, sec.ID)
	}
	return ids
}

func TestSecurityExplainsEverySectionWithItsLinks(t *testing.T) {
	st := allUsers()
	st.KeySealed = config.SealedTPM
	m := newMachine(t).installed(st)
	m.euid = 1000
	got := m.security(t)
	want := []string{i18n.SectionTPM, i18n.SectionTPMHere, i18n.SectionTPMLimits, i18n.SectionAgent,
		i18n.SectionRoot, i18n.SectionComparecer, i18n.SectionCertificates, i18n.SectionRisks, i18n.SectionLevers}
	if strings.Join(got.ids(), " ") != strings.Join(want, " ") {
		t.Fatalf("sections %v", got.ids())
	}
	for _, sec := range got.Sections {
		for _, l := range sec.Links {
			if !strings.HasPrefix(l.URL, "https://") {
				t.Errorf("%s: link %+v", sec.ID, l)
			}
		}
	}
	if got.Installation.Role != setup.RoleHere || got.Installation.Levers.Isolate != setup.LeverOff ||
		got.Installation.Comparecer != config.ComparecerOff || got.Installation.Certificates != config.CertificatesRequestOff ||
		got.Installation.Key != config.KeyStorageCredential {
		t.Fatalf("installation %+v", got.Installation)
	}
	r := m.run("security", "--lang", "en")
	if !says(r.out, i18n.EN.Sec().Certificates) || !says(r.out, "Here certificate requests are off.") ||
		!says(r.out, i18n.EN.Sec().KeyHereExport) {
		t.Fatalf("security:\n%s", r.out)
	}
}

// The text about this machine says what seals the key credential, and
// says so when the install did not record it.
func TestSecuritySaysWhatSealsTheKey(t *testing.T) {
	sec := i18n.EN.Sec()
	for sealed, want := range map[string]string{
		config.SealedTPM:  sec.KeyHereExport,
		config.SealedHost: sec.KeyHereHost,
		"":                sec.KeyHereUnknown,
	} {
		st := allUsers()
		st.KeySealed = sealed
		m := newMachine(t).installed(st)
		m.euid = 1000
		r := m.run("security", "--lang", "en")
		if !says(r.out, want) {
			t.Errorf("sealed %q:\n%s", sealed, r.out)
		}
		if sealed != config.SealedTPM && says(r.out, sec.KeyHereExport) {
			t.Errorf("sealed %q claims the TPM:\n%s", sealed, r.out)
		}
	}
}

// On macOS the keychain takes the place of the TPM: no section speaks of
// a TPM, and root is explained with the group admin.
func TestSecurityOnAMac(t *testing.T) {
	st := allUsers()
	st.KeyStorage = config.KeyStorageKeychain
	m := newMachine(t).installed(st)
	m.euid = 1000
	m.os = setup.OSDarwin
	want := []string{i18n.SectionKeychain, i18n.SectionKeychainLimits, i18n.SectionAgent,
		i18n.SectionRoot, i18n.SectionComparecer, i18n.SectionCertificates, i18n.SectionRisks, i18n.SectionLevers}
	got := m.security(t)
	if strings.Join(got.ids(), " ") != strings.Join(want, " ") || got.Installation.Key != config.KeyStorageKeychain {
		t.Fatalf("sections %v, installation %+v", got.ids(), got.Installation)
	}
	r := m.run("security", "--lang", "en")
	sec := i18n.EN.Sec()
	if !says(r.out, sec.Keychain) || !says(r.out, sec.MacRootAdmin) || says(r.out, sec.TPMHere) {
		t.Fatalf("security:\n%s", r.out)
	}
}

// With a password at each use, security says so for this machine, and
// what --remember leaves open to root.
func TestSecuritySaysAPasswordAtEachUse(t *testing.T) {
	st := allUsers()
	st.KeyStorage, st.Approval = config.KeyStorageTPM, config.ApprovalHuman
	m := newMachine(t).installed(st)
	m.euid = 1000
	if got := m.security(t).Installation; got.Key != config.KeyStorageTPM || got.Approval != config.ApprovalHuman {
		t.Fatalf("installation %+v", got)
	}
	sec := i18n.EN.Sec()
	r := m.run("security", "--lang", "en")
	if !says(r.out, sec.HereEachUse) || !says(r.out, sec.RiskRemember) {
		t.Fatalf("security:\n%s", r.out)
	}
	m = newMachine(t).installed(allUsers())
	m.euid = 1000
	if got := m.security(t).Installation; got.Approval != config.ApprovalAgent {
		t.Fatalf("installation %+v", got)
	}
	if r := m.run("security", "--lang", "en"); !says(r.out, sec.HerePermanent) {
		t.Fatalf("security:\n%s", r.out)
	}
}

// On macOS what security says about this machine speaks of the keychain,
// in either approval mode and in both languages.
func TestSecurityOnAMacNeverSpeaksOfATPM(t *testing.T) {
	for _, lang := range []i18n.Lang{i18n.ES, i18n.EN} {
		for _, approval := range []string{config.ApprovalAgent, config.ApprovalHuman} {
			st := allUsers()
			st.KeyStorage, st.Approval = config.KeyStorageKeychain, approval
			m := newMachine(t).installed(st)
			m.euid = 1000
			m.os = setup.OSDarwin
			sec := lang.Sec()
			want := sec.MacHerePermanent
			if approval == config.ApprovalHuman {
				want = sec.MacHereEachUse
			}
			r := m.run("security", "--lang", string(lang))
			if !says(r.out, want) || strings.Contains(r.out, "TPM") {
				t.Fatalf("%s %s: want %q, got:\n%s", lang, approval, want, r.out)
			}
		}
	}
}

// What security says about this machine stands apart from the text that
// holds for every machine: one blank line before it.
func TestSecuritySetsThisMachineApart(t *testing.T) {
	sec := i18n.EN.Sec()
	m := newMachine(t)
	m.euid = 1000
	lines := strings.Split(m.run("security", "--levers", "--lang", "en").out, "\n")
	if i := slices.Index(lines, sec.RoleNone); i < 1 || lines[i-1] != "" {
		t.Fatalf("%q not apart:\n%s", sec.RoleNone, strings.Join(lines, "\n"))
	}
	m = newMachine(t).installed(allUsers())
	m.euid = 1000
	lines = strings.Split(m.run("security", "--lang", "en").out, "\n")
	here := fmt.Sprintf(sec.ComparecerState, sec.Off)
	if i := slices.Index(lines, here); i < 1 || lines[i-1] != "" {
		t.Fatalf("%q not apart:\n%s", here, strings.Join(lines, "\n"))
	}
}

// --levers (or --palancas) shows the model and how to add the levers this
// installation lacks; --root shows only root and docker.
func TestSecurityParts(t *testing.T) {
	m := newMachine(t).installed(allUsers())
	m.euid = 1000
	for _, flag := range []string{"--levers", "--palancas"} {
		if ids := m.security(t, flag).ids(); len(ids) != 1 || ids[0] != i18n.SectionLevers {
			t.Fatalf("%s: %v", flag, ids)
		}
	}
	if ids := m.security(t, "--root").ids(); len(ids) != 1 || ids[0] != i18n.SectionRoot {
		t.Fatalf("--root: %v", ids)
	}

	sec := i18n.EN.Sec()
	r := m.run("security", "--levers")
	wantExit(t, r, proto.ExitOK)
	for _, want := range []string{sec.Lever1, sec.Lever1Off, sec.Lever1How, sec.Lever2How} {
		if !says(r.out, want) {
			t.Fatalf("stdout lacks %q:\n%s", want, r.out)
		}
	}

	r = newMachine(t).installed(config.Settings{Environment: "production", Comparecer: config.ComparecerOff, Local: []string{"agent"}}).
		run("security", "--levers")
	if says(r.out, sec.Lever1How) || !says(r.out, sec.Lever2How) {
		t.Fatalf("lever 1 is on:\n%s", r.out)
	}
}
