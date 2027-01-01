# Building the picking tree while the city is drawn

[The browser benchmark](../browser/README.md) built the picking tree of the
[City Block Study](../../../examples/web-graphics/block-study/README.md) in a
Web Worker, on a page that drew next to nothing. This repeats it on the demo's
own page while the demo flies around the city, in WebGPU and in WebGL 2.

**The hand-back does not show.** In 16 runs with a worker, none of the 283 gaps
between frames was late, and the longest was 18.7 ms. The city alone reached
18.8 ms. Building on the main thread froze the city once in every run, for 265
to 302 ms. Starting the worker and posting the mesh took the page 1.8 to 8 ms,
and taking the tree 1.9 to 3.7 ms, each in a different frame. The demo's own
step and draw took the main thread 0.2 to 1.9 ms of a usual frame, so there was
room. Every answer is the same to the bit.

It needs what [../browser](../browser/README.md) needs, and uses no network and
no server:

```sh
npm --prefix examples/web-graphics ci                # once
python3 bench/bvh/rendered/rendered.py --smoke       # answers and drawing, about 20 seconds
python3 bench/bvh/rendered/rendered.py               # about a minute and a half
python3 -m unittest discover bench/bvh/rendered
```

`-o FILE` keeps the samples as JSON, `--show FILE` prints its tables again,
`--turns` changes the number of samples and `--kern PATH` uses another
compiler. The results below took `--turns 8`, about five minutes. Run nothing
else meanwhile.

## What runs

| Arrangement | While the city is drawn |
| --- | --- |
| City alone | nothing else, for 300 ms |
| Same thread | the main thread builds the tree and picks |
| Worker, hand-back | a worker builds from a copy of the mesh and transfers the tree; the main thread copies it into its own module and picks |

[weave.mjs](weave.mjs) makes the page from two that exist. One is the demo's
`scene-test.html`, built by the web graphics host's own script. The other is
the page of ../browser, with its worker. They share a document, a main thread
and its animation frames. Nothing in the demo, the host or ../browser is
changed. [city.mjs](city.mjs) waits for 120 drawn frames, then lets the
`measure` of ../browser work as it always does, and watches the demo meanwhile.
Each sample is a fresh headless Chrome with a 1440 x 900 page, started by
[../browser/chrome.mjs](../browser/chrome.mjs). Samples run one at a time and
the six kinds take turns.

## What is measured

- **Gaps** are between the starts of two callbacks in a row that run right
  after the demo's own in each frame, so each spans one whole step and draw.
  They go from the last frame before the work to the first after the first
  answer, or after 300 ms for the city alone. The work starts just after a draw.
- **Just before** is 60 gaps of the same page, with the city drawn and nothing
  else going on.
- A **late** frame comes after more than 1.5 usual gaps.
- The gaps of a hand-back run have three parts: the first one, in which the
  page starts the worker and posts the mesh; those **while the worker builds**;
  and those **with the hand-back**, from when the worker sends the tree until
  the first answer.
- **Tree ready** and **first answer** are those of ../browser.
- **Step and draw** is the demo's own measurement: its Kern step, the scene's
  update and Three.js' `render`, as the median frame of each run. It has no
  time of the graphics processor.

## What is checked

A run counts only if the city was really drawn and really picked. Each Chrome
must show:

- **The renderer.** The canvas' context is a `GPUCanvasContext` or a
  `WebGL2RenderingContext`, as asked, and the page's header names it. The
  device is no software or fallback one. Here it was `apple metal-3` and
  `ANGLE Metal Renderer: Apple M4 Pro`.
- **Every frame.** From before the idle gaps to after the last timed query the
  demo rendered exactly once in every animation frame, and Three.js submitted
  at least 100,000 triangles each time. It was in fact all 211,774 of the city,
  and one that puts the picture on the canvas.
- **The picture.** The canvas is read back before and after. At least 30% must
  be opaque, with 1,000 colors or more, and the two must differ, as the camera
  flies. About 56% was, with about 12,000.
- **The picks.** The tree and the answers to all 55,936 rays on both sides
  equal the native ones byte for byte, and so do 8,192 asked one at a time, all
  as in ../browser. Then 360 rays through the picture on the screen, by that
  tree, must find the same node and instance as the demo's own pick, which is
  Three.js' raycaster on the meshes being drawn. About 200 of them hit
  something.

Any failure stops the run with exit status 1. Pages that were broken on purpose
were refused: a city paused halfway, hidden meshes, the other backend, and a
tree with some nodes erased.

## Results

On an Apple M4 Pro, macOS arm64, Homebrew Clang 23.1.8 and headless Chrome
159.0.8154.113, with 8 processes of each kind. **The machine was busy**, with a
one-minute load of 6 to 21 on 14 cores. Cells are medians of the runs, with the
range in brackets.

| WebGPU | City alone | Same thread | Worker, hand-back |
| --- | ---: | ---: | ---: |
| longest gap | 18.1 ms (16.8 ms to 18.7 ms) | 283 ms (265 ms to 302 ms) | 17.6 ms (16.9 ms to 18.6 ms) |
| longest of 60 gaps just before | 18.2 ms (16.9 ms to 19.1 ms) | 18.3 ms (17.4 ms to 20 ms) | 18.6 ms (16.8 ms to 19.1 ms) |
| usual gap just before | 16.7 ms (16.6 ms to 16.7 ms) | 16.7 ms (16.6 ms to 16.7 ms) | 16.7 ms (16.6 ms to 16.7 ms) |
| late frames, all runs | 0 of 147 | 8 of 8 | 0 of 146 |
| late frames just before, all runs | 0 of 480 | 0 of 480 | 0 of 480 |
| gap with the worker's start and the mesh |  |  | 15.8 ms (14.8 ms to 17 ms) |
| longest gap while the worker builds |  |  | 17.5 ms (16.8 ms to 18.6 ms) |
| longest gap with the hand-back |  |  | 16.8 ms (16.5 ms to 16.9 ms) |
| tree ready |  | 281 ms (264 ms to 298 ms) | 295 ms (275 ms to 342 ms) |
| first answer |  | 281 ms (265 ms to 299 ms) | 295 ms (275 ms to 343 ms) |
| build alone |  | 278 ms (263 ms to 294 ms) | 280 ms (266 ms to 322 ms) |
| main thread: start the worker, post the mesh |  |  | 2.2 ms (1.9 ms to 8 ms) |
| main thread: open a module, copy the tree in |  |  | 2.05 ms (1.9 ms to 3.7 ms) |
| main thread: the demo's step and draw, a frame | 300 µs (200 µs to 1.4 ms) | 400 µs (200 µs to 1.8 ms) | 400 µs (200 µs to 600 µs) |

| WebGL 2 | City alone | Same thread | Worker, hand-back |
| --- | ---: | ---: | ---: |
| longest gap | 18.3 ms (16.8 ms to 18.8 ms) | 276 ms (268 ms to 296 ms) | 18.2 ms (17 ms to 18.7 ms) |
| longest of 60 gaps just before | 18.6 ms (16.8 ms to 20.5 ms) | 18.7 ms (18.2 ms to 19.2 ms) | 18.6 ms (17.6 ms to 19.8 ms) |
| usual gap just before | 16.7 ms (16.7 ms to 16.7 ms) | 16.7 ms (16.6 ms to 16.7 ms) | 16.7 ms (16.5 ms to 16.7 ms) |
| late frames, all runs | 0 of 149 | 8 of 8 | 0 of 137 |
| late frames just before, all runs | 0 of 480 | 0 of 480 | 0 of 480 |
| gap with the worker's start and the mesh |  |  | 16.7 ms (14.3 ms to 17.9 ms) |
| longest gap while the worker builds |  |  | 18.2 ms (16.9 ms to 18.7 ms) |
| longest gap with the hand-back |  |  | 16.8 ms (15.1 ms to 18.7 ms) |
| tree ready |  | 275 ms (266 ms to 294 ms) | 277 ms (274 ms to 293 ms) |
| first answer |  | 276 ms (267 ms to 295 ms) | 278 ms (274 ms to 294 ms) |
| build alone |  | 274 ms (265 ms to 289 ms) | 268 ms (264 ms to 276 ms) |
| main thread: start the worker, post the mesh |  |  | 1.9 ms (1.8 ms to 5.4 ms) |
| main thread: open a module, copy the tree in |  |  | 2.1 ms (2 ms to 2.4 ms) |
| main thread: the demo's step and draw, a frame | 400 µs (200 µs to 1.9 ms) | 350 µs (300 µs to 1.9 ms) | 350 µs (200 µs to 700 µs) |

[Every sample](m4-pro.json)

- **Drawing changes little.** Both backends give the same picture as the empty
  page of ../browser: one freeze of a whole build, or nothing.
- **The two costs of a hand-back fall into different frames**, about 16 frames
  apart, so they do not add up.
- **The worst post took 8 ms.** That is half a frame at 60 Hz. It fits here
  because the demo needs little of the main thread. A page that already needs
  more than about 8 ms could miss a frame there, and so could one at 120 Hz.
- **Do not rank the builds.** The ranges of *tree ready* overlap.

## Limits

- **Headless desktop Chrome, at 60 Hz, on one fast machine.** No window,
  display, Safari, Firefox, phone or 120 Hz screen was measured.
- **A gap is between callbacks, not between pictures on a screen.** That every
  frame was submitted is checked, and that the canvas holds the city before and
  after. When the graphics processor finished each frame was not measured.
- **The city was already flying.** Its first second, when the demo sets up its
  scene, uploads it and compiles shaders, is left out. A tree built then
  would compete with that work.
- **The mesh is taken as given**, in buffers of its own. Collecting it from the
  demo's scene is main-thread work that is not included.
- **No visitor.** Nobody drags, and no pick changes the city's colors during
  the build.
- **No late frame in 283 is not never.** About 1 in 100 could still be late
  without showing in so many, and the hand-back itself was seen only 16 times.
- The clock has steps of 0.1 ms, and the other
  [limits of ../browser](../browser/README.md#limits) hold as well.
