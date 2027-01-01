package tests

import "testing"

// Focused Wasm32/64 regression for std/mesh.smooth_tangents covering the
// wrap-seam, mirrored-seam, 4-way crossing, handedness, and seam-grouping
// findings from bench/mesh/seams.
const wasmSmoothSeamsLibrary = `module lib
import "std/mesh"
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

contract { requires "vertices, uvs, indices, sources, work and out_added address disjoint aligned slices" }
func split_raw(
    vertices: RawPtr[scene.Vertex], nv: usize,
    uvs: RawPtr[scene.Vec2], nu: usize,
    indices: RawPtr[u32], ni: usize,
    sources: RawPtr[u32], ns: usize,
    work: RawPtr[u32], nw: usize,
    out_added: RawPtr[usize]
) -> u32 {
    unsafe {
        with vs := ptr_view_seq(vertices, nv) {
        with u := ptr_view_seq(uvs, nu) {
        with idx := ptr_edit_seq(indices, ni) {
        with src := ptr_edit_seq(sources, ns) {
        with w := ptr_edit_seq(work, nw) {
        with added := ptr_edit_seq(out_added, 1usize) {
            match mesh.split_mirrored(vs, u, idx, src, w) {
                Ok(n) => {
                    added[0usize] = n
                    return 0u32
                }
                Err(e) => return err_code(e)
            }
        } } } } } }
    }
}

contract { requires "vertices, uvs, indices, results, work and report address disjoint aligned slices" }
func tangents_raw(
    vertices: RawPtr[scene.Vertex], nv: usize,
    uvs: RawPtr[scene.Vec2], nu: usize,
    indices: RawPtr[u32], ni: usize,
    results: RawPtr[scene.Tangent], nr: usize,
    work: RawPtr[mesh.Sum], nw: usize,
    report: RawPtr[usize]
) -> u32 {
    unsafe {
        with vs := ptr_view_seq(vertices, nv) {
        with u := ptr_view_seq(uvs, nu) {
        with idx := ptr_view_seq(indices, ni) {
        with res := ptr_edit_seq(results, nr) {
        with w := ptr_edit_seq(work, nw) {
        with rep := ptr_edit_seq(report, 3usize) {
            match mesh.tangents(vs, u, idx, res, w) {
                Ok(r) => {
                    rep[0usize] = r.skipped
                    rep[1usize] = r.fallbacks
                    rep[2usize] = r.mixed
                    return 0u32
                }
                Err(e) => return err_code(e)
            }
        } } } } } }
    }
}

contract { requires "vertices, uvs, indices, groups, results, work and report address disjoint aligned slices" }
func smooth_raw(
    vertices: RawPtr[scene.Vertex], nv: usize,
    uvs: RawPtr[scene.Vec2], nu: usize,
    indices: RawPtr[u32], ni: usize,
    groups: RawPtr[u32], ng: usize,
    results: RawPtr[scene.Tangent], nr: usize,
    work: RawPtr[mesh.Sum], nw: usize,
    report: RawPtr[usize]
) -> u32 {
    unsafe {
        with vs := ptr_view_seq(vertices, nv) {
        with u := ptr_view_seq(uvs, nu) {
        with idx := ptr_view_seq(indices, ni) {
        with grp := ptr_view_seq(groups, ng) {
        with res := ptr_edit_seq(results, nr) {
        with w := ptr_edit_seq(work, nw) {
        with rep := ptr_edit_seq(report, 3usize) {
            match mesh.smooth_tangents(vs, u, idx, grp, res, w) {
                Ok(r) => {
                    rep[0usize] = r.skipped
                    rep[1usize] = r.fallbacks
                    rep[2usize] = r.mixed
                    return 0u32
                }
                Err(e) => return err_code(e)
            }
        } } } } } } }
    }
}

contract { requires "vertices, tangents and dst address disjoint aligned slices of length n" }
func bitangents_raw(
    vertices: RawPtr[scene.Vertex],
    tangents: RawPtr[scene.Tangent],
    dst: RawPtr[scene.Vec3],
    n: usize
) -> u32 {
    unsafe {
        with vs := ptr_view_seq(vertices, n) {
        with ts := ptr_view_seq(tangents, n) {
        with bs := ptr_edit_seq(dst, n) {
            for i in 0usize..n { bs[i] = mesh.bitangent(vs[i].normal, ts[i]) }
            return 0u32
        } } }
    }
}

extern "C" func mesh_split_mirrored(
    vertices: RawPtr[scene.Vertex], nv: usize,
    uvs: RawPtr[scene.Vec2], nu: usize,
    indices: RawPtr[u32], ni: usize,
    sources: RawPtr[u32], ns: usize,
    work: RawPtr[u32], nw: usize,
    out_added: RawPtr[usize]
) -> u32 {
    return split_raw(vertices, nv, uvs, nu, indices, ni, sources, ns, work, nw, out_added)
}

extern "C" func mesh_tangents(
    vertices: RawPtr[scene.Vertex], nv: usize,
    uvs: RawPtr[scene.Vec2], nu: usize,
    indices: RawPtr[u32], ni: usize,
    results: RawPtr[scene.Tangent], nr: usize,
    work: RawPtr[mesh.Sum], nw: usize,
    report: RawPtr[usize]
) -> u32 {
    return tangents_raw(vertices, nv, uvs, nu, indices, ni, results, nr, work, nw, report)
}

extern "C" func mesh_smooth_tangents(
    vertices: RawPtr[scene.Vertex], nv: usize,
    uvs: RawPtr[scene.Vec2], nu: usize,
    indices: RawPtr[u32], ni: usize,
    groups: RawPtr[u32], ng: usize,
    results: RawPtr[scene.Tangent], nr: usize,
    work: RawPtr[mesh.Sum], nw: usize,
    report: RawPtr[usize]
) -> u32 {
    return smooth_raw(vertices, nv, uvs, nu, indices, ni, groups, ng, results, nr, work, nw, report)
}

extern "C" func mesh_bitangents(
    vertices: RawPtr[scene.Vertex],
    tangents: RawPtr[scene.Tangent],
    dst: RawPtr[scene.Vec3],
    n: usize
) -> u32 {
    return bitangents_raw(vertices, tangents, dst, n)
}
`

const wasmSmoothSeamsHost = `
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
    mesh_split_mirrored: Array(11).fill("usize"),
    mesh_tangents: Array(11).fill("usize"),
    mesh_smooth_tangents: Array(13).fill("usize"),
    mesh_bitangents: Array(4).fill("usize"),
  },
  arch,
  {
    mesh_split_mirrored: "u32",
    mesh_tangents: "u32",
    mesh_smooth_tangents: "u32",
    mesh_bitangents: "u32",
  },
);

const OK = 0, LEN = 1, IDX = 2, NONFINITE = 3, NORMAL = 4, CAP = 5;
const MAX_V = 128, MAX_I = 512;
const align8 = n => (n + 7) & ~7;
const sizes = [
  align8(MAX_V * 24 + 64),      // vertices (6 f32)
  align8(MAX_V * 8 + 64),       // uvs (2 f32)
  align8(MAX_I * 4 + 64),       // indices (u32)
  align8(MAX_V * 4 + 64),       // groups (u32)
  align8(MAX_V * 4 + 64),       // sources (u32)
  align8(MAX_V * 4 + 64),       // split work (u32)
  align8(MAX_V * 16 + 64),      // results (4 f32)
  align8(4 * MAX_V * 32 + 64),  // sum work (4 * MAX_V * 4 f64)
  align8(MAX_V * 12 + 64),      // bitangents (3 f32)
  64,                           // report / out_added (3 words)
];
const base = lib.reserve(sizes.reduce((a, b) => a + b, 0));
let off = 0;
const [bufV, bufU, bufI, bufG, bufSrc, bufSW, bufRes, bufWork, bufB, bufRep] = sizes.map(s => {
  const p = base + word(off); off += s; return p;
});

const u8 = (p, n) => lib.view(p, n, 8);
const f32 = (p, n) => { const b = lib.view(p, n * 4, 4); return new Float32Array(b.buffer, b.byteOffset, n); };
const f64 = (p, n) => { const b = lib.view(p, n * 8, 8); return new Float64Array(b.buffer, b.byteOffset, n); };
const u32 = (p, n) => { const b = lib.view(p, n * 4, 4); return new Uint32Array(b.buffer, b.byteOffset, n); };
const words = (p, n) => { const b = lib.view(p, n * wsize, wsize); return new Words(b.buffer, b.byteOffset, n); };

const dot3 = (a, b) => a[0]*b[0] + a[1]*b[1] + a[2]*b[2];
const cross3 = (a, b) => [a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]];
const norm3 = a => Math.hypot(a[0], a[1], a[2]);
const degApart = (a, b) => Math.atan2(norm3(cross3(a, b)), dot3(a, b)) * 180 / Math.PI;
const sameTangent = (a, b) => a[0] === b[0] && a[1] === b[1] && a[2] === b[2] && a[3] === b[3];

function writeMesh(m) {
  const vs = f32(bufV, m.verts.length * 6);
  m.verts.forEach((v, i) => vs.set(v, i * 6));
  const us = f32(bufU, m.uvs.length * 2);
  m.uvs.forEach((u, i) => us.set(u, i * 2));
  u32(bufI, m.indices.length).set(m.indices);
  if (m.groups) u32(bufG, m.groups.length).set(m.groups);
}

function dirtyWork(nSums) {
  const w = f64(bufWork, nSums * 4);
  for (let i = 0; i < nSums; i++) w.set([500, 600, 700, 1000], i * 4);
}

function runTangents(m) {
  const n = m.verts.length;
  writeMesh(m);
  u8(bufRes, (n + 2) * 16).fill(0xa5);
  dirtyWork(2 * n);
  const rc = lib.call("mesh_tangents",
    bufV, word(n), bufU, word(m.uvs.length), bufI, word(m.indices.length),
    bufRes, word(n), bufWork, word(2 * n), bufRep);
  assert.equal(rc, OK);
  assert.ok(u8(bufRes, (n + 2) * 16).subarray(n * 16).every(b => b === 0xa5));
  const rep = Array.from(words(bufRep, 3), Number);
  const raw = f32(bufRes, n * 4);
  const ts = Array.from({length: n}, (_, i) => [raw[4*i], raw[4*i+1], raw[4*i+2], raw[4*i+3]]);
  return {report: {skipped: rep[0], fallbacks: rep[1], mixed: rep[2]}, tangents: ts};
}

function runSmooth(m, opts = {}) {
  const nv = opts.nv ?? m.verts.length;
  const nu = opts.nu ?? m.uvs.length;
  const ni = opts.ni ?? m.indices.length;
  const ng = opts.ng ?? m.groups.length;
  const nr = opts.nr ?? nv;
  const nw = opts.nw ?? 4 * nv;
  writeMesh(m);
  const guardBytes = Math.max(nr, nv) * 16 + 32;
  u8(bufRes, guardBytes).fill(0xa5);
  dirtyWork(Math.max(nw, 1));
  const rc = lib.call("mesh_smooth_tangents",
    bufV, word(nv), bufU, word(nu), bufI, word(ni), bufG, word(ng),
    bufRes, word(nr), bufWork, word(nw), bufRep);
  if (rc !== OK) {
    assert.ok(u8(bufRes, guardBytes).every(b => b === 0xa5), "error modified results");
    return {status: rc};
  }
  assert.ok(u8(bufRes, guardBytes).subarray(nr * 16).every(b => b === 0xa5), "wrote past results");
  const rep = Array.from(words(bufRep, 3), Number);
  const raw = f32(bufRes, nr * 4);
  const ts = Array.from({length: nr}, (_, i) => [raw[4*i], raw[4*i+1], raw[4*i+2], raw[4*i+3]]);
  return {status: OK, report: {skipped: rep[0], fallbacks: rep[1], mixed: rep[2]}, tangents: ts};
}

function runSplitMirrored(m) {
  const n = m.verts.length;
  writeMesh(m);
  const rc = lib.call("mesh_split_mirrored",
    bufV, word(n), bufU, word(n), bufI, word(m.indices.length),
    bufSrc, word(n), bufSW, word(n), bufRep);
  assert.equal(rc, OK);
  const added = Number(words(bufRep, 1)[0]);
  const sources = Array.from(u32(bufSrc, added));
  const newIndices = Array.from(u32(bufI, m.indices.length));
  const verts = m.verts.slice(), uvs = m.uvs.slice(), groups = m.groups.slice();
  for (const s of sources) {
    verts.push(verts[s].slice());
    uvs.push(uvs[s].slice());
    groups.push(groups[s]);
  }
  return {added, mesh: {...m, verts, uvs, indices: newIndices, groups}};
}

function runBitangents(m, tangents) {
  const n = m.verts.length;
  writeMesh(m);
  const ts = f32(bufRes, n * 4);
  tangents.forEach((t, i) => ts.set(t, i * 4));
  assert.equal(lib.call("mesh_bitangents", bufV, bufRes, bufB, word(n)), OK);
  const raw = f32(bufB, n * 3);
  return Array.from({length: n}, (_, i) => [raw[3*i], raw[3*i+1], raw[3*i+2]]);
}

const thereAndBack = s => s <= 0.5 ? 2 * s : 2 - 2 * s;

// Surface builder matching bench/mesh/seams/seams.kern.
function buildSurface(shape, texture) {
  const segments = 12, rows = 4, cols = segments + 1;
  const torus = shape === "torus";
  const around = i => 2 * Math.PI * i / segments;
  const along = j => torus ? (-90 + 90 * j) * Math.PI / 180 : (-60 + 30 * j) * Math.PI / 180;
  const signU = col => (texture === "halvesU" && col >= segments / 2) ? -1 : 1;
  const signV = row => texture === "flipped" ? -1 : (texture === "halvesV" && row >= rows / 2 ? -1 : 1);
  const exact = (angle, height, su, sv) => {
    const ca = Math.cos(angle), sa = Math.sin(angle), ch = Math.cos(height), sh = Math.sin(height);
    return {
      n: [ch * ca, ch * sa, sh],
      t: [-sa * su, ca * su, 0],
      b: [-sh * ca * sv, -sh * sa * sv, ch * sv],
    };
  };

  const verts = [], uvs = [], groups = [], indices = [];
  for (let j = 0; j <= rows; j++) {
    for (let i = 0; i <= segments; i++) {
      const rj = torus ? j % rows : j;
      const angle = around(i % segments);
      const height = along(rj);
      const n = exact(angle, height, 1, 1).n;
      const p = torus ? [n[0] + 3 * Math.cos(angle), n[1] + 3 * Math.sin(angle), n[2]] : n;
      verts.push([Math.fround(p[0]), Math.fround(p[1]), Math.fround(p[2]), Math.fround(n[0]), Math.fround(n[1]), Math.fround(n[2])]);
      let u = i / segments, v = j / rows;
      if (texture === "flipped") { u = 3 * u - 1; v = -v; }
      else if (texture === "halvesU") { u = thereAndBack(u); }
      else if (texture === "halvesV") { v = thereAndBack(v); }
      uvs.push([Math.fround(u), Math.fround(v)]);
      groups.push(rj * cols + (i % segments));
    }
  }
  for (let j = 0; j < rows; j++) {
    for (let i = 0; i < segments; i++) {
      const a = j * cols + i, d = a + cols;
      indices.push(a, a + 1, d + 1, a, d + 1, d);
    }
  }
  const corner = (m, col, row, right, upper) => {
    const k = (right && upper) ? 2 : (upper ? 5 : (right ? 1 : 0));
    return m.indices[6 * (row * segments + col) + k];
  };
  return {shape, texture, segments, rows, cols, verts, uvs, groups, indices, around, along, signU, signV, exact, corner};
}

function checkHandednessAndGrouping(m, before, after, maxBitangentErr) {
  const n = m.verts.length;
  const members = new Array(n).fill(0);
  for (const g of m.groups) members[g]++;
  const firsts = new Array(2 * n).fill(-1);
  let mirrored = 0;
  for (let i = 0; i < n; i++) {
    const side = after[i][3] < 0 ? 1 : 0;
    if (side) mirrored++;
    assert.equal(after[i][3], before[i][3], m.shape + "/" + m.texture + " v" + i + " changed w");
    if (members[m.groups[i]] === 1) {
      assert.ok(sameTangent(after[i], before[i]), m.shape + "/" + m.texture + " ungrouped v" + i + " changed");
    }
    const slot = 2 * m.groups[i] + side;
    if (firsts[slot] === -1) firsts[slot] = i;
    else assert.ok(sameTangent(after[i], after[firsts[slot]]), m.shape + "/" + m.texture + " same-handed group split");
  }
  const bits = runBitangents(m, after);
  const seen = new Set();
  let worstBitangent = 0;
  for (let row = 0; row < m.rows; row++) {
    for (let col = 0; col < m.segments; col++) {
      for (const right of [false, true]) {
        for (const upper of [false, true]) {
          const k = m.corner(m, col, row, right, upper);
          if (seen.has(k)) continue;
          seen.add(k);
          const su = m.signU(col), sv = m.signV(row);
          assert.equal(after[k][3], su * sv, m.shape + "/" + m.texture + " wrong w at v" + k);
          const wantB = m.exact(m.around(col + (right ? 1 : 0)), m.along(row + (upper ? 1 : 0)), su, sv).b;
          const err = degApart(bits[k], wantB);
          if (err > worstBitangent) worstBitangent = err;
          assert.ok(err <= maxBitangentErr, m.shape + "/" + m.texture + " bitangent error " + err + " at v" + k);
        }
      }
    }
  }
  return {mirrored, checked: seen.size, worstBitangent};
}

// 1. Wrap seams (plain w=+1 and v-flipped + repeated-u w=-1) close completely.
for (const [texture, wantW] of [["plain", 1], ["flipped", -1]]) {
  const m = buildSurface("sphere", texture);
  const before = runTangents(m);
  const after = runSmooth(m);
  assert.deepEqual(before.report, {skipped: 0, fallbacks: 0, mixed: 0});
  assert.deepEqual(after.report, {skipped: 0, fallbacks: 0, mixed: 0});
  const h = checkHandednessAndGrouping(m, before.tangents, after.tangents, 0.01);
  assert.equal(h.mirrored, wantW < 0 ? m.verts.length : 0);
  for (let row = 0; row <= m.rows; row++) {
    const a = row * m.cols, b = a + m.segments;
    const s = Math.abs(Math.sin(m.along(row)));
    const wantJump = 2 * Math.atan(s * Math.tan(Math.PI / m.segments)) * 180 / Math.PI;
    assert.ok(Math.abs(degApart(before.tangents[a], before.tangents[b]) - wantJump) < 1e-3);
    assert.ok(sameTangent(after.tangents[a], after.tangents[b]));
    assert.equal(after.tangents[a][3], wantW);
    assert.ok(degApart(after.tangents[a], [0, 1, 0]) < 1e-3);
  }
}

// 2. Mirror line in u (halvesU): split_mirrored removes mixed vertices, and
// opposite-handed copies in the same group are averaged separately so each keeps
// its own tangent and handedness.
{
  const raw = buildSurface("sphere", "halvesU");
  const pre = runTangents(raw);
  assert.equal(pre.report.mixed, raw.rows + 1);
  const {added, mesh: m} = runSplitMirrored(raw);
  assert.equal(added, raw.rows + 1);
  const before = runTangents(m);
  const after = runSmooth(m);
  assert.deepEqual(before.report, {skipped: 0, fallbacks: 0, mixed: 0});
  assert.deepEqual(after.report, {skipped: 0, fallbacks: 0, mixed: 0});
  const h = checkHandednessAndGrouping(m, before.tangents, after.tangents, 14);
  assert.equal(h.mirrored, (m.rows + 1) * (m.segments / 2 + 1));
  assert.ok(h.worstBitangent > 12);
  for (let i = 0; i < m.verts.length; i++) {
    assert.ok(sameTangent(before.tangents[i], after.tangents[i]), "halvesU v" + i + " should keep its tangent");
  }
  const topA = m.rows * m.cols, topB = topA + m.segments;
  assert.equal(m.groups[topA], m.groups[topB]);
  assert.equal(after.tangents[topA][3], 1);
  assert.equal(after.tangents[topB][3], -1);
  assert.ok(degApart(after.tangents[topA], after.tangents[topB]) > 150);
  // Check the split_mirrored interior mirror line at column segments/2 as well.
  const midPos = m.corner(m, m.segments / 2 - 1, m.rows - 1, true, true);
  const midNeg = m.corner(m, m.segments / 2, m.rows - 1, false, true);
  assert.notEqual(midPos, midNeg);
  assert.equal(m.groups[midPos], m.groups[midNeg]);
  assert.equal(after.tangents[midPos][3], 1);
  assert.equal(after.tangents[midNeg][3], -1);
}

// 3. Wrap seam crossing a mirror line (torus halvesV): 4 copies share one group,
// 2 with w=+1 and 2 with w=-1; each handedness pair closes independently.
{
  const raw = buildSurface("torus", "halvesV");
  const pre = runTangents(raw);
  assert.equal(pre.report.mixed, raw.cols);
  const {added, mesh: m} = runSplitMirrored(raw);
  assert.equal(added, raw.cols);
  const before = runTangents(m);
  const after = runSmooth(m);
  assert.deepEqual(before.report, {skipped: 0, fallbacks: 0, mixed: 0});
  assert.deepEqual(after.report, {skipped: 0, fallbacks: 0, mixed: 0});
  const h = checkHandednessAndGrouping(m, before.tangents, after.tangents, 0.01);
  assert.equal(h.mirrored, 3 * m.cols);
  const last = m.segments - 1;
  for (const [rowBelow, rowAbove, upBelow, upAbove] of [[1, 2, true, false], [0, 3, false, true]]) {
    const pos = [m.corner(m, last, rowBelow, true, upBelow), m.corner(m, 0, rowBelow, false, upBelow)];
    const neg = [m.corner(m, last, rowAbove, true, upAbove), m.corner(m, 0, rowAbove, false, upAbove)];
    const four = [...pos, ...neg];
    assert.equal(new Set(four).size, 4, "crossing must have 4 distinct vertices");
    for (const v of four) assert.equal(m.groups[v], m.groups[pos[0]], "all 4 copies must share one group");
    for (const pair of [pos, neg]) {
      assert.ok(degApart(before.tangents[pair[0]], before.tangents[pair[1]]) > 29.9);
      assert.ok(sameTangent(after.tangents[pair[0]], after.tangents[pair[1]]));
      assert.ok(degApart(after.tangents[pair[0]], [0, 1, 0]) < 1e-3);
    }
    assert.equal(after.tangents[pos[0]][3], 1);
    assert.equal(after.tangents[neg[0]][3], -1);
  }
}

// 4. Cancelled same-handedness group fallback and untouched-output errors.
{
  const twoSquares = (leftUV, rightUV) => {
    const verts = [], uvs = [];
    for (const [side, uv] of [[0, leftUV], [1, rightUV]]) {
      const x = 2 * side - 1;
      for (const [px, py] of [[0, 0], [0, 1], [x, 0], [x, 1]]) {
        verts.push([px, py, 0, 0, 0, 1]);
        uvs.push(uv(px, py));
      }
    }
    return {
      verts, uvs,
      indices: [2, 0, 1, 2, 1, 3, 4, 6, 7, 4, 7, 5],
      groups: [0, 1, 2, 3, 0, 1, 6, 7],
    };
  };

  // Opposite +u and -u with the same handedness (w=+1) cancel in the group and
  // fall back to each vertex's own tangent.
  const cancelled = twoSquares((x, y) => [x, y], (x, y) => [-x, -y]);
  const res = runSmooth(cancelled);
  assert.equal(res.status, OK);
  assert.deepEqual(res.report, {skipped: 0, fallbacks: 4, mixed: 0});
  assert.deepEqual(res.tangents[0], [1, 0, 0, 1]);
  assert.deepEqual(res.tangents[4], [-1, 0, 0, 1]);

  const good = () => twoSquares((x, y) => [x, y], (x, y) => [x + 2, y - 3]);
  assert.equal(runSmooth(good()).status, OK);
  assert.equal(runSmooth(good(), {ng: 7}).status, LEN);
  assert.equal(runSmooth(good(), {nr: 7}).status, LEN);
  assert.equal(runSmooth(good(), {nw: 31}).status, CAP);

  const badWrap = good(); badWrap.uvs[4][0] = 0.25;
  assert.equal(runSmooth(badWrap).status, IDX);

  const badGroup = good(); badGroup.groups[4] = 8;
  assert.equal(runSmooth(badGroup).status, IDX);

  const crease = good(); crease.verts[4] = [0, 0, 0, 0, 1, 0];
  assert.equal(runSmooth(crease).status, NORMAL);

  const nonFinite = good(); nonFinite.uvs[4][0] = Infinity;
  assert.equal(runSmooth(nonFinite).status, NONFINITE);
}
`

func TestWasmSmoothSeams(t *testing.T) {
	testWasmStdLibrary(t, wasmSmoothSeamsLibrary, wasmSmoothSeamsHost)
}
