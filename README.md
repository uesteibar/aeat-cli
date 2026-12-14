# aeat-cli

A command-line tool that lets humans and AI agents work with the Spanish tax agency (AEAT) with the digital certificate of the user, without giving them the certificate.

`aeat-cli` is an unofficial project and is not affiliated with or endorsed by the AEAT or the FNMT.

Status: pre-release, Linux and macOS. Tested against the production AEAT with a real certificate: notifications, declarations and 7 of the 13 certificate types.

Every command, with examples: [docs/commands.md](docs/commands.md).

## Install

**Start with [docs/install.md](docs/install.md).** It tells you which setup to choose and, for your setup, on which machine you run each command:

| Setup | Broker (keeps the certificate) | Where you use aeat-cli | On the broker machine | On the machine where you use aeat-cli |
|---|---|---|---|---|
| **A: one machine** | Same machine | Same machine | install, `sudo aeat setup --cert FILE` → *En esta máquina* | nothing else |
| **B: broker on another machine** | A Linux device (Raspberry Pi, server) | Your computer | install, `sudo aeat setup --cert FILE` → *En otra máquina*, then `sudo aeat callers approve CODE` | install, `aeat connect HOST` |

Choose B when a program on the machine where you use aeat-cli could become root. B protects the key only if that machine cannot administer the broker machine, also through another computer: [the checks](docs/install.md#5-setup-b-make-sure-that-the-machine-where-you-use-aeat-cli-cannot-administer-the-broker-machine).

The details of the install command follow.

On a Linux machine with systemd (x86_64 or aarch64), or a Mac with macOS 14 or later (Apple Silicon or Intel):

```sh
curl -fsSL https://raw.githubusercontent.com/uesteibar/aeat-cli/main/install.sh | sh
```

The command pipes `install.sh` from the `main` branch over HTTPS. The script downloads `aeat_linux_<arch>` (or `aeat_darwin_<arch>` on a Mac) and `SHA256SUMS` of the newest release (pre-releases included; `AEAT_VERSION=v0.1.0` picks another one) with `curl` over HTTPS, checks the SHA-256, checks the build attestation when `gh` is installed, and installs the binary at `/usr/local/bin/aeat` as a file of root. It asks for your password through `sudo` only to copy the binary there, and checks the hash again after copying to the root-owned file. Before it writes or runs anything as root, it checks that only root can change `/usr/local/bin`, `/usr/local/bin/aeat`, `/usr/local/lib/aeat` and the folders above them. Otherwise it stops and says how to fix it.

A release is as trustworthy as the maintainer's GitHub account. The attestation proves that this repository's workflow built the binary from the tag, and `gh attestation verify` checks it. When `gh` is installed, any failure of `gh attestation verify` stops the install. When `gh` is missing, the script says in one line that provenance was not checked and goes on with HTTPS and SHA-256.

What comes next depends on the machine.

**On the machine that keeps the certificate** (also when you use aeat-cli there), put the certificate in memory and set up aeat:

```sh
cp your-certificate.p12 /dev/shm/
sudo aeat setup --cert /dev/shm/your-certificate.p12
```

For a test against the AEAT test environment, add `--env preproduction`.

Setup asks where you want to use aeat-cli. Answer *En esta máquina*, or *En otra máquina*, and then this machine only keeps the certificate.

**On a machine that uses a broker elsewhere**, install with the same command and ask that broker for access. HOST is the address of the machine that keeps the certificate:

```sh
aeat connect HOST
```

It prints a code. Approve it on the machine that keeps the certificate with `sudo aeat callers approve CODE`.

### On a Mac

The same command installs `aeat_darwin_arm64` or `aeat_darwin_amd64` at `/usr/local/bin/aeat` (`root:wheel`, 0755). The binaries are not signed with an Apple Developer ID: `curl` downloads them without the quarantine attribute, so macOS runs them, and the script removes that attribute if it ever finds one.

macOS has no `/dev/shm`, so setup reads the `.p12` from the disk and says that a deleted file may leave copies in snapshots and Time Machine backups:

```sh
sudo aeat setup --cert your-certificate.p12
```

On an Intel Mac with Homebrew, `/usr/local/bin` belongs to your user, and setup refuses it: another program could take the place of the broker's binary. It prints `sudo chown root:wheel /usr/local/bin && sudo chmod go-w /usr/local/bin` as the fix; after it, Homebrew needs `sudo` to link into that folder.

On a Mac that is already set up, the script copies nothing: only the installed binary may authorize a new one in the keychain, so it puts the files it checked in a folder that only root reads and runs `sudo aeat update --from DIR --version TAG --yes`.

## Updates

You install once with the script. After that:

```sh
sudo aeat update
```

`aeat status` and `aeat doctor` tell you when a new version is out (they ask GitHub at most once a day; `AEAT_NO_UPDATE_CHECK=1` or `sudo aeat config set update.check off` turns that off). `sudo aeat update` downloads from GitHub over HTTPS and checks the SHA-256 before it writes anything, shows the release notes and asks. It keeps the current binary, installs the new one, updates the service and runs the self-test; if a step fails, the old binary comes back. `sudo aeat update --rollback` puts back the version before the last update. It never touches your configuration or your certificate. Details: [docs/commands.md](docs/commands.md#updates).

## Declarations and NIF check

`aeat declarations` lists the tax returns filed with your certificate and saves the receipt PDF of one of them. The output never shows the CSV code of a receipt; the PDF carries it.

```sh
aeat declarations list --year 2026
aeat declarations list --year 2026 --model 303 --period 2T
aeat declarations receipt 3032026000013 --out ~/receipts
```

`aeat nif check` asks the AEAT census whether a NIF and a name go together: identified, similar (with the name of the census) or not identified. Use it for one person or company you are dealing with, not in bulk. The broker limits it to 20 checks an hour and 100 a day; `sudo aeat config set nif_check off` turns it off. The AEAT test environment does not offer it.

```sh
aeat nif check 00000002W "PRUEBA PRUEBA MARIA"
```

## Tax certificates

`aeat certificates request` asks the AEAT Sede for a tax certificate of the holder (up to date with tax obligations, IRPF, tax residence and 10 more) and saves its PDF. A request is an act in the holder's name that the AEAT records, so it is off until the administrator turns it on with `sudo aeat config set certificates.request on`. The broker allows 10 requests a day. When the AEAT has not issued the PDF yet, the request is `pending` and `aeat certificates download REFERENCE` gets it later. The AEAT test environment does not offer it.

```sh
aeat certificates types
aeat certificates request corriente --out ~/certificates
aeat certificates request irpf --year 2025
aeat certificates download 20267000001
```

## Principles

1. **A tool for humans and agents.** `aeat` lets a human and an AI agent access the AEAT and automate work with it, authenticated with the digital certificate. It covers notifications, filed declarations (read), NIF census checks and tax certificate requests.
2. **Nobody uses the certificate except through `aeat-broker`.** A separate process, the broker, holds the key. It offers fixed verbs only: notifications (`list`, `check`, `show`, `download`, `comparecer`), declarations (`list`, `receipt`), `nif check`, and certificates (`types`, `request`, `download`). It applies a policy: `comparecer` (a legal act) and `certificates request` (an act in the holder's name that the AEAT records) are off by default. A caller never gets the key and never makes it sign anything else: no tax returns, no payments, no powers of attorney.
3. **You choose the isolation level.** See the security model below.

## Security model

If you run everything under one user account that has `sudo` with a password, the broker still keeps the key out of reach of ordinary calls (on Linux with a TPM, nothing can copy the broker's key away) and limits normal use to the fixed verbs and the policy. It does not stop a hostile program running under that account: that program can capture your `sudo` password (or a typed aeat password), become root, and use the key outside the verbs. Adding lever 1 (a separate account without `sudo`) or lever 2 (a separate broker machine) closes that gap.

The model has a fixed base and two levers. Each lever closes one risk.

| Part | Risk it closes | How |
|---|---|---|
| **Base** (always present) | A caller uses the certificate for anything other than the verbs | The broker holds the key, offers fixed verbs only, and applies a policy. `comparecer` (opening a notification, a legal act) and `certificates request` (an act the AEAT records) are denied by default |
| **Lever 1: isolate who uses aeat-cli** | Other programs on the machine call the verbs | Give whoever uses aeat-cli its own operating system user, a virtual machine, or another device. The broker accepts only the callers in its list |
| **Lever 2: move the broker** | A program that becomes root on the machine where you use aeat-cli gets the key | Run the broker on a separate device (a Raspberry Pi, another computer, a cloud function), reached through the network, for example Tailscale. The machine where you use aeat-cli must not be able to administer that device |

| | Broker on the machine where you use aeat-cli | Broker on a separate device |
|---|---|---|
| **Any user can call** | Every program: only the verbs. Root on that machine: uses the key while it is there, cannot take it | Every program: only the verbs. Root on the machine where you use aeat-cli: only the verbs |
| **Only the isolated user can call** | Programs of other users: nothing. Root on that machine: uses the key while it is there, cannot take it | Programs of other users: nothing. Root on the machine where you use aeat-cli: only the verbs |

"Cannot take it" holds on Linux when the key is in the TPM, which setup does whenever the TPM can import it. On macOS, and on Linux with `--no-tpm` or an encrypted systemd credential, root can take it. `aeat doctor` says which one your machine has.

With the key in the TPM, the connection to the AEAT uses TLS 1.2, because the TPM signs only RSA PKCS#1 v1.5. In TLS 1.2 the client certificate (name and NIF) crosses the network in clear during the handshake.

### Who authorizes each use of the key

Setup asks one question (`--approval agent|human`):

- **Permanent authorization** (`agent`, the default): the broker signs without asking anyone, for programs and timers. On Linux, the TPM auth value is random and stored as a systemd credential that only the broker gets.
- **Password on each use** (`human`): a new aeat password of 12 or more characters (16 or more on macOS), not the password of the `.p12`, becomes the TPM auth value (or derives the macOS keychain password using PBKDF2 with a per-install salt). Every command that calls the AEAT asks for it in your terminal, naming the verb and target. Without a terminal, a script or any other program gets `approval_required` and nothing reaches the AEAT. This stops a program only when it runs under a different account from the one where you type the password; under the same account it stops mistakes, not a hostile program. The broker counts wrong passwords per caller, applies a growing backoff, and refuses tries before the TPM reaches hardware lockout. `--remember 15m` keeps the password in the broker's memory for at most one hour, opening the key to every program of your account (and root can read it there); `aeat lock` forgets it.

`sudo aeat setup --approval agent|human` changes it later. `--tpm-key` moves the key of an older installation into the TPM without the `.p12`.

### When the broker runs on the machine where you use aeat-cli

Without lever 2, the model holds only if **no account that uses aeat-cli can become root**. Root can use the key directly, outside the verbs, for as long as it is root on the machine: with permanent authorization at once, with a password on each use after it captures the password (a remembered one is in the broker's memory). With the key in the TPM, root cannot copy it away: a stolen disk or backup is useless, and access ends when root does. With the encrypted copy, or on macOS in permanent mode, root can decrypt the key and keep it.

Watch for the common ways to root:

- **Membership of the `docker` group.** The Docker documentation says it is equivalent to root: a member can start a container that mounts the disk of the host. The same is true for `lxd`, `incus`, `incus-admin`, `libvirt` and `disk`. Rootless Docker does not have this problem.
- **`sudo` without a password.**
- **`sudo` with a password**, if a program that runs as that user can change the shell configuration of that account and capture the password when you type it. Administer the machine from a different account to close this.

`aeat setup` and `aeat doctor` check these common ways to root, including `sudo` with a password (as a warning; `aeat doctor` sees `sudo` rules only when you run it with `sudo`). They are not a proof and do not see every path to root (such as polkit rules or writable units). For Docker, they test whether the root Docker daemon answers, not only the group membership.

Risks that stay open in every setup:

- A program that runs as an allowed user can call the verbs that the policy allows, also when hidden instructions in content that it reads steer it.
- Root or physical access on the machine where the broker runs: it can use the key while it is there, and on macOS or Linux without a TPM key it can take the key.
- A root that copied the TPM key file and its auth value keeps using them on this TPM after a change of approval model, because the TPM does not revoke an old copy. Reinstall with a new certificate to end that.
- A bug in the broker.

`aeat doctor` and `aeat security` tell you which levers your installation has and which risks stay open.

### Linux and macOS

On macOS the key is in a keychain file of the service user `_aeat`, in `/var/db/aeat` (excluded from Time Machine), Its access list names `/usr/local/bin/aeat` (and, after an update, `aeat.previous`), so these binaries use the key without a macOS prompt. The list is not a security boundary: root and `_aeat` can change it. A LaunchDaemon runs the broker without a sandbox, while the Linux systemd unit has a hardening list. The binaries are not signed with a Developer ID, so the keychain trusts the hash of the binary, and `aeat update` carries that trust from one binary to the next. In permanent mode the keychain password sits beside the keychain in `/var/db/aeat`, so macOS equals Linux `--no-tpm`.

| Who | Linux, key in the TPM | macOS, key in the keychain |
| --- | --- | --- |
| Callers | Only the verbs | The same: only the verbs |
| A user that is not a caller | Nothing | Nothing: it cannot open the keychain or its password |
| Root on the machine | Uses the key while it is root, cannot export it | Root can decrypt the keychain file: with permanent authorization its password is stored beside it (equivalent to Linux `--no-tpm`) |
| A stolen disk or backup | Useless without this TPM | With permanent authorization, a copy of `/var/db/aeat` (disk without FileVault, backup, snapshot) is a copy of the key. With a password on each use, it is as safe as that password |
| Password on each use | 12 or more characters; broker backs off and stops before TPM lockout | 16 or more characters (PBKDF2 with a per-install salt): a copied keychain file can be guessed at offline, with no TPM lock |

On macOS, membership of the `admin` group means `sudo`, so `aeat doctor` counts it as a way to root; the `docker` group is not root there, because Docker Desktop runs containers in a VM. The TPM, systemd, `--no-tpm` and `--tpm-key` are for Linux only.

## Documents

- Install, by setup and by machine: [docs/install.md](docs/install.md)
- Commands and examples: [docs/commands.md](docs/commands.md)
- JSON contract: [docs/json-contract.md](docs/json-contract.md)
- AEAT contract notes: [docs/aeat-contract.md](docs/aeat-contract.md)
- Releasing: [docs/releasing.md](docs/releasing.md)
- Verification: [docs/dev/verification.md](docs/dev/verification.md)
- Security reporting: [SECURITY.md](SECURITY.md)

Never commit a certificate, a key, a password, a NIF or a real notification to this repository.

## License

MIT. See [LICENSE](LICENSE).
