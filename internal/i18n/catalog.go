package i18n

// Text holds the messages of the CLI. The comment of a field names its
// format arguments. Marks: ✓ done, ✗ failed, ! warning.
type Text struct {
	// Refusals and errors: the first line, then what to do.
	NotCaller             string // user
	NotCallerHint         string // user
	NotCallerKey          string // short fingerprint, address
	NotCallerKeyHint      string // address
	SessionNeedsGroup     string // group
	SessionNeedsGroupHint string
	SessionNeedsGroupNext string // after the arrow
	SessionMacHint        string // macOS: a new window is a new session
	SessionMacNext        string
	BrokerDown            string
	BrokerDownHint        string
	BrokerDownRemote      string // address
	BrokerDownRemoteHint  string
	NotSetUp              string
	NotSetUpSetup         string
	NotSetUpConnect       string
	ConfigBroken          string // followed by the detail of the client
	Untrusted             string // followed by the detail of the client
	ComparecerOff         string
	ComparecerExplain     string
	ComparecerAdmin       string
	NotOpened             string
	NotOpenedHint         string // id
	NotOpenedOff          string
	AlreadyOpened         string
	AlreadyOpenedAEAT     string // AEAT code
	DownloadHint          string // id
	NotANotification      string // id
	NotFoundItem          string // id
	NotFound              string // followed by the detail
	RateLimited           string // seconds
	AEATError             string // AEAT code, AEAT message
	AEATErrorDetail       string // stable sub-code
	AEATTimeout           string
	AEATNetwork           string
	TryLater              string
	CertRejected          string
	CertRevoked           string
	RenewHint             string
	InvalidArgument       string // followed by the detail
	Internal              string // followed by the detail
	OtherError            string // code; followed by the detail
	NIFCheckOff           string
	NIFCheckAdmin         string
	NIFChecksSpent        string // date and time
	NotInPreproduction    string
	CensusMismatch        string
	CensusMismatchHint    string
	ModelNotSupported     string
	Unexpected            string // followed by the detail

	// Short forms of errors for people: one sentence without the mark,
	// then at most one command. The JSON message keeps the long forms.
	NotOpenedOffSay    string
	CertificatesOffSay string
	UnknownCommandSay  string // command
	UnknownFlagSay     string // flag
	ExtraArgSay        string // argument
	MissingArgSay      string
	FileExistsSay      string // path

	// Usage errors of the command line.
	UnknownCommand string // command
	UnknownLang    string // value
	UnknownFlag    string // flag, command
	MissingValue   string // flag
	FlagNoValue    string // flag
	MissingArg     string // usage
	ExtraArg       string // argument, command
	BadID          string // value
	BadType        string // value
	BadDate        string // flag, value
	BadTime        string // flag, value
	BadRange       string
	NoOutDir       string // path
	FileExists     string // path
	ConnectExpired string
	ConnectAgain   string // address
	ConnectStopped string // address

	// The warning on every command.
	CertExpiring string // date, days
	CertExpired  string // date

	// list
	ColID          string
	ColType        string
	ColState       string
	ColAvailable   string
	ColLastDay     string
	ColSubject     string
	NothingPending string
	Empty          string
	Notification   string
	Communication  string
	StatePending   string
	StateRejected  string
	StateAccessed  string
	Today          string
	Passed         string

	// check
	CheckNothingNew string
	CheckToReview   string // items to review
	ColReason       string
	ReasonNew       string
	ReasonExpiring  string
	ReasonSeen      string
	SeenBroken      string // path; followed by the detail

	// show
	LabelAvailable   string
	LabelLastDay     string
	LabelHolder      string
	LabelRecipient   string
	LabelRole        string
	RoleHolder       string
	RoleAuthorized   string
	ShowPendingRule  string
	ShowRejectedRule string

	// download and comparecer: the result in bold, then the item
	Downloaded  string
	Opened      string
	OpenedItem  string // id
	OpenedLegal string

	// status and policy
	BrokerRunning      string
	LabelCaller        string
	CanBecomeRoot      string // after the caller in status
	LabelCertificate   string
	LabelComparecer    string
	LabelDownloads     string
	LabelRequests      string
	LabelVerbs         string
	Expires            string // date, days
	Expired            string // date
	EnvProduction      string
	EnvPreproduction   string
	EnvDev             string
	ComparecerOn       string
	ComparecerOffState string
	DownloadOpenedOnly string
	RequestsPerMinute  string // count
	LabelNIFCheck      string
	NIFChecksLimits    string // per hour, per day
	LabelCertificates  string
	CertificatesLimit  string // per day

	// certificates_request_off
	CertificatesOff   string
	CertificatesAdmin string

	// A broker that asks for a password at each use.
	LabelApproval       string
	ApprovalAgent       string
	ApprovalHuman       string
	ApprovalPrompt      string
	ApprovalNoTerminal  string
	ApprovalRunYourself string
	ApprovalAgentHint   string
	ApprovalWrong       string
	ApprovalWrongHint   string
	TPMLockedOut        string
	TPMLockedWait       string // minutes
	LockForgot          string
	LockNothing         string
	BadRemember         string // value

	// Errors of the broker, told apart by their detail.
	ApprovalWrongKeychain string
	BrokerNoAnswer        string // in setup and the admin commands
	KeychainNotSigned     string
	TPMNotSigned          string
	FutureDate            string
	DatesReversed         string
	RangeTooLong          string // most days

	// nif check: the result in bold, then the census name and a note
	LabelCensusName  string
	NIFIdentified    string
	NIFNotIdentified string
	NIFSimilar       string
	NIFApproximate   string
	NIFApart         string

	// declarations
	NoFilings       string
	FilingsModel    string // model
	ColModel        string
	ColPeriod       string
	ColFiledAt      string
	ColReceipt      string
	ColReplaces     string
	ReceiptSaved    string
	BadReceipt      string // value
	NotFoundReceipt string // receipt
	ReceiptNoCSV    string
	NeedYear        string // usage
	BadModel        string // value, the models
	BadYear         string // value, first year
	BadPeriod       string // value

	// certificates
	CertificateTypes      string // number of types
	CertificateSaved      string // type
	CertificateReused     string
	CertificatePending    string
	CertificatePendingRef string // reference
	CertificateAgain      string // reference
	CertificateRefused    string
	CertificateDenied     string // type, reason: the JSON message
	CertificateDeniedSay  string // type
	CertificateDeniedFile string // path
	CertificateNotIssued  string // the AEAT's message
	CertificateNotSent    string
	CertificatesSpent     string // per day, date and time
	NotFoundCertificate   string // reference
	UnexpectedPage        string
	UnexpectedPageCheck   string
	// An unknown page with its step: nothing was sent before the firma.
	UnexpectedPageUnsent     string // step name
	UnexpectedPageSent       string // step name
	UnexpectedPageRegistered string
	SedeErrorPage            string // step name
	StepForm                 string
	StepReview               string
	StepAnswer               string
	StepStatus               string
	StepCollect              string
	AEATSays                 string // AEAT message
	LabelReference           string
	LabelOffice              string

	// connect
	Reached        string // address
	KeyCreated     string // path
	DirPrivate     string // path, old mode
	RequestCode    string // code
	ApproveOn      string
	Waiting        string
	Approved       string // name
	NotYetApproved string // address

	// lang
	LangES       string
	LangEN       string
	LangShow     string // language, where it came from
	FromFlag     string
	FromEnv      string
	FromSaved    string // path
	FromDefault  string
	LangSaved    string // language, path
	LangOverride string

	// The update notice of status and doctor; on standard error after
	// every command for a security fix.
	UpdateAvailable string // version
	UpdateSecurity  string // version
	UpdateDev       string // installed version
	UpdateApart     string // flag, flag
	UpdateChannel   string // flag
}

var en = Text{
	NotCaller:             "✗ This user (%s) is not a caller of the broker on this machine.",
	NotCallerHint:         "An administrator can add it: sudo aeat callers add %s",
	NotCallerKey:          "✗ The key of this user (%s) is not a caller of the broker at %s.",
	NotCallerKeyHint:      "Ask for access again: aeat connect %s",
	SessionNeedsGroup:     "✗ Setup added you to the group %s, but your open session does not have it yet.",
	SessionNeedsGroupHint: "Log out and log in again.",
	SessionNeedsGroupNext: "log out and log in again",
	SessionMacHint:        "Open a new Terminal window or tab.",
	SessionMacNext:        "open a new Terminal window or tab",
	BrokerDown:            "✗ The broker is not running.",
	BrokerDownHint:        "Check it with: systemctl status aeat-broker",
	BrokerDownRemote:      "✗ The broker at %s does not answer.",
	BrokerDownRemoteHint:  "Check that it is running and that this machine can reach it.",
	NotSetUp:              "aeat is not set up on this machine.",
	NotSetUpSetup:         "Set it up: sudo aeat setup --cert FILE",
	NotSetUpConnect:       "Or connect to a broker on another device: aeat connect ADDRESS",
	ConfigBroken:          "✗ The configuration of aeat on this machine is not usable:",
	Untrusted:             "✗ The broker is not the one this machine knows:",
	ComparecerOff:         "✗ comparecer is off on this broker.",
	ComparecerExplain:     "comparecer opens a notification; from that moment it counts as served and its deadlines start.",
	ComparecerAdmin:       "Only the administrator of the broker can turn it on: sudo aeat config set notifications.comparecer on",
	NotOpened:             "✗ This notification is not opened yet.",
	NotOpenedHint:         "Open it first with: aeat notifications comparecer %s",
	NotOpenedOff:          "Opening it needs comparecer, and comparecer is off on this broker.",
	AlreadyOpened:         "✗ This notification is already opened.",
	AlreadyOpenedAEAT:     "The AEAT says it was already opened (code %s).",
	DownloadHint:          "Download it with: aeat notifications download %s",
	NotANotification:      "✗ %s is a communication: there is nothing to open with comparecer.",
	NotFoundItem:          "✗ There is no item %s in the last 90 days.",
	NotFound:              "✗ Not found:",
	RateLimited:           "✗ Too many requests. Try again in %d s.",
	AEATError:             "✗ The AEAT answered with an error (code %s): %s",
	AEATErrorDetail:       "✗ The answer of the AEAT is not usable (%s).",
	AEATTimeout:           "✗ The AEAT did not answer in time.",
	AEATNetwork:           "✗ The broker could not reach the AEAT.",
	TryLater:              "Try again later.",
	CertRejected:          "✗ The AEAT refused the certificate of the broker.",
	CertRevoked:           "✗ The AEAT refused the certificate of the broker: it is revoked.",
	RenewHint:             "Renew it, then: sudo aeat setup",
	InvalidArgument:       "✗ Invalid argument:",
	Internal:              "✗ Internal error:",
	OtherError:            "✗ Error %s:",
	NIFCheckOff:           "✗ The NIF check is off on this broker.",
	NIFCheckAdmin:         "Only the administrator of the broker can turn it on: sudo aeat config set nif_check on",
	NIFChecksSpent:        "✗ The NIF checks of this broker are spent for now. The next one is possible on %s.",
	NotInPreproduction:    "✗ The AEAT has no such service in pre-production. Nothing was sent.",
	CensusMismatch:        "✗ The AEAT did not take the name of the holder: it is not the name in its census.",
	CensusMismatchHint:    `The administrator sets the census name with: sudo aeat config set identity.census_name "SURNAMES NAME"`,
	ModelNotSupported:     "✗ The AEAT gives no filings of this model in this query.",
	Unexpected:            "✗ The AEAT answered something this version of aeat does not know:",

	NotOpenedOffSay:    "This notification is not opened yet, and comparecer is off on this broker.",
	CertificatesOffSay: "Certificate requests are off on this broker.",
	UnknownCommandSay:  "Unknown command: %s.",
	UnknownFlagSay:     "Unknown flag: %s.",
	ExtraArgSay:        "Unexpected argument: %s.",
	MissingArgSay:      "An argument is missing.",
	FileExistsSay:      "%s already exists, and aeat never overwrites a file.",

	UnknownCommand: "✗ Unknown command: %s. Run: aeat --help",
	UnknownLang:    "✗ Unknown language: %s. Use es or en.",
	UnknownFlag:    "✗ Unknown flag: %s. Run: %s --help",
	MissingValue:   "✗ The flag %s needs a value.",
	FlagNoValue:    "✗ The flag %s takes no value.",
	MissingArg:     "✗ An argument is missing. Usage: %s",
	ExtraArg:       "✗ Unexpected argument: %s. Run: %s --help",
	BadID:          "✗ %q is not an identifier: an identifier has 13 digits.",
	BadType:        "✗ --type is n, c or all, not %q.",
	BadDate:        "✗ %s is a date YYYY-MM-DD, not %q.",
	BadTime:        "✗ %s is YYYY-MM-DD, YYYY-MM-DDTHH:MM (local time) or RFC 3339, not %q.",
	BadRange:       "✗ --from is after --to.",
	NoOutDir:       "✗ The folder %s does not exist.",
	FileExists:     "✗ %s already exists. aeat never overwrites a file: move it, or use --out DIR.",
	ConnectExpired: "✗ The request expired before it was approved.",
	ConnectAgain:   "Ask again: aeat connect %s",
	ConnectStopped: "Stopped. Run aeat connect %s again to keep waiting.",

	CertExpiring: "! Your certificate expires on %s (%s). Renew it, then: sudo aeat setup",
	CertExpired:  "! Your certificate expired on %s. Renew it, then: sudo aeat setup",

	ColID:          "id",
	ColType:        "type",
	ColState:       "state",
	ColAvailable:   "available",
	ColLastDay:     "last day",
	ColSubject:     "subject",
	NothingPending: "Nothing pending",
	Empty:          "No notifications",
	Notification:   "notification",
	Communication:  "communication",
	StatePending:   "pending",
	StateRejected:  "rejected",
	StateAccessed:  "opened",
	Today:          "today",
	Passed:         "passed",

	CheckNothingNew: "Nothing new",
	CheckToReview:   "%d to review",
	ColReason:       "why",
	ReasonNew:       "new",
	ReasonExpiring:  "expiring",
	ReasonSeen:      "seen",
	SeenBroken:      "✗ %s is damaged; delete it, and the next check reports every pending item again.",

	LabelAvailable:   "Made available",
	LabelLastDay:     "Last day",
	LabelHolder:      "Holder",
	LabelRecipient:   "Recipient",
	LabelRole:        "Role",
	RoleHolder:       "holder",
	RoleAuthorized:   "authorized",
	ShowPendingRule:  "If it is not opened by that day, it counts as rejected (Ley 39/2015, art. 43.2).",
	ShowRejectedRule: "It was not opened in time: it counts as rejected (Ley 39/2015, art. 43.2). It can still be opened.",

	Downloaded:  "Downloaded",
	Opened:      "Opened with comparecer",
	OpenedItem:  "%s",
	OpenedLegal: "It counts as served from now on: its deadlines start to run.",

	BrokerRunning:      "Broker running",
	LabelCaller:        "Caller",
	CanBecomeRoot:      "can become root",
	LabelCertificate:   "Certificate",
	LabelComparecer:    "Comparecer",
	LabelDownloads:     "Downloads",
	LabelRequests:      "Requests",
	LabelVerbs:         "Verbs",
	Expires:            "expires on %s (%s)",
	Expired:            "expired on %s",
	EnvProduction:      "production",
	EnvPreproduction:   "pre-production (AEAT tests)",
	EnvDev:             "development (fake AEAT)",
	ComparecerOn:       "on",
	ComparecerOffState: "off",
	DownloadOpenedOnly: "communications and opened notifications only",
	RequestsPerMinute:  "%d per minute for each caller",
	LabelNIFCheck:      "NIF check",
	NIFChecksLimits:    "%d per hour and %d per day for the whole broker",
	LabelCertificates:  "Certificates",
	CertificatesLimit:  "%d requests a day for the whole broker",

	CertificatesOff:   "✗ Certificate requests are off on this broker. Nothing reached the AEAT.",
	CertificatesAdmin: "Only the administrator of the broker can turn them on: sudo aeat config set certificates.request on",

	LabelApproval:       "Authorization",
	ApprovalAgent:       "permanent",
	ApprovalHuman:       "password at each use",
	ApprovalPrompt:      "Password for %s:",
	ApprovalNoTerminal:  "✗ This broker asks for a password at each use, and there is no terminal here.",
	ApprovalRunYourself: "run it yourself in your terminal",
	ApprovalAgentHint:   "Ask the person to run the same command in their own terminal. Never ask for the password in a chat.",
	ApprovalWrong:       "✗ The TPM refused the password. Nothing reached the AEAT.",
	ApprovalWrongHint:   "After a few wrong tries the TPM locks for a while.",
	TPMLockedOut:        "✗ The TPM is locked after too many wrong passwords. Nothing reached the AEAT.",
	TPMLockedWait:       "Try again in %d min.",
	LockForgot:          "✓ The broker forgot your password.",
	LockNothing:         "✓ The broker kept no password of yours.",
	BadRemember:         "--remember takes a duration from 1s to 1h, such as 15m: %s",

	ApprovalWrongKeychain: "✗ The keychain refused the password. Nothing reached the AEAT.",
	BrokerNoAnswer:        "✗ The broker does not answer.",
	KeychainNotSigned:     "✗ The broker could not sign with the key in its keychain. Run: sudo aeat doctor",
	TPMNotSigned:          "✗ The broker could not sign with the key in the TPM. Run: sudo aeat doctor",
	FutureDate:            "✗ A date is after today. Nothing reached the AEAT.",
	DatesReversed:         "✗ The end date is before the start date. Nothing reached the AEAT.",
	RangeTooLong:          "✗ The range is longer than %d days, the most the AEAT accepts. Nothing reached the AEAT.",

	LabelCensusName:  "In the census",
	NIFIdentified:    "Identified",
	NIFNotIdentified: "Not identified",
	NIFSimilar:       "Similar",
	NIFApproximate:   "The AEAT compares the name approximately.",
	NIFApart:         "This NIF and this name do not go together in the census.",

	NoFilings:       "No filings",
	FilingsModel:    "model %s",
	ColModel:        "model",
	ColPeriod:       "period",
	ColFiledAt:      "filed",
	ColReceipt:      "receipt",
	ColReplaces:     "replaces",
	ReceiptSaved:    "Receipt",
	BadReceipt:      "✗ %q is not a receipt number: it has 13 digits.",
	NotFoundReceipt: "✗ The receipt %s is not among the filings of the holder.",
	ReceiptNoCSV:    "✗ The AEAT has no PDF for this filing.",
	NeedYear:        "✗ Give the year: %s",
	BadModel:        "✗ aeat does not know the model %q. The models: %s.",
	BadYear:         "✗ %q is not a year for this query: 4 digits, from %d to this year.",
	BadPeriod:       "✗ %q is not a period: 01 to 12, 1T to 4T, or 0A for the whole year.",

	CertificateSaved:      "Certificate %s",
	CertificateReused:     "The AEAT had already issued the same certificate today; this is that one.",
	CertificatePending:    "Requested, not issued yet",
	CertificatePendingRef: "reference %s",
	CertificateAgain:      "To get it again: aeat certificates download %s --out DIR",
	CertificateRefused:    "Refused",
	CertificateTypes:      "%d certificate types",
	CertificateDenied:     "✗ The AEAT refused the certificate %s: %s",
	CertificateDeniedSay:  "✗ The AEAT refused the certificate %s",
	CertificateDeniedFile: "The reason is in the PDF: %s",
	CertificateNotIssued:  "✗ The AEAT does not issue this certificate: %s",
	CertificateNotSent:    "Nothing was sent.",
	CertificatesSpent:     "✗ The certificate requests of this broker are spent (%d a day). The next one is possible on %s.",
	NotFoundCertificate:   "✗ This broker made no certificate request %s that matches.",
	UnexpectedPage:        "✗ A page of the AEAT Sede is not as aeat knows it, so the broker stopped before the next step.",
	UnexpectedPageCheck:   "Before you try again, check at the AEAT Sede whether the request went through.",

	UnexpectedPageUnsent:     "✗ The Sede page is not as aeat knows it (step: %s). Nothing was sent.",
	UnexpectedPageSent:       "✗ The AEAT received the request, but its answer is not as aeat knows it (step: %s).",
	UnexpectedPageRegistered: "Check at the Sede whether the request is registered before you repeat it.",
	SedeErrorPage:            "✗ The AEAT Sede answered with an error page (step: %s).",
	StepForm:                 "form",
	StepReview:               "review",
	StepAnswer:               "answer",
	StepStatus:               "status query",
	StepCollect:              "download",

	AEATSays:       "The AEAT says: %s",
	LabelReference: "Reference",
	LabelOffice:    "Office",

	Reached:        "Reached %s",
	KeyCreated:     "Created this caller's key (%s, only you can read it)",
	DirPrivate:     "Only you can open %s now (0700; it was %s)",
	RequestCode:    "Request code: %s",
	ApproveOn:      "Approve it on the broker device:",
	Waiting:        "Waiting for approval… (Ctrl-C to stop; run aeat connect again later to resume)",
	Approved:       "Approved as %q",
	NotYetApproved: "Not approved yet. Once it is, run again: aeat connect %s",

	LangES:       "Spanish",
	LangEN:       "English",
	LangShow:     "Language: %s (%s)",
	FromFlag:     "from --lang",
	FromEnv:      "from AEAT_LANG",
	FromSaved:    "saved in %s",
	FromDefault:  "the default",
	LangSaved:    "✓ Language saved: %s (%s)",
	LangOverride: "--lang and AEAT_LANG still win over the saved choice.",

	UpdateAvailable: "A new version is out: %s",
	UpdateSecurity:  "A new version fixes a security problem: %s",
	UpdateDev:       "Development build (%s): aeat tells only of releases newer than its tag.",
	UpdateApart:     "%s and %s do not go together.",
	UpdateChannel:   "%s takes stable or pre.",
}

var es = Text{
	NotCaller:             "✗ Este usuario (%s) no puede llamar al broker de esta máquina.",
	NotCallerHint:         "Un administrador puede añadirlo: sudo aeat callers add %s",
	NotCallerKey:          "✗ La clave de este usuario (%s) no puede llamar al broker de %s.",
	NotCallerKeyHint:      "Pide acceso otra vez: aeat connect %s",
	SessionNeedsGroup:     "✗ Setup te ha añadido al grupo %s, pero tu sesión abierta aún no lo tiene.",
	SessionNeedsGroupHint: "Cierra sesión y vuelve a entrar.",
	SessionNeedsGroupNext: "cierra sesión y vuelve a entrar",
	SessionMacHint:        "Abre una ventana o pestaña nueva de Terminal.",
	SessionMacNext:        "abre una ventana o pestaña nueva de Terminal",
	BrokerDown:            "✗ El broker no está en marcha.",
	BrokerDownHint:        "Compruébalo con: systemctl status aeat-broker",
	BrokerDownRemote:      "✗ El broker de %s no responde.",
	BrokerDownRemoteHint:  "Comprueba que está en marcha y que esta máquina llega a él.",
	NotSetUp:              "aeat no está configurado en esta máquina.",
	NotSetUpSetup:         "Configúralo: sudo aeat setup --cert FICHERO",
	NotSetUpConnect:       "O conéctate a un broker de otro dispositivo: aeat connect DIRECCIÓN",
	ConfigBroken:          "✗ La configuración de aeat en esta máquina no sirve:",
	Untrusted:             "✗ El broker no es el que esta máquina conoce:",
	ComparecerOff:         "✗ comparecer está desactivado en este broker.",
	ComparecerExplain:     "comparecer abre una notificación; desde ese momento cuenta como notificada y empiezan a correr sus plazos.",
	ComparecerAdmin:       "Solo el administrador del broker puede activarlo: sudo aeat config set notifications.comparecer on",
	NotOpened:             "✗ Esta notificación todavía no está abierta.",
	NotOpenedHint:         "Ábrela primero con: aeat notifications comparecer %s",
	NotOpenedOff:          "Para abrirla hace falta comparecer, y comparecer está desactivado en este broker.",
	AlreadyOpened:         "✗ Esta notificación ya está abierta.",
	AlreadyOpenedAEAT:     "La AEAT dice que ya se había abierto (código %s).",
	DownloadHint:          "Descárgala con: aeat notifications download %s",
	NotANotification:      "✗ %s es una comunicación: no hay nada que abrir con comparecer.",
	NotFoundItem:          "✗ No hay ningún elemento %s en los últimos 90 días.",
	NotFound:              "✗ No encontrado:",
	RateLimited:           "✗ Demasiadas peticiones. Vuelve a probar dentro de %d s.",
	AEATError:             "✗ La AEAT ha respondido con un error (código %s): %s",
	AEATErrorDetail:       "✗ La respuesta de la AEAT no sirve (%s).",
	AEATTimeout:           "✗ La AEAT no ha respondido a tiempo.",
	AEATNetwork:           "✗ El broker no ha podido llegar a la AEAT.",
	TryLater:              "Vuelve a probar más tarde.",
	CertRejected:          "✗ La AEAT ha rechazado el certificado del broker.",
	CertRevoked:           "✗ La AEAT ha rechazado el certificado del broker: está revocado.",
	RenewHint:             "Renuévalo y después: sudo aeat setup",
	InvalidArgument:       "✗ Argumento no válido:",
	Internal:              "✗ Error interno:",
	OtherError:            "✗ Error %s:",
	NIFCheckOff:           "✗ La comprobación de NIF está desactivada en este broker.",
	NIFCheckAdmin:         "Solo el administrador del broker puede activarla: sudo aeat config set nif_check on",
	NIFChecksSpent:        "✗ Las comprobaciones de NIF de este broker están agotadas por ahora. La siguiente será posible el %s.",
	NotInPreproduction:    "✗ La AEAT no tiene este servicio en preproducción. No se ha enviado nada.",
	CensusMismatch:        "✗ La AEAT no ha aceptado el nombre del titular: no es el nombre de su censo.",
	CensusMismatchHint:    `El administrador pone el nombre del censo con: sudo aeat config set identity.census_name "APELLIDOS NOMBRE"`,
	ModelNotSupported:     "✗ La AEAT no da declaraciones de este modelo en esta consulta.",
	Unexpected:            "✗ La AEAT ha respondido algo que esta versión de aeat no conoce:",

	NotOpenedOffSay:    "Esta notificación todavía no está abierta, y comparecer está desactivado en este broker.",
	CertificatesOffSay: "La petición de certificados está desactivada en este broker.",
	UnknownCommandSay:  "Comando desconocido: %s.",
	UnknownFlagSay:     "Opción desconocida: %s.",
	ExtraArgSay:        "Sobra el argumento %s.",
	MissingArgSay:      "Falta un argumento.",
	FileExistsSay:      "%s ya existe, y aeat nunca sobrescribe un fichero.",

	UnknownCommand: "✗ Comando desconocido: %s. Ejecuta: aeat --help",
	UnknownLang:    "✗ Idioma desconocido: %s. Usa es o en.",
	UnknownFlag:    "✗ Opción desconocida: %s. Ejecuta: %s --help",
	MissingValue:   "✗ La opción %s necesita un valor.",
	FlagNoValue:    "✗ La opción %s no lleva valor.",
	MissingArg:     "✗ Falta un argumento. Uso: %s",
	ExtraArg:       "✗ Sobra el argumento %s. Ejecuta: %s --help",
	BadID:          "✗ %q no es un identificador: un identificador tiene 13 cifras.",
	BadType:        "✗ --type es n, c o all, no %q.",
	BadDate:        "✗ %s es una fecha AAAA-MM-DD, no %q.",
	BadTime:        "✗ %s es AAAA-MM-DD, AAAA-MM-DDTHH:MM (hora local) o RFC 3339, no %q.",
	BadRange:       "✗ --from es posterior a --to.",
	NoOutDir:       "✗ La carpeta %s no existe.",
	FileExists:     "✗ %s ya existe. aeat nunca sobrescribe un fichero: muévelo o usa --out CARPETA.",
	ConnectExpired: "✗ La solicitud ha caducado sin que nadie la apruebe.",
	ConnectAgain:   "Vuelve a pedirla: aeat connect %s",
	ConnectStopped: "Parado. Vuelve a ejecutar aeat connect %s para seguir esperando.",

	CertExpiring: "! Tu certificado caduca el %s (%s). Renuévalo y después: sudo aeat setup",
	CertExpired:  "! Tu certificado caducó el %s. Renuévalo y después: sudo aeat setup",

	ColID:          "id",
	ColType:        "tipo",
	ColState:       "estado",
	ColAvailable:   "puesta",
	ColLastDay:     "último día",
	ColSubject:     "asunto",
	NothingPending: "Nada pendiente",
	Empty:          "Sin notificaciones",
	Notification:   "notificación",
	Communication:  "comunicación",
	StatePending:   "pendiente",
	StateRejected:  "rechazada",
	StateAccessed:  "abierta",
	Today:          "hoy",
	Passed:         "vencido",

	CheckNothingNew: "Nada nuevo",
	CheckToReview:   "%d para revisar",
	ColReason:       "motivo",
	ReasonNew:       "nuevo",
	ReasonExpiring:  "vence pronto",
	ReasonSeen:      "ya visto",
	SeenBroken:      "✗ %s está dañado; bórralo, y la próxima comprobación avisará otra vez de todos los pendientes.",

	LabelAvailable:   "Puesta a disposición",
	LabelLastDay:     "Último día",
	LabelHolder:      "Titular",
	LabelRecipient:   "Destinatario",
	LabelRole:        "Rol",
	RoleHolder:       "titular",
	RoleAuthorized:   "autorizado",
	ShowPendingRule:  "Si no se abre hasta ese día, se da por rechazada (Ley 39/2015, art. 43.2).",
	ShowRejectedRule: "No se abrió a tiempo: se da por rechazada (Ley 39/2015, art. 43.2). Aún se puede abrir.",

	Downloaded:  "Descargado",
	Opened:      "Comparecencia hecha",
	OpenedItem:  "en %s",
	OpenedLegal: "Cuenta como notificada desde ahora: sus plazos empiezan a contar.",

	BrokerRunning:      "Broker en marcha",
	LabelCaller:        "Caller",
	CanBecomeRoot:      "puede hacerse root",
	LabelCertificate:   "Certificado",
	LabelComparecer:    "Comparecer",
	LabelDownloads:     "Descargas",
	LabelRequests:      "Peticiones",
	LabelVerbs:         "Verbos",
	Expires:            "caduca el %s (%s)",
	Expired:            "caducó el %s",
	EnvProduction:      "producción",
	EnvPreproduction:   "preproducción (pruebas de la AEAT)",
	EnvDev:             "desarrollo (AEAT falsa)",
	ComparecerOn:       "sí",
	ComparecerOffState: "no",
	DownloadOpenedOnly: "solo comunicaciones y notificaciones ya abiertas",
	RequestsPerMinute:  "%d por minuto y caller",
	LabelNIFCheck:      "Comprobación de NIF",
	NIFChecksLimits:    "%d por hora y %d por día para todo el broker",
	LabelCertificates:  "Certificados",
	CertificatesLimit:  "%d peticiones al día para todo el broker",

	CertificatesOff:   "✗ La petición de certificados está desactivada en este broker. No se ha enviado nada a la AEAT.",
	CertificatesAdmin: "Solo el administrador del broker puede activarla: sudo aeat config set certificates.request on",

	LabelApproval:       "Autorización",
	ApprovalAgent:       "permanente",
	ApprovalHuman:       "contraseña en cada uso",
	ApprovalPrompt:      "Contraseña para %s:",
	ApprovalNoTerminal:  "✗ Este broker pide una contraseña en cada uso, y aquí no hay terminal.",
	ApprovalRunYourself: "ejecútalo tú en tu terminal",
	ApprovalAgentHint:   "Pide a la persona que ejecute el mismo comando en su propia terminal. No pidas nunca la contraseña en un chat.",
	ApprovalWrong:       "✗ El TPM no ha aceptado la contraseña. No se ha enviado nada a la AEAT.",
	ApprovalWrongHint:   "Tras varios intentos fallidos, el TPM se bloquea un tiempo.",
	TPMLockedOut:        "✗ El TPM está bloqueado tras demasiadas contraseñas incorrectas. No se ha enviado nada a la AEAT.",
	TPMLockedWait:       "Vuelve a probar dentro de %d min.",
	LockForgot:          "✓ El broker ha olvidado tu contraseña.",
	LockNothing:         "✓ El broker no guardaba ninguna contraseña tuya.",
	BadRemember:         "--remember admite una duración de 1s a 1h, como 15m: %s",

	ApprovalWrongKeychain: "✗ El llavero no ha aceptado la contraseña. No se ha enviado nada a la AEAT.",
	BrokerNoAnswer:        "✗ El broker no responde.",
	KeychainNotSigned:     "✗ El broker no ha podido firmar con la clave de su llavero. Ejecuta: sudo aeat doctor",
	TPMNotSigned:          "✗ El broker no ha podido firmar con la clave del TPM. Ejecuta: sudo aeat doctor",
	FutureDate:            "✗ Una fecha es posterior a hoy. No se ha enviado nada a la AEAT.",
	DatesReversed:         "✗ La fecha final es anterior a la inicial. No se ha enviado nada a la AEAT.",
	RangeTooLong:          "✗ El periodo pasa de %d días, lo máximo que admite la AEAT. No se ha enviado nada a la AEAT.",

	LabelCensusName:  "En el censo",
	NIFIdentified:    "Identificado",
	NIFNotIdentified: "No identificado",
	NIFSimilar:       "Parecido",
	NIFApproximate:   "La AEAT compara el nombre de forma aproximada.",
	NIFApart:         "Este NIF y este nombre no van juntos en el censo.",

	NoFilings:       "Sin declaraciones",
	FilingsModel:    "modelo %s",
	ColModel:        "modelo",
	ColPeriod:       "periodo",
	ColFiledAt:      "presentada",
	ColReceipt:      "justificante",
	ColReplaces:     "sustituye a",
	ReceiptSaved:    "Justificante",
	BadReceipt:      "✗ %q no es un número de justificante: tiene 13 cifras.",
	NotFoundReceipt: "✗ El justificante %s no está entre las declaraciones del titular.",
	ReceiptNoCSV:    "✗ La AEAT no tiene el PDF de esta declaración.",
	NeedYear:        "✗ Indica el ejercicio: %s",
	BadModel:        "✗ aeat no conoce el modelo %q. Los modelos: %s.",
	BadYear:         "✗ %q no es un ejercicio para esta consulta: 4 cifras, de %d a este año.",
	BadPeriod:       "✗ %q no es un periodo: de 01 a 12, de 1T a 4T, o 0A para todo el año.",

	CertificateSaved:      "Certificado %s",
	CertificateReused:     "La AEAT ya había expedido hoy un certificado igual; este es ese mismo.",
	CertificatePending:    "Solicitado, aún sin emitir",
	CertificatePendingRef: "referencia %s",
	CertificateAgain:      "Para obtenerlo de nuevo: aeat certificates download %s --out CARPETA",
	CertificateRefused:    "Denegado",
	CertificateTypes:      "%d tipos de certificado",
	CertificateDenied:     "✗ La AEAT ha denegado el certificado %s: %s",
	CertificateDeniedSay:  "✗ La AEAT ha denegado el certificado %s",
	CertificateDeniedFile: "El motivo está en el PDF: %s",
	CertificateNotIssued:  "✗ La AEAT no expide este certificado: %s",
	CertificateNotSent:    "No se ha enviado nada.",
	CertificatesSpent:     "✗ Se han agotado las peticiones de certificados de este broker (%d al día). La siguiente será posible el %s.",
	NotFoundCertificate:   "✗ Este broker no ha hecho ninguna petición de certificado %s que coincida.",
	UnexpectedPage:        "✗ Una página de la Sede de la AEAT no es como aeat la conoce, así que el broker se ha parado antes del siguiente paso.",
	UnexpectedPageCheck:   "Antes de volver a intentarlo, comprueba en la Sede de la AEAT si la solicitud llegó a hacerse.",

	UnexpectedPageUnsent:     "✗ La página de la Sede no es como aeat la conoce (paso: %s). No se ha enviado nada.",
	UnexpectedPageSent:       "✗ La AEAT ha recibido la petición, pero su respuesta no es como aeat la conoce (paso: %s).",
	UnexpectedPageRegistered: "Comprueba en la Sede si la petición está registrada antes de repetirla.",
	SedeErrorPage:            "✗ La Sede de la AEAT ha respondido con una página de error (paso: %s).",
	StepForm:                 "formulario",
	StepReview:               "revisión",
	StepAnswer:               "respuesta",
	StepStatus:               "consulta de estado",
	StepCollect:              "descarga",

	AEATSays:       "La AEAT dice: %s",
	LabelReference: "Referencia",
	LabelOffice:    "Órgano",

	Reached:        "Broker alcanzado: %s",
	KeyCreated:     "Creada la clave de este caller (%s; solo tú puedes leerla)",
	DirPrivate:     "Ahora solo tú puedes abrir %s (0700; antes era %s)",
	RequestCode:    "Código de solicitud: %s",
	ApproveOn:      "Apruébalo en el dispositivo del broker:",
	Waiting:        "Esperando la aprobación… (Ctrl-C para parar; vuelve a ejecutar aeat connect más tarde para seguir)",
	Approved:       "Aprobado como %q",
	NotYetApproved: "Todavía sin aprobar. Cuando lo aprueben, vuelve a ejecutar: aeat connect %s",

	LangES:       "español",
	LangEN:       "inglés",
	LangShow:     "Idioma: %s (%s)",
	FromFlag:     "de --lang",
	FromEnv:      "de AEAT_LANG",
	FromSaved:    "guardado en %s",
	FromDefault:  "por defecto",
	LangSaved:    "✓ Idioma guardado: %s (%s)",
	LangOverride: "--lang y AEAT_LANG mandan sobre lo guardado.",

	UpdateAvailable: "Hay una versión nueva: %s",
	UpdateSecurity:  "Hay una versión nueva que arregla un problema de seguridad: %s",
	UpdateDev:       "Versión de desarrollo (%s): aeat solo avisa de versiones posteriores a su etiqueta.",
	UpdateApart:     "%s y %s no van juntos.",
	UpdateChannel:   "%s admite stable o pre.",
}
