package tests

import (
	"bytes"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Tests of std/occlusion beyond the fixture run/occlusion_sampling.kern:
// closed-form answers, surfaces that must not cover themselves, WebAssembly,
// the self-hosted compiler, the guide, and the cost of a bake.

// occlusionAnswers prints, for each number of samples, the occlusion below a
// wide ceiling and beside a wide wall at tenths of the distance.
const occlusionAnswers = `module answers
import "std/bvh"
import "std/geometry"
import "std/occlusion"
import "std/str"

func v(x: f64, y: f64, z: f64) -> geometry.Vec3 { return geometry.vec3(x, y, z) }

func show(c: geometry.Vec3, p: geometry.Vec3, q: geometry.Vec3, samples: usize) {
    positions := [c.subtract(p).subtract(q), c.add(p).subtract(q), c.add(p).add(q), c.subtract(p).add(q)]
    indices := [0u32, 1u32, 2u32, 0u32, 2u32, 3u32]
    settings := occlusion.Settings { samples: samples, distance: 1.0f64, bias: 0.0f64 }
    s := str.String.new()
    match bvh.Bvh.build(positions, indices) {
        Ok(mesh) => match occlusion.at(mesh, v(0.0f64, 0.0f64, 0.0f64), v(0.0f64, 0.0f64, 1.0f64), settings) {
            Ok(covered) => s.push_f64(covered)
            Err(e) => trap_kind(explicit)
        }
        Err(e) => trap_kind(explicit)
    }
    print_str(s.as_view())
    println()
}

func main() -> i32 {
    x := v(50.0f64, 0.0f64, 0.0f64)
    y := v(0.0f64, 50.0f64, 0.0f64)
    z := v(0.0f64, 0.0f64, 50.0f64)
    for samples in [16usize, 64usize, 256usize, 1024usize, 4096usize] {
        for i in 1usize..11usize {
            at := f64(i) / 10.0f64
            show(v(0.0f64, 0.0f64, at), x, y, samples)
            show(v(at, 0.0f64, 0.0f64), y, z, samples)
            show(v(0.0f64, -at, 0.0f64), x, z, samples)
        }
    }
    return 0i32
}
`

// TestOcclusionClosedForm compares with the integrals worked out by hand, and
// holds the largest errors below those in docs/occlusion.md.
func TestOcclusionClosedForm(t *testing.T) {
	values := strings.Fields(runBVHProgram(t, buildBVHProgram(t, "occlusion_answers", occlusionAnswers)))
	limits := []struct {
		samples int
		worst   float64
	}{{16, 0.05}, {64, 0.01}, {256, 0.003}, {1024, 0.001}, {4096, 0.0002}}
	if len(values) != len(limits)*30 {
		t.Fatalf("got %d values", len(values))
	}
	for _, limit := range limits {
		worst := 0.0
		for i := 1; i <= 10; i++ {
			m := float64(i) / 10
			k := m * m
			ceiling := 1 - k + k*math.Log(k)
			wall := ((1+2*k)*math.Acos(m) - 3*m*math.Sqrt(1-k)) / math.Pi
			for _, want := range []float64{ceiling, wall, wall} {
				var got float64
				if _, err := fmt.Sscan(values[0], &got); err != nil {
					t.Fatal(err)
				}
				values = values[1:]
				worst = max(worst, math.Abs(got-want))
			}
		}
		t.Logf("%d samples: largest error %.5f", limit.samples, worst)
		if worst > limit.worst {
			t.Errorf("%d samples: largest error %.5f, want at most %.5f", limit.samples, worst, limit.worst)
		}
	}
}

// occlusionSelf counts points on single triangles, of all slopes and up to
// 1,000 away from zero, that cover themselves with the least bias the guide
// advises. Then it does the same for no bias, to show that they would.
const occlusionSelf = `module slopes
import "std/bvh"
import "std/geometry"
import "std/occlusion"

struct Random { state: u64 }
impl Random {
    func unit(edit self) -> f64 {
        self.state = wrapping_add(wrapping_mul(self.state, 6364136223846793005u64), 1442695040888963407u64)
        return f64(self.state >> 11u32) / 9007199254740992.0f64
    }
    func point(edit self, reach: f64) -> geometry.Vec3 {
        x := self.unit() * 2.0f64 - 1.0f64
        y := self.unit() * 2.0f64 - 1.0f64
        z := self.unit() * 2.0f64 - 1.0f64
        return geometry.vec3(x * reach, y * reach, z * reach)
    }
}

func main() -> i32 {
    var random: Random = Random { state: 42u64 }
    indices := [0u32, 1u32, 2u32]
    var advised: u64 = 0u64
    var none: u64 = 0u64
    for round in 0usize..3000usize {
        middle := random.point(1000.0f64)
        a := middle.add(random.point(1.0f64))
        b := middle.add(random.point(1.0f64))
        c := middle.add(random.point(1.0f64))
        p := a.add(b.subtract(a).scale(random.unit() * 0.5f64)).add(c.subtract(a).scale(random.unit() * 0.5f64))
        corners := [a, b, c]
        match bvh.Bvh.build(corners, indices) {
            Ok(mesh) => {
                for n in [b.subtract(a).cross(c.subtract(a)), c.subtract(a).cross(b.subtract(a))] {
                    least := p.largest() / 1099511627776.0f64
                    match occlusion.at(mesh, p, n, occlusion.Settings { samples: 64usize, distance: 1.0f64, bias: least }) {
                        Ok(covered) => { if covered != 0.0f64 { advised = advised + 1u64 } }
                        Err(e) => return 1i32
                    }
                    match occlusion.at(mesh, p, n, occlusion.Settings { samples: 64usize, distance: 1.0f64, bias: 0.0f64 }) {
                        Ok(covered) => { if covered != 0.0f64 { none = none + 1u64 } }
                        Err(e) => return 1i32
                    }
                }
            }
            Err(e) => return 1i32
        }
    }
    print_u64(advised)
    println()
    print_u64(none)
    println()
    return 0i32
}
`

func TestOcclusionSelfHits(t *testing.T) {
	var advised, none int
	out := runBVHProgram(t, buildBVHProgram(t, "occlusion_self", occlusionSelf))
	if _, err := fmt.Sscan(out, &advised, &none); err != nil {
		t.Fatalf("%q: %v", out, err)
	}
	t.Logf("of 6000 points, %d cover themselves with the advised bias and %d with none", advised, none)
	if advised != 0 {
		t.Errorf("%d points cover themselves with the advised bias", advised)
	}
	if none < 1000 {
		t.Errorf("only %d points cover themselves without a bias: the test shows nothing", none)
	}
}

// occlusionCorner is a floor with a wall and a low roof, in arrays. covered
// takes the height of the roof, the slope of the normal, and the samples.
const occlusionCorner = `
func covered(roof: f64, slope: f64, samples: u32) -> f64 {
    v := geometry.vec3
    positions := [
        v(-8.0f64, -8.0f64, 0.0f64), v(8.0f64, -8.0f64, 0.0f64), v(8.0f64, 8.0f64, 0.0f64), v(-8.0f64, 8.0f64, 0.0f64),
        v(-0.25f64, -8.0f64, -8.0f64), v(-0.25f64, 8.0f64, -8.0f64), v(-0.25f64, 8.0f64, 8.0f64), v(-0.25f64, -8.0f64, 8.0f64),
        v(0.5f64, -8.0f64, roof), v(16.0f64, -8.0f64, roof), v(16.0f64, 8.0f64, roof), v(0.5f64, 8.0f64, roof),
    ]
    var indices: [18]u32 = zero()
    for i in 0usize..3usize {
        corners := [0u32, 1u32, 2u32, 0u32, 2u32, 3u32]
        for k in 0usize..6usize { indices[6usize * i + k] = 4u32 * u32(i) + corners[k] }
    }
    var nodes: [6]bvh.Node = zero()
    var triangles: [6]bvh.Triangle = zero()
    settings := occlusion.Settings { samples: usize(samples), distance: 1.0f64, bias: 0.0078125f64 }
    match bvh.build_into(positions, indices, nodes, triangles) {
        Ok(used) => match occlusion.at_in(nodes[0usize:used], triangles, v(0.0f64, 0.0f64, 0.0f64), v(slope, 0.5f64 * slope, 1.0f64), settings) {
            Ok(c) => return c
            Err(e) => return -1.0f64
        }
        Err(e) => return -2.0f64
    }
}
`

const occlusionImports = `
import "std/bvh"
import "std/geometry"
import "std/occlusion"
`

const occlusionNative = "module native" + occlusionImports + `import "std/str"` + occlusionCorner + `
func main() -> i32 {
    s := str.String.new()
    for samples in [1u32, 64u32, 500u32] {
        for slope in [0.0f64, 0.3f64, -0.7f64] {
            for roof in [0.75f64, 0.3f64] {
                s.push_f64(covered(roof, slope, samples))
                s.push_str(",")
            }
        }
    }
    print_str(s.as_view())
    return 0i32
}
`

const wasmOcclusionLibrary = "module lib" + occlusionImports + occlusionCorner + `
extern "C" func cover(roof: f64, slope: f64, samples: u32) -> f64 { return covered(roof, slope, samples) }
`

// TestOcclusionWasm bakes without a heap, and wants the bits that a native
// release build and the interpreter give.
func TestOcclusionWasm(t *testing.T) {
	want := runBVHProgram(t, buildBVHProgram(t, "occlusion_native", occlusionNative))
	if got := string(interpretProgram(t, "native.kern", occlusionNative)); got != want {
		t.Fatalf("the interpreter gives %s, and a native build %s", got, want)
	}
	testWasmStdLibrary(t, wasmOcclusionLibrary, `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";
const [path, arch] = process.argv.slice(1);
const lib = openLibrary(readFileSync(path), {cover: ["f64", "f64", "u32"]}, arch, {cover: "f64"});
const want = [`+want+`];
assert.equal(want.length, 18);
assert.ok(want.every((x) => x >= 0 && x <= 1) && new Set(want).size > 12);
for (const samples of [1, 64, 500]) for (const slope of [0, 0.3, -0.7]) for (const roof of [0.75, 0.3]) {
  assert.equal(lib.call("cover", roof, slope, samples), want.shift());
}
assert.equal(lib.call("cover", 0.75, 0, 0), -1);
`)
}

// TestOcclusionSelfhostFixture runs the fixture with the self-hosted compiler.
func TestOcclusionSelfhostFixture(t *testing.T) {
	bin := frontBinary(t)
	path := filepath.Join("run", "occlusion_sampling.kern")
	want, err := os.ReadFile(filepath.Join("run", "occlusion_sampling.out"))
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range configSelfhostModes {
		t.Run(m.name, func(t *testing.T) {
			if got := runConfigSelfhost(t, bin, m.args, path); !bytes.Equal(got, want) {
				t.Fatalf("want:\n%s\ngot:\n%s", want, got)
			}
		})
	}
}

// TestOcclusionDocsExamples runs the guide's programs. Each is followed by
// the text it prints.
func TestOcclusionDocsExamples(t *testing.T) {
	path := filepath.Join("..", "docs", "occlusion.md")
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

// occlusionBaking times a torus 0.002 above a ground of two large triangles, a
// gap wider than the bias. It
// bakes up to 20,000 of the torus's vertices, spread evenly. It prints, for
// each size, the triangles, points, rays, nanoseconds, and the mean
// occlusion, in thousandths, of points near the ground and near the top.
const occlusionBaking = `module baking
import "std/bvh"
import "std/geometry"
import "std/linalg"
import "std/occlusion"

func v(x: f64, y: f64, z: f64) -> geometry.Vec3 { return geometry.vec3(x, y, z) }

func measure(rings: usize, sides: usize, samples: usize) -> bool {
    positions := Vec[geometry.Vec3].new()
    normals := Vec[geometry.Vec3].new()
    indices := Vec[u32].new()
    for i in 0usize..rings {
        p := linalg.sin_cos(f64(i) * 6.283185307179586f64 / f64(rings))
        for j in 0usize..sides {
            q := linalg.sin_cos(f64(j) * 6.283185307179586f64 / f64(sides))
            far := 2.0f64 + 0.8f64 * q.cos
            positions.push(v(far * p.cos, 0.8f64 * q.sin, far * p.sin))
            normals.push(v(q.cos * p.cos, q.sin, q.cos * p.sin))
            next := (i + 1usize) % rings
            a := u32(i * sides + j)
            b := u32(next * sides + j)
            c := u32(next * sides + (j + 1usize) % sides)
            d := u32(i * sides + (j + 1usize) % sides)
            for k in [a, d, c, a, c, b] { indices.push(k) }
        }
    }
    vertices := positions.len()
    g := u32(vertices)
    for p in [v(-9.0f64, -0.802f64, -9.0f64), v(-9.0f64, -0.802f64, 9.0f64), v(9.0f64, -0.802f64, 9.0f64), v(9.0f64, -0.802f64, -9.0f64)] { positions.push(p) }
    for k in [g, g + 1u32, g + 2u32, g, g + 2u32, g + 3u32] { indices.push(k) }

    points := Vec[geometry.Vec3].new()
    facing := Vec[geometry.Vec3].new()
    step := vertices / 20000usize + 1usize
    var i: usize = 0usize
    while i < vertices {
        points.push(positions.as_view()[i])
        facing.push(normals.as_view()[i])
        i = i + step
    }
    covered := Vec[f64].new()
    covered.resize(points.len(), 0.0f64)
    settings := occlusion.Settings { samples: samples, distance: 0.8f64, bias: 0.001f64 }
    match bvh.Bvh.build(positions.as_view(), indices.as_view()) {
        Ok(mesh) => {
            start := now_ns()
            match occlusion.bake(mesh, points.as_view(), facing.as_view(), settings, covered.as_edit()) {
                Ok(u) => { }
                Err(e) => return false
            }
            spent := now_ns() - start
            var low: f64 = 0.0f64
            var lows: f64 = 0.0f64
            var high: f64 = 0.0f64
            var highs: f64 = 0.0f64
            for k in 0usize..points.len() {
                y := points.as_view()[k].y
                if y < -0.6f64 { low = low + covered.as_view()[k]; lows = lows + 1.0f64 }
                if y > 0.6f64 { high = high + covered.as_view()[k]; highs = highs + 1.0f64 }
            }
            for n in [u64(mesh.len()), u64(points.len()), u64(points.len() * samples), u64(spent), u64(low / lows * 1000.0f64), u64(high / highs * 1000.0f64)] {
                print_u64(n)
                print_str(" ")
            }
            println()
        }
        Err(e) => return false
    }
    return true
}

func main() -> i32 {
    if !measure(50usize, 20usize, 64usize) { return 1i32 }
    if !measure(250usize, 100usize, 64usize) { return 1i32 }
    if !measure(250usize, 100usize, 256usize) { return 1i32 }
    if !measure(1000usize, 500usize, 64usize) { return 1i32 }
    return 0i32
}
`

// TestOcclusionBaking logs the cost and checks that the shadow is where the
// torus meets the ground. It sets no limit on time.
func TestOcclusionBaking(t *testing.T) {
	out := runBVHProgram(t, buildBVHProgram(t, "occlusion_baking", occlusionBaking))
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(lines) != 4 {
		t.Fatalf("got %q", out)
	}
	for _, line := range lines {
		var triangles, points, rays, ns, low, high int
		if _, err := fmt.Sscan(line, &triangles, &points, &rays, &ns, &low, &high); err != nil {
			t.Fatalf("%q: %v", line, err)
		}
		t.Logf("%d triangles, %d points of %d rays: %.0f ms, %.1f us a point, %d ns a ray; occlusion %.3f near the ground, %.3f on top",
			triangles, points, rays/points, float64(ns)/1e6, float64(ns)/1e3/float64(points), ns/rays, float64(low)/1000, float64(high)/1000)
		if low < 300 || high != 0 {
			t.Errorf("%d triangles: occlusion %d near the ground and %d on top, in thousandths", triangles, low, high)
		}
	}
}
