package tests

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Combined Wasm regression covering the allocation-free scalar and value
// modules std/math, std/geometry, std/noise, std/spatial and std/uuid. Extreme
// floats, noise coordinates and dynamic UUID words cross the Wasm boundary
// from Node so release builds exercise runtime Wasm instructions rather than
// constant-folding everything.
const wasmStdScalarsLibrary = `module lib
import "std/geometry"
import "std/math"
import "std/noise"
import "std/spatial"
import "std/str"
import "std/uuid"

func neg_zero(x: f64) -> bool { return x == 0.0f64 && 1.0f64 / x < 0.0f64 }
func pos_zero(x: f64) -> bool { return x == 0.0f64 && 1.0f64 / x > 0.0f64 }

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
    math_check: ["f64", "f64", "f64", "f64"],
    geometry_check: ["f64", "f64", "f64", "f64", "f64", "f64"],
    noise_value: ["u64", "f64", "f64"],
    noise_signed: ["u64", "f64", "f64"],
    noise_lattice: ["u64", "i64", "i64"],
    spatial_check: ["f64", "f64", "f64", "f64"],
    uuid_check: ["u64", "u64"],
  },
  arch,
  {
    math_min: "f64",
    math_check: "u32",
    geometry_check: "u32",
    noise_value: "f64",
    noise_signed: "f64",
    noise_lattice: "f64",
    spatial_check: "u32",
    uuid_check: "u32",
  },
);

assert.ok(Object.is(lib.call("math_min", 0, -0), -0), "math_min(0, -0)");
assert.ok(Object.is(lib.call("math_min", -0, 0), -0), "math_min(-0, 0)");
assert.ok(Number.isNaN(lib.call("math_min", NaN, 1)), "math_min(NaN, 1)");
assert.equal(lib.call("math_check", Number.MAX_VALUE, Number.MIN_VALUE, Infinity, NaN), 0, "math_check");
assert.equal(lib.call("geometry_check", 1e300, 1e-300, Number.MIN_VALUE, Number.MAX_VALUE, Infinity, NaN), 0, "geometry_check");
assert.equal(lib.call("spatial_check", 1e308, Number.MIN_VALUE, Infinity, NaN), 0, "spatial_check");

// The native fixture's pinned samples, printed in shortest round-trip form,
// must match bit for bit. Keep the points in step with run/noise_2d.kern.
const golden = readFileSync("run/noise_2d.out", "utf8");
const points = [[-2.75, 1.5], [-1, -3.5], [-0.25, -0.75], [0, 0], [0.5, 0.5], [3.25, -2.125]];
for (const [name, label] of [["noise_value", "samples_s42"], ["noise_signed", "signed_s42"]]) {
  const want = golden.split("\n").find(l => l.startsWith(label + " ")).split(" ").slice(1).map(Number);
  assert.deepEqual(points.map(([x, y]) => lib.call(name, 42n, x, y)), want, name);
}
// Lattice values at the ends of the continuous range and of i64.
const edge = 2 ** 52;
for (const [x, y, want] of [[edge, -edge, 0.3394749490829666], [-edge, edge, 0.8129894090534254]]) {
  assert.equal(lib.call("noise_lattice", 42n, BigInt(x), BigInt(y)), want, "noise_lattice " + x);
  assert.equal(lib.call("noise_value", 42n, x, y), want, "noise_value " + x);
  assert.equal(lib.call("noise_signed", 42n, x, y), 2 * want - 1, "noise_signed " + x);
}
assert.equal(lib.call("noise_lattice", 42n, -(2n ** 63n), 2n ** 63n - 1n), 0.6291304784433877, "noise_lattice i64");

for (const [hi, lo] of [
  [0n, 0n],
  [0x0123456789abcdefn, 0xfedcba9876543210n],
  [0x017f22e279b07cc3n, 0x98c4dc0c0c07398fn],
  [0xffffffffffffffffn, 0xffffffffffffffffn],
]) {
  assert.equal(lib.call("uuid_check", hi, lo), 0, "uuid_check " + hi.toString(16));
}
`

// std/math, std/geometry, std/noise, std/spatial and std/uuid allocate nothing
// and have no host dependency, so all five must compile and pass on wasm32 and
// wasm64 in both debug and release builds.
func TestWasmStdScalars(t *testing.T) {
	for _, arch := range []string{"wasm32", "wasm64"} {
		t.Run(arch, func(t *testing.T) { testWasmStdScalars(t, arch) })
	}
}

func testWasmStdScalars(t *testing.T, arch string) {
	dir, write, run := selfhostJSONProject(t)
	write("lib.kern", wasmStdScalarsLibrary)
	write("kern.mod", `{"entry":"lib.kern","target":"`+arch+`"}`)
	// Availability is a check of the source and needs no Wasm toolchain.
	run(0, new(any), "check")

	targets, err := exec.CommandContext(t.Context(), "clang", "--print-targets").Output()
	_, ld := exec.LookPath("wasm-ld")
	if err != nil || !bytes.Contains(targets, []byte(arch)) || ld != nil {
		if os.Getenv("KERN_REQUIRE_"+strings.ToUpper(arch)) == "1" {
			t.Fatalf("missing %s Clang or wasm-ld", arch)
		}
		t.Skipf("requires %s Clang and wasm-ld", arch)
	}
	node, err := exec.LookPath("node")
	engine := err == nil
	if arch == "wasm64" {
		engine = engine && exec.CommandContext(t.Context(), node, "-e", `new WebAssembly.Memory({address:"i64",initial:1n}).grow(1n)`).Run() == nil
	}
	for _, opt := range []string{"debug", "release"} {
		module := filepath.Join(dir, opt+".wasm")
		sourceCommand(t, dir, nil, 0, "build", "--opt="+opt, "-o", module)
		if !engine {
			t.Logf("%s %s built but not run: no engine", arch, opt)
			continue
		}
		if out, err := exec.CommandContext(t.Context(), node, "--input-type=module", "-e", wasmStdScalarsHost, module, arch).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", opt, err, out)
		}
	}
}
