package tests

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"
)

// wasmContourCase is a set of segments between integer points. Want is what
// contourOracle says of them. Starts and Ends are how many of each have both
// coordinates below 32, which the host can put in one bucket.
type wasmContourCase struct {
	Name         string
	Segments     []contourSegment
	Want         []int64
	Starts, Ends int
}

// wasmContourSet adds shapes that share no points, and keeps the report that
// they should give: count, paths, loops, cancelled, points, junctions, gaps.
type wasmContourSet struct {
	segments []contourSegment
	report   [7]int64
	used     int64
}

func (s *wasmContourSet) expect(report ...int64) {
	for i, n := range report {
		s.report[i] += n
	}
}

// point returns a new point below 16, in an order unlike that of join.
func (s *wasmContourSet) point() [3]int64 {
	n := s.used * 37 % 256
	s.used++
	return [3]int64{n % 16, n / 16, 0}
}

// apart returns a new point that gets no neighbours.
func (s *wasmContourSet) apart() [3]int64 {
	p := s.point()
	p[0] = 32 + s.used
	return p
}

func (s *wasmContourSet) add(points ...[3]int64) {
	for i, b := range points[1:] {
		a := points[i]
		s.segments = append(s.segments, contourSegment{a[0], a[1], a[2], b[0], b[1], b[2], int64(len(s.segments))})
	}
}

func (s *wasmContourSet) points(n int) [][3]int64 {
	var ps [][3]int64
	for range n {
		ps = append(ps, s.point())
	}
	return ps
}

func (s *wasmContourSet) loop(n int) {
	ps := s.points(n)
	s.add(append(ps, ps[0])...)
	s.expect(int64(n), 1, 1, 0, 0, 0, 0)
}

func (s *wasmContourSet) chain(n int) {
	s.add(s.points(n + 1)...)
	s.expect(int64(n), 1, 0, 0, 0, 0, 2)
}

func (s *wasmContourSet) thereAndBack(n int) {
	ps := s.points(n + 1)
	s.add(ps...)
	slices.Reverse(ps)
	s.add(ps...)
	s.expect(0, 0, 0, int64(2*n), 0, 0, 0)
}

// copies leaves forward - back equal segments, those added first.
func (s *wasmContourSet) copies(forward, back int) {
	a, b := s.point(), s.point()
	for range forward {
		s.add(a, b)
	}
	for range back {
		s.add(b, a)
	}
	left := int64(forward - back)
	s.expect(left, left, 0, int64(2*back), 0, 0, 0)
	switch {
	case left == 1:
		s.expect(0, 0, 0, 0, 0, 0, 2)
	case left > 1:
		s.expect(0, 0, 0, 0, 0, 2, 0)
	}
}

// cells is a row of squares. The walls between them cancel.
func (s *wasmContourSet) cells(n int) {
	low, high := s.points(n+1), s.points(n+1)
	for i := range n {
		s.add(low[i], low[i+1], high[i+1], high[i], low[i])
	}
	s.expect(int64(2*n+2), 1, 1, int64(2*n-2), 0, 0, 0)
}

func (s *wasmContourSet) fan(n int, inward bool) {
	hub := s.point()
	for range n {
		if inward {
			s.add(s.point(), hub)
		} else {
			s.add(hub, s.point())
		}
	}
	s.expect(int64(n), int64(n), 0, 0, 0, 1, int64(n))
}

// petals are triangles that share a corner, where each must start.
func (s *wasmContourSet) petals(n int) {
	// Some corners are before the hub, and some after it.
	ps := s.points(2*n + 1)
	hub := ps[n]
	ps = slices.Delete(ps, n, n+1)
	for i := range n {
		s.add(hub, ps[2*i], ps[2*i+1], hub)
	}
	s.expect(int64(3*n), int64(n), int64(n), 0, 0, 1, 0)
}

func wasmContourCases(t *testing.T) []wasmContourCase {
	t.Helper()
	var cases []wasmContourCase
	add := func(name string, build func(*wasmContourSet)) {
		t.Helper()
		var s wasmContourSet
		build(&s)
		c := wasmContourCase{Name: name, Segments: s.segments}
		c.Want, _, _, _, _ = contourOracle(s.segments)
		if !slices.Equal(c.Want[:7], s.report[:]) {
			t.Fatalf("%s: the oracle reports %v, want %v", name, c.Want[:7], s.report)
		}
		for _, v := range s.segments {
			if v[0] < 32 {
				c.Starts++
			}
			if v[3] < 32 {
				c.Ends++
			}
		}
		cases = append(cases, c)
	}
	// Below 8 segments join always sorts, and so it does when more than 16
	// starts, or about as many loose ends, share a bucket.
	for _, n := range []int{7, 8, 15, 16, 17, 18, 19} {
		add(fmt.Sprint("one loop of ", n), func(s *wasmContourSet) { s.loop(n) })
		add(fmt.Sprint("triangles and one more loop, of ", n), func(s *wasmContourSet) {
			for range n/3 - 1 {
				s.loop(3)
			}
			s.loop(3 + n%3)
		})
		add(fmt.Sprint("a chain of ", n), func(s *wasmContourSet) { s.chain(n) })
		add(fmt.Sprint("starts together: ", n), func(s *wasmContourSet) {
			for range n {
				s.add(s.point(), s.apart())
			}
			s.expect(int64(n), int64(n), 0, 0, 0, 0, int64(2*n))
		})
		add(fmt.Sprint("ends together: ", n), func(s *wasmContourSet) {
			for range n {
				s.add(s.apart(), s.point())
			}
			s.expect(int64(n), int64(n), 0, 0, 0, 0, int64(2*n))
		})
		add(fmt.Sprint("a fork of ", n), func(s *wasmContourSet) { s.fan(n, false) })
		add(fmt.Sprint("a merge of ", n), func(s *wasmContourSet) { s.fan(n, true) })
	}
	for _, n := range []int{4, 8, 9} {
		add(fmt.Sprint("there and back: ", n), func(s *wasmContourSet) { s.thereAndBack(n) })
	}
	// As many start as end at every point here, as in loops alone.
	for _, n := range []int{1, 2, 4} {
		add(fmt.Sprint("loops and opposite pairs: ", n), func(s *wasmContourSet) {
			s.loop(3)
			s.loop(5)
			for range n {
				s.thereAndBack(1)
			}
		})
	}
	for _, n := range [][2]int{{4, 4}, {5, 4}, {12, 4}, {9, 8}, {11, 8}} {
		add(fmt.Sprint("copies each way: ", n), func(s *wasmContourSet) { s.copies(n[0], n[1]) })
	}
	for _, n := range []int{2, 4, 5} {
		add(fmt.Sprint("cells: ", n), func(s *wasmContourSet) { s.cells(n) })
	}
	for _, n := range []int{3, 5, 6, 17} {
		add(fmt.Sprint("petals: ", n), func(s *wasmContourSet) { s.petals(n) })
	}
	// 16 segments of every sort, and then twice as many.
	for n := range 2 {
		add(fmt.Sprint("mixed ", n+1), func(s *wasmContourSet) {
			for range n + 1 {
				s.loop(3)
				s.chain(2)
				s.copies(3, 1)
				s.thereAndBack(1)
				s.fan(2, false)
				s.fan(2, true)
				p := s.point()
				s.add(p, p)
				s.expect(0, 0, 0, 0, 1, 0, 0)
			}
		})
	}
	return cases
}

// TestWasmContourJoin joins shapes with known results, in several orders. Each
// comes once with its points spread out, and once with distinct points so near
// each other that they share a bucket.
func TestWasmContourJoin(t *testing.T) {
	cases, err := json.Marshal(wasmContourCases(t))
	if err != nil {
		t.Fatal(err)
	}
	testWasmStdLibrary(t, wasmContourJoinLibrary, "const cases = "+string(cases)+";\n"+wasmContourJoinHost)
}

const wasmContourJoinLibrary = `module lib
import "std/contour"
import "std/section"

func end_code(e: contour.End) -> u32 {
    match e {
        Joined => return 0u32
        Free => return 1u32
        Junction => return 2u32
    }
}

contract { requires "input, results and numbers address disjoint aligned arrays of n, count and 7 + 5 * paths elements" }
func join_raw(input: RawPtr[section.Segment], n: usize, results: RawPtr[section.Segment], count: usize, numbers: RawPtr[u32], paths: usize) -> u32 {
    var found: [64]contour.Path = zero()
    var work: [64]contour.Link = zero()
    unsafe {
        with segments := ptr_view_seq(input, n) {
        with written := ptr_edit_seq(results, count) {
        with row := ptr_edit_seq(numbers, 7usize + 5usize * paths) {
            match contour.join(segments, written, found[0usize:paths], work[0usize:n]) {
                Ok(r) => {
                    report := [r.count, r.paths, r.loops, r.cancelled, r.points, r.junctions, r.gaps]
                    for i in 0usize..7usize { row[i] = u32(report[i]) }
                    for i in 0usize..paths {
                        p := found[i]
                        at := 7usize + 5usize * i
                        row[at] = u32(p.first)
                        row[at + 1usize] = u32(p.count)
                        row[at + 2usize] = 0u32
                        if p.closed { row[at + 2usize] = 1u32 }
                        row[at + 3usize] = end_code(p.start)
                        row[at + 4usize] = end_code(p.finish)
                    }
                    return 0u32
                }
                Err(e) => {
                    match e {
                        NonFinite => return 1u32
                        Capacity => return 2u32
                    }
                }
            }
        } } }
    }
}

extern "C" func join(input: RawPtr[section.Segment], n: usize, results: RawPtr[section.Segment], count: usize, numbers: RawPtr[u32], paths: usize) -> u32 {
    return join_raw(input, n, results, count, numbers, paths)
}

contract { requires "input addresses n readable segments" }
func crowd_raw(input: RawPtr[section.Segment], n: usize, scale: f64, ends: u32) -> u32 {
    var sizes: [64]u32 = zero()
    most := 0u32
    unsafe {
        with segments := ptr_view_seq(input, n) {
            for s in segments {
                p := s.start
                if ends != 0u32 { p = s.end }
                b := contour.bucket(p, scale, n)
                sizes[b] = sizes[b] + 1u32
                if sizes[b] > most { most = sizes[b] }
            }
        }
    }
    return most
}

// crowd is the most starts, or ends, in one of n buckets.
extern "C" func crowd(input: RawPtr[section.Segment], n: usize, scale: f64, ends: u32) -> u32 { return crowd_raw(input, n, scale, ends) }
`

const wasmContourJoinHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";

const [path, arch] = process.argv.slice(1);
const word = arch === "wasm64" ? BigInt : Number;
const lib = openLibrary(readFileSync(path), {
  join: Array(6).fill("usize"), crowd: ["usize", "usize", "f64", "u32"]
}, arch, {join: "u32", crowd: "u32"});

const region = 4096, base = lib.reserve(3 * region);
const [input, results, numbers] = [0,1,2].map(i => base + word(i * region));
function array(ptr, Type = Uint32Array) {
  const b = lib.view(ptr, region, 4);
  return new Type(b.buffer, b.byteOffset, region / 4);
}

// Both keep the order of points. Near ones differ by 2^-100 at distance 1.
const spread = p => p;
const crowded = ([x, y, z]) => [x < 32 ? x * 2**-100 : x, y * 2**-100, z + 1];

function write(ptr, rows, place, negative) {
  const floats = array(ptr, Float32Array), ints = array(ptr);
  rows.forEach((s, i) => {
    floats.set([...place(s.slice(0,3)), ...place(s.slice(3,6))], 7 * i);
    // -0 is the same point as 0.
    if (negative) for (let j = 7 * i; j < 7 * i + 6; j++) if (floats[j] === 0 && (i + j) % 2) floats[j] = -0;
    ints[7 * i + 6] = s[6];
  });
}

let state = 1;
function shuffle(rows) {
  for (let i = rows.length - 1; i > 0; i--) {
    state = (Math.imul(state, 1664525) + 1013904223) >>> 0;
    const j = (state >>> 8) % (i + 1);
    [rows[i], rows[j]] = [rows[j], rows[i]];
  }
}

for (const {Name, Segments, Want, Starts, Ends} of cases) {
  const n = Segments.length, [count, paths] = Want;
  const head = Want.slice(0, 7 + 5 * paths), rows = [];
  for (let i = head.length; i < Want.length; i += 7) rows.push(Want.slice(i, i + 7));
  assert.equal(rows.length, count);
  for (const place of [spread, crowded]) {
    write(results, rows, place, false);
    const expected = array(results).slice(0, 7 * count);
    const mixed = [...Segments];
    for (let order = 0; order < 10; order++) {
      if (order === 1) mixed.reverse();
      if (order > 1) shuffle(mixed);
      write(input, mixed, place, true);
      const given = array(input).slice();
      const label = [Name, place.name, "order", order].join(" ");
      if (place === crowded) {
        const far = Math.max(...Segments.flatMap(s => [place(s.slice(0,3)), place(s.slice(3,6))]).map(p => Math.hypot(...p)));
        const sizes = [0,1].map(ends => lib.call("crowd", input, word(n), 2**60 / far, ends));
        assert.ok(sizes[0] >= Starts && sizes[1] >= Ends, label + ": only " + sizes + " share a bucket");
      }
      array(results).fill(0xa5a5a5a5);
      array(numbers).fill(0xa5a5a5a5);
      // There is exactly as much room as the result needs.
      assert.equal(lib.call("join", input, word(n), results, word(count), numbers, word(paths)), 0, label);
      assert.deepEqual([...array(numbers).slice(0, head.length)], head, label);
      // By bits, so a zero must be positive.
      assert.deepEqual(array(results).slice(0, 7 * count), expected, label);
      assert.deepEqual(array(input), given, label + " changed its input");
      for (const [ptr, used] of [[results, 7 * count], [numbers, head.length]])
        assert.ok(array(ptr).subarray(used).every(x => x === 0xa5a5a5a5), label + " wrote too much");
    }
  }
}
`
