package tests

import "testing"

// Combined Wasm regression covering the allocation-free scalar and value
// modules std/animation, std/math, std/geometry, std/noise, std/spatial and
// std/uuid. Node passes extreme floats, noise coordinates and UUID words
// across the Wasm boundary to exercise runtime instructions in release builds.
const wasmStdScalarsLibrary = `module lib
import "std/animation"
import "std/geometry"
import "std/math"
import "std/noise"
import "std/spatial"
import "std/str"
import "std/uuid"

func neg_zero(x: f64) -> bool { return x == 0.0f64 && 1.0f64 / x < 0.0f64 }
func pos_zero(x: f64) -> bool { return x == 0.0f64 && 1.0f64 / x > 0.0f64 }
func neg_zero_f32(x: f32) -> bool { return x == 0.0f32 && 1.0f32 / x < 0.0f32 }
func pos_zero_f32(x: f32) -> bool { return x == 0.0f32 && 1.0f32 / x > 0.0f32 }

func near(a: f64, b: f64, tol: f64) -> bool {
    d := a - b
    return d <= tol && -d <= tol
}

func near3(a: geometry.Vec3, b: geometry.Vec3, tol: f64) -> bool {
    return near(a.x, b.x, tol) && near(a.y, b.y, tol) && near(a.z, b.z, tol)
}

func unit_near(a: geometry.Vec3, want: geometry.Vec3) -> bool {
    match a.normalized() {
        Some(u) => return near3(u, want, 0.000000000001f64)
        None => return false
    }
}

func hit_eq(b: spatial.Aabb, r: spatial.Ray, lim: spatial.Interval, start: f64, end: f64) -> bool {
    match b.intersect(r, lim) {
        Some(hit) => return hit.start == start && hit.end == end
        None => return false
    }
}

func is_miss(b: spatial.Aabb, r: spatial.Ray, lim: spatial.Interval) -> bool {
    match b.intersect(r, lim) {
        Some(hit) => return false
        None => return true
    }
}

extern "C" func math_min(a: f64, b: f64) -> f64 { return math.min(a, b) }
extern "C" func math_abs_f32(x: f32) -> f32 { return math.abs_f32(x) }
extern "C" func math_min_f32(a: f32, b: f32) -> f32 { return math.min_f32(a, b) }
extern "C" func math_max_f32(a: f32, b: f32) -> f32 { return math.max_f32(a, b) }
extern "C" func math_clamp_f32(x: f32, lo: f32, hi: f32) -> f32 { return math.clamp_f32(x, lo, hi) }

extern "C" func animation_check(t: f64, big: f64, zero: f64) -> u32 {
    // Sample at 1/4 so in, out and in-out curves have distinct exact values.
    if !pos_zero(animation.clamp_unit(zero)) || animation.linear(big) != 1.0f64 { return 1u32 }
    if animation.ease_in_quad(t) != 0.0625f64 || animation.ease_out_quad(t) != 0.4375f64 || animation.ease_in_out_quad(t) != 0.125f64 { return 2u32 }
    if animation.ease_in_cubic(t) != 0.015625f64 || animation.ease_out_cubic(t) != 0.578125f64 || animation.ease_in_out_cubic(t) != 0.0625f64 { return 3u32 }
    if animation.smoothstep(t) != 0.15625f64 || animation.smootherstep(t) != 0.103515625f64 { return 4u32 }
    if animation.smoothstep_range(1.0f64, 0.0f64, t) != 0.84375f64 || animation.smootherstep_range(1.0f64, 0.0f64, t) != 0.896484375f64 { return 5u32 }

    // The span overflows, but these interpolated values are representable.
    if animation.normalize(zero, big, -big) != 0.5f64 { return 6u32 }
    if animation.lerp(-big, big, 2.0f64 * t) != 0.0f64 || animation.lerp_clamped(-big, big, -t) != -big { return 7u32 }
    if animation.cubic_bezier(-big, -big, big, big, 2.0f64 * t) != 0.0f64 { return 8u32 }
    if !near(animation.catmull_rom(-big, big, -big, big, t) / big, 0.6875f64, 0.000000000000001f64) { return 9u32 }
    return 0u32
}

extern "C" func math_check(biggest: f64, smallest: f64, inf: f64, nan: f64) -> u32 {
    if !(math.pi > 3.14f64 && math.pi < 3.15f64 && math.e > 2.71f64 && math.e < 2.72f64) { return 1u32 }
    if !math.is_nan(nan) || math.is_finite(nan) || math.is_inf(nan) { return 2u32 }
    if !math.is_inf(inf) || !math.is_inf(-inf) || math.is_finite(inf) || !math.is_finite(biggest) || !math.is_finite(-smallest) { return 3u32 }
    if !pos_zero(math.abs(-0.0f64)) || math.abs(-inf) != inf || !math.is_nan(math.abs(nan)) { return 4u32 }
    if !neg_zero(math.min(0.0f64, -0.0f64)) || !neg_zero(math.min(-0.0f64, 0.0f64)) { return 5u32 }
    if !pos_zero(math.max(0.0f64, -0.0f64)) || !pos_zero(math.max(-0.0f64, 0.0f64)) { return 6u32 }
    if !math.is_nan(math.min(nan, 1.0f64)) || !math.is_nan(math.max(1.0f64, nan)) { return 7u32 }
    if !pos_zero(math.clamp(-0.0f64, 0.0f64, 1.0f64)) || !neg_zero(math.clamp(0.0f64, -1.0f64, -0.0f64)) { return 8u32 }
    if math.clamp(5.0f64, 10.0f64, 0.0f64) != 0.0f64 || !math.is_nan(math.clamp(0.5f64, nan, 1.0f64)) { return 9u32 }

    // Rounding: signed zeros, subnormals, tie away from zero, neighbor below 0.5, and
    // values at/above 2^52 and 2^63 that must bypass i64 conversion without trapping.
    if !neg_zero(math.trunc(-0.5f64)) || !neg_zero(math.ceil(-0.5f64)) || math.floor(-0.5f64) != -1.0f64 { return 10u32 }
    if !neg_zero(math.trunc(-smallest)) || math.floor(-smallest) != -1.0f64 { return 11u32 }
    if !neg_zero(math.round(-0.25f64)) || math.round(0.49999999999999994f64) != 0.0f64 { return 12u32 }
    if math.round(2.5f64) != 3.0f64 || math.round(-2.5f64) != -3.0f64 { return 13u32 }
    if math.trunc(4503599627370495.5f64) != 4503599627370495.0f64 || math.ceil(4503599627370495.5f64) != 4503599627370496.0f64 { return 14u32 }
    if math.trunc(9223372036854775808.0f64) != 9223372036854775808.0f64 || math.floor(biggest) != biggest { return 15u32 }
    if math.ceil(-biggest) != -biggest || math.round(inf) != inf || math.trunc(-inf) != -inf || !math.is_nan(math.round(nan)) { return 16u32 }

    // Lerp: exact endpoints, overflow-safe interpolation across zero, safe extrapolation.
    if !neg_zero(math.lerp(-0.0f64, 5.0f64, 0.0f64)) || !neg_zero(math.lerp(5.0f64, -0.0f64, 1.0f64)) { return 17u32 }
    if math.lerp(1.0f64, inf, 0.0f64) != 1.0f64 || math.lerp(inf, 1.0f64, 1.0f64) != 1.0f64 { return 18u32 }
    if math.lerp(-biggest, biggest, 0.5f64) != 0.0f64 || !near(math.lerp(-biggest, biggest, 0.75f64) / biggest, 0.5f64, 0.000000000001f64) { return 19u32 }
    if !math.is_finite(math.lerp(biggest, 1.0f64, 2.0f64)) || !math.is_nan(math.lerp(1.0f64, 2.0f64, nan)) { return 20u32 }
    return 0u32
}

extern "C" func math_f32_check(biggest: f32, smallest_sub: f32, largest_sub: f32, smallest_norm: f32, inf: f32, nan: f32, neg_z: f32, pos_z: f32) -> u32 {
    // Classification across NaN, infinities, finite extremes, subnormals and signed zeros.
    if !math.is_nan_f32(nan) || !math.is_nan_f32(-nan) || math.is_finite_f32(nan) || math.is_inf_f32(nan) || math.negative_zero_f32(nan) { return 1u32 }
    if !math.is_inf_f32(inf) || !math.is_inf_f32(-inf) || math.is_finite_f32(inf) || math.is_finite_f32(-inf) || math.is_nan_f32(inf) || math.negative_zero_f32(-inf) { return 2u32 }
    if !math.is_finite_f32(biggest) || !math.is_finite_f32(-biggest) || math.is_inf_f32(biggest) || math.is_nan_f32(biggest) { return 3u32 }
    if !math.is_finite_f32(smallest_sub) || !math.is_finite_f32(-smallest_sub) || !math.is_finite_f32(largest_sub) || !math.is_finite_f32(-largest_sub) || !math.is_finite_f32(smallest_norm) { return 4u32 }
    if !math.is_finite_f32(pos_z) || !math.is_finite_f32(neg_z) || math.is_nan_f32(neg_z) || math.is_inf_f32(neg_z) { return 5u32 }
    if !math.negative_zero_f32(neg_z) || math.negative_zero_f32(pos_z) || math.negative_zero_f32(-smallest_sub) || math.negative_zero_f32(smallest_sub) || math.negative_zero_f32(-biggest) { return 6u32 }

    // f32-width range boundaries: overflow past f32 max and underflow past f32 min subnormal.
    over := biggest * 2.0f32
    under_pos := smallest_sub * 0.5f32
    under_neg := (-smallest_sub) * 0.5f32
    if !math.is_inf_f32(over) || math.is_finite_f32(over) || math.is_nan_f32(over) || !math.is_nan_f32(over - over) { return 7u32 }
    if !math.is_finite_f32(under_pos) || !pos_zero_f32(under_pos) || math.negative_zero_f32(under_pos) { return 8u32 }
    if !math.is_finite_f32(under_neg) || !neg_zero_f32(under_neg) || !math.negative_zero_f32(under_neg) { return 9u32 }

    // Magnitude: signed zeros -> +0, subnormals preserved, infinities -> +inf, NaN propagates.
    if !pos_zero_f32(math.abs_f32(neg_z)) || !pos_zero_f32(math.abs_f32(pos_z)) || !pos_zero_f32(math.abs_f32(under_neg)) { return 10u32 }
    if math.abs_f32(-smallest_sub) != smallest_sub || math.abs_f32(smallest_sub) != smallest_sub || math.abs_f32(-largest_sub) != largest_sub || math.abs_f32(-biggest) != biggest { return 11u32 }
    if math.abs_f32(-inf) != inf || math.abs_f32(inf) != inf || math.abs_f32(-over) != inf || !math.is_nan_f32(math.abs_f32(nan)) || !math.is_nan_f32(math.abs_f32(-nan)) { return 12u32 }

    // min_f32 / max_f32: signed zeros, subnormals, infinities and NaN in both orders.
    if !neg_zero_f32(math.min_f32(pos_z, neg_z)) || !neg_zero_f32(math.min_f32(neg_z, pos_z)) || !neg_zero_f32(math.min_f32(neg_z, neg_z)) || !pos_zero_f32(math.min_f32(pos_z, pos_z)) { return 13u32 }
    if !pos_zero_f32(math.max_f32(pos_z, neg_z)) || !pos_zero_f32(math.max_f32(neg_z, pos_z)) || !neg_zero_f32(math.max_f32(neg_z, neg_z)) || !pos_zero_f32(math.max_f32(pos_z, pos_z)) { return 14u32 }
    if math.min_f32(-smallest_sub, pos_z) != -smallest_sub || math.min_f32(pos_z, -smallest_sub) != -smallest_sub || !pos_zero_f32(math.max_f32(-smallest_sub, pos_z)) || !pos_zero_f32(math.max_f32(pos_z, -smallest_sub)) { return 15u32 }
    if math.min_f32(-smallest_sub, neg_z) != -smallest_sub || math.min_f32(neg_z, -smallest_sub) != -smallest_sub || !neg_zero_f32(math.max_f32(-smallest_sub, neg_z)) || !neg_zero_f32(math.max_f32(neg_z, -smallest_sub)) { return 16u32 }
    if !neg_zero_f32(math.min_f32(smallest_sub, neg_z)) || !neg_zero_f32(math.min_f32(neg_z, smallest_sub)) || math.max_f32(smallest_sub, neg_z) != smallest_sub || math.max_f32(neg_z, smallest_sub) != smallest_sub { return 17u32 }
    if math.min_f32(largest_sub, smallest_norm) != largest_sub || math.min_f32(smallest_norm, largest_sub) != largest_sub || math.max_f32(largest_sub, smallest_norm) != smallest_norm || math.max_f32(smallest_norm, largest_sub) != smallest_norm { return 18u32 }
    if math.min_f32(-inf, inf) != -inf || math.min_f32(inf, -inf) != -inf || math.max_f32(-inf, inf) != inf || math.max_f32(inf, -inf) != inf { return 19u32 }
    if math.min_f32(inf, biggest) != biggest || math.min_f32(biggest, inf) != biggest || math.max_f32(-inf, -biggest) != -biggest || math.max_f32(-biggest, -inf) != -biggest { return 20u32 }
    if !math.is_nan_f32(math.min_f32(nan, 1.0f32)) || !math.is_nan_f32(math.min_f32(1.0f32, nan)) || !math.is_nan_f32(math.min_f32(nan, neg_z)) || !math.is_nan_f32(math.min_f32(-inf, nan)) || !math.is_nan_f32(math.min_f32(nan, nan)) { return 21u32 }
    if !math.is_nan_f32(math.max_f32(nan, 1.0f32)) || !math.is_nan_f32(math.max_f32(1.0f32, nan)) || !math.is_nan_f32(math.max_f32(neg_z, nan)) || !math.is_nan_f32(math.max_f32(nan, inf)) || !math.is_nan_f32(math.max_f32(nan, nan)) { return 22u32 }

    // clamp_f32: signed zeros, subnormals, infinite bounds, reversed bounds and NaN propagation.
    if !pos_zero_f32(math.clamp_f32(neg_z, pos_z, 1.0f32)) || !neg_zero_f32(math.clamp_f32(pos_z, -1.0f32, neg_z)) { return 23u32 }
    if !neg_zero_f32(math.clamp_f32(neg_z, neg_z, pos_z)) || !pos_zero_f32(math.clamp_f32(pos_z, neg_z, pos_z)) { return 24u32 }
    if !neg_zero_f32(math.clamp_f32(pos_z, pos_z, neg_z)) || !neg_zero_f32(math.clamp_f32(neg_z, pos_z, neg_z)) || !neg_zero_f32(math.clamp_f32(1.0f32, pos_z, neg_z)) || !neg_zero_f32(math.clamp_f32(-1.0f32, pos_z, neg_z)) { return 25u32 }
    if !neg_zero_f32(math.clamp_f32(-smallest_sub, neg_z, smallest_sub)) || !pos_zero_f32(math.clamp_f32(smallest_sub, -smallest_sub, pos_z)) { return 26u32 }
    if math.clamp_f32(smallest_norm, -largest_sub, largest_sub) != largest_sub || math.clamp_f32(-smallest_norm, -largest_sub, largest_sub) != -largest_sub { return 27u32 }
    if !pos_zero_f32(math.clamp_f32(5.0f32, 10.0f32, pos_z)) || !pos_zero_f32(math.clamp_f32(-5.0f32, 10.0f32, pos_z)) || !neg_zero_f32(math.clamp_f32(15.0f32, 10.0f32, neg_z)) { return 28u32 }
    if math.clamp_f32(pos_z, smallest_sub, -smallest_sub) != -smallest_sub || math.clamp_f32(pos_z, inf, -inf) != -inf || math.clamp_f32(inf, inf, -inf) != -inf || math.clamp_f32(-inf, inf, -inf) != -inf { return 29u32 }
    if math.clamp_f32(inf, -biggest, biggest) != biggest || math.clamp_f32(-inf, -biggest, biggest) != -biggest || math.clamp_f32(inf, -inf, inf) != inf || math.clamp_f32(-inf, -inf, inf) != -inf { return 30u32 }
    if math.clamp_f32(-100.0f32, -inf, pos_z) != -100.0f32 || math.clamp_f32(100.0f32, pos_z, inf) != 100.0f32 { return 31u32 }
    if !math.is_nan_f32(math.clamp_f32(nan, pos_z, 1.0f32)) || !math.is_nan_f32(math.clamp_f32(0.5f32, nan, 1.0f32)) || !math.is_nan_f32(math.clamp_f32(0.5f32, pos_z, nan)) { return 32u32 }
    if !math.is_nan_f32(math.clamp_f32(nan, 10.0f32, pos_z)) || !math.is_nan_f32(math.clamp_f32(0.5f32, 10.0f32, nan)) || !math.is_nan_f32(math.clamp_f32(inf, nan, -inf)) || !math.is_nan_f32(math.clamp_f32(-nan, -1.0f32, 1.0f32)) { return 33u32 }
    return 0u32
}

extern "C" func vector_length(x: f64, y: f64, z: f64) -> f64 {
    return geometry.vec3(x, y, z).length()
}

extern "C" func geometry_check(big: f64, tiny: f64, least: f64, greatest: f64, inf: f64, nan: f64) -> u32 {
    x := geometry.vec3(1.0f64, 0.0f64, 0.0f64)
    y := geometry.vec3(0.0f64, 1.0f64, 0.0f64)
    z := geometry.vec3(0.0f64, 0.0f64, 1.0f64)
    if x.cross(y) != z || y.cross(x) != z.scale(-1.0f64) || x.add(y).subtract(y) != x || x.dot(y) != 0.0f64 { return 1u32 }

    // Normal and degenerate length / normalization.
    if geometry.vec3(0.0f64, 3.0f64, -4.0f64).length() != 5.0f64 { return 2u32 }
    if !unit_near(geometry.vec3(0.0f64, 3.0f64, -4.0f64), geometry.vec3(0.0f64, 0.6f64, -0.8f64)) { return 3u32 }
    zero3 := geometry.vec3(0.0f64, 0.0f64, 0.0f64)
    if zero3.length() != 0.0f64 { return 4u32 }
    match zero3.normalized() {
        Some(u) => return 5u32
        None => {}
    }
    match geometry.vec3(-0.0f64, 0.0f64, -0.0f64).normalized() {
        Some(u) => return 6u32
        None => {}
    }
    inf_v := geometry.vec3(1.0f64, -inf, 0.0f64)
    if inf_v.length() != inf { return 7u32 }
    match inf_v.normalized() {
        Some(u) => return 8u32
        None => {}
    }
    nan_v := geometry.vec3(1.0f64, nan, 0.0f64)
    if !math.is_nan(nan_v.length()) { return 9u32 }
    match nan_v.normalized() {
        Some(u) => return 10u32
        None => {}
    }

    // Extreme-value rescaling: squares overflow (big) or underflow (tiny, least),
    // and corner length overflows while direction still normalizes cleanly.
    big_v := geometry.vec3(3.0f64 * big, 0.0f64, 4.0f64 * big)
    tiny_v := geometry.vec3(3.0f64 * tiny, 0.0f64, 4.0f64 * tiny)
    least_v := geometry.vec3(0.0f64, -least, 0.0f64)
    corner := geometry.vec3(greatest, greatest, greatest)
    if !near(big_v.length() / big, 5.0f64, 0.000000000001f64) || !unit_near(big_v, geometry.vec3(0.6f64, 0.0f64, 0.8f64)) { return 11u32 }
    if !near(tiny_v.length() / tiny, 5.0f64, 0.000000000001f64) || !unit_near(tiny_v, geometry.vec3(0.6f64, 0.0f64, 0.8f64)) { return 12u32 }
    if least_v.length() != least || !unit_near(least_v, geometry.vec3(0.0f64, -1.0f64, 0.0f64)) { return 13u32 }
    third := sqrt(1.0f64 / 3.0f64)
    if corner.length() != inf || !unit_near(corner, geometry.vec3(third, third, third)) { return 14u32 }

    // Affine transform composition order and point vs direction semantics.
    p := geometry.vec3(1.0f64, 2.0f64, 3.0f64)
    shift := geometry.Transform.translation(geometry.vec3(10.0f64, 20.0f64, 30.0f64))
    grow := geometry.Transform.scale(geometry.vec3(2.0f64, 3.0f64, 4.0f64))
    if shift.compose(grow).point(p) != geometry.vec3(12.0f64, 26.0f64, 42.0f64) { return 15u32 }
    if grow.compose(shift).point(p) != geometry.vec3(22.0f64, 66.0f64, 132.0f64) { return 16u32 }
    if shift.compose(grow).direction(p) != geometry.vec3(2.0f64, 6.0f64, 12.0f64) { return 17u32 }
    if geometry.Transform.identity().compose(shift) != shift { return 18u32 }
    small := geometry.vec3(3.0f64 * least, 4.0f64 * least, 0.0f64)
    if small.length() != 5.0f64 * least || !unit_near(small, geometry.vec3(0.6f64, 0.8f64, 0.0f64)) { return 19u32 }
    turn := geometry.Transform { x_axis: y, y_axis: x.scale(-1.0f64), z_axis: z, origin: p }
    if turn.compose(grow).point(p) != geometry.vec3(-5.0f64, 4.0f64, 15.0f64) { return 20u32 }
    return 0u32
}

extern "C" func spatial_check(big: f64, least: f64, inf: f64, nan: f64) -> u32 {
    cube := spatial.Aabb { min: geometry.vec3(-1.0f64, -1.0f64, -1.0f64), max: geometry.vec3(1.0f64, 1.0f64, 1.0f64) }
    fwd := spatial.forward()
    r := spatial.Ray { origin: geometry.vec3(-3.0f64, 0.0f64, 0.0f64), direction: geometry.vec3(1.0f64, 0.0f64, 0.0f64) }

    if !cube.contains(geometry.vec3(0.0f64, 0.0f64, 0.0f64)) || !cube.contains(geometry.vec3(1.0f64, 1.0f64, 1.0f64)) { return 1u32 }
    if cube.contains(geometry.vec3(0.0f64, 0.0f64, 1.5f64)) || cube.contains(geometry.vec3(0.0f64, nan, 0.0f64)) { return 2u32 }
    if r.at(2.0f64) != geometry.vec3(-1.0f64, 0.0f64, 0.0f64) { return 3u32 }

    // Representative hits, misses, negative-zero parallel components, closed boundaries and clipping.
    if !hit_eq(cube, r, fwd, 2.0f64, 4.0f64) { return 4u32 }
    if !hit_eq(cube, spatial.Ray { origin: geometry.vec3(0.5f64, 0.5f64, 2.0f64), direction: geometry.vec3(-0.0f64, -0.0f64, -1.0f64) }, fwd, 1.0f64, 3.0f64) { return 5u32 }
    back := spatial.Ray { origin: geometry.vec3(3.0f64, 0.0f64, 0.0f64), direction: geometry.vec3(1.0f64, 0.0f64, 0.0f64) }
    if !is_miss(cube, back, fwd) || !hit_eq(cube, back, spatial.Interval { start: -inf, end: inf }, -4.0f64, -2.0f64) { return 6u32 }
    if !is_miss(cube, spatial.Ray { origin: geometry.vec3(-3.0f64, 0.0f64, 0.0f64), direction: geometry.vec3(1.0f64, 1.0f64, 0.0f64) }, fwd) { return 7u32 }
    if !is_miss(cube, spatial.Ray { origin: geometry.vec3(-3.0f64, 1.5f64, 0.0f64), direction: geometry.vec3(1.0f64, -0.0f64, 0.0f64) }, fwd) { return 8u32 }
    if !hit_eq(cube, spatial.Ray { origin: geometry.vec3(-3.0f64, 1.0f64, 0.0f64), direction: geometry.vec3(1.0f64, 0.0f64, 0.0f64) }, fwd, 2.0f64, 4.0f64) { return 9u32 }
    if !hit_eq(cube, spatial.Ray { origin: geometry.vec3(-1.0f64, 0.0f64, 0.0f64), direction: geometry.vec3(-1.0f64, 0.0f64, 0.0f64) }, fwd, 0.0f64, 0.0f64) { return 10u32 }
    if !hit_eq(cube, r, spatial.Interval { start: 2.5f64, end: 3.5f64 }, 2.5f64, 3.5f64) { return 11u32 }
    flat := spatial.Aabb { min: geometry.vec3(-1.0f64, -1.0f64, 0.0f64), max: geometry.vec3(1.0f64, 1.0f64, 0.0f64) }
    if !hit_eq(flat, spatial.Ray { origin: geometry.vec3(0.0f64, 0.0f64, -3.0f64), direction: geometry.vec3(0.0f64, 0.0f64, 1.0f64) }, fwd, 3.0f64, 3.0f64) { return 12u32 }

    // Invalid boxes, rays and intervals always miss without trapping.
    swapped := spatial.Aabb { min: cube.max, max: cube.min }
    if swapped.contains(geometry.vec3(0.0f64, 0.0f64, 0.0f64)) || !is_miss(swapped, r, fwd) { return 13u32 }
    if !is_miss(cube, spatial.Ray { origin: geometry.vec3(0.0f64, 0.0f64, 0.0f64), direction: geometry.vec3(0.0f64, 0.0f64, 0.0f64) }, fwd) { return 14u32 }
    if !is_miss(cube, r, spatial.Interval { start: 4.0f64, end: 2.0f64 }) || !is_miss(cube, r, spatial.Interval { start: inf, end: inf }) { return 15u32 }
    if !is_miss(spatial.Aabb { min: geometry.vec3(-1.0f64, nan, -1.0f64), max: cube.max }, r, fwd) { return 16u32 }

    // Extreme-value crossings: plane - origin overflows, but halving keeps t exact;
    // subnormal direction enters at +inf (miss) or exits at +inf from inside.
    far := spatial.Aabb { min: geometry.vec3(big, -1.0f64, -1.0f64), max: geometry.vec3(1.5f64 * big, 1.0f64, 1.0f64) }
    if !hit_eq(far, spatial.Ray { origin: geometry.vec3(-big, 0.0f64, 0.0f64), direction: geometry.vec3(big, 0.0f64, 0.0f64) }, fwd, 2.0f64, 2.5f64) { return 17u32 }
    if !is_miss(far, spatial.Ray { origin: geometry.vec3(-big, 0.0f64, 0.0f64), direction: geometry.vec3(1.0f64, 0.0f64, 0.0f64) }, fwd) { return 18u32 }
    if !hit_eq(cube, spatial.Ray { origin: geometry.vec3(0.0f64, 0.0f64, 0.0f64), direction: geometry.vec3(least, 0.0f64, 0.0f64) }, fwd, 0.0f64, inf) { return 19u32 }
    if !is_miss(cube, spatial.Ray { origin: geometry.vec3(-3.0f64, 0.0f64, 0.0f64), direction: geometry.vec3(least, 0.0f64, 0.0f64) }, fwd) { return 20u32 }
    // A nonzero crossing must stay on its side of the origin even if
    // division rounds it to signed zero.
    if spatial.crossing(least, 0.0f64, -big) != -least || spatial.crossing(-least, 0.0f64, -big) != least { return 21u32 }
    if !pos_zero(spatial.crossing(least, least, -big)) { return 22u32 }
    behind := spatial.Aabb { min: cube.min, max: geometry.vec3(-least, 1.0f64, 1.0f64) }
    away := spatial.Ray { origin: geometry.vec3(0.0f64, 0.0f64, 0.0f64), direction: geometry.vec3(big, 0.0f64, 0.0f64) }
    if !is_miss(behind, away, fwd) { return 23u32 }
    return 0u32
}

extern "C" func noise_value(seed: u64, x: f64, y: f64) -> f64 { return noise.value_2d(seed, x, y) }
extern "C" func noise_signed(seed: u64, x: f64, y: f64) -> f64 { return noise.signed_2d(seed, x, y) }
extern "C" func noise_lattice(seed: u64, ix: i64, iy: i64) -> f64 { return noise.lattice_2d(seed, ix, iy) }

func rejects_uuid(s: view[]u8) -> bool {
    match uuid.parse(s) {
        Some(u) => return false
        None => return true
    }
}

contract { requires "ptr addresses n readable bytes" }
func parse_uuid_bytes(ptr: RawPtr[u8], n: usize) -> u32 {
    unsafe {
        with text := ptr_view_seq(ptr, n) {
            match uuid.parse(text) {
                Some(id) => return u32(id.version())
                None => return 16u32
            }
        }
    }
}

extern "C" func uuid_version(ptr: RawPtr[u8], n: usize) -> u32 { return parse_uuid_bytes(ptr, n) }

extern "C" func uuid_check(hi: u64, lo: u64) -> u32 {
    z := uuid.nil()
    zf := z.format()
    if !z.is_nil() || z.version() != 0u8 || !str.equal(zf, "00000000-0000-0000-0000-000000000000") { return 1u32 }
    match uuid.parse(zf) {
        Some(parsed_z) => { if !parsed_z.equals(z) { return 2u32 } }
        None => return 3u32
    }

    // Mixed-case canonical v4 parses to lowercase and exact RFC network bytes.
    match uuid.parse("550E8400-e29b-41D4-a716-446655440000") {
        Some(v4) => {
            if v4.is_nil() || v4.version() != 4u8 { return 4u32 }
            v4_fmt := v4.format()
            if !str.equal(v4_fmt, "550e8400-e29b-41d4-a716-446655440000") { return 5u32 }
            want := [85u8, 14u8, 132u8, 0u8, 226u8, 155u8, 65u8, 212u8, 167u8, 22u8, 68u8, 102u8, 85u8, 68u8, 0u8, 0u8]
            if !str.equal(v4.as_bytes(), want[0usize:16usize]) { return 6u32 }
            match uuid.parse("550e8400-e29b-41d4-a716-446655440000") {
                Some(lo_v4) => { if !v4.equals(lo_v4) { return 7u32 } }
                None => return 8u32
            }
        }
        None => return 9u32
    }

    // Max UUID round-trip and version nibble 15.
    match uuid.parse("FFFFFFFF-FFFF-FFFF-FFFF-FFFFFFFFFFFF") {
        Some(mx) => {
            mx_fmt := mx.format()
            if mx.is_nil() || mx.version() != 15u8 || !str.equal(mx_fmt, "ffffffff-ffff-ffff-ffff-ffffffffffff") { return 10u32 }
        }
        None => return 11u32
    }

    // Dynamic binary -> slice -> text -> binary round-trip from host words.
    var raw: [16]u8 = zero()
    store_be[u64](raw, 0usize, hi)
    store_be[u64](raw, 8usize, lo)
    id := uuid.from_bytes(raw)
    if id.is_nil() != (hi == 0u64 && lo == 0u64) { return 12u32 }
    if id.version() != (raw[6usize] >> 4u32) { return 13u32 }
    back_bytes := id.to_bytes()
    if !str.equal(back_bytes[0usize:16usize], raw[0usize:16usize]) || !str.equal(id.as_bytes(), raw[0usize:16usize]) { return 14u32 }
    match uuid.from_slice(raw[0usize:16usize]) {
        Some(sliced) => { if !sliced.equals(id) { return 15u32 } }
        None => return 16u32
    }
    text := id.format()
    match uuid.parse(text) {
        Some(rt) => { if !rt.equals(id) || rt.version() != id.version() { return 17u32 } }
        None => return 18u32
    }

    // Strict rejection of malformed lengths, separators, hex digits and slice sizes.
    var long17: [17]u8 = zero()
    match uuid.from_slice(raw[0usize:15usize]) {
        Some(u) => return 19u32
        None => {}
    }
    match uuid.from_slice(long17[0usize:17usize]) {
        Some(u) => return 20u32
        None => {}
    }
    if !rejects_uuid("") || !rejects_uuid("550e8400e29b41d4a716446655440000") { return 21u32 }
    if !rejects_uuid("550e8400-e29b-41d4-a716-44665544000") || !rejects_uuid("550e8400-e29b-41d4-a716-4466554400000") { return 22u32 }
    if !rejects_uuid("550e8400_e29b-41d4-a716-446655440000") || !rejects_uuid("550e8400-e29b-41d4:a716-446655440000") { return 23u32 }
    if !rejects_uuid("550e8400-e29b-41dg-a716-446655440000") || !rejects_uuid("550e8400-e29b-41d4-a716-44665544000\xff") { return 24u32 }
    return 0u32
}
`

const wasmStdScalarsHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";

const [path, arch] = process.argv.slice(1);
const mod = new WebAssembly.Module(readFileSync(path));
const lib = openLibrary(
  mod,
  {
    math_min: ["f64", "f64"],
    math_abs_f32: ["f32"],
    math_min_f32: ["f32", "f32"],
    math_max_f32: ["f32", "f32"],
    math_clamp_f32: ["f32", "f32", "f32"],
    animation_check: ["f64", "f64", "f64"],
    math_check: ["f64", "f64", "f64", "f64"],
    math_f32_check: ["f32", "f32", "f32", "f32", "f32", "f32", "f32", "f32"],
    vector_length: ["f64", "f64", "f64"],
    geometry_check: ["f64", "f64", "f64", "f64", "f64", "f64"],
    noise_value: ["u64", "f64", "f64"],
    noise_signed: ["u64", "f64", "f64"],
    noise_lattice: ["u64", "i64", "i64"],
    spatial_check: ["f64", "f64", "f64", "f64"],
    uuid_version: ["usize", "usize"],
    uuid_check: ["u64", "u64"],
  },
  arch,
  {
    math_min: "f64",
    math_abs_f32: "f32",
    math_min_f32: "f32",
    math_max_f32: "f32",
    math_clamp_f32: "f32",
    animation_check: "u32",
    math_check: "u32",
    math_f32_check: "u32",
    vector_length: "f64",
    geometry_check: "u32",
    noise_value: "f64",
    noise_signed: "f64",
    noise_lattice: "f64",
    spatial_check: "u32",
    uuid_version: "u32",
    uuid_check: "u32",
  },
);

assert.ok(Object.is(lib.call("math_min", 0, -0), -0), "math_min(0, -0)");
assert.ok(Object.is(lib.call("math_min", -0, 0), -0), "math_min(-0, 0)");
assert.ok(Number.isNaN(lib.call("math_min", NaN, 1)), "math_min(NaN, 1)");
assert.equal(lib.call("animation_check", 0.25, Number.MAX_VALUE, -0), 0, "animation_check");
assert.equal(lib.call("math_check", Number.MAX_VALUE, Number.MIN_VALUE, Infinity, NaN), 0, "math_check");

const f32Max = (2 - 2 ** -23) * 2 ** 127;
const f32SmallestSub = 2 ** -149;
const f32LargestSub = (2 ** 23 - 1) * 2 ** -149;
const f32SmallestNorm = 2 ** -126;
const f32OneDown = 1 - 2 ** -24;
const f32OneUp = 1 + 2 ** -23;
for (const v of [f32Max, f32SmallestSub, f32LargestSub, f32SmallestNorm, f32OneDown, f32OneUp]) {
  assert.equal(Math.fround(v), v, "exact binary32 constant");
}

assert.ok(Object.is(lib.call("math_abs_f32", -0), 0), "math_abs_f32(-0)");
assert.ok(Object.is(lib.call("math_abs_f32", 0), 0), "math_abs_f32(0)");
assert.ok(Object.is(lib.call("math_abs_f32", -f32SmallestSub), f32SmallestSub), "math_abs_f32(-smallestSub)");
assert.ok(Object.is(lib.call("math_abs_f32", -f32LargestSub), f32LargestSub), "math_abs_f32(-largestSub)");
assert.ok(Object.is(lib.call("math_abs_f32", -Infinity), Infinity), "math_abs_f32(-Infinity)");
assert.ok(Number.isNaN(lib.call("math_abs_f32", NaN)), "math_abs_f32(NaN)");

assert.ok(Object.is(lib.call("math_min_f32", 0, -0), -0), "math_min_f32(0, -0)");
assert.ok(Object.is(lib.call("math_min_f32", -0, 0), -0), "math_min_f32(-0, 0)");
assert.ok(Object.is(lib.call("math_max_f32", 0, -0), 0), "math_max_f32(0, -0)");
assert.ok(Object.is(lib.call("math_max_f32", -0, 0), 0), "math_max_f32(-0, 0)");
assert.ok(Object.is(lib.call("math_min_f32", -f32SmallestSub, -0), -f32SmallestSub), "math_min_f32(-smallestSub, -0)");
assert.ok(Object.is(lib.call("math_max_f32", -f32SmallestSub, -0), -0), "math_max_f32(-smallestSub, -0)");
assert.ok(Object.is(lib.call("math_min_f32", f32SmallestSub, -0), -0), "math_min_f32(smallestSub, -0)");
assert.ok(Object.is(lib.call("math_min_f32", f32LargestSub, f32SmallestNorm), f32LargestSub), "math_min_f32(sub, norm)");
assert.ok(Object.is(lib.call("math_max_f32", f32OneDown, 1), 1), "math_max_f32(oneDown, 1)");
assert.ok(Object.is(lib.call("math_min_f32", 1, f32OneUp), 1), "math_min_f32(1, oneUp)");
assert.ok(Object.is(lib.call("math_min_f32", -Infinity, Infinity), -Infinity), "math_min_f32(-inf, inf)");
assert.ok(Object.is(lib.call("math_max_f32", -Infinity, Infinity), Infinity), "math_max_f32(-inf, inf)");
assert.ok(Number.isNaN(lib.call("math_min_f32", NaN, 1)), "math_min_f32(NaN, 1)");
assert.ok(Number.isNaN(lib.call("math_min_f32", 1, NaN)), "math_min_f32(1, NaN)");
assert.ok(Number.isNaN(lib.call("math_max_f32", NaN, -0)), "math_max_f32(NaN, -0)");
assert.ok(Number.isNaN(lib.call("math_max_f32", -0, NaN)), "math_max_f32(-0, NaN)");

assert.ok(Object.is(lib.call("math_clamp_f32", -0, 0, 1), 0), "math_clamp_f32(-0, 0, 1)");
assert.ok(Object.is(lib.call("math_clamp_f32", 0, -1, -0), -0), "math_clamp_f32(0, -1, -0)");
assert.ok(Object.is(lib.call("math_clamp_f32", 0, 0, -0), -0), "math_clamp_f32(0, 0, -0)");
assert.ok(Object.is(lib.call("math_clamp_f32", -0, 0, -0), -0), "math_clamp_f32(-0, 0, -0)");
assert.ok(Object.is(lib.call("math_clamp_f32", 5, 10, 0), 0), "math_clamp_f32(5, 10, 0)");
assert.ok(Object.is(lib.call("math_clamp_f32", -5, 10, -0), -0), "math_clamp_f32(-5, 10, -0)");
assert.ok(Object.is(lib.call("math_clamp_f32", 0, f32SmallestSub, -f32SmallestSub), -f32SmallestSub), "math_clamp_f32 reversed subnormal");
assert.ok(Object.is(lib.call("math_clamp_f32", -f32SmallestSub, -0, f32SmallestSub), -0), "math_clamp_f32 subnormal to -0");
assert.ok(Object.is(lib.call("math_clamp_f32", f32SmallestSub, -f32SmallestSub, 0), 0), "math_clamp_f32 subnormal to +0");
assert.ok(Object.is(lib.call("math_clamp_f32", Infinity, -f32Max, f32Max), f32Max), "math_clamp_f32(+inf, finite)");
assert.ok(Object.is(lib.call("math_clamp_f32", -Infinity, -f32Max, f32Max), -f32Max), "math_clamp_f32(-inf, finite)");
assert.ok(Object.is(lib.call("math_clamp_f32", 0, Infinity, -Infinity), -Infinity), "math_clamp_f32 reversed inf");
assert.ok(Number.isNaN(lib.call("math_clamp_f32", NaN, 10, 0)), "math_clamp_f32(NaN, reversed)");
assert.ok(Number.isNaN(lib.call("math_clamp_f32", 0.5, NaN, 1)), "math_clamp_f32(0.5, NaN, 1)");
assert.ok(Number.isNaN(lib.call("math_clamp_f32", 0.5, 10, NaN)), "math_clamp_f32(0.5, 10, NaN)");

assert.equal(
  lib.call("math_f32_check", f32Max, f32SmallestSub, f32LargestSub, f32SmallestNorm, Infinity, NaN, -0, 0),
  0,
  "math_f32_check",
);
assert.equal(lib.call("vector_length", 5.852642672148632e307, 1.6733811519397841e308, 2.9826475652552315e307), 1.7976931348623155e308);
assert.equal(lib.call("vector_length", 1.2711610061536462e308, 1.2711610061536462e308, 0), Number.MAX_VALUE);
assert.ok(Number.isNaN(lib.call("vector_length", Infinity, NaN, 0)));
assert.equal(lib.call("geometry_check", 1e300, 1e-300, Number.MIN_VALUE, Number.MAX_VALUE, Infinity, NaN), 0, "geometry_check");
assert.equal(lib.call("spatial_check", 1e308, Number.MIN_VALUE, Infinity, NaN), 0, "spatial_check");

// The native fixture's pinned samples, printed in shortest round-trip form,
// must match bit for bit. Keep the points in step with run/noise_2d.kern.
const golden = readFileSync("run/noise_2d.out", "utf8");
const edge = 2 ** 52;
const points = [[-2.75, 1.5], [-1, -3.5], [-0.25, -0.75], [0, 0], [0.5, 0.5], [3.25, -2.125],
                [-0.1, 0.3], [edge - 0.5, -edge + 0.5]];
for (const [name, label] of [["noise_value", "samples_s42"], ["noise_signed", "signed_s42"]]) {
  const want = golden.split("\n").find(l => l.startsWith(label + " ")).split(" ").slice(1).map(Number);
  assert.deepEqual(points.map(([x, y]) => lib.call(name, 42n, x, y)), want, name);
  assert.equal(lib.call(name, 42n, -Number.MIN_VALUE, -0), want[3], name + " near zero");
  // Reject invalid coordinates before any trapping float-to-integer conversion.
  for (const bad of [-edge - 1, edge + 1, -Infinity, Infinity, NaN]) {
    assert.ok(Number.isNaN(lib.call(name, 42n, bad, 0)), name + " x=" + bad);
    assert.ok(Number.isNaN(lib.call(name, 42n, 0, bad)), name + " y=" + bad);
  }
}
// Lattice values at the ends of the continuous range and of i64.
for (const [x, y, want] of [[edge, -edge, 0.3394749490829666], [-edge, edge, 0.8129894090534254]]) {
  assert.equal(lib.call("noise_lattice", 42n, BigInt(x), BigInt(y)), want, "noise_lattice " + x);
  assert.equal(lib.call("noise_value", 42n, x, y), want, "noise_value " + x);
  assert.equal(lib.call("noise_signed", 42n, x, y), 2 * want - 1, "noise_signed " + x);
}
assert.equal(lib.call("noise_lattice", 42n, -(2n ** 63n), 2n ** 63n - 1n), 0.6291304784433877, "noise_lattice i64");

// Place the final digit at the end of linear memory. Mutate each byte
// independently so the parser sees arbitrary host input in release builds.
const word = arch === "wasm64" ? BigInt : Number;
const text = "550E8400-e29b-41D4-a716-446655440000";
const ptr = lib.reserve(65536) + word(65536 - text.length);
const input = lib.view(ptr, text.length);
input.set(new TextEncoder().encode(text));
for (let i = 0; i < text.length; i++) {
  for (let b = 0; b < 256; b++) {
    input[i] = b;
    const digit = String.fromCharCode(b);
    const valid = text[i] === "-" ? digit === "-" : /[a-fA-F0-9]/.test(digit);
    const expected = !valid ? 16 : i === 14 ? parseInt(digit, 16) : 4;
    assert.equal(lib.call("uuid_version", ptr, word(text.length)), expected, "UUID byte " + i + " = " + b);
  }
  input[i] = text.charCodeAt(i);
}

for (const [hi, lo] of [
  [0n, 0n],
  [0x0123456789abcdefn, 0xfedcba9876543210n],
  [0x017f22e279b07cc3n, 0x98c4dc0c0c07398fn],
  [0xffffffffffffffffn, 0xffffffffffffffffn],
]) {
  assert.equal(lib.call("uuid_check", hi, lo), 0, "uuid_check " + hi.toString(16));
}
`

// These allocation-free modules have no host dependency and must pass
// on wasm32 and wasm64 in both debug and release builds.
func TestWasmStdScalars(t *testing.T) {
	testWasmStdLibrary(t, wasmStdScalarsLibrary, wasmStdScalarsHost)
}
