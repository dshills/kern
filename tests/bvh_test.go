package tests

import (
	"bytes"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/backend/native"
	"github.com/dshills/kern/compiler/source"
)

// Tests of std/bvh beyond the fixtures run/bvh_*.kern: an exact oracle, the
// self-hosted compiler, the guide, and the cost on a mesh of a usual size.

// buildBVHProgram compiles a program in release mode.
func buildBVHProgram(t *testing.T, name, src string) string {
	t.Helper()
	if !native.Available() {
		t.Skip("clang not available")
	}
	bin := filepath.Join(t.TempDir(), name)
	ds, err := native.Build([]*source.File{{Name: name + ".kern", Bytes: []byte(src)}}, bin, native.Options{Opt: "release"})
	if err != nil || len(ds) > 0 {
		t.Fatalf("native build: %v\n%s", err, render(ds))
	}
	return bin
}

func runBVHProgram(t *testing.T, bin string) string {
	t.Helper()
	var stdout, stderr bytes.Buffer
	cmd := exec.Command(bin)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("%v\n%s", err, stderr.String())
	}
	return stdout.String()
}

// bvhRandom is a generator that the Kern driver below repeats.
type bvhRandom uint64

func (r *bvhRandom) below(n int64) int64 {
	*r = *r*6364136223846793005 + 1442695040888963407
	return int64(uint64(*r)>>33) % n
}

const (
	bvhOracleMeshes    = 60
	bvhOracleTriangles = 80
	bvhOracleRays      = 200
)

// The coordinates are small integers, and a direction's largest component is
// 8 or -8, so that std/bvh's shears and areas are exact too. Whether a ray
// meets a triangle, edges and corners included, is then not up to rounding.
const bvhOracleDriver = `module driver
import "std/bvh"
import "std/geometry"
import "std/spatial"
import "std/str"

struct Random { state: u64 }
impl Random {
    func below(edit self, n: u64) -> i64 {
        self.state = wrapping_add(wrapping_mul(self.state, 6364136223846793005u64), 1442695040888963407u64)
        return i64((self.state >> 33u32) %% n)
    }
    func around(edit self, n: u64) -> f64 { return f64(self.below(2u64 * n + 1u64)) - f64(n) }
}

func number(x: f64) {
    s := str.String.new()
    s.push_f64(x)
    print_str(" ")
    print_str(s.as_view())
}

func show(found: Option[bvh.Hit]) {
    match found {
        Some(hit) => {
            print_u64(u64(hit.triangle))
            number(hit.t); number(hit.a); number(hit.b); number(hit.c)
            print_str(" ")
            print_bool(hit.front)
        }
        None => print_str("miss")
    }
    println()
}

func main() -> i32 {
    var r: Random = Random { state: 1u64 }
    for m in 0usize..%dusize {
        positions := Vec[geometry.Vec3].new()
        indices := Vec[u32].new()
        for i in 0u32..%du32 {
            x := r.around(12u64)
            y := r.around(12u64)
            z := r.around(12u64)
            for k in 0u32..3u32 {
                dx := r.around(5u64)
                dy := r.around(5u64)
                positions.push(geometry.vec3(x + dx, y + dy, z + r.around(5u64)))
                indices.push(3u32 * i + k)
            }
        }
        match bvh.Bvh.build(positions.as_view(), indices.as_view()) {
            Ok(mesh) => {
                for i in 0usize..%dusize {
                    ox := r.around(20u64)
                    oy := r.around(20u64)
                    oz := r.around(20u64)
                    var d: [3]f64 = zero()
                    for k in 0usize..3usize { d[k] = r.around(8u64) }
                    axis := usize(r.below(3u64))
                    d[axis] = 8.0f64
                    if r.below(2u64) == 0i64 { d[axis] = -8.0f64 }
                    ray := spatial.Ray { origin: geometry.vec3(ox, oy, oz), direction: geometry.vec3(d[0], d[1], d[2]) }
                    show(mesh.nearest(ray, spatial.forward()))
                    show(mesh.nearest_facing(ray, spatial.forward(), bvh.Facing.Front))
                    show(mesh.nearest_facing(ray, spatial.forward(), bvh.Facing.Back))
                }
            }
            Err(e) => return 1i32
        }
    }
    return 0i32
}
`

type bvhVec [3]int64

func (a bvhVec) sub(b bvhVec) bvhVec { return bvhVec{a[0] - b[0], a[1] - b[1], a[2] - b[2]} }
func (a bvhVec) dot(b bvhVec) int64  { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }
func (a bvhVec) cross(b bvhVec) bvhVec {
	return bvhVec{a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]}
}

// bvhExact is a hit as fractions over det, which is positive.
type bvhExact struct {
	t, a, b, c, det int64
	front           bool
}

// bvhMeet intersects a ray and a triangle by Cramer's rule, which shares
// nothing with std/bvh's test.
func bvhMeet(origin, d bvhVec, tri [3]bvhVec) (bvhExact, bool) {
	e1, e2, s := tri[1].sub(tri[0]), tri[2].sub(tri[0]), origin.sub(tri[0])
	n := e1.cross(e2)
	det := -d.dot(n)
	if det == 0 {
		return bvhExact{}, false
	}
	h := bvhExact{t: s.dot(n), b: -d.dot(s.cross(e2)), c: d.dot(s.cross(e1)), det: det, front: det > 0}
	if det < 0 {
		h.t, h.b, h.c, h.det = -h.t, -h.b, -h.c, -h.det
	}
	h.a = h.det - h.b - h.c
	return h, h.t >= 0 && h.a >= 0 && h.b >= 0 && h.c >= 0
}

// TestBVHExactOracle compares nearest, and nearest_facing for each side, with
// integer arithmetic.
func TestBVHExactOracle(t *testing.T) {
	bin := buildBVHProgram(t, "bvh_oracle", fmt.Sprintf(bvhOracleDriver, bvhOracleMeshes, bvhOracleTriangles, bvhOracleRays))
	lines := strings.Split(strings.TrimSuffix(runBVHProgram(t, bin), "\n"), "\n")
	if want := 3 * bvhOracleMeshes * bvhOracleRays; len(lines) != want {
		t.Fatalf("got %d lines, want %d", len(lines), want)
	}
	r := bvhRandom(1)
	around := func(n int64) int64 { return r.below(2*n+1) - n }
	point := func(n int64) bvhVec { x, y := around(n), around(n); return bvhVec{x, y, around(n)} }
	hits, borders, ties, hidden := 0, 0, 0, 0
	for m := range bvhOracleMeshes {
		var mesh [bvhOracleTriangles][3]bvhVec
		for i := range mesh {
			centre := point(12)
			for k := range mesh[i] {
				mesh[i][k] = centre.sub(bvhVec{}.sub(point(5)))
			}
		}
		for i := range bvhOracleRays {
			origin, d := point(20), point(8)
			axis := r.below(3)
			d[axis] = 8
			if r.below(2) == 0 {
				d[axis] = -8
			}
			either := -1
			for side, facing := range []string{"either", "front", "back"} {
				line := lines[3*(m*bvhOracleRays+i)+side]
				var all [bvhOracleTriangles]bvhExact
				nearest := -1
				for j, tri := range mesh {
					h, ok := bvhMeet(origin, d, tri)
					if !ok || facing == "front" && !h.front || facing == "back" && h.front {
						continue
					}
					all[j] = h
					if nearest < 0 || h.t*all[nearest].det < all[nearest].t*h.det {
						nearest = j
					}
				}
				if side == 0 {
					either = nearest
				} else if nearest >= 0 && nearest != either {
					hidden++
				}
				if nearest < 0 || line == "miss" {
					if nearest >= 0 || line != "miss" {
						t.Fatalf("mesh %d ray %d: got %q, want triangle %d", m, i, line, nearest)
					}
					continue
				}
				var got int
				var at, a, b, c float64
				var front bool
				if _, err := fmt.Sscan(line, &got, &at, &a, &b, &c, &front); err != nil {
					t.Fatalf("%q: %v", line, err)
				}
				hits++
				// t itself is rounded, so of triangles met at exactly the same
				// point any may come out first
				want, first := all[got], all[nearest]
				if want.det == 0 || want.t*first.det != first.t*want.det {
					t.Fatalf("mesh %d ray %d: got %q, want triangle %d at %d/%d", m, i, line, nearest, first.t, first.det)
				}
				if got != nearest {
					ties++
				}
				if want.a == 0 || want.b == 0 || want.c == 0 {
					borders++
				}
				near := func(x float64, n int64) bool {
					exact := float64(n) / float64(want.det)
					return math.Abs(x-exact) <= 1e-14*math.Max(1, exact)
				}
				if !near(at, want.t) || !near(a, want.a) || !near(b, want.b) || !near(c, want.c) || front != want.front {
					t.Fatalf("mesh %d ray %d: got %q, want %+v", m, i, line, want)
				}
			}
		}
	}
	t.Logf("%d picks, %d hits, %d on an edge or corner, %d ties settled by rounding, %d behind a side left out",
		len(lines), hits, borders, ties, hidden)
	if hits < len(lines)/10 || borders < 50 || hidden < 200 {
		t.Fatalf("only %d hits, %d on an edge and %d behind another: the meshes are too thin to test much", hits, borders, hidden)
	}
}

// TestBVHSelfhostFixtures runs the fixtures with the self-hosted compiler.
func TestBVHSelfhostFixtures(t *testing.T) {
	bin := frontBinary(t)
	for _, name := range []string{"bvh_nearest", "bvh_differential", "bvh_facing", "bvh_closest"} {
		path := filepath.Join("run", name+".kern")
		want, err := os.ReadFile(filepath.Join("run", name+".out"))
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range configSelfhostModes {
			t.Run(name+"/"+m.name, func(t *testing.T) {
				if got := runConfigSelfhost(t, bin, m.args, path); !bytes.Equal(got, want) {
					t.Fatalf("want:\n%s\ngot:\n%s", want, got)
				}
			})
		}
	}
}

// TestBVHDocsExamples runs the guide's programs. Each is followed by the
// text it prints.
func TestBVHDocsExamples(t *testing.T) {
	path := filepath.Join("..", "docs", "bvh.md")
	blocks := docBlocks(t, path)
	examples := 0
	for i, b := range blocks {
		if b.lang != "kern" {
			continue
		}
		examples++
		if i+1 == len(blocks) || blocks[i+1].lang != "text" {
			t.Errorf("%s:%d: no text block with the program's output", path, b.line)
			continue
		}
		if got, want := string(interpretProgram(t, "example.kern", b.code)), blocks[i+1].code; got != want {
			t.Errorf("%s:%d: prints\n%s\nthe guide says\n%s", path, b.line, got, want)
		}
	}
	if examples == 0 {
		t.Errorf("%s has no Kern examples", path)
	}
}

// A flat grid of 8 x 8 squares, built and searched in arrays on the stack.
const wasmBVHLibrary = `module lib
import "std/bvh"
import "std/geometry"
import "std/spatial"

extern "C" func pick(x: f64, y: f64, want: u32) -> f64 {
    var positions: [81]geometry.Vec3 = zero()
    var indices: [384]u32 = zero()
    for i in 0usize..81usize { positions[i] = geometry.vec3(f64(i % 9usize), f64(i / 9usize), 0.0f64) }
    for i in 0usize..64usize {
        a := u32(i / 8usize * 9usize + i % 8usize)
        corners := [a, a + 1u32, a + 10u32, a, a + 10u32, a + 9u32]
        for k in 0usize..6usize { indices[6usize * i + k] = corners[k] }
    }
    var nodes: [128]bvh.Node = zero()
    var triangles: [128]bvh.Triangle = zero()
    ray := spatial.Ray { origin: geometry.vec3(x, y, 3.0f64), direction: geometry.vec3(0.0f64, 0.0f64, -2.0f64) }
    match bvh.build_into(positions, indices, nodes, triangles) {
        Ok(used) => {
            match bvh.nearest_in(nodes[0usize:used], triangles, ray, spatial.forward()) {
                Some(hit) => {
                    match bvh.closest_in(nodes[0usize:used], triangles, ray.origin) {
                        Some(h) => {
                            if h.triangle != hit.triangle || h.distance_squared != 9.0f64 || h.point != ray.at(hit.t) { return -4.0f64 }
                        }
                        None => return -5.0f64
                    }
                    if hit.triangle == usize(want) { return hit.t }
                    return -3.0f64
                }
                None => return -1.0f64
            }
        }
        Err(e) => return -2.0f64
    }
}

// stacked is t for a ray down through four squares, 1 to 4 below its origin,
// whose fronts are up where the bit of up is set. side is 0 for either, 1 for
// fronts and 2 for backs.
extern "C" func stacked(up: u32, side: u32) -> f64 {
    var positions: [16]geometry.Vec3 = zero()
    var indices: [24]u32 = zero()
    for i in 0usize..4usize {
        z := -f64(i)
        positions[4usize * i] = geometry.vec3(0.0f64, 0.0f64, z)
        positions[4usize * i + 1usize] = geometry.vec3(1.0f64, 0.0f64, z)
        positions[4usize * i + 2usize] = geometry.vec3(1.0f64, 1.0f64, z)
        positions[4usize * i + 3usize] = geometry.vec3(0.0f64, 1.0f64, z)
        var corners: [6]u32 = [0u32, 2u32, 1u32, 0u32, 3u32, 2u32]
        if (up >> u32(i)) & 1u32 == 1u32 { corners = [0u32, 1u32, 2u32, 0u32, 2u32, 3u32] }
        for k in 0usize..6usize { indices[6usize * i + k] = 4u32 * u32(i) + corners[k] }
    }
    var nodes: [8]bvh.Node = zero()
    var triangles: [8]bvh.Triangle = zero()
    var facing: bvh.Facing = bvh.Facing.Either
    if side == 1u32 { facing = bvh.Facing.Front }
    if side == 2u32 { facing = bvh.Facing.Back }
    ray := spatial.Ray { origin: geometry.vec3(0.75f64, 0.25f64, 1.0f64), direction: geometry.vec3(0.0f64, 0.0f64, -1.0f64) }
    match bvh.build_into(positions, indices, nodes, triangles) {
        Ok(used) => {
            match bvh.nearest_facing_in(nodes[0usize:used], triangles, ray, spatial.forward(), facing) {
                Some(hit) => return hit.t
                None => return -1.0f64
            }
        }
        Err(e) => return -2.0f64
    }
}
`

const wasmBVHHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";
const [path, arch] = process.argv.slice(1);
const lib = openLibrary(readFileSync(path), {pick: ["f64", "f64", "u32"], stacked: ["u32", "u32"]}, arch, {pick: "f64", stacked: "f64"});
for (let y = 0; y < 8; y++) for (let x = 0; x < 8; x++) {
  assert.equal(lib.call("pick", x + 0.75, y + 0.25, 2 * (8 * y + x)), 1.5);
  assert.equal(lib.call("pick", x + 0.25, y + 0.75, 2 * (8 * y + x) + 1), 1.5);
}
assert.equal(lib.call("pick", 8.5, 1, 0), -1);
for (let up = 0; up < 16; up++) {
  const first = (wanted) => [0, 1, 2, 3].findIndex((i) => (up >> i & 1) === wanted);
  assert.equal(lib.call("stacked", up, 0), 1);
  for (const [side, wanted] of [[1, 1], [2, 0]]) {
    const i = first(wanted);
    assert.equal(lib.call("stacked", up, side), i < 0 ? -1 : i + 1);
  }
}
`

// TestBVHWasm picks without a heap, which WebAssembly does not have.
func TestBVHWasm(t *testing.T) { testWasmStdLibrary(t, wasmBVHLibrary, wasmBVHHost) }

// bvhPicking times a pointer moved over a rippled torus on a ground of two
// large triangles, seen from above. It prints, for each size, the number of
// triangles, the time to build in microseconds, bytes held, picks, hits,
// the time of a pick in nanoseconds, the same for a test of every triangle,
// and whether the two agreed.
const bvhPicking = `module picking
import "std/bvh"
import "std/geometry"
import "std/linalg"
import "std/spatial"

func v(x: f64, y: f64, z: f64) -> geometry.Vec3 { return geometry.vec3(x, y, z) }

func surface(rings: usize, sides: usize, positions: edit[Vec[geometry.Vec3]], indices: edit[Vec[u32]]) {
    for i in 0usize..rings {
        turn := f64(i) * 6.283185307179586f64 / f64(rings)
        p := linalg.sin_cos(turn)
        for j in 0usize..sides {
            angle := f64(j) * 6.283185307179586f64 / f64(sides)
            q := linalg.sin_cos(angle)
            radius := 0.8f64 + 0.064f64 * linalg.sin_cos(angle * 7.0f64).sin * linalg.sin_cos(turn * 11.0f64).sin
            far := 2.0f64 + radius * q.cos
            positions.push(v(far * p.cos, radius * q.sin, far * p.sin))
            next := (i + 1usize) % rings
            a := u32(i * sides + j)
            b := u32(next * sides + j)
            c := u32(next * sides + (j + 1usize) % sides)
            d := u32(i * sides + (j + 1usize) % sides)
            for k in [a, d, c, a, c, b] { indices.push(k) }
        }
    }
    g := u32(positions.len())
    for p in [v(-9.0f64, -1.0f64, -9.0f64), v(-9.0f64, -1.0f64, 9.0f64), v(9.0f64, -1.0f64, 9.0f64), v(9.0f64, -1.0f64, -9.0f64)] { positions.push(p) }
    for k in [g, g + 1u32, g + 2u32, g, g + 2u32, g + 3u32] { indices.push(k) }
}

// pick is the ray through a pixel of a picture of side x side.
func pick(x: usize, y: usize, side: usize) -> spatial.Ray {
    eye := v(4.0f64, 3.5f64, 5.0f64)
    right := v(0.78f64, 0.0f64, -0.62f64)
    up := v(-0.3f64, 0.88f64, -0.37f64)
    across := (f64(x) + 0.5f64) / f64(side) - 0.5f64
    above := 0.5f64 - (f64(y) + 0.5f64) / f64(side)
    target := right.scale(across * 7.0f64).add(up.scale(above * 5.0f64))
    return spatial.Ray { origin: eye, direction: target.subtract(eye) }
}

func measure(rings: usize, sides: usize) -> bool {
    positions := Vec[geometry.Vec3].new()
    indices := Vec[u32].new()
    surface(rings, sides, positions, indices)
    t0 := now_ns()
    match bvh.Bvh.build(positions.as_view(), indices.as_view()) {
        Ok(mesh) => {
            t1 := now_ns()
            side := 400usize
            var hits: usize = 0usize
            for y in 0usize..side {
                for x in 0usize..side {
                    match mesh.nearest(pick(x, y, side), spatial.forward()) {
                        Some(hit) => { hits = hits + 1usize }
                        None => {}
                    }
                }
            }
            t2 := now_ns()
            // the test of every triangle, over a coarser picture
            triangles := Vec[bvh.Triangle].new()
            for i in 0usize..mesh.len() {
                a := positions.as_view()[usize(indices.as_view()[3usize * i])]
                b := positions.as_view()[usize(indices.as_view()[3usize * i + 1usize])]
                c := positions.as_view()[usize(indices.as_view()[3usize * i + 2usize])]
                triangles.push(bvh.Triangle { a: a, b: b, c: c, index: u32(i) })
            }
            var box: spatial.Aabb = bvh.nothing()
            match mesh.bounds() {
                Some(b) => { box = b }
                None => {}
            }
            var same: bool = true
            var spent: u64 = 0u64
            for y in 0usize..8usize {
                for x in 0usize..8usize {
                    ray := pick(x, y, 8usize)
                    begun := now_ns()
                    probe := bvh.Probe.aim(ray, box)
                    var best: bvh.Hit = bvh.Hit { triangle: 0usize, t: bvh.infinity, a: 0.0f64, b: 0.0f64, c: 0.0f64, front: false }
                    for triangle in triangles.as_view() {
                        match probe.meet(triangle) {
                            Some(hit) => { if hit.t >= 0.0f64 && hit.t < best.t { best = hit } }
                            None => {}
                        }
                    }
                    spent = spent + (now_ns() - begun)
                    match mesh.nearest(ray, spatial.forward()) {
                        Some(hit) => { if hit != best { same = false } }
                        None => { if best.t != bvh.infinity { same = false } }
                    }
                }
            }
            print_u64(u64(mesh.len())); print_str(" ")
            print_u64((t1 - t0) / 1000u64); print_str(" ")
            print_u64(u64(mesh.bytes())); print_str(" ")
            print_u64(u64(side * side)); print_str(" ")
            print_u64(u64(hits)); print_str(" ")
            print_u64((t2 - t1) / u64(side * side)); print_str(" ")
            print_u64(spent / 64u64); print_str(" ")
            print_bool(same)
            println()
            return true
        }
        Err(e) => return false
    }
}

func main() -> i32 {
    if measure(40usize, 25usize) && measure(250usize, 100usize) && measure(1000usize, 500usize) { return 0i32 }
    return 1i32
}
`

// TestBVHPicking logs what picking costs (go test -v), and fails when the
// tree no longer pays: on 50,000 triangles and up it should be hundreds of
// times faster than testing them all, and 20 leaves room for a busy host.
func TestBVHPicking(t *testing.T) {
	out := runBVHProgram(t, buildBVHProgram(t, "bvh_picking", bvhPicking))
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("got %q", out)
	}
	for _, line := range lines {
		var triangles, build, held, picks, hits, pick, scan int
		var same bool
		if _, err := fmt.Sscan(line, &triangles, &build, &held, &picks, &hits, &pick, &scan, &same); err != nil {
			t.Fatalf("%q: %v", line, err)
		}
		t.Logf("%d triangles: built in %.1f ms, %d bytes each, %d%% of rays hit, %d ns a pick, %d ns testing all",
			triangles, float64(build)/1000, held/triangles, hits*100/picks, pick, scan)
		if !same {
			t.Errorf("%d triangles: the tree and the scan disagree", triangles)
		}
		if held > 136*triangles {
			t.Errorf("%d triangles: %d bytes held", triangles, held)
		}
		if hits < picks/2 {
			t.Errorf("%d triangles: only %d of %d rays hit", triangles, hits, picks)
		}
		if triangles > 50000 && pick*20 > scan {
			t.Errorf("%d triangles: a pick takes %d ns, and testing every triangle %d ns", triangles, pick, scan)
		}
	}
}
