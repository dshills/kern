# 3D Splines and Camera Paths (`std/spline`)

`std/spline` provides pure-Kern, allocation-free 3D cubic Bezier and
centripetal Catmull-Rom curves, tangent evaluation, Gauss-Legendre arc-length
integration, caller-owned arc-length lookup tables, constant-speed sampling,
and right-handed camera framing helpers.

It reuses `std/geometry.Vec3` and `std/geometry.Transform` directly, delegates
clamped scalar cubic Bezier evaluation to `std/animation` rather than
duplicating scalar easing or interpolation, uses no `unsafe` blocks and no
hosted runtime entries, and runs identically in the interpreter, native builds,
freestanding targets, and WebAssembly (`wasm32` and `wasm64`).

```kern
module demo
import "std/geometry"
import "std/spline"

func camera_flythrough() -> Result[(), spline.Error] {
    waypoints := [
        geometry.vec3(0.0f64, 1.0f64, 6.0f64),
        geometry.vec3(4.0f64, 2.5f64, 3.0f64),
        geometry.vec3(2.0f64, 3.0f64, -4.0f64),
        geometry.vec3(-3.0f64, 1.5f64, -2.0f64)
    ]

    // Caller-owned arc-length table for 4 closed segments at 16 steps/segment:
    // arc_table_len(4, 16) == 65.
    var table_buf: [65]f64 = zero()
    table := spline.build_catmull_rom_arc_table_into(
        waypoints, true, 16usize, table_buf
    )?

    // Sample 8 constant-speed camera poses around the loop without duplicating
    // the seam point (include_end = false).
    var samples: [8]spline.PathSample = zero()
    written := spline.catmull_rom_path_sample_uniform_into(
        waypoints, true, table, table_buf, false, samples
    )?
    expect(written == 8usize)

    // Propagate a twist-free camera up vector around the loop.
    var up: geometry.Vec3 = geometry.vec3(0.0f64, 1.0f64, 0.0f64)
    var prev_tan: geometry.Vec3 = zero()
    var has_prev: bool = false
    for i in 0usize..written {
        match samples[i].tangent {
            Some(tan) => {
                if has_prev {
                    up = spline.parallel_transport(prev_tan, tan, up)?
                }
                pose := spline.camera_frame(samples[i].position, tan, up)?
                expect(pose.origin.subtract(samples[i].position).length() < 0.000000000001f64)
                prev_tan = tan
                has_prev = true
            }
            None => {}
        }
    }
    return Ok(())
}
```

## Conventions and Reuse

- **Shared `std/geometry` types.** Every 3D point, derivative, and unit tangent
  is `geometry.Vec3`, and `camera_frame` returns a right-handed
  camera-to-world `geometry.Transform` (`origin = position`, local `-Z` along
  `forward`, local `+Y` orthogonalized `up`, local `+X` right, matching
  `std/geometry`, `std/linalg.Mat4.look_at`, and `std/scene`).
- **No duplication of `std/animation`.** Scalar easing curves, scalar `lerp`,
  scalar `cubic_bezier`, and uniform scalar `catmull_rom` remain in
  `std/animation`. `CubicBezier.position` calls `animation.cubic_bezier` per
  axis and clamps parameters with `animation.clamp_unit`.
- **Centripetal Catmull-Rom ($\alpha = 0.5$).** Each `CatmullRom { p0, p1, p2, p3 }`
  segment interpolates from `p1` (`t = 0`) to `p2` (`t = 1`) with knot spacing
  $dt_k = \sqrt{\|P_{k+1} - P_k\|}$, preventing loops and cusps on unevenly
  spaced waypoints. Every segment converts algebraically to an identical
  `CubicBezier` via the endpoint-tangent identity:

  ```text
  M1 = (dt0 / (dt0 + dt1)) * d12 * (u01 + u12)
  M2 = (dt2 / (dt1 + dt2)) * d12 * (u12 + u23)
  B0 = p1,   B1 = p1 + M1 / 3,   B2 = p2 - M2 / 3,   B3 = p2
  ```

  where $d_{12} = \|P_2 - P_1\|$ and $\hat{u}_{ij}$ are unit chord directions.
- **Open vs. closed Catmull-Rom paths.**
  - Open paths (`closed = false`) have `n - 1` segments for `n >= 2` waypoints
    and synthesize reflected natural phantom endpoints
    (`2 * W[0] - W[1]` and `2 * W[n - 1] - W[n - 2]`), so evenly spaced collinear waypoints
    reproduce exact constant-speed straight lines.
  - Closed paths (`closed = true`) have `n` segments for `n >= 2` waypoints
    with cyclic wrapping across `W[n - 1] -> W[0]`, maintaining unit
    tangent continuity at regular joins, including the loop seam.
- **Caller-owned memory everywhere.** Multi-segment conversions, arc-length
  tables, and uniform sampling write into caller-supplied slices
  (`edit[]CubicBezier`, `edit[]f64`, `edit[]PathSample`). No function allocates
  heap memory.

## Degenerate Segments and Numerical Behavior

`std/spline` is designed so degenerate camera keyframes and extreme scales do
not divide by zero, produce `NaN`, or stall arc-length queries:

- **Collapsed segments (`p0 == p1 == p2 == p3` or Catmull-Rom `p1 == p2`).**
  Position evaluates to the exact point, derivative is `(0, 0, 0)`, unit
  tangent is `None`, and arc length is `0.0`.
- **Coincident outer Catmull-Rom controls (`p0 == p1` or `p2 == p3`).**
  The tangent formula smoothly takes $M_1 = \vec{0}$ or
  $M_2 = \vec{0}$ as $dt_0 \to 0$ or $dt_2 \to 0$ without `0 / 0` or
  discontinuous jumps.
- **Coincident Bezier handles (`p0 == p1`, `p2 == p3`, or three coincident
  points) and stationary inflections.** `CubicBezier.tangent(t)` uses
  L'Hôpital limiting derivatives (`B''` and `B'''`) with the correct forward
  sign at degenerate endpoints, and returns the unit direction of `B'''` at
  interior stationary inflections (`B' == 0, B'' == 0, B''' != 0`). It returns
  `None` only when no unique forward tangent exists (collapsed curve, interior
  cusp with `B' == 0, B'' != 0`, or non-finite input).
- **Zero-length segments inside multi-segment paths.** `ArcTable` lookups use
  `O(log M)` binary search (`upper_bound(0.0)` at `distance == 0.0`,
  `lower_bound(s)` for `s > 0.0`) to skip leading, interior, and trailing
  zero-length segments whenever `total_length > 0.0`. On a wholly collapsed
  path (`total_length == 0.0`), lookups and samplers return the constant point
  with `tangent: None` and `distance: 0.0`.
- **Arc-length integration and numerical inversion.** Segment lengths integrate
  $\|B'(u)\|$ using composite 8-point Gauss-Legendre quadrature with Neumaier
  compensated summation across table cells. `*_param_at_distance` and
  `*_sample_at_distance` bracket the cell in `O(log M)` and refine `t` via
  safeguarded Newton-Raphson with bisection fallback (up to 32 iterations).
  Accuracy depends on the quadrature resolution, especially near cusps.
- **Preconverting Catmull-Rom paths to Beziers.** For hot frame loops, convert
  waypoints once with `catmull_rom_to_beziers_into`, build the arc table with
  `build_bezier_arc_table_into`, and sample via `bezier_path_sample_at_distance`:

```kern
module cached_path
import "std/geometry"
import "std/spline"

func preconvert_example() -> Result[spline.PathSample, spline.Error] {
    pts := [
        geometry.vec3(0.0f64, 0.0f64, 0.0f64),
        geometry.vec3(3.0f64, 2.0f64, 0.0f64),
        geometry.vec3(6.0f64, 0.0f64, 2.0f64)
    ]
    var segs: [2]spline.CubicBezier = zero()
    n := spline.catmull_rom_to_beziers_into(pts, false, segs)?
    var table_buf: [33]f64 = zero()
    table := spline.build_bezier_arc_table_into(segs[0usize:n], 16usize, table_buf)?
    d := spline.wrap_distance(table.total_length * 1.25f64, table.total_length)
    return spline.bezier_path_sample_at_distance(segs[0usize:n], table, table_buf, d)
}
```

## Errors (`spline.Error`)

| variant | meaning |
|---|---|
| `TooFewPoints` | Fewer than 2 Catmull-Rom waypoints, empty `segments` slice, or invalid packed Bezier chain length (`len < 4` or `(len - 1) % 3 != 0`). |
| `InvalidSubdivisions` | `steps_per_segment == 0` or `segment_count * steps_per_segment + 1` overflows `usize`. |
| `BufferTooSmall` | Caller-owned output buffer (`table_buf` or `dst`) is shorter than required. |
| `TableMismatch` | `ArcTable` metadata does not match the path's segment count, `table_buf` is too short, endpoints do not match `0.0` / `total_length`, or table entries are non-finite or non-monotonic. |
| `IndexOutOfBounds` | Segment index `>= segment_count`. |
| `NonFinite` | Any `NaN` or `+/-Infinity` in control points, parameters, distances, or intermediate results. |
| `Degenerate` | Zero or collinear direction/up vector in `camera_frame` or `parallel_transport`. |

## Public API Summary

### Core types and helpers

| declaration | description |
|---|---|
| `CubicBezier`, `cubic_bezier(p0, p1, p2, p3)` | 3D cubic Bezier segment with `is_finite`, `is_degenerate`, `position`, `derivative`, `second_derivative`, `speed`, `tangent`, `sample`, `reversed`, `split`, `arc_length_interval`, `arc_length`, `param_at_distance`. |
| `SplitBezier` | `{ left, right }` pair returned by `CubicBezier.split`. |
| `CatmullRom`, `catmull_rom(p0, p1, p2, p3)` | 3D centripetal Catmull-Rom segment ($\alpha = 0.5$) with `is_finite`, `is_degenerate`, `to_cubic_bezier`, `position`, `derivative`, `second_derivative`, `speed`, `tangent`, `sample`, `reversed`, `arc_length_interval`, `arc_length`, `param_at_distance`. |
| `CurveSample`, `PathParam`, `PathSample` | Evaluation and arc-length sampling result records. |
| `ArcTable`, `arc_table_len(segs, steps)` | Caller-owned arc-length table descriptor with `entry_count`, `validate`, `distance_at_approx`, `lookup_distance`, `lookup_fraction`. |
| `wrap_distance(distance, total_length)`, `wrap_fraction(u)` | Periodic wrapping into `[0.0, total_length)` and `[0.0, 1.0)` for looping camera paths. |

### Piecewise Bezier paths (caller-owned memory)

| declaration | description |
|---|---|
| `bezier_chain_segment_count(point_count)` | Segment count `(n - 1) / 3` for shared-anchor control chains (`n = 3k + 1 >= 4`). |
| `bezier_chain_to_segments_into(points, dst)` | Unpacks a shared-anchor control chain into caller-owned `dst`. |
| `bezier_path_eval(segments, u)` | Evaluates position, derivative, and tangent at global parameter `u in [0, 1]`. |
| `build_bezier_arc_table_into(segments, steps, table_buf)` | Builds a cumulative arc-length table into caller-owned `table_buf`. |
| `bezier_path_distance_at(segments, table, table_buf, seg, t)` | Estimated cumulative arc length at `(seg, t)`. |
| `bezier_path_param_at_distance(segments, table, table_buf, d)` | Refined inverse arc-length lookup (`d -> PathParam`). |
| `bezier_path_sample_at_distance(segments, table, table_buf, d)` | Constant-speed sample at arc-length `d`. |
| `bezier_path_sample_at_fraction(segments, table, table_buf, f)` | Constant-speed sample at normalized distance `f in [0, 1]`. |
| `bezier_path_sample_uniform_into(segments, table, table_buf, include_end, dst)` | Fills `dst` with constant-speed samples spaced uniformly by arc length. |

### Centripetal Catmull-Rom paths (caller-owned memory)

| declaration | description |
|---|---|
| `catmull_rom_segment_count(point_count, closed)` | Segment count (`n` if closed, `n - 1` if open, `0` if `n < 2`). |
| `catmull_rom_segment(points, closed, index)` | Extracts segment `index` with cyclic wrapping or reflected natural endpoints. |
| `catmull_rom_to_beziers_into(points, closed, dst)` | Converts every Catmull-Rom segment into its exact `CubicBezier` in `dst`. |
| `catmull_rom_path_eval(points, closed, u)` | Evaluates position, derivative, and tangent at global `u in [0, 1]`. |
| `build_catmull_rom_arc_table_into(points, closed, steps, table_buf)` | Builds a cumulative arc-length table directly from waypoints into `table_buf`. |
| `catmull_rom_path_distance_at(points, closed, table, table_buf, seg, t)` | Estimated cumulative arc length at `(seg, t)`. |
| `catmull_rom_path_param_at_distance(points, closed, table, table_buf, d)` | Refined inverse arc-length lookup (`d -> PathParam`). |
| `catmull_rom_path_sample_at_distance(points, closed, table, table_buf, d)` | Constant-speed sample at arc-length `d`. |
| `catmull_rom_path_sample_at_fraction(points, closed, table, table_buf, f)` | Constant-speed sample at normalized distance `f in [0, 1]`. |
| `catmull_rom_path_sample_uniform_into(points, closed, table, table_buf, include_end, dst)` | Fills `dst` with constant-speed samples spaced uniformly by arc length. |

### Camera framing

| declaration | description |
|---|---|
| `camera_frame(position, forward, up)` | Builds a right-handed camera-to-world `geometry.Transform` looking along `forward` (`-Z`). |
| `parallel_transport(prev_tangent, next_tangent, prev_up)` | Rotation-minimizing (Bishop) up-vector transport along curved 3D paths without twist or vertical gimbal lock. |
