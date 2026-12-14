package setup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/uesteibar/aeat-cli/internal/aeat"
	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/i18n"
	"github.com/uesteibar/aeat-cli/internal/nif"
	"github.com/uesteibar/aeat-cli/internal/p12"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/selfsigned"
	"github.com/uesteibar/aeat-cli/internal/soap"
	"github.com/uesteibar/aeat-cli/internal/system"
)

const (
	passwordTries = 3
	// aeatCodeNIFUnknown is the Consulta error of a NIF outside the census.
	aeatCodeNIFUnknown = "01"
	tlsName            = "aeat broker"
	nextCommand        = "aeat notifications list --pending"
	connectCommand     = "aeat connect "
	approveCommand     = "sudo aeat callers approve <CODE>"
	securityCommand    = "aeat security"
	doctorCommand      = "aeat doctor"
	agentGuideCommand  = "aeat agent-guide"
	noTPMFix           = "sudo aeat setup --cert %s --no-tpm"
	comparecerOnFix    = "sudo aeat config set " + KeyComparecer + " " + config.ComparecerOn
	certificatesOnFix  = "sudo aeat config set " + KeyCertificatesRequest + " " + config.CertificatesRequestOn
	listSeparator      = ", "
	detailSeparator    = " · "
	pendingSeparator   = "; "
	stepFormat         = "%d/%d"
)

// session is one run of setup.
type session struct {
	d     Deps
	o     Options
	lang  i18n.Lang
	t     *i18n.Setup
	start time.Time
	env   aeat.Environment // of the installation; preproduction marks every screen

	cert     []byte      // the .p12 file
	certInfo os.FileInfo // device and inode of the .p12 that was read
	noTPM    bool        // encrypt without the TPM
	keyTPM   bool        // the key goes inside the TPM
	probed   bool        // the TPM imported a probe key: RSA-2048 fits
	listen   string      // ADDRESS:PORT of a dedicated device
	allUsers bool
	callers  []string
	exposed  []string // callers whose root risk was accepted
	census   *Event   // the census name line of the summary, when it says something

	password  []byte // of a broker that asks one at each use
	serviceID *Owner // UID/GID of ServiceUser on macOS once created or checked
	fits      bool   // the TPM could hold the key (tpmFits)
	fitsKnown bool

	asked int // questions numbered so far
	total int // questions the run numbers; with one or none, no numbers show

	checking bool     // the checks run: what passes joins one line
	passed   []string // checks that passed
	held     []Event  // what the checks found wrong, shown after that line
}

// Run is aeat setup. A machine that has a broker gets flow C: its state
// and what can change.
func Run(ctx context.Context, d Deps, o Options) error {
	s := newSession(d, o)
	if err := s.linuxOnly(); err != nil {
		return err
	}
	if _, err := os.Stat(s.path(ConfigPath)); err == nil {
		return s.rerun(ctx)
	}
	if o.Update || o.TPMKey {
		s.line(MarkFailed, s.t.NotSetUp)
		return fail(proto.CodeNotSetUp, "not set up")
	}
	return s.install(ctx)
}

func newSession(d Deps, o Options) *session {
	if d.Now == nil {
		d.Now = time.Now
	}
	s := &session{d: d, o: o, lang: o.Lang, t: o.Lang.S(), start: d.Now(), env: aeat.Production}
	switch {
	case o.Dev != nil:
		s.env = aeat.Dev
	case o.Env != "":
		s.env = o.Env
	}
	return s
}

// envLine says that the installation talks to the AEAT test environment.
func (s *session) envLine() {
	if s.env == aeat.Preproduction {
		s.line(MarkWarning, s.lang.Preproduction())
	}
}

func (s *session) path(p string) string { return filepath.Join(s.d.Root, p) }

func (s *session) show(e Event) { s.d.UI.Show(e) }

func (s *session) line(m Mark, text string, lines ...string) {
	s.show(Event{Kind: KindLine, Mark: m, Text: text, Lines: lines})
}

// fix is a line with the command that fixes it.
func (s *session) fix(m Mark, text, command string) {
	s.show(Event{Kind: KindLine, Mark: m, Text: text, Hint: command})
}

// step numbers the next question: "2/5", or nothing when the run asks
// one question or none.
func (s *session) step() string {
	s.asked++
	if s.total <= 1 {
		return ""
	}
	return fmt.Sprintf(stepFormat, s.asked, s.total)
}

// countSteps counts the questions of an install: those asked so far and
// those its options leave to ask. The address takes the place of the
// callers on a dedicated device. The password is always the last.
func (s *session) countSteps() {
	n := s.asked + 1
	if s.o.CertFile == "" {
		n++
	}
	if s.o.Location == "" {
		n++
	}
	switch {
	case s.o.Location == LocationDedicated:
		if s.o.Listen == "" {
			n++
		}
	case !s.o.AllUsers && len(s.o.Callers) == 0:
		n++
	}
	if s.o.Interactive {
		if s.o.Comparecer == "" {
			n++
		}
		if s.o.Certificates == "" {
			n++
		}
	}
	if s.asksApproval() {
		n++
	}
	s.total = n
}

// checked runs checks. What passes makes one line, "This machine" and the
// checks; what they found wrong follows it, the failure that stopped them
// last.
func (s *session) checked(ctx context.Context, checks ...func(context.Context) error) error {
	s.checking = true
	var err error
	for _, c := range checks {
		if err = c(ctx); err != nil {
			break
		}
	}
	s.checking = false
	if len(s.passed) > 0 {
		s.show(Event{Kind: KindLine, Mark: MarkOK, Text: s.t.ThisMachine, Detail: strings.Join(s.passed, detailSeparator)})
	}
	for _, e := range s.held {
		s.show(e)
	}
	s.passed, s.held = nil, nil
	return err
}

// pass is a check that passed.
func (s *session) pass(text string) {
	if s.checking {
		s.passed = append(s.passed, text)
		return
	}
	s.line(MarkOK, text)
}

// report is a check that found something wrong.
func (s *session) report(e Event) {
	e.Kind = KindLine
	if s.checking {
		s.held = append(s.held, e)
		return
	}
	s.show(e)
}

// refuse ends a run that stopped before installing anything.
func refuse(format string, args ...any) *Error {
	return fail(proto.CodeInvalidArgument, format, args...)
}

// stopped turns the end of a question into the error of the run.
func (s *session) stopped(ctx context.Context, err error) error {
	switch {
	case ctx.Err() != nil:
		s.line(MarkFailed, s.t.Interrupted, s.t.NothingChanged)
		return &Error{Code: CodeInterrupted, Err: ctx.Err()}
	case errors.Is(err, errDeclined):
		s.line(MarkNone, s.t.NothingChanged)
		return &Error{Code: CodeDeclined, Err: err}
	}
	var se *Error
	if errors.As(err, &se) {
		return se
	}
	return &Error{Code: proto.CodeInternal, Err: err}
}

func (s *session) install(ctx context.Context) error {
	defer clear(s.password)
	if s.mac() && s.o.Location == "" {
		s.o.Location = LocationHere
	}
	if !s.o.Interactive {
		if m := Missing(s.o); len(m) > 0 {
			s.line(MarkFailed, fmt.Sprintf(s.t.MissingFlags, strings.Join(m, listSeparator)))
			return refuse("missing flags: %s", strings.Join(m, listSeparator))
		}
	}
	if s.o.CensusName != "" {
		name, ok := nif.Name(s.o.CensusName)
		if !ok {
			s.line(MarkFailed, fmt.Sprintf(s.t.CensusNameValue, nif.MaxNameLength))
			return refuse("census name")
		}
		s.o.CensusName = name
	}
	s.show(Event{Kind: KindBanner, Lines: append(slices.Clone(Logo), i18n.Tagline)})
	s.envLine()
	s.countSteps()
	steps := []func(context.Context) error{
		s.language, s.certPath, s.checks, s.protection, s.approval, s.location, s.chooseCallers, s.comparecer, s.certificates, s.confirmDelete,
	}
	for _, step := range steps {
		if err := step(ctx); err != nil {
			return s.stopped(ctx, err)
		}
	}
	id, err := s.unlock(ctx)
	if err != nil {
		return s.stopped(ctx, err)
	}
	if s.mac() {
		if err := s.macKey(id); err != nil {
			return err
		}
	} else {
		s.keyFits(id.Signer.Public())
		if s.human() && !s.keyTPM {
			return s.needsTPM(s.t.NothingInstalled)
		}
	}

	c := &changes{root: s.d.Root, run: s.d.Run}
	if err := s.apply(ctx, c, id); err != nil {
		s.line(MarkFailed, fmt.Sprintf(s.t.InstallFailed, err))
		return s.undo(ctx, c, &Error{Code: proto.CodeInternal, Err: err})
	}
	if err := s.selftest(ctx); err != nil {
		return s.undo(ctx, c, err)
	}
	if ctx.Err() != nil {
		return s.undo(ctx, c, nil)
	}
	s.learnCensusName(ctx, p12.HolderName(id.Leaf()))
	s.deleteCert()
	s.summary()
	return nil
}

// undo removes what setup installed and keeps the .p12. A nil err means
// the run was interrupted.
func (s *session) undo(ctx context.Context, c *changes, err *Error) error {
	if ctx.Err() != nil {
		s.line(MarkFailed, s.t.Interrupted)
		err = &Error{Code: CodeInterrupted, Err: ctx.Err()}
	}
	if rerr := c.rollback(ctx); rerr != nil {
		s.line(MarkWarning, fmt.Sprintf(s.t.InstallFailed, rerr))
	}
	s.line(MarkNone, fmt.Sprintf(s.t.RolledBack, filepath.Base(s.o.CertFile)))
	if err != nil && err.Code == proto.CodeAEATUnreachable {
		s.line(MarkNone, fmt.Sprintf(s.t.TryAgain, s.o.CertFile))
	}
	return err
}

func (s *session) language(ctx context.Context) error {
	if s.o.AskLang && s.o.Interactive {
		a, err := s.d.UI.Ask(ctx, Question{
			ID: QuestionLanguage, Kind: AskChoice, Text: s.t.LanguageQuestion, Default: string(s.lang),
			Options: []Option{
				{Value: string(i18n.ES), Label: i18n.ES.S().LanguageName},
				{Value: string(i18n.EN), Label: i18n.EN.S().LanguageName},
			},
		})
		if err != nil {
			return err
		}
		if l, ok := i18n.Parse(first(a.Values)); ok {
			s.lang, s.t = l, l.S()
		}
	}
	s.line(MarkOK, fmt.Sprintf(s.t.LanguageChosen, s.t.LanguageName))
	return nil
}

func first(values []string) string {
	if len(values) == 0 {
		return ""
	}
	return values[0]
}

// certPath asks for the .p12 of a first setup when no flag gave it.
func (s *session) certPath(ctx context.Context) error {
	return s.askCertPath(ctx, s.t.CertPathQuestion)
}

// newCertPath asks for the .p12 that replaces the certificate in use.
func (s *session) newCertPath(ctx context.Context) error {
	return s.askCertPath(ctx, s.t.NewCertQuestion)
}

func (s *session) askCertPath(ctx context.Context, text string) error {
	if s.o.CertFile == "" {
		step := s.step()
		for s.o.CertFile == "" {
			a, err := s.d.UI.Ask(ctx, Question{ID: QuestionCertPath, Kind: AskText, Step: step, Text: text})
			if err != nil {
				return err
			}
			s.o.CertFile = strings.TrimSpace(a.Text)
		}
	}
	s.o.CertFile = s.expandHome(s.o.CertFile)
	return nil
}

// checks reads the machine. It stops when systemd or the TPM is missing,
// and warns about the disk and the place of the .p12.
func (s *session) checks(ctx context.Context) error {
	if s.mac() {
		return s.macChecks(ctx)
	}
	return s.checked(ctx, s.systemd, s.tpm, s.keyCheck, s.disk,
		func(context.Context) error { return s.binaryDir(s.t.NothingInstalled) }, s.readCert)
}

func (s *session) systemd(ctx context.Context) error {
	v, err := s.d.Machine.SystemdVersion(ctx)
	switch {
	case err != nil:
		s.report(Event{Mark: MarkFailed, Text: fmt.Sprintf(s.t.SystemdUnknown, err)})
		return refuse("systemd version: %v", err)
	case v < MinSystemd:
		s.report(Event{Mark: MarkFailed, Text: fmt.Sprintf(s.t.SystemdTooOld, v, MinSystemd)})
		return refuse("systemd %d", v)
	}
	s.pass(fmt.Sprintf(s.t.Systemd, v))
	return nil
}

func (s *session) tpm(ctx context.Context) error {
	err := s.d.Machine.TPM(ctx)
	switch {
	case err == nil:
		s.pass(s.t.TPM)
	case s.o.NoTPM:
		s.noTPM = true
		s.report(Event{Mark: MarkWarning, Text: s.t.NoTPMAccepted})
	default:
		s.report(Event{Mark: MarkFailed, Text: s.t.NoTPM, Hint: fmt.Sprintf(noTPMFix, s.o.CertFile)})
		return refuse("no TPM2: %v", err)
	}
	return nil
}

func (s *session) disk(context.Context) error {
	enc, err := s.d.Machine.RootEncryption()
	switch {
	case err != nil:
		s.report(Event{Mark: MarkWarning, Text: fmt.Sprintf(s.t.DiskUnknown, err)})
	case !enc.Known:
		s.report(Event{Mark: MarkWarning, Text: fmt.Sprintf(s.t.DiskUnknown, enc.FSType)})
	case enc.Encrypted:
		s.pass(s.t.DiskEncrypted)
	default:
		s.report(Event{Mark: MarkWarning, Text: s.t.DiskPlain})
	}
	return nil
}

// readCert reads the .p12 into memory and says where it lives. It reads
// only a regular file, never through a link, and keeps the file's identity
// so that wipe can tell whether the path still names it.
func (s *session) readCert(context.Context) error {
	data, info, err := readRegular(s.o.CertFile)
	if errors.Is(err, errNotRegular) {
		s.report(Event{Mark: MarkFailed, Text: fmt.Sprintf(s.t.CertNotRegular, s.o.CertFile), Lines: []string{s.t.NothingInstalled}})
		return refuse("read %s: %v", s.o.CertFile, err)
	}
	if errors.Is(err, errTooLarge) {
		s.report(Event{Mark: MarkFailed, Text: fmt.Sprintf(s.t.CertTooLarge, s.o.CertFile, maxCertFile>>20), Lines: []string{s.t.NothingInstalled}})
		return refuse("read %s: %v", s.o.CertFile, err)
	}
	if err != nil {
		s.report(Event{Mark: MarkFailed, Text: fmt.Sprintf(s.t.CertUnreadable, s.o.CertFile, pathError(err))})
		return refuse("read %s: %v", s.o.CertFile, err)
	}
	s.cert, s.certInfo = data, info
	onDisk := s.t.CertOnDisk
	if s.mac() {
		onDisk = s.t.CertOnDiskMac
	}
	where, err := s.d.Machine.FileSystemOf(s.o.CertFile)
	switch {
	case err != nil:
		s.report(Event{Mark: MarkWarning, Text: fmt.Sprintf(onDisk, filepath.Base(s.o.CertFile), err)})
	case where.Memory:
		s.pass(s.t.CertInMemory)
	default:
		s.report(Event{Mark: MarkWarning, Text: fmt.Sprintf(onDisk, filepath.Base(s.o.CertFile), where.Name)})
	}
	return nil
}

// pathError drops the path that the error repeats.
func pathError(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}

// protection is the one sentence on how aeat protects the key.
func (s *session) protection(context.Context) error {
	s.show(Event{Kind: KindParagraph, Text: s.t.Protection + " " + s.t.ProtectionStrong, Strong: s.t.ProtectionStrong})
	return nil
}

func (s *session) location(ctx context.Context) error {
	if s.o.Location == "" {
		a, err := s.d.UI.Ask(ctx, Question{
			ID: QuestionLocation, Kind: AskChoice, Step: s.step(), Text: s.t.LocationQuestion, Hint: s.t.ChoiceHint,
			Default: string(LocationHere),
			Options: []Option{
				{Value: string(LocationHere), Label: s.t.LocationHere},
				{Value: string(LocationDedicated), Label: s.t.LocationDedicated, Note: s.t.LocationDedicatedNote},
			},
		})
		if err != nil {
			return err
		}
		s.o.Location = Location(first(a.Values))
		s.countSteps()
	}
	switch s.o.Location {
	case LocationHere:
		s.line(MarkOK, s.t.LocationChosenHere)
		return nil
	case LocationDedicated:
		if s.mac() {
			s.line(MarkFailed, s.t.MacNoDedicated, s.t.NothingInstalled)
			return refuse("a dedicated device on macOS")
		}
		s.line(MarkOK, s.t.LocationChosenDevice)
		return s.address(ctx)
	}
	return refuse("location %q", s.o.Location)
}

// address sets the network address of a dedicated device.
func (s *session) address(ctx context.Context) error {
	addr := s.o.Listen
	if addr == "" {
		q := s.addressQuestion(ctx)
		q.Step = s.step()
		a, err := s.d.UI.Ask(ctx, q)
		if err != nil {
			return err
		}
		addr = first(a.Values)
	}
	for {
		if addr != "" && addr != ValueOther {
			listen, ok := hostPort(addr)
			if ok {
				s.listen = listen
				s.show(Event{Kind: KindLine, Mark: MarkOK, Text: fmt.Sprintf(s.t.Listening, listen), Detail: s.t.ListeningDetail})
				return nil
			}
			s.line(MarkFailed, fmt.Sprintf(s.t.AddressInvalid, addr))
			if !s.o.Interactive {
				return refuse("address %q", addr)
			}
		}
		a, err := s.d.UI.Ask(ctx, Question{ID: QuestionAddressText, Kind: AskText, Text: s.t.AddressPrompt})
		if err != nil {
			return err
		}
		addr = strings.TrimSpace(a.Text)
	}
}

func (s *session) addressQuestion(ctx context.Context) Question {
	q := Question{ID: QuestionAddress, Kind: AskChoice, Text: s.t.AddressQuestion, Hint: s.t.ChoiceHint}
	if ts, err := s.d.Machine.Tailscale(ctx); err == nil {
		if ts.Name != "" {
			q.Options = append(q.Options, Option{Value: ts.Name, Label: ts.Name, Note: s.t.AddressTailscaleName})
		}
		for _, a := range ts.Addresses {
			q.Options = append(q.Options, Option{Value: a, Label: a, Note: s.t.AddressTailscaleIP})
		}
	}
	if addrs, err := s.d.Machine.LocalAddresses(); err == nil {
		for _, a := range addrs {
			q.Options = append(q.Options, Option{Value: a, Label: a, Note: s.t.AddressLocal})
		}
	}
	q.Options = append(q.Options, Option{Value: ValueOther, Label: s.t.AddressOther})
	q.Default = q.Options[0].Value
	return q
}

// hostPort adds the default port to a name or an IP and checks the result.
func hostPort(addr string) (string, bool) {
	if strings.ContainsAny(addr, " \t/\"\\") {
		return "", false
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		host, port = strings.Trim(addr, "[]"), DefaultPort
	}
	p, err := strconv.Atoi(port)
	if host == "" || err != nil || p < 1 || p > 65535 {
		return "", false
	}
	return net.JoinHostPort(host, port), true
}

func (s *session) comparecer(ctx context.Context) error {
	if s.o.Comparecer == "" && s.o.Interactive {
		a, err := s.d.UI.Ask(ctx, Question{
			ID: QuestionComparecer, Kind: AskChoice, Step: s.step(), Text: s.t.ComparecerQuestion, Hint: s.t.ChoiceHint,
			Lines: []string{s.t.ComparecerExplain}, Default: config.ComparecerOff,
			Options: []Option{
				{Value: config.ComparecerOff, Label: s.t.No},
				{Value: config.ComparecerOn, Label: s.t.Yes},
			},
		})
		if err != nil {
			return err
		}
		s.o.Comparecer = first(a.Values)
	}
	switch s.o.Comparecer {
	case "", config.ComparecerOff:
		s.o.Comparecer = config.ComparecerOff
		s.line(MarkOK, fmt.Sprintf(s.t.ComparecerChosen, s.t.ComparecerDenied))
	case config.ComparecerOn:
		s.line(MarkOK, fmt.Sprintf(s.t.ComparecerChosen, s.t.ComparecerAllowed))
		s.line(MarkWarning, s.t.ComparecerWarning)
	default:
		return refuse("comparecer %q", s.o.Comparecer)
	}
	return nil
}

// certificatesQuestion asks whether the broker may request tax
// certificates on the Sede. No is the default.
func (s *session) certificatesQuestion() Question {
	return Question{
		ID: QuestionCertificates, Kind: AskChoice, Step: s.step(), Text: s.t.CertificatesQuestion, Hint: s.t.ChoiceHint,
		Lines: []string{s.t.CertificatesExplain}, Default: config.CertificatesRequestOff,
		Options: []Option{
			{Value: config.CertificatesRequestOff, Label: s.t.No},
			{Value: config.CertificatesRequestOn, Label: s.t.Yes},
		},
	}
}

func (s *session) certificates(ctx context.Context) error {
	if s.o.Certificates == "" && s.o.Interactive {
		a, err := s.d.UI.Ask(ctx, s.certificatesQuestion())
		if err != nil {
			return err
		}
		s.o.Certificates = first(a.Values)
	}
	switch s.o.Certificates {
	case "", config.CertificatesRequestOff:
		s.o.Certificates = config.CertificatesRequestOff
		s.line(MarkOK, fmt.Sprintf(s.t.CertificatesChosen, s.t.ComparecerDenied))
	case config.CertificatesRequestOn:
		s.line(MarkOK, fmt.Sprintf(s.t.CertificatesChosen, s.t.ComparecerAllowed))
		s.line(MarkWarning, s.t.CertificatesWarning)
	default:
		return refuse("certificates %q", s.o.Certificates)
	}
	return nil
}

// confirmDelete stops a run without a terminal that has no consent to
// delete the .p12. With a terminal, typing the password is the consent:
// the warning comes right above the prompt.
func (s *session) confirmDelete(context.Context) error {
	if s.o.YesDeleteCert || s.o.Interactive {
		return nil
	}
	return refuse("no %s", FlagYesDeleteCert)
}

// secret is the password question: the warning that the .p12 goes away,
// then the prompt.
func (s *session) secret() Secret {
	warning := fmt.Sprintf(s.t.DeleteWarning, s.o.CertFile)
	return Secret{
		Step: s.step(), Text: s.t.CertQuestion,
		Warning: warning + " " + s.t.DeleteExplain, Strong: warning,
		Prompt: fmt.Sprintf(s.t.PasswordPrompt, filepath.Base(s.o.CertFile)),
	}
}

// unlock asks for the password up to three times and checks the
// certificate in memory.
func (s *session) unlock(ctx context.Context) (*p12.Identity, error) {
	defer clear(s.cert)
	q := s.secret()
	for try := 1; ; try++ {
		pw, err := s.d.UI.Password(ctx, q)
		if errors.Is(err, ErrNoTerminal) {
			s.line(MarkFailed, s.t.NeedTerminal, s.t.NothingInstalled)
			return nil, refuse("%v", err)
		}
		if err != nil {
			return nil, err
		}
		id, err := p12.Load(s.cert, pw, s.d.Now())
		clear(pw)
		if err == nil {
			sum := id.Summary
			s.show(Event{Kind: KindLine, Mark: MarkOK, Text: fmt.Sprintf(s.t.CertChosen, p12.HolderName(id.Leaf())),
				Detail: fmt.Sprintf(s.t.CertDetail, sum.MaskedNIF, s.lang.Date(sum.NotAfter))})
			return id, nil
		}
		if !errors.Is(err, p12.ErrWrongPassword) {
			s.line(MarkFailed, s.certError(err), s.t.NothingInstalled)
			return nil, refuse("certificate: %v", err)
		}
		s.line(MarkFailed, s.t.WrongPassword)
		if try == passwordTries {
			s.line(MarkFailed, s.t.TooManyTries)
			return nil, refuse("three wrong passwords")
		}
	}
}

func (s *session) certError(err error) string {
	var ve *p12.ValidityError
	errors.As(err, &ve)
	switch {
	case errors.Is(err, p12.ErrNoPrivateKey):
		return s.t.NoPrivateKey
	case errors.Is(err, p12.ErrExpired) && ve != nil:
		return fmt.Sprintf(s.t.Expired, s.lang.Date(ve.Summary.NotAfter))
	case errors.Is(err, p12.ErrNotYetValid) && ve != nil:
		return fmt.Sprintf(s.t.NotYetValid, s.lang.Date(ve.Summary.NotBefore))
	}
	return s.t.Unsupported
}

// settings is the configuration of this installation.
func (s *session) settings() config.Settings {
	st := config.Settings{
		Environment: string(s.env),
		Comparecer:  s.o.Comparecer,
		LocalAll:    s.allUsers,
		Local:       s.callers,

		CertificatesRequest: s.o.Certificates,
	}
	if s.listen != "" {
		st.Network = s.listen
		st.ServerIdentity = config.CredentialPrefix + TLSCredential
	}
	st.CensusName = s.o.CensusName
	s.keySettings(&st)
	if d := s.o.Dev; d != nil {
		st.Dev = &config.DevSettings{Endpoint: d.Endpoint, CA: DevCAPath, Now: d.Now}
		if d.AEATTimeout > 0 {
			st.Dev.AEATTimeout = d.AEATTimeout.String()
		}
	}
	return st
}

func (s *session) lookupUID(name string) (uint32, error) {
	u, ok, err := s.d.Machine.LookupUser(name)
	switch {
	case err != nil:
		return 0, err
	case !ok:
		return 0, fmt.Errorf("no user %q", name)
	}
	return u.UID, nil
}

// apply installs the broker. Each step registers its undo in c.
func (s *session) apply(ctx context.Context, c *changes, id *p12.Identity) error {
	if s.mac() {
		return s.applyMac(ctx, c, id)
	}
	conf, err := s.settings().Render()
	if err != nil {
		return err
	}
	if _, err := config.Parse(conf, s.lookupUID); err != nil {
		return err
	}
	groups, err := s.d.Machine.Groups()
	if err != nil {
		return err
	}
	if err := c.group(ctx, groups, s.callers); err != nil {
		return err
	}
	if err := c.copyBinary(s.d.Binary, s.d.Owner); err != nil {
		return err
	}
	if err := s.storeKey(ctx, c, id); err != nil {
		return err
	}
	if s.listen != "" {
		key, err := selfsigned.Generate(tlsName, s.d.Now())
		if err != nil {
			return err
		}
		err = c.encrypt(ctx, TLSCredential, key, s.noTPM)
		clear(key)
		if err != nil {
			return err
		}
	}
	if err := c.mkdir(ConfigDir, modeConfigDir); err != nil {
		return err
	}
	if d := s.o.Dev; d != nil {
		ca, err := os.ReadFile(d.CA)
		if err != nil {
			return err
		}
		if err := c.write(DevCAPath, ca, modeConfig); err != nil {
			return err
		}
	}
	if err := c.write(ConfigPath, conf, modeConfig); err != nil {
		return err
	}
	if err := c.writeUnits(ctx, s.units()); err != nil {
		return err
	}
	if err := c.startUnits(ctx); err != nil {
		return err
	}
	s.line(MarkOK, s.t.Running)
	return nil
}

// selftest asks the new broker for the pending notifications.
func (s *session) selftest(ctx context.Context) *Error {
	r, perr := s.d.Broker.Selftest(ctx, s.approvalReq())
	if perr != nil {
		if ctx.Err() != nil {
			return &Error{Code: CodeInterrupted, Err: ctx.Err()}
		}
		s.line(MarkFailed, s.selftestError(perr))
		return &Error{Code: perr.Code, Err: perr}
	}
	p := s.pending(r)
	s.show(Event{Kind: KindLine, Mark: MarkOK, Text: s.t.Reached, Detail: p.final(s.t.PendingNone), Pending: &p})
	return nil
}

func (s *session) pending(r proto.SelftestResult) Pending {
	p := Pending{Count: r.Pending, One: s.t.CountOne, Many: s.t.CountMany}
	deadline := r.FirstDeadline
	if t, err := time.Parse(time.DateOnly, deadline); err == nil {
		deadline = s.lang.Date(t)
		if t.Year() == s.d.Now().Year() {
			deadline = s.lang.DayMonth(t)
		}
	}
	switch r.Pending {
	case 0:
	case 1:
		p.Deadline = fmt.Sprintf(s.t.DeadlineOne, deadline)
	default:
		p.Deadline = fmt.Sprintf(s.t.DeadlineMany, deadline)
	}
	return p
}

// CountText is the count line while the count shows n.
func (p Pending) CountText(n int) string {
	if n == 1 {
		return p.One
	}
	return fmt.Sprintf(p.Many, n)
}

// final is the line once the count stops; none is the line for nothing
// pending.
func (p Pending) final(none string) string {
	if p.Count == 0 {
		return none
	}
	return p.CountText(p.Count) + pendingSeparator + p.Deadline
}

// selftestError is the line of section 6 for a failed test.
func (s *session) selftestError(e *proto.Error) string {
	switch e.Code {
	case proto.CodeCertRejected:
		if e.Detail == soap.CodeCertificateRevoked {
			return s.t.CertRevoked
		}
		return s.t.CertRefused
	case proto.CodeAEATUnreachable:
		if e.Detail == proto.DetailTimeout {
			return fmt.Sprintf(s.t.AEATTimeout, int(s.aeatTimeout().Seconds()))
		}
		return s.t.AEATNetwork
	case proto.CodeAEATError:
		if e.AEATCode == aeatCodeNIFUnknown {
			return fmt.Sprintf(s.t.NIFUnknown, e.AEATCode)
		}
		return fmt.Sprintf(s.t.AEATError, e.AEATCode, e.AEATMessage)
	}
	if line, ok := BrokerLine(s.o.Lang, e); ok {
		return line
	}
	return fmt.Sprintf(s.t.BrokerFailed, e.Message)
}

func (s *session) aeatTimeout() time.Duration {
	if d := s.o.Dev; d != nil && d.AEATTimeout > 0 {
		return d.AEATTimeout
	}
	return aeat.Timeout
}

// deleteCert overwrites the .p12 with zeros, then removes it. On a disk
// file system old blocks may survive; the checks warned about it.
func (s *session) deleteCert() {
	err := wipe(s.o.CertFile, s.certInfo)
	switch {
	case errors.Is(err, errReplaced):
		s.line(MarkWarning, fmt.Sprintf(s.t.DeleteFailed, s.o.CertFile, s.t.CertReplaced))
		return
	case err != nil:
		s.line(MarkWarning, fmt.Sprintf(s.t.DeleteFailed, s.o.CertFile, pathError(err)))
		return
	}
	s.show(Event{Kind: KindLine, Mark: MarkOK, Text: s.t.Deleted,
		Deleted: &Deleted{Path: s.o.CertFile, Deleting: s.t.Deleting}})
}

// maxCertFile is the most that setup reads of the .p12 file. A file with
// one certificate and its chain is a few kilobytes.
const maxCertFile = 1 << 20

var (
	errTooLarge   = errors.New("the file is over the size limit")
	errNotRegular = errors.New("not a regular file")
	errReplaced   = errors.New("the path no longer names the file that setup read")
)

// noFollow opens without following a link at the last element, and without
// waiting on a FIFO. Root runs setup on a path that another user may control.
const noFollow = syscall.O_NOFOLLOW | syscall.O_NONBLOCK

// readRegular reads a regular file that path names directly, and returns
// its identity.
func readRegular(path string) ([]byte, os.FileInfo, error) {
	before, err := os.Lstat(path)
	if err != nil {
		return nil, nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, nil, errNotRegular
	}
	f, err := os.OpenFile(path, os.O_RDONLY|noFollow, 0)
	if errors.Is(err, syscall.ELOOP) {
		return nil, nil, errNotRegular
	}
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() || !os.SameFile(before, info) {
		return nil, nil, errNotRegular
	}
	// The read has its own limit: the file can grow after the Stat.
	data, err := io.ReadAll(io.LimitReader(f, maxCertFile+1))
	if err != nil {
		return nil, nil, err
	}
	if len(data) > maxCertFile {
		return nil, nil, errTooLarge
	}
	return data, info, nil
}

// wipeChunk is how many zeros wipe writes at a time.
const wipeChunk = 64 << 10

// wipe overwrites the file that readCert read with zeros, up to the size
// it had then, and removes it. Both go through the folder opened first.
// When path no longer names that file (a link, or another file put in its
// place) it writes nothing and returns errReplaced.
func wipe(path string, read os.FileInfo) error {
	if read == nil {
		return errReplaced
	}
	dir, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	name := filepath.Base(path)
	if now, err := dir.Lstat(name); err != nil {
		return err
	} else if !now.Mode().IsRegular() || !os.SameFile(read, now) {
		return errReplaced
	}
	f, err := dir.OpenFile(name, os.O_WRONLY|noFollow, 0)
	if errors.Is(err, syscall.ELOOP) {
		return errReplaced
	}
	if err != nil {
		return err
	}
	info, err := f.Stat()
	if err == nil && (!info.Mode().IsRegular() || !os.SameFile(read, info)) {
		err = errReplaced
	}
	zeros := make([]byte, wipeChunk)
	for left := min(read.Size(), maxCertFile); err == nil && left > 0; {
		var n int
		n, err = f.Write(zeros[:min(left, wipeChunk)])
		left -= int64(n)
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return dir.Remove(name)
}

// AgentText is the text to give the agent, one line each: the rule of
// certificate requests only when the broker allows them.
func AgentText(t *i18n.Setup, certificates bool) []string {
	lines := []string{fmt.Sprintf(t.AgentIntro, agentGuideCommand), t.AgentComparecer}
	if certificates {
		lines = append(lines, t.AgentCertificates)
	}
	return append(lines, t.AgentNever)
}

// summary is the final block: "Done." and the first command, the text
// for the agent, what is off and how to turn it on, then what still needs
// the person.
func (s *session) summary() {
	if s.listen != "" {
		host, port, _ := net.SplitHostPort(s.listen)
		target := host
		if port != DefaultPort {
			target = s.listen
		}
		s.show(Event{Kind: KindCommands, Text: s.t.Done + " " + s.t.NoRemoteYet, Strong: s.t.Done, Lines: []string{connectCommand + target}})
		s.fix(MarkNone, s.t.ApproveHere, approveCommand)
	} else {
		next := s.t.NextAsAny
		if !s.allUsers {
			next = fmt.Sprintf(s.t.NextAs, s.callers[0])
		}
		s.show(Event{Kind: KindCommands, Text: s.t.Done + " " + next, Strong: s.t.Done, Lines: []string{nextCommand}})
		s.show(Event{Kind: KindBox, Text: s.t.GiveAgent, Lines: AgentText(s.t, s.o.Certificates == config.CertificatesRequestOn)})
	}
	if s.listen != "" {
		s.show(Event{Kind: KindNote, Text: s.t.DeviceLoginNote, Hint: doctorCommand})
	}
	if s.o.Comparecer != config.ComparecerOn {
		s.show(Event{Kind: KindNote, Text: s.t.ComparecerOffNote, Hint: comparecerOnFix})
	}
	if s.o.Certificates != config.CertificatesRequestOn {
		s.show(Event{Kind: KindNote, Text: s.t.CertificatesOffNote, Hint: certificatesOnFix})
	}
	if s.census != nil {
		s.show(*s.census)
	}
	if s.allUsers {
		s.fix(MarkWarning, s.t.AllUsersExposed, securityCommand)
	}
	for _, u := range s.exposed {
		s.fix(MarkWarning, fmt.Sprintf(s.t.RootRiskAccepted, u), securityCommand)
	}
	// Setup speaks to who ran it: nothing when they are not a caller.
	s.reloginInvoker(s.callers)
}

// The group aeat, which opens the socket, does not reach a session that
// is already open.

// reloginInvoker tells the person who ran setup, when users has them,
// that they need a new session. It returns the other users.
func (s *session) reloginInvoker(users []string) []string {
	u, err := s.d.Machine.Invoker()
	if err != nil {
		return users
	}
	i := slices.Index(users, u.Username)
	if i < 0 {
		return users
	}
	you := s.t.CallersReloginYou
	if s.mac() {
		you = s.t.CallersReloginMac
	}
	s.line(MarkWarning, you)
	return slices.Delete(slices.Clone(users), i, i+1)
}

// relogin says which other users need a new session.
func (s *session) relogin(users []string) {
	switch len(users) {
	case 0:
	case 1:
		s.line(MarkWarning, fmt.Sprintf(s.t.CallersRelogin, users[0], s.newSession()))
	default:
		s.line(MarkWarning, fmt.Sprintf(s.t.CallersReloginMany, strings.Join(users, listSeparator), s.newSession()))
	}
}

// newSession is what gives a user the group. On macOS each new Terminal
// window starts a login of its own.
func (s *session) newSession() string {
	if s.mac() {
		return s.t.NewSessionMac
	}
	return s.t.NewSession
}

// censusNameFix is the command that sets the census name by hand.
const censusNameFix = `sudo aeat config set ` + KeyCensusName + ` "SURNAMES NAME"`

// learnCensusName finds the name that declarations send with the holder
// NIF. A name from --census-name is kept as it is. In pre-production,
// which has no census service, the broker uses the name of the
// certificate. Otherwise setup checks the name of the certificate once:
// the name that the AEAT sends back is the census name, and setup keeps it.
// The summary says it only when it is not the name of the certificate, or
// when the census could not confirm it. Nothing here fails setup.
func (s *session) learnCensusName(ctx context.Context, certName string) {
	if s.o.CensusName != "" || s.env == aeat.Preproduction {
		return
	}
	unverified := &Event{Kind: KindLine, Mark: MarkWarning, Text: fmt.Sprintf(s.t.CensusUnverified, certName), Hint: censusNameFix}
	r, perr := s.d.Broker.CensusName(ctx, certName, s.approvalReq())
	switch {
	case perr != nil || r.Result == proto.NIFNotIdentified:
		s.census = unverified
	case r.CensusName != "":
		if err := s.keepCensusName(ctx, r.CensusName); err != nil {
			s.census = unverified
			return
		}
		if r.CensusName != certName {
			s.census = &Event{Kind: KindNote, Text: fmt.Sprintf(s.t.CensusFromAEAT, r.CensusName)}
		}
	}
}

// keepCensusName writes the census name and reloads the broker; on a
// failure it puts the old configuration back.
func (s *session) keepCensusName(ctx context.Context, name string) error {
	c := &changes{root: s.d.Root, run: s.d.Run}
	err := s.editConfig(c, func(st *config.Settings) error {
		st.CensusName = name
		return nil
	})
	if err == nil {
		if perr := s.d.Broker.Reload(ctx); perr != nil {
			err = perr
		}
	}
	if err != nil {
		if rerr := c.rollback(ctx); rerr == nil {
			_ = s.d.Broker.Reload(ctx)
		}
	}
	return err
}

// rootReason says how a user can become root: the long form for a
// failure line and the short one for a list.
func (s *session) rootReason(r system.RootRisk) (long, short string) {
	if r.Sudo == system.SudoNoPassword {
		return s.t.RootReasonSudo, s.t.RootShortSudo
	}
	for _, p := range r.Paths {
		if !p.Active {
			continue
		}
		if p.Group == system.GroupDocker {
			return s.t.RootReasonDocker, fmt.Sprintf(s.t.RootShortGroup, p.Group)
		}
		return fmt.Sprintf(s.t.RootReasonGroup, p.Group), fmt.Sprintf(s.t.RootShortGroup, p.Group)
	}
	return "", ""
}

// dockerIdle reports a docker group that gives no root now.
func dockerIdle(r system.RootRisk) bool {
	for _, p := range r.Paths {
		if p.Group == system.GroupDocker && !p.Active {
			return true
		}
	}
	return false
}
