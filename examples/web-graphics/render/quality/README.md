# Automatic resolution

Picks the drawing-buffer size for a canvas. The policy is in
[std/render](../../../../std/render.kern); [index.mjs](index.mjs) wraps it. Bundle with
`kernModules` from [../build.mjs](../build.mjs).

```js
import {createQuality} from '../render/quality/index.mjs';

const quality = createQuality(); // once
const {width, height} = quality.size(canvas.clientWidth, canvas.clientHeight,
  devicePixelRatio, 'balanced', 'webgpu'); // or 'webgl2'
renderer.setPixelRatio(1);
renderer.setSize(width, height, false); // leave the CSS size alone
```

Set the pixel ratio to 1, or the DPR is applied twice. Call `size` again when
the canvas, DPR, profile or backend changes. The module only computes a size:
it does not observe the canvas or measure frame times.

## `size(width, height, dpr, profile, backend)`

`width` and `height` are CSS pixels. Returns integer `{width, height}`.

| Profile | Most pixels per CSS pixel (per axis) | Phone budget | Larger screen budget |
| --- | ---: | ---: | ---: |
| `performance` | 1 | 0.6 MP | 2.07 MP (1080p) |
| `balanced` | 1.5 | 1.2 MP | 3.69 MP (1440p) |
| `cinematic` | 2 | 2.0 MP | 8.29 MP (4K) |
| `capture` | exactly 1 | none | none |

- A "phone" is any canvas whose shorter side is at most 600 CSS pixels.
- `webgl2` gets 75% of the budget.
- Neither side exceeds 4096, and no side is upscaled past native DPR.
- Both sides use one scale and round down, so aspect differs by under a pixel.
  Extreme aspect ratios are the exception: a side never drops below 1.
- `capture` ignores DPR and rounds the CSS size to the nearest pixel. It only
  shrinks if the long side exceeds 8192.
- A zero, negative or non-finite size gives 1 × 1. A bad DPR counts as 1.
  Unknown profile or backend names and non-number arguments throw `TypeError`.

## Limitations

- The budgets are reasonable defaults, not measurements from devices.
- The phone test only sees the canvas. A small embedded canvas on a desktop
  gets the phone budget, and tablets get the larger one. Resizing across the
  600 px line can change the resolution abruptly.
- The device's real texture limit is not queried. A `capture` above it (often
  4096 on older hardware) will fail in the renderer.

## Test

From the repository root, after `npm ci --prefix examples/web-graphics`:

```sh
KERN="$PWD/dist/des-moines/kern" node --test examples/web-graphics/render/quality/test.mjs
```
