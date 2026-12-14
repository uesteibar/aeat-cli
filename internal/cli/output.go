package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/sede"
	"github.com/uesteibar/aeat-cli/internal/setup"
	"github.com/uesteibar/aeat-cli/internal/soap"
	"github.com/uesteibar/aeat-cli/internal/style"
)

// Marks at the start of a line for people. JSON messages go without them.
const (
	markFailed  = "✗ "
	markWarning = "! "
	hintMark    = style.MarkNext + " "
)

// Commands that fix an error, in the hint line.
const (
	fixComparecerOn   = "sudo aeat config set notifications.comparecer on"
	fixCertificatesOn = "sudo aeat config set certificates.request on"
	fixNIFCheckOn     = "sudo aeat config set nif_check on"
	fixRenew          = "sudo aeat setup" // its menu replaces the certificate
	fixSetUp          = "sudo aeat setup"
	fixUninstall      = "sudo aeat uninstall"
	fixBrokerStatus   = "systemctl status aeat-broker"
	fixHelp           = "aeat --help"
	fixCallersAdd     = "sudo aeat callers add %s"
	fixConnect        = "aeat connect %s"
	fixComparecer     = "aeat notifications comparecer %s"
	fixDownload       = "aeat notifications download %s"
	fixCertificate    = "aeat certificates download %s"
	fixCommandHelp    = "%s --help"
)

// outcome is what a command produces, before it is printed.
type outcome struct {
	result   any    // the JSON result
	text     string // standard output for people
	err      *proto.Error
	lines    []string // err explained: the JSON message
	say      string   // err for people, one sentence; "": the first line
	more     []string // under say: what the AEAT answered, such as a refusal and its PDF
	fix      string   // what fixes err, a command or a few words, or ""
	warnings []proto.Warning
	exit     int // the exit code of a success; 0 unless the command says otherwise
}

// print writes the outcome: with --json one response on standard output;
// otherwise the text on standard output, and errors and warnings on
// standard error, the warning last.
func (r *runner) print(o outcome) {
	warnings := r.localWarnings(o.warnings)
	r.exit = o.exit
	if o.err != nil {
		r.exit = exitCode(o.err.Code)
	}
	if r.json {
		r.printJSON(o, warnings)
		return
	}
	if o.err == nil {
		io.WriteString(r.env.Stdout, r.safe(r.out, o.text))
	} else {
		for _, l := range r.errorLines(o) {
			fmt.Fprintln(r.env.Stderr, r.safe(r.errs, l))
		}
	}
	for _, w := range warnings {
		fmt.Fprintln(r.env.Stderr, r.safe(r.errs, r.errs.Warn(style.Line(w.Message))))
	}
}

// errorLines is an error for people: ✗ and one sentence, then the command
// that fixes it. An outcome without a short form shows its lines.
func (r *runner) errorLines(o outcome) []string {
	if o.say == "" {
		if len(o.lines) == 0 {
			return nil
		}
		lines := append([]string(nil), o.lines...)
		if first, ok := strings.CutPrefix(lines[0], markFailed); ok {
			lines[0] = r.errs.Fail(first)
		}
		return lines
	}
	lines := []string{r.errs.Fail(o.say)}
	for _, l := range o.more {
		lines = append(lines, resultIndent+l)
	}
	if o.fix != "" {
		lines = append(lines, r.errs.Hint(o.fix))
	}
	return lines
}

// safe makes text safe for its terminal: the escape codes of its Style
// stay, every other control character goes.
func (r *runner) safe(s style.Style, text string) string {
	if s.On() {
		return style.KeepStyles(text)
	}
	return style.Clean(text)
}

func (r *runner) printJSON(o outcome, warnings []proto.Warning) {
	resp := proto.Response{V: proto.Version, OK: o.err == nil, Warnings: warnings}
	if o.err != nil {
		e := *o.err
		e.Message = message(o.lines)
		resp.Error = &e
	}
	// An error may carry a result too: a denial does.
	if o.err == nil || o.result != nil {
		b, err := json.Marshal(o.result)
		if err != nil {
			r.exit = proto.ExitCode(proto.CodeInternal)
			resp = proto.Response{V: proto.Version, Error: proto.Errorf(proto.CodeInternal, "encode the result: %v", err)}
		}
		resp.Result = b
	}
	enc := json.NewEncoder(r.env.Stdout)
	enc.SetEscapeHTML(false)
	enc.Encode(resp)
}

// message is the error message of the JSON response: the lines for people,
// without the mark.
func message(lines []string) string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = strings.TrimPrefix(l, markFailed)
	}
	return strings.Join(out, "\n")
}

func writeLines(w io.Writer, lines []string) {
	for _, l := range lines {
		fmt.Fprintln(w, l)
	}
}

func sprintf(format string, args ...any) string { return fmt.Sprintf(format, args...) }

// localWarnings translates the warnings of the broker.
func (r *runner) localWarnings(ws []proto.Warning) []proto.Warning {
	out := make([]proto.Warning, 0, len(ws))
	for _, w := range ws {
		if w.Code == proto.WarningCertExpiring && w.DaysLeft != nil {
			if day, err := time.ParseInLocation(time.DateOnly, w.NotAfter, soap.Madrid); err == nil {
				if *w.DaysLeft < 0 {
					w.Message = sprintf(r.t.CertExpired, r.lang.Date(day))
				} else {
					w.Message = sprintf(r.t.CertExpiring, r.lang.Date(day), r.lang.Days(*w.DaysLeft))
				}
				w.Message = strings.TrimPrefix(w.Message, markWarning)
			}
		}
		out = append(out, w)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// failed turns an error of the client or the broker into an outcome. id is
// the item the command was about, or "".
func (r *runner) failed(e *proto.Error, resp proto.Response, id string) outcome {
	f := r.explained(e, id)
	return outcome{err: e, lines: f.lines, say: f.say, more: f.more, fix: f.fix, warnings: resp.Warnings}
}

// failure is an error explained twice: the lines of the JSON message,
// which an agent reads and which do not change, and the short form for
// people.
type failure struct {
	lines []string
	say   string   // one sentence without the mark
	more  []string // under say
	fix   string   // a command or a few words, or ""
}

// explain says what an error means and what to do, in the language of the
// user: the lines of the JSON message.
func (r *runner) explain(e *proto.Error, id string) []string {
	return r.explained(e, id).lines
}

// explained explains an error for the JSON message and for people. The
// fields of the error come from the broker or the AEAT: they enter the
// lines on one line and without escape codes.
func (r *runner) explained(e *proto.Error, id string) failure {
	shown := forScreen(*e)
	f := r.explainLines(&shown, id)
	if f.say == "" && len(f.lines) > 0 {
		f.say = strings.TrimPrefix(f.lines[0], markFailed)
	}
	return f
}

func (r *runner) explainLines(e *proto.Error, id string) failure {
	t := r.t
	if e.ID != "" {
		id = e.ID
	}
	addr := r.target.Address
	lines := func(l ...string) failure { return failure{lines: l} }
	with := func(first string) failure { return lines(first + " " + e.Message) }
	fixed := func(fix string, l ...string) failure { return failure{lines: l, fix: fix} }
	if text, ok := setup.KeyText(t, e); ok {
		return lines(text)
	}
	switch e.Detail {
	case proto.DetailFutureDate:
		return lines(t.FutureDate)
	case proto.DetailDatesReversed:
		return lines(t.DatesReversed)
	case proto.DetailRangeTooLong:
		return lines(sprintf(t.RangeTooLong, soap.MaxRangeDays))
	}
	switch e.Code {
	case proto.CodeNotCaller:
		if addr != "" {
			return fixed(sprintf(fixConnect, addr), sprintf(t.NotCallerKey, proto.ShortFingerprint(e.Caller), addr), sprintf(t.NotCallerKeyHint, addr))
		}
		return fixed(sprintf(fixCallersAdd, e.Caller), sprintf(t.NotCaller, e.Caller), sprintf(t.NotCallerHint, e.Caller))
	case proto.CodeSessionNeedsGroup:
		// The fix is not a command: newgrp asks for a group password on
		// some machines. Only a new login gets the group everywhere.
		next, hint := t.SessionNeedsGroupNext, t.SessionNeedsGroupHint
		if r.goos() == setup.OSDarwin {
			next, hint = t.SessionMacNext, t.SessionMacHint
		}
		return fixed(next, sprintf(t.SessionNeedsGroup, config.CallerGroup), hint)
	case proto.CodeBrokerDown:
		if addr != "" {
			return lines(sprintf(t.BrokerDownRemote, addr), t.BrokerDownRemoteHint)
		}
		return fixed(fixBrokerStatus, t.BrokerDown, t.BrokerDownHint)
	case proto.CodeNotSetUp:
		if e.Detail == proto.DetailNoBroker {
			return fixed(fixSetUp, t.NotSetUp, t.NotSetUpSetup, t.NotSetUpConnect)
		}
		return with(t.ConfigBroken)
	case proto.CodeBrokerUntrusted:
		return with(t.Untrusted)
	case proto.CodeComparecerOff:
		return fixed(fixComparecerOn, t.ComparecerOff, t.ComparecerExplain, t.ComparecerAdmin)
	case proto.CodeCertificatesRequestOff:
		f := fixed(fixCertificatesOn, t.CertificatesOff, t.CertificatesAdmin)
		f.say = t.CertificatesOffSay
		return f
	case proto.CodeCertificateRefused:
		f := lines(sprintf(t.CertificateNotIssued, e.AEATMessage), t.CertificateNotSent)
		f.more = []string{r.errs.Dim(t.CertificateNotSent)}
		return f
	case proto.CodeNotOpened:
		if e.Comparecer == config.ComparecerOff {
			f := fixed(fixComparecerOn, t.NotOpened, t.NotOpenedOff, t.ComparecerAdmin)
			f.say = t.NotOpenedOffSay
			return f
		}
		return fixed(sprintf(fixComparecer, id), t.NotOpened, sprintf(t.NotOpenedHint, id))
	case proto.CodeAlreadyOpened:
		l := []string{t.AlreadyOpened}
		if e.AEATCode != "" {
			l = append(l, sprintf(t.AlreadyOpenedAEAT, e.AEATCode))
		}
		return fixed(sprintf(fixDownload, id), append(l, sprintf(t.DownloadHint, id))...)
	case proto.CodeNotNotification:
		return fixed(sprintf(fixDownload, id), sprintf(t.NotANotification, id), sprintf(t.DownloadHint, id))
	case proto.CodeNotFound:
		if e.Detail == soap.CodeReceiptNotFound {
			return lines(t.ReceiptNoCSV)
		}
		if id != "" && r.cmd.path == commandDeclarationsReceipt {
			return lines(sprintf(t.NotFoundReceipt, id))
		}
		if id != "" && r.cmd.path == commandCertificatesDownload {
			return lines(sprintf(t.NotFoundCertificate, id))
		}
		if id != "" {
			return lines(sprintf(t.NotFoundItem, id))
		}
		return with(t.NotFound)
	case proto.CodeRateLimited:
		when := e.RetryAt
		if at, ok := madrid(e.RetryAt); ok {
			when = r.lang.Date(at) + " " + at.Format("15:04")
		}
		switch e.Detail {
		case proto.DetailNIFChecks:
			return lines(sprintf(t.NIFChecksSpent, when))
		case proto.DetailCertificates:
			return lines(sprintf(t.CertificatesSpent, proto.CertificatesPerDay, when))
		}
		return lines(sprintf(t.RateLimited, e.RetryAfterSeconds))
	case proto.CodeNotAllowed:
		if e.Detail == proto.DetailNIFChecks {
			return fixed(fixNIFCheckOn, t.NIFCheckOff, t.NIFCheckAdmin)
		}
		return with(sprintf(t.OtherError, e.Code))
	case proto.CodeNotInPreproduction:
		return lines(t.NotInPreproduction)
	case proto.CodeApprovalRequired:
		return fixed(t.ApprovalRunYourself, t.ApprovalNoTerminal, t.ApprovalAgentHint)
	case proto.CodeApprovalWrong:
		return lines(t.ApprovalWrong, t.ApprovalWrongHint)
	case proto.CodeTPMLockedOut:
		if e.RetryAfterSeconds > 0 {
			return lines(t.TPMLockedOut, sprintf(t.TPMLockedWait, (e.RetryAfterSeconds+59)/60))
		}
		return lines(t.TPMLockedOut)
	case proto.CodeCensusNameMismatch:
		return fixed(hintCommand(t.CensusMismatchHint), t.CensusMismatch, t.CensusMismatchHint)
	case proto.CodeModelNotSupported:
		return lines(t.ModelNotSupported)
	case proto.CodeUnexpected:
		return with(t.Unexpected)
	case proto.CodeUnexpectedPage:
		if f, ok := r.stopped(e); ok {
			return f
		}
		l := []string{t.UnexpectedPage}
		if e.AEATMessage != "" {
			l = append(l, sprintf(t.AEATSays, e.AEATMessage))
		}
		return lines(append(l, t.UnexpectedPageCheck)...)
	case proto.CodeAEATError:
		if e.Detail == proto.DetailSedeErrorPage {
			if f, ok := r.stopped(e); ok {
				return f
			}
		}
		if e.AEATCode != "" {
			return lines(sprintf(t.AEATError, e.AEATCode, e.AEATMessage))
		}
		return lines(sprintf(t.AEATErrorDetail, e.Detail))
	case proto.CodeAEATUnreachable:
		if e.Detail == proto.DetailTimeout {
			return lines(t.AEATTimeout, t.TryLater)
		}
		return lines(t.AEATNetwork, t.TryLater)
	case proto.CodeCertRejected:
		if e.Detail == soap.CodeCertificateRevoked {
			return fixed(fixRenew, t.CertRevoked, t.RenewHint)
		}
		return fixed(fixRenew, t.CertRejected, t.RenewHint)
	case proto.CodeInvalidArgument:
		return with(t.InvalidArgument)
	case proto.CodeInternal:
		return with(t.Internal)
	}
	return with(sprintf(t.OtherError, e.Code))
}

// stopped explains an unknown Sede page, or the error page of the Sede, by
// its step: what was sent and what to do. It reports false without a step it
// knows.
func (r *runner) stopped(e *proto.Error) (failure, bool) {
	t := r.t
	var name, say string
	sent := true
	switch e.Step {
	case sede.StepForm:
		name, sent = t.StepForm, false
	case sede.StepReview:
		name, sent = t.StepReview, false
	case sede.StepAnswer:
		name = t.StepAnswer
	case sede.StepStatus:
		name = t.StepStatus
	case sede.StepCollect:
		name = t.StepCollect
	default:
		return failure{}, false
	}
	say = sprintf(t.UnexpectedPageUnsent, name)
	if sent {
		say = sprintf(t.UnexpectedPageSent, name)
	}
	if e.Code == proto.CodeAEATError {
		say = sprintf(t.SedeErrorPage, name)
	}
	f := failure{lines: []string{say}, say: strings.TrimPrefix(say, markFailed)}
	add := func(line string) {
		f.lines = append(f.lines, line)
		f.more = append(f.more, r.errs.Dim(line))
	}
	if e.AEATMessage != "" {
		add(sprintf(t.AEATSays, e.AEATMessage))
	}
	switch {
	case !sent:
	case validReference(e.ID):
		f.fix = sprintf(fixCertificate, e.ID)
		f.lines = append(f.lines, hintMark+f.fix)
	default:
		add(t.UnexpectedPageRegistered)
	}
	return f, true
}

// hintCommand is the command at the end of a hint line of the catalog
// ("… with: COMMAND"), which holds a placeholder in the user's language.
func hintCommand(line string) string {
	_, command, _ := strings.Cut(line, ": ")
	return command
}
