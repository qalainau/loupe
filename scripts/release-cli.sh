#!/usr/bin/env bash
# Build the CLI release archives into dist/ and update SHA256SUMS. Does not upload anything.
# Usage: scripts/release-cli.sh <version>   (e.g. 0.3.1; must match `const version` in cmd/loupe/main.go)
set -euo pipefail

if [ $# -ne 1 ]; then
  echo "usage: $0 <version>" >&2
  exit 2
fi
VERSION="${1#v}"

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

SRC_VERSION="$(sed -n 's/^const version = "\(.*\)"$/\1/p' cmd/loupe/main.go)"
if [ "$SRC_VERSION" != "$VERSION" ]; then
  echo "error: cmd/loupe/main.go has version \"$SRC_VERSION\", not \"$VERSION\"" >&2
  exit 1
fi

if command -v sha256sum >/dev/null 2>&1; then
  sha256() { sha256sum "$@"; }
else
  sha256() { shasum -a 256 "$@"; }
fi

DIST="$ROOT/dist"
STAGE="$(mktemp -d "${TMPDIR:-/tmp}/loupe-release.XXXXXX")"
trap 'rm -rf "$STAGE"' EXIT
mkdir -p "$DIST"

ARCHIVES=""
for target in darwin/amd64 darwin/arm64 linux/amd64 linux/arm64 windows/amd64 windows/arm64; do
  os="${target%/*}"
  arch="${target#*/}"
  bin="loupe"
  ext="tar.gz"
  if [ "$os" = "windows" ]; then
    bin="loupe.exe"
    ext="zip"
  fi
  name="loupe_${VERSION}_${os}_${arch}"
  dir="$STAGE/$name"
  mkdir -p "$dir"
  echo "building $name"
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -trimpath -ldflags "-s -w" -o "$dir/$bin" ./cmd/loupe
  cp LICENSE THIRD_PARTY_NOTICES.md "$dir/"
  rm -f "$DIST/$name.tar.gz" "$DIST/$name.zip"
  if [ "$ext" = "zip" ]; then
    (cd "$dir" && zip -q -X "$DIST/$name.zip" "$bin" LICENSE THIRD_PARTY_NOTICES.md)
  else
    (cd "$dir" && tar -czf "$DIST/$name.tar.gz" "$bin" LICENSE THIRD_PARTY_NOTICES.md)
  fi
  ARCHIVES="$ARCHIVES $name.$ext"
done

# Replace only this version's CLI lines; keep any other line (adapter packages) already in SHA256SUMS.
SUMS="$DIST/SHA256SUMS"
NEW="$STAGE/SHA256SUMS.new"
: > "$NEW"
if [ -f "$SUMS" ]; then
  grep -v -E "[[:space:]]\*?loupe_${VERSION}_(darwin|linux|windows)_" "$SUMS" >> "$NEW" || true
fi
(cd "$DIST" && for f in $ARCHIVES; do sha256 "$f"; done) >> "$NEW"
sort -k2 "$NEW" > "$SUMS"

echo
echo "Built in $DIST. Nothing was uploaded. To publish, run:"
echo
printf '  gh release upload v%s' "$VERSION"
for f in $ARCHIVES; do printf ' dist/%s' "$f"; done
echo ' dist/SHA256SUMS --clobber'
