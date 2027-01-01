// Build wildlife first. Supply a second wasm32 path to check another driver.
import {readFileSync} from 'node:fs';
import assert from 'node:assert/strict';
import {openScene} from '../../examples/web-graphics/scene-session.mjs';
import {directFrame} from '../../examples/web-graphics/direct/frame.mjs';

const width=1280, height=720;
const steps=Number(process.env.STEPS ?? 10000);
assert.ok(Number.isSafeInteger(steps) && steps>=180);
for (const file of [new URL('../../dist/web-graphics/wildlife/scene.wasm',import.meta.url), ...process.argv.slice(2)]) {
  const session=openScene(readFileSync(file));
  const {registry}=session;
  let eye, target;
  function step(delta,pick) {
    const frame=session.step({width,height,delta,eye,target,pick});
    const camera=frame.records.find(r=>r.op===9);
    if (camera) { eye=camera.eye; target=camera.target; }
    frame.commit();
    return frame.bytes;
  }
  step(0);
  const bytes=session.memoryBytes, retained=registry.retainedBytes;
  const ids=[...registry.objects.keys()].sort((a,b)=>a-b);
  const parts=[10,11,12,13,14];
  const vertices=id=>registry.objects.get(id).vertices;
  const rest=parts.map(id=>vertices(id).slice());
  const origin=target.slice();
  let minZ=0, largest=0;
  for (let i=1;i<=steps;i++) {
    const restart=i%180===0;
    largest=Math.max(largest,step(restart ? 0 : 0.1,restart ? {id:30} : undefined));
    assert.equal(session.memoryBytes,bytes);
    assert.equal(registry.retainedBytes,retained);
    assert.equal(registry.objects.size,ids.length);
    minZ=Math.min(minZ,target[2]);
    if (i===25) parts.forEach((id,k)=>assert.notDeepEqual(vertices(id),rest[k],`Static part ${id}`));
    if (restart) {
      parts.forEach((id,k)=>assert.deepEqual(vertices(id),rest[k],`Replay changed part ${id}`));
      assert.ok(Math.abs(target[2]-origin[2])<1e-4);
      assert.equal(step(0),16);
      assert.deepEqual([...registry.objects.keys()].sort((a,b)=>a-b),ids);
    }
    if (i%30===0) {
      for (const backend of ['webgpu','webgl2']) {
        assert.ok(directFrame(registry,width,height,backend).stats.triangles>=12640);
      }
    }
  }
  assert.ok(minZ < -4.5);
  console.log(String(file),{steps,bytes,retained,largest,minZ});
  session.dispose();
}
