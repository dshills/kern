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
	"strings"
	"testing"
	"time"

	"github.com/dshills/kern/compiler/backend/native"
	"github.com/dshills/kern/compiler/source"
)

// TestMeshDocsExamples checks every fenced Kern example in docs/mesh.md.
func TestMeshDocsExamples(t *testing.T) {
	doc, err := os.ReadFile("../docs/mesh.md")
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(string(doc), "\n```kern\n")
	if len(parts) < 2 {
		t.Fatal("docs/mesh.md has no fenced Kern examples")
	}
	for i, part := range parts[1:] {
		code, _, ok := strings.Cut(part, "\n```\n")
		if !ok {
			t.Fatalf("docs/mesh.md: example %d is not closed", i+1)
		}
		file := &source.File{Name: "mesh_doc_example.kern", Bytes: []byte(code + "\n")}
		if ds := checkFiles([]*source.File{file}); len(ds) != 0 {
			t.Errorf("docs/mesh.md example %d:\n%s", i+1, render(ds))
		}
	}
}

// TestMeshSelfhostFixtures runs the mesh fixtures through the self-hosted
// compiler. The ordinary fixture harness covers the Go one.
func TestMeshSelfhostFixtures(t *testing.T) {
	bin := frontBinary(t)
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"mesh_normals", "mesh_tangents", "mesh_triangle_normal", "mesh_quality"} {
		want, err := os.ReadFile(filepath.Join("run", name+".out"))
		if err != nil {
			t.Fatal(err)
		}
		for _, opt := range []string{"debug", "release"} {
			t.Run(name+"/"+opt, func(t *testing.T) {
				t.Parallel()
				ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
				defer cancel()
				exe := filepath.Join(t.TempDir(), name)
				build := exec.CommandContext(ctx, bin, "build", "--human", "--opt="+opt, "-o", exe, filepath.Join(root, "tests", "run", name+".kern"))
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
}

// meshLibrary takes two squares, folded along the edge they share and with
// mirrored textures, through every function. Only vertices 2 and 3, on the
// fold, need splitting.
const meshLibrary = `module lib
import "std/mesh"
import "std/scene"

struct State {
    vertices: [16]scene.Vertex
    uvs: [16]scene.Vec2
    tangents: [16]scene.Tangent
    work: [32]mesh.Sum
    keys: [16]mesh.Key
    groups: [16]u32
    sources: [16]u32
    sides: [16]u32
}

func fold(s: edit[State], size: f32) -> Result[usize, mesh.Error] {
    // Columns at x = -1, 0 and 1. The outer two are lower by 1.
    for i in 0usize..3usize {
        x := f32(i) - 1.0f32
        z := 0.0f32
        if i != 1usize { z = -size }
        for j in 0usize..2usize {
            s.vertices[2usize*i + j].position = scene.xyz(x*size, f32(j)*size, z)
            s.uvs[2usize*i + j] = scene.vec2(x*x, f32(j))
        }
    }
    indices := [0u32, 2u32, 3u32, 0u32, 3u32, 1u32, 2u32, 4u32, 5u32, 2u32, 5u32, 3u32]
    groups := mesh.weld(s.vertices[0usize:6usize], s.groups[0usize:6usize], s.keys)?
    mesh.smooth_normals(s.vertices[0usize:6usize], indices, s.groups[0usize:6usize], s.work)?
    added := mesh.split_mirrored(s.vertices[0usize:6usize], s.uvs[0usize:6usize], indices, s.sources, s.sides)?
    n := 6usize + added
    for k in 0usize..added {
        s.vertices[6usize + k] = s.vertices[usize(s.sources[k])]
        s.uvs[6usize + k] = s.uvs[usize(s.sources[k])]
    }
    report := mesh.tangents(s.vertices[0usize:n], s.uvs[0usize:n], indices, s.tangents[0usize:n], s.work)?
    return Ok(100usize*groups + 10usize*added + report.skipped + report.fallbacks + report.mixed)
}

extern "C" func mesh_counts(size: f32) -> u32 {
    var s: State = zero()
    match fold(s, size) {
        Ok(n) => return u32(n)
        Err(e) => return 0u32
    }
}

// Both windings of the same triangle plus a repeated corner.
extern "C" func mesh_quality(size: f32) -> f64 {
    n := scene.xyz(0.0f32, 0.0f32, 1.0f32)
    vertices := [scene.vertex(scene.uniform(0.0f32), n), scene.vertex(scene.xyz(size, 0.0f32, 0.0f32), n), scene.vertex(scene.xyz(0.0f32, size, 0.0f32), n)]
    indices := [0u32, 1u32, 2u32, 0u32, 2u32, 1u32, 0u32, 0u32, 1u32]
    limits := mesh.Limits { height: 0.4f64, smallest: 0.8f64, largest: 1.6f64, lean: 1.57f64 }
    match mesh.quality(vertices, indices, limits) {
        Ok(q) => {
            expect(q.triangles == 3usize && q.degenerate == 1usize && q.unchecked == 0usize)
            expect(q.slivers == 0usize && q.sharp == 2usize && q.blunt == 0usize && q.leaning == 1usize)
            return q.height
        }
        Err(e) => return -1.0f64
    }
}

// Components 0 to 2 are the normal, 3 to 6 the tangent and 7 to 9 the bitangent.
extern "C" func mesh_component(size: f32, vertex: u32, component: u32) -> f32 {
    var s: State = zero()
    match fold(s, size) {
        Ok(n) => { }
        Err(e) => return 99.0f32
    }
    n := s.vertices[usize(vertex)].normal
    t := s.tangents[usize(vertex)]
    b := mesh.bitangent(n, t)
    all := [n.x, n.y, n.z, t.x, t.y, t.z, t.w, b.x, b.y, b.z]
    return all[usize(component)]
}
`

const meshHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";

const [path, arch] = process.argv.slice(1);
const lib = openLibrary(
  new WebAssembly.Module(readFileSync(path)),
  {mesh_quality: ["f32"], mesh_counts: ["f32"], mesh_component: ["f32", "u32", "u32"]},
  arch,
  {mesh_quality: "f64", mesh_counts: "u32", mesh_component: "f32"},
);
const h = Math.SQRT1_2;
// u falls from 1 to 0 towards the fold, then rises again. Vertices 2 and 3
// keep the right, unmirrored side, and 6 and 7 are their mirrored copies.
const want = {
  0: [-h, 0, h, -h, 0, -h, -1, 0, 1, 0],
  2: [0, 0, 1, 1, 0, 0, 1, 0, 1, 0],
  4: [h, 0, h, h, 0, -h, 1, 0, 1, 0],
  6: [0, 0, 1, -1, 0, 0, -1, 0, 1, 0],
};
for (const size of [1, 2 ** -149, 2 ** 127]) {
  assert.ok(Math.abs(lib.call("mesh_quality", size) - 0.5) < 1e-14);
  assert.equal(lib.call("mesh_counts", size), 620, "counts at " + size);
  for (const [vertex, components] of Object.entries(want)) {
    components.forEach((x, i) => {
      for (const v of [Number(vertex), Number(vertex) + 1]) {
        const got = lib.call("mesh_component", size, v, i);
        assert.ok(Math.abs(got - x) < 1e-6, "size " + size + " vertex " + v + " component " + i + ": " + got + ", want " + x);
      }
    });
  }
}
for (const size of [NaN, Infinity]) {
  assert.equal(lib.call("mesh_quality", size), -1);
  assert.equal(lib.call("mesh_counts", size), 0, "rejects " + size);
}
`

func TestMeshWasm(t *testing.T) { testWasmStdLibrary(t, meshLibrary, meshHost) }

// TestMeshFreestandingCheck fails if std/mesh gains a hosted dependency.
func TestMeshFreestandingCheck(t *testing.T) {
	_, write, run := selfhostJSONProject(t)
	write("lib.kern", meshLibrary)
	write("kern.mod", `{"entry":"lib.kern","env":"freestanding"}`)
	run(0, new(any), "check", "--env=freestanding")
}

// meshDriver reads a mesh, welds and smooths it, computes tangents, splits
// it and computes them again. It prints every result for the oracle.
const meshDriver = `module driver
import "std/io"
import "std/mesh"
import "std/scene"
import "std/str"

func number(buf: view[]u8, pos: edit[usize]) -> f64 {
    while pos < len(buf) && buf[pos] <= 32u8 { pos = pos + 1usize }
    start := pos
    while pos < len(buf) && buf[pos] > 32u8 { pos = pos + 1usize }
    match str.parse_f64(buf[start:pos]) {
        Some(x) => return x
        None => trap()
    }
}

func put(s: edit[str.String], x: f64) { s.push_f64(x); s.push_str(" ") }

func put_report(s: edit[str.String], r: mesh.Report) {
    put(s, f64(r.skipped))
    put(s, f64(r.fallbacks))
    put(s, f64(r.mixed))
}

func put_tangent(s: edit[str.String], t: scene.Tangent) {
    put(s, f64(t.x))
    put(s, f64(t.y))
    put(s, f64(t.z))
    put(s, f64(t.w))
}

func one(buf: view[]u8, pos: edit[usize], s: edit[str.String]) -> Result[(), mesh.Error] {
    var vertices: [64]scene.Vertex = zero()
    var uvs: [64]scene.Vec2 = zero()
    var indices: [192]u32 = zero()
    var tangents: [64]scene.Tangent = zero()
    var work: [128]mesh.Sum = zero()
    var keys: [64]mesh.Key = zero()
    var groups: [32]u32 = zero()
    var sources: [32]u32 = zero()
    var sides: [64]u32 = zero()
    n := usize(number(buf, pos))
    m := usize(number(buf, pos))
    for i in 0usize..n {
        x := f32(number(buf, pos))
        y := f32(number(buf, pos))
        z := f32(number(buf, pos))
        vertices[i].position = scene.xyz(x, y, z)
        u := f32(number(buf, pos))
        v := f32(number(buf, pos))
        uvs[i] = scene.vec2(u, v)
    }
    for i in 0usize..m { indices[i] = u32(number(buf, pos)) }
    put(s, f64(mesh.weld(vertices[0usize:n], groups[0usize:n], keys)?))
    put_report(s, mesh.smooth_normals(vertices[0usize:n], indices[0usize:m], groups[0usize:n], work)?)
    for i in 0usize..n {
        put(s, f64(vertices[i].normal.x))
        put(s, f64(vertices[i].normal.y))
        put(s, f64(vertices[i].normal.z))
    }
    put_report(s, mesh.tangents(vertices[0usize:n], uvs[0usize:n], indices[0usize:m], tangents[0usize:n], work)?)
    added := mesh.split_mirrored(vertices[0usize:n], uvs[0usize:n], indices[0usize:m], sources, sides)?
    put(s, f64(added))
    for k in 0usize..added {
        vertices[n + k] = vertices[usize(sources[k])]
        uvs[n + k] = uvs[usize(sources[k])]
        put(s, f64(sources[k]))
    }
    n = n + added
    for i in 0usize..m { put(s, f64(indices[i])) }
    put_report(s, mesh.tangents(vertices[0usize:n], uvs[0usize:n], indices[0usize:m], tangents[0usize:n], work)?)
    for i in 0usize..n { put_tangent(s, tangents[i]) }
    return Ok(())
}

func main() -> i32 {
    var input: Vec[u8] = Vec[u8].new()
    match io.read_stdin() {
        Ok(b) => input = b
        Err(e) => return 2i32
    }
    pos := 0usize
    cases := usize(number(input.as_view(), pos))
    for c in 0usize..cases {
        s := str.String.new()
        match one(input.as_view(), pos, s) {
            Ok(u) => { }
            Err(e) => return 3i32
        }
        print_str(s.as_view())
        println()
    }
    return 0i32
}
`

type meshVec [3]float64

func (a meshVec) plus(b meshVec, k float64) meshVec {
	return meshVec{a[0] + k*b[0], a[1] + k*b[1], a[2] + k*b[2]}
}
func (a meshVec) dot(b meshVec) float64 { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }
func (a meshVec) cross(b meshVec) meshVec {
	return meshVec{a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]}
}
func (a meshVec) unit() meshVec { return meshVec{}.plus(a, 1/math.Sqrt(a.dot(a))) }
func (a meshVec) near(b meshVec) bool {
	d := a.plus(b, -1)
	return d.dot(d) < 1e-11
}

// meshCase is a mesh over small integers. Whether a triangle has an area is
// then exact, and repeated points, lines, flipped and mirrored triangles and
// two-sided sheets are all common.
type meshCase struct {
	pos     []meshVec
	uv      [][2]float64
	indices []int
}

// corner is the oracle's view of one triangle corner.
type meshCorner struct {
	vertex int
	angle  float64
	normal meshVec
	along  meshVec // the gradient of u, unnormalized
	side   float64 // the sign of the area in texture space, or 0
}

// corners solves for the gradients directly instead of repeating the
// library's edge formula, and takes angles from their cosines.
func (m *meshCase) corners() (out [][]meshCorner, flat int) {
	for t := 0; t < len(m.indices); t += 3 {
		var tri []meshCorner
		tv := m.indices[t : t+3]
		a, b, c := m.pos[tv[0]], m.pos[tv[1]], m.pos[tv[2]]
		e, f := b.plus(a, -1), c.plus(a, -1)
		n := e.cross(f)
		if n.dot(n) == 0 {
			flat++
			out = append(out, nil)
			continue
		}
		u1, v1 := m.uv[tv[1]][0]-m.uv[tv[0]][0], m.uv[tv[1]][1]-m.uv[tv[0]][1]
		u2, v2 := m.uv[tv[2]][0]-m.uv[tv[0]][0], m.uv[tv[2]][1]-m.uv[tv[0]][1]
		det := u1*v2 - u2*v1
		side, along := 0.0, meshVec{}
		if det != 0 {
			// dP/du: the step in the plane that changes u by 1 and v by 0.
			side = math.Copysign(1, det)
			along = meshVec{}.plus(e, v2/det).plus(f, -v1/det)
		}
		for j := range 3 {
			p, q, r := m.pos[tv[j]], m.pos[tv[(j+1)%3]], m.pos[tv[(j+2)%3]]
			angle := math.Acos(max(-1, min(1, q.plus(p, -1).unit().dot(r.plus(p, -1).unit()))))
			tri = append(tri, meshCorner{tv[j], angle, n.unit(), along, side})
		}
		out = append(out, tri)
	}
	return out, flat
}

func randomMesh(rng *rand.Rand) *meshCase {
	m := &meshCase{}
	n := 3 + rng.Intn(20)
	size := 2 + rng.Intn(4)
	for range n {
		m.pos = append(m.pos, meshVec{float64(rng.Intn(size)), float64(rng.Intn(size)), float64(rng.Intn(size) - 1)})
		m.uv = append(m.uv, [2]float64{float64(rng.Intn(size)) - 1, float64(rng.Intn(size))})
	}
	for range rng.Intn(2 * n) {
		m.indices = append(m.indices, rng.Intn(n), rng.Intn(n), rng.Intn(n))
	}
	return m
}

// TestMeshOracle compares welding, normals, splitting and tangents with an
// independent implementation on random small meshes.
func TestMeshOracle(t *testing.T) {
	if !native.Available() {
		t.Skip("clang not available")
	}
	rng := rand.New(rand.NewSource(20261231))
	cases := make([]*meshCase, 400)
	var input strings.Builder
	fmt.Fprintln(&input, len(cases))
	for i := range cases {
		m := randomMesh(rng)
		cases[i] = m
		fmt.Fprintln(&input, len(m.pos), len(m.indices))
		for j, p := range m.pos {
			fmt.Fprintln(&input, p[0], p[1], p[2], m.uv[j][0], m.uv[j][1])
		}
		for _, x := range m.indices {
			fmt.Fprintln(&input, x)
		}
	}
	bin := filepath.Join(t.TempDir(), "mesh-oracle")
	ds, err := native.Build([]*source.File{{Name: "driver.kern", Bytes: []byte(meshDriver)}}, bin, native.Options{Opt: "release"})
	if err != nil || len(ds) != 0 {
		t.Fatalf("build: %v\n%s", err, render(ds))
	}
	cmd := exec.CommandContext(t.Context(), bin)
	cmd.Stdin = strings.NewReader(input.String())
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("driver: %v\n%s", err, stderr.String())
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != len(cases) {
		t.Fatalf("%d results for %d meshes", len(lines), len(cases))
	}
	var seen struct{ flat, cancelled, mixed, mirrored, tangents int }
	for i, m := range cases {
		fields := strings.Fields(lines[i])
		next := func() float64 {
			t.Helper()
			if len(fields) == 0 {
				t.Fatalf("mesh %d: result ends early", i)
			}
			x := parseOracleFloat(t, fields[0], "mesh result")
			fields = fields[1:]
			return x
		}
		want := func(label string, x int) {
			t.Helper()
			if got := next(); got != float64(x) {
				t.Fatalf("mesh %d %+v: %s is %v, want %d", i, *m, label, got, x)
			}
		}
		vec := func() meshVec { return meshVec{next(), next(), next()} }

		distinct := map[meshVec]meshVec{}
		for _, p := range m.pos {
			distinct[p] = meshVec{}
		}
		used := map[meshVec]bool{} // positions at a corner of a triangle with an area
		triangles, flat := m.corners()
		for _, tri := range triangles {
			for _, c := range tri {
				p := m.pos[c.vertex]
				distinct[p] = distinct[p].plus(c.normal, c.angle)
				used[p] = true
			}
		}
		normals := make([]meshVec, len(m.pos))
		fallbacks := 0
		for j, p := range m.pos {
			if s := distinct[p]; s.dot(s) > 1e-16 {
				normals[j] = s.unit()
			} else {
				normals[j] = meshVec{0, 0, 1}
				fallbacks++
			}
		}
		want("positions", len(distinct))
		want("flat triangles", flat)
		want("normal fallbacks", fallbacks)
		want("mixed normals", 0)
		for j := range normals {
			if got := vec(); !got.near(normals[j]) {
				t.Fatalf("mesh %d %+v: normal %d is %v, want %v", i, *m, j, got, normals[j])
			}
		}

		// Which sides use each vertex, before the normal has its say.
		positive, negative := map[int]bool{}, map[int]bool{}
		skipped := 0
		for _, tri := range triangles {
			if tri == nil || tri[0].side == 0 {
				skipped++
				continue
			}
			for _, c := range tri {
				if c.side > 0 {
					positive[c.vertex] = true
				} else {
					negative[c.vertex] = true
				}
			}
		}
		want("skipped before splitting", skipped)
		next() // fallbacks at shared vertices depend on ties; checked below
		mixed := int(next())

		var sources []int
		moved := map[int]int{}
		for j := range m.pos {
			if positive[j] && negative[j] {
				moved[j] = len(m.pos) + len(sources)
				sources = append(sources, j)
			}
		}
		// A corner whose normal lies along u counts for the split only.
		if mixed > len(sources) {
			t.Fatalf("mesh %d: %d mixed vertices, but only %d to split", i, mixed, len(sources))
		}
		want("added vertices", len(sources))
		for _, s := range sources {
			want("source", s)
			normals = append(normals, normals[s])
		}
		sums := make([]meshVec, len(normals))
		sides := make([]float64, len(normals))
		for t3, tri := range triangles {
			for j := range 3 {
				v := m.indices[3*t3+j]
				if tri != nil && tri[j].side < 0 {
					if to, ok := moved[v]; ok {
						v = to
					}
				}
				want("index", v)
				if tri == nil || tri[j].side == 0 {
					continue
				}
				n, d := normals[v], tri[j].along.unit()
				d = d.plus(n, -d.dot(n))
				if d.dot(d) > 1e-10 {
					sums[v] = sums[v].plus(d.unit(), tri[j].angle)
					sides[v] = tri[j].side
				}
			}
		}
		fallbacks = 0
		for _, s := range sums {
			if s.dot(s) <= 1e-16 {
				fallbacks++
			}
		}
		want("skipped after splitting", skipped)
		want("tangent fallbacks", fallbacks)
		want("mixed after splitting", 0)
		for j, s := range sums {
			got, w := vec(), next()
			if math.Abs(got.dot(got)-1) > 1e-6 || math.Abs(got.dot(normals[j])) > 1e-6 {
				t.Fatalf("mesh %d: tangent %d, %v, is not a unit vector perpendicular to %v", i, j, got, normals[j])
			}
			if s.dot(s) <= 1e-16 {
				if w != 1 {
					t.Fatalf("mesh %d: fallback tangent %d has w = %v", i, j, w)
				}
				continue
			}
			if !got.near(s.unit()) || w != sides[j] {
				t.Fatalf("mesh %d %+v: tangent %d is %v %v, want %v %v", i, *m, j, got, w, s.unit(), sides[j])
			}
			seen.tangents++
			if w < 0 {
				seen.mirrored++
			}
		}
		if len(fields) != 0 {
			t.Fatalf("mesh %d: %d extra fields", i, len(fields))
		}
		seen.flat += flat
		seen.mixed += mixed
		// Every contribution is non-zero, so a used position without a sum had
		// its normals cancel. The sum itself cannot tell: whether it is exactly
		// zero or only tiny depends on whether Go fuses multiply-adds.
		for p := range used {
			if s := distinct[p]; s.dot(s) <= 1e-16 {
				seen.cancelled++
			}
		}
	}
	t.Logf("%+v", seen)
	if seen.flat == 0 || seen.cancelled == 0 || seen.mixed == 0 || seen.mirrored == 0 || seen.tangents == seen.mirrored {
		t.Fatalf("the random meshes miss a case: %+v", seen)
	}
}
