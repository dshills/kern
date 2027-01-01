import test from 'node:test';
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {mkdtempSync, readFileSync, rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join, resolve} from 'node:path';
import {openScene} from '../../examples/web-graphics/scene-session.mjs';
import {directFrame} from '../../examples/web-graphics/direct/frame.mjs';
import {pick} from '../../examples/web-graphics/direct/pick.mjs';

test('articulation follows the joint while the comparison mesh stays fixed', t => {
  const root = resolve(import.meta.dirname,'../..');
  const dir = mkdtempSync(join(tmpdir(),'kern-elbow-'));
  t.after(()=>rmSync(dir,{recursive:true,force:true}));
  const kern = process.env.KERN || join(dir,'kern');
  if (!process.env.KERN) execFileSync('go',['build','-o',kern,'./cmd/kern'],{cwd:root});
  const file = join(dir,'scene.wasm');
  execFileSync(kern,['build','--opt=release','--target=wasm32','-o',file],
    {cwd:join(root,'examples/web-graphics/articulation'),stdio:'inherit'});
  const session = openScene(readFileSync(file));
  t.after(()=>session.dispose());
  const width = 1200, height = 780;
  function step(hit) {
    const frame = session.step({width,height,delta:0,pick:hit});
    frame.commit();
    return frame.bytes;
  }
  step();
  const {registry} = session;
  const sleeve = () => registry.objects.get(4);
  const bind = sleeve().vertices.slice(), indices = sleeve().indices.slice();
  const rigid = registry.objects.get(6);
  const hit = pick(registry,width,height,0.39,-0.22);
  assert.equal(hit.id,5);
  assert.equal(indices.length,9408);
  for (let i=0; i<indices.length; i+=3) {
    const [a,b,c] = indices.slice(i,i+3).map(j=>j*6);
    const edge = j => [0,1,2].map(k=>bind[j+k]-bind[a+k]);
    const [x,y,z] = edge(b), [p,q,r] = edge(c);
    assert.ok((y*r-z*q)*bind[a+3]+(z*p-x*r)*bind[a+4]+(x*q-y*p)*bind[a+5] > 0);
  }
  const memory = session.memoryBytes;
  for (const degrees of [45,90,135,0]) {
    step(hit);
    const {vertices:v,indices:now} = sleeve();
    assert.deepEqual(now,indices);
    assert.equal(registry.objects.get(6),rigid);
    assert.deepEqual(rigid.vertices,bind);
    const cos = Math.cos(degrees*Math.PI/180), sin = Math.sin(degrees*Math.PI/180);
    for (let i=0;i<v.length;i+=6) {
      const x=bind[i], y=bind[i+1], z=bind[i+2];
      const t=Math.max(0,Math.min(1,(x+0.28)/0.56)), w=t*t*(3-2*t);
      const expected=[x+w*(cos*x-sin*y-x), y+w*(sin*x+cos*y-y), z];
      expected.forEach((n,k)=>assert.ok(Math.abs(v[i+k]-n)<1e-5, degrees+'° at '+i));
      assert.ok(Math.abs(Math.hypot(...v.slice(i+3,i+6))-1)<1e-4);
    }
    for (const backend of ['webgpu','webgl2']) {
      assert.equal(directFrame(registry,width,height,backend).stats.triangles,6308);
    }
    if (degrees===90) {
      assert.notEqual(pick(registry,width,height,0.39,-0.22).id,5);
      assert.equal(pick(registry,width,height,0.04,0.44).id,5);
    }
    assert.equal(step(),16);
    assert.equal(session.memoryBytes,memory);
  }
});
