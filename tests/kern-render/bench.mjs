// Moving camera, diffuse only. Times CPU planning plus decoding, no GPU.
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {session} from '../../render/session.mjs';
import {openScene} from '../../examples/web-graphics/scene-session.mjs';
import {directFrame} from '../../examples/web-graphics/direct/frame.mjs';
import {orbitEye} from '../../examples/web-graphics/direct/orbit.mjs';

for(const name of ['box','block-study']) {
  const app=readFileSync('dist/kr-'+name+'/scene.wasm');
  const core=readFileSync('dist/kr-'+name+'/core.wasm');
  const width=960,height=540;
  const ref=openScene(app), kr=session(app,core);
  ref.step({width,height}).commit();
  kr.step({width,height});
  const {objects,camera}=ref.registry;
  const yaw=Math.fround(.003);
  for(const backend of ['webgpu','webgl2']) {
    const samples={direct:[],kern:[]};
    for(let pair=0;pair<5;pair++) {
      const end={};
      for(const kind of pair%2?['kern','direct']:['direct','kern']) {
        let eye=camera.eye;
        kr.plan(width,height,backend,{reset:true});
        for(let i=0;i<720;i++) {
          const t=performance.now();
          let result;
          if(kind==='direct') {
            eye=orbitEye(eye,camera.target,{theta:yaw});
            result=directFrame({objects,camera:{...camera,eye}},width,height,backend);
          } else result=kr.plan(width,height,backend,{yaw});
          const elapsed=performance.now()-t;
          if(i>=120) samples[kind].push(elapsed);
          if(kind==='kern') assert.equal(result.meshBytes,0);
          end[kind]=result;
        }
      }
      assert.deepEqual(end.kern.stats,end.direct.stats);
      end.kern.eye.forEach((v,i)=>assert.ok(Math.abs(v-end.direct.eye[i])<.001));
    }
    for(const [kind,values] of Object.entries(samples)) {
      values.sort((a,b)=>a-b);
      console.log(name,backend,kind,'p50/p95 us',...[.5,.95].map(q=>(values[Math.ceil(q*values.length)-1]*1000).toFixed(1)));
    }
  }
  ref.dispose();
  kr.dispose();
}
