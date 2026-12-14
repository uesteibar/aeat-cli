# JSON contract

This is the contract between the `aeat` CLI, the broker and the programs that read the output of `aeat ... --json`. The code is `internal/proto`. Field names are stable; a change that breaks them needs a new protocol version.

There are two layers with the same shape:

1. **The wire protocol** between the CLI and the broker: one JSON request and one JSON response for each connection, over the Unix socket, the admin socket or the network listener (TLS 1.3 with a client certificate).
2. **The output of `--json`**: the CLI prints the response of the broker as one JSON object on standard output. It changes four things: `error.message` and `warnings[].message` are in the language of the CLI, `download` and `comparecer` give the paths of the files they wrote instead of the PDF bytes, and errors that happen before a broker answers (`broker_down`, `not_set_up`, `broker_untrusted`, usage errors) have the same shape. Standard output holds that one object and nothing else, also on errors; the exit code is in the table under [Errors](#errors).

Dates are ISO 8601: `YYYY-MM-DD` for days, RFC 3339 for moments. NIFs are always masked (`•••••001R`).

## Request

```json
{"v": 1, "verb": "notifications.list", "args": {"pending": true}}
```

| Field | Type | Rule |
|---|---|---|
| `v` | integer | Protocol version. Only `1`. Another value gives `unsupported_version`. |
| `verb` | string | One of the verbs below. |
| `args` | object | The arguments of the verb. Optional when the verb has none. |
| `approval` | object | Optional. Only for a broker with a password on each use (`status` `approval` `human`): `password` (string, the aeat password) and `remember_seconds` (integer from 0 to 3600; 0 or absent: this call only). The CLI reads the password from the terminal, never from an argument, the environment or stdin. |

A broker with a password on each use needs `approval` for every verb that signs with the key: the verbs that call the AEAT (`notifications.*`, `declarations.*`, `nif.check`, `certificates.*`, and `admin.selftest`, `admin.census_name`). Without it, and with no password remembered for this caller, the answer is `approval_required`. With it, the broker signs once in the TPM before any call to the AEAT: a wrong password is `approval_wrong`, a locked TPM `tpm_locked_out`. The broker uses the password for that call only, unless `remember_seconds` keeps it in its memory for this caller until then. Other verbs ignore `approval`, and a broker with permanent authorization ignores it everywhere.

Unknown fields, at any level, give `invalid_argument`. A request is at most 64 KiB. Data after the JSON value is an error.

The client sends the request and then closes its side for writing (a half-close: `shutdown(SHUT_WR)`, or `close_notify` over TLS). The broker reads up to the end, answers with one response and closes the connection. A client has 10 seconds to send its request.

While a verb runs, the broker writes one space every second before the response, to learn whether the client is still there; a JSON reader skips them. When such a write fails (the client closed the connection, or gave up), the broker stops the verb and asks the AEAT for nothing more. An open (`notifications.comparecer`) that the broker already sent to the AEAT runs to its end, so the broker knows whether the notification counts as served.

## Response

```json
{"v": 1, "ok": true, "result": {}, "warnings": []}
{"v": 1, "ok": false, "error": {"code": "not_opened", "message": "…"}}
```

| Field | Type | Meaning |
|---|---|---|
| `v` | integer | Protocol version, `1`. |
| `ok` | boolean | `true`: `result` is set. `false`: `error` is set. |
| `result` | object | The result of the verb. |
| `error` | object | See [Errors](#errors). |
| `warnings` | array | Optional. Each one has `code` and `message`. Today only `cert_expiring` (below). |

### Warning `cert_expiring`

Added to every response to a known caller when the certificate of the broker expires in less than 30 days, or has expired. In text mode the CLI prints it as the last line of standard error, after any error, starting with `! `. With `--json` it stays in `warnings`, with `message` in the language of the CLI.

```json
{"code": "cert_expiring", "message": "Your certificate expires on 30 Oct 2028 (21 days). Renew it, then: sudo aeat setup", "not_after": "2028-10-30", "days_left": 21}
```

## Verbs

Every allowed caller can use every verb of this section. `notifications.comparecer` runs only when the switch is on.

### `notifications.list`

CLI: `aeat notifications list [--pending] [--type n|c|all] [--from YYYY-MM-DD] [--to YYYY-MM-DD]`

| Argument | Type | Rule |
|---|---|---|
| `pending` | boolean | Only items that are not opened. |
| `type` | string | `n` (notifications), `c` (communications) or `all` (default). |
| `from`, `to` | string | `YYYY-MM-DD`. Default: the 90 days up to today. `from` alone: 90 days from it (never past today). `to` alone: the 90 days before it. The range is 90 days at most: `to` minus `from` is at most 90 days, as the AEAT counts it (not three calendar months). |

Result: `from`, `to` (the range used) and `items`, a list of [items](#item).
`environment` is `preproduction` when the broker talks to the AEAT test
environment, and is omitted otherwise. The text output then starts with
the line "Entorno de pruebas de la AEAT (preproducción)".

### `notifications.show`

CLI: `aeat notifications show ID`. Argument `id`: 13 digits. Result: one [item](#item). The broker looks for it in the last 90 days. Unknown: `not_found`.

### `notifications.download`

CLI: `aeat notifications download ID [--out DIR]`. Argument `id`.

The broker first lists the item (`Consulta`). It calls `Acceso` with operation `D` only for a communication or for a notification that is already accessed. A notification in state `pending` or `rejected` gives `not_opened`, and the AEAT gets no `Acceso` call. An unknown item gives `not_found`, also without `Acceso`.

Wire result:

| Field | Type | Meaning |
|---|---|---|
| `item` | object | The [item](#item) after the call: `state` is `accessed` and there is no `deadline`. |
| `metadata` | object | Optional: omitted when the AEAT gives no private metadata. The private metadata of the item, NIFs masked. See [metadata](#metadata). |
| `document_pdf` | string | The PDF, base64. |
| `certificate_pdf` | string | Optional, base64. |

`--json` output: `item`, `metadata` (optional, as on the wire) and `files`, the absolute paths the CLI wrote: `document` (`ID.pdf`), `metadata` (`ID.json`) and, when there is one, `certificate` (`ID-certificate.pdf`). `ID.json` holds `{"item": ..., "metadata": ...}`, without `metadata` when there is none. The files have mode `0600`. The CLI never overwrites a file: if one of them exists, or `--out` is not a folder, it fails with `invalid_argument` (exit 2) before it calls the broker, and writes nothing.

### `notifications.comparecer`

CLI: `aeat notifications comparecer ID [--out DIR]`. Argument `id`.

Legal effect: from this moment the notification counts as served, and its deadlines start.

1. With the switch `off`, the broker refuses with `comparecer_off` before any call to the AEAT.
2. With `on`, it lists the item. It must be a notification in state `pending` or `rejected`. A communication gives `not_a_notification`, an accessed notification gives `already_opened`, an unknown one `not_found`; none of these call `Acceso`.
3. It calls `Acceso` with operation `C` and returns the document and the certificate of the act, like `download`. If the AEAT answers `03` (already accessed), the error is `already_opened` with `aeat_code` `03`.

Result: like `download`, with `certificate_pdf` (wire) or `files.certificate` (`--json`).

### `status`

CLI: `aeat status`. No arguments. No call to the AEAT.

| Field | Type | Meaning |
|---|---|---|
| `version` | string | Version of the broker. |
| `environment` | string | `production`, `preproduction` or `dev`. |
| `caller` | string | The caller as the broker knows it: a user name, or the name of a remote caller. |
| `comparecer` | string | `off` or `on`. |
| `certificates` | string | The switch `certificates.request`: `off` or `on`. |
| `approval` | string | Who authorizes each use of the key: `agent` (permanent authorization, the broker signs on its own) or `human` (a password on each use, see [Request](#request)). |
| `certificate` | object | `holder_name`, `holder` (masked NIF), `issuer`, `key_type`, `not_after` (`YYYY-MM-DD`), `days_left`. |

`aeat status --json` adds one field that the CLI fills, not the broker:

| Field | Type | Meaning |
|---|---|---|
| `update` | object or null | A newer release of aeat for this CLI: `available` (its tag, for example `v0.2.0`) and `security` (`true` when its notes say `Security: yes`). `null` when there is none, when the check is off, or when this is a build from source with no newer release. See [Updates](#updates). |

### `policy`

CLI: `aeat policy`. No arguments. No call to the AEAT.

| Field | Type | Meaning |
|---|---|---|
| `comparecer` | string | `off` or `on`. |
| `download` | string | `opened_only`: communications and accessed notifications. |
| `requests_per_minute` | integer | The rate limit of each caller. |
| `nif_check` | string | `off` or `on`. |
| `nif_checks_per_hour` | integer | NIF checks per rolling hour, for all callers together. |
| `nif_checks_per_day` | integer | NIF checks per rolling 24 hours, for all callers together. |
| `certificates_request` | string | The switch `certificates.request`: `off` or `on`. |
| `certificates_per_day` | integer | Certificate requests per rolling 24 hours, for all callers together: 10. |
| `verbs` | array | The verbs that this caller can use: `notifications.list`, `notifications.show`, `notifications.download`, `notifications.comparecer` (only while the switch is `on`), `declarations.list`, `declarations.receipt`, `nif.check` (only while `nif_check` is `on`), `certificates.request` (only while `certificates_request` is `on`), `certificates.download`, `status` and `policy`. |

### `nif.check`

CLI: `aeat nif check NIF NAME`. NAME may be one argument or several words; the CLI joins them with one space.

Args: `{"nif": "B00000000", "name": "Sociedad Ficticia SL"}`. The NIF must pass its control character. The name has 1 to 120 characters: letters, digits, spaces and `.,'-&ºª`. The broker sends it in capitals. Anything else is `invalid_argument`, with no call.

One `VNifV2` call to the AEAT census. It is read only and has no legal effect. The broker refuses it with `not_allowed` (`detail` `nif_check`) while `nif_check` is `off`. It allows `nif_checks_per_hour` and `nif_checks_per_day` checks for all callers together; over either limit it answers `rate_limited` with `detail` `nif_check` and `retry_at`. In pre-production it answers `not_available_in_preproduction` with no call. The audit log has the caller, the masked NIF and the result, never the name.

| Field | Type | Meaning |
|---|---|---|
| `nif` | string | The NIF, masked. |
| `result` | string | `identified`, `not_identified` or `similar`. |
| `census_name` | string | With `identified` or `similar`, when the AEAT sends it: the name in the census. The AEAT compares the name approximately, so `identified` does not mean the name sent is exact; `census_name` says who the NIF is. |

### `declarations.list`

CLI: `aeat declarations list --year Y [--model M] [--period P]`.

Args: `{"year": "2026", "model": "303", "period": "2T"}`. `year` is required: 4 digits, from 2012 to the current year. `model` is optional: one of `036`, `037`, `100`, `111`, `115`, `123`, `130`, `131`, `180`, `190`, `193`, `303`, `347`, `349`, `390`, `714`, `720`, `840`; without it, every model of this list. `period` is optional: `01` to `12`, `1T` to `4T`, or `0A` (the whole year); without it, every period. A period without a model filters every model. Anything else is `invalid_argument`, with no call.

Each model is one `ConsultaExt` call (a form POST with the certificate) for the holder NIF and the census name of the holder: `identity.census_name`, or the name of the certificate when the key is not set. Without `model` the broker makes one call per model of the list, at most 3 at the same time, and merges the filings. It is read only and has no legal effect. In pre-production it works, with `environment`.

| Field | Type | Meaning |
|---|---|---|
| `model`, `year`, `period` | string | The query. `model` and `period` are omitted when the query had none. |
| `filings` | array | Each filing, oldest first. Empty when the holder filed nothing for the query. |
| `environment` | string | `preproduction` only in the AEAT test environment. |

A filing:

| Field | Type | Meaning |
|---|---|---|
| `model`, `year`, `period` | string | The model, the tax year and the period of the filing. |
| `filed_at` | string | The moment of the filing, RFC 3339. |
| `receipt` | string | The 13-digit receipt number (justificante). |
| `previous_receipt` | string | Optional: the receipt of the filing this one replaces (complementaria or sustitutiva). |
| `file_number` | string | Optional: the file number (expediente) the AEAT gives. |

The secure verification code (CSV) of a filing never leaves the broker: not in the result, the errors, the audit log, the broker log or the SOAP trace. The audit log has the caller, `model` (when given), `year` and `period`.

Errors: `census_name_mismatch` when the AEAT does not take the census name (the message gives `sudo aeat config set identity.census_name "SURNAMES NAME"`; `aeat_message` has the AEAT text); `model_not_supported` when the AEAT gives no filings of the model asked for in this query (only with `model`: without it, such a model adds nothing); `cert_rejected` when the AEAT sends the certificate to its error page; `aeat_error` with `aeat_message` for any other AEAT error; `unexpected_response` when a filing lacks its period or its CSV. Without `model`, the first of these errors stops the calls not yet sent and is the answer: there is no partial list.

### `declarations.receipt`

CLI: `aeat declarations receipt RECEIPT [--year Y] [--out DIR]`. The CLI saves the PDF as `YEAR-PERIOD-MODEL-RECEIPT.pdf` in DIR (default: the current folder), readable by the user only, never over an existing file. The model, year and period of the name are those of the filing the broker found.

Args: `{"receipt": "3032026000024", "year": "2026"}`. `receipt` has 13 digits. `year` is optional, as in `declarations.list`. Anything else is `invalid_argument`, with no call.

The broker remembers nothing between calls: it finds the filing with `ConsultaExt`. The model is the first 3 digits of the receipt when they are a model of the list (see `docs/aeat-contract.md`); otherwise every model of the list, at most 3 calls at the same time. The year is `year`, or else the current year, then each year back to 2012, one year at a time; the search stops at the first year that has the receipt. With a known model and no `year`, that is at most one call per year. Then the broker gets the PDF from the AEAT receipt page with the CSV, without the certificate. Only a PDF is accepted. A receipt found in no year is `not_found` with `id`, and the receipt page is not called. In pre-production it answers `not_available_in_preproduction`, with no call. The audit log has the caller, `id` (the receipt), and the `model`, `year` and `period` of the filing found.

| Field | Type | Meaning |
|---|---|---|
| `filing` | object | The filing, as in `declarations.list`. |
| `document_pdf` | string | Broker only: the PDF, base64. The CLI writes it to the file and prints `file` instead. |
| `file` | string | CLI only: the absolute path of the PDF. |

Errors: as `declarations.list`, plus `not_found` with `detail` `receipt_not_found` when the AEAT has no PDF for the CSV.

### `certificates.request`

CLI: `aeat certificates request TYPE [flags] [--out DIR]`. The CLI saves the PDF as `TYPE-YYYYMMDD-REFERENCE.pdf` in DIR (default: the current folder; the day is the day of the request, Madrid time), readable by the user only, never over an existing file. `aeat certificates types` lists the types and their flags without the broker.

**An act in the name of the holder**: the AEAT records each request. The broker refuses it with `certificates_request_off` while the switch `certificates.request` is `off` (the default), before any other check and with no call.

Args: `{"type": "irpf", "year": "2025"}`. `type` is one of the 13 types of `aeat certificates types`; the other fields are those the type takes: `purpose` (corriente: `generico`, the default, `sector-publico`, `subvenciones`, `transporte`, `extranjeria`), `year` (4 digits, a year the form offers), `model` (residencia: `general` or `directive`; censal: `general` or `reseller`), `country` and `eu_country` (residencia: a name or code of the form's list, or `none`), `epigrafe` and `section` (sujeto-pasivo-iva), `history` (roi, boolean), `no_recipients` (resumen-190, boolean), `contractor_nif` (a NIF with a correct control character) and `contractor_name` (contratistas). A missing required field, a field the type does not take, or a value outside the form's list is `invalid_argument`, with no call.

The broker fills the form of the AEAT Sede with the certificate, signs it as the Sede asks, and reads the answer: one flow of up to 8 pages, one at a time for the whole broker, with 1 second between pages in production. It allows 10 requests per rolling 24 hours for all callers together, counted before the first Sede call (a request that ends in `certificate_refused` is taken out of the count again, since nothing was sent); over the limit it answers `rate_limited` with `detail` `certificates`, `retry_at` and `retry_after_seconds`. In pre-production it answers `not_available_in_preproduction`, with no call. The broker keeps each request (reference, type, AEAT code, moment) for 90 days in `certificates.json` in its state folder, so `certificates.download` needs only the reference. The audit log has the caller, the type, `id` (the reference) and the result: `ok`, `pending` or `denied`.

| Field | Type | Meaning |
|---|---|---|
| `type` | string | The type asked for. |
| `code` | string | The AEAT procedure, for example `G304`. |
| `reference` | string | The number the AEAT gave to the request. Empty when `reused`. |
| `requested_at` | string | The moment of the request, RFC 3339, Madrid time. Empty when `reused`. |
| `office` | string | Optional: the issuing office. |
| `csv` | string | Optional: the secure verification code (CSV) of the request, as also printed on the PDF. |
| `reused` | boolean | Optional, `true`: see below. Absent otherwise. |
| `status` | string | `issued` (the PDF is in the result), `pending` (no PDF yet: `certificates.download` gets it later) or `denied`. |
| `reason` | string | Broker only, with `denied`: the text of the AEAT, NIFs masked, when a page of the AEAT said it. Absent when only the PDF says it. |
| `document_pdf` | string | Broker only: the PDF, base64. Absent while `pending`. The CLI writes it to the file and prints `file` instead. |
| `file` | string | CLI only: the absolute path of the PDF. Absent while `pending`. |

`denied` is a result on the wire, so the PDF of the refusal reaches the CLI. The CLI saves that PDF as `TYPE-YYYYMMDD-REFERENCE-denegado.pdf`, then fails with `certificate_denied` (exit 6): `id` is the reference, `aeat_message` the reason when a page of the AEAT said it (otherwise it is absent and the reason is in the PDF), and `message` names the saved file. This is the one error with a `result` beside it: the fields of the table with `"result": "denied"`, `status` `denied`, `reference` and `file`.

```json
{"v": 1, "ok": false,
 "result": {"type": "arrendadores", "code": "G325", "reference": "20267000001", "requested_at": "2026-12-01T10:00:00+01:00", "office": "", "status": "denied", "file": "/home/u/arrendadores-20261201-20267000001-denegado.pdf", "result": "denied"},
 "error": {"code": "certificate_denied", "id": "20267000001", "message": "…"}}
```

The AEAT can issue a request like any other whose PDF is the denial, with nothing on its pages that says so (measured for `arrendadores`). The broker therefore reads the content of the PDF, on the request and on each download, and answers `denied` when it has the title `DENEGACION DE CERTIFICADO`.

`reused` is `true` when the AEAT made no new certificate: a similar request of the same day was already issued, and the AEAT offered its PDF. `status` is `issued` and the PDF is that one. There is no `reference`, so `certificates.download` cannot get it: keep the file. The CLI saves it as `TYPE-YYYYMMDD-today.pdf` (`…-today-denegado.pdf` when it is a denial; the day is today, Madrid time), and fails with `invalid_argument` if that file exists. The request counts against the limit, since it was signed. If the AEAT offers the earlier certificate but does not give its PDF, the error is `unexpected_page` with `step` `collect`.

The CSV stays out of the audit log, the broker log and the trace, as with notifications.

Errors: `certificates_request_off`; `invalid_argument`; `rate_limited`; `not_available_in_preproduction`; `certificate_refused` when the AEAT answers the request with a message in place of the page to sign; `cert_rejected` when the Sede refuses the certificate; `unexpected_page` (with `detail` the stable code, `step`, and `aeat_message` when the page has a text of the AEAT) when a page of the Sede is not as the broker knows it: the broker stops there; `aeat_unreachable`, `aeat_error`. The AEAT error page of the Sede (HTTP 299) is `aeat_error` with `detail` `sede_error_page`, `step`, and the text of the page in `aeat_message`; the codes the page gives for support are `[redacted]`. When the AEAT gave a reference before a failure, the answer is `pending` instead and the broker log has the failure.

### `certificates.download`

CLI: `aeat certificates download REFERENCE [--type TYPE] [--date YYYY-MM-DD] [--out DIR]`. The file rules of `certificates.request`.

Args: `{"reference": "20267000001", "type": "irpf", "date": "2026-12-01"}`. `type` and `date` are optional; when given, they must match the request the broker kept, or the answer is `not_found` with `id`. A reference the broker did not keep is `not_found`, with no call. It works while `certificates.request` is `off` and does not count against the limit: it is read only.

The broker looks the reference up in the Sede's list of requests of the 7 days that end on the day of the request, then gets the PDF. Result and errors: as `certificates.request`; `status` is `pending` while the AEAT has not issued it.

### `enroll.request` (network listener only)

CLI: `aeat connect ADDRESS [--no-wait]`. This verb and `enroll.reveal` are the only verbs that a key that is not in the list of remote callers can call.

| Argument | Type | Rule |
|---|---|---|
| `host` | string | The host name of the client machine. 1 to 64 characters: letters, digits, `.`, `_`, `-`. |
| `user` | string | The user of the client. Same rule. |
| `commitment` | string | Optional. The hex SHA-256 of a fresh 32-byte random nonce of the client (64 hex digits). With it, the broker starts a new request for the key, and drops an earlier request of the same key. Without it, the client only asks about the request that waits. |

Result: `state` (`pending` or `approved`), `expires_at` while pending, `name` once approved, and `broker_nonce` (64 hex digits) when a commitment started a new request. A new request gets an `expires_at` 2 minutes away: the time the client has to reveal its nonce. An approved key gets `approved` and its name, with or without a commitment. Without a commitment, a key whose request has no code yet, or that has no request, gets `not_found`.

### `enroll.reveal` (network listener only)

The second step of a new request. The client sends it only after it has the `broker_nonce`, over a new connection to the same broker key.

| Argument | Type | Rule |
|---|---|---|
| `nonce` | string | The nonce of the client, 64 hex digits. |

Result: `state` `pending` and `expires_at`, now 15 minutes after the `enroll.request`. The broker checks that the SHA-256 of `nonce` is the commitment, then computes the code of the request (see [the request code](#the-request-code)); from then on the administrator sees the request. A nonce that does not match drops the request: `invalid_argument`. A key that has no request waiting for its nonce gets `not_found`. The broker never sends the request code: the CLI shows the code that it computed itself.

### `aeat connect --json`

It prints one object when it ends. While it waits it prints the request code to standard error, so standard output stays one JSON value.

| Field | Type | Meaning |
|---|---|---|
| `state` | string | `pending` (only with `--no-wait`) or `approved`. |
| `address` | string | `HOST:PORT` of the broker. |
| `code` | string | The request code, `XXXX-XXXX`, while `pending`. Omitted once `approved` when this machine no longer keeps it. |
| `broker_fingerprint` | string | `SHA256:` and the hex SHA-256 of the public key of the broker (the DER `SubjectPublicKeyInfo` of its certificate). Pinned in `broker.toml` once approved. |
| `caller_fingerprint` | string | The same for the key of this caller. |
| `key_created` | boolean | `true` when this run created `caller.key`. |
| `dir_mode_was` | string | Optional. The mode of the configuration folder (for example `0755`) when its group or others could use it; this run made it `0700`. On an error the CLI says so on standard error only. |
| `expires_at` | string | RFC 3339, while `pending`. |
| `name` | string | The caller name the broker gave, once `approved`. |

With `--no-wait` it returns while the state is `pending`; run it again to resume the same request: `connect.toml` keeps its code, and the next run only asks about it. When the broker no longer has the request (it expired, or the broker restarted), the next run starts a new request with a new code. A request that expires while `aeat connect` waits gives `not_found`.

### `lock`

CLI: `aeat lock`. No arguments. No call to the AEAT, and no password asked. The broker forgets the password that this caller asked it to keep (`remember_seconds`).

| Field | Type | Meaning |
|---|---|---|
| `forgotten` | boolean | `true` when the broker kept a password of this caller, `false` when it kept none. |

### CLI only

These commands answer without the broker.

| Command | Result |
|---|---|
| `aeat version` | `version`. |
| `aeat notifications check [--all]` | `pending` (the number of pending items) and `items`: the items reported, each an [item](#item) with `reason`: `new` (not reported before), `expiring` (reported before, and now a notification with `days_left` from 0 to 3; reported so once) or `seen` (only with `--all`). It calls `notifications.list` with `pending`, and nothing else. Exit 0 when no item is `new` or `expiring`, 10 when one is; errors keep their exit codes. The state is `seen.json` (mode `0600`) in `AEAT_CONFIG_DIR`, else `~/.config/aeat`; a failed check leaves it as it was, and a damaged one gives `internal` (exit 1) without a call. |
| `aeat agent-guide` | `guide`: the text of `skills/aeat-notifications/SKILL.md`, the same in every language. Without `--json` the CLI prints that text. |
| `aeat lang` | `lang` (the language in use), `source` (`flag`, `env`, `saved` or `default`) and `file` (the path of the saved choice). |
| `aeat lang es\|en` | The same fields for the choice just saved: `source` is `saved`. |
| `aeat --help`, `aeat help [COMMAND]`, `aeat help json`, `aeat help errors` | Text in English whatever the language, never JSON, exit 0. `aeat help json` is a short form of this document; `aeat help errors` lists every error code with its exit code, generated from the code. |

### Admin verbs (admin socket only)

The admin socket accepts only user ID 0 and the user ID of the broker itself. Any other user gets `not_admin`, before the broker reads the request: a malformed request from such a user also gets `not_admin`. `sudo aeat callers approve CODE` builds on these verbs.

| Verb | Arguments | Result |
|---|---|---|
| `admin.enroll.list` | none | `requests`: the pending requests that have a code (the client revealed its nonce), each with `code`, `host`, `user`, `address`, `fingerprint`, `requested_at`, `expires_at`. `held`: how many places of the limit of 5 other requests hold (not revealed yet, dropped, or approved and not in the configuration yet); they cannot be approved. `held_expires_at`: RFC 3339, when the first of them frees its place; omitted when `held` is 0. |
| `admin.enroll.approve` | `code` | The request with that code, taken out of the pending list. Unknown code: `not_found`. The admin tool then adds the fingerprint to `[[callers.remote]]` in the configuration and calls `admin.reload`. Until the reload, the client that asks still gets `pending`, and the request holds its place (`held`) until then or until it expires. |
| `admin.reload` | none | `reloaded: true`. Reads the configuration again. An invalid configuration keeps the old one and gives `invalid_argument`. |
| `admin.selftest` | none | `pending` (notifications in state `pending`), `first_deadline` (`YYYY-MM-DD`, the earliest `last_day` among them; omitted when there is none) and `certificate`. One Consulta of the pending notifications of the last 90 days; never an Acceso. The errors of `list`. `aeat setup` proves the installed broker with it. |
| `admin.census_name` | `name` | The result of `nif.check` for the NIF of the holder and this name. One `VNifV2` call; it does not count against the NIF check limits and works while `nif_check` is `off`. In pre-production `not_available_in_preproduction`. `aeat setup` finds the census name of the holder with it. |
| `status` | none | The result of `status`, with `caller` set to the admin user. Root reads the broker state without being a caller. |

### Setup and admin commands

These commands run as root, except `aeat doctor` and `aeat security`. Without root they give `not_admin` (exit 3) and change nothing. With `--json`, the lines for people go to standard error, so standard output stays one JSON value. Two exit codes belong only to these commands: 3 when the person answers no to a confirmation (error `declined`), and 130 when they press Ctrl+C at a question (error `interrupted`).

| Command | Result |
|---|---|
| `aeat setup` | `comparecer` (`on` or `off`), then the fields of `aeat callers`. After the test, in production, setup checks the name of the certificate with the holder NIF once (`admin.census_name`) and keeps the census name when the AEAT answers `identified` or `similar` with a name; the summary has one line about it, and a failure never fails setup. `--census-name NAME` keeps NAME and asks nothing; in pre-production, without it, the broker uses the name of the certificate. `aeat setup --update`, on a machine that is set up, has the same result: it writes the binary as a file of root and the systemd units of this version, restarts the sockets and the broker, and checks that the broker answers. It asks nothing, makes no call to the AEAT and takes no other flag of setup (`invalid_argument`). Errors: `not_set_up` on a machine without a broker; `invalid_argument` when another user can change a folder of the binary; the code of the failed status call, usually `broker_down`, when the broker does not answer after the restart (the old files are back then). `--approval agent|human` chooses who authorizes each use of the key (setup asks in a terminal, `agent` by default); `human` needs the key in the TPM, else `invalid_argument` and nothing is installed. On a machine that is set up, `--approval` alone changes the model with `TPM2_ObjectChangeAuth` (from `human` it asks the current password), without the `.p12`; a TPM that refuses the change gives an error that names `--cert`. `--tpm-key`, on a machine whose key is the encrypted copy, imports the key into the TPM, checks a signature, restarts the broker and runs the self-test, and only then deletes the encrypted copy; it asks nothing and on any failure leaves the machine as it was. |
| `aeat callers`, `aeat callers add USER`, `aeat callers remove USER` | `all_users` (boolean), `local` (user names), `remote` (each with `name`, `fingerprint`, `approved` as `YYYY-MM-DD`). `aeat callers` adds `pending`: the requests that wait, as in `admin.enroll.list`, and `held` and `held_expires_at` as there. `pending`, `held` and `held_expires_at` are optional: they are omitted when no request waits or holds a place, and, with a warning on standard error, when the broker does not answer. |
| `aeat callers approve CODE` | The approved request, as in `admin.enroll.approve`. |
| `aeat config set KEY VALUE` | One field: the key and the value saved. The keys: `notifications.comparecer`, `certificates.request`, `trace` and `nif_check`, each `on` or `off`; `nif_check.per_hour` and `nif_check.per_day`, whole numbers from 1, per hour never above per day, per day at most 10000; `identity.census_name`, the name of the holder as the AEAT census has it (the rules of the name of `nif.check`). |
| `aeat trace export [--since TIME] [--out FOLDER]` | `folder` (the absolute path of the new folder) and `files` (the number of trace files copied, besides `README.txt`). `skipped`, only when not zero: the number of entries with the name of a trace file that are not regular files (a link, a pipe); they are not copied. `not_found` (exit 4) when there is no trace on this machine; `invalid_argument` (exit 2) when the folder exists. The text output is the folder, on one line. |
| `aeat uninstall` | `removed`: `false` when there was nothing to remove. |
| `aeat doctor [--verbose]` | `role`, `levers`, `checks`, `risks`, `failed`, `warnings` and `update` (as in `aeat status`). See below. It exits 0 even when checks failed: the counts say so. `--verbose` changes only the text output. |
| `aeat update` | `from` (the version before), `to` (the version after, or the newest release with `--check`), `changed` (`true` when the binary changed) and `channel` (`stable` or `pre`; `--rollback` leaves it empty). `aeat update --check` needs no root and changes nothing: `to` equals `from` when this version is the newest. Errors: `internal` (exit 1) when the release list cannot be read (the message names `--from DIR`); `invalid_release` (exit 2) when the release named does not exist, when this aeat is a build from source and `--version` names no release, or when the release of `--from` is not newer than the installed one and `--version` does not name it; `unverified` (exit 1) when the SHA-256 or the version of the download is wrong, and nothing changed; `rolled_back` (exit 1) when a step after the install failed and the previous binary is back; `invalid_argument` (exit 2) without a terminal and without `--yes`, when a user other than root can change `/usr/local/bin/aeat`, its folders or `/usr/local/lib/aeat`, when there is no aeat at `/usr/local/bin/aeat`, or for `--rollback` with no previous binary; on macOS, `keychain_not_authorized` (exit 1) when the installed binary may not use the key in the keychain, so it cannot authorize the new one (the fix is `sudo aeat update --rollback` when `aeat.previous` is authorized, otherwise `sudo aeat setup --cert FILE`), and nothing changed; `approval_wrong` (exit 3) when, with a password at each use, the keychain refused the password. |
| `aeat security [--levers\|--palancas] [--root]` | `sections` (each with `id`, `title`, `text` as a list of paragraphs, and `links`, each with `title` and `url`; `links` is omitted when the section has none) and `installation` (`role`, `levers`, and `comparecer`, `key` (`tpm`: in the TPM, not exportable; `encrypted`: encrypted with the TPM, root can export it; `keychain`: in a macOS keychain file, root or a copy of `/var/db/aeat` can take it in permanent mode) and `approval` (`agent` or `human`) when this machine has a broker configuration). `--levers` (or `--palancas`) keeps only the section `levers`, `--root` only the section `root`; both together keep both. |

`aeat doctor` fields:

| Field | Values |
|---|---|
| `role` | `none` (not set up here), `here` (the broker runs here), `device` (a dedicated broker device) or `agent` (a machine that uses a broker device). |
| `levers.isolate`, `levers.move` | `on`, `off` or `unknown` (it depends on a machine or a user that aeat cannot see). Lever 1 is `isolate` (only listed callers), lever 2 is `move` (the broker on another device). |
| `checks` | Each with `id`, `state` (`ok`, `warning`, `failed` or `skipped`), `text`, and, when not `ok`, `reason` and `fix`. The IDs: `setup`, `systemd`, `tpm`, `disk`, `key`, `approval`, `tpm_lockout`, `binary`, `units`, `drop_ins`, `broker`, `certificate`, `comparecer`, `environment`, `trace`, `callers`, `root_risk`, `ssh_server`, `ssh_keys`, `tailscale_ssh`, and on macOS `linux_only`, `launchd`, `service_user`, `sip`, `files`, `keychain`, `offline_guesses`. On macOS `systemd`, `tpm`, `tpm_lockout`, `units` and `drop_ins` are not listed; `linux_only` is `skipped` and says in one line that the TPM, systemd and their drop-ins are for Linux only. `launchd` is `failed` when the LaunchDaemon is not loaded and running, and a `warning` with the fix `sudo aeat setup --update` when its plist is not the one this version writes. `service_user` is `failed` when the user `_aeat` is missing. `disk` on macOS is FileVault (`fdesetup status`): a `warning` when it is off, since the key at rest is then only as safe as the disk. `sip` is a `warning` when System Integrity Protection is off or cannot be read (`csrutil status`). `files` is `failed` when `/var/db/aeat` or the home of `_aeat` is open to other users or not owned by `_aeat`, and `skipped` without root. `keychain` is `ok` when the installed binary unlocks the keychain and signs once; `failed` with the text "This binary is not authorized in the keychain" and the fix `sudo aeat update --rollback` when `aeat.previous` is authorized, otherwise `sudo aeat setup --cert FILE`; `skipped` without root and with a password at each use. `offline_guesses` is a `warning`, listed only with a password at each use: whoever copies the keychain file can guess the password offline. On macOS `root_risk` also counts the callers in the group `admin`, who can sudo; the group `docker` is not root there, as Docker Desktop runs containers in a VM. `key` is listed on the broker machine: where the private key is, in the TPM (not exportable) or encrypted with it (root can export it); a `warning` with the fix `sudo aeat setup --tpm-key` when, as root, the TPM could hold an encrypted key. `approval` and `tpm_lockout` are listed only for a broker with a password on each use: `approval` is a `warning` that no timer, script or program can use the key alone; `tpm_lockout` is `ok` with the wrong passwords counted against the limit, `failed` while the TPM is locked (its text says the longest wait), `warning` when the TPM cannot be read, and `skipped` without root. `binary` is listed on the broker machine: `failed` when a user other than root can change `/usr/local/bin/aeat` or a folder on the way to it (another owner, or write permission for the group or for others), or when the file is missing or is not a regular file. `units` is listed on the broker machine: a `warning` when a unit file in `/etc/systemd/system` is missing or is not the one that this version writes for the settings; its text names the files, and its fix is `sudo aeat setup --update`. `drop_ins` is listed on the broker machine: a `warning` when a drop-in folder of one of the three units holds a `.conf` file, or when aeat cannot read such a folder; its text names the files with their full path. `environment` is listed only for a broker of the AEAT test environment, as a `warning`. `trace` is listed only on the broker machine while the SOAP trace is on, as a `warning`. A check that cannot run here is `skipped`, and its text says why: `tpm` and `ssh_keys` without root; `broker` without root when this user has no way to ask the broker; `certificate` when the broker does not answer, or, without root, when it does not answer this user; `comparecer` on a machine that uses a broker device when the broker does not answer; `tailscale_ssh` when aeat cannot tell whether Tailscale SSH is on. A check that does not apply to the role is not listed. Optional `detail`: the raw error of the tool behind a failed check, in its own words and possibly several lines (today only `tpm`). The text output shows it only with `--verbose`. |
| `risks` | Texts for people, in the language in use: what a program could still do with this installation. |

`aeat security` section IDs, in order: `tpm`, `tpm-here`, `tpm-limits`, `agent`, `root`, `comparecer`, `risks`, `levers`. On macOS: `keychain`, `keychain-limits`, `agent`, `root`, `comparecer`, `certificates`, `risks`, `levers`. Texts and link titles are in the language in use; the IDs and URLs are not.

### Updates

The CLI looks for a new release of aeat, never the broker. Only `aeat status` and `aeat doctor` may ask GitHub, at most once a day, as the user that runs them, with a 2-second limit; every other command reads only the cache `$XDG_CACHE_HOME/aeat/update.json` (default `~/.cache/aeat/update.json`, mode `0600`). A failed check is silent and waits a day. `AEAT_NO_UPDATE_CHECK=1` (any value but empty or `0`) turns it off for one user, `sudo aeat config set update.check off` for the machine; then `update` is `null` and nothing is asked.

- `aeat status` and `aeat doctor` carry `update` (object or `null`, see [`status`](#status)). Their text output ends with `! Hay una versión nueva: vX.Y.Z  → sudo aeat update`.
- A release whose notes have a line `Security: yes` is told after every other command too, on standard error and only there: standard output, and so `--json`, does not change.
- The channel is `stable` (releases) or `pre` (pre-releases too). A CLI that runs a pre-release is on `pre` unless `sudo aeat update --channel stable` saved another choice in `/etc/aeat/update.json`.
- A build from source (a `git describe` with commits after the tag or `-dirty`) is told only of releases newer than its tag, never of an older one; `aeat doctor` says `Versión de desarrollo`. A build with no tag at all (`dev`, a bare hash) is told of nothing.

## Item

| Field | Type | Meaning |
|---|---|---|
| `id` | string | 13 digits. |
| `type` | string | `notification` or `communication`. |
| `state` | string | `pending`: not opened (for a notification, inside its 10-day period). `rejected`: a notification not opened after its period; by law it counts as rejected, and it is still not opened. `accessed`: opened. |
| `subject` | string | The subject, as the AEAT gives it. |
| `made_available` | string | RFC 3339, the moment the AEAT made it available. |
| `holder` | string | Masked NIF of the holder. |
| `recipient` | string | Masked NIF of the recipient, when the AEAT gives one. |
| `role` | string | Optional: omitted when the AEAT gives none. `T` (holder) or `A` (authorized). |
| `deadline` | object | Only for a notification in state `pending` or `rejected`: `last_day` (`YYYY-MM-DD`, the last day to open it before it counts as rejected) and `days_left` (0 on the last day, negative after it). The rule is in `docs/aeat-contract.md`. |

## Metadata

Fields of `MetadatosPrivados`, with NIFs masked: `procedure_holder`, `procedure_holder_name`, `holder`, `holder_name`, `recipient`, `recipient_name`, `issued`, `accessed`, `office_code`, `office`, `office_address`, `application`, `concept`, `procedure_code`, `procedure`, `year`, `model`, `period`, `amount_cents`, `document_csv`, `certificate_csv`. Each is omitted when the AEAT leaves it empty.

## Errors

```json
{"code": "not_opened", "message": "…", "id": "0000000000001", "comparecer": "off"}
```

| Field | When |
|---|---|
| `code` | Always. The table below. |
| `message` | Always. For people. The broker writes English; the CLI replaces it with its own explanation in its language, the lines it prints in text mode joined with `\n`, without the `✗` mark. |
| `id` | The error is about one item. |
| `caller` | `not_caller`: the user or the key fingerprint that the broker saw. `session_needs_group`: the user. |
| `comparecer` | `not_opened`: the state of the switch, so the message can say what to do. |
| `aeat_code` | `aeat_error` and `already_opened` when the AEAT answered with a `CodRespuesta`, for example `07`. Absent for SOAP faults, HTTP status errors, malformed answers and `too_many_pages`: those carry only `detail`. |
| `aeat_message` | The text of the AEAT, when the error comes from its answer: `aeat_error`, `already_opened` with `aeat_code`, `cert_rejected`, `census_name_mismatch`, `model_not_supported`, `certificate_denied`, `certificate_refused`, `unexpected_page`, and `aeat_error` with `detail` `sede_error_page`. |
| `detail` | A stable sub-code. `aeat_unreachable`: `timeout` or `network`. `aeat_error`: the stable code of the failure, for example `consulta_range_too_long`, `http_status`, `malformed_response`, `soap_fault`, `too_many_pages`, `sede_error_page`. `already_opened` from the AEAT: `acceso_already_accessed`. `cert_rejected`: `certificate_revoked`, or `soap_fault` (a fault with HTTP 401 that does not say revoked), or `http_status` (HTTP 401 without a fault). `rate_limited`: `requests`, `enrollments`, `nif_check` or `certificates`. `unexpected_page`: `unexpected_page`, or `redirect_refused` when the Sede sent the broker elsewhere. `not_allowed`: `nif_check`. `unexpected_response`: the stable code of the failure. `not_found` of `declarations.receipt`: `receipt_not_found` when the AEAT has no PDF. `cert_rejected` of `declarations`: `certificate_refused`. `census_name_mismatch`: `declarations_census_name`. `model_not_supported`: `declarations_model_not_supported`. `not_set_up`: `no_broker` when nothing is configured on this machine. `approval_wrong`: `tpm` or `keychain`, where the key is. `internal` of the key: `tpm` or `keychain`, when it did not sign. `invalid_argument` of a date: `future_date`, `dates_reversed` or `range_too_long`. |
| `step` | `unexpected_page`, and `aeat_error` with `detail` `sede_error_page`, of the certificate commands: where the Sede flow stopped. `form` (the form of the type) or `review` (the page to confirm): nothing was signed. `answer` (the page after the signature), `status` (the status query) or `collect` (the PDF): the AEAT has the request. The broker's journal line has the same `step`. |
| `retry_after_seconds` | `rate_limited`, and `tpm_locked_out` when the TPM gives its wait. |
| `retry_at` | `rate_limited` with `detail` `nif_check` or `certificates`: the moment (RFC 3339) of the next possible check or request. |

| Code | Exit | Meaning |
|---|---|---|
| `invalid_argument` | 2 | A bad argument, an unknown field, a bad command line. |
| `unsupported_version` | 2 | Another protocol version. |
| `not_caller` | 3 | This user or key is not in the list of callers. Nothing reached the AEAT. |
| `session_needs_group` | 3 | CLI only: the user is a local caller, but this session started before the user got the group of the socket. Only a new session fixes it: on macOS a new Terminal window or tab, on Linux log out and in again. Nothing reached the broker. |
| `not_admin` | 3 | The admin socket refused this user. |
| `comparecer_off` | 3 | `comparecer` while the switch is off. Nothing reached the AEAT. |
| `approval_required` | 3 | The broker asks for a password at each use: the request had no `approval`, no password is remembered for this caller, or (CLI) there is no terminal to type it. Nothing reached the AEAT. An agent asks the person to run the command in their own terminal, never for the password. |
| `approval_wrong` | 3 | The TPM (on macOS, the keychain) refused the password. Nothing reached the AEAT. |
| `tpm_locked_out` | 3 | The TPM refuses every password for a while after wrong ones (`retry_after_seconds` when known). Nothing reached the AEAT. |
| `certificates_request_off` | 3 | `certificates.request` while the switch `certificates.request` is off. The message names the fix, `sudo aeat config set certificates.request on`. Nothing reached the AEAT. |
| `not_opened` | 3 | `download` on a notification that is not opened. No `Acceso` call. |
| `already_opened` | 3 | `comparecer` on a notification that is already opened: seen in the list (no `Acceso` call), or the AEAT answered `03` (`aeat_code`). |
| `not_a_notification` | 3 | `comparecer` on a communication. |
| `rate_limited` | 3 | Too many requests from this caller, or the NIF checks of the broker are spent (`detail` `nif_check`), or its certificate requests (`detail` `certificates`). |
| `not_allowed` | 3 | The policy of the broker turns the verb off (`nif.check` while `nif_check` is `off`). Nothing reached the AEAT. |
| `not_available_in_preproduction` | 3 | The AEAT has no such service in pre-production. Nothing reached the AEAT. |
| `declined` | 3 | Setup and admin commands only: the person answered no to a confirmation. Nothing changed. |
| `invalid_release` | 2 | `aeat update`: no such release, or a release of `--from` that is not newer than the installed version and that `--version` does not name. Nothing changed. |
| `unverified` | 1 | `aeat update`: the download failed its SHA-256 or version check. Nothing changed and nothing unverified stays on disk. |
| `rolled_back` | 1 | `aeat update`: a step after the install failed; the previous binary is back and running. |
| `keychain_not_authorized` | 1 | `aeat update` on macOS: the installed binary may not use the key in the keychain. Nothing changed. Over the protocol the broker answers `internal` with the same reason. |
| `not_found` | 4 | No such item in the last 90 days, no pending request with that code, no such receipt among the filings (`declarations.receipt`), or no certificate request of this broker with that reference, type and date (`certificates.download`). |
| `broker_down` | 5 | CLI only: the configured socket is missing or nothing answers on it, or the remote broker does not answer. Also when the broker closes a connection over its limits without an answer: more than 16 at the same time from one local user, or more than 4 from one remote address. |
| `not_set_up` | 5 | CLI only: no broker configured on this machine. |
| `broker_untrusted` | 5 | CLI only: the remote broker showed another certificate than the pinned one. |
| `aeat_error` | 6 | The AEAT answered with an error. |
| `aeat_unreachable` | 6 | No answer from the AEAT (network error or timeout). Also, with `detail` `timeout`, when the broker already had 6 calls at the AEAT, for all callers together, and none ended within the timeout of this call. |
| `cert_rejected` | 6 | The AEAT refused the certificate (HTTP 401, for example revoked). |
| `census_name_mismatch` | 6 | `declarations`: the AEAT did not take the census name of the holder. Fix: `sudo aeat config set identity.census_name "SURNAMES NAME"`. |
| `model_not_supported` | 6 | `declarations.list` with `model`: the AEAT gives no filings of this model in this query. |
| `unexpected_response` | 6 | The AEAT answered in a shape or with a value this version does not know. |
| `certificate_denied` | 6 | The AEAT refused the certificate asked for, for example for debts or missing returns. The request was sent and counts against the daily limit. The CLI saved the PDF of the refusal, which has the reason; `aeat_message` has it too when a page of the AEAT said it. |
| `certificate_refused` | 6 | `certificates.request`: the AEAT answered with a message in place of the page to sign, for example no return for that year. `aeat_message` has it. Nothing was sent, and the request does not count against the daily limit. It is not the `detail` `certificate_refused` of `cert_rejected`, which is about the certificate of the broker. |
| `unexpected_page` | 6 | A page of the AEAT Sede is not as this version knows it. The broker stopped there; `step` says whether anything was sent. After `answer`, `status` or `collect`, do not repeat the request: download it by its reference, or check at the Sede. A `collect` with no `id` is an earlier certificate of today that the AEAT offered without its PDF: get it at the Sede. |
| `internal` | 1 | A bug or an unexpected state. |
| `interrupted` | 130 | Setup and admin commands only: the person pressed Ctrl+C at a question. |

Exit code 0 is success. A usage error of the command line (unknown flag, missing argument) is exit 2 with `invalid_argument`.

## The request code

A new request takes three messages, each on its own connection:

1. The client draws a fresh 32-byte random nonce `n_a` and sends `enroll.request` with `commitment` = SHA-256(`n_a`). It does not send `n_a` yet.
2. The broker stores the request and answers with its own fresh 32-byte random nonce `n_b` (`broker_nonce`).
3. Only then the client sends `enroll.reveal` with `n_a`. The broker checks SHA-256(`n_a`) = `commitment`, or drops the request.

`aeat connect` and the broker then compute the request code in the same way, each from what it saw:

```
code = first 8 characters of base32-Crockford( SHA-256(
         "aeat-cli enrollment v2\0" || fp(caller key) || fp(broker key) || n_a || n_b ) ), as XXXX-XXXX
fp(key) = SHA-256( DER SubjectPublicKeyInfo of the certificate )
```

Every input after the label has 32 bytes, so the concatenation is unambiguous.

A machine in the middle shows the client its own key and shows the broker its own key, so the two codes differ and the approval fails. It cannot search for keys or nonces that give both sides the same code: it must commit to its own nonce towards the broker, and give the client a broker nonce, before the client reveals `n_a`. Each try is one new request on the broker, under the limits of enrollment.

## Examples

These are real outputs of `just scenario all` against the fake AEAT, with
its fictitious data. The CLI prints each response on one line; here they
are formatted with `jq`. The messages are in Spanish, the default language.
`$TMP`, `$USER` and `$HOST` replace the folder of the scenario, the user
name and the host name, as in the transcript. Fingerprints, codes, ports and
times are values of that run.

### List

`aeat notifications list --json`: items in the three states. Only the
notifications that are not opened have a `deadline`.

```json
{
  "v": 1,
  "ok": true,
  "result": {
    "from": "2026-09-01",
    "to": "2026-12-01",
    "items": [
      {
        "id": "0000000000005",
        "type": "communication",
        "state": "pending",
        "subject": "Comunicacion anulada de prueba",
        "made_available": "2026-10-12T09:00:00+02:00",
        "holder": "•••••001R",
        "recipient": "•••••001R",
        "role": "T"
      },
      {
        "id": "0000000000003",
        "type": "notification",
        "state": "accessed",
        "subject": "Resolucion de prueba",
        "made_available": "2026-10-22T09:00:00+02:00",
        "holder": "•••••001R",
        "recipient": "•••••001R",
        "role": "T"
      },
      {
        "id": "0000000000002",
        "type": "notification",
        "state": "rejected",
        "subject": "Liquidacion provisional de prueba",
        "made_available": "2026-11-16T09:00:00+01:00",
        "holder": "•••••001R",
        "recipient": "•••••001R",
        "role": "T",
        "deadline": {
          "last_day": "2026-11-26",
          "days_left": -5
        }
      },
      {
        "id": "0000000000004",
        "type": "communication",
        "state": "pending",
        "subject": "Comunicacion informativa de prueba",
        "made_available": "2026-11-26T09:00:00+01:00",
        "holder": "•••••001R",
        "recipient": "•••••001R",
        "role": "T"
      },
      {
        "id": "0000000000001",
        "type": "notification",
        "state": "pending",
        "subject": "Requerimiento de prueba",
        "made_available": "2026-11-29T09:00:00+01:00",
        "holder": "•••••001R",
        "recipient": "•••••001R",
        "role": "T",
        "deadline": {
          "last_day": "2026-12-09",
          "days_left": 8
        }
      }
    ]
  }
}
```

### Download

`aeat notifications download 0000000000003 --out $TMP/out --json`: an
accessed notification. The AEAT sent no certificate, so `files` has none.

```json
{
  "v": 1,
  "ok": true,
  "result": {
    "item": {
      "id": "0000000000003",
      "type": "notification",
      "state": "accessed",
      "subject": "Resolucion de prueba",
      "made_available": "2026-10-22T09:00:00+02:00",
      "holder": "•••••001R",
      "recipient": "•••••001R",
      "role": "T"
    },
    "metadata": {
      "holder": "•••••001R",
      "holder_name": "APELLIDO APELLIDO NOMBRE",
      "recipient": "•••••001R",
      "recipient_name": "APELLIDO APELLIDO NOMBRE",
      "issued": "2026-10-22T09:00:00+02:00",
      "accessed": "2026-10-23T12:30:00+02:00",
      "office": "OFICINA DE PRUEBAS",
      "concept": "Resolucion de prueba",
      "document_csv": "PRUEBA0000000000003"
    },
    "files": {
      "document": "$TMP/out/0000000000003.pdf",
      "metadata": "$TMP/out/0000000000003.json"
    }
  }
}
```

### Comparecer

`aeat notifications comparecer 0000000000001 --out $TMP/first --json` with
the switch on: the item is now `accessed`, without a deadline, and the
certificate of the act is written too.

```json
{
  "v": 1,
  "ok": true,
  "result": {
    "item": {
      "id": "0000000000001",
      "type": "notification",
      "state": "accessed",
      "subject": "Requerimiento de prueba",
      "made_available": "2026-11-29T09:00:00+01:00",
      "holder": "•••••001R",
      "recipient": "•••••001R",
      "role": "T"
    },
    "metadata": {
      "holder": "•••••001R",
      "holder_name": "APELLIDO APELLIDO NOMBRE",
      "recipient": "•••••001R",
      "recipient_name": "APELLIDO APELLIDO NOMBRE",
      "issued": "2026-11-29T09:00:00+01:00",
      "accessed": "2026-12-01T10:00:00+01:00",
      "office": "OFICINA DE PRUEBAS",
      "concept": "Requerimiento de prueba",
      "document_csv": "PRUEBA0000000000001",
      "certificate_csv": "CERTIF0000000000001"
    },
    "files": {
      "document": "$TMP/first/0000000000001.pdf",
      "metadata": "$TMP/first/0000000000001.json",
      "certificate": "$TMP/first/0000000000001-certificate.pdf"
    }
  }
}
```

### Connect and status of a remote caller

`aeat connect 127.0.0.1:33553 --no-wait --json`, before the approval. An
earlier `connect` of the same scenario created the key and the request, so
`key_created` is `false`, and this run only asks about that request and
shows its code.

```json
{
  "v": 1,
  "ok": true,
  "result": {
    "state": "pending",
    "address": "127.0.0.1:33553",
    "code": "5YDA-YN38",
    "broker_fingerprint": "SHA256:11eda2ac6abebaa42e1dc9c4ff51af2fe3a50c3c2fc06fe54e0fe98324f46298",
    "caller_fingerprint": "SHA256:6228cc3c86346f28d85fd25dc1c3d71a10d36fc04778f022184af84ac409ecb7",
    "key_created": false,
    "expires_at": "2026-12-11T04:39:42Z"
  }
}
```

`aeat connect 127.0.0.1:33553 --json`, after the approval. An earlier run
saw the approval and removed `connect.toml`, so there is no code:

```json
{
  "v": 1,
  "ok": true,
  "result": {
    "state": "approved",
    "address": "127.0.0.1:33553",
    "broker_fingerprint": "SHA256:11eda2ac6abebaa42e1dc9c4ff51af2fe3a50c3c2fc06fe54e0fe98324f46298",
    "caller_fingerprint": "SHA256:6228cc3c86346f28d85fd25dc1c3d71a10d36fc04778f022184af84ac409ecb7",
    "key_created": false,
    "name": "$HOST/$USER"
  }
}
```

`aeat status --json` from that caller, over mutual TLS:

```json
{
  "v": 1,
  "ok": true,
  "result": {
    "version": "15518f1-dirty",
    "environment": "dev",
    "caller": "$HOST/$USER",
    "comparecer": "off",
    "certificates": "off",
    "certificate": {
      "holder_name": "APELLIDO NOMBRE - •••••001R",
      "holder": "•••••001R",
      "issuer": "AC PRUEBAS FAKE AEAT",
      "key_type": "RSA 2048",
      "not_after": "2027-12-11",
      "days_left": 365
    }
  }
}
```

### Errors

`aeat notifications download 0000000000001 --json` on a pending
notification, switch off. Exit 3, no `Acceso` call:

```json
{
  "v": 1,
  "ok": false,
  "error": {
    "code": "not_opened",
    "message": "Esta notificación todavía no está abierta.\nPara abrirla hace falta comparecer, y comparecer está desactivado en este broker.\nSolo el administrador del broker puede activarlo: sudo aeat config set notifications.comparecer on",
    "id": "0000000000001",
    "comparecer": "off"
  }
}
```

`aeat notifications comparecer 0000000000001 --json` with the switch off.
Exit 3, no call at all:

```json
{
  "v": 1,
  "ok": false,
  "error": {
    "code": "comparecer_off",
    "message": "comparecer está desactivado en este broker.\ncomparecer abre una notificación; desde ese momento cuenta como notificada y empiezan a correr sus plazos.\nSolo el administrador del broker puede activarlo: sudo aeat config set notifications.comparecer on",
    "id": "0000000000001"
  }
}
```

A second `comparecer` on the same notification. The list shows it
accessed, so there is no `Acceso` call. Exit 3:

```json
{
  "v": 1,
  "ok": false,
  "error": {
    "code": "already_opened",
    "message": "Esta notificación ya está abierta.\nDescárgala con: aeat notifications download 0000000000001",
    "id": "0000000000001"
  }
}
```

`comparecer` on a notification that the list shows as not opened, and the
AEAT answers `03`. Exit 3:

```json
{
  "v": 1,
  "ok": false,
  "error": {
    "code": "already_opened",
    "message": "Esta notificación ya está abierta.\nLa AEAT dice que ya se había abierto (código 03).\nDescárgala con: aeat notifications download 0000000000002",
    "id": "0000000000002",
    "aeat_code": "03",
    "aeat_message": "La notificacion ya ha sido comparecida",
    "detail": "acceso_already_accessed"
  }
}
```

`aeat notifications show 0000000000099 --json`. Exit 4:

```json
{
  "v": 1,
  "ok": false,
  "error": {
    "code": "not_found",
    "message": "No hay ningún elemento 0000000000099 en los últimos 90 días.",
    "id": "0000000000099"
  }
}
```

A local user who is not in the list of callers. Exit 3, no call:

```json
{
  "v": 1,
  "ok": false,
  "error": {
    "code": "not_caller",
    "message": "Este usuario ($USER) no puede llamar al broker de esta máquina.\nUn administrador puede añadirlo: sudo aeat callers add $USER",
    "caller": "$USER"
  }
}
```

A local caller whose session does not have the group of the socket yet. Exit
3, no call:

```json
{
  "v": 1,
  "ok": false,
  "error": {
    "code": "session_needs_group",
    "message": "Setup te ha añadido al grupo aeat, pero tu sesión abierta aún no lo tiene.\nCierra sesión y vuelve a entrar.",
    "caller": "$USER"
  }
}
```

A remote key that the broker does not know. Exit 3, no call:

```json
{
  "v": 1,
  "ok": false,
  "error": {
    "code": "not_caller",
    "message": "La clave de este usuario (SHA256:e884…c070) no puede llamar al broker de 127.0.0.1:35719.\nPide acceso otra vez: aeat connect 127.0.0.1:35719",
    "caller": "SHA256:e8848cae23a732ba7c7be981315b4cbb7b88dee9f542153f9edc1fcf7d7ac070"
  }
}
```

The fourth request in a minute with a limit of 3. Exit 3, no call:

```json
{
  "v": 1,
  "ok": false,
  "error": {
    "code": "rate_limited",
    "message": "Demasiadas peticiones. Vuelve a probar dentro de 20 s.",
    "detail": "requests",
    "retry_after_seconds": 20
  }
}
```

The AEAT answers `07` to a list. Exit 6:

```json
{
  "v": 1,
  "ok": false,
  "error": {
    "code": "aeat_error",
    "message": "La AEAT ha respondido con un error (código 07): El rango máximo de consulta es de tres meses",
    "aeat_code": "07",
    "aeat_message": "El rango máximo de consulta es de tres meses",
    "detail": "consulta_range_too_long"
  }
}
```

The AEAT answers `08` to the Consulta before a download. Exit 6, no
`Acceso` call:

```json
{
  "v": 1,
  "ok": false,
  "error": {
    "code": "aeat_error",
    "message": "La AEAT ha respondido con un error (código 08): No esta autorizado a consultar este NIF",
    "id": "0000000000004",
    "aeat_code": "08",
    "aeat_message": "No esta autorizado a consultar este NIF",
    "detail": "consulta_not_authorized"
  }
}
```

The broker's certificate is revoked: the AEAT answers HTTP 401. Exit 6:

```json
{
  "v": 1,
  "ok": false,
  "error": {
    "code": "cert_rejected",
    "message": "La AEAT ha rechazado el certificado del broker: está revocado.\nRenuévalo y después: sudo aeat setup",
    "aeat_message": "Codigo[401].Certificado revocado",
    "detail": "certificate_revoked"
  }
}
```

The AEAT does not answer within the timeout of the broker. Exit 6:

```json
{
  "v": 1,
  "ok": false,
  "error": {
    "code": "aeat_unreachable",
    "message": "La AEAT no ha respondido a tiempo.\nVuelve a probar más tarde.",
    "detail": "timeout"
  }
}
```

No broker configured on this machine. Exit 5:

```json
{
  "v": 1,
  "ok": false,
  "error": {
    "code": "not_set_up",
    "message": "aeat no está configurado en esta máquina.\nConfigúralo: sudo aeat setup --cert FICHERO\nO conéctate a un broker de otro dispositivo: aeat connect DIRECCIÓN",
    "detail": "no_broker"
  }
}
```

The configured broker is stopped. Exit 5:

```json
{
  "v": 1,
  "ok": false,
  "error": {
    "code": "broker_down",
    "message": "El broker no está en marcha.\nCompruébalo con: systemctl status aeat-broker"
  }
}
```
