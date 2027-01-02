import assert from 'node:assert/strict';
import test from 'node:test';
import {BufferGeometry, Float32BufferAttribute} from 'three/webgpu';
import {packProbes, roofField} from './field.mjs';

test('roof samples respect slope, winding, overlap and clipping', () => {
  const geometry = new BufferGeometry();
  geometry.setAttribute('position', new Float32BufferAttribute([
    -1, 4, 0, 1, 8, 0, 0, 6, 2,
    0, 9, 0, 1, 9, 0, 0, 9, 1,
    1, 0, 0, 1, 50, 0, 1, 50, 1,
  ], 3));
  const grid = {nx: 3, nz: 3, x0: 0, z0: 0, step: 1};
  for (const order of [[3, 4, 5, 0, 2, 1], [0, 1, 2, 3, 5, 4]]) {
    geometry.setIndex([...order, 6, 7, 8]);
    const field = roofField(grid, geometry, i => i >= 3 ? [1, 0, 0] : [0, 1, 0]);
    assert.deepEqual([...field.filter((_, i) => i % 4 === 0)], [9, 9, 0, 9, 0, 0, 6, 0, 0]);
    assert.deepEqual([...field.slice(0, 4)], [9, 1, 0, 0]);
    assert.deepEqual([...field.slice(24, 28)], [6, 0, 1, 0]);
  }
  assert.throws(() => roofField({...grid, step: 0}, geometry), RangeError);
});

test('probe volume separates cells and wraps azimuth within each band', () => {
  const rays = new Float32Array(16 * 5);
  const diffuse = new Float32Array(16 * 3).fill(1);
  const wall = new Float32Array(16 * 4);
  rays[40] = 32;
  wall.set([0, 0.5, 1, 64], 32);
  const {bytes, hits} = packProbes({nx: 2, nz: 1}, rays, diffuse, wall);
  assert.equal(hits, 1);
  assert.equal(bytes.length, 144);
  assert.deepEqual([...bytes.slice(0, 8)], [127, 127, 127, 0, 127, 127, 127, 32]);
  assert.deepEqual([...bytes.slice(76, 80)], [0, 128, 255, 64]);
  for (const offset of [0, 72]) {
    assert.deepEqual(bytes.slice(offset, offset + 8), bytes.slice(offset + 64, offset + 72));
  }
});
