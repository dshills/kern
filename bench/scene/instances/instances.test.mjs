import assert from 'node:assert/strict';
import test from 'node:test';
import {compile} from '../uploads/bench.mjs';
import {testParity} from './bench.mjs';
import {upload} from './partial.mjs';

test('direct renderers read current data and retain non-instance traffic', async () => {
  await testParity(compile());
});

function replay(indices,n = 256) {
  const old = new Float32Array(n*16);
  const next = new Float32Array(old.length+8).subarray(4,-4);
  const words = new Uint32Array(next.buffer,next.byteOffset,next.length);
  for (const i of indices) words[i] = i % 2 ? 0x80000000 : 0x7fc01234;
  const copy = new Uint32Array(old.length), writes = [];
  upload(old,next,(offset,data) => {
    writes.push([offset,data.byteLength]);
    copy.set(new Uint32Array(data.buffer,data.byteOffset,data.length),offset/4);
  });
  assert.deepEqual(copy,words);
  return writes;
}

test('offset views, bitwise changes, adjacent and disjoint runs', () => {
  assert.deepEqual(replay([]),[]);
  assert.deepEqual(replay([0,31,48,4095]),[[0,128],[192,64],[16320,64]]);
  for (let i = 0; i < 16; i++) assert.deepEqual(replay([80+i]),[[320,64]]);
});

test('thresholds are inclusive for density, exclusive for run count', () => {
  const eight = Array.from({length:8},(_,i) => 32*i);
  assert.equal(replay(eight).length,8);
  assert.deepEqual(replay([...eight,256]),[[0,16384]]);
  assert.deepEqual(replay([0,16,32],8),[[0,192]]);
  assert.deepEqual(replay([0,16,32,48],8),[[0,512]]);
});

test('first write, growth and shrink always replace the full contents', () => {
  const next = new Float32Array(32);
  for (const old of [undefined,new Float32Array(16),new Float32Array(48)]) {
    const writes = [];
    upload(old,next,(offset,data) => writes.push([offset,data]));
    assert.deepEqual(writes,[[0,next]]);
  }
});
