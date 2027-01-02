# Viewer timing

Drawing costs more than the physics. In batched runs on an Apple M4 Pro,
a 60 Hz viewer frame advances 3⅓ ticks on average and spends 2–7 µs on
simulation and 9–20 µs on encoding. Three.js render submission takes
175–409 µs. The mean frame uses at most 0.71 ms of main-thread time out
of 16.7 ms.

```sh
KERN=dist/physics-study/kern node examples/physics-lab/check/timing.mjs
```

This takes about 40 seconds. It needs Chrome and the npm packages from
`examples/web-graphics`, and starts no server. Name `webgpu` or `webgl2` to
measure one backend. Builds and raw samples go to `dist/physics-study/timing`.

## Results

Measured 2027-01-01 in headless Chrome 159.0.8154.113 from a `file://` page,
with an 860×676 canvas at device pixel ratio 1. The ring has 64 points and
ends in 21 pieces. The panel has 12 points and ends in 2. Ranges cover three
runs.

### Simulation, encoding and upload staging

Batched: µs per frame, averaged over a whole 1,600-tick trajectory. Each
range covers the medians of 16 trajectories from the three runs.

| Stage | Ring 1× | Panel 8 N·s |
| --- | --- | --- |
| Simulation | 6.9 | 2.1–2.3 |
| Encoding | 19.3–20.0 | 8.7–8.9 |
| JS validation of the scene bytes | 18.8–19.8 | 9.7–9.8 |
| Upload staging, a CPU proxy | 28.8–31.9 | 13.9–14.4 |
| Check: split simulation + encoding | 25.9–26.9 | 10.8–11.1 |
| Check: production simulation + encoding | 26.8–27.3 | 10.9–11.1 |

### Upload calls and render submission

Paced: mean µs per frame over the 480 animation frames of one playback.

| Stage | Ring, WebGPU | Ring, WebGL 2 | Panel, WebGPU | Panel, WebGL 2 |
| --- | --- | --- | --- | --- |
| Matrix upload calls | 23–37 | 15–25 | 14–18 | 8–14 |
| Render submission, less those calls | 245–407 | 220–409 | 221–309 | 175–368 |
| Whole frame, main thread | 422–705 | 390–713 | 320–459 | 274–548 |
| Slowest frame | 600–1,200 | 600–1,100 | 500–1,000 | 500–1,000 |

The mean frame writes 13.6 instance batches for the ring and 5.9 for the
panel, 4,096 bytes each. The encoded scene averages 56,097 and 24,300 bytes.

## What each stage contains

- **Simulation** is `advance_to`: force, damage, connectivity and integration.
- **Encoding** is the rest of `scene_step`: input decoding, the energy
  residual, draw checks and scene records. It includes writing the 80 input
  bytes in JavaScript.
- **JS validation** decodes and commits the records in `SceneRegistry`.
- **Upload staging** is `view.apply`. It copies matrices into Three.js arrays,
  marks them for upload and recomputes bounds. It is a **CPU staging proxy**.
  No data reaches the GPU in this stage.
- **Matrix upload calls** is the time inside `writeBuffer`, `bufferData` and
  `bufferSubData`. These calls happen during render submission and are
  subtracted from it. They return before the GPU has the data.
- **Render submission** is the rest of `renderer.render()` on the main thread.

The production module simulates and encodes in one call. The script builds
a scratch copy with an extra `lab_advance` export to separate them. Before
timing, it requires identical scene bytes and measurements from both modules
on all 960 frames. It also requires one matrix write for each batch the
view updated. The last run's control module was byte-identical to the
viewer's `scene.wasm`.

## Limitations

- **GPU work is not measured.** Neither table includes transfer, execution,
  compositing or presentation.
- **The clock is coarse.** Chrome rounds `performance.now()` to 100 µs here.
  Batched runs time 480 frames as one span to avoid this. In the paced runs
  only the means are useful for stages shorter than that.
- **Batched figures are a best case.** They run in a tight loop with warm
  caches. The same stages took roughly 1.4 to 8 times as long in the paced runs.
  Ring simulation averaged 15–27 µs there and encoding 33–62 µs. The cause
  was not isolated.
- **The host was busy.** The one-minute load average was 151–216 from
  unrelated builds and tests. Paced figures varied by up to 2.1× between runs
  and do not support a WebGPU and WebGL 2 comparison. Repeat them on an idle
  machine before setting a budget.
- **Coverage is narrow.** This is one machine, one browser and two small
  models. Dashboard updates, picking, seeking, setup and shader compilation
  are excluded. Safari and Kern Render were not timed.
