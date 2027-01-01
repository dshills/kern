# Skeletal animation checks

Run from the repository root in the same Bash or zsh session. Use Go 1.25+,
Node 26 (for wasm64 inspection), npm, Clang with native and WebAssembly targets, and `wasm-ld` on
PATH. The web graphics lockfile supplies Three.js, esbuild and Playwright.

```sh
s=tests/skeletal-animation
web=examples/web-graphics
out=dist/web-graphics
export KERN_ROOT="$PWD"
unset KERN KERN_FRONT WILDLIFE_WASM INSPECT_WASM
npm ci --prefix "$web"
```

See the [verification report](../../docs/reports/skeletal-animation.md) for
recorded results and the [cycle captures](cycle/README.md) for visual checks.

## Core without a browser

These build from the checkout. The focused list keeps hardware tests out
of the run. The inspector stress test defaults to 10,000 seeks.

```sh
node "$s/reference/check.mjs"
node "$s/binding/check.mjs"
bash "$s/weights/run.sh"
node --test --test-concurrency=1 \
  "$s"/{articulation-intersections,hierarchy,gait,carriage,attention,hoof,attachment,inspection,inspector-lifetime,pose-parity,walk-comparison}/*.test.mjs \
  "$s"/{palette-writer,wildlife-palette,wildlife-package,wildlife-picks}/*.test.mjs \
  tests/web-graphics/{articulation,wildlife-selection,palette-*}.test.mjs
```

For the slower geometry sweeps, run each separately.

```sh
node "$s/attachments/check.mjs"
node "$s/hindlegs/check.mjs"
node "$s/shoulder/check.mjs"
```

## Installed compiler and driver parity

Put a compatible self-hosted `kern` on PATH. Motion invokes it by name,
anatomy defaults to it, and skin needs `KERN_FRONT` to include both drivers
when there is no bootstrap build. Use Python 3 for motion and `uv` for
clearing (it installs the pinned Wasmtime dependency).

```sh
export KERN_FRONT="$(command -v kern)"
bash "$s/anatomy/run.sh"
go test -count=1 ./tests/skeletal-animation/skin
python3 "$s/motion/run.py"
bash "$s/ik/run.sh"
OPT=release bash "$s/ik/run.sh"
uv run "$s/clearing/run.py"
```

Compare the raw release wasm32 packets and decoded scene records between
the Go seed and installed driver for each of the shared and PAL1 builds.
The core wildlife-palette test compares profiles within one driver.

```sh
KERN="$KERN_FRONT" node --test "$s/driver-parity/wildlife.test.mjs"
```

## Optional GPU checks

Install Google Chrome with hardware WebGPU and WebGL 2 capable of PAL1.
The WebGPU probe rejects fallback adapters. These checks build their own
fixtures. See [pixel parity](palette-pixels/README.md) and
[paired replay](wildlife-render/README.md) for backend options.

```sh
node --test --test-concurrency=1 \
  "$s"/{palette-webgl,palette-webgl-render,palette-warmup,webgl-*,webgpu-transaction}/*.test.mjs \
  "$s"/{palette-webgpu/probe,palette-webgpu-render/render,palette-pixels/pixels}.mjs
node "$s/articulation-render/render.mjs"
node "$s/wildlife-render/render.mjs"
BACKEND=webgl2 node "$s/wildlife-render/render.mjs"
```

## Viewers

Run the following viewer builds serially. By default the scene builder
writes `dist/kern-scenes` even with different output directories. Avoid
other builds in this checkout while tests read the generated files.
Rebuild after source changes since the direct check can reuse Wildlife's
`scene.wasm`. The first block needs no browser.

```sh
node "$web/build-scenes.mjs" --project "$web/articulation" --out "$out/articulation"
node "$web/build-scenes.mjs" --project "$web/wildlife" --out "$out/wildlife" --title Wildlife --guide "Tap the deer to replay. Drag to orbit."
node "$web/build-scenes.mjs" --project "$web/wildlife" --wildlife-inspect --out "$out/inspect" --title Pose
node "$s/wildlife.mjs"
```

Run the shared pages and direct renderer in Chrome with both backends.
The [offline demo](wildlife-demo/README.md) suite builds
`dist/web-graphics/direct/wildlife.html` itself. The mid-walk loss and emulated
touch tests each build their compiler and page in a private temporary
directory. All three files can run together and honor an explicit `KERN` path.

```sh
node tests/web-graphics/articulation.browser.mjs
node tests/web-graphics/wildlife.browser.mjs
node tests/web-graphics/inspect.browser.mjs
node "$s/direct/wildlife.browser.mjs"
node --test --test-concurrency=2 "$s"/{wildlife-demo,wildlife-touch}/*.test.mjs
```

For [Firefox](firefox/README.md), install Playwright Firefox and build
the offline page first if you skipped the demo suite. The shared page
above is also used by [desktop Safari](safari/README.md) with remote
automation enabled.

```sh
"$web/node_modules/.bin/playwright" install firefox
node "$web/direct/wildlife-demo/build.mjs"
node "$s/firefox/wildlife.mjs"
node "$s/direct-firefox/run.mjs"
```
