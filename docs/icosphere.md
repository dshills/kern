# Geodesic spheres (`std/icosphere`)

`std/icosphere` makes a sphere by dividing the 20 triangles of an
icosahedron. Unlike a sphere of latitudes and longitudes it has no poles:
its triangles have similar sizes everywhere, and its vertices are shared.

Vertices and indices have the types that
[`std/scene`](../std/scene.kern) writes. The sphere builder matches
[`std/refine`](refine.md) vertex numbering and winding. Each vertex touches
at most six edges, so the builder can group edges by endpoint in linear time.
The module works in slices you supply. It allocates nothing, contains no
`unsafe` code and runs in the interpreter, native programs, freestanding
images and WebAssembly.

```kern
module demo
import "std/icosphere"
import "std/refine"
import "std/scene"

func main() -> i32 {
    // The sizes for level 2, from the table below.
    var vertices: [162]scene.Vertex = zero()
    var indices: [960]u32 = zero()
    var coarse: [42]scene.Vertex = zero()
    var coarse_indices: [240]u32 = zero()
    var work: [240]refine.Side = zero()
    match icosphere.build(2u32, 1.5f32, vertices, indices, coarse, coarse_indices, work) {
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
162 vertices, 320 triangles
```

Pass `vertices` and `indices` to `scene.Writer.indexed`. If they are longer
than the sphere needs, pass only the first `size.vertices` and
`size.indices` elements.

## Functions

| Function | Result |
| --- | --- |
| `measure(level)` | The exact `Size` of every slice for a level. |
| `build(level, radius, vertices, indices, coarse, coarse_indices, work)` | Writes the sphere, centered on the origin, and returns its `Size`. |

## Levels

Level 0 is the icosahedron. Each further level divides every triangle into
four and moves the new vertices out to the sphere.

| Level | Vertices | Triangles | Indices | Area missing | Farthest inside |
| --- | --- | --- | --- | --- | --- |
| 0 | 12 | 20 | 60 | 23.8% | 20.5% |
| 1 | 42 | 80 | 240 | 7.17% | 6.58% |
| 2 | 162 | 320 | 960 | 1.88% | 1.78% |
| 3 | 642 | 1,280 | 3,840 | 0.476% | 0.453% |
| 4 | 2,562 | 5,120 | 15,360 | 0.119% | 0.114% |
| 5 | 10,242 | 20,480 | 61,440 | 0.0299% | 0.0285% |
| 6 | 40,962 | 81,920 | 245,760 | 0.0075% | 0.0071% |

Every vertex is on the sphere, and the flat triangles between them lie
inside it. "Area missing" compares the mesh with the sphere. "Farthest
inside" is the deepest point of any triangle, as a part of the radius. From
level 2 on, each level leaves about a quarter of both.

Level `n` has `10 * 4^n + 2` vertices and `60 * 4^n` indices. `max_level` is
13, the last whose indices a `u32` can count.

For automatic selection based on projected outline error, see [`std/lod`](lod.md).

## Storage

| Slice | Length |
| --- | --- |
| `vertices` | `size.vertices` |
| `indices` | `size.indices` |
| `coarse` | `size.coarse_vertices` |
| `coarse_indices` | `size.coarse_indices` |
| `work` | `size.coarse_indices` |

The last three slices retain the size requirements of the previous level.
The builder subdivides in place, using `coarse_indices` for edge offsets
and `work` for edges. It still checks the length of `coarse` for API
compatibility but no longer reads or writes it. Level 0
needs none, and the slices may be empty. Longer slices are fine, and nothing
past these lengths is written.

What the slices contain before a call does not matter. What the scratch
contains after it has no meaning. The time is O(n) in the number of
indices.

## The mesh

- Triangles are counter-clockwise seen from outside.
- The mesh is closed: every edge has exactly two triangles. No two vertices
  are at the same position. The first 12 vertices have five neighbors, and
  all others six.
- Normals are unit vectors pointing straight out, and do not depend on the
  radius. For flat shading, give each triangle three vertices of its own.
- The largest triangle has at most about 1.3 times the area of the smallest,
  and the longest edge 1.2 times the length of the shortest.

The same level and radius always give the same mesh, on every target. Level
`n + 1` starts with the vertices of level `n`, in the same places, and
triangle `t` becomes triangles `4t` to `4t + 3`. So `t / 4` is the triangle
that `t` was cut from, and `t / 4^n` is its face of the icosahedron.

There are no texture coordinates. Any flat map of a sphere needs a seam, with
two vertices for each place on it, and this mesh has none. Shaders can look
up a texture by the normal instead.

To make another shape, such as a planet with hills, move the vertices along
their normals and then call [`mesh.normals`](mesh.md).

## Errors

After any error, every slice is as it was.

| `Error` | Meaning |
| --- | --- |
| `Level` | The level is above `max_level`. |
| `Radius` | The radius is infinite or NaN, or below `min_radius`. That includes zero and negative ones. |
| `Capacity` | A slice is shorter than `measure` says. |

They are checked in this order. `min_radius` is 2^-126, the smallest `f32`
with full precision. Below it, rounding would move vertices off the sphere.
