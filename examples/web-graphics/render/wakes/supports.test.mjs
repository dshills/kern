import assert from 'node:assert/strict';
import test from 'node:test';
import * as T from 'three/webgpu';
import {bakeWakes} from './index.mjs';
import {collectPiers, supportFootprint} from './supports.mjs';

const geometry = new T.BoxGeometry(1, 1, 1);
const material = new T.MeshBasicMaterial();
const flat = () => 0;

function box(position, scale, Mesh = T.Mesh) {
  const mesh = new Mesh(geometry, material, 1);
  mesh.position.set(...position);
  mesh.scale.set(...scale);
  return mesh;
}

function near(actual, expected) {
  for (const [key, value] of Object.entries(expected))
    assert.ok(Math.abs(actual[key] - value) < 1e-5, `${key}: ${actual[key]} != ${value}`);
}

test('composes ancestor, group, mesh and instance transforms', () => {
  const root = new T.Group();
  root.position.set(100, 2, -50);
  const group = new T.Group();
  group.rotation.y = Math.PI / 2;
  root.add(group);
  const mesh = new T.InstancedMesh(geometry, material, 3);
  mesh.position.x = 1;
  for (const [i, x] of [0, 10, 20].entries())
    mesh.setMatrixAt(i, new T.Matrix4().makeScale(3, 10, 8).setPosition(x, 0, 0));
  mesh.count = 2;
  group.add(mesh);
  const seen = [];
  const piers = collectPiers(new Set([group]), geometry, material, (x, z) => {
    seen.push([x, z]);
    return 0;
  });
  assert.equal(piers.length, 2, 'instances past count are ignored');
  near(piers[0], {x: 100, z: -51, width: 3, length: 8, yaw: Math.PI / 2});
  near(piers[1], {x: 100, z: -61});
  near({x: seen[1][0], z: seen[1][1]}, {x: 100, z: -61});
  const bake = bakeWakes(piers);
  assert.equal(bake.pierCount, 2);
  bake.dispose();
});

test('excludes other meshes, boxes off the water, tilted and hidden ones', () => {
  const group = new T.Group();
  const other = box([0, 0, 0], [1, 4, 1]);
  other.material = new T.MeshBasicMaterial();
  const otherShape = box([0, 0, 0], [1, 4, 1]);
  otherShape.geometry = new T.BoxGeometry(1, 1, 1);
  const tilted = box([0, 0, 0], [1, 4, 1]);
  tilted.rotation.z = 0.2;
  group.add(
    other, otherShape, tilted,
    box([0, 5, 0], [1, 4, 1]), // deck above the water
    box([0, -5, 0], [1, 4, 1]), // footing below it
    box([0, 0, 0], [0, 4, 1]), // zero-scaled
  );
  assert.deepEqual(collectPiers([group], geometry, material, flat), []);
});

test('water level, clearance, recursion and instancedOnly', () => {
  const group = new T.Group();
  const child = new T.Group();
  child.add(box([7, 0, 0], [1, 4, 1]));
  group.add(box([0, 0, 0], [1, 4, 1]), child);
  const count = (water, options) =>
    collectPiers([group], geometry, material, water, options).length;
  assert.equal(count(flat), 2);
  assert.equal(count(flat, {recursive: false}), 1);
  assert.equal(count(flat, {instancedOnly: true}), 0);
  assert.equal(count(flat, {clearance: 2}), 2, 'top exactly at the clearance');
  assert.equal(count(flat, {clearance: 2.1}), 0);
  assert.equal(count(x => (x > 1 ? 10 : 0)), 1);
  assert.equal(count(() => NaN), 0);
});

test('uses the bounds of the geometry', () => {
  const bounds = new T.Box3(new T.Vector3(-1, 0, 0), new T.Vector3(1, 6, 4));
  const matrix = new T.Matrix4().makeRotationY(Math.PI / 2).setPosition(5, -1, 0);
  near(supportFootprint(matrix, flat, {box: bounds}),
    {x: 7, z: 0, width: 2, length: 4, yaw: Math.PI / 2});
});
