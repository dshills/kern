// Checks the overlays in examples/web-graphics/wildlife/inspection against
// the pose they describe, through the scene session that the viewers use.
//
//     node --test tests/skeletal-animation/inspection/inspection.test.mjs
//
// Needs Go, Node, clang and wasm-ld. KERN names the compiler to test instead
// of one built from this checkout, and Go is then not needed. The wasm64 runs
// are skipped where Node has no Memory64.
import test from 'node:test';
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {copyFileSync, cpSync, mkdtempSync, readFileSync, rmSync, writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join, resolve} from 'node:path';
import {openScene} from '../../../examples/web-graphics/scene-session.mjs';
import {directFrame} from '../../../examples/web-graphics/direct/frame.mjs';

const here = import.meta.dirname, root = resolve(here, '../../..');
const dir = mkdtempSync(join(tmpdir(), 'kern-inspection-'));
test.after(() => rmSync(dir, {recursive: true, force: true}));
const kern = process.env.KERN || join(dir, 'kern');
if (!process.env.KERN) execFileSync('go', ['build', '-o', kern, './cmd/kern'], {cwd: root, stdio: 'inherit'});
for (const name of ['anatomy', 'binding', 'clearing', 'gait', 'inspection']) {
  cpSync(join(root, 'examples/web-graphics/wildlife', name), join(dir, name), {recursive: true});
}
copyFileSync(join(here, 'main.kern'), join(dir, 'main.kern'));
// The overlays get no capability at all.
writeFileSync(join(dir, 'kern.mod'), '{"entry":"main.kern","stack_bytes":65536,"caps":{"probe":["ffi"],"scene":["unsafe"],"inspection":[]}}');

const SKELETON = 1, CONTACTS = 2, GRID = 4, ALL = 7;
const RAMP = 1, DOWN = 2, HILL = 3, FLAT = 4;
const GRID_NODE = 1902, BONES = 1912, RINGS = [1918, 1919, 1920, 1921], RING_FINISH = 1914;
const PARENTS = [-1,0,1,2,3,4,4,4,0, 2,9,10,11,12, 2,14,15,16,17, 0,19,20,21,22, 0,24,25,26,27];
const GREEN = [0.04, 0.75, 0.2], AMBER = [0.95, 0.42, 0.03], RED = [0.9, 0.02, 0.03];

const near = (a, b, tolerance, what) => a.forEach((x, i) => assert.ok(Math.abs(x - b[i]) <= tolerance, `${what}: ${a} is not ${b}`));
const add = (a, b) => a.map((x, i) => x + b[i]);
const minus = (a, b) => a.map((x, i) => x - b[i]);
const cross = (a, b) => [a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]];
const dot = (a, b) => a[0]*b[0] + a[1]*b[1] + a[2]*b[2];
const upright = ([x, y, z, w]) => [2*(x*y - z*w), 1 - 2*(x*x + z*z), 2*(y*z + x*w)];

function play(wasm, options) {
  const session = openScene(wasm, options), {registry} = session;
  const at = id => registry.objects.get(id).transform.translation;
  return {
    session, registry, at,
    step(bits, seconds = 0, {ground = RAMP, fault = 1} = {}) {
      const frame = session.step({width: fault, height: ground, pointer: [bits, seconds]});
      frame.commit();
      return frame.records.filter(r => r.id >= 1900);
    },
    overlays: () => [...registry.objects.keys()].filter(id => id >= 1900),
    parked(id) {
      const {translation, scale} = registry.objects.get(id).transform;
      return translation[1] === -1 && Math.max(...scale) < 0.001;
    },
    joint: j => at(1 + j),
  };
}

// Every bone starts at the parent and ends at the child.
function checkBones(p, offset = [0, 0, 0]) {
  const {matrices} = p.registry.objects.get(BONES);
  assert.equal(matrices.length, 28 * 16);
  for (let j = 1; j < 29; j++) {
    const m = matrices.subarray(16 * (j - 1), 16 * j);
    near([...m.slice(12, 15)], add(p.joint(PARENTS[j]), offset), 2e-6, `start of bone ${j}`);
    near(add([...m.slice(12, 15)], [...m.slice(4, 7)]), add(p.joint(j), offset), 3e-6, `end of bone ${j}`);
    near([Math.hypot(...m.slice(0, 3)), Math.hypot(...m.slice(8, 11))], [0.011, 0.011], 1e-7, `width of bone ${j}`);
  }
}

// Each ring lies on the ground with the color of what its hoof is doing.
function checkRings(p, height) {
  return RINGS.map((id, foot) => {
    const {translation, rotation, scale} = p.registry.objects.get(id).transform;
    const target = p.at(31 + foot), normal = p.registry.objects.get(35 + foot).transform;
    near(translation, [target[0], height(target[2]), target[2]], 2e-6, `ring ${foot}`);
    near(upright(rotation), normal.translation, 1e-6, `normal of ring ${foot}`);
    assert.deepEqual(scale, [1, 1, 1]);
    const planted = normal.scale[0] === 2;
    if (planted) near(translation, target, 2e-6, `planted hoof ${foot}`);
    near(p.registry.objects.get(RING_FINISH + foot).color, planted ? GREEN : AMBER, 1e-6, `color ${foot}`);
    return planted;
  });
}

// Node 22 compiles wasm64 but has an older interface to its memory.
let memory64 = true;
try { new WebAssembly.Memory({address: 'i64', initial: 1n}); } catch { memory64 = false; }
const skip = target => target.startsWith('wasm64') && !memory64 && 'this Node lacks Memory64, use 26';

const targets = [['wasm32', 'debug'], ['wasm32', 'release'], ['wasm64', 'release']].map(([target, opt]) => {
  const file = join(dir, `${target}-${opt}.wasm`);
  try { execFileSync(kern, ['build', `--target=${target}`, `--opt=${opt}`, '-o', file], {cwd: dir, env: {...process.env, KERN_ROOT: root}, encoding: 'utf8'}); }
  catch (error) { throw Error(`kern build\n${error.stdout}${error.stderr}`, {cause: error.status}); }
  return [`${target} ${opt}`, () => play(readFileSync(file), {target})];
});
const each = (name, body) => { for (const [target, open] of targets) test(`${name} (${target})`, {skip: skip(target)}, () => body(open)); };

each('nothing is written until a layer is shown', open => {
  const p = open();
  for (let i = 0; i < 20; i++) assert.deepEqual(p.step(0, i / 5), []);
  assert.deepEqual(p.overlays(), []);
});

each('bones follow the pose through the walk, pause and restart', open => {
  const p = open();
  for (let t = 0; t <= 12; t += 0.05) { p.step(SKELETON, t); checkBones(p); }
  assert.ok(p.joint(0)[2] < -4, 'the deer walked');
  p.step(SKELETON, 0);
  checkBones(p);
  assert.deepEqual(p.overlays(), [1910, 1911, 1912]);
});

each('the skeleton can stand apart from the body', open => {
  const p = open();
  p.step(ALL, 1, {fault: 8});
  checkBones(p, [0.5, 1.25, -0.75]);
  checkRings(p, z => -0.08 * z);
});

each('rings mark the prints on each ground', open => {
  const hill = z => {
    const eased = x => { const u = Math.min(Math.max(x / 1.2, 0), 1); return 1.2*u*u*u*(1 - u/2) + Math.max(x - 1.2, 0); };
    return 0.25 * (eased(-z - 1) - eased(-z - 3));
  };
  for (const [ground, height] of [[RAMP, z => -0.08*z], [DOWN, z => 0.3*z], [HILL, hill], [FLAT, () => 0]]) {
    const p = open(), seen = RINGS.map(() => new Set());
    for (let t = 0; t <= 12; t += 0.05) {
      p.step(CONTACTS, t, {ground});
      checkRings(p, height).forEach((planted, foot) => seen[foot].add(planted));
    }
    for (const states of seen) assert.equal(states.size, 2, 'every hoof lifts and lands');
  }
});

each('a hoof out of reach is red whether or not it is down', open => {
  const p = open();
  for (const t of [0, 0.2]) {
    p.step(CONTACTS, t, {fault: 2});
    near(p.registry.objects.get(RING_FINISH + 2).color, RED, 1e-6, 'color');
  }
  assert.equal(p.registry.objects.get(37).transform.scale[0], 1, 'the hoof was in the air');
});

each('the grid lies 3 mm above either slope', open => {
  for (const [ground, slope] of [[RAMP, 0.08], [DOWN, -0.3], [FLAT, 0]]) {
    const p = open();
    p.step(GRID, 0, {ground});
    const {vertices, stride} = p.registry.objects.get(1900);
    for (let i = 0; i < vertices.length; i += stride) {
      assert.ok(Math.abs(vertices[i+1] + slope * vertices[i+2] - 0.003) < 1e-5 && vertices[i+4] > 0.9);
    }
  }
});

each('any toggle order keeps IDs and memory, and a parked layer is silent', open => {
  const p = open();
  p.step(ALL, 0);
  const ids = p.overlays(), retained = p.registry.retainedBytes;
  assert.equal(ids.length, 15);
  assert.ok(Math.min(...ids) === 1900 && Math.max(...ids) === 1921);
  // Every pair of layer sets, both ways, and each held for a second frame.
  for (let from = 0; from < 8; from++) for (let to = 0; to < 8; to++) for (const bits of [from, to, to]) {
    const t = (8*from + to) / 6;
    p.step(bits, t);
    const nodes = [[SKELETON, [BONES]], [CONTACTS, RINGS], [GRID, [GRID_NODE]]];
    for (const [bit, list] of nodes) for (const id of list) {
      assert.equal(!!p.registry.objects.get(id).transform && p.parked(id), !(bits & bit), `${id} in ${bits}`);
    }
    if (bits & SKELETON) {
      const {transform} = p.registry.objects.get(BONES);
      if (transform) assert.deepEqual([transform.translation, transform.scale], [[0, 0, 0], [1, 1, 1]]);
      checkBones(p);
    }
    if (bits & CONTACTS) checkRings(p, z => -0.08 * z);
    const again = p.step(bits, t);
    assert.equal(again.length, (bits & SKELETON ? 1 : 0) + (bits & CONTACTS ? 8 : 0));
    assert.deepEqual(p.overlays(), ids);
    assert.equal(p.registry.retainedBytes, retained);
  }
});

each('a layer can first appear in any later frame', open => {
  for (const bits of [1, 2, 3, 4, 5, 6, 7]) {
    const p = open();
    p.step(0); p.step(0, 1); p.step(bits, 1); p.step(0, 1); p.step(ALL, 2);
    checkBones(p);
    checkRings(p, z => -0.08 * z);
  }
});

each('bones of no length, straight up and straight down', open => {
  const p = open();
  p.step(SKELETON, 0, {fault: 3});
  const {matrices} = p.registry.objects.get(BONES);
  const axis = j => [...matrices.slice(16*(j-1) + 4, 16*(j-1) + 7)];
  near(axis(1), [0, 0.0001, 0], 1e-9, 'no length');
  near(axis(2), [0, 0.3, 0], 1e-7, 'up');
  near(axis(3), [0, -0.2, 0], 1e-7, 'down');
  near(axis(4), [0, -0.2, 0], 1e-7, 'nearly down');
});

each('bad input fails the step, and only in a layer that reads it', open => {
  const bad = [[4, SKELETON], [5, SKELETON], [6, SKELETON], [9, SKELETON], [7, CONTACTS]];
  for (const [fault, layer] of bad) {
    assert.throws(() => open().step(layer, 0, {fault}), /-3/, `fault ${fault}`);
    // A NaN joint also breaks the probe's own nodes.
    if (fault !== 5) open().step(ALL - layer, 0, {fault});
  }
  assert.throws(() => open().step(GRID, 0, {ground: HILL}), /-3/);
  open().step(SKELETON + CONTACTS, 0, {ground: HILL});
});

each('faces wind outwards and both direct backends draw them', open => {
  const p = open();
  p.step(ALL);
  for (const [id, triangles, closed] of [[1910, 8, true], [1913, 80, false]]) {
    const {vertices: v, indices, stride} = p.registry.objects.get(id);
    assert.equal(indices.length, triangles * 3);
    const edges = new Map();
    for (let i = 0; i < indices.length; i += 3) {
      const c = [...indices.slice(i, i + 3)].map(k => [...v.slice(k*stride, k*stride + 6)]);
      const face = cross(minus(c[1], c[0]).slice(0, 3), minus(c[2], c[0]).slice(0, 3));
      assert.ok(Math.hypot(...face) > 1e-7, 'no empty triangle');
      for (const q of c) assert.ok(dot(face, q.slice(3)) > 0.95 * Math.hypot(...face), `normal in ${id}`);
      const keys = c.map(q => q.slice(0, 3).map(x => x.toFixed(6)).join());
      keys.forEach((a, k) => edges.set(a + '|' + keys[(k + 1) % 3], 1));
    }
    const open = [...edges.keys()].filter(e => !edges.has(e.split('|').reverse().join('|')));
    assert.equal(open.length, closed ? 0 : 40, `open edges of ${id}`);
  }
  for (const backend of ['webgpu', 'webgl2']) {
    assert.equal(directFrame(p.registry, 1280, 720, backend).stats.triangles, 28*8 + 4*80 + 60);
  }
});
