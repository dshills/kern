import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {existsSync, mkdtempSync, readFileSync, rmSync} from 'node:fs';
import {arch, cpus, endianness, platform, release} from 'node:os';
import {join, resolve} from 'node:path';
import {parseArgs} from 'node:util';
import {openLibrary} from '../../examples/wasm64/host.mjs';
import {encodeInput, SceneRegistry, MAX_BYTES} from '../../examples/web-graphics/scene-protocol.mjs';

const {values:{full,soak}} = parseArgs({options:{full:{type:'boolean'},soak:{type:'boolean'}}});
assert.ok(!(full && soak),'choose --full or --soak');
const warm = soak ? 0 : full ? 120 : 3;
const frames = soak ? 10000 : full ? 1000 : 8;
const pairs = full ? 5 : 1;
const here = import.meta.dirname, root = resolve(here,'../..');
const kern = process.env.KERN || 'kern';
const options = {cwd:here, env:{...process.env,KERN_ROOT:root}};
const payload = 20000*24 + 118206*4;
const updateBytes = count => 16 + count*(payload+24);
const capacity = count => updateBytes(count) + 1024;
const inputs = Buffer.alloc(80*(warm+frames+1));
const inputAt = tick => inputs.subarray(tick*80,tick*80+80);
for (let tick=0; tick<=warm+frames; tick++) {
  encodeInput(inputAt(tick), {tick,setup:tick===0,width:1280,height:720,delta:1/60});
}

// Independent planar forward kinematics. The k-th pivot is the sum of
// rotated unit links preceding it. Rotate the rest offset about that pivot.
function verify(registry, count, tick) {
  for (let actor=0; actor<count; actor++) {
    const {vertices,indices} = registry.objects.get(10+actor);
    assert.equal(vertices.length, 120000);
    assert.equal(indices.length, 118206);
    const phase = (tick+actor*29)%240;
    const angle = 2*Math.atan(0.0125)*Math.min(phase,240-phase)/120;
    let x=0, z=0;
    const links = Array.from({length:64}, (_,j) => {
      x += Math.cos(angle*j)/32;
      z -= Math.sin(angle*j)/32;
      return {x,z,c:Math.cos(angle*(j+1)),s:Math.sin(angle*(j+1))};
    });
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
      for (let row=0; row<100; row++) {
        const start = (row*200+col)*6;
        for (const [i,v] of [px,row/100,pz,nx/norm,0,nz/norm].entries()) {
          assert.ok(Math.abs(vertices[start+i]-v)<1e-5, 'incorrect vertex '+(start+i)+' tick '+tick);
        }
      }
    }
    for (let i=0; i<indices.length; i++) {
      const cell = Math.floor(i/6);
      assert.equal(indices[i],cell+Math.floor(cell/199)+[0,1,201,0,201,200][i%6]);
    }
  }
}

function check(registry, count) {
  assert.equal(registry.retainedBytes, count*payload);
  assert.equal(registry.objects.size, 2+2*count);
  assert.ok(registry.objects.has(1) && registry.objects.has(2));
  for (let i=0; i<count; i++) assert.ok(registry.objects.has(10+i) && registry.objects.has(20+i));
}

function stats(rows) {
  return Object.fromEntries(['evaluate','deform','submit','cpu','registry','step'].slice(0,rows[0].length).map((key,i)=>{
    const a = rows.map(row=>row[i]).sort((a,b)=>a-b);
    assert.ok(a.every(v=>Number.isFinite(v) && v>=0));
    return [key,{median:(a[(a.length-1)>>1]+a[a.length>>1])/2,p95:a[Math.ceil(a.length*.95)-1]}];
  }));
}

function native(exe,count) {
  const config = Buffer.from(new Uint32Array([count,capacity(count),warm,frames]).buffer);
  const bytes = execFileSync(exe,[],{input:Buffer.concat([config,inputs]),maxBuffer:2*MAX_BYTES+1000000});
  const state = bytes.readUInt32LE(0);
  assert.ok(state<=MAX_BYTES);
  let offset = 4;
  const registry = new SceneRegistry();
  for (const tick of [0,warm+frames]) {
    const n = bytes.readUInt32LE(offset+8);
    if (tick) assert.equal(n,updateBytes(count));
    registry.stage(bytes.subarray(offset,offset+n)).commit();
    check(registry,count);
    verify(registry,count,tick);
    offset += n;
  }
  assert.equal(bytes.length-offset,frames*32);
  const rows = Array.from({length:frames},(_,i)=>
    Array.from({length:4},(_,j)=>bytes.readDoubleLE(offset+i*32+j*8)));
  return {state,ms:stats(rows)};
}

function wasm(module,count) {
  const lib = openLibrary(module,{
    state_bytes:[],init:['usize','u32'],evaluate:['usize','u32'],deform:['usize'],
    submit:['usize','usize','usize','u32'],
  },'wasm32',{state_bytes:'u32',init:'i32',evaluate:'i32',deform:'i32',submit:'i32'});
  const state = lib.call('state_bytes'), cap = capacity(count);
  if (state>MAX_BYTES || cap>MAX_BYTES || count*payload>64*1024*1024)
    throw Error('v1 budget refused for '+count+' actors');
  const aligned = Math.ceil(state/16)*16;
  const raw = lib.reserve(aligned+80+cap), input = raw+aligned, output = input+80;
  const dst = lib.view(input,80,16), data = lib.view(output,cap,16);
  const memory = data.buffer.byteLength;
  assert.equal(lib.call('init',raw,count),0);
  const registry = new SceneRegistry(), rows = [];
  for (let tick=0; tick<=warm+frames; tick++) {
    dst.set(inputAt(tick));
    const a = performance.now();
    const e = lib.call('evaluate',raw,tick);
    const b = performance.now();
    const d = lib.call('deform',raw);
    const c = performance.now();
    const n = lib.call('submit',raw,input,output,cap);
    const end = performance.now();
    registry.stage(data.subarray(0,n)).commit();
    const done = performance.now();
    assert.equal(e,0);
    assert.equal(d,0);
    if (tick) assert.equal(n,updateBytes(count));
    assert.equal(data.buffer.byteLength,memory);
    check(registry,count);
    if (!tick || tick===warm+frames || (soak && tick%1000===0)) verify(registry,count,tick);
    if (!soak && tick>warm) rows.push([b-a,c-b,end-c,end-a,done-end,done-a]);
  }
  return {state,memory,ms:soak ? undefined : stats(rows)};
}

assert.equal(endianness(),'LE');
assert.ok(existsSync(join(root,'std/skin.kern')),'this checkout needs std/skin.kern');
const tmp = mkdtempSync(join(here,'.build-'));
try {
  const exe = join(tmp,'native'), file = join(tmp,'scene.wasm');
  const build = (...args) => execFileSync(kern,['build','--opt=release',...args],{...options,stdio:['ignore',2,2]});
  if (!soak) build('--c-source=driver.c','-o',exe,'native.kern','main.kern');
  build('--target=wasm32','--stack-bytes=524288','-o',file,'main.kern');
  const module = new WebAssembly.Module(readFileSync(file));
  const report = {platform:platform(),release:release(),arch:arch(),cpu:cpus()[0].model,node:process.version,
    compiler:JSON.parse(execFileSync(kern,['version'],options)).result,warm,frames,pairs,runs:[]};
  for (const count of [1,4]) {
    for (let pair=1; pair<=pairs; pair++) {
      const order = pair%2 ? ['native','wasm32'] : ['wasm32','native'];
      for (const target of soak ? ['wasm32'] : order) {
        const result = target==='native' ? native(exe,count) : wasm(module,count);
        const run = {count,pair,target,capacity:capacity(count),wire:updateBytes(count),retained:count*payload,...result};
        report.runs.push(run);
        console.error(count,pair,target,result.ms ?? 'memory checks passed');
      }
    }
  }
  console.log(JSON.stringify(report,null,2));
} finally { rmSync(tmp,{recursive:true,force:true}); }
