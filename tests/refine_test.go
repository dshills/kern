package tests

import (
	"bytes"
	"context"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/dshills/kern/compiler/backend/native"
)

// TestRefineSelfhostFixture runs the refine fixture through the self-hosted
// compiler. The ordinary fixture harness covers the Go one.
func TestRefineSelfhostFixture(t *testing.T) {
	bin := frontBinary(t)
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join("run", "refine_subdivide.out"))
	if err != nil {
		t.Fatal(err)
	}
	for _, opt := range []string{"debug", "release"} {
		t.Run(opt, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
			defer cancel()
			exe := filepath.Join(t.TempDir(), "refine")
			build := exec.CommandContext(ctx, bin, "build", "--human", "--opt="+opt, "-o", exe, filepath.Join(root, "tests", "run", "refine_subdivide.kern"))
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

// refineLibrary divides random triangles on random points twice, and folds
// the indices, positions and normals of the result into a checksum.
const refineLibrary = `module lib
import "std/mesh"
import "std/refine"
import "std/scene"

func random(state: edit[u32]) -> u32 {
    state = wrapping_add(wrapping_mul(state, 1664525u32), 1013904223u32)
    return state >> 8u32
}

func fold(hash: edit[u32], x: u32) { hash = wrapping_mul(hash ^ x, 16777619u32) }

// Components are at most 1 in size, so this keeps their leading 30 bits.
func fold3(hash: edit[u32], v: scene.Vec3) {
    for c in [v.x, v.y, v.z] { fold(hash, u32((f64(c) + 1.0f64) * 1073741824.0f64)) }
}

func digest(seed: u32) -> Result[u32, mesh.Error] {
    var vertices: [12]scene.Vertex = zero()
    var indices: [48]u32 = zero()
    var once: [60]scene.Vertex = zero()
    var once_indices: [192]u32 = zero()
    var twice: [252]scene.Vertex = zero()
    var twice_indices: [768]u32 = zero()
    var sums: [12]mesh.Sum = zero()
    var work: [192]refine.Side = zero()
    state := seed
    for i in 0usize..12usize {
        vertices[i].position = scene.xyz(f32(random(state) % 4096u32) / 4096.0f32, f32(random(state) % 4096u32) / 4096.0f32, f32(random(state) % 4096u32) / 4096.0f32)
    }
    for i in 0usize..48usize { indices[i] = random(state) % 12u32 }
    mesh.normals(vertices, indices, sums)?
    a := refine.subdivide(vertices, indices, once, once_indices, work)?
    b := refine.subdivide(once[0usize:a.size.vertices], once_indices, twice, twice_indices, work)?
    hash := 2166136261u32
    for i in twice_indices { fold(hash, i) }
    for v in twice[0usize:b.size.vertices] {
        fold3(hash, v.position)
        fold3(hash, v.normal)
    }
    return Ok(hash)
}

extern "C" func refine_digest(seed: u32) -> u32 {
    match digest(seed) {
        Ok(hash) => return hash
        Err(e) => return 0u32
    }
}
`

const refineHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";

const [path, arch] = process.argv.slice(1);
const lib = openLibrary(
  new WebAssembly.Module(readFileSync(path)),
  {refine_digest: ["u32"]},
  arch,
  {refine_digest: "u32"},
);
for (const [seed, want] of %s) {
  assert.equal(lib.call("refine_digest", seed), want, "seed " + seed);
}
`

// TestRefineWasm requires the same mesh from wasm as from a native build.
func TestRefineWasm(t *testing.T) {
	if !native.Available() {
		t.Skip("clang not available")
	}
	const seeds = 60
	program := refineLibrary + fmt.Sprintf(`
func main() -> i32 {
    for seed in 1u32..%du32 {
        print_u64(u64(refine_digest(seed)))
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
	testWasmStdLibrary(t, refineLibrary, fmt.Sprintf(refineHost, "["+pairs.String()+"]"))
}

// TestRefineFreestandingCheck fails if std/refine gains a hosted dependency.
func TestRefineFreestandingCheck(t *testing.T) {
	_, write, run := selfhostJSONProject(t)
	write("lib.kern", refineLibrary)
	write("kern.mod", `{"entry":"lib.kern","env":"freestanding"}`)
	run(0, new(any), "check", "--env=freestanding")
}

// refineDriver divides each mesh in its input and prints the result, with
// positions doubled so that they are integers.
const refineDriver = `module driver
import "std/io"
import "std/refine"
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

func put(x: usize) {
    print_u64(u64(x))
    print_str(" ")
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
        var vertices: [16]scene.Vertex = zero()
        var indices: [144]u32 = zero()
        var results: [160]scene.Vertex = zero()
        var refined: [576]u32 = zero()
        var work: [144]refine.Side = zero()
        n := usize(number(input.as_view(), pos))
        m := usize(number(input.as_view(), pos))
        for i in 0usize..n {
            x := f32(number(input.as_view(), pos))
            y := f32(number(input.as_view(), pos))
            z := f32(number(input.as_view(), pos))
            vertices[i] = scene.vertex(scene.xyz(x, y, z), scene.xyz(0.0f32, 0.0f32, 1.0f32))
        }
        for i in 0usize..m { indices[i] = u32(number(input.as_view(), pos)) }
        match refine.subdivide(vertices[0usize:n], indices[0usize:m], results, refined, work) {
            Ok(r) => {
                put(r.size.midpoints)
                put(r.size.vertices)
                put(r.size.indices)
                for k in 0usize..r.size.midpoints {
                    put(usize(work[k].a))
                    put(usize(work[k].b))
                }
                for v in results[0usize:r.size.vertices] {
                    put(usize(v.position.x * 2.0f32))
                    put(usize(v.position.y * 2.0f32))
                    put(usize(v.position.z * 2.0f32))
                }
                for i in refined[0usize:r.size.indices] { put(usize(i)) }
            }
            Err(e) => print_str("error")
        }
        println()
    }
    return 0i32
}
`

// wantRefined divides a mesh by looking each edge up in a map, and prints it
// as refineDriver does.
func wantRefined(pos [][3]int, indices []int) string {
	type edge [2]int
	key := func(a, b int) edge { return edge{min(a, b), max(a, b)} }
	number := map[edge]int{}
	var edges []edge
	for t := 0; t < len(indices); t += 3 {
		for j := range 3 {
			k := key(indices[t+j], indices[t+(j+1)%3])
			if _, ok := number[k]; !ok && k[0] != k[1] {
				number[k] = 0
				edges = append(edges, k)
			}
		}
	}
	sort.Slice(edges, func(i, j int) bool {
		return edges[i][0] < edges[j][0] || edges[i][0] == edges[j][0] && edges[i][1] < edges[j][1]
	})
	out := []int{len(edges), len(pos) + len(edges), 4 * len(indices)}
	for i, e := range edges {
		number[e] = len(pos) + i
		out = append(out, e[0], e[1])
	}
	for _, p := range pos {
		out = append(out, 2*p[0], 2*p[1], 2*p[2])
	}
	for _, e := range edges {
		p, q := pos[e[0]], pos[e[1]]
		out = append(out, p[0]+q[0], p[1]+q[1], p[2]+q[2])
	}
	mid := func(a, b int) int {
		if a == b {
			return a
		}
		return number[key(a, b)]
	}
	for t := 0; t < len(indices); t += 3 {
		a, b, c := indices[t], indices[t+1], indices[t+2]
		ab, bc, ca := mid(a, b), mid(b, c), mid(c, a)
		out = append(out, a, ab, ca, ab, b, bc, ca, bc, c, ab, bc, ca)
	}
	return strings.Trim(fmt.Sprint(out), "[]")
}

// TestRefineOracle compares random small meshes, many with repeated corners,
// shared edges and edges used more than twice, with an independent
// implementation.
func TestRefineOracle(t *testing.T) {
	if !native.Available() {
		t.Skip("clang not available")
	}
	rng := rand.New(rand.NewSource(20270101))
	const cases = 1000
	var input strings.Builder
	var want []string
	fmt.Fprintln(&input, cases)
	for range cases {
		n := 1 + rng.Intn(16)
		var pos [][3]int
		var indices []int
		for range n {
			pos = append(pos, [3]int{rng.Intn(9), rng.Intn(9), rng.Intn(9)})
		}
		for range 3 * rng.Intn(3*n+1) {
			indices = append(indices, rng.Intn(n))
		}
		fmt.Fprintln(&input, n, len(indices))
		for _, p := range pos {
			fmt.Fprintln(&input, p[0], p[1], p[2])
		}
		for _, x := range indices {
			fmt.Fprintln(&input, x)
		}
		want = append(want, wantRefined(pos, indices))
	}
	got := strings.Split(strings.TrimRight(runEdgesProgram(t, refineDriver, input.String()), "\n"), "\n")
	if len(got) != len(want) {
		t.Fatalf("%d results, want %d", len(got), len(want))
	}
	for i := range want {
		if strings.TrimSpace(got[i]) != want[i] {
			t.Fatalf("mesh %d:\ngot  %s\nwant %s", i, got[i], want[i])
		}
	}
}
