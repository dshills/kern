package tests

import (
	"bytes"
	"context"
	"encoding/json"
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

// TestSilhouetteSelfhostFixture runs the silhouette fixture through the
// self-hosted compiler. The ordinary fixture harness covers the Go one.
func TestSilhouetteSelfhostFixture(t *testing.T) {
	bin := frontBinary(t)
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join("run", "edges_silhouette.out"))
	if err != nil {
		t.Fatal(err)
	}
	for _, opt := range []string{"debug", "release"} {
		t.Run(opt, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
			defer cancel()
			exe := filepath.Join(t.TempDir(), "silhouette")
			build := exec.CommandContext(ctx, bin, "build", "--human", "--opt="+opt, "-o", exe, filepath.Join(root, "tests", "run", "edges_silhouette.kern"))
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

// silhouetteLibrary prepares a bumpy grid with holes and some reversed and
// extra triangles, then folds its outlines along a camera path into a
// checksum.
const silhouetteLibrary = `module lib
import "std/edges"
import "std/geometry"
import "std/scene"

func random(state: edit[u32]) -> u32 {
    state = wrapping_add(wrapping_mul(state, 1664525u32), 1013904223u32)
    return state >> 8u32
}

func frame(a: edges.Adjacency, faces: view[]edges.Face, links: view[]edges.Link, camera: edges.Camera, lines: edit[]edges.Line) -> Result[edges.Outline, edges.ViewError] {
    return edges.silhouettes(a, faces, links, camera, lines)
}

func ready(vertices: view[]scene.Vertex, indices: view[]u32, faces: edit[]edges.Face, links: edit[]edges.Link) -> Result[edges.Adjacency, edges.Error] {
    return edges.prepare(vertices, indices, faces, links)
}

func fold(hash: u32, x: u32) -> u32 { return wrapping_mul(hash ^ x, 16777619u32) }

extern "C" func silhouette_digest(seed: u32, orthographic: u32) -> u32 {
    var vertices: [81]scene.Vertex = zero()
    var indices: [450]u32 = zero()
    var faces: [150]edges.Face = zero()
    var links: [450]edges.Link = zero()
    var lines: [450]edges.Line = zero()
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
    hash := 2166136261u32
    match ready(vertices, indices[0usize:n], faces, links) {
        Ok(a) => {
            hash = fold(hash, u32(a.flipped * 65536usize + a.skipped))
            for step in 0usize..8usize {
                p := geometry.vec3(2.0f64 * f64(step) - 5.0f64, 3.0f64, 0.37f64 * f64(step) - 1.0f64)
                camera := edges.Camera.Perspective(p)
                if orthographic != 0u32 { camera = edges.Camera.Orthographic(p) }
                match frame(a, faces, links, camera, lines) {
                    Ok(r) => {
                        hash = fold(hash, u32(r.silhouettes))
                        for e in lines[0usize:r.count] {
                            kind := 0u32
                            match e.kind {
                                Silhouette => { }
                                Boundary => kind = 1u32
                                Nonmanifold => kind = 2u32
                            }
                            hash = fold(hash, e.a * 16384u32 + e.b * 4u32 + kind)
                        }
                    }
                    Err(e) => return 0u32
                }
            }
        }
        Err(e) => return 0u32
    }
    return hash
}
`

const silhouetteHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";

const [path, arch] = process.argv.slice(1);
const lib = openLibrary(
  new WebAssembly.Module(readFileSync(path)),
  {silhouette_digest: ["u32", "u32"]},
  arch,
  {silhouette_digest: "u32"},
);
for (const [seed, orthographic, want] of %s) {
  assert.equal(lib.call("silhouette_digest", seed, orthographic), want, "seed " + seed + " orthographic " + orthographic);
}
`

// TestSilhouetteWasm requires the same lines from wasm as from a native build.
func TestSilhouetteWasm(t *testing.T) {
	if !native.Available() {
		t.Skip("clang not available")
	}
	var calls, pairs strings.Builder
	var inputs []string
	for seed := 1; seed <= 40; seed++ {
		for orthographic := range 2 {
			fmt.Fprintf(&calls, "    print_u64(u64(silhouette_digest(%du32, %du32)))\n    println()\n", seed, orthographic)
			inputs = append(inputs, fmt.Sprintf("%d, %d", seed, orthographic))
		}
	}
	program := silhouetteLibrary + "\nfunc main() -> i32 {\n" + calls.String() + "    return 0i32\n}\n"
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
	if len(distinct) != len(lines) {
		t.Fatalf("only %d distinct digests of %d", len(distinct), len(lines))
	}
	testWasmStdLibrary(t, silhouetteLibrary, fmt.Sprintf(silhouetteHost, "["+pairs.String()+"]"))
}

// TestSilhouetteFrameCost fails if a camera change can allocate or sort.
// sort.by calls the function it is given, so a sort is an indirect call.
// Preparing must have one, or the check proves nothing.
func TestSilhouetteFrameCost(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	write("lib.kern", silhouetteLibrary)
	for _, level := range []string{"debug", "release"} {
		reach := func(root string) (label string, costs map[string]int) {
			data := sourceCommand(t, dir, nil, 0, "show-reach", "--opt="+level, "--root="+root, "lib.kern")
			var response struct {
				Result struct {
					Roots []struct {
						Label  string
						Counts map[string]int
					}
				}
			}
			if err := json.Unmarshal(data, &response); err != nil || len(response.Result.Roots) != 1 {
				t.Fatalf("%s %s: %v\n%.2000s", level, root, err, data)
			}
			return response.Result.Roots[0].Label, response.Result.Roots[0].Counts
		}
		label, costs := reach("lib.frame")
		for _, class := range []string{"allocations", "indirect_calls", "foreign_calls"} {
			if n, ok := costs[class]; !ok || n != 0 || label != "proven" {
				t.Errorf("%s: silhouettes is %s to have %d %s, want proven 0", level, label, n, class)
			}
		}
		if _, costs := reach("lib.ready"); costs["indirect_calls"] == 0 {
			t.Errorf("%s: the sort in prepare was not found", level)
		}
	}
	write("kern.mod", `{"entry":"lib.kern","env":"freestanding"}`)
	run(0, new(any), "check", "--env=freestanding")
}

// silhouetteDriver prepares each mesh in its input by index and then welded,
// and prints the lines every camera sees.
const silhouetteDriver = `module driver
import "std/edges"
import "std/geometry"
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

func put(r: Result[edges.Outline, edges.ViewError], lines: view[]edges.Line) {
    match r {
        Ok(outline) => {
            for e in lines[0usize:outline.count] {
                match e.kind {
                    Silhouette => print_str("s")
                    Boundary => print_str("b")
                    Nonmanifold => print_str("n")
                }
                print_u64(u64(e.a))
                print_str("-")
                print_u64(u64(e.b))
                print_str(" ")
            }
            print_u64(u64(outline.silhouettes))
            print_str(" ")
            print_u64(u64(outline.boundaries))
            print_str(" ")
            print_u64(u64(outline.nonmanifold))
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
        var faces: [64]edges.Face = zero()
        var links: [192]edges.Link = zero()
        var welded_faces: [64]edges.Face = zero()
        var welded_links: [192]edges.Link = zero()
        var lines: [192]edges.Line = zero()
        n := usize(number(input.as_view(), pos))
        m := usize(number(input.as_view(), pos))
        cameras := usize(number(input.as_view(), pos))
        for i in 0usize..n {
            x := f32(number(input.as_view(), pos))
            y := f32(number(input.as_view(), pos))
            z := f32(number(input.as_view(), pos))
            vertices[i].position = scene.xyz(x, y, z)
        }
        for i in 0usize..m { indices[i] = u32(number(input.as_view(), pos)) }
        match mesh.weld(vertices[0usize:n], groups[0usize:n], keys) {
            Ok(distinct) => { }
            Err(e) => return 3i32
        }
        match edges.prepare(vertices[0usize:n], indices[0usize:m], faces, links) {
            Ok(a) => {
                match edges.prepare_welded(vertices[0usize:n], indices[0usize:m], groups[0usize:n], welded_faces, welded_links) {
                    Ok(w) => {
                        print_u64(u64(a.flipped))
                        print_str(" ")
                        print_u64(u64(w.flipped))
                        print_str(" ")
                        print_u64(u64(a.skipped))
                        println()
                        for k in 0usize..cameras {
                            orthographic := number(input.as_view(), pos) != 0.0f64
                            x := number(input.as_view(), pos)
                            y := number(input.as_view(), pos)
                            z := number(input.as_view(), pos)
                            camera := edges.Camera.Perspective(geometry.vec3(x, y, z))
                            if orthographic { camera = edges.Camera.Orthographic(geometry.vec3(x, y, z)) }
                            loose := edges.silhouettes(a, faces, links, camera, lines)
                            put(loose, lines)
                            welded := edges.silhouettes(w, welded_faces, welded_links, camera, lines)
                            put(welded, lines)
                        }
                    }
                    Err(e) => return 4i32
                }
            }
            Err(e) => return 5i32
        }
    }
    return 0i32
}
`

type silhouetteCamera struct {
	orthographic bool
	at           meshVec
}

// wantSilhouettes decides every facing with a whole-number determinant, so a
// camera in a triangle's plane gives exactly 0.
func wantSilhouettes(pos []meshVec, indices, names []int, camera silhouetteCamera) (line string, flipped, skipped, edgeOn int) {
	type key [2]int
	type use struct {
		forward bool
		side    float64
	}
	uses := map[key][]use{}
	for t := 0; t < len(indices); t += 3 {
		tri := indices[t : t+3]
		a, b, c := pos[tri[0]], pos[tri[1]], pos[tri[2]]
		n := b.plus(a, -1).cross(c.plus(a, -1))
		if n.dot(n) == 0 {
			skipped++
			continue
		}
		side := n.dot(camera.at.plus(a, -1))
		if camera.orthographic {
			side = -n.dot(camera.at)
		}
		if side == 0 {
			edgeOn++
		}
		for j := range 3 {
			p, q := names[tri[j]], names[tri[(j+1)%3]]
			k := key{min(p, q), max(p, q)}
			uses[k] = append(uses[k], use{p < q, side})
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
	counts := map[string]int{}
	for _, k := range keys {
		u, kind := uses[k], ""
		switch len(u) {
		case 1:
			kind = "b"
		case 2:
			if u[0].forward == u[1].forward {
				flipped++
				u[1].side = -u[1].side
			}
			if (u[0].side > 0) != (u[1].side > 0) {
				kind = "s"
			}
		default:
			kind = "n"
		}
		if kind != "" {
			counts[kind]++
			fmt.Fprintf(&out, "%s%d-%d ", kind, k[0], k[1])
		}
	}
	fmt.Fprintf(&out, "%d %d %d", counts["s"], counts["b"], counts["n"])
	return out.String(), flipped, skipped, edgeOn
}

// TestSilhouetteOracle compares random small meshes, half of them closed,
// with an independent implementation, with several cameras for each
// preparation. In a closed mesh the silhouettes must also form loops.
func TestSilhouetteOracle(t *testing.T) {
	if !native.Available() {
		t.Skip("clang not available")
	}
	rng := rand.New(rand.NewSource(20261231))
	const cases, cameras = 1000, 6
	var input strings.Builder
	var want []string
	closed := map[int]bool{} // lines that must form loops
	edgeOn := 0
	fmt.Fprintln(&input, cases)
	for c := range cases {
		var pos []meshVec
		var own, welded, indices []int
		first := map[meshVec]int{}
		add := func(p meshVec) int {
			if _, ok := first[p]; !ok {
				first[p] = len(pos)
			}
			pos, own, welded = append(pos, p), append(own, len(pos)), append(welded, first[p])
			return len(pos) - 1
		}
		whole := c%2 == 0
		if whole {
			// An octahedron with moved corners, and vertices of its own for
			// every triangle.
			up, down := float64(1+rng.Intn(3)), float64(-1-rng.Intn(3))
			ring := []meshVec{{2, 0, 0}, {0, 2, 0}, {-2, 0, 0}, {0, -2, 0}}
			for i := range ring {
				ring[i] = ring[i].plus(meshVec{0, 0, 1}, float64(rng.Intn(2)))
			}
			for i := range ring {
				p, q := ring[i], ring[(i+1)%4]
				for _, tri := range [][3]meshVec{{p, q, {0, 0, up + 1}}, {q, p, {0, 0, down}}} {
					for _, corner := range tri {
						indices = append(indices, add(corner))
					}
				}
			}
		} else {
			n, size := 3+rng.Intn(14), 2+rng.Intn(3)
			for range n {
				add(meshVec{float64(rng.Intn(size)), float64(rng.Intn(size)), float64(rng.Intn(size) - 1)})
			}
			for range rng.Intn(3 * n) {
				indices = append(indices, rng.Intn(n), rng.Intn(n), rng.Intn(n))
			}
		}
		fmt.Fprintln(&input, len(pos), len(indices), cameras)
		for _, p := range pos {
			fmt.Fprintln(&input, p[0], p[1], p[2])
		}
		for _, x := range indices {
			fmt.Fprintln(&input, x)
		}
		header := len(want)
		want = append(want, "")
		for range cameras {
			camera := silhouetteCamera{orthographic: rng.Intn(2) == 0}
			for camera.at == (meshVec{}) {
				camera.at = meshVec{float64(rng.Intn(13) - 6), float64(rng.Intn(13) - 6), float64(rng.Intn(13) - 6)}
			}
			kind := 0
			if camera.orthographic {
				kind = 1
			}
			fmt.Fprintln(&input, kind, camera.at[0], camera.at[1], camera.at[2])
			loose, f, skipped, on := wantSilhouettes(pos, indices, own, camera)
			joined, g, _, _ := wantSilhouettes(pos, indices, welded, camera)
			edgeOn += on
			want[header] = fmt.Sprint(f, g, skipped)
			if whole {
				closed[len(want)+1] = true
			}
			want = append(want, loose, joined)
		}
	}
	got := strings.Split(strings.TrimSpace(runEdgesProgram(t, silhouetteDriver, input.String())), "\n")
	if len(got) != len(want) {
		t.Fatalf("%d results, want %d", len(got), len(want))
	}
	seen := map[byte]int{}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("mesh %d, line %d:\ngot  %s\nwant %s", i/(1+2*cameras), i%(1+2*cameras), got[i], want[i])
		}
		degree := map[string]int{}
		for _, f := range strings.Fields(got[i]) {
			if a, b, ok := strings.Cut(f, "-"); ok {
				seen[f[0]]++
				degree[a[1:]]++
				degree[b]++
				if closed[i] && f[0] != 's' {
					t.Fatalf("mesh %d is not closed: %s", i/(1+2*cameras), got[i])
				}
			}
		}
		for v, d := range degree {
			if closed[i] && d%2 != 0 {
				t.Fatalf("mesh %d: an odd number of silhouettes meet at %s: %s", i/(1+2*cameras), v, got[i])
			}
		}
	}
	for _, kind := range []byte("sbn") {
		if seen[kind] < 500 {
			t.Errorf("only %d lines of kind %c", seen[kind], kind)
		}
	}
	if edgeOn < 500 {
		t.Errorf("only %d triangles seen edge-on", edgeOn)
	}
	t.Logf("%d silhouettes, %d boundaries, %d nonmanifold, %d triangles edge-on", seen['s'], seen['b'], seen['n'], edgeOn)
}

// TestEdgesDocsExamples runs the guide's programs. Each is followed by the
// text it prints, and one without a main is checked only.
func TestEdgesDocsExamples(t *testing.T) {
	path := filepath.Join("..", "docs", "edges.md")
	blocks := docBlocks(t, path)
	examples := 0
	for i, b := range blocks {
		if b.lang != "kern" {
			continue
		}
		examples++
		code := b.code
		if !strings.Contains(code, "func main(") {
			interpretProgram(t, "example.kern", code+"\nfunc main() -> i32 { return 0i32 }\n")
			continue
		}
		if i+1 == len(blocks) || blocks[i+1].lang != "text" {
			t.Errorf("%s:%d: no text block with the program's output", path, b.line)
			continue
		}
		if got, want := string(interpretProgram(t, "example.kern", code)), blocks[i+1].code; got != want {
			t.Errorf("%s:%d: prints\n%s\nthe guide says\n%s", path, b.line, got, want)
		}
	}
	if examples == 0 {
		t.Errorf("%s has no Kern examples", path)
	}
}
