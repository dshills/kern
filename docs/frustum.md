# View Frustum Culling (`std/frustum`)

`std/frustum` provides pure-Kern, allocation-free `f64` view frustum extraction
and conservative bounding-volume classification built directly on
[`std/linalg`](linalg.md), `std/geometry`, and `std/spatial`. It uses no
`unsafe` blocks and no hosted runtime entries, and runs identically in the
interpreter, native builds, freestanding targets, and WebAssembly (`wasm32`
and `wasm64`).

For groups of objects, [`std/cull`](cull.md) reuses these tests across a hierarchy of world-space bounds.

```kern
module demo
import "std/frustum"
import "std/geometry"
import "std/linalg"
import "std/math"
import "std/spatial"

func example() -> Result[(), frustum.Error] {
    eye := geometry.vec3(0.0f64, 2.0f64, 6.0f64)
    target := geometry.vec3(0.0f64, 0.0f64, 0.0f64)
    up := geometry.vec3(0.0f64, 1.0f64, 0.0f64)

    view_mat := linalg.Mat4.identity()
    match linalg.Mat4.look_at(eye, target, up) {
        Ok(v) => view_mat = v
        Err(e) => return Err(frustum.Error.Degenerate)
    }
    proj := linalg.Mat4.identity()
    match linalg.Mat4.perspective_zo(0.3333333333333333f64 * math.pi, 16.0f64 / 9.0f64, 0.5f64, 100.0f64) {
        Ok(p) => proj = p
        Err(e) => return Err(frustum.Error.Degenerate)
    }

    // Extract normalized inward-pointing planes in WebGPU depth convention [0, 1].
    f := frustum.Frustum.from_matrix_webgpu(proj.mul(view_mat))?

    // Classify a sphere and an axis-aligned box.
    s := frustum.Sphere.new(geometry.vec3(0.0f64, 0.0f64, 0.0f64), 1.0f64)?
    expect(f.classify_sphere(s).is_inside())

    box := spatial.Aabb {
        min: geometry.vec3(-1.0f64, -1.0f64, -1.0f64),
        max: geometry.vec3(1.0f64, 1.0f64, 1.0f64)
    }
    expect(f.intersects_aabb(box))

    behind := spatial.Aabb {
        min: geometry.vec3(-1.0f64, -1.0f64, 10.0f64),
        max: geometry.vec3(1.0f64, 1.0f64, 12.0f64)
    }
    expect(f.classify_aabb(behind).is_outside())
    return Ok(())
}
```

## Conventions

`std/frustum` shares all coordinate and matrix conventions with `std/linalg`,
`std/geometry`, and `std/spatial`:

- **Column-major clip matrices and column vectors.** `Frustum.from_matrix`
  accepts a column-major `linalg.Mat4` acting on column vectors
  (`c = M * (x, y, z, 1)^T`) where visible points have `c.w > 0`. The matrix
  may be a projection `P` (view-space frustum), `P * V` (world-space frustum),
  or `P * V * M` (object-space frustum).
- **Explicit WebGL and WebGPU depth conventions (`DepthRange`).**
  - `DepthRange.NegOneToOne` (`from_matrix_webgl`): NDC `x, y, z in [-1, 1]`
    (OpenGL, WebGL, Three.js — matches `linalg.Mat4.perspective_no` and
    `orthographic_no`). Gribb-Hartmann row combinations:
    - Left: `r3 + r0`, Right: `r3 - r0`
    - Bottom: `r3 + r1`, Top: `r3 - r1`
    - Near: `r3 + r2`, Far: `r3 - r2`
  - `DepthRange.ZeroToOne` (`from_matrix_webgpu`): NDC `x, y in [-1, 1]`,
    `z in [0, 1]` (WebGPU, Vulkan, Metal — matches `linalg.Mat4.perspective_zo`
    and `orthographic_zo`). Gribb-Hartmann row combinations:
    - Left: `r3 + r0`, Right: `r3 - r0`
    - Bottom: `r3 + r1`, Top: `r3 - r1`
    - Near: `r2`, Far: `r3 - r2`
  - Off-center, oblique, reversed-Z finite, and Y-flipped finite projections
    all work automatically because Gribb-Hartmann extracts the exact preimage
    of the clip-space inequalities for `c.w > 0`.
- **Inward-pointing unit planes.** Every `Plane` represents the closed
  half-space `{ p | dot(normal, p) + distance >= 0 }` with unit `normal`
  (`|normal| == 1`). `Plane.signed_distance(p)` is positive inside the
  half-space, zero on the boundary, and negative outside.
- **Plane and corner order.** `Frustum.planes` stores planes in
  `[left, right, bottom, top, near, far]` order (constants `plane_left` through
  `plane_far`). `Frustum.corners()` returns the 8 vertices in
  counter-clockwise order around the near face followed by counter-clockwise
  order around the far face (`corner_near_bottom_left` through
  `corner_far_top_left`).
- **Closed volumes and conservative classification.** Frustums, spheres
  (`radius >= 0`), and `spatial.Aabb` boxes (`min <= max`) are closed sets.
  - A volume touching a plane from outside is `Relation.Intersects`, never
    `Relation.Outside`.
  - A volume touching from inside (every point inside or on the boundary of
    all 6 planes) is `Relation.Inside`.
  - Six-plane classification of spheres and AABBs is **conservative**: it never
    returns `Relation.Outside` for any volume overlapping the frustum (zero
    false negatives). A volume outside the frustum near an edge or corner that
    no single frustum plane separates is conservatively classified as
    `Relation.Intersects`. Callers that want tighter culling for large AABBs
    can pre-check against `frustum.bounds()`.
- **Invalid operands never classify as visible.** Consistent with
  `std/spatial.Aabb`, every query checks `valid()` on both the plane/frustum
  and the volume. Invalid volumes (negative sphere radius, swapped AABB
  corners `min > max`, `NaN`, or `±Infinity`) and invalid manually-constructed
  planes/frustums (such as `zero[Frustum]()`) return `Relation.Outside` /
  `false` rather than falling through IEEE-754 `NaN` comparisons to `Inside`.

## Errors (`frustum.Error`)

| variant | meaning |
|---|---|
| `Degenerate` | Zero plane normal, zero/singular/collapsed/inverted (`w < 0`) clip matrix, opposite plane pair with identical normals or strictly empty slab, negative sphere radius, swapped AABB corners, non-unit manually-constructed plane/frustum, or singular transform / plane intersection. |
| `NonFinite` | Any `NaN` or `+/-Infinity` in an input or computed result (for example, when normalizing a plane whose offset overflows `f64`, or expanding a sphere/plane past `MaxFloat64`). |

## Public API Summary

### Constants and Enums

| declaration | description |
|---|---|
| `plane_left` .. `plane_far` | Indices `0usize..6usize` into `Frustum.planes`. |
| `corner_near_bottom_left` .. `corner_far_top_left` | Indices `0usize..8usize` into `Frustum.corners()`. |
| `Error` | `Degenerate`, `NonFinite`. |
| `DepthRange` | `NegOneToOne` (WebGL/OpenGL), `ZeroToOne` (WebGPU/Vulkan/Metal). |
| `Relation` | `Outside`, `Intersects`, `Inside` with `is_outside`, `is_intersecting`, `is_inside`, and `is_visible`. |

### `Sphere`

| declaration | description |
|---|---|
| `Sphere { center, radius }`, `sphere(center, radius)` | Closed 3D bounding sphere (`radius >= 0` is valid, including `0.0`). |
| `Sphere.new(center, radius)` | Checked constructor rejecting non-finite fields and negative radii. |
| `Sphere.from_aabb(box)` | Overflow-safe minimal bounding sphere enclosing all 8 corners of `box`. |
| `valid`, `contains(p)`, `to_aabb()` | Validity check, point containment, and tight enclosing `spatial.Aabb`. |

### `Plane`

| declaration | description |
|---|---|
| `Plane { normal, distance }` | Oriented closed half-space `dot(normal, p) + distance >= 0`. |
| `Plane.from_coefficients(a, b, c, d)`, `Plane.from_vec4(v)` | Overflow- and underflow-safe normalization of raw plane coefficients. |
| `Plane.from_point_normal(point, normal)` | Normalized plane through `point` with inward direction `normal`. |
| `is_finite`, `valid`, `to_vec4`, `flipped`, `offset(margin)`, `transform(t)` | Validation, conversion, negation, outward offset, and affine transform `(M^-1)^T`. |
| `signed_distance(p)` | Overflow-safe `dot(normal, p) + distance`. |
| `classify_point(p)`, `classify_sphere(s)`, `classify_aabb(box)` | Closed half-space classification (P-vertex / N-vertex for AABBs). |

### `Frustum`

| declaration | description |
|---|---|
| `Frustum { planes: [6]Plane }` | Six normalized inward-pointing half-spaces. |
| `Frustum.from_matrix(clip, depth)` | Gribb-Hartmann extraction for `DepthRange.NegOneToOne` or `DepthRange.ZeroToOne`. |
| `Frustum.from_matrix_webgl(clip)`, `Frustum.from_matrix_webgpu(clip)` | Convenience constructors for WebGL (`[-1, 1]`) and WebGPU (`[0, 1]`) depth. |
| `Frustum.from_planes(planes)` | Normalizes and validates 6 inward-pointing planes. |
| `valid`, `left`, `right`, `bottom`, `top`, `near`, `far`, `plane(i)` | Validation and plane accessors. |
| `expanded(margin)` | Shifts all 6 planes outward by `margin` world units. |
| `transform(t)` | Transforms the frustum by an invertible `geometry.Transform` (including reflections). |
| `corners()`, `bounds()` | Exact 8 corners via 3-plane linear solves (`linalg.Mat3.solve`) and enclosing `spatial.Aabb`. |
| `contains_point(p)`, `classify_point(p)` | Closed 6-plane point containment. |
| `classify_sphere(s)`, `intersects_sphere(s)` | Conservative 6-plane sphere classification and visibility test. |
| `classify_aabb(box)`, `intersects_aabb(box)` | Conservative 6-plane P-vertex / N-vertex AABB classification and visibility test. |

## Numerical Behavior and Limitations

- **Overflow- and underflow-safe scaling.** Plane normalization rescales by the
  largest normal component outside `[direct_minimum, finite]`, computing
  `(d / m) / s` so matrices scaled by `1e200` or `1e-200` normalize without
  spurious overflow or underflow. `Plane.signed_distance` falls back to exact
  power-of-two (`0.25`) rescaling when intermediate sums would overflow `f64`.
- **P-vertex / N-vertex AABB testing.** `classify_aabb` evaluates the plane
  equation directly at the extremal corners of `spatial.Aabb` instead of
  computing `0.5 * (min + max)` and `0.5 * (max - min)`, avoiding extent
  overflow on large boxes and midpoint cancellation on small far-away boxes.
- **Exact plane comparisons.** Like `std/spatial`, classification comparisons
  are exact with no hidden magic epsilon. Callers that want a world-space
  guard band around grazing geometry can call `frustum.expanded(margin)`.
- **Finite far plane.** `from_matrix` requires all 6 extracted planes to have
  non-zero normals. Infinite-far projection matrices (where the far plane row
  has zero normal `(0, 0, 0, d)`) are rejected with `Error.Degenerate`.
