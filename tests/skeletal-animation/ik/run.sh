#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../../.."
export KERN_ROOT="$PWD"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
src=tests/skeletal-animation/ik/driver.kern
cp "$src" "$tmp/native.kern"
echo 'func main() -> i32 { return verify() }' >> "$tmp/native.kern"
go build -o "$tmp/reference" ./cmd/kern
for driver in "$tmp/reference" "${KERN_FRONT:-kern}"; do
    echo "$driver"
    "$driver" build --opt="${OPT:-debug}" -o "$tmp/native" "$tmp/native.kern"
    KERN_ALLOC_REPORT=1 "$tmp/native" 2>"$tmp/report" || { echo "fixture failed at $?" ; cat "$tmp/report"; exit 1; }
    cat "$tmp/report"
    if [[ ${OPT:-debug} == debug ]]; then grep -q '"alloc":{"total":0,' "$tmp/report"; fi
    "$driver" build --opt="${OPT:-debug}" --target=wasm32 --stack-bytes=65536 -o "$tmp/legs.wasm" "$src"
    node --input-type=module - "$tmp/legs.wasm" <<'JS'
import {readFileSync} from 'node:fs';
import assert from 'node:assert/strict';
const {instance} = await WebAssembly.instantiate(readFileSync(process.argv[2]), {env:{kern_trap(...args){throw Error(args)}}});
const {memory, verify, metric} = instance.exports;
const bytes = memory.buffer.byteLength;
assert.equal(verify(), 0);
assert.equal(memory.buffer.byteLength, bytes);
console.log('10,000 updates, stable bytes', bytes);
for (const [i, name] of ['flat','ramp','step','unreachable','sliding'].entries()) {
    const peaks = ['drift','penetration','residual','lengthError','kneeStep'];
    console.log(name, ...peaks.map((key,k) =>
        (i === 3 && k < 2 || i > 1 && k === 4) ? key + '=n/a' :
        key + '=' + metric(i,2*k).toPrecision(4) + 'm@' + metric(i,2*k+1)));
}
JS
done
