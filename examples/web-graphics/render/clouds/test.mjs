// KERN=$PWD/dist/des-moines/kern node --test examples/web-graphics/render/clouds/test.mjs
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {mkdtempSync, readFileSync, rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import test from 'node:test';
import {float, uniform, vec3} from 'three/tsl';
import * as T from 'three/webgpu';
import {renderLibrary} from '../runtime.mjs';
import {cloudLayers, cloudSky, disposeClouds, noiseTexture, signatures} from './index.mjs';

const dir = mkdtempSync(join(tmpdir(), 'kern-clouds-'));
const wasm = join(dir, 'clouds.wasm');
let bytes;
try {
  execFileSync(process.env.KERN || 'kern', ['build', '--target=wasm32', '--opt=release', '-o', wasm],
    {cwd: import.meta.dirname, stdio: ['ignore', 'ignore', 'inherit']});
  bytes = readFileSync(wasm);
} finally {
  rmSync(dir, {recursive: true});
}
const api = renderLibrary(bytes, signatures);

test('the library imports only the trap hook', () => {
  const imports = WebAssembly.Module.imports(new WebAssembly.Module(bytes));
  assert.deepEqual(imports.map((i) => i.name), ['kern_trap']);
});

test('decks are ordered, physical and drift', () => {
  const layers = cloudLayers(api);
  for (const [i, l] of layers.entries()) {
    if (i) assert.ok(l.altitude > layers[i - 1].altitude + layers[i - 1].thickness);
    assert.ok(l.thickness > 0 && l.tile > 0 && l.soft > 0 && l.extinction > 0);
    assert.ok(l.threshold > 0 && l.threshold < 1 && l.opacity > 0 && l.opacity <= 1);
    assert.ok(Math.hypot(l.windX, l.windZ) > 0);
  }
});

test('sunlight whitens with height and vanishes after sunset', () => {
  const rgb = (y) => [0, 1, 2].map((c) => api.cloud_sunlight(y, c));
  assert.deepEqual(rgb(-0.2), [0, 0, 0]);
  const evening = rgb(0.176), noon = rgb(0.9);
  assert.ok(evening[0] > evening[1] && evening[1] > evening[2]);
  assert.ok(noon[2] / noon[0] > evening[2] / evening[0]);
});

test('noise is deterministic, tiles without seams and has contrast', () => {
  const size = api.cloud_noise_size();
  const map = noiseTexture(api);
  const {data} = map.image;
  assert.equal(data.length, size * size * 4);
  assert.equal(noiseTexture(api), map);
  assert.equal(api.cloud_noise(size + 3, 7, 0), api.cloud_noise(3, 7, 0));
  const texel = (x, y, c) => data[(y * size + x) * 4 + c];
  for (let c = 0; c < 4; c++) {
    let inner = 0, seam = 0, low = 255, high = 0;
    for (let k = 0; k < size; k++) {
      for (let i = 0; i < size - 1; i++)
        inner = Math.max(inner, Math.abs(texel(i + 1, k, c) - texel(i, k, c)), Math.abs(texel(k, i + 1, c) - texel(k, i, c)));
      seam = Math.max(seam, Math.abs(texel(0, k, c) - texel(size - 1, k, c)), Math.abs(texel(k, 0, c) - texel(k, size - 1, c)));
      for (let i = 0; i < size; i++) { low = Math.min(low, texel(i, k, c)); high = Math.max(high, texel(i, k, c)); }
    }
    assert.ok(seam <= inner, `seam ${seam} > ${inner} in channel ${c}`);
    assert.ok(high - low > 100, `flat channel ${c}`);
  }
  // Each deck is broken cloud: neither clear sky nor overcast.
  for (const [i, layer] of cloudLayers(api).entries()) {
    const channel = i === 2 ? 3 : 0;
    let covered = 0;
    for (let y = 0; y < size; y++) for (let x = 0; x < size; x++)
      covered += texel(x, y, channel) / 255 > layer.threshold;
    const cover = covered / size ** 2;
    console.log(`deck ${i} cover ${cover.toFixed(2)}`);
    assert.ok(cover > 0.1 && cover < 0.75, `deck ${i} cover ${cover}`);
  }
});

test('cloudSky returns a vec3 node over uniform inputs', () => {
  const node = cloudSky(api, uniform(new T.Vector3(0.3, 0.4, 0.5)), uniform(new T.Vector3(-0.5, 0.2, 0.8)),
    uniform(0), vec3(0.3, 0.45, 0.7));
  assert.ok(node.isNode);
  assert.ok(cloudSky(api, vec3(0, 1, 0), vec3(0, 1, 0), float(1e6), vec3(0)).isNode);
  const map = noiseTexture(api);
  disposeClouds(api);
  assert.notEqual(noiseTexture(api), map);
});
