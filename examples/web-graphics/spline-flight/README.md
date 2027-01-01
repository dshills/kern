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
  writes texture coordinates, which this scene drops.
- The arches keep their own builder. Their ribs taper, and `std/sweep` moves a
  profile of constant size. Their coves and fins share that builder's frames
  and flat facets.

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
node --test tests/web-graphics/spline-flight.test.mjs
node tests/web-graphics/spline-flight.browser.mjs
```

- `spline-flight.test.mjs` compiles `main.kern` to `wasm32`, steps the scene
  protocol session headlessly, and verifies constant arc-length camera speed,
  closed-loop seam continuity, parallel-transport arch framing closure, and
  zero-upload palette switching. It also checks that the deck and ribbons have no
  cracks, face outward, meet exactly at the seam and pass every arch at the
  same place.
- `spline-flight.browser.mjs` opens the built offline `scene-test.html` directly
  from disk (`file://`, `offline: true`, no server) in desktop Chrome across
  `auto`, `webgpu`, and `webgl2`, verifies the reported backend in the page
  header, checks flight motion and interactive picking, and saves desktop
  captures under `dist/web-graphics/spline-flight/captures/`.
