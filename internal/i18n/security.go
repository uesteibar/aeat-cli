package i18n

// Section IDs of aeat security, in the order of plan section 9.
const (
	SectionTPM          = "tpm"
	SectionTPMHere      = "tpm-here"
	SectionTPMLimits    = "tpm-limits"
	SectionAgent        = "agent"
	SectionRoot         = "root"
	SectionComparecer   = "comparecer"
	SectionCertificates = "certificates"
	SectionRisks        = "risks"
	SectionLevers       = "levers"
	// On macOS the keychain takes the place of the TPM.
	SectionKeychain       = "keychain"
	SectionKeychainLimits = "keychain-limits"
)

// osDarwin is runtime.GOOS on macOS.
const osDarwin = "darwin"

// Link is an external reference of a section.
type Link struct{ Title, URL string }

// Section is one part of aeat security.
type Section struct {
	ID    string
	Title string
	Text  []string // paragraphs
	Links []Link
}

// References of plan section 18. Their titles are names, the same in both
// languages.
var (
	linkTCG      = Link{"Trusted Computing Group, TPM summary", "https://trustedcomputinggroup.org/resource/trusted-platform-module-tpm-summary/"}
	linkArchTPM  = Link{"Arch Wiki, Trusted Platform Module", "https://wiki.archlinux.org/title/Trusted_Platform_Module"}
	linkMSTPM    = Link{"Microsoft, TPM overview", "https://learn.microsoft.com/en-us/windows/security/hardware-security/tpm/trusted-platform-module-overview"}
	linkCreds    = Link{"systemd, Credentials", "https://systemd.io/CREDENTIALS/"}
	linkCredsMan = Link{"systemd-creds manual", "https://www.freedesktop.org/software/systemd/man/latest/systemd-creds.html"}
	linkExec     = Link{"systemd.exec manual: LoadCredentialEncrypted=, DynamicUser=", "https://www.freedesktop.org/software/systemd/man/latest/systemd.exec.html"}
	linkDocker   = Link{"Docker, daemon attack surface", "https://docs.docker.com/engine/security/#docker-daemon-attack-surface"}
	linkRootless = Link{"Docker, rootless mode", "https://docs.docker.com/engine/security/rootless/"}
	linkLey39    = Link{"Ley 39/2015, article 43 (BOE)", "https://www.boe.es/buscar/act.php?id=BOE-A-2015-10565"}
)

// Security holds the explanation of aeat security and the texts of aeat
// doctor, which reuses the explanation as the reason of each problem.
type Security struct {
	Title string
	Intro string

	TPMTitle        string
	TPM             string
	TPMHereTitle    string
	TPMHere         string
	TPMLimitsTitle  string
	TPMLimits       string
	AgentTitle      string
	Agent           string
	RootTitle       string
	RootWhy         string
	RootDocker      string
	RootFix         string
	ComparecerTitle string
	Comparecer      string
	ComparecerState string // on or off, translated
	// CertificatesTitle and Certificates explain the switch
	// certificates.request; CertificatesState says its value here.
	CertificatesTitle string
	Certificates      string
	CertificatesState string // on or off, translated
	RisksTitle        string
	RiskRoot          string
	RiskPassword      string
	RiskRemember      string
	RiskDisk          string
	RiskVerbs         string
	RiskContent       string
	RiskBugs          string
	RiskSetup         string
	RiskLost          string
	LeversTitle       string
	LeversBase        string
	Lever1            string
	Lever2            string
	LeversTogether    string
	Lever1How         string
	Lever2How         string

	// The installation the explanation runs on.
	ThisInstallation string // role, levers
	RoleNone         string
	RoleHere         string
	RoleDevice       string
	RoleAgent        string // broker address
	Lever1On         string // callers
	Lever1Off        string
	Lever1Unknown    string
	Lever2On         string
	Lever2Off        string
	On               string
	Off              string

	// aeat doctor.
	DoctorLevers     string // levers
	AllGood          string
	DetailHidden     string // after a check whose raw error --verbose shows
	OpenRisks        string
	RiskIsolate      string
	RiskMove         string
	RiskMoveTPM      string
	RiskAgentRoot    string
	RiskComparecer   string
	NeedsRoot        string // check
	Unchecked        string // check
	NotSetUp         string
	NotSetUpFix      string
	SettingsBroken   string // error
	SettingsFix      string
	Systemd          string // version
	SystemdOld       string // version, minimum
	SystemdUnknown   string // error
	SystemdFix       string
	TPMWorks         string
	TPMMissing       string
	TPMFix           string
	TPMCheck         string
	KeyInTPM         string
	KeyExportable    string
	KeyExportWhy     string
	KeyMoveFix       string
	KeyHostOnly      string // a credential sealed with the host key only
	KeyHostWhy       string
	KeySealUnknown   string // an install that did not record what seals it
	KeyHereInside    string
	KeyHereExport    string
	KeyHereHost      string
	KeyHereUnknown   string
	HerePermanent    string
	HereEachUse      string
	ApprovalNoTimer  string // a broker that asks for a password at each use
	NoTimerWhy       string
	LockoutCheck     string
	LockoutUnknown   string // error
	LockoutTries     string // failures, failures that lock
	LockedOut        string
	LockoutWait      string // minutes
	LockedOutWhy     string
	DiskEncrypted    string
	DiskPlain        string
	DiskUnknown      string // detail
	DiskFix          string
	BinaryOK         string // path
	BinaryMissing    string // path
	BinaryOwner      string // path
	BinaryWritable   string // path
	BinaryNotFile    string // path
	BinaryUnknown    string // error
	BinaryWhy        string
	BinaryFixFile    string
	BinaryFixDir     string // folder, folder
	UnitsOK          string
	UnitsOutdated    string // unit names
	UnitsUnknown     string // error
	UnitsWhy         string
	UnitsFix         string
	DropInsOK        string
	DropInsFound     string // file paths
	DropInsUnknown   string // error
	DropInsWhy       string
	DropInsFix       string
	BrokerAnswers    string // version, environment
	BrokerNotCaller  string
	SessionGroup     string // group
	SessionGroupWhy  string
	SessionGroupFix  string
	SessionGroupMac  string // the fix on macOS
	BrokerDown       string // detail
	BrokerStops      string // the detail of a broker that stops at start
	BrokerNoSocket   string // the detail; socket
	BrokerSilent     string // the detail of a broker that gives no answer
	BrokerWhy        string
	BrokerFix        string
	BrokerFixRemote  string
	CertValid        string // date, days
	CertSoon         string // date, days
	CertExpired      string // date
	CertWhy          string
	CertFix          string
	CertCheck        string
	ComparecerOff    string
	ComparecerOn     string
	ComparecerWhy    string // why comparecer on is a warning
	ComparecerFix    string
	ComparecerRemote string
	ComparecerCheck  string
	CertificatesOff  string
	CertificatesOn   string
	PreproductionWhy string
	PreproductionFix string
	TraceOn          string // trace folder
	TraceWhy         string
	TraceFix         string
	CallersSome      string // names
	CallersNobody    string
	CallersAll       string
	CallersFix       string
	RootNone         string
	RootNoSudo       string
	RootExposed      string // user, ways
	RootExposedFix   string // users
	RootSudoPassword string // users
	RootSudoWhy      string
	RootSudoFix      string
	RootIdle         string // users
	RootIdleFix      string
	RootUnknown      string // user, error
	WayGroup         string // group
	WayDocker        string
	WaySudo          string
	SSHServer        string
	SSHServerNone    string
	SSHServerFix     string
	SSHKeys          string // users
	SSHKeysNone      string
	SSHKeysFix       string
	SSHKeysCheck     string
	TailscaleSSH     string
	TailscaleSSHFix  string
	TailscaleSSHNone string

	// aeat security on macOS: the sections that differ from Linux.
	KeychainTitle       string
	Keychain            string
	KeychainLimitsTitle string
	KeychainLimits      string
	MacAgent            string
	MacRootWhy          string
	MacRootAdmin        string
	MacRootFix          string
	MacRiskRoot         string
	MacRiskPassword     string
	MacRiskDisk         string
	MacRiskLost         string

	// aeat doctor on macOS.
	MacLinuxOnly          string
	DaemonRunning         string // label
	DaemonStops           string // label
	DaemonDown            string // label, detail
	DaemonWhy             string
	DaemonFix             string // plist
	DaemonOutdated        string // label
	DaemonOutdatedWhy     string
	MacBrokerFix          string // label, log file
	MacRiskMove           string
	ServiceUserOK         string // user
	ServiceUserMissing    string // user
	ServiceUserWhy        string
	ServiceUserFix        string
	ServiceUserWrong      string
	ServiceUserWrongWhy   string
	KeyInKeychain         string
	MacOffline            string
	MacOfflineWhy         string
	MacHerePermanent      string
	MacHereEachUse        string
	FileVaultOn           string
	FileVaultOff          string
	FileVaultUnknown      string // error
	FileVaultWhy          string
	FileVaultFix          string
	SIPOn                 string
	SIPOff                string
	SIPUnknown            string // detail
	SIPWhy                string
	SIPFix                string
	FilesOK               string // user, folders
	FilesOpen             string // folder, mode
	FilesOwner            string // folder, user
	FilesUnknown          string // error
	FilesWhy              string
	FilesFix              string // user, folder, folder
	FilesCheck            string
	KeychainAuthorized    string // binary
	KeychainNotAuthorized string
	KeychainUnknown       string // error
	KeychainWrongPassword string
	KeychainWhy           string
	KeychainCheck         string
	KeychainEachUse       string
	RootAdmin             string // users, group
	RootAdminFix          string
}

var securityEN = Security{
	Title: "How aeat protects your certificate",
	Intro: "Each claim has a reference. Parts: aeat security --levers (the security model) and aeat security --root (root and the group docker).",

	TPMTitle:          "What a TPM is",
	TPM:               "A TPM is a security chip, or a protected function of the processor, that holds keys inside it so they cannot be read back. Many machines already use it to unlock the disk at boot.",
	TPMHereTitle:      "What the TPM does here",
	TPMHere:           "When the TPM can hold it, aeat imports a copy of the private key into the TPM: that copy signs there and cannot be read back, not even by root. Your .p12 file is still a full copy: keep it offline. Otherwise aeat stores the certificate as a systemd credential, encrypted with the TPM and with a host key that only root can read. Either way the broker's copy works only on this machine: a stolen disk, a copy of the file or a backup is useless on other hardware. A machine set up with --no-tpm has no TPM: there the host key alone encrypts the credential, and that key is on the same disk. With the key in the TPM, the connection to the AEAT uses TLS 1.2, because the TPM signs only RSA PKCS#1 v1.5. In TLS 1.2 the client certificate (name and NIF) crosses the network in clear during the handshake.",
	TPMLimitsTitle:    "What the TPM does not do here",
	TPMLimits:         "It does not stop root on the running machine: root can use the key here, through the TPM, while the machine runs. With the key inside the TPM, root cannot take it away; with the encrypted credential, root can decrypt it and copy it. It does not limit what the certificate can do: the broker does that, with its fixed verbs and its policy.",
	AgentTitle:        "Why whoever uses aeat-cli cannot read the key",
	Agent:             "The broker runs as its own user, made by systemd for this service only. systemd decrypts the credential only for that service and gives it in memory that is not written to swap. The kernel does not let another user read the memory of the broker or attach a debugger to it. Whoever uses aeat-cli reaches the certificate only through the verbs.",
	RootTitle:         "Why the account that uses aeat-cli must not become root",
	RootWhy:           "Root can sign with the key and read the memory of the broker; with the key encrypted as a credential instead of in the TPM, it can also decrypt it and take it. An account that can become root without a password can do the same, and so can any program that runs as that user.",
	RootDocker:        "The usual case is the group docker: a member can start a container that mounts the disk of the host, so the group is equal to root. The same holds for the groups lxd, incus, incus-admin, libvirt and disk, and for sudo without a password. A member of docker is safe while the Docker daemon of root is off; rootless Docker is safe.",
	RootFix:           "To close it: take the account out of those groups, keep the Docker daemon of root off and use rootless Docker, and give the account no sudo without a password. Administer the machine from another account: a program that runs as that user can capture a sudo password typed in that account.",
	ComparecerTitle:   "What comparecer means",
	Comparecer:        "To comparecer is to open a notification. By law (Ley 39/2015, article 43) the notification then counts as served, and its deadlines start; one that nobody opens in 10 days counts as rejected. aeat lets no caller open one unless you allow it: sudo aeat config set notifications.comparecer on.",
	ComparecerState:   "Here comparecer is %s.",
	CertificatesTitle: "Certificate requests",
	Certificates:      "aeat can ask the AEAT for tax certificates in your name, such as being up to date with your tax obligations. A certificate has no tax effect and is free, but its PDF shows your tax situation to whoever asks for it, and carries a secure verification code (CSV) with which anyone can fetch the same PDF from the AEAT. Requests are off unless you turn them on with sudo aeat config set certificates.request on, and the broker makes at most 10 a day, for all callers together. Collecting a certificate requested before is always allowed.",
	CertificatesState: "Here certificate requests are %s.",
	RisksTitle:        "What stays at risk",
	RiskRoot:          "Root on the machine of the broker: it can sign with the key while it is root there and read the memory of the broker; it can decrypt a key kept as an encrypted credential. A root that copied the key file of the TPM and its auth value can still use them on this TPM after the approval changes: only a new certificate ends that. Lever 2 keeps it away from the machine where you use aeat-cli.",
	RiskPassword:      "An administrator password: a user who knows it can decrypt the credential. If the account that uses aeat-cli uses sudo with a password, a program that runs as that user can capture that password. Administer the machine from another account.",
	RiskRemember:      "A remembered password: with a password at each use, --remember keeps it in the memory of the broker for up to one hour, and root can read it there. Without --remember the broker forgets it after each use. aeat lock forgets it at once.",
	RiskDisk:          "Physical access to a machine without disk encryption: the credential is not bound to the boot state, so another system booted on the same machine can decrypt it.",
	RiskVerbs:         "The verbs: a caller can call every verb that the policy gives it, also when hidden instructions in what it reads steer it. Without lever 1, every process of an allowed user is a caller.",
	RiskContent:       "The content: a caller can read what it downloads. That is the purpose of the tool.",
	RiskBugs:          "A bug in the broker that a caller can reach, and kernel bugs that give root to a local user.",
	RiskSetup:         "The time of setup: the .p12 file is on the machine, protected only by its password.",
	RiskLost:          "A lost credential: a new system, a new motherboard or a cleared TPM makes it impossible to decrypt. The master copy of the .p12 outside the machine is the only way back.",
	LeversTitle:       "The security model: a base and two levers",
	LeversBase:        "Base, always present: the broker holds the key, offers fixed verbs only, and applies a policy. comparecer is denied by default.",
	Lever1:            "Lever 1, isolate whoever uses aeat-cli: it gets a user of its own, in a virtual machine or on another device, and the broker accepts only the callers in its list. It stops other programs, also other processes of your user, from calling the verbs.",
	Lever2:            "Lever 2, move the broker: the broker runs on a separate device that the machine where you use aeat-cli cannot administer, reached through the network. A program that becomes root on that machine then gets only the verbs, never the key.",
	LeversTogether:    "A root escalation on the machine where you use aeat-cli also breaks lever 1: root can use the credential of the isolated user. With lever 2, that is all root gets: the verbs, never the key, and never a change of the policy.",
	Lever1How:         "To add lever 1: create a user only to use aeat-cli, then run sudo aeat setup and choose only that user.",
	Lever2How:         "To add lever 2: run sudo aeat setup --dedicated on a device where you do not use aeat-cli, then aeat connect on the machine where you will use it.",

	ThisInstallation: "This installation: %s · %s",
	RoleNone:         "aeat is not set up on this machine",
	RoleHere:         "the broker runs on this machine, next to whoever uses aeat-cli",
	RoleDevice:       "dedicated broker device",
	RoleAgent:        "this machine uses the broker at %s",
	Lever1On:         "lever 1 on (%s)",
	Lever1Off:        "lever 1 off (all users of this machine)",
	Lever1Unknown:    "lever 1 depends on the user that uses aeat-cli on each machine",
	Lever2On:         "lever 2 on",
	Lever2Off:        "lever 2 off",
	On:               "on",
	Off:              "off",

	DoctorLevers:     "Levers: %s",
	AllGood:          "All in order",
	DetailHidden:     " (--verbose shows the error)",
	OpenRisks:        "Open risks",
	RiskIsolate:      "Any process of any user of this machine can call the verbs.",
	RiskMove:         "A program that becomes root on this machine can take the key.",
	RiskMoveTPM:      "A program that becomes root on this machine can use the key while it is root here, but cannot take it out of the TPM.",
	RiskAgentRoot:    "A program that becomes root on this machine can call the verbs as any caller of this machine, but cannot take the key.",
	RiskComparecer:   "A caller can open notifications: each opening is a legal act.",
	NeedsRoot:        "%s: not checked; it needs root (sudo aeat doctor)",
	Unchecked:        "%s: not checked",
	NotSetUp:         "aeat is not set up on this machine",
	NotSetUpFix:      "Set it up: sudo aeat setup --cert FILE. On a machine that uses a broker elsewhere: aeat connect BROKER",
	SettingsBroken:   "The configuration of the broker cannot be read: %v",
	SettingsFix:      "Run sudo aeat setup again, or remove it with sudo aeat uninstall.",
	Systemd:          "systemd %d",
	SystemdOld:       "systemd %d: the broker needs %d or newer",
	SystemdUnknown:   "The systemd version is unknown: %v",
	SystemdFix:       "Update the system: the broker needs systemd-creds and LoadCredentialEncrypted=.",
	TPMWorks:         "The TPM2 works",
	TPMMissing:       "No TPM2 answers",
	TPMFix:           "Turn on the TPM in the firmware (fTPM or PTT), then run sudo aeat setup again to seal the certificate with it.",
	TPMCheck:         "TPM2",
	KeyInTPM:         "Key in the TPM, not exportable",
	KeyExportable:    "Key encrypted with the TPM, exportable by root",
	KeyExportWhy:     "Root on this machine can decrypt the key and copy it elsewhere. Inside the TPM, root can still use it here but cannot take it.",
	KeyMoveFix:       "sudo aeat setup --tpm-key",
	KeyHostOnly:      "Key encrypted with the host key only, exportable by root",
	KeyHostWhy:       "The host key is on the same disk: a copy of the disk decrypts the key on any machine.",
	KeySealUnknown:   "Key encrypted as a systemd credential, exportable by root; this install did not record whether the TPM seals it",
	KeyHereInside:    "Here the key is inside the TPM: root can use it but cannot take it.",
	KeyHereExport:    "Here the key is encrypted with the TPM: root can decrypt it and take it. sudo aeat setup --tpm-key moves it inside, when the TPM can hold it.",
	KeyHereHost:      "Here the key is encrypted with the host key only, and that key is on the same disk: root can decrypt the key and take it, and so can anyone with a copy of the disk.",
	KeyHereUnknown:   "Here the key is an encrypted systemd credential: root can decrypt it and take it. This install did not record whether the TPM seals it or the host key alone; sudo aeat setup --cert FILE records it.",
	HerePermanent:    "Here the authorization is permanent: the broker holds the TPM auth value of the key, and every caller allowed uses the certificate without a password.",
	HereEachUse:      "Here each use asks for a password. A program that runs under another account cannot use the certificate. A program that runs under your own account can capture the password when you type it, and use it afterwards. The broker counts wrong passwords per caller, applies a growing backoff, and stops before the TPM reaches hardware lockout.",
	ApprovalNoTimer:  "Password on each use: aeat notifications check cannot run from a timer",
	NoTimerWhy:       "Each use asks for the password in a terminal, so a timer, a script or any program on its own gets approval_required. To check from a timer: sudo aeat setup --approval agent.",
	LockoutCheck:     "TPM lockout",
	LockoutUnknown:   "Could not read the TPM lockout state: %v",
	LockoutTries:     "The TPM accepts passwords: %d wrong of %d before it locks",
	LockedOut:        "The TPM is locked after too many wrong passwords.",
	LockoutWait:      "It accepts one try again in at most %d min.",
	LockedOutWhy:     "Until then no password works, the right one included, and nothing reaches the AEAT.",
	DiskEncrypted:    "The root disk is encrypted",
	DiskPlain:        "The root disk is not encrypted",
	DiskUnknown:      "Disk encryption is unknown: %s",
	DiskFix:          "Encrypt the disk (LUKS) the next time you install the system, and keep the machine where others cannot reach it.",
	BinaryOK:         "Only root can change %s",
	BinaryMissing:    "%s is not there",
	BinaryOwner:      "%s does not belong to root",
	BinaryWritable:   "The group or other users can write to %s",
	BinaryNotFile:    "%s is not a normal file",
	BinaryUnknown:    "Cannot check who can change the aeat binary: %v",
	BinaryWhy:        "The broker runs this program with the certificate. Whoever can change it, or a folder on the way to it, gets the certificate.",
	BinaryFixFile:    "Install aeat again with the install command of the README: it installs as root. Then run sudo aeat setup --update",
	BinaryFixDir:     "Run sudo chown root:root %s && sudo chmod go-w %s. Then install aeat again with the install command of the README and run sudo aeat setup --update",
	UnitsOK:          "The systemd units are those of this version of aeat",
	UnitsOutdated:    "The systemd units are not those of this version of aeat: %s",
	UnitsUnknown:     "Cannot read the systemd units of aeat: %v",
	UnitsWhy:         "The units hold the sandbox of the broker. Units of an older version keep the sandbox of that version.",
	UnitsFix:         "Run sudo aeat setup --update: it writes the units and the binary of this version and restarts the broker.",
	DropInsOK:        "No drop-in file changes the systemd units of aeat",
	DropInsFound:     "Drop-in files change the systemd units of aeat: %s",
	DropInsUnknown:   "Cannot read the drop-in folders of the systemd units of aeat: %v",
	DropInsWhy:       "systemd adds these files to the units, and aeat did not write them. They can change the sandbox of the broker and who can connect to it.",
	DropInsFix:       "Read what they change with systemctl cat aeat-broker.socket aeat-broker-admin.socket aeat-broker.service. Delete the files that you do not need. Then run sudo systemctl daemon-reload and sudo systemctl restart aeat-broker.socket aeat-broker-admin.socket aeat-broker.service",
	BrokerAnswers:    "The broker answers: version %s · %s",
	BrokerNotCaller:  "The broker answers; this user is not one of its callers",
	SessionGroup:     "Your session does not have the group %s yet",
	SessionGroupWhy:  "It was already open when its user joined the group, so it cannot call the broker.",
	SessionGroupFix:  "Log out and log in again.",
	SessionGroupMac:  "Open a new Terminal window or tab.",
	BrokerDown:       "The broker does not answer: %s",
	BrokerStops:      "its LaunchDaemon is installed, but the broker stops as soon as it starts",
	BrokerNoSocket:   "there is no socket at %s",
	BrokerSilent:     "it gave no answer",
	BrokerWhy:        "aeat-cli reaches the certificate only through the broker: while it does not answer, no verb works.",
	BrokerFix:        "Look at systemctl status aeat-broker.socket aeat-broker.service and journalctl -u aeat-broker.service.",
	BrokerFixRemote:  "Check the network to the broker device, then run sudo aeat doctor there.",
	CertValid:        "The certificate is valid until %s (%s)",
	CertSoon:         "The certificate expires on %s (%s)",
	CertExpired:      "The certificate expired on %s",
	CertWhy:          "The AEAT refuses an expired certificate: no verb works with it.",
	CertFix:          "Get a new certificate from the FNMT, then replace it: sudo aeat setup --cert FILE",
	CertCheck:        "The certificate",
	ComparecerOff:    "comparecer off: no caller can open a notification",
	ComparecerOn:     "comparecer on: any caller can open a notification, a legal act",
	ComparecerWhy:    "An opened notification counts as served (Ley 39/2015, article 43) and its deadlines start. If one is opened by mistake, by you or by a program, it cannot be undone.",
	ComparecerFix:    "sudo aeat config set notifications.comparecer off",
	ComparecerRemote: "On the broker device: sudo aeat config set notifications.comparecer off",
	ComparecerCheck:  "comparecer",
	CertificatesOff:  "certificate requests off: no caller can request an AEAT certificate",
	CertificatesOn:   "certificate requests on: any caller can request AEAT certificates in your name, up to 10 a day",
	PreproductionWhy: "This broker talks to the AEAT test environment: its notifications are tests, and your real ones are not here.",
	PreproductionFix: "For real use: sudo aeat uninstall, then sudo aeat setup",
	TraceOn:          "SOAP trace on: %s",
	TraceWhy:         "The broker keeps each call to the AEAT, with your full NIF and the data of your notifications (not the PDFs).",
	TraceFix:         "Export it if you need it (sudo aeat trace export), then: sudo aeat config set trace off",
	CallersSome:      "Only these users of this machine can call: %s",
	CallersNobody:    "No user of this machine can call",
	CallersAll:       "Every user of this machine can call (lever 1 off)",
	CallersFix:       "Create a user only to use aeat-cli, then run sudo aeat setup and change who can call.",
	RootNone:         "No caller has the common ways to root checked here",
	RootNoSudo:       " (sudo rules not checked; they need root: sudo aeat doctor)",
	RootExposed:      "%s can become root without a password: %s",
	RootExposedFix:   "Close that access of %s, or take the user out of the callers: sudo aeat callers remove USER. More: aeat security --root",
	RootSudoPassword: "%s can use sudo with a password",
	RootSudoWhy:      "A program running as that user can alter the shell configuration and capture the sudo password when you type it. This checks common ways to root, not every possible path.",
	RootSudoFix:      "Use aeat-cli from a separate user without sudo, or run the broker on another device. More: aeat security --root",
	RootIdle:         "In the group docker, but the Docker daemon of root does not answer: %s",
	RootIdleFix:      "Keep the Docker daemon of root off, or take the user out of the group docker. More: aeat security --root",
	RootUnknown:      "The sudo rules of %s are unknown: %v",
	WayGroup:         "group %s",
	WayDocker:        "group docker, and the Docker daemon answers",
	WaySudo:          "sudo without a password",
	SSHServer:        "An SSH server runs on this device",
	SSHServerNone:    "No SSH server runs on this device",
	SSHServerFix:     "Make sure no machine where you use aeat-cli can log in here: no key of such a machine, and no password login from it.",
	SSHKeys:          "These users accept SSH keys: %s",
	SSHKeysNone:      "No SSH key lets anyone log in as root or as an administrator",
	SSHKeysFix:       "Remove from their ~/.ssh/authorized_keys every key of a machine where you use aeat-cli. A program that can log in here can use the key outside the verbs.",
	SSHKeysCheck:     "SSH keys of root and of administrators",
	TailscaleSSH:     "Tailscale SSH is on",
	TailscaleSSHFix:  "Turn it off (sudo tailscale set --ssh=false), or let the Tailscale ACL allow it only from machines where you do not use aeat-cli.",
	TailscaleSSHNone: "Tailscale SSH is off",

	KeychainTitle:       "What the keychain does here",
	Keychain:            "On macOS aeat imports the private key into a keychain file of its own, in /var/db/aeat, that only the hidden user _aeat of the broker can open. The access list of the key names the aeat binary by its hash: it lets aeat use the key without a prompt from macOS. It is not a barrier: root and _aeat can change the list. aeat update has the installed binary add the new one to that list before the new one runs.",
	KeychainLimitsTitle: "What the keychain does not do here",
	KeychainLimits:      "In permanent mode the keychain password sits beside the keychain in /var/db/aeat, so root or a copy of /var/db/aeat can take the key (equivalent to Linux --no-tpm). The macOS LaunchDaemon has no sandbox, while the Linux systemd unit has a hardening list. With a password at each use nothing limits offline guesses on a copied keychain file, so on macOS that password has at least 16 characters.",
	MacAgent:            "The broker runs as the hidden user _aeat, started by launchd, without a sandbox (the Linux systemd unit has a hardening list). Another user cannot open its keychain, cannot read the password of the keychain and cannot attach a debugger to the broker. Whoever uses aeat-cli reaches the certificate only through the verbs.",
	MacRootWhy:          "Root can sign with the key and take it from /var/db/aeat (in permanent mode the keychain password sits beside the keychain). An account that can become root can do the same, and so can any program that runs as that user.",
	MacRootAdmin:        "On macOS the members of the group admin can use sudo with their own password, and a program that runs as that user can capture a password typed in that account. Docker Desktop runs containers in a virtual machine: there the group docker is not root of the Mac.",
	MacRootFix:          "To close it: use aeat-cli from a standard user, not an administrator, with no sudo rule. Administer the Mac from another account.",
	MacRiskRoot:         "Root on the Mac of the broker: it can sign with the key and decrypt the keychain file (in permanent mode its password is stored beside it in /var/db/aeat, equivalent to Linux --no-tpm). Lever 2 keeps it away from the machine where you use aeat-cli.",
	MacRiskPassword:     "An administrator password: whoever knows it becomes root and can take the key. If the account that uses aeat-cli uses sudo with a password, a program that runs as that user can capture that password. Administer the Mac from another account.",
	MacRiskDisk:         "With permanent authorization, a copy of /var/db/aeat (a Mac without FileVault, a backup or a snapshot) is a copy of the key. With a password on each use, it is as safe as that password.",
	MacRiskLost:         "A lost keychain: a new Mac, or /var/db/aeat deleted. The master copy of the .p12 outside the Mac is the only way back.",

	MacLinuxOnly:          "systemd checks: Linux only; on macOS the key is in a keychain",
	DaemonRunning:         "The LaunchDaemon %s is running",
	DaemonStops:           "The LaunchDaemon %s is installed, but the broker keeps stopping",
	DaemonDown:            "The LaunchDaemon %s is not running: %s",
	DaemonWhy:             "Without it no caller can use the certificate.",
	DaemonFix:             "sudo launchctl bootstrap system %s, or sudo aeat setup --update",
	DaemonOutdated:        "The LaunchDaemon %s runs, but its file is not the one of this version",
	DaemonOutdatedWhy:     "The file of an older version can start the broker with the settings of that version.",
	MacBrokerFix:          "Look at sudo launchctl print system/%s and the log %s.",
	MacRiskMove:           "A program that becomes root on this Mac can sign with the key and take it from /var/db/aeat.",
	ServiceUserOK:         "The user %s of the broker exists",
	ServiceUserMissing:    "The user %s of the broker does not exist",
	ServiceUserWhy:        "The broker runs as that user, the only one that can open the keychain.",
	ServiceUserFix:        "sudo aeat setup --cert FILE",
	ServiceUserWrong:      "The user %s of the broker is not as setup makes it: %v",
	ServiceUserWrongWhy:   "The broker runs as that user, the only one that can open the keychain: a login shell or another group opens it to more people.",
	KeyInKeychain:         "Key kept in the keychain of aeat (root or a copy of /var/db/aeat can take it in permanent mode)",
	MacOffline:            "Nothing limits offline guesses of the password at each use",
	MacOfflineWhy:         "Root with the keychain file could try passwords offline: that is why it has at least 16 characters.",
	MacHerePermanent:      "Here the authorization is permanent: the broker opens its keychain alone, and every caller allowed uses the certificate without a password.",
	MacHereEachUse:        "Here each use asks for a password. A program that runs under another account cannot use the certificate. A program that runs under your own account can capture the password when you type it, and use it afterwards. The keychain opens only with that password.",
	FileVaultOn:           "FileVault is on",
	FileVaultOff:          "FileVault is off",
	FileVaultUnknown:      "FileVault: unknown (%v)",
	FileVaultWhy:          "The key at rest is then only as safe as the disk.",
	FileVaultFix:          "Turn on FileVault: System Settings > Privacy & Security > FileVault.",
	SIPOn:                 "System Integrity Protection is on",
	SIPOff:                "System Integrity Protection is off",
	SIPUnknown:            "System Integrity Protection: unknown (%s)",
	SIPWhy:                "Without it root can change macOS itself, its keychain services included.",
	SIPFix:                "Turn it on from macOS Recovery: csrutil enable.",
	FilesOK:               "Only %s can open %s",
	FilesOpen:             "%s can be opened by other users (mode %o)",
	FilesOwner:            "%s does not belong to %s",
	FilesUnknown:          "The state files: unknown (%v)",
	FilesWhy:              "The keychain and its password are there: only the user of the broker may read them.",
	FilesFix:              "sudo chown -h %s %s && sudo chmod 700 %s",
	FilesCheck:            "the state files",
	KeychainAuthorized:    "The keychain lets %s use the key",
	KeychainNotAuthorized: "This binary is not authorized in the keychain",
	KeychainUnknown:       "The keychain: unknown (%v)",
	KeychainWrongPassword: "The broker cannot open its keychain: the password kept on this Mac does not open it",
	KeychainWhy:           "The broker cannot sign: no caller can use the certificate.",
	KeychainCheck:         "the keychain",
	KeychainEachUse:       "The keychain: not checked; it needs the password at each use",
	RootAdmin:             "%s can use sudo with its password (group %s)",
	RootAdminFix:          "Use aeat-cli from a standard user, not an administrator.",
}

var securityES = Security{
	Title: "Cómo protege aeat tu certificado",
	Intro: "Cada afirmación tiene una referencia. Partes: aeat security --palancas (el modelo de seguridad) y aeat security --root (root y el grupo docker).",

	TPMTitle:          "Qué es un TPM",
	TPM:               "Un TPM es un chip de seguridad, o una función protegida del procesador, que guarda claves dentro para que no se puedan leer de vuelta. Muchas máquinas ya lo usan para desbloquear el disco al arrancar.",
	TPMHereTitle:      "Qué hace el TPM aquí",
	TPMHere:           "Si el TPM puede guardarla, aeat importa una copia de la clave privada en el TPM: esa copia firma ahí y no se puede leer de vuelta, ni siquiera por root. Tu archivo .p12 sigue siendo una copia completa: guárdalo fuera de línea. Si no, aeat guarda el certificado como una credencial de systemd, cifrada con el TPM y con una clave de la máquina que solo root puede leer. En los dos casos la copia del broker solo sirve en esta máquina: un disco robado, una copia del archivo o una copia de seguridad no sirven en otro hardware. Una máquina configurada con --no-tpm no tiene TPM: ahí solo una clave de la máquina cifra la credencial, y esa clave está en el mismo disco. Con la clave en el TPM, la conexión con la AEAT usa TLS 1.2 porque el TPM solo firma con RSA PKCS#1 v1.5. En TLS 1.2 el certificado de cliente (nombre y NIF) viaja en claro por la red durante el saludo.",
	TPMLimitsTitle:    "Qué no hace el TPM aquí",
	TPMLimits:         "No detiene a root en la máquina en marcha: root puede usar la clave aquí, a través del TPM, mientras la máquina funciona. Con la clave dentro del TPM, root no puede llevársela; con la credencial cifrada, root puede descifrarla y copiarla. No limita lo que puede hacer el certificado: eso lo hace el broker, con sus verbos fijos y su política.",
	AgentTitle:        "Por qué quien use aeat-cli no puede leer la clave",
	Agent:             "El broker se ejecuta con un usuario propio, que systemd crea solo para este servicio. systemd descifra la credencial solo para ese servicio y se la da en memoria que no va a swap. El kernel no deja que otro usuario lea la memoria del broker ni le conecte un depurador. Quien use aeat-cli solo llega al certificado a través de los verbos.",
	RootTitle:         "Por qué la cuenta que usa aeat-cli no debe poder ser root",
	RootWhy:           "Root puede firmar con la clave y leer la memoria del broker; si la clave está cifrada como credencial en vez de en el TPM, también puede descifrarla y llevársela. Una cuenta que puede ser root sin contraseña puede hacer lo mismo, y también cualquier programa que corra como ese usuario.",
	RootDocker:        "El caso habitual es el grupo docker: un miembro puede arrancar un contenedor que monta el disco de la máquina, así que el grupo equivale a root. Lo mismo vale para los grupos lxd, incus, incus-admin, libvirt y disk, y para sudo sin contraseña. Un miembro de docker está a salvo mientras el demonio Docker de root esté apagado; Docker sin root (rootless) es seguro.",
	RootFix:           "Para cerrarlo: saca la cuenta de esos grupos, deja apagado el demonio Docker de root y usa Docker sin root, y no le des sudo sin contraseña. Administra la máquina desde otra cuenta: un programa que corra como ese usuario puede capturar una contraseña de sudo escrita en su cuenta.",
	ComparecerTitle:   "Qué significa comparecer",
	Comparecer:        "Comparecer es abrir una notificación. Por ley (Ley 39/2015, artículo 43) la notificación queda entonces practicada y empiezan sus plazos; si nadie la abre en 10 días, se entiende rechazada. aeat no deja que ningún caller abra una salvo que lo permitas: sudo aeat config set notifications.comparecer on.",
	ComparecerState:   "Aquí comparecer está %s.",
	CertificatesTitle: "Petición de certificados",
	Certificates:      "aeat puede pedir a la AEAT certificados tributarios en tu nombre, como el de estar al corriente de tus obligaciones tributarias. Un certificado no tiene efecto tributario y es gratis, pero su PDF muestra tu situación tributaria a quien lo pida, y lleva un código seguro de verificación (CSV) con el que cualquiera puede obtener el mismo PDF de la AEAT. La petición está desactivada salvo que la actives con sudo aeat config set certificates.request on, y el broker hace como mucho 10 al día, entre todos los callers. Recoger un certificado pedido antes siempre está permitido.",
	CertificatesState: "Aquí la petición de certificados está %s.",
	RisksTitle:        "Qué sigue en riesgo",
	RiskRoot:          "Root en la máquina del broker: puede firmar con la clave mientras sea root allí y leer la memoria del broker; puede descifrar una clave guardada como credencial cifrada. Un root que copió el fichero de la clave del TPM y su valor de autorización puede seguir usándolos en este TPM aunque cambie la autorización: solo un certificado nuevo lo termina. La palanca 2 lo aleja de la máquina donde usas aeat-cli.",
	RiskPassword:      "Una contraseña de administrador: quien la sepa puede descifrar la credencial. Si la cuenta que usa aeat-cli usa sudo con contraseña, un programa que corra como ese usuario puede capturar esa contraseña. Administra la máquina desde otra cuenta.",
	RiskRemember:      "Una contraseña recordada: con contraseña en cada uso, --remember la guarda en la memoria del broker hasta una hora, y root puede leerla ahí. Sin --remember el broker la olvida tras cada uso. aeat lock la olvida en el acto.",
	RiskDisk:          "El acceso físico a una máquina sin el disco cifrado: la credencial no está ligada al estado de arranque, así que otro sistema arrancado en la misma máquina puede descifrarla.",
	RiskVerbs:         "Los verbos: un caller puede usar todos los verbos que le da la política, también cuando lo guían instrucciones ocultas en lo que lee. Sin la palanca 1, todo proceso de un usuario autorizado es un caller.",
	RiskContent:       "El contenido: un caller puede leer lo que descarga. Para eso sirve la herramienta.",
	RiskBugs:          "Un fallo del broker al que llegue un caller, y fallos del kernel que den root a un usuario local.",
	RiskSetup:         "El momento de la instalación: el archivo .p12 está en la máquina, protegido solo por su contraseña.",
	RiskLost:          "Una credencial perdida: un sistema nuevo, una placa base nueva o un TPM borrado impiden descifrarla. La copia maestra del .p12 fuera de la máquina es la única vuelta atrás.",
	LeversTitle:       "El modelo de seguridad: una base y dos palancas",
	LeversBase:        "Base, siempre presente: el broker guarda la clave, ofrece solo verbos fijos y aplica una política. comparecer está denegado por defecto.",
	Lever1:            "Palanca 1, aislar a quien use aeat-cli: tiene un usuario propio, en una máquina virtual o en otro dispositivo, y el broker solo acepta a los callers de su lista. Impide que otros programas, también otros procesos de tu usuario, usen los verbos.",
	Lever2:            "Palanca 2, mover el broker: el broker se ejecuta en un dispositivo aparte que la máquina donde usas aeat-cli no puede administrar, al que se llega por la red. Un programa que llega a root en esa máquina solo consigue los verbos, nunca la clave.",
	LeversTogether:    "Una escalada a root en la máquina donde usas aeat-cli también rompe la palanca 1: root puede usar la credencial del usuario aislado. Con la palanca 2, eso es todo lo que consigue root: los verbos, nunca la clave y nunca un cambio de la política.",
	Lever1How:         "Para añadir la palanca 1: crea un usuario solo para usar aeat-cli y ejecuta sudo aeat setup eligiendo solo ese usuario.",
	Lever2How:         "Para añadir la palanca 2: ejecuta sudo aeat setup --dedicated en un dispositivo donde no uses aeat-cli y después aeat connect en la máquina donde usarás aeat-cli.",

	ThisInstallation: "Esta instalación: %s · %s",
	RoleNone:         "aeat no está instalado en esta máquina",
	RoleHere:         "el broker se ejecuta en esta máquina, junto a quien usa aeat-cli",
	RoleDevice:       "dispositivo dedicado del broker",
	RoleAgent:        "esta máquina usa el broker de %s",
	Lever1On:         "palanca 1 activada (%s)",
	Lever1Off:        "palanca 1 desactivada (todos los usuarios de esta máquina)",
	Lever1Unknown:    "la palanca 1 depende del usuario que use aeat-cli en cada máquina",
	Lever2On:         "palanca 2 activada",
	Lever2Off:        "palanca 2 desactivada",
	On:               "activado",
	Off:              "desactivado",

	DoctorLevers:     "Palancas: %s",
	AllGood:          "Todo en orden",
	DetailHidden:     " (--verbose muestra el error)",
	OpenRisks:        "Riesgos abiertos",
	RiskIsolate:      "Cualquier proceso de cualquier usuario de esta máquina puede usar los verbos.",
	RiskMove:         "Un programa que llegue a root en esta máquina puede llevarse la clave.",
	RiskMoveTPM:      "Un programa que llegue a root en esta máquina puede usar la clave mientras sea root aquí, pero no sacarla del TPM.",
	RiskAgentRoot:    "Un programa que llegue a root en esta máquina puede usar los verbos como cualquier caller de esta máquina, pero no puede llevarse la clave.",
	RiskComparecer:   "Un caller puede abrir notificaciones: cada apertura es un acto legal.",
	NeedsRoot:        "%s: sin comprobar; necesita root (sudo aeat doctor)",
	Unchecked:        "%s: sin comprobar",
	NotSetUp:         "aeat no está instalado en esta máquina",
	NotSetUpFix:      "Instálalo: sudo aeat setup --cert ARCHIVO. En una máquina que usa un broker que está en otra: aeat connect BROKER",
	SettingsBroken:   "No se puede leer la configuración del broker: %v",
	SettingsFix:      "Ejecuta de nuevo sudo aeat setup, o quítalo con sudo aeat uninstall.",
	Systemd:          "systemd %d",
	SystemdOld:       "systemd %d: el broker necesita la %d o posterior",
	SystemdUnknown:   "No se conoce la versión de systemd: %v",
	SystemdFix:       "Actualiza el sistema: el broker necesita systemd-creds y LoadCredentialEncrypted=.",
	TPMWorks:         "El TPM2 funciona",
	TPMMissing:       "No responde ningún TPM2",
	TPMFix:           "Activa el TPM en el firmware (fTPM o PTT) y ejecuta de nuevo sudo aeat setup para sellar el certificado con él.",
	TPMCheck:         "TPM2",
	KeyInTPM:         "Clave en el TPM, no exportable",
	KeyExportable:    "Clave cifrada con el TPM, exportable por root",
	KeyExportWhy:     "Root en esta máquina puede descifrar la clave y copiarla a otro sitio. Dentro del TPM, root aún puede usarla aquí, pero no llevársela.",
	KeyMoveFix:       "sudo aeat setup --tpm-key",
	KeyHostOnly:      "Clave cifrada solo con una clave de la máquina, exportable por root",
	KeyHostWhy:       "La clave de la máquina está en el mismo disco: una copia del disco descifra la clave en cualquier máquina.",
	KeySealUnknown:   "Clave cifrada como credencial de systemd, exportable por root; esta instalación no guardó si la sella el TPM",
	KeyHereInside:    "Aquí la clave está dentro del TPM: root puede usarla, pero no llevársela.",
	KeyHereExport:    "Aquí la clave está cifrada con el TPM: root puede descifrarla y llevársela. sudo aeat setup --tpm-key la mete dentro, si el TPM puede guardarla.",
	KeyHereHost:      "Aquí la clave está cifrada solo con una clave de la máquina, y esa clave está en el mismo disco: root puede descifrar la clave y llevársela, y también cualquiera con una copia del disco.",
	KeyHereUnknown:   "Aquí la clave es una credencial cifrada de systemd: root puede descifrarla y llevársela. Esta instalación no guardó si la sella el TPM o solo una clave de la máquina; sudo aeat setup --cert FICHERO lo guarda.",
	HerePermanent:    "Aquí la autorización es permanente: el broker guarda el valor de autorización del TPM para la clave, y cada usuario permitido usa el certificado sin contraseña.",
	HereEachUse:      "Aquí cada uso pide una contraseña. Un programa que corra con otra cuenta no puede usar el certificado. Un programa que corra con tu propia cuenta puede capturar la contraseña cuando la teclees y usarla después. El broker cuenta las contraseñas incorrectas por caller, aplica esperas crecientes y para antes del bloqueo del TPM.",
	ApprovalNoTimer:  "Contraseña en cada uso: aeat notifications check no puede ir en un temporizador",
	NoTimerWhy:       "Cada uso pide la contraseña en un terminal, así que un temporizador, un script u otro programa solo recibe approval_required. Para comprobar desde un temporizador: sudo aeat setup --approval agent.",
	LockoutCheck:     "Bloqueo del TPM",
	LockoutUnknown:   "No se ha podido leer el estado de bloqueo del TPM: %v",
	LockoutTries:     "El TPM acepta contraseñas: %d incorrectas de %d antes de bloquearse",
	LockedOut:        "El TPM está bloqueado tras demasiadas contraseñas incorrectas.",
	LockoutWait:      "Acepta otro intento dentro de %d min como mucho.",
	LockedOutWhy:     "Hasta entonces no vale ninguna contraseña, tampoco la buena, y nada llega a la AEAT.",
	DiskEncrypted:    "El disco raíz está cifrado",
	DiskPlain:        "El disco raíz no está cifrado",
	DiskUnknown:      "No se sabe si el disco está cifrado: %s",
	DiskFix:          "Cifra el disco (LUKS) la próxima vez que instales el sistema, y deja la máquina donde otros no lleguen.",
	BinaryOK:         "Solo root puede cambiar %s",
	BinaryMissing:    "%s no está",
	BinaryOwner:      "%s no es de root",
	BinaryWritable:   "El grupo u otros usuarios pueden escribir en %s",
	BinaryNotFile:    "%s no es un fichero normal",
	BinaryUnknown:    "No se puede comprobar quién puede cambiar el binario de aeat: %v",
	BinaryWhy:        "El broker ejecuta este programa con el certificado. Quien pueda cambiarlo, o cambiar una carpeta del camino, se lleva el certificado.",
	BinaryFixFile:    "Instala aeat de nuevo con el comando de instalación del README: instala como root. Después ejecuta sudo aeat setup --update",
	BinaryFixDir:     "Ejecuta sudo chown root:root %s && sudo chmod go-w %s. Después instala aeat de nuevo con el comando de instalación del README y ejecuta sudo aeat setup --update",
	UnitsOK:          "Las unidades de systemd son las de esta versión de aeat",
	UnitsOutdated:    "Las unidades de systemd no son las de esta versión de aeat: %s",
	UnitsUnknown:     "No se pueden leer las unidades de systemd de aeat: %v",
	UnitsWhy:         "Las unidades llevan el aislamiento del broker. Las de una versión anterior conservan el aislamiento de esa versión.",
	UnitsFix:         "Ejecuta sudo aeat setup --update: escribe las unidades y el binario de esta versión y reinicia el broker.",
	DropInsOK:        "Ningún fichero drop-in cambia las unidades de systemd de aeat",
	DropInsFound:     "Hay ficheros drop-in que cambian las unidades de systemd de aeat: %s",
	DropInsUnknown:   "No se pueden leer las carpetas drop-in de las unidades de systemd de aeat: %v",
	DropInsWhy:       "systemd añade estos ficheros a las unidades, y aeat no los escribió. Pueden cambiar el aislamiento del broker y quién puede conectarse a él.",
	DropInsFix:       "Mira qué cambian con systemctl cat aeat-broker.socket aeat-broker-admin.socket aeat-broker.service. Borra los ficheros que no necesites. Después ejecuta sudo systemctl daemon-reload y sudo systemctl restart aeat-broker.socket aeat-broker-admin.socket aeat-broker.service",
	BrokerAnswers:    "El broker responde: versión %s · %s",
	BrokerNotCaller:  "El broker responde; este usuario no es uno de sus callers",
	SessionGroup:     "Tu sesión aún no tiene el grupo %s",
	SessionGroupWhy:  "Ya estaba abierta cuando su usuario entró en el grupo, así que no puede llamar al broker.",
	SessionGroupFix:  "Cierra sesión y vuelve a entrar.",
	SessionGroupMac:  "Abre una ventana o pestaña nueva de Terminal.",
	BrokerDown:       "El broker no responde: %s",
	BrokerStops:      "su LaunchDaemon está instalado, pero el broker se para nada más arrancar",
	BrokerNoSocket:   "no hay socket en %s",
	BrokerSilent:     "no ha contestado",
	BrokerWhy:        "aeat-cli solo llega al certificado a través del broker: mientras no responda, ningún verbo funciona.",
	BrokerFix:        "Mira systemctl status aeat-broker.socket aeat-broker.service y journalctl -u aeat-broker.service.",
	BrokerFixRemote:  "Comprueba la red hasta el dispositivo broker y ejecuta allí sudo aeat doctor.",
	CertValid:        "El certificado es válido hasta el %s (%s)",
	CertSoon:         "El certificado caduca el %s (%s)",
	CertExpired:      "El certificado caducó el %s",
	CertWhy:          "La AEAT rechaza un certificado caducado: ningún verbo funciona con él.",
	CertFix:          "Pide un certificado nuevo a la FNMT y reemplázalo: sudo aeat setup --cert ARCHIVO",
	CertCheck:        "El certificado",
	ComparecerOff:    "comparecer desactivado: ningún caller puede abrir una notificación",
	ComparecerOn:     "comparecer activado: cualquier caller puede abrir una notificación, un acto legal",
	ComparecerWhy:    "Una notificación abierta queda practicada (Ley 39/2015, artículo 43) y empiezan sus plazos. Si tú o un programa abrís una por error, no se puede deshacer.",
	ComparecerFix:    "sudo aeat config set notifications.comparecer off",
	ComparecerRemote: "En el dispositivo broker: sudo aeat config set notifications.comparecer off",
	ComparecerCheck:  "Comparecer",
	CertificatesOff:  "petición de certificados desactivada: ningún caller puede pedir un certificado de la AEAT",
	CertificatesOn:   "petición de certificados activada: cualquier caller puede pedir certificados de la AEAT en tu nombre, hasta 10 al día",
	PreproductionWhy: "Este broker habla con el entorno de pruebas de la AEAT: sus notificaciones son de prueba y las reales no están aquí.",
	PreproductionFix: "Para el uso real: sudo aeat uninstall y después sudo aeat setup",
	TraceOn:          "Traza SOAP activada: %s",
	TraceWhy:         "El broker guarda cada llamada a la AEAT, con tu NIF completo y los datos de tus notificaciones (no los PDF).",
	TraceFix:         "Expórtala si la necesitas (sudo aeat trace export) y después: sudo aeat config set trace off",
	CallersSome:      "Solo estos usuarios de esta máquina pueden llamar: %s",
	CallersNobody:    "Ningún usuario de esta máquina puede llamar",
	CallersAll:       "Todos los usuarios de esta máquina pueden llamar (palanca 1 desactivada)",
	CallersFix:       "Crea un usuario solo para usar aeat-cli, ejecuta sudo aeat setup y cambia quién puede llamar.",
	RootNone:         "Ningún caller tiene las vías habituales a root comprobadas aquí",
	RootNoSudo:       " (reglas de sudo sin comprobar; necesitan root: sudo aeat doctor)",
	RootExposed:      "%s puede ser root sin contraseña: %s",
	RootExposedFix:   "Cierra ese acceso de %s, o saca al usuario de los callers: sudo aeat callers remove USUARIO. Más: aeat security --root",
	RootSudoPassword: "%s puede usar sudo con contraseña",
	RootSudoWhy:      "Un programa que corra como ese usuario puede cambiar la configuración del shell y capturar la contraseña de sudo cuando la teclees. Esto comprueba vías habituales a root, no todas las posibles.",
	RootSudoFix:      "Usa aeat-cli desde otro usuario sin sudo, o ejecuta el broker en otro dispositivo. Más: aeat security --root",
	RootIdle:         "En el grupo docker, pero el demonio Docker de root no responde: %s",
	RootIdleFix:      "Deja apagado el demonio Docker de root, o saca al usuario del grupo docker. Más: aeat security --root",
	RootUnknown:      "No se conocen las reglas de sudo de %s: %v",
	WayGroup:         "grupo %s",
	WayDocker:        "grupo docker, y el demonio Docker responde",
	WaySudo:          "sudo sin contraseña",
	SSHServer:        "Un servidor SSH se ejecuta en este dispositivo",
	SSHServerNone:    "Ningún servidor SSH se ejecuta en este dispositivo",
	SSHServerFix:     "Asegúrate de que ninguna máquina donde uses aeat-cli puede entrar aquí: ninguna clave de esas máquinas y ningún acceso con contraseña desde ellas.",
	SSHKeys:          "Estos usuarios aceptan claves SSH: %s",
	SSHKeysNone:      "Ninguna clave SSH deja entrar como root ni como administrador",
	SSHKeysFix:       "Quita de su ~/.ssh/authorized_keys toda clave de una máquina donde uses aeat-cli. Un programa que pueda entrar aquí puede usar la clave fuera de los verbos.",
	SSHKeysCheck:     "Claves SSH de root y de los administradores",
	TailscaleSSH:     "Tailscale SSH está activado",
	TailscaleSSHFix:  "Desactívalo (sudo tailscale set --ssh=false), o deja que la ACL de Tailscale lo permita solo desde máquinas donde no uses aeat-cli.",
	TailscaleSSHNone: "Tailscale SSH está desactivado",

	KeychainTitle:       "Qué hace aquí el llavero",
	Keychain:            "En macOS aeat importa la clave privada a un archivo de llavero propio, en /var/db/aeat, que solo puede abrir _aeat, el usuario oculto del broker. La lista de acceso de la clave nombra el binario de aeat por su hash: deja que aeat use la clave sin que macOS pregunte. No es una barrera: root y _aeat pueden cambiar la lista. aeat update hace que el binario instalado añada el nuevo a esa lista antes de que el nuevo se ejecute.",
	KeychainLimitsTitle: "Qué no hace aquí el llavero",
	KeychainLimits:      "En modo permanente la contraseña del llavero está junto al llavero en /var/db/aeat, así que root o una copia de /var/db/aeat pueden llevarse la clave (equivale a --no-tpm en Linux). El LaunchDaemon de macOS no tiene sandbox, mientras que la unidad de systemd en Linux lleva una lista de endurecimiento. Con contraseña en cada uso nada limita los intentos fuera de línea sobre un archivo de llavero copiado, así que en macOS esa contraseña tiene al menos 16 caracteres.",
	MacAgent:            "El broker se ejecuta como _aeat, un usuario oculto, y lo arranca launchd sin sandbox (la unidad de systemd en Linux lleva una lista de endurecimiento). Otro usuario no puede abrir su llavero, ni leer la contraseña del llavero, ni conectar un depurador al broker. Quien use aeat-cli llega al certificado solo a través de los verbos.",
	MacRootWhy:          "Root puede firmar con la clave y llevársela de /var/db/aeat (en modo permanente la contraseña del llavero está junto al llavero). Una cuenta que puede hacerse root puede hacer lo mismo, y también cualquier programa que corra como ese usuario.",
	MacRootAdmin:        "En macOS los miembros del grupo admin pueden usar sudo con su propia contraseña, y un programa que corra como ese usuario puede capturar una contraseña tecleada en su cuenta. Docker Desktop ejecuta los contenedores en una máquina virtual: ahí el grupo docker no es root del Mac.",
	MacRootFix:          "Para cerrarlo: usa aeat-cli desde un usuario estándar, no administrador, sin reglas de sudo. Administra el Mac desde otra cuenta.",
	MacRiskRoot:         "Root en el Mac del broker: puede firmar con la clave y descifrar el archivo del llavero (en modo permanente su contraseña está guardada junto a él en /var/db/aeat, equivalente a --no-tpm en Linux). La palanca 2 lo aleja de la máquina donde usas aeat-cli.",
	MacRiskPassword:     "Una contraseña de administrador: quien la conoce se hace root y puede llevarse la clave. Si la cuenta que usa aeat-cli usa sudo con contraseña, un programa que corra como ese usuario puede capturar esa contraseña. Administra el Mac desde otra cuenta.",
	MacRiskDisk:         "Con autorización permanente, una copia de /var/db/aeat (un Mac sin FileVault, una copia de seguridad o una instantánea) es una copia de la clave. Con contraseña en cada uso, es tan segura como esa contraseña.",
	MacRiskLost:         "Un llavero perdido: un Mac nuevo, o /var/db/aeat borrado. La copia maestra del .p12 fuera del Mac es la única vuelta atrás.",

	MacLinuxOnly:          "Comprobaciones de systemd: solo en Linux; en macOS la clave está en un llavero",
	DaemonRunning:         "El LaunchDaemon %s está en marcha",
	DaemonStops:           "El LaunchDaemon %s está instalado, pero el broker se para una y otra vez",
	DaemonDown:            "El LaunchDaemon %s no está en marcha: %s",
	DaemonWhy:             "Sin él ningún caller puede usar el certificado.",
	DaemonFix:             "sudo launchctl bootstrap system %s, o sudo aeat setup --update",
	DaemonOutdated:        "El LaunchDaemon %s está en marcha, pero su archivo no es el de esta versión",
	DaemonOutdatedWhy:     "El archivo de una versión anterior puede arrancar el broker con los ajustes de esa versión.",
	MacBrokerFix:          "Mira sudo launchctl print system/%s y el registro %s.",
	MacRiskMove:           "Un programa que llegue a root en este Mac puede firmar con la clave y llevársela de /var/db/aeat.",
	ServiceUserOK:         "Existe %s, el usuario del broker",
	ServiceUserMissing:    "No existe %s, el usuario del broker",
	ServiceUserWhy:        "El broker se ejecuta como ese usuario, el único que puede abrir el llavero.",
	ServiceUserFix:        "sudo aeat setup --cert ARCHIVO",
	ServiceUserWrong:      "El usuario %s del broker no está como lo deja setup: %v",
	ServiceUserWrongWhy:   "El broker se ejecuta como ese usuario, el único que puede abrir el llavero: una shell de inicio de sesión u otro grupo lo abren a más personas.",
	KeyInKeychain:         "Clave guardada en el llavero de aeat (root o una copia de /var/db/aeat pueden llevársela en modo permanente)",
	MacOffline:            "Nada limita los intentos fuera de línea de la contraseña de cada uso",
	MacOfflineWhy:         "Root con el archivo del llavero podría probar contraseñas fuera de línea: por eso tiene al menos 16 caracteres.",
	MacHerePermanent:      "Aquí la autorización es permanente: el broker abre su llavero solo, y cada caller permitido usa el certificado sin contraseña.",
	MacHereEachUse:        "Aquí cada uso pide una contraseña. Un programa que corra con otra cuenta no puede usar el certificado. Un programa que corra con tu propia cuenta puede capturar la contraseña cuando la teclees y usarla después. El llavero solo se abre con esa contraseña.",
	FileVaultOn:           "FileVault está activado",
	FileVaultOff:          "FileVault está desactivado",
	FileVaultUnknown:      "FileVault: desconocido (%v)",
	FileVaultWhy:          "La clave en reposo está entonces tan segura como el disco.",
	FileVaultFix:          "Activa FileVault: Ajustes del Sistema > Privacidad y seguridad > FileVault.",
	SIPOn:                 "La protección de la integridad del sistema (SIP) está activada",
	SIPOff:                "La protección de la integridad del sistema (SIP) está desactivada",
	SIPUnknown:            "La protección de la integridad del sistema (SIP): desconocida (%s)",
	SIPWhy:                "Sin ella root puede cambiar el propio macOS, también sus servicios de llaveros.",
	SIPFix:                "Actívala desde la recuperación de macOS: csrutil enable.",
	FilesOK:               "Solo %s puede abrir %s",
	FilesOpen:             "Otros usuarios pueden abrir %s (modo %o)",
	FilesOwner:            "%s no es de %s",
	FilesUnknown:          "Los archivos de estado: desconocido (%v)",
	FilesWhy:              "Ahí están el llavero y su contraseña: solo el usuario del broker debe leerlos.",
	FilesFix:              "sudo chown -h %s %s && sudo chmod 700 %s",
	FilesCheck:            "los archivos de estado",
	KeychainAuthorized:    "El llavero deja usar la clave a %s",
	KeychainNotAuthorized: "Este binario no está autorizado en el llavero",
	KeychainUnknown:       "El llavero: desconocido (%v)",
	KeychainWrongPassword: "El broker no puede abrir su llavero: la contraseña guardada en este Mac no lo abre",
	KeychainWhy:           "El broker no puede firmar: ningún caller puede usar el certificado.",
	KeychainCheck:         "el llavero",
	KeychainEachUse:       "El llavero: sin comprobar; necesita la contraseña de cada uso",
	RootAdmin:             "%s puede usar sudo con su contraseña (grupo %s)",
	RootAdminFix:          "Usa aeat-cli desde un usuario estándar, no administrador.",
}

// Sec returns the security texts of the language; Spanish for an unknown
// one.
func (l Lang) Sec() *Security {
	if l == EN {
		return &securityEN
	}
	return &securityES
}

// Sections is the explanation of aeat security on Linux, in order.
func (l Lang) Sections() []Section { return l.SectionsFor("linux") }

// SectionsFor is the explanation of aeat security on the system goos, as
// runtime.GOOS names it: macOS has a keychain where Linux has the TPM.
func (l Lang) SectionsFor(goos string) []Section {
	s := l.Sec()
	if goos == osDarwin {
		return []Section{
			{SectionKeychain, s.KeychainTitle, []string{s.Keychain}, nil},
			{SectionKeychainLimits, s.KeychainLimitsTitle, []string{s.KeychainLimits}, nil},
			{SectionAgent, s.AgentTitle, []string{s.MacAgent}, nil},
			{SectionRoot, s.RootTitle, []string{s.MacRootWhy, s.MacRootAdmin, s.MacRootFix}, nil},
			{SectionComparecer, s.ComparecerTitle, []string{s.Comparecer}, []Link{linkLey39}},
			{SectionCertificates, s.CertificatesTitle, []string{s.Certificates}, nil},
			{SectionRisks, s.RisksTitle, []string{
				s.MacRiskRoot, s.MacRiskPassword, s.RiskRemember, s.MacRiskDisk, s.RiskVerbs, s.RiskContent, s.RiskBugs, s.RiskSetup, s.MacRiskLost,
			}, nil},
			{SectionLevers, s.LeversTitle, []string{s.LeversBase, s.Lever1, s.Lever2, s.LeversTogether}, nil},
		}
	}
	return []Section{
		{SectionTPM, s.TPMTitle, []string{s.TPM}, []Link{linkTCG, linkArchTPM, linkMSTPM}},
		{SectionTPMHere, s.TPMHereTitle, []string{s.TPMHere}, []Link{linkCreds, linkCredsMan}},
		{SectionTPMLimits, s.TPMLimitsTitle, []string{s.TPMLimits}, nil},
		{SectionAgent, s.AgentTitle, []string{s.Agent}, []Link{linkExec}},
		{SectionRoot, s.RootTitle, []string{s.RootWhy, s.RootDocker, s.RootFix}, []Link{linkDocker, linkRootless}},
		{SectionComparecer, s.ComparecerTitle, []string{s.Comparecer}, []Link{linkLey39}},
		{SectionCertificates, s.CertificatesTitle, []string{s.Certificates}, nil},
		{SectionRisks, s.RisksTitle, []string{
			s.RiskRoot, s.RiskPassword, s.RiskRemember, s.RiskDisk, s.RiskVerbs, s.RiskContent, s.RiskBugs, s.RiskSetup, s.RiskLost,
		}, nil},
		{SectionLevers, s.LeversTitle, []string{s.LeversBase, s.Lever1, s.Lever2, s.LeversTogether}, nil},
	}
}
