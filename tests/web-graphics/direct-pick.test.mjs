// The direct path picks without Three.js. The existing scene view is the
// reference: both read the same committed frames and the same rays.
import test from 'node:test';
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {copyFileSync, mkdtempSync, readFileSync, rmSync} from 'node:fs';
import {createRequire} from 'node:module';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {fileURLToPath, pathToFileURL} from 'node:url';
import {SceneRegistry} from '../../examples/web-graphics/scene-protocol.mjs';
import {openScene} from '../../examples/web-graphics/scene-session.mjs';
import {createSceneView} from '../../examples/web-graphics/scene-view.mjs';
import {pick} from '../../examples/web-graphics/direct/pick.mjs';
import {frame, record, words, floats, matrices, material} from './protocol-fixtures.mjs';

const root = new URL('../../', import.meta.url);
const require = createRequire(new URL('examples/web-graphics/package.json', root));
const T = await import(pathToFileURL(require.resolve('three/webgpu')));

const NONE = 0xffffffff, f32 = Math.fround;
const miss = {id: 0, instance: NONE};
const hit = (id, instance = NONE) => ({id, instance});
const MATERIAL = 3; // from the fixtures

const camera = ({eye = [0,0,5], target = [0,0,0], fov = Math.PI/2, near = .125, far = 256} = {}) =>
  record(9, 1, floats(...eye, ...target, fov, near, far));
const group = (id, parent = 0) => record(1, id, words(parent));
const mesh = (id, geometry, parent = 0) => record(4, id, words(parent, geometry, MATERIAL));
const batch = (id, geometry, count, data, parent = 0) =>
  record(5, id, words(parent, geometry, MATERIAL, count), data);
const pose = (id, translation, rotation = [0,0,0,1], scale = [1,1,1]) =>
  record(6, id, floats(...translation, ...rotation, ...scale));
const remove = id => record(11, id);
// A square facing +Z, or -Z with its winding reversed.
function square(id, {z = 0, half = .5, x = 0, back = false} = {}) {
  const corners = [[-1,-1],[1,-1],[1,1],[-1,1]];
  return record(2, id, words(4, 6), floats(...corners.flatMap(([i,j]) => [x+i*half, j*half, z, 0, 0, 1])),
    words(...back ? [0,2,1,0,3,2] : [0,1,2,0,2,3]));
}

// One registry and one reference view, kept in step.
function open(width, height, ...records) {
  const registry = new SceneRegistry(), view = createSceneView();
  const both = {
    registry, view,
    apply(...records) {
      const staged = registry.stage(frame(...records));
      view.apply(staged.records);
      staged.commit();
      view.camera.aspect = width/height;
      view.camera.updateProjectionMatrix();
    },
    at(x, y) {
      const got = pick(registry, width, height, x, y);
      assert.deepEqual(got, view.pick(x, y), `ray ${[x, y]}`);
      return got;
    },
  };
  both.apply(...records);
  return both;
}

// Three.js bounds an object by a sphere scaled by its longest matrix column.
// That sphere is too small for a sheared object, which a rotation under a
// nonuniform scale makes. It must not decide what the reference can hit.
function openSpheres(view, ...ids) {
  for (const id of ids) view.get(id).boundingSphere.radius = Infinity;
}

test('hierarchy, aspect, front faces and depth', () => {
  const s = open(200, 100, camera(), material, square(2), square(4, {back:true}), group(5), group(6, 5), mesh(7, 2, 6));
  assert.deepEqual(s.at(0, 0), hit(7));
  assert.deepEqual(s.at(.04, .08), hit(7)); // twice as wide as high
  assert.deepEqual(s.at(.08, .04), miss);
  s.apply(pose(5, [1,0,0]), pose(6, [1,1,0]));
  assert.deepEqual(s.at(0, 0), miss);
  assert.deepEqual(s.at(.2, .2), hit(7)); // +Y is up
  assert.deepEqual(s.at(.2, -.2), miss);
  s.apply(mesh(8, 4), pose(8, [0,0,1]), mesh(9, 2));
  assert.deepEqual(s.at(0, 0), hit(9)); // through the back face of 8
  s.apply(pose(8, [0,0,1], [0,1,0,0])); // turned to show its front
  assert.deepEqual(s.at(0, 0), hit(8));
  s.apply(pose(8, [0,0,6], [0,1,0,0])); // behind the eye
  assert.deepEqual(s.at(0, 0), hit(9));
  s.view.dispose();
});

test('ties prefer the lowest ID, then the lowest instance', () => {
  const s = open(100, 100, camera(), material, square(2), batch(12, 2, 3, matrices(3, 0)), mesh(20, 2), mesh(10, 2));
  assert.deepEqual(s.at(0, 0), hit(10)); // neither first nor last in the scene
  assert.deepEqual(s.at(.2, 0), hit(12, 1));
  assert.deepEqual(s.at(.4, 0), hit(12, 2));
  s.apply(remove(10));
  assert.deepEqual(s.at(0, 0), hit(12, 0));
  s.apply(pose(20, [0,0,1]));
  assert.deepEqual(s.at(0, 0), hit(20));
  s.apply(remove(20), record(12, 12, words(3), Buffer.concat([matrices(1, 9), matrices(1, 0), matrices(1, 0)])));
  assert.deepEqual(s.at(0, 0), hit(12, 1)); // 1 and 2 coincide
  s.apply(square(2, {x:2}));
  assert.deepEqual(s.at(0, 0), miss); // a replaced geometry gets new bounds
  assert.deepEqual(s.at(.4, 0), hit(12, 1));
  s.view.dispose();
});

test('each vertex layout supplies positions at its own stride', () => {
  const uv = [[0,0],[1,0],[0,1]], corners = [[-1,-1],[1,-1],[0,1]];
  for (const [op, extra] of [[13, []], [14, [1,0,0,1]]]) {
    const geometry = record(op, 2, words(3, 3),
      floats(...corners.flatMap(([x,y], i) => [x, y, 0, 0, 0, 1, ...uv[i], ...extra])), words(0,1,2));
    const s = open(100, 100, camera(), material, geometry, mesh(4, 2));
    assert.deepEqual(s.at(0, 0), hit(4));
    assert.deepEqual(s.at(.15, -.15), hit(4));
    assert.deepEqual(s.at(.15, .15), miss);
    s.view.dispose();
  }
});

// The f32 that is n steps from a positive x.
function step(x, n) {
  const f = Float32Array.of(x);
  new Uint32Array(f.buffer)[0] += n;
  return f[0];
}
const rays = [];
for (let y = -4; y <= 4; y++) for (let x = -4; x <= 4; x++) rays.push([x/4.5 + .001, y/4.5 + .002]);

// Like pick-planes.test.mjs, pose the square in the camera's own f64 axes.
// A wire transform is f32 and could not place it exactly.
function atDepth(depth, near, far, eye, axis) {
  const lens = {op:9, id:1, eye, target:eye.map((v,i) => v + axis[i]), fov:1.2, near, far};
  const half = 4*depth, view = createSceneView();
  const records = [lens, {op:3, id:3, color:[1,1,1], roughness:1, metalness:0}, {op:1, id:4, parent:0},
    {op:2, id:2, stride:6, indices:new Uint32Array([0,1,2,0,2,3]), vertices:new Float32Array(
      [[-1,-1],[1,-1],[1,1],[-1,1]].flatMap(([i,j]) => [i*half, j*half, -depth, 0, 0, 1]))},
    {op:4, id:5, parent:4, geometry:2, material:3}];
  view.apply(records);
  const transform = {op:6, id:4, translation:eye, rotation:view.camera.quaternion.toArray(), scale:[1,1,1]};
  view.apply([transform]);
  view.camera.aspect = 1.6;
  view.camera.updateProjectionMatrix();
  const objects = new Map(records.map(r => [r.id, r.id === 4 ? {...r, transform} : r]));
  let hits = 0;
  for (const [x, y] of rays) {
    const got = pick({objects, camera:lens}, 160, 100, x, y);
    assert.deepEqual(got, view.pick(x, y), `depth ${depth}, ray ${[x, y]}`);
    if (got.id) hits++;
  }
  view.dispose();
  return hits;
}

const TILTED = [1, -.7, -2.3];
for (const [name, near, far, eye, axis] of [
  ['straight camera', .5, 140, [0,0,0], [0,0,-1]],
  ['tilted camera', f32(.1), 1000, [0,0,0], TILTED],
  ['distant eye', f32(.1), 1000, [1e5,2e5,-1e5], TILTED],
  ['tiny depths from a moved eye', f32(1e-6), f32(1e-3), [3,4,5], TILTED],
  ['subnormal depths', f32(1e-44), f32(1e-40), [0,0,0], TILTED],
]) test(name + ': clip planes are axial and inclusive, one f32 step outside is not', () => {
  const count = depth => atDepth(depth, near, far, eye, axis);
  assert.deepEqual([-1,0,1].map(n => count(step(near, n))), [0, rays.length, rays.length], 'near');
  assert.deepEqual([-1,0,1].map(n => count(step(far, n))), [rays.length, rays.length, 0], 'far');
});

test('a front face behind the eye is not a hit, even inside the bounds', () => {
  const quad = z => [[-1,-1],[1,-1],[1,1],[-1,1]].flatMap(([x,y]) => [x, y, z, 0, 0, 1]);
  const pair = record(2, 2, words(8, 12), floats(...quad(6), ...quad(0)), words(0,1,2,0,2,3,4,5,6,4,6,7));
  const s = open(100, 100, camera(), material, pair, mesh(5, 2), square(4, {z:3}), mesh(6, 4));
  assert.deepEqual(s.at(0, 0), hit(6)); // the far quad of 5 is 5 away, the one behind is 1 away
  s.apply(remove(6));
  assert.deepEqual(s.at(0, 0), hit(5));
  s.view.dispose();
});

test('rays exactly along either horizontal axis, in both directions', () => {
  // Outward faces at x = -1 and 1, then z = -1 and 1.
  const corners = [[-1,-1],[1,-1],[1,1],[-1,1]], faces = [
    ...corners.map(([i,j]) => [-1, j, i, -1, 0, 0]), ...corners.map(([i,j]) => [1, j, -i, 1, 0, 0]),
    ...corners.map(([i,j]) => [-i, j, -1, 0, 0, -1]), ...corners.map(([i,j]) => [i, j, 1, 0, 0, 1])].flat();
  const shell = record(2, 2, words(16, 24), floats(...faces),
    words(...[0,4,8,12].flatMap(i => [i, i+1, i+2, i, i+2, i+3])));
  for (const eye of [[5,0,0], [-5,0,0], [0,0,5], [0,0,-5]]) {
    const s = open(100, 100, camera({eye}), material, shell, mesh(5, 2));
    for (const p of [[0,0], [.1,0], [0,.1], [-.2,-.1]]) assert.deepEqual(s.at(...p), hit(5), `from ${eye}`);
    assert.deepEqual(s.at(.3, 0), miss);
    s.view.dispose();
    const inside = open(100, 100, camera({eye:[0,0,0], target:eye}), material, shell, mesh(5, 2));
    assert.deepEqual(inside.at(0, 0), miss); // every face shows its back
    inside.view.dispose();
  }
});

test('a vertex may step more finely than a clip plane, and still counts as outside', () => {
  const z = 2**-10;
  const seen = (z, lens) => {
    const s = open(100, 100, camera(lens), material, square(2, {z, half:20}), mesh(5, 2));
    const hits = rays.filter(p => s.at(...p).id).length;
    s.view.dispose();
    return hits;
  };
  const far = {eye:[0,0,8+z], near:.5, far:8}, near = {eye:[0,0,.75-z], near:.75, far:8};
  assert.deepEqual([seen(step(z, -1), far), seen(z, far)], [0, rays.length]);
  assert.deepEqual([seen(-step(z, -1), near), seen(-z, near)], [0, rays.length]);
});

test('near the precision floor, the strict near limit holds for a moved eye', () => {
  const near = f32(1e-8);
  assert.equal(atDepth(step(near, -1), near, 1, [3,4,5], TILTED), 0);
});

test('a clipped surface reveals the one behind it, and a shared edge has no gap', () => {
  const s = open(100, 100, camera({near:4.5}), material, square(2), square(4, {z:1}), mesh(5, 2), mesh(6, 4));
  assert.deepEqual(s.at(0, 0), hit(5)); // 6 is 4 from the eye
  for (let i = -19; i <= 19; i++) assert.deepEqual(s.at(i/200, i/200), hit(5)); // the square's diagonal
  s.view.dispose();
});

// Rays in general position have one right answer, whatever the roundoff.
test('random nested transforms and batches match the reference', () => {
  let seed = 7, hits = 0;
  const random = (a, b) => {
    seed = (Math.imul(seed, 1664525) + 1013904223) >>> 0;
    return a + (b-a)*seed/2**32;
  };
  const three = (a, b) => [random(a,b), random(a,b), random(a,b)];
  const turn = () => {
    const q = [...three(-1,1), random(-1,1)], length = Math.hypot(...q);
    return q.map(x => x/length);
  };
  const vertices = [[1,1,1],[1,-1,-1],[-1,1,-1],[-1,-1,1]].flatMap(p => [...p, 0, 0, 1]);
  const solid = record(2, 2, words(4, 12), floats(...vertices), words(0,1,2, 0,3,1, 0,2,3, 1,3,2));
  for (let scene = 0; scene < 60; scene++) {
    const places = Array.from({length:12}, () => {
      const m = new T.Matrix4().compose(new T.Vector3(...three(-4,4)), new T.Quaternion(...turn()), new T.Vector3(...three(.2,1)));
      return floats(...m.elements);
    });
    const s = open(150, 100,
      camera({eye:[random(-9,9), random(-9,9), random(3,9)], target:three(-1,1), fov:random(.4,1.6),
        near:scene%3 ? .1 : random(4,8), far:scene%4 ? 100 : random(8,12)}),
      material, solid, group(4), group(5, 4), mesh(9, 2, 5), batch(7, 2, 12, Buffer.concat(places), 5), mesh(8, 2, 5), mesh(6, 2),
      ...[4,5,6,7,8,9].map(id => pose(id, three(-2,2), turn(), three(.3,2))));
    openSpheres(s.view, 2, 7);
    for (let i = 0; i < 80; i++) if (s.at(random(-1,1), random(-1,1)).id) hits++;
    s.view.dispose();
  }
  assert.ok(hits > 500 && hits < 4300, hits + ' hits');
});

test('a sheared object can be picked out to its corners', () => {
  const s = open(100, 100, camera({eye:[0,0,20]}), material, square(2, {half:1}), group(4), mesh(5, 2, 4),
    pose(4, [0,0,0], [0,0,0,1], [4,1,1]), pose(5, [0,0,0], [0,0,Math.sin(Math.PI/8),Math.cos(Math.PI/8)]));
  openSpheres(s.view, 2);
  assert.deepEqual(s.at(.25, 0), hit(5)); // x = 5, and the corner is at 5.66
  assert.deepEqual(s.at(.29, 0), miss);
  s.view.dispose();
});

test('misses, an empty registry and unsupported input', () => {
  const registry = new SceneRegistry({assets:[1]});
  assert.deepEqual(pick(registry, 100, 100, 0, 0), miss);
  registry.stage(frame(camera(), material, square(2, {half:50}), mesh(4, 2))).commit();
  for (const edge of [-1, 1]) assert.deepEqual(pick(registry, 100, 100, edge, edge), hit(4));
  for (const p of [[1.001,0], [0,-1.001], [NaN,0], [0,Infinity]]) assert.deepEqual(pick(registry, 100, 100, ...p), miss);
  for (const size of [[0,100], [100,0], [NaN,100]]) assert.throws(() => pick(registry, ...size, 0, 0), /Invalid viewport/);
  const staged = registry.stage(frame(remove(4)));
  assert.deepEqual(pick(registry, 100, 100, 0, 0), hit(4)); // not committed yet
  staged.commit();
  assert.deepEqual(pick(registry, 100, 100, 0, 0), miss);
  // The direct renderer rejects models too. Never pick through one.
  registry.stage(frame(record(10, 5, words(0, 1)))).commit();
  assert.throws(() => pick(registry, 100, 100, 0, 0), /model assets/);
});

test('picking loads without Three.js or anything else from the host', async t => {
  const dir = mkdtempSync(join(tmpdir(), 'kern-pick-'));
  t.after(() => rmSync(dir, {recursive:true, force:true}));
  for (const name of ['pick.mjs', 'scene.mjs', 'palette-bounds.mjs']) {
    copyFileSync(new URL('examples/web-graphics/direct/' + name, root), join(dir, name));
  }
  const alone = await import(pathToFileURL(join(dir, 'pick.mjs')));
  assert.equal(typeof alone.pick, 'function');
});

test('compiled kinetic sculpture: knot, dial and 1,024 pins match, and a pick returns to Kern', t => {
  const dir = mkdtempSync(join(tmpdir(), 'kern-pick-'));
  t.after(() => rmSync(dir, {recursive:true, force:true}));
  const cwd = fileURLToPath(root), out = join(dir, 'sculpture.wasm');
  const kern = process.env.KERN || join(dir, 'kern');
  if (!process.env.KERN) execFileSync('go', ['build', '-o', kern, './cmd/kern'], {cwd, stdio:'inherit'});
  execFileSync(kern, ['build', '--target=wasm32', '--opt=release', '-o', out, 'examples/web-graphics/sculpture/main.kern'],
    {cwd, stdio:'inherit'});
  const session = openScene(readFileSync(out), {assets:[1]});
  const view = createSceneView(new Map([[1, new T.Group()]]));
  t.after(() => { view.dispose(); session.dispose(); });
  const {registry} = session, width = 1200, height = 780;
  function apply(staged) {
    view.apply(staged.records);
    staged.commit();
    view.camera.aspect = width/height;
    view.camera.updateProjectionMatrix();
  }
  apply(session.step({width, height}));
  apply(registry.stage(frame(remove(1)))); // the GLB pedestal
  const seen = new Map();
  let misses = 0, pin;
  for (let tick = 0; tick < 3; tick++) {
    for (let i = -12; i <= 12; i++) for (let j = -12; j <= 12; j++) {
      const x = i/20 + .0003, y = j/16 + .0007;
      const got = pick(registry, width, height, x, y);
      assert.deepEqual(got, view.pick(x, y), `tick ${tick}, ray ${[x, y]}`);
      seen.set(got.id, (seen.get(got.id) ?? 0) + 1);
      if (!got.id) misses++;
      if (got.id === 9) pin = got;
    }
    apply(session.step({width, height, delta:.1}));
  }
  assert.ok(seen.get(4) && seen.get(9) && misses, 'knot, pins and background');
  const before = registry.objects.get(9).matrices;
  apply(session.step({width, height, pick:pin}));
  const after = registry.objects.get(9).matrices;
  assert.ok(after[16*pin.instance+5] > before[16*pin.instance+5] + .2, 'Kern lifts the picked pin');
  t.diagnostic([...seen].map(([id, n]) => `ID ${id}: ${n}`).join(', '));
});
