// node --test tests/web-graphics/metropolis/transport.test.mjs
import {test} from 'node:test';
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {mkdtempSync, readFileSync, rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {fileURLToPath} from 'node:url';
import {openScene} from '../../../examples/web-graphics/scene-session.mjs';
import {decodeSummary, encodeCommand} from '../../../examples/web-graphics/scene-met1.mjs';

const cwd = fileURLToPath(new URL('../../../', import.meta.url));
const size = {width:900,height:600};
const magic = 0x3154454d;
const vector = [magic,1,0,42,0,166,0,2048,0,0,0,0,0,0,0,0,1,0,0,0xffffffff,0,0,0,0];

test('MET1 wire fields are independent of host layout', () => {
  const input = Buffer.alloc(96,0xff);
  const request = encodeCommand(input,42,null,{});
  assert.equal(input.subarray(0,16).toString('hex'), '4d45543101000000010000002a000000');
  const data = Buffer.alloc(96);
  vector.forEach((v,i) => data.writeUInt32LE(v,i*4));
  const initial = decodeSummary(data,request);
  assert.ok(Object.isFrozen(initial));
  assert.equal(initial.digest_hi,0xffffffff);
  assert.equal(initial.cars,2048);
  const idle = encodeCommand(input,42,initial,{});
  assert.equal(input.subarray(0,16).toString('hex'),'4d455431000000000000000000000000');
  assert.deepEqual(decodeSummary(data,idle,initial),initial);
  for (let length=0;length<96;length++) {
    assert.throws(()=>decodeSummary(data.subarray(0,length),request),/Truncated/);
  }
  for (const [index,value] of [[0,0],[1,0],[1,2],[2,4],[3,0],[4,1],[5,348],[6,348],
      [7,2047],[8,2049],[9,115201],[11,1],[12,1201],[13,1201],[16,3],[17,2],
      [20,1],[21,1],[22,1],[23,1]]) {
    const copy = Buffer.from(data);
    copy.writeUInt32LE(value,index*4);
    assert.throws(()=>decodeSummary(copy,request),/MET1/);
  }
  for (const command of [{op:0},{op:1},{op:8},{op:7,arg:1},{op:2,arg:-1}]) {
    assert.throws(()=>encodeCommand(input,42,initial,{command}),/Invalid/);
  }
  assert.throws(()=>encodeCommand(input,42,initial,{command:{op:7},delta:.1}),/Invalid/);
  assert.throws(()=>encodeCommand(input,42,initial,{command:{op:2},pick:{id:1}}),/Invalid/);
  assert.throws(()=>encodeCommand(input,42,{seq:0xffffffff},{command:{op:2}}),/exhausted/);
});

function checkRaw(module,target) {
  const {exports:e} = new WebAssembly.Instance(module,{env:{kern_trap(){throw Error('unexpected trap');}}});
  const word = target==='wasm32' ? Number : BigInt;
  const state = Number(e.memory.grow(word(1))) * 65536;
  const input = state+Math.ceil(e.scene_state_bytes()/16)*16, output = input+96;
  const inBytes = Buffer.from(e.memory.buffer,input,96);
  const outBytes = Buffer.from(e.memory.buffer,output,e.scene_output_bytes());
  const step = (a=state,b=input,c=output,cap=outBytes.length) => e.scene_step(word(a),word(b),word(c),cap);
  // Write independently of both JS encoders, including the inner v1 setup.
  [magic,1,1,42,1,0,1,0,900,600,0,0,0,0xffffffff,0,0,0x40a00000].forEach((v,i)=>inBytes.writeUInt32LE(v,i*4));
  const initial = Buffer.from(inBytes);
  assert.equal(step(state,input,output,111),-1);
  assert.equal(step(state,input,output,16777217),-2);
  for (const [a,b,c] of [[state+1,input,output],[state,input+1,output],[state,input,output+1],
      [state,input-16,output],[state,input,output-16],[state,input,state]]) {
    assert.equal(step(a,b,c),-2);
  }
  for (const [index,value] of [[0,0],[1,0],[1,2],[2,2],[6,0]]) {
    inBytes.writeUInt32LE(value,index*4);
    assert.equal(step(),-2);
    initial.copy(inBytes);
  }
  const length = step();
  assert.ok(length > 112);
  assert.deepEqual(inBytes,initial);
  assert.deepEqual(vector.map((_,i)=>outBytes.readUInt32LE(i*4)),vector);
  assert.equal(outBytes.toString('ascii',96,100),'KSCN');
  assert.equal(outBytes.readUInt32LE(104),length-96);
  assert.equal(step(),-2,'duplicate setup');
  inBytes.writeUInt32LE(0,24);
  for (const [seq,op,arg] of [[0,0,1],[1,0,0],[1,2,0],[3,2,0],[2,8,0],[2,7,2],[2,1,42]]) {
    [seq,op,arg].forEach((v,i)=>inBytes.writeUInt32LE(v,4+i*4));
    assert.equal(step(),-2);
  }
  [2,7,0].forEach((v,i)=>inBytes.writeUInt32LE(v,4+i*4));
  inBytes.writeFloatLE(.05,28);
  assert.equal(step(),-2,'single step with nonzero delta');
  inBytes.writeFloatLE(0,28);
  inBytes.writeUInt32LE(4,24);
  assert.equal(step(),-2,'pick and command');
  inBytes.writeUInt32LE(0,24);
  assert.equal(step(),112);
  assert.equal(outBytes.readUInt32LE(4),2);
  assert.equal(outBytes.readUInt32LE(16),1);
  inBytes.writeUInt32LE(1,80);
  inBytes.fill(0,4,16);
  assert.equal(step(),-2,'nested reserved word');
}

function checkSession(module,target) {
  assert.throws(()=>openScene(module,{target}),/Unsupported scene version/);
  assert.throws(()=>openScene(module,{target,profile:'other'}),/Unknown scene profile/);
  const options = {target,profile:'MET1',seed:0xffffffff};
  const session = openScene(module,options);
  const tx = session.step(size);
  assert.equal(session.summary,undefined);
  assert.equal(session.registry.objects.size,0);
  assert.throws(()=>session.step(size),/pending/);
  tx.commit();
  assert.equal(session.summary.seed,0xffffffff);
  const initial = session.summary;
  const memory = session.memoryBytes;
  assert.ok(memory > 2048);
  let seq = 1;
  for (const [op,arg,field,value] of [[2,75,'selected',75],[3,75,'closed',75],[4,75,'closed',0],
      [5,2,'speed',2],[6,1,'overlay',1],[7,0,'tick',1],[2,348,'result',1]]) {
    const prior = session.summary;
    const staged = session.step({...size,command:{op,arg}});
    assert.equal(session.summary,prior);
    assert.equal(staged.bytes,112);
    staged.commit();
    assert.equal(session.summary.seq,++seq);
    assert.equal(session.summary[field],value);
    assert.equal(session.memoryBytes,memory);
    session.step(size).commit();
    assert.equal(session.summary.seq,seq);
    assert.equal(session.summary[field],value);
  }
  assert.equal(initial.seq,1);
  assert.equal(initial.selected,166);
  session.dispose();
  for (const [arg,code] of [[901,'FRAME'],[902,'TRAP'],[903,'FRAME'],[904,'FRAME']]) {
    const broken = openScene(module,options);
    broken.step(size).commit();
    const {summary,registry:{objects}} = broken;
    assert.throws(()=>broken.step({...size,command:{op:2,arg}}),{code});
    assert.throws(()=>broken.step(size),{code});
    assert.equal(broken.summary,summary);
    assert.equal(broken.registry.objects,objects);
    broken.dispose();
  }
}

test('MET1 Kern writer, checked session and terminal failures', async t => {
  const dir = mkdtempSync(join(tmpdir(),'kern-transport-'));
  t.after(()=>rmSync(dir,{recursive:true,force:true}));
  const kern = process.env.KERN || join(dir,'kern');
  if (!process.env.KERN) execFileSync('go',['build','-o',kern,'./cmd/kern'],{cwd});
  for (const target of ['wasm32','wasm64']) for (const level of ['debug','release']) {
    await t.test(target+' '+level,()=>{
      const path = join(dir,'transport.wasm');
      execFileSync(kern,['build','--target='+target,'--opt='+level,'-o',path,
          'tests/web-graphics/metropolis/transport.kern'],{cwd,stdio:'inherit'});
      const module = new WebAssembly.Module(readFileSync(path));
      checkRaw(module,target);
      checkSession(module,target);
    });
  }
});
