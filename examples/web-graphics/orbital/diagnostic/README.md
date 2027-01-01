# Orbital geometry diagnostic

An opt-in view of the Orbital hardware drawn with plain WebGL 2, or with
plain WebGPU when asked. It opens the unmodified ORB1 module through the
shared session, then draws the committed scene registry. Use it to tell a
geometry, transform or camera problem in Kern apart from a problem in the
Three.js host or its materials.

Install the [web graphics prerequisites](../../README.md#run-the-examples),
then run from the repository root:

```sh
npm --prefix examples/web-graphics run orbital:diagnostic
npm --prefix examples/web-graphics run test:orbital:diagnostic
```

Open `dist/web-graphics/orbital/diagnostic/index.html` directly. The file
works offline and bundles no packages. The keyboard controls match
[Orbital](../README.md#first-flight), except for `M`, `P` and `?`.

Choose **Use WebGPU** in the header or add `?renderer=webgpu` to the address.
Changing backends reloads the page and restarts the flight. WebGL 2 is the
default. The header names the API in use. A request for WebGPU reports an
error if the browser cannot provide it and never falls back to WebGL 2.

[scene.mjs](scene.mjs) walks the registry and computes node transforms and
lights for both backends, [renderer.mjs](renderer.mjs) for WebGL 2 and
[webgpu.mjs](webgpu.mjs) for WebGPU. Camera `viewProjection` matrices come
from Kern via `std/linalg` in [projection.kern](../projection.kern) over
the flight session's shared [projection extension](../projection.mjs)
(`ORBM` through `scene_step`), reusing one pre-reserved 64 KiB scratch page
with no duplicate Wasm instance and no per-frame memory growth. Each
backend uploads each geometry and instance batch once and again only when
its registry record changes. Each mesh or batch takes one instanced draw
call, including exhaust cones too small to see. Ordinary frames update
uniforms only. WebGPU sends them in a single buffer write. Both backends
use conventional depth, so a near plane that is too close shows up in
either one.

The tests run both backends and count calls at the browser's WebGL, WebGPU
and WebAssembly prototypes. They verify that each frame obtains its
`viewProjection` matrix from the shared Kern session extension without
growing Wasm memory, and compare every pixel in six views at two sizes
with an independent software rasterizer that takes its transforms and
camera from the host's Three.js view. They need Chrome with a WebGPU
adapter, as described in the [host README](../../README.md).

## Camera math

Kern builds the view and projection matrices with checked `f64` operations
from `std/linalg`. It rejects degenerate or non-finite cameras. Including
the matrix and geometry helpers added about 12 KiB to the Wasm module.

The renderer requests a 4×4 `f32` matrix through ORBM. The HUD still uses
ORBP to subtract the camera position in `f64` before projecting nearby
points. Both requests share the same 64 KiB scratch page and `scene_step`
export. The five scene protocol exports and ORB1 flight data are unchanged.

[scene.mjs](scene.mjs) still walks the registry and computes node transforms
and normal matrices.

## Differences from Orbital

- Surfaces use the flat Kern material color with diffuse light from the
  scene's lights and a weak light at the eye. There are no textures,
  roughness, metalness, reflections, shadows, glows or sky.
- Exhaust cones are opaque and can hide the nozzle behind them.
- There is no docking overlay, coast forecast, touch thruster or picking.
- Model assets are unsupported. ORB1 does not use any.
