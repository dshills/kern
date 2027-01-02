// node examples/web-graphics/render/reflections/test.mjs (set KERN to override compiler).
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {mkdtempSync, readFileSync, rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import test from 'node:test';
import {renderLibrary} from '../runtime.mjs';
import {bakeReflections, signatures} from './index.mjs';

const dir = mkdtempSync(join(tmpdir(), 'kern-reflections-'));
const wasm = join(dir, 'reflections.wasm');
let api;
try {
  execFileSync(process.env.KERN || 'kern', ['build', '--target=wasm32', '--opt=release', '-o', wasm],
    {cwd: import.meta.dirname, stdio: ['ignore', 'ignore', 'inherit']});
  api = renderLibrary(readFileSync(wasm), signatures);
} finally {
  rmSync(dir, {recursive: true});
}

const grid = {nx: 5, nz: 5, step: 10, x0: -20, z0: -20};
const empty = () => new Float32Array(5 * 5 * 8 * 5);
const put = (samples, ix, iz, k, ...values) => samples.set(values, ((iz * 5 + ix) * 8 + k) * 5);

test('misses bake to zero and bad lengths are rejected', () => {
  const out = bakeReflections(api, grid, empty());
  assert.equal(out.length, 5 * 5 * 8 * 4);
  assert.ok(out.every((v) => v === 0));
  assert.throws(() => bakeReflections(api, grid, new Float32Array(5)), /expected/);
});

test('sunward facades are warm and bright, others sky filled', () => {
  const samples = empty();
  // Ray 6 (-z) hits a wall facing +z, into the sun; ray 2 hits one facing away.
  for (const k of [6, 2]) put(samples, 2, 2, k, 10, 40, 0.5, 0.5, 0.5);
  const out = bakeReflections(api, grid, samples);
  const at = (k) => out.subarray((12 * 8 + k) * 4, (12 * 8 + k) * 4 + 4);
  const sunlit = at(6), shaded = at(2);
  assert.ok(sunlit[0] > shaded[0] && sunlit[0] > sunlit[2]);
  assert.ok(shaded[2] > shaded[0]);
  assert.equal(sunlit[3], 40);
});

test('a tower toward the sun shades the facade', () => {
  const samples = empty();
  put(samples, 2, 2, 6, 5, 40, 0.5, 0.5, 0.5);
  const open = bakeReflections(api, grid, samples);
  // The wall foot is still in cell (2, 2); block both sunward directions there.
  for (const k of [2, 3]) put(samples, 2, 2, k, 20, 200, 0.5, 0.5, 0.5);
  const blocked = bakeReflections(api, grid, samples);
  assert.ok(blocked[(12 * 8 + 6) * 4] < open[(12 * 8 + 6) * 4] * 0.5);
});

test('distance fades the wall into haze', () => {
  const near = api.reflections_radiance(2, 0, 0, 1, 0);
  const far = api.reflections_radiance(2, 20000, 0, 1, 0);
  assert.equal(near, 0);
  assert.ok(Math.abs(far - 0.56) < 0.005);
});
