import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import test from 'node:test';
import {openScene} from '../../examples/web-graphics/scene-session.mjs';

const frame = {width:640, height:480};
const options = {profile:'PAL1', preflight:()=>true};
const golden = name=>readFileSync(new URL('../../specs/skeletal-animation/palette/golden/'+name+'.bin',import.meta.url));

// Tiny wasm32 producer. Copy setup on tick zero, then require the live
// skinned mesh pick in the v1 input before returning a palette-only frame.
function probe() {
  const setup = golden('setup'), single = golden('single');
  const leb = n=>n < 64 ? [n] : [128 | (n & 127),...leb(n >>> 7)];
  const block = data=>[...leb(data.length),...data];
  const section = (id,...data)=>[id,...block(data)];
  const name = text=>block(Buffer.from(text));
  const fn = (...body)=>block([0,...body,11]);
  const literal = n=>[65,...leb(n)];
  const copy = (src,n)=>[32,2,...literal(src),...literal(n),252,10,0,0,...literal(n)];
  const input = offset=>[32,1,40,2,offset];
  const names = ['scene_version','scene_state_bytes','scene_output_bytes','scene_step'];
  return Uint8Array.of(0,97,115,109,1,0,0,0,
    ...section(0,...name('kern.abi'),2),
    ...section(1,2,96,0,1,127,96,4,127,127,127,127,1,127),
    ...section(3,4,0,0,0,1), ...section(5,1,1,1,2),
    ...section(7,5,...name('memory'),2,0,...names.flatMap((n,i)=>[...name(n),0,i])),
    ...section(10,4,...fn(...literal(4)),...fn(...literal(0)),...fn(...literal(setup.length)),
      ...fn(...input(4),69,4,127,...copy(0,setup.length),5,
        ...input(32),65,12,71,...input(36),65,127,71,114,4,64,0,11,
        ...copy(setup.length,single.length),11)),
    ...section(11,1,0,65,0,11,...block([...setup,...single])));
}
const bytes = probe();
const picked = {...frame,pick:{id:12}};

test('PAL1 requires explicit profile and preflight, then accepts a skinned leaf pick',()=>{
  assert.throws(()=>openScene(bytes),/version/);
  assert.throws(()=>openScene(bytes,{profile:'PAL1'}),/preflight/);
  const session = openScene(bytes,options);
  session.step(frame).commit();
  const before = session.registry.objects.get(11);
  const next = session.step(picked);
  assert.equal(next.bytes,3108);
  assert.equal(session.registry.objects.get(11),before);
  next.commit();
  assert.notEqual(session.registry.objects.get(11).revision,before.revision);
});

test('PAL1 rejects resources and instance numbers before entering Wasm',()=>{
  for (const pick of [{id:11},{id:12,instance:0}]) {
    const session = openScene(bytes,options);
    session.step(frame).commit();
    assert.throws(()=>session.step({...frame,pick}),{code:'FRAME',offset:32});
  }
});

test('failed PAL1 preparation preserves rest pose and retires the session',()=>{
  let previous;
  const session = openScene(bytes,{...options,preflight(candidate) {
    if (!previous) return true;
    assert.notEqual(candidate.objects.get(11).rows,previous.rows);
    return false;
  }});
  session.step(frame).commit();
  previous = session.registry.objects.get(11);
  assert.throws(()=>session.step(picked),/preflight rejected/);
  assert.equal(session.registry.objects.get(11),previous);
  assert.throws(()=>session.step(frame),/preflight rejected/);
});
