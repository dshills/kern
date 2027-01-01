#!/usr/bin/env bash
# Reproducible release builds of the kern compiler (PLAN.md Phase 5 packaging):
# Linux and macOS on arm64 and amd64, built with -trimpath and a cleared build
# id so that the same source and toolchain produce byte-identical binaries.
# Usage: scripts/release.sh [version]   (default: git describe)
#        scripts/release.sh --selfhost VERSION [NEW-DIRECTORY]
# Output: dist/kern-<version>-<os>-<arch>.tar.gz and dist/SHA256SUMS. Each binary
# reports <version> from `kern version` (-X main.version, specs/release-v0.1).
set -euo pipefail
if [[ ${1:-} == --selfhost ]]; then
  # Native releases require a complete host toolchain for each platform.
  # Start from one committed tree, even if the checkout changes mid-build.
  if (( $# < 2 || $# > 3 )) || [[ $2 != v* || $2 == *[!a-zA-Z0-9.-]* || -z ${3-new} ]]; then
    echo 'usage: scripts/release.sh --selfhost vX.Y.Z[-LABEL] [NEW-DIRECTORY]' >&2
    exit 2
  fi
  root=$(cd "$(dirname "$0")/.." && pwd -P)
  version=$2
  revision=$(git -C "$root" rev-parse --verify HEAD)
  out=${3:-"$root/dist/native/$version/$(uname -s)-$(uname -m)"}
  [[ $out == /* ]] || out="$PWD/$out"
  if [[ -e $out || -L $out ]]; then
    echo "release.sh: output already exists: $out" >&2; exit 1
  fi
  export KERN_FRONT=${KERN_FRONT:-"$root/dist/bootstrap/kern-self"}
  [[ $KERN_FRONT == /* ]] || KERN_FRONT="$PWD/$KERN_FRONT"
  mkdir -p "$(dirname "$out")"
  tmp=$(mktemp -d "$(dirname "$out")/.release.XXXXXXXX")
  trap 'rm -rf "$tmp"' EXIT
  mkdir "$tmp/src"
  git -C "$root" archive "$revision" | tar -xf - -C "$tmp/src"
  cd "$tmp/src"
  file=selfhost/resolve/version.kern
  sed "s/^const KIT_COMMIT: view\[\]u8 = \"\"$/const KIT_COMMIT: view[]u8 = \"${revision:0:12}\"/" "$file" > "$tmp/stamped"
  grep -Fxq "const KIT_COMMIT: view[]u8 = \"${revision:0:12}\"" "$tmp/stamped"
  mv "$tmp/stamped" "$file"
  scripts/selfhost-package-test.sh --output "$tmp/verified" --version "$version"
  cd "$tmp/verified"
  printf '%s\n' "$revision" > REVISION
  shasum -a 256 -- REVISION *.tar.gz > SHA256SUMS
  mkdir "$out"
  mv REVISION ./*.tar.gz ./*.tar.gz.sha256 SHA256SUMS "$out/"
  echo "Verified native release $version from $revision in $out"
  exit 0
fi
cd "$(dirname "$0")/.."
version="${1:-$(git describe --always --tags --dirty)}"
# deterministic archives need GNU tar (gtar from Homebrew on macOS)
TAR="$(command -v gtar || command -v tar)"
if [[ $("$TAR" --version 2>/dev/null) != *"GNU tar"* ]]; then echo "release.sh: GNU tar is required for reproducible archives (brew install gnu-tar)" >&2; exit 1; fi
mkdir -p dist
tmp=$(mktemp -d "$PWD/dist/.release.XXXXXXXX")
trap 'rm -rf "$tmp"' EXIT
export CGO_ENABLED=0 SOURCE_DATE_EPOCH="${SOURCE_DATE_EPOCH:-$(git log -1 --format=%ct)}"
for target in darwin/arm64 darwin/amd64 linux/arm64 linux/amd64; do
  os="${target%/*}"; arch="${target#*/}"
  out="$tmp/kern-${version}-${os}-${arch}"
  mkdir -p "$out"
  GOOS="$os" GOARCH="$arch" go build -trimpath -ldflags="-s -w -buildid= -X main.version=${version}" -o "$out/kern" ./cmd/kern
  cp README.md LICENSE CHANGELOG.md "$out/"
  cp extras/unicode/UNICODE-LICENSE.txt "$out/"
  mkdir -p "$out/extras/sqlite" "$out/extras/tls"
  cp extras/sqlite/sqlite_bridge.c "$out/extras/sqlite/"
  cp extras/tls/kern_tls.{c,h} "$out/extras/tls/"
  mkdir -p "$out/docs/brand" "$out/docs/images"
  cp docs/brand/kern-logo.svg docs/brand/kern-logo-dark.svg "$out/docs/brand/"
  cp docs/images/kray.png "$out/docs/images/"
  cp -R runtime/hosted/src "$out/runtime-hosted-src"
  cp -R runtime/freestanding/src "$out/runtime-freestanding-src"
  # gzip -n leaves the name and time out of the gzip header
  "$TAR" --sort=name --owner=0 --group=0 --numeric-owner --mtime="@${SOURCE_DATE_EPOCH}" -cf - -C "$tmp" "$(basename "$out")" | gzip -n -9 > "$out.tar.gz"
done
(cd "$tmp" && shasum -a 256 -- *.tar.gz > SHA256SUMS)
mv "$tmp"/*.tar.gz "$tmp/SHA256SUMS" dist/
echo "release $version:"; cat dist/SHA256SUMS
