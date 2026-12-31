#!/usr/bin/env bash
# Rebuild the compiler from a trusted kern-front, without the Go toolchain.
set -euo pipefail
export LC_ALL=C
trim=false
keep=false
runtime_only=false
for arg in "$@"; do
    case $arg in
        --trim-paths) trim=true ;;
        --keep-seed) keep=true; trim=true ;;
        --runtime-only) runtime_only=true ;;
        *) echo 'usage: scripts/selfhost-rebuild.sh [--trim-paths] [--keep-seed] | --runtime-only' >&2; exit 2 ;;
    esac
done
root=$(cd "$(dirname "$0")/.." && pwd -P)
out="$root/dist/bootstrap"
seed=${KERN_FRONT:-"$out/kern-front"}
if $runtime_only; then
    if $keep || $trim; then echo 'Use --runtime-only by itself.' >&2; exit 2; fi
    seed=${KERN_FRONT:-"$out/kern-self"}
fi
emit_flags=(--release)
build_flags=(--opt=release)
# Build for the shell's host even when the seed or Clang runs under
# translation. The resulting compiler must select this CPU on its own.
case $(uname -sm) in
    'Darwin arm64') target=aarch64-apple-macosx ;;
    'Darwin x86_64') target=x86_64-apple-macosx ;;
    'Linux aarch64') target=aarch64-unknown-linux-gnu ;;
    'Linux x86_64') target=x86_64-unknown-linux-gnu ;;
    *) echo 'Expected an arm64 or x86-64 Linux or macOS host.' >&2; exit 2 ;;
esac
pin=
# Keep the verified input separate from the replaceable working compiler.
# A partial installation must never silently select a different compiler.
if [[ -e $out/kern-seed || -L $out/kern-seed || -e $out/seed.sha256 || -L $out/seed.sha256 ]]; then
    if $keep; then echo 'Refusing to overwrite an existing seed or digest.' >&2; exit 1; fi
    if [[ -z ${KERN_FRONT:-} ]]; then
        if [[ ! -f $out/kern-seed || ! -f $out/seed.sha256 ]]; then
            echo 'Incomplete seed installation.' >&2; exit 1
        fi
        seed="$out/kern-seed"
        pin=$(cat "$out/seed.sha256")
        if [[ ! $pin =~ ^[0-9a-f]{64}$ ]]; then echo 'Invalid seed digest.' >&2; exit 1; fi
    fi
elif $keep && [[ -z ${KERN_FRONT:-} || -z ${KERN_FRONT_SHA256:-} ]]; then
    echo '--keep-seed requires KERN_FRONT and KERN_FRONT_SHA256.' >&2; exit 2
fi
if $trim || [[ -n $pin ]]; then
    emit_flags+=(--trim-paths)
    build_flags+=(--trim-paths)
fi
if [[ ! -x $seed ]]; then
    echo 'Run scripts/bootstrap.sh or set KERN_FRONT to a trusted compiler.' >&2
    exit 1
fi
mkdir -p "$out"
tmp=$(mktemp -d "$out/.rebuild.XXXXXXXX")
trap 'rm -rf "$tmp"' EXIT
cp "$seed" "$tmp/stage1"
cd "$root"
digest() { shasum -a 256 < "$1" | cut -d' ' -f1; }
actual=$(digest "$tmp/stage1")
if [[ -n $pin && $actual != "$pin" ]]; then
    echo 'Input compiler does not match seed.sha256.' >&2
    exit 1
fi
if [[ -n ${KERN_FRONT_SHA256:-} && $actual != "$KERN_FRONT_SHA256" ]]; then
    echo 'KERN_FRONT does not match KERN_FRONT_SHA256.' >&2
    exit 1
fi
echo "Input compiler  $actual"

# Any accidental Go invocation fails the check even if a child ignores it.
mkdir "$tmp/bin"
cat > "$tmp/bin/go" <<'EOF'
#!/bin/sh
touch "$KERN_GO_INVOKED"
exit 1
EOF
chmod +x "$tmp/bin/go"
export KERN_GO_INVOKED="$tmp/go-invoked" PATH="$tmp/bin:$PATH"

# A private explicit cache forces a fresh runtime build. Only publish
# the exact checksum envelope linked into the working example.
build_runtime() {
    "$1" build --root "$root" --opt=release --cache="$tmp/support" \
        -o "$tmp/example" examples/selfhost_ir/main.kern
    "$tmp/example" > "$tmp/output"
    printf 'sum = 50\n' | cmp - "$tmp/output"
}
install_runtime() {
    local support=("$tmp/support/kern-runtime-v1/"*.obj)
    if [[ ${#support[@]} == 1 && -f ${support[0]} ]]; then
        mv "${support[0]}" "$out/kern-runtime-release.obj"
    elif $runtime_only; then
        echo 'Clang could not produce a reusable runtime object.' >&2
        exit 1
    fi
}
if $runtime_only; then
    KERN_NO_RUNTIME_CACHE='' build_runtime "$tmp/stage1"
    install_runtime
    echo "Ready  $out/kern-runtime-release.obj"
    exit 0
fi

emit() {
    "$1" emit-llvm "${emit_flags[@]}" "${@:3}" --std "$root/std" selfhost/main.kern > "$2"
    test -s "$2"
}
# Match the driver basename. On macOS the linker uses it as the
# identifier in the ad hoc signature, so it affects the final bytes.
link_compiler() {
    clang -target "$target" -Wno-override-module -fno-omit-frame-pointer -O2 -DKERN_RELEASE "$tmp/program.ll" \
        "$root/runtime/hosted/src/kern_rt.c" -lpthread -lm -o "$tmp/program"
    mv "$tmp/program" "$1"
}
emit "$tmp/stage1" "$tmp/program.ll" "--target=$target"
link_compiler "$tmp/stage2"
echo "Stage 2  $(digest "$tmp/stage2")"
mv "$tmp/program.ll" "$tmp/initial.ll"
# Only stage 1 may be an older seed that cannot link. Stage 2 must
# build stage 3 itself, preserving the exact LLVM it passed to Clang.
"$tmp/stage2" build --root "$root" "${build_flags[@]}" --emit-llvm="$tmp/program.ll" \
    -o "$tmp/stage3" selfhost/main.kern
test -s "$tmp/program.ll"
echo "Stage 3  $(digest "$tmp/stage3")"
# LLVM text is the portable comparison. Linkers may add IDs to executables.
emit "$tmp/stage3" "$tmp/check.ll"
cmp "$tmp/program.ll" "$tmp/check.ll"
if cmp -s "$tmp/initial.ll" "$tmp/program.ll"; then
    echo "Identical LLVM from all three compilers  $(digest "$tmp/check.ll")"
else
    # A previous verified compiler can have an older emitter. Only
    # stages 2 and 3 were necessarily built from the current sources.
    echo "Input compiler emitted different LLVM. Stages 2 and 3 agree  $(digest "$tmp/check.ll")"
fi
if cmp -s "$tmp/stage2" "$tmp/stage3"; then echo 'Stage 2 and 3 binaries match'; fi

# Also check the manifest path and a native program outside the compiler.
(cd selfhost && "$tmp/stage3" types --std ../std > "$tmp/types")
grep ' deferred=0$' "$tmp/types"
build_runtime "$tmp/stage3"
# Run the optimized suite and separately check every debug allocation
# balance. A release runtime must never produce an allocation report.
expected=$(awk '/^func test_/ { n++ } END { print n+0 }' selfhost/*_test.kern selfhost/*/*_test.kern)
if [[ $expected == 0 ]]; then echo 'Missing compiler tests.' >&2; exit 1; fi
"$tmp/stage3" build --root "$root" -o "$tmp/tests" --tests --opt=release selfhost/main.kern
KERN_ALLOC_REPORT=1 "$tmp/tests" > "$tmp/results" 2> "$tmp/report" || { cat "$tmp/report" >&2; exit 1; }
if [[ -s $tmp/report || $(grep -c '^PASS ' "$tmp/results" || true) != "$expected" ]]; then
    cat "$tmp/report" >&2
    echo "Expected $expected passing release tests and no allocation reports" >&2
    exit 1
fi
"$tmp/stage3" build --root "$root" -o "$tmp/tests" --tests --opt=debug selfhost/main.kern
KERN_ALLOC_REPORT=1 "$tmp/tests" > "$tmp/results" 2> "$tmp/report" || { cat "$tmp/report" >&2; exit 1; }
# The suite process and each isolated child must report their own balance.
reports=$(grep -c '"live":0,"live_bytes":0' "$tmp/report" || true)
if [[ $reports != $((expected+1)) ]] || grep -v '"live":0,"live_bytes":0' "$tmp/report" >/dev/null; then
    cat "$tmp/report" >&2
    echo "Expected zero live allocations for the runner and $expected tests" >&2
    exit 1
fi
passed=$(grep -c '^PASS ' "$tmp/results" || true)
if [[ $passed != "$expected" ]]; then
    echo "Expected $expected compiler tests, got $passed" >&2
    exit 1
fi
echo "Compiler tests  $passed passed with zero live allocations"
if [[ -e $KERN_GO_INVOKED ]]; then echo 'Unexpected Go invocation' >&2; exit 1; fi
if $keep; then
    # Publish the exact copy we checked. Link without replacing a seed
    # installed by another rebuild while this one was running.
    printf '%s\n' "$actual" > "$tmp/seed.sha256"
    ln "$tmp/stage1" "$out/kern-seed"
    if ! ln "$tmp/seed.sha256" "$out/seed.sha256"; then
        unlink "$out/kern-seed"
        exit 1
    fi
fi
install_runtime
mv "$tmp/stage3" "$out/kern-self"
if [[ ! -e $out/kern && ! -L $out/kern ]]; then ln -s kern-self "$out/kern"; fi
echo "Ready  $out/kern-self"
