import assert from 'node:assert/strict';
import test from 'node:test';
import {openScene} from '../../examples/web-graphics/scene-session.mjs';
import {paletteProbe as bytes} from './palette-probe.mjs';

const frame = {width:640, height:480};
const options = {profile:'PAL1', preflight:()=>true};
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
