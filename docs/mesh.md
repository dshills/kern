# Mesh normals and tangents (`std/mesh`)

`std/mesh` computes smooth normals and tangents for indexed triangles. It
takes the vertex, index and texture coordinate types that
[`std/scene`](../std/scene.kern) writes, and works entirely in slices you
supply. It allocates nothing, contains no `unsafe` code and runs in the
interpreter, native programs, freestanding images and WebAssembly.

```kern
module demo
import "std/mesh"
import "std/scene"

// Fill in normals from the positions, then tangents from the normals.
func shade(vertices: edit[]scene.Vertex, uvs: view[]scene.Vec2, indices: view[]u32, tangents: edit[]scene.Tangent, work: edit[]mesh.Sum) -> Result[(), mesh.Error] {
    mesh.normals(vertices, indices, work)?
    report := mesh.tangents(vertices, uvs, indices, tangents, work)?
    if report.mixed != 0usize { print_str("call split_mirrored first\n") }
    return Ok(())
}
```

## Functions

| Function | Result | Scratch storage, for `n` vertices |
| --- | --- | --- |
| `triangle_normal(a, b, c)` | Returns the unit face normal for three finite `scene.Vec3` positions, or `None` for the same degenerate faces skipped by `triangle`. Skips computing corner angles. | none |
| `normals(vertices, indices, work)` | Writes each vertex's normal. Vertices with different indices stay separate. | `n` `Sum`s |
| `weld(vertices, groups, work)` | Groups vertices at equal positions and returns the number of groups. | `n` `Key`s |
| `smooth_normals(vertices, indices, groups, work)` | Writes each vertex's normal, averaged over its group. | `n` `Sum`s |
| `split_mirrored(vertices, uvs, indices, sources, work)` | Gives mirrored triangles their own vertices and returns how many to add. | `n` `u32`s |
| `tangents(vertices, uvs, indices, results, work)` | Writes one `scene.Tangent` per vertex for `scene.Writer.indexed_uv_tangent`. Needs unit normals. | `2n` `Sum`s |
| `bitangent(normal, tangent)` | Returns `w * (normal cross tangent)`, the direction of increasing v. | none |

`uvs`, `groups` and `results` must be exactly `n` long. Scratch storage may
be longer, and its old contents do not matter. One array of `2n` `Sum`s
serves both `normals` and `tangents`.

## Conventions

- **Winding.** Triangles are counter-clockwise seen from outside, in
  right-handed axes, as in `std/geometry` and `std/scene`.
- **Weights.** A triangle counts at each of its corners by its angle there.
  Cutting a flat polygon into triangles differently does not change the
  result, so the eight shared corners of a cube point exactly outwards.
- **Tangents.** `(x, y, z)` is a unit vector towards increasing u,
  perpendicular to the normal. `w` is 1, or -1 where the texture is
  mirrored. It is the sign of the triangle's area in texture space, so it
  assumes normals on the counter-clockwise side.
- **Direction of v.** The bitangent follows v as you stored it. If your
  normal maps expect the opposite v, flip their green channel or `w`.
- **Precision.** Inputs and results are `f32` and the arithmetic is `f64`.
  Any finite positions and texture coordinates are safe from overflow.

These tangents are not those of MikkTSpace, which also splits vertices by its own
rules. Normal maps baked for it can show slight shading differences.

## Seams

A texture seam needs two vertices at one position, with different texture
coordinates. `normals` would shade the two sides separately and leave a
visible line. Weld the positions first.

```kern
module demo
import "std/mesh"
import "std/scene"

func smooth(vertices: edit[]scene.Vertex, indices: view[]u32, groups: edit[]u32, keys: edit[]mesh.Key, work: edit[]mesh.Sum) -> Result[mesh.Report, mesh.Error] {
    mesh.weld(vertices, groups, keys)?
    return mesh.smooth_normals(vertices, indices, groups, work)
}
```

Welding joins every vertex at the same position, including those you
duplicated for a sharp edge. To keep an edge sharp, change `groups` before
calling `smooth_normals`. Setting `groups[i] = i` takes vertex `i` out of
the average, unless it is the one the others name. Any grouping is valid if
each entry is below the vertex count.

Positions must be equal to weld. Compute both sides of a seam from the same
numbers, or copy one from the other.

## Mirrored textures

Artists often reuse half a texture by mirroring it. A vertex on the line
between the halves would need both signs of `w`. `tangents` never averages
the two sides. It uses the side with the larger total angle and counts the
vertex in `report.mixed`. `split_mirrored` removes the conflict. It rewrites
`indices` and lists the vertex each new one copies.

```kern
module demo
import "std/mesh"
import "std/scene"

// The first n vertices are in use and the rest are spare. Returns the new n.
func split(vertices: edit[]scene.Vertex, uvs: edit[]scene.Vec2, n: usize, indices: edit[]u32, sources: edit[]u32, work: edit[]u32) -> Result[usize, mesh.Error] {
    spare := len(vertices) - n
    if len(sources) < spare { spare = len(sources) }
    added := mesh.split_mirrored(vertices[0usize:n], uvs[0usize:n], indices, sources[0usize:spare], work)?
    for k in 0usize..added {
        vertices[n + k] = vertices[usize(sources[k])]
        uvs[n + k] = uvs[usize(sources[k])]
    }
    return Ok(n + added)
}
```

Limiting `sources` to the spare vertices makes a mesh that would not fit
return `Capacity` with its indices unchanged. `n` spare vertices are always
enough. Compute normals before splitting, so that both copies share one.

## Degenerate geometry

Nothing here divides by zero or returns NaN. Each `Report` says what was
worked around.

| Field | Meaning |
| --- | --- |
| `skipped` | Triangles whose height is at most 2^-20 (about one millionth) of their longest edge, including repeated points. `tangents` also skips those whose texture coordinates have almost no area. |
| `fallbacks` | Vertices with no usable triangle, or whose triangles cancel, such as the two sides of a sheet. |
| `mixed` | Vertices where mirrored and unmirrored triangles meet. Only `tangents` sets it. |

A fallback normal is the one the vertex already had if that is a unit
vector, and otherwise `(0, 0, 1)`. `scene.Writer` therefore accepts every
result. A fallback tangent is some unit vector perpendicular to the normal,
with `w = 1`.

Thin triangles far from the origin can pass the test even though `f32`
rounding has moved their corners. Build detailed meshes near the origin and
place them with a transform.

## Errors

Inputs are checked before any result is written. After an error, the
vertices, indices, groups, sources and tangents are unchanged. Scratch
storage may not be.

| `mesh.Error` | Cause |
| --- | --- |
| `Length` | The index count is not a multiple of 3, or `uvs`, `groups` or `results` does not match the vertices. |
| `Index` | An index or group is not below the vertex count. |
| `NonFinite` | A position or texture coordinate is infinite or NaN. |
| `Normal` | `tangents` was given a vertex normal that `scene.unit` rejects. |
| `Capacity` | Scratch storage or `sources` is too short, or there are more vertices than `u32` can number. |
