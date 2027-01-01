import test from 'node:test';
import assert from 'node:assert/strict';
import {planner} from './experiment.mjs';
import {cases,sizes,pair,methods} from './sweep.mjs';

const {upload} = await import(planner);
for (const n of sizes) test('layout, traffic and replay at '+n,() => {
  for (const [name,changed,runs] of cases(n)) {
    const [a,b] = pair(n,changed,runs);
    let count = 0, blocks = 0, last = -2;
    for (let i = 0; i < n; i++) {
      if (a[16*i+12] === b[16*i+12]) continue;
      count++;
      if (last !== i-1) blocks++;
      last = i;
    }
    assert.deepEqual([count,blocks],[changed,runs],name);
    const out = new Uint32Array(a.buffer.slice(0));
    let calls,bytes;
    const variants = methods(upload,(offset,data) => {
      assert.equal(offset%64,0);
      assert.equal(data.byteLength%64,0);
      out.set(new Uint32Array(data.buffer,data.byteOffset,data.length),offset/4);
      calls++;
      bytes += data.byteLength;
    });
    for (const [key,run] of Object.entries(variants)) {
      const full = key === 'full' || (key === 'policy' && (blocks >= 12 || count >= n/2));
      for (const [prev,next] of [[a,b],[b,a]]) {
        calls = bytes = 0;
        run(prev,next);
        assert.deepEqual(out,new Uint32Array(next.buffer),name);
        assert.deepEqual([calls,bytes],full ? [1,n*64] : [blocks,count*64],name);
      }
    }
  }
});
