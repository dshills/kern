# Mesh edges and silhouettes (`std/edges`)

`std/edges` finds the edges of an indexed triangle mesh that a line drawing
needs. There are two parts:

- **Static edges** belong to the shape: open boundaries, creases, and edges
  where three or more triangles meet. `extract` and `extract_welded` list
  them once for all cameras.
- **Silhouettes** depend on the camera: edges where the surface turns from
  facing it to facing away. `prepare` or `prepare_welded` sorts the mesh
  once, and `silhouettes` lists them for each camera.

Vertices and indices have the types that [`std/scene`](../std/scene.kern)
writes. The module works in slices you supply. It allocates nothing,
contains no `unsafe` code and runs in the interpreter, native programs,
freestanding images and WebAssembly.

```kern
module demo
import "std/edges"
import "std/geometry"
import "std/linalg"
import "std/scene"

func at(x: f32, y: f32, z: f32) -> scene.Vertex { return scene.vertex(scene.xyz(x, y, z), scene.uniform(0.0f32)) }

func main() -> i32 {
    // a cube from -1 to 1, two triangles for each face
    vertices := [
        at(-1.0f32, -1.0f32, -1.0f32), at(1.0f32, -1.0f32, -1.0f32), at(-1.0f32, 1.0f32, -1.0f32), at(1.0f32, 1.0f32, -1.0f32),
        at(-1.0f32, -1.0f32, 1.0f32), at(1.0f32, -1.0f32, 1.0f32), at(-1.0f32, 1.0f32, 1.0f32), at(1.0f32, 1.0f32, 1.0f32)
    ]
    indices := [
        1u32, 3u32, 7u32, 1u32, 7u32, 5u32, 0u32, 4u32, 6u32, 0u32, 6u32, 2u32, 2u32, 6u32, 7u32, 2u32, 7u32, 3u32,
        0u32, 1u32, 5u32, 0u32, 5u32, 4u32, 4u32, 5u32, 7u32, 4u32, 7u32, 6u32, 0u32, 2u32, 3u32, 0u32, 3u32, 1u32
    ]

    var results: [36]edges.Edge = zero()
    var work: [36]edges.Side = zero()
    match edges.extract(vertices, indices, linalg.radians(30.0f64), results, work) {
        Ok(r) => print_u64(u64(r.creases))
        Err(e) => return 1i32
    }
    print_str(" creases\n")

    // once for the mesh
    var faces: [12]edges.Face = zero()
    var links: [36]edges.Link = zero()
    match edges.prepare(vertices, indices, faces, links) {
        Ok(a) => {
            // once for each frame
            var lines: [36]edges.Line = zero()
            for eye in [geometry.vec3(0.0f64, 0.0f64, 5.0f64), geometry.vec3(3.0f64, 0.0f64, 4.0f64), geometry.vec3(3.0f64, 3.0f64, 3.0f64)] {
                match edges.silhouettes(a, faces, links, edges.Camera.Perspective(eye), lines) {
                    Ok(r) => print_u64(u64(r.silhouettes))
                    Err(e) => return 1i32
                }
                print_str(" silhouettes\n")
            }
        }
        Err(e) => return 1i32
    }
    return 0i32
}
```

```text
12 creases
4 silhouettes
6 silhouettes
6 silhouettes
```

## Which vertices to use

Edges match by vertex number. A mesh that repeats a position with another
normal or texture coordinate therefore has a boundary along every such seam.
Give `mesh.weld`'s groups to the welded functions to join them. The results
then name groups, and a group's number is the first vertex at that position,
so it still indexes `vertices`:

```kern
module demo
import "std/edges"
import "std/mesh"
import "std/scene"

func ready(vertices: view[]scene.Vertex, indices: view[]u32, groups: edit[]u32, keys: edit[]mesh.Key, faces: edit[]edges.Face, links: edit[]edges.Link) -> Option[edges.Adjacency] {
    match mesh.weld(vertices, groups, keys) {
        Ok(distinct) => { }
        Err(e) => return None
    }
    match edges.prepare_welded(vertices, indices, groups, faces, links) {
        Ok(a) => return Some(a)
        Err(e) => return None
    }
}
```

`weld` joins positions that are equal, not ones that are merely close. Where
a corner lies partway along another triangle's edge, the edges there do not
match, and all of them are boundaries.

## Static edges

| Function | Storage, for `n` indices |
| --- | --- |
| `extract(vertices, indices, limit, results, work)` | `n` `Side`s in `work`, and at most `n` `Edge`s in `results` |
| `extract_welded(vertices, indices, groups, limit, results, work)` | the same, and one group per vertex |

Each `Edge` has vertices `a < b` and a `kind`:

| `Kind` | Meaning |
| --- | --- |
| `Boundary` | One triangle uses the edge. |
| `Crease` | Two use it, and the surface turns there by at least `limit`. |
| `Nonmanifold` | Three or more use it. No angle is measured. |

`limit` is in radians: 0 writes every edge, and above pi there are no
creases. The turn is 0 where two triangles are coplanar. Positions are
`f32`, so put the limit between the angles you want to separate, not on one.
Winding does not change the result.

`Report` has the `count` of edges written, its parts `boundaries`, `creases`
and `nonmanifold`, and two notes on the mesh: `flipped` and `skipped`,
explained below.

## Silhouettes

| Function | Time | Storage, for `n` indices |
| --- | --- | --- |
| `prepare(vertices, indices, faces, links)` | O(n log n) | `n / 3` `Face`s and `n` `Link`s |
| `prepare_welded(vertices, indices, groups, faces, links)` | O(n log n) | the same, and one group per vertex |
| `silhouettes(adjacency, faces, links, camera, results)` | O(n) | at most `adjacency.links` `Line`s in `results` |

`silhouettes` does not sort or allocate. It only reads the prepared storage,
so several cameras can share one mesh, also from different threads. If
`results` is shorter than `adjacency.links`, it counts the lines before it
writes any, which doubles the work.

Prepare again when vertices, indices or groups change. Moving the camera or
the whole object does not need it. Keep `adjacency`, `faces` and `links`
together: storage prepared for another mesh gives wrong lines or a trap.

Each `Line` has vertices `a < b` and a `kind`. Lines are in increasing order
of `a`, then `b`, as static edges are.

| `LineKind` | Meaning |
| --- | --- |
| `Silhouette` | Two triangles use the edge. One faces the camera, and the other does not. |
| `Boundary` | One triangle uses the edge. |
| `Nonmanifold` | Three or more use it. |

### The camera

- `Camera.Perspective(eye)` is the position of the eye.
- `Camera.Orthographic(direction)` is the direction of view, pointing away
  from the camera. Any length but 0 will do.

Both are in the space of the vertices. For an object with a transform, take
the camera into its space instead of moving the vertices:

```kern
module demo
import "std/edges"
import "std/geometry"
import "std/linalg"

func seen_by(model: geometry.Transform, eye: geometry.Vec3) -> Result[edges.Camera, linalg.Error] {
    inverse := linalg.transform_inverse(model)?
    return Ok(edges.Camera.Perspective(inverse.point(eye)))
}
```

For an orthographic camera use `inverse.direction(direction)`. Uneven scales
and mirrors are fine, because they do not move a camera through a plane.

### Winding

A triangle faces the camera if it appears counter-clockwise, as in
`std/mesh`. For an edge only the difference between its two triangles
matters. Turning the whole mesh inside out changes nothing, apart from
triangles seen edge-on.

If two neighbors are wound against each other, the one that comes later in
`indices` is treated as reversed for that edge, and `Adjacency.flipped`
counts the edge. A mesh with mixed winding therefore gets the right
silhouettes too, without being repaired first.

### Triangles seen edge-on

A triangle whose plane contains the camera faces neither way. It counts as
facing away. A cube seen straight along an axis then has one square as its
silhouette, around the near face, and not a second one around the far face.
An inside-out cube gets the far square, which looks the same in an
orthographic view.

"Contains" has a margin of 2^-30, about a billionth, to absorb rounding. It
is a fraction of the distance: for a perspective camera, from the eye to the
middle of the mesh plus the mesh's radius. The same margin serves every
triangle, so the triangles of a flat polygon agree, and a camera in its plane
does not see its diagonals. They can still disagree if the polygon is only
nearly flat, as when rotated vertices were rounded to `f32`, and the camera
is within that error of its plane. Any such line lies within the thin image
of the polygon. Moving the camera instead of the vertices avoids it.

In a closed mesh with consistent winding, silhouettes always form closed
loops, because each triangle is either facing the camera or not.

### Boundaries and nonmanifold edges

These are written for every camera, whichever way their triangles face:

- An open sheet ends at its boundary from wherever it is seen.
- Three or more triangles have no single inside and outside, so no camera
  can rule the edge out.

Their numbers are in `Adjacency` and do not change between frames. Skip them
by `kind` if you draw the static edges as well, which already include them.

### Combining both

A drawing usually needs the static edges, plus the lines of kind
`Silhouette`. An edge can be both a crease and a silhouette, as all of a
cube's are. Both lists are in the same order, so one pass over the two finds
the repeats.

Silhouettes are not tested for visibility: a line behind another part of the
mesh is included. Draw the lines with a depth test against the filled mesh to
hide those.

On a rounded surface the silhouette follows the edges of the triangles and
can zigzag. Static creases do not show such a surface's outline at all, which
is what silhouettes are for.

## Thin triangles

Triangles with equal, collinear or almost collinear corners have no normal
(see [`mesh.triangle`](mesh.md)). Both parts leave them out and count them as
`skipped`. One with two corners at the same position leaves no trace after
welding. One with three distinct corners in a line leaves a crack, whose
sides are boundaries.

## Errors

After any error the results are as they were, and so are `faces` and `links`.
Only `work` may have changed.

`extract`, `prepare` and their welded forms return `Error`:

| `Error` | Meaning |
| --- | --- |
| `Length` | The number of indices is not a multiple of 3, or `groups` is not as long as `vertices`. |
| `Index` | An index or group is not below the number of vertices. |
| `NonFinite` | A position is infinite or NaN. |
| `Limit` | `limit` is negative or NaN. Only for `extract`. |
| `Capacity` | `work`, `results`, `faces` or `links` is too short. |

`silhouettes` returns `ViewError`:

| `ViewError` | Meaning |
| --- | --- |
| `Camera` | The eye or direction has an infinite or NaN component, the direction is zero, or the eye is too near the limit of `f64` to measure from. |
| `Storage` | `faces` or `links` is shorter than `adjacency` says. |
| `Capacity` | `results` is too short. |

An eye inside the mesh, or on it, is not an error.
