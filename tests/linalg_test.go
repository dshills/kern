package tests

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dshills/kern/compiler/backend/native"
	"github.com/dshills/kern/compiler/check"
	"github.com/dshills/kern/compiler/interp"
	"github.com/dshills/kern/compiler/lower"
	"github.com/dshills/kern/compiler/opt"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
)

// TestLinalgDocsExamples checks every fenced Kern example in docs/linalg.md
// using the Go compiler front end (no external toolchain required).
func TestLinalgDocsExamples(t *testing.T) {
	doc, err := os.ReadFile("../docs/linalg.md")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(doc), "\n")
	examples := 0
	for i := 0; i < len(lines); i++ {
		fence := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(fence, "```") {
			continue
		}
		start := i + 1
		ticks := fence[:len(fence)-len(strings.TrimLeft(fence, "`"))]
		for i++; i < len(lines); i++ {
			line := strings.TrimSpace(lines[i])
			if strings.HasPrefix(line, ticks) && strings.Trim(line, "`") == "" {
				break
			}
		}
		if i == len(lines) {
			t.Fatalf("docs/linalg.md:%d: unclosed code fence", start)
		}
		if strings.TrimSpace(fence[len(ticks):]) != "kern" {
			continue
		}
		examples++
		code := strings.Join(lines[start:i], "\n") + "\n"
		t.Run(fmt.Sprintf("line_%d", start+1), func(t *testing.T) {
			file := &source.File{Name: "linalg_doc_example.kern", Bytes: []byte(code)}
			if ds := checkFiles([]*source.File{file}); len(ds) != 0 {
				t.Fatalf("docs/linalg.md:%d:\n%s", start+1, render(ds))
			}
		})
	}
	if examples == 0 {
		t.Fatal("docs/linalg.md has no fenced Kern examples")
	}
}

// TestLinalgSelfhostFixtures compiles and executes the deterministic linalg
// fixtures through the self-hosted compiler in both debug and release modes,
// asserting exact output parity with the Go interpreter and native fixtures.
func TestLinalgSelfhostFixtures(t *testing.T) {
	if !native.Available() {
		t.Skip("clang not available")
	}
	bin := frontBinary(t)
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"linalg_ops", "linalg_solver"} {
		srcPath, err := filepath.Abs(filepath.Join("run", name+".kern"))
		if err != nil {
			t.Fatal(err)
		}
		wantBytes, err := os.ReadFile(filepath.Join("run", name+".out"))
		if err != nil {
			t.Fatal(err)
		}
		want := string(wantBytes)

		for _, optMode := range []string{"debug", "release"} {
			t.Run(name+"/"+optMode, func(t *testing.T) {
				t.Parallel()
				outExe := filepath.Join(t.TempDir(), name+"_"+optMode)
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				buildCmd := exec.CommandContext(ctx, bin, "build", "--human", "--opt="+optMode, "-o", outExe, srcPath)
				buildCmd.Env = append(os.Environ(), "KERN_ROOT="+root)
				if buildOut, err := buildCmd.CombinedOutput(); err != nil {
					t.Fatalf("selfhost build %s (%s): %v\n%s", name, optMode, err, buildOut)
				}
				runCmd := exec.CommandContext(ctx, outExe)
				var stdout, stderr bytes.Buffer
				runCmd.Stdout = &stdout
				runCmd.Stderr = &stderr
				if err := runCmd.Run(); err != nil {
					t.Fatalf("selfhost run %s (%s): %v\nstderr=%q", name, optMode, err, stderr.String())
				}
				if stderr.Len() != 0 {
					t.Fatalf("unexpected stderr: %q", stderr.String())
				}
				if stdout.String() != want {
					t.Fatalf("stdout mismatch:\ngot:\n%s\nwant:\n%s", stdout.String(), want)
				}
			})
		}
	}
}

// TestLinalgFreestandingCheck verifies that std/linalg has no hosted runtime
// or allocator dependencies under both the Go compiler and the selfhost
// compiler in freestanding mode.
func TestLinalgFreestandingCheck(t *testing.T) {
	const src = `module free_linalg
import "std/geometry"
import "std/linalg"

func touch(a: f64, b: f64) -> f64 {
    m := linalg.Mat3.rotation_z(a)
    q := linalg.Quat.identity()
    v := q.rotate(m.mul_vec(geometry.vec3(1.0f64, b, 0.0f64)))
    var mat: [4]f64 = [2.0f64, 1.0f64, 1.0f64, 3.0f64]
    rhs := [v.x, v.y]
    var x: [2]f64 = zero()
    match linalg.solve_small(mat, rhs, x, 2usize) {
        Ok(u) => return x[0usize] + x[1usize]
        Err(e) => return 0.0f64
    }
}
`
	// Go compiler resolve + check.
	prog := resolve.Resolve([]*source.File{{Name: "free_linalg.kern", Bytes: []byte(src)}})
	if len(prog.Diags) != 0 {
		t.Fatalf("go resolve: %s", render(prog.Diags))
	}
	if ds := check.Check(prog); len(ds) != 0 {
		t.Fatalf("go check: %s", render(ds))
	}

	// Selfhost compiler freestanding check in both debug and release modes.
	if !native.Available() {
		return
	}
	_, write, run := selfhostJSONProject(t)
	write("free_linalg.kern", src)
	write("kern.mod", `{"entry":"free_linalg.kern","env":"freestanding"}`)
	for _, level := range []string{"debug", "release"} {
		run(0, new(any), "check", "--env=freestanding", "--opt="+level)
	}
}

const wasmLinalgLibrary = `module lib
import "std/geometry"
import "std/linalg"
import "std/math"

func near(a: f64, b: f64, tol: f64) -> bool {
    d := a - b
    return d <= tol && -d <= tol
}

extern "C" func linalg_sin(x: f64) -> f64 { return linalg.sin_cos(x).sin }
extern "C" func linalg_cos(x: f64) -> f64 { return linalg.sin_cos(x).cos }
extern "C" func linalg_atan2(y: f64, x: f64) -> f64 { return linalg.atan2_f64(y, x) }
extern "C" func linalg_acos(x: f64) -> f64 { return linalg.acos_clamped(x) }

extern "C" func linalg_check(big: f64, tiny: f64, too_tiny: f64, inf: f64, nan: f64) -> u32 {
    tol := 0.000000000001f64

    // Vec2 & Vec4 scaling
    if !near(linalg.vec2(3.0f64 * big, 4.0f64 * big).length() / big, 5.0f64, tol) { return 1u32 }
    if !near(linalg.vec4(tiny, tiny, tiny, tiny).length() / tiny, 2.0f64, tol) { return 2u32 }

    // Extreme scale matrix inverse (pivoted LU avoids det overflow/underflow)
    match linalg.Mat3.diagonal(big, big, big).inverse() {
        Ok(inv) => {
            if !near(inv.m[0usize] * big, 1.0f64, tol) || !near(inv.m[4usize] * big, 1.0f64, tol) || !near(inv.m[8usize] * big, 1.0f64, tol) { return 3u32 }
        }
        Err(e) => return 4u32
    }
    match linalg.Mat3.diagonal(tiny, tiny, tiny).inverse() {
        Ok(inv) => {
            if !near(inv.m[0usize] * tiny, 1.0f64, tol) { return 5u32 }
        }
        Err(e) => return 6u32
    }
    match linalg.Mat2.diagonal(too_tiny, too_tiny).inverse() {
        Ok(inv) => return 7u32
        Err(e) => {
            match e {
                NonFinite => {}
                _ => return 8u32
            }
        }
    }

    // Quaternion <-> Mat3 roundtrip + slerp shortest arc
    var q: linalg.Quat = linalg.Quat.identity()
    match linalg.Quat.from_axis_angle(geometry.vec3(1.0f64, 2.0f64, -3.0f64), 1.7f64) {
        Ok(v) => q = v
        Err(e) => return 9u32
    }
    match q.to_mat3() {
        Ok(m) => {
            match linalg.Quat.from_mat3(m) {
                Ok(q2) => {
                    match q.angle_between(q2) {
                        Ok(ang) => { if ang > tol { return 10u32 } }
                        Err(e) => return 11u32
                    }
                }
                Err(e) => return 12u32
            }
        }
        Err(e) => return 13u32
    }
    match linalg.Quat.identity().slerp(q.negate(), 0.5f64) {
        Ok(qm) => {
            match linalg.Quat.identity().angle_between(qm) {
                Ok(ang) => { if !near(ang, 0.85f64, tol) { return 14u32 } }
                Err(e) => return 15u32
            }
        }
        Err(e) => return 16u32
    }

    // Transform decompose/recompose, inverse, normal, and camera/projection
    trs := linalg.Trs {
        translation: geometry.vec3(3.0f64, -4.0f64, 5.0f64),
        rotation: q,
        scale: geometry.vec3(-2.0f64, 3.0f64, 1.5f64)
    }
    match linalg.transform_from_trs(trs) {
        Ok(tf) => {
            match linalg.transform_inverse(tf) {
                Ok(inv_tf) => {
                    p := geometry.vec3(1.5f64, -2.5f64, 4.0f64)
                    if inv_tf.point(tf.point(p)).subtract(p).length() > tol { return 17u32 }
                }
                Err(e) => return 18u32
            }
            match linalg.transform_decompose(tf) {
                Ok(dec) => {
                    if dec.translation.subtract(trs.translation).length() > tol { return 19u32 }
                }
                Err(e) => return 20u32
            }
        }
        Err(e) => return 21u32
    }
    match linalg.Mat4.perspective_zo(0.5f64 * math.pi, 1.5f64, 0.5f64, 50.0f64) {
        Ok(proj) => {
            match proj.project_point(geometry.vec3(0.0f64, 0.0f64, -0.5f64)) {
                Ok(ndc) => { if !near(ndc.z, 0.0f64, tol) { return 22u32 } }
                Err(e) => return 23u32
            }
        }
        Err(e) => return 24u32
    }

    // Pivoted 6x6 solve_small + dense residual + non-finite rejection
    var a: [36]f64 = zero()
    var x_true: [6]f64 = [1.0f64, -2.0f64, 3.0f64, -4.0f64, 5.0f64, -6.0f64]
    var b: [6]f64 = zero()
    var x_got: [6]f64 = zero()
    for c in 0usize..6usize {
        for r in 0usize..6usize {
            var v: f64 = 1.0f64 / f64(r + c + 2usize)
            if r == (c + 1usize) % 6usize { v = 8.0f64 }
            if r == c { v = 0.0f64 }
            a[c * 6usize + r] = v
        }
    }
    match linalg.dense_matvec_into(a, x_true, b, 6usize, 6usize) {
        Ok(u) => {}
        Err(e) => return 25u32
    }
    match linalg.solve_small(a, b, x_got, 6usize) {
        Ok(u) => {}
        Err(e) => return 26u32
    }
    match linalg.dense_residual_inf(a, x_got, b, 6usize) {
        Ok(res) => { if res > tol { return 27u32 } }
        Err(e) => return 28u32
    }
    a[0usize] = nan
    match linalg.solve_small(a, b, x_got, 6usize) {
        Ok(u) => return 29u32
        Err(e) => {
            match e {
                NonFinite => {}
                _ => return 30u32
            }
        }
    }
    b[0usize] = inf
    a[0usize] = 0.0f64
    match linalg.solve_small(a, b, x_got, 6usize) {
        Ok(u) => return 31u32
        Err(e) => {
            match e {
                NonFinite => {}
                _ => return 32u32
            }
        }
    }
    return 0u32
}
`

const wasmLinalgHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";

const [path, arch] = process.argv.slice(1);
const mod = new WebAssembly.Module(readFileSync(path));
const lib = openLibrary(
  mod,
  {
    linalg_sin: ["f64"],
    linalg_cos: ["f64"],
    linalg_atan2: ["f64", "f64"],
    linalg_acos: ["f64"],
    linalg_check: ["f64", "f64", "f64", "f64", "f64"],
  },
  arch,
  {
    linalg_sin: "f64",
    linalg_cos: "f64",
    linalg_atan2: "f64",
    linalg_acos: "f64",
    linalg_check: "u32",
  },
);

assert.equal(lib.call("linalg_check", 1e200, 1e-200, 1e-315, Infinity, NaN), 0, "linalg_check");

// Check both sides of the reduction switch and every larger binary exponent.
const angles = [1e7 - 2 ** -29, 1e7, 1e7 + 2 ** -29];
for (let e = 24; e <= 1023; ++e) {
  const x = (1 + (e * 613 % 1024) / 1024) * 2 ** e;
  angles.push(x, -x);
}
for (const x of [...angles, -Number.MAX_VALUE, -1e300, -1e16, -1e6, -123.456, -Math.PI, -Math.PI / 2, -0.5, 0, 0.5, Math.PI / 4, Math.PI / 2, Math.PI, 123.456, 1e6, 1e7 + 0.123456, 1e15, 1e16, 1e100, 1e300, Number.MAX_VALUE]) {
  assert.ok(Math.abs(lib.call("linalg_sin", x) - Math.sin(x)) < 1e-14, "sin(" + x + ")");
  assert.ok(Math.abs(lib.call("linalg_cos", x) - Math.cos(x)) < 1e-14, "cos(" + x + ")");
}
assert.ok(Number.isNaN(lib.call("linalg_sin", Infinity)), "sin(Inf)");
assert.ok(Number.isNaN(lib.call("linalg_cos", NaN)), "cos(NaN)");

for (const [y, x] of [[0, 1], [1, 1], [1, 0], [1, -1], [0, -1], [-1, -1], [-1, 0], [-1, 1], [3.5, -0.25], [-0.001, 1000], [Infinity, Infinity], [Infinity, -Infinity], [-Infinity, -Infinity]]) {
  assert.ok(Math.abs(lib.call("linalg_atan2", y, x) - Math.atan2(y, x)) < 1e-14, "atan2(" + y + "," + x + ")");
}
for (const x of [-1, -0.999999, -0.5, 0, 0.5, 0.999999, 1]) {
  assert.ok(Math.abs(lib.call("linalg_acos", x) - Math.acos(x)) < 1e-14, "acos(" + x + ")");
}
`

// TestLinalgWasm builds and executes std/linalg on wasm32 and wasm64 in both
// debug and release modes, confirming zero allocator dependencies and exact
// runtime behavior across the WebAssembly boundary.
func TestLinalgWasm(t *testing.T) {
	testWasmStdLibrary(t, wasmLinalgLibrary, wasmLinalgHost)
}

const linalgOracleDriver = `module driver
import "std/geometry"
import "std/io"
import "std/linalg"
import "std/str"

func push_num(s: edit[str.String], x: f64) {
    s.push_f64(x)
}

func parse_next(buf: view[]u8, pos: edit[usize]) -> Option[f64] {
    n := len(buf)
    while pos < n && (buf[pos] == 32u8 || buf[pos] == 10u8 || buf[pos] == 13u8 || buf[pos] == 9u8) {
        pos = pos + 1usize
    }
    if pos >= n { return None }
    start := pos
    while pos < n && buf[pos] != 32u8 && buf[pos] != 10u8 && buf[pos] != 13u8 && buf[pos] != 9u8 {
        pos = pos + 1usize
    }
    return str.parse_f64(buf[start:pos])
}

func main() -> i32 {
    args := io.args()
    if args.len() < 2usize { return 2i32 }
    var input: Vec[u8] = Vec[u8].new()
    match io.read_stdin() {
        Ok(b) => input = b
        Err(e) => return 3i32
    }
    var mode: u8 = 0u8
    with cmd := args.get(1usize).as_view() {
        if str.equal(cmd, "trig") {
            mode = 1u8
        } else if str.equal(cmd, "solve") {
            mode = 2u8
        } else if str.equal(cmd, "quat") {
            mode = 3u8
        }
    }
    var pos: usize = 0usize
    buf := str.String.new()
    if mode == 1u8 {
        // Input: sequence of angles x -> output: sin(x) cos(x) atan(x)
        while true {
            match parse_next(input.as_view(), pos) {
                Some(x) => {
                    sc := linalg.sin_cos(x)
                    push_num(buf, sc.sin)
                    buf.push_str(" ")
                    push_num(buf, sc.cos)
                    buf.push_str(" ")
                    push_num(buf, linalg.atan_f64(x))
                    buf.push_str("\n")
                }
                None => break
            }
        }
    } else if mode == 2u8 {
        // Input: n followed by n*n column-major entries and n rhs entries (repeated)
        var a: [100]f64 = zero()
        var lu: [100]f64 = zero()
        var piv: [10]usize = zero()
        var b: [10]f64 = zero()
        var x: [10]f64 = zero()
        while true {
            var n: usize = 0usize
            match parse_next(input.as_view(), pos) {
                Some(nf) => n = usize(i64(nf))
                None => break
            }
            if n == 0usize || n > 10usize { return 4i32 }
            nn := n * n
            for i in 0usize..nn {
                match parse_next(input.as_view(), pos) {
                    Some(v) => a[i] = v
                    None => return 5i32
                }
            }
            for i in 0usize..n {
                match parse_next(input.as_view(), pos) {
                    Some(v) => b[i] = v
                    None => return 6i32
                }
            }
            var ok: bool = false
            if n <= 8usize {
                match linalg.solve_small(a[0usize:nn], b[0usize:n], x[0usize:n], n) {
                    Ok(u) => ok = true
                    Err(e) => ok = false
                }
            } else {
                match linalg.solve_linear_into(a[0usize:nn], b[0usize:n], x[0usize:n], lu[0usize:nn], piv[0usize:n], n) {
                    Ok(u) => ok = true
                    Err(e) => ok = false
                }
            }
            if !ok {
                buf.push_str("ERR\n")
            } else {
                buf.push_str("OK")
                for i in 0usize..n {
                    buf.push_str(" ")
                    push_num(buf, x[i])
                }
                match linalg.dense_residual_inf(a[0usize:nn], x[0usize:n], b[0usize:n], n) {
                    Ok(res) => {
                        buf.push_str(" ")
                        push_num(buf, res)
                    }
                    Err(e) => return 7i32
                }
                buf.push_str("\n")
            }
        }
    } else if mode == 3u8 {
        // Input: ax ay az angle vx vy vz -> output: rotated vector and roundtrip mat3->quat angle err
        while true {
            var vals: [7]f64 = zero()
            var got_any: bool = false
            for i in 0usize..7usize {
                match parse_next(input.as_view(), pos) {
                    Some(v) => { vals[i] = v; got_any = true }
                    None => {
                        if !got_any { break }
                        return 8i32
                    }
                }
            }
            if !got_any { break }
            axis := geometry.vec3(vals[0usize], vals[1usize], vals[2usize])
            ang := vals[3usize]
            v := geometry.vec3(vals[4usize], vals[5usize], vals[6usize])
            match linalg.Quat.from_axis_angle(axis, ang) {
                Ok(q) => {
                    rot_v := q.rotate(v)
                    var ang_err: f64 = 1.0f64
                    match q.to_mat3() {
                        Ok(m) => {
                            match linalg.Quat.from_mat3(m) {
                                Ok(q2) => {
                                    match q.angle_between(q2) {
                                        Ok(ae) => ang_err = ae
                                        Err(e) => {}
                                    }
                                }
                                Err(e) => {}
                            }
                        }
                        Err(e) => {}
                    }
                    push_num(buf, rot_v.x)
                    buf.push_str(" ")
                    push_num(buf, rot_v.y)
                    buf.push_str(" ")
                    push_num(buf, rot_v.z)
                    buf.push_str(" ")
                    push_num(buf, ang_err)
                    buf.push_str("\n")
                }
                Err(e) => buf.push_str("ERR\n")
            }
        }
    } else {
        return 2i32
    }
    match io.write_stdout(buf.as_view()) {
        Ok(u) => return 0i32
        Err(e) => return 9i32
    }
}
`

// parseOracleFloat parses a float emitted by the oracle driver and fails the
// test immediately on malformed output instead of silently treating it as zero.
func parseOracleFloat(t *testing.T, s, label string) float64 {
	t.Helper()
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		t.Fatalf("%s: invalid float %q: %v", label, s, err)
	}
	return v
}

// TestLinalgOraclePortable cross-checks std/linalg trigonometry (including
// Payne-Hanek large angles up to MaxFloat64 and the Kahan/Ng worst-case
// double), quaternion rotations against Rodrigues' formula, and pivoted dense
// linear solvers (n = 1..10) against independent Go reference calculations.
// Runs on the pure-Go interpreter with zero external toolchain dependencies,
// and additionally verifies bit-exact native debug and release parity when
// clang is available.
func TestLinalgOraclePortable(t *testing.T) {
	rng := rand.New(rand.NewSource(20261231))

	trigVals := []float64{
		-math.MaxFloat64, -1e300, -1e100, -1e16, -1e15, -1e8, -1e7 - 0.123456, -1e6,
		-123.456, -math.Pi, -0.5 * math.Pi, -1e-12, 0.0, 1e-12, 0.5 * math.Pi, math.Pi,
		123.456, 1e6, 1e7 + 0.123456, 1e8, 1e12, 1e15, 1e16, 1e20, 1e50, 1e100, 1e200,
		1e300, math.MaxFloat64, math.Ldexp(6381956970095103, 797),
	}
	for i := -20; i <= 20; i++ {
		trigVals = append(trigVals, float64(i)*0.173)
	}

	type solveCase struct {
		n     int
		a     []float64
		b     []float64
		xTrue []float64
	}
	var solveCases []solveCase
	for tc := 0; tc < 30; tc++ {
		n := 1 + (tc % 10)
		a := make([]float64, n*n)
		xTrue := make([]float64, n)
		b := make([]float64, n)
		for i := 0; i < n; i++ {
			xTrue[i] = rng.Float64()*10.0 - 5.0
		}
		perm := rng.Perm(n)
		for c := 0; c < n; c++ {
			rowSum := 0.0
			for r := 0; r < n; r++ {
				if r != perm[c] {
					v := rng.Float64()*2.0 - 1.0
					a[c*n+r] = v
					rowSum += math.Abs(v)
				}
			}
			sign := 1.0
			if rng.Intn(2) == 0 {
				sign = -1.0
			}
			a[c*n+perm[c]] = sign * (rowSum + 2.0 + rng.Float64())
		}
		for r := 0; r < n; r++ {
			sum := 0.0
			for c := 0; c < n; c++ {
				sum += a[c*n+r] * xTrue[c]
			}
			b[r] = sum
		}
		solveCases = append(solveCases, solveCase{n: n, a: a, b: b, xTrue: xTrue})
	}

	type quatCase struct {
		ax, ay, az, ang, vx, vy, vz float64
		want                        [3]float64
	}
	var quatCases []quatCase
	for tc := 0; tc < 30; tc++ {
		ax := rng.Float64()*2.0 - 1.0
		ay := rng.Float64()*2.0 - 1.0
		az := rng.Float64()*2.0 - 1.0
		norm := math.Sqrt(ax*ax + ay*ay + az*az)
		if norm < 0.1 {
			ax, ay, az, norm = 1.0, 0.0, 0.0, 1.0
		}
		ux, uy, uz := ax/norm, ay/norm, az/norm
		ang := (rng.Float64()*4.0 - 2.0) * math.Pi
		switch tc {
		case 28:
			ang = 1e16
		case 29:
			ang = -1e30
		}
		vx, vy, vz := rng.Float64()*10.0-5.0, rng.Float64()*10.0-5.0, rng.Float64()*10.0-5.0
		ca, sa := math.Cos(ang), math.Sin(ang)
		udv := ux*vx + uy*vy + uz*vz
		cx := uy*vz - uz*vy
		cy := uz*vx - ux*vz
		cz := ux*vy - uy*vx
		quatCases = append(quatCases, quatCase{
			ax: ax, ay: ay, az: az, ang: ang, vx: vx, vy: vy, vz: vz,
			want: [3]float64{
				vx*ca + cx*sa + ux*udv*(1.0-ca),
				vy*ca + cy*sa + uy*udv*(1.0-ca),
				vz*ca + cz*sa + uz*udv*(1.0-ca),
			},
		})
	}

	var src strings.Builder
	src.WriteString(`module linalg_oracle_portable
import "std/geometry"
import "std/linalg"
import "std/str"

func pf(s: view[]u8) -> f64 {
    match str.parse_f64(s) {
        Some(v) => return v
        None => trap()
    }
}

func emit_trig(s: view[]u8) {
    x := pf(s)
    sc := linalg.sin_cos(x)
    buf := str.String.new()
    buf.push_f64(sc.sin)
    buf.push_str(" ")
    buf.push_f64(sc.cos)
    buf.push_str(" ")
    buf.push_f64(linalg.atan_f64(x))
    print_str(buf.as_view())
    println()
}

func emit_quat(ax: f64, ay: f64, az: f64, ang: f64, vx: f64, vy: f64, vz: f64) {
    axis := geometry.vec3(ax, ay, az)
    v := geometry.vec3(vx, vy, vz)
    match linalg.Quat.from_axis_angle(axis, ang) {
        Ok(q) => {
            rv := q.rotate(v)
            var ang_err: f64 = 1.0f64
            match q.to_mat3() {
                Ok(m) => {
                    match linalg.Quat.from_mat3(m) {
                        Ok(q2) => {
                            match q.angle_between(q2) {
                                Ok(ae) => ang_err = ae
                                Err(e) => {}
                            }
                        }
                        Err(e) => {}
                    }
                }
                Err(e) => {}
            }
            buf := str.String.new()
            buf.push_f64(rv.x)
            buf.push_str(" ")
            buf.push_f64(rv.y)
            buf.push_str(" ")
            buf.push_f64(rv.z)
            buf.push_str(" ")
            buf.push_f64(ang_err)
            print_str(buf.as_view())
            println()
        }
        Err(e) => { print_str("ERR"); println() }
    }
}

func run_solve(a: view[]f64, b: view[]f64, n: usize) {
    var lu: [100]f64 = zero()
    var piv: [10]usize = zero()
    var x: [10]f64 = zero()
    nn := n * n
    var ok: bool = false
    if n <= 8usize {
        match linalg.solve_small(a, b, x[0usize:n], n) {
            Ok(u) => ok = true
            Err(e) => ok = false
        }
    } else {
        match linalg.solve_linear_into(a, b, x[0usize:n], lu[0usize:nn], piv[0usize:n], n) {
            Ok(u) => ok = true
            Err(e) => ok = false
        }
    }
    if !ok {
        print_str("ERR")
        println()
        return
    }
    buf := str.String.new()
    buf.push_str("OK")
    for i in 0usize..n {
        buf.push_str(" ")
        buf.push_f64(x[i])
    }
    match linalg.dense_residual_inf(a, x[0usize:n], b, n) {
        Ok(res) => {
            buf.push_str(" ")
            buf.push_f64(res)
        }
        Err(e) => trap()
    }
    print_str(buf.as_view())
    println()
}

func main() -> i32 {
`)
	for _, x := range trigVals {
		fmt.Fprintf(&src, "    emit_trig(%q)\n", strconv.FormatFloat(x, 'g', 17, 64))
	}
	for _, qc := range quatCases {
		fmt.Fprintf(&src, "    emit_quat(pf(%q), pf(%q), pf(%q), pf(%q), pf(%q), pf(%q), pf(%q))\n",
			strconv.FormatFloat(qc.ax, 'g', 17, 64),
			strconv.FormatFloat(qc.ay, 'g', 17, 64),
			strconv.FormatFloat(qc.az, 'g', 17, 64),
			strconv.FormatFloat(qc.ang, 'g', 17, 64),
			strconv.FormatFloat(qc.vx, 'g', 17, 64),
			strconv.FormatFloat(qc.vy, 'g', 17, 64),
			strconv.FormatFloat(qc.vz, 'g', 17, 64),
		)
	}
	for idx, sc := range solveCases {
		fmt.Fprintf(&src, "    a%d := [", idx)
		for i, v := range sc.a {
			if i > 0 {
				src.WriteString(", ")
			}
			fmt.Fprintf(&src, "pf(%q)", strconv.FormatFloat(v, 'g', 17, 64))
		}
		src.WriteString("]\n")
		fmt.Fprintf(&src, "    b%d := [", idx)
		for i, v := range sc.b {
			if i > 0 {
				src.WriteString(", ")
			}
			fmt.Fprintf(&src, "pf(%q)", strconv.FormatFloat(v, 'g', 17, 64))
		}
		src.WriteString("]\n")
		fmt.Fprintf(&src, "    run_solve(a%d, b%d, %dusize)\n", idx, idx, sc.n)
	}
	src.WriteString("    return 0i32\n}\n")

	files := []*source.File{{Name: "linalg_oracle_portable.kern", Bytes: []byte(src.String())}}
	prog := resolve.Resolve(files)
	if len(prog.Diags) > 0 {
		t.Fatalf("resolve: %s", render(prog.Diags))
	}
	if ds := check.Check(prog); len(ds) > 0 {
		t.Fatalf("check: %s", render(ds))
	}
	mod, ds := lower.Lower(prog)
	if len(ds) > 0 {
		t.Fatalf("lower: %s", render(ds))
	}
	if err := opt.Run(mod, opt.Options{}); err != nil {
		t.Fatalf("opt: %v", err)
	}

	var out, errb bytes.Buffer
	if status := interp.New(mod, "linalg_oracle_portable.kern", &out, &errb).Run(); status != 0 {
		t.Fatalf("interpreter status %d: %s", status, errb.String())
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	wantLines := len(trigVals) + len(quatCases) + len(solveCases)
	if len(lines) != wantLines {
		t.Fatalf("got %d output lines, want %d", len(lines), wantLines)
	}

	lineIdx := 0
	for i, x := range trigVals {
		fs := strings.Fields(lines[lineIdx])
		lineIdx++
		if len(fs) != 3 {
			t.Fatalf("trig[%d] (%g): unexpected line %q", i, x, lines[lineIdx-1])
		}
		sGot := parseOracleFloat(t, fs[0], fmt.Sprintf("sin(%g)", x))
		cGot := parseOracleFloat(t, fs[1], fmt.Sprintf("cos(%g)", x))
		aGot := parseOracleFloat(t, fs[2], fmt.Sprintf("atan(%g)", x))
		wantS, wantC, wantA := math.Sin(x), math.Cos(x), math.Atan(x)
		if math.Abs(sGot-wantS) > 2e-15 {
			t.Fatalf("sin(%g): got %.17g want %.17g (err=%.3e)", x, sGot, wantS, math.Abs(sGot-wantS))
		}
		if math.Abs(cGot-wantC) > 2e-15 {
			t.Fatalf("cos(%g): got %.17g want %.17g (err=%.3e)", x, cGot, wantC, math.Abs(cGot-wantC))
		}
		// Exact check on the Kahan/Ng worst-case double (6381956970095103 * 2^797),
		// whose true cos(x) is -4.6871659242546277e-19 (where Go's own math.Cos loses
		// ~3% precision due to narrower reduction width, while our 192-bit Payne-Hanek
		// stays full f64 precision).
		if x == math.Ldexp(6381956970095103, 797) {
			const exactKahanCos = -4.6871659242546277e-19
			if rel := math.Abs(cGot-exactKahanCos) / math.Abs(exactKahanCos); rel > 1e-14 {
				t.Fatalf("cos(Kahan/Ng) relative err=%.3e (got %.17g want %.17g)", rel, cGot, exactKahanCos)
			}
		}
		if math.Abs(aGot-wantA) > 2e-15 {
			t.Fatalf("atan(%g): got %.17g want %.17g", x, aGot, wantA)
		}
	}

	for i, qc := range quatCases {
		fs := strings.Fields(lines[lineIdx])
		lineIdx++
		if len(fs) != 4 {
			t.Fatalf("quat[%d]: unexpected line %q", i, lines[lineIdx-1])
		}
		for k := 0; k < 3; k++ {
			got := parseOracleFloat(t, fs[k], fmt.Sprintf("quat[%d][%d]", i, k))
			if math.Abs(got-qc.want[k]) > 1e-12 {
				t.Fatalf("quat[%d] comp %d (ang=%g): got %.17g want %.17g", i, k, qc.ang, got, qc.want[k])
			}
		}
		angErr := parseOracleFloat(t, fs[3], fmt.Sprintf("quat[%d].ang_err", i))
		if angErr > 1e-12 {
			t.Fatalf("quat[%d] mat3->quat angle err %.3e > 1e-12", i, angErr)
		}
	}

	for i, sc := range solveCases {
		fs := strings.Fields(lines[lineIdx])
		lineIdx++
		if len(fs) != sc.n+2 || fs[0] != "OK" {
			t.Fatalf("solve[%d] (n=%d): unexpected line %q", i, sc.n, lines[lineIdx-1])
		}
		xGot := make([]float64, sc.n)
		for j := 0; j < sc.n; j++ {
			xGot[j] = parseOracleFloat(t, fs[1+j], fmt.Sprintf("solve[%d].x[%d]", i, j))
			if math.Abs(xGot[j]-sc.xTrue[j]) > 1e-11 {
				t.Fatalf("solve[%d] (n=%d) x[%d]: got %.17g want %.17g", i, sc.n, j, xGot[j], sc.xTrue[j])
			}
		}
		// Independently compute ||A * xGot - b||_inf in Go and compare against Kern's dense_residual_inf.
		goRes := 0.0
		for r := 0; r < sc.n; r++ {
			acc := 0.0
			for c := 0; c < sc.n; c++ {
				acc += sc.a[c*sc.n+r] * xGot[c]
			}
			if d := math.Abs(acc - sc.b[r]); d > goRes {
				goRes = d
			}
		}
		kernRes := parseOracleFloat(t, fs[1+sc.n], fmt.Sprintf("solve[%d].res", i))
		if goRes > 1e-11 || kernRes > 1e-11 {
			t.Fatalf("solve[%d] (n=%d) residual go=%.3e kern=%.3e", i, sc.n, goRes, kernRes)
		}
		if math.Abs(goRes-kernRes) > 1e-12 {
			t.Fatalf("solve[%d] (n=%d) residual mismatch go=%.3e kern=%.3e", i, sc.n, goRes, kernRes)
		}
	}

	if native.Available() {
		for _, level := range []string{"debug", "release"} {
			t.Run("native_"+level, func(t *testing.T) {
				nativeRunOpt(t, files, header{}, out.Bytes(), errb.Bytes(), 0, level)
			})
		}
	}
}

// TestLinalgOracleAndResiduals runs a larger seeded native sweep of trig
// (including Payne-Hanek angles up to MaxFloat64), quaternion rotations, and
// dense linear solvers (n = 1..10) against Go's math library.
func TestLinalgOracleAndResiduals(t *testing.T) {
	if !native.Available() {
		t.Skip("clang not available")
	}
	bin := filepath.Join(t.TempDir(), "linalg-oracle")
	files := []*source.File{{Name: "driver.kern", Bytes: []byte(linalgOracleDriver)}}
	ds, err := native.Build(files, bin, native.Options{Opt: "release"})
	if err != nil {
		t.Fatalf("native build: %v", err)
	}
	if len(ds) > 0 {
		t.Fatalf("diagnostics:\n%s", render(ds))
	}

	runDriver := func(mode, stdin string) []string {
		t.Helper()
		cmd := exec.Command(bin, mode)
		cmd.Stdin = strings.NewReader(stdin)
		var out, errb bytes.Buffer
		cmd.Stdout = &out
		cmd.Stderr = &errb
		if err := cmd.Run(); err != nil {
			t.Fatalf("driver %s failed: %v stderr=%q", mode, err, errb.String())
		}
		trimmed := strings.TrimSpace(out.String())
		if trimmed == "" {
			return nil
		}
		return strings.Split(trimmed, "\n")
	}

	// 1. Dense trig sweep against Go math.Sin, math.Cos, math.Atan across full finite range.
	rng := rand.New(rand.NewSource(20261231))
	var trigIn strings.Builder
	trigVals := make([]float64, 0, 240)
	for i := -100; i <= 100; i++ {
		x := float64(i) * 0.073
		trigVals = append(trigVals, x)
		fmt.Fprintf(&trigIn, "%.17g\n", x)
	}
	for _, big := range []float64{
		-math.MaxFloat64, -1e300, -1e100, -1e20, -1e16, -1e15, -1e8, -1e7 - 0.123456,
		-1e6, -12345.6789, -100.0, 100.0, 12345.6789, 1e6, 1e7 + 0.123456, 1e8,
		1e12, 1e15, 1e16, 1e20, 1e50, 1e100, 1e200, 1e300, math.MaxFloat64,
		math.Ldexp(6381956970095103, 797), 1e-12, -1e-12,
	} {
		trigVals = append(trigVals, big)
		fmt.Fprintf(&trigIn, "%.17g\n", big)
	}
	trigLines := runDriver("trig", trigIn.String())
	if len(trigLines) != len(trigVals) {
		t.Fatalf("trig lines=%d want=%d", len(trigLines), len(trigVals))
	}
	for i, line := range trigLines {
		fs := strings.Fields(line)
		if len(fs) != 3 {
			t.Fatalf("trig[%d]: unexpected line %q", i, line)
		}
		x := trigVals[i]
		sGot := parseOracleFloat(t, fs[0], fmt.Sprintf("sin(%g)", x))
		cGot := parseOracleFloat(t, fs[1], fmt.Sprintf("cos(%g)", x))
		aGot := parseOracleFloat(t, fs[2], fmt.Sprintf("atan(%g)", x))
		if math.Abs(sGot-math.Sin(x)) > 2e-15 {
			t.Fatalf("sin(%g): got %.17g want %.17g", x, sGot, math.Sin(x))
		}
		if math.Abs(cGot-math.Cos(x)) > 2e-15 {
			t.Fatalf("cos(%g): got %.17g want %.17g", x, cGot, math.Cos(x))
		}
		if math.Abs(aGot-math.Atan(x)) > 2e-15 {
			t.Fatalf("atan(%g): got %.17g want %.17g", x, aGot, math.Atan(x))
		}
	}

	// 2. 100 seeded dense linear systems across n = 1..10 (covering both solve_small and solve_linear_into).
	type solveCase struct {
		n     int
		a     []float64
		b     []float64
		xTrue []float64
	}
	var solveIn strings.Builder
	var solveCases []solveCase
	for tc := 0; tc < 100; tc++ {
		n := 1 + (tc % 10)
		a := make([]float64, n*n)
		xTrue := make([]float64, n)
		b := make([]float64, n)
		for i := 0; i < n; i++ {
			xTrue[i] = rng.Float64()*10.0 - 5.0
		}
		// Build well-conditioned permuted diagonally dominant matrix with zero on some diagonals.
		perm := rng.Perm(n)
		for c := 0; c < n; c++ {
			rowSum := 0.0
			for r := 0; r < n; r++ {
				if r != perm[c] {
					v := rng.Float64()*2.0 - 1.0
					a[c*n+r] = v
					rowSum += math.Abs(v)
				}
			}
			sign := 1.0
			if rng.Intn(2) == 0 {
				sign = -1.0
			}
			a[c*n+perm[c]] = sign * (rowSum + 2.0 + rng.Float64())
		}
		for r := 0; r < n; r++ {
			sum := 0.0
			for c := 0; c < n; c++ {
				sum += a[c*n+r] * xTrue[c]
			}
			b[r] = sum
		}
		fmt.Fprintf(&solveIn, "%d\n", n)
		for _, v := range a {
			fmt.Fprintf(&solveIn, "%.17g ", v)
		}
		solveIn.WriteByte('\n')
		for _, v := range b {
			fmt.Fprintf(&solveIn, "%.17g ", v)
		}
		solveIn.WriteByte('\n')
		solveCases = append(solveCases, solveCase{n: n, a: a, b: b, xTrue: xTrue})
	}
	solveLines := runDriver("solve", solveIn.String())
	if len(solveLines) != len(solveCases) {
		t.Fatalf("solve lines=%d want=%d", len(solveLines), len(solveCases))
	}
	for i, line := range solveLines {
		fs := strings.Fields(line)
		sc := solveCases[i]
		if len(fs) != sc.n+2 || fs[0] != "OK" {
			t.Fatalf("case %d (n=%d): unexpected line %q", i, sc.n, line)
		}
		xGot := make([]float64, sc.n)
		for j := 0; j < sc.n; j++ {
			xGot[j] = parseOracleFloat(t, fs[1+j], fmt.Sprintf("case %d x[%d]", i, j))
			if math.Abs(xGot[j]-sc.xTrue[j]) > 1e-11 {
				t.Fatalf("case %d (n=%d) x[%d]: got %.17g want %.17g", i, sc.n, j, xGot[j], sc.xTrue[j])
			}
		}
		goRes := 0.0
		for r := 0; r < sc.n; r++ {
			acc := 0.0
			for c := 0; c < sc.n; c++ {
				acc += sc.a[c*sc.n+r] * xGot[c]
			}
			if d := math.Abs(acc - sc.b[r]); d > goRes {
				goRes = d
			}
		}
		res := parseOracleFloat(t, fs[1+sc.n], fmt.Sprintf("case %d res", i))
		if res > 1e-11 || goRes > 1e-11 {
			t.Fatalf("case %d (n=%d) residual kern=%.3e go=%.3e > 1e-11", i, sc.n, res, goRes)
		}
	}

	// 3. 100 seeded quaternion rotations verified against Rodrigues' formula in Go.
	type quatCase struct {
		want [3]float64
	}
	var quatIn strings.Builder
	var quatCases []quatCase
	for tc := 0; tc < 100; tc++ {
		ax := rng.Float64()*2.0 - 1.0
		ay := rng.Float64()*2.0 - 1.0
		az := rng.Float64()*2.0 - 1.0
		norm := math.Sqrt(ax*ax + ay*ay + az*az)
		if norm < 0.1 {
			ax, ay, az, norm = 1.0, 0.0, 0.0, 1.0
		}
		ux, uy, uz := ax/norm, ay/norm, az/norm
		ang := (rng.Float64()*4.0 - 2.0) * math.Pi
		switch tc {
		case 98:
			ang = 1e16
		case 99:
			ang = -1e50
		}
		vx, vy, vz := rng.Float64()*10.0-5.0, rng.Float64()*10.0-5.0, rng.Float64()*10.0-5.0
		// Rodrigues: v' = v cos(a) + (u x v) sin(a) + u (u . v) (1 - cos(a))
		ca, sa := math.Cos(ang), math.Sin(ang)
		udv := ux*vx + uy*vy + uz*vz
		cx := uy*vz - uz*vy
		cy := uz*vx - ux*vz
		cz := ux*vy - uy*vx
		wx := vx*ca + cx*sa + ux*udv*(1.0-ca)
		wy := vy*ca + cy*sa + uy*udv*(1.0-ca)
		wz := vz*ca + cz*sa + uz*udv*(1.0-ca)
		fmt.Fprintf(&quatIn, "%.17g %.17g %.17g %.17g %.17g %.17g %.17g\n", ax, ay, az, ang, vx, vy, vz)
		quatCases = append(quatCases, quatCase{want: [3]float64{wx, wy, wz}})
	}
	quatLines := runDriver("quat", quatIn.String())
	if len(quatLines) != len(quatCases) {
		t.Fatalf("quat lines=%d want=%d", len(quatLines), len(quatCases))
	}
	for i, line := range quatLines {
		fs := strings.Fields(line)
		if len(fs) != 4 {
			t.Fatalf("quat case %d: unexpected line %q", i, line)
		}
		for k := 0; k < 3; k++ {
			got := parseOracleFloat(t, fs[k], fmt.Sprintf("quat case %d comp %d", i, k))
			if math.Abs(got-quatCases[i].want[k]) > 1e-12 {
				t.Fatalf("quat case %d comp %d: got %.17g want %.17g", i, k, got, quatCases[i].want[k])
			}
		}
		angErr := parseOracleFloat(t, fs[3], fmt.Sprintf("quat case %d ang_err", i))
		if angErr > 1e-12 {
			t.Fatalf("quat case %d mat3->quat angle err %.3e > 1e-12", i, angErr)
		}
	}
}
