# Mesh normals, tangents and quality (`std/mesh`)

`std/mesh` computes smooth normals and tangents for indexed triangles, and
checks the quality of a mesh. It takes the vertex, index and texture coordinate types that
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
| `smooth_tangents(vertices, uvs, indices, groups, results, work)` | `tangents`, averaged over each group, for seams where a texture wraps around. See [Wrap seams](#wrap-seams). | `4n` `Sum`s |
| `bitangent(normal, tangent)` | Returns `w * (normal cross tangent)`, the direction of increasing v. | none |
| `quality(vertices, indices, limits)` | Counts the faults of a whole mesh and returns its worst values. See [Quality](#quality). | none |
| `shape(a, b, c)` | Measures the triangle of three `scene.Vertex`, or returns `None` if it is degenerate. Positions must be finite. | none |
| `faults(shape, limits)` | Says which limits a shape breaks. | none |

`uvs`, `groups` and `results` must be exactly `n` long. Scratch storage may
be longer, and its old contents do not matter. One array of `2n` `Sum`s
serves both `normals` and `tangents`, and `4n` serves `smooth_tangents` too.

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
calling `smooth_normals`. Setting `groups[i] = u32(i)` takes vertex `i`
out of the average, unless it is the one the others name. Any grouping is valid if
each entry is below the vertex count.

Positions must be equal to weld. Compute both sides of a seam from the same
numbers, or copy one from the other.

`smooth_normals` only joins the normals. `tangents` averages triangles
separately for each vertex, so the two copies can still have different
tangents on a curved surface. A normal map can make that seam visible
even when the normals match.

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

## Wrap seams

Where a texture wraps around a sphere or a tube, each copy of a seam vertex
has triangles on one side only. `tangents` gives each copy the direction of
its own side, so the two differ. On a sphere of 12 segments they are 26
degrees apart at 60 degrees of latitude, and a normal map shows a line
there. More segments make the angle smaller. `smooth_tangents` averages the
copies you group, and gives them the same tangent.

Start with every vertex in its own group, then join only the copies where
the texture continues.

```kern
module demo
import "std/mesh"
import "std/scene"

// Rows of `columns` vertices go around a tube. The last vertex of each row
// is at the same place as the first, one repeat of the texture later.
func shade_tube(vertices: edit[]scene.Vertex, uvs: view[]scene.Vec2, indices: view[]u32, columns: usize, groups: edit[]u32, keys: edit[]mesh.Key, tangents: edit[]scene.Tangent, work: edit[]mesh.Sum) -> Result[mesh.Report, mesh.Error] {
    // Both copies need the same normal first.
    mesh.weld(vertices, groups, keys)?
    mesh.smooth_normals(vertices, indices, groups, work)?
    for i in 0usize..len(groups) { groups[i] = u32(i) }
    for row in 0usize..len(vertices) / columns {
        first := row * columns
        groups[first + columns - 1usize] = u32(first)
    }
    return mesh.smooth_tangents(vertices, uvs, indices, groups, tangents, work)
}
```

Each vertex is compared with the one its group names:

| Must match | Otherwise | Keeps apart |
| --- | --- | --- |
| Position, exactly | `Index` | Separate places |
| Texture coordinates, apart from whole repeats in u and v | `Index` | Most unrelated UV islands, and the vertices of a pole |
| Normal, exactly | `Normal` | Hard creases |

Mirrored and unmirrored copies may share a group. They are averaged
separately, and every `w` is the one `tangents` gives. A line can remain
where the texture reverses direction. In the [normal map experiment](../bench/mesh/seams/README.md),
smoothing eliminated a 14.5° shading jump at a sphere’s wrap seam but left
the same jump at a mirrored seam.

The rest is up to you:

- **Group only continuous texture.** Two islands can meet with equal normals
  and with corners at whole numbers, such as (0, 0) and (1, 0). They pass
  every check, and their directions are averaged even if they are unrelated.
  Do not pass the groups from `weld` unless every shared position is a wrap
  seam.
- **Leave poles alone.** The texture turns all the way around a pole, so its
  vertices have no common direction.
- **Use coordinates that repeat at whole numbers.** If yours are scaled into
  part of an atlas, compute the tangents first and scale afterwards.
  Positive scales of u and v do not change them.
- **Split mirrored vertices first.** After `split_mirrored`, give each new
  vertex the group of its source: `groups[n + k] = groups[usize(sources[k])]`.
- **Keep baking and drawing alike.** Bake normal maps with the same tangents
  that you draw with.

If the directions of a group cancel, each vertex keeps its tangent from
`tangents` and counts in `fallbacks`. Vertices in groups of their own get
exactly what `tangents` gives.

## Degenerate geometry

Nothing here divides by zero or returns NaN. Each `Report` says what was
worked around.

| Field | Meaning |
| --- | --- |
| `skipped` | Triangles whose height is at most 2^-20 (about one millionth) of their longest edge, including repeated points. `tangents` and `smooth_tangents` also skip those whose texture coordinates have almost no area. |
| `fallbacks` | Vertices with no usable triangle, or whose triangles cancel, such as the two sides of a sheet. |
| `mixed` | Vertices where mirrored and unmirrored triangles meet. Only `tangents` and `smooth_tangents` set it. |

A fallback normal is the one the vertex already had if that is a unit
vector, and otherwise `(0, 0, 1)`. `scene.Writer` therefore accepts every
result. A fallback tangent is some unit vector perpendicular to the normal,
with `w = 1`.

Thin triangles far from the origin can pass the test even though `f32`
rounding has moved their corners. Build detailed meshes near the origin and
place them with a transform.

## Quality

`quality` measures every triangle against limits you choose. There are no
default limits, because a good value depends on the mesh.

```kern
module demo
import "std/math"
import "std/mesh"
import "std/scene"

func inspect(vertices: view[]scene.Vertex, indices: view[]u32) -> Result[bool, mesh.QualityError] {
    degree := math.pi / 180.0f64
    limits := mesh.Limits { height: 0.01f64, smallest: degree, largest: 175.0f64 * degree, lean: 90.0f64 * degree }
    q := mesh.quality(vertices, indices, limits)?
    if q.degenerate + q.slivers + q.sharp + q.blunt + q.leaning + q.unchecked == 0usize { return Ok(true) }
    // The counts say how many. The same two functions say which.
    for t in 0usize..q.triangles {
        match mesh.shape(vertices[usize(indices[3usize * t])], vertices[usize(indices[3usize * t + 1usize])], vertices[usize(indices[3usize * t + 2usize])]) {
            Some(s) => {
                f := mesh.faults(s, limits)
                valid := false
                match s.lean {
                    Some(angle) => valid = true
                    None => { }
                }
                if !valid || f.sliver || f.sharp || f.blunt || f.leaning {
                    print_u64(u64(t))
                    println()
                }
            }
            None => {
                print_u64(u64(t))
                println()
            }
        }
    }
    return Ok(false)
}
```

| `Shape` and `Limits` | Measures | Fault when | Counted in |
| --- | --- | --- | --- |
| `height` | Height above the longest edge, divided by that edge. An equilateral triangle has 0.866. | below the limit | `slivers` |
| `smallest` | The smallest angle | below the limit | `sharp` |
| `largest` | The largest angle | above the limit | `blunt` |
| `lean` | The largest angle between the face normal and a corner's normal | above the limit | `leaning` |

- **Cutoffs.** A value equal to its limit passes. Limits of 0, 0, pi and pi
  accept everything. Angles are in radians and rounded to `f64`, so do not
  expect a computed 45 degrees to equal `math.pi / 4` to the last bit.
- **Degenerate triangles.** These are the ones `normals` skips, at most
  2^-20 as high as their longest edge. That cutoff is fixed. They have no
  angles, so they count in `degenerate` and nowhere else. A `height` limit
  of 2^-20 or less finds nothing more.
- **Scale.** Every measure is a ratio or an angle, so the units of the mesh
  do not matter. A tiny, well-shaped triangle is not a fault. To find
  triangles below some absolute size, compare their edges yourself.
- **Overlap.** One triangle can have several faults. A needle, with one
  short edge, is a sliver and sharp. A cap, with its corner almost on the
  opposite edge, is also blunt.
- **Worst values.** `Quality` also keeps the least `height` and `smallest`
  and the greatest `largest` and `lean`. Without a triangle to measure they
  are 1, pi, 0 and 0.
- **Unusable normals.** If `scene.unit` rejects a corner's normal, the
  triangle has no `lean` and counts in `unchecked`. Its other measures
  still count. Check that `unchecked` is 0 before relying on `leaning`.

### What a lean means

`lean` compares two things you supplied: the winding, and the normals used
for shading. A large one means that they disagree. It does not say which is
wrong, and a small one does not prove that the triangle faces outwards.

- If the winding and the normals are both reversed, they agree.
- `normals` and `smooth_normals` derive normals from the winding. Those
  agree with a triangle that is inside out. Normals from another source,
  such as the gradient of a field, make a stronger check.
- Smooth normals lean on purpose. The shared corners of a cube lean 55
  degrees from each face. Normals bent for a lighting effect lean too.
  Choose a limit above what the shading needs. Above 90 degrees, a normal
  points behind its triangle.

[`std/edges`](edges.md) checks how triangles fit together. Its `flipped`
counts neighbours wound against each other. Its boundaries are open edges, and a
crease limit near pi finds folded surfaces. Even a closed mesh with
consistent winding can be inside out as a whole, which needs a separate test
such as the sign of its volume.

## Errors

Inputs are checked before any result is written. After an error, the
vertices, indices, groups, sources and tangents are unchanged. Scratch
storage may not be.

| `mesh.Error` | Cause |
| --- | --- |
| `Length` | The index count is not a multiple of 3, or `uvs`, `groups` or `results` does not match the vertices. |
| `Index` | An index or group is not below the vertex count, or `smooth_tangents` was given a group with different positions or texture coordinates that do not wrap. |
| `NonFinite` | A position or texture coordinate is infinite or NaN. |
| `Normal` | `tangents` or `smooth_tangents` was given a vertex normal that `scene.unit` rejects, or a group has different normals. |
| `Capacity` | Scratch storage or `sources` is too short, or there are more vertices than `u32` can number. |

`quality` returns a `mesh.QualityError` instead. `Limits` means that a limit
is NaN or out of range: `height` must be from 0 to 1, and the angles from 0
to pi. `Mesh(e)` holds one of the errors above, and is never `Normal`.
