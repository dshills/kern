# Paired browser palette benchmark

Run from the repository root with Node 22+, Google Chrome, hardware support for
the requested API, Playwright from examples/web-graphics (or NODE_PATH), Go,
clang and wasm-ld. Set KERN to an existing compiler path to skip the Go build.

```sh
node bench/skeletal-animation/palette/browser/bench.mjs
node bench/skeletal-animation/palette/browser/bench.mjs --renderer webgl2
node bench/skeletal-animation/palette/browser/bench.mjs --renderer webgpu --full --out /tmp/gpu-pairs.json
node bench/skeletal-animation/palette/browser/bench.mjs --renderer webgl2 --full --out /tmp/gl-pairs.json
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
picking, display cadence or isolated shader time is measured. Serial waits
and between-pair JS verification limit pipelining and can affect caches,
garbage collection and GPU idle time. Compare modes within a backend.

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
