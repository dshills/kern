// Measure host-side time. Neither render() return nor RAF implies presentation.
import assert from 'node:assert/strict';
import {chromium,firefox} from 'playwright';

const browser = process.env.FIREFOX ? await firefox.launch({executablePath:process.env.FIREFOX})
  : await chromium.launch({channel:process.env.CHROME_CHANNEL || 'chrome'});
try {
  for (const mode of ['webgpu','webgl2']) {
    const page = await browser.newPage({viewport:{width:1200,height:780},deviceScaleFactor:1,reducedMotion:'reduce'});
    const file = new URL('../../../dist/web-graphics/sculpture-test.html',import.meta.url);
    await page.goto(file.href+'?renderer='+mode);
    await page.waitForFunction(()=>window.host?.stats.frameCount || document.querySelector('#error').textContent);
    assert.equal(await page.locator('#error').textContent(),'');
    const result=await page.evaluate(async()=>{
      const stage=document.querySelector('#stage');
      stage.style.cssText='position:fixed;inset:0';
      await new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve)));
      const renderer=host.renderer();
      renderer.info.autoReset=false;
      renderer.info.reset();
      const before=host.stats;
      samples.length=0;
      host.pause(false);
      const start=performance.now();
      while (samples.length<720) {
        if (performance.now()-start>90000 || host.stats.stopped) throw Error('Animation stalled');
        await new Promise(resolve=>requestAnimationFrame(resolve));
      }
      host.pause(true);
      const {width,height}=renderer.domElement;
      const data=samples.slice(120,720);
      function summarize(values) {
        values.sort((a,b)=>a-b);
        return [values[299],values[569]].map(n=>+n.toFixed(3));
      }
      const {backend,frameCount,geometryBytes,instanceBytes,liveObjects}=host.stats;
      const result={backend,width,height,dpr:devicePixelRatio,frames:frameCount-before.frameCount,
        liveObjects,geometryBytes:geometryBytes-before.geometryBytes,instanceBytes:instanceBytes-before.instanceBytes,
        frameBytes:[...new Set(data.map(s=>s.bytes))],drawsPerFrame:renderer.info.render.drawCalls/720,
        cpuMs:summarize(data.map(s=>s.cpu)),submissionMs:summarize(data.map(s=>s.submit)),
        intervalMs:summarize(data.map((s,i)=>s.now-samples[i+119].now))};
      host.dispose();
      return result;
    });
    console.log(browser.version(),JSON.stringify(result));
    assert.equal(result.backend,mode);
    assert.deepEqual([result.width,result.height,result.dpr],[1200,780,1]);
    assert.equal(result.frames,720);
    assert.ok(result.drawsPerFrame>0);
    assert.deepEqual(result.frameBytes,[128]);
    assert.equal(result.instanceBytes+result.geometryBytes,0);
    await page.close();
  }
} finally { await browser.close(); }
