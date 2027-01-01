import test from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {createRequire} from 'node:module';
import {pathToFileURL} from 'node:url';
import {openLibrary} from '../../../examples/wasm64/host.mjs';
import {openScene} from '../../../examples/web-graphics/scene-session.mjs';
import {
  CLIP_BEHIND,
  CLIP_FAR,
  CLIP_IN_VIEWPORT,
  CLIP_INVALID,
  CLIP_NEAR,
  CLIP_VISIBLE,
  MATRIX_MAGIC,
  MATRIX_VERSION,
  NDC_WEBGL,
  NDC_WEBGPU,
  PROJ_MAGIC,
  PROJ_VERSION,
  cameraFromView,
  openProjector as attachProjector,
} from '../../../examples/web-graphics/orbital/projection.mjs';
import {plot} from '../../../examples/web-graphics/orbital/plot.mjs';
import * as diagnosticScene from '../../../examples/web-graphics/orbital/diagnostic/scene.mjs';
import {createRenderer as createDiagnosticWebGL} from '../../../examples/web-graphics/orbital/diagnostic/renderer.mjs';
import {createRenderer as createDiagnosticWebGPU} from '../../../examples/web-graphics/orbital/diagnostic/webgpu.mjs';

// Exercise the exact Three.js copy installed for the host, without a DOM or GPU.
const require = createRequire(new URL('../../../examples/web-graphics/package.json', import.meta.url));
const T = await import(pathToFileURL(require.resolve('three/webgpu')));

function loadWasm(target = 'wasm32') {
  const name = target === 'wasm32' ? 'orbital' : 'orbital64';
  return readFileSync(new URL('../../../dist/web-graphics/orbital/' + name + '.wasm', import.meta.url));
}

function openProjector(bytes, options) {
  const library = openLibrary(new WebAssembly.Module(bytes),
    {scene_step: ['usize', 'usize', 'usize', 'u32']}, options.target, {scene_step: 'i32'});
  return attachProjector(library, options);
}

function makeThreeCamera(spec, viewport, ndcMode = NDC_WEBGPU) {
  const aspect = spec.aspect > 0 ? spec.aspect : viewport.width / viewport.height;
  const zoom = spec.zoom > 0 ? spec.zoom : Math.min(1, aspect);
  const cam = new T.PerspectiveCamera(T.MathUtils.radToDeg(spec.fov), aspect, spec.near, spec.far);
  cam.coordinateSystem = ndcMode === NDC_WEBGL ? T.WebGLCoordinateSystem : T.WebGPUCoordinateSystem;
  cam.zoom = zoom;
  const up = spec.up ?? [0, 1, 0];
  cam.up.set(up[0], up[1], up[2]);
  cam.position.set(spec.eye[0], spec.eye[1], spec.eye[2]);
  const target = new T.Vector3(spec.target[0], spec.target[1], spec.target[2]);
  cam.lookAt(target);
  cam.updateMatrixWorld(true);
  cam.updateProjectionMatrix();
  return {camera: cam, target};
}

function threeProject(cam, viewport, point) {
  const pt = new T.Vector3(point[0], point[1], point[2]).project(cam);
  const minZ = cam.coordinateSystem === T.WebGLCoordinateSystem ? -1 : 0;
  const visible = Number.isFinite(pt.x) && Number.isFinite(pt.y) && Number.isFinite(pt.z)
    && pt.z >= minZ && pt.z <= 1;
  return {
    x: (pt.x + 1) * viewport.width / 2,
    y: (1 - pt.y) * viewport.height / 2,
    ndcX: pt.x,
    ndcY: pt.y,
    ndcZ: pt.z,
    visible,
  };
}

function assertClose(actual, expected, tol, label) {
  const diff = Math.abs(actual - expected);
  assert.ok(diff <= tol, `${label}: expected ${expected}, got ${actual} (diff ${diff} > ${tol})`);
}

test('orbital wasm preserves exact five scene protocol v3 exports and plot.mjs drops Three.js', () => {
  for (const target of ['wasm32', 'wasm64']) {
    const module = new WebAssembly.Module(loadWasm(target));
    const exports = WebAssembly.Module.exports(module);
    const names = exports.map(e => e.name).sort();
    assert.deepEqual(names, ['memory', 'scene_output_bytes', 'scene_state_bytes', 'scene_step', 'scene_version']);
  }
  const plotSource = readFileSync(new URL('../../../examples/web-graphics/orbital/plot.mjs', import.meta.url), 'utf8');
  assert.ok(!plotSource.includes('three'), 'plot.mjs must not import Three.js');
  assert.ok(!plotSource.includes('Vector3'), 'plot.mjs must not use Three.Vector3');
});

for (const target of ['wasm32', 'wasm64']) {
  test(`numerical parity against Three.Vector3.project across live Orbital flights (${target})`, () => {
    const bytes = loadWasm(target);
    const session = openScene(bytes, {target, profile: 'ORB1', createExtension: attachProjector});
    const projector = session.extension;
    const control = openScene(bytes, {target, profile: 'ORB1'});
    assert.equal(session.memoryBytes, control.memoryBytes + 65536);
    for (let tick = 0; tick < 4; ++tick) {
      const frame = {width: 800, height: 600, delta: 0.1, controls: {cmd: tick ? 0 : 3, jet: 0}};
      session.step(frame).commit();
      control.step(frame).commit();
      assert.deepEqual(session.summary, control.summary);
      projector.project({...session.registry.camera, up: [0, 1, 0]}, frame, [[0, 0, 0]]);
    }
    control.dispose();
    const viewports = [
      {width: 1440, height: 900, dpr: 2},
      {width: 2560, height: 1080, dpr: 1},
      {width: 800, height: 800, dpr: 1},
      {width: 390, height: 844, dpr: 2},
      {width: 1023, height: 617, dpr: 1.5},
    ];
    let checked = 0;
    try {
      for (const vp of viewports) {
        const backingW = Math.max(1, Math.floor(vp.width * vp.dpr));
        const backingH = Math.max(1, Math.floor(vp.height * vp.dpr));
        const aspect = backingW / backingH;
        const zoom = Math.min(1, aspect);
        for (const mission of [0, 1, 2, 3]) {
          session.step({width: backingW, height: backingH, delta: 0, controls: {cmd: 10 + mission, jet: 0}}).commit();
          // Advance a bit under auto-dock on mission 0/1/2 or coast on mission 3.
          const startCmd = mission === 3 ? 2 : 3;
          session.step({width: backingW, height: backingH, delta: 0.1, controls: {cmd: startCmd, jet: 0}}).commit();
          for (let step = 0; step < 8; step++) {
            session.step({width: backingW, height: backingH, delta: 0.1, controls: {cmd: 0, jet: 0}}).commit();
          }
          for (const camCmd of [5, 6, 7]) {
            session.step({width: backingW, height: backingH, delta: 0.1, controls: {cmd: camCmd, jet: 0}}).commit();
            const t = session.summary;
            const rec = session.registry.camera;
            const spec = {
              eye: rec.eye,
              target: rec.target,
              up: [0, 1, 0],
              fov: rec.fov,
              near: rec.near,
              far: rec.far,
              aspect,
              zoom,
            };
            const threeView = makeThreeCamera(spec, vp, NDC_WEBGPU);
            const points = [[t.x, t.y, t.z], [0, 0, 0]];
            for (let i = 0; i < 24; i++) {
              points.push([t.path[i * 3], t.path[i * 3 + 1], t.path[i * 3 + 2]]);
            }
            if (t.eta) points.push([t.hitX, t.hitY, 0]);

            const kern = projector.project(cameraFromView(threeView), vp, points, {ndcMode: NDC_WEBGPU});
            assert.equal(kern.length, points.length);
            for (let i = 0; i < points.length; i++) {
              const ref = threeProject(threeView.camera, vp, points[i]);
              assert.equal(kern[i].visible, ref.visible, `visibility mismatch m=${mission} cam=${camCmd} i=${i}`);
              if (ref.visible) {
                const pxTol = Math.max(2e-3, Math.max(Math.abs(ref.x), Math.abs(ref.y)) * 1e-5);
                assertClose(kern[i].x, ref.x, pxTol, `x m=${mission} cam=${camCmd} vp=${vp.width}x${vp.height} i=${i}`);
                assertClose(kern[i].y, ref.y, pxTol, `y m=${mission} cam=${camCmd} vp=${vp.width}x${vp.height} i=${i}`);
                assertClose(kern[i].ndcX, ref.ndcX, 1e-5, `ndcX i=${i}`);
                assertClose(kern[i].ndcY, ref.ndcY, 1e-5, `ndcY i=${i}`);
                assertClose(kern[i].ndcZ, ref.ndcZ, 1e-5, `ndcZ i=${i}`);
              }
              checked++;
            }
          }
        }
      }
      assert.ok(checked > 1000);
    } finally {
      session.dispose();
      assert.throws(() => projector.project({}, {}, []), /Disposed/);
    }
  });
}

test('FOV sweep (narrow to wide > pi/2), auto aspect/zoom, and WebGPU vs WebGL NDC parity', () => {
  const projector = openProjector(loadWasm('wasm32'), {target: 'wasm32', maxPoints: 32});
  const worldPoints = [
    [0, 0, 0],
    [1.5, -0.75, 2.0],
    [-4.2, 3.1, -6.0],
    [18.0, -9.5, -45.0],
    [0.01, -0.02, 8.5],
  ];
  try {
    const fovs = [0.02, 0.15, 0.5, 0.68, 0.9, Math.PI / 4, Math.PI / 2, 2.1, 2.75, 3.05];
    const viewports = [
      {width: 1440, height: 900},
      {width: 390, height: 844},
    ];
    for (const ndcMode of [NDC_WEBGPU, NDC_WEBGL]) {
      for (const vp of viewports) {
        for (const fov of fovs) {
          const spec = {
            eye: [3.2, 2.4, 12.0],
            target: [-0.5, 0.25, -4.0],
            up: [0, 1, 0],
            fov,
            near: 0.025,
            far: 2000,
            aspect: 0, // auto: vp.width / vp.height
            zoom: 0,   // auto: Math.min(1, aspect)
          };
          const {camera} = makeThreeCamera(spec, vp, ndcMode);
          const kern = projector.project(spec, vp, worldPoints, {ndcMode});
          for (let i = 0; i < worldPoints.length; i++) {
            const ref = threeProject(camera, vp, worldPoints[i]);
            assert.equal(kern[i].visible, ref.visible);
            assertClose(kern[i].x, ref.x, Math.max(2e-3, Math.abs(ref.x) * 1e-5), `fov=${fov} x`);
            assertClose(kern[i].y, ref.y, Math.max(2e-3, Math.abs(ref.y) * 1e-5), `fov=${fov} y`);
            assertClose(kern[i].ndcX, ref.ndcX, 1e-5, `fov=${fov} ndcX`);
            assertClose(kern[i].ndcY, ref.ndcY, 1e-5, `fov=${fov} ndcY`);
            assertClose(kern[i].ndcZ, ref.ndcZ, 1e-5, `fov=${fov} ndcZ mode=${ndcMode}`);
          }
        }
      }
    }
  } finally {
    projector.dispose();
  }
});

test('clipping semantics: behind, eye-plane, near, far, off-screen XY, non-finite, and degenerate lookAt', () => {
  const projector = openProjector(loadWasm('wasm32'), {target: 'wasm32', maxPoints: 32});
  const vp = {width: 1000, height: 500};
  const cam = {
    eye: [0, 0, 10],
    target: [0, 0, 0],
    up: [0, 1, 0],
    fov: Math.PI / 2,
    near: 1.0,
    far: 100.0,
    aspect: 2.0,
    zoom: 1.0,
  };
  try {
    const pts = [
      [0, 0, 0],          // center, depth = 10 -> visible & in viewport
      [0, 0, 9.0],        // exactly at near plane (depth = 1.0)
      [0, 0, -90.0],      // exactly at far plane (depth = 100.0)
      [0, 0, 9.5],        // near-clipped (depth = 0.5 < 1.0)
      [0, 0, -91.0],      // far-clipped (depth = 101.0 > 100.0)
      [0, 0, 10.0],       // exactly on eye plane (depth = 0)
      [0, 0, 15.0],       // behind camera (depth = -5)
      [50.0, 0, 0],       // in depth, far off-screen right (needed for edge chevron)
      [NaN, 0, 0],        // non-finite input point
    ];
    const res = projector.project(cam, vp, pts, {ndcMode: NDC_WEBGPU});
    assert.equal(res[0].flags, CLIP_VISIBLE | CLIP_IN_VIEWPORT);
    assertClose(res[0].x, 500, 1e-4, 'center x');
    assertClose(res[0].y, 250, 1e-4, 'center y');

    assert.equal(res[1].visible, true);
    assertClose(res[1].ndcZ, 0, 1e-6, 'near plane webgpu z');

    assert.equal(res[2].visible, true);
    assertClose(res[2].ndcZ, 1, 1e-6, 'far plane webgpu z');

    assert.equal(res[3].visible, false);
    assert.equal(res[3].flags, CLIP_NEAR);

    assert.equal(res[4].visible, false);
    assert.equal(res[4].flags, CLIP_FAR);

    assert.equal(res[5].visible, false);
    assert.equal(res[5].flags, CLIP_BEHIND);
    assert.ok(Number.isFinite(res[5].x) && Number.isFinite(res[5].ndcZ));

    assert.equal(res[6].visible, false);
    assert.equal(res[6].flags, CLIP_BEHIND);

    // Off-screen XY in front of camera remains visible (for Orbital port chevron) with inViewport=false.
    assert.equal(res[7].visible, true);
    assert.equal(res[7].inViewport, false);
    assert.equal(res[7].flags, CLIP_VISIBLE);
    const {camera} = makeThreeCamera(cam, vp, NDC_WEBGPU);
    const offRef = threeProject(camera, vp, pts[7]);
    assertClose(res[7].x, offRef.x, 1e-3, 'off-screen x');
    assertClose(res[7].y, offRef.y, 1e-3, 'off-screen y');

    assert.equal(res[8].visible, false);
    assert.equal(res[8].flags, CLIP_INVALID);

    // WebGL near plane is -1, far plane is +1.
    const resGL = projector.project(cam, vp, [[0, 0, 9.0], [0, 0, -90.0]], {ndcMode: NDC_WEBGL});
    assertClose(resGL[0].ndcZ, -1, 1e-6, 'near plane webgl z');
    assertClose(resGL[1].ndcZ, 1, 1e-6, 'far plane webgl z');

    // Empty point batch works cleanly.
    assert.deepEqual(projector.project(cam, vp, []), []);

    // Degenerate lookAt parity with Three.Matrix4.lookAt.
    const degenerates = [
      {...cam, eye: [0, 0, 0], target: [0, 10, 0], up: [0, 1, 0]},
      {...cam, eye: [0, 0, 0], target: [0, -10, 0], up: [0, 1, 0]},
      {...cam, eye: [0, 0, 0], target: [0, 0, 10], up: [0, 0, 1]},
      {...cam, eye: [1, 2, 3], target: [1, 2, 3], up: [0, 1, 0]},
    ];
    for (const dcam of degenerates) {
      const {camera: tcam} = makeThreeCamera(dcam, vp, NDC_WEBGPU);
      const probe = [dcam.eye[0] + 2, dcam.eye[1] + 5, dcam.eye[2] - 8];
      const [k] = projector.project(dcam, vp, [probe]);
      const r = threeProject(tcam, vp, probe);
      assert.equal(k.visible, r.visible);
      if (r.visible) {
        assertClose(k.x, r.x, Math.max(2e-3, Math.abs(r.x) * 1e-4), 'degenerate x');
        assertClose(k.y, r.y, Math.max(2e-3, Math.abs(r.y) * 1e-4), 'degenerate y');
      }
    }
  } finally {
    projector.dispose();
  }
});

test('malformed ORBP camera, viewport, header, and capacity inputs are rejected cleanly', () => {
  const bytes = loadWasm('wasm32');
  const projector = openProjector(bytes, {target: 'wasm32', maxPoints: 16});
  const goodCam = {eye: [0, 0, 10], target: [0, 0, 0], up: [0, 1, 0], fov: 0.9, near: 0.025, far: 2000, aspect: 1.6, zoom: 1};
  const goodVp = {width: 1440, height: 900};
  try {
    assert.throws(() => projector.project({...goodCam, fov: 0}, goodVp, [[0, 0, 0]]), /status -2/);
    assert.throws(() => projector.project({...goodCam, fov: Math.PI}, goodVp, [[0, 0, 0]]), /status -2/);
    assert.throws(() => projector.project({...goodCam, near: 0}, goodVp, [[0, 0, 0]]), /status -2/);
    assert.throws(() => projector.project({...goodCam, near: 10, far: 10}, goodVp, [[0, 0, 0]]), /status -2/);
    assert.throws(() => projector.project({...goodCam, up: [0, 0, 0]}, goodVp, [[0, 0, 0]]), /status -2/);
    assert.throws(() => projector.project({...goodCam, aspect: -1}, goodVp, [[0, 0, 0]]), /status -2/);
    assert.throws(() => projector.project({...goodCam, zoom: -1}, goodVp, [[0, 0, 0]]), /status -2/);
    assert.throws(() => projector.project({...goodCam, eye: [NaN, 0, 0]}, goodVp, [[0, 0, 0]]), /status -2/);
    assert.throws(() => projector.project(goodCam, {width: 0, height: 900}, [[0, 0, 0]]), /status -2/);
    assert.throws(() => projector.project(goodCam, {width: 1440, height: -1}, [[0, 0, 0]]), /status -2/);
    assert.throws(() => projector.project(goodCam, goodVp, [[0, 0, 0]], {ndcMode: 2}), /status -2/);
  } finally {
    projector.dispose();
  }

  // Raw wire checks: insufficient output capacity (-1) and non-zero reserved word (-2).
  const lib = openLibrary(bytes, {scene_step: ['usize', 'usize', 'usize', 'u32']}, 'wasm32', {scene_step: 'i32'});
  const state = lib.reserve(16 + 128 + 64);
  const input = state + 16;
  const output = input + 128;
  const iv = new DataView(lib.view(input, 128, 16).buffer, input, 128);
  iv.setUint32(0, PROJ_MAGIC, true);
  iv.setUint32(4, PROJ_VERSION, true);
  iv.setUint32(8, NDC_WEBGPU, true);
  iv.setUint32(12, 1, true);
  iv.setFloat32(16, 0, true); iv.setFloat32(20, 0, true); iv.setFloat32(24, 10, true);
  iv.setFloat32(28, 0, true); iv.setFloat32(32, 0, true); iv.setFloat32(36, 0, true);
  iv.setFloat32(40, 0, true); iv.setFloat32(44, 1, true); iv.setFloat32(48, 0, true);
  iv.setFloat32(52, 0.9, true); iv.setFloat32(56, 0.025, true); iv.setFloat32(60, 2000, true);
  iv.setFloat32(64, 1.6, true); iv.setFloat32(68, 1.0, true);
  iv.setFloat32(72, 1440, true); iv.setFloat32(76, 900, true);
  // Output needs 16 + 24 = 40 bytes; 32 bytes must return -1.
  assert.equal(lib.call('scene_step', state, input, output, 32), -1);
  // 40 bytes succeeds.
  assert.equal(lib.call('scene_step', state, input, output, 40), 40);
  // Non-zero reserved word must return -2.
  iv.setUint32(80, 1, true);
  assert.equal(lib.call('scene_step', state, input, output, 40), -2);
});

test('plot.mjs renders HUD using compiled Kern projector without Three.js', () => {
  const bytes = loadWasm('wasm32');
  const session = openScene(bytes, {target: 'wasm32', profile: 'ORB1'});
  const projector = openProjector(bytes, {target: 'wasm32', maxPoints: 64});
  const origDpr = globalThis.devicePixelRatio;
  globalThis.devicePixelRatio = 2;
  try {
    session.step({width: 1440, height: 900, delta: 0}).commit();
    const t = session.summary;
    const rec = session.registry.camera;
    const view = makeThreeCamera({
      eye: rec.eye,
      target: rec.target,
      fov: rec.fov,
      near: rec.near,
      far: rec.far,
      aspect: 1440 / 900,
      zoom: 1,
    }, {width: 1440, height: 900});
    const texts = [];
    let arcs = 0, lines = 0;
    const ctx = {
      setTransform() {}, clearRect() {}, beginPath() {}, moveTo() {},
      lineTo() { lines++; }, stroke() {}, fill() {}, save() {}, restore() {},
      translate() {}, rotate() {},
      arc() { arcs++; },
      fillText(str) { texts.push(str); },
    };
    const canvas = {clientWidth: 1440, clientHeight: 900, width: 0, height: 0, getContext: () => ctx};
    plot(canvas, projector, view, t, true);
    assert.equal(canvas.width, 2880);
    assert.equal(canvas.height, 1800);
    assert.ok(arcs >= 25, 'expected trajectory dots and port brackets');
    assert.ok(lines >= 20, 'expected trajectory segments and port callout');
    assert.ok(texts.includes('PORT 07'));
  } finally {
    if (origDpr === undefined) delete globalThis.devicePixelRatio;
    else globalThis.devicePixelRatio = origDpr;
    projector.dispose();
    session.dispose();
  }
});

function threeViewProjection(cam) {
  return new T.Matrix4().multiplyMatrices(cam.projectionMatrix, cam.matrixWorldInverse).elements;
}

function applyMat4Ndc(m, p) {
  const x = m[0] * p[0] + m[4] * p[1] + m[8] * p[2] + m[12];
  const y = m[1] * p[0] + m[5] * p[1] + m[9] * p[2] + m[13];
  const z = m[2] * p[0] + m[6] * p[1] + m[10] * p[2] + m[14];
  const w = m[3] * p[0] + m[7] * p[1] + m[11] * p[2] + m[15];
  return [x / w, y / w, z / w];
}

for (const target of ['wasm32', 'wasm64']) {
  test(`ORBM viewProjection parity against Three.js and ORBP across live Orbital flights (${target})`, () => {
    const bytes = loadWasm(target);
    const session = openScene(bytes, {target, profile: 'ORB1', createExtension: attachProjector});
    const projector = session.extension;
    const control = openScene(bytes, {target, profile: 'ORB1'});
    const initialBytes = session.memoryBytes;
    assert.equal(initialBytes, control.memoryBytes + 65536);

    const reused = new Float32Array(16);
    const viewports = [
      {width: 1440, height: 900},
      {width: 640, height: 400},
      {width: 800, height: 800},
      {width: 300, height: 480},
      {width: 1023, height: 617},
    ];
    let checked = 0;
    try {
      for (const vp of viewports) {
        for (const mission of [0, 1, 2, 3]) {
          const init = {width: vp.width, height: vp.height, delta: 0, controls: {cmd: 10 + mission, jet: 0}};
          session.step(init).commit();
          control.step(init).commit();
          assert.deepEqual(session.summary, control.summary);

          const startCmd = mission === 3 ? 2 : 3;
          const run = {width: vp.width, height: vp.height, delta: 0.1, controls: {cmd: startCmd, jet: 0}};
          session.step(run).commit();
          control.step(run).commit();

          for (const camCmd of [5, 6, 7]) {
            const frame = {width: vp.width, height: vp.height, delta: 0.1, controls: {cmd: camCmd, jet: 0}};
            session.step(frame).commit();
            control.step(frame).commit();
            assert.deepEqual(session.summary, control.summary);

            const rec = session.registry.camera;
            const t = session.summary;
            for (const ndcMode of [NDC_WEBGPU, NDC_WEBGL]) {
              const {camera} = makeThreeCamera({...rec, aspect: 0, zoom: 0}, vp, ndcMode);
              const ref = threeViewProjection(camera);
              const mat = projector.viewProjection(rec, vp, {ndcMode});
              const outMat = projector.viewProjection(rec, vp, {ndcMode, out: reused});
              assert.equal(outMat, reused);
              assert.deepEqual(outMat, mat);
              for (let i = 0; i < 16; i++) {
                assertClose(mat[i], ref[i], Math.max(1e-5, Math.abs(ref[i]) * 1e-5),
                  `${target} m=${mission} cam=${camCmd} mode=${ndcMode} idx=${i}`);
              }
              const ref32 = Float32Array.from(ref);
              const probes = [[0, 0, 0], [t.x, t.y, t.z]];
              const proj = projector.project(rec, vp, probes, {ndcMode});
              for (let k = 0; k < probes.length; k++) {
                if (!proj[k].visible) continue;
                const [nx, ny, nz] = applyMat4Ndc(mat, probes[k]);
                const [rx, ry, rz] = applyMat4Ndc(ref32, probes[k]);
                assertClose(nx, rx, 1e-5, `f32 mat ndcX match k=${k}`);
                assertClose(ny, ry, 1e-5, `f32 mat ndcY match k=${k}`);
                assertClose(nz, rz, 1e-5, `f32 mat ndcZ match k=${k}`);
                // Narrowing combined viewProjection to f32 loses a few bits when
                // projecting the ship origin 7 cm from the Scope eye at z=250 m.
                const orbpTol = k === 1 && camCmd === 6 ? 2e-4 : 1e-5;
                assertClose(nx, proj[k].ndcX, orbpTol, `ORBP ndcX match k=${k}`);
                assertClose(ny, proj[k].ndcY, orbpTol, `ORBP ndcY match k=${k}`);
                assertClose(nz, proj[k].ndcZ, orbpTol, `ORBP ndcZ match k=${k}`);
              }
              checked++;
            }
          }
        }
      }
      assert.equal(session.memoryBytes, initialBytes, 'shared session memory must not grow');
      assert.ok(checked === viewports.length * 4 * 3 * 2);
    } finally {
      control.dispose();
      session.dispose();
      assert.throws(() => projector.viewProjection({}, {}, {}), /Disposed/);
    }
  });
}

test('ORBM viewProjection matches across wasm32/wasm64, FOV sweep, explicit aspect/zoom, and rejects bad inputs', () => {
  const p32 = openProjector(loadWasm('wasm32'), {target: 'wasm32', maxPoints: 1});
  const p64 = openProjector(loadWasm('wasm64'), {target: 'wasm64', maxPoints: 1});
  try {
    const fovs = [0.02, 0.35, 0.68, 0.9, Math.PI / 2, 2.4, 3.05];
    const viewports = [{width: 640, height: 400}, {width: 300, height: 480}];
    for (const ndcMode of [NDC_WEBGPU, NDC_WEBGL]) {
      for (const vp of viewports) {
        for (const fov of fovs) {
          const spec = {
            eye: [3.2, 2.4, 12.0],
            target: [-0.5, 0.25, -4.0],
            up: [0, 1, 0],
            fov,
            near: 0.025,
            far: 2000,
          };
          const m32 = p32.viewProjection(spec, vp, {ndcMode});
          const m64 = p64.viewProjection(spec, vp, {ndcMode});
          assert.deepEqual(m64, m32, 'wasm32 and wasm64 viewProjection match bit-for-bit');
          const {camera} = makeThreeCamera({...spec, aspect: 0, zoom: 0}, vp, ndcMode);
          const ref = threeViewProjection(camera);
          for (let i = 0; i < 16; i++) {
            assertClose(m32[i], ref[i], Math.max(1e-5, Math.abs(ref[i]) * 1e-5), `fov=${fov} i=${i}`);
          }
        }
      }
    }

    // Explicit aspect without viewport works (both portrait auto-zoom and explicit zoom).
    for (const [aspect, zoom] of [[0.625, 0], [1.6, 1.25]]) {
      const spec = {
        eye: [8, 6, 16], target: [0, 0, 0], up: [0, 1, 0],
        fov: 0.9, near: 0.025, far: 2000, aspect, zoom,
      };
      const mat = p32.viewProjection(spec, undefined, {ndcMode: NDC_WEBGL});
      const {camera} = makeThreeCamera(spec, {width: 1, height: 1}, NDC_WEBGL);
      const ref = threeViewProjection(camera);
      for (let i = 0; i < 16; i++) {
        assertClose(mat[i], ref[i], Math.max(1e-5, Math.abs(ref[i]) * 1e-5), `explicit aspect=${aspect} i=${i}`);
      }
    }

    // Invalid and degenerate camera/viewport inputs are rejected cleanly.
    const goodCam = {eye: [0, 0, 10], target: [0, 0, 0], up: [0, 1, 0], fov: 0.9, near: 0.025, far: 2000};
    const goodVp = {width: 640, height: 400};
    assert.throws(() => p32.viewProjection({...goodCam, fov: 0}, goodVp), /status -2/);
    assert.throws(() => p32.viewProjection({...goodCam, fov: Math.PI}, goodVp), /status -2/);
    assert.throws(() => p32.viewProjection({...goodCam, near: 0}, goodVp), /status -2/);
    assert.throws(() => p32.viewProjection({...goodCam, near: 10, far: 10}, goodVp), /status -2/);
    assert.throws(() => p32.viewProjection({...goodCam, up: [0, 0, 0]}, goodVp), /status -2/);
    assert.throws(() => p32.viewProjection({...goodCam, eye: [0, 0, 0], target: [0, 0, 0]}, goodVp), /status -2/);
    assert.throws(() => p32.viewProjection({...goodCam, eye: [0, 0, 0], target: [0, 10, 0], up: [0, 1, 0]}, goodVp), /status -2/);
    assert.throws(() => p32.viewProjection({...goodCam, aspect: -1}, goodVp), /status -2/);
    assert.throws(() => p32.viewProjection({...goodCam, zoom: -1}, goodVp), /status -2/);
    assert.throws(() => p32.viewProjection({...goodCam, eye: [NaN, 0, 0]}, goodVp), /status -2/);
    assert.throws(() => p32.viewProjection(goodCam, {width: 0, height: 400}), /status -2/);
    assert.throws(() => p32.viewProjection(goodCam, {width: 640, height: -1}), /status -2/);
    assert.throws(() => p32.viewProjection(goodCam, goodVp, {ndcMode: 2}), /status -2/);
    assert.throws(() => p32.viewProjection(goodCam, goodVp, {out: new Float32Array(8)}), TypeError);
    assert.throws(() => p32.viewProjection(goodCam, goodVp, {out: new Array(16)}), TypeError);
  } finally {
    p32.dispose();
    p64.dispose();
  }

  // Raw ORBM wire checks: capacity (-1), success (80), reserved words (-2).
  const bytes = loadWasm('wasm32');
  const lib = openLibrary(bytes, {scene_step: ['usize', 'usize', 'usize', 'u32']}, 'wasm32', {scene_step: 'i32'});
  const state = lib.reserve(16 + 128 + 96);
  const input = state + 16;
  const output = input + 128;
  const iv = new DataView(lib.view(input, 128, 16).buffer, input, 128);
  iv.setUint32(0, MATRIX_MAGIC, true);
  iv.setUint32(4, MATRIX_VERSION, true);
  iv.setUint32(8, NDC_WEBGL, true);
  iv.setUint32(12, 0, true);
  iv.setFloat32(16, 0, true); iv.setFloat32(20, 0, true); iv.setFloat32(24, 10, true);
  iv.setFloat32(28, 0, true); iv.setFloat32(32, 0, true); iv.setFloat32(36, 0, true);
  iv.setFloat32(40, 0, true); iv.setFloat32(44, 1, true); iv.setFloat32(48, 0, true);
  iv.setFloat32(52, 0.9, true); iv.setFloat32(56, 0.025, true); iv.setFloat32(60, 2000, true);
  iv.setFloat32(64, 0, true); iv.setFloat32(68, 0, true);
  iv.setFloat32(72, 640, true); iv.setFloat32(76, 400, true);
  assert.equal(lib.call('scene_step', state, input, output, 64), -1);
  assert.equal(lib.call('scene_step', state, input, output, 80), 80);
  const ov = new DataView(lib.view(output, 80, 16).buffer, output, 80);
  assert.equal(ov.getUint32(0, true), MATRIX_MAGIC);
  assert.equal(ov.getUint32(4, true), MATRIX_VERSION);
  assert.equal(ov.getUint32(8, true), 80);
  assert.equal(ov.getUint32(12, true), NDC_WEBGL);
  iv.setUint32(12, 1, true);
  assert.equal(lib.call('scene_step', state, input, output, 80), -2);
  iv.setUint32(12, 0, true);
  iv.setUint32(80, 1, true);
  assert.equal(lib.call('scene_step', state, input, output, 80), -2);
});

test('diagnostic renderers drop JS viewProjection and require the Kern projector', async () => {
  assert.equal('viewProjection' in diagnosticScene, false);
  const sceneSource = readFileSync(new URL('../../../examples/web-graphics/orbital/diagnostic/scene.mjs', import.meta.url), 'utf8');
  assert.ok(!sceneSource.includes('Math.tan'), 'diagnostic/scene.mjs must not compute projection math in JS');
  assert.throws(() => createDiagnosticWebGL({}), /Kern projector/);
  await assert.rejects(() => createDiagnosticWebGPU({}), /Kern projector/);
});
