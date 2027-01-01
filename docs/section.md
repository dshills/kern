# Plane sections (`std/section`)

`std/section` finds where a plane cuts an indexed triangle mesh, as line
segments. Use it for floor plans, contours and the layers of a 3D print.

Vertices and indices have the types that [`std/scene`](../std/scene.kern)
writes. The module works in slices you supply. It allocates nothing,
contains no `unsafe` code and runs in the interpreter, native programs,
freestanding images and WebAssembly.

```kern
module demo
import "std/geometry"
import "std/scene"
import "std/section"

func at(x: f32, y: f32, z: f32) -> scene.Vertex { return scene.vertex(scene.xyz(x, y, z), scene.uniform(0.0f32)) }

func main() -> i32 {
    // a cube from 0 to 1, two triangles for each face
    vertices := [
        at(0.0f32, 0.0f32, 0.0f32), at(1.0f32, 0.0f32, 0.0f32), at(0.0f32, 1.0f32, 0.0f32), at(1.0f32, 1.0f32, 0.0f32),
        at(0.0f32, 0.0f32, 1.0f32), at(1.0f32, 0.0f32, 1.0f32), at(0.0f32, 1.0f32, 1.0f32), at(1.0f32, 1.0f32, 1.0f32)
    ]
    indices := [
        1u32, 3u32, 7u32, 1u32, 7u32, 5u32, 0u32, 4u32, 6u32, 0u32, 6u32, 2u32, 2u32, 6u32, 7u32, 2u32, 7u32, 3u32,
        0u32, 1u32, 5u32, 0u32, 5u32, 4u32, 4u32, 5u32, 7u32, 4u32, 7u32, 6u32, 0u32, 2u32, 3u32, 0u32, 3u32, 1u32
    ]
    middle := geometry.vec3(0.5f64, 0.5f64, 0.5f64)
    var segments: [12]section.Segment = zero()
    for normal in [geometry.vec3(0.0f64, 0.0f64, 1.0f64), geometry.vec3(1.0f64, 1.0f64, 1.0f64)] {
        match section.cut(vertices, indices, section.Plane { point: middle, normal: normal }, 0.0f64, segments) {
            Ok(r) => {
                length := 0.0f64
                for s in segments[0usize:r.count] { length = length + section.wide(s.end).subtract(section.wide(s.start)).length() }
                print_u64(u64(r.count))
                print_str(" segments, ")
                print_u64(u64(length * 1000.0f64 + 0.5f64))
                print_str(" thousandths long\n")
            }
            Err(e) => return 1i32
        }
    }
    return 0i32
}
```

```text
8 segments, 4000 thousandths long
12 segments, 4243 thousandths long
```

The first section is a square and the second a regular hexagon. Each side is
in two segments because each face is two triangles.

## Functions

| Function | Result |
| --- | --- |
| `cut(vertices, indices, plane, tolerance, results)` | Writes the `Segment`s and returns a `Report`. |
| `measure(vertices, indices, plane, tolerance)` | The same `Report`, without writing. |

A `Plane` has a `point` on it and a `normal` of any length but 0, both `f64`.

A `Segment` has a `start`, an `end` and the number of its `triangle`, which
is indices `3 * triangle` to `3 * triangle + 2`. Segments come in the order of
the triangles, at most one for each.

| `Report` | Meaning |
| --- | --- |
| `count` | The number of segments. |
| `points` | Triangles that are cut, but at a single point. They have no segment. |
| `coplanar` | Triangles with all three corners on the plane. |

One segment per triangle is always enough room. With less, `cut` counts the
segments before it writes any, which doubles the work. Both functions take
O(n) time. There is no index, so to take many sections of a large mesh,
first narrow down the triangles yourself.

## On the plane

Below the plane is the side the normal points away from. A vertex exactly on
the plane counts as above it. A triangle with corners on both sides gives a
segment, and any other gives nothing. In effect, you get the section just
below the plane, moved onto it:

| On the plane | Result |
| --- | --- |
| A corner, with the others on opposite sides | A segment from the corner to the far edge |
| A corner, with the others on one side | Nothing |
| An edge with one triangle below, whether the other is above, on the plane or missing | One segment |
| An edge with no triangle below | Nothing |
| An edge with two triangles below, such as a roof ridge | Two segments in opposite directions |
| A whole triangle | Nothing, but `coplanar` counts it |

For a solid this means:

- At its flat top you get the outline, from the sides below it.
- At its flat bottom you get nothing, because nothing is below it. Reverse the
  normal to get the outline there.
- A ridge encloses no area, so its two segments cancel in any sum.

Reversing the normal swaps the two sides. Where nothing is on the plane it
gives the same segments, each with `start` and `end` exchanged.

## Closed loops

Triangles that share an edge get exactly the same point on it. The point
depends only on the positions of the edge's ends. Vertex numbers, triangle
order and winding do not matter, so seams with repeated vertices match too.

In a closed mesh with consistent winding, as many segments start at each
point as end there. To join them into loops, follow each `end` to an equal
`start`. Compare with `==`; no tolerance is needed. Where two loops touch, a
point has several segments, and you must choose between them.

Triangles without area are cut like the others, since leaving one out would
open the loop. A hole in the mesh, or a corner partway along another
triangle's edge, can leave a gap in the section.

## Direction

With triangles counter-clockwise seen from outside, the solid is on the left
of each segment, seen from the side the normal points to. Outlines are
counter-clockwise there, and holes clockwise. The enclosed area, less any
holes, is half the sum of `normal.dot(start.cross(end))` for a unit normal.

## Tolerance

`tolerance` is a distance in the units of the mesh. Vertices at most that far
from the plane count as on it, and crossings there are at the vertex itself.

0 is enough for closed loops, and right for a plane along the axes. Use more
when a face should lie in a slanted plane. Rounding puts the corners of such a
face on either side, and with 0 the section may run across the face instead of
around it. A millionth of the largest coordinate is usually enough. Features
thinner than the tolerance may disappear.

## Numerical limits

- Heights above the plane are computed in `f64` from `point`, so a point near
  the mesh gives the best accuracy. Moving the mesh and the point together
  changes nothing but rounding.
- Results are rounded to `f32`. No point lies outside its edge's bounding box.
  The distance from the plane is at most `tolerance` plus about 2^-23 times
  the largest coordinate, for a plane point of similar size.
- Where a triangle is almost in the plane, a small change in either moves the
  crossing a long way along it. The point is still near the plane.
- Segments whose ends round to the same `f32` point are dropped and counted in
  `points`. Loops stay closed, as the ends are equal. Very short segments
  remain, because dropping one would open the loop.
- A plane point's coordinates must be in the range of `f32`. Then no finite
  mesh overflows.
- A coordinate of 0 is never -0, so equal points also have equal bits.

## Errors

After an error `results` is as it was.

| `Error` | Meaning |
| --- | --- |
| `Length` | The number of indices is not a multiple of 3. |
| `Index` | An index is not below the number of vertices. |
| `NonFinite` | A position is infinite or NaN. |
| `Plane` | The normal is zero or not finite, or the point is not in the range of `f32`. |
| `Tolerance` | The tolerance is negative, infinite or NaN. |
| `Capacity` | `results` is too short, or the number of triangles does not fit in `u32`. |

Every vertex is checked, including ones that no triangle uses. Vertex normals
are not used or checked.
