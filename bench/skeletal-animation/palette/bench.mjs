import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {existsSync, mkdtempSync, readFileSync, rmSync} from 'node:fs';
import {arch, cpus, endianness, platform, release} from 'node:os';
import {join, resolve} from 'node:path';
import {parseArgs} from 'node:util';
import {openLibrary} from '../../../examples/wasm64/host.mjs';
import {encodeInput, SceneRegistry, MAX_BYTES} from '../../../examples/web-graphics/scene-protocol.mjs';

const {values:{full,soak}} = parseArgs({options:{full:{type:'boolean'},soak:{type:'boolean'}}});
assert.ok(!(full && soak),'choose --full or --soak');
const warm = soak ? 0 : full ? 120 : 3;
const frames = soak ? 10000 : full ? 1000 : 8;
const pairs = full ? 5 : 1;
const here = import.meta.dirname, root = resolve(here,'../../..');
const kern = process.env.KERN || 'kern';
const options = {cwd:here, env:{...process.env,KERN_ROOT:root}};

const VERTS = 20000, INDICES = 118206, JOINTS = 64;
const GEOM_PAYLOAD = VERTS*24 + INDICES*4;
const SKIN_PAYLOAD = VERTS*24;
const PALETTE_PAYLOAD = JOINTS*48;
const RETAINED_LIMIT = 64*1024*1024;
const TOL = 1e-5;

const spec = {
  v1: {
    setupBytes: count => 104 + count*(24 + GEOM_PAYLOAD + 28),
    updateBytes: count => 16 + count*(24 + GEOM_PAYLOAD),
    retainedBytes: count => count*GEOM_PAYLOAD,
  },
  pal1: {
    setupBytes: count => 16 + 52 + 36 + (24 + GEOM_PAYLOAD) + (36 + SKIN_PAYLOAD) +
      count*(20 + (32 + PALETTE_PAYLOAD) + 32),
    updateBytes: count => 16 + count*(20 + PALETTE_PAYLOAD),
    retainedBytes: count => GEOM_PAYLOAD + SKIN_PAYLOAD + count*PALETTE_PAYLOAD,
  },
};
const capacity = (mode, count) => Math.max(spec[mode].setupBytes(count), spec[mode].updateBytes(count)) + 1024;

const inputs = Buffer.alloc(80*(warm+frames+1));
const inputAt = tick => inputs.subarray(tick*80,tick*80+80);
for (let tick=0; tick<=warm+frames; tick++) {
  encodeInput(inputAt(tick), {tick,setup:tick===0,width:1280,height:720,delta:1/60});
}

// Independent planar forward kinematics. The k-th pivot is the sum of
// rotated unit links preceding it. Rotate the rest offset about that pivot.
function analyticLinks(tick, actor) {
  const phase = (tick+actor*29)%240;
  const angle = 2*Math.atan(0.0125)*Math.min(phase,240-phase)/120;
  let x=0, z=0;
  return Array.from({length:JOINTS}, (_,j) => {
    x += Math.cos(angle*j)/32;
    z -= Math.sin(angle*j)/32;
    return {x,z,c:Math.cos(angle*(j+1)),s:Math.sin(angle*(j+1))};
  });
}

function checkGridIndices(indices) {
  assert.equal(indices.length, INDICES);
  for (let i=0; i<INDICES; i++) {
    const cell = Math.floor(i/6);
    assert.equal(indices[i], cell+Math.floor(cell/199)+[0,1,201,0,201,200][i%6]);
  }
}

function verifyDeformed(vertices, tick, actor) {
  assert.equal(vertices.length, VERTS*6);
  const links = analyticLinks(tick, actor);
  let maxPos = 0, maxNorm = 0;
  for (let col=0; col<200; col++) {
    let px=0, pz=0, nx=0, nz=0;
    for (const [k,w] of [1/8,3/8,3/8,1/8].entries()) {
      const j = Math.floor(col*61/200)+k, link = links[j];
      const dx = col/100 - (j+1)/32;
      px += w*(link.x+dx*link.c);
      pz += w*(link.z-dx*link.s);
      nx += w*link.s;
      nz += w*link.c;
    }
    const norm = Math.hypot(nx,nz);
    const expN = [nx/norm, 0, nz/norm];
    for (let row=0; row<100; row++) {
      const start = (row*200+col)*6;
      const expP = [px, row/100, pz];
      for (let i=0; i<3; i++) {
        const dp = Math.abs(vertices[start+i]-expP[i]);
        const dn = Math.abs(vertices[start+3+i]-expN[i]);
        assert.ok(dp < TOL, 'incorrect position '+(start+i)+' tick '+tick);
        assert.ok(dn < TOL, 'incorrect normal '+(start+3+i)+' tick '+tick);
        if (dp > maxPos) maxPos = dp;
        if (dn > maxNorm) maxNorm = dn;
      }
    }
  }
  return {maxPos, maxNorm};
}

// Reconstruct model-space deformed vertices from committed PAL1 registry state
// using the PAL1 3x4 row-dot and linear-blend specification.
function deformFromPal1(geom, skin, palette) {
  const {vertices} = geom, {joints,weights} = skin, {rows} = palette;
  const out = new Float32Array(VERTS*6);
  for (let v=0; v<VERTS; v++) {
    const vi = v*6, ii = v*4;
    const vx = vertices[vi], vy = vertices[vi+1], vz = vertices[vi+2];
    const vnx = vertices[vi+3], vny = vertices[vi+4], vnz = vertices[vi+5];
    let px=0, py=0, pz=0, nx=0, ny=0, nz=0;
    for (let k=0; k<4; k++) {
      const w = weights[ii+k];
      if (!w) continue;
      const r = joints[ii+k]*12;
      px += w*(rows[r]*vx + rows[r+1]*vy + rows[r+2]*vz + rows[r+3]);
      py += w*(rows[r+4]*vx + rows[r+5]*vy + rows[r+6]*vz + rows[r+7]);
      pz += w*(rows[r+8]*vx + rows[r+9]*vy + rows[r+10]*vz + rows[r+11]);
      nx += w*(rows[r]*vnx + rows[r+1]*vny + rows[r+2]*vnz);
      ny += w*(rows[r+4]*vnx + rows[r+5]*vny + rows[r+6]*vnz);
      nz += w*(rows[r+8]*vnx + rows[r+9]*vny + rows[r+10]*vnz);
    }
    const len = Math.hypot(nx,ny,nz);
    out[vi] = px; out[vi+1] = py; out[vi+2] = pz;
    out[vi+3] = nx/len; out[vi+4] = ny/len; out[vi+5] = nz/len;
  }
  return out;
}

function verifyV1(registry, count, tick, capture) {
  let maxPos = 0, maxNorm = 0;
  const snaps = capture ? [] : null;
  for (let actor=0; actor<count; actor++) {
    const {vertices,indices} = registry.objects.get(10+actor);
    const err = verifyDeformed(vertices, tick, actor);
    if (err.maxPos > maxPos) maxPos = err.maxPos;
    if (err.maxNorm > maxNorm) maxNorm = err.maxNorm;
    checkGridIndices(indices);
    if (capture) snaps.push(new Float32Array(vertices));
  }
  return {maxPos, maxNorm, snaps};
}

function verifyPal1(registry, count, tick, capture) {
  const geom = registry.objects.get(3), skin = registry.objects.get(4);
  assert.equal(geom.vertices.length, VERTS*6);
  for (let i=0; i<VERTS; i++) {
    const x = i%200, y = Math.floor(i/200), s = i*6;
    assert.equal(geom.vertices[s], Math.fround(x/100));
    assert.equal(geom.vertices[s+1], Math.fround(y/100));
    assert.equal(geom.vertices[s+2], 0);
    assert.equal(geom.vertices[s+3], 0);
    assert.equal(geom.vertices[s+4], 0);
    assert.equal(geom.vertices[s+5], 1);
  }
  checkGridIndices(geom.indices);
  assert.equal(skin.geometry, 3);
  assert.equal(skin.vertexCount, VERTS);
  assert.equal(skin.jointCount, JOINTS);
  assert.equal(skin.rigLow, 1);
  assert.equal(skin.rigHigh, 0);
  for (let i=0; i<VERTS; i++) {
    const j = Math.floor((i%200)*61/200), s = i*4;
    assert.equal(skin.joints[s], j+1);
    assert.equal(skin.joints[s+1], j+2);
    assert.equal(skin.joints[s+2], j);
    assert.equal(skin.joints[s+3], j+3);
    assert.equal(skin.weights[s], 0.375);
    assert.equal(skin.weights[s+1], 0.375);
    assert.equal(skin.weights[s+2], 0.125);
    assert.equal(skin.weights[s+3], 0.125);
  }
  let maxPalette = 0, maxPos = 0, maxNorm = 0;
  const snaps = capture ? [] : null;
  for (let actor=0; actor<count; actor++) {
    const pal = registry.objects.get(20+actor);
    assert.equal(pal.owner, 10+actor);
    assert.equal(pal.jointCount, JOINTS);
    assert.equal(pal.rigLow, 1);
    assert.equal(pal.rigHigh, 0);
    assert.equal(pal.rows.length, JOINTS*12);
    const links = analyticLinks(tick, actor);
    for (let j=0; j<JOINTS; j++) {
      const {x,z,c,s} = links[j], bx = (j+1)/32;
      const expected = [c,0,s,x-bx*c, 0,1,0,0, -s,0,c,z+bx*s];
      for (let k=0; k<12; k++) {
        const d = Math.abs(pal.rows[j*12+k]-expected[k]);
        assert.ok(d < TOL, 'incorrect palette entry '+j+':'+k+' tick '+tick);
        if (d > maxPalette) maxPalette = d;
      }
    }
    const deformed = deformFromPal1(geom, skin, pal);
    const err = verifyDeformed(deformed, tick, actor);
    if (err.maxPos > maxPos) maxPos = err.maxPos;
    if (err.maxNorm > maxNorm) maxNorm = err.maxNorm;
    if (capture) snaps.push(deformed);
  }
  return {maxPalette, maxPos, maxNorm, snaps};
}

function compareParity(a, b) {
  assert.equal(a.length, b.length);
  let maxPosDiff = 0, maxNormDiff = 0;
  for (let actor=0; actor<a.length; actor++) {
    const va = a[actor], vb = b[actor];
    assert.equal(va.length, vb.length);
    for (let i=0; i<va.length; i+=6) {
      for (let k=0; k<3; k++) {
        const dp = Math.abs(va[i+k]-vb[i+k]);
        const dn = Math.abs(va[i+3+k]-vb[i+3+k]);
        assert.ok(dp < TOL, 'v1/pal1 position parity mismatch');
        assert.ok(dn < TOL, 'v1/pal1 normal parity mismatch');
        if (dp > maxPosDiff) maxPosDiff = dp;
        if (dn > maxNormDiff) maxNormDiff = dn;
      }
    }
  }
  return {maxPosDiff, maxNormDiff};
}

function checkRegistry(mode, registry, count, priorRevisions) {
  assert.equal(registry.retainedBytes, spec[mode].retainedBytes(count));
  assert.ok(registry.objects.has(1) && registry.objects.has(2));
  if (mode === 'v1') {
    assert.equal(registry.objects.size, 2+2*count);
    for (let i=0; i<count; i++) {
      assert.ok(registry.objects.has(10+i) && registry.objects.has(20+i));
    }
    return;
  }
  assert.equal(registry.objects.size, 4+3*count);
  assert.ok(registry.objects.has(3) && registry.objects.has(4));
  for (let i=0; i<count; i++) {
    const pal = registry.objects.get(20+i), leaf = registry.objects.get(30+i);
    assert.ok(registry.objects.has(10+i) && pal && leaf);
    assert.equal(leaf.skin, 4);
    assert.equal(leaf.palette, 20+i);
    assert.notEqual(pal.revision, priorRevisions[i]);
    priorRevisions[i] = pal.revision;
  }
}

function stats(rows, keys) {
  return Object.fromEntries(keys.map((key,i) => {
    const a = rows.map(row => row[i]).sort((x,y) => x-y);
    assert.ok(a.every(v => Number.isFinite(v) && v>=0));
    return [key,{median:(a[(a.length-1)>>1]+a[a.length>>1])/2,p95:a[Math.ceil(a.length*.95)-1]}];
  }));
}

function runMode(mode, module, count) {
  const sigs = mode === 'v1'
    ? {state_bytes:[],init:['usize','u32'],evaluate:['usize','u32'],deform:['usize'],submit:['usize','usize','usize','u32']}
    : {state_bytes:[],init:['usize','u32'],evaluate:['usize','u32'],submit:['usize','usize','usize','u32']};
  const rets = mode === 'v1'
    ? {state_bytes:'u32',init:'i32',evaluate:'i32',deform:'i32',submit:'i32'}
    : {state_bytes:'u32',init:'i32',evaluate:'i32',submit:'i32'};
  const lib = openLibrary(module, sigs, 'wasm32', rets);
  const state = lib.call('state_bytes');
  const setupBytes = spec[mode].setupBytes(count);
  const updateBytes = spec[mode].updateBytes(count);
  const retainedBytes = spec[mode].retainedBytes(count);
  const cap = capacity(mode, count);
  if (state > MAX_BYTES || cap > MAX_BYTES || retainedBytes > RETAINED_LIMIT) {
    throw Error(mode+' budget refused for '+count+' actors');
  }
  const aligned = Math.ceil(state/16)*16;
  const raw = lib.reserve(aligned+80+cap), input = raw+aligned, output = input+80;
  const dst = lib.view(input,80,16), data = lib.view(output,cap,16);
  const memory = data.buffer.byteLength;
  assert.equal(lib.call('init',raw,count), 0);
  const registry = new SceneRegistry(mode === 'pal1' ? {profile:'PAL1'} : {});
  const priorRevisions = Array(count).fill(null);
  const rows = [];
  let maxPos = 0, maxNorm = 0, maxPalette = 0, verifiedTicks = 0;
  const snapshots = {};
  for (let tick=0; tick<=warm+frames; tick++) {
    dst.set(inputAt(tick));
    let e, d=0, n, a, b, c, end, done;
    if (mode === 'v1') {
      a = performance.now();
      e = lib.call('evaluate',raw,tick);
      b = performance.now();
      d = lib.call('deform',raw);
      c = performance.now();
      n = lib.call('submit',raw,input,output,cap);
      end = performance.now();
      registry.stage(data.subarray(0,n)).commit();
      done = performance.now();
    } else {
      a = performance.now();
      e = lib.call('evaluate',raw,tick);
      b = performance.now();
      n = lib.call('submit',raw,input,output,cap);
      end = performance.now();
      registry.stage(data.subarray(0,n)).commit();
      done = performance.now();
    }
    assert.equal(e, 0);
    assert.equal(d, 0);
    assert.equal(n, tick ? updateBytes : setupBytes);
    assert.equal(data.buffer.byteLength, memory);
    checkRegistry(mode, registry, count, priorRevisions);
    const isEndpoint = tick === 0 || tick === warm+frames;
    if (isEndpoint || (soak && tick%1000 === 0)) {
      const check = mode === 'v1'
        ? verifyV1(registry, count, tick, isEndpoint)
        : verifyPal1(registry, count, tick, isEndpoint);
      if (check.maxPos > maxPos) maxPos = check.maxPos;
      if (check.maxNorm > maxNorm) maxNorm = check.maxNorm;
      if (check.maxPalette > maxPalette) maxPalette = check.maxPalette;
      if (isEndpoint) snapshots[tick] = check.snaps;
      verifiedTicks++;
    }
    if (!soak && tick > warm) {
      rows.push(mode === 'v1'
        ? [b-a, c-b, end-c, end-a, done-end, done-a]
        : [b-a, end-b, end-a, done-end, done-a]);
    }
  }
  let ms;
  if (!soak) {
    if (mode === 'v1') {
      ms = stats(rows, ['evaluate','deform','submit','cpu','registry','step']);
    } else {
      const s = stats(rows, ['evaluate','submit','cpu','registry','step']);
      ms = {evaluate:s.evaluate, deform:null, submit:s.submit, cpu:s.cpu, registry:s.registry, step:s.step};
    }
  }
  const checks = mode === 'v1'
    ? {verifiedTicks, maxPosError:maxPos, maxNormError:maxNorm}
    : {verifiedTicks, maxPaletteError:maxPalette, maxPosError:maxPos, maxNormError:maxNorm};
  return {state, capacity:cap, memory, setupBytes, updateBytes, retainedBytes, checks, ms, snapshots};
}

assert.equal(endianness(),'LE');
assert.ok(existsSync(join(root,'std/skin.kern')),'this checkout needs std/skin.kern');
const tmp = mkdtempSync(join(here,'.build-'));
try {
  const build = (out, ...files) => execFileSync(kern,
    ['build','--opt=release','--target=wasm32','--stack-bytes=524288','-o',out,...files],
    {...options,stdio:['ignore',2,2]});
  const v1File = join(tmp,'v1.wasm'), pal1File = join(tmp,'pal1.wasm');
  build(v1File,'workload.kern','v1.kern');
  build(pal1File,'workload.kern','pal1.kern');
  const modules = {
    v1: new WebAssembly.Module(readFileSync(v1File)),
    pal1: new WebAssembly.Module(readFileSync(pal1File)),
  };
  const report = {
    platform:platform(), release:release(), arch:arch(), cpu:cpus()[0].model,
    node:process.version,
    compiler:JSON.parse(execFileSync(kern,['version'],options)).result,
    warm, frames, pairs, runs:[], parity:[],
  };
  for (const count of [1,4]) {
    for (let pair=1; pair<=pairs; pair++) {
      const order = pair%2 ? ['v1','pal1'] : ['pal1','v1'];
      const pairSnapshots = {};
      for (const mode of order) {
        const {snapshots, ...result} = runMode(mode, modules[mode], count);
        pairSnapshots[mode] = snapshots;
        report.runs.push({count, pair, mode, ...result});
        console.error(count, pair, mode, result.ms ?? 'soak checks passed');
      }
      let maxPosDiff = 0, maxNormDiff = 0;
      const ticks = [0, warm+frames];
      for (const tick of ticks) {
        const diff = compareParity(pairSnapshots.v1[tick], pairSnapshots.pal1[tick]);
        if (diff.maxPosDiff > maxPosDiff) maxPosDiff = diff.maxPosDiff;
        if (diff.maxNormDiff > maxNormDiff) maxNormDiff = diff.maxNormDiff;
      }
      report.parity.push({count, pair, ticks, maxPosDiff, maxNormDiff});
    }
  }
  console.log(JSON.stringify(report,null,2));
} finally { rmSync(tmp,{recursive:true,force:true}); }
