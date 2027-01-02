import assert from 'node:assert/strict';
import {withBrowser} from '../../examples/web-graphics/test/launch.mjs';

await withBrowser(async (browser,names)=>{
  assert.ok(names.length);
  const modes=process.env.FIREFOX?['webgl2']:['auto','webgpu','webgl2'];
  for(const name of names) for(const mode of modes) {
    const page=await browser.newPage({viewport:{width:1120,height:800},offline:true,
      hasTouch:true,reducedMotion:'reduce'});
    const errors=[];
    page.on('pageerror',e=>errors.push(e.message));
    page.on('console',msg=>{if(msg.type()==='error') errors.push(msg.text())});
    const info=()=>page.evaluate(()=>kr.info());
    async function wait(condition,value) {
      await page.waitForFunction(condition,value,{timeout:10000});
      assert.deepEqual(errors,[]);
    }
    try {
      const url=new URL('../../dist/kr-'+name+'/scene-test.html',import.meta.url);
      await page.goto(url.href+'?renderer='+mode);
      await wait(()=>window.kr?.info().presented || document.querySelector('#error').textContent);
      const first=await info();
      assert.ok(first.presented && first.mesh && first.paused);
      if(mode!=='auto') assert.equal(first.backend,mode);
      assert.ok((await page.textContent('#status')).includes(first.backend.toUpperCase()));
      const canvas=page.locator('canvas');
      const rect=await canvas.boundingBox();
      const before=await canvas.screenshot();
      if(name==='pavilion') {
        assert.equal(first.sky,64);
        assert.equal(first.shadow,2048);
      }
      for(const id of name==='pavilion'?[40,30]:[name==='box'?3:0]) {
        const point=await page.evaluate(id=>{
          if(!id || kr.pick(0,0).id===id) return [0,0];
          for(let j=-20;j<20;j++) for(let i=-16;i<16;i++)
            if(kr.pick(i/50,j/50).id===id) return [i/50,j/50];
        },id);
        assert.ok(point,'visible node '+id);
        const tick=(await info()).tick;
        await page.touchscreen.tap(rect.x+rect.width*(1+point[0])/2,rect.y+rect.height*(1-point[1])/2);
        await wait(t=>kr.info().tick>t,tick);
        assert.match(await page.textContent('#selection'),id?new RegExp('Node '+id+'\\b'):/Node [1-9]/);
      }
      if(name==='box') assert.ok(!before.equals(await canvas.screenshot()),'tap changes rendered pixels');
      const prior=await info();
      await page.mouse.move(rect.x+100,rect.y+100);
      await page.mouse.down();
      await page.mouse.move(rect.x+160,rect.y+145,{steps:4});
      await page.mouse.up();
      await wait(n=>kr.info().presented>n,prior.presented);
      assert.notDeepEqual((await info()).eye,first.eye);
      assert.equal((await info()).mesh,0);
      assert.equal((await info()).tick,prior.tick);
      await page.click('#reset');
      await wait(x=>kr.info().eye[0]===x,first.eye[0]);
      await page.setViewportSize({width:390,height:844});
      await wait(t=>kr.info().tick>t,prior.tick);
      const sized=await info();
      await page.evaluate(()=>kr.lose());
      await wait(n=>kr.info().generation===2 && kr.info().presented>n,sized.presented);
      const restored=await info();
      assert.equal(restored.tick,sized.tick);
      assert.deepEqual(restored.memory,first.memory);
      assert.ok(restored.mesh);
      if(name==='box' && mode!=='auto') {
        for(let i=0;i<19;i++) {
          await page.setViewportSize({width:400+i,height:680});
          await wait(t=>kr.info().tick>t,restored.tick);
          const mark=await info();
          await page.evaluate(()=>kr.lose());
          await wait(n=>kr.info().generation>n && kr.info().mesh>0,mark.generation);
          restored.tick=(await info()).tick;
          assert.equal(restored.tick,mark.tick);
          assert.deepEqual((await info()).memory,first.memory);
        }
      }
      await page.click('#play');
      await wait(t=>kr.info().tick>t+2,restored.tick);
      console.log(name,mode,first.backend,first.stats,'interaction, motion and recovery passed');
    } catch(error) {
      console.error(name,mode,errors,await page.textContent('#error'));
      throw error;
    } finally {await page.close()}
  }
  if(names.includes('box') && !process.env.FIREFOX) {
    for(const mode of ['auto','webgpu']) {
      const page=await browser.newPage({offline:true,reducedMotion:'reduce'});
      try {
        await page.addInitScript(()=>Object.defineProperty(navigator,'gpu',{value:undefined}));
        await page.goto(new URL('../../dist/kr-box/scene-test.html?renderer='+mode,import.meta.url).href);
        await page.waitForFunction(()=>window.kr?.info().presented || document.querySelector('#error').textContent);
        if(mode==='auto') {
          assert.equal(await page.evaluate(()=>kr.info().backend),'webgl2');
          assert.ok(await page.getAttribute('#status','title'));
        } else assert.ok(await page.textContent('#error'));
      } finally { await page.close() }
    }
    console.log('Missing WebGPU correctly falls back in auto and stops in forced mode');
  }
});
