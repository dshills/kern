#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../.."
: "${KERN:?Set KERN to an absolute path to the compiler}"
web=examples/web-graphics
reference=$(mktemp -d)
trap 'rm -rf "$reference"' EXIT
for name in box pavilion block-study; do
    flags=(--project "$web/$name")
    if [[ $name != box ]]; then flags+=(--photographic); fi
    node "$web/build-scenes.mjs" --engine kern --out "dist/kr-$name" "${flags[@]}"
    node "$web/build-scenes.mjs" --engine three --out "$reference" "${flags[@]}"
    cmp "dist/kr-$name/scene.wasm" "$reference/scene.wasm"
done
core=dist/kr-box/core.wasm
node --test tests/kern-render/*.test.mjs
node tests/kern-render/replay.mjs "$core"
node tests/kern-render/frames.mjs "$core" dist/kr-{box,pavilion}/scene.wasm
node tests/kern-render/browser.mjs box pavilion block-study
