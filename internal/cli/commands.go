package cli

import (
	"fmt"
	"os"
	"os/signal"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/uesteibar/aeat-cli/internal/aeat"
	"github.com/uesteibar/aeat-cli/internal/broker"
	"github.com/uesteibar/aeat-cli/internal/client"
	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/style"
	"github.com/uesteibar/aeat-cli/internal/update"
	"github.com/uesteibar/aeat-cli/skills"
)

const (
	usageConnect   = "aeat connect ADDRESS"
	usageBrokerRun = "aeat broker run --config FILE"
	approveCommand = "sudo aeat callers approve %s"
	nextCommand    = "aeat notifications list --pending"
	connectCommand = "aeat connect "
)

func (r *runner) comparecerState(s string) string {
	if s == config.ComparecerOn {
		return r.t.ComparecerOn
	}
	return r.t.ComparecerOffState
}

func (r *runner) status(args []string) outcome {
	if o := r.exactArgs(args, 0, ""); o != nil {
		return *o
	}
	wait := r.startUpdateCheck()
	var st proto.StatusResult
	resp, perr := r.call(proto.VerbStatus, nil, &st)
	upd := wait()
	if perr != nil {
		return r.failed(perr, resp, "")
	}
	text := r.statusText(forScreen(st))
	if !r.json {
		if lines := r.noticeLines(upd); lines != nil {
			text += strings.Join(lines, "\n") + "\n"
		}
	}
	o := outcome{result: statusResult{StatusResult: st, Update: upd.Notice}, text: text, warnings: resp.Warnings}
	if !r.json && renewSoon(st.Certificate) {
		// The block says it, with the command that renews.
		o.warnings = slices.DeleteFunc(slices.Clone(o.warnings), func(w proto.Warning) bool {
			return w.Code == proto.WarningCertExpiring
		})
	}
	return o
}

// statusResult is the JSON result of aeat status: the answer of the
// broker, and the update notice of this CLI or null.
type statusResult struct {
	proto.StatusResult
	Update *update.Notice `json:"update"`
}

// renewSoon is when the broker warns that its certificate expires.
func renewSoon(c proto.Certificate) bool { return c.DaysLeft < proto.CertWarningDays }

// statusText heads with the state of the broker, its version and its
// environment; the test environment of the AEAT in bold. Then the
// certificate and the switches, the labels dim.
func (r *runner) statusText(st proto.StatusResult) string {
	t := r.t
	about := []string{brokerVersion(st.Version)}
	if r.target.Address != "" {
		about = append(about, r.target.Address)
	}
	head := r.out.Bold(t.BrokerRunning) + r.out.Dim(" · "+strings.Join(about, " · ")+" ·") + " "
	switch st.Environment {
	case string(aeat.Preproduction):
		head += r.out.Bold(t.EnvPreproduction)
	case string(aeat.Production):
		head += r.out.Dim(t.EnvProduction)
	case string(aeat.Dev):
		head += r.out.Dim(t.EnvDev)
	default:
		head += r.out.Dim(st.Environment)
	}
	c := st.Certificate
	expiry := sprintf(t.Expires, r.isoDate(c.NotAfter), r.lang.Days(c.DaysLeft))
	if c.DaysLeft < 0 {
		expiry = sprintf(t.Expired, r.isoDate(c.NotAfter))
	}
	issuer := r.out.Dim(c.Issuer + " · " + c.KeyType + " · ")
	if renewSoon(c) {
		issuer += r.out.Bold(expiry)
	} else {
		issuer += r.out.Dim(expiry)
	}
	caller := st.Caller
	// The broker does not say it (its JSON stays as it is): a caller on this
	// machine is checked here, as setup checked it (design, section 4).
	if r.target.Address == "" && r.canBecomeRoot(st.Caller) {
		caller += " " + r.out.Warn(t.CanBecomeRoot)
	}
	lines := []string{head, ""}
	lines = append(lines, r.out.KV([]style.Row{
		{Label: t.LabelCertificate, Value: holderName(c.HolderName)},
		{Value: issuer},
		{Label: t.LabelCaller, Value: caller},
		{Label: t.LabelComparecer, Value: r.comparecerState(st.Comparecer)},
		{Label: t.LabelCertificates, Value: r.comparecerState(st.Certificates)},
		{Label: t.LabelApproval, Value: r.approvalState(st.Approval)},
	})...)
	if renewSoon(c) {
		lines = append(lines, "", r.out.Hint(fixRenew))
	}
	return strings.Join(lines, "\n") + "\n"
}

// approvalState says how the broker authorizes the use of the key. An
// older broker does not say: it is the permanent one.
func (r *runner) approvalState(approval string) string {
	if approval == proto.ApprovalHuman {
		return r.t.ApprovalHuman
	}
	return r.t.ApprovalAgent
}

// lock asks the broker to forget the password it keeps for the caller.
func (r *runner) lock(args []string) outcome {
	if o := r.exactArgs(args, 0, ""); o != nil {
		return *o
	}
	var res proto.LockResult
	resp, perr := r.call(proto.VerbLock, nil, &res)
	if perr != nil {
		return r.failed(perr, resp, "")
	}
	text := r.t.LockNothing
	if res.Forgotten {
		text = r.t.LockForgot
	}
	return outcome{result: res, text: text + "\n", warnings: resp.Warnings}
}

// brokerVersion is v0.1.0 for a release and the name as it is for a build
// such as dev.
func brokerVersion(v string) string {
	if v != "" && v[0] >= '0' && v[0] <= '9' {
		return "v" + v
	}
	return v
}

// holderName joins the name and the masked NIF of a certificate subject,
// "NAME - NIF", with the separator of the text for people.
func holderName(s string) string {
	if i := strings.LastIndex(s, " - "); i >= 0 {
		return s[:i] + " · " + s[i+len(" - "):]
	}
	return s
}

func (r *runner) policy(args []string) outcome {
	if o := r.exactArgs(args, 0, ""); o != nil {
		return *o
	}
	var p proto.PolicyResult
	resp, perr := r.call(proto.VerbPolicy, nil, &p)
	if perr != nil {
		return r.failed(perr, resp, "")
	}
	t := r.t
	s := forScreen(p)
	download := s.Download
	if download == proto.DownloadOpenedOnly {
		download = t.DownloadOpenedOnly
	}
	rows := [][2]string{
		{t.LabelComparecer, r.comparecerState(s.Comparecer)},
		{t.LabelDownloads, download},
		{t.LabelRequests, sprintf(t.RequestsPerMinute, p.RequestsPerMinute)},
	}
	nifCheck := r.comparecerState(s.NIFCheck)
	if p.NIFCheck == config.NIFCheckOn {
		nifCheck += " · " + sprintf(t.NIFChecksLimits, p.NIFChecksPerHour, p.NIFChecksPerDay)
	}
	certificates := r.comparecerState(s.CertificatesRequest)
	if p.CertificatesRequest == config.CertificatesRequestOn {
		certificates += " · " + sprintf(t.CertificatesLimit, p.CertificatesPerDay)
	}
	rows = append(rows, [2]string{t.LabelNIFCheck, nifCheck}, [2]string{t.LabelCertificates, certificates})
	return outcome{result: p, text: r.policyText(rows, s.Verbs), warnings: resp.Warnings}
}

// policyText writes the switches as a key-value block; the verbs wrap in
// the value column.
func (r *runner) policyText(rows [][2]string, verbs []string) string {
	labelWidth := style.Width(r.t.LabelVerbs)
	for _, row := range rows {
		labelWidth = max(labelWidth, style.Width(row[0]))
	}
	valueWidth := 0
	if r.width > 0 {
		valueWidth = max(r.width-labelWidth-len(style.Gap), 1)
	}
	kv := make([]style.Row, 0, len(rows)+len(verbs))
	for _, row := range rows {
		kv = append(kv, style.Row{Label: row[0], Value: row[1]})
	}
	label := r.t.LabelVerbs
	for _, line := range style.Wrap(strings.Join(verbs, listSeparator), valueWidth, "") {
		kv = append(kv, style.Row{Label: label, Value: line})
		label = ""
	}
	return strings.Join(r.out.KV(kv), "\n") + "\n"
}

// agentGuide prints the agent skill. It needs no broker.
func (r *runner) agentGuide(args []string) outcome {
	if o := r.exactArgs(args, 0, ""); o != nil {
		return *o
	}
	return outcome{
		result: struct {
			Guide string `json:"guide"`
		}{skills.AEATNotifications},
		text: skills.AEATNotifications,
	}
}

func (r *runner) version(args []string) outcome {
	if o := r.exactArgs(args, 0, ""); o != nil {
		return *o
	}
	return outcome{
		result: struct {
			Version string `json:"version"`
		}{r.env.Version},
		text: "aeat " + r.env.Version + "\n",
	}
}

// connect asks a remote broker to accept the key of this user, and waits
// for the approval unless --no-wait.
func (r *runner) connect(args []string) outcome {
	if o := r.exactArgs(args, 1, usageConnect); o != nil {
		return *o
	}
	t := r.t
	host, err := r.env.Hostname()
	if err != nil {
		return r.failed(proto.Errorf(proto.CodeInternal, "hostname: %v", err), proto.Response{}, "")
	}
	// A full name too long for a caller name, as on cloud Macs, gives way
	// to its first label; a name that fits is kept, so no caller is renamed.
	if label, _, _ := strings.Cut(host, "."); !config.ValidNamePart(host) && label != "" {
		host = label
	}
	me, err := user.Current()
	if err != nil {
		return r.failed(proto.Errorf(proto.CodeInternal, "current user: %v", err), proto.Response{}, "")
	}
	dir := client.ConfigDir(r.env.Getenv)
	home, _ := os.UserHomeDir()
	if v := r.env.Getenv("HOME"); v != "" {
		home = v
	}
	private := func(s client.ConnectStatus) string {
		return sprintf(t.DirPrivate, tilde(dir, home), s.DirModeWas)
	}
	reached := func(s client.ConnectStatus) string {
		s = forScreen(s)
		out := r.out.OK(sprintf(t.Reached, s.Address)) + "\n"
		if s.DirModeWas != "" {
			out += resultIndent + r.out.Dim(private(s)) + "\n"
		}
		if s.KeyCreated {
			out += resultIndent + r.out.Dim(sprintf(t.KeyCreated, tilde(filepath.Join(dir, client.CallerKeyFile), home))) + "\n"
		}
		return out
	}
	request := func(s client.ConnectStatus) string {
		s = forScreen(s)
		return "\n" + sprintf(t.RequestCode, r.out.Bold(s.Code)) + "\n" + t.ApproveOn + "\n" +
			r.out.Hint(sprintf(approveCommand, s.Code)) + "\n\n"
	}
	approved := func(s client.ConnectStatus) string {
		s = forScreen(s)
		return r.out.OK(sprintf(t.Approved, s.Name)) + "\n\n" + r.out.Hint(nextCommand) + "\n"
	}
	// The code goes out as soon as it is known: the wait can be long.
	shown := false
	onCode := func(s client.ConnectStatus) {
		shown = true
		out := r.env.Stdout
		if r.json {
			out = r.env.Stderr
		}
		fmt.Fprint(out, reached(s)+request(s)+r.out.Dim(t.Waiting)+"\n")
	}
	st, perr := client.Connect(r.ctx, client.ConnectOptions{
		Dir: dir, Address: args[0], Host: host, User: me.Username,
		Wait: !r.line.has(flagNoWait), OnCode: onCode, Now: r.env.Now,
	})
	if perr != nil {
		r.target = client.Target{Address: st.Address}
		o := r.failed(perr, proto.Response{}, "")
		addr := st.Address
		if addr == "" {
			addr = args[0]
		}
		switch {
		case perr.Code == proto.CodeNotFound:
			o.lines = []string{t.ConnectExpired, sprintf(t.ConnectAgain, addr)}
			o.say, o.more, o.fix = strings.TrimPrefix(t.ConnectExpired, markFailed), nil, connectCommand+addr
		case r.ctx.Err() != nil:
			o.lines = []string{sprintf(t.ConnectStopped, addr)}
			o.say, o.more, o.fix = "", nil, ""
		}
		if st.DirModeWas != "" && !shown { // the error lines are the error message
			fmt.Fprintln(r.env.Stderr, r.out.OK(private(st)))
		}
		return o
	}
	var text string
	switch {
	case st.State != proto.EnrollApproved:
		text = reached(st) + request(st) + r.out.Warn(sprintf(t.NotYetApproved, style.Line(st.Address))) + "\n"
	case shown:
		text = approved(st)
	default:
		text = reached(st) + approved(st)
	}
	return outcome{result: st, text: text}
}

// tilde writes a path under home as ~/...
func tilde(path, home string) string {
	if home == "" {
		return path
	}
	if rel, err := filepath.Rel(home, path); err == nil && !strings.HasPrefix(rel, "..") {
		return filepath.Join("~", rel)
	}
	return path
}

// brokerRun runs the broker in the foreground until the context ends.
// SIGHUP reloads the configuration.
func (r *runner) brokerRun(args []string) outcome {
	if o := r.exactArgs(args, 0, usageBrokerRun); o != nil {
		return *o
	}
	path := r.flag(flagConfig)
	if path == "" {
		return r.missingArg(usageBrokerRun)
	}
	b, err := broker.New(broker.Options{
		ConfigPath: path, Getenv: r.env.Getenv, Audit: r.env.Stdout, Log: r.env.Stderr, Version: r.env.Version,
	})
	if err != nil {
		return r.failed(proto.Errorf(proto.CodeInternal, "%v", err), proto.Response{}, "")
	}
	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	defer signal.Stop(hup)
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			select {
			case <-hup:
				b.Reload() // it logs the outcome
			case <-stop:
				return
			}
		}
	}()
	if err := b.Run(r.ctx, nil); err != nil {
		return r.failed(proto.Errorf(proto.CodeInternal, "%v", err), proto.Response{}, "")
	}
	r.json = false
	return outcome{}
}
