# Paired Wildlife WebGPU probe

From the repository root, use Node 22+, installed Google Chrome with hardware
WebGPU, Playwright from examples/web-graphics (or NODE_PATH), Go, clang and
wasm-ld. Set KERN to use an existing compiler. Both Wildlife entry points are
built for release wasm32 in a temporary directory here.

```sh
node bench/skeletal-animation/wildlife-webgpu/bench.mjs
node bench/skeletal-animation/wildlife-webgpu/bench.mjs --full --out pairs.json
```

The default excludes setup and 8 warm pairs, then measures 20 pairs. Full
excludes setup and 60 warm pairs, then measures 240. Chrome evaluation has
a 60 or 180 second watchdog. Each pair shares a 1/60 s simulation step,
camera input and 1200 × 780 viewport. The first mode alternates each tick.
Each mode keeps its own device, detached canvas, renderer and scene session.
Both use directFrame with shadow enabled, await prepare, commit the candidate,
then await ticket.submit. PAL1 plans inside session preflight. CPU v1 plans
immediately after staging.

After each pair the probe checks camera projection, actor placement and all
6,510 deer positions and normals against an independent host blend of PAL1
draw data (maximum component error 3e-7). It checks for motion across the
sample and rejects fallback adapters, page errors and WebGPU errors.
This checks submitted pose data. It does not compare rendered pixels.

Output uses nearest-rank p50 and p95 in milliseconds. palMinusCpu computes
differences within each pair before taking percentiles. Negative favors PAL1.
The optional JSON includes individual pairs in tick order.

- totalMs spans the scene step through completed submission. Its phases are
  stepMs, directFrameMs, prepareMs, commitMs and submitMs.
- inputMs, generationMs and validationMs are **inside** stepMs, from the
  session timing hooks. stepMs excludes directFrame in both modes.
- prepareFenceMs and submitFenceMs are **inside** prepareMs and submitMs.
  They time the renderer's existing onSubmittedWorkDone promises through
  callback delivery, overlapping error scopes. They include scheduling delay.
  No extra queue drain is added.

These are serialized wall times through queue completion. They cannot measure
GPU execution alone, display latency, refresh cadence or sustained viewer FPS.
Use smoke to check the path and repeat full runs before drawing conclusions.

## Chrome 159 on Apple M4 Pro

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
