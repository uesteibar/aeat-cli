package broker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/uesteibar/aeat-cli/internal/aeat"
	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/p12"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/sede"
	"github.com/uesteibar/aeat-cli/internal/soap"
)

// certificatesOnCommand turns certificate requests on.
const certificatesOnCommand = "sudo aeat config set certificates.request on"

// The broker keeps its certificate requests, with the code of each (the
// CSV, a secret), in CertificatesFile of the state directory, so that
// certificates.download finds a request by its reference. Only the broker
// reads the file. Without a state directory (dev) it keeps them in memory.
// It counts the requests of the day in CertificateCountFile.
const (
	CertificatesFile     = "certificates.json"
	CertificateCountFile = "certificate-requests.json"
	certificatesFileMode = 0o600
	// certificatesKeep is how long a request is remembered.
	certificatesKeep = 90 * 24 * time.Hour
	// sedePause is the pause between two steps of a request in production.
	sedePause = time.Second
	// sedeSteps bounds the time of a whole request: each step has the time
	// of one AEAT call.
	sedeSteps  = 8
	dateLayout = "2006-01-02"
)

// referenceRe is a reference as the CLI may send it.
var referenceRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9./-]{0,39}$`)

// certificatesRequest asks the Sede for a certificate of the holder. The
// switch comes first: when it is off, nothing else is read or sent.
func (b *Broker) certificatesRequest(ctx context.Context, cfg *config.Config, req proto.Request, rec *auditEntry) (any, *proto.Error) {
	if !cfg.CertificatesRequest {
		return nil, proto.Errorf(proto.CodeCertificatesRequestOff,
			"certificate requests are off on this broker; the administrator turns them on with: %s", certificatesOnCommand)
	}
	var args proto.CertificateRequestArgs
	if err := req.DecodeArgs(&args); err != nil {
		return nil, asProtoError(err)
	}
	t, ok := sede.Lookup(args.Type)
	if !ok {
		return nil, proto.Errorf(proto.CodeInvalidArgument, "type must be one of %s", strings.Join(sede.Names(), ", "))
	}
	rec.Certificate = t.Name
	flags := requestFlags(args)
	if err := sede.Validate(t, flags); err != nil {
		return nil, sedeError(err, "")
	}
	if cfg.Environment == aeat.Preproduction {
		return nil, notInPreproduction("certificate requests")
	}

	b.sedeMu.Lock()
	defer b.sedeMu.Unlock()
	// Every request that passes the checks counts, even one that fails
	// later: the AEAT may have seen it. One that the AEAT refuses before
	// the firma does not: nothing was sent.
	now := b.opts.Clock()
	retryAt, err := b.certCount.take(now, proto.CertificatesPerDay, proto.CertificatesPerDay)
	if err != nil {
		b.log.Printf("certificates: the count of requests: %v", err)
		return nil, proto.Errorf(proto.CodeInternal, "the broker cannot read or keep its count of certificate requests")
	}
	if !retryAt.IsZero() {
		e := proto.Errorf(proto.CodeRateLimited, "the certificate requests of this broker are spent (%d a day); next one at %s",
			proto.CertificatesPerDay, moment(retryAt))
		e.Detail, e.RetryAt, e.RetryAfterSeconds = proto.DetailCertificates, moment(retryAt), retryAfterSeconds(retryAt.Sub(now))
		return nil, e
	}

	flow, perr := b.sedeFlow(cfg)
	if perr != nil {
		return nil, perr
	}
	callCtx, cancel := context.WithTimeout(ctx, sedeSteps*aeatTimeout(cfg))
	defer cancel()
	res, err := flow.Request(callCtx, t, flags)
	if res.Reference != "" && res.CSV != "" {
		rec.ID = res.Reference
		if serr := b.certRecords.add(certRecord{Reference: res.Reference, Type: t.Name, Code: t.Code, RequestedAt: res.RequestedAt, CSV: res.CSV}, now); serr != nil {
			b.log.Printf("certificates: keep request %s: %v", res.Reference, serr)
		}
	}
	if err != nil {
		b.reportUnknownPage(t, err)
		if refusedUnsent(err) {
			if gerr := b.certCount.giveBack(now); gerr != nil {
				b.log.Printf("certificates: the count of requests: %v", gerr)
			}
		}
		if res.Reference == "" {
			return nil, sedeError(err, "")
		}
		// The request exists at the AEAT; only its PDF is missing.
		b.log.Printf("certificates: request %s: step %s: %v", res.Reference, sede.StepOf(err), err)
		res.Status, res.PDF = sede.StatusPending, nil
	}
	if res.Waiting != "" {
		b.logNotCollected("request", res.Reference, res.Waiting)
	}
	rec.Result = auditStatus(res.Status)
	return certificateResult(t, res), nil
}

// certificatesDownload collects the PDF of a request the broker made. It
// reads only, so it works with the switch off too.
func (b *Broker) certificatesDownload(ctx context.Context, cfg *config.Config, req proto.Request, rec *auditEntry) (any, *proto.Error) {
	var args proto.CertificateDownloadArgs
	if err := req.DecodeArgs(&args); err != nil {
		return nil, asProtoError(err)
	}
	if !referenceRe.MatchString(args.Reference) {
		return nil, proto.Errorf(proto.CodeInvalidArgument, "reference must be the reference of a certificate request")
	}
	rec.ID = args.Reference
	if args.Type != "" {
		if _, ok := sede.Lookup(args.Type); !ok {
			return nil, proto.Errorf(proto.CodeInvalidArgument, "type must be one of %s", strings.Join(sede.Names(), ", "))
		}
	}
	if args.Date != "" {
		if _, err := time.Parse(dateLayout, args.Date); err != nil {
			return nil, proto.Errorf(proto.CodeInvalidArgument, "date must be YYYY-MM-DD")
		}
	}
	if cfg.Environment == aeat.Preproduction {
		return nil, notInPreproduction("certificate downloads")
	}
	r, ok, err := b.certRecords.find(args.Reference, b.opts.Clock())
	if err != nil {
		b.log.Printf("certificates: read the requests: %v", err)
		return nil, proto.Errorf(proto.CodeInternal, "the broker cannot read its certificate requests")
	}
	if !ok || (args.Type != "" && args.Type != r.Type) || (args.Date != "" && args.Date != r.RequestedAt.In(soap.Madrid).Format(dateLayout)) {
		e := proto.Errorf(proto.CodeNotFound, "this broker made no certificate request %s%s", args.Reference, matching(args))
		e.ID = args.Reference
		return nil, e
	}
	t, ok := sede.Lookup(r.Type)
	if !ok {
		return nil, proto.Errorf(proto.CodeInternal, "the request %s has an unknown type", r.Reference)
	}
	rec.Certificate = t.Name

	b.sedeMu.Lock()
	defer b.sedeMu.Unlock()
	flow, perr := b.sedeFlow(cfg)
	if perr != nil {
		return nil, perr
	}
	callCtx, cancel := context.WithTimeout(ctx, sedeSteps*aeatTimeout(cfg))
	defer cancel()
	res := sede.Result{Type: t.Name, Code: t.Code, Reference: r.Reference, RequestedAt: r.RequestedAt, CSV: r.CSV, Status: sede.StatusIssued}
	pdf, err := flow.Collect(callCtx, t, r.CSV, r.RequestedAt)
	switch {
	case errors.Is(err, sede.ErrPending):
		var pending *sede.PendingError
		if errors.As(err, &pending) {
			b.logNotCollected("download", r.Reference, pending.Why)
		}
		res.Status = sede.StatusPending
	case err != nil:
		b.reportUnknownPage(t, err)
		return nil, sedeError(err, r.Reference)
	default:
		res.PDF = pdf
		if sede.DeniedPDF(pdf) {
			res.Status = sede.StatusDenied
		}
	}
	rec.Result = auditStatus(res.Status)
	return certificateResult(t, res), nil
}

func matching(args proto.CertificateDownloadArgs) string {
	var parts []string
	if args.Type != "" {
		parts = append(parts, "of type "+args.Type)
	}
	if args.Date != "" {
		parts = append(parts, "on "+args.Date)
	}
	if len(parts) == 0 {
		return ""
	}
	return " " + strings.Join(parts, " ")
}

// sedeFlow opens a Sede session for one request or download.
func (b *Broker) sedeFlow(cfg *config.Config) (*sede.Flow, *proto.Error) {
	name := p12.HolderName(b.identity.Leaf())
	ses, err := b.aeat.Sede(b.holder, name)
	if err != nil {
		return nil, sedeError(err, "")
	}
	f := &sede.Flow{
		Fetch:    ses,
		Holder:   sede.Holder{NIF: b.holder, Name: name},
		Now:      func() time.Time { return b.businessNow(cfg) },
		Location: soap.Madrid,
		MaxPDF:   aeat.MaxResponseBytes,
		Origin:   ses.Origin(),
	}
	// The pace is for the real Sede only: the fake needs none.
	if cfg.Environment == aeat.Production {
		f.Pause = pause(sedePause)
	}
	return f, nil
}

func pause(d time.Duration) func(context.Context) error {
	return func(ctx context.Context) error {
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-t.C:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// requestFlags turns the arguments into the flags of the request table.
func requestFlags(a proto.CertificateRequestArgs) sede.Args {
	flags := sede.Args{}
	set := func(flag, v string) {
		if v != "" {
			flags[flag] = v
		}
	}
	set(sede.FlagPurpose, a.Purpose)
	set(sede.FlagYear, a.Year)
	set(sede.FlagModel, a.Model)
	set(sede.FlagCountry, a.Country)
	set(sede.FlagEUCountry, a.EUCountry)
	set(sede.FlagEpigrafe, a.Epigrafe)
	set(sede.FlagSection, a.Section)
	set(sede.FlagContractorNIF, a.ContractorNIF)
	set(sede.FlagContractorName, a.ContractorName)
	if a.History {
		flags[sede.FlagHistory] = sede.FlagSet
	}
	if a.NoRecipients {
		flags[sede.FlagNoRecipients] = sede.FlagSet
	}
	return flags
}

func certificateResult(t sede.Type, r sede.Result) proto.CertificateResult {
	out := proto.CertificateResult{
		Type:        t.Name,
		Code:        t.Code,
		Reference:   r.Reference,
		RequestedAt: r.RequestedAt.In(soap.Madrid).Format(time.RFC3339),
		Office:      r.Office,
		CSV:         r.CSV,
		Status:      proto.CertificateIssued,
		Document:    r.PDF,
	}
	if r.Reused {
		out.Reused, out.RequestedAt = true, ""
	}
	switch r.Status {
	case sede.StatusPending:
		out.Status = proto.CertificatePending
	case sede.StatusDenied:
		out.Status, out.Reason = proto.CertificateDenied, r.Reason
	}
	return out
}

// logNotCollected says why the status query showed results and the broker
// took no PDF from them.
func (b *Broker) logNotCollected(verb, reference, why string) {
	b.log.Printf("certificates: %s %s: not collected: %s", verb, reference, why)
}

// auditStatus is the audit result of a request that the AEAT answered.
func auditStatus(status string) string {
	switch status {
	case sede.StatusPending:
		return proto.CertificatePending
	case sede.StatusDenied:
		return proto.CertificateDenied
	}
	return auditResultOK
}

// eventUnexpectedPage marks the journal line of a page that the Sede flow
// does not know.
const eventUnexpectedPage = "unexpected_page"

// unknownPageLine is that line. It holds no value of the page.
type unknownPageLine struct {
	Time        string `json:"time"`
	Event       string `json:"event"`
	Certificate string `json:"certificate"`
	Step        string `json:"step"`
	Reason      string `json:"reason"`
	// The page, when the flow read one: a redirect it does not follow gives
	// none. Its own reason is the one above.
	*sede.PageReport
}

// reportUnknownPage writes the journal line of err when the caller gets
// unexpected_page for it.
func (b *Broker) reportUnknownPage(t sede.Type, err error) {
	if sedeError(err, "").Code != proto.CodeUnexpectedPage {
		return
	}
	line := unknownPageLine{
		Time:        b.opts.Clock().UTC().Format(time.RFC3339Nano),
		Event:       eventUnexpectedPage,
		Certificate: t.Name,
		Step:        sede.StepOf(err),
		Reason:      err.Error(),
	}
	var se *sede.Error
	if errors.As(err, &se) && se.Page != nil {
		line.Reason, line.PageReport = se.Page.Reason, se.Page
	}
	b.audit.line(line)
}

// refusedUnsent reports whether the AEAT refused the request before the
// firma.
func refusedUnsent(err error) bool {
	var se *sede.Error
	return errors.As(err, &se) && se.Code == sede.CodeRefused
}

// sedeError maps the errors of a request or a download.
func sedeError(err error, id string) *proto.Error {
	var (
		se *sede.Error
		e  *proto.Error
	)
	switch {
	case errors.As(err, &se) && se.Code == sede.CodeInvalidArgument:
		e = proto.Errorf(proto.CodeInvalidArgument, "%s", se.Message)
	case errors.As(err, &se) && se.Code == sede.CodeDenied:
		e = proto.Errorf(proto.CodeCertificateDenied, "the AEAT refused the certificate: %s", se.AEATMessage)
		e.AEATMessage = se.AEATMessage
	case errors.As(err, &se) && se.Code == sede.CodeRefused:
		e = proto.Errorf(proto.CodeCertificateRefused, "%s", se.Message)
		e.AEATMessage = se.AEATMessage
	case errors.As(err, &se) && se.Code == sede.CodeNotFound:
		e = proto.Errorf(proto.CodeNotFound, "%s", se.Message)
	case errors.As(err, &se) && se.Code == sede.CodeAEAT:
		e = proto.Errorf(proto.CodeAEATError, "%s", se.Message)
		e.AEATMessage, e.Detail, e.Step = se.AEATMessage, proto.DetailSedeErrorPage, sede.StepOf(err)
	case errors.As(err, &se):
		e = proto.Errorf(proto.CodeUnexpectedPage, "the Sede page is not as the broker knows it, so it stopped: %s", se.Message)
		e.AEATMessage, e.Detail, e.Step = se.AEATMessage, se.Code, sede.StepOf(err)
	case soap.StableCode(err) == aeat.CodeCertificateRefused:
		e = proto.Errorf(proto.CodeCertRejected, "the AEAT refused the certificate of the broker")
		e.Detail = aeat.CodeCertificateRefused
	case soap.StableCode(err) == aeat.CodeNotInPreproduction:
		e = notInPreproduction("certificate requests")
	case soap.StableCode(err) == aeat.CodeRedirect:
		e = proto.Errorf(proto.CodeUnexpectedPage, "the Sede sent the broker to a page it does not follow")
		e.Detail, e.Step = aeat.CodeRedirect, sede.StepOf(err)
	default:
		return aeatError(err, id)
	}
	e.ID = id
	return e
}

// certRecord is one request. CSV is the secret of the request.
type certRecord struct {
	Reference   string    `json:"reference"`
	Type        string    `json:"type"`
	Code        string    `json:"code"`
	RequestedAt time.Time `json:"requested_at"`
	CSV         string    `json:"csv"`
}

type certRecords struct {
	mu     sync.Mutex
	path   string // "": memory only
	loaded bool
	list   []certRecord
}

type certRecordsFile struct {
	Requests []certRecord `json:"requests"`
}

func newCertRecords(getenv func(string) string) *certRecords {
	state, _, _ := strings.Cut(getenv(EnvState), ":")
	if state == "" {
		return &certRecords{loaded: true}
	}
	return &certRecords{path: filepath.Join(state, CertificatesFile)}
}

func (c *certRecords) add(r certRecord, now time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.load(now); err != nil {
		return err
	}
	c.list = slices.DeleteFunc(c.list, func(o certRecord) bool { return o.Reference == r.Reference })
	c.list = append(c.list, r)
	return c.save()
}

func (c *certRecords) find(reference string, now time.Time) (certRecord, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.load(now); err != nil {
		return certRecord{}, false, err
	}
	i := slices.IndexFunc(c.list, func(r certRecord) bool { return r.Reference == reference })
	if i < 0 {
		return certRecord{}, false, nil
	}
	return c.list[i], true, nil
}

// load reads the file once and forgets the requests older than
// certificatesKeep.
func (c *certRecords) load(now time.Time) error {
	if !c.loaded {
		b, err := os.ReadFile(c.path)
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			return err
		default:
			var f certRecordsFile
			if err := json.Unmarshal(b, &f); err != nil {
				return fmt.Errorf("%s: %w", c.path, err)
			}
			c.list = f.Requests
		}
		c.loaded = true
	}
	c.list = slices.DeleteFunc(c.list, func(r certRecord) bool { return r.RequestedAt.Before(now.Add(-certificatesKeep)) })
	return nil
}

func (c *certRecords) save() error {
	if c.path == "" {
		return nil
	}
	b, err := json.Marshal(certRecordsFile{Requests: c.list})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(c.path), traceDirMode); err != nil {
		return err
	}
	tmp := c.path + ".tmp"
	if err := os.WriteFile(tmp, b, certificatesFileMode); err != nil {
		return err
	}
	return os.Rename(tmp, c.path)
}
