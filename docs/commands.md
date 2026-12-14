# aeat commands

`aeat` works with the AEAT (the Spanish tax agency) with your digital certificate. The certificate stays inside a separate service, `aeat-broker`. `aeat` asks the broker to do a fixed set of things. Neither you nor any program that uses `aeat` ever gets the key.

There are two kinds of commands:

- **Everyday commands** run as a normal user. People and agents use them.
- **Administration commands** run with `sudo`. Only the owner of the machine uses them.

Every command accepts `--json` (a stable output for scripts and agents) and `--lang es|en`. The output is in Spanish by default. `aeat help COMMAND` shows the usage of each command.

## At a glance

| Command | What it does | Legal effect |
|---|---|---|
| `aeat notifications list` | List your notifications and communications | No |
| `aeat notifications check` | Report what is new or about to expire | No |
| `aeat notifications show ID` | Show the data of one item | No |
| `aeat notifications download ID` | Save a communication, or a notification you already opened | No |
| `aeat notifications comparecer ID` | Open a notification | **Yes**. Off by default |
| `aeat declarations list --year Y` | List the tax returns you filed | No |
| `aeat declarations receipt RECEIPT` | Save the receipt PDF of a tax return | No |
| `aeat nif check NIF NAME` | Check that a NIF and a name go together | No |
| `aeat certificates request TYPE` | Request a tax certificate and save its PDF | **Yes**: the AEAT records it. Off by default |
| `aeat certificates download REF` | Save the PDF of an earlier request | No |
| `aeat status` | The broker and the certificate | No |
| `aeat policy` | What you can do | No |
| `aeat doctor` | Check the installation and its risks | No |

## Notifications

Notifications and communications from the AEAT, for the last 90 days at most.

```sh
aeat notifications list --pending
```

```
4 elementos · 2 sep – 1 dic 2026

id             tipo          estado     puesta  último día        asunto
0000000000005  comunicación  pendiente  12 oct  -                 Comunicacion anulada de prueba
0000000000002  notificación  rechazada  16 nov  26 nov · vencido  Liquidacion provisional de prueba
0000000000004  comunicación  pendiente  26 nov  -                 Comunicacion informativa de prueba
0000000000001  notificación  pendiente  29 nov  9 dic · 8 días    Requerimiento de prueba
```

- `list [--pending] [--type n|c|all] [--from D] [--to D]`: the items and their state. A notification is **pending** for 10 calendar days. After that, by law, it counts as **rejected**. You can still open it.
- `check [--all]`: only the items it did not report before and, one more time, a notification with 3 days or less left. It exits with code 10 when there is something to report, so a scheduler can react to it.
- `show ID`: the public data of one item. It does not open it.
- `download ID [--out DIR]`: saves the PDF of a communication, or of a notification that is already open. Downloading a communication marks it as accessed at the AEAT.
- `comparecer ID [--out DIR]`: opens a notification and saves it with its certificate of access.

> **Opening a notification is a legal act.** The notification counts as served and its deadlines start. `comparecer` is off until the administrator turns it on with `sudo aeat config set notifications.comparecer on`.

## Declarations

The tax returns you filed, by year. Read-only.

```sh
aeat declarations list --year 2025
aeat declarations receipt 1002025000022 --out ~/Documents
```

```
3 declaraciones · 2025

modelo  periodo  presentada    justificante   sustituye a
111     4T       20 ene 10:00  5002025000014  -
100     0A       10 may 18:20  1002025000011  -
100     0A       2 jun 11:05   1002025000022  1002025000011
```

- `list --year Y [--model M] [--period P]`: one row per filing. `--period` is `01`–`12`, `1T`–`4T` or `0A` (the whole year).
- `receipt RECEIPT [--year Y] [--out DIR]`: saves the PDF as `YEAR-PERIOD-MODEL-RECEIPT.pdf`.

## NIF check

Asks the AEAT census whether a NIF and a name go together. Use it for one person or company you deal with, never in bulk.

```sh
aeat nif check 00000002W "PRUEBA PRUEBA MARIA"
```

```
✓ Identificado · •••••002W
  En el censo  PRUEBA PRUEBA MARIA
  La AEAT compara el nombre de forma aproximada.
```

The result is `identified`, `similar` or `not_identified`. The AEAT compares names approximately: it accepts both name orders and small typos. The broker allows 20 checks an hour and 100 a day for all callers together.

## Certificates

Tax certificates in your own name, requested at the AEAT Sede. The PDF is saved in the folder you choose.

```sh
aeat certificates request corriente --out ~/certificados
aeat certificates request irpf --year 2025
aeat certificates types
```

```
✓ Certificado censal · G313
  Referencia  20267000001
  ./censal-20261212-20267000001.pdf
```

| Type | Certificate | Flags |
|---|---|---|
| `corriente` | Up to date with tax obligations | `[--purpose generico\|sector-publico\|subvenciones\|transporte\|extranjeria]` |
| `irpf` | Income tax return of a year | `--year Y` |
| `residencia` | Tax residence in Spain, for a tax treaty | `--country C [--model general\|directive]` |
| `censal` | Census status: identity, address, activities | `[--model general\|reseller]` |
| `iae` | Tax on economic activities of a year | `--year Y` |
| `iva` | VAT returns of a year | `--year Y` |
| `autoliquidaciones` | Periodic self-assessments of a year | `--year Y` |
| `ingresos` | Payments made in a year | `--year Y` |
| `resumen-190` | Annual withholding summary (model 190) | `--year Y [--no-recipients]` |
| `sujeto-pasivo-iva` | VAT taxable person in an activity | `--epigrafe E --section S` |
| `roi` | Registration in the intra-EU operators register | `[--history]` |
| `contratistas` | Contractors and subcontractors | `--contractor-nif NIF` |
| `arrendadores` | Withholding exemption for landlords | none |

- A request can end in four ways:
  - **Issued:** the PDF is saved.
  - **Pending:** the command exits 0 with a reference, and `aeat certificates download REF` gets the PDF later.
  - **Denied:** the AEAT registers the request and answers no, for example because of debts or missing data. The PDF is saved with `-denegado` in its name, the reason is in it, and the command fails (exit 6, `certificate_denied`). `aeat` reads the PDF to tell it apart, because the AEAT can give a denial the same status as a certificate. `download` gives the same answer.
  - **Refused:** the AEAT answers with a message before anything is signed, for example `No consta declaración.` Nothing is sent, the request does not count for the day, and the command fails with that message (exit 6, `certificate_refused`).

```
✗ La AEAT ha denegado el certificado arrendadores · referencia 20267000001
  El motivo está en el PDF: ./certificados/arrendadores-20261213-20267000001-denegado.pdf
```
- When you ask for the same certificate twice on the same day, the AEAT does not make a new request. It gives the one it issued earlier, and `aeat` saves that PDF.

> **A request is an act in your name, and the AEAT records it.** Requests are off until the administrator runs `sudo aeat config set certificates.request on`. The broker allows 10 requests a day. A denied request counts; a refused one does not. `download` does not count.

## A password on each use

When the administrator chose **password on each use** (`sudo aeat setup --approval human`), every command that calls the AEAT asks for the aeat password in your terminal: `notifications list|check|show|download|comparecer`, `declarations`, `nif check` and `certificates request|download`. `status`, `policy`, `doctor`, `version` and `help` never ask.

```sh
aeat notifications list --remember 15m
aeat lock
```

- The password is read only from the terminal, never from an argument, a variable or stdin, and the prompt names the verb and target. Without a terminal the command fails with `approval_required` before any call. This stops a program only when it runs under a different account from the one where you type the password; under the same account it stops mistakes, not a hostile program. A wrong password is `approval_wrong`; the broker counts wrong passwords per caller, backs off with `rate_limited`, and stops before the TPM reaches hardware lockout (`tpm_locked_out`). All of these exit with 3 and nothing reaches the AEAT.
- On macOS the password derives the keychain password using PBKDF2 with a per-install salt, and unlocks the keychain for that one call. It has at least 16 characters, because there is no TPM to lock after wrong ones: whoever copies the keychain file can guess offline. There is no `tpm_locked_out`.
- `--remember DURATION` (at most `1h`): the broker keeps the password in its memory for your user until then, opening the key to every program of your account. Root can read it there.
- `aeat lock`: the broker forgets your remembered password now.
- An agent that gets `approval_required` asks you to run the command in your own terminal. It never asks for the password.

## The broker and your installation

- `aeat status`: the broker version, the environment, who you are for the broker, how the key is authorized, the switches and the certificate (holder, masked NIF, issuer, expiry). It does not call the AEAT.
- `aeat policy`: what the broker lets you do, and its limits.
- `aeat doctor [--verbose]`: checks the installation and shows only the problems, each with its fix. Run it with `sudo` to include the checks that need root.
- `aeat security [--levers] [--root]`: how `aeat` protects the certificate, with a reference for each claim.
- `aeat connect ADDRESS`: asks a broker on another device for access. It prints a code that the administrator approves on that device.
- `aeat lang [es|en]`: shows or saves the language of the output.
- `aeat version`: the version of the CLI.

```
Broker en marcha · v0.1.0-pre.11 · desarrollo (AEAT falsa)

Certificado   APELLIDO NOMBRE · •••••001R
              AC PRUEBAS FAKE AEAT · RSA 2048 · caduca el 12 dic 2027 (365 días)
Comparecer    no
Certificados  no
```

## Administration (sudo)

| Command | What it does |
|---|---|
| `sudo aeat setup --cert FILE` | Set up the broker. It imports a copy of the key into the TPM, and nobody can export that copy. Your `.p12` is still a full copy; setup starts the service, tests it with the AEAT and deletes the `.p12`. A TPM that cannot import the key gets it encrypted with the TPM, and setup says so |
| `sudo aeat setup --approval agent\|human` | Choose who authorizes each use of the key: `agent` (default) signs without asking, for programs and timers; `human` asks a new aeat password at each use. On a set-up machine it changes the model without the `.p12` |
| `sudo aeat setup --tpm-key` | On a machine set up before the key went into the TPM: move it there and delete the encrypted copy. Needs no `.p12`; on any failure nothing changes |
| `sudo aeat update` | Install the newest release: download over HTTPS, check its SHA-256, show its notes, ask, install, update the service and run the self-test. See [Updates](#updates) |
| `sudo aeat setup --update` | Update the service to the installed binary and restart the broker. `aeat update` runs it for you |
| `sudo aeat config set KEY VALUE` | Change a switch or a limit. The broker applies it at once |
| `sudo aeat callers list\|add\|remove\|approve` | Choose who can call the broker |
| `sudo aeat trace export` | Copy the log of calls to the AEAT, for AEAT support. It holds the full NIF |
| `sudo aeat uninstall` | Remove the broker and the encrypted certificate |

Configuration keys:

| Key | Default | Meaning |
|---|---|---|
| `notifications.comparecer` | `off` | Callers can open notifications |
| `certificates.request` | `off` | Callers can request certificates in your name |
| `nif_check` | `on` | Callers can use `aeat nif check` |
| `nif_check.per_hour`, `nif_check.per_day` | `20`, `100` | NIF check limits for all callers together |
| `identity.census_name` | — | Your name as the census has it, when it differs from the certificate |
| `trace` | `off` | Keep every call to the AEAT for support |
| `update.check` | `on` | Look once a day for a new version of aeat, for every user of this machine |

> **Keep a master copy of your `.p12` somewhere else before you run setup.** Setup deletes the file, and the key in the TPM (or its encrypted copy) works only on this machine.

### On macOS

The same commands and output, with the key in a keychain file of the user `_aeat` in `/var/db/aeat` (excluded from Time Machine) instead of the TPM, and a LaunchDaemon (`io.github.uesteibar.aeat-broker`, without a sandbox) instead of systemd. Its access list names `/usr/local/bin/aeat` (root and `_aeat` can change it). In permanent mode the keychain password sits beside the keychain in `/var/db/aeat`, so root or a copy of `/var/db/aeat` can take the key (equivalent to Linux `--no-tpm`). The log is `/var/db/aeat/broker.log`, with the same redaction.

- `--no-tpm` and `--tpm-key` are for Linux only; setup says so in one line.
- `sudo aeat doctor` checks the LaunchDaemon, the user `_aeat`, the modes of `/var/db/aeat`, that the binary is authorized in the keychain, FileVault and SIP, and counts the callers in the group `admin` as able to become root. The group `docker` is not root on macOS: Docker Desktop runs containers in a VM.
- A binary copied by hand over `/usr/local/bin/aeat` cannot use the key. The broker and `doctor` say "este binario no está autorizado en el llavero" with the fix: `sudo aeat update --rollback` when the previous binary is still authorized, otherwise `sudo aeat setup --cert FILE` with the master copy.

## Updates

`aeat status` and `aeat doctor` tell you when a new version is out:

```
! Hay una versión nueva: v0.2.0  → sudo aeat update
```

They ask GitHub at most once a day, as your own user, with a 2-second limit. Under `sudo` they ask on every run and keep no cache. The answer waits in `$XDG_CACHE_HOME/aeat/update.json` (by default `~/.cache/aeat/update.json`, mode 0600). A failed check waits a day too, and says nothing. No other command goes to the network for it, and the broker never does: it calls only the AEAT. A release whose notes carry the line `Security: yes` is told after every command, on standard error, never in the `--json` output.

To turn the check off: `AEAT_NO_UPDATE_CHECK=1` for one user, or `sudo aeat config set update.check off` for the machine.

| Command | What it does |
|---|---|
| `aeat update --check` | Say whether a newer release exists. Needs no sudo |
| `sudo aeat update` | Install the newest release of the channel |
| `sudo aeat update --version vX.Y.Z` | Install this release, also an older one |
| `sudo aeat update --from DIR` | Install from a folder with `aeat_<os>_<arch>` (`linux` or `darwin`) and `SHA256SUMS`, without network. Checks SHA-256 only; root chose the folder |
| `sudo aeat update --rollback` | Put back the version before the last update |
| `sudo aeat update --channel stable\|pre` | Choose the channel and keep the choice. A machine with a pre-release starts on `pre` |
| `--yes` | Do not ask. Without a terminal, update needs it |

`sudo aeat update` downloads from GitHub over HTTPS only, with a size limit. It checks the SHA-256 of the binary against `SHA256SUMS` before it writes anything. When the check fails it says why in one line, changes nothing and exits with an error. Then it shows the first lines of the release notes and `v0.1.0 → v0.2.0`, and asks `¿Actualizar?` with No as the default. It keeps the current binary as `/usr/local/lib/aeat/aeat.previous`, puts the new one in place, runs `setup --update` and the self-test. If any step fails, the previous binary comes back. It never touches the configuration, the policy, the callers, the key or the approval.

It updates only `/usr/local/bin/aeat`, and only when root alone can change that file, its folders and `/usr/local/lib/aeat`. Otherwise it changes nothing and says why. `install.sh` writes `install.sh` into `/usr/local/lib/aeat/installed-by`. That marker only picks the message: without it, aeat says `→ actualiza con tu gestor de paquetes`.

On macOS the access list of the key lets the installed binary use it without a prompt. Before the swap, `aeat update` has the installed binary add the new one to the key's access list; after the self-test, the list holds the new binary and `aeat.previous`, so `--rollback` keeps working. `--rollback` keeps the binary it replaces as `aeat.previous` only when that binary may use the key; otherwise it removes it, and the list holds only the binary that comes back. With a password on each use, update and `--rollback` ask for it once, and refuse without a terminal.

Updating needs `sudo`: a program without it cannot update aeat.

## For scripts and agents

- `--json` gives the same data in a stable shape. `aeat help json` describes it.
- Errors have a code and an exit code. `aeat help errors` lists them all:

| Exit | Meaning |
|---|---|
| 0 | Success (also `pending` certificates) |
| 2 | Bad command line. Nothing reached the AEAT |
| 3 | Not allowed: a switch is off, a limit was reached, you are not a caller, or the password on each use is missing, wrong or locked out |
| 4 | Not found |
| 5 | The broker does not answer, or is not set up |
| 6 | The AEAT answered with an error, or did not answer |
| 10 | `notifications check`: there is something to report |

- An agent reads `aeat agent-guide` first. It says what the agent may do on its own and what it must ask you first.
