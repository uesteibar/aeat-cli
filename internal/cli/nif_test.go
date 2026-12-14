package cli_test

import (
	"strings"
	"testing"

	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/devinstance"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/soap"
)

// A NIF of the census of the fake: PRUEBA PRUEBA MARIA.
const (
	censusNIF    = "00000002W"
	censusMasked = "•••••002W"
)

func vnifCalls(l *devinstance.Local) int {
	n := 0
	for _, c := range l.Fake.Calls() {
		if c.Operation == soap.ServiceVNif {
			n++
		}
	}
	return n
}

func TestNIFCheck(t *testing.T) {
	l := start(t, devinstance.Settings{})
	c := callerOf(t, l.Dir.Client())

	r := c.run("nif", "check", censusNIF, "Prueba Prueba María", "--lang", "en")
	wantExit(t, r, 0)
	if !strings.HasPrefix(r.out, "✓ Identified · "+censusMasked+"\n") || strings.Contains(r.out, censusNIF) {
		t.Fatalf("identified:\n%s", r.out)
	}
	// The match is approximate: the answer says so and shows who the NIF is.
	if !strings.Contains(r.out, "approximately") || !strings.Contains(lineWith(r.out, "In the census"), "PRUEBA PRUEBA MARIA") {
		t.Fatalf("identified wording or census name:\n%s", r.out)
	}
	res0 := decodeResult[proto.NIFCheckResult](t, c.run("nif", "check", censusNIF, "Prueba Prueba María", "--json").response(t))
	if res0.CensusName != "PRUEBA PRUEBA MARIA" {
		t.Fatalf("json census_name: %+v", res0)
	}

	// The name may come as one argument or as several words.
	r = c.run("nif", "check", fullNIF, "APELLIDO", "NOMBRE", "--lang", "es")
	wantExit(t, r, 0)
	if !strings.HasPrefix(r.out, "! Parecido · ") || !strings.Contains(lineWith(r.out, "En el censo"), "APELLIDO APELLIDO NOMBRE") {
		t.Fatalf("similar:\n%s", r.out)
	}

	res := decodeResult[proto.NIFCheckResult](t, c.run("nif", "check", "00000003A", "ALGUIEN", "--json").response(t))
	if res != (proto.NIFCheckResult{NIF: "•••••003A", Result: proto.NIFNotIdentified}) {
		t.Fatalf("json: %+v", res)
	}

	r = c.run("nif", "check", "00000002X", "PRUEBA", "--lang", "en")
	wantExit(t, r, proto.ExitUsage)
	r = c.run("nif", "check", censusNIF)
	wantExit(t, r, proto.ExitUsage)
	if n := vnifCalls(l); n != 4 {
		t.Fatalf("%d calls to VNifV2", n)
	}
}

func TestNIFCheckOffAndSpent(t *testing.T) {
	l := start(t, devinstance.Settings{NIFCheck: config.NIFCheckOff})
	c := callerOf(t, l.Dir.Client())
	r := c.run("nif", "check", censusNIF, "PRUEBA", "--lang", "en")
	wantExit(t, r, proto.ExitDenied)
	if r.err != "✗ The NIF check is off on this broker.\n"+
		"→ sudo aeat config set nif_check on\n" {
		t.Fatalf("off:\n%q", r.err)
	}

	l = start(t, devinstance.Settings{NIFChecksPerHour: 1})
	c = callerOf(t, l.Dir.Client())
	wantExit(t, c.run("nif", "check", censusNIF, "PRUEBA"), 0)
	r = c.run("nif", "check", censusNIF, "PRUEBA", "--lang", "en")
	wantExit(t, r, proto.ExitDenied)
	if !strings.HasPrefix(r.err, "✗ The NIF checks of this broker are spent for now. The next one is possible on ") {
		t.Fatalf("spent:\n%q", r.err)
	}
	e := c.run("nif", "check", censusNIF, "PRUEBA", "--json").response(t).Error
	if e == nil || e.Code != proto.CodeRateLimited || e.Detail != proto.DetailNIFChecks || e.RetryAt == "" {
		t.Fatalf("json error: %+v", e)
	}
}

func TestNIFCheckInPreproduction(t *testing.T) {
	l := start(t, devinstance.Settings{Preproduction: true})
	r := callerOf(t, l.Dir.Client()).run("nif", "check", censusNIF, "PRUEBA", "--lang", "en")
	wantExit(t, r, proto.ExitDenied)
	if r.err != "✗ The AEAT has no such service in pre-production. Nothing was sent.\n" || vnifCalls(l) != 0 {
		t.Fatalf("preproduction:\n%q", r.err)
	}
}
