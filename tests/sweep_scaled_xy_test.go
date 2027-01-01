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
	"strings"
	"testing"
)

// The cases of sweep_scaled_xy_into go through the programs of
// sweep_test.go too, with two scales for each station after the other numbers
// of a case. One more number says if the frames stand upright.

// sweepXYCase is a case with its surface in closed form, if it has one: where
// corner p of the profile is at t, from 0 at the first station to 1 at the
// last or, on a closed path, at the first one again.
type sweepXYCase struct {
	sweepCase
	upright bool
	round   bool // the profile samples a circle about the origin
	at      func(t float64, p [2]float64) sweepVec
	limit   float64 // how far normals may be from those of the surface
}

const maxXYNumbers = 12 + 7*sweepStations + 2*sweepCorners

func (c sweepXYCase) numbers() []float64 {
	flag := 0.0
	if c.upright {
		flag = 1
	}
	return append(c.sweepCase.numbers(), flag)
}

// xySource makes a program for sweep_into call sweep_scaled_xy_into.
func xySource(t *testing.T, src string) string {
	t.Helper()
	const call = "return sweep.sweep_into(frames[0usize:n], path, profile[0usize:m], surface, scratch, vertices, uvs, indices)"
	if strings.Count(src, call) != 1 {
		t.Fatal("the program has no single call of sweep_into")
	}
	return strings.Replace(src, call, fmt.Sprintf(`first := 12usize + 7usize * n + 2usize * m
    var scales: [%d]linalg.Vec2 = zero()
    for i in 0usize..n { scales[i] = linalg.vec2(x[first + 2usize * i], x[first + 2usize * i + 1usize]) }
    if x[first + 2usize * n] != 0.0f64 {
        // turn right as near to z as it can be
        for i in 0usize..n {
            f := frames[i]
            z := geometry.vec3(0.0f64, 0.0f64, 1.0f64)
            match z.subtract(f.tangent.scale(z.dot(f.tangent))).normalized() {
                Some(r) => {
                    frames[i].right = r
                    frames[i].up = r.cross(f.tangent)
                }
                None => trap()
            }
        }
    }
    match sweep.sweep_scaled_xy_into(frames[0usize:n], path, scales[0usize:n], profile[0usize:m], surface, scratch, vertices, uvs, indices) {
        Ok(made) => return Ok(made)
        Err(e) => {
            match e {
                Mesh(inner) => return Err(inner)
                _ => trap()
            }
        }
    }`, sweepStations), 1)
}

func sweepXYCases() []sweepXYCase {
	var cases []sweepXYCase
	add := func(c sweepXYCase, scale func(t float64) (x, y float64)) {
		spans := len(c.points)
		if !c.closed {
			spans--
		}
		for i := range c.points {
			x, y := scale(float64(i) / float64(spans))
			c.scales = append(c.scales, x, y)
		}
		c.tile = [2]float64{1, 1}
		if len(c.numbers()) > maxXYNumbers {
			panic("two-axis sweep case is too long")
		}
		cases = append(cases, c)
	}

	// Cones that get wider and lower. The sides of the diamond are not flat.
	grow := func(t float64) (x, y float64) { return 0.5 + t, 2 - 1.25*t }
	start, step := sweepVec{1, 2, 3}, sweepVec{0, 0, -3}
	line := []sweepVec{}
	for i := range 5 {
		line = append(line, start.plus(step, float64(i)/4))
	}
	cone := func(t float64, p [2]float64) sweepVec {
		x, y := grow(t)
		return start.plus(step, t).plus(sweepVec{x * p[0], y * p[1], 0}, 1)
	}
	diamond := [][2]float64{{-1, 0}, {0, 1}, {1, 0}, {0, -1}} // clockwise
	rail := [][2]float64{{-0.35, 0}, {-0.35, 0.1}, {-0.06, 0.15}, {-0.06, 0.5}, {-0.18, 0.6}, {0.18, 0.6}, {0.06, 0.5}, {0.06, 0.15}, {0.35, 0.1}, {0.35, 0}}
	add(sweepXYCase{sweepCase: sweepCase{name: "diamond cone", points: line, profile: diamond, ring: true, caps: true}, at: cone, limit: 1e-6}, grow)
	add(sweepXYCase{sweepCase: sweepCase{name: "rail cone", points: line, profile: rail, ring: true, caps: true}, at: cone, limit: 1e-6}, grow)
	add(sweepXYCase{sweepCase: sweepCase{name: "round cone", points: line, profile: sweepRing(12, 1), ring: true, caps: true, crease: 1}, round: true, at: cone, limit: 1e-6}, grow)
	add(sweepXYCase{sweepCase: sweepCase{name: "strip cone", points: line, profile: rail[:4]}, at: cone, limit: 1e-6}, grow)

	// A loop with an elliptic section whose two axes breathe out of step. Its
	// frames stand still in the plane of the loop: right is away from the
	// center, or towards it.
	breathe := func(t float64) (x, y float64) {
		return 1 + 0.4*math.Sin(2*math.Pi*t+1), 0.8 + 0.3*math.Cos(4*math.Pi*t)
	}
	loop := func(t float64, p [2]float64) sweepVec {
		s, c := math.Sincos(2 * math.Pi * t)
		x, y := breathe(t)
		// the tangent is (-s, 0, c), and crossed with +y it is (-c, 0, -s)
		return sweepVec{3 * c, 0, 3 * s}.plus(sweepVec{-c, 0, -s}, x*p[0]).plus(sweepVec{0, 1, 0}, y*p[1])
	}
	var circle, tangents []sweepVec
	for i := range 60 {
		s, c := math.Sincos(2 * math.Pi * float64(i) / 60)
		circle, tangents = append(circle, sweepVec{3 * c, 0, 3 * s}), append(tangents, sweepVec{-s, 0, c})
	}
	add(sweepXYCase{sweepCase: sweepCase{name: "round loop", points: circle, tangents: tangents, closed: true, profile: sweepRing(12, 1), ring: true, crease: 1}, round: true, at: loop, limit: 0.005}, breathe)
	add(sweepXYCase{sweepCase: sweepCase{name: "diamond loop", points: circle, tangents: tangents, closed: true, profile: diamond, ring: true}, at: loop, limit: 0.005}, breathe)
	// right is the axis that a bend folds
	add(sweepXYCase{sweepCase: sweepCase{name: "high loop", points: circle, tangents: tangents, closed: true, profile: diamond, ring: true}}, func(float64) (x, y float64) { return 1, 4 })
	add(sweepXYCase{sweepCase: sweepCase{name: "wide loop", points: circle, tangents: tangents, closed: true, profile: diamond, ring: true, want: "folded"}}, func(float64) (x, y float64) { return 4, 1 })

	// A path that comes back turned. It has no closed form here.
	var knot, along []sweepVec
	for i := range 60 {
		at := func(t float64) sweepVec {
			s2, c2 := math.Sincos(4 * math.Pi * t)
			s3, c3 := math.Sincos(6 * math.Pi * t)
			return sweepVec{(4 + 1.5*c3) * c2, 1.5 * s3, (4 + 1.5*c3) * s2}
		}
		t := float64(i) / 60
		knot, along = append(knot, at(t)), append(along, at(t+1e-5).plus(at(t-1e-5), -1).unit())
	}
	bar := [][2]float64{{-0.7, -0.05}, {0.7, -0.05}, {0.7, 0.05}, {-0.7, 0.05}}
	add(sweepXYCase{sweepCase: sweepCase{name: "knot bar", points: knot, tangents: along, closed: true, profile: bar, ring: true}}, breathe)

	// The structural rib of Spline Flight, in the demo's upright frames: x is
	// its depth and y its outward.
	center := func(t float64) sweepVec {
		s, c := math.Sincos(math.Pi * (1 - t))
		return sweepVec{3.3 * c, -2.28 + 6*s + 0.55*s*s*s, -0.24 * s * s}
	}
	forward := func(t float64) sweepVec { return center(t+1e-5).plus(center(t-1e-5), -1).unit() }
	taper := func(t float64) (x, y float64) {
		y = 1 - 0.34*math.Sin(math.Pi*t)
		return 0.85 + 0.15*y, y
	}
	rib := func(t float64, p [2]float64) sweepVec {
		f, z := forward(t), sweepVec{0, 0, 1}
		depth := z.plus(f, -z.dot(f)).unit()
		x, y := taper(t)
		return center(t).plus(depth, x*p[0]).plus(depth.cross(f), y*p[1])
	}
	var arch, ahead []sweepVec
	for i := range 37 {
		arch, ahead = append(arch, center(float64(i)/36)), append(ahead, forward(float64(i)/36))
	}
	section := [][2]float64{{-0.34, -0.14}, {-0.44, 0.14}, {-0.38, 0.42}, {-0.16, 0.62}, {0.16, 0.62}, {0.38, 0.42}, {0.44, 0.14}, {0.34, -0.14}}
	add(sweepXYCase{sweepCase: sweepCase{name: "arch", points: arch, tangents: ahead, profile: section, ring: true, caps: true}, upright: true, at: rib, limit: 0.0005}, taper)
	// More sides than std/sweep makes at a time, on frames that turn by another
	// angle at each station while the path says that they do not turn.
	add(sweepXYCase{sweepCase: sweepCase{name: "round arch", points: arch, tangents: ahead, profile: sweepRing(12, 0.5), ring: true, caps: true, crease: 1}, upright: true, round: true, at: rib, limit: 0.0005}, taper)
	return cases
}

// xyLines are the meshes as the Go interpreter writes them, and those of
// sweep_into for the same cases.
func xyLines(t *testing.T, cases []sweepXYCase) (src string, lines, plain []string, out []byte) {
	t.Helper()
	// the driver reads two scales and a flag as it reads other numbers
	both, without := make([]sweepCase, len(cases)), make([]sweepCase, len(cases))
	for i, c := range cases {
		both[i], without[i] = c.sweepCase, c.sweepCase
		both[i].scales, without[i].scales = append(slices.Clone(c.scales), c.numbers()[len(c.numbers())-1]), nil
	}
	split := func(out []byte) []string {
		lines := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
		if len(lines) != len(cases) {
			t.Fatalf("got %d lines, want %d", len(lines), len(cases))
		}
		return lines
	}
	src = xySource(t, sweepDriver(both))
	out = interpretProgram(t, "driver.kern", src)
	return src, split(out), split(interpretProgram(t, "driver.kern", sweepDriver(without))), out
}

// checkXY tests the mesh of a case against its frames, its scales and
// sweep_into's mesh of the same profile.
func checkXY(c sweepXYCase, mesh, plain *sweepMesh) error {
	if !slices.Equal(mesh.indices, plain.indices) || !slices.Equal(mesh.uvs, plain.uvs) {
		return fmt.Errorf("indices or texture coordinates are not those of sweep_into")
	}
	if !c.upright {
		if err := mesh.checkFrames(c.sweepCase); err != nil {
			return err
		}
	}
	n, m, row := len(c.points), len(c.profile), 2*mesh.edges
	near := func(v, i int, p [2]float64) error {
		f := mesh.frames[i%n]
		for k := range 3 {
			want := f[k] + f[6+k]*p[0]*c.scales[2*(i%n)] + f[9+k]*p[1]*c.scales[2*(i%n)+1]
			if math.Abs(float64(mesh.vertices[v][k])-want) > 1e-6 {
				return fmt.Errorf("vertex %d is at %v, want %v there", v, mesh.vertices[v], want)
			}
		}
		return nil
	}
	profile := c.walked()
	for v := range mesh.vertices {
		i, p := v/row, profile[(v%row/2+v%2)%m]
		if wall := row * mesh.rings; v >= wall+m {
			i, p = n-1, c.profile[v-wall-m]
		} else if v >= wall {
			i, p = 0, c.profile[v-wall]
		}
		if err := near(v, i, p); err != nil {
			return err
		}
	}
	edges := map[[2][3]float32]int{}
	for t := 0; t < len(mesh.indices); t += 3 {
		var p, normal [3]sweepVec
		for k, i := range mesh.indices[t : t+3] {
			next := mesh.indices[t+(k+1)%3]
			edges[[2][3]float32{[3]float32(mesh.vertices[i][:3]), [3]float32(mesh.vertices[next][:3])}]++
			for d := range 3 {
				p[k][d], normal[k][d] = float64(mesh.vertices[i][d]), float64(mesh.vertices[i][3+d])
			}
		}
		face := p[1].plus(p[0], -1).cross(p[2].plus(p[0], -1))
		for _, v := range normal {
			if math.Abs(v.size()-1) > 1e-6 || !(v.dot(face) > 0) {
				return fmt.Errorf("triangle %d lies on %v and has normal %v", t/3, face, v)
			}
		}
	}
	for e, count := range edges {
		if count != 1 || c.ring && edges[[2][3]float32{e[1], e[0]}] != 1 {
			return fmt.Errorf("edge %v is not between two triangles", e)
		}
	}
	return nil
}

// walked is the profile counter-clockwise, if it is a ring.
func (c sweepXYCase) walked() [][2]float64 {
	profile := slices.Clone(c.profile)
	var area float64
	for i, p := range profile {
		q := profile[(i+1)%len(profile)]
		area += p[0]*q[1] - p[1]*q[0]
	}
	if c.ring && area < 0 {
		slices.Reverse(profile[1:])
	}
	return profile
}

// closedNormals is how far the normals are from those of the surface in
// closed form, and how far normals that ignore the scales would be.
func closedNormals(c sweepXYCase, mesh *sweepMesh) (worst, flat float64) {
	profile, n, row := c.walked(), len(c.points), 2*mesh.edges
	spans := float64(mesh.rings - 1)
	for v := range row * mesh.rings {
		i, k := v/row, v%row/2
		a, b := profile[k], profile[(k+1)%len(profile)]
		p, side := a, [2]float64{b[0] - a[0], b[1] - a[1]}
		if v%2 == 1 {
			p = b
		}
		if c.round {
			side = [2]float64{-p[1], p[0]}
		}
		const h = 1e-5
		t := float64(i) / spans
		along := c.at(t+h, p).plus(c.at(t-h, p), -1)
		q, r := p, p
		for d := range 2 {
			q[d], r[d] = q[d]+h*side[d], r[d]-h*side[d]
		}
		want := along.cross(c.at(t, q).plus(c.at(t, r), -1)).unit()
		got := sweepVec{float64(mesh.vertices[v][3]), float64(mesh.vertices[v][4]), float64(mesh.vertices[v][5])}
		worst = math.Max(worst, got.plus(want, -1).size())
		f := mesh.frames[i%n]
		plain := sweepVec{}.plus(sweepVec(f[6:9]), side[1]).plus(sweepVec(f[9:12]), -side[0]).unit()
		flat = math.Max(flat, plain.plus(want, -1).size())
	}
	return
}

// TestSweepScaledXYOracle needs no toolchain: it runs the Go interpreter.
func TestSweepScaledXYOracle(t *testing.T) {
	cases := sweepXYCases()
	_, lines, others, _ := xyLines(t, cases)
	for i, line := range lines {
		c := cases[i]
		if c.want != "" {
			if line != c.want {
				t.Errorf("%s: want %s, got %.80q", c.name, c.want, line)
			}
			continue
		}
		mesh, err := readSweep(c.sweepCase, line)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		plain, err := readSweep(c.sweepCase, others[i])
		if err == nil {
			err = checkXY(c, mesh, plain)
		}
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		var worst, flat float64
		limit := c.limit
		switch {
		case c.at != nil:
			worst, flat = closedNormals(c, mesh)
		case c.name == "knot bar":
			worst, flat = slopedNormals(mesh, func(at func(int) sweepVec, _ int) sweepVec {
				return sweepVec{}.plus(at(1), 8).plus(at(-1), -8).plus(at(2), -1).plus(at(-2), 1)
			})
			limit = 0.01
		default:
			continue
		}
		t.Logf("%s: the normals are at most %.7f off, and those of the profile %.4f", c.name, worst, flat)
		if worst > limit || flat < 10*worst {
			t.Errorf("%s: the normals are %v off, and those of the profile %v", c.name, worst, flat)
		}
	}
}

// TestSweepScaledXYSelfhost runs the fixture and the oracle's cases with the
// self-hosted compiler.
func TestSweepScaledXYSelfhost(t *testing.T) {
	bin := frontBinary(t)
	fixture, err := os.ReadFile(filepath.Join("run", "sweep_scaled_xy.out"))
	if err != nil {
		t.Fatal(err)
	}
	src, _, _, out := xyLines(t, sweepXYCases())
	driver := filepath.Join(t.TempDir(), "driver.kern")
	if err := os.WriteFile(driver, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string][]byte{filepath.Join("run", "sweep_scaled_xy.kern"): fixture, driver: out} {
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

// TestSweepScaledXYWasm requires wasm32 and wasm64 builds to write the bytes
// of the frames and meshes that the oracle accepts.
func TestSweepScaledXYWasm(t *testing.T) {
	type wasmCase struct {
		Name                        string
		Numbers                     []float64
		Stations, Vertices, Indices int
		Hash                        string
	}
	cases := sweepXYCases()
	_, lines, _, _ := xyLines(t, cases)
	wasm := make([]wasmCase, len(cases))
	for i, line := range lines {
		c := cases[i]
		wasm[i] = wasmCase{Name: c.name, Numbers: c.numbers(), Stations: len(c.points)}
		if c.want != "" {
			continue
		}
		mesh, err := readSweep(c.sweepCase, line)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		indices := make([]uint32, len(mesh.indices))
		for k, x := range mesh.indices {
			indices[k] = uint32(x)
		}
		hash := sha256.New()
		for _, part := range []any{mesh.frames, mesh.length, mesh.twist, mesh.vertices, mesh.uvs, indices} {
			if err := binary.Write(hash, binary.LittleEndian, part); err != nil {
				t.Fatal(err)
			}
		}
		wasm[i].Vertices, wasm[i].Indices, wasm[i].Hash = len(mesh.vertices), len(mesh.indices), hex.EncodeToString(hash.Sum(nil))
	}
	data, err := json.Marshal(wasm)
	if err != nil {
		t.Fatal(err)
	}
	testWasmStdLibrary(t, xySource(t, wasmSweepLibrary), fmt.Sprintf(wasmSweepHost, data, 8*maxXYNumbers, sweepStations, sweepCorners, sweepVertices, sweepIndices))
}

// TestSweepScaledXYFreestanding fails if sweep_scaled_xy_into gains a hosted
// dependency, such as the allocator.
func TestSweepScaledXYFreestanding(t *testing.T) {
	_, write, run := selfhostJSONProject(t)
	write("lib.kern", xySource(t, wasmSweepLibrary))
	write("kern.mod", `{"entry":"lib.kern","env":"freestanding"}`)
	for _, level := range []string{"debug", "release"} {
		run(0, new(any), "check", "--env=freestanding", "--opt="+level)
	}
}
