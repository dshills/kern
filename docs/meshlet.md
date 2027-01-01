# Partitioning indexed triangles with `std/meshlet`

`meshlet.build` packs consecutive triangles into clusters for culling or
upload. Each cluster takes the longest prefix that fits both limits. It
preserves winding, triangle order, repeated corners and degenerate faces.
Vertex identity is the source index, so coincident vertices with different
normals or UVs remain distinct. For tighter boxes, supply triangles already
ordered by spatial locality.

This quad uses one cluster per triangle to show two animation updates.
Moving vertex 2 affects both triangles. Moving vertex 3 affects only the
second. Both frames reuse the original indices and partition.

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
    limits := meshlet.Limits { vertices: 4usize, triangles: 1usize }
    var clusters: [2]meshlet.Cluster = zero()
    var remap: [6]u32 = zero()
    var local: [6]u8 = zero()
    var work: [4]usize = zero()
    match meshlet.build(vertices, indices, limits, clusters, remap, local, work) {
        Err(e) => return 1i32
        Ok(n) => {
            if n.clusters != 2usize || n.vertices != 6usize { return 2i32 }
            // Frame 1. Refit both owners of the shared corner.
            vertices[2usize].position.z = 0.5f32
            match meshlet.refit(vertices, remap[0usize:n.vertices], clusters[0usize:n.clusters]) {
                Err(e) => return 7i32
                Ok(done) => {
                    if clusters[0usize].bounds.max.z != 0.5f64 { return 8i32 }
                    if clusters[1usize].bounds.max.z != 0.5f64 { return 9i32 }
                }
            }
            // Frame 2. Slice the descriptors, keeping the remap based at zero.
            vertices[3usize].position.z = -0.5f32
            match meshlet.refit(vertices, remap[0usize:n.vertices], clusters[1usize:2usize]) {
                Err(e) => return 10i32
                Ok(done) => {
                    if clusters[1usize].bounds.min.z != -0.5f64 { return 11i32 }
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
            for c in clusters[0usize:n.clusters] {
                for j in 0usize..(3usize * c.triangle_count) {
                    i := c.index_offset + j
                    source := remap[c.vertex_offset + usize(local[i])]
                    if source != indices[i] { return 3i32 }
                }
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

When only positions change, keep the source vertex numbering and index
stream unchanged. Write the new positions, then call `meshlet.refit` before
culling. It recomputes tight boxes from scratch, so they can shrink as well
as grow. Only `bounds` changes. Rebuild if you reorder triangles, change
connectivity or renumber vertices.

For a full refit, pass the initialized prefixes from `build`. For a subset,
include every cluster that references a moved vertex, including vertices
restored to their original positions. Keep the full source vertex array and
the same remap prefix in both cases. The quad's remap is `[0, 1, 2, 0, 2, 3]`.
The second descriptor still has `vertex_offset = 3` when sliced alone.
Passing only the last three remap entries makes that span invalid. A shifted
or mismatched remap can also pass validation and silently select wrong
vertices.

A contiguous slice updates the original descriptors in place. For scattered
clusters, gather copies into a temporary array and retain their original
cluster IDs. Refit only the populated prefix, then copy each updated box
back to its owner on success. Cull with the full partition in its original
order. Skipping the copy leaves stale boxes. Passing a partial batch to
`visible_ranges` with the full index count returns `InvalidPartition`.

The [moving terrain benchmark](../bench/meshlet/refit/README.md) measures
the cost of finding affected clusters as well as gathering, refitting and
copying them back. On that terrain, subset updates won for a 64×64 patch.
At 112×112, finding the clusters erased the savings. If you already know
an edit is broad, you can skip discovery and refit everything. Measure the
crossover on your own mesh and edit pattern.

Each span is checked independently. Unreferenced vertices and remap
entries, old bounds and triangle fields are ignored.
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
