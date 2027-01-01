# Building the picking tree while the city starts

[The benchmark before this](../rendered/README.md) built the picking tree of
the [City Block Study](../../../examples/web-graphics/block-study/README.md)
in a worker while the city was already flying. This does it while the demo
itself starts: it opens the page, runs the demo's script, and draws the first
frame. It asks when to begin.

**Begin after the second draw.** The first frame is long anyway, about 130 ms
in WebGPU and 146 ms in WebGL 2. Work that begins before the second draw falls
into it and adds 5 to 10 ms. One frame later the same work has a gap to itself
and fits: that gap was 17.3 ms at most, and the first frame took what it takes
without a tree. The tree answers about 290 ms after the first draw either way.
Every first pick was right.

It needs what [../browser](../browser/README.md) needs, and uses no network and
no server:

```sh
npm --prefix examples/web-graphics ci              # once
python3 bench/bvh/startup/startup.py --smoke       # answers and drawing, about 20 seconds
python3 bench/bvh/startup/startup.py               # about a minute and a half
python3 -m unittest discover bench/bvh/startup
```

`-o`, `--show`, `--turns` and `--kern` work as in ../rendered. The results
below took `--turns 8`, about six minutes. Run nothing else meanwhile.

## What is compared

| Arrangement | Start the worker | Collect the mesh and post it |
| --- | --- | --- |
| City alone | never | never |
| At once | before the demo's script | inside the first frame, before its draw: the earliest there is a mesh |
| After the first draw | in the first task after that draw | in the same task |
| After the second draw | in the first task after that draw | in the same task |

The worker is [../worker/worker.mjs](../worker/worker.mjs). It transfers the
tree back, and the main thread copies it into a module of its own and picks at
once. The mesh is transferred too, as nobody else needs it.

Each sample is the demo's own test page in a fresh headless Chrome.
[bundle.mjs](bundle.mjs) only adds to that page, in front of the demo's script.
[startup.mjs](startup.mjs) waits for the script to set `window.host`, which the
test page does, and wraps the first `view.apply`. [chrome.mjs](chrome.mjs) does
nothing to the page until its start is over. The demo, the host and the earlier
benchmarks are unchanged.

## What is measured

- **Gaps** are between the starts of two callbacks in a row that run before the
  demo's own in each frame, so each spans one step and draw.
- **After that** covers at least a second. A **late** frame comes after more
  than 1.5 usual gaps.
- **Less the city alone** takes away the city alone of the same turn. Starting
  Chrome varies more than the arrangements do, so look at the gaps first.
- **Collect the mesh** is [collect.mjs](collect.mjs). It moves every instance to
  world space, 434,542 corners in 64-bit numbers, and notes whose each triangle
  is. ../rendered left this out.
- **Times of first draws and picks** count from opening the page.
- **The demo's own pick** is `view.pick`, which uses Three.js. It is called
  after the start, when no frame is timed. The city alone is asked at a later
  place in the flight, so do not compare the columns of these two rows.

## What is checked

Everything that ../rendered checks of the renderer, the frames and the picture,
here from the first draw on. The tree and all answers are the native ones byte
for byte, which also shows that the collected mesh is right. And:

- **The first pick**, at the middle of the picture, finds the node and instance
  of the demo's own pick from the same camera.
- **360 picks** all over the picture from that camera do, too.
- **Ties are proven.** In places two nodes of the city coincide and rounding
  picks one, as [../block](../block/README.md#the-same-picks-in-threejs) found.
  Another node passes only if a third test, [depth.mjs](depth.mjs), puts both
  within 1e-9 of the tree's depth. That was needed for 1 of 17,328 picks.

Pages that were broken on purpose were refused: a mesh moved by 1e-9, a wrong
node, a wrong instance, hidden meshes, and a city paused after its first
frames.

## Results

These timings use the scene view from before HDR environment support
(`49fffa88`). City Block Study sends no environment records. The smoke run
also passed with the HDR host. The recorded timings remain tied to the
source hashes in [m4-pro.json](m4-pro.json).

On an Apple M4 Pro, macOS arm64, and headless Chrome 159.0.8154.113, with 8 starts of
each kind. **The machine was busy**, with a one-minute load of 12 to 30 on 14
cores. Cells are medians, with the range in brackets.

| WebGPU | City alone | At once | After the first draw | After the second draw |
| --- | ---: | ---: | ---: | ---: |
| first draw submitted | 202 ms (186 ms to 227 ms) | 212 ms (200 ms to 245 ms) | 210 ms (194 ms to 236 ms) | 198 ms (180 ms to 219 ms) |
| the same, less the city alone |  | +8.5 ms (-8.2 ms to +23.6 ms) | +11.4 ms (-32.4 ms to +31.6 ms) | -5.0 ms (-46.5 ms to +20.7 ms) |
| graphics processor done with it | 213 ms (196 ms to 238 ms) | 223 ms (210 ms to 253 ms) | 225 ms (205 ms to 249 ms) | 209 ms (192 ms to 231 ms) |
| gap with the first draw | 129 ms (128 ms to 142 ms) | 138 ms (132 ms to 142 ms) | 140 ms (134 ms to 172 ms) | 132 ms (129 ms to 138 ms) |
| the same, less the city alone |  | +8.2 ms (-0.2 ms to +11.9 ms) | +10.0 ms (-1.9 ms to +42.9 ms) | +1.0 ms (-6.5 ms to +10.7 ms) |
| longest gap after that | 18.6 ms (17.4 ms to 26.3 ms) | 18.7 ms (16.8 ms to 19.2 ms) | 18.5 ms (16.9 ms to 18.6 ms) | 18.7 ms (17 ms to 21.6 ms) |
| late frames after that, all runs | 1 of 504 | 0 of 504 | 0 of 501 | 0 of 502 |
| gap with the mesh |  | 138 ms (132 ms to 142 ms) | 140 ms (134 ms to 172 ms) | 11 ms (9.5 ms to 17.3 ms) |
| gap with the hand-back |  | 17.1 ms (16.5 ms to 19.2 ms) | 16.7 ms (16.2 ms to 18.4 ms) | 16.7 ms (16.6 ms to 18.6 ms) |
| main thread: start the worker |  | 350 µs (200 µs to 9.6 ms) | 400 µs (300 µs to 29.4 ms) | 400 µs (300 µs to 500 µs) |
| main thread: collect the mesh |  | 5.4 ms (5.2 ms to 7.2 ms) | 6.55 ms (5.7 ms to 7.2 ms) | 6.45 ms (5.7 ms to 6.8 ms) |
| main thread: decode the module, post both |  | 1.3 ms (1.2 ms to 1.5 ms) | 1.55 ms (1.3 ms to 1.7 ms) | 1.5 ms (1.2 ms to 1.7 ms) |
| main thread: open a module, copy the tree in |  | 2.1 ms (2 ms to 2.4 ms) | 2.2 ms (2.1 ms to 2.4 ms) | 2.15 ms (2.1 ms to 2.4 ms) |
| main thread: first pick |  | 300 µs (200 µs to 500 µs) | 300 µs (300 µs to 400 µs) | 300 µs (200 µs to 400 µs) |
| main thread: all five |  | 9.8 ms (9.3 ms to 20.5 ms) | 10.9 ms (10 ms to 40.2 ms) | 10.8 ms (10.2 ms to 11.4 ms) |
| from the post until the worker has the mesh |  | 100 µs (0 ns to 29.9 ms) | 4.5 ms (3.5 ms to 10.1 ms) | 2.9 ms (1.6 ms to 3.2 ms) |
| worker: build alone |  | 272 ms (268 ms to 320 ms) | 274 ms (267 ms to 298 ms) | 274 ms (268 ms to 287 ms) |
| first pick answered |  | 462 ms (446 ms to 572 ms) | 507 ms (480 ms to 549 ms) | 493 ms (470 ms to 517 ms) |
| the same, after the first draw |  | 249 ms (245 ms to 328 ms) | 294 ms (286 ms to 349 ms) | 292 ms (287 ms to 307 ms) |
| the demo's own pick, first call | 7.6 ms (7.5 ms to 7.8 ms) | 6.5 ms (6.3 ms to 7 ms) | 6.35 ms (6.1 ms to 6.6 ms) | 6.45 ms (6.2 ms to 6.6 ms) |
| the demo's own pick, later calls | 5.1 ms (5 ms to 6.2 ms) | 4.05 ms (3.8 ms to 4.9 ms) | 4.2 ms (3.8 ms to 4.6 ms) | 4.1 ms (3.7 ms to 4.2 ms) |

| WebGL 2 | City alone | At once | After the first draw | After the second draw |
| --- | ---: | ---: | ---: | ---: |
| first draw submitted | 208 ms (193 ms to 224 ms) | 212 ms (206 ms to 223 ms) | 203 ms (196 ms to 230 ms) | 204 ms (193 ms to 234 ms) |
| the same, less the city alone |  | +5.8 ms (-13.8 ms to +23.1 ms) | +0.2 ms (-14.6 ms to +23.4 ms) | +0.8 ms (-17.0 ms to +9.3 ms) |
| graphics processor done with it | 212 ms (197 ms to 228 ms) | 216 ms (210 ms to 227 ms) | 215 ms (209 ms to 250 ms) | 217 ms (205 ms to 246 ms) |
| gap with the first draw | 146 ms (138 ms to 154 ms) | 151 ms (142 ms to 160 ms) | 150 ms (144 ms to 173 ms) | 146 ms (132 ms to 149 ms) |
| the same, less the city alone |  | +6.2 ms (-5.3 ms to +10.6 ms) | +4.9 ms (-10.4 ms to +29.3 ms) | -0.4 ms (-15.3 ms to +10.1 ms) |
| longest gap after that | 18.1 ms (17.2 ms to 19.1 ms) | 18.6 ms (17 ms to 26.2 ms) | 18.5 ms (16.8 ms to 24.1 ms) | 18.3 ms (16.8 ms to 19.2 ms) |
| late frames after that, all runs | 0 of 502 | 1 of 504 | 0 of 502 | 0 of 504 |
| gap with the mesh |  | 151 ms (142 ms to 160 ms) | 150 ms (144 ms to 173 ms) | 10.8 ms (10 ms to 14.4 ms) |
| gap with the hand-back |  | 16.6 ms (16.3 ms to 18.1 ms) | 17.6 ms (16.2 ms to 18.8 ms) | 17 ms (14.9 ms to 19.2 ms) |
| main thread: start the worker |  | 400 µs (200 µs to 1.8 ms) | 850 µs (400 µs to 8.4 ms) | 400 µs (300 µs to 700 µs) |
| main thread: collect the mesh |  | 5.4 ms (5.3 ms to 6.2 ms) | 6.7 ms (6.4 ms to 7.6 ms) | 6.7 ms (5.8 ms to 7.3 ms) |
| main thread: decode the module, post both |  | 1.35 ms (1.3 ms to 1.6 ms) | 1.5 ms (1.2 ms to 1.7 ms) | 1.35 ms (1.3 ms to 1.5 ms) |
| main thread: open a module, copy the tree in |  | 2.1 ms (2 ms to 2.2 ms) | 2.15 ms (2.1 ms to 2.3 ms) | 2.1 ms (1.9 ms to 2.2 ms) |
| main thread: first pick |  | 350 µs (300 µs to 400 µs) | 300 µs (200 µs to 400 µs) | 300 µs (300 µs to 400 µs) |
| main thread: all five |  | 9.65 ms (9.4 ms to 11.1 ms) | 11.3 ms (10.7 ms to 19.8 ms) | 10.8 ms (9.8 ms to 11.5 ms) |
| from the post until the worker has the mesh |  | 39.5 ms (37.9 ms to 41.5 ms) | 4.8 ms (3.6 ms to 18.8 ms) | 3.2 ms (2.1 ms to 3.3 ms) |
| worker: build alone |  | 271 ms (264 ms to 280 ms) | 271 ms (268 ms to 334 ms) | 271 ms (266 ms to 281 ms) |
| first pick answered |  | 493 ms (486 ms to 510 ms) | 493 ms (488 ms to 609 ms) | 500 ms (483 ms to 525 ms) |
| the same, after the first draw |  | 281 ms (274 ms to 290 ms) | 292 ms (286 ms to 379 ms) | 292 ms (286 ms to 302 ms) |
| the demo's own pick, first call | 7.8 ms (7.4 ms to 10.7 ms) | 6.15 ms (6.1 ms to 6.7 ms) | 6.25 ms (6.1 ms to 6.8 ms) | 6.6 ms (5.9 ms to 9.6 ms) |
| the demo's own pick, later calls | 5.1 ms (5 ms to 5.7 ms) | 4.1 ms (3.9 ms to 4.3 ms) | 4.15 ms (3.8 ms to 4.4 ms) | 4.35 ms (4 ms to 5 ms) |

[Every sample](m4-pro.json)

- **Starting the worker early gains little.** A worker from a Blob is not ready
  until the main thread lets it: 40 ms in WebGPU, and in WebGL 2 about 190 ms,
  after the first draw. There the mesh then waited 40 ms. At best the first pick
  came about 45 ms sooner.
- **The first task after a draw is not the next frame.** After a frame of over
  100 ms the next one is due, but the task ran first, so it made the same gap
  longer.
- **The build is not felt.** 2 of 4,023 gaps after the first were late, one
  of them with the city alone. None held the mesh or the hand-back.
- **The worst start of a worker took 29 ms**, right after the first draw. After
  the second draw the worst was 0.7 ms. With 16 starts of each that may be luck.

## For the demo

This is a recommendation. Nothing of it is in the demo.

**With clicks alone the demo does not need the tree.** Its own pick takes 6 to
11 ms the first time and 4 to 6 ms after that, once for each click, and that
fits into a frame. The tree costs about 11 ms of the main thread, 270 ms of
another core and 29 MB of memory for as long as the page lives. It pays when
the demo picks in every frame, as for a highlight under the pointer, or when the
city grows.

If it goes in:

1. **Begin in the first task after the second draw**: start the worker, collect
   the mesh, and transfer it.
2. **Keep `view.pick` until the tree is there**, and for good if the worker
   fails. A visitor can then click from the first frame on and never waits.
3. **Take the tree in the worker's message**, which took 2 ms, and terminate
   the worker.
4. **Pick fronts only and keep the host's depth limits.** `view.pick` cuts at
   the camera's near and far planes. The module used here has no such limits, so
   it needs them first. From inside or right at a wall the two differ.
5. **Drop the tree when a record moves, adds or removes geometry.** Material
   records, which are all that a click changes here, keep it valid.
   collect.mjs refuses groups, transforms and models.
6. **Accept ties**, or settle them by the lowest ID as the host does.

## Limits

- **Headless desktop Chrome, at 60 Hz, on one fast machine.** On a slow one
  collecting the mesh might not fit into a frame. It could then be split, or done
  in the worker from copies of the demo's buffers. Neither was tried.
- **A gap is between callbacks, not between pictures on a screen.**
- **The page is a file**, so nothing is loaded from a network, and the cost of a
  larger page is not shown. Every page holds the picking module, the city alone too.
- **Nobody clicked.** The first pick is asked by the page as soon as the tree is
  there. Real pointer events and picks before that were not tried.
- **Two renderers were asked for by name.** The choice by itself, `auto`, was not run.
- Few late frames in 500 do not show that there are never more.
