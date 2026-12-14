package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/soap"
	"github.com/uesteibar/aeat-cli/internal/style"
)

const (
	commandDeclarationsReceipt = "declarations receipt"

	usageDeclarationsList    = "aeat declarations list --year Y [--model M] [--period P]"
	usageDeclarationsReceipt = "aeat declarations receipt RECEIPT [--year Y] [--out DIR]"
)

var (
	declarationsListFlags    = []string{flagModel, flagYear, flagPeriod}
	declarationsReceiptFlags = []string{flagYear, flagOut}
)

// anyYear stands in for the last year the broker accepts: the CLI checks
// only the shape of the query, the broker its range.
const anyYear = 9999

// receiptResult is the result of declarations receipt for --json: the
// filing and where its PDF is. The PDF goes to the file only.
type receiptResult struct {
	Filing proto.Filing `json:"filing"`
	File   string       `json:"file"`
}

func (r *runner) declarationsList(args []string) outcome {
	if o := r.exactArgs(args, 0, usageDeclarationsList); o != nil {
		return *o
	}
	a, bad := r.declarationsArgs(usageDeclarationsList)
	if bad != nil {
		return *bad
	}
	var res proto.DeclarationsResult
	resp, perr := r.call(proto.VerbDeclarationsList, a, &res)
	if perr != nil {
		return r.failed(perr, resp, "")
	}
	return outcome{result: res, text: r.filingsText(forScreen(res)), warnings: resp.Warnings}
}

// receiptHint is the command that saves the PDF of a filing.
const receiptHint = "aeat declarations receipt %s"

// clockFormat writes the hour of a filing.
const clockFormat = "15:04"

// filingsText is the table of filings, without the file number: people
// never act on it, and --json keeps it. Without a model in the query, the
// table has a model column. The latest filing of a model and period with
// more than one is bold, the one that counts, and the hint saves the
// newest.
func (r *runner) filingsText(res proto.DeclarationsResult) string {
	t := r.t
	about := []string{}
	if res.Model != "" {
		about = append(about, sprintf(t.FilingsModel, res.Model))
	}
	about = append(about, strings.TrimSpace(res.Year+" "+res.Period))
	span := r.out.Dim(" · " + strings.Join(about, " · "))
	if len(res.Filings) == 0 {
		return r.out.Bold(t.NoFilings) + span + "\n"
	}
	replaced := map[string]bool{}
	group := map[string]int{}
	newest := res.Filings[0]
	for _, f := range res.Filings {
		replaced[f.PreviousReceipt] = true
		group[f.Model+" "+f.Period]++
		at, _ := madrid(f.FiledAt)
		if was, _ := madrid(newest.FiledAt); at.After(was) {
			newest = f
		}
	}
	header := []string{t.ColPeriod, t.ColFiledAt, t.ColReceipt, t.ColReplaces}
	if res.Model == "" {
		header = append([]string{t.ColModel}, header...)
	}
	rows := make([][]string, len(res.Filings))
	for i, f := range res.Filings {
		filed := f.FiledAt
		if at, ok := madrid(f.FiledAt); ok {
			filed = style.Day(r.lang, at, r.env.Now()) + " " + at.Format(clockFormat)
		}
		receipt := f.Receipt
		if group[f.Model+" "+f.Period] > 1 && !replaced[f.Receipt] {
			receipt = r.out.Bold(receipt)
		}
		rows[i] = []string{f.Period, filed, receipt, dash(f.PreviousReceipt)}
		if res.Model == "" {
			rows[i] = append([]string{f.Model}, rows[i]...)
		}
	}
	table := r.out.Table(style.Table{Header: header, Rows: rows, Width: r.width, Fit: -1})
	return r.out.Bold(r.lang.Filings(len(res.Filings))) + span + "\n\n" +
		strings.Join(table, "\n") + "\n\n" + r.out.Hint(sprintf(receiptHint, newest.Receipt)) + "\n"
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// declarationsReceipt saves the PDF of one filing as
// YEAR-PERIOD-MODEL-RECEIPT.pdf, readable by the user only, never over an
// existing file.
func (r *runner) declarationsReceipt(args []string) outcome {
	if o := r.exactArgs(args, 1, usageDeclarationsReceipt); o != nil {
		return *o
	}
	receipt := args[0]
	if !soap.ValidReceipt(receipt) {
		return r.usage(r.t.BadReceipt, receipt)
	}
	year := r.flag(flagYear)
	if year != "" && soap.CheckYear(year, anyYear) != nil {
		return r.usage(r.t.BadYear, year, soap.FirstDeclarationYear)
	}
	dir, bad := r.outDir()
	if bad != nil {
		return *bad
	}
	var res proto.ReceiptResult
	resp, perr := r.call(proto.VerbDeclarationsReceipt, proto.ReceiptArgs{Receipt: receipt, Year: year}, &res)
	if perr != nil {
		return r.failed(perr, resp, receipt)
	}
	f := res.Filing
	// The name takes the period of the answer: check its shape too.
	if f.Receipt != receipt || soap.CheckDeclarationsQuery(f.Model, f.Year, f.Period, anyYear) != nil || f.Period == "" {
		return r.failed(proto.Errorf(proto.CodeUnexpected, "the broker answered another filing"), resp, receipt)
	}
	path := receiptPath(dir, f.Year, f.Period, f.Model, receipt)
	if exists(path) {
		return r.fileExists(path)
	}
	if err := writeNew(path, res.Document); err != nil {
		return r.failed(proto.Errorf(proto.CodeInternal, "write the file: %v", err), resp, receipt)
	}
	return outcome{
		result:   receiptResult{Filing: f, File: path},
		text:     r.receiptText(forScreen(f), path),
		warnings: resp.Warnings,
	}
}

// annualPeriod is the period of a filing for the whole year: the year says it.
const annualPeriod = "0A"

func (r *runner) receiptText(f proto.Filing, path string) string {
	when := f.Year
	if f.Period != annualPeriod {
		when += " " + f.Period
	}
	about := r.out.Dim(" · " + sprintf(r.t.FilingsModel, f.Model) + " · " + when)
	return r.out.OK(r.out.Bold(r.t.ReceiptSaved)+" "+f.Receipt+about) + "\n" +
		resultIndent + r.shownPath(path) + "\n"
}

// declarationsArgs reads --year, --model and --period, and checks their
// shape. Without --model the broker asks for every model.
func (r *runner) declarationsArgs(usage string) (proto.DeclarationsArgs, *outcome) {
	a := proto.DeclarationsArgs{Model: r.flag(flagModel), Year: r.flag(flagYear), Period: r.flag(flagPeriod)}
	if a.Year == "" {
		o := r.usageLine(sprintf(r.t.NeedYear, usage))
		return a, &o
	}
	var ve *soap.ValidationError
	if err := soap.CheckDeclarationsFilter(a.Model, a.Year, a.Period, anyYear); errors.As(err, &ve) {
		var o outcome
		switch ve.Field {
		case "model":
			o = r.usage(r.t.BadModel, a.Model, strings.Join(soap.Models, ", "))
		case "year":
			o = r.usage(r.t.BadYear, a.Year, soap.FirstDeclarationYear)
		default:
			o = r.usage(r.t.BadPeriod, a.Period)
		}
		return a, &o
	}
	return a, nil
}

func receiptPath(dir, year, period, model, receipt string) string {
	return filepath.Join(dir, fmt.Sprintf("%s-%s-%s-%s.pdf", year, period, model, receipt))
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return !errors.Is(err, fs.ErrNotExist)
}
