// Check the culled forest against a scan of every tree, without a browser.
// test.mjs runs this too. Build the scene first.
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {Matrix4, PerspectiveCamera, Plane, Vector3, Vector4, WebGLCoordinateSystem, WebGPUCoordinateSystem} from 'three';
import {openScene} from '../scene-session.mjs';
import {openForest} from './forest.mjs';
import {mirrorLevel} from './waterline.mjs';

const dir = new URL('../../../dist/des-moines/', import.meta.url);
const session = openScene(readFileSync(new URL('scene.wasm', dir)), {assets: [1]});
function step(options) {
  const frame = session.step({width: 1280, height: 720, ...options});
  frame.commit();
  return frame.records;
}
const first = step();
const geometry = new Map(first.filter((r) => r.op === 2).map((r) => [r.id, r]));
const trunks = first.filter((r) => r.op === 5 && r.id >= 1000 && r.id % 2 === 0);
const kinds = new Map();
for (const trunk of trunks) {
  const crown = first.find((r) => r.op === 5 && r.id === trunk.id + 1);
  // One buffer drives both meshes, so their transforms have to agree.
  assert.deepEqual(crown.matrices, trunk.matrices);
  if (!kinds.has(trunk.geometry)) {
    const low = [Infinity, Infinity, Infinity],
      high = [-Infinity, -Infinity, -Infinity];
    for (const id of [trunk.geometry, crown.geometry]) {
      const {vertices, stride = 6} = geometry.get(id);
      for (let i = 0; i < vertices.length; i++) {
        const axis = i % stride;
        if (axis > 2) continue;
        low[axis] = Math.min(low[axis], vertices[i]);
        high[axis] = Math.max(high[axis], vertices[i]);
      }
    }
    kinds.set(trunk.geometry, {bounds: [...low, ...high], batches: []});
  }
  kinds.get(trunk.geometry).batches.push(trunk.matrices);
}
const list = [...kinds.values()];
const forest = openForest(readFileSync(new URL('forest.wasm', dir)), list, 2);

// World centre and half-size of each tree's box, keyed by kind and place.
const trees = [];
const byKey = new Map();
list.forEach(({bounds, batches}, kind) => {
  for (const batch of batches) {
    for (let index = 0; index < batch.length / 16; index++) {
      const m = batch.slice(index * 16, index * 16 + 16);
      const centre = [0, 1, 2].map((row) =>
        [0, 1, 2].reduce((s, a) => s + (m[a * 4 + row] * (bounds[a] + bounds[a + 3])) / 2, m[12 + row]));
      const half = [0, 1, 2].map((row) =>
        [0, 1, 2].reduce((s, a) => s + (Math.abs(m[a * 4 + row]) * (bounds[a + 3] - bounds[a])) / 2, 0));
      m[3] = index;
      const tree = {m, kind, centre, half};
      byKey.set([kind, m[12], m[14]].join(), tree);
      trees.push(tree);
    }
  }
});
assert.ok(trees.length > 20000);
assert.equal(byKey.size, trees.length);
assert.equal(forest.count, trees.length);

// Signed distance by which a box reaches inside its least favorable plane.
function planes(clip, webgpu) {
  const e = clip.elements;
  const row = (i) => [0, 1, 2, 3].map((c) => e[c * 4 + i]);
  const w = row(3);
  const near = webgpu ? row(2) : row(2).map((v, i) => v + w[i]);
  return [
    ...[0, 1].flatMap((i) => [row(i).map((v, j) => w[j] + v), row(i).map((v, j) => w[j] - v)]),
    near,
    row(2).map((v, j) => w[j] - v),
  ].map((p) => p.map((v) => v / Math.hypot(p[0], p[1], p[2])));
}
const reach = (sides, {centre: c, half: h}) =>
  Math.min(...sides.map((p) =>
    p[0] * c[0] + p[1] * c[1] + p[2] * c[2] + p[3] +
      Math.abs(p[0]) * h[0] + Math.abs(p[1]) * h[1] + Math.abs(p[2]) * h[2]));

function check(slot, clip, webgpu) {
  const output = forest.cameras[slot];
  const stats = output.query(clip.elements, webgpu);
  assert.equal(stats.fallback, 0);
  assert.equal(output.counts.reduce((a, b) => a + b, 0), stats.count);
  const chosen = new Set();
  output.poses.forEach((poses, kind) => {
    for (let i = 0; i < output.counts[kind]; i++) {
      const m = poses.subarray(i * 16, i * 16 + 16);
      const tree = byKey.get([kind, m[12], m[14]].join());
      assert.ok(tree && !chosen.has(tree), 'Unknown or repeated tree');
      for (let j = 0; j < 16; j++) assert.equal(m[j], tree.m[j]);
      chosen.add(tree);
    }
  });
  // The module pads its boxes by 5 cm, at most 9 cm along a diagonal.
  const sides = planes(clip, webgpu);
  for (const tree of trees) {
    const r = reach(sides, tree);
    if (r >= 0) assert.ok(chosen.has(tree), 'Missing tree, ' + r + ' m inside');
    if (r < -0.1) assert.ok(!chosen.has(tree), 'Extra tree, ' + r + ' m outside');
  }
  return stats;
}

const camera = new PerspectiveCamera();
function pose(records, webgpu) {
  const r = records.find((r) => r.op === 9);
  camera.coordinateSystem = webgpu ? WebGPUCoordinateSystem : WebGLCoordinateSystem;
  camera.position.fromArray(r.eye);
  camera.lookAt(new Vector3(...r.target));
  const bank = records.find((r) => r.op === 6 && r.id === 36);
  camera.rotateZ(bank?.translation[0] ?? 0);
  Object.assign(camera, {fov: (r.fov * 180) / Math.PI, near: r.near, far: r.far, aspect: 16 / 9});
  camera.updateProjectionMatrix();
  camera.updateMatrixWorld();
}
// The camera Three.js builds for the river, as in ReflectorNode: reflected
// in the water, with the near plane moved onto the surface.
function mirrored(webgpu) {
  const level = mirrorLevel(camera.position);
  const flip = (v) => v.setY(2 * level - v.y);
  const turn = new Matrix4().extractRotation(camera.matrixWorld);
  const twin = camera.clone();
  const ahead = new Vector3(0, 0, -1).applyMatrix4(turn).add(camera.position);
  twin.position.copy(flip(camera.position.clone()));
  twin.up.set(0, 1, 0).applyMatrix4(turn).multiply(new Vector3(1, -1, 1));
  twin.lookAt(flip(ahead));
  twin.updateMatrixWorld();
  const p = twin.projectionMatrix.copy(camera.projectionMatrix);
  const e = p.elements;
  const surface = new Plane(new Vector3(0, 1, 0), -level).applyMatrix4(twin.matrixWorldInverse);
  const c = new Vector4(...surface.normal.toArray(), surface.constant);
  const q = new Vector4(
    (Math.sign(c.x) + e[8]) / e[0], (Math.sign(c.y) + e[9]) / e[5], -1, (1 + e[10]) / e[14]);
  c.multiplyScalar(1 / c.dot(q));
  [e[2], e[6], e[10], e[14]] = [c.x, c.y, webgpu ? c.z : c.z + 1, c.w];
  return p.multiply(twin.matrixWorldInverse);
}

let samples = 0, drawn = 0, tests = 0, most = 0;
for (const mode of [0, 1, 2]) {
  if (mode) step({pointer: [-3, mode]});
  const duration = mode ? 136 : 60;
  for (let t = 0; t < duration; t += mode ? 4.25 : 0.625) {
    const webgpu = samples % 2 === 0;
    let records = step({pointer: [t, 0]});
    // Every fourth view looks to the side, as a drag does.
    if (samples % 4 === 3) records = step({pointer: [-2, samples % 8 === 3 ? 70 : -110], delta: 0});
    pose(records, webgpu);
    const view = check(0, new Matrix4().multiplyMatrices(camera.projectionMatrix, camera.matrixWorldInverse), webgpu);
    const kept = forest.cameras[0].poses.map((p, k) => p.slice(0, forest.cameras[0].counts[k] * 16));
    check(1, mirrored(webgpu), webgpu);
    // The reflection renders inside the main pass. It must not touch its trees.
    kept.forEach((p, k) => assert.deepEqual(forest.cameras[0].poses[k].subarray(0, p.length), p));
    samples++;
    drawn += view.count;
    tests += view.groups + view.objects;
    most = Math.max(most, view.count);
  }
}
// A camera without a frustum draws everything.
const all = forest.cameras[0].query(new Float64Array(16), true);
assert.deepEqual([all.count, all.fallback], [forest.count, 1]);
session.dispose();
console.log(
  'Forest of ' + forest.count + ' trees in ' + list.length + ' kinds, ' + samples + ' cameras, mean ' +
    Math.round(drawn / samples) + ' and at most ' + most + ' in view, mean ' +
    Math.round(tests / samples) + ' box tests',
);
