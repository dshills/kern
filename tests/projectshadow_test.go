package tests

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"math/big"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dshills/kern/compiler/backend/native"
	"github.com/dshills/kern/compiler/source"
)

// TestProjectShadowDocsExamples runs every fenced Kern example in
// docs/projectshadow.md and compares it with the output shown after it.
func TestProjectShadowDocsExamples(t *testing.T) {
	if !native.Available() {
		t.Skip("clang not available")
	}
	doc, err := os.ReadFile("../docs/projectshadow.md")
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(string(doc), "\n```kern\n")
	if len(parts) < 2 {
		t.Fatal("docs/projectshadow.md has no fenced Kern examples")
	}
	for i, part := range parts[1:] {
		code, rest, ok := strings.Cut(part, "\n```\n")
		if !ok {
			t.Fatalf("example %d is not closed", i+1)
		}
		want, _, ok := strings.Cut(strings.TrimPrefix(rest, "\n```text\n"), "```\n")
		if !ok {
			t.Fatalf("example %d has no output", i+1)
		}
		if got := runProjectShadow(t, code+"\n", ""); got != want {
			t.Errorf("example %d printed %q, want %q", i+1, got, want)
		}
	}
}

// TestProjectShadowSelfhostFixtures runs the fixtures through the self-hosted
// compiler. The ordinary fixture harness covers the Go one.
func TestProjectShadowSelfhostFixtures(t *testing.T) {
	bin := frontBinary(t)
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"projectshadow_shapes", "projectshadow_rays"} {
		want, err := os.ReadFile(filepath.Join("run", name+".out"))
		if err != nil {
			t.Fatal(err)
		}
		for _, opt := range []string{"debug", "release"} {
			t.Run(name+"/"+opt, func(t *testing.T) {
				t.Parallel()
				ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
				defer cancel()
				exe := filepath.Join(t.TempDir(), name)
				build := exec.CommandContext(ctx, bin, "build", "--human", "--opt="+opt, "-o", exe, filepath.Join(root, "tests", "run", name+".kern"))
				build.Env = append(os.Environ(), "KERN_ROOT="+root)
				if out, err := build.CombinedOutput(); err != nil {
					t.Fatalf("build: %v\n%s", err, out)
				}
				out, err := exec.CommandContext(ctx, exe).CombinedOutput()
				if err != nil {
					t.Fatalf("run: %v\n%s", err, out)
				}
				if !bytes.Equal(out, want) {
					t.Fatalf("got:\n%s\nwant:\n%s", out, want)
				}
			})
		}
	}
}

// projectShadowLibrary throws one random polygon on another and folds the
// result into a checksum, so a target that rounded anything
// differently would show.
const projectShadowLibrary = `module lib
import "std/geometry"
import "std/projectshadow"

func random(state: edit[u32]) -> f64 {
    state = wrapping_add(wrapping_mul(state, 1664525u32), 1013904223u32)
    return f64(state >> 8u32) / 8388608.0f64 - 1.0f64
}

func vector(state: edit[u32]) -> geometry.Vec3 {
    x := random(state)
    y := random(state)
    z := random(state)
    return geometry.vec3(x, y, z)
}

func quad(state: edit[u32], middle: geometry.Vec3) -> [4]geometry.Vec3 {
    a := vector(state)
    b := vector(state)
    return [middle.add(a), middle.add(b), middle.subtract(a), middle.subtract(b)]
}

// fold takes in x down to 2^-88. Multiplying by a power of two and taking
// off the whole part are exact.
func fold(hash: u32, x: f64) -> u32 {
    k := 1099511627776.0f64 // 2^40
    sum := hash
    part := x * 256.0f64
    for i in 0usize..3usize {
        whole := i64(part)
        part = (part - f64(whole)) * k
        sum = wrapping_mul(sum ^ u32(whole & 4294967295i64), 16777619u32)
        sum = wrapping_mul(sum ^ u32((whole >> 32u32) & 4294967295i64), 16777619u32)
    }
    return sum
}

extern "C" func shadow_digest(seed: u32, clearance: f64) -> u32 {
    state := seed
    light := vector(state)
    middle := vector(state)
    receiver := quad(state, middle)
    caster := quad(state, receiver[0usize].add(light))
    var results: [9]geometry.Vec3 = zero()
    var work: [22]geometry.Vec3 = zero()
    match projectshadow.shadow_into(caster, receiver, light, clearance, results, work) {
        Ok(s) => {
            hash := fold(fold(2166136261u32 ^ u32(s.count), s.area), s.share)
            for p in results[0usize:s.count] { hash = fold(fold(fold(hash, p.x), p.y), p.z) }
            return hash
        }
        Err(e) => return 0u32
    }
}
`

const projectShadowHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";

const [path, arch] = process.argv.slice(1);
const lib = openLibrary(
  new WebAssembly.Module(readFileSync(path)),
  {shadow_digest: ["u32", "f64"]},
  arch,
  {shadow_digest: "u32"},
);
for (const [seed, clearance, want] of %s) {
  assert.equal(lib.call("shadow_digest", seed, clearance), want, "seed " + seed + " clearance " + clearance);
}
`

// TestProjectShadowWasm requires the same results from wasm as from a native
// build.
func TestProjectShadowWasm(t *testing.T) {
	if !native.Available() {
		t.Skip("clang not available")
	}
	var calls, pairs strings.Builder
	var inputs []string
	for seed := 1; seed <= 100; seed++ {
		for _, clearance := range []string{"0.0", "0.25"} {
			fmt.Fprintf(&calls, "    print_u64(u64(shadow_digest(%du32, %sf64)))\n    println()\n", seed, clearance)
			inputs = append(inputs, fmt.Sprintf("%d, %s", seed, clearance))
		}
	}
	lines := strings.Fields(runProjectShadow(t, projectShadowLibrary+"\nfunc main() -> i32 {\n"+calls.String()+"    return 0i32\n}\n", ""))
	if len(lines) != len(inputs) {
		t.Fatalf("%d digests, want %d", len(lines), len(inputs))
	}
	distinct := map[string]bool{}
	for i, line := range lines {
		if line == "0" {
			t.Fatalf("%s was rejected", inputs[i])
		}
		distinct[line] = true
		fmt.Fprintf(&pairs, "[%s, %s],", inputs[i], line)
	}
	if len(distinct) < len(lines)/2 {
		t.Fatalf("only %d distinct digests of %d", len(distinct), len(lines))
	}
	testWasmStdLibrary(t, projectShadowLibrary, fmt.Sprintf(projectShadowHost, "["+pairs.String()+"]"))
}

// TestProjectShadowFreestandingCheck fails if the module gains a hosted
// dependency.
func TestProjectShadowFreestandingCheck(t *testing.T) {
	_, write, run := selfhostJSONProject(t)
	write("lib.kern", projectShadowLibrary)
	write("kern.mod", `{"entry":"lib.kern","env":"freestanding"}`)
	run(0, new(any), "check", "--env=freestanding")
}

func runProjectShadow(t *testing.T, program, input string) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "projectshadow-program")
	ds, err := native.Build([]*source.File{{Name: "driver.kern", Bytes: []byte(program)}}, bin, native.Options{Opt: "release"})
	if err != nil || len(ds) != 0 {
		t.Fatalf("build: %v\n%s", err, render(ds))
	}
	cmd := exec.CommandContext(t.Context(), bin)
	cmd.Stdin = strings.NewReader(input)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("driver: %v\n%s", err, stderr.String())
	}
	return string(out)
}

// projectShadowDriver prints the shadow for each case of its input.
const projectShadowDriver = `module driver
import "std/geometry"
import "std/io"
import "std/projectshadow"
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

func point(buf: view[]u8, pos: edit[usize]) -> geometry.Vec3 {
    x := number(buf, pos)
    y := number(buf, pos)
    z := number(buf, pos)
    return geometry.vec3(x, y, z)
}

func put(x: f64) {
    s := str.String.new()
    s.push_f64(x)
    s.push_str(" ")
    print_str(s.as_view())
}

func main() -> i32 {
    var input: Vec[u8] = Vec[u8].new()
    match io.read_stdin() {
        Ok(b) => input = b
        Err(e) => return 2i32
    }
    pos := 0usize
    cases := usize(number(input.as_view(), pos))
    for c in 0usize..cases {
        var caster: [16]geometry.Vec3 = zero()
        var receiver: [16]geometry.Vec3 = zero()
        var results: [33]geometry.Vec3 = zero()
        var work: [82]geometry.Vec3 = zero()
        n := usize(number(input.as_view(), pos))
        m := usize(number(input.as_view(), pos))
        light := point(input.as_view(), pos)
        for i in 0usize..n { caster[i] = point(input.as_view(), pos) }
        for i in 0usize..m { receiver[i] = point(input.as_view(), pos) }
        r := projectshadow.shadow_into(caster[0usize:n], receiver[0usize:m], light, 0.0f64, results[0usize:n + m + 1usize], work[0usize:2usize * n + 3usize * m + 2usize])
        match r {
            Ok(s) => {
                put(s.area)
                put(s.share)
                for p in results[0usize:s.count] {
                    put(p.x)
                    put(p.y)
                    put(p.z)
                }
            }
            Err(e) => match e {
                Parallel => print_str("parallel")
                _ => print_str("error")
            }
        }
        println()
    }
    return 0i32
}
`

// An exact oracle. Polygons have integer corners, in planes through an
// integer point along two integer directions, and the shadow is found with
// rational numbers as a convex hull of candidate corners. No polygon is
// clipped.

type shadowInts [3]int64

func (a shadowInts) plus(b shadowInts, k int64) shadowInts {
	return shadowInts{a[0] + k*b[0], a[1] + k*b[1], a[2] + k*b[2]}
}
func (a shadowInts) dot(b shadowInts) int64 { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }
func (a shadowInts) cross(b shadowInts) shadowInts {
	return shadowInts{a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]}
}

func randomShadowInts(rng *rand.Rand, reach int) shadowInts {
	var v shadowInts
	for i := range v {
		v[i] = int64(rng.Intn(2*reach+1) - reach)
	}
	return v
}

// shadowPoint is a point of a plane, along its two directions.
type shadowPoint [2]*big.Rat

func shadowSub(a, b *big.Rat) *big.Rat { return new(big.Rat).Sub(a, b) }
func shadowMul(a, b *big.Rat) *big.Rat { return new(big.Rat).Mul(a, b) }

// shadowTurn is twice the signed area of abc.
func shadowTurn(a, b, c shadowPoint) *big.Rat {
	return shadowSub(shadowMul(shadowSub(b[0], a[0]), shadowSub(c[1], a[1])), shadowMul(shadowSub(b[1], a[1]), shadowSub(c[0], a[0])))
}

// shadowHull is the convex hull, counter-clockwise, without corners along its
// edges.
func shadowHull(points []shadowPoint) []shadowPoint {
	p := append([]shadowPoint(nil), points...)
	sort.Slice(p, func(i, j int) bool {
		if c := p[i][0].Cmp(p[j][0]); c != 0 {
			return c < 0
		}
		return p[i][1].Cmp(p[j][1]) < 0
	})
	half := func(next func(int) shadowPoint) []shadowPoint {
		var h []shadowPoint
		for i := range p {
			for len(h) > 1 && shadowTurn(h[len(h)-2], h[len(h)-1], next(i)).Sign() <= 0 {
				h = h[:len(h)-1]
			}
			h = append(h, next(i))
		}
		return h[:len(h)-1]
	}
	if len(p) < 3 {
		return nil
	}
	hull := append(half(func(i int) shadowPoint { return p[i] }), half(func(i int) shadowPoint { return p[len(p)-1-i] })...)
	if len(hull) < 3 {
		return nil
	}
	return hull
}

func shadowArea(p []shadowPoint) *big.Rat {
	sum := new(big.Rat)
	for i := 2; i < len(p); i++ {
		sum.Add(sum, shadowTurn(p[0], p[i-1], p[i]))
	}
	return sum
}

func shadowInside(q shadowPoint, p []shadowPoint) bool {
	for i := range p {
		if shadowTurn(p[i], p[(i+1)%len(p)], q).Sign() < 0 {
			return false
		}
	}
	return true
}

// shadowOverlap is the common part of two counter-clockwise convex polygons.
// Its corners are corners of one inside the other, or crossings of edges.
func shadowOverlap(p, q []shadowPoint) []shadowPoint {
	var found []shadowPoint
	for _, a := range p {
		if shadowInside(a, q) {
			found = append(found, a)
		}
	}
	for _, a := range q {
		if shadowInside(a, p) {
			found = append(found, a)
		}
	}
	for i := range p {
		a, b := p[i], p[(i+1)%len(p)]
		for j := range q {
			c, d := q[j], q[(j+1)%len(q)]
			s, e := shadowTurn(c, d, a), shadowTurn(c, d, b)
			if s.Sign()*e.Sign() >= 0 || shadowTurn(a, b, c).Sign()*shadowTurn(a, b, d).Sign() > 0 {
				continue
			}
			k := new(big.Rat).Quo(s, shadowSub(s, e))
			var x shadowPoint
			for l := range x {
				x[l] = new(big.Rat).Add(a[l], shadowMul(k, shadowSub(b[l], a[l])))
			}
			found = append(found, x)
		}
	}
	return shadowHull(found)
}

// shadowPolygon is a convex polygon with integer corners origin + a*u + b*v.
type shadowPolygon struct {
	origin, u, v shadowInts
	flat         []shadowPoint
	corners      []shadowInts
}

func randomShadowPolygon(rng *rand.Rand, origin shadowInts) shadowPolygon {
	for {
		p := shadowPolygon{origin: origin, u: randomShadowInts(rng, 3), v: randomShadowInts(rng, 3)}
		if n := p.u.cross(p.v); n.dot(n) == 0 {
			continue
		}
		var points []shadowPoint
		for range 3 + rng.Intn(8) {
			points = append(points, shadowPoint{big.NewRat(int64(rng.Intn(13)-6), 1), big.NewRat(int64(rng.Intn(13)-6), 1)})
		}
		p.flat = shadowHull(points)
		if p.flat == nil {
			continue
		}
		for _, q := range p.flat {
			p.corners = append(p.corners, origin.plus(p.u, q[0].Num().Int64()).plus(p.v, q[1].Num().Int64()))
		}
		return p
	}
}

// wantShadow is the shadow of caster in the plane coordinates of receiver,
// with light to a side of it.
func wantShadow(caster, receiver shadowPolygon, light shadowInts) []shadowPoint {
	n := receiver.u.cross(receiver.v)
	facing := n.dot(light)
	if facing < 0 {
		n, facing = n.plus(n, -2), -facing
	}
	// along gives coordinates of a point less its height, for a true normal
	// of either sign.
	along := func(p [3]*big.Rat) shadowPoint {
		size := n.dot(n)
		m := receiver.u.cross(receiver.v)
		var q shadowPoint
		for k, side := range []shadowInts{receiver.v.cross(m), m.cross(receiver.u)} {
			sum := new(big.Rat)
			for i := range side {
				sum.Add(sum, shadowMul(shadowSub(p[i], big.NewRat(receiver.origin[i], 1)), big.NewRat(side[i], size)))
			}
			q[k] = sum
		}
		return q
	}
	slide := func(p [3]*big.Rat, height *big.Rat) shadowPoint {
		k := shadowMul(height, big.NewRat(1, facing))
		var q [3]*big.Rat
		for i := range q {
			q[i] = shadowSub(p[i], shadowMul(k, big.NewRat(light[i], 1)))
		}
		return along(q)
	}
	var points []shadowPoint
	high := false
	for i, a := range caster.corners {
		b := caster.corners[(i+1)%len(caster.corners)]
		ha, hb := a.plus(receiver.origin, -1).dot(n), b.plus(receiver.origin, -1).dot(n)
		high = high || ha > 0
		var p [3]*big.Rat
		if ha >= 0 {
			for l := range p {
				p[l] = big.NewRat(a[l], 1)
			}
			points = append(points, slide(p, big.NewRat(ha, 1)))
		}
		if ha*hb < 0 {
			for l := range p {
				p[l] = new(big.Rat).Add(big.NewRat(a[l], 1), big.NewRat(ha*(b[l]-a[l]), ha-hb))
			}
			points = append(points, slide(p, new(big.Rat)))
		}
	}
	if !high {
		return nil
	}
	shadow := shadowHull(points)
	if shadow == nil {
		return nil
	}
	return shadowOverlap(shadow, receiver.flat)
}

// TestProjectShadowOracle compares shadows of random polygons in random
// planes with the exact ones: their area, share, winding and every corner.
func TestProjectShadowOracle(t *testing.T) {
	if !native.Available() {
		t.Skip("clang not available")
	}
	rng := rand.New(rand.NewSource(20261231))
	const cases = 4000
	type problem struct {
		caster, receiver shadowPolygon
		light            shadowInts
		reversed         bool
	}
	var input strings.Builder
	var problems []problem
	fmt.Fprintln(&input, cases)
	for range cases {
		var p problem
		for p.light == (shadowInts{}) {
			p.light = randomShadowInts(rng, 4)
		}
		base := randomShadowInts(rng, 1000)
		p.receiver = randomShadowPolygon(rng, base)
		p.caster = randomShadowPolygon(rng, base.plus(randomShadowInts(rng, 6), 1).plus(p.light, int64(rng.Intn(4))))
		p.reversed = rng.Intn(2) == 0
		fmt.Fprintln(&input, len(p.caster.corners), len(p.receiver.corners))
		fmt.Fprintln(&input, p.light[0], p.light[1], p.light[2])
		write := func(corners []shadowInts, reversed bool) {
			for i := range corners {
				c := corners[i]
				if reversed {
					c = corners[len(corners)-1-i]
				}
				fmt.Fprintln(&input, c[0], c[1], c[2])
			}
		}
		write(p.caster.corners, rng.Intn(2) == 0)
		write(p.receiver.corners, p.reversed)
		problems = append(problems, p)
	}
	lines := strings.Split(strings.TrimSuffix(runProjectShadow(t, projectShadowDriver, input.String()), "\n"), "\n")
	if len(lines) != cases {
		t.Fatalf("%d results, want %d", len(lines), cases)
	}
	parallel, empty, whole, partial, most := 0, 0, 0, 0, 0
	for i, p := range problems {
		fail := func(format string, args ...any) {
			t.Helper()
			t.Fatalf("case %d: %s\ncaster %v\nreceiver %v reversed %v\nlight %v\ngot %s", i, fmt.Sprintf(format, args...), p.caster.corners, p.receiver.corners, p.reversed, p.light, lines[i])
		}
		n := p.receiver.u.cross(p.receiver.v)
		if n.dot(p.light) == 0 {
			parallel++
			if lines[i] != "parallel" {
				fail("the light is along the receiver")
			}
			continue
		}
		var got []float64
		for _, f := range strings.Fields(lines[i]) {
			x, err := strconv.ParseFloat(f, 64)
			if err != nil || math.IsNaN(x) || math.IsInf(x, 0) {
				fail("%q is not a finite number", f)
			}
			got = append(got, x)
		}
		want := wantShadow(p.caster, p.receiver, p.light)
		if want == nil {
			empty++
			if len(got) != 2 || got[0] != 0 || got[1] != 0 {
				fail("there is no shadow")
			}
			continue
		}
		share, _ := new(big.Rat).Quo(shadowArea(want), shadowArea(p.receiver.flat)).Float64()
		if share == 1 {
			whole++
		} else {
			partial++
		}
		if len(got) < 11 {
			fail("the share is %v", share)
		}
		area, _ := shadowArea(want).Float64()
		size := math.Sqrt(float64(n.dot(n)))
		area *= size / 2
		if math.Abs(got[1]-share) > 1e-10 || math.Abs(got[0]-area) > 1e-10*(1+area) {
			fail("want area %v and share %v", area, share)
		}
		var corners []meshVec
		for k := 2; k < len(got); k += 3 {
			corners = append(corners, meshVec{got[k], got[k+1], got[k+2]})
		}
		most = max(most, len(corners))
		if len(corners) > len(p.caster.corners)+len(p.receiver.corners)+1 {
			fail("too many corners")
		}
		// The corners span the area, the same way round as the receiver,
		// and every true corner is among them.
		var twice meshVec
		for k := 2; k < len(corners); k++ {
			twice = twice.plus(corners[k-1].plus(corners[0], -1).cross(corners[k].plus(corners[0], -1)), 1)
		}
		signed := twice.dot(meshVec{float64(n[0]), float64(n[1]), float64(n[2])}) / size / 2
		if p.reversed {
			signed = -signed
		}
		if math.Abs(signed-area) > 1e-8*(1+area) {
			fail("the corners span %v, want %v", signed, area)
		}
		for _, q := range want {
			a, _ := q[0].Float64()
			b, _ := q[1].Float64()
			var at meshVec
			for l := range at {
				at[l] = float64(p.receiver.origin[l]) + a*float64(p.receiver.u[l]) + b*float64(p.receiver.v[l])
			}
			least := math.Inf(1)
			for _, c := range corners {
				d := c.plus(at, -1)
				least = min(least, math.Sqrt(d.dot(d)))
			}
			if least > 1e-8 {
				fail("corner %v is off by %v", at, least)
			}
		}
	}
	t.Logf("%d partial, %d whole, %d empty, %d parallel, at most %d corners", partial, whole, empty, parallel, most)
	if partial < cases/4 || whole < 20 || empty < cases/20 || parallel < 20 || most < 8 {
		t.Error("the cases are too much alike")
	}
}
