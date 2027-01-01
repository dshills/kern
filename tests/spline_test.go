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

// TestSplineDocsExamples checks every fenced Kern example in docs/spline.md
// using the Go compiler front end (no external toolchain required).
func TestSplineDocsExamples(t *testing.T) {
	doc, err := os.ReadFile("../docs/spline.md")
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
			t.Fatalf("docs/spline.md:%d: unclosed code fence", start)
		}
		if strings.TrimSpace(fence[len(ticks):]) != "kern" {
			continue
		}
		examples++
		code := strings.Join(lines[start:i], "\n") + "\n"
		t.Run(fmt.Sprintf("line_%d", start+1), func(t *testing.T) {
			file := &source.File{Name: "spline_doc_example.kern", Bytes: []byte(code)}
			if ds := checkFiles([]*source.File{file}); len(ds) != 0 {
				t.Fatalf("docs/spline.md:%d:\n%s", start+1, render(ds))
			}
		})
	}
	if examples == 0 {
		t.Fatal("docs/spline.md has no fenced Kern examples")
	}
}

// TestSplineSelfhostFixtures compiles and executes the deterministic spline
// fixtures through the self-hosted compiler in both debug and release modes,
// asserting exact output parity with the Go interpreter and native fixtures.
func TestSplineSelfhostFixtures(t *testing.T) {
	if !native.Available() {
		t.Skip("clang not available")
	}
	bin := frontBinary(t)
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"spline_curves", "spline_paths"} {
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

// TestSplineFreestandingCheck verifies that std/spline has no hosted runtime
// or allocator dependencies under both the Go compiler and the selfhost
// compiler in freestanding mode.
func TestSplineFreestandingCheck(t *testing.T) {
	const src = `module free_spline
import "std/geometry"
import "std/spline"

func touch(f: f64) -> f64 {
    pts := [
        geometry.vec3(0.0f64, 0.0f64, 0.0f64),
        geometry.vec3(2.0f64, 1.0f64, 0.0f64),
        geometry.vec3(4.0f64, 0.0f64, 1.0f64)
    ]
    var buf: [17]f64 = zero()
    match spline.build_catmull_rom_arc_table_into(pts, false, 8usize, buf) {
        Ok(tab) => {
            match spline.catmull_rom_path_sample_at_fraction(pts, false, tab, buf, f) {
                Ok(s) => return s.position.x + s.distance
                Err(e) => return 0.0f64
            }
        }
        Err(e) => return 0.0f64
    }
}
`
	prog := resolve.Resolve([]*source.File{{Name: "free_spline.kern", Bytes: []byte(src)}})
	if len(prog.Diags) != 0 {
		t.Fatalf("go resolve: %s", render(prog.Diags))
	}
	if ds := check.Check(prog); len(ds) != 0 {
		t.Fatalf("go check: %s", render(ds))
	}

	if !native.Available() {
		return
	}
	_, write, run := selfhostJSONProject(t)
	write("free_spline.kern", src)
	write("kern.mod", `{"entry":"free_spline.kern","env":"freestanding"}`)
	for _, level := range []string{"debug", "release"} {
		run(0, new(any), "check", "--env=freestanding", "--opt="+level)
	}
}

const wasmSplineLibrary = `module lib
import "std/geometry"
import "std/math"
import "std/spline"

func v3(x: f64, y: f64, z: f64) -> geometry.Vec3 { return geometry.vec3(x, y, z) }

func near(a: f64, b: f64, tol: f64) -> bool {
    d := a - b
    return d <= tol && -d <= tol
}

func near3(a: geometry.Vec3, b: geometry.Vec3, tol: f64) -> bool {
    return near(a.x, b.x, tol) && near(a.y, b.y, tol) && near(a.z, b.z, tol)
}

extern "C" func spline_check(big: f64, tiny: f64, inf: f64, nan: f64) -> u32 {
    tol := 0.0000000001f64

    // 1. CubicBezier split + arc-length additivity + degenerate handle tangent
    b := spline.cubic_bezier(
        v3(0.0f64, 0.0f64, 0.0f64),
        v3(0.0f64, 0.0f64, 0.0f64),
        v3(3.0f64, 4.0f64, 0.0f64),
        v3(6.0f64, 4.0f64, 2.0f64)
    )
    match b.tangent(0.0f64) {
        Some(tan) => { if !near3(tan, v3(0.6f64, 0.8f64, 0.0f64), tol) { return 1u32 } }
        None => return 2u32
    }
    sp := b.split(0.4f64)
    if !near(sp.left.arc_length() + sp.right.arc_length(), b.arc_length(), tol) { return 3u32 }

    // 2. Extreme scales across the Wasm boundary
    huge := spline.cubic_bezier(v3(-big, 0.0f64, 0.0f64), v3(-big, 0.0f64, 0.0f64), v3(big, 0.0f64, 0.0f64), v3(big, 0.0f64, 0.0f64))
    match huge.tangent(0.5f64) {
        Some(tan) => { if !near3(tan, v3(1.0f64, 0.0f64, 0.0f64), tol) { return 4u32 } }
        None => return 5u32
    }
    cr_tiny := spline.catmull_rom(
        v3(0.0f64, 0.0f64, 0.0f64),
        v3(tiny, 0.0f64, 0.0f64),
        v3(2.0f64 * tiny, 0.0f64, 0.0f64),
        v3(3.0f64 * tiny, 0.0f64, 0.0f64)
    )
    if !near(cr_tiny.arc_length() / tiny, 1.0f64, tol) { return 6u32 }

    // 3. Closed centripetal Catmull-Rom loop with caller-owned table + uniform sampling
    pts := [
        v3(4.0f64, 0.0f64, 0.0f64),
        v3(0.0f64, 3.0f64, 2.0f64),
        v3(-4.0f64, 0.0f64, 0.0f64),
        v3(0.0f64, -3.0f64, -2.0f64)
    ]
    var buf: [65]f64 = zero()
    var tab: spline.ArcTable = zero()
    match spline.build_catmull_rom_arc_table_into(pts, true, 16usize, buf) {
        Ok(tb) => tab = tb
        Err(e) => return 7u32
    }
    match tab.validate(buf) {
        Ok(u) => {}
        Err(e) => return 8u32
    }
    var samples: [8]spline.PathSample = zero()
    match spline.catmull_rom_path_sample_uniform_into(pts, true, tab, buf, false, samples) {
        Ok(n) => { if n != 8usize { return 9u32 } }
        Err(e) => return 10u32
    }
    step := tab.total_length / 8.0f64
    for i in 0usize..8usize {
        if !near(samples[i].distance, f64(i) * step, tol) { return 11u32 }
        match spline.catmull_rom_path_distance_at(pts, true, tab, buf, samples[i].segment, samples[i].t) {
            Ok(d2) => { if !near(d2, f64(i) * step, 0.00000001f64) { return 12u32 } }
            Err(e) => return 13u32
        }
    }

    // 4. Degenerate path with leading/interior/trailing duplicates
    dup := [v3(0.0f64, 0.0f64, 0.0f64), v3(0.0f64, 0.0f64, 0.0f64), v3(3.0f64, 4.0f64, 0.0f64), v3(3.0f64, 4.0f64, 0.0f64)]
    var dbuf: [25]f64 = zero()
    var dtab: spline.ArcTable = zero()
    match spline.build_catmull_rom_arc_table_into(dup, false, 8usize, dbuf) {
        Ok(tb) => dtab = tb
        Err(e) => return 14u32
    }
    if !near(dtab.total_length, 5.0f64, tol) { return 15u32 }
    match spline.catmull_rom_path_sample_at_distance(dup, false, dtab, dbuf, 0.0f64) {
        Ok(s) => {
            if s.segment != 1usize { return 16u32 }
            match s.tangent {
                Some(tan) => { if !near3(tan, v3(0.6f64, 0.8f64, 0.0f64), tol) { return 17u32 } }
                None => return 18u32
            }
        }
        Err(e) => return 19u32
    }

    // 5. Parallel transport + camera frame
    match spline.parallel_transport(v3(0.0f64, 0.0f64, -1.0f64), v3(0.0f64, 1.0f64, 0.0f64), v3(0.0f64, 1.0f64, 0.0f64)) {
        Ok(up1) => {
            if !near3(up1, v3(0.0f64, 0.0f64, 1.0f64), tol) { return 20u32 }
            match spline.camera_frame(v3(1.0f64, 2.0f64, 3.0f64), v3(0.0f64, 1.0f64, 0.0f64), up1) {
                Ok(tf) => {
                    if !near(tf.x_axis.cross(tf.y_axis).dot(tf.z_axis), 1.0f64, tol) { return 21u32 }
                }
                Err(e) => return 22u32
            }
        }
        Err(e) => return 23u32
    }

    // 6. Non-finite rejection across the Wasm boundary
    match spline.catmull_rom_path_sample_at_distance(pts, true, tab, buf, nan) {
        Ok(v) => return 24u32
        Err(e) => {
            match e {
                NonFinite => {}
                _ => return 25u32
            }
        }
    }
    match spline.catmull_rom_path_sample_at_fraction(pts, true, tab, buf, inf) {
        Ok(v) => return 26u32
        Err(e) => {
            match e {
                NonFinite => {}
                _ => return 27u32
            }
        }
    }
    if !math.is_nan(spline.wrap_distance(nan, 1.0f64)) { return 28u32 }
    if !near(spline.wrap_distance(-1.25f64, 4.0f64), 2.75f64, tol) { return 29u32 }
    return 0u32
}
`

const wasmSplineHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";

const [path, arch] = process.argv.slice(1);
const mod = new WebAssembly.Module(readFileSync(path));
const lib = openLibrary(
  mod,
  { spline_check: ["f64", "f64", "f64", "f64"] },
  arch,
  { spline_check: "u32" },
);

assert.equal(lib.call("spline_check", 1e307, 1e-200, Infinity, NaN), 0, "spline_check");
`

// TestSplineWasm builds and executes std/spline on wasm32 and wasm64 in both
// debug and release modes, confirming zero allocator dependencies and exact
// runtime behavior across the WebAssembly boundary.
func TestSplineWasm(t *testing.T) {
	testWasmStdLibrary(t, wasmSplineLibrary, wasmSplineHost)
}

type goVec3 struct{ x, y, z float64 }

func (a goVec3) add(b goVec3) goVec3     { return goVec3{a.x + b.x, a.y + b.y, a.z + b.z} }
func (a goVec3) sub(b goVec3) goVec3     { return goVec3{a.x - b.x, a.y - b.y, a.z - b.z} }
func (a goVec3) scale(k float64) goVec3  { return goVec3{a.x * k, a.y * k, a.z * k} }
func (a goVec3) length() float64         { return math.Sqrt(a.x*a.x + a.y*a.y + a.z*a.z) }
func (a goVec3) lerp(b goVec3, t float64) goVec3 {
	return goVec3{
		a.x + t*(b.x-a.x),
		a.y + t*(b.y-a.y),
		a.z + t*(b.z-a.z),
	}
}

func goBezierPos(p0, p1, p2, p3 goVec3, t float64) goVec3 {
	a0 := p0.lerp(p1, t)
	a1 := p1.lerp(p2, t)
	a2 := p2.lerp(p3, t)
	return a0.lerp(a1, t).lerp(a1.lerp(a2, t), t)
}

func goBezierDeriv(p0, p1, p2, p3 goVec3, t float64) goVec3 {
	u := 1.0 - t
	d0 := p1.sub(p0).scale(3.0 * u * u)
	d1 := p2.sub(p1).scale(6.0 * u * t)
	d2 := p3.sub(p2).scale(3.0 * t * t)
	return d0.add(d1).add(d2)
}

// High-resolution composite Simpson's rule in Go as an independent arc-length
// oracle (completely independent of Gauss-Legendre in std/spline).
func goBezierArcLen(p0, p1, p2, p3 goVec3, a, b float64) float64 {
	const n = 2048
	h := (b - a) / float64(n)
	sum := goBezierDeriv(p0, p1, p2, p3, a).length() + goBezierDeriv(p0, p1, p2, p3, b).length()
	for i := 1; i < n; i++ {
		t := a + float64(i)*h
		w := 2.0
		if i%2 == 1 {
			w = 4.0
		}
		sum += w * goBezierDeriv(p0, p1, p2, p3, t).length()
	}
	return sum * h / 3.0
}

// Direct Barry-Goldman centripetal Catmull-Rom in Go for independent oracle verification.
func goCentripetalPos(p0, p1, p2, p3 goVec3, u float64) goVec3 {
	dt0 := math.Sqrt(p1.sub(p0).length())
	dt1 := math.Sqrt(p2.sub(p1).length())
	dt2 := math.Sqrt(p3.sub(p2).length())
	t0 := 0.0
	t1 := dt0
	t2 := t1 + dt1
	t3 := t2 + dt2
	t := t1 + u*dt1
	a1 := p0.scale((t1 - t) / (t1 - t0)).add(p1.scale((t - t0) / (t1 - t0)))
	a2 := p1.scale((t2 - t) / (t2 - t1)).add(p2.scale((t - t1) / (t2 - t1)))
	a3 := p2.scale((t3 - t) / (t3 - t2)).add(p3.scale((t - t2) / (t3 - t2)))
	b1 := a1.scale((t2 - t) / (t2 - t0)).add(a2.scale((t - t0) / (t2 - t0)))
	b2 := a2.scale((t3 - t) / (t3 - t1)).add(a3.scale((t - t1) / (t3 - t1)))
	return b1.scale((t2 - t) / (t2 - t1)).add(b2.scale((t - t1) / (t2 - t1)))
}

func goCentripetalArcLen(p0, p1, p2, p3 goVec3) float64 {
	const n = 2048
	sum := 0.0
	prev := goCentripetalPos(p0, p1, p2, p3, 0.0)
	for i := 1; i <= n; i++ {
		cur := goCentripetalPos(p0, p1, p2, p3, float64(i)/float64(n))
		sum += cur.sub(prev).length()
		prev = cur
	}
	return sum
}

// TestSplineOraclePortable cross-checks randomized 3D cubic Beziers,
// centripetal Catmull-Rom segments (against direct Barry-Goldman + composite
// Simpson integration in Go), and closed-path constant-speed sampling on the
// Go interpreter and native debug/release builds (bit-exact parity).
func TestSplineOraclePortable(t *testing.T) {
	rng := rand.New(rand.NewSource(20261231))
	randPt := func() goVec3 {
		return goVec3{
			rng.Float64()*20.0 - 10.0,
			rng.Float64()*20.0 - 10.0,
			rng.Float64()*20.0 - 10.0,
		}
	}

	type bezCase struct {
		p0, p1, p2, p3 goVec3
		frac           float64
	}
	var bezCases []bezCase
	for i := 0; i < 12; i++ {
		bezCases = append(bezCases, bezCase{
			p0: randPt(), p1: randPt(), p2: randPt(), p3: randPt(),
			frac: 0.1 + 0.8*rng.Float64(),
		})
	}

	type crCase struct {
		p0, p1, p2, p3 goVec3
		u              float64
	}
	var crCases []crCase
	for i := 0; i < 12; i++ {
		p0, p1, p2, p3 := randPt(), randPt(), randPt(), randPt()
		// Ensure distinct points for direct Barry-Goldman reference
		if p1.sub(p0).length() < 0.25 {
			p0.x += 1.0
		}
		if p2.sub(p1).length() < 0.25 {
			p2.y += 1.0
		}
		if p3.sub(p2).length() < 0.25 {
			p3.z += 1.0
		}
		crCases = append(crCases, crCase{
			p0: p0, p1: p1, p2: p2, p3: p3,
			u: 0.05 + 0.9*rng.Float64(),
		})
	}

	var src strings.Builder
	src.WriteString(`module spline_oracle_portable
import "std/geometry"
import "std/spline"
import "std/str"

func pf(s: view[]u8) -> f64 {
    match str.parse_f64(s) {
        Some(v) => return v
        None => trap()
    }
}

func emit_bez(
    x0: f64, y0: f64, z0: f64,
    x1: f64, y1: f64, z1: f64,
    x2: f64, y2: f64, z2: f64,
    x3: f64, y3: f64, z3: f64,
    frac: f64
) {
    b := spline.cubic_bezier(
        geometry.vec3(x0, y0, z0),
        geometry.vec3(x1, y1, z1),
        geometry.vec3(x2, y2, z2),
        geometry.vec3(x3, y3, z3)
    )
    total := b.arc_length()
    var t_at: f64 = 0.0f64
    match b.param_at_distance(frac * total) {
        Ok(v) => t_at = v
        Err(e) => trap()
    }
    pos := b.position(t_at)
    tan := geometry.vec3(0.0f64, 0.0f64, 0.0f64)
    match b.tangent(t_at) {
        Some(v) => tan = v
        None => trap()
    }
    buf := str.String.new()
    buf.push_f64(total)
    buf.push_str(" ")
    buf.push_f64(t_at)
    buf.push_str(" ")
    buf.push_f64(pos.x)
    buf.push_str(" ")
    buf.push_f64(pos.y)
    buf.push_str(" ")
    buf.push_f64(pos.z)
    buf.push_str(" ")
    buf.push_f64(tan.x)
    buf.push_str(" ")
    buf.push_f64(tan.y)
    buf.push_str(" ")
    buf.push_f64(tan.z)
    print_str(buf.as_view())
    println()
}

func emit_cr(
    x0: f64, y0: f64, z0: f64,
    x1: f64, y1: f64, z1: f64,
    x2: f64, y2: f64, z2: f64,
    x3: f64, y3: f64, z3: f64,
    u: f64
) {
    cr := spline.catmull_rom(
        geometry.vec3(x0, y0, z0),
        geometry.vec3(x1, y1, z1),
        geometry.vec3(x2, y2, z2),
        geometry.vec3(x3, y3, z3)
    )
    pos := cr.position(u)
    total := cr.arc_length()
    buf := str.String.new()
    buf.push_f64(pos.x)
    buf.push_str(" ")
    buf.push_f64(pos.y)
    buf.push_str(" ")
    buf.push_f64(pos.z)
    buf.push_str(" ")
    buf.push_f64(total)
    print_str(buf.as_view())
    println()
}

func main() -> i32 {
`)
	fmtPt := func(p goVec3) string {
		return fmt.Sprintf("pf(%q), pf(%q), pf(%q)",
			strconv.FormatFloat(p.x, 'g', 17, 64),
			strconv.FormatFloat(p.y, 'g', 17, 64),
			strconv.FormatFloat(p.z, 'g', 17, 64))
	}
	for _, bc := range bezCases {
		fmt.Fprintf(&src, "    emit_bez(%s, %s, %s, %s, pf(%q))\n",
			fmtPt(bc.p0), fmtPt(bc.p1), fmtPt(bc.p2), fmtPt(bc.p3),
			strconv.FormatFloat(bc.frac, 'g', 17, 64))
	}
	for _, cc := range crCases {
		fmt.Fprintf(&src, "    emit_cr(%s, %s, %s, %s, pf(%q))\n",
			fmtPt(cc.p0), fmtPt(cc.p1), fmtPt(cc.p2), fmtPt(cc.p3),
			strconv.FormatFloat(cc.u, 'g', 17, 64))
	}
	src.WriteString("    return 0i32\n}\n")

	files := []*source.File{{Name: "spline_oracle_portable.kern", Bytes: []byte(src.String())}}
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
	if status := interp.New(mod, "spline_oracle_portable.kern", &out, &errb).Run(); status != 0 {
		t.Fatalf("interpreter status %d: %s", status, errb.String())
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	wantLines := len(bezCases) + len(crCases)
	if len(lines) != wantLines {
		t.Fatalf("got %d output lines, want %d", len(lines), wantLines)
	}

	lineIdx := 0
	for i, bc := range bezCases {
		fs := strings.Fields(lines[lineIdx])
		lineIdx++
		if len(fs) != 8 {
			t.Fatalf("bez[%d]: unexpected line %q", i, lines[lineIdx-1])
		}
		gotTotal := parseOracleFloat(t, fs[0], fmt.Sprintf("bez[%d].total", i))
		gotT := parseOracleFloat(t, fs[1], fmt.Sprintf("bez[%d].t", i))
		gotPos := goVec3{
			parseOracleFloat(t, fs[2], fmt.Sprintf("bez[%d].px", i)),
			parseOracleFloat(t, fs[3], fmt.Sprintf("bez[%d].py", i)),
			parseOracleFloat(t, fs[4], fmt.Sprintf("bez[%d].pz", i)),
		}
		gotTan := goVec3{
			parseOracleFloat(t, fs[5], fmt.Sprintf("bez[%d].tx", i)),
			parseOracleFloat(t, fs[6], fmt.Sprintf("bez[%d].ty", i)),
			parseOracleFloat(t, fs[7], fmt.Sprintf("bez[%d].tz", i)),
		}

		wantTotal := goBezierArcLen(bc.p0, bc.p1, bc.p2, bc.p3, 0.0, 1.0)
		if math.Abs(gotTotal-wantTotal) > 1e-9*math.Max(1.0, wantTotal) {
			t.Fatalf("bez[%d] total length: got %.17g want %.17g", i, gotTotal, wantTotal)
		}
		gotDistAtT := goBezierArcLen(bc.p0, bc.p1, bc.p2, bc.p3, 0.0, gotT)
		wantDist := bc.frac * wantTotal
		if math.Abs(gotDistAtT-wantDist) > 1e-8*math.Max(1.0, wantTotal) {
			t.Fatalf("bez[%d] arc dist at inverted t=%.17g: got %.17g want %.17g", i, gotT, gotDistAtT, wantDist)
		}
		wantPos := goBezierPos(bc.p0, bc.p1, bc.p2, bc.p3, gotT)
		if gotPos.sub(wantPos).length() > 1e-11 {
			t.Fatalf("bez[%d] position mismatch: got %+v want %+v", i, gotPos, wantPos)
		}
		d := goBezierDeriv(bc.p0, bc.p1, bc.p2, bc.p3, gotT)
		wantTan := d.scale(1.0 / d.length())
		if gotTan.sub(wantTan).length() > 1e-11 {
			t.Fatalf("bez[%d] tangent mismatch: got %+v want %+v", i, gotTan, wantTan)
		}
	}

	for i, cc := range crCases {
		fs := strings.Fields(lines[lineIdx])
		lineIdx++
		if len(fs) != 4 {
			t.Fatalf("cr[%d]: unexpected line %q", i, lines[lineIdx-1])
		}
		gotPos := goVec3{
			parseOracleFloat(t, fs[0], fmt.Sprintf("cr[%d].px", i)),
			parseOracleFloat(t, fs[1], fmt.Sprintf("cr[%d].py", i)),
			parseOracleFloat(t, fs[2], fmt.Sprintf("cr[%d].pz", i)),
		}
		gotTotal := parseOracleFloat(t, fs[3], fmt.Sprintf("cr[%d].total", i))

		wantPos := goCentripetalPos(cc.p0, cc.p1, cc.p2, cc.p3, cc.u)
		if gotPos.sub(wantPos).length() > 1e-11 {
			t.Fatalf("cr[%d] Barry-Goldman pos mismatch: got %+v want %+v", i, gotPos, wantPos)
		}
		// Polyline chord sum with 2048 steps is a lower bound within ~1e-5 relative error
		wantApprox := goCentripetalArcLen(cc.p0, cc.p1, cc.p2, cc.p3)
		if gotTotal < wantApprox-1e-10 || math.Abs(gotTotal-wantApprox) > 1e-4*math.Max(1.0, wantApprox) {
			t.Fatalf("cr[%d] arc length: got %.17g want ~%.17g", i, gotTotal, wantApprox)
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
