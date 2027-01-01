# Paired Wildlife WebGPU and WebGL 2 probe

From the repository root, use Node 22+, installed Google Chrome with hardware
support for the selected renderer, Playwright from examples/web-graphics (or NODE_PATH), Go, clang and
wasm-ld. Set KERN to use an existing compiler. Both Wildlife entry points are
built for release wasm32 in a temporary directory here.

```sh
node bench/skeletal-animation/wildlife-webgpu/bench.mjs
node bench/skeletal-animation/wildlife-webgpu/bench.mjs --renderer webgl2 --full --out pairs.json
```

Select `--renderer webgpu` (default) or `--renderer webgl2` explicitly.
The default workload excludes setup and 8 warm pairs, then measures 20 pairs. Full
excludes setup and 60 warm pairs, then measures 240. Chrome evaluation has
a 60 or 180 second watchdog. Each pair shares a 1/60 s simulation step,
camera input and 1200 × 780 viewport. The first mode alternates each tick.
Each mode keeps its own device or context, detached canvas, renderer and scene session.
Both use directFrame with shadow enabled, await prepare, commit the candidate,
then await ticket.submit. PAL1 plans inside session preflight. CPU v1 plans
immediately after staging.

After each pair the probe checks camera projection, actor placement and all
6,510 deer positions and normals against an independent host blend of PAL1
draw data (maximum component error 3e-7). It checks for motion across the
sample and rejects page and renderer errors. WebGPU rejects fallback adapters.
WebGL 2 requires WEBGL_debug_renderer_info and filters known software
renderer strings. Check the reported adapter since this filter is heuristic.
This checks submitted pose data. It does not compare rendered pixels.

Output uses nearest-rank p50 and p95 in milliseconds. palMinusCpu computes
differences within each pair before taking percentiles. Negative favors PAL1.
The optional JSON includes individual pairs in tick order.

- `apiTotalMs` starts at scene step and ends when WebGPU queue.submit
  returns or WebGL 2 ticket.submit resolves. `apiSubmitMs` measures just
  the portion after CPU commit. WebGPU preparation already includes a wait.
- `totalMs` starts at the same point and runs through observed completion.
  The shared phases are stepMs, directFrameMs, prepareMs, commitMs and
  submitMs. The last measures the entire awaited ticket.submit call.
- inputMs, generationMs and validationMs are **inside** stepMs, from the
  session timing hooks. stepMs excludes directFrame in both modes.
- **WebGPU** already waits for queue completion. prepareFenceMs and
  submitFenceMs time onSubmittedWorkDone through callback delivery, inside
  prepareMs and submitMs respectively, overlapping error scopes. The total
  includes renderer cleanup. No extra queue drain is added.
- **WebGL 2** issues work during preparation and publication. After submitMs,
  the probe adds submitFenceMs to reach totalMs. This includes fenceSync,
  flush and zero-timeout clientWaitSync polls across MessageChannel tasks
  until signaled. A failed wait, lost context or five seconds of unsignaled
  polls aborts the run. There is no separate preparation fence.

These are serialized wall times through queue completion. They cannot measure
GPU execution alone, display latency, refresh cadence or sustained viewer FPS.
Use smoke to check the path and repeat full runs before drawing conclusions.

## Submission and completion on Apple M4 Pro

One full run per backend in Chrome 159.0.8154.113, 240 changing pairs each,
maximum component error 1.13e-7 or less. All values are milliseconds from
scene step. The last column is the median of CPU minus PAL1 within pairs.

| Backend and endpoint | CPU median | PAL1 median | CPU p95 | PAL1 p95 | Paired median saving |
|---|---:|---:|---:|---:|---:|
| WebGPU Metal 3 submission | 1.240 | 0.715 | 1.695 | 0.880 | 0.530 |
| WebGPU Metal 3 completion | 4.065 | 3.590 | 4.575 | 3.910 | 0.475 |
| WebGL 2 ANGLE Metal submission | 1.425 | 1.145 | 1.620 | 1.285 | 0.280 |
| WebGL 2 ANGLE Metal completion | 5.135 | 4.775 | 6.515 | 5.130 | 0.400 |

PAL1 saved time at both endpoints in the median. WebGL 2's paired completion
delta (PAL1 minus CPU) reached +0.075 ms at p95. Both waits include browser
scheduling, and polling adds overhead. Compare modes within each backend.
The different synchronization points make these poor backend rankings.

A second 240-pair run per backend on the same machine reproduced the
median savings through completion (0.475 ms WebGPU and 0.385 ms WebGL 2).
PAL1 took longer in 20 of 240 WebGL 2 pairs and zero of 240 WebGPU pairs.
The WebGL 2 paired p95 delta again reached +0.075 ms. Each run checked
240 changing poses with maximum component error below 1.13e-7.

## Earlier WebGPU runs in Chrome 159 on Apple M4 Pro

Three full runs with hardware WebGPU on Metal 3 measured 240 changing pose
pairs each. All passed with maximum component error 1.13e-7 or less.
Times in milliseconds include queue completion. The last column uses
the median of pairwise savings. Other columns summarize each mode separately.

| Run | CPU median | PAL1 median | CPU p95 | PAL1 p95 | Paired median saving |
|---|---:|---:|---:|---:|---:|
| 1 | 3.630 | 3.165 | 3.910 | 3.405 | 0.460 |
| 2 | 4.060 | 3.580 | 4.700 | 4.040 | 0.460 |
| 3 | 3.745 | 3.285 | 4.280 | 3.800 | 0.450 |

The dominant cost was waiting for submitted work. PAL1's paired median
submit fence was 0.030–0.055 ms longer. Earlier savings in animation and
preparation outweighed that cost. The host also ran other tests during
measurement. These numbers apply to the single deer and default shadow
configuration in this probe.
