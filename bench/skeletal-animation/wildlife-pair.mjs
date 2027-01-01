// node bench/skeletal-animation/wildlife-pair.mjs cpu|pal1 before.wasm after.wasm
// Compare release modules from the same driver, outside the browser.
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {openScene} from '../../examples/web-graphics/scene-session.mjs';

const [profile,...paths] = process.argv.slice(2);
assert.ok(['cpu','pal1'].includes(profile) && paths.length === 2);
globalThis.TESTING = true;
const players = paths.map(path => {
  const scene = openScene(readFileSync(path),profile === 'pal1' ? {profile:'PAL1',preflight:()=>true} : {});
  const player = {scene, memory:scene.memoryBytes, timing:{}};
  const stage = scene.registry.stage.bind(scene.registry);
  scene.registry.stage = bytes => {
    player.bytes = bytes;
    return stage(bytes);
  };
  return player;
});
function step(delta,first,pick) {
  const camera = players[0].scene.registry.camera;
  const frame = {width:1200,height:780,eye:camera?.eye,target:camera?.target,delta,pick};
  for (const i of [first,1-first]) {
    const p = players[i];
    p.scene.step(frame,p.timing).commit();
    assert.equal(p.scene.memoryBytes,p.memory);
  }
  const [a,b] = players;
  assert.ok(Buffer.from(a.bytes.buffer,a.bytes.byteOffset,a.bytes.byteLength).equals(b.bytes),
    'scene packets differ');
  return [a.timing.generation*1000,b.timing.generation*1000];
}

const trials = [];
try {
  step(0,0);
  for (let run = 0; run < 6; run++) {
    const samples = [];
    for (let tick = 1; tick <= 1200; tick++) {
      const [a,b] = step(1/60,(tick+run)%2);
      samples.push([a,b,b-a]);
    }
    step(0,run%2,{id:30});
    if (run) trials.push(samples);
  }
} finally {
  for (const p of players) p.scene.dispose();
}
function quantile(values,p) {
  return values.sort((a,b)=>a-b)[Math.ceil(p*values.length)-1];
}
function summarize(p) {
  return ['before','after','pairedDelta'].map((key,i) => {
    const values = trials.map(run=>quantile(run.map(row=>row[i]),p));
    return [key,Number(quantile(values,0.5).toFixed(3))];
  });
}
console.log({profile,memory:players.map(p=>p.memory),
  medianUs:Object.fromEntries(summarize(.5)),p95Us:Object.fromEntries(summarize(.95))});
