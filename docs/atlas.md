# Texture Atlas Packing (`std/atlas`)

`std/atlas` deterministically packs rectangular sprites and texture tiles into
fixed-size atlas pages with caller-selected gutter padding and pixel-center UV
coordinates. It works entirely over caller-owned slices, allocates nothing,
contains no `unsafe` code, uses checked arithmetic throughout, and runs
identically in the interpreter, native programs, freestanding images, and
WebAssembly (`wasm32` and `wasm64`).

```kern
module demo
import "std/atlas"

func pack_sprites() -> Result[atlas.Report, atlas.Error] {
    sprites := [
        atlas.size(64u32, 64u32),
        atlas.size(32u32, 48u32),
        atlas.size(48u32, 16u32),
        atlas.size(16u32, 16u32)
    ]
    cfg := atlas.config(128u32, 128u32, 2u32)
    var placements: [4]atlas.Placement = zero()
    var slots: [4]atlas.Slot = zero()
    var free: [5]atlas.Rect = zero()  // atlas.free_capacity(4usize) == 5
    return atlas.pack(cfg, sprites, placements, slots, free)
}
```

## Functions and Types

| Function / Method | Purpose | Caller storage for `n` sprites |
| --- | --- | --- |
| `config(width, height, gutter)` | Builds a default `Config` (`allow_rotation: false`, `Order.LargestSide`, `Origin.TopLeft`). | none |
| `free_capacity(n)` | Returns `n + 1` (checked), the free-rectangle count guaranteed to suffice for `n` placements. | none |
| `pack(cfg, sprites, placements, slots, free)` | Packs all sprites into one fixed-size page (`page == 0`). Writes `placements[i]` for `sprites[i]`. | `n` `Placement`s, `n` `Slot`s, `n + 1` `Rect`s |
| `pack_pages(cfg, max_pages, sprites, placements, slots, free)` | Packs all sprites across `1..=max_pages` fixed-size pages, reusing `free` across pages. | `n` `Placement`s, `n` `Slot`s, `n + 1` `Rect`s |
| `Packer.init(cfg, free)` / `Packer.insert(sprite, free)` / `Packer.reset(free)` | Incremental single-page packing for streaming tiles or glyph caches. | `>= 1` `Rect` (`n + 1` guarantees `n` inserts) |
| `uv_pixel_center(rect, w, h, origin)` | Computes half-texel-inset pixel-center UVs for a content rectangle. | none |
| `uv_texel_edges(rect, w, h, origin)` | Computes outer texel-edge UVs `[x / w, (x + width) / w]` without inset. | none |
| `uv_corners(uv, origin, rotated)` / `Placement.corners(origin)` | Maps an atlas UV box to the four sprite-local corners in clockwise order (`top_left`, `top_right`, `bottom_right`, `bottom_left`). | none |
| `padded_size(size, gutter)` / `padded_rect(rect, gutter)` | Expands a sprite size or content rectangle by `gutter` texels on all four sides (checked). | none |
| `texel_center(coord, extent)` | Returns `(coord + 0.5) / extent` for a single texel index. | none |
| `Rect.overlaps(other)` / `Rect.contains(other)` / `Rect.right()` / `Rect.bottom()` / `Rect.area()` | Overflow-safe half-open rectangle queries. | none |

`slots` and `free` may be longer than required, and their contents before or
after a batch call have no meaning. When `sprites` is empty, `pack` and
`pack_pages` return an empty `Report` (`placed: 0`, `pages: 0`) without needing
any `free` entries.

## Gutter Padding

Every sprite reserves `gutter` exclusive texels on all four sides:

- Content rectangle: `rect = [x, x + w) x [y, y + h)`.
- Padded footprint: `padded = [x - gutter, x + w + gutter) x [y - gutter, y + h + gutter)`.

Every placement's `padded` footprint lies wholly inside `[0, width) x [0, height)`
and is pairwise disjoint from every other placement's `padded` footprint on the
same page. Adjacent sprites therefore have at least `2 * gutter` texels between
their content regions, giving each sprite its own private `gutter`-texel margin
for edge extrusion or mipmap bleed without clobbering a neighbor or crossing the
atlas border. Setting `gutter = 0` packs content rectangles flush with zero
wasted texels.

## Pixel-Center UVs and Orientation

In linear texture filtering, sampling at outer texel edges blends with adjacent
texels. `std/atlas` computes pixel-center (half-texel-inset) UVs in `f64`, where
every `u32` coordinate plus `0.5` is exact before the single division:

- `u0 = (x + 0.5) / atlas_width`
- `u1 = (x + width - 1 + 0.5) / atlas_width`
- `Origin.TopLeft` (WebGPU, Vulkan, Metal, Direct3D, top-down image rows):
  `v0 = (y + 0.5) / atlas_height`, `v1 = (y + height - 1 + 0.5) / atlas_height`.
- `Origin.BottomLeft` (OpenGL, WebGL, Three.js `flipY`):
  `v0 = (atlas_height - (y + height) + 0.5) / atlas_height`,
  `v1 = (atlas_height - 1 - y + 0.5) / atlas_height`.

Computing the flipped integer row indices before dividing avoids `1.0 - v`
cancellation near `v = 1` and ensures `v0 == v1` bit-for-bit on 1-texel-tall
sprites. For every valid rectangle, `0.0 < u0 <= u1 < 1.0` and
`0.0 < v0 <= v1 < 1.0`.

When `allow_rotation` is enabled, a non-square sprite may be placed rotated 90
degrees clockwise (`placement.rotated == true`), swapping its placed width and
height in `placement.rect`. Use `placement.corners(cfg.origin)` to obtain the
four sprite-local corner UVs in clockwise order (`top_left`, `top_right`,
`bottom_right`, `bottom_left`) with both `origin` and rotation applied:

```kern
module corners_demo
import "std/atlas"

func sample_corners() -> Result[atlas.UvCorners, atlas.Error] {
    sprites := [atlas.size(30u32, 10u32)]
    cfg := atlas.config(16u32, 36u32, 1u32)
    cfg.allow_rotation = true
    cfg.origin = atlas.Origin.BottomLeft
    var placements: [1]atlas.Placement = zero()
    var slots: [1]atlas.Slot = zero()
    var free: [2]atlas.Rect = zero()
    atlas.pack(cfg, sprites, placements, slots, free)?
    return Ok(placements[0usize].corners(cfg.origin))
}
```

## Deterministic Ordering and Algorithm

Batch packing uses Guillotine Best Short Side Fit with Shorter Leftover Axis
splitting and immediate exact-edge free-rectangle coalescing:

- **Input ordering (`Config.order`).**
  - `Order.LargestSide`: sorts by `max(w, h)` descending, then `min(w, h)`
    descending, then `h` descending, then original input index ascending.
  - `Order.Area`: sorts by `w * h` (`u64`) descending, then `max(w, h)`
    descending, then `h` descending, then original input index ascending.
  - `Order.Input`: keeps caller order unchanged; single-page `pack` with
    `Order.Input` produces the exact same placements as incremental
    `Packer.insert` called in the same sequence.
- **Candidate tie-breaking.** Among all fitting free rectangles, selection
  minimizes `(short_leftover_side, long_leftover_side, y, x, rotated)`, which is
  a strict total order over disjoint rectangles.
- **Output ordering.** Batch `pack` and `pack_pages` always write
  `placements[i]` for `sprites[i]`, with `placements[i].index == u32(i)`.
- **Memory bound.** Splitting one free rectangle produces at most two
  sub-rectangles (net `+1`), and coalescing only reduces the count, so `n + 1`
  free rectangles always suffice for `n` sprites across any number of pages.

## Multi-Page and Incremental Packing

Use `pack_pages` when a sprite set may span multiple fixed-size pages, or
`Packer` when sprites arrive incrementally (for example, font glyphs):

```kern
module incremental_demo
import "std/atlas"

func stream_tiles() -> Result[u32, atlas.Error] {
    cfg := atlas.config(64u32, 64u32, 1u32)
    var free: [8]atlas.Rect = zero()
    packer := atlas.Packer.init(cfg, free)?
    p0 := packer.insert(atlas.size(16u32, 16u32), free)?
    p1 := packer.insert(atlas.size(16u32, 16u32), free)?
    if p0.padded.overlaps(p1.padded) { return Err(atlas.Error.CorruptState) }
    return Ok(packer.placed)
}
```

## Errors

All dimension, gutter, coordinate, area, and capacity calculations use checked
arithmetic. Every failing batch call leaves `placements` untouched, and every
failing `Packer.insert` leaves both `Packer` and `free` untouched.

| `atlas.Error` | Cause |
| --- | --- |
| `InvalidAtlas` | Atlas `width == 0`, `height == 0`, or `max_pages == 0`. |
| `InvalidGutter` | `2 * gutter >= atlas.width` or `2 * gutter >= atlas.height` (no positive sprite can fit). |
| `InvalidSprite` | A sprite has `width == 0` or `height == 0`. |
| `InvalidRect` | A rectangle passed to `uv_*` or `padded_rect` has `width == 0` or `height == 0`. |
| `OutOfBounds` | A texel coordinate or rectangle lies outside the atlas (or `rect.x < gutter` / `rect.y < gutter` in `padded_rect`). |
| `Overflow` | Checked `u32`, `u64`, or `usize` addition or multiplication overflowed. |
| `TooLarge` | A sprite plus `2 * gutter` does not fit in an empty atlas page (accounting for `allow_rotation`). |
| `NoSpace` | Sprites do not fit in the remaining free space (or exceed `max_pages`). |
| `LengthMismatch` | `len(placements) != len(sprites)`. |
| `Capacity` | `slots` or `free` is too short, or the sprite count exceeds `u32`. |
| `CorruptState` | `Packer.free_len > len(free)` or an active entry in `free` is empty or out of atlas bounds. |
