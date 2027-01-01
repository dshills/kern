package tests

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// Every mesh is checked by code that shares nothing with std/sweep: frames
// are carried here by turning about an axis by an angle, and the surface is
// judged from its triangles.

type sweepVec [3]float64

func (a sweepVec) plus(b sweepVec, k float64) sweepVec {
	return sweepVec{a[0] + k*b[0], a[1] + k*b[1], a[2] + k*b[2]}
}
func (a sweepVec) dot(b sweepVec) float64 { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }
func (a sweepVec) cross(b sweepVec) sweepVec {
	return sweepVec{a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]}
}
func (a sweepVec) size() float64  { return math.Sqrt(a.dot(a)) }
func (a sweepVec) unit() sweepVec { return sweepVec{}.plus(a, 1/a.size()) }

// turned is a after turning about the unit vector axis.
func (a sweepVec) turned(axis sweepVec, angle float64) sweepVec {
	s, c := math.Sincos(angle)
	return sweepVec{}.plus(a, c).plus(axis.cross(a), s).plus(axis, axis.dot(a)*(1-c))
}

type sweepCase struct {
	name     string
	points   []sweepVec
	tangents []sweepVec // empty for none
	closed   bool
	up       *sweepVec
	profile  [][2]float64
	ring     bool
	caps     bool
	crease   float64
	tile     [2]float64
	scales   []float64 // one for each station, or empty for sweep_into

	want   string  // an error, or empty
	volume float64 // 0 if it is not known
	off    float64 // how far a volume may be off, as a part of it
	slack  float64 // how far shading the corners may turn a normal from its triangles, as a sine
}

const sweepStations, sweepCorners = 90, 12

// numbers is a case as the programs below read it.
func (c sweepCase) numbers() []float64 {
	flag := func(b bool) float64 {
		if b {
			return 1
		}
		return 0
	}
	var up sweepVec
	if c.up != nil {
		up = *c.up
	}
	r := []float64{flag(c.closed), flag(c.up != nil), up[0], up[1], up[2], flag(c.ring), flag(c.caps), c.crease, c.tile[0], c.tile[1], float64(len(c.points)), float64(len(c.profile))}
	for i, p := range c.points {
		r = append(r, p[:]...)
		if c.tangents == nil {
			r = append(r, 0, 0, 0, 0)
		} else {
			r = append(append(r, 1), c.tangents[i][:]...)
		}
	}
	for _, p := range c.profile {
		r = append(r, p[0], p[1])
	}
	return append(r, c.scales...)
}

func sweepRing(n int, size float64) [][2]float64 {
	r := make([][2]float64, n)
	for i := range r {
		s, c := math.Sincos(2 * math.Pi * float64(i) / float64(n))
		r[i] = [2]float64{size * c, size * s}
	}
	return r
}

func sweepArea(r [][2]float64) float64 {
	var a float64
	for i, p := range r {
		q := r[(i+1)%len(r)]
		a += (p[0]*q[1] - p[1]*q[0]) / 2
	}
	return math.Abs(a)
}

func sweepCases() []sweepCase {
	// curve samples a path and its derivative, found numerically.
	curve := func(n int, closed bool, at func(t float64) sweepVec) (points, tangents []sweepVec) {
		for i := range n {
			t := float64(i) / float64(n-1)
			if closed {
				t = float64(i) / float64(n)
			}
			points = append(points, at(t))
			tangents = append(tangents, at(t+1e-5).plus(at(t-1e-5), -1).unit())
		}
		return
	}
	circle := func(size float64) func(t float64) sweepVec {
		return func(t float64) sweepVec {
			s, c := math.Sincos(2 * math.Pi * t)
			return sweepVec{size * c, 0.5, size * s}
		}
	}
	// a coaster: it leaves its plane, and comes back turned
	coaster := func(t float64) sweepVec {
		s, c := math.Sincos(2 * math.Pi * t)
		s2, c2 := math.Sincos(4*math.Pi*t + 0.7)
		return sweepVec{8*c + 1.5*c2, 2.5*s2 + 1.1*c, 8 * s}
	}
	knot := func(t float64) sweepVec {
		s2, c2 := math.Sincos(4 * math.Pi * t)
		s3, c3 := math.Sincos(6 * math.Pi * t)
		return sweepVec{(4 + 1.5*c3) * c2, 1.5 * s3, (4 + 1.5*c3) * s2}
	}
	helix := func(t float64) sweepVec {
		s, c := math.Sincos(5 * math.Pi * t)
		return sweepVec{3 * c, 4 * t, 3 * s}
	}

	rect := [][2]float64{{-0.3, -0.1}, {0.3, -0.1}, {0.3, 0.1}, {-0.3, 0.1}}
	// a rail: concave, and clockwise
	rail := [][2]float64{{-0.35, 0}, {-0.35, 0.1}, {-0.06, 0.15}, {-0.06, 0.5}, {-0.18, 0.6}, {0.18, 0.6}, {0.06, 0.5}, {0.06, 0.15}, {0.35, 0.1}, {0.35, 0}}
	gutter := [][2]float64{{-0.3, 0.3}, {-0.25, 0}, {0, -0.1}, {0.25, 0}, {0.3, 0.3}}
	straight := []sweepVec{{1, 2, 3}, {2, 4, 5}}
	corner := []sweepVec{{0, 0, 0}, {4, 0, 0}, {4, 0, 4}, {4, 5, 4}}
	square := []sweepVec{{0, 0, 0}, {4, 0, 0}, {4, 0, 4}, {0, 0, 4}}

	var cases []sweepCase
	add := func(c sweepCase) {
		if c.tile == [2]float64{} {
			c.tile = [2]float64{1, 1}
		}
		if c.slack == 0 {
			c.slack = 0.02 // for the twist
		}
		if len(c.points) > sweepStations || len(c.profile) > sweepCorners {
			panic("sweep case is too long")
		}
		cases = append(cases, c)
	}
	east := sweepVec{1, 0, 0.25}
	for _, p := range []struct {
		name    string
		profile [][2]float64
	}{{"rect", rect}, {"rail", rail}} {
		area := sweepArea(p.profile)
		add(sweepCase{name: "straight " + p.name, points: straight, profile: p.profile, ring: true, caps: true, volume: 3 * area, off: 1e-5})
		add(sweepCase{name: "straight with up " + p.name, points: straight, up: &east, profile: p.profile, ring: true, caps: true, volume: 3 * area, off: 1e-5, tile: [2]float64{0.7, 0.3}})
		add(sweepCase{name: "corners " + p.name, points: corner, profile: p.profile, ring: true, caps: true})
		add(sweepCase{name: "square " + p.name, points: square, closed: true, profile: p.profile, ring: true, caps: true})
		points, tangents := curve(50, true, coaster)
		add(sweepCase{name: "coaster " + p.name, points: points, tangents: tangents, closed: true, profile: p.profile, ring: true, tile: [2]float64{2.3, 10}})
		add(sweepCase{name: "coaster without tangents " + p.name, points: points, closed: true, profile: p.profile, ring: true})
		add(sweepCase{name: "coaster open " + p.name, points: points, tangents: tangents, profile: p.profile, ring: true, caps: true})
	}
	round := sweepRing(12, 0.4)
	area := sweepArea(round)
	points, tangents := curve(60, false, helix)
	arc := math.Hypot(15*math.Pi, 4)
	add(sweepCase{name: "helix pipe", points: points, tangents: tangents, profile: round, ring: true, caps: true, crease: 1, volume: area * arc, off: 0.015, slack: 0.27})
	add(sweepCase{name: "helix gutter", points: points, tangents: tangents, profile: gutter})
	add(sweepCase{name: "helix gutter shaded", points: points, tangents: tangents, profile: gutter, crease: math.Pi, slack: 0.8})
	points, tangents = curve(90, true, knot)
	add(sweepCase{name: "knot", points: points, tangents: tangents, closed: true, profile: round, ring: true, crease: 1, tile: [2]float64{0.5, 0.5}, slack: 0.27})
	// thick flat bar, whose sides lean most where the frames turn
	add(sweepCase{name: "knot bar", points: points, tangents: tangents, closed: true, profile: [][2]float64{{-0.9, -0.05}, {0.9, -0.05}, {0.9, 0.05}, {-0.9, 0.05}}, ring: true})
	// around a circle the pipe may be as thick as the radius, but not more
	// The mesh is a polygon of 40 sides, which has this volume exactly.
	for _, size := range []float64{0.1, 1, 2.9, 2.999} {
		ring := sweepRing(12, size)
		points, tangents := curve(40, true, circle(3))
		add(sweepCase{name: fmt.Sprintf("torus %v", size), points: points, tangents: tangents, closed: true, profile: ring, ring: true, crease: 1, volume: sweepArea(ring) * 3 * 40 * math.Sin(math.Pi/20), off: 1e-5, slack: 0.27})
	}
	for _, size := range []float64{3.001, 4} {
		points, tangents := curve(40, true, circle(3))
		add(sweepCase{name: fmt.Sprintf("folded torus %v", size), points: points, tangents: tangents, closed: true, profile: sweepRing(12, size), ring: true, want: "folded"})
	}
	// straight up, where the world's up is no help, and too coarse a circle
	add(sweepCase{name: "upwards", points: []sweepVec{{0, 0, 0}, {0, 1, 0}, {0, 3, 0}}, profile: rect, ring: true, caps: true, volume: 3 * 0.12, off: 1e-5})
	points, tangents = curve(3, false, func(t float64) sweepVec { return circle(3)(t) })
	add(sweepCase{name: "coarse circle", points: points[:2], tangents: tangents[:2], profile: rect, ring: true, want: "reversal"})
	return cases
}

type sweepMesh struct {
	frames       [][13]float64
	length       float64
	twist        float64
	vertices     [][6]float32
	uvs          [][2]float32
	indices      []int
	rings, edges int
}

// readSweep reads one line of the driver's output.
func readSweep(c sweepCase, line string) (*sweepMesh, error) {
	f := strings.Fields(line)
	if len(f) < 5 || f[0] != "ok" {
		return nil, fmt.Errorf("got %.80q", line)
	}
	var x []float64
	for _, s := range f[1:] {
		v, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return nil, err
		}
		x = append(x, v)
	}
	mesh := &sweepMesh{length: x[2], twist: x[3], rings: len(c.points), edges: len(c.profile)}
	if c.closed {
		mesh.rings++
	}
	if !c.ring {
		mesh.edges--
	}
	spans := mesh.rings - 1
	nv, ni := 2*mesh.edges*mesh.rings, 6*mesh.edges*spans
	if c.caps && !c.closed {
		nv += 2 * len(c.profile)
		ni += 6 * (len(c.profile) - 2)
	}
	if int(x[0]) != nv || int(x[1]) != ni || len(x) != 4+13*len(c.points)+8*nv+ni {
		return nil, fmt.Errorf("%v vertices and %v indices in %d numbers, want %d and %d", x[0], x[1], len(x), nv, ni)
	}
	x = x[4:]
	for range c.points {
		mesh.frames = append(mesh.frames, [13]float64(x[:13]))
		x = x[13:]
	}
	for range nv {
		var v [8]float32
		for k := range v {
			v[k] = float32(x[k])
		}
		mesh.vertices = append(mesh.vertices, [6]float32(v[:6]))
		mesh.uvs = append(mesh.uvs, [2]float32(v[6:]))
		x = x[8:]
	}
	for _, v := range x {
		if v < 0 || int(v) >= nv {
			return nil, fmt.Errorf("bad index %v", v)
		}
		mesh.indices = append(mesh.indices, int(v))
	}
	return mesh, nil
}

// checkFrames compares the frames with ones found by another formula.
func (mesh *sweepMesh) checkFrames(c sweepCase) error {
	n := len(c.points)
	step := func(i int) sweepVec { return c.points[(i+1)%n].plus(c.points[i], -1) }
	tangent := func(i int) sweepVec {
		switch {
		case c.tangents != nil:
			return c.tangents[i]
		case !c.closed && i == 0:
			return step(0).unit()
		case !c.closed && i == n-1:
			return step(n - 2).unit()
		}
		return step((i+n-1)%n).unit().plus(step(i).unit(), 1).unit()
	}
	carried := func(up, from, to sweepVec) sweepVec {
		axis := from.cross(to)
		if axis.size() < 1e-14 {
			return up
		}
		return up.turned(axis.unit(), math.Atan2(axis.size(), from.dot(to)))
	}
	up := sweepVec{0, 1, 0}
	if math.Abs(tangent(0)[1]) > 0.9 {
		up = sweepVec{0, 0, 1}
	}
	if c.up != nil {
		up = *c.up
	}
	ups := []sweepVec{up.plus(tangent(0), -up.dot(tangent(0))).unit()}
	at := []float64{0}
	for i := 1; i < n; i++ {
		ups = append(ups, carried(ups[i-1], tangent(i-1), tangent(i)))
		at = append(at, at[i-1]+step(i-1).size())
	}
	length, twist := at[n-1], 0.0
	if c.closed {
		length += step(n - 1).size()
		// turning by -angle brings the last one back to the first
		back := carried(ups[n-1], tangent(n-1), tangent(0))
		angle := math.Atan2(ups[0].cross(back).dot(tangent(0)), ups[0].dot(back))
		twist = -angle / length
	}
	if math.Abs(mesh.length-length) > 1e-9 || math.Abs(mesh.twist-twist) > 1e-9 {
		return fmt.Errorf("length %v and twist %v, want %v and %v", mesh.length, mesh.twist, length, twist)
	}
	for i, f := range mesh.frames {
		t := tangent(i)
		u := ups[i].turned(t, twist*at[i])
		want := slices.Concat(c.points[i][:], t[:], sweepSlice(t.cross(u)), u[:], []float64{at[i]})
		for k, x := range want {
			if math.Abs(f[k]-x) > 1e-9 {
				return fmt.Errorf("frame %d is %v, want %v", i, f, want)
			}
		}
	}
	return nil
}

func sweepSlice(v sweepVec) []float64 { return v[:] }

// check tests the documented layout, and then the mesh alone.
func (mesh *sweepMesh) check(c sweepCase) error {
	if err := mesh.checkFrames(c); err != nil {
		return err
	}
	n, m, row := len(c.points), len(c.profile), 2*mesh.edges
	wall := row * mesh.rings
	profile := slices.Clone(c.profile)
	var twice float64
	for i, p := range profile {
		q := profile[(i+1)%m]
		twice += p[0]*q[1] - p[1]*q[0]
	}
	if c.ring && twice < 0 {
		slices.Reverse(profile[1:])
	}
	place := func(i int, p [2]float64) (r [3]float32) {
		f, scale := mesh.frames[i%n], 1.0
		if c.scales != nil {
			scale = c.scales[i%n]
		}
		for k := range r {
			r[k] = float32(f[k] + f[6+k]*p[0]*scale + f[9+k]*p[1]*scale)
		}
		return
	}
	near := func(v int, want [3]float32) error {
		got := [3]float32(mesh.vertices[v][:3])
		for k := range got {
			if math.Abs(float64(got[k]-want[k])) > 2e-6 {
				return fmt.Errorf("vertex %d is at %v, want %v", v, got, want)
			}
		}
		return nil
	}
	around := 0.0
	starts := []float64{0}
	for k := range mesh.edges {
		p, q := profile[k], profile[(k+1)%m]
		around += math.Hypot(q[0]-p[0], q[1]-p[1])
		starts = append(starts, around)
	}
	times := func(length, tile float64, closed bool) float64 {
		if closed {
			return math.Max(1, math.Round(length/tile))
		}
		return length / tile
	}
	us, vs := times(mesh.length, c.tile[0], c.closed), times(around, c.tile[1], c.ring)
	for i := range mesh.rings {
		at := mesh.length
		if i < n {
			at = mesh.frames[i][12]
		}
		for k := range mesh.edges {
			for side := range 2 {
				v := row*i + 2*k + side
				if err := near(v, place(i, profile[(k+side)%m])); err != nil {
					return err
				}
				uv := mesh.uvs[v]
				if math.Abs(float64(uv[0])-us*at/mesh.length) > 1e-5*us || math.Abs(float64(uv[1])-vs*starts[k+side]/around) > 1e-5*vs {
					return fmt.Errorf("vertex %d has texture coordinates %v", v, uv)
				}
			}
			// a corner has one normal if it is smooth, and two if it is hard
			if k > 0 || c.ring {
				o, p, q := profile[(k+m-1)%m], profile[k], profile[(k+1)%m]
				a, b := [2]float64{p[0] - o[0], p[1] - o[1]}, [2]float64{q[0] - p[0], q[1] - p[1]}
				smooth := math.Abs(math.Atan2(a[0]*b[1]-a[1]*b[0], a[0]*b[0]+a[1]*b[1])) <= c.crease
				if same := mesh.vertices[row*i+2*k] == mesh.vertices[row*i+2*((k+mesh.edges-1)%mesh.edges)+1]; same != smooth {
					return fmt.Errorf("corner %d of ring %d is smooth: %v, want %v", k, i, same, smooth)
				}
			}
			// u and v go on around the corner, without a gap
			if k > 0 && mesh.uvs[row*i+2*k] != mesh.uvs[row*i+2*k-1] {
				return fmt.Errorf("the texture is torn at edge %d of ring %d", k, i)
			}
		}
		// where the surface closes, a texture comes back to its start
		if c.ring && (mesh.uvs[row*i][1] != 0 || mesh.uvs[row*i+row-1][1] != float32(vs)) {
			return fmt.Errorf("ring %d has a seam from %v to %v", i, mesh.uvs[row*i], mesh.uvs[row*i+row-1])
		}
	}
	if c.closed {
		for k := range row {
			if last := wall - row + k; mesh.vertices[last] != mesh.vertices[k] || mesh.uvs[last] != [2]float32{float32(us), mesh.uvs[k][1]} || mesh.uvs[k][0] != 0 {
				return fmt.Errorf("the path does not close at vertex %d", k)
			}
		}
	}
	for v := wall; v < len(mesh.vertices); v++ {
		i, sign := 0, -1.0
		if v >= wall+m {
			i, sign = n-1, 1
		}
		p := c.profile[(v-wall)%m]
		if err := near(v, place(i, p)); err != nil {
			return err
		}
		if want := [2]float32{float32(-sign * p[0] / c.tile[1]), float32(p[1] / c.tile[1])}; mesh.uvs[v] != want {
			return fmt.Errorf("cap vertex %d has texture coordinates %v, want %v", v, mesh.uvs[v], want)
		}
	}

	// A triangle is turned from the surface at its corners by no more than the
	// path turns between two stations.
	turn := 0.0
	for i := range mesh.rings - 1 {
		turn = math.Max(turn, sweepVec(mesh.frames[i][3:6]).cross(sweepVec(mesh.frames[(i+1)%n][3:6])).size())
	}
	edges := map[[2][3]float32]int{}
	var volume float64
	for t := 0; t < len(mesh.indices); t += 3 {
		var p, normal [3]sweepVec
		var uv [3][2]float32
		for k, i := range mesh.indices[t : t+3] {
			next := mesh.indices[t+(k+1)%3]
			edges[[2][3]float32{[3]float32(mesh.vertices[i][:3]), [3]float32(mesh.vertices[next][:3])}]++
			for d := range 3 {
				p[k][d], normal[k][d] = float64(mesh.vertices[i][d]), float64(mesh.vertices[i][3+d])
			}
			uv[k] = mesh.uvs[i]
		}
		face := p[1].plus(p[0], -1).cross(p[2].plus(p[0], -1))
		if face.size() == 0 {
			return fmt.Errorf("triangle %d has no area", t/3)
		}
		volume += p[0].dot(p[1].cross(p[2])) / 6
		for _, v := range normal {
			if math.Abs(v.size()-1) > 1e-6 {
				return fmt.Errorf("triangle %d has a normal %v", t/3, v)
			}
			slack := c.slack + turn
			if mesh.indices[t] >= wall {
				slack = 1e-4 // caps are flat
			}
			if off := v.cross(face.unit()).size(); v.dot(face) <= 0 || off > slack {
				return fmt.Errorf("triangle %d has normal %v, and lies on %v: %v off", t/3, v, face.unit(), off)
			}
		}
		a, b := [2]float64{float64(uv[1][0]) - float64(uv[0][0]), float64(uv[1][1]) - float64(uv[0][1])}, [2]float64{float64(uv[2][0]) - float64(uv[0][0]), float64(uv[2][1]) - float64(uv[0][1])}
		if !(a[0]*b[1]-a[1]*b[0] > 0) {
			return fmt.Errorf("triangle %d is mirrored in the texture", t/3)
		}
	}
	// A solid has no border. A strip has its two sides, and on an open path
	// its two ends.
	border := 0
	if !c.ring {
		border = 2 * (mesh.rings - 1)
	}
	if !c.closed && !c.caps {
		border += 2 * mesh.edges
	}
	for e, count := range edges {
		if count != 1 {
			return fmt.Errorf("edge %v is in %d triangles of the same side", e, count)
		}
		if edges[[2][3]float32{e[1], e[0]}] == 0 {
			border--
		}
	}
	if border != 0 {
		return fmt.Errorf("the border is off by %d edges", -border)
	}
	if c.ring && (c.caps || c.closed) && !(volume > 0) || c.volume != 0 && math.Abs(volume/c.volume-1) > c.off {
		return fmt.Errorf("the volume is %v, want %v", volume, c.volume)
	}
	return nil
}

// sweepShared reads a case and sweeps it, for the driver and for Wasm.
const sweepShared = `
import "std/geometry"
import "std/linalg"
import "std/scene"
import "std/spline"
import "std/sweep"

func three(x: view[]f64, i: usize) -> geometry.Vec3 { return geometry.vec3(x[i], x[i + 1usize], x[i + 2usize]) }

func run_case(x: view[]f64, samples: edit[]spline.PathSample, profile: edit[]linalg.Vec2, frames: edit[]sweep.Frame, info: edit[]f64, scratch: edit[]u32, vertices: edit[]scene.Vertex, uvs: edit[]scene.Vec2, indices: edit[]u32) -> Result[sweep.Size, sweep.Error] {
    n := usize(x[10usize])
    m := usize(x[11usize])
    closed := x[0usize] != 0.0f64
    var up: Option[geometry.Vec3] = None
    if x[1usize] != 0.0f64 { up = Some(three(x, 2usize)) }
    for i in 0usize..n {
        at := 12usize + 7usize * i
        samples[i] = zero()
        samples[i].position = three(x, at)
        samples[i].tangent = None
        if x[at + 3usize] != 0.0f64 { samples[i].tangent = Some(three(x, at + 4usize)) }
    }
    for j in 0usize..m {
        at := 12usize + 7usize * n + 2usize * j
        profile[j] = linalg.vec2(x[at], x[at + 1usize])
    }
    surface := sweep.Surface { ring: x[5usize] != 0.0f64, caps: x[6usize] != 0.0f64, crease: x[7usize], tile: linalg.vec2(x[8usize], x[9usize]) }
    path := sweep.frames_from_samples_into(samples[0usize:n], closed, up, frames)?
    info[0usize] = path.length
    info[1usize] = path.twist
    return sweep.sweep_into(frames[0usize:n], path, profile[0usize:m], surface, scratch, vertices, uvs, indices)
}
`

const sweepVertices, sweepIndices = 2 * sweepCorners * (sweepStations + 2), 6 * sweepCorners * (sweepStations + 2)

// sweepDriver writes the cases as text, one on each line.
func sweepDriver(cases []sweepCase) string {
	var text strings.Builder
	for _, c := range cases {
		for _, x := range c.numbers() {
			text.WriteString(strconv.FormatFloat(x, 'g', -1, 64) + " ")
		}
		text.WriteString(`\n`)
	}
	return fmt.Sprintf(`module driver
import "std/str"
%s
struct Room {
    numbers: [%[2]d]f64
    samples: [%[3]d]spline.PathSample
    profile: [%[4]d]linalg.Vec2
    frames: [%[3]d]sweep.Frame
    info: [2]f64
    scratch: [%[5]d]u32
    vertices: [%[6]d]scene.Vertex
    uvs: [%[6]d]scene.Vec2
    indices: [%[7]d]u32
}

func number(s: edit[str.String], x: u64) { s.push_str(" "); s.push_u64(x) }
func put(s: edit[str.String], x: f64) { s.push_str(" "); s.push_f64(x) }
func put3(s: edit[str.String], v: geometry.Vec3) { put(s, v.x); put(s, v.y); put(s, v.z) }

func show(room: edit[Room], count: usize) {
    match run_case(room.numbers[0usize:count], room.samples, room.profile, room.frames, room.info, room.scratch, room.vertices, room.uvs, room.indices) {
        Ok(made) => {
            s := str.String.new()
            s.push_str("ok")
            number(s, u64(made.vertices))
            number(s, u64(made.indices))
            put(s, room.info[0usize])
            put(s, room.info[1usize])
            for i in 0usize..usize(room.numbers[10usize]) {
                f := room.frames[i]
                put3(s, f.position)
                put3(s, f.tangent)
                put3(s, f.right)
                put3(s, f.up)
                put(s, f.distance)
            }
            for i in 0usize..made.vertices {
                v := room.vertices[i]
                for x in [v.position.x, v.position.y, v.position.z, v.normal.x, v.normal.y, v.normal.z, room.uvs[i].x, room.uvs[i].y] { put(s, f64(x)) }
            }
            for i in 0usize..made.indices { number(s, u64(room.indices[i])) }
            print_str(s.as_view())
        }
        Err(e) => {
            match e {
                Folded(q) => print_str("folded")
                Reversal(i) => print_str("reversal")
                _ => print_str("other")
            }
        }
    }
    println()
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
            show(room, n)
            n = 0usize
            start = i + 1usize
        }
    }
}

func main() -> i32 {
    run("%[8]s")
    return 0i32
}
`, sweepShared, 12+7*sweepStations+2*sweepCorners, sweepStations, sweepCorners, 3*sweepCorners, sweepVertices, sweepIndices, text.String())
}

// sweepOutput is what the Go interpreter prints for all cases. Several tests
// need it, and it is the slowest part of them.
var sweepOutput struct {
	once sync.Once
	text []byte
}

func sweepLines(t *testing.T, cases []sweepCase) []string {
	t.Helper()
	sweepOutput.once.Do(func() { sweepOutput.text = interpretProgram(t, "driver.kern", sweepDriver(cases)) })
	lines := strings.Split(strings.TrimSuffix(string(sweepOutput.text), "\n"), "\n")
	if len(lines) != len(cases) {
		t.Fatalf("got %d lines, want %d", len(lines), len(cases))
	}
	return lines
}

// TestSweepOracle needs no toolchain: it runs the Go interpreter.
func TestSweepOracle(t *testing.T) {
	cases := sweepCases()
	twisted := 0
	for i, line := range sweepLines(t, cases) {
		c := cases[i]
		if c.want != "" {
			if line != c.want {
				t.Errorf("%s: want %s, got %.80q", c.name, c.want, line)
			}
			continue
		}
		mesh, err := readSweep(c, line)
		if err == nil {
			err = mesh.check(c)
		}
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if math.Abs(mesh.twist*mesh.length) > 0.1 {
			twisted++
		}
	}
	if twisted < 3 {
		t.Errorf("only %d closed paths come back turned", twisted)
	}
}

// TestSweepLeaningNormals shows that the normals of a twisted bar follow its
// surface. Those of the profile alone would miss it by more than allowed.
func TestSweepLeaningNormals(t *testing.T) {
	cases := sweepCases()
	k := slices.IndexFunc(cases, func(c sweepCase) bool { return c.name == "knot bar" })
	mesh, err := readSweep(cases[k], sweepLines(t, cases)[k])
	if err != nil {
		t.Fatal(err)
	}
	// The line that a corner draws, to fourth order in the distance between
	// stations.
	n, row := len(mesh.frames), 2*mesh.edges
	position := func(v int) (r sweepVec) {
		for d := range r {
			r[d] = float64(mesh.vertices[v][d])
		}
		return
	}
	var worst, flat float64
	for i := range n {
		f := mesh.frames[i]
		for e := range mesh.edges {
			a, b := position(row*i+2*e), position(row*i+2*e+1)
			side := b.plus(a, -1)
			for s := range 2 {
				at := func(d int) sweepVec { return position(row*((i+d+n)%n) + 2*e + s) }
				along := sweepVec{}.plus(at(1), 8).plus(at(-1), -8).plus(at(2), -1).plus(at(-2), 1)
				want := along.cross(side).unit()
				v := mesh.vertices[row*i+2*e+s]
				got := sweepVec{float64(v[3]), float64(v[4]), float64(v[5])}
				worst = math.Max(worst, got.plus(want, -1).size())
				plain := sweepVec(f[3:6]).cross(side).unit()
				flat = math.Max(flat, plain.plus(want, -1).size())
			}
		}
	}
	t.Logf("the normals are at most %.4f off, and without leaning %.4f", worst, flat)
	if worst > 0.003 || flat < 10*worst {
		t.Errorf("the normals are %v off, and without leaning %v", worst, flat)
	}
}

// TestSweepSelfhost runs the fixtures and the oracle's cases with the
// self-hosted compiler. The latter must print what the Go interpreter does.
func TestSweepSelfhost(t *testing.T) {
	bin := frontBinary(t)
	programs := map[string][]byte{}
	for _, name := range []string{"sweep_shapes", "sweep_errors"} {
		want, err := os.ReadFile(filepath.Join("run", name+".out"))
		if err != nil {
			t.Fatal(err)
		}
		programs[filepath.Join("run", name+".kern")] = want
	}
	cases := sweepCases()
	src := sweepDriver(cases)
	driver := filepath.Join(t.TempDir(), "driver.kern")
	if err := os.WriteFile(driver, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	sweepLines(t, cases)
	programs[driver] = sweepOutput.text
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

var wasmSweepLibrary = fmt.Sprintf(`module lib
%s
contract { requires "each pointer addresses the room of the largest case, all apart" }
func run(numbers: RawPtr[f64], count: usize, samples: RawPtr[spline.PathSample], profile: RawPtr[linalg.Vec2], frames: RawPtr[sweep.Frame], info: RawPtr[f64], scratch: RawPtr[u32], vertices: RawPtr[scene.Vertex], uvs: RawPtr[scene.Vec2], indices: RawPtr[u32]) -> u32 {
    unsafe {
        with x := ptr_view_seq(numbers, count) {
            with s := ptr_edit_seq(samples, %[2]dusize) {
                with p := ptr_edit_seq(profile, %[3]dusize) {
                    with f := ptr_edit_seq(frames, %[2]dusize) {
                        with o := ptr_edit_seq(info, 2usize) {
                            with w := ptr_edit_seq(scratch, %[4]dusize) {
                                with v := ptr_edit_seq(vertices, %[5]dusize) {
                                    with t := ptr_edit_seq(uvs, %[5]dusize) {
                                        with i := ptr_edit_seq(indices, %[6]dusize) {
                                            match run_case(x, s, p, f, o, w, v, t, i) {
                                                Ok(made) => return u32(made.vertices)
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
        }
    }
}
extern "C" func sweep_case(numbers: RawPtr[f64], count: usize, samples: RawPtr[spline.PathSample], profile: RawPtr[linalg.Vec2], frames: RawPtr[sweep.Frame], info: RawPtr[f64], scratch: RawPtr[u32], vertices: RawPtr[scene.Vertex], uvs: RawPtr[scene.Vec2], indices: RawPtr[u32]) -> u32 {
    return run(numbers, count, samples, profile, frames, info, scratch, vertices, uvs, indices)
}
`, sweepShared, sweepStations, sweepCorners, 3*sweepCorners, sweepVertices, sweepIndices)

// The result is the number of vertices, or 0 for an error.
const wasmSweepHost = `
import assert from "node:assert/strict";
import {createHash} from "node:crypto";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";

const cases = %s;
const [path, arch] = process.argv.slice(1), word = arch === "wasm64" ? BigInt : Number;
const lib = openLibrary(new WebAssembly.Module(readFileSync(path)), {
  sweep_case: Array(10).fill("usize")
}, arch, {sweep_case: "u32"});
// numbers, samples, profile, frames, info, scratch, vertices, uvs, indices, end
const at = [%d, 256 * %[3]d, 16 * %[4]d, 104 * %[3]d, 16, 16 * %[4]d, 24 * %[5]d, 8 * %[5]d, 4 * %[6]d].reduce((a, n) => [...a, a.at(-1) + n], [0]);
const base = lib.reserve(at[9]), mem = lib.view(base, at[9]);
const data = new DataView(mem.buffer, mem.byteOffset, at[9]);
assert.equal(mem.byteOffset %% 8, 0);

for (const c of cases) {
  c.Numbers.forEach((x, i) => data.setFloat64(8 * i, x, true));
  const p = i => base + word(at[i]);
  const n = lib.call("sweep_case", p(0), word(c.Numbers.length), p(1), p(2), p(3), p(4), p(5), p(6), p(7), p(8));
  assert.equal(n, c.Vertices, "vertices of " + c.Name);
  if (n === 0) continue;
  const hash = createHash("sha256");
  for (const [start, size] of [[at[3], 104 * c.Stations], [at[4], 16], [at[6], 24 * n], [at[7], 8 * n], [at[8], 4 * c.Indices]]) hash.update(mem.subarray(start, start + size));
  assert.equal(hash.digest("hex"), c.Hash, "mesh of " + c.Name);
}
`

// TestSweepWasm requires wasm32 and wasm64 builds to write the bytes of the
// frames and meshes that the oracle accepts.
func TestSweepWasm(t *testing.T) {
	type wasmCase struct {
		Name                        string
		Numbers                     []float64
		Stations, Vertices, Indices int
		Hash                        string
	}
	cases := sweepCases()
	wasm := make([]wasmCase, len(cases))
	for i, line := range sweepLines(t, cases) {
		c := cases[i]
		wasm[i] = wasmCase{Name: c.name, Numbers: c.numbers(), Stations: len(c.points)}
		if c.want != "" {
			continue
		}
		mesh, err := readSweep(c, line)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		var b []byte
		for _, f := range mesh.frames {
			for _, x := range f {
				b = binary.LittleEndian.AppendUint64(b, math.Float64bits(x))
			}
		}
		b = binary.LittleEndian.AppendUint64(b, math.Float64bits(mesh.length))
		b = binary.LittleEndian.AppendUint64(b, math.Float64bits(mesh.twist))
		for _, v := range mesh.vertices {
			for _, x := range v {
				b = binary.LittleEndian.AppendUint32(b, math.Float32bits(x))
			}
		}
		for _, v := range mesh.uvs {
			for _, x := range v {
				b = binary.LittleEndian.AppendUint32(b, math.Float32bits(x))
			}
		}
		for _, x := range mesh.indices {
			b = binary.LittleEndian.AppendUint32(b, uint32(x))
		}
		sum := sha256.Sum256(b)
		wasm[i].Vertices, wasm[i].Indices, wasm[i].Hash = len(mesh.vertices), len(mesh.indices), hex.EncodeToString(sum[:])
	}
	data, err := json.Marshal(wasm)
	if err != nil {
		t.Fatal(err)
	}
	testWasmStdLibrary(t, wasmSweepLibrary, fmt.Sprintf(wasmSweepHost, data, 8*(12+7*sweepStations+2*sweepCorners), sweepStations, sweepCorners, sweepVertices, sweepIndices))
}

// TestSweepFreestanding fails if std/sweep gains a hosted dependency, such as
// the allocator.
func TestSweepFreestanding(t *testing.T) {
	_, write, run := selfhostJSONProject(t)
	write("lib.kern", wasmSweepLibrary)
	write("kern.mod", `{"entry":"lib.kern","env":"freestanding"}`)
	for _, level := range []string{"debug", "release"} {
		run(0, new(any), "check", "--env=freestanding", "--opt="+level)
	}
}

// TestSweepDocsExamples runs the guide's programs. Each is followed by the
// text it prints, and one without a main is checked only.
func TestSweepDocsExamples(t *testing.T) {
	path := filepath.Join("..", "docs", "sweep.md")
	blocks := docBlocks(t, path)
	examples := 0
	for i, b := range blocks {
		if b.lang != "kern" {
			continue
		}
		examples++
		if !strings.Contains(b.code, "func main(") {
			interpretProgram(t, "example.kern", b.code+"\nfunc main() -> i32 { return 0i32 }\n")
			continue
		}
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
