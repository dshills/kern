# Experimental browser graphics

Desktop checkpoint on 2026-12-30 for the [web graphics plan](../../specs/web-graphics/PLAN.md).
The Go compiler, scene writer and Three.js host are experimental. P6 desktop
work landed in `396d5b2`. P7 uses a separate release gate for the full matrix.
Physical iPhone testing is deferred. No desktop result qualifies iOS.

## Self-hosted builds

The Kern compiler changes in `cf0fdd3` were tested with the graphics
sources from `5b170ef`. The original [hosting test](../../examples/web-graphics/test/hosting.mjs)
built a copy of the box project in another directory. The resulting
Wasm32 module differed from the original by 16 bytes in length. Its trap
table named the absolute build and installation paths. After the
[compiler fix](../../selfhost/resolve/lower.kern), the two builds were
byte-identical. The hosting test still compares every byte.

On macOS arm64 with Clang and LLD 23.1.8, the unpacked kit passed
`scripts/test-web-graphics.sh --selfhost --ci`. On Linux x86-64 with
Clang and LLD 18.1.3 the unpacked kit built a separate set of pages
and modules. Both hosts ran 36 Node tests with no skips and replayed
900 Metropolis ticks at each pointer width. Both used Node 26.15.1
and Wasmtime 51.0.0 with Go blocked.

| Build host | Files | SHA-256 of artifacts.json |
| --- | ---: | --- |
| macOS arm64 | 31 | `2cbb1dfd764cd19b6cea7f997b8f9ce2504a5d02cb5eb274e1932ceae780dbc6` |
| Linux x86-64 | 31 | `52869ff4f83389d8b5f8553a433756f31b520a017811b7ab1d070166f181ec7a` |

Chrome 159.0.8154.113 and Firefox 148.0.2 on macOS exercised both sets
with WebGL 2, WebGPU and Memory64 available. Chrome could not start its
sandbox on the Linux machine. For that set, we verified the manifest
and lock on the Mac before and after running `test/qualify.mjs` and
the quick Metropolis browser test in both browsers. Those checks cover
the transferred pages. Linux browser execution, Safari and physical
devices remain outside this run.

## Reproduce

On macOS 27.2.1 arm64 with an Apple M4 Pro, the local runs used Go 1.27.5,
Clang and LLD 23.1.8, Node 26.15.1, Three.js 0.188.0, Playwright 1.59.1
and Wasmtime 51.0.0. Install the toolchain in the [starter guide](../../examples/web-graphics/README.md)
and provide OpenSSL, Chrome and Python. Run at the repository root.

```sh
python3 -m venv dist/graphics-env
export PYTHON="$PWD/dist/graphics-env/bin/python"
"$PYTHON" -m pip install --only-binary=:all: wasmtime==51.0.0
npm --prefix examples/web-graphics ci
examples/web-graphics/node_modules/.bin/playwright install firefox
scripts/test-web-graphics.sh --ci
scripts/test-web-graphics.sh --desktop --reuse
```

The default `--fast` path builds the examples and runs compiler, protocol,
Wasmtime and Chrome tests. The `--ci` run adds the locked Firefox and a
short knot transfer check. The desktop run adds full host teardown, timing
runs and local Safari smoke pages. It uses the installed Safari even when
remote automation is disabled. `--reuse` validates the original 23 files,
the dependency lock and source revision before loading the pages. No
graphics artifact is recompiled in that mode. The compiler and its test
fixtures are still built locally.

The local `--ci` rehearsal passed from an empty output directory on
`3dd78dd` plus the P7 changes. A second checkout passed `--desktop --reuse`
with that artifact set. The box smoke page also passed separately. The manifest SHA-256 was
`7107096ee3fbbd81e7d1021111b44bb8079d32f95693c49296ceeff07f13949f`.
The manifest includes its producing revision, so a new commit changes that
digest. The package lock SHA-256 was
`6462850be7332b4dae5e85300139a7b9bfbab5ab57ebc5a3cac721af2d55fb60`.
Each production and test page was checked for its matching embedded module.
See `dist/web-graphics/artifacts.json` for per-file hashes. The browser
tests save screenshots such as `chromium-sculpture-webgpu.png` and
`firefox-sculpture-webgl2-mobile.png` in that directory. Mobile screenshots
exercise a resized desktop viewport. The two timing files are
`animation.log` and `knot.jsonl`.

| Input | Bytes | SHA-256 |
|---|---:|---|
| knot32.wasm | 1,381 | `65e1b85229a78e2dd6a5c28f17a2889b6cf7afe74008a3a4edf2421dbfa0fc1f` |
| knot.wasm (Memory64) | 1,409 | `f8210013d5318e9a0db0a5b708bbd785c49418c833c40a8bf6fd3d56d9552f3a` |
| box64.wasm | 14,241 | `52fa95ff0f3ebe312eb69db3b1b6085d41fb42396bb8a1f09a2ecaefeb916619` |
| sculpture64.wasm | 26,558 | `2109206062c849c0077e034930c9775f970ab6bc2e2a7c1ffc4962a3f2c298fc` |
| box.wasm | 13,192 | `dd4a10db9e49b842fd36f86d2b322dd4b78ab33101f6536daadad99a100bb417` |
| sculpture.wasm | 24,783 | `d1124d033ba9c0a0a5be8e71277c19a0720ef783e6b5b1625636ef9bfab67d7a` |
| base.glb | 60,968 | `83d650c1685906e8a92815af459af511f8a6f6a4413b8a3971d023c49c08ba91` |

## Observed coverage

| Environment | Results |
|---|---|
| Installed Safari 27.2 on macOS | The wasm32 knot, box and sculpture passed auto, forced WebGPU and forced WebGL 2. The box picked node 3. The sculpture selected WebGPU in auto mode. Each sculpture run drew 120 animated frames with stable geometry and instance update counts, 13,583 to 14,565 visible pixels at 256 × 256 and a ray hit on node 4. |
| Headless Chrome 159.0.8154.113 | wasm32 auto and both widths on both forced backends. Mouse and touch, pin selection, group replacement, material change, real context and device loss, resize, teardown. Standalone box offline, external starter on loopback and sculpture over local HTTPS with an ephemeral test certificate. |
| Playwright Firefox 148.0.2 | wasm32 auto and both widths on both forced backends with mouse picking, edits, loss, recovery, resize and teardown. |
| Chrome and Firefox | Forced WebGPU rejection, automatic WebGL 2 fallback, both renderers unavailable, failed texture decode, zero size, DPR change, simulated visibility transitions, failed update and retirement. |

The independent CPU reference and stock starter agreed on 441 ray probes
and 36 projected vertices. The diagnostic render target passed 12 color and
pick checks, three marker centers and 25 scene-view teardown cycles on
each backend in both Chrome and Firefox. Application geometry, attributes
and uniform buffers returned to zero. The shared diagnostic render target
and its two textures remained allocated until the harness disposed them.

The scene tests wrapped WebGL array and element buffer writes and WebGPU
vertex and index queue writes. Parent animation and finish edits added zero
such writes. Selecting a pin caused one matrix batch write. Uniform uploads
are outside these counts. The 1,024 pin matrices occupy 65,536 bytes.

## Animated sculpture timing

Headless Chrome 159 on the Mac above, wasm32, 1200 × 780 drawing buffer,
DPR 1. The runner discards 120 warm-up frames and measures the next 600.
Each row is one run. The columns show p50 / p95 in milliseconds.

| Backend | Input write | Kern generation | Validation and decode | All CPU update work | Render submission | Callback interval |
|---|---:|---:|---:|---:|---:|---:|
| WebGPU | 0 / 0.1 | 0 / 0.1 | 0.1 / 0.1 | 0.1 / 0.2 | 0.2 / 0.3 | 16.7 / 16.8 |
| WebGL 2 | 0 / 0.1 | 0 / 0.1 | 0.1 / 0.1 | 0.1 / 0.2 | 0.2 / 0.3 | 16.7 / 16.7 |

The fixed simulation step is 1/60 s. A zero time can mean work below
the timer resolution. Each update writes 80 input bytes and decodes 128
command bytes. There are no bulk geometry or instance copies. A separate
60-frame replay found zero additional mesh writes. Both renderers held
14 scene objects, four geometries, four textures and eight programs.
Each submitted five draws per frame on average, including renderer passes.

## Matched knot comparison

The same Chrome, viewport, warm-up and sampling counts apply here. The
[benchmark](../../examples/web-graphics/test/knot-bench-page.mjs) uses
a fixed camera path and edit sequence with the same wasm32 knot on every
path. Raw uses the original shader. Three.js uses a lit standard material.
The validation column includes argument checks, view construction and
bounds updates. Frame intervals are measured between animation callbacks.
All times are p50 / p95 in milliseconds. GPU execution, presentation and
input latency are unmeasured.

| Renderer | Action | Generation | Validation | CPU copy | Submission | Interval |
|---|---|---:|---:|---:|---:|---:|
| Raw WebGL 2 | orbit | 0 / 0 | 0 / 0 | 0 / 0 | 0.025 / 0.03 | 16.665 / 16.67 |
| Raw WebGL 2 | edits | 0.04 / 0.045 | 0.01 / 0.015 | 0 / 0 | 0.265 / 0.31 | 16.665 / 16.67 |
| Three WebGL 2 | orbit | 0 / 0 | 0 / 0 | 0 / 0 | 0.195 / 0.26 | 16.665 / 16.67 |
| Three WebGL 2 | edits | 0.04 / 0.045 | 0.36 / 0.39 | 0.005 / 0.01 | 0.26 / 0.44 | 16.665 / 16.67 |
| Three WebGPU | orbit | 0 / 0 | 0 / 0 | 0 / 0 | 0.225 / 0.3 | 16.665 / 16.67 |
| Three WebGPU | edits | 0.04 / 0.045 | 0.365 / 0.38 | 0.005 / 0.01 | 0.285 / 0.335 | 16.665 / 16.67 |

All three orbit runs produced zero mesh calls, copies and vertex or index
uploads. The earlier synchronous orbit check could miss repeated writes
across browser frames. The separate transfer replay caught an unnecessary
294,912-byte vertex upload caused by Three's dynamic draw hint. The
adapter now updates the attribute only when its version changes.

Each 600-edit replay uploaded 176,947,200 vertex bytes and zero index
bytes. Three copied the same number of bytes into its retained geometry.
Raw submitted a view into Wasm memory directly. Its single draw used two
buffers and one program. Three used two draws including the output pass, two geometries and four programs.
Resource counts stayed constant after warm-up. These runs establish a
transfer baseline. Repeat them before setting time limits on other devices.

## Recovery and cleanup

Both Chrome and Firefox passed 25 full host mount and disposal cycles per
backend, in addition to the scene-view test. Each teardown left zero
tracked event handlers, observers, pending frames, devices and live view
objects. The tests injected startup loss and failed recovery, delivered
stale callbacks, checked retired sessions, and verified object identity
and picking after real WebGL context loss and WebGPU device destruction.
Physical iPhone timings and qualification are deferred.

## Qualification status

| Row | Evidence and remaining work |
|---|---|
| A1 | Debug and release cross-engine checks passed. The Go compiler and standard library bootstrap passed. Native and board release CI remain separate gates. |
| A2 | The width-specific compiler tests and the slot, packet and suite fixtures checked layouts, growth, arithmetic, memory operations and traps. Wasmtime validated all six graphics modules. |
| A3 | Both knot binaries passed trig and guard tests. The desktop transfer replay passed all three paths. |
| A4 | Interactive examples and the independent Three.js comparison passed. |
| A5 | The Chrome and Firefox diagnostics passed on both backends. The same engines passed auto mode, forced fallback and editing. |
| A6 | All 30 Node tests and the lifecycle checks passed. Both Kern writer tests ran under the interpreter and native backend at both optimization levels. |
| A7 | Desktop browser versions are listed above. Real iOS Safari and the full WebDriver run are open. |
| A8 | Desktop timing, screenshots and hashes are reproducible with the commands above. Physical phone measurements and the hosted workflow run remain open. |

Chrome's command-line DOM dump crashed during shutdown on this Mac. Running
`KERN_WASM_PLAYWRIGHT=1 scripts/test-wasm64.sh` passed the same page checks
in sandboxed Chrome, alongside Node and Wasmtime, at both optimization levels.
Safari WebDriver declined to start a session because Remote Automation was
disabled. No settings were changed. The [release checklist](../releasing.md#web-graphics-qualification)
describes the provisioned Apple job. The full check requires actual
devices and a matching HTTPS deployment. A missing device leaves M4 open.
