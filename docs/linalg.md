# Linear Algebra (`std/linalg`)

`std/linalg` provides pure-Kern, allocation-free `f64` matrices (`Mat2`, `Mat3`,
`Mat4`), companion vectors (`Vec2`, `Vec4`), quaternions (`Quat`), affine and
projective transform helpers, and partial-pivoted linear solvers. It reuses
`std/geometry.Vec3` and `std/geometry.Transform` directly, uses no `unsafe`
blocks and no hosted runtime entries, and runs identically in the interpreter,
native builds, freestanding targets, and WebAssembly (`wasm32` and `wasm64`).

```kern
module demo
import "std/geometry"
import "std/linalg"
import "std/math"

func example() -> Result[(), linalg.Error] {
    axis := geometry.vec3(0.0f64, 0.0f64, 1.0f64)
    q := linalg.Quat.from_axis_angle(axis, 0.5f64 * math.pi)?
    t := linalg.transform_from_trs(linalg.Trs {
        translation: geometry.vec3(10.0f64, 0.0f64, 0.0f64),
        rotation: q,
        scale: geometry.vec3(2.0f64, 3.0f64, 1.0f64)
    })?

    p := geometry.vec3(1.0f64, 2.0f64, 3.0f64)
    moved := t.point(p)
    inv := linalg.transform_inverse(t)?
    restored := inv.point(moved)
    expect(restored.subtract(p).length() < 0.000000000001f64)

    // Solve A * x = b (3x3 partial-pivoted LU)
    a := linalg.Mat3.from_rows(
        geometry.vec3(2.0f64, 1.0f64, -1.0f64),
        geometry.vec3(-3.0f64, -1.0f64, 2.0f64),
        geometry.vec3(-2.0f64, 1.0f64, 2.0f64)
    )
    b := geometry.vec3(8.0f64, -11.0f64, -3.0f64)
    x := a.solve(b)?
    expect(a.mul_vec(x).subtract(b).length() < 0.000000000001f64)
    return Ok(())
}
```

## Layout and Order Conventions

Every type and function in `std/linalg` shares the conventions of `std/geometry`
and `std/scene`:

- **Shared `std/geometry` types.** 3D vectors are `geometry.Vec3` and 3D affine
  transforms are `geometry.Transform`. `std/linalg` adds `Vec2` and `Vec4`
  (`point4(p)` embeds `w = 1`, `direction4(d)` embeds `w = 0`) without
  duplicating `Vec3` or `Transform`.
- **Right-handed 3D coordinates.** `x cross y == z`. Positive rotation angles
  follow the right-hand rule (counter-clockwise when looking from the positive
  axis toward the origin). All angles are in radians; `radians` and `degrees`
  convert between degrees and radians.
- **Column vectors and right-to-left composition.** Matrices act on the left of
  column vectors (`v' = M * v`), so `A.mul(B).mul_vec(v) == A.mul_vec(B.mul_vec(v))`,
  matching `geometry.Transform.compose`. Likewise, quaternion multiplication
  applies the right-hand factor first:
  `q_outer.mul(q_inner).rotate(v) == q_outer.rotate(q_inner.rotate(v))`.
- **Column-major storage everywhere.** `Mat2` (`[4]f64`), `Mat3` (`[9]f64`),
  `Mat4` (`[16]f64`), and flat dense `n x n` slices store entry `(row, col)` at
  flat index `col * n + row` (matching `std/scene.Matrix`, WebGPU, and OpenGL):

  ```text
  Mat2:              Mat3:                    Mat4:
  | m[0]  m[2] |     | m[0]  m[3]  m[6] |     | m[0]  m[4]  m[8]   m[12] |
  | m[1]  m[3] |     | m[1]  m[4]  m[7] |     | m[1]  m[5]  m[9]   m[13] |
                     | m[2]  m[5]  m[8] |     | m[2]  m[6]  m[10]  m[14] |
                                              | m[3]  m[7]  m[11]  m[15] |
  ```

  Use `from_cols(...)` when constructing from basis columns and `from_rows(...)`
  when writing matrices row by row. For dense `n x n` slices, `dense_index(n, row, col)`
  returns `Some(col * n + row)` when in bounds.
- **Quaternion field order and double cover.** `Quat { x, y, z, w }` places the
  vector part `(x, y, z)` first and scalar part `w` last (matching
  `std/scene.Quaternion`). A unit quaternion encodes a rotation of angle `theta`
  about unit axis `u` as `(u * sin(theta/2), cos(theta/2))`. `q` and `-q`
  represent the same rotation; `slerp`, `nlerp`, and `angle_between` always take
  the shortest arc, and `Quat.from_mat3` and `Quat.from_rotation_arc` return a
  canonical sign (`w > 0`, or first non-zero component positive when `w == 0`).
- **Euler angle order.** `Quat.from_euler_zyx(yaw_z, pitch_y, roll_x)` computes
  `Rz(yaw_z) * Ry(pitch_y) * Rx(roll_x)` (extrinsic XYZ, intrinsic ZYX: roll
  about X first, then pitch about Y, then yaw about Z).
- **TRS composition order.** `Mat4.from_trs(t, r, s)` and
  `transform_from_trs(trs)` compose `T * R * S`: scale first, then rotate, then
  translate (matching `std/scene.matrix`).
- **Camera and projection conventions.** `Mat4.look_at(eye, target, up)` builds
  a right-handed view matrix with the camera at the origin looking down `-Z` and
  `+Y` up. Projection constructors state their NDC depth convention explicitly:
  - `perspective_zo` / `orthographic_zo`: maps view `z in [-near, -far]` to
    NDC `z in [0, 1]` (WebGPU, Vulkan, Metal).
  - `perspective_no` / `orthographic_no`: maps view `z in [-near, -far]` to
    NDC `z in [-1, 1]` (OpenGL, WebGL, Three.js).

## Errors (`linalg.Error`)

Fallible operations check for singular, degenerate, non-finite, and mismatched
inputs and return `Err(Error)` instead of dividing by zero or trapping:

| variant | meaning |
|---|---|
| `Singular` | Matrix is zero, singular, or numerically rank-deficient (pivot `<= max_entry * singular_rel_tol`, where `singular_rel_tol = 1e-14`), or a transform axis has zero length during `transform_decompose`. |
| `Degenerate` | Zero-length axis/vector/quaternion, collinear `look_at` inputs (`eye == target` or `up` parallel to view direction), invalid projection bounds (`fov_y` outside `(0, pi)`, `aspect <= 0`, `near <= 0`, `far <= near`, zero orthographic span, or underflowed projection scale), non-orthonormal or reflected (`det < 0`) matrix in `Quat.from_mat3`, sheared transform in `transform_decompose`, non-affine `Mat4` in `to_transform`, invalid `parity` (`!= ±1`) in `lu_det`, or `w == 0` in `perspective_divide`. |
| `NonFinite` | Any `NaN` or `+/-Infinity` in an input or computed result (for example, when inverting a matrix near subnormal scale, computing `lu_det`, or evaluating extreme projection spans or `slerp` extrapolations overflows `f64`). |
| `DimensionMismatch` | Slice length does not match `n`, `rows`, `cols`, or `n * n`; `n == 0`; `rows * cols` overflows `usize`; or a pivot index in `lu_solve_into` is `>= n`. |
| `UnsupportedSize` | `solve_small` called with `n == 0` or `n > max_small_dim` (`8`). |

Out-of-bounds matrix accessors (`get`, `col`, `row`, `dense_index`) and vector
or quaternion `.normalized()` return `Option` (`None` on invalid index or
zero/non-finite vector), matching `std/geometry.Vec3.normalized()`.

## Public API Summary

### Vectors and scalar helpers

| declaration | description |
|---|---|
| `Vec2`, `vec2(x, y)` | 2D `f64` vector with `add`, `subtract`, `scale`, `negate`, `dot`, `perp_dot`, `length_sq`, `length`, `normalized`, `lerp`, `is_finite`. |
| `Vec4`, `vec4(x, y, z, w)`, `point4(p)`, `direction4(d)` | 4D homogeneous `f64` vector with `add`, `subtract`, `scale`, `negate`, `dot`, `length_sq`, `length`, `normalized`, `lerp`, `xyz`, `perspective_divide`, `is_finite`. |
| `vec3_is_finite`, `vec3_negate`, `vec3_lerp` | Companion helpers for `geometry.Vec3`. |
| `radians(deg)`, `degrees(rad)` | Degree/radian conversions. |
| `SinCos`, `sin_cos(x)`, `atan_f64(z)`, `atan2_f64(y, x)`, `acos_clamped(x)` | Pure-Kern `f64` trigonometric helpers with IEEE-754 special values for infinities and NaNs. |

### Matrices (`Mat2`, `Mat3`, `Mat4`)

| declaration | description |
|---|---|
| `Mat2` | `zero`, `identity`, `diagonal`, `from_cols`, `from_rows`, `rotation(angle)`, `get`, `col`, `row`, `is_finite`, `add`, `subtract`, `scale`, `transpose`, `mul`, `mul_vec`, `trace`, `det`, `frobenius_norm`, `solve`, `inverse`. |
| `Mat3` | `zero`, `identity`, `diagonal`, `from_cols`, `from_rows`, `from_transform`, `from_quat`, `rotation_x/y/z`, `from_axis_angle`, `get`, `col`, `row`, `is_finite`, `add`, `subtract`, `scale`, `transpose`, `mul`, `mul_vec`, `trace`, `det`, `frobenius_norm`, `solve`, `inverse`, `normal_matrix`. |
| `Mat4` | `zero`, `identity`, `diagonal`, `from_cols`, `from_rows`, `from_mat3`, `from_transform`, `from_quat`, `translation`, `scaling`, `rotation_x/y/z`, `from_axis_angle`, `from_trs`, `look_at`, `perspective_zo/no`, `orthographic_zo/no`, `get`, `col`, `row`, `upper_left`, `is_finite`, `add`, `subtract`, `scale`, `transpose`, `mul`, `mul_vec`, `transform_point`, `project_point`, `transform_direction`, `to_transform`, `trace`, `det`, `frobenius_norm`, `solve`, `inverse`. |

### Quaternions (`Quat`, `AxisAngle`)

| declaration | description |
|---|---|
| `Quat`, `quat(x, y, z, w)` | `identity`, `from_axis_angle`, `from_euler_zyx`, `from_mat3`, `from_rotation_arc`, `is_finite`, `dot`, `length_sq`, `length`, `normalized`, `conjugate`, `negate`, `inverse`, `mul`, `rotate`, `rotate_checked`, `to_mat3`, `to_mat4`, `to_axis_angle`, `angle_between`, `nlerp`, `slerp`. |

Note: `q.rotate(v)` assumes `q` is already a unit quaternion for minimal
overhead. Use `q.rotate_checked(v)` when `q` may be unnormalized, zero, or
non-finite.

### `geometry.Transform` Interop (`Trs`)

| declaration | description |
|---|---|
| `transform_from_mat3`, `transform_from_quat`, `transform_from_axis_angle`, `transform_from_trs` | Construct `geometry.Transform` from matrices, quaternions, axis-angle, or `Trs`. |
| `transform_to_mat3`, `transform_to_mat4`, `transform_from_mat4` | Convert between `geometry.Transform`, `Mat3`, and affine `Mat4`. |
| `transform_det`, `transform_inverse` | Determinant and partial-pivoted affine inverse (`L^-1`, `-L^-1 * origin`). |
| `transform_normal_matrix`, `transform_normal` | Inverse-transpose `(L^-1)^T` and normalized surface-normal transform. |
| `transform_decompose` | Decompose orthogonal-axis `T * R * S` (including reflections, absorbing negative handedness into `scale.x`) into `Trs`; rejects singular or sheared transforms. |

### Pivoted Dense Linear Solver (Allocation-Free)

| declaration | description |
|---|---|
| `dense_index(n, row, col)` | Checked column-major index `col * n + row`. |
| `dense_matvec_into(a, x, dst, rows, cols)` | Checked column-major matrix-vector product `dst = A * x`. |
| `dense_residual_inf(a, x, b, n)` | Computes `||A * x - b||_inf` without allocating. |
| `lu_factor_in_place(a, pivots, n)` | In-place `P * A = L * U` with partial pivoting; returns permutation parity (`+1` or `-1`). |
| `lu_solve_into(lu, pivots, b, x, n)` | Solves `A * x = b` from a pre-factored `(lu, pivots)` for one or many right-hand sides. |
| `lu_det(lu, parity, n)` | Determinant from an existing LU factorization. |
| `solve_linear_into(a, b, x, work_lu, work_pivots, n)` | Non-destructive `A * x = b` solve using caller-owned scratch buffers (any `n >= 1`). |
| `invert_dense_into(a, inv, work_lu, work_pivots, work_rhs, n)` | Non-destructive `n x n` inverse using caller-owned scratch buffers. |
| `solve_small(a, b, x, n)` | Stack-allocated convenience solver for `1 <= n <= 8` (`max_small_dim`) requiring no scratch buffers. |

## Numerical Behavior and Limitations

- **Partial pivoting across extreme scales.** `Mat2`, `Mat3`, `Mat4`,
  `transform_inverse`, and all dense solvers use the same partial-pivoted LU
  elimination with relative pivot threshold `max_entry * 1e-14`. This avoids
  spurious determinant overflow/underflow on uniformly scaled matrices such as
  `1e200 * I` or `1e-200 * I` while rejecting exact and floating-point-singular
  systems. Very ill-conditioned systems (`cond > 1e14`) are rejected as
  `Singular`; moderately ill-conditioned systems (such as Hilbert 8×8) solve
  with residual bounded by IEEE-754 conditioning.
- **No row equilibration or iterative refinement.** Standard partial pivoting
  (equivalent to LAPACK `DGETRF`) is used rather than complete pivoting or
  scaled/equilibrated pivoting. Callers with wildly differently scaled equations
  should equilibrate rows before solving.
- **Direct `det()` vs LU.** `Mat2.det`, `Mat3.det`, and `Mat4.det` evaluate
  closed-form determinants directly so exact small integer entries stay exact;
  extreme matrix scales may overflow or underflow `det()` per IEEE-754 even when
  `inverse()` and `solve()` succeed.
- **Pure-Kern trigonometry range.** `sin_cos` uses three-part Cody-Waite
  reduction modulo `pi/2` for `|x| <= 1e7` radians and 192-bit Payne-Hanek
  reduction for larger finite angles. Tests compare sampled values through
  the largest finite `f64` with independent implementations. There is no
  guaranteed ULP bound. Non-finite inputs return `(NaN, NaN)`.
- **Allocation-free scope.** All operations work on stack values or caller-owned
  slices with zero heap allocation. No `Vec`-allocating dynamic matrix type,
  QR/SVD/Cholesky/eigensolver, or `f32` matrix variant is included in this
  module.
