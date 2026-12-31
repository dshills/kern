#!/bin/sh
# Build the optional in-memory runner. Usage: build.sh OUTPUT_PATH.
# It needs only a C++ compiler. CXX picks one.
set -eu
if [ $# -ne 1 ] || [ -z "$1" ]; then echo "usage: $0 OUTPUT_PATH" >&2; exit 2; fi
if [ "$(uname -sm)" != 'Darwin arm64' ]; then echo "$0: needs macOS on Apple silicon" >&2; exit 1; fi
# A new process links every run, so it loads nothing but libSystem.
exec "${CXX:-c++}" -std=c++20 -O2 -fno-exceptions -fno-rtti -Wall -Wextra \
    "$(dirname "$0")/runner.cpp" -o "$1" -Wl,-dead_strip -Wl,-dead_strip_dylibs
