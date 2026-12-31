#!/bin/sh
# Build against matching LLD and LLVM development packages.
set -eu
if [ "$#" != 1 ]; then echo "usage: $0 OUTPUT" >&2; exit 2; fi
config=${LLVM_CONFIG:-}
if [ -z "$config" ]; then
    for cmd in llvm-config llvm-config-18 /opt/homebrew/opt/llvm/bin/llvm-config; do
        if command -v "$cmd" >/dev/null 2>&1; then config=$cmd; break; fi
    done
fi
if [ -z "$config" ]; then echo 'set LLVM_CONFIG to llvm-config' >&2; exit 1; fi
lib=$("$config" --libdir)
prefix=$("$config" --prefix)
case "$(uname -s)" in
    Darwin) extra=""; driver=MachO; prefix=/opt/homebrew/opt/lld ;;
    Linux) extra="-lz -lzstd"; driver=ELF ;;
    *) echo 'unsupported host' >&2; exit 1 ;;
esac
lld=${LLD_PREFIX:-$prefix}
libs=$("$config" --link-shared --libs)
# llvm-config returns a list of linker flags.
# shellcheck disable=SC2086
exec "${CXX:-c++}" -std=c++20 -O2 -fno-exceptions -fno-rtti -Wall -Wextra \
    -isystem "$lld/include" -isystem "$("$config" --includedir)" \
    "$(dirname "$0")/worker.cpp" -o "$1" -L"$lld/lib" -L"$lib" \
    -Wl,-rpath,"$lld/lib" -Wl,-rpath,"$lib" "-llld$driver" -llldCommon $libs $extra
