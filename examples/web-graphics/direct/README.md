# Direct scene rendering

This experimental path draws the committed registry of a Kern scene without
Three.js. Try the [offline Flange Assembly](demo/README.md) to pick parts
and switch renderers. The [standard host](../README.md) remains the default.

Given bytes from a wasm32 module such as the [box](../box/main.kern),
the following code draws the first frame. The canvas width and height are
drawing-buffer dimensions in pixels.

```js
import {openScene} from '../scene-session.mjs';
import {pick} from './pick.mjs';
import {directFrame} from './frame.mjs';
import {createRenderer} from './renderer.mjs';

const {canvas, renderer} = await createRenderer();
canvas.width = 960;
canvas.height = 540;
document.body.append(canvas);
const session = openScene(bytes);
function draw(delta, pick) {
  const {width, height} = canvas;
  session.step({width, height, delta, pick}).commit();
  const frame = directFrame(session.registry, width, height, renderer.backend);
  renderer.draw(frame);
  return frame.stats;
}
draw(0);
canvas.addEventListener('click', event => {
  const rect = canvas.getBoundingClientRect();
  const x = 2 * (event.clientX - rect.left) / rect.width - 1;
  const y = 1 - 2 * (event.clientY - rect.top) / rect.height;
  draw(0, pick(session.registry, canvas.width, canvas.height, x, y));
});
```

The default `auto` mode tries WebGPU first and falls back to WebGL 2 on a
fresh canvas if initialization fails. Inspect `renderer.backend` for the
active API and the returned `fallback` error for the reason. Pass `'webgpu'`
or `'webgl2'` to force a backend. WebGPU requires a secure context.

Picking uses normalized device coordinates with positive Y up. It returns
the nearest visible front face as `{id, instance}`. A miss has ID zero.
An uninstanced mesh has instance `0xffffffff`. Pick against the committed
frame before advancing the scene. For drag, pinch and wheel controls,
replace the click listener with [orbit input](orbit.md). Its tap handler
distinguishes a pick from a drag.

Call `draw` again for updates, with elapsed seconds and an optional scene
pick. The caller supplies input and owns the animation loop. Keep the same
renderer for unchanged geometry to stay resident. Call `renderer.dispose()`
and `session.dispose()` when done. After device or context loss, create a new
renderer and redraw from the last committed registry before advancing.

Sending a mesh again uploads its vertices, but its indices only if they differ
from the last ones. So a mesh that bends each frame can keep its triangles on
the GPU. With 4,225 vertices and 8,192 triangles, each frame uploads 101,400
bytes and not 199,704. The renderers compare the two arrays on the CPU and stop
at the first difference. In Chrome on an M4 Pro, equal indices of this mesh took
about 8 µs to compare, and whole frames got 10 to 20 µs faster on both backends.
The worst case is a mesh that changes only its last indices each frame. Its
frames got about 7 µs slower. Meshes with 384 indices showed no clear difference.

The diffuse pass uses linear albedo, ambient lighting and up to four
directional lights. It accepts indexed geometry and instances, including
UV and tangent layouts, but ignores tangents, metalness and roughness. It
ignores UVs too, unless they hold [ambient openness](#ambient-openness).
For physically based shading, pass `{shading:'pbr'}` as the fifth argument
to `directFrame`. It adds GGX highlights and uniform ambient reflections
using the scene's metalness and roughness. Roughness is clamped to at least
0.05. The first use compiles the shaders. Light above 1 clips by default,
which flattens bright highlights.

Pass `{shading:'pbr', toneMapping:'neutral'}` to roll highlights off instead.
The neutral shoulder works with either shading mode and with shadows:

- It acts on linear light, just before sRGB encoding. Colors with no channel
  above 0.8 stay as they are.
- Above that, the brightest channel `p` becomes `1 - 0.04 / (p - 0.6)`. Linear
  1 thus becomes 0.9, and 2 becomes 0.971. The slope is continuous at 0.8.
- The other channels keep their ratio to the brightest one, so colors do not
  shift as they would when channels clip one by one. Then the color blends
  toward white, slowly at first and completely in extreme glare.

This is the [Khronos PBR Neutral](https://github.com/KhronosGroup/ToneMapping)
curve without its toe, which would also darken ordinary colors. Since white
at exactly 1 gets dimmer, tone mapping is opt-in. Without it, or with
`toneMapping:'none'`, the shaders and pixels are the same as before. The
background is an sRGB color and is never tone mapped. There is no exposure
control: scale the light intensities in the scene.

Pass `{shadow:true}` to `directFrame` to cast [directional shadows](shadow.md)
in either shading mode. Use `{shading:'pbr', shadow:{casters:[30,31]}}`
to limit casting to two nodes while keeping other geometry visible. Add
`softness` for [wider, softer edges](shadow.md#soft-edges), or pass a list of
such options to let [several lights cast](shadow.md#several-lights).

## Ambient openness

Corners and contacts receive less ambient light than open surfaces. Bake how
open each vertex is, for example with [`std/occlusion`](../../../docs/occlusion.md),
and pass `{openness:true}` to `directFrame`:

```js
const frame = directFrame(session.registry, width, height, renderer.backend,
  {shading:'pbr', shadow:true, openness:true});
```

Put the openness in `x` of each texture coordinate and send the mesh with
`indexed_uv` or `indexed_uv_tangent` of [`std/scene`](../../../std/scene.kern).
It is 0 where no ambient light arrives and 1 where nothing blocks it. If you
have occlusion, store one minus it. `y` has no effect.

- Openness multiplies ambient light only, both its diffuse part and its
  reflection. Directional light, its highlights and its shadows stay as they
  are. Tone mapping acts on the sum, as always.
- It is interpolated across each triangle and then limited to 0 to 1.
- Every instance of a mesh has the same openness.
- Meshes without texture coordinates look the same as without the option.
- **Every drawn mesh with texture coordinates is affected.** If some hold
  ordinary coordinates, set their `x` to 1 or send those meshes without them.

The option is `false` by default. Frames without it use the same shaders as
before. The first frame with it compiles new ones. In WebGL 2, scenes that mix
both kinds of meshes switch programs between them, so add the meshes of one
kind together if there are many. The [picker](pick.mjs) ignores openness.

## Limits

Model assets, normal maps on drawn materials and HDR environments are
unsupported. The [Orbital diagnostic](../orbital/diagnostic/README.md) uses
the same draw list with its own projection and specialized shading.

## Checks

Run these checks from the repository root after installing the web graphics
dependencies. The Chrome test builds the box, reads back pixels, resizes
the canvas and sends the center ray hit to Kern. With a WebGPU adapter it
compares both backends and exercises fallback after a failed WebGPU setup.

```sh
node --test tests/web-graphics/direct*.test.mjs
node tests/web-graphics/direct.browser.mjs
node tests/web-graphics/direct-material.browser.mjs
node tests/web-graphics/direct-shadow.browser.mjs
node tests/web-graphics/direct-openness.browser.mjs
```

To confirm that a change leaves default frames alone, name a commit to compare
with that already has soft shadows. This checks every pixel and every shader
source on both backends, with each kind of shading, shadow and tone mapping.

```sh
BASELINE=HEAD~1 node tests/web-graphics/direct-material.browser.mjs
```
