package i18n

// Tagline is the line under the wordmark of the setup welcome. It stays
// in Spanish, untranslated, in both languages.
const Tagline = "Hacienda somos todos. Hasta los agentes."

// Setup holds the texts of aeat setup and the admin commands. Marks are not
// part of them: the screen adds ✓, ✗, ! or › in front. The comment of a
// field names its format arguments.
type Setup struct {
	// The folders on the way to the binary of the broker.
	BinaryDirOwner    string // folder
	BinaryDirWritable string // folder
	BinaryDirUnknown  string // error
	BinaryDirWhy      string

	LanguageQuestion string
	LanguageChosen   string // language name
	LanguageName     string

	// The checks that pass make one line: ThisMachine, then each of them.
	ThisMachine     string
	Systemd         string // version
	SystemdTooOld   string // version, minimum version
	SystemdUnknown  string // detail
	TPM             string
	NoTPM           string
	NoTPMAccepted   string
	DiskEncrypted   string
	DiskPlain       string
	DiskUnknown     string // file system
	CertInMemory    string
	CertOnDisk      string // file name, file system
	CertOnDiskMac   string // file name, file system; macOS has no /dev/shm
	CertUnreadable  string // file, detail
	CertNotRegular  string // file
	CertTooLarge    string // file, limit in MiB
	UsersUnreadable string // detail

	// The protection sentence: Protection, then ProtectionStrong in bold.
	Protection       string
	ProtectionStrong string

	ChoiceHint string // the keys of a choice

	LocationQuestion      string
	LocationHere          string
	LocationDedicated     string
	LocationDedicatedNote string
	LocationChosenHere    string
	LocationChosenDevice  string

	AddressQuestion      string
	AddressTailscaleName string
	AddressTailscaleIP   string
	AddressLocal         string
	AddressOther         string
	AddressPrompt        string
	AddressInvalid       string // address
	Listening            string // address
	ListeningDetail      string

	CallersQuestion    string
	CallersHint        string
	CallersAll         string
	CallerRootRisk     string // reason
	CallerSudoPassword string
	CallerDockerIdle   string
	CallersChosen      string // user names
	CallersChosenAll   string
	CallersChosenNone  string
	CallersNone        string
	CallersRelogin     string // user name, NewSession
	CallersReloginMany string // user names, NewSession
	CallersReloginYou  string // to the person who ran setup
	CallersReloginMac  string // the same, on macOS
	NewSession         string // what gives a user the group aeat
	NewSessionMac      string
	NoSuchUser         string // user
	RootRisk           string // user, reason
	RootSudoPassword   string // user
	RootReasonDocker   string
	RootReasonGroup    string // group
	RootReasonSudo     string
	RootShortGroup     string // group
	RootShortSudo      string
	RootRiskTitle      string // user; in bold, before the short reason
	RootRiskWhy        string // user
	RootRiskAllow      string // user
	RootRiskHintFlags  string // user
	RootRiskAccepted   string // user
	AllUsersExposed    string
	SudoUnknown        string // user

	ComparecerQuestion string
	ComparecerExplain  string
	ComparecerChosen   string // allowed or not allowed
	ComparecerAllowed  string
	ComparecerDenied   string
	ComparecerWarning  string

	CertificatesQuestion string
	CertificatesExplain  string
	CertificatesChosen   string // allowed or not allowed
	CertificatesWarning  string
	CertificatesUnsaved  string // --update without a terminal and without --certificates

	// How the use of the certificate is authorized (--approval).
	ApprovalQuestion     string
	ApprovalAgentLabel   string
	ApprovalAgentNote    string
	ApprovalHumanLabel   string
	ApprovalHumanNote    string
	ApprovalChosen       string // ApprovalPermanent or ApprovalEachUse
	ApprovalPermanent    string
	ApprovalEachUse      string
	ApprovalNeedsTPM     string
	ApprovalNotP12       string
	NewPasswordQuestion  string
	NewPasswordPrompt    string
	RepeatPasswordPrompt string
	PasswordRule         string // minimum length
	PasswordTooShort     string
	PasswordsDiffer      string
	TriesLeft            string // tries
	CurrentPasswordQ     string
	CurrentPassword      string
	ApprovalWrong        string
	ApprovalLockedOut    string
	ApprovalSame         string // ApprovalPermanent or ApprovalEachUse
	ApprovalNeedsCert    string
	ApprovalNeedsCertFix string // approval
	ActionApproval       string
	// ApprovalNotRestored is for a failed change on macOS that setup could
	// not undo; ApprovalNotRestoredFix takes the command.
	ApprovalNotRestored    string
	ApprovalNotRestoredFix string // command

	CertQuestion   string // the heading of the password
	DeleteWarning  string // certificate file; in bold
	DeleteExplain  string
	Continue       string
	Yes            string
	No             string
	NothingChanged string

	PasswordPrompt   string // file name
	WrongPassword    string
	TooManyTries     string
	NoPrivateKey     string
	Expired          string // date
	NotYetValid      string // date
	Unsupported      string
	CertChosen       string // holder
	CertDetail       string // masked NIF, date
	NothingInstalled string

	Encrypted      string
	EncryptedNoTPM string
	KeyInTPM       string
	KeyTPMFallback string
	Running        string
	InstallFailed  string // detail

	Reached      string
	PendingNone  string
	CountOne     string // the count of 1 pending notification
	CountMany    string // count
	DeadlineOne  string // date; after CountOne
	DeadlineMany string // date; after CountMany
	CertRevoked  string
	CertRefused  string
	AEATTimeout  string // seconds
	AEATNetwork  string
	NIFUnknown   string // AEAT code
	AEATError    string // AEAT code, AEAT message
	BrokerFailed string // detail
	RolledBack   string // file name
	TryAgain     string // certificate file
	Interrupted  string

	Deleting     string // file
	Deleted      string
	DeleteFailed string // file, detail
	CertReplaced string // the detail of DeleteFailed when the path names another file

	Done                string // in bold, before NextAs or NoRemoteYet
	NextAs              string // user
	NextAsAny           string
	GiveAgent           string
	AgentIntro          string // the agent guide command; the text for the agent, one line each, copied as is
	AgentComparecer     string
	AgentCertificates   string // only when certificate requests are on
	AgentNever          string
	DeviceLoginNote     string
	ComparecerOffNote   string
	CertificatesOffNote string
	// The census name line: the name declarations send with the NIF. It
	// shows only when the AEAT gave another name, or could not confirm it.
	CensusFromAEAT   string // census name: identified or similar
	CensusUnverified string // name
	NoRemoteYet      string
	ApproveHere      string

	AlreadySetUp      string
	AlreadySetUpHint  string
	OtherEnvironment  string // the installed environment
	StateCertificate  string
	StateCertValue    string // masked NIF, date
	StateCallers      string
	StateComparecer   string
	StateCertificates string
	ComparecerOn      string // On and Off are feminine in Spanish; comparecer is masculine
	ComparecerOff     string
	StateLevers       string
	StateLeversValue  string // lever 1 state, lever 2 state
	On                string
	Off               string
	StateUnknown      string // detail
	ActionQuestion    string
	ActionRenew       string
	ActionCallers     string
	ActionTPMKey      string
	ActionNothing     string
	CertPathQuestion  string
	NewCertQuestion   string // when it replaces a certificate
	Renewed           string
	KeyMoved          string
	KeyAlreadyInTPM   string
	KeyTPMCannot      string
	KeyNotMoved       string
	RestoredOld       string // file name
	CallersChanged    string

	// An update to this version: sudo aeat setup --update.
	ActionUpdate  string
	UpdatedFiles  string // path of the binary, unit names
	Updated       string
	UnitsOutdated string
	UpdateAlone   string
	TPMKeyAlone   string

	MissingFlags string // flags
	NeedRoot     string // command
	NeedTerminal string

	Removed          string
	MacRemoved       string
	RemovedNothing   string
	ConfigChanged    string // key, value
	CallerAdded      string // user
	CallerRemoved    string // user
	CallerNotPresent string // user
	CallerLocalAll   string
	CallersLocal     string
	CallersRemote    string
	CallersNoRemote  string
	CallerRemoteRow  string // name, short fingerprint, approved date

	NotSetUp            string
	CallersAllAlready   string
	RootRiskHintAdd     string // user
	UninstallWarning    string // in bold
	UninstallExplain    string
	UninstallNeedsYes   string
	UninstallIncomplete string // detail
	ComparecerValue     string
	CertificatesValue   string
	CensusNameValue     string // longest name
	NIFCheckValue       string
	NIFCheckLimitValue  string // highest limit

	// The SOAP trace.
	TraceValue     string
	TraceWarning   string // trace folder
	TraceNone      string
	TraceSkipped   string // number of entries
	TraceOutExists string // folder
	TraceExported  string // number of files
	TraceSinceAll  string
	TraceReadme    string // holder NIF, version, environment, since, number of files, export time

	// The command line of the admin commands.
	UnknownSetting   string // key
	ComparecerFlag   string
	CertificatesFlag string
	ApprovalFlag     string
	EnvFlag          string
	ChooseOne        string // flag, flag
	ListenDedicated  string
	CallersPending   string
	PendingRow       string // code, host/user, address, short fingerprint, expiry
	CallersHeld      string
	HeldRow          string // count, expiry of the first
	ApproveRequest   string // host, address, user, fingerprint
	ApproveQuestion  string
	ApproveDone      string // host/user
	ApproveNoMatch   string // code

	// aeat update.
	SelfUpToDate       string // installed version, channel
	SelfAvailable      string // version
	SelfDevBuild       string // installed version
	SelfNotInstallSh   string
	SelfPackageManager string
	SelfNoRelease      string // version
	SelfNotNewer       string // version, installed version
	SelfFetchFailed    string // error
	SelfVerifyFailed   string // error
	SelfVerified       string // sums file
	SelfWrongVersion   string // version of the binary, wanted version
	SelfChange         string // old version, new version
	SelfQuestion       string
	SelfNeedsYes       string
	SelfInstalled      string // version
	SelfHumanNoTTY     string
	SelfRolledBack     string // what failed, error, old version
	SelfRollbackFailed string // what failed, error
	SelfNoPrevious     string
	SelfBackQuestion   string // version
	SelfBack           string // version
	SelfChannelSaved   string // channel
	SelfStepInstall    string
	SelfStepStart      string
	SelfStepSetup      string
	SelfStepSelftest   string
	SelfCheckSet       string // on or off
	SelfCheckValue     string

	// macOS: the keychain and the LaunchDaemon.
	FileVaultOn      string
	FileVaultOff     string
	FileVaultUnknown string // detail
	MacNoDedicated   string
	MacRSAOnly       string
	KeyInKeychain    string
	MacPasswordWhy   string // minimum length
	MacLinuxOnly     string // flag
	KeychainRefused  string // detail
	MacNotAuthorized string
	MacUpdateNeedsPw string
	MacAuthorized    string // version
	MacAccessStale   string // detail
	MacNotKept       string

	// The plain terminal screen.
	AskNumber  string // range
	AskNumbers string // range
	AskAgain   string // range
	AskYesNo   string
}

var setupEN = Setup{
	BinaryDirOwner:    "The folder %s does not belong to root.",
	BinaryDirWritable: "The group or other users can write in the folder %s.",
	BinaryDirUnknown:  "Cannot check the folders of the aeat binary: %v",
	BinaryDirWhy:      "Another user could put another program where the broker runs aeat. Fix it, install aeat again and run setup again.",

	LanguageQuestion: "Language / Idioma",
	LanguageChosen:   "Language  %s",
	LanguageName:     "English",

	ThisMachine:     "This machine",
	Systemd:         "systemd %d",
	SystemdTooOld:   "systemd %d is too old: aeat needs systemd %d or newer.",
	SystemdUnknown:  "Could not read the systemd version: %s",
	TPM:             "TPM2",
	NoTPM:           "No TPM2 chip: without it, a copy of this disk is a copy of your key.",
	NoTPMAccepted:   "No TPM2 chip (--no-tpm): a copy of this disk is a copy of your key.",
	DiskEncrypted:   "encrypted disk",
	DiskPlain:       "The disk is not encrypted. Someone with physical access can boot another system and decrypt the certificate.",
	DiskUnknown:     "Could not tell whether the disk is encrypted (%s). If it is not, someone with physical access can boot another system and decrypt the certificate.",
	CertInMemory:    "certificate in memory",
	CertOnDisk:      "%s is on disk (%s). Deleting it may leave old copies in the file system. Next time, copy it to /dev/shm first.",
	CertOnDiskMac:   "%s is on disk (%s). Deleting it may leave old copies in snapshots and in Time Machine backups.",
	CertUnreadable:  "Cannot read %s: %s",
	CertNotRegular:  "%s is a symbolic link or not a regular file. Give the path of the .p12 file itself.",
	CertTooLarge:    "%s is larger than %d MiB. That is not a .p12 file with one certificate.",
	UsersUnreadable: "Cannot read the users of this machine: %s",

	Protection:       "aeat keeps your certificate in a broker.",
	ProtectionStrong: "Whoever uses aeat-cli asks it for actions and never sees the key.",

	ChoiceHint: "↑↓ choose · enter",

	LocationQuestion:      "Where do you want to use aeat-cli?",
	LocationHere:          "On this machine",
	LocationDedicated:     "On another machine",
	LocationDedicatedNote: "this one only keeps the certificate; not even root there can take the key",
	LocationChosenHere:    "Use  on this machine",
	LocationChosenDevice:  "Use  on another machine",

	AddressQuestion:      "At which address do you want aeat-cli to call this broker?",
	AddressTailscaleName: "detected from Tailscale (recommended)",
	AddressTailscaleIP:   "Tailscale IP",
	AddressLocal:         "local network",
	AddressOther:         "Other…",
	AddressPrompt:        "Address (name or IP, :port optional):",
	AddressInvalid:       "%q is not an address: write a name or an IP, with :port if you want.",
	Listening:            "Address  %s",
	ListeningDetail:      "TLS, each machine that calls needs a client certificate",

	CallersQuestion:    "Who can use aeat?",
	CallersHint:        "↑↓ · space marks · enter",
	CallersAll:         "All users",
	CallerRootRisk:     "can become root (%s)",
	CallerSudoPassword: "can use sudo with a password",
	CallerDockerIdle:   "in the group docker; the Docker daemon does not answer now",
	CallersChosen:      "Can use aeat  %s",
	CallersChosenAll:   "Can use aeat  all users",
	CallersChosenNone:  "Can use aeat  no user of this machine",
	CallersNone:        "Mark at least one user.",
	CallersRelogin:     "%s must %s to use aeat: a session that is already open does not have the group aeat.",
	CallersReloginMany: "%s must %s to use aeat: a session that is already open does not have the group aeat.",
	CallersReloginYou:  "Your open session does not have the group aeat yet: log out and back in.",
	CallersReloginMac:  "Your open session does not have the group aeat yet: open a new Terminal window.",
	NewSession:         "log out and back in",
	NewSessionMac:      "open a new Terminal window or tab",
	NoSuchUser:         "There is no user called %s. aeat does not create users. Create it first.",
	RootRisk:           "%s can become root without a password: %s. Then any program that runs as that user can get your key.",
	RootSudoPassword:   "%s can use sudo with a password: a program running as that user could capture the password when you type it. This checks common ways to root, not a proof.",
	RootReasonDocker:   "it is in the group docker and the Docker daemon answers",
	RootReasonGroup:    "it is in the group %s",
	RootReasonSudo:     "it can run sudo without a password",
	RootShortGroup:     "group %s",
	RootShortSudo:      "sudo without a password",
	RootRiskTitle:      "%s can become root",
	RootRiskWhy:        "A program that runs as %s could take the key. aeat cannot stop it.",
	RootRiskAllow:      "Allow %s anyway?",
	RootRiskHintFlags:  "Remove --caller %s, close that access (aeat security --root), or accept the risk with --accept-root-risk.",
	RootRiskAccepted:   "%s can become root: the key is not protected from programs that run as that user.",
	AllUsersExposed:    "Every user of this machine can use aeat: the key is not protected from the programs they run.",
	SudoUnknown:        "Could not read the sudo rules of %s. Check them: sudo -l -U USER.",

	ComparecerQuestion: "Allow comparecer?",
	ComparecerExplain:  "Opening a notification counts as notified and starts the deadline. It cannot be undone.",
	ComparecerChosen:   "Comparecer  %s",
	ComparecerAllowed:  "yes",
	ComparecerDenied:   "no",
	ComparecerWarning:  "Any authorized user, and any program that runs as one, will be able to open notifications without asking you.",

	CertificatesQuestion: "Allow requesting AEAT certificates in your name?",
	CertificatesExplain:  "Free and with no tax effect. Whoever uses aeat-cli will see your tax situation.",
	CertificatesChosen:   "Certificates  %s",
	CertificatesWarning:  "Any authorized user, and any program that runs as one, will be able to request AEAT certificates in your name, up to 10 a day.",
	CertificatesUnsaved:  "Certificate requests stay off. To turn them on: sudo aeat config set certificates.request on",

	ApprovalQuestion:     "How is the use of the certificate authorized?",
	ApprovalAgentLabel:   "Permanent authorization",
	ApprovalAgentNote:    "for programs and automatic tasks",
	ApprovalHumanLabel:   "Password on each use",
	ApprovalHumanNote:    "for manual use; a program cannot use it alone",
	ApprovalChosen:       "Authorization  %s",
	ApprovalPermanent:    "permanent",
	ApprovalEachUse:      "password on each use",
	ApprovalNeedsTPM:     "A password on each use needs the key inside the TPM, and this machine cannot keep it there.",
	ApprovalNotP12:       "It is not the password of the .p12: a new one, only for this machine.",
	NewPasswordQuestion:  "Password to use the certificate",
	NewPasswordPrompt:    "New password:",
	RepeatPasswordPrompt: "Repeat it:",
	PasswordRule:         "At least %d characters.",
	PasswordTooShort:     "Too short.",
	PasswordsDiffer:      "The two passwords differ.",
	TriesLeft:            "Tries left: %d.",
	CurrentPasswordQ:     "Current password",
	CurrentPassword:      "Password to use the certificate:",
	ApprovalWrong:        "Wrong password.",
	ApprovalLockedOut:    "The TPM is locked after too many wrong passwords. Try again later.",
	ApprovalSame:         "The authorization is already: %s. Nothing to change.",
	ApprovalNeedsCert:    "The TPM did not let the authorization change. Change it with the certificate:",
	ApprovalNeedsCertFix: "sudo aeat setup --cert FILE.p12 --approval %s",
	ActionApproval:       "Change how the use is authorized",

	ApprovalNotRestored:    "The change failed, and the old setup could not be put back: the broker may not work.",
	ApprovalNotRestoredFix: "Make the keychain again with your certificate: %s",

	CertQuestion:   "Your certificate",
	DeleteWarning:  "When it finishes, aeat deletes %s.",
	DeleteExplain:  "Keep a copy outside this machine.",
	Continue:       "Continue?",
	Yes:            "Yes",
	No:             "No",
	NothingChanged: "Nothing was changed.",

	PasswordPrompt:   "Password of %s:",
	WrongPassword:    "Wrong password.",
	TooManyTries:     "Three wrong passwords. Nothing was installed.",
	NoPrivateKey:     "This file has no private key",
	Expired:          "This certificate expired on %s.",
	NotYetValid:      "This certificate is not valid until %s.",
	Unsupported:      "This file is not a .p12 certificate that aeat can read.",
	CertChosen:       "Certificate  %s",
	CertDetail:       "%s · expires %s",
	NothingInstalled: "Nothing was installed.",

	Encrypted:      "Certificate encrypted with the TPM",
	EncryptedNoTPM: "Certificate encrypted with a key of this machine, without a TPM",
	KeyInTPM:       "Key kept in the TPM; it cannot be exported",
	KeyTPMFallback: "This TPM cannot keep the key inside: it stays encrypted with the TPM, as before; root could export it.",
	Running:        "Broker running",
	InstallFailed:  "Could not install: %s",

	Reached:      "Test with the AEAT",
	PendingNone:  "nothing pending",
	CountOne:     "1 pending notification",
	CountMany:    "%d pending notifications",
	DeadlineOne:  "due %s",
	DeadlineMany: "the first is due %s",
	CertRevoked:  "The AEAT refused this certificate: it is revoked.",
	CertRefused:  "The AEAT refused this certificate.",
	AEATTimeout:  "The AEAT did not answer in %d s.",
	AEATNetwork:  "The broker could not reach the AEAT.",
	NIFUnknown:   "The AEAT does not know the NIF of this certificate (code %s).",
	AEATError:    "The AEAT answered with an error (code %s): %s",
	BrokerFailed: "The broker did not answer: %s",
	RolledBack:   "Removed what setup installed. %s was NOT deleted.",
	TryAgain:     "Try again later: sudo aeat setup --cert %s",
	Interrupted:  "Interrupted.",

	Deleting:     "Deleting %s",
	Deleted:      ".p12 deleted",
	DeleteFailed: "Could not delete %s: %s. Delete it yourself.",
	CertReplaced: "it is no longer the file that setup read, so setup wrote nothing to it",

	Done:                "Done.",
	NextAs:              "Now, as %s:",
	NextAsAny:           "Now, as any user:",
	GiveAgent:           "Give this to your agent:",
	AgentIntro:          "With `aeat` you can deal with the AEAT for me: notifications, tax returns, NIF checks. Read `%s` first.",
	AgentComparecer:     "`aeat notifications comparecer` opens a notification, a legal act: do it only when I ask you.",
	AgentCertificates:   "`aeat certificates request` asks the AEAT for a certificate in my name, an act: do it only when I ask you.",
	AgentNever:          "You will never have my digital certificate. Do not ask for it or look for it.",
	DeviceLoginNote:     "No machine where you use aeat-cli may log in to this device",
	ComparecerOffNote:   "Comparecer: no",
	CertificatesOffNote: "Certificates: no",
	CensusFromAEAT:      "Census name: %s (from the AEAT)",
	CensusUnverified:    "The AEAT census did not confirm the name %s; if declarations fail, set it",
	NoRemoteYet:         "Now, on the machine where you will use aeat-cli, as the user that will use it:",
	ApproveHere:         "Then approve its request here",

	AlreadySetUp:      "aeat is already set up on this machine.",
	AlreadySetUpHint:  "To renew the certificate, run sudo aeat setup in a terminal. To change the callers: sudo aeat callers add USER or sudo aeat callers remove USER.",
	OtherEnvironment:  "This broker is set up for another AEAT environment (%s). To change it, uninstall it first: sudo aeat uninstall",
	StateCertificate:  "Certificate",
	StateCertValue:    "NIF %s · valid until %s",
	StateCallers:      "Callers",
	StateComparecer:   "comparecer",
	StateCertificates: "certificates",
	ComparecerOn:      "on",
	ComparecerOff:     "off",
	StateLevers:       "Levers",
	StateLeversValue:  "1 %s · 2 %s",
	On:                "on",
	Off:               "off",
	StateUnknown:      "The broker does not answer: %s",
	ActionQuestion:    "What do you want to do?",
	ActionRenew:       "Replace the certificate (renewal)",
	ActionCallers:     "Change the callers",
	ActionTPMKey:      "Move the key into the TPM",
	ActionNothing:     "Nothing, exit",
	CertPathQuestion:  "Path of the certificate (.p12):",
	NewCertQuestion:   "Path of the new certificate (.p12):",
	Renewed:           "Certificate replaced. The broker uses the new one.",
	KeyMoved:          "Key moved into the TPM. The broker uses it there, and the old encrypted copy is deleted.",
	KeyAlreadyInTPM:   "The key is already in the TPM. Nothing to move.",
	KeyTPMCannot:      "This TPM cannot keep this key inside.",
	KeyNotMoved:       "Nothing changed: the key is still encrypted with the TPM.",
	RestoredOld:       "The previous certificate is back. %s was NOT deleted.",
	CallersChanged:    "Callers changed. The broker read its configuration again.",

	ActionUpdate:  "Bring the binary and the systemd units to this version of aeat",
	UpdatedFiles:  "Written as root: %s, %s",
	Updated:       "aeat is up to date. The broker restarted and answers.",
	UnitsOutdated: "The systemd units are of an older version of aeat. To bring them up to date: sudo aeat setup --update",
	UpdateAlone:   "--update takes no other flag of setup but --certificates.",
	TPMKeyAlone:   "--tpm-key takes no other flag of setup.",

	MissingFlags: "Without a terminal, setup needs these flags: %s",
	NeedRoot:     "%s changes the system: run it with sudo.",
	NeedTerminal: "The password is read only from a terminal (/dev/tty).",

	Removed:          "Removed the broker, its credentials, units, configuration, group and binary. The TPM and credential.secret stay.",
	MacRemoved:       "Removed the broker, its LaunchDaemon, keychain, configuration, user, groups and binary.",
	RemovedNothing:   "aeat is not set up on this machine: nothing to remove.",
	ConfigChanged:    "%s = %s. The broker read its configuration again.",
	CallerAdded:      "%s can now call the broker.",
	CallerRemoved:    "%s can no longer call the broker.",
	CallerNotPresent: "%s is not a caller.",
	CallerLocalAll:   "All users of this machine (lever 1 off)",
	CallersLocal:     "Users of this machine",
	CallersRemote:    "Other machines",
	CallersNoRemote:  "none",
	CallerRemoteRow:  "%s · %s · approved %s",

	NotSetUp:            "aeat is not set up on this machine. Set it up: sudo aeat setup --cert FILE",
	CallersAllAlready:   "All users of this machine can call the broker (lever 1 off). To choose users instead, run sudo aeat setup in a terminal.",
	RootRiskHintAdd:     "Close that access (aeat security --root), or accept the risk: sudo aeat callers add %s --accept-root-risk",
	UninstallWarning:    "aeat uninstall deletes the encrypted certificate.",
	UninstallExplain:    "To set aeat up again you need your copy of the .p12.",
	UninstallNeedsYes:   "Without a terminal, uninstall needs --yes.",
	UninstallIncomplete: "Some parts could not be removed: %s",
	ComparecerValue:     "notifications.comparecer takes on or off.",
	CertificatesValue:   "certificates.request takes on or off.",
	CensusNameValue:     "identity.census_name takes 1 to %d letters, digits, spaces or .,'-&ºª: surnames, then the given name, as in the census.",
	NIFCheckValue:       "nif_check takes on or off.",
	NIFCheckLimitValue:  "nif_check.per_hour and nif_check.per_day take a whole number from 1 to %d, and per_hour may not pass per_day.",

	TraceValue:     "trace takes on or off.",
	TraceWarning:   "%s now keeps each call to the AEAT, with your full NIF and without the PDFs. Only root reads it. When you are done: sudo aeat trace export, then sudo aeat config set trace off",
	TraceNone:      "There is no SOAP trace on this machine. Turn it on with: sudo aeat config set trace on",
	TraceSkipped:   "%d entries of the trace folder are not regular files. They were not copied.",
	TraceOutExists: "%s already exists. Choose a new folder with --out.",
	TraceExported:  "%d trace files and README.txt copied. They hold your full NIF: send them only to the AEAT support. Folder:",
	TraceSinceAll:  "the start of the trace",
	TraceReadme: `SOAP trace of the aeat broker

NIF of the certificate holder: %s
Broker version: %s
AEAT environment: %s
Calls since: %s
Files: %d
Exported: %s

Each .txt file is one call to the AEAT: the time (UTC), the HTTP status,
the TLS protocol and cipher, the SOAP request as it was sent, and the
response. In the response, each base64 document was replaced by its size
and its SHA-256, and the verification code (CSV) of each document by
"[redacted]".
`,

	UnknownSetting:   "aeat config set knows these keys: notifications.comparecer, certificates.request, trace, identity.census_name, nif_check, nif_check.per_hour and nif_check.per_day. Not %q.",
	ComparecerFlag:   "--comparecer is on or off.",
	CertificatesFlag: "--certificates is on or off.",
	ApprovalFlag:     "--approval is agent or human.",
	EnvFlag:          "--env is production or preproduction, without the --dev flags.",
	ChooseOne:        "%s and %s: choose one.",
	ListenDedicated:  "--listen goes with --dedicated.",
	CallersPending:   "Requests waiting for approval",
	PendingRow:       "%s · %s from %s · key %s · expires %s",
	CallersHeld:      "Unfinished requests",
	HeldRow:          "%d, holding places; the first expires %s",
	ApproveRequest:   "Request from %s (%s), user %s, fingerprint %s",
	ApproveQuestion:  "Approve this caller?",
	ApproveDone:      "%s can now list and download your notifications.",
	ApproveNoMatch:   "No request waits with the code %s. A request expires after 15 minutes: ask for a new aeat connect.",

	SelfUpToDate:       "aeat %s is the newest version of the %s channel.",
	SelfAvailable:      "A new version is out: %s",
	SelfDevBuild:       "Development build (%s): name the release to install with --version.",
	SelfNotInstallSh:   "This aeat was not installed with install.sh.",
	SelfPackageManager: "update it with your package manager",
	SelfNoRelease:      "There is no release %s.",
	SelfNotNewer:       "%s is not newer than %s: name it with --version to install it.",
	SelfFetchFailed:    "Could not get the release: %v",
	SelfVerifyFailed:   "The download failed its check, nothing changed: %v",
	SelfVerified:       "SHA-256 checked with %s.",
	SelfWrongVersion:   "The binary says it is %s, not %s. Nothing changed.",
	SelfChange:         "Version: %s → %s",
	SelfQuestion:       "Update?",
	SelfNeedsYes:       "There is no terminal to ask on. Nothing changed.",
	SelfInstalled:      "aeat %s is installed.",
	SelfHumanNoTTY:     "Each use asks for a password and there is no terminal: aeat checked that the broker answers, without a call to the AEAT.",
	SelfRolledBack:     "%s failed (%v): aeat %s is back.",
	SelfRollbackFailed: "%s failed, and putting the previous version back failed too: %v",
	SelfNoPrevious:     "There is no previous version to go back to.",
	SelfBackQuestion:   "Go back to aeat %s?",
	SelfBack:           "aeat %s is back.",
	SelfChannelSaved:   "Update channel of this machine: %s.",
	SelfStepInstall:    "The install of the new binary",
	SelfStepStart:      "The start of the new binary",
	SelfStepSetup:      "setup --update",
	SelfStepSelftest:   "The self-test",
	SelfCheckSet:       "update.check = %s for every user of this machine.",
	SelfCheckValue:     "update.check takes on or off.",

	FileVaultOn:      "FileVault on",
	FileVaultOff:     "FileVault is off. Someone with physical access to this Mac can read its disk, the keychain file of aeat included.",
	FileVaultUnknown: "The state of FileVault is unknown: %v",
	MacNoDedicated:   "On macOS the broker runs only on this machine: a dedicated device needs Linux.",
	MacRSAOnly:       "On macOS the key must be RSA, and this certificate has another kind of key.",
	KeyInKeychain:    "Key kept in the keychain of aeat. macOS refuses to export it through its tools, but root, or a copy of /var/db/aeat, can get it.",
	MacPasswordWhy:   "On macOS this password also encrypts the keychain file, so it needs at least %d characters.",
	MacLinuxOnly:     "%s is for Linux only: on macOS the key is kept in a keychain file in /var/db/aeat.",
	KeychainRefused:  "The keychain refused the change: %v",
	MacNotAuthorized: "This binary is not authorized in the keychain.",
	MacUpdateNeedsPw: "On macOS the installed binary authorizes the new one in the keychain, and that needs the password of each use: run aeat update in a terminal.",
	MacAuthorized:    "The keychain lets %s use the key",
	MacAccessStale:   "The keychain still lists the binaries by their old paths: %v",
	MacNotKept:       "The installed binary may not use the keychain: it is not kept as the previous one.",

	AskNumber:  "Number (%s, Enter: the selected one): ",
	AskNumbers: "Numbers separated by spaces (%s, Enter: the marked ones): ",
	AskAgain:   "Answer with numbers from %s.",
	AskYesNo:   "y/n",
}

var setupES = Setup{
	BinaryDirOwner:    "La carpeta %s no es de root.",
	BinaryDirWritable: "El grupo u otros usuarios pueden escribir en la carpeta %s.",
	BinaryDirUnknown:  "No se pueden comprobar las carpetas del binario de aeat: %v",
	BinaryDirWhy:      "Otro usuario podría poner otro programa donde el broker ejecuta aeat. Corrígelo, instala aeat de nuevo y ejecuta setup de nuevo.",

	LanguageQuestion: "Language / Idioma",
	LanguageChosen:   "Idioma  %s",
	LanguageName:     "Español",

	ThisMachine:     "Esta máquina",
	Systemd:         "systemd %d",
	SystemdTooOld:   "systemd %d es demasiado antiguo: aeat necesita systemd %d o posterior.",
	SystemdUnknown:  "No se ha podido leer la versión de systemd: %s",
	TPM:             "TPM2",
	NoTPM:           "No hay chip TPM2: sin él, una copia de este disco es una copia de tu clave.",
	NoTPMAccepted:   "Sin chip TPM2 (--no-tpm): una copia de este disco es una copia de tu clave.",
	DiskEncrypted:   "disco cifrado",
	DiskPlain:       "El disco no está cifrado. Alguien con acceso físico puede arrancar otro sistema y descifrar el certificado.",
	DiskUnknown:     "No se sabe si el disco está cifrado (%s). Si no lo está, alguien con acceso físico puede arrancar otro sistema y descifrar el certificado.",
	CertInMemory:    "certificado en memoria",
	CertOnDisk:      "%s está en disco (%s). Al borrarlo pueden quedar copias antiguas en el sistema de archivos. La próxima vez, cópialo antes a /dev/shm.",
	CertOnDiskMac:   "%s está en disco (%s). Al borrarlo pueden quedar copias antiguas en instantáneas y en las copias de Time Machine.",
	CertUnreadable:  "No se puede leer %s: %s",
	CertNotRegular:  "%s es un enlace simbólico o no es un archivo normal. Indica la ruta del propio archivo .p12.",
	CertTooLarge:    "%s ocupa más de %d MiB. No es un archivo .p12 con un certificado.",
	UsersUnreadable: "No se pueden leer los usuarios de esta máquina: %s",

	Protection:       "aeat guarda tu certificado en un broker.",
	ProtectionStrong: "Quien use aeat-cli le pide acciones; nunca ve la clave.",

	ChoiceHint: "↑↓ elegir · enter",

	LocationQuestion:      "¿Dónde quieres usar aeat-cli?",
	LocationHere:          "En esta máquina",
	LocationDedicated:     "En otra máquina",
	LocationDedicatedNote: "esta solo guarda el certificado; ni root allí puede llevarse la clave",
	LocationChosenHere:    "Uso  en esta máquina",
	LocationChosenDevice:  "Uso  en otra máquina",

	AddressQuestion:      "¿En qué dirección quieres que aeat-cli llame a este broker?",
	AddressTailscaleName: "detectado en Tailscale (recomendado)",
	AddressTailscaleIP:   "IP de Tailscale",
	AddressLocal:         "red local",
	AddressOther:         "Otra…",
	AddressPrompt:        "Dirección (nombre o IP, :puerto opcional):",
	AddressInvalid:       "%q no es una dirección: escribe un nombre o una IP, con :puerto si quieres.",
	Listening:            "Dirección  %s",
	ListeningDetail:      "TLS, cada máquina que llame necesita un certificado de cliente",

	CallersQuestion:    "¿Quién puede usar aeat?",
	CallersHint:        "↑↓ · espacio marcar · enter",
	CallersAll:         "Todos los usuarios",
	CallerRootRisk:     "puede hacerse root (%s)",
	CallerSudoPassword: "puede usar sudo con contraseña",
	CallerDockerIdle:   "en el grupo docker; el demonio de Docker no responde ahora",
	CallersChosen:      "Pueden usar aeat  %s",
	CallersChosenAll:   "Pueden usar aeat  todos los usuarios",
	CallersChosenNone:  "Pueden usar aeat  ningún usuario de esta máquina",
	CallersNone:        "Marca al menos un usuario.",
	CallersRelogin:     "%s debe %s para usar aeat: la sesión que ya tiene abierta no tiene el grupo aeat.",
	CallersReloginMany: "%s deben %s para usar aeat: las sesiones que ya tienen abiertas no tienen el grupo aeat.",
	CallersReloginYou:  "Tu sesión abierta aún no tiene el grupo aeat: cierra sesión y vuelve a entrar.",
	CallersReloginMac:  "Tu sesión abierta aún no tiene el grupo aeat: abre otra ventana de Terminal.",
	NewSession:         "cerrar sesión y volver a entrar",
	NewSessionMac:      "abrir una ventana o pestaña nueva de Terminal",
	NoSuchUser:         "No hay ningún usuario llamado %s. aeat no crea usuarios. Créalo primero.",
	RootRisk:           "%s puede hacerse root sin contraseña: %s. Entonces cualquier programa que corra como ese usuario puede llevarse tu clave.",
	RootSudoPassword:   "%s puede usar sudo con contraseña: un programa que corra como ese usuario podría capturar la contraseña cuando la teclees. Esto comprueba vías habituales a root, no es una prueba.",
	RootReasonDocker:   "está en el grupo docker y el demonio de Docker responde",
	RootReasonGroup:    "está en el grupo %s",
	RootReasonSudo:     "puede usar sudo sin contraseña",
	RootShortGroup:     "grupo %s",
	RootShortSudo:      "sudo sin contraseña",
	RootRiskTitle:      "%s puede hacerse root",
	RootRiskWhy:        "Un programa que corra como %s podría llevarse la clave. aeat no puede impedirlo.",
	RootRiskAllow:      "¿Permitir a %s igualmente?",
	RootRiskHintFlags:  "Quita --caller %s, cierra ese acceso (aeat security --root) o acepta el riesgo con --accept-root-risk.",
	RootRiskAccepted:   "%s puede hacerse root: la clave no está protegida de los programas que corran como ese usuario.",
	AllUsersExposed:    "Todos los usuarios de esta máquina pueden usar aeat: la clave no está protegida de los programas que ellos ejecuten.",
	SudoUnknown:        "No se han podido leer las reglas de sudo de %s. Revísalas: sudo -l -U USUARIO.",

	ComparecerQuestion: "¿Permitir comparecer?",
	ComparecerExplain:  "Abrir una notificación cuenta como notificada y empieza el plazo. No se deshace.",
	ComparecerChosen:   "Comparecer  %s",
	ComparecerAllowed:  "sí",
	ComparecerDenied:   "no",
	ComparecerWarning:  "Cualquier usuario autorizado, y cualquier programa que corra como él, podrá abrir notificaciones sin preguntarte.",

	CertificatesQuestion: "¿Permitir pedir certificados de la AEAT en tu nombre?",
	CertificatesExplain:  "Gratis y sin efecto tributario. Quien use aeat-cli verá tu situación tributaria.",
	CertificatesChosen:   "Certificados  %s",
	CertificatesWarning:  "Cualquier usuario autorizado, y cualquier programa que corra como él, podrá pedir certificados de la AEAT en tu nombre, hasta 10 al día.",
	CertificatesUnsaved:  "La petición de certificados sigue desactivada. Para activarla: sudo aeat config set certificates.request on",

	ApprovalQuestion:     "¿Cómo se autoriza el uso del certificado?",
	ApprovalAgentLabel:   "Autorización permanente",
	ApprovalAgentNote:    "para programas y tareas automáticas",
	ApprovalHumanLabel:   "Contraseña en cada uso",
	ApprovalHumanNote:    "para uso manual; un programa no puede usarlo solo",
	ApprovalChosen:       "Autorización  %s",
	ApprovalPermanent:    "permanente",
	ApprovalEachUse:      "contraseña en cada uso",
	ApprovalNeedsTPM:     "La contraseña en cada uso necesita la clave dentro del TPM, y esta máquina no puede guardarla ahí.",
	ApprovalNotP12:       "No es la contraseña del .p12: es una nueva, solo para esta máquina.",
	NewPasswordQuestion:  "Contraseña para usar el certificado",
	NewPasswordPrompt:    "Contraseña nueva:",
	RepeatPasswordPrompt: "Repítela:",
	PasswordRule:         "Al menos %d caracteres.",
	PasswordTooShort:     "Demasiado corta.",
	PasswordsDiffer:      "Las dos contraseñas no coinciden.",
	TriesLeft:            "Intentos que quedan: %d.",
	CurrentPasswordQ:     "Contraseña actual",
	CurrentPassword:      "Contraseña para usar el certificado:",
	ApprovalWrong:        "Contraseña incorrecta.",
	ApprovalLockedOut:    "El TPM está bloqueado tras demasiadas contraseñas incorrectas. Prueba más tarde.",
	ApprovalSame:         "La autorización ya es: %s. No hay nada que cambiar.",
	ApprovalNeedsCert:    "El TPM no ha dejado cambiar la autorización. Cámbiala con el certificado:",
	ApprovalNeedsCertFix: "sudo aeat setup --cert FICHERO.p12 --approval %s",
	ActionApproval:       "Cambiar cómo se autoriza",

	ApprovalNotRestored:    "El cambio ha fallado y no se ha podido dejar como estaba: puede que el broker no funcione.",
	ApprovalNotRestoredFix: "Crea de nuevo el llavero con tu certificado: %s",

	CertQuestion:   "Tu certificado",
	DeleteWarning:  "Al terminar, aeat borra %s.",
	DeleteExplain:  "Guarda una copia fuera de esta máquina.",
	Continue:       "¿Seguimos?",
	Yes:            "Sí",
	No:             "No",
	NothingChanged: "No se ha cambiado nada.",

	PasswordPrompt:   "Contraseña de %s:",
	WrongPassword:    "Contraseña incorrecta.",
	TooManyTries:     "Tres contraseñas incorrectas. No se ha instalado nada.",
	NoPrivateKey:     "Este archivo no tiene clave privada",
	Expired:          "Este certificado caducó el %s.",
	NotYetValid:      "Este certificado no es válido hasta el %s.",
	Unsupported:      "Este archivo no es un certificado .p12 que aeat sepa leer.",
	CertChosen:       "Certificado  %s",
	CertDetail:       "%s · caduca el %s",
	NothingInstalled: "No se ha instalado nada.",

	Encrypted:      "Certificado cifrado con el TPM",
	EncryptedNoTPM: "Certificado cifrado con una clave de esta máquina, sin TPM",
	KeyInTPM:       "Clave guardada en el TPM; no se puede exportar",
	KeyTPMFallback: "Este TPM no puede guardar la clave dentro: queda cifrada con el TPM, como antes; root podría exportarla.",
	Running:        "Broker en marcha",
	InstallFailed:  "No se ha podido instalar: %s",

	Reached:      "Prueba con la AEAT",
	PendingNone:  "nada pendiente",
	CountOne:     "1 notificación pendiente",
	CountMany:    "%d notificaciones pendientes",
	DeadlineOne:  "vence el %s",
	DeadlineMany: "la primera vence el %s",
	CertRevoked:  "La AEAT ha rechazado este certificado: está revocado.",
	CertRefused:  "La AEAT ha rechazado este certificado.",
	AEATTimeout:  "La AEAT no ha respondido en %d s.",
	AEATNetwork:  "El broker no ha podido llegar a la AEAT.",
	NIFUnknown:   "La AEAT no conoce el NIF de este certificado (código %s).",
	AEATError:    "La AEAT ha respondido con un error (código %s): %s",
	BrokerFailed: "El broker no ha respondido: %s",
	RolledBack:   "Se ha quitado lo que instaló setup. %s NO se ha borrado.",
	TryAgain:     "Prueba más tarde: sudo aeat setup --cert %s",
	Interrupted:  "Interrumpido.",

	Deleting:     "Borrando %s",
	Deleted:      ".p12 borrado",
	DeleteFailed: "No se ha podido borrar %s: %s. Bórralo tú.",
	CertReplaced: "ya no es el archivo que leyó setup, así que setup no ha escrito nada en él",

	Done:                "Listo.",
	NextAs:              "Ahora, como %s:",
	NextAsAny:           "Ahora, como cualquier usuario:",
	GiveAgent:           "Dale esto a tu agente:",
	AgentIntro:          "Con `aeat` puedes tratar con la AEAT por mí: notificaciones, declaraciones, comprobación de NIF. Lee primero `%s`.",
	AgentComparecer:     "`aeat notifications comparecer` abre una notificación, un acto legal: hazlo solo cuando yo te lo pida.",
	AgentCertificates:   "`aeat certificates request` pide a la AEAT un certificado en mi nombre, un acto: hazlo solo cuando yo te lo pida.",
	AgentNever:          "Nunca tendrás mi certificado digital. No lo pidas ni lo busques.",
	DeviceLoginNote:     "Ninguna máquina donde uses aeat-cli debe poder entrar en este dispositivo",
	ComparecerOffNote:   "Comparecer: no",
	CertificatesOffNote: "Certificados: no",
	CensusFromAEAT:      "Nombre censal: %s (de la AEAT)",
	CensusUnverified:    "El censo de la AEAT no ha confirmado el nombre %s; si fallan las declaraciones, fíjalo",
	NoRemoteYet:         "Ahora, en la máquina donde usarás aeat-cli, con el usuario que lo usará:",
	ApproveHere:         "Después aprueba aquí su solicitud",

	AlreadySetUp:      "aeat ya está configurado en esta máquina.",
	AlreadySetUpHint:  "Para renovar el certificado, ejecuta sudo aeat setup en un terminal. Para cambiar quién puede llamar: sudo aeat callers add USUARIO o sudo aeat callers remove USUARIO.",
	OtherEnvironment:  "Este broker está instalado para otro entorno de la AEAT (%s). Para cambiarlo, desinstálalo antes: sudo aeat uninstall",
	StateCertificate:  "Certificado",
	StateCertValue:    "NIF %s · válido hasta el %s",
	StateCallers:      "Pueden llamar",
	StateComparecer:   "comparecer",
	StateCertificates: "certificados",
	ComparecerOn:      "activado",
	ComparecerOff:     "desactivado",
	StateLevers:       "Palancas",
	StateLeversValue:  "1 %s · 2 %s",
	On:                "activada",
	Off:               "desactivada",
	StateUnknown:      "El broker no responde: %s",
	ActionQuestion:    "¿Qué quieres hacer?",
	ActionRenew:       "Cambiar el certificado (renovación)",
	ActionCallers:     "Cambiar quién puede llamar",
	ActionTPMKey:      "Mover la clave al TPM",
	ActionNothing:     "Nada, salir",
	CertPathQuestion:  "Ruta del certificado (.p12):",
	NewCertQuestion:   "Ruta del nuevo certificado (.p12):",
	Renewed:           "Certificado cambiado. El broker ya usa el nuevo.",
	KeyMoved:          "Clave movida al TPM. El broker ya la usa ahí, y la copia cifrada anterior se ha borrado.",
	KeyAlreadyInTPM:   "La clave ya está en el TPM. No hay nada que mover.",
	KeyTPMCannot:      "Este TPM no puede guardar esta clave dentro.",
	KeyNotMoved:       "No ha cambiado nada: la clave sigue cifrada con el TPM.",
	RestoredOld:       "Se ha vuelto al certificado anterior. %s NO se ha borrado.",
	CallersChanged:    "Cambiado quién puede llamar. El broker ha vuelto a leer su configuración.",

	ActionUpdate:  "Poner el binario y las unidades de systemd al día con esta versión de aeat",
	UpdatedFiles:  "Escrito como root: %s, %s",
	Updated:       "aeat está al día. El broker se ha reiniciado y responde.",
	UnitsOutdated: "Las unidades de systemd son de una versión anterior de aeat. Para ponerlas al día: sudo aeat setup --update",
	UpdateAlone:   "--update no admite ninguna otra opción de setup salvo --certificates.",
	TPMKeyAlone:   "--tpm-key no admite ninguna otra opción de setup.",

	MissingFlags: "Sin terminal, setup necesita estas opciones: %s",
	NeedRoot:     "%s cambia el sistema: ejecútalo con sudo.",
	NeedTerminal: "La contraseña solo se lee de un terminal (/dev/tty).",

	Removed:          "Quitados el broker, sus credenciales, unidades, configuración, grupo y binario. El TPM y credential.secret se quedan.",
	MacRemoved:       "Quitados el broker, su LaunchDaemon, llavero, configuración, usuario, grupos y binario.",
	RemovedNothing:   "aeat no está configurado en esta máquina: no hay nada que quitar.",
	ConfigChanged:    "%s = %s. El broker ha vuelto a leer su configuración.",
	CallerAdded:      "%s ya puede llamar al broker.",
	CallerRemoved:    "%s ya no puede llamar al broker.",
	CallerNotPresent: "%s no puede llamar al broker.",
	CallerLocalAll:   "Todos los usuarios de esta máquina (palanca 1 desactivada)",
	CallersLocal:     "Usuarios de esta máquina",
	CallersRemote:    "Otras máquinas",
	CallersNoRemote:  "ninguna",
	CallerRemoteRow:  "%s · %s · aprobada el %s",

	NotSetUp:            "aeat no está configurado en esta máquina. Configúralo: sudo aeat setup --cert ARCHIVO",
	CallersAllAlready:   "Todos los usuarios de esta máquina pueden llamar al broker (palanca 1 desactivada). Para elegir usuarios, ejecuta sudo aeat setup en un terminal.",
	RootRiskHintAdd:     "Cierra ese acceso (aeat security --root) o acepta el riesgo: sudo aeat callers add %s --accept-root-risk",
	UninstallWarning:    "aeat uninstall borra el certificado cifrado.",
	UninstallExplain:    "Para volver a configurar aeat necesitarás tu copia del .p12.",
	UninstallNeedsYes:   "Sin terminal, uninstall necesita --yes.",
	UninstallIncomplete: "No se han podido quitar algunas partes: %s",
	ComparecerValue:     "notifications.comparecer admite on u off.",
	CertificatesValue:   "certificates.request admite on u off.",
	CensusNameValue:     "identity.census_name admite de 1 a %d letras, cifras, espacios o .,'-&ºª: apellidos y después nombre, como en el censo.",
	NIFCheckValue:       "nif_check admite on u off.",
	NIFCheckLimitValue:  "nif_check.per_hour y nif_check.per_day admiten un número entero de 1 a %d, y per_hour no puede pasar de per_day.",

	TraceValue:     "trace admite on u off.",
	TraceWarning:   "%s guarda ahora cada llamada a la AEAT, con tu NIF completo y sin los PDF. Solo root la lee. Cuando acabes: sudo aeat trace export y después sudo aeat config set trace off",
	TraceNone:      "No hay traza SOAP en esta máquina. Actívala con: sudo aeat config set trace on",
	TraceSkipped:   "%d entradas de la carpeta de la traza no son ficheros normales. No se han copiado.",
	TraceOutExists: "%s ya existe. Elige una carpeta nueva con --out.",
	TraceExported:  "Copiados %d ficheros de traza y README.txt. Llevan tu NIF completo: envíalos solo al soporte de la AEAT. Carpeta:",
	TraceSinceAll:  "el principio de la traza",
	TraceReadme: `Traza SOAP del broker aeat

NIF del titular del certificado: %s
Versión del broker: %s
Entorno de la AEAT: %s
Llamadas desde: %s
Ficheros: %d
Exportada: %s

Cada fichero .txt es una llamada a la AEAT: la hora (UTC), el estado HTTP,
el protocolo y el cifrado TLS, la petición SOAP tal como se envió y la
respuesta. En la respuesta, cada documento en base64 se ha sustituido por
su tamaño y su SHA-256, y el código seguro de verificación (CSV) de cada
documento por "[redacted]".
`,

	UnknownSetting:   "aeat config set conoce estas claves: notifications.comparecer, certificates.request, trace, identity.census_name, nif_check, nif_check.per_hour y nif_check.per_day. No %q.",
	ComparecerFlag:   "--comparecer es on u off.",
	CertificatesFlag: "--certificates es on u off.",
	ApprovalFlag:     "--approval es agent o human.",
	EnvFlag:          "--env es production o preproduction, sin las opciones --dev.",
	ChooseOne:        "%s y %s: elige una.",
	ListenDedicated:  "--listen va con --dedicated.",
	CallersPending:   "Solicitudes que esperan aprobación",
	PendingRow:       "%s · %s desde %s · clave %s · caduca %s",
	CallersHeld:      "Solicitudes sin terminar",
	HeldRow:          "%d, ocupando plazas; la primera caduca %s",
	ApproveRequest:   "Solicitud desde %s (%s), usuario %s, huella %s",
	ApproveQuestion:  "¿Aprobar este caller?",
	ApproveDone:      "%s ya puede listar y descargar tus notificaciones.",
	ApproveNoMatch:   "Ninguna solicitud espera con el código %s. Una solicitud caduca a los 15 minutos: pide un nuevo aeat connect.",

	SelfUpToDate:       "aeat %s es la versión más nueva del canal %s.",
	SelfAvailable:      "Hay una versión nueva: %s",
	SelfDevBuild:       "Versión de desarrollo (%s): indica con --version la versión que quieres instalar.",
	SelfNotInstallSh:   "Este aeat no se instaló con install.sh.",
	SelfPackageManager: "actualiza con tu gestor de paquetes",
	SelfNoRelease:      "No existe la versión %s.",
	SelfNotNewer:       "%s no es posterior a %s: indícala con --version para instalarla.",
	SelfFetchFailed:    "No se pudo obtener la versión: %v",
	SelfVerifyFailed:   "La descarga no pasó la comprobación, no ha cambiado nada: %v",
	SelfVerified:       "SHA-256 comprobado con %s.",
	SelfWrongVersion:   "El binario dice ser %s, no %s. No ha cambiado nada.",
	SelfChange:         "Versión: %s → %s",
	SelfQuestion:       "¿Actualizar?",
	SelfNeedsYes:       "No hay terminal en la que preguntar. No ha cambiado nada.",
	SelfInstalled:      "aeat %s instalado.",
	SelfHumanNoTTY:     "Cada uso pide contraseña y no hay terminal: aeat ha comprobado que el broker responde, sin llamar a la AEAT.",
	SelfRolledBack:     "%s falló (%v): vuelve a estar aeat %s.",
	SelfRollbackFailed: "%s falló, y volver a la versión anterior también falló: %v",
	SelfNoPrevious:     "No hay una versión anterior a la que volver.",
	SelfBackQuestion:   "¿Volver a aeat %s?",
	SelfBack:           "Vuelve a estar aeat %s.",
	SelfChannelSaved:   "Canal de actualización de esta máquina: %s.",
	SelfStepInstall:    "La instalación del binario nuevo",
	SelfStepStart:      "El arranque del binario nuevo",
	SelfStepSetup:      "setup --update",
	SelfStepSelftest:   "La prueba",
	SelfCheckSet:       "update.check = %s para todos los usuarios de esta máquina.",
	SelfCheckValue:     "update.check admite on u off.",

	FileVaultOn:      "FileVault activado",
	FileVaultOff:     "FileVault está desactivado. Alguien con acceso físico a este Mac puede leer su disco, también el archivo del llavero de aeat.",
	FileVaultUnknown: "No se sabe el estado de FileVault: %v",
	MacNoDedicated:   "En macOS el broker solo funciona en esta máquina: un dispositivo dedicado necesita Linux.",
	MacRSAOnly:       "En macOS la clave debe ser RSA, y este certificado tiene otro tipo de clave.",
	KeyInKeychain:    "Clave guardada en el llavero de aeat. macOS impide exportarla con sus herramientas, pero root, o una copia de /var/db/aeat, pueden obtenerla.",
	MacPasswordWhy:   "En macOS esta contraseña cifra también el archivo del llavero, así que necesita al menos %d caracteres.",
	MacLinuxOnly:     "%s es solo para Linux: en macOS la clave se guarda en un archivo de llavero en /var/db/aeat.",
	KeychainRefused:  "El llavero rechazó el cambio: %v",
	MacNotAuthorized: "Este binario no está autorizado en el llavero.",
	MacUpdateNeedsPw: "En macOS el binario instalado autoriza al nuevo en el llavero, y para eso hace falta la contraseña de cada uso: ejecuta aeat update en una terminal.",
	MacAuthorized:    "El llavero deja usar la clave a %s",
	MacAccessStale:   "El llavero sigue nombrando los binarios por sus rutas antiguas: %v",
	MacNotKept:       "El binario instalado no puede usar el llavero: no se guarda como el anterior.",

	AskNumber:  "Número (%s, Intro: el seleccionado): ",
	AskNumbers: "Números separados por espacios (%s, Intro: los marcados): ",
	AskAgain:   "Responde con números de %s.",
	AskYesNo:   "s/n",
}

// S returns the setup texts of the language; Spanish for an unknown one.
func (l Lang) S() *Setup {
	if l == EN {
		return &setupEN
	}
	return &setupES
}
