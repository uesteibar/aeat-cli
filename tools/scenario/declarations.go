package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/devinstance"
	"github.com/uesteibar/aeat-cli/internal/fakeaeat"
	"github.com/uesteibar/aeat-cli/internal/nif"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/soap"
)

// Filings of the default scenario of the fake AEAT, for the identity rsa.
const (
	modelIncome          = "100"
	modelVAT             = "303"
	modelWithholding     = "111"
	modelCensus          = "036"
	modelForeign         = "720" // no filing of it
	yearIncome           = "2025"
	yearVAT              = "2026" // the current year of the dev clock
	periodVAT            = "2T"
	periodWholeYear      = "0A"
	periodWithholding    = "4T"
	receiptVAT           = "3032026000024" // model 303, 2026, 2T
	receiptIncome        = "1002025000022" // model 100, 2025, 0A; it replaces receiptReplaced
	receiptReplaced      = "1002025000011"
	receiptWithholding   = "5002025000014" // model 111, 2025, 4T: its first 3 digits are no model
	receiptUnknown       = "9999999999999"
	receiptUnknownIncome = "1009999999999" // starts like a model 100 receipt
	wrongCensusName      = "OTRO NOMBRE"
	censusNameKey        = "identity.census_name"
	nifChecksPerHour     = 1
	resultCorrect        = "Correcto" // the result of the fake for a call that worked
)

// People of the census of the fake, and names to check against it.
const (
	nifPerson        = "00000002W"
	namePerson       = "PRUEBA PRUEBA MARIA"
	nameSimilar      = "PRUEBA GARCIA MARIA" // the first word matches
	nameOther        = "OTRO NOMBRE"
	nifCompany       = "B00000000" // a CIF with its right control digit
	nameCompanyWords = "SOCIEDAD FICTICIA SL"
)

// receiptResult is the result of declarations receipt.
type receiptResult struct {
	Filing proto.Filing `json:"filing"`
	File   string       `json:"file"`
}

// noCSV checks that no CSV of the scenario is in the output of a command.
func (s *sc) noCSV(res result) {
	for _, f := range fakeaeat.Default().Filings {
		if strings.Contains(res.stdout, f.CSV) || strings.Contains(res.stderr, f.CSV) {
			s.check(false, "the output has the CSV of %s", f.Receipt)
			return
		}
	}
	s.check(true, "no CSV in the output")
}

// yearsSearched is the number of years a receipt search without --year
// asks: from the year of the dev clock back to the first year.
const yearsSearched = 2026 - soap.FirstDeclarationYear + 1

// receiptsOf gives the receipt numbers of filings, in their order.
func receiptsOf(filings []proto.Filing) []string {
	out := make([]string, len(filings))
	for i, f := range filings {
		out[i] = f.Receipt
	}
	return out
}

func scenarioDeclarationsList(s *sc) {
	in := s.up(devinstance.Settings{}, "")
	s.note("every model of one year")
	res := s.aeat(in.local, "declarations", "list", "--year", yearIncome)
	s.ok(res)
	s.noCSV(res)
	res = s.aeat(in.local, "declarations", "list", "--year", yearIncome, "--json")
	s.ok(res)
	s.noCSV(res)
	var all proto.DeclarationsResult
	want := []string{receiptWithholding, receiptReplaced, receiptIncome}
	if s.decode(res, &all) && s.check(slices.Equal(receiptsOf(all.Filings), want), "filings of models %s and %s, oldest first: %v", modelWithholding, modelIncome, want) {
		s.check(all.Model == "" && all.Filings[2].PreviousReceipt == receiptReplaced, "no model in the result; %s replaces %s", receiptIncome, receiptReplaced)
	}
	calls := s.calls(in, 2*len(soap.Models))
	s.check(count(calls, soap.ServiceConsultaExt) == 2*len(soap.Models), "each list: one ConsultaExt per model (%d)", len(soap.Models))

	s.note("a period without a model filters every model")
	res = s.aeat(in.local, "declarations", "list", "--year", yearVAT, "--period", periodWholeYear, "--json")
	var whole proto.DeclarationsResult
	if s.decode(res, &whole) {
		s.check(len(whole.Filings) == 1 && whole.Filings[0].Model == modelCensus, "one filing, of model %s", modelCensus)
	}
	s.note("one model and period")
	res = s.aeat(in.local, "declarations", "list", "--year", yearVAT, "--model", modelVAT, "--period", periodVAT, "--json", "--lang", "en")
	var vat proto.DeclarationsResult
	if s.decode(res, &vat) {
		s.check(vat.Model == modelVAT && len(vat.Filings) == 1 && vat.Filings[0].Receipt == receiptVAT, "one filing, %s", receiptVAT)
	}
	s.note("a model with no filing")
	s.ok(s.aeat(in.local, "declarations", "list", "--year", yearIncome, "--model", modelForeign))
	res = s.aeat(in.local, "declarations", "list", "--year", yearIncome, "--model", modelForeign, "--json")
	var none proto.DeclarationsResult
	if s.decode(res, &none) {
		s.check(none.Filings != nil && len(none.Filings) == 0, "filings is an empty list")
	}
	calls = s.calls(in, len(soap.Models)+3)
	s.check(count(calls, soap.ServiceConsultaExt) == len(soap.Models)+3 && count(calls, soap.ServiceReceipt) == 0,
		"%d ConsultaExt for the period, one per list with a model, no receipt", len(soap.Models))
}

func scenarioDeclarationsCensusName(s *sc) {
	in := s.up(devinstance.Settings{CensusName: wrongCensusName}, "")
	s.note("the configuration has census_name %q, which the census of the fake does not have", wrongCensusName)
	res := s.aeat(in.local, "declarations", "list", "--year", yearIncome, "--model", modelIncome)
	s.refused(res, proto.CodeCensusNameMismatch)
	s.check(strings.Contains(res.stderr, "aeat config set "+censusNameKey), "the message gives the config set command")
	e := s.refused(s.aeat(in.local, "declarations", "list", "--year", yearIncome, "--model", modelIncome, "--json"), proto.CodeCensusNameMismatch)
	s.check(e.Detail == soap.DeclarationsCensusName, "error.detail %s", soap.DeclarationsCensusName)
	calls := s.calls(in, 2)
	s.check(results(calls, soap.ServiceConsultaExt, soap.DeclarationsCensusName) == 2, "two ConsultaExt, both refused for the name")

	s.note("without a model, the first refusal stops the list")
	e = s.refused(s.aeat(in.local, "declarations", "list", "--year", yearIncome, "--json"), proto.CodeCensusNameMismatch)
	s.check(e.Detail == soap.DeclarationsCensusName, "error.detail %s", soap.DeclarationsCensusName)
	calls = s.calls(in, 1)
	n := count(calls, soap.ServiceConsultaExt)
	s.check(n >= 1 && n <= 3 && results(calls, soap.ServiceConsultaExt, soap.DeclarationsCensusName) == n,
		"%d ConsultaExt, at most the 3 in flight, all refused for the name", n)
}

func scenarioDeclarationsReceipt(s *sc) {
	in := s.up(devinstance.Settings{}, "")
	out := s.outDir("out")
	s.note("only the receipt number: the model from its first 3 digits, this year first")
	res := s.aeat(in.local, "declarations", "receipt", receiptVAT, "--out", out)
	s.ok(res)
	s.noCSV(res)
	vat := yearVAT + "-" + periodVAT + "-" + modelVAT + "-" + receiptVAT + ".pdf"
	res = s.aeat(in.local, "declarations", "receipt", receiptIncome, "--out", out, "--json")
	s.ok(res)
	s.noCSV(res)
	var rr receiptResult
	income := yearIncome + "-" + periodWholeYear + "-" + modelIncome + "-" + receiptIncome + ".pdf"
	if s.decode(res, &rr) {
		s.check(rr.File == filepath.Join(out, income) && rr.Filing.Receipt == receiptIncome, "file %s, found in the year before", income)
	}
	s.wantFiles(out, vat, income)
	s.wantPDF(filepath.Join(out, vat))
	calls := s.calls(in, 5)
	s.check(count(calls, soap.ServiceConsultaExt) == 3 && results(calls, soap.ServiceReceipt, resultCorrect) == 2,
		"one ConsultaExt of model %s, two of model %s (%s, then %s), and one GET of the receipt page each", modelVAT, modelIncome, yearVAT, yearIncome)

	s.note("a receipt whose first 3 digits are no model: every model")
	res = s.aeat(in.local, "declarations", "receipt", receiptWithholding, "--year", yearIncome, "--out", out, "--json")
	s.ok(res)
	s.noCSV(res)
	withholding := yearIncome + "-" + periodWithholding + "-" + modelWithholding + "-" + receiptWithholding + ".pdf"
	if s.decode(res, &rr) {
		s.check(rr.File == filepath.Join(out, withholding) && rr.Filing.Model == modelWithholding, "file %s, model %s", withholding, modelWithholding)
	}
	s.wantFiles(out, vat, income, withholding)
	calls = s.calls(in, len(soap.Models)+1)
	s.check(count(calls, soap.ServiceConsultaExt) == len(soap.Models) && results(calls, soap.ServiceReceipt, resultCorrect) == 1,
		"one ConsultaExt per model of %s, then one GET of the receipt page", yearIncome)

	s.note("a receipt number that is not among the filings")
	e := s.refused(s.aeat(in.local, "declarations", "receipt", receiptUnknown, "--year", yearVAT, "--out", out, "--json"), proto.CodeNotFound)
	s.check(e.ID == receiptUnknown, "error.id %s", receiptUnknown)
	s.refused(s.aeat(in.local, "declarations", "receipt", receiptUnknownIncome, "--out", out), proto.CodeNotFound)
	s.wantFiles(out, vat, income, withholding)
	calls = s.calls(in, len(soap.Models)+yearsSearched)
	s.check(count(calls, soap.ServiceConsultaExt) == len(soap.Models)+yearsSearched && count(calls, soap.ServiceReceipt) == 0,
		"every model of %s, then model %s in each of %d years; no GET of the receipt page", yearVAT, modelIncome, yearsSearched)
}

// auditText is the whole audit log of the instance.
func (s *sc) auditText(in *instance) string {
	b, err := os.ReadFile(devinstance.Dir(in.Dir).Audit())
	if err != nil {
		s.fatal("audit log: %v", err)
	}
	return string(b)
}

// nifCheck runs nif check with --json and returns its result. The NIF is
// masked in the transcript, as everywhere.
func (s *sc) nifCheck(in *instance, n string, name ...string) (result, proto.NIFCheckResult) {
	s.addRedaction(n, nif.Mask(n))
	res := s.aeat(in.local, append([]string{"nif", "check", n}, append(name, "--json")...)...)
	var r proto.NIFCheckResult
	if res.resp != nil && res.resp.OK {
		s.decode(res, &r)
	}
	return res, r
}

func scenarioNIFCheck(s *sc) {
	in := s.up(devinstance.Settings{}, "")
	res, r := s.nifCheck(in, nifPerson, namePerson)
	s.ok(res)
	s.check(r.Result == proto.NIFIdentified && r.NIF == nif.Mask(nifPerson), "%s, masked NIF", proto.NIFIdentified)
	res, r = s.nifCheck(in, nifPerson, nameSimilar)
	s.ok(res)
	s.check(r.Result == proto.NIFSimilar && r.CensusName == namePerson, "%s, census name %s", proto.NIFSimilar, namePerson)
	res, r = s.nifCheck(in, nifPerson, nameOther)
	s.ok(res)
	s.check(r.Result == proto.NIFNotIdentified && r.CensusName == "", "%s", proto.NIFNotIdentified)
	s.note("a company name in several words, without quotes")
	s.addRedaction(nifCompany, nif.Mask(nifCompany))
	s.ok(s.aeat(in.local, append([]string{"nif", "check", nifCompany}, strings.Fields(nameCompanyWords)...)...))
	calls := s.calls(in, 4)
	s.check(count(calls, soap.ServiceVNif) == 4, "four VNifV2")
	s.check(!strings.Contains(s.auditText(in), nifPerson), "the audit log has no full NIF")
}

func scenarioNIFCheckLimits(s *sc) {
	in := s.up(devinstance.Settings{NIFChecksPerHour: nifChecksPerHour}, "")
	s.note("nif_check per_hour = %d", nifChecksPerHour)
	res, _ := s.nifCheck(in, nifPerson, namePerson)
	s.ok(res)
	res, _ = s.nifCheck(in, nifPerson, namePerson)
	e := s.refused(res, proto.CodeRateLimited)
	s.check(e.Detail == proto.DetailNIFChecks && e.RetryAt != "", "error.detail %s, error.retry_at set", proto.DetailNIFChecks)
	calls := s.calls(in, 1)
	s.check(count(calls, soap.ServiceVNif) == 1, "one VNifV2: the second check never left the broker")

	off := s.up(devinstance.Settings{NIFCheck: config.NIFCheckOff}, "")
	s.note("nif_check enabled = false")
	res, _ = s.nifCheck(off, nifPerson, namePerson)
	e = s.refused(res, proto.CodeNotAllowed)
	s.check(e.Detail == proto.DetailNIFChecks, "error.detail %s", proto.DetailNIFChecks)
	s.refused(s.aeat(off.local, "nif", "check", nifPerson, namePerson), proto.CodeNotAllowed)
	s.check(len(s.calls(off, 0)) == 0, "no call to the fake AEAT")
}
