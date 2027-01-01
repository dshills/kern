// Compares std/skin in this checkout with the one in another commit.
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {cpSync, mkdtempSync, readFileSync, rmSync, writeFileSync} from 'node:fs';
import {arch, cpus, endianness, loadavg, platform, release} from 'node:os';
import {join, resolve} from 'node:path';
import {parseArgs} from 'node:util';
import {openLibrary} from '../../../examples/wasm64/host.mjs';

const {values:{full,base}} = parseArgs({options:{full:{type:'boolean'},base:{type:'string'}}});
assert.ok(base,'name the commit to compare with, as in --base=HEAD~1');
const warm = full ? 30 : 3, frames = full ? 90 : 8, pairs = full ? 15 : 2;
const stages = ['palette','deform','tangents'];
const kinds = {one:1,four:4,mixed:0};
const here = import.meta.dirname, root = resolve(here,'../../..');
const kern = process.env.KERN || 'kern';

const median = values => {
  const a = [...values].sort((x,y)=>x-y);
  return (a[(a.length-1)>>1]+a[a.length>>1])/2;
};
// Each stage's median over the timed frames.
const medians = rows => stages.map((_,i)=>median(rows.map(row=>row[i])));

function native(exe,kind) {
  const bytes = execFileSync(exe,[],{input:Buffer.from(new Uint32Array([kind,warm,frames]).buffer),maxBuffer:1<<24});
  const end = bytes.length-frames*24;
  return {out:bytes.subarray(0,end),
    ms:medians(Array.from({length:frames},(_,f)=>stages.map((_,i)=>bytes.readDoubleLE(end+f*24+i*8))))};
}

function wasm(module,kind) {
  const lib = openLibrary(module,{state_bytes:[],palette_at:[],posed_bytes:[],init:['usize','u32'],call:['usize','u32']},
    'wasm32',{state_bytes:'u32',palette_at:'u32',posed_bytes:'u32',init:'i32',call:'i32'});
  const size = lib.call('state_bytes'), at = lib.call('palette_at'), tail = lib.call('posed_bytes');
  const state = lib.reserve(size);
  assert.equal(lib.call('init',state,kind),0);
  const rows = [];
  for (let frame=0; frame<warm+frames; frame++) {
    const row = stages.map((_,stage)=>{
      const start = performance.now();
      const failed = lib.call('call',state,stage);
      const end = performance.now();
      assert.equal(failed,0);
      return end-start;
    });
    if (frame>=warm) rows.push(row);
  }
  const out = Buffer.concat([lib.view(state+at,at/2),lib.view(state+size-tail,tail)]);
  return {out,ms:medians(rows)};
}

assert.equal(endianness(),'LE');
const tmp = mkdtempSync(join(here,'.build-'));
try {
  // The two trees differ in std/skin.kern alone.
  const old = join(tmp,'base-tree');
  for (const part of ['std','runtime','compiler/backend/llvm/wasm']) cpSync(join(root,part),join(old,part),{recursive:true});
  const commit = execFileSync('git',['rev-parse','--verify',base+'^{commit}'],{cwd:root,encoding:'utf8'}).trim();
  writeFileSync(join(old,'std/skin.kern'),execFileSync('git',['show',commit+':std/skin.kern'],{cwd:root}));
  const built = {};
  for (const [name,tree] of [['base',old],['new',root]]) {
    const exe = join(tmp,name), file = exe+'.wasm';
    const build = (...args) => execFileSync(kern,['build','--opt=release',...args],
      {cwd:here,env:{...process.env,KERN_ROOT:tree},stdio:['ignore',2,2]});
    build('--c-source=driver.c','-o',exe,'native.kern','main.kern');
    build('--target=wasm32','-o',file,'main.kern');
    const module = new WebAssembly.Module(readFileSync(file));
    built[name] = {native:kind=>native(exe,kind),wasm32:kind=>wasm(module,kind)};
  }
  const report = {platform:platform(),release:release(),arch:arch(),cpu:cpus()[0].model,node:process.version,
    compiler:JSON.parse(execFileSync(kern,['version'])).result,base:commit,warm,frames,pairs,load:[loadavg()[0]],rows:[]};
  for (const target of ['native','wasm32']) {
    for (const [mesh,kind] of Object.entries(kinds)) {
      const runs = [];
      for (let pair=0; pair<pairs; pair++) {
        const got = {};
        for (const name of pair%2 ? ['new','base'] : ['base','new']) got[name] = built[name][target](kind);
        assert.ok(got.base.out.equals(got.new.out),`${target} ${mesh}: the results differ`);
        runs.push(got);
      }
      stages.forEach((stage,i)=>{
        const ratios = runs.map(r=>r.new.ms[i]/r.base.ms[i]).sort((a,b)=>a-b);
        const row = {target,mesh,stage,base:median(runs.map(r=>r.base.ms[i])),new:median(runs.map(r=>r.new.ms[i])),
          ratio:median(ratios),low:ratios[0],high:ratios.at(-1),faster:ratios.filter(r=>r<1).length};
        report.rows.push(row);
        console.error(target,mesh,stage,`${row.base.toFixed(4)} -> ${row.new.toFixed(4)} ms, ratio ${row.ratio.toFixed(3)}`,
          `(${row.low.toFixed(3)} to ${row.high.toFixed(3)}), faster in ${row.faster} of ${pairs}`);
      });
    }
  }
  report.load.push(loadavg()[0]);
  console.log(JSON.stringify(report,null,2));
} finally { rmSync(tmp,{recursive:true,force:true}); }
