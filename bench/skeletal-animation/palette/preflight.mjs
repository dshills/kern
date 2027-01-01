// Opt-in Node benchmark of directFrame preflight (including shadow fitting)
// for paired v1 and PAL1 skeletal workloads on 1 and 4 actors.
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {existsSync, mkdtempSync, readFileSync, rmSync} from 'node:fs';
import {arch, cpus, endianness, platform, release} from 'node:os';
import {join, resolve} from 'node:path';
import {parseArgs} from 'node:util';
import {openLibrary} from '../../../examples/wasm64/host.mjs';
import {encodeInput, SceneRegistry, MAX_BYTES} from '../../../examples/web-graphics/scene-protocol.mjs';
import {directFrame, project} from '../../../examples/web-graphics/direct/frame.mjs';
import {checkPaletteViews} from '../../../examples/web-graphics/direct/palette-preflight.mjs';
import {identity} from '../../../examples/web-graphics/direct/scene.mjs';
import {mapContent, sameContent, sceneBox} from '../../../examples/web-graphics/direct/shadow.mjs';

import {VERTS, JOINTS, RETAINED_LIMIT, TOL, spec, capacity,
  analyticLinks, checkGridIndices, verifyDeformed, deformFromPal1, INDICES} from './reference.mjs';

const {values:{full, backend, 'no-shadow':noShadow}} = parseArgs({options:{
  full:{type:'boolean', default:false},
  backend:{type:'string', default:'webgpu'},
  'no-shadow':{type:'boolean', default:false},
}});
assert.ok(backend === 'webgpu' || backend === 'webgl2', 'choose --backend=webgpu or --backend=webgl2');
const shadow = !noShadow, otherBackend = backend === 'webgpu' ? 'webgl2' : 'webgpu';
const coldWarm = full ? 10 : 2, cold = full ? 50 : 5;
const warm = full ? 120 : 3, frames = full ? 1000 : 8, pairs = full ? 5 : 1;
const WIDTH = 1280, HEIGHT = 720, ASPECT = WIDTH/HEIGHT;
const here = import.meta.dirname, root = resolve(here, '../../..');
const kern = process.env.KERN || 'kern';
const execOpts = {cwd:here, env:{...process.env, KERN_ROOT:root}};

const TRIANGLES = INDICES/3;
const SUN_ID = 99, SUN_DIR = [-3/7, -6/7, -2/7]; // Exact unit vector (-3,-6,-2)/7.
const METRICS = ['cpu', 'registry', 'transport', 'preflight', 'total'];
const UNIT_NORMAL = [1, 0, 0, 0, 1, 0, 0, 0, 1];

const objectCount = (mode,n) => (mode === 'v1' ? 2 + 2*n : 4 + 3*n) + Number(shadow);
const maxAbsDiff = (a, b) => a.reduce((m, x, i) => Math.max(m, Math.abs(x - b[i])), 0);
const median = arr => {
  const a = [...arr].sort((x, y) => x - y);
  return (a[(a.length - 1) >> 1] + a[a.length >> 1])/2;
};

function makeSunFrame(mode) {
  const buf = new ArrayBuffer(60), v = new DataView(buf);
  [0x4e43534b, mode === 'pal1' ? 4 : 1, 60, 1, 8, 44, SUN_ID, 0].forEach((w, i) => v.setUint32(i*4, w, true));
  [1, 1, 1, 2, ...SUN_DIR].forEach((x, i) => v.setFloat32(32 + i*4, x, true));
  return new Uint8Array(buf);
}
const sunFrames = {v1:makeSunFrame('v1'), pal1:makeSunFrame('pal1')};

const inputs = Buffer.alloc(80*(warm + frames + 1));
const inputAt = tick => inputs.subarray(tick*80, tick*80 + 80);
for (let tick = 0; tick <= warm + frames; tick++) {
  encodeInput(inputAt(tick), {tick, setup:tick === 0, width:WIDTH, height:HEIGHT, delta:1/60});
}

function checkShadowCoverage(vertices, {matrix:m, depth:[offset, scale]}) {
  let maxXY = 0, minD = Infinity, maxD = -Infinity;
  for (let i = 0; i < vertices.length; i += 6) {
    const px = vertices[i], py = vertices[i + 1], pz = vertices[i + 2];
    const lx = m[0]*px + m[4]*py + m[8]*pz + m[12];
    const ly = m[1]*px + m[5]*py + m[9]*pz + m[13];
    const lz = m[2]*px + m[6]*py + m[10]*pz + m[14];
    const xy = Math.max(Math.abs(lx), Math.abs(ly)), d = offset - scale*lz;
    assert.ok(xy < 1 && d > 0 && d < 1, 'vertex outside fitted shadow volume');
    maxXY = Math.max(maxXY, xy); minD = Math.min(minD, d); maxD = Math.max(maxD, d);
  }
  return {maxXY, minD, maxD};
}

function checkStep(mode, registry, frame, count, priorRevisions) {
  assert.equal(registry.retainedBytes, spec[mode].retainedBytes(count));
  assert.equal(registry.objects.size, objectCount(mode,count));
  assert.equal(frame.draws.length, count);
  assert.deepEqual(frame.stats, {draws:count, instances:count, triangles:count*TRIANGLES});
  assert.ok(frame.viewProjection.length === 16 && frame.viewProjection.every(Number.isFinite));
  assert.deepEqual(frame.eye, [0, 0, 5]);
  if (shadow) {
    assert.ok(frame.shadow?.sun === 0 && frame.shadow.size === 2048);
    assert.ok(frame.shadow.matrix.length === 16 && frame.shadow.matrix.every(Number.isFinite));
    assert.ok(frame.shadow.depth.length === 2 && frame.shadow.depth.every(Number.isFinite) && frame.shadow.depth[1] > 0);
  } else {
    assert.equal(frame.shadow, undefined);
  }
  if (mode === 'pal1') {
    for (let i = 0; i < count; i++) {
      const pal = registry.objects.get(20 + i);
      assert.notEqual(pal.revision, priorRevisions[i]);
      priorRevisions[i] = pal.revision;
    }
  }
}

function verifyFrame(mode, registry, frame, count, tick) {
  const otherVP = project(registry.camera, ASPECT, otherBackend);
  if (mode === 'pal1') checkPaletteViews(frame.draws, otherVP, frame.shadow);
  let maxPos = 0, maxNorm = 0, maxPalette = 0, maxBoundSlack = 0;
  let maxLightXY = 0, minLightDepth = Infinity, maxLightDepth = -Infinity;
  const verticesList = [], tightMin = [Infinity, Infinity, Infinity], tightMax = [-Infinity, -Infinity, -Infinity];
  for (let actor = 0; actor < count; actor++) {
    const draw = frame.draws[actor];
    assert.equal(draw.instances, 1);
    assert.deepEqual(draw.world, identity);
    assert.deepEqual(draw.worldNormal, UNIT_NORMAL);
    assert.deepEqual(draw.albedo, [1, 1, 1]);
    assert.equal(draw.roughness, 0.5);
    assert.equal(draw.metalness, 0);
    checkGridIndices(draw.geometry.indices);
    let verts;
    if (mode === 'v1') {
      assert.equal(draw.node.id, 20 + actor);
      assert.equal(draw.geometry.id, 10 + actor);
      assert.equal(draw.skin, undefined);
      verts = draw.geometry.vertices;
    } else {
      assert.deepEqual([draw.node.id, draw.geometry.id, draw.skin.id, draw.palette.id], [30 + actor, 3, 4, 20 + actor]);
      const links = analyticLinks(tick, actor);
      for (let j = 0; j < JOINTS; j++) {
        const {x, z, c, s} = links[j], bx = (j + 1)/32;
        const expected = [c, 0, s, x - bx*c, 0, 1, 0, 0, -s, 0, c, z + bx*s];
        const d = maxAbsDiff(expected, draw.palette.rows.subarray(j*12, j*12 + 12));
        assert.ok(d < TOL, 'palette mismatch tick ' + tick);
        maxPalette = Math.max(maxPalette, d);
      }
      verts = deformFromPal1(draw.geometry, draw.skin, draw.palette);
    }
    const err = verifyDeformed(verts, tick, actor);
    maxPos = Math.max(maxPos, err.maxPos); maxNorm = Math.max(maxNorm, err.maxNorm);
    for (let k = 0; k < 3; k++) {
      tightMin[k] = Math.min(tightMin[k], err.box.min[k]);
      tightMax[k] = Math.max(tightMax[k], err.box.max[k]);
    }
    if (mode === 'pal1') {
      for (const box of [draw.modelBox, draw.worldBox]) {
        for (let k = 0; k < 3; k++) {
          assert.ok(box.min[k] <= err.box.min[k] && err.box.max[k] <= box.max[k], 'PAL1 bound containment failed');
          const slack = Math.max(err.box.min[k] - box.min[k], box.max[k] - err.box.max[k]);
          assert.ok(slack < 0.1, 'PAL1 bound slack too large: ' + slack);
          maxBoundSlack = Math.max(maxBoundSlack, slack);
        }
      }
      for (let k = 0; k < 3; k++) {
        assert.ok(draw.worldBox.min[k] <= draw.modelBox.min[k] && draw.worldBox.max[k] >= draw.modelBox.max[k]);
      }
    }
    if (shadow) {
      const cov = checkShadowCoverage(verts, frame.shadow);
      maxLightXY = Math.max(maxLightXY, cov.maxXY);
      minLightDepth = Math.min(minLightDepth, cov.minD);
      maxLightDepth = Math.max(maxLightDepth, cov.maxD);
    }
    verticesList.push(new Float32Array(verts));
  }
  const [sc, sh] = sceneBox(frame.draws);
  for (let k = 0; k < 3; k++) {
    assert.ok(sc[k] - sh[k] <= tightMin[k] + 1e-6 && tightMax[k] <= sc[k] + sh[k] + 1e-6);
  }
  return {
    maxPos, maxNorm, maxPalette, maxBoundSlack,
    light: shadow ? {maxXY:maxLightXY, minDepth:minLightDepth, maxDepth:maxLightDepth} : null,
    snapshot: {
      camera: registry.camera,
      viewProjection: new Float32Array(frame.viewProjection),
      otherVP,
      ambient: [...frame.ambient],
      toSun: new Float32Array(frame.toSun),
      sun: new Float32Array(frame.sun),
      stats: frame.stats,
      sceneBounds: {min:sc.map((c, k) => c - sh[k]), max:sc.map((c, k) => c + sh[k])},
      shadow: frame.shadow ? {matrix:new Float32Array(frame.shadow.matrix), depth:[...frame.shadow.depth]} : null,
      vertices: verticesList,
    },
  };
}

function comparePairSnapshots(a, b) {
  for (const key of ['camera', 'viewProjection', 'otherVP', 'ambient', 'toSun', 'sun', 'stats']) {
    assert.deepEqual(a[key], b[key]);
  }
  let maxPosDiff = 0, maxNormDiff = 0, maxSceneBoxDelta = 0;
  for (let actor = 0; actor < a.vertices.length; actor++) {
    const va = a.vertices[actor], vb = b.vertices[actor];
    for (let i = 0; i < va.length; i += 6) {
      for (let k = 0; k < 3; k++) {
        const dp = Math.abs(va[i + k] - vb[i + k]), dn = Math.abs(va[i + 3 + k] - vb[i + 3 + k]);
        assert.ok(dp < TOL && dn < TOL, 'v1/pal1 vertex parity mismatch');
        maxPosDiff = Math.max(maxPosDiff, dp); maxNormDiff = Math.max(maxNormDiff, dn);
      }
    }
  }
  for (let k = 0; k < 3; k++) {
    assert.ok(b.sceneBounds.min[k] <= a.sceneBounds.min[k] && b.sceneBounds.max[k] >= a.sceneBounds.max[k]);
    maxSceneBoxDelta = Math.max(maxSceneBoxDelta,
      a.sceneBounds.min[k] - b.sceneBounds.min[k], b.sceneBounds.max[k] - a.sceneBounds.max[k]);
  }
  return {
    maxPosDiff, maxNormDiff, maxSceneBoxDelta,
    ...(shadow ? {
      maxShadowMatrixDiff: maxAbsDiff(a.shadow.matrix, b.shadow.matrix),
      maxShadowDepthDiff: maxAbsDiff(a.shadow.depth, b.shadow.depth),
    } : {}),
  };
}

function stats(rows) {
  return Object.fromEntries(METRICS.map((key, i) => {
    const a = rows.map(r => r[i]).sort((x, y) => x - y);
    assert.ok(a.length > 0 && a.every(v => Number.isFinite(v) && v >= 0));
    return [key, {median:(a[(a.length - 1) >> 1] + a[a.length >> 1])/2, p95:a[Math.ceil(a.length*0.95) - 1]}];
  }));
}

function runMode(mode, module, count) {
  const sigs = {
    state_bytes:[], init:['usize', 'u32'], evaluate:['usize', 'u32'],
    ...(mode === 'v1' ? {deform:['usize']} : {}),
    submit:['usize', 'usize', 'usize', 'u32'],
  };
  const rets = Object.fromEntries(Object.keys(sigs).map(k => [k, k === 'state_bytes' ? 'u32' : 'i32']));
  const lib = openLibrary(module, sigs, 'wasm32', rets);
  const state = lib.call('state_bytes'), cap = capacity(mode, count);
  const setupBytes = spec[mode].setupBytes(count), updateBytes = spec[mode].updateBytes(count);
  const retainedBytes = spec[mode].retainedBytes(count);
  assert.ok(state <= MAX_BYTES && cap <= MAX_BYTES && retainedBytes <= RETAINED_LIMIT);
  const aligned = Math.ceil(state/16)*16;
  const raw = lib.reserve(aligned + 80 + cap), input = raw + aligned, output = input + 80;
  const dst = lib.view(input, 80, 16), data = lib.view(output, cap, 16), memory = data.buffer.byteLength;
  assert.equal(lib.call('init', raw, count), 0);

  const regOpts = mode === 'pal1' ? {profile:'PAL1'} : {};
  const frameOpts = {...regOpts, ...(shadow ? {shadow:true} : {})};
  const checkedTicks = [...new Set([0, ...(warm + frames >= 120 ? [120] : []), warm + frames])];
  const coldRows = [], steadyRows = [], snapshots = {};
  const acc = {
    verifiedTicks:0, maxPos:0, maxNorm:0, maxPalette:0, maxBoundSlack:0,
    maxLightXY:0, minLightDepth:Infinity, maxLightDepth:-Infinity,
  };
  const merge = c => {
    acc.verifiedTicks++;
    acc.maxPos = Math.max(acc.maxPos, c.maxPos);
    acc.maxNorm = Math.max(acc.maxNorm, c.maxNorm);
    acc.maxPalette = Math.max(acc.maxPalette, c.maxPalette);
    acc.maxBoundSlack = Math.max(acc.maxBoundSlack, c.maxBoundSlack);
    if (c.light) {
      acc.maxLightXY = Math.max(acc.maxLightXY, c.light.maxXY);
      acc.minLightDepth = Math.min(acc.minLightDepth, c.light.minDepth);
      acc.maxLightDepth = Math.max(acc.maxLightDepth, c.light.maxDepth);
    }
  };

  let registry, priorRevisions, lastShadow = null;
  for (let trial = 0; trial < coldWarm + cold; trial++) {
    registry = new SceneRegistry(regOpts);
    priorRevisions = Array(count).fill(null);
    dst.set(inputAt(0));
    const a = performance.now();
    const ev = lib.call('evaluate', raw, 0);
    const df = mode === 'v1' ? lib.call('deform', raw) : 0;
    const n = lib.call('submit', raw, input, output, cap);
    const b = performance.now();
    registry.stage(data.subarray(0, n)).commit();
    const c = performance.now();
    if (shadow) registry.stage(sunFrames[mode]).commit();
    const d = performance.now();
    const frame = directFrame(registry, WIDTH, HEIGHT, backend, frameOpts);
    const e = performance.now();
    assert.deepEqual([ev, df, n, data.buffer.byteLength], [0, 0, setupBytes, memory]);
    checkStep(mode, registry, frame, count, priorRevisions);
    if (trial === 0 && mode === 'pal1') assert.throws(() => directFrame(registry, WIDTH, HEIGHT, backend), /PAL1/);
    if (trial === 0 || trial === coldWarm + cold - 1) {
      const check = verifyFrame(mode, registry, frame, count, 0);
      merge(check);
      if (trial === coldWarm + cold - 1) {
        snapshots[0] = check.snapshot;
        if (shadow) lastShadow = mapContent(frame);
      }
    }
    if (trial >= coldWarm) coldRows.push([b - a, c - b, c - a, e - d, (c - a) + (e - d)]);
  }

  for (let tick = 1; tick <= warm + frames; tick++) {
    dst.set(inputAt(tick));
    const a = performance.now();
    const ev = lib.call('evaluate', raw, tick);
    const df = mode === 'v1' ? lib.call('deform', raw) : 0;
    const n = lib.call('submit', raw, input, output, cap);
    const b = performance.now();
    const stage = registry.stage(data.subarray(0, n));
    const c = performance.now();
    const frame = directFrame(stage.candidate, WIDTH, HEIGHT, backend, frameOpts);
    const d = performance.now();
    stage.commit();
    const e = performance.now();
    assert.deepEqual([ev, df, n, data.buffer.byteLength], [0, 0, updateBytes, memory]);
    checkStep(mode, registry, frame, count, priorRevisions);
    if (shadow) {
      const content = mapContent(frame);
      assert.ok(!sameContent(lastShadow, content), 'shadow map failed to invalidate at tick ' + tick);
      lastShadow = content;
    }
    if (checkedTicks.includes(tick)) {
      const check = verifyFrame(mode, registry, frame, count, tick);
      merge(check);
      snapshots[tick] = check.snapshot;
    }
    if (tick > warm) {
      const cpu = b - a, reg = (c - b) + (e - d);
      steadyRows.push([cpu, reg, cpu + reg, d - c, e - a]);
    }
  }

  return {
    state, capacity:cap, memory, setupBytes, updateBytes, retainedBytes,
    checks: {
      verifiedTicks:acc.verifiedTicks, maxPosError:acc.maxPos, maxNormError:acc.maxNorm,
      ...(mode === 'pal1' ? {maxPaletteError:acc.maxPalette, maxBoundSlack:acc.maxBoundSlack} : {}),
      ...(shadow ? {maxLightXY:acc.maxLightXY, minLightDepth:acc.minLightDepth, maxLightDepth:acc.maxLightDepth} : {}),
    },
    coldMs:stats(coldRows), steadyMs:stats(steadyRows), snapshots, checkedTicks,
  };
}

assert.equal(endianness(), 'LE');
assert.ok(existsSync(join(root, 'std/skin.kern')), 'this checkout needs std/skin.kern');
const tmp = mkdtempSync(join(here, '.preflight-'));
try {
  const build = (out, ...files) => execFileSync(kern,
    ['build', '--opt=release', '--target=wasm32', '--stack-bytes=524288', '-o', out, ...files],
    {...execOpts, stdio:['ignore', 2, 2]});
  const v1File = join(tmp, 'v1.wasm'), pal1File = join(tmp, 'pal1.wasm');
  build(v1File, 'workload.kern', 'v1.kern');
  build(pal1File, 'workload.kern', 'pal1.kern');
  const modules = {
    v1: new WebAssembly.Module(readFileSync(v1File)),
    pal1: new WebAssembly.Module(readFileSync(pal1File)),
  };
  const report = {
    platform:platform(), release:release(), arch:arch(), cpu:cpus()[0].model,
    node:process.version,
    compiler:JSON.parse(execFileSync(kern, ['version'], execOpts)).result,
    backend, shadow, width:WIDTH, height:HEIGHT,
    coldWarm, cold, warm, frames, pairs, runs:[], parity:[], summary:[],
  };
  for (const count of [1, 4]) {
    for (let pair = 1; pair <= pairs; pair++) {
      const pairSnapshots = {};
      let ticks;
      for (const mode of pair%2 ? ['v1', 'pal1'] : ['pal1', 'v1']) {
        const {snapshots, checkedTicks, ...result} = runMode(mode, modules[mode], count);
        pairSnapshots[mode] = snapshots; ticks = checkedTicks;
        report.runs.push({count, pair, mode, ...result});
        console.error(count, pair, mode, 'cold:', result.coldMs.preflight, 'steady:', result.steadyMs.preflight);
      }
      const diffs = ticks.map(t => comparePairSnapshots(pairSnapshots.v1[t], pairSnapshots.pal1[t]));
      const pickMax = k => Math.max(...diffs.map(d => d[k]));
      report.parity.push({
        count, pair, ticks,
        maxPosDiff:pickMax('maxPosDiff'), maxNormDiff:pickMax('maxNormDiff'),
        maxSceneBoxDelta:pickMax('maxSceneBoxDelta'),
        ...(shadow ? {
          maxShadowMatrixDiff:pickMax('maxShadowMatrixDiff'),
          maxShadowDepthDiff:pickMax('maxShadowDepthDiff'),
        } : {}),
      });
    }
  }
  for (const count of [1, 4]) for (const mode of ['v1', 'pal1']) {
    const group = report.runs.filter(r => r.count === count && r.mode === mode);
    const agg = field => Object.fromEntries(METRICS.map(k => [k, {
      median:median(group.map(r => r[field][k].median)),
      p95:median(group.map(r => r[field][k].p95)),
    }]));
    report.summary.push({count, mode, coldMs:agg('coldMs'), steadyMs:agg('steadyMs')});
  }
  console.log(JSON.stringify(report, null, 2));
} finally { rmSync(tmp, {recursive:true, force:true}); }
