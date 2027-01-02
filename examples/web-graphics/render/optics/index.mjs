// Deterministic camera exposure and highlight recovery for Des Moines.
// Uses the live flight camera world matrix (no temporal history) so seeking
// restores the exact same exposure and highlight response before ACES.
import {Vector3} from 'three/webgpu';
import {Fn, exp2, smoothstep, uniform, vec3, vec4} from 'three/tsl';

export const OPTICS_PARAMS = Object.freeze({
  lumaWeights: Object.freeze([0.2126, 0.7152, 0.0722]),
  // Smooth C1 pitch and solar-alignment windows (in direction cosines).
  downEdge: 0.68,
  skyEdge: 0.55,
  sunStart: 0.15,
  sunEnd: 0.98,
  // Subtle bounded exposure swing in EV stops (gain stays in ~[0.785, 1.110]).
  evDown: 0.15,
  evSky: 0.15,
  evSun: 0.20,
  // Subtle midtone contrast recovery anchored at 18% grey, fading at both ends.
  contrast: 0.10,
  pivot: 0.18,
  shadowFloor: 0.04,
  highlightFade: 0.50,
  // C1 highlight shoulder preserving film.mjs volumetric highlight protection
  // (asymptotic ceiling 1 / 0.50 = 2.00 vs film.mjs 1 / 0.48 = 2.083).
  rolloffKnee: 0.28,
  rolloffSoft: 0.08,
  rolloffSlope: 0.50,
});

function clamp(value, lo, hi) {
  return value < lo ? lo : value > hi ? hi : value;
}

function jsSmoothstep(edge0, edge1, x) {
  const t = clamp((x - edge0) / (edge1 - edge0), 0, 1);
  return t * t * (3 - 2 * t);
}

export function validateCamera(camera) {
  if (!camera || !camera.matrixWorld || camera.matrixWorld.isMatrix4 !== true) {
    throw new TypeError('cameraResponse requires a Three.js camera with a live matrixWorld');
  }
}

export function validateSun(sun) {
  if (!sun || typeof sun !== 'object') {
    throw new TypeError('cameraResponse requires a sun direction Vector3');
  }
  const {x, y, z} = sun;
  if (!Number.isFinite(x) || !Number.isFinite(y) || !Number.isFinite(z)) {
    throw new RangeError('Sun direction components must be finite numbers');
  }
  const len = Math.hypot(x, y, z);
  if (!(len > 0)) {
    throw new RangeError('Sun direction must be non-zero');
  }
  return {x: x / len, y: y / len, z: z / len};
}

/**
 * Extract the unit world-space forward direction (-Z) from a live camera matrixWorld.
 *
 * @param {{matrixWorld: {elements: ArrayLike<number>, isMatrix4: boolean}}} camera
 * @returns {[number, number, number]}
 */
export function cameraForward(camera) {
  validateCamera(camera);
  const e = camera.matrixWorld.elements;
  // Column 2 of matrixWorld is local +Z; camera looks down local -Z.
  const fx = -e[8], fy = -e[9], fz = -e[10];
  const len = Math.hypot(fx, fy, fz);
  if (!(len > 0) || !Number.isFinite(len)) {
    throw new RangeError('Camera matrixWorld has a degenerate forward axis');
  }
  return [fx / len, fy / len, fz / len];
}

/**
 * Pure numeric reference for angle-based deterministic exposure (linear multiplier).
 *
 * @param {[number, number, number] | {x: number, y: number, z: number}} forward Unit camera forward
 * @param {{x: number, y: number, z: number}} sun Direction toward the sun
 * @returns {number}
 */
export function exposureGain(forward, sun) {
  const s = validateSun(sun);
  const [fx, fy, fz] = Array.isArray(forward) ? forward : [forward.x, forward.y, forward.z];
  if (!Number.isFinite(fx) || !Number.isFinite(fy) || !Number.isFinite(fz)) {
    throw new RangeError('Forward direction components must be finite numbers');
  }
  const fLen = Math.hypot(fx, fy, fz);
  if (!(fLen > 0)) {
    throw new RangeError('Forward direction must be non-zero');
  }
  const nx = fx / fLen, ny = fy / fLen, nz = fz / fLen;
  const pitch = clamp(ny, -1, 1);
  const sunAlign = clamp(nx * s.x + ny * s.y + nz * s.z, -1, 1);

  const p = OPTICS_PARAMS;
  const down = jsSmoothstep(0, p.downEdge, -pitch);
  const sky = jsSmoothstep(0, p.skyEdge, pitch);
  const intoSun = jsSmoothstep(p.sunStart, p.sunEnd, sunAlign);
  const ev = down * p.evDown - sky * p.evSky - intoSun * p.evSun;
  return 2 ** ev;
}

/**
 * Pure numeric reference for the luminance contrast-recovery and highlight-rolloff curve.
 *
 * @param {number} luminance Non-negative exposed linear HDR luminance
 * @returns {{factor: number, rolloff: number, scale: number, output: number}}
 */
export function toneResponse(luminance) {
  const luma = Math.max(0, luminance);
  const p = OPTICS_PARAMS;
  const s =
    ((luma - p.pivot) / (luma + p.pivot)) *
    (luma / (luma + p.shadowFloor)) /
    (luma * p.highlightFade + 1);
  const factor = s * p.contrast + 1;
  const shaped = luma * factor;
  const excess = Math.max(shaped - p.rolloffKnee, 0);
  const rolloff = ((excess * excess) / (excess + p.rolloffSoft)) * p.rolloffSlope + 1;
  const scale = factor / rolloff;
  return {factor, rolloff, scale, output: luma * scale};
}

/**
 * Pure numeric reference matching the TSL cameraResponse shader output for one linear HDR pixel.
 *
 * @param {[number, number, number] | {x: number, y: number, z: number}} rgb Linear HDR RGB
 * @param {{matrixWorld: {elements: ArrayLike<number>, isMatrix4: boolean}}} camera
 * @param {{x: number, y: number, z: number}} sun Direction toward the sun
 * @returns {[number, number, number]}
 */
export function evaluateCameraResponse(rgb, camera, sun) {
  const [r0, g0, b0] = Array.isArray(rgb) ? rgb : [rgb.x, rgb.y, rgb.z];
  const gain = exposureGain(cameraForward(camera), sun);
  const r = Math.max(0, r0) * gain;
  const g = Math.max(0, g0) * gain;
  const b = Math.max(0, b0) * gain;
  const [wr, wg, wb] = OPTICS_PARAMS.lumaWeights;
  const luma = r * wr + g * wg + b * wb;
  const {scale} = toneResponse(luma);
  return [r * scale, g * scale, b * scale];
}

/**
 * Build a deterministic linear-HDR camera exposure and highlight-recovery TSL node
 * for placement before ACES tone mapping.
 *
 * @param {import('three/webgpu').Node} color Linear HDR TSL vec3 node
 * @param {import('three/webgpu').PerspectiveCamera} camera Live flight camera
 * @param {import('three/webgpu').Vector3} sun Normalized world direction toward the sun
 * @returns {import('three/webgpu').Node} Linear HDR TSL vec3 node
 */
export function cameraResponse(color, camera, sun) {
  if (!color || color.isNode !== true) {
    throw new TypeError('cameraResponse requires a TSL vec3 node for color');
  }
  validateCamera(camera);
  validateSun(sun);

  const world = uniform(camera.matrixWorld);
  const light = uniform(sun.isVector3 ? sun : new Vector3(sun.x, sun.y, sun.z));
  return Fn(() => {
    const p = OPTICS_PARAMS;
    const forward = world.mul(vec4(0, 0, -1, 0)).xyz.normalize();
    const pitch = forward.y.clamp(-1, 1);
    const sunAlign = forward.dot(light.normalize()).clamp(-1, 1);

    const down = smoothstep(0, p.downEdge, pitch.negate());
    const sky = smoothstep(0, p.skyEdge, pitch);
    const intoSun = smoothstep(p.sunStart, p.sunEnd, sunAlign);
    const ev = down.mul(p.evDown).sub(sky.mul(p.evSky)).sub(intoSun.mul(p.evSun));

    return toneRecovery(color.max(0).mul(exp2(ev)), p);
  })();
}

/**
 * Per-pixel highlight recovery of an exposed, non-negative linear HDR vec3
 * node. Shared with the Kern-metered entry so the two shaders cannot differ.
 *
 * @param {import('three/webgpu').Node} exposed
 * @param {typeof OPTICS_PARAMS} p
 */
export function toneRecovery(exposed, p) {
  const luma = exposed.dot(vec3(...p.lumaWeights));
  const s = luma.sub(p.pivot).div(luma.add(p.pivot))
    .mul(luma.div(luma.add(p.shadowFloor)))
    .div(luma.mul(p.highlightFade).add(1));
  const factor = s.mul(p.contrast).add(1);
  const shaped = luma.mul(factor);
  const excess = shaped.sub(p.rolloffKnee).max(0);
  const rolloff = excess.mul(excess).div(excess.add(p.rolloffSoft)).mul(p.rolloffSlope).add(1);
  return exposed.mul(factor.div(rolloff));
}
