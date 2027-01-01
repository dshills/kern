#!/usr/bin/env bash
# Link a supported Kern program after bootstrap. No seed or Go invocation.
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
front="$root/dist/bootstrap/kern-self"
if [[ ! -x $front ]]; then front="$root/dist/bootstrap/kern-front"; fi
front=${KERN_FRONT:-"$front"}
if [[ $# -lt 2 || $1 != -o || -z $2 ]]; then
    echo 'usage: scripts/selfhost-build.sh -o OUTPUT [--tests] [--test-hooks] [--release] [--stack-bytes=N] [--c-source=FILE.c] [--sqlite] [--tls] [--sanitize=address|thread] [FILE...]' >&2
    exit 2
fi
output=$2
shift 2
if [[ ! -x $front ]]; then
    echo 'Run scripts/bootstrap.sh first or set KERN_FRONT.' >&2
    exit 2
fi
emitter=emit-llvm
level=-O0
sanitizer=
sqlite=0
tls=0
runtime_flags=(-fno-omit-frame-pointer)
sources=("$root/runtime/hosted/src/kern_rt.c")
front_flags=(--std "$root/std")
while (( $# )); do
    case "$1" in
        --tests) emitter=emit-tests ;;
        --test-hooks) runtime_flags+=(-DKERN_TEST_HOOKS) ;;
        --release) level=-O2; front_flags+=(--release); runtime_flags+=(-DKERN_RELEASE) ;;
        --stack-bytes=*) front_flags+=("$1") ;;
        --tls) tls=1 ;;
        --sqlite) sqlite=1 ;;
        --c-source=*)
            source_file=${1#*=}
            if [[ $source_file != *.c || ! -f $source_file ]]; then
                echo "Expected a C source file: $source_file" >&2
                exit 2
            fi
            if [[ $source_file != /* ]]; then source_file="$PWD/$source_file"; fi
            sources+=("$source_file")
            ;;
        --sanitize=address|--sanitize=thread) sanitizer=${1#*=} ;;
        --sanitize=*) echo "Unsupported sanitizer $1" >&2; exit 2 ;;
        *) break ;;
    esac
    shift
done
if (( tls )); then
    if ! pkg-config --atleast-version=3.0 openssl; then
        echo 'The --tls option requires pkg-config and OpenSSL 3.0 or newer.' >&2
        exit 2
    fi
    flags=$(pkg-config --cflags --libs openssl)
    read -r -a tls_flags <<< "$flags"
    sources+=("$root/extras/tls/kern_tls.c" "${tls_flags[@]}")
fi
if (( sqlite )); then
    sources+=("$root/extras/sqlite/sqlite_bridge.c")
    if command -v pkg-config >/dev/null && pkg-config --exists sqlite3; then
        read -r -a sqlite_flags <<< "$(pkg-config --cflags --libs sqlite3)"
        sources+=("${sqlite_flags[@]}")
    else
        sources+=(-lsqlite3)
    fi
fi
if [[ $emitter == emit-tests ]]; then sources+=("$root/selfhost/test_runner.c"); fi
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
"$front" "$emitter" "${front_flags[@]}" "$@" > "$tmp/program.ll"
target=$(sed -n '1s/^target triple = "\([^"]*\)"$/\1/p;1q' "$tmp/program.ll")
if [[ -n $target ]]; then runtime_flags+=(-target "$target"); fi
if [[ -n $sanitizer ]]; then
    # Clang adds sanitizer attributes to C functions. LLVM input already
    # passed the frontend, so mark every Kern function before optimization.
    # Function attributes precede the section and prefix used by backtraces.
    # Helpers have no section. Reject incomplete or multiline headers.
    awk -v attr="sanitize_$sanitizer" '
        /^define / {
            if (!/[{]$/) exit 1
            if (!sub(/ section "/, " " attr "&")) sub(/ *[{]$/, " " attr " {")
            seen++
        }
        { print }
        END { if (!seen) exit 1 }
    ' "$tmp/program.ll" > "$tmp/checked.ll" || {
        echo "Could not mark generated functions for $sanitizer sanitizer" >&2
        exit 1
    }
    mv "$tmp/checked.ll" "$tmp/program.ll"
    runtime_flags+=("-fsanitize=$sanitizer")
fi
clang -Wno-override-module "${runtime_flags[@]}" "$level" "$tmp/program.ll" \
    "${sources[@]}" -lpthread -lm -o "$output"
