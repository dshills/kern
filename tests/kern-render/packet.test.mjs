import test from 'node:test';
import assert from 'node:assert/strict';
import {createHash} from 'node:crypto';
import {triangle} from './golden.mjs';
import {decoder} from '../../render/packet.mjs';

test('two frozen submissions reuse the same immutable mesh',()=>{
  const read=decoder(1);
  const hashes=['b2f968ccdcd767d2c5642e552bdab561f11c4b27efc8398f8ad5e64ecd732d90',
    'cc39c79bd4306f2786e765e49c63b7c5d204e0e91d54909d33cadf9ee8e4d1d7'];
  let mesh;
  for(const x of [0,1]) {
    const {bytes,arena}=triangle(x);
    assert.equal(createHash('sha256').update(bytes).update(arena).digest('hex'),hashes[x]);
    const frame=read(bytes,arena);
    assert.equal(frame.draws[0].world[12],x);
    assert.equal(frame.meshBytes,x?0:84);
    if(x) assert.equal(frame.draws[0].geometry,mesh);
    mesh=frame.draws[0].geometry;
    arena.fill(0);
    assert.equal(mesh.vertices[0],-1);
    assert.throws(()=>read(bytes,arena));
  }
});
test('bad packets never advance the serial',()=>{
  const read=decoder(1);
  for(const offset of [0,4,8,12,24,144,148,240,264,284]) {
    const {bytes,arena}=triangle();
    bytes.fill(255,offset,offset+4);
    assert.throws(()=>read(bytes,arena));
  }
  const {bytes,arena}=triangle();
  assert.throws(()=>read(bytes,arena.subarray(0,123)));
  assert.equal(read(bytes,arena).stats.triangles,1);
});

test('only reuse identical draw descriptors from an unchanged arena',()=>{
  const read=decoder(1);
  const {bytes,arena}=triangle();
  const first=read(bytes,arena);
  const camera=bytes.slice();
  new DataView(camera.buffer).setUint32(12,2,true);
  new DataView(camera.buffer).setFloat32(212,3,true);
  const second=read(camera,arena,true);
  assert.equal(second.draws,first.draws);
  assert.equal(second.eye[0],3);
  const moved=triangle(1).bytes;
  new DataView(moved.buffer).setUint32(12,3,true);
  assert.equal(read(moved,arena,true).draws[0].world[12],1);
});
