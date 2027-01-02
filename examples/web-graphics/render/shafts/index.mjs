// Static sun-occlusion heightfield for Des Moines volumetric light shafts.
// Rasterizes survey roofs with illumination/field.mjs, then sweeps sheared
// parallel rays from the up-sun boundary so each cell stores the maximum
// incoming blocker height minus slope * horizontal distance (in metres).
import * as T from 'three/webgpu';
import {roofField} from '../illumination/field.mjs';

export const BLOCKER_GRID = Object.freeze({
  nx: 512,
  nz: 320,
  step: 4,
  x0: -1536,
  z0: -640,
});

const DEFAULT_SUN = Object.freeze({x: -0.535, y: 0.176, z: 0.826});
const ZERO = [0, 0, 0];
const ZERO_COLOR = () => ZERO;
// Four sheared rays per minor cell (1 m spacing on the 4 m grid) keep
// single-cell spires at full height with zero cumulative diffusion.
const SUB_RAYS = 4;

function validateSun(sun) {
  if (!sun || typeof sun !== 'object') {
    throw TypeError('blockerField requires a sun direction vector');
  }
  const {x, y, z} = sun;
  if (!Number.isFinite(x) || !Number.isFinite(y) || !Number.isFinite(z)) {
    throw RangeError('Sun direction components must be finite numbers');
  }
  if (x === 0 && y === 0 && z === 0) {
    throw RangeError('Sun direction must be non-zero');
  }
  if (y < 0) {
    throw RangeError('Sun direction must not be below the horizon');
  }
  return {x, y, z};
}

function indexedGeometry(geometry) {
  const position = geometry?.attributes?.position;
  if (!position || typeof position.getX !== 'function') {
    throw TypeError('blockerField requires a BufferGeometry with a position attribute');
  }
  if (geometry.index?.array) return geometry;
  const array = new Uint32Array(position.count);
  for (let i = 0; i < array.length; i++) array[i] = i;
  return {attributes: geometry.attributes, index: {array}};
}

// Up-sun to down-sun scan along sheared parallel rays in O(nx * nz).
// Using biased heights H + k * drop avoids per-step decay updates on empty
// cells and eliminates floating-point drift across the grid.
function sweepBlockers(heights, nx, nz, step, sun) {
  const out = new Float32Array(nx * nz);
  const ax = Math.abs(sun.x), az = Math.abs(sun.z);
  if (ax === 0 && az === 0) {
    out.set(heights);
    return out;
  }

  const zMajor = az >= ax;
  const nMajor = zMajor ? nz : nx;
  const nMinor = zMajor ? nx : nz;
  const majorSun = zMajor ? sun.z : sun.x;
  const minorSun = zMajor ? sun.x : sun.z;
  const majorStride = zMajor ? nx : 1;
  const minorStride = zMajor ? 1 : nx;

  const absMajor = Math.abs(majorSun);
  const shift = -minorSun / absMajor;
  const drop = (step * sun.y) / absMajor;
  const invM = 1 / SUB_RAYS;

  const endOffset = (nMajor - 1) * shift;
  const minOffset = endOffset < 0 ? endOffset : 0;
  const maxOffset = endOffset > 0 ? endOffset : 0;
  const minR = Math.floor((-0.5 - maxOffset) * SUB_RAYS) - 1;
  const maxR = Math.ceil((nMinor - 0.5 - minOffset) * SUB_RAYS) + 1;
  const sweep = new Float64Array(maxR - minR + 1).fill(-Infinity);

  for (let k = 0; k < nMajor; k++) {
    const major = majorSun > 0 ? nMajor - 1 - k : k;
    const majorBase = major * majorStride;
    const offset = k * shift;
    const kDrop = k * drop;

    // Ray r sits at minor coordinate m = (r + 0.5) / SUB_RAYS + offset,
    // centering SUB_RAYS rays symmetrically inside each cell [im - 0.5, im + 0.5).
    const rStart = Math.max(minR, Math.ceil((-0.5 - offset) * SUB_RAYS - 0.5));
    const rEnd = Math.min(maxR, Math.floor((nMinor - 0.5 - offset) * SUB_RAYS - 0.5));
    for (let r = rStart; r <= rEnd; r++) {
      const im = Math.floor((r + 0.5) * invM + offset + 0.5);
      if (im < 0 || im >= nMinor) continue;
      const h = heights[majorBase + im * minorStride];
      if (h > 0) {
        const biased = h + kDrop;
        const idx = r - minR;
        if (biased > sweep[idx]) sweep[idx] = biased;
      }
    }

    const sBase = -offset * SUB_RAYS - 0.5 - minR;
    for (let im = 0; im < nMinor; im++) {
      const sPos = im * SUB_RAYS + sBase;
      const s0 = Math.floor(sPos);
      const f = sPos - s0;
      const a = sweep[s0] - kDrop;
      const b = sweep[s0 + 1] - kDrop;
      const incoming = (a > 0 ? a : 0) * (1 - f) + (b > 0 ? b : 0) * f;
      const cell = majorBase + im * minorStride;
      const h = heights[cell];
      out[cell] = incoming > h ? incoming : h;
    }
  }

  return out;
}

/**
 * Bake a static sun-occlusion heightfield texture from survey geometry.
 *
 * @param {T.BufferGeometry} geometry Survey building geometry in world metres
 * @param {T.Vector3} [sun] Direction toward the sun (default Des Moines sunset)
 * @param {{nx: number, nz: number, step: number, x0: number, z0: number}} [grid]
 * @returns {T.DataTexture} RedFormat linear float row-major heightfield (x [-1536,512], z [-640,640], 4 m)
 */
export function blockerField(geometry, sun = DEFAULT_SUN, grid = BLOCKER_GRID) {
  const dir = validateSun(sun);
  const geom = indexedGeometry(geometry);
  const field = roofField(grid, geom, ZERO_COLOR);
  const {nx, nz, step} = grid;
  const heights = new Float32Array(nx * nz);
  for (let i = 0; i < heights.length; i++) heights[i] = field[i * 4];

  const data = sweepBlockers(heights, nx, nz, step, dir);
  const texture = new T.DataTexture(data, nx, nz, T.RedFormat, T.FloatType);
  texture.minFilter = texture.magFilter = T.LinearFilter;
  texture.wrapS = texture.wrapT = T.ClampToEdgeWrapping;
  texture.flipY = false;
  texture.generateMipmaps = false;
  texture.colorSpace = T.NoColorSpace;
  texture.needsUpdate = true;
  return texture;
}
