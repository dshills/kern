package tests

import (
	"testing"

	"github.com/dshills/kern/compiler/source"
)

func TestMeshletRefit(t *testing.T) {
	const name = "meshlet_refit_test.kern"
	const want = "refit\n"
	if got := string(interpretProgram(t, name, meshletRefitProgram)); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	files := []*source.File{{Name: name, Bytes: []byte(meshletRefitProgram)}}
	for _, level := range []string{"debug", "release"} {
		t.Run(level, func(t *testing.T) {
			nativeRunOpt(t, files, header{}, []byte(want), nil, 0, level)
		})
	}
}

func TestWasmMeshletRefit(t *testing.T) {
	testWasmStdLibrary(t, meshletRefitChecks+`
extern "C" func check_refit() -> u32 {
    run_checks()
    return 1u32
}
`, `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";
const [path, arch] = process.argv.slice(1);
const lib = openLibrary(readFileSync(path), {check_refit: []}, arch, {check_refit: "u32"});
assert.equal(lib.call("check_refit"), 1);
`)
}

const meshletRefitChecks = `module lib
import "std/frustum"
import "std/linalg"
import "std/meshlet"
import "std/scene"

func require(ok: bool) { if !ok { trap() } }

func same(a: meshlet.Cluster, b: meshlet.Cluster) {
    require(a.vertex_offset == b.vertex_offset && a.vertex_count == b.vertex_count)
    require(a.index_offset == b.index_offset && a.triangle_count == b.triangle_count)
    lo := a.bounds.min
    hi := a.bounds.max
    require(lo.x == b.bounds.min.x && lo.y == b.bounds.min.y && lo.z == b.bounds.min.z)
    require(hi.x == b.bounds.max.x && hi.y == b.bounds.max.y && hi.z == b.bounds.max.z)
}

func draws(cs: view[]meshlet.Cluster, f: frustum.Frustum, output: edit[]meshlet.IndexRange) -> usize {
    match meshlet.visible_ranges(cs, 24usize, f, output) {
        Err(e) => trap()
        Ok(n) => return n
    }
}

func surface(f: frustum.Frustum) {
    // Four quads sharing edges. The middle two move beyond the far plane.
    ids := [0u32,5u32,1u32, 1u32,5u32,6u32, 1u32,6u32,2u32, 2u32,6u32,7u32,
            2u32,7u32,3u32, 3u32,7u32,8u32, 3u32,8u32,4u32, 4u32,8u32,9u32]
    limits := meshlet.Limits { vertices: 4usize, triangles: 2usize }
    var vs: [10]scene.Vertex = zero()
    var cs: [4]meshlet.Cluster = zero()
    var remap: [16]u32 = zero()
    var local: [24]u8 = zero()
    var work: [10]usize = zero()
    match meshlet.build(vs, ids, limits, cs, remap, local, work) {
        Err(e) => trap()
        Ok(n) => require(n.clusters == 4usize && n.vertices == 16usize)
    }
    for frame in 0usize..4usize {
        for i in 0usize..10usize {
            col := i % 5usize
            x := f32(col) * 0.5f32 - 1.0f32
            y := f32(i / 5usize) - 0.5f32
            z := x * y
            if frame == 1usize && col > 0usize && col < 4usize { z = 2.0f32 + y }
            if frame == 2usize { x = x + 4.0f32 }
            if frame == 3usize { y = 0.0f32; z = 0.0f32 }
            vs[i].position = scene.xyz(x, y, z)
        }
        match meshlet.refit(vs, remap, cs) {
            Err(e) => trap()
            Ok(done) => {}
        }
        var fresh: [4]meshlet.Cluster = zero()
        var rebuilt: [16]u32 = zero()
        match meshlet.build(vs, ids, limits, fresh, rebuilt, local, work) {
            Err(e) => trap()
            Ok(n) => require(n.clusters == 4usize)
        }
        for i in 0usize..4usize { same(cs[i], fresh[i]) }
        var a: [2]meshlet.IndexRange = zero()
        var b: [2]meshlet.IndexRange = zero()
        used := draws(cs, f, a)
        require(used == draws(fresh, f, b))
        expected := [1usize, 2usize, 0usize, 1usize]
        require(used == expected[frame])
        for i in 0usize..used {
            require(a[i].first == b[i].first && a[i].count == b[i].count)
        }
    }
}

func validation() {
    var vs: [3]scene.Vertex = zero()
    vs[0usize].position.x = 3.0f32
    vs[1usize].position.x = -4.0f32
    vs[2usize].position.z = 0.0f32 / 0.0f32
    var cs: [2]meshlet.Cluster = zero()
    remap := [0u32, 0u32, 1u32]
    match meshlet.refit(vs, remap, cs[0usize:0usize]) {
        Err(e) => trap()
        Ok(done) => {}
    }
    cs[0usize].vertex_count = 1usize
    huge := truncate[usize](18446744073709551615u64)
    for k in 0usize..7usize {
        cs[1usize].vertex_offset = 1usize
        cs[1usize].vertex_count = 2usize
        remap[2usize] = 1u32
        if k == 0usize { cs[1usize].vertex_count = 0usize }
        if k == 1usize { cs[1usize].vertex_offset = huge }
        if k == 2usize { cs[1usize].vertex_count = huge }
        if k == 3usize { cs[1usize].vertex_offset = 2usize }
        if k == 4usize { remap[2usize] = 4294967295u32 }
        if k == 5usize { remap[2usize] = 2u32 }
        if k == 6usize { vs[1usize].position.y = 1.0f32 / 0.0f32 }
        first := cs[0usize]
        last := cs[1usize]
        match meshlet.refit(vs, remap, cs) {
            Ok(done) => trap()
            Err(e) => {
                match e {
                    InvalidSpan => require(k < 4usize)
                    Index => require(k == 4usize)
                    NonFinite => require(k >= 5usize)
                }
            }
        }
        same(cs[0usize], first)
        same(cs[1usize], last)
    }
    // Only the selected one-point span matters, even with stale invalid bounds.
    remap[0usize] = 99u32
    cs[1usize].vertex_count = 1usize
    cs[1usize].bounds.min.x = 10.0f64
    match meshlet.refit(vs, remap, cs[1usize:2usize]) {
        Err(e) => trap()
        Ok(done) => require(cs[1usize].bounds.min.x == 3.0f64 && cs[1usize].bounds.max.x == 3.0f64)
    }
}

func span_limit() {
    var vs: [2]scene.Vertex = zero()
    vs[1usize].position.z = 5.0f32
    var remap: [257]u32 = zero()
    remap[255usize] = 1u32
    var cs: [1]meshlet.Cluster = zero()
    cs[0usize].vertex_count = 256usize
    match meshlet.refit(vs, remap, cs) {
        Err(e) => trap()
        Ok(done) => require(cs[0usize].bounds.max.z == 5.0f64)
    }
    cs[0usize].vertex_count = 257usize
    match meshlet.refit(vs, remap, cs) {
        Ok(done) => trap()
        Err(e) => {
            match e {
                InvalidSpan => {}
                Index => trap()
                NonFinite => trap()
            }
        }
    }
}

func run_checks() {
    match frustum.Frustum.from_matrix_webgl(linalg.Mat4.identity()) {
        Err(e) => trap()
        Ok(f) => surface(f)
    }
    validation()
    span_limit()
}
`

const meshletRefitProgram = meshletRefitChecks + `
func main() -> i32 {
    run_checks()
    print_str("refit"); println()
    return 0i32
}
`
