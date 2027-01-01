# Paired browser palette benchmark

Run from the repository root with Node 22+, Google Chrome, hardware support for
the requested API, Playwright from examples/web-graphics (or NODE_PATH), Go,
clang and wasm-ld. Set KERN to an existing compiler path to skip the Go build.

```sh
node bench/skeletal-animation/palette/browser/bench.mjs
node bench/skeletal-animation/palette/browser/bench.mjs --renderer webgl2
node bench/skeletal-animation/palette/browser/bench.mjs --renderer webgpu --full --out /tmp/gpu-pairs.json
node bench/skeletal-animation/palette/browser/bench.mjs --renderer webgl2 --full --out /tmp/gl-pairs.json
node bench/skeletal-animation/palette/browser/bench.mjs --renderer webgpu --qualification --out /tmp/gpu-qualification.json
node bench/skeletal-animation/palette/browser/bench.mjs --renderer webgl2 --qualification --out /tmp/gl-qualification.json
```

Each invocation forces one backend (default WebGPU) and runs one actor, then
four. Each mode has its own detached 1280 × 720 canvas, device or context,
direct renderer, registry and release wasm32 instance. The [transport
workload](../README.md) is compiled unchanged. Each actor has 64 joints,
20,000 vertices, four influences per vertex and 39,402 triangles. v1 replaces
indexed geometry every tick. PAL1 shares bind data and updates one palette per
actor. Both receive the same encoded tick and 1/60 s step, alternating first
mode each tick. Setup and 8 warm pairs precede 20 measured pairs. With
`--full`, 60 warm pairs precede 240 measured pairs (one pose cycle).

Use `--qualification` on its own without `--full` for the
[PLAN protocol](../../../../specs/skeletal-animation/PLAN.md#measurement-protocol).
It runs five trials with one actor, then five with four actors. Each trial
loads a fresh document and creates new players in the same Chrome process.
After setup and 120 warm pairs, ticks 121–1,120 are measured. v1 goes first
on the first measured tick in runs 1, 3 and 5, PAL1 in runs 2 and 4.
Each mode leads 500 measured pairs per run. The JSON `runs` array records
`runNumber` and `firstMeasured`. For each actor count and metric, `medians`
reports the middle of five run p50s and the middle of five run p95s.
This preserves the pairing for differences and gives each run equal weight.

The transport scene has no sun or placement. Before directFrame the probe
copies the candidate map, adds one directional light and centers the actor
or places four actors in a 2 × 2 grid. This leaves wire bytes unchanged.
Both use diffuse shading and a 2048² hard shadow with fixed XY coverage
(center at origin, radius 4). The renderer still computes scene bounds and
fits depth per frame, so v1 geometry scans and PAL1 posed bounds count.

## Reading the measurements

Stdout gives nearest-rank p50 and p95 in milliseconds. The optional output
also contains raw pairs. pal1MinusV1 takes the difference within each pair
before computing percentiles. Negative values favor PAL1.

- stepMs spans evaluate, v1 deformation (zero for PAL1), serialization and
  registry staging. Input encoding and copying precede the clock.
- directFrameMs includes placement, lighting, preflight and shadow planning.
  prepareMs covers renderer preparation, commitMs ticket validation and
  registry publication, and submitMs the awaited ticket submission.
- apiTotalMs runs from evaluation through WebGPU queue.submit return or
  WebGL 2 ticket submission resolution. apiSubmitMs starts at commit end.
  totalMs runs from evaluation through observed completion.
- As in the [Wildlife probe](../../wildlife-webgpu/README.md), WebGPU's
  prepareFenceMs and submitFenceMs observe existing queue waits inside
  preparation and submission. WebGL 2 adds a flushed fence after submission
  and polls via MessageChannel. Its submitFenceMs includes event delivery.
  These are wall times with scheduling overhead. Avoid summing overlapping
  phases or equating the two APIs' fence durations.

Every pair checks camera, placement, indices and all positions and normals
against an independent JS blend (component tolerance 1e-5), outside timers.
It also checks animation, byte counts, memory size, draw counts, shadows and
renderer errors. WebGPU rejects fallback adapters. WebGL 2 checks reported
renderer strings heuristically. Inspect the adapter in the report.

The checks cover submitted data only. No pixel comparison, presentation,
picking, display cadence or isolated shader time is measured here. For
rendered CPU vs PAL1 pixel parity on this exact 1- and 4-actor scene, run the
separate opt-in [palette-pixels](../../../../tests/skeletal-animation/palette-pixels/README.md)
test. Serial waits and between-pair JS verification limit pipelining and can
affect caches, garbage collection and GPU idle time. Compare modes within a
backend.

## Local reference run

One full run per API on Apple M4 Pro, Chrome 159.0.8154.113, self-hosted
Kern v0.4.0-rc.2 (b979351db2e1), checkout 8aabf0e0. Each row has 240 pairs,
120 with each mode first. Maximum component error was 1.11e-7 or less.
Values are totalMs p50 / p95 in ms. The host was not isolated.

| API | Actors | v1 | PAL1 | Paired PAL1 minus v1 |
| --- | ---: | ---: | ---: | ---: |
| WebGPU | 1 | 5.915 / 6.460 | 2.705 / 2.935 | −3.205 / −2.650 |
| WebGPU | 4 | 15.075 / 16.290 | 3.615 / 3.860 | −11.460 / −9.655 |
| WebGL 2 | 1 | 4.170 / 4.745 | 1.710 / 2.115 | −2.450 / −1.740 |
| WebGL 2 | 4 | 12.155 / 13.945 | 2.860 / 3.420 | −9.290 / −7.460 |

At four actors the paired median stepMs difference alone was −9.930 ms
on WebGPU and −8.510 ms on WebGL 2. Much of the advantage was already
present before directFrame. Repeat runs before estimating frame budgets.

### Checkout compiler rerun

The Go driver built from `3bee522a` on the same M4 Pro and Chrome version
produced the following totalMs p50 / p95 over 240 pairs per row. Maximum
component error was 1.11e-7 or less. Both runs favored PAL1. They ran at
different times and did not control for host load, so the difference
between tables cannot be attributed to the compiler alone.

| API | Actors | v1 | PAL1 | Paired PAL1 minus v1 |
| --- | ---: | ---: | ---: | ---: |
| WebGPU | 1 | 3.100 / 3.605 | 1.740 / 2.090 | −1.365 / −0.970 |
| WebGPU | 4 | 7.325 / 7.980 | 2.460 / 2.830 | −4.855 / −4.270 |
| WebGL 2 | 1 | 2.800 / 3.465 | 1.600 / 2.110 | −1.190 / −0.740 |
| WebGL 2 | 4 | 6.985 / 7.515 | 2.665 / 3.205 | −4.265 / −3.555 |

These are single-cycle measurements. The [qualification protocol](../../../../specs/skeletal-animation/PLAN.md#measurement-protocol)
calls for five runs of 1,000 measured updates after 120 warmups.

## Five-run qualification on Apple M4 Pro

Measured WebGPU first and WebGL 2 second in headless Chrome 159.0.8154.113
on macOS 27.2.1 (Apple M4 Pro, 60 Hz attached display). The default
compiler was built from checkout `51d76c6d` with Go 1.27.5 (`./cmd/kern`,
`KERN` unset). Both workloads used release wasm32, a 524,288-byte stack
and the checkout standard library. The host had clang and wasm-ld 23.1.8,
Node 26.15.1 and Playwright 1.59.1. Chrome reported Apple metal-3
(non-fallback) for WebGPU and ANGLE Metal on Apple M4 Pro for WebGL 2.

Each row gives the median run p50 / median run p95 in milliseconds across
five runs. Differences use PAL1 minus v1 at the same tick. Total includes
observed completion. The 16.7 ms one-actor target applies here only to
simulated updates on detached canvases. Host load was uncontrolled.

| Backend | Actors | v1 total | PAL1 total | Paired difference |
| --- | ---: | ---: | ---: | ---: |
| WebGPU | 1 | 3.295 / 4.505 | 1.890 / 3.150 | -1.435 / -0.220 |
| WebGPU | 4 | 7.825 / 8.545 | 2.810 / 3.150 | -5.030 / -4.350 |
| WebGL 2 | 1 | 2.865 / 3.570 | 1.615 / 2.275 | -1.150 / -0.760 |
| WebGL 2 | 4 | 7.140 / 8.005 | 2.695 / 3.275 | -4.380 / -3.575 |

PAL1 had lower total p50 and p95 in all 20 runs. At four actors the
paired median saving before directFrame was 3.630 ms on both backends.
WebGPU's awaited submission actually took 0.120 ms longer at the paired
median. The overall win does not imply a faster shader.

All 20,000 measured pairs passed the submitted-data checks, as did setup
and warmup. Maximum component error was below 1.11e-7. There was no GPU
readback, pixel comparison or isolated GPU timing in this probe. These
results cover the PLAN timing workload only and leave visual and device
recovery qualification open.

### Phase timings

| Backend | Actors | Phase | v1 | PAL1 | Paired difference |
| --- | ---: | --- | ---: | ---: | ---: |
| WebGPU | 1 | `evaluateMs` | 0.015 / 0.020 | 0.015 / 0.020 | 0.000 / 0.005 |
| WebGPU | 1 | `deformMs` | 0.610 / 0.680 | 0.000 / 0.000 | -0.610 / -0.595 |
| WebGPU | 1 | `stepMs` | 0.925 / 1.065 | 0.030 / 0.045 | -0.895 / -0.855 |
| WebGPU | 1 | `apiSubmitMs` | 0.015 / 0.035 | 0.015 / 0.030 | 0.000 / 0.010 |
| WebGPU | 1 | `submitMs` | 1.465 / 2.515 | 1.585 / 2.815 | 0.100 / 1.265 |
| WebGPU | 4 | `evaluateMs` | 0.045 / 0.050 | 0.045 / 0.050 | 0.000 / 0.010 |
| WebGPU | 4 | `deformMs` | 2.425 / 2.575 | 0.000 / 0.000 | -2.425 / -2.360 |
| WebGPU | 4 | `stepMs` | 3.710 / 4.020 | 0.080 / 0.095 | -3.630 / -3.480 |
| WebGPU | 4 | `apiSubmitMs` | 0.030 / 0.050 | 0.020 / 0.035 | -0.010 / 0.010 |
| WebGPU | 4 | `submitMs` | 2.095 / 2.365 | 2.220 / 2.425 | 0.120 / 0.340 |
| WebGL 2 | 1 | `evaluateMs` | 0.015 / 0.020 | 0.015 / 0.020 | 0.000 / 0.005 |
| WebGL 2 | 1 | `deformMs` | 0.600 / 0.655 | 0.000 / 0.000 | -0.600 / -0.585 |
| WebGL 2 | 1 | `stepMs` | 0.910 / 0.995 | 0.025 / 0.040 | -0.890 / -0.845 |
| WebGL 2 | 1 | `apiSubmitMs` | 0.110 / 0.200 | 0.100 / 0.175 | -0.005 / 0.025 |
| WebGL 2 | 1 | `submitMs` | 0.110 / 0.200 | 0.100 / 0.175 | -0.005 / 0.025 |
| WebGL 2 | 4 | `evaluateMs` | 0.045 / 0.050 | 0.045 / 0.050 | 0.000 / 0.010 |
| WebGL 2 | 4 | `deformMs` | 2.455 / 2.705 | 0.000 / 0.000 | -2.455 / -2.380 |
| WebGL 2 | 4 | `stepMs` | 3.705 / 4.065 | 0.075 / 0.090 | -3.630 / -3.395 |
| WebGL 2 | 4 | `apiSubmitMs` | 0.175 / 0.225 | 0.150 / 0.200 | -0.020 / 0.035 |
| WebGL 2 | 4 | `submitMs` | 0.175 / 0.225 | 0.150 / 0.200 | -0.020 / 0.035 |

### Bytes per mode

Both APIs reported the same sizes. Wire is the entire scene message per
update. Pose upload is the expected changing vertex or palette payload
from the renderer code, excluding uniforms and setup. Both renderers reuse
unchanged indices. These estimates count 20,000 × 6 floats or 64 × 12
floats per actor, without measuring driver traffic. Registry counts retained
scene bytes and Wasm counts linear memory capacity. Neither measures GPU
residency or whole-process memory.

| Actors | Mode | Wire | Pose upload | Registry | Wasm |
| ---: | --- | ---: | ---: | ---: | ---: |
| 1 | v1 | 952,864 | 480,000 | 952,824 | 4,980,736 |
| 1 | PAL1 | 3,108 | 3,072 | 1,435,896 | 3,604,480 |
| 4 | v1 | 3,811,408 | 1,920,000 | 3,811,296 | 7,864,320 |
| 4 | PAL1 | 12,384 | 12,288 | 1,445,112 | 3,604,480 |
