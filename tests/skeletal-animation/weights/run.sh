#!/bin/sh
set -eu
cd "$(dirname "$0")"
export KERN_ROOT="$(cd ../../.. && pwd)"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
if [ -z "${KERN:-}" ]; then
    KERN="$work/kern"
    (cd "$KERN_ROOT" && go build -o "$KERN" ./cmd/kern)
fi
cp probe.kern "$work"
for name in anatomy binding weights; do
    cp -R "$KERN_ROOT/examples/web-graphics/wildlife/$name" "$work"
done
cat > "$work/kern.mod" <<'MOD'
{"entry":"probe.kern","target":"wasm32","stack_bytes":524288,"caps":{"probe":["ffi"],"scene":["unsafe"]}}
MOD
(cd "$work" && "$KERN" build --opt=release -o doe.wasm)
node check.mjs "$work/doe.wasm"
