package broker

import (
	"bytes"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/uesteibar/aeat-cli/internal/fakeaeat"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/soap"
)

// The holder's name in the census of the default scenario. The name of
// the kit certificate is shorter, "APELLIDO NOMBRE".
const holderCensusName = `
[identity]
census_name = "APELLIDO APELLIDO NOMBRE"`

func (h *harness) callsOf(op soap.Service) int {
	n := 0
	for _, c := range h.fake.Calls() {
		if c.Operation == op {
			n++
		}
	}
	return n
}

// queries are the ConsultaExt requests the fake got, as "MODEL YEAR".
func (h *harness) queries() []string {
	var out []string
	for _, c := range h.fake.Calls() {
		if c.Operation == soap.ServiceConsultaExt {
			out = append(out, c.Identifier)
		}
	}
	return out
}

func receipts(filings []proto.Filing) []string {
	out := make([]string, len(filings))
	for i, f := range filings {
		out[i] = f.Receipt
	}
	return out
}

// scenarioCSVs are the CSVs of the default scenario: secrets that must
// never leave the broker.
func scenarioCSVs(t *testing.T) []string {
	t.Helper()
	var out []string
	for _, f := range fakeaeat.Default().Filings {
		out = append(out, f.CSV)
	}
	if len(out) == 0 {
		t.Fatal("the default scenario has no filings")
	}
	return out
}

func TestDeclarationsListGivesTheFilingsWithoutCSV(t *testing.T) {
	h := start(t, setup{extra: holderCensusName})
	r := h.call(proto.VerbDeclarationsList, proto.DeclarationsArgs{Model: "100", Year: "2025"})
	got := decode[proto.DeclarationsResult](t, r)
	if len(got.Filings) != 2 || got.Model != "100" || got.Year != "2025" {
		t.Fatalf("result: %+v", got)
	}
	first, second := got.Filings[0], got.Filings[1]
	if first.FiledAt >= second.FiledAt || second.PreviousReceipt != first.Receipt || first.FileNumber == "" || first.Period != "0A" {
		t.Fatalf("filings: %+v", got.Filings)
	}
	for _, csv := range scenarioCSVs(t) {
		if bytes.Contains(r.Result, []byte(csv)) || strings.Contains(h.audit.String(), csv) || strings.Contains(h.log.String(), csv) {
			t.Fatalf("a CSV left the broker")
		}
	}
	if last := h.lastAudit(); last["model"] != "100" || last["year"] != "2025" || last["result"] != auditResultOK {
		t.Fatalf("audit: %v", last)
	}

	empty := decode[proto.DeclarationsResult](t, h.call(proto.VerbDeclarationsList, proto.DeclarationsArgs{Model: "720", Year: "2025"}))
	if empty.Filings == nil || len(empty.Filings) != 0 {
		t.Fatalf("no filing: %+v", empty)
	}
	one := decode[proto.DeclarationsResult](t, h.call(proto.VerbDeclarationsList, proto.DeclarationsArgs{Model: "303", Year: "2026", Period: "3T"}))
	if len(one.Filings) != 1 || one.Period != "3T" {
		t.Fatalf("one period: %+v", one)
	}
}

func TestDeclarationsListWithoutModelAsksEveryModel(t *testing.T) {
	h := start(t, setup{extra: holderCensusName})
	r := h.call(proto.VerbDeclarationsList, proto.DeclarationsArgs{Year: "2025"})
	got := decode[proto.DeclarationsResult](t, r)
	// 111 (filed in January 2026) before the two filings of model 100.
	if want := []string{"5002025000014", "1002025000011", "1002025000022"}; !slices.Equal(receipts(got.Filings), want) || got.Model != "" {
		t.Fatalf("filings %v, want %v (model %q)", receipts(got.Filings), want, got.Model)
	}
	// Every model once, 840 too: the fake does not give it, and that is
	// not an error here.
	if n := len(h.queries()); n != len(soap.Models) {
		t.Fatalf("%d ConsultaExt calls, want %d", n, len(soap.Models))
	}
	if last := h.lastAudit(); last["model"] != nil || last["year"] != "2025" || last["result"] != auditResultOK {
		t.Fatalf("audit: %v", last)
	}
	for _, csv := range scenarioCSVs(t) {
		if bytes.Contains(r.Result, []byte(csv)) {
			t.Fatal("a CSV left the broker")
		}
	}

	annual := decode[proto.DeclarationsResult](t, h.call(proto.VerbDeclarationsList, proto.DeclarationsArgs{Year: "2026", Period: "0A"}))
	if want := []string{"0362026000017"}; !slices.Equal(receipts(annual.Filings), want) || annual.Period != "0A" {
		t.Fatalf("period without model: %+v", annual)
	}
}

func TestDeclarationsListWithoutModelAsksThreeAtATime(t *testing.T) {
	h := start(t, setup{extra: holderCensusName, timeout: heldTimeout})
	calls := h.hold(soap.ServiceConsultaExt)
	response := make(chan proto.Response, 1)
	go func() { response <- h.call(proto.VerbDeclarationsList, proto.DeclarationsArgs{Year: "2025"}) }()
	for range declarationsParallel {
		await(t, calls.Arrived(), "a ConsultaExt call")
	}
	calls.Release()
	decode[proto.DeclarationsResult](t, <-response)
	if peak := h.fake.PeakInFlight(soap.ServiceConsultaExt); peak != declarationsParallel {
		t.Fatalf("%d ConsultaExt calls at the same time, want %d", peak, declarationsParallel)
	}
}

// One request asks three at a time; the requests of the whole broker
// together never have more than aeatParallel calls at the AEAT.
func TestBrokerLimitsItsCallsToTheAEATInFlight(t *testing.T) {
	const requests = 4 // 12 calls at the same time without the limit
	h := start(t, setup{extra: holderCensusName, timeout: heldTimeout})
	calls := h.hold(soap.ServiceConsultaExt)
	responses := make(chan proto.Response, requests)
	for range requests {
		go func() { responses <- h.call(proto.VerbDeclarationsList, proto.DeclarationsArgs{Year: "2025"}) }()
	}
	for range aeatParallel {
		await(t, calls.Arrived(), "a ConsultaExt call")
	}
	calls.Release()
	for range requests {
		decode[proto.DeclarationsResult](t, <-responses)
	}
	if peak := h.fake.PeakInFlight(soap.ServiceConsultaExt); peak != aeatParallel {
		t.Fatalf("%d ConsultaExt calls at the same time, want %d", peak, aeatParallel)
	}
}

func TestDeclarationsListWithoutModelStopsOnAnError(t *testing.T) {
	t.Run("the census name", func(t *testing.T) {
		h := start(t, setup{})
		wantError(t, h.call(proto.VerbDeclarationsList, proto.DeclarationsArgs{Year: "2025"}), proto.CodeCensusNameMismatch)
		if n := len(h.queries()); n > 3 {
			t.Fatalf("%d ConsultaExt calls after the first error", n)
		}
	})
	t.Run("an answer of another shape", func(t *testing.T) {
		h := start(t, setup{extra: holderCensusName})
		if err := h.fake.SetFault(fakeaeat.Fault{Operation: soap.ServiceConsultaExt, Kind: fakeaeat.FaultMalformed, Count: 1}); err != nil {
			t.Fatal(err)
		}
		wantError(t, h.call(proto.VerbDeclarationsList, proto.DeclarationsArgs{Year: "2025"}), proto.CodeUnexpected)
		if n := len(h.queries()); n >= len(soap.Models) {
			t.Fatalf("%d ConsultaExt calls: the run did not stop", n)
		}
	})
}

func TestDeclarationsListRefusesABadQueryWithoutACall(t *testing.T) {
	h := start(t, setup{extra: holderCensusName})
	for _, args := range []proto.DeclarationsArgs{
		{Model: "999", Year: "2025"},
		{Model: "100", Year: "2011"},
		{Model: "100", Year: "2027"}, // after the year of the dev clock
		{Model: "303", Year: "2025", Period: "5T"},
		{Year: ""},
		{Year: "2025", Period: "5T"},
	} {
		wantError(t, h.call(proto.VerbDeclarationsList, args), proto.CodeInvalidArgument)
	}
	if n := h.callsOf(soap.ServiceConsultaExt); n != 0 {
		t.Fatalf("%d calls to the AEAT", n)
	}
}

func TestDeclarationsErrors(t *testing.T) {
	t.Run("the certificate name is not the census name", func(t *testing.T) {
		h := start(t, setup{})
		e := wantError(t, h.call(proto.VerbDeclarationsList, proto.DeclarationsArgs{Model: "100", Year: "2025"}), proto.CodeCensusNameMismatch)
		if !strings.Contains(e.Message, `sudo aeat config set identity.census_name "SURNAMES NAME"`) || e.AEATMessage == "" {
			t.Fatalf("error: %+v", e)
		}
	})
	t.Run("a model the query does not give", func(t *testing.T) {
		h := start(t, setup{extra: holderCensusName})
		wantError(t, h.call(proto.VerbDeclarationsList, proto.DeclarationsArgs{Model: "840", Year: "2025"}), proto.CodeModelNotSupported)
	})
	t.Run("an answer of another shape", func(t *testing.T) {
		h := start(t, setup{extra: holderCensusName})
		if err := h.fake.SetFault(fakeaeat.Fault{Operation: soap.ServiceConsultaExt, Kind: fakeaeat.FaultMalformed}); err != nil {
			t.Fatal(err)
		}
		wantError(t, h.call(proto.VerbDeclarationsList, proto.DeclarationsArgs{Model: "100", Year: "2025"}), proto.CodeUnexpected)
	})
}

func TestDeclarationsReceiptFindsModelAndYear(t *testing.T) {
	cases := []struct {
		name    string
		args    proto.ReceiptArgs
		model   string
		year    string
		period  string
		queries []string // the ConsultaExt requests, in order; nil: not checked
	}{
		{name: "this year, the model from the receipt", args: proto.ReceiptArgs{Receipt: "3032026000024"},
			model: "303", year: "2026", period: "2T", queries: []string{"303 2026"}},
		{name: "a past year, one model per year", args: proto.ReceiptArgs{Receipt: "1002025000011"},
			model: "100", year: "2025", period: "0A", queries: []string{"100 2026", "100 2025"}},
		{name: "036, which the AEAT calls C36", args: proto.ReceiptArgs{Receipt: "0362026000017"},
			model: "036", year: "2026", period: "0A", queries: []string{"036 2026"}},
		{name: "the receipt does not start with its model", args: proto.ReceiptArgs{Receipt: "5002025000014"},
			model: "111", year: "2025", period: "4T"},
		{name: "the receipt does not start with its model, year given", args: proto.ReceiptArgs{Receipt: "5002025000014", Year: "2025"},
			model: "111", year: "2025", period: "4T"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := start(t, setup{extra: holderCensusName})
			got := decode[proto.ReceiptResult](t, h.call(proto.VerbDeclarationsReceipt, tc.args))
			f := got.Filing
			if f.Receipt != tc.args.Receipt || f.Model != tc.model || f.Year != tc.year || f.Period != tc.period || !bytes.HasPrefix(got.Document, []byte("%PDF")) {
				t.Fatalf("filing %+v", f)
			}
			if tc.queries != nil && !slices.Equal(h.queries(), tc.queries) {
				t.Fatalf("ConsultaExt calls %v, want %v", h.queries(), tc.queries)
			}
			if last := h.lastAudit(); last["id"] != tc.args.Receipt || last["model"] != tc.model || last["year"] != tc.year || last["result"] != auditResultOK {
				t.Fatalf("audit: %v", last)
			}
		})
	}
}

func TestDeclarationsReceiptSearchesEveryModelOnlyWithoutAModelPrefix(t *testing.T) {
	h := start(t, setup{extra: holderCensusName})
	decode[proto.ReceiptResult](t, h.call(proto.VerbDeclarationsReceipt, proto.ReceiptArgs{Receipt: "5002025000014"}))
	q := h.queries()
	// This year: every model. Then 2025, until the filing is found.
	if len(q) <= len(soap.Models) || len(q) > 2*len(soap.Models) {
		t.Fatalf("%d ConsultaExt calls", len(q))
	}
	for i, query := range q {
		if want := map[bool]string{true: "2026", false: "2025"}[i < len(soap.Models)]; !strings.HasSuffix(query, " "+want) {
			t.Fatalf("call %d is %q, want year %s", i, query, want)
		}
	}
}

func TestDeclarationsReceiptNotFound(t *testing.T) {
	cases := []struct {
		name  string
		args  proto.ReceiptArgs
		calls int
	}{
		{name: "a model prefix: one call per year back to 2012", args: proto.ReceiptArgs{Receipt: "3039999999999"}, calls: 2026 - soap.FirstDeclarationYear + 1},
		{name: "no model prefix, year given: every model once", args: proto.ReceiptArgs{Receipt: "9999999999999", Year: "2026"}, calls: len(soap.Models)},
		{name: "a model prefix, year given", args: proto.ReceiptArgs{Receipt: "1002026000011", Year: "2026"}, calls: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := start(t, setup{extra: holderCensusName})
			e := wantError(t, h.call(proto.VerbDeclarationsReceipt, tc.args), proto.CodeNotFound)
			if e.ID != tc.args.Receipt || h.callsOf(soap.ServiceReceipt) != 0 || len(h.queries()) != tc.calls {
				t.Fatalf("%+v: %d receipt calls, %d ConsultaExt calls, want %d", e, h.callsOf(soap.ServiceReceipt), len(h.queries()), tc.calls)
			}
		})
	}
}

func TestDeclarationsReceiptRefusesABadQueryWithoutACall(t *testing.T) {
	h := start(t, setup{extra: holderCensusName})
	for _, args := range []proto.ReceiptArgs{
		{Receipt: "123"},
		{Receipt: "303202600002X"},
		{Receipt: "3032026000024", Year: "2011"},
		{Receipt: "3032026000024", Year: "2027"},
		{Receipt: "3032026000024", Year: "26"},
	} {
		wantError(t, h.call(proto.VerbDeclarationsReceipt, args), proto.CodeInvalidArgument)
	}
	if n := len(h.fake.Calls()); n != 0 {
		t.Fatalf("%d calls to the AEAT", n)
	}
}

func TestDeclarationsReceiptSearchStopsOnAnError(t *testing.T) {
	h := start(t, setup{})
	wantError(t, h.call(proto.VerbDeclarationsReceipt, proto.ReceiptArgs{Receipt: "1002024000011"}), proto.CodeCensusNameMismatch)
	if n := len(h.queries()); n != 1 {
		t.Fatalf("%d ConsultaExt calls after the first error", n)
	}
}

func TestDeclarationsReceiptKeepsTheCSVInTheBroker(t *testing.T) {
	state := shortDir(t)
	h := start(t, setup{extra: holderCensusName, trace: true, env: map[string]string{EnvState: state}})
	for _, receipt := range []string{"3032026000024", "5002025000014", "9999999999999"} {
		h.call(proto.VerbDeclarationsReceipt, proto.ReceiptArgs{Receipt: receipt, Year: "2026"})
	}
	h.call(proto.VerbDeclarationsReceipt, proto.ReceiptArgs{Receipt: "5002025000014"})

	traces := traceFiles(t, filepath.Join(state, TraceDirName))
	var all strings.Builder
	for _, text := range traces {
		all.WriteString(text)
	}
	if !strings.Contains(all.String(), "<csv>"+soap.Redacted+"</csv>") || !strings.Contains(all.String(), "CSV="+soap.Redacted) {
		t.Fatalf("the trace does not show the CSV redacted: %d files", len(traces))
	}
	for _, csv := range scenarioCSVs(t) {
		for where, text := range map[string]string{"trace": all.String(), "audit": h.audit.String(), "log": h.log.String()} {
			if strings.Contains(text, csv) {
				t.Errorf("a CSV is in the %s", where)
			}
		}
	}
}

func TestDeclarationsReceiptIsNotInPreproduction(t *testing.T) {
	h := start(t, setup{preprod: true})
	wantError(t, h.call(proto.VerbDeclarationsReceipt, proto.ReceiptArgs{Receipt: "3032026000024"}), proto.CodeNotInPreproduction)
	if n := len(h.fake.Calls()); n != 0 {
		t.Fatalf("%d calls to the AEAT", n)
	}
}

func TestDeclarationsReceiptHostFails(t *testing.T) {
	h := start(t, setup{extra: holderCensusName})
	if err := h.fake.SetFault(fakeaeat.Fault{Operation: soap.ServiceReceipt, Kind: fakeaeat.FaultMalformed}); err != nil {
		t.Fatal(err)
	}
	wantError(t, h.call(proto.VerbDeclarationsReceipt, proto.ReceiptArgs{Receipt: "3032026000024"}), proto.CodeUnexpected)
}
