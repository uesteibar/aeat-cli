package setup

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/uesteibar/aeat-cli/internal/aeat"
	"github.com/uesteibar/aeat-cli/internal/atomicfile"
	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/proto"
)

// Answers of the flow C menu.
const (
	ValueRenew    = "renew"
	ValueCallers  = "callers"
	ValueTPMKey   = "tpm-key"
	ValueApproval = "approval"
	ValueUpdate   = "update"
	ValueNothing  = "nothing"
)

// stateNone stands for an empty value in the state lines.
const stateNone = "—"

// rerun is flow C: the state of the installation, then renewal, a change
// of callers, or an update to this version.
func (s *session) rerun(ctx context.Context) error {
	old, err := s.readSettings()
	if err != nil {
		s.line(MarkFailed, fmt.Sprintf(s.t.InstallFailed, err))
		return &Error{Code: proto.CodeInternal, Err: err}
	}
	wanted := s.env
	s.env = aeat.Environment(old.Environment)
	s.showState(ctx, old)
	if (s.o.Env != "" || s.o.Dev != nil) && wanted != s.env {
		s.line(MarkFailed, fmt.Sprintf(s.t.OtherEnvironment, old.Environment))
		return refuse("set up for the %s environment", old.Environment)
	}
	if s.o.Update {
		return s.update(ctx, old)
	}
	if s.o.TPMKey {
		return s.moveKey(ctx, old)
	}
	if s.o.CertFile != "" {
		return s.renew(ctx, old)
	}
	if s.o.Approval != "" {
		return s.changeApproval(ctx, old)
	}
	if s.mac() {
		if s.daemonOutdated() {
			s.line(MarkWarning, s.t.UnitsOutdated)
		}
	} else {
		s.unitsLine(old)
	}
	if !s.o.Interactive {
		s.line(MarkNone, s.t.AlreadySetUpHint)
		return refuse("already set up")
	}
	options := []Option{
		{Value: ValueRenew, Label: s.t.ActionRenew},
		{Value: ValueCallers, Label: s.t.ActionCallers},
	}
	if !s.mac() && old.KeyStorage != config.KeyStorageTPM && s.d.TPM != nil && s.d.TPM.Group == TPMGroup {
		options = append(options, Option{Value: ValueTPMKey, Label: s.t.ActionTPMKey})
	}
	if old.KeyStorage == config.KeyStorageTPM || old.KeyStorage == config.KeyStorageKeychain {
		options = append(options, Option{Value: ValueApproval, Label: s.t.ActionApproval})
	}
	options = append(options,
		Option{Value: ValueUpdate, Label: s.t.ActionUpdate},
		Option{Value: ValueNothing, Label: s.t.ActionNothing})
	a, err := s.d.UI.Ask(ctx, Question{
		ID: QuestionAction, Kind: AskChoice, Text: s.t.ActionQuestion, Default: ValueNothing, Prompt: true,
		Options: options,
	})
	if err != nil {
		return s.stopped(ctx, err)
	}
	switch first(a.Values) {
	case ValueRenew:
		return s.renew(ctx, old)
	case ValueTPMKey:
		return s.moveKey(ctx, old)
	case ValueApproval:
		q := s.approvalQuestion()
		if old.Approval != "" {
			q.Default = old.Approval
		}
		a, err := s.d.UI.Ask(ctx, q)
		if err != nil {
			return s.stopped(ctx, err)
		}
		s.o.Approval = first(a.Values)
		return s.changeApproval(ctx, old)
	case ValueUpdate:
		return s.update(ctx, old)
	case ValueCallers:
		if err := s.askCallers(ctx, old.Local, old.LocalAll); err != nil {
			return s.stopped(ctx, err)
		}
		return s.applyCallers(ctx, old, s.t.CallersChanged)
	}
	return nil
}

func (s *session) readSettings() (config.Settings, error) {
	data, err := os.ReadFile(s.path(ConfigPath))
	if err != nil {
		return config.Settings{}, err
	}
	return config.ReadSettings(data)
}

func (s *session) showState(ctx context.Context, st config.Settings) {
	s.envLine()
	cert := ""
	if r, perr := s.d.Broker.Status(ctx); perr != nil {
		var ok bool
		if cert, ok = BrokerLine(s.o.Lang, perr); !ok {
			cert = fmt.Sprintf(s.t.StateUnknown, perr.Message)
		}
	} else {
		cert = fmt.Sprintf(s.t.StateCertValue, r.Certificate.Holder, s.date(r.Certificate.NotAfter))
	}
	callers := slices.Clone(st.Local)
	if st.LocalAll {
		callers = []string{s.t.CallersAll}
	}
	for _, r := range st.Remote {
		callers = append(callers, r.Name)
	}
	if len(callers) == 0 {
		callers = []string{stateNone}
	}
	lever := func(on bool) string {
		if on {
			return s.t.On
		}
		return s.t.Off
	}
	comparecer := s.t.ComparecerOff
	if st.Comparecer == config.ComparecerOn {
		comparecer = s.t.ComparecerOn
	}
	certificates := s.t.ComparecerOff
	if st.CertificatesRequest == config.CertificatesRequestOn {
		certificates = s.t.ComparecerOn
	}
	rows := [][2]string{
		{s.t.StateCertificate, cert},
		{s.t.StateCallers, strings.Join(callers, listSeparator)},
		{s.t.StateComparecer, comparecer},
		{s.t.StateCertificates, certificates},
		{s.t.StateLevers, fmt.Sprintf(s.t.StateLeversValue, lever(!st.LocalAll), lever(st.Network != ""))},
	}
	width := 0
	for _, r := range rows {
		width = max(width, len([]rune(r[0])))
	}
	var lines []string
	for _, r := range rows {
		pad := strings.Repeat(" ", width-len([]rune(r[0])))
		lines = append(lines, r[0]+pad+"  "+r[1])
	}
	s.line(MarkNone, s.t.AlreadySetUp, lines...)
}

// date writes a YYYY-MM-DD date in the language of the run.
func (s *session) date(day string) string {
	if t, err := time.Parse(time.DateOnly, day); err == nil {
		return s.lang.Date(t)
	}
	return day
}

// renew replaces the certificate credential and restarts the broker. A
// failed test puts the old credential back.
func (s *session) renew(ctx context.Context, old config.Settings) error {
	if s.mac() {
		return s.macRenew(ctx, old)
	}
	s.total = 1
	if s.o.CertFile == "" {
		s.total++
	}
	steps := []func(context.Context) error{
		s.newCertPath,
		func(ctx context.Context) error { return s.checked(ctx, s.tpm, s.readCert) },
		s.confirmDelete,
	}
	for _, step := range steps {
		if err := step(ctx); err != nil {
			return s.stopped(ctx, err)
		}
	}
	defer clear(s.password)
	if err := s.validApproval(); err != nil {
		return err
	}
	if s.o.Approval == "" {
		s.o.Approval = old.Approval
	}
	id, err := s.unlock(ctx)
	if err != nil {
		return s.stopped(ctx, err)
	}
	// The new key stays where the old one was, when it fits there; a
	// password at each use needs it in the TPM.
	if (old.KeyStorage == config.KeyStorageTPM || s.human()) && !s.noTPM {
		s.keyTPM = true
		s.keyFits(id.Signer.Public())
	}
	if s.human() {
		if !s.keyTPM {
			return s.needsTPM(s.t.NothingChanged)
		}
		if err := s.newPassword(ctx); err != nil {
			return s.stopped(ctx, err)
		}
	}

	c := &changes{root: s.d.Root, run: s.d.Run}
	restart := []string{"restart", ServiceUnit}
	c.onUndo(func(ctx context.Context) error {
		_, err := s.d.Run.Run(ctx, nil, cmdSystemctl, restart...)
		return err
	})
	cur, err := s.replaceKey(ctx, c, id, old)
	if err == nil {
		err = c.systemctl(ctx, nil, restart...)
	}
	if err != nil {
		s.line(MarkFailed, fmt.Sprintf(s.t.InstallFailed, err))
		return s.restoreOld(ctx, c, &Error{Code: proto.CodeInternal, Err: err})
	}
	if serr := s.selftest(ctx); serr != nil || ctx.Err() != nil {
		return s.restoreOld(ctx, c, serr)
	}
	s.removeLeftovers(old, cur)
	s.deleteCert()
	s.line(MarkOK, s.t.Renewed)
	return nil
}

func (s *session) restoreOld(ctx context.Context, c *changes, err *Error) error {
	if ctx.Err() != nil {
		s.line(MarkFailed, s.t.Interrupted)
		err = &Error{Code: CodeInterrupted, Err: ctx.Err()}
	}
	if rerr := c.rollback(ctx); rerr != nil {
		s.line(MarkWarning, fmt.Sprintf(s.t.InstallFailed, rerr))
	}
	s.line(MarkNone, fmt.Sprintf(s.t.RestoredOld, filepath.Base(s.o.CertFile)))
	return err
}

// applyCallers writes the callers chosen in s over those of old: the
// group aeat, the configuration and, when lever 1 changes, the mode of
// the caller socket. Then the broker reloads, and done is shown.
func (s *session) applyCallers(ctx context.Context, old config.Settings, done string) error {
	c := &changes{root: s.d.Root, run: s.d.Run}
	err := s.changeCallers(ctx, c, old)
	if err == nil {
		if perr := s.d.Broker.Reload(ctx); perr != nil {
			err = perr
		}
	}
	if err != nil {
		s.line(MarkFailed, fmt.Sprintf(s.t.InstallFailed, err))
		if rerr := c.rollback(ctx); rerr != nil {
			s.line(MarkWarning, fmt.Sprintf(s.t.InstallFailed, rerr))
		}
		s.line(MarkNone, s.t.NothingChanged)
		return &Error{Code: proto.CodeInternal, Err: err}
	}
	s.line(MarkOK, done)
	var added []string
	for _, u := range s.callers {
		if !slices.Contains(old.Local, u) {
			added = append(added, u)
		}
	}
	s.relogin(s.reloginInvoker(added))
	return nil
}

func (s *session) changeCallers(ctx context.Context, c *changes, old config.Settings) error {
	if s.mac() {
		return s.macChangeCallers(ctx, c, old)
	}
	groups, err := s.d.Machine.Groups()
	if err != nil {
		return err
	}
	if err := c.group(ctx, groups, s.callers); err != nil {
		return err
	}
	for _, u := range old.Local {
		if slices.Contains(s.callers, u) {
			continue
		}
		if err := c.command(ctx, []string{cmdGpasswd, "--add", u, GroupName}, cmdGpasswd, "--delete", u, GroupName); err != nil {
			return err
		}
	}
	if err := s.editConfig(c, func(st *config.Settings) error {
		st.Local, st.LocalAll = s.callers, s.allUsers
		return nil
	}); err != nil {
		return err
	}
	if old.LocalAll == s.allUsers {
		return nil
	}
	units := unitsOf(old)
	units.allUsers = s.allUsers
	if err := c.writeUnits(ctx, units); err != nil {
		return err
	}
	return c.chmodSocket(s.allUsers, old.LocalAll)
}

// editConfig changes the configuration file; undo writes the old one.
func (s *session) editConfig(c *changes, change func(*config.Settings) error) error {
	path := s.path(ConfigPath)
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	before, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := config.Edit(path, s.lookupUID, change); err != nil {
		return err
	}
	c.onUndo(func(context.Context) error { return atomicfile.Write(path, before, info.Mode().Perm(), nil) })
	return nil
}

// chmodSocket gives the live caller socket the mode of the new unit, so
// the change works without a restart. The broker checks callers too.
func (c *changes) chmodSocket(allUsers, before bool) error {
	mode := func(all bool) fs.FileMode {
		if all {
			return 0o666
		}
		return 0o660
	}
	p := c.path(config.DefaultSocket)
	if err := os.Chmod(p, mode(allUsers)); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	c.onUndo(func(context.Context) error { return os.Chmod(p, mode(before)) })
	return nil
}
