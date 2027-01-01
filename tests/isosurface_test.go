package tests

import "testing"

// Exercise the full path from a signed distance function to indexed scene data.
func TestIsosurfaceWasm(t *testing.T) {
	testWasmStdLibrary(t, `module lib
import "std/geometry"
import "std/isosurface"
import "std/mesh"
import "std/scene"
import "std/sdf"

extern "C" func sphere_indices(radius: f64) -> u32 {
    grid := isosurface.Grid {
        origin: geometry.vec3(-1.0f64, -1.0f64, -1.0f64),
        spacing: geometry.vec3(1.0f64, 1.0f64, 1.0f64),
        nx: 3usize, ny: 3usize, nz: 3usize,
    }
    var samples: [27]f64 = zero()
    var work: [144]u32 = zero()
    var vertices: [14]scene.Vertex = zero()
    var indices: [72]u32 = zero()
    var sums: [14]mesh.Sum = zero()
    match isosurface.sample(grid, |p| sdf.sphere(p, geometry.vec3(0.0f64, 0.0f64, 0.0f64), radius), samples) {
        Ok(done) => { }
        Err(e) => return 1u32
    }
    match isosurface.extract(grid, samples, vertices, indices, work) {
        Ok(size) => {
            if size.open != 0usize { return 2u32 }
            if size.vertices == 0usize { return 0u32 }
            expect(size.vertices == 14usize && size.indices == 72usize)
            match mesh.normals(vertices, indices, sums) {
                Ok(report) => expect(report.fallbacks == 0usize)
                Err(e) => return 3u32
            }
            return u32(size.indices)
        }
        Err(e) => return 4u32
    }
}
`, `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";
const [path, arch] = process.argv.slice(1);
const lib = openLibrary(new WebAssembly.Module(readFileSync(path)),
  {sphere_indices:["f64"]}, arch, {sphere_indices:"u32"});
assert.equal(lib.call("sphere_indices", 0.5), 72);
assert.equal(lib.call("sphere_indices", -1), 0);
assert.equal(lib.call("sphere_indices", 0.25), 72);
`)
}
