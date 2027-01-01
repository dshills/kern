# Spline Flight

A standalone offline `wasm32` web graphics example built in Kern with
[`std/spline`](../../../std/spline.kern) and [`std/scene`](../../../std/scene.kern)
on the existing shared Three.js host (`auto` renderer: WebGPU with WebGL 2
fallback).

## What it demonstrates

- **Closed centripetal Catmull-Rom path & arc-length table**: 12 sculpted 3D
  waypoints form an undulating circuit with non-uniform chord lengths and dual
  elevation crests. `spline.build_catmull_rom_arc_table_into` and
  `spline.catmull_rom_path_sample_at_distance` drive both constant-speed camera
  flight (24-second periodic loop via `spline.wrap_distance`) and uniform
  arc-length placement of 36 sculptural arches.
- **Closed-loop parallel transport**: `spline.parallel_transport` propagates a
  rotation-minimizing frame across 144 uniform arc-length stations around the
  loop, closing any residual holonomy smoothly across the seam before building
  right-handed poses with `spline.camera_frame`. The same twist-free frame
  orients all 36 instanced architectural arches, sweeps the continuous chamfered
  deck and luminous guide ribbons, and frames the look-ahead camera.
- **Pure-Kern geometry & lighting**: All procedural arch ribs, recessed soffit
  coves, luminaire fins, swept deck/rails, camera motion, and interactive
  palette cycling (tap any arch or rail) live in [main.kern](main.kern). After
  setup, animated frames emit only the 52-byte camera record with zero geometry
  or instance re-uploads.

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
  closed-loop seam continuity, parallel-transport arch framing closure, aperture
  clearance, and zero-upload palette switching.
- `spline-flight.browser.mjs` opens the built offline `scene-test.html` directly
  from disk (`file://`, `offline: true`, no server) in desktop Chrome across
  `auto`, `webgpu`, and `webgl2`, verifies the reported backend in the page
  header, checks flight motion and interactive picking, and saves desktop
  captures under `dist/web-graphics/spline-flight/captures/`.
