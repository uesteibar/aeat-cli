package broker

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/uesteibar/aeat-cli/internal/aeat"
	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/p12"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/soap"
)

// censusNameCommand is the fix for a census name that the AEAT does not
// take.
const censusNameCommand = `sudo aeat config set identity.census_name "SURNAMES NAME"`

// declarationsParallel is the most ConsultaExt calls of one request at the
// same time, when it asks for every model.
const declarationsParallel = 3

// aeatParallel is the most calls of the whole broker at the AEAT at the
// same time, of every verb and caller together. Without it, the callers
// of one broker multiply declarationsParallel with the certificate of
// the holder.
const aeatParallel = 6

// declarationsList is declarations.list: the filings of the holder for one
// year, of one model or of every model of the list. The CSV of each filing
// stays in the broker.
func (b *Broker) declarationsList(ctx context.Context, cfg *config.Config, req proto.Request, rec *auditEntry) (any, *proto.Error) {
	var args proto.DeclarationsArgs
	if err := req.DecodeArgs(&args); err != nil {
		return nil, asProtoError(err)
	}
	if err := soap.CheckDeclarationsFilter(args.Model, args.Year, args.Period, b.businessNow(cfg).Year()); err != nil {
		return nil, proto.Errorf(proto.CodeInvalidArgument, "%v", err)
	}
	rec.Model, rec.Year, rec.Period = args.Model, args.Year, args.Period
	var (
		filings []soap.Filing
		perr    *proto.Error
	)
	if args.Model != "" {
		// One model asked for by name: "not available" is an error.
		filings, perr = b.filings(ctx, cfg, []string{args.Model}, args.Year, args.Period, false)
	} else {
		filings, perr = b.filings(ctx, cfg, soap.Models, args.Year, args.Period, true)
	}
	if perr != nil {
		return nil, perr
	}
	res := proto.DeclarationsResult{Model: args.Model, Year: args.Year, Period: args.Period, Filings: []proto.Filing{}}
	for _, f := range filings {
		res.Filings = append(res.Filings, filingOf(f))
	}
	if cfg.Environment == aeat.Preproduction {
		res.Environment = string(cfg.Environment)
	}
	return res, nil
}

// declarationsReceipt is declarations.receipt: the PDF of one filing, by
// its receipt number alone. The broker remembers nothing between calls: it
// finds the filing with ConsultaExt, year by year, then asks the receipt
// host for the PDF by the filing's CSV.
func (b *Broker) declarationsReceipt(ctx context.Context, cfg *config.Config, req proto.Request, rec *auditEntry) (any, *proto.Error) {
	var args proto.ReceiptArgs
	if err := req.DecodeArgs(&args); err != nil {
		return nil, asProtoError(err)
	}
	if !soap.ValidReceipt(args.Receipt) {
		return nil, proto.Errorf(proto.CodeInvalidArgument, "receipt must be the 13 digits of a receipt number")
	}
	rec.ID = args.Receipt
	current := b.businessNow(cfg).Year()
	if args.Year != "" {
		if err := soap.CheckYear(args.Year, current); err != nil {
			return nil, proto.Errorf(proto.CodeInvalidArgument, "%v", err)
		}
	}
	if cfg.Environment == aeat.Preproduction {
		return nil, notInPreproduction("the receipt of a declaration")
	}
	f, perr := b.findFiling(ctx, cfg, args.Receipt, receiptYears(args.Year, current))
	if perr != nil {
		return nil, perr
	}
	rec.Model, rec.Year, rec.Period = f.Model, f.Year, f.Period
	callCtx, cancel := context.WithTimeout(ctx, aeatTimeout(cfg))
	defer cancel()
	pdf, err := b.aeat.Receipt(callCtx, f.CSV)
	if err != nil {
		return nil, declarationsError(err, args.Receipt)
	}
	return proto.ReceiptResult{Filing: filingOf(f), Document: pdf}, nil
}

// receiptYears are the years to search: the one given, or else this year
// and each year back to the first.
func receiptYears(year string, current int) []string {
	if year != "" {
		return []string{year}
	}
	var out []string
	for y := current; y >= soap.FirstDeclarationYear; y-- {
		out = append(out, strconv.Itoa(y))
	}
	return out
}

// findFiling searches the years in order and stops at the first year with
// the receipt. The model is the one the receipt starts with, when it is a
// model of the list; otherwise every model. Not found is not_found, and
// then nothing asked the receipt host.
func (b *Broker) findFiling(ctx context.Context, cfg *config.Config, receipt string, years []string) (soap.Filing, *proto.Error) {
	models := soap.Models
	if m, ok := soap.ModelOfReceipt(receipt); ok {
		models = []string{m}
	}
	for _, year := range years {
		filings, perr := b.filings(ctx, cfg, models, year, "", true)
		if perr != nil {
			perr.ID = receipt
			return soap.Filing{}, perr
		}
		if i := slices.IndexFunc(filings, func(f soap.Filing) bool { return f.Receipt == receipt }); i >= 0 {
			return filings[i], nil
		}
	}
	e := proto.Errorf(proto.CodeNotFound, "the receipt %s is not among the filings of the holder for %s", receipt, yearRange(years))
	e.ID = receipt
	return soap.Filing{}, e
}

func yearRange(years []string) string {
	if len(years) == 1 {
		return years[0]
	}
	return years[len(years)-1] + " to " + years[0]
}

// filings asks ConsultaExt for the holder's filings of each model, at most
// declarationsParallel at the same time, sorted by filing time. With
// skipUnsupported, a model that the query does not give adds nothing. Any
// other error stops the calls not yet sent and is the answer.
func (b *Broker) filings(ctx context.Context, cfg *config.Config, models []string, year, period string, skipUnsupported bool) ([]soap.Filing, *proto.Error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	name := b.holderCensusName(cfg)
	var (
		mu    sync.Mutex
		wg    sync.WaitGroup
		out   []soap.Filing
		first error
		slots = make(chan struct{}, declarationsParallel)
	)
	for _, model := range models {
		if ctx.Err() != nil {
			break
		}
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			callCtx, stop := context.WithTimeout(ctx, aeatTimeout(cfg))
			defer stop()
			got, err := b.aeat.ConsultaExt(callCtx, soap.DeclarationsQuery{NIF: b.holder, Name: name, Model: model, Year: year, Period: period})
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				out = append(out, got...)
			case skipUnsupported && soap.StableCode(err) == soap.DeclarationsModelNotSupported:
			case first == nil:
				first = err
				cancel()
			}
		}()
	}
	wg.Wait()
	if first == nil && ctx.Err() != nil {
		first = ctx.Err()
	}
	if first != nil {
		return nil, declarationsError(first, "")
	}
	slices.SortStableFunc(out, func(a, b soap.Filing) int {
		if c := a.FiledAt.Compare(b.FiledAt); c != 0 {
			return c
		}
		return strings.Compare(a.Receipt, b.Receipt)
	})
	return out, nil
}

// holderCensusName is the holder's name for ConsultaExt: the configured
// one, or else the name of the certificate.
func (b *Broker) holderCensusName(cfg *config.Config) string {
	if cfg.CensusName != "" {
		return cfg.CensusName
	}
	return p12.HolderName(b.identity.Leaf())
}

func filingOf(f soap.Filing) proto.Filing {
	return proto.Filing{
		Model:           f.Model,
		Year:            f.Year,
		Period:          f.Period,
		FiledAt:         moment(f.FiledAt),
		Receipt:         f.Receipt,
		PreviousReceipt: f.PreviousReceipt,
		FileNumber:      f.File,
	}
}

// declarationsError maps the errors of ConsultaExt and the receipt host.
// The other errors are those of every AEAT call.
func declarationsError(err error, id string) *proto.Error {
	var (
		de *soap.DeclarationsError
		me *soap.MalformedError
		e  *proto.Error
	)
	switch {
	case errors.As(err, &de) && de.Code == soap.DeclarationsCensusName:
		e = proto.Errorf(proto.CodeCensusNameMismatch, "the AEAT does not take the census name of the holder; set the name as the census has it: %s", censusNameCommand)
		e.AEATMessage, e.Detail = de.Text, de.Code
	case errors.As(err, &de) && de.Code == soap.DeclarationsModelNotSupported:
		e = proto.Errorf(proto.CodeModelNotSupported, "the AEAT does not give this model in this query")
		e.AEATMessage, e.Detail = de.Text, de.Code
	case errors.As(err, &de):
		e = proto.Errorf(proto.CodeAEATError, "the AEAT answered: %s", de.Text)
		e.AEATMessage, e.Detail = de.Text, de.Code
	case errors.As(err, new(soap.ReceiptNotFoundError)):
		e = proto.Errorf(proto.CodeNotFound, "the AEAT has no receipt for this filing")
		e.Detail = soap.CodeReceiptNotFound
	case soap.StableCode(err) == aeat.CodeCertificateRefused:
		e = proto.Errorf(proto.CodeCertRejected, "the AEAT refused the certificate of the broker")
		e.Detail = aeat.CodeCertificateRefused
	case soap.StableCode(err) == aeat.CodeNotInPreproduction:
		e = notInPreproduction("the receipt of a declaration")
	case errors.As(err, &me):
		e = proto.Errorf(proto.CodeUnexpected, "the AEAT answer does not have the documented shape: %s", me.Reason)
		e.Detail = soap.StableCode(err)
	default:
		return aeatError(err, id)
	}
	e.ID = id
	return e
}
