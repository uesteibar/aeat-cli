package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/uesteibar/aeat-cli/internal/contract"
	"github.com/uesteibar/aeat-cli/internal/fakeaeat"
	"github.com/uesteibar/aeat-cli/internal/soap"
)

func noEnv(string) string { return "" }

func TestRefusesPreproductionWithoutTheVariable(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"--vectors", t.TempDir()}, noEnv, &stdout, &stderr)
	if code != exitRefused || !strings.Contains(stderr.String(), contract.EnvVar+"="+contract.EnvYes) {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
}

// startPreproductionFake runs the fake as pre-production answers, with the
// revoked certificate of its kit, and returns its manifest path.
func startPreproductionFake(t *testing.T) (*fakeaeat.Server, string) {
	t.Helper()
	kit, err := fakeaeat.NewKit(t.TempDir(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	s, err := fakeaeat.Start(fakeaeat.Options{PKI: kit.PKI, Revoked: kit.Revoked(), Preproduction: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	if err := kit.WriteManifest(s); err != nil {
		t.Fatal(err)
	}
	return s, kit.ManifestPath()
}

func TestRunsAgainstTheFake(t *testing.T) {
	s, manifest := startPreproductionFake(t)

	// The variable is unset: pointing at the fake must not need it.
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"--vectors", t.TempDir(), "--fake-manifest", manifest}, noEnv, &stdout, &stderr)
	if code != exitOK {
		t.Fatalf("exit %d:\n%s\n%s", code, stdout.String(), stderr.String())
	}
	if got := strings.Count(stdout.String(), "PASS "); got != len(contract.Checks) {
		t.Fatalf("%d checks passed:\n%s", got, stdout.String())
	}
	if len(s.Calls()) != len(contract.Checks) {
		t.Fatalf("%d calls", len(s.Calls()))
	}
}

func TestCensusNameFlagReachesConsultaExt(t *testing.T) {
	_, manifest := startPreproductionFake(t)
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"--fake-manifest", manifest, "--census-name", "OTRO NOMBRE"}, noEnv, &stdout, &stderr)
	if code != exitOK || !strings.Contains(stdout.String(), soap.DeclarationsCensusName) {
		t.Fatalf("exit %d:\n%s\n%s", code, stdout.String(), stderr.String())
	}
}

func TestFailingCheckExitsNonZero(t *testing.T) {
	kit, err := fakeaeat.NewKit(t.TempDir(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	s, err := fakeaeat.Start(fakeaeat.Options{PKI: kit.PKI}) // nothing revoked
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := kit.WriteManifest(s); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"--fake-manifest", kit.ManifestPath()}, noEnv, &stdout, &stderr); code != exitFailed {
		t.Fatalf("exit %d:\n%s", code, stdout.String())
	}
}
