// Spacecraft material maps through the Wasm library, and against a native
// build of the same generators. Run surfaces/build.mjs first.
import test from 'node:test';
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {createHash} from 'node:crypto';
import {existsSync, mkdtempSync, readFileSync, rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join, resolve} from 'node:path';
import {openLibrary} from '../../../examples/wasm64/host.mjs';

const root = resolve(import.meta.dirname,'../../..');
const surfaces = join(root,'examples/web-graphics/orbital/surfaces');
const bytes = readFileSync(join(root,'dist/web-graphics/orbital/surfaces/surfaces.wasm'));
const MATERIALS = {solar:0,blanket:1,panel:2};
const SIZES = [64,128,256,512,1024];

function open() {
  return openLibrary(bytes,{
    surface_version:[], surface_bytes:['u32'],
    surface_generate:['u32','u32','u32','usize','u32'],
  },'wasm32',{surface_version:'u32',surface_bytes:'u32',surface_generate:'i32'});
}

const library = open(), room = library.call('surface_bytes',1024), shared = library.reserve(room);
function generate(material,size,seed=7) {
  const n = library.call('surface_bytes',size);
  assert.equal(library.call('surface_generate',material,size,seed,shared,room),n);
  const out = library.view(shared,n).slice();
  return {size,albedo:out.subarray(0,n/2),relief:out.subarray(n/2)};
}
const sha = data => createHash('sha256').update(data).digest('hex');

// The six signals a renderer samples. Height uses both of its bytes.
function signals({albedo,relief}) {
  const pick = (map,c) => i => map[4*i+c];
  return {red:pick(albedo,0),green:pick(albedo,1),blue:pick(albedo,2),
    rough:pick(relief,1),height:i => (relief[4*i]*256+relief[4*i+2])/257};
}

// Mean step between neighboring columns (or rows) a and b.
function step(at,size,a,b,rows) {
  let sum = 0;
  for (let i=0;i<size;i++) sum += Math.abs(rows ? at(a*size+i)-at(b*size+i) : at(i*size+a)-at(i*size+b));
  return sum/size;
}
// How the step across the wrap compares with the largest one inside.
function seam(at,size,rows,width=size) {
  let inside = 0;
  for (let k=1;k<width;k++) inside = Math.max(inside,step(at,size,k-1,k,rows));
  return {wrap:step(at,size,width-1,0,rows),inside};
}

test('the ABI reports sizes and rejects bad arguments without writing',() => {
  const lib = open(), n = lib.call('surface_bytes',64), at = lib.reserve(n+16);
  assert.equal(lib.call('surface_version'),1);
  assert.equal(n,64*64*8);
  for (const size of [0,1,32,65,768,4096,0x80000000,0xffffffff]) {
    assert.equal(lib.call('surface_bytes',size),0);
    assert.equal(lib.call('surface_generate',0,size,7,at,0xffffffff),-2);
  }
  assert.equal(lib.call('surface_bytes',2048),2048*2048*8);
  lib.view(at,n+16).fill(0xa5);
  assert.equal(lib.call('surface_generate',3,64,7,at,n),-2);
  assert.equal(lib.call('surface_generate',0,64,7,0,n),-2);
  assert.equal(lib.call('surface_generate',0,64,7,0xfffffff0,n),-2);
  assert.equal(lib.call('surface_generate',0,64,7,at,n-1),-1);
  assert.ok(lib.view(at,n+16).every(b => b===0xa5));
  assert.equal(lib.call('surface_generate',0,64,7,at,n+16),n);
  assert.ok(lib.view(at,n+16).subarray(n).every(b => b===0xa5),'nothing past the result is touched');
});

test('generation does not grow memory',() => {
  const lib = open(), n = lib.call('surface_bytes',512), at = lib.reserve(n);
  const before = lib.view(at,n).buffer;
  for (const id of Object.values(MATERIALS)) lib.call('surface_generate',id,512,1,at,n);
  // Growing would have detached the buffer.
  assert.equal(lib.view(at,n).buffer,before);
});

for (const [name,id] of Object.entries(MATERIALS)) {
  test(name+' repeats exactly, varies with the seed and is opaque',() => {
    const a = generate(id,256,7), b = generate(id,256,7), c = generate(id,256,8);
    assert.deepEqual(a,b);
    assert.notEqual(sha(a.albedo),sha(c.albedo));
    assert.notEqual(sha(a.relief),sha(c.relief));
    for (let i=3;i<a.albedo.length;i+=4) assert.ok(a.albedo[i]===255 && a.relief[i]===255);
  });

  test(name+' has no seam at any size or seed',() => {
    for (const size of SIZES) for (const seed of size>512 ? [7] : [0,7,0xffffffff]) {
      const maps = generate(id,size,seed);
      for (const [signal,at] of Object.entries(signals(maps))) for (const rows of [false,true]) {
        const {wrap,inside} = seam(at,size,rows);
        assert.ok(wrap<=inside+1e-9,`${name} ${size} seed ${seed} ${signal} ${rows?'rows':'columns'}: ${wrap} > ${inside}`);
      }
    }
  });

  test(name+' keeps its average look at every size',() => {
    const mean = at => size => { let s=0; for(let i=0;i<size*size;i++) s+=at(i); return s/size/size; };
    const reference = generate(id,1024);
    for (const size of SIZES.slice(0,-1)) {
      const maps = generate(id,size);
      for (const key of ['red','green','blue','rough','height']) {
        const d = mean(signals(maps)[key])(size)-mean(signals(reference)[key])(1024);
        assert.ok(Math.abs(d)<5,`${name} ${size} ${key} is off by ${d}`);
      }
    }
  });

  test(name+' height and roughness use a useful range',() => {
    const maps = generate(id,512), {rough,height} = signals(maps);
    for (const [at,least] of [[rough,60],[height,100]]) {
      let lo=255,hi=0,ends=0;
      for (let i=0;i<512*512;i++) { const v=at(i); lo=Math.min(lo,v);hi=Math.max(hi,v);ends+=v<=0||v>=255; }
      assert.ok(hi-lo>=least,`${name} spans ${lo}..${hi}`);
      assert.equal(ends,0,'nothing clips');
    }
  });
}

test('the seam check notices a tile that does not wrap',() => {
  // Drop the right-hand part of a good tile: the new edges no longer meet.
  for (const id of [MATERIALS.blanket]) {
    const maps = generate(id,256), {height} = signals(maps);
    const {wrap,inside} = seam(height,256,false,256-29);
    assert.ok(wrap>inside,`${wrap} <= ${inside}`);
  }
});

test('native and wasm32 builds write the same bytes',t => {
  const kern = process.env.KERN || join(root,'dist/kern-surfaces');
  assert.ok(existsSync(kern),'run surfaces/build.mjs first');
  const dir = mkdtempSync(join(tmpdir(),'surfaces-'));
  try {
    const tool = join(dir,'native'), file = join(dir,'maps.rgba');
    execFileSync(kern,['build','--opt=release','-o',tool,join(import.meta.dirname,'surfaces_native.kern')],{cwd:surfaces});
    const times = execFileSync(tool,[file],{encoding:'utf8'}).trim().split('\n');
    const native = readFileSync(file), n = 512*512*4;
    Object.entries(MATERIALS).forEach(([name,id],i) => {
      const wasm = generate(id,512,7);
      assert.equal(sha(native.subarray(2*i*n,(2*i+1)*n)),sha(wasm.albedo),name+' albedo');
      assert.equal(sha(native.subarray((2*i+1)*n,(2*i+2)*n)),sha(wasm.relief),name+' relief');
      let best = Infinity;
      for (let k=0;k<9;k++) {
        const start = performance.now();
        library.call('surface_generate',id,512,7,shared,room);
        best = Math.min(best,performance.now()-start);
      }
      t.diagnostic(`${name} 512: native ${(times[i]/1000).toFixed(1)} ms, wasm32 ${best.toFixed(1)} ms (fastest of 9)`);
    });
  } finally {
    rmSync(dir,{recursive:true,force:true});
  }
});
