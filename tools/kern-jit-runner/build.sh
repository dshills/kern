#!/bin/sh
# Build the optional in-memory runner. Usage: build.sh [--profile] OUTPUT_PATH.
# It needs only a C++ compiler. CXX picks one.
set -eu
flag=
if [ "${1-}" = --profile ]; then flag=-DKERN_JIT_PROFILE; shift; fi
if [ $# -ne 1 ] || [ -z "$1" ]; then echo "usage: $0 [--profile] OUTPUT_PATH" >&2; exit 2; fi
if [ "$(uname -sm)" != 'Darwin arm64' ]; then echo "$0: needs macOS on Apple silicon" >&2; exit 1; fi
# Keep startup light for both one-shot runners and linked test workers.
exec "${CXX:-c++}" $flag -std=c++20 -O2 -fno-exceptions -fno-rtti -Wall -Wextra \
    "$(dirname "$0")/runner.cpp" -o "$1" -Wl,-dead_strip -Wl,-dead_strip_dylibs
