# Optional GPU draw-pass timing (64-joint benchmark)

Opt-in browser GPU pass timing for the paired
[64-joint, 20,000-vertex browser benchmark](../palette/browser/README.md).
Run from the repository root with Node 22+, Google Chrome, hardware WebGPU
and/or WebGL 2 support, Playwright from `examples/web-graphics` (or
`NODE_PATH`), Go, `clang` and `wasm-ld`. Set `KERN` to reuse an existing
compiler or `CHROME_BIN` to select a Chrome binary.

```sh
node bench/skeletal-animation/gpu-timing/bench.mjs --probe-only
node bench/skeletal-animation/gpu-timing/bench.mjs
node bench/skeletal-animation/gpu-timing/bench.mjs --renderer webgpu --full --out /tmp/gpu-timing-webgpu.json
node bench/skeletal-animation/gpu-timing/bench.mjs --renderer webgl2 --full --out /tmp/gpu-timing-webgl2.json
node bench/skeletal-animation/gpu-timing/bench.mjs --qualification --out /tmp/gpu-timing-qualification.json
```

`--renderer` accepts `all` (default: probe and measure WebGPU then WebGL 2),
`webgpu`, or `webgl2`. Sampling defaults to 8 warm + 20 measured pairs;
`--full` runs 60 warm + 240 measured pairs (one pose cycle); `--qualification`
runs five trials of 120 warm + 1,000 measured pairs per actor count, matching
the [PLAN measurement protocol](../../../specs/skeletal-animation/PLAN.md#measurement-protocol).

## Capability probe and test-only hooks

The runner imports `SCENE`, `build`, `launchChrome`, `routeBenchmark`, `player`
and `verify` from the paired browser benchmark (`../palette/browser/bench.mjs`
and `../palette/browser/probe.mjs`). Chrome is launched with `launchChrome()`
and **no capability-override flags** (no Dawn unsafe APIs or unquantized
timestamp flags).

Before measuring each backend, `probe(backend)` verifies hardware execution and
tests GPU timer support on a live render pass:

* **WebGPU (`timestamp-query`)**: Checks a non-fallback hardware adapter for
  `adapter.features.has('timestamp-query')`, requests a device with
  `requiredFeatures: ['timestamp-query']`, and executes a self-test render pass
  with `timestampWrites`, `resolveQuerySet`, `copyBufferToBuffer` and
  `mapAsync`.
* **WebGL 2 (`EXT_disjoint_timer_query_webgl2`)**: Checks a hardware renderer
  string via `WEBGL_debug_renderer_info`, requests
  `EXT_disjoint_timer_query_webgl2`, requires `TIME_ELAPSED_EXT` counter bits
  `> 0`, and runs a self-test `beginQuery` / `clear` / `endQuery` readback
  checking `GPU_DISJOINT_EXT`.

If a backend does not expose working GPU timing, the runner records the probe
evidence with `status: "unsupported"` and skips timing that backend instead of
falling back to flags or synthetic estimates.

Where supported, production renderers (`examples/web-graphics/direct/`) remain
unmodified. All instrumentation lives in `page.mjs` as test-only hooks:

* **WebGPU hook**: Temporarily wraps `GPUAdapter.prototype.requestDevice` only
  during `player()` creation to include `'timestamp-query'`, then wraps
  `device.createCommandEncoder` on each player's device to attach
  `timestampWrites` to the shadow depth pass (`colorAttachments.length === 0`)
  and color pass (`colorAttachments.length === 1`), appending
  `resolveQuerySet` and `copyBufferToBuffer` on `encoder.finish()`. After
  `player.step()` completes, `readBuffer.mapAsync()` reads both pass durations
  outside the wall-clock timers.
* **WebGL 2 hook**: Wraps `bindFramebuffer`, `clear`, `drawElementsInstanced`
  and `bindVertexArray` on each player's `WebGL2RenderingContext` to bracket
  the 2048² depth shadow pass and 1280 × 720 color pass with sequential
  `TIME_ELAPSED_EXT` queries. Any pair where either mode sets
  `GPU_DISJOINT_EXT` is excluded from GPU pass statistics and counted in
  `disjointPairs`.

Every measured frame asserts exact draw counts (`actors` draws per shadow and
color pass), `maxPoseError <= 1e-5` via `verify()`, non-static actor palettes,
zero console/page/WebGPU/WebGL errors, and exact benchmark byte budgets.

## Local results (Apple M4 Pro, normal Chrome 159)

Measured on macOS 27.2.1 (Apple M4 Pro), Chrome 159.0.8154.113 (normal launch
via `launchChrome()`, `crossOriginIsolated: true`, no capability flags), Go
1.27.5 (`./cmd/kern` from checkout `5e128e24`), clang / wasm-ld 23.1.8, Node
26.15.1 and Playwright 1.59.1.

### Capability evidence

| Backend | Adapter | Timing API | Probe result | Precision / notes |
| --- | --- | --- | --- | --- |
| WebGPU | `apple` / `metal-3` (`isFallbackAdapter: false`) | `timestamp-query` | **Supported** | Quantized to `65,536 ns` (`65.536 µs`); `0` zero-bucket draw passes across 40,000 timed passes |
| WebGL 2 | `ANGLE (Apple, ANGLE Metal Renderer: Apple M4 Pro, Unspecified Version)` | `EXT_disjoint_timer_query_webgl2` | **Supported** | `TIME_ELAPSED_EXT` 64-bit (`TIMESTAMP_EXT` reports `0` bits); `0` disjoint pairs |

### Five-trial qualification (`--qualification`, 20,000 paired GPU-timed frames)

Five alternating trials per actor count and backend (120 warm + 1,000 measured
pairs per trial; `v1` first in trials 1, 3, 5 and `PAL1` first in trials 2, 4;
5,000 valid pairs and `0` disjoint pairs per row). Maximum submitted pose error
was `1.104e-7` in all 20 trials.

Each cell reports the median of the five trial values as `p50 / p95 (mean)` in
milliseconds. Paired differences are `PAL1 minus v1` within each tick before
taking percentiles (positive means PAL1 spent more time; negative favors PAL1).

#### Isolated GPU draw-pass timings

| Backend | Actors | Pass | v1 (ms) | PAL1 (ms) | Paired PAL1 minus v1 (ms) |
| --- | ---: | --- | ---: | ---: | ---: |
| WebGPU | 1 | `shadowPassMs` | `0.197 / 0.197 (0.174)` | `0.197 / 0.197 (0.177)` | `0.000 / 0.066 (+0.002)` |
| WebGPU | 1 | `colorPassMs` | `0.197 / 0.262 (0.216)` | `0.197 / 0.262 (0.218)` | `0.000 / 0.066 (+0.002)` |
| WebGPU | 1 | `gpuPassTotalMs` | `0.393 / 0.459 (0.390)` | `0.393 / 0.459 (0.395)` | `0.000 / 0.131 (+0.004)` |
| WebGPU | 4 | `shadowPassMs` | `0.393 / 0.393 (0.387)` | `0.393 / 0.393 (0.388)` | `0.000 / 0.066 (+0.001)` |
| WebGPU | 4 | `colorPassMs` | `0.655 / 0.721 (0.671)` | `0.655 / 0.721 (0.674)` | `0.000 / 0.066 (+0.005)` |
| WebGPU | 4 | `gpuPassTotalMs` | `1.049 / 1.114 (1.058)` | `1.049 / 1.114 (1.064)` | `0.000 / 0.066 (+0.005)` |
| WebGL 2 | 1 | `shadowPassMs` | `0.172 / 0.237 (0.174)` | `0.174 / 0.197 (0.176)` | `+0.002 / +0.051 (+0.001)` |
| WebGL 2 | 1 | `colorPassMs` | `0.381 / 0.433 (0.384)` | `0.381 / 0.430 (0.382)` | `0.000 / +0.075 (-0.002)` |
| WebGL 2 | 1 | `gpuPassTotalMs` | `0.553 / 0.664 (0.558)` | `0.555 / 0.636 (0.558)` | `+0.001 / +0.125 (-0.001)` |
| WebGL 2 | 4 | `shadowPassMs` | `0.389 / 0.561 (0.396)` | `0.390 / 0.574 (0.408)` | `+0.001 / +0.179 (+0.003)` |
| WebGL 2 | 4 | `colorPassMs` | `0.970 / 1.363 (0.993)` | `0.975 / 1.399 (1.007)` | `+0.004 / +0.398 (+0.004)` |
| WebGL 2 | 4 | `gpuPassTotalMs` | `1.359 / 1.846 (1.389)` | `1.366 / 1.976 (1.415)` | `+0.006 / +0.512 (+0.010)` |

#### Accompanying wall-clock context (same instrumented runs)

| Backend | Actors | Metric | v1 (ms) | PAL1 (ms) | Paired PAL1 minus v1 (ms) |
| --- | ---: | --- | ---: | ---: | ---: |
| WebGPU | 1 | `stepMs` | `0.920 / 1.030 (0.936)` | `0.025 / 0.035 (0.024)` | `-0.895 / -0.850 (-0.911)` |
| WebGPU | 1 | `submitMs` | `1.595 / 1.745 (1.613)` | `1.670 / 1.820 (1.684)` | `+0.070 / +0.195 (+0.065)` |
| WebGPU | 1 | `totalMs` | `3.385 / 3.880 (3.395)` | `2.240 / 2.590 (2.234)` | `-1.180 / -0.650 (-1.161)` |
| WebGPU | 4 | `stepMs` | `4.035 / 4.855 (4.094)` | `0.090 / 0.115 (0.093)` | `-3.950 / -3.515 (-4.008)` |
| WebGPU | 4 | `submitMs` | `2.355 / 2.720 (2.410)` | `2.445 / 2.855 (2.473)` | `+0.095 / +0.390 (+0.062)` |
| WebGPU | 4 | `totalMs` | `8.480 / 10.025 (8.592)` | `3.360 / 4.145 (3.419)` | `-5.135 / -4.125 (-5.172)` |
| WebGL 2 | 1 | `stepMs` | `0.980 / 1.210 (1.010)` | `0.035 / 0.045 (0.034)` | `-0.940 / -0.875 (-0.973)` |
| WebGL 2 | 1 | `submitMs` | `0.220 / 0.285 (0.225)` | `0.200 / 0.260 (0.205)` | `-0.015 / +0.050 (-0.021)` |
| WebGL 2 | 1 | `totalMs` | `3.085 / 3.730 (3.203)` | `1.765 / 2.300 (1.841)` | `-1.310 / -0.790 (-1.333)` |
| WebGL 2 | 4 | `stepMs` | `3.995 / 4.515 (4.030)` | `0.085 / 0.105 (0.090)` | `-3.910 / -3.570 (-3.940)` |
| WebGL 2 | 4 | `submitMs` | `0.300 / 0.365 (0.298)` | `0.275 / 0.355 (0.279)` | `-0.020 / +0.055 (-0.019)` |
| WebGL 2 | 4 | `totalMs` | `7.490 / 8.880 (7.559)` | `2.840 / 4.310 (2.978)` | `-4.575 / -3.125 (-4.532)` |

### Interpretation

At four actors, the median paired step savings were 3.950 ms on WebGPU
and 3.910 ms on WebGL 2. The corresponding paired mean differences in
summed GPU pass time were +0.005 ms and +0.010 ms. The WebGPU estimate
is smaller than a single timestamp quantum. These trials show little
change in pass time relative to the host savings. The WebGL 2 tail
varied more, with a paired p95 of +0.512 ms for the four-actor pass sum.

Compare v1 and PAL1 within each backend. WebGPU resolves 4× MSAA within
the color pass. WebGL 2 requests antialiasing without checking the sample
count and ends the query before any subsequent browser-managed resolve.
The sum excludes time between passes. These measurements cannot isolate
the cause of the extra 0.070–0.095 ms in median WebGPU submission time.

## Caveats and scope

* **WebGPU timestamp quantization.** Normal Chrome quantizes WebGPU
  `timestamp-query` values to `65,536 ns` (`65.536 µs`). Single-frame medians
  snap to multiples of `0.065536 ms`, which is why paired `p50` is `0.000 ms`
  while the 1,000-pair mean dithers across bucket boundaries and agrees closely
  with WebGL 2's higher-resolution timer.
* **What is and is not timed.** `shadowPassMs` and `colorPassMs` isolate the
  two GPU draw passes only. They exclude CPU evaluation/staging, buffer/texture
  uploads, WebGPU `copyTextureToTexture` to the canvas, compositor
  presentation, and display refresh cadence. Because WebGPU's `resolveQuerySet`
  and `copyBufferToBuffer` execute in the submitted command buffer, treat
  [../palette/browser/bench.mjs](../palette/browser/bench.mjs) as the
  uninstrumented wall-clock reference.
* **Uncontrolled host load and platform scope.** Host load was not isolated
  (WebGL 2 trials 3–5 showed higher p95 tail spikes under background load while
  medians stayed stable). Results cover Chrome 159 on macOS arm64 (Apple M4
  Pro) only; Safari, Firefox, Windows/Linux GPUs and mobile devices are
  untested.
