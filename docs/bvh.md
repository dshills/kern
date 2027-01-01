# Triangle picking and closest points (`std/bvh`)

`std/bvh` finds the nearest triangle of an indexed mesh along a ray: what is
under the pointer, where a shot lands, how far down the ground is. It sorts
the triangles into a tree of boxes once, and then looks at a few dozen of
them for each ray instead of all of them. It is safe Kern over
[`std/geometry`](../std/geometry.kern) and [`std/spatial`](../std/spatial.kern),
and allocates only in `Bvh.build`.

```kern
module picking
import "std/bvh"
import "std/geometry"
import "std/spatial"

func main() -> i32 {
    // a square on the floor, as two triangles
    positions := [
        geometry.vec3(0.0f64, 0.0f64, 0.0f64),
        geometry.vec3(4.0f64, 0.0f64, 0.0f64),
        geometry.vec3(4.0f64, 4.0f64, 0.0f64),
        geometry.vec3(0.0f64, 4.0f64, 0.0f64),
    ]
    indices := [0u32, 1u32, 2u32, 0u32, 2u32, 3u32]
    match bvh.Bvh.build(positions, indices) {
        Ok(mesh) => {
            match mesh.closest(geometry.vec3(1.0f64, 3.0f64, 5.0f64)) {
                Some(h) => {
                    expect(h.point == geometry.vec3(1.0f64, 3.0f64, 0.0f64))
                    expect(h.distance_squared == 25.0f64 && h.triangle == 1usize)
                    expect(h.a == 0.25f64 && h.b == 0.25f64 && h.c == 0.5f64)
                }
                None => return 1i32
            }
            // from above, straight down
            ray := spatial.Ray {
                origin: geometry.vec3(1.0f64, 3.0f64, 5.0f64),
                direction: geometry.vec3(0.0f64, 0.0f64, -1.0f64),
            }
            match mesh.nearest(ray, spatial.forward()) {
                Some(hit) => {
                    expect(hit.triangle == 1usize && hit.front)
                    expect(hit.t == 5.0f64)
                    expect(hit.a == 0.25f64 && hit.b == 0.25f64 && hit.c == 0.5f64)
                    expect(ray.at(hit.t) == geometry.vec3(1.0f64, 3.0f64, 0.0f64))
                    print_str("hit")
                }
                None => print_str("miss")
            }
        }
        Err(e) => return 1i32
    }
    println()
    return 0i32
}
```

```text
hit
```

## Building

`Bvh.build(positions, indices)` takes a triangle list: each three indices are
one triangle, numbered from 0. It copies the corners, so the slices can be
changed or freed afterwards. Keep the indices if you plan to refit.
To pick in a mesh that only moves as a whole, keep the tree and take
the ray into the mesh's own space instead. If the direction is transformed
without normalizing it, `t` means the same in both spaces.

| `Error` | Meaning |
| --- | --- |
| `Partial(n)` | the number of indices, `n`, is not a multiple of three |
| `BadIndex(at)` | `indices[at]` is past the end of `positions` |
| `BadPosition(at)` | `positions[at]` is used, and is a NaN or beyond `coordinate_limit` (2^320, about 2.1e96) |
| `TooMany` | 2^32 triangles or more |
| `NoMemory` | `build` could not allocate the storage |
| `Short(n)` | a slice given to `build_into` has fewer than `n` entries, the number of triangles |

An empty mesh is allowed, and nothing hits it.

## Moving vertices

After deforming a mesh, call `mesh.refit(positions, indices)` with the new
positions and the **original index list in its original order**. The tree
stores corner coordinates and triangle numbers, so it cannot detect a change
in connectivity, winding or triangle order with the same number of indices.
Rebuild when any of these changes.

Refitting replaces the corners by original triangle number, fits each leaf
to its current triangles and combines child boxes up to the root. The tree
keeps its links, leaf membership and triangle IDs. This takes linear time,
constant extra space and no allocations. Even a triangle that collapses to
a point can expand again on the next refit. An empty tree accepts an empty
index list.

Both refit functions return `Result[(), RefitError]`. They check the list
length first, then every referenced position in input order. On error the
previous tree is unchanged. `Invalid(e)` wraps the same `Partial`, `TooMany`,
`BadIndex` or `BadPosition` as a build. `CountMismatch(n)` gives the expected
number of triangles.

Refitting works best when nearby triangles stay close. If a large deformation
spreads the triangles of each leaf across the mesh, many boxes can overlap
and slow down queries. Rebuild to group nearby triangles again.

## Closest surface point

`mesh.closest(p)` finds the point on the mesh closest to a position in mesh
space. It returns `None` for an empty mesh or a nonfinite component or one
whose magnitude exceeds `coordinate_limit`. Otherwise the `SurfacePoint`
contains the position `point`, its unsigned squared Euclidean distance
`distance_squared` from `p`, the original zero-based `triangle` number and
weights `a`, `b`, `c` in index order. Equal computed distances favor the
lowest triangle number. Nonuniform scaling can change which point is closest.

Both sides count. A projection outside the face falls on an edge or vertex.
A collapsed triangle still contributes its segments or single point. When
several edges give the same minimum, the first in AB, BC, CA order supplies
the weights. Very thin triangles can lose area to rounding, and very small
squared distances can round to zero.

The search visits the nearer child box first and skips a box only when its
squared distance exceeds the best so far. It uses a fixed stack and no heap.
For a tree built with `build_into`, use `bvh.closest_in(nodes[0usize:used],
triangles[0usize:count], p)` with the same slices as `nearest_in`.

## Asking

`mesh.nearest(ray, limits)` returns the hit with the least `t` in `limits`,
ends included. `spatial.forward()` is everything from the origin on. Pass
`Interval { start: near, end: far }` for a camera's clipping planes, or to
ask whether something is in the way before a known distance.

- **`t`** counts in lengths of the ray's direction, which need not be a unit
  vector. `ray.at(hit.t)` is the point.
- **`a`, `b`, `c`** are the weights of the triangle's three corners in index
  order. Each is from 0 to 1, and they add up to 1 to rounding.
  `hit.blend(na, nb, nc)` applies them to normals, colors or positions.
- **`front`** is whether the ray meets the side from which the corners run
  counter-clockwise. `nearest` hits both sides;
  [one side only](#one-side-only) tells how to leave one out.

**Ties.** When several triangles are met at the same `t`, the lowest triangle
number wins, whatever the shape of the tree. The same `t` means the same
`f64`. Duplicate triangles always tie. Two different triangles met at their
common edge may differ in the last digit, and then the smaller `t` wins. The
choice is repeatable, but it is not always the lower number.

**Edges.** Edges and corners belong to their triangles. Triangles that share
corner positions leave no gap: a ray through the common edge hits one of
them. A triangle seen exactly edge-on is not hit, and neither is one with a
repeated corner. Three distinct corners in a line have no area either, but
rounding may give them some.

**Refused rays.** A ray with a zero or non-finite direction, a non-finite
origin, or a magnitude outside the accepted range gives `None`, as do limits
that are not `valid()`. `bvh.in_range(ray)` tells this apart from a miss.
The accepted magnitudes reach 2^320, and a direction's largest component must
be at least 2^-320. Triangles smaller than about 1e-150 across may be missed
because their area is below the range of `f64`.

## One side only

`mesh.nearest_facing(ray, limits, facing)` answers as if the sides that
`facing` leaves out were not there. This matches a renderer that culls backs:
what is picked is what is drawn.

| `bvh.Facing` | Hits |
| --- | --- |
| `Either` | both sides, exactly as `nearest` |
| `Front` | only where `hit.front` is true |
| `Back` | only where `hit.front` is false |

```kern
module sides
import "std/bvh"
import "std/geometry"
import "std/spatial"

func main() -> i32 {
    // a triangle with its back to us, and one behind it with its front
    positions := [
        geometry.vec3(0.0f64, 0.0f64, 2.0f64),
        geometry.vec3(0.0f64, 4.0f64, 2.0f64),
        geometry.vec3(4.0f64, 0.0f64, 2.0f64),
        geometry.vec3(0.0f64, 0.0f64, 0.0f64),
        geometry.vec3(4.0f64, 0.0f64, 0.0f64),
        geometry.vec3(0.0f64, 4.0f64, 0.0f64),
    ]
    indices := [0u32, 1u32, 2u32, 3u32, 4u32, 5u32]
    match bvh.Bvh.build(positions, indices) {
        Ok(mesh) => {
            ray := spatial.Ray {
                origin: geometry.vec3(1.0f64, 1.0f64, 5.0f64),
                direction: geometry.vec3(0.0f64, 0.0f64, -1.0f64),
            }
            for facing in [bvh.Facing.Either, bvh.Facing.Front, bvh.Facing.Back] {
                match mesh.nearest_facing(ray, spatial.forward(), facing) {
                    Some(hit) => print_u64(u64(hit.triangle))
                    None => print_str("miss")
                }
                println()
            }
        }
        Err(e) => return 1i32
    }
    return 0i32
}
```

```text
0
1
0
```

A triangle met on a side left out hides nothing behind it and takes no part
in ties, so the lowest number wins among the triangles that count. There is no
need to ask again from behind an unwanted hit, which could skip a triangle at
the same `t`.

The side is that of the corners' order in the mesh the tree was built from. A
transform that mirrors, such as a negative scale, turns triangles over on the
screen: a ray taken into the mesh's own space still sees the original order,
so swap `Front` and `Back` if the renderer does not correct for it.

The search is compiled separately for each side, and `nearest` holds no test
for sides. A one-sided pick can cost more than a two-sided one, because it
searches on past the hits it leaves out. `nearest_facing_in` is the same for
trees in the caller's slices.

## Without a heap

`Bvh` needs a heap, which a WebAssembly library does not have. `build_into`
and `nearest_in` do the same work in slices of the caller's, in any build,
and `nearest_facing_in` takes a side as well:

```kern
module fixed
import "std/bvh"
import "std/geometry"
import "std/spatial"

func main() -> i32 {
    positions := [
        geometry.vec3(0.0f64, 0.0f64, 0.0f64),
        geometry.vec3(1.0f64, 0.0f64, 0.0f64),
        geometry.vec3(0.0f64, 1.0f64, 0.0f64),
    ]
    indices := [0u32, 1u32, 2u32]
    // room for up to 100 triangles
    var nodes: [100]bvh.Node = zero()
    var triangles: [100]bvh.Triangle = zero()
    match bvh.build_into(positions, indices, nodes, triangles) {
        Ok(used) => {
            count := len(indices) / 3usize
            ray := spatial.Ray {
                origin: geometry.vec3(0.25f64, 0.25f64, 1.0f64),
                direction: geometry.vec3(0.0f64, 0.0f64, -1.0f64),
            }
            match bvh.nearest_in(nodes[0usize:used], triangles[0usize:count], ray, spatial.forward()) {
                Some(hit) => print_str("hit")
                None => print_str("miss")
            }
        }
        Err(e) => return 1i32
    }
    println()
    return 0i32
}
```

```text
hit
```

Each slice needs one entry for each triangle. Pass exactly the parts that
`build_into` filled to queries and to
`bvh.refit_in(nodes[0usize:used], triangles[0usize:count], positions, indices)`.
Keep those slices together and modify them only through the BVH functions.
Refitting trusts the links, ranges and triangle IDs from the same successful
build. Supplying spare capacity or mixing trees can cause a trap or wrong
answers.

## Storage and time

`build` makes two allocations, both before it sorts, and at most 136 bytes
for each triangle. `mesh.bytes()` is the exact size. `nearest` allocates
nothing: its stack is a fixed array, which is enough because no tree is
deeper than 64 levels. Unusual meshes cannot make the tree deeper or larger.
They can make it slower to search: a ray that passes through the boxes of
many overlapping triangles has to test them all.

These are times on an Apple M4 Pro in a release build, for a rippled torus
over a ground of two large triangles. The rays are the 160,000 pixels of a
picture of it, 81% of which hit. The last column tests every triangle with
the same code. Other work was running on the machine. These are from
its quieter runs, and busier ones took two to three times as long on the
large mesh, so read them as rough sizes.

| Triangles | Build | One pick | Testing all |
| ---: | ---: | ---: | ---: |
| 2,002 | 0.6 ms | 0.18 µs | 11 µs |
| 50,002 | 20 ms | 0.3 µs | 0.25 ms |
| 1,000,002 | 0.5 to 0.6 s | 0.4 to 0.6 µs | 4 to 6 ms |

Run it with `go test ./tests -run TestBVHPicking -v`.

## How far to trust it

A tree that discards a box too eagerly gives answers that are nearly always
right, which is hard to notice. Here the answer is the same to the last bit
as testing every triangle, and that follows from the arithmetic:

- The boxes are minima and maxima of the corners, so a box contains those
  below it exactly.
- The span of a ray in a box is computed from operations that keep order when
  rounded, so a box never has a wider span than one that contains it.
- The `t` of a hit is held within the span of the triangle's own box.

The triangle test is the watertight one of Woop, Benthin and Wald (2013).
Boxes are widened by 2^-48 of the distance to the farthest part of the mesh,
so that a ray along an edge is not lost to rounding in the box test.

The [fixtures](../tests/run/bvh_differential.kern) compare the tree with the
scan, and aim rays from inside a closed surface at its corners and edges.
[Another](../tests/run/bvh_facing.kern) does so for each side, with every
winding of six stacked triangles.
[`tests/bvh_test.go`](../tests/bvh_test.go) compares it with integer
arithmetic in Go on 12,000 rays, for both sides and for each, where edges and corners are exact.
