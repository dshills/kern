# Orbital direct backends vs. Three.js Orbital

Offline desktop Chrome comparison of the two direct Orbital diagnostic
backends (plain WebGL 2 and plain WebGPU) against ordinary Three.js
Orbital (`WebGPURenderer` forced to WebGL 2 and WebGPU) on identical
ORB1 mission data from `file://` URLs with no server, no remote hosts,
and no renderer edits.

The full measurements below describe revision `fc491ec9`. A later
`--quick` run at `200220f5` verified both missions on both APIs after
the addition of optional PBR shading. The direct page grew from 109,365
to 117,956 bytes (45,831 bytes compressed). Its Wasm module still matched
the production page byte for byte. The quick run used the default flat
shading. The timing tables retain the original five-round measurements.

> **The renderers draw different scenes from the same flight data.**
> The direct diagnostic renders flat Kern albedo colors
> with diffuse Lambert shading, opaque exhaust cones, a solid `#212b3b`
> background, and a `<pre>` text readout. Ordinary Three.js Orbital
> renders PBR `MeshStandardMaterial` surfaces, procedural 2D canvas
> textures and bump maps, an equirectangular reflection environment, a
> 2048 × 2048 directional shadow pass, a ray-marched TSL Earth/cloud/star
> sky shader, additive thruster plumes and navigation-light glow sprites,
> and a 2D `<canvas>` HUD driven by Kern `ORBP` projection. Lower
> payload, startup, and CPU submission costs in the direct diagnostic
> reflect both removing Three.js and omitting those visual and UI
> features.

## Environment and reproduction

Measured on macOS 27.2.1 arm64 (`darwin 27.2.0 arm64`), Apple M4 Pro,
Chrome `159.0.8154.113`, Node `v26.15.1`, Go `1.27.5`, Three.js
`0.188.0`, Playwright `1.59.1`, git revision `fc491ec9`. Viewport
`1440 × 900`, `deviceScaleFactor: 1`, `crossOriginIsolated: false`
(`file://`), offline-only request filter rejecting any `http:`/`https:`
request.

Build both standalone pages and run the benchmark from the repository
root:

```sh
npm --prefix examples/web-graphics run orbital
npm --prefix examples/web-graphics run orbital:diagnostic
node examples/web-graphics/test/orbital-direct-bench.mjs
```

Use `--quick` for a shorter smoke run (2 startup rounds, 20 warmup
frames, 60 measured frames). Default settings run 5 interleaved
startup rounds, 120 warmup + 600 measured steady frames per mission, and
a separate un-timed 60-frame API/transfer audit replay.

## Payload bytes

Both builds embed the exact same release `wasm32` module
(`55,962` bytes raw, `74,616` bytes base64, `21,080` bytes gzip-9,
SHA-256 `0ce6328c879cf9b56d6c6e88ea8ddd582c3f0580c119bbe3afdb837eec1604e6`).
The single direct diagnostic HTML file contains both the WebGL 2 and
WebGPU backends with zero npm packages.

| Artifact | Uncompressed bytes | Non-Wasm bytes | Gzip-9 bytes | SHA-256 (prefix) |
|---|---:|---:|---:|---|
| `orbital.wasm` (shared) | 55,962 | — | 21,080 | `0ce6328c879c` |
| `diagnostic/index.html` (Direct WebGL 2 + WebGPU) | 109,365 | 34,749 | 42,745 | `28a8d1e22707` |
| `index.html` (Three.js Orbital production) | 1,232,449 | 1,157,833 | 337,467 | `759a3fe2e6b4` |
| `index-test.html` (Three.js Orbital test harness) | 1,232,934 | 1,158,318 | 337,662 | `7d3c3dd28727` |

- Ordinary Three.js Orbital (`index.html`) is **11.27×** larger on disk
  than the direct diagnostic page (**33.32×** larger in non-Wasm
  HTML/CSS/JS/license bytes; **7.90×** larger under gzip-9).
- `index-test.html` adds 485 bytes over `index.html` to expose
  `window.orb` and `window.orbitalMeasure`.

## Startup

Five interleaved rounds, each opening a fresh Playwright `BrowserContext`
per target at `1440 × 900`, DPR 1, with no API prototype wrapping.
`First frame ready` is measured in-page from navigation start
(`performance.timeOrigin`) to the exit of the frame-0
`requestAnimationFrame` callback (after the first draw and UI/HUD
readiness update). Production `index.html` was measured alongside
`index-test.html` to confirm the test harness does not skew startup.

| Target | `First frame ready` median (min–max) | `First render end` median | Setup pre-submit median | Setup submit median | Setup RAF CPU median |
|---|---:|---:|---:|---:|---:|
| Direct WebGPU (`diagnostic/index.html`) | 32.9 ms (30.3–50.6) | 27.8 ms | 4.6 ms | 1.3 ms | 11.1 ms |
| Direct WebGL 2 (`diagnostic/index.html`) | 35.8 ms (32.8–45.8) | 30.8 ms | 4.7 ms | 1.1 ms | 13.9 ms |
| Three.js WebGPU (`index-test.html`) | 155.4 ms (149.8–156.4) | 153.4 ms | 17.1 ms | 61.0 ms | 81.1 ms |
| Three.js WebGPU (`index.html` prod) | 156.4 ms (145.2–175.5) | — | — | — | — |
| Three.js WebGL 2 (`index-test.html`) | 183.8 ms (177.9–205.2) | 181.1 ms | 17.2 ms | 95.7 ms | 135.7 ms |
| Three.js WebGL 2 (`index.html` prod) | 180.7 ms (177.7–186.2) | — | — | — | — |

Observations:
- Both direct backends reach first frame ready in **~33–36 ms** median,
  roughly **4.7× faster** than Three.js WebGPU (~155 ms) and **5.1×
  faster** than Three.js WebGL 2 (~184 ms).
- Most of the startup gap is Three.js bundle parse/init, procedural 2D
  texture and sky setup inside setup pre-submit (~17 ms vs. ~4.7 ms for
  Kern setup alone), and first-frame shader/pipeline compilation,
  environment prefiltering, and shadow map rendering inside setup submit
  (~61 ms WebGPU / ~96 ms WebGL 2 vs. ~1.1–1.3 ms for the direct
  backends).
- On the direct pages, `Setup RAF CPU` (~11–14 ms) is larger than
  `Setup pre-submit + Setup submit` (~5.8–5.9 ms) because frame 0 also
  resizes the canvas backing store from default `300 × 150` to
  `1440 × 900`.

## Steady-state frame intervals and CPU submission

Two flights ran on identical fixed simulation time (`delta = 1/60` s per
RAF callback): 120 warmup frames followed by 600 measured frames
(`ticks 121..720`), with no prototype wrappers active during timing.

- **Boundary note:** On Three.js Orbital (`index-test.html`),
  `Pre-submit` (`orbitalMeasure.cpu`) covers `session.step` +
  `view.apply` + `commit`, `Submit` (`orbitalMeasure.submit`) covers
  `renderer.render(scene, camera)`, and `Post-submit` covers DOM updates,
  the 2D HUD `plot()` canvas, and Kern `ORBP` projection. On the direct
  diagnostic, `Pre-submit` covers `session.step` + `commit`, `Submit`
  covers `renderer.render(session.registry)` (which includes registry
  traversal `collectDraws`/`collectLights`, Kern `ORBM` `viewProjection`,
  and API draw/submit), and `Post-submit` covers updating `#stats`.
  `Pre + Submit` and full `RAF callback` are reported alongside `Submit`
  so the traversal boundary is transparent.
- **Timer quantization note:** Because `file://` is not cross-origin
  isolated, `performance.now()` steps in `0.1 ms` increments. Medians
  below `0.2 ms` therefore quantize heavily; 600-frame means are shown
  alongside `p50 / p95` to preserve sub-`0.1 ms` averages.

### Mission 0: Final approach (Auto dock, Chase camera)

Active guidance and thruster exhaust scaling (`pilot = 1`, `camera = 0`,
`speed = 1`), `ticks 121..720`.

| Renderer | RAF interval p50 / p95 / max (ms) | Pre-submit p50 / p95 / mean (ms) | Submit p50 / p95 / mean (ms) | Pre + Submit p50 / p95 / mean (ms) | Post-submit mean (ms) | Full RAF callback p50 / p95 / mean (ms) |
|---|---:|---:|---:|---:|---:|---:|
| Direct WebGL 2 | 16.7 / 16.7 / 16.8 | 0.1 / 0.2 / 0.076 | 0.1 / 0.2 / 0.114 | 0.2 / 0.3 / 0.190 | 0.042 | 0.2 / 0.3 / 0.232 |
| Direct WebGPU | 16.7 / 16.7 / 16.8 | 0.1 / 0.2 / 0.080 | 0.1 / 0.2 / 0.129 | 0.2 / 0.3 / 0.209 | 0.043 | 0.3 / 0.3 / 0.253 |
| Three.js WebGL 2 | 16.7 / 16.7 / 16.8 | 0.1 / 0.2 / 0.116 | 0.7 / 0.8 / 0.664 | 0.8 / 0.9 / 0.781 | 0.309 | 1.1 / 1.3 / 1.089 |
| Three.js WebGPU | 16.7 / 16.7 / 16.8 | 0.1 / 0.2 / 0.110 | 0.6 / 0.7 / 0.601 | 0.7 / 0.8 / 0.711 | 0.302 | 1.0 / 1.2 / 1.013 |

Quantized-zero sample shares on Mission 0: `preSubmit` hit `0.0 ms` on
34.0% (Direct WebGL 2), 26.5% (Direct WebGPU), 10.7% (Three.js WebGL 2),
and 11.7% (Three.js WebGPU) of frames; `submit` hit `0.0 ms` on 11.5%
(Direct WebGL 2) and 6.0% (Direct WebGPU) of frames, and 0% on both
Three.js backends.

### Mission 3: Free drift at 1× (Trajectory camera)

Unpowered Hill ellipse coast (`pilot = 0`, `camera = 2`, `speed = 1`),
running the 2,304-substep full-orbit coast forecast in Kern on every
frame, `ticks 121..720`.

| Renderer | RAF interval p50 / p95 / max (ms) | Pre-submit p50 / p95 / mean (ms) | Submit p50 / p95 / mean (ms) | Pre + Submit p50 / p95 / mean (ms) | Post-submit mean (ms) | Full RAF callback p50 / p95 / mean (ms) |
|---|---:|---:|---:|---:|---:|---:|
| Direct WebGL 2 | 16.7 / 16.7 / 16.8 | 0.1 / 0.2 / 0.099 | 0.1 / 0.2 / 0.120 | 0.2 / 0.3 / 0.219 | 0.045 | 0.3 / 0.4 / 0.264 |
| Direct WebGPU | 16.7 / 16.7 / 16.8 | 0.1 / 0.2 / 0.099 | 0.1 / 0.2 / 0.133 | 0.2 / 0.3 / 0.232 | 0.044 | 0.3 / 0.4 / 0.276 |
| Three.js WebGL 2 | 16.7 / 16.7 / 16.8 | 0.1 / 0.2 / 0.131 | 0.6 / 0.7 / 0.592 | 0.7 / 0.8 / 0.723 | 0.230 | 1.0 / 1.1 / 0.953 |
| Three.js WebGPU | 16.7 / 16.7 / 16.8 | 0.1 / 0.2 / 0.130 | 0.6 / 0.7 / 0.594 | 0.7 / 0.8 / 0.724 | 0.224 | 0.9 / 1.1 / 0.948 |

Observations:
- **Steady frame intervals are identical across all four renderers**
  (`16.7 ms` median, `16.666 ms` mean, `16.8 ms` max): every path stays
  well under the 16.67 ms 60 Hz display budget on M4 Pro, so RAF pacing
  is VSync-bound and does not show an FPS difference.
- **CPU submission (`Submit` mean)** is roughly **4.5–5.8× lower** on
  the direct backends (`0.11–0.13 ms`) than on Three.js Orbital
  (`0.59–0.66 ms`). Combining `Pre + Submit` gives `0.19–0.23 ms`
  (Direct) vs. `0.71–0.78 ms` (Three.js), about **3.1–4.1× lower**.
- **Full main-thread RAF callback CPU** is `0.23–0.28 ms` (Direct) vs.
  `0.95–1.09 ms` (Three.js), about **3.5–4.7× lower**, with Three.js
  spending `0.22–0.31 ms` per frame in `Post-submit` (DOM telemetry,
  2D HUD `plot()`, Kern `ORBP` projection, and sky scroll uniform).
- Between the two direct backends, Direct WebGL 2 and Direct WebGPU are
  within ~0.01–0.02 ms of each other on CPU submission (`0.114–0.120 ms`
  vs. `0.129–0.133 ms`), well inside the `0.1 ms` timer step.
- On Mission 3 (`freedrift`), mean `Pre-submit` increases by ~`0.02 ms`
  across all four renderers, matching the ~`15 µs` full-orbit coast
  forecast work in `flight.kern`.

## Telemetry validation and API/transfer audit

### Telemetry and protocol parity

An independent Node `openScene` session (with the same `orbital.wasm`
and `openProjector` extension) replayed both missions at `delta = 1/60`
s. All four Chrome renderers matched the Node reference bit-for-bit on
every checked assertion:

- **Protocol payload:** `229,824` bytes at setup, `844` bytes on every
  steady frame (both missions, all four renderers).
- **Wasm linear memory:** `8,585,216` bytes (131 × 64 KiB pages; 2
  `memory.grow` calls at startup, `0` during steady flight) on all four
  renderers and the Node reference.
- **Tick stepping:** exactly 720 sequential ticks (`1..720`, `+1` per
  frame, no skipped or doubled ticks) on all eight runs.
- **Full ORB1 telemetry snapshots (`deepEqual` at ticks `1`, `121`,
  `420`, `720`):**
  - Mission 0 (`autodock`) at tick `720`: `mission = 0`, `status = 0`,
    `pilot = 1`, `speed = 1`, `camera = 0`, `z = 14.897 m`,
    `reserve = 9.284 m/s`.
  - Mission 3 (`freedrift`) at tick `720`: `mission = 3`, `status = 0`,
    `pilot = 0`, `speed = 1`, `camera = 2`, `z = 219.991 m`,
    `reserve = 30.000 m/s`.
- **Offline integrity:** zero `pageerror`s, zero `console.error`s, zero
  non-`file:`/`data:`/`blob:` network requests.

### Separate un-timed API and transfer audit

A separate replay on Mission 0 (20 warmup + 60 steady frames) wrapped
WebGL 2, WebGPU, canvas, and `WebAssembly.Memory.prototype.grow` calls
so prototype instrumentation never perturbed the timing runs above.

| Metric | Direct WebGL 2 | Direct WebGPU | Three.js WebGL 2 | Three.js WebGPU |
|---|---:|---:|---:|---:|
| Active 3D context (GPU) | `webgl2` (ANGLE Metal M4 Pro) | `webgpu` (`apple metal-3`) | `webgl2` (ANGLE Metal M4 Pro) | `webgpu` (`apple metal-3`) |
| Setup vertex/index uploads (bytes) | 57 (226,640) | 57 (226,640) | 64 (252,324) | 64 (252,324) |
| Steady vertex/index uploads / frame | **0 (0 B)** | **0 (0 B)** | **0 (0 B)** | **0 (0 B)** |
| Steady draws / frame | 50 | 50 | 108 | 108 |
| Steady instances / frame | 1,254 | 1,254 | 2,308 | 2,308 |
| Steady triangles / frame | 141,816 | 141,816 | 220,769 | 220,769 |
| Steady uniform buffer writes / frame (bytes) | 0 (0 B)* | 1 (13,056 B) | 49 (3,076 B) | 49 (3,076 B) |
| Steady `queue.submit` / frame | — | 1 | — | 3 |
| Setup programs / render pipelines | 1 | 1 | 11 | 15 |
| Setup textures created (Three.js tracked MB) | 0 | 2 | 14 (48.91 MB) | 16 (48.91 MB) |
| Steady Wasm `memory.grow` | 0 | 0 | 0 | 0 |

\* Direct WebGL 2 updates default-block uniforms via `gl.uniform*` calls
rather than a uniform buffer object; `uniformWrites` counts `UNIFORM_BUFFER`
uploads only.

The audit explains the CPU submission gap directly: even before shader
complexity, Three.js Orbital submits **2.16× as many draws** (108 vs.
50), **1.84× as many instances** (2,308 vs. 1,254), and **1.56× as many
triangles** (220,769 vs. 141,816) every frame because of the 2048 × 2048
shadow pass, sky background, and additive glow sprites, alongside 49
uniform buffer writes and 3 WebGPU queue submissions per frame (vs. 1
packed uniform write and 1 submission in Direct WebGPU) and 48.91 MB of
tracked texture memory.

## Limitations

1. **Not an equal-visuals comparison.** The direct diagnostic omits
   shadows, PBR shading, procedural textures and bump maps, environment
   reflections, the ray-marched TSL sky, transparent additive thruster
   plumes and glow sprites, the 2D HUD overlay (`ORBP` coast forecast
   and docking scope), touch controls, raycast picking, and GLTF model
   assets. Adding feature parity to a custom renderer would increase
   its bundle size, startup shader compilation, draw count, and CPU/GPU
   cost; these results do not establish how much overhead Three.js adds
   at identical visual fidelity.
2. **CPU submission is not GPU execution or display latency.** Timers
   around `renderer.render` measure main-thread JavaScript/API
   submission only. Neither `renderer.render` returning nor the next
   `requestAnimationFrame` callback measures GPU completion time,
   shader execution cost, or presentation latency.
3. **VSync-capped steady frame intervals.** All four renderers sit well
   below 16.67 ms per frame on Apple M4 Pro, so steady RAF intervals
   reflect the 60 Hz compositor cadence rather than renderer throughput
   headroom.
4. **Offline `file://` timer coarsening.** Without an HTTP server
   serving COOP/COEP headers, Chrome sets `crossOriginIsolated = false`
   and coarsens `performance.now()` to `0.1 ms` buckets. Individual
   sub-`0.1 ms` CPU phases quantize to `0.0` or `0.1 ms` (up to 34%
   zeros on Direct `preSubmit`), so only multi-hundred-frame means
   resolve sub-`0.1 ms` differences.
5. **Shared GPU process cache across startup trials.** Each startup
   trial uses a fresh Playwright `BrowserContext` (cold DOM, JS, Wasm,
   and WebGL/WebGPU objects), but Chrome's GPU process and OS metal
   shader caches persist within the browser process. First-ever launch
   on a cold user-data directory can be slower.
6. **Measurement boundary differences.** Direct's `Submit` timer
   includes registry traversal (`collectDraws`, `collectLights`) and
   Kern `ORBM` `viewProjection`, whereas Three.js applies registry
   records in `Pre-submit` (`view.apply`) and updates scene matrices
   during `Submit`. Comparing `Pre + Submit` and full `RAF callback`
   partially normalizes this, though Three.js's full RAF callback still
   includes the 2D HUD and `ORBP` projection.
7. **Fixed simulation step and desktop-only scope.** Driving `delta =
   1/60` s per frame (via `window.orbitalMeasure.fixedDelta` on
   `index-test.html` and a non-invasive `session.step` wrapper on
   `diagnostic/index.html`) guarantees identical mission state across
   all four renderers, unlike live interactive wall-clock stepping.
   Only desktop macOS Chrome on Apple M4 Pro was tested; Safari,
   Firefox, Linux, Windows, and mobile/iOS remain unmeasured here.
