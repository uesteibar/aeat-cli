# Releasing aeat

This page is for the person who publishes releases. It covers what a release holds, how it is built and verified, and the release notes.

## What a release is

A pushed tag `v*` runs `.github/workflows/release.yml`. It publishes six files:

- `aeat_linux_amd64` and `aeat_linux_arm64`
- `aeat_darwin_arm64` and `aeat_darwin_amd64`
- `SHA256SUMS`: the SHA-256 of the four binaries
- `THIRD_PARTY_NOTICES`: the licenses of the Go dependencies compiled into the binary

GitHub also signs a build provenance attestation for the four binaries: this workflow built them from the tag.

A release is as trustworthy as the maintainer's GitHub account. The attestation proves that this repository's workflow built the binary from the tag, and `gh attestation verify` checks it.

The workflow has four jobs. `check` runs `just check` and the vulnerability gate. `linux` builds the Linux binaries with `CGO_ENABLED=0` on Ubuntu and outputs their SHA-256 digests. `macos` builds the macOS binaries on a `macos-15` runner with cgo, because the keychain code calls Security.framework: arm64 natively and amd64 with clang's `-arch x86_64`, both with `-trimpath` and the same ldflags as Linux. The linker signs the arm64 binary ad hoc; the job signs the amd64 one ad hoc with `codesign --sign -`, so the keychain's access list knows both by their code hash. There is no Developer ID and no notarization. The build is `scripts/build-darwin.sh`, which the macOS workflow also runs on every push that touches macOS code, so a release tag is not the first run of it. The two build jobs pass their binaries as artifacts of the run to `release`, the only job with a token that can write: it downloads the two artifacts by exact name, checks each binary against its build-job digest, writes `SHA256SUMS`, attests the four binaries and publishes the release.

The separate `macos.yml` workflow tests aeat on a GitHub macOS runner: `go test ./...` with cgo, the keychain test as root, and the macOS system scenarios. It runs on pushes to `main` that touch darwin code, the keychain, setup, the broker, the system scenarios, `install.sh` or a workflow, on tags, and with `just macos-ci`.

The `ci.yml` workflow runs `just check` on Linux on every push to `main` and on pull requests.

## How releases are verified

- `install.sh`, for the first install. It downloads the binary and `SHA256SUMS` from GitHub over HTTPS with `curl` and checks the SHA-256. When `gh` is installed, it also runs `gh attestation verify` and stops on failure. When `gh` is missing, it says in one line that provenance was not checked and goes on with HTTPS and SHA-256. After copying to the root-owned file, it checks the SHA-256 again before moving it into place. Before it writes or runs anything as root, it checks that only root can change the install folders. On a Mac that is set up, it stages the checked files in a folder that only root reads and hands them to `sudo aeat update --from DIR --version TAG`.
- `sudo aeat update`, for every later version. It downloads the binary and `SHA256SUMS` over HTTPS from the allowed GitHub release hosts and checks the SHA-256 before writing anything. It trusts HTTPS to GitHub plus SHA-256.

## The release notes

The notes of a release are the message of its annotated tag. The workflow reads it through the GitHub API and passes it to `gh release create --notes-file`. A lightweight tag, or one with an empty message, stops the workflow before anything is published. So make the tag annotated:

```sh
git tag -a v0.2.0 -m "v0.2.0

Better notices for expiring notifications.
Security: yes"
git push origin v0.2.0
```

`aeat update` shows the first five lines of the notes, with escape sequences removed.

The line `Security: yes`, on its own line, marks a security release. A CLI that knows of one tells of it after every command, on standard error, until the machine is updated. Use it only for a fix that people must install soon.

## A local build

`just release vX.Y.Z` builds the two Linux binaries and their `SHA256SUMS` in `dist/release/vX.Y.Z` (the macOS ones need cgo and a Mac, so only the workflow builds them) and uploads nothing. To publish a real release with attestations, push an annotated tag.
