#!/usr/bin/env bash
# Compile the fixture runner with the compiler under test. No Go bootstrap.
set -euo pipefail
export LC_ALL=C
root=$(cd "$(dirname "$0")/.." && pwd -P)
front=${KERN_FRONT:-"$root/dist/bootstrap/kern-self"}
if [[ ! -x $front ]]; then
    echo 'Set KERN_FRONT to a trusted Kern compiler or run scripts/selfhost-rebuild.sh first.' >&2
    exit 2
fi
if [[ $front != /* ]]; then front="$PWD/$front"; fi
jobs=${KERN_JOBS:-4}
if [[ ! $jobs =~ ^[1-9][0-9]*$ ]]; then echo 'KERN_JOBS must be a positive integer.' >&2; exit 2; fi
tmp=$(mktemp -d)
tmp=$(cd "$tmp" && pwd -P)
trap 'rm -rf "$tmp"' EXIT
ulimit -c 0
unset KERN_ROOT KERN_STACK_BYTES
export KERN_BACKTRACE=0 KERN_ALLOC_REPORT=0
if (( $# == 0 )); then
    set -- "$root"/tests/{run,trap,concurrency,concurrency/litmus}/*.kern "$root"/tests/{run,trap}/*/
fi
index=0
for path in "$@"; do
    if [[ $path != /* ]]; then path="$PWD/$path"; fi
    path=${path%/}
    # Project imports resolve relative to the working directory. Let the
    # program run in a private copy even if it creates or overwrites files.
    if [[ -d $path ]]; then
        index=$((index + 1))
        mkdir "$tmp/$index"
        cp -R "$path" "$tmp/$index/"
        path="$tmp/$index/${path##*/}"
    fi
    printf '%s\0' "$path"
done > "$tmp/list"
cd "$tmp"
"$front" build -o "$tmp/runner" "$root/tools/kern-fixtures/main.kern"
# One private working directory per case, including fixtures that create files.
export TMPDIR="$tmp"
status=0
xargs -0 -n 1 -P "$jobs" "$tmp/runner" "$front" < list > results || status=$?
sort results
awk '/^PASS / {p++; runs+=$2} /^SKIP / {s++} END {
    printf "%d fixtures passed, %d executions, %d skipped, %d failed\n", p, runs, s, n-p-s
    if (p+s!=n || p==0) exit 1
}' n="$#" results
exit "$status"
