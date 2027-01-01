# Sphere detail by pixel error (`std/lod`)

`std/lod` chooses which level of [`std/icosphere`](icosphere.md) to draw. You
say how many pixels of error you accept. It returns the coarsest level whose
outline stays within that of a true sphere, wherever the sphere is in the view
and however it is turned.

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

## At the edges

| Case | Result |
| --- | --- |
| Away from the middle of a perspective view | A finer level, because the image is stretched there. An orthographic view has no such effect. |
| Close to the camera | A finer level. The error grows faster than the image. |
| The near plane touches or cuts the sphere, or the camera is inside | `most`. `error` is infinite. |
| All of the sphere is behind the near plane | `least`. `error` is 0, as nothing is drawn. |

`update` applies its slack to the near plane too, as a part of the radius. So
a sphere that trembles there does not flicker either.

An orthographic near plane may be at the camera or behind it, so `near` may be
0 or negative. For perspective it must be above 0.

## Errors

| `Error` | Meaning |
| --- | --- |
| `Camera` | `focal`, `scale` or `near` is infinite or NaN. Or the first two are not above 0, or a perspective `near` is not. |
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

## Limits

- The bound is for the outline. With normals interpolated across triangles,
  the inside of the image shows little error at any level. Flat shading, and
  textures or displacement, are not covered.
- The sphere must have the same scale in all directions.
- The sides of the view and the far plane are ignored. Cull with
  [`std/frustum`](frustum.md) first. A huge sphere that reaches far outside the
  view gets a finer level than its visible part needs. So may a sphere at
  a grazing angle.
- The tests project levels 0 to 5 only. From about level 11 on, the rounding
  of `f32` vertices is as large as the depth of the triangles. The rounding
  on a GPU is not part of the bound at any level.
- With several views, such as stereo or a shadow map, use the highest of their
  levels.

## Tests

`tests/lod_test.go` projects whole meshes of levels 0 to 5 for 160 cameras and
spheres, in random rotations and in the worst one. No outline is off by more
than `error` says, and from level 2 on the worst is at least 93% of it.
`tests/run/lod.kern` moves trembling spheres across all limits and the near
plane. WebAssembly and native builds must give the same errors, to 2^-32 of
a pixel, and the same levels.
