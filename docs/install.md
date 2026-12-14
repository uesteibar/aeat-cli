# Install aeat-cli

This page tells you which setup to choose, and for your setup, on which machine you run each command.

## Two machines, two roles

aeat-cli has two roles. The same program, `aeat`, does both.

| Role | What it does | Has the certificate |
|---|---|---|
| **Broker** | Keeps the certificate and talks to the AEAT. `sudo aeat setup` installs it as a system service. | Yes |
| **aeat-cli** | The commands that you, a script or an agent run: `aeat notifications list`, `aeat declarations list`… They ask the broker. | No |

In this page:

- **The broker machine** is the machine that keeps the certificate.
- **The machine where you use aeat-cli** is the machine where you run `aeat notifications …` and the other commands.

## 1. Choose your setup

| | Setup A: one machine | Setup B: broker on another machine |
|---|---|---|
| Broker | On the machine where you use aeat-cli | On a separate device: a Raspberry Pi, a home server, another computer |
| Machines | 1 | 2, connected through the network (for example Tailscale) |
| Broker machine | Linux with systemd, or macOS 14 or later | Linux with systemd, 64-bit (`x86_64` or `aarch64`). Not macOS |
| Root on the machine where you use aeat-cli | Can use the key while it is root | Gets only the commands of aeat-cli, never the key |
| Choose it when | No program on that machine can become root | A program on the machine where you use aeat-cli could become root: membership of `docker`, `sudo` without a password |

Both setups can also limit **who** on the machine can use aeat-cli (lever 1): give whoever uses aeat-cli its own user and add only that user (`sudo aeat callers add USER`). See [Security model](../README.md#security-model).

NixOS is not supported: `aeat` looks for system tools only in `/usr/bin`, `/bin`, `/usr/sbin`, and `/sbin`.

## 2. Before you start, on every machine

Install `aeat`. The same command runs on every machine, for both roles:

```sh
curl -fsSL https://raw.githubusercontent.com/uesteibar/aeat-cli/main/install.sh | sh
```

The command only copies the program to `/usr/local/bin/aeat`; it does not decide the role of the machine. If `gh` is installed, the script also checks the GitHub build attestation with `gh attestation verify` and stops on failure. Without `gh`, it prints a warning line and relies on HTTPS and SHA-256.

## 3. Setup A: one machine

Everything happens on the same machine.

| Step | Command | Notes |
|---|---|---|
| 1 | Install, see section 2 | |
| 2 | `cp tu-certificado.p12 /dev/shm/` | Linux: `/dev/shm` is in memory. macOS has no `/dev/shm`: use the path of the file |
| 3 | `sudo aeat setup --cert /dev/shm/tu-certificado.p12` | You type the password of the `.p12` here, in your terminal. Setup deletes the `.p12` at the end: keep a master copy on another device |
| 4 | Answer **En esta máquina** (*On this machine*) to **¿Dónde quieres usar aeat-cli?** | |
| 5 | Open a new terminal, then `aeat status` | Setup adds your user to the group `aeat`. A terminal that was open before setup does not have the group yet |

## 4. Setup B: broker on another machine

| Step | Where | Command | Notes |
|---|---|---|---|
| 1 | Machine where you use aeat-cli | `sudo aeat uninstall` | Only if this machine had a broker before (setup A) |
| 2 | Both machines | Install, see section 2 | |
| 3 | Broker machine | Copy the `.p12` to `/dev/shm/tu-certificado.p12` | For example with `scp` from the computer that keeps your master copy |
| 4 | Broker machine | `sudo aeat setup --cert /dev/shm/tu-certificado.p12` | Add `--no-tpm` on a device without a TPM chip (a Raspberry Pi). You type the password of the `.p12` here |
| 5 | Broker machine | Answer **En otra máquina** (*On another machine*) to **¿Dónde quieres usar aeat-cli?** | This machine then only keeps the certificate |
| 6 | Broker machine | Answer the address to **¿En qué dirección quieres que aeat-cli llame a este broker?** | Choose the Tailscale name, for example `broker.tu-tailnet.ts.net`. The broker listens on port 7443 |
| 7 | Machine where you use aeat-cli | `aeat connect broker.tu-tailnet.ts.net` | As the user that will use aeat-cli, without `sudo`. It prints a code and waits |
| 8 | Broker machine | `sudo aeat callers approve CODE` | Check that the code, the machine and the user are the ones of step 7, then answer `y`. The code binds the broker key and client key so an attacker cannot get their own key approved on your broker. At the first `aeat connect`, however, the client trusts the broker that answers: if an impostor answered first, `callers approve` on the real broker will not find that code |
| 9 | Machine where you use aeat-cli | `aeat status` | Shows `Broker en marcha` with the address of the broker machine |
| 10 | Broker machine | `aeat doctor` | Checks the device. Then do the checks of section 5 |

### On a Raspberry Pi

- The kernel must be 64-bit: `uname -m` must say `aarch64`. A Raspberry Pi 3 or later with Raspberry Pi OS of 32 bits often has the 64-bit kernel installed (`/boot/firmware/kernel8.img`). Add `arm_64bit=1` under `[all]` in `/boot/firmware/config.txt` and restart. The rest of the system can stay 32-bit: `aeat` needs no library of the system.
- A Raspberry Pi has no TPM chip: use `--no-tpm`. A copy of its SD card is then a copy of your key. Keep the device in a safe place.
- In the Tailscale admin console, disable key expiry for the device. Otherwise the broker loses the network when the key of the node expires.

## 5. Setup B: make sure that the machine where you use aeat-cli cannot administer the broker machine

Setup B protects the key only when nothing on the machine where you use aeat-cli can become root on the broker machine. Check each item:

1. **No direct SSH login.** From the machine where you use aeat-cli, `ssh USER@BROKER true` must fail.
2. **No SSH login through another machine.** A program on the machine where you use aeat-cli can use every computer that it can reach, for example your laptop through an SSH bridge. If your laptop can log in to the broker machine with a key, so can that program. Remove those keys from `~/.ssh/authorized_keys` on the broker machine, or log in only with a password.
3. **`sudo` asks for a password on the broker machine.** Raspberry Pi OS lets the first user run `sudo` without a password. Test it with `sudo -k; sudo -n true`: it must fail. To fix it, remove the `NOPASSWD` rule for that user in `/etc/sudoers.d/` (use `sudo visudo -f FILE`).
4. **No Tailscale SSH** to the broker machine (`tailscale up` without `--ssh`), and no token on the machine where you use aeat-cli that can change your Tailscale access rules.

## 6. Later

| Task | Where | Command |
|---|---|---|
| Update the broker | Broker machine | `sudo aeat update` |
| Update aeat-cli on a machine without a broker | Machine where you use aeat-cli | The install command of section 2 |
| Renew the certificate | Broker machine | `sudo aeat setup --cert NEW.p12` |
| Add another machine or user | That machine, then the broker machine | `aeat connect HOST`, then `sudo aeat callers approve CODE` |
| Remove a machine or user | Broker machine | `sudo aeat callers list`, then `sudo aeat callers remove NAME` |
| Uninstall the broker | Broker machine | `sudo aeat uninstall` |
| Stop using a broker on another machine | Broker machine, then the machine where you use aeat-cli | `sudo aeat callers remove HOST/USER`, then delete `~/.config/aeat` and `/usr/local/bin/aeat` |
