#!/bin/sh
# Run from the repository root. With a directory argument, keep the objects
# and assembly for inspection. A cross-build host can run probe.mjs separately.
set -eu
if [ "$#" -eq 0 ]; then
    out=$(mktemp -d)
    trap 'rm -rf "$out"' EXIT
else
    out=$1
    mkdir -p "$out"
fi
clang --version
wasm-ld --version
set -- --target=wasm64-unknown-unknown -mcpu=mvp -mbulk-memory -mmutable-globals \
    -msign-ext -mnontrapping-fptoint -mreference-types -mno-multivalue
set -x
clang "$@" -O2 -ffreestanding -fno-builtin -nostdlib -S compiler/backend/llvm/wasm/support.c -o "$out/support.s"
if grep -E '__stack_pointer|call[[:space:]]+__multi3' "$out/support.s"; then exit 1; fi
clang "$@" -c "$out/support.s" -o "$out/support.o"
echo kern_trap > "$out/imports"
for level in 0 2; do
    clang "$@" -O$level -S tests/wasm64/probe.ll -o "$out/$level.s"
    clang "$@" -c "$out/$level.s" -o "$out/$level.o"
    llvm-nm -u "$out/$level.o"
    wasm-ld -mwasm64 --stack-first -z stack-size=65552 --no-entry --fatal-warnings \
        --export=frame --export=signed_overflow --export=unsigned_overflow \
        --export=rem32 --export=rem64 --export=memmove --allow-undefined-file="$out/imports" \
        "$out/$level.o" "$out/support.o" -o "$out/$level.wasm"
    if [ "${CROSS_COMPILE_ONLY:-0}" != 1 ]; then
        node tests/wasm64/probe.mjs "$out/$level.wasm"
    fi
done
