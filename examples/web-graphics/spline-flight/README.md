# Spline Flight

A standalone offline `wasm32` web graphics example built in Kern with
[`std/spline`](../../../std/spline.kern), [`std/sweep`](../../../std/sweep.kern)
and [`std/scene`](../../../std/scene.kern) on the existing shared Three.js host (`auto` renderer: WebGPU with WebGL 2
fallback).

## What it demonstrates

- **Closed centripetal Catmull-Rom path & arc-length table**: 12 sculpted 3D
  waypoints form an undulating circuit with non-uniform chord lengths and dual
  elevation crests. `spline.build_catmull_rom_arc_table_into` and
  `spline.catmull_rom_path_sample_at_distance` drive both constant-speed camera
  flight (24-second periodic loop via `spline.wrap_distance`) and uniform
  arc-length placement of 36 sculptural arches.
- **One set of frames for everything**: `sweep.frames_from_samples_into` carries
  a frame around 144 stations at equal distances and spreads the angle left over
  along the loop, so the last frame meets the first. The same frames sweep the
  track, orient the 36 instanced arches and aim the look-ahead camera.
- **Swept track**: `sweep.sweep_into` draws the chamfered deck and six ribbons
  from 2D profiles. Each is a closed mesh without a crack at the seam.
- **Swept arches**: `sweep.sweep_scaled_xy_into` draws the rib, the soffit cove
  and the lantern fins along upright frames. The rib has a scale for each axis:
  at the crown it keeps 66% of its thickness and 95% of its depth.
- **Pure-Kern geometry & lighting**: All procedural arch ribs, recessed soffit
  coves, luminaire fins, swept deck/rails, camera motion, and interactive
  palette cycling (tap any arch or rail) live in [main.kern](main.kern). After
  setup, animated frames emit only the 52-byte camera record with zero geometry
  or instance re-uploads.

## Tradeoffs of the sweep

Until the track used `std/sweep`, this example had its own transport, seam
correction and extruders. The change was compared with that version:

| | Own extruders | `std/sweep` |
| --- | --- | --- |
| Setup records | 587,512 bytes | 381,592 bytes |
| Vertices of the deck, and of each ribbon | 3,456 and 2,304 | 1,740 and 1,160 |
| Triangles | 1,728 and 1,152 | the same |
| `scene.wasm` | 61,960 bytes | 71,245 bytes |
| Animated frame | 68 bytes | 68 bytes |

- The track stays within 0.00002 units of its old place. The camera and the
  arches keep theirs, but for rounding.
- Spans share their vertices, so the track is shaded smoothly along its length.
  It had a flat facet for each span. Corners of the profile are still crisp.
- The old deck was inside out. Its corners were listed clockwise, and its
  top and bottom were visible only from within. Parts of the plinths showed
  through the road, and taps from below went through the deck. `std/sweep`
  takes either winding, so the deck is now solid and covers them.
- The Wasm grows by 9 KB. `sweep_into` checks every frame and vertex, and
  writes texture coordinates, which the original track discarded.

The arches came later, with `sweep_scaled_xy_into`. Against their own builder:

| | Own rings | `std/sweep` |
| --- | --- | --- |
| Setup records | 381,592 bytes | 359,320 bytes |
| Vertices of the rib, cove and accents | 1,176, 584 and 280 | 608, 304 and 200 |
| Triangles | 588, 292 and 140 | the same |
| `scene.wasm` | 71,433 bytes | 85,281 bytes |

- Every corner has the same `f32` position as before. Nothing else in the setup
  frame changed.
- Arches are shaded smoothly along the curve, where each span had flat facets.
  Corners of the section are still crisp.
- The sides of a span are slightly bent, and `std/sweep` splits them along the
  other diagonal. So between corners the surface moves, by at most 0.023 units.
- The old rib's end caps overlapped, left gaps and partly faced inward. Now the
  rib is closed.
- The plinth bars and the crown keystone are plain boxes, with flat faces.

## Deck relief

Kern draws staggered metal panels, beveled seams, fasteners and raised grip
into a repeating 512 × 512 height map. [`std/texture`](../../../docs/texture.md)
converts it to tangent-space normals with repeating borders and generates
all ten mip levels. The deck keeps the sweep UVs and supplies tangents.
The host needs [scene ops 15 and 16](../../../specs/web-graphics/PROTOCOL.md#normal-textures).

With the swept arches, setup grows from 359,320 to 1,799,212 bytes, including
a 1,398,128-byte texture record. The scene reserves 2,300,000 output bytes
and keeps the 1.4 MB normal mip chain in its state. Generating heights in
16-row bands with a neighboring row on each side saves 1 MiB per session
while preserving the normals at band boundaries. Palette changes
reuse the texture. A normal flight frame still takes 68 bytes including the
header. The grip stretches on the outside of tight curves.

## Studio reflections

Metal shows little but what it reflects. An ambient light gives it nothing to
show, so Kern represents a photo studio around the bridge with a 64 × 32 map of
linear HDR light with a dark floor, a soft horizon, a broad softbox overhead
and narrow upright strips at the sides. The two bright strips stand where the
key and rim lights shine from, at up to 4.3 times white. The track turns
through every heading, so a fainter pair stands between them.

Each palette has its own studio, which takes over the fill that its ambient
light gave. The directional lights are less than half as strong as before, and
the ribs and deck are more metallic. The host does no tone mapping, so light
above white is cut off. Use the [highlight diagnostic](../../../tests/web-graphics/spline-exposure/README.md)
to compare the same view across lighting changes. It measures saturated color
channels and pure white separately, excluding the page controls and backdrop.

The host needs [scene op 17](../../../specs/web-graphics/PROTOCOL.md#environment-lighting).
The 24,604-byte map replaces a 32-byte ambient light record. Setup now takes
1,826,180 bytes. Each palette change takes 25,008 bytes and replaces the map
under the same ID. Flight frames stay at 68 bytes.

The plinth bars are a mesh of their own, apart from the lantern fins and the
keystone, for one more instanced draw. Their flat tops mirrored the key strip as
pure white at the first bend. In palettes 0 and 2 they are now satin (roughness
0.6) with 85% of the fins' color, as the rails are. That removes all pure white
from that view, 0.2% of the scene before, with both WebGPU and WebGL 2. Palette
1 had none there, so its plinths keep the finish of the fins.

## Offline build recipe

Requires Go, Clang with WebAssembly backend, `wasm-ld`, and Node/npm. Run from
the repository root (set `KERN` to an existing compiler binary to skip the Go
build):

```sh
npm --prefix examples/web-graphics ci
npm --prefix examples/web-graphics run spline-flight
```

This writes self-contained offline pages with the compiled `wasm32` scene and
Three.js bundled inline:

- `dist/web-graphics/spline-flight/scene.html` — standalone offline page (open
  directly in a desktop browser; no server required).
- `dist/web-graphics/spline-flight/scene-test.html` — test harness variant
  exposing `window.host` for automated verification.
- `dist/web-graphics/spline-flight/scene.wasm` and `scene.json` — compiled
  module and build inventory.

Use **Pause** to inspect and orbit the sculptural loop freely, **Reset view** to
return to the flight pose, and tap any arch or rail to cycle between three
architectural lighting palettes. Append `?renderer=webgpu` or `?renderer=webgl2`
to require a specific backend; the page header reports the active backend.

## Verification

From the repository root (desktop Chrome installed):

```sh
node --test tests/web-graphics/spline-flight{,-deck}.test.mjs
node tests/web-graphics/spline-flight.browser.mjs
```

- `spline-flight-deck.test.mjs` checks the raw texture levels, tangent frames,
  loop seam and map reuse across palettes. It also looks up the studio's lights
  by direction, and checks that each palette replaces the map. The plinths must
  stand with the arches and be satin in the two cool palettes only.
- `spline-flight.test.mjs` compiles `main.kern` to `wasm32`, steps the scene
  protocol session headlessly, and verifies constant arc-length camera speed,
  closed-loop seam continuity, parallel-transport arch framing closure, and
  zero-upload palette switching. It also checks that the deck and ribbons have no
  cracks, face outward, meet exactly at the seam and pass every arch at the
  same place. The arches' corners and normals are compared with the formula of
  the arch, their meshes must be closed, and the setup frame must fit in the
  output with room to spare.
- `spline-flight.browser.mjs` opens the built offline `scene-test.html` directly
  from disk (`file://`, `offline: true`, no server) in desktop Chrome across
  `auto`, `webgpu`, and `webgl2`, verifies the reported backend in the page
  header and saves desktop captures under `dist/web-graphics/spline-flight/captures/`.
  After the flight pauses, four clicks cycle the lighting and repeat the first
  two palettes. The test compares the returning images and checks that the
  camera stays fixed and geometry stays on the GPU.
  Run `node tests/web-graphics/spline-flight.browser.mjs fallback` to check
  automatic WebGL 2 selection with WebGPU hidden from the test page.
