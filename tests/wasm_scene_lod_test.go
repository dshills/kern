package tests

import "testing"

// Feed compacted IDs directly to LOD. The first visible object changes slots
// between frames, while its accumulated delay must stay with its original ID.
func TestWasmSceneLOD(t *testing.T) {
	testWasmStdLibrary(t, `module lib
import "std/cull"
import "std/frustum"
import "std/geometry"
import "std/linalg"
import "std/lod"
import "std/spatial"

func box(x: f64) -> spatial.Aabb {
    return spatial.Aabb { min: geometry.vec3(x, 0.0f64, -0.5f64), max: geometry.vec3(x + 0.25f64, 0.0f64, -0.5f64) }
}

extern "C" func replay() -> u32 {
    matrix := linalg.Mat4.identity()
    var f: frustum.Frustum = zero()
    match frustum.Frustum.from_matrix_webgl(matrix) {
        Ok(camera) => f = camera
        Err(e) => return 1u32
    }
    var boxes: [9]spatial.Aabb = zero()
    for i in 0usize..9usize { boxes[i] = box(3.0f64) }
    boxes[8usize] = box(0.0f64)
    var nodes: [3]cull.Node = zero()
    match cull.build_into(boxes, nodes) {
        Ok(n) => expect(n == 3usize)
        Err(e) => return 2u32
    }
    var ids: [9]usize = zero()
    var levels: [2]u32 = zero()
    var tracks: [9]lod.Track = zero()
    limits := [10.0f64]
    policy := lod.Hysteresis { slack: 0.1f64, coarsen_delay: 1u32 }
    for frame in 1u32..4u32 {
        if frame == 2u32 {
            match cull.update(0usize, box(-0.75f64), boxes, nodes) {
                Ok(u) => {}
                Err(e) => return 3u32
            }
        }
        scale := 20.0f64
        if frame == 1u32 { scale = 80.0f64 }
        camera := lod.orthographic(scale, 0.1f64)
        match cull.visible_into(f, boxes, nodes, ids) {
            Err(e) => return 4u32
            Ok(s) => {
                match lod.update_visible_boxes_into(camera, matrix, boxes, ids[:s.count], limits, policy, frame, tracks, levels) {
                    Err(e) => return 5u32
                    Ok(stats) => {
                        if frame == 1u32 { expect(s.count == 1usize && levels[0usize] == 0u32) }
                        if frame == 2u32 { expect(s.count == 2usize && levels[0usize] == 1u32 && levels[1usize] == 0u32) }
                        if frame == 3u32 { expect(stats.coarsened == 1usize && levels[1usize] == 1u32) }
                    }
                }
            }
        }
    }
    return 0u32
}
`, `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";
const [path, arch] = process.argv.slice(1);
const lib = openLibrary(readFileSync(path), {replay: []}, arch, {replay: "u32"});
assert.equal(lib.call("replay"), 0);
`)
}
