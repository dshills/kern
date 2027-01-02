// Static wake rasterization and animated TSL sampling for bridge piers in a
// river flowing toward +z. Each pier is rasterized once into a compact RGBA8
// linear-filterable DataTexture so the shader runs in constant time with no
// per-pier loop.
import * as T from 'three/webgpu';
import {float, smoothstep, texture, vec2} from 'three/tsl';

const KELVIN_TAN = 1 / Math.sqrt(8); // tan(19.47 deg) ~= 0.3536
const KELVIN_SIN = 1 / 3;
const KELVIN_COS = Math.sqrt(8) / 3;
const DEFAULT_STEP = 0.5;
const DEFAULT_MAX_DIM = 2048;
const DEFAULT_MAX_TEXELS = 768 * 1024;
const BORDER_TEXELS = 2;

const STANDING_SLOPE_SCALE = 0.22;
const EDDY_SLOPE_SCALE = 0.24;

function clamp(v, lo, hi) {
  return v < lo ? lo : v > hi ? hi : v;
}

function smooth(edge0, edge1, x) {
  const t = clamp((x - edge0) / (edge1 - edge0), 0, 1);
  return t * t * (3 - 2 * t);
}

// Signed [-1, 1] -> uint8 [1, 255] with exact neutral zero at 128 so linear
// filtering across calm water stays bit-for-bit zero after decoding.
function encodeSigned(v) {
  return Math.round(clamp(v, -1, 1) * 127) + 128;
}

function normalizePiers(piers) {
  if (!piers || typeof piers[Symbol.iterator] !== 'function') {
    throw new TypeError('bakeWakes requires an iterable of piers');
  }
  const out = [];
  for (const pier of piers) {
    if (!pier || typeof pier !== 'object') {
      throw new TypeError('Each pier must be an object {x, z, width, length, yaw}');
    }
    const {x, z, width, length, yaw = 0} = pier;
    if (!Number.isFinite(x) || !Number.isFinite(z)) {
      throw new RangeError('Pier x and z must be finite numbers');
    }
    if (!Number.isFinite(width) || width <= 0 || !Number.isFinite(length) || length <= 0) {
      throw new RangeError('Pier width and length must be finite positive numbers');
    }
    if (!Number.isFinite(yaw)) {
      throw new RangeError('Pier yaw must be a finite number');
    }
    out.push({x, z, width, length, yaw});
  }
  return out;
}

function pierMetrics(pier) {
  const {x: px, z: pz, width, length, yaw} = pier;
  const hw = width * 0.5;
  const hl = length * 0.5;
  const c = Math.cos(yaw);
  const s = Math.sin(yaw);

  // Projected cross-stream (X) and streamwise (Z) half-extents in world m.
  const wHalf = Math.abs(hw * c) + Math.abs(hl * s);
  const lHalf = Math.abs(hw * s) + Math.abs(hl * c);
  const wEff = wHalf * 2;
  const lEff = lHalf * 2;

  // Smooth upstream nose and downstream stern anchor points across all yaw angles.
  // Three.js rotation.y maps local (lx, 0, lz) -> (lx*c + lz*s, 0, -lx*s + lz*c).
  const eps = Math.max(0.5, 0.35 * Math.min(width, length));
  let wSum = 0;
  let xNose = 0;
  let zNose = 0;
  const cornersX = [0, 0, 0, 0];
  const cornersW = [0, 0, 0, 0];
  let idx = 0;
  for (const sx of [-1, 1]) {
    for (const sz of [-1, 1]) {
      const cx = sx * hw * c + sz * hl * s;
      const cz = -sx * hw * s + sz * hl * c;
      const w = Math.exp(-(cz + lHalf) / eps);
      cornersX[idx] = cx;
      cornersW[idx] = w;
      idx++;
      wSum += w;
      xNose += w * cx;
      zNose += w * cz;
    }
  }
  xNose /= wSum;
  zNose /= wSum;
  let halfNose = 0;
  for (let i = 0; i < 4; i++) halfNose += cornersW[i] * Math.abs(cornersX[i] - xNose);
  halfNose /= wSum;

  // Rectangular symmetry: downstream stern is opposite the upstream nose.
  const xStern = -xNose;
  const zStern = -zNose;

  const upstreamReach = Math.max(2.5, 1.45 * wEff);
  const wakeLen = clamp(7.5 * wEff + 0.5 * lEff, 18, 90);
  const vLen = 0.85 * wakeLen + 0.6 * lEff;
  const bowThick = Math.max(1.2, 0.55 * wEff);
  const sideThick = Math.max(0.75, 0.28 * wEff);
  const lateralReach = Math.max(
    wHalf + upstreamReach,
    Math.abs(xNose) + halfNose + KELVIN_TAN * vLen + Math.max(3.5, 1.35 * wEff),
    Math.abs(xStern) + wHalf * Math.sqrt(3.8) + Math.max(3.5, 1.35 * wEff),
  );

  return {
    px, pz, hw, hl, c, s,
    wHalf, lHalf, wEff, lEff,
    xNose, zNose, halfNose,
    xStern, zStern,
    upstreamReach, wakeLen, vLen, bowThick, sideThick,
    minX: px - lateralReach,
    maxX: px + lateralReach,
    minZ: pz - lHalf - upstreamReach,
    maxZ: pz + lHalf + wakeLen,
  };
}

function makeTexture(data, width, height) {
  const map = new T.DataTexture(data, width, height, T.RGBAFormat, T.UnsignedByteType);
  map.minFilter = T.LinearFilter;
  map.magFilter = T.LinearFilter;
  map.wrapS = T.ClampToEdgeWrapping;
  map.wrapT = T.ClampToEdgeWrapping;
  map.flipY = false;
  map.generateMipmaps = false;
  map.colorSpace = T.NoColorSpace;
  map.needsUpdate = true;
  return map;
}

/**
 * Bake static pier-wake foam, turbulence and standing wave slopes into a
 * compact RGBA8 linear-filterable DataTexture (R: foam, G: turbulence,
 * B/A: signed horizontal slope sx/sz with neutral zero at 128).
 *
 * @param {Iterable<{x: number, z: number, width: number, length: number, yaw?: number}>} piers
 * @param {{step?: number, maxDim?: number, maxTexels?: number}} [options]
 * @returns {{map: T.DataTexture, bounds: {minX: number, minZ: number, maxX: number, maxZ: number}, width: number, height: number, step: number, pierCount: number, dispose: () => void}}
 */
export function bakeWakes(piers, options = {}) {
  const list = normalizePiers(piers);
  const minStep = options.step ?? DEFAULT_STEP;
  const maxDim = options.maxDim ?? DEFAULT_MAX_DIM;
  const maxTexels = options.maxTexels ?? DEFAULT_MAX_TEXELS;
  if (!Number.isFinite(minStep) || minStep <= 0) {
    throw new RangeError('bakeWakes options.step must be a finite positive number');
  }

  if (!Number.isSafeInteger(maxDim) || maxDim < 8 ||
      !Number.isSafeInteger(maxTexels) || maxTexels < 64) {
    throw new RangeError('Wake texture budgets must be integers of at least 8 per side and 64 texels');
  }
  if (list.length === 0) {
    const data = new Uint8Array(2 * 2 * 4);
    for (let i = 0; i < data.length; i += 4) {
      data[i + 2] = 128;
      data[i + 3] = 128;
    }
    const map = makeTexture(data, 2, 2);
    return {
      map,
      bounds: Object.freeze({minX: 0, minZ: 0, maxX: 1, maxZ: 1}),
      width: 2,
      height: 2,
      step: minStep,
      pierCount: 0,
      dispose() {
        map.dispose();
      },
    };
  }

  const metrics = list.map(pierMetrics);
  let rawMinX = Infinity, rawMaxX = -Infinity;
  let rawMinZ = Infinity, rawMaxZ = -Infinity;
  for (const m of metrics) {
    if (m.minX < rawMinX) rawMinX = m.minX;
    if (m.maxX > rawMaxX) rawMaxX = m.maxX;
    if (m.minZ < rawMinZ) rawMinZ = m.minZ;
    if (m.maxZ > rawMaxZ) rawMaxZ = m.maxZ;
  }

  const spanX = Math.max(1, rawMaxX - rawMinX);
  const spanZ = Math.max(1, rawMaxZ - rawMinZ);
  const padReserve = BORDER_TEXELS * 2 + 2;
  const innerMaxDim = maxDim - padReserve;
  let step = Math.max(
    minStep,
    spanX / innerMaxDim,
    spanZ / innerMaxDim,
    Math.sqrt((spanX * spanZ) / Math.max(16, maxTexels * 0.92)),
  );

  // Snap world origin to multiples of step so minor pier adjustments do not shift texel phase.
  // Border and rounding costs dominate very narrow rivers. Recheck the
  // snapped dimensions after each adjustment instead of clipping the bank.
  let gx0, gz0, width, height;
  do {
    if (!Number.isFinite(step)) throw new RangeError('Unrepresentable wake extent');
    gx0 = Math.floor(rawMinX / step) - BORDER_TEXELS;
    gz0 = Math.floor(rawMinZ / step) - BORDER_TEXELS;
    width = Math.ceil(rawMaxX / step) + BORDER_TEXELS - gx0;
    height = Math.ceil(rawMaxZ / step) + BORDER_TEXELS - gz0;
    if (width <= maxDim && height <= maxDim && width * height <= maxTexels) break;
    step *= Math.max(width / maxDim, height / maxDim, Math.sqrt(width * height / maxTexels)) * 1.02;
  } while (true);
  const minX = gx0 * step;
  const minZ = gz0 * step;
  const maxX = minX + width * step;
  const maxZ = minZ + height * step;

  if (![minX, minZ, maxX, maxZ].every(Number.isFinite) || minX >= maxX || minZ >= maxZ) {
    throw new RangeError('Unrepresentable wake bounds');
  }
  const count = width * height;
  const foamBuf = new Float32Array(count);
  const turbBuf = new Float32Array(count);
  const sxBuf = new Float32Array(count);
  const szBuf = new Float32Array(count);

  // Splat each pier only over its local wake AABB, leaving a 1-texel neutral border.
  for (const m of metrics) {
    const ix0 = Math.max(1, Math.floor((m.minX - minX) / step));
    const ix1 = Math.min(width - 2, Math.ceil((m.maxX - minX) / step));
    const iz0 = Math.max(1, Math.floor((m.minZ - minZ) / step));
    const iz1 = Math.min(height - 2, Math.ceil((m.maxZ - minZ) / step));

    const {
      px, pz, hw, hl, c, s,
      wHalf, wEff,
      xNose, zNose, halfNose,
      xStern, zStern,
      upstreamReach, wakeLen, vLen, bowThick, sideThick,
    } = m;
    const invBowThick = 1 / bowThick;
    const invSideThick = 1 / sideThick;
    const invWakeLen = 1 / wakeLen;
    const invVLen = 1 / vLen;
    const leeFade = Math.max(1.2, 0.55 * wEff);
    const shearThick = Math.max(1.1, 0.45 * wEff);
    const baseArmW = Math.max(1.1, 0.42 * wEff);
    const vRamp = Math.max(1.2, 0.65 * wEff);
    const wakePad = Math.max(0.6, 0.22 * wEff);

    for (let iz = iz0; iz <= iz1; iz++) {
      const wz = minZ + (iz + 0.5) * step;
      const dz = wz - pz;
      const row = iz * width;

      // Streamwise wake envelopes depend only on dz.
      const sBow = dz - zNose;
      const vActive = sBow > 0 && sBow < vLen;
      let vStream = 0;
      let vFoamStream = 0;
      let armOffset = 0;
      let invArmW = 0;
      if (vActive) {
        const vDecay = Math.exp(-sBow * invVLen * 1.85) * smooth(vLen, vLen * 0.72, sBow);
        vStream = smooth(0, vRamp, sBow) * vDecay;
        vFoamStream = smooth(0, vRamp * 0.85, sBow) * Math.exp(-sBow * invVLen * 2.35) * smooth(vLen, vLen * 0.7, sBow);
        armOffset = halfNose * 0.88 + KELVIN_TAN * sBow;
        invArmW = 1 / (baseArmW + 0.065 * sBow);
      }

      const leeRamp = smooth(zStern - leeFade, zStern + leeFade * 0.7, dz);
      const sTrail = dz > zStern ? dz - zStern : 0;
      const wakeActive = leeRamp > 0 && sTrail < wakeLen;
      let wakeFoamEnv = 0;
      let wakeTurbEnv = 0;
      let invWakeHalfW = 0;
      let shearMerge = 0;
      let wakeCenterX = 0;
      if (wakeActive) {
        const t = sTrail * invWakeLen;
        wakeFoamEnv = leeRamp * Math.exp(-t * 2.75) * smooth(wakeLen, wakeLen * 0.72, sTrail);
        wakeTurbEnv = leeRamp * Math.exp(-t * 1.95) * smooth(wakeLen, wakeLen * 0.78, sTrail);
        invWakeHalfW = 1 / (wHalf * Math.sqrt(1 + 2.8 * t) + wakePad);
        shearMerge = Math.exp(-t * 3.6);
        // Near the stern the wake aligns with the trailing end; further down it settles toward center.
        wakeCenterX = xStern * Math.exp(-t * 2.5);
      }

      const flankProgress = smooth(zNose - 0.5, zStern + leeFade, dz);

      for (let ix = ix0; ix <= ix1; ix++) {
        const wx = minX + (ix + 0.5) * step;
        const dx = wx - px;

        // World -> pier-local coordinates (inverse of Three.js rotation.y).
        const lx = dx * c - dz * s;
        const lz = dx * s + dz * c;
        const qx = Math.abs(lx) - hw;
        const qz = Math.abs(lz) - hl;
        const ox = qx > 0 ? qx : 0;
        const oz = qz > 0 ? qz : 0;
        const dOut = Math.hypot(ox, oz);
        const dIn = Math.min(Math.max(qx, qz), 0);
        const sd = dOut + dIn;
        const d = dOut;

        // World outward normal from pier perimeter.
        let nlx = 0;
        let nlz = 0;
        if (dOut > 1e-5) {
          const clx = clamp(lx, -hw, hw);
          const clz = clamp(lz, -hl, hl);
          nlx = (lx - clx) / dOut;
          nlz = (lz - clz) / dOut;
        } else if (qx > qz) {
          nlx = lx >= 0 ? 1 : -1;
        } else {
          nlz = lz >= 0 ? 1 : -1;
        }
        const nx = nlx * c + nlz * s;
        const nz = -nlx * s + nlz * c;

        // 1. Upstream bow cushion, waterline collar and standing bow wave slope.
        let foam = 0;
        let turb = 0;
        let sx = 0;
        let sz = 0;

        if (d < upstreamReach) {
          const rBow = d * invBowThick;
          const upFace = smooth(-0.15, 0.72, -nz);
          const bowFade = smooth(upstreamReach, upstreamReach * 0.62, d);
          const bowCushion = Math.exp(-rBow * rBow * 1.15) * upFace * bowFade;
          const flankCollar = Math.exp(-d * invSideThick) * 0.52 * bowFade;
          const leeFace = smooth(0.05, 0.8, nz);
          const leeCollar = Math.exp(-d / shearThick) * (0.28 * flankProgress + 0.35 * leeFace) * bowFade;

          foam = Math.max(bowCushion * 0.96, flankCollar, leeCollar * 0.72);
          turb = Math.max(bowCushion * 0.75, flankCollar * 0.7, leeCollar * 0.85);

          // Bow swell slopes outward away from the upstream nose (faded inside solid pier).
          const outMask = smooth(-0.35, 0.45, sd);
          if (outMask > 0 && upFace > 0) {
            const bowSlope = 1.75 * rBow * Math.exp(-0.85 * rBow * rBow) * Math.cos(1.45 * rBow) * upFace * bowFade * outMask;
            sx += nx * bowSlope;
            sz += nz * bowSlope;
          }
        }

        // 2. Diverging Kelvin bow V-wake arms radiating downstream in +z.
        if (vActive) {
          const relX = dx - xNose;
          const armDist = Math.abs(relX) - armOffset;
          const u = armDist * invArmW;
          if (Math.abs(u) < 3.4) {
            const g = Math.exp(-0.5 * u * u);
            const outMask = smooth(-0.25, 0.55, sd);
            const vCrest = Math.exp(-1.15 * u * u);
            const vFoam = 0.52 * vCrest * vFoamStream * outMask;
            const vTurb = 0.62 * g * vStream * outMask;
            foam = foam + vFoam * (1 - foam);
            turb = turb + vTurb * (1 - turb);

            // Wave ridge normal perpendicular to the V-arm: outward across the arm.
            const sideSign = relX >= 0 ? 1 : -1;
            const tilt = Math.sin(2.3 * u) * g * vStream * outMask * 0.88;
            sx += sideSign * KELVIN_COS * tilt;
            sz += -KELVIN_SIN * tilt;
          }
        }

        // 3. Downstream turbulent eddy trail behind the stern along +z.
        if (wakeActive) {
          const xi = Math.abs(dx - wakeCenterX) * invWakeHalfW;
          if (xi < 3.2) {
            const core = Math.exp(-1.15 * xi * xi);
            const twin = Math.exp(-3.4 * (xi - 0.72) * (xi - 0.72)) * shearMerge * 0.42;
            const lat = Math.min(1, core + twin);
            const outMask = smooth(-0.3, 0.35, sd);
            const wFoam = 0.82 * lat * wakeFoamEnv * outMask;
            const wTurb = 0.94 * lat * wakeTurbEnv * outMask;
            foam = foam + wFoam * (1 - foam);
            turb = turb + wTurb * (1 - turb);
          }
        }

        if (foam > 0 || turb > 0 || sx !== 0 || sz !== 0) {
          const cell = row + ix;
          foamBuf[cell] = foamBuf[cell] + foam * (1 - foamBuf[cell]);
          turbBuf[cell] = turbBuf[cell] + turb * (1 - turbBuf[cell]);
          sxBuf[cell] += sx;
          szBuf[cell] += sz;
        }
      }
    }
  }

  const data = new Uint8Array(count * 4);
  for (let i = 0; i < count; i++) {
    const o = i * 4;
    data[o] = Math.round(clamp(foamBuf[i], 0, 1) * 255);
    data[o + 1] = Math.round(clamp(turbBuf[i], 0, 1) * 255);
    // Soft tanh compression keeps overlapping pier V-wakes smooth and bounded.
    data[o + 2] = encodeSigned(Math.tanh(sxBuf[i]));
    data[o + 3] = encodeSigned(Math.tanh(szBuf[i]));
  }

  const map = makeTexture(data, width, height);
  return {
    map,
    bounds: Object.freeze({minX, minZ, maxX, maxZ}),
    width,
    height,
    step,
    pierCount: list.length,
    dispose() {
      map.dispose();
    },
  };
}

/**
 * Sample animated pier-wake foam and additive wave slopes in TSL without any
 * per-pier shader loop.
 *
 * @param {ReturnType<typeof bakeWakes>} bake Baked wake map and world bounds
 * @param {import('three/tsl').ShaderNodeObject} worldXZ TSL vec2 (world.x, world.z) in metres
 * @param {import('three/tsl').ShaderNodeObject | number} time TSL float (seconds)
 * @param {T.Texture} grain Repeating RGBA noise texture (e.g. grainMap() in des-moines/film.mjs)
 * @returns {{foam: import('three/tsl').ShaderNodeObject, slope: import('three/tsl').ShaderNodeObject}}
 */
export function sampleWakes(bake, worldXZ, time, grain) {
  if (!bake || !bake.map || !bake.bounds) {
    throw new TypeError('sampleWakes requires a bake object returned by bakeWakes()');
  }
  if (!grain) {
    throw new TypeError('sampleWakes requires a grain texture');
  }
  if (bake.pierCount === 0) {
    return {foam: float(0), slope: vec2(0, 0)};
  }

  const {minX, minZ, maxX, maxZ} = bake.bounds;
  const spanX = maxX - minX;
  const spanZ = maxZ - minZ;
  const p = vec2(worldXZ);
  const t = float(time);

  const uv = p.sub(vec2(minX, minZ)).div(vec2(spanX, spanZ));
  const edge = uv.min(uv.oneMinus());
  const padU = 1 / Math.max(bake.width, 2);
  const padV = 1 / Math.max(bake.height, 2);
  const inside = smoothstep(0, padU, edge.x).mul(smoothstep(0, padV, edge.y));

  const baked = texture(bake.map, uv);
  const staticFoam = baked.r.mul(inside);
  const turb = baked.g.mul(inside);
  // Exact zero decoding for signed uint8 (128/255 -> 0.0).
  const staticSlope = baked.ba.sub(128 / 255).mul(255 / 127).clamp(-1, 1).mul(inside);

  // Advect multi-scale grain downstream along +z (decreasing v with time shifts features toward +z).
  const uvCoarse = vec2(p.x.mul(0.0009), p.y.sub(t.mul(2.2)).mul(0.00055));
  const n1 = texture(grain, uvCoarse);
  const warp = n1.rg.sub(0.5).mul(vec2(0.004, 0.0025));

  const uvMid = vec2(p.x.mul(0.0024), p.y.sub(t.mul(3.1)).mul(0.0014)).add(warp);
  const n2 = texture(grain, uvMid);

  const uvFine = vec2(p.x.mul(0.0058).add(t.mul(0.0007)), p.y.sub(t.mul(1.5)).mul(0.0042)).sub(warp.mul(0.6));
  const n3 = texture(grain, uvFine);

  // Break outer wake into lacy wisps while preserving a dense bow cushion and stern boil.
  const noiseFoam = n1.r.mul(0.45).add(n2.g.mul(0.35)).add(n3.b.mul(0.2));
  const lace = smoothstep(
    float(0.68).sub(staticFoam.mul(0.72)),
    float(0.96).sub(staticFoam.mul(0.68)),
    noiseFoam,
  );
  const core = smoothstep(0.55, 0.98, staticFoam).mul(n2.r.mul(0.25).add(0.75));
  const foam = lace.mul(smoothstep(0, 0.28, staticFoam)).max(core).clamp(0, 1);

  // Combine subtly animated standing bow/V-wake slopes with downstream turbulent chop.
  const standing = staticSlope.mul(n1.b.mul(0.44).add(0.78)).mul(STANDING_SLOPE_SCALE);
  const eddy = n2.rg.sub(0.5).mul(0.65).add(n3.rg.sub(0.5).mul(0.45)).mul(turb).mul(EDDY_SLOPE_SCALE);
  const slope = standing.add(eddy);

  return {foam, slope};
}
