package tests

import "testing"

// Focused Wasm32/64 parity test for std/cull: build_into and visible_into
// across wasm32 and wasm64 (debug and release), covering one-node-per-box and
// oversized node buffers, ascending original index output, mixed visibility
// pruning stats, WebGL vs WebGPU depth conventions, and error preservation.
func TestWasmCull(t *testing.T) {
	testWasmStdLibrary(t, wasmCullLibrary, wasmCullHost)
}

const wasmCullLibrary = `module lib
import "std/cull"
import "std/frustum"
import "std/geometry"
import "std/linalg"
import "std/math"
import "std/spatial"

extern "C" func node_size() -> usize { return size_of[cull.Node]() }
extern "C" func node_align() -> usize { return align_of[cull.Node]() }

func make_frustum(cam: u32) -> Result[frustum.Frustum, frustum.Error] {
    if cam == 0u32 {
        match linalg.Mat4.orthographic_no(-10.0f64, 10.0f64, -10.0f64, 10.0f64, 2.0f64, 18.0f64) {
            Ok(m) => return frustum.Frustum.from_matrix_webgl(m)
            Err(e) => return Err(frustum.Error.Degenerate)
        }
    }
    if cam == 1u32 {
        match linalg.Mat4.orthographic_zo(-10.0f64, 10.0f64, -10.0f64, 10.0f64, 2.0f64, 18.0f64) {
            Ok(m) => return frustum.Frustum.from_matrix_webgpu(m)
            Err(e) => return Err(frustum.Error.Degenerate)
        }
    }
    if cam == 2u32 {
        match linalg.Mat4.orthographic_no(-10.0f64, 10.0f64, -10.0f64, 10.0f64, 2.0f64, 18.0f64) {
            Ok(m) => return frustum.Frustum.from_matrix_webgpu(m)
            Err(e) => return Err(frustum.Error.Degenerate)
        }
    }
    if cam == 3u32 {
        match linalg.Mat4.orthographic_zo(-10.0f64, 10.0f64, -10.0f64, 10.0f64, 2.0f64, 18.0f64) {
            Ok(m) => return frustum.Frustum.from_matrix_webgl(m)
            Err(e) => return Err(frustum.Error.Degenerate)
        }
    }
    if cam == 4u32 || cam == 5u32 {
        eye := geometry.vec3(3.0f64, 0.0f64, 4.0f64)
        target := geometry.vec3(0.0f64, 0.0f64, -10.0f64)
        up := geometry.vec3(0.0f64, 1.0f64, 0.0f64)
        var view_m: linalg.Mat4 = zero()
        match linalg.Mat4.look_at(eye, target, up) {
            Ok(v) => view_m = v
            Err(e) => return Err(frustum.Error.Degenerate)
        }
        if cam == 4u32 {
            match linalg.Mat4.perspective_no(math.pi * 0.5f64, 1.5f64, 2.0f64, 18.0f64) {
                Ok(p) => return frustum.Frustum.from_matrix_webgl(p.mul(view_m))
                Err(e) => return Err(frustum.Error.Degenerate)
            }
        }
        match linalg.Mat4.perspective_zo(math.pi * 0.5f64, 1.5f64, 2.0f64, 18.0f64) {
            Ok(p) => return frustum.Frustum.from_matrix_webgpu(p.mul(view_m))
            Err(e) => return Err(frustum.Error.Degenerate)
        }
    }
    if cam == 6u32 {
        match linalg.Mat4.orthographic_no(-100.0f64, 100.0f64, -100.0f64, 100.0f64, -100.0f64, 100.0f64) {
            Ok(m) => return frustum.Frustum.from_matrix_webgl(m)
            Err(e) => return Err(frustum.Error.Degenerate)
        }
    }
    if cam == 7u32 {
        match linalg.Mat4.orthographic_no(50.0f64, 60.0f64, 50.0f64, 60.0f64, 50.0f64, 60.0f64) {
            Ok(m) => return frustum.Frustum.from_matrix_webgl(m)
            Err(e) => return Err(frustum.Error.Degenerate)
        }
    }
    var invalid: frustum.Frustum = zero()
    return Ok(invalid)
}

contract { requires "boxes, nodes and used_out address disjoint aligned arrays of nb, nn and 1 elements" }
func build_raw(boxes: RawPtr[spatial.Aabb], nb: usize, nodes: RawPtr[cull.Node], nn: usize, used_out: RawPtr[usize]) -> u32 {
    unsafe {
        with bs := ptr_view_seq(boxes, nb) {
        with ns := ptr_edit_seq(nodes, nn) {
        with dst := ptr_edit_seq(used_out, 1usize) {
            match cull.build_into(bs, ns) {
                Ok(used) => {
                    dst[0usize] = used
                    return 0u32
                }
                Err(e) => return 1u32
            }
        } } }
    }
}

extern "C" func cull_build(boxes: RawPtr[spatial.Aabb], nb: usize, nodes: RawPtr[cull.Node], nn: usize, used_out: RawPtr[usize]) -> u32 {
    return build_raw(boxes, nb, nodes, nn, used_out)
}

contract { requires "boxes, nodes, ids and stats_out address disjoint aligned arrays of nb, nn, ni and 3 elements" }
func visible_raw(cam: u32, boxes: RawPtr[spatial.Aabb], nb: usize, nodes: RawPtr[cull.Node], nn: usize, ids: RawPtr[usize], ni: usize, stats_out: RawPtr[usize]) -> u32 {
    var f: frustum.Frustum = zero()
    match make_frustum(cam) {
        Ok(built) => f = built
        Err(e) => return 99u32
    }
    unsafe {
        with bs := ptr_view_seq(boxes, nb) {
        with ns := ptr_view_seq(nodes, nn) {
        with out_ids := ptr_edit_seq(ids, ni) {
        with st_out := ptr_edit_seq(stats_out, 3usize) {
            match cull.visible_into(f, bs, ns, out_ids) {
                Ok(st) => {
                    st_out[0usize] = st.count
                    st_out[1usize] = st.groups
                    st_out[2usize] = st.objects
                    return 0u32
                }
                Err(e) => return 1u32
            }
        } } } }
    }
}

extern "C" func cull_visible(cam: u32, boxes: RawPtr[spatial.Aabb], nb: usize, nodes: RawPtr[cull.Node], nn: usize, ids: RawPtr[usize], ni: usize, stats_out: RawPtr[usize]) -> u32 {
    return visible_raw(cam, boxes, nb, nodes, nn, ids, ni, stats_out)
}

contract { requires "boxes and ids address disjoint aligned arrays of nb and ni elements" }
func oracle_raw(cam: u32, boxes: RawPtr[spatial.Aabb], nb: usize, ids: RawPtr[usize], ni: usize, count_out: RawPtr[usize]) -> u32 {
    var f: frustum.Frustum = zero()
    match make_frustum(cam) {
        Ok(built) => f = built
        Err(e) => return 99u32
    }
    unsafe {
        with bs := ptr_view_seq(boxes, nb) {
        with out_ids := ptr_edit_seq(ids, ni) {
        with out_n := ptr_edit_seq(count_out, 1usize) {
            var count: usize = 0usize
            for i in 0usize..nb {
                if f.intersects_aabb(bs[i]) {
                    if count >= ni { return 2u32 }
                    out_ids[count] = i
                    count = count + 1usize
                }
            }
            out_n[0usize] = count
            return 0u32
        } } }
    }
}

extern "C" func oracle_visible(cam: u32, boxes: RawPtr[spatial.Aabb], nb: usize, ids: RawPtr[usize], ni: usize, count_out: RawPtr[usize]) -> u32 {
    return oracle_raw(cam, boxes, nb, ids, ni, count_out)
}
`

const wasmCullHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";

const [path, arch] = process.argv.slice(1);
const wide = arch === "wasm64";
const word = wide ? BigInt : Number;
const Words = wide ? BigUint64Array : Uint32Array;
const wsize = Words.BYTES_PER_ELEMENT;

const lib = openLibrary(readFileSync(path), {
  node_size: [],
  node_align: [],
  cull_build: Array(5).fill("usize"),
  cull_visible: ["u32", ...Array(7).fill("usize")],
  oracle_visible: ["u32", ...Array(5).fill("usize")],
}, arch, {
  node_size: "usize",
  node_align: "usize",
  cull_build: "u32",
  cull_visible: "u32",
  oracle_visible: "u32",
});

const nodeSize = Number(lib.call("node_size"));
const nodeAlign = Number(lib.call("node_align"));
assert.ok(nodeSize > 0 && nodeAlign > 0 && (nodeAlign & (nodeAlign - 1)) === 0, "valid node layout");
assert.equal(nodeSize % nodeAlign, 0, "node size aligned");

const SENTINEL = 0xa5;
const GUARD = Math.max(16, nodeAlign);
const alignUp = (n, a) => (n + a - 1) & ~(a - 1);

const MAX_BOXES = 64;
const MAX_NODES = 96;
const MAX_IDS = 96;

const boxesBytes = MAX_BOXES * 48;
const nodesBytes = MAX_NODES * nodeSize;
const idsBytes = MAX_IDS * wsize;
const oracleBytes = MAX_IDS * wsize;
const statsBytes = 4 * wsize;

const boxesRegion = alignUp(GUARD + boxesBytes + GUARD, 16);
const nodesRegion = alignUp(GUARD + nodesBytes + GUARD, Math.max(16, nodeAlign));
const idsRegion = alignUp(GUARD + idsBytes + GUARD, 16);
const oracleRegion = alignUp(GUARD + oracleBytes + GUARD, 16);
const statsRegion = alignUp(GUARD + statsBytes + GUARD, 16);

const base = lib.reserve(boxesRegion + nodesRegion + idsRegion + oracleRegion + statsRegion);
let cursor = base;
const allocRegion = bytes => {
  const ptr = cursor;
  cursor += word(bytes);
  return ptr;
};

const boxesReg = allocRegion(boxesRegion);
const nodesReg = allocRegion(nodesRegion);
const idsReg = allocRegion(idsRegion);
const oracleReg = allocRegion(oracleRegion);
const statsReg = allocRegion(statsRegion);

const boxesPtr = boxesReg + word(GUARD);
const nodesPtr = nodesReg + word(GUARD);
const idsPtr = idsReg + word(GUARD);
const oraclePtr = oracleReg + word(GUARD);
const statsPtr = statsReg + word(GUARD);

const bytesOf = (ptr, len, align = 8) => lib.view(ptr, len, align);
const wordsOf = (ptr, count) => {
  const b = lib.view(ptr, count * wsize, wsize);
  return new Words(b.buffer, b.byteOffset, count);
};
const f64Of = (ptr, count) => {
  const b = lib.view(ptr, count * 8, 8);
  return new Float64Array(b.buffer, b.byteOffset, count);
};

function checkGuards(regPtr, bodyBytes, label) {
  const b = bytesOf(regPtr, GUARD + bodyBytes + GUARD, 8);
  assert.ok(b.subarray(0, GUARD).every(x => x === SENTINEL), label + " leading guard clobbered");
  assert.ok(b.subarray(GUARD + bodyBytes).every(x => x === SENTINEL), label + " trailing guard clobbered");
}

function writeBoxes(boxes) {
  bytesOf(boxesReg, boxesRegion).fill(SENTINEL);
  const f = f64Of(boxesPtr, boxes.length * 6);
  for (let i = 0; i < boxes.length; i++) {
    f.set(boxes[i], i * 6);
  }
}

function buildOk(nb, nn, label) {
  const beforeBoxes = bytesOf(boxesReg, boxesRegion).slice();
  bytesOf(nodesReg, nodesRegion).fill(SENTINEL);
  bytesOf(statsReg, statsRegion).fill(SENTINEL);
  const rc = lib.call("cull_build", boxesPtr, word(nb), nodesPtr, word(nn), statsPtr);
  assert.equal(rc, 0, label + " build_into status");
  const used = Number(wordsOf(statsPtr, 1)[0]);
  if (nb === 0) {
    assert.equal(used, 0, label + " empty used");
  } else {
    assert.ok(used >= 1 && used <= nb && used <= nn, label + " used in [1, nb]: " + used);
  }
  assert.deepEqual(bytesOf(boxesReg, boxesRegion), beforeBoxes, label + " boxes mutated");
  checkGuards(nodesReg, nodesBytes, label + " nodes");
  checkGuards(statsReg, statsBytes, label + " stats");
  const tail = bytesOf(nodesPtr + word(used * nodeSize), nodesBytes - used * nodeSize, 1);
  assert.ok(tail.every(x => x === SENTINEL), label + " build wrote past used nodes");
  return used;
}

function buildErr(nb, nn, label) {
  bytesOf(nodesReg, nodesRegion).fill(SENTINEL);
  bytesOf(statsReg, statsRegion).fill(SENTINEL);
  const beforeNodes = bytesOf(nodesReg, nodesRegion).slice();
  const beforeStats = bytesOf(statsReg, statsRegion).slice();
  const rc = lib.call("cull_build", boxesPtr, word(nb), nodesPtr, word(nn), statsPtr);
  assert.equal(rc, 1, label + " expected build error");
  assert.deepEqual(bytesOf(nodesReg, nodesRegion), beforeNodes, label + " nodes modified on error");
  assert.deepEqual(bytesOf(statsReg, statsRegion), beforeStats, label + " stats modified on error");
}

function queryOk(cam, nb, nn, ni, label) {
  const beforeBoxes = bytesOf(boxesReg, boxesRegion).slice();
  const beforeNodes = bytesOf(nodesReg, nodesRegion).slice();
  bytesOf(idsReg, idsRegion).fill(SENTINEL);
  bytesOf(statsReg, statsRegion).fill(SENTINEL);
  const rc = lib.call("cull_visible", cam, boxesPtr, word(nb), nodesPtr, word(nn), idsPtr, word(ni), statsPtr);
  assert.equal(rc, 0, label + " visible_into status");
  const [count, groups, objects] = Array.from(wordsOf(statsPtr, 3), Number);
  assert.ok(count <= nb && count <= ni, label + " count within bounds");
  const ids = Array.from(wordsOf(idsPtr, count), Number);
  for (let i = 0; i < ids.length; i++) {
    assert.ok(ids[i] >= 0 && ids[i] < nb, label + " id in range");
    if (i > 0) assert.ok(ids[i - 1] < ids[i], label + " ids strictly ascending");
  }
  const untouchedIds = bytesOf(idsPtr + word(count * wsize), idsBytes - count * wsize, 1);
  assert.ok(untouchedIds.every(x => x === SENTINEL), label + " ids written past count");
  checkGuards(idsReg, idsBytes, label + " ids");
  checkGuards(statsReg, statsBytes, label + " stats");
  assert.deepEqual(bytesOf(boxesReg, boxesRegion), beforeBoxes, label + " boxes mutated");
  assert.deepEqual(bytesOf(nodesReg, nodesRegion), beforeNodes, label + " nodes mutated");
  return {ids, stats: {count, groups, objects}};
}

function queryErr(cam, nb, nn, ni, label) {
  bytesOf(idsReg, idsRegion).fill(SENTINEL);
  bytesOf(statsReg, statsRegion).fill(SENTINEL);
  const beforeIds = bytesOf(idsReg, idsRegion).slice();
  const beforeStats = bytesOf(statsReg, statsRegion).slice();
  const rc = lib.call("cull_visible", cam, boxesPtr, word(nb), nodesPtr, word(nn), idsPtr, word(ni), statsPtr);
  assert.equal(rc, 1, label + " expected visible error");
  assert.deepEqual(bytesOf(idsReg, idsRegion), beforeIds, label + " ids modified on error");
  assert.deepEqual(bytesOf(statsReg, statsRegion), beforeStats, label + " stats modified on error");
}

function oracleIds(cam, nb) {
  bytesOf(oracleReg, oracleRegion).fill(SENTINEL);
  bytesOf(statsReg, statsRegion).fill(SENTINEL);
  const rc = lib.call("oracle_visible", cam, boxesPtr, word(nb), oraclePtr, word(nb), statsPtr);
  assert.equal(rc, 0, "oracle_visible cam " + cam);
  const count = Number(wordsOf(statsPtr, 1)[0]);
  return Array.from(wordsOf(oraclePtr, count), Number);
}

const CAM_ORTHO_NO_WEBGL = 0;
const CAM_ORTHO_ZO_WEBGPU = 1;
const CAM_ORTHO_NO_WEBGPU = 2;
const CAM_ORTHO_ZO_WEBGL = 3;
const CAM_PERSP_NO_WEBGL = 4;
const CAM_PERSP_ZO_WEBGPU = 5;
const CAM_ALL_VISIBLE = 6;
const CAM_ALL_CULLED = 7;
const CAM_INVALID = 8;

// --- 1. Empty scene (0 boxes) ---
writeBoxes([]);
assert.equal(buildOk(0, 0, "empty exact"), 0);
assert.deepEqual(queryOk(CAM_ORTHO_NO_WEBGL, 0, 0, 0, "empty exact query"), {
  ids: [],
  stats: {count: 0, groups: 0, objects: 0},
});
assert.equal(buildOk(0, 8, "empty oversized"), 0);
assert.deepEqual(queryOk(CAM_ORTHO_NO_WEBGL, 0, 8, 8, "empty oversized query"), {
  ids: [],
  stats: {count: 0, groups: 0, objects: 0},
});
queryErr(CAM_INVALID, 0, 0, 0, "empty invalid frustum");

// --- 2. Single box (1 node per box, oversized nodes, short output/nodes) ---
writeBoxes([[-1, -1, -14, 1, 1, -12]]);
buildErr(1, 0, "single short nodes");
const used1Exact = buildOk(1, 1, "single exact");
const used1Over = buildOk(1, 6, "single oversized");
assert.equal(used1Over, used1Exact, "single used parity");
const r1Exact = queryOk(CAM_ORTHO_NO_WEBGL, 1, used1Exact, 1, "single exact query");
const r1Over = queryOk(CAM_ORTHO_NO_WEBGL, 1, 6, 4, "single oversized query");
assert.deepEqual(r1Exact.ids, [0]);
assert.deepEqual(r1Over, r1Exact, "single oversized parity");
queryErr(CAM_ORTHO_NO_WEBGL, 1, 0, 1, "single query short nodes");
queryErr(CAM_ORTHO_NO_WEBGL, 1, used1Exact, 0, "single query short ids");

// --- 3. 48-box spatially clustered scene: mixed visibility + depth conventions ---
// Orthographic frustum for CAM_ORTHO_NO_WEBGL & CAM_ORTHO_ZO_WEBGPU:
//   x in [-10, 10], y in [-10, 10], z in [-18, -2].
// CAM_ORTHO_NO_WEBGPU narrows z to [-18, -10] (culling Cluster 3).
// CAM_ORTHO_ZO_WEBGL expands z to [-18, +14] (including Cluster 5).
const boxes48 = [];
// Cluster 0 (0..7): wholly outside left.
for (let k = 0; k < 8; k++) boxes48.push([-30 + k, -1, -15, -29.5 + k, 1, -13]);
// Cluster 1 (8..15): straddles left plane x = -10 (11 touches x = -10; 11..15 visible).
boxes48.push(
  [-14, -1, -15, -13, 1, -13],
  [-13, -1, -15, -12, 1, -13],
  [-12, -1, -15, -10.5, 1, -13],
  [-11, -1, -15, -10, 1, -13],
  [-10.5, -1, -15, -9.5, 1, -13],
  [-9, -1, -15, -8, 1, -13],
  [-8, -1, -15, -7, 1, -13],
  [-7, -1, -15, -6, 1, -13],
);
// Cluster 2 (16..23): wholly inside deep half z in [-15, -12].
for (let k = 0; k < 8; k++) boxes48.push([-4 + k, -2, -15, -3.5 + k, 2, -12]);
// Cluster 3 (24..31): wholly inside near half z in [-8, -4] (in WebGL, out of WebGPU on _no).
for (let k = 0; k < 8; k++) boxes48.push([-4 + k, -2, -8, -3.5 + k, 2, -4]);
// Cluster 4 (32..39): straddles far plane z = -18 (35 touches z = -18; 35..39 visible).
boxes48.push(
  [-2, -1, -24, 2, 1, -23],
  [-2, -1, -22, 2, 1, -21],
  [-2, -1, -20, 2, 1, -18.5],
  [-2, -1, -19, 2, 1, -18],
  [-2, -1, -18.5, 2, 1, -17.5],
  [-2, -1, -17, 2, 1, -16],
  [-2, -1, -16, 2, 1, -15],
  [-2, -1, -15, 2, 1, -14],
);
// Cluster 5 (40..47): wholly in front of near plane z in [4, 11.5] (in _zo under WebGL).
for (let k = 0; k < 8; k++) boxes48.push([-2, -1, 4 + k, 2, 1, 4.5 + k]);
assert.equal(boxes48.length, 48);

writeBoxes(boxes48);
const used48PerBox = buildOk(48, 48, "48 one-per-box");
const used48Over = buildOk(48, 48 + 17, "48 oversized");
assert.equal(used48Over, used48PerBox, "48 used parity");

// Expected analytical index sets for orthographic depth cases.
const range = (a, b) => Array.from({length: b - a}, (_, i) => a + i);
const wantNoWebGL = [...range(11, 16), ...range(16, 24), ...range(24, 32), ...range(35, 40)];
const wantNoWebGPU = [...range(11, 16), ...range(16, 24), ...range(35, 40)];
const wantZoWebGL = [...wantNoWebGL, ...range(40, 48)];

// Compare exact nodes[0..used], one-per-box nodes[0..48], and oversized nodes[0..65].
const webglExact = queryOk(CAM_ORTHO_NO_WEBGL, 48, used48Over, 48, "ortho_no webgl exact");
const webglPerBox = queryOk(CAM_ORTHO_NO_WEBGL, 48, 48, 48, "ortho_no webgl per-box");
const webglOver = queryOk(CAM_ORTHO_NO_WEBGL, 48, 48 + 17, 48 + 12, "ortho_no webgl oversized");
assert.deepEqual(webglExact.ids, wantNoWebGL);
assert.deepEqual(webglExact.ids, oracleIds(CAM_ORTHO_NO_WEBGL, 48));
assert.deepEqual(webglPerBox, webglExact, "per-box nodes parity");
assert.deepEqual(webglOver, webglExact, "oversized nodes parity");
// Meaningful mixed-visibility culling: whole groups pruned/accepted, boundary groups scalar-tested.
assert.ok(webglExact.stats.count === 26, "mixed visible count");
assert.ok(webglExact.stats.groups > 1, "multiple groups classified");
assert.ok(webglExact.stats.objects > 0 && webglExact.stats.objects < 48,
  "hierarchical culling avoided testing all objects: " + webglExact.stats.objects);

// Matched WebGPU orthographic frustum agrees identically with matched WebGL frustum.
const webgpuMatched = queryOk(CAM_ORTHO_ZO_WEBGPU, 48, 48 + 17, 48, "ortho_zo webgpu matched");
assert.deepEqual(webgpuMatched, webglExact, "matched WebGL vs WebGPU orthographic parity");

// Depth-convention contrast: same clip matrix under different DepthRange changes culling.
const noAsWebGPU = queryOk(CAM_ORTHO_NO_WEBGPU, 48, 48 + 17, 48, "ortho_no as webgpu");
assert.deepEqual(noAsWebGPU.ids, wantNoWebGPU);
assert.deepEqual(noAsWebGPU.ids, oracleIds(CAM_ORTHO_NO_WEBGPU, 48));
assert.ok(noAsWebGPU.stats.objects > 0 && noAsWebGPU.stats.objects < 48);

const zoAsWebGL = queryOk(CAM_ORTHO_ZO_WEBGL, 48, 48 + 17, 48, "ortho_zo as webgl");
assert.deepEqual(zoAsWebGL.ids, wantZoWebGL);
assert.deepEqual(zoAsWebGL.ids, oracleIds(CAM_ORTHO_ZO_WEBGL, 48));
assert.ok(zoAsWebGL.stats.objects > 0 && zoAsWebGL.stats.objects < 48);

// Rotated/translated perspective camera: WebGL (_no) vs WebGPU (_zo) parity + oracle check.
const perspWebGL = queryOk(CAM_PERSP_NO_WEBGL, 48, 48 + 17, 48, "persp_no webgl");
const perspWebGPU = queryOk(CAM_PERSP_ZO_WEBGPU, 48, 48 + 17, 48, "persp_zo webgpu");
const perspOracle = oracleIds(CAM_PERSP_NO_WEBGL, 48);
assert.deepEqual(perspWebGL.ids, perspOracle, "perspective matches oracle");
assert.deepEqual(perspWebGPU, perspWebGL, "matched perspective WebGL vs WebGPU parity");
assert.ok(perspWebGL.stats.count > 0 && perspWebGL.stats.count < 48, "perspective mixed visibility");
assert.ok(perspWebGL.stats.groups > 1 && perspWebGL.stats.objects < 48, "perspective prunes objects");

// All-visible and all-culled frustums.
const allVis = queryOk(CAM_ALL_VISIBLE, 48, 48 + 17, 48, "all visible");
assert.deepEqual(allVis.ids, range(0, 48));
assert.equal(allVis.stats.objects, 0, "all-visible skips scalar tests");
assert.ok(allVis.stats.groups >= 1);

const allCulled = queryOk(CAM_ALL_CULLED, 48, 48 + 17, 48, "all culled");
assert.deepEqual(allCulled.ids, []);
assert.equal(allCulled.stats.objects, 0, "all-culled skips scalar tests");
assert.ok(allCulled.stats.groups >= 1);

// Error paths on 48-box scene: short ids (must fit all), short nodes, invalid frustum.
queryErr(CAM_ORTHO_NO_WEBGL, 48, used48Over, 47, "partial visibility short ids (47 < 48)");
queryErr(CAM_ALL_VISIBLE, 48, used48Over, 47, "all visible short ids (47 < 48)");
queryErr(CAM_ORTHO_NO_WEBGL, 48, used48Over, 0, "zero ids");
queryErr(CAM_ORTHO_NO_WEBGL, 48, used48Over - 1, 48, "query short nodes");
queryErr(CAM_INVALID, 48, used48Over, 48, "invalid frustum");

// Corrupted (zeroed) tree rejected without touching ids.
bytesOf(nodesPtr, used48Over * nodeSize, nodeAlign).fill(0);
queryErr(CAM_ORTHO_NO_WEBGL, 48, used48Over, 48, "corrupted zeroed tree");

// Build error paths: short nodes and invalid boxes (reversed, NaN, Inf).
buildErr(48, used48Over - 1, "48 build short nodes");
for (const [mut, label] of [
  [b => { b[0] = 5; b[3] = 4; }, "reversed x"],
  [b => { b[1] = NaN; }, "NaN min.y"],
  [b => { b[5] = Infinity; }, "+Inf max.z"],
  [b => { b[2] = -Infinity; }, "-Inf min.z"],
]) {
  const bad = boxes48.map(b => [...b]);
  mut(bad[47]); // last box invalid: ensures full validation before writing
  writeBoxes(bad);
  buildErr(48, 48, "invalid box " + label);
}

// --- 4. Non-multiple-of-8 count (21 boxes) with point/flat boxes and signed zero ---
const boxes21 = [];
for (let i = 0; i < 21; i++) {
  if (i === 0) {
    // Point box at (-0.0, 0.0, -14.0) inside frustum.
    boxes21.push([-0.0, 0.0, -14.0, 0.0, 0.0, -14.0]);
  } else if (i === 10) {
    // Flat box lying directly on right plane x = 10.
    boxes21.push([10.0, -1.0, -15.0, 10.0, 1.0, -13.0]);
  } else if (i < 8) {
    boxes21.push([-5 + i * 0.5, -1, -15, -4.5 + i * 0.5, 1, -13]); // inside
  } else if (i < 16) {
    boxes21.push([12 + i, -1, -15, 12.5 + i, 1, -13]); // outside right
  } else {
    // Partial final leaf (16..20): alternating outside/inside.
    const x = i % 2 === 0 ? 0.0 : 25.0;
    boxes21.push([x, -1, -14, x + 1, 1, -12]);
  }
}
writeBoxes(boxes21);
const used21 = buildOk(21, 21, "21 one-per-box");
assert.equal(buildOk(21, 21 + 11, "21 oversized"), used21);
const res21Exact = queryOk(CAM_ORTHO_NO_WEBGL, 21, used21, 21, "21 exact");
const res21Over = queryOk(CAM_ORTHO_NO_WEBGL, 21, 21 + 11, 30, "21 oversized");
assert.deepEqual(res21Over, res21Exact, "21 oversized parity");
assert.deepEqual(res21Exact.ids, oracleIds(CAM_ORTHO_NO_WEBGL, 21));
assert.deepEqual(res21Exact.ids, [0, 1, 2, 3, 4, 5, 6, 7, 10, 16, 18, 20]);
`
