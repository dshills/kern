#!/usr/bin/env bash
# Run a second hosted CPU without requiring system-wide binary handlers.
set -euo pipefail
export LC_ALL=C
case ${1:-} in
    aarch64-apple-macosx) identity=darwin/arm64; machine=cffaedfe0c000001 ;;
    x86_64-apple-macosx) identity=darwin/amd64; machine=cffaedfe07000001 ;;
    aarch64-unknown-linux-gnu) identity=linux/arm64; machine=b700 ;;
    x86_64-unknown-linux-gnu) identity=linux/amd64; machine=3e00 ;;
    *) echo 'usage: scripts/selfhost-cross-test.sh HOSTED-TRIPLE [EMULATOR [ARG...]]' >&2; exit 2 ;;
esac
target=$1
shift
cd "$(dirname "$0")/.."
export KERN_ROOT="$PWD"
seed=${KERN_FRONT:-"$PWD/dist/bootstrap/kern-self"}
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

# A matching stdout is insufficient when the host can run both CPUs.
check_cpu() {
    local header
    header=$(od -An -tx1 -N20 "$1" | tr -d '[:space:]')
    case $identity in
        darwin/*) [[ ${header:0:16} == "$machine" ]] && return ;;
        linux/*) [[ ${header:0:12} == 7f454c460201 && ${header:36:4} == "$machine" ]] && return ;;
    esac
    echo "Unexpected executable header for $target at $1: $header" >&2
    exit 1
}

# Only the seed gets a target flag. All later stages must infer the CPU.
"$seed" build --target="$target" --opt=release --trim-paths --emit-llvm="$tmp/seed.ll" \
    -o "$tmp/child" selfhost/main.kern
check_cpu "$tmp/child"
"$@" "$tmp/child" --version | grep -F "(self-hosted, $identity)"
"$@" "$tmp/child" build --opt=release --trim-paths --emit-llvm="$tmp/child.ll" \
    -o "$tmp/next" selfhost/main.kern
check_cpu "$tmp/next"
cmp "$tmp/seed.ll" "$tmp/child.ll"
if cmp -s "$tmp/child" "$tmp/next"; then echo 'Compiler binaries match'; fi
"$@" "$tmp/next" build --opt=release --c-source=tests/ffi/roundtrip.c \
    -o "$tmp/ffi" tests/ffi/roundtrip.kern
check_cpu "$tmp/ffi"
"$@" "$tmp/ffi" | cmp - tests/ffi/roundtrip.out

# The normal supervisor re-execs itself, which needs a registered handler.
# Select each compiler test by ordinal so the emulator can run it directly.
"$@" "$tmp/next" build --tests --opt=release -o "$tmp/tests" selfhost/main.kern
check_cpu "$tmp/tests"
"$@" "$tmp/next" build --tests --opt=debug -o "$tmp/debug-tests" selfhost/main.kern
check_cpu "$tmp/debug-tests"
count=$(awk '/^func test_/ { n++ } END { print n+0 }' selfhost/*_test.kern selfhost/*/*_test.kern)
(( count > 0 ))
for ((i=0; i<count; i++)); do
    if ! KERN_ALLOC_REPORT=1 "$@" "$tmp/tests" "$i" 2>"$tmp/report" || [[ -s $tmp/report ]] ||
        ! KERN_ALLOC_REPORT=1 "$@" "$tmp/debug-tests" "$i" 2>"$tmp/report" ||
        ! grep -q '"live":0,"live_bytes":0' "$tmp/report"; then
        cat "$tmp/report" >&2
        echo "Compiler test $i failed on $target" >&2
        exit 1
    fi
done
echo "$target matched LLVM, passed the C callback and $count compiler tests"
