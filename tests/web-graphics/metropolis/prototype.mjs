// Run after building both prototype widths with build-scenes.mjs.
import assert from 'node:assert/strict';
import {pathToFileURL} from 'node:url';
import {resolve} from 'node:path';
import {readFileSync} from 'node:fs';
import {openScene} from '../../../examples/web-graphics/scene-session.mjs';
import {withBrowser} from '../../../examples/web-graphics/test/launch.mjs';

const dir = resolve('dist/metro-tiny');
for (const [suffix,target] of [['','wasm32'],['64','wasm64']]) {
  const session = openScene(readFileSync(resolve(dir,'scene'+suffix+'.wasm')),{target});
  const step = pick=>session.step({width:900,height:600,pick}).commit();
  step();
  for (const id of [11,12]) {
    step({id});
    assert.equal(session.registry.objects.get(id+20).transform.translation[1],2);
    step({id});
    assert.equal(session.registry.objects.get(id+20).transform.translation[1],-5);
  }
  session.dispose();
  const trace=readFileSync(resolve(dir,'trace.txt'),'utf8').trim().split(/\s+/).map(Number);
  for(const close of [false,true]) {
    const city=openScene(readFileSync(resolve(dir,'scene'+suffix+'.wasm')),{target});
    const draw=(delta,pick)=>city.step({width:900,height:600,delta,pick}).commit();
    draw(0);
    if (close) draw(0,{id:11});
    for (let i=0;i<60;i++) draw(.1);
    assert.deepEqual(trace.splice(0,2),close?[0,24]:[22,2]);
    const poses=city.registry.objects.get(40).matrices;
    const ids=new Set();
    for(let i=0;i<32;i++) {
      const [id,x,z]=trace.splice(0,3);
      ids.add(id);
      assert.equal(poses[(id-1)*16+12],x);
      assert.equal(poses[(id-1)*16+14],z);
    }
    assert.equal(ids.size,32);
    city.dispose();
  }
  assert.equal(trace.length,0);
}
await withBrowser(async browser=>{
  for (const mode of ['auto','webgl2','webgpu']) {
    const page = await browser.newPage({viewport:{width:1200,height:820},reducedMotion:'reduce'});
    const errors=[];
    page.on('pageerror',e=>errors.push(e.message));
    await page.goto(pathToFileURL(resolve(dir,'scene-test.html')).href+'?renderer='+mode);
    await page.waitForFunction(()=>window.host?.stats.frameCount || document.querySelector('#error').textContent);
    const status=await page.locator('#status').textContent();
    if (mode==='webgpu' && !await page.evaluate(async()=>!!(await navigator.gpu?.requestAdapter()))) {
      console.log('No WebGPU adapter');
      await page.close();
      continue;
    }
    assert.match(status,mode==='auto'?/WEBGL2|WEBGPU/:new RegExp(mode.toUpperCase()));
    console.log(mode,status);
    for(const id of [11,12]) {
      const [x,y] = await page.evaluate(id=>{
        const b=document.querySelector('canvas').getBoundingClientRect();
        const p=host.view.get(id).position.clone();
        p.z+=3.6;
        p.project(host.view.camera);
        return [b.x+(p.x+1)*b.width/2,b.y+(1-p.y)*b.height/2];
      },id);
      await page.mouse.click(x,y);
      await page.waitForFunction(n=>host.view.get(n).position.y===2,id+20,{timeout:3500});
      await page.mouse.click(x,y);
      await page.waitForFunction(n=>host.view.get(n).position.y<0,id+20,{timeout:3500});
    }
    await page.mouse.move(760,410);
    await page.mouse.down();
    await page.mouse.move(800,420,{steps:5});
    await page.mouse.up();
    assert.ok(await page.evaluate(()=>[31,32].every(n=>host.view.get(n).position.y<0)));
    assert.deepEqual(errors,[]);
    await page.close();
  }
});
