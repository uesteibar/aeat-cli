# Recipes are the interface for people and agents. Go runs through mise.
go := "mise exec -- go"
gofmt := "mise exec -- gofmt"
src := "cmd internal skills tools test"
govulncheck := "golang.org/x/vuln/cmd/govulncheck@v1.11.0"

default:
    @just --list

# Install the toolchain and download the Go modules.
setup:
    mise install
    {{go}} mod download
    {{go}} mod verify

# Format check, vet, tests with the race detector, and shellcheck.
check:
    #!/usr/bin/env bash
    set -euo pipefail
    unformatted="$({{gofmt}} -l $(ls -d {{src}} 2>/dev/null))"
    if [ -n "$unformatted" ]; then echo "gofmt: these files need formatting:"; echo "$unformatted"; exit 1; fi
    echo "gofmt: ok"
    {{go}} vet ./...
    {{go}} vet -tags e2e ./...
    {{go}} vet -tags aeattesthook ./...
    echo "vet: ok"
    {{go}} test -race -count=1 ./...
    # The sh of macOS (bash 3.2) reads the bytes of a non-ASCII character as
    # part of the name before it: ${name} there, not $name. No -P: BSD grep.
    if LC_ALL=C grep -nE '\$[A-Za-z_][A-Za-z0-9_]*[^ -~[:cntrl:]]' install.sh; then
        echo "install.sh: put braces around a variable followed by a non-ASCII character"; exit 1
    fi
    # Present means it runs: a mise shim without a version is on PATH but fails.
    if shellcheck --version >/dev/null 2>&1; then
        shellcheck install.sh scripts/*.sh test/install/testdata/*
        echo "shellcheck: ok"
    else
        echo "shellcheck: not installed, skipped"
    fi

# Static release build of aeat into dist/. The version comes from git describe.
build:
    #!/usr/bin/env bash
    set -euo pipefail
    v="$(git describe --tags --always --dirty 2>/dev/null || echo dev)"
    mkdir -p dist
    CGO_ENABLED=0 {{go}} build -trimpath -ldflags "-s -w -X main.version=$v" -o dist/aeat ./cmd/aeat
    echo "build: dist/aeat $v"
    ./dist/aeat --version

# Known vulnerabilities in the code that aeat calls, in Go and in the modules.
# It needs the network (the Go vulnerability database), so it is not in check.
# It fails when the code calls a vulnerable function.
vuln:
    {{go}} run {{govulncheck}} ./...

# It builds from HEAD into dist/release/VERSION/ with SHA256SUMS. It runs vuln
# first and builds nothing when the code calls a known vulnerability. A pushed
# tag makes the real release: .github/workflows/release.yml builds the same way
# (keep the two in step), attests the binaries and publishes them.
# The macOS binaries need cgo and a Mac, so only the workflow builds them;
# this recipe builds and sums the two Linux ones.
# Local build of the Linux release binaries of VERSION (a tag, like v0.1.0). It uploads nothing.
[positional-arguments]
release version:
    #!/usr/bin/env bash
    set -euo pipefail
    v="$1"
    case "$v" in ''|-*|*[!A-Za-z0-9._+-]*) echo "release: not a valid tag: $v"; exit 2;; esac
    if ! git diff --quiet HEAD; then echo "release: the working tree has changes; commit them first"; exit 1; fi
    if ! {{go}} run {{govulncheck}} ./...; then
        echo "release: govulncheck found a vulnerability that the code calls, or it did not run; nothing built"
        exit 1
    fi
    rev="$(git rev-parse HEAD)"
    out="dist/release/$v"
    rm -rf "$out"
    mkdir -p "$out"
    for arch in amd64 arm64; do
        CGO_ENABLED=0 GOOS=linux GOARCH="$arch" {{go}} build -trimpath -ldflags "-s -w -X main.version=$v" -o "$out/aeat_linux_$arch" ./cmd/aeat
    done
    (cd "$out" && sha256sum aeat_linux_amd64 aeat_linux_arm64 > SHA256SUMS)
    echo "release: $out from $rev"
    cat "$out/SHA256SUMS"
    if [ "$(uname -m)" = x86_64 ]; then "$out/aeat_linux_amd64" --version; fi
    echo
    echo "release: a local build, not uploaded. To publish $v, push the tag: the release workflow builds, attests and uploads."

# Run the fake AEAT in the foreground on free loopback ports. Manifest in .dev/fake/.
fake *args:
    {{go}} run ./cmd/aeat-fake --dir .dev/fake {{args}}

# Start a development instance in .dev/instances/<id>/: fake AEAT and dev broker as processes.
# Options: --id ID, --comparecer on|off, --rate N, --identity rsa|ecdsa|revoked, --no-network.
up *args:
    {{go}} run -tags aeattesthook ./tools/dev up {{args}}

# Run the real CLI against an instance: just cli <id> -- notifications list --json
[positional-arguments]
cli id *args:
    {{go}} run -tags aeattesthook ./tools/dev cli "$@"

# List the pending enrollment requests of an instance, or approve one by its code.
approve id *code:
    {{go}} run -tags aeattesthook ./tools/dev approve {{id}} {{code}}

# Stop the processes of an instance's manifest and remove it (--keep keeps the files).
down id *args:
    {{go}} run -tags aeattesthook ./tools/dev down {{id}} {{args}}

# Run scenarios (one or more names, or all) with the real CLI, each against a fresh instance.
# Transcript in .dev/scenarios/<time>-<rev>/transcript.md.
scenario +names:
    {{go}} run -tags aeattesthook ./tools/scenario {{names}}

# System scenarios (names, or all) in Docker containers with systemd and a software TPM.
# Every Docker resource is named aeat-sys-*. Transcripts in .verify/system/<time>-<rev>/.
system *names:
    {{go}} run ./test/system {{names}}

# Run the macOS job (tests and system scenarios on a GitHub macOS runner) on main, and follow it.
macos-ci:
    #!/usr/bin/env bash
    set -euo pipefail
    gh workflow run macos.yml --ref main
    sleep 5
    gh run watch "$(gh run list --workflow macos.yml --limit 1 --json databaseId -q '.[0].databaseId')" --exit-status

# Record flow A of setup in the Charm interface, in Spanish, in a pseudo terminal in Docker.
# Cast (asciicast v2) and the text of the screen in .verify/ui/<time>-<rev>/.
ui-demo:
    {{go}} run ./test/system ui-demo

# Download the public FNMT test certificates into .dev/vectors/ (SHA-256 pinned).
vectors:
    ./scripts/vectors.sh

# Run check, build, the end-to-end test, all scenarios and, when Docker answers, the system
# scenarios (the summary says when it does not); write .verify/<time>-<rev>/.
verify:
    {{go}} run ./tools/verify

# Read-only contract check against AEAT pre-production. Run by hand.
# Needs AEAT_CONTRACT_PREPROD=yes and the FNMT vectors in .dev/vectors/.
contract-preprod *args:
    {{go}} run ./tools/contract-preprod --vectors .dev/vectors {{args}}
