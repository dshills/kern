# Camera response

A small exposure correction from camera pitch and sun angle, followed by a
highlight-recovery curve, on linear HDR color before tone mapping. It depends
on the current pose only, so seeking never carries over an earlier exposure.

```js
import {automaticResponse} from '../render/optics/automatic.mjs';

const response = automaticResponse(color, camera, sunDirection);
```

`color` is a linear HDR TSL vec3, `camera` is the scene camera (not a mirror
or fullscreen one) and `sunDirection` points toward the sun, +Y up. The
result is the same vec3 node `cameraResponse` returns. Register
`kernModules(kern, outputDirectory)` from [build.mjs](../build.mjs) in
esbuild so that [automatic.mjs](automatic.mjs) can load `kern.mod`.

## Where the policy lives

[std/render](../../../../std/render.kern) owns the tuning, computes the exposure and gives the
numeric reference for the tone curve. [metered.mjs](metered.mjs) asks it for
the exposure on every render and sets one uniform. The per-pixel curve is the
TSL in [index.mjs](index.mjs), built with Kern's constants.

`cameraResponse` in `index.mjs` needs no Kern build: it meters in the shader
and keeps its own copy of the constants, `OPTICS_PARAMS`. The tests fail if
the two sets of constants or their results differ, so change both together.

The one difference: if a camera or sun direction turns zero or non-finite
after construction, `automaticResponse` leaves exposure at 1, where the shader
version's result is undefined.

## Test

From the repository root, with `kern` on the path or named in `KERN`:

```sh
(cd examples/web-graphics/render/optics && kern test)
node --test examples/web-graphics/render/optics/*test.mjs
```
