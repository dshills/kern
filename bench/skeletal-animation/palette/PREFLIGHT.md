# PAL1 vs v1 `directFrame` preflight and shadow-fitting benchmark

Opt-in Node benchmark extending the CPU transport measurements in
[README.md](README.md) (`25dad7dd`) with direct-renderer CPU preflight
(`directFrame`) and directional shadow fitting (`shadow: true`) for both
**v1** and **PAL1**.

Run from the repository root with Node 22+, `wasm-ld`, and `kern` on
`PATH` (or `KERN` set to its absolute path):

```sh
node bench/skeletal-animation/palette/preflight.mjs
node bench/skeletal-animation/palette/preflight.mjs --full > /tmp/preflight-shadow.json
node bench/skeletal-animation/palette/preflight.mjs --full --no-shadow > /tmp/preflight-noshadow.json
node bench/skeletal-animation/palette/preflight.mjs --backend=webgl2
```

Default smoke mode runs 2 cold warmup + 5 cold timed setups and 3 steady
warmup + 8 steady timed updates for 1 pair per actor count (`1`, `4`).
`--full` runs 5 alternating pairs per actor count (`v1` first in odd
pairs, `pal1` first in even pairs), each with a fresh
`WebAssembly.Instance`, 10 cold warmup + 50 cold timed setups (each on a
fresh `SceneRegistry`), and 120 steady warmup + 1,000 steady timed
updates. JSON (including per-run results, parity checks, and aggregated
summaries) goes to stdout; progress goes to stderr.

## Workload, camera, and phase boundaries

The runner compiles and executes the unmodified [workload.kern](workload.kern),
[v1.kern](v1.kern), and [pal1.kern](pal1.kern) `wasm32` release modules
with the exact same pre-encoded 80-byte inputs (`1280 × 720`, fixed
`delta = 1/60` after setup, deterministic 240-tick triangle wave, no
wall-clock pose inputs). Both modes emit matching orbit cameras
(`eye = (0, 0, 5)`, `target = (0, 0, 0)`, `fov = 0.7853982`,
`near = 0.01`, `far = 1000`) and run `directFrame` at `1280 × 720`
(default `--backend=webgpu`, also verified for `webgl2`).

Because `v1.kern` and `pal1.kern` do not emit lights, when shadow fitting
is enabled (default) the runner commits one protocol-validated
directional light (`op = 8`, ID `99`, white intensity `2.0`, exact unit
direction `(-3/7, -6/7, -2/7)`) once per fresh `SceneRegistry` right
after setup commit and outside the timed spans. That light remains in the
registry across all steady updates with zero retained payload overhead.

Cold setup (`tick = 0`) and steady updates (`tick = 1..warm+frames`) are
measured separately:

- **Cold setup** creates a brand-new `SceneRegistry` for every trial so
  each trial supplies fresh keys to the shared `WeakMap` caches
  (`bindBoxes`, `posedBounds`, `shapeBox`).
  - `cpu` — Wasm `evaluate`, (`deform` for `v1`), and `submit`.
  - `registry` — `registry.stage(setupBytes).commit()`.
  - `transport` — `cpu + registry` (excluding the one-time sun commit).
  - `preflight` — `directFrame(registry, 1280, 720, backend, opts)`.
  - `total` — `transport + preflight`.
- **Steady updates** follow the fail-closed `palettePlayer` order
  (`directFrame` runs on `stage.candidate` before `stage.commit()`).
  - `cpu` — Wasm `evaluate`, (`deform` for `v1`), and `submit`.
  - `registry` — `registry.stage(updateBytes)` plus `stage.commit()`.
  - `transport` — `cpu + registry`.
  - `preflight` — `directFrame(stage.candidate, 1280, 720, backend, opts)`.
  - `total` — direct end-to-end wall-clock span from before `evaluate`
    through `stage.commit()`.

### What is NOT measured

This benchmark measures **CPU-side Kern evaluation, wire serialization,
JS `SceneRegistry` staging/commit, and `directFrame` preflight / shadow
fitting in Node only**. It makes **no GPU, renderer, or display claims**:

- No WebGPU or WebGL 2 buffer/texture uploads, shader compilation,
  GPU skinning, shadow depth-pass rendering, color-pass shading, or
  frame presentation is measured.
- No browser event loop, compositing, or display refresh headroom claim
  is made.

## Correctness checks

On every cold setup and steady update, the runner checks Wasm return
codes, exact setup/update wire byte counts, fixed Wasm linear memory,
exact `retainedBytes` and object counts, fresh PAL1 `palette.revision`
tokens, `frame.stats` (`draws = count`, `instances = count`,
`triangles = count × 39,402`), finite `viewProjection`, and shadow
presence/invalidation (`!sameContent(prev, cur)` on every steady pose
update). On initial PAL1 setup it also checks that calling `directFrame`
without `{profile: 'PAL1'}` throws.

At ticks `0`, `120` (peak bend, when reached), and `warm + frames`:

- **Drawing & camera parity:** verifies draw node/resource IDs, identity
  world and normal matrices, material fields, grid indices, identical
  camera records and lights, and bit-identical `viewProjection` matrices
  between `v1` and `pal1` for both `webgpu` and `webgl2` (including
  `checkPaletteViews` on the alternate backend).
- **Analytic pose & vertex parity:** checks `v1` deformed vertices and
  `pal1` palette rows plus reconstructed deformed vertices against
  independent forward kinematics (`1e-5`), and compares `v1` vs `pal1`
  deformed vertices directly (`1e-5`).
- **Posed bounds soundness & tightness (PAL1):** checks that every one
  of the `20,000 × count` reconstructed deformed vertices lies inside
  both `draw.modelBox` and `draw.worldBox`, verifies `worldBox` encloses
  `modelBox`, verifies `pal1`'s `sceneBox` encloses `v1`'s `sceneBox`,
  and records worst-case over-approximation slack.
- **Shadow coverage:** when shadows are enabled, transforms every
  deformed vertex of every actor by `frame.shadow.matrix` and checks
  `|lx| < 1`, `|ly| < 1`, and `0 < offset - scale * lz < 1`.

## Measured results

Apple M4 Pro, Darwin 27.2.0 arm64, Node v26.15.1, self-hosted Kern
v0.4.0-rc.2 (`b979351db2e1`), checkout `25dad7dd`, `--backend=webgpu`,
`1280 × 720`. Each cell is the median of 5 run medians / median of 5
nearest-rank p95s in milliseconds (`50` cold setups and `1,000` steady
updates per run).

### Shadow fitting enabled (`--full`, default `shadow: true`)

#### Cold setup (`tick = 0`, fresh `SceneRegistry`)

| Actors | Mode | CPU | Registry | Transport | Preflight | Total |
|---:|---|---:|---:|---:|---:|---:|
| 1 | v1 | 1.777 / 1.954 | 0.179 / 0.201 | 1.951 / 2.142 | 0.063 / 0.100 | 2.024 / 2.238 |
| 1 | pal1 | 1.403 / 1.665 | 1.006 / 1.141 | 2.474 / 2.770 | 3.737 / 4.029 | 6.089 / 7.013 |
| 4 | v1 | 7.097 / 7.842 | 0.694 / 1.333 | 7.768 / 8.652 | 0.264 / 0.331 | 8.036 / 8.918 |
| 4 | pal1 | 1.489 / 1.721 | 1.017 / 1.138 | 2.536 / 2.838 | 3.789 / 4.214 | 6.407 / 6.875 |

#### Steady updates (`tick = 1..1120`, 120 warmup + 1,000 timed)

| Actors | Mode | CPU | Registry | Transport | Preflight | Total |
|---:|---|---:|---:|---:|---:|---:|
| 1 | v1 | 1.735 / 1.972 | 0.171 / 0.218 | 1.902 / 2.198 | 0.057 / 0.092 | 1.961 / 2.261 |
| 1 | pal1 | 0.020 / 0.025 | 0.004 / 0.006 | 0.025 / 0.030 | 0.026 / 0.032 | 0.051 / 0.060 |
| 4 | v1 | 7.009 / 7.830 | 0.708 / 1.108 | 7.733 / 8.652 | 0.255 / 0.324 | 8.000 / 8.936 |
| 4 | pal1 | 0.081 / 0.090 | 0.015 / 0.019 | 0.098 / 0.108 | 0.086 / 0.099 | 0.183 / 0.208 |

### Shadow fitting disabled (`--full --no-shadow`)

#### Cold setup (`tick = 0`, fresh `SceneRegistry`)

| Actors | Mode | CPU | Registry | Transport | Preflight | Total |
|---:|---|---:|---:|---:|---:|---:|
| 1 | v1 | 1.758 / 2.021 | 0.145 / 0.261 | 1.935 / 2.162 | 0.004 / 0.016 | 1.938 / 2.182 |
| 1 | pal1 | 1.403 / 1.589 | 1.006 / 1.164 | 2.384 / 2.707 | 3.951 / 4.651 | 6.331 / 7.253 |
| 4 | v1 | 7.231 / 7.873 | 0.561 / 1.021 | 7.837 / 8.531 | 0.012 / 0.023 | 7.847 / 8.538 |
| 4 | pal1 | 1.482 / 1.825 | 1.061 / 1.404 | 2.570 / 2.978 | 4.151 / 5.999 | 6.753 / 8.738 |

#### Steady updates (`tick = 1..1120`, 120 warmup + 1,000 timed)

| Actors | Mode | CPU | Registry | Transport | Preflight | Total |
|---:|---|---:|---:|---:|---:|---:|
| 1 | v1 | 1.707 / 1.995 | 0.137 / 0.165 | 1.846 / 2.167 | 0.002 / 0.008 | 1.848 / 2.170 |
| 1 | pal1 | 0.021 / 0.023 | 0.005 / 0.008 | 0.026 / 0.032 | 0.023 / 0.027 | 0.050 / 0.060 |
| 4 | v1 | 7.372 / 9.034 | 0.628 / 1.023 | 8.040 / 9.819 | 0.013 / 0.026 | 8.065 / 9.843 |
| 4 | pal1 | 0.091 / 0.107 | 0.018 / 0.028 | 0.109 / 0.138 | 0.089 / 0.139 | 0.199 / 0.334 |

## Observations and correctness summary

- **Cold setup cost is dominated by `bindBoxes` for PAL1:** on first
  sight of a `skin` record, `bindBoxes` scans all `20,000 × 4` influence
  entries (`~3.7–4.2 ms` median). Because the bind mesh and skin are
  shared across actors, PAL1 cold setup stays flat from 1 to 4 actors
  (`6.089` vs `6.407 ms` shadowed), whereas `v1` scales linearly
  (`2.024` vs `8.036 ms`). Thus `pal1` is slower on cold setup for 1
  actor (`3.01×`) and faster on cold setup for 4 actors (`1.25×`).
- **Steady preflight flips in PAL1's favor when shadows are enabled:**
  because `v1` replaces every actor's `op = 2` geometry each tick,
  `shadow.mjs`'s `shapeBox` cache misses every tick and rescans
  `20,000 × count` vertices (`0.057 ms` for 1 actor, `0.255 ms` for 4
  actors). PAL1 reuses cached `bindBoxes` and transforms only `64 × count`
  joint boxes, reusing the resulting `posedBounds` inside `sceneBox`
  (`0.026 ms` for 1 actor, `0.086 ms` for 4 actors — `2.2×–3.0×` faster
  than `v1` preflight alone).
- **Steady end-to-end CPU cost:** `directFrame` preflight accounts for
  roughly half of PAL1's steady CPU cost (`0.026` of `0.051 ms` at 1
  actor; `0.086` of `0.183 ms` at 4 actors). Including full transport
  and shadowed preflight, PAL1 steady updates remain `38.5×` faster
  median (`37.7×` p95) at 1 actor and `43.7×` faster median (`43.0×` p95)
  at 4 actors.
- **Correctness (full shadowed & unshadowed runs):** max analytic FK
  error `1.28e-7` position, `4.66e-8` normal, `4.85e-8` palette matrix;
  max direct `v1` vs `pal1` vertex parity diff `1.19e-7` position,
  `5.96e-8` normal. Zero posed-bound containment failures across all
  checked ticks (`0`, `120`, `1120`); max `posedBounds` over-approximation
  slack `0.00409` world units. Shadow coverage held on every vertex
  (`maxLightXY = 0.922 < 1`, `lightDepth ∈ [0.00544, 0.99456]`), with
  max `v1` vs `pal1` shadow matrix diff `0.00195` and depth diff
  `0.000647`. Smoke verification also passed with `--backend=webgl2`.

The host was not isolated, so repeat before estimating tight headroom.
GPU skinning, buffer uploads, shadow/color render passes, and display
presentation must be measured separately.
