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
	"strings"
	"testing"
)

// The cases of sweep_scaled_into go through the programs and the checks of
// sweep_test.go, with the scales after the other numbers of a case.

// scaledSource makes a program for sweep_into call sweep_scaled_into.
func scaledSource(t *testing.T, src string) string {
	t.Helper()
	const call = "return sweep.sweep_into(frames[0usize:n], path, profile[0usize:m], surface, scratch, vertices, uvs, indices)"
	if strings.Count(src, call) != 1 {
		t.Fatal("the program has no single call of sweep_into")
	}
	return strings.Replace(src, call, `first := 12usize + 7usize * n + 2usize * m
    match sweep.sweep_scaled_into(frames[0usize:n], path, x[first:first + n], profile[0usize:m], surface, scratch, vertices, uvs, indices) {
        Ok(made) => return Ok(made)
        Err(e) => {
            match e {
                Mesh(inner) => return Err(inner)
                _ => trap()
            }
        }
    }`, 1)
}

// maxScaledNumbers is the room for a case in the programs.
const maxScaledNumbers = 12 + 7*sweepStations + 2*sweepCorners

func scaledCases() []sweepCase {
	var cases []sweepCase
	add := func(c sweepCase, scale func(t float64) float64) {
		for i := range c.points {
			c.scales = append(c.scales, scale(float64(i)/float64(len(c.points))))
		}
		if c.tile == [2]float64{} {
			c.tile = [2]float64{1, 1}
		}
		if len(c.numbers()) > maxScaledNumbers {
			panic("scaled sweep case is too long")
		}
		cases = append(cases, c)
	}
	square := [][2]float64{{-1, -1}, {1, -1}, {1, 1}, {-1, 1}}
	// not around the path, concave and clockwise
	rail := [][2]float64{{-0.35, 0}, {-0.35, 0.1}, {-0.06, 0.15}, {-0.06, 0.5}, {-0.18, 0.6}, {0.18, 0.6}, {0.06, 0.5}, {0.06, 0.15}, {0.35, 0.1}, {0.35, 0}}
	round := sweepRing(12, 0.5)

	// Frustums from a scale of 1.5 to one of 0.5, and back, with stations at
	// uneven distances. Every side is flat along the path, so that the normals
	// of hard corners are those of the triangles.
	for _, p := range []struct {
		name    string
		profile [][2]float64
		crease  float64
		slack   float64
	}{{"square", square, 0, 1e-5}, {"rail", rail, 0, 1e-5}, {"round", round, 1, 0.27}} {
		for _, flip := range []bool{false, true} {
			from, to := 1.5, 0.5
			if flip {
				from, to = to, from
			}
			var line []sweepVec
			at := []float64{0, 0.1, 0.45, 0.5, 1}
			for _, t := range at {
				line = append(line, sweepVec{1, 2, 3}.plus(sweepVec{2, -1, 2}, t))
			}
			k := 0
			add(sweepCase{name: fmt.Sprintf("frustum %s %v", p.name, flip), points: line, profile: p.profile, ring: true, caps: true, crease: p.crease,
				volume: 3 * sweepArea(p.profile) * (from*from + from*to + to*to) / 3, off: 1e-5, slack: p.slack},
				func(float64) float64 { k++; return from + (to-from)*at[k-1] })
		}
	}

	circle := func(n int, size float64) (points, tangents []sweepVec) {
		for i := range n {
			s, c := math.Sincos(2 * math.Pi * float64(i) / float64(n))
			points = append(points, sweepVec{size * c, 0.5, size * s})
			tangents = append(tangents, sweepVec{-s, 0, c})
		}
		return
	}
	torus := func(name string, size float64, want string, scale func(t float64) float64) {
		points, tangents := circle(40, 3)
		add(sweepCase{name: name, points: points, tangents: tangents, closed: true, profile: sweepRing(12, size), ring: true, crease: 1, slack: 0.6, want: want}, scale)
	}
	wave := func(t float64) float64 { return 1 + 0.3*math.Sin(2*math.Pi*t+1) }
	bump := func(size float64) func(float64) float64 {
		return func(t float64) float64 {
			if t == 0.5 {
				return size
			}
			return 1
		}
	}
	torus("torus", 1, "", wave)
	// At one station the inside comes near the center, and then past it. The
	// sides of the bump are so steep that its top is far from both of them.
	torus("bump", 2, "", bump(1.4))
	cases[len(cases)-1].slack = 1
	torus("folded bump", 2, "folded", bump(1.6))
	torus("folded", 1, "folded", func(float64) float64 { return 3.01 })
	// a profile that is too wide without its scales
	torus("narrowed", 4, "", func(float64) float64 { return 0.5 })
	cases[len(cases)-1].volume = sweepArea(sweepRing(12, 2)) * 3 * 40 * math.Sin(math.Pi/20)
	cases[len(cases)-1].off = 1e-5

	// A path that comes back turned, and a wide bar on it that breathes.
	var knot, tangents []sweepVec
	for i := range 75 {
		at := func(t float64) sweepVec {
			s2, c2 := math.Sincos(4 * math.Pi * t)
			s3, c3 := math.Sincos(6 * math.Pi * t)
			return sweepVec{(4 + 1.5*c3) * c2, 1.5 * s3, (4 + 1.5*c3) * s2}
		}
		t := float64(i) / 75
		knot = append(knot, at(t))
		tangents = append(tangents, at(t+1e-5).plus(at(t-1e-5), -1).unit())
	}
	bar := [][2]float64{{-0.7, -0.05}, {0.7, -0.05}, {0.7, 0.05}, {-0.7, 0.05}}
	add(sweepCase{name: "knot bar", points: knot, tangents: tangents, closed: true, profile: bar, ring: true, slack: 0.1}, wave)
	add(sweepCase{name: "open knot bar", points: knot, tangents: tangents, profile: bar, ring: true, caps: true, slack: 0.1}, wave)
	add(sweepCase{name: "knot strip", points: knot, tangents: tangents, closed: true, profile: bar[:3], slack: 0.1}, wave)

	// the line and the taper of the arches of Spline Flight
	var arch []sweepVec
	for i := range 37 {
		s, c := math.Sincos(math.Pi * (1 - float64(i)/36))
		arch = append(arch, sweepVec{3.3 * c, -2.28 + 6*s + 0.55*s*s*s, -0.24 * s * s})
	}
	side := sweepVec{-1, 0, 0}
	section := [][2]float64{{-0.14, -0.34}, {0.14, -0.44}, {0.42, -0.38}, {0.62, -0.16}, {0.62, 0.16}, {0.42, 0.38}, {0.14, 0.44}, {-0.14, 0.34}}
	k := 0
	add(sweepCase{name: "arch", points: arch, up: &side, profile: section, ring: true, caps: true, slack: 0.05},
		func(float64) float64 { k++; return 1 - 0.34*math.Sin(math.Pi*float64(k-1)/36) })
	return cases
}

func scaledLines(t *testing.T, cases []sweepCase) (string, []string, []byte) {
	t.Helper()
	src := scaledSource(t, sweepDriver(cases))
	out := interpretProgram(t, "driver.kern", src)
	lines := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	if len(lines) != len(cases) {
		t.Fatalf("got %d lines, want %d", len(lines), len(cases))
	}
	return src, lines, out
}

// slopedNormals is how far the normals are from those of the surface. The
// latter are found from the mesh: along the path by the difference given, and
// across it by the edge. flat is how far those of the profile would be.
func slopedNormals(mesh *sweepMesh, along func(at func(d int) sweepVec, ring int) sweepVec) (worst, flat float64) {
	n, row := len(mesh.frames), 2*mesh.edges
	position := func(v int) (r sweepVec) {
		for d := range r {
			r[d] = float64(mesh.vertices[v][d])
		}
		return
	}
	for i := range n {
		for e := range mesh.edges {
			side := position(row*i+2*e+1).plus(position(row*i+2*e), -1)
			for s := range 2 {
				at := func(d int) sweepVec { return position(row*((i+d+n)%n) + 2*e + s) }
				want := along(at, i).cross(side).unit()
				v := mesh.vertices[row*i+2*e+s]
				got := sweepVec{float64(v[3]), float64(v[4]), float64(v[5])}
				worst = math.Max(worst, got.plus(want, -1).size())
				plain := sweepVec(mesh.frames[i][3:6]).cross(side).unit()
				flat = math.Max(flat, plain.plus(want, -1).size())
			}
		}
	}
	return
}

// TestSweepScaledOracle needs no toolchain: it runs the Go interpreter.
func TestSweepScaledOracle(t *testing.T) {
	cases := scaledCases()
	_, lines, _ := scaledLines(t, cases)
	for i, line := range lines {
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
		var worst, flat, limit float64
		switch {
		case strings.HasPrefix(c.name, "frustum") && c.crease == 0:
			// a side is a plane, which two of its stations give
			worst, flat = slopedNormals(mesh, func(at func(int) sweepVec, i int) sweepVec {
				return at(len(c.points)-1-i).plus(at(-i), -1)
			})
			limit = 1e-5
		case c.name == "knot bar":
			worst, flat = slopedNormals(mesh, func(at func(int) sweepVec, _ int) sweepVec {
				return sweepVec{}.plus(at(1), 8).plus(at(-1), -8).plus(at(2), -1).plus(at(-2), 1)
			})
			limit = 0.005
		case strings.HasPrefix(c.name, "frustum round"):
			worst, flat = coneNormals(mesh, c)
			limit = 1e-5
		default:
			continue
		}
		t.Logf("%s: the normals are at most %.6f off, and without leaning %.4f", c.name, worst, flat)
		if worst > limit || flat < 10*worst {
			t.Errorf("%s: the normals are %v off, and without leaning %v", c.name, worst, flat)
		}
	}
}

// coneNormals compares the normals of a round frustum with those of the
// cone around it: with a radius r(h) they are (away, -r').
func coneNormals(mesh *sweepMesh, c sweepCase) (worst, flat float64) {
	axis := c.points[len(c.points)-1].plus(c.points[0], -1)
	grow := 0.5 * (c.scales[len(c.scales)-1] - c.scales[0]) / axis.size()
	axis = axis.unit()
	for _, v := range mesh.vertices[:2*mesh.edges*mesh.rings] {
		p := sweepVec{float64(v[0]), float64(v[1]), float64(v[2])}.plus(c.points[0], -1)
		away := p.plus(axis, -p.dot(axis)).unit()
		want := away.plus(axis, -grow).unit()
		got := sweepVec{float64(v[3]), float64(v[4]), float64(v[5])}
		worst = math.Max(worst, got.plus(want, -1).size())
		flat = math.Max(flat, away.plus(want, -1).size())
	}
	return
}

// TestSweepScaledUniform requires scales of 1 to give what sweep_into gives,
// to the last bit, for all its cases that leave room for the scales.
func TestSweepScaledUniform(t *testing.T) {
	plain := sweepCases()
	want := sweepLines(t, plain)
	var cases []sweepCase
	var expected []string
	for i, c := range plain {
		c.scales = make([]float64, len(c.points))
		for k := range c.scales {
			c.scales[k] = 1
		}
		if len(c.numbers()) <= maxScaledNumbers {
			cases, expected = append(cases, c), append(expected, want[i])
		}
	}
	if len(cases) < len(plain)-2 {
		t.Fatalf("only %d of %d cases fit", len(cases), len(plain))
	}
	_, lines, _ := scaledLines(t, cases)
	for i, line := range lines {
		if line != expected[i] {
			t.Errorf("%s: scales of 1 change the mesh", cases[i].name)
		}
	}
}

// TestSweepScaledSelfhost runs the fixture and the oracle's cases with the
// self-hosted compiler.
func TestSweepScaledSelfhost(t *testing.T) {
	bin := frontBinary(t)
	fixture, err := os.ReadFile(filepath.Join("run", "sweep_scaled.out"))
	if err != nil {
		t.Fatal(err)
	}
	src, _, out := scaledLines(t, scaledCases())
	driver := filepath.Join(t.TempDir(), "driver.kern")
	if err := os.WriteFile(driver, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string][]byte{filepath.Join("run", "sweep_scaled.kern"): fixture, driver: out} {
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

// TestSweepScaledWasm requires wasm32 and wasm64 builds to write the bytes
// of the frames and meshes that the oracle accepts.
func TestSweepScaledWasm(t *testing.T) {
	type wasmCase struct {
		Name                        string
		Numbers                     []float64
		Stations, Vertices, Indices int
		Hash                        string
	}
	cases := scaledCases()
	_, lines, _ := scaledLines(t, cases)
	wasm := make([]wasmCase, len(cases))
	for i, line := range lines {
		c := cases[i]
		wasm[i] = wasmCase{Name: c.name, Numbers: c.numbers(), Stations: len(c.points)}
		if c.want != "" {
			continue
		}
		mesh, err := readSweep(c, line)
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
	testWasmStdLibrary(t, scaledSource(t, wasmSweepLibrary), fmt.Sprintf(wasmSweepHost, data, 8*maxScaledNumbers, sweepStations, sweepCorners, sweepVertices, sweepIndices))
}

// TestSweepScaledFreestanding fails if sweep_scaled_into gains a hosted
// dependency, such as the allocator.
func TestSweepScaledFreestanding(t *testing.T) {
	_, write, run := selfhostJSONProject(t)
	write("lib.kern", scaledSource(t, wasmSweepLibrary))
	write("kern.mod", `{"entry":"lib.kern","env":"freestanding"}`)
	for _, level := range []string{"debug", "release"} {
		run(0, new(any), "check", "--env=freestanding", "--opt="+level)
	}
}
