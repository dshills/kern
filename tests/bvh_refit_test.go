package tests

import "testing"

func TestBVHRefit(t *testing.T) {
	if got := runBVHProgram(t, buildBVHProgram(t, "refit", bvhRefitDriver)); got != "ok" {
		t.Fatalf("refit driver printed %q", got)
	}
}

const bvhRefitDriver = `module driver
import "std/bvh"
import "std/geometry"
import "std/spatial"

func built(p: view[]geometry.Vec3, ids: view[]u32) -> bvh.Bvh {
    match bvh.Bvh.build(p, ids) {
        Ok(mesh) => return mesh
        Err(e) => trap_kind(explicit)
    }
}

// Shuffle the triangles across leaf boundaries, collapse them all onto a
// point for one frame, then expand again. Each frame moves beyond the last.
func deform(p: edit[]geometry.Vec3, frame: usize) {
    for i in 0usize..32usize {
        x := f64((i * (frame * 2usize + 7usize)) % 32usize) * 4.0f64
        z := f64(frame * 16usize + i % 7usize)
        a := geometry.vec3(x, 0.0f64, z)
        p[i * 3usize] = a
        p[i * 3usize + 1usize] = geometry.vec3(x + 2.0f64, 0.0f64, z)
        p[i * 3usize + 2usize] = geometry.vec3(x, 2.0f64, z)
    }
    if frame == 4usize {
        for i in 0usize..96usize { p[i] = geometry.vec3(1.0f64, 1.0f64, 64.0f64) }
    }
}

func main() -> i32 {
    var p: [97]geometry.Vec3 = zero()
    var ids: [96]u32 = zero()
    for i in 0usize..96usize { ids[i] = u32(i) }
    deform(p, 0usize)
    p[96usize].x = bvh.infinity // unused
    mesh := built(p, ids)
    storage := mesh.bytes()
    var nodes: [32]bvh.Node = zero()
    var triangles: [32]bvh.Triangle = zero()
    var used: usize = 0usize
    match bvh.build_into(p, ids, nodes, triangles) {
        Ok(n) => { used = n }
        Err(e) => return 1i32
    }
    expect(used > 3usize)
    initial := nodes
    order := triangles
    for frame in 1usize..10usize {
        deform(p, frame)
        fresh := built(p, ids)
        expect(mesh.refit(p, ids) == Ok(()))
        expect(bvh.refit_in(nodes[0usize:used], triangles, p, ids) == Ok(()))
        expect(mesh.bytes() == storage && mesh.bounds() == fresh.bounds())
        expect(Some(nodes[0usize].bounds) == fresh.bounds())
        for i in 0usize..used {
            expect(nodes[i].link == initial[i].link && nodes[i].count == initial[i].count)
            link := usize(nodes[i].link)
            if nodes[i].count == 0u32 {
                expect(nodes[i].bounds == bvh.union_of(nodes[i + 1usize].bounds, nodes[link].bounds))
            } else {
                var box: spatial.Aabb = bvh.nothing()
                for j in link..link + usize(nodes[i].count) {
                    box = bvh.union_of(box, triangles[j].bounds())
                }
                expect(nodes[i].bounds == box)
            }
        }
        for i in 0usize..32usize { expect(triangles[i].index == order[i].index) }
        for i in 0usize..64usize {
            origin := geometry.vec3(f64(i) * 2.0f64 + 0.5f64, 0.5f64, 160.0f64)
            ray := spatial.Ray { origin: origin, direction: geometry.vec3(0.0f64, 0.0f64, -1.0f64) }
            hit := fresh.nearest(ray, spatial.forward())
            point := fresh.closest(origin)
            expect(mesh.nearest(ray, spatial.forward()) == hit)
            expect(mesh.closest(origin) == point)
            expect(bvh.nearest_in(nodes[0usize:used], triangles, ray, spatial.forward()) == hit)
            expect(bvh.closest_in(nodes[0usize:used], triangles, origin) == point)
        }
    }

    before := nodes
    corners := triangles
    deform(p, 10usize)
    expect(mesh.refit(p, ids[0usize:95usize]) == Err(bvh.RefitError.Invalid(bvh.Error.Partial(95usize))))
    expect(mesh.refit(p, ids[0usize:93usize]) == Err(bvh.RefitError.CountMismatch(32usize)))
    ids[95usize] = 97u32
    expect(bvh.refit_in(nodes[0usize:used], triangles, p, ids) == Err(bvh.RefitError.Invalid(bvh.Error.BadIndex(95usize))))
    expect(nodes == before && triangles == corners)
    ids[95usize] = 95u32
    p[95usize].y = bvh.infinity
    expect(bvh.refit_in(nodes[0usize:used], triangles, p, ids) == Err(bvh.RefitError.Invalid(bvh.Error.BadPosition(95usize))))
    expect(nodes == before && triangles == corners)

    p[95usize].y = 0.0f64 / 0.0f64
    expect(mesh.refit(p, ids) == Err(bvh.RefitError.Invalid(bvh.Error.BadPosition(95usize))))
    expect(mesh.bounds() == Some(before[0usize].bounds))

    empty := built(p, ids[0usize:0usize])
    expect(empty.refit(p, ids[0usize:0usize]) == Ok(()))
    expect(empty.bounds() == None && empty.closest(p[0usize]) == None)
    down := spatial.Ray { origin: p[0usize], direction: geometry.vec3(0.0f64, 0.0f64, -1.0f64) }
    expect(empty.nearest(down, spatial.forward()) == None)
    expect(empty.refit(p, ids) == Err(bvh.RefitError.CountMismatch(0usize)))
    print_str("ok")
    return 0i32
}
`

// Exercise the caller-owned path on targets without a heap, with shared
// vertices and a single leaf.
func TestBVHRefitWasm(t *testing.T) {
	testWasmStdLibrary(t, `module lib
import "std/bvh"
import "std/geometry"
import "std/spatial"

extern "C" func lift(z: f64) -> f64 {
    var p: [4]geometry.Vec3 = zero()
    ids := [0u32, 1u32, 2u32, 0u32, 2u32, 3u32]
    var nodes: [2]bvh.Node = zero()
    var triangles: [2]bvh.Triangle = zero()
    match bvh.build_into(p, ids, nodes, triangles) {
        Err(e) => return -1.0f64
        Ok(used) => {
            p[0usize] = geometry.vec3(0.0f64, 0.0f64, z)
            p[1usize] = geometry.vec3(1.0f64, 0.0f64, z)
            p[2usize] = geometry.vec3(1.0f64, 1.0f64, z)
            p[3usize] = geometry.vec3(0.0f64, 1.0f64, z)
            match bvh.refit_in(nodes[0usize:used], triangles, p, ids) {
                Err(e) => return -2.0f64
                Ok(u) => {
                    ray := spatial.Ray { origin: geometry.vec3(0.25f64, 0.75f64, 10.0f64), direction: geometry.vec3(0.0f64, 0.0f64, -1.0f64) }
                    match bvh.nearest_in(nodes[0usize:used], triangles, ray, spatial.forward()) {
                        Some(h) => { if h.triangle == 1usize { return h.t } }
                        None => { }
                    }
                }
            }
        }
    }
    return -3.0f64
}
`, `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";
const [path, arch] = process.argv.slice(1);
const lib = openLibrary(readFileSync(path), {lift: ["f64"]}, arch, {lift: "f64"});
assert.equal(lib.call("lift", 6), 4);
`)
}
