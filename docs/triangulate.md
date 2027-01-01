# Polygon triangulation (`std/triangulate`)

`std/triangulate` cuts a simple polygon, convex or concave, into triangles.
A typical use is turning a building footprint into a floor or roof mesh.
Points are [`linalg.Vec2`](linalg.md). The module allocates nothing and
works in the interpreter, native builds, freestanding images and
WebAssembly.

```kern
module demo
import "std/linalg"
import "std/triangulate"

func main() -> i32 {
    // an L-shaped footprint, clockwise, with a closing point
    outline := [
        linalg.vec2(0.0f64, 0.0f64), linalg.vec2(0.0f64, 5.0f64), linalg.vec2(2.0f64, 5.0f64),
        linalg.vec2(2.0f64, 2.0f64), linalg.vec2(6.0f64, 2.0f64), linalg.vec2(6.0f64, 0.0f64),
        linalg.vec2(0.0f64, 0.0f64)
    ]
    var scratch: [21]u32 = zero()
    var indices: [15]u32 = zero()
    match triangulate.triangulate_into(outline, scratch, indices) {
        Ok(r) => {
            print_str("clockwise: ")
            print_bool(r.clockwise)
            println()
            for i in 0usize..r.count {
                print_u64(u64(indices[i]))
                if i % 3usize == 2usize { println() } else { print_str(" ") }
            }
        }
        Err(e) => return 1i32
    }
    return 0i32
}
```

```text
clockwise: true
0 5 4
3 2 1
0 4 3
3 1 0
```

## Input

The polygon is a ring of points in either winding, without holes. Both
buffers belong to the caller. For `n` points, `scratch` needs
`scratch_len(n)` elements (`3 * n`) and `indices` needs `indices_len(n)`
(`3 * (n - 2)`, or 0 below three points). Longer slices are fine, and
their old contents do not matter.

Edge `i` starts at `points[i]` and ends at the next point that differs from
it. The last edge returns to the start.

## Result

`Triangulation.count` is the number of indices written, three for each
triangle. `Triangulation.clockwise` is the winding of the input with y up.

- **Winding.** Triangles are always counter-clockwise with y up. For
  coordinates with y down, or to face the other way, swap two indices of
  each triangle.
- **Repeated points.** A point equal to the one before it is skipped, and so
  is a closing copy of the first point. Equality is exact. Indices refer to
  the caller's array and name the first point of a run, or 0 for a run that
  reaches `points[0]`.
- **Collinear points.** Points along a straight wall are kept. Each is a
  corner of some triangle and no triangle has zero area. Walls or
  neighboring meshes built from the same points meet the result without
  cracks.
- **Count.** `m` distinct points give exactly `m - 2` triangles.
- **Order.** The same points give the same indices on every target. The
  order of triangles is otherwise unspecified, and their shape is not
  optimized: thin triangles are possible.

`signed_area(points)` returns the area of a ring, positive when it is
counter-clockwise. The result is rounded and the ring is not checked.

## Errors

Errors are tested in this order. `indices` is unchanged after any of them.
`scratch` may not be.

| Error | Meaning |
| --- | --- |
| `TooManyPoints` | The points cannot be named by `u32` indices. |
| `ScratchTooSmall(len)` | `scratch` needs `len` elements. |
| `OutputTooSmall(len)` | `indices` needs `len` elements. |
| `NonFinite(i)` | `points[i]` has a NaN or an infinity. |
| `OutOfRange(i)` | `points[i]` has a nonzero coordinate with a magnitude above `max_magnitude` (2^448, about 7e134) or below `min_magnitude` (2^-448, about 1e-135). |
| `TooFewPoints(m)` | The ring has only `m` distinct points, counting each run of equal points once. |
| `Collinear` | All points lie on one line. |
| `SelfContact(edges)` | Edges `edges.first` and `edges.second` cross, touch or overlap. |

`NonFinite` and `OutOfRange` are tested together, point by point.
When several pairs of edges are in contact, `SelfContact` names one of them.

`SelfContact` covers every way a ring can meet itself: crossing walls, a
corner on another wall, a position visited twice, and a spike that doubles
back on itself. This also rejects a hole joined to the outline by a bridge
edge, since the bridge is walked twice.

## Exactness and cost

Every decision uses the exact sign of an orientation determinant, computed
with Shewchuk's error-free transformations when rounding could change it.
There is no tolerance. A corner one unit in the last place short of a wall
is accepted, and a corner on the wall is an error. Survey data with gaps or
overlaps smaller than you care about should be snapped to a grid first.

The time grows with the square of the number of points, for the contact
test and for the clipping. This suits outlines of up to a few thousand
points.
