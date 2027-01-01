# Discrete Gaussian curvature (`std/curvature`)

`std/curvature` measures discrete Gaussian curvature on an indexed triangle
mesh using vertex angle deficits and mixed Voronoi dual areas. It takes the
vertex and index types that [`std/scene`](../std/scene.kern) writes, works
entirely in caller-supplied slices, allocates nothing, contains no `unsafe`
code and runs in the interpreter, native programs, freestanding images and
WebAssembly.

```kern
module demo
import "std/curvature"
import "std/icosphere"
import "std/math"
import "std/refine"
import "std/scene"
import "std/str"

func at(x: f32, y: f32, z: f32) -> scene.Vertex { return scene.vertex(scene.xyz(x, y, z), scene.uniform(0.0f32)) }

func put(label: view[]u8, x: f64) {
    s := str.String.from(label)
    s.push_f64(x)
    print_str(s.as_view())
    println()
}

func main() -> i32 {
    // Analytic plane: a flat 2x2 grid (1 interior vertex, 8 boundary vertices).
    var plane_v: [9]scene.Vertex = zero()
    for row in 0usize..3usize {
        for col in 0usize..3usize {
            plane_v[3usize * row + col] = at(f32(col), f32(row), 0.0f32)
        }
    }
    plane_i := [
        0u32, 1u32, 4u32, 0u32, 4u32, 3u32,
        1u32, 2u32, 5u32, 1u32, 5u32, 4u32,
        3u32, 4u32, 7u32, 3u32, 7u32, 6u32,
        4u32, 5u32, 8u32, 4u32, 8u32, 7u32
    ]
    var plane_res: [9]curvature.Vertex = zero()
    var plane_work: [9]curvature.Sum = zero()
    var plane_sides: [24]curvature.Side = zero()
    match curvature.measure(plane_v, plane_i, plane_res, plane_work, plane_sides) {
        Ok(r) => {
            put("plane interior defect ", r.interior_defect)
            put("plane total defect / pi ", r.total_defect / math.pi)
        }
        Err(e) => return 1i32
    }

    // Analytic sphere: a level-2 icosphere of radius 2 (K = 1 / R^2 = 0.25).
    var sphere_v: [162]scene.Vertex = zero()
    var sphere_i: [960]u32 = zero()
    var coarse_v: [42]scene.Vertex = zero()
    var coarse_i: [240]u32 = zero()
    var refine_work: [240]refine.Side = zero()
    match icosphere.build(2u32, 2.0f32, sphere_v, sphere_i, coarse_v, coarse_i, refine_work) {
        Ok(sz) => { }
        Err(e) => return 2i32
    }
    var sphere_res: [162]curvature.Vertex = zero()
    var sphere_work: [162]curvature.Sum = zero()
    var sphere_sides: [960]curvature.Side = zero()
    match curvature.measure(sphere_v, sphere_i, sphere_res, sphere_work, sphere_sides) {
        Ok(r) => {
            put("sphere total defect / pi ", r.total_defect / math.pi)
            match sphere_res[0usize].gaussian {
                Some(k) => put("sphere vertex 0 K ", k)
                None => return 3i32
            }
        }
        Err(e) => return 4i32
    }
    return 0i32
}
```

```text
plane interior defect 0
plane total defect / pi 2
sphere total defect / pi 3.999999999999985
sphere vertex 0 K 0.2542582328198039
```

## Functions

| Function | Result | Scratch storage, for `n` vertices and `m` indices |
| --- | --- | --- |
| `measure(vertices, indices, results, work, sides)` | Writes one `Vertex` per vertex and returns a `Report`. Vertices with different indices stay separate. | `n` `Sum`s, `m` `Side`s |
| `measure_welded(vertices, indices, groups, results, work, sides)` | Same over vertex groups such as `mesh.weld` builds. Every vertex in a group gets that group's `Vertex`; `Report` counts each active group once. | `n` `Sum`s, `m` `Side`s |

`results` (and `groups` in `measure_welded`) must be exactly `n` long.
`work` and `sides` may be longer, and their old contents do not matter. The
time is O(m log m + n).

## Per-vertex results

Each `curvature.Vertex` in `results` has a `Kind`, three `f64` measurements
and an optional Gaussian curvature (`Option[f64]`).

| Field | Meaning |
| --- | --- |
| `kind` | `Interior`, `Boundary`, `Nonmanifold` or `Isolated`. |
| `angle_sum` | Sum of the corner angles of usable incident triangles, in radians (`0` for `Isolated`). |
| `defect` | `2*pi - angle_sum` for `Interior`, `pi - angle_sum` for `Boundary`, and `0` otherwise. |
| `area` | Mixed Voronoi dual area of usable incident triangles, in position units squared (`0` for `Isolated`). |
| `gaussian` | `Some(defect / area)` for `Interior` vertices (units `1 / length^2`), and `None` for `Boundary`, `Nonmanifold` and `Isolated`. |

Pointwise Gaussian curvature is a 2D surface density defined only at
`Interior` vertices. At a `Boundary` vertex, `defect` is the discrete
geodesic turning angle along the boundary curve (units of radians, entering
Gauss-Bonnet as a 1D integral rather than a 2D density), so `gaussian` is
`None`.

## Report and integrated defect

`measure` and `measure_welded` return a `curvature.Report`.

| Field | Meaning |
| --- | --- |
| `triangles` | Total triangles in `indices` (`len(indices) / 3`). |
| `skipped` | Degenerate or group-collapsed triangles skipped. |
| `interior`, `boundary`, `nonmanifold`, `isolated` | Counts of vertices (or active welded groups) in each `Kind`. |
| `boundary_edges` | Edges used by 1 usable triangle. |
| `nonmanifold_edges` | Edges used by 3 or more usable triangles. |
| `flipped` | Interior edges whose two triangles disagree in winding. |
| `area` | Total mixed Voronoi area of usable triangles. |
| `interior_defect` | Compensated sum of `defect` over `Interior` vertices (or groups), in radians. |
| `boundary_defect` | Compensated sum of `defect` over `Boundary` vertices (or groups), in radians. |
| `total_defect` | `interior_defect + boundary_defect`, in radians. |

On any 2-manifold mesh with Euler characteristic $\chi$ (with or without
boundary), the discrete Gauss-Bonnet theorem holds:

$$\sum_{i \in \text{int}} (2\pi - \sum_{t \ni i} \theta_{t,i}) + \sum_{i \in \partial} (\pi - \sum_{t \ni i} \theta_{t,i}) = 2\pi\chi$$

| Surface | $\chi$ | `interior_defect` | `boundary_defect` | `total_defect` |
| --- | --- | --- | --- | --- |
| Flat plane patch (disk) | 1 | 0 | $2\pi$ | $2\pi$ |
| Closed sphere (any triangulation) | 2 | $4\pi$ | 0 | $4\pi$ |
| Closed torus | 0 | 0 | 0 | 0 |
| Hemisphere (geodesic equator) | 1 | $\approx 2\pi$ | $\approx 0$ | $2\pi$ |
| Open cylinder or flat annulus | 0 | 0 | 0 | 0 |

This identity holds to floating-point precision regardless of how coarsely
or irregularly a surface is triangulated, as long as the mesh is a
2-manifold without skipped faces opening cracks.

## Dual area

Pointwise Gaussian curvature divides a vertex's angle defect by its dual
cell area (`defect / area`). `std/curvature` uses the mixed Voronoi area
(Meyer, Desbrun, Schröder & Barr, 2003):

- For an acute triangle, each corner receives the Voronoi region bounded by
  the perpendicular bisectors of its two incident edges:
  $\frac{1}{8}(|e_{ij}|^2 \cot \theta_k + |e_{ik}|^2 \cot \theta_j)$.
- For a right or obtuse triangle, the corner with the largest angle receives
  half the triangle's area and the other two corners each receive a quarter.

The two branches match continuously on right triangles, remain strictly
positive for every usable triangle, and sum across the three corners to the
triangle's exact area. Unlike barycentric area ($\frac{1}{3}$ per corner),
mixed Voronoi area converges pointwise to $1 / R^2$ on spheres even at
irregular-valence vertices such as the 12 valence-5 vertices of an
icosphere or the 6 valence-4 vertices of an octasphere.

## Boundaries, seams and welding

`measure` matches vertices by index only. A mesh that duplicates vertices
along a texture seam or sharp edge has open boundary edges along both sides
of the seam, splitting its angle sums. Weld equal positions first with
[`std/mesh`](mesh.md) and call `measure_welded`:

```kern
module demo
import "std/curvature"
import "std/mesh"
import "std/scene"

func welded(
    vertices: view[]scene.Vertex,
    indices: view[]u32,
    groups: edit[]u32,
    keys: edit[]mesh.Key,
    results: edit[]curvature.Vertex,
    work: edit[]curvature.Sum,
    sides: edit[]curvature.Side,
) -> Result[curvature.Report, mesh.Error] {
    mesh.weld(vertices, groups, keys)?
    return curvature.measure_welded(vertices, indices, groups, results, work, sides)
}
```

Every vertex in a group receives that group's `Vertex` in `results`, while
`Report` counts and sums each active group once so integrated defects and
total area are not double-counted along seams.

## Degenerate faces and non-manifold geometry

- **Degenerate faces.** Triangles whose height above their longest edge is
  at most $2^{-20}$ of that edge (the exact threshold of `mesh.triangle`),
  including repeated corners, are skipped as if absent from `indices` and
  counted in `Report.skipped`. In `measure_welded`, a triangle with two
  corners mapped to the same group is skipped in the same way.
- **Isolated vertices.** Vertices not referenced by any usable triangle
  (including unused vertices and vertices used only by skipped triangles)
  get `Kind.Isolated`, zero angle sum, defect and area, and `gaussian = None`.
- **Non-manifold vertices.** Any vertex incident to an edge with three or
  more usable triangles, or incident to a number of boundary edges other
  than 0 or 2 (for example, four boundary edges at a bowtie pinch), gets
  `Kind.Nonmanifold`, `defect = 0` and `gaussian = None`. Its `angle_sum`
  and `area` are still reported. When `Report.nonmanifold > 0`,
  `total_defect` omits those vertices and Gauss-Bonnet does not apply.

## Topology assumptions

- **Single connected fan.** Edge multiplicity detects non-manifold edges
  and pinched boundary vertices, and assumes each `Interior` or `Boundary`
  vertex has a single connected umbrella of triangles. Two closed shells
  pinched together at a single shared vertex (with every edge still shared
  by two triangles) are not detected by edge counts alone and will combine
  both shells' angle sums at that vertex.
- **Exact vertex sharing.** Edges match by vertex index (or group id in
  `measure_welded`). A T-junction, where a vertex lies partway along
  another triangle's edge, is treated as open boundary edges on all sides.
- **Orientation independence.** Angle deficits and Voronoi areas depend
  only on edge lengths and corner angles. Vertex normals are ignored and
  reversing triangle winding leaves curvature unchanged. `Report.flipped`
  still counts interior edges whose two triangles disagree in winding.
- **Cracks from skipped faces.** Skipping a collinear triangle that spans
  three distinct vertices removes it from edge counting, so adjacent edges
  beside it become boundary edges (matching `std/edges`).

## Accuracy

Keep positions local and put the world translation in `scene.Transform`.
For imported `f64` world positions, subtract one origin shared by the mesh
(such as its bounding box center) **before** narrowing to `f32`. Use those
local vertices for welding and curvature. Here a one-unit offset disappears
if the world positions are rounded first.

```kern
module demo
import "std/geometry"
import "std/mesh"
import "std/scene"

func main() -> i32 {
    origin := geometry.vec3(100000000.0f64, 0.0f64, 0.0f64)
    point := geometry.vec3(100000001.0f64, 0.0f64, 0.0f64)
    vertex := scene.vertex(mesh.narrow(point.subtract(origin)), scene.uniform(0.0f32))
    if vertex.position.x == 1.0f32 { print_str("local offset preserved\n") }
    if mesh.narrow(point).x == mesh.narrow(origin).x { print_str("world positions coincide\n") }
    return 0i32
}
```

```text
local offset preserved
world positions coincide
```

The [coordinate benchmark](../bench/curvature/coordinates/README.md) shows
that pointwise curvature can change sign even when `skipped` is zero and
`total_defect` looks correct. Sensitivity depends on mesh scale and sampling
density. Compare per-vertex `gaussian` values against a local mesh if you
must store world coordinates.

Both measurement functions widen `f32` positions to `f64` for arithmetic.
This cannot recover detail already lost to rounding.

- **Scale invariance.** Each triangle's edges are scaled by its longest
  side before computing cross products, angles (`atan2`) and cotangents, so
  no finite `f32` mesh overflows or underflows `f64`.
- **Compensated summation.** Per-vertex angle and area sums and whole-mesh
  area and defect totals use Knuth's `TwoSum`. Subtracting the main sum
  from $2\pi$ (or $\pi$) before the residual preserves precision when the
  angle sum is close to $2\pi$, such as on flat planes or fine spheres.

## Errors

All inputs are checked before anything is written. After an `Err`,
`results`, `work` and `sides` are unchanged. `measure` and `measure_welded`
return `mesh.Error` and never panic.

| `mesh.Error` | Cause |
| --- | --- |
| `Length` | `len(indices)` is not a multiple of 3, `len(results) != len(vertices)`, or (`measure_welded`) `len(groups) != len(vertices)`. |
| `Index` | An index or group id is not below `len(vertices)`. |
| `NonFinite` | A vertex position is infinite or NaN, even if no triangle uses it. Normals can be anything. |
| `Capacity` | `len(work) < len(vertices)`, `len(sides) < len(indices)`, or `len(vertices)` exceeds `u32`. |

`Normal` is never returned.
