// node examples/web-graphics/render/lighting/test.mjs (set KERN to override compiler).
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {mkdtempSync, readFileSync, rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import test from 'node:test';
import * as T from 'three/webgpu';
import {pass, vec3} from 'three/tsl';
import {CascadedShadowNode, applyLighting, contactOcclusion, signatures} from './index.mjs';

const dir = mkdtempSync(join(tmpdir(), 'kern-lighting-'));
const wasm = join(dir, 'lighting.wasm');
let api;
try {
  execFileSync(process.env.KERN || 'kern', ['build', '--target=wasm32', '--opt=release', '-o', wasm], {
    cwd: import.meta.dirname,
    stdio: ['ignore', 'ignore', 'inherit'],
  });
  const module = new WebAssembly.Module(readFileSync(wasm));
  assert.deepEqual(
    WebAssembly.Module.imports(module).map((i) => i.name),
    ['kern_trap'],
  );
  api = new WebAssembly.Instance(module, {
    env: {
      kern_trap() {
        throw Error('Kern trap');
      },
    },
  }).exports;
} finally {
  rmSync(dir, {recursive: true});
}

function makeDesMoinesFixture({near = 0.26, far = 6800, fov = 50, aspect = 16 / 9} = {}) {
  const scene = new T.Scene();
  const camera = new T.PerspectiveCamera(fov, aspect, near, far);
  camera.position.set(-645, 14, 19);
  camera.lookAt(-500, 14, -20);
  camera.updateMatrixWorld();
  camera.updateProjectionMatrix();

  const sun = new T.DirectionalLight(0xffb97c, 2.5);
  sun.position.set(-0.535, 0.176, 0.826).normalize().multiplyScalar(3100);
  // Mirror film.mjs lighting() state before applyLighting runs.
  sun.castShadow = true;
  Object.assign(sun.shadow.camera, {
    left: -1880,
    right: 1880,
    top: 1450,
    bottom: -1450,
    near: 300,
    far: 5900,
  });
  sun.shadow.camera.updateProjectionMatrix();
  sun.shadow.mapSize.set(4096, 4096);
  sun.shadow.normalBias = 0.32;
  sun.shadow.bias = -0.00006;
  sun.shadow.autoUpdate = false;
  sun.shadow.needsUpdate = true;

  scene.add(sun);
  scene.add(sun.target);
  scene.add(camera);

  const objects = new Map([[7, sun]]);
  const view = {scene, camera, get: (id) => objects.get(id)};
  return {view, sun, camera, scene};
}

function makeRenderer(backend) {
  const isWebGL = backend === 'webgl2';
  return {
    coordinateSystem: isWebGL ? T.WebGLCoordinateSystem : T.WebGPUCoordinateSystem,
    reversedDepthBuffer: false,
    backend: isWebGL ? {isWebGLBackend: true, isWebGPUBackend: false} : {isWebGPUBackend: true, isWebGLBackend: false},
    shadowMap: {enabled: true, type: T.PCFShadowMap},
    _callDepth: 1,
  };
}

test('wasm module exposes every documented numeric signature', () => {
  for (const name of Object.keys(signatures)) {
    assert.equal(typeof api[name], 'function', `Missing export ${name}`);
  }
});

test('cascade splits match exact practical formula and stay strictly monotonic', () => {
  for (const [near, far, isWebGL] of [
    [0.26, 6800, 0],
    [0.72, 6800, 0],
    [0.26, 6800, 1],
    [10, 800, 0],
  ]) {
    const count = api.lighting_cascade_count(isWebGL);
    const maxFar = api.lighting_shadow_max_far(far, isWebGL);
    const lambda = api.lighting_cascade_lambda(isWebGL);
    const anchor = Math.min(Math.max(Math.max(near, 0.05), 4), maxFar * 0.25);

    let prev = 0;
    for (let i = 0; i < count; i++) {
      const b = api.lighting_cascade_break(i, count, near, maxFar, lambda);
      assert.ok(b > prev && b <= 1, `Non-monotonic break ${i}: ${b} <= ${prev}`);
      if (i === count - 1) {
        assert.equal(b, 1);
      } else {
        const p = (i + 1) / count;
        const logSplit = anchor * Math.pow(maxFar / anchor, p);
        const uniSplit = anchor + (maxFar - anchor) * p;
        const expected = (uniSplit + (logSplit - uniSplit) * lambda) / maxFar;
        assert.ok(Math.abs(b - expected) < 1e-10, `Split ${i}: got ${b}, expected ${expected}`);
      }
      prev = b;
    }
  }
});

test('resource budget is power-of-two and strictly cheaper than single 4096 map', () => {
  const baselineTexels = 4096 * 4096;
  for (const isWebGL of [0, 1]) {
    const count = api.lighting_cascade_count(isWebGL);
    let total = 0;
    for (let i = 0; i < count; i++) {
      const size = api.lighting_cascade_map_size(i, count, isWebGL);
      assert.equal(size & (size - 1), 0, `Non-power-of-two map size ${size}`);
      assert.ok(size >= 1024 && size <= 2048);
      total += size * size;
    }
    assert.ok(total < baselineTexels, `Total texels ${total} exceeded ${baselineTexels}`);
  }
  // WebGL 2 uses fewer cascades and smaller total budget than WebGPU.
  assert.ok(api.lighting_cascade_count(1) < api.lighting_cascade_count(0));
  assert.ok(api.lighting_shadow_max_far(6800, 1) < api.lighting_shadow_max_far(6800, 0));
});

test('texel snapping stabilizes sub-texel motion and handles degenerate inputs', () => {
  const texel = 0.065;
  const base = api.lighting_snap_texel(12.34, texel);
  assert.equal(api.lighting_snap_texel(base + texel * 0.25, texel), base);
  assert.equal(api.lighting_snap_texel(base + texel * 0.99, texel), base);
  assert.equal(api.lighting_snap_texel(base, texel), base);
  assert.equal(api.lighting_snap_texel(NaN, texel), 0);
  assert.equal(api.lighting_snap_texel(5.5, 0), 5.5);
});

test('applyLighting handles tree shadow layers, reflection sharing, tight depth, and WebGL2 fallback', () => {
  for (const backend of ['webgpu', 'webgl2']) {
    const {view, sun, camera, scene} = makeDesMoinesFixture();
    const renderer = makeRenderer(backend);
    const handle = applyLighting(view, renderer, api);

    assert.equal(handle.backend, backend);
    assert.equal(handle.cascades, backend === 'webgl2' ? 2 : 3);
    assert.ok(sun.shadow.shadowNode instanceof CascadedShadowNode);
    assert.equal(sun.shadow.autoUpdate, true);

    // Simulate cullForest running AFTER applyLighting:
    // main camera uses layer 2 (view), mirror uses layer 3, sun shadow uses layer 1 (source).
    camera.layers.set(0);
    camera.layers.enable(2);
    const virtualCamera = camera.clone();
    virtualCamera.layers.set(0);
    virtualCamera.layers.enable(3);
    // Give virtualCamera an oblique projection matrix to verify it is never bound.
    virtualCamera.projectionMatrix.elements[10] = -0.37;
    sun.shadow.camera.layers.set(0);
    sun.shadow.camera.layers.enable(1);

    // Intentionally initialize CSM with virtualCamera first (worst-case reflector compile order).
    handle.csm._init({camera: virtualCamera, renderer});
    assert.equal(handle.csm.camera, camera, 'CSM must bind primary camera, not reflector virtualCamera');

    handle.csm.updateBefore({frameId: 1, scene, camera, renderer});

    const isWebGL = backend === 'webgl2' ? 1 : 0;
    for (let i = 0; i < handle.cascades; i++) {
      const lwLight = handle.csm.lights[i];
      const lShadow = lwLight.shadow;
      const expectedSize = api.lighting_cascade_map_size(i, handle.cascades, isWebGL);
      assert.equal(lShadow.mapSize.width, expectedSize);
      assert.equal(lShadow.mapSize.height, expectedSize);
      assert.equal(lShadow.autoUpdate, true);
      assert.equal(lShadow.camera.layers.mask, sun.shadow.camera.layers.mask);
      assert.equal(lShadow.camera.layers.isEnabled(1), true, 'Cascade must see treeLayers.source');
      assert.equal(lShadow.camera.near, 1);
      assert.ok(lShadow.camera.far >= 260 && lShadow.camera.far < 5900);
      assert.ok(lShadow.normalBias >= 0.035 && lShadow.normalBias <= 0.85);
      assert.ok(lShadow.bias <= -0.00004 && lShadow.bias >= -0.0012);
    }
    // Cascade 0 normalBias must stay strictly tighter than the old 0.32 m single-map bias.
    assert.ok(handle.csm.lights[0].shadow.normalBias < (backend === 'webgpu' ? 0.12 : 0.28));

    // Verify nested reflection sharing in BOTH orders: each cascade renders ONCE per frameId.
    const node0 = handle.csm._shadowNodes[0];
    const mainFrame = {frameId: 10, scene, camera, renderer};
    const mirrorFrame = {frameId: 10, scene, camera: virtualCamera, renderer};
    assert.equal(node0.needsRefresh(mirrorFrame), true);
    node0._lastUpdate = {frameId: 10, callDepth: 2, sceneId: scene.id, layersMask: virtualCamera.layers.mask};
    assert.equal(node0.needsRefresh(mainFrame), false, 'Main pass must reuse cascade rendered in frame 10');

    const nextMain = {frameId: 11, scene, camera, renderer};
    const nextMirror = {frameId: 11, scene, camera: virtualCamera, renderer};
    assert.equal(node0.needsRefresh(nextMain), true);
    node0._lastUpdate = {frameId: 11, callDepth: 1, sceneId: scene.id, layersMask: camera.layers.mask};
    assert.equal(node0.needsRefresh(nextMirror), false, 'Reflection pass must reuse cascade rendered in frame 11');

    // Projection change automatically updates cascade frustums.
    const widthBefore = handle.csm.lights[0].shadow.camera.right;
    camera.aspect = 0.5;
    camera.fov = 70;
    camera.updateProjectionMatrix();
    handle.csm.updateBefore({frameId: 12, scene, camera, renderer});
    assert.notEqual(handle.csm.lights[0].shadow.camera.right, widthBefore);

    handle.dispose();
    assert.equal(sun.shadow.shadowNode, null);
  }
});

test('contactOcclusion builds a TSL scalar node configured by Kern exports', () => {
  const {scene, camera} = makeDesMoinesFixture();
  const scenePass = pass(scene, camera);
  const depth = scenePass.getTextureNode('depth');

  const occlusion = contactOcclusion(depth, camera, api);
  assert.equal(occlusion.isNode, true);
  assert.ok(occlusion.gtao);
  assert.equal(occlusion.gtao.radius.value, api.lighting_ao_param(0));
  assert.equal(occlusion.gtao.thickness.value, api.lighting_ao_param(1));
  assert.equal(occlusion.gtao.samples.value, Math.round(api.lighting_ao_param(2)));
  assert.equal(occlusion.gtao.scale.value, api.lighting_ao_param(3));
  assert.equal(occlusion.gtao.resolutionScale, api.lighting_ao_param(4));

  // Verify it composes directly into film.mjs's color.rgb.mul(occlusion) expression.
  const shaded = vec3(0.5, 0.6, 0.7).mul(occlusion);
  assert.equal(shaded.isNode, true);
  // Execute the Fn body to validate every TSL method call cleanly.
  const body = occlusion.shaderNode.jsFunc({
    renderer: {logarithmicDepthBuffer: false, reversedDepthBuffer: false, coordinateSystem: T.WebGPUCoordinateSystem},
    camera,
    scene,
    getSharedContext: () => ({}),
    context: {},
  });
  assert.equal(body.isNode, true);

  assert.throws(() => contactOcclusion(depth, camera, {}), /export missing/);
  assert.throws(() => contactOcclusion(null, camera, api), /depth node/);
  assert.throws(
    () => applyLighting({scene: new T.Scene(), camera, get: () => null}, makeRenderer('webgpu'), api),
    /DirectionalLight/,
  );
});
