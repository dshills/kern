#!/bin/sh
# Builds the optional LLVM worker against an installed LLVM (18 or newer).
# Usage: build.sh OUTPUT_PATH
# LLVM_CONFIG picks the llvm-config to use, CC the C compiler.
set -eu

if [ $# -ne 1 ] || [ -z "$1" ]; then
    echo "usage: $0 OUTPUT_PATH" >&2
    exit 2
fi
out=$1
src=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/worker.c

config=${LLVM_CONFIG:-}
if [ -z "$config" ]; then
    for c in llvm-config llvm-config-18 /opt/homebrew/opt/llvm/bin/llvm-config; do
        if command -v "$c" >/dev/null 2>&1; then config=$c; break; fi
    done
fi
if [ -z "$config" ]; then
    echo "$0: llvm-config not found; set LLVM_CONFIG" >&2
    exit 1
fi

libdir=$("$config" --libdir)
libs=$("$config" --link-shared --libs)
# Only the include path: --cflags carries flags for LLVM's own compiler.
# $libs is a list of flags, so it is split on purpose.
# shellcheck disable=SC2086
exec "${CC:-cc}" -std=gnu11 -pthread -O2 -Wall -Wextra -isystem "$("$config" --includedir)" \
    -o "$out" "$src" -L"$libdir" -Wl,-rpath,"$libdir" $libs
