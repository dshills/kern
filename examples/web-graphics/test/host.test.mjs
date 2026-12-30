import {test} from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {openLibrary} from '../../wasm64/host.mjs';
import {knotSignatures} from '../knot.mjs';

const results = {mesh_bytes:'usize', knot_mesh:'i32'};
for (const target of ['wasm32','wasm64']) {
  const wide = target === 'wasm64';
  const word = wide ? BigInt : Number;
  const bytes = readFileSync(new URL('../../../dist/wasm/webgl/knot'+(wide?'':'32')+'.wasm',import.meta.url));
  test(target+' rejects wrong target, forged ABI, damaged module and signature mismatches', () => {
    const other = wide ? 'wasm32' : 'wasm64';
    assert.throws(()=>openLibrary(bytes,knotSignatures,other),/ABI/);
    const swapped = Buffer.from(bytes);
    const offset = swapped.indexOf('kern.abi');
    assert.ok(offset>0);
    swapped[offset+8] = wide ? 2 : 1;
    assert.throws(()=>openLibrary(swapped,knotSignatures,other));
    assert.throws(()=>openLibrary(bytes.subarray(0,-1),knotSignatures,target));
    assert.throws(()=>openLibrary(bytes,knotSignatures,target,{...results,knot_mesh:'f32'}),WebAssembly.LinkError);
    assert.throws(()=>openLibrary(bytes,{knot_mesh:['usize','usize','f32','i32']},target,results),WebAssembly.LinkError);
  });
  test(target+' scratch growth, exact ranges and failed allocation', () => {
    const host=openLibrary(bytes,knotSignatures,target,results);
    const ptr=host.reserve(16);
    const stale=host.view(ptr,16,4);
    stale[0]=42;
    host.reserve(65536);
    assert.equal(stale.byteLength,0);
    assert.equal(host.view(ptr,1)[0],42);
    assert.equal(host.view(ptr,131072).length,131072);
    for (const invalid of [-1, .1, NaN, 2**32, Number.MAX_SAFE_INTEGER]) {
      assert.throws(()=>host.view(ptr,invalid),RangeError);
      if (!wide || invalid!==2**32) assert.throws(()=>host.reserve(invalid),RangeError);
    }
    assert.throws(()=>host.view(ptr+word(1),16,4),RangeError);
    assert.throws(()=>host.view(word(2**32),0),RangeError);
    assert.throws(()=>host.call('knot_mesh',ptr,word(-1),3,.2),TypeError);
    assert.throws(()=>host.call('knot_mesh',ptr,wide ? 1 : 1n,3,.2),TypeError);
    assert.equal(host.call('mesh_bytes'),word(294912));
  });
}
