# Experimental browser graphics

Desktop checkpoint on 2026-12-30 for the [web graphics plan](../../specs/web-graphics/PLAN.md).
P0–P5 have landed through `f8bed31`. P6 is in progress. This report covers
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
| Playwright Firefox 148.0.2 | wasm32 box and sculpture on both forced backends with mouse picking, edits, loss, recovery, resize and teardown. |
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

| Backend | Kern step, validation and view update | CPU render submission | Animation callback interval |
|---|---:|---:|---:|
| WebGPU | 0.1 / 0.2 | 0.2 / 0.3 | 16.7 / 16.7 |
| WebGL 2 | 0.1 / 0.2 | 0.2 / 0.3 | 16.7 / 16.7 |

Both runs retained 14 objects, averaged five draw calls per frame and
produced 128 command bytes per measured frame. Geometry and instance data
remained unchanged. The timer measures JavaScript and Wasm work and CPU
submission. GPU execution, presentation and input latency are unmeasured.
These observations do not establish a speed advantage for either backend.

Remaining P6 work includes matched raw knot orbit and shape-edit timing,
separate generation, validation and copy measurements, teardown of entire
host sessions under concurrent loading, and measurements on a phone.
Only simulated iOS devices appeared in the Xcode inventory. P7 still
requires a connected physical iPhone, release automation and the full
compiler and browser matrix.
