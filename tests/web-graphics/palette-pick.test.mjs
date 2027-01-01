// Picking PAL1 skinned meshes. The registry and its golden frames are real.
// The reference is an ordinary mesh whose vertices were posed beforehand, and
// direct-pick.test.mjs holds ordinary meshes to the Three.js view.
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import test from 'node:test';
import {SceneRegistry} from '../../examples/web-graphics/scene-protocol.mjs';
import {pick} from '../../examples/web-graphics/direct/pick.mjs';
import {floats, frame, material, record, words} from './protocol-fixtures.mjs';

const golden = name => readFileSync(new URL('../../specs/skeletal-animation/palette/golden/' + name + '.bin', import.meta.url));
function pal(...records) {
  const bytes = frame(...records);
  bytes.writeUInt32LE(4, 4);
  return bytes;
}
function scene(...frames) {
  const registry = new SceneRegistry({profile: 'PAL1'});
  for (const f of frames) registry.stage(typeof f === 'string' ? golden(f) : f).commit();
  return registry;
}
const NONE = 0xffffffff;
const hit = id => ({id, instance: NONE}), miss = hit(0);
// The ray through a world point, for a camera that looks along -Z.
function through(snapshot, x, y, z = 0) {
  const {eye, fov} = snapshot.camera, h = Math.tan(fov/2)*(eye[2] - z);
  return pick(snapshot, 100, 100, (x - eye[0])/h, (y - eye[1])/h);
}

const IDENTITY = [1,0,0,0, 0,1,0,0, 0,0,1,0];
const shift = (x, y, z) => [1,0,0,x, 0,1,0,y, 0,0,1,z];
const camera = (eye = [0,0,5], target = [0,0,0], fov = 1, near = .125, far = 256) =>
  record(9, 1, floats(...eye, ...target, fov, near, far));
const group = (id, parent = 0) => record(1, id, words(parent));
const place = (id, translation, rotation = [0,0,0,1], scale = [1,1,1]) =>
  record(6, id, floats(...translation, ...rotation, ...scale));
const mesh = (id, geometry, parent) => record(4, id, words(parent, geometry, 3));
const geometry = (id, points, indices, op = 2) => record(op, id, words(points.length, indices.length),
  floats(...points.flatMap(p => [...p, 0,0,1, ...op > 2 ? [0,0] : [], ...op > 13 ? [1,0,0,1] : []])), words(...indices));
// Each influence is a list of [joint, weight] pairs in wire order.
function skin(id, geometry, joints, influences) {
  return record(18, id, words(geometry, influences.length, joints, 7, 0), ...influences.flatMap(pairs => {
    const lanes = [0,1,2,3].map(i => pairs[i] ?? [0,0]), names = Buffer.alloc(8);
    lanes.forEach(([joint], i) => names.writeUInt16LE(joint, 2*i));
    return [names, floats(...lanes.map(([, w]) => w))];
  }));
}
const palette = (id, owner, pose) => record(19, id, words(owner, pose.length, 7, 0), floats(...pose.flat()));
const repose = (id, pose) => record(21, id, words(pose.length), floats(...pose.flat()));
const leaf = (id, owner, skin, palette) => record(20, id, words(owner, skin, palette, 3));
// Posed positions as the weighted mean of each joint's own f32 result.
function bake(points, influences, pose) {
  const rows = pose.map(m => m.map(Math.fround));
  return points.map(p => [0,4,8].map(k => influences[points.indexOf(p)].reduce((sum, [j, w]) =>
    sum + w*(rows[j][k]*Math.fround(p[0]) + rows[j][k+1]*Math.fround(p[1]) + rows[j][k+2]*Math.fround(p[2]) + rows[j][k+3]), 0)));
}

test('lit probes: the pose leaves the bind box and an ancestor brings it back', () => {
  const registry = scene('lit');
  const probes = () => [through(registry, .4, .2), through(registry, 3.4, .2)];
  assert.deepEqual(probes(), [hit(12), hit(7)]);
  registry.stage(golden('lit-pose')).commit();
  assert.deepEqual(probes(), [hit(7), hit(12)]);
  registry.stage(golden('lit-parent')).commit();
  assert.deepEqual(probes(), [hit(12), hit(7)]);
});

test('actors share a skin but not a pose, through the whole golden sequence', () => {
  const registry = scene('setup');
  // The fixture's camera does not show all of actor 20. Step back.
  const wide = ({objects, camera}) => ({objects, camera: {...camera, eye: [2.5,0,12], target: [2.5,0,0]}});
  // One point only in the rest pose and one only in the moved pose, per actor.
  const probes = () => [0, 3].flatMap(x =>
    [[x + 1.5, .3], [x + .2, .8]].map(p => through(wide(registry), ...p).id));
  assert.deepEqual(probes(), [12,0, 22,0]);
  const old = {objects: registry.objects, camera: registry.camera}, next = registry.stage(golden('single'));
  assert.deepEqual(probes(), [12,0, 22,0]); // not committed yet
  assert.deepEqual(through(next.candidate, .2, .8), hit(12));
  next.commit();
  assert.deepEqual(probes(), [0,12, 22,0]);
  assert.deepEqual(through(old, 1.5, .3), hit(12)); // a retained snapshot keeps its pose
  registry.stage(golden('swap')).commit();
  assert.deepEqual(probes(), [12,0, 0,22]);
  registry.stage(golden('retire')).commit();
  assert.deepEqual(probes(), [0,0, 0,22]);
  registry.stage(golden('release')).commit();
  assert.deepEqual(probes(), [0,0, 0,0]);
});

test('parts on one palette tie, and the lowest ID wins', () => {
  const registry = scene('setup', 'share', 'single');
  assert.deepEqual(through(registry, .2, .8), hit(12));
  registry.stage(pal(record(11, 12))).commit();
  assert.deepEqual(through(registry, .2, .8), hit(31)); // it was there all along
  assert.deepEqual(through(registry, 1.5, .3), miss);
});

const square = [[-1,-1,0],[1,-1,0],[1,1,0],[-1,1,0]], faces = [0,1,2, 0,2,3];
const solo = (pose, lens = camera()) => scene(pal(lens, material, geometry(2, square, faces),
  skin(4, 2, pose.length, square.map(() => pose.map((_, j) => [j, 1/pose.length]))),
  group(10), palette(11, 10, pose), leaf(12, 10, 4, 11)));

test('front faces follow the posed winding', () => {
  const registry = solo([IDENTITY]), turned = [-1,0,0,0, 0,1,0,0, 0,0,-1,0];
  assert.deepEqual(through(registry, .3, .2), hit(12));
  registry.stage(pal(repose(11, [turned]))).commit();
  assert.deepEqual(through(registry, .3, .2), miss);
  registry.stage(pal(place(10, [0,0,0], [0,1,0,0]))).commit(); // the back of the back
  assert.deepEqual(through(registry, .3, .2), hit(12));
});

test('clip planes are inclusive at the posed depth, one f32 step outside is not', () => {
  const step = (x, n) => {
    const f = Float32Array.of(x);
    new Uint32Array(f.buffer)[0] += n;
    return f[0];
  };
  for (const [plane, inside] of [[.5, 1], [140, -1]]) for (const n of [-1, 0, 1]) {
    const registry = solo([shift(0, 0, -step(plane, n))], camera([0,0,0], [0,0,-1], 1, .5, 140));
    const expected = n === 0 || n === inside ? hit(12) : miss;
    for (const p of [[0,0], [.004,.003]]) assert.deepEqual(pick(registry, 100, 100, ...p), expected, `${plane} ${n}`);
  }
});

test('depth is that of the pose, against ordinary meshes in front and behind', () => {
  // Blend two translations: the square lands on z = 1.
  const registry = solo([shift(0,0,2), IDENTITY]);
  registry.stage(pal(group(20), place(20, [0,0,.5]), mesh(5, 2, 20))).commit();
  assert.deepEqual(through(registry, .3, .2), hit(12));
  registry.stage(pal(place(20, [0,0,1]))).commit();
  assert.deepEqual(through(registry, .3, .2), hit(5)); // a tie with a lower ID
  registry.stage(pal(place(20, [0,0,1.5]))).commit();
  assert.deepEqual(through(registry, .3, .2), hit(5));
  registry.stage(pal(repose(11, [shift(0,0,2), shift(0,0,2)]))).commit();
  assert.deepEqual(through(registry, .3, .2), hit(12));
});

test('random poses, influences and ancestors match ordinary meshes at the same depth', () => {
  let seed = 11, hits = 0;
  const random = (a, b) => {
    seed = (Math.imul(seed, 1664525) + 1013904223) >>> 0;
    return a + (b-a)*seed/2**32;
  };
  const three = (a, b) => [random(a,b), random(a,b), random(a,b)];
  const turn = () => {
    const q = [...three(-1,1), random(-1,1)], length = Math.hypot(...q);
    return q.map(x => x/length);
  };
  const rigid = () => {
    const [x,y,z,w] = turn(), [a,b,c] = three(-1,1);
    return [1-2*(y*y+z*z), 2*(x*y-z*w), 2*(x*z+y*w), a, 2*(x*y+z*w), 1-2*(x*x+z*z), 2*(y*z-x*w), b,
      2*(x*z-y*w), 2*(y*z+x*w), 1-2*(x*x+y*y), c];
  };
  const mixes = [[1], [.5,.5], [.75,.25], [.5,.25,.25], [.5,.25,.125,.125]], J = 6;
  const influence = () => {
    const joints = [0,1,2,3,4,5].sort(() => random(-1,1)), mix = mixes[Math.floor(random(0,5))];
    return mix.map((w, i) => [joints[i], w]).sort(([a,v], [b,w]) => w - v || a - b);
  };
  for (let n = 0; n < 60; n++) {
    // A large part and a small one, which then reuses the larger scratch space.
    const parts = [24, 3].map(count => {
      const points = Array.from({length: count}, () => three(-2,2));
      return {points, influences: points.map(influence),
        indices: Array.from({length: count === 3 ? 3 : 60}, (_, i) => count === 3 ? i : Math.floor(random(0,count)))};
    });
    const poses = [0,1].map(() => Array.from({length: J}, rigid)), op = [2,13,14][n%3];
    const common = [camera([random(-9,9), random(-9,9), random(4,9)], three(-1,1), random(.3,.6),
      n%3 ? .1 : random(4,8), n%4 ? 100 : random(8,12)), material,
      group(8), group(10, 8), group(20, 8), ...[8,10,20].map(id => place(id, three(-1,1), turn(), three(.4,1.5)))];
    const skinned = [], plain = [], low = [], high = [];
    parts.forEach(({points, influences, indices}, p) => {
      skinned.push(geometry(30+p, points, indices, op), skin(40+p, 30+p, J, influences));
    });
    poses.forEach((pose, a) => {
      const owner = 10*(a+1);
      skinned.push(palette(owner+1, owner, pose));
      parts.forEach(({points, influences, indices}, p) => {
        const id = owner+2+p, baked = geometry(100+id, bake(points, influences, pose), indices);
        skinned.push(leaf(id, owner, 40+p, owner+1));
        plain.push(baked, mesh(id, 100+id, owner));
        low.push(baked, mesh(200+id, 100+id, owner)); // higher IDs, so the skinned mesh wins a tie
        high.push(record(11, id), leaf(300+id, owner, 40+p, owner+1)); // and now it loses
      });
    });
    const posed = scene(pal(...common, ...skinned)), reference = new SceneRegistry();
    reference.stage(frame(...common, ...plain)).commit();
    const both = scene(pal(...common, ...skinned, ...low)), after = scene(pal(...common, ...skinned, ...low), pal(...high));
    for (let i = 0; i < 60; i++) {
      const ray = [150, 100, random(-1,1), random(-1,1)], expected = pick(reference, ...ray);
      assert.deepEqual(pick(posed, ...ray), expected, `scene ${n}, ray ${ray}`);
      // Winning with the lower ID and losing with the higher one means that
      // the two distances are the same double.
      assert.deepEqual(pick(both, ...ray), expected);
      assert.deepEqual(pick(after, ...ray), expected.id ? hit(200 + expected.id) : miss);
      if (expected.id) hits++;
    }
  }
  assert.ok(hits > 400 && hits < 3200, hits + ' hits');
});

test('weights within the sum tolerance still place a vertex exactly', () => {
  const far = shift(1000, 0, 0), weights = [.5, .499995];
  const registry = scene(pal(camera([1000,0,5], [1000,0,0]), material, geometry(2, square, faces),
    skin(4, 2, 2, square.map(() => weights.map((w, j) => [j, w]))),
    group(10), palette(11, 10, [far, far]), leaf(12, 10, 4, 11)));
  assert.deepEqual(through(registry, 1000.999, 0), hit(12)); // 5 mm short without the division
  assert.deepEqual(through(registry, 1001.001, 0), miss);
});
