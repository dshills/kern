#!/usr/bin/env bash
# Install optional helpers beside a native kit or local self-hosted compiler.
# Build everything in scratch before replacing any working helper.
set -euo pipefail
unset CDPATH
usage() { echo 'usage: scripts/setup-dev.sh [--jit]' >&2; exit 2; }
(( $# <= 1 )) || usage
root=$(cd "$(dirname "$0")/.." && pwd -P)
bin="$root/dist/bootstrap"
if [[ -x "$root/bin/kern" ]]; then bin="$root/bin"; fi
if [[ ! -x "$bin/kern" ]]; then
    echo 'Install a native kit or build the self-hosted compiler first.' >&2
    exit 1
fi

case ${1-} in
    '') name=kern-dev; helper=kern-lld-worker ;;
    --jit) name=kern-dev-jit; helper=kern-jit-runner ;;
    *) usage ;;
esac
case "$(uname -sm)/$helper" in
    'Darwin arm64/'*|'Linux x86_64/kern-lld-worker') ;;
    *) echo "$helper is unsupported on this host." >&2; exit 1 ;;
esac

tmp=$(mktemp -d "$bin/.setup-dev.XXXXXXXX")
trap 'rm -rf "$tmp"' EXIT
"$root/tools/kern-llvm-worker/build.sh" "$tmp/kern-llvm-worker"
"$root/tools/$helper/build.sh" "$tmp/$helper"
cat > "$tmp/$name" <<'LAUNCH'
#!/bin/sh
# Resolve helpers relative to this launcher even after moving the kit.
set -eu
bin=$(CDPATH= cd -P "${0%/*}" && pwd)
export KERN_LLVM_WORKER="$bin/kern-llvm-worker"
if [ "${0##*/}" = kern-dev-jit ]; then
    export KERN_DEV_JIT="$bin/kern-jit-runner"
    export KERN_DEV_JIT_PREWARM="${KERN_DEV_JIT_PREWARM-1}"
    exec "$bin/kern" dev --engine=jit "$@"
fi
export KERN_DEV_LINKER="$bin/kern-lld-worker"
exec "$bin/kern" dev "$@"
LAUNCH
chmod 755 "$tmp/$name"
for file in kern-llvm-worker "$helper" "$name"; do
    if [[ -d "$bin/$file" ]]; then
        echo "Expected a file at $bin/$file" >&2
        exit 1
    fi
done
for file in kern-llvm-worker "$helper" "$name"; do
    mv -f "$tmp/$file" "$bin/$file"
done
echo "Ready  $bin/$name"
