#!/usr/bin/env bash
# Reproduce the web graphics checks from a checkout with the pinned npm
# dependencies installed. Never turn a missing device into release evidence.
set -euo pipefail
cd "$(dirname "$0")/.."
usage() {
    echo 'usage: scripts/test-web-graphics.sh [--fast|--ci|--desktop|--require-all|--kern-render] [--reuse|--selfhost]'
    echo '  --kern-render   opt-in wasm32 Kern Render matrix with Chrome WebGPU and WebGL 2'
    echo '  --fast          compiler, Node, Wasmtime and Chrome (default)'
    echo '  --ci            add locked Firefox and short transfer probes'
    echo '  --desktop       include desktop Safari, lifetime tests and full timings'
    echo '  --require-all   require Apple WebDriver and physical iOS over HTTPS too'
    echo '  --selfhost      build with KERN_FRONT or dist/bootstrap/kern-self with Go blocked'
    echo '  --reuse         verify and consume the CI artifacts in dist without rebuilding'
}
mode='' reuse=0 selfhost=0
for arg in "$@"; do
    case "$arg" in
        --fast|--ci|--desktop|--require-all|--kern-render) [[ -z "$mode" ]] || { usage; exit 2; }; mode=$arg ;;
        --reuse) reuse=1 ;;
        --selfhost) selfhost=1 ;;
        --help) usage; exit 0 ;;
        *) usage; exit 2 ;;
    esac
done
if [[ $mode == --kern-render && $reuse == 1 ]]; then
    echo 'Kern Render needs fresh artifacts' >&2
    exit 2
fi
if (( reuse && selfhost )); then
    echo 'Use --selfhost with fresh artifacts. Remove --reuse.' >&2
    exit 2
fi
mode=${mode:---fast}
if [[ "$mode" == --require-all && ${KERN_IOS_URL:-} != https://* ]]; then
    echo 'Missing KERN_IOS_URL for the physical iPhone. Use --desktop for deferred mobile testing.' >&2
    exit 2
fi
if [[ "$mode" == --desktop || "$mode" == --require-all ]]; then
    [[ $(uname) == Darwin ]] || { echo 'Desktop Safari requires a Mac.' >&2; exit 2; }
fi
web=examples/web-graphics
metro=tests/web-graphics/metropolis
python=${PYTHON:-python3}
for tool in node clang wasm-ld "$python"; do command -v "$tool" >/dev/null || { echo "Missing $tool"; exit 1; }; done
[[ -d "$web/node_modules/playwright" ]] || { echo "Run npm --prefix $web ci first"; exit 1; }
tmp=$(mktemp -d)
tmp=$(cd "$tmp" && pwd)
trap 'rm -rf "$tmp"' EXIT
export KERN="$tmp/kern"
firefox=${FIREFOX:-}
unset FIREFOX WASM64 SCENE_URL
echo "Kern graphics $mode"
git rev-parse HEAD
node --version
clang --version
wasm-ld --version
export KERN_REQUIRE_WASM64=1
if (( selfhost )); then
    source scripts/selfhost-web.sh
    selfhost_web_setup "$tmp"
else
    go version
    go build -o "$KERN" ./cmd/kern
    if [[ $mode != --kern-render ]]; then
        go test -count=1 ./compiler/target ./compiler/backend/wasm
        go test -count=1 ./compiler/analysis ./compiler/backend/llvm ./cmd/kern -run '^TestWasm'
    fi
fi
if [[ $mode == --kern-render ]]; then
    tests/kern-render/check.sh
    REQUIRE_WEBGPU=1 node tests/web-graphics/direct-photo.browser.mjs
    if (( selfhost )); then selfhost_web_finish; fi
    exit 0
fi
"$KERN" test tests/web-graphics/writer/main.kern
# Run the ribbon writer on the host without the demo's wasm32 manifest.
mkdir "$tmp/technical"
cp "$web"/technical/*.kern tests/web-graphics/technical/lines_test.kern "$tmp/technical/"
cp -R "$web/technical/cutaway" "$tmp/technical/"
(cd "$tmp/technical" && "$KERN" test *.kern)
for opt in debug release; do
    dir="$tmp/$opt"
    mkdir -p "$dir"
    flags=(--target=wasm32 --stack-bytes=65536 --opt="$opt")
    "$KERN" build "${flags[@]}" -o "$dir/packet.wasm" examples/wasm64/src/packet.kern examples/packet_parser/parser.kern
    for name in slot suite; do
        "$KERN" build "${flags[@]}" -o "$dir/$name.wasm" "tests/wasm64/$name.kern"
    done
    "$python" tests/wasm64/wasmtime_host.py "$dir" --wasm32
    node --input-type=module - "$dir" <<'JS'
import {readFileSync} from 'node:fs';
import {testSuite} from './tests/wasm64/suite.mjs';
testSuite(readFileSync(process.argv[2]+'/suite.wasm'),'wasm32');
JS
done
if [[ "$reuse" == 0 ]]; then
    node tools/kern-wasm/webgl/build.mjs
    npm --prefix "$web" run build
    npm --prefix "$web" run scenes
    npm --prefix "$web" run scenes -- --target wasm64
    npm --prefix "$web" run metropolis
    npm --prefix "$web" run metropolis -- --target wasm64
    "$python" -B "$web/test/artifacts.py"
    node "$web/test/hosting.mjs"
else
    "$python" -B "$web/test/artifacts.py" --verify --same-revision
fi
node --test "$web"/test/*.test.mjs tests/web-graphics/*.test.mjs tests/web-graphics/technical/cutaway.test.mjs "$metro"/*.test.mjs
for target in wasm32 wasm64; do
    node "$metro/replay.mjs" --quick --target "$target"
    node "$metro/cull.mjs" --target "$target"
done
node "$metro/transport-browser.mjs"
node "$metro/browser.mjs" --quick
node "$web/test/qualify.mjs"
if [[ "$mode" != --fast ]]; then
    if [[ -z "$firefox" ]]; then
        firefox=$(cd "$web" && node -p 'require("playwright").firefox.executablePath()')
    fi
    [[ -x "$firefox" ]] || { echo 'Install the locked Playwright Firefox or set FIREFOX.' >&2; exit 1; }
    FIREFOX="$firefox" node "$web/test/qualify.mjs"
    FIREFOX="$firefox" node "$metro/browser.mjs" --quick
fi
case "$mode" in
    --ci)
        node "$web/test/knot-bench.mjs" --quick raw webgl2
        ;;
    --desktop|--require-all)
        node "$web/test/lifecycle.mjs"
        FIREFOX="$firefox" node "$web/test/lifecycle.mjs"
        node "$web/test/animation.mjs" | tee dist/web-graphics/animation.log
        node "$web/test/knot-bench.mjs" | tee dist/web-graphics/knot.jsonl
        if [[ "$mode" == --require-all ]]; then
            "$python" "$web/test/safari.py"
            "$python" "$web/test/safari.py" --iphone "$KERN_IOS_URL"
        else
            node "$web/test/local-smoke.mjs"
            node "$web/test/local-smoke.mjs" --scene
            node "$web/test/local-smoke.mjs" --box
            node "$web/test/local-smoke.mjs" --metropolis
            echo 'Physical iOS Safari deferred. Desktop evidence only.'
        fi
        ;;
esac
"$python" -B "$web/test/artifacts.py" --verify
if (( selfhost )); then selfhost_web_finish; fi
echo "Passed $mode"
