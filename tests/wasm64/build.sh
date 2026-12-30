#!/usr/bin/env bash
# Build from the repository root so trap source paths agree on every host.
set -euo pipefail
kern=${1:?compiler path}
out=${2:?output directory}
for opt in debug release; do
    dir="$out/$opt"
    mkdir -p "$dir"
    flags=(--opt="$opt" --target=wasm64 --stack-bytes=65536)
    "$kern" build "${flags[@]}" -o "$dir/packet.wasm" examples/wasm64/src/packet.kern examples/packet_parser/parser.kern
    for name in slot suite; do
        "$kern" build "${flags[@]}" -o "$dir/$name.wasm" "tests/wasm64/$name.kern"
    done
    "$kern" show-layout --target=wasm64 --opt="$opt" tests/wasm64/slot.kern > "$dir/layout.json"
    "$kern" show-copies --target=wasm64 --opt="$opt" tests/wasm64/suite.kern > "$dir/copies.json"
    "$kern" run --opt="$opt" tests/wasm64/oracle.kern tests/wasm64/suite.kern
    "$kern" build --opt="$opt" -o "$dir/oracle" tests/wasm64/oracle.kern tests/wasm64/suite.kern
    "$dir/oracle"
    echo "$opt interpreter and native oracle passed"
done
