// node test.mjs [materials.wasm]. Without a path, builds with $KERN or `kern`.
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {mkdtempSync, readFileSync, rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import test from 'node:test';
import {gunzipSync} from 'node:zlib';
import * as T from 'three/webgpu';
import {attribute, lights, mix, vec3} from 'three/tsl';
import {renderLibrary} from '../runtime.mjs';
import {applyMaterials, authorMaps, signatures} from './index.mjs';

const here = import.meta.dirname;
function compile() {
  const dir = mkdtempSync(join(tmpdir(), 'kern-materials-'));
  try {
    const out = join(dir, 'materials.wasm');
    execFileSync(process.env.KERN || 'kern', ['build', '--target=wasm32', '--opt=release', '-o', out], {cwd: here});
    return readFileSync(out);
  } finally { rmSync(dir, {recursive: true}); }
}
const bytes = process.argv[2] ? readFileSync(process.argv[2]) : compile();
const {instance} = await WebAssembly.instantiate(bytes, {
  env: {kern_trap(kind) { throw Error('Kern trap ' + kind); }},
});
const api = instance.exports;
const [STONE, BRICK, METAL, ROOF] = [0, 1, 2, 3];

test('every surveyed style has the intended finish', () => {
  const raw = gunzipSync(readFileSync(join(here, '../../des-moines/survey.gz')));
  const buf = raw.buffer.slice(raw.byteOffset, raw.byteOffset + raw.length);
  let offset = 0;
  const styles = new Set();
  for (const stride of [3, 6]) {
    const [vertices, indices] = new Uint32Array(buf, offset, 2);
    const packed = new Int16Array(buf, offset + 8, stride * vertices);
    offset += 8 + packed.byteLength + indices * 4;
    if (stride === 6) for (let i = 5; i < packed.length; i += 6) styles.add(packed[i] / 10);
  }
  const expected = new Map([[-1, ROOF], [0, ROOF], [1, STONE], [2, BRICK], [3, BRICK], [4, STONE], [5, METAL],
    [6, STONE], [7, STONE], [8, BRICK], [10, METAL], [13, METAL], [14, METAL], [15, STONE], [16, BRICK], [17, STONE], [18, BRICK]]);
  for (const style of styles) {
    assert.ok(style <= 40, `style ${style} exceeds the shader's table`);
    assert.equal(api.material_for_style(style), expected.get(style > 20 ? style - 20 : style), `style ${style}`);
  }
});

test('heights tile, stay in range and reject bad input', () => {
  for (let kind = 0; kind < 4; kind++) for (let i = 0; i < 200; i++) {
    const u = i * 0.618034 % 1, v = i * 0.414214 % 1;
    const h = api.material_height(kind, u, v);
    assert.ok(h >= 0 && h <= 1);
    assert.ok(Math.abs(api.material_height(kind, u + 1, v - 1) - h) < 1e-9);
    assert.ok(Math.abs(api.material_height(kind, 0, v) - api.material_height(kind, 1 - 1e-9, v)) < 1e-5);
  }
  for (const bad of [NaN, Infinity, -Infinity, 1e300]) assert.equal(api.material_height(0, bad, 0), -1);
  for (const kind of [-1, 4]) {
    assert.equal(api.material_height(kind, 0, 0), -1);
    assert.equal(api.material_tile(kind), -1);
  }
});

test('texels encode the slopes and saturate', () => {
  const s = api.material_slope(STONE);
  const channel = (du, dv, c) => (api.material_texel(STONE, 0.3, 0.4, du, dv, 0) >>> (8 * c)) & 255;
  assert.equal(channel(0, 0, 0), 128);
  assert.equal(channel(NaN, 0, 0), 128);
  assert.equal(channel(s, 0, 0), 1); // rising to the right leans left
  assert.equal(channel(-9, 0, 0), 255);
  assert.equal(channel(0, -s / 2, 1), 192);
  // 1 mm of rise over two texels of a 2.4 m tile.
  const rise = 0.001 / 0.004;
  assert.ok(Math.abs(api.material_gradient(STONE, 0, rise) - 0.001 * 256 / 4.8) < 1e-12);
});

test('distant roughness widens with lost relief', () => {
  const f = api.material_filtered_roughness;
  assert.equal(f(0.4, 0), 0.4);
  assert.equal(f(0.4, NaN), 0.4);
  assert.ok(Math.abs(f(0.5, 0.01) - (0.0625 + 0.02) ** 0.25) < 1e-12);
  assert.equal(f(0.9, 5), 1);
});

test('the typed library and the raw exports author the same maps', () => {
  const functions = Object.keys(api).filter((name) => name.startsWith('material_'));
  assert.deepEqual(functions.sort(), Object.keys(signatures).sort());
  const raw = authorMaps(api), typed = authorMaps(renderLibrary(bytes, signatures));
  assert.deepEqual(typed.finishes, raw.finishes);
  assert.ok(Buffer.from(typed.map.image.data).equals(Buffer.from(raw.map.image.data)));
});

test('maps vary, and no finish clips its normals', () => {
  const {map, finishes} = authorMaps(api);
  const {data, width, depth} = map.image;
  assert.deepEqual([width, depth, finishes.length], [256, 4, 4]);
  for (let kind = 0; kind < 4; kind++) {
    const layer = data.subarray(kind * 262144, (kind + 1) * 262144);
    for (let c = 0; c < 4; c++) {
      let sum = 0, square = 0, clipped = 0;
      for (let i = c; i < layer.length; i += 4) {
        const x = (layer[i] - 128) / 127;
        sum += x; square += x * x; clipped += Math.abs(x) >= 1;
      }
      const mean = sum / 65536, deviation = Math.sqrt(square / 65536 - mean * mean);
      assert.ok(deviation > 0.04, `kind ${kind} channel ${c} is flat: ${deviation}`);
      assert.ok(clipped < 655, `kind ${kind} channel ${c} clips ${clipped}`);
      if (c !== 2) assert.ok(Math.abs(mean) < 0.02, `kind ${kind} channel ${c} is biased: ${mean}`);
    }
    assert.ok(finishes[kind].far >= finishes[kind].roughness);
  }
  map.dispose();
});

function fakeCity() {
  const geometry = new T.BoxGeometry();
  geometry.setAttribute('facade', new T.BufferAttribute(new Float32Array(72).fill(3), 3));
  const buildings = new T.MeshStandardNodeMaterial(), copper = new T.MeshStandardNodeMaterial();
  buildings.colorNode = vec3(0.4);
  const glass = attribute('facade', 'vec3').x.fract();
  buildings.roughnessNode = mix(0.86, 0.215, glass);
  copper.colorNode = vec3(0.04, 0.13, 0.12);
  const wrapper = new T.Group(), survey = new T.Group();
  survey.add(new T.Mesh(geometry, new T.MeshStandardNodeMaterial()), new T.Mesh(geometry, buildings));
  wrapper.add(survey);
  const nodes = new Map([[2, wrapper], [43, new T.Mesh(new T.BoxGeometry(), copper)]]);
  return {buildings, copper, glass, scene: new T.Scene(), get: (id) => nodes.get(id)};
}

test('applyMaterials enhances in place, once, and frees its map', () => {
  const view = fakeCity();
  const before = view.get(43).material;
  const result = applyMaterials(view, api);
  assert.equal(view.get(43).material, before);
  for (const m of Object.values(result.materials)) {
    for (const key of ['colorNode', 'roughnessNode', 'metalnessNode', 'normalNode']) assert.ok(m[key]?.isNode, key);
  }
  const {colorNode} = before;
  assert.equal(applyMaterials(view, api), result);
  assert.equal(before.colorNode, colorNode);
  let freed = 0;
  result.map.addEventListener('dispose', () => freed++);
  result.materials.buildings.dispose();
  assert.equal(freed, 1);
  assert.throws(() => applyMaterials({get: () => undefined}, api), /run city\(\) first/);
});

// Generates WGSL source only, without a GPU. A browser still has to
// compile and draw it, and to check the WebGL 2 path.
test('both materials generate WGSL', () => {
  const view = fakeCity();
  const {materials} = applyMaterials(view, api);
  const canvas = {style: {}, addEventListener() {}, removeEventListener() {}, getContext: () => null};
  const renderer = new T.WebGPURenderer({canvas});
  // Normally created with the GPU device.
  renderer._bindings = {getSharedBindGroup: (group) => group};
  const camera = new T.PerspectiveCamera();
  for (const [name, mesh] of [['buildings', view.get(2).children[0].children[1]], ['copper', view.get(43)]]) {
    const builder = renderer.backend.createNodeBuilder(mesh, renderer);
    Object.assign(builder, {scene: view.scene, camera, material: materials[name],
      lightsNode: lights([new T.DirectionalLight()])});
    builder.build();
    assert.match(builder.fragmentShader, /texture_2d_array/, name);
    assert.ok((builder.fragmentShader.match(/textureSample/g) ?? []).length >= 2, name);
    // Without a light Three drops the nodes below as unused.
    for (const used of [/Roughness = /, /Metalness = /, /cameraViewMatrix/, /fwidth/]) assert.match(builder.fragmentShader, used, name);
    assert.doesNotMatch(builder.fragmentShader, /undefined|NaN/, name);
    // The style table must not become a ladder of nested branches.
    assert.doesNotMatch(builder.fragmentShader, /\n\t{6}if/, name);
    if (process.env.DUMP) console.log(builder.fragmentShader);
  }
});
