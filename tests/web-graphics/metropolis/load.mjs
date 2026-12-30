// KERN=<compiler> node tests/web-graphics/metropolis/load.mjs
// Diagnostic CPU timings for the traffic core, including the JS/Wasm call.
// No scene, DOM, rendering or timed snapshot copies. Only 2,048 cars qualify.
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {mkdtempSync,readFileSync,rmSync} from 'node:fs';
import {cpus,tmpdir} from 'node:os';
import {join} from 'node:path';
import {fileURLToPath} from 'node:url';
import {openLibrary} from '../../../examples/wasm64/host.mjs';

const root = fileURLToPath(new URL('../../../',import.meta.url));
const {intervention} = JSON.parse(readFileSync(new URL('traffic.json',import.meta.url)));
const advance = 0, close = 1, reopen = 2, save = 3, restore = 4, verify = 5;

function summarize(values) {
  values.sort((a,b)=>a-b);
  const at = p=>+values[Math.ceil(values.length*p)-1].toFixed(4);
  return {samples:values.length,median:at(.5),p95:at(.95)};
}

function profile(module,cars) {
  const args = ['usize','u32'];
  const lib = openLibrary(module,{state_bytes:[],start:args,run_op:args},'wasm32',
    {state_bytes:'u32',start:null,run_op:'u64'});
  const ptr = lib.reserve(lib.call('state_bytes'));
  lib.call('start',ptr,cars);
  const run = op=>lib.call('run_op',ptr,op);
  function measure(op) {
    const start = performance.now();
    const result = run(op);
    const elapsed = performance.now()-start;
    assert.equal(result,0n);
    return elapsed;
  }
  function repeat(op) {
    run(save);
    const times = [];
    for (let i=0;i<110;i++) {
      run(restore);
      const ms = measure(op);
      if (i>=10) times.push(ms);
    }
    // The last call leaves exactly one intervention applied.
    return summarize(times);
  }
  const ordinary = [], periodic = [];
  let closeMs, reopenMs, digest;
  for (let tick=0;tick<=3600;tick++) {
    if (tick%300===0) {
      digest = String(run(verify));
      if (cars===2048) assert.equal(digest,intervention.find(row=>row.tick===tick).digest);
    }
    if (tick===600) closeMs = repeat(close);
    if (tick===1800) reopenMs = repeat(reopen);
    if (tick===3600) break;
    if (tick<600) run(advance);
    // Every tenth Advance also refreshes lane penalties and all routes.
    else ((tick+1)%10===0 ? periodic : ordinary).push(measure(advance));
  }
  console.log(JSON.stringify({target:'wasm32',opt:'release',node:process.version,cpu:cpus()[0].model,
    cars,seed:42,digest,ordinaryMs:summarize(ordinary),periodicMs:summarize(periodic),closeMs,reopenMs}));
}

const dir = mkdtempSync(join(tmpdir(),'metro-load-'));
try {
  const kern = process.env.KERN || join(dir,'kern');
  if (!process.env.KERN) execFileSync('go',['build','-o',kern,'./cmd/kern'],{cwd:root});
  const out = join(dir,'load.wasm');
  execFileSync(kern,['build','--target=wasm32','--opt=release','-o',out,
    'tests/web-graphics/metropolis/load.kern'],{cwd:root,stdio:'inherit'});
  const module = new WebAssembly.Module(readFileSync(out));
  for (const cars of [600,1200,2048]) profile(module,cars);
} finally { rmSync(dir,{recursive:true,force:true}); }
