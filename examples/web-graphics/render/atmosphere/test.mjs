// node render/atmosphere/test.mjs, with KERN naming the compiler if needed.
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {mkdtempSync, readFileSync, rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import test from 'node:test';
import * as T from 'three/webgpu';
import {applyAtmosphere, calibrate, scatteringTables} from './index.mjs';

const dir = mkdtempSync(join(tmpdir(), 'kern-atmosphere-'));
const wasm = join(dir, 'atmosphere.wasm');
let api;
try {
  execFileSync(process.env.KERN || 'kern', ['build', '--target=wasm32', '--opt=release', '-o', wasm],
    {cwd: import.meta.dirname, stdio: ['ignore', 'ignore', 'inherit']});
  const module = new WebAssembly.Module(readFileSync(wasm));
  assert.deepEqual(WebAssembly.Module.imports(module).map((i) => i.name), ['kern_trap']);
  api = new WebAssembly.Instance(module, {env: {kern_trap() { throw Error('Kern trap'); }}}).exports;
} finally {
  rmSync(dir, {recursive: true});
}
const sunY = 0.176, altitude = 300, aerosol = 2.5;
const rgb = (f) => [0, 1, 2].map(f);

test('sunlight matches an independent fine integration', () => {
  const R = 6360e3, top = 6460e3;
  const air = [5.802e-6, 13.558e-6, 33.1e-6], ozone = [0.65e-6, 1.881e-6, 0.085e-6];
  for (const mu of [0.02, sunY, 1]) for (let c = 0; c < 3; c++) {
    const r = R + altitude, length = Math.sqrt(r * r * (mu * mu - 1) + top * top) - r * mu;
    let depth = 0;
    const n = 20000;
    for (let i = 0; i < n; i++) {
      const s = (length * (i + 0.5)) / n, h = Math.hypot(r + s * mu, s * Math.sqrt(1 - mu * mu)) - R;
      depth += (length / n) * (air[c] * Math.exp(-h / 8000) + aerosol * 4.44e-6 * Math.exp(-h / 1200)
        + ozone[c] * Math.max(0, 1 - Math.abs(h - 25000) / 15000));
    }
    assert.ok(Math.abs(api.atmosphere_sun(mu, altitude, aerosol, c) - Math.exp(-depth)) < 3e-3, `${mu} ${c}`);
  }
});

test('low sun is red, clear zenith blue, and night dark', () => {
  const sun = rgb((c) => api.atmosphere_sun(sunY, altitude, aerosol, c));
  assert.ok(sun[0] > sun[1] && sun[1] > sun[2]);
  const zenith = rgb((c) => api.atmosphere_scatter(1, 0.7, 0.7, altitude, 1, c, 0));
  assert.ok(zenith[2] > zenith[1] && zenith[1] > zenith[0]);
  assert.equal(api.atmosphere_sun(-0.2, altitude, aerosol, 0), 0);
  assert.equal(api.atmosphere_scatter(1, 0.7, 0.7, altitude, 0, 1, 1), 0);
});

test('haze meets its visibility and favours blue', () => {
  assert.ok(Math.abs(Math.exp(-14000 * api.atmosphere_haze(14000, 1)) - 0.02) < 1e-4);
  const haze = rgb((c) => api.atmosphere_haze(14000, c));
  assert.ok(haze[0] < haze[1] && haze[1] < haze[2]);
});

test('tables are finite, positive and smooth, with the horizon calibrated', () => {
  const setting = {sunY, altitude, aerosol};
  const {balance, exposure, light} = calibrate(api, {...setting, sunColor: [1, 0.727, 0.485], horizon: 0.57});
  light.forEach((t, c) => assert.ok(Math.abs(t * balance[c] - [1, 0.727, 0.485][c]) < 1e-12));
  const begin = performance.now();
  const {smooth, mie, width, height} = scatteringTables(api, {...setting, balance, exposure});
  const ms = performance.now() - begin;
  for (const data of [smooth, mie]) {
    assert.ok(data.every((x) => Number.isFinite(x) && x > 0 && x < 65504));
    for (let i = width * 4; i < data.length; i++)
      assert.ok(Math.abs(data[i] - data[i - width * 4]) < 0.25 * Math.max(...data), `step at ${i}`);
  }
  console.log(`tables ${ms.toFixed(0)} ms, horizon`, [0, 7, 15].map((i) => [...smooth.slice(i * 4, i * 4 + 3)].map((x) => +x.toFixed(2))));
  assert.equal(smooth.length, width * height * 4);
});

test('applyAtmosphere installs sky and haze, and rejects bad input', () => {
  const sun = new T.DirectionalLight(new T.Color(1, 0.727, 0.485));
  sun.position.set(-0.535, 0.176, 0.826).multiplyScalar(3100);
  const view = {scene: new T.Scene(), get: () => sun};
  const sky = new T.DataTexture(new Uint8Array(4), 1, 1);
  const result = applyAtmosphere(view, sky, api);
  assert.ok(view.scene.backgroundNode.isNode && view.scene.fogNode.isNode);
  assert.equal(Math.round(sun.position.length() / 100), 31);
  result.dispose();
  assert.throws(() => applyAtmosphere(view, sky, {}), /export missing/);
  sun.position.y = -1;
  assert.throws(() => applyAtmosphere(view, sky, api), /above the horizon/);
});
