#!/usr/bin/env bash
# Bootstrap the Kern front end with a pinned Go seed or a verified native seed.
set -euo pipefail
cd "$(dirname "$0")/.."
export LC_ALL=C

digest() { shasum -a 256 | cut -d' ' -f1; }
inputs() {
    local files=() names file
    names=$({
        printf '%s\n' go.mod go.sum cmd/kern/kern_lldb.py compiler/backend/llvm/wasm/support.c
        # Keep the embedded offline guides and starter in the seed pin.
        printf '%s\n' cmd/kern/guide/*.md cmd/kern/guide/starter/*
        find cmd/kern compiler runtime std -type f -name '*.go' ! -name '*_test.go' ! -name '.*'
        printf '%s\n' std/*.kern runtime/freestanding/src/*.{c,h,S,ld} runtime/hosted/src/*.[ch]
    } | sort)
    while IFS= read -r file; do files+=("$file"); done <<< "$names"
    shasum -a 256 "${files[@]}" | digest
}
if [[ ${1:-} == --input-hash && $# == 1 ]]; then inputs; exit; fi
if [[ $# != 0 ]]; then echo 'usage: scripts/bootstrap.sh [--input-hash]' >&2; exit 2; fi

out="$PWD/dist/bootstrap"
mkdir -p "$out"
tmp=$(mktemp -d "$out/.build.XXXXXXXX")
trap 'rm -rf "$tmp"' EXIT
if [[ -n ${KERN_STAGE0:-} ]]; then
    cp "$KERN_STAGE0" "$tmp/kern0"
    actual=$(digest < "$tmp/kern0")
    if [[ -z ${KERN_STAGE0_SHA256:-} || $actual != "$KERN_STAGE0_SHA256" ]]; then
        echo 'Set KERN_STAGE0_SHA256 to the trusted seed digest.' >&2
        exit 1
    fi
else
    actual=$(inputs)
    if [[ $actual != "$(cat selfhost/stage0.sha256)" ]]; then
        echo 'Stage 0 inputs changed. Review them before updating selfhost/stage0.sha256.' >&2
        exit 1
    fi
    CGO_ENABLED=0 GOWORK=off go build -mod=readonly -trimpath -buildvcs=false -ldflags=-buildid= -o "$tmp/kern0" ./cmd/kern
fi
echo "Stage 0  $(digest < "$tmp/kern0")"
(
    cd selfhost
    "$tmp/kern0" build --opt=release -o "$tmp/kern-front"
    "$tmp/kern-front" syntax main.kern syntax/*.kern resolve/*.kern ir/*.kern
    "$tmp/kern-front" types --std ../std > "$tmp/names"
    grep -Eq '^declarations=[1-9][0-9]* bindings=[1-9][0-9]*$' "$tmp/names"
    "$tmp/kern-front" types --release --std ../std > "$tmp/release-names"
    for result in "$tmp/names" "$tmp/release-names"; do
        grep -Eq '^signatures=[1-9][0-9]* calls=[1-9][0-9]* generic_calls=[1-9][0-9]* deferred=0$' "$result"
    done
    reject_type() {
        local file=$1 code=$2
        if "$tmp/kern-front" types --std ../std "$tmp/$file.kern" 2>"$tmp/type-error"; then
            echo "Expected $code for $file.kern" >&2
            exit 1
        else
            [[ $? == 1 ]] && grep -q " $code " "$tmp/type-error" || { cat "$tmp/type-error" >&2; exit 1; }
        fi
    }
    printf 'module probe\nfunc id[T: Copy](v: T) -> T { return v }\nfunc f() -> u8 { return id(true) }\n' > "$tmp/wrong.kern"
    reject_type wrong TYPE_MISMATCH
    cat > "$tmp/bound.kern" <<'EOF'
module probe
interface Named { func name(view self) -> u64 }
struct Item { value: u64 }
impl Item { func name(view self) -> u64 { return self.value } }
func read[T: Named](v: view[T]) -> u64 { return v.name() }
func f(x: Item) -> u64 { return read(x) }
EOF
    reject_type bound CONSTRAINT_UNSATISFIED
    cat > "$tmp/callback.kern" <<'EOF'
module probe
func apply(f: closure(u8) -> u8) -> u8 { return f(1u8) }
func job(x: u8) -> u8 { return x }
func start(k: u8) -> Result[u8, SpawnErr] {
    h := thread.spawn(job, apply(|x| x + k))?
    return Ok(h.join())
}
EOF
    "$tmp/kern-front" types --std ../std "$tmp/callback.kern" > "$tmp/callback-types"
    grep -q ' deferred=0$' "$tmp/callback-types"
    printf 'module probe\nfunc start(f: closure()) { h := thread.spawn(f) }\n' > "$tmp/escape.kern"
    reject_type escape SEND_NOT_SEND
    cat > "$tmp/clock.kern" <<'EOF'
module probe
import "std/time"
func read() -> u64 needs { time.clock } { return clock.now_ns() }
func supplied() -> u64 {
    provide { time.clock = time.FakeClock.new(7u64) } { return read() }
}
EOF
    "$tmp/kern-front" types --std ../std --show-types "$tmp/clock.kern" > "$tmp/clock-types"
    grep -q ' deferred=0$' "$tmp/clock-types"
    grep -q ' needs time[.]clock -> .* : FakeClock$' "$tmp/clock-types"
    printf 'func missing() -> u64 { return read() }\n' >> "$tmp/clock.kern"
    reject_type clock CAP_MISSING
    cat > "$tmp/pair.kern" <<'EOF'
module probe
func use(pair: func() -> (view[u8], edit[bool])) {
    with src, dst := pair() { dst = src != 0u8 }
}
EOF
    "$tmp/kern-front" types --std ../std --show-types "$tmp/pair.kern" > "$tmp/pair-types"
    grep -q ' deferred=0$' "$tmp/pair-types"
    grep -Fq ' src : view[u8]' "$tmp/pair-types"
    grep -Fq ' dst : edit[bool]' "$tmp/pair-types"
    printf 'func bad(pair: func() -> (view[u8], edit[bool])) { with x, y := pair() { x = 0u8 } }\n' >> "$tmp/pair.kern"
    reject_type pair ASSIGN_IMMUTABLE
    cat > "$tmp/variant.kern" <<'EOF'
module probe
union Shape { Box(u8); Empty }
union Other { Empty }
func make() -> Shape {
    var other: Other = Empty
    return Box(simd_reduce_add([1u8, 2u8]))
}
EOF
    "$tmp/kern-front" types --std ../std --show-types "$tmp/variant.kern" > "$tmp/variant-types"
    grep -q ' deferred=0$' "$tmp/variant-types"
    grep -Fq ' Empty : Other' "$tmp/variant-types"
    grep -Fq ' simd_reduce_add : func([2]u8) -> u8' "$tmp/variant-types"
    printf 'func bad() { item := Empty }\n' >> "$tmp/variant.kern"
    reject_type variant NAME_UNRESOLVED
    cat > "$tmp/ownership.kern" <<'EOF'
module probe
func sink(v: own Vec[u8]) {}
func restored(v: own Vec[u8], c: bool) -> usize {
    if c { sink(v); v = Vec[u8].new() }
    return v.len()
}
EOF
    "$tmp/kern-front" types --std ../std "$tmp/ownership.kern" > "$tmp/ownership-types"
    grep -q ' deferred=0$' "$tmp/ownership-types"
    printf 'func bad(v: own Vec[u8], c: bool) { if c { sink(v) } }\n' >> "$tmp/ownership.kern"
    reject_type ownership OWN_CONDITIONAL_MOVE
    grep -Fq ' OWN_CONDITIONAL_MOVE v ' "$tmp/type-error"
    printf 'module probe\nfunc incomplete(x: out u8, c: bool) { if c { x = 1 } }\n' > "$tmp/incomplete.kern"
    reject_type incomplete INIT_OUT_NOT_SET
    grep -Fq ' INIT_OUT_NOT_SET x ' "$tmp/type-error"
    cat > "$tmp/worker.kern" <<'EOF'
module probe
func write(x: edit[u8]) { x = 1 }
func parent() {
    x := 0u8
    with s := thread.scope() {
        j := s.spawn(write, x)
        drop(j)
        x = 2
    }
}
EOF
    reject_type worker ACC_CONFLICT
    # Force every library module into the graph, including modules the
    # compiler never imports. The loader brings in core automatically.
    echo 'module library_probe' > "$tmp/library.kern"
    files=0
    for path in ../std/*.kern; do
        name=$(basename "$path" .kern)
        files=$((files + 1))
        if [[ $name != core ]]; then
            printf 'import "std/%s"\n' "$name" >> "$tmp/library.kern"
        fi
    done
    for mode in debug release; do
        flags=(--std ../std)
        if [[ $mode == release ]]; then flags+=(--release); fi
        "$tmp/kern-front" types "${flags[@]}" "$tmp/library.kern" > "$tmp/library-types"
        grep -Eq "^std_files=$files std_bodies=[1-9][0-9]* std_calls=[1-9][0-9]* " "$tmp/library-types"
        grep -q ' deferred=0$' "$tmp/library-types"
    done
    # Exercise both renderers and the actual hosted runtime before
    # installing the candidate. A rejected program must emit no IR.
    demo=../examples/selfhost_ir/main.kern
    "$tmp/kern-front" emit-ir --std ../std "$demo" > "$tmp/demo.ir"
    grep -Fq 'checked.sadd' "$tmp/demo.ir"
    KERN_FRONT="$tmp/kern-front" ../scripts/selfhost-build.sh -o "$tmp/demo" --release "$demo"
    "$tmp/demo" > "$tmp/demo.out"
    printf 'sum = 50\n' | cmp - "$tmp/demo.out"
    # One generic loop, two element types and borrowed method results.
    slices=../examples/selfhost_slices/main.kern
    "$tmp/kern-front" emit-ir --std ../std "$slices" > "$tmp/slices.ir"
    for elem in u8 i32; do
        [[ $(grep -Fc "func @demo.fill[$elem](" "$tmp/slices.ir") == 1 ]]
    done
    KERN_FRONT="$tmp/kern-front" ../scripts/selfhost-build.sh -o "$tmp/slices" --release "$slices"
    "$tmp/slices" > "$tmp/slices.out"
    printf 'KERN = 42\n' | cmp - "$tmp/slices.out"
    # The extracted job dies at the end of with. Dropping the box
    # destroys the remaining jobs in reverse index order and frees it.
    memory=../examples/selfhost_memory/main.kern
    KERN_FRONT="$tmp/kern-front" ../scripts/selfhost-build.sh -o "$tmp/memory" "$memory"
    KERN_ALLOC_REPORT=1 "$tmp/memory" > "$tmp/memory.out" 2> "$tmp/memory.alloc"
    printf 'running 1\ndone 1\ndraining\ndone 2\ndone 3\n' | cmp - "$tmp/memory.out"
    grep -Fq '"total":1,"live":0,"live_bytes":0' "$tmp/memory.alloc"
    if "$tmp/kern-front" emit-llvm --std ../std "$tmp/worker.kern" > "$tmp/bad.ll" 2>"$tmp/bad.err"; then
        echo 'Invalid worker reached LLVM emission.' >&2
        exit 1
    else
        [[ $? == 1 && ! -s "$tmp/bad.ll" ]] && grep -q ' ACC_CONFLICT ' "$tmp/bad.err" || exit 1
    fi
    "$tmp/kern-front" syntax --bodyless ../std/*.kern
    printf 'module probe\n' | "$tmp/kern-front" lex - > "$tmp/tokens"
    grep -q '^7:12 identifier' "$tmp/tokens"
    printf 'module probe\nfunc main() {}\n' | "$tmp/kern-front" parse --spans - > "$tmp/tree"
    grep -q '^[(]file@' "$tmp/tree"
    if printf 'module probe\nfunc (' | "$tmp/kern-front" syntax - 2>"$tmp/reject"; then
        echo 'Malformed input was accepted.' >&2
        exit 1
    else
        [[ $? == 1 ]] && grep -q 'expected' "$tmp/reject" || exit 1
    fi
)
echo "Front end  $(digest < "$tmp/kern-front")"
mv "$tmp/kern0" "$out/kern0"
mv "$tmp/kern-front" "$out/kern-front"
echo "Ready  $out/kern-front"
