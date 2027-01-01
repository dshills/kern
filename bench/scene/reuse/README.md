# Is it worth keeping filtered HDR maps for palettes that come back?

Three.js filters each new environment map into a cube, one blurred level for
each roughness. [Spline Flight](../../../examples/web-graphics/spline-flight/README.md)
cycles through three palettes, so after three taps it filters maps that it has
filtered before. This tries a host that keeps the last three.

**Keep the current renderer for Spline Flight.** On WebGPU, returning to a
cached palette took 0.5 ms of GPU time compared with 20.1 ms for a fresh
filtering pass. Each palette still needs that pass on first use. Keeping
three maps adds about 8 MiB of texture storage. The material-node variant
avoids the intensity workaround but still pays that memory cost on every page.

Look again if a scene switches between a few maps while it moves, or if taps
visibly stutter on a phone.

```sh
npm --prefix examples/web-graphics ci             # once
npm --prefix examples/web-graphics run spline-flight
node bench/scene/reuse/bench.mjs --smoke          # pictures and memory, 10 seconds
node bench/scene/reuse/bench.mjs                  # and times, 100 seconds
```

Add `webgpu` or `webgl2` for one backend and `-o FILE.json` to keep the samples.
It uses installed Chrome, headless and offline, with no server. The times need an
otherwise idle machine. It uses the [HDR benchmark](../environment/README.md)
for clicks and timing. Main-thread times measure elapsed time in the host
callback, including scheduling delays.

## What is compared

[view.mjs](view.mjs) takes the place of the host's `scene-view.mjs` when the page is
bundled. Nothing in the host or the demo changes.

| | What a returning map does |
| --- | --- |
| Ordinary | The host as it ships: one texture, filtered again |
| Another object | `scene.environment` becomes the kept texture |
| Behind one node | The same, but materials refer to one `scene.environmentNode`, whose texture is exchanged |
| Map withheld | The palette changes and the map is dropped. The least a change can cost |

A map counts as the same only if all its numbers are equal. The pool holds
three. A fourth map overwrites the least recently used texture and cube.

## Results

Apple M4 Pro, macOS arm64, headless Chrome 159.0.8154.113, Three.js 0.188.0,
canvas of 1022 × 768. Two fresh pages for each column and backend, with 20
changes to a map already filtered (the last column has 24). WebGPU splits
those samples evenly between GPU timestamps and completion notifications,
so its GPU timer and completion rows each have 10 returning changes per
mode and 12 withheld maps. **The machine was
busy**, with a one-minute load of 12 to 27 on 14 cores. Medians in ms, with the
range in brackets.

| WebGPU | Ordinary | Another object | Behind one node | Map withheld |
| --- | ---: | ---: | ---: | ---: |
| Main thread: whole host frame | 1.2 (1.0 to 1.5) | 6.7 (6.2 to 7.6) | 0.5 (0.3 to 0.7) | 0.4 (0.4 to 0.6) |
| GPU timer | 20.1 (18.3 to 21.9) | 0.5 (0.5 to 0.5) | 0.5 (0.5 to 0.6) | 0.4 (0.2 to 0.5) |
| frame start to GPU done | 22.3 (20.2 to 24.3) | 8.8 (8.4 to 9.4) | 1.9 (1.4 to 2.1) | 1.6 (1.4 to 2.0) |
| the same, next frame | 5.7 (3.1 to 9.4) | 1.5 (1.2 to 2.1) | 1.5 (1.3 to 1.8) | 1.3 (1.1 to 1.5) |

| WebGL 2 | Ordinary | Another object | Behind one node | Map withheld |
| --- | ---: | ---: | ---: | ---: |
| Main thread: whole host frame | 0.9 (0.6 to 4.1) | 10.4 (9.2 to 11.7) | 0.5 (0.3 to 0.6) | 0.5 (0.2 to 2.5) |
| frame start to GPU done | 27.6 (20.1 to 32.9) | 13.1 (12.0 to 14.5) | 2.5 (2.3 to 2.7) | 2.7 (1.7 to 6.8) |
| the same, next frame | 11.6 (4.2 to 16.5) | 2.2 (1.9 to 2.3) | 2.2 (2.0 to 2.4) | 2.2 (1.4 to 5.8) |

[Every sample](m4-pro.json). Reproduce the tables with
`node bench/scene/reuse/bench.mjs --report bench/scene/reuse/m4-pro.json`.

| Textures on the GPU | Ordinary | Pool of three |
| --- | ---: | ---: |
| WebGPU | 54.26 MiB | 62.29 MiB |
| WebGL 2, without renderbuffers | 18.33 MiB | 26.36 MiB |

Each kept map takes 4.01 MiB, nearly all of it the filtered cube: Three.js makes
its faces 256 pixels wide even for this 64 × 32 map. Sizes are computed from the
calls that allocate textures. What the driver adds is not known. The pool also
keeps 24 KB of numbers per map on the CPU, to compare.

## Two traps

- **The obvious way is slow.** A texture assigned to `scene.environment` becomes
  part of each material's identity. Another one makes Three.js rebuild its
  materials, 7 to 10 ms on the main thread for every change, even to a map it knows.
- **The fast way can be wrong.** Three.js binds textures again only for objects
  that it sees change, and it does not check whether the environment was
  exchanged. The palettes of Spline Flight hide this, since they change materials
  too. In the original run, 15 of 32 pictures were wrong on both backends.
  The expanded check also caught stale reflections in all three views after
  hidden meshes reappeared.
  The prototype gives each map an `environmentIntensity` that differs from 1 by
  less than the shader's float can hold. That is enough for Three.js to notice. This
  behavior could change with a Three.js upgrade.

A follow-up in Three.js 0.188.0 tried disposing a placeholder texture to
signal a change and setting `envNode` directly on `MeshStandardMaterial`.
Both refreshed the pictures, but neither is a documented way to refresh
the host's standard materials. Copying the filtered texture succeeded on
WebGPU and failed on WebGL 2. These trials are separate from the saved run.

## Using standard node materials

Run `node bench/scene/reuse/bench.mjs --materials` to replace the third
column with a version that uses `MeshStandardNodeMaterial`. Add `--smoke`
to check images and memory alone. The benchmark substitutes the material
constructor in the temporary bundle and leaves the shipping host untouched.

All standard materials share a single `envNode` made with
`pmremTexture(map)`. To switch maps, change the node's `value` and leave
`scene.environment` empty. This keeps the material bindings current even
when lighting changes without a material edit. It requires no adjustment
to intensity. In Three.js 0.188.0, the materials also refresh on camera-only
frames, so check that cost before using this approach in a larger scene.

The prototype covers the demo's procedural meshes. It does not convert
materials imported from GLB assets. The saved default run above predates
this option.

## Camera movement with a fixed environment

A separate [scaling study](scale-m4-pro.csv) measured main-thread time in
milliseconds for `view.apply` plus `renderer.render`. At ten meshes the
difference was within the noise. At 1,000 separate meshes sharing ten
materials, the shared `envNode` added about 0.8 ms per frame on both
backends. Keep this option experimental for scenes with many draws.

| Backend | Meshes | Materials | Standard | Shared node | Paired increase | Slower blocks |
|---|---:|---:|---:|---:|---:|---:|
| WebGPU | 10 | 10 | 0.216 | 0.236 | 0.010 | 7/12 |
| WebGPU | 100 | 10 | 0.338 | 0.419 | 0.103 | 11/12 |
| WebGPU | 1000 | 10 | 1.355 | 2.139 | 0.844 | 12/12 |
| WebGPU | 1000 | 1000 | 2.089 | 2.666 | 0.399 | 12/12 |
| WebGL 2 | 10 | 10 | 0.230 | 0.232 | 0.015 | 7/12 |
| WebGL 2 | 100 | 10 | 1.369 | 1.754 | 0.384 | 10/12 |
| WebGL 2 | 1000 | 10 | 2.169 | 3.144 | 0.830 | 11/12 |
| WebGL 2 | 1000 | 1000 | 2.742 | 3.236 | 0.497 | 11/12 |

The test used identical boxes on a 40 × 25 grid, a fixed 64 × 32 HDR map
and a moving camera at 1022 × 768 in offline headless Chrome 159 on an M4 Pro.
Each configuration ran in three fresh browsers. After 90 warmup frames,
each browser ran four blocks per variant in varying order, discarding six
frames and timing 30 per block. Each column reports the median of the 12
block medians. Differences pair the same camera poses within a block.
The CSV includes a repeat of the standard renderer and a node material
with ordinary scene lighting as controls. The 100-mesh WebGL 2 differences
ranged from −1.03 to +0.97 ms, so the exact magnitude is uncertain.

With Three.js 0.188.0, full refreshes rose from one per frame to one plus
the mesh count only when the material held the environment node. Buffer
uploads stayed at two per frame. All variants drew once per mesh plus one
extra draw. All 216 RGB comparisons matched across three camera poses.
Moving the camera and removing the environment each changed the image.

This test excludes the Kern frame step, GPU timing and palette switches.

### Static instances

For repeated geometry, batch by material first. In a [paired rerun](instancing-m4-pro.csv)
with the same 1,000 boxes and ten materials, ten static batches reduced
draws and full refreshes with the shared node from 1,001 to 11. Both totals
include one extra draw. Standard materials still needed one full refresh.
All variants made two buffer uploads per camera frame.

| Layout | WebGPU paired increase | WebGL 2 paired increase | Slower blocks per backend |
|---|---:|---:|---:|
| Separate meshes | 0.871 ms | 0.848 ms | 12/12 |
| Ten batches | 0.068 ms | 0.019 ms | 7/12 |

Each browser ran both layouts using the camera protocol above. With ten
draws for the boxes, the shared node's overhead fell within the variation
seen when repeating the standard renderer. Draw count was a better predictor
than box count here. This test left instance transforms fixed.

All 108 within-layout RGB comparisons matched exactly. Switching layouts
changed at most 21 of 784,896 pixels per image, with the largest differences
at high-contrast edges.

### Moving instances

Updating all 1,000 transforms in ten batches kept draw calls at 11 on
both backends. Each batch uploaded 6,400 bytes of matrices per frame.
Updating the matrices also triggered full refreshes with standard materials,
so both material paths now had 11 full refreshes. The shared node added
no consistent overhead. All 54 moving images matched fresh renders at the
same poses.

The [paired block medians](motion-m4-pro.csv) measure moving minus stationary
boxes in microseconds, with the camera moving in both cases. The last two
columns compare materials and a repeat run within the moving layout.

| Standard material | Protocol | Apply | Render | Total in bursts | Total at display cadence |
|---|---:|---:|---:|---:|---:|
| WebGPU | 102 | 131 | 31 | 265 | 254 |
| WebGL 2 | 96 | 131 | 19 | 247 | 806 |

The phase columns use bursts of 20 consecutive frames. Totals are paired
independently. Display-paced results varied more, especially on WebGL 2
where launch medians ranged from 439 to 989 µs. A separate instrumented
pass attributed about 95 µs per frame to recomputing batch bounding boxes.

Unlike the camera-only tests, this run includes staging, validating and
committing wire records. JavaScript prepared the records outside the timer.
The measurements exclude Kern transform generation, Wasm calls, the session
loop and GPU time. All batches were unparented.

### Computing batch boxes on demand

The moving measurements above predate the switch to on-demand bounding
boxes. In a paired follow-up on the same 1,000 moving boxes, the host kept
the sphere update and cleared the box on each edit. With standard materials,
median time in `view.apply` fell from 134 to 49 µs on WebGPU and from
132 to 39 µs on WebGL 2. The paired median savings across protocol, apply
and render were 80 and 91 µs respectively.

Each backend ran three Chrome launches with four paired blocks per launch
and a duplicate comparison. All 48 blocks favored on-demand boxes in
20-frame bursts. Individual display-paced frames were too noisy to estimate
the total savings. Querying a box after every edit brings back the scan.

### Metropolis with the Kern wasm32 producer

The [Metropolis run](metropolis-bounds-m4-pro.csv) compared both box policies
with the same Wasm module at 1× speed. Six car batches updated 6,144 instances
every running frame. On simulation ticks three signal batches brought that
to 7,296. Both paths sustained 60 Hz on the M4 Pro in headless Chrome 159.

| Backend | Apply savings in bursts | Host CPU savings at 60 Hz | Faster paced pairs |
|---|---:|---:|---:|
| WebGPU | 0.534 ms | 0.552 ms | 27/30 |
| WebGL 2 | 0.532 ms | 0.530 ms | 30/30 |

Each CSV row contains means for two blocks per policy in alternating
order. Across three launches per backend, all 72 burst pairs per backend
favored on-demand boxes for apply. Savings are medians of paired differences.
Host CPU includes the Wasm step, updates and render submission. GPU time
was outside the measurement.

Of 20 camera and simulation views per backend, all WebGL 2 images and 19
WebGPU images matched exactly. Two pixels differed by one level out of 255
in the remaining WebGPU view, within the variation seen on repeat renders.
Simulation digests, draw counts, spheres, final boxes and picks matched.
The pick grid covered 360 points in each of 15 views per backend.

### Metropolis after the matrix decoder change

The [decoder comparison](metropolis-decoder-m4-pro.csv) used the same
release wasm32 module with the host at `7892d362` and its parent. Both
already computed boxes on demand. Offline headless Chrome 159 ran at
1440 × 900 on an M4 Pro with a fixed 1/60 s simulation step.

| Backend | Stage saving | Update + submit saving | Page main-thread saving | Faster main-thread pairs |
|---|---:|---:|---:|---:|
| WebGPU | 0.754 ms | 0.500 ms | 0.491 ms | 15/18 |
| WebGL 2 | 0.439 ms | 0.410 ms | 0.370 ms | 18/18 |

Each row in the CSV averages 48 frames. Three launches interleaved six
cycles of old, new and a second old page (`ctl`) per backend. Savings
are median paired differences per frame. The columns overlap. Staging
includes validation and summary decoding, and the page thread includes
UI work. WebGPU main-thread differences ranged from −0.35 to +1.76 ms.
These measurements do not establish a GPU or power saving.

Frame intervals stayed at a median of 16.665 ms on both backends. Every
timed simulation digest matched. Pixels, matrices, spheres and summaries
matched at all 19 checkpoints per backend, including a bridge closure,
overlay, speed change and camera move.

## What is checked

Both pool modes passed on both backends. The run fails otherwise.

- **Pictures.** The saved run covers 32 states. The current check adds three
  more by hiding half the meshes across four map changes, then comparing
  the first frame after they reappear and two further frames. Real clicks
  cycle the palettes twice. Separate checks change just the map or a single
  component of one texel.
- **Rounding.** Repeated WebGPU runs occasionally differed by up to two
  levels out of 255 in up to 30 RGB components. A comparison allows at most
  32 changed components across the entire image, each by at most two levels.
  The single-component map change must exceed that same tolerance.
- **Lifetime.** Ten new maps in a row do not raise memory above three maps. One
  that was pushed out is filtered again and looks as before. Removing the
  environment frees the pool, and disposing of the host leaves no texture.
- **A lost renderer.** The host's recovery path brings back the same picture.
  Kept maps are filtered again for the new renderer when they are next used.

The mode `?reuse=unmarked` leaves the trick out, and its wrong pictures are printed
but allowed. Copies broken on purpose were refused: a pool that was not
disposed, one without a limit, and a comparison that stopped early.

## Limits

- Recovery was started by calling the host. No device was really lost.
- The GPU timer is for WebGPU only, for the reason given in
  `bench/scene/environment`. The GPU's clock speed varies with load, so 20 ms is
  not a constant. That benchmark measured 20.9 ms for the map alone.
- Nothing was shown on a display, so late frames were inferred and not seen.
- One fast desktop and one browser. Phones and Safari were not tried.
