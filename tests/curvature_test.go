package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/dshills/kern/compiler/backend/native"
	"github.com/dshills/kern/compiler/source"
)

// TestCurvatureDocsExamples runs the guide's programs. Each is followed by the
// text it prints, and one without a main is checked only.
func TestCurvatureDocsExamples(t *testing.T) {
	path := filepath.Join("..", "docs", "curvature.md")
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

// curvatureSuite exercises analytic planes, spheres, Gauss-Bonnet integrated
// defects across topologies, boundaries, welding, degenerate faces,
// non-manifold geometry, orientation independence, and invalid inputs.
const curvatureSuite = `module curvature_suite
import "std/curvature"
import "std/icosphere"
import "std/linalg"
import "std/math"
import "std/mesh"
import "std/refine"
import "std/scene"

func vtx(x: f32, y: f32, z: f32) -> scene.Vertex {
    // Deliberately non-unit normals to verify normals are ignored.
    return scene.vertex(scene.xyz(x, y, z), scene.xyz(0.0f32, 0.0f32, 0.0f32))
}

func check(ok: bool, code: i32) {
    if !ok {
        print_i64(i64(code))
        println()
        trap()
    }
}

func near(a: f64, b: f64, tol: f64) -> bool { return math.abs(a - b) <= tol }

func kind_id(k: curvature.Kind) -> u32 {
    match k {
        Interior => return 0u32
        Boundary => return 1u32
        Nonmanifold => return 2u32
        Isolated => return 3u32
    }
}

func error_id(e: mesh.Error) -> u32 {
    match e {
        Length => return 1u32
        Index => return 2u32
        NonFinite => return 3u32
        Normal => return 4u32
        Capacity => return 5u32
    }
}

// 1. Analytic plane: flat 3x3 grid (16 vertices, 18 triangles), plus an
// obtuse skewed plane patch to exercise the obtuse Voronoi branch.
func test_plane() {
    var verts: [16]scene.Vertex = zero()
    var idx: [54]u32 = zero()
    for r in 0usize..4usize {
        for c in 0usize..4usize {
            // Non-uniform spacing along x and y.
            xs := [0.0f32, 1.0f32, 2.5f32, 5.0f32]
            ys := [0.0f32, 0.75f32, 2.0f32, 4.0f32]
            verts[4usize * r + c] = vtx(xs[c], ys[r], 3.5f32)
        }
    }
    n := 0usize
    for r in 0u32..3u32 {
        for c in 0u32..3u32 {
            a := 4u32 * r + c
            b := a + 1u32
            d := a + 4u32
            e := d + 1u32
            if (r + c) % 2u32 == 0u32 {
                tri := [a, b, e, a, e, d]
                for j in 0usize..6usize { idx[n] = tri[j]; n = n + 1usize }
            } else {
                tri := [a, b, d, b, e, d]
                for j in 0usize..6usize { idx[n] = tri[j]; n = n + 1usize }
            }
        }
    }
    var res: [16]curvature.Vertex = zero()
    var work: [16]curvature.Sum = zero()
    var sides: [54]curvature.Side = zero()
    match curvature.measure(verts, idx, res, work, sides) {
        Ok(rep) => {
            check(rep.triangles == 18usize, 101i32)
            check(rep.skipped == 0usize, 102i32)
            check(rep.interior == 4usize, 103i32)
            check(rep.boundary == 12usize, 104i32)
            check(rep.nonmanifold == 0usize, 105i32)
            check(rep.isolated == 0usize, 106i32)
            check(rep.boundary_edges == 12usize, 107i32)
            check(rep.nonmanifold_edges == 0usize, 108i32)
            check(rep.flipped == 0usize, 109i32)
            check(near(rep.area, 20.0f64, 0.000000000001f64), 110i32)
            check(near(rep.interior_defect, 0.0f64, 0.0000000000001f64), 111i32)
            check(near(rep.boundary_defect, 2.0f64 * math.pi, 0.0000000000001f64), 112i32)
            check(near(rep.total_defect, 2.0f64 * math.pi, 0.0000000000001f64), 113i32)

            for r in 0usize..4usize {
                for c in 0usize..4usize {
                    v := res[4usize * r + c]
                    on_edge := r == 0usize || r == 3usize || c == 0usize || c == 3usize
                    is_corner := (r == 0usize || r == 3usize) && (c == 0usize || c == 3usize)
                    if !on_edge {
                        check(kind_id(v.kind) == 0u32, 114i32)
                        check(near(v.angle_sum, 2.0f64 * math.pi, 0.0000000000001f64), 115i32)
                        check(near(v.defect, 0.0f64, 0.0000000000001f64), 116i32)
                        check(v.area > 0.0f64, 117i32)
                        match v.gaussian {
                            Some(k) => check(near(k, 0.0f64, 0.000000000001f64), 118i32)
                            None => check(false, 119i32)
                        }
                    } else {
                        check(kind_id(v.kind) == 1u32, 120i32)
                        match v.gaussian {
                            Some(k) => check(false, 121i32)
                            None => { }
                        }
                        if is_corner {
                            check(near(v.defect, 0.5f64 * math.pi, 0.0000000000001f64), 122i32)
                        } else {
                            check(near(v.defect, 0.0f64, 0.0000000000001f64), 123i32)
                        }
                    }
                }
            }
        }
        Err(e) => check(false, 124i32)
    }

    // Obtuse flat patch: parallelogram sheared so interior triangles are obtuse.
    var skew_v: [9]scene.Vertex = zero()
    for r in 0usize..3usize {
        for c in 0usize..3usize {
            skew_v[3usize * r + c] = vtx(f32(c) + 2.0f32 * f32(r), f32(r), 0.0f32)
        }
    }
    skew_i := [
        0u32, 1u32, 4u32, 0u32, 4u32, 3u32,
        1u32, 2u32, 5u32, 1u32, 5u32, 4u32,
        3u32, 4u32, 7u32, 3u32, 7u32, 6u32,
        4u32, 5u32, 8u32, 4u32, 8u32, 7u32
    ]
    var skew_res: [9]curvature.Vertex = zero()
    var skew_work: [9]curvature.Sum = zero()
    var skew_sides: [24]curvature.Side = zero()
    match curvature.measure(skew_v, skew_i, skew_res, skew_work, skew_sides) {
        Ok(rep) => {
            check(rep.interior == 1usize && rep.boundary == 8usize, 125i32)
            check(near(rep.area, 4.0f64, 0.000000000001f64), 126i32)
            check(near(rep.interior_defect, 0.0f64, 0.0000000000001f64), 127i32)
            check(near(rep.total_defect, 2.0f64 * math.pi, 0.0000000000001f64), 128i32)
            match skew_res[4usize].gaussian {
                Some(k) => check(near(k, 0.0f64, 0.000000000001f64), 129i32)
                None => check(false, 130i32)
            }
        }
        Err(e) => check(false, 131i32)
    }
}

// 2. Analytic sphere: icosphere levels 0..3 and radius scaling.
func sphere_max_rel_err(level: u32, radius: f32) -> f64 {
    var verts: [642]scene.Vertex = zero()
    var idx: [3840]u32 = zero()
    var coarse_v: [162]scene.Vertex = zero()
    var coarse_i: [960]u32 = zero()
    var ref_work: [960]refine.Side = zero()
    var sz: icosphere.Size = zero()
    match icosphere.build(level, radius, verts, idx, coarse_v, coarse_i, ref_work) {
        Ok(s) => sz = s
        Err(e) => check(false, 201i32)
    }
    var res: [642]curvature.Vertex = zero()
    var work: [642]curvature.Sum = zero()
    var sides: [3840]curvature.Side = zero()
    match curvature.measure(verts[0usize:sz.vertices], idx[0usize:sz.indices], res[0usize:sz.vertices], work[0usize:sz.vertices], sides[0usize:sz.indices]) {
        Ok(rep) => {
            check(rep.skipped == 0usize, 202i32)
            check(rep.interior == sz.vertices, 203i32)
            check(rep.boundary == 0usize && rep.nonmanifold == 0usize && rep.isolated == 0usize, 204i32)
            check(rep.boundary_edges == 0usize && rep.nonmanifold_edges == 0usize && rep.flipped == 0usize, 205i32)
            check(near(rep.interior_defect, 4.0f64 * math.pi, 0.00000000001f64), 206i32)
            check(near(rep.boundary_defect, 0.0f64, 0.00000000000001f64), 207i32)
            check(near(rep.total_defect, 4.0f64 * math.pi, 0.00000000001f64), 208i32)

            r := f64(radius)
            want_k := 1.0f64 / (r * r)
            worst := 0.0f64
            for i in 0usize..sz.vertices {
                check(kind_id(res[i].kind) == 0u32, 209i32)
                check(res[i].area > 0.0f64, 210i32)
                match res[i].gaussian {
                    Some(k) => {
                        rel := math.abs(k - want_k) / want_k
                        if rel > worst { worst = rel }
                    }
                    None => check(false, 211i32)
                }
            }
            return worst
        }
        Err(e) => {
            check(false, 212i32)
            return 1.0f64
        }
    }
}

func test_sphere() {
    e0 := sphere_max_rel_err(0u32, 1.0f32)
    e1 := sphere_max_rel_err(1u32, 1.0f32)
    e2 := sphere_max_rel_err(2u32, 1.0f32)
    e3 := sphere_max_rel_err(3u32, 1.0f32)
    // Monotone convergence across all vertices (both valence 5 and valence 6).
    check(e0 < 0.35f64, 220i32)
    check(e1 < 0.12f64 && e1 < e0, 221i32)
    check(e2 < 0.035f64 && e2 < e1, 222i32)
    check(e3 < 0.01f64 && e3 < e2, 223i32)

    // Scaling radius preserves relative accuracy and scales K as 1/R^2.
    e2_small := sphere_max_rel_err(2u32, 0.25f32)
    e2_large := sphere_max_rel_err(2u32, 5.0f32)
    check(near(e2_small, e2, 0.00001f64), 224i32)
    check(near(e2_large, e2, 0.00001f64), 225i32)
}

// 3. Integrated defect (Gauss-Bonnet) across polyhedra, torus, hemisphere,
// open cylinder, flat annulus, and negative-curvature saddle.
func test_integrated_defects() {
    // Cube (chi = 2 -> 4*pi; every corner defect is pi/2).
    cube_v := [
        vtx(0.0f32, 0.0f32, 0.0f32), vtx(2.0f32, 0.0f32, 0.0f32),
        vtx(2.0f32, 2.0f32, 0.0f32), vtx(0.0f32, 2.0f32, 0.0f32),
        vtx(0.0f32, 0.0f32, 2.0f32), vtx(2.0f32, 0.0f32, 2.0f32),
        vtx(2.0f32, 2.0f32, 2.0f32), vtx(0.0f32, 2.0f32, 2.0f32),
    ]
    cube_i := [
        0u32, 2u32, 1u32, 0u32, 3u32, 2u32,
        4u32, 5u32, 6u32, 4u32, 6u32, 7u32,
        0u32, 1u32, 5u32, 0u32, 5u32, 4u32,
        1u32, 2u32, 6u32, 1u32, 6u32, 5u32,
        2u32, 3u32, 7u32, 2u32, 7u32, 6u32,
        3u32, 0u32, 4u32, 3u32, 4u32, 7u32,
    ]
    var cube_res: [8]curvature.Vertex = zero()
    var cube_work: [8]curvature.Sum = zero()
    var cube_sides: [36]curvature.Side = zero()
    match curvature.measure(cube_v, cube_i, cube_res, cube_work, cube_sides) {
        Ok(rep) => {
            check(rep.interior == 8usize && rep.boundary == 0usize, 301i32)
            check(near(rep.area, 24.0f64, 0.000000000001f64), 302i32)
            check(near(rep.total_defect, 4.0f64 * math.pi, 0.000000000001f64), 303i32)
            for v in cube_res { check(near(v.defect, 0.5f64 * math.pi, 0.0000000000001f64), 304i32) }
        }
        Err(e) => check(false, 305i32)
    }

    // Closed torus (16x12 grid, chi = 0 -> total_defect = 0, positive outside, negative inside).
    var tor_v: [192]scene.Vertex = zero()
    var tor_i: [1152]u32 = zero()
    major := 3.0f64
    minor := 1.0f64
    for u in 0usize..16usize {
        phi := 2.0f64 * math.pi * f64(u) / 16.0f64
        p_sc := linalg.sin_cos(phi)
        for v in 0usize..12usize {
            theta := 2.0f64 * math.pi * f64(v) / 12.0f64
            t_sc := linalg.sin_cos(theta)
            r := major + minor * t_sc.cos
            tor_v[12usize * u + v] = vtx(f32(r * p_sc.cos), f32(r * p_sc.sin), f32(minor * t_sc.sin))
        }
    }
    tn := 0usize
    for u in 0u32..16u32 {
        un := (u + 1u32) % 16u32
        for v in 0u32..12u32 {
            vn := (v + 1u32) % 12u32
            a := 12u32 * u + v
            b := 12u32 * un + v
            c := 12u32 * un + vn
            d := 12u32 * u + vn
            tri := [a, b, c, a, c, d]
            for j in 0usize..6usize { tor_i[tn] = tri[j]; tn = tn + 1usize }
        }
    }
    var tor_res: [192]curvature.Vertex = zero()
    var tor_work: [192]curvature.Sum = zero()
    var tor_sides: [1152]curvature.Side = zero()
    match curvature.measure(tor_v, tor_i, tor_res, tor_work, tor_sides) {
        Ok(rep) => {
            check(rep.interior == 192usize && rep.boundary == 0usize && rep.nonmanifold == 0usize, 310i32)
            check(near(rep.interior_defect, 0.0f64, 0.00000000001f64), 311i32)
            check(near(rep.total_defect, 0.0f64, 0.00000000001f64), 312i32)
            // v = 0 is outer equator (K > 0), v = 6 is inner equator (K < 0).
            match tor_res[0usize].gaussian {
                Some(k) => check(k > 0.2f64 && k < 0.35f64, 313i32)
                None => check(false, 314i32)
            }
            match tor_res[6usize].gaussian {
                Some(k) => check(k < -0.4f64 && k > -0.65f64, 315i32)
                None => check(false, 316i32)
            }
        }
        Err(e) => check(false, 317i32)
    }

    // Hemisphere (north pole + 4 rings of 16 vertices, chi = 1 -> total_defect = 2*pi).
    var hemi_v: [65]scene.Vertex = zero()
    var hemi_i: [336]u32 = zero()
    hemi_v[0usize] = vtx(0.0f32, 0.0f32, 1.0f32)
    for ring in 1usize..5usize {
        lat := 0.5f64 * math.pi * f64(ring) / 4.0f64
        l_sc := linalg.sin_cos(lat)
        z := l_sc.cos
        rr := l_sc.sin
        for s in 0usize..16usize {
            az := 2.0f64 * math.pi * f64(s) / 16.0f64
            a_sc := linalg.sin_cos(az)
            hemi_v[1usize + 16usize * (ring - 1usize) + s] = vtx(f32(rr * a_sc.cos), f32(rr * a_sc.sin), f32(z))
        }
    }
    hn := 0usize
    for s in 0u32..16u32 {
        sn := (s + 1u32) % 16u32
        hemi_i[hn] = 0u32; hemi_i[hn + 1usize] = 1u32 + s; hemi_i[hn + 2usize] = 1u32 + sn
        hn = hn + 3usize
    }
    for ring in 0u32..3u32 {
        base := 1u32 + 16u32 * ring
        next := base + 16u32
        for s in 0u32..16u32 {
            sn := (s + 1u32) % 16u32
            tri := [base + s, next + s, next + sn, base + s, next + sn, base + sn]
            for j in 0usize..6usize { hemi_i[hn] = tri[j]; hn = hn + 1usize }
        }
    }
    var hemi_res: [65]curvature.Vertex = zero()
    var hemi_work: [65]curvature.Sum = zero()
    var hemi_sides: [336]curvature.Side = zero()
    match curvature.measure(hemi_v, hemi_i, hemi_res, hemi_work, hemi_sides) {
        Ok(rep) => {
            check(rep.interior == 49usize && rep.boundary == 16usize, 320i32)
            check(rep.boundary_edges == 16usize && rep.nonmanifold == 0usize, 321i32)
            check(near(rep.total_defect, 2.0f64 * math.pi, 0.00000000001f64), 322i32)
            check(rep.interior_defect > 1.5f64 * math.pi, 323i32)
            // Equator vertices are Boundary with gaussian == None.
            for s in 0usize..16usize {
                check(kind_id(hemi_res[49usize + s].kind) == 1u32, 324i32)
                match hemi_res[49usize + s].gaussian {
                    Some(k) => check(false, 325i32)
                    None => { }
                }
            }
        }
        Err(e) => check(false, 326i32)
    }

    // Open cylinder (3 rings of 12 vertices, chi = 0 -> interior = 0, boundary = 0, total = 0).
    var cyl_v: [36]scene.Vertex = zero()
    var cyl_i: [144]u32 = zero()
    for ring in 0usize..3usize {
        for s in 0usize..12usize {
            az := 2.0f64 * math.pi * f64(s) / 12.0f64
            a_sc := linalg.sin_cos(az)
            cyl_v[12usize * ring + s] = vtx(f32(a_sc.cos), f32(a_sc.sin), f32(ring))
        }
    }
    cn := 0usize
    for ring in 0u32..2u32 {
        base := 12u32 * ring
        next := base + 12u32
        for s in 0u32..12u32 {
            sn := (s + 1u32) % 12u32
            tri := [base + s, base + sn, next + sn, base + s, next + sn, next + s]
            for j in 0usize..6usize { cyl_i[cn] = tri[j]; cn = cn + 1usize }
        }
    }
    var cyl_res: [36]curvature.Vertex = zero()
    var cyl_work: [36]curvature.Sum = zero()
    var cyl_sides: [144]curvature.Side = zero()
    match curvature.measure(cyl_v, cyl_i, cyl_res, cyl_work, cyl_sides) {
        Ok(rep) => {
            check(rep.interior == 12usize && rep.boundary == 24usize, 330i32)
            check(near(rep.interior_defect, 0.0f64, 0.000000000001f64), 331i32)
            check(near(rep.boundary_defect, 0.0f64, 0.000000000001f64), 332i32)
            check(near(rep.total_defect, 0.0f64, 0.000000000001f64), 333i32)
            for s in 0usize..12usize {
                match cyl_res[12usize + s].gaussian {
                    Some(k) => check(near(k, 0.0f64, 0.000000000001f64), 334i32)
                    None => check(false, 335i32)
                }
            }
        }
        Err(e) => check(false, 336i32)
    }

    // Flat square with square hole (annulus, chi = 0): 8 outer + 8 inner boundary vertices.
    // 3x3 grid of cells with the center cell removed -> 16 vertices, 16 triangles, 0 interior, 16 boundary.
    var ann_v: [16]scene.Vertex = zero()
    for r in 0usize..4usize {
        for c in 0usize..4usize {
            ann_v[4usize * r + c] = vtx(f32(c), f32(r), 0.0f32)
        }
    }
    var ann_i: [48]u32 = zero()
    an := 0usize
    for r in 0u32..3u32 {
        for c in 0u32..3u32 {
            if r == 1u32 && c == 1u32 { continue }
            a := 4u32 * r + c
            b := a + 1u32
            d := a + 4u32
            e := d + 1u32
            tri := [a, b, e, a, e, d]
            for j in 0usize..6usize { ann_i[an] = tri[j]; an = an + 1usize }
        }
    }
    var ann_res: [16]curvature.Vertex = zero()
    var ann_work: [16]curvature.Sum = zero()
    var ann_sides: [48]curvature.Side = zero()
    match curvature.measure(ann_v, ann_i, ann_res, ann_work, ann_sides) {
        Ok(rep) => {
            check(rep.interior == 0usize && rep.boundary == 16usize, 340i32)
            check(near(rep.area, 8.0f64, 0.000000000001f64), 341i32)
            check(near(rep.boundary_defect, 0.0f64, 0.000000000001f64), 342i32)
            check(near(rep.total_defect, 0.0f64, 0.000000000001f64), 343i32)
            // Inner hole corner (1,1) has interior angle 3*pi/2 -> defect -pi/2.
            check(near(ann_res[5usize].defect, -0.5f64 * math.pi, 0.0000000000001f64), 344i32)
        }
        Err(e) => check(false, 345i32)
    }

    // Hyperbolic paraboloid z = x^2 - y^2: analytic K(0, 0) = -4.
    var sad_v: [81]scene.Vertex = zero()
    var sad_i: [384]u32 = zero()
    for r in 0usize..9usize {
        for c in 0usize..9usize {
            x := (f64(c) - 4.0f64) * 0.05f64
            y := (f64(r) - 4.0f64) * 0.05f64
            sad_v[9usize * r + c] = vtx(f32(x), f32(y), f32(x * x - y * y))
        }
    }
    sn := 0usize
    for r in 0u32..8u32 {
        for c in 0u32..8u32 {
            a := 9u32 * r + c
            b := a + 1u32
            d := a + 9u32
            e := d + 1u32
            // Symmetric diagonals around center (4,4).
            if (r < 4u32) == (c < 4u32) {
                tri := [a, b, e, a, e, d]
                for j in 0usize..6usize { sad_i[sn] = tri[j]; sn = sn + 1usize }
            } else {
                tri := [a, b, d, b, e, d]
                for j in 0usize..6usize { sad_i[sn] = tri[j]; sn = sn + 1usize }
            }
        }
    }
    var sad_res: [81]curvature.Vertex = zero()
    var sad_work: [81]curvature.Sum = zero()
    var sad_sides: [384]curvature.Side = zero()
    match curvature.measure(sad_v, sad_i, sad_res, sad_work, sad_sides) {
        Ok(rep) => {
            check(near(rep.total_defect, 2.0f64 * math.pi, 0.00000000001f64), 350i32)
            match sad_res[40usize].gaussian {
                Some(k) => check(near(k, -4.0f64, 0.05f64), 351i32)
                None => check(false, 352i32)
            }
        }
        Err(e) => check(false, 353i32)
    }
}

// 4. Welding seams, degenerate faces, non-manifold edges/bowties, flipped
// winding, and isolated vertices.
func test_welding_and_edge_cases() {
    // Tetrahedron with 12 unwelded vertices (one per face corner): unwelded
    // sees 12 boundary edges; welded closes into 4 interior groups with 4*pi.
    p0 := vtx(0.0f32, 0.0f32, 0.0f32)
    p1 := vtx(1.0f32, 0.0f32, 0.0f32)
    p2 := vtx(0.0f32, 1.0f32, 0.0f32)
    p3 := vtx(0.0f32, 0.0f32, 1.0f32)
    split_v := [p0, p2, p1, p0, p1, p3, p0, p3, p2, p1, p2, p3]
    split_i := [0u32, 1u32, 2u32, 3u32, 4u32, 5u32, 6u32, 7u32, 8u32, 9u32, 10u32, 11u32]
    var split_res: [12]curvature.Vertex = zero()
    var split_work: [12]curvature.Sum = zero()
    var split_sides: [12]curvature.Side = zero()
    match curvature.measure(split_v, split_i, split_res, split_work, split_sides) {
        Ok(rep) => {
            check(rep.interior == 0usize && rep.boundary == 12usize, 401i32)
            check(rep.boundary_edges == 12usize, 402i32)
            // 4 disconnected triangles -> chi = 4 -> 8*pi.
            check(near(rep.total_defect, 8.0f64 * math.pi, 0.000000000001f64), 403i32)
        }
        Err(e) => check(false, 404i32)
    }
    var groups: [12]u32 = zero()
    var keys: [12]mesh.Key = zero()
    match mesh.weld(split_v, groups, keys) {
        Ok(n) => check(n == 4usize, 405i32)
        Err(e) => check(false, 406i32)
    }
    match curvature.measure_welded(split_v, split_i, groups, split_res, split_work, split_sides) {
        Ok(rep) => {
            check(rep.interior == 4usize && rep.boundary == 0usize, 407i32)
            check(rep.boundary_edges == 0usize && rep.nonmanifold_edges == 0usize, 408i32)
            check(near(rep.total_defect, 4.0f64 * math.pi, 0.000000000001f64), 409i32)
            // All copies of p0 (indices 0, 3, 6) get the exact same Vertex.
            check(kind_id(split_res[0usize].kind) == 0u32, 410i32)
            check(split_res[0usize].defect == split_res[3usize].defect, 411i32)
            check(split_res[0usize].defect == split_res[6usize].defect, 412i32)
            check(near(split_res[0usize].defect, 0.5f64 * math.pi, 0.0000000000001f64), 413i32)
        }
        Err(e) => check(false, 414i32)
    }

    // Group-collapsed triangle in custom measure_welded (non-canonical groups too).
    cg_v := [p0, p1, p2, p3]
    cg_i := [0u32, 1u32, 2u32, 0u32, 2u32, 3u32]
    cg_groups := [1u32, 1u32, 2u32, 3u32] // 0 and 1 collapse to group 1 -> first tri skipped
    var cg_res: [4]curvature.Vertex = zero()
    var cg_work: [4]curvature.Sum = zero()
    var cg_sides: [6]curvature.Side = zero()
    match curvature.measure_welded(cg_v, cg_i, cg_groups, cg_res, cg_work, cg_sides) {
        Ok(rep) => {
            check(rep.triangles == 2usize && rep.skipped == 1usize, 415i32)
            check(rep.boundary == 3usize && rep.isolated == 0usize, 416i32)
            check(cg_res[0usize].defect == cg_res[1usize].defect, 417i32)
        }
        Err(e) => check(false, 418i32)
    }

    // Degenerate faces + isolated vertex + flipped winding on an octahedron.
    oct_v := [
        vtx(1.0f32, 0.0f32, 0.0f32), vtx(-1.0f32, 0.0f32, 0.0f32),
        vtx(0.0f32, 1.0f32, 0.0f32), vtx(0.0f32, -1.0f32, 0.0f32),
        vtx(0.0f32, 0.0f32, 1.0f32), vtx(0.0f32, 0.0f32, -1.0f32),
        vtx(0.5f32, 0.5f32, 0.0f32), // midpoint on (0, 2) for collinear triangle
        vtx(9.0f32, 9.0f32, 9.0f32), // unused isolated vertex
    ]
    // Flip first triangle (0, 4, 2) instead of (0, 2, 4) -> 3 flipped edges.
    // Append 3 degenerate triangles: repeated corner, collinear, tiny sliver.
    oct_i := [
        0u32, 4u32, 2u32, 2u32, 1u32, 4u32, 1u32, 3u32, 4u32, 3u32, 0u32, 4u32,
        2u32, 0u32, 5u32, 1u32, 2u32, 5u32, 3u32, 1u32, 5u32, 0u32, 3u32, 5u32,
        0u32, 1u32, 1u32,
        0u32, 6u32, 2u32,
        6u32, 6u32, 6u32,
    ]
    var oct_res: [8]curvature.Vertex = zero()
    var oct_work: [8]curvature.Sum = zero()
    var oct_sides: [33]curvature.Side = zero()
    match curvature.measure(oct_v, oct_i, oct_res, oct_work, oct_sides) {
        Ok(rep) => {
            check(rep.triangles == 11usize && rep.skipped == 3usize, 420i32)
            check(rep.interior == 6usize && rep.isolated == 2usize, 421i32)
            check(rep.boundary == 0usize && rep.nonmanifold == 0usize, 422i32)
            check(rep.flipped == 3usize, 423i32)
            check(near(rep.total_defect, 4.0f64 * math.pi, 0.000000000001f64), 424i32)
            for i in 0usize..6usize {
                check(kind_id(oct_res[i].kind) == 0u32, 425i32)
                check(near(oct_res[i].defect, 2.0f64 * math.pi / 3.0f64, 0.0000000000001f64), 426i32)
            }
            for i in 6usize..8usize {
                check(kind_id(oct_res[i].kind) == 3u32, 427i32)
                check(oct_res[i].angle_sum == 0.0f64 && oct_res[i].defect == 0.0f64 && oct_res[i].area == 0.0f64, 428i32)
                match oct_res[i].gaussian {
                    Some(k) => check(false, 429i32)
                    None => { }
                }
            }
        }
        Err(e) => check(false, 430i32)
    }

    // Degenerate sliver below mesh.flat (2^-20) vs usable thin triangle above it,
    // plus a collinear triangle bridging two faces that leaves a boundary crack.
    sliv_v := [
        vtx(0.0f32, 0.0f32, 0.0f32), vtx(1.0f32, 0.0f32, 0.0f32),
        vtx(0.5f32, 0.000000476837158203125f32, 0.0f32), // height = 2^-21 <= 2^-20 -> skipped
        vtx(0.5f32, 0.0000019073486328125f32, 0.0f32),   // height = 2^-19 > 2^-20 -> kept
    ]
    sliv_i := [0u32, 1u32, 2u32, 0u32, 1u32, 3u32]
    var sliv_res: [4]curvature.Vertex = zero()
    var sliv_work: [4]curvature.Sum = zero()
    var sliv_sides: [6]curvature.Side = zero()
    match curvature.measure(sliv_v, sliv_i, sliv_res, sliv_work, sliv_sides) {
        Ok(rep) => {
            check(rep.triangles == 2usize && rep.skipped == 1usize, 431i32)
            check(rep.boundary == 3usize && rep.isolated == 1usize && rep.boundary_edges == 3usize, 432i32)
            check(kind_id(sliv_res[2usize].kind) == 3u32 && kind_id(sliv_res[3usize].kind) == 1u32, 433i32)
        }
        Err(e) => check(false, 434i32)
    }

    // Non-manifold fin: 3 triangles sharing edge (0, 1).
    fin_v := [
        vtx(0.0f32, 0.0f32, 0.0f32), vtx(1.0f32, 0.0f32, 0.0f32),
        vtx(0.5f32, 1.0f32, 0.0f32), vtx(0.5f32, -1.0f32, 0.0f32), vtx(0.5f32, 0.0f32, 1.0f32),
    ]
    fin_i := [0u32, 1u32, 2u32, 0u32, 1u32, 3u32, 0u32, 1u32, 4u32]
    var fin_res: [5]curvature.Vertex = zero()
    var fin_work: [5]curvature.Sum = zero()
    var fin_sides: [9]curvature.Side = zero()
    match curvature.measure(fin_v, fin_i, fin_res, fin_work, fin_sides) {
        Ok(rep) => {
            check(rep.nonmanifold_edges == 1usize && rep.boundary_edges == 6usize, 435i32)
            check(rep.nonmanifold == 2usize && rep.boundary == 3usize, 436i32)
            check(kind_id(fin_res[0usize].kind) == 2u32 && kind_id(fin_res[1usize].kind) == 2u32, 437i32)
            check(fin_res[0usize].defect == 0.0f64 && fin_res[0usize].area > 0.0f64 && fin_res[0usize].angle_sum > 0.0f64, 438i32)
            match fin_res[0usize].gaussian {
                Some(k) => check(false, 439i32)
                None => { }
            }
        }
        Err(e) => check(false, 440i32)
    }

    // Bowtie pinch: 2 triangles sharing only vertex 0 (4 boundary edges at 0).
    bow_v := [
        vtx(0.0f32, 0.0f32, 0.0f32),
        vtx(1.0f32, 0.0f32, 0.0f32), vtx(0.0f32, 1.0f32, 0.0f32),
        vtx(-1.0f32, 0.0f32, 0.0f32), vtx(0.0f32, -1.0f32, 0.0f32),
    ]
    bow_i := [0u32, 1u32, 2u32, 0u32, 3u32, 4u32]
    var bow_res: [5]curvature.Vertex = zero()
    var bow_work: [5]curvature.Sum = zero()
    var bow_sides: [6]curvature.Side = zero()
    match curvature.measure(bow_v, bow_i, bow_res, bow_work, bow_sides) {
        Ok(rep) => {
            check(rep.nonmanifold_edges == 0usize && rep.boundary_edges == 6usize, 445i32)
            check(rep.nonmanifold == 1usize && rep.boundary == 4usize, 446i32)
            check(kind_id(bow_res[0usize].kind) == 2u32, 447i32)
            check(bow_res[0usize].defect == 0.0f64 && near(bow_res[0usize].angle_sum, math.pi, 0.0000000000001f64), 448i32)
            match bow_res[0usize].gaussian {
                Some(k) => check(false, 449i32)
                None => { }
            }
            for i in 1usize..5usize { check(kind_id(bow_res[i].kind) == 1u32, 450i32) }
        }
        Err(e) => check(false, 451i32)
    }

    // Empty mesh and vertices-only mesh.
    var empty_v: [0]scene.Vertex = zero()
    var empty_i: [0]u32 = zero()
    var empty_res: [0]curvature.Vertex = zero()
    var empty_work: [0]curvature.Sum = zero()
    var empty_sides: [0]curvature.Side = zero()
    match curvature.measure(empty_v, empty_i, empty_res, empty_work, empty_sides) {
        Ok(rep) => check(rep.triangles == 0usize && rep.isolated == 0usize && rep.area == 0.0f64 && rep.total_defect == 0.0f64, 455i32)
        Err(e) => check(false, 456i32)
    }
    three_v := [p0, p1, p2]
    var three_res: [3]curvature.Vertex = zero()
    var three_work: [3]curvature.Sum = zero()
    match curvature.measure(three_v, empty_i, three_res, three_work, empty_sides) {
        Ok(rep) => check(rep.triangles == 0usize && rep.isolated == 3usize && rep.total_defect == 0.0f64, 457i32)
        Err(e) => check(false, 458i32)
    }
}

// 5. Invalid inputs and atomicity: sentinel results remain untouched on Err.
func test_invalid_and_atomic() {
    verts := [vtx(0.0f32, 0.0f32, 0.0f32), vtx(1.0f32, 0.0f32, 0.0f32), vtx(0.0f32, 1.0f32, 0.0f32)]
    idx := [0u32, 1u32, 2u32]
    sentinel := curvature.Vertex { kind: curvature.Kind.Interior, angle_sum: 7.0f64, defect: 8.0f64, area: 9.0f64, gaussian: Some(10.0f64) }
    var res: [3]curvature.Vertex = [sentinel, sentinel, sentinel]
    var work: [3]curvature.Sum = zero()
    var sides: [3]curvature.Side = zero()
    work[0usize].faces = 99usize
    sides[0usize] = curvature.Side { a: 42u32, b: 43u32, forward: true }

    // Bad index length (not a multiple of 3).
    match curvature.measure(verts, idx[0usize:2usize], res, work, sides) {
        Ok(r) => check(false, 501i32)
        Err(e) => check(error_id(e) == 1u32, 502i32)
    }
    check(res[0usize].defect == 8.0f64 && work[0usize].faces == 99usize && sides[0usize].a == 42u32, 503i32)

    // Bad results length.
    match curvature.measure(verts, idx, res[0usize:2usize], work, sides) {
        Ok(r) => check(false, 504i32)
        Err(e) => check(error_id(e) == 1u32, 505i32)
    }
    check(res[0usize].defect == 8.0f64, 506i32)

    // Bad groups length in measure_welded.
    bad_g := [0u32, 1u32]
    match curvature.measure_welded(verts, idx, bad_g, res, work, sides) {
        Ok(r) => check(false, 507i32)
        Err(e) => check(error_id(e) == 1u32, 508i32)
    }

    // Index out of range.
    bad_idx := [0u32, 1u32, 3u32]
    match curvature.measure(verts, bad_idx, res, work, sides) {
        Ok(r) => check(false, 509i32)
        Err(e) => check(error_id(e) == 2u32, 510i32)
    }

    // Group out of range.
    oob_g := [0u32, 1u32, 3u32]
    match curvature.measure_welded(verts, idx, oob_g, res, work, sides) {
        Ok(r) => check(false, 511i32)
        Err(e) => check(error_id(e) == 2u32, 512i32)
    }

    // Non-finite position (NaN, +Inf, -Inf), including unused vertex.
    nan := 0.0f32 / 0.0f32
    inf := 1.0f32 / 0.0f32
    for bad in [nan, inf, -inf] {
        var nf: [4]scene.Vertex = [verts[0usize], verts[1usize], verts[2usize], vtx(0.0f32, bad, 0.0f32)]
        var nf_res: [4]curvature.Vertex = [sentinel, sentinel, sentinel, sentinel]
        var nf_work: [4]curvature.Sum = zero()
        match curvature.measure(nf, idx, nf_res, nf_work, sides) {
            Ok(r) => check(false, 513i32)
            Err(e) => check(error_id(e) == 3u32, 514i32)
        }
        check(nf_res[0usize].defect == 8.0f64 && nf_res[3usize].defect == 8.0f64, 515i32)
    }

    // Scratch capacity too small (work and sides).
    match curvature.measure(verts, idx, res, work[0usize:2usize], sides) {
        Ok(r) => check(false, 516i32)
        Err(e) => check(error_id(e) == 5u32, 517i32)
    }
    match curvature.measure(verts, idx, res, work, sides[0usize:2usize]) {
        Ok(r) => check(false, 518i32)
        Err(e) => check(error_id(e) == 5u32, 519i32)
    }
    check(res[0usize].defect == 8.0f64 && work[0usize].faces == 99usize && sides[0usize].a == 42u32, 520i32)
}

func main() -> i32 {
    test_plane()
    test_sphere()
    test_integrated_defects()
    test_welding_and_edge_cases()
    test_invalid_and_atomic()
    print_str("ok\n")
    return 0i32
}
`

// TestCurvatureSuite runs the analytic plane, sphere, integrated defect,
// topology, welding, degenerate and invalid-input checks in the interpreter,
// Go native release build, and self-hosted debug/release builds.
func TestCurvatureSuite(t *testing.T) {
	if got := string(interpretProgram(t, "curvature_suite.kern", curvatureSuite)); got != "ok\n" {
		t.Fatalf("interpreter: got %q, want %q", got, "ok\n")
	}
	if !native.Available() {
		t.Skip("clang not available")
	}
	goBin := filepath.Join(t.TempDir(), "curvature_suite_go")
	if ds, err := native.Build([]*source.File{{Name: "curvature_suite.kern", Bytes: []byte(curvatureSuite)}}, goBin, native.Options{Opt: "release"}); err != nil || len(ds) != 0 {
		t.Fatalf("go native build: %v\n%s", err, render(ds))
	}
	if out, err := exec.CommandContext(t.Context(), goBin).CombinedOutput(); err != nil || string(out) != "ok\n" {
		t.Fatalf("go native run: %v\n%s", err, out)
	}

	front := frontBinary(t)
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	srcPath := filepath.Join(t.TempDir(), "curvature_suite.kern")
	if err := os.WriteFile(srcPath, []byte(curvatureSuite), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, opt := range []string{"debug", "release"} {
		t.Run("selfhost/"+opt, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
			defer cancel()
			exe := filepath.Join(t.TempDir(), "curvature_suite")
			build := exec.CommandContext(ctx, front, "build", "--human", "--opt="+opt, "-o", exe, srcPath)
			build.Env = append(os.Environ(), "KERN_ROOT="+root)
			if out, err := build.CombinedOutput(); err != nil {
				t.Fatalf("selfhost build: %v\n%s", err, out)
			}
			if out, err := exec.CommandContext(ctx, exe).CombinedOutput(); err != nil || string(out) != "ok\n" {
				t.Fatalf("selfhost run: %v\n%s", err, out)
			}
		})
	}
}

type curvatureCase struct {
	Positions [][3]float32
	Indices   []int
	Manifold  bool
	Chi       int
}

type refVertex struct {
	kind     int
	angleSum float64
	defect   float64
	area     float64
	hasK     bool
	k        float64
}

type refReport struct {
	triangles, skipped, interior, boundary, nonmanifold, isolated int
	boundaryEdges, nonmanifoldEdges, flipped                      int
	area, interiorDefect, boundaryDefect, totalDefect             float64
	vertices                                                      []refVertex
}

// referenceCurvature is an independent Go implementation of angle-defect
// discrete Gaussian curvature with mixed Voronoi dual areas.
func referenceCurvature(c *curvatureCase) refReport {
	const flat = 0x1p-20
	n := len(c.Positions)
	rep := refReport{triangles: len(c.Indices) / 3, vertices: make([]refVertex, n)}
	faces := make([]int, n)
	boundaryDeg := make([]int, n)
	nonmanifold := make([]bool, n)

	type side struct {
		a, b    int
		forward bool
	}
	var sides []side

	sub := func(a, b [3]float64) [3]float64 { return [3]float64{a[0] - b[0], a[1] - b[1], a[2] - b[2]} }
	dot := func(a, b [3]float64) float64 { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }
	cross := func(a, b [3]float64) [3]float64 {
		return [3]float64{a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]}
	}
	norm := func(a [3]float64) float64 { return math.Sqrt(dot(a, a)) }
	wide := func(p [3]float32) [3]float64 { return [3]float64{float64(p[0]), float64(p[1]), float64(p[2])} }

	for t := 0; t < len(c.Indices); t += 3 {
		cs := [3]int{c.Indices[t], c.Indices[t+1], c.Indices[t+2]}
		if cs[0] == cs[1] || cs[1] == cs[2] || cs[2] == cs[0] {
			rep.skipped++
			continue
		}
		p, q, r := wide(c.Positions[cs[0]]), wide(c.Positions[cs[1]]), wide(c.Positions[cs[2]])
		ab, ac := sub(q, p), sub(r, p)
		bc := sub(ac, ab)
		longest := math.Sqrt(max(dot(ab, ab), max(dot(ac, ac), dot(bc, bc))))
		if longest == 0 {
			rep.skipped++
			continue
		}
		for k := range 3 {
			ab[k] /= longest
			ac[k] /= longest
			bc[k] /= longest
		}
		area2 := norm(cross(ab, ac))
		if area2 <= flat {
			rep.skipped++
			continue
		}
		dotA := dot(ab, ac)
		dotB := -dot(ab, bc)
		dotC := dot(ac, bc)
		angles := [3]float64{
			math.Atan2(area2, dotA),
			math.Atan2(area2, dotB),
			math.Atan2(area2, dotC),
		}
		scale2 := longest * longest
		var areas [3]float64
		full := 0.5 * area2 * scale2
		switch {
		case dotA <= 0:
			areas = [3]float64{0.5 * full, 0.25 * full, 0.25 * full}
		case dotB <= 0:
			areas = [3]float64{0.25 * full, 0.5 * full, 0.25 * full}
		case dotC <= 0:
			areas = [3]float64{0.25 * full, 0.25 * full, 0.5 * full}
		default:
			lab2, lac2, lbc2 := dot(ab, ab), dot(ac, ac), dot(bc, bc)
			cotA, cotB, cotC := dotA/area2, dotB/area2, dotC/area2
			areas = [3]float64{
				0.125 * (lab2*cotC + lac2*cotB) * scale2,
				0.125 * (lab2*cotC + lbc2*cotA) * scale2,
				0.125 * (lac2*cotB + lbc2*cotA) * scale2,
			}
		}
		for j := range 3 {
			u := cs[j]
			v := cs[(j+1)%3]
			rep.vertices[u].angleSum += angles[j]
			rep.vertices[u].area += areas[j]
			faces[u]++
			if u < v {
				sides = append(sides, side{u, v, true})
			} else {
				sides = append(sides, side{v, u, false})
			}
		}
	}

	sort.Slice(sides, func(i, j int) bool {
		if sides[i].a != sides[j].a {
			return sides[i].a < sides[j].a
		}
		return sides[i].b < sides[j].b
	})
	for i := 0; i < len(sides); {
		j := i + 1
		for j < len(sides) && sides[j].a == sides[i].a && sides[j].b == sides[i].b {
			j++
		}
		a, b := sides[i].a, sides[i].b
		switch j - i {
		case 1:
			rep.boundaryEdges++
			boundaryDeg[a]++
			boundaryDeg[b]++
		case 2:
			if sides[i].forward == sides[i+1].forward {
				rep.flipped++
			}
		default:
			rep.nonmanifoldEdges++
			nonmanifold[a] = true
			nonmanifold[b] = true
		}
		i = j
	}

	for i := range n {
		v := &rep.vertices[i]
		rep.area += v.area
		switch {
		case faces[i] == 0:
			v.kind = 3
			rep.isolated++
		case nonmanifold[i] || (boundaryDeg[i] != 0 && boundaryDeg[i] != 2):
			v.kind = 2
			rep.nonmanifold++
		case boundaryDeg[i] == 2:
			v.kind = 1
			v.defect = math.Pi - v.angleSum
			rep.boundary++
			rep.boundaryDefect += v.defect
		default:
			v.kind = 0
			v.defect = 2*math.Pi - v.angleSum
			if v.area > 0 {
				v.hasK = true
				v.k = v.defect / v.area
			}
			rep.interior++
			rep.interiorDefect += v.defect
		}
	}
	rep.totalDefect = rep.interiorDefect + rep.boundaryDefect
	return rep
}

const curvatureDriver = `module driver
import "std/curvature"
import "std/io"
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

func kind_code(k: curvature.Kind) -> u64 {
    match k {
        Interior => return 0u64
        Boundary => return 1u64
        Nonmanifold => return 2u64
        Isolated => return 3u64
    }
}

func put_u(s: edit[str.String], x: usize) { s.push_u64(u64(x)); s.push_str(" ") }
func put_f(s: edit[str.String], x: f64) { s.push_f64(x); s.push_str(" ") }

func one(buf: view[]u8, pos: edit[usize], s: edit[str.String]) {
    var vertices: [264]scene.Vertex = zero()
    var indices: [1600]u32 = zero()
    var results: [264]curvature.Vertex = zero()
    var work: [264]curvature.Sum = zero()
    var sides: [1600]curvature.Side = zero()
    n := usize(number(buf, pos))
    m := usize(number(buf, pos))
    for i in 0usize..n {
        x := f32(number(buf, pos))
        y := f32(number(buf, pos))
        z := f32(number(buf, pos))
        vertices[i].position = scene.xyz(x, y, z)
    }
    for i in 0usize..m { indices[i] = u32(number(buf, pos)) }
    match curvature.measure(vertices[0usize:n], indices[0usize:m], results[0usize:n], work[0usize:n], sides[0usize:m]) {
        Ok(r) => {
            put_u(s, r.triangles)
            put_u(s, r.skipped)
            put_u(s, r.interior)
            put_u(s, r.boundary)
            put_u(s, r.nonmanifold)
            put_u(s, r.isolated)
            put_u(s, r.boundary_edges)
            put_u(s, r.nonmanifold_edges)
            put_u(s, r.flipped)
            put_f(s, r.area)
            put_f(s, r.interior_defect)
            put_f(s, r.boundary_defect)
            put_f(s, r.total_defect)
            s.push_str("\n")
            for i in 0usize..n {
                v := results[i]
                s.push_u64(kind_code(v.kind))
                s.push_str(" ")
                put_f(s, v.angle_sum)
                put_f(s, v.defect)
                put_f(s, v.area)
                match v.gaussian {
                    Some(k) => { s.push_str("1 "); put_f(s, k) }
                    None => s.push_str("0 0 ")
                }
                s.push_str("\n")
            }
        }
        Err(e) => trap()
    }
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

func randomCurvatureCase(rng *rand.Rand, index int) *curvatureCase {
	switch index % 4 {
	case 0:
		// Closed bumpy octasphere at varying scales and translations (chi = 2).
		pts, idx := octasphere(rng.Intn(4))
		scale := math.Ldexp(1, rng.Intn(80)-40)
		offset := [3]float64{}
		if rng.Intn(2) == 0 {
			far := math.Ldexp(1, rng.Intn(12))
			for k := range offset {
				offset[k] = (2*rng.Float64() - 1) * far
			}
		}
		c := &curvatureCase{Manifold: true, Chi: 2}
		for _, p := range pts {
			r := 0.7 + 0.6*rng.Float64()
			var q [3]float32
			for k := range 3 {
				q[k] = float32((p[k]*r + offset[k]) * scale)
			}
			c.Positions = append(c.Positions, q)
		}
		for t := 0; t < len(idx); t += 3 {
			a, b, d := idx[t], idx[t+1], idx[t+2]
			if rng.Intn(5) == 0 {
				b, d = d, b
			}
			c.Indices = append(c.Indices, a, b, d)
		}
		return c
	case 1:
		// Open bumpy heightfield patch (chi = 1).
		g := 3 + rng.Intn(5)
		c := &curvatureCase{Manifold: true, Chi: 1}
		for r := range g {
			for col := range g {
				z := 0.4 * (2*rng.Float64() - 1)
				c.Positions = append(c.Positions, [3]float32{float32(col), float32(r), float32(z)})
			}
		}
		for r := range g - 1 {
			for col := range g - 1 {
				a := r*g + col
				b, d, e := a+1, a+g, a+g+1
				c.Indices = append(c.Indices, a, b, e, a, e, d)
			}
		}
		return c
	case 2:
		// Closed octasphere with extra isolated vertex and degenerate triangles.
		pts, idx := octasphere(rng.Intn(3))
		c := &curvatureCase{Manifold: true, Chi: 2}
		for _, p := range pts {
			c.Positions = append(c.Positions, [3]float32{float32(p[0]), float32(p[1]), float32(p[2])})
		}
		c.Positions = append(c.Positions, [3]float32{5, 5, 5})
		c.Indices = append(c.Indices, idx...)
		// Repeated-corner and collinear degenerate triangles.
		c.Indices = append(c.Indices, 0, 1, 1, 2, 2, 2)
		return c
	default:
		// Mixed mesh with non-manifold fin or bowtie pinch.
		c := &curvatureCase{Manifold: false}
		pts, idx := octasphere(1)
		for _, p := range pts {
			c.Positions = append(c.Positions, [3]float32{float32(p[0]), float32(p[1]), float32(p[2])})
		}
		c.Indices = append(c.Indices, idx...)
		// Add an extra fin triangle on an existing edge (idx[0], idx[1]).
		finIdx := len(c.Positions)
		c.Positions = append(c.Positions, [3]float32{2.5, 0.3, -0.4})
		c.Indices = append(c.Indices, idx[0], idx[1], finIdx)
		return c
	}
}

// TestCurvatureOracle compares std/curvature on 160 diverse random meshes
// (closed, open, scaled, translated, degenerate, flipped, non-manifold)
// against an independent Go reference, plus octasphere valence-4/6 pointwise
// sphere convergence and Gauss-Bonnet checks.
func TestCurvatureOracle(t *testing.T) {
	if !native.Available() {
		t.Skip("clang not available")
	}
	rng := rand.New(rand.NewSource(20270101))
	cases := make([]*curvatureCase, 160)
	for i := range cases {
		cases[i] = randomCurvatureCase(rng, i)
	}
	// Append exact unit octasphere at level 3 (258 vertices) to verify
	// pointwise convergence at valence-4 and valence-6 sphere vertices.
	octPts, octIdx := octasphere(3)
	octCase := &curvatureCase{Manifold: true, Chi: 2, Indices: octIdx}
	for _, p := range octPts {
		octCase.Positions = append(octCase.Positions, [3]float32{float32(p[0]), float32(p[1]), float32(p[2])})
	}
	cases = append(cases, octCase)

	var input strings.Builder
	fmt.Fprintln(&input, len(cases))
	for _, c := range cases {
		fmt.Fprintln(&input, len(c.Positions), len(c.Indices))
		for _, p := range c.Positions {
			fmt.Fprintln(&input, float64(p[0]), float64(p[1]), float64(p[2]))
		}
		for _, i := range c.Indices {
			fmt.Fprintln(&input, i)
		}
	}

	bin := filepath.Join(t.TempDir(), "curvature-oracle")
	if ds, err := native.Build([]*source.File{{Name: "driver.kern", Bytes: []byte(curvatureDriver)}}, bin, native.Options{Opt: "release"}); err != nil || len(ds) != 0 {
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
	lineAt := 0

	var worstDefect, worstAreaRel, worstKRel float64
	var seen struct{ closed, open, degenerate, nonmanifold int }
	for ci, c := range cases {
		want := referenceCurvature(c)
		if lineAt >= len(lines) {
			t.Fatalf("case %d: truncated output", ci)
		}
		rf := strings.Fields(lines[lineAt])
		lineAt++
		if len(rf) != 13 {
			t.Fatalf("case %d: report has %d fields, want 13", ci, len(rf))
		}
		gotInts := make([]int, 9)
		for k := range 9 {
			gotInts[k] = int(parseOracleFloat(t, rf[k], "report int"))
		}
		wantInts := []int{want.triangles, want.skipped, want.interior, want.boundary, want.nonmanifold, want.isolated, want.boundaryEdges, want.nonmanifoldEdges, want.flipped}
		for k := range wantInts {
			if gotInts[k] != wantInts[k] {
				t.Fatalf("case %d: report int[%d]=%d, want %d", ci, k, gotInts[k], wantInts[k])
			}
		}
		gotArea := parseOracleFloat(t, rf[9], "area")
		gotIntDef := parseOracleFloat(t, rf[10], "interior_defect")
		gotBndDef := parseOracleFloat(t, rf[11], "boundary_defect")
		gotTotDef := parseOracleFloat(t, rf[12], "total_defect")

		if want.area > 0 {
			worstAreaRel = max(worstAreaRel, math.Abs(gotArea-want.area)/want.area)
		}
		worstDefect = max(worstDefect, math.Abs(gotIntDef-want.interiorDefect))
		worstDefect = max(worstDefect, math.Abs(gotBndDef-want.boundaryDefect))
		worstDefect = max(worstDefect, math.Abs(gotTotDef-want.totalDefect))

		if c.Manifold && want.skipped == 0 || (c.Manifold && ci%4 == 2) {
			gb := 2 * math.Pi * float64(c.Chi)
			if math.Abs(gotTotDef-gb) > 1e-10 {
				t.Errorf("case %d (chi=%d): total_defect=%g, want %g", ci, c.Chi, gotTotDef, gb)
			}
		}
		if want.boundary == 0 && want.nonmanifold == 0 {
			seen.closed++
		}
		if want.boundary > 0 {
			seen.open++
		}
		if want.skipped > 0 {
			seen.degenerate++
		}
		if want.nonmanifold > 0 {
			seen.nonmanifold++
		}

		var octWorstK float64
		for vi := range len(c.Positions) {
			if lineAt >= len(lines) {
				t.Fatalf("case %d vertex %d: truncated output", ci, vi)
			}
			vf := strings.Fields(lines[lineAt])
			lineAt++
			if len(vf) != 6 {
				t.Fatalf("case %d vertex %d: %d fields, want 6", ci, vi, len(vf))
			}
			gk := int(parseOracleFloat(t, vf[0], "kind"))
			gAng := parseOracleFloat(t, vf[1], "angle_sum")
			gDef := parseOracleFloat(t, vf[2], "defect")
			gArea := parseOracleFloat(t, vf[3], "area")
			gHasK := int(parseOracleFloat(t, vf[4], "has_k")) == 1
			gK := parseOracleFloat(t, vf[5], "k")
			wv := want.vertices[vi]
			if gk != wv.kind || gHasK != wv.hasK {
				t.Fatalf("case %d vertex %d: kind/hasK=(%d,%v), want (%d,%v)", ci, vi, gk, gHasK, wv.kind, wv.hasK)
			}
			worstDefect = max(worstDefect, math.Abs(gAng-wv.angleSum), math.Abs(gDef-wv.defect))
			if wv.area > 0 {
				worstAreaRel = max(worstAreaRel, math.Abs(gArea-wv.area)/wv.area)
			}
			if gHasK {
				denom := max(1.0, math.Abs(wv.k))
				worstKRel = max(worstKRel, math.Abs(gK-wv.k)/denom)
				if ci == len(cases)-1 {
					octWorstK = max(octWorstK, math.Abs(gK-1.0))
				}
			}
		}
		if ci == len(cases)-1 {
			t.Logf("unit octasphere level 3 (valence 4 & 6): max |K - 1| = %.5f", octWorstK)
			if octWorstK > 0.03 {
				t.Errorf("unit octasphere level 3: max |K - 1| = %.5f, want <= 0.03", octWorstK)
			}
		}
	}
	if lineAt != len(lines) {
		t.Fatalf("consumed %d of %d output lines", lineAt, len(lines))
	}
	t.Logf("seen %+v, worst defect=%g areaRel=%g kRel=%g", seen, worstDefect, worstAreaRel, worstKRel)
	if worstDefect > 1e-11 || worstAreaRel > 1e-12 || worstKRel > 1e-11 {
		t.Errorf("oracle mismatch too large: defect=%g areaRel=%g kRel=%g", worstDefect, worstAreaRel, worstKRel)
	}
	if seen.closed < 40 || seen.open < 40 || seen.degenerate < 30 || seen.nonmanifold < 30 {
		t.Errorf("too few mesh categories covered: %+v", seen)
	}
}

const curvatureLibrary = `module lib
import "std/curvature"
import "std/scene"

contract { requires "vertices addresses n vertices, indices addresses m u32s, out addresses 4 f64s, all aligned and apart" }
func run(vertices: RawPtr[scene.Vertex], n: usize, indices: RawPtr[u32], m: usize, out_: RawPtr[f64]) -> u32 {
    if n > 258usize || m > 1536usize { return 0u32 }
    var res: [258]curvature.Vertex = zero()
    var work: [258]curvature.Sum = zero()
    var sides: [1536]curvature.Side = zero()
    unsafe {
        with v := ptr_view_seq(vertices, n) {
            with i := ptr_view_seq(indices, m) {
                with o := ptr_edit_seq(out_, 4usize) {
                    match curvature.measure(v, i, res[0usize:n], work[0usize:n], sides[0usize:m]) {
                        Ok(r) => {
                            o[0usize] = r.area
                            o[1usize] = r.interior_defect
                            o[2usize] = r.boundary_defect
                            o[3usize] = r.total_defect
                            return 4u32
                        }
                        Err(e) => return 0u32
                    }
                }
            }
        }
    }
}

extern "C" func curvature_measure(vertices: RawPtr[scene.Vertex], n: usize, indices: RawPtr[u32], m: usize, out_: RawPtr[f64]) -> u32 {
    return run(vertices, n, indices, m, out_)
}
`

const curvatureWasmHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";

const cases = %s, want = %s;
const [path, arch] = process.argv.slice(1), word = arch === "wasm64" ? BigInt : Number;
const lib = openLibrary(new WebAssembly.Module(readFileSync(path)), {curvature_measure: Array(5).fill("usize")}, arch, {curvature_measure: "u32"});
const at = [0, 32, 32 + 24 * 258, 32 + 24 * 258 + 4 * 1536];
const base = lib.reserve(at[3]), mem = lib.view(base, at[3]);
const data = new DataView(mem.buffer, mem.byteOffset, at[3]);
const p = i => base + word(at[i]);
function measure(positions, indices) {
  positions.forEach((v, i) => v.forEach((x, k) => data.setFloat32(at[1] + 24 * i + 4 * k, x, true)));
  indices.forEach((x, i) => data.setUint32(at[2] + 4 * i, x, true));
  const n = lib.call("curvature_measure", p(1), word(positions.length), p(2), word(indices.length), p(0));
  return Array.from({length: n}, (_, i) => data.getFloat64(8 * i, true));
}
cases.forEach((c, k) => assert.deepEqual(measure(c.Positions, c.Indices), want[k], "mesh " + k));
assert.deepEqual(measure([[0, 0, 0], [1, 0, 0], [0, 1, 0]], [0, 1]), []);
assert.deepEqual(measure([[0, 0, 0], [1, 0, 0], [0, 1, 0]], [0, 1, 3]), []);
for (const x of [NaN, Infinity, -Infinity]) assert.deepEqual(measure([[0, 0, 0], [1, 0, 0], [0, x, 0]], [0, 1, 2]), []);
`

// TestCurvatureWasm verifies wasm32 and wasm64 builds give bit-identical
// results to native code.
func TestCurvatureWasm(t *testing.T) {
	if !native.Available() {
		t.Skip("clang not available")
	}
	rng := rand.New(rand.NewSource(99))
	cases := make([]*curvatureCase, 24)
	for i := range cases {
		cases[i] = randomCurvatureCase(rng, i)
	}
	var input strings.Builder
	fmt.Fprintln(&input, len(cases))
	for _, c := range cases {
		fmt.Fprintln(&input, len(c.Positions), len(c.Indices))
		for _, p := range c.Positions {
			fmt.Fprintln(&input, float64(p[0]), float64(p[1]), float64(p[2]))
		}
		for _, i := range c.Indices {
			fmt.Fprintln(&input, i)
		}
	}
	bin := filepath.Join(t.TempDir(), "curvature-wasm-ref")
	if ds, err := native.Build([]*source.File{{Name: "driver.kern", Bytes: []byte(curvatureDriver)}}, bin, native.Options{Opt: "release"}); err != nil || len(ds) != 0 {
		t.Fatalf("build: %v\n%s", err, render(ds))
	}
	cmd := exec.CommandContext(t.Context(), bin)
	cmd.Stdin = strings.NewReader(input.String())
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("driver: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	want := make([][4]float64, len(cases))
	lineAt := 0
	for ci, c := range cases {
		rf := strings.Fields(lines[lineAt])
		lineAt++
		for k := range 4 {
			want[ci][k] = parseOracleFloat(t, rf[9+k], "wasm ref")
		}
		lineAt += len(c.Positions)
	}
	data, err := json.Marshal(cases)
	if err != nil {
		t.Fatal(err)
	}
	wantJSON, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	testWasmStdLibrary(t, curvatureLibrary, fmt.Sprintf(curvatureWasmHost, data, wantJSON))
}

// TestCurvatureFreestanding fails if std/curvature gains a hosted dependency.
func TestCurvatureFreestanding(t *testing.T) {
	_, write, run := selfhostJSONProject(t)
	write("lib.kern", curvatureLibrary)
	write("kern.mod", `{"entry":"lib.kern","env":"freestanding"}`)
	for _, level := range []string{"debug", "release"} {
		run(0, new(any), "check", "--env=freestanding", "--opt="+level)
	}
}
