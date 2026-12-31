#!/usr/bin/env bash
# Build a relocatable native compiler and its matching Go-free source kit.
set -euo pipefail
export LC_ALL=C TZ=UTC COPYFILE_DISABLE=1
umask 022
usage() { echo 'usage: scripts/selfhost-package.sh [--version vX.Y.Z[-LABEL]] [OUTPUT-DIR]' >&2; exit 2; }
version=
if [[ ${1:-} == --version ]]; then
    (( $# >= 2 )) && [[ -n $2 ]] || usage
    version=$2
    shift 2
fi
if (( $# > 1 )) || [[ ${1:-} == -* ]]; then usage; fi
root=$(cd "$(dirname "$0")/.." && pwd -P)
source_file=selfhost/resolve/version.kern
# Repacking without an override preserves the label in the kit's sources.
if [[ -z $version ]]; then
    version=$(sed -n 's/^const KIT_VERSION: view\[\]u8 = "\([^"]*\)"$/\1/p' "$root/$source_file")
fi
id='(0|[1-9][0-9]*|[0-9]*[A-Za-z-][0-9A-Za-z-]*)'
tag="^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-${id}(\.${id})*)?$"
if [[ $version != devel && ! $version =~ $tag ]] || (( ${#version} > 48 )); then
    echo 'Expected devel or a version such as v1.2.3-rc.1 (up to 48 characters).' >&2
    exit 2
fi
commit=$(sed -n 's/^const KIT_COMMIT: view\[\]u8 = "\([^"]*\)"$/\1/p' "$root/$source_file")
if [[ -n $commit && ! $commit =~ ^[0-9a-f]{12}$ ]]; then
    echo 'Invalid native kit revision.' >&2; exit 2
fi
# shellcheck source=scripts/selfhost-xcode.sh
source "$root/scripts/selfhost-xcode.sh" "$version"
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
if [[ $version != devel ]]; then name=kern-self-$version-$os-$arch; fi
out=${1:-"$root/dist/seeds"}
mkdir -p "$out"
out=$(cd "$out" && pwd -P)
tmp=$(mktemp -d "$out/.package.XXXXXXXX")
trap 'rm -rf "$tmp"' EXIT
tree="$tmp/$name"
"$root/scripts/selfhost-stage.sh" "$tree"
sed "s/^const KIT_VERSION: .*/const KIT_VERSION: view[]u8 = \"$version\"/" "$tree/$source_file" > "$tmp/version.kern"
mv "$tmp/version.kern" "$tree/$source_file"
unset KERN_ROOT
# Always build the shipped binary from the staged sources. The supplied
# compiler is only the input, and may belong to an older revision.
KERN_NO_RUNTIME_CACHE='' KERN_FRONT=${KERN_FRONT:-"$root/dist/bootstrap/kern-self"} \
    "$tree/scripts/selfhost-rebuild.sh" --trim-paths
cd "$tmp"
boot="$name/dist/bootstrap"
if [[ $os == darwin && $version != devel && ! -s $boot/kern-runtime-release.obj ]]; then
    echo 'Expected a verified Xcode runtime in the macOS release kit.' >&2; exit 1
fi
if [[ -f $boot/kern-runtime-release.obj ]] && grep -aFq "$tree/" "$boot/kern-runtime-release.obj"; then
    echo 'Runtime contains the staging path.' >&2; exit 1
fi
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
chmod 755 "$boot/kern-seed" "$name"/scripts/*.sh "$name"/tools/*/build.sh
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
    kern --version | cmp - <(printf 'kern %s (%sself-hosted, %s/%s)\n' "$version" "${commit:+$commit, }" "$os" "$arch")
    export XDG_CACHE_HOME="$tmp/empty-cache" KERN_NO_RUNTIME_CACHE=''
    kern run --opt=release | cmp - <(printf 'sum = 50\n')
    if [[ -f $kit/dist/bootstrap/kern-runtime-release.obj ]]; then
        support="$XDG_CACHE_HOME/kern-runtime-v1"
        if [[ ! -d $support || -n $(find "$support" -name '*.obj' -print) ]]; then
            echo 'Relocated kit did not reuse its runtime.' >&2; exit 1
        fi
    fi
    cd "$kit/examples/testing"
    kern test --human --jobs=2 > "$tmp/test.log"
    grep -Fxq '4 passed, 0 failed, 0 mismatched, 0 timed out, 0 skipped' "$tmp/test.log"
)
mv "$archive" "$archive.sha256" "$out/"
echo "Ready  $out/$archive"
cat "$out/$archive.sha256"
