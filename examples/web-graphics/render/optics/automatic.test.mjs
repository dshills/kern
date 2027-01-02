// node --test examples/web-graphics/render/optics/automatic.test.mjs
// Set KERN to override the compiler.
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {mkdtempSync, readFileSync, rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join, resolve} from 'node:path';
import {pathToFileURL} from 'node:url';
import test from 'node:test';
import {build} from 'esbuild';
import {kernModules} from '../build.mjs';
import {renderLibrary} from '../runtime.mjs';
import {OPTICS_PARAMS, cameraForward, exposureGain, toneResponse} from './index.mjs';
import {meter, signatures, tuning} from './metered.mjs';

const kern = process.env.KERN ? resolve(process.env.KERN) : 'kern';
const dir = mkdtempSync(join(tmpdir(), 'kern-optics-'));
let api, T, TSL, automaticResponse, cameraResponse;
try {
  const wasm = join(dir, 'optics.wasm');
  execFileSync(kern, ['build', '--target=wasm32', '--opt=release', '-o', wasm], {
    cwd: import.meta.dirname,
    stdio: ['ignore', 'ignore', 'inherit'],
  });
  api = renderLibrary(readFileSync(wasm), signatures);

  // Bundle the real entry, with one copy of Three.js shared by both responses.
  const out = join(dir, 'entry.mjs');
  await build({
    stdin: {
      contents: `export * as T from 'three/webgpu';
        export * as TSL from 'three/tsl';
        export {automaticResponse} from './automatic.mjs';
        export {cameraResponse} from './index.mjs';`,
      resolveDir: import.meta.dirname,
    },
    bundle: true, format: 'esm', platform: 'node', target: 'es2022', outfile: out,
    plugins: [kernModules(kern, dir)], logLevel: 'silent',
  });
  ({T, TSL, automaticResponse, cameraResponse} = await import(pathToFileURL(out)));
} finally {
  rmSync(dir, {recursive: true});
}

// Deterministic poses spread over the whole sphere, plus the two poles.
const directions = [[0, 1, 0], [0, -1, 0]];
for (let i = 0; i < 500; i++) {
  const y = 1 - (2 * i + 1) / 500, r = Math.sqrt(1 - y * y), a = i * 2.399963229728653;
  directions.push([r * Math.cos(a), y, r * Math.sin(a)]);
}
const sun = {x: -0.535, y: 0.176, z: 0.826};

test('Kern tuning is identical to OPTICS_PARAMS', () => {
  assert.deepEqual(tuning(api), {...OPTICS_PARAMS, lumaWeights: [...OPTICS_PARAMS.lumaWeights]});
  const count = Object.values(OPTICS_PARAMS).flat().length;
  assert.equal(api.optics_param(count), -1, 'Kern exports a value OPTICS_PARAMS lacks');
});

test('Kern exposure matches the JS reference', () => {
  for (const toward of [sun, {x: 0, y: 1, z: 0}, {x: 3100, y: 20, z: -5}]) {
    for (const f of directions) {
      const got = api.optics_gain(...f, toward.x, toward.y, toward.z);
      assert.ok(Math.abs(got - exposureGain(f, toward)) < 1e-13, `at ${f}: ${got}`);
    }
  }
  assert.equal(api.optics_gain(0, 0, 0, 0, 1, 0), 1);
  assert.equal(api.optics_gain(NaN, 0, 1, 0, 1, 0), 1);
  assert.equal(api.optics_gain(0, 0, 1, Infinity, 1, 0), 1);
});

test('Kern tone curve matches the JS reference', () => {
  for (const L of [-1, 0, 1e-6, 0.01, 0.04, 0.18, 0.28, 0.4, 1, 2, 14, 100, 1e4]) {
    assert.ok(Math.abs(api.optics_scale(L) - toneResponse(L).scale) < 1e-14, `at ${L}`);
  }
});

function compile(Builder, webgpu, node, camera) {
  const renderer = {
    contextNode: TSL.context(),
    debug: {diagnostics: {keywords: false}},
    lighting: {enabled: false},
    library: new T.StandardNodeLibrary(),
    backend: {
      isWebGPUBackend: webgpu, isWebGLBackend: !webgpu, hasFeature: () => false,
      getMaxAnisotropy: () => 1, utils: {getCurrentColorSpace: () => T.SRGBColorSpace},
    },
    toneMapping: T.NoToneMapping,
    outputColorSpace: T.SRGBColorSpace,
    shadowMap: {enabled: false},
    coordinateSystem: webgpu ? T.WebGPUCoordinateSystem : T.WebGLCoordinateSystem,
    getRenderTarget: () => null,
    getDrawingBufferSize: (v) => v.set(1, 1),
    getPixelRatio: () => 1,
    getMaxAnisotropy: () => 1,
    hasFeature: () => false,
    isCompatible: () => true,
  };
  renderer.nodes = {library: renderer.library};
  const mesh = new T.Mesh(new T.PlaneGeometry(2, 2), new T.MeshBasicNodeMaterial({colorNode: node}));
  const builder = new Builder(mesh, renderer, new T.Scene());
  builder.camera = camera;
  builder.build();
  return builder;
}

test('automaticResponse compiles for both backends and meters the live camera', () => {
  const camera = new T.PerspectiveCamera();
  const toward = new T.Vector3(sun.x, sun.y, sun.z);
  const color = TSL.uniform(new T.Vector3(0.5, 0.4, 0.3));
  const node = automaticResponse(color, camera, toward);
  for (const [Builder, webgpu] of [[T.WGSLNodeBuilder, true], [T.GLSLNodeBuilder, false]]) {
    const built = compile(Builder, webgpu, node, camera);
    assert.match(built.fragmentShader, /cameraGain/);
    const gain = built.updateNodes.find((n) => n.name === 'cameraGain');
    assert.ok(gain, 'the exposure uniform must be registered for render updates');
    for (const target of [[0, -50, -10], [0, 80, -10], [-53, 17, 82]]) {
      camera.lookAt(...target);
      camera.updateMatrixWorld();
      gain.update({});
      assert.equal(gain.value, meter(api, camera, toward));
      assert.ok(Math.abs(gain.value - exposureGain(cameraForward(camera), toward)) < 1e-13);
    }
    toward.negate();
    gain.update({});
    assert.equal(gain.value, meter(api, camera, toward));
    toward.negate();
  }
  assert.equal(compile(T.WGSLNodeBuilder, true, cameraResponse(color, camera, toward), camera)
    .updateNodes.some((n) => n.name === 'cameraGain'), false);
});

test('validates the same inputs as cameraResponse', () => {
  const camera = new T.PerspectiveCamera();
  const color = TSL.vec3(0.5), up = new T.Vector3(0, 1, 0);
  assert.throws(() => automaticResponse(null, camera, up), TypeError);
  assert.throws(() => automaticResponse(color, {}, up), TypeError);
  assert.throws(() => automaticResponse(color, camera, null), TypeError);
  assert.throws(() => automaticResponse(color, camera, new T.Vector3()), RangeError);
  assert.equal(automaticResponse(color, camera, {x: 0, y: 1, z: 0}).isNode, true);
});
