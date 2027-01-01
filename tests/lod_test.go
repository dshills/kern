package tests

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dshills/kern/compiler/backend/native"
)

// TestLodSelfhostFixture runs the lod fixture through the self-hosted
// compiler. The ordinary fixture harness covers the Go one.
func TestLodSelfhostFixture(t *testing.T) {
	bin := frontBinary(t)
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join("run", "lod.out"))
	if err != nil {
		t.Fatal(err)
	}
	for _, opt := range []string{"debug", "release"} {
		t.Run(opt, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
			defer cancel()
			exe := filepath.Join(t.TempDir(), "lod")
			build := exec.CommandContext(ctx, bin, "build", "--human", "--opt="+opt, "-o", exe, filepath.Join(root, "tests", "run", "lod.kern"))
			build.Env = append(os.Environ(), "KERN_ROOT="+root)
			if out, err := build.CombinedOutput(); err != nil {
				t.Fatalf("build: %v\n%s", err, out)
			}
			out, err := exec.CommandContext(ctx, exe).CombinedOutput()
			if err != nil {
				t.Fatalf("run: %v\n%s", err, out)
			}
			if !bytes.Equal(out, want) {
				t.Fatalf("got:\n%s\nwant:\n%s", out, want)
			}
		})
	}
}

// lodLibrary folds the errors and levels of pseudo-random spheres, in front
// of cameras, across their near planes and behind them, into a checksum.
const lodLibrary = `module lib
import "std/geometry"
import "std/lod"

func fold(hash: edit[u32], x: u32) { hash = wrapping_mul(hash ^ x, 16777619u32) }

// draw is a number in 0..1 with 24 bits.
func draw(state: edit[u32]) -> f64 {
    state = wrapping_add(wrapping_mul(state, 1664525u32), 1013904223u32)
    return f64(state >> 8u32) / 16777216.0f64
}

func digest(seed: u32, count: u32) -> Result[u32, lod.Error] {
    state := seed
    hash := 2166136261u32
    previous := 0u32
    for i in 0u32..count {
        camera := lod.orthographic(1.0f64 + 99.0f64 * draw(state), draw(state) - 0.5f64)
        if i % 4u32 != 0u32 { camera = lod.perspective(100.0f64 + 2000.0f64 * draw(state), 0.01f64 + draw(state)) }
        center := geometry.vec3(20.0f64 * draw(state) - 10.0f64, 20.0f64 * draw(state) - 10.0f64, 2.0f64 - 30.0f64 * draw(state))
        radius := 0.01f64 + 2.0f64 * draw(state)
        limits := lod.Limits { tolerance: 0.1f64 + draw(state), least: i % 3u32, most: 13u32 }
        previous = lod.update(camera, center, radius, limits, previous, draw(state) * 0.9f64)?
        fold(hash, previous)
        fold(hash, lod.choose(camera, center, radius, limits)?)
        e := lod.error(camera, center, radius, previous)?
        // all but infinite ones, to 2^-32 of a pixel
        if e < 1048576.0f64 {
            bits := u64(e * 4294967296.0f64)
            fold(hash, u32(bits >> 32u32))
            fold(hash, u32(bits & 4294967295u64))
        } else { fold(hash, 1u32) }
    }
    return Ok(hash)
}

extern "C" func lod_digest(seed: u32, count: u32) -> u32 {
    match digest(seed, count) {
        Ok(hash) => return hash
        Err(e) => return 0u32
    }
}
`

const lodHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";

const [path, arch] = process.argv.slice(1);
const lib = openLibrary(new WebAssembly.Module(readFileSync(path)), {lod_digest: ["u32", "u32"]}, arch, {lod_digest: "u32"});
for (const [seed, want] of %s) assert.equal(lib.call("lod_digest", seed, 2000), want, "seed " + seed);
`

// TestLodWasm requires the same errors and levels from wasm as from a native
// build.
func TestLodWasm(t *testing.T) {
	if !native.Available() {
		t.Skip("clang not available")
	}
	const seeds = 8
	lines := strings.Fields(runEdgesProgram(t, lodLibrary+fmt.Sprintf(`
func main() -> i32 {
    for seed in 0u32..%du32 {
        print_u64(u64(lod_digest(seed, 2000u32)))
        println()
    }
    return 0i32
}
`, seeds), ""))
	if len(lines) != seeds {
		t.Fatalf("%d digests, want %d", len(lines), seeds)
	}
	distinct := map[string]bool{"0": true} // 0 is an error
	var pairs strings.Builder
	for i, line := range lines {
		distinct[line] = true
		fmt.Fprintf(&pairs, "[%d, %s],", i, line)
	}
	if len(distinct) != seeds+1 {
		t.Fatalf("digests repeat or fail: %v", lines)
	}
	testWasmStdLibrary(t, lodLibrary, fmt.Sprintf(lodHost, "["+pairs.String()+"]"))
}

// TestLodFreestandingCheck fails if std/lod gains a hosted dependency.
func TestLodFreestandingCheck(t *testing.T) {
	_, write, run := selfhostJSONProject(t)
	write("lib.kern", lodLibrary)
	write("kern.mod", `{"entry":"lib.kern","env":"freestanding"}`)
	run(0, new(any), "check", "--env=freestanding")
}

// lodCase is a camera at the origin that looks along -z, and a sphere in
// front of it.
type lodCase struct {
	perspective   bool
	scale, radius float64
	center        icoPoint
}

const lodNear = 0.01

// lodLevels is how many levels are projected.
const lodLevels = 6

// lodDriver prints the error of each level and the level chosen for half
// a pixel, for each case.
const lodDriver = `module driver
import "std/geometry"
import "std/lod"

func show(camera: lod.Camera, x: f64, y: f64, z: f64, radius: f64) -> Result[(), lod.Error] {
    center := geometry.vec3(x, y, z)
    for level in 0u32..14u32 {
        print_u64(u64(lod.error(camera, center, radius, level)? * 1099511627776.0f64))
        print_str(" ")
    }
    print_u64(u64(lod.choose(camera, center, radius, lod.Limits { tolerance: 0.5f64, least: 0u32, most: 13u32 })?))
    println()
    return Ok(())
}

func all() -> Result[(), lod.Error] {
%s    return Ok(())
}

func main() -> i32 {
    match all() {
        Ok(x) => return 0i32
        Err(e) => return 1i32
    }
}
`

// lodErrors asks std/lod for the errors of levels 0 to 13 in each case, and
// checks what it chose against them.
func lodErrors(t *testing.T, cases []lodCase) [][]float64 {
	t.Helper()
	var calls strings.Builder
	number := func(x float64) string {
		s := strconv.FormatFloat(x, 'f', -1, 64)
		if !strings.Contains(s, ".") {
			s += ".0"
		}
		return s + "f64"
	}
	for _, c := range cases {
		kind := "orthographic"
		if c.perspective {
			kind = "perspective"
		}
		fmt.Fprintf(&calls, "    show(lod.%s(%s, %s), %s, %s, %s, %s)?\n", kind, number(c.scale), number(lodNear),
			number(c.center[0]), number(c.center[1]), number(c.center[2]), number(c.radius))
	}
	lines := strings.Split(strings.TrimRight(runEdgesProgram(t, fmt.Sprintf(lodDriver, calls.String()), ""), "\n"), "\n")
	if len(lines) != len(cases) {
		t.Fatalf("%d lines, want %d", len(lines), len(cases))
	}
	var all [][]float64
	for i, line := range lines {
		var errors []float64
		for _, field := range strings.Fields(line) {
			x, err := strconv.ParseFloat(field, 64)
			if err != nil {
				t.Fatal(err)
			}
			errors = append(errors, x/(1<<40))
		}
		if len(errors) != 15 {
			t.Fatalf("case %d: %q", i, line)
		}
		chosen := int(math.Round(errors[14] * (1 << 40)))
		errors = errors[:14]
		first := slices.IndexFunc(errors, func(e float64) bool { return e <= 0.5 })
		if first < 0 {
			first = 13
		}
		if chosen != first {
			t.Errorf("case %d: chose %d, want %d of %v", i, chosen, first, errors)
		}
		all = append(all, errors)
	}
	return all
}

// lodMeshes makes the first levels in f64 as lists of triangles.
func lodMeshes() [][][3]icoPoint {
	meshes := [][][3]icoPoint{icoFaces()}
	for len(meshes) < lodLevels {
		var finer [][3]icoPoint
		for _, f := range meshes[len(meshes)-1] {
			ab, bc, ca := icoMiddle(f[0], f[1]), icoMiddle(f[1], f[2]), icoMiddle(f[2], f[0])
			finer = append(finer, [3]icoPoint{f[0], ab, ca}, [3]icoPoint{ab, f[1], bc}, [3]icoPoint{ca, bc, f[2]}, [3]icoPoint{ab, bc, ca})
		}
		meshes = append(meshes, finer)
	}
	return meshes
}

func (a icoPoint) scaled(k float64) icoPoint { return icoPoint{a[0] * k, a[1] * k, a[2] * k} }

func (a icoPoint) plus(b icoPoint) icoPoint { return icoPoint{a[0] + b[0], a[1] + b[1], a[2] + b[2]} }

// lodPlane is the unit normal of a triangle and its distance from the center.
func lodPlane(f [3]icoPoint) (icoPoint, float64) {
	n := f[1].sub(f[0]).cross(f[2].sub(f[0]))
	n = n.scaled(1 / n.length())
	return n, n.dot(f[0])
}

// lodFrame is a right-handed orthonormal basis whose first axis is a.
func lodFrame(a icoPoint, turn float64) [3]icoPoint {
	a = a.scaled(1 / a.length())
	other := icoPoint{1, 0, 0}
	if math.Abs(a[0]) > 0.7 {
		other = icoPoint{0, 1, 0}
	}
	b := a.cross(other)
	b = b.scaled(1 / b.length())
	c := a.cross(b)
	b, c = b.scaled(math.Cos(turn)).plus(c.scaled(math.Sin(turn))), c.scaled(math.Cos(turn)).sub(b.scaled(math.Sin(turn)))
	return [3]icoPoint{a, b, c}
}

func (c lodCase) project(p icoPoint) [2]float64 {
	if c.perspective {
		return [2]float64{c.scale * p[0] / -p[2], c.scale * p[1] / -p[2]}
	}
	return [2]float64{c.scale * p[0], c.scale * p[1]}
}

// away is the unit vector across the line of sight that leads away from the
// middle of the view, and sight the direction to the sphere's center.
func (c lodCase) away() (away, sight icoPoint) {
	sight = icoPoint{0, 0, -1}
	if c.perspective {
		sight = c.center.scaled(1 / c.center.length())
	}
	away = icoPoint{c.center[0], c.center[1], 0}
	if away.length() < 1e-9 {
		away = icoPoint{1, 0, 0}
	}
	away = away.sub(sight.scaled(away.dot(sight)))
	return away.scaled(1 / away.length()), sight
}

// outline is n points of the true sphere's outline, the one farthest from the
// middle first.
func (c lodCase) outline(n int) [][2]float64 {
	away, sight := c.away()
	up := sight.cross(away)
	var points [][2]float64
	for i := range n {
		sin, cos := math.Sincos(2 * math.Pi * float64(i) / float64(n))
		across := away.scaled(cos).plus(up.scaled(sin))
		if !c.perspective {
			points = append(points, c.project(c.center.plus(across.scaled(c.radius))))
			continue
		}
		s := c.radius / c.center.length()
		points = append(points, c.project(sight.scaled(math.Sqrt(1-s*s)).plus(across.scaled(s))))
	}
	return points
}

// farthest projects the vertices of a mesh, turned from basis `from` to basis
// `to`, and returns the largest distance from an outline point to the mesh's
// image. The mesh is convex, so
// its image is the convex hull of its vertices'.
func (c lodCase) farthest(vertices []icoPoint, from, to [3]icoPoint, outline [][2]float64) float64 {
	var points [][2]float64
	for _, v := range vertices {
		p := c.center
		for i := range from {
			p = p.plus(to[i].scaled(v.dot(from[i]) * c.radius))
		}
		points = append(points, c.project(p))
	}
	hull := lodHull(points)
	worst := 0.0
	for _, p := range outline {
		best := math.Inf(1)
		for i, a := range hull {
			b := hull[(i+1)%len(hull)]
			ab, ap := [2]float64{b[0] - a[0], b[1] - a[1]}, [2]float64{p[0] - a[0], p[1] - a[1]}
			k := (ab[0]*ap[0] + ab[1]*ap[1]) / (ab[0]*ab[0] + ab[1]*ab[1])
			k = min(max(k, 0), 1)
			best = min(best, math.Hypot(ap[0]-k*ab[0], ap[1]-k*ab[1]))
		}
		worst = max(worst, best)
	}
	return worst
}

// lodHull is the convex hull by Andrew's algorithm.
func lodHull(points [][2]float64) [][2]float64 {
	slices.SortFunc(points, func(a, b [2]float64) int { return slices.Compare(a[:], b[:]) })
	points = slices.Compact(points)
	var hull [][2]float64
	for range 2 {
		start := len(hull)
		for _, p := range points {
			for len(hull) >= start+2 {
				a, b := hull[len(hull)-2], hull[len(hull)-1]
				if (b[0]-a[0])*(p[1]-a[1])-(b[1]-a[1])*(p[0]-a[0]) > 0 {
					break
				}
				hull = hull[:len(hull)-1]
			}
			hull = append(hull, p)
		}
		hull = hull[:len(hull)-1]
		slices.Reverse(points)
	}
	return hull
}

// TestLodProjectedOutlines projects whole meshes and measures how far their
// outlines are from the true sphere's. No turn of a mesh may exceed the
// error. The worst turn must come close to it, which shows that the error is
// not just large: with the deepest triangle seen edge on, at the side of the
// sphere that is farthest from the middle of the view.
func TestLodProjectedOutlines(t *testing.T) {
	if !native.Available() {
		t.Skip("clang not available")
	}
	draw := rand.New(rand.NewPCG(2027, 1))
	var cases []lodCase
	for i := range 160 {
		c := lodCase{perspective: i%5 != 0, scale: 200 + 2000*draw.Float64(), radius: math.Exp(4*draw.Float64() - 2)}
		// The front of the sphere is from 0.02 to 50 radii away, at up to
		// about 75 degrees from the axis.
		depth := lodNear + c.radius*(1+math.Exp(7.8*draw.Float64()-3.9))
		angle, side := 2*math.Pi*draw.Float64(), depth*math.Tan(1.3*draw.Float64())
		if i%8 == 1 {
			side = 0
		}
		c.center = icoPoint{side * math.Cos(angle), side * math.Sin(angle), -depth}
		cases = append(cases, c)
	}
	errors := lodErrors(t, cases)
	// of each level: every vertex once, and the plane of the deepest triangle
	type shape struct {
		vertices []icoPoint
		normal   icoPoint
		inner    float64
	}
	var shapes []shape
	for _, mesh := range lodMeshes() {
		s := shape{inner: 1}
		seen := map[icoPoint]bool{}
		for _, f := range mesh {
			if n, d := lodPlane(f); d < s.inner {
				s.normal, s.inner = n, d
			}
			for _, v := range f {
				if !seen[v] {
					seen[v] = true
					s.vertices = append(s.vertices, v)
				}
			}
		}
		shapes = append(shapes, s)
	}
	least, most := math.Inf(1), 0.0
	for i, c := range cases {
		outline := c.outline(180)
		away, sight := c.away()
		for level, mesh := range shapes {
			bound := errors[i][level]
			for range 3 {
				from := lodFrame(icoPoint{1, 0, 0}, 0)
				to := lodFrame(icoPoint{draw.NormFloat64(), draw.NormFloat64(), draw.NormFloat64()}, 2*math.Pi*draw.Float64())
				if got := c.farthest(mesh.vertices, from, to, outline); got > bound*(1+1e-9)+1e-9 {
					t.Errorf("case %+v level %d: outline is off by %v, over %v", c, level, got, bound)
				}
			}

			facing := away
			if c.perspective {
				s := mesh.inner * c.radius / c.center.length()
				facing = away.scaled(math.Sqrt(1 - s*s)).sub(sight.scaled(s))
			}
			got := c.farthest(mesh.vertices, lodFrame(mesh.normal, 0), lodFrame(facing, 1), outline)
			if got > bound*(1+1e-9)+1e-9 {
				t.Errorf("case %+v level %d: worst outline is off by %v, over %v", c, level, got, bound)
			}
			if level >= 2 {
				least, most = min(least, got/bound), max(most, got/bound)
			}
		}
	}
	t.Logf("worst outlines are %.3f to %.3f of the error", least, most)
	if least < 0.93 {
		t.Errorf("a worst outline is only %v of the error", least)
	}
}

// TestLodDepth divides one face of the icosahedron, which stands for all 20,
// and finds the deepest triangle of each level. std/lod must allow for it,
// and for the rounding of f32 positions, but for little more.
func TestLodDepth(t *testing.T) {
	if !native.Available() {
		t.Skip("clang not available")
	}
	// one pixel to a radius makes the error the depth
	allowed := lodErrors(t, []lodCase{{scale: 1, radius: 1, center: icoPoint{0, 0, -9}}})[0]
	const levels = 11
	var deepest [levels]float64
	var visit func(f [3]icoPoint, level int)
	visit = func(f [3]icoPoint, level int) {
		_, d := lodPlane(f)
		deepest[level] = max(deepest[level], 1-d)
		if level+1 == levels {
			return
		}
		ab, bc, ca := icoMiddle(f[0], f[1]), icoMiddle(f[1], f[2]), icoMiddle(f[2], f[0])
		for _, part := range [][3]icoPoint{{f[0], ab, ca}, {ab, f[1], bc}, {ca, bc, f[2]}, {ab, bc, ca}} {
			visit(part, level+1)
		}
	}
	visit(icoFaces()[0], 0)
	const rounding = 1.0 / (1 << 23)
	for level, d := range deepest {
		if d+rounding > allowed[level] || (level >= 2 && allowed[level] > d*1.06+rounding*1.01) {
			t.Errorf("level %d is %v deep, and std/lod allows %v", level, d, allowed[level])
		}
	}
}

// TestLodDocsExamples runs the guide's program, which is followed by the text
// it prints.
func TestLodDocsExamples(t *testing.T) {
	blocks := docBlocks(t, filepath.Join("..", "docs", "lod.md"))
	examples := 0
	for i, b := range blocks {
		if b.lang != "kern" {
			continue
		}
		examples++
		if i+1 == len(blocks) || blocks[i+1].lang != "text" {
			t.Fatalf("line %d: no text block with the program's output", b.line)
		}
		if got, want := string(interpretProgram(t, "example.kern", b.code)), blocks[i+1].code; got != want {
			t.Errorf("line %d: prints\n%s\nthe guide says\n%s", b.line, got, want)
		}
	}
	if examples == 0 {
		t.Error("docs/lod.md has no Kern example")
	}
}
