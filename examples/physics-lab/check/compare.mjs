import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {openLibrary} from '../../wasm64/host.mjs';

const target = process.argv[4] || process.env.TARGET || 'wasm32';
const usize = target === 'wasm64' ? BigInt : Number;
const ref = openLibrary(readFileSync(process.argv[2]), {
  simulate_trace: ['usize','usize','usize','f64','u64']
}, target, {simulate_trace:'usize'});
const lab = openLibrary(readFileSync(process.argv[3]), {
  measure: ['usize','usize','usize','f64','u32']
}, target, {measure:'usize'});
const frames = 12801, summary = 9, stride = summary + 7*64;
const bytes = 64 + 3192*frames, r = ref.reserve(bytes);
const capacity = frames*stride, l = lab.reserve(8*capacity);
function run(steps, strength, panel) {
  const n = (steps+1)*(panel ? summary : stride);
  assert.equal(lab.call('measure',l,usize(capacity),usize(steps),strength,+panel),usize(n));
  const data = lab.view(l,n*8,8);
  return new Float64Array(data.buffer,data.byteOffset,n);
}
function near(a,b,t,i,field) {
  if (!(Math.abs(a-b) <= 1e-10 + 1e-9*Math.max(Math.abs(a),Math.abs(b))))
    assert.fail(`tick ${t} node ${i} ${field}: ${a} vs ${b}`);
}
console.log('model load steps first_tick pieces largest_kg peak_relative_error');
for (const strength of [1,2,3,1.75]) {
  for (const steps of strength===1.75 ? [400,800,1600,3200,6400,12800] : [400,800,1600,3200]) {
    assert.equal(ref.call('simulate_trace',r,usize(bytes),usize(steps),strength,42n),usize(64+(steps+1)*3192));
    const raw = ref.view(r,bytes,8);
    const control = new DataView(raw.buffer,raw.byteOffset,bytes);
    const data = run(steps,strength,false);
    let peak=0;
    for (let t=0;t<=steps;t++) {
      const row=t*stride, base=64+3192*t;
      near(data[row],control.getFloat64(base+8,true),t,0,'lost');
      peak=Math.max(peak,Math.abs(data[row+1]/32-1));
      assert(Math.hypot(data[row+6],data[row+7],data[row+8]) < 1e-10);
      for(let i=0;i<64;i++) {
        const off=row+summary+7*i;
        for(let j=0;j<6;j++) {
          const index=base+56+24*i+8*(j%3)+(j>=3?1536:0);
          near(data[off+j],control.getFloat64(index,true),t,i,j);
        }
        if(data[off+6]!==control.getUint8(base+3128+i)) assert.fail(`damage at ${t}/${i}`);
      }
    }
    assert(peak<0.005);
    const at=steps*stride;
    if(strength!==1.75) {
      assert.equal(data[at+3],[0,21,12,1][strength]);
      assert.equal(data[at+5],[0,5,12,64][strength]);
    }
    console.log('ring',strength,steps,data[at+2],data[at+3],data[at+5],peak);
  }
}
for(const impulse of [0,0.25,0.5,1,2,4,8]) {
  for(const steps of [1600,3200,6400]) {
    const data=run(steps,impulse,true);
    let peak=0;
    for(let t=0;t<=steps;t++) {
      const row=t*summary;
      near(data[row+6],t?3*impulse:0,t,0,'balance x');
      near(data[row+7],0,t,0,'balance y');
      near(data[row+8],0,t,0,'balance z');
      peak=Math.max(peak,Math.abs(data[row+1])/(1.5*impulse*impulse||1));
    }
    const at=steps*summary;
    assert(peak<0.005);
    if (impulse<=2) assert.equal(data[at+2],0);
    if (impulse>=4) assert(data[at+2]>0);
    assert.equal(data[at+4],impulse===8?6:0);
    assert.equal(data[at+3],impulse===8?2:1);
    console.log('panel',impulse,steps,data[at+2],data[at+3],data[at+5],peak);
  }
}
