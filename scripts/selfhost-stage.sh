#!/usr/bin/env bash
# Share one explicit source inventory between packaging and clean recovery.
set -euo pipefail
if [[ $# != 1 || $1 != /* ]]; then
    echo 'usage: scripts/selfhost-stage.sh NEW-ABSOLUTE-DIRECTORY' >&2; exit 2
fi
tree=$1
cd "$(dirname "$0")/.."
mkdir "$tree"
mkdir -p "$tree"/{scripts,compiler/backend/llvm/wasm,examples/selfhost_ir,examples/properties,examples/property_lab,examples/selfhost_parser/syntax,examples/testing/stack,selfhost/ir,selfhost/resolve,runtime/hosted/src,runtime/freestanding/src,std,tests/run,tests/ffi}
for dir in selfhost selfhost/ir selfhost/resolve examples/selfhost_parser/syntax examples/selfhost_ir examples/properties examples/property_lab examples/testing examples/testing/stack std; do
    cp "$dir"/*.kern "$tree/$dir/"
done
for dir in selfhost examples/selfhost_ir examples/properties examples/property_lab examples/testing; do
    cp "$dir/kern.mod" "$tree/$dir/"
done
mkdir -p "$tree/cmd/kern/guide/starter"
cp cmd/kern/kern_lldb.py "$tree/cmd/kern/"
cp cmd/kern/guide/*.md "$tree/cmd/kern/guide/"
cp cmd/kern/guide/starter/{app.kern,app_test.kern,kern.mod} "$tree/cmd/kern/guide/starter/"
cp selfhost/{test_runner.c,profile.c,PACKAGE.md} "$tree/selfhost/"
ln -s ../examples/selfhost_parser/syntax "$tree/selfhost/syntax"
cp runtime/freestanding/src/*.[chS] runtime/freestanding/src/*.ld "$tree/runtime/freestanding/src/"
cp compiler/backend/llvm/wasm/support.c "$tree/compiler/backend/llvm/wasm/"
cp runtime/hosted/src/*.[ch] "$tree/runtime/hosted/src/"
cp scripts/selfhost-{build,rebuild,recovery,stage,package,xcode}.sh "$tree/scripts/"
cp scripts/setup-dev.sh "$tree/scripts/"
cp tests/run/capability_stdlib.{kern,out} "$tree/tests/run/"
cp tests/ffi/roundtrip.{kern,c,out} "$tree/tests/ffi/"
# Include only the optional worker sources. Recipients can build helpers
# for their installed LLVM without packing host-specific binaries.
for tool in kern-llvm-worker kern-lld-worker kern-jit-runner; do
    mkdir -p "$tree/tools/$tool"
    cp "tools/$tool/build.sh" "$tree/tools/$tool/"
done
cp tools/kern-llvm-worker/worker.c tools/kern-llvm-worker/addr.cc "$tree/tools/kern-llvm-worker/"
cp tools/kern-lld-worker/worker.cpp "$tree/tools/kern-lld-worker/"
cp tools/kern-jit-runner/runner.cpp "$tree/tools/kern-jit-runner/"
cp LICENSE CHANGELOG.md "$tree/"
mkdir -p "$tree/extras/unicode"
cp extras/unicode/UNICODE-LICENSE.txt "$tree/extras/unicode/"
mkdir -p "$tree/extras/sqlite" "$tree/extras/tls"
cp extras/sqlite/sqlite_bridge.c "$tree/extras/sqlite/"
cp extras/tls/kern_tls.{c,h} "$tree/extras/tls/"
cp selfhost/PACKAGE.md "$tree/README.md"
