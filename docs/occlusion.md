# Contact shading (`std/occlusion`)

`std/occlusion` works out how much of the sky over a surface point is covered
by nearby triangles. Baked into a mesh's vertices or a texture, that darkens
creases, and the ground under things, where less light from all around
arrives. It casts rays through a [`std/bvh`](bvh.md) tree, in safe Kern, and
allocates nothing. It is for baking ahead of time, not for every frame.

```kern
module contact
import "std/bvh"
import "std/geometry"
import "std/occlusion"

func main() -> i32 {
    // a floor, and a wall standing on it
    positions := [
        geometry.vec3(-4.0f64, -4.0f64, 0.0f64),
        geometry.vec3(4.0f64, -4.0f64, 0.0f64),
        geometry.vec3(4.0f64, 4.0f64, 0.0f64),
        geometry.vec3(-4.0f64, 4.0f64, 0.0f64),
        geometry.vec3(0.0f64, -4.0f64, 0.0f64),
        geometry.vec3(0.0f64, 4.0f64, 0.0f64),
        geometry.vec3(0.0f64, 4.0f64, 4.0f64),
        geometry.vec3(0.0f64, -4.0f64, 4.0f64),
    ]
    indices := [0u32, 1u32, 2u32, 0u32, 2u32, 3u32, 4u32, 5u32, 6u32, 4u32, 6u32, 7u32]
    // points on the floor, farther and farther from the wall
    points := [
        geometry.vec3(0.01f64, 0.0f64, 0.0f64),
        geometry.vec3(0.25f64, 0.0f64, 0.0f64),
        geometry.vec3(0.5f64, 0.0f64, 0.0f64),
        geometry.vec3(1.5f64, 0.0f64, 0.0f64),
    ]
    up := geometry.vec3(0.0f64, 0.0f64, 1.0f64)
    normals := [up, up, up, up]
    settings := occlusion.Settings { samples: 64usize, distance: 1.0f64, bias: 0.001f64 }
    var covered: [4]f64 = zero()
    match bvh.Bvh.build(positions, indices) {
        Ok(mesh) => match occlusion.bake(mesh, points, normals, settings, covered) {
            Ok(u) => {
                for c in covered {
                    print_u64(u64(c * 100.0f64 + 0.5f64))
                    println()
                }
            }
            Err(e) => return 1i32
        }
        Err(e) => return 1i32
    }
    return 0i32
}
```

```text
48
24
8
0
```

## What the number means

Occlusion is 0 where nothing is in the way and 1 where everything is. It is a
mean over the hemisphere around the normal, in which

- a direction counts by the cosine of its angle to the normal, as light
  from there would on a matte surface;
- a direction whose nearest triangle is at `d`, within `distance`, counts as
  covered by `1 - (d / distance)²`, and any other as open.

The fall with `d` makes a shadow end softly instead of at a line. For plain
sky visibility, pick a `distance` much larger than the scene.

Multiply **ambient** light by `1 - covered`. Lamps cast their own shadows, and
darkening them as well looks dirty. A glTF occlusion texture stores the
openness, `1 - covered`, in its red channel, without gamma.

Both sides of a triangle cover. The module knows nothing of transparency,
bounced light or color, so a white corner comes out darker than it would be.

## Asking

| Function | Does |
| --- | --- |
| `at(mesh, point, normal, settings)` | one point |
| `bake(mesh, points, normals, settings, covered)` | every point, into `covered` |
| `at_in`, `bake_in` | the same over the slices of `bvh.build_into`, without a heap |

`bake` gives exactly what `at` gives for each point. Points, normals, distance
and bias are in the space of the mesh the tree was built from, and a normal
may have any length. To shade one object by another, put both in one tree.

| `Settings` | |
| --- | --- |
| `samples` | rays for each point, 1 to `max_samples` (4096) |
| `distance` | how far a ray looks: positive and finite |
| `bias` | how far along the normal rays start: 0 or more, and less than `distance` |

For contact shadows, try a `distance` of a tenth to a quarter of the size of
the objects, and a `bias` of a thousandth of `distance`.

| `Error` | Meaning |
| --- | --- |
| `BadSamples`, `BadDistance`, `BadBias` | a setting is outside the range above; `settings.check()` tells in advance |
| `Mismatch` | `points`, `normals` and `covered` differ in length |
| `BadPoint(at)` | `points[at]`, or where its rays start, is a NaN or beyond `bvh.coordinate_limit` |
| `BadNormal(at)` | `normals[at]` is zero, infinite or a NaN |

`bake` checks everything first, so after an error `covered` is as it was. An
empty mesh covers nothing.

## Bias and self-hits

A point on a triangle is no distance from it, so a ray that starts there may
hit that triangle at once. `bias` moves the start off the surface.

- **Too small**, and surfaces cover themselves, in dark speckles or all over.
  Use at least 2^-40 (about 1e-12) of the largest coordinate. That clears
  rounding in `f64`. Positions that went through `f32` need about 1e-6.
- **Too large**, and what is closer than the bias is missed: light leaks
  through thin gaps and along creases.
- **Things in exact contact** are the awkward case. Where a ball touches the
  ground, the bias takes the start of the rays through the ground. The
  darkest spot then bakes as open. Leave a gap a little wider than the bias:
  with a bias of 0.001, lift the ball by 0.002.
- **Zero** is for points on no triangle, such as probes in the air. On a
  surface it usually gives 1.

Smooth normals tilt the hemisphere, so part of it lies below the flat triangle
the point is on. At a tilt of `a` from the triangle's own normal, that
part is at most `(1 - cos a) / 2` of the answer: 0.4% at 7°, and 3% at 20°. At
vertices of a convex mesh it does not show. For the texels of a coarse mesh,
pass the triangles' own normals, or divide the triangles further.

A point inside a closed object sees its walls only within `distance`. A
vertex of the floor deep under a large box can therefore bake as open, and
its light leaks out to the next vertex. Split the floor along the edge of the
box, or leave out the hidden part.

Baking into vertices can only show shadows as fine as the vertices are
close. A floor of two triangles cannot hold one: divide it, or bake a texture.

## Accuracy

The rays follow a fixed sunflower pattern with no random numbers. Every point
uses the same one, turned to its normal. So the result has no noise, and a
vertex gives the same value however often or in whatever order it is baked.
The cost is that few samples show as faint bands rather than as grain. More
samples make both the error and the bands smaller.

Below a wide ceiling at height `h`, with `k = (h / distance)²`, the exact
answer is `1 - k + k ln k`. Beside a wide wall at `m` times `distance` it is
`((1 + 2m²) acos m - 3m √(1 - m²)) / π`. These are the largest errors against
both, at tenths of the distance:

| Samples | Largest error |
| ---: | ---: |
| 16 | 0.042 |
| 64 | 0.0073 |
| 256 | 0.0024 |
| 1,024 | 0.0005 |
| 4,096 | 0.0001 |

One step of an 8-bit texture is 0.0039. Scenes with many small parts converge
more slowly than these.

Equal input gives equal bits. The tests compare native code, the interpreter
and `wasm32`. Scaling the mesh, points, distance and bias together by a power
of two changes no bit either; other scales and moves change the last digits.
A mirrored scene agrees only to the accuracy above, because the pattern turns
one way.

## Time

A point costs `samples` calls of `bvh`'s `nearest`, and everything else is
small beside them. Nothing allocates, and the stack is fixed. `bake` runs on
the calling thread. The mesh is only read, so threads can each bake a part of
the points.

These are release builds on an Apple M4 Pro, one thread, for a torus lying
just above a ground of two large triangles, baked at up to 20,000 of its
vertices. `distance` is the radius of its tube. The machine was heavily
loaded, and the worst runs took two to three times as long as these, so read
them as rough sizes.

| Triangles | Samples | One ray | One point |
| ---: | ---: | ---: | ---: |
| 2,002 | 64 | 0.2 to 0.3 µs | 13 to 17 µs |
| 50,002 | 64 | 0.4 to 0.6 µs | 28 to 36 µs |
| 50,002 | 256 | 0.4 to 0.7 µs | 94 to 165 µs |
| 1,000,002 | 64 | 0.4 to 0.7 µs | 28 to 42 µs |

Rays that hit nothing still search the boxes within `distance` of the point,
so a short `distance` is faster as well as tighter.

Run it with `go test ./tests -run TestOcclusionBaking -v`.
