import assert from 'node:assert/strict';
import test from 'node:test';
import * as T from 'three/webgpu';
import {float, positionWorld, uniform, vec2, vec3} from 'three/tsl';
import {bakeWakes, sampleWakes} from './index.mjs';

function makeGrain() {
  const pixels = new Uint8Array(64 * 64 * 4);
  let seed = 937;
  for (let i = 0; i < pixels.length; i++) {
    seed = (Math.imul(1664525, seed) + 1013904223) >>> 0;
    pixels[i] = seed >>> 24;
  }
  const grain = new T.DataTexture(pixels, 64, 64);
  grain.wrapS = grain.wrapT = T.RepeatWrapping;
  grain.magFilter = T.LinearFilter;
  grain.minFilter = T.LinearMipmapLinearFilter;
  grain.generateMipmaps = grain.needsUpdate = true;
  return grain;
}

// Bilinear CPU sampler matching GPU ClampToEdge + flipY=false + exact 128 zero bias.
function sampleBaked(bake, wx, wz) {
  const {map, bounds, width, height} = bake;
  const {minX, minZ, maxX, maxZ} = bounds;
  const data = map.image.data;
  const u = (wx - minX) / (maxX - minX);
  const v = (wz - minZ) / (maxZ - minZ);
  const fx = Math.max(0, Math.min(width - 1, u * width - 0.5));
  const fz = Math.max(0, Math.min(height - 1, v * height - 0.5));
  const x0 = Math.floor(fx), x1 = Math.min(width - 1, x0 + 1);
  const z0 = Math.floor(fz), z1 = Math.min(height - 1, z0 + 1);
  const tx = fx - x0, tz = fz - z0;

  const read = (ix, iz, c) => data[(iz * width + ix) * 4 + c] / 255;
  const bilerp = (c) => {
    const a = read(x0, z0, c) * (1 - tx) + read(x1, z0, c) * tx;
    const b = read(x0, z1, c) * (1 - tx) + read(x1, z1, c) * tx;
    return a * (1 - tz) + b * tz;
  };
  const decode = (uVal) => Math.max(-1, Math.min(1, (uVal - 128 / 255) * (255 / 127)));
  return {
    foam: bilerp(0),
    turb: bilerp(1),
    sx: decode(bilerp(2)),
    sz: decode(bilerp(3)),
  };
}

function compileWGSL(bake, grain, worldXZ = positionWorld.xz, timeNode = uniform(0)) {
  const {foam, slope} = sampleWakes(bake, worldXZ, timeNode, grain);
  const mat = new T.MeshBasicNodeMaterial();
  mat.colorNode = vec3(foam, slope.x, slope.y);
  const mesh = new T.Mesh(new T.PlaneGeometry(10, 10), mat);
  const scene = new T.Scene();
  scene.add(mesh);
  const canvas = {style: {}, addEventListener() {}, removeEventListener() {}, getContext: () => null};
  const renderer = new T.WebGPURenderer({canvas});
  renderer._bindings = {getSharedBindGroup: (group) => group};
  const camera = new T.PerspectiveCamera();
  const builder = renderer.backend.createNodeBuilder(mesh, renderer);
  Object.assign(builder, {scene, camera, material: mat});
  builder.build();
  const wgsl = builder.fragmentShader;
  mat.dispose();
  mesh.geometry.dispose();
  return {foam, slope, wgsl};
}

test('returns a compact linear-filterable RGBA8 DataTexture with neutral zero border', () => {
  const bake = bakeWakes([{x: 10, z: -20, width: 4, length: 12, yaw: 0}]);
  const {map, bounds, width, height, step, pierCount} = bake;

  assert.equal(pierCount, 1);
  assert.equal(map.isDataTexture, true);
  assert.equal(map.format, T.RGBAFormat);
  assert.equal(map.type, T.UnsignedByteType);
  assert.equal(map.minFilter, T.LinearFilter);
  assert.equal(map.magFilter, T.LinearFilter);
  assert.equal(map.wrapS, T.ClampToEdgeWrapping);
  assert.equal(map.wrapT, T.ClampToEdgeWrapping);
  assert.equal(map.flipY, false);
  assert.equal(map.generateMipmaps, false);
  assert.equal(map.colorSpace, T.NoColorSpace);
  assert.ok(map.image.data instanceof Uint8Array);
  assert.equal(map.image.data.length, width * height * 4);
  assert.ok(step > 0 && width > 4 && height > 4);
  assert.ok(bounds.maxX > bounds.minX && bounds.maxZ > bounds.minZ);

  // Outer 1-texel border must be strictly neutral [0, 0, 128, 128] so ClampToEdge stays zero.
  const data = map.image.data;
  const checkNeutral = (ix, iz) => {
    const o = (iz * width + ix) * 4;
    assert.deepEqual([data[o], data[o + 1], data[o + 2], data[o + 3]], [0, 0, 128, 128]);
  };
  for (let ix = 0; ix < width; ix++) {
    checkNeutral(ix, 0);
    checkNeutral(ix, height - 1);
  }
  for (let iz = 0; iz < height; iz++) {
    checkNeutral(0, iz);
    checkNeutral(width - 1, iz);
  }

  // Sampling far outside bounds yields exact zero foam, turbulence, and slope.
  const far = sampleBaked(bake, bounds.maxX + 500, bounds.minZ - 500);
  assert.deepEqual(far, {foam: 0, turb: 0, sx: 0, sz: 0});
  bake.dispose();
});

test('single pier produces upstream bow cushion, symmetric Kelvin V-arms, and +z turbulent wake', () => {
  const pier = {x: 0, z: 0, width: 4, length: 14, yaw: 0};
  const bake = bakeWakes([pier]);

  // Strong bow cushion right upstream of the -z nose (z = -7), fading to 0 further upstream.
  const bowClose = sampleBaked(bake, 0, -7.8);
  const bowMid = sampleBaked(bake, 0, -10.5);
  const farUpstream = sampleBaked(bake, 0, -25);
  assert.ok(bowClose.foam > 0.65, `expected strong bow foam, got ${bowClose.foam}`);
  assert.ok(bowClose.foam > bowMid.foam, 'bow foam should decay upstream');
  assert.ok(bowClose.sz < -0.1, `bow wave should tilt outward (-z) ahead of nose, got sz=${bowClose.sz}`);
  assert.equal(farUpstream.foam, 0);
  assert.equal(farUpstream.turb, 0);
  assert.equal(farUpstream.sz, 0);

  // Downstream wake (+z behind stern at z = +7) extends much farther than upstream bow.
  const sternNear = sampleBaked(bake, 0, 10);
  const wakeMid = sampleBaked(bake, 0, 22);
  const wakeFar = sampleBaked(bake, 0, 38);
  assert.ok(sternNear.foam > 0.5, `expected strong stern foam, got ${sternNear.foam}`);
  assert.ok(sternNear.turb > 0.6, `expected strong stern turbulence, got ${sternNear.turb}`);
  assert.ok(sternNear.foam > wakeMid.foam && wakeMid.foam > wakeFar.foam, 'downstream foam should decay along +z');
  assert.ok(wakeMid.foam > 0.1, 'wake should still be active 15 m downstream');
  assert.ok(wakeMid.turb > wakeMid.foam * 0.8, 'turbulence persists as foam thins');

  // Exact left/right mirror symmetry for yaw = 0 across upstream, V-arms and wake.
  for (const [x, z] of [[2.5, -7.5], [6, 5], [10, 18], [4, 24], [8, 12]]) {
    const pos = sampleBaked(bake, x, z);
    const neg = sampleBaked(bake, -x, z);
    assert.ok(Math.abs(pos.foam - neg.foam) < 0.015, `foam asymmetry at (${x},${z})`);
    assert.ok(Math.abs(pos.turb - neg.turb) < 0.015, `turb asymmetry at (${x},${z})`);
    assert.ok(Math.abs(pos.sx + neg.sx) < 0.02, `sx mirror mismatch at (${x},${z}): ${pos.sx} vs ${neg.sx}`);
    assert.ok(Math.abs(pos.sz - neg.sz) < 0.02, `sz mirror mismatch at (${x},${z}): ${pos.sz} vs ${neg.sz}`);
  }

  // Kelvin V-arm check: at sBow = 20 m downstream of nose (z = -7 + 20 = 13),
  // arm sits around x ~= 2 * 0.88 + 20 / sqrt(8) ~= 8.83 m with opposite sx slopes across crest.
  const xArm = 2 * 0.88 + 20 / Math.sqrt(8);
  const armCrest = sampleBaked(bake, xArm, 13);
  const armOuter = sampleBaked(bake, xArm + 1.4, 13);
  const armInner = sampleBaked(bake, xArm - 1.4, 13);
  assert.ok(armCrest.foam > 0.15, `expected V-arm crest foam at x=${xArm.toFixed(1)}, got ${armCrest.foam}`);
  assert.ok(armOuter.sx > 0.1, `expected outward +x slope on outer V-flank, got ${armOuter.sx}`);
  assert.ok(armInner.sx < -0.05, `expected inward -x slope on inner V-flank, got ${armInner.sx}`);

  bake.dispose();
});

test('yaw follows Three.js rotation Y: 90 deg broadside, +/-yaw mirror symmetry, and continuity at 0', () => {
  // 90 deg rotation swaps width=3 and length=16 so the 16 m side faces the +z river flow.
  const aligned = bakeWakes([{x: 0, z: 0, width: 3, length: 16, yaw: 0}]);
  const broadside = bakeWakes([{x: 0, z: 0, width: 3, length: 16, yaw: Math.PI / 2}]);

  // At x = 6 m, z = -2.2 m: well outside aligned pier (halfW = 1.5), right on broadside bow (halfW = 8, halfL = 1.5).
  assert.ok(sampleBaked(broadside, 6, -2.2).foam > 0.65, 'broadside pier bow spans x = +-8 m');
  assert.ok(sampleBaked(aligned, 6, -2.2).foam < 0.1, 'aligned pier is narrow at x = 6 m');

  // Downstream wake at x = 6 m, z = +14 m is much stronger behind the broadside pier.
  assert.ok(sampleBaked(broadside, 6, 14).turb > sampleBaked(aligned, 6, 14).turb + 0.35);

  aligned.dispose();
  broadside.dispose();

  // Mirror symmetry between +yaw and -yaw.
  const posYaw = bakeWakes([{x: 0, z: 0, width: 3.4, length: 18, yaw: Math.PI / 6}]);
  const negYaw = bakeWakes([{x: 0, z: 0, width: 3.4, length: 18, yaw: -Math.PI / 6}]);
  for (const [x, z] of [[-5, -6], [4, -4], [6, 12], [-7, 20], [2, 16]]) {
    const a = sampleBaked(posYaw, x, z);
    const b = sampleBaked(negYaw, -x, z);
    assert.ok(Math.abs(a.foam - b.foam) < 0.025, `yaw mirror foam at (${x},${z})`);
    assert.ok(Math.abs(a.turb - b.turb) < 0.025, `yaw mirror turb at (${x},${z})`);
    assert.ok(Math.abs(a.sx + b.sx) < 0.03, `yaw mirror sx at (${x},${z})`);
    assert.ok(Math.abs(a.sz - b.sz) < 0.03, `yaw mirror sz at (${x},${z})`);
  }
  posYaw.dispose();
  negYaw.dispose();

  // Small yaw perturbation around 0 must remain continuous (no corner-picking discontinuity).
  const y0 = bakeWakes([{x: 0, z: 0, width: 3.4, length: 24, yaw: 0}]);
  const yEps = bakeWakes([{x: 0, z: 0, width: 3.4, length: 24, yaw: 0.0005}]);
  for (const [x, z] of [[-2.5, -12.5], [2.5, -12.5], [-4, 0], [4, 0], [-3, 16], [3, 16]]) {
    const a = sampleBaked(y0, x, z);
    const b = sampleBaked(yEps, x, z);
    assert.ok(Math.abs(a.foam - b.foam) < 0.03, `discontinuity in foam near yaw=0 at (${x},${z})`);
    assert.ok(Math.abs(a.turb - b.turb) < 0.03, `discontinuity in turb near yaw=0 at (${x},${z})`);
  }
  y0.dispose();
  yEps.dispose();
});

test('handles empty piers array and rejects invalid inputs', () => {
  const empty = bakeWakes([]);
  assert.equal(empty.pierCount, 0);
  assert.equal(empty.width, 2);
  assert.equal(empty.height, 2);
  assert.deepEqual(sampleBaked(empty, 0.5, 0.5), {foam: 0, turb: 0, sx: 0, sz: 0});

  const grain = makeGrain();
  const res = sampleWakes(empty, vec2(0, 0), float(0), grain);
  assert.equal(res.foam.isNode, true);
  assert.equal(res.slope.isNode, true);
  const {wgsl} = compileWGSL(empty, grain);
  assert.doesNotMatch(wgsl, /undefined|NaN/);
  // Empty bake skips texture lookups altogether.
  assert.equal((wgsl.match(/textureSample/g) ?? []).length, 0);
  empty.dispose();
  grain.dispose();

  assert.throws(() => bakeWakes(null), TypeError);
  assert.throws(() => bakeWakes([null]), TypeError);
  assert.throws(() => bakeWakes([{x: NaN, z: 0, width: 3, length: 10, yaw: 0}]), RangeError);
  assert.throws(() => bakeWakes([{x: 0, z: 0, width: 0, length: 10, yaw: 0}]), RangeError);
  assert.throws(() => bakeWakes([{x: 0, z: 0, width: 3, length: -5, yaw: 0}]), RangeError);
  assert.throws(() => bakeWakes([{x: 0, z: 0, width: 3, length: 10, yaw: Infinity}]), RangeError);
  assert.throws(() => bakeWakes([], {step: 0}), RangeError);
  assert.throws(() => sampleWakes(null, vec2(0, 0), float(0), makeGrain()), TypeError);
});

test('40 Des Moines bridge piers bake quickly into a compact map and compile to constant-cost WGSL', (t) => {
  // Same 8 river crossings x 5 piers as examples/web-graphics/des-moines/main.kern.
  const spans = [
    [173, -203.5, 145, 0.041, 22],
    [194, -99, 145, 0.038, 21],
    [228, 2, 156, 0.043, 24],
    [275, 155, 158, 0.039, 26],
    [297, 246, 168, 0.0415, 7],
    [315, 305, 192, 0.043, 6],
    [398, 579, 241, -0.002, 41],
    [157, -746, 330, 0.004, 43],
  ];
  const piers = [];
  for (const [cx, cz, spanLen, yaw, deckW] of spans) {
    const c = Math.cos(yaw), s = Math.sin(yaw);
    for (let j = 1; j < 6; j++) {
      const localX = (j / 6 - 0.5) * spanLen;
      piers.push({
        x: cx + localX * c,
        z: cz - localX * s,
        width: 3.4,
        length: deckW - 2.5,
        yaw,
      });
    }
  }
  assert.equal(piers.length, 40);

  const t0 = performance.now();
  const bakeMany = bakeWakes(piers);
  const elapsedMs = performance.now() - t0;
  t.diagnostic(`baked 40 piers into ${bakeMany.width}x${bakeMany.height} (step=${bakeMany.step.toFixed(2)} m) in ${elapsedMs.toFixed(1)} ms`);

  // Compact texture budget and fast one-time JS bake.
  assert.ok(bakeMany.width * bakeMany.height <= 768 * 1024);
  assert.ok(bakeMany.map.image.data.byteLength <= 3.1 * 1024 * 1024);

  // Spot-check that wakes exist at both the northernmost and southernmost crossings.
  const north = piers.find((p) => p.z < -700);
  const south = piers.find((p) => p.z > 550);
  assert.ok(sampleBaked(bakeMany, north.x, north.z + north.length * 0.5 + 4).foam > 0.35);
  assert.ok(sampleBaked(bakeMany, south.x, south.z + south.length * 0.5 + 4).foam > 0.35);

  // Compile sampleWakes for 1 pier vs 40 piers to prove constant shader cost and zero per-pier loops.
  const bakeOne = bakeWakes([piers[0]]);
  const grain = makeGrain();
  const one = compileWGSL(bakeOne, grain, positionWorld.xz, uniform(0));
  const many = compileWGSL(bakeMany, grain, positionWorld.xz, uniform(0));

  for (const [label, res] of [['1 pier', one], ['40 piers', many]]) {
    assert.equal(res.foam.isNode, true, label);
    assert.equal(res.slope.isNode, true, label);
    assert.doesNotMatch(res.wgsl, /undefined|NaN/, label);
    assert.doesNotMatch(res.wgsl, /\b(for|while|loop)\b/, `${label}: shader must not contain a loop`);
    // Exactly 1 baked wake map lookup + 3 multi-scale grain lookups = 4 textureSample calls.
    assert.equal((res.wgsl.match(/textureSample/g) ?? []).length, 4, `${label}: expected 4 texture samples`);
  }

  // Verify uniform vec2 worldXZ and numeric time also compile cleanly.
  const custom = compileWGSL(bakeOne, grain, uniform(new T.Vector2(173, -190)), 3.5);
  assert.doesNotMatch(custom.wgsl, /undefined|NaN/);

  // Compact custom budget option stays within requested texel/dimension caps.
  const compact = bakeWakes(piers, {maxTexels: 65536, maxDim: 512});
  assert.ok(compact.width <= 512 && compact.height <= 512);
  assert.ok(compact.width * compact.height <= 65536);
  compact.dispose();

  bakeOne.dispose();
  bakeMany.dispose();
  grain.dispose();
});

test('snapped wake grid fits narrow budgets without cropping distant piers', () => {
  const piers = [-5000, 5000].map(x => ({x, z: 0, width: 3, length: 6}));
  for (const options of [{maxDim: 7}, {maxDim: Infinity}, {maxTexels: 63}, {maxTexels: NaN}]) {
    assert.throws(() => bakeWakes(piers, options), RangeError);
  }
  for (const maxDim of [8, 512]) {
    const bake = bakeWakes(piers, {maxDim, maxTexels: 128});
    assert.ok(bake.width <= maxDim && bake.height <= maxDim && bake.width * bake.height <= 128);
    assert.ok(bake.bounds.minX < -5000 && bake.bounds.maxX > 5000);
    bake.dispose();
  }
  assert.throws(() => bakeWakes([{...piers[0], x: Number.MAX_VALUE}]), RangeError);
});
