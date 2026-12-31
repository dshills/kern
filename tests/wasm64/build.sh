#!/usr/bin/env bash
# Build from the repository root so trap source paths agree on every host.
set -euo pipefail
kern=${1:?compiler path}
out=${2:?output directory}
# The Go driver interprets run. The Kern driver defaults to native
# execution, so explicitly select its interpreter for the first oracle.
interpret=("$kern" run)
build=("$kern" build)
case $("$kern" version) in
    *'"go":""'*)
        interpret+=(--engine=interp)
        # Trap records should name the fixture relative to the checkout.
        build+=(--trim-paths)
        ;;
    *'"go":"'*) ;;
    *) echo "Cannot determine the interpreter for $kern" >&2; exit 1 ;;
esac
for opt in debug release; do
    dir="$out/$opt"
    mkdir -p "$dir"
    flags=(--opt="$opt" --target=wasm64 --stack-bytes=65536)
    "${build[@]}" "${flags[@]}" -o "$dir/packet.wasm" examples/wasm64/src/packet.kern examples/packet_parser/parser.kern
    for name in slot suite; do
        "${build[@]}" "${flags[@]}" -o "$dir/$name.wasm" "tests/wasm64/$name.kern"
    done
    "$kern" show-layout --target=wasm64 --opt="$opt" tests/wasm64/slot.kern > "$dir/layout.json"
    "$kern" show-copies --target=wasm64 --opt="$opt" tests/wasm64/suite.kern > "$dir/copies.json"
    "${interpret[@]}" --opt="$opt" tests/wasm64/oracle.kern tests/wasm64/suite.kern
    "$kern" build --opt="$opt" -o "$dir/oracle" tests/wasm64/oracle.kern tests/wasm64/suite.kern
    "$dir/oracle"
    echo "$opt interpreter and native oracle passed"
done
