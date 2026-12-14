#!/usr/bin/env bash
# Builds aeat_darwin_arm64 and aeat_darwin_amd64 into OUT on a Mac, as the
# release workflow publishes them: cgo for the Security framework, and an
# ad-hoc signature on amd64 (the linker signs arm64 itself). The macOS
# workflow runs it too, so the release build is proven before any tag.
#
#   scripts/build-darwin.sh VERSION OUT
set -euo pipefail

if [ "$#" -ne 2 ]; then
  echo "usage: scripts/build-darwin.sh VERSION OUT" >&2
  exit 2
fi
version=$1
out=$2
case "$version" in
  '' | -* | *[!A-Za-z0-9._+-]*)
    echo "build-darwin: not a valid version: $version" >&2
    exit 1
    ;;
esac

mkdir -p "$out"
for arch in arm64 amd64; do
  CGO_ENABLED=1 GOOS=darwin GOARCH="$arch" go build -trimpath \
    -ldflags "-s -w -X main.version=$version" -o "$out/aeat_darwin_$arch" ./cmd/aeat
done
codesign --force --sign - "$out/aeat_darwin_amd64"
for arch in arm64 amd64; do
  lipo -archs "$out/aeat_darwin_$arch"
  codesign --verify --verbose "$out/aeat_darwin_$arch"
  codesign --display --verbose=2 "$out/aeat_darwin_$arch" 2>&1 | grep -E '^(Executable|Format|Signature|CDHash)'
done
"$out/aeat_darwin_arm64" --version
