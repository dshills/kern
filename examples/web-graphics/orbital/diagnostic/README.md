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

## Physically based shading

Choose **PBR shading** in the header or add `?shading=pbr` to the address,
alone or with `renderer`. Flat shading stays the default, and its shaders
are unchanged. An unknown shading mode is an error.

The mode uses the color, metalness and roughness already in the registry:

- Each directional light has GGX highlights with Smith masking, Schlick
  Fresnel and Lambert diffuse. The weak light at the eye is gone.
- Surfaces reflect black space above and a sunlit planet below, blurred to
  suit their roughness. The same environment adds diffuse light.
- One more draw call fills the background with a procedural planet, clouds
  and stars. It uses rays derived from Kern's `viewProjection` matrix.
- Lighting stays linear until the end of each fragment, which applies
  exposure, an ACES curve and the sRGB transfer function. Antialiasing then
  averages the encoded samples, as in flat shading.

[pbr.mjs](pbr.mjs) holds the lighting once, in a small part of GLSL, and
translates it to WGSL so the two APIs cannot drift apart. There are no
textures and no extra buffers or uploads.

## Shadows

With PBR shading on, choose **Shadows on** in the header or add `&shadows=1`:
`?shading=pbr&shadows=1`, with either `renderer`. Shadows without PBR shading
are an error. The other modes compile the same shaders as before.

- The brightest directional light is the sun, and only it casts shadows.
  Ambient light, reflections and the blue light that stands in for
  planetshine still reach shaded surfaces.
- [shadow.mjs](shadow.mjs) gives each vehicle one 2048×2048 layer of a depth
  texture. The layer fits the vehicle and moves with it, so its texels stay
  put on the hardware and shadow edges do not crawl in flight. A texel is
  about 2.5 cm on the station and 5 mm on the tender.
- A vehicle that covers part of another's layer from the sunny side is drawn
  there too. In ORB1 the sun is nearly square to the docking axis, so the
  vehicles hardly shade each other on a real approach.
- Nine filtered samples soften each edge by about three texels. The real
  blur grows with distance from the blocker, but this one does not.
- Surfaces sample from slightly above themselves, by up to 2.8 texels at
  grazing angles. This prevents false shadows and loses contact shadows
  smaller than that.
- Exhaust neither casts nor catches shadows, as in Orbital.

Each frame adds 44 draw calls and 138,360 triangles while the vehicles' layers
are apart, and up to 88 and 276,720 as they overlap. Nothing more is uploaded, and
WebGPU's uniform write stays the same size. The depth texture takes 32 MiB.

## How it works

[scene.mjs](scene.mjs) walks the registry and computes node transforms and
lights for both backends, [renderer.mjs](renderer.mjs) for WebGL 2 and
[webgpu.mjs](webgpu.mjs) for WebGPU. Camera `viewProjection` matrices come
from Kern via `std/linalg` in [projection.kern](../projection.kern) over
the flight session's shared [projection extension](../projection.mjs)
(`ORBM` through `scene_step`), reusing one pre-reserved 64 KiB scratch page
with no duplicate Wasm instance and no per-frame memory growth. Each
backend uploads each geometry and instance batch once and again only when
its registry record changes. Each mesh or batch takes one instanced draw
call, including exhaust cones too small to see. Shadows draw casters again. Ordinary frames update
uniforms only. WebGPU sends them in a single buffer write. Both backends
use conventional depth, so a near plane that is too close shows up in
either one.

The tests run both backends and count calls at the browser's WebGL, WebGPU
and WebAssembly prototypes. They verify that each frame obtains its
`viewProjection` matrix from the shared Kern session extension without
growing Wasm memory, and compare every pixel in six views at two sizes
with an independent software rasterizer that takes its transforms and
camera from the host's Three.js view. For PBR shading they compare the
hardware with a separate double precision reference, and every pixel,
including the sky, between the two APIs. For shadows they trace sun rays
through the host's triangles in double precision. They need Chrome with a WebGPU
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

- By default, surfaces use the flat Kern material color with diffuse light
  from the scene's lights and a weak light at the eye. There is no
  roughness, metalness, reflection or sky without `?shading=pbr`.
- Neither shading mode has textures or glows, and lamps do not emit light.
  Without `&shadows=1`, sunlight passes through hardware.
- Exhaust cones are opaque and can hide the nozzle behind them.
- There is no docking overlay, coast forecast, touch thruster or picking.
- Model assets are unsupported. ORB1 does not use any.
