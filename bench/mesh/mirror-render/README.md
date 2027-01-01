# Mirrored UV and normal-map handedness on rendered pixels

Focused offline browser fixture checking mirrored UV coordinates and
normal-map tangent handedness (`w = ±1`) from `std/mesh` and `std/texture`
on actual GPU pixels.

## Findings in existing tests

- **Direct renderers (`examples/web-graphics/direct/`):** Both direct backends
  (`webgpu.mjs` and `webgl2.mjs`) do not support normal maps. `directFrame` in
  `examples/web-graphics/direct/frame.mjs` rejects any drawn material with a
  `normalMap` (`Direct lighting does not support normal maps`), and both
  backends ignore vertex tangents (`stride = 12`) and `uv.y` (`uv.x` is read
  only when `openness: true`). Existing `tests/web-graphics/direct*.mjs` tests
  did not check `normalMap` rejection or stride-12 geometry with mirrored UVs
  and `w = -1` tangents.
- **Standard Three.js host (`examples/web-graphics/scene-view.mjs`):**
  `tests/web-graphics/normal-fixture.mjs` checks a single hand-coded JS flat
  quad mirrored in U at two sample points against a bright/dark threshold.
  `tests/web-graphics/normal-pixels.browser.mjs` checks pixel-exact Kern normal
  maps without tangents or mirrored UVs (`indexed_uv` only).
  `bench/mesh/seams/` exercises `std/mesh` (`split_mirrored`, `tangents`,
  `smooth_tangents`) in CPU `f64` math only, without GPU rendering.

## What this fixture checks

`main.kern` is compiled to `wasm32` and produces three frames using `std/mesh`,
`std/texture` (an 8×8 repeating asymmetric normal-map mip chain), and
`std/scene`:

1. **Direct backends (`examples/web-graphics/direct/` — WebGPU and WebGL 2):**
   - Frame 0 (normal-mapped material): asserts `directFrame` throws
     `Direct lighting does not support normal maps` on both `webgl2` and
     `webgpu`.
   - Frame 2 (same stride-12 mirrored-UV / `w = ±1` geometry from `std/mesh`,
     plain `standard` material with ambient and directional lights): renders on
     both supported direct backends in `diffuse` and `pbr` shading modes,
     comparing every interior pixel against
     `tests/web-graphics/direct-material-reference.mjs` and checking WebGPU vs
     WebGL 2 pixel parity.
2. **Actual normal-mapped pixels (`examples/web-graphics/scene-view.mjs` — WebGPU and WebGL 2):**
   - **Frame 0 (flat 2×2 quadrants):** `plain` (`w = +1`), `mirrorU` (`w = -1`),
     `mirrorV` (`w = -1`), and `mirrorUV` (`w = +1`) sharing mirrored seams
     split with `mesh.split_mirrored` and shaded with `mesh.tangents`
     (`roughness = 0.5, metalness = 0.25`). Compares every interior pixel
     across four directional lights (`right`, `left`, `up`, `down`) against an
     independent unmapped Three.js reference, checks that forcing `w = +1` on
     the GPU leaves `plain`/`mirrorUV` unchanged (`0/255`) while breaking
     `mirrorU`/`mirrorV` (`> 95%` of pixels), and checks parity against
     screen-space derivative TBN (`stride = 8`).
   - **Frame 1 (curved mirrored arc):** a 12-column cylindrical arc mirrored in
     U across its center meridian, processed through `mesh.split_mirrored`,
     `mesh.weld`, and `mesh.smooth_tangents` (`roughness = 1.0, metalness = 0`).
     Compares every interior pixel across four lights against an independent
     ray-cast reference and verifies forcing `w = +1` leaves the unmirrored half
     unchanged (`0/255`) while breaking the mirrored half (`> 95%` of pixels).
   - **Cross-backend parity:** compares the rendered WebGPU and WebGL 2 pixels
     directly for both Frame 0 and Frame 1.

## Run

Install the web graphics dependencies once, then run from the repository root:

```sh
npm --prefix examples/web-graphics ci
node bench/mesh/mirror-render/run.mjs
```

Pass `webgpu` or `webgl2` to run a single backend. Set `KERN` to a prebuilt
compiler binary to skip `go build ./cmd/kern`, `CHROME_BIN` or `CHROME_CHANNEL`
to choose Chrome, and `REQUIRE_WEBGPU=1` to fail when no WebGPU adapter is
present.

## Recorded run (macOS arm64, Chrome 159.0.8154.113)

- Direct WebGPU & WebGL 2: Frame 0 rejected as expected; Frame 2 worst error
  `0.23/255` (diffuse) and `0.50/255` (PBR) across 1,936 interior pixels,
  `0/255` WebGPU vs WebGL 2 diff.
- Normal-mapped WebGPU & WebGL 2: Frame 0 worst error `1/255` on all four
  quadrants (`3,844` pixels each × 4 lights); Frame 1 worst error `1/255` on
  both halves (`4,660` pixels each × 4 lights); `0/255` WebGPU vs WebGL 2 diff.
  Forcing `w = +1` changed `0` pixels on positive-handedness regions and broke
  `95.3%–96.1%` of pixels (`max 247–255/255`) on negative-handedness regions.
