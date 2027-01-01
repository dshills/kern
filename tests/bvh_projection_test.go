package tests

import (
	"fmt"
	"math"
	"math/big"
	"strings"
	"testing"
)

type projectionCase struct {
	a, b, c, p bvhVec
}

// Solve the normal equations for the affine plane, then minimize over all
// feasible candidates, including the boundary. Unlike std/bvh's signed areas,
// this uses only dot products. Work in the original integer frame since a
// translation and a uniform positive scale preserve the minimizing weights.
func exactProjection(q projectionCase) (weights, point [3]float64, d2 float64) {
	// Inputs in [-8,8] bound each dot by 768, the Gram determinant by
	// 768^2 and each scaled residual by 16*768^2. Its squared norm fits
	// int64 too. Comparing fractions by cross multiplication may not.
	var best *big.Rat
	corners := [3]bvhVec{q.a, q.b, q.c}
	consider := func(w bvhVec, den int64) {
		var x bvhVec
		for i, v := range corners {
			for j := range v {
				x[j] += w[i] * v[j]
			}
		}
		var r bvhVec
		for j := range r {
			r[j] = x[j] - den*q.p[j]
		}
		d := big.NewRat(r.dot(r), den*den)
		if best != nil && d.Cmp(best) >= 0 {
			return
		}
		best = d
		for j := range x {
			weights[j] = float64(w[j]) / float64(den)
			point[j] = float64(x[j]) / float64(den)
		}
	}

	// Keep the first minimum in AB, BC, CA order for collapsed triangles.
	for i, a := range corners {
		j := (i + 1) % 3
		e := corners[j].sub(a)
		den := max(1, e.dot(e)) // zero-length edge picks its first endpoint
		n := min(den, max(0, q.p.sub(a).dot(e)))
		var w bvhVec
		w[i], w[j] = den-n, n
		consider(w, den)
	}
	u, v, r := q.b.sub(q.a), q.c.sub(q.a), q.p.sub(q.a)
	uu, uv, vv := u.dot(u), u.dot(v), v.dot(v)
	det := uu*vv - uv*uv
	b := r.dot(u)*vv - r.dot(v)*uv
	c := r.dot(v)*uu - r.dot(u)*uv
	if det > 0 && b >= 0 && c >= 0 && b+c <= det {
		consider(bvhVec{det - b - c, b, c}, det)
	}
	d2, _ = best.Float64()
	return
}

const projectionDriver = `module driver
import "std/bvh"
import "std/geometry"
import "std/str"

func number(x: f64) {
    s := str.String.new()
    s.push_f64(x)
    print_str(" ")
    print_str(s.as_view())
}

func project(a: geometry.Vec3, b: geometry.Vec3, c: geometry.Vec3, p: geometry.Vec3) {
    positions := [a, b, c]
    indices := [0u32, 1u32, 2u32]
    match bvh.Bvh.build(positions, indices) {
        Ok(tree) => {
            match tree.closest(p) {
                Some(h) => {
                    print_u64(u64(h.triangle))
                    number(h.a); number(h.b); number(h.c)
                    number(h.point.x); number(h.point.y); number(h.point.z)
                    number(h.distance_squared)
                    println()
                }
                None => trap_kind(explicit)
            }
        }
        Err(e) => trap_kind(explicit)
    }
}

func transformed(a: geometry.Vec3, b: geometry.Vec3, c: geometry.Vec3, p: geometry.Vec3, t: geometry.Vec3, s: f64) {
    project(a.add(t).scale(s), b.add(t).scale(s), c.add(t).scale(s), p.add(t).scale(s))
}

func sample(a: geometry.Vec3, b: geometry.Vec3, c: geometry.Vec3, p: geometry.Vec3) {
`

func TestBVHClosestProjectionOracle(t *testing.T) {
	a, b, c := bvhVec{}, bvhVec{6, 0, 0}, bvhVec{0, 5, 0}
	var cases []projectionCase
	for _, p := range []bvhVec{
		{1, 2, 3}, {2, 1, -4}, {1, 1, 0}, // face
		{2, -1, 1}, {5, 4, 2}, {-1, 3, -2}, // AB, BC, CA
		{-2, -1, 3}, {7, -2, 1}, {-1, 6, 2}, // A, B, C
		a, b, c, {3, 0, 0},
	} {
		cases = append(cases, projectionCase{a, b, c, p})
	}
	// Oblique face with non-dyadic weights (1/6, 1/3, 1/2).
	cases = append(cases, projectionCase{bvhVec{6, 0, 0}, bvhVec{0, 6, 0}, bvhVec{0, 0, 6}, bvhVec{3, 4, 5}})
	// Dyadic projections make ties between overlapping segments exact
	// even after translation, so the documented weight order applies.
	end, mid, p := bvhVec{4, 4, -4}, bvhVec{2, 2, -2}, bvhVec{2, 0, -1}
	cases = append(cases,
		projectionCase{a, end, mid, p}, projectionCase{mid, end, a, p},
		projectionCase{a, a, end, p}, projectionCase{a, end, end, p},
		projectionCase{end, end, end, p}, projectionCase{mid, a, end, end},
	)
	var rng bvhRandom = 123
	vec := func() bvhVec { return bvhVec{rng.below(17) - 8, rng.below(17) - 8, rng.below(17) - 8} }
	for range 96 {
		cases = append(cases, projectionCase{vec(), vec(), vec(), vec()})
	}

	frames := []struct {
		shift bvhVec
		scale float64
		expr  string
	}{
		{bvhVec{}, 1, "1.0f64"},
		{bvhVec{65536, -32768, 8192}, 1, "1.0f64"},
		{bvhVec{}, 0x1p-300, "1048576.0f64 / bvh.coordinate_limit"},
		{bvhVec{}, 0x1p300, "bvh.coordinate_limit / 1048576.0f64"},
	}
	var src strings.Builder
	src.WriteString(projectionDriver)
	literal := func(v bvhVec) string {
		return fmt.Sprintf("geometry.vec3(%d.0f64, %d.0f64, %d.0f64)", v[0], v[1], v[2])
	}
	for _, f := range frames {
		fmt.Fprintf(&src, "    transformed(a, b, c, p, %s, %s)\n", literal(f.shift), f.expr)
	}
	src.WriteString("}\nfunc main() -> i32 {\n")
	for _, q := range cases {
		fmt.Fprintf(&src, "    sample(%s, %s, %s, %s)\n", literal(q.a), literal(q.b), literal(q.c), literal(q.p))
	}
	src.WriteString("    return 0i32\n}\n")
	out := runBVHProgram(t, buildBVHProgram(t, "projection", src.String()))
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != len(cases)*len(frames) {
		t.Fatalf("got %d projections, want %d", len(lines), len(cases)*len(frames))
	}
	for i, q := range cases {
		w, x, d2 := exactProjection(q)
		for k, f := range frames {
			line := lines[i*len(frames)+k]
			var id int
			var h, y [3]float64
			var d float64
			if _, err := fmt.Sscan(line, &id, &h[0], &h[1], &h[2], &y[0], &y[1], &y[2], &d); err != nil || id != 0 {
				t.Fatalf("case %d frame %d: %q (%v)", i, k, line, err)
			}
			// Normalize before comparing so tiny geometry cannot pass with
			// zero results. Translation adds rounding to the blended point,
			// which propagates into the squared distance.
			check := func(field string, got, want, tol float64) {
				if !(math.Abs(got-want) <= tol) {
					t.Fatalf("case %d %+v frame %+v: %s got %.17g want %.17g (tolerance %g), output %q", i, q, f, field, got, want, tol, line)
				}
			}
			var eps float64
			for j := range w {
				check("weight", h[j], w[j], 2e-13)
				shift := float64(f.shift[j])
				tol := 2e-13 + 8*0x1p-52*math.Abs(shift)
				check("point", y[j]/f.scale-shift, x[j], tol)
				eps = math.Hypot(eps, tol)
			}
			check("distance squared", d/(f.scale*f.scale), d2, eps*(2*math.Sqrt(d2)+eps))
		}
	}
}
