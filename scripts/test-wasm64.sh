#!/usr/bin/env bash
# Required qualification, including installed-compiler and cross-engine checks.
set -euo pipefail
cd "$(dirname "$0")/.."
export KERN_REQUIRE_WASM32=1 KERN_REQUIRE_WASM64=1 CROSS_COMPILE_ONLY=0
selfhost=0
case "$#:${1:-}" in
    0:) ;;
    1:--selfhost) selfhost=1 ;;
    *) echo "usage: scripts/test-wasm64.sh [--selfhost]" >&2; exit 2 ;;
esac
for tool in clang llvm-nm wasm-ld node "${PYTHON:-python3}"; do
    command -v "$tool" >/dev/null || { echo "Missing $tool" >&2; exit 1; }
done
tmp=$(mktemp -d)
tmp=$(cd "$tmp" && pwd)
trap 'rm -rf "$tmp"' EXIT
git rev-parse HEAD
if (( selfhost )); then
    source scripts/selfhost-web.sh
    selfhost_web_setup "$tmp"
else
    go version
    KERN="$tmp/kern"
fi
tests/wasm64/probe.sh "$tmp/probes"
for level in 0 2; do
    node tests/wasm64/host.mjs "$tmp/probes/$level.wasm"
done

if (( !selfhost )); then
    # A skipped test or an empty suite cannot qualify the compiler.
    go test -count=1 -v ./compiler/target ./compiler/backend/wasm | tee "$tmp/tests.log"
    go test -count=1 -v -run '^TestWasm' ./compiler/analysis ./compiler/backend/llvm ./cmd/kern | tee -a "$tmp/tests.log"
    wasm='^Test(Selfhost)?Wasm'
    go test -count=1 -v -o "$tmp/tests.test" -run "^TestFixtures$/^negative$/^wasm_|$wasm" ./tests | tee -a "$tmp/tests.log"
    # Discover suites independently of the run log so a missing width cannot
    # disappear from the checks. Ask the binary that just ran, which saves
    # linking it twice. Only these three tests run without subtests.
    suites=$(cd tests && "$tmp/tests.test" -test.list "$wasm" | grep -E "$wasm" |
        grep -Ev '^TestSelfhostWasm(Diagnostics|Widths|SourceCommands)$')
    if grep -Eq -- '--- SKIP:|no tests to run' "$tmp/tests.log"; then exit 1; fi
    for name in TestResolve TestLibrary TestLibraryExecution TestInspect TestWasmExports \
        TestWasmCheckedExecution TestWasmCLIBuildAndAssembly TestFixtures/negative/wasm_unavailable.kern \
        TestSelfhostWasmSourceCommands TestSelfhostWasmDiagnostics TestSelfhostWasmWidths; do
        grep -Fq -- "--- PASS: $name (" "$tmp/tests.log" || { echo "Missing $name" >&2; exit 1; }
    done
    while IFS= read -r suite; do
        for arch in wasm32 wasm64; do
            grep -Fq -- "--- PASS: $suite/$arch (" "$tmp/tests.log" || { echo "Missing $suite/$arch" >&2; exit 1; }
        done
    done <<< "$suites"
    go build -o "$KERN" ./cmd/kern
fi
(
    cd "$tmp"
    printf '%s\n' 'module math' 'extern "C" func twice(x: i32) -> i32 { return x * 2i32 }' > math.kern
    echo '{"entry":"math.kern","target":"wasm64","output":"math.wasm","caps":{"math":["ffi"]}}' > kern.mod
    "$KERN" check
    "$KERN" build
    node -e 'const mod = new WebAssembly.Module(require("node:fs").readFileSync("math.wasm"));
      const inst = new WebAssembly.Instance(mod, {env:{kern_trap(){throw Error("trap")}}});
      require("node:assert/strict").equal(inst.exports.twice(21),42);'
)
tests/wasm64/build.sh "$KERN" "$tmp"
tests/wasm64/verify.sh "$tmp"
if (( selfhost )); then selfhost_web_finish; fi
