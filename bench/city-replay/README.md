# City Replay Rendering Benchmark

Repeatable local Playwright rendering benchmark comparing paired runs on the
actual **Des Moines** (`dist/des-moines/index.html`) and **Metropolis**
(`dist/web-graphics/metropolis/index-test.html`) web graphics pages over
recorded, deterministic camera paths:

- `--compare cull` (default): `?cull=0` vs `?cull=1` (explicitly passes `&lod=0`
  on Des Moines to keep culling isolated from distant tree LOD).
- `--compare lod`: Des Moines `?cull=1&lod=0` vs `?cull=1&lod=1`.
- `--compare gpu`: Metropolis `?cull=0` vs `?cull=gpu` on WebGPU.

Unlike the synthetic CPU-only benchmark in [bench/frustum](../frustum/README.md),
this harness drives the full Three.js WebGPU / WebGL 2 renderers, node
materials, planar river reflections, shadows, post-processing (Des Moines AO +
bloom), and Wasm scene sessions in a real browser.

## Initial measurements

On an Apple M4 Pro in Chromium 159, each scene ran three paired rounds at
1280 × 720 with 12 warmup frames and 36 measured frames per run. The ratios
are geometric means of baseline median time divided by culled median time
within each pair. Values above 1 favor culling. These short runs overlapped
other local development work and measure serialized frames.

| Scene | Backend | Mean triangles off → on | Mean draws off → on | Paired ratio |
| --- | --- | ---: | ---: | ---: |
| Des Moines | WebGPU | 12.01M → 6.23M | 546 → 362 | 1.31× |
| Des Moines | WebGL 2 | 11.95M → 6.23M | 546 → 362 | 1.28× |
| Metropolis | WebGPU | 4.51M → 3.93M | 322 → 344 | 0.95× |
| Metropolis | WebGL 2 | 4.51M → 3.93M | 322 → 344 | 0.98× |

Des Moines enables tree culling by default. Metropolis keeps it opt-in with
`?cull=1` because smaller planting batches added draws and showed no consistent
timing benefit. Use `--rounds 3 --frames 36` to repeat these settings.

## Adaptive detail and indirect draws

On the same M4 Pro and Chromium 159, the default 120-frame replay ran
three paired rounds per backend at 1280 × 720 with 12 warmup frames.
Des Moines kept culling enabled on both sides. Metropolis compared the
original batches with GPU compaction. The paired ratio uses each round's
median before averaging geometrically, so it can differ from the ratio
of the two reported medians.

| Feature | Backend | CPU p50 off → on (ms) | Serialized p50 off → on (ms) | Paired ratio |
| --- | --- | ---: | ---: | ---: |
| Des Moines forest LOD | WebGPU | 2.88 → 3.12 | 16.60 → 14.36 | 1.183× |
| Des Moines forest LOD | WebGL 2 | 2.57 → 2.94 | 15.15 → 13.67 | 1.026× |
| Metropolis planting compaction | WebGPU | 2.10 → 2.29 | 12.60 → 11.40 | 1.079× |

Forest LOD reduced mean submitted triangles from 6.36M to 4.80M at 366
draws on both backends. Metropolis issued nine compute dispatches per
pass at the median. Both features added CPU work. Earlier 36-frame runs
overlapping other tests showed WebGPU ratios below 1 for both features.
The camera samples and machine load differed, so keep both opt-in until
longer runs on more devices establish a consistent benefit.

## Prerequisites

Build both scenes locally from the repository root:

```sh
npm --prefix examples/web-graphics ci
npm --prefix examples/web-graphics run des-moines
npm --prefix examples/web-graphics run metropolis
```

## Run

Full paired benchmark (3 interleaved rounds, 120 measured frames + 12 warmup
frames per run, `1280×720` @ DPR 1, WebGPU and WebGL 2):

```sh
node examples/web-graphics/test/city-bench.mjs
```

Quick smoke run (1 paired round, 30 measured frames + 6 warmup frames):

```sh
node examples/web-graphics/test/city-bench.mjs --quick --renderers auto,webgpu,webgl2
```

Des Moines LOD comparison (`cull=1&lod=0` vs `cull=1&lod=1`):

```sh
node examples/web-graphics/test/city-bench.mjs --compare lod
```

Metropolis GPU indirect culling comparison (`cull=0` vs `cull=gpu` on WebGPU):

```sh
node examples/web-graphics/test/city-bench.mjs --compare gpu
```

Save structured JSON (including artifact SHA-256 digests, path fingerprints,
per-round paired ratios, per-segment breakdowns, and culling stats):

```sh
node examples/web-graphics/test/city-bench.mjs --out /tmp/city-bench.json
```

Run the harness self-tests (unit tests plus live Playwright smoke test against
built local pages):

```sh
CITY_BENCH_BROWSER=1 node --test examples/web-graphics/test/city-bench.test.mjs
node tests/web-graphics/city-cull.browser.mjs auto webgpu webgl2
node tests/web-graphics/forest-lod.browser.mjs auto webgpu webgl2
node tests/web-graphics/city-cull.browser.mjs --gpu auto webgpu webgl2
node examples/web-graphics/metropolis/compaction.browser.mjs
```

The forest test checks image differences, triangle counts, seeks and cuts.
The GPU tests inspect indirect draws and verify the original plant order in
the main view and reflection. Run these checks separately from the timed
replays because readback stalls the GPU.

### CLI options

| Option | Default | Purpose |
| --- | --- | --- |
| `--compare` | `cull` | Comparison mode: `cull` (`cull=0` vs `cull=1`, with explicit `lod=0` on Des Moines), `lod` (Des Moines `cull=1&lod=0` vs `cull=1&lod=1`), or `gpu` (Metropolis `cull=0` vs `cull=gpu` on `webgpu`). |
| `--scenes` | `des-moines,metropolis` (`des-moines` for `lod`; `metropolis` for `gpu`) | Comma-separated subset of scenes valid for `--compare`. |
| `--renderers` | `webgpu,webgl2` (`webgpu` for `gpu`) | Comma-separated renderer modes (`auto`, `webgpu`, `webgl2`; `gpu` requires WebGPU). Always reports both requested mode and actual resolved backend. |
| `--rounds` | `3` (`1` with `--quick`) | Paired rounds per `(scene, renderer)`. Even rounds run baseline → variant; odd rounds run variant → baseline. |
| `--frames` | `120` (`30` with `--quick`) | Measured frames per run along the recorded path. |
| `--warmup` | `12` (`6` with `--quick`) | Warmup frames spanning every camera segment before timing begins. |
| `--viewport` | `1280x720` | Fixed CSS viewport at `deviceScaleFactor: 1`. |
| `--sync` | `gpu` | `gpu` waits for actual GPU draw completion after each frame; `raf` measures un-stalled RAF submission + intervals with a single drain at warmup/end. |
| `--out` | *(none)* | Write the full JSON report to this path. |
| `--json` | `false` | Print raw JSON to stdout instead of the Markdown summary table. |
| `--allow-missing-cull` | `false` | Allow running against a build that does not yet expose `?cull` confirmation hooks (strict by default). |

## Recorded camera paths

Paths live in [city-bench-paths.mjs](../../examples/web-graphics/test/city-bench-paths.mjs)
and are fingerprinted with a SHA-256 `pathDigest` in every report.

### Des Moines (`Freefall`, `?capture&clean`)

Drives `window.shoot(t, true)` across five fixed timestamp segments covering all
major culling regimes:

1. `skyline-approach` (`t = 1.0–7.0 s`): high rooftops approach over downtown.
2. `grand-avenue` (`t = 13.5–20.0 s`): low street-level corridor (strong frustum
   culling of off-axis city trees and sectors).
3. `tower-climb` (`t = 21.0–29.0 s`): ascending bank around 801 Grand.
4. `river-corridor` (`t = 35.5–46.0 s`): low river skim across the dam and
   bridges, exercising both the main camera and the planar river mirror.
5. `capitol-finale` (`t = 51.0–59.0 s`): East Village and Iowa State Capitol.

### Metropolis (`?paused=1`)

Drives `window.metro.host.focus(eye, target)` along four smoothstep-interpolated
camera segments (all verified strictly inside `OrbitControls` limits so no pose
is clamped), stepping the deterministic traffic simulation (`host.command(7, 0)`)
on every second measured frame:

1. `overview-sweep`: wide high-altitude sweep across the full 1.8 km river city.
2. `central-bridge-low`: low waterfront and west-bank tower corridor (tight
   frustum, narrowed shadow cascade, grass visible).
3. `east-park-canopy`: low sweep through the east-bank park trees (`h < 92 m`).
4. `river-corridor`: north-to-south river pass from North Bridge past Central to
   South Bridge, exercising planar reflections and moving vehicles.

## Measurement method and verification

- **Offline loopback server with high-resolution clock**: Both self-contained
  HTML bundles are served from `127.0.0.1` with `Cross-Origin-Opener-Policy:
  same-origin` and `Cross-Origin-Embedder-Policy: require-corp` so
  `crossOriginIsolated` is true (`performance.now()` microsecond resolution).
  Any non-loopback network request is aborted.
- **Fresh browser context per run**: Every `cull=0` and `cull=1` run starts in a
  fresh Playwright context so GPU pipeline caches and memory state do not bleed
  across modes.
- **Warmup across all segments**: Warmup visits every landmark/segment before
  measuring frame 0, keeping first-visit shader and pipeline compilation out of
  steady-state frame timings.
- **Waiting for the corresponding draw**:
  - Des Moines awaits a fresh `requestAnimationFrame` before each
    `window.shoot(t, true)` (so Three.js's `RenderPipeline`, reflector, AO and
    bloom update every frame) and verifies draw calls increased.
  - Metropolis hooks `window.metro.timings.push` (invoked synchronously right
    after `renderer.render(scene, camera)`), waits for that exact frame's commit,
    and asserts `frameCount === prev + 1`, exact tick progression, non-zero draw
    calls, and zero `OrbitControls` clamping.
- **Actual GPU completion (`--sync=gpu`, default)**:
  - **WebGPU**: awaits `device.queue.onSubmittedWorkDone()`.
  - **WebGL 2**: calls `gl.finish()` plus a 1×1 `gl.readPixels` on the default
    read framebuffer (restoring `READ_FRAMEBUFFER_BINDING`). On macOS Chromium
    ANGLE Metal, `gl.finish()` alone can return in `< 0.02 ms` without draining
    the GPU queue; the 1×1 readback forces real draw completion while pure CPU
    submission (`frameCpuMs` / `shootMs`) is recorded beforehand.
- **Strict verification**:
  - Confirms actual backend (`webgpu` or `webgl2`) agrees across page header,
    runtime API (`desMoinesBench.backend` / `metro.host.stats.backend`) and
    requested mode, and logs the GPU adapter string.
  - Confirms `cityStats().cull` (Des Moines) and `metro.cull` (Metropolis) match
    the requested `?cull` mode.
  - Confirms boolean `window.cityStats().lod` matches `?lod=0|1` in `--compare
    lod` (and verifies `lod === false` in `--compare cull` when exposed).
  - Confirms `window.metro.cullStats().mode === 'gpu'` on `webgpu` and rejects
    any fallback (`mode !== 'gpu'`, fallback flags, or non-zero fallback counts)
    for timed `--compare gpu` runs. Timed paths never call `cullRead`.
  - Verifies frame-by-frame camera pose identity (`maxEyeDiff`, `maxFovDiff`)
    between paired runs, and verifies identical final Metropolis traffic digests
    (`tick`, `cars`, `digestLo`, `digestHi`).

## Page hook contract

- **Des Moines** (`dist/des-moines/index.html`, opened with `?capture&clean&renderer=...&cull=0|1&lod=0|1`):
  - `window.shoot(t, true)` — combined `step(0, [t, 0])` + `draw()`.
  - `window.desMoinesBench` — `{ renderer, view, backend }`.
  - `window.cityStats()` — `{ cull, lod?, backend, trees?, render: { calls, drawCalls, triangles }, view?: { queries, count, groups, objects, ms, fallbacks }, mirror?: { ... } }`.
- **Metropolis** (`dist/web-graphics/metropolis/index-test.html`, opened with `?paused=1&renderer=...&cull=0|1|gpu`):
  - `window.metro` — `{ host, timings, measure, reset, cull, cullStats }`.
  - `window.metro.cullStats()` — `{ enabled, mode?, buildMs?, fallbacks?, main: { instances, visible, submitted, dispatches?, draws, baselineDraws, triangles, baselineTriangles, groups, objects, queryMs } | null, reflection: { ... } | null }`.

## Caveats

- `frameCpuMs` (`shootMs` on Des Moines, `cpu + submit` on Metropolis) measures
  CPU step/apply/submission work only, including `std/cull` traversal.
- Three.js r188 omits both `drawCalls` and `triangles` for GPU indirect draws in
  `renderer.info.render`. For `--compare gpu` (`mode === 'gpu'`), the harness
  marks both unavailable (`null` / `n/a (indirect)`), omits paired ratios for
  them, and reports compute `dispatches` from `metro.cullStats()` without
  calling `cullRead` during timed runs.
- `totalMs` under `--sync=gpu` includes waiting for the GPU to finish the frame
  and is not floored to display VSync; however, per-frame GPU draining prevents
  CPU/GPU overlap across consecutive frames and reflects serialized frame cost.
  Use `--sync=raf` to observe un-stalled RAF submission and frame intervals.
- Run on a quiet local host without other heavy GPU workloads for repeatable
  comparisons.
