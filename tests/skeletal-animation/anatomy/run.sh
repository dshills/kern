#!/bin/sh
set -eu
cd "$(dirname "$0")"
export KERN_ROOT="$(cd ../../.. && pwd)"
work=$(mktemp -d "$PWD/test.XXXXXX")
trap 'rm -rf "$work"' EXIT
cp probe.kern "$work"
cp -R ../../../examples/web-graphics/wildlife/anatomy "$work"
cp -R ../../../examples/web-graphics/wildlife/binding "$work"
cat > "$work/kern.mod" <<'MOD'
{"entry":"probe.kern","target":"wasm32","stack_bytes":2097152,"caps":{"probe":["unsafe","ffi"],"scene":["unsafe"]}}
MOD
(cd "$work" && "${KERN:-kern}" build -o doe.wasm)
node check.mjs "$work/doe.wasm"
