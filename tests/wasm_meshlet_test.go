package tests

import "testing"

func TestWasmMeshlet(t *testing.T) {
	testWasmStdLibrary(t, wasmMeshletLibrary, wasmMeshletHost)
}

const wasmMeshletLibrary = `module lib
import "std/frustum"
import "std/linalg"
import "std/meshlet"
import "std/scene"

contract { requires "cs, remap and local address disjoint aligned writable arrays of nc, nr and nl elements" }
func pack_raw(cs: RawPtr[meshlet.Cluster], nc: usize, remap: RawPtr[u32], nr: usize, local: RawPtr[u8], nl: usize, mode: usize) -> u32 {
    var vs: [7]scene.Vertex = zero()
    for i in 0usize..7usize { vs[i].position.x = f32(i) - 2.0f32 }
    ids := [2u32,0u32,1u32, 3u32,3u32,2u32, 4u32,5u32,6u32, 2u32,1u32,0u32, 4u32,6u32,5u32, 1u32,0u32,2u32]
    limits := meshlet.Limits { vertices: 4usize, triangles: 2usize }
    var work: [7]usize = zero()
    for i in 0usize..7usize { work[i] = nc + 77usize }
    n := len(ids)
    if mode == 1usize { limits.vertices = 2usize }
    if mode == 2usize { n = n - 1usize }
    if mode == 3usize { ids[17usize] = 7u32 }
    if mode == 4usize { vs[6usize].position.z = 1.0f32 / 0.0f32 }
    unsafe {
        with c := ptr_edit_seq(cs, nc) {
        with r := ptr_edit_seq(remap, nr) {
        with l := ptr_edit_seq(local, nl) {
            match meshlet.build(vs, ids[0usize:n], limits, c, r, l, work) {
                Ok(used) => {
                    if used.clusters != 5usize || used.vertices != 16usize { return 99u32 }
                    return 0u32
                }
                Err(e) => {
                    match e {
                        InvalidLimits => return 1u32
                        Length => return 2u32
                        Index => return 3u32
                        NonFinite => return 4u32
                        Capacity => return 5u32
                    }
                }
            }
        } } }
    }
}

extern "C" func pack(cs: RawPtr[meshlet.Cluster], nc: usize, remap: RawPtr[u32], nr: usize, local: RawPtr[u8], nl: usize, mode: usize) -> u32 {
    return pack_raw(cs, nc, remap, nr, local, nl, mode)
}

contract { requires "cs addresses five readable clusters and output addresses capacity writable ranges, aligned and disjoint" }
func ranges_raw(cs: RawPtr[meshlet.Cluster], output: RawPtr[meshlet.IndexRange], capacity: usize, invalid: usize) -> u32 {
    match frustum.Frustum.from_matrix_webgl(linalg.Mat4.identity()) {
        Err(e) => return 99u32
        Ok(f) => {
            camera := f
            if invalid != 0usize { camera = zero() }
            unsafe {
                with c := ptr_view_seq(cs, 5usize) {
                with r := ptr_edit_seq(output, capacity) {
                    match meshlet.visible_ranges(c, 18usize, camera, r) {
                        Ok(n) => return u32(n)
                        Err(e) => {
                            match e {
                                InvalidFrustum => return 11u32
                                InvalidPartition => return 12u32
                                InvalidBounds => return 13u32
                                Capacity => return 14u32
                            }
                        }
                    }
                } }
            }
        }
    }
}

extern "C" func ranges(cs: RawPtr[meshlet.Cluster], output: RawPtr[meshlet.IndexRange], capacity: usize, invalid: usize) -> u32 {
    return ranges_raw(cs, output, capacity, invalid)
}
`

const wasmMeshletHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";

const [path, arch] = process.argv.slice(1);
const wide = arch === "wasm64", word = wide ? BigInt : Number;
const Words = wide ? BigUint64Array : Uint32Array;
const size = Words.BYTES_PER_ELEMENT;
const lib = openLibrary(readFileSync(path), {
  pack: Array(7).fill("usize"), ranges: Array(4).fill("usize")
}, arch, {pack: "u32", ranges: "u32"});

const region = 512, base = lib.reserve(4 * region);
const [cs, remap, local, output] = [0,1,2,3].map(i => base + word(i * region));
function array(ptr, Type = Uint8Array) {
  const b = lib.view(ptr, region, 8);
  return new Type(b.buffer, b.byteOffset, region / Type.BYTES_PER_ELEMENT);
}
function untouched(ptr, used) {
  assert.ok(array(ptr).subarray(used).every(x => x === 0xa5), "changed bytes after " + used);
}

// Four usizes followed by two f64 triples. The first two faces share a
// corner and the repeated new corner takes just one more remap entry.
const stride = 4 * size + 48;
const fields = i => array(cs, Words).subarray(i * stride / size, i * stride / size + 4);
const bounds = i => array(cs, Float64Array).subarray((i * stride + 4 * size) / 8, (i + 1) * stride / 8);
const ids = [2,0,1, 3,3,2, 4,5,6, 2,1,0, 4,6,5, 1,0,2];
function build(nc, nr, nl, mode, want) {
  for (const ptr of [cs, remap, local]) array(ptr).fill(0xa5);
  assert.equal(lib.call("pack", cs, word(nc), remap, word(nr), local, word(nl), word(mode)), want);
  if (want !== 0) {
    for (const ptr of [cs, remap, local]) untouched(ptr, 0);
    return;
  }
  const map = array(remap, Uint32Array), corners = array(local);
  assert.deepEqual([...map.slice(0,16)], [2,0,1,3, 4,5,6, 2,1,0, 4,6,5, 1,0,2]);
  const rebuilt = [];
  for (let i = 0; i < 5; i++) {
    const [start, count, first, triangles] = Array.from(fields(i), Number);
    assert.deepEqual([start,count,first,triangles], [
      [0,4,0,2], [4,3,6,1], [7,3,9,1], [10,3,12,1], [13,3,15,1]
    ][i]);
    const [xmin, xmax] = [[-2,1], [2,4], [-2,0], [2,4], [-2,0]][i];
    assert.deepEqual([...bounds(i)], [xmin,0,0, xmax,0,0]);
    for (const slot of corners.subarray(first, first + 3 * triangles)) {
      assert.ok(slot < count);
      rebuilt.push(map[start + slot]);
    }
  }
  assert.deepEqual(rebuilt, ids);
  untouched(cs, 5 * stride);
  untouched(remap, 16 * 4);
  untouched(local, 18);
}
build(5,16,18,0,0);
for (const mode of [1,2,3,4]) build(5,16,18,mode,mode);
build(4,16,18,0,5);
build(5,15,18,0,5);
build(5,16,17,0,5);
build(6,20,20,0,0);

const invalidFrustum = 11, invalidPartition = 12, invalidBounds = 13, shortOutput = 14;
function check(capacity, expected, invalid = 0) {
  array(output).fill(0xa5);
  const runs = Array.isArray(expected) ? expected : [];
  assert.equal(lib.call("ranges", cs, output, word(capacity), word(invalid)),
    Array.isArray(expected) ? runs.length : expected);
  assert.deepEqual(Array.from(array(output, Words).slice(0, 2 * runs.length), Number), runs.flat());
  untouched(output, 2 * size * runs.length);
}
function visible(runs) {
  check(runs.length, runs);
  check(5, runs);
  if (runs.length) check(runs.length - 1, shortOutput);
}

// Identity WebGL clip space includes x = 1. Start with the actual build.
visible([[0,6],[9,3],[15,3]]);
check(5, invalidFrustum, 1);
fields(4)[2] = word(12);
check(5, invalidPartition);
fields(4)[2] = word(15);
bounds(4)[0] = 3;
check(5, invalidBounds);
bounds(4)[0] = -2;

// Two runs fit below ceil(5/2), forcing the extra counting pass.
bounds(1)[0] = 1;
visible([[0,12],[15,3]]);
bounds(3)[0] = 1;
visible([[0,18]]);
for (const i of [0,2,4]) bounds(i).set([2,0,0,4,0,0]);
visible([[6,3],[12,3]]);
for (const i of [1,3]) bounds(i)[0] = 2;
visible([]);
`
