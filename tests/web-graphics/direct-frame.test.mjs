import test from 'node:test';
import assert from 'node:assert/strict';
import {SceneRegistry} from '../../examples/web-graphics/scene-protocol.mjs';
import {directFrame, project} from '../../examples/web-graphics/direct/frame.mjs';
import {camera, triangle, material, transform, frame, record, words, matrices, floats} from './protocol-fixtures.mjs';

function ndc(m, point) {
  const p = [0,1,2,3].map(i => m[i]*point[0]+m[4+i]*point[1]+m[8+i]*point[2]+m[12+i]);
  return p.slice(0,3).map(v => v/p[3]);
}
const close = (a,b) => assert.ok(Math.abs(a-b) < 1e-5, a+' vs '+b);

for (const backend of ['webgpu','webgl2']) {
  test(backend+' camera maps horizontal and vertical edges and depth range', () => {
    const c = {eye:[5,2,1], target:[0,2,1], near:1, far:20, fov:Math.PI/2};
    const m = project(c,2,backend);
    close(ndc(m,[4,2,1])[2],backend === 'webgpu' ? 0 : -1);
    close(ndc(m,[-15,2,1])[2],1);
    close(ndc(m,[0,2,-9])[0],1);
    close(ndc(m,[0,7,1])[1],1);
    close(ndc(m,c.target)[0],0);
    close(ndc(m,c.target)[1],0);
  });
}

test('committed transforms, light and instance changes reach the direct draw list', () => {
  const registry = new SceneRegistry();
  const read = () => directFrame(registry,640,480,'webgpu');
  const tx = registry.stage(frame(camera,triangle,material,record(1,1,words(0)),transform,
    record(5,5,words(1,2,3,2),matrices(2,0)),record(7,6,floats(1,.5,0,Math.PI))));
  assert.throws(read,/Commit/);
  tx.commit();
  const a = read();
  assert.deepEqual(a.stats,{draws:1,instances:2,triangles:2});
  assert.deepEqual(a.draws[0].world.slice(12,15),[1,2,3]);
  close(a.ambient[1],.5);
  const update = registry.stage(frame(record(12,5,words(2),matrices(2,7))));
  assert.equal(read().draws[0].node.matrices[13],0);
  update.commit();
  assert.equal(read().draws[0].node.matrices[13],7);
  registry.stage(frame(record(11,5))).commit();
  assert.equal(read().stats.draws,0);
});
