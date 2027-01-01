// Check the culled forest, and the detail std/lod picks for it, against a
// scan of every tree, without a browser.
// test.mjs runs this too. Build the scene first.
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {Matrix4, OrthographicCamera, PerspectiveCamera, Plane, Vector3, Vector4, WebGLCoordinateSystem, WebGPUCoordinateSystem} from 'three';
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
    // Kern emits four variants at each of three levels, the finest first.
    const shape = (trunk.geometry - 880) / 2;
    const triangles = (geometry.get(trunk.geometry).indices.length + geometry.get(crown.geometry).indices.length) / 3;
    kinds.set(trunk.geometry, {
      bounds: [...low, ...high], batches: [], level: shape >> 2, variant: shape % 4, triangles,
    });
  }
  kinds.get(trunk.geometry).batches.push(trunk.matrices);
}
const list = [...kinds.values()];
assert.equal(list.length, 12);
for (const fine of list) {
  for (const coarse of list) {
    if (fine.variant === coarse.variant && fine.level < coarse.level)
      assert.ok(fine.triangles > 2 * coarse.triangles, 'Levels out of order');
  }
}
const wasm = readFileSync(new URL('forest.wasm', dir));
const forest = openForest(wasm, list, 2);
const adaptive = openForest(wasm, list, 5, true);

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
      // The box that also covers every coarser mesh of the variant.
      const wide = list
        .filter((o) => o.variant === list[kind].variant && o.level >= list[kind].level)
        .reduce((b, o) => b.map((v, a) => (a < 3 ? Math.min : Math.max)(v, o.bounds[a])), bounds);
      const middle = [0, 1, 2].map((row) =>
        [0, 1, 2].reduce((s, a) => s + (m[a * 4 + row] * (wide[a] + wide[a + 3])) / 2, m[12 + row]));
      const reach = [0, 1, 2].map((row) =>
        [0, 1, 2].reduce((s, a) => s + (Math.abs(m[a * 4 + row]) * (wide[a + 3] - wide[a])) / 2, 0));
      const tree = {m, kind, centre, half, wide: {centre: middle, half: reach}};
      byKey.set([kind, m[12], m[14]].join(), tree);
      trees.push(tree);
    }
  }
});
assert.ok(trees.length > 20000);
assert.equal(byKey.size, trees.length);
assert.equal(forest.count, trees.length);
assert.equal(adaptive.count, trees.length);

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

// Projected diameter in a 1080-pixel image of the sphere around a tree.
function diameter({centre: [x, y, z], half}, {view: v, projection, near}) {
  const radius = Math.hypot(...half.map((h) => h + 0.05));
  const [a, b, c] = [0, 1, 2].map((i) => v[i] * x + v[4 + i] * y + v[8 + i] * z + v[12 + i]);
  if (-c - radius <= near) return Infinity;
  return (1080 * projection[5] * radius * Math.sqrt(a * a + b * b + c * c - radius * radius)) / (c * c - radius * radius);
}
const band = (size) => (size >= 120 ? 0 : size >= 44 ? 1 : 2);
const slack = 0.15;

// Previous holds each tree's level in the last query, or nothing after a cut.
// Returns the same for this one, with the query's statistics.
function check(trial, slot, lens, webgpu, previous) {
  const lod = trial === adaptive && slot < 2;
  const output = trial.cameras[slot];
  const stats = output.query(lens, webgpu, lod);
  assert.equal(stats.fallback, 0);
  assert.equal(output.counts.reduce((a, b) => a + b, 0), stats.count);
  const chosen = new Map();
  const tally = [0, 0, 0];
  let triangles = 0, refined = 0, coarsened = 0;
  output.poses.forEach((poses, k) => {
    const {variant, level} = list[k];
    for (let i = 0; i < output.counts[k]; i++) {
      const m = poses.subarray(i * 16, i * 16 + 16);
      const tree = [0, 1, 2].map((l) => byKey.get([list.findIndex((o) => o.variant === variant && o.level === l), m[12], m[14]].join())).find(Boolean);
      assert.ok(tree && !chosen.has(tree), 'Unknown or repeated tree');
      for (let j = 0; j < 16; j++) assert.equal(m[j], tree.m[j]);
      chosen.set(tree, level);
      tally[level]++;
      triangles += list[k].triangles;
      const own = list[tree.kind].level;
      if (!lod) {
        assert.equal(level, own);
        continue;
      }
      // Allow for rounding right at a limit.
      const size = diameter(tree.wide, lens);
      const before = previous?.get(tree);
      const finest = Math.max(own, band(size * 1.0001));
      const coarsest = Math.max(own, band(size * 0.9999));
      if (before === undefined) {
        assert.ok(level >= finest && level <= coarsest, 'Wrong level ' + level + ' at ' + size + ' px');
      } else {
        // Refine at once, keep a mesh within the slack and coarsen at once past it.
        const last = Math.max(own, band((size * 0.9999) / (1 - slack)));
        const first = Math.max(own, band((size * 1.0001) / (1 - slack)));
        assert.ok(level <= coarsest, 'Too coarse at ' + size + ' px');
        assert.ok(level >= first, 'Too fine at ' + size + ' px');
        if (before >= last && before <= finest) assert.equal(level, before);
        if (level > before) assert.ok(level <= last, 'Coarsened early at ' + size + ' px');
        if (level < before) refined++;
        if (level > before) coarsened++;
      }
    }
  });
  assert.deepEqual(stats.levels, tally);
  // The module pads its boxes by 5 cm, at most 9 cm along a diagonal.
  const sides = planes({elements: lens.clip}, webgpu);
  for (const tree of trees) {
    const r = reach(sides, trial === adaptive ? tree.wide : tree);
    if (r >= 0) assert.ok(chosen.has(tree), 'Missing tree, ' + r + ' m inside');
    if (r < -0.1) assert.ok(!chosen.has(tree), 'Extra tree, ' + r + ' m outside');
  }
  return {...stats, triangles, refined, coarsened, chosen};
}

// A shadow query on the shared adaptive hierarchy must retain the original
// meshes, including trees behind the eye. Later cascades cannot overwrite it.
for (const gpu of [true, false]) {
  const light = new OrthographicCamera(-600, 600, 400, -400, 1, 3000);
  light.coordinateSystem = gpu ? WebGPUCoordinateSystem : WebGLCoordinateSystem;
  light.updateProjectionMatrix();
  const snapshots = [];
  for (let slot = 2; slot < 5; slot++) {
    light.position.set(900, 900, 500 * (slot - 3));
    light.lookAt(0, 0, light.position.z);
    light.updateMatrixWorld();
    const lens = {
      clip: new Matrix4().multiplyMatrices(light.projectionMatrix, light.matrixWorldInverse).elements,
      view: light.matrixWorldInverse.elements, projection: light.projectionMatrix.elements, near: light.near,
    };
    const result = check(adaptive, slot, lens, gpu);
    assert.ok(result.count > 0 && result.count < trees.length);
    const out = adaptive.cameras[slot];
    snapshots.push(out.poses.map((a, k) => a.slice(0, out.counts[k] * 16)));
  }
  snapshots.forEach((saved, i) => saved.forEach((a, k) =>
    assert.deepEqual(adaptive.cameras[i + 2].poses[k].subarray(0, a.length), a)));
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
  return lensOf(twin);
}
// What the page reads from a Three.js camera.
function lensOf(c) {
  return {
    clip: new Matrix4().multiplyMatrices(c.projectionMatrix, c.matrixWorldInverse).elements,
    view: c.matrixWorldInverse.elements.slice(),
    projection: c.projectionMatrix.elements.slice(),
    near: c.near,
  };
}
// Copy what a camera draws.
const drawnBy = (output) => output.poses.map((p, k) => p.slice(0, output.counts[k] * 16));

let samples = 0, drawn = 0, tests = 0, most = 0;
const load = {off: 0, on: 0, mirrorOff: 0, mirrorOn: 0};
for (const mode of [0, 1, 2]) {
  if (mode) step({pointer: [-3, mode]});
  const duration = mode ? 136 : 60;
  for (let t = 0; t < duration; t += mode ? 4.25 : 0.625) {
    const webgpu = samples % 2 === 0;
    let records = step({pointer: [t, 0]});
    // Every fourth view looks to the side, as a drag does.
    if (samples % 4 === 3) records = step({pointer: [-2, samples % 8 === 3 ? 70 : -110], delta: 0});
    pose(records, webgpu);
    const main = lensOf(camera), twin = mirrored(webgpu);
    const view = check(forest, 0, main, webgpu);
    const kept = drawnBy(forest.cameras[0]);
    const reflection = check(forest, 1, twin, webgpu);
    // The reflection renders inside the main pass. It must not touch its trees.
    assert.deepEqual(drawnBy(forest.cameras[0]), kept);
    // These samples are seeks. Each has to start over.
    for (const output of adaptive.cameras) output.cut();
    load.on += check(adaptive, 0, main, webgpu).triangles;
    const fine = drawnBy(adaptive.cameras[0]);
    load.mirrorOn += check(adaptive, 1, twin, webgpu).triangles;
    assert.deepEqual(drawnBy(adaptive.cameras[0]), fine);
    load.off += view.triangles;
    load.mirrorOff += reflection.triangles;
    samples++;
    drawn += view.count;
    tests += view.groups + view.objects;
    most = Math.max(most, view.count);
  }
}

// Play four stretches at 30 frames per second. The last one pulls back from
// the Capitol, so trees also coarsen. Each camera keeps its own levels, and a seek gives the same trees as a page that opens there.
step({pointer: [-3, 0]});
let refined = 0, coarsened = 0, frames = 0;
for (const start of [8, 21, 31, 52]) {
  let levels = [], lens;
  for (const output of adaptive.cameras) output.cut();
  for (let i = 0; i < 90; i++) {
    pose(step({pointer: [start + i / 30, 0]}), true);
    lens = [lensOf(camera), mirrored(true)];
    levels = lens.map((l, slot) => {
      const now = check(adaptive, slot, l, true, levels[slot]);
      refined += now.refined;
      coarsened += now.coarsened;
      return now.chosen;
    });
    frames++;
  }
  const opened = openForest(wasm, list, 2, true);
  lens.forEach((l, slot) => {
    adaptive.cameras[slot].cut();
    adaptive.cameras[slot].query(l, true);
    opened.cameras[slot].query(l, true);
    assert.deepEqual(drawnBy(adaptive.cameras[slot]), drawnBy(opened.cameras[slot]));
  });
}
assert.ok(refined > 0 && coarsened > 0, refined + ' refined, ' + coarsened + ' coarsened');
// A trembling zoom switches nothing once each tree has reached its finer
// level. Without memory of the last query it keeps switching.
let trembling = 0, forgetful = 0;
for (const cut of [false, true]) {
  let previous;
  for (let i = 0; i < 20; i++) {
    const lens = lensOf(camera);
    const zoom = i % 2 ? 1.02 : 0.98;
    for (let row = 0; row < 4; row++) for (const j of [0, 1]) lens.clip[row * 4 + j] *= zoom;
    lens.projection[0] *= zoom;
    lens.projection[5] *= zoom;
    if (cut || !i) adaptive.cameras[0].cut();
    const {chosen} = check(adaptive, 0, lens, true, cut ? undefined : previous);
    if (i > 1) {
      for (const [tree, level] of chosen) {
        if (previous.has(tree) && previous.get(tree) !== level) cut ? forgetful++ : trembling++;
      }
    }
    previous = chosen;
  }
}
assert.equal(trembling, 0);
assert.ok(forgetful > 0);

// A camera without a frustum draws everything, at the detail from setup.
for (const trial of [forest, adaptive]) {
  const all = trial.cameras[0].query({...lensOf(camera), clip: new Float64Array(16)}, true);
  assert.deepEqual([all.count, all.fallback], [trial.count, 1]);
  assert.deepEqual(all.levels, [0, 1, 2].map((l) => trees.filter((t) => list[t.kind].level === l).length));
}
// So does std/lod, for a view matrix it cannot use. Culling still works.
const skewed = adaptive.cameras[0].query({...lensOf(camera), view: new Float64Array(16)}, true);
assert.equal(skewed.fallback, 2);
assert.ok(skewed.count < adaptive.count);
session.dispose();
console.log(
  'Forest of ' + forest.count + ' trees in ' + list.length + ' kinds, ' + samples + ' cameras, mean ' +
    Math.round(drawn / samples) + ' and at most ' + most + ' in view, mean ' +
    Math.round(tests / samples) + ' box tests',
);
const mean = (n) => Math.round(n / samples / 1000) + 'k';
console.log(
  'Mean tree triangles without and with std/lod: ' + mean(load.off) + ' and ' + mean(load.on) + ' in view, ' +
    mean(load.mirrorOff) + ' and ' + mean(load.mirrorOn) + ' in the reflection; ' + refined +
    ' refined and ' + coarsened + ' coarsened over ' + frames + ' frames, ' + forgetful + ' avoided in a trembling view',
);
