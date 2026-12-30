#!/usr/bin/env bash
# Inventory the native backend without running arbitrary fixture binaries.
# The supported runtime cases have separate output checks in the Go suite.
set -euo pipefail
export LC_ALL=C
root=$(cd "$(dirname "$0")/.." && pwd)
front=${KERN_FRONT:-"$root/dist/bootstrap/kern-self"}
if [[ ! -x $front ]]; then
    echo 'Run scripts/selfhost-rebuild.sh or set KERN_FRONT.' >&2
    exit 2
fi
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
compiled=0
unsupported=0
failed=0
for src in "$root"/tests/run/*.kern; do
    name=$(basename "$src")
    if "$front" emit-llvm --release --std "$root/std" "$src" >"$tmp/input.ll" 2>"$tmp/error"; then
        if [[ -s "$tmp/input.ll" ]] && clang -Wno-override-module -c "$tmp/input.ll" -o "$tmp/fixture.o"; then
            echo "COMPILED $name"
            compiled=$((compiled+1))
            continue
        fi
    else
        status=$?
        if [[ $status == 1 && ! -s "$tmp/input.ll" ]] && grep -q ' IR_UNSUPPORTED ' "$tmp/error"; then
            echo "UNSUPPORTED $name $(head -1 "$tmp/error")"
            unsupported=$((unsupported+1))
            continue
        fi
    fi
    echo "FAILED $name" >&2
    cat "$tmp/error" >&2
    failed=$((failed+1))
done
echo "Single-file runtime fixtures  compiled=$compiled unsupported=$unsupported failed=$failed"
[[ $failed == 0 && $unsupported == 0 && $compiled != 0 ]]
