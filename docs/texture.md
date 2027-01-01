# Textures and Mipmaps (`std/texture`)

`std/texture` generates RGBA8 mipmap chains, and normal maps from height maps,
in caller-owned storage. It is pure Kern with no `unsafe` blocks, no heap
allocations, no traps, and no hosted runtime entries, so it runs identically in
the interpreter, native builds, freestanding targets, and WebAssembly (`wasm32`
and `wasm64`). It reuses `std/color.Rgba8` for pixel representation and
`std/math` for IEEE-754 scalar classification and rounding.

```kern
module demo
import "std/color"
import "std/texture"

func build_checker_mips() -> Result[color.Rgba8, texture.Error] {
    // 2x2 black-and-white checkerboard in caller-owned RGBA8 storage.
    var base: [16]u8 = zero()
    expect(texture.set_pixel(base, 2usize, 2usize, 0usize, 0usize, color.rgb(0u8, 0u8, 0u8)))
    expect(texture.set_pixel(base, 2usize, 2usize, 1usize, 0usize, color.rgb(255u8, 255u8, 255u8)))
    expect(texture.set_pixel(base, 2usize, 2usize, 0usize, 1usize, color.rgb(255u8, 255u8, 255u8)))
    expect(texture.set_pixel(base, 2usize, 2usize, 1usize, 1usize, color.rgb(0u8, 0u8, 0u8)))

    // 2x2 (16 bytes) + 1x1 (4 bytes) = 20 bytes total.
    var chain: [20]u8 = zero()
    written := texture.generate_chain(2usize, 2usize, base, texture.Mode.SrgbStraight, chain)?
    expect(written == 20usize)

    mip1 := texture.level_desc(2usize, 2usize, 1usize)?
    match texture.level_pixel(chain, mip1, 0usize, 0usize) {
        // Linear-light 50% gray encodes to sRGB 188, not naive 128.
        Some(c) => return Ok(c)
        None => return Err(texture.Error.InvalidLevel)
    }
}
```

## Public API

| declaration | description |
|---|---|
| `texture.bytes_per_pixel` | `4usize` (`[r, g, b, a]` byte stride per pixel). |
| `texture.max_levels` | `64usize` (maximum mip levels for any 64-bit `usize` dimension). |
| `texture.Mode` | `SrgbStraight`, `SrgbPremultiplied`, `LinearStraight`, `LinearData`, `NormalMap`. |
| `texture.Error` | `InvalidDimensions`, `Overflow`, `InvalidSrcLen`, `InvalidLevel`, `ShortBuffer(usize)`. |
| `texture.HeightError` | `InvalidStrength` or `Texture(Error)`. |
| `texture.Edge` | `Clamp`, `Repeat`: the neighbors of border texels in `height_to_normal`. |
| `texture.Level { width, height, offset, byte_len }` | Dimensions, byte offset, and byte length of one level in a contiguous chain. |
| `texture.LinearRgba { r, g, b, a }` | Normalized linear-light `f64` RGBA pixel (`0.0..=1.0` for standard 8-bit inputs). |
| `texture.next_dim(dim: usize) -> usize` | Next level extent along one axis: `0` for `0`, `1` for `1`, `dim / 2` for `dim >= 2`. |
| `texture.rgba_byte_len(width, height) -> Result[usize, Error]` | Exact `width * height * 4` byte length with checked `usize` arithmetic. |
| `texture.level_count(width, height) -> Result[usize, Error]` | Full chain length `1 + floor(log2(max(width, height)))`. |
| `texture.chain_byte_len(width, height) -> Result[usize, Error]` | Exact sum of all level byte lengths in a contiguous chain. |
| `texture.level_desc(width, height, level) -> Result[Level, Error]` | Descriptor for mip level `level` (`0` is the base level). |
| `texture.chain_levels(width, height, dst: edit[]Level) -> Result[usize, Error]` | Fills descriptors for all levels `0..count` into `dst`. |
| `texture.srgb_u8_to_linear(v: u8) -> f64` | Exact IEC 61966-2-1 EOTF for an 8-bit sRGB channel. |
| `texture.linear_to_srgb_u8(v: f64) -> u8` | Exact IEC 61966-2-1 OETF with round-half-up quantization to `u8`. |
| `texture.rgba_to_linear(c: color.Rgba8) -> LinearRgba` | Converts sRGB RGB and linear alpha to normalized linear-light `f64`. |
| `texture.linear_to_rgba(c: LinearRgba) -> color.Rgba8` | Converts linear-light RGB and alpha back to `color.Rgba8`. |
| `texture.pixel(rgba, width, height, x, y) -> Option[color.Rgba8]` | Reads pixel `(x, y)` from a tightly packed RGBA8 buffer. |
| `texture.set_pixel(rgba, width, height, x, y, c) -> bool` | Writes `c` at `(x, y)` in a tightly packed RGBA8 buffer. |
| `texture.level_pixel(chain, level, x, y) -> Option[color.Rgba8]` | Reads pixel `(x, y)` from `level` inside a mipmap chain buffer. |
| `texture.height_to_normal(w, h, height_rgba, strength, edge, dst) -> Result[usize, HeightError]` | Converts a height map to a tangent-space normal map of the same size at the front of `dst`. |
| `texture.downsample(src_w, src_h, src_rgba, mode, dst) -> Result[usize, Error]` | Filters one level into `(next_dim(src_w), next_dim(src_h))` at the front of `dst`. |
| `texture.generate_chain(w, h, base_rgba, mode, dst) -> Result[usize, Error]` | Copies level 0 from `base_rgba` into `dst` and generates levels `1..count - 1`. |
| `texture.generate_chain_in_place(w, h, mode, storage) -> Result[usize, Error]` | Reads level 0 already at the front of `storage` and generates levels `1..count - 1` after it. |

## Pixel and Chain Layout

Pixels are tightly packed RGBA8 bytes (`[r, g, b, a]`, matching
`std/color.to_bytes`, `std/color.from_bytes`, and `std/png.Format.Rgba`),
ordered by rows from the top and columns from the left with no row padding. The
row stride of every level is exactly `width * 4` bytes. Remove any padding, such
as WebGPU's 256-byte row alignment, before calling: a padded source has the
wrong length and returns `InvalidSrcLen`. `generate_chain_in_place` has no
separate source length to check, so it would read padded rows as pixels.

A contiguous mipmap chain stores level `0` at byte offset `0`, followed
immediately by levels `1..level_count - 1`. Each level `k + 1` has dimensions
`(next_dim(w_k), next_dim(h_k))`, halving with floor division and clamping at
`1`, until `1 x 1` is reached (matching WebGPU, Vulkan, OpenGL, and Direct3D).
For example, a `5 x 3` base texture produces three levels:

| level | dimensions | offset | byte length |
|---|---|---:|---:|
| 0 | `5 x 3` | 0 | 60 |
| 1 | `2 x 1` | 60 | 8 |
| 2 | `1 x 1` | 68 | 4 |

`generate_chain` copies level `0` verbatim from `base_rgba` before filtering
levels `1..count - 1`. `generate_chain_in_place` reads level `0` directly from
`storage[0 : width * height * 4]` without copying or modifying it, avoiding an
extra full-resolution copy when the caller has already written the base image
into the chain buffer.

```kern
module inplace_demo
import "std/texture"

func build_linear_data_in_place() -> Result[usize, texture.Error] {
    // 4x2 ORM/data texture: level 0 (32 B) + level 1 (8 B) + level 2 (4 B) = 44 B.
    var storage: [44]u8 = zero()
    for i in 0usize..32usize {
        storage[i] = 128u8
    }
    return texture.generate_chain_in_place(4usize, 2usize, texture.Mode.LinearData, storage)
}
```

## Color Space and Alpha Modes (`Mode`)

Choosing the right `Mode` is essential for physically correct rendering:

- **`Mode.SrgbStraight`** (albedo, base color, diffuse, UI sprites, PNG RGBA):
  RGB channels are decoded from sRGB to linear light via the exact IEC 61966-2-1
  EOTF (`srgb_u8_to_linear`). Each texel's linear RGB is premultiplied by its
  linear alpha `a` before spatial weighting, then divided by the weighted alpha
  sum (`sum_wa`) and re-encoded to sRGB (`linear_to_srgb_u8`). Fully
  transparent texels (`a == 0`) contribute zero weight to RGB, eliminating dark
  or colored halos around alpha edges. When `sum_wa == 0.0` (all contributing
  texels have `a == 0`), the output is canonical transparent black
  `(0, 0, 0, 0)`. When `sum_wa > 0.0`, the unpremultiplied linear RGB is
  retained even if the quantized output alpha rounds to `0`.
- **`Mode.SrgbPremultiplied`** (premultiplied-alpha sRGB color textures):
  RGB channels are already premultiplied in linear light before sRGB encoding.
  RGB is decoded via the sRGB EOTF, all four channels are averaged directly with
  the spatial weights, and RGB is re-encoded via the sRGB OETF. RGB is not
  clamped to alpha, so additive/emissive premultiplied texels (`rgb > a`) are
  preserved.
- **`Mode.LinearStraight`** (linear-space color with straight alpha):
  Applies the same premultiply–filter–unpremultiply alpha weighting as
  `SrgbStraight`, without the sRGB transfer function. Transparent zero output
  yields `(0, 0, 0, 0)`.
- **`Mode.LinearData`** (metallic/roughness/AO, height, masks, generic
  4-channel numeric data):
  All four channels are filtered independently as linear scalar quantities in
  `0..=255`, with no sRGB transfer function and no alpha weighting. A zero value
  in channel 3 (`a == 0`) never attenuates or zeroes channels 0–2 (`r, g, b`).
  Do not use it for normal maps: averaged normals are shorter than unit length.
- **`Mode.NormalMap`** (tangent-space normal maps):
  RGB holds a linear unit vector. The vectors are averaged and the average is
  renormalized; alpha is filtered as in `LinearData`. See
  [Normal Maps](#normal-maps-modenormalmap).

### Normal Maps (`Mode.NormalMap`)

Each RGB channel stores a component as `n = 2 * c / 255 - 1`, the usual UNORM8
encoding of glTF, WebGPU, and OpenGL. There is no sRGB transfer function. Every
output normal is the area-weighted average of its source vectors, scaled back to
unit length and rounded to the nearest code (ties up).

```kern
module normal_demo
import "std/color"
import "std/texture"

func merge_slopes() -> Result[color.Rgba8, texture.Error] {
    // Two normals leaning 60 degrees left and right of +Z.
    var base: [8]u8 = zero()
    expect(texture.set_pixel(base, 2usize, 1usize, 0usize, 0usize, color.rgb(17u8, 128u8, 191u8)))
    expect(texture.set_pixel(base, 2usize, 1usize, 1usize, 0usize, color.rgb(238u8, 127u8, 191u8)))

    var mip: [4]u8 = zero()
    written := texture.downsample(2usize, 1usize, base, texture.Mode.NormalMap, mip)?
    expect(written == 4usize)
    match texture.pixel(mip, 1usize, 1usize, 0usize, 0usize) {
        // (128, 128, 255) points along +Z. LinearData would give b = 191, half as long.
        Some(c) => return Ok(c)
        None => return Err(texture.Error.InvalidLevel)
    }
}
```

- **Cancellation.** Opposite normals can average to nothing. Rounding to 8 bits
  moves a vector by up to `sqrt(3) / 255` (about `0.0068`), so an average no
  longer than that has no meaningful direction and becomes the flat normal
  `(128, 128, 255)`, the nearest encoding of `(0, 0, 1)`. The weighted
  component sums are exact integers in `f64` when
  `255 × width × height ≤ 2^53`, so adding those terms in a different
  order gives the same sums.
- **Uniform areas.** Where all source texels are equal and already unit length
  to 8-bit precision, they are kept exactly, so flat and evenly tilted areas do
  not drift from level to level. Equal texels of any other length are
  normalized.
- **Unnormalized input.** Source vectors are averaged as stored, so a short one
  counts for less. Level `0` is copied or left in place as it is and is never
  renormalized.
- **Alpha.** Alpha is averaged on its own, so packed height or roughness
  survives and `a == 0` does not hide a normal.
- **Green up or down.** Both conventions work, since a flipped Y only mirrors
  the vectors. All three components must be stored: two-channel maps that
  rebuild Z in the shader need it filled in first.
- **Roughness.** Renormalizing discards how much the normals spread, so distant
  bumpy surfaces can look too shiny. This mode does not adjust roughness.

### Normal Maps from Height Maps (`height_to_normal`)

`height_to_normal` writes level `0` of a normal map. Write it to the front of a
chain buffer, and `generate_chain_in_place` with `Mode.NormalMap` adds the
other levels:

```kern
module height_demo
import "std/texture"

func bump_mips(heights: view[]u8, chain: edit[]u8) -> Result[usize, texture.HeightError] {
    // A 64x64 tile whose white is 4 texels above its black.
    level_0 := texture.height_to_normal(
        64usize, 64usize, heights, 4.0f64, texture.Edge.Repeat, chain
    )?
    expect(level_0 == 16384usize)
    match texture.generate_chain_in_place(64usize, 64usize, texture.Mode.NormalMap, chain) {
        Ok(n) => return Ok(n)
        Err(e) => return Err(texture.HeightError.Texture(e))
    }
}
```

Convert the full-size height map and filter the normals, as above. Converting
each level of a height mipmap chain with the same `strength` makes the small
levels too steep, because their texels are larger.

- **Input.** Red is the height, from `0` (low) to `255` (high), and is read as
  linear data with no sRGB decoding. Green and blue are ignored, so a gray image
  works as it is. Alpha is copied to the output.
- **Direction.** `+X` points right, `+Y` points up the image (towards row `0`),
  and `+Z` points out of the surface. This is the green-up convention of glTF
  and OpenGL. Normals lean away from higher ground: `n = normalize(-dh/dx,
  -dh/dy, 1)`. Ground that rises to the right has red below 128, and ground that
  rises down the image has green above 128. For green-down (Direct3D style)
  maps, replace each green byte `g` with `255 - g`.
- **Strength.** `strength` is the height of `255` above `0`, measured in texels,
  so a step of `d` codes between neighbors is a slope of `strength * d / 255`.
  `0` gives a flat map, and a negative value swaps high and low. Any finite
  value works. To keep the same look at twice the resolution, double it.
- **Slopes.** Each slope is the central difference of the two neighbors along
  the axis. A pattern that alternates every texel has equal neighbors, so it
  comes out flat. Heights have only 256 steps: a gentle slope at high strength
  shows terraces, which blurring an 8-bit image cannot fully remove.
- **`Edge.Clamp`.** At a border the slope is taken between the border texel and
  the one inside it, over their distance of one texel. An even ramp therefore
  keeps the same normal up to the border.
- **`Edge.Repeat`.** Neighbors wrap to the opposite border, so a tiling height
  map gives a tiling normal map with no seam. Use it with a repeating sampler.
- **Small sizes.** An axis of one texel has no slope. Under `Repeat`, neither
  has an axis of two, since both neighbors are the same texel.

Equal heights give exactly `(128, 128, 255)`. Each output is a unit vector
rounded to the nearest code (ties up), so `Mode.NormalMap` keeps flat and evenly
sloped areas exactly.

### Exact 8-bit sRGB Transfer Functions

`srgb_u8_to_linear` uses a 256-entry `f64` lookup table of the IEC 61966-2-1
EOTF:

```text
s = v / 255
if s <= 0.04045 { s / 12.92 } else { ((s + 0.055) / 1.055)^2.4 }
```

`linear_to_srgb_u8` uses binary search over the 255 exact half-step decision
thresholds `EOTF((k + 0.5) / 255)` for `k in 0..255`. Because the IEC 61966-2-1
OETF and EOTF are strictly increasing inverses across all 255 quantization
boundaries, this produces exact round-half-up 8-bit sRGB encoding with zero
polynomial approximation error and exact round-trip identity
`linear_to_srgb_u8(srgb_u8_to_linear(v)) == v` for every `v in 0..=255`.

## Odd Dimensions (Polyphase Box Filter)

Along each axis independently, downsampling `src_dim` to `dst_dim = next_dim(src_dim)`
uses the exact continuous area-coverage box filter:

- **`src_dim == 1` (`dst_dim == 1`):** 1 tap at `0` with weight `1`.
- **Even `src_dim == 2 * dst_dim`:** 2 taps at `2x, 2x + 1` with equal weights
  `1, 1` (sum `2`).
- **Odd `src_dim == 2 * dst_dim + 1` (`dst_dim >= 1`):** 3 taps at
  `2x, 2x + 1, 2x + 2` with exact integer weights `(dst_dim - x, dst_dim, x + 1)`
  (sum `src_dim`).

In 2D, the kernel is the tensor product of the horizontal and vertical taps (at
most `3 x 3 = 9` taps per output pixel), computed directly in registers with no
scratch buffer. This guarantees:

- Every source texel contributes equal total weight (`dst_dim / src_dim` per
  axis), so edge columns and rows are never dropped on odd dimensions (for
  example, `3 x 3 -> 1 x 1` averages all 9 texels equally).
- Exact left–right flip, top–bottom flip, and transpose symmetry.
- Exact preservation of uniform solid-color textures across every mip level. In
  `NormalMap` this holds for unit-length normals.

## Guarantees and Errors (`texture.Error`)

Every sizing, conversion, and generation function uses checked `usize` arithmetic and
validates all preconditions before writing a single byte to any `edit` slice.
Failing calls leave the destination slice completely unchanged, and succeeding
calls never modify trailing elements past the returned count.

| variant | meaning |
|---|---|
| `InvalidDimensions` | `width == 0` or `height == 0`. |
| `Overflow` | `width * height`, `* 4`, or a cumulative mip chain offset/length overflows `usize`. |
| `InvalidSrcLen` | `len(src_rgba) != width * height * 4`. |
| `InvalidLevel` | `level >= level_count(width, height)`. |
| `ShortBuffer(need)` | Destination slice is shorter than `need` (bytes for pixel buffers, entries for `chain_levels`). |

`height_to_normal` wraps the errors above in `HeightError.Texture` and returns
`HeightError.InvalidStrength` for NaN or infinite strength.

For `downsample`, validation order is: `InvalidDimensions`, `Overflow`,
`InvalidSrcLen`, `ShortBuffer`. For `generate_chain`: `InvalidDimensions`,
`Overflow`, `InvalidSrcLen`, `ShortBuffer`. For `generate_chain_in_place`:
`InvalidDimensions`, `Overflow`, `ShortBuffer`. For `height_to_normal`:
`InvalidDimensions`, `Overflow`, `InvalidSrcLen`, `InvalidStrength`,
`ShortBuffer`. For `level_desc`:
`InvalidDimensions`, `InvalidLevel`, `Overflow`. For `chain_levels`:
`InvalidDimensions`, `Overflow`, `ShortBuffer`.
