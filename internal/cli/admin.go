package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/uesteibar/aeat-cli/internal/aeat"
	"github.com/uesteibar/aeat-cli/internal/client"
	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/i18n"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/setup"
	"github.com/uesteibar/aeat-cli/internal/style"
	"github.com/uesteibar/aeat-cli/internal/system"
)

const (
	usageConfigSet      = "aeat config set KEY VALUE"
	usageCallersAdd     = "aeat callers add USER"
	usageCallersRemove  = "aeat callers remove NAME"
	usageCallersApprove = "aeat callers approve CODE"
	expiryLayout        = "15:04"
	// exitInterrupted is the exit code of a run stopped with Ctrl-C.
	exitInterrupted = 130
)

// setupFlags answer the questions of setup. Any of them makes a scripted
// run, which does not ask the language.
var setupFlags = []string{
	flagCert, flagHere, flagDedicated, flagListen, flagCaller, flagAllUsers, flagComparecer,
	flagCertificates, flagYesDeleteCert, flagNoTPM, flagAcceptRootRisk, flagUpdate, flagTPMKey, flagApproval,
}

// tpmKeyAlone are the flags of setup that --tpm-key refuses: the move
// asks nothing and changes nothing but the place of the key.
var tpmKeyAlone = slices.Concat(setupFlags, devFlags, []string{flagEnv, flagCensusName})

// updateAlone are the flags of setup that --update refuses: an update
// changes no answer of the installation. --certificates is the exception:
// it answers the one question that an installation from before the
// certificates switch has no answer to.
var updateAlone = slices.DeleteFunc(slices.Concat(setupFlags, devFlags, []string{flagEnv, flagCensusName}),
	func(f string) bool { return f == flagCertificates })

// adminExit adds the codes of setup to the exit codes of proto.
var adminExit = map[string]int{
	setup.CodeDeclined:    proto.ExitDenied,
	setup.CodeInterrupted: exitInterrupted,
	// aeat update.
	setup.CodeInvalidRelease: proto.ExitUsage,
	setup.CodeUnverified:     proto.ExitInternal,
	setup.CodeRolledBack:     proto.ExitInternal,
	setup.CodeNotAuthorized:  proto.ExitInternal,
}

func exitCode(code string) int {
	if c, ok := adminExit[code]; ok {
		return c
	}
	return proto.ExitCode(code)
}

// callersResult is the JSON result of the callers commands.
type callersResult struct {
	AllUsers bool                   `json:"all_users"`
	Local    []string               `json:"local"`
	Remote   []remoteCaller         `json:"remote"`
	Pending  []proto.PendingRequest `json:"pending,omitempty"`
	// Held counts unfinished requests that hold places, and
	// HeldExpiresAt says when the first frees its place.
	Held          int    `json:"held,omitempty"`
	HeldExpiresAt string `json:"held_expires_at,omitempty"`
}

type remoteCaller struct {
	Name        string `json:"name"`
	Fingerprint string `json:"fingerprint"`
	Approved    string `json:"approved"`
}

// setupResult is the JSON result of aeat setup.
type setupResult struct {
	Comparecer string `json:"comparecer"`
	callersResult
}

// admin is one run of an admin command, as root.
type admin struct {
	r  *runner
	ui *lineUI
	d  setup.Deps
	o  setup.Options
}

// asRoot refuses without root, then runs the command with the machine and
// a screen. run returns the JSON result; the screen already showed the
// text.
func (r *runner) asRoot(run func(a *admin) (any, error)) outcome {
	if r.euid() != 0 {
		return outcome{
			err:   &proto.Error{Code: proto.CodeNotAdmin},
			lines: []string{markFailed + sprintf(r.lang.S().NeedRoot, "aeat "+r.cmd.path)},
		}
	}
	return r.onMachine(run)
}

// onMachine runs an engine command with the machine and a screen, as
// root or not.
func (r *runner) onMachine(run func(a *admin) (any, error)) outcome {
	ui := &lineUI{out: r.env.Stdout, errOut: r.env.Stderr, t: r.lang.S()}
	if r.json {
		ui.out = r.env.Stderr
	}
	open := r.env.TTY
	if open == nil {
		open = openTTY
	}
	if f, err := open(); err == nil {
		defer f.Close()
		ui.in, ui.prompt, ui.tty = f, f, f
	}
	d, err := r.machine()
	if err != nil {
		return r.failed(proto.Errorf(proto.CodeInternal, "%v", err), proto.Response{}, "")
	}
	d.UI = ui
	a := &admin{r: r, ui: ui, d: d, o: setup.Options{Lang: r.lang, Interactive: ui.in != nil}}
	result, err := run(a)
	if err != nil {
		return a.failed(err)
	}
	return outcome{result: result}
}

// machine is this machine, unless the environment gives another one.
func (r *runner) euid() int {
	if r.env.Euid != nil {
		return r.env.Euid()
	}
	return os.Geteuid()
}

// canBecomeRoot reads the groups of a local user, as setup does before it
// lets the person allow such a caller. Without root, it cannot see sudo.
func (r *runner) canBecomeRoot(name string) bool {
	if r.env.CanBecomeRoot != nil {
		return r.env.CanBecomeRoot(r.ctx, name)
	}
	u, ok, err := system.LookupUser(name)
	if err != nil || !ok {
		return false
	}
	return setup.Local{Host: system.Local()}.GroupRisk(r.ctx, u).Exposed()
}

func (r *runner) machine() (setup.Deps, error) {
	if r.env.Admin != nil {
		d := r.env.Admin()
		if d.Now == nil {
			d.Now = r.env.Now
		}
		return d, nil
	}
	bin, err := os.Executable()
	if err != nil {
		return setup.Deps{}, fmt.Errorf("find the aeat binary: %w", err)
	}
	return setup.Deps{
		Machine: setup.Local{Host: system.Local()}, Run: system.Exec{}, Broker: setup.Admin(),
		Binary: bin, Now: r.env.Now, TPM: setup.LocalTPM(os.Getenv),
	}, nil
}

// failed turns an error of the engine into an outcome. The screen showed
// the failed lines already; with --json they are the message.
func (a *admin) failed(err error) outcome {
	var se *setup.Error
	if !errors.As(err, &se) {
		return a.r.failed(proto.Errorf(proto.CodeInternal, "%v", err), proto.Response{}, "")
	}
	o := outcome{err: &proto.Error{Code: se.Code}}
	if a.r.json {
		o.lines = a.ui.failed
		if len(o.lines) == 0 {
			o.lines = []string{err.Error()}
		}
	}
	return o
}

// settings reads the configuration of the installed broker.
func (a *admin) settings() (config.Settings, error) {
	data, err := os.ReadFile(filepath.Join(a.d.Root, setup.ConfigPath))
	switch {
	case errors.Is(err, os.ErrNotExist):
		a.ui.Show(setup.Event{Kind: setup.KindLine, Mark: setup.MarkFailed, Text: a.o.Lang.S().NotSetUp})
		return config.Settings{}, &setup.Error{Code: proto.CodeNotSetUp, Err: err}
	case err != nil:
		return config.Settings{}, err
	}
	return config.ReadSettings(data)
}

func callersOf(st config.Settings) callersResult {
	c := callersResult{AllUsers: st.LocalAll, Local: st.Local, Remote: []remoteCaller{}}
	if c.Local == nil {
		c.Local = []string{}
	}
	for _, rc := range st.Remote {
		c.Remote = append(c.Remote, remoteCaller(rc))
	}
	return c
}

func (r *runner) setupCommand(args []string) outcome {
	if o := r.exactArgs(args, 0, ""); o != nil {
		return *o
	}
	opts, bad := r.setupOptions()
	if bad != nil {
		return *bad
	}
	return r.asRoot(func(a *admin) (any, error) {
		// With standard input or output redirected (a script), setup asks
		// nothing and lists the missing flags (onboarding, section 2). The
		// password still comes from the terminal when there is one.
		opts.Lang, opts.Interactive = a.o.Lang, a.o.Interactive && r.terminals()
		// The password never comes from a flag: without a terminal an
		// installation cannot finish, so it stops before the checks. The
		// engine lists the missing flags first.
		_, err := os.Stat(filepath.Join(a.d.Root, setup.ConfigPath))
		if a.ui.in == nil && len(setup.Missing(opts)) == 0 && errors.Is(err, os.ErrNotExist) {
			t := a.o.Lang.S()
			a.ui.Show(setup.Event{Kind: setup.KindLine, Mark: setup.MarkFailed, Text: t.NeedTerminal, Lines: []string{t.NothingInstalled}})
			return nil, &setup.Error{Code: proto.CodeInvalidArgument, Err: setup.ErrNoTerminal}
		}
		ctx, cancel := context.WithCancel(r.ctx)
		defer cancel()
		screen, done, err := a.screen(cancel)
		if err != nil {
			return nil, err
		}
		defer done()
		a.d.UI = screen
		if err := setup.Run(ctx, a.d, opts); err != nil {
			return nil, err
		}
		st, err := a.settings()
		if err != nil {
			return nil, err
		}
		return setupResult{Comparecer: st.Comparecer, callersResult: callersOf(st)}, nil
	})
}

// setupOptions reads the flags of aeat setup.
func (r *runner) setupOptions() (setup.Options, *outcome) {
	l, t := r.line, r.lang.S()
	o := setup.Options{
		CertFile: l.flags[flagCert], Listen: l.flags[flagListen], Callers: l.multi[flagCaller],
		AllUsers: l.has(flagAllUsers), Comparecer: l.flags[flagComparecer], CensusName: l.flags[flagCensusName],
		Certificates:  l.flags[flagCertificates],
		YesDeleteCert: l.has(flagYesDeleteCert), NoTPM: l.has(flagNoTPM), AcceptRootRisk: l.has(flagAcceptRootRisk),
		AskLang: r.source == i18n.SourceDefault && !slices.ContainsFunc(setupFlags, l.has),
		Update:  l.has(flagUpdate),
		TPMKey:  l.has(flagTPMKey),

		Approval: l.flags[flagApproval],
	}
	bad := func(format string, args ...any) (setup.Options, *outcome) {
		u := r.usageLine(markFailed + sprintf(format, args...))
		return o, &u
	}
	if o.TPMKey && slices.ContainsFunc(tpmKeyAlone, func(f string) bool { return f != flagTPMKey && l.has(f) }) {
		return bad("%s", t.TPMKeyAlone)
	}
	if o.Update && slices.ContainsFunc(updateAlone, func(f string) bool { return f != flagUpdate && l.has(f) }) {
		return bad("%s", t.UpdateAlone)
	}
	switch {
	case l.has(flagHere) && l.has(flagDedicated):
		return bad(t.ChooseOne, flagHere, flagDedicated)
	case l.has(flagHere) && l.has(flagListen):
		return bad("%s", t.ListenDedicated)
	case l.has(flagHere):
		o.Location = setup.LocationHere
	case l.has(flagDedicated) || l.has(flagListen):
		o.Location = setup.LocationDedicated
	}
	if len(o.Callers) > 0 && o.AllUsers {
		return bad(t.ChooseOne, flagCaller, flagAllUsers)
	}
	if c := o.Comparecer; c != "" && c != config.ComparecerOn && c != config.ComparecerOff {
		return bad("%s", t.ComparecerFlag)
	}
	if c := o.Certificates; c != "" && c != config.CertificatesRequestOn && c != config.CertificatesRequestOff {
		return bad("%s", t.CertificatesFlag)
	}
	if a := o.Approval; a != "" && a != config.ApprovalAgent && a != config.ApprovalHuman {
		return bad("%s", t.ApprovalFlag)
	}
	if l.has(flagEnv) {
		env := aeat.Environment(l.flags[flagEnv])
		if env != aeat.Production && env != aeat.Preproduction || slices.ContainsFunc(devFlags, l.has) {
			return bad("%s", t.EnvFlag)
		}
		o.Env = env
	}
	if slices.ContainsFunc(devFlags, l.has) {
		dev := &setup.Dev{Endpoint: l.flags[flagDevEndpoint], CA: l.flags[flagDevCA]}
		if v := l.flags[flagDevNow]; v != "" {
			now, err := time.Parse(time.RFC3339, v)
			if err != nil {
				return bad("%s: %v", flagDevNow, err)
			}
			dev.Now = now
		}
		if v := l.flags[flagDevAEATTimeout]; v != "" {
			d, err := time.ParseDuration(v)
			if err != nil {
				return bad("%s: %v", flagDevAEATTimeout, err)
			}
			dev.AEATTimeout = d
		}
		o.Dev = dev
	}
	return o, nil
}

func (r *runner) configSet(args []string) outcome {
	if o := r.exactArgs(args, 2, usageConfigSet); o != nil {
		return *o
	}
	key, value := args[0], args[1]
	set := map[string]func(context.Context, setup.Deps, setup.Options, string) error{
		setup.KeyComparecer:          setup.SetComparecer,
		setup.KeyCertificatesRequest: setup.SetCertificatesRequest,
		setup.KeyTrace:               setup.SetTrace,
		setup.KeyCensusName:          setup.SetCensusName,
		setup.KeyNIFCheck:            setup.SetNIFCheck,
		setup.KeyNIFChecksPerHour:    setup.SetNIFChecksPerHour,
		setup.KeyNIFChecksPerDay:     setup.SetNIFChecksPerDay,
		setup.KeyUpdateCheck:         setup.SetUpdateCheck,
	}[key]
	if set == nil {
		return r.usageLine(markFailed + sprintf(r.lang.S().UnknownSetting, key))
	}
	return r.asRoot(func(a *admin) (any, error) {
		if err := set(r.ctx, a.d, a.o, value); err != nil {
			return nil, err
		}
		return map[string]string{key: value}, nil
	})
}

// traceSinceLayouts are the forms of --since in local time, besides RFC 3339.
var traceSinceLayouts = []string{"2006-01-02T15:04", "2006-01-02T15:04:05", time.DateOnly}

func (r *runner) traceExport(args []string) outcome {
	if o := r.exactArgs(args, 0, ""); o != nil {
		return *o
	}
	var since time.Time
	if r.line.has(flagSince) {
		v := r.flag(flagSince)
		var err error
		since, err = time.Parse(time.RFC3339, v)
		for _, layout := range traceSinceLayouts {
			if err == nil {
				break
			}
			since, err = time.ParseInLocation(layout, v, time.Local)
		}
		if err != nil {
			return r.usage(r.t.BadTime, flagSince, v)
		}
	}
	o := r.asRoot(func(a *admin) (any, error) {
		return setup.ExportTrace(r.ctx, a.d, a.o, setup.TraceExport{Since: since, Out: r.flag(flagOut)})
	})
	if res, ok := o.result.(setup.TraceExported); ok {
		o.text = res.Folder + "\n"
	}
	return o
}

func (r *runner) callersAdd(args []string) outcome {
	if o := r.exactArgs(args, 1, usageCallersAdd); o != nil {
		return *o
	}
	return r.asRoot(func(a *admin) (any, error) {
		a.o.AcceptRootRisk = r.line.has(flagAcceptRootRisk)
		if err := setup.AddCaller(r.ctx, a.d, a.o, args[0]); err != nil {
			return nil, err
		}
		return a.callers()
	})
}

func (r *runner) callersRemove(args []string) outcome {
	if o := r.exactArgs(args, 1, usageCallersRemove); o != nil {
		return *o
	}
	return r.asRoot(func(a *admin) (any, error) {
		if err := setup.RemoveCaller(r.ctx, a.d, a.o, args[0]); err != nil {
			return nil, err
		}
		return a.callers()
	})
}

func (a *admin) callers() (any, error) {
	st, err := a.settings()
	if err != nil {
		return nil, err
	}
	return callersOf(st), nil
}

// callersList shows the callers from the configuration, and the requests
// that wait, from the broker. Without the broker it still shows the
// callers.
func (r *runner) callersList(args []string) outcome {
	if o := r.exactArgs(args, 0, ""); o != nil {
		return *o
	}
	return r.asRoot(func(a *admin) (any, error) {
		st, err := a.settings()
		if err != nil {
			return nil, err
		}
		res := callersOf(st)
		t := a.o.Lang.S()
		pending, perr := a.d.Broker.Pending(r.ctx)
		if perr != nil {
			why, ok := setup.BrokerLine(r.lang, perr)
			if !ok {
				why = sprintf(t.StateUnknown, style.Line(perr.Message))
			}
			fmt.Fprintln(r.env.Stderr, markWarning+why)
		}
		res.Pending, res.Held, res.HeldExpiresAt = pending.Requests, pending.Held, pending.HeldExpiresAt

		local := t.CallerLocalAll
		if !st.LocalAll {
			local = strings.Join(st.Local, listSeparator)
			if local == "" {
				local = t.CallersNoRemote
			}
		}
		rows := []style.Row{{Label: t.CallersLocal, Value: local}}
		var remote []string
		for _, rc := range forScreen(st.Remote) {
			remote = append(remote, sprintf(t.CallerRemoteRow, rc.Name, proto.ShortFingerprint(rc.Fingerprint), r.approvedOn(rc.Approved)))
		}
		rows = append(rows, group(t.CallersRemote, remote, t.CallersNoRemote)...)
		if perr == nil {
			var waiting []string
			for _, p := range forScreen(pending.Requests) {
				waiting = append(waiting, sprintf(t.PendingRow, r.out.Bold(p.Code), p.Host+"/"+p.User, p.Address,
					proto.ShortFingerprint(p.Fingerprint), r.clock(p.ExpiresAt)))
			}
			rows = append(rows, group(t.CallersPending, waiting, t.CallersNoRemote)...)
			if pending.Held > 0 {
				rows = append(rows, style.Row{Label: t.CallersHeld, Value: sprintf(t.HeldRow, pending.Held, r.clock(pending.HeldExpiresAt))})
			}
		}
		if !r.json {
			lines := r.out.KV(rows)
			if len(pending.Requests) == 1 {
				lines = append(lines, "", r.out.Hint(sprintf(approveCommand, style.Line(pending.Requests[0].Code))))
			}
			fmt.Fprintln(r.env.Stdout, strings.Join(lines, "\n"))
		}
		return res, nil
	})
}

// group is the rows of a label with several values, or none.
func group(label string, values []string, none string) []style.Row {
	if len(values) == 0 {
		return []style.Row{{Label: label, Value: none}}
	}
	rows := make([]style.Row, len(values))
	for i, v := range values {
		rows[i].Value = v
	}
	rows[0].Label = label
	return rows
}

// approvedOn writes the day a caller was approved, as tables write days.
func (r *runner) approvedOn(day string) string {
	at, err := time.Parse(time.DateOnly, day)
	if err != nil {
		return day
	}
	return style.Day(r.lang, at, r.env.Now())
}

const listSeparator = ", "

// clock writes an RFC 3339 moment as the local time of day.
func (r *runner) clock(moment string) string {
	if at, err := time.Parse(time.RFC3339, moment); err == nil {
		return at.Local().Format(expiryLayout)
	}
	return moment
}

// callersApprove approves the request of an agent machine. In a terminal
// it shows the request and asks first; without one, the code typed by
// root is the approval.
func (r *runner) callersApprove(args []string) outcome {
	if o := r.exactArgs(args, 1, usageCallersApprove); o != nil {
		return *o
	}
	return r.asRoot(func(a *admin) (any, error) {
		st, err := a.settings()
		if err != nil {
			return nil, err
		}
		t := a.o.Lang.S()
		socket := st.AdminSocket
		if socket == "" {
			socket = config.DefaultAdminSocket
		}
		confirm := func(p proto.PendingRequest) bool {
			a.ui.Show(setup.Event{Kind: setup.KindLine, Text: sprintf(t.ApproveRequest, p.Host, p.Address, p.User, p.Fingerprint)})
			if !a.o.Interactive {
				return true
			}
			ans, err := a.ui.Ask(r.ctx, setup.Question{
				ID: setup.QuestionConfirm, Kind: setup.AskConfirm, Text: t.ApproveQuestion, Yes: t.Yes, No: t.No,
			})
			return err == nil && ans.Yes
		}
		p, perr := client.Approve(r.ctx, client.Approval{
			AdminSocket: socket, ConfigPath: filepath.Join(a.d.Root, setup.ConfigPath), Today: a.d.Now(), Confirm: confirm,
		}, args[0])
		if perr != nil {
			return nil, a.approveFailed(perr, args[0])
		}
		a.ui.Show(setup.Event{Kind: setup.KindLine, Mark: setup.MarkOK, Text: sprintf(t.ApproveDone, p.Host+"/"+p.User)})
		return p, nil
	})
}

// approveFailed shows why approve failed, as the engine would.
func (a *admin) approveFailed(perr *proto.Error, code string) error {
	t := a.o.Lang.S()
	var lines []string
	switch perr.Code {
	case proto.CodeNotFound:
		if c, ok := proto.NormalizeCode(code); ok {
			code = c
		}
		lines = []string{sprintf(t.ApproveNoMatch, code)}
	case client.CodeDeclined:
		a.ui.Show(setup.Event{Kind: setup.KindLine, Text: t.NothingChanged})
		return &setup.Error{Code: perr.Code, Err: errors.New(perr.Message)}
	default:
		lines = a.r.explain(perr, "")
	}
	for _, l := range lines {
		a.ui.Show(setup.Event{Kind: setup.KindLine, Mark: setup.MarkFailed, Text: strings.TrimPrefix(l, markFailed)})
	}
	return &setup.Error{Code: perr.Code, Err: errors.New(perr.Message)}
}

func (r *runner) uninstall(args []string) outcome {
	if o := r.exactArgs(args, 0, ""); o != nil {
		return *o
	}
	return r.asRoot(func(a *admin) (any, error) {
		a.o.Yes = r.line.has(flagYes)
		removed, err := setup.Uninstall(r.ctx, a.d, a.o)
		if err != nil {
			return nil, err
		}
		return struct {
			Removed bool `json:"removed"`
		}{removed}, nil
	})
}
