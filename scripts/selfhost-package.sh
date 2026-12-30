#!/usr/bin/env bash
# Build a relocatable native compiler and its matching Go-free source kit.
set -euo pipefail
export LC_ALL=C TZ=UTC COPYFILE_DISABLE=1
umask 022
if (( $# > 1 )); then echo 'usage: scripts/selfhost-package.sh [OUTPUT-DIR]' >&2; exit 2; fi
root=$(cd "$(dirname "$0")/.." && pwd -P)
case $(uname -s) in
    Darwin) os=darwin ;;
    Linux) os=linux ;;
    *) echo 'The hosted compiler requires Linux or macOS.' >&2; exit 2 ;;
esac
case $(uname -m) in
    arm64|aarch64) arch=arm64 ;;
    x86_64) arch=amd64 ;;
    *) echo 'Expected an arm64 or x86-64 host.' >&2; exit 2 ;;
esac
name=kern-self-$os-$arch
out=${1:-"$root/dist/seeds"}
mkdir -p "$out"
out=$(cd "$out" && pwd -P)
tmp=$(mktemp -d "$out/.package.XXXXXXXX")
trap 'rm -rf "$tmp"' EXIT
tree="$tmp/$name"
"$root/scripts/selfhost-stage.sh" "$tree"
unset KERN_ROOT
# Always build the shipped binary from the staged sources. The supplied
# compiler is only the input, and may belong to an older revision.
KERN_FRONT=${KERN_FRONT:-"$root/dist/bootstrap/kern-self"} "$tree/scripts/selfhost-rebuild.sh" --trim-paths
cd "$tmp"
boot="$name/dist/bootstrap"
mv "$boot/kern-self" "$boot/kern-seed"
shasum -a 256 < "$boot/kern-seed" | cut -d' ' -f1 > "$boot/seed.sha256"
ln -s kern-seed "$boot/kern-self"
mkdir "$name/bin"
ln -s ../dist/bootstrap/kern-self "$name/bin/kern"
if grep -aFq "$tree/" "$boot/kern-seed"; then
    echo 'Compiler contains the staging path.' >&2; exit 1
fi

# Both BSD tar and GNU tar can write ustar. Normalize ownership, modes,
# ordering and timestamps, including the relative links and gzip header.
find "$name" -type d -exec chmod 755 {} +
find "$name" -type f -exec chmod 644 {} +
chmod 755 "$boot/kern-seed" "$name"/scripts/*.sh
find "$name" -exec touch -h -t 200001010000.00 {} +
if [[ $(tar --version) == *'GNU tar'* ]]; then
    owner=(--owner=0 --group=0 --numeric-owner)
else
    owner=(--uid 0 --gid 0 --uname root --gname root)
fi
archive="$name.tar.gz"
find "$name" -print | sort | tar --format=ustar --no-recursion "${owner[@]}" -cf - -T - | gzip -n -9 > "$archive"
shasum -a 256 "$archive" > "$archive.sha256"

# Exercise the actual archive in a different directory with no checkout
# overrides. Only publish it after compiling and running from PATH works.
mkdir 'unpacked kit'
tar -xzf "$archive" -C 'unpacked kit'
kit="$tmp/unpacked kit/$name"
(
    export PATH="$kit/bin:$PATH"
    cd "$kit/examples/selfhost_ir"
    kern run --opt=release | cmp - <(printf 'sum = 50\n')
    cd "$kit/examples/testing"
    kern test --human --jobs=2 > "$tmp/test.log"
    grep -Fxq '4 passed, 0 failed, 0 mismatched, 0 timed out, 0 skipped' "$tmp/test.log"
)
mv "$archive" "$archive.sha256" "$out/"
echo "Ready  $out/$archive"
cat "$out/$archive.sha256"
