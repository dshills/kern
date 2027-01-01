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
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/dshills/kern/compiler/backend/native"
	"github.com/dshills/kern/compiler/source"
)

// TestEdgesSelfhostFixture runs the edges fixture through the self-hosted
// compiler. The ordinary fixture harness covers the Go one.
func TestEdgesSelfhostFixture(t *testing.T) {
	bin := frontBinary(t)
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join("run", "edges_extract.out"))
	if err != nil {
		t.Fatal(err)
	}
	for _, opt := range []string{"debug", "release"} {
		t.Run(opt, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
			defer cancel()
			exe := filepath.Join(t.TempDir(), "edges")
			build := exec.CommandContext(ctx, bin, "build", "--human", "--opt="+opt, "-o", exe, filepath.Join(root, "tests", "run", "edges_extract.kern"))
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

// edgesLibrary makes a bumpy grid with holes, a few reversed triangles and
// some extra ones, and folds the result into a checksum. Slopes are spread
// over the limits, so a target that rounded a turn differently could show.
const edgesLibrary = `module lib
import "std/edges"
import "std/scene"

func random(state: edit[u32]) -> u32 {
    state = wrapping_add(wrapping_mul(state, 1664525u32), 1013904223u32)
    return state >> 8u32
}

extern "C" func edges_digest(seed: u32, limit: f64) -> u32 {
    var vertices: [81]scene.Vertex = zero()
    var indices: [450]u32 = zero()
    var results: [450]edges.Edge = zero()
    var work: [450]edges.Side = zero()
    state := seed
    for i in 0usize..81usize {
        z := f32(random(state) % 4096u32) / 4096.0f32
        vertices[i].position = scene.xyz(f32(i % 9usize), f32(i / 9usize), z)
    }
    n := 0usize
    for cell in 0u32..64u32 {
        a := cell / 8u32 * 9u32 + cell % 8u32
        corners := [a, a + 1u32, a + 10u32, a, a + 10u32, a + 9u32]
        for t in 0usize..2usize {
            if random(state) % 8u32 == 0u32 { continue }
            flip := random(state) % 8u32 == 0u32
            for j in 0usize..3usize {
                k := j
                if flip { k = 2usize - j }
                indices[n] = corners[3usize * t + k]
                n = n + 1usize
            }
        }
    }
    for i in 0usize..30usize {
        indices[n] = random(state) % 81u32
        n = n + 1usize
    }
    match edges.extract(vertices, indices[0usize:n], limit, results, work) {
        Ok(r) => {
            hash := 2166136261u32
            for e in results[0usize:r.count] {
                kind := 0u32
                match e.kind {
                    Boundary => { }
                    Crease => kind = 1u32
                    Nonmanifold => kind = 2u32
                }
                hash = wrapping_mul(hash ^ (e.a * 16384u32 + e.b * 4u32 + kind), 16777619u32)
            }
            return hash ^ u32(r.flipped * 65536usize + r.skipped)
        }
        Err(e) => return 0u32
    }
}
`

const edgesHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";

const [path, arch] = process.argv.slice(1);
const lib = openLibrary(
  new WebAssembly.Module(readFileSync(path)),
  {edges_digest: ["u32", "f64"]},
  arch,
  {edges_digest: "u32"},
);
for (const [seed, limit, want] of %s) {
  assert.equal(lib.call("edges_digest", seed, limit), want, "seed " + seed + " limit " + limit);
}
`

// TestEdgesWasm requires the same edges from wasm as from a native build.
func TestEdgesWasm(t *testing.T) {
	if !native.Available() {
		t.Skip("clang not available")
	}
	var calls, pairs strings.Builder
	var inputs []string
	for seed := 1; seed <= 40; seed++ {
		for _, limit := range []string{"0.0", "0.25", "0.5", "1.0"} {
			fmt.Fprintf(&calls, "    print_u64(u64(edges_digest(%du32, %sf64)))\n    println()\n", seed, limit)
			inputs = append(inputs, fmt.Sprintf("%d, %s", seed, limit))
		}
	}
	program := edgesLibrary + "\nfunc main() -> i32 {\n" + calls.String() + "    return 0i32\n}\n"
	lines := strings.Fields(runEdgesProgram(t, program, ""))
	if len(lines) != len(inputs) {
		t.Fatalf("%d digests, want %d", len(lines), len(inputs))
	}
	distinct := map[string]bool{}
	for i, line := range lines {
		if line == "0" {
			t.Fatalf("%s was rejected", inputs[i])
		}
		distinct[line] = true
		fmt.Fprintf(&pairs, "[%s, %s],", inputs[i], line)
	}
	if len(distinct) < len(lines)*3/4 {
		t.Fatalf("only %d distinct digests of %d", len(distinct), len(lines))
	}
	testWasmStdLibrary(t, edgesLibrary, fmt.Sprintf(edgesHost, "["+pairs.String()+"]"))
}

// TestEdgesFreestandingCheck fails if std/edges gains a hosted dependency.
func TestEdgesFreestandingCheck(t *testing.T) {
	_, write, run := selfhostJSONProject(t)
	write("lib.kern", edgesLibrary)
	write("kern.mod", `{"entry":"lib.kern","env":"freestanding"}`)
	run(0, new(any), "check", "--env=freestanding")
}

func runEdgesProgram(t *testing.T, program, input string) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "edges-program")
	ds, err := native.Build([]*source.File{{Name: "driver.kern", Bytes: []byte(program)}}, bin, native.Options{Opt: "release"})
	if err != nil || len(ds) != 0 {
		t.Fatalf("build: %v\n%s", err, render(ds))
	}
	cmd := exec.CommandContext(t.Context(), bin)
	cmd.Stdin = strings.NewReader(input)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("driver: %v\n%s", err, stderr.String())
	}
	return string(out)
}

// edgesDriver prints the edges of each mesh in its input, by index and then
// welded.
const edgesDriver = `module driver
import "std/edges"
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

func put(r: Result[edges.Report, edges.Error], results: view[]edges.Edge) {
    match r {
        Ok(report) => {
            for e in results[0usize:report.count] {
                match e.kind {
                    Boundary => print_str("b")
                    Crease => print_str("c")
                    Nonmanifold => print_str("n")
                }
                print_u64(u64(e.a))
                print_str("-")
                print_u64(u64(e.b))
                print_str(" ")
            }
            print_str("flipped ")
            print_u64(u64(report.flipped))
            print_str(" skipped ")
            print_u64(u64(report.skipped))
            print_str(" sum ")
            print_bool(report.count == report.boundaries + report.creases + report.nonmanifold)
        }
        Err(e) => print_str("error")
    }
    println()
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
        var vertices: [64]scene.Vertex = zero()
        var indices: [192]u32 = zero()
        var groups: [64]u32 = zero()
        var keys: [64]mesh.Key = zero()
        var results: [192]edges.Edge = zero()
        var work: [192]edges.Side = zero()
        n := usize(number(input.as_view(), pos))
        m := usize(number(input.as_view(), pos))
        limit := number(input.as_view(), pos)
        for i in 0usize..n {
            x := f32(number(input.as_view(), pos))
            y := f32(number(input.as_view(), pos))
            z := f32(number(input.as_view(), pos))
            vertices[i].position = scene.xyz(x, y, z)
        }
        for i in 0usize..m { indices[i] = u32(number(input.as_view(), pos)) }
        r := edges.extract(vertices[0usize:n], indices[0usize:m], limit, results, work)
        put(r, results)
        match mesh.weld(vertices[0usize:n], groups[0usize:n], keys) {
            Ok(distinct) => { }
            Err(e) => return 3i32
        }
        w := edges.extract_welded(vertices[0usize:n], indices[0usize:m], groups[0usize:n], limit, results, work)
        put(w, results)
    }
    return 0i32
}
`

// wantEdges finds the edges without sorting or winding. The turn is pi less
// the angle between the directions in which the two triangles leave their
// edge. near reports whether some turn is too close to the limit to call.
func wantEdges(pos []meshVec, indices, names []int, limit float64) (line string, near bool) {
	type key [2]int
	type use struct {
		forward bool
		away    meshVec
	}
	uses := map[key][]use{}
	skipped := 0
	for t := 0; t < len(indices); t += 3 {
		tri := indices[t : t+3]
		a, b, c := pos[tri[0]], pos[tri[1]], pos[tri[2]]
		n := b.plus(a, -1).cross(c.plus(a, -1))
		if n.dot(n) == 0 { // exact: the coordinates are small integers
			skipped++
			continue
		}
		for j := range 3 {
			p, q, r := tri[j], tri[(j+1)%3], tri[(j+2)%3]
			along := pos[q].plus(pos[p], -1)
			away := pos[r].plus(pos[p], -1)
			away = away.plus(along, -away.dot(along)/along.dot(along)).unit()
			k := key{min(names[p], names[q]), max(names[p], names[q])}
			uses[k] = append(uses[k], use{names[p] < names[q], away})
		}
	}
	var keys []key
	for k := range uses {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		return keys[i][0] < keys[j][0] || keys[i][0] == keys[j][0] && keys[i][1] < keys[j][1]
	})
	var out strings.Builder
	flipped := 0
	for _, k := range keys {
		u := uses[k]
		kind := ""
		switch len(u) {
		case 1:
			kind = "b"
		case 2:
			if u[0].forward == u[1].forward {
				flipped++
			}
			turn := math.Pi - math.Acos(max(-1, min(1, u[0].away.dot(u[1].away))))
			near = near || math.Abs(turn-limit) < 1e-6
			if turn >= limit {
				kind = "c"
			}
		default:
			kind = "n"
		}
		if kind != "" {
			fmt.Fprintf(&out, "%s%d-%d ", kind, k[0], k[1])
		}
	}
	fmt.Fprintf(&out, "flipped %d skipped %d sum true", flipped, skipped)
	return out.String(), near
}

// TestEdgesOracle compares the edges of random small meshes with an
// independent implementation.
func TestEdgesOracle(t *testing.T) {
	if !native.Available() {
		t.Skip("clang not available")
	}
	rng := rand.New(rand.NewSource(20261231))
	const cases = 1000
	var input strings.Builder
	var want []string
	fmt.Fprintln(&input, cases)
	for range cases {
		n, size := 3+rng.Intn(14), 2+rng.Intn(3)
		limit := []float64{0.02, 0.65, 1.2, 1.9, 2.7}[rng.Intn(5)]
		var pos []meshVec
		var own, welded, indices []int
		first := map[meshVec]int{}
		for i := range n {
			p := meshVec{float64(rng.Intn(size)), float64(rng.Intn(size)), float64(rng.Intn(size) - 1)}
			if _, ok := first[p]; !ok {
				first[p] = i
			}
			pos, own, welded = append(pos, p), append(own, i), append(welded, first[p])
		}
		for range rng.Intn(3 * n) {
			indices = append(indices, rng.Intn(n), rng.Intn(n), rng.Intn(n))
		}
		fmt.Fprintln(&input, n, len(indices), limit)
		for _, p := range pos {
			fmt.Fprintln(&input, p[0], p[1], p[2])
		}
		for _, x := range indices {
			fmt.Fprintln(&input, x)
		}
		for _, names := range [][]int{own, welded} {
			line, near := wantEdges(pos, indices, names, limit)
			if near {
				t.Fatalf("a turn is within 1e-6 of the limit %v; choose another", limit)
			}
			want = append(want, line)
		}
	}
	got := strings.Split(strings.TrimSpace(runEdgesProgram(t, edgesDriver, input.String())), "\n")
	if len(got) != len(want) {
		t.Fatalf("%d results, want %d", len(got), len(want))
	}
	seen := map[byte]int{}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("mesh %d, welded %v:\ngot  %s\nwant %s", i/2, i%2 == 1, got[i], want[i])
		}
		for _, f := range strings.Fields(want[i]) {
			if strings.Contains(f, "-") {
				seen[f[0]]++
			}
		}
	}
	for _, kind := range []byte("bcn") {
		if seen[kind] < 500 {
			t.Errorf("only %d edges of kind %c", seen[kind], kind)
		}
	}
	t.Logf("%d boundaries, %d creases, %d nonmanifold", seen['b'], seen['c'], seen['n'])
}
