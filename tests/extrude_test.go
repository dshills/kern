package tests

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// Every mesh is checked by code that shares nothing with std/extrude. f32
// coordinates are rational numbers, so closure, area and volume are compared
// exactly.

type extrudePoint [2]float64

type extrudeCase struct {
	Ring         []extrudePoint
	Origin       extrudePoint
	Base, Height float64
	wantCorners  int // wantCorners is 0 for shapes that are not known beforehand
}

const maxExtrude = 160

// extrudeFootprints are outlines drawn after common kinds of building, in
// meters. Most walls of real data are not along the axes, so the cases turn
// them.
var extrudeFootprints = map[string][]extrudePoint{
	"detached house with a porch": {{0, 0}, {4.1, 0}, {4.1, -1.35}, {6.3, -1.35}, {6.3, 0}, {10.4, 0}, {10.4, 8.25}, {0, 8.25}},
	"L-shaped farmhouse":          {{0, 0}, {18.6, 0}, {18.6, 6.2}, {7.15, 6.2}, {7.15, 15.9}, {0, 15.9}},
	"school with two courts": {
		{0, 0}, {62, 0}, {62, 34}, {50, 34}, {50, 12}, {37, 12}, {37, 34}, {25, 34}, {25, 12}, {12, 12}, {12, 34}, {0, 34},
	},
	"church with an apse and a tower": {
		{0, 3}, {5.5, 3}, {5.5, 0}, {24, 0}, {24, -5}, {31, -5}, {31, 0}, {38, 0}, {40.3, 1.9}, {41.5, 4.6}, {41.5, 7.4},
		{40.3, 10.1}, {38, 12}, {31, 12}, {31, 17}, {24, 17}, {24, 12}, {5.5, 12}, {5.5, 9}, {0, 9},
	},
	"terrace with stepped fronts": {
		{0, 0}, {5, 0}, {5, 0.6}, {10, 0.6}, {10, 1.2}, {15, 1.2}, {15, 1.8}, {20, 1.8}, {20, 11.8}, {15, 11.8},
		{15, 11.2}, {10, 11.2}, {10, 10.6}, {5, 10.6}, {5, 10}, {0, 10},
	},
	"corner block with a cut corner": {{3, 0}, {28, 0}, {28, 14}, {14, 14}, {14, 31}, {0, 31}, {0, 3}},
	"office in a T":                  {{0, 0}, {15, 0}, {15, 22}, {33, 22}, {33, 35}, {-18, 35}, {-18, 22}, {0, 22}},
	"wall almost closing a yard":     {{0, 0}, {30, 0}, {30, 30}, {0, 30}, {0, 15.2}, {8, 15.2}, {8, 22}, {22, 22}, {22, 8}, {8, 8}, {8, 14.9}, {0, 14.9}},
}

func extrudeCases() []extrudeCase {
	rng := rand.New(rand.NewSource(20261231))
	var cases []extrudeCase
	// add takes a ring without repeats and varies what must not matter.
	add := func(r []extrudePoint, c extrudeCase) {
		r = slices.Clone(r)
		if rng.Intn(2) == 0 {
			slices.Reverse(r)
		}
		k := rng.Intn(len(r))
		r = slices.Concat(r[k:], r[:k])
		for _, p := range r {
			for range 1 + rng.Intn(5)/4 {
				c.Ring = append(c.Ring, p)
			}
		}
		if rng.Intn(2) == 0 {
			c.Ring = append(c.Ring, r[0])
		}
		if len(c.Ring) > maxExtrude {
			panic("extrude case is too long")
		}
		cases = append(cases, c)
	}
	moved := func(r []extrudePoint, angle, size, dx, dy float64) []extrudePoint {
		s, c := math.Sincos(angle)
		q := make([]extrudePoint, len(r))
		for i, p := range r {
			x, y := size*p[0], size*p[1]
			q[i] = extrudePoint{float64(x*c) - float64(y*s) + dx, float64(x*s) + float64(y*c) + dy}
		}
		return q
	}
	// split adds points along straight walls.
	split := func(r []extrudePoint) []extrudePoint {
		var q []extrudePoint
		for i, a := range r {
			b := r[(i+1)%len(r)]
			q = append(q, a)
			if rng.Intn(3) == 0 {
				q = append(q, extrudePoint{(a[0] + b[0]) / 2, (a[1] + b[1]) / 2})
			}
		}
		return q
	}

	east, north := 448262.37, 5411932.81 // UTM
	var names []string
	for name := range extrudeFootprints {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		r := extrudeFootprints[name]
		near := extrudeCase{Origin: extrudePoint{448250, 5411900}, Base: 34.2, Height: 9.6, wantCorners: len(r)}
		add(r, extrudeCase{Height: 3, wantCorners: len(r)})
		add(moved(r, 0, 1, east, north), near)
		for range 4 {
			add(moved(r, 6*rng.Float64(), 1, east, north), near)
			q := split(r)
			near.wantCorners = len(q)
			add(moved(q, 6*rng.Float64(), 1, east, north), near)
			near.wantCorners = len(r)
		}
		// without an origin f32 keeps half a meter at best, and small
		// parts may collapse or touch
		add(moved(r, 6*rng.Float64(), 1, east, north), extrudeCase{Base: 34.2, Height: 9.6})
		add(moved(r, 6*rng.Float64(), 0.2, east, north), extrudeCase{Base: 34.2, Height: 9.6})
		// the ends of the range of f32
		add(moved(r, 0, math.Ldexp(1, 110), 0, 0), extrudeCase{Base: -math.Ldexp(1, 126), Height: math.Ldexp(1, 127), wantCorners: len(r)})
		add(moved(r, 0, math.Ldexp(1, -140), 0, 0), extrudeCase{Height: math.Ldexp(1, -149)})
	}

	// Round towers and stars with deep dents.
	for i := range 40 {
		n := 5 + rng.Intn(60)
		r := make([]extrudePoint, n)
		for k := range r {
			s, c := math.Sincos(2 * math.Pi * (float64(k) + 0.8*rng.Float64()) / float64(n))
			size := 12.5
			if i%2 == 1 {
				size = 1 + 50*rng.Float64()*rng.Float64()
			}
			r[k] = extrudePoint{size * c, size * s}
		}
		add(r, extrudeCase{Base: -2, Height: 1 + 80*rng.Float64()})
	}

	// Few points on a small grid: straight corners, spikes and every kind
	// of contact. Some are off the grid by less than f32 can hold.
	for i := range 200 {
		r := make([]extrudePoint, 3+rng.Intn(6))
		for k := range r {
			r[k] = extrudePoint{float64(1 + rng.Intn(4)), float64(1 + rng.Intn(4))}
			if i%2 == 1 && rng.Intn(3) == 0 {
				r[k][rng.Intn(2)] += math.Ldexp(1, -30)
			}
		}
		if i%20 == 0 {
			// all on one line, some only once rounded
			for k := range r {
				r[k][1] = 2 + math.Ldexp(float64(k%2), -30)
			}
		}
		add(r, extrudeCase{Height: 1})
	}
	return cases
}

type extrudeMesh struct {
	corners   int
	clockwise bool
	vertices  [][8]float32 // position, normal, uv
	indices   []int
}

type extrudeVec [3]*big.Rat

func extrudeRat(x float64) *big.Rat { return new(big.Rat).SetFloat64(x) }

func extrudeCross(ax, ay, bx, by *big.Rat) *big.Rat {
	return new(big.Rat).Sub(new(big.Rat).Mul(ax, by), new(big.Rat).Mul(ay, bx))
}

// turn is twice the signed area of a triangle.
func extrudeTurn(a, b, c extrudePoint) *big.Rat {
	d := func(p, q extrudePoint, k int) *big.Rat { return new(big.Rat).Sub(extrudeRat(p[k]), extrudeRat(q[k])) }
	return extrudeCross(d(b, a, 0), d(b, a, 1), d(c, a, 0), d(c, a, 1))
}

func extrudeWithin(a, b, p extrudePoint) bool {
	return math.Min(a[0], b[0]) <= p[0] && p[0] <= math.Max(a[0], b[0]) &&
		math.Min(a[1], b[1]) <= p[1] && p[1] <= math.Max(a[1], b[1])
}

// extrudeTouch reports whether edges i < j of a ring share a point other
// than the corner between neighbours.
func extrudeTouch(r []extrudePoint, i, j int) bool {
	n := len(r)
	a, b, c, d := r[i], r[(i+1)%n], r[j], r[(j+1)%n]
	on := func(a, b, p extrudePoint) bool { return extrudeWithin(a, b, p) && extrudeTurn(a, b, p).Sign() == 0 }
	if j == i+1 {
		return on(a, b, d) || on(c, d, a)
	}
	if i == 0 && j == n-1 {
		return on(a, b, c) || on(c, d, b)
	}
	if on(a, b, c) || on(a, b, d) || on(c, d, a) || on(c, d, b) {
		return true
	}
	return extrudeTurn(a, b, c).Sign()*extrudeTurn(a, b, d).Sign() < 0 && extrudeTurn(c, d, a).Sign()*extrudeTurn(c, d, b).Sign() < 0
}

// extrudeExpect returns the rounded corners, the points they come from and
// the error a footprint must give, or "ok". A contact has no numbers yet.
func extrudeExpect(c extrudeCase) (corners []extrudePoint, source []int, want string) {
	for i, p := range c.Ring {
		if i > 0 && p == c.Ring[i-1] {
			continue
		}
		q := extrudePoint{float64(float32(p[0] - c.Origin[0])), float64(float32(p[1] - c.Origin[1]))}
		if len(corners) > 0 && q == corners[len(corners)-1] {
			return nil, nil, fmt.Sprintf("collapsed %d", i)
		}
		corners, source = append(corners, q), append(source, i)
	}
	if last := len(corners) - 1; last > 0 && corners[last] == corners[0] {
		if c.Ring[source[last]] != c.Ring[0] {
			return nil, nil, fmt.Sprintf("collapsed %d", source[last])
		}
		corners, source = corners[:last], source[:last]
	}
	if len(corners) < 3 {
		return nil, nil, fmt.Sprintf("few %d", len(corners))
	}
	want = "collinear"
	for _, p := range corners {
		if extrudeTurn(corners[0], corners[1], p).Sign() != 0 {
			want = "ok"
		}
	}
	if want == "ok" {
		for j := range corners {
			for i := range j {
				if extrudeTouch(corners, i, j) {
					return corners, source, "contact"
				}
			}
		}
	}
	return corners, source, want
}

// checkExtrude compares one line of the driver's output with the oracle. The
// mesh is nil if the footprint was rightly refused.
func checkExtrude(c extrudeCase, line string) (*extrudeMesh, error) {
	corners, source, want := extrudeExpect(c)
	if want == "contact" {
		var i, j int
		if _, err := fmt.Sscanf(line, "contact %d %d", &i, &j); err != nil {
			return nil, fmt.Errorf("want a contact, got %.80q", line)
		}
		i, j = slices.Index(source, i), slices.Index(source, j)
		if i < 0 || j <= i || !extrudeTouch(corners, i, j) {
			return nil, fmt.Errorf("%q: those edges do not touch", line)
		}
		return nil, nil
	}
	if want != "ok" {
		if line != want {
			return nil, fmt.Errorf("want %q, got %.80q", want, line)
		}
		return nil, nil
	}
	if c.wantCorners != 0 && len(corners) != c.wantCorners {
		return nil, fmt.Errorf("the case has %d corners, not %d", len(corners), c.wantCorners)
	}
	f := strings.Fields(line)
	m := len(corners)
	if len(f) != 3+48*m+12*m-12 || f[0] != "ok" {
		return nil, fmt.Errorf("want a mesh with %d corners, got %d fields: %.80q", m, len(f), line)
	}
	mesh := &extrudeMesh{clockwise: f[2] == "cw"}
	mesh.corners, _ = strconv.Atoi(f[1])
	for i := range 6 * m {
		var v [8]float32
		for k := range v {
			x, err := strconv.ParseFloat(f[3+8*i+k], 32)
			if err != nil {
				return nil, err
			}
			v[k] = float32(x)
		}
		mesh.vertices = append(mesh.vertices, v)
	}
	for _, s := range f[3+48*m:] {
		i, err := strconv.Atoi(s)
		if err != nil || i < 0 || i >= 6*m {
			return nil, fmt.Errorf("bad index %q", s)
		}
		mesh.indices = append(mesh.indices, i)
	}
	return mesh, mesh.check(c, corners)
}

// check tests the documented layout, and then the mesh alone.
func (mesh *extrudeMesh) check(c extrudeCase, corners []extrudePoint) error {
	m := len(corners)
	area := new(big.Rat) // twice the area of the plan
	for i := range corners {
		area.Add(area, extrudeTurn(corners[0], corners[i], corners[(i+1)%m]))
	}
	if mesh.corners != m || mesh.clockwise != (area.Sign() < 0) {
		return fmt.Errorf("%d corners, clockwise %v", mesh.corners, mesh.clockwise)
	}
	if mesh.clockwise {
		area.Neg(area)
		corners = slices.Clone(corners)
		slices.Reverse(corners[1:])
	}
	bottom, top := float32(c.Base), float32(c.Base+c.Height)
	position := func(i int, y float32) [3]float32 {
		return [3]float32{float32(corners[i%m][0]), y, 0 - float32(corners[i%m][1])}
	}
	at := func(i int) [3]float32 { return [3]float32(mesh.vertices[i][:3]) }
	for i := range m {
		v := 2*m + 4*i
		for k, want := range map[int][3]float32{
			i: position(i, top), m + i: position(i, bottom),
			v: position(i, bottom), v + 1: position(i+1, bottom), v + 2: position(i+1, top), v + 3: position(i, top),
		} {
			if at(k) != want {
				return fmt.Errorf("vertex %d is at %v, want %v", k, at(k), want)
			}
		}
		// u goes on around the corner, and v from the base to the top
		q, next := mesh.vertices[v:v+4], mesh.vertices[2*m+4*((i+1)%m)]
		if i+1 < m && q[1][6] != next[6] || i == 0 && q[0][6] != 0 || q[0][7] != 0 || q[2][7] != top-bottom {
			return fmt.Errorf("wall %d has texture coordinates %v", i, q)
		}
	}

	type edge [2][3]float32
	edges := map[edge]int{}
	plan := new(big.Rat)
	volume := new(big.Rat) // six times
	var reach float64      // the longest texture coordinate
	for _, v := range mesh.vertices {
		reach = math.Max(reach, math.Max(math.Abs(float64(v[6])), math.Abs(float64(v[7]))))
	}
	for t := 0; t < len(mesh.indices); t += 3 {
		var p [3]extrudeVec
		var v [3][8]float32
		for k := range 3 {
			v[k] = mesh.vertices[mesh.indices[t+k]]
			for d := range 3 {
				p[k][d] = extrudeRat(float64(v[k][d]))
			}
			edges[edge{at(mesh.indices[t+k]), at(mesh.indices[t+(k+1)%3])}]++
		}
		cross := func(a, b extrudeVec) (r extrudeVec) {
			for d := range 3 {
				r[d] = extrudeCross(a[(d+1)%3], a[(d+2)%3], b[(d+1)%3], b[(d+2)%3])
			}
			return
		}
		minus := func(a, b extrudeVec) (r extrudeVec) {
			for d := range 3 {
				r[d] = new(big.Rat).Sub(a[d], b[d])
			}
			return
		}
		normal := cross(minus(p[1], p[0]), minus(p[2], p[0]))
		for d, x := range cross(p[1], p[2]) {
			volume.Add(volume, new(big.Rat).Mul(p[0][d], x))
		}
		if normal[1].Sign() > 0 {
			plan.Add(plan, normal[1])
		}
		// scaled by the largest component, the exact normal fits in f64
		largest := new(big.Rat)
		for _, x := range normal {
			if a := new(big.Rat).Abs(x); a.Cmp(largest) > 0 {
				largest = a
			}
		}
		if largest.Sign() == 0 {
			return fmt.Errorf("triangle %d has no area", t/3)
		}
		var n [3]float64
		for d, x := range normal {
			n[d], _ = new(big.Rat).Quo(x, largest).Float64()
		}
		size := math.Sqrt(n[0]*n[0] + n[1]*n[1] + n[2]*n[2])
		for k := range v {
			for d := range n {
				if math.Abs(float64(v[k][3+d])-n[d]/size) > 1e-6 {
					return fmt.Errorf("triangle %d has normal %v, want %v over %v", t/3, v[k][3:6], n, size)
				}
			}
			// the texture keeps every length, and so every shape
			w := v[(k+1)%3]
			var long, flat float64
			for d := range 3 {
				long = math.Hypot(long, float64(w[d])-float64(v[k][d]))
			}
			flat = math.Hypot(float64(w[6])-float64(v[k][6]), float64(w[7])-float64(v[k][7]))
			if math.Abs(long-flat) > 3e-7*reach+math.Ldexp(1, -148) {
				return fmt.Errorf("triangle %d: an edge of %v is %v in the texture", t/3, long, flat)
			}
		}
		uv := func(k int) extrudePoint { return extrudePoint{float64(v[k][6]), float64(v[k][7])} }
		if extrudeTurn(uv(0), uv(1), uv(2)).Sign() < 0 {
			return fmt.Errorf("triangle %d is mirrored in the texture", t/3)
		}
	}
	for e, count := range edges {
		if count != 1 || edges[edge{e[1], e[0]}] != 1 {
			return fmt.Errorf("edge %v is not shared by two faces", e)
		}
	}
	if plan.Cmp(area) != 0 {
		return fmt.Errorf("twice the roof is %v, want %v", plan, area)
	}
	rise := new(big.Rat).Sub(extrudeRat(float64(top)), extrudeRat(float64(bottom)))
	if want := rise.Mul(rise, area).Mul(rise, big.NewRat(3, 1)); volume.Cmp(want) != 0 {
		return fmt.Errorf("six times the volume is %v, want %v", volume, want)
	}
	return nil
}

// extrudeDriver writes the cases as text, one on each line.
func extrudeDriver(cases []extrudeCase) string {
	var text strings.Builder
	for _, c := range cases {
		numbers := []float64{c.Origin[0], c.Origin[1], c.Base, c.Height}
		for _, p := range c.Ring {
			numbers = append(numbers, p[0], p[1])
		}
		for _, x := range numbers {
			text.WriteString(strconv.FormatFloat(x, 'g', -1, 64) + " ")
		}
		text.WriteString(`\n`)
	}
	return fmt.Sprintf(`module driver
import "std/extrude"
import "std/linalg"
import "std/scene"
import "std/str"

struct Mesh {
    work: [%[1]d]linalg.Vec2
    scratch: [%[2]d]u32
    vertices: [%[3]d]scene.Vertex
    uvs: [%[3]d]scene.Vec2
    indices: [%[4]d]u32
}

func number(x: usize) { print_str(" "); print_u64(u64(x)) }

func put(s: edit[str.String], x: f32) { s.push_str(" "); s.push_f64(f64(x)) }

func show(points: view[]linalg.Vec2, solid: extrude.Prism, mesh: edit[Mesh]) {
    match extrude.extrude_into(points, solid, mesh.work, mesh.scratch, mesh.vertices, mesh.uvs, mesh.indices) {
        Ok(r) => {
            print_str("ok")
            number(r.corners)
            if r.clockwise { print_str(" cw") } else { print_str(" ccw") }
            s := str.String.new()
            for i in 0usize..r.vertices {
                v := mesh.vertices[i]
                for x in [v.position.x, v.position.y, v.position.z, v.normal.x, v.normal.y, v.normal.z, mesh.uvs[i].x, mesh.uvs[i].y] { put(s, x) }
            }
            print_str(s.as_view())
            for i in 0usize..r.indices { number(usize(mesh.indices[i])) }
        }
        Err(e) => {
            match e {
                TooFewPoints(n) => { print_str("few"); number(n) }
                Collapsed(i) => { print_str("collapsed"); number(i) }
                Collinear => print_str("collinear")
                SelfContact(edges) => { print_str("contact"); number(edges.first); number(edges.second) }
                _ => print_str("other")
            }
        }
    }
    println()
}

func run(text: view[]u8) {
    var mesh: Mesh = zero()
    var points: [%[5]d]linalg.Vec2 = zero()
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
            // the first two are the origin, and the base and height
            show(points[2usize:n], extrude.Prism { origin: points[0usize], base: points[1usize].x, height: points[1usize].y }, mesh)
            n = 0usize
            start = i + 1usize
        }
    }
}

func main() -> i32 {
    run("%[6]s")
    return 0i32
}
`, maxExtrude, 3*maxExtrude, 6*maxExtrude, 12*maxExtrude, maxExtrude+2, text.String())
}

func extrudeLines(t *testing.T, cases []extrudeCase) []string {
	t.Helper()
	out := string(interpretProgram(t, "driver.kern", extrudeDriver(cases)))
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(lines) != len(cases) {
		t.Fatalf("got %d lines, want %d", len(lines), len(cases))
	}
	return lines
}

// TestExtrudeOracle needs no toolchain: it runs the Go interpreter.
func TestExtrudeOracle(t *testing.T) {
	cases := extrudeCases()
	counts := map[string]int{}
	for i, line := range extrudeLines(t, cases) {
		mesh, err := checkExtrude(cases[i], line)
		if err != nil {
			t.Errorf("case %d %v: %v", i, cases[i], err)
		}
		kind := strings.Fields(line)[0]
		if mesh != nil && mesh.clockwise {
			kind = "ok clockwise"
		}
		counts[kind]++
	}
	t.Logf("%v", counts)
	// the cases must keep covering every outcome
	for _, kind := range []string{"ok", "ok clockwise", "contact", "collinear", "collapsed"} {
		if counts[kind] < 5 {
			t.Errorf("only %d cases gave %s", counts[kind], kind)
		}
	}
}

// TestExtrudeSelfhost runs the fixtures and the oracle's cases with the
// self-hosted compiler. The latter must print what the Go interpreter does.
func TestExtrudeSelfhost(t *testing.T) {
	bin := frontBinary(t)
	programs := map[string][]byte{}
	for _, name := range []string{"extrude_shapes", "extrude_errors"} {
		path := filepath.Join("run", name+".kern")
		want, err := os.ReadFile(filepath.Join("run", name+".out"))
		if err != nil {
			t.Fatal(err)
		}
		programs[path] = want
	}
	src := extrudeDriver(extrudeCases())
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

const wasmExtrudeLibrary = `module lib
import "std/extrude"
import "std/linalg"
import "std/scene"

contract { requires "points addresses 2 + n f64 pairs, and the others the room that std/extrude asks for n points, all apart" }
func run(points: RawPtr[linalg.Vec2], n: usize, work: RawPtr[linalg.Vec2], scratch: RawPtr[u32], vertices: RawPtr[scene.Vertex], uvs: RawPtr[scene.Vec2], indices: RawPtr[u32]) -> u32 {
    unsafe {
        with all := ptr_view_seq(points, n + 2usize) {
            with w := ptr_edit_seq(work, extrude.work_len(n)) {
                with s := ptr_edit_seq(scratch, extrude.scratch_len(n)) {
                    with v := ptr_edit_seq(vertices, extrude.vertices_len(n)) {
                        with t := ptr_edit_seq(uvs, extrude.vertices_len(n)) {
                            with i := ptr_edit_seq(indices, extrude.indices_len(n)) {
                                solid := extrude.Prism { origin: all[0usize], base: all[1usize].x, height: all[1usize].y }
                                match extrude.extrude_into(all[2usize:n + 2usize], solid, w, s, v, t, i) {
                                    Ok(r) => return u32(r.corners)
                                    Err(e) => return 0u32
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}
extern "C" func extrude_ring(points: RawPtr[linalg.Vec2], n: usize, work: RawPtr[linalg.Vec2], scratch: RawPtr[u32], vertices: RawPtr[scene.Vertex], uvs: RawPtr[scene.Vec2], indices: RawPtr[u32]) -> u32 {
    return run(points, n, work, scratch, vertices, uvs, indices)
}
`

// The result is the number of corners, or 0 for an error.
const wasmExtrudeHost = `
import assert from "node:assert/strict";
import {createHash} from "node:crypto";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";

const cases = %s, want = %s, max = %d;
const [path, arch] = process.argv.slice(1), word = arch === "wasm64" ? BigInt : Number;
const lib = openLibrary(new WebAssembly.Module(readFileSync(path)), {
  extrude_ring: Array(7).fill("usize")
}, arch, {extrude_ring: "u32"});
// points, work, scratch, vertices, uvs, indices, end
const at = [16 * max + 32, 16 * max, 12 * max, 144 * max, 48 * max, 48 * max].reduce((a, n) => [...a, a.at(-1) + n], [0]);
const base = lib.reserve(at[6]), mem = lib.view(base, at[6]);
const data = new DataView(mem.buffer, mem.byteOffset, at[6]);
assert.equal(mem.byteOffset %% 8, 0);

cases.forEach((c, k) => {
  [...c.Origin, c.Base, c.Height, ...c.Ring.flat()].forEach((x, i) => data.setFloat64(8 * i, x, true));
  const p = i => base + word(at[i]);
  const m = lib.call("extrude_ring", p(0), word(c.Ring.length), p(1), p(2), p(3), p(4), p(5));
  assert.equal(m, want[k].Corners, "corners of case " + k);
  if (m === 0) return;
  const hash = createHash("sha256");
  for (const [start, n] of [[at[3], 144 * m], [at[4], 48 * m], [at[5], 48 * m - 48]]) hash.update(mem.subarray(start, start + n));
  assert.equal(hash.digest("hex"), want[k].Hash, "mesh of case " + k);
});
`

// TestExtrudeWasm requires wasm32 and wasm64 builds to write the bytes of
// the meshes that the oracle accepts.
func TestExtrudeWasm(t *testing.T) {
	type result struct {
		Corners int
		Hash    string
	}
	cases := extrudeCases()
	results := make([]result, len(cases))
	for i, line := range extrudeLines(t, cases) {
		mesh, err := checkExtrude(cases[i], line)
		if err != nil {
			t.Fatalf("case %d: %v", i, err)
		}
		if mesh == nil {
			continue
		}
		var vertices, uvs, indices []byte
		for _, v := range mesh.vertices {
			for k, x := range v {
				if k < 6 {
					vertices = binary.LittleEndian.AppendUint32(vertices, math.Float32bits(x))
				} else {
					uvs = binary.LittleEndian.AppendUint32(uvs, math.Float32bits(x))
				}
			}
		}
		for _, x := range mesh.indices {
			indices = binary.LittleEndian.AppendUint32(indices, uint32(x))
		}
		sum := sha256.Sum256(slices.Concat(vertices, uvs, indices))
		results[i] = result{mesh.corners, hex.EncodeToString(sum[:])}
	}
	data, err := json.Marshal(cases)
	if err != nil {
		t.Fatal(err)
	}
	want, err := json.Marshal(results)
	if err != nil {
		t.Fatal(err)
	}
	testWasmStdLibrary(t, wasmExtrudeLibrary, fmt.Sprintf(wasmExtrudeHost, data, want, maxExtrude))
}

// TestExtrudeFreestanding fails if std/extrude gains a hosted dependency.
func TestExtrudeFreestanding(t *testing.T) {
	_, write, run := selfhostJSONProject(t)
	write("lib.kern", wasmExtrudeLibrary)
	write("kern.mod", `{"entry":"lib.kern","env":"freestanding"}`)
	for _, level := range []string{"debug", "release"} {
		run(0, new(any), "check", "--env=freestanding", "--opt="+level)
	}
}

// TestExtrudeDocsExamples runs the guide's programs. Each is followed by the
// text it prints, and one without a main is checked only.
func TestExtrudeDocsExamples(t *testing.T) {
	path := filepath.Join("..", "docs", "extrude.md")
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
