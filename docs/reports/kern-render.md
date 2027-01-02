# Kern Render qualification log

[Delivery plan](../../specs/kern-render/PLAN.md) · [Wire format](../../specs/kern-render/PACKET.md)

## P0 baseline

Apple M4 Pro, Chrome 159. The direct reference passed 56 Node tests and
the interactive box checks for WebGPU, WebGL 2 and fallback. Three.js
Pavilion passed picking, resize and recovery. Reproduce with
`node --test tests/web-graphics/direct*.test.mjs`,
`node tests/web-graphics/direct.browser.mjs` and
`node examples/web-graphics/test/pavilion.browser.mjs`.

| wasm32 release scene | Bytes | SHA-256 |
| --- | ---: | --- |
| Box | 10882 | e3cda0e7b482dd99b2610bac59cc7b8c683b9ea8bff03cf68a2c048341e54910 |
| Pavilion | 49889 | f602472f802bf0df281d910cfe735cfc9983e3e3361e0e7c6f4f6500e354cb7f |

The generated two-frame triangle in tests/kern-render/golden.mjs has no
external assets. Run `node --test tests/kern-render/*.test.mjs` to verify
both hashes, the transform change, immutable uploads and rejection of
invalid packets. A test caught a mistaken truncation fixture that removed
only arena padding. The invalid case now removes an index byte.

The capacity limits are provisional. Larger city profiles, timing comparisons
and the intermittent Des Moines 56-second shadow difference remain outside
the box and Pavilion baseline. Keep the reference engine as default.

## P1–P5 opt-in implementation

Run from the repository root with a working compiler toolchain and
`npm --prefix examples/web-graphics ci` installed.

```sh
scripts/test-web-graphics.sh --kern-render
node tests/kern-render/bench.mjs
node --test tests/web-graphics/direct*.test.mjs tests/kern-render/*.test.mjs
(cd render/core && ../../dist/bootstrap/kern0 test)
go test ./compiler/analysis -run '^TestHostedOnlyInventory$' -count=1
```

The graphics command builds both engines and compares application binaries
using the same compiler. It needs Chrome with both GPU APIs. Add
`--selfhost` for the native compiler with Go blocked. To use an existing
compiler without the full harness, run
`KERN="$PWD/dist/bootstrap/kern-self" tests/kern-render/check.sh`.

### Local evidence

- **P1.** The isolated registry passed 11 Kern tests. Wasm replay passed
  setup, all six invalid protocol vectors with unchanged arena, transform
  and 600 idle updates.
- **P2.** All 20 core tests passed in debug and release under the interpreter
  and native compiler. Box and Pavilion matched direct draw counts, IDs,
  matrices, light values and sampled ray hits on both clip conventions.
  After setup, motion and a pick, the scene-to-core copies totaled 1,020 and
  168,960 bytes respectively. Both had zero new mesh snapshot bytes over
  120 camera moves and unchanged Wasm memory sizes. The adapter counter
  measures source bytes, not physical bus traffic.
- **P3.** The offline box changed pixels on selection. Chrome 159 selected
  WebGPU automatically, fell back to WebGL 2 with WebGPU disabled, and
  reported an error when forced to use the missing API. Both forced APIs
  passed 20 box resize and renderer replacement cycles with stable Wasm
  sizes and no extra application tick on recovery. These are induced
  disposals, not hardware resets.
- **P4.** Pavilion presented its 64 × 32 HDR sky and a 2048² directional
  shadow map. Both the screen and ribbon responded to taps. The direct
  photo probes differed between APIs by at most two 8-bit levels. Mean
  per-channel errors against the CPU reference were below one code, with
  deviations up to six near bright lobes. The filter uses nine roughness
  levels from 0.2 to 1, the unfiltered mirror and a diffuse irradiance layer.
  The browser test covers sky changes, disposal and discarded submissions.
  The texture ledger counts explicit deletion and whole-device destruction.
- **P5.** Box, Pavilion and Block Study passed offline auto, forced WebGPU
  and forced WebGL 2 in Chrome with both the Go and self-hosted drivers.
  The self-hosted run used an isolated source copy with the native compiler
  selected explicitly. Firefox and Playwright WebKit passed WebGL 2
  presentation and center picks on all three in a separate smoke run.
  WebKit used local files with HTTP(S) blocked because offline mode failed
  during file navigation. The bootstrap input hash and hosted inventory
  passed. No pin change was needed for the renderer.

| Go-built scene | Draws | Instances | Triangles | HTML bytes | gzip bytes |
| --- | ---: | ---: | ---: | ---: | ---: |
| Box | 1 | 1 | 12 | 164297 | 64033 |
| Sun Pavilion | 33 | 1325 | 18840 | 216303 | 81440 |
| Block Study | 57 | 120 | 211774 | 340671 | 126293 |

The renderer module is 57,543 bytes before embedding. Block Study's
application hash is `dd6b46cfd79a62ca16319088282b456392cf54a6c9379c7017bea78eb40b0231`.
Each fresh pair matched byte for byte. An older Block Study artifact
differed, which is why the runner builds the reference on every run.

### Camera-only CPU cost

Node 26.15.1, Apple M4 Pro. Five alternating pairs per depth convention,
120 warmup and 600 measured orbit frames per run, 960 × 540, diffuse only.
Times in microseconds include the Kern packet copy and decoding. They omit
scene steps, browser scheduling, environment filtering and GPU rendering.

| Scene and depth | Direct p50 / p95 | Kern p50 / p95 |
| --- | ---: | ---: |
| Box WebGPU | 4.5 / 9.2 | 4.8 / 9.5 |
| Box WebGL 2 | 3.9 / 5.3 | 1.9 / 5.1 |
| Block Study WebGPU | 20.0 / 73.5 | 12.7 / 41.8 |
| Block Study WebGL 2 | 17.8 / 48.8 | 11.8 / 12.8 |

An earlier pass rebuilt the entire draw list on camera changes. Its Block
Study medians were 98 and 70 microseconds. The core now tracks committed
scene changes and the adapter verifies identical descriptors before reuse.
Small samples varied considerably across runs. These numbers do not
establish an end-to-end frame rate advantage.

### Open gates

Keep this engine opt-in. The 32 MiB arena is reserved even for Box.
Pavilion reserves about 36.5 MB of renderer memory plus 1.44 MB of
application memory. Filter startup remains synchronous JavaScript.
Full GPU memory accounting, matched photographic timing and image
comparisons with Three.js, independent developer onboarding, desktop Safari
and physical iOS qualification remain open. The renderer submits every
mesh and retains original instance order. It does not implement dynamic
visibility, native GPU execution or the larger flight profiles.
