# Synthetic 64-joint 20,000-vertex CPU vs PAL1 pixel parity

Opt-in browser pixel comparison for the paired
[64-joint, 20,000-vertex browser benchmark](../../../bench/skeletal-animation/palette/browser/README.md).
Run from the repository root with Node 22+, Google Chrome, hardware WebGL 2
and WebGPU support, Playwright from `examples/web-graphics` (or `NODE_PATH`),
Go, `clang` and `wasm-ld`. Set `KERN` to reuse an existing compiler,
`CHROME_BIN` to select a Chrome binary, or `BACKEND=webgl2` / `BACKEND=webgpu`
to check one backend.

```sh
node --test tests/skeletal-animation/palette-pixels/pixels.mjs
BACKEND=webgl2 node --test tests/skeletal-animation/palette-pixels/pixels.mjs
BACKEND=webgpu node --test tests/skeletal-animation/palette-pixels/pixels.mjs
```

## What it checks

The test imports the benchmark's build, Chrome launch, routing, scene settings,
`player` and `verify` helpers directly from
[bench.mjs](../../../bench/skeletal-animation/palette/browser/bench.mjs) and
[probe.mjs](../../../bench/skeletal-animation/palette/browser/probe.mjs),
leaving the benchmark's timing loops unchanged. For both WebGL 2 and WebGPU,
and for one and four actors at 1280 × 720, it steps paired release wasm32
`v1` (CPU skinning) and `PAL1` (GPU skinning) players through the benchmark's
transactional `prepare → validate → commit → submit` path with diffuse shading
and a 2048² hard shadow map across ticks `0, 1, 40, 80, 119, 120, 180`:

* Hardware adapter enforcement (rejects fallback WebGPU and software WebGL 2)
  and zero console, page, or WebGPU device errors.
* Submitted pose math parity (`maxPoseError <= 1e-5`) and exact benchmark byte,
  memory, draw and triangle budgets on every tick.
* Full-frame 1280 × 720 RGBA readback of both detached canvases via an
  `OffscreenCanvas`, asserting expected sRGB background `[33, 43, 59]`,
  non-empty actor coverage, diffuse shading variation across curved surfaces,
  and visible pixel differences (`max RGB channel diff > 8/255`) within
  `floor(actorPixels / 4000)`.
* Motion between ticks `0` and `120`, plus two negative controls proving
  sensitivity: comparing `v1(120)` against `pal1(0)` (bind pose) and against
  `pal1(119)` (one-tick staleness).
* Unshadowed comparison at tick `120` via `prepare({ ...frame, shadow: undefined })`
  and `submit()`, checking inter-actor cast shadow parity in the four-actor
  scene.

## Local run (Apple M4 Pro)

Run on macOS 27.2.1 (Apple M4 Pro), Chrome 159.0.8154.113, Go 1.27.5
(`./cmd/kern`), Node 26.15.1, Playwright 1.59.1. WebGL 2 reported
`ANGLE (Apple, ANGLE Metal Renderer: Apple M4 Pro, Unspecified Version)`;
WebGPU reported `apple` / `metal-3` (`isFallbackAdapter: false`). Maximum
submitted pose error was `1.104e-7` in all four cases.

| Backend | Actors | Visible diffs (`>8`) | Worst channel diff (`max` / `any`) | 1-tick stale (`>8`) | Tick 120 cast shadow (`v1` / `PAL1` / `maskDiff`) |
| --- | ---: | ---: | --- | ---: | --- |
| WebGL 2 | 1 | 0 / 7 ticks | 0 (`0` px) | 369 px | 0 / 0 / 0 |
| WebGL 2 | 4 | 0 / 7 ticks | 1 (`1` px at tick 119) | 2,344 px | 613 / 613 / 0 |
| WebGPU | 1 | 0 / 7 ticks | 0 (`0` px) | 366 px | 0 / 0 / 0 |
| WebGPU | 4 | 0 / 7 ticks | 1 (`149` px at tick 1; `1` px at 120, 180) | 2,340 px | 614 / 614 / 0 |

## Limitations

* **Unmodified 1-actor scene has no shadow receiver or self-shadowing.**
  Under the benchmark light `[-0.36, -0.48, -0.8]`, the single curved strip
  casts no visible shadow onto itself (`0` shadowed pixels at tick 120). The
  four-actor scene does exercise real inter-actor cast shadows (`613`–`614`
  visibly shadowed pixels at tick 120 with `0` mask differences), while
  dedicated moving-shadow receiver checks live in
  [palette-webgl-render](../palette-webgl-render/README.md),
  [palette-webgpu-render](../palette-webgpu-render/README.md), and
  [wildlife-render](../wildlife-render/README.md).
* **Sampled ticks, not all 1,000 qualification ticks.** The test compares seven
  representative ticks spanning setup, incremental update, peak bend and return
  (`0, 1, 40, 80, 119, 120, 180`), not every tick of the 1,000-tick timing run.
* **Diffuse shading and detached canvases only.** The benchmark uses diffuse
  shading and detached 1280 × 720 canvases read back via 2D `drawImage` +
  `getImageData`. It does not test PBR, tone mapping, picking, compositor
  presentation, display refresh cadence, or WebGPU/WebGL device loss recovery.
* **Chrome on macOS arm64 only.** Headless Chrome 159 on Apple M4 Pro was
  verified; Safari, Firefox, Windows/Linux GPUs and physical mobile devices
  remain untested here.
* **Not a timing run.** Readbacks happen synchronously after each step outside
  any timing harness; use
  [bench.mjs](../../../bench/skeletal-animation/palette/browser/bench.mjs) for
  frame-cost measurements.
