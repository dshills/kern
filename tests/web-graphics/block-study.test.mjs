// Headless checks of examples/web-graphics/block-study: its shadows against a
// ray tracer, the flight, giving way to the visitor, and picks.
import test from 'node:test';
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {mkdtempSync, readFileSync, rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {fileURLToPath} from 'node:url';
import {openScene} from '../../examples/web-graphics/scene-session.mjs';
import {createSceneView} from '../../examples/web-graphics/scene-view.mjs';

const root = fileURLToPath(new URL('../../', import.meta.url));
const project = join(root, 'examples/web-graphics/block-study');
const dir = mkdtempSync(join(tmpdir(), 'kern-block-study-'));
test.after(() => rmSync(dir, {recursive: true, force: true}));
const kern = process.env.KERN || join(dir, 'kern');
if (!process.env.KERN) execFileSync('go', ['build', '-o', kern, './cmd/kern'], {cwd: root, stdio: 'inherit'});
execFileSync(kern, ['build', '--target=wasm32', '--opt=release', '-o', join(dir, 'scene.wasm')], {cwd: project, stdio: 'inherit'});
const wasm = new WebAssembly.Module(readFileSync(join(dir, 'scene.wasm')));

const LOOP = 64, BUILDINGS = 7, GROUND = 80;
const sub = (a, b) => a.map((x, i) => x - b[i]);
const dot = (a, b) => a[0]*b[0] + a[1]*b[1] + a[2]*b[2];
const dist = (a, b) => Math.hypot(...sub(a, b));
const unit = v => v.map(x => x / Math.hypot(...v));

// Plays the host: keeps the camera and feeds it back with every frame.
function open() {
  const session = openScene(wasm, {target: 'wasm32'});
  const view = createSceneView();
  const host = {view, eye: undefined, target: undefined, step(frame = {}) {
    const {records, bytes, commit} = session.step({width: 1280, height: 720, eye: host.eye, target: host.target, ...frame});
    view.apply(records);
    commit();
    const camera = records.find(r => r.op === 9);
    if (camera) { host.eye = camera.eye; host.target = camera.target; }
    return {records, bytes, camera};
  }};
  host.setup = host.step();
  return host;
}

// Traces rays through the triangles of a set of nodes. They are packed 15
// numbers each, a corner, two edges, the shading normal and the true one, for
// a test may look at all 200,000 for every ray.
function tracer(view, ids) {
  const packed = [], owner = [];
  for (const id of ids) {
    const mesh = view.get(id);
    if (!mesh) continue;
    const {data} = mesh.geometry.attributes.position, {array, stride} = data, index = mesh.geometry.index.array;
    const corner = i => [...array.subarray(i*stride, i*stride + 3)];
    for (let i = 0; i < index.length; i += 3) {
      const a = corner(index[i]), u = sub(corner(index[i+1]), a), v = sub(corner(index[i+2]), a);
      packed.push(...a, ...u, ...v, ...array.subarray(index[i]*stride + 3, index[i]*stride + 6),
        u[1]*v[2] - u[2]*v[1], u[2]*v[0] - u[0]*v[2], u[0]*v[1] - u[1]*v[0]);
      owner.push(id);
    }
  }
  const t = Float64Array.from(packed), stride = 15;
  // Every triangle the ray meets beyond `near`, nearest first (Moller and Trumbore).
  return ([ox, oy, oz], [lx, ly, lz], near = 1e-4) => {
    const hits = [];
    for (let i = 0; i < t.length; i += stride) {
      const ux = t[i+3], uy = t[i+4], uz = t[i+5], vx = t[i+6], vy = t[i+7], vz = t[i+8];
      const px = ly*vz - lz*vy, py = lz*vx - lx*vz, pz = lx*vy - ly*vx;
      const det = ux*px + uy*py + uz*pz;
      if (Math.abs(det) < 1e-12) continue;
      const sx = ox - t[i], sy = oy - t[i+1], sz = oz - t[i+2];
      const p = (sx*px + sy*py + sz*pz) / det;
      if (p < 0 || p > 1) continue;
      const qx = sy*uz - sz*uy, qy = sz*ux - sx*uz, qz = sx*uy - sy*ux;
      const q = (lx*qx + ly*qy + lz*qz) / det;
      if (q < 0 || p + q > 1) continue;
      const d = (vx*qx + vy*qy + vz*qz) / det;
      if (d > near) hits.push({d, id: owner[i / stride], normal: [...t.subarray(i + 9, i + 12)], face: [...t.subarray(i + 12, i + 15)]});
    }
    return hits.sort((a, b) => a.d - b.d);
  };
}

const nodes = first => Array.from({length: 11}, (_, i) => 300 + first + i);
// Trees throw the shadow of a round crown, which a mesh crown is not.
function treeShade(setup, sun) {
  const crowns = setup.records.filter(r => r.op === 5).flatMap(r =>
    Array.from({length: r.matrices.length / 16}, (_, i) => ({at: [...r.matrices.subarray(16*i + 12, 16*i + 15)], radius: r.matrices[16*i]})));
  return at => crowns.some(c => {
    const d = sub(c.at, at), s = dot(d, sun);
    return s > 0 && Math.hypot(...d.map((v, k) => v - s*sun[k])) < 1.3 * c.radius;
  });
}
const buildingNodes = Array.from({length: BUILDINGS}, (_, b) => nodes(10 * b).slice(0, 6)).flat();

test('the setup frame fits and has every building, each made of several materials', t => {
  const {setup, view} = open();
  for (let b = 0; b < BUILDINGS; b++) {
    const parts = nodes(10 * b).slice(0, 6).filter(id => view.get(id));
    assert.ok(parts.length >= 5, `building ${b} has ${parts.length} parts`);
  }
  const triangles = setup.records.filter(r => r.op === 2).reduce((n, r) => n + r.indices.length / 3, 0);
  const trees = setup.records.filter(r => r.op === 5).reduce((n, r) => n + r.matrices.length / 16, 0);
  assert.ok(setup.bytes < 0.8 * 2**24, `setup writes ${setup.bytes} bytes`);
  assert.ok(trees > 50);
  t.diagnostic(`${setup.bytes} bytes, ${triangles} triangles, ${trees} trees`);
});

test('shadow geometry agrees with a ray tracer', t => {
  const {view, setup} = open();
  const sun = unit(setup.records.find(r => r.op === 8 && r.id === 3).direction).map(x => -x);
  const ground = tracer(view, nodes(GROUND)), city = tracer(view, buildingNodes);
  const underTree = treeShade(setup, sun);
  let seed = 20261231, dark = 0, lit = 0;
  const random = () => (seed = Math.imul(seed, 1664525) + 1013904223 >>> 0) / 2**32;
  const wrong = [];
  for (let i = 0; i < 500; i++) {
    const x = 38 * random() - 19, z = 30 * random() - 15;
    const above = [x, 60, z], down = [0, -1, 0];
    // open ground or street only, where the highest surface is the one seen
    if (city(above, down).length) continue;
    const top = ground(above, down)[0];
    const at = [x, 60 - top.d, z];
    if (underTree(at)) continue;
    const drawn = dot(top.normal, sun) < 0;
    const traced = city(at, sun, 0.02).length > 0 || ground(at, sun, 0.05).length > 0;
    if (traced) dark++; else lit++;
    if (drawn !== traced) wrong.push(at.map(v => v.toFixed(2)).join(' '));
  }
  assert.ok(dark > 60 && lit > 60, `samples on both sides: ${dark} dark, ${lit} lit`);
  assert.ok(wrong.length <= 0.004 * (dark + lit), `${wrong.length} of ${dark + lit} differ: ${wrong.join('; ')}`);
  t.diagnostic(`${dark} dark and ${lit} lit points, ${wrong.length} differ`);
});

// The same on what a visitor sees of the buildings: walls, glass, roofs and
// slopes. Piers in the middle of a wall, bands and the blocks under cornices
// throw no shadow, so more points differ here than on the ground.
test('shadows on the buildings agree with a ray tracer', t => {
  const {view, setup} = open();
  const sun = unit(setup.records.find(r => r.op === 8 && r.id === 3).direction).map(x => -x);
  const all = tracer(view, [...nodes(GROUND), ...buildingNodes]);
  const underTree = treeShade(setup, sun);
  let seed = 7, dark = 0, lit = 0, sloped = 0, wrong = 0;
  const random = () => (seed = Math.imul(seed, 1664525) + 1013904223 >>> 0) / 2**32;
  for (let i = 0; i < 700; i++) {
    const angle = 2 * Math.PI * random(), eye = [40 * Math.cos(angle), 8 + 25 * random(), 40 * Math.sin(angle)];
    const along = unit(sub([24 * random() - 12, 9 * random(), 18 * random() - 9], eye));
    const seen = all(eye, along)[0];
    if (!seen || seen.id >= 300 + GROUND) continue;
    const face = unit(seen.face);
    if (dot(face, sun) < 0.1) continue;
    const at = eye.map((v, k) => v + seen.d * along[k]);
    if (underTree(at)) continue;
    const drawn = dot(seen.normal, sun) < 0, traced = all(at, sun, 0.02).length > 0;
    if (traced) dark++; else lit++;
    if (Math.abs(face[1]) > 0.05 && Math.abs(face[1]) < 0.95) sloped++;
    if (drawn !== traced) wrong++;
  }
  assert.ok(dark > 40 && lit > 40 && sloped > 5, `${dark} dark, ${lit} lit, ${sloped} sloped`);
  assert.ok(wrong <= 0.05 * (dark + lit), `${wrong} of ${dark + lit} differ`);
  t.diagnostic(`${dark} dark and ${lit} lit points, ${sloped} on slopes, ${wrong} differ`);
});

test('the pavement turns the corners of the board without folding over', () => {
  const {view} = open();
  const ground = tracer(view, nodes(GROUND));
  for (const x of [-1, 1]) for (const z of [-1, 1]) {
    for (const [dx, dz] of [[18.7, 14.7], [18.9, 14.6], [18.6, 14.9], [19.3, 15.3], [19.6, 14.8]]) {
      const [top] = ground([x * dx, 60, z * dz], [0, -1, 0]);
      assert.equal(top.id, 381);
      assert.ok(top.face[1] > 0, `faces up at ${x * dx} ${z * dz}`);
    }
    // the street inside the corner is open
    assert.equal(ground([x * 18.3, 60, z * 14.3], [0, -1, 0])[0].id, 380);
  }
});

test('concave footprints stay open to the sky', () => {
  const {view} = open();
  const over = (b, x, north) => tracer(view, nodes(10 * b).slice(0, 6))([x, 60, -north], [0, -1, 0]).length > 0;
  // brick court: both wings and the back, but not the court between them
  assert.ok(over(3, -3, -8.5) && over(3, 3, -8.5) && over(3, 0.1, -5));
  assert.ok(!over(3, 0.1, -8.5));
  // the podium, the corner block, the crescent and the pavilion
  assert.ok(over(0, 6, 8) && !over(0, 6, 3.2));
  assert.ok(over(2, -12.5, -3) && !over(2, -8, -4));
  assert.ok(over(4, 6.7 + 5.8 * Math.SQRT1_2, -2.7 - 5.8 * Math.SQRT1_2) && !over(4, 8, -4));
  assert.ok(over(6, 2, 3) && !over(6, -0.5, 4.2));
});

test('the flight closes, keeps its speed, turns smoothly and stays clear', t => {
  const host = open();
  const before = host.view.stats, dt = 0.05, n = LOOP / dt;
  const eyes = [host.eye], gazes = [unit(sub(host.target, host.eye))], targets = [host.target];
  for (let i = 0; i < n + 20; i++) {
    const {records, bytes} = host.step({delta: dt});
    assert.deepEqual(records.map(r => r.op), [9]);
    assert.equal(bytes, 68);
    eyes.push(host.eye);
    targets.push(host.target);
    gazes.push(unit(sub(host.target, host.eye)));
  }
  for (const i of [0, 20]) {
    assert.ok(dist(eyes[n + i], eyes[i]) < 1e-2 && dist(targets[n + i], targets[i]) < 1e-2, `loop closes at ${i}`);
  }
  const speeds = eyes.slice(1).map((e, i) => dist(e, eyes[i]) / dt);
  assert.ok(Math.max(...speeds) / Math.min(...speeds) < 1.02, 'constant speed');
  const turns = gazes.slice(1).map((g, i) => Math.acos(Math.min(1, dot(g, gazes[i]))) * 180 / Math.PI / dt);
  assert.ok(Math.max(...turns) < 20, `turns at most ${Math.max(...turns)} degrees a second`);
  let gap = Infinity;
  for (const id of [...buildingNodes, ...nodes(GROUND)]) {
    const data = host.view.get(id)?.geometry.attributes.position.data;
    if (!data) continue;
    for (let i = 0; i < data.array.length; i += 7 * data.stride) {
      for (let k = 0; k < n; k += 16) {
        const e = eyes[k];
        gap = Math.min(gap, Math.hypot(e[0] - data.array[i], e[1] - data.array[i+1], e[2] - data.array[i+2]));
      }
    }
  }
  assert.ok(gap > 5, `nearest point ${gap}`);
  assert.deepEqual(host.view.stats, before);
  t.diagnostic(`speed ${speeds[0].toFixed(2)}, turn at most ${Math.max(...turns).toFixed(1)} degrees/s, nearest point ${gap.toFixed(1)}`);
});

test('the flight gives way to the visitor and comes back around the block', () => {
  const host = open(), dt = 0.05;
  for (let i = 0; i < 40; i++) host.step({delta: dt});
  const left = host.eye;
  // the visitor swings the camera to the far side
  host.eye = [-left[0], left[1] + 4, -left[2]];
  const taken = host.eye;
  let quiet = 0;
  while (!host.step({delta: dt}).camera) quiet++;
  assert.ok(quiet * dt > 2.3 && quiet * dt < 2.8, `${quiet * dt} s of rest`);
  assert.ok(dist(host.eye, taken) < 0.5, 'leaves from where the visitor put it');
  let last = host.eye, near = Infinity, stride = 0;
  for (let i = 0; i < 3.5 / dt; i++) {
    host.step({delta: dt});
    near = Math.min(near, Math.hypot(host.eye[0], host.eye[2]));
    stride = Math.max(stride, dist(host.eye, last));
    last = host.eye;
  }
  assert.ok(near > 20, `keeps ${near} from the middle`);
  assert.ok(stride < 4, `no jump: ${stride}`);
  assert.ok(dist(host.eye, left) < 0.5, 'back where the flight was left');

  // While paused the camera is the visitor's. Play takes it back at once.
  assert.equal(host.step({delta: 0}).records.length, 0);
  host.eye = [30, 12, 20];
  assert.equal(host.step({delta: 0}).records.length, 0);
  assert.equal(host.step({delta: 0}).records.length, 0);
  const {camera} = host.step({delta: dt});
  assert.ok(camera && dist(camera.eye, [30, 12, 20]) < 0.5);
});

test('a pick changes materials only, and lets go again', () => {
  const host = open();
  const {view} = host;
  const colors = () => Array.from({length: BUILDINGS}, (_, b) => view.get(100 + 10*b).color.toArray());
  const built = colors(), before = view.stats;
  const pick = (id, instance) => host.step({delta: 0, pick: {id, instance}});
  for (let b = 0; b < BUILDINGS; b++) {
    for (const id of nodes(10 * b).slice(0, 6).filter(id => view.get(id)).slice(-1)) {
      const {records} = pick(id);
      assert.ok(records.length && records.every(r => r.op === 3));
      colors().forEach((c, k) => assert.ok(dist(c, built[k]) > 0.08, `building ${k} when ${b} is picked`));
      // the chosen one is the most golden of all
      const gold = colors().map(c => c[0] - c[2]);
      assert.equal(gold.indexOf(Math.max(...gold)), b);
    }
  }
  const same = (a, b) => a.every((c, i) => dist(c, b[i]) < 1e-6);
  assert.ok(!same(colors(), built));
  pick(300 + 10 * (BUILDINGS - 1));
  assert.ok(same(colors(), built), 'the same building again lets go');
  for (const [id, instance] of [[380, undefined], [404, 0], [0, undefined]]) {
    pick(300);
    assert.ok(!same(colors(), built));
    pick(id, instance);
    assert.ok(same(colors(), built), `picking ${id} lets go`);
  }
  // With time running the change takes about half a second.
  host.step({delta: 0.05, pick: {id: 330}});
  const early = view.get(130).color.toArray();
  let frames = 1;
  while (host.step({delta: 0.05}).records.some(r => r.op === 3)) frames++;
  assert.ok(frames >= 8 && frames <= 11, `${frames} frames`);
  assert.ok(dist(view.get(130).color.toArray(), early) > 0.1);
  const {geometryUpdates, instanceUpdates, liveObjects} = view.stats;
  assert.deepEqual({geometryUpdates, instanceUpdates, liveObjects},
    {geometryUpdates: before.geometryUpdates, instanceUpdates: before.instanceUpdates, liveObjects: before.liveObjects});
});
