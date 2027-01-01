// Run after building Metropolis for the requested target.
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {parseArgs} from 'node:util';
import {openScene} from '../../../examples/web-graphics/scene-session.mjs';

const {values:{target}} = parseArgs({options:{target:{type:'string',default:'wasm32'}}});
assert.ok(['wasm32','wasm64'].includes(target));
const file = target === 'wasm64' ? 'metropolis64.wasm' : 'metropolis.wasm';
const output = new URL('../../../dist/web-graphics/metropolis/',import.meta.url);
const session = openScene(readFileSync(new URL(file,output)),{target,profile:'MET1',seed:42});
const viewport = {width:1440,height:900};

function frame(input, expected, selected, closed) {
  const tx = session.step({...viewport,...input});
  tx.commit();
  assert.deepEqual(tx.records.map(r=>[r.op,r.id]),expected.map(id=>[12,id]));
  assert.equal(session.summary.selected,selected);
  assert.equal(session.summary.closed,closed);
  for (const [id,material,count,visible] of [[91,28,2,closed],[92,24,10,closed],[93,27,2,selected]]) {
    const batch = session.registry.objects.get(id);
    assert.equal(batch.material,material);
    assert.equal(batch.matrices.length,count*16);
    for (let i=0;i<count;i++) assert.equal(batch.matrices[i*16+13]>0,!!visible);
  }
}

try {
  session.step(viewport).commit();
  frame({},[],166,0);
  frame({command:{op:3,arg:166}},[91,92],166,166);
  frame({command:{op:2,arg:75}},[93],75,166);
  frame({command:{op:3,arg:75}},[],75,166);
  assert.equal(session.summary.result,2);
  frame({pick:{id:92,instance:0}},[93],166,166);
  frame({pick:{id:91,instance:0}},[],166,166);
  frame({pick:{id:0}},[93],0,166);
  frame({command:{op:4,arg:166}},[91,92],0,0);
  console.log(target,'independent road highlights passed');
} finally {
  session.dispose();
}
