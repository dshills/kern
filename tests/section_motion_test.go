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
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dshills/kern/compiler/backend/native"
)

// These tests move a plane through closed solids with holes, cut them with
// std/section and join the result with std/contour. The solids are unions of
// boxes on a grid, so what to expect follows from the boxes and never from
// triangles: the area from the volume of a box below a plane, the outlines,
// holes and junctions from the boxes, faces and edges that the plane crosses,
// and the winding numbers from whether a box contains a point.

// motionDriver reads solids, each with its planes, and prints a line for each
// plane: the points and coplanar of section.Report, and what put_result does.
const motionDriver = `module driver
import "std/contour"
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

func main() -> i32 {
    var input: Vec[u8] = Vec[u8].new()
    match io.read_stdin() {
        Ok(b) => input = b
        Err(e) => return 2i32
    }
    pos := 0usize
    solids := usize(number(input.as_view(), pos))
    for solid in 0usize..solids {
        vertices := Vec[scene.Vertex].new()
        indices := Vec[u32].new()
        segments := Vec[section.Segment].new()
        results := Vec[section.Segment].new()
        paths := Vec[contour.Path].new()
        work := Vec[contour.Link].new()
        n := usize(number(input.as_view(), pos))
        m := usize(number(input.as_view(), pos))
        planes := usize(number(input.as_view(), pos))
        for i in 0usize..n {
            x := f32(number(input.as_view(), pos))
            y := f32(number(input.as_view(), pos))
            z := f32(number(input.as_view(), pos))
            vertices.push(scene.vertex(scene.xyz(x, y, z), scene.uniform(0.0f32)))
        }
        for i in 0usize..m {
            indices.push(u32(number(input.as_view(), pos)))
            if i % 3usize == 0usize {
                segments.push(zero[section.Segment]())
                results.push(zero[section.Segment]())
                paths.push(zero[contour.Path]())
                work.push(zero[contour.Link]())
            }
        }
        for i in 0usize..planes {
            var p: [7]f64 = zero()
            for j in 0usize..7usize { p[j] = number(input.as_view(), pos) }
            plane := section.Plane { point: geometry.vec3(p[0usize], p[1usize], p[2usize]), normal: geometry.vec3(p[3usize], p[4usize], p[5usize]) }
            count := 0usize
            match section.cut(vertices.as_view(), indices.as_view(), plane, p[6usize], segments.as_edit()) {
                Ok(r) => {
                    count = r.count
                    put(r.points)
                    put(r.coplanar)
                }
                Err(e) => return 3i32
            }
            match contour.join(segments.as_view()[0usize:count], results.as_edit(), paths.as_edit(), work.as_edit()) {
                Ok(r) => put_result(r, paths.as_view(), results.as_view())
                Err(e) => return 4i32
            }
        }
    }
    return 0i32
}
` + contourPrint

type motionVec [3]float64

func (a motionVec) dot(b motionVec) float64 { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }
func (a motionVec) length() float64         { return math.Sqrt(a.dot(a)) }

// motionShear turns reference coordinates, in which the boxes are upright,
// into those of the mesh. Its determinant is 1, so it keeps volumes and
// orientation, and its entries are integers, so it is exact.
type motionShear struct{ xy, xz, yz float64 }

func (s motionShear) apply(p motionVec) motionVec {
	return motionVec{p[0], p[1] + s.xy*p[0], p[2] + s.xz*p[0] + s.yz*p[1]}
}

func (s motionShear) undo(p motionVec) motionVec {
	y := p[1] - s.xy*p[0]
	return motionVec{p[0], y, p[2] - s.xz*p[0] - s.yz*y}
}

// normal is the vector whose dot product with apply(p) is that of n with p.
func (s motionShear) normal(n motionVec) motionVec {
	return motionVec{n.dot(s.undo(motionVec{1, 0, 0})), n.dot(s.undo(motionVec{0, 1, 0})), n.dot(s.undo(motionVec{0, 0, 1}))}
}

// motionSolid is the union of the boxes of a grid for which full is true. Box
// i, j, k lies between lines[0][i] and lines[0][i+1], and so on.
type motionSolid struct {
	name  string
	lines [3][]float64
	full  map[[3]int]bool
	shear motionShear
	// seams gives every face its own four vertices.
	seams bool
}

// motionBlock is a block of boxes without those that hole selects.
func motionBlock(name string, lines [3][]float64, hole func(c [3]int) bool) motionSolid {
	s := motionSolid{name: name, lines: lines, full: map[[3]int]bool{}}
	s.each([3]int{1, 1, 1}, func(c [3]int) {
		if !hole(c) {
			s.full[c] = true
		}
	})
	return s
}

// each visits the grid points c for which c + shape is also in the grid, in a
// fixed order. These are the lower corners of the cells of that shape.
func (s motionSolid) each(shape [3]int, visit func(c [3]int)) {
	for i := range len(s.lines[0]) - shape[0] {
		for j := range len(s.lines[1]) - shape[1] {
			for k := range len(s.lines[2]) - shape[2] {
				visit([3]int{i, j, k})
			}
		}
	}
}

func (s motionSolid) at(c [3]int) motionVec {
	return motionVec{s.lines[0][c[0]], s.lines[1][c[1]], s.lines[2][c[2]]}
}

func motionStep(c [3]int, axis, by int) [3]int {
	c[axis] += by
	return c
}

// mesh has two triangles for each face between a full box and an empty one,
// counter-clockwise seen from the empty one. As every face is a whole face of
// the grid, no corner lies partway along an edge.
func (s motionSolid) mesh() (pos []motionVec, indices []int) {
	number := map[[3]int]int{}
	vertex := func(c [3]int) int {
		n, ok := number[c]
		if !ok || s.seams {
			n = len(pos)
			number[c] = n
			pos = append(pos, s.shear.apply(s.at(c)))
		}
		return n
	}
	s.each([3]int{1, 1, 1}, func(c [3]int) {
		if !s.full[c] {
			return
		}
		for axis := range 3 {
			u, v := (axis+1)%3, (axis+2)%3
			for side := range 2 {
				if s.full[motionStep(c, axis, 2*side-1)] {
					continue
				}
				a := motionStep(c, axis, side)
				corners := [][3]int{a, motionStep(a, u, 1), motionStep(motionStep(a, u, 1), v, 1), motionStep(a, v, 1)}
				if side == 0 {
					slices.Reverse(corners)
				}
				// Use both diagonals.
				turn := (c[0] + c[1] + c[2] + axis) % 2
				var q [4]int
				for i := range q {
					q[i] = vertex(corners[(i+turn)%4])
				}
				indices = append(indices, q[0], q[1], q[2], q[0], q[2], q[3])
			}
		}
	})
	return pos, indices
}

// motionPlane is where normal.dot(p) is offset, in reference coordinates. At
// least one coordinate of normal is 1 or -1.
type motionPlane struct {
	normal    motionVec
	offset    float64
	tolerance float64
}

// motionWant is what the boxes say about a section.
type motionWant struct {
	area      float64
	outlines  int // parts of the section
	holes     int // holes in all of them
	junctions int // crossed grid edges where only two opposite boxes are full
	coplanar  int
	// exact is whether moving the section just below the plane onto it, and
	// rounding it to f32, leaves different points different. If not, outlines,
	// holes and junctions are those before it is moved.
	exact bool
}

// snapped is the offset after vertices within the tolerance count as on the
// plane. Lengths along the normal shrink by that of the normal in the mesh.
func (s motionSolid) snapped(p motionPlane) float64 {
	d := p.offset
	s.each([3]int{}, func(c [3]int) {
		if h := p.normal.dot(s.at(c)); math.Abs(h-p.offset)/s.shear.normal(p.normal).length() <= p.tolerance {
			d = h
		}
	})
	return d
}

// motionDensity is the derivative in d of the volume of the part of a box
// where n.dot(p) < d, from the left. For a unit normal it is the area of the
// section just below d. The volume is the sum over the corners of a positive
// part to a power, with alternating signs.
func motionDensity(low, high, n motionVec, d float64) float64 {
	factor, power := 1.0, -1
	for k := range 3 {
		if n[k] == 0 {
			factor *= high[k] - low[k]
			continue
		}
		factor /= n[k]
		if power++; power > 1 {
			factor /= float64(power)
		}
	}
	sum := 0.0
	for corner := range 8 {
		sign, h := 1.0, d
		skip := false
		for k := range 3 {
			upper := corner>>k&1 == 1
			if n[k] == 0 {
				skip = skip || upper
				continue
			}
			if upper {
				sign = -sign
				h -= n[k] * high[k]
			} else {
				h -= n[k] * low[k]
			}
		}
		if !skip && h > 0 {
			sum += sign * math.Pow(h, float64(power))
		}
	}
	return sum * factor
}

// expect works out a section from the boxes alone. Corners on the plane count
// as above it, so the plane crosses a box, face or edge of the grid if it has
// corners below the plane and others. Each crossed box gives a convex polygon,
// whose sides are in crossed faces and whose corners are on crossed edges. So
// the polygons and what they share give the Euler characteristic, which is the
// number of parts less the number of holes.
func (s motionSolid) expect(p motionPlane) motionWant {
	d := s.snapped(p)
	want := motionWant{exact: true}
	slanted := 0
	for _, x := range p.normal {
		if x != 0 {
			slanted++
		}
	}
	height := func(c [3]int) float64 { return p.normal.dot(s.at(c)) - d }
	s.each([3]int{}, func(c [3]int) {
		if slanted > 1 && math.Abs(height(c)) < 0x1p-13 {
			want.exact = false
		}
	})
	crossed := func(c, shape [3]int) bool {
		below, count := 0, 0
		for i := range shape[0] + 1 {
			for j := range shape[1] + 1 {
				for k := range shape[2] + 1 {
					count++
					if height([3]int{c[0] + i, c[1] + j, c[2] + k}) < 0 {
						below++
					}
				}
			}
		}
		return below != 0 && below != count
	}

	parent := map[[3]int][3]int{}
	var find func(c [3]int) [3]int
	find = func(c [3]int) [3]int {
		if parent[c] != c {
			parent[c] = find(parent[c])
		}
		return parent[c]
	}
	euler := 0
	s.each([3]int{1, 1, 1}, func(c [3]int) {
		if !s.full[c] {
			return
		}
		want.area += motionDensity(s.at(c), s.at([3]int{c[0] + 1, c[1] + 1, c[2] + 1}), p.normal, d)
		if crossed(c, [3]int{1, 1, 1}) {
			parent[c] = c
			euler++
			want.outlines++
		}
	})
	want.area *= s.shear.normal(p.normal).length()
	for axis := range 3 {
		u, v := (axis+1)%3, (axis+2)%3
		face := [3]int{1, 1, 1}
		face[axis] = 0
		s.each(face, func(c [3]int) {
			before := motionStep(c, axis, -1)
			if s.full[c] != s.full[before] && slanted == 1 && p.normal[axis] != 0 && height(c) == 0 {
				want.coplanar += 2
			}
			if !crossed(c, face) || !s.full[c] && !s.full[before] {
				return
			}
			euler--
			if s.full[c] && s.full[before] && find(c) != find(before) {
				parent[find(c)] = find(before)
				want.outlines--
			}
		})
		var edge [3]int
		edge[axis] = 1
		s.each(edge, func(c [3]int) {
			if !crossed(c, edge) {
				return
			}
			a, b := s.full[c], s.full[motionStep(c, u, -1)]
			e, f := s.full[motionStep(motionStep(c, u, -1), v, -1)], s.full[motionStep(c, v, -1)]
			if a || b || e || f {
				euler++
			}
			if a == e && b == f && a != b {
				want.junctions++
			}
		})
	}
	want.holes = want.outlines - euler
	return want
}

// motionPath is a contour.Path with its points in reference coordinates.
type motionPath struct {
	closed bool
	area   float64
	points []motionVec // the start of every segment, and the end of the last
}

type motionResult struct {
	sectionPoints, coplanar                                     int
	count, paths, loops, cancelled, points, junctions, gapCount int
	list                                                        []motionPath
}

// motionRun cuts solids[i] by every plane in planes[i].
func motionRun(t *testing.T, solids []motionSolid, planes [][]motionPlane) [][]motionResult {
	t.Helper()
	out := runEdgesProgram(t, motionDriver, motionInput(solids, planes))
	return motionRead(t, solids, planes, strings.Split(strings.TrimRight(out, "\n"), "\n"))
}

// motionInput is what motionDriver reads.
func motionInput(solids []motionSolid, planes [][]motionPlane) string {
	var input strings.Builder
	number := func(x float64) {
		input.WriteString(strconv.FormatFloat(x, 'f', -1, 64))
		input.WriteByte('\n')
	}
	fmt.Fprintln(&input, len(solids))
	for i, s := range solids {
		pos, indices := s.mesh()
		fmt.Fprintln(&input, len(pos), len(indices), len(planes[i]))
		for _, p := range pos {
			for _, x := range p {
				number(x)
			}
		}
		for _, x := range indices {
			fmt.Fprintln(&input, x)
		}
		for _, p := range planes[i] {
			// This is exact, so that a tolerance of 0 means something.
			var point motionVec
			for k, x := range p.normal {
				if x == 1 || x == -1 {
					point = motionVec{}
					point[k] = p.offset * x
				}
			}
			for _, v := range []motionVec{s.shear.apply(point), s.shear.normal(p.normal)} {
				for _, x := range v {
					number(x)
				}
			}
			number(p.tolerance)
		}
	}
	return input.String()
}

// motionRead parses the lines that motionDriver prints, one for each plane.
func motionRead(t *testing.T, solids []motionSolid, planes [][]motionPlane, lines []string) [][]motionResult {
	t.Helper()
	var out [][]motionResult
	for i, s := range solids {
		var results []motionResult
		for _, p := range planes[i] {
			if len(lines) == 0 {
				t.Fatal("too few results")
			}
			results = append(results, motionParse(t, s, p, contourNumbers(t, lines[0])))
			lines = lines[1:]
		}
		out = append(out, results)
	}
	if len(lines) != 0 {
		t.Fatalf("%d results too many", len(lines))
	}
	return out
}

// motionParse also checks what holds for every section of a closed solid: the
// paths are joined and closed as they say, and as many segments start as end
// at every point.
func motionParse(t *testing.T, s motionSolid, p motionPlane, row []int64) motionResult {
	t.Helper()
	fail := func(what string) {
		t.Helper()
		t.Fatalf("%s %+v: %s: %v", s.name, p, what, row)
	}
	if len(row) < 9 || len(row) != 9+5*int(row[3])+7*int(row[2]) {
		fail("malformed")
	}
	n := func(i int) int { return int(row[i]) }
	r := motionResult{n(0), n(1), n(2), n(3), n(4), n(5), n(6), n(7), n(8), nil}
	if r.gapCount != 0 || r.points != 0 {
		fail("gaps or points")
	}
	normal := s.shear.normal(p.normal)
	length := normal.length()
	segments := row[9+5*r.paths:]
	balance := map[[3]int64]int{}
	next := 0
	for i := range r.paths {
		head := row[9+5*i : 14+5*i]
		if int(head[0]) != next || head[1] < 1 || (head[2] == 1) != (i < r.loops) {
			fail("bad path")
		}
		path := motionPath{closed: head[2] == 1}
		var first, last [3]int64
		for j := range int(head[1]) {
			x := segments[7*next : 7*next+7]
			next++
			start, end := [3]int64(x[:3]), [3]int64(x[3:6])
			balance[start]++
			balance[end]--
			if j == 0 {
				first = start
			} else if start != last {
				fail("path not joined")
			}
			last = end
			var a, b motionVec
			for k := range 3 {
				a[k], b[k] = float64(start[k])/contourUnit, float64(end[k])/contourUnit
			}
			// as docs/section.md says
			path.area += normal.dot(motionVec{a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]}) / (2 * length)
			if j == 0 {
				path.points = append(path.points, s.shear.undo(a))
			}
			path.points = append(path.points, s.shear.undo(b))
			if h := math.Abs(p.normal.dot(s.shear.undo(a))-p.offset) / length; h > p.tolerance+64*0x1p-23 {
				fail(fmt.Sprintf("%v is %g from the plane", a, h))
			}
		}
		if path.closed != (first == last) {
			fail("closed is wrong")
		}
		r.list = append(r.list, path)
	}
	if next != r.count {
		fail("segments without a path")
	}
	for _, b := range balance {
		if b != 0 {
			fail("unbalanced")
		}
	}
	if r.junctions == 0 && r.loops != r.paths {
		fail("open path without a junction")
	}
	return r
}

func (r motionResult) area() float64 {
	sum := 0.0
	for _, p := range r.list {
		sum += p.area
	}
	return sum
}

// winding is how often the paths go round q, counter-clockwise seen from the
// side that normal points to, along the given axis.
func (r motionResult) winding(q, normal motionVec, axis int) int {
	u, v := (axis+1)%3, (axis+2)%3
	sum := 0
	for _, p := range r.list {
		for i, b := range p.points[1:] {
			a := p.points[i]
			if (a[v] <= q[v]) == (b[v] <= q[v]) {
				continue
			}
			if a[u]+(q[v]-a[v])/(b[v]-a[v])*(b[u]-a[u]) > q[u] {
				if b[v] > a[v] {
					sum++
				} else {
					sum--
				}
			}
		}
	}
	if normal[axis] < 0 {
		return -sum
	}
	return sum
}

// checkWinding compares winding numbers at random points of the plane with
// whether a box just below it is there: 1 in the solid, and 0 in holes and
// outside. It returns how many points were inside and how many not.
func (s motionSolid) checkWinding(t *testing.T, rng *rand.Rand, p motionPlane, r motionResult) (inside, outside int) {
	t.Helper()
	const margin = 0.01 // far more than the rounding of any point
	d := s.snapped(p)
	axis, slanted := 0, 0
	for k, x := range p.normal {
		if math.Abs(x) > math.Abs(p.normal[axis]) {
			axis = k
		}
		if x != 0 {
			slanted++
		}
	}
	for range 12 {
		var q motionVec
		q[axis] = d
		for k, lines := range s.lines {
			if k != axis {
				q[k] = lines[0] - 0.5 + rng.Float64()*(lines[len(lines)-1]-lines[0]+1)
				q[axis] -= p.normal[k] * q[k]
			}
		}
		q[axis] /= p.normal[axis]
		var box [3]int
		near := false
		for k, lines := range s.lines {
			box[k] = -1
			for i, x := range lines {
				if slanted == 1 && k == axis {
					// Just below the plane, and the normal may be reversed.
					if x < q[k] || x == q[k] && p.normal[k] < 0 {
						box[k] = i
					}
					continue
				}
				near = near || math.Abs(q[k]-x) < margin
				if x < q[k] {
					box[k] = i
				}
			}
		}
		if near {
			continue
		}
		want := 0
		if s.full[box] {
			want = 1
			inside++
		} else {
			outside++
		}
		if got := r.winding(q, p.normal, axis); got != want {
			t.Fatalf("%s %+v: winding number %d at %v, want %d", s.name, p, got, q, want)
		}
	}
	return inside, outside
}

var (
	motionThree = [3][]float64{{0, 1, 2, 3}, {0, 1, 2, 3}, {0, 1, 2, 3}}
	motionFive  = [3][]float64{{-3, -2, 0, 1, 3, 4}, {-1, 0, 1, 2, 4, 5}, {-2, -1, 1, 2, 3, 5}}
)

func motionSolids() []motionSolid {
	middles := func(c [3]int) int {
		n := 0
		for _, x := range c {
			if x == 1 {
				n++
			}
		}
		return n
	}
	washer := [3][]float64{{-2, -1, 1, 2}, {-3, -1, 0, 2}, {1, 2}}
	return []motionSolid{
		motionBlock("washer", washer, func(c [3]int) bool { return c[0] == 1 && c[1] == 1 }),
		// the twelve edges of a cube, which is a surface of genus 5
		motionBlock("frame", motionThree, func(c [3]int) bool { return middles(c) >= 2 }),
		motionBlock("hollow", motionThree, func(c [3]int) bool { return middles(c) == 3 }),
		// a box in the cavity of another
		motionBlock("nested", motionFive, func(c [3]int) bool {
			inner := true
			for _, x := range c {
				inner = inner && x >= 1 && x <= 3
			}
			return inner && c != [3]int{2, 2, 2}
		}),
		// two tunnels in different directions and a closed cavity
		motionBlock("tunnels", motionFive, func(c [3]int) bool {
			return c[0] == 1 && c[1] == 1 || c[1] == 3 && c[2] == 3 || c == [3]int{3, 1, 1}
		}),
	}
}

// TestSectionContourMotion moves planes in many directions through solids with
// tunnels and cavities. They stop at every grid plane, edge and corner they
// were given, a little to either side, and in between.
func TestSectionContourMotion(t *testing.T) {
	if !native.Available() {
		t.Skip("clang not available")
	}
	rng := rand.New(rand.NewSource(20270104))
	solids := motionSolids()
	for i := range 10 {
		// Many boxes of these touch only along an edge or at a corner.
		solids = append(solids, motionBlock(fmt.Sprintf("random %d", i), motionFive, func([3]int) bool { return rng.Intn(5) < 2 }))
	}
	for _, s := range slices.Clone(solids) {
		s.name += " sheared"
		s.shear = motionShear{xy: 1, xz: 1, yz: 2}
		s.seams = true
		// contourPrint cuts off what is below 2^-40, so points that differ only
		// next to a coordinate of 0 would look equal. Here there is no 0.
		for k, lines := range s.lines {
			s.lines[k] = slices.Clone(lines)
			for i := range lines {
				s.lines[k][i] += 8
			}
		}
		solids = append(solids, s)
	}
	normals := []motionVec{
		{1, 0, 0}, {0, 1, 0}, {0, 0, 1},
		{1, 1, 0}, {0, 1, -1}, {1, 0, 2}, {1, 1, 1}, {1, -2, 1}, {2, 1, -3},
	}
	const tolerance = 0x1p-30
	offsets := []float64{0, 0x1p-12, -0x1p-12, 0x1p-20, -0x1p-20, 0x1p-34, -0x1p-34}
	var planes [][]motionPlane
	for _, s := range solids {
		var list []motionPlane
		for i, n := range normals {
			var stops []float64
			s.each([3]int{}, func(c [3]int) { stops = append(stops, n.dot(s.at(c))) })
			slices.Sort(stops)
			stops = slices.Compact(stops)
			var middles []float64
			for j, x := range stops[1:] {
				middles = append(middles, (stops[j]+x)/2)
			}
			if i >= 3 {
				rng.Shuffle(len(stops), func(i, j int) { stops[i], stops[j] = stops[j], stops[i] })
				stops = stops[:3]
			}
			add := func(d, tolerance float64) {
				list = append(list, motionPlane{n, d, tolerance}, motionPlane{motionVec{-n[0], -n[1], -n[2]}, -d, tolerance})
			}
			for _, d := range middles {
				add(d, tolerance)
			}
			for _, d := range stops {
				for _, by := range offsets {
					add(d+by, tolerance)
					// With a tolerance of 0, rounding may put corners on either side
					// of a slanted plane. That only matters where whole faces lie in
					// it, as the area jumps there.
					if (i < 3) == (s.shear == motionShear{}) {
						add(d+by, 0)
					}
				}
			}
		}
		planes = append(planes, list)
	}

	var exact, merged, withHoles, withJunctions, flat, inside, outside int
	for i, results := range motionRun(t, solids, planes) {
		s := solids[i]
		for j, r := range results {
			p := planes[i][j]
			want := s.expect(p)
			if got := r.area(); math.Abs(got-want.area) > 1e-4 {
				t.Fatalf("%s %+v: area %.9f, want %.9f", s.name, p, got, want.area)
			}
			if r.coplanar != want.coplanar {
				t.Fatalf("%s %+v: %d coplanar, want %d", s.name, p, r.coplanar, want.coplanar)
			}
			in, out := s.checkWinding(t, rng, p, r)
			inside, outside = inside+in, outside+out
			if want.coplanar != 0 {
				flat++
			}
			if !want.exact {
				merged++
				continue
			}
			exact++
			if r.junctions != want.junctions || r.cancelled != 0 {
				t.Fatalf("%s %+v: %d junctions and %d cancelled, want %d and 0", s.name, p, r.junctions, r.cancelled, want.junctions)
			}
			if want.junctions != 0 {
				withJunctions++
				continue
			}
			outlines, holes := 0, 0
			for _, path := range r.list {
				if path.area > 0 {
					outlines++
				} else {
					holes++
				}
			}
			if outlines != want.outlines || holes != want.holes {
				t.Fatalf("%s %+v: %d outlines and %d holes, want %d and %d", s.name, p, outlines, holes, want.outlines, want.holes)
			}
			if holes != 0 {
				withHoles++
			}
		}
	}
	t.Logf("%d exact, %d merged, %d with holes, %d with junctions, %d flat, %d points inside, %d outside", exact, merged, withHoles, withJunctions, flat, inside, outside)
	if exact < 3000 || merged < 1000 || withHoles < 500 || withJunctions < 500 || flat < 500 || inside < 10000 || outside < 10000 {
		t.Fatal("too few cases of some kind")
	}
}

// TestSectionContourAlignments stops at edges and corners where parts of the
// section meet or vanish as it is moved onto the plane. The numbers are worked
// out by hand from the documented rules.
func TestSectionContourAlignments(t *testing.T) {
	if !native.Available() {
		t.Skip("clang not available")
	}
	// a square with a square hole from 1 to 2, from 0 to 1 in y
	tunnel := motionBlock("tunnel", [3][]float64{{0, 1, 2, 3}, {0, 1}, {0, 1, 2, 3}}, func(c [3]int) bool { return c[0] == 1 && c[2] == 1 })
	hollow := motionBlock("hollow", motionThree, func(c [3]int) bool { return c == [3]int{1, 1, 1} })
	// two cavities that share only the corner 2, 2, 2
	four := []float64{0, 1, 2, 3, 4}
	corner := motionBlock("corner", [3][]float64{four, four, four}, func(c [3]int) bool {
		return c == [3]int{1, 1, 1} || c == [3]int{2, 2, 2}
	})
	const tiny = 0x1p-16
	root2, root3 := math.Sqrt(2), math.Sqrt(3)
	across, diagonal, level := motionVec{1, 0, 1}, motionVec{1, 1, 1}, motionVec{0, 0, 1}
	// The section of a cube of side 3 by x + y + z = 6 is a triangle of side
	// 3 * root2. By e before that, it is one of side (3 + e) * root2 without
	// three corners of side e * root2, and the cavity takes another such corner.
	triangle := 9 * root3 / 2
	cases := []struct {
		what                        string
		solid                       motionSolid
		normal                      motionVec
		offset                      float64
		loops, cancelled, junctions int
		area                        float64
	}{
		{"before the first edge", tunnel, across, 0, 0, 0, 0, 0},
		{"just past the first edge", tunnel, across, tiny, 1, 0, 0, tiny * root2},
		{"just before the tunnel", tunnel, across, 2 - tiny, 1, 0, 0, (2 - tiny) * root2},
		{"first edge of the tunnel, which is above", tunnel, across, 2, 1, 0, 0, 2 * root2},
		{"just past it the tunnel parts the section", tunnel, across, 2 + tiny, 2, 0, 0, 2 * root2},
		{"widest part of the tunnel", tunnel, across, 3, 2, 0, 0, 2 * root2},
		{"just before the last edge of the tunnel", tunnel, across, 4 - tiny, 2, 0, 0, 2 * root2},
		{"last edge of the tunnel, whose walls cancel", tunnel, across, 4, 1, 2, 0, 2 * root2},
		{"just past the tunnel", tunnel, across, 4 + tiny, 1, 0, 0, (2 - tiny) * root2},
		{"last edge, a ridge", tunnel, across, 6, 0, 2, 0, 0},
		{"just past the last edge", tunnel, across, 6 + tiny, 0, 0, 0, 0},

		{"flat bottom", hollow, level, 0, 0, 0, 0, 0},
		{"just past the bottom", hollow, level, tiny, 1, 0, 0, 9},
		{"floor of the cavity, which is above", hollow, level, 1, 1, 0, 0, 9},
		{"just past the floor", hollow, level, 1 + tiny, 2, 0, 0, 8},
		{"ceiling of the cavity", hollow, level, 2, 2, 0, 0, 8},
		{"just past the ceiling", hollow, level, 2 + tiny, 1, 0, 0, 9},
		{"flat top", hollow, level, 3, 1, 0, 0, 9},
		{"just past the top", hollow, level, 3 + tiny, 0, 0, 0, 0},

		{"first corner", hollow, diagonal, 0, 0, 0, 0, 0},
		{"first corner of the cavity", hollow, diagonal, 3, 1, 0, 0, triangle},
		{"just before the last corner of the cavity", hollow, diagonal, 6 - 0x1p-10, 2, 0, 0, triangle + root3/2*(6*0x1p-10-3*0x1p-20)},
		{"last corner of the cavity", hollow, diagonal, 6, 1, 0, 0, triangle},
		{"last corner", hollow, diagonal, 9, 0, 0, 0, 0},

		// Each cavity is cut from edge to edge, in a rectangle 1 by root2.
		{"cavities that touch at a corner", corner, motionVec{1, -1, 0}, 0, 3, 0, 1, 14 * root2},
	}
	var solids []motionSolid
	var planes [][]motionPlane
	for _, c := range cases {
		// Repeated vertices must make no difference.
		for _, seams := range []bool{false, true} {
			c.solid.seams = seams
			solids = append(solids, c.solid)
			planes = append(planes, []motionPlane{{c.normal, c.offset, 0x1p-30}})
		}
	}
	for i, results := range motionRun(t, solids, planes) {
		c, r := cases[i/2], results[0]
		if r.loops != c.loops || r.paths != c.loops || r.cancelled != c.cancelled || r.junctions != c.junctions || math.Abs(r.area()-c.area) > 1e-5 {
			t.Errorf("%s, %s: %d paths, %d loops, %d cancelled, %d junctions, area %.9f, want %d loops, %d cancelled, %d junctions, area %.9f",
				c.solid.name, c.what, r.paths, r.loops, r.cancelled, r.junctions, r.area(), c.loops, c.cancelled, c.junctions, c.area)
		}
	}
}

// motionExact is motionDriver with a second line for each plane: the
// coordinates of the segments, as text that reads back as the same numbers.
// contourPrint cuts off what is below 2^-40, so it cannot show that two
// compilers agree on a coordinate smaller than 2^-17.
func motionExact(t *testing.T) string {
	t.Helper()
	const call = "put_result(r, paths.as_view(), results.as_view())\n"
	if strings.Count(motionDriver, call) != 1 {
		t.Fatal("motionDriver does not call put_result once")
	}
	return strings.Replace(motionDriver, call, `{
                    put_result(r, paths.as_view(), results.as_view())
                    put_exact(results.as_view()[0usize:r.count])
                }
`, 1) + `
func put_exact(segments: view[]section.Segment) {
    text := str.String.new()
    for s in segments {
        for c in [s.start.x, s.start.y, s.start.z, s.end.x, s.end.y, s.end.z] {
            text.push_f64(f64(c))
            text.push(32u8)
        }
    }
    print_str(text.as_view())
    println()
}
`
}

// TestSectionContourMotionSelfhost runs a few of the sections through the
// self-hosted compiler. Every bit must be as from the Go one, whose results
// are checked here against the boxes.
func TestSectionContourMotionSelfhost(t *testing.T) {
	front := frontBinary(t)
	// Full boxes touch only along edges and at corners.
	checkers := motionBlock("checkers", motionThree, func(c [3]int) bool { return (c[0]+c[1]+c[2])%2 == 1 })
	all := motionSolids()
	frame, tunnels := all[1], all[4]
	sheared := tunnels
	sheared.name, sheared.seams, sheared.shear = "tunnels sheared", true, motionShear{xy: 1, xz: 1, yz: 2}
	// This one only has the plane next to its first edge, x = z = 0.
	const near = 0x1p-44
	washer := all[0]
	washer.name, washer.lines = "washer near 0", [3][]float64{{0, 1, 2, 3}, {0, 1, 2, 3}, {0, 1}}
	solids := []motionSolid{frame, checkers, tunnels, sheared, washer}
	var planes [][]motionPlane
	for _, s := range solids[:4] {
		var list []motionPlane
		for _, n := range []motionVec{{1, 0, 0}, {1, 0, 2}, {1, -2, 1}} {
			d := n.dot(s.at([3]int{1, 1, 2}))
			for _, by := range []float64{0, 0x1p-12, -0x1p-12, 0x1p-34} {
				list = append(list, motionPlane{n, d + by, 0x1p-30}, motionPlane{motionVec{-n[0], -n[1], -n[2]}, -d - by, 0x1p-30})
			}
		}
		planes = append(planes, list)
	}
	planes = append(planes, []motionPlane{{motionVec{1, 0, 1}, near, 0}})

	program, input := motionExact(t), motionInput(solids, planes)
	want := runEdgesProgram(t, program, input)
	var printed, exact []string
	for i, line := range strings.Split(strings.TrimSuffix(want, "\n"), "\n") {
		if i%2 == 0 {
			printed = append(printed, line)
		} else {
			exact = append(exact, line)
		}
	}
	holes, junctions, flat := 0, 0, 0
	results := motionRead(t, solids, planes, printed)
	for i, s := range solids {
		for j, r := range results[i] {
			p := planes[i][j]
			w := s.expect(p)
			if math.Abs(r.area()-w.area) > 1e-4 || r.coplanar != w.coplanar || w.exact && (r.junctions != w.junctions || r.cancelled != 0) {
				t.Fatalf("%s %+v: area %.9f, %d coplanar, %d junctions, %d cancelled, want %+v", s.name, p, r.area(), r.coplanar, r.junctions, r.cancelled, w)
			}
			holes, junctions, flat = holes+w.holes, junctions+r.junctions, flat+r.coplanar
		}
	}
	if holes == 0 || junctions == 0 || flat == 0 {
		t.Fatalf("%d holes, %d junctions and %d coplanar, want some of each", holes, junctions, flat)
	}

	// Next to the edge the section is a strip between x = near and z = near.
	// contourPrint shows both sides of it as one line.
	strip := results[4][0]
	x := strings.Fields(exact[len(exact)-1])
	if strip.loops != 1 || strip.paths != 1 || len(x) != 6*strip.count {
		t.Fatalf("near 0: %+v, %v", strip, x)
	}
	sides := map[[2]float64]bool{}
	for i := 0; i < len(x); i += 3 {
		a, errA := strconv.ParseFloat(x[i], 64)
		c, errC := strconv.ParseFloat(x[i+2], 64)
		if errA != nil || errC != nil || a < 0 || c < 0 || a+c != near {
			t.Fatalf("near 0: %v is not on the plane", x[i:i+3])
		}
		sides[[2]float64{a, c}] = true
	}
	if !sides[[2]float64{near, 0}] || !sides[[2]float64{0, near}] {
		t.Fatalf("near 0: a side is missing: %v", x)
	}

	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "driver.kern")
	if err := os.WriteFile(path, []byte(program), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, opt := range []string{"debug", "release"} {
		t.Run(opt, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
			defer cancel()
			exe := filepath.Join(t.TempDir(), "driver")
			build := exec.CommandContext(ctx, front, "build", "--human", "--opt="+opt, "-o", exe, path)
			build.Env = append(os.Environ(), "KERN_ROOT="+root)
			if out, err := build.CombinedOutput(); err != nil {
				t.Fatalf("build: %v\n%s", err, out)
			}
			cmd := exec.CommandContext(ctx, exe)
			cmd.Stdin = strings.NewReader(input)
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("run: %v\n%s", err, stderr.String())
			}
			if got := string(out); got != want {
				i := firstDiff(want, got)
				t.Fatalf("mismatch at %d: want %q, got %q", i, around(want, i), around(got, i))
			}
		})
	}
}
