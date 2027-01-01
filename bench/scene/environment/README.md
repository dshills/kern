# What a new HDR map costs Spline Flight

Each palette of [Spline Flight](../../../examples/web-graphics/spline-flight/README.md)
has its own 64 × 32 HDR map. This compares a frame that changes the palette with
one that only moves the camera, in the unmodified demo.

**Updating the map added 20.9 ms of GPU time on WebGPU.** Across both
backends, Chrome reported GPU completion after the next frame began for
all 72 palette changes measured with completion notifications. All 72
camera-only frames completed before the next callback. Keep the map stable
during flight and update it on a tap.

```sh
npm --prefix examples/web-graphics ci             # once
npm --prefix examples/web-graphics run spline-flight
node bench/scene/environment/bench.mjs --smoke    # rendering only, 15 seconds
node bench/scene/environment/bench.mjs            # and times, 50 seconds
```

Add `webgpu` or `webgl2` for one backend, `--pages N` for more samples and
`-o FILE.json` to keep them all. It uses installed Chrome, headless and offline,
with no server. Run nothing else meanwhile.

The [reuse experiment](../reuse/README.md) measures the time and memory
cost of keeping filtered maps when a palette returns.

## What is compared

| Frame | What happens |
| --- | --- |
| Camera only | The click misses. Kern sends 68 bytes |
| Palette, map withheld | Kern sends all 25,060 bytes and the host validates them, but its view does not get the map |
| Palette | The whole change |
| Map alone | A palette frame minus the frame with the map withheld in the same group of three |

Each is one frame of the flight, eight frames after the last, in every order
equally often. All get the same synthetic click. [page.mjs](page.mjs) wraps the
view and the renderer from outside, so no file of the demo or the host changes.

- **Main thread** measures elapsed time with `performance.now()` during the
  host callback. It includes waits and scheduling delays. Picking happens
  before the callback and is measured separately.
- **GPU timer** runs from the start of the frame's first pass to the end of its
  last. It has frames of its own, as timing may disturb them.
- **Frame start to GPU done** is when the page hears that the GPU has finished,
  counted from the start of the frame's callback.

## What is checked

The run fails if a frame is missing or wrong, and never because it is slow.

- The page header names the backend, and there are no errors.
- Every frame is drawn. The draw count must rise only on frames that filter a new map.
- Geometry is not sent again, and the number of GPU resources stays the same.
- With the camera still, the frame that changes the palette equals the next one,
  which filters nothing. Three changes bring back the first picture. Each
  palette looks different, and so does a palette without its map.

Copies broken on purpose were refused on both backends: a map that was never
filtered, hidden meshes, a pause in the flight, and a scene that lost its map.

## Results

Apple M4 Pro, macOS arm64, headless Chrome 159.0.8154.113, Three.js 0.188.0,
canvas of 1022 × 768 at revision `798cb949`. Two fresh pages for each backend.
**The machine was
busy**, with a one-minute load of 6 to 14 on 14 cores. Cells are medians in ms,
with the range in brackets.

| WebGPU | Camera only | Palette, map withheld | Palette | Map alone |
| --- | ---: | ---: | ---: | ---: |
| Main thread: Kern | 0.0 (0.0 to 0.2) | 0.3 (0.0 to 0.7) | 0.3 (0.0 to 0.6) | 0.0 (-0.5 to 0.3) |
| Main thread: validate the records | 0.0 (0.0 to 0.2) | 0.2 (0.0 to 0.8) | 0.2 (0.0 to 1.0) | -0.1 (-0.4 to 0.4) |
| Main thread: update the view | 0.0 (0.0 to 0.2) | 0.0 (0.0 to 0.2) | 0.1 (0.0 to 2.0) | 0.1 (-0.1 to 1.9) |
| Main thread: `renderer.render` | 0.8 (0.0 to 1.4) | 1.0 (0.1 to 1.6) | 3.2 (0.7 to 6.2) | 2.1 (-0.5 to 5.2) |
| Main thread: whole host frame | 1.1 (0.0 to 1.9) | 1.6 (0.3 to 3.3) | 3.9 (1.0 to 8.2) | 2.0 (-1.5 to 6.0) |
| GPU timer | 0.5 (0.2 to 0.6) | 0.5 (0.2 to 0.5) | 21.2 (18.7 to 29.2) | 20.9 (18.2 to 28.7) |
| frame start to GPU done | 3.9 (1.1 to 5.0) | 4.7 (1.5 to 6.0) | 28.1 (20.9 to 34.8) | 24.8 (16.8 to 32.1) |
| the same, next frame | 3.1 (1.0 to 3.8) | 2.8 (1.3 to 3.5) | 11.3 (4.3 to 19.1) | 9.5 (2.3 to 16.6) |
| frame start to next frame start | 16.7 (14.7 to 18.3) | 16.7 (14.8 to 18.6) | 16.6 (14.5 to 17.8) | -0.1 (-3.4 to 1.8) |

| WebGL 2 | Camera only | Palette, map withheld | Palette | Map alone |
| --- | ---: | ---: | ---: | ---: |
| Main thread: Kern | 0.0 (0.0 to 0.2) | 0.2 (0.0 to 0.7) | 0.3 (0.0 to 0.7) | 0.0 (-0.5 to 0.5) |
| Main thread: validate the records | 0.0 (0.0 to 0.2) | 0.1 (0.0 to 0.5) | 0.2 (0.0 to 0.6) | 0.1 (-0.3 to 0.4) |
| Main thread: update the view | 0.0 (0.0 to 0.1) | 0.0 (0.0 to 0.2) | 0.1 (0.0 to 0.2) | 0.0 (-0.1 to 0.2) |
| Main thread: `renderer.render` | 0.2 (0.0 to 1.0) | 0.3 (0.1 to 1.2) | 1.1 (0.4 to 3.7) | 0.8 (-0.4 to 3.2) |
| Main thread: whole host frame | 0.3 (0.1 to 1.5) | 0.6 (0.4 to 2.5) | 1.4 (0.7 to 5.1) | 0.9 (-1.5 to 3.9) |
| frame start to GPU done | 2.5 (1.4 to 6.0) | 3.0 (1.9 to 6.6) | 28.6 (27.1 to 31.0) | 25.3 (21.3 to 29.0) |
| the same, next frame | 2.4 (1.5 to 6.8) | 2.5 (1.3 to 5.4) | 12.5 (10.4 to 14.2) | 9.5 (5.9 to 12.0) |
| frame start to next frame start | 16.6 (14.6 to 18.3) | 16.6 (14.4 to 18.8) | 16.3 (14.5 to 18.0) | -0.1 (-3.1 to 3.3) |

[Every sample](m4-pro.json)

- **Callbacks do not show the delay.** They keep their pace of 16.7 ms while the
  GPU falls behind.
- **Almost all of it is filtering.** Three.js turns the map into a cube and blurs
  it for each roughness, 42 draws with up to 256 samples for each pixel.
- **A smaller map keeps the same filter resolution.** Three.js filters cubes of at least
  256 pixels a side. The largest map that the scene protocol allows, 256 × 128,
  needs no more. This comes from its source and was not timed.
- **The first change on each page** took 1.8 to 7.8 ms on the main thread.
  Chrome reported GPU completion after 26.3 to 35.0 ms. The demo already
  filtered its initial map during setup.
- **Picking** was timed separately at the center of the canvas. The first
  query took 2.6 to 3.2 ms and later queries had a median of 0.7 ms.
  Synthetic clicks use a fixed hit or miss to isolate the update.

## Limits

- **Update frequency matters.** This run spaces samples eight frames apart.
  It does not establish the cost of continuous changes.
- **WebGL 2 has no row for the GPU timer.** In trials it gave 39 to 60 ms for
  frames that were finished within 29 ms of their start. It seems to count
  overlapping work more than once.
- **The two backends report the end of GPU work differently**, by a promise and
  by a polled fence. Do not use small differences to rank them.
- **The page's clock has steps of 0.1 ms**, so the shortest main-thread timings are rough.
  Subtracting two such times can give less than zero.
- **Nothing was shown on a display.** A late GPU suggests a repeated frame, but
  what a screen shows was not measured.
- One fast desktop, one canvas size and one browser. Phones and Safari were not
  tried.
