# The offline Wildlife page in Chrome

From the repository root, with Chrome, Go, Clang with a WebAssembly backend,
`wasm-ld` and the
[web graphics](../../../examples/web-graphics/package.json) dependencies installed:

```sh
node --test tests/skeletal-animation/wildlife-demo/*.test.mjs
```

The test builds the [demo](../../../examples/web-graphics/direct/wildlife-demo/README.md)
and opens `dist/web-graphics/direct/wildlife.html` from disk, without a network.
`KERN` and `CHROME_BIN` choose a compiler and a browser. It needs a GPU with
WebGPU and WebGL 2 that qualifies for PAL1.

## What it checks

- **Modes.** CPU and PAL1 start with no renderer query, `auto`, `webgpu` and
  `webgl2`. The canvas itself must be bound to the expected API, and a forced
  WebGL 2 page must not ask for a WebGPU adapter. The page requests nothing.
- **Builds.** CPU and PAL1 show the same picture. While the doe walks, the largest
  upload that is not a uniform is the 1,392-byte palette for PAL1 and much more
  for CPU.
- **Pause.** A paused page draws no frames, but orbit, zoom, reset and replay work.
  With a zero-size stage, a queued replay waits for resize without requesting more
  frames. The restored picture must match the first pose.
- **Reduced motion.** The page starts paused, and pauses when the setting turns on.
  Play still works, and turning the setting off starts nothing.
- **Picks after an orbit.** Taps are real mouse clicks. The expected part comes from
  the picture: the test leaves one part of the doe out of the color pass, and the
  pixels that change are that part. Two taps are at points where the view before
  the orbit would give the wrong answer.
- **Loss while paused.** The page recovers without input, keeps the pose and the
  orbit, stays paused, and then takes taps, drags and Play on its new canvas.
- **Loss while walking.** [walk-loss.test.mjs](walk-loss.test.mjs) builds in a
  temporary directory and steps the animation clock. A loss between frames or
  after commit resumes the last committed pose. PAL1 restarts when interrupted
  before commit. CPU commits before its first GPU call. Screenshots must match
  an uninterrupted walk at recovery and 20 steps later.
- **Teardown.** A synthetic non-persisted pagehide interrupts WebGPU replacement.
  The late device must report destruction on both builds.
- **Fallback.** Auto moves to WebGL 2 without WebGPU, or after a second loss, and the
  third loss stops the page. A forced renderer never switches. PAL1 falls back to
  the CPU build if the GPU lacks its limits.

[instrument.mjs](instrument.mjs) wraps browser calls before the page loads, and
[pixels.mjs](pixels.mjs) compares screenshots. The demo has no test code of its own.

## Limits

- Headless desktop Chrome with a mouse, at one size and a pixel ratio of 1. Touch,
  pinch and other browsers are not covered.
- Losses come from `GPUDevice.destroy()` and `WEBGL_lose_context`, and missing
  features are simulated. A real driver reset may behave differently.
- Pictures count as equal if fewer than 20 pixels differ by more than 8 of 255.
  Picks within a pixel or more of an edge are skipped, and so are parts that
  do not show a large enough area.
