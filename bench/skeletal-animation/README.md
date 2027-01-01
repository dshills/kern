# Skeletal animation CPU benchmark

Run from the repository root with Node 22+, Clang, wasm-ld and a self-hosted
`kern` on PATH (or set `KERN` to its absolute path). The Go CLI lacks the
`--c-source` option needed for the native timer. The runner sets `KERN_ROOT`
to this checkout, which must include `std/skin.kern`. The native driver
uses a little-endian POSIX host with 16-byte aligned allocations.

```sh
node bench/skeletal-animation/bench.mjs
node bench/skeletal-animation/bench.mjs --full > animation.json
node bench/skeletal-animation/summarize.mjs animation.json
node bench/skeletal-animation/bench.mjs --soak > soak.json
```

Default smoke mode runs three warmup steps and eight samples for each
target and actor count. Full mode follows the [P5 protocol](../../specs/skeletal-animation/PLAN.md#measurement-protocol).
It measures one actor first, then four. Each pair compares native and
wasm32 release builds with the same input bytes. Native goes first in odd
pairs. Each of five pairs starts fresh processes or Wasm instances with
setup, 120 warmup steps and 1,000 timed steps each. Soak mode checks
10,000 consecutive wasm32 updates per workload without restarting or
reporting timings. JSON goes to stdout and progress to stderr.

## What runs

A 200 × 100 grid has 20,000 vertices and 39,402 triangles. Four nonzero
weights blend consecutive joints of a 64-link chain. Actors share immutable
bind data and indices. Each has separate pose, palette, deformed vertices
and scene IDs. The blend follows a 240-tick triangle wave with actors 29
ticks apart. The input is 1280 × 720, fixed eye (0, 0, 5), fixed 1/60 s
delta after setup. No wall-clock time enters the pose.

- **evaluate** blends two local poses, computes globals and builds the skin palette.
- **deform** calls checked `skin.deform_into` on the bind mesh.
- **submit** calls `scene.step` and writes complete indexed geometry replacements.
- **cpu** spans those three calls. Native uses CLOCK_MONOTONIC and wasm32
  uses Node performance.now including the three host crossings.
- **registry** stages, validates, copies and commits the wasm32 output with
  the shared SceneRegistry. **step** spans evaluation through commit.

Inputs are pre-encoded. Setup, input delivery, checks and reporting are
outside timing. Separate stage exports allow timing inside a simulated
step. This is a benchmark library, not a loadable four-export scene.
The native driver returns setup and final packets for untimed registry
checks. It has no JS registry in its timed loop.

Both targets check every position, normal and index at setup and at the
last tick against independent trigonometric forward kinematics and grid
topology (absolute component tolerance 1e-5). Soak also checks every 1,000
updates. Each wasm32 step checks memory size, IDs, retained payload and
packet length. Kern uses fixed buffers with room for four actors even
in the one-actor case. The test fails on budget refusal without shrinking
the workload. It does not instrument allocator calls, JS heap or process RSS.

| Actors | State bytes | Output capacity | Wasm linear memory | v1 bytes/update | Registry payload |
|---:|---:|---:|---:|---:|---:|
| 1 | 3,433,728 | 953,888 | 4,980,736 | 952,864 | 952,824 |
| 4 | 3,433,728 | 3,812,432 | 7,864,320 | 3,811,408 | 3,811,296 |

State and output each fit 16 MiB. Retained payload fits 64 MiB. Linear
memory includes the state and output reservation. Each replacement
carries 480,000 vertex bytes and 472,824 unchanged index bytes per actor,
plus 24 bytes per record and a 16-byte frame header. These are protocol
bytes. GPU upload bytes depend on renderer reuse.

## Measured results

Apple M4 Pro, Darwin 27.2.0 arm64, Node v26.15.1, self-hosted Kern
v0.4.0-rc.2 (b979351db2e1), checkout 5203f047 with std/skin from b1305056.
[Full run](results.json). Each cell is the median of five run medians /
median of five nearest-rank p95s in milliseconds. Totals use step samples
directly. No render loop, display refresh, browser, GPU timing or displayed
frame rate is measured. This synthetic chain excludes clip sampling, IK,
picking and wildlife scene work. The 16.7 ms displayed-frame goal remains
untested.

| Actors | Target | Evaluate | Deform | Submit | CPU | Registry | Step |
|---:|---|---:|---:|---:|---:|---:|---:|
| 1 | native | 0.009 / 0.021 | 0.422 / 0.978 | 0.543 / 0.812 | 0.972 / 1.713 | — | — |
| 1 | wasm32 | 0.021 / 0.050 | 0.958 / 2.165 | 0.929 / 1.624 | 1.887 / 3.829 | 0.144 / 0.397 | 2.040 / 4.238 |
| 4 | native | 0.032 / 0.037 | 1.543 / 2.681 | 2.121 / 2.687 | 3.722 / 5.500 | — | — |
| 4 | wasm32 | 0.082 / 0.176 | 3.818 / 7.761 | 3.854 / 6.304 | 7.727 / 12.853 | 0.589 / 1.542 | 8.368 / 13.735 |

The one-actor wasm32 median spends about as long writing geometry as
deforming it, before registry work. I would measure palette transport
next. Even perfect pose evaluation would save only about 0.021 ms here.
Four-actor wasm32 step p95 ranged from 8.460 to 17.898 ms across pairs.
The host was not isolated, so repeat before estimating headroom.

The [soak run](soak.json) passed 10,000 consecutive updates for each
actor count with stable linear memory, registry IDs and retained payload.
