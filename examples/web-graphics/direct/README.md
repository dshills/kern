# Direct scene rendering

This experimental path draws the committed registry of a Kern scene without
Three.js. The [standard host](../README.md) remains the default.

Given a canvas and a wasm32 module such as the [box](../box/main.kern),
the following code draws the first frame. The canvas width and height are
drawing-buffer dimensions in pixels.

```js
import {openScene} from '../scene-session.mjs';
import {directFrame} from './frame.mjs';
import {createRenderer} from './webgl2.mjs';

const renderer = await createRenderer(canvas);
const session = openScene(bytes);
function draw(delta, pick) {
  const {width, height} = canvas;
  session.step({width, height, delta, pick}).commit();
  const frame = directFrame(session.registry, width, height, renderer.backend);
  renderer.draw(frame);
  return frame.stats;
}
draw(0);
```

Call `draw` again for updates, with elapsed seconds and an optional scene
pick. The caller supplies input and owns the animation loop. Keep the same
renderer for unchanged geometry to stay resident. Call `renderer.dispose()`
and `session.dispose()` when done. After a WebGL context loss, create a new
renderer and redraw from the last committed registry before advancing.

The diffuse pass uses linear albedo, ambient lighting and up to four
directional lights. It accepts indexed geometry and instances, including
UV and tangent layouts, but ignores UVs, tangents, metalness and roughness.
Model assets, normal maps on drawn materials and HDR environments are
unsupported. The [Orbital diagnostic](../orbital/diagnostic/README.md) uses
the same draw list with its own projection and specialized shading.

Run these checks from the repository root after installing the web graphics
dependencies. The Chrome test builds the box, reads back pixels, resizes
the canvas and sends a synthetic pick to Kern.

```sh
node --test tests/web-graphics/direct*.test.mjs
node tests/web-graphics/direct.browser.mjs
```
