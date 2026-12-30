# Experimental browser graphics

Desktop checkpoint on 2026-12-30 for the [web graphics plan](../../specs/web-graphics/PLAN.md).
P6 desktop checks cover the interactive examples introduced in `f8bed31`. This report covers
the Go-based compiler, the typed scene writer and the Three.js host.
Physical iOS Safari, full target regression testing and the release matrix
are still open.

## Reproduce

On macOS 27.2.1 arm64 with an Apple M4 Pro, this run used Go 1.27.5,
Clang and LLD 23.1.8, Node 26.15.1, Three.js 0.188.0 and Playwright 1.59.1.
Use the [starter guide](../../examples/web-graphics/README.md) for setup.
The commands below use a clean build of the Go CLI and release Wasm.

```sh
mkdir -p dist
go build -o dist/kern-scenes ./cmd/kern
export KERN="$PWD/dist/kern-scenes"
npm --prefix examples/web-graphics ci
npm --prefix examples/web-graphics run scenes
npm --prefix examples/web-graphics run scenes -- --target wasm64
node --test tests/web-graphics/*.test.mjs
npm --prefix examples/web-graphics run test:scenes
WASM64=1 npm --prefix examples/web-graphics run test:scenes
node examples/web-graphics/test/hosting.mjs
node examples/web-graphics/test/local-smoke.mjs --scene
node tests/web-graphics/view-browser.mjs
node examples/web-graphics/test/failures.mjs
node examples/web-graphics/test/animation.mjs
node examples/web-graphics/test/lifecycle.mjs
node examples/web-graphics/test/knot-bench.mjs
```

To replay the wasm32 interaction, diagnostic and failure checks in Firefox,
set `FIREFOX` to the Playwright Firefox executable for the locked revision
and repeat those three commands. Test pages and screenshots are generated
under `dist/web-graphics`. Each bundle has an adjacent inventory file.

| wasm32 input | Bytes | SHA-256 |
|---|---:|---|
| box.wasm | 13,192 | `dd4a10db9e49b842fd36f86d2b322dd4b78ab33101f6536daadad99a100bb417` |
| sculpture.wasm | 24,783 | `d1124d033ba9c0a0a5be8e71277c19a0720ef783e6b5b1625636ef9bfab67d7a` |
| base.glb | 60,968 | `83d650c1685906e8a92815af459af511f8a6f6a4413b8a3971d023c49c08ba91` |

## Observed coverage

| Environment | Results |
|---|---|
| Installed Safari 27.2 on macOS | wasm32 sculpture selected WebGPU in auto mode. Both forced modes also passed. Each run drew 120 animated frames with stable geometry and instance update counts, over 15,000 visible pixels at 256 × 256 and a ray hit on node 4. |
| Headless Chrome 159.0.8154.113 | wasm32 and wasm64 box and sculpture on both forced backends. Mouse and touch, pin selection, group replacement, material change, real context and device loss, resize, teardown. Standalone box offline, external starter on loopback and sculpture over local HTTPS with an ephemeral test certificate. |
| Playwright Firefox 148.0.2 | wasm32 and wasm64 box and sculpture on both forced backends with mouse picking, edits, loss, recovery, resize and teardown. |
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
buffers and one program. Three used two draws including the output pass.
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
