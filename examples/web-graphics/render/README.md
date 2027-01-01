# Kern Render

Three independent Kern libraries drive surface finishes, atmospheric scattering
and directional shadows. Each compiles to wasm32. Kern computes the data and
parameters, Three.js r188 builds the GPU shaders from TSL, and the existing
host selects WebGPU or WebGL 2. No external textures or service are required
beyond the assets already embedded by the Des Moines build.

## See it in Des Moines

Build with `npm --prefix examples/web-graphics run des-moines` from the
repository root. Open `dist/des-moines/index.html` and append a query.

| Query | What to inspect |
| --- | --- |
| `?render=materials&t=23` | The masonry, glass and metal on 801 Grand |
| `?render=atmosphere&t=4` | Color and contrast from the foreground to the skyline |
| `?render=lighting&t=16.5` | Ground contact and shadow edges on Grand Avenue |
| `?render=all&t=43` | Combined effects and the reflected view |
| `?render=classic` | Original rendering, still the default |

The flight path is a separate choice. For example, `?classic&render=all`
plays the older eight-shot film with all effects. Tree detail remains
independent and can be enabled with `&lod=1`.

## Use the modules in another scene

Register `kernModules(kern, outputDirectory)` from [build.mjs](build.mjs) in
esbuild's plugins. Use an absolute compiler path and an existing output
directory. Each imported project writes a wasm file named for its directory,
so use distinct directory names. The bundle embeds the bytes. See the
[Des Moines adapter](../des-moines/render-modes.mjs) for the three calls.

```js
import bytes from '../render/materials/kern.mod';
import {renderLibrary} from '../render/runtime.mjs';
import {authorMaps, signatures, surface} from '../render/materials/index.mjs';

const api = renderLibrary(bytes, signatures);
const maps = authorMaps(api);
const finish = surface(maps, kind, uvMetres, tangentWorld, bitangentWorld);
```

- [Materials](materials/main.kern) generates four seamless 256 × 256 layers.
  Pass a scalar TSL node for the layer (stone 0, brick 1, metal 2, roof 3),
  a two-component coordinate in metres and two world-space directions.
  The returned normal is in view space. Multiply base color by the albedo
  factor and assign roughness and metalness directly. Reuse the maps across
  draws and dispose `maps.map` with the scene. The Des Moines adapter passes
  its glass mask separately to keep window reflections intact.
- [Atmosphere](atmosphere/main.kern) integrates Rayleigh and aerosol
  scattering with ozone absorption and a diffuse approximation. Two 16 × 64
  tables are generated once. Pass an equirectangular HDR cloud texture and
  a directional sun above the horizon. Adjust the edge distances in metres
  for your own terrain. Rebuild the tables if the sun direction changes.
  The returned handle releases the textures with `dispose()`.
- [Lighting](lighting/main.kern) splits the camera frustum, snaps each
  shadow projection to its texel grid and sets biases in world units.
  WebGPU uses three maps (2048, 2048, 1024 square) and WebGL 2 uses two
  (1024 square). The original tree batches cast shadows. The mirror and
  main camera share each frame's maps. This relies on r188's CSM and shadow
  node internals. Recheck the reflection and layer tests before upgrading
  Three.js. Multiply linear color by the contact occlusion scalar before bloom.

## Verify

From the repository root after building the flight, with Node 26 and Chrome:

```sh
KERN="$PWD/dist/des-moines/kern" node --test examples/web-graphics/render/*/test.mjs tests/web-graphics/kern-render.test.mjs
node tests/web-graphics/kern-render.browser.mjs --backends webgpu,webgl2 --out-dir dist/render-check
```

The browser test replays five identical camera poses for each mode and
writes frames, amplified differences and a JSON report. To isolate one
effect use `--backend auto --variant lighting`. The tests reject blank,
unchanged or grossly divergent scenes. Inspect the images for artistic
quality. Timings include the GPU drain and exclude startup and PNG encoding.
They measure serialized frames and can vary under load.

### First Des Moines measurements

On an Apple M4 Pro in Chrome 159, each mode ran the five poses at 640 × 360
with one warmup pass and three measured passes. These are median synchronized
milliseconds per frame. The machine was also compiling other projects. Use
these figures to locate expensive passes, not to predict playback FPS.

| Backend | Classic | Materials | Atmosphere | Lighting | All |
| --- | ---: | ---: | ---: | ---: | ---: |
| WebGPU | 10.4 | 11.1 | 9.4 | 20.5 | 16.3 |
| WebGL 2 | 9.0 | 9.0 | 9.1 | 14.7 | 17.0 |

The original map is cached. Cascades track a moving camera and redraw
casters, raising median draw calls from 267 to 862 on WebGPU and 661 on
WebGL 2. A smaller shadow texture budget alone does not cut drawing cost.
