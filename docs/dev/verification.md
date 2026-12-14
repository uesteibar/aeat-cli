# Verification

This page says how to run each check of the repository, what each one
proves, and what it does not prove. The short version: every check here runs
against code of this repository, and none of them talks to the AEAT. A fake
AEAT is a model of what we read in the documents. It is not the AEAT.

All recipes run Go through mise, so the Go version is the one in `mise.toml`.
Run `just setup` once on a new machine.

## The recipes

| Recipe | What it runs | Network |
| --- | --- | --- |
| `just check` | gofmt, `go vet` (also with the `e2e` tag), every unit test with the race detector, shellcheck | none |
| `just build` | a static `dist/aeat` (`CGO_ENABLED=0`, `-trimpath`, version from `git describe`, `dev` without git), then `dist/aeat --version` | none |
| `just verify` | `check`, `build`, the end-to-end test, `just scenario all` and, when Docker answers, `just system all`, with a record in `.verify/` | loopback only; Docker containers |
| `just fake` | the fake AEAT in the foreground, for manual tries | loopback only |
| `just up`, `cli`, `approve`, `down` | a development instance: the fake AEAT and a broker in development mode, as processes | loopback only |
| `just scenario NAME...` or `all` | the real CLI against a fresh instance for each scenario, with a transcript | loopback only |
| `just system NAME...` or `all` | the install, setup, update and uninstall as root in Docker containers with systemd and a simulated TPM, against the fake AEAT | Docker, loopback in each container |
| `just vectors` | downloads the public FNMT test certificates into `.dev/vectors/` | the FNMT web site |
| `just contract-preprod` | the read-only contract check | AEAT pre-production, by hand |

### just check

Run it before every commit. It must be green on every commit.

```
just check
```

It ends with `shellcheck: ok`, or says that shellcheck is not installed. A
failure prints the file or the test and exits non-zero.

Some p12 tests use `openssl` to make legacy PKCS#12 files. Without `openssl`
they are skipped, and `go test -v` says so. Some p12 and contract tests read
the FNMT certificates in `.dev/vectors/`. Without them they are skipped too.
Run `just vectors` once to include them.

### just verify

```
just verify
```

It runs five steps and goes on after a failed step, so one run shows every
failure:

1. `just check`;
2. `just build`;
3. `go test -tags e2e -count=1 -v ./test/e2e`;
4. `just scenario all`;
5. `just system all`, only when `docker info` answers. Without Docker the
   step is skipped, does not fail the run, and the summary says why.

It writes `.verify/<UTC time>-<short revision>/`:

- `summary.md`: the result, the revision, the dirty flag, the Go version and
  one row for each step, with its command, exit code and seconds;
- `manifest.json`: the same data for programs;
- `check.log`, `build.log`, `e2e.log`, `scenario.log`, `system.log`: the
  output of each step. `scenario.log` holds the whole transcript of the scenarios.

It exits 0 only when every step passed. Commit before you run it when the
record must name a clean revision: `"dirty": true` means the working tree had
changes, untracked files included.

### just fake

```
just fake
just fake --scenario my-scenario.json
```

It starts the fake AEAT on free loopback ports and prints its service URL,
its control URL, the path of its manifest (`.dev/fake/manifest.json`) and its
clock. It prints one line for each call, with masked NIFs. Ctrl-C stops it
and removes the manifest.

The manifest names the test CA and four client certificates (`rsa`, `ecdsa`,
`revoked`, `expired`), made for this run. The control URL is plain HTTP on
loopback:

- `POST /clock` with `{"now": "<RFC 3339 time>"}` sets the clock of the fake;
- `POST /scenario` with a scenario JSON replaces the data and resets the
  clock to the scenario's;
- `GET /calls` lists the calls, `DELETE /calls` clears them;
- `POST /faults` with `{"operation", "kind", "delay", "code", "count"}` adds
  a fault (`delay`, `no_answer`, `http_500`, `malformed`, or `code` with a
  documented error code of Consulta or Acceso that the fake has a text for),
  `DELETE /faults` clears them.

`docs/aeat-contract.md` lists the choices the fake makes where the AEAT
documents are silent.

### Development instances: just up, cli, approve, down

```
just up --id demo --comparecer on
just cli demo -- notifications list --pending
just cli demo -- connect 127.0.0.1:PORT --no-wait
just approve demo            # list the pending enrollment requests
just approve demo ABCD-EFGH  # approve one, as sudo aeat callers approve does
just down demo               # --keep keeps the files
```

`just up` builds `aeat` and `aeat-fake` of the working tree into
`.dev/instances/<id>/bin/` and starts two processes, both as your user:

- the fake AEAT on free loopback ports, with a test PKI made for this run;
- `aeat broker run` with a configuration of its own in the instance
  directory: `environment = "dev"`, the identity of a client of the fake
  (`--identity rsa`, `ecdsa` or `revoked`), the socket and the admin socket
  in the instance directory, and a network listener on a free loopback port
  with its own server key (`--no-network` leaves it out).

Options: `--id` (default: 6 random hex digits), `--comparecer on|off`
(default off), `--rate N` (requests per minute), `--identity`,
`--no-network`. `manifest.json` names the revision, the dirty flag, the
ports, the sockets, the configuration, and the PID and command line of each
process. The broker writes its audit log to `audit.log` and its errors to
`broker.log`; the fake logs its calls to `fake.log`, with masked NIFs.

`just cli <id> -- ARGS` runs the `aeat` of the instance with
`AEAT_CONFIG_DIR` set to the instance's client directory, so it talks to the
socket of that instance only, and passes the exit code through.

`just down <id>` signals only the PIDs of the manifest, and only while each
PID still runs a command line inside the instance directory. Two instances
share nothing: each has its own ports, sockets, PKI and configuration.

### just scenario

```
just scenario all
just scenario comparecer-on mitm
```

It builds `aeat` and `aeat-fake` once into
`.dev/scenarios/<UTC time>-<short revision>/bin/`. Each scenario starts a
fresh instance (the same code as `just up`), runs the real `aeat` binary as
separate processes with a fresh `HOME`, and checks the exit code, the JSON
answer, the files written, and the call log of the fake. Every refusal is
proven with that log: no Acceso, or no call at all. The fake is driven
through its control URL to add faults.

The transcript goes to standard output and to `transcript.md` in the run
directory. It shows each command, its standard output and standard error,
its exit code, what the fake logged, and each check. Paths, the user name
and the host name are replaced with placeholders. A passed scenario removes
its instance; a failed one keeps the instance and its files and names them
at the end. The command exits 1 when a scenario fails.

The scenarios: `list`, `show`, `download-communication`, `download-opened`,
`download-not-opened`, `comparecer-off`, `comparecer-on`, `check`,
`not-caller`, `remote-enrollment`, `remote-unknown-key`, `mitm`,
`rate-limit`, `aeat-07`, `aeat-08`, `cert-revoked`, `aeat-timeout`,
`no-broker`, `isolation`, `declarations-list`, `declarations-census-name`,
`declarations-receipt`, `nif-check`, `nif-check-limits`, `preprod-runbook`:
25 in all.

`preprod-runbook` runs the sequence of a manual session against the AEAT
test environment (pre-production) on a batch of 10 notifications and 10
communications, and checks each result that session expects.

### just contract-preprod

Run it against pre-production only by hand. It calls
Consulta, Autorizados, ConsultaExt (model 100, year 2025) and VNifV2, seven
requests one second apart, with the FNMT test certificates. VNifV2 passes
only with the 404 fault: the service is off in pre-production.
ConsultaExt passes with a list, or with the census name or model error
texts we know; `--census-name NAME` sets the name it sends (default: the
name in the certificate). Its client type has no Acceso and no receipt.
Without `AEAT_CONTRACT_PREPROD=yes` it refuses and exits 3.

To try it without the AEAT, start `just fake` in another terminal and point
the check at it. The variable is not needed then:

```
just contract-preprod --fake-manifest .dev/fake/manifest.json
```

## What each layer proves

### Unit tests (`just check`)

They prove:

- `internal/soap` writes the requests of the three services and reads every
  response code, the SOAP fault, the pagination key and the base64
  documents. The fixtures come from the examples of the official document
  and the XSD, with fictitious values.
- `internal/p12` loads PKCS#12 files in the modern and legacy encodings and
  in BER, and returns a distinct error for each problem: wrong password, no
  private key, not yet valid, expired, and unsupported (which also covers a
  file where no certificate matches the key).
- `internal/aeat` makes mutual TLS calls with RSA and ECDSA client
  certificates, never uses a proxy from the environment, accepts only the
  known hosts in production and pre-production and only loopback in `dev`,
  and maps every failure to a stable code.
- `internal/fakeaeat` behaves as `docs/aeat-contract.md` says, through the
  real client.
- `internal/contract` makes only read calls and fails when the contract does
  not hold.
- `internal/config` refuses unknown keys, wrong types and values outside
  their set, and writes the file atomically.
- `internal/broker` serves each verb through a real socket against the fake:
  the caller list, the policy (download of opened items only, the
  comparecer switch), the rate limit, the audit log, the enrollment requests
  and their approval, the network listener with mutual TLS, and the mapping
  of every AEAT failure to the contract.
- `internal/client` finds the broker (`broker.toml`, `connect.toml`, the
  system socket), pins the broker key at the first contact, and computes the
  same request code as the broker.
- `internal/cli` and `internal/i18n`: every command in Spanish and English,
  `--json` with one response on standard output, the exit codes, and files
  written with mode 0600 and never overwritten.

They do not prove that the AEAT behaves like the fake. Each test of the
client runs against a test server or the fake.

### The end-to-end test (`just verify`)

It builds `cmd/aeat-fake`, starts it as a separate process, reads the
manifest it writes, and drives it with the `internal/aeat` client. It proves
that:

- a Consulta with the RSA and with the ECDSA certificate succeeds;
- an Acceso C returns both documents, and a second C gets code 03;
- the revoked certificate gets the HTTP 401 fault `certificate_revoked`;
- the expired certificate is refused by the p12 loader, and fails in the TLS
  handshake when it is forced through;
- the call log of the fake holds masked NIFs only;
- the client refuses a `dev` endpoint that is not loopback, or not HTTPS;
- the fake stops on SIGINT and removes its manifest.

It does not prove anything about the real services: their certificates,
their host names, their timing, their exact faults, or their data.

### The scenarios (`just scenario all`, in `just verify`)

They run the real `aeat` binary, as a broker and as a CLI, as separate
processes of your user, over the Unix socket and over mutual TLS on
loopback. They prove, against the fake:

- list and show, with items in the three states and their deadlines;
- download of a communication and of an opened notification, files mode
  0600, never overwritten;
- download of a notification that is not opened is refused with no Acceso;
- comparecer is refused with no call at all while the switch is off; with it
  on, it opens a notification once, refuses a second time, and explains the
  AEAT's code 03;
- a local user outside the list of callers, a remote key the broker does not
  know, and a machine in the middle (the request codes differ) are refused
  with no call to the AEAT;
- a remote caller enrolled with a request code and approved through the
  admin socket reaches the AEAT, and the audit log names it;
- the rate limit refuses before the AEAT;
- the AEAT's 07 and 08, a revoked certificate (401 fault) and a timeout
  reach the CLI as stable codes with the right exit codes;
- no broker set up, a broker that is down, and two instances side by side;
- the filings of a year, a period or a model with no CSV in the output, a
  census name the AEAT does not take, and receipts saved by number alone;
- the NIF check: identified, similar, not identified, its hourly limit and
  the switch that turns it off.

They do not prove the system setup: the system user, systemd units, the
socket in `/run`, file ownership, or `sudo`. Those run in Docker containers
with `just system`. The approval in the scenarios calls the admin socket
directly, as `sudo aeat callers approve` does.

### The system scenarios (`just system all`, in `just verify` when Docker answers)

There are 27. Each one starts its own containers with systemd, a simulated
TPM and the fake AEAT, and runs the real binary as root there: the
one-line install, setup and its roll backs, the callers and their root
risks, a dedicated device with remote callers, updates and roll backs,
the key in the TPM, a password at each use, and uninstall. Transcripts go
to `.verify/system/<UTC time>-<short revision>/`.

They do not prove a real TPM chip, a real distribution other than the
image, or macOS.

### The build (`just build`)

It proves that the command builds without cgo into one static file and
reports the version from git. It does not prove that the file runs on other
systems than the one that built it.

### The contract check (`just contract-preprod`)

Against the fake it proves only that the tool works. Against pre-production
it is the one check that meets the AEAT. It shows that the requests parse,
that the answers have the documented shape and codes, that a revoked
FNMT certificate gets the 401 fault, and that VNifV2 is still off there.
Pre-production is not production, and
the test accounts have no real notifications. So it says nothing about the
data of a real person, and nothing about Acceso, which it never calls.

## What no check here proves

- That production behaves like pre-production or like the fake.
- The behavior of Acceso on the real services, the ten-day rule there, or the
  real PDF documents.
- Timeouts and slow answers beyond what the fake's delay faults cover.
- That a real certificate of a person works. Real certificates are never used
  in this repository.
