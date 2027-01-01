# P7 WebGL 2 PAL1 palette feasibility probe

Isolated browser feasibility probe validating that Chrome's WebGL 2 backend can
deform real `PAL1` skeletal fixtures from `SceneRegistry` using floating-point
palette texture fetches (`RGBA32F` + vertex-stage `texelFetch`) and transform
feedback readback, matching an independent `f64` CPU reference within R7
tolerances.

No production renderer files are modified by this probe.

## Layout

- `webgl2-probe.mjs`: Browser-side WebGL 2 transform-feedback skinning driver.
  Uploads each `PAL1` palette's `Float32Array(12 * J)` verbatim into an
  immutable `3 × J` `RGBA32F` texture (`NEAREST`, `CLAMP_TO_EDGE`, single mip
  level — required for core WebGL 2 completeness without
  `OES_texture_float_linear`), reads joint rows via `texelFetch(uPalette,
  ivec2(row, joint), 0)`, applies R3 blending, cancellation fallback, tangent
  orthogonalization, and actor `world` / `worldNormal` transforms once, and
  reads back `20` interleaved floats per vertex via `gl.RASTERIZER_DISCARD`,
  transform feedback, and `gl.COPY_READ_BUFFER` + `gl.getBufferSubData`.
- `reference.mjs`: Independent `f64` CPU reference implementing `specs/skeletal-animation/SPEC.md`
  (R3), `std/skin.kern`, and `specs/skeletal-animation/palette/README.md` over
  committed `SceneRegistry({profile: 'PAL1'})` snapshots.
- `palette-webgl.test.mjs`: `node:test` harness launching real Chrome via
  Playwright with local modules supplied by request interception.

## Run

From the repository root (with Playwright installed in `examples/web-graphics`):

```sh
node --test tests/skeletal-animation/palette-webgl/palette-webgl.test.mjs
```

Set `CHROME_BIN` to target a specific Chrome executable.

## What is verified

1. **Actual WebGL 2 backend and limits**: Reports Chrome version, WebGL 2 and
   GLSL ES 3.00 versions, vendor/renderer (plus `WEBGL_debug_renderer_info` when
   available), float texture extensions, and device limits
   (`MAX_VERTEX_TEXTURE_IMAGE_UNITS`, `MAX_TEXTURE_SIZE`, `MAX_VERTEX_ATTRIBS`,
   `MAX_VERTEX_UNIFORM_VECTORS`, `MAX_UNIFORM_BLOCK_SIZE`, and transform
   feedback component/attribute limits).
2. **Real PAL1 golden shared triangle sequence**: Stages and commits
   `setup`, `share`, `single`, `unshare`, `swap`, `retire`, and `release` from
   `specs/skeletal-animation/palette/golden/` through `SceneRegistry({profile:
   'PAL1'})`. Confirms palette-only uploads (`3,072` bytes on `single`, zero
   geometry/skin re-uploads), shared palette movement across leaves `12` and
   `31` while actor `20` stays untouched, swap/retire semantics, and full GPU
   resource sweep on `release`.
3. **Real PAL1 golden lit sequence**: Stages and commits `lit`, `lit-pose`,
   `lit-parent`, and `lit-map` (`op 14`, stride 12 with tangents). Verifies
   positions, unit normals, diffuse cosine (`1.0` -> `0.6`), tangents,
   `|dot(n, t)| <= 1e-4`, handedness `w = -1`, bitangent `(0, -1, 0)`, and
   ancestor group translation (`lit-parent`) with zero palette re-uploads.
   Includes a negative control confirming bind-vs-posed mismatch detection.
4. **R3 edge cases & upper-bound addressing**: Verifies 50/50 normal and
   tangent cancellation fallback to lane `0`, tangent-collinear-with-normal
   `anyPerpendicular` (`X -> Y -> Z` tie-break), `J = 256` max portable rig
   addressing (`texelFetch` at row `255`), 4 active influences, non-uniformly
   scaled and rotated ancestor `worldNormal` transforms, and zero WebGL 2
   resource leaks on `dispose()`.

## Observed baseline (macOS / Apple M4 Pro)

- **Browser / backend**: Chrome `159.0.8154.113`, `WebGL 2.0 (OpenGL ES 3.0 Chromium)`,
  `WebGL GLSL ES 3.00`, `ANGLE (Apple, ANGLE Metal Renderer: Apple M4 Pro)`.
- **Extensions**: `WEBGL_debug_renderer_info`, `OES_texture_float_linear`,
  `EXT_color_buffer_float` (none required by the core `RGBA32F` + `NEAREST` +
  `texelFetch` path).
- **Limits**: `MAX_VERTEX_TEXTURE_IMAGE_UNITS = 16`,
  `MAX_COMBINED_TEXTURE_IMAGE_UNITS = 32`, `MAX_TEXTURE_SIZE = 16384`,
  `MAX_VERTEX_ATTRIBS = 16`, `MAX_VERTEX_UNIFORM_VECTORS = 1024`,
  `MAX_UNIFORM_BLOCK_SIZE = 16384`,
  `MAX_TRANSFORM_FEEDBACK_INTERLEAVED_COMPONENTS = 128`,
  `MAX_TRANSFORM_FEEDBACK_SEPARATE_ATTRIBS = 4`,
  `MAX_TRANSFORM_FEEDBACK_SEPARATE_COMPONENTS = 4`.
- **Peak GPU-vs-CPU residuals** (R7 tolerance `1e-4`):
  - Shared golden sequence: `0` position and normal error.
  - Lit golden sequence: `2.38e-7` m position, `7.87e-8` normal, `1.91e-8`
    tangent, `3.58e-8` `|dot(n, t)|`.
  - Edge-case probe (`J = 256`, cancellation, non-uniform scale): `9.35e-8` m
    position, `3.15e-8` normal, `4.34e-8` tangent, `1.28e-8` `|dot(n, t)|`.
