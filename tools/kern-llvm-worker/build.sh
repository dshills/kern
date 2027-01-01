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
if [ "${KERN_LLVM_JEMALLOC:-0}" = 1 ] && [ "${KERN_LLVM_LINUX_RELEASE:-0}" != 1 ]; then
    echo "$0: KERN_LLVM_JEMALLOC requires KERN_LLVM_LINUX_RELEASE=1" >&2
    exit 2
fi
if [ "${KERN_LLVM_STATIC:-0}" = 1 ] && [ "${KERN_LLVM_LINUX_RELEASE:-0}" != 1 ]; then
    echo "$0: KERN_LLVM_STATIC requires KERN_LLVM_LINUX_RELEASE=1" >&2
    exit 2
fi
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
if [ "${KERN_LLVM_STATIC:-0}" = 1 ]; then
    # Only the host target is initialized. Keep the C API parser and
    # optimization pipelines, with their system dependencies last.
    libs=$("$config" --link-static --libs --system-libs core native irreader passes)
else
    libs=$("$config" --link-shared --libs)
fi
# Optional ELF address significance tables require a matching C++ header.
if [ "${KERN_LLVM_LINUX_RELEASE:-0}" = 1 ]; then
    tmp=$(mktemp -d)
    trap 'rm -rf "$tmp"' EXIT
    inc=$("$config" --includedir)
    # LLVM allocates through the process allocator. Keep jemalloc ahead of
    # libLLVM and libc even when the linker defaults to --as-needed.
    set --
    if [ "${KERN_LLVM_JEMALLOC:-0}" = 1 ]; then
        set -- -Wl,--push-state,--no-as-needed -l:libjemalloc.so.2 -Wl,--pop-state
    fi
    "${CC:-cc}" -std=gnu11 -O2 -pthread -Wall -Wextra -isystem "$inc" -DKERN_LINUX_RELEASE -c "$src" -o "$tmp/worker.o"
    # shellcheck disable=SC2086
    "${CXX:-c++}" -std=c++17 -O2 -pthread -isystem "$inc" "${src%/*}/addr.cc" "$tmp/worker.o" \
        -o "$out" "$@" -L"$libdir" -Wl,-rpath,"$libdir" $libs
    exit 0
fi
# Only the include path: --cflags carries flags for LLVM's own compiler.
# $libs is a list of flags, so it is split on purpose.
# shellcheck disable=SC2086
exec "${CC:-cc}" -std=gnu11 -pthread -O2 -Wall -Wextra -isystem "$("$config" --includedir)" \
    -o "$out" "$src" -L"$libdir" -Wl,-rpath,"$libdir" $libs
