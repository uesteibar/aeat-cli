package contract

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/uesteibar/aeat-cli/internal/aeat"
	"github.com/uesteibar/aeat-cli/internal/fakeaeat"
	"github.com/uesteibar/aeat-cli/internal/fakeaeat/testpki"
	"github.com/uesteibar/aeat-cli/internal/soap"
)

// startFake runs the fake with its kit, as pre-production answers, and
// returns the manifest path.
func startFake(t *testing.T, revoked bool) (*fakeaeat.Server, string) {
	t.Helper()
	return startFakeWith(t, revoked, true)
}

func startFakeWith(t *testing.T, revoked, preproduction bool) (*fakeaeat.Server, string) {
	t.Helper()
	kit, err := fakeaeat.NewKit(t.TempDir(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	opts := fakeaeat.Options{PKI: kit.PKI, Preproduction: preproduction}
	if revoked {
		opts.Revoked = kit.Revoked()
	}
	s, err := fakeaeat.Start(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	if err := kit.WriteManifest(s); err != nil {
		t.Fatal(err)
	}
	return s, kit.ManifestPath()
}

func TestRunAgainstTheFakeMakesOnlyReadCalls(t *testing.T) {
	s, manifest := startFake(t, true)
	target, err := FromManifest(manifest, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	results, err := Run(context.Background(), target, Options{Now: time.Now()}, &out)
	if err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if len(results) != len(Checks) {
		t.Fatalf("%d results", len(results))
	}
	for _, r := range results {
		if !r.Pass {
			t.Errorf("%s failed: %s", r.Check.Name, r.Outcome)
		}
	}
	var ops []string
	for _, c := range s.Calls() {
		ops = append(ops, string(c.Operation))
	}
	if got := strings.Join(ops, " "); got != "consulta consulta autorizados consulta autorizados consulta_ext vnif" {
		t.Fatalf("calls: %s", got)
	}
	if strings.Contains(out.String(), "00000001R") || !strings.Contains(out.String(), "•••••001R") {
		t.Fatalf("report shows a full NIF or no masked one:\n%s", out.String())
	}
}

func TestRunFailsWhenTheContractDoesNotHold(t *testing.T) {
	t.Run("revoked certificate accepted", func(t *testing.T) {
		_, manifest := startFake(t, false)
		target, err := FromManifest(manifest, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		results, err := Run(context.Background(), target, Options{Now: time.Now()}, &bytes.Buffer{})
		if err == nil {
			t.Fatal("no error")
		}
		for _, r := range results {
			if r.Pass == r.Check.WantRevoked {
				t.Errorf("%s: pass %v", r.Check.Name, r.Pass)
			}
		}
	})
	t.Run("malformed answers", func(t *testing.T) {
		s, manifest := startFake(t, true)
		s.SetFault(fakeaeat.Fault{Operation: soap.ServiceAutorizados, Kind: fakeaeat.FaultMalformed})
		target, err := FromManifest(manifest, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		results, err := Run(context.Background(), target, Options{Now: time.Now()}, &bytes.Buffer{})
		if err == nil {
			t.Fatal("no error")
		}
		for _, r := range results {
			if want := r.Check.Operation != soap.ServiceAutorizados; r.Pass != want {
				t.Errorf("%s: pass %v, outcome %s", r.Check.Name, r.Pass, r.Outcome)
			}
		}
	})
	t.Run("VNifV2 answers in pre-production", func(t *testing.T) {
		_, manifest := startFakeWith(t, true, false)
		target, err := FromManifest(manifest, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		results, err := Run(context.Background(), target, Options{Now: time.Now()}, &bytes.Buffer{})
		if err == nil {
			t.Fatal("no error")
		}
		for _, r := range results {
			if want := r.Check.Operation != soap.ServiceVNif; r.Pass != want {
				t.Errorf("%s: pass %v, outcome %s", r.Check.Name, r.Pass, r.Outcome)
			}
		}
	})
	t.Run("unknown ConsultaExt error", func(t *testing.T) {
		s, manifest := startFake(t, true)
		s.SetFault(fakeaeat.Fault{Operation: soap.ServiceConsultaExt, Kind: fakeaeat.FaultMalformed})
		target, err := FromManifest(manifest, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		results, err := Run(context.Background(), target, Options{Now: time.Now()}, &bytes.Buffer{})
		if err == nil {
			t.Fatal("no error")
		}
		for _, r := range results {
			if want := r.Check.Operation != soap.ServiceConsultaExt; r.Pass != want {
				t.Errorf("%s: pass %v, outcome %s", r.Check.Name, r.Pass, r.Outcome)
			}
		}
	})
}

// A census name the AEAT does not accept is a documented answer: the
// check passes and says so, so the caller can retry with the right name.
func TestConsultaExtSendsTheCensusName(t *testing.T) {
	for _, tc := range []struct {
		name, censusName, want string
	}{
		{"default census name", "", soap.CodeOK},
		{"given census name", "OTRO NOMBRE", soap.DeclarationsCensusName},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, manifest := startFake(t, true)
			target, err := FromManifest(manifest, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			results, err := Run(context.Background(), target, Options{Now: time.Now(), CensusName: tc.censusName}, &out)
			if err != nil {
				t.Fatalf("%v\n%s", err, out.String())
			}
			for _, r := range results {
				if r.Check.Operation == soap.ServiceConsultaExt && r.Outcome != tc.want {
					t.Fatalf("outcome %q, want %q", r.Outcome, tc.want)
				}
			}
		})
	}
}

func TestConsultaRangeIsAccepted(t *testing.T) {
	for _, day := range []string{"2026-05-31", "2026-03-31", "2026-12-11", "2028-02-29"} {
		now, _ := time.ParseInLocation(time.DateOnly, day, soap.Madrid)
		r := consultaRequest("00000001R", now.Add(12*time.Hour))
		if err := r.Validate(); err != nil {
			t.Errorf("%s: %v", day, err)
		}
		if soap.DateOf(now) != r.To {
			t.Errorf("%s: to %s", day, r.To)
		}
		if r.To.AddDays(-soap.MaxRangeDays) != r.From {
			t.Errorf("%s: from %s, want the longest range", day, r.From)
		}
	}
}

// writeVector writes c as a .p12 into dir and adds its line to the
// password list, as the FNMT archive does.
func writeVector(t *testing.T, dir, name string, c *testpki.Client) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	der, err := c.PKCS12(testpki.LegacyDES, testpki.TestPassword)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), der, 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(filepath.Join(dir, "password.txt"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString("Certificado " + name + "  contraseña: " + testpki.TestPassword + "\n"); err != nil {
		t.Fatal(err)
	}
}

func TestFromVectorsPicksTheFNMTCertificates(t *testing.T) {
	now := time.Now()
	p, err := testpki.New(now)
	if err != nil {
		t.Fatal(err)
	}
	issue := func(nif string, k testpki.KeyType) *testpki.Client {
		c, err := p.Issue(testpki.ClientOptions{NIF: nif, GivenName: "ESPECIMEN", Surname: "PRUEBA", Key: k, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour)})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	root := t.TempDir()
	rsaDir := filepath.Join(root, filepath.FromSlash(rsaVectorDir))
	eccDir := filepath.Join(root, filepath.FromSlash(eccVectorDir))
	other := issue("00000002W", testpki.RSA)
	person := issue("00000001R", testpki.RSA)
	revoked := issue("00000001R", testpki.RSA)
	ecc := issue("00000003A", testpki.ECDSA)
	writeVector(t, rsaDir, rsaActivePrefix+"00000002W.p12", other)
	writeVector(t, rsaDir, rsaActivePrefix+"00000001R.p12", person)
	writeVector(t, rsaDir, rsaRevokedPrefix+"00000001R.p12", revoked)
	writeVector(t, eccDir, "ESPECIMEN_00000004G"+eccRevokedSuffix+".p12", issue("00000004G", testpki.ECDSA))
	writeVector(t, eccDir, "ESPECIMEN_00000003A.p12", ecc)

	target, err := FromVectors(root, now)
	if err != nil {
		t.Fatal(err)
	}
	if target.Environment != aeat.Preproduction {
		t.Fatalf("environment %s", target.Environment)
	}
	for role, want := range map[Role]*testpki.Client{RoleRSA: person, RoleRevoked: revoked, RoleECC: ecc} {
		if got := target.Identities[role]; !got.chain[0].Equal(want.Cert) {
			t.Errorf("%s: picked %s", role, got.MaskedNIF)
		}
	}

	if _, err := FromVectors(t.TempDir(), now); err == nil {
		t.Fatal("an empty vectors directory was accepted")
	}
}

// The FNMT archive from just vectors, when present. Only local files are
// read; nothing is sent.
func TestFromVectorsWithTheFNMTArchive(t *testing.T) {
	dir := filepath.Join("..", "..", ".dev", "vectors")
	if _, err := os.Stat(dir); err != nil {
		t.Skip("no FNMT vectors: run just vectors")
	}
	target, err := FromVectors(dir, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	rsa, revoked, ecc := target.Identities[RoleRSA], target.Identities[RoleRevoked], target.Identities[RoleECC]
	if rsa.nif != revoked.nif || !strings.HasPrefix(rsa.KeyType, "RSA") || !strings.HasPrefix(ecc.KeyType, "ECDSA") {
		t.Fatalf("picked %s %s, %s %s, %s %s", rsa.MaskedNIF, rsa.KeyType, revoked.MaskedNIF, revoked.KeyType, ecc.MaskedNIF, ecc.KeyType)
	}
	t.Logf("FNMT picks: rsa %s %s, revoked %s, ecc %s %s", rsa.MaskedNIF, rsa.KeyType, revoked.MaskedNIF, ecc.MaskedNIF, ecc.KeyType)
}
