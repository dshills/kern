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

// refineLargeDriver checks measure/subdivide parity and outputs for larger
// meshes that exercise large-bucket sorting, sparse fallback, degenerate sides,
// and error preservation.
const refineLargeDriver = `module driver
import "std/io"
import "std/mesh"
import "std/refine"
import "std/scene"
import "std/str"

func number(buf: view[]u8, pos: edit[usize]) -> i64 {
    while pos < len(buf) && buf[pos] <= 32u8 { pos = pos + 1usize }
    start := pos
    while pos < len(buf) && buf[pos] > 32u8 { pos = pos + 1usize }
    match str.parse_i64(buf[start:pos]) {
        Some(x) => return x
        None => trap()
    }
}

func put(x: usize) {
    print_u64(u64(x))
    print_str(" ")
}

func check_kept(vertices: view[]scene.Vertex, indices: view[]u32, sz: refine.Size) {
    if sz.vertices == 0usize || sz.indices == 0usize { return }
    var results: Vec[scene.Vertex] = Vec[scene.Vertex].new()
    var refined: Vec[u32] = Vec[u32].new()
    var work: Vec[refine.Side] = Vec[refine.Side].new()
    mark_v := scene.vertex(scene.xyz(7.0f32, 7.0f32, 7.0f32), scene.xyz(0.0f32, 0.0f32, 1.0f32))
    for i in 0usize..sz.vertices { results.push(mark_v) }
    for i in 0usize..sz.indices { refined.push(77u32) }
    for i in 0usize..len(indices) { work.push(refine.Side { a: 0u32, b: 0u32, corner: 0u32 }) }

    // One short in results must fail with Capacity and touch neither output.
    match refine.subdivide(vertices, indices, results.as_edit()[0usize:sz.vertices - 1usize], refined.as_edit(), work.as_edit()) {
        Ok(r) => trap()
        Err(e) => {
            match e {
                Capacity => {}
                _ => trap()
            }
        }
    }
    for v in results.as_view() {
        if v.position != mark_v.position || v.normal != mark_v.normal { trap() }
    }
    for x in refined.as_view() { if x != 77u32 { trap() } }

    // One short in refined must fail with Capacity and touch neither output.
    match refine.subdivide(vertices, indices, results.as_edit(), refined.as_edit()[0usize:sz.indices - 1usize], work.as_edit()) {
        Ok(r) => trap()
        Err(e) => {
            match e {
                Capacity => {}
                _ => trap()
            }
        }
    }
    for v in results.as_view() {
        if v.position != mark_v.position || v.normal != mark_v.normal { trap() }
    }
    for x in refined.as_view() { if x != 77u32 { trap() } }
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
        n := usize(number(input.as_view(), pos))
        m := usize(number(input.as_view(), pos))
        var vertices: Vec[scene.Vertex] = Vec[scene.Vertex].new()
        var indices: Vec[u32] = Vec[u32].new()
        for i in 0usize..n {
            x := f32(number(input.as_view(), pos))
            y := f32(number(input.as_view(), pos))
            z := f32(number(input.as_view(), pos))
            vertices.push(scene.vertex(scene.xyz(x, y, z), scene.xyz(0.0f32, 0.0f32, 1.0f32)))
        }
        for i in 0usize..m { indices.push(u32(number(input.as_view(), pos))) }

        var work: Vec[refine.Side] = Vec[refine.Side].new()
        for i in 0usize..m { work.push(refine.Side { a: 0u32, b: 0u32, corner: 0u32 }) }
        var sz: refine.Size = zero()
        match refine.measure(n, indices.as_view(), work.as_edit()) {
            Ok(s) => sz = s
            Err(e) => trap()
        }
        check_kept(vertices.as_view(), indices.as_view(), sz)

        var results: Vec[scene.Vertex] = Vec[scene.Vertex].new()
        var refined: Vec[u32] = Vec[u32].new()
        for i in 0usize..sz.vertices { results.push(scene.vertex(scene.uniform(0.0f32), scene.xyz(0.0f32, 0.0f32, 1.0f32))) }
        for i in 0usize..sz.indices { refined.push(0u32) }
        match refine.subdivide(vertices.as_view(), indices.as_view(), results.as_edit(), refined.as_edit(), work.as_edit()) {
            Ok(r) => {
                if r.size != sz { trap() }
                put(r.size.midpoints)
                put(r.size.vertices)
                put(r.size.indices)
                for k in 0usize..r.size.midpoints {
                    put(usize(work.as_view()[k].a))
                    put(usize(work.as_view()[k].b))
                }
                for v in results.as_view()[0usize:r.size.vertices] {
                    put(usize(v.position.x * 2.0f32))
                    put(usize(v.position.y * 2.0f32))
                    put(usize(v.position.z * 2.0f32))
                }
                for i in refined.as_view()[0usize:r.size.indices] { put(usize(i)) }
            }
            Err(e) => print_str("error")
        }
        println()
    }
    return 0i32
}
`

// TestRefineBucketPaths verifies bucketed sorting (small, large heapsort,
// heavy duplicates, adversarial order), degenerate-only, disjoint soup, and
// sparse vertex-count fallback against the independent Go oracle, including
// measure/subdivide parity and error preservation.
func TestRefineBucketPaths(t *testing.T) {
	if !native.Available() {
		t.Skip("clang not available")
	}
	rng := rand.New(rand.NewSource(20270102))

	type meshCase struct {
		name    string
		pos     [][3]int
		indices []int
	}
	makePos := func(n int) [][3]int {
		p := make([][3]int, n)
		for i := range n {
			p[i] = [3]int{i % 17, (i / 17) % 17, (i * 3) % 13}
		}
		return p
	}

	var cases []meshCase

	// 1. High-degree random hub (vertex 0 has 240 edges -> exercises heapsort).
	{
		const rim = 120
		pos := makePos(rim + 1)
		perm := rng.Perm(rim)
		var idx []int
		for i := range rim {
			a := 1 + perm[i]
			b := 1 + perm[(i+1)%rim]
			idx = append(idx, 0, a, b)
		}
		cases = append(cases, meshCase{"random_hub_240", pos, idx})
	}

	// 2. High-degree hub with heavy duplicates (200 edges on 3 distinct endpoints -> exercises has_pred).
	{
		pos := makePos(8)
		var idx []int
		for i := range 100 {
			b := 1 + (i % 3)
			c := 1 + ((i + 1) % 3)
			idx = append(idx, 0, b, c)
		}
		cases = append(cases, meshCase{"dup_hub_200", pos, idx})
	}

	// 3. Adversarial reverse + organ-pipe large bucket (160 edges in bucket 0).
	{
		const rim = 80
		pos := makePos(rim + 1)
		var idx []int
		for i := range rim {
			a := rim - i
			b := 1 + (i%2)*(rim/2) + (i / 2)
			if b > rim {
				b = rim
			}
			idx = append(idx, 0, a, b)
		}
		cases = append(cases, meshCase{"organ_pipe_hub_160", pos, idx})
	}

	// 4. Sparse vertex buffer (count > len(indices) -> fallback sort_sides/subdivide_sorted).
	{
		pos := makePos(120)
		idx := []int{
			5, 110, 42,
			42, 110, 88,
			110, 5, 99,
			7, 7, 7,
			12, 12, 100,
			0, 119, 60,
			60, 119, 0,
			3, 2, 1,
		}
		cases = append(cases, meshCase{"sparse_fallback", pos, idx})
	}

	// 5. Disjoint triangle soup (count == len(indices)).
	{
		const tris = 30
		pos := makePos(3 * tris)
		var idx []int
		for i := range 3 * tris {
			idx = append(idx, i)
		}
		cases = append(cases, meshCase{"disjoint_soup", pos, idx})
	}

	// 6. All-degenerate triangles (used == 0 with count <= len(indices)).
	{
		pos := makePos(10)
		var idx []int
		for i := range 20 {
			p := i % 10
			idx = append(idx, p, p, p)
		}
		cases = append(cases, meshCase{"all_degenerate", pos, idx})
	}

	// 7. Mixed bucket sizes: 0, 1, 2 (dup and distinct), 3..30, and degenerate corners.
	{
		pos := makePos(45)
		var idx []int
		// Bucket 0: 30 edges; Bucket 5: 1 edge; Bucket 6: 2 distinct; Bucket 7: 2 equal.
		for i := range 15 {
			idx = append(idx, 0, 10+i, 25+i)
		}
		idx = append(idx, 5, 40, 40)
		idx = append(idx, 6, 41, 42)
		idx = append(idx, 7, 43, 43, 7, 43, 43)
		cases = append(cases, meshCase{"mixed_buckets", pos, idx})
	}

	var input strings.Builder
	var want []string
	fmt.Fprintln(&input, len(cases))
	for _, mc := range cases {
		fmt.Fprintln(&input, len(mc.pos), len(mc.indices))
		for _, p := range mc.pos {
			fmt.Fprintln(&input, p[0], p[1], p[2])
		}
		for _, x := range mc.indices {
			fmt.Fprintln(&input, x)
		}
		want = append(want, wantRefined(mc.pos, mc.indices))
	}
	got := strings.Split(strings.TrimRight(runEdgesProgram(t, refineLargeDriver, input.String()), "\n"), "\n")
	if len(got) != len(want) {
		t.Fatalf("%d results, want %d", len(got), len(want))
	}
	for i, mc := range cases {
		if strings.TrimSpace(got[i]) != want[i] {
			t.Fatalf("%s:\ngot  %s\nwant %s", mc.name, got[i], want[i])
		}
	}
}
