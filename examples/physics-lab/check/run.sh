#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../../.."
out=$PWD/dist/physics-study
mkdir -p "$out"
if [[ -z ${KERN:-} ]]; then
    KERN=$out/kern
    go build -o "$KERN" ./cmd/kern
fi
"$KERN" build --target=wasm32 --opt=release -o "$out/ref.wasm" specs/kern-physics/probe/{ring,ring_trace,ring_trace_wasm}.kern
"$KERN" build --target=wasm32 --opt=release -o "$out/lab.wasm" examples/physics-lab/{step,types,models,check/trace}.kern
node examples/physics-lab/check/compare.mjs "$out/ref.wasm" "$out/lab.wasm"
