package tests

import (
	"bytes"
	"fmt"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// smoothCase is one call of mesh.tangents and one of mesh.smooth_tangents
// on the same mesh.
type smoothCase struct {
	name    string
	mesh    meshCase
	normals []meshVec
	groups  []int
	results int // length of the results, if not that of the vertices
	work    int // length of the scratch storage, if not four for each vertex
}

type smoothReport struct{ skipped, fallbacks, mixed int }

type smoothResult struct {
	err           string
	plain, smooth [][4]float64
	before, after smoothReport
}

// smoothDriver prints both calls for each case. Results start as a marker,
// which an error has to leave alone.
func smoothDriver(cases []smoothCase) string {
	var text strings.Builder
	number := func(x float64) { text.WriteString(strconv.FormatFloat(x, 'g', -1, 64) + " ") }
	for _, c := range cases {
		n := len(c.mesh.pos)
		results, work := n, 4*n
		if c.results != 0 {
			results = c.results
		}
		if c.work != 0 {
			work = c.work
		}
		for _, x := range []int{n, len(c.mesh.indices), len(c.groups), results, work} {
			number(float64(x))
		}
		for i, p := range c.mesh.pos {
			for _, x := range append(append(p[:], c.normals[i][:]...), c.mesh.uv[i][:]...) {
				number(x)
			}
		}
		for _, x := range append(append([]int{}, c.mesh.indices...), c.groups...) {
			number(float64(x))
		}
	}
	return fmt.Sprintf(`module driver
import "std/mesh"
import "std/scene"
import "std/str"

func next(text: view[]u8, at: edit[usize]) -> f64 {
    start := at
    while text[at] != 32u8 { at = at + 1usize }
    at = at + 1usize
    match str.parse_f64(text[start:at - 1usize]) {
        Some(x) => return x
        None => trap()
    }
}

func next3(text: view[]u8, at: edit[usize]) -> scene.Vec3 {
    x := f32(next(text, at))
    y := f32(next(text, at))
    z := f32(next(text, at))
    return scene.xyz(x, y, z)
}

func show(r: Result[mesh.Report, mesh.Error], tangents: view[]scene.Tangent) {
    s := str.String.new()
    match r {
        Ok(report) => {
            s.push_str("ok")
            for x in [report.skipped, report.fallbacks, report.mixed] { s.push_str(" "); s.push_u64(u64(x)) }
        }
        Err(e) => {
            match e {
                Length => s.push_str("length")
                Index => s.push_str("index")
                NonFinite => s.push_str("non-finite")
                Normal => s.push_str("normal")
                Capacity => s.push_str("capacity")
            }
            s.push_str(" 0 0 0")
        }
    }
    for t in tangents {
        for x in [t.x, t.y, t.z, t.w] { s.push_str(" "); s.push_f64(f64(x)) }
    }
    print_str(s.as_view())
    println()
}

func one(text: view[]u8, at: edit[usize]) {
    var vertices: [128]scene.Vertex = zero()
    var uvs: [128]scene.Vec2 = zero()
    var indices: [512]u32 = zero()
    var groups: [128]u32 = zero()
    var tangents: [128]scene.Tangent = zero()
    var work: [512]mesh.Sum = zero()
    n := usize(next(text, at))
    m := usize(next(text, at))
    grouped := usize(next(text, at))
    results := usize(next(text, at))
    storage := usize(next(text, at))
    for i in 0usize..n {
        position := next3(text, at)
        normal := next3(text, at)
        vertices[i] = scene.vertex(position, normal)
        u := f32(next(text, at))
        v := f32(next(text, at))
        uvs[i] = scene.vec2(u, v)
    }
    for i in 0usize..m { indices[i] = u32(next(text, at)) }
    for i in 0usize..grouped { groups[i] = u32(next(text, at)) }
    marker := scene.Tangent { x: 7.0f32, y: 7.0f32, z: 7.0f32, w: 7.0f32 }
    for i in 0usize..results { tangents[i] = marker }
    show(mesh.tangents(vertices[0usize:n], uvs[0usize:n], indices[0usize:m], tangents[0usize:results], work), tangents[0usize:results])
    for i in 0usize..results { tangents[i] = marker }
    // Old contents of the scratch storage must not matter.
    for i in 0usize..storage { work[i] = mesh.Sum { direction: mesh.wide(scene.xyz(500.0f32, 600.0f32, 700.0f32)), weight: 1000.0f64 } }
    show(mesh.smooth_tangents(vertices[0usize:n], uvs[0usize:n], indices[0usize:m], groups[0usize:grouped], tangents[0usize:results], work[0usize:storage]), tangents[0usize:results])
}

func run(text: view[]u8) {
    var at: usize = 0usize
    while at < len(text) { one(text, at) }
}

func main() -> i32 {
    run("%s")
    return 0i32
}
`, text.String())
}

func runSmooth(t *testing.T, cases []smoothCase) []smoothResult {
	t.Helper()
	out := interpretProgram(t, "driver.kern", smoothDriver(cases))
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != 2*len(cases) {
		t.Fatalf("%d lines for %d cases", len(lines), len(cases))
	}
	read := func(line string) (status string, r smoothReport, tangents [][4]float64) {
		f := strings.Fields(line)
		x := make([]float64, len(f)-1)
		for i := range x {
			x[i] = parseOracleFloat(t, f[i+1], "tangent")
		}
		r = smoothReport{int(x[0]), int(x[1]), int(x[2])}
		for x = x[3:]; len(x) >= 4; x = x[4:] {
			tangents = append(tangents, [4]float64(x[:4]))
		}
		return f[0], r, tangents
	}
	results := make([]smoothResult, len(cases))
	for i := range results {
		_, results[i].before, results[i].plain = read(lines[2*i])
		results[i].err, results[i].after, results[i].smooth = read(lines[2*i+1])
	}
	return results
}

func smoothDirection(t [4]float64) meshVec { return meshVec(t[:3]) }

func smoothDegrees(a, b meshVec) float64 {
	c := a.cross(b)
	return math.Atan2(math.Sqrt(c.dot(c)), a.dot(b)) * 180 / math.Pi
}

func alone(n int) []int {
	r := make([]int, n)
	for i := range r {
		r[i] = i
	}
	return r
}

const smoothAround, smoothRows = 12, 5 // rows at latitudes -60, -30, 0, 30 and 60

// smoothSphere is a sphere with a vertex at each pole for every segment. u
// goes around once, from 0 to 1. The first and last vertices of each row are
// a seam.
func smoothSphere() (c smoothCase) {
	c.name = "sphere"
	add := func(latitude, turn, u float64) int {
		s, k := math.Sincos(2 * math.Pi * turn / smoothAround)
		y, r := math.Sincos(latitude * math.Pi / 180)
		p := meshVec{r * k, y, -r * s}
		c.mesh.pos = append(c.mesh.pos, p)
		c.normals = append(c.normals, p)
		c.mesh.uv = append(c.mesh.uv, [2]float64{u, latitude/180 + 0.5})
		return len(c.mesh.pos) - 1
	}
	for row := range smoothRows {
		for i := range smoothAround + 1 {
			add(float64(30*row-60), float64(i%smoothAround), float64(i)/smoothAround)
		}
	}
	at := func(row, i int) int { return row*(smoothAround+1) + i }
	for i := range smoothAround {
		for row := range smoothRows - 1 {
			a, b, d, e := at(row, i), at(row, i+1), at(row+1, i), at(row+1, i+1)
			c.mesh.indices = append(c.mesh.indices, a, b, e, a, e, d)
		}
		u := (float64(i) + 0.5) / smoothAround
		south := add(-90, 0, u)
		north := add(90, 0, u)
		// The poles are exact, so that they could be grouped by mistake.
		for _, k := range []int{south, north} {
			p := meshVec{0, math.Copysign(1, c.mesh.pos[k][1]), 0}
			c.mesh.pos[k], c.normals[k] = p, p
		}
		c.mesh.indices = append(c.mesh.indices, at(0, i+1), at(0, i), south, at(smoothRows-1, i), at(smoothRows-1, i+1), north)
	}
	c.groups = alone(len(c.mesh.pos))
	for row := range smoothRows {
		c.groups[at(row, smoothAround)] = at(row, 0)
	}
	return c
}

func TestMeshSmoothTangentsSphere(t *testing.T) {
	flipped, repeated := smoothSphere(), smoothSphere()
	flipped.name, repeated.name = "v flipped", "u repeated"
	for i := range flipped.mesh.uv {
		flipped.mesh.uv[i][1] *= -1
		repeated.mesh.uv[i][0] = 3*repeated.mesh.uv[i][0] - 1
	}
	cases := []smoothCase{smoothSphere(), flipped, repeated}
	for k, r := range runSmooth(t, cases) {
		t.Run(cases[k].name, func(t *testing.T) {
			w := 1.0
			if k == 1 {
				w = -1
			}
			if r.err != "ok" || r.after != r.before || r.after != (smoothReport{}) {
				t.Fatalf("%s, %+v then %+v", r.err, r.before, r.after)
			}
			for row := range smoothRows {
				a, b := row*(smoothAround+1), row*(smoothAround+1)+smoothAround
				y := math.Abs(math.Sin(float64(30*row-60) * math.Pi / 180))
				// Each side has the direction of its chord, laid into the plane
				// of the normal. At 60 degrees the two are 26.1 degrees apart.
				jump := 2 * math.Atan(y*math.Tan(math.Pi/smoothAround)) * 180 / math.Pi
				if got := smoothDegrees(smoothDirection(r.plain[a]), smoothDirection(r.plain[b])); math.Abs(got-jump) > 1e-3 {
					t.Errorf("row %d: tangents differ by %v degrees, want %v", row, got, jump)
				}
				if r.smooth[a] != r.smooth[b] {
					t.Errorf("row %d: seam has %v and %v", row, r.smooth[a], r.smooth[b])
				}
				// The seam is at z = 0, where the circle runs towards -z.
				if !smoothDirection(r.smooth[a]).near(meshVec{0, 0, -1}) || r.smooth[a][3] != w {
					t.Errorf("row %d: seam tangent is %v", row, r.smooth[a])
				}
			}
			for i := range r.plain {
				seam := i < smoothRows*(smoothAround+1) && i%(smoothAround+1)%smoothAround == 0
				if !seam && r.smooth[i] != r.plain[i] {
					t.Errorf("vertex %d is not on the seam, and changed from %v to %v", i, r.plain[i], r.smooth[i])
				}
			}
		})
	}
}

// smoothSquares puts two unit squares at z = 0 around the line x = 0. Each
// has vertices of its own: 0 and 1 on the line for the left one, and 4 and 5
// for the right. u and v are functions of the position on each side.
func smoothSquares(name string, left, right func(x, y float64) [2]float64) (c smoothCase) {
	c.name = name
	for side, uv := range []func(x, y float64) [2]float64{left, right} {
		x := float64(2*side - 1)
		for _, p := range [][2]float64{{0, 0}, {0, 1}, {x, 0}, {x, 1}} {
			c.mesh.pos = append(c.mesh.pos, meshVec{p[0], p[1], 0})
			c.normals = append(c.normals, meshVec{0, 0, 1})
			c.mesh.uv = append(c.mesh.uv, uv(p[0], p[1]))
		}
	}
	c.mesh.indices = []int{2, 0, 1, 2, 1, 3, 4, 6, 7, 4, 7, 5}
	c.groups = []int{0, 1, 2, 3, 0, 1, 6, 7}
	return c
}

func TestMeshSmoothTangentsSides(t *testing.T) {
	plain := func(x, y float64) [2]float64 { return [2]float64{x, y} }
	mirror := func(x, y float64) [2]float64 { return [2]float64{-x, y} }
	turned := func(x, y float64) [2]float64 { return [2]float64{y, -x} }
	opposite := func(x, y float64) [2]float64 { return [2]float64{-x, -y} }
	flat := func(x, y float64) [2]float64 { return [2]float64{} }

	islands := smoothSquares("islands left alone", plain, turned)
	islands.groups = alone(8)
	empty := smoothSquares("one side without texture", plain, flat)
	empty.mesh.uv[5] = [2]float64{0, 1}
	unused := smoothSquares("unused copies", plain, plain)
	unused.mesh.indices = unused.mesh.indices[:6]
	// Vertex 0 is named by the others but is in a group of its own.
	named := smoothSquares("named from outside", plain, turned)
	named.groups[0] = 2
	named.mesh.pos[2], named.mesh.uv[2] = named.mesh.pos[0], named.mesh.uv[0]
	named.mesh.indices = []int{0, 1, 3, 4, 6, 7, 4, 7, 5}

	x, d := [4]float64{1, 0, 0, 1}, math.Sqrt(0.5)
	cases := []struct {
		smoothCase
		want   [2][4]float64 // vertices 0 and 4
		report smoothReport
	}{
		{smoothSquares("mirrored", plain, mirror), [2][4]float64{x, {-1, 0, 0, -1}}, smoothReport{}},
		{islands, [2][4]float64{x, {0, 1, 0, 1}}, smoothReport{}},
		// Nothing here can tell that these do not belong together.
		{smoothSquares("islands grouped by the caller", plain, turned), [2][4]float64{{d, d, 0, 1}, {d, d, 0, 1}}, smoothReport{}},
		{smoothSquares("cancelled", plain, opposite), [2][4]float64{x, {-1, 0, 0, 1}}, smoothReport{fallbacks: 4}},
		{empty, [2][4]float64{x, x}, smoothReport{skipped: 2, fallbacks: 4}},
		{unused, [2][4]float64{x, x}, smoothReport{fallbacks: 4}},
	}
	var input []smoothCase
	for _, c := range cases {
		input = append(input, c.smoothCase)
	}
	input = append(input, named)
	results := runSmooth(t, input)
	for i, c := range cases {
		r := results[i]
		if r.err != "ok" || r.after != c.report {
			t.Errorf("%s: %s %+v, want %+v", c.name, r.err, r.after, c.report)
			continue
		}
		for j, k := range []int{0, 4} {
			if !smoothDirection(r.smooth[k]).near(smoothDirection(c.want[j])) || r.smooth[k][3] != c.want[j][3] {
				t.Errorf("%s: vertex %d has %v, want %v", c.name, k, r.smooth[k], c.want[j])
			}
		}
	}
	if r := results[len(cases)]; r.err != "ok" || !smoothDirection(r.smooth[4]).near(meshVec{0, 1, 0}) {
		t.Errorf("%s: %s, vertex 4 has %v", named.name, r.err, r.smooth[4])
	}
}

// Groups that are not seams, and every other bad input, change nothing.
func TestMeshSmoothTangentsErrors(t *testing.T) {
	plain := func(x, y float64) [2]float64 { return [2]float64{x, y} }
	make := func(name string, change func(c *smoothCase)) smoothCase {
		c := smoothSquares(name, plain, plain)
		change(&c)
		return c
	}
	poles := smoothSphere()
	first := smoothRows * (smoothAround + 1)
	poles.groups[first+2] = first
	cases := []struct {
		smoothCase
		want string
	}{
		{make("good", func(c *smoothCase) {}), "ok"},
		{make("whole repeats", func(c *smoothCase) { c.mesh.uv[4] = [2]float64{-3, 7} }), "ok"},
		{make("rounded repeat", func(c *smoothCase) { c.mesh.uv[0][0], c.mesh.uv[4][0] = 0.1, 1.1 }), "ok"},
		{make("hard crease", func(c *smoothCase) { c.normals[4] = meshVec{0, 1, 0} }), "normal"},
		{make("slight crease", func(c *smoothCase) { c.normals[4] = meshVec{0, 0.001, 1} }), "normal"},
		{make("normal not a unit", func(c *smoothCase) { c.normals[0], c.normals[4] = meshVec{0, 0, 2}, meshVec{0, 0, 2} }), "normal"},
		{make("another place", func(c *smoothCase) { c.groups[4] = 1 }), "index"},
		{make("almost the place", func(c *smoothCase) { c.mesh.pos[4][0] = 1e-6 }), "index"},
		{make("another island in u", func(c *smoothCase) { c.mesh.uv[4][0] = 0.25 }), "index"},
		{make("another island in v", func(c *smoothCase) { c.mesh.uv[4][1] = 0.999 }), "index"},
		{poles, "index"},
		{make("group too large", func(c *smoothCase) { c.groups[4] = 8 }), "index"},
		{make("index too large", func(c *smoothCase) { c.mesh.indices[11] = 8 }), "index"},
		{make("short groups", func(c *smoothCase) { c.groups = c.groups[:7] }), "length"},
		{make("half a triangle", func(c *smoothCase) { c.mesh.indices = c.mesh.indices[:11] }), "length"},
		{make("short results", func(c *smoothCase) { c.results = 7 }), "length"},
		{make("short scratch", func(c *smoothCase) { c.work = 31 }), "capacity"},
		{make("infinite position", func(c *smoothCase) { c.mesh.pos[4][0] = 1e39 }), "non-finite"},
		{make("infinite coordinate", func(c *smoothCase) { c.mesh.uv[4][0] = 1e39 }), "non-finite"},
	}
	var input []smoothCase
	for _, c := range cases {
		input = append(input, c.smoothCase)
	}
	for i, r := range runSmooth(t, input) {
		if r.err != cases[i].want {
			t.Errorf("%s: %s, want %s", cases[i].name, r.err, cases[i].want)
		}
		for _, x := range r.smooth {
			if (x == [4]float64{7, 7, 7, 7}) != (r.err != "ok") {
				t.Errorf("%s: %s with result %v", cases[i].name, r.err, x)
				break
			}
		}
	}
}

// smoothRandom gives the vertices of random small meshes up to three copies
// with whole repeats between them, and each triangle any of the copies.
func smoothRandom(rng *rand.Rand, separate bool) (c smoothCase) {
	base := randomMesh(rng)
	var copies [][]int
	for i, p := range base.pos {
		normal := meshVec{}
		normal[rng.Intn(3)] = float64(2*rng.Intn(2) - 1)
		var all []int
		for range 1 + rng.Intn(3) {
			all = append(all, len(c.mesh.pos))
			uv := [2]float64{base.uv[i][0]/4 + float64(rng.Intn(3)-1), base.uv[i][1]/4 + float64(rng.Intn(3)-1)}
			c.mesh.pos, c.normals, c.mesh.uv = append(c.mesh.pos, p), append(c.normals, normal), append(c.mesh.uv, uv)
		}
		named := all[rng.Intn(len(all))]
		for _, k := range all {
			if separate {
				named = k
			}
			c.groups = append(c.groups, named)
		}
		copies = append(copies, all)
	}
	for _, i := range base.indices {
		c.mesh.indices = append(c.mesh.indices, copies[i][rng.Intn(len(copies[i]))])
	}
	return c
}

func TestMeshSmoothTangentsOracle(t *testing.T) {
	rng := rand.New(rand.NewSource(20270101))
	var cases []smoothCase
	for i := range 120 {
		cases = append(cases, smoothRandom(rng, i%4 == 0))
	}
	var seen struct{ joined, mirrored, cancelled, mixed int }
	for i, r := range runSmooth(t, cases) {
		c := cases[i]
		n := len(c.mesh.pos)
		if r.err != "ok" {
			t.Fatalf("mesh %d: %s", i, r.err)
		}
		if i%4 == 0 {
			if fmt.Sprint(r.smooth, r.after) != fmt.Sprint(r.plain, r.before) {
				t.Fatalf("mesh %d: separate vertices do not get what tangents gives", i)
			}
			continue
		}
		type sum struct {
			direction meshVec
			weight    float64
		}
		own, groups := make([][2]sum, n), make([][2]sum, n)
		triangles, _ := c.mesh.corners()
		for _, tri := range triangles {
			for _, k := range tri {
				if k.side == 0 {
					continue
				}
				flat := k.along.unit()
				flat = flat.plus(c.normals[k.vertex], -flat.dot(c.normals[k.vertex]))
				if flat.dot(flat) < 1e-12 {
					continue
				}
				s := &own[k.vertex][int(1-k.side)/2]
				s.direction = s.direction.plus(flat.unit(), k.angle)
				s.weight += k.angle
			}
		}
		// Rounding decides a vertex with equal angles on both sides.
		side, tied := make([]int, n), make([]bool, n)
		for k, s := range own {
			if s[1].weight > s[0].weight {
				side[k] = 1
			}
			if s[0].weight > 0 && s[1].weight > 0 {
				seen.mixed++
				if math.Abs(s[0].weight-s[1].weight) < 1e-9 {
					tied[c.groups[k]] = true
				}
			}
			g := &groups[c.groups[k]][side[k]]
			g.direction = g.direction.plus(s[side[k]].direction, 1)
			g.weight += s[side[k]].weight
		}
		fallbacks, ties := 0, 0
		for k, got := range r.smooth {
			if tied[c.groups[k]] {
				ties++
				continue
			}
			mine, group := own[k][side[k]], groups[c.groups[k]][side[k]]
			settled := func(s sum) bool { return s.direction.dot(s.direction) > 1e-16 }
			w := float64(1 - 2*side[k])
			want := group
			if mine.weight == 0 || !settled(group) {
				fallbacks++
				want = mine
				if group.weight > 0 {
					seen.cancelled++
				}
			}
			direction := smoothDirection(got)
			if !settled(want) {
				if got != r.plain[k] || got[3] != 1 || math.Abs(direction.dot(c.normals[k])) > 1e-6 || math.Abs(direction.dot(direction)-1) > 1e-6 {
					t.Fatalf("mesh %d %+v: vertex %d has stand-in %v", i, c, k, got)
				}
				continue
			}
			if !direction.near(want.direction.unit()) || got[3] != w {
				t.Fatalf("mesh %d %+v: vertex %d has %v, want %v and %v", i, c, k, got, want.direction.unit(), w)
			}
			if group.weight > mine.weight {
				seen.joined++
				if w < 0 {
					seen.mirrored++
				}
			}
		}
		if ties == 0 && r.after.fallbacks != fallbacks || r.after.skipped != r.before.skipped || r.after.mixed != r.before.mixed {
			t.Fatalf("mesh %d: %+v after %+v, want %d fallbacks", i, r.after, r.before, fallbacks)
		}
	}
	if seen.joined < 100 || seen.mirrored < 20 || seen.cancelled < 5 || seen.mixed < 20 {
		t.Errorf("too few interesting vertices: %+v", seen)
	}
}

// smoothRevolved is the mesh that the seam tests found the jump on: a sphere
// of 12 segments from std/revolve. It prints, for each vertex at the start of
// u on a ring, its height and the angle in degrees to the tangent of its copy
// at the end, from tangents and from smooth_tangents.
const smoothRevolved = `module driver
import "std/linalg"
import "std/math"
import "std/mesh"
import "std/revolve"
import "std/scene"
import "std/str"

func apart(a: scene.Tangent, b: scene.Tangent) -> f64 {
    expect(a.w == 1.0f32 && b.w == 1.0f32)
    return mesh.angle_between(mesh.wide(scene.xyz(a.x, a.y, a.z)), mesh.wide(scene.xyz(b.x, b.y, b.z))) * 180.0f64 / math.pi
}

func main() -> i32 {
    var profile: [7]linalg.Vec2 = zero()
    for i in 0usize..7usize {
        turn := linalg.sin_cos(math.pi * (f64(i) / 6.0f64 - 0.5f64))
        profile[i] = linalg.vec2(2.0f64 * turn.cos, 2.0f64 * turn.sin)
    }
    profile[0usize].x = 0.0f64
    profile[6usize].x = 0.0f64
    var vertices: [256]scene.Vertex = zero()
    var uvs: [256]scene.Vec2 = zero()
    var indices: [512]u32 = zero()
    var groups: [256]u32 = zero()
    var before: [256]scene.Tangent = zero()
    var after: [256]scene.Tangent = zero()
    var work: [1024]mesh.Sum = zero()
    surface := revolve.Surface { segments: 12usize, ring: false, crease: 1.0f64, tile: linalg.vec2(1.5f64, 0.5f64) }
    match revolve.revolve_into(profile, surface, vertices, uvs, indices) {
        Ok(made) => {
            n := made.vertices
            for i in 0usize..n { groups[i] = u32(i) }
            for i in 0usize..n {
                if uvs[i].x == 0.0f32 {
                    for k in i + 1usize..n {
                        if uvs[k].x > 7.5f32 && uvs[k].y == uvs[i].y && vertices[k].position == vertices[i].position { groups[k] = u32(i) }
                    }
                }
            }
            match mesh.tangents(vertices[0usize:n], uvs[0usize:n], indices[0usize:made.indices], before[0usize:n], work) {
                Ok(r) => expect(r.fallbacks == 0usize)
                Err(e) => trap()
            }
            match mesh.smooth_tangents(vertices[0usize:n], uvs[0usize:n], indices[0usize:made.indices], groups[0usize:n], after[0usize:n], work) {
                Ok(r) => expect(r.fallbacks == 0usize)
                Err(e) => trap()
            }
            for k in 0usize..n {
                g := usize(groups[k])
                if g != k {
                    s := str.String.new()
                    s.push_f64(f64(vertices[k].position.y))
                    s.push_str(" ")
                    s.push_f64(apart(before[g], before[k]))
                    s.push_str(" ")
                    s.push_f64(apart(after[g], after[k]))
                    print_str(s.as_view())
                    println()
                }
            }
        }
        Err(e) => trap()
    }
    return 0i32
}
`

func TestMeshSmoothTangentsRevolved(t *testing.T) {
	out := strings.TrimSpace(string(interpretProgram(t, "driver.kern", smoothRevolved)))
	worst, pairs := 0.0, 0
	for _, line := range strings.Split(out, "\n") {
		var y, before, after float64
		if _, err := fmt.Sscan(line, &y, &before, &after); err != nil {
			t.Fatalf("%q: %v", line, err)
		}
		pairs++
		worst = max(worst, before)
		if want := 2 * math.Atan(math.Abs(y)/2*math.Tan(math.Pi/12)) * 180 / math.Pi; math.Abs(before-want) > 1e-3 {
			t.Errorf("at height %v tangents differ by %v degrees, want %v", y, before, want)
		}
		if after > 1e-4 {
			t.Errorf("at height %v smooth tangents differ by %v degrees", y, after)
		}
	}
	// Six bands, of which the two at the poles have one ring each.
	if pairs != 10 || math.Abs(worst-26.1) > 0.1 {
		t.Errorf("%d pairs differ by up to %v degrees, want 10 and 26.1", pairs, worst)
	}
}

// TestMeshSmoothTangentsSelfhost requires the same bits from the self-hosted
// compiler.
func TestMeshSmoothTangentsSelfhost(t *testing.T) {
	bin := frontBinary(t)
	rng := rand.New(rand.NewSource(7))
	cases := []smoothCase{smoothSphere()}
	for range 20 {
		cases = append(cases, smoothRandom(rng, false))
	}
	for name, src := range map[string]string{"meshes": smoothDriver(cases), "revolved": smoothRevolved} {
		want := interpretProgram(t, "driver.kern", src)
		path := filepath.Join(t.TempDir(), "driver.kern")
		if err := os.WriteFile(path, []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
		for _, m := range configSelfhostModes {
			t.Run(name+"/"+m.name, func(t *testing.T) {
				if got := runConfigSelfhost(t, bin, m.args, path); !bytes.Equal(got, want) {
					i := firstDiff(string(want), string(got))
					t.Fatalf("mismatch at %d: want %q, got %q", i, around(string(want), i), around(string(got), i))
				}
			})
		}
	}
}
