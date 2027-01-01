# Mesh subdivision (`std/refine`)

`std/refine` divides every triangle of an indexed mesh into four by joining
the midpoints of its sides. Triangles that share an edge share its midpoint,
so the result has no cracks and no duplicate vertices.

Vertices, indices and texture coordinates have the types that
[`std/scene`](../std/scene.kern) writes. The module works in slices you
supply. It allocates nothing, contains no `unsafe` code and runs in the
interpreter, native programs, freestanding images and WebAssembly.

```kern
module demo
import "std/geometry"
import "std/mesh"
import "std/refine"
import "std/scene"

// Divide an octahedron twice, moving every vertex onto the unit sphere.
func sphere(vertices: edit[]scene.Vertex, indices: edit[]u32) -> Result[refine.Size, mesh.Error] {
    axes := [scene.xyz(1.0f32, 0.0f32, 0.0f32), scene.xyz(-1.0f32, 0.0f32, 0.0f32), scene.xyz(0.0f32, 1.0f32, 0.0f32), scene.xyz(0.0f32, -1.0f32, 0.0f32), scene.xyz(0.0f32, 0.0f32, 1.0f32), scene.xyz(0.0f32, 0.0f32, -1.0f32)]
    var coarse: [6]scene.Vertex = zero()
    for i in 0usize..6usize { coarse[i] = scene.vertex(axes[i], axes[i]) }
    faces := [
        0u32, 2u32, 4u32, 2u32, 1u32, 4u32, 1u32, 3u32, 4u32, 3u32, 0u32, 4u32,
        2u32, 0u32, 5u32, 1u32, 2u32, 5u32, 3u32, 1u32, 5u32, 0u32, 3u32, 5u32
    ]

    var work: [96]refine.Side = zero()
    var middle: [18]scene.Vertex = zero()
    var middle_faces: [96]u32 = zero()
    refine.subdivide(coarse, faces, middle, middle_faces, work)?
    for i in 0usize..18usize { middle[i].position = middle[i].normal }
    report := refine.subdivide(middle, middle_faces, vertices, indices, work)?
    for i in 0usize..report.size.vertices { vertices[i].position = vertices[i].normal }
    return Ok(report.size)
}

func main() -> i32 {
    var vertices: [66]scene.Vertex = zero()
    var indices: [384]u32 = zero()
    match sphere(vertices, indices) {
        Ok(size) => {
            print_u64(u64(size.vertices))
            print_str(" vertices, ")
            print_u64(u64(size.indices / 3usize))
            print_str(" triangles\n")
        }
        Err(e) => return 1i32
    }
    return 0i32
}
```

```text
66 vertices, 128 triangles
```

## Functions

| Function | Result |
| --- | --- |
| `measure(count, indices, work)` | The exact `Size` of the result for a mesh of `count` vertices. |
| `subdivide(vertices, indices, results, refined, work)` | Writes the new vertices and indices, and returns a `Report`. |
| `subdivide_uvs(uvs, midpoints, results)` | Writes the texture coordinates of the new vertices. |

`Report` holds the `size` and the number of `fallbacks`, explained under
[Normals](#normals).

## Storage

For `v` vertices, `n` indices and `e` distinct edges:

| Slice | Exact size | Always enough |
| --- | --- | --- |
| `work` | `n` `Side`s | `n` |
| `results` | `v + e` vertices, `size.vertices` | `v + n` |
| `refined` | `4n` indices, `size.indices` | `4n` |

Slices may be longer. Only the first `size.vertices` and `size.indices`
elements are written. `measure` sorts the edges, and `subdivide` sorts them
again, so skip `measure` if the sizes in the last column are acceptable. In
a closed mesh every edge has two triangles, and `e` is `n / 2`.

Both functions take O(n log n) time. To divide more than once, call
`subdivide` on its own results with a second pair of slices. Each level has
four times as many triangles.

## Order

The numbering is fixed, so the same mesh always gives the same result:

- Old vertices keep their numbers. The midpoints follow in increasing order
  of the edge's lower-numbered end, then its higher-numbered one. The order
  and winding of the triangles do not affect this.
- Old triangle `t`, with corners `a`, `b` and `c`, becomes new triangles
  `4t` to `4t + 3`:

| Triangle | Corners |
| --- | --- |
| `4t` | `a`, `ab`, `ca` |
| `4t + 1` | `ab`, `b`, `bc` |
| `4t + 2` | `ca`, `bc`, `c` |
| `4t + 3` | `ab`, `bc`, `ca` |

All four are wound as the old one was.

## Seams and boundaries

Edges match by vertex number, in either direction. A boundary edge gets a
midpoint like any other, and an edge used by three or more triangles still
gets only one.

A mesh that repeats a position, for a sharp normal or a texture seam, gets a
midpoint for each copy of the edge. Each copy keeps its own normal and
texture coordinates, so the seam survives. The copies' midpoints are at
exactly the same position, so no gap appears and `mesh.weld` can still join
them. To join the copies before dividing, use the groups from
[`mesh.weld`](mesh.md#seams) to remap each index with
`indices[k] = groups[usize(indices[k])]`. This keeps the first vertex's
normal and texture coordinates at each shared position. The other copies
remain in the vertex slice but no triangle uses them.

Where a corner lies partway along another triangle's edge, the two sides do
not match, before or after.

## Normals

Vertex normals must be unit vectors, as `scene.Writer` requires. Call
`mesh.normals` first if the mesh has none yet.

A midpoint's normal points along the sum of its two ends' normals. On a face
with flat shading that is the face's normal. Where the two are opposite the
sum has no direction. The midpoint then gets the normal of its
lower-numbered end, and `fallbacks` counts it.

The new normals are interpolated, not measured. The division itself does not
move the surface, so they remain as good as the old ones. If you then move
vertices, as for a height field, call `mesh.normals` or `mesh.smooth_normals`
again.

## Texture coordinates and other attributes

After `subdivide` returns `Ok`, `work[k]` names the two ends, `a` and `b`, of
new vertex `vertices + k`. `subdivide_uvs` uses this to average texture
coordinates:

```kern
module demo
import "std/mesh"
import "std/refine"
import "std/scene"

func textured(vertices: view[]scene.Vertex, uvs: view[]scene.Vec2, indices: view[]u32, results: edit[]scene.Vertex, result_uvs: edit[]scene.Vec2, refined: edit[]u32, work: edit[]refine.Side) -> Result[refine.Size, mesh.Error] {
    report := refine.subdivide(vertices, indices, results, refined, work)?
    refine.subdivide_uvs(uvs, work[0usize:report.size.midpoints], result_uvs)?
    return Ok(report.size)
}
```

Do the same for colors or other values of your own. Recompute tangents with
`mesh.tangents`.

## Thin triangles

Triangles with equal or collinear corners are divided like the others.
Leaving one out would open a crack beside it. A side from a vertex to itself
is a point: it gets no new vertex, and its midpoint is that vertex.

This is why the edges do not come from [`std/edges`](edges.md), which skips
triangles that have no direction. For a mesh without such triangles,
`edges.extract` with a limit of 0 lists the same edges in the same order.

## Errors

The functions return [`mesh.Error`](mesh.md). After any error the results are
as they were. Only `work` may have changed.

| `Error` | Meaning |
| --- | --- |
| `Length` | The number of indices is not a multiple of 3. |
| `Index` | An index is not below the number of vertices, or a midpoint's end is not below the number of texture coordinates. |
| `NonFinite` | A position or texture coordinate is infinite or NaN. |
| `Normal` | A vertex normal is not a unit vector. |
| `Capacity` | `work`, `results` or `refined` is too short, or the number of vertices or indices in the result does not fit in `u32`. |

Every vertex is checked, including ones that no triangle uses.

Positions are averaged in `f64`, so no finite input overflows. Triangles only
a few `f32` steps across can lose their area when divided, because a midpoint
may round to one of its ends. `mesh.quality` finds such triangles.
