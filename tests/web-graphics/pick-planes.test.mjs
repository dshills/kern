// The camera's near and far planes both belong to what the host can pick.
import test from 'node:test';
import assert from 'node:assert/strict';
import {createSceneView} from '../../examples/web-graphics/scene-view.mjs';

const f32 = Math.fround, NONE = 0xffffffff, AHEAD = [0, 0, -1], TILTED = [1, -0.7, -2.3];
const miss = {id: 0, instance: NONE};
const points = [];
for (let y = -12; y <= 12; y++) for (let x = -12; x <= 12; x++) points.push([x / 12.5 + 0.001, y / 12.5 + 0.002]);

// The f32 that is n steps from a positive x.
function step(x, n) {
  const f = Float32Array.of(x);
  new Uint32Array(f.buffer)[0] += n;
  return f[0];
}
const camera = (near, far, eye = [0, 0, 0], axis = AHEAD) =>
  ({op: 9, id: 1, eye, target: eye.map((e, i) => e + axis[i]), fov: 1.2, near, far});
const finish = {op: 3, id: 2, color: [1, 1, 1], roughness: 1, metalness: 0};
// A square across the view, its plane at z.
const square = (id, z, half, x = 0) => ({op: 2, id, indices: new Uint32Array([0, 1, 2, 0, 2, 3]),
  vertices: new Float32Array([[-1, -1], [1, -1], [1, 1], [-1, 1]].flatMap(([i, j]) => [x + i*half, j*half, z, 0, 0, 1]))});
const mesh = (id, geometry, parent = 0) => ({op: 4, id, parent, geometry, material: 2});

function show(...records) {
  const view = createSceneView();
  view.apply([finish, ...records]);
  view.camera.aspect = 1.6;
  view.camera.updateProjectionMatrix();
  return view;
}
function hits(view) {
  const n = points.filter(p => view.pick(...p).id).length;
  view.dispose();
  return n;
}

// Places a square at an exact depth in the camera's own axes.
function atDepth(depth, near, far, eye, axis) {
  const view = show(camera(near, far, eye, axis), {op: 1, id: 3, parent: 0}, square(4, -depth, 4*depth), mesh(5, 4, 3));
  view.get(3).position.copy(view.camera.position);
  view.get(3).quaternion.copy(view.camera.quaternion);
  return hits(view);
}

for (const [name, near, far, eye, axis] of [
  ['City Block Study lens', 0.5, 140],
  ['tilted camera', f32(0.1), 1000, [0, 0, 0], TILTED],
  ['tilted camera far from the origin', f32(0.1), 1000, [1e5, 2e5, -1e5], TILTED],
  ['tiny depths', f32(1e-20), f32(1e-10), [0, 0, 0], TILTED],
  ['tiny depths from a moved eye', f32(1e-6), f32(1e-3), [3, 4, 5], TILTED],
  ['subnormal depths', f32(1e-44), f32(1e-40), [0, 0, 0], TILTED],
]) test(`${name}: planes are inclusive, one f32 step outside is not`, () => {
  const count = depth => atDepth(depth, near, far, eye, axis);
  assert.deepEqual([-1, 0, 1].map(n => count(step(near, n))), [0, points.length, points.length], 'near');
  assert.deepEqual([-1, 0, 1].map(n => count(step(far, n))), [points.length, points.length, 0], 'far');
});

test('a vertex may step more finely than the plane, and still counts as outside', () => {
  // From this eye the near plane is at z = -2**-10. A step there is far less
  // than one of near, so rounding depths to f32 would let it in.
  const near = 0.75, far = 8, z = -(2**-10), eye = [0, 0, near + z];
  const count = z => hits(show(camera(near, far, eye), square(4, z, 4), mesh(5, 4)));
  const outside = -step(-z, -1);
  assert.equal(f32(eye[2] - outside), near);
  assert.deepEqual([count(outside), count(z)], [0, points.length]);
});

test('a surface at the eye is before even the smallest near plane', () => {
  for (const eye of [[0, 0, 0], [3, 4, 5]]) {
    assert.equal(hits(show(camera(f32(1e-44), 10, eye), square(4, eye[2], 20), mesh(5, 4))), 0);
  }
});

test('on a plane, the nearest hit and the lowest ID still win', () => {
  const view = show(camera(0.5, 140), square(3, -0.5, 2), square(4, -140, 500), square(6, step(0.5, -1) * -1, 2),
    mesh(9, 3), mesh(8, 3), mesh(7, 4), mesh(5, 6),
    {op: 5, id: 10, parent: 0, geometry: 3, material: 2, matrices: new Float32Array([0, 1].flatMap(() =>
      [1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1]))});
  const all = want => points.forEach(p => assert.deepEqual(view.pick(...p), want, `at ${p}`));
  all({id: 8, instance: NONE}); // 5 is cut, 9 and 10 tie
  view.apply([{op: 11, id: 8}, {op: 11, id: 9}]);
  all({id: 10, instance: 0});
  view.apply([{op: 11, id: 10}]);
  all({id: 7, instance: NONE});
  view.apply([{op: 11, id: 7}]);
  all(miss);
  view.dispose();
});

test('near the precision floor, keep the strict near limit for a moved eye', () => {
  const near = f32(1e-8);
  assert.equal(atDepth(step(near, -1), near, 1, [3, 4, 5], TILTED), 0);
});
