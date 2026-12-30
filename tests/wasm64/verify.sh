#!/usr/bin/env bash
# Execute the same files in three engines. Also usable on cross-built artifacts.
set -euo pipefail
out=$(cd "${1:?artifact directory}" && pwd)
python=${PYTHON:-python3}
chrome=${CHROME_BIN:-google-chrome}
if [[ -z ${CHROME_BIN:-} && $(uname) == Darwin ]]; then
    chrome='/Applications/Google Chrome.app/Contents/MacOS/Google Chrome'
fi
"$chrome" --version
node --version
"$python" -c 'from importlib.metadata import version; print("wasmtime", version("wasmtime"))'
profile=$(mktemp -d)
trap 'rm -rf "$profile"' EXIT
for opt in debug release; do
    dir="$out/$opt"
    echo "Testing $opt artifacts"
    "$python" tests/wasm64/wasmtime_host.py "$dir"
    node tests/wasm64/hosts.mjs "$dir"
    node examples/wasm64/demo.mjs "$dir/packet.wasm" "$dir/packet.html"
    if [[ ${KERN_WASM_PLAYWRIGHT:-0} == 1 ]]; then
        node examples/web-graphics/test/wasm-host.mjs "$chrome" "$dir"
        continue
    fi
    for page in index packet; do
        uri=$("$python" -c 'from pathlib import Path; import sys; print(Path(sys.argv[1]).as_uri())' "$dir/$page.html")
        "$chrome" --headless --disable-gpu --disable-background-networking --no-first-run --no-default-browser-check \
            --user-data-dir="$profile/$opt-$page" --dump-dom "$uri" > "$dir/$page.dom" 2>"$dir/$page.log" || {
            cat "$dir/$page.log" >&2
            exit 1
        }
        expected=PASS
        if [[ $page == packet ]]; then expected="Payload sum = 42"; fi
        grep -Fq "<output id=\"result\">$expected</output>" "$dir/$page.dom" || {
            head -c 1200 "$dir/$page.dom" >&2
            cat "$dir/$page.log" >&2
            exit 1
        }
        echo "Chrome $page: $expected"
    done
done
