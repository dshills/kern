import {test} from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import * as THREE from 'three';
import {openLibrary} from '../../wasm64/host.mjs';
import {attachKnot,knotSignatures} from '../knot.mjs';
import {selectRenderer} from '../renderer.mjs';

test('isolated producers retain valid geometry across rejection, growth and disposal', () => {
  const mod = new WebAssembly.Module(readFileSync(new URL('../../../dist/wasm/webgl/knot.wasm', import.meta.url)));
  const first = openLibrary(mod,knotSignatures);
  const a = new THREE.BufferGeometry(), b = new THREE.BufferGeometry();
  const one = attachKnot(THREE, first, a);
  const two = attachKnot(THREE, openLibrary(mod,knotSignatures), b);
  const original = one.update(3,.18);
  assert.equal(original.vertices,12288);
  assert.equal(original.triangles,24576);
  assert.equal(one.update(3,.18),original);
  const index = a.index;
  two.update(7,.04);
  const old = b.attributes.position.array.slice();
  first.reserve(1);
  for (const q of [3,5,7]) for (const r of [.04,.24]) {
    const {bounds} = one.update(q,r);
    assert.ok(Math.abs(bounds.max.x-1.5-r)<.00005);
    assert.equal(a.index,index);
  }
  assert.deepEqual(b.attributes.position.array,old);
  const last = a.attributes.position.array.slice();
  for (const args of [[4,.2],[3,.25],[7,NaN],[3,.01]]) assert.throws(()=>one.update(...args),RangeError);
  assert.deepEqual(a.attributes.position.array,last);
  assert.equal(one.stats.meshCalls,7);
  one.dispose();
  assert.throws(()=>one.update(3,.18),/Disposed/);
  assert.deepEqual(a.attributes.position.array,last);
  two.dispose();
  a.dispose();
  b.dispose();
});

test('retry initialization on a fresh renderer only in auto mode',async () => {
  globalThis.WebGL2RenderingContext = class {};
  const calls = [];
  function create(force) {
    calls.push(force);
    return {init(){if(!force) throw Error('no adapter');},
      getContext(){return new WebGL2RenderingContext();},dispose(){calls.push('disposed');}};
  }
  assert.equal((await selectRenderer('auto',create)).reason,'no adapter');
  assert.deepEqual(calls,[false,'disposed',true]);
  await assert.rejects(selectRenderer('webgpu',create),/no adapter/);
  await assert.rejects(selectRenderer('webgpu',()=>create(true)),/received webgl2/);
  await assert.rejects(selectRenderer('auto',()=>{throw Error('failed');}),AggregateError);
  delete globalThis.WebGL2RenderingContext;
});
