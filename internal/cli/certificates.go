package cli

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/sede"
	"github.com/uesteibar/aeat-cli/internal/soap"
	"github.com/uesteibar/aeat-cli/internal/style"
)

const (
	commandCertificatesRequest  = "certificates request"
	commandCertificatesDownload = "certificates download"

	usageCertificatesRequest  = "aeat certificates request TYPE [flags] [--out DIR]"
	usageCertificatesDownload = "aeat certificates download REFERENCE [--type TYPE] [--date YYYY-MM-DD] [--out DIR]"

	// certificateFileDay is the day in the name of a certificate file.
	certificateFileDay = "20060102"
	// certificateFileToday ends the name of a certificate that the AEAT gave
	// again: it has no reference.
	certificateFileToday = "today"
	// certificateFileDenied ends the name of the PDF of a denial.
	certificateFileDenied = "-denegado"

	// valueBar separates the values a flag of a certificate type takes.
	valueBar = "|"
)

var (
	certificatesRequestFlags = []string{flagOut, flagPurpose, flagYear, flagModel, flagCountry, flagEUCountry,
		flagEpigrafe, flagSection, flagHistory, flagNoRecipients, flagContractorNIF, flagContractorName}
	certificatesDownloadFlags = []string{flagOut, flagType, flagDate}
)

// certificateFile is the result of certificates request and download for
// --json. file is absent while the certificate is pending.
type certificateFile struct {
	Type        string `json:"type"`
	Code        string `json:"code"`
	Reference   string `json:"reference"`
	RequestedAt string `json:"requested_at"`
	Office      string `json:"office"`
	CSV         string `json:"csv,omitempty"`
	Status      string `json:"status"`
	File        string `json:"file,omitempty"`
	// Reused: the AEAT gave the certificate of an earlier request of the
	// day; reference and requested_at are empty.
	Reused bool `json:"reused,omitempty"`
	// Result is "denied" on a denial, the one case with a result beside an
	// error.
	Result string `json:"result,omitempty"`
}

// certificatesRequest asks the broker for a certificate of the holder and
// saves its PDF as TYPE-YYYYMMDD-REFERENCE.pdf. The broker checks the
// arguments: it holds the table of what each form takes.
func (r *runner) certificatesRequest(args []string) outcome {
	if o := r.exactArgs(args, 1, usageCertificatesRequest); o != nil {
		return *o
	}
	dir, bad := r.outDir()
	if bad != nil {
		return *bad
	}
	a := proto.CertificateRequestArgs{
		Type:           args[0],
		Purpose:        r.flag(flagPurpose),
		Year:           r.flag(flagYear),
		Model:          r.flag(flagModel),
		Country:        r.flag(flagCountry),
		EUCountry:      r.flag(flagEUCountry),
		Epigrafe:       r.flag(flagEpigrafe),
		Section:        r.flag(flagSection),
		History:        r.line.has(flagHistory),
		NoRecipients:   r.line.has(flagNoRecipients),
		ContractorNIF:  r.flag(flagContractorNIF),
		ContractorName: r.flag(flagContractorName),
	}
	var res proto.CertificateResult
	resp, perr := r.call(proto.VerbCertificatesRequest, a, &res)
	if perr != nil {
		return r.certificateFailed(perr, resp, a.Type)
	}
	return r.certificateSaved(dir, res, resp)
}

// certificatesDownload collects the PDF of a request the broker made
// before. It reads only.
func (r *runner) certificatesDownload(args []string) outcome {
	if o := r.exactArgs(args, 1, usageCertificatesDownload); o != nil {
		return *o
	}
	date := r.flag(flagDate)
	if date != "" {
		if _, err := time.Parse(time.DateOnly, date); err != nil {
			return r.usage(r.t.BadDate, flagDate, date)
		}
	}
	dir, bad := r.outDir()
	if bad != nil {
		return *bad
	}
	a := proto.CertificateDownloadArgs{Reference: args[0], Type: r.flag(flagType), Date: date}
	var res proto.CertificateResult
	resp, perr := r.call(proto.VerbCertificatesDownload, a, &res)
	if perr != nil {
		return r.certificateFailed(perr, resp, a.Type)
	}
	return r.certificateSaved(dir, res, resp)
}

// certificateSaved saves the PDF of an answer, if any, and reports it. A
// refusal is a document too: it is saved, then reported as
// certificate_denied.
func (r *runner) certificateSaved(dir string, res proto.CertificateResult, resp proto.Response) outcome {
	t := r.t
	if res.Reused {
		return r.certificateReused(dir, res, resp)
	}
	at, ok := madrid(res.RequestedAt)
	if !ok || !validReference(res.Reference) || !typeName.MatchString(res.Type) {
		return r.failed(proto.Errorf(proto.CodeUnexpected, "the broker answered a certificate without a reference or a time"), resp, res.Reference)
	}
	out := certificateFile{Type: res.Type, Code: res.Code, Reference: res.Reference,
		RequestedAt: res.RequestedAt, Office: res.Office, CSV: res.CSV, Status: res.Status}
	if len(res.Document) > 0 {
		out.File = certificatePath(dir, res, at, res.Reference)
		if exists(out.File) {
			o := r.fileExists(out.File)
			o.fix = hintCommand(sprintf(t.CertificateAgain, res.Reference))
			o.lines = append(o.lines, sprintf(t.CertificateAgain, res.Reference))
			return o
		}
		if err := writeNew(out.File, res.Document); err != nil {
			return r.failed(proto.Errorf(proto.CodeInternal, "write the file: %v", err), resp, res.Reference)
		}
	}
	switch res.Status {
	case proto.CertificateDenied:
		return r.certificateDenied(out, res.Reason, resp)
	case proto.CertificatePending:
		text := r.out.Warn(r.out.Bold(t.CertificatePending)+r.out.Dim(" · "+sprintf(t.CertificatePendingRef, res.Reference))) + "\n" +
			r.out.Hint(sprintf(certificateLater, res.Reference, res.Type)) + "\n"
		return outcome{result: out, text: text, warnings: resp.Warnings}
	case proto.CertificateIssued:
		if out.File == "" {
			return r.failed(proto.Errorf(proto.CodeUnexpected, "the broker answered an issued certificate without its PDF"), resp, res.Reference)
		}
		s := forScreen(res)
		lines := []string{r.out.OK(r.out.Bold(sprintf(t.CertificateSaved, s.Type)) + r.out.Dim(" · "+s.Code))}
		rows := []style.Row{{Label: t.LabelReference, Value: s.Reference}}
		if s.Office != "" {
			rows = append(rows, style.Row{Label: t.LabelOffice, Value: s.Office})
		}
		for _, l := range append(r.out.KV(rows), r.shownPath(out.File)) {
			lines = append(lines, resultIndent+l)
		}
		return outcome{result: out, text: strings.Join(lines, "\n") + "\n", warnings: resp.Warnings}
	}
	return r.failed(proto.Errorf(proto.CodeUnexpected, "the broker answered the state %q", res.Status), resp, res.Reference)
}

// certificateReused saves the certificate of an earlier request of the day,
// which the AEAT gave again: it has no reference and no moment.
func (r *runner) certificateReused(dir string, res proto.CertificateResult, resp proto.Response) outcome {
	answered := res.Status == proto.CertificateIssued || res.Status == proto.CertificateDenied
	if !answered || len(res.Document) == 0 || !typeName.MatchString(res.Type) {
		return r.failed(proto.Errorf(proto.CodeUnexpected, "the broker answered an earlier certificate without its PDF"), resp, "")
	}
	out := certificateFile{Type: res.Type, Code: res.Code, CSV: res.CSV, Status: res.Status, Reused: true,
		File: certificatePath(dir, res, r.env.Now().In(soap.Madrid), certificateFileToday)}
	if exists(out.File) {
		return r.fileExists(out.File)
	}
	if err := writeNew(out.File, res.Document); err != nil {
		return r.failed(proto.Errorf(proto.CodeInternal, "write the file: %v", err), resp, "")
	}
	if res.Status == proto.CertificateDenied {
		return r.certificateDenied(out, res.Reason, resp)
	}
	text := r.out.OK(r.out.Bold(r.t.CertificateReused)) + "\n" + resultIndent + r.shownPath(out.File) + "\n"
	return outcome{result: out, text: text, warnings: resp.Warnings}
}

// certificatePath is the file of the PDF of res in dir: its type, its day
// and name, the reference or certificateFileToday.
func certificatePath(dir string, res proto.CertificateResult, day time.Time, name string) string {
	if res.Status == proto.CertificateDenied {
		name += certificateFileDenied
	}
	return filepath.Join(dir, fmt.Sprintf("%s-%s-%s.pdf", res.Type, day.Format(certificateFileDay), name))
}

// certificateDenied reports a denial whose PDF, if any, is saved. It is an
// error of the AEAT with its result beside it: the reason is in the PDF,
// and reason is empty unless a page of the AEAT said it too.
func (r *runner) certificateDenied(out certificateFile, reason string, resp proto.Response) outcome {
	t := r.t
	out.Result = proto.CertificateDenied
	e := proto.Errorf(proto.CodeCertificateDenied, "%s", reason)
	e.ID, e.AEATMessage = out.Reference, reason
	first := sprintf(t.CertificateDeniedSay, out.Type)
	say := strings.TrimPrefix(first, markFailed)
	if out.Reference != "" {
		ref := " · " + sprintf(t.CertificatePendingRef, out.Reference)
		first, say = first+ref, say+r.errs.Dim(ref)
	}
	lines := []string{first}
	var more []string
	if reason != "" {
		lines = append(lines, style.Line(reason))
		more = append(more, style.Line(reason))
	}
	if out.File != "" {
		lines = append(lines, sprintf(t.CertificateDeniedFile, out.File))
		more = append(more, sprintf(t.CertificateDeniedFile, r.shownPath(out.File)))
	}
	return outcome{result: out, err: e, lines: lines, say: say, more: more, warnings: resp.Warnings}
}

// certificateFailed explains an error of the broker; a refusal without a
// reference names the type and the reason of the AEAT.
func (r *runner) certificateFailed(e *proto.Error, resp proto.Response, typ string) outcome {
	if e.Code == proto.CodeCertificateDenied {
		o := r.refused(e, resp, typ, e.AEATMessage)
		o.lines = []string{sprintf(r.t.CertificateDenied, typ, e.AEATMessage)}
		return o
	}
	return r.failed(e, resp, "")
}

// certificateLater is the hint of a request the AEAT has not issued yet.
const certificateLater = "aeat certificates download %s --type %s"

// refused is a refusal of the AEAT for people: Denegado and the type, then
// its reason as the AEAT wrote it.
func (r *runner) refused(e *proto.Error, resp proto.Response, typ, reason string) outcome {
	return outcome{
		err:      e,
		say:      r.errs.Bold(r.t.CertificateRefused) + r.errs.Dim(" · "+typ),
		more:     []string{style.Line(reason)},
		warnings: resp.Warnings,
	}
}

// typeName is the shape of a certificate type, which names the
// saved file: the broker's answer is checked against it.
var typeName = regexp.MustCompile(`^[a-z0-9-]+$`)

// validReference keeps the reference of the broker out of a path.
func validReference(s string) bool {
	if s == "" || len(s) > 40 {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z') {
			return false
		}
	}
	return true
}

// certificateTypes is the result of certificates types for --json.
type certificateTypes struct {
	Types []certificateType `json:"types"`
}

type certificateType struct {
	Name  string            `json:"name"`
	Code  string            `json:"code"`
	Help  string            `json:"help"`
	Flags []certificateFlag `json:"flags"`
}

type certificateFlag struct {
	Flag     string   `json:"flag"`
	Required bool     `json:"required"`
	Boolean  bool     `json:"boolean,omitempty"`
	Values   []string `json:"values,omitempty"`
	Help     string   `json:"help"`
}

// certificatesTypes lists the certificates and their flags, from the table
// of the CLI: it needs no broker. The JSON and the flags stay in English,
// as help is; the text says what each type shows in the language asked.
func (r *runner) certificatesTypes(args []string) outcome {
	if o := r.exactArgs(args, 0, "aeat certificates types"); o != nil {
		return *o
	}
	res := certificateTypes{Types: []certificateType{}}
	longest := 0
	for _, ty := range sede.Types {
		longest = max(longest, style.Width(ty.Name))
	}
	lines := []string{r.out.Bold(sprintf(r.t.CertificateTypes, len(sede.Types))), ""}
	for _, ty := range sede.Types {
		ct := certificateType{Name: ty.Name, Code: ty.Code, Help: ty.Help, Flags: []certificateFlag{}}
		var flags []string
		for _, p := range ty.Flags() {
			f := certificateFlag{Flag: "--" + p.Flag, Required: p.Required, Boolean: p.Bool, Values: p.Values(), Help: p.Help}
			ct.Flags = append(ct.Flags, f)
			s := f.Flag
			switch {
			case len(f.Values) > 0:
				s += " " + strings.Join(f.Values, valueBar)
			case !f.Boolean:
				s += " " + strings.ToUpper(strings.ReplaceAll(p.Flag, "-", "_"))
			}
			if !f.Required {
				s = "[" + s + "]"
			}
			flags = append(flags, s)
		}
		res.Types = append(res.Types, ct)
		// The type, then what it shows cut to the width, then its flags
		// dim and wrapped: no table column could hold them at 60.
		name := ty.Name + strings.Repeat(" ", longest-style.Width(ty.Name)) + style.Gap
		help := r.lang.CertificateType(ty.Name, ty.Help)
		if r.width > 0 {
			help = style.Cut(help, max(r.width-len(name), 1))
		}
		lines = append(lines, name+help)
		// A list of values may break after a bar: no value has a space.
		breakable := strings.ReplaceAll(strings.Join(flags, " "), valueBar, valueBar+" ")
		for _, l := range style.Wrap(breakable, r.width, strings.Repeat(" ", len(name))) {
			lines = append(lines, r.out.Dim(strings.ReplaceAll(l, valueBar+" ", valueBar)))
		}
	}
	return outcome{result: res, text: strings.Join(lines, "\n") + "\n"}
}
