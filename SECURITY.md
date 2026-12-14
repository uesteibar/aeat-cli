# Security policy

## Reporting a vulnerability

Report security vulnerabilities privately through GitHub's private vulnerability reporting in the **Security** tab of this repository (`uesteibar/aeat-cli`). Do not open a public issue.

Include:
- The version of `aeat` (`aeat --version`) and operating system (Linux or macOS).
- Steps to reproduce or the affected code path.
- The impact under the threat model described in the README.

## Scope

In scope:
- The broker (`aeat-broker`) privilege boundary, caller authentication (local Unix socket and remote mutual TLS), policy enforcement (`comparecer`, `certificates.request`, rate limits), and enrollment protocol.
- Key storage and approval handling (Linux TPM2, systemd credentials, macOS Keychain, password-on-each-use throttling).
- The CLI, `setup`, `update`, `doctor`, and `install.sh` (binary/directory ownership checks, hash verification, rollback, privilege escalation).
- Redaction of secrets, NIFs, and documents in logs, audit entries, and SOAP/Sede traces.

Out of scope:
- The AEAT or FNMT services themselves.
- Risks explicitly documented as outside the security model (for example, root access on the broker machine, or a hostile program running under the same user account where you type a password).

See the [Security model](README.md#security-model) section in the README for what `aeat-cli` protects against and what stays at risk.
