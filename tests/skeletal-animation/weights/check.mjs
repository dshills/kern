import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {encodeInput, SceneRegistry} from '../../../examples/web-graphics/scene-protocol.mjs';

const {instance: {exports: e}} = await WebAssembly.instantiate(readFileSync(process.argv[2]),
  {env: {kern_trap(code) { throw Error(String(code)); }}});
const capacity = 2097152;
const size = Math.ceil(e.scene_state_bytes()/16)*16;
const state = e.memory.grow(Math.ceil((size+80+capacity)/65536))*65536;
const memory = e.memory.buffer;
const input = new Uint8Array(memory,state+size,80);
const output = state+size+80;
const registry = new SceneRegistry();
function step(tick) {
  encodeInput(input,{width:800,height:600,tick,setup:tick===0});
  return e.scene_step(state,input.byteOffset,output,capacity);
}

// Read the probe's source arrays independently of the emitted scene records.
const slots = new DataView(memory,state,16000*24);
const posed = new Float32Array(memory,state+slots.byteLength,16000*6);
const body = posed.byteOffset+posed.byteLength;
const indices = new Uint32Array(memory,body+16000*(24+1),96000);
const parts = new Uint32Array(memory,indices.byteOffset+indices.byteLength,5*7);
function share(i,joint) {
  let selected=0, total=0;
  for (let k=0;k<4;k++) {
    const w=slots.getFloat32(i*24+8+4*k,true);
    total+=w;
    if (slots.getUint16(i*24+2*k,true)===joint) selected+=w;
  }
  return selected/total;
}
let peak=0, empty=0;
for (let joint=0;joint<29;joint++) {
  const bytes=step(joint);
  assert.ok(bytes>0 && bytes<=capacity, 'scene_step returned '+bytes);
  peak=Math.max(peak,bytes);
  registry.stage(new Uint8Array(memory,output,bytes)).commit();
  assert.equal(registry.objects.size,17);
  const bands=Array.from({length:5},()=>[]);
  for (let p=0;p<35;p+=7) {
    const [base,,start,count]=parts.subarray(p,p+4);
    for (let i=start;i<start+count;i+=3) {
      const a=base+indices[i], b=base+indices[i+1], c=base+indices[i+2];
      const mean=(share(a,joint)+share(b,joint)+share(c,joint))/3;
      bands[mean===0?0:mean<0.25?1:mean<0.5?2:mean<0.75?3:4].push(a,b,c);
    }
  }
  assert.equal(bands.reduce((n,b)=>n+b.length,0),37920);
  // Muzzle and toe tips are landmarks with no direct influence.
  assert.equal(bands[0].length===37920,[5,13,18,23,28].includes(joint));
  const colors=new Set();
  for (const [b,expected] of bands.entries()) {
    colors.add(registry.objects.get(20+b).color.join(','));
    const node=registry.objects.get(30+b);
    assert.deepEqual([node.parent,node.geometry,node.material],[1,10+b,20+b]);
    const mesh=registry.objects.get(10+b);
    if (!expected.length) {
      assert.deepEqual([...mesh.indices],[0,0,0]);
      empty++;
      continue;
    }
    assert.equal(mesh.indices.length,expected.length);
    for (let i=0;i<expected.length;i++) {
      for (let k=0;k<6;k++) {
        assert.equal(mesh.vertices[6*mesh.indices[i]+k],posed[6*expected[i]+k]);
      }
    }
  }
  assert.equal(colors.size,5);
}
assert.equal(step(29),-3);
// Exercise repeated IDs in slots 2 and 3 at a band boundary. The sum
// is just under one, so an unnormalized implementation misses 50%.
for (let i=0;i<6510;i++) {
  for (let k=0;k<4;k++) {
    slots.setUint16(i*24+2*k,k<2?0:1,true);
    slots.setFloat32(i*24+8+4*k,0.249999,true);
  }
}
registry.stage(new Uint8Array(memory,output,step(1))).commit();
assert.equal(registry.objects.get(13).indices.length,37920);
slots.setFloat32(8,NaN,true);
assert.equal(step(1),-3);
assert.equal(e.memory.buffer,memory);
console.log({joints:29, triangles:12640, peak, empty});
