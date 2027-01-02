import assert from 'node:assert/strict';
import test from 'node:test';
import {
  BufferAttribute,
  BufferGeometry,
  ClampToEdgeWrapping,
  Float32BufferAttribute,
  FloatType,
  InterleavedBuffer,
  InterleavedBufferAttribute,
  LinearFilter,
  NoColorSpace,
  RedFormat,
  Vector3,
} from 'three/webgpu';
import {roofField} from '../illumination/field.mjs';
import {BLOCKER_GRID, blockerField} from './index.mjs';

const DES_MOINES_SUN = new Vector3(-0.535, 0.176, 0.826);

// Build a single indexed BufferGeometry from an array of flat-roofed boxes
// {x0, x1, z0, z1, y}. Each box is represented by its two roof triangles.
function roofBoxes(boxes) {
  const positions = [];
  const indices = [];
  for (const {x0, x1, z0, z1, y} of boxes) {
    const base = positions.length / 3;
    positions.push(
      x0, y, z0,
      x1, y, z0,
      x1, y, z1,
      x0, y, z1,
    );
    indices.push(base, base + 2, base + 1, base, base + 3, base + 2);
  }
  const geometry = new BufferGeometry();
  geometry.setAttribute('position', new Float32BufferAttribute(positions, 3));
  geometry.setIndex(indices);
  return geometry;
}

function cellIndex(x, z, grid = BLOCKER_GRID) {
  const ix = Math.round((x - grid.x0) / grid.step);
  const iz = Math.round((z - grid.z0) / grid.step);
  assert.ok(ix >= 0 && ix < grid.nx, `x=${x} out of grid`);
  assert.ok(iz >= 0 && iz < grid.nz, `z=${z} out of grid`);
  return iz * grid.nx + ix;
}

// Exact continuous analytic blocker height for a single flat-roofed AABB.
function analyticBoxShadow(box, sun, x, z) {
  if (x >= box.x0 && x <= box.x1 && z >= box.z0 && z <= box.z1) return box.y;
  const horiz = Math.hypot(sun.x, sun.z);
  if (horiz === 0) return 0;
  const ux = sun.x / horiz, uz = sun.z / horiz;
  const slope = sun.y / horiz;
  const interval = (p, min, max, d) => {
    if (d === 0) return p >= min && p <= max ? [-Infinity, Infinity] : [Infinity, -Infinity];
    const t0 = (min - p) / d, t1 = (max - p) / d;
    return t0 <= t1 ? [t0, t1] : [t1, t0];
  };
  const [tx0, tx1] = interval(x, box.x0, box.x1, ux);
  const [tz0, tz1] = interval(z, box.z0, box.z1, uz);
  const tEnter = Math.max(tx0, tz0, 0);
  const tExit = Math.min(tx1, tz1);
  if (tEnter > tExit) return 0;
  return Math.max(0, box.y - slope * tEnter);
}

test('returns a RedFormat linear float row-major 512x320 DataTexture on the 4 m Des Moines grid', () => {
  const box = {x0: -500, x1: -460, z0: 100, z1: 140, y: 80};
  const tex = blockerField(roofBoxes([box]), DES_MOINES_SUN);
  assert.equal(tex.isDataTexture, true);
  assert.equal(tex.image.width, 512);
  assert.equal(tex.image.height, 320);
  assert.equal(tex.format, RedFormat);
  assert.equal(tex.type, FloatType);
  assert.equal(tex.minFilter, LinearFilter);
  assert.equal(tex.magFilter, LinearFilter);
  assert.equal(tex.wrapS, ClampToEdgeWrapping);
  assert.equal(tex.wrapT, ClampToEdgeWrapping);
  assert.equal(tex.flipY, false);
  assert.equal(tex.generateMipmaps, false);
  assert.equal(tex.colorSpace, NoColorSpace);
  assert.ok(tex.image.data instanceof Float32Array);
  assert.equal(tex.image.data.length, 512 * 320);

  // Verify row-major indexing: z * 512 + x.
  const data = tex.image.data;
  const ix = (-480 - BLOCKER_GRID.x0) / BLOCKER_GRID.step;
  const iz = (120 - BLOCKER_GRID.z0) / BLOCKER_GRID.step;
  assert.equal(data[iz * 512 + ix], 80);
  assert.equal(data[ix * 320 + iz], 0);
  tex.dispose();
});

test('single box matches exact analytic shadow height, decay slope, and shadow termination', () => {
  const box = {x0: -400, x1: -320, z0: 200, z1: 280, y: 100};
  const tex = blockerField(roofBoxes([box]), DES_MOINES_SUN);
  const data = tex.image.data;
  const horiz = Math.hypot(DES_MOINES_SUN.x, DES_MOINES_SUN.z);
  const ux = DES_MOINES_SUN.x / horiz, uz = DES_MOINES_SUN.z / horiz;
  const slope = DES_MOINES_SUN.y / horiz;

  // Inside the roof footprint.
  assert.equal(data[cellIndex(-360, 240)], 100);

  // Up-sun of the box stays completely unshadowed.
  assert.equal(data[cellIndex(-440, 320)], 0);
  assert.equal(data[cellIndex(-360, 300)], 0);

  // Laterally outside the shadow corridor stays unshadowed.
  assert.equal(data[cellIndex(-500, 0)], 0);
  assert.equal(data[cellIndex(-100, 240)], 0);

  // Down-sun along the centerline leaving the southern face (z = 200, x = -360).
  // Shadow length is 100 / slope ~= 559.16 m; check near, mid, far and past end.
  for (const dz of [4, 20, 80, 200, 360, 460, 520]) {
    const z = 200 - dz;
    const xExact = -360 - dz * (ux / uz);
    const x = Math.round((xExact - BLOCKER_GRID.x0) / BLOCKER_GRID.step) * BLOCKER_GRID.step + BLOCKER_GRID.x0;
    const expected = analyticBoxShadow(box, DES_MOINES_SUN, x, z);
    const actual = data[cellIndex(x, z)];
    assert.ok(
      Math.abs(actual - expected) < 1e-4,
      `dz=${dz} at (${x}, ${z}): actual=${actual} expected=${expected}`,
    );
  }

  // Far past shadow termination (d > H / slope): clamped at 0, never negative.
  const zFar = 200 - 600;
  const xFar = Math.round((-360 - 600 * (ux / uz)) / 4) * 4;
  assert.equal(data[cellIndex(xFar, zFar)], 0);
  assert.ok(data.every(v => Number.isFinite(v) && v >= 0));
  tex.dispose();
});

test('narrow single-cell spire keeps full shadow height without cumulative diffusion', () => {
  // Single-cell footprint centered on (-800, 300): only cell (-800, 300) is covered.
  const spire = {x0: -801, x1: -799, z0: 299, z1: 301, y: 120};
  const tex = blockerField(roofBoxes([spire]), DES_MOINES_SUN);
  const data = tex.image.data;
  const horiz = Math.hypot(DES_MOINES_SUN.x, DES_MOINES_SUN.z);
  const ux = DES_MOINES_SUN.x / horiz, uz = DES_MOINES_SUN.z / horiz;
  const slope = DES_MOINES_SUN.y / horiz;

  // 200 m south along Z (~238 m horizontal distance along sun ray): peak across the
  // two cells bracketing the ray centerline must retain full unattenuated shadow height.
  const dz = 200;
  const z = 300 - dz;
  const xExact = -800 - dz * (ux / uz);
  const x0 = Math.floor((xExact - BLOCKER_GRID.x0) / BLOCKER_GRID.step) * BLOCKER_GRID.step + BLOCKER_GRID.x0;
  const peak = Math.max(data[cellIndex(x0, z)], data[cellIndex(x0 + 4, z)]);
  const expected = 120 - slope * (dz / uz);
  assert.ok(Math.abs(peak - expected) < 1e-3, `spire diffused: peak=${peak}, expected=${expected}`);
  tex.dispose();
});

test('multi-blocker swept max chooses tallest incoming shadow vs closer shorter building', () => {
  const horiz = Math.hypot(DES_MOINES_SUN.x, DES_MOINES_SUN.z);
  const ux = DES_MOINES_SUN.x / horiz, uz = DES_MOINES_SUN.z / horiz;
  const slope = DES_MOINES_SUN.y / horiz;

  // Tall tower A up-sun at (-800..-720, 320..400), height 120 m.
  const tallA = {x0: -800, x1: -720, z0: 320, z1: 400, y: 120};

  // Building B placed 120 m south (along Z) down-sun of A's south face (z = 320):
  // Distance along sun ray is 120 / uz ~= 142.97 m, so A's shadow at B's north
  // face (z = 200) is 120 - slope * 142.97 ~= 94.43 m. Give B height 60 m (< 94.43):
  // A's shadow must sweep completely over B.
  const cxB = Math.round((-760 - 120 * (ux / uz)) / 4) * 4;
  const shortB = {x0: cxB - 32, x1: cxB + 32, z0: 160, z1: 200, y: 60};

  // Building C placed 360 m south of A's south face (z = -40):
  // Distance along sun ray is 360 / uz ~= 428.92 m, so A's shadow at z = -40
  // drops to 120 - slope * 428.92 ~= 43.29 m. Give C height 80 m (> 43.29):
  // C must rise above A's shadow and dominate down-sun of C.
  const cxC = Math.round((-760 - 360 * (ux / uz)) / 4) * 4;
  const midC = {x0: cxC - 32, x1: cxC + 32, z0: -80, z1: -40, y: 80};

  const tex = blockerField(roofBoxes([tallA, shortB, midC]), DES_MOINES_SUN);
  const data = tex.image.data;

  // At B's south edge (z = 160, dz = 160 from A's z = 320), A's shadow is still ~85.91 m > 60 m.
  const xAtB = Math.round((-760 - 160 * (ux / uz)) / 4) * 4;
  const expectedAtB = 120 - slope * (160 / uz);
  assert.ok(expectedAtB > 80);
  assert.ok(Math.abs(data[cellIndex(xAtB, 160)] - expectedAtB) < 1e-3);

  // On C's roof (z = -60), C's own height 80 m exceeds A's incoming shadow (~39 m).
  assert.equal(data[cellIndex(cxC, -60)], 80);

  // 80 m south of C's south face (z = -160), C's shadow (80 - slope * 80 / uz ~= 62.95 m)
  // dominates A's shadow (120 - slope * 480 / uz ~= 17.72 m).
  const xAfterC = Math.round((cxC - 80 * (ux / uz)) / 4) * 4;
  const expectedAfterC = 80 - slope * (80 / uz);
  assert.ok(Math.abs(data[cellIndex(xAfterC, -160)] - expectedAfterC) < 1e-3);
  tex.dispose();
});

test('handles all quadrants, axis-aligned, diagonal, overhead, scale-invariant, and non-indexed inputs', () => {
  const box = {x0: -520, x1: -480, z0: -20, z1: 20, y: 60};
  const geom = roofBoxes([box]);

  // Zenith (overhead) sun: no horizontal shadow casting.
  const overhead = blockerField(geom, new Vector3(0, 1, 0));
  assert.equal(overhead.image.data[cellIndex(-500, 0)], 60);
  assert.equal(overhead.image.data[cellIndex(-476, 0)], 0);
  assert.equal(overhead.image.data[cellIndex(-500, -24)], 0);
  overhead.dispose();

  // Axis-aligned suns along +/-X and +/-Z (exercises both major axes and both signs).
  const slope = 0.25;
  const cases = [
    {sun: new Vector3(-1, slope, 0), probe: [-480 + 40, 0], back: [-520 - 40, 0]},
    {sun: new Vector3(1, slope, 0), probe: [-520 - 40, 0], back: [-480 + 40, 0]},
    {sun: new Vector3(0, slope, 1), probe: [-500, -20 - 40], back: [-500, 20 + 40]},
    {sun: new Vector3(0, slope, -1), probe: [-500, 20 + 40], back: [-500, -20 - 40]},
  ];
  for (const {sun, probe, back} of cases) {
    const tex = blockerField(geom, sun);
    assert.ok(Math.abs(tex.image.data[cellIndex(probe[0], probe[1])] - (60 - slope * 40)) < 1e-4);
    assert.equal(tex.image.data[cellIndex(back[0], back[1])], 0);
    tex.dispose();
  }

  // X-major diagonal in opposite quadrant (+X, +Z) and mirror symmetry with (-X, +Z).
  const sunPosX = new Vector3(0.826, 0.176, 0.535);
  const sunNegX = new Vector3(-0.826, 0.176, 0.535);
  const texPos = blockerField(geom, sunPosX);
  const texNeg = blockerField(geom, sunNegX);
  const cx = -500;
  for (const dx of [20, 60, 120]) {
    for (const dz of [-120, -60, -20, 0]) {
      const a = texPos.image.data[cellIndex(cx - dx, dz)];
      const b = texNeg.image.data[cellIndex(cx + dx, dz)];
      assert.ok(Math.abs(a - b) < 1e-4, `mirror mismatch at dx=${dx}, dz=${dz}: ${a} vs ${b}`);
    }
  }
  texPos.dispose();
  texNeg.dispose();

  // 45-degree diagonal exactness.
  const diag = blockerField(geom, new Vector3(-1, 0.25, 1));
  const expectedDiag = 60 - (0.25 / Math.SQRT2) * (40 * Math.SQRT2);
  assert.ok(Math.abs(diag.image.data[cellIndex(-480 + 40, -20 - 40)] - expectedDiag) < 1e-4);
  diag.dispose();

  // Scale invariance of the sun vector.
  const unitTex = blockerField(geom, DES_MOINES_SUN.clone().normalize());
  const scaledTex = blockerField(geom, DES_MOINES_SUN.clone().multiplyScalar(17.5));
  for (let i = 0; i < unitTex.image.data.length; i++) {
    assert.ok(Math.abs(unitTex.image.data[i] - scaledTex.image.data[i]) < 1e-4);
  }
  unitTex.dispose();
  scaledTex.dispose();

  // Non-indexed geometry produces the exact same field as indexed geometry.
  const nonIndexed = geom.toNonIndexed();
  const indexedTex = blockerField(geom, DES_MOINES_SUN);
  const nonIndexedTex = blockerField(nonIndexed, DES_MOINES_SUN);
  assert.deepEqual(nonIndexedTex.image.data, indexedTex.image.data);
  indexedTex.dispose();
  nonIndexedTex.dispose();

  // Input validation.
  assert.throws(() => blockerField(null, DES_MOINES_SUN), TypeError);
  assert.throws(() => blockerField(geom, new Vector3(0, 0, 0)), RangeError);
  assert.throws(() => blockerField(geom, new Vector3(-0.5, -0.1, 0.8)), RangeError);
  assert.throws(() => blockerField(geom, new Vector3(NaN, 0.2, 0.8)), RangeError);
});

test('Des Moines survey bake matches independent up-sun raymarch', async (t) => {
  const {readFileSync} = await import('node:fs');
  const {gunzipSync} = await import('node:zlib');
  const raw = gunzipSync(readFileSync(new URL('../../des-moines/survey.gz', import.meta.url)));
  const start = 8 + raw.readUInt32LE(0) * 6 + raw.readUInt32LE(4) * 4;
  const vertices = raw.readUInt32LE(start), indices = raw.readUInt32LE(start + 4);
  const at = raw.byteOffset + start + 8;
  const pos = Float32Array.from(new Int16Array(raw.buffer, at, vertices * 6), x => x / 10);
  const geometry = new BufferGeometry();
  geometry.setAttribute('position', new InterleavedBufferAttribute(new InterleavedBuffer(pos, 6), 3, 0));
  geometry.setIndex(new BufferAttribute(new Uint32Array(raw.buffer, at + vertices * 12, indices), 1));

  const t0 = performance.now();
  const tex = blockerField(geometry, DES_MOINES_SUN);
  const elapsedMs = performance.now() - t0;
  const blockers = tex.image.data;

  const {nx, nz, step} = BLOCKER_GRID;
  const roofs = roofField(BLOCKER_GRID, geometry, () => [0, 0, 0]);
  let maxRoof = 0, maxBlocker = 0, shadowedOpen = 0, litOpen = 0;
  for (let i = 0; i < nx * nz; i++) {
    const h = roofs[i * 4];
    const b = blockers[i];
    assert.ok(Number.isFinite(b) && b >= 0);
    assert.ok(b + 1e-5 >= h, `blocker ${b} fell below roof ${h} at cell ${i}`);
    if (h > maxRoof) maxRoof = h;
    if (b > maxBlocker) maxBlocker = b;
    if (h === 0) {
      if (b > 1) shadowedOpen++;
      else if (b === 0) litOpen++;
    }
  }

  assert.ok(maxRoof > 120);
  assert.ok(Math.abs(maxBlocker - maxRoof) < 1e-3);
  assert.ok(shadowedOpen > 10000, `expected broad downtown shadow field, got ${shadowedOpen}`);
  assert.ok(litOpen > 10000, `expected open sunlit space, got ${litOpen}`);
  t.diagnostic(`bake took ${elapsedMs.toFixed(1)} ms`);

  // Cross-check a strided sample of cells against an independent brute-force up-sun raymarch.
  const shift = -DES_MOINES_SUN.x / Math.abs(DES_MOINES_SUN.z);
  const drop = (step * DES_MOINES_SUN.y) / Math.abs(DES_MOINES_SUN.z);
  const maxSteps = Math.ceil(maxRoof / drop);
  let samples = 0, sumError = 0;
  for (let iz = 0; iz < nz; iz += 13) {
    for (let ix = 0; ix < nx; ix += 17) {
      let ref = roofs[(iz * nx + ix) * 4];
      const limit = Math.min(nz - 1 - iz, maxSteps);
      for (let dk = 1; dk <= limit; dk++) {
        const sx = Math.round(ix - dk * shift);
        if (sx < 0 || sx >= nx) break;
        const v = roofs[((iz + dk) * nx + sx) * 4] - dk * drop;
        if (v > ref) ref = v;
      }
      sumError += Math.abs(blockers[iz * nx + ix] - ref);
      samples++;
    }
  }
  const meanError = sumError / samples;
  assert.ok(meanError < 0.5, `mean error vs brute-force up-sun march too high: ${meanError.toFixed(3)} m`);
  tex.dispose();
});
