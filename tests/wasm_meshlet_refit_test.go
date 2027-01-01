package tests

import "testing"

// Focused portable Wasm ABI contract test for std/meshlet.refit across wasm32
// and wasm64: subset-vs-full parity with un-rebased remap, ignored unreferenced
// data and metadata fields, and bit-exact preservation on every RefitError.
func TestWasmMeshletRefitContract(t *testing.T) {
	testWasmStdLibrary(t, wasmMeshletRefitLibrary, wasmMeshletRefitHost)
}

const wasmMeshletRefitLibrary = `module lib
import "std/meshlet"
import "std/scene"

contract { requires "vs, ids, cs and remap address disjoint aligned arrays of nv, ni, nc and nr elements" }
func build_raw(vs: RawPtr[scene.Vertex], nv: usize, ids: RawPtr[u32], ni: usize,
               cs: RawPtr[meshlet.Cluster], nc: usize, remap: RawPtr[u32], nr: usize) -> u32 {
    if nv > 16usize || ni > 32usize { return 98u32 }
    var local: [32]u8 = zero()
    var work: [16]usize = zero()
    limits := meshlet.Limits { vertices: 4usize, triangles: 2usize }
    unsafe {
        with v := ptr_view_seq(vs, nv) {
        with i := ptr_view_seq(ids, ni) {
        with c := ptr_edit_seq(cs, nc) {
        with r := ptr_edit_seq(remap, nr) {
            match meshlet.build(v, i, limits, c, r, local[0usize:ni], work[0usize:nv]) {
                Ok(used) => return u32(used.clusters)
                Err(e) => return 99u32
            }
        } } } }
    }
}

extern "C" func build_mesh(vs: RawPtr[scene.Vertex], nv: usize, ids: RawPtr[u32], ni: usize,
                           cs: RawPtr[meshlet.Cluster], nc: usize, remap: RawPtr[u32], nr: usize) -> u32 {
    return build_raw(vs, nv, ids, ni, cs, nc, remap, nr)
}

contract { requires "vs, remap and cs address disjoint aligned arrays of nv, nr and nc elements" }
func refit_raw(vs: RawPtr[scene.Vertex], nv: usize, remap: RawPtr[u32], nr: usize,
               cs: RawPtr[meshlet.Cluster], nc: usize) -> u32 {
    unsafe {
        with v := ptr_view_seq(vs, nv) {
        with r := ptr_view_seq(remap, nr) {
        with c := ptr_edit_seq(cs, nc) {
            match meshlet.refit(v, r, c) {
                Ok(done) => return 0u32
                Err(e) => {
                    match e {
                        InvalidSpan => return 1u32
                        Index => return 2u32
                        NonFinite => return 3u32
                    }
                }
            }
        } } }
    }
}

extern "C" func refit_mesh(vs: RawPtr[scene.Vertex], nv: usize, remap: RawPtr[u32], nr: usize,
                           cs: RawPtr[meshlet.Cluster], nc: usize) -> u32 {
    return refit_raw(vs, nv, remap, nr, cs, nc)
}
`

const wasmMeshletRefitHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";

const [path, arch] = process.argv.slice(1);
const wide = arch === "wasm64";
const word = wide ? BigInt : Number;
const Words = wide ? BigUint64Array : Uint32Array;
const size = Words.BYTES_PER_ELEMENT;
const stride = 4 * size + 48; // 4 usizes + 6 f64 bounds (64B wasm32, 80B wasm64)
const maxUsize = wide ? (1n << 64n) - 1n : 0xffffffff;

const lib = openLibrary(readFileSync(path), {
  build_mesh: Array(8).fill("usize"),
  refit_mesh: Array(6).fill("usize"),
}, arch, {build_mesh: "u32", refit_mesh: "u32"});

const OK = 0, INVALID_SPAN = 1, INDEX_ERR = 2, NON_FINITE = 3;
const GUARD = 16, SENTINEL = 0xa5;
const CLUSTER_COUNT = 4;
const CLUSTER_REGION = GUARD + CLUSTER_COUNT * stride + GUARD;

// Allocate disjoint 8-byte-aligned regions in linear memory.
const vsBytes = 16 * 24;
const idsBytes = 32 * 4;
const remapBytes = 264 * 4;
const align8 = n => (n + 7) & ~7;
const total = align8(vsBytes) + align8(idsBytes) + align8(remapBytes) + 2 * align8(CLUSTER_REGION);
const base = lib.reserve(total);

let cursor = base;
const alloc = bytes => {
  const ptr = cursor;
  cursor += word(align8(bytes));
  return ptr;
};
const vsPtr = alloc(vsBytes);
const idsPtr = alloc(idsBytes);
const remapPtr = alloc(remapBytes);
const subRegion = alloc(CLUSTER_REGION);
const fullRegion = alloc(CLUSTER_REGION);
const subClusters = subRegion + word(GUARD);
const fullClusters = fullRegion + word(GUARD);

const bytesOf = (ptr, len, align = 8) => lib.view(ptr, len, align);
const u32Of = (ptr, count) => {
  const b = lib.view(ptr, count * 4, 4);
  return new Uint32Array(b.buffer, b.byteOffset, count);
};
const f32Of = (ptr, count) => {
  const b = lib.view(ptr, count * 4, 4);
  return new Float32Array(b.buffer, b.byteOffset, count);
};
const clusterWords = (clustersPtr, i) => {
  const b = lib.view(clustersPtr + word(i * stride), 4 * size, size);
  return new Words(b.buffer, b.byteOffset, 4);
};
const clusterBounds = (clustersPtr, i) => {
  const b = lib.view(clustersPtr + word(i * stride + 4 * size), 48, 8);
  return new Float64Array(b.buffer, b.byteOffset, 6);
};
const clusterSliceBytes = (clustersPtr, i) =>
  lib.view(clustersPtr + word(i * stride), stride, 8).slice();

function checkGuards(regionPtr) {
  const b = bytesOf(regionPtr, CLUSTER_REGION);
  assert.ok(b.subarray(0, GUARD).every(x => x === SENTINEL), "leading guard clobbered");
  assert.ok(b.subarray(GUARD + CLUSTER_COUNT * stride).every(x => x === SENTINEL), "trailing guard clobbered");
}

function setVertex(i, pos, norm = [0, 0, 1]) {
  const v = f32Of(vsPtr, 16 * 6);
  const o = i * 6;
  v[o] = pos[0]; v[o + 1] = pos[1]; v[o + 2] = pos[2];
  v[o + 3] = norm[0]; v[o + 4] = norm[1]; v[o + 5] = norm[2];
}

function oracleBounds(remapSlice) {
  const v = f32Of(vsPtr, 16 * 6);
  const o0 = remapSlice[0] * 6;
  let minX = v[o0], minY = v[o0 + 1], minZ = v[o0 + 2];
  let maxX = minX, maxY = minY, maxZ = minZ;
  for (let k = 1; k < remapSlice.length; k++) {
    const o = remapSlice[k] * 6;
    minX = Math.min(minX, v[o]);     maxX = Math.max(maxX, v[o]);
    minY = Math.min(minY, v[o + 1]); maxY = Math.max(maxY, v[o + 1]);
    minZ = Math.min(minZ, v[o + 2]); maxZ = Math.max(maxZ, v[o + 2]);
  }
  return [minX, minY, minZ, maxX, maxY, maxZ];
}

// Four quads sharing interior edges:
//   cluster 0: {0,5,1,6}  cluster 1: {1,6,2,7}  cluster 2: {2,7,3,8}  cluster 3: {3,8,4,9}
// Vertices 2 and 7 belong exclusively to clusters 1 and 2.
const ids = [
  0,5,1, 1,5,6,
  1,6,2, 2,6,7,
  2,7,3, 3,7,8,
  3,8,4, 4,8,9,
];
u32Of(idsPtr, ids.length).set(ids);
function resetGrid() {
  for (let i = 0; i < 10; i++) {
    const col = i % 5, row = Math.floor(i / 5);
    setVertex(i, [col - 2, row - 0.5, 0], [0, 0, 1]);
  }
}
resetGrid();

bytesOf(subRegion, CLUSTER_REGION).fill(SENTINEL);
bytesOf(fullRegion, CLUSTER_REGION).fill(SENTINEL);
assert.equal(lib.call("build_mesh", vsPtr, word(10), idsPtr, word(24), fullClusters, word(4), remapPtr, word(16)), 4);
checkGuards(fullRegion);
for (let i = 0; i < 4; i++) {
  assert.deepEqual(Array.from(clusterWords(fullClusters, i), Number), [i * 4, 4, i * 6, 2]);
}
bytesOf(subRegion, CLUSTER_REGION).set(bytesOf(fullRegion, CLUSTER_REGION));

// --- 1. Subset refit vs full refit parity (un-rebased remap, shared vertices) ---
// 1a. Grow and shift vertices 2 and 7 shared by clusters 1 and 2, with non-finite
//     normals (must be ignored by refit).
const preC0 = clusterSliceBytes(subClusters, 0);
const preC3 = clusterSliceBytes(subClusters, 3);
setVertex(2, [1.3, 0.9, 2.125], [NaN, Infinity, -Infinity]);
setVertex(7, [-0.7, -0.125, -1.625], [-Infinity, NaN, Infinity]);

assert.equal(lib.call("refit_mesh", vsPtr, word(10), remapPtr, word(16), subClusters + word(stride), word(2)), OK);
assert.equal(lib.call("refit_mesh", vsPtr, word(10), remapPtr, word(16), fullClusters, word(4)), OK);
assert.deepEqual(bytesOf(subRegion, CLUSTER_REGION), bytesOf(fullRegion, CLUSTER_REGION), "subset vs full growth parity");
assert.deepEqual(clusterSliceBytes(subClusters, 0), preC0, "cluster 0 unchanged");
assert.deepEqual(clusterSliceBytes(subClusters, 3), preC3, "cluster 3 unchanged");
const map16 = u32Of(remapPtr, 16);
assert.deepEqual([...clusterBounds(subClusters, 1)], oracleBounds(map16.subarray(4, 8)));
assert.deepEqual([...clusterBounds(subClusters, 2)], oracleBounds(map16.subarray(8, 12)));
checkGuards(subRegion);

// 1b. Shrink boxes back inward (flat z = 0) and confirm subset still matches full bit-for-bit.
setVertex(2, [0.1, -0.25, 0], [0, 0, 1]);
setVertex(7, [0.1, 0.25, 0], [0, 0, 1]);
assert.equal(lib.call("refit_mesh", vsPtr, word(10), remapPtr, word(16), subClusters + word(stride), word(2)), OK);
assert.equal(lib.call("refit_mesh", vsPtr, word(10), remapPtr, word(16), fullClusters, word(4)), OK);
assert.deepEqual(bytesOf(subRegion, CLUSTER_REGION), bytesOf(fullRegion, CLUSTER_REGION), "subset vs full shrink parity");
assert.deepEqual([...clusterBounds(subClusters, 1)], oracleBounds(map16.subarray(4, 8)));
assert.deepEqual([...clusterBounds(subClusters, 2)], oracleBounds(map16.subarray(8, 12)));

// 1c. Strict subset isolation: unreferenced invalid vertices/remap, outside
//     moved vertices, stale NaN/reversed bounds, and arbitrary triangle fields
//     on refitted clusters are all ignored; only subset bounds change.
const savedMap0 = map16[0];
setVertex(0, [NaN, 0, 0]);       // unreferenced by [1..3)
map16[0] = 0xffffffff;           // unreferenced by [1..3)
setVertex(4, [100, 100, 100]);   // only referenced by cluster 3
setVertex(7, [-0.25, 0.75, 0.5], [NaN, -Infinity, Infinity]);

// Corrupt cluster 2's bounds and triangle metadata inside the subset.
clusterWords(subClusters, 2)[2] = maxUsize;
clusterWords(subClusters, 2)[3] = word(0);
clusterBounds(subClusters, 2).set([NaN, 50, 50, -50, -50, NaN]);

const c0Before = clusterSliceBytes(subClusters, 0);
const c3Before = clusterSliceBytes(subClusters, 3);
const c1MetaBefore = Array.from(clusterWords(subClusters, 1));
const c2MetaBefore = Array.from(clusterWords(subClusters, 2));

assert.equal(lib.call("refit_mesh", vsPtr, word(10), remapPtr, word(16), subClusters + word(stride), word(2)), OK);
assert.deepEqual(clusterSliceBytes(subClusters, 0), c0Before, "outside cluster 0 untouched");
assert.deepEqual(clusterSliceBytes(subClusters, 3), c3Before, "outside cluster 3 untouched despite vertex 4 move");
assert.deepEqual(Array.from(clusterWords(subClusters, 1)), c1MetaBefore, "cluster 1 metadata preserved");
assert.deepEqual(Array.from(clusterWords(subClusters, 2)), c2MetaBefore, "cluster 2 metadata preserved");
assert.deepEqual([...clusterBounds(subClusters, 1)], oracleBounds(map16.subarray(4, 8)));
assert.deepEqual([...clusterBounds(subClusters, 2)], oracleBounds(map16.subarray(8, 12)));
checkGuards(subRegion);
map16[0] = savedMap0;

// --- 2. Invalid-input bit-exact preservation per contract ---
resetGrid();
const map260 = u32Of(remapPtr, 260);
for (let i = 0; i < 260; i++) map260[i] = i % 9; // vertices 0..8
// Build 3 clusters with distinct pre-existing bounds that differ from current
// vertices (including NaN payload and -0.0 bit patterns in cluster 1).
bytesOf(subRegion, CLUSTER_REGION).fill(SENTINEL);
function seedClusters() {
  clusterWords(subClusters, 0).set([word(0), word(4), word(12), word(2)]);
  clusterBounds(subClusters, 0).set([11, 22, 33, 44, 55, 66]);
  clusterWords(subClusters, 1).set([word(4), word(4), word(18), word(3)]);
  const c1Buf = bytesOf(subClusters + word(stride + 4 * size), 48);
  new BigUint64Array(c1Buf.buffer, c1Buf.byteOffset, 6).set([
    0x7ff8000000001234n, 0x8000000000000000n, 0x4024000000000000n,
    0xc024000000000000n, 0x7ff8000000005678n, 0x0000000000000000n,
  ]);
  clusterWords(subClusters, 2).set([word(8), word(4), word(27), word(1)]);
  clusterBounds(subClusters, 2).set([-7, -8, -9, 7, 8, 9]);
  // Distinct sentinel pattern in cluster 3 (beyond nc=3) to ensure untouched.
  bytesOf(subClusters + word(3 * stride), stride).fill(0x5a);
}

function expectPreserved(nv, nr, nc, want, label) {
  const before = bytesOf(subRegion, CLUSTER_REGION).slice();
  const got = lib.call("refit_mesh", vsPtr, word(nv), remapPtr, word(nr), subClusters, word(nc));
  assert.equal(got, want, label + " status");
  assert.deepEqual(bytesOf(subRegion, CLUSTER_REGION), before, label + " preserved bytes");
}

// InvalidSpan cases on trailing cluster 2 (after valid clusters 0 and 1):
seedClusters();
clusterWords(subClusters, 2)[1] = word(0); // vertex_count == 0
expectPreserved(10, 16, 3, INVALID_SPAN, "zero vertex_count");

seedClusters();
clusterWords(subClusters, 2)[0] = word(0);
clusterWords(subClusters, 2)[1] = word(257); // > 256 despite remap length 260
expectPreserved(10, 260, 3, INVALID_SPAN, "vertex_count 257");

seedClusters();
clusterWords(subClusters, 2)[0] = word(16);
clusterWords(subClusters, 2)[1] = word(1); // offset == len(remap)
expectPreserved(10, 16, 3, INVALID_SPAN, "offset at end");

seedClusters();
clusterWords(subClusters, 2)[0] = word(15);
clusterWords(subClusters, 2)[1] = word(2); // crosses end by 1
expectPreserved(10, 16, 3, INVALID_SPAN, "span crosses end");

seedClusters();
clusterWords(subClusters, 2)[0] = maxUsize - word(1);
clusterWords(subClusters, 2)[1] = word(2); // offset + count wraps usize
expectPreserved(10, 16, 3, INVALID_SPAN, "usize wraparound");

seedClusters();
clusterWords(subClusters, 0)[0] = word(0);
clusterWords(subClusters, 0)[1] = word(1);
expectPreserved(10, 0, 3, INVALID_SPAN, "empty remap");

// Index cases at the last remap entry of trailing cluster 2, plus empty vertices:
seedClusters();
map260[11] = 10; // exact off-by-one == len(vertices)
expectPreserved(10, 16, 3, INDEX_ERR, "index == len(vertices)");

map260[11] = 0xffffffff;
expectPreserved(10, 16, 3, INDEX_ERR, "index u32::MAX");

// Vertex 9 is referenced only at remap[11] (the last slot of cluster 2).
map260[11] = 9;
expectPreserved(0, 16, 3, INDEX_ERR, "empty vertices");

// NonFinite cases on vertex 9:
for (const [axis, bad, label] of [
  [0, NaN, "NaN x"],
  [1, -Infinity, "-Inf y"],
  [2, Infinity, "+Inf z"],
]) {
  resetGrid();
  const pos = [0, 0, 0];
  pos[axis] = bad;
  setVertex(9, pos);
  seedClusters();
  expectPreserved(10, 16, 3, NON_FINITE, label);
}

// Empty cluster slice succeeds and preserves all bytes even with invalid inputs.
seedClusters();
clusterWords(subClusters, 0)[1] = word(0);
setVertex(0, [NaN, Infinity, -Infinity]);
map260[0] = 0xffffffff;
expectPreserved(0, 0, 0, OK, "empty clusters with empty buffers");
expectPreserved(10, 16, 0, OK, "empty clusters with invalid inputs");

// Sanity check: restoring valid inputs refits all 3 clusters and leaves cluster 3 + guards intact.
resetGrid();
map260[0] = 0;
seedClusters();
const c3Untouched = clusterSliceBytes(subClusters, 3);
assert.equal(lib.call("refit_mesh", vsPtr, word(10), remapPtr, word(16), subClusters, word(3)), OK);
assert.deepEqual([...clusterBounds(subClusters, 0)], oracleBounds(map260.subarray(0, 4)));
assert.deepEqual([...clusterBounds(subClusters, 1)], oracleBounds(map260.subarray(4, 8)));
assert.deepEqual([...clusterBounds(subClusters, 2)], oracleBounds(map260.subarray(8, 12)));
assert.deepEqual(clusterSliceBytes(subClusters, 3), c3Untouched, "cluster 3 beyond nc untouched");
checkGuards(subRegion);
`
