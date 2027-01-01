# Wildlife direct viewer cadence

From the repository root with Node 22+, desktop Google Chrome, Go and the
wasm32 build tools installed, run

```sh
npm --prefix examples/web-graphics ci
env -u KERN node examples/web-graphics/direct/wildlife-demo/build.mjs
node bench/skeletal-animation/wildlife-cadence/bench.mjs --smoke
node bench/skeletal-animation/wildlife-cadence/bench.mjs --out dist/wildlife-cadence.json
```

The runner loads the same offline [demo](../../../examples/web-graphics/direct/wildlife-demo/app.mjs)
in fresh pages of one headless Chrome process, one page at a time. Each round
runs WebGPU then WebGL 2. CPU starts odd pairs and PAL1 starts even pairs.
Both use the normal animated camera, one doe, clearing and directional shadows
(`shadow:true`). CSS moves the controls below the viewport so different status
text cannot resize the canvas. The page is visible to Chrome at 1200 × 780,
DPR 1. The runner rejects profile/backend changes, recovery, hidden pages,
wrong canvas size, missing walking motion, errors, WebGPU fallback and known
software GL labels. Check the reported devices too. GL detection is heuristic.

After playing starts, an independent requestAnimationFrame loop skips 60
callbacks and records 300 intervals per trial (smoke uses 10 and 30, one
pair). JSON `raf` rows hold the browser callback timestamp, performance.now()
at observation, and the viewer's cumulative frame count. Both rates divide
counts by the same elapsed observation time. rAF gaps use callback timestamps.
A MutationObserver records `submitted` times in performance.now() milliseconds
when the viewer increments data-frames. Counts must match the endpoint
difference. `emptyIntervals` counts callback intervals with no frame-counter
advance and `multipleIntervals` counts those with two or more. Submission gaps use consecutive notifications within the window,
excluding partial intervals at either end. Percentiles use nearest rank.

The viewer increments after CPU draw returns or PAL1's awaited ticket.submit
resolves. These include different synchronization costs, plus a small observer
delay. A busy viewer can skip a callback while the independent loop continues.
Neither stream measures physical presentation, compositor drops, isolated GPU
time or spare capacity. Headless scheduling and system load matter. Trials
share a starting scene and real-time clock policy but can sample different
poses. Use the [paired probe](../wildlife-webgpu/README.md) for matched steps
and work completion.

## Local reference run

Scene checkout `5e128e24`, offline HTML SHA-256
`103a49aa367babd2bc81e302b72338c84157503bae6694d594e76f0f23a3d1a2`.
Apple M4 Pro, macOS 27.2.1, Chrome 159.0.8154.113. WebGPU reported Apple
metal-3 (fallback false), WebGL 2 reported ANGLE Metal on Apple M4 Pro.
Smoke and all 16 full trials passed. Values in each cell follow pair order.

| Backend | Profile | rAF Hz | Submitted frames/s | rAF p95 ms | Submission p95 ms |
|---|---|---|---|---|---|
| WebGPU | CPU | 60.01, 60.00, 60.00, 60.03 | 60.01, 60.00, 60.00, 60.03 | 16.7, 16.8, 16.7, 16.8 | 18.2, 18.4, 18.1, 18.3 |
| WebGPU | PAL1 | 60.00, 59.99, 60.00, 60.02 | 60.00, 59.99, 60.00, 60.02 | 16.7, 16.8, 16.7, 16.8 | 21.0, 19.8, 18.4, 18.4 |
| WebGL 2 | CPU | 60.05, 60.00, 60.00, 60.00 | 60.05, 60.00, 60.00, 60.00 | 16.7, 16.7, 16.8, 16.8 | 18.7, 16.8, 18.3, 18.2 |
| WebGL 2 | PAL1 | 60.00, 60.00, 60.00, 60.01 | 60.00, 60.00, 60.00, 60.01 | 16.8, 16.8, 16.8, 16.7 | 18.3, 18.5, 16.9, 17.9 |

The viewer counter advanced exactly once in each of 4,800 observed intervals.
Both profiles kept up with the roughly 60 Hz callback rate. WebGPU PAL1
submission p95 was higher in all four pairs, with most of the difference
in the first two. WebGL 2 varied in both directions. These data show no
cadence advantage for switching this scene to PAL1.
