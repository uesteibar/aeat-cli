package setup

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/nif"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/system"
	"github.com/uesteibar/aeat-cli/internal/update"
)

// KeyComparecer is the key of aeat config set for the comparecer switch.
const KeyComparecer = "notifications.comparecer"

// KeyCertificatesRequest is the key of aeat config set for the switch that
// lets the broker request tax certificates on the Sede.
const KeyCertificatesRequest = "certificates.request"

// KeyTrace is the key of aeat config set for the SOAP trace.
const KeyTrace = "trace"

// Keys of aeat config set for declarations and the NIF check.
const (
	KeyCensusName       = "identity.census_name"
	KeyNIFCheck         = "nif_check"
	KeyNIFChecksPerHour = "nif_check.per_hour"
	KeyNIFChecksPerDay  = "nif_check.per_day"
)

// current reads the configuration of the installed broker.
func (s *session) current() (config.Settings, error) {
	st, err := s.readSettings()
	switch {
	case errors.Is(err, fs.ErrNotExist):
		s.line(MarkFailed, s.t.NotSetUp)
		return st, &Error{Code: proto.CodeNotSetUp, Err: err}
	case err != nil:
		s.line(MarkFailed, fmt.Sprintf(s.t.InstallFailed, err))
		return st, &Error{Code: proto.CodeInternal, Err: err}
	}
	return st, nil
}

// callersError turns a refused caller into the error of the command.
func callersError(err error) error {
	if errors.Is(err, errCallers) {
		return refuse("%v", err)
	}
	return &Error{Code: proto.CodeInternal, Err: err}
}

// AddCaller is aeat callers add USER: the user joins the group aeat and
// the local callers, then the broker reloads.
func AddCaller(ctx context.Context, d Deps, o Options, user string) error {
	s := newSession(d, o)
	old, err := s.current()
	if err != nil {
		return err
	}
	if old.LocalAll {
		s.line(MarkFailed, s.t.CallersAllAlready)
		return refuse("all users are callers")
	}
	names, err := s.checkCallers(ctx, []string{user}, func(u string) string { return fmt.Sprintf(s.t.RootRiskHintAdd, u) })
	if err != nil {
		return callersError(err)
	}
	s.callers = slices.Clone(old.Local)
	if !slices.Contains(s.callers, names[0]) {
		s.callers = append(s.callers, names[0])
	}
	return s.applyCallers(ctx, old, fmt.Sprintf(s.t.CallerAdded, user))
}

// RemoveCaller is aeat callers remove NAME: a local user, or an agent
// machine by the name that approve gave it.
func RemoveCaller(ctx context.Context, d Deps, o Options, name string) error {
	s := newSession(d, o)
	old, err := s.current()
	if err != nil {
		return err
	}
	done := fmt.Sprintf(s.t.CallerRemoved, name)
	if slices.Contains(old.Local, name) {
		s.callers = slices.DeleteFunc(slices.Clone(old.Local), func(u string) bool { return u == name })
		return s.applyCallers(ctx, old, done)
	}
	remote := func(r config.RemoteCaller) bool { return r.Name == name }
	if !slices.ContainsFunc(old.Remote, remote) {
		s.line(MarkFailed, fmt.Sprintf(s.t.CallerNotPresent, name))
		return &Error{Code: proto.CodeNotFound, Err: fmt.Errorf("no caller %q", name)}
	}
	return s.editAndReload(ctx, done, func(st *config.Settings) error {
		st.Remote = slices.DeleteFunc(st.Remote, remote)
		return nil
	})
}

// SetComparecer is aeat config set notifications.comparecer on|off.
func SetComparecer(ctx context.Context, d Deps, o Options, value string) error {
	s := newSession(d, o)
	if value != config.ComparecerOn && value != config.ComparecerOff {
		s.line(MarkFailed, s.t.ComparecerValue)
		return refuse("comparecer %q", value)
	}
	if _, err := s.current(); err != nil {
		return err
	}
	err := s.editAndReload(ctx, fmt.Sprintf(s.t.ConfigChanged, KeyComparecer, value), func(st *config.Settings) error {
		st.Comparecer = value
		return nil
	})
	if err == nil && value == config.ComparecerOn {
		s.line(MarkWarning, s.t.ComparecerWarning)
	}
	return err
}

// SetCertificatesRequest is aeat config set certificates.request: it lets
// the broker request tax certificates in the holder's name, or stops it.
func SetCertificatesRequest(ctx context.Context, d Deps, o Options, value string) error {
	s := newSession(d, o)
	if value != config.CertificatesRequestOn && value != config.CertificatesRequestOff {
		s.line(MarkFailed, s.t.CertificatesValue)
		return refuse("certificates.request %q", value)
	}
	if _, err := s.current(); err != nil {
		return err
	}
	err := s.editAndReload(ctx, fmt.Sprintf(s.t.ConfigChanged, KeyCertificatesRequest, value), func(st *config.Settings) error {
		st.CertificatesRequest = value
		return nil
	})
	if err == nil && value == config.CertificatesRequestOn {
		s.line(MarkWarning, s.t.CertificatesWarning)
	}
	return err
}

// SetTrace is aeat config set trace: it turns the SOAP trace of the broker
// on or off.
func SetTrace(ctx context.Context, d Deps, o Options, value string) error {
	s := newSession(d, o)
	if value != config.TraceOn && value != config.TraceOff {
		s.line(MarkFailed, s.t.TraceValue)
		return refuse("trace %q", value)
	}
	if _, err := s.current(); err != nil {
		return err
	}
	err := s.editAndReload(ctx, fmt.Sprintf(s.t.ConfigChanged, KeyTrace, value), func(st *config.Settings) error {
		st.Trace = value
		return nil
	})
	if err == nil && value == config.TraceOn {
		s.line(MarkWarning, fmt.Sprintf(s.t.TraceWarning, s.brokerTraceDir()))
	}
	return err
}

// SetCensusName is aeat config set identity.census_name: the holder's name
// as the census has it, for declarations. It is kept in capitals.
func SetCensusName(ctx context.Context, d Deps, o Options, value string) error {
	s := newSession(d, o)
	name, ok := nif.Name(value)
	if !ok {
		s.line(MarkFailed, fmt.Sprintf(s.t.CensusNameValue, nif.MaxNameLength))
		return refuse("census name")
	}
	if _, err := s.current(); err != nil {
		return err
	}
	return s.editAndReload(ctx, fmt.Sprintf(s.t.ConfigChanged, KeyCensusName, name), func(st *config.Settings) error {
		st.CensusName = name
		return nil
	})
}

// SetNIFCheck is aeat config set nif_check on|off.
func SetNIFCheck(ctx context.Context, d Deps, o Options, value string) error {
	s := newSession(d, o)
	if value != config.NIFCheckOn && value != config.NIFCheckOff {
		s.line(MarkFailed, s.t.NIFCheckValue)
		return refuse("nif_check %q", value)
	}
	if _, err := s.current(); err != nil {
		return err
	}
	return s.editAndReload(ctx, fmt.Sprintf(s.t.ConfigChanged, KeyNIFCheck, value), func(st *config.Settings) error {
		st.NIFCheck = value
		return nil
	})
}

// SetNIFChecksPerHour is aeat config set nif_check.per_hour N.
func SetNIFChecksPerHour(ctx context.Context, d Deps, o Options, value string) error {
	return setNIFCheckLimit(ctx, d, o, KeyNIFChecksPerHour, value, func(st *config.Settings, n int) { st.NIFChecksPerHour = n })
}

// SetNIFChecksPerDay is aeat config set nif_check.per_day N.
func SetNIFChecksPerDay(ctx context.Context, d Deps, o Options, value string) error {
	return setNIFCheckLimit(ctx, d, o, KeyNIFChecksPerDay, value, func(st *config.Settings, n int) { st.NIFChecksPerDay = n })
}

// setNIFCheckLimit checks a limit against the other one before it changes
// anything: per_hour may not pass per_day.
func setNIFCheckLimit(ctx context.Context, d Deps, o Options, key, value string, set func(*config.Settings, int)) error {
	s := newSession(d, o)
	old, err := s.current()
	if err != nil {
		return err
	}
	n, err := strconv.Atoi(value)
	next := old
	if err == nil {
		set(&next, n)
	}
	perHour := cmp.Or(next.NIFChecksPerHour, config.DefaultNIFChecksPerHour)
	perDay := cmp.Or(next.NIFChecksPerDay, config.DefaultNIFChecksPerDay)
	if err != nil || n < 1 || perHour > perDay || perDay > config.MaxNIFChecksPerDay {
		s.line(MarkFailed, fmt.Sprintf(s.t.NIFCheckLimitValue, config.MaxNIFChecksPerDay))
		return refuse("%s %q", key, value)
	}
	return s.editAndReload(ctx, fmt.Sprintf(s.t.ConfigChanged, key, value), func(st *config.Settings) error {
		set(st, n)
		return nil
	})
}

// editAndReload changes the configuration and reloads the broker. A
// failed reload puts the old configuration back.
func (s *session) editAndReload(ctx context.Context, done string, change func(*config.Settings) error) error {
	c := &changes{root: s.d.Root, run: s.d.Run}
	err := s.editConfig(c, change)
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
	return nil
}

// Uninstall is aeat uninstall: it stops the broker and removes what setup
// installed, and says whether there was anything to remove. The TPM state
// and the host key credential.secret of systemd stay: other services may
// use them.
func Uninstall(ctx context.Context, d Deps, o Options) (bool, error) {
	const uninstallYes = "sudo aeat uninstall --yes"
	s := newSession(d, o)
	var units, files, states []string
	if s.mac() {
		units, files, states = s.macInstalled()
	} else {
		units = s.existing(unitFiles())
		files = s.existing([]string{
			filepath.Join(CredentialDir, CertCredential), filepath.Join(CredentialDir, TLSCredential),
			filepath.Join(CredentialDir, KeyAuthCredential), KeyPath,
			ConfigPath, DevCAPath, BinaryPath, PreviousPath, MarkerPath,
		})
		states = s.existing([]string{StateDir, PrivateStateDir})
	}
	if len(units) == 0 && len(files) == 0 && len(states) == 0 {
		s.line(MarkNone, s.t.RemovedNothing)
		return false, nil
	}
	s.show(Event{Kind: KindLine, Mark: MarkWarning, Text: s.t.UninstallWarning + " " + s.t.UninstallExplain, Strong: s.t.UninstallWarning})
	if !o.Yes {
		if !o.Interactive {
			s.fix(MarkFailed, s.t.UninstallNeedsYes, uninstallYes)
			return false, refuse("uninstall without --yes")
		}
		a, err := s.d.UI.Ask(ctx, Question{ID: QuestionConfirm, Kind: AskConfirm, Text: s.t.Continue, Yes: s.t.Yes, No: s.t.No})
		if err == nil && !a.Yes {
			err = errDeclined
		}
		if err != nil {
			return false, s.stopped(ctx, err)
		}
	}
	if s.mac() {
		return true, s.removeMac(ctx, units, files, states)
	}
	return true, s.remove(ctx, units, files, states)
}

// remove stops the units, removes the files and the state directories
// with all they hold, and goes on after a failure so that one stuck part
// does not keep the others.
func (s *session) remove(ctx context.Context, units, files, states []string) error {
	var errs []error
	if len(units) > 0 {
		var names []string
		for _, u := range units {
			names = append(names, filepath.Base(u))
		}
		_, err := s.d.Run.Run(ctx, nil, cmdSystemctl, append([]string{"disable", "--now"}, names...)...)
		errs = append(errs, err)
	}
	for _, p := range append(units, files...) {
		errs = append(errs, os.Remove(s.path(p)))
	}
	// StateDir is a link to PrivateStateDir: RemoveAll removes the link,
	// then the directory.
	for _, p := range states {
		errs = append(errs, os.RemoveAll(s.path(p)))
	}
	if len(units) > 0 {
		_, err := s.d.Run.Run(ctx, nil, cmdSystemctl, "daemon-reload")
		errs = append(errs, err)
	}
	for _, dir := range []string{CredentialDir, KeyDir, ConfigDir, RuntimeDir, LibDir, filepath.Dir(update.SettingsPath)} {
		errs = append(errs, removeEmpty(s.path(dir)))
	}
	if groups, err := s.d.Machine.Groups(); err != nil {
		errs = append(errs, err)
	} else if slices.ContainsFunc(groups, func(g system.Group) bool { return g.Name == GroupName }) {
		_, err := s.d.Run.Run(ctx, nil, cmdGroupdel, GroupName)
		errs = append(errs, err)
	}
	if err := errors.Join(errs...); err != nil {
		s.line(MarkFailed, fmt.Sprintf(s.t.UninstallIncomplete, err))
		return &Error{Code: proto.CodeInternal, Err: err}
	}
	s.line(MarkOK, s.t.Removed)
	return nil
}

// existing keeps the paths that exist under the root.
func (s *session) existing(paths []string) []string {
	var out []string
	for _, p := range paths {
		if _, err := os.Lstat(s.path(p)); err == nil {
			out = append(out, p)
		}
	}
	return out
}

// unitFiles are the paths of the units setup writes, in the order of
// unitNames.
func unitFiles() []string {
	out := make([]string, len(unitNames))
	for i, n := range unitNames {
		out[i] = filepath.Join(UnitDir, n)
	}
	return out
}
