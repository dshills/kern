// node --test examples/web-graphics/render/optics/test.mjs
import assert from 'node:assert/strict';
import test from 'node:test';
import * as T from 'three/webgpu';
import {context, uniform, vec3} from 'three/tsl';
import {
  OPTICS_PARAMS,
  cameraForward,
  cameraResponse,
  evaluateCameraResponse,
  exposureGain,
  toneResponse,
} from './index.mjs';

const DES_MOINES_SUN = new T.Vector3(-0.535, 0.176, 0.826).normalize();

// Original film.mjs volumetric highlight rolloff for regression comparison.
const filmVolumetricRolloff = (L) => L / (1 + 0.48 * Math.max(L - 0.32, 0));

function aimedCamera(position, target, rollRadians = 0) {
  const camera = new T.PerspectiveCamera(45, 16 / 9, 0.26, 6800);
  camera.position.set(...position);
  camera.lookAt(...target);
  if (rollRadians !== 0) camera.rotateZ(rollRadians);
  camera.updateMatrixWorld();
  return camera;
}

function buildShader(Builder, isWebGPU, node, camera) {
  const mesh = new T.Mesh(
    new T.PlaneGeometry(2, 2),
    new T.MeshBasicNodeMaterial({colorNode: node}),
  );
  const scene = new T.Scene();
  const renderer = {
    contextNode: context(),
    debug: {diagnostics: {keywords: false}},
    lighting: {enabled: false},
    nodes: {library: new T.StandardNodeLibrary()},
    backend: {
      isWebGPUBackend: isWebGPU,
      isWebGLBackend: !isWebGPU,
      hasFeature: () => false,
      getMaxAnisotropy: () => 1,
      utils: {getCurrentColorSpace: () => T.SRGBColorSpace},
    },
    toneMapping: T.NoToneMapping,
    outputColorSpace: T.SRGBColorSpace,
    shadowMap: {enabled: false},
    coordinateSystem: isWebGPU ? T.WebGPUCoordinateSystem : T.WebGLCoordinateSystem,
    logarithmicDepthBuffer: false,
    reversedDepthBuffer: false,
    alpha: false,
    getRenderTarget: () => null,
    getDrawingBufferSize: (v) => v.set(1, 1),
    getPixelRatio: () => 1,
    getMaxAnisotropy: () => 1,
    hasFeature: () => false,
    isCompatible: () => true,
    library: new T.StandardNodeLibrary(),
  };
  const builder = new Builder(mesh, renderer, scene);
  builder.camera = camera;
  builder.build();
  return builder;
}

test('angle-based exposure responds smoothly to down vs sky vs into-sun orientations', () => {
  // Neutral: level horizon looking away from the Des Moines sun (+X is ~122 deg from sun).
  const levelAway = exposureGain([1, 0, 0], DES_MOINES_SUN);
  assert.ok(Math.abs(levelAway - 1) < 1e-12, `expected unity gain at level away, got ${levelAway}`);

  // Looking steeply down into downtown street canyons opens exposure subtly (+0.15 EV).
  const steepDown = exposureGain([0.1, -0.95, -0.3], DES_MOINES_SUN);
  assert.ok(Math.abs(steepDown - 2 ** OPTICS_PARAMS.evDown) < 1e-12);
  assert.ok(steepDown > 1.09 && steepDown < 1.13);

  // Looking up into bright sky away from sun stops down subtly (-0.15 EV).
  const highSky = exposureGain([0.4, 0.8, -0.45], DES_MOINES_SUN);
  assert.ok(Math.abs(highSky - 2 ** -OPTICS_PARAMS.evSky) < 1e-12);
  assert.ok(highSky > 0.88 && highSky < 0.92);

  // Looking directly into the low Des Moines sunset stops down further than level/sky alone.
  const intoSun = exposureGain(DES_MOINES_SUN, DES_MOINES_SUN);
  assert.ok(intoSun < highSky, `intoSun (${intoSun}) should stop down below highSky (${highSky})`);
  assert.ok(intoSun > 0.82 && intoSun < 0.87, `intoSun gain should remain subtle, got ${intoSun}`);

  // Strict ordering: steepDown > levelAway > highSky > intoSun.
  assert.ok(steepDown > levelAway && levelAway > highSky && highSky > intoSun);

  // Pitch sweep away from sun is strictly monotonic and C1 smooth (bounded slope, no jumps).
  let prev = Infinity;
  let prevSlope = null;
  const step = 0.01;
  for (let p = -0.95; p <= 0.95 + 1e-9; p += step) {
    const horiz = Math.sqrt(Math.max(0, 1 - p * p));
    // Azimuth opposite the sun so sunAlign stays <= 0 throughout the pitch sweep.
    const gain = exposureGain([horiz * 0.535, p, -horiz * 0.826], DES_MOINES_SUN);
    assert.ok(gain <= prev + 1e-12, `non-monotonic pitch response at p=${p}: ${gain} > ${prev}`);
    if (Number.isFinite(prev)) {
      const slope = (gain - prev) / step;
      assert.ok(Math.abs(slope) < 0.35, `exposure slope too steep at p=${p}: ${slope}`);
      if (prevSlope !== null) {
        assert.ok(Math.abs(slope - prevSlope) < 0.03, `slope discontinuity near p=${p}`);
      }
      prevSlope = slope;
    }
    prev = gain;
  }

  // Azimuth sweep toward sun at level pitch is monotonically decreasing and smooth.
  const sunAz = Math.atan2(DES_MOINES_SUN.z, DES_MOINES_SUN.x);
  let prevSun = Infinity;
  for (let deg = 180; deg >= 0; deg -= 2) {
    const a = sunAz + (deg * Math.PI) / 180;
    const gain = exposureGain([Math.cos(a), 0, Math.sin(a)], DES_MOINES_SUN);
    assert.ok(gain <= prevSun + 1e-12, `non-monotonic sun response at ${deg} deg`);
    prevSun = gain;
  }

  // Scale-invariant with respect to sun vector length.
  const scaledGain = exposureGain([0, 0.2, 0.98], DES_MOINES_SUN.clone().multiplyScalar(3100));
  const unitGain = exposureGain([0, 0.2, 0.98], DES_MOINES_SUN);
  assert.ok(Math.abs(scaledGain - unitGain) < 1e-12);
});

test('tone curve maintains film.mjs highlight protection, recovers midtone contrast subtly, and stays C1 monotonic', () => {
  // Exact black and 18% mid-gray anchors.
  assert.equal(toneResponse(0).output, 0);
  assert.equal(toneResponse(-0.5).output, 0);
  assert.ok(Math.abs(toneResponse(0.18).output - 0.18) < 1e-12);

  // Subtle shadow lift/tightening without crushing dark details.
  for (const L of [0.01, 0.03, 0.06, 0.12]) {
    const out = toneResponse(L).output;
    assert.ok(out > L * 0.95 && out <= L, `shadow L=${L} shifted too far: ${out}`);
  }

  // Subtle midtone contrast recovery (local slope > 1 around 18%..28% without obvious exaggeration).
  const eps = 1e-4;
  const midSlope = (toneResponse(0.22 + eps).output - toneResponse(0.22 - eps).output) / (2 * eps);
  assert.ok(midSlope > 1.02 && midSlope < 1.08, `midtone slope ${midSlope} out of subtle range`);

  // Upper midtones recover a small amount of separation over the abrupt film.mjs hinge.
  for (const L of [0.4, 0.6, 0.8]) {
    const opt = toneResponse(L).output;
    const ref = filmVolumetricRolloff(L);
    assert.ok(opt > ref && opt < ref * 1.06, `upper midtone L=${L}: opt=${opt}, film=${ref}`);
  }

  // Highlights match/exceed film.mjs volumetric protection and stay strictly below ceiling 2.0 < 2.083.
  const ceiling = 1 / OPTICS_PARAMS.rolloffSlope;
  assert.ok(ceiling <= 1 / 0.48);
  for (const L of [4, 10, 35, 100, 1000]) {
    const opt = toneResponse(L).output;
    const ref = filmVolumetricRolloff(L);
    assert.ok(opt <= ref, `highlight L=${L} exceeded film.mjs rolloff: ${opt} > ${ref}`);
    assert.ok(opt < ceiling, `highlight L=${L} reached ceiling: ${opt}`);
  }

  // Strictly monotonically increasing and C1 smooth across [0, 50], including knee at 0.28.
  let prevOut = -1;
  let prevDeriv = null;
  for (let i = 0; i <= 500; i++) {
    const L = i * 0.002; // dense sweep [0, 1.0] across pivot and rolloff knee
    const out = toneResponse(L).output;
    assert.ok(out > prevOut, `non-monotonic at L=${L}: ${out} <= ${prevOut}`);
    if (i > 0) {
      const deriv = (out - prevOut) / 0.002;
      if (prevDeriv !== null) {
        assert.ok(Math.abs(deriv - prevDeriv) < 0.03, `C1 discontinuity near L=${L}: ${prevDeriv} -> ${deriv}`);
      }
      prevDeriv = deriv;
    }
    prevOut = out;
  }
  for (const L of [1.5, 2, 3, 5, 10, 25, 100, 500]) {
    const out = toneResponse(L).output;
    assert.ok(out > prevOut && Number.isFinite(out));
    prevOut = out;
  }
});

test('color response preserves chromaticity ratios, clamps negatives, and is roll/position/history invariant', () => {
  const camA = aimedCamera([-645, 14, 19], [-500, 14, -20], 0);
  const camBanked = aimedCamera([-645, 14, 19], [-500, 14, -20], 0.42);
  const camShifted = aimedCamera([200, 180, -300], [345, 180, -339], -0.31);

  const warmCloud = [4.2, 2.835, 1.5246];
  const a = evaluateCameraResponse(warmCloud, camA, DES_MOINES_SUN);
  const banked = evaluateCameraResponse(warmCloud, camBanked, DES_MOINES_SUN);
  const shifted = evaluateCameraResponse(warmCloud, camShifted, DES_MOINES_SUN);

  for (let c = 0; c < 3; c++) {
    assert.ok(Math.abs(a[c] - banked[c]) < 1e-12, 'camera bank must not alter exposure');
    assert.ok(Math.abs(a[c] - shifted[c]) < 1e-12, 'camera translation must not alter exposure');
  }

  // Exact RGB ratio preservation (hue integrity).
  assert.ok(Math.abs(a[0] / a[1] - warmCloud[0] / warmCloud[1]) < 1e-12);
  assert.ok(Math.abs(a[1] / a[2] - warmCloud[1] / warmCloud[2]) < 1e-12);

  // Even at max downward exposure, extreme sun/water glare stays below film.mjs ceiling.
  const diveCam = aimedCamera([0, 200, 0], [10, 0, -10]);
  const caustic = evaluateCameraResponse([14, 9.45, 5.08], diveCam, DES_MOINES_SUN);
  const [wr, wg, wb] = OPTICS_PARAMS.lumaWeights;
  const causticLuma = caustic[0] * wr + caustic[1] * wg + caustic[2] * wb;
  assert.ok(causticLuma < 2.0, `downward caustic exceeded ceiling: ${causticLuma}`);

  // Negative input components clamp cleanly to zero with no NaNs.
  assert.deepEqual(evaluateCameraResponse([-0.1, -2, -0.001], camA, DES_MOINES_SUN), [0, 0, 0]);
  const partialNeg = evaluateCameraResponse([-0.2, 0.5, 0.25], camA, DES_MOINES_SUN);
  assert.equal(partialNeg[0], 0);
  assert.ok(partialNeg[1] > 0 && partialNeg[2] > 0);

  // Deterministic seek repeatability: jumping between arbitrary poses restores bit-identical output.
  const skyCam = aimedCamera([0, 40, 0], [-535, 220, 826]);
  const first = evaluateCameraResponse([0.6, 0.5, 0.4], camA, DES_MOINES_SUN);
  evaluateCameraResponse([8, 6, 4], skyCam, DES_MOINES_SUN);
  evaluateCameraResponse([0.05, 0.05, 0.06], diveCam, DES_MOINES_SUN);
  const repeated = evaluateCameraResponse([0.6, 0.5, 0.4], camA, DES_MOINES_SUN);
  assert.deepEqual(repeated, first);
});

test('cameraResponse builds valid WGSL and GLSL shaders bound to the live camera.matrixWorld', () => {
  const camera = aimedCamera([0, 100, 0], [100, 100, 0]);
  const sun = DES_MOINES_SUN.clone();
  const input = uniform(new T.Vector3(0.5, 0.4, 0.3));
  const node = cameraResponse(input, camera, sun);
  assert.equal(node.isNode, true);

  const wgsl = buildShader(T.WGSLNodeBuilder, true, node, camera);
  const glsl = buildShader(T.GLSLNodeBuilder, false, node, camera);

  // Both backends compile cleanly and include exp2 and smoothstep optics math.
  assert.match(wgsl.fragmentShader, /exp2\(/);
  assert.match(wgsl.fragmentShader, /smoothstep\(/);
  assert.match(wgsl.fragmentShader, /vec4<f32>\(\s*0\.0,\s*0\.0,\s*-1\.0,\s*0\.0\s*\)/);
  assert.match(glsl.fragmentShader, /exp2\(/);
  assert.match(glsl.fragmentShader, /smoothstep\(/);
  assert.match(glsl.fragmentShader, /vec4\(\s*0\.0,\s*0\.0,\s*-1\.0,\s*0\.0\s*\)/);

  // Verify the compiled fragment shader binds the exact live camera.matrixWorld Matrix4 instance.
  const fragmentUniforms = wgsl.uniforms.fragment || [];
  const matrixUniform = fragmentUniforms.find((u) => u.node?.value === camera.matrixWorld);
  assert.ok(matrixUniform, 'expected fragment uniform bound directly to live camera.matrixWorld');
  const sunUniform = fragmentUniforms.find((u) => u.node?.value === sun);
  assert.ok(sunUniform, 'expected fragment uniform bound directly to sun Vector3');

  // Rotating the camera updates the uniform's matrixWorld in place (no rebuild or history needed).
  const beforeForward = cameraForward(camera);
  camera.lookAt(0, 0, -100);
  camera.updateMatrixWorld();
  assert.equal(matrixUniform.node.value, camera.matrixWorld);
  const afterForward = cameraForward(camera);
  assert.notDeepEqual(afterForward, beforeForward);
  assert.ok(afterForward[1] < -0.5, `expected downward pitch after lookAt, got ${afterForward[1]}`);
});

test('validates inputs eagerly', () => {
  const camera = aimedCamera([0, 50, 0], [0, 50, -100]);
  assert.throws(() => cameraResponse(null, camera, DES_MOINES_SUN), TypeError);
  assert.throws(() => cameraResponse(vec3(0.5), null, DES_MOINES_SUN), TypeError);
  assert.throws(() => cameraResponse(vec3(0.5), {}, DES_MOINES_SUN), TypeError);
  assert.throws(() => cameraResponse(vec3(0.5), camera, null), TypeError);
  assert.throws(() => cameraResponse(vec3(0.5), camera, new T.Vector3(0, 0, 0)), RangeError);
  assert.throws(() => cameraResponse(vec3(0.5), camera, new T.Vector3(NaN, 1, 0)), RangeError);
});
