# Meshes from sampled fields (`std/isosurface`)

`std/isosurface` turns a grid of samples into indexed triangles along the
surface where the field is zero. Use it to draw a solid described with
[`std/sdf`](sdf.md), or any other field that is negative inside and positive
outside.

It works entirely in slices you supply. It allocates nothing and contains no
`unsafe` code. Vertices and indices have the types
[`std/scene`](../std/scene.kern) writes, and [`std/mesh`](mesh.md) computes
their normals.

```kern
module demo
import "std/geometry"
import "std/isosurface"
import "std/mesh"
import "std/scene"
import "std/sdf"

// Two balls joined by a fillet.
func model(p: geometry.Vec3) -> f64 {
    a := sdf.sphere(p, geometry.vec3(-0.5f64, 0.0f64, 0.0f64), 0.6f64)
    b := sdf.sphere(p, geometry.vec3(0.5f64, 0.0f64, 0.0f64), 0.6f64)
    return sdf.smooth_unite(a, b, 0.3f64)
}

func main() {
    grid := isosurface.Grid {
        origin: geometry.vec3(-1.3f64, -0.9f64, -0.9f64),
        spacing: geometry.vec3(0.2f64, 0.2f64, 0.2f64),
        nx: 14usize,
        ny: 10usize,
        nz: 10usize,
    }
    var samples: [1400]f64 = zero()
    var work: [2240]u32 = zero() // isosurface.work_per_sample * nx * ny
    var vertices: [1500]scene.Vertex = zero()
    var indices: [9000]u32 = zero()
    var sums: [1500]mesh.Sum = zero()

    match isosurface.sample(grid, |p| model(p), samples) {
        Ok(done) => { }
        Err(e) => expect(false)
    }
    match isosurface.extract(grid, samples, vertices, indices, work) {
        Ok(size) => {
            expect(size.vertices > 0usize && size.open == 0usize)
            match mesh.normals(vertices[0usize:size.vertices], indices[0usize:size.indices], sums) {
                Ok(report) => expect(report.fallbacks == 0usize)
                Err(e) => expect(false)
            }
        }
        Err(e) => expect(false)
    }
}
```

`vertices[0usize:size.vertices]` and `indices[0usize:size.indices]` are then
ready for `scene.Writer.indexed`. The normals `extract` writes are zero, which
`scene.Writer` rejects, so a forgotten call to `mesh.normals` gives an error.

## Functions

| Function | Result |
| --- | --- |
| `sample(grid, field, samples)` | Fills `samples` with the field's value at each point. |
| `measure(grid, samples, work)` | Returns the exact `Size` of the mesh without writing it. |
| `extract(grid, samples, vertices, indices, work)` | Writes the mesh and returns its `Size`. |
| `grid.point(i, j, k)` | Position of a sample |
| `grid.samples()` | `nx * ny * nz`, or `None` if that overflows |

`samples` must be exactly `nx * ny * nz` long, with x varying fastest, then y,
then z. `work` needs `work_per_sample * nx * ny` entries, which is 16 for each
sample of one layer. Its contents do not matter. The other slices may be longer
than needed, and `extract` leaves the rest alone.

If you can allocate, call `measure` and then allocate exactly that much.
`extract` measures again before it writes, so `measure` is only worth calling
when you need the size first.

## Conventions

- **Sign.** Negative is solid, positive is outside, and zero is solid. The
  values need not be distances.
- **Grid.** `nx`, `ny` and `nz` count samples, not cells. Spacing may differ by
  axis and must be positive.
- **Winding.** Triangles are counter-clockwise seen from outside, as in
  `std/mesh`.
- **Sharing.** Triangles that meet at an edge of the grid use the same vertex.
  Every vertex is used by some triangle.

## Closed meshes

The method is marching tetrahedra. Each cube of eight samples becomes six
tetrahedra, in which the field is taken to be linear. Neighbouring cubes agree
on their common face, so there are no cracks.

`size.open` counts the solid samples on the outside of the grid. When it is 0
the mesh is closed: every edge is used as often in one direction as in the
other. Otherwise the surface may end at the grid, leaving a hole. Leave at least
one layer of outside samples around a model to avoid that.

In a closed mesh, an edge normally has exactly two triangles. It can have more
where solids meet at a sample that is exactly zero, or nearly so.

## Surfaces through samples

A surface that crosses an edge within 2^-16 of its length from a sample gets a
vertex at the sample itself. All the edges there share it, and triangles that
repeat a vertex after snapping are dropped. A box with its faces on the grid therefore comes
out exactly, without slivers.

| Input | Mesh |
| --- | --- |
| Solids that touch at zero | One solid, without a wall between them |
| A flat solid, zero on a plane of samples and positive around it | Both sides, back to back on the same vertices. `mesh.normals` counts them all as `fallbacks`, because the two sides cancel. |
| A single zero sample, or a line of them | Nothing |

Rounding matters when a flat face lies on a plane of samples. If it makes those
samples slightly positive instead of zero, they are outside, and the edges of
the solid are cut off by up to a cell. Move the grid by part of a cell, or
subtract a small amount from the field. For distances, a millionth of the
spacing is often enough. The vertices still land on the samples.

## Accuracy

- Vertices are at most about L²/(8r) from a smooth surface, for a grid edge of
  length L (the longest are cell diagonals) and a radius of curvature r. Halving
  the spacing divides the error by four and multiplies the samples by eight.
- Sharp edges are cut off within a cell, unless they follow the grid. Features
  thinner than a cell can vanish.
- Triangles vary in size and shape. Expect about twice as many triangles as
  vertices.

## Errors

Inputs are checked before any vertex or index is written.

| `isosurface.Error` | Cause |
| --- | --- |
| `Grid` | An origin or spacing that is not finite, a spacing that is not positive, a position beyond the `f32` range, or neighbouring samples at the same `f32` position. |
| `Length` | `samples` is not `nx * ny * nz` long, or that product overflows. |
| `NonFinite` | A sample is NaN, or the surface crosses an edge with an infinite sample. |
| `Capacity` | `vertices`, `indices` or `work` is too short, or `u32` cannot count the vertices or indices. |

These are not errors:

- A grid with fewer than two samples along an axis has no cells. Its mesh is
  empty and it needs no scratch storage.
- A field that never changes sign has an empty mesh. That includes `sdf.empty`,
  which is infinite everywhere.

The coordinates are `f32`, so detail is lost far from the origin even where the
grid is accepted. Build models near the origin and place them with a transform.
