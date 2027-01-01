#!/usr/bin/env bash
# Build, move, rebuild and repack using only the files a recipient gets.
set -euo pipefail
output=
if [[ ${1:-} == --output && -n ${2:-} ]]; then
    output=$2
    [[ $output == /* ]] || output="$PWD/$output"
    shift 2
fi
if (( $# != 0 )) && [[ $# != 2 || $1 != --version ]]; then
    echo 'usage: scripts/selfhost-package-test.sh [--output NEW-DIRECTORY] [--version vX.Y.Z[-LABEL]]' >&2
    exit 2
fi
version=${2-devel}
root=$(cd "$(dirname "$0")/.." && pwd -P)
# The package, rebuild and byte-for-byte repack must use the same SDK.
# shellcheck source=scripts/selfhost-xcode.sh
source "$root/scripts/selfhost-xcode.sh" "$version"
commit=$(sed -n 's/^const KIT_COMMIT: view\[\]u8 = "\([^"]*\)"$/\1/p' "$root/selfhost/resolve/version.kern")
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir "$tmp/bin" "$tmp/another location"
cat > "$tmp/bin/go" <<'SH'
#!/bin/sh
touch "$KERN_GO_INVOKED"
exit 1
SH
chmod +x "$tmp/bin/go"
export KERN_GO_INVOKED="$tmp/go-invoked" PATH="$tmp/bin:$PATH"
for invalid in '' '../other' 'v1.2.3/' 'v1.2.3-rc"' 'v1.2.3-' 'v01.2.3' 'v1.2.3-rc.01' "v1.2.3-$(printf '%050d' 0)"; do
    status=0
    "$root/scripts/selfhost-package.sh" --version "$invalid" "$tmp/rejected" > "$tmp/log" 2>&1 || status=$?
    if [[ $status != 2 || -e "$tmp/rejected" ]]; then
        echo "Did not reject invalid kit version '$invalid' before staging" >&2
        exit 1
    fi
done
if [[ $(uname -s) == Darwin && $version != devel ]]; then
    if DEVELOPER_DIR="$tmp/no-xcode" "$root/scripts/selfhost-package.sh" "$@" "$tmp/rejected" > "$tmp/log" 2>&1; then
        echo 'Packaged a macOS release without Xcode.' >&2
        exit 1
    fi
    grep -Fq 'require full Xcode' "$tmp/log"
    # A stale SDKROOT from the calling shell must not make it into a kit.
    SDKROOT="$tmp/stale-sdk" "$root/scripts/selfhost-package.sh" "$@" "$tmp/one"
else
    "$root/scripts/selfhost-package.sh" "$@" "$tmp/one"
fi
unset KERN_FRONT KERN_FRONT_SHA256 KERN_ROOT
cd "$tmp/one"
shasum -a 256 -c ./*.tar.gz.sha256
archives=(*.tar.gz)
name=${archives[0]%.tar.gz}
if [[ $version == devel ]]; then
    [[ $name == kern-self-linux-* || $name == kern-self-darwin-* ]]
else
    [[ $name == "kern-self-$version-"* ]]
fi
tar -xzf "$name.tar.gz" -C "$tmp/another location"
cd "$tmp/another location/$name"
cmp "$root/CHANGELOG.md" CHANGELOG.md
cmp "$root/extras/unicode/UNICODE-LICENSE.txt" extras/unicode/UNICODE-LICENSE.txt
for source in extras/sqlite/sqlite_bridge.c extras/tls/kern_tls.{c,h}; do
    cmp "$root/$source" "$source"
done
test -x scripts/setup-dev.sh
cmp "$root/scripts/setup-dev.sh" scripts/setup-dev.sh
for source in kern-llvm-worker/worker.c kern-llvm-worker/addr.cc kern-lld-worker/worker.cpp kern-jit-runner/runner.cpp; do
    builder="tools/${source%/*}/build.sh"
    test -x "$builder"
    cmp "$root/$builder" "$builder"
    cmp "$root/tools/$source" "tools/$source"
done
if [[ -n $(find . \( -name '*.go' -o -name go.mod -o -name kern0 -o -name kern-front \) -print) ]]; then
    echo 'Go bootstrap files in the package' >&2; exit 1
fi

# No compiler should execute before the packaged seed pin passes.
boot=dist/bootstrap
mv "$boot/kern-seed" "$tmp/original"
cat > "$boot/kern-seed" <<'SH'
#!/bin/sh
touch "$KERN_UNVERIFIED"
exit 1
SH
chmod +x "$boot/kern-seed"
if KERN_UNVERIFIED="$tmp/ran" scripts/selfhost-rebuild.sh > "$tmp/log" 2>&1; then
    echo 'Accepted a changed seed' >&2; exit 1
fi
grep -Fq 'does not match seed.sha256' "$tmp/log"
test ! -e "$tmp/ran"
mv "$tmp/original" "$boot/kern-seed"

# Simulate a recipient with a different Clang driver. Count actual C
# compilations so a fallback cannot masquerade as a hit.
(
    REAL_CLANG=$(command -v clang)
    export REAL_CLANG JOBS="$tmp/runtime-jobs" KERN_NO_RUNTIME_CACHE=''
    mkdir "$tmp/other-clang"
    cat > "$tmp/other-clang/clang" <<'SH'
#!/bin/sh
case " $* " in
    *" -### "*|*" -E "*) ;;
    *" -x cpp-output "*|*"kern_rt.c "*) echo runtime >> "$JOBS" ;;
esac
exec "$REAL_CLANG" "$@"
SH
    chmod +x "$tmp/other-clang/clang"
    other_path="$tmp/other-clang:$PATH"
    check_runtime() {
        : > "$JOBS"
        PATH="$other_path" XDG_CACHE_HOME="$tmp/$1" bin/kern run --opt=release examples/selfhost_ir/main.kern > "$tmp/sum"
        printf 'sum = 50\n' | cmp - "$tmp/sum"
        local count
        count=$(wc -l < "$JOBS")
        # A cold miss compiles either the whole runtime or all three parts.
        if [[ $2 == miss ]]; then
            (( count == 1 || count == 3 ))
        else
            (( count == 0 ))
        fi
    }
    check_runtime changed-driver miss
    check_runtime changed-driver hit
    PATH="$other_path" scripts/selfhost-rebuild.sh --runtime-only
    test -L "$boot/kern-self"
    test "$(shasum -a 256 < "$boot/kern-seed" | cut -d' ' -f1)" = "$(cat "$boot/seed.sha256")"
    check_runtime refreshed-driver hit
)

scripts/selfhost-rebuild.sh
test ! -L "$boot/kern-self"
cmp "$boot/kern-seed" "$boot/kern-self"
bin/kern --help > "$tmp/help"
grep -Fq 'Kern native compiler' "$tmp/help"
bin/kern help dev > "$tmp/help"
grep -Fq -- '--stdio' "$tmp/help"
bin/kern dev --help | cmp - "$tmp/help"
# Exercise first use from outside the relocated kit with Go blocked.
(
    export PATH="$PWD/bin:$PATH"
    cd "$tmp"
    for topic in "$root"/cmd/kern/guide/*.md; do
        name_md=${topic##*/}
        kern guide "${name_md%.md}" | cmp - "$topic"
    done
    kern guide --search 'virtual' | grep -F 'verification' > "$tmp/time-topic"
    kern guide --search BoUnDs > "$tmp/topics"
    grep -Fq 'costs' "$tmp/topics"
    kern doctor --json --target=native > "$tmp/tools"
    grep -Fq "\"version\":\"$version\"" "$tmp/tools"
    kern doctor > "$tmp/human"
    grep -Fq "Kern $version · " "$tmp/human"
    grep -Fq '"native":true' "$tmp/tools"
    kern new 'first project'
    cd 'first project'
    # All project commands should see the same bundled prelude, even
    # if the working directory has an unrelated std directory.
    mkdir std
    for command in resolve types emit-ir emit-llvm emit-tests; do
        kern "$command" > "$tmp/$command"
        test -s "$tmp/$command"
    done
    if kern types --std std > "$tmp/override" 2> "$tmp/override.err"; then
        echo 'Ignored explicit --std directory' >&2
        exit 1
    fi
    grep -Fq 'missing prelude' "$tmp/override.err"
    rmdir std
    kern dev --once > "$tmp/first-test" 2>&1
    grep -Fq '1 passed' "$tmp/first-test"
    kern run | cmp - <(printf '42\n')
    # Ordinary tests cross-check the engines. Hide Clang as well as Go
    # and check that the installed driver explains the reduced coverage.
    kern test > "$tmp/matrix"
    grep -Fq '"configurations":[{"engine":"interp","opt":"debug"},{"engine":"interp","opt":"release"},{"engine":"native","opt":"debug"},{"engine":"native","opt":"release"}],"skipped":[]' "$tmp/matrix"
    compiler=$(command -v kern)
    PATH='' "$compiler" test > "$tmp/no-clang"
    grep -Fq '"configurations":[{"engine":"interp","opt":"debug"},{"engine":"interp","opt":"release"}],"skipped":[{"engine":"native","reason":"clang not found on PATH"}]' "$tmp/no-clang"
    # Check a whole edit loop with only the relocated compiler on PATH.
    printf '%s\n' check 'run {"engine":"interp"}' test 'run {"engine":"interp"}' |
        PATH="$(dirname "$(command -v kern)")" kern dev --stdio --engine=interp > "$tmp/edit-loop"
    [[ $(grep -Fc '"ok":true' "$tmp/edit-loop") == 4 ]]
    [[ $(grep -Fc '"stdout":"42\n"' "$tmp/edit-loop") == 2 ]]
    grep -Fq '"binary_reused":true' < <(tail -1 "$tmp/edit-loop")
    # Observe a debug session without requiring LLDB or a terminal in CI.
    # The relocated kit must supply the Python helper and its source map.
    mkdir "$tmp/debug-tools"
    cat > "$tmp/debug-tools/lldb" <<'SH'
#!/bin/sh
set -eu
test "$1" = -s
grep -q 'kern_lldb.py' "$2"
test -s "${2%/*}/kern_lldb.py"
grep -q 'app.kern' "${2%/*}/kern-debug.json"
test "$3" = --
exec "$4"
SH
    chmod +x "$tmp/debug-tools/lldb"
    PATH="$tmp/debug-tools:$PATH" kern debug | cmp - <(printf '42\n')
    PATH="$tmp/debug-tools:$PATH" kern build --debug --emit-llvm=saved.ll -o 'saved app'
    grep -Fq '!DICompileUnit(' saved.ll
    if [[ $(uname) == Darwin ]]; then
        test -s 'saved app.dSYM/Contents/Resources/DWARF/saved app'
    fi
    './saved app' | cmp - <(printf '42\n')
    kern show-reach --opt=release --root=samples.total app.kern > "$tmp/cost"
    grep -Fq '"allocations":0' "$tmp/cost"
    # Check an unsaved buffer through the installed language server.
    # All frames below contain only ASCII, so character and byte counts agree.
    send_frame() { printf 'Content-Length: %s\r\n\r\n%s' "${#1}" "$1"; }
    (
        send_frame '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}'
        send_frame '{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///kern-unsaved-example/app.kern","version":1,"languageId":"kern","text":"module app\nfunc f() -> i32 { return missing }\n"}}}'
        send_frame '{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":"file:///kern-unsaved-example/app.kern","version":2},"contentChanges":[{"text":"module app\nfunc f() -> i32 { x := 1i32; return x }\n"}]}}'
        send_frame '{"jsonrpc":"2.0","id":3,"method":"textDocument/definition","params":{"textDocument":{"uri":"file:///kern-unsaved-example/app.kern"},"position":{"line":1,"character":36}}}'
        send_frame '{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":"file:///kern-unsaved-example/app.kern","version":3},"contentChanges":[{"text":"module app\nfunc add(a: u64, b: u64) -> u64 { return a + b }\nfunc f() -> u64 { return add(1u64, 2u64) }\n"}]}}'
        send_frame '{"jsonrpc":"2.0","id":4,"method":"textDocument/signatureHelp","params":{"textDocument":{"uri":"file:///kern-unsaved-example/app.kern"},"position":{"line":2,"character":35}}}'
        send_frame '{"jsonrpc":"2.0","id":5,"method":"textDocument/completion","params":{"textDocument":{"uri":"file:///kern-unsaved-example/app.kern"},"position":{"line":2,"character":27}}}'
        send_frame '{"jsonrpc":"2.0","id":6,"method":"textDocument/prepareRename","params":{"textDocument":{"uri":"file:///kern-unsaved-example/app.kern"},"position":{"line":2,"character":27}}}'
        send_frame '{"jsonrpc":"2.0","id":7,"method":"textDocument/rename","params":{"textDocument":{"uri":"file:///kern-unsaved-example/app.kern"},"newName":"sum","position":{"line":2,"character":27}}}'
        send_frame '{"jsonrpc":"2.0","id":2,"method":"shutdown"}'
        send_frame '{"jsonrpc":"2.0","method":"exit"}'
    ) | kern lsp > "$tmp/editor"
    grep -Fq '"documentFormattingProvider":true' "$tmp/editor"
    grep -Fq '"code":"NAME_UNRESOLVED"' "$tmp/editor"
    grep -Fq '"id":3,"result":{"uri":"file:///kern-unsaved-example/app.kern","range":{"start":{"line":1,"character":18},"end":{"line":1,"character":19}}}' "$tmp/editor"
    grep -Fq '"id":4,"result":{"signatures":[{"label":"add(a: u64, b: u64) -> u64"' "$tmp/editor"
    grep -Fq '"activeParameter":1' "$tmp/editor"
    grep -Fq '"id":5,"result":{"isIncomplete":false,"items":[{"label":"add","kind":3' "$tmp/editor"
    grep -Fq '"placeholder":"add"' "$tmp/editor"
    grep -Fq '"id":7,"result":{"changes":{"file:///kern-unsaved-example/app.kern":[{"range":{"start":{"line":1,"character":5},"end":{"line":1,"character":8}},"newText":"sum"},{"range":{"start":{"line":2,"character":25},"end":{"line":2,"character":28}},"newText":"sum"}]}}' "$tmp/editor"
    grep -Fq '"id":2,"result":null' "$tmp/editor"
)
starter=cmd/kern/guide/starter/app_test.kern
mv "$starter" "$tmp/missing"
if bin/kern new "$tmp/incomplete" > "$tmp/log"; then
    echo 'Created a project from an incomplete starter' >&2; exit 1
fi
test ! -e "$tmp/incomplete"
grep -Fq 'missing starter files' "$tmp/log"
mv "$tmp/missing" "$starter"
scripts/selfhost-build.sh -o "$tmp/app" examples/selfhost_ir/main.kern
"$tmp/app" | cmp - <(printf 'sum = 50\n')
bin/kern profile examples/selfhost_ir/main.kern > "$tmp/output" 2> "$tmp/profile"
cmp "$tmp/output" <(printf 'sum = 50\n')
grep -Fq '"function":"demo.sum","calls":1,"block_visits":' "$tmp/profile"
bin/kern guide performance | grep -F 'kern bench' > "$tmp/topic"
bin/kern bench --runs=2 --input="$tmp/output" -- "$tmp/app" --vs cat > "$tmp/bench"
grep -Fq '"stdout_sha256":"a16c772b3676c23e06ea71e04770b8a8d85676d15a10dd6fdb38625148ad17a9"' "$tmp/bench"
# Sanitizer runtimes are optional. Where available, check the packaged
# script on real LLVM with both ordinary helpers and backtrace prefixes.
for san in address thread; do
    if clang -fsanitize="$san" -x c -o "$tmp/probe" - <<< 'int main(void) { return 0; }' 2>/dev/null &&
        "$tmp/probe" 2>/dev/null; then
        scripts/selfhost-build.sh -o "$tmp/app-$san" --sanitize="$san" examples/selfhost_ir/main.kern
        "$tmp/app-$san" | cmp - <(printf 'sum = 50\n')
        echo "Passed $san sanitizer build and run"
    else
        echo "Skipping unavailable $san sanitizer"
    fi
done
for pass in cold warm; do
    KERN_NO_RUNTIME_CACHE='' bin/kern build --cache="$tmp/object cache" --tests \
        -o "$tmp/$pass" examples/testing/app.kern
    "$tmp/$pass" > "$tmp/$pass.out"
    test "$(grep -c '^PASS ' "$tmp/$pass.out")" = 4
done
cmp "$tmp/cold.out" "$tmp/warm.out"
test "$(find "$tmp/object cache/kern-runtime-v1" -name '*.obj' | wc -l)" -eq 2
# Exercise the relocated runtime sources and the default bare-metal target.
printf 'module tiny\nfunc main() { println() }\n' > "$tmp/tiny.kern"
bin/kern check --env=freestanding "$tmp/tiny.kern" > "$tmp/tiny-check"
PATH='' bin/kern run --env=freestanding "$tmp/tiny.kern" | cmp - <(printf '\n{"halt":{"code":0}}\n')
bin/kern build --env=freestanding -o "$tmp/tiny" "$tmp/tiny.kern"
test -s "$tmp/tiny"
bin/kern check selfhost/main.kern > "$tmp/check"
grep -Fq '"ok":true' "$tmp/check"
bin/kern version > "$tmp/version"
grep -Fq "\"version\":\"$version\",\"commit\":\"$commit\",\"go\":\"\"" "$tmp/version"
grep -Fq '"schema_versions":["0.2","0.3","0.4","0.5","0.6"]' "$tmp/version"
bin/kern --version | cmp - <(bin/kern version --human)
printf '%s\n' '{"schema_version":"0.2","command":"check","files":["examples/selfhost_ir/main.kern"]}' |
    bin/kern check > "$tmp/request"
grep -Fq '"schema_version":"0.2","ok":true' "$tmp/request"
grep -Fq '"files":["examples/selfhost_ir/main.kern"' "$tmp/request"
printf '%s\n' '{"schema_version":"0.3","command":"show-effects","files":["examples/selfhost_ir/main.kern"]}' |
    bin/kern show-effects > "$tmp/effects"
grep -Fq '"schema_version":"0.3","ok":true' "$tmp/effects"
grep -Fq '"functions":[{' "$tmp/effects"
if grep -Fq '"trap_kinds"' "$tmp/effects"; then
    echo 'Unexpected trap_kinds in a schema 0.3 response' >&2; exit 1
fi
cat > "$tmp/sites.kern" <<'KERN'
module app
struct Point { x: u64; y: u64 }
func inspect(p: Point, xs: view[]u8, i: usize) -> u8 {
    b := Box.new(p)
    return xs[i]
}
KERN
bin/kern show-layout "$tmp/sites.kern" > "$tmp/layout"
grep -Fq '"name":"Point","size":16,"align":8' "$tmp/layout"
grep -Fq '"name":"y","offset":8,"size":8' "$tmp/layout"
bin/kern show-allocations "$tmp/sites.kern" > "$tmp/allocations"
grep -Fq '"size":16,"label":"proven"' "$tmp/allocations"
bin/kern show-copies "$tmp/sites.kern" > "$tmp/copies"
grep -Fq '"type":"Point","bytes":16,"kind":"bitwise"' "$tmp/copies"
bin/kern show-bounds-checks "$tmp/sites.kern" > "$tmp/checks"
grep -Fq '"reason":"no_guard"' "$tmp/checks"
printf 'module app\nfunc main( ) {  }\n' > "$tmp/format me.kern"
bin/kern format --human "$tmp/format me.kern" > "$tmp/canonical"
test -s "$tmp/canonical"
if cmp -s "$tmp/canonical" "$tmp/format me.kern"; then
    echo 'Expected a formatting change' >&2; exit 1
fi
bin/kern format --human -w "$tmp/format me.kern" > "$tmp/quiet"
test ! -s "$tmp/quiet"
cmp "$tmp/canonical" "$tmp/format me.kern"
(cd examples/properties && ../../bin/kern test --human --cases=8 --seed=0) > "$tmp/prop"
grep -Fxq 'PASS bytes.test_round_trip [8 property cases, seed 0]' "$tmp/prop"

# Exercise the packaged helper and emitted edge IDs with Go unavailable.
# Keep the original lab intact for the byte-for-byte repack below.
cp -R examples/property_lab "$tmp/lab"
sed 's/return d == 4u8/return false/' examples/property_lab/lab.kern > "$tmp/lab/lab.kern"
compiler="$PWD/bin/kern"
(
    cd "$tmp/lab"
    status=0
    # The installed interpreter needs neither a linker nor a Go tool.
    PATH='' "$compiler" test --engine=interp --run=marker --fuzz --capture > "$tmp/interpreted" || status=$?
    test "$status" = 1
    grep -Fq '"replay":"1,2,3,4"' "$tmp/interpreted"
    grep -Fq '"mutations":65' "$tmp/interpreted"
    mv kern.regressions "$tmp/interpreted-cases"
    status=0
    "$compiler" test --run=marker --fuzz --capture > "$tmp/marker" || status=$?
    test "$status" = 1
    grep -Fq '"replay":"1,2,3,4"' "$tmp/marker"
    grep -Fq '"mutations":65' "$tmp/marker"
    marker_case=test_marker-7b1f5d59e05abc66f78fd966.json
    cmp "kern.regressions/$marker_case" "$tmp/interpreted-cases/$marker_case"
)

# A second archive must be independent of the build path, input compiler
# location, timestamps and umask. Reuse the packaged scripts and sources.
(umask 077; scripts/selfhost-package.sh "$tmp/second build")
cmp "$tmp/one/$name.tar.gz" "$tmp/second build/$name.tar.gz"
echo 'Relocated kit produced the same compiler and byte-identical archive.'

# An invalid edit must leave the working compiler and archive untouched.
printf '\nfunc broken(\n' >> selfhost/main.kern
if scripts/selfhost-rebuild.sh > "$tmp/log" 2>&1; then
    echo 'Accepted a broken update' >&2; exit 1
fi
grep -q 'main.kern:' "$tmp/log"
cmp "$boot/kern-seed" "$boot/kern-self"
if scripts/selfhost-package.sh "$tmp/one" > "$tmp/log" 2>&1; then
    echo 'Packaged a broken update' >&2; exit 1
fi
grep -q 'main.kern:' "$tmp/log"
cmp "$tmp/one/$name.tar.gz" "$tmp/second build/$name.tar.gz"
bin/kern run examples/selfhost_ir/main.kern | cmp - <(printf 'sum = 50\n')
test ! -e "$KERN_GO_INVOKED"
echo 'Seed verification and failed-update recovery passed without Go.'

# Keep the actual tested bytes only after all the checks above succeed.
if [[ -n $output ]]; then
    mkdir "$output"
    cp "$tmp/one/$name.tar.gz" "$tmp/one/$name.tar.gz.sha256" "$output/"
    (cd "$output" && shasum -a 256 -c "$name.tar.gz.sha256")
fi
