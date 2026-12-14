package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/uesteibar/aeat-cli/internal/aeat"
)

var (
	fpA = "SHA256:3f9a" + strings.Repeat("0", 56) + "e21c"
	fpB = "SHA256:ab" + strings.Repeat("0", 61) + "1"
)

var errNoUser = errors.New("unknown user")

// users is a fixed user database for the tests.
func users(name string) (uint32, error) {
	switch name {
	case "ana":
		return 1001, nil
	case "agent":
		return 1002, nil
	}
	return 0, errNoUser
}

var production = `
environment = "production"

[notifications]
comparecer = "off"

[callers]
local = ["ana", "agent"]

[[callers.remote]]
name = "workstation/agent"
fingerprint = "` + fpA + `"
approved = "2026-12-01"

[listen]
network = "100.64.0.1:7443"
server_identity = "/etc/aeat-broker/server.pem"
`

const dev = `
environment = "dev"

[dev]
endpoint = "https://127.0.0.1:8443"
ca = "/tmp/fake/ca.pem"
identity_file = "/tmp/fake/identity.pem"
now = 2026-12-01T10:00:00+01:00
aeat_timeout = "2s"

[notifications]
comparecer = "on"

[callers]
local_all = true

[listen]
socket = "/tmp/i/broker.sock"
admin_socket = "/tmp/i/admin.sock"

[limits]
requests_per_minute = 5
`

func TestParseProduction(t *testing.T) {
	c, err := Parse([]byte(production), users)
	if err != nil {
		t.Fatal(err)
	}
	if c.Environment != aeat.Production || c.Dev != nil || c.Comparecer || c.Trace {
		t.Fatalf("got %+v", c)
	}
	if name, ok := c.LocalCaller(1002); !ok || name != "agent" {
		t.Fatalf("LocalCaller(1002) = %q, %v", name, ok)
	}
	if _, ok := c.LocalCaller(1003); ok {
		t.Fatal("a user that is not in the list is a caller")
	}
	if rc, ok := c.RemoteCaller(strings.ToUpper(fpA[7:])); ok {
		t.Fatalf("a fingerprint without its prefix matched %+v", rc)
	}
	if rc, ok := c.RemoteCaller(fpA); !ok || rc.Name != "workstation/agent" || rc.Approved != "2026-12-01" {
		t.Fatalf("RemoteCaller = %+v, %v", rc, ok)
	}
	want := Listen{Socket: DefaultSocket, AdminSocket: DefaultAdminSocket, Network: "100.64.0.1:7443", ServerIdentity: "/etc/aeat-broker/server.pem"}
	if c.Listen != want {
		t.Fatalf("listen = %+v", c.Listen)
	}
	if c.RequestsPerMinute != DefaultRequestsPerMinute {
		t.Fatalf("requests per minute = %d", c.RequestsPerMinute)
	}
	// An install from before the census name and the NIF check.
	if c.CensusName != "" || c.NIFCheck != (NIFCheck{Enabled: true, PerHour: DefaultNIFChecksPerHour, PerDay: DefaultNIFChecksPerDay}) {
		t.Fatalf("census name %q, nif check %+v", c.CensusName, c.NIFCheck)
	}
}

func TestParseCensusNameAndNIFCheck(t *testing.T) {
	c, err := Parse([]byte(production+`
[identity]
census_name = "Español Español María"

[nif_check]
enabled = "off"
per_hour = 5
per_day = 7
`), users)
	if err != nil {
		t.Fatal(err)
	}
	if c.CensusName != "ESPAÑOL ESPAÑOL MARÍA" {
		t.Fatalf("census name %q", c.CensusName)
	}
	if c.NIFCheck != (NIFCheck{Enabled: false, PerHour: 5, PerDay: 7}) {
		t.Fatalf("nif check %+v", c.NIFCheck)
	}
}

func TestParseCertificatesRequest(t *testing.T) {
	cases := []struct {
		name  string
		extra string
		want  bool
	}{
		{"absent", "", false},
		{"off", "\n[certificates]\nrequest = \"off\"\n", false},
		{"on", "\n[certificates]\nrequest = \"on\"\n", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := Parse([]byte(production+c.extra), users)
			if err != nil {
				t.Fatal(err)
			}
			if got.CertificatesRequest != c.want {
				t.Fatalf("certificates request = %v, want %v", got.CertificatesRequest, c.want)
			}
		})
	}
}

func TestParseKey(t *testing.T) {
	cases := []struct {
		name  string
		base  string
		extra string
		want  Key
	}{
		{"absent", production, "", Key{Storage: KeyStorageCredential, Approval: ApprovalAgent}},
		{"tpm", production, "\n[key]\nstorage = \"tpm\"\n", Key{Storage: KeyStorageTPM, Approval: ApprovalAgent}},
		{"tpm human", production, "\n[key]\nstorage = \"tpm\"\napproval = \"human\"\n", Key{Storage: KeyStorageTPM, Approval: ApprovalHuman}},
		{"keychain", production, "\n[key]\nstorage = \"keychain\"\n", Key{Storage: KeyStorageKeychain, Approval: ApprovalAgent}},
		{"keychain human", production, "\n[key]\nstorage = \"keychain\"\napproval = \"human\"\n", Key{Storage: KeyStorageKeychain, Approval: ApprovalHuman}},
		{"dev auth file", dev, "\n[key]\nstorage = \"tpm\"\nauth_file = \"/tmp/fake/auth\"\n",
			Key{Storage: KeyStorageTPM, Approval: ApprovalAgent, AuthFile: "/tmp/fake/auth"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := Parse([]byte(c.base+c.extra), users)
			if err != nil {
				t.Fatal(err)
			}
			if got.Key != c.want {
				t.Fatalf("key = %+v, want %+v", got.Key, c.want)
			}
		})
	}
	refused := []struct{ name, toml, want string }{
		{"unknown storage", production + "\n[key]\nstorage = \"disk\"\n", "key.storage"},
		{"unknown approval", production + "\n[key]\nstorage = \"tpm\"\napproval = \"maybe\"\n", "key.approval"},
		{"unknown seal", production + "\n[key]\nsealed = \"disk\"\n", "key.sealed"},
		{"human without the TPM", production + "\n[key]\napproval = \"human\"\n", "key.approval"},
		{"auth file outside dev", production + "\n[key]\nstorage = \"tpm\"\nauth_file = \"/tmp/a\"\n", "key.auth_file"},
		{"auth file with human approval", dev + "\n[key]\nstorage = \"tpm\"\napproval = \"human\"\nauth_file = \"/tmp/a\"\n", "key.auth_file"},
		{"relative auth file", dev + "\n[key]\nstorage = \"tpm\"\nauth_file = \"a\"\n", "key.auth_file"},
		{"auth file with the keychain", dev + "\n[key]\nstorage = \"keychain\"\nauth_file = \"/tmp/a\"\n", "key.auth_file"},
	}
	for _, c := range refused {
		t.Run(c.name, func(t *testing.T) {
			_, err := Parse([]byte(c.toml), users)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("error %v does not name %q", err, c.want)
			}
		})
	}
}

func TestParseDev(t *testing.T) {
	c, err := Parse([]byte(dev), users)
	if err != nil {
		t.Fatal(err)
	}
	if c.Environment != aeat.Dev || !c.Comparecer || c.RequestsPerMinute != 5 {
		t.Fatalf("got %+v", c)
	}
	wantNow := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	if c.Dev == nil || c.Dev.Endpoint != "https://127.0.0.1:8443" || !c.Dev.Now.Equal(wantNow) || c.Dev.AEATTimeout != 2*time.Second {
		t.Fatalf("dev = %+v", c.Dev)
	}
	if name, ok := c.LocalCaller(4242); !ok || name != "" {
		t.Fatalf("local_all: LocalCaller = %q, %v", name, ok)
	}
}

func TestParseRefusesInvalidConfigurations(t *testing.T) {
	replace := func(base, old, new string) string {
		if !strings.Contains(base, old) {
			t.Fatalf("test setup: %q not in the base configuration", old)
		}
		return strings.Replace(base, old, new, 1)
	}
	cases := []struct {
		name string
		toml string
		want string
	}{
		{"unknown key", production + "\n[limits]\nburst = 3\n", "limits.burst"},
		{"unknown table", production + "\n[extra]\nx = 1\n", "extra"},
		{"no environment", replace(production, `environment = "production"`, ""), "environment"},
		{"unknown environment", replace(production, `"production"`, `"staging"`), "environment"},
		{"dev table outside dev", production + "\n[dev]\nendpoint = \"https://127.0.0.1:1\"\n", "[dev]"},
		{"dev without its table", replace(dev, "[dev]", "[devx]"), "devx"},
		{"dev endpoint not loopback", replace(dev, "127.0.0.1", "www1.agenciatributaria.gob.es"), "loopback"},
		{"dev endpoint on plain HTTP", replace(dev, "https://", "http://"), "endpoint"},
		{"dev without CA", replace(dev, `ca = "/tmp/fake/ca.pem"`, ""), "ca"},
		{"relative identity", replace(dev, `"/tmp/fake/identity.pem"`, `"identity.pem"`), "identity_file"},
		{"relative path", replace(dev, `"/tmp/fake/ca.pem"`, `"ca.pem"`), "absolute"},
		{"bad timeout", replace(dev, `"2s"`, `"soon"`), "aeat_timeout"},
		{"negative timeout", replace(dev, `"2s"`, `"-2s"`), "aeat_timeout"},
		{"no comparecer", replace(production, `comparecer = "off"`, ""), "comparecer"},
		{"comparecer not on or off", replace(production, `"off"`, `"yes"`), "comparecer"},
		{"comparecer as a boolean", replace(production, `"off"`, `false`), "comparecer"},
		{"trace not on or off", replace(production, `environment = "production"`, "environment = \"production\"\ntrace = \"yes\""), "trace"},
		{"local and local_all", replace(production, `local = ["ana", "agent"]`, "local = [\"ana\"]\nlocal_all = true"), "local_all"},
		{"unknown local user", replace(production, `"agent"]`, `"nadie"]`), "nadie"},
		{"repeated local user", replace(production, `"agent"]`, `"ana"]`), "ana"},
		{"remote without name", replace(production, `name = "workstation/agent"`, ""), "name"},
		{"remote name with spaces", replace(production, `"workstation/agent"`, `"work station"`), "name"},
		{"bad fingerprint", replace(production, fpA, "SHA256:12"), "fingerprint"},
		{"fingerprint without prefix", replace(production, fpA, fpA[7:]), "fingerprint"},
		{"bad approval date", replace(production, `"2026-12-01"`, `"01-12-2026"`), "approved"},
		{"repeated fingerprint", production + "\n[[callers.remote]]\nname = \"other\"\nfingerprint = \"" + strings.ToLower(fpA) + "\"\napproved = \"2026-12-02\"\n", "fingerprint"},
		{"repeated name", production + "\n[[callers.remote]]\nname = \"workstation/agent\"\nfingerprint = \"" + fpB + "\"\napproved = \"2026-12-02\"\n", "name"},
		{"network without port", replace(production, "100.64.0.1:7443", "100.64.0.1"), "network"},
		{"network port zero", replace(production, ":7443", ":0"), "network"},
		{"network without server identity", replace(production, `server_identity = "/etc/aeat-broker/server.pem"`, ""), "server_identity"},
		{"credential without name", replace(production, `"/etc/aeat-broker/server.pem"`, `"credential:"`), "server_identity"},
		{"credential outside its directory", replace(production, `"/etc/aeat-broker/server.pem"`, `"credential:../aeat-cert"`), "server_identity"},
		{"credential with a path", replace(production, `"/etc/aeat-broker/server.pem"`, `"credential:a/b"`), "server_identity"},
		{"rate zero", replace(dev, "requests_per_minute = 5", "requests_per_minute = 0"), "requests_per_minute"},
		{"census name with markup", production + "\n[identity]\ncensus_name = \"ANA <B>\"\n", "census_name"},
		{"empty census name", production + "\n[identity]\ncensus_name = \" \"\n", "census_name"},
		{"nif check not on or off", production + "\n[nif_check]\nenabled = \"yes\"\n", "nif_check.enabled"},
		{"nif checks per hour zero", production + "\n[nif_check]\nper_hour = 0\n", "nif_check.per_hour"},
		{"more nif checks an hour than a day", production + "\n[nif_check]\nper_hour = 50\nper_day = 40\n", "nif_check.per_day"},
		{"certificates request not on or off", production + "\n[certificates]\nrequest = \"yes\"\n", "certificates.request"},
		{"not TOML", "environment = ", "toml"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Parse([]byte(c.toml), users)
			if err == nil {
				t.Fatal("accepted")
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Fatalf("error %q does not name %q", err, c.want)
			}
		})
	}
}

// Without identity_file, a dev broker uses the systemd credential, as in
// production: the system tests run it that way.
func TestDevIdentityFileIsOptional(t *testing.T) {
	c, err := Parse([]byte(strings.Replace(dev, `identity_file = "/tmp/fake/identity.pem"`, "", 1)), users)
	if err != nil {
		t.Fatal(err)
	}
	if c.Dev == nil || c.Dev.IdentityFile != "" {
		t.Fatalf("dev = %+v", c.Dev)
	}
}

func TestServerIdentityCanNameACredential(t *testing.T) {
	c, err := Parse([]byte(strings.Replace(production, `"/etc/aeat-broker/server.pem"`, `"credential:aeat-broker-tls"`, 1)), users)
	if err != nil {
		t.Fatal(err)
	}
	if name, ok := c.Listen.ServerCredential(); !ok || name != "aeat-broker-tls" {
		t.Fatalf("ServerCredential = %q, %v", name, ok)
	}
	c, err = Parse([]byte(production), users)
	if err != nil {
		t.Fatal(err)
	}
	if name, ok := c.Listen.ServerCredential(); ok {
		t.Fatalf("a file path names the credential %q", name)
	}
}

func TestLoadReadsTheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(dev), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path, users)
	if err != nil || c.Environment != aeat.Dev {
		t.Fatalf("Load = %+v, %v", c, err)
	}
	if _, err := Load(filepath.Join(t.TempDir(), "none.toml"), users); err == nil {
		t.Fatal("a missing file loaded")
	}
}

func TestAddRemoteCaller(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(production), 0o640); err != nil {
		t.Fatal(err)
	}
	add := RemoteCaller{Name: "laptop/bob", Fingerprint: fpB, Approved: "2026-12-11"}
	if err := AddRemoteCaller(path, add, users); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path, users)
	if err != nil {
		t.Fatal(err)
	}
	if rc, ok := c.RemoteCaller(fpB); !ok || rc != add {
		t.Fatalf("RemoteCaller = %+v, %v", rc, ok)
	}
	if _, ok := c.RemoteCaller(fpA); !ok {
		t.Fatal("the existing caller is gone")
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o640 {
		t.Fatalf("mode = %v, %v", info.Mode(), err)
	}

	before, _ := os.ReadFile(path)
	refused := []RemoteCaller{
		{Name: "again", Fingerprint: fpB, Approved: "2026-12-11"},
		{Name: "laptop/bob", Fingerprint: "SHA256:" + strings.Repeat("cd", 32), Approved: "2026-12-11"},
		{Name: "x\"\nenvironment = \"dev", Fingerprint: "SHA256:" + strings.Repeat("ef", 32), Approved: "2026-12-11"},
		{Name: "ok", Fingerprint: "SHA256:zz", Approved: "2026-12-11"},
	}
	for _, rc := range refused {
		if err := AddRemoteCaller(path, rc, users); err == nil {
			t.Fatalf("AddRemoteCaller(%+v) succeeded", rc)
		}
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Fatal("a refused change modified the file")
	}
}
