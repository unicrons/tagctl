#!/usr/bin/env bash
# install-trufflehog.sh <version> <bin dir>: download a trufflehog release
# archive for this OS and architecture, check it against the SHA-256 pinned
# below and install the binary. Nothing is piped into a shell, and a version
# without a pinned checksum is refused: add its sums here when bumping it
# (from trufflehog_<version>_checksums.txt of the release, signed with cosign).
set -euo pipefail

version=${1:?usage: install-trufflehog.sh <version> <bin dir>}
bindir=${2:?usage: install-trufflehog.sh <version> <bin dir>}
version=${version#v}

os=$(uname -s | tr '[:upper:]' '[:lower:]')
case "$(uname -m)" in
  x86_64 | amd64) arch=amd64 ;;
  arm64 | aarch64) arch=arm64 ;;
  *) echo "install-trufflehog: unsupported architecture $(uname -m)" >&2; exit 1 ;;
esac
archive="trufflehog_${version}_${os}_${arch}.tar.gz"

case "$archive" in
  trufflehog_3.100.2_darwin_amd64.tar.gz) sum=abd5a73baabf48339625fcda60c460db47947614248ef6042e21fa48498cb0fe ;;
  trufflehog_3.100.2_darwin_arm64.tar.gz) sum=a80f1a5414c21d37ca9d3a02db71f5a104e6e0107e2214caed75136475a8786c ;;
  trufflehog_3.100.2_linux_amd64.tar.gz) sum=95768c11ecada399e88df145e9ea00fee3a83f473a63498892b492b168b06ee6 ;;
  trufflehog_3.100.2_linux_arm64.tar.gz) sum=50c31206b9a4e8db118b673af3085d5b4d326d73e472219232724bf0a2685a63 ;;
  *) echo "install-trufflehog: no pinned checksum for $archive; add it to $0" >&2; exit 1 ;;
esac

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

curl -sSfL --proto '=https' --tlsv1.2 -o "$tmp/$archive" \
  "https://github.com/trufflesecurity/trufflehog/releases/download/v${version}/${archive}"

if command -v sha256sum >/dev/null 2>&1; then
  got=$(sha256sum "$tmp/$archive" | cut -d' ' -f1)
else
  got=$(shasum -a 256 "$tmp/$archive" | cut -d' ' -f1)
fi
if [ "$got" != "$sum" ]; then
  echo "install-trufflehog: checksum mismatch for $archive: got $got, want $sum" >&2
  exit 1
fi

tar -xzf "$tmp/$archive" -C "$tmp" trufflehog
mkdir -p "$bindir"
install -m 0755 "$tmp/trufflehog" "$bindir/trufflehog"
echo "installed trufflehog $version into $bindir"
