#!/usr/bin/env bash
# Required qualification, including installed-compiler and cross-engine checks.
set -euo pipefail
cd "$(dirname "$0")/.."
export KERN_REQUIRE_WASM64=1 CROSS_COMPILE_ONLY=0
for tool in go clang llvm-nm wasm-ld node "${PYTHON:-python3}"; do
    command -v "$tool" >/dev/null || { echo "Missing $tool" >&2; exit 1; }
done
tmp=$(mktemp -d)
tmp=$(cd "$tmp" && pwd)
trap 'rm -rf "$tmp"' EXIT
go version
git rev-parse HEAD
tests/wasm64/probe.sh "$tmp/probes"
for level in 0 2; do
    node tests/wasm64/host.mjs "$tmp/probes/$level.wasm"
done

# A skipped test or an empty suite cannot qualify the compiler.
go test -count=1 -v ./compiler/target ./compiler/backend/wasm | tee "$tmp/tests.log"
go test -count=1 -v -run '^TestWasm' ./compiler/analysis ./compiler/backend/llvm ./cmd/kern | tee -a "$tmp/tests.log"
go test -count=1 -v -run '^TestFixtures$/^negative$/^wasm_' ./tests | tee -a "$tmp/tests.log"
if grep -Eq -- '--- SKIP:|no tests to run' "$tmp/tests.log"; then exit 1; fi
for name in TestResolve TestLibrary TestInspect TestWasmExports TestWasmCheckedExecution TestWasmCLIBuildAndAssembly TestFixtures/negative/wasm_unavailable; do
    grep -Fq -- "--- PASS: $name" "$tmp/tests.log" || { echo "Missing $name" >&2; exit 1; }
done
go build -o "$tmp/kern" ./cmd/kern
(
    cd "$tmp"
    printf '%s\n' 'module math' 'extern "C" func twice(x: i32) -> i32 { return x * 2i32 }' > math.kern
    echo '{"entry":"math.kern","target":"wasm64","output":"math.wasm","caps":{"math":["ffi"]}}' > kern.mod
    ./kern check
    ./kern build
    node -e 'const mod = new WebAssembly.Module(require("node:fs").readFileSync("math.wasm"));
      const inst = new WebAssembly.Instance(mod, {env:{kern_trap(){throw Error("trap")}}});
      require("node:assert/strict").equal(inst.exports.twice(21),42);'
)
tests/wasm64/build.sh "$tmp/kern" "$tmp"
tests/wasm64/verify.sh "$tmp"
