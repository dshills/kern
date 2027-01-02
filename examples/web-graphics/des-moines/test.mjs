// Run after build.mjs. Exercise every second of the rail independently of
// browser frame rate, then verify picking and playback through the real host.
import {Matrix4, Quaternion, Vector3} from 'three';
import {damSpans, mirrorLevel, poolLevel, pierFootprint} from './waterline.mjs';
import {OBB} from 'three/addons/math/OBB.js';
import assert from 'node:assert/strict';
import {gunzipSync} from 'node:zlib';
import {readFileSync} from 'node:fs';
import {openScene} from '../scene-session.mjs';
import {withBrowser} from '../test/launch.mjs';
import './forest-test.mjs';
const dir = new URL('../../../dist/des-moines/', import.meta.url);
// Check that the supplied survey really contains the new roof coordinates
// and each projected skyline strip. A stale map otherwise loads silently.
// The build lowers the terrain under the promenade, so read its copy.
const shippedMap = readFileSync(new URL('survey.gz', dir));
const map = gunzipSync(shippedMap);
const rawMap = gunzipSync(readFileSync(new URL('survey.gz', import.meta.url)));
assert.ok(
  readFileSync(new URL('index.html', dir)).includes(shippedMap.toString('base64')),
  'Page built with another terrain',
);
const startBuildings = 8 + map.readUInt32LE(0) * 6 + map.readUInt32LE(4) * 4;
const total = map.readUInt32LE(startBuildings);
const codes = new Set();
let roofs = 0;
for (let j = 0; j < total; j++) {
  const base = startBuildings + 8 + j * 12;
  const code = map.readInt16LE(base + 10) / 10;
  codes.add(code);
  if (code === -1) {
    roofs++;
    const east = map.readInt16LE(base) + map.readInt16LE(base + 6);
    const south = map.readInt16LE(base + 4) + map.readInt16LE(base + 8);
    assert.ok(east >= -13440 && east < 17280 && south >= -9280 && south < 6080);
  }
}
assert.ok(roofs > 1000);
for (const code of [13, 14, 15, 16, 17, 18]) assert.ok(codes.has(code));
const s = openScene(readFileSync(new URL('scene.wasm', dir)), {assets: [1]});
const width = 1280,
  height = 720;
function step(options) {
  const f = s.step({width, height, ...options});
  f.commit();
  return f.records;
}
const first = step();
const cityTrees = first.filter((r) => r.op === 5 && r.id >= 1000 && r.id % 2 === 0);
const count = cityTrees.reduce((n, r) => n + r.matrices.length / 16, 0);
assert.ok(count > 20000);
const camera = (rs) => rs.find((r) => r.op === 9);
assert.equal(first.find((r) => r.op === 5 && r.id === 96).matrices.length / 16, 480);
// Check real instance transforms, including all four rotations. The
// outer edge of each sill must project past its matching pane.
function boxes(parent, material) {
  return first
    .filter((r) => r.op === 5 && r.parent === parent && r.geometry === 1 && r.material === material)
    .flatMap(({matrices: m}) =>
      Array.from({length: m.length / 16}, (_, i) => m.subarray(i * 16, i * 16 + 16)),
    );
}
const grandPanes = boxes(38, 12);
const sills = boxes(38, 11).filter((m) => m[5] < 0.1);
assert.equal(grandPanes.length, 4 * (37 * 4 + 35 * 4));
assert.equal(sills.length, grandPanes.length);
const grandLevels = new Map();
for (const [i, pane] of grandPanes.entries()) {
  const y = pane[13].toFixed(2);
  grandLevels.set(y, (grandLevels.get(y) ?? 0) + 1);
  const sill = sills[i];
  assert.ok(Math.abs(pane[13] - sill[13] - 1.018) < 0.002);
  const normalLength = Math.hypot(pane[8], pane[10]);
  const offset = ((sill[12] - pane[12]) * pane[8] + (sill[14] - pane[14]) * pane[10]) / normalLength;
  const lip = offset + (Math.hypot(sill[8], sill[10]) - normalLength) / 2;
  assert.ok(lip > 0.3 && lip < 0.35, 'Sill must project beyond the glass');
}
assert.deepEqual(
  [...grandLevels.values()].sort((a, b) => a - b),
  [16, 16, ...Array(35).fill(32)],
);
const storefrontGlass = boxes(39, 12);
assert.equal(storefrontGlass.length, 4 * 2 * (8 * 10 + 4));
assert.ok(storefrontGlass.every((m) => Math.abs(m[14]) > 10 && m[13] - m[5] / 2 > 0.31));
const doors = storefrontGlass.filter((m) => m[0] < 1);
assert.equal(doors.length, 4 * 2 * 4 * 2);
for (const door of doors) {
  const transom = storefrontGlass.find(
    (m) => m[13] > 3 && Math.sign(m[14]) === Math.sign(door[14]) && Math.abs(m[12] - door[12]) < 0.5,
  );
  assert.ok(transom && Math.abs(door[14]) - Math.abs(transom[14]) > 0.2, 'Entry should be recessed');
}
// The renderer indexes one artwork row for each fascia/blade pair.
const signs = boxes(39, 24);
assert.equal(signs.length, 64);
for (let i = 0; i < signs.length; i += 2) {
  const fascia = signs[i],
    blade = signs[i + 1];
  assert.ok(fascia[0] > 6 && blade[0] < 0.2 && blade[10] > 1);
  assert.ok(blade[13] - blade[5] / 2 > 3.1 && Math.abs(blade[14]) - blade[10] / 2 > 8.5);
  assert.ok(Math.abs(blade[12] - fascia[12] - 4.78) < 0.001);
  assert.equal(Math.sign(blade[14]), Math.sign(fascia[14]));
  assert.equal(
    doors.filter((m) => Math.abs(m[12] - fascia[12]) < 0.5 && Math.sign(m[14]) === Math.sign(fascia[14]))
      .length,
    2,
  );
}
const skywalk = boxes(37, 12);
for (const x of [52.5, 57.5]) assert.equal(skywalk.filter((m) => m[12] === x && m[0] < 0.06).length, 23);
// The Center Street Dam uses world coordinates and must flush under root
// before embankment() switches to the events arena site (node 34).
const damAt = (u) => -443 - Math.min(u - 82, 16) * 11/16
    - Math.max(0, Math.min(u - 98, 17)) * 7/17
    - Math.max(0, Math.min(u - 115, 30)) * 4/30 - Math.max(0, u - 145)/9;
const damBody = boxes(0, 16).filter((m) => Math.abs(m[13] - 0.35) < 0.01 && Math.abs(m[5] - 1.27) < 0.01);
const damCrest = boxes(0, 18);
assert.equal(damBody.length, 24);
assert.equal(damCrest.length, 24);
for (let i = 0; i < 24; i++) {
  const body = damBody[i],
    crest = damCrest[i];
  const x = 82 + 4.125 * (i + 0.5);
  const z = (damAt(x - 2.0625) + damAt(x + 2.0625)) / 2;
  assert.ok(Math.abs(body[12] - x) < 0.01 && Math.abs(body[14] - z) < 0.01, 'Dam body position');
  assert.ok(Math.abs(crest[12] - x) < 0.01 && Math.abs(crest[14] - z) < 0.01, 'Dam crest position');
  assert.ok(Math.abs(crest[13] - 0.94) < 0.01 && Math.abs(crest[5] - 0.15) < 0.01, 'Dam crest height');
}
// The animated spillway has to cover that crest, including the largest heave
// the shader can add. Read its swell table so the two cannot drift apart.
const film = readFileSync(new URL('film.mjs', import.meta.url)).toString();
const swell = Array.from(
  film.match(/const swell = \[([^;]*)\];/)[1].matchAll(/\[([^\]]+)\]/g),
  (row) => row[1].split(',').map(Number),
);
const heave = Number(film.match(/const heave = ([\d.]+);/)[1]);
assert.ok(swell.length === 4 && swell.flat().every(Number.isFinite) && heave > 0);
const ease = (a, b, d) => {
  const u = Math.min(1, Math.max(0, (d - a) / (b - a)));
  return u * u * (3 - 2 * u);
};
const reachOf = (d) => (swell.reduce((sum, [a, b, k]) => sum + k * ease(a, b, d), 0) * heave) / 2;

const sheet = first.find((r) => r.op === 2 && r.id === 94);
const sheetRows = 33,
  sheetColumns = 257;
assert.equal(sheet.vertices.length, sheetRows * sheetColumns * 6);
assert.equal(sheet.indices.length, (sheetRows - 1) * (sheetColumns - 1) * 6);
const sheetPoint = (i, j) => {
  const [x, y, z, ...normal] = sheet.vertices.subarray(
    (i * sheetRows + j) * 6,
    (i * sheetRows + j + 1) * 6,
  );
  return {x, y, z, normal, d: z - damAt(x)};
};
for (let i = 0; i < sheetColumns; i++) {
  const column = Array.from({length: sheetRows}, (_, j) => sheetPoint(i, j));
  // The horizontal footprint stays fixed. The upstream edge stays under the
  // pool and the other edge under the river.
  assert.ok(Math.abs(column[0].x - 82 - i * (99 / 256)) < 0.001, 'Spillway column');
  for (const [end, d, level] of [
    [column[0], -3.6, poolLevel],
    [column.at(-1), 12.6, 0],
  ]) {
    assert.ok(Math.abs(end.d - d) < 0.001, 'Spillway footprint');
    assert.ok(end.y + Math.abs(reachOf(end.d)) < level - 0.1, 'Spillway edge above the water');
  }
  for (const [j, p] of column.entries()) {
    assert.ok(Math.abs(Math.hypot(...p.normal) - 1) < 0.001 && p.normal[1] > 0, 'Spillway normal');
    if (p.d > -2.1 && p.d < 8) assert.ok(p.y - reachOf(p.d) > 0.02, 'River shows through the spillway');
    if (!j) continue;
    const q = column[j - 1];
    assert.ok(p.z > q.z, 'Folded spillway');
    // A cliff was the old defect, first inside the sheet and then upstream.
    const grade = (p.y - q.y) / (p.z - q.z);
    assert.ok(grade < 0.6 && grade > -1.1, 'Spillway discontinuity at ' + p.d);
    if (i === 0 || i === sheetColumns - 1) continue;
    // Integrating the slopes from the normals must reproduce the surface.
    const slope = (v) => -v.normal[2] / v.normal[1];
    assert.ok(
      Math.abs(p.y - q.y - ((slope(p) + slope(q)) / 2) * (p.z - q.z)) < 0.03,
      'Normal down the spillway',
    );
    const u = sheetPoint(i + 1, j);
    const rise = (v) => (-v.normal[0] * (u.x - p.x) - v.normal[2] * (u.z - p.z)) / v.normal[1];
    assert.ok(Math.abs(u.y - p.y - (rise(p) + rise(u)) / 2) < 0.03, 'Normal across the spillway');
  }
}
// Sample the tops of the actual slabs against the triangles of the sheet.
function sheetHeight(x, z) {
  const i = Math.floor((x - 82) / (99 / 256));
  if (i < 0 || i >= sheetColumns - 1) return;
  for (let k = i * (sheetRows - 1) * 6; k < (i + 1) * (sheetRows - 1) * 6; k += 3) {
    const [a, b, c] = Array.from(sheet.indices.subarray(k, k + 3), (v) =>
      sheetPoint(Math.floor(v / sheetRows), v % sheetRows),
    );
    const area = (b.x - a.x) * (c.z - a.z) - (c.x - a.x) * (b.z - a.z);
    const v = ((x - a.x) * (c.z - a.z) - (c.x - a.x) * (z - a.z)) / area;
    const w = ((b.x - a.x) * (z - a.z) - (x - a.x) * (b.z - a.z)) / area;
    if (v < -1e-4 || w < -1e-4 || v + w > 1.0001) continue;
    const low = (p) => p.y - Math.abs(reachOf(p.d));
    return low(a) * (1 - v - w) + low(b) * v + low(c) * w;
  }
  assert.fail('Spillway does not cover ' + x + ',' + z);
}
let covered = 0;
for (const m of damCrest)
  for (let a = -10; a <= 10; a++)
    for (let b = -10; b <= 10; b++) {
      const at = (k) => m[12 + k] + (m[k] * a) / 20 + m[4 + k] / 2 + (m[8 + k] * b) / 20;
      const water = sheetHeight(at(0), at(2));
      if (water === undefined) continue;
      covered++;
      assert.ok(water - at(1) > 0.08, 'Dam crest through the spillway at ' + at(0) + ',' + at(2));
    }
assert.ok(covered > 10000);
// The pool above the dam. Every edge has to end inside something solid, or
// the raised water shows as a floating sheet beside the lower river.
const poolMesh = first.find((r) => r.op === 2 && r.id === 93);
const poolRows = 27,
  poolColumns = 129;
assert.equal(first.find((r) => r.op === 4 && r.id === 92).material, 5);
assert.equal(poolMesh.vertices.length, poolRows * poolColumns * 6);
const poolPoint = (i, j) =>
  new Vector3(...poolMesh.vertices.subarray((i * poolRows + j) * 6, (i * poolRows + j) * 6 + 3));
const deck = first
  .filter((r) => r.op === 5 && r.parent === 77 && r.geometry === 1 && r.material === 16)
  .map((r) => r.matrices.subarray(0, 16))
  .find((m) => m[0] > 300);
const {translation: deckAt, rotation: deckTurn} = first.find((r) => r.op === 6 && r.id === 77);
const toDeck = new Matrix4()
  .compose(new Vector3(...deckAt), new Quaternion(...deckTurn), new Vector3(1, 1, 1))
  .invert();
for (let i = 0; i < poolColumns; i++) {
  assert.ok(poolPoint(i, 0).y < -0.03, 'Upstream edge of the pool above the river');
  for (let j = 0; j < poolRows; j++) {
    const p = poolPoint(i, j);
    assert.ok(j === 0 || p.y >= poolPoint(i, j - 1).y, 'Pool falls toward the dam');
    if (Math.abs(p.y - poolLevel) < 1e-4) continue;
    // Only the taper leaves the pool level, all of it beneath I-235.
    const q = p.applyMatrix4(toDeck);
    assert.ok(Math.abs(q.x) < deck[0] / 2 && Math.abs(q.z) < deck[10] / 2, 'Exposed end of the pool');
  }
}
for (let k = 0; k < poolMesh.indices.length; k += 3) {
  const [a, b, c] = Array.from(poolMesh.indices.subarray(k, k + 3), (v) =>
    poolPoint(Math.floor(v / poolRows), v % poolRows),
  );
  assert.ok(b.sub(a).cross(c.sub(a)).y > 1e-3, 'Folded or inverted pool triangle');
}
for (let x = 60; x < 181; x += 0.5) {
  const z = damSpans.reduce((z, [a, w, k]) => z - Math.min(w, Math.max(0, x - a)) * k, -443);
  // At 36.17 s the pool is still visible. Dropping the reflection plane
  // before the last six metres flashes dark green across the foreground.
  assert.equal(mirrorLevel({x, z: z - 6}), poolLevel, 'Early pool reflection change');
  assert.equal(mirrorLevel({x, z: z - 2}), 0, 'Late downstream reflection change');
  assert.ok(Math.abs(mirrorLevel({x, z: z - 4}) - poolLevel / 2) < 1e-9);
  assert.ok(Math.abs(z - (x < 82 ? -443 : damAt(x))) < 1e-9, 'Dam line in the shader');
}
// Every route has to stay above the raised water, as it does over the river.
const shores = [0, poolColumns - 1].map((i) => Array.from({length: poolRows}, (_, j) => poolPoint(i, j)));
let poolSamples = 0;
function checkPool([x, y, z]) {
  if (z < -748 || z > damAt(Math.max(82, x))) return;
  const [west, east] = shores.map((line) => {
    const j = Math.max(1, line.findIndex((p) => p.z >= z));
    const [a, b] = [line[j - 1], line[j]];
    return a.x + ((b.x - a.x) * (z - a.z)) / (b.z - a.z);
  });
  if (x < west || x > east) return;
  poolSamples++;
  assert.ok(y > poolLevel + 1.5, 'Camera too close to the pool: ' + [x, y, z]);
}
const arena = first.filter((r) => r.op === 5 && r.parent === 34);
assert.deepEqual(
  arena.map((r) => [r.material, r.matrices.length / 16]),
  [
    [15, 30],
    [17, 30],
  ],
);
// Check the Statehouse against the published heights of the five
// finials, using actual transformed vertices rather than keyframe data.
const capitolMeshes = first.filter((r) => r.op === 4 && r.parent === 31);
const transforms = new Map(first.filter((r) => r.op === 6).map((r) => [r.id, r]));
// Each crossing should disturb the water only at its submerged supports.
for (const id of [32, 70, 71, 72, 73, 74, 75, 76, 77]) {
  const {translation, rotation, scale} = transforms.get(id);
  const parent = new Matrix4().compose(
    new Vector3(...translation), new Quaternion(...rotation), new Vector3(...scale),
  );
  const piers = boxes(id, 16).map(m => pierFootprint(new Matrix4().fromArray(m).premultiply(parent))).filter(Boolean);
  assert.equal(piers.length, id === 32 ? 2 : 5, 'Pier count at crossing ' + id);
  for (const pier of piers) {
    assert.ok(Math.abs(pier.width - (id === 32 ? 6 : 3.4)) < 0.01);
    assert.ok(pier.length > 3);
    assert.ok(Math.abs(pier.yaw - 2 * Math.atan2(rotation[1], rotation[3])) < 1e-5);
  }
}
// Test the emitted lamps against the actual rotated bridge parts, including
// the pedestrian bridge. Expand each lamp by half a metre for clearance.
const poles = boxes(0, 19).filter((m) => Math.abs(m[13] - 4.94) < 0.01 && Math.abs(m[5] - 4.6) < 0.01);
const bankHeads = boxes(0, 15).filter((m) => Math.abs(m[13] - 7.28) < 0.01 && Math.abs(m[5] - 0.34) < 0.01);
assert.equal(poles.length, 43);
assert.equal(bankHeads.length, poles.length);
assert.equal(new Set(poles.map((m) => [m[12], m[14]].join())).size, poles.length);
for (const [i, pole] of poles.entries()) {
  assert.equal(pole[12], bankHeads[i][12]);
  assert.equal(pole[14], bankHeads[i][14]);
}
function unitBox(matrix) {
  return new OBB(new Vector3(), new Vector3(0.5, 0.5, 0.5)).applyMatrix4(matrix);
}
const bankLamps = [...poles, ...bankHeads].map((m) => {
  const box = unitBox(new Matrix4().fromArray(m));
  box.halfSize.addScalar(0.5);
  return box;
});
for (const id of [32, 70, 71, 72, 73, 74, 75, 76, 77]) {
  const {translation, rotation, scale} = transforms.get(id);
  const parent = new Matrix4().compose(
    new Vector3(...translation), new Quaternion(...rotation), new Vector3(...scale),
  );
  const parts = first.filter((r) => r.op === 5 && r.parent === id && r.geometry === 1);
  assert.ok(parts.length > 0);
  for (const {matrices} of parts) {
    for (let i = 0; i < matrices.length; i += 16) {
      const part = unitBox(new Matrix4().fromArray(matrices, i).premultiply(parent));
      for (const lamp of bankLamps) {
        assert.ok(!part.intersectsOBB(lamp), `Lamp at ${lamp.center.toArray()} clips bridge ${id}`);
      }
    }
  }
}

// Promenade walls, copings and top rails must be continuous closed mitered
// solids on both banks, with every rail edge and oriented post fully
// supported on the coping and wall and seated under the top rail.
function checkPromenadeRibbon(geoId, nodeId, material, yMin, yMax) {
  const mesh = first.find((r) => r.op === 4 && r.id === nodeId);
  assert.ok(mesh && mesh.parent === 0 && mesh.geometry === geoId && mesh.material === material);
  const geom = first.find((r) => r.op === 2 && r.id === geoId);
  assert.ok(geom && geom.vertices.length > 0 && geom.indices.length > 0);
  const v = geom.vertices,
    ix = geom.indices;
  for (let i = 0; i < v.length; i++) assert.ok(Number.isFinite(v[i]), `Non-finite vertex in ${geoId}`);
  const edges = new Map();
  const topTris = [];
  let loY = Infinity,
    hiY = -Infinity;
  const keyOf = (vi) =>
    [Math.round(v[vi * 6] * 1e4), Math.round(v[vi * 6 + 1] * 1e4), Math.round(v[vi * 6 + 2] * 1e4)].join(',');
  for (let t = 0; t < ix.length; t += 3) {
    const a = ix[t],
      b = ix[t + 1],
      c = ix[t + 2];
    const pa = v.subarray(a * 6, a * 6 + 3),
      pb = v.subarray(b * 6, b * 6 + 3),
      pc = v.subarray(c * 6, c * 6 + 3);
    for (const p of [pa, pb, pc]) {
      loY = Math.min(loY, p[1]);
      hiY = Math.max(hiY, p[1]);
    }
    const e1 = [pb[0] - pa[0], pb[1] - pa[1], pb[2] - pa[2]];
    const e2 = [pc[0] - pa[0], pc[1] - pa[1], pc[2] - pa[2]];
    const cr = [
      e1[1] * e2[2] - e1[2] * e2[1],
      e1[2] * e2[0] - e1[0] * e2[2],
      e1[0] * e2[1] - e1[1] * e2[0],
    ];
    const area2 = Math.hypot(...cr);
    assert.ok(area2 > 1e-5, `Degenerate triangle in promenade mesh ${geoId}`);
    const fn = cr.map((n) => n / area2);
    for (const vi of [a, b, c]) {
      const vn = v.subarray(vi * 6 + 3, vi * 6 + 6);
      assert.ok(Math.abs(Math.hypot(...vn) - 1) < 1e-4, `Non-unit normal in ${geoId}`);
      assert.ok(fn[0] * vn[0] + fn[1] * vn[1] + fn[2] * vn[2] > 0.999, `Inverted winding in ${geoId}`);
    }
    if (fn[1] > 0.999) {
      topTris.push([
        [pa[0], pa[2]],
        [pb[0], pb[2]],
        [pc[0], pc[2]],
      ]);
    }
    const ks = [keyOf(a), keyOf(b), keyOf(c)];
    for (let e = 0; e < 3; e++) {
      const k = ks[e] + '->' + ks[(e + 1) % 3];
      edges.set(k, (edges.get(k) ?? 0) + 1);
    }
  }
  assert.ok(Math.abs(loY - yMin) < 1e-3 && Math.abs(hiY - yMax) < 1e-3, `Promenade Y bounds ${geoId}`);
  for (const [k, n] of edges) {
    assert.equal(n, 1, `Duplicate half-edge ${k} in ${geoId}`);
    const [p, q] = k.split('->');
    assert.equal(edges.get(q + '->' + p), 1, `Open seam edge ${k} in ${geoId}`);
  }
  // Top face triangles must form one connected component with no gaps at bends.
  const topEdges = new Map();
  const adj = topTris.map(() => []);
  const k2 = ([x, z]) => `${Math.round(x * 1e4)},${Math.round(z * 1e4)}`;
  for (let i = 0; i < topTris.length; i++) {
    for (let e = 0; e < 3; e++) {
      const a = topTris[i][e],
        b = topTris[i][(e + 1) % 3];
      const p = k2(a),
        q = k2(b);
      const key = p < q ? `${p}|${q}` : `${q}|${p}`;
      if (!topEdges.has(key)) topEdges.set(key, []);
      topEdges.get(key).push({tri: i, seg: [a, b]});
    }
  }
  const boundary = [];
  for (const list of topEdges.values()) {
    assert.ok(list.length <= 2, `Non-manifold top edge in ${geoId}`);
    if (list.length === 2) {
      adj[list[0].tri].push(list[1].tri);
      adj[list[1].tri].push(list[0].tri);
    } else {
      boundary.push(list[0].seg);
    }
  }
  const seen = new Set([0]);
  const stack = [0];
  while (stack.length) {
    for (const next of adj[stack.pop()]) {
      if (!seen.has(next)) {
        seen.add(next);
        stack.push(next);
      }
    }
  }
  assert.equal(seen.size, topTris.length, `Disconnected promenade top surface in ${geoId}`);
  return {topTris, boundary};
}
function sdTopTri(tri, x, z) {
  let inside = true,
    minD = Infinity;
  for (let i = 0; i < 3; i++) {
    const a = tri[i],
      b = tri[(i + 1) % 3];
    const ex = b[0] - a[0],
      ez = b[1] - a[1],
      l = Math.hypot(ex, ez);
    if (ex * (z - a[1]) - ez * (x - a[0]) > 0) inside = false;
    const t = Math.max(0, Math.min(1, ((x - a[0]) * ex + (z - a[1]) * ez) / (l * l)));
    minD = Math.min(minD, Math.hypot(x - (a[0] + t * ex), z - (a[1] + t * ez)));
  }
  return inside ? -minD : minD;
}
function sdSurface({topTris, boundary}, x, z) {
  const inside = topTris.some((t) => sdTopTri(t, x, z) <= 1e-4);
  let minD = Infinity;
  for (const [a, b] of boundary) {
    const ex = b[0] - a[0],
      ez = b[1] - a[1],
      l2 = ex * ex + ez * ez;
    const t = l2 > 0 ? Math.max(0, Math.min(1, ((x - a[0]) * ex + (z - a[1]) * ez) / l2)) : 0;
    minD = Math.min(minD, Math.hypot(x - (a[0] + t * ex), z - (a[1] + t * ez)));
  }
  return inside ? -minD : minD;
}

const promenadeBanks = [
  {
    name: 'west',
    wall: checkPromenadeRibbon(500, 501, 16, -1.7, 2.6),
    coping: checkPromenadeRibbon(502, 503, 15, 2.57, 2.81),
    rail: checkPromenadeRibbon(504, 505, 17, 3.7075, 3.8525),
  },
  {
    name: 'east',
    wall: checkPromenadeRibbon(506, 507, 16, -1.7, 2.6),
    coping: checkPromenadeRibbon(508, 509, 15, 2.57, 2.81),
    rail: checkPromenadeRibbon(510, 511, 17, 3.7075, 3.8525),
  },
];
const returns = [...boxes(0, 16), ...boxes(0, 15)]
  .filter((m) => Math.abs(m[13] - 0.9) < 0.05 && Math.abs(m[5] - 3.2) < 0.01)
  .map((m) => unitBox(new Matrix4().fromArray(m)));
assert.equal(returns.length, 2);
const slabTops = returns.map((box) => box.center.y + box.halfSize.y);
assert.ok(Math.abs(slabTops[0] - slabTops[1]) > 0.02, 'Coplanar return slabs');
const wing = boxes(0, 16).find((m) => Math.abs(m[12] - 81.65) < 0.01 && Math.abs(m[14] + 435.5) < 0.01);
assert.ok(wing, 'Missing spillway wing wall');
const westSupport = [...returns, unitBox(new Matrix4().fromArray(wing))];
for (let j = 1; j < sheetRows; j++) {
  const a = sheetPoint(0, j - 1), b = sheetPoint(0, j);
  for (let k = 0; k <= 10; k++) {
    const t = k / 10;
    const y = a.y + t * (b.y - a.y) + Math.abs(reachOf(a.d + t * (b.d - a.d)));
    if (y <= 0) continue;
    const p = new Vector3(a.x, y, a.z + t * (b.z - a.z));
    assert.ok(westSupport.some((box) => box.containsPoint(p)), 'Open spillway edge at ' + p.toArray());
  }
}
const inWall = (p) => p.y >= -1.7 && p.y <= 2.6 && promenadeBanks.some(({wall}) => sdSurface(wall, p.x, p.z) <= 0);
// Check between the vertices as well, where a chord can cut a bend.
const along = (a, b) => [0, 0.25, 0.5, 0.75, 1].map((f) => a.clone().lerp(b, f));
for (let j = 1; j < poolRows; j++)
  for (const i of [0, poolColumns - 1])
    for (const p of along(poolPoint(i, j - 1), poolPoint(i, j)))
      assert.ok(inWall(p), 'Pool outside the bank at ' + p.toArray());
let joined = 0;
for (let i = 1; i < poolColumns; i++)
  for (const p of along(poolPoint(i - 1, poolRows - 1), poolPoint(i, poolRows - 1))) {
    if (inWall(p) || returns.some((box) => box.containsPoint(p))) continue;
    assert.ok(sheetHeight(p.x, p.z) > p.y + 0.01, 'Pool edge above the spillway at ' + p.toArray());
    joined++;
  }
assert.ok(joined > 400);
for (const bank of promenadeBanks) {
  for (const tri of bank.rail.topTris) {
    const mid = [(tri[0][0] + tri[1][0] + tri[2][0]) / 3, (tri[0][1] + tri[1][1] + tri[2][1]) / 3];
    for (const [x, z] of [...tri, mid]) {
      assert.ok(sdSurface(bank.coping, x, z) <= 1e-3, `${bank.name} rail off coping at ${x},${z}`);
      assert.ok(sdSurface(bank.wall, x, z) <= 1e-3, `${bank.name} rail off wall at ${x},${z}`);
    }
  }
}
const railPosts = boxes(0, 17).filter((m) => Math.abs(m[13] - 3.21) < 0.01 && Math.abs(m[5] - 1.1) < 0.01);
assert.ok(railPosts.length > 600);
let westInletPosts = 0;
for (const m of railPosts) {
  const cx = m[12],
    cy = m[13],
    cz = m[14];
  assert.ok(cy - m[5] / 2 < 2.81 && cy - m[5] / 2 > 2.57, 'Post base not embedded in coping');
  assert.ok(cy + m[5] / 2 > 3.7075 && cy + m[5] / 2 < 3.8525, 'Post top not embedded in rail');
  const hx = [m[0] * 0.5, m[2] * 0.5],
    hz = [m[8] * 0.5, m[10] * 0.5];
  const corners = [
    [cx - hx[0] - hz[0], cz - hx[1] - hz[1]],
    [cx + hx[0] - hz[0], cz + hx[1] - hz[1]],
    [cx + hx[0] + hz[0], cz + hx[1] + hz[1]],
    [cx - hx[0] + hz[0], cz - hx[1] + hz[1]],
  ];
  const supported = promenadeBanks.some((bank) =>
    corners.every(
      ([x, z]) =>
        sdSurface(bank.coping, x, z) <= 1e-3 &&
        sdSurface(bank.wall, x, z) <= 1e-3 &&
        sdSurface(bank.rail, x, z) <= 1e-3,
    ),
  );
  assert.ok(supported, `Unsupported or misaligned rail post at ${cx.toFixed(2)},${cz.toFixed(2)}`);
  if (cx < 90 && cz >= -452 && cz <= -398) westInletPosts++;
}
assert.ok(westInletPosts >= 18, `Expected dense post support around west inlet, got ${westInletPosts}`);
// Every bank must have posts supporting both terminal ends (no long cantilever)
// and continuous post spacing along its railing.
for (const [bankIdx, bank] of promenadeBanks.entries()) {
  const bankPosts = railPosts.filter((m) => sdSurface(bank.rail, m[12], m[14]) <= 1e-3);
  assert.ok(bankPosts.length > 300, `Missing posts on ${bank.name} bank`);
  assert.ok(bankPosts.some((m) => m[14] < -748.5), `Missing north terminal post on ${bank.name} bank`);
  assert.ok(bankPosts.some((m) => m[14] > 548.5), `Missing south terminal post on ${bank.name} bank`);
  for (let i = 1; i < bankPosts.length; i++) {
    const gap = Math.hypot(bankPosts[i][12] - bankPosts[i - 1][12], bankPosts[i][14] - bankPosts[i - 1][14]);
    assert.ok(gap < 4.6, `Oversized post span (${gap.toFixed(2)} m) on ${bank.name} bank`);
  }
  if (bankIdx === 0) {
    // Dry concrete return (54,-445)->(64,-443.5) remains seated in the west wall.
    const ret = boxes(0, 16).find((m) => Math.abs(m[12] - 59) < 0.1 && Math.abs(m[13] - 0.9) < 0.05);
    assert.ok(ret, 'Missing dry concrete return');
    const hx = [ret[0] * 0.5, ret[2] * 0.5],
      hz = [ret[8] * 0.5, ret[10] * 0.5];
    for (const s of [-1, 1]) {
      const wx = ret[12] - hx[0] + s * hz[0],
        wz = ret[14] - hx[1] + s * hz[1];
      assert.ok(sdSurface(bank.wall, wx, wz) < -0.5, `Dry return west corner detached from west wall at ${wx},${wz}`);
    }
  }
}
for (const pole of poles) {
  const x = pole[12],
    z = pole[14];
  const onBank = promenadeBanks.some(
    (bank) => sdSurface(bank.coping, x, z) < -2.0 && sdSurface(bank.wall, x, z) < -2.0,
  );
  assert.ok(onBank, `Embankment lamp off promenade at ${x},${z}`);
}

// The ground must stay below the coping. Terrain is flat between its grid
// lines and diagonals, so its highest point under a coping triangle is at a
// corner, where an edge crosses one of those lines or at a grid vertex.
function highestGround(tri, survey) {
  const cell = ([x, z]) => [(x + 3070) / 8, (z + 2046) / 8];
  const points = [...tri];
  for (let e = 0; e < 3; e++) {
    const a = tri[e],
      b = tri[(e + 1) % 3];
    const [au, av] = cell(a),
      [bu, bv] = cell(b);
    for (const [p, q] of [[au, bu], [av, bv], [au + av, bu + bv]])
      for (let line = Math.ceil(Math.min(p, q)); line <= Math.max(p, q); line++) {
        if (p === q) continue;
        const f = (line - p) / (q - p);
        points.push([a[0] + (b[0] - a[0]) * f, a[1] + (b[1] - a[1]) * f]);
      }
  }
  const range = (k) => [Math.min(...tri.map((p) => p[k])), Math.max(...tri.map((p) => p[k]))];
  const [x0, x1] = range(0),
    [z0, z1] = range(1);
  for (let x = Math.ceil((x0 + 3070) / 8) * 8 - 3070; x <= x1; x += 8)
    for (let z = Math.ceil((z0 + 2046) / 8) * 8 - 2046; z <= z1; z += 8)
      if (sdTopTri(tri, x, z) <= 0) points.push([x, z]);
  return Math.max(...points.map(([x, z]) => grade(x, z, survey)));
}
for (const {name, coping, rail} of promenadeBanks) {
  const peak = (survey) => Math.max(...coping.topTris.map((tri) => highestGround(tri, survey)));
  assert.ok(peak(rawMap) > 4, `The raw survey no longer covers the ${name} coping`);
  const top = peak(map);
  assert.ok(top < 2.71, `Ground at ${top.toFixed(2)} m clips the ${name} coping`);
  // Cross-check with samples along every segment, as seen from above.
  for (const tri of coping.topTris)
    for (let i = 0; i <= 40; i++)
      for (let j = 0; i + j <= 40; j++) {
        const at = [0, 1].map((k) => (tri[0][k] * i + tri[1][k] * j + tri[2][k] * (40 - i - j)) / 40);
        assert.ok(grade(...at) < 2.71, `Buried ${name} coping at ${at}`);
      }
  // In two places the survey already dips to the river behind the west wall.
  // Lowering the bank may widen those dips by a metre, but not open new ones.
  // The rail runs near the river, 4.3 m from the landward edge.
  let landward = 0,
    flooded = 0;
  for (const [a, b] of coping.boundary) {
    const length = Math.hypot(b[0] - a[0], b[1] - a[1]),
      parts = Math.ceil(length / 0.1);
    for (let i = 0; i < parts; i++) {
      const [x, z] = [0, 1].map((k) => a[k] + ((b[k] - a[k]) * (i + 0.5)) / parts);
      if (sdSurface(rail, x, z) < 3) continue;
      landward += length / parts;
      if (grade(x, z) > 0 || grade(x, z, rawMap) <= 0) continue;
      flooded += length / parts;
      assert.ok(grade(x, z) > -0.2, `Flooded bank at ${x},${z}`);
    }
  }
  assert.ok(landward > 1300, `Checked only ${landward} m of the ${name} bank`);
  assert.ok(flooded < 1.5, `River now reaches ${flooded.toFixed(1)} m of the ${name} bank`);
}
// Grading changes only heights of vertices beside the promenade. It never
// raises the survey or adds a steeper slope.
assert.equal(map.length, rawMap.length);
const ungraded = Buffer.from(map);
const steepest = [0, 0];
let lowered = 0;
for (let k = 0; k < 768 * 512; k++) {
  const at = 10 + 6 * k;
  const drop = rawMap.readInt16LE(at) - map.readInt16LE(at);
  if (!drop) continue;
  lowered++;
  rawMap.copy(ungraded, at, at, at + 2);
  const x = map.readInt16LE(at - 2) / 10,
    z = map.readInt16LE(at + 2) / 10;
  assert.ok(drop > 0 && drop <= 40, `Terrain moved by ${-drop / 10} m at ${x},${z}`);
  assert.ok(
    promenadeBanks.some(({coping}) => sdSurface(coping, x, z) < 8 * Math.SQRT2),
    `Terrain lowered away from the promenade at ${x},${z}`,
  );
  for (const n of [1, -1, 768, -768])
    for (const [i, survey] of [rawMap, map].entries())
      steepest[i] = Math.max(steepest[i], Math.abs(survey.readInt16LE(at) - survey.readInt16LE(at + 6 * n)));
}
assert.ok(ungraded.equals(rawMap), 'Grading changed more than the terrain heights');
assert.ok(lowered > 0 && lowered < 200, `Lowered ${lowered} vertices`);
assert.ok(steepest[1] <= steepest[0], 'Grading left a steeper bank');
// Bridge parts that rest in the surveyed bank must stay seated.
for (const id of [32, 70, 71, 72, 73, 74, 75, 76, 77]) {
  const {translation, rotation, scale} = transforms.get(id);
  const parent = new Matrix4().compose(
    new Vector3(...translation), new Quaternion(...rotation), new Vector3(...scale),
  );
  for (const {matrices} of first.filter((r) => r.op === 5 && r.parent === id && r.geometry === 1))
    for (let i = 0; i < matrices.length; i += 16) {
      const pose = new Matrix4().fromArray(matrices, i).premultiply(parent);
      for (const u of [-0.5, 0.5])
        for (const v of [-0.5, 0.5]) {
          const {x, y, z} = new Vector3(u, -0.5, v).applyMatrix4(pose);
          if (grade(x, z, rawMap) < y) continue;
          assert.ok(grade(x, z) > y - 0.05, `Bridge ${id} undercut at ${x},${z}`);
        }
    }
}

const finials = capitolMeshes.filter((r) => r.geometry === 47);
const shellMeshes = capitolMeshes.filter((r) => r.geometry === 45);
const frames = first.filter((r) => r.op === 5 && r.parent === 31 && r.geometry === 48);
assert.equal(frames.length, 5);
const windows = frames.flatMap(({id, matrices}) => {
  const glass = first.find((r) => r.op === 5 && r.id === id + 1 && r.parent === 31 && r.geometry === 49);
  assert.deepEqual(glass.matrices, matrices);
  return Array.from({length: matrices.length / 16}, (_, i) => matrices.slice(i * 16, i * 16 + 16));
});
assert.equal(finials.length, 5);
assert.equal(shellMeshes.length, 5);
assert.equal(windows.length, 12 + 4 * 8);
const finialShape = first.find((r) => r.op === 2 && r.id === 47);
let tip = 0;
for (let i = 1; i < finialShape.vertices.length; i += 6) tip = Math.max(tip, finialShape.vertices[i]);
const locations = new Set();
for (const shell of shellMeshes) {
  const {
    translation: [x, , z],
    scale,
  } = transforms.get(shell.id);
  const main = x === 0 && z === 0;
  locations.add(Math.sign(x) + ',' + Math.sign(z));
  const finish = finials.find(({id}) => {
    const {
      translation: [cx, , cz],
    } = transforms.get(id);
    return x === cx && z === cz;
  });
  const pose = transforms.get(finish.id);
  const height = pose.translation[1] + tip * pose.scale[1];
  assert.ok(Math.abs(height - 0.3048 * (main ? 275 : 152)) < 0.03, 'Capitol finial height');
  const panes = windows.filter((matrix) => {
    const px = matrix[12], pz = matrix[14];
    return Math.abs(Math.hypot(px - x, pz - z) - 11.98 * scale[0]) < 0.025;
  });
  assert.equal(panes.length, main ? 12 : 8);
}
assert.equal(locations.size, 5);

// The elevation mesh uses an 8 m grid, split along the NE/SW diagonal.
// Sample in the same world coordinates and triangle as the renderer.
function gradeAtEastSteps(east, south) {
  const {
    translation: [x, y, z],
    rotation: [, q, , w],
  } = transforms.get(31);
  const c = 1 - 2 * q * q,
    s = 2 * q * w;
  return grade(x + east * c + south * s, z - east * s + south * c) - y;
}
function grade(x, z, survey = map) {
  const gx = (x + 3070) / 8,
    gz = (z + 2046) / 8;
  const i = Math.floor(gx),
    j = Math.floor(gz),
    u = gx - i,
    v = gz - j;
  const height = (dx, dz) => survey.readInt16LE(10 + 6 * ((j + dz) * 768 + i + dx)) / 10;
  return u + v <= 1
    ? height(0, 0) * (1 - u - v) + height(1, 0) * u + height(0, 1) * v
    : height(1, 1) * (u + v - 1) + height(0, 1) * (1 - u) + height(1, 0) * (1 - v);
}
let foundations = 0;
for (const batch of first.filter((r) => r.op === 5 && r.parent === 31 && r.geometry === 1)) {
  const m = batch.matrices;
  for (let i = 0; i < m.length; i += 16) {
    const x = m[i + 12],
      y = m[i + 13],
      width = m[i + 10],
      height = m[i + 5];
    if (x < 47 || width < 17 || height < 0.25) continue;
    for (const z of [-width / 2, 0, width / 2]) {
      assert.ok(y - height / 2 < gradeAtEastSteps(x, z), 'Floating east stair foundation');
    }
    foundations++;
  }
}
assert.equal(foundations, 9);

// Project the parked vehicles back onto the original terrain, independent
// of the packed heights and transforms used in the wasm module.
const campusMatrices = (id) => first.find((r) => r.op === 5 && r.parent === 850 && r.id === id).matrices;
// Compare trunk and leaf transforms, then check the reconstructed grove
// against the ground mesh. A cluster of survey returns must not become a
// pile of trees growing out of the same spot.
const stems = [];
for (let id = 870; id < 878; id += 2) {
  const wood = campusMatrices(id);
  assert.deepEqual(wood, campusMatrices(id + 1));
  assert.ok(wood.length > 0);
  for (let i = 0; i < wood.length; i += 16) {
    const x = wood[i + 12],
      y = wood[i + 13],
      z = wood[i + 14],
      height = wood[i + 5] * 10;
    assert.ok(Math.abs(y - gradeAtEastSteps(x, z)) < 0.002, 'Park tree off grade');
    for (const [u, v, h] of stems)
      assert.ok(Math.hypot(u - x, v - z) > 0.22 * (h + height) + 1.5, 'Duplicate crown');
    stems.push([x, z, height]);
  }
}
assert.equal(stems.length, 174);
const grove = stems.filter(([x, z]) => Math.abs(x) < 20 && z > 80 && z < 125);
// One of the six candidate stems sits under the tallest crown.
assert.equal(grove.length, 5);
assert.ok(grove.every(([x]) => Math.abs(x) > 4));
const parked = [];
for (const id of [851, 852, 853]) {
  const m = campusMatrices(id);
  assert.ok(m.length > 0);
  for (let i = 0; i < m.length; i += 16) {
    const x = m[i + 12],
      y = m[i + 13],
      z = m[i + 14];
    assert.ok(Math.abs(y - gradeAtEastSteps(x, z) - 0.01) < 0.002, 'Chassis height');
    const apron = x < 65;
    assert.ok(apron ? Math.abs(z) > 11 && Math.abs(z) < 28 : x > 76, 'Blocked entrance');
    assert.ok(Math.abs(m[i]) > 0.9 === apron, 'Car facing across a stall');
    if (!apron && x < 81.6) assert.ok(z < -13 || z > 19, 'Blocked access aisle');
    for (const [u, v] of parked) {
      const dx = Math.abs(x - u),
        dz = Math.abs(z - v);
      assert.ok(apron ? dx > 5 || dz > 2.3 : dz > 5 || dx > 2.3, 'Overlapping parking bays');
    }
    parked.push([x, z]);
  }
}
assert.ok(parked.length > 160 && parked.length < 300);
assert.ok(parked.some(([x, z]) => z > 90) && parked.some(([x, z]) => z < -40));
assert.equal(campusMatrices(855).length, parked.length * 16);
assert.equal(campusMatrices(497).length / 16, 318);
const hubs = campusMatrices(854);
assert.equal(hubs.length, parked.length * 4 * 16);
for (let i = 0; i < hubs.length; i += 16) {
  const x = hubs[i + 12],
    y = hubs[i + 13],
    z = hubs[i + 14];
  assert.ok(Math.abs(y - gradeAtEastSteps(x, z) - 0.335) < 0.002, 'Floating or buried tire');
}

// Check the emitted geometry independently of the offline survey filter.
// Bulk tree matrices are world-space, while plantings and traffic use
// the local coordinates of Grand Avenue (node 37).
function positions(records, id) {
  const {matrices: m} = records.find((r) => r.id === id);
  return Array.from({length: m.length / 16}, (_, i) => [m[i * 16 + 12], m[i * 16 + 14]]);
}
function avenue(x, z) {
  const a = 2 * Math.PI * 0.04285;
  const c = Math.cos(a),
    s = Math.sin(a);
  return [(x + 645) * c - (z - 19) * s, (x + 645) * s + (z - 19) * c];
}
const corners = [-107, 0, 107, 211, 317];
// Check the actual curbside footprints, including rotated rack sections.
// Dimensions and positions are local to Grand Avenue, as are the doors.
const grates = boxes(37, 19).filter((m) => Math.abs(m[0] - 1.77) < 0.001);
const lamps = boxes(37, 17).filter((m) => Math.abs(m[5] - 7.56) < 0.001);
assert.equal(grates.length, 32);
assert.equal(lamps.length, 24);
assert.equal(boxes(930, 11).length, 8 * 10);
assert.equal(boxes(930, 14).length, 24 * 12);
assert.equal(boxes(930, 20).length, 4);
assert.equal(boxes(930, 12).length, 4);
assert.equal(positions(first, 934).length, 8);
const hydrants = positions(first, 935);
assert.equal(hydrants.length, 8);
const curbCars = positions(first, 703).filter(([, z]) => z > 6);
assert.equal(curbCars.length, 9);
for (const [x, z] of hydrants) {
  if (z > 0)
    assert.ok(
      curbCars.every(([u]) => Math.abs(x - u) > 5),
      'Parked car beside hydrant',
    );
}
for (const batch of first.filter((r) => r.op === 5 && r.parent === 930 && r.material !== 21)) {
  const m = batch.matrices;
  for (let i = 0; i < m.length; i += 16) {
    const x = m[i + 12],
      z = m[i + 14];
    const radius = (axis) =>
      batch.geometry === 1
        ? (Math.abs(m[i + axis]) + Math.abs(m[i + axis + 4]) + Math.abs(m[i + axis + 8])) / 2
        : batch.id === 934
          ? 0.344
          : 0.184;
    assert.ok(
      Math.abs(z) - radius(2) > 8.16 && Math.abs(z) + radius(2) < 9.05,
      'Outside furniture strip',
    );
    assert.ok(
      corners.every((c) => Math.abs(x - c) - radius(0) > 12),
      'Blocked corner',
    );
    for (const obstacle of [...grates, ...lamps, ...doors]) {
      if (Math.sign(z) !== Math.sign(obstacle[14])) continue;
      assert.ok(
        Math.abs(x - obstacle[12]) > radius(0) + obstacle[0] / 2 + 0.15,
        'Blocked door, lamp or grate',
      );
    }
  }
}

// Match the emitted trees against raw lidar returns. Every omitted
// non-campus peak must lie in the crown of an equally tall or taller tree.
const raw = readFileSync(new URL('canopy.txt', import.meta.url));
const digit = (i) => (raw[i] === 120 ? 52 : raw[i] - 40);
const peaks = new Map();
for (let i = 0; i < raw.length; i += 6) {
  const x = (80 * digit(i) + digit(i + 1)) * 2 - 3071;
  const z = (80 * digit(i + 2) + digit(i + 3)) * 2 - 2047;
  const east = (x - 1354) * 0.96748 - (z + 406) * 0.25294752;
  const south = (x - 1354) * 0.25294752 + (z + 406) * 0.96748;
  if (east >= -268 && east <= 174 && south >= -150 && south <= 153) continue;
  peaks.set(x + ',' + z, {x, z, h: digit(i + 5) / 2});
}
const levels = [0, 0, 0];
const cells = new Map();
const key = (x, z) => Math.floor(x / 20) + ',' + Math.floor(z / 20);
for (const r of cityTrees) {
  const leaves = first.find((record) => record.id === r.id + 1);
  assert.equal(leaves.geometry, r.geometry + 1);
  assert.deepEqual(leaves.matrices, r.matrices);
  const tier = Math.floor((r.geometry - 880) / 8);
  levels[tier] += r.matrices.length / 16;
  const m = r.matrices;
  for (let j = 0; j < m.length; j += 16) {
    const x = m[j + 12],
      y = m[j + 13],
      z = m[j + 14];
    const tree = peaks.get(x + ',' + z);
    assert.ok(tree && !tree.used, 'Missing or repeated survey peak');
    tree.used = true;
    assert.ok(Math.abs(m[j + 5] * 10 - tree.h) < 0.001);
    assert.ok(Math.abs(y - grade(x, z)) < 0.001, 'Tree base off terrain');
    const k = key(x, z);
    if (!cells.has(k)) cells.set(k, []);
    cells.get(k).push(tree);
  }
  for (const item of positions(first, r.id)) {
    const [x, z] = avenue(...item);
    assert.ok(x < -152 || x > 352 || Math.abs(z) > 8, 'Tree in Grand Avenue');
    assert.ok(Math.abs(z) > 18 || corners.every((u) => Math.abs(x - u) > 8), 'Tree in cross street');
  }
}
assert.ok(levels.every((n) => n > 0) && levels.reduce((a, b) => a + b) === count);
for (const point of peaks.values()) {
  const {x, z, h} = point;
  let covered = false;
  for (let dx = -20; dx <= 20; dx += 20)
    for (let dz = -20; dz <= 20; dz += 20) {
      for (const neighbor of cells.get(key(x + dx, z + dz)) ?? []) {
        if (point === neighbor || neighbor.h < h) continue;
        if (Math.hypot(x - neighbor.x, z - neighbor.z) < 1.52 + 0.226 * (h + neighbor.h)) covered = true;
      }
    }
  assert.equal(covered, !point.used, 'Incorrect crown spacing at ' + x + ',' + z);
}
const shrubs = first.find((r) => r.id === 96).matrices;
for (let j = 0; j < shrubs.length; j += 16) {
  const x = shrubs[j + 12],
    z = shrubs[j + 14];
  assert.ok(
    Math.abs(grade(x, z) - shrubs[j + 13] - (shrubs[j + 5] * 0.37) / 0.126) < 0.002,
    'Riverbank grade',
  );
  if (x < 120 && z >= -445 && z <= -420) assert.ok(grade(x,z) > 0, `submerged shrub at ${x},${z}`);
  assert.ok(Math.abs(z + 493 + (x < 120 ? -8.6 : 8.6)) >= 7.49, 'Blocked bridge approach');
}
const planted = [];
for (const id of [910, 912, 914, 916]) {
  const wood = first.find((r) => r.id === id),
    leaves = first.find((r) => r.id === id + 1);
  assert.deepEqual(wood.matrices, leaves.matrices);
  planted.push(...positions(first, id));
  // Inspect transformed crown corners against the storefronts and car roofs.
  const v = first.find((r) => r.op === 2 && r.id === leaves.geometry).vertices;
  const m = wood.matrices;
  for (let i = 0; i < m.length; i += 16)
    for (let j = 0; j < v.length; j += 6) {
      const y = m[i + 13] + m[i + 5] * v[j + 1];
      const z = Math.abs(m[i + 14] + m[i + 2] * v[j] + m[i + 10] * v[j + 2]);
      assert.ok(z < 11.82 && (z > 7.65 || y > 2.1), 'Street tree clearance');
    }
}
assert.equal(planted.length, 32);
assert.deepEqual(planted.sort(), positions(first, 918).sort());
for (const [x, z] of planted) {
  assert.ok(Math.abs(z) > 8.7 && Math.abs(z) < 11, 'Trunk must be inside the sidewalk');
  assert.ok(
    corners.every((u) => Math.abs(x - u) > 14),
    'Trunk in intersection',
  );
  assert.ok(Math.abs(x - 55) > 5, 'Trunk too close to skywalk');
}
assert.equal(positions(first, 88).length, 108);
let lastCars;
function checkTraffic(records, eye, t) {
  const cars = [85, 86, 87].flatMap((id) => positions(records, id));
  assert.equal(cars.length, 27);
  assert.equal(positions(records, 703).length, cars.length);
  const lanes = [[], [], []];
  const [cx, cz] = avenue(eye[0], eye[2]);
  for (const [id, [x, z]] of cars.entries()) {
    const lane = [-3.57, 3.41, 6.45].findIndex((v) => Math.abs(z - v) < 0.15);
    assert.ok(lane >= 0, 'Vehicle outside its lane');
    lanes[lane].push(x);
    if (lastCars) {
      const dx = (lastCars[id][0] - x + 450) % 450;
      assert.ok(Math.abs(dx - [10.6, 13, 0][lane] / 48) < 0.002, 'Unexpected westbound speed at ' + t);
    }
    if (eye[1] < 15 && Math.abs(x - cx) < 2.7)
      assert.ok(Math.abs(z - cz) > 1.5, 'Camera clearance at ' + t);
  }
  for (const lane of lanes) {
    assert.equal(lane.length, 9);
    lane.sort((a, b) => a - b);
    for (let i = 1; i < lane.length; i++) assert.ok(lane[i] - lane[i - 1] > 5, 'Overlapping vehicles');
  }
  lastCars = cars;
}

// Check the scored cut at export cadence, including the seam. In bridge
// coordinates the route should thread the span just west of the centre pier.
// Inspect the emitted poses rather than duplicating Kern's gait math.
const countPeople = (id) => positions(first, id).length;
assert.equal(countPeople(960), 36);
assert.equal(countPeople(968), 11);
assert.equal(countPeople(970), 12);
// Sample the skin surface at matching heights across the nose and
// orbit. Both should be part of the face, with finite unit normals.
const heads = first.find((r) => r.op === 5 && r.id === 961);
assert.equal(heads.matrices.length / 16, 36);
const skinMesh = first.find((r) => r.op === 2 && r.id === heads.geometry);
const facePoints = [];
for (let j = 0; j < skinMesh.vertices.length; j += 6) {
  const [x, y, z, nx, ny, nz] = skinMesh.vertices.subarray(j, j + 6);
  assert.ok(Math.abs(Math.hypot(nx, ny, nz) - 1) < 0.001);
  if (x > 0) facePoints.push([x, y, Math.abs(z)]);
}
function frontDepth(y, z) {
  const slice = facePoints.filter((p) => Math.abs(p[1] - y) < 0.002 && Math.abs(p[2] - z) < 0.005);
  assert.ok(slice.length > 0);
  return Math.max(...slice.map((p) => p[0]));
}
assert.ok(frontDepth(0.148, 0) - frontDepth(0.148, 0.02) > 0.016);
assert.ok(frontDepth(0.195, 0.03) - frontDepth(0.179, 0.03) > 0.006);
const stepsTaken = new Uint16Array(32);
let previousFeet;
function checkWalkers(records, t) {
  const bodies = positions(records, 960);
  const shoes = records.find((r) => r.id === 964).matrices;
  assert.equal(shoes.length, 72 * 16);
  for (const [i, [x, z]] of bodies.entries()) {
    const walking = i < 32;
    if (walking) {
      assert.ok(Math.abs(z) > 9.58 && Math.abs(z) < 10.6, 'Walker outside sidewalk path ' + i + ' ' + z);
      assert.ok(
        corners.every((c) => Math.abs(x - c) > 11.8),
        'Walker in intersection',
      );
      assert.ok(
        planted.every(([u, v]) => Math.hypot(x - u, z - v) > 0.46),
        'Walker at tree trunk ' + i + ' ' + x + ' ' + z,
      );
      for (let j = 0; j < i; j++)
        assert.ok(Math.hypot(x - bodies[j][0], z - bodies[j][1]) > 0.67, 'Overlapping walkers');
    } else {
      assert.ok(
        boxesOnBenches.some((m) => Math.abs(m[12] - x) < 0.01 && Math.abs(m[14] - z) < 0.06),
        'Missing seat',
      );
    }
    let grounded = false;
    for (const k of [32 * i, 32 * i + 16]) {
      const y = shoes[k + 13];
      assert.ok(y >= 0.3199 && y < 0.46);
      if (Math.abs(y - 0.32) > 0.00001) continue;
      grounded = true;
      if (previousFeet && walking) {
        if (previousFeet[k + 13] > 0.322) stepsTaken[i]++;
        if (Math.abs(previousFeet[k + 13] - 0.32) < 0.00001)
          assert.ok(Math.abs(shoes[k + 12] - previousFeet[k + 12]) < 0.0003, 'Sliding foot at ' + t);
      }
    }
    assert.ok(grounded, 'Both feet airborne');
  }
  previousFeet = shoes.slice();
}
const boxesOnBenches = boxes(930, 11);

let previous = camera(first);
const passages = new Set();
const spans = [
  [173, -203.5, 145, 0.041, 22],
  [194, -99, 145, 0.038, 21],
  [228, 2, 156, 0.043, 24],
];
for (let n = 1; n <= 2880; n++) {
  const t = n / 48;
  const records = step({pointer: [-4, t]});
  const pose = camera(records);
  if (t >= 13.125 && t <= 20.625) checkWalkers(records, t);
  if (t < 60) checkTraffic(records, pose.eye, t);
  const [x, y, z] = pose.eye;
  checkPool(pose.eye);
  const distance = Math.hypot(...pose.eye.map((v, i) => v - previous.eye[i]));
  const cut = t === 30 || t === 50.625 || t === 60;
  assert.ok(cut ? distance > 100 : distance < 2, 'Travel at ' + t + ' was ' + distance);
  assert.ok(y > 2 && y < 270);
  if (t >= 13.125 && t <= 19.5) {
    const lateral = (x + 645) * 0.266 + (z - 19) * 0.964;
    assert.ok(Math.abs(lateral) < 2 && y > 12.8 && y < 16, 'Street clearance at ' + t);
  }
  if (t > 35 && t < 46) {
    for (const [cx, cz, length, turn, width] of spans) {
      const a = turn * 2 * Math.PI;
      const along = (x - cx) * Math.cos(a) - (z - cz) * Math.sin(a);
      const cross = (x - cx) * Math.sin(a) + (z - cz) * Math.cos(a);
      if (Math.abs(cross) > width / 2) continue;
      passages.add(cx);
      assert.ok(y < 4 && along < -3 && along > 3 - length / 6, 'Bridge clearance at ' + t);
    }
  }
  previous = pose;
}
assert.ok(stepsTaken.every((n) => n >= 6));
assert.equal(passages.size, 3);
assert.ok(poolSamples > 200);
assert.deepEqual(previous, camera(first));
for (const continuous of [false, true]) {
  const start = camera(step({pointer: [-3, continuous ? 1 : 2]}));
  let prev = start;
  for (let n = 1; n <= 1360; n++) {
    const next = step({pointer: [n / 10, 0]});
    assert.ok(next.every((r) => [6, 9, 12].includes(r.op)));
    const pose = camera(next);
    checkPool(pose.eye);
    const distance = Math.hypot(...pose.eye.map((x, i) => x - prev.eye[i]));
    assert.ok(
      pose.eye[1] > (continuous ? 30 : 12) && pose.eye[1] < (continuous ? 210 : 270),
      'Height at sample ' + n + ' was ' + pose.eye[1],
    );
    if (continuous || n % 170) {
      assert.ok(distance < (continuous ? 8 : 2.8), 'Jump at sample ' + n + ' was ' + distance);
    } else assert.ok(distance > 10, 'Expected a cut at sample ' + n);
    prev = pose;
  }
  assert.deepEqual(prev, start);
}
s.dispose();
console.log(
  'Freefall, eight classic shots, continuous tour, ' +
    count +
    ' city trees (' +
    levels.join('/') +
    '), ' +
    stems.length +
    ' Capitol trees, ' +
    parked.length +
    ' parked cars, ' +
    lowered +
    ' terrain vertices lowered',
);
await withBrowser(async (browser, modes) => {
  for (const mode of modes.length ? modes : ['auto', 'webgpu', 'webgl2']) {
    const page = await browser.newPage({viewport: {width, height}, reducedMotion: 'reduce'});
    const errors = [];
    page.on('pageerror', (e) => errors.push(e.message));
    page.on('console', (m) => {
      if (m.type() === 'error') errors.push(m.text().slice(0, 200));
    });
    try {
      // Sample the same vector artwork shipped in the build, independently
      // of the Kern corrections for sidewalks, driveways and parking.
      await page.context().setOffline(true);
      const onPavement = await page.evaluate(
        async ({stems, svg}) => {
          const image = new Image();
          image.src = 'data:image/svg+xml;base64,' + svg;
          await image.decode();
          const c = document.createElement('canvas');
          c.width = image.width;
          c.height = image.height;
          const context = c.getContext('2d', {willReadFrequently: true});
          context.drawImage(image, 0, 0);
          return stems.filter(([x, z]) => {
            const [r, g, b, a] = context.getImageData(
              ((x + 384) * c.width) / 576,
              ((z + 124) * c.height) / 288,
              1,
              1,
            ).data;
            return a > 128 && (g <= r || g <= b);
          });
        },
        {stems, svg: readFileSync(new URL('grounds.svg', import.meta.url)).toString('base64')},
      );
      assert.deepEqual(onPavement, [], 'Park tree on pavement');
      await page.goto(new URL('index.html?renderer=' + mode, dir).href);
      await page.waitForFunction(() => document.querySelector('#status').textContent !== 'LOADING');
      const brand = page.locator('#kern');
      assert.equal(
        await brand.locator('div').evaluate((el) => el.firstChild.textContent),
        'Made with Kern',
      );
      assert.equal(await brand.locator('span').textContent(), 'kernlang.org');
      assert.ok(
        await brand.locator('img').evaluate(async (el) => {
          await el.decode();
          return el.naturalWidth > 0;
        }),
      );
      assert.equal(await brand.getAttribute('href'), 'https://kernlang.org/');
      const backend = await page.locator('#status').textContent();
      console.log(mode, backend);
      if (mode === 'auto') assert.match(backend, /^WEB(GPU|GL2)$/);
      else assert.equal(backend, mode.toUpperCase());
      await page.waitForTimeout(400);
      await page.screenshot({path: new URL('flight-' + mode + '.png', dir).pathname});
      // The compositor can present a WebGPU canvas after the DOM has
      // changed. Sample just the image, clear of the player overlay.
      const patch = async () => {
        const png = await page.screenshot({clip: {x: 460, y: 140, width: 340, height: 250}});
        return page.evaluate(async (base64) => {
          const image = new Image();
          image.src = 'data:image/png;base64,' + base64;
          await image.decode();
          const ctx = document.createElement('canvas').getContext('2d');
          ctx.drawImage(image, 0, 0, 12, 8);
          return Array.from(ctx.getImageData(0, 0, 12, 8).data);
        }, png.toString('base64'));
      };
      const opening = await patch();
      const play = page.locator('#play');
      assert.equal(await play.getAttribute('aria-label'), 'Play');
      assert.equal(await page.locator('#seek').getAttribute('max'), '60');
      await page.locator('#launch').click();
      const score = page.locator('#score');
      await page.waitForFunction(() => document.querySelector('#score').currentTime > 0.15);
      assert.ok(
        await score.evaluate((el) => !el.paused && !el.muted && Math.abs(el.duration - 60) < 0.1),
      );
      await page.keyboard.press('m');
      assert.ok(await score.evaluate((el) => el.muted));
      await page.locator('#sound').click();
      assert.ok(await score.evaluate((el) => !el.muted));
      await page.waitForFunction(() => +document.querySelector('#seek').value > 0);
      await page.keyboard.press('Space');
      assert.equal(await play.getAttribute('aria-label'), 'Play');
      await page.locator('#seek').evaluate((el) => {
        el.value = '24';
        el.dispatchEvent(new Event('input'));
      });
      assert.ok(await score.evaluate((el) => el.paused && Math.abs(el.currentTime - 24) < 0.05));
      assert.equal(await page.locator('#chapter').textContent(), '801 Grand');
      let change = 0;
      for (let i = 0; i < 12 && change < 18; i++) {
        await page.waitForTimeout(160);
        const next = await patch();
        change = next.reduce((sum, value, k) => sum + Math.abs(value - opening[k]), 0) / next.length;
      }
      assert.ok(change >= 18, 'Tower frame did not replace the opening');
      await page.screenshot({path: new URL('downtown-' + mode + '.png', dir).pathname});
      await page.locator('#seek').evaluate((el) => {
        el.value = '15.7';
        el.dispatchEvent(new Event('input'));
      });
      assert.equal(await page.locator('#chapter').textContent(), 'Grand Avenue');
      await page.waitForTimeout(300);
      await page.screenshot({path: new URL('street-' + mode + '.png', dir).pathname});
      await page.locator('#seek').evaluate((el) => {
        el.value = '22.45';
        el.dispatchEvent(new Event('input'));
      });
      assert.equal(await page.locator('#chapter').textContent(), '801 Grand');
      await page.waitForTimeout(350);
      await page.screenshot({path: new URL('facade-' + mode + '.png', dir).pathname});
      await page.locator('#seek').evaluate((el) => {
        el.value = '35.8';
        el.dispatchEvent(new Event('input'));
      });
      assert.equal(await page.locator('#chapter').textContent(), 'Des Moines River');
      await page.waitForTimeout(350);
      const pool = await page.screenshot({path: new URL('pool-' + mode + '.png', dir).pathname});
      // The back of the dam used to stand out of the river here as a dark band.
      const darkest = await page.evaluate(async (base64) => {
        const image = new Image();
        image.src = 'data:image/png;base64,' + base64;
        await image.decode();
        const ctx = document.createElement('canvas').getContext('2d');
        ctx.drawImage(image, 560, 400, 200, 50, 0, 0, 1, 10);
        const {data} = ctx.getImageData(0, 0, 1, 10);
        return Math.min(...Array.from({length: 10}, (_, i) => data[i * 4] + data[i * 4 + 1] + data[i * 4 + 2]));
      }, pool.toString('base64'));
      console.log('darkest row across the dam', darkest);
      assert.ok(darkest > 240, 'Dark wall above the dam');
      await page.locator('#seek').evaluate((el) => {
        el.value = '55';
        el.dispatchEvent(new Event('input'));
      });
      assert.match(await page.locator('#chapter').textContent(), /Capitol/);
      await page.waitForTimeout(350);
      await page.screenshot({path: new URL('capitol-' + mode + '.png', dir).pathname});
      await page.locator('#seek').evaluate((el) => {
        el.value = '59';
        el.dispatchEvent(new Event('input'));
      });
      await page.waitForTimeout(350);
      await page.screenshot({path: new URL('grounds-' + mode + '.png', dir).pathname});
      const {cull, lod, trees, view: seen, mirror, render, pierCount} = await page.evaluate(() => window.cityStats());
      assert.equal(pierCount, 42);
      assert.ok(cull && !lod && trees === count);
      for (const pass of [seen, mirror]) {
        assert.equal(pass.fallbacks, 0);
        assert.ok(pass.queries > 1 && pass.count > 0 && pass.count < trees);
        assert.equal(pass.levels.reduce((a, b) => a + b, 0), pass.count);
      }
      assert.ok(render.triangles > 0);
      await page.keyboard.press('ArrowLeft');
      assert.equal(await page.locator('#seek').inputValue(), '54');
      await page.mouse.click(640, 430);
      await page.waitForFunction(() => document.querySelector('#score').currentTime > 54.2);
      assert.ok(
        await score.evaluate(
          (el) => Math.abs(el.currentTime - Number(document.querySelector('#seek').value)) < 0.5,
        ),
      );
      await page.keyboard.press('Space');
      await page.mouse.move(520, 320);
      await page.mouse.down();
      await page.mouse.move(730, 320);
      await page.mouse.up();
      await page.keyboard.press('h');
      assert.ok(await page.locator('body').evaluate((el) => el.classList.contains('clean')));
      assert.ok(await brand.isHidden());
      await page.keyboard.press('h');
      assert.ok(await brand.isVisible());
      await page.setViewportSize({width: 410, height: 840});
      await page.waitForFunction(
        () => document.querySelector('canvas').height > document.querySelector('canvas').width,
      );
      const titleBounds = await page.locator('h1').boundingBox();
      const creditBounds = await brand.boundingBox();
      assert.ok(
        titleBounds.x + titleBounds.width < creditBounds.x && creditBounds.x + creditBounds.width <= 410,
      );
      await page.evaluate(() => document.body.classList.add('idle'));
      await page.waitForTimeout(350);
      assert.equal(await brand.evaluate((el) => getComputedStyle(el).opacity), '1');
      assert.deepEqual(errors, []);
    } finally {
      await page.close();
    }
  }
});
