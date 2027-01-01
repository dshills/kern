package tests

import (
	"bytes"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// The meshes of std/revolve and std/sweep go through std/mesh here, and the
// tangent frames that come out are compared with those of the curved surface,
// worked out in Go from the profile and the documented vertex layout.
//
// On a circle every side of these meshes is a flat trapezoid, the same on its
// left as on its right, and u increases along its two parallel chords. So a
// vertex between two sides gets the average of two chords that lean equally,
// which is the tangent of the circle. A vertex on a seam belongs to one side
// only, and std/mesh averages over the triangles that index a vertex: it gets
// that side's chord, laid into the plane of its normal. The two copies of a
// seam vertex therefore agree where the normal is level, and where it has a
// height of y they differ by 2 atan(|y| tan(pi/n)).

type seamCase struct {
	name      string
	sweep     bool
	ring      bool
	caps      bool
	closed    bool // the path of a sweep; a revolution always is
	segments  int  // around the axis or along the path
	crease    float64
	tile      [2]float64
	profile   [][2]float64
	center    *[2]float64  // of a round profile with smooth corners; nil if all are hard
	points    [][3]float64 // the path of a sweep
	scales    []float64    // one for each point, or none
	radius    float64      // of a path that is a circle about the y axis
	twisted   bool
	positions int // distinct ones
}

// stations is how many rings of vertices there are, with both of a seam.
func (c seamCase) stations() int { return c.segments + 1 }

func (c seamCase) edges() int {
	if c.ring {
		return len(c.profile)
	}
	return len(c.profile) - 1
}

// length is that of the path, or around the widest part of a revolution.
func (c seamCase) length() (sum float64) {
	if !c.sweep {
		for _, p := range c.profile {
			sum = math.Max(sum, 2*math.Pi*p[0])
		}
		return sum
	}
	for i := range c.segments {
		sum += sweepVec(c.points[(i+1)%len(c.points)]).plus(c.points[i], -1).size()
	}
	return sum
}

// uEnd is the last u: a whole number if the surface comes back to its start.
func (c seamCase) uEnd() float64 {
	if c.closed {
		return math.Max(1, math.Round(c.length()/c.tile[0]))
	}
	return c.length() / c.tile[0]
}

func seamCases() []seamCase {
	circle := func(n int, size, x, y float64) (r [][2]float64) {
		for i := range n {
			s, c := math.Sincos(2 * math.Pi * float64(i) / float64(n))
			r = append(r, [2]float64{x + size*c, y + size*s})
		}
		return
	}
	backwards := func(p [][2]float64) [][2]float64 {
		r := [][2]float64{p[0]}
		for i := len(p) - 1; i > 0; i-- {
			r = append(r, p[i])
		}
		return r
	}
	path := func(n int, at func(angle float64) [3]float64) (r [][3]float64) {
		for i := range n {
			r = append(r, at(2*math.Pi*float64(i)/float64(n)))
		}
		return
	}
	round := func(r float64) func(float64) [3]float64 {
		return func(a float64) [3]float64 { return [3]float64{r * math.Cos(a), 0, -r * math.Sin(a)} }
	}
	var dome [][2]float64 // a whole sphere, from pole to pole
	for i := range 7 {
		s, c := math.Sincos(math.Pi * (float64(i)/6 - 0.5))
		dome = append(dome, [2]float64{2 * c, 2 * s})
	}
	box := [][2]float64{{-0.5, -0.25}, {0.75, -0.25}, {0.75, 0.5}, {-0.5, 0.5}}
	// 3 and 6 from the start, and not along an axis
	slanted := [][3]float64{{0, 0, 0}, {1, 2, 2}, {2, 4, 4}}
	wavy := path(16, func(a float64) [3]float64 {
		return [3]float64{3 * math.Cos(a), 0.9*math.Sin(2*a+0.5) + 0.4*math.Cos(3*a), -2.5 * math.Sin(a)}
	})
	zero, three := &[2]float64{0, 0}, &[2]float64{3, 0}
	tile := [2]float64{1.5, 0.5}
	return []seamCase{
		{name: "revolved wall", closed: true, segments: 8, tile: tile, profile: [][2]float64{{1, 0}, {1, 2}}, positions: 16},
		{name: "revolved funnel", closed: true, segments: 6, tile: tile, profile: [][2]float64{{2, 2}, {1, 0}}, positions: 12},
		{name: "revolved cone", closed: true, segments: 12, tile: tile, profile: [][2]float64{{1, 0}, {0, 2}}, positions: 13},
		{name: "revolved sphere", closed: true, segments: 12, crease: 1, tile: tile, profile: dome, center: zero, positions: 62},
		{name: "revolved torus", closed: true, ring: true, segments: 10, crease: 1, tile: tile, profile: circle(12, 1, 3, 0), center: three, positions: 120},
		{name: "revolved torus, clockwise", closed: true, ring: true, segments: 10, crease: 1, tile: tile, profile: backwards(circle(12, 1, 3, 0)), center: three, positions: 120},
		// one texture larger than the mesh, which is stretched to fit once
		{name: "revolved washer", closed: true, ring: true, segments: 4, tile: [2]float64{100, 100}, profile: [][2]float64{{1, 0}, {2, 0}, {2, 0.5}, {1, 0.5}}, positions: 16},

		{name: "swept torus", sweep: true, closed: true, ring: true, segments: 10, crease: 1, tile: tile, profile: circle(12, 1, 0, 0), center: zero, points: path(10, round(3)), radius: 3, positions: 120},
		{name: "swept torus, clockwise", sweep: true, closed: true, ring: true, segments: 10, crease: 1, tile: tile, profile: backwards(circle(12, 1, 0, 0)), center: zero, points: path(10, round(3)), radius: 3, positions: 120},
		{name: "swept molding", sweep: true, closed: true, ring: true, segments: 6, tile: [2]float64{100, 100}, profile: box, points: path(6, round(3)), radius: 3, positions: 24},
		{name: "swept banked road", sweep: true, closed: true, segments: 8, tile: tile, profile: [][2]float64{{1, 0.5}, {-1, 0}}, points: path(8, round(3)), radius: 3, positions: 16},
		{name: "swept beam", sweep: true, ring: true, caps: true, segments: 2, tile: tile, profile: box, points: slanted, positions: 12},
		{name: "swept beam, clockwise", sweep: true, ring: true, caps: true, segments: 2, tile: tile, profile: backwards(box), points: slanted, positions: 12},
		{name: "swept pipe", sweep: true, ring: true, segments: 2, crease: 1.1, tile: tile, profile: circle(6, 0.5, 0, 0), center: zero, points: slanted, positions: 18},
		// without a closed form here: judged by their triangles
		{name: "swept twisted loop", sweep: true, closed: true, ring: true, segments: 16, crease: 1.1, tile: tile, profile: circle(6, 0.4, 0, 0), center: zero, points: wavy, twisted: true, positions: 96},
		{name: "swept horn", sweep: true, ring: true, caps: true, segments: 2, tile: tile, profile: box, points: slanted, scales: []float64{1, 0.75, 0.5}, positions: 12},
	}
}

func (c seamCase) numbers() []float64 {
	flag := func(b bool) float64 {
		if b {
			return 1
		}
		return 0
	}
	wall := 0
	if c.sweep {
		wall = 2 * c.edges() * c.stations()
	}
	r := []float64{flag(c.sweep), flag(c.ring), flag(c.caps), flag(c.closed), float64(c.segments), c.crease, c.tile[0], c.tile[1],
		c.uEnd(), float64(wall), float64(len(c.profile)), float64(len(c.points)), float64(len(c.scales))}
	for _, p := range c.profile {
		r = append(r, p[:]...)
	}
	for _, p := range c.points {
		r = append(r, p[:]...)
	}
	return append(r, c.scales...)
}

// seamModes are what happens between making a mesh and its tangents:
// nothing; v is negated; u is folded in the middle, so that the second half
// has the texture of the first in a mirror, and split_mirrored is used; or
// normals are replaced, as the guide does for seams, by weld and
// smooth_normals.
var seamModes = []string{"plain", "flipped", "folded", "welded"}

// seamVertex is what the surface has at one vertex.
type seamVertex struct {
	position, normal sweepVec
	uv               [2]float64
	// the directions of increasing u in the sides before and after it, of
	// which there is one at an end, a seam or a pole
	before, after *sweepVec
	alongV        sweepVec
	side          int // of the middle: -1, 1, or 0 on it
}

type seamEdge struct {
	a, b, normalA, normalB, direction [2]float64
	v0, v1                            float64
}

// walk gives the edges of the profile as the mesh has them, a ring
// counter-clockwise from its first corner.
func (c seamCase) walk() (r []seamEdge) {
	p := c.profile
	twice := 0.0
	for i, a := range p {
		b := p[(i+1)%len(p)]
		twice += a[0]*b[1] - a[1]*b[0]
	}
	if c.ring && twice < 0 {
		p = append([][2]float64{p[0]}, p[1:]...)
		for i, j := 1, len(p)-1; i < j; i, j = i+1, j-1 {
			p[i], p[j] = p[j], p[i]
		}
	}
	length := 0.0
	for k := range c.edges() {
		a, b := p[k], p[(k+1)%len(p)]
		size := math.Hypot(b[0]-a[0], b[1]-a[1])
		d := [2]float64{(b[0] - a[0]) / size, (b[1] - a[1]) / size}
		e := seamEdge{a: a, b: b, direction: d, normalA: [2]float64{d[1], -d[0]}, normalB: [2]float64{d[1], -d[0]}, v0: length, v1: length + size}
		if c.center != nil {
			out := func(q [2]float64) [2]float64 {
				x, y := q[0]-c.center[0], q[1]-c.center[1]
				return [2]float64{x / math.Hypot(x, y), y / math.Hypot(x, y)}
			}
			e.normalA, e.normalB = out(a), out(b)
		}
		length += size
		r = append(r, e)
	}
	end := length / c.tile[1]
	if c.ring {
		end = math.Max(1, math.Round(end))
	}
	for k := range r {
		r[k].v0 *= end / length
		r[k].v1 *= end / length
	}
	return r
}

// surface is the whole mesh, in the order that the modules document, or nil
// without a closed form.
func (c seamCase) surface() (r []seamVertex) {
	if c.twisted || c.scales != nil {
		return nil
	}
	n, edges := c.segments, c.walk()
	half := func(i float64) int {
		switch d := 2*i - float64(n); {
		case d < 0:
			return -1
		case d > 0:
			return 1
		}
		return 0
	}
	if c.sweep && !c.closed {
		t := sweepVec(c.points[n]).unit()
		up := sweepVec{0, 1, 0}
		up = up.plus(t, -up.dot(t)).unit()
		right := t.cross(up)
		across := func(p [2]float64) sweepVec { return sweepVec{}.plus(right, p[0]).plus(up, p[1]) }
		for i := range n + 1 {
			for _, e := range edges {
				for end, p := range [][2]float64{e.a, e.b} {
					v := seamVertex{position: across(p).plus(c.points[i], 1), normal: across([][2]float64{e.normalA, e.normalB}[end]),
						uv: [2]float64{c.uEnd() * float64(i) / float64(n), []float64{e.v0, e.v1}[end]}, alongV: across(e.direction), side: half(float64(i))}
					if i > 0 {
						v.before = &t
					}
					if i < n {
						v.after = &t
					}
					r = append(r, v)
				}
			}
		}
		if c.caps {
			// drawn as seen from outside: u goes right at the start and left at
			// the end, and v up
			for _, s := range []float64{1, -1} {
				u := sweepVec{}.plus(right, s)
				for _, p := range c.profile {
					at := c.points[0]
					if s < 0 {
						at = c.points[n]
					}
					r = append(r, seamVertex{position: across(p).plus(at, 1), normal: sweepVec{}.plus(t, -s), uv: [2]float64{s * p[0] / c.tile[1], p[1] / c.tile[1]}, after: &u, alongV: up, side: -1})
				}
			}
		}
		return r
	}

	// around turns (radius, height) about the y axis from +x towards -z.
	around := func(p [2]float64, i float64) sweepVec {
		s, k := math.Sincos(2 * math.Pi * i / float64(n))
		return sweepVec{p[0] * k, p[1], -p[0] * s}
	}
	chord := func(i float64) *sweepVec {
		s, k := math.Sincos(2 * math.Pi * i / float64(n))
		return &sweepVec{-s, 0, -k}
	}
	vertex := func(p, normal, direction [2]float64, v, i float64) seamVertex {
		p[0] += c.radius
		return seamVertex{position: around(p, i), normal: around(normal, i), uv: [2]float64{c.uEnd() * i / float64(n), v}, alongV: around(direction, i), side: half(i)}
	}
	rim := func(e seamEdge, end, i int) seamVertex {
		v := vertex(e.a, e.normalA, e.direction, e.v0, float64(i))
		if end == 1 {
			v = vertex(e.b, e.normalB, e.direction, e.v1, float64(i))
		}
		if i > 0 {
			v.before = chord(float64(i) - 0.5)
		}
		if i < n {
			v.after = chord(float64(i) + 0.5)
		}
		return v
	}
	if c.sweep {
		for i := range n + 1 {
			for _, e := range edges {
				r = append(r, rim(e, 0, i), rim(e, 1, i))
			}
		}
		return r
	}
	for _, e := range edges {
		startsAtPole, endsAtPole := math.Abs(e.a[0]) < 1e-9, math.Abs(e.b[0]) < 1e-9
		for i := range n + 1 {
			middle := float64(i) + 0.5
			switch {
			case startsAtPole || endsAtPole:
				end, pole := 0, vertex(e.b, e.normalB, e.direction, e.v1, middle)
				if startsAtPole {
					end, pole = 1, vertex(e.a, e.normalA, e.direction, e.v0, middle)
				}
				r = append(r, rim(e, end, i))
				if i < n {
					pole.after = chord(middle)
					r = append(r, pole)
				}
			default:
				r = append(r, rim(e, 0, i), rim(e, 1, i))
			}
		}
	}
	return r
}

type seamMesh struct {
	distinct, mixed int // positions, and mixed vertices before splitting
	twist           float64
	made            int // vertices before splitting
	positions       [][3]float32
	normals         [][3]float32
	uvs             [][2]float32
	tangents        [][4]float32
	bitangents      [][3]float32
	sources         []int
	indices         []int
}

func readSeams(line string) (*seamMesh, error) {
	var x []float64
	for _, s := range strings.Fields(line) {
		v, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return nil, fmt.Errorf("got %.80q", line)
		}
		x = append(x, v)
	}
	if len(x) < 6 {
		return nil, fmt.Errorf("got %.80q", line)
	}
	m := &seamMesh{made: int(x[0]), distinct: int(x[3]), mixed: int(x[4]), twist: x[5]}
	added, ni := int(x[1]), int(x[2])
	nv := m.made + added
	x = x[6:]
	if len(x) != 15*nv+added+ni {
		return nil, fmt.Errorf("%d numbers for %d vertices and %d indices", len(x), nv, ni)
	}
	for ; nv > 0; nv-- {
		var v [15]float32
		for k := range v {
			v[k] = float32(x[k])
		}
		x = x[15:]
		m.positions = append(m.positions, [3]float32(v[:3]))
		m.normals = append(m.normals, [3]float32(v[3:6]))
		m.uvs = append(m.uvs, [2]float32(v[6:8]))
		m.tangents = append(m.tangents, [4]float32(v[8:12]))
		m.bitangents = append(m.bitangents, [3]float32(v[12:]))
	}
	for k, v := range x {
		if k < added {
			if int(v) >= m.made {
				return nil, fmt.Errorf("vertex %d is a copy of %v", m.made+k, v)
			}
			m.sources = append(m.sources, int(v))
			continue
		}
		if int(v) >= len(m.positions) {
			return nil, fmt.Errorf("bad index %v", v)
		}
		m.indices = append(m.indices, int(v))
	}
	return m, nil
}

func seamWide(v [3]float32) sweepVec { return sweepVec{float64(v[0]), float64(v[1]), float64(v[2])} }

func seamAngle(a, b sweepVec) float64 { return math.Atan2(a.cross(b).size(), a.dot(b)) }

// flatten is the unit vector of d in the plane with the unit normal n.
func flatten(d, n sweepVec) sweepVec { return d.plus(n, -d.dot(n)).unit() }

// seamSlack is an angle, or a part of the size: a few roundings to f32.
const seamSlack = 3e-6

// checkFrames needs no closed form. It measures in every triangle how the
// position changes with u and v, and compares its corners' frames.
func (m *seamMesh) checkFrames() error {
	directions := make([][]sweepVec, len(m.positions))
	for t := 0; t < len(m.indices); t += 3 {
		i := m.indices[t : t+3]
		ab := seamWide(m.positions[i[1]]).plus(seamWide(m.positions[i[0]]), -1)
		ac := seamWide(m.positions[i[2]]).plus(seamWide(m.positions[i[0]]), -1)
		uv := func(k, d int) float64 { return float64(m.uvs[i[k]][d]) - float64(m.uvs[i[0]][d]) }
		area := uv(1, 0)*uv(2, 1) - uv(2, 0)*uv(1, 1)
		if area == 0 {
			return fmt.Errorf("triangle %d has no area in the texture", t/3)
		}
		byU := sweepVec{}.plus(ab, uv(2, 1)/area).plus(ac, -uv(1, 1)/area)
		byV := sweepVec{}.plus(ac, uv(1, 0)/area).plus(ab, -uv(2, 0)/area)
		// The steepest way up in v. A sheared triangle leans byV, even by 90
		// degrees, but not this.
		steepest := flatten(byV, byU.unit())
		for _, k := range i {
			if float64(m.tangents[k][3]) != math.Copysign(1, area) {
				return fmt.Errorf("vertex %d has w %v, and triangle %d an area of %v in the texture", k, m.tangents[k][3], t/3, area)
			}
			if seamWide(m.bitangents[k]).dot(steepest) <= 0 {
				return fmt.Errorf("vertex %d has bitangent %v, and v increases along %v in triangle %d", k, m.bitangents[k], steepest, t/3)
			}
			directions[k] = append(directions[k], flatten(byU, seamWide(m.normals[k]).unit()))
		}
	}
	for k, all := range directions {
		n, tangent := seamWide(m.normals[k]), seamWide([3]float32(m.tangents[k][:3]))
		if math.Abs(n.size()-1) > seamSlack || math.Abs(tangent.size()-1) > seamSlack || math.Abs(n.dot(tangent)) > seamSlack {
			return fmt.Errorf("vertex %d has normal %v and tangent %v", k, n, tangent)
		}
		want := sweepVec{}.plus(n.cross(tangent), float64(m.tangents[k][3]))
		if want.plus(seamWide(m.bitangents[k]), -1).size() > seamSlack {
			return fmt.Errorf("vertex %d has bitangent %v, want %v", k, m.bitangents[k], want)
		}
		if len(all) == 0 {
			return fmt.Errorf("vertex %d is not used", k)
		}
		// an average is no further from any direction than they are apart
		spread := 0.0
		for i, a := range all {
			for _, b := range all[:i] {
				spread = math.Max(spread, seamAngle(a, b))
			}
		}
		for _, a := range all {
			if off := seamAngle(a, tangent); off > spread+1e-5 {
				return fmt.Errorf("vertex %d has tangent %v, %v from a triangle whose neighbors differ by %v", k, tangent, off, spread)
			}
		}
	}
	return nil
}

// seams pairs the two copies of each vertex where u starts and ends.
func (c seamCase) seams() (r [][2]int) {
	if !c.closed {
		return nil
	}
	if c.sweep {
		row := 2 * c.edges()
		for k := range row {
			r = append(r, [2]int{k, row*c.segments + k})
		}
		return r
	}
	first, n := 0, c.segments
	for _, e := range c.walk() {
		r = append(r, [2]int{first, first + 2*n})
		if math.Min(math.Abs(e.a[0]), math.Abs(e.b[0])) < 1e-9 {
			first += 2*n + 1
			continue
		}
		r = append(r, [2]int{first + 1, first + 2*n + 1})
		first += 2*n + 2
	}
	return r
}

// checkTwist follows the first corner of a round profile along a closed path.
// Equal copies at the seam do not show that the side before it is sound: the
// frames must turn evenly there too, or the texture is wrung in one side.
func (m *seamMesh) checkTwist(c seamCase) error {
	if math.Abs(m.twist*c.length()) < 0.1 {
		return fmt.Errorf("the path turns by only %v", m.twist*c.length())
	}
	// station gives the direction to the corner, and that of the path. The
	// ring runs from right to up, and right cross up points backwards.
	station := func(i int) (out, forward sweepVec) {
		at := 2 * c.edges() * i
		center := c.points[i%len(c.points)]
		a := seamWide(m.positions[at]).plus(center, -1)
		b := seamWide(m.positions[at+1]).plus(center, -1)
		return a.unit(), b.cross(a).unit()
	}
	for i := range c.segments {
		from, t := station(i)
		to, next := station(i + 1)
		axis := t.cross(next)
		carried := from
		if axis.size() > 0 {
			carried = from.turned(axis.unit(), math.Atan2(axis.size(), t.dot(next)))
		}
		turn := math.Atan2(carried.cross(to).dot(next), carried.dot(to))
		step := sweepVec(c.points[(i+1)%len(c.points)]).plus(c.points[i], -1).size()
		if math.Abs(turn-m.twist*step) > 1e-5 {
			return fmt.Errorf("the profile turns by %v from station %d to the next, want %v", turn, i, m.twist*step)
		}
	}
	return nil
}

func (m *seamMesh) check(c seamCase, mode string) error {
	if err := m.checkFrames(); err != nil {
		return err
	}
	if c.twisted {
		if err := m.checkTwist(c); err != nil {
			return err
		}
	}
	end := c.uEnd()
	for _, s := range c.seams() {
		if m.positions[s[0]] != m.positions[s[1]] || m.normals[s[0]] != m.normals[s[1]] {
			return fmt.Errorf("the seam is open between vertices %d and %d", s[0], s[1])
		}
		a, b := m.uvs[s[0]], m.uvs[s[1]]
		want := float32(end)
		if mode == "folded" {
			want = 0
		}
		if a[0] != 0 || b[0] != want || a[1] != b[1] {
			return fmt.Errorf("the seam has texture coordinates %v and %v, want u 0 and %v", a, b, want)
		}
	}

	wantMixed := 0
	if mode == "folded" {
		// one ring of vertices: two for each edge, but one where it ends on the axis
		wantMixed = 2 * c.edges()
		if !c.sweep {
			wantMixed = len(c.seams())
		}
	}
	if m.mixed != wantMixed || len(m.sources) != wantMixed {
		return fmt.Errorf("%d vertices are mixed and %d were added, want %d", m.mixed, len(m.sources), wantMixed)
	}
	if mode == "welded" {
		if m.distinct != c.positions {
			return fmt.Errorf("%d distinct positions, want %d", m.distinct, c.positions)
		}
		normals := map[[3]float32][3]float32{}
		for k, p := range m.positions {
			if n, ok := normals[p]; ok && n != m.normals[k] {
				return fmt.Errorf("the normals at %v are %v and %v", p, n, m.normals[k])
			}
			normals[p] = m.normals[k]
		}
	}

	surface := c.surface()
	if surface == nil {
		return nil
	}
	if len(surface) != m.made {
		return fmt.Errorf("%d vertices, want %d", m.made, len(surface))
	}
	copied := map[int]bool{}
	for k := range m.positions {
		from := k
		if k >= m.made {
			from = m.sources[k-m.made]
			if surface[from].side != 0 || copied[from] {
				return fmt.Errorf("vertex %d is a copy of %d", k, from)
			}
			copied[from] = true
		}
		if err := m.checkVertex(k, surface[from], c, mode); err != nil {
			return fmt.Errorf("vertex %d: %v", k, err)
		}
	}
	return nil
}

// checkVertex compares vertex k with the surface.
func (m *seamMesh) checkVertex(k int, want seamVertex, c seamCase, mode string) error {
	if got := seamWide(m.positions[k]); got.plus(want.position, -1).size() > 8*seamSlack {
		return fmt.Errorf("it is at %v, want %v", got, want.position)
	}
	n := seamWide(m.normals[k]).unit()
	if mode != "welded" {
		if n.plus(want.normal, -1).size() > seamSlack {
			return fmt.Errorf("it has normal %v, want %v", n, want.normal)
		}
	} else if n.dot(want.normal) <= 0 {
		return fmt.Errorf("it has normal %v, and the surface %v", n, want.normal)
	} else if p := want.position; c.closed && math.Abs(n[0]*p[2]-n[2]*p[0]) > 8*seamSlack {
		// Both sides of a seam count, so the normal leans to neither.
		return fmt.Errorf("at %v it has a normal that leans to one side: %v", p, n)
	}

	uv, w, sides := want.uv, 1.0, []*sweepVec{want.before, want.after}
	switch {
	case mode == "flipped":
		uv[1], w = -uv[1], -1
	case mode != "folded" || want.side < 0:
	default:
		uv[0] = c.uEnd() - uv[0]
		if want.side > 0 || k >= m.made {
			w = -1
		}
		// on the line itself each copy has one side
		if want.side == 0 && w > 0 {
			sides[1] = nil
		} else if want.side == 0 {
			sides[0] = nil
		}
	}
	for d, got := range m.uvs[k] {
		if math.Abs(float64(got)-uv[d]) > seamSlack*math.Max(1, math.Abs(uv[d])) {
			return fmt.Errorf("it has texture coordinates %v, want %v", m.uvs[k], uv)
		}
	}

	var sum sweepVec
	for _, d := range sides {
		if d != nil {
			sum = sum.plus(flatten(*d, n), 1)
		}
	}
	alongV := want.alongV
	if mode == "flipped" {
		alongV = sweepVec{}.plus(alongV, -1)
	} else if w < 0 {
		sum = sweepVec{}.plus(sum, -1) // u decreases where it increased
	}
	t := m.tangents[k]
	if got := seamWide([3]float32(t[:3])); got.plus(sum.unit(), -1).size() > 2*seamSlack || float64(t[3]) != w {
		return fmt.Errorf("with normal %v it has tangent %v, want %v and %v", n, t, sum.unit(), w)
	}
	if b := seamWide(m.bitangents[k]); b.dot(alongV) <= 0 {
		return fmt.Errorf("it has bitangent %v, and v increases along %v", b, alongV)
	}
	return nil
}

const seamVertices, seamIndices, seamNumbers = 512, 1024, 128

// seamDriver writes the meshes as text, one line for each case and mode.
func seamDriver(cases []seamCase) string {
	var text strings.Builder
	for _, c := range cases {
		if len(c.numbers()) > seamNumbers {
			panic("seam case is too long")
		}
		for _, x := range c.numbers() {
			text.WriteString(strconv.FormatFloat(x, 'g', -1, 64) + " ")
		}
		text.WriteString(`\n`)
	}
	return fmt.Sprintf(`module driver
import "std/geometry"
import "std/linalg"
import "std/mesh"
import "std/revolve"
import "std/scene"
import "std/str"
import "std/sweep"

struct Room {
    numbers: [%[1]d]f64
    profile: [32]linalg.Vec2
    points: [32]geometry.Vec3
    scales: [32]f64
    frames: [32]sweep.Frame
    scratch: [256]u32
    vertices: [%[2]d]scene.Vertex
    uvs: [%[2]d]scene.Vec2
    indices: [%[3]d]u32
    groups: [%[2]d]u32
    keys: [%[2]d]mesh.Key
    sources: [%[2]d]u32
    tangents: [%[2]d]scene.Tangent
    work: [%[4]d]mesh.Sum
}

struct Made { vertices: usize; indices: usize; twist: f64 }

func make(room: edit[Room]) -> Made {
    ring := room.numbers[1usize] != 0.0f64
    caps := room.numbers[2usize] != 0.0f64
    closed := room.numbers[3usize] != 0.0f64
    crease := room.numbers[5usize]
    tile := linalg.vec2(room.numbers[6usize], room.numbers[7usize])
    m := usize(room.numbers[10usize])
    n := usize(room.numbers[11usize])
    scaled := usize(room.numbers[12usize])
    for j in 0usize..m { room.profile[j] = linalg.vec2(room.numbers[13usize + 2usize * j], room.numbers[14usize + 2usize * j]) }
    if room.numbers[0usize] == 0.0f64 {
        surface := revolve.Surface { segments: usize(room.numbers[4usize]), ring: ring, crease: crease, tile: tile }
        match revolve.revolve_into(room.profile[0usize:m], surface, room.vertices, room.uvs, room.indices) {
            Ok(made) => return Made { vertices: made.vertices, indices: made.indices, twist: 0.0f64 }
            Err(e) => trap()
        }
    }
    var at: usize = 13usize + 2usize * m
    for i in 0usize..n {
        room.points[i] = geometry.vec3(room.numbers[at], room.numbers[at + 1usize], room.numbers[at + 2usize])
        at = at + 3usize
    }
    for i in 0usize..scaled { room.scales[i] = room.numbers[at + i] }
    surface := sweep.Surface { ring: ring, caps: caps, crease: crease, tile: tile }
    match sweep.frames_from_points_into(room.points[0usize:n], closed, None, room.frames) {
        Ok(path) => {
            if scaled > 0usize {
                match sweep.sweep_scaled_into(room.frames[0usize:n], path, room.scales[0usize:scaled], room.profile[0usize:m], surface, room.scratch, room.vertices, room.uvs, room.indices) {
                    Ok(made) => return Made { vertices: made.vertices, indices: made.indices, twist: path.twist }
                    Err(e) => trap()
                }
            }
            match sweep.sweep_into(room.frames[0usize:n], path, room.profile[0usize:m], surface, room.scratch, room.vertices, room.uvs, room.indices) {
                Ok(made) => return Made { vertices: made.vertices, indices: made.indices, twist: path.twist }
                Err(e) => trap()
            }
        }
        Err(e) => trap()
    }
}

func number(s: edit[str.String], x: usize) { s.push_u64(u64(x)); s.push_str(" ") }

func put(s: edit[str.String], x: f32) { s.push_f64(f64(x)); s.push_str(" ") }

func plain(r: mesh.Report) { expect(r.skipped == 0usize && r.fallbacks == 0usize && r.mixed == 0usize) }

func show(room: edit[Room], mode: usize) -> Result[(), mesh.Error] {
    made := make(room)
    n := made.vertices
    var count: usize = n
    var distinct: usize = 0usize
    var mixed: usize = 0usize
    if mode == 1usize {
        for i in 0usize..n { room.uvs[i].y = 0.0f32 - room.uvs[i].y }
    }
    if mode == 2usize {
        end := f32(room.numbers[8usize])
        // caps have a texture of their own
        var wall: usize = usize(room.numbers[9usize])
        if wall == 0usize { wall = n }
        for i in 0usize..wall { if room.uvs[i].x > end - room.uvs[i].x { room.uvs[i].x = end - room.uvs[i].x } }
        before := mesh.tangents(room.vertices[0usize:n], room.uvs[0usize:n], room.indices[0usize:made.indices], room.tangents[0usize:n], room.work)?
        expect(before.skipped == 0usize && before.fallbacks == 0usize)
        mixed = before.mixed
        added := mesh.split_mirrored(room.vertices[0usize:n], room.uvs[0usize:n], room.indices[0usize:made.indices], room.sources, room.groups)?
        for k in 0usize..added {
            room.vertices[n + k] = room.vertices[usize(room.sources[k])]
            room.uvs[n + k] = room.uvs[usize(room.sources[k])]
        }
        count = n + added
    }
    if mode == 3usize {
        distinct = mesh.weld(room.vertices[0usize:n], room.groups[0usize:n], room.keys)?
        plain(mesh.smooth_normals(room.vertices[0usize:n], room.indices[0usize:made.indices], room.groups[0usize:n], room.work)?)
    }
    plain(mesh.tangents(room.vertices[0usize:count], room.uvs[0usize:count], room.indices[0usize:made.indices], room.tangents[0usize:count], room.work)?)

    s := str.String.new()
    for x in [n, count - n, made.indices, distinct, mixed] { number(s, x) }
    s.push_f64(made.twist)
    s.push_str(" ")
    for i in 0usize..count {
        v := room.vertices[i]
        t := room.tangents[i]
        b := mesh.bitangent(v.normal, t)
        for x in [v.position.x, v.position.y, v.position.z, v.normal.x, v.normal.y, v.normal.z, room.uvs[i].x, room.uvs[i].y, t.x, t.y, t.z, t.w, b.x, b.y, b.z] { put(s, x) }
    }
    for k in 0usize..count - n { number(s, usize(room.sources[k])) }
    for i in 0usize..made.indices { number(s, usize(room.indices[i])) }
    print_str(s.as_view())
    println()
    return Ok(())
}

func run(text: view[]u8) {
    var room: Room = zero()
    var n: usize = 0usize
    var start: usize = 0usize
    for i in 0usize..len(text) {
        if text[i] == 32u8 {
            match str.parse_f64(text[start:i]) {
                Some(v) => room.numbers[n] = v
                None => trap()
            }
            n = n + 1usize
            start = i + 1usize
        } else if text[i] == 10u8 {
            for mode in 0usize..%[5]dusize {
                match show(room, mode) {
                    Ok(done) => { }
                    Err(e) => trap()
                }
            }
            n = 0usize
            start = i + 1usize
        }
    }
}

func main() -> i32 {
    run("%[6]s")
    return 0i32
}
`, seamNumbers, seamVertices, seamIndices, 2*seamVertices, len(seamModes), text.String())
}

// seamOutput is what the Go interpreter prints for all cases.
var seamOutput struct {
	once sync.Once
	text []byte
}

func seamText(t *testing.T) []byte {
	t.Helper()
	seamOutput.once.Do(func() { seamOutput.text = interpretProgram(t, "driver.kern", seamDriver(seamCases())) })
	return seamOutput.text
}

// TestGeometrySeams needs no toolchain: it runs the Go interpreter.
func TestGeometrySeams(t *testing.T) {
	cases := seamCases()
	lines := strings.Split(strings.TrimSuffix(string(seamText(t)), "\n"), "\n")
	if len(lines) != len(cases)*len(seamModes) {
		t.Fatalf("got %d lines, want %d", len(lines), len(cases)*len(seamModes))
	}
	for i, line := range lines {
		c, mode := cases[i/len(seamModes)], seamModes[i%len(seamModes)]
		t.Run(c.name+"/"+mode, func(t *testing.T) {
			m, err := readSeams(line)
			if err == nil {
				err = m.check(c, mode)
			}
			if err != nil {
				t.Error(err)
			}
		})
	}
}

// TestGeometrySeamsSelfhost requires the same meshes, to the last bit, from
// the self-hosted compiler: KERN_FRONT, or one built from this checkout.
func TestGeometrySeamsSelfhost(t *testing.T) {
	bin := frontBinary(t)
	want := seamText(t)
	driver := filepath.Join(t.TempDir(), "driver.kern")
	if err := os.WriteFile(driver, []byte(seamDriver(seamCases())), 0600); err != nil {
		t.Fatal(err)
	}
	for _, m := range configSelfhostModes {
		t.Run(m.name, func(t *testing.T) {
			if got := runConfigSelfhost(t, bin, m.args, driver); !bytes.Equal(got, want) {
				i := firstDiff(string(want), string(got))
				t.Fatalf("mismatch at %d: want %q, got %q", i, around(string(want), i), around(string(got), i))
			}
		})
	}
}
