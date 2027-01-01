package tests

import (
	"context"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dshills/kern/compiler/backend/native"
)

// lodView is a lodCase with a near plane and an image around the axis.
type lodView struct {
	lodCase
	near, width, height float64
}

// shows tells whether the image shows a direction in perspective, or a point
// in an orthographic view.
func (v lodView) shows(p icoPoint) bool {
	if v.perspective && p[2] >= 0 {
		return false
	}
	at := v.project(p)
	return math.Abs(at[0]) <= v.width/2 && math.Abs(at[1]) <= v.height/2
}

// outward is the unit vector across the line of sight that leads away from the
// axis, also for a center behind the camera.
func (v lodView) outward() (outward, sight icoPoint) {
	outward, sight = v.away()
	if v.perspective && v.center[2] > 0 {
		outward = outward.scaled(-1)
	}
	return outward, sight
}

// corner is the angle from the axis to a corner of the image.
func (v lodView) corner() float64 { return math.Atan(math.Hypot(v.width, v.height) / 2 / v.scale) }

func (v lodView) gap() float64 { return v.center.length() - v.radius }

// lodDirection is a unit vector at an angle from the view's axis.
func lodDirection(angle, turn float64) icoPoint {
	sin, cos := math.Sincos(angle)
	return icoPoint{sin * math.Cos(turn), sin * math.Sin(turn), -cos}
}

const lodViewDriver = `module driver
import "std/geometry"
import "std/lod"

func put(e: f64) {
    if e > 1000000.0f64 { print_str("inf ") } else {
        print_u64(u64(e * 1099511627776.0f64))
        print_str(" ")
    }
}

func show(perspective: bool, scale: f64, near: f64, width: f64, height: f64, x: f64, y: f64, z: f64, radius: f64) -> Result[(), lod.Error] {
    center := geometry.vec3(x, y, z)
    camera := lod.Camera { perspective: perspective, scale: scale, near: near }
    image := lod.Image { camera: camera, width: width, height: height }
    for level in 0u32..14u32 { put(lod.error(camera, center, radius, level)?) }
    for level in 0u32..14u32 { put(lod.image_error(image, center, radius, level)?) }
    print_u64(u64(lod.image_choose(image, center, radius, lod.Limits { tolerance: 0.5f64, least: 0u32, most: 13u32 })?))
    println()
    return Ok(())
}

func all() -> Result[(), lod.Error] {
    views := [
%s    ]
    for v in views { show(v[0usize] == 1.0f64, v[1usize], v[2usize], v[3usize], v[4usize], v[5usize], v[6usize], v[7usize], v[8usize])? }
    return Ok(())
}

func main() -> i32 {
    match all() {
        Ok(x) => return 0i32
        Err(e) => return 1i32
    }
}
`

// lodBounds is what std/lod says of a view, at levels 0 to 13. Above a million
// pixels it is infinite.
type lodBounds struct{ whole, image [14]float64 }

const lodStep = 1.0 / (1 << 40) // the driver rounds down to this

func lodViewErrors(t *testing.T, views []lodView) []lodBounds {
	t.Helper()
	var rows strings.Builder
	for i, v := range views {
		if i > 0 {
			rows.WriteString(",\n")
		}
		if v.perspective {
			rows.WriteString("        [1.0f64")
		} else {
			rows.WriteString("        [0.0f64")
		}
		for _, x := range []float64{v.scale, v.near, v.width, v.height, v.center[0], v.center[1], v.center[2], v.radius} {
			s := strconv.FormatFloat(x, 'f', -1, 64)
			if !strings.Contains(s, ".") {
				s += ".0"
			}
			fmt.Fprintf(&rows, ", %sf64", s)
		}
		rows.WriteString("]")
	}
	rows.WriteString("\n")
	lines := strings.Split(strings.TrimSpace(runEdgesProgram(t, fmt.Sprintf(lodViewDriver, rows.String()), "")), "\n")
	if len(lines) != len(views) {
		t.Fatalf("%d lines, want %d", len(lines), len(views))
	}
	var all []lodBounds
	for i, line := range lines {
		fields := strings.Fields(line)
		if len(fields) != 29 {
			t.Fatalf("view %d: %q", i, line)
		}
		var b lodBounds
		for j, field := range fields[:28] {
			x, err := strconv.ParseFloat(field, 64)
			if err != nil {
				t.Fatal(err)
			}
			if j < 14 {
				b.whole[j] = x * lodStep
			} else {
				b.image[j-14] = x * lodStep
			}
		}
		first := 0
		for first < 13 && b.image[first] > 0.5 {
			first++
		}
		if fields[28] != strconv.Itoa(first) {
			t.Errorf("view %d: chose %s, want %d of %v", i, fields[28], first, b.image)
		}
		all = append(all, b)
	}
	return all
}

// wrong returns how far the worst wrong place in the image is from either
// outline, for a mesh turned from basis `from` to basis `to`. It looks along
// n arcs from the sphere's center, the first in the direction `start`.
//
// Parts of a close sphere can be beside the camera, so the outlines are
// compared as directions first: in a plane across the line of sight, where
// the sphere is a circle and the mesh the convex hull of its vertices.
func (v lodView) wrong(t *testing.T, vertices []icoPoint, from, to [3]icoPoint, start icoPoint, n int) float64 {
	_, sight := v.away()
	side := sight.cross(start)
	var points [][2]float64
	for _, x := range vertices {
		p := v.center
		for i := range from {
			p = p.plus(to[i].scaled(x.dot(from[i]) * v.radius))
		}
		if v.perspective {
			p = p.scaled(1 / p.dot(sight))
		} else {
			p = p.sub(v.center)
		}
		points = append(points, [2]float64{p.dot(start), p.dot(side)})
	}
	hull := lodHull(points)
	outer := v.radius
	if v.perspective {
		outer = math.Asin(v.radius / v.center.length())
	}
	worst := 0.0
	for i := range n {
		sin, cos := math.Sincos(2 * math.Pi * float64(i) / float64(n))
		across := start.scaled(cos).plus(side.scaled(sin))
		at := func(part float64) icoPoint {
			if v.perspective {
				s, c := math.Sincos(part)
				return sight.scaled(c).plus(across.scaled(s))
			}
			return v.center.plus(across.scaled(part))
		}
		inner := math.Inf(-1)
		for j, a := range hull {
			b := hull[(j+1)%len(hull)]
			// where the edge crosses the arc's line
			ha, hb := a[1]*cos-a[0]*sin, b[1]*cos-b[0]*sin
			if (ha < 0) == (hb < 0) {
				continue
			}
			k := ha / (ha - hb)
			inner = max(inner, (a[0]+k*(b[0]-a[0]))*cos+(a[1]+k*(b[1]-a[1]))*sin)
		}
		if v.perspective {
			inner = math.Atan(inner)
		}
		if inner <= 0 || inner > outer+1e-9 {
			t.Fatalf("view %+v: a mesh reaches %v of %v", v, inner, outer)
		}
		const steps = 8
		for j := range steps + 1 {
			p := at(inner + (outer-inner)*float64(j)/steps)
			if !v.shows(p) {
				continue
			}
			for _, end := range []icoPoint{at(inner), at(outer)} {
				if v.perspective && end[2] >= 0 {
					return math.Inf(1)
				}
				a, b := v.project(p), v.project(end)
				worst = max(worst, math.Hypot(a[0]-b[0], a[1]-b[1]))
			}
		}
	}
	return worst
}

// hole tells whether the near plane cuts the sphere where the image shows it:
// whether, along a ray of the image, the plane is between the places where the
// ray enters and leaves the sphere. It tries a grid, and the ray through the
// point of the plane's window that is closest to the center.
func (v lodView) hole() bool {
	reach := 1.0
	if v.perspective {
		reach = v.near
	}
	halfX, halfY := v.width/2/v.scale*reach, v.height/2/v.scale*reach
	try := func(x, y float64) bool {
		from, along := icoPoint{x, y, 0}, icoPoint{0, 0, -1}
		if v.perspective {
			from, along = icoPoint{}, icoPoint{x / v.near, y / v.near, -1}
		}
		// |from + t * along - center| = radius
		m := from.sub(v.center)
		a, b, c := along.dot(along), m.dot(along), m.dot(m)-v.radius*v.radius
		if b*b-a*c <= 0 {
			return false
		}
		root := math.Sqrt(b*b - a*c)
		return (-b-root)/a < v.near && v.near < (-b+root)/a
	}
	const grid = 16
	for i := range grid + 1 {
		for j := range grid + 1 {
			if try(halfX*(2*float64(i)/grid-1), halfY*(2*float64(j)/grid-1)) {
				return true
			}
		}
	}
	return try(min(max(v.center[0], -halfX), halfX), min(max(v.center[1], -halfY), halfY))
}

// lodShape is a level: every vertex once, and the plane of its deepest
// triangle.
type lodShape struct {
	vertices []icoPoint
	normal   icoPoint
	inner    float64
}

func lodShapes() []lodShape {
	var shapes []lodShape
	for _, mesh := range lodMeshes() {
		s := lodShape{inner: 1}
		seen := map[icoPoint]bool{}
		for _, f := range mesh {
			if n, d := lodPlane(f); d < s.inner {
				s.normal, s.inner = n, d
			}
			for _, p := range f {
				if !seen[p] {
					seen[p] = true
					s.vertices = append(s.vertices, p)
				}
			}
		}
		shapes = append(shapes, s)
	}
	return shapes
}

// worstTurn is the basis that puts the deepest triangle edge on at the outline,
// in a direction across the line of sight.
func (v lodView) worstTurn(s lodShape, across icoPoint) [3]icoPoint {
	_, sight := v.away()
	if v.perspective {
		k := s.inner * v.radius / v.center.length()
		across = across.scaled(math.Sqrt(1 - k*k)).sub(sight.scaled(k))
	}
	return lodFrame(across, 1)
}

// lodRandomView is a sphere near the camera: in front, beside or behind.
func lodRandomView(draw *rand.Rand, i int) lodView {
	v := lodView{near: 0.1, width: 400 + 1800*draw.Float64(), height: 400 + 1000*draw.Float64()}
	v.perspective = i%8 != 0
	v.radius = math.Exp(4*draw.Float64() - 2)
	if v.perspective {
		v.scale = v.height / 2 / math.Tan(0.3+0.5*draw.Float64())
		distance := v.radius + math.Exp(6*draw.Float64()-4)
		v.center = lodDirection(2.6*draw.Float64(), 2*math.Pi*draw.Float64()).scaled(distance)
	} else {
		v.scale = 20 + 200*draw.Float64()
		across := v.radius + v.width/v.scale/2
		v.center = icoPoint{across * (2*draw.Float64() - 1), across * (2*draw.Float64() - 1), -3 * v.radius * draw.Float64()}
	}
	return v
}

// TestLodImageOutlines turns whole meshes next to the camera and measures
// what is wrong in the image. Nothing may be farther off than image_error says.
// Most of these spheres have no finite error.
func TestLodImageOutlines(t *testing.T) {
	t.Parallel()
	if !native.Available() {
		t.Skip("clang not available")
	}
	draw := rand.New(rand.NewPCG(2027, 2))
	var views []lodView
	for i := 0; len(views) < 120; i++ {
		v := lodRandomView(draw, i)
		// Look only at those with an outline in the image and no hole.
		if v.hole() || v.perspective && v.gap() <= 0 {
			continue
		}
		away, sight := v.outward()
		up, visible := sight.cross(away), false
		for j := range 64 {
			sin, cos := math.Sincos(2 * math.Pi * float64(j) / 64)
			across := away.scaled(cos).plus(up.scaled(sin))
			if v.perspective {
				s := v.radius / v.center.length()
				visible = visible || v.shows(sight.scaled(math.Sqrt(1-s*s)).plus(across.scaled(s)))
			} else {
				visible = visible || v.shows(v.center.plus(across.scaled(v.radius)))
			}
		}
		if visible {
			views = append(views, v)
		}
	}
	shapes := lodShapes()
	measured, gained, cut, largest := 0, 0, 0, 0.0
	for i, b := range lodViewErrors(t, views) {
		v := views[i]
		away, sight := v.outward()
		up := sight.cross(away)
		for level, s := range shapes {
			bound := b.image[level]
			if math.IsInf(bound, 1) {
				continue
			}
			measured++
			if math.IsInf(b.whole[level], 1) {
				gained++
				if v.center[2]+v.radius > -v.near {
					cut++
				}
			}
			turn := 2 * math.Pi * draw.Float64()
			across := away.scaled(math.Cos(turn)).plus(up.scaled(math.Sin(turn)))
			for _, to := range [][3]icoPoint{
				lodFrame(icoPoint{draw.NormFloat64(), draw.NormFloat64(), draw.NormFloat64()}, turn),
				v.worstTurn(s, away),
				v.worstTurn(s, across),
			} {
				from := lodFrame(s.normal, 0)
				got := v.wrong(t, s.vertices, from, to, across, 120)
				if got > bound*(1+1e-9)+1e-9 {
					t.Errorf("view %+v level %d: off by %v, over %v", v, level, got, bound)
				}
				largest = max(largest, got/bound)
			}
		}
	}
	t.Logf("%d meshes, %d without a finite error, %d of them cut; the worst is %.3f of its bound", measured, gained, cut, largest)
	if measured < 400 || gained < 100 || cut < 50 {
		t.Errorf("only %d meshes measured, %d without a finite error, %d of them cut", measured, gained, cut)
	}
}

// TestLodImageTight puts the near side of a sphere into the corner of the
// image, with the deepest triangle there. That error must come close to the
// bound, so the bound is not just large.
func TestLodImageTight(t *testing.T) {
	t.Parallel()
	if !native.Available() {
		t.Skip("clang not available")
	}
	var views []lodView
	for _, size := range [][2]float64{{1920, 1080}, {800, 800}, {600, 1400}} {
		for _, scale := range []float64{500, 935, 2000} {
			for _, part := range []float64{0.05, 0.4, 0.8} {
				v := lodView{lodCase: lodCase{perspective: true, scale: scale, radius: 2}, near: 0.1, width: size[0], height: size[1]}
				angle := v.corner() + math.Asin(part) - 1e-7
				v.center = lodDirection(angle, math.Atan2(v.height, v.width)).scaled(v.radius / part)
				if v.hole() {
					t.Fatalf("view %+v has a hole", v)
				}
				views = append(views, v)
			}
		}
	}
	shapes := lodShapes()
	least, most := math.Inf(1), 0.0
	for i, b := range lodViewErrors(t, views) {
		v := views[i]
		away, _ := v.outward()
		inward := away.scaled(-1)
		for level := 2; level < len(shapes); level++ {
			s := shapes[level]
			got := v.wrong(t, s.vertices, lodFrame(s.normal, 0), v.worstTurn(s, inward), inward, 1) / b.image[level]
			if got > 1+1e-9 {
				t.Errorf("view %+v level %d: %v of the bound", v, level, got)
			}
			least, most = min(least, got), max(most, got)
		}
	}
	t.Logf("the corner is off by %.3f to %.3f of the bound", least, most)
	if least < 0.93 {
		t.Errorf("a corner is off by only %v of its bound", least)
	}
}

// TestLodImageNearPlane casts rays to find holes. No sphere with one may have
// a bound, and one that is clear of the window must have one. It also compares
// image_error with error, with finer levels and with larger images.
func TestLodImageNearPlane(t *testing.T) {
	t.Parallel()
	if !native.Available() {
		t.Skip("clang not available")
	}
	draw := rand.New(rand.NewPCG(2027, 3))
	var views []lodView
	for i := range 400 {
		v := lodRandomView(draw, i)
		if v.perspective && i%3 != 0 {
			// around the distance where holes appear, and into the sphere
			v.center = v.center.scaled((v.radius + 0.3*draw.Float64() - 0.05) / v.center.length())
		}
		larger := v
		larger.width *= 1 + draw.Float64()
		larger.height *= 1 + draw.Float64()
		views = append(views, v, larger)
	}
	bounds := lodViewErrors(t, views)
	holes, inside, clear, equal, behind := 0, 0, 0, 0, 0
	for i, v := range views {
		b := bounds[i]
		wider := v
		wider.radius *= 1.001
		switch {
		case v.center[2]-v.radius >= -v.near:
			behind++
			if b.image != [14]float64{} {
				t.Errorf("view %+v is behind the near plane: %v", v, b.image)
			}
		case v.hole():
			holes++
			if !math.IsInf(b.image[0], 1) || !math.IsInf(b.image[13], 1) {
				t.Errorf("view %+v has a hole, and bounds %v", v, b.image)
			}
		case v.perspective && v.gap() <= 0:
			inside++
			if !math.IsInf(b.image[13], 1) {
				t.Errorf("view %+v is around the camera, and has bounds %v", v, b.image)
			}
		case !wider.hole() && (!v.perspective || wider.gap() > 0):
			clear++
			if math.IsInf(b.image[8], 1) {
				t.Errorf("view %+v has no hole, and no bound", v)
			}
		}
		for level := range b.image {
			if b.image[level] > b.whole[level] {
				t.Errorf("view %+v level %d: %v in the image, %v in all", v, level, b.image[level], b.whole[level])
			}
			if level > 0 && b.image[level] > b.image[level-1] {
				t.Errorf("view %+v: level %d is worse than the one before: %v", v, level, b.image)
			}
			if i%2 == 1 && bounds[i-1].image[level] > b.image[level]*(1+1e-12)+lodStep {
				t.Errorf("view %+v level %d: %v, but %v in a smaller image", v, level, b.image[level], bounds[i-1].image[level])
			}
		}
		// all of the outline is in the circle through the corners
		if v.perspective && !math.IsInf(b.whole[0], 1) && b.whole[0] > 0 {
			edge := math.Acos(-v.center[2]/v.center.length()) + math.Asin(v.radius/v.center.length())
			if edge < v.corner() {
				equal++
				for level, e := range b.whole {
					if math.Abs(e-b.image[level]) > 1e-12*e+lodStep {
						t.Errorf("view %+v level %d: %v in the image, %v in all", v, level, b.image[level], e)
					}
				}
			}
		}
	}
	t.Logf("%d holes, %d around the camera, %d clear, %d behind, %d all in the image", holes, inside, clear, behind, equal)
	if holes < 50 || clear < 200 || behind < 5 || equal < 5 {
		t.Error("too few of some kind")
	}
}

// lodImageProgram prints one line for each thing that is as it should be.
const lodImageProgram = `module driver
import "std/geometry"
import "std/lod"
import "std/math"

const infinite: f64 = 1.0f64 / 0.0f64
const nan: f64 = infinite - infinite

func at(x: f64, y: f64, z: f64) -> geometry.Vec3 { return geometry.vec3(x, y, z) }

func say(label: view[]u8, ok: bool) { print_str(label); print_str(" "); print_bool(ok); println() }

func name(e: lod.Error) -> u32 {
    match e {
        Camera => return 101u32
        Sphere => return 102u32
        Levels => return 103u32
        Tolerance => return 104u32
    }
}

// a level, or above 100 an error
func code(r: Result[u32, lod.Error]) -> u32 {
    match r {
        Ok(level) => return level
        Err(e) => return name(e)
    }
}

func pixels(r: Result[f64, lod.Error]) -> f64 {
    match r {
        Ok(x) => return x
        Err(e) => return -f64(name(e))
    }
}

func image(camera: lod.Camera) -> lod.Image { return lod.Image { camera: camera, width: 1920.0f64, height: 1080.0f64 } }

func rejected() {
    camera := lod.perspective(935.0f64, 0.1f64)
    good := image(camera)
    c := at(0.0f64, 0.0f64, -9.0f64)
    limits := lod.Limits { tolerance: 0.5f64, least: 0u32, most: 6u32 }
    wrong := lod.Limits { tolerance: nan, least: 3u32, most: 14u32 }
    ok := true
    for size in [0.0f64, -1.0f64, nan, infinite] {
        for bad in [lod.Image { camera: camera, width: size, height: 9.0f64 }, lod.Image { camera: camera, width: 9.0f64, height: size }] {
            ok = ok && pixels(lod.image_error(bad, c, 1.0f64, 0u32)) == -101.0f64
            ok = ok && code(lod.image_choose(bad, c, 1.0f64, limits)) == 101u32
            ok = ok && code(lod.image_update(bad, c, 1.0f64, limits, 0u32, 0.2f64)) == 101u32
        }
    }
    say("image size", ok)
    ok = code(lod.image_choose(image(lod.perspective(nan, 0.1f64)), c, 1.0f64, wrong)) == 101u32
    ok = ok && code(lod.image_choose(good, c, -1.0f64, wrong)) == 102u32
    ok = ok && code(lod.image_choose(good, c, 1.0f64, wrong)) == 103u32
    ok = ok && code(lod.image_choose(good, c, 1.0f64, lod.Limits { tolerance: nan, least: 0u32, most: 13u32 })) == 104u32
    ok = ok && code(lod.image_update(good, c, 1.0f64, limits, 0u32, 1.0f64)) == 104u32
    ok = ok && pixels(lod.image_error(good, c, 1.0f64, 14u32)) == -103.0f64
    say("error order", ok)
}

// The sphere of the experiment with 246 pixels of error, or much like it.
func close() {
    camera := lod.perspective(935.3074360871938f64, 0.1f64)
    limits := lod.Limits { tolerance: 0.5f64, least: 0u32, most: 6u32 }
    grazing := at(-7.95f64, 0.0f64, -4.5f64)
    say("grazing", pixels(lod.error(camera, grazing, 4.35f64, 6u32)) > 100.0f64 && pixels(lod.image_error(image(camera), grazing, 4.35f64, 6u32)) < 0.5f64)
    beside := at(3.0f64, 0.0f64, -1.0f64)
    loose := lod.Limits { tolerance: 2.0f64, least: 0u32, most: 6u32 }
    say("cut beside the image", code(lod.choose(camera, beside, 2.0f64, loose)) == 6u32 && code(lod.image_choose(image(camera), beside, 2.0f64, loose)) < 6u32)
    ok := true
    for z in [-2.099f64, -2.05f64, -1.9f64, 0.0f64, 1.89f64] {
        ok = ok && pixels(lod.image_error(image(camera), at(0.0f64, 0.0f64, z), 2.0f64, 13u32)) == infinite
        ok = ok && code(lod.image_choose(image(camera), at(0.0f64, 0.0f64, z), 2.0f64, limits)) == 6u32
    }
    say("through the image", ok)
    say("behind", pixels(lod.image_error(image(camera), at(0.0f64, 0.0f64, 1.95f64), 2.0f64, 0u32)) == 0.0f64)
}

func units() {
    big := 10000000000.0f64
    for i in 0u32..4u32 { big = big * big }  // 1e160
    ok := true
    for c in [at(3.0f64, 0.0f64, -1.0f64), at(0.0f64, 0.0f64, -2.05f64), at(5.0f64, 1.0f64, -9.0f64)] {
        for flat in [false, true] {
            camera := lod.Camera { perspective: !flat, scale: 935.0f64, near: 0.1f64 }
            want := pixels(lod.image_error(image(camera), c, 2.0f64, 5u32))
            for s in [big, 1.0f64 / big] {
                scaled := lod.Camera { perspective: !flat, scale: 935.0f64, near: 0.1f64 * s }
                if flat { scaled.scale = 935.0f64 / s }
                got := pixels(lod.image_error(image(scaled), c.scale(s), 2.0f64 * s, 5u32))
                ok = ok && (got == want || math.abs(got - want) < 0.000000001f64 * want)
            }
        }
    }
    say("any unit of length", ok)
}

// A sphere that trembles where a hole appears in the image.
func tremble() {
    i := image(lod.perspective(935.0f64, 0.1f64))
    limits := lod.Limits { tolerance: 20.0f64, least: 0u32, most: 8u32 }
    agree := true
    for slack in [0.0f64, 0.2f64] {
        level := 0u32
        changes := 0u32
        for n in 0u32..100u32 {
            x := 2.11f64
            if n % 2u32 == 1u32 { x = 2.09f64 }
            now := code(lod.image_update(i, at(x, 0.0f64, -0.1f64), 2.0f64, limits, level, slack))
            chosen := code(lod.image_choose(i, at(x, 0.0f64, -0.1f64), 2.0f64, limits))
            agree = agree && now >= chosen && (slack > 0.0f64 || now == chosen)
            if now != level { changes = changes + 1u32 }
            level = now
        }
        print_str("changes ")
        print_u64(u64(changes))
        println()
    }
    say("never coarser than choose", agree)
}

func main() -> i32 {
    rejected()
    close()
    units()
    tremble()
    return 0i32
}
`

const lodImageWant = `image size true
error order true
grazing true
cut beside the image true
through the image true
behind true
any unit of length true
changes 100
changes 2
never coarser than choose true
`

// TestLodImageProgram runs the program in the interpreter, natively, and as
// the self-hosted compiler builds it.
func TestLodImageProgram(t *testing.T) {
	t.Parallel()
	check := func(t *testing.T, got string) {
		t.Helper()
		if got != lodImageWant {
			t.Errorf("got:\n%s\nwant:\n%s", got, lodImageWant)
		}
	}
	t.Run("interpreter", func(t *testing.T) {
		t.Parallel()
		check(t, string(interpretProgram(t, "driver.kern", lodImageProgram)))
	})
	t.Run("native", func(t *testing.T) {
		t.Parallel()
		if !native.Available() {
			t.Skip("clang not available")
		}
		check(t, runEdgesProgram(t, lodImageProgram, ""))
	})
	t.Run("selfhost", func(t *testing.T) {
		t.Parallel()
		bin := frontBinary(t)
		root, err := filepath.Abs("..")
		if err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		src, exe := filepath.Join(dir, "driver.kern"), filepath.Join(dir, "driver")
		if err := os.WriteFile(src, []byte(lodImageProgram), 0600); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
		defer cancel()
		build := exec.CommandContext(ctx, bin, "build", "--human", "--opt=release", "-o", exe, src)
		build.Env = append(os.Environ(), "KERN_ROOT="+root)
		if out, err := build.CombinedOutput(); err != nil {
			t.Fatalf("build: %v\n%s", err, out)
		}
		out, err := exec.CommandContext(ctx, exe).CombinedOutput()
		if err != nil {
			t.Fatalf("run: %v\n%s", err, out)
		}
		check(t, string(out))
	})
}

// lodImageLibrary is lodLibrary with the image's functions, for spheres close
// to the camera.
var lodImageLibrary = strings.NewReplacer(
	"lod.update(camera,", "lod.image_update(image,",
	"lod.choose(camera,", "lod.image_choose(image,",
	"lod.error(camera,", "lod.image_error(image,",
	"        center :=", "        image := lod.Image { camera: camera, width: 100.0f64 + 2000.0f64 * draw(state), height: 100.0f64 + 1000.0f64 * draw(state) }\n        center :=",
	"2.0f64 - 30.0f64 * draw(state)", "2.0f64 - 6.0f64 * draw(state)",
).Replace(lodLibrary)

// TestLodImageWasm requires the same errors and levels from wasm as from
// a native build.
func TestLodImageWasm(t *testing.T) {
	t.Parallel()
	if !native.Available() {
		t.Skip("clang not available")
	}
	if strings.Count(lodImageLibrary, "image") != 7 {
		t.Fatal("lodLibrary has changed")
	}
	const seeds = 4
	lines := strings.Fields(runEdgesProgram(t, lodImageLibrary+fmt.Sprintf(`
func main() -> i32 {
    for seed in 0u32..%du32 {
        print_u64(u64(lod_digest(seed, 2000u32)))
        println()
    }
    return 0i32
}
`, seeds), ""))
	if len(lines) != seeds {
		t.Fatalf("%d digests, want %d", len(lines), seeds)
	}
	distinct := map[string]bool{"0": true} // 0 is an error
	var pairs strings.Builder
	for i, line := range lines {
		distinct[line] = true
		fmt.Fprintf(&pairs, "[%d, %s],", i, line)
	}
	if len(distinct) != seeds+1 {
		t.Fatalf("digests repeat or fail: %v", lines)
	}
	testWasmStdLibrary(t, lodImageLibrary, fmt.Sprintf(lodHost, "["+pairs.String()+"]"))
}

// TestLodImageFreestandingCheck fails if these functions gain a hosted
// dependency.
func TestLodImageFreestandingCheck(t *testing.T) {
	t.Parallel()
	_, write, run := selfhostJSONProject(t)
	write("lib.kern", lodImageLibrary)
	write("kern.mod", `{"entry":"lib.kern","env":"freestanding"}`)
	run(0, new(any), "check", "--env=freestanding")
}
