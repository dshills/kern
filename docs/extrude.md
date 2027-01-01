# Building meshes from footprints (`std/extrude`)

`std/extrude` raises a simple polygon, convex or concave, into a closed
mesh with a roof, a floor and a wall for each edge. Footprints are
[`linalg.Vec2`](linalg.md) points in either winding. The result has the
vertex, texture coordinate and index types that
[`std/scene`](../std/scene.kern) writes. The module allocates nothing and
works in the interpreter, native builds, freestanding images and
WebAssembly. [`std/triangulate`](triangulate.md) cuts the roof.

```kern
module demo
import "std/extrude"
import "std/linalg"
import "std/scene"

func main() -> i32 {
    // an L-shaped house in map coordinates, clockwise, with a closing point
    east := 448250.0f64
    north := 5411900.0f64
    outline := [
        linalg.vec2(east, north), linalg.vec2(east, north + 5.0f64), linalg.vec2(east + 2.0f64, north + 5.0f64),
        linalg.vec2(east + 2.0f64, north + 2.0f64), linalg.vec2(east + 6.0f64, north + 2.0f64),
        linalg.vec2(east + 6.0f64, north), linalg.vec2(east, north)
    ]
    solid := extrude.Prism { origin: linalg.vec2(east, north), base: 0.0f64, height: 3.0f64 }
    // room for 7 points
    var work: [7]linalg.Vec2 = zero()
    var scratch: [21]u32 = zero()
    var vertices: [42]scene.Vertex = zero()
    var uvs: [42]scene.Vec2 = zero()
    var indices: [72]u32 = zero()
    match extrude.extrude_into(outline, solid, work, scratch, vertices, uvs, indices) {
        Ok(r) => {
            print_u64(u64(r.corners))
            print_str(" corners, ")
            print_u64(u64(r.vertices))
            print_str(" vertices, ")
            print_u64(u64(r.indices / 3usize))
            print_str(" triangles\n")
        }
        Err(e) => return 1i32
    }
    return 0i32
}
```

```text
6 corners, 36 vertices, 20 triangles
```

Pass the used parts to the scene writer:

```kern
module demo
import "std/extrude"
import "std/scene"

func send(w: edit[scene.Writer], id: scene.Geometry, r: extrude.Extrusion, vertices: view[]scene.Vertex, uvs: view[]scene.Vec2, indices: view[]u32) -> Result[(), scene.Error] {
    return w.indexed_uv(id, vertices[0usize:r.vertices], indices[0usize:r.indices], uvs[0usize:r.vertices])
}
```

## Input

The footprint is one ring without holes, x to the east and y to the north.
A point equal to the one before it is skipped, and so is a closing copy of
the first point. The points left are the corners. Points along a straight
wall are corners too, so that neighboring meshes with the same points meet
without cracks.

`Prism` places the building:

| Field | Meaning |
| --- | --- |
| `origin` | The plan position that becomes x = 0, z = 0. |
| `base` | The height of the floor. |
| `height` | The height of the roof above the floor; must be positive. |

All storage belongs to the caller. Longer slices are fine, and their old
contents do not matter. For `n` points, counting repeated ones:

| Slice | Elements |
| --- | --- |
| `work` | `work_len(n)`, which is `n` |
| `scratch` | `scratch_len(n)`, `3n` |
| `vertices` and `uvs` | `vertices_len(n)`, `6n` |
| `indices` | `indices_len(n)`, `12n - 12`, or `6n` below three points |

## Result

The mesh has y up, in right-handed axes. Plan point (x, y) at height h is
at (x, h, -y) after subtracting the origin, so north is -z.

Corners are numbered counter-clockwise seen from above, starting at
`points[0]`, even if the input is clockwise. For `m` corners:

| Part | Vertices | Indices |
| --- | --- | --- |
| Roof | `0` to `m`, one for each corner | the first `3(m - 2)` |
| Floor | `m` to `2m` | the next `3(m - 2)` |
| Wall from corner `i` to the next | 4 from `2m + 4i`: bottom left, bottom right, top right, top left, seen from outside | 6 from `6(m - 2) + 6i` |

`Extrusion` has the counts `corners`, `vertices` (`6m`) and `indices`
(`12m - 12`), and `clockwise`, the winding of the input seen from above.
The layout lets you give roof and walls different materials: send the same
vertices twice with different parts of `indices`.

- **Winding.** Triangles are counter-clockwise seen from outside.
- **Closed.** Vertices that meet have equal positions, and every edge joins
  exactly two triangles in opposite directions.
- **Hard edges.** Faces share no vertices, and each vertex has the normal of
  its face. Do not weld and smooth the mesh with [`std/mesh`](mesh.md).
- **Texture coordinates.** They are lengths in the footprint's unit. On
  walls, u runs to the right seen from outside and continues around
  corners, starting from 0 at corner 0. v is 0 at the floor and grows
  upwards. The roof has the plan's (x, y), and the floor (x, -y). No face
  is mirrored. For a texture that covers 3 meters, divide all of them by 3.

u does not come back to 0 at the last wall, so a repeating texture shows a
seam at corner 0 unless the outline is a multiple of its width.

## Rounding

Scenes store `f32`, which has steps of half a meter at the size of a UTM
northing. The origin is subtracted in `f64` first. Choose one in or near the
footprint, and place the mesh with a transform or an offset from the
camera.

The corners are rounded to `f32` before they are tested and cut up. Errors
about shape therefore describe the mesh you would get. A footprint is
refused if rounding makes two neighboring corners equal or brings a wall
into contact with another. Corners that rounding moves without either
effect are accepted.

## Errors

Errors are tested in this order, except that `NonFinite` and `OutOfRange`
are tested together, point by point. `vertices`, `uvs` and `indices` are
unchanged after any of them. `work` and `scratch` may not be.

| Error | Meaning |
| --- | --- |
| `TooManyPoints` | The vertices could not be named by `u32` indices. |
| `WorkTooSmall(len)`, `ScratchTooSmall(len)`, `VerticesTooSmall(len)`, `UvsTooSmall(len)`, `IndicesTooSmall(len)` | That slice needs `len` elements. |
| `Origin` | The origin has a NaN or an infinity. |
| `Height` | The height is not positive, the floor or roof does not fit in `f32`, both round to the same height, or they are more than `max_length` (2^127) apart. |
| `NonFinite(i)` | `points[i]` has a NaN or an infinity. |
| `OutOfRange(i)` | `points[i]` less the origin does not fit in `f32`. |
| `Collapsed(i)` | `points[i]` differs from a neighboring corner but rounds to the same position. |
| `TooFewPoints(m)` | The ring has only `m` corners. |
| `TooLong` | The outline is longer than `max_length`. |
| `Collinear` | All corners are on one line. |
| `SelfContact(edges)` | The edges that start at `points[edges.first]` and `points[edges.second]` cross, touch or overlap. |

`Collapsed` usually means a missing origin. With a good origin it means
points closer together than `f32` can hold; drop one of them.

Holes are not supported. An outline joined to a hole by a bridge edge walks
the bridge twice, which is a `SelfContact`. The time grows with the square
of the number of points, as in `std/triangulate`.
