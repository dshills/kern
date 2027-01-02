# Kern Render

Kern libraries drive surface finishes, atmospheric scattering, directional
shadows and local illumination. Each compiles to wasm32. Kern computes the data and
parameters, Three.js r188 builds the GPU shaders from TSL, and the existing
host selects WebGPU or WebGL 2. No external textures or service are required
beyond the assets already embedded by the Des Moines build.

## Give a scene a photographic camera

From the repository root, build any compact, sunlit `std/scene` project with
the standard four exports. For example, try the starter with no source changes.

```sh
npm --prefix examples/web-graphics run scenes -- --photographic --project box --out ../../dist/photo-box
```

Open `dist/photo-box/scene.html`. The [stage preset](photographic.mjs)
selects the strongest directional light at setup, fits a filtered shadow map
to the initial scene bounds, meters the live camera, and applies highlight
recovery and ACES tone mapping. A scene without a directional light keeps
its original lighting and still gets automatic sizing. For a whole city,
moving lights or geometry that travels far outside the initial bounds, use
the individual modules and a custom shadow rig. Omit the flag for the
original stage. The [pavilion](../pavilion/README.md) uses this same preset.

### Resolution and exposure in Kern

[std/render](../../../std/render.kern) is allocation-free. A native caller
can use the same functions as the web adapters. For example, request a
drawing buffer for a 390 × 844 CSS viewport at 3× device density.

```kern
import "std/render"

func phone_size() -> render.Size {
    return render.resolution(390.0f64, 844.0f64, 3.0f64, render.balanced, render.webgpu)
}
```

Use `render.exposure_gain(fx, fy, fz, sx, sy, sz)` for a camera forward
vector and a vector toward the sun, with Y up. Multiply linear color by
that gain, then by `render.tone_scale(exposed_luminance)` before tone mapping.

The photographic stage, Des Moines, Metropolis and Orbital share the
[resolution policy](quality/README.md). Append `?quality=performance`,
`?quality=balanced` (default) or `?quality=cinematic`. A capture uses the
viewport size independently of device density, subject to texture limits.
Profiles budget pixels at resize time. They do not measure frame rate.
Metropolis and Orbital retain their own lighting and exposure.

## See it in Des Moines

Build with `npm --prefix examples/web-graphics run des-moines` from the
repository root. Open `dist/des-moines/index.html` and append a query.

| Query | What to inspect |
| --- | --- |
| `?render=materials&t=23` | The masonry, glass and metal on 801 Grand |
| `?render=atmosphere&t=4` | Color and contrast from the foreground to the skyline |
| `?render=lighting&t=16.5` | Ground contact and shadow edges on Grand Avenue |
| `?render=illumination&t=16.5` | Local reflections and indirect light on the street |
| `?render=volumetric&t=43` | Wind-driven cloud layers and mist above the river |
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
[Des Moines adapter](../des-moines/render-modes.mjs) for the complete setup.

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
- [Weathering](weathering/index.mjs) packs runoff, hairline cracks, mottling
  and rust into a single repeating texture. Create `weatherMap(api)` once,
  then call `weatheredConcrete(map, color, position, normal, waterY)` with
  linear color, world position in metres, world normal and a local water
  elevation as TSL nodes. Set wet roughness separately and dispose the map
  when the scene closes.
- [Atmosphere](atmosphere/main.kern) integrates Rayleigh and aerosol
  scattering with ozone absorption and a diffuse approximation. Two 16 × 64
  tables are generated once. Pass an equirectangular HDR cloud texture and
  a directional sun above the horizon. Adjust the edge distances in metres
  for your own terrain. Rebuild the tables if the sun direction changes.
  The returned handle releases the textures with `dispose()`.
- [Lighting](lighting/main.kern) splits the camera frustum, snaps each
  shadow projection to its texel grid and sets biases in world units.
  WebGPU uses three maps (2048, 2048, 1024 square) and WebGL 2 uses two
  (1024 square). Each cascade queries the tree hierarchy in light space. The mirror and
  main camera share each frame's maps. This relies on r188's CSM and shadow
  node internals. Recheck the reflection and layer tests before upgrading
  Three.js. Multiply linear color by the contact occlusion scalar before bloom.

## Volumetric atmosphere

Compare `?render=atmosphere` with `?render=volumetric` at the same flight
time. The latter adds three [cloud decks](clouds/main.kern) to the scattering
sky. Each samples a shared, tiled noise texture and looks toward the sun
to shade its interior. Wind uses flight time, so seeking restores the same
sky. The river mirror sees the cloud layers. The environment used for
material lighting remains the original HDR panorama.

The [valley pass](volume/index.mjs) reconstructs a ray from the flight
camera and linear eye depth. It takes 20 staggered samples up to the first
surface or 1,050 metres. Air thins with altitude. A shallower layer follows
the [riverbanks](volume/main.kern) and collects around the dam. Survey
roofs cast long shadows through both layers, leaving brighter shafts in
the gaps. The pass runs before temporal accumulation.

The [roof field](shafts/index.mjs) assumes a fixed sun and static buildings.
It misses overhangs, trees and traffic. Rebuild it when the sun or buildings
move. The pass uses the main view's depth, so reflected scenery gets mist
along the camera-to-water segment only. Other cities need their own bank
profile and matching world bounds for the two maps.

## Pier wakes

Call `bakeWakes(piers)` from `wakes/index.mjs` once after placing the bridge.
Each footprint supplies world-space `x`, `z`, `width` and `length` in metres
and optional Three.js Y rotation `yaw` in radians. The model assumes a
uniform current toward +Z. Rebuild the map if the supports move and call
`dispose()` on the old bake.

In the water material, `sampleWakes(bake, positionWorld.xz, time, grain)`
uses a repeating noise texture and time in seconds. Apply its two-component
`slope` to both reflections and glints, then mix in `foam` at wave crests.
The packed map keeps shader work independent of the number of piers.
Try `?render=all&t=41` in Des Moines for the view under the bridge.

## Camera response

In `volumetric` and `all`, the [optics module](optics/README.md) applies
a small exposure correction based on camera pitch and alignment with the
sun. Pointing into the sun reduces exposure. Looking down at the ground
raises it. A smooth luminance curve protects bright reflections before
ACES tone mapping. The adjustment depends on the current pose only, so
scrubbing the flight never carries over the previous shot's exposure.
For another scene, pass linear HDR color, the main camera and a direction
toward the sun to `automaticResponse` before the display transform.

## Temporal anti-aliasing

Use `?taa=1` with any preset, including `?render=all&taa=1`. Play the
flight to accumulate samples. A fresh seek starts with a centered frame.
The default path still uses the original renderer without temporal targets.

[The Kern policy](temporal/main.kern) selects an eight-point Halton cycle,
caps the history weight at 0.85, and rejects changes in camera pose, lens or
time that would leave too little overlap. The [resolve](temporal/index.mjs)
takes a perspective camera, the linear RGB film node and the scene pass's
view Z. Call `render(seconds, reset)` once per frame and `dispose()` on teardown.
Use a full-frame camera and explicitly reset after changing scene contents.

The renderer stores HDR color and eye distance in three RGBA16F buffers
(about 47.5 MiB at 1920 × 1080). Before tone mapping, it reprojects the
previous image, checks depth and constrains history to nearby colors. Fast
motion reduces the blend. Repeated samples at identical time and pose can
average across silhouettes. Camera jitter is removed before picking.
There are no object motion vectors. Vehicles, moving water and foliage
can still leave short trails. The extra GPU memory and two fullscreen
passes are reasons to measure on the intended device before enabling it.

Run these checks after building Des Moines. The browser test measures
static convergence, repeatability, motion and a hard cut on Grand Avenue.

```sh
node tests/web-graphics/temporal.browser.mjs webgpu webgl2
KERN_RENDER_ALL=1 node tests/web-graphics/temporal.browser.mjs auto webgl2
```

## Local illumination

The [Des Moines adapter](../des-moines/render-modes.mjs) rasterizes the
highest surveyed roof at each of 160 × 96 locations, 12 metres apart.
It matches roof corners to the wall palette using survey coordinates.
The resulting field is a row-major array of tuples with linear colors
`[roof elevation in metres, red, green, blue]`, with zero height for empty
space. Supply your own field to [bakeVolume](illumination/index.mjs) for
another static city. The first sample sits at `(x0, z0)`.

- [Probes](probes/main.kern) trace eight horizontal directions per location.
- [Irradiance](irradiance/main.kern) integrates sky visibility and one
  diffuse wall bounce for vertical surfaces. The adapter fades this out
  above the street and preserves direct sunlight.
- [Reflections](reflections/main.kern) estimate the color of a facing wall
  under the evening sun, including a two-direction test for shade.
  The shader projects the reflection ray to the sampled distance and
  blends back to the existing view when the ray clears the roof.

One RGBA8 3D texture (about 1.05 MiB) holds both bands. Hardware filtering
blends adjacent locations and angles. The extra slice in each band repeats
the first direction across the seam. The building material owns the texture
and releases it on disposal. Rebuild for changes to the buildings or sun.
The reflection model uses fixed Des Moines sunset parameters. The grid
cannot resolve narrow alleys, moving vehicles, interior detail or multiple
bounces. Outside downtown the original lighting takes over.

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

The classic map is cached. Cascades track a moving camera and redraw
casters, raising median draw calls from 267 to 862 on WebGPU and 661 on
WebGL 2. A smaller shadow texture budget alone does not cut drawing cost.

### Shadow caster optimization

The Des Moines adapter gives each cascade its own matrix buffer and layer.
It queries the same Kern hierarchy as the main and reflected views, using
the light camera before Three builds its draw list. This preserves trees
outside the main view that cast shadows into it. The orthographic passes
keep authored tree meshes even with camera LOD enabled. The original batches
remain available for picking, classic shadows and the culling-off path.
The Capitol also submits its 44 dormer frames and 44 panes in ten batches
grouped by dome and material.

On the same machine and five poses, these are whole-frame medians for
`?render=all` measured immediately before and after the changes.

| Backend | Draws | Triangles | Synchronized time |
| --- | ---: | ---: | ---: |
| WebGPU | 862 → 672 | 22.03M → 10.37M | 20.1 → 18.1 ms |
| WebGL 2 | 661 → 516 | 16.25M → 8.35M | 14.7 → 12.8 ms |

Frame times vary between runs. The Capitol shot alone went from 1,645
to 1,113 draws on WebGPU and 1,346 to 978 on WebGL 2. Map resolution,
cascade count and refresh frequency are unchanged. The browser check for
lighting and all modes also compares consecutive samples and cuts with the
original forest casters, requiring fewer triangles and at most one
code value of difference per color channel.
