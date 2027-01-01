package tests

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// Each ring is checked with rational arithmetic by code that shares nothing
// with std/triangulate. A result must have the right error, or be a
// triangulation in the strict sense (checkTriangles).

type ring [][2]float64

type ratPoint struct{ x, y *big.Rat }

func (p ratPoint) minus(q ratPoint) ratPoint {
	return ratPoint{new(big.Rat).Sub(p.x, q.x), new(big.Rat).Sub(p.y, q.y)}
}

func (p ratPoint) cross(q ratPoint) *big.Rat {
	return new(big.Rat).Sub(new(big.Rat).Mul(p.x, q.y), new(big.Rat).Mul(p.y, q.x))
}

func (p ratPoint) dot(q ratPoint) *big.Rat {
	return new(big.Rat).Add(new(big.Rat).Mul(p.x, q.x), new(big.Rat).Mul(p.y, q.y))
}

// outline is a ring without repeated neighbours. index maps its points to
// those of the ring.
type outline struct {
	points []ratPoint
	index  []int
}

func newOutline(r ring) outline {
	var o outline
	for i, p := range r {
		if i > 0 && p == r[i-1] {
			continue
		}
		o.points = append(o.points, ratPoint{new(big.Rat).SetFloat64(p[0]), new(big.Rat).SetFloat64(p[1])})
		o.index = append(o.index, i)
	}
	for last := len(o.index) - 1; last > 0 && r[o.index[last]] == r[0]; last-- {
		o.points, o.index = o.points[:last], o.index[:last]
	}
	return o
}

func (o outline) at(i int) ratPoint { return o.points[i%len(o.points)] }

func (o outline) collinear() bool {
	d := o.points[1].minus(o.points[0])
	for _, p := range o.points {
		if d.cross(p.minus(o.points[0])).Sign() != 0 {
			return false
		}
	}
	return true
}

// touches solves for the common points of edges i and j, i < j, other than
// the corner that neighbours share.
func (o outline) touches(i, j int) bool {
	a, b, c, d := o.at(i), o.at(i+1), o.at(j), o.at(j+1)
	n := len(o.points)
	if j == i+1 || (i == 0 && j == n-1) {
		shared, p, q := b, a, d
		if j != i+1 {
			shared, p, q = a, b, c
		}
		p, q = p.minus(shared), q.minus(shared)
		return p.cross(q).Sign() == 0 && p.dot(q).Sign() > 0
	}
	one := big.NewRat(1, 1)
	inside := func(t *big.Rat) bool { return t.Sign() >= 0 && t.Cmp(one) <= 0 }
	u, v, w := b.minus(a), d.minus(c), c.minus(a)
	det := u.cross(v)
	if det.Sign() != 0 {
		// a + t u == c + s v
		return inside(new(big.Rat).Quo(w.cross(v), det)) && inside(new(big.Rat).Quo(w.cross(u), det))
	}
	if w.cross(u).Sign() != 0 {
		return false // parallel
	}
	// c and d as multiples of u, which overlap [0, 1] unless both are on
	// one side of it
	s, t := new(big.Rat).Quo(w.dot(u), u.dot(u)), new(big.Rat).Quo(d.minus(a).dot(u), u.dot(u))
	return (s.Sign() >= 0 || t.Sign() >= 0) && (s.Cmp(one) <= 0 || t.Cmp(one) <= 0)
}

func (o outline) simple() bool {
	for j := range o.points {
		for i := range j {
			if o.touches(i, j) {
				return false
			}
		}
	}
	return true
}

func (o outline) twiceArea() *big.Rat {
	sum := new(big.Rat)
	for i := range o.points {
		sum.Add(sum, o.at(i).cross(o.at(i+1)))
	}
	return sum
}

// checkTriangles requires triangles with positive area that add up to the
// outline's, with each of its edges on exactly one triangle and every other
// edge shared by two, in opposite directions.
func (o outline) checkTriangles(indices []int) error {
	n := len(o.points)
	if len(indices) != 3*(n-2) {
		return fmt.Errorf("%d indices for %d distinct points", len(indices), n)
	}
	place := map[int]int{}
	for i, x := range o.index {
		place[x] = i
	}
	area := o.twiceArea()
	step := 1
	if area.Sign() < 0 {
		area.Neg(area)
		step = n - 1
	}
	edges := map[[2]int]int{}
	sum := new(big.Rat)
	for t := 0; t < len(indices); t += 3 {
		var v [3]int
		for k := range v {
			i, ok := place[indices[t+k]]
			if !ok {
				return fmt.Errorf("index %d is not the first of its run", indices[t+k])
			}
			v[k] = i
		}
		size := o.at(v[1]).minus(o.at(v[0])).cross(o.at(v[2]).minus(o.at(v[0])))
		if size.Sign() <= 0 {
			return fmt.Errorf("triangle %v is not counter-clockwise", indices[t:t+3])
		}
		sum.Add(sum, size)
		for k := range v {
			edges[[2]int{v[k], v[(k+1)%3]}]++
		}
	}
	if sum.Cmp(area) != 0 {
		return fmt.Errorf("twice the area is %v, want %v", sum, area)
	}
	for i := range n {
		e := [2]int{i, (i + step) % n}
		if edges[e] != 1 || edges[[2]int{e[1], e[0]}] != 0 {
			return fmt.Errorf("outline edge %v is not on exactly one triangle", e)
		}
		delete(edges, e)
	}
	for e, count := range edges {
		if count != 1 || edges[[2]int{e[1], e[0]}] != 1 {
			return fmt.Errorf("inner edge %v is not shared by two triangles", e)
		}
	}
	return nil
}

// checkRing compares one line of the driver's output with the oracle, and
// reports whether the ring was triangulated.
func checkRing(r ring, line string) (bool, error) {
	o := newOutline(r)
	fields := strings.Fields(line)
	if len(fields) == 0 {
		return false, fmt.Errorf("empty line")
	}
	var numbers []int
	for _, f := range fields[1:] {
		x, err := strconv.Atoi(f)
		if err != nil {
			return false, err
		}
		numbers = append(numbers, x)
	}
	want := "contact"
	switch {
	case len(o.points) < 3:
		want = "few"
	case o.collinear():
		want = "collinear"
	case o.simple():
		want = "ccw"
		if o.twiceArea().Sign() < 0 {
			want = "cw"
		}
	}
	if fields[0] != want {
		return false, fmt.Errorf("want %s", want)
	}
	switch want {
	case "few":
		if len(numbers) != 1 || numbers[0] != len(o.points) {
			return false, fmt.Errorf("want %d distinct points", len(o.points))
		}
	case "contact":
		if len(numbers) != 2 {
			return false, fmt.Errorf("want two edges")
		}
		i, j := sort.SearchInts(o.index, numbers[0]), sort.SearchInts(o.index, numbers[1])
		if i >= j || j >= len(o.index) || o.index[i] != numbers[0] || o.index[j] != numbers[1] || !o.touches(i, j) {
			return false, fmt.Errorf("those edges do not touch")
		}
	case "cw", "ccw":
		return true, o.checkTriangles(numbers)
	}
	return false, nil
}

const maxRing = 400

func triangulateRings() []ring {
	rng := rand.New(rand.NewSource(20261231))
	var rings []ring
	add := func(r ring) {
		if rng.Intn(2) == 0 {
			for i, j := 0, len(r)-1; i < j; i, j = i+1, j-1 {
				r[i], r[j] = r[j], r[i]
			}
		}
		// any point may come first
		k := rng.Intn(len(r))
		rings = append(rings, append(append(ring{}, r[k:]...), r[:k]...))
	}
	mapped := func(r ring, f func(x, y float64) (float64, float64)) ring {
		q := make(ring, len(r))
		for i, p := range r {
			q[i][0], q[i][1] = f(p[0], p[1])
		}
		return q
	}
	turned := func(angle, dx, dy float64) func(x, y float64) (float64, float64) {
		s, c := math.Sincos(angle)
		return func(x, y float64) (float64, float64) {
			return float64(x*c) - float64(y*s) + dx, float64(x*s) + float64(y*c) + dy
		}
	}

	// Few points on a small grid: repeats, straight corners, spikes and
	// every kind of contact. Steps of 0.1 round, so lines there are broken
	// by single units in the last place.
	for i := range 600 {
		n := 3 + rng.Intn(6)
		size := 3 + rng.Intn(3)
		r := make(ring, n)
		for k := range r {
			r[k] = [2]float64{float64(rng.Intn(size)), float64(rng.Intn(size))}
		}
		switch i % 4 {
		case 1:
			r = mapped(r, func(x, y float64) (float64, float64) { return 0.1*x + 0.7, 0.1*y + 0.7 })
		case 2:
			r = mapped(r, func(x, y float64) (float64, float64) { return 1e100 * x, 1e-100 * y })
		}
		add(r)
	}

	// Floor plans: a row of wings of different depths, with points along
	// the straight walls. Turned and moved to map coordinates, the walls
	// are only nearly straight.
	for i := range 80 {
		wings := 1 + rng.Intn(12)
		r := ring{{float64(4 * wings), 0}}
		for x := 4 * wings; x > 0; x -= 4 {
			top := float64(2 + 2*rng.Intn(5))
			for k := 0; k <= 4; k++ {
				if k == 0 || k == 4 || rng.Intn(3) == 0 {
					r = append(r, [2]float64{float64(x - k), top})
				}
			}
		}
		for x := 0; x < 4*wings; x++ {
			if x == 0 || rng.Intn(3) == 0 {
				r = append(r, [2]float64{float64(x), 0})
			}
		}
		if i%2 == 1 {
			r = mapped(r, turned(6*rng.Float64(), 500000.1, 4649776.2))
		}
		add(r)
	}

	// Stars with deep dents.
	for range 40 {
		n := 5 + rng.Intn(60)
		angles := make([]float64, n)
		for k := range angles {
			angles[k] = 2 * math.Pi * (float64(k) + 0.9*rng.Float64()) / float64(n)
		}
		r := make(ring, n)
		for k, angle := range angles {
			size := 1 + 50*rng.Float64()*rng.Float64()
			r[k] = [2]float64{size * math.Cos(angle), size * math.Sin(angle)}
		}
		add(r)
	}

	// The tip of a dent within a few units in the last place of a long
	// wall, on both sides and sometimes on it. The sign of a rounded
	// determinant is often wrong here.
	for i := range 200 {
		low := [2]float64{-5 - 20*rng.Float64(), -5 - 20*rng.Float64()}
		high := [2]float64{5 + 20*rng.Float64(), 5 + 20*rng.Float64()}
		if i%2 == 0 {
			low[1], high[1] = low[0], high[0]
		}
		along := (0.5 - low[0]) / (high[0] - low[0])
		tip := [2]float64{0.5, low[1] + along*(high[1]-low[1])}
		for k := range tip {
			for range rng.Intn(4) {
				tip[k] = math.Nextafter(tip[k], 100)
			}
		}
		add(ring{low, {0, -30}, tip, {1, -30}, high})
	}

	// A long comb, and a spiral between two walls.
	comb := ring{{0, -1}, {maxRing - 2, -1}}
	for x := maxRing - 3; x >= 0; x-- {
		comb = append(comb, [2]float64{float64(x), float64(50 * (x % 2))})
	}
	add(comb)
	var spiral ring
	for k := range 100 {
		x, y := turned(0.3*float64(k), 0, 0)(float64(10+k), 0)
		spiral = append(spiral, [2]float64{x, y})
	}
	for k := 99; k >= 0; k-- {
		x, y := turned(0.3*float64(k), 0, 0)(float64(5+k), 0)
		spiral = append(spiral, [2]float64{x, y})
	}
	add(spiral)
	return rings
}

// triangulateDriver writes the rings as text, one on each line: an array
// literal of this size takes long to compile.
func triangulateDriver(rings []ring) string {
	var text strings.Builder
	for _, r := range rings {
		for _, p := range r {
			for _, x := range p {
				text.WriteString(strconv.FormatFloat(x, 'g', -1, 64) + " ")
			}
		}
		text.WriteString(`\n`)
	}
	return fmt.Sprintf(`module driver
import "std/linalg"
import "std/str"
import "std/triangulate"

func number(x: usize) { print_str(" "); print_u64(u64(x)) }

func show(points: view[]linalg.Vec2, scratch: edit[]u32, indices: edit[]u32) {
    match triangulate.triangulate_into(points, scratch, indices) {
        Ok(r) => {
            if r.clockwise { print_str("cw") } else { print_str("ccw") }
            for i in 0usize..r.count { number(usize(indices[i])) }
        }
        Err(e) => {
            match e {
                TooFewPoints(n) => { print_str("few"); number(n) }
                Collinear => print_str("collinear")
                SelfContact(edges) => { print_str("contact"); number(edges.first); number(edges.second) }
                _ => print_str("other")
            }
        }
    }
    println()
}

func run(text: view[]u8) {
    var points: [%d]linalg.Vec2 = zero()
    var scratch: [%d]u32 = zero()
    var indices: [%d]u32 = zero()
    var n: usize = 0usize
    var x: f64 = 0.0f64
    var second: bool = false
    var start: usize = 0usize
    for i in 0usize..len(text) {
        if text[i] == 32u8 {
            var value: f64 = 0.0f64
            match str.parse_f64(text[start:i]) {
                Some(v) => value = v
                None => trap()
            }
            if second {
                points[n] = linalg.vec2(x, value)
                n = n + 1usize
            }
            x = value
            second = !second
            start = i + 1usize
        } else if text[i] == 10u8 {
            show(points[0usize:n], scratch[0usize:triangulate.scratch_len(n)], indices[0usize:triangulate.indices_len(n)])
            n = 0usize
            start = i + 1usize
        }
    }
}

func main() -> i32 {
    run("%s")
    return 0i32
}
`, maxRing, 3*maxRing, 3*maxRing, text.String())
}

// TestTriangulateOracle needs no toolchain: it runs the Go interpreter.
func TestTriangulateOracle(t *testing.T) {
	rings := triangulateRings()
	out := string(interpretProgram(t, "driver.kern", triangulateDriver(rings)))
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(lines) != len(rings) {
		t.Fatalf("got %d lines, want %d", len(lines), len(rings))
	}
	counts := map[string]int{}
	for i, r := range rings {
		if _, err := checkRing(r, lines[i]); err != nil {
			t.Errorf("ring %d %v: %q: %v", i, r, lines[i], err)
		}
		counts[strings.Fields(lines[i])[0]]++
	}
	t.Logf("%v", counts)
	// the rings must keep covering every outcome
	for _, kind := range []string{"cw", "ccw", "contact", "collinear"} {
		if counts[kind] < 10 {
			t.Errorf("only %d rings gave %s", counts[kind], kind)
		}
	}
}

// TestTriangulateSelfhost runs the fixtures and the oracle's rings with the
// self-hosted compiler. The latter must print what the Go interpreter does.
func TestTriangulateSelfhost(t *testing.T) {
	bin := frontBinary(t)
	programs := map[string][]byte{}
	fixtures, err := filepath.Glob(filepath.Join("run", "triangulate_*.kern"))
	if err != nil || len(fixtures) == 0 {
		t.Fatalf("no fixtures: %v", err)
	}
	for _, path := range fixtures {
		want, err := os.ReadFile(strings.TrimSuffix(path, ".kern") + ".out")
		if err != nil {
			t.Fatal(err)
		}
		programs[path] = want
	}
	src := triangulateDriver(triangulateRings())
	driver := filepath.Join(t.TempDir(), "driver.kern")
	if err := os.WriteFile(driver, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	programs[driver] = interpretProgram(t, "driver.kern", src)
	for path, want := range programs {
		for _, m := range configSelfhostModes {
			t.Run(filepath.Base(path)+"/"+m.name, func(t *testing.T) {
				if got := runConfigSelfhost(t, bin, m.args, path); !bytes.Equal(got, want) {
					i := firstDiff(string(want), string(got))
					t.Fatalf("mismatch at %d: want %q, got %q", i, around(string(want), i), around(string(got), i))
				}
			})
		}
	}
}

func TestTriangulateFreestanding(t *testing.T) {
	_, write, run := selfhostJSONProject(t)
	write("free.kern", `module free
import "std/linalg"
import "std/triangulate"

func count(points: view[]linalg.Vec2, scratch: edit[]u32, indices: edit[]u32) -> usize {
    match triangulate.triangulate_into(points, scratch, indices) {
        Ok(r) => return r.count
        Err(e) => return 0usize
    }
}
`)
	write("kern.mod", `{"entry":"free.kern","env":"freestanding"}`)
	for _, level := range []string{"debug", "release"} {
		run(0, new(any), "check", "--env=freestanding", "--opt="+level)
	}
}

const wasmTriangulateLibrary = `module lib
import "std/linalg"
import "std/triangulate"

contract { requires "coords addresses 2 * n f64s, scratch 3 * n u32s and indices 3 * n u32s, all apart" }
func run(coords: RawPtr[linalg.Vec2], n: usize, scratch: RawPtr[u32], indices: RawPtr[u32]) -> u32 {
    unsafe {
        with points := ptr_view_seq(coords, n) {
            with work := ptr_edit_seq(scratch, triangulate.scratch_len(n)) {
                with found := ptr_edit_seq(indices, 3usize * n) {
                    match triangulate.triangulate_into(points, work, found) {
                        Ok(r) => {
                            if r.clockwise { return 2u32 * u32(r.count) + 1u32 }
                            return 2u32 * u32(r.count)
                        }
                        Err(e) => return 1u32
                    }
                }
            }
        }
    }
}
extern "C" func triangulate_ring(coords: RawPtr[linalg.Vec2], n: usize, scratch: RawPtr[u32], indices: RawPtr[u32]) -> u32 {
    return run(coords, n, scratch, indices)
}
`

// A result is twice the index count, plus one for clockwise. 1 is an error.
const wasmTriangulateHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";

const rings = %s, lines = %s, max = %d;
const [path, arch] = process.argv.slice(1), word = arch === "wasm64" ? BigInt : Number;
const lib = openLibrary(new WebAssembly.Module(readFileSync(path)), {
  triangulate_ring: ["usize", "usize", "usize", "usize"]
}, arch, {triangulate_ring: "u32"});
const size = 16 * max + 2 * 12 * max, base = lib.reserve(size), mem = lib.view(base, size);
const data = new DataView(mem.buffer, mem.byteOffset, size);
assert.equal(mem.byteOffset %% 8, 0);

rings.forEach((ring, at) => {
  ring.flat().forEach((x, i) => data.setFloat64(8 * i, x, true));
  const r = lib.call("triangulate_ring", base, word(ring.length), base + word(16 * max), base + word(28 * max));
  const indices = Array.from({length: r >> 1}, (_, i) => data.getUint32(28 * max + 4 * i, true));
  const [kind, ...rest] = lines[at].split(" ");
  if (kind === "cw" || kind === "ccw") {
    assert.equal(r & 1, kind === "cw" ? 1 : 0, "winding of ring " + at);
    assert.deepEqual(indices, rest.map(Number), "ring " + at);
  } else {
    assert.equal(r, 1, "ring " + at);
  }
});
`

// TestTriangulateWasm compares wasm32 and wasm64 builds with the Go
// interpreter on the oracle's rings.
func TestTriangulateWasm(t *testing.T) {
	rings := triangulateRings()
	out := string(interpretProgram(t, "driver.kern", triangulateDriver(rings)))
	data, err := json.Marshal(rings)
	if err != nil {
		t.Fatal(err)
	}
	lines, err := json.Marshal(strings.Split(strings.TrimSuffix(out, "\n"), "\n"))
	if err != nil {
		t.Fatal(err)
	}
	testWasmStdLibrary(t, wasmTriangulateLibrary, fmt.Sprintf(wasmTriangulateHost, data, lines, maxRing))
}

// TestTriangulateDocsExamples runs the guide's programs. Each is followed by
// the text it prints.
func TestTriangulateDocsExamples(t *testing.T) {
	path := filepath.Join("..", "docs", "triangulate.md")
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
