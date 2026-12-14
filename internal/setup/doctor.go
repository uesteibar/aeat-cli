package setup

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/uesteibar/aeat-cli/internal/aeat"
	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/i18n"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/system"
	"github.com/uesteibar/aeat-cli/internal/tpmkey"
)

// Role is the place of this machine in an installation.
type Role string

const (
	RoleNone   Role = "none"   // aeat is not set up here
	RoleHere   Role = "here"   // the broker runs here, next to the agents
	RoleDevice Role = "device" // a dedicated broker device (lever 2)
	RoleAgent  Role = "agent"  // the agent machine of a broker device
)

// LeverState says whether a lever of the security model is in place.
type LeverState string

const (
	LeverOn      LeverState = "on"
	LeverOff     LeverState = "off"
	LeverUnknown LeverState = "unknown" // it depends on a machine or a user that aeat cannot see
)

// Levers are the two levers of the security model (principles, section 3).
type Levers struct {
	Isolate LeverState `json:"isolate"` // lever 1: only listed callers
	Move    LeverState `json:"move"`    // lever 2: the broker on another device
}

// CheckState is the result of one check of aeat doctor.
type CheckState string

const (
	StateOK      CheckState = "ok"
	StateWarning CheckState = "warning"
	StateFailed  CheckState = "failed"
	StateSkipped CheckState = "skipped"
)

// IDs of the checks of aeat doctor, part of the JSON contract.
const (
	CheckSetup        = "setup"
	CheckSystemd      = "systemd"
	CheckTPM          = "tpm"
	CheckKey          = "key"         // where the private key is: inside the TPM, or encrypted with it
	CheckApproval     = "approval"    // only with a password at each use
	CheckLockout      = "tpm_lockout" // only with a password at each use
	CheckDisk         = "disk"
	CheckBinary       = "binary"   // who can change the program that the broker runs
	CheckUnits        = "units"    // the unit files against those of this version
	CheckDropIns      = "drop_ins" // the files that systemd adds to the units
	CheckBroker       = "broker"
	CheckCertificate  = "certificate"
	CheckComparecer   = "comparecer"
	CheckCertificates = "certificates" // the switch certificates.request
	CheckEnvironment  = "environment"  // only for a broker outside production
	CheckTrace        = "trace"        // only while the SOAP trace is on
	CheckCallers      = "callers"
	CheckRootRisk     = "root_risk"
	CheckSSHServer    = "ssh_server"
	CheckSSHKeys      = "ssh_keys"
	CheckTailscaleSSH = "tailscale_ssh"
)

// AdminGroups are the groups whose members administer a machine. Their SSH
// keys let a machine log in as someone who can become root.
var AdminGroups = []string{"wheel", "sudo", "admin"}

const (
	rootUser   = "root"
	brokerName = "aeat-broker"
	dayLayout  = "2006-01-02"
)

// Check is one line of aeat doctor. A check that is not ok says why it
// matters and how to fix it.
type Check struct {
	ID     string     `json:"id"`
	State  CheckState `json:"state"`
	Text   string     `json:"text"`
	Reason string     `json:"reason,omitempty"`
	Fix    string     `json:"fix,omitempty"`
	Detail string     `json:"detail,omitempty"` // the raw error of a tool, in its own words
}

// Report is the result of aeat doctor.
type Report struct {
	Role   Role     `json:"role"`
	Levers Levers   `json:"levers"`
	Checks []Check  `json:"checks"`
	Risks  []string `json:"risks"`
}

// Count counts the checks in a state.
func (r Report) Count(s CheckState) int {
	n := 0
	for _, c := range r.Checks {
		if c.State == s {
			n++
		}
	}
	return n
}

// StatusFunc asks the broker for its status as the user who runs aeat.
type StatusFunc func(ctx context.Context) (proto.StatusResult, *proto.Error)

// DoctorOptions say who runs aeat doctor and how it reaches the broker.
type DoctorOptions struct {
	Lang   i18n.Lang
	Root   bool       // run as root: the TPM, the sudo rules and the admin socket
	Remote string     // the broker device this machine is connected to
	Status StatusFunc // the broker as this user; the admin socket when Root
}

// Installation is what this machine is in aeat: its role, its levers and,
// where the broker runs, its configuration.
type Installation struct {
	Role     Role
	Levers   Levers
	Settings config.Settings
}

// Survey reads the installation of this machine. It changes nothing and
// needs no root: the configuration is readable by everyone.
func Survey(d Deps, remote string) (Installation, error) {
	data, err := os.ReadFile(filepath.Join(d.Root, ConfigPath))
	switch {
	case errors.Is(err, fs.ErrNotExist) && remote != "":
		return Installation{Role: RoleAgent, Levers: Levers{Isolate: LeverUnknown, Move: LeverOn}}, nil
	case errors.Is(err, fs.ErrNotExist):
		return Installation{Role: RoleNone, Levers: Levers{Isolate: LeverOff, Move: LeverOff}}, nil
	case err != nil:
		return Installation{Role: RoleNone}, err
	}
	st, err := config.ReadSettings(data)
	if err != nil {
		return Installation{Role: RoleNone}, err
	}
	if st.Network != "" && !st.LocalAll && len(st.Local) == 0 {
		return Installation{Role: RoleDevice, Levers: Levers{Isolate: LeverUnknown, Move: LeverOn}, Settings: st}, nil
	}
	isolate := LeverOn
	if st.LocalAll {
		isolate = LeverOff
	}
	return Installation{Role: RoleHere, Levers: Levers{Isolate: isolate, Move: LeverOff}, Settings: st}, nil
}

// LeversText says in words which levers an installation has.
func LeversText(l i18n.Lang, in Installation) string {
	s := l.Sec()
	one := s.Lever1Unknown
	switch in.Levers.Isolate {
	case LeverOn:
		callers := s.CallersNobody
		if len(in.Settings.Local) > 0 {
			callers = strings.Join(in.Settings.Local, listSeparator)
		}
		one = fmt.Sprintf(s.Lever1On, callers)
	case LeverOff:
		one = s.Lever1Off
	}
	two := s.Lever2Off
	if in.Levers.Move == LeverOn {
		two = s.Lever2On
	}
	return one + " · " + two
}

// RoleText describes the role of this machine.
func RoleText(l i18n.Lang, role Role, remote string) string {
	s := l.Sec()
	switch role {
	case RoleHere:
		return s.RoleHere
	case RoleDevice:
		return s.RoleDevice
	case RoleAgent:
		return fmt.Sprintf(s.RoleAgent, remote)
	}
	return s.RoleNone
}

// doctor holds one run of aeat doctor.
type doctor struct {
	d      Deps
	o      DoctorOptions
	s      *i18n.Security
	in     Installation
	checks []Check
	stops  bool // launchd holds a broker that keeps stopping
}

// Doctor runs the checks of plan sections 4 and 7.1. It changes nothing.
// Checks that need root are skipped without it.
func Doctor(ctx context.Context, d Deps, o DoctorOptions) Report {
	doc := &doctor{d: d, o: o, s: o.Lang.Sec()}
	in, err := Survey(d, o.Remote)
	doc.in = in
	switch {
	case err != nil:
		doc.add(CheckSetup, StateFailed, fmt.Sprintf(doc.s.SettingsBroken, err), "", doc.s.SettingsFix)
	case in.Role == RoleNone:
		doc.add(CheckSetup, StateFailed, doc.s.NotSetUp, "", doc.s.NotSetUpFix)
	case in.Role == RoleAgent:
		doc.agent(ctx)
	default:
		doc.broker(ctx)
	}
	return Report{Role: in.Role, Levers: in.Levers, Checks: doc.checks, Risks: doc.risks()}
}

// mac says whether the broker runs on macOS.
func (doc *doctor) mac() bool { return doc.d.System() == OSDarwin }

func (doc *doctor) add(id string, state CheckState, text, reason, fix string) {
	c := Check{ID: id, State: state, Text: text}
	if state == StateWarning || state == StateFailed {
		c.Reason, c.Fix = reason, fix
	} else if state == StateSkipped && reason != "" {
		c.Reason = reason
	}
	doc.checks = append(doc.checks, c)
}

func (doc *doctor) needsRoot(id, name string) {
	doc.add(id, StateSkipped, fmt.Sprintf(doc.s.NeedsRoot, name), "", "")
}

// broker checks a machine where the broker runs.
func (doc *doctor) broker(ctx context.Context) {
	brokerFix, traceDir := doc.s.BrokerFix, TraceDir
	if doc.mac() {
		doc.macMachine(ctx)
		brokerFix, traceDir = fmt.Sprintf(doc.s.MacBrokerFix, DaemonLabel, MacLogPath), MacTraceDir
	} else {
		doc.systemd(ctx)
		doc.tpm(ctx)
		doc.key()
		doc.approval()
		doc.disk()
		doc.binary()
		doc.units()
		doc.dropIns()
	}
	status, ok := doc.status(ctx, doc.adminStatus(), brokerFix)
	doc.certificate(status, ok)
	doc.comparecer(doc.in.Settings.Comparecer, doc.s.ComparecerFix)
	doc.certificates(doc.in.Settings.CertificatesRequest)
	doc.environment(doc.in.Settings.Environment)
	if doc.in.Settings.Trace == config.TraceOn {
		doc.add(CheckTrace, StateWarning, fmt.Sprintf(doc.s.TraceOn, traceDir), doc.s.TraceWhy, doc.s.TraceFix)
	}
	if doc.in.Role == RoleHere {
		doc.callers()
		doc.rootRisk(ctx)
		return
	}
	doc.ssh(ctx)
}

// agent checks the agent machine of a broker device: the broker answers
// through the network, and its policy.
func (doc *doctor) agent(ctx context.Context) {
	status, ok := doc.status(ctx, doc.o.Status, doc.s.BrokerFixRemote)
	doc.certificate(status, ok)
	if !ok {
		doc.add(CheckComparecer, StateSkipped, fmt.Sprintf(doc.s.Unchecked, doc.s.ComparecerCheck), "", "")
		return
	}
	doc.comparecer(status.Comparecer, doc.s.ComparecerRemote)
	doc.certificates(status.Certificates)
	doc.environment(status.Environment)
}

// environment warns about a broker of the AEAT test environment. Dev, the
// fake AEAT of the tests, gets no line.
func (doc *doctor) environment(env string) {
	if env == string(aeat.Preproduction) {
		doc.add(CheckEnvironment, StateWarning, doc.o.Lang.Preproduction(), doc.s.PreproductionWhy, doc.s.PreproductionFix)
	}
}

func (doc *doctor) adminStatus() StatusFunc {
	if doc.o.Root && doc.d.Broker != nil {
		return doc.d.Broker.Status
	}
	return doc.o.Status
}

func (doc *doctor) systemd(ctx context.Context) {
	v, err := doc.d.Machine.SystemdVersion(ctx)
	switch {
	case err != nil:
		doc.add(CheckSystemd, StateFailed, fmt.Sprintf(doc.s.SystemdUnknown, err), doc.s.TPMHere, doc.s.SystemdFix)
	case v < MinSystemd:
		doc.add(CheckSystemd, StateFailed, fmt.Sprintf(doc.s.SystemdOld, v, MinSystemd), doc.s.TPMHere, doc.s.SystemdFix)
	default:
		doc.add(CheckSystemd, StateOK, fmt.Sprintf(doc.s.Systemd, v), "", "")
	}
}

// tpm runs a sealed round trip, which needs root.
func (doc *doctor) tpm(ctx context.Context) {
	if !doc.o.Root {
		doc.needsRoot(CheckTPM, doc.s.TPMCheck)
		return
	}
	if err := doc.d.Machine.TPM(ctx); err != nil {
		// The TPM tools answer in several lines of English: they go in
		// the detail, which the text shows only with --verbose.
		doc.add(CheckTPM, StateFailed, doc.s.TPMMissing, doc.s.TPMHere, doc.s.TPMFix)
		doc.checks[len(doc.checks)-1].Detail = err.Error()
		return
	}
	doc.add(CheckTPM, StateOK, doc.s.TPMWorks, "", "")
}

// key says where the private key is, and what seals a key credential. An
// encrypted key that the TPM could hold gets the fix that moves it; asking
// the TPM needs root. A key sealed with the host key only is a warning:
// that key is on the same disk.
func (doc *doctor) key() {
	if doc.in.Settings.KeyStorage == config.KeyStorageTPM {
		doc.add(CheckKey, StateOK, doc.s.KeyInTPM, "", "")
		return
	}
	text := doc.s.KeyExportable
	switch doc.in.Settings.KeySealed {
	case config.SealedHost:
		text = doc.s.KeyHostOnly
	case "":
		text = doc.s.KeySealUnknown
	}
	fits := doc.o.Root && keyFitsTPM(doc.d.TPM)
	switch {
	case fits:
		doc.add(CheckKey, StateWarning, text, doc.s.KeyExportWhy, doc.s.KeyMoveFix)
	case doc.in.Settings.KeySealed == config.SealedHost:
		doc.add(CheckKey, StateWarning, text, doc.s.KeyHostWhy, "")
	default:
		doc.add(CheckKey, StateOK, text, "", "")
	}
}

// approval checks a broker that asks for a password at each use: no timer
// can use it, and the TPM may be locked after wrong passwords. Reading
// the TPM needs root.
func (doc *doctor) approval() {
	if doc.in.Settings.Approval != config.ApprovalHuman {
		return
	}
	doc.add(CheckApproval, StateWarning, doc.s.ApprovalNoTimer, doc.s.NoTimerWhy, "")
	if !doc.o.Root {
		doc.needsRoot(CheckLockout, doc.s.LockoutCheck)
		return
	}
	if doc.d.TPM == nil {
		doc.add(CheckLockout, StateWarning, fmt.Sprintf(doc.s.LockoutUnknown, tpmkey.ErrUnsupported), "", "")
		return
	}
	l, err := tpmkey.ReadLockout(doc.d.TPM.Open)
	switch {
	case err != nil:
		doc.add(CheckLockout, StateWarning, fmt.Sprintf(doc.s.LockoutUnknown, err), "", "")
	case l.Locked():
		text := doc.s.LockedOut
		if l.Interval > 0 {
			text += " " + fmt.Sprintf(doc.s.LockoutWait, int(math.Ceil(l.Interval.Minutes())))
		}
		doc.add(CheckLockout, StateFailed, text, doc.s.LockedOutWhy, "")
	default:
		doc.add(CheckLockout, StateOK, fmt.Sprintf(doc.s.LockoutTries, l.Failures, l.MaxTries), "", "")
	}
}

func (doc *doctor) disk() {
	enc, err := doc.d.Machine.RootEncryption()
	switch {
	case err != nil:
		doc.add(CheckDisk, StateWarning, fmt.Sprintf(doc.s.DiskUnknown, err), doc.s.RiskDisk, doc.s.DiskFix)
	case !enc.Known:
		doc.add(CheckDisk, StateWarning, fmt.Sprintf(doc.s.DiskUnknown, enc.FSType), doc.s.RiskDisk, doc.s.DiskFix)
	case enc.Encrypted:
		doc.add(CheckDisk, StateOK, doc.s.DiskEncrypted, "", "")
	default:
		doc.add(CheckDisk, StateWarning, doc.s.DiskPlain, doc.s.RiskDisk, doc.s.DiskFix)
	}
}

// binary checks that only root can change the program that the broker
// runs: the file, every folder on the way to it, and LibDir with its
// parents.
func (doc *doctor) binary() {
	u, err := unsafeBinary(doc.d.Root, doc.d.Owner)
	if err == nil && u == nil {
		u, err = unsafeLibDir(doc.d.Root, doc.d.Owner)
	}
	path := filepath.Join(doc.d.Root, BinaryPath)
	switch {
	case err != nil:
		doc.add(CheckBinary, StateFailed, fmt.Sprintf(doc.s.BinaryUnknown, err), doc.s.BinaryWhy, doc.s.BinaryFixFile)
	case u == nil:
		doc.add(CheckBinary, StateOK, fmt.Sprintf(doc.s.BinaryOK, path), "", "")
	default:
		fix := doc.s.BinaryFixFile
		if u.Dir {
			fix = fmt.Sprintf(doc.s.BinaryFixDir, u.Path, u.Path)
			if doc.mac() {
				fix = fmt.Sprintf(macBinaryDirFix, u.Path, u.Path)
			}
		}
		doc.add(CheckBinary, StateFailed, fmt.Sprintf(binaryFault(doc.s, u.Fault), u.Path), doc.s.BinaryWhy, fix)
	}
}

// units compares the installed unit files with those that this version
// writes for the settings. Units of an older version keep its sandbox.
func (doc *doctor) units() {
	names, err := outdatedUnits(doc.d.Root, doc.in.Settings)
	switch {
	case err != nil:
		doc.add(CheckUnits, StateWarning, fmt.Sprintf(doc.s.UnitsUnknown, err), doc.s.UnitsWhy, doc.s.UnitsFix)
	case len(names) == 0:
		doc.add(CheckUnits, StateOK, doc.s.UnitsOK, "", "")
	default:
		text := fmt.Sprintf(doc.s.UnitsOutdated, strings.Join(names, listSeparator))
		doc.add(CheckUnits, StateWarning, text, doc.s.UnitsWhy, doc.s.UnitsFix)
	}
}

// dropIns looks for files that systemd adds to the units. The unit files
// can be those of this version and the sandbox still another: a drop-in
// changes a unit without a change to its file.
func (doc *doctor) dropIns() {
	files, err := dropIns(doc.d.Root)
	switch {
	case err != nil:
		doc.add(CheckDropIns, StateWarning, fmt.Sprintf(doc.s.DropInsUnknown, err), doc.s.DropInsWhy, doc.s.DropInsFix)
	case len(files) == 0:
		doc.add(CheckDropIns, StateOK, doc.s.DropInsOK, "", "")
	default:
		text := fmt.Sprintf(doc.s.DropInsFound, strings.Join(files, listSeparator))
		doc.add(CheckDropIns, StateWarning, text, doc.s.DropInsWhy, doc.s.DropInsFix)
	}
}

// binaryFault is the text of a fault of the binary, for its path.
func binaryFault(sec *i18n.Security, f pathFault) string {
	switch f {
	case faultOwner:
		return sec.BinaryOwner
	case faultWritable:
		return sec.BinaryWritable
	case faultMissing:
		return sec.BinaryMissing
	}
	return sec.BinaryNotFile
}

// status asks the broker. A broker that refuses this user still answers.
func (doc *doctor) status(ctx context.Context, ask StatusFunc, fix string) (proto.StatusResult, bool) {
	if ask == nil {
		doc.needsRoot(CheckBroker, brokerName)
		return proto.StatusResult{}, false
	}
	st, perr := ask(ctx)
	switch {
	case perr == nil:
		doc.add(CheckBroker, StateOK, fmt.Sprintf(doc.s.BrokerAnswers, st.Version, st.Environment), "", "")
		return st, true
	case perr.Code == proto.CodeNotCaller:
		doc.add(CheckBroker, StateOK, doc.s.BrokerNotCaller, "", "")
	case perr.Code == proto.CodeSessionNeedsGroup:
		newSession := doc.s.SessionGroupFix
		if doc.d.System() == OSDarwin {
			newSession = doc.s.SessionGroupMac
		}
		doc.add(CheckBroker, StateWarning, fmt.Sprintf(doc.s.SessionGroup, GroupName), doc.s.SessionGroupWhy, newSession)
	default:
		why := doc.whyNoAnswer(perr)
		if doc.stops {
			why, fix = doc.s.BrokerStops, doc.stopsFix()
		}
		doc.add(CheckBroker, StateFailed, fmt.Sprintf(doc.s.BrokerDown, why), doc.s.BrokerWhy, fix)
		doc.checks[len(doc.checks)-1].Detail = perr.Message
	}
	return proto.StatusResult{}, false
}

func brokerDetail(e *proto.Error) string {
	if e.Message != "" {
		return e.Message
	}
	return e.Code
}

// whyNoAnswer says why the broker does not answer. The message of the
// error itself is in English: --verbose shows it.
func (doc *doctor) whyNoAnswer(e *proto.Error) string {
	switch {
	case e.Detail == proto.DetailNoBroker:
		socket := doc.in.Settings.Socket
		if socket == "" {
			socket = config.DefaultSocket
		}
		return fmt.Sprintf(doc.s.BrokerNoSocket, socket)
	case e.Code == proto.CodeBrokerDown:
		return doc.s.BrokerSilent
	}
	return brokerDetail(e)
}

// certificate reads the expiry from the status. Without a status, the
// broker refused this user or did not answer.
func (doc *doctor) certificate(st proto.StatusResult, ok bool) {
	if !ok {
		if doc.o.Root || doc.in.Role == RoleAgent {
			doc.add(CheckCertificate, StateSkipped, fmt.Sprintf(doc.s.Unchecked, doc.s.CertCheck), "", "")
			return
		}
		doc.needsRoot(CheckCertificate, doc.s.CertCheck)
		return
	}
	c := st.Certificate
	date := c.NotAfter
	if day, err := time.Parse(dayLayout, c.NotAfter); err == nil {
		date = doc.o.Lang.Date(day)
	}
	switch {
	case c.DaysLeft < 0:
		doc.add(CheckCertificate, StateFailed, fmt.Sprintf(doc.s.CertExpired, date), doc.s.CertWhy, doc.s.CertFix)
	case c.DaysLeft < proto.CertWarningDays:
		doc.add(CheckCertificate, StateWarning, fmt.Sprintf(doc.s.CertSoon, date, doc.o.Lang.Days(c.DaysLeft)), doc.s.CertWhy, doc.s.CertFix)
	default:
		doc.add(CheckCertificate, StateOK, fmt.Sprintf(doc.s.CertValid, date, doc.o.Lang.Days(c.DaysLeft)), "", "")
	}
}

func (doc *doctor) comparecer(policy, fix string) {
	if policy == config.ComparecerOn {
		doc.add(CheckComparecer, StateWarning, doc.s.ComparecerOn, doc.s.ComparecerWhy, fix)
		return
	}
	doc.add(CheckComparecer, StateOK, doc.s.ComparecerOff, "", "")
}

// certificates shows the switch certificates.request. Either state is
// fine: a certificate has no tax effect. No value saved is off.
func (doc *doctor) certificates(value string) {
	text := doc.s.CertificatesOff
	if value == config.CertificatesRequestOn {
		text = doc.s.CertificatesOn
	}
	doc.add(CheckCertificates, StateOK, text, "", "")
}

func (doc *doctor) callers() {
	st := doc.in.Settings
	switch {
	case st.LocalAll:
		doc.add(CheckCallers, StateWarning, doc.s.CallersAll, doc.s.Lever1, doc.s.CallersFix)
	case len(st.Local) == 0:
		doc.add(CheckCallers, StateOK, doc.s.CallersNobody, "", "")
	default:
		doc.add(CheckCallers, StateOK, fmt.Sprintf(doc.s.CallersSome, strings.Join(st.Local, listSeparator)), "", "")
	}
}

// callerUsers are the users of this machine that can call the broker.
func (doc *doctor) callerUsers() []system.User {
	st := doc.in.Settings
	if st.LocalAll {
		users, _ := doc.d.Machine.LoginUsers()
		return users
	}
	var users []system.User
	for _, name := range st.Local {
		if u, ok, err := doc.d.Machine.LookupUser(name); err == nil && ok {
			users = append(users, u)
		}
	}
	return users
}

// rootRisk checks common ways a caller can become root. Without root,
// only their groups are checked.
func (doc *doctor) rootRisk(ctx context.Context) {
	var exposed, exposedNames, sudoPw, idle, unknown []string
	var untrustedSudo error
	allUntrusted := true
	for _, u := range doc.callerUsers() {
		r := doc.d.Machine.GroupRisk(ctx, u)
		if doc.o.Root {
			r = doc.d.Machine.RootRisk(ctx, u)
		}
		// Unknown sudo rules are said for every caller, whatever else
		// is true of it: the user must not take silence for "no rule".
		if r.SudoErr != nil {
			unknown = append(unknown, fmt.Sprintf(doc.s.RootUnknown, u.Name, r.SudoErr))
			if errors.Is(r.SudoErr, system.ErrUntrustedTool) {
				if untrustedSudo == nil {
					untrustedSudo = r.SudoErr
				}
			} else {
				allUntrusted = false
			}
		}
		switch {
		case r.Exposed():
			exposed = append(exposed, fmt.Sprintf(doc.s.RootExposed, u.Name, doc.ways(r)))
			exposedNames = append(exposedNames, u.Name)
		case r.Sudo == system.SudoPassword:
			sudoPw = append(sudoPw, u.Name)
		case dockerIdle(r):
			idle = append(idle, u.Name)
		}
	}
	why := doc.s.RootWhy
	var admins []string
	if doc.mac() {
		why = doc.s.MacRootWhy
		for _, name := range doc.macAdmins() {
			if !slices.Contains(exposedNames, name) {
				admins = append(admins, name)
			}
		}
		sudoPw = slices.DeleteFunc(sudoPw, func(name string) bool { return slices.Contains(admins, name) })
	}
	// Every risk is said, the worst first; the reason and the fix are
	// those of the worst.
	var risks []string
	reason, fix := "", ""
	risk := func(text, r, f string) {
		if len(risks) == 0 {
			reason, fix = r, f
		}
		risks = append(risks, text)
	}
	if len(exposed) > 0 {
		risk(strings.Join(exposed, "; "), why, fmt.Sprintf(doc.s.RootExposedFix, strings.Join(exposedNames, listSeparator)))
	}
	if len(admins) > 0 {
		risk(fmt.Sprintf(doc.s.RootAdmin, strings.Join(admins, listSeparator), macAdminGroup), doc.s.MacRootAdmin, doc.s.RootAdminFix)
	}
	if len(sudoPw) > 0 {
		risk(fmt.Sprintf(doc.s.RootSudoPassword, strings.Join(sudoPw, listSeparator)), doc.s.RootSudoWhy, doc.s.RootSudoFix)
	}
	if len(idle) > 0 {
		risk(fmt.Sprintf(doc.s.RootIdle, strings.Join(idle, listSeparator)), doc.s.RootDocker, doc.s.RootIdleFix)
	}
	switch {
	case len(risks) > 0:
		doc.add(CheckRootRisk, StateWarning, strings.Join(append(risks, unknown...), "; "), reason, fix)
	case len(unknown) > 0 && untrustedSudo != nil && allUntrusted:
		doc.add(CheckRootRisk, StateSkipped, strings.Join(unknown, "; "), untrustedSudo.Error(), "")
	case len(unknown) > 0:
		doc.add(CheckRootRisk, StateWarning, strings.Join(unknown, "; "), why, doc.s.RootFix)
	case doc.o.Root:
		doc.add(CheckRootRisk, StateOK, doc.s.RootNone, "", "")
	default:
		doc.add(CheckRootRisk, StateOK, doc.s.RootNone+doc.s.RootNoSudo, "", "")
	}
}

// ways lists how a user can become root.
func (doc *doctor) ways(r system.RootRisk) string {
	var ways []string
	for _, p := range r.Paths {
		switch {
		case !p.Active:
		case p.Group == system.GroupDocker:
			ways = append(ways, doc.s.WayDocker)
		default:
			ways = append(ways, fmt.Sprintf(doc.s.WayGroup, p.Group))
		}
	}
	if r.Sudo == system.SudoNoPassword {
		ways = append(ways, doc.s.WaySudo)
	}
	return strings.Join(ways, listSeparator)
}

// ssh looks for ways in from the agent machine to a broker device. Each is
// a warning: aeat cannot tell which machine a key belongs to.
func (doc *doctor) ssh(ctx context.Context) {
	sshOn, sshErr := doc.d.Machine.SSHRunning(ctx)
	switch {
	case sshErr != nil:
		doc.add(CheckSSHServer, StateSkipped, fmt.Sprintf(doc.s.Unchecked, doc.s.SSHServer), sshErr.Error(), "")
	case sshOn:
		doc.add(CheckSSHServer, StateWarning, doc.s.SSHServer, doc.s.Lever2, doc.s.SSHServerFix)
	default:
		doc.add(CheckSSHServer, StateOK, doc.s.SSHServerNone, "", "")
	}
	doc.sshKeys()
	on, err := doc.d.Machine.TailscaleSSH(ctx)
	switch {
	case err != nil:
		doc.add(CheckTailscaleSSH, StateSkipped, fmt.Sprintf(doc.s.Unchecked, doc.s.TailscaleSSH), err.Error(), "")
	case on:
		doc.add(CheckTailscaleSSH, StateWarning, doc.s.TailscaleSSH, doc.s.Lever2, doc.s.TailscaleSSHFix)
	default:
		doc.add(CheckTailscaleSSH, StateOK, doc.s.TailscaleSSHNone, "", "")
	}
}

// sshKeys counts the keys that log in as root or as an administrator. The
// home of root is readable only by root.
func (doc *doctor) sshKeys() {
	if !doc.o.Root {
		doc.needsRoot(CheckSSHKeys, doc.s.SSHKeysCheck)
		return
	}
	var with []string
	for _, u := range doc.admins() {
		if n := doc.d.Machine.AuthorizedKeys(u.Home); n > 0 {
			with = append(with, fmt.Sprintf("%s (%d)", u.Name, n))
		}
	}
	if len(with) == 0 {
		doc.add(CheckSSHKeys, StateOK, doc.s.SSHKeysNone, "", "")
		return
	}
	doc.add(CheckSSHKeys, StateWarning, fmt.Sprintf(doc.s.SSHKeys, strings.Join(with, listSeparator)), doc.s.Lever2, doc.s.SSHKeysFix)
}

// admins are root and the login users in an admin group.
func (doc *doctor) admins() []system.User {
	var admins []system.User
	if root, ok, err := doc.d.Machine.LookupUser(rootUser); err == nil && ok {
		admins = append(admins, root)
	}
	users, _ := doc.d.Machine.LoginUsers()
	groups, _ := doc.d.Machine.Groups()
	for _, u := range users {
		in := system.GroupsOf(u, groups)
		if slices.ContainsFunc(AdminGroups, func(g string) bool { return slices.Contains(in, g) }) {
			admins = append(admins, u)
		}
	}
	return admins
}

// risks are the open risks of plan section 4.3 that the levers of this
// installation leave.
func (doc *doctor) risks() []string {
	risks := []string{}
	switch doc.in.Role {
	case RoleNone:
		return risks
	case RoleAgent:
		risks = append(risks, doc.s.RiskAgentRoot)
	}
	if doc.in.Levers.Isolate == LeverOff {
		risks = append(risks, doc.s.RiskIsolate)
	}
	switch {
	case doc.in.Levers.Move != LeverOff:
	case doc.in.Settings.KeyStorage == config.KeyStorageTPM:
		risks = append(risks, doc.s.RiskMoveTPM)
	case doc.in.Settings.KeyStorage == config.KeyStorageKeychain:
		risks = append(risks, doc.s.MacRiskMove)
	default:
		risks = append(risks, doc.s.RiskMove)
	}
	for _, c := range doc.checks {
		if c.ID == CheckComparecer && c.State == StateWarning {
			risks = append(risks, doc.s.RiskComparecer)
		}
	}
	return risks
}
