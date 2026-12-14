// Package setup installs, changes and removes the broker of this machine
// under systemd. It is the engine of aeat setup and of the admin commands:
// it shows events and asks questions through a UI, so the plain text
// screen and the terminal interface share one flow. It never imports Charm.
package setup

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/uesteibar/aeat-cli/internal/aeat"
	"github.com/uesteibar/aeat-cli/internal/broker"
	"github.com/uesteibar/aeat-cli/internal/client"
	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/i18n"
	"github.com/uesteibar/aeat-cli/internal/system"
	"github.com/uesteibar/aeat-cli/internal/tpmkey"
)

// Paths and names of an installation. Deps.Root prefixes every path.
const (
	BinaryPath    = "/usr/local/bin/aeat"
	UnitDir       = "/etc/systemd/system"
	CredentialDir = "/etc/credstore.encrypted"
	ConfigDir     = "/etc/aeat-broker"
	ConfigPath    = config.DefaultPath
	DevCAPath     = ConfigDir + "/dev-ca.pem"
	RuntimeDir    = "/run/aeat-broker"
	// StateDir is StateDirectory= of the unit. With DynamicUser=, systemd
	// keeps it in PrivateStateDir and makes StateDir a link to it.
	StateDir        = "/var/lib/aeat-broker"
	PrivateStateDir = "/var/lib/private/aeat-broker"
	TraceDir        = StateDir + "/" + broker.TraceDirName
	ServiceUnit     = "aeat-broker.service"
	SocketUnit      = "aeat-broker.socket"
	AdminSocketUnit = "aeat-broker-admin.socket"
	GroupName       = config.CallerGroup
	CertCredential  = broker.CredentialName
	TLSCredential   = "aeat-broker-tls"
	// KeyDir holds the key file of a key in the TPM: the blob that only
	// this TPM loads, and the certificate chain. It needs no encryption, so
	// it is a plain credential of root that LoadCredential= reads.
	KeyDir            = "/etc/credstore"
	KeyPath           = KeyDir + "/" + broker.KeyCredential
	KeyAuthCredential = broker.KeyAuthCredential
	// TPMGroup may open the TPM: the udev rules of tpm2-tss give it
	// /dev/tpmrm0. The broker joins it with SupplementaryGroups=.
	TPMGroup    = "tss"
	TPMNode     = "/dev/tpmrm0"
	DefaultPort = client.DefaultPort
	// MinSystemd has systemd-creds and LoadCredentialEncrypted=.
	MinSystemd = 250
)

// Error codes of setup itself; the others are proto codes.
const (
	CodeInterrupted = "interrupted"
	CodeDeclined    = client.CodeDeclined
)

// Location of the broker.
type Location string

const (
	LocationHere      Location = "here"
	LocationDedicated Location = "dedicated"
)

// Flags of aeat setup, as Missing names them.
const (
	FlagCert          = "--cert FILE"
	FlagHere          = "--here"
	FlagDedicated     = "--dedicated"
	FlagListen        = "--listen"
	FlagCaller        = "--caller"
	FlagAllUsers      = "--all-users"
	FlagComparecer    = "--comparecer"
	FlagCertificates  = "--certificates"
	FlagYesDeleteCert = "--yes-delete-cert"
	FlagCensusName    = "--census-name"
	FlagUpdate        = "--update"
	FlagTPMKey        = "--tpm-key"
	FlagNoTPM         = "--no-tpm"
)

// Options are the answers given as flags. An empty value is asked when
// Interactive is set, and missing otherwise (see Missing).
type Options struct {
	Lang           i18n.Lang
	AskLang        bool // ask the language: no --lang
	CertFile       string
	Location       Location
	Listen         string // ADDRESS or ADDRESS:PORT of a dedicated device
	Callers        []string
	AllUsers       bool
	Comparecer     string // config.ComparecerOff or On; empty: ask, or off
	Certificates   string // config.CertificatesRequestOff or On; empty: ask, or off
	YesDeleteCert  bool
	NoTPM          bool
	AcceptRootRisk bool
	Dev            *Dev // hidden flags: a fake AEAT on loopback
	Interactive    bool // a terminal: missing answers are asked
	Yes            bool // uninstall without the question

	// Update brings an installation to this version and asks nothing
	// (--update): the binary as a file of root, the units, a restart.
	Update bool

	// TPMKey moves the key of an installation into the TPM and asks
	// nothing (--tpm-key).
	TPMKey bool

	// Approval is how the use of the certificate is authorized
	// (--approval): config.ApprovalAgent or ApprovalHuman. Empty: ask
	// when the key goes into the TPM, or agent. On an installation it
	// changes the approval.
	Approval string

	// CensusName is the holder's name as the census has it (--census-name).
	// Set, setup keeps it and asks the census nothing.
	CensusName string

	// Env is the AEAT environment of a new installation: production or
	// preproduction (hidden flag --env). Empty: production, or dev with Dev.
	Env aeat.Environment
}

// Dev points the broker at a fake AEAT. It is for tests only.
type Dev struct {
	Endpoint    string
	CA          string // file to copy to DevCAPath
	Now         time.Time
	AEATTimeout time.Duration
}

// Missing lists the flags that a run without a terminal still needs.
func Missing(o Options) []string {
	var out []string
	if o.CertFile == "" {
		out = append(out, FlagCert)
	}
	switch o.Location {
	case LocationHere:
	case LocationDedicated:
		if o.Listen == "" {
			out = append(out, FlagListen+" ADDRESS")
		}
	default:
		out = append(out, FlagHere+" | "+FlagDedicated+" "+FlagListen+" ADDRESS")
	}
	if o.Location != LocationDedicated && len(o.Callers) == 0 && !o.AllUsers {
		out = append(out, FlagCaller+" USER | "+FlagAllUsers)
	}
	if !o.YesDeleteCert {
		out = append(out, FlagYesDeleteCert)
	}
	return out
}

// Deps are the parts of the machine that setup uses.
type Deps struct {
	UI      UI
	Machine Machine
	Run     system.Runner
	Broker  Broker
	Root    string // prefix of every path; empty on a real machine
	Owner   Owner  // who must own the binary and its folders; the zero value is root
	// ServiceOwner overrides the UID/GID used for files belonging to ServiceUser
	// on macOS. Nil on a real machine, where ServiceUser is looked up.
	ServiceOwner *Owner
	Binary       string // the running aeat binary, copied to BinaryPath
	Now          func() time.Time
	// TPM can hold the key of the certificate; nil: no TPM can, and the
	// key is encrypted with the TPM as a credential.
	TPM *TPMDevice
	// OS is the system setup installs on, as runtime.GOOS names it:
	// OSLinux or OSDarwin. Empty: the system of this binary.
	OS string
	// StartWait bounds the wait for the broker that launchd started on
	// macOS. Zero: macStartWait.
	StartWait time.Duration
}

// TPMDevice is the TPM that holds the key, as the broker will open it.
type TPMDevice struct {
	Open tpmkey.Opener
	// Group may open it. The broker can only when it is TPMGroup.
	Group string
}

// Error is a failure that setup already showed. Code is a proto code or
// one of the codes above.
type Error struct {
	Code string
	Err  error
}

func (e *Error) Error() string {
	if e.Err == nil {
		return e.Code
	}
	return e.Code + ": " + e.Err.Error()
}

func (e *Error) Unwrap() error { return e.Err }

func fail(code string, format string, args ...any) *Error {
	return &Error{Code: code, Err: fmt.Errorf(format, args...)}
}

// errDeclined ends a run that the person stopped at a question.
var errDeclined = errors.New("declined")

// ErrNoTerminal is the answer of a UI that has no terminal for the
// password. The password never comes from a flag, the environment or
// standard input.
var ErrNoTerminal = errors.New("no terminal")

// Marks in front of a line.
type Mark int

const (
	MarkNone Mark = iota
	MarkOK
	MarkFailed
	MarkWarning
)

// Kind of an event: how the screen lays it out.
type Kind int

const (
	KindBanner    Kind = iota // Lines: the logo and the tagline
	KindLine                  // Mark and Text at the left margin; Lines below it
	KindCommands              // Text: a heading; Lines: commands to run
	KindBox                   // Text: a heading; Lines: text to copy
	KindNote                  // Text, dim, at the left margin: something secondary
	KindParagraph             // Text: prose that stands apart, with space around it
)

// Event is one thing to show. Text and Lines are always the final frame;
// Pending and Deleted only let a front end animate its way to it.
type Event struct {
	Kind  Kind
	Mark  Mark
	Text  string
	Lines []string
	// Strong is the part of Text that is shown in bold.
	Strong string
	// Detail follows Text, dim: the facts behind a short line
	// ("Esta máquina  systemd 257 · TPM2").
	Detail string
	// Hint is a command that follows Text as "→ command". It never breaks.
	Hint string
	// Pending is set on the line of a self-test that reached the AEAT:
	// the aha moment. Detail is its final text.
	Pending *Pending
	// Deleted is set on the line of a .p12 that setup has really deleted.
	Deleted *Deleted
}

// Pending is the count of pending notifications of the self-test.
type Pending struct {
	Count    int
	One      string // the count when it is 1
	Many     string // the count when it is another number; %d is the number
	Deadline string // what follows the count; empty when Count is 0
}

// Deleted is the .p12 file setup has just deleted.
type Deleted struct {
	Path     string
	Deleting string // the line while the path dissolves; %s is the path
}

// QuestionID names a question, so a UI or a test can tell them apart.
type QuestionID string

const (
	QuestionLanguage     QuestionID = "language"
	QuestionLocation     QuestionID = "location"
	QuestionAddress      QuestionID = "address"
	QuestionAddressText  QuestionID = "address-text"
	QuestionCallers      QuestionID = "callers"
	QuestionComparecer   QuestionID = "comparecer"
	QuestionCertificates QuestionID = "certificates"
	QuestionApproval     QuestionID = "approval"
	QuestionConfirm      QuestionID = "confirm-delete"
	QuestionRootRisk     QuestionID = "root-risk"
	QuestionAction       QuestionID = "action"
	QuestionCertPath     QuestionID = "cert-path"
)

// QuestionKind is the control that asks it.
type QuestionKind int

const (
	AskChoice  QuestionKind = iota // one of Options
	AskMulti                       // some of Options
	AskConfirm                     // yes or no
	AskText                        // a line of text
)

// Option of a choice.
type Option struct {
	Value   string
	Label   string
	Note    string // to the right, plain
	Warning string // to the right, with the warning mark
	Marked  bool   // marked when the question opens (AskMulti)
	All     bool   // marking it unmarks the others (AskMulti)
}

// Question asks for one answer. The UI keeps asking until the answer
// fits the kind; the engine checks the meaning.
type Question struct {
	ID         QuestionID
	Kind       QuestionKind
	Step       string // "2/5": its place among the questions of the run; empty when it stands alone
	Text       string
	Lines      []string // explanation below the question
	Hint       string   // keys, to the right of the question
	Options    []Option
	Default    string // value selected when it opens (AskChoice)
	Prompt     bool   // AskChoice: numbered, answered at a [n]: prompt, no cursor (onboarding, section 5)
	DefaultYes bool   // AskConfirm
	Yes, No    string // labels of AskConfirm
	Empty      string // AskMulti: the reason shown when nothing is marked
}

// Answer to a question.
type Answer struct {
	Values []string // AskChoice: one value; AskMulti: the marked values
	Yes    bool
	Text   string
}

// UI shows events and asks questions. Ask and Password return the error
// of ctx when it ends.
type UI interface {
	Show(Event)
	Ask(ctx context.Context, q Question) (Answer, error)
	// Password reads a secret without echo. The caller clears it.
	Password(ctx context.Context, q Secret) ([]byte, error)
}

// Secret asks for the password of the certificate: a heading and a
// warning, then the prompt. A front end that can may take it off the
// screen once read; the engine then shows the result as one line.
type Secret struct {
	Step    string // as in Question
	Text    string // the heading
	Warning string // a line above the prompt, with the warning mark
	Strong  string // the part of Warning shown in bold
	Rule    string // what a new password must be, above the prompt
	Failure string // why the last try failed, above the prompt
	Prompt  string
}

// Values of options that are not a user or an address.
const (
	ValueAll   = "*all"
	ValueOther = "*other"
)

// Logo of the banner (onboarding, section 3).
var Logo = []string{
	"▄▀▀▄ █▀▀▀ ▄▀▀▄ ▀██▀     ▄▀▀▀ █    ██",
	"█▄▄█ █▀▀  █▄▄█  ██  ▀▀▀ █    █    ██",
	"▀  ▀ ▀▀▀▀ ▀  ▀  ▀▀       ▀▀▀ ▀▀▀▀ ▀▀",
}
