import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {session} from '../../render/session.mjs';
import {openScene} from '../../examples/web-graphics/scene-session.mjs';
import {directFrame} from '../../examples/web-graphics/direct/frame.mjs';
import {pick} from '../../examples/web-graphics/direct/pick.mjs';

const core=readFileSync(process.argv[2]);
function close(a,b) {
  assert.equal(a.length,b.length);
  b.forEach((v,i)=>assert.ok(Math.abs(a[i]-v)<2e-5*Math.max(1,Math.abs(v)),a[i]+' vs '+v));
}
for(const path of process.argv.slice(3)) {
  const app=readFileSync(path), reference=openScene(app), candidate=session(app,core,true);
  const memory=candidate.memory;
  const width=800,height=600;
  for(const input of [{},{delta:1/60},{pick:{id:path.includes('box')?3:30,instance:path.includes('box')?0xffffffff:13}}]) {
    reference.step({width,height,...input}).commit();
    candidate.step({width,height,...input});
    const {objects,camera}=reference.registry;
    for(const backend of ['webgpu','webgl2']) {
      const f=candidate.plan(width,height,backend);
      const expected=directFrame({objects,camera},width,height,backend);
      assert.deepEqual(f.stats,expected.stats);
      for(const field of ['ambient','sun','toSun','eye','viewProjection']) close(f[field],expected[field]);
      expected.draws.forEach((draw,i)=>{
        const d=f.draws[i];
        assert.equal(d.node.id,draw.node.id);
        assert.equal(d.geometry.id,draw.geometry.id);
        assert.deepEqual(d.node.matrices,draw.node.matrices);
        for(const key of ['world','worldNormal','albedo']) close(d[key],draw[key]);
      });
      for(const x of [-.42,0,.35]) assert.deepEqual(candidate.pick(x,0),pick(reference.registry,width,height,x,0));
      if(backend==='webgl2' || candidate.tick>1) assert.equal(f.meshBytes,0);
    }
  }
  for(let i=0;i<120;i++) assert.equal(candidate.plan(width,height,'webgpu',{yaw:.01}).meshBytes,0);
  assert.deepEqual(candidate.memory,memory);
  candidate.restart();
  assert.ok(candidate.plan(width,height,'webgpu').meshBytes>0);
  assert.equal(candidate.tick,3);
  console.log(path,'matched, reserved bytes',memory,'copied',candidate.copied);
  candidate.dispose();
  reference.dispose();
}
