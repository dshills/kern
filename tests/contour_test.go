package tests

import (
	"bytes"
	"context"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dshills/kern/compiler/backend/native"
	"github.com/dshills/kern/compiler/source"
)

// TestContourSelfhostFixture runs the contour fixture through the self-hosted
// compiler. The ordinary fixture harness covers the Go one.
func TestContourSelfhostFixture(t *testing.T) {
	bin := frontBinary(t)
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join("run", "contour_join.out"))
	if err != nil {
		t.Fatal(err)
	}
	for _, opt := range []string{"debug", "release"} {
		t.Run(opt, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
			defer cancel()
			exe := filepath.Join(t.TempDir(), "contour")
			build := exec.CommandContext(ctx, bin, "build", "--human", "--opt="+opt, "-o", exe, filepath.Join(root, "tests", "run", "contour_join.kern"))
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

// contourLibrary slices a torus of random corners, which stays closed, adds
// random segments on a small grid in some seeds, and folds the joined result
// into a checksum.
const contourLibrary = `module lib
import "std/contour"
import "std/geometry"
import "std/scene"
import "std/section"

func random(state: edit[u32]) -> u32 {
    state = wrapping_add(wrapping_mul(state, 1664525u32), 1013904223u32)
    return state >> 8u32
}

func fraction(state: edit[u32]) -> f64 { return f64(random(state)) / 16777216.0f64 }

func fold(hash: edit[u32], x: u32) { hash = wrapping_mul(hash ^ x, 16777619u32) }

// Coordinates are from 0 to 4, so this keeps their leading 30 bits.
func fold3(hash: edit[u32], v: scene.Vec3) { for c in [v.x, v.y, v.z] { fold(hash, u32(f64(c) * 268435456.0f64)) } }

func end_code(e: contour.End) -> u32 {
    match e {
        Joined => return 0u32
        Free => return 1u32
        Junction => return 2u32
    }
}

func torus(state: edit[u32], segments: edit[]section.Segment) -> usize {
    var vertices: [25]scene.Vertex = zero()
    var indices: [150]u32 = zero()
    for i in 0usize..25usize { vertices[i].position = scene.xyz(f32(fraction(state) + 1.0f64), f32(fraction(state) + 1.0f64), f32(fraction(state) + 1.0f64)) }
    for cell in 0u32..25u32 {
        u := cell / 5u32
        v := cell % 5u32
        right := (u + 1u32) % 5u32
        up := (v + 1u32) % 5u32
        corners := [u * 5u32 + v, right * 5u32 + v, right * 5u32 + up, u * 5u32 + v, right * 5u32 + up, u * 5u32 + up]
        for j in 0usize..6usize { indices[usize(cell) * 6usize + j] = corners[j] }
    }
    normal := geometry.vec3(fraction(state) - 0.5f64, fraction(state) - 0.5f64, fraction(state) - 0.5f64)
    plane := section.Plane { point: geometry.vec3(1.5f64, 1.5f64, 1.5f64), normal: normal }
    match section.cut(vertices, indices, plane, 0.0f64, segments) {
        Ok(r) => return r.count
        Err(e) => trap()
    }
}

struct Joined { count: usize; results: [96]section.Segment; paths: [96]contour.Path; report: contour.Report }

func make(seed: u32, segments: edit[]section.Segment) -> Joined {
    state := seed
    var made: Joined = zero()
    made.count = torus(state, segments)
    if seed % 3u32 == 0u32 {
        for i in 0usize..40usize {
            segments[made.count] = section.Segment { start: scene.xyz(f32(random(state) % 4u32), f32(random(state) % 4u32), 0.0f32), end: scene.xyz(f32(random(state) % 4u32), f32(random(state) % 4u32), 0.0f32), triangle: 50u32 + u32(i) }
            made.count = made.count + 1usize
        }
    }
    var work: [96]contour.Link = zero()
    match contour.join(segments[0usize:made.count], made.results, made.paths, work) {
        Ok(r) => made.report = r
        Err(e) => trap()
    }
    return made
}

extern "C" func contour_digest(seed: u32) -> u32 {
    var segments: [96]section.Segment = zero()
    made := make(seed, segments)
    hash := 2166136261u32
    fold(hash, u32(made.report.junctions))
    for p in made.paths[0usize:made.report.paths] {
        fold(hash, u32(p.count) * 9u32 + end_code(p.start) * 3u32 + end_code(p.finish))
        for s in made.results[p.first:p.first + p.count] {
            fold(hash, s.triangle)
            fold3(hash, s.start)
            fold3(hash, s.end)
        }
    }
    return hash
}
`

const contourHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";

const [path, arch] = process.argv.slice(1);
const lib = openLibrary(
  new WebAssembly.Module(readFileSync(path)),
  {contour_digest: ["u32"]},
  arch,
  {contour_digest: "u32"},
);
for (const [seed, want] of %s) {
  assert.equal(lib.call("contour_digest", seed), want, "seed " + seed);
}
`

// TestContourWasm requires the same paths from wasm as from a native build.
func TestContourWasm(t *testing.T) {
	if !native.Available() {
		t.Skip("clang not available")
	}
	const seeds = 200
	program := contourLibrary + fmt.Sprintf(`
func main() -> i32 {
    for seed in 1u32..%du32 {
        print_u64(u64(contour_digest(seed)))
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
		distinct[line] = true
		fmt.Fprintf(&pairs, "[%d, %s],", i+1, line)
	}
	if len(distinct) != seeds {
		t.Fatalf("only %d distinct digests of %d", len(distinct), seeds)
	}
	testWasmStdLibrary(t, contourLibrary, fmt.Sprintf(contourHost, "["+pairs.String()+"]"))
}

// TestContourFreestandingCheck fails if std/contour gains a hosted dependency.
func TestContourFreestandingCheck(t *testing.T) {
	_, write, run := selfhostJSONProject(t)
	write("lib.kern", contourLibrary)
	write("kern.mod", `{"entry":"lib.kern","env":"freestanding"}`)
	run(0, new(any), "check", "--env=freestanding")
}

// contourPrint writes segments as integers, in units of 2^-40, which is exact
// for an f32 of size 2^-17 to 2^22.
const contourPrint = `
func put(x: usize) {
    print_u64(u64(x))
    print_str(" ")
}

func put_segment(s: section.Segment) {
    for c in [s.start.x, s.start.y, s.start.z, s.end.x, s.end.y, s.end.z] {
        print_i64(i64(f64(c) * 1099511627776.0f64))
        print_str(" ")
    }
    put(usize(s.triangle))
}

func put_result(r: contour.Report, paths: view[]contour.Path, results: view[]section.Segment) {
    for n in [r.count, r.paths, r.loops, r.cancelled, r.points, r.junctions, r.gaps] { put(n) }
    for p in paths[0usize:r.paths] {
        put(p.first)
        put(p.count)
        if p.closed { put(1usize) } else { put(0usize) }
        for e in [p.start, p.finish] {
            match e {
                Joined => put(0usize)
                Free => put(1usize)
                Junction => put(2usize)
            }
        }
    }
    for s in results[0usize:r.count] { put_segment(s) }
    println()
}
`

const contourDriver = `module driver
import "std/contour"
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

func main() -> i32 {
    var input: Vec[u8] = Vec[u8].new()
    match io.read_stdin() {
        Ok(b) => input = b
        Err(e) => return 2i32
    }
    pos := 0usize
    cases := usize(number(input.as_view(), pos))
    for c in 0usize..cases {
        var segments: [64]section.Segment = zero()
        var results: [64]section.Segment = zero()
        var paths: [64]contour.Path = zero()
        var work: [64]contour.Link = zero()
        n := usize(number(input.as_view(), pos))
        for i in 0usize..n {
            var v: [6]f32 = zero()
            for j in 0usize..6usize { v[j] = f32(number(input.as_view(), pos)) }
            segments[i] = section.Segment { start: scene.xyz(v[0usize], v[1usize], v[2usize]), end: scene.xyz(v[3usize], v[4usize], v[5usize]), triangle: u32(number(input.as_view(), pos)) }
        }
        match contour.join(segments[0usize:n], results, paths, work) {
            Ok(r) => put_result(r, paths, results)
            Err(e) => return 3i32
        }
    }
    return 0i32
}
` + contourPrint

const contourUnit = 1 << 40

// contourSegment is start, end and triangle, in the order put_segment prints.
type contourSegment [7]int64

func (s contourSegment) start() [3]int64 { return [3]int64(s[:3]) }
func (s contourSegment) end() [3]int64   { return [3]int64(s[3:6]) }

// contourOracle is the line put_result should print, from the documented
// rules by way of maps. It also describes the paths.
func contourOracle(segments []contourSegment) (line []int64, loops, open, junctions, cancelled int) {
	type direction [6]int64
	sorted := slices.Clone(segments)
	slices.SortFunc(sorted, func(a, b contourSegment) int { return slices.Compare(a[:], b[:]) })
	number := map[direction]int{}
	points := 0
	for _, s := range sorted {
		if s.start() == s.end() {
			points++
		} else {
			number[direction(s[:6])]++
		}
	}
	var kept []contourSegment
	taken := map[direction]int{}
	from := map[[3]int64][]contourSegment{}
	into := map[[3]int64]int{}
	for _, s := range sorted {
		if s.start() == s.end() {
			continue
		}
		d := direction(s[:6])
		back := direction{d[3], d[4], d[5], d[0], d[1], d[2]}
		taken[d]++
		if taken[d] > number[d]-number[back] {
			cancelled++
			continue
		}
		kept = append(kept, s)
		from[s.start()] = append(from[s.start()], s)
		into[s.end()]++
	}
	const joined, free, junction = 0, 1, 2
	kind := func(p [3]int64) int64 {
		switch in, out := into[p], len(from[p]); {
		case in == 1 && out == 1:
			return joined
		case in+out == 1:
			return free
		}
		return junction
	}
	seen := map[[3]int64]bool{}
	gaps := 0
	for _, s := range kept {
		for _, p := range [][3]int64{s.start(), s.end()} {
			if !seen[p] {
				seen[p] = true
				switch kind(p) {
				case free:
					gaps++
				case junction:
					junctions++
				}
			}
		}
	}
	type path struct {
		closed        bool
		start, finish int64
		segments      []contourSegment
	}
	// The points that a path runs through belong to one path only.
	through := map[[3]int64]bool{}
	walk := func(s contourSegment) path {
		p := path{start: kind(s.start()), segments: []contourSegment{s}}
		for kind(s.end()) == joined && s.end() != p.segments[0].start() {
			through[s.end()] = true
			s = from[s.end()][0]
			p.segments = append(p.segments, s)
		}
		p.finish = kind(s.end())
		p.closed = s.end() == p.segments[0].start()
		return p
	}
	var paths []path
	for _, s := range kept {
		if kind(s.start()) != joined {
			paths = append(paths, walk(s))
		}
	}
	for _, s := range kept {
		if kind(s.start()) == joined && !through[s.start()] {
			paths = append(paths, walk(s))
		}
	}
	slices.SortFunc(paths, func(a, b path) int {
		if a.closed != b.closed {
			if a.closed {
				return -1
			}
			return 1
		}
		return slices.Compare(a.segments[0][:], b.segments[0][:])
	})
	var rows, out []int64
	for _, p := range paths {
		closed := int64(0)
		if p.closed {
			closed = 1
			loops++
		} else {
			open++
		}
		rows = append(rows, int64(len(out)/7), int64(len(p.segments)), closed, p.start, p.finish)
		for _, s := range p.segments {
			out = append(out, s[:]...)
		}
	}
	line = []int64{int64(len(kept)), int64(len(paths)), int64(loops), int64(cancelled), int64(points), int64(junctions), int64(gaps)}
	return append(append(line, rows...), out...), loops, open, junctions, cancelled
}

func contourNumbers(t *testing.T, line string) []int64 {
	t.Helper()
	var row []int64
	for _, f := range strings.Fields(line) {
		x, err := strconv.ParseInt(f, 10, 64)
		if err != nil {
			t.Fatalf("%q: %v", line, err)
		}
		row = append(row, x)
	}
	return row
}

// TestContourOracle compares random segments with a separate implementation.
// Every set comes twice, the second time in another order, and must give the
// same result.
func TestContourOracle(t *testing.T) {
	if !native.Available() {
		t.Skip("clang not available")
	}
	rng := rand.New(rand.NewSource(20270103))
	var cases [][]contourSegment
	for i := range 3000 {
		// From crowded grids, where nearly every point is a junction, to
		// roomy ones, or a permutation, where every point joins.
		var segments []contourSegment
		point := func() [3]int64 {
			size := 2 + i%7
			return [3]int64{int64(rng.Intn(size) - 1), int64(rng.Intn(size)), int64(rng.Intn(1 + i%2))}
		}
		add := func(a, b [3]int64) {
			segments = append(segments, contourSegment{a[0], a[1], a[2], b[0], b[1], b[2], int64(rng.Intn(50))})
		}
		if i%3 == 0 {
			n := 1 + rng.Intn(60)
			for from, to := range rng.Perm(n) {
				if rng.Intn(40) != 0 {
					add([3]int64{int64(from % 8), int64(from / 8), 0}, [3]int64{int64(to % 8), int64(to / 8), 0})
				}
			}
		} else {
			for range rng.Intn(60) {
				add(point(), point())
			}
		}
		other := slices.Clone(segments)
		rng.Shuffle(len(other), func(i, j int) { other[i], other[j] = other[j], other[i] })
		cases = append(cases, segments, other)
	}
	var input strings.Builder
	fmt.Fprintln(&input, len(cases))
	for _, segments := range cases {
		fmt.Fprintln(&input, len(segments))
		for _, s := range segments {
			fmt.Fprintln(&input, s[0], s[1], s[2], s[3], s[4], s[5], s[6])
		}
	}
	lines := strings.Split(strings.TrimRight(runEdgesProgram(t, contourDriver, input.String()), "\n"), "\n")
	if len(lines) != len(cases) {
		t.Fatalf("%d results, want %d", len(lines), len(cases))
	}
	var loops, open, junctions, cancelled int
	for i, line := range lines {
		scaled := slices.Clone(cases[i])
		for j := range scaled {
			for k := range 6 {
				scaled[j][k] *= contourUnit
			}
		}
		want, l, o, j, c := contourOracle(scaled)
		if got := contourNumbers(t, line); !slices.Equal(got, want) {
			t.Fatalf("case %d %v:\ngot  %v\nwant %v", i, cases[i], got, want)
		}
		loops, open, junctions, cancelled = loops+l, open+o, junctions+j, cancelled+c
	}
	if loops < 3000 || open < 3000 || junctions < 3000 || cancelled < 3000 {
		t.Fatalf("too few cases: %d loops, %d open, %d junctions, %d cancelled", loops, open, junctions, cancelled)
	}
}

// TestContourSlices joins sections of closed meshes with uneven f32 corners.
// Nothing may be open, and the oracle must agree.
func TestContourSlices(t *testing.T) {
	if !native.Available() {
		t.Skip("clang not available")
	}
	const seeds = 600
	program := contourLibrary + contourPrint + fmt.Sprintf(`
func main() -> i32 {
    for seed in 1u32..%du32 {
        if seed %% 3u32 == 0u32 { continue }
        var segments: [96]section.Segment = zero()
        made := make(seed, segments)
        for s in segments[0usize:made.count] { put_segment(s) }
        println()
        put_result(made.report, made.paths, made.results)
    }
    return 0i32
}
`, seeds+1)
	lines := strings.Split(strings.TrimRight(runEdgesProgram(t, program, ""), "\n"), "\n")
	if len(lines) != 2*seeds*2/3 {
		t.Fatalf("%d lines", len(lines))
	}
	total, several := 0, 0
	for i := 0; i < len(lines); i += 2 {
		given := contourNumbers(t, lines[i])
		var segments []contourSegment
		for row := range slices.Chunk(given, 7) {
			segments = append(segments, contourSegment(row))
		}
		got := contourNumbers(t, lines[i+1])
		want, loops, open, junctions, _ := contourOracle(segments)
		if !slices.Equal(got, want) {
			t.Fatalf("slice %d:\ngot  %v\nwant %v", i/2, got, want)
		}
		if open != 0 || junctions != 0 || got[6] != 0 {
			t.Fatalf("slice %d: %d open paths, %d junctions, %d gaps", i/2, open, junctions, got[6])
		}
		total += loops
		if loops > 1 {
			several++
		}
	}
	if total < seeds*2/3 || several < 50 {
		t.Fatalf("too few cases: %d loops, %d slices with several", total, several)
	}
}

// contourLarge joins 300,000 segments in the arrangements most likely to cost
// quadratic time. The numbers are count, paths, loops, cancelled, junctions
// and gaps.
const contourLarge = `module large
import "std/contour"
import "std/scene"
import "std/section"

const n: usize = 300000usize

func at(i: usize) -> scene.Vec3 { return scene.xyz(f32(i % 1000usize), f32(i / 1000usize), 0.0f32) }

func segment(kind: usize, i: usize) -> section.Segment {
    // 7919 has no factor in common with n, so this visits every number once.
    k := i * 7919usize % n
    from := at(k)
    to := at((k + 1usize) % n)
    if kind == 1usize { to = scene.uniform(-1.0f32) }
    if kind == 2usize { from = scene.uniform(-1.0f32) }
    if kind == 3usize || (kind == 4usize && i % 2usize == 0usize) {
        from = at(0usize)
        to = at(1usize)
    } else if kind == 4usize {
        from = at(1usize)
        to = at(0usize)
    }
    if kind == 5usize {
        from = at(k / 2usize + k % 2usize)
        to = at(k / 2usize + 1usize - k % 2usize)
    }
    if kind == 6usize {
        // a wheel of triangles that share one corner
        corner := k / 3usize * 3usize
        from = at(k)
        to = at(k + 1usize)
        if k == corner { from = scene.uniform(-1.0f32) }
        if k == corner + 2usize { to = scene.uniform(-1.0f32) }
    }
    if kind >= 7usize {
        // separate triangles, in kinds 8 to 10 with one fault
        corner := k / 3usize * 3usize
        to = at(corner + (k + 1usize) % 3usize)
        if kind == 8usize && k == n - 1usize { to = scene.uniform(-1.0f32) }
        if kind == 9usize && k >= n - 3usize {
            // two that cancel, and a point
            from = at(corner + k % 3usize % 2usize)
            to = at(corner + (k + 1usize) % 3usize % 2usize)
        }
        if kind == 10usize && k >= n - 3usize {
            // a second copy of the first triangle
            from = at(k % 3usize)
            to = at((k + 1usize) % 3usize)
        }
    }
    if kind == 11usize && k >= 3usize {
        // all but one triangle are tiny, and so all near the same point
        by := 0.000000000000000000000000000001f32
        from = scene.xyz(from.x * by, from.y * by, 1.0f32)
        to = scene.xyz(to.x * by, to.y * by, 1.0f32)
    }
    if kind == 12usize {
        // nothing joins, and the ends are all near the same point
        by := 0.000000000000000000000000000001f32
        from = scene.xyz(from.x + 1.0f32, from.y, 1.0f32)
        to = scene.xyz(at(k).x * by, at(k).y * by, 1.0f32)
    }
    return section.Segment { start: from, end: to, triangle: u32(i) }
}

func before(a: scene.Vec3, b: scene.Vec3) -> bool { return a.x < b.x || (a.x == b.x && (a.y < b.y || (a.y == b.y && a.z < b.z))) }

// sound checks that the paths are joined, closed if they say so, and in
// order, and that a loop without a junction starts at its least point.
func sound(paths: view[]contour.Path, loops: usize, results: view[]section.Segment) -> bool {
    next := 0usize
    for i in 0usize..len(paths) {
        p := paths[i]
        if p.first != next || p.count == 0usize || p.closed != (i < loops) { return false }
        next = next + p.count
        first := results[p.first].start
        for j in p.first + 1usize..next {
            if results[j].start != results[j - 1usize].end { return false }
            if p.start == contour.End.Joined && !before(first, results[j].start) { return false }
        }
        if p.closed != (results[next - 1usize].end == first) { return false }
        if i != 0usize && i != loops && before(first, results[paths[i - 1usize].first].start) { return false }
    }
    return next == len(results)
}

func main() -> i32 {
    segments := Vec[section.Segment].new()
    results := Vec[section.Segment].new()
    paths := Vec[contour.Path].new()
    work := Vec[contour.Link].new()
    for i in 0usize..n {
        segments.push(segment(0usize, i))
        results.push(segment(0usize, i))
        paths.push(zero[contour.Path]())
        work.push(zero[contour.Link]())
    }
    for kind in 0usize..13usize {
        with s := segments.as_edit() { for i in 0usize..n { s[i] = segment(kind, i) } }
        match contour.join(segments.as_view(), results.as_edit(), paths.as_edit(), work.as_edit()) {
            Ok(r) => {
                for x in [r.count, r.paths, r.loops, r.cancelled, r.junctions, r.gaps] {
                    print_u64(u64(x))
                    print_str(" ")
                }
                if !sound(paths.as_view()[0usize:r.paths], r.loops, results.as_view()[0usize:r.count]) { print_str("unsound") }
            }
            Err(e) => return 1i32
        }
        println()
    }
    return 0i32
}
`

// TestContourScaling fails by time if any step becomes quadratic. Each
// arrangement would then take minutes, and takes a fraction of a second now.
func TestContourScaling(t *testing.T) {
	if !native.Available() {
		t.Skip("clang not available")
	}
	bin := filepath.Join(t.TempDir(), "large")
	ds, err := native.Build([]*source.File{{Name: "large.kern", Bytes: []byte(contourLarge)}}, bin, native.Options{Opt: "release"})
	if err != nil || len(ds) != 0 {
		t.Fatalf("build: %v\n%s", err, render(ds))
	}
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	started := time.Now()
	cmd := exec.CommandContext(ctx, bin)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("after %s: %v\n%s", time.Since(started), err, out)
	}
	// Processor time, which a busy host hardly changes. It is under a second,
	// and was 20 without a limit on the points in a bucket.
	used := cmd.ProcessState.UserTime()
	t.Logf("took %s of processor time", used.Round(time.Millisecond))
	if used > 10*time.Second {
		t.Fatalf("took %s of processor time", used)
	}
	want := []string{
		"300000 1 1 0 0 0",           // one loop
		"300000 300000 0 0 1 300000", // all end at one point
		"300000 300000 0 0 1 300000", // all start at one point
		"300000 300000 0 0 2 0",      // all the same
		"0 0 0 300000 0 0",           // half the reverse of the others
		"0 0 0 300000 0 0",           // a chain there and back
		"300000 100000 100000 0 1 0", // loops that share a point
		"300000 100000 100000 0 0 0", // separate loops
		"300000 100000 99999 0 0 2",  // and one that ends elsewhere
		"299997 99999 99999 2 0 0",   // and two that cancel
		"300000 100004 99998 0 3 0",  // and one loop twice
		"300000 100000 100000 0 0 0", // separate loops, nearly all at one point
		"300000 300000 0 0 0 600000", // separate segments that nearly end at one point
	}
	for i, line := range strings.Split(strings.TrimRight(string(out), "\n"), "\n") {
		if i >= len(want) || strings.TrimSpace(line) != want[i] {
			t.Fatalf("got:\n%s\nwant:\n%s", out, strings.Join(want, "\n"))
		}
	}
}

// TestContourDocs runs the first example of docs/contour.md and checks the
// others.
func TestContourDocs(t *testing.T) {
	doc, err := os.ReadFile("../docs/contour.md")
	if err != nil {
		t.Fatal(err)
	}
	examples := regexp.MustCompile("(?s)```kern\n(.*?)```").FindAllSubmatch(doc, -1)
	output := regexp.MustCompile("(?s)```text\n(.*?)```").FindSubmatch(doc)
	if len(examples) == 0 || output == nil {
		t.Fatal("docs/contour.md has no example with output")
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
