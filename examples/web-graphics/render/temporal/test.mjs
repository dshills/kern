// node examples/web-graphics/render/temporal/test.mjs (set KERN to override compiler).
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {mkdtempSync, readFileSync, rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join, resolve} from 'node:path';
import test from 'node:test';
import {renderLibrary} from '../runtime.mjs';
import {discontinuity, historyWeight, jitter, signatures} from './policy.mjs';

const kern = process.env.KERN ? resolve(process.env.KERN) : 'kern';
const dir = mkdtempSync(join(tmpdir(), 'kern-temporal-'));
let api;
try {
  const wasm = join(dir, 'temporal.wasm');
  execFileSync(kern, ['build', '--target=wasm32', '--opt=release', '-o', wasm], {
    cwd: import.meta.dirname,
    stdio: ['ignore', 'ignore', 'inherit'],
  });
  api = renderLibrary(readFileSync(wasm), signatures);
} finally {
  rmSync(dir, {recursive: true});
}

test('jitter is centred on reset, then cycles through eight Halton points', () => {
  assert.deepEqual(jitter(api, 0), [0, 0]);
  const expected = [
    [1 / 2, 1 / 3], [1 / 4, 2 / 3], [3 / 4, 1 / 9], [1 / 8, 4 / 9],
    [5 / 8, 7 / 9], [3 / 8, 2 / 9], [7 / 8, 5 / 9], [1 / 16, 8 / 9],
  ];
  expected.forEach(([x, y], i) => {
    for (const index of [i + 1, i + 9, i + 801]) {
      const [jx, jy] = jitter(api, index);
      assert.ok(Math.abs(jx - (x - 0.5)) < 1e-12, `x at ${index}: ${jx}`);
      assert.ok(Math.abs(jy - (y - 0.5)) < 1e-12, `y at ${index}: ${jy}`);
    }
  });
});

test('history weight rises from zero to the cap', () => {
  assert.equal(historyWeight(api, 0), 0);
  assert.equal(historyWeight(api, -1), 0);
  assert.equal(historyWeight(api, NaN), 0);
  assert.equal(historyWeight(api, 1), 0.5);
  for (let age = 1; age < 12; age++) {
    assert.ok(historyWeight(api, age) >= historyWeight(api, age - 1));
  }
  assert.equal(historyWeight(api, 6), 0.85);
  assert.equal(historyWeight(api, Infinity), 0.85);
});

test('discontinuity trips just past each limit', () => {
  const steady = [1 / 60, 0.5, 1, 0];
  const check = (at, value) => discontinuity(api, ...steady.with(at, value));
  assert.equal(discontinuity(api, ...steady), false);
  for (const [at, kept, dropped] of [
    [0, [0, 0.12], [-0.001, 0.121, NaN]],
    [1, [35], [35.01, Infinity, NaN]],
    [2, [-1, 0.985, -0.985], [0.984, -0.984, 0, NaN]],
    [3, [4, -4], [4.01, -4.01, NaN]],
  ]) {
    for (const value of kept) assert.equal(check(at, value), false, `arg ${at} = ${value}`);
    for (const value of dropped) assert.equal(check(at, value), true, `arg ${at} = ${value}`);
  }
});
