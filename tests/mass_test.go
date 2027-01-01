package tests

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/backend/native"
	"github.com/dshills/kern/compiler/source"
)

// TestMassSelfhostFixtures runs the mass fixtures with the self-hosted
// compiler. The ordinary fixture harness covers the Go one.
func TestMassSelfhostFixtures(t *testing.T) {
	bin := frontBinary(t)
	for _, name := range []string{"mass_solids", "mass_edges"} {
		want, err := os.ReadFile(filepath.Join("run", name+".out"))
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range configSelfhostModes {
			t.Run(name+"/"+m.name, func(t *testing.T) {
				if got := runConfigSelfhost(t, bin, m.args, filepath.Join("run", name+".kern")); !bytes.Equal(got, want) {
					t.Fatalf("got:\n%s\nwant:\n%s", got, want)
				}
			})
		}
	}
}

// TestMassDocsExamples runs the guide's programs. Each is followed by the
// text it prints, and one without a main is checked only.
func TestMassDocsExamples(t *testing.T) {
	path := filepath.Join("..", "docs", "mass.md")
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

// massCase is a closed, consistently wound mesh.
type massCase struct {
	Positions [][3]float32
	Indices   []int
}

// octasphere is an octahedron with each triangle cut into 4, level times.
func octasphere(level int) ([][3]float64, []int) {
	points := [][3]float64{{1, 0, 0}, {-1, 0, 0}, {0, 1, 0}, {0, -1, 0}, {0, 0, 1}, {0, 0, -1}}
	indices := []int{0, 2, 4, 2, 1, 4, 1, 3, 4, 3, 0, 4, 2, 0, 5, 1, 2, 5, 3, 1, 5, 0, 3, 5}
	for range level {
		middles := map[[2]int]int{}
		middle := func(a, b int) int {
			key := [2]int{min(a, b), max(a, b)}
			if i, ok := middles[key]; ok {
				return i
			}
			p, q := points[a], points[b]
			m := [3]float64{p[0] + q[0], p[1] + q[1], p[2] + q[2]}
			r := math.Sqrt(m[0]*m[0] + m[1]*m[1] + m[2]*m[2])
			middles[key] = len(points)
			points = append(points, [3]float64{m[0] / r, m[1] / r, m[2] / r})
			return middles[key]
		}
		var next []int
		for t := 0; t < len(indices); t += 3 {
			a, b, c := indices[t], indices[t+1], indices[t+2]
			ab, bc, ca := middle(a, b), middle(b, c), middle(c, a)
			next = append(next, a, ab, ca, ab, b, bc, ca, bc, c, ab, bc, ca)
		}
		indices = next
	}
	return points, indices
}

// randomMass is a bumpy or crumpled sphere, often squashed, far from the
// origin, inside out, or at an extreme scale.
func randomMass(rng *rand.Rand) *massCase {
	points, indices := octasphere(rng.Intn(4))
	scale := math.Ldexp(1, rng.Intn(200)-110)
	squash, offset := [3]float64{1, 1, 1}, [3]float64{}
	if rng.Intn(2) == 0 {
		squash[rng.Intn(3)] = math.Ldexp(1, -rng.Intn(50))
	}
	if rng.Intn(2) == 0 {
		far := math.Ldexp(1, rng.Intn(20))
		for k := range offset {
			offset[k] = (2*rng.Float64() - 1) * far
			if squash[k] < 1 {
				offset[k] = 0 // or f32 would flatten it completely
			}
		}
	}
	crumpled, reversed := rng.Intn(4) == 0, rng.Intn(3) == 0
	m := &massCase{}
	for _, p := range points {
		r := 0.5 + rng.Float64()
		var q [3]float32
		for k := range q {
			x := p[k] * r
			if crumpled {
				x = 2*rng.Float64() - 1
			}
			q[k] = float32((x*squash[k] + offset[k]) * scale)
		}
		m.Positions = append(m.Positions, q)
	}
	for t := 0; t < len(indices); t += 3 {
		r := rng.Intn(3)
		a, b, c := indices[t+r], indices[t+(r+1)%3], indices[t+(r+2)%3]
		if reversed {
			b, c = c, b
		}
		m.Indices = append(m.Indices, a, b, c)
	}
	return m
}

type rat3 [3]*big.Rat

func ratOp(op func(z, x, y *big.Rat) *big.Rat, a, b rat3) rat3 {
	var c rat3
	for k := range c {
		c[k] = op(new(big.Rat), a[k], b[k])
	}
	return c
}

func ratDot(a, b rat3) *big.Rat {
	sum := new(big.Rat)
	for k := range a {
		sum.Add(sum, new(big.Rat).Mul(a[k], b[k]))
	}
	return sum
}

func ratCross(a, b rat3) rat3 {
	var c rat3
	for k := range c {
		i, j := (k+1)%3, (k+2)%3
		c[k] = new(big.Rat).Sub(new(big.Rat).Mul(a[i], b[j]), new(big.Rat).Mul(a[j], b[i]))
	}
	return c
}

func ratRoot(x *big.Rat) *big.Float {
	return new(big.Float).SetPrec(200).Sqrt(new(big.Float).SetPrec(200).SetRat(x))
}

// massTruth is the exact answer, but for square roots of 200 bits. Its
// volume is measured from the origin, unlike that of std/mass.
type massTruth struct {
	area, faces *big.Float // the doubled area, and the sum of |ab| |ac|
	sixfold     *big.Rat
	centroid    rat3    // nil without a volume
	size, reach float64 // the sum that std/mass compares with, and the longest side of the box
}

func exactMass(m *massCase) massTruth {
	points := make([]rat3, len(m.Positions))
	var low, high rat3
	for i, p := range m.Positions {
		for k := range p {
			x := new(big.Rat).SetFloat64(float64(p[k]))
			points[i][k] = x
			if i == 0 || x.Cmp(low[k]) < 0 {
				low[k] = x
			}
			if i == 0 || x.Cmp(high[k]) > 0 {
				high[k] = x
			}
		}
	}
	middle := ratOp((*big.Rat).Add, low, high)
	for k := range middle {
		middle[k].Mul(middle[k], big.NewRat(1, 2))
	}
	truth := massTruth{area: new(big.Float).SetPrec(200), faces: new(big.Float).SetPrec(200), sixfold: new(big.Rat)}
	size := new(big.Float).SetPrec(200)
	moment := rat3{new(big.Rat), new(big.Rat), new(big.Rat)}
	for t := 0; t < len(m.Indices); t += 3 {
		p, q, r := points[m.Indices[t]], points[m.Indices[t+1]], points[m.Indices[t+2]]
		ab, ac := ratOp((*big.Rat).Sub, q, p), ratOp((*big.Rat).Sub, r, p)
		normal := ratCross(ab, ac)
		truth.area.Add(truth.area, ratRoot(ratDot(normal, normal)))
		faces := new(big.Float).SetPrec(200).Mul(ratRoot(ratDot(ab, ab)), ratRoot(ratDot(ac, ac)))
		truth.faces.Add(truth.faces, faces)
		a := ratOp((*big.Rat).Sub, p, middle)
		size.Add(size, faces.Mul(faces, ratRoot(ratDot(a, a))))
		sixfold := ratDot(p, ratCross(q, r))
		truth.sixfold.Add(truth.sixfold, sixfold)
		corners := ratOp((*big.Rat).Add, ratOp((*big.Rat).Add, p, q), r)
		for k := range moment {
			moment[k].Add(moment[k], corners[k].Mul(corners[k], sixfold))
		}
	}
	truth.size, _ = size.Float64()
	for k := range low {
		side, _ := new(big.Rat).Sub(high[k], low[k]).Float64()
		truth.reach = max(truth.reach, side)
	}
	if truth.sixfold.Sign() != 0 {
		four := new(big.Rat).Mul(truth.sixfold, big.NewRat(4, 1))
		for k := range moment {
			truth.centroid[k] = moment[k].Quo(moment[k], four)
		}
	}
	return truth
}

// massDriver prints the area, the volume and the centroid, if any, of each
// mesh it reads.
const massDriver = `module driver
import "std/io"
import "std/mass"
import "std/scene"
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

func put(s: edit[str.String], x: f64) { s.push_f64(x); s.push_str(" ") }

func one(buf: view[]u8, pos: edit[usize], s: edit[str.String]) {
    var vertices: [258]scene.Vertex = zero()
    var indices: [1536]u32 = zero()
    n := usize(number(buf, pos))
    m := usize(number(buf, pos))
    for i in 0usize..n {
        x := f32(number(buf, pos))
        y := f32(number(buf, pos))
        z := f32(number(buf, pos))
        vertices[i].position = scene.xyz(x, y, z)
    }
    for i in 0usize..m { indices[i] = u32(number(buf, pos)) }
    match mass.measure(vertices[0usize:n], indices[0usize:m]) {
        Ok(r) => {
            put(s, r.area)
            put(s, r.volume)
            match r.centroid {
                Some(c) => {
                    put(s, c.x)
                    put(s, c.y)
                    put(s, c.z)
                }
                None => { }
            }
        }
        Err(e) => trap()
    }
    s.push_str("\n")
}

func main() -> i32 {
    match io.read_stdin() {
        Ok(input) => {
            pos := 0usize
            count := usize(number(input.as_view(), pos))
            s := str.String.new()
            for i in 0usize..count { one(input.as_view(), pos, s) }
            print_str(s.as_view())
        }
        Err(e) => return 1i32
    }
    return 0i32
}
`

// massResults runs the native driver. A result has 5 numbers, or 2 if there
// is no centroid.
func massResults(t *testing.T, cases []*massCase) [][]float64 {
	t.Helper()
	if !native.Available() {
		t.Skip("clang not available")
	}
	var input strings.Builder
	fmt.Fprintln(&input, len(cases))
	for _, m := range cases {
		fmt.Fprintln(&input, len(m.Positions), len(m.Indices))
		for _, p := range m.Positions {
			fmt.Fprintln(&input, float64(p[0]), float64(p[1]), float64(p[2]))
		}
		for _, i := range m.Indices {
			fmt.Fprintln(&input, i)
		}
	}
	bin := filepath.Join(t.TempDir(), "mass-oracle")
	ds, err := native.Build([]*source.File{{Name: "driver.kern", Bytes: []byte(massDriver)}}, bin, native.Options{Opt: "release"})
	if err != nil || len(ds) != 0 {
		t.Fatalf("build: %v\n%s", err, render(ds))
	}
	cmd := exec.CommandContext(t.Context(), bin)
	cmd.Stdin = strings.NewReader(input.String())
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("driver: %v\n%s", err, stderr.String())
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != len(cases) {
		t.Fatalf("%d results for %d meshes", len(lines), len(cases))
	}
	results := make([][]float64, len(lines))
	for i, line := range lines {
		for _, field := range strings.Fields(line) {
			results[i] = append(results[i], parseOracleFloat(t, field, "mass result"))
		}
		if n := len(results[i]); n != 2 && n != 5 {
			t.Fatalf("mesh %d: %d numbers in %q", i, n, line)
		}
	}
	return results
}

// TestMassOracle compares random closed meshes with exact arithmetic.
func TestMassOracle(t *testing.T) {
	rng := rand.New(rand.NewSource(20270101))
	cases := make([]*massCase, 400)
	for i := range cases {
		cases[i] = randomMass(rng)
	}
	const cutoff = 0x1p-40
	var seen struct{ none, thin, negative int }
	var worst struct{ area, volume, centroid float64 }
	for i, got := range massResults(t, cases) {
		want := exactMass(cases[i])
		// Errors are in units of 2^-53 of the sums that bound them.
		gap := new(big.Float).SetPrec(200).Sub(big.NewFloat(2*got[0]), want.area)
		ratio, _ := gap.Abs(gap).Quo(gap, want.faces).Float64()
		worst.area = max(worst.area, ratio*0x1p53)

		sixfold, _ := want.sixfold.Float64()
		share := math.Abs(sixfold) / want.size
		if len(got) == 2 {
			seen.none++
			if got[1] != 0 || share > cutoff*1.01 {
				t.Errorf("mesh %d: no centroid and volume %v, want %v, %v of the size", i, got[1], sixfold/6, share)
			}
			continue
		}
		if got[1] == 0 || share < cutoff*0.99 {
			t.Errorf("mesh %d: volume %v with a centroid, want none at %v of the size", i, got[1], share)
			continue
		}
		if share < 0x1p-30 {
			seen.thin++
		}
		if got[1] < 0 {
			seen.negative++
		}
		miss := new(big.Rat).SetFloat64(got[1])
		miss.Sub(miss.Mul(miss, big.NewRat(6, 1)), want.sixfold)
		x, _ := miss.Float64()
		worst.volume = max(worst.volume, math.Abs(x)/want.size*0x1p53)
		for k, c := range got[2:] {
			miss := new(big.Rat).SetFloat64(c)
			x, _ := miss.Sub(miss, want.centroid[k]).Float64()
			// Far away, the last bit of the centroid can be the larger part.
			worst.centroid = max(worst.centroid, math.Abs(x)/(want.reach/share+math.Abs(c))*0x1p53)
		}
	}
	t.Logf("%+v, worst errors %+v", seen, worst)
	if worst.area > 3 || worst.volume > 3 || worst.centroid > 3 {
		t.Errorf("worst errors %+v, want at most 3", worst)
	}
	if seen.none < 10 || seen.thin < 10 || seen.negative < 50 {
		t.Errorf("too few special meshes: %+v", seen)
	}
}

const massLibrary = `module lib
import "std/mass"
import "std/scene"

contract { requires "vertices addresses n vertices, indices addresses m u32s, out addresses 5 f64s, all aligned and apart" }
func run(vertices: RawPtr[scene.Vertex], n: usize, indices: RawPtr[u32], m: usize, out_: RawPtr[f64]) -> u32 {
    unsafe {
        with v := ptr_view_seq(vertices, n) {
            with i := ptr_view_seq(indices, m) {
                with o := ptr_edit_seq(out_, 5usize) {
                    match mass.measure(v, i) {
                        Ok(r) => {
                            o[0usize] = r.area
                            o[1usize] = r.volume
                            match r.centroid {
                                Some(c) => {
                                    o[2usize] = c.x
                                    o[3usize] = c.y
                                    o[4usize] = c.z
                                    return 5u32
                                }
                                None => return 2u32
                            }
                        }
                        Err(e) => return 0u32
                    }
                }
            }
        }
    }
}
extern "C" func mass_measure(vertices: RawPtr[scene.Vertex], n: usize, indices: RawPtr[u32], m: usize, out_: RawPtr[f64]) -> u32 {
    return run(vertices, n, indices, m, out_)
}
`

// The result is the count of numbers written, or 0 for an error.
const massHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";

const cases = %s, want = %s;
const [path, arch] = process.argv.slice(1), word = arch === "wasm64" ? BigInt : Number;
const lib = openLibrary(new WebAssembly.Module(readFileSync(path)), {mass_measure: Array(5).fill("usize")}, arch, {mass_measure: "u32"});
// results, vertices, indices, end
const at = [0, 40, 40 + 24 * 258, 40 + 24 * 258 + 4 * 1536];
const base = lib.reserve(at[3]), mem = lib.view(base, at[3]);
const data = new DataView(mem.buffer, mem.byteOffset, at[3]);
const p = i => base + word(at[i]);
function measure(positions, indices) {
  positions.forEach((v, i) => v.forEach((x, k) => data.setFloat32(at[1] + 24 * i + 4 * k, x, true)));
  indices.forEach((x, i) => data.setUint32(at[2] + 4 * i, x, true));
  const n = lib.call("mass_measure", p(1), word(positions.length), p(2), word(indices.length), p(0));
  return Array.from({length: n}, (_, i) => data.getFloat64(8 * i, true));
}
// The same bits as native code.
cases.forEach((c, k) => assert.deepEqual(measure(c.Positions, c.Indices), want[k], "mesh " + k));

const corner = [[0, 0, 0], [1, 0, 0], [0, 1, 0], [0, 0, 1]], sides = [0, 2, 1, 0, 1, 3, 0, 3, 2, 1, 2, 3];
assert.deepEqual(measure(corner, sides).slice(1), [1 / 6, 0.25, 0.25, 0.25]);
assert.deepEqual(measure(corner, []), [0, 0]);
assert.deepEqual(measure(corner, [0, 1, 2]), [0.5, 0]);
assert.deepEqual(measure(corner, [0, 1]), []);
assert.deepEqual(measure(corner, [0, 1, 4]), []);
for (const x of [NaN, Infinity, -Infinity]) assert.deepEqual(measure([...corner, [0, x, 0]], sides), []);
`

// TestMassWasm requires wasm32 and wasm64 builds to give exactly the
// results of native code, which TestMassOracle checks.
func TestMassWasm(t *testing.T) {
	rng := rand.New(rand.NewSource(32))
	cases := make([]*massCase, 40)
	for i := range cases {
		cases[i] = randomMass(rng)
	}
	data, err := json.Marshal(cases)
	if err != nil {
		t.Fatal(err)
	}
	want, err := json.Marshal(massResults(t, cases))
	if err != nil {
		t.Fatal(err)
	}
	testWasmStdLibrary(t, massLibrary, fmt.Sprintf(massHost, data, want))
}

// TestMassFreestanding fails if std/mass gains a hosted dependency.
func TestMassFreestanding(t *testing.T) {
	_, write, run := selfhostJSONProject(t)
	write("lib.kern", massLibrary)
	write("kern.mod", `{"entry":"lib.kern","env":"freestanding"}`)
	for _, level := range []string{"debug", "release"} {
		run(0, new(any), "check", "--env=freestanding", "--opt="+level)
	}
}
