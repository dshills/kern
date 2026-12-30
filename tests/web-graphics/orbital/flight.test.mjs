import test from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {openScene} from '../../../examples/web-graphics/scene-session.mjs';
import {telemetry} from '../../../examples/web-graphics/scene-orb1.mjs';

function flight(target='wasm32'){
  const name = target==='wasm32'?'orbital':'orbital64';
  const bytes = readFileSync(new URL('../../../dist/web-graphics/orbital/'+name+'.wasm',import.meta.url));
  const session = openScene(bytes,{target,profile:'ORB1'});
  const step = (cmd=0,jet=0,delta=.1)=>{
    session.step({width:1440,height:900,delta,controls:{cmd,jet}}).commit();
    return session.summary;
  };
  step();
  return step;
}

function approach(target,mission,warp) {
  const step = flight(target);
  step(10+mission);
  if(warp) step(8);
  let t=step(3);
  for(let i=0;i<1000 && !t.status;i++) t=step();
  assert.equal(t.status,1);
  assert.ok(t.reserve>0 && Math.hypot(t.x,t.y)<.25 && -t.vz<=.2 && Math.hypot(t.vx,t.vy)<=.08);
  assert.deepEqual(step(),t);
  const {speed,...result}=t;
  return result;
}

for(let i=0;i<3;i++) test('soft capture, deterministic across time scales and targets '+i,()=>{
  const result=approach('wasm32',i,false);
  assert.deepEqual(approach('wasm32',i,true),result);
  assert.deepEqual(approach('wasm64',i,true),result);
});

test('the 60 second prediction follows actual unpowered flight',()=>{
  const step=flight();
  const start=step();
  assert.equal(start.ticks,0);
  step(2);
  for(let i=2;i<=600;i++){
    const t=step();
    if(i%25===0){
      const [x,y,z]=start.path.slice(i/25*3-3);
      assert.ok(Math.hypot(x-t.x,y-t.y,z-t.z)<.002);
    }
  }
  assert.equal(step(2).ticks,3600);
  assert.equal(step().ticks,3600);
});

test('manual takeover, velocity match, fuel and reset',()=>{
  const step=flight();
  step(3);
  assert.equal(step(0,4).pilot,0);
  step(4);
  for(let i=0;i<45;i++) step();
  let t=step();
  assert.ok(Math.hypot(t.vx,t.vy,t.vz)<.001);
  for(let i=0;i<280;i++) t=step(0,1);
  assert.equal(t.reserve,0);
  assert.equal(t.ax,0);
  for(let i=0;i<350 && !t.status;i++) t=step();
  assert.equal(t.status,4);
  assert.equal(step(1).reserve,12);
  for(let i=0;i<150 && !step().status;i++) step(0,32);
  assert.equal(step().status,2);
});

test('too fast despite being centered',()=>{
  const step=flight();
  let t=step(3);
  while(t.z>1 && t.ticks<1800) t=step();
  for(let i=0;i<30 && !t.status;i++) t=step(0,32);
  assert.equal(t.status,3);
});

test('bad commands and malformed summaries are rejected',()=>{
  assert.throws(()=>flight()(9),/controls/);
  assert.throws(()=>flight()(0,128),/controls/);
  assert.throws(()=>telemetry(new Uint8Array(384)),/telemetry/);
});
