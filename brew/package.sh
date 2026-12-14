#!/bin/sh
# Generate the Homebrew formula from goreleaser output.
#   usage: brew/package.sh <version> [checksums.txt] [output.rb]
# <version> is the release version without the leading "v" (e.g. 1.2.3).
# Defaults: dist/checksums.txt -> dist/restcli.rb. Nothing is published.
set -eu

VERSION="${1:?usage: $0 <version> [checksums.txt] [output.rb]}"
VERSION="${VERSION#v}"
CHECKSUMS="${2:-dist/checksums.txt}"
OUT="${3:-dist/restcli.rb}"
TEMPLATE="$(dirname "$0")/restcli"

sha() {
  file="restcli_${VERSION}_$1.tar.gz"
  sum=$(awk -v f="$file" '$2 == f { print $1 }' "$CHECKSUMS")
  if [ -z "$sum" ]; then
    echo "package.sh: no checksum for $file in $CHECKSUMS" >&2
    exit 1
  fi
  echo "$sum"
}

DARWIN_ARM64=$(sha darwin_arm64)
DARWIN_AMD64=$(sha darwin_amd64)
LINUX_ARM64=$(sha linux_arm64)
LINUX_AMD64=$(sha linux_amd64)

mkdir -p "$(dirname "$OUT")"
sed -e "s/##VERSION##/$VERSION/g" \
  -e "s/##SHA256_DARWIN_ARM64##/$DARWIN_ARM64/" \
  -e "s/##SHA256_DARWIN_AMD64##/$DARWIN_AMD64/" \
  -e "s/##SHA256_LINUX_ARM64##/$LINUX_ARM64/" \
  -e "s/##SHA256_LINUX_AMD64##/$LINUX_AMD64/" \
  -e '/^# /d' \
  "$TEMPLATE" >"$OUT"
echo "wrote $OUT ($VERSION)"
