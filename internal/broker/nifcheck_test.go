package broker

import (
	"strings"
	"testing"
	"time"

	"github.com/uesteibar/aeat-cli/internal/nif"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/soap"
)

// NIFs of the census of the default scenario of the fake.
const (
	censusMaria   = "00000002W" // PRUEBA PRUEBA MARIA
	censusHolder  = "00000001R" // APELLIDO APELLIDO NOMBRE
	censusOutside = "00000003A"
)

func (h *harness) vnifCalls() int {
	n := 0
	for _, c := range h.fake.Calls() {
		if c.Operation == soap.ServiceVNif {
			n++
		}
	}
	return n
}

func TestNIFCheckAnswersWithTheMaskedNIF(t *testing.T) {
	h := start(t, setup{})
	cases := []struct {
		nif, name string
		want      proto.NIFCheckResult
	}{
		{censusMaria, "Prueba Prueba Maria", proto.NIFCheckResult{NIF: nif.Mask(censusMaria), Result: proto.NIFIdentified, CensusName: "PRUEBA PRUEBA MARIA"}},
		{censusHolder, "APELLIDO NOMBRE", proto.NIFCheckResult{NIF: nif.Mask(censusHolder), Result: proto.NIFSimilar, CensusName: "APELLIDO APELLIDO NOMBRE"}},
		{censusOutside, "ALGUIEN", proto.NIFCheckResult{NIF: nif.Mask(censusOutside), Result: proto.NIFNotIdentified}},
	}
	for _, c := range cases {
		got := decode[proto.NIFCheckResult](t, h.call(proto.VerbNIFCheck, proto.NIFCheckArgs{NIF: c.nif, Name: c.name}))
		if got != c.want {
			t.Errorf("%s: got %+v, want %+v", nif.Mask(c.nif), got, c.want)
		}
		last := h.lastAudit()
		if last["nif"] != nif.Mask(c.nif) || last["nif_result"] != c.want.Result || last["result"] != auditResultOK {
			t.Errorf("audit: %v", last)
		}
	}
	for _, secret := range []string{censusMaria, censusHolder, censusOutside, "PRUEBA", "APELLIDO", "ALGUIEN"} {
		if strings.Contains(h.audit.String(), secret) || strings.Contains(h.log.String(), secret) {
			t.Errorf("the audit log or the broker log holds %q", secret)
		}
	}
}

func TestNIFCheckRefusesBadInputWithoutACall(t *testing.T) {
	h := start(t, setup{})
	for _, args := range []proto.NIFCheckArgs{
		{NIF: "00000002X", Name: "PRUEBA"}, // wrong control letter
		{NIF: censusMaria, Name: ""},
		{NIF: censusMaria, Name: "<script>"},
		{NIF: censusMaria, Name: strings.Repeat("A", nif.MaxNameLength+1)},
	} {
		wantError(t, h.call(proto.VerbNIFCheck, args), proto.CodeInvalidArgument)
	}
	if n := h.vnifCalls(); n != 0 {
		t.Fatalf("%d calls to the AEAT", n)
	}
}

func TestNIFCheckOffIsNotAllowed(t *testing.T) {
	h := start(t, setup{extra: "[nif_check]\nenabled = \"off\""})
	e := wantError(t, h.call(proto.VerbNIFCheck, proto.NIFCheckArgs{NIF: censusMaria, Name: "PRUEBA"}), proto.CodeNotAllowed)
	if e.Detail != proto.DetailNIFChecks || !strings.Contains(e.Message, "sudo aeat config set nif_check on") {
		t.Fatalf("error: %+v", e)
	}
	policy := decode[proto.PolicyResult](t, h.call(proto.VerbPolicy, nil))
	if policy.NIFCheck != "off" || strings.Contains(strings.Join(policy.Verbs, " "), proto.VerbNIFCheck) {
		t.Fatalf("policy: %+v", policy)
	}
	if h.vnifCalls() != 0 {
		t.Fatal("a call reached the AEAT")
	}
}

func TestNIFCheckLimitsHoldAcrossRestarts(t *testing.T) {
	clock := &testClock{}
	s := setup{
		clock: clock,
		extra: "[nif_check]\nper_hour = 2\nper_day = 3",
		env:   map[string]string{EnvState: shortDir(t)},
	}
	h := start(t, s)
	check := func(h *harness) proto.Response {
		return h.call(proto.VerbNIFCheck, proto.NIFCheckArgs{NIF: censusMaria, Name: "PRUEBA PRUEBA MARIA"})
	}
	decode[proto.NIFCheckResult](t, check(h))
	decode[proto.NIFCheckResult](t, check(h))
	e := wantError(t, check(h), proto.CodeRateLimited)
	retry, err := time.Parse(time.RFC3339, e.RetryAt)
	if e.Detail != proto.DetailNIFChecks || err != nil || e.RetryAfterSeconds < 3500 || retry.Before(clock.now().Add(59*time.Minute)) {
		t.Fatalf("error: %+v", e)
	}
	policy := decode[proto.PolicyResult](t, h.call(proto.VerbPolicy, nil))
	if policy.NIFChecksPerHour != 2 || policy.NIFChecksPerDay != 3 {
		t.Fatalf("policy: %+v", policy)
	}

	clock.advance(time.Hour + time.Second)
	decode[proto.NIFCheckResult](t, check(h))
	wantError(t, check(h), proto.CodeRateLimited) // 3 today

	// A new broker on the same state directory keeps the count.
	again := start(t, s)
	e = wantError(t, check(again), proto.CodeRateLimited)
	if e.RetryAfterSeconds < 20*3600 {
		t.Fatalf("retry after %d s", e.RetryAfterSeconds)
	}
	if n := h.vnifCalls() + again.vnifCalls(); n != 3 {
		t.Fatalf("%d calls to the AEAT", n)
	}
	clock.advance(24 * time.Hour)
	decode[proto.NIFCheckResult](t, check(again))
}

func TestNIFCheckIsNotInPreproduction(t *testing.T) {
	h := start(t, setup{preprod: true})
	wantError(t, h.call(proto.VerbNIFCheck, proto.NIFCheckArgs{NIF: censusMaria, Name: "PRUEBA"}), proto.CodeNotInPreproduction)
	if h.vnifCalls() != 0 {
		t.Fatal("a call reached the AEAT")
	}
}

// Setup checks the holder's own name: the switch and the limits of the
// callers do not apply.
func TestCensusNameChecksTheHolder(t *testing.T) {
	h := start(t, setup{extra: "[nif_check]\nenabled = \"off\"\nper_hour = 1\nper_day = 1"})
	for range 2 {
		got := decode[proto.NIFCheckResult](t, h.callAdmin(proto.VerbAdminCensusName, proto.CensusNameArgs{Name: "Apellido Nombre"}))
		if got.Result != proto.NIFSimilar || got.CensusName != "APELLIDO APELLIDO NOMBRE" || got.NIF != nif.Mask(censusHolder) {
			t.Fatalf("got %+v", got)
		}
	}
	wantError(t, h.call(proto.VerbAdminCensusName, proto.CensusNameArgs{Name: "X"}), proto.CodeInvalidArgument)
}

func TestUnknownResultIsAnUnexpectedResponse(t *testing.T) {
	_, err := soap.ParseVNifResponse(soap.EncodeVNifResponse(censusMaria, "PRUEBA", "QUIZAS"))
	e := aeatError(err, "")
	if e.Code != proto.CodeUnexpected || !strings.Contains(e.Message, "QUIZAS") {
		t.Fatalf("got %+v", e)
	}
}
