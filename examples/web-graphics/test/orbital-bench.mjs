// Run after npm run orbital. Optional argument: a second checkout's scene-session.mjs.
// Both hosts run the same release Wasm, alternating order to reduce warmup bias.
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {pathToFileURL} from 'node:url';
import {openScene} from '../scene-session.mjs';

globalThis.TESTING = true;
const wasm = new WebAssembly.Module(readFileSync(
  new URL('../../../dist/web-graphics/orbital/orbital.wasm', import.meta.url)));
const hosts = [['current', openScene]];
if (process.argv[2]) hosts.push(['reference', (await import(pathToFileURL(process.argv[2]))).openScene]);

function run(open, mission) {
  const s = open(wasm, {profile:'ORB1'});
  const frame = {width:1440, height:900, delta:1/60, controls:{cmd:0, jet:0}};
  const step = (cmd, timing) => {
    frame.controls.cmd = cmd;
    const txn = s.step(frame, timing);
    txn.commit();
    return txn.bytes;
  };
  const setup = step(0);
  const batches = [...s.registry.objects.values()].filter(r => r.op === 5);
  const instances = batches.reduce((sum,r) => sum + r.matrices.length/16, 0);
  const samples = {generation:[], validation:[], total:[]};
  let bytes = 0;
  for (let pass = 0; pass < 11; pass++) {
    step(10 + mission);
    if (mission === 3) step(8); // free drift at real time
    step(mission === 3 ? 2 : 3);
    const startTick = s.summary.ticks;
    for (let i=0; i<1000; i++) {
      const timing = {};
      const start = performance.now();
      const n = step(0, timing);
      if (pass) {
        samples.total.push(performance.now()-start);
        samples.generation.push(timing.generation);
        samples.validation.push(timing.validation);
        bytes += n;
      }
    }
    assert.equal(s.summary.ticks-startTick, 1000);
  }
  const result = {mission, setup, instances, bytesPerFrame:bytes/samples.total.length};
  for (const [key, times] of Object.entries(samples)) {
    times.sort((a,b)=>a-b);
    for (const p of [50,95]) result[key+'P'+p+'Us'] = +(1000*times[Math.floor(times.length*p/100)]).toFixed(2);
  }
  const summary = s.summary;
  s.dispose();
  return {result, summary};
}

for (const mission of [0,3]) {
  let expected;
  for (let round=0; round<(hosts.length === 2 ? 4 : 1); round++) {
    for (const [host, open] of hosts) {
      const {result, summary} = run(open, mission);
      expected ??= summary;
      assert.deepEqual(summary, expected);
      console.log(JSON.stringify({host,round,...result}));
    }
    hosts.reverse();
  }
}
