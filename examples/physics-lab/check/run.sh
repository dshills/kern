#!/usr/bin/env bash
set -euo pipefail
target=${TARGET:-wasm32}
opt=${OPT:-release}
case "$target" in wasm32|wasm64) ;; *) echo "unsupported TARGET: $target" >&2; exit 2 ;; esac
case "$opt" in debug|release) ;; *) echo "unsupported OPT: $opt" >&2; exit 2 ;; esac
if [[ -n ${OUT_DIR:-} ]]; then
    case "$OUT_DIR" in
        /*) out=$OUT_DIR ;;
        *) out=$PWD/$OUT_DIR ;;
    esac
    mkdir -p "$out"
else
    tmp_root=${TMPDIR:-/tmp}
    out=$(mktemp -d "${tmp_root%/}/physics-study.XXXXXX")
    trap 'rm -rf "$out"' EXIT
fi
cd "$(dirname "$0")/../../.."
if [[ -z ${KERN:-} ]]; then
    KERN=$out/kern
    go build -o "$KERN" ./cmd/kern
fi
"$KERN" build --target="$target" --opt="$opt" -o "$out/ref.wasm" specs/kern-physics/probe/{ring,ring_trace,ring_trace_wasm}.kern
"$KERN" build --target="$target" --opt="$opt" -o "$out/lab.wasm" examples/physics-lab/src/{step,types,models}.kern specs/kern-physics/probe/lab_trace.kern
node examples/physics-lab/check/compare.mjs "$out/ref.wasm" "$out/lab.wasm" "$target"
