#!/bin/sh
# Build the optional ORC runner against an installed LLVM's static libraries.
# Usage: build.sh OUTPUT_PATH. LLVM_CONFIG picks llvm-config, CXX the compiler.
set -eu
if [ $# -ne 1 ] || [ -z "$1" ]; then echo "usage: $0 OUTPUT_PATH" >&2; exit 2; fi
if [ "$(uname -sm)" != 'Darwin arm64' ]; then echo "$0: needs macOS on Apple silicon" >&2; exit 1; fi
config=${LLVM_CONFIG:-}
if [ -z "$config" ]; then
    for c in llvm-config /opt/homebrew/opt/llvm/bin/llvm-config; do
        if command -v "$c" >/dev/null 2>&1; then config=$c; break; fi
    done
fi
if [ -z "$config" ]; then echo "$0: llvm-config not found; set LLVM_CONFIG" >&2; exit 1; fi
# A new process links every run, so it must not load the whole of libLLVM.
libs=$("$config" --link-static --libs orcjit jitlink)
system=$("$config" --link-static --system-libs)
# Both are lists of flags. dead_strip_dylibs drops the unused ones.
# shellcheck disable=SC2086
exec "${CXX:-c++}" -std=c++20 -O2 -fno-exceptions -fno-rtti -Wall -Wextra \
    -isystem "$("$config" --includedir)" "$(dirname "$0")/runner.cpp" -o "$1" \
    -L"$("$config" --libdir)" -L/opt/homebrew/lib $libs $system -Wl,-dead_strip -Wl,-dead_strip_dylibs
