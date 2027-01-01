# PAL1 vs v1 skeletal CPU transport benchmark

Paired `wasm32` CPU transport benchmark comparing scene protocol **v1**
(per-frame CPU vertex deformation and complete indexed geometry
replacement) against **PAL1** (shared immutable bind geometry and skin,
with per-frame 64-joint rigid palette updates).

Run from the repository root with Node 22+, `wasm-ld` and `kern` on
`PATH` (or set `KERN` to its absolute path). The runner sets `KERN_ROOT`
to this checkout, which must include `std/skin.kern` and PAL1 support in
`std/scene.kern`.

```sh
node bench/skeletal-animation/palette/bench.mjs
node bench/skeletal-animation/palette/bench.mjs --full > /tmp/palette-results.json
node bench/skeletal-animation/palette/summarize.mjs /tmp/palette-results.json
node bench/skeletal-animation/palette/bench.mjs --soak > /tmp/palette-soak.json
```

Default smoke mode runs 3 warmup steps and 8 timed steps for 1 pair per
actor count. `--full` runs 5 alternating pairs per actor count (`v1`
first in odd pairs, `pal1` first in even pairs), each starting a fresh
`WebAssembly.Instance` and `SceneRegistry` with setup, 120 warmup steps
and 1,000 timed steps. `--soak` runs 10,000 consecutive updates per mode
and actor count without reporting timings. JSON goes to stdout and
progress to stderr.

## Workload and phase boundaries

Both modes compile separate `wasm32` release modules from the same
shared [workload.kern](workload.kern) rig, mesh and pose evaluator
([v1.kern](v1.kern) and [pal1.kern](pal1.kern)):

- **Mesh & rig:** 200 × 100 grid (20,000 vertices, 118,206 indices,
  39,402 triangles) bound to a 64-joint spine along +X with four nonzero
  weights per vertex in canonical PAL1 packed order (`0.375, 0.375,
  0.125, 0.125`).
- **Poses & input:** 1 actor, then 4 independent actors offset by 29
  ticks on a deterministic 240-tick triangle wave. Both modes receive
  identical pre-encoded 80-byte v1 inputs (`1280 × 720`, fixed eye
  `(0, 0, 5)`, `delta = 1/60` after setup). No wall-clock time enters
  the poses.
- **Writers & registries:** `v1` calls real `scene.step` and
  `new SceneRegistry()`. `pal1` calls real `scene.step_pal1` and
  `new SceneRegistry({profile: 'PAL1'})`.

Timed phases (milliseconds via Node `performance.now()`, including Wasm
host crossings):

- **evaluate** — `pose.blend_into`, `skeleton.globals_into`, and
  `skin.palette_into` for all actors.
- **deform** — `v1` only: checked `skin.deform_into` across all actors
  (`pal1` performs no CPU vertex deformation and skips this call).
- **submit** — `scene.step` (`v1`: full indexed geometry replacements)
  or `scene.step_pal1` (`pal1`: op 21 palette updates).
- **cpu** — wall-clock span from before `evaluate` through `submit`.
- **registry** — `registry.stage(bytes).commit()` in the shared JS
  `SceneRegistry` (copy, wire validation, immutable record staging and
  commit).
- **step** — wall-clock span from before `evaluate` through
  `registry.commit()`.

The reported timings exclude input generation, Wasm
instantiation, setup (`tick = 0`), per-step byte/memory/registry
assertions, and endpoint correctness verification.

### What is NOT measured

This benchmark measures **CPU-side Kern evaluation, wire serialization,
and JS `SceneRegistry` staging/commit only**. It makes **no GPU,
renderer, or display claims**:

- No GPU skinning compute/vertex shader time, buffer upload bandwidth,
  draw submission, shadow pass, or frame presentation is measured.
- No direct-renderer PAL1 preflight (`paletteDraws`, `posedBounds`,
  `checkPaletteViews`), shadow fitting, or CPU picking is included.
- No browser event loop, display refresh cadence, or 16.7 ms
  displayed-frame claim is made.

## Correctness and parity checks

On every step (setup, warmup, timed, and soak), the runner asserts exact
returned byte counts (`setupBytes` at tick 0, `updateBytes` at every
`tick > 0`), fixed Wasm linear memory, exact `registry.retainedBytes`,
live object counts and references, and fresh PAL1 palette revision
tokens on every update.

At setup (`tick = 0`), the final tick (`tick = warm + frames`), and
every 1,000 updates in `--soak`:

- `v1` checks all 20,000 deformed vertex positions, normals, and
  118,206 indices per actor against independent trigonometric forward
  kinematics (tolerance `1e-5`).
- `pal1` checks the shared bind geometry, canonical packed skin
  influences, all `64 × 12` affine palette rows per actor against the
  same analytic forward kinematics (`1e-5`), and independently deforms
  the committed bind mesh using the committed PAL1 rows.
- Every pair compares the committed `v1` deformed vertices directly
  against the PAL1-reconstructed deformed vertices at setup and final
  tick to confirm deterministic equal poses (`1e-5`).

## Measured results

Apple M4 Pro, Darwin 27.2.0 arm64, Node v26.15.1, self-hosted Kern
v0.4.0-rc.2 (`b979351db2e1`), checkout `53bcc5e7`.

### Bytes and memory

| Actors | Mode | State bytes | Output capacity | Wasm linear memory | Setup bytes | Update bytes | Retained payload |
|---:|---|---:|---:|---:|---:|---:|---:|
| 1 | v1 | 3,433,728 | 954,004 | 4,980,736 | 952,980 | 952,864 | 952,824 |
| 1 | pal1 | 1,513,728 | 1,437,168 | 3,604,480 | 1,436,144 | 3,108 | 1,435,896 |
| 4 | v1 | 3,433,728 | 3,812,632 | 7,864,320 | 3,811,608 | 3,811,408 | 3,811,296 |
| 4 | pal1 | 1,513,728 | 1,446,636 | 3,604,480 | 1,445,612 | 12,384 | 1,445,112 |

- **Update wire bytes:** `pal1` reduces per-tick wire traffic from
  952,864 to 3,108 bytes for 1 actor (306.6× smaller) and from
  3,811,408 to 12,384 bytes for 4 actors (307.8× smaller).
- **Retained registry payload:** for 1 actor, `pal1` retains 483,072
  more bytes than `v1` because the registry retains the shared 480,000-byte
  skin and 3,072-byte palette alongside the 952,824-byte bind mesh. For
  4 actors, sharing one bind mesh and one skin reduces retained payload
  from 3,811,296 to 1,445,112 bytes (2.64× smaller).
- **Wasm memory:** omitting the 4-actor deformed vertex buffer (`4 ×
  480,000 = 1,920,000` bytes) and per-frame multi-actor vertex output
  keeps `pal1` Wasm linear memory flat at 3,604,480 bytes for both 1
  and 4 actors.

### Per-phase CPU transport time (ms)

Each cell is the median of 5 run medians / median of 5 nearest-rank p95s
in milliseconds (`120` warmup, `1,000` timed steps per run). Totals use
direct end-to-end step samples.

| Actors | Mode | Evaluate | Deform | Submit | CPU | Registry | Step |
|---:|---|---:|---:|---:|---:|---:|---:|
| 1 | v1 | 0.022 / 0.029 | 1.022 / 1.430 | 0.942 / 1.244 | 1.967 / 2.698 | 0.155 / 0.375 | 2.129 / 3.148 |
| 1 | pal1 | 0.020 / 0.022 | — | 0.003 / 0.003 | 0.023 / 0.026 | 0.005 / 0.011 | 0.029 / 0.037 |
| 4 | v1 | 0.082 / 0.111 | 3.818 / 5.501 | 3.442 / 4.453 | 7.324 / 10.036 | 0.596 / 1.159 | 7.983 / 11.129 |
| 4 | pal1 | 0.072 / 0.089 | — | 0.010 / 0.012 | 0.081 / 0.100 | 0.015 / 0.021 | 0.096 / 0.118 |

- **Correctness (full run):** max analytic error `1.28e-7` position,
  `3.74e-8` normal, `2.98e-8` palette matrix; max direct `v1` vs `pal1`
  deformed-vertex parity diff `1.19e-7` position, `5.96e-8` normal
  (within `1e-5` tolerance on every checked tick and pair).
- **Soak run (`--soak`):** passed 10,000 consecutive updates for both
  `v1` and `pal1` at 1 and 4 actors with fixed Wasm linear memory,
  stable retained payload, unique PAL1 palette revision tokens per step,
  and 11 full pose checks per run (ticks `0..10000` every 1,000 steps;
  max analytic error `1.32e-7` position, `4.66e-8` normal, `5.15e-8`
  palette; max `v1` vs `pal1` parity diff `1.19e-7` position, `5.96e-8`
  normal).
- **Compiler check:** both self-hosted `kern` (`v0.4.0-rc.2`,
  `b979351db2e1`) and the Go seed compiler (`./cmd/kern`) compiled and
  passed smoke verification without errors.

The host was not isolated, so repeat before estimating tight headroom.
GPU skinning, renderer preflight, and display costs must be measured
separately.

See [frame preflight and shadow fitting](PREFLIGHT.md) for CPU costs beyond transport.

The [paired Chrome benchmark](browser/README.md) extends timing through observed GPU completion on WebGPU and WebGL 2.
