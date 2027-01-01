# Partitioning indexed triangles with `std/meshlet`

`meshlet.build` packs consecutive triangles into clusters for culling or
upload. Each cluster takes the longest prefix that fits both limits. It
preserves winding, triangle order, repeated corners and degenerate faces.
Vertex identity is the source index, so coincident vertices with different
normals or UVs remain distinct. For tighter boxes, supply triangles already
ordered by spatial locality.

```kern
module example
import "std/frustum"
import "std/linalg"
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
            vertices[2usize].position.z = 0.5f32
            match meshlet.refit(vertices, remap[0usize:n.vertices], clusters[0usize:n.clusters]) {
                Err(e) => return 7i32
                Ok(done) => {
                    if clusters[0usize].bounds.max.z != 0.5f64 { return 8i32 }
                }
            }
            var ranges: [1]meshlet.IndexRange = zero()
            match frustum.Frustum.from_matrix_webgl(linalg.Mat4.identity()) {
                Err(e) => return 4i32
                Ok(f) => {
                    match meshlet.visible_ranges(clusters[0usize:n.clusters], len(indices), f, ranges) {
                        Err(e) => return 5i32
                        Ok(used) => {
                            if used != 1usize || ranges[0usize].first != 0usize || ranges[0usize].count != len(indices) { return 6i32 }
                        }
                    }
                }
            }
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
in the same coordinate system.

## Build errors and cost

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

## Updating bounds after animation

After changing positions, call `meshlet.refit(vertices, remap, clusters)`
before culling. It recomputes tight boxes from scratch, so they can shrink
as well as grow. Only `bounds` changes. Rebuild if triangle connectivity or
source numbering changes.

Pass the initialized prefixes from `build`. To update a subset of clusters,
keep the remap based at entry zero and include every cluster that shares a
moved vertex. Each span is checked independently. Unreferenced vertices and
remap entries, old bounds and triangle fields are ignored. The caller is
responsible for matching the remap to the partition.

The result is `Result[(), meshlet.RefitError]`. An empty cluster slice
succeeds. Any error leaves all clusters unchanged.

- `InvalidSpan` means a vertex count outside 1 through 256 or a span
  extending beyond the remap.
- `Index` means a referenced source index is outside the vertex slice.
- `NonFinite` means a referenced position contains infinity or NaN.

Validation and refitting take two passes over the referenced remap entries,
with constant extra space and no allocation.

## Culling into indexed draws

Call `meshlet.visible_ranges(clusters, index_count, f, output)` each frame
with the initialized cluster prefix from `build`, the length of the original
index stream, a mesh-space `frustum.Frustum` and an editable slice of
`meshlet.IndexRange`. On `Ok(used)`, draw the first `used` ranges in order.
Each range starts at `first` and spans `count` **indices** in the original
global buffer. For example, two adjacent visible clusters of one and two
triangles starting at index 12 yield a single range with `first = 12` and
`count = 9`. The cluster-local byte stream requires a separate remap per
cluster and cannot be drawn this way.

A cluster contributes exactly when `f.intersects_aabb(c.bounds)` is true,
including boundary contact. Each hidden cluster ends the current run.
An empty partition or a fully culled mesh returns zero. The caller must
ensure the boxes enclose the indexed geometry and the index buffer matches
the partition. The function reads neither vertex data nor remap fields.

The function returns `Result[usize, meshlet.RangeError]`. On any error the
output stays unchanged. On success only the used prefix changes.

- `InvalidFrustum` means `f.valid()` failed, even for empty input.
- `InvalidPartition` means the clusters fail to cover exactly
  `[0, index_count)` in order with positive triangle counts, without
  overlaps or gaps.
- `InvalidBounds` means a cluster fails `bounds.valid()`.
- `Capacity` means the visible runs exceed the output length.

For C clusters, rounding C / 2 up always suffices because successive runs
need at least one hidden cluster between them. With that much space the
validation pass skips visibility testing. Smaller buffers work whenever
the exact result fits, with an extra visibility test per cluster during
validation. Both paths take O(C) time and constant scratch space without
allocation.
