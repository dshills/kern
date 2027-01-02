import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {openLibrary} from '../../examples/wasm64/host.mjs';

const vectors=JSON.parse(readFileSync(new URL('../web-graphics/protocol-vectors.json',import.meta.url)));
const core=openLibrary(readFileSync(process.argv[2]),{registry_bytes:[],render_apply:Array(5).fill('u32')},
  'wasm32',{registry_bytes:'u32',render_apply:'i32'});
const state=core.reserve(core.call('registry_bytes')), arena=core.reserve(4096), input=core.reserve(4096);
const retained=core.view(arena,4096);
function apply(hex) {
  const data=Buffer.from(hex,'hex');
  core.view(input,data.length).set(data);
  return core.call('render_apply',state,arena,4096,input,data.length);
}
assert.equal(apply(vectors.valid.setup),0);
const initial=retained.slice();
for(const [name,hex] of Object.entries(vectors.rejected)) {
  assert.ok(apply(hex)<0,name);
  assert.deepEqual(retained,initial,name);
}
assert.equal(apply(vectors.valid.transform),0);
assert.notDeepEqual(retained,initial);
const changed=retained.slice();
for(let i=0;i<600;i++) assert.equal(apply(vectors.valid.idle),0);
assert.deepEqual(retained,changed);
console.log('KSCN setup, six atomic rejections, transform and 600 idle frames passed');
