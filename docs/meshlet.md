# Partitioning indexed triangles with `std/meshlet`

`meshlet.build` packs consecutive triangles into clusters for culling or
upload. Each cluster takes the longest prefix that fits both limits. It
preserves winding, triangle order, repeated corners and degenerate faces.
Vertex identity is the source index, so coincident vertices with different
normals or UVs remain distinct. For tighter boxes, supply triangles already
ordered by spatial locality.

```kern
module example
import "std/meshlet"
import "std/scene"

func main() -> i32 {
    var vertices: [4]scene.Vertex = zero()
    vertices[1usize].position = scene.xyz(1.0f32, 0.0f32, 0.0f32)
    vertices[2usize].position = scene.xyz(1.0f32, 1.0f32, 0.0f32)
    vertices[3usize].position = scene.xyz(0.0f32, 1.0f32, 0.0f32)
    indices := [0u32, 1u32, 2u32, 0u32, 2u32, 3u32]
    limits := meshlet.Limits { vertices: 4usize, triangles: 2usize }
    var clusters: [2]meshlet.Cluster = zero()
    var remap: [6]u32 = zero()
    var local: [6]u8 = zero()
    var work: [4]usize = zero()
    match meshlet.build(vertices, indices, limits, clusters, remap, local, work) {
        Err(e) => return 1i32
        Ok(n) => {
            if n.clusters != 1usize || n.vertices != 4usize { return 2i32 }
            c := clusters[0usize]
            for j in 0usize..(3usize * c.triangle_count) {
                i := c.index_offset + j
                source := remap[c.vertex_offset + usize(local[i])]
                if source != indices[i] { return 3i32 }
            }
        }
    }
    return 0i32
}
```

## Storage and results

For V vertices and I indices, these lengths always suffice.

| Caller buffer | Element | Length | Written on success |
| --- | --- | --- | --- |
| `clusters` | `meshlet.Cluster` | I / 3 | First `n.clusters` descriptors |
| `remap` | `u32` | I | First `n.vertices` source indices |
| `local` | `u8` | I | One local number per source corner |
| `work` | `usize` | V | Scratch, initial contents ignored |

Smaller descriptor and remap buffers work when the packed result fits.
Each cluster numbers its vertices from zero in order of first use.
Its `vertex_count` entries start at `vertex_offset` in `remap`. A source
shared across clusters appears once in each. Both index streams use the
same `index_offset`, measured in corners. An empty index stream produces
zero clusters and zero remap entries.

`bounds` is a closed mesh-space `spatial.Aabb`. Its extrema are exact
widenings of the referenced f32 positions, including for flat or point
clusters. Use `frustum.intersects_aabb(c.bounds)` on a Frustum expressed
in the same coordinate system. Rebuild or enlarge the boxes if animation
moves positions outside them.

## Errors and cost

- `InvalidLimits` means the vertex limit is outside 3 through 256 or the
  triangle limit is zero.
- `Length` means the index count is not divisible by three.
- `Index` means a source index is outside the vertex slice.
- `NonFinite` means any position component is infinite or NaN, even on an
  unused vertex. Normals and other attributes are ignored.
- `Capacity` means a caller buffer is too short.

On error only scratch may change. A counting pass checks the exact output
sizes before emission. Each pass clears the vertex table once and records
one-based remap offsets. An offset at or below the current cluster's base
is stale. This keeps total work O(V + I), even with one triangle per
cluster, with no allocation or host calls.
