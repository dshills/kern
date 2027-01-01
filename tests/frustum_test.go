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

// TestFrustumDocsExamples checks every fenced Kern example in docs/frustum.md
// using the Go compiler front end (no external toolchain required).
func TestFrustumDocsExamples(t *testing.T) {
	doc, err := os.ReadFile("../docs/frustum.md")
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
			t.Fatalf("docs/frustum.md:%d: unclosed code fence", start)
		}
		if strings.TrimSpace(fence[len(ticks):]) != "kern" {
			continue
		}
		examples++
		code := strings.Join(lines[start:i], "\n") + "\n"
		t.Run(fmt.Sprintf("line_%d", start+1), func(t *testing.T) {
			file := &source.File{Name: "frustum_doc_example.kern", Bytes: []byte(code)}
			if ds := checkFiles([]*source.File{file}); len(ds) != 0 {
				t.Fatalf("docs/frustum.md:%d:\n%s", start+1, render(ds))
			}
		})
	}
	if examples == 0 {
		t.Fatal("docs/frustum.md has no fenced Kern examples")
	}
}

// TestFrustumSelfhostFixtures compiles and executes the deterministic frustum
// fixtures through the self-hosted compiler in both debug and release modes,
// asserting exact output parity with the Go interpreter and native fixtures.
func TestFrustumSelfhostFixtures(t *testing.T) {
	if !native.Available() {
		t.Skip("clang not available")
	}
	bin := frontBinary(t)
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"frustum_extract", "frustum_classify"} {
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

// TestFrustumFreestandingCheck verifies that std/frustum has no hosted runtime
// or allocator dependencies under both the Go compiler and the selfhost
// compiler in freestanding mode.
func TestFrustumFreestandingCheck(t *testing.T) {
	const src = `module free_frustum
import "std/frustum"
import "std/geometry"
import "std/linalg"
import "std/spatial"

func cull_check(x: f64, y: f64, z: f64, r: f64) -> u32 {
    match frustum.Frustum.from_matrix_webgpu(linalg.Mat4.identity()) {
        Ok(f) => {
            s := frustum.sphere(geometry.vec3(x, y, z), r)
            b := spatial.Aabb {
                min: geometry.vec3(x - r, y - r, z - r),
                max: geometry.vec3(x + r, y + r, z + r)
            }
            var mask: u32 = 0u32
            if f.intersects_sphere(s) { mask = mask | 1u32 }
            if f.intersects_aabb(b) { mask = mask | 2u32 }
            return mask
        }
        Err(e) => return 0u32
    }
}
`
	prog := resolve.Resolve([]*source.File{{Name: "free_frustum.kern", Bytes: []byte(src)}})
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
	write("free_frustum.kern", src)
	write("kern.mod", `{"entry":"free_frustum.kern","env":"freestanding"}`)
	for _, level := range []string{"debug", "release"} {
		run(0, new(any), "check", "--env=freestanding", "--opt="+level)
	}
}

const wasmFrustumLibrary = `module lib
import "std/frustum"
import "std/geometry"
import "std/linalg"
import "std/math"
import "std/spatial"

func near(a: f64, b: f64, tol: f64) -> bool {
    d := a - b
    return d <= tol && -d <= tol
}

func rel_code(r: frustum.Relation) -> u32 {
    match r {
        Outside => return 0u32
        Intersects => return 1u32
        Inside => return 2u32
    }
}

extern "C" func frustum_classify_box_mode(
    webgpu: u32,
    min_x: f64, min_y: f64, min_z: f64,
    max_x: f64, max_y: f64, max_z: f64
) -> u32 {
    var depth: frustum.DepthRange = frustum.DepthRange.NegOneToOne
    if webgpu != 0u32 { depth = frustum.DepthRange.ZeroToOne }
    match frustum.Frustum.from_matrix(linalg.Mat4.identity(), depth) {
        Ok(f) => {
            b := spatial.Aabb {
                min: geometry.vec3(min_x, min_y, min_z),
                max: geometry.vec3(max_x, max_y, max_z)
            }
            return rel_code(f.classify_aabb(b))
        }
        Err(e) => return 99u32
    }
}

extern "C" func frustum_check(big: f64, tiny: f64, huge: f64, inf: f64, nan: f64) -> u32 {
    tol := 0.000000001f64
    var view_mat: linalg.Mat4 = linalg.Mat4.identity()
    match linalg.Mat4.look_at(
        geometry.vec3(3.0f64, 2.0f64, 8.0f64),
        geometry.vec3(0.0f64, 0.0f64, 0.0f64),
        geometry.vec3(0.0f64, 1.0f64, 0.0f64)
    ) {
        Ok(v) => view_mat = v
        Err(e) => return 1u32
    }
    var p_no: linalg.Mat4 = linalg.Mat4.identity()
    var p_zo: linalg.Mat4 = linalg.Mat4.identity()
    match linalg.Mat4.perspective_no(0.35f64 * math.pi, 1.5f64, 0.5f64, 100.0f64) {
        Ok(p) => p_no = p
        Err(e) => return 2u32
    }
    match linalg.Mat4.perspective_zo(0.35f64 * math.pi, 1.5f64, 0.5f64, 100.0f64) {
        Ok(p) => p_zo = p
        Err(e) => return 3u32
    }

    var f_gl: frustum.Frustum = zero()
    var f_gpu: frustum.Frustum = zero()
    match frustum.Frustum.from_matrix_webgl(p_no.mul(view_mat)) {
        Ok(f) => f_gl = f
        Err(e) => return 4u32
    }
    match frustum.Frustum.from_matrix_webgpu(p_zo.mul(view_mat)) {
        Ok(f) => f_gpu = f
        Err(e) => return 5u32
    }
    for i in 0usize..6usize {
        if f_gl.planes[i].normal.subtract(f_gpu.planes[i].normal).length() > tol { return 6u32 }
        if !near(f_gl.planes[i].distance, f_gpu.planes[i].distance, tol) { return 7u32 }
    }

    // Extreme scale invariance on Wasm.
    match frustum.Frustum.from_matrix_webgpu(p_zo.mul(view_mat).scale(big)) {
        Ok(fb) => {
            if fb.near().normal.subtract(f_gpu.near().normal).length() > tol { return 8u32 }
        }
        Err(e) => return 9u32
    }
    match frustum.Frustum.from_matrix_webgpu(p_zo.mul(view_mat).scale(tiny)) {
        Ok(ft) => {
            if ft.near().normal.subtract(f_gpu.near().normal).length() > tol { return 10u32 }
        }
        Err(e) => return 11u32
    }

    // Sphere and AABB classification at origin (inside), behind camera (outside), huge (intersects).
    if rel_code(f_gpu.classify_sphere(frustum.sphere(geometry.vec3(0.0f64, 0.0f64, 0.0f64), 1.0f64))) != 2u32 { return 12u32 }
    if rel_code(f_gpu.classify_sphere(frustum.sphere(geometry.vec3(6.0f64, 4.0f64, 16.0f64), 1.0f64))) != 0u32 { return 13u32 }
    if rel_code(f_gpu.classify_aabb(spatial.Aabb { min: geometry.vec3(-huge, -huge, -huge), max: geometry.vec3(huge, huge, huge) })) != 1u32 { return 14u32 }

    // Invalid volumes and non-finite inputs never classify as visible.
    if f_gpu.intersects_sphere(frustum.sphere(geometry.vec3(0.0f64, 0.0f64, 0.0f64), -0.5f64)) { return 15u32 }
    if f_gpu.intersects_sphere(frustum.sphere(geometry.vec3(nan, 0.0f64, 0.0f64), 1.0f64)) { return 16u32 }
    if f_gpu.intersects_aabb(spatial.Aabb { min: geometry.vec3(1.0f64, 0.0f64, 0.0f64), max: geometry.vec3(-1.0f64, 1.0f64, 1.0f64) }) { return 17u32 }
    if f_gpu.intersects_aabb(spatial.Aabb { min: geometry.vec3(-1.0f64, -1.0f64, -inf), max: geometry.vec3(1.0f64, 1.0f64, 1.0f64) }) { return 18u32 }

    // Corners and bounds succeed and enclose the target point.
    match f_gpu.bounds() {
        Ok(bb) => {
            if !bb.contains(geometry.vec3(0.0f64, 0.0f64, 0.0f64)) { return 19u32 }
        }
        Err(e) => return 20u32
    }

    // Degenerate / non-finite matrices return Err.
    match frustum.Frustum.from_matrix_webgpu(linalg.Mat4.zero()) {
        Ok(f) => return 21u32
        Err(e) => {
            match e {
                Degenerate => {}
                _ => return 22u32
            }
        }
    }
    var m_nan: linalg.Mat4 = linalg.Mat4.identity()
    m_nan.m[0usize] = nan
    match frustum.Frustum.from_matrix_webgl(m_nan) {
        Ok(f) => return 23u32
        Err(e) => {
            match e {
                NonFinite => {}
                _ => return 24u32
            }
        }
    }
    return 0u32
}
`

const wasmFrustumHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";

const [path, arch] = process.argv.slice(1);
const mod = new WebAssembly.Module(readFileSync(path));
const lib = openLibrary(
  mod,
  {
    frustum_classify_box_mode: ["u32", "f64", "f64", "f64", "f64", "f64", "f64"],
    frustum_check: ["f64", "f64", "f64", "f64", "f64"],
  },
  arch,
  {
    frustum_classify_box_mode: "u32",
    frustum_check: "u32",
  },
);

assert.equal(lib.call("frustum_check", 1e200, 1e-200, 1.5e308, Infinity, NaN), 0, "frustum_check");
// Box in z in [-0.75, -0.25]: Inside WebGL [-1, 1], Outside WebGPU [0, 1].
assert.equal(lib.call("frustum_classify_box_mode", 0, -0.5, -0.5, -0.75, 0.5, 0.5, -0.25), 2, "webgl inside");
assert.equal(lib.call("frustum_classify_box_mode", 1, -0.5, -0.5, -0.75, 0.5, 0.5, -0.25), 0, "webgpu outside");
// Box in z in [-0.25, 0.25]: Inside WebGL, Intersects WebGPU (straddles z = 0).
assert.equal(lib.call("frustum_classify_box_mode", 0, -0.5, -0.5, -0.25, 0.5, 0.5, 0.25), 2, "webgl straddle");
assert.equal(lib.call("frustum_classify_box_mode", 1, -0.5, -0.5, -0.25, 0.5, 0.5, 0.25), 1, "webgpu straddle");
// Box touching z = 0 from outside in WebGPU: Intersects (closed).
assert.equal(lib.call("frustum_classify_box_mode", 1, -0.5, -0.5, -0.5, 0.5, 0.5, 0.0), 1, "webgpu touch");
// Swapped or NaN box: Outside (0).
assert.equal(lib.call("frustum_classify_box_mode", 1, 0.5, -0.5, 0.2, -0.5, 0.5, 0.8), 0, "swapped box");
assert.equal(lib.call("frustum_classify_box_mode", 1, NaN, -0.5, 0.2, 0.5, 0.5, 0.8), 0, "nan box");
`

// TestFrustumWasm builds and executes std/frustum on wasm32 and wasm64 in both
// debug and release modes, confirming zero allocator dependencies and exact
// runtime behavior across the WebAssembly boundary.
func TestFrustumWasm(t *testing.T) {
	testWasmStdLibrary(t, wasmFrustumLibrary, wasmFrustumHost)
}

// ---- Independent Go Reference Oracle ----

type frustumVec3 struct{ x, y, z float64 }

func (a frustumVec3) add(b frustumVec3) frustumVec3 {
	return frustumVec3{a.x + b.x, a.y + b.y, a.z + b.z}
}
func (a frustumVec3) sub(b frustumVec3) frustumVec3 {
	return frustumVec3{a.x - b.x, a.y - b.y, a.z - b.z}
}
func (a frustumVec3) scale(k float64) frustumVec3 {
	return frustumVec3{a.x * k, a.y * k, a.z * k}
}
func (a frustumVec3) dot(b frustumVec3) float64 { return a.x*b.x + a.y*b.y + a.z*b.z }
func (a frustumVec3) cross(b frustumVec3) frustumVec3 {
	return frustumVec3{
		a.y*b.z - a.z*b.y,
		a.z*b.x - a.x*b.z,
		a.x*b.y - a.y*b.x,
	}
}
func (a frustumVec3) norm() float64     { return math.Sqrt(a.dot(a)) }
func (a frustumVec3) unit() frustumVec3 { return a.scale(1.0 / a.norm()) }

type goPlane struct {
	n frustumVec3
	d float64
}

func (p goPlane) signedDist(q frustumVec3) float64 { return p.n.dot(q) + p.d }

// goPlaneFrom3Points builds a unit plane through a, b, c oriented so that
// interior lies on the positive side (signedDist(interior) > 0).
func goPlaneFrom3Points(a, b, c, interior frustumVec3) goPlane {
	n := b.sub(a).cross(c.sub(a)).unit()
	d := -n.dot(a)
	if n.dot(interior)+d < 0 {
		n = n.scale(-1)
		d = -d
	}
	return goPlane{n: n, d: d}
}

type goMat4 [16]float64 // column-major

func goMulMat4(a, b goMat4) goMat4 {
	var out goMat4
	for c := 0; c < 4; c++ {
		for r := 0; r < 4; r++ {
			out[c*4+r] = a[r]*b[c*4] + a[4+r]*b[c*4+1] + a[8+r]*b[c*4+2] + a[12+r]*b[c*4+3]
		}
	}
	return out
}

func goMulPoint4(m goMat4, p frustumVec3) (cx, cy, cz, cw float64) {
	cx = m[0]*p.x + m[4]*p.y + m[8]*p.z + m[12]
	cy = m[1]*p.x + m[5]*p.y + m[9]*p.z + m[13]
	cz = m[2]*p.x + m[6]*p.y + m[10]*p.z + m[14]
	cw = m[3]*p.x + m[7]*p.y + m[11]*p.z + m[15]
	return
}

func goLookAt(eye, target, up frustumVec3) (mat goMat4, right, trueUp, fwd frustumVec3) {
	fwd = target.sub(eye).unit()
	right = fwd.cross(up.unit()).unit()
	trueUp = right.cross(fwd)
	mat = goMat4{
		right.x, trueUp.x, -fwd.x, 0,
		right.y, trueUp.y, -fwd.y, 0,
		right.z, trueUp.z, -fwd.z, 0,
		-right.dot(eye), -trueUp.dot(eye), fwd.dot(eye), 1,
	}
	return
}

// goClipPointInside tests p directly against clip-space inequalities without
// using extracted planes: cw > 0, -cw <= cx <= cw, -cw <= cy <= cw,
// zMin*cw <= cz <= cw. Returns (insideClosed, strictlyInsideWithMargin).
func goClipPointInside(m goMat4, p frustumVec3, webgpu bool, margin float64) (bool, bool) {
	cx, cy, cz, cw := goMulPoint4(m, p)
	if cw <= 0 {
		return false, false
	}
	zMin := -cw
	if webgpu {
		zMin = 0
	}
	closed := cx >= -cw && cx <= cw && cy >= -cw && cy <= cw && cz >= zMin && cz <= cw
	strict := cw > margin &&
		cx > -cw+margin && cx < cw-margin &&
		cy > -cw+margin && cy < cw-margin &&
		cz > zMin+margin && cz < cw-margin
	return closed, strict
}

// goClassifySphereRef independently classifies a sphere against the 6 geometric
// planes built from corner cross products, also returning the minimum margin to
// any decision boundary so near-tie cases can be identified.
func goClassifySphereRef(planes [6]goPlane, c frustumVec3, r float64) (rel int, minMargin float64) {
	allIn := true
	minMargin = math.Inf(1)
	for _, p := range planes {
		d := p.signedDist(c)
		mOut := math.Abs(d + r)
		mIn := math.Abs(d - r)
		if mOut < minMargin {
			minMargin = mOut
		}
		if mIn < minMargin {
			minMargin = mIn
		}
		if d < -r {
			return 0, mOut
		}
		if d < r {
			allIn = false
		}
	}
	if allIn {
		return 2, minMargin
	}
	return 1, minMargin
}

// goClassifyAABBRef independently classifies an AABB by directly evaluating all
// 8 box corners against each geometric plane (independent of P/N-vertex code).
func goClassifyAABBRef(planes [6]goPlane, lo, hi frustumVec3) (rel int, minMargin float64) {
	corners := [8]frustumVec3{
		{lo.x, lo.y, lo.z}, {hi.x, lo.y, lo.z}, {lo.x, hi.y, lo.z}, {hi.x, hi.y, lo.z},
		{lo.x, lo.y, hi.z}, {hi.x, lo.y, hi.z}, {lo.x, hi.y, hi.z}, {hi.x, hi.y, hi.z},
	}
	allIn := true
	minMargin = math.Inf(1)
	for _, p := range planes {
		maxD := math.Inf(-1)
		minD := math.Inf(1)
		for _, q := range corners {
			d := p.signedDist(q)
			if d > maxD {
				maxD = d
			}
			if d < minD {
				minD = d
			}
		}
		if math.Abs(maxD) < minMargin {
			minMargin = math.Abs(maxD)
		}
		if math.Abs(minD) < minMargin {
			minMargin = math.Abs(minD)
		}
		if maxD < 0 {
			return 0, math.Abs(maxD)
		}
		if minD < 0 {
			allIn = false
		}
	}
	if allIn {
		return 2, minMargin
	}
	return 1, minMargin
}

// TestFrustumOracleIndependent cross-checks std/frustum plane extraction,
// corner solving, and conservative point/sphere/AABB classification against an
// independent Go geometric reference across WebGL and WebGPU perspective,
// orthographic, off-center, and reversed-Z clip matrices. Runs on the pure-Go
// interpreter and verifies bit-exact native debug and release parity when
// clang is available.
func TestFrustumOracleIndependent(t *testing.T) {
	rng := rand.New(rand.NewSource(20261231))

	type cameraSpec struct {
		name      string
		webgpu    bool
		reversedZ bool
		clip      goMat4
		corners   [8]frustumVec3 // geometric corners directly from camera basis
		planes    [6]goPlane     // geometric planes directly from corner cross products
	}

	buildGeomPlanes := func(cs [8]frustumVec3, reversedZ bool) [6]goPlane {
		// Center of the frustum is strictly interior.
		var center frustumVec3
		for _, c := range cs {
			center = center.add(c)
		}
		center = center.scale(0.125)
		// Corner order: 0:nbl 1:nbr 2:ntr 3:ntl 4:fbl 5:fbr 6:ftr 7:ftl
		pLeft := goPlaneFrom3Points(cs[0], cs[3], cs[4], center)
		pRight := goPlaneFrom3Points(cs[1], cs[2], cs[5], center)
		pBottom := goPlaneFrom3Points(cs[0], cs[1], cs[4], center)
		pTop := goPlaneFrom3Points(cs[3], cs[2], cs[7], center)
		pNear := goPlaneFrom3Points(cs[0], cs[1], cs[2], center)
		pFar := goPlaneFrom3Points(cs[4], cs[5], cs[6], center)
		if reversedZ {
			pNear, pFar = pFar, pNear
		}
		return [6]goPlane{pLeft, pRight, pBottom, pTop, pNear, pFar}
	}

	var specs []cameraSpec

	// 1. Six random perspective cameras: 3 WebGL, 3 WebGPU (including reversed-Z).
	for i := 0; i < 6; i++ {
		eye := frustumVec3{rng.Float64()*12 - 6, rng.Float64()*12 - 6, rng.Float64()*12 - 6}
		dir := frustumVec3{rng.Float64()*2 - 1, rng.Float64()*1.2 - 0.6, rng.Float64()*2 - 1}
		if dir.norm() < 0.2 {
			dir = frustumVec3{0, 0, -1}
		}
		target := eye.add(dir.unit().scale(5.0))
		up := frustumVec3{rng.Float64()*0.3 - 0.15, 1.0, rng.Float64()*0.3 - 0.15}
		vMat, right, trueUp, fwd := goLookAt(eye, target, up)

		fov := (0.25 + rng.Float64()*0.35) * math.Pi
		aspect := 0.8 + rng.Float64()*1.4
		nearD := 0.5 + rng.Float64()*1.5
		farD := nearD + 10.0 + rng.Float64()*40.0
		webgpu := i >= 3
		revZ := i == 5

		f := 1.0 / math.Tan(0.5*fov)
		var pMat goMat4
		if !webgpu {
			pMat = goMat4{
				f / aspect, 0, 0, 0,
				0, f, 0, 0,
				0, 0, (farD + nearD) / (nearD - farD), -1,
				0, 0, (2 * farD * nearD) / (nearD - farD), 0,
			}
		} else if !revZ {
			pMat = goMat4{
				f / aspect, 0, 0, 0,
				0, f, 0, 0,
				0, 0, farD / (nearD - farD), -1,
				0, 0, (farD * nearD) / (nearD - farD), 0,
			}
		} else {
			pMat = goMat4{
				f / aspect, 0, 0, 0,
				0, f, 0, 0,
				0, 0, nearD / (farD - nearD), -1,
				0, 0, (farD * nearD) / (farD - nearD), 0,
			}
		}

		// Independent geometric corners from camera basis (zero Gribb-Hartmann).
		hn := nearD * math.Tan(0.5*fov)
		wn := hn * aspect
		hf := farD * math.Tan(0.5*fov)
		wf := hf * aspect
		nc := eye.add(fwd.scale(nearD))
		fc := eye.add(fwd.scale(farD))
		cs := [8]frustumVec3{
			nc.sub(right.scale(wn)).sub(trueUp.scale(hn)),
			nc.add(right.scale(wn)).sub(trueUp.scale(hn)),
			nc.add(right.scale(wn)).add(trueUp.scale(hn)),
			nc.sub(right.scale(wn)).add(trueUp.scale(hn)),
			fc.sub(right.scale(wf)).sub(trueUp.scale(hf)),
			fc.add(right.scale(wf)).sub(trueUp.scale(hf)),
			fc.add(right.scale(wf)).add(trueUp.scale(hf)),
			fc.sub(right.scale(wf)).add(trueUp.scale(hf)),
		}
		specs = append(specs, cameraSpec{
			name:      fmt.Sprintf("persp_%d_gpu_%v_rev_%v", i, webgpu, revZ),
			webgpu:    webgpu,
			reversedZ: revZ,
			clip:      goMulMat4(pMat, vMat),
			corners:   cs,
			planes:    buildGeomPlanes(cs, revZ),
		})
	}

	// 2. Two orthographic cameras (one WebGL, one WebGPU) + one off-center perspective.
	for i := 0; i < 2; i++ {
		eye := frustumVec3{float64(i)*4 - 2, 3.0, 7.0}
		target := frustumVec3{-1.0, 0.5, -2.0}
		vMat, right, trueUp, fwd := goLookAt(eye, target, frustumVec3{0.1, 1.0, 0.0})
		l, r, b, top, n, far := -6.0, 9.0, -4.0, 7.0, 1.0, 35.0
		webgpu := i == 1
		var pMat goMat4
		if !webgpu {
			pMat = goMat4{
				2 / (r - l), 0, 0, 0,
				0, 2 / (top - b), 0, 0,
				0, 0, -2 / (far - n), 0,
				-(r + l) / (r - l), -(top + b) / (top - b), -(far + n) / (far - n), 1,
			}
		} else {
			pMat = goMat4{
				2 / (r - l), 0, 0, 0,
				0, 2 / (top - b), 0, 0,
				0, 0, -1 / (far - n), 0,
				-(r + l) / (r - l), -(top + b) / (top - b), -n / (far - n), 1,
			}
		}
		nc := eye.add(fwd.scale(n))
		fc := eye.add(fwd.scale(far))
		cs := [8]frustumVec3{
			nc.add(right.scale(l)).add(trueUp.scale(b)),
			nc.add(right.scale(r)).add(trueUp.scale(b)),
			nc.add(right.scale(r)).add(trueUp.scale(top)),
			nc.add(right.scale(l)).add(trueUp.scale(top)),
			fc.add(right.scale(l)).add(trueUp.scale(b)),
			fc.add(right.scale(r)).add(trueUp.scale(b)),
			fc.add(right.scale(r)).add(trueUp.scale(top)),
			fc.add(right.scale(l)).add(trueUp.scale(top)),
		}
		specs = append(specs, cameraSpec{
			name:    fmt.Sprintf("ortho_%d_gpu_%v", i, webgpu),
			webgpu:  webgpu,
			clip:    goMulMat4(pMat, vMat),
			corners: cs,
			planes:  buildGeomPlanes(cs, false),
		})
	}

	// Off-center perspective (WebGPU).
	{
		eye := frustumVec3{-2.0, 1.5, 5.0}
		target := frustumVec3{2.0, -1.0, -4.0}
		vMat, right, trueUp, fwd := goLookAt(eye, target, frustumVec3{0.0, 1.0, 0.2})
		l, r, b, top, n, far := -0.5, 2.5, -1.5, 0.75, 1.5, 30.0
		pMat := goMat4{
			2 * n / (r - l), 0, 0, 0,
			0, 2 * n / (top - b), 0, 0,
			(r + l) / (r - l), (top + b) / (top - b), -far / (far - n), -1,
			0, 0, -(far * n) / (far - n), 0,
		}
		scale := far / n
		nc := eye.add(fwd.scale(n))
		fc := eye.add(fwd.scale(far))
		cs := [8]frustumVec3{
			nc.add(right.scale(l)).add(trueUp.scale(b)),
			nc.add(right.scale(r)).add(trueUp.scale(b)),
			nc.add(right.scale(r)).add(trueUp.scale(top)),
			nc.add(right.scale(l)).add(trueUp.scale(top)),
			fc.add(right.scale(l * scale)).add(trueUp.scale(b * scale)),
			fc.add(right.scale(r * scale)).add(trueUp.scale(b * scale)),
			fc.add(right.scale(r * scale)).add(trueUp.scale(top * scale)),
			fc.add(right.scale(l * scale)).add(trueUp.scale(top * scale)),
		}
		specs = append(specs, cameraSpec{
			name:    "offcenter_webgpu",
			webgpu:  true,
			clip:    goMulMat4(pMat, vMat),
			corners: cs,
			planes:  buildGeomPlanes(cs, false),
		})
	}

	// Generate deterministic test queries (points, spheres, AABBs) per camera.
	const queriesPerCam = 40
	type sphereQuery struct {
		c frustumVec3
		r float64
	}
	type aabbQuery struct {
		lo, hi frustumVec3
	}
	type camQueries struct {
		pts     []frustumVec3
		spheres []sphereQuery
		boxes   []aabbQuery
	}
	allQueries := make([]camQueries, len(specs))
	for ci, sp := range specs {
		// Compute frustum center and bounding span to place queries inside, near boundary, and outside.
		var mid frustumVec3
		for _, c := range sp.corners {
			mid = mid.add(c)
		}
		mid = mid.scale(0.125)
		span := sp.corners[4].sub(sp.corners[2]).norm() * 0.6
		if span < 5.0 {
			span = 5.0
		}
		var q camQueries
		for k := 0; k < queriesPerCam; k++ {
			p := frustumVec3{
				mid.x + (rng.Float64()*2-1)*span,
				mid.y + (rng.Float64()*2-1)*span,
				mid.z + (rng.Float64()*2-1)*span,
			}
			q.pts = append(q.pts, p)
			r := rng.Float64() * span * 0.35
			if k == 0 {
				r = 0.0
			}
			q.spheres = append(q.spheres, sphereQuery{c: p, r: r})
			hx := rng.Float64() * span * 0.3
			hy := rng.Float64() * span * 0.3
			hz := rng.Float64() * span * 0.3
			if k == 0 {
				hx, hy, hz = 0, 0, 0
			}
			q.boxes = append(q.boxes, aabbQuery{
				lo: frustumVec3{p.x - hx, p.y - hy, p.z - hz},
				hi: frustumVec3{p.x + hx, p.y + hy, p.z + hz},
			})
		}
		allQueries[ci] = q
	}

	// Build a standalone Kern program that extracts each frustum, emits planes,
	// corners, and query classifications, and run it in the interpreter + native.
	var src strings.Builder
	src.WriteString(`module frustum_oracle
import "std/frustum"
import "std/geometry"
import "std/linalg"
import "std/spatial"
import "std/str"

func pf(s: view[]u8) -> f64 {
    match str.parse_f64(s) {
        Some(v) => return v
        None => trap()
    }
}

func rel_u32(r: frustum.Relation) -> u32 {
    match r {
        Outside => return 0u32
        Intersects => return 1u32
        Inside => return 2u32
    }
}

func emit_f64_row(vals: view[]f64) {
    buf := str.String.new()
    for i in 0usize..len(vals) {
        if i > 0usize { buf.push_str(" ") }
        buf.push_f64(vals[i])
    }
    print_str(buf.as_view())
    println()
}

func run_cam(m_vals: view[]f64, webgpu: bool, pts: view[]f64, sph: view[]f64, boxes: view[]f64, nq: usize) {
    var arr: [16]f64 = zero()
    for i in 0usize..16usize { arr[i] = m_vals[i] }
    clip := linalg.Mat4 { m: arr }
    var depth: frustum.DepthRange = frustum.DepthRange.NegOneToOne
    if webgpu { depth = frustum.DepthRange.ZeroToOne }
    var f: frustum.Frustum = zero()
    match frustum.Frustum.from_matrix(clip, depth) {
        Ok(v) => f = v
        Err(e) => trap()
    }
    for i in 0usize..6usize {
        p := f.planes[i]
        row := [p.normal.x, p.normal.y, p.normal.z, p.distance]
        emit_f64_row(row)
    }
    var cs: [8]geometry.Vec3 = zero()
    match f.corners() {
        Ok(v) => cs = v
        Err(e) => trap()
    }
    for i in 0usize..8usize {
        c := cs[i]
        row := [c.x, c.y, c.z]
        emit_f64_row(row)
    }
    buf := str.String.new()
    for i in 0usize..nq {
        if i > 0usize { buf.push_str(" ") }
        pt := geometry.vec3(pts[i * 3usize], pts[i * 3usize + 1usize], pts[i * 3usize + 2usize])
        var pc: u32 = 0u32
        if f.contains_point(pt) { pc = 1u32 }
        s := frustum.sphere(
            geometry.vec3(sph[i * 4usize], sph[i * 4usize + 1usize], sph[i * 4usize + 2usize]),
            sph[i * 4usize + 3usize]
        )
        b := spatial.Aabb {
            min: geometry.vec3(boxes[i * 6usize], boxes[i * 6usize + 1usize], boxes[i * 6usize + 2usize]),
            max: geometry.vec3(boxes[i * 6usize + 3usize], boxes[i * 6usize + 4usize], boxes[i * 6usize + 5usize])
        }
        buf.push_u64(u64(pc))
        buf.push_str(",")
        buf.push_u64(u64(rel_u32(f.classify_sphere(s))))
        buf.push_str(",")
        buf.push_u64(u64(rel_u32(f.classify_aabb(b))))
    }
    print_str(buf.as_view())
    println()
}

func main() -> i32 {
`)
	fmtF := func(v float64) string {
		return fmt.Sprintf("pf(%q)", strconv.FormatFloat(v, 'g', 17, 64))
	}
	for ci, sp := range specs {
		q := allQueries[ci]
		fmt.Fprintf(&src, "    m%d := [", ci)
		for i, v := range sp.clip {
			if i > 0 {
				src.WriteString(", ")
			}
			src.WriteString(fmtF(v))
		}
		src.WriteString("]\n")

		fmt.Fprintf(&src, "    p%d := [", ci)
		for i, pt := range q.pts {
			if i > 0 {
				src.WriteString(", ")
			}
			fmt.Fprintf(&src, "%s, %s, %s", fmtF(pt.x), fmtF(pt.y), fmtF(pt.z))
		}
		src.WriteString("]\n")

		fmt.Fprintf(&src, "    s%d := [", ci)
		for i, sq := range q.spheres {
			if i > 0 {
				src.WriteString(", ")
			}
			fmt.Fprintf(&src, "%s, %s, %s, %s", fmtF(sq.c.x), fmtF(sq.c.y), fmtF(sq.c.z), fmtF(sq.r))
		}
		src.WriteString("]\n")

		fmt.Fprintf(&src, "    b%d := [", ci)
		for i, bq := range q.boxes {
			if i > 0 {
				src.WriteString(", ")
			}
			fmt.Fprintf(&src, "%s, %s, %s, %s, %s, %s",
				fmtF(bq.lo.x), fmtF(bq.lo.y), fmtF(bq.lo.z),
				fmtF(bq.hi.x), fmtF(bq.hi.y), fmtF(bq.hi.z))
		}
		src.WriteString("]\n")

		fmt.Fprintf(&src, "    run_cam(m%d, %t, p%d, s%d, b%d, %dusize)\n", ci, sp.webgpu, ci, ci, ci, queriesPerCam)
	}
	src.WriteString("    return 0i32\n}\n")

	files := []*source.File{{Name: "frustum_oracle.kern", Bytes: []byte(src.String())}}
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
	if status := interp.New(mod, "frustum_oracle.kern", &out, &errb).Run(); status != 0 {
		t.Fatalf("interpreter status %d: %s", status, errb.String())
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	linesPerCam := 6 + 8 + 1
	if len(lines) != len(specs)*linesPerCam {
		t.Fatalf("got %d lines, want %d", len(lines), len(specs)*linesPerCam)
	}

	// Unit directions for 27-point sphere sampling (center + 6 axes + 8 diagonals + 12 edge diagonals).
	var sphereDirs []frustumVec3
	sphereDirs = append(sphereDirs, frustumVec3{0, 0, 0})
	for dx := -1; dx <= 1; dx++ {
		for dy := -1; dy <= 1; dy++ {
			for dz := -1; dz <= 1; dz++ {
				if dx == 0 && dy == 0 && dz == 0 {
					continue
				}
				sphereDirs = append(sphereDirs, frustumVec3{float64(dx), float64(dy), float64(dz)}.unit())
			}
		}
	}

	lineIdx := 0
	for ci, sp := range specs {
		// 1. Verify all 6 extracted planes against independent geometric cross-product planes.
		for pi := 0; pi < 6; pi++ {
			fs := strings.Fields(lines[lineIdx])
			lineIdx++
			if len(fs) != 4 {
				t.Fatalf("%s plane %d: unexpected %q", sp.name, pi, lines[lineIdx-1])
			}
			got := goPlane{
				n: frustumVec3{
					parseOracleFloat(t, fs[0], "nx"),
					parseOracleFloat(t, fs[1], "ny"),
					parseOracleFloat(t, fs[2], "nz"),
				},
				d: parseOracleFloat(t, fs[3], "d"),
			}
			want := sp.planes[pi]
			nErr := got.n.sub(want.n).norm()
			dErr := math.Abs(got.d - want.d)
			if nErr > 1e-10 || dErr > 1e-9 {
				t.Fatalf("%s plane %d mismatch: got=(%.12g,%.12g,%.12g | %.12g) want=(%.12g,%.12g,%.12g | %.12g) nErr=%.3e dErr=%.3e",
					sp.name, pi, got.n.x, got.n.y, got.n.z, got.d, want.n.x, want.n.y, want.n.z, want.d, nErr, dErr)
			}
		}

		// 2. Verify all 8 corners against independent camera-basis corners.
		for ki := 0; ki < 8; ki++ {
			fs := strings.Fields(lines[lineIdx])
			lineIdx++
			if len(fs) != 3 {
				t.Fatalf("%s corner %d: unexpected %q", sp.name, ki, lines[lineIdx-1])
			}
			got := frustumVec3{
				parseOracleFloat(t, fs[0], "cx"),
				parseOracleFloat(t, fs[1], "cy"),
				parseOracleFloat(t, fs[2], "cz"),
			}
			wantIdx := ki
			if sp.reversedZ {
				// In reversed-Z, near/far plane slots swap, so corners 0..3 and 4..7 swap.
				wantIdx = (ki + 4) % 8
			}
			want := sp.corners[wantIdx]
			if err := got.sub(want).norm(); err > 1e-9 {
				t.Fatalf("%s corner %d mismatch: got=%+v want=%+v err=%.3e", sp.name, ki, got, want, err)
			}
		}

		// 3. Verify point, sphere, and AABB classifications against direct clip-space
		// inequalities AND independent geometric-plane reference classifiers.
		toks := strings.Fields(lines[lineIdx])
		lineIdx++
		if len(toks) != queriesPerCam {
			t.Fatalf("%s queries: got %d tokens, want %d", sp.name, len(toks), queriesPerCam)
		}
		q := allQueries[ci]
		for qi, tok := range toks {
			parts := strings.Split(tok, ",")
			if len(parts) != 3 {
				t.Fatalf("%s query %d: malformed %q", sp.name, qi, tok)
			}
			gotPt, err1 := strconv.Atoi(parts[0])
			gotSph, err2 := strconv.Atoi(parts[1])
			gotBox, err3 := strconv.Atoi(parts[2])
			if err1 != nil || err2 != nil || err3 != nil {
				t.Fatalf("%s query %d: parse error in %q", sp.name, qi, tok)
			}

			// Point check against direct clip-space inequalities (away from 1e-9 ties).
			closedIn, strictIn := goClipPointInside(sp.clip, q.pts[qi], sp.webgpu, 1e-9)
			if strictIn && gotPt != 1 {
				t.Fatalf("%s pt %d strictly inside clip space but contains_point=false", sp.name, qi)
			}
			if !closedIn {
				// Only assert outside if also outside with margin.
				_, strictOutCheck := goClipPointInside(sp.clip, q.pts[qi], sp.webgpu, -1e-9)
				if !strictOutCheck && gotPt != 0 {
					t.Fatalf("%s pt %d strictly outside clip space but contains_point=true", sp.name, qi)
				}
			}

			// Sphere reference + conservative soundness via 27-point clip-space sampling.
			sq := q.spheres[qi]
			wantSph, sphMargin := goClassifySphereRef(sp.planes, sq.c, sq.r)
			if sphMargin > 1e-9 && gotSph != wantSph {
				t.Fatalf("%s sphere %d: got=%d want=%d (margin=%.3e)", sp.name, qi, gotSph, wantSph, sphMargin)
			}
			for _, dir := range sphereDirs {
				sample := sq.c.add(dir.scale(sq.r))
				_, sStrict := goClipPointInside(sp.clip, sample, sp.webgpu, 1e-8)
				if sStrict && gotSph == 0 {
					t.Fatalf("%s sphere %d: false negative! sample %+v is strictly inside clip volume", sp.name, qi, sample)
				}
				if gotSph == 2 {
					_, notFarOut := goClipPointInside(sp.clip, sample, sp.webgpu, -1e-7)
					if !notFarOut {
						t.Fatalf("%s sphere %d: classified Inside but sample %+v is outside clip volume", sp.name, qi, sample)
					}
				}
			}

			// AABB reference + conservative soundness via 27-point clip-space sampling.
			bq := q.boxes[qi]
			wantBox, boxMargin := goClassifyAABBRef(sp.planes, bq.lo, bq.hi)
			if boxMargin > 1e-9 && gotBox != wantBox {
				t.Fatalf("%s aabb %d: got=%d want=%d (margin=%.3e)", sp.name, qi, gotBox, wantBox, boxMargin)
			}
			xs := [3]float64{bq.lo.x, 0.5 * (bq.lo.x + bq.hi.x), bq.hi.x}
			ys := [3]float64{bq.lo.y, 0.5 * (bq.lo.y + bq.hi.y), bq.hi.y}
			zs := [3]float64{bq.lo.z, 0.5 * (bq.lo.z + bq.hi.z), bq.hi.z}
			for _, x := range xs {
				for _, y := range ys {
					for _, z := range zs {
						sample := frustumVec3{x, y, z}
						_, bStrict := goClipPointInside(sp.clip, sample, sp.webgpu, 1e-8)
						if bStrict && gotBox == 0 {
							t.Fatalf("%s aabb %d: false negative! sample %+v is strictly inside clip volume", sp.name, qi, sample)
						}
						if gotBox == 2 {
							_, notFarOut := goClipPointInside(sp.clip, sample, sp.webgpu, -1e-7)
							if !notFarOut {
								t.Fatalf("%s aabb %d: classified Inside but sample %+v is outside clip volume", sp.name, qi, sample)
							}
						}
					}
				}
			}
		}
	}

	// Verify bit-exact native debug and release parity with the interpreter.
	if native.Available() {
		for _, level := range []string{"debug", "release"} {
			t.Run("native_"+level, func(t *testing.T) {
				nativeRunOpt(t, files, header{}, out.Bytes(), errb.Bytes(), 0, level)
			})
		}
	}
}
