# Level of detail (`std/lod`)

`std/lod` selects level of detail in two ways:

- **Sphere outline error** (`choose`, `update`, `error`, `image_choose`,
  `image_update`, `image_error`, `update_visible_icospheres_into`): chooses
  which subdivision level of [`std/icosphere`](icosphere.md) to draw (`least` =
  coarsest to `most` = finest) so its outline stays within a pixel error bound.
- **[Adaptive scene LOD](#adaptive-scene-lod)** (`projected_size`,
  `projected_sphere_size`, `projected_aabb_size`, `band_choose`, `band_update`,
  `select_visible_boxes_into`, `update_visible_boxes_into`,
  `select_visible_spheres_into`, `update_visible_spheres_into`): chooses
  discrete LOD bands (`0` = finest, `len(thresholds)` = coarsest) from
  projected screen diameter in pixels, with per-object temporal hysteresis over
  visible IDs such as [`std/cull`](cull.md) output.

The module allocates nothing, contains no `unsafe` code and runs in the
interpreter, native programs, freestanding images and WebAssembly.

```kern
module demo
import "std/geometry"
import "std/linalg"
import "std/lod"

func levels() -> Result[(), lod.Error] {
    // 1,080 pixels high, with a vertical field of view of 60 degrees
    half := linalg.sin_cos(linalg.radians(30.0f64))
    camera := lod.perspective(540.0f64 * half.cos / half.sin, 0.1f64)
    limits := lod.Limits { tolerance: 0.5f64, least: 1u32, most: 6u32 }
    level := limits.least
    for distance in [100.0f64, 10.0f64, 3.0f64, 2.0f64, 1.05f64] {
        center := geometry.vec3(0.0f64, 0.0f64, -distance)
        level = lod.update(camera, center, 1.0f64, limits, level, 0.2f64)?
        print_u64(u64(level))
        println()
    }
    return Ok(())
}

func main() -> i32 {
    match levels() {
        Ok(x) => return 0i32
        Err(e) => return 1i32
    }
}
```

```text
2
3
4
5
6
```

## Functions

| Function | Result |
| --- | --- |
| `perspective(focal, near)` | A perspective `Camera`. |
| `orthographic(scale, near)` | An orthographic `Camera`. |
| `choose(camera, center, radius, limits)` | The coarsest level within the tolerance, or `limits.most` if none is. |
| `update(camera, center, radius, limits, previous, slack)` | The same, but keeps `previous` while it is good enough and not much too fine. |
| `error(camera, center, radius, level)` | An upper bound of the error of a level, in pixels. |
| `image_choose`, `image_update`, `image_error` | The same three for an [`Image`](#spheres-next-to-the-camera) instead of a camera. They leave out errors that the image cannot show. |

`center` is in view space: the camera is at the origin and looks along -z, as
with `linalg.Mat4.look_at`. `radius` is in the same units, after any scaling.

**Camera.** `focal` is half the image's height in pixels over the tangent of
half the vertical field of view. `scale` is how many pixels a unit of length
takes. For either, with a projection matrix `p` of `std/linalg`, it is
`p.m[5] * height / 2`. Use the pixels of the framebuffer, not CSS pixels. If
pixels are not square, use the larger of that and `p.m[0] * width / 2`.

**Limits.** `tolerance` is in pixels. Half a pixel is a good default;
[the benchmark](../bench/icosphere/README.md#choosing-a-level) says when to use
another. `least` and `most` are the levels you have built. `most` wins over
the tolerance, and `error` tells by how much it misses. Levels go up to
`icosphere.max_level`, 13, but 6 is enough for most scenes.

## Stopping flicker

A sphere that hovers at the limit between two levels would switch in every
frame. Keep the level of each sphere, and pass it to `update` as `previous`:

- It refines as soon as `choose` would, so the error never gets worse than
  with `choose`.
- It goes back to a coarser level only when the error of that level is below
  `tolerance * (1 - slack)`. With a slack of 0.2, a distant sphere must shrink
  by 20% from where it was refined.

Values from 0.1 to 0.3 are good. A slack of 0 is the same as `choose`. For
a new sphere, pass `least`. After a change of `limits` the old level is still
fine to pass, because the result is always within the limits.

## Spheres next to the camera

`error` is about the whole outline. Next to the camera much of that can be far
outside the image, where a perspective view is stretched without limit. Then
`choose` takes `most` for an error that nobody sees. If you know the size of the
image, use the functions that take an `Image`:

```kern
module demo
import "std/geometry"
import "std/lod"

func compare() -> Result[(), lod.Error] {
    camera := lod.perspective(935.0f64, 0.1f64)
    image := lod.Image { camera: camera, width: 1920.0f64, height: 1080.0f64 }
    limits := lod.Limits { tolerance: 0.5f64, least: 1u32, most: 6u32 }
    // a large sphere beside the camera: its far edge is outside the image
    center := geometry.vec3(8.0f64, 0.0f64, -4.5f64)
    print_u64(u64(lod.choose(camera, center, 4.35f64, limits)?))
    println()
    print_u64(u64(lod.image_choose(image, center, 4.35f64, limits)?))
    println()
    return Ok(())
}

func main() -> i32 {
    match compare() {
        Ok(x) => return 0i32
        Err(e) => return 1i32
    }
}
```

```text
6
5
```

`image_error` is never above `error`, so `image_choose` never takes a finer level
than `choose`. If the near plane does not cut the sphere, both give the same in an
orthographic view, and for a sphere whose whole outline is well inside the image.

**Size.** `width` and `height` are in the pixels that `focal` or `scale` counts.
With a symmetric perspective matrix `p` and the camera's `focal`, they are
`2 * focal / p.m[0]` and `2 * focal / p.m[5]`, also if pixels are not square. The
axis of the view must go through the middle of the image. If it does not, as
in VR, give the size of a centered image that contains the real one: twice the
distance from the axis to the farther side, in each direction. A size that is
too large is safe. One that is too small is not.

**Near plane.** The plane may cut the sphere, as long as the cut is beside the
image. If the image may show it, or if the camera is inside the sphere, there is
no bound: `image_error` is infinite and `image_choose` returns `most`. More
triangles are no cure for a visible cut. Where the edge of the hole meets the
outline, a mesh can show what the true sphere has nowhere near. Keep the camera
at least `near / cos(h)` from the surface, where `h` is the angle from the axis to
a corner of the image, or make `near` smaller. From there on no cut is visible.

**Slack.** `image_update` applies slack to the visible cut and to the sphere's
surface, as a part of the radius. So near a large sphere it may keep a finer
level than `image_choose` needs.

**Least level.** A close sphere can fill the image, with no outline in it. Its
error is small then, but its shading may still need triangles. Set `least` for that.

### What it saves

These are triangles a frame in the [camera flight](../bench/lod/README.md): 10,000
spheres, 1,200 frames of 1920 × 1080, half a pixel, levels 0 to 6.

| Chosen by | Triangles a frame | Most in a frame | Of close spheres |
| --- | ---: | ---: | ---: |
| `choose` | 279,704 | 489,280 | 14,268 |
| `image_choose` | 260,695 | 416,460 | 7,509 |
| `update`, slack 0.2 | 295,592 | 495,320 | |
| `image_update`, slack 0.2 | 275,637 | 446,120 | |

That is 6.8% fewer, and 47% fewer for close spheres: the 209 that `error` finds
not good enough at level 6, counted once for each frame. For three of them
`image_error` is above half a pixel too, at most 0.57. The real meshes of all
209 were drawn at levels 4 to 8, and none was off by more than its bound. The
program is a changed copy of `bench/lod/close` at commit `19e18767`. No times were
measured.

## At the edges

| Case | Result |
| --- | --- |
| Away from the middle of a perspective view | A finer level, because the image is stretched there. An orthographic view has no such effect. |
| Close to the camera | A finer level. The error grows faster than the image. |
| The near plane touches or cuts the sphere, or the camera is inside | `most`. `error` is infinite. |
| All of the sphere is behind the near plane | `least`. `error` is 0, as nothing is drawn. |

This is for the functions that take a camera. [Those for an image](#spheres-next-to-the-camera)
differ where the near plane cuts the sphere beside the image.

`update` applies its slack to the near plane too, as a part of the radius. So
a sphere that trembles there does not flicker either.

An orthographic near plane may be at the camera or behind it, so `near` may be
0 or negative. For perspective it must be above 0.

## Errors

| `Error` | Meaning |
| --- | --- |
| `Camera` | `focal`, `scale` or `near` is infinite or NaN. Or the first two are not above 0, or a perspective `near` is not. Or the size of an `Image` is not finite and above 0, or overflows when divided by `focal` or `scale`. |
| `Sphere` | The center is not finite, or the radius is not finite and above 0. |
| `Levels` | A level is above 13, or `least` is above `most`. |
| `Tolerance` | The tolerance is not finite and above 0, or `slack` is not at least 0 and below 1. |

They are checked in this order.

## Why the bound holds

The mesh of a level is convex. It is inside the true sphere, and around
a smaller one with the same center that touches its deepest triangle. So its
outline is between the outlines of those two. The radius of the smaller one is
`k = 1 - depth` times the other's, where `depth` is `0.3 / 4^level`. The
benchmark measured that up to level 8, and the tests work it out to level 10.
A further `2^-23` covers the rounding of `f32` vertices.

In an orthographic view the outlines are circles, and the error is at most
`scale * radius * depth`.

In a perspective view, let `c` be the angle from the view's axis to the
center, and `a` and `b` the angular radii of the two spheres. Take a point `p`
of the true outline and the point `q` of the mesh's on the same arc from the
center. They are at most `a - b` apart. For unit vectors, the distance between
the images is at most `focal * |p × q| / (cos p * cos q)`, with the angles from
the axis. These are at most `c + a` and `c + b`, so the error is at most

```text
focal * sin(a - b) / (cos(c + a) * cos(c + b)) = focal * (tan(c + a) - tan(c + b))
```

That is the error at the sphere's far edge if the deepest triangle is there
and seen edge on. So no smaller bound holds for all rotations. The code uses
an equal form with square roots only.

### In the image

`image_error` bounds how far a wrong place in the image is from either outline,
along an arc from the center. That outline point may be outside the image.

Let `h` be the angle from the axis to a corner of the image, and `d = a - b`. Take
an arc from the center, and on it a wrong place `x` in the image, between `p` and
`q`. `x` is at most at the angle `h`, and it is at most `d` from `p` and from `q`.
So neither of those is beyond `h + d`, and the bound above becomes

```text
focal * sin(d) / (cos(h + d) * cos(h)) = focal * (tan(h + d) - tan(h))
```

If `c + b` is less than `h`, the first bound is the smaller one, and is used. If
`h + d` is 90° or more, this one does not exist.

The near plane does not change that while its visible part, a rectangle, is
outside the true sphere. The part of the sphere in the view is convex. So, if it
does not touch the rectangle, all of it is before the plane or all of it is beyond.
The same is true of the mesh, which is inside the sphere.

The bound is almost reached when the near side of a sphere just enters a corner. It
takes the circle through the corners for the image, so it can be much too large at
the middle of a side.

This uses the same `depth` as `error`, with the same evidence for it. Both are
computed in `f64`, without an allowance for its rounding, except that the tests
for a visible cut are strict by `2^-40` of the largest length.

## Limits

- The bound is for the outline. With normals interpolated across triangles,
  the inside of the image shows little error at any level. Flat shading, and
  textures or displacement, are not covered.
- The sphere must have the same scale in all directions.
- The far plane is ignored, and without an `Image` the sides of the view are
  too. Cull with [`std/frustum`](frustum.md) first. Without an `Image`, a huge
  sphere that reaches far outside the view gets a finer level than its visible
  part needs. So may a sphere at a grazing angle.
- The tests project levels 0 to 5 only. From about level 11 on, the rounding
  of `f32` vertices is as large as the depth of the triangles. The rounding
  on a GPU is not part of the bound at any level.
- With several views, such as stereo or a shadow map, use the highest of their
  levels. Each needs its own `Image`.

## Adaptive scene LOD

For general scene objects (buildings, trees, vehicles, props) with discrete
mesh tiers, choose bands from projected screen diameter in pixels. All storage
belongs to the caller, and batch functions touch only objects referenced by
`ids` (`O(len(ids))`), pairing directly with [`std/cull`](cull.md).

```kern
module scene_demo
import "std/cull"
import "std/frustum"
import "std/geometry"
import "std/linalg"
import "std/lod"
import "std/spatial"

func run() -> Result[(), lod.SceneError] {
    boxes := [
        spatial.Aabb { min: geometry.vec3(-1.0f64, -1.0f64, -6.0f64), max: geometry.vec3(1.0f64, 1.0f64, -4.0f64) },
        spatial.Aabb { min: geometry.vec3(-1.0f64, -1.0f64, -26.0f64), max: geometry.vec3(1.0f64, 1.0f64, -24.0f64) },
        spatial.Aabb { min: geometry.vec3(-1.0f64, -1.0f64, -90.0f64), max: geometry.vec3(1.0f64, 1.0f64, -88.0f64) },
    ]
    var nodes: [1]cull.Node = zero()
    var ids: [3]usize = zero()
    var tracks: [3]lod.Track = zero()
    var levels: [3]u32 = zero()

    var used: usize = 0usize
    match cull.build_into(boxes, nodes) {
        Ok(k) => used = k
        Err(e) => return Err(lod.SceneError.BadBounds(0usize))
    }

    var proj: linalg.Mat4 = zero()
    match linalg.Mat4.perspective_zo(linalg.radians(60.0f64), 16.0f64 / 9.0f64, 0.5f64, 200.0f64) {
        Ok(p) => proj = p
        Err(e) => return Err(lod.SceneError.BadCamera)
    }
    cam := lod.perspective(proj.m[5usize] * 540.0f64, 0.5f64)
    thresholds := [240.0f64, 80.0f64]  // 0 = finest (>=240 px), 1 = mid (>=80 px), 2 = coarse (<80 px)
    hyst := lod.Hysteresis { slack: 0.2f64, coarsen_delay: 1u32 }

    for frame in 1u32..4u32 {
        z := 0.0f64
        if frame > 1u32 { z = 20.0f64 }
        var view_m: linalg.Mat4 = zero()
        match linalg.Mat4.look_at(geometry.vec3(0.0f64, 0.0f64, z), geometry.vec3(0.0f64, 0.0f64, -10.0f64), geometry.vec3(0.0f64, 1.0f64, 0.0f64)) {
            Ok(v) => view_m = v
            Err(e) => return Err(lod.SceneError.BadCamera)
        }
        var f: frustum.Frustum = zero()
        match frustum.Frustum.from_matrix_webgpu(proj.mul(view_m)) {
            Ok(fr) => f = fr
            Err(e) => return Err(lod.SceneError.BadCamera)
        }
        var visible: usize = 0usize
        match cull.visible_into(f, boxes, nodes[:used], ids) {
            Ok(cs) => visible = cs.count
            Err(e) => return Err(lod.SceneError.BadCamera)
        }
        stats := lod.update_visible_boxes_into(cam, view_m, boxes, ids[:visible], thresholds, hyst, frame, tracks, levels)?
        print_u64(u64(levels[0]))
        print_str(" ")
        print_u64(u64(levels[1]))
        print_str(" ")
        print_u64(u64(levels[2]))
        print_str(" delayed=")
        print_u64(u64(stats.delayed))
        print_str(" coarsened=")
        print_u64(u64(stats.coarsened))
        println()
    }
    return Ok(())
}

func main() -> i32 {
    match run() {
        Ok(x) => return 0i32
        Err(e) => return 1i32
    }
}
```

```text
0 1 2 delayed=0 coarsened=0
0 1 2 delayed=1 coarsened=0
1 1 2 delayed=0 coarsened=1
```

On frame 2 the camera pulls back by 20 units: box 1 shrinks from ~130 px to
~72 px, staying in band 1 inside the `80 * (1 - 0.2) = 64` px deadband, while
box 0 crosses below `240 * 0.8 = 192` px, holds for `coarsen_delay = 1` frame,
and coarsens on frame 3.

### Functions and types

| Symbol | Role |
| --- | --- |
| `projected_size(camera, center, radius)` | Projected screen-space major diameter in pixels of a view-space sphere (`Result[f64, Error]`). |
| `projected_sphere_size(camera, view_matrix, sphere)` | Transforms a world-space `frustum.Sphere` and returns its projected pixel diameter. |
| `projected_aabb_size(camera, view_matrix, box)` | Bounds a world-space `spatial.Aabb` with `frustum.Sphere.from_aabb` and returns its projected pixel diameter. |
| `band_choose(size, thresholds)` | Stateless LOD band (`0` = finest, `len(thresholds)` = coarsest) for a projected pixel size. |
| `band_update(size, thresholds, hysteresis, frame, track)` | Single-object temporal hysteresis update for a projected pixel size. |
| `select_visible_boxes_into(camera, view_matrix, boxes, ids, thresholds, levels)` | Stateless batch band selection over visible IDs for `spatial.Aabb` bounds. |
| `update_visible_boxes_into(camera, view_matrix, boxes, ids, thresholds, hysteresis, frame, tracks, levels)` | Stateful batch band selection with temporal hysteresis over visible IDs for `spatial.Aabb` bounds. |
| `select_visible_spheres_into(...)` / `update_visible_spheres_into(...)` | The same two over world-space `frustum.Sphere` bounds. |
| `update_visible_icospheres_into(image, view_matrix, spheres, ids, limits, hysteresis, frame, tracks, levels)` | Batch `std/icosphere` level selection (`limits.least` = coarsest to `limits.most` = finest) using `image_error` and temporal hysteresis. |

**Projected diameter.** Behind the near plane (`-z + r <= near`), diameter is
`0`. In an orthographic view it is `2 * scale * r`. In a perspective view, a
sphere touching or cut by the near plane gives `+infinity` (selecting band `0`);
otherwise the exact major axis diameter of the projected silhouette ellipse is

```text
2 * focal * r * sqrt(x² + y² + z² - r²) / (z² - r²)
```

where `(x, y, -z)` is the view-space center. Away from the optical axis this
grows with perspective stretch rather than shrinking, and rescaling by the
largest coordinate avoids overflow and cancellation.

**Band numbering and thresholds.** Unlike icosphere subdivision levels
(`least` = coarsest to `most` = finest), discrete scene bands use `0` for the
finest mesh and `len(thresholds)` for the coarsest. `thresholds` must hold
strictly descending positive finite pixel diameters (`t[0] > t[1] > ... > 0`).
`size >= t[0]` picks `0`; `size < t[last]` picks `len(thresholds)`. An empty
slice always picks `0`. Add a small final cutoff (such as `4.0`) if you want
callers to skip drawing objects in band `len(thresholds)` with the same
hysteresis.

**Temporal hysteresis (`Hysteresis`, `Track`, `BatchStats`).** Zero-initialize
one `Track` per scene object (`zero()`). Pass a 1-based `frame` counter that
advances by 1 each frame (wrapping from `u32::MAX` directly to `1`):

- **Cold start.** Unseen objects (`track.frame == 0`), objects that were culled
  for one or more frames (`next_frame(track.frame) != frame`), and stateless
  calls (`frame == 0`) choose their exact level immediately with no stale bias.
  Skip a frame number on a camera cut to reset the whole scene in O(1).
- **Immediate refinement.** Crossing toward a finer level always switches on
  the same frame and resets `track.delay` to `0`, so visual quality never drops
  below the requested thresholds.
- **Deadband and delay on coarsening.** An object only becomes eligible to step
  coarser once its projected size falls below `threshold * (1 - slack)` (or its
  icosphere error falls below `tolerance * (1 - slack)`). If `coarsen_delay` is
  `0`, it coarsens on that frame; otherwise it holds its previous level for
  `coarsen_delay` consecutive frames past the deadband before coarsening.
  Re-evaluating the same `frame` never advances `delay`.
- **Stats.** `BatchStats` reports `count`, `cold`, `refined`, `coarsened`,
  `kept` and `delayed`, always summing to `count == len(ids)`.

**Errors (`SceneError`).** Batch functions validate the camera, view matrix,
thresholds/limits, hysteresis, slice lengths, visible IDs, and bounds of every
referenced ID before writing `tracks` or `levels`:

| `SceneError` | Meaning |
| --- | --- |
| `BadCamera` | Invalid `Camera` or `Image`, or a non-finite, projective, or singular `view_matrix` (or non-uniform/sheared `view_matrix` for `update_visible_icospheres_into`). |
| `BadBounds(id)` | Invalid `Aabb`, `Sphere`, transformed view bound, or negative/NaN size (`id` is the object index; `0` for scalar calls). Zero radius is allowed for boxes and spheres, but rejected for icospheres. |
| `BadThresholds` | A threshold is not finite, not above `0`, or not strictly descending. |
| `BadHysteresis` | `slack` is not in `[0, 1)`. |
| `BadId(at)` | `ids[at]` is out of range for the bounds slice. |
| `ShortOutput` | `levels` is shorter than `ids`, or `tracks` is shorter than the bounds slice. |
| `BadLimits` | Invalid `Limits` in `update_visible_icospheres_into`. |

## Tests

`tests/lod_test.go` projects whole meshes of levels 0 to 5 for 160 cameras and
spheres, in random rotations and in the worst one. No outline is off by more
than `error` says, and from level 2 on the worst is at least 93% of it.
`tests/run/lod.kern` moves trembling spheres across all limits and the near
plane. WebAssembly and native builds must give the same errors, to 2^-32 of
a pixel, and the same levels.

`tests/lod_image_test.go` does this for what the image shows, with spheres in
front of, beside and behind the camera. 225 of its 717 meshes are cut by the near
plane and have no finite `error`. Nothing in the image is off by more than
`image_error`, and spheres that just enter a corner reach at least 94% of it from
level 2 on. Rays through the image look for visible cuts, and no sphere with one
may have a bound. These meshes are of levels 0 to 5 too.

`tests/run/scene_lod.kern` exercises projected major diameter (including
off-axis `x = z` stretch, near-plane cuts, orthographic views, and extreme
scales), discrete band thresholds, temporal hysteresis (`slack`,
`coarsen_delay`, culling re-entry cold starts, same-frame re-evaluation, frame
wraparound), `std/cull` + `std/lod` batch pipelines over boxes, spheres and
icospheres, and transactional error preservation.
