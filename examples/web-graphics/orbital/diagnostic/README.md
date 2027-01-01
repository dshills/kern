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
textures and no extra buffers or uploads unless you turn on surface maps.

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

## Surface maps

With PBR shading on, choose **Surfaces on** in the header or add
`&surfaces=1`, with or without shadows and with either `renderer`. Surfaces
without PBR shading are an error. The other modes compile the same shaders
and make the same graphics calls as before.

The solar panels and gold foil then use the solar and blanket maps from
[Kern's surface library](../surfaces/README.md), which the build packages in
the page as a second Wasm module. The maps supply color, roughness and
height. Height only tilts the lighting. It does not move the surface or cast
shadows.

[surface.mjs](surface.mjs) places the maps by real size, not by the 0 to 1
coordinates of each part:

- Solar cells are about 15 cm wide. Each panel gets a whole number of cells,
  14.4 to 15.4 cm wide in ORB1, so none is cut at an edge. The thin sides of
  a panel stay plain.
- A blanket tile is 1.2 m wide on flat faces. Around a cylinder it is the
  nearest size that fits a whole number of times, 1.13 to 1.51 m in ORB1, so
  the seam closes. It uses Kern's own coordinates around the axis.
- Foil parts less than 20 cm thick in two directions, such as the eight feed
  lines, stay plain. So do all other materials, including bolts.
- The tile keeps its proportions, except on the inside and sloped edges of a
  foil ring, where it can be up to 27% narrower around the axis.
- Foil parts of the same shape and size get different folds. Each part's place
  in its batch picks one of 32 variants, which move the tile by whole quilted
  pockets and may mirror it. Seams, stitches and tile size stay the same, and
  cylinders still close. Moves alone give eight variants, too few for the
  station's 12 equal boxes. Solar cells do not vary.

Kern generates two 512×512 materials once per page. JavaScript then builds
the smaller mip levels, because a GPU would average the two bytes of each
height separately. Both APIs upload the same bytes. Frames only reuse them. A
restored context or device uploads them again without running Kern again.

| Cost | |
| --- | --- |
| Startup | About 115 ms in Chrome on an Apple silicon desktop, before the first frame |
| Uploads | 20 writes, 5.6 MB, once |
| Memory | 5.6 MB on the GPU and the same in JavaScript, for restoring |
| Each frame | No extra draws, uploads or uniform bytes. Five texture samples for each solar or foil pixel, filtered up to 8× anisotropically. |
| Page | 38 KB larger, in every mode |

Limitations:

- Every variant comes from one tile, so a fold seen on one part may turn up
  elsewhere on another, perhaps mirrored. Opposite faces of a box share
  their folds, and large panels repeat every four cells.
- Variants repeat after 32 parts in a batch, and start over in each batch.
  Equal parts in two batches could match, but ORB1 has none.
- Folds do not line up across the edges of a box or the rim of a cylinder.
- Distant folds average out to a smooth surface. The lost roughness is not
  added back, so highlights are a little too sharp far away.
- The white hull, steel and gray fabric have no maps, although the library
  could supply them.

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
through the host's triangles in double precision. For surface maps they sample
Kern's tiles in double precision at ten close-ups, and compare equal foil
parts from the same angle. They need Chrome with a WebGPU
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
- Only `&surfaces=1` adds textures, and only to solar panels and foil. There
  are no glows, and lamps do not emit light. Without `&shadows=1`, sunlight passes through hardware.
- Exhaust cones are opaque and can hide the nozzle behind them.
- There is no docking overlay, coast forecast, touch thruster or picking.
- Model assets are unsupported. ORB1 does not use any.
