package tests

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"math/big"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dshills/kern/compiler/backend/native"
	"github.com/dshills/kern/compiler/source"
)

// TestSectionSelfhostFixture runs the section fixture through the self-hosted
// compiler. The ordinary fixture harness covers the Go one.
func TestSectionSelfhostFixture(t *testing.T) {
	bin := frontBinary(t)
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join("run", "section_cut.out"))
	if err != nil {
		t.Fatal(err)
	}
	for _, opt := range []string{"debug", "release"} {
		t.Run(opt, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
			defer cancel()
			exe := filepath.Join(t.TempDir(), "section")
			build := exec.CommandContext(ctx, bin, "build", "--human", "--opt="+opt, "-o", exe, filepath.Join(root, "tests", "run", "section_cut.kern"))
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

// sectionLibrary cuts a cube of random corners by a random plane, and folds
// the segments into a checksum. Any corners will do, as the cube stays closed.
const sectionLibrary = `module lib
import "std/geometry"
import "std/scene"
import "std/section"

func random(state: edit[u32]) -> f64 {
    state = wrapping_add(wrapping_mul(state, 1664525u32), 1013904223u32)
    return f64(state >> 8u32) / 16777216.0f64
}

func fold(hash: edit[u32], x: u32) { hash = wrapping_mul(hash ^ x, 16777619u32) }

// Coordinates are below 1 in size, so this keeps their leading 30 bits.
func fold3(hash: edit[u32], v: scene.Vec3) {
    for c in [v.x, v.y, v.z] { fold(hash, u32((f64(c) + 1.0f64) * 1073741824.0f64)) }
}

func digest(seed: u32) -> Result[u32, section.Error] {
    indices := [
        1u32, 3u32, 7u32, 1u32, 7u32, 5u32, 0u32, 4u32, 6u32, 0u32, 6u32, 2u32, 2u32, 6u32, 7u32, 2u32, 7u32, 3u32,
        0u32, 1u32, 5u32, 0u32, 5u32, 4u32, 4u32, 5u32, 7u32, 4u32, 7u32, 6u32, 0u32, 2u32, 3u32, 0u32, 3u32, 1u32
    ]
    state := seed
    var vertices: [8]scene.Vertex = zero()
    for i in 0usize..8usize { vertices[i].position = scene.xyz(f32(random(state) * 0.999f64), f32(random(state) * 0.999f64), f32(random(state) * 0.999f64)) }
    middle := section.wide(vertices[0usize].position).add(section.wide(vertices[7usize].position)).scale(0.5f64)
    plane := section.Plane { point: middle, normal: geometry.vec3(random(state) - 0.5f64, random(state) - 0.5f64, random(state) - 0.5f64) }
    var segments: [12]section.Segment = zero()
    report := section.cut(vertices, indices, plane, 0.0f64, segments)?
    hash := 2166136261u32
    for s in segments[0usize:report.count] {
        fold(hash, s.triangle)
        fold3(hash, s.start)
        fold3(hash, s.end)
    }
    return Ok(hash)
}

extern "C" func section_digest(seed: u32) -> u32 {
    match digest(seed) {
        Ok(hash) => return hash
        Err(e) => return 0u32
    }
}
`

const sectionHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";

const [path, arch] = process.argv.slice(1);
const lib = openLibrary(
  new WebAssembly.Module(readFileSync(path)),
  {section_digest: ["u32"]},
  arch,
  {section_digest: "u32"},
);
for (const [seed, want] of %s) {
  assert.equal(lib.call("section_digest", seed), want, "seed " + seed);
}
`

// TestSectionWasm requires the same segments from wasm as from a native build.
func TestSectionWasm(t *testing.T) {
	if !native.Available() {
		t.Skip("clang not available")
	}
	const seeds = 200
	program := sectionLibrary + fmt.Sprintf(`
func main() -> i32 {
    for seed in 1u32..%du32 {
        print_u64(u64(section_digest(seed)))
        println()
    }
    return 0i32
}
`, seeds+1)
	lines := strings.Fields(runEdgesProgram(t, program, ""))
	if len(lines) != seeds {
		t.Fatalf("%d digests, want %d", len(lines), seeds)
	}
	var pairs strings.Builder
	distinct := map[string]bool{}
	for i, line := range lines {
		if line == "0" {
			t.Fatalf("seed %d was rejected", i+1)
		}
		distinct[line] = true
		fmt.Fprintf(&pairs, "[%d, %s],", i+1, line)
	}
	if len(distinct) != seeds {
		t.Fatalf("only %d distinct digests of %d", len(distinct), seeds)
	}
	testWasmStdLibrary(t, sectionLibrary, fmt.Sprintf(sectionHost, "["+pairs.String()+"]"))
}

// TestSectionFreestandingCheck fails if std/section gains a hosted dependency.
func TestSectionFreestandingCheck(t *testing.T) {
	_, write, run := selfhostJSONProject(t)
	write("lib.kern", sectionLibrary)
	write("kern.mod", `{"entry":"lib.kern","env":"freestanding"}`)
	run(0, new(any), "check", "--env=freestanding")
}

// sectionDriver cuts each mesh in its input and prints, on one line, the
// report and the segments.
const sectionDriver = `module driver
import "std/geometry"
import "std/io"
import "std/scene"
import "std/section"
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

func put(x: usize) {
    print_u64(u64(x))
    print_str(" ")
}

// In units of 2^-40, which is exact for an f32 of size 2^-17 to 2^10.
func put3(v: scene.Vec3) {
    for c in [v.x, v.y, v.z] {
        print_i64(i64(f64(c) * 1099511627776.0f64))
        print_str(" ")
    }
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
        var vertices: [32]scene.Vertex = zero()
        var indices: [192]u32 = zero()
        var results: [64]section.Segment = zero()
        n := usize(number(input.as_view(), pos))
        m := usize(number(input.as_view(), pos))
        var p: [7]f64 = zero()
        for i in 0usize..7usize { p[i] = number(input.as_view(), pos) }
        for i in 0usize..n {
            x := f32(number(input.as_view(), pos))
            y := f32(number(input.as_view(), pos))
            z := f32(number(input.as_view(), pos))
            vertices[i].position = scene.xyz(x, y, z)
        }
        for i in 0usize..m { indices[i] = u32(number(input.as_view(), pos)) }
        plane := section.Plane { point: geometry.vec3(p[0usize], p[1usize], p[2usize]), normal: geometry.vec3(p[3usize], p[4usize], p[5usize]) }
        match section.cut(vertices[0usize:n], indices[0usize:m], plane, p[6usize], results) {
            Ok(r) => {
                put(r.count)
                put(r.points)
                put(r.coplanar)
                for s in results[0usize:r.count] {
                    put(usize(s.triangle))
                    put3(s.start)
                    put3(s.end)
                }
            }
            Err(e) => print_str("error")
        }
        println()
    }
    return 0i32
}
`

type sectionMesh struct {
	pos       [][3]float64
	indices   []int
	point     [3]float64
	normal    [3]float64
	tolerance float64
}

// runSections returns the numbers the driver prints for each mesh.
func runSections(t *testing.T, meshes []sectionMesh) [][]int64 {
	t.Helper()
	var input strings.Builder
	fmt.Fprintln(&input, len(meshes))
	number := func(x float64) { fmt.Fprintln(&input, strconv.FormatFloat(x, 'f', -1, 64)) }
	for _, m := range meshes {
		fmt.Fprintln(&input, len(m.pos), len(m.indices))
		for _, v := range [][3]float64{m.point, m.normal} {
			for _, x := range v {
				number(x)
			}
		}
		number(m.tolerance)
		for _, p := range m.pos {
			for _, x := range p {
				number(x)
			}
		}
		for _, i := range m.indices {
			fmt.Fprintln(&input, i)
		}
	}
	lines := strings.Split(strings.TrimRight(runEdgesProgram(t, sectionDriver, input.String()), "\n"), "\n")
	if len(lines) != len(meshes) {
		t.Fatalf("%d results, want %d", len(lines), len(meshes))
	}
	var out [][]int64
	for i, line := range lines {
		var row []int64
		for _, f := range strings.Fields(line) {
			x, err := strconv.ParseInt(f, 10, 64)
			if err != nil {
				t.Fatalf("mesh %d: %q", i, line)
			}
			row = append(row, x)
		}
		if len(row) < 3 || len(row) != 3+7*int(row[0]) {
			t.Fatalf("mesh %d: %q", i, line)
		}
		out = append(out, row)
	}
	return out
}

const sectionUnit = 1 << 40

// TestSectionOracle compares random integer triangles, with many corners on
// the plane, with exact rational arithmetic. Segments must match in number,
// order and direction.
func TestSectionOracle(t *testing.T) {
	if !native.Available() {
		t.Skip("clang not available")
	}
	rng := rand.New(rand.NewSource(20270101))
	var meshes []sectionMesh
	for range 1500 {
		n := 1 + rng.Intn(16)
		m := sectionMesh{tolerance: 1e-9}
		for range n {
			m.pos = append(m.pos, [3]float64{float64(rng.Intn(9) - 4), float64(rng.Intn(9) - 4), float64(rng.Intn(9) - 4)})
		}
		for range 3 * rng.Intn(21) {
			m.indices = append(m.indices, rng.Intn(n))
		}
		for m.normal == [3]float64{} {
			m.normal = [3]float64{float64(rng.Intn(7) - 3), float64(rng.Intn(7) - 3), float64(rng.Intn(7) - 3)}
		}
		m.point = [3]float64{float64(rng.Intn(5) - 2), float64(rng.Intn(5) - 2), float64(rng.Intn(5) - 2)}
		meshes = append(meshes, m)
	}
	var segments, points, coplanar int64
	for i, got := range runSections(t, meshes) {
		m := meshes[i]
		height := func(v int) int64 {
			var h int64
			for k := range 3 {
				h += int64(m.pos[v][k]-m.point[k]) * int64(m.normal[k])
			}
			return h
		}
		cross := func(a, b int) [3]*big.Rat {
			ha, hb := height(a), height(b)
			var p [3]*big.Rat
			for k := range 3 {
				p[k] = big.NewRat(int64(m.pos[a][k])*hb-int64(m.pos[b][k])*ha, hb-ha)
			}
			return p
		}
		var wantPoints, wantCoplanar int64
		next := 3
		for tri := 0; tri < len(m.indices); tri += 3 {
			var start, end [3]*big.Rat
			cut, on := false, 0
			for j := range 3 {
				a, b := m.indices[tri+j], m.indices[tri+(j+1)%3]
				if height(a) == 0 {
					on++
				}
				if height(a) >= 0 && height(b) < 0 {
					start, cut = cross(a, b), true
				}
				if height(a) < 0 && height(b) >= 0 {
					end = cross(a, b)
				}
			}
			if on == 3 {
				wantCoplanar++
			}
			if !cut {
				continue
			}
			same := true
			for k := range 3 {
				same = same && start[k].Cmp(end[k]) == 0
			}
			if same {
				wantPoints++
				continue
			}
			if next == len(got) || got[next] != int64(tri/3) {
				t.Fatalf("mesh %d %+v: triangle %d: got %v", i, m, tri/3, got)
			}
			for e, p := range [][3]*big.Rat{start, end} {
				for k := range 3 {
					want, _ := p[k].Float64()
					if x := float64(got[next+1+3*e+k]) / sectionUnit; math.Abs(x-want) > 1e-6 {
						t.Fatalf("mesh %d %+v: triangle %d: got %v, want %v to %v", i, m, tri/3, got, start, end)
					}
				}
			}
			next += 7
		}
		if next != len(got) || got[1] != wantPoints || got[2] != wantCoplanar {
			t.Fatalf("mesh %d %+v: got %v, want %d segments, %d points, %d coplanar", i, m, got, (next-3)/7, wantPoints, wantCoplanar)
		}
		segments += got[0]
		points += got[1]
		coplanar += got[2]
	}
	if segments < 1000 || points < 100 || coplanar < 100 {
		t.Fatalf("too few cases: %d segments, %d points, %d coplanar", segments, points, coplanar)
	}
}

// TestSectionClosedLoops cuts closed meshes of uneven f32 positions, some
// through three vertices, where rounding decides the side. At every point as
// many segments must start as end, by exact equality, and every point must be
// within the documented distance of the plane.
func TestSectionClosedLoops(t *testing.T) {
	if !native.Available() {
		t.Skip("clang not available")
	}
	rng := rand.New(rand.NewSource(20270102))
	var meshes []sectionMesh
	for i := range 1500 {
		// A torus of 5 by 5 vertices, far from flat.
		const n = 5
		var m sectionMesh
		offset := 5.0 // so that the driver prints every f32 near it exactly
		if i%2 == 1 {
			offset = 900
		}
		for range n * n {
			var p [3]float64
			for k := range 3 {
				p[k] = float64(float32(offset + 2*rng.Float64() - 1))
			}
			m.pos = append(m.pos, p)
		}
		at := func(u, v int) int { return u%n*n + v%n }
		for u := range n {
			for v := range n {
				m.indices = append(m.indices, at(u, v), at(u+1, v), at(u+1, v+1), at(u, v), at(u+1, v+1), at(u, v+1))
			}
		}
		a, b, c := m.pos[0], m.pos[1], m.pos[n+1]
		m.point = a
		if i%4 < 2 {
			for k := range 3 {
				m.normal[k] = rng.Float64() - 0.5
				m.point[k] = offset + rng.Float64() - 0.5
			}
		} else {
			for k := range 3 {
				x, y := (k+1)%3, (k+2)%3
				m.normal[k] = (b[x]-a[x])*(c[y]-a[y]) - (b[y]-a[y])*(c[x]-a[x])
			}
		}
		if i%3 == 0 {
			m.tolerance = 0.001 * float64(i%5)
		}
		meshes = append(meshes, m)
	}
	total := int64(0)
	for i, got := range runSections(t, meshes) {
		m := meshes[i]
		length := math.Sqrt(m.normal[0]*m.normal[0] + m.normal[1]*m.normal[1] + m.normal[2]*m.normal[2])
		limit := m.tolerance + 901*math.Pow(2, -23)
		balance := map[[3]int64]int{}
		for s := 3; s < len(got); s += 7 {
			start, end := [3]int64(got[s+1:s+4]), [3]int64(got[s+4:s+7])
			if start == end {
				t.Fatalf("mesh %d: segment without length: %v", i, got)
			}
			balance[start]++
			balance[end]--
			h := 0.0
			for k := range 3 {
				h += (float64(start[k])/sectionUnit - m.point[k]) * m.normal[k] / length
			}
			if math.Abs(h) > limit {
				t.Fatalf("mesh %d: %v is %g from the plane", i, start, h)
			}
		}
		for p, b := range balance {
			if b != 0 {
				t.Fatalf("mesh %d: open at %v: %v", i, p, got)
			}
		}
		total += got[0]
	}
	if total < 10000 {
		t.Fatalf("only %d segments", total)
	}
}

// TestSectionDocs runs the first example of docs/section.md and checks the
// others.
func TestSectionDocs(t *testing.T) {
	doc, err := os.ReadFile("../docs/section.md")
	if err != nil {
		t.Fatal(err)
	}
	examples := regexp.MustCompile("(?s)```kern\n(.*?)```").FindAllSubmatch(doc, -1)
	output := regexp.MustCompile("(?s)```text\n(.*?)```").FindSubmatch(doc)
	if len(examples) == 0 || output == nil {
		t.Fatal("docs/section.md has no example with output")
	}
	for i, e := range examples {
		if ds := checkFiles([]*source.File{{Name: "example.kern", Bytes: e[1]}}); len(ds) != 0 {
			t.Errorf("example %d:\n%s", i+1, render(ds))
		}
	}
	if native.Available() && !t.Failed() {
		if got := runEdgesProgram(t, string(examples[0][1]), ""); got != string(output[1]) {
			t.Fatalf("got:\n%s\nwant:\n%s", got, output[1])
		}
	}
}
