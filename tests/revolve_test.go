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
	"strconv"
	"strings"
	"sync"
	"testing"
)

// Every mesh is judged here from its triangles alone, by code that shares
// nothing with std/revolve.

type revolveCase struct {
	name     string
	segments int
	ring     bool
	crease   float64
	tile     [2]float64
	profile  [][2]float64
	bands    int     // edges with two vertices on each side
	fans     int     // edges with one end on the axis
	border   int     // open edges
	lean     float64 // how far smooth corners may turn a normal from its triangle, in radians
}

const revolveSegments, revolveCorners = 32, 24

func (c revolveCase) numbers() []float64 {
	ring := 0.0
	if c.ring {
		ring = 1
	}
	r := []float64{float64(c.segments), ring, c.crease, c.tile[0], c.tile[1]}
	for _, p := range c.profile {
		r = append(r, p[0], p[1])
	}
	return r
}

func revolveCases() []revolveCase {
	arc := func(n int, size, from, to float64) (r [][2]float64) {
		for i := range n {
			s, c := math.Sincos(from + (to-from)*float64(i)/float64(n-1))
			r = append(r, [2]float64{size * c, size * s})
		}
		return
	}
	backwards := func(p [][2]float64) (r [][2]float64) {
		r = append(r, p[0])
		for i := len(p) - 1; i > 0; i-- {
			r = append(r, p[i])
		}
		return
	}
	var tube [][2]float64
	for _, p := range arc(13, 1, 0, 2*math.Pi)[:12] {
		tube = append(tube, [2]float64{3 + p[0], p[1]})
	}
	// half a pulley, with a groove
	pulley := [][2]float64{{0.5, -1}, {3, -1}, {3, -0.8}, {2, 0}, {3, 0.8}, {3, 1}, {0.5, 1}}
	// a vase with a wall, from the middle of its foot to the middle of its floor
	vase := [][2]float64{{0, 0}, {1, 0}, {1.1, 0.1}, {1.8, 1.2}, {1.5, 2.4}, {0.7, 3.2}, {0.9, 3.8}, {0.8, 3.8}, {0.6, 3.2}, {1.4, 2.4}, {1.7, 1.2}, {1, 0.2}, {0, 0.2}}
	shaft := [][2]float64{{0, 0}, {1, 0}, {1, 2}, {0.6, 2}, {0.6, 5}, {0, 5}}
	half := math.Pi / 2
	one := [2]float64{1, 1}
	cases := []revolveCase{
		{name: "wall", segments: 3, tile: one, profile: [][2]float64{{1, 0}, {1, 2}}, bands: 1, border: 6},
		{name: "funnel seen from inside", segments: 7, tile: one, profile: [][2]float64{{2, 2}, {1, 0}}, bands: 1, border: 14},
		{name: "cone", segments: 24, tile: one, crease: 1, profile: [][2]float64{{1, 0}, {0, 2}}, fans: 1, border: 24},
		{name: "blunt cone", segments: 24, tile: one, crease: 1, profile: [][2]float64{{1, 0}, {0, 0.2}}, fans: 1, border: 24, lean: 0.2},
		{name: "disc from above", segments: 5, tile: one, profile: [][2]float64{{1, 1}, {0, 1}}, fans: 1, border: 5},
		{name: "disc from below", segments: 5, tile: one, profile: [][2]float64{{0, 1}, {1, 1}}, fans: 1, border: 5},
		{name: "sphere", segments: 32, crease: 1, tile: [2]float64{0.5, 0.7}, profile: arc(17, 2, -half, half), bands: 14, fans: 2, lean: 0.11},
		{name: "sharp sphere", segments: 32, tile: one, profile: arc(17, 2, -half, half), bands: 14, fans: 2},
		{name: "torus", segments: 32, ring: true, crease: 1, tile: one, profile: tube, bands: 12, lean: 0.27},
		{name: "torus turned over", segments: 32, ring: true, crease: 1, tile: one, profile: backwards(tube), bands: 12, lean: 0.27},
		{name: "pulley", segments: 20, ring: true, crease: 0.3, tile: [2]float64{2, 0.5}, profile: pulley, bands: 7},
		{name: "vase", segments: 30, crease: 0.9, tile: one, profile: vase, bands: 10, fans: 2, lean: 0.46},
		{name: "shaft", segments: 16, ring: true, tile: one, profile: shaft, bands: 3, fans: 2},
		{name: "shaft turned over", segments: 16, ring: true, tile: one, profile: backwards(shaft), bands: 3, fans: 2},
		// two cones that share a tip, and a ring with one corner on the axis
		{name: "hourglass", segments: 9, tile: one, profile: [][2]float64{{0, -1}, {1, -1}, {0, 0}, {1, 1}, {0, 1}}, fans: 4},
		{name: "bicone", segments: 9, ring: true, tile: one, profile: [][2]float64{{0, 0}, {1, -1}, {1, 1}}, bands: 1, fans: 2},
		// heights with steps of 1 in f32, which make a slope flat
		{name: "high", segments: 12, ring: true, tile: one, profile: [][2]float64{{0, 1e7}, {2, 1e7}, {1.5, 1e7 + 0.3}, {0, 1e7 + 1.1}}, bands: 1, fans: 2},
		{name: "minute", segments: 12, ring: true, tile: [2]float64{1e-20, 1e-20}, profile: [][2]float64{{1e-20, 0}, {2e-20, 0}, {2e-20, 1e-20}}, bands: 3},
	}
	for _, c := range cases {
		if c.segments > revolveSegments || len(c.profile) > revolveCorners {
			panic("revolve case is too long")
		}
	}
	return cases
}

type revolveMesh struct {
	vertices [][6]float32
	uvs      [][2]float32
	indices  []int
}

func readRevolve(line string) (*revolveMesh, error) {
	f := strings.Fields(line)
	if len(f) < 3 || f[0] != "ok" {
		return nil, fmt.Errorf("got %.80q", line)
	}
	x := make([]float64, len(f)-1)
	for i, s := range f[1:] {
		v, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return nil, err
		}
		x[i] = v
	}
	nv, ni := int(x[0]), int(x[1])
	x = x[2:]
	if len(x) != 8*nv+ni {
		return nil, fmt.Errorf("%d numbers for %d vertices and %d indices", len(x), nv, ni)
	}
	mesh := &revolveMesh{}
	for i := range nv {
		var v [8]float32
		for k := range v {
			v[k] = float32(x[8*i+k])
		}
		mesh.vertices = append(mesh.vertices, [6]float32(v[:6]))
		mesh.uvs = append(mesh.uvs, [2]float32(v[6:]))
	}
	for _, v := range x[8*nv:] {
		if v < 0 || int(v) >= nv {
			return nil, fmt.Errorf("bad index %v", v)
		}
		mesh.indices = append(mesh.indices, int(v))
	}
	return mesh, nil
}

func (mesh *revolveMesh) check(c revolveCase) error {
	n := c.segments
	if nv, ni := c.bands*(2*n+2)+c.fans*(2*n+1), (6*c.bands+3*c.fans)*n; len(mesh.vertices) != nv || len(mesh.indices) != ni {
		return fmt.Errorf("%d vertices and %d indices, want %d and %d", len(mesh.vertices), len(mesh.indices), nv, ni)
	}

	// The outside is the same for both windings of a ring. The volume of each
	// frustum is that of a prism with n sides.
	var twice, volume, widest, length float64
	narrow := func(p [2]float64) [2]float64 { return [2]float64{float64(float32(p[0])), float64(float32(p[1]))} }
	for i, p := range c.profile {
		q := c.profile[(i+1)%len(c.profile)]
		widest = math.Max(widest, p[0])
		if !c.ring && i+1 == len(c.profile) {
			continue
		}
		p, q = narrow(p), narrow(q)
		if p[0] > 1e-9*widest || q[0] > 1e-9*widest {
			length += math.Hypot(q[0]-p[0], q[1]-p[1])
		}
		o := narrow(c.profile[0])
		twice += (p[0]-o[0])*(q[1]-o[1]) - (p[1]-o[1])*(q[0]-o[0])
		volume += float64(n) / 2 * math.Sin(2*math.Pi/float64(n)) * (p[0]*p[0] + p[0]*q[0] + q[0]*q[0]) / 3 * (q[1] - p[1])
	}
	if c.ring && twice < 0 {
		volume = -volume
	}

	// The seam: a whole number of textures, and the same place and normal.
	us := math.Max(1, math.Round(2*math.Pi*widest/c.tile[0]))
	vs := length / c.tile[1]
	if c.ring {
		vs = math.Max(1, math.Round(vs))
	}
	var left, right [][6]float32
	least, most := math.Inf(1), math.Inf(-1)
	for i, v := range mesh.vertices {
		axis := v[0] == 0 && v[2] == 0
		switch uv := mesh.uvs[i]; {
		case axis:
		case uv[0] == 0:
			left = append(left, v)
		case uv[0] == float32(us):
			right = append(right, v)
		}
		least, most = math.Min(least, float64(mesh.uvs[i][1])), math.Max(most, float64(mesh.uvs[i][1]))
	}
	if len(left) != 2*c.bands+c.fans || len(left) != len(right) {
		return fmt.Errorf("the seam has %d and %d vertices", len(left), len(right))
	}
	for i := range left {
		if left[i] != right[i] || left[i][2] != 0 || left[i][0] <= 0 {
			return fmt.Errorf("the seam is open from %v to %v", left[i], right[i])
		}
	}
	if least != 0 || math.Abs(most/vs-1) > 1e-6 || c.ring && most != vs {
		return fmt.Errorf("v goes from %v to %v, want 0 to %v", least, most, vs)
	}

	edges := map[[2][3]float32]int{}
	var got float64
	for t := 0; t < len(mesh.indices); t += 3 {
		var p, normal [3]sweepVec
		var uv [3][2]float64
		for k, i := range mesh.indices[t : t+3] {
			next := mesh.indices[t+(k+1)%3]
			edges[[2][3]float32{[3]float32(mesh.vertices[i][:3]), [3]float32(mesh.vertices[next][:3])}]++
			for d := range 3 {
				p[k][d], normal[k][d] = float64(mesh.vertices[i][d]), float64(mesh.vertices[i][3+d])
			}
			uv[k] = [2]float64{float64(mesh.uvs[i][0]), float64(mesh.uvs[i][1])}
		}
		face := p[1].plus(p[0], -1).cross(p[2].plus(p[0], -1))
		if face.size() == 0 {
			return fmt.Errorf("triangle %d has no area", t/3)
		}
		// measured from the first corner, which keeps small meshes high up exact
		o := sweepVec{0, c.profile[0][1], 0}
		got += p[0].plus(o, -1).dot(p[1].plus(o, -1).cross(p[2].plus(o, -1))) / 6
		// A flat side is half a segment away from the curve at its corners.
		slack := c.lean + math.Pi/float64(n) + 1e-4
		for _, v := range normal {
			if math.Abs(v.size()-1) > 1e-6 {
				return fmt.Errorf("triangle %d has a normal %v", t/3, v)
			}
			if angle := math.Atan2(v.cross(face).size(), v.dot(face)); angle > slack || v.dot(face) <= 0 {
				return fmt.Errorf("triangle %d has normal %v, and faces %v: %v off", t/3, v, face.unit(), angle)
			}
		}
		// A pole has the normal of the axis if it is smooth, and otherwise that
		// of the middle of its side.
		for k, v := range normal {
			if p[k][0] != 0 || p[k][2] != 0 {
				continue
			}
			flat := math.Hypot(face[0], face[2])
			if 2*math.Atan2(flat, math.Abs(face[1])) <= c.crease {
				flat = 0
			}
			if across := math.Hypot(v[0], v[2]); (across > 1e-6) != (flat > 1e-6*face.size()) || math.Abs(v[0]*face[2]-v[2]*face[0]) > 1e-5*face.size() {
				return fmt.Errorf("triangle %d has normal %v at its pole, and faces %v", t/3, v, face.unit())
			}
			if middle := (uv[(k+1)%3][0] + uv[(k+2)%3][0]) / 2; math.Abs(uv[k][0]-middle) > 1e-6*us {
				return fmt.Errorf("triangle %d has u %v at its pole, want %v", t/3, uv[k][0], middle)
			}
		}
		if !((uv[1][0]-uv[0][0])*(uv[2][1]-uv[0][1])-(uv[1][1]-uv[0][1])*(uv[2][0]-uv[0][0]) > 0) {
			return fmt.Errorf("triangle %d is mirrored in the texture", t/3)
		}
	}
	border := 0
	for e, count := range edges {
		if count != 1 {
			return fmt.Errorf("edge %v is in %d triangles of the same side", e, count)
		}
		if edges[[2][3]float32{e[1], e[0]}] == 0 {
			border++
		}
	}
	if border != c.border {
		return fmt.Errorf("%d open edges, want %d", border, c.border)
	}
	if border == 0 && (!(got > 0) || math.Abs(got/volume-1) > 1e-5) {
		return fmt.Errorf("the volume is %v, want %v", got, volume)
	}
	return nil
}

// revolveShared reads a case and turns it, for the driver and for Wasm.
const revolveShared = `
import "std/linalg"
import "std/revolve"
import "std/scene"

func run_case(x: view[]f64, profile: edit[]linalg.Vec2, vertices: edit[]scene.Vertex, uvs: edit[]scene.Vec2, indices: edit[]u32) -> Result[revolve.Size, revolve.Error] {
    m := (len(x) - 5usize) / 2usize
    for j in 0usize..m { profile[j] = linalg.vec2(x[5usize + 2usize * j], x[6usize + 2usize * j]) }
    surface := revolve.Surface { segments: usize(x[0usize]), ring: x[1usize] != 0.0f64, crease: x[2usize], tile: linalg.vec2(x[3usize], x[4usize]) }
    return revolve.revolve_into(profile[0usize:m], surface, vertices, uvs, indices)
}
`

const revolveVertices, revolveIndices = 2 * revolveCorners * (revolveSegments + 1), 6 * revolveCorners * revolveSegments

// revolveDriver writes the meshes as text, one on each line.
func revolveDriver(cases []revolveCase) string {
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
    numbers: [%d]f64
    profile: [%d]linalg.Vec2
    vertices: [%[4]d]scene.Vertex
    uvs: [%[4]d]scene.Vec2
    indices: [%[5]d]u32
}

func show(room: edit[Room], count: usize) {
    match run_case(room.numbers[0usize:count], room.profile, room.vertices, room.uvs, room.indices) {
        Ok(made) => {
            s := str.String.new()
            s.push_str("ok ")
            s.push_u64(u64(made.vertices))
            s.push_str(" ")
            s.push_u64(u64(made.indices))
            for i in 0usize..made.vertices {
                v := room.vertices[i]
                for x in [v.position.x, v.position.y, v.position.z, v.normal.x, v.normal.y, v.normal.z, room.uvs[i].x, room.uvs[i].y] {
                    s.push_str(" ")
                    s.push_f64(f64(x))
                }
            }
            for i in 0usize..made.indices { s.push_str(" "); s.push_u64(u64(room.indices[i])) }
            print_str(s.as_view())
        }
        Err(e) => print_str("error")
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
    run("%[6]s")
    return 0i32
}
`, revolveShared, 5+2*revolveCorners, revolveCorners, revolveVertices, revolveIndices, text.String())
}

// revolveOutput is what the Go interpreter prints for all cases.
var revolveOutput struct {
	once sync.Once
	text []byte
}

func revolveLines(t *testing.T, cases []revolveCase) []string {
	t.Helper()
	revolveOutput.once.Do(func() { revolveOutput.text = interpretProgram(t, "driver.kern", revolveDriver(cases)) })
	lines := strings.Split(strings.TrimSuffix(string(revolveOutput.text), "\n"), "\n")
	if len(lines) != len(cases) {
		t.Fatalf("got %d lines, want %d", len(lines), len(cases))
	}
	return lines
}

// TestRevolveOracle needs no toolchain: it runs the Go interpreter.
func TestRevolveOracle(t *testing.T) {
	cases := revolveCases()
	meshes := map[string]string{}
	for i, line := range revolveLines(t, cases) {
		mesh, err := readRevolve(line)
		if err == nil {
			err = mesh.check(cases[i])
		}
		if err != nil {
			t.Errorf("%s: %v", cases[i].name, err)
		}
		meshes[cases[i].name] = line
	}
	for _, name := range []string{"torus", "shaft"} {
		if meshes[name] != meshes[name+" turned over"] {
			t.Errorf("the winding of the %s changes its mesh", name)
		}
	}
}

// revolveExtremes turns the thinnest edges that are allowed, in the most
// segments, where rounding to f32 is worst. It tests each triangle in f64.
const revolveExtremes = `module extremes
import "std/geometry"
import "std/linalg"
import "std/math"
import "std/mesh"
import "std/revolve"
import "std/scene"

func worst(a: linalg.Vec2, b: linalg.Vec2, segments: usize, vertices: edit[]scene.Vertex, uvs: edit[]scene.Vec2, indices: edit[]u32) {
    profile := [a, b]
    surface := revolve.Surface { segments: segments, ring: false, crease: 0.0f64, tile: linalg.vec2(1.0f64, 0.0001f64) }
    // the corner of a flat side is half a segment away from its middle
    least := 0.99f64 * linalg.sin_cos(math.pi / f64(segments)).cos
    match revolve.revolve_into(profile, surface, vertices, uvs, indices) {
        Ok(made) => {
            for t in 0usize..made.indices / 3usize {
                p := vertices[usize(indices[3usize * t])]
                q := vertices[usize(indices[3usize * t + 1usize])]
                r := vertices[usize(indices[3usize * t + 2usize])]
                o := mesh.wide(p.position)
                face := mesh.wide(q.position).subtract(o).cross(mesh.wide(r.position).subtract(o))
                for v in [p, q, r] { expect(face.dot(mesh.wide(v.normal)) > least * face.length()) }
            }
        }
        Err(e) => trap()
    }
}

func main() -> i32 {
    var vertices: Vec[scene.Vertex] = Vec.new()
    var uvs: Vec[scene.Vec2] = Vec.new()
    var indices: Vec[u32] = Vec.new()
    for i in 0usize..131074usize {
        vertices.push(zero())
        uvs.push(zero())
    }
    for i in 0usize..393216usize { indices.push(0u32) }
    for segments in [65536usize, 65535usize, 40961usize, 1000usize, 3usize] {
        for r in [1.0f64, 1.37f64, 1.9999f64] {
            thin := r * 0.00000105f64
            // a flat ring from above and below, a wall, and slopes
            worst(linalg.vec2(r + thin, 0.0f64), linalg.vec2(r, 0.0f64), segments, vertices.as_edit(), uvs.as_edit(), indices.as_edit())
            worst(linalg.vec2(r, 0.0f64), linalg.vec2(r + thin, 0.0f64), segments, vertices.as_edit(), uvs.as_edit(), indices.as_edit())
            worst(linalg.vec2(r, 0.0f64), linalg.vec2(r, thin), segments, vertices.as_edit(), uvs.as_edit(), indices.as_edit())
            worst(linalg.vec2(r + thin, 0.0f64), linalg.vec2(r, thin), segments, vertices.as_edit(), uvs.as_edit(), indices.as_edit())
            worst(linalg.vec2(r, 0.0f64), linalg.vec2(r + thin, -thin), segments, vertices.as_edit(), uvs.as_edit(), indices.as_edit())
            // from almost on the axis, and from it
            worst(linalg.vec2(r, 0.0f64), linalg.vec2(thin, 1.0f64), segments, vertices.as_edit(), uvs.as_edit(), indices.as_edit())
            worst(linalg.vec2(r, 0.0f64), linalg.vec2(0.0f64, 1.0f64), segments, vertices.as_edit(), uvs.as_edit(), indices.as_edit())
        }
    }
    print_str("sound\n")
    return 0i32
}
`

// TestRevolveSelfhost runs the fixtures, the oracle's cases and the extremes
// with the self-hosted compiler: KERN_FRONT, or one built from this checkout.
func TestRevolveSelfhost(t *testing.T) {
	bin := frontBinary(t)
	revolveLines(t, revolveCases())
	type program struct {
		name, path string
		want       []byte
	}
	var programs []program
	for _, name := range []string{"revolve_shapes", "revolve_errors"} {
		want, err := os.ReadFile(filepath.Join("run", name+".out"))
		if err != nil {
			t.Fatal(err)
		}
		programs = append(programs, program{name, filepath.Join("run", name+".kern"), want})
	}
	driver := filepath.Join(t.TempDir(), "driver.kern")
	if err := os.WriteFile(driver, []byte(revolveDriver(revolveCases())), 0600); err != nil {
		t.Fatal(err)
	}
	programs = append(programs, program{"driver", driver, revolveOutput.text})
	for _, p := range programs {
		for _, m := range configSelfhostModes {
			t.Run(p.name+"/"+m.name, func(t *testing.T) {
				if got := runConfigSelfhost(t, bin, m.args, p.path); !bytes.Equal(got, p.want) {
					i := firstDiff(string(p.want), string(got))
					t.Fatalf("mismatch at %d: want %q, got %q", i, around(string(p.want), i), around(string(got), i))
				}
			})
		}
	}
	t.Run("extremes", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "extremes.kern")
		if err := os.WriteFile(path, []byte(revolveExtremes), 0600); err != nil {
			t.Fatal(err)
		}
		if got := runConfigSelfhost(t, bin, []string{"--opt=release"}, path); string(got) != "sound\n" {
			t.Fatalf("got %q", got)
		}
	})
}

var wasmRevolveLibrary = fmt.Sprintf(`module lib
%s
contract { requires "each pointer addresses the room of the largest case, all apart" }
func run(numbers: RawPtr[f64], count: usize, profile: RawPtr[linalg.Vec2], vertices: RawPtr[scene.Vertex], uvs: RawPtr[scene.Vec2], indices: RawPtr[u32]) -> u32 {
    unsafe {
        with x := ptr_view_seq(numbers, count) {
            with p := ptr_edit_seq(profile, %[2]dusize) {
                with v := ptr_edit_seq(vertices, %[3]dusize) {
                    with t := ptr_edit_seq(uvs, %[3]dusize) {
                        with i := ptr_edit_seq(indices, %[4]dusize) {
                            match run_case(x, p, v, t, i) {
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
extern "C" func revolve_case(numbers: RawPtr[f64], count: usize, profile: RawPtr[linalg.Vec2], vertices: RawPtr[scene.Vertex], uvs: RawPtr[scene.Vec2], indices: RawPtr[u32]) -> u32 {
    return run(numbers, count, profile, vertices, uvs, indices)
}
`, revolveShared, revolveCorners, revolveVertices, revolveIndices)

const wasmRevolveHost = `
import assert from "node:assert/strict";
import {createHash} from "node:crypto";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";

const cases = %s;
const [path, arch] = process.argv.slice(1), word = arch === "wasm64" ? BigInt : Number;
const lib = openLibrary(new WebAssembly.Module(readFileSync(path)), {
  revolve_case: Array(6).fill("usize")
}, arch, {revolve_case: "u32"});
// numbers, profile, vertices, uvs, indices, end
const at = [8 * (5 + 2 * %[2]d), 16 * %[2]d, 24 * %[3]d, 8 * %[3]d, 4 * %[4]d].reduce((a, n) => [...a, a.at(-1) + n], [0]);
const base = lib.reserve(at[5]), mem = lib.view(base, at[5]);
const data = new DataView(mem.buffer, mem.byteOffset, at[5]);
assert.equal(mem.byteOffset %% 8, 0);

for (const c of cases) {
  c.Numbers.forEach((x, i) => data.setFloat64(8 * i, x, true));
  const p = i => base + word(at[i]);
  const n = lib.call("revolve_case", p(0), word(c.Numbers.length), p(1), p(2), p(3), p(4));
  assert.equal(n, c.Vertices, "vertices of " + c.Name);
  const hash = createHash("sha256");
  for (const [start, size] of [[at[2], 24 * n], [at[3], 8 * n], [at[4], 4 * c.Indices]]) hash.update(mem.subarray(start, start + size));
  assert.equal(hash.digest("hex"), c.Hash, "mesh of " + c.Name);
}
`

// TestRevolveWasm requires wasm32 and wasm64 builds to write the bytes of the
// meshes that the oracle accepts.
func TestRevolveWasm(t *testing.T) {
	type wasmCase struct {
		Name              string
		Numbers           []float64
		Vertices, Indices int
		Hash              string
	}
	cases := revolveCases()
	wasm := make([]wasmCase, len(cases))
	for i, line := range revolveLines(t, cases) {
		mesh, err := readRevolve(line)
		if err != nil {
			t.Fatalf("%s: %v", cases[i].name, err)
		}
		var b []byte
		for _, part := range []any{mesh.vertices, mesh.uvs} {
			if b, err = binary.Append(b, binary.LittleEndian, part); err != nil {
				t.Fatal(err)
			}
		}
		for _, x := range mesh.indices {
			b = binary.LittleEndian.AppendUint32(b, uint32(x))
		}
		sum := sha256.Sum256(b)
		wasm[i] = wasmCase{cases[i].name, cases[i].numbers(), len(mesh.vertices), len(mesh.indices), hex.EncodeToString(sum[:])}
	}
	data, err := json.Marshal(wasm)
	if err != nil {
		t.Fatal(err)
	}
	testWasmStdLibrary(t, wasmRevolveLibrary, fmt.Sprintf(wasmRevolveHost, data, revolveCorners, revolveVertices, revolveIndices))
}

// TestRevolveFreestanding fails if std/revolve gains a hosted dependency,
// such as the allocator.
func TestRevolveFreestanding(t *testing.T) {
	_, write, run := selfhostJSONProject(t)
	write("lib.kern", wasmRevolveLibrary)
	write("kern.mod", `{"entry":"lib.kern","env":"freestanding"}`)
	for _, level := range []string{"debug", "release"} {
		run(0, new(any), "check", "--env=freestanding", "--opt="+level)
	}
}

// TestRevolveDocsExamples runs the guide's programs. Each is followed by the
// text it prints, and one without a main is checked only.
func TestRevolveDocsExamples(t *testing.T) {
	path := filepath.Join("..", "docs", "revolve.md")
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
