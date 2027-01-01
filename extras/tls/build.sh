#!/usr/bin/env bash
# Builds a Kern program that uses std/tls (docs/tls.md):
#
#   extras/tls/build.sh -o app [other kern build options] app.kern
#   extras/tls/build.sh --flags       prints the C and the linker flags
#
# It compiles the bridge and runs `kern build` with a `clang` first on PATH
# that adds the bridge and OpenSSL to the final link only, as `kern build` has
# no option for extra link inputs. Nothing outside a temporary directory, the
# output and Kern's own caches is written.
#
# KERN       the kern to run (default: kern on PATH)
# CC         the clang to run (default: clang on PATH)
# PKG_CONFIG the pkg-config that finds OpenSSL (default: pkg-config)
# KERN_TLS_CFLAGS, KERN_TLS_LIBS  flags used in place of pkg-config's
# KERN_TLS_EXTRA_FLAGS            flags added to the compile and to the link
set -euo pipefail
here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
kern=${KERN:-kern}
pc=${PKG_CONFIG:-pkg-config}

if [ -z "${KERN_TLS_CFLAGS+x}" ] || [ -z "${KERN_TLS_LIBS+x}" ]; then
  if ! "$pc" --atleast-version=3.0 openssl; then
    echo "$0: pkg-config finds no OpenSSL 3.0 or later (docs/tls.md, Setup)" >&2
    exit 1
  fi
fi
cflags=${KERN_TLS_CFLAGS-$("$pc" --cflags openssl)}
libs=${KERN_TLS_LIBS-$("$pc" --libs openssl)}

if [ "${1:-}" = "--flags" ]; then
  echo "cflags: $cflags"
  echo "libs: $libs"
  exit 0
fi
if [ "$#" -eq 0 ]; then
  echo "usage: $0 -o APP [kern build options] FILE.kern... | --flags" >&2
  exit 2
fi

clang=$(command -v "${CC:-clang}") || { echo "$0: clang is not on PATH" >&2; exit 1; }
tmp=$(mktemp -d "${TMPDIR:-/tmp}/kern-tls.XXXXXX")
trap 'rm -rf "$tmp"' EXIT

# shellcheck disable=SC2086 # the flags are lists
"$clang" -std=c11 -O2 -Wall -Wextra -Werror $cflags ${KERN_TLS_EXTRA_FLAGS:-} -c "$here/kern_tls.c" -o "$tmp/kern_tls.o"

mkdir "$tmp/bin"
cat > "$tmp/bin/clang" <<'SHIM'
#!/bin/sh
# Everything but a link goes to the real clang unchanged.
for a in "$@"; do
  case $a in
    -c | -E | -S | -v | --version | -dump* | -print* | '-###') exec "$KERN_TLS_CLANG" "$@" ;;
  esac
done
# shellcheck disable=SC2086
exec "$KERN_TLS_CLANG" "$@" "$KERN_TLS_OBJECT" $KERN_TLS_LINK
SHIM
chmod +x "$tmp/bin/clang"

KERN_TLS_CLANG=$clang KERN_TLS_OBJECT=$tmp/kern_tls.o KERN_TLS_LINK="$libs ${KERN_TLS_EXTRA_FLAGS:-}" \
  PATH="$tmp/bin:$PATH" "$kern" build "$@"
