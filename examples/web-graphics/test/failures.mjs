import assert from 'node:assert/strict';
import {chromium,firefox} from 'playwright';

const dir = new URL('../../../dist/web-graphics/',import.meta.url);
const browser = process.env.FIREFOX ? await firefox.launch({executablePath:process.env.FIREFOX})
  : await chromium.launch({channel:process.env.CHROME_CHANNEL || 'chrome'});
try {
  for (const test of ['texture','no-renderer','forced','fallback','lifetime']) {
    const page = await browser.newPage({viewport:{width:1200,height:780},reducedMotion:'reduce'});
    const errors = [];
    page.on('pageerror',e=>errors.push(e.message));
    await page.addInitScript(test=>{
      if (test==='texture') {
        window.createImageBitmap=async()=>{throw Error('Test decode failure');};
      } else {
        Object.defineProperty(navigator,'gpu',{value:undefined});
        if (test==='no-renderer') {
          const get = HTMLCanvasElement.prototype.getContext;
          HTMLCanvasElement.prototype.getContext=function(type,...args) {
            return type==='webgl2' ? null : get.call(this,type,...args);
          };
        }
      }
    },test);
    await page.goto(new URL('sculpture-test.html?renderer='+(test==='forced'?'webgpu':'auto'),dir).href);
    await page.waitForFunction(()=>window.host?.stats.frameCount || document.querySelector('#error').textContent);
    const message = await page.locator('#error').textContent();
    if (test==='fallback' || test==='lifetime') {
      assert.equal(message,'');
      assert.equal(await page.evaluate(()=>host.stats.backend),'webgl2');
    } else {
      assert.match(message,test==='texture'?/^ASSET.*ID 1/:/^RENDERER/);
      assert.equal(await page.locator('canvas').count(),0);
      assert.equal(await page.evaluate(()=>host.stats.liveObjects),0);
    }
    if (test==='lifetime') {
      const result=await page.evaluate(async()=>{
        const frames=async n=>{while (n--) await new Promise(resolve=>requestAnimationFrame(resolve));};
        const stage=document.querySelector('#stage');
        const current=()=>host.stats.frameCount;
        await frames(3);
        stage.style.display='none';
        host.pause(false);
        await frames(3);
        const zero=current();
        await frames(4);
        if (zero!==current()) throw Error('Submitted at zero size');
        stage.style.display='';
        Object.defineProperty(window,'devicePixelRatio',{value:2});
        window.dispatchEvent(new Event('resize'));
        await frames(4);
        if (current()===zero || host.renderer().domElement.width!==stage.clientWidth*2) throw Error('Resize failed');
        Object.defineProperty(document,'hidden',{value:true,configurable:true});
        document.dispatchEvent(new Event('visibilitychange'));
        const hidden=current();
        await frames(3);
        if (current()!==hidden) throw Error('Hidden tab advanced');
        delete document.hidden;
        document.dispatchEvent(new Event('visibilitychange'));
        await frames(4);
        const prior=current();
        if (prior<=hidden || prior>hidden+4) throw Error('Invalid tick count on resume');
        const renderer=host.renderer(), original=host.view.get(9);
        host.view.apply=()=>{throw Error('Test update failure');};
        await frames(3);
        const retained=renderer===host.renderer() && host.view.get(9)===original;
        await host.recover();
        const stopped=host.stats.stopped && current()===prior;
        host.dispose();
        return {retained,stopped,live:host.stats.liveObjects};
      });
      assert.deepEqual(result,{retained:true,stopped:true,live:0});
      assert.match(await page.locator('#error').textContent(),/^FRAME.*Test update failure/);
    }
    assert.deepEqual(errors,[]);
    console.log(browser.version(),test,'passed');
    await page.close();
  }
} finally { await browser.close(); }
