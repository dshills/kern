// node examples/web-graphics/render/volume/test.mjs (set KERN to override compiler).
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {mkdtempSync, readFileSync, rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join, resolve} from 'node:path';
import test from 'node:test';
import * as T from 'three/webgpu';
import {renderLibrary} from '../runtime.mjs';
import {densityLUT, signatures, volumePolicy} from './policy.mjs';

const kern = process.env.KERN ? resolve(process.env.KERN) : 'kern';
const dir = mkdtempSync(join(tmpdir(), 'kern-volume-'));
let api;
try {
  const wasm = join(dir, 'volume.wasm');
  execFileSync(kern, ['build', '--target=wasm32', '--opt=release', '-o', wasm], {
    cwd: import.meta.dirname,
    stdio: ['ignore', 'ignore', 'inherit'],
  });
  api = renderLibrary(readFileSync(wasm), signatures);
} finally {
  rmSync(dir, {recursive: true});
}
const density = (x, z) => api.volume_river_density(x, z);

test('mist follows the water of the surveyed terrain', () => {
  // [z, west, east]: gaps in the terrain of ../../des-moines/survey.gz.
  for (const [z, west, east] of [
    [-596, 64, 200], [-356, 80, 200], [-116, 136, 256], [4, 160, 296],
    [244, 232, 368], [484, 296, 432], [604, 328, 480],
  ]) {
    const middle = (west + east) / 2;
    assert.ok(density(middle, z) > 0.2, `water at z=${z}: ${density(middle, z)}`);
    for (const x of [west - 140, east + 140, -1500]) assert.equal(density(x, z), 0, `land at ${x},${z}`);
  }
});

test('density is normalized and clear at and beyond the box', () => {
  for (let z = -640; z <= 640; z += 16) {
    for (let x = -1536; x <= 512; x += 16) {
      const d = density(x, z);
      assert.ok(d >= 0 && d <= 1, `${x},${z}: ${d}`);
    }
  }
  for (const [x, z] of [[140, -640], [400, 640], [140, -700], [513, 500], [-1537, 0], [NaN, 0], [160, NaN]]) {
    assert.equal(density(x, z), 0, `${x},${z}`);
  }
});

test('lookup texture has x along width and z along height', () => {
  const map = densityLUT(api);
  const {data, width, height} = map.image;
  assert.deepEqual([width, height], [256, 160]);
  assert.equal(map.format, T.RedFormat);
  assert.equal(map.type, T.HalfFloatType);
  assert.equal(map.magFilter, T.LinearFilter);
  assert.equal(map.minFilter, T.LinearFilter);
  for (const [i, j] of [[212, 80], [206, 40], [10, 10]]) {
    const expected = density(-1536 + (i + 0.5) * 8, -640 + (j + 0.5) * 8);
    assert.ok(Math.abs(T.DataUtils.fromHalfFloat(data[j * width + i]) - expected) < 1e-3);
  }
  assert.ok(data[80 * width + 220] > 0, 'channel texel is misty');
});

test('policy values', () => {
  assert.deepEqual(volumePolicy(api), {falloff: 48, extinction: 0.000175, riverGain: 1.35});
});
