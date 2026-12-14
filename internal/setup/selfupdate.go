package setup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/uesteibar/aeat-cli/internal/atomicfile"
	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/update"
)

// Paths of aeat update. Deps.Root prefixes them.
const (
	// LibDir holds what aeat update keeps: the previous binary and the
	// marker of the installer.
	LibDir = "/usr/local/lib/aeat"
	// PreviousPath is the binary before the last update, for a rollback.
	PreviousPath = LibDir + "/aeat.previous"
	// MarkerPath names the installer of /usr/local/bin/aeat. It only
	// picks the message of aeat update; it is not a check.
	MarkerPath      = LibDir + "/installed-by"
	MarkerInstallSh = "install.sh"
	// stagedPath holds the verified new binary while aeat runs its
	// --version. Unverified bytes never reach the disk.
	stagedName = "aeat.new"
	stagedPath = LibDir + "/" + stagedName

	modeLibDir = 0o755
	modeStaged = 0o700
	modeMarker = 0o644
	// noteLines is how many lines of the release notes the update shows.
	noteLines = 5
)

// Error codes of aeat update.
const (
	// CodeUnverified: the download failed its hash or version check.
	CodeUnverified = "unverified"
	// CodeInvalidRelease: no such release, or not newer.
	CodeInvalidRelease = "invalid_release"
	// CodeRolledBack: a step after the install failed; the previous
	// binary is back.
	CodeRolledBack = "rolled_back"
)

// QuestionUpdate asks before aeat update changes the binary.
const QuestionUpdate QuestionID = "update"

// ReleaseSource lists the releases and downloads their files.
type ReleaseSource interface {
	Releases(ctx context.Context) ([]update.Release, error)
	Download(ctx context.Context, a update.Asset, limit int64) ([]byte, error)
}

// SelfUpdate is one run of aeat update. Options.Yes skips the question.
type SelfUpdate struct {
	Installed string         // the version of the running aeat
	Version   string         // --version: this release; empty: the newest of the channel
	Channel   update.Channel // --channel: saved for the machine; empty: the saved one or the default
	From      string         // --from DIR: the binary and SHA256SUMS from a folder
	Check     bool           // --check: tell, change nothing
	Arch      string         // runtime.GOARCH
	Source    ReleaseSource
}

// SelfUpdated is the JSON result of aeat update.
type SelfUpdated struct {
	From    string         `json:"from"`
	To      string         `json:"to"`
	Changed bool           `json:"changed"`
	Channel update.Channel `json:"channel"`
}

// download is a release that passed its checks, in memory.
type download struct {
	tag    string
	notes  string
	binary []byte
}

// RunSelfUpdate is aeat update: it gets a release over HTTPS, checks its
// SHA-256, installs it, runs what setup --update runs and the self-test,
// and puts the previous binary back when any of that fails. It never
// touches the configuration, the callers, the key or the approval.
func RunSelfUpdate(ctx context.Context, d Deps, o Options, u SelfUpdate) (SelfUpdated, error) {
	s := newSession(d, o)
	res := SelfUpdated{From: u.Installed, To: u.Installed}
	ch, err := s.channel(u)
	if err != nil {
		return res, err
	}
	res.Channel = ch
	if !u.Check {
		if err := s.marker(); err != nil {
			return res, err
		}
	}
	installed, known := update.ParseVersion(u.Installed)
	var got *download
	if u.From != "" {
		got, err = s.fromFolder(u)
	} else {
		var rel update.Release
		rel, err = s.pick(ctx, u, ch, installed, known)
		if err == nil && rel.Tag == "" && !u.Check {
			err = s.keepChannel(u)
		}
		if err != nil || rel.Tag == "" {
			return res, err
		}
		res.To = rel.Tag
		if u.Check {
			s.fix(MarkWarning, fmt.Sprintf(s.t.SelfAvailable, rel.Tag), "sudo aeat update")
			return res, nil
		}
		got, err = s.fetch(ctx, u, rel)
	}
	if err != nil {
		return res, err
	}
	version, err := s.stage(ctx, got)
	if err != nil {
		return res, err
	}
	defer removeFile(s.path(stagedPath))
	if u.From != "" && u.Version == "" && (!known || version.Compare(installed) <= 0) {
		s.line(MarkFailed, fmt.Sprintf(s.t.SelfNotNewer, version, u.Installed))
		return res, fail(CodeInvalidRelease, "%s is not newer than %s", version, u.Installed)
	}
	res.To = version.String()
	if lines := update.NoteLines(got.notes, noteLines); len(lines) > 0 {
		s.line(MarkNone, "", lines...)
	}
	s.line(MarkNone, fmt.Sprintf(s.t.SelfChange, u.Installed, version))
	if err := s.confirmUpdate(ctx, s.t.SelfQuestion); err != nil {
		return res, err
	}
	if err := s.keepChannel(u); err != nil {
		return res, err
	}
	if err := s.askUsePassword(ctx); err != nil {
		return res, err
	}
	if err := s.chainReady(); err != nil {
		return res, err
	}
	if err := s.replace(ctx, got.binary, u.Installed, version.String()); err != nil {
		return res, err
	}
	res.Changed = true
	return res, nil
}

// channel is the channel of this run.
func (s *session) channel(u SelfUpdate) (update.Channel, error) {
	st, err := update.LoadSettings(s.path(update.SettingsPath))
	if err != nil {
		s.line(MarkFailed, fmt.Sprintf(s.t.InstallFailed, err))
		return "", &Error{Code: proto.CodeInternal, Err: err}
	}
	switch {
	case u.Channel != "":
		return u.Channel, nil
	case st.Channel != "":
		return st.Channel, nil
	}
	return update.DefaultChannel(u.Installed), nil
}

// keepChannel saves --channel for the machine. RunSelfUpdate calls it once
// the update goes on, or when the channel has nothing newer to install.
func (s *session) keepChannel(u SelfUpdate) error {
	if u.Channel == "" {
		return nil
	}
	path := s.path(update.SettingsPath)
	st, err := update.LoadSettings(path)
	if err == nil {
		st.Channel = u.Channel
		err = update.SaveSettings(path, st)
	}
	if err != nil {
		s.line(MarkFailed, fmt.Sprintf(s.t.InstallFailed, err))
		return &Error{Code: proto.CodeInternal, Err: err}
	}
	s.line(MarkOK, fmt.Sprintf(s.t.SelfChannelSaved, u.Channel))
	return nil
}

// marker refuses to change a binary that a user other than root can
// change, or a folder on its way or LibDir with its parents. The
// installed-by marker only picks the message: without it, aeat most
// likely came from a package. A good install writes the marker.
func (s *session) marker() error {
	if err := s.binaryDir(s.t.NothingChanged); err != nil {
		return err
	}
	u, err := unsafeBinary(s.d.Root, s.d.Owner)
	switch {
	case err != nil:
		s.line(MarkFailed, fmt.Sprintf(s.t.InstallFailed, err))
		return &Error{Code: proto.CodeInternal, Err: err}
	case u == nil:
		return nil
	case u.Fault != faultMissing && s.installedBySh():
		sec := s.lang.Sec()
		s.fix(MarkFailed, fmt.Sprintf(binaryFault(sec, u.Fault), u.Path), sec.BinaryFixFile)
		return refuse("%s: only root may change it", u.Path)
	}
	s.fix(MarkFailed, s.t.SelfNotInstallSh, s.t.SelfPackageManager)
	return refuse("not installed by %s", MarkerInstallSh)
}

// installedBySh reports whether the marker names install.sh.
func (s *session) installedBySh() bool {
	data, err := readFileNoFollow(s.path(MarkerPath))
	return err == nil && strings.TrimSpace(string(data)) == MarkerInstallSh
}

func (s *session) writeMarker() error {
	c := &changes{root: s.d.Root, run: s.d.Run}
	if err := c.mkdir(LibDir, modeLibDir); err != nil {
		return err
	}
	return c.writeAs(MarkerPath, []byte(MarkerInstallSh+"\n"), modeMarker, &s.d.Owner)
}

// previousBinary reads PreviousPath after checking that only owner can
// change it, LibDir and the folders above. It returns fs.ErrNotExist when
// there is no previous binary.
func previousBinary(root string, owner Owner) ([]byte, error) {
	if u, err := unsafeLibDir(root, owner); err != nil {
		return nil, err
	} else if u != nil {
		return nil, fmt.Errorf("%s is not safe for %s", u.Path, PreviousPath)
	}
	if u, err := unsafeRegularFile(root, PreviousPath, owner); err != nil {
		return nil, err
	} else if u != nil {
		if u.Fault == faultMissing {
			return nil, fs.ErrNotExist
		}
		return nil, fmt.Errorf("%s is not safe for %s", u.Path, PreviousPath)
	}
	return readFileNoFollow(filepath.Join(root, PreviousPath))
}

// pick chooses the release: the one named, or the newest of the channel
// when it is newer than the installed version. An empty tag: nothing to do.
func (s *session) pick(ctx context.Context, u SelfUpdate, ch update.Channel, installed update.Version, known bool) (update.Release, error) {
	list, err := u.Source.Releases(ctx)
	if err != nil {
		s.fix(MarkFailed, fmt.Sprintf(s.t.SelfFetchFailed, err), "sudo aeat update --from DIR")
		return update.Release{}, &Error{Code: proto.CodeInternal, Err: err}
	}
	if u.Version != "" {
		for _, r := range list {
			if r.Tag == u.Version {
				return r, nil
			}
		}
		s.line(MarkFailed, fmt.Sprintf(s.t.SelfNoRelease, u.Version))
		return update.Release{}, fail(CodeInvalidRelease, "no release %s", u.Version)
	}
	if !known {
		s.line(MarkWarning, fmt.Sprintf(s.t.SelfDevBuild, u.Installed))
		if u.Check {
			return update.Release{}, nil
		}
		return update.Release{}, fail(CodeInvalidRelease, "unknown installed version %q", u.Installed)
	}
	r, ok := update.Newest(list, ch)
	if v, vok := update.ParseVersion(r.Tag); !ok || !vok || v.Compare(installed) <= 0 {
		s.line(MarkOK, fmt.Sprintf(s.t.SelfUpToDate, u.Installed, ch))
		return update.Release{}, nil
	}
	return r, nil
}

// fetch downloads the sums and the binary of a release and checks the
// hash, all in memory.
func (s *session) fetch(ctx context.Context, u SelfUpdate, r update.Release) (*download, error) {
	name := s.binaryAsset(u.Arch)
	files := map[string][]byte{}
	for _, f := range []struct {
		name  string
		limit int64
	}{{update.SumsFile, update.MaxSums}, {name, update.MaxBinary}} {
		a, ok := r.Asset(f.name)
		if !ok {
			s.line(MarkFailed, fmt.Sprintf(s.t.SelfFetchFailed, fmt.Sprintf("%s: no %s", r.Tag, f.name)))
			return nil, fail(CodeInvalidRelease, "%s has no %s", r.Tag, f.name)
		}
		data, err := u.Source.Download(ctx, a, f.limit)
		if err != nil {
			s.fix(MarkFailed, fmt.Sprintf(s.t.SelfFetchFailed, err), "sudo aeat update --from DIR")
			return nil, &Error{Code: proto.CodeInternal, Err: err}
		}
		files[f.name] = data
	}
	if err := s.verify(u, files[update.SumsFile], files[name]); err != nil {
		return nil, err
	}
	return &download{tag: r.Tag, notes: r.Notes, binary: files[name]}, nil
}

// fromFolder reads SHA256SUMS and the binary from a folder and checks the
// hash. The folder belongs to the person: aeat changes nothing in it.
func (s *session) fromFolder(u SelfUpdate) (*download, error) {
	name := s.binaryAsset(u.Arch)
	files := map[string][]byte{}
	for _, f := range []struct {
		name  string
		limit int64
	}{{update.SumsFile, update.MaxSums}, {name, update.MaxBinary}} {
		data, err := readLimited(filepath.Join(u.From, f.name), f.limit)
		if err != nil {
			s.line(MarkFailed, fmt.Sprintf(s.t.SelfFetchFailed, err))
			return nil, fail(CodeInvalidRelease, "%v", err)
		}
		files[f.name] = data
	}
	if err := s.verify(u, files[update.SumsFile], files[name]); err != nil {
		return nil, err
	}
	return &download{tag: u.Version, binary: files[name]}, nil
}

func readLimited(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s: %w", path, update.ErrTooLarge)
	}
	return data, nil
}

// binaryAsset is the name of the binary of a release for this system:
// aeat_linux_amd64, aeat_darwin_arm64.
func (s *session) binaryAsset(arch string) string { return "aeat_" + s.goos() + "_" + arch }

// verify checks the hash of the binary against SHA256SUMS.
// There is no way around it: no flag skips it.
func (s *session) verify(u SelfUpdate, sums, binary []byte) error {
	if err := update.CheckSum(sums, s.binaryAsset(u.Arch), bytes.NewReader(binary)); err != nil {
		s.line(MarkFailed, fmt.Sprintf(s.t.SelfVerifyFailed, err))
		return &Error{Code: CodeUnverified, Err: err}
	}
	s.line(MarkOK, fmt.Sprintf(s.t.SelfVerified, update.SumsFile))
	return nil
}

// stage writes the verified binary to a folder of root and asks it its
// version. A release must hold the binary of its tag.
func (s *session) stage(ctx context.Context, got *download) (update.Version, error) {
	c := &changes{root: s.d.Root, run: s.d.Run}
	mode := fs.FileMode(modeStaged)
	if s.mac() {
		// The keychain child that authorizes it runs as ServiceUser.
		mode = modeBinary
	}
	err := c.mkdir(LibDir, modeLibDir)
	if err == nil {
		err = atomicfile.Write(s.path(stagedPath), got.binary, mode, &s.d.Owner)
	}
	if err != nil {
		s.line(MarkFailed, fmt.Sprintf(s.t.InstallFailed, err))
		return update.Version{}, &Error{Code: proto.CodeInternal, Err: err}
	}
	v, verr := s.versionOf(ctx, s.path(stagedPath))
	if verr == nil && got.tag != "" && v.String() != got.tag {
		verr = fmt.Errorf("the binary is %s, not %s", v, got.tag)
	}
	if verr != nil {
		_ = removeFile(s.path(stagedPath))
		said := v.String()
		if said == "" {
			said = "?"
		}
		s.line(MarkFailed, fmt.Sprintf(s.t.SelfWrongVersion, said, got.tag))
		return update.Version{}, &Error{Code: CodeUnverified, Err: verr}
	}
	return v, nil
}

// versionOf runs bin --version, which prints "aeat VERSION".
func (s *session) versionOf(ctx context.Context, bin string) (update.Version, error) {
	out, err := s.d.Run.Run(ctx, nil, bin, "--version")
	if err != nil {
		return update.Version{}, err
	}
	word, _ := strings.CutPrefix(strings.TrimSpace(string(out)), "aeat ")
	v, ok := update.ParseVersion(word)
	if !ok {
		return update.Version{}, fmt.Errorf("%s --version: %q", bin, out)
	}
	return v, nil
}

// confirmUpdate asks before the binary changes, with No as the default.
func (s *session) confirmUpdate(ctx context.Context, text string) error {
	if s.o.Yes {
		return nil
	}
	if !s.o.Interactive {
		s.fix(MarkFailed, s.t.SelfNeedsYes, "sudo aeat update --yes")
		return refuse("no terminal and no --yes")
	}
	a, err := s.d.UI.Ask(ctx, Question{ID: QuestionUpdate, Kind: AskConfirm, Text: text, Yes: s.t.Yes, No: s.t.No})
	if err == nil && !a.Yes {
		err = errDeclined
	}
	if err != nil {
		return s.stopped(ctx, err)
	}
	return nil
}

// configured reads the configuration of the broker of this machine; false
// on a machine with the CLI only.
func (s *session) configured() (config.Settings, bool) {
	st, err := s.readSettings()
	return st, err == nil
}

// askUsePassword asks for the password of a broker that asks one at each
// use, so that the self-test can sign. Without a terminal, the check is
// a status call.
func (s *session) askUsePassword(ctx context.Context) error {
	st, ok := s.configured()
	if !ok || st.Approval != config.ApprovalHuman || !s.o.Interactive {
		return nil
	}
	pw, err := s.password1(ctx, Secret{Text: s.t.CurrentPasswordQ, Prompt: s.t.CurrentPassword})
	if err != nil {
		return s.stopped(ctx, err)
	}
	s.password = pw
	return nil
}

// replace keeps the installed binary as the previous one, installs the
// new one and checks it. Any failure puts the previous one back.
func (s *session) replace(ctx context.Context, binary []byte, from, to string) error {
	defer clear(s.password)
	if err := s.authorizeStaged(ctx, to); err != nil {
		return err
	}
	old, err := readFileNoFollow(s.path(BinaryPath))
	if err == nil {
		c := &changes{root: s.d.Root, run: s.d.Run}
		if err = c.mkdir(LibDir, modeLibDir); err == nil {
			err = atomicfile.Write(s.path(PreviousPath), old, modeBinary, &s.d.Owner)
		}
	}
	if err != nil {
		s.line(MarkFailed, fmt.Sprintf(s.t.InstallFailed, err), s.t.NothingChanged)
		return &Error{Code: proto.CodeInternal, Err: err}
	}
	if err := atomicfile.Write(s.path(BinaryPath), binary, modeBinary, &s.d.Owner); err != nil {
		s.line(MarkFailed, fmt.Sprintf(s.t.SelfRolledBack, s.t.SelfStepInstall, err, from))
		return &Error{Code: CodeRolledBack, Err: err}
	}
	if step, err := s.activate(ctx, to); err != nil {
		return s.putBack(ctx, old, from, step, err)
	}
	if err := s.writeMarker(); err != nil {
		return s.putBack(ctx, old, from, s.t.SelfStepInstall, err)
	}
	s.relabel(ctx, BinaryPath, PreviousPath)
	s.line(MarkOK, fmt.Sprintf(s.t.SelfInstalled, to))
	return nil
}

// activate checks that the installed binary starts as version want, then
// on a machine with a broker runs its setup --update and the self-test.
// It names the step that failed.
func (s *session) activate(ctx context.Context, want string) (string, error) {
	v, err := s.versionOf(ctx, s.path(BinaryPath))
	if err == nil && want != "" && v.String() != want {
		err = fmt.Errorf("the installed binary is %s, not %s", v, want)
	}
	if err != nil {
		return s.t.SelfStepStart, err
	}
	st, ok := s.configured()
	if !ok {
		return "", nil
	}
	if _, err := s.d.Run.Run(ctx, nil, s.path(BinaryPath), "--lang", string(s.lang), "setup", "--update"); err != nil {
		return s.t.SelfStepSetup, err
	}
	if st.Approval == config.ApprovalHuman && s.password == nil {
		s.line(MarkNone, s.t.SelfHumanNoTTY)
		if _, perr := s.d.Broker.Status(ctx); perr != nil {
			return s.t.SelfStepSelftest, perr
		}
		return "", nil
	}
	if serr := s.selftest(ctx); serr != nil {
		return s.t.SelfStepSelftest, serr
	}
	return "", nil
}

// putBack installs the previous binary again, runs its setup --update and
// the self-test, and says in one line what failed and that it is back.
func (s *session) putBack(ctx context.Context, old []byte, from, step string, cause error) error {
	ctx = context.WithoutCancel(ctx)
	err := atomicfile.Write(s.path(BinaryPath), old, modeBinary, &s.d.Owner)
	if err == nil {
		_, err = s.activate(ctx, "")
	}
	if err != nil {
		s.line(MarkFailed, fmt.Sprintf(s.t.SelfRollbackFailed, step, err))
		return &Error{Code: proto.CodeInternal, Err: errors.Join(cause, err)}
	}
	s.line(MarkFailed, fmt.Sprintf(s.t.SelfRolledBack, step, cause, from))
	return &Error{Code: CodeRolledBack, Err: cause}
}

// KeyUpdateCheck is the setting of the daily look for a new version, for
// every user of the machine.
const (
	KeyUpdateCheck = "update.check"
	UpdateCheckOn  = "on"
	UpdateCheckOff = "off"
)

// SetUpdateCheck is aeat config set update.check on|off. It needs no
// broker: a machine with the CLI only has the setting too.
func SetUpdateCheck(_ context.Context, d Deps, o Options, value string) error {
	s := newSession(d, o)
	if value != UpdateCheckOn && value != UpdateCheckOff {
		s.line(MarkFailed, s.t.SelfCheckValue)
		return refuse("%s %q", KeyUpdateCheck, value)
	}
	path := s.path(update.SettingsPath)
	st, err := update.LoadSettings(path)
	if err == nil {
		on := value == UpdateCheckOn
		st.Check = &on
		err = update.SaveSettings(path, st)
	}
	if err != nil {
		s.line(MarkFailed, fmt.Sprintf(s.t.InstallFailed, err))
		return &Error{Code: proto.CodeInternal, Err: err}
	}
	s.line(MarkOK, fmt.Sprintf(s.t.SelfCheckSet, value))
	return nil
}

// RollBack is aeat update --rollback: the previous binary goes back, its
// setup --update and the self-test run, and the binary it replaces
// becomes the previous one.
func RollBack(ctx context.Context, d Deps, o Options) (SelfUpdated, error) {
	s := newSession(d, o)
	var res SelfUpdated
	if err := s.marker(); err != nil {
		return res, err
	}
	prev, err := previousBinary(s.d.Root, s.d.Owner)
	if errors.Is(err, fs.ErrNotExist) {
		s.line(MarkFailed, s.t.SelfNoPrevious)
		return res, refuse("no previous version")
	}
	if err != nil {
		s.line(MarkFailed, fmt.Sprintf(s.t.SelfVerifyFailed, err))
		return res, &Error{Code: CodeUnverified, Err: err}
	}
	cur, err := readFileNoFollow(s.path(BinaryPath))
	if err != nil {
		s.line(MarkFailed, fmt.Sprintf(s.t.InstallFailed, err))
		return res, &Error{Code: proto.CodeInternal, Err: err}
	}
	pv, err := s.versionOf(ctx, s.path(PreviousPath))
	if err != nil {
		s.line(MarkFailed, fmt.Sprintf(s.t.InstallFailed, err))
		return res, &Error{Code: proto.CodeInternal, Err: err}
	}
	cv, _ := s.versionOf(ctx, s.path(BinaryPath))
	res = SelfUpdated{From: cv.String(), To: pv.String()}
	if err := s.confirmUpdate(ctx, fmt.Sprintf(s.t.SelfBackQuestion, pv)); err != nil {
		return res, err
	}
	if err := s.askUsePassword(ctx); err != nil {
		return res, err
	}
	defer clear(s.password)
	if err := s.chainReady(); err != nil {
		return res, err
	}
	keep, err := s.keepCurrent(ctx)
	if err != nil {
		return res, err
	}
	authorized := []string{BinaryPath}
	if keep {
		authorized = append(authorized, PreviousPath)
		err = atomicfile.Write(s.path(PreviousPath), cur, modeBinary, &s.d.Owner)
	}
	if err == nil {
		err = atomicfile.Write(s.path(BinaryPath), prev, modeBinary, &s.d.Owner)
	}
	if err == nil && !keep {
		err = os.Remove(s.path(PreviousPath))
	}
	if err != nil {
		s.line(MarkFailed, fmt.Sprintf(s.t.InstallFailed, err))
		return res, &Error{Code: proto.CodeInternal, Err: err}
	}
	if step, err := s.activate(ctx, pv.String()); err != nil {
		s.line(MarkFailed, fmt.Sprintf(s.t.SelfRollbackFailed, step, err))
		return res, &Error{Code: proto.CodeInternal, Err: err}
	}
	res.Changed = true
	s.relabel(ctx, authorized...)
	s.line(MarkOK, fmt.Sprintf(s.t.SelfBack, pv))
	return res, nil
}
