// KERN=$PWD/dist/des-moines/kern node --test examples/web-graphics/render/weathering/test.mjs
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {mkdtempSync, readFileSync, rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import test from 'node:test';
import {float, normalWorldGeometry, positionWorld, uniform, vec3} from 'three/tsl';
import * as T from 'three/webgpu';
import {renderLibrary} from '../runtime.mjs';
import {signatures, weatheredConcrete, weatherMap} from './index.mjs';

const dir = mkdtempSync(join(tmpdir(), 'kern-weathering-'));
const wasm = join(dir, 'weathering.wasm');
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

test('the map tiles, is restrained and is baked once', () => {
  const size = api.weather_size();
  const map = weatherMap(api);
  const {data} = map.image;
  assert.equal(weatherMap(api), map);
  assert.equal(data.length, size * size * 4);
  assert.equal(api.weather_texel(size + 5, size + 9), api.weather_texel(5, 9));
  const texel = (x, y, c) => data[(y * size + x) * 4 + c];
  for (const [c, name] of ['streaks', 'cracks', 'mottle', 'rust'].entries()) {
    let inner = 0, seam = 0, sum = 0, high = 0, marked = 0;
    for (let k = 0; k < size; k++) {
      seam = Math.max(seam, Math.abs(texel(0, k, c) - texel(size - 1, k, c)), Math.abs(texel(k, 0, c) - texel(k, size - 1, c)));
      for (let i = 0; i < size; i++) {
        if (i) inner = Math.max(inner, Math.abs(texel(i, k, c) - texel(i - 1, k, c)), Math.abs(texel(k, i, c) - texel(k, i - 1, c)));
        const t = texel(i, k, c);
        sum += t; high = Math.max(high, t); marked += t > 64;
      }
    }
    const mean = sum / size ** 2 / 255, cover = marked / size ** 2;
    console.log(`${name}: mean ${mean.toFixed(3)}, cover ${cover.toFixed(3)}, seam ${seam}/${inner}`);
    assert.ok(seam <= inner, `${name} seam ${seam} > ${inner}`);
    assert.ok(high > 150, `${name} is flat`);
    if (name === 'cracks') assert.ok(cover > 0.002 && cover < 0.08, `cracks cover ${cover}`);
    if (name === 'rust') assert.ok(cover > 0.001 && cover < 0.04, `rust covers ${cover}`);
    if (name === 'streaks') assert.ok(cover > 0.08 && cover < 0.6, `streaks cover ${cover}`);
    if (name === 'mottle') assert.ok(mean > 0.4 && mean < 0.6, `mottle mean ${mean}`);
  }
  map.dispose();
  assert.notEqual(weatherMap(api), map);
});

// Generates shader source only, without a GPU.
test('weatheredConcrete generates WGSL', () => {
  const material = new T.MeshStandardNodeMaterial();
  material.colorNode = weatheredConcrete(weatherMap(api), vec3(0.4), positionWorld, normalWorldGeometry, uniform(2));
  assert.ok(weatheredConcrete(weatherMap(api), vec3(0.4), vec3(0), vec3(0, 1, 0), float(0)).isNode);
  const canvas = {style: {}, addEventListener() {}, removeEventListener() {}, getContext: () => null};
  const renderer = new T.WebGPURenderer({canvas});
  renderer._bindings = {getSharedBindGroup: (group) => group};
  const mesh = new T.Mesh(new T.BoxGeometry(), material);
  const builder = renderer.backend.createNodeBuilder(mesh, renderer);
  Object.assign(builder, {scene: new T.Scene(), camera: new T.PerspectiveCamera(), material});
  builder.build();
  assert.ok((builder.fragmentShader.match(/textureSample/g) ?? []).length >= 3);
  assert.match(builder.fragmentShader, /fwidth/);
  assert.doesNotMatch(builder.fragmentShader, /undefined|NaN/);
});
