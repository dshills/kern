package tests

import "testing"

// Focused Wasm32/64 regression for std/refine covering gaps outside TestRefineWasm:
// sparse vertex buffers and dense/sparse boundary, high-valence fans (including
// heavy duplicates and median-of-three stress order), mixed repeated
// and degenerate faces, randomized face-order/winding midpoint invariance, exact
// measure/subdivide/subdivide_uvs parity, and untouched-output error behavior.
const wasmRefineEdgesLibrary = `module lib
import "std/mesh"
import "std/refine"
import "std/scene"

func err_code(e: mesh.Error) -> u32 {
    match e {
        Length => return 1u32
        Index => return 2u32
        NonFinite => return 3u32
        Normal => return 4u32
        Capacity => return 5u32
    }
}

contract { requires "indices, work and info address disjoint aligned slices of length ni, nw and 3" }
func measure_raw(count: usize, indices: RawPtr[u32], ni: usize, work: RawPtr[refine.Side], nw: usize, info: RawPtr[usize]) -> u32 {
    unsafe {
        with idx := ptr_view_seq(indices, ni) {
        with w := ptr_edit_seq(work, nw) {
        with o := ptr_edit_seq(info, 3usize) {
            match refine.measure(count, idx, w) {
                Ok(sz) => {
                    o[0usize] = sz.midpoints
                    o[1usize] = sz.vertices
                    o[2usize] = sz.indices
                    return 0u32
                }
                Err(e) => return err_code(e)
            }
        } } }
    }
}

contract { requires "vertices, indices, results, refined, work and info address disjoint aligned slices of length nv, ni, nr, nf, nw and 4" }
func subdivide_raw(
    vertices: RawPtr[scene.Vertex], nv: usize,
    indices: RawPtr[u32], ni: usize,
    results: RawPtr[scene.Vertex], nr: usize,
    refined: RawPtr[u32], nf: usize,
    work: RawPtr[refine.Side], nw: usize,
    info: RawPtr[usize]
) -> u32 {
    unsafe {
        with vs := ptr_view_seq(vertices, nv) {
        with idx := ptr_view_seq(indices, ni) {
        with res := ptr_edit_seq(results, nr) {
        with ref_idx := ptr_edit_seq(refined, nf) {
        with w := ptr_edit_seq(work, nw) {
        with o := ptr_edit_seq(info, 4usize) {
            match refine.subdivide(vs, idx, res, ref_idx, w) {
                Ok(rep) => {
                    o[0usize] = rep.size.midpoints
                    o[1usize] = rep.size.vertices
                    o[2usize] = rep.size.indices
                    o[3usize] = rep.fallbacks
                    return 0u32
                }
                Err(e) => return err_code(e)
            }
        } } } } } }
    }
}

contract { requires "uvs, midpoints and results address disjoint aligned slices of length nu, nm and nr" }
func uvs_raw(uvs: RawPtr[scene.Vec2], nu: usize, midpoints: RawPtr[refine.Side], nm: usize, results: RawPtr[scene.Vec2], nr: usize) -> u32 {
    unsafe {
        with u := ptr_view_seq(uvs, nu) {
        with m := ptr_view_seq(midpoints, nm) {
        with r := ptr_edit_seq(results, nr) {
            match refine.subdivide_uvs(u, m, r) {
                Ok(done) => return 0u32
                Err(e) => return err_code(e)
            }
        } } }
    }
}

extern "C" func ref_measure(count: usize, indices: RawPtr[u32], ni: usize, work: RawPtr[refine.Side], nw: usize, info: RawPtr[usize]) -> u32 {
    return measure_raw(count, indices, ni, work, nw, info)
}

extern "C" func ref_subdivide(
    vertices: RawPtr[scene.Vertex], nv: usize,
    indices: RawPtr[u32], ni: usize,
    results: RawPtr[scene.Vertex], nr: usize,
    refined: RawPtr[u32], nf: usize,
    work: RawPtr[refine.Side], nw: usize,
    info: RawPtr[usize]
) -> u32 {
    return subdivide_raw(vertices, nv, indices, ni, results, nr, refined, nf, work, nw, info)
}

extern "C" func ref_subdivide_uvs(uvs: RawPtr[scene.Vec2], nu: usize, midpoints: RawPtr[refine.Side], nm: usize, results: RawPtr[scene.Vec2], nr: usize) -> u32 {
    return uvs_raw(uvs, nu, midpoints, nm, results, nr)
}
`

const wasmRefineEdgesHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";

const [path, arch] = process.argv.slice(1);
const wide = arch === "wasm64", word = wide ? BigInt : Number;
const Words = wide ? BigUint64Array : Uint32Array;
const wsize = Words.BYTES_PER_ELEMENT;

const lib = openLibrary(
  new WebAssembly.Module(readFileSync(path)),
  {
    ref_measure: Array(6).fill("usize"),
    ref_subdivide: Array(11).fill("usize"),
    ref_subdivide_uvs: Array(6).fill("usize"),
  },
  arch,
  {ref_measure: "u32", ref_subdivide: "u32", ref_subdivide_uvs: "u32"},
);

const OK = 0, LEN = 1, IDX = 2, NONFINITE = 3, NORMAL = 4, CAP = 5;
const FLAT = 0.00000095367431640625;
const MAX_V = 512, MAX_I = 1024;
const align8 = n => (n + 7) & ~7;
const sizes = [
  align8(MAX_V * 24 + 64),
  align8(MAX_I * 4 + 64),
  align8((MAX_V + MAX_I) * 24 + 64),
  align8(4 * MAX_I * 4 + 64),
  align8(MAX_I * 12 + 64),
  align8(MAX_V * 8 + 64),
  align8((MAX_V + MAX_I) * 8 + 64),
  64,
];
const base = lib.reserve(sizes.reduce((a, b) => a + b, 0));
let off = 0;
const [bufV, bufI, bufRV, bufRI, bufW, bufU, bufRU, bufO] = sizes.map(s => {
  const p = base + word(off); off += s; return p;
});

const u8 = (p, n) => lib.view(p, n, 8);
const f32 = (p, n) => { const b = lib.view(p, n * 4, 4); return new Float32Array(b.buffer, b.byteOffset, n); };
const u32 = (p, n) => { const b = lib.view(p, n * 4, 4); return new Uint32Array(b.buffer, b.byteOffset, n); };
const words = (p, n) => { const b = lib.view(p, n * wsize, wsize); return new Words(b.buffer, b.byteOffset, n); };
const f32r = Math.fround;
const halfway = (a, b) => f32r((a + b) * 0.5);

function makeRng(seed) {
  let s = seed >>> 0;
  return () => { s ^= s << 13; s >>>= 0; s ^= s >>> 17; s >>>= 0; s ^= s << 5; s >>>= 0; return s >>> 0; };
}

const NORMALS = [[0,0,1], [0,0,-1], [1,0,0], [-1,0,0], [0,1,0], [f32r(0.6),f32r(0.8),0]];
function makeVerts(n, seed) {
  const rng = makeRng(seed), vs = [], uvs = [];
  for (let i = 0; i < n; i++) {
    const nm = NORMALS[i % NORMALS.length];
    vs.push([
      f32r(((rng() % 513) - 256) * 0.25),
      f32r(((rng() % 513) - 256) * 0.25),
      f32r(((rng() % 513) - 256) * 0.25),
      nm[0], nm[1], nm[2],
    ]);
    uvs.push([f32r((i % 61) * 0.015625), f32r(((i * 7) % 59) * 0.015625)]);
  }
  return {vs, uvs};
}

function oracle(verts, indices, uvs) {
  const edgeMap = new Map(), edges = [];
  for (let t = 0; t < indices.length; t += 3) {
    const tri = [indices[t], indices[t + 1], indices[t + 2]];
    for (let j = 0; j < 3; j++) {
      const p = tri[j], q = tri[(j + 1) % 3];
      if (p === q) continue;
      const a = p < q ? p : q, b = p < q ? q : p;
      const key = a + "," + b;
      if (!edgeMap.has(key)) { edgeMap.set(key, 0); edges.push([a, b]); }
    }
  }
  edges.sort((x, y) => x[0] - y[0] || x[1] - y[1]);
  const nv = verts.length;
  edges.forEach((e, k) => edgeMap.set(e[0] + "," + e[1], nv + k));

  let fallbacks = 0;
  const outVerts = verts.map(v => [...v]);
  for (const [a, b] of edges) {
    const va = verts[a], vb = verts[b];
    const ra = Math.hypot(va[3], va[4], va[5]), rb = Math.hypot(vb[3], vb[4], vb[5]);
    const sx = va[3]/ra + vb[3]/rb, sy = va[4]/ra + vb[4]/rb, sz = va[5]/ra + vb[5]/rb;
    const sl = Math.hypot(sx, sy, sz);
    let nx, ny, nz;
    if (sl > FLAT) { nx = f32r(sx/sl); ny = f32r(sy/sl); nz = f32r(sz/sl); }
    else { nx = va[3]; ny = va[4]; nz = va[5]; fallbacks++; }
    outVerts.push([halfway(va[0], vb[0]), halfway(va[1], vb[1]), halfway(va[2], vb[2]), nx, ny, nz]);
  }
  const mid = (p, q) => p === q ? p : edgeMap.get((p < q ? p : q) + "," + (p < q ? q : p));
  const outIndices = [];
  for (let t = 0; t < indices.length / 3; t++) {
    const a = indices[3*t], b = indices[3*t+1], c = indices[3*t+2];
    const ab = mid(a, b), bc = mid(b, c), ca = mid(c, a);
    outIndices.push(a, ab, ca, ab, b, bc, ca, bc, c, ab, bc, ca);
  }
  const outUvs = uvs.map(u => [...u]);
  for (const [a, b] of edges) outUvs.push([halfway(uvs[a][0], uvs[b][0]), halfway(uvs[a][1], uvs[b][1])]);
  return {edges, outVerts, outIndices, fallbacks, outUvs};
}

function untouched(ptr, from, end, label, want = 0xa5) {
  const bytes = u8(ptr, end);
  for (let i = from; i < end; i++) {
    if (bytes[i] !== want) assert.fail(label + ": byte " + i + " changed to " + bytes[i]);
  }
}

function verifyMesh(name, verts, indices, uvs) {
  const nv = verts.length, ni = indices.length;
  const want = oracle(verts, indices, uvs);
  const wantM = want.edges.length, wantV = nv + wantM, wantI = 4 * ni;

  const vm = f32(bufV, nv * 6);
  for (let i = 0; i < nv; i++) for (let k = 0; k < 6; k++) vm[i * 6 + k] = verts[i][k];
  if (ni > 0) u32(bufI, ni).set(indices);
  const um = f32(bufU, nv * 2);
  for (let i = 0; i < nv; i++) { um[2 * i] = uvs[i][0]; um[2 * i + 1] = uvs[i][1]; }

  const wBytes = Math.max(ni, 1) * 12 + 24;
  u8(bufW, wBytes).fill(0x5a);
  assert.equal(lib.call("ref_measure", word(nv), bufI, word(ni), bufW, word(ni), bufO), OK, name + ": measure");
  assert.deepEqual(Array.from(words(bufO, 3), Number), [wantM, wantV, wantI], name + ": measure size");
  untouched(bufW, ni * 12, wBytes, name + ": measure work tail", 0x5a);

  const rvPad = (wantV + 2) * 24, riPad = (wantI + 4) * 4, ruPad = (wantV + 2) * 8;
  u8(bufRV, rvPad).fill(0xa5);
  u8(bufRI, riPad).fill(0xa5);
  u8(bufW, wBytes).fill(0x5a);
  assert.equal(
    lib.call("ref_subdivide", bufV, word(nv), bufI, word(ni), bufRV, word(wantV + 2), bufRI, word(wantI + 4), bufW, word(ni), bufO),
    OK, name + ": subdivide",
  );
  assert.deepEqual(Array.from(words(bufO, 4), Number), [wantM, wantV, wantI, want.fallbacks], name + ": report");

  // Exact midpoint ordering in work[0..wantM].
  const gw = u32(bufW, wantM * 3);
  for (let k = 0; k < wantM; k++) {
    assert.deepEqual([gw[3 * k], gw[3 * k + 1]], want.edges[k], name + ": edge " + k);
  }
  const gv = f32(bufRV, wantV * 6);
  for (let i = 0; i < wantV; i++) {
    for (let k = 0; k < 3; k++) assert.equal(gv[6 * i + k], want.outVerts[i][k], name + ": pos " + i);
    for (let k = 3; k < 6; k++) assert.ok(Math.abs(gv[6 * i + k] - want.outVerts[i][k]) <= 1e-6, name + ": norm " + i);
  }
  untouched(bufRV, wantV * 24, rvPad, name + ": results tail");
  if (wantI > 0) assert.deepEqual([...u32(bufRI, wantI)], want.outIndices, name + ": refined indices");
  untouched(bufRI, wantI * 4, riPad, name + ": refined tail");

  u8(bufRU, ruPad).fill(0xa5);
  assert.equal(lib.call("ref_subdivide_uvs", bufU, word(nv), bufW, word(wantM), bufRU, word(wantV + 2)), OK, name + ": uvs");
  const gu = f32(bufRU, wantV * 2);
  for (let i = 0; i < wantV; i++) assert.deepEqual([gu[2 * i], gu[2 * i + 1]], want.outUvs[i], name + ": uv " + i);
  untouched(bufRU, wantV * 8, ruPad, name + ": uvs tail");
  return want;
}

// 1. Sparse vertex buffers, exact count == len(indices) threshold, empty and all-degenerate.
for (const [name, nv, idx] of [
  ["sparse_boundary_plus1", 7, [0, 6, 3, 3, 6, 0]],
  ["dense_boundary_exact", 6, [0, 5, 3, 3, 5, 0]],
  ["sparse_wide_gaps", 240, [239, 0, 120, 120, 239, 1, 77, 77, 239, 50, 50, 50, 0, 1, 239]],
  ["sparse_all_degenerate", 32, [31, 31, 31, 0, 0, 0, 15, 15, 15]],
  ["dense_all_degenerate", 9, [8, 8, 8, 0, 0, 0, 4, 4, 4]],
  ["empty_indices", 5, []],
]) {
  const {vs, uvs} = makeVerts(nv, 100 + nv + idx.length);
  verifyMesh(name, vs, idx, uvs);
}

// 2. High-valence fans: random order, heavy duplicates and a median-of-three stress case.
{
  const rim = 96, rng = makeRng(2027);
  const perm = Array.from({length: rim}, (_, i) => i + 1);
  for (let i = rim - 1; i > 0; i--) { const j = rng() % (i + 1); [perm[i], perm[j]] = [perm[j], perm[i]]; }
  const idx = [];
  for (let i = 0; i < rim; i++) idx.push(0, perm[i], perm[(i + 1) % rim]);
  const {vs, uvs} = makeVerts(rim + 1, 201);
  verifyMesh("high_valence_fan_192", vs, idx, uvs);
}
{
  const {vs, uvs} = makeVerts(10, 202);
  const idx = [];
  for (let i = 0; i < 80; i++) idx.push(0, 1 + (i % 3), 1 + ((i + 1) % 3));
  verifyMesh("high_valence_heavy_dups", vs, idx, uvs);
}
{
  // Median-of-three stress sequence on 160 hub edges.
  const n = 160, k = n >> 1, killer = [];
  for (let i = 1; i <= k; i++) killer.push(i % 2 === 1 ? i : k + i - 1);
  for (let i = 1; i <= k; i++) killer.push(2 * i);
  const idx = [];
  for (let i = killer.length - 2; i >= 0; i -= 2) idx.push(0, killer[i + 1], killer[i]);
  const {vs, uvs} = makeVerts(Math.max(...killer) + 1, 203);
  verifyMesh("high_valence_med3_killer", vs, idx, uvs);
}
{
  // Block saturation: left block all >= pivot, right block all < pivot, pivot dups in middle.
  const N = 160, vals = [];
  for (let i = 0; i < N; i++) {
    if (i === 0) vals.push(1);
    else if (i === (N >> 1)) vals.push(80);
    else if (i === N - 1) vals.push(159);
    else if (i < 50) vals.push(81 + (i % 70));
    else if (i > N - 50) vals.push(2 + (i % 70));
    else vals.push(80);
  }
  const idx = [];
  for (let i = vals.length - 2; i >= 0; i -= 2) idx.push(0, vals[i + 1], vals[i]);
  const {vs, uvs} = makeVerts(165, 204);
  verifyMesh("high_valence_block_sat", vs, idx, uvs);
}

// 3. Mixed repeated & degenerate faces with randomized face order, corner rotation, and winding flips.
function verifyOrderInvariance(name, nv, baseTris) {
  const {vs, uvs} = makeVerts(nv, 300 + nv);
  const rng = makeRng(400 + nv);
  const baseWant = verifyMesh(name + "_base", vs, baseTris.flat(), uvs);
  for (let p = 0; p < 8; p++) {
    const tris = baseTris.map(t => [...t]);
    for (let i = tris.length - 1; i > 0; i--) { const j = rng() % (i + 1); [tris[i], tris[j]] = [tris[j], tris[i]]; }
    for (let i = 0; i < tris.length; i++) {
      const rot = rng() % 3, t = tris[i];
      let r = [t[rot], t[(rot + 1) % 3], t[(rot + 2) % 3]];
      if (rng() & 1) r = [r[0], r[2], r[1]];
      tris[i] = r;
    }
    const permWant = verifyMesh(name + "_perm" + p, vs, tris.flat(), uvs);
    assert.deepEqual(permWant.edges, baseWant.edges, name + " perm " + p + " edges");
    assert.equal(permWant.fallbacks, baseWant.fallbacks, name + " perm " + p + " fallbacks");
    assert.deepEqual(permWant.outVerts, baseWant.outVerts, name + " perm " + p + " verts");
    assert.deepEqual(permWant.outUvs, baseWant.outUvs, name + " perm " + p + " uvs");
  }
}

{
  // Dense mixed fan: high valence + repeated + reversed + non-manifold + 2- and 3-corner degenerates.
  const tris = [];
  for (let i = 1; i <= 36; i++) tris.push([0, i, (i % 36) + 1]);
  for (let i = 1; i <= 8; i++) tris.push([0, (i % 36) + 1, i]);
  tris.push([0, 7, 19], [0, 7, 19], [0, 0, 40], [0, 41, 0], [42, 0, 0], [0, 0, 0], [45, 45, 45], [38, 39, 38]);
  verifyOrderInvariance("dense_mixed_fan", 50, tris);
}
{
  // Sparse mixed mesh: count=120 > len(indices)=36, repeated + reversed + degenerates.
  const tris = [
    [119, 0, 60], [60, 0, 119], [0, 119, 60], [0, 0, 119], [119, 0, 0], [0, 119, 0],
    [17, 17, 17], [10, 80, 80], [10, 80, 95], [95, 80, 10], [1, 2, 3], [118, 118, 118],
  ];
  verifyOrderInvariance("sparse_mixed", 120, tris);
}

// 4. Error behavior and untouched-output preservation across dense, sparse, empty, measure, and uvs.
function checkSubErr(label, verts, indices, nr, nf, nw, wantErr) {
  const nv = verts.length, ni = indices.length;
  const vm = f32(bufV, nv * 6);
  for (let i = 0; i < nv; i++) for (let k = 0; k < 6; k++) vm[i * 6 + k] = verts[i][k];
  if (ni > 0) u32(bufI, ni).set(indices);
  const rvBytes = Math.max(nr, 4) * 24 + 48, riBytes = Math.max(nf, 4) * 4 + 48;
  u8(bufRV, rvBytes).fill(0xa5);
  u8(bufRI, riBytes).fill(0xa5);
  assert.equal(
    lib.call("ref_subdivide", bufV, word(nv), bufI, word(ni), bufRV, word(nr), bufRI, word(nf), bufW, word(nw), bufO),
    wantErr, label,
  );
  untouched(bufRV, 0, rvBytes, label + " rv");
  untouched(bufRI, 0, riBytes, label + " ri");
}

for (const [tag, nv] of [["dense", 4], ["sparse", 24]]) {
  const {vs} = makeVerts(nv, 500 + nv);
  const sq = [0, 1, 2, 0, 2, 3];
  checkSubErr(tag + "_len", vs, [0, 1, 2, 0, 2], nv + 6, 24, 6, LEN);
  checkSubErr(tag + "_idx", vs, [0, 1, nv, 0, 2, 3], nv + 6, 24, 6, IDX);
  const badNan = vs.map(v => [...v]); badNan[nv - 1][1] = NaN; // unused vertex in sparse!
  checkSubErr(tag + "_nan_unused", badNan, sq, nv + 6, 24, 6, NONFINITE);
  const badNorm = vs.map(v => [...v]); badNorm[nv - 1][3] = 0; badNorm[nv - 1][4] = 0; badNorm[nv - 1][5] = 0;
  checkSubErr(tag + "_norm_unused", badNorm, sq, nv + 6, 24, 6, NORMAL);
  checkSubErr(tag + "_cap_work", vs, sq, nv + 5, 24, 5, CAP);
  checkSubErr(tag + "_cap_results", vs, sq, nv + 4, 24, 6, CAP);
  checkSubErr(tag + "_cap_refined", vs, sq, nv + 5, 23, 6, CAP);
}
checkSubErr("empty_cap_results", makeVerts(5, 510).vs, [], 4, 0, 0, CAP);

// measure errors including u32 overflow boundaries on wasm32 and wasm64.
u32(bufI, 6).set([0, 1, 2, 0, 2, 3]);
assert.equal(lib.call("ref_measure", word(4), bufI, word(5), bufW, word(6), bufO), LEN, "measure len");
assert.equal(lib.call("ref_measure", word(3), bufI, word(6), bufW, word(6), bufO), IDX, "measure idx");
assert.equal(lib.call("ref_measure", word(4), bufI, word(6), bufW, word(5), bufO), CAP, "measure work");
assert.equal(lib.call("ref_measure", word(4294967290), bufI, word(6), bufW, word(6), bufO), OK, "measure max u32");
assert.deepEqual(Array.from(words(bufO, 3), Number), [5, 4294967295, 24], "measure max u32 size");
assert.equal(lib.call("ref_measure", word(4294967291), bufI, word(6), bufW, word(6), bufO), CAP, "measure u32 overflow");
if (wide) {
  assert.equal(lib.call("ref_measure", word(4294967296), bufI, word(0), bufW, word(0), bufO), CAP, "measure wasm64 count > u32");
}

// subdivide_uvs error preservation.
{
  const uv = f32(bufU, 8); uv.set([0, 0, 1, 0, 1, 1, 0, 1]);
  const mid = u32(bufW, 6); mid.set([0, 1, 0, 2, 3, 0]);
  const ruBytes = 10 * 8;
  const checkUv = (label, nu, nm, nr, want) => {
    u8(bufRU, ruBytes).fill(0xa5);
    assert.equal(lib.call("ref_subdivide_uvs", bufU, word(nu), bufW, word(nm), bufRU, word(nr)), want, label);
    untouched(bufRU, 0, ruBytes, label);
  };
  checkUv("uv_idx_b", 3, 2, 6, IDX);
  mid.set([4, 1, 0]);
  checkUv("uv_idx_a", 4, 1, 6, IDX);
  mid.set([0, 1, 0, 2, 3, 0]);
  checkUv("uv_cap_mid", 4, 2, 5, CAP);
  checkUv("uv_cap_old", 4, 0, 3, CAP);
  uv[5] = Infinity;
  checkUv("uv_nonfinite", 4, 2, 6, NONFINITE);
}
`

func TestWasmRefineEdges(t *testing.T) {
	testWasmStdLibrary(t, wasmRefineEdgesLibrary, wasmRefineEdgesHost)
}
