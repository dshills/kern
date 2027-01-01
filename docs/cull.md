# Hierarchical scene culling (`std/cull`)

Build once over world-space axis-aligned boxes, then query each camera with a
[frustum](frustum.md) in the same coordinate system. The result matches a scan
with `f.intersects_aabb`, including boxes touching a plane. It gives potential
visibility. Objects hidden behind other objects can still pass. Query shadow
maps and reflections with their own frusta.

```kern
import "std/cull"
import "std/frustum"
import "std/spatial"

// For 1,024 instances, cull.node_count(1024usize) is 255.
// Keep these buffers across frames.
struct Batch {
    boxes: [1024]spatial.Aabb
    nodes: [255]cull.Node
    runs: [512]cull.Range
}

func prepare(batch: edit[Batch]) -> Result[usize, cull.Error] {
    return cull.build_into(batch.boxes, batch.nodes)
}

func frame(batch: edit[Batch], camera: view[frustum.Frustum]) -> Result[cull.Stats, cull.Error] {
    return cull.ranges_into(camera, batch.boxes, batch.nodes, batch.runs)
}
```

Fill every box before calling `prepare`. On success from `frame`, read the
first `stats.ranges` entries. Each run covers `[first, end)` in input order.
For a compatible instance buffer, draw `end - first` instances starting at
`first`. Runs merge across leaf boundaries. Keep separate batches for different
draw state or split runs at material boundaries.

## Storage and updates

All storage belongs to the caller. For `n` boxes, supply

- `cull.node_count(n)` nodes to `build_into`, which returns the number written.
- `n` slots of type `usize` to `visible_into(camera, boxes, nodes, ids)` for
  ascending indices. Read the first `stats.count` IDs. Here `stats.ranges` is zero.
- Alternatively, `ceil(n / 2)` ranges to `ranges_into` for the worst case of
  alternating visible and hidden objects. `stats.count` still counts objects.

An empty scene needs zero slots. Keep the nodes unchanged alongside the same
boxes. Call `cull.update(index, new_box, boxes, nodes)` to replace one box and
refit its ancestors in logarithmic time. After direct edits, resizing or
reordering, rebuild in linear time. Size animated bounds to include deformation.

Short buffers return `ShortNodes` or `ShortOutput`. Invalid bounds return
`BadBox(index)`, an out-of-range update returns `BadIndex`, and an invalid
camera returns `BadFrustum`. Build and update check inputs before writing.
Treat nodes as opaque. `BadTree` detects some inconsistent spans during traversal,
but stale bounds can silently hide objects. Discard query output on error.

## Cost

The balanced tree groups up to eight consecutive boxes per leaf. A stackless
walk skips outside groups and accepts inside groups in bulk. A fully visible
tree costs one group test and one range write with `ranges_into`. Producing IDs
still costs one write per visible object. `stats.groups` counts group tests and
`stats.objects` counts individual box tests in partially visible leaves.

Group nearby instances together, for example by city block or Morton code.
If you reorder boxes, keep a parallel map to application IDs. Scattered groups
can force a full scan plus hierarchy overhead. The [city benchmark](../bench/frustum/README.md)
compares ordered IDs and measures both paths over a moving camera.
