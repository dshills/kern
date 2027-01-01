# Wildlife, drawn directly

One HTML file that shows [Wildlife](../../wildlife/README.md) through the
[direct renderer](../README.md). It needs no server, network or package, and
contains no Three.js. It holds both wasm32 builds of the scene:

- **CPU**, the default. Kern bends the doe and sends her new vertices.
- **PAL1**, opt-in. Kern sends 29 joint transforms and the GPU bends her.

The [standard host](../../README.md) stays the default way to show Wildlife.

## Build

From the repository root, with Go, Clang with a WebAssembly backend,
`wasm-ld` and Node:

```sh
npm --prefix examples/web-graphics ci
node examples/web-graphics/direct/wildlife-demo/build.mjs
```

Set `KERN` to the absolute path of a compiler from this tree to skip building
one. Open `dist/web-graphics/direct/wildlife.html` from disk.
Pass `--out <directory>` to the build command to put the page and its
paired modules in a separate directory.

The build calls `build-scenes.mjs --wildlife-pair`, which compiles both modules
from one source snapshot. It stops if that option is missing.

## Use

- Tap the doe or choose **Replay** to start the walk again.
- Drag to orbit, scroll or pinch to zoom. **Reset view** restores the camera.
- **Pause** holds the picture. Orbit, zoom and replay still work. With reduced
  motion the page starts paused, and pauses if you turn that setting on.
- The panel names the renderer and build in use, and says why.

| Query | Effect |
| --- | --- |
| none | CPU build, WebGPU or else WebGL 2 |
| `?profile=PAL1` | PAL1 if this GPU qualifies, or else the CPU build with the reason |
| `?renderer=auto`, `webgpu` or `webgl2` | Chooses the API for either build |

Any other value is an error that the page shows.

## How it works

| File | Contents |
| --- | --- |
| [app.mjs](app.mjs) | Both engines, controls, frames and recovery |
| [view.mjs](view.mjs) | The camera that follows the doe, and picks |
| [page.html](page.html) | Layout and colors |
| [build.mjs](build.mjs) | Compiles the pair and packs the page |

**Selection.** [`selectWildlife`](../wildlife-selection.mjs) chooses the build
before any Wasm starts. Shadows are always on, since PAL1 is qualified with them.

**Camera.** Kern moves its camera only while the doe walks, and `palettePlayer`
draws and picks with that camera. So the page keeps the orbit relative to the
doe, adds her position, and replaces the camera of each finished frame. Kern
always receives the home view. Picks use the frame on show and its camera, and
not `player.pick`, which cannot see the orbit.

**Recovery.** After a loss the page opens a new renderer and shows the last
committed scene, for PAL1 through `palettePlayer.recover`. If the loss came
before a step was committed, PAL1 cannot keep its session and the walk starts
over. The second loss within ten seconds moves auto to WebGL 2. The third stops
the page. A paused page looks for a loss twice a second.

## Browser checks

After building, run the [Chrome suite](../../../../tests/skeletal-animation/wildlife-demo/README.md)
or the optional [Firefox runner](../../../../tests/skeletal-animation/direct-firefox/run.mjs)
from the repository root with the matching Playwright browser installed.

```sh
node --test tests/skeletal-animation/wildlife-demo/demo.test.mjs
node --test tests/skeletal-animation/wildlife-touch/touch.test.mjs
node tests/skeletal-animation/direct-firefox/run.mjs
```

## For tests

The page reports its state in `data-` attributes of `<html>`:

| Attribute | Values |
| --- | --- |
| `data-state` | `starting`, `playing`, `paused`, `recovering`, `stopped` |
| `data-profile` | `CPU` or `PAL1`, the build in use |
| `data-backend` | `webgpu` or `webgl2`, the API in use |
| `data-reason` | `default`, `requested` (PAL1 runs) or `fallback` (PAL1 could not start) |
| `data-frames` | Frames shown so far. It grows across recoveries. |
| `data-motion` | `walking` or `standing`, as of the last frame that took time |
| `data-pick` | Node ID of the last tap on the picture, 0 for a miss. The doe is 30 to 34. |
| `data-recoveries` | Completed recoveries. Absent before the first. |
| `data-recovered` | `resumed` or `restarted`, for the last recovery |

Attributes are absent until they have a value. Wait for `data-frames` before
reading the picture.

| Selector | Contents |
| --- | --- |
| `#stage canvas` | The picture. A recovery replaces this element. |
| `#play` | Button, **Pause** or **Play** |
| `#replay`, `#reset` | Buttons. Replay sends Kern a pick of node 30 and leaves `data-pick` alone. |
| `#motion` | **Walking** or **Standing still** |
| `#status` | The renderer and build in words |
| `#reason` | Why this build runs |
| `#fallback` | Why WebGPU did not start, or empty |
| `#recovery` | The last recovery, over the picture, or empty |
| `#error` | Why the page stopped. Hidden until then. |
| `nav a[data-key][data-value]` | Links for `profile` and `renderer`. `aria-current` marks the requested one. CPU has an empty value. |

A paused page with the same size and view draws the same pixels again. Hide
`#recovery` before comparing screenshots. To lose WebGL 2, call `loseContext()`
of `WEBGL_lose_context` on the canvas's `webgl2` context. To lose WebGPU, wrap
`GPUAdapter.prototype.requestDevice` before the page loads and destroy the last
device it returned.

## Limits

- Orbit and zoom need a pointer, as in the [other direct pages](../orbit.md).
- Zoom stops at 1.4 and 6 metres and the eye stays above the doe's chest height.
- Desktop Chrome and headless Firefox were tested. The touch suite uses
  Chrome emulation at 390 × 844 with 2× and 3× device pixel ratios.
  Safari and physical phones remain untested.
