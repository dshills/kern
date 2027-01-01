package tests

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dshills/kern/compiler/backend/native"
)

// TestIcosphereSelfhostFixture runs the icosphere fixture through the
// self-hosted compiler. The ordinary fixture harness covers the Go one.
func TestIcosphereSelfhostFixture(t *testing.T) {
	bin := frontBinary(t)
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join("run", "icosphere.out"))
	if err != nil {
		t.Fatal(err)
	}
	for _, opt := range []string{"debug", "release"} {
		t.Run(opt, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
			defer cancel()
			exe := filepath.Join(t.TempDir(), "icosphere")
			build := exec.CommandContext(ctx, bin, "build", "--human", "--opt="+opt, "-o", exe, filepath.Join(root, "tests", "run", "icosphere.kern"))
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

// icosphereLibrary folds the indices, positions and normals of a sphere into
// a checksum, and compares spheres with ones that std/refine divided.
const icosphereLibrary = `module lib
import "std/icosphere"
import "std/refine"
import "std/scene"

func fold(hash: edit[u32], x: u32) { hash = wrapping_mul(hash ^ x, 16777619u32) }

// Components are at most 1 in size, so this keeps their leading 30 bits.
func fold3(hash: edit[u32], v: scene.Vec3) {
    for c in [v.x, v.y, v.z] { fold(hash, u32((f64(c) + 1.0f64) * 1073741824.0f64)) }
}

func digest(level: u32, radius: f32) -> Result[u32, icosphere.Error] {
    var vertices: [642]scene.Vertex = zero()
    var indices: [3840]u32 = zero()
    var coarse: [162]scene.Vertex = zero()
    var coarse_indices: [960]u32 = zero()
    var work: [960]refine.Side = zero()
    size := icosphere.build(level, radius, vertices, indices, coarse, coarse_indices, work)?
    hash := 2166136261u32
    for i in indices[0usize:size.indices] { fold(hash, i) }
    for v in vertices[0usize:size.vertices] {
        fold3(hash, v.position)
        fold3(hash, v.normal)
    }
    return Ok(hash)
}

// The radius is in units of 2^-10. An error gives its place in the union.
extern "C" func icosphere_digest(level: u32, radius: u32) -> u32 {
    match digest(level, f32(radius) / 1024.0f32) {
        Ok(hash) => return hash
        Err(e) => {
            match e {
                Level => return 0u32
                Radius => return 1u32
                Capacity => return 2u32
            }
        }
    }
}

// exact tells -0 from 0. There are no NaNs here.
func exact(a: scene.Vec3, b: scene.Vec3) -> bool {
    return a == b && 1.0f32 / a.x == 1.0f32 / b.x && 1.0f32 / a.y == 1.0f32 / b.y && 1.0f32 / a.z == 1.0f32 / b.z
}

// by_refine divides once and moves the midpoints out to the unit sphere.
func by_refine(vertices: view[]scene.Vertex, indices: view[]u32, results: edit[]scene.Vertex, refined: edit[]u32, work: edit[]refine.Side) -> bool {
    match refine.subdivide(vertices, indices, results, refined, work) {
        Ok(r) => {
            for i in len(vertices)..r.size.vertices { results[i].position = results[i].normal }
            return r.fallbacks == 0usize
        }
        Err(e) => return false
    }
}

// Each level must be, bit for bit, the one before divided by std/refine.
// Checked from level 0 up, that fixes the whole mesh.
func refines(level: u32, radius: f32) -> Result[bool, icosphere.Error] {
    var vertices: [2562]scene.Vertex = zero()
    var indices: [15360]u32 = zero()
    var wanted: [2562]scene.Vertex = zero()
    var wanted_indices: [15360]u32 = zero()
    var coarse: [642]scene.Vertex = zero()
    var coarse_indices: [3840]u32 = zero()
    var work: [3840]refine.Side = zero()
    before := icosphere.build(level - 1u32, 1.0f32, coarse, coarse_indices, wanted, wanted_indices, work)?
    if !by_refine(coarse[0usize:before.vertices], coarse_indices[0usize:before.indices], wanted, wanted_indices, work) { return Ok(false) }
    size := icosphere.build(level, radius, vertices, indices, coarse, coarse_indices, work)?
    for i in 0usize..size.vertices {
        n := wanted[i].normal
        if !exact(vertices[i].normal, n) { return Ok(false) }
        if !exact(vertices[i].position, scene.xyz(n.x * radius, n.y * radius, n.z * radius)) { return Ok(false) }
    }
    for i in 0usize..size.indices { if indices[i] != wanted_indices[i] { return Ok(false) } }
    return Ok(true)
}

extern "C" func icosphere_refines(level: u32, radius: u32) -> u32 {
    match refines(level, f32(radius) / 1024.0f32) {
        Ok(same) => if same { return 1u32 }
        Err(e) => return 2u32
    }
    return 0u32
}

// The last indices must be counted without overflow where usize is 32 bits.
extern "C" func icosphere_indices(level: u32) -> u32 {
    match icosphere.measure(level) {
        Ok(size) => return u32(size.indices)
        Err(e) => return 0u32
    }
}
`

const icosphereHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";

const [path, arch] = process.argv.slice(1);
const lib = openLibrary(
  new WebAssembly.Module(readFileSync(path)),
  {icosphere_digest: ["u32", "u32"], icosphere_refines: ["u32", "u32"], icosphere_indices: ["u32"]},
  arch,
  {icosphere_digest: "u32", icosphere_refines: "u32", icosphere_indices: "u32"},
);
for (const [level, radius, want] of %s) {
  assert.equal(lib.call("icosphere_digest", level, radius), want, "level " + level + " radius " + radius);
}
for (const level of [1, 2, 3, 4]) for (const radius of [1, 777, 1024, 4294967295]) {
  assert.equal(lib.call("icosphere_refines", level, radius), 1, "level " + level + " radius " + radius + " by std/refine");
}
assert.equal(lib.call("icosphere_indices", 13), 4026531840);
assert.equal(lib.call("icosphere_indices", 14), 0);
`

// TestIcosphereWasm requires the same spheres and errors from wasm as from a
// native build, and from both the spheres that std/refine makes.
func TestIcosphereWasm(t *testing.T) {
	if !native.Available() {
		t.Skip("clang not available")
	}
	type call struct{ level, radius int }
	var calls []call
	for level := range 4 {
		for _, radius := range []int{1, 300, 777, 1024} {
			calls = append(calls, call{level, radius})
		}
	}
	errors := []call{{14, 1024}, {1, 0}, {4, 1024}} // Level, Radius, Capacity
	calls = append(calls, errors...)
	var program, pairs strings.Builder
	program.WriteString(icosphereLibrary + "\nfunc main() -> i32 {\n")
	for _, c := range calls {
		fmt.Fprintf(&program, "    print_u64(u64(icosphere_digest(%du32, %du32)))\n    println()\n", c.level, c.radius)
	}
	program.WriteString(`    for level in 1u32..5u32 {
        for radius in [1u32, 777u32, 1024u32, 4294967295u32] { if icosphere_refines(level, radius) != 1u32 { trap() } }
    }
    return 0i32
}
`)
	lines := strings.Fields(runEdgesProgram(t, program.String(), ""))
	if len(lines) != len(calls) {
		t.Fatalf("%d digests, want %d", len(lines), len(calls))
	}
	distinct := map[string]bool{}
	for i, line := range lines {
		distinct[line] = true
		if e := i - (len(calls) - len(errors)); e >= 0 && line != fmt.Sprint(e) {
			t.Errorf("%+v gives %s, want error %d", calls[i], line, e)
		}
		fmt.Fprintf(&pairs, "[%d, %d, %s],", calls[i].level, calls[i].radius, line)
	}
	if len(distinct) != len(calls) {
		t.Fatalf("only %d distinct digests of %d", len(distinct), len(calls))
	}
	testWasmStdLibrary(t, icosphereLibrary, fmt.Sprintf(icosphereHost, "["+pairs.String()+"]"))
}

// TestIcosphereFreestandingCheck fails if std/icosphere gains a hosted
// dependency.
func TestIcosphereFreestandingCheck(t *testing.T) {
	_, write, run := selfhostJSONProject(t)
	write("lib.kern", icosphereLibrary)
	write("kern.mod", `{"entry":"lib.kern","env":"freestanding"}`)
	run(0, new(any), "check", "--env=freestanding")
}

// icosphereDriver prints the vertices and indices of levels 0 to 6, with
// positions in units of 2^-30.
const icosphereDriver = `module driver
import "std/icosphere"
import "std/refine"
import "std/scene"

func put(x: f32) {
    print_i64(i64(f64(x) * 1073741824.0f64))
    print_str(" ")
}

func main() -> i32 {
    for level in 0u32..7u32 {
        match icosphere.measure(level) {
            Ok(s) => {
                blank := scene.vertex(scene.uniform(0.0f32), scene.uniform(0.0f32))
                var vertices: Vec[scene.Vertex] = Vec[scene.Vertex].new()
                var indices: Vec[u32] = Vec[u32].new()
                var coarse: Vec[scene.Vertex] = Vec[scene.Vertex].new()
                var coarse_indices: Vec[u32] = Vec[u32].new()
                var work: Vec[refine.Side] = Vec[refine.Side].new()
                vertices.resize(s.vertices, blank)
                indices.resize(s.indices, 0u32)
                coarse.resize(s.coarse_vertices, blank)
                coarse_indices.resize(s.coarse_indices, 0u32)
                work.resize(s.coarse_indices, refine.Side { a: 0u32, b: 0u32, corner: 0u32 })
                match icosphere.build(level, 1.0f32, vertices.as_edit(), indices.as_edit(), coarse.as_edit(), coarse_indices.as_edit(), work.as_edit()) {
                    Ok(made) => if made != s { return 2i32 }
                    Err(e) => return 1i32
                }
                for v in vertices.as_view() {
                    put(v.position.x)
                    put(v.position.y)
                    put(v.position.z)
                }
                println()
                for i in indices.as_view() {
                    print_u64(u64(i))
                    print_str(" ")
                }
                println()
            }
            Err(e) => return 1i32
        }
    }
    return 0i32
}
`

type icoPoint [3]float64

func (a icoPoint) sub(b icoPoint) icoPoint {
	return icoPoint{a[0] - b[0], a[1] - b[1], a[2] - b[2]}
}

func (a icoPoint) cross(b icoPoint) icoPoint {
	return icoPoint{a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]}
}

func (a icoPoint) dot(b icoPoint) float64 { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }

func (a icoPoint) length() float64 { return math.Sqrt(a.dot(a)) }

func icoMiddle(a, b icoPoint) icoPoint {
	m := icoPoint{a[0] + b[0], a[1] + b[1], a[2] + b[2]}
	n := m.length()
	return icoPoint{m[0] / n, m[1] / n, m[2] / n}
}

// icoFaces finds the faces of an icosahedron by distance alone: three
// corners, each an edge apart. It winds them outwards.
func icoFaces() [][3]icoPoint {
	n := math.Hypot(1, math.Phi)
	s, l := 1/n, math.Phi/n
	var corners []icoPoint
	for _, a := range []float64{-s, s} {
		for _, b := range []float64{-l, l} {
			corners = append(corners, icoPoint{a, b, 0}, icoPoint{0, a, b}, icoPoint{b, 0, a})
		}
	}
	adjacent := func(a, b icoPoint) bool { return math.Abs(a.sub(b).length()-2*s) < 1e-9 }
	var faces [][3]icoPoint
	for i, a := range corners {
		for j, b := range corners[:i] {
			for _, c := range corners[:j] {
				if !adjacent(a, b) || !adjacent(b, c) || !adjacent(c, a) {
					continue
				}
				if b.sub(a).cross(c.sub(a)).dot(a) < 0 {
					faces = append(faces, [3]icoPoint{a, c, b})
				} else {
					faces = append(faces, [3]icoPoint{a, b, c})
				}
			}
		}
	}
	return faces
}

// TestIcosphereOracle compares whole spheres, as sets of triangles, with ones
// made here in f64 without shared vertices, and checks the topology with
// maps.
func TestIcosphereOracle(t *testing.T) {
	if !native.Available() {
		t.Skip("clang not available")
	}
	lines := strings.Split(strings.TrimRight(runEdgesProgram(t, icosphereDriver, ""), "\n"), "\n")
	if len(lines) != 14 {
		t.Fatalf("%d lines, want 14", len(lines))
	}
	want := icoFaces()
	for level := range 7 {
		if level > 0 {
			var finer [][3]icoPoint
			for _, f := range want {
				ab, bc, ca := icoMiddle(f[0], f[1]), icoMiddle(f[1], f[2]), icoMiddle(f[2], f[0])
				finer = append(finer, [3]icoPoint{f[0], ab, ca}, [3]icoPoint{ab, f[1], bc}, [3]icoPoint{ca, bc, f[2]}, [3]icoPoint{ab, bc, ca})
			}
			want = finer
		}
		var vertices []icoPoint
		fields := strings.Fields(lines[2*level])
		for i := 0; i+2 < len(fields); i += 3 {
			var p icoPoint
			for j := range p {
				if _, err := fmt.Sscan(fields[i+j], &p[j]); err != nil {
					t.Fatal(err)
				}
				p[j] /= 1 << 30
			}
			if math.Abs(p.length()-1) > 1e-7 {
				t.Fatalf("level %d: vertex %d is %v from the center", level, i/3, p.length())
			}
			vertices = append(vertices, p)
		}
		var indices []int
		for _, field := range strings.Fields(lines[2*level+1]) {
			var x int
			if _, err := fmt.Sscan(field, &x); err != nil {
				t.Fatal(err)
			}
			indices = append(indices, x)
		}
		if n := 1 << (2 * level); len(vertices) != 10*n+2 || len(indices) != 60*n || len(want) != 20*n {
			t.Fatalf("level %d: %d vertices, %d indices, %d reference triangles", level, len(vertices), len(indices), len(want))
		}

		// Every directed edge once, and its reverse once: closed, manifold
		// and consistently wound.
		directed := map[[2]int]bool{}
		for c, from := range indices {
			to := indices[c-c%3+(c+1)%3]
			if directed[[2]int{from, to}] || from == to {
				t.Fatalf("level %d: edge %d-%d repeated", level, from, to)
			}
			directed[[2]int{from, to}] = true
		}
		valence := map[int]int{}
		for e := range directed {
			if !directed[[2]int{e[1], e[0]}] {
				t.Fatalf("level %d: edge %v is open", level, e)
			}
			valence[e[0]]++
		}
		if len(valence) != len(vertices) || len(vertices)-len(directed)/2+len(indices)/3 != 2 {
			t.Fatalf("level %d: not a sphere", level)
		}
		for v := range vertices {
			degree := 6
			if v < 12 {
				degree = 5
			}
			if valence[v] != degree {
				t.Fatalf("level %d: vertex %d has %d edges, want %d", level, v, valence[v], degree)
			}
		}

		// Triangles are matched by center. Cells are far smaller than the
		// space between centers and far larger than f32 rounding, so a match
		// lies in the same cell or the next.
		const cell = 1e-4
		at := func(f [3]icoPoint) (key [3]int) {
			for j := range key {
				key[j] = int(math.Floor((f[0][j] + f[1][j] + f[2][j]) / 3 / cell))
			}
			return key
		}
		cells := map[[3]int]int{}
		for i, f := range want {
			cells[at(f)] = i
		}
		if len(cells) != len(want) {
			t.Fatalf("level %d: triangles share a cell", level)
		}
		seen := make([]bool, len(want))
		for c := 0; c < len(indices); c += 3 {
			got := [3]icoPoint{vertices[indices[c]], vertices[indices[c+1]], vertices[indices[c+2]]}
			key, found := at(got), false
			for d := range 27 {
				i, ok := cells[[3]int{key[0] + d%3 - 1, key[1] + d/3%3 - 1, key[2] + d/9 - 1}]
				if !ok || seen[i] {
					continue
				}
				for turn := range 3 {
					near := true
					for j := range 3 {
						near = near && got[j].sub(want[i][(j+turn)%3]).length() < 4e-7
					}
					if near {
						seen[i], found = true, true
					}
				}
			}
			if !found {
				t.Fatalf("level %d: triangle %d %v is not in the reference sphere", level, c/3, got)
			}
		}
	}
}

// TestIcosphereDocsExamples runs the guide's programs. Each is followed by
// the text it prints.
func TestIcosphereDocsExamples(t *testing.T) {
	path := filepath.Join("..", "docs", "icosphere.md")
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
