package config

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/uesteibar/aeat-cli/internal/aeat"
)

func TestRenderedSettingsParse(t *testing.T) {
	cases := []struct {
		name  string
		s     Settings
		check func(t *testing.T, c *Config)
	}{
		{
			name: "one machine",
			s:    Settings{Environment: string(aeat.Production), Comparecer: ComparecerOff, Local: []string{"agent", "ana"}},
			check: func(t *testing.T, c *Config) {
				if c.Comparecer || c.Callers.LocalAll || len(c.Callers.Local) != 2 || c.Listen.Network != "" {
					t.Fatalf("got %+v", c)
				}
				if c.Listen.Socket != DefaultSocket || c.Listen.AdminSocket != DefaultAdminSocket {
					t.Fatalf("sockets %+v", c.Listen)
				}
			},
		},
		{
			name: "dedicated device in dev",
			s: Settings{
				Environment: string(aeat.Dev),
				Dev:         &DevSettings{Endpoint: "https://127.0.0.1:8443", CA: "/etc/aeat-broker/dev-ca.pem"},
				Comparecer:  ComparecerOn,
				Network:     "100.64.0.1:7443", ServerIdentity: CredentialPrefix + "aeat-broker-tls",
				Remote: []RemoteCaller{{Name: "workstation/agent", Fingerprint: fpA, Approved: "2026-12-01"}},
			},
			check: func(t *testing.T, c *Config) {
				if !c.Comparecer || c.Dev == nil || c.Dev.IdentityFile != "" || c.Dev.CAFile != "/etc/aeat-broker/dev-ca.pem" {
					t.Fatalf("got %+v, dev %+v", c, c.Dev)
				}
				if name, ok := c.Listen.ServerCredential(); !ok || name != "aeat-broker-tls" || c.Listen.Network != "100.64.0.1:7443" {
					t.Fatalf("listen %+v", c.Listen)
				}
				if _, ok := c.RemoteCaller(fpA); !ok {
					t.Fatal("the remote caller is missing")
				}
			},
		},
		{
			name: "credential sealed with the host key only",
			s:    Settings{Environment: string(aeat.Production), Comparecer: ComparecerOff, Local: []string{"agent"}, KeySealed: SealedHost},
			check: func(t *testing.T, c *Config) {
				data, _ := Settings{Environment: string(aeat.Production), Comparecer: ComparecerOff, Local: []string{"agent"}, KeySealed: SealedHost}.Render()
				back, err := ReadSettings(data)
				if err != nil || back.KeySealed != SealedHost || back.KeyStorage != "" {
					t.Fatalf("read back %+v, %v", back, err)
				}
			},
		},
		{
			name: "key in the TPM with a password on each use",
			s:    Settings{Environment: string(aeat.Production), Comparecer: ComparecerOff, Local: []string{"agent"}, KeyStorage: KeyStorageTPM, Approval: ApprovalHuman},
			check: func(t *testing.T, c *Config) {
				if c.Key != (Key{Storage: KeyStorageTPM, Approval: ApprovalHuman}) {
					t.Fatalf("key %+v", c.Key)
				}
				data, _ := Settings{Environment: string(aeat.Production), Comparecer: ComparecerOff, Local: []string{"agent"}, KeyStorage: KeyStorageTPM, Approval: ApprovalHuman}.Render()
				back, err := ReadSettings(data)
				if err != nil || back.KeyStorage != KeyStorageTPM || back.Approval != ApprovalHuman {
					t.Fatalf("read back %+v, %v", back, err)
				}
			},
		},
		{
			name: "trace on in pre-production",
			s:    Settings{Environment: string(aeat.Preproduction), Trace: TraceOn, Comparecer: ComparecerOn, Local: []string{"agent"}},
			check: func(t *testing.T, c *Config) {
				if !c.Trace || c.Environment != aeat.Preproduction {
					t.Fatalf("got %+v", c)
				}
			},
		},
		{
			name: "census name and NIF check policy",
			s: Settings{Environment: string(aeat.Production), Comparecer: ComparecerOff, Local: []string{"agent"},
				CensusName: "ESPAÑOL MARÍA", NIFCheck: NIFCheckOff, NIFChecksPerHour: 3, NIFChecksPerDay: 9},
			check: func(t *testing.T, c *Config) {
				if c.CensusName != "ESPAÑOL MARÍA" || c.NIFCheck != (NIFCheck{PerHour: 3, PerDay: 9}) {
					t.Fatalf("census name %q, nif check %+v", c.CensusName, c.NIFCheck)
				}
			},
		},
		{
			name: "certificates request on",
			s: Settings{Environment: string(aeat.Production), Comparecer: ComparecerOff, Local: []string{"agent"},
				CertificatesRequest: CertificatesRequestOn},
			check: func(t *testing.T, c *Config) {
				if !c.CertificatesRequest {
					t.Fatalf("got %+v", c)
				}
			},
		},
		{
			name: "certificates request off, saved",
			s: Settings{Environment: string(aeat.Production), Comparecer: ComparecerOff, Local: []string{"agent"},
				CertificatesRequest: CertificatesRequestOff},
			check: func(t *testing.T, c *Config) {
				if c.CertificatesRequest {
					t.Fatalf("got %+v", c)
				}
			},
		},
		{
			name: "all users",
			s:    Settings{Environment: string(aeat.Production), Comparecer: ComparecerOff, LocalAll: true},
			check: func(t *testing.T, c *Config) {
				if _, ok := c.LocalCaller(4242); !ok {
					t.Fatal("local_all does not let a user in")
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data, err := tc.s.Render()
			if err != nil {
				t.Fatal(err)
			}
			c, err := Parse(data, users)
			if err != nil {
				t.Fatalf("%v\n%s", err, data)
			}
			tc.check(t, c)
			back, err := ReadSettings(data)
			if err != nil {
				t.Fatal(err)
			}
			if back.CertificatesRequest != tc.s.CertificatesRequest {
				t.Fatalf("certificates request read back as %q, want %q", back.CertificatesRequest, tc.s.CertificatesRequest)
			}
			again, err := back.Render()
			if err != nil || string(again) != string(data) {
				t.Fatalf("a second render differs (%v):\n%s\n---\n%s", err, data, again)
			}
		})
	}
}

func TestEditKeepsWhatItDoesNotChange(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(production), 0o640); err != nil {
		t.Fatal(err)
	}
	err := Edit(path, users, func(s *Settings) error {
		s.Comparecer = ComparecerOn
		s.Local = slices.DeleteFunc(s.Local, func(u string) bool { return u == "ana" })
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	c, err := Load(path, users)
	if err != nil {
		t.Fatal(err)
	}
	if !c.Comparecer || len(c.Callers.Local) != 1 || c.Callers.Local[0].User != "agent" {
		t.Fatalf("got %+v", c)
	}
	if _, ok := c.RemoteCaller(fpA); !ok || c.Listen.Network != "100.64.0.1:7443" || c.Listen.ServerIdentity != "/etc/aeat-broker/server.pem" {
		t.Fatalf("lost a setting: %+v", c)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o640 {
		t.Fatalf("mode = %v, %v", info.Mode(), err)
	}
}

func TestEditRefusesAnInvalidResult(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(production), 0o644); err != nil {
		t.Fatal(err)
	}
	changes := map[string]func(s *Settings){
		"unknown user":    func(s *Settings) { s.Local = append(s.Local, "agnet") },
		"unknown value":   func(s *Settings) { s.Comparecer = "maybe" },
		"injected key":    func(s *Settings) { s.Local = []string{"agent\"]\nlocal_all = true\n#"} },
		"local and all":   func(s *Settings) { s.LocalAll = true },
		"broken identity": func(s *Settings) { s.ServerIdentity = "relative.pem" },
	}
	for name, change := range changes {
		err := Edit(path, users, func(s *Settings) error { change(s); return nil })
		if err == nil {
			t.Errorf("%s: Edit succeeded", name)
		}
	}
	after, _ := os.ReadFile(path)
	if string(after) != production {
		t.Fatalf("a refused change modified the file:\n%s", after)
	}
}
