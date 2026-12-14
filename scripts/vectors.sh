#!/usr/bin/env bash
# Downloads the public FNMT test certificates ("Certificados pruebas todas CAs")
# into .dev/vectors/. The archive is never committed.
set -euo pipefail

url="https://www.sede.fnmt.gob.es/documents/10445900/10649507/Certificados_pruebas_todas_CAs.rar"
want="3994d2ccb99d7821de2281ad15714ebbd5156e423572d34890e8f7db2f6878cb"
dir=".dev/vectors"
archive=".dev/Certificados_pruebas_todas_CAs.rar"

mkdir -p .dev
if [ ! -f "$archive" ]; then
  curl -fsSL --max-time 120 -o "$archive.part" "$url"
  mv "$archive.part" "$archive"
fi

got="$(sha256sum "$archive" | cut -d' ' -f1)"
if [ "$got" != "$want" ]; then
  echo "vectors: SHA-256 mismatch: got $got, want $want" >&2
  echo "vectors: the archive changed or the URL moved; the generated vectors still run" >&2
  rm -f "$archive"
  exit 1
fi

rm -rf "$dir"
mkdir -p "$dir"
bsdtar -xf "$archive" -C "$dir"
echo "vectors: extracted into $dir"
find "$dir" -type f \( -iname '*.p12' -o -iname '*.pfx' \) | wc -l | xargs echo "vectors: PKCS#12 files:"
