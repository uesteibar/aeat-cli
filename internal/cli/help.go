package cli

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/setup"
)

// Help is always in English, whatever the language of the CLI. aeat help
// is short; the reference is in the topics json and errors.

// Topics of aeat help that are not commands.
const (
	topicJSON   = "json"
	topicErrors = "errors"
)

// helpFooter ends the help of every command and group.
const helpFooter = "\nJSON output: aeat help json. Error codes and exit codes: aeat help errors.\n"

const helpRoot = `aeat works with the AEAT (the Spanish tax agency) with the digital certificate
of the holder, through a broker that holds it: callers never get the certificate.

Usage: aeat COMMAND [ARGS] [--json] [--lang es|en]

Commands:
  notifications  List, show, download and open (comparecer) notifications.
  status         The broker, its environment and its certificate.
  policy         What this caller can do.
  lock           Make the broker forget a password kept with --remember.
  declarations   List the holder's filed tax returns and save their receipts.
  nif check      Check that a NIF and a name go together, at the AEAT census.
  certificates   Request the holder's tax certificates (when the broker allows it).
  doctor         Check the installation, its levers and its risks.
  security       How aeat protects the certificate, with references.
  connect        Ask a broker on another device for access.
  lang           Show or save the language of the output.
  version        The version of this CLI (also: aeat --version).

Administration, with sudo: setup, config, callers, trace, update, uninstall.

Topics:
  aeat help COMMAND  Usage, flags and examples of a command or a group.
  aeat help json     The JSON output (--json): the contract for programs.
  aeat help errors   Error codes and exit codes.
  aeat agent-guide   The guide for AI agents. An agent reads it first.
`

const helpNotifications = `Usage: aeat notifications COMMAND [ARGS] [--json]

The notifications and communications of the certificate holder at the AEAT.

Commands:
  list [--pending] [--type n|c|all] [--from D] [--to D]
                             Items of up to 90 days. No legal effect.
  check [--all]              The pending items not reported before. No legal effect.
  show ID                    Public data of one item. No legal effect.
  download ID [--out DIR]    Save a communication or an opened notification.
                             No legal effect.
  comparecer ID [--out DIR]  Open a notification. A LEGAL ACT: it counts as
                             served, and its deadlines start. Only when the
                             holder asks for it.
ID is the 13-digit identifier that list gives.

States: pending (not opened, inside its 10-day period), rejected (not opened
after 10 calendar days: by law it counts as rejected, and it can still be
opened), opened (accessed in JSON).

Examples:
  aeat notifications list --pending
  aeat notifications download 0000000000001 --out ~/aeat

An AI agent: read aeat agent-guide first.
`

const helpList = `Usage: aeat notifications list [--pending] [--type n|c|all] [--from YYYY-MM-DD] [--to YYYY-MM-DD]

Lists the notifications and communications of the holder. No legal effect.

  --pending          Only items that are not opened (pending or rejected).
  --type n|c|all     n: notifications, c: communications, all: both (default).
  --from YYYY-MM-DD  The first day of the range.
  --to YYYY-MM-DD    The last day of the range.
The range is 90 days at most. Default: the 90 days up to today. --from
alone: 90 days from it, never past today. --to alone: the 90 days before it.

The last day, for a notification that is not opened: the last day to open
it before it counts as rejected, and the days left.

Examples:
  aeat notifications list --pending
  aeat notifications list --type n --from 2026-09-01 --json
`

const helpCheck = `Usage: aeat notifications check [--all]

Lists the pending items and reports the ones this user has not seen before,
for a script or a program. No legal effect: it never downloads, never opens.

  --all  Report every pending item, also the ones seen before.

A notification whose last day is 3 days away or less is reported once more,
as expiring. The state is seen.json in ~/.config/aeat (AEAT_CONFIG_DIR when
set). Exit 0: nothing new. Exit 10: new or expiring items.

Example:
  aeat notifications check --json
`

const helpShow = `Usage: aeat notifications show ID

Shows the public data of one item of the last 90 days. No legal effect. ID
has 13 digits.

Example:
  aeat notifications show 0000000000001
`

const helpDownload = `Usage: aeat notifications download ID [--out DIR]

Saves a communication, or a notification that is already opened, in DIR
(default: the current folder): ID.pdf, ID.json (the item and its private
metadata, NIFs masked) and ID-certificate.pdf when the AEAT gives one. Only
you can read the files; aeat never overwrites one. No legal effect.

On a notification that is not opened it fails with not_opened, and nothing
reaches the AEAT. Opening it is comparecer: only when the holder asks.

Example:
  aeat notifications download 0000000000001 --out ~/aeat
`

const helpComparecer = `Usage: aeat notifications comparecer ID [--out DIR]

Opens a notification that is not opened (pending or rejected), and saves it
like aeat notifications download.

LEGAL EFFECT: from this moment the notification counts as served, and its
deadlines start (Ley 39/2015, art. 43). Run it only when the holder asks for
it. It cannot be undone. The broker runs it only when its switch is on (aeat
policy shows it).

Example:
  aeat notifications comparecer 0000000000001 --out ~/aeat
`

const helpStatus = `Usage: aeat status

Shows the broker: its version, the environment, this caller as the broker
knows it, the comparecer switch, and the certificate (holder, masked NIF,
issuer, key type, expiry). No secrets. No call to the AEAT.

Example:
  aeat status --json
`

const helpPolicy = `Usage: aeat policy

Shows the policy of the broker for this caller: whether comparecer is
allowed, what download allows, the request limit and the verbs this caller
can use. Only the administrator of the broker changes it.

Example:
  aeat policy
`

const helpLock = `Usage: aeat lock

Some brokers ask for a password at each use of the certificate (aeat status
says it: "password at each use"). Every command that calls the AEAT then
reads it from your terminal, with the echo off; never from the arguments,
the environment or standard input. Without a terminal it fails with
approval_required, and nothing reaches the AEAT.

--remember DURATION on such a command (at most 1h, such as 15m) asks the
broker to keep the password for your user for that long, so the next
commands do not ask. root on the broker machine can read a kept password.

aeat lock makes the broker forget it now.

Example:
  aeat notifications list --remember 15m
  aeat lock
`

const helpNIFCheck = `Usage: aeat nif check NIF NAME

Asks the AEAT census whether NIF and NAME go together. NAME is surnames
first, then the name, or the company name; it may be one argument or several
words. Results: identified, not_identified, or similar. The AEAT compares the
name approximately: identified means it associates the NIF with a name close
to yours, not that your name is exact. census_name is the name in the census
(identified or similar), so you can see who the NIF is. No legal effect.

Use it only when the user asks about a specific person or company: never in
bulk, never to explore. The broker allows few checks per hour and per day for
all callers (aeat policy shows them), and the administrator can turn it off.
Not available in pre-production.

Example:
  aeat nif check B00000000 "SOCIEDAD FICTICIA SL"
`

const helpDeclarations = `Usage: aeat declarations COMMAND [ARGS] [--json]

The tax returns the certificate holder filed, by year. Read-only: no legal
effect.

Commands:
  list --year Y [--model M] [--period P]
                         The filings, oldest first: model, period, time filed,
                         receipt number, the receipt it replaces, file number.
                         Without --model: every model below.
  receipt RECEIPT [--year Y] [--out DIR]
                         Save the PDF of one filing as
                         YEAR-PERIOD-MODEL-RECEIPT.pdf. Never over a file.
                         The broker finds the model and the year; --year
                         makes the search shorter.

  --year    The tax year, from 2012 to this year.
  --model   One of 036, 037, 100, 111, 115, 123, 130, 131, 180, 190, 193, 303,
            347, 349, 390, 714, 720, 840.
  --period  01 to 12, 1T to 4T, or 0A (the whole year). Without it: all.
RECEIPT is the 13-digit receipt number (justificante) that list gives.

The broker asks with the census name of the holder. If the AEAT does not take
it (census_name_mismatch), the administrator sets it with
sudo aeat config set identity.census_name "SURNAMES NAME".
The secure code (CSV) of a filing never leaves the broker. The receipt is not
available in pre-production.

Examples:
  aeat declarations list --year 2026
  aeat declarations receipt 3032026000024 --out ~/Documents
`

const helpCertificates = `Usage: aeat certificates COMMAND [ARGS] [--json]

Tax certificates of the certificate holder, requested at the AEAT Sede in the
holder's own name.

Commands:
  request TYPE [flags] [--out DIR]
                  Request a certificate and save its PDF as
                  TYPE-YYYYMMDD-REFERENCE.pdf. AN ACT IN THE HOLDER'S NAME:
                  the AEAT records the request. Only when the holder asks.
  download REFERENCE [--type TYPE] [--date YYYY-MM-DD] [--out DIR]
                  Save the PDF of a request this broker made, when the AEAT
                  has issued it. Read-only; it works with requests off too.
                  --type and --date, when given, must match the request.
  types           The 13 types, their AEAT codes and their flags.

Types: corriente (up to date with tax obligations), irpf, residencia, censal,
iae, sujeto-pasivo-iva, roi, iva, autoliquidaciones, ingresos, resumen-190,
contratistas, arrendadores. aeat certificates types shows what each one is
and its flags, for example:
  irpf --year Y            residencia --country NAME|CODE|none
  corriente [--purpose generico|sector-publico|subvenciones|transporte|extranjeria]
Without --purpose, corriente is the generic certificate. A year must be one
the AEAT form offers; a country is matched against the form's list.

The switch: requests are off unless the administrator turns them on with
sudo aeat config set certificates.request on (aeat policy shows it). Off,
request fails with certificates_request_off and nothing reaches the AEAT.
The broker allows 10 requests a day for all callers together; download does
not count. A request is pending when the AEAT has not issued the PDF yet:
exit 0, no file, and download REFERENCE gets it later. A denial (for example
for debts) saves the AEAT's PDF as ...-denegado.pdf, then fails with
certificate_denied: the reason is in that PDF. Do not request it again. When
the AEAT answers with a message before anything is signed (for example no
return for that year), it fails with certificate_refused: nothing was sent
and it does not count. The secure code of a request (CSV) never leaves the
broker. Files are readable by you only; aeat never overwrites one. Not
available in pre-production.

Examples:
  aeat certificates request corriente --out ~/Documents
  aeat certificates request irpf --year 2025
  aeat certificates download 20267000001
`

const helpConnect = `Usage: aeat connect ADDRESS [--no-wait]

Asks a broker on another device for access. ADDRESS is HOST or HOST:PORT
(default port 7443). It creates the key of this caller in ~/.config/aeat,
prints a request code and waits until the administrator approves it on the
broker device with sudo aeat callers approve CODE. The administrator must
see the same code there; a different code means another machine is in the
middle: do not approve it.

  --no-wait  Print the code and return. Run aeat connect ADDRESS again to
             resume.

Example:
  aeat connect broker-pi.tailnet.ts.net
`

const helpLang = `Usage: aeat lang [es|en]

With no argument: shows the language of the output and where it comes from.
With es or en: saves it for this user. --lang and AEAT_LANG win over it.
Help is always in English.

Example:
  aeat lang en
`

const helpVersion = `Usage: aeat version   (also: aeat --version)

Shows the version of this CLI.
`

const helpAgentGuide = `Usage: aeat agent-guide

Prints the guide for AI agents: what aeat does, its commands, the errors and
what to tell the user, and the rules. It is the agent skill
aeat-notifications (SKILL.md). No call to the broker.
`

const helpBroker = `Usage: aeat broker run --config FILE

Runs the broker in the foreground. The service of the system runs it;
callers do not. SIGHUP reads the configuration again; SIGINT and SIGTERM
stop it.
`

const helpSetup = `Usage: sudo aeat setup [FLAGS]

Sets the broker up on this machine: checks the machine, imports the key of
the certificate into the TPM, where nobody can export it (a TPM that cannot
import it gets the key encrypted with the TPM as a systemd credential, as
before), starts the service, tests it with the AEAT, and deletes the .p12.
On a machine that is set up, it offers to renew the certificate, change the
callers, change how the key is authorized, or bring the binary and the
systemd units to this version. In a terminal it asks what the flags do not
say; without one it needs the flags. Passwords are read only from the
terminal.

On macOS the key goes into a keychain of the user _aeat in /var/db/aeat,
which only the aeat binary may use, and a LaunchDaemon runs the broker.
--no-tpm and --tpm-key are for Linux only; human approval needs a password
of 16 or more characters, because the keychain is a file that can be
guessed at offline.

  --cert FILE           The certificate (.p12 or .pfx). Best on /dev/shm.
  --here                You use aeat-cli on this machine.
  --dedicated --listen ADDRESS[:PORT]
                        You use aeat-cli on another machine: this one only keeps
                        the certificate. ADDRESS is where aeat-cli calls this
                        broker (port 7443 by default).
  --caller USER         A user who can call the broker. Repeat for more.
  --all-users           Every user of this machine can call it (lever 1 off).
  --comparecer off|on   Can callers open notifications? Default off.
  --certificates off|on Can callers request AEAT tax certificates in your
                        name? Default off. A saved answer is kept on re-runs.
  --approval agent|human
                        Who authorizes each use of the key. agent (default):
                        permanent, for programs and timers. human: a new aeat
                        password asked in a terminal at each use, of 12 or more
                        characters (16 on macOS); a program cannot use the key
                        alone. On Linux it needs the key in the TPM. On a
                        set-up machine it changes the model; in human mode it
                        asks the current password.
  --yes-delete-cert     Delete the .p12 after the test. Keep a master copy first.
  --no-tpm              Go on without a TPM.
  --accept-root-risk    Keep a caller who can become root without a password.
  --census-name NAME    The holder's name as the AEAT census has it, surnames
                        first. Without it, setup checks the name of the
                        certificate at the census (aeat declarations sends it).
  --update              After a new version of aeat is installed: write the
                        binary as a file of root and the systemd units of this
                        version, and restart the broker. Needs no certificate
                        file and takes no other flag of setup but
                        --certificates. It asks only the certificates
                        question, and only when no answer is saved yet.
  --tpm-key             Move the key of the certificate into the TPM, where
                        nobody can export it, and delete its encrypted copy.
                        Needs no certificate file and asks nothing. On any
                        failure the machine stays as it was.
  --lang es|en          The language of the screens.

To remove aeat from this machine: sudo aeat uninstall

Example:
  sudo aeat setup --cert /dev/shm/my-certificate.p12 --here --caller ana --comparecer off --yes-delete-cert
`

const helpConfig = `Usage: sudo aeat config set KEY VALUE

Changes the configuration of the broker of this machine. The broker reads
it again at once.

Keys:
  notifications.comparecer on|off  Can callers open notifications? Opening one
                                   is a legal act.
  certificates.request on|off      Can callers request AEAT tax certificates
                                   in your name? Off by default. At most 10
                                   requests a day. See aeat help certificates.
  trace on|off                     Keep each call to the AEAT in
                                   /var/lib/aeat-broker/trace, with the full
                                   NIF. Off by default. See aeat trace export.
  identity.census_name NAME        The holder's name as the census has it:
                                   surnames, then given name. declarations
                                   sends it with the NIF.
  nif_check on|off                 Can callers use aeat nif check? On by
                                   default.
  nif_check.per_hour N             NIF checks an hour, all callers together.
                                   Default 20.
  nif_check.per_day N              NIF checks a day, all callers together.
                                   Default 100.

Examples:
  sudo aeat config set notifications.comparecer on
  sudo aeat config set identity.census_name "ESPAÑOL ESPAÑOL MARIA"
`

const helpTrace = `Usage: sudo aeat trace export [--since TIME] [--out FOLDER]

Copies the SOAP trace of the broker (sudo aeat config set trace on) to a new
folder with a README.txt, and prints the folder. The files hold the full NIF
and are only for root: send them only to the AEAT support.

  --since TIME   Only the calls from TIME on: YYYY-MM-DD, YYYY-MM-DDTHH:MM
                 (local time) or RFC 3339. Default: every call.
  --out FOLDER   The new folder. Default: aeat-trace-TIME here.

Example:
  sudo aeat trace export --since 2026-12-11
`

const helpCallers = `Usage: sudo aeat callers COMMAND [ARGS]

Who can call the broker of this machine. The broker reads each change at once.

Commands:
  list                  Local users, other machines and waiting requests.
  add USER [--accept-root-risk]
                        USER can call the broker; it joins the group aeat and
                        must log in again. A user who can become root without
                        a password is refused, unless --accept-root-risk.
  remove NAME           A user, or another machine as list names it (HOST/USER).
  approve CODE          Approve the request that aeat connect printed.

Examples:
  sudo aeat callers add ana
  sudo aeat callers approve K7QF-2M9D
`

const helpUninstall = `Usage: sudo aeat uninstall [--yes]

Stops the broker and removes it from this machine: the encrypted
certificate, the units, the configuration, the group aeat and the binary. To
set aeat up again you need the master copy of the .p12.

  --yes   Do not ask. Without a terminal, uninstall needs it.
`

const helpUpdate = `Usage: sudo aeat update [--yes] [--channel stable|pre]
       sudo aeat update --version vX.Y.Z [--yes]
       sudo aeat update --from DIR [--yes]
       sudo aeat update --rollback [--yes]
       aeat update --check

Installs a newer release of aeat. It downloads the binary and SHA256SUMS
from the GitHub releases over HTTPS, checks the SHA-256, and changes
nothing when the check fails. It shows the release notes and asks. Then
it keeps the current binary as /usr/local/lib/aeat/aeat.previous,
installs the new one, updates the units and runs the self-test. When a
step fails, the previous binary comes back. It never touches the
configuration, the policy, the callers, the key or the approval. It
updates only an aeat that install.sh installed; for a package, use your
package manager.

On macOS the keychain lets only the aeat binary use the key. Before the
swap, the installed binary authorizes the new one; after it, the list
holds the new binary and aeat.previous, so --rollback keeps working.
With a password at each use, update asks it once.

  --check            Say whether a newer release exists. Needs no sudo.
  --version vX.Y.Z   Install this release, also an older one.
  --from DIR         Take aeat_<os>_<arch> and SHA256SUMS from a folder,
                     without network. Checks the SHA-256 only; root
                     chose the folder.
  --rollback         Put the previous binary back.
  --channel C        stable or pre; saved for this machine. The default
                     is pre when a pre-release is installed.
  --yes              Do not ask. Without a terminal, update needs it.

aeat looks for a new version at most once a day, and only aeat status and
aeat doctor go to the network for it. AEAT_NO_UPDATE_CHECK=1 turns the
look off for one user; sudo aeat config set update.check off for the
machine.

Example:
  sudo aeat update
`

const helpDoctor = `Usage: aeat doctor [--verbose]
       sudo aeat doctor [--verbose]

Checks this installation and changes nothing: systemd, the TPM, the disk,
the broker, the certificate, comparecer, the callers and their root risk,
and on a dedicated device the ways in from another machine. It says which
risks stay open. It lists only the problems and warnings, each with its fix.
Without sudo the checks that need root are skipped. It exits 0 when it could
run its checks.

On macOS it checks the LaunchDaemon, the user _aeat, the modes of
/var/db/aeat, that the binary is authorized in the keychain, FileVault,
SIP, and the callers in the group admin, who can sudo.

  --verbose  List every check, the role of this machine and its levers, and
             the raw error of a tool behind a failed check.

Example:
  sudo aeat doctor
`

const helpSecurity = `Usage: aeat security [--levers] [--root]

Explains how aeat protects the certificate, with a reference for each claim:
the TPM, why a caller cannot read the key, root and the group docker, what
comparecer means, and the risks that stay open. No call to the broker.
On macOS it explains the keychain instead of the TPM, and root through
the group admin.

  --levers   Only the security model: the base, the two levers, which of
             them this installation has. Also --palancas.
  --root     Only root and the group docker.

Example:
  aeat security --levers
`

const helpJSON = `JSON output (--json): the contract for programs

Every command prints one JSON object on standard output, and nothing else:
  {"v":1,"ok":true,"result":{...},"warnings":[...]}
  {"v":1,"ok":false,"error":{"code":"...","message":"...", ...}}
Field names are stable. Dates are YYYY-MM-DD, moments RFC 3339. NIFs are
always masked (•••••001R). error.message is in the language of the CLI; act
on error.code (aeat help errors). warnings: cert_expiring (code, message,
not_after, days_left) when the certificate expires in less than 30 days.
Help (aeat help, --help) is text, never JSON.

Item (notifications): {"id","type","state","subject","made_available",
  "holder","recipient","role","deadline":{"last_day","days_left"}}
  type: notification or communication. state: pending, rejected or accessed.
  role: T (holder) or A (authorized), omitted when the AEAT gives none.
  deadline: only for a notification in state pending or rejected; days_left
  is 0 on the last day and negative after it.

Results:
  notifications list        {"from","to","items":[item],"environment"}
                            environment: "preproduction" only in the AEAT
                            test environment.
  notifications check       {"pending","items":[item + "reason"]}
                            reason: new, expiring or seen (only with --all).
  notifications show        item
  notifications download    {"item","metadata","files":{"document","metadata",
                            "certificate"}}  files: absolute paths. metadata:
                            the private metadata, NIFs masked, when the AEAT
                            gives it.
  notifications comparecer  as download, with files.certificate.
  status                    {"version","environment","caller","comparecer",
                            "certificate":{"holder_name","holder","issuer",
                            "key_type","not_after","days_left"},
                            "approval":"agent|human"}  human: a password
                            at each use.
  lock                      {"forgotten"}  true: the broker kept a password
                            of this caller (--remember) and forgot it.
  policy                    {"comparecer","download":"opened_only",
                            "requests_per_minute","nif_check":"on|off",
                            "nif_checks_per_hour","nif_checks_per_day",
                            "verbs":[...]}
  nif check                 {"nif","result","census_name"}  nif: masked.
                            result: identified, not_identified or similar;
                            census_name: when the AEAT sends it (identified
                            or similar).
  declarations list         {"model","year","period","filings":[filing],
                            "environment"}  filing: {"model","year","period",
                            "filed_at","receipt","previous_receipt",
                            "file_number"}, oldest first. previous_receipt:
                            the filing it replaces. Never the CSV. model:
                            absent without --model (every model).
  declarations receipt      {"filing","file"}  file: absolute path of the PDF.
                            filing: as in list, with the model and year the
                            broker found.
  certificates request      {"type","code","reference","requested_at",
                            "office","csv","reused",
                            "status":"issued|pending","file"}
                            file: absolute path of the PDF; absent while
                            pending. csv: the secure verification code, when
                            the AEAT gives it. reused: true when the AEAT
                            gave the PDF of an earlier request of the day,
                            with no reference. A denial is the error
                            certificate_denied (id: the reference, the
                            message names the saved PDF) with this result
                            beside it: "status" and "result" are "denied".
  certificates download     as certificates request.
  certificates types        {"types":[{"name","code","help","flags":[{"flag",
                            "required","boolean","values","help"}]}]}
  connect                   {"state":"pending|approved","address","code",
                            "broker_fingerprint","caller_fingerprint",
                            "key_created","name","expires_at"}
  lang                      {"lang":"es|en","source":"flag|env|saved|default","file"}
  version                   {"version"}
  agent-guide               {"guide"}
  doctor                    {"role":"none|here|device|agent","levers":{"isolate",
                            "move"},"checks":[{"id","state","text","reason",
                            "fix","detail"}],"risks":[...],"failed","warnings"}
  security                  {"sections":[{"id","title","text":[...],"links":
                            [{"title","url"}]}],"installation":{"role",
                            "levers","comparecer"}}
  setup                     {"comparecer","all_users","local","remote"}
  callers list              {"all_users","local":[...],"remote":[{"name",
                            "fingerprint","approved"}],"pending":[...]}
  callers add               as callers list.
  callers remove            as callers list.
  callers approve           the request: {"code","host","user","address",
                            "fingerprint","requested_at","expires_at"}
  config set                {"KEY":"VALUE"}
  trace export              {"folder","files"}
  uninstall                 {"removed"}
  update                    {"from","to","changed","channel"}

status and doctor also carry "update": {"available","security"}, or null
when no newer release is known.

Full reference: docs/json-contract.md in the repository.
`

const helpErrorsIntro = `Error codes and exit codes

With --json, error.code is the code below and error.message explains it in
the language of the CLI. Optional error fields: id, caller, comparecer,
aeat_code, aeat_message, detail, retry_after_seconds, retry_at.

Exit  Code`

// errorMeanings is the one-line meaning of each error code, for aeat help
// errors. Every code of proto and of the admin commands needs one.
var errorMeanings = map[string]string{
	proto.CodeInvalidArgument:    "A bad command line or argument. Nothing reached the AEAT.",
	proto.CodeUnsupportedVersion: "The broker and the CLI speak different protocol versions.",
	proto.CodeNotCaller:          "This user or key cannot call the broker.",
	proto.CodeSessionNeedsGroup:  "The user is a caller; this session is older than its group. Start a new one: on macOS a new Terminal window, on Linux log out and log in again.",
	proto.CodeNotAdmin:           "The command needs root (sudo).",
	proto.CodeComparecerOff:      "comparecer is off on this broker. Nothing reached the AEAT.",
	proto.CodeApprovalRequired:   "The broker asks for a password at each use, and there is no terminal. Nothing reached the AEAT. An agent asks the person to run the command in their own terminal, never for the password.",
	proto.CodeApprovalWrong:      "The password was refused. Nothing reached the AEAT.",
	proto.CodeTPMLockedOut:       "Linux only: the TPM is locked after wrong passwords; retry_after_seconds says when to retry, when known. Nothing reached the AEAT.",
	proto.CodeNotOpened:          "download on a notification that is not opened. Nothing reached the AEAT.",
	proto.CodeAlreadyOpened:      "comparecer on a notification that is already opened.",
	proto.CodeNotNotification:    "comparecer on a communication: use download.",
	proto.CodeRateLimited:        "Too many requests; retry_after_seconds says when to retry.",
	proto.CodeNotFound:           "No such item, request, file or receipt (detail receipt_not_found: the AEAT has no PDF).",
	proto.CodeBrokerDown:         "The broker does not answer.",
	proto.CodeNotSetUp:           "No broker is configured for this user.",
	proto.CodeBrokerUntrusted:    "The remote broker showed another certificate than the one pinned.",
	proto.CodeAEATError:          "The AEAT answered with an error (aeat_code, aeat_message, detail).",
	proto.CodeAEATUnreachable:    "The AEAT did not answer (detail: timeout or network).",
	proto.CodeCertRejected:       "The AEAT refused the certificate, for example revoked.",
	proto.CodeInternal:           "A bug or an unexpected state.",
	proto.CodeCensusNameMismatch: "declarations: the AEAT did not take the census name; fix it with sudo aeat config set identity.census_name.",
	proto.CodeModelNotSupported:  "declarations list --model: the AEAT gives no filings of this model. Without --model it is not an error.",
	proto.CodeUnexpected:         "The AEAT answered in a shape the broker does not know (aeat_message).",
	proto.CodeNotInPreproduction: "The AEAT has no such service in pre-production. Nothing was sent.",
	proto.CodeNotAllowed:         "The broker policy turns this command off. Nothing reached the AEAT.",
	proto.CodeCertificatesRequestOff: "certificates request: certificate requests are off on this broker; " +
		"the administrator turns them on with sudo aeat config set certificates.request on. Nothing reached the AEAT.",
	proto.CodeCertificateDenied: "certificates: the AEAT denied the certificate, for example for debts. The PDF is saved first and has " +
		"the reason (aeat_message too, when a page said it). Do not request again.",
	proto.CodeCertificateRefused: "certificates request: the AEAT answered with a message in place of the page to sign " +
		"(aeat_message), for example no return for that year. Nothing was sent and it does not count against the daily limit.",
	proto.CodeUnexpectedPage: "certificates: a Sede page was not as the broker knows it, so it stopped (aeat_message). " +
		"step: form or review, nothing was sent; answer, status or collect, the AEAT has the request.",
	setup.CodeDeclined:    "Admin commands: the person answered no. Nothing changed.",
	setup.CodeInterrupted: "Admin commands: Ctrl-C at a question.",
	setup.CodeInvalidRelease: "update: no such release, or the release is not newer than the installed version. " +
		"Nothing changed.",
	setup.CodeUnverified: "update: the download failed its hash or version check. " +
		"Nothing changed and nothing unverified stays on disk.",
	setup.CodeRolledBack: "update: a step after the install failed; the previous binary is back and running.",
	setup.CodeNotAuthorized: "update on macOS: the installed binary may not use the key in the keychain, so it cannot " +
		"authorize the new one. Nothing changed; the message names the fix (update --rollback or setup --cert FILE).",
}

// Exit codes that are not errors.
const (
	helpExitOK  = "Success."
	helpExitNew = "notifications check: new or expiring items (a success)."
	// helpCodeWidth fits the longest code, not_available_in_preproduction.
	helpCodeWidth = 30
)

// errorsLine is one line of aeat help errors.
func errorsLine(b *strings.Builder, exit int, code, meaning string) {
	fmt.Fprintf(b, "%-5d %-*s %s\n", exit, helpCodeWidth, code, meaning)
}

// errorsHelp lists every error code with its exit code, from the code.
func errorsHelp() string {
	codes := slices.Concat(proto.Codes(), slices.Collect(maps.Keys(adminExit)))
	slices.SortFunc(codes, func(a, b string) int {
		return cmp.Or(cmp.Compare(exitCode(a), exitCode(b)), strings.Compare(a, b))
	})
	var b strings.Builder
	b.WriteString(helpErrorsIntro + "\n")
	errorsLine(&b, proto.ExitOK, "-", helpExitOK)
	newWritten := false
	for _, c := range codes {
		if !newWritten && exitCode(c) > proto.ExitNew {
			errorsLine(&b, proto.ExitNew, "-", helpExitNew)
			newWritten = true
		}
		errorsLine(&b, exitCode(c), c, errorMeanings[c])
	}
	if !newWritten {
		errorsLine(&b, proto.ExitNew, "-", helpExitNew)
	}
	return b.String()
}

// helpTopics are the texts of aeat help TOPIC that are not commands.
var helpTopics = map[string]func() string{
	topicJSON:   func() string { return helpJSON },
	topicErrors: errorsHelp,
}
