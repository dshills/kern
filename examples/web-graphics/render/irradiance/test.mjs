// node test.mjs [irradiance.wasm]. Without a path, builds with $KERN or `kern`.
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {mkdtempSync, readFileSync, rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import test from 'node:test';
import {renderLibrary} from '../runtime.mjs';
import {bakeIrradiance, signatures} from './index.mjs';

function compile() {
  const dir = mkdtempSync(join(tmpdir(), 'kern-irradiance-'));
  try {
    const out = join(dir, 'irradiance.wasm');
    execFileSync(process.env.KERN || 'kern', ['build', '--target=wasm32', '--opt=release', '-o', out], {cwd: import.meta.dirname});
    return readFileSync(out);
  } finally { rmSync(dir, {recursive: true}); }
}
const api = renderLibrary(process.argv[2] ? readFileSync(process.argv[2]) : compile(), signatures);
const near = (a, b, e = 1e-6) => assert.ok(Math.abs(a - b) < e, `${a} != ${b}`);
const grid = {nx: 1, nz: 1, step: 4, x0: 0, z0: 0};
const street = (hit) => new Float32Array(Array.from({length: 8}, (_, j) => hit(j)).flat());
const open = () => [0, 0, 0, 0, 0];

test('wall share matches the analytic integral', () => {
  for (const t of [1e-3, 0.2, 0.414, 0.5, 1, 1.0001, 3, 100, 1e6]) {
    const a = Math.atan(t);
    near(api.irradiance_wall_share(1, t), 2 / Math.PI * (a + Math.sin(a) * Math.cos(a)), 1e-9);
  }
  for (const [d, h] of [[0, 10], [-1, 10], [5, 0], [5, -3], [NaN, 1], [1, NaN], [Infinity, 1]]) {
    assert.equal(api.irradiance_wall_share(d, h), 0);
  }
});

test('weights are the clipped cosine sectors and sum to 1', () => {
  let sum = 0;
  for (let m = 0; m < 8; m++) {
    let numeric = 0;
    for (let i = 0; i < 20000; i++) {
      const phi = m * Math.PI / 4 - Math.PI / 8 + (i + 0.5) / 20000 * Math.PI / 4;
      numeric += Math.max(Math.cos(phi), 0) * Math.PI / 4 / 20000 / 2;
    }
    near(api.irradiance_weight(m), numeric);
    sum += api.irradiance_weight(m);
  }
  near(sum, 1, 1e-12);
});

test('open sky and white walls are unit white', () => {
  for (const hit of [open, () => [2, 40, 1, 1, 1]]) {
    const out = bakeIrradiance(api, grid, street(hit));
    assert.ok(out instanceof Float32Array);
    assert.equal(out.length, 24);
    for (const v of out) near(v, 1);
  }
});

test('one red wall bleeds toward the surfaces facing it', () => {
  const out = bakeIrradiance(api, grid, street((j) => j === 2 ? [5, 30, 0.8, 0.1, 0.1] : open()));
  const rgb = (k) => [...out.subarray(k * 3, k * 3 + 3)];
  assert.ok(rgb(2)[0] > rgb(2)[1]);
  assert.ok(1 - rgb(2)[1] > 1 - rgb(0)[1], 'the facing surface loses the most sky');
  near(rgb(1)[1], rgb(3)[1]);
  for (const v of rgb(6)) near(v, 1);
});

test('a wall facing the sun bounces more than a shaded one', () => {
  const walls = street(() => [5, 30, 0.5, 0.5, 0.5]);
  const out = bakeIrradiance(api, {...grid, sun: {x: 1, y: 1, z: 0}}, walls);
  // Direction 4 looks at the wall in -x, whose normal is +x.
  assert.ok(out[4 * 3] > out[0]);
  const night = bakeIrradiance(api, {...grid, sun: {x: 1, y: -1, z: 0}}, walls);
  assert.deepEqual(night, bakeIrradiance(api, grid, walls));
});

test('cells are independent and heights are measured from the ground', () => {
  const a = street(() => [5, 30, 0.4, 0.4, 0.4]), b = street(open);
  const two = bakeIrradiance(api, {...grid, nx: 2}, new Float32Array([...a, ...b]));
  assert.deepEqual(two.subarray(0, 24), bakeIrradiance(api, grid, a));
  assert.deepEqual(two.subarray(24), bakeIrradiance(api, grid, b));
  const raised = street(() => [5, 130, 0.4, 0.4, 0.4]);
  assert.deepEqual(bakeIrradiance(api, {...grid, ground: 100}, raised), bakeIrradiance(api, grid, a));
  assert.throws(() => bakeIrradiance(api, grid, new Float32Array(32)), RangeError);
});
