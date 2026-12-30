// Measure host-side time. Neither render() return nor RAF implies presentation.
import {trackUploads} from './uploads.mjs';
import assert from 'node:assert/strict';
import {chromium,firefox} from 'playwright';

const browser = process.env.FIREFOX ? await firefox.launch({executablePath:process.env.FIREFOX})
  : await chromium.launch(process.env.CHROME_BIN ? {executablePath:process.env.CHROME_BIN} : {channel:process.env.CHROME_CHANNEL || 'chrome'});
try {
  for (const mode of ['webgpu','webgl2']) {
    const page = await browser.newPage({viewport:{width:1200,height:780},deviceScaleFactor:1,reducedMotion:'reduce'});
    const file = new URL('../../../dist/web-graphics/sculpture-test.html',import.meta.url);
    await page.goto(file.href+'?benchmark&renderer='+mode);
    await page.waitForFunction(()=>window.host?.stats.frameCount || document.querySelector('#error').textContent);
    assert.equal(await page.locator('#error').textContent(),'');
    const run=async track=>{
      const stage=document.querySelector('#stage');
      stage.style.cssText='position:fixed;inset:0';
      const next = () => new Promise(resolve=>requestAnimationFrame(resolve));
      for (let i=0;i<10 && host.renderer().domElement.width!==1200;i++) await next();
      await next();
      await next();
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
        inputMs:summarize(data.map(s=>s.input)),generationMs:summarize(data.map(s=>s.generation)),
        validationMs:summarize(data.map(s=>s.validation)),resources:{...renderer.info.memory},
        liveObjects,geometryBytes:geometryBytes-before.geometryBytes,instanceBytes:instanceBytes-before.instanceBytes,
        frameBytes:[...new Set(data.map(s=>s.bytes))],drawsPerFrame:renderer.info.render.drawCalls/720,
        cpuMs:summarize(data.map(s=>s.cpu)),submissionMs:summarize(data.map(s=>s.submit)),
        intervalMs:summarize(data.map((s,i)=>s.now-samples[i+119].now))};
      // Instrument a separate replay to avoid timing the buffer probes.
      await next();
      track(false);
      host.pause(false);
      for (let i=0;i<60;i++) await next();
      host.pause(true);
      result.extraMeshWrites=window.uploads;
      host.dispose();
      return result;
    };
    const result=await page.evaluate('('+run.toString()+')('+trackUploads.toString()+')');
    console.log(browser.version(),JSON.stringify(result));
    assert.equal(result.backend,mode);
    assert.deepEqual([result.width,result.height,result.dpr],[1200,780,1]);
    assert.equal(result.frames,720);
    for (const metric of [result.inputMs,result.generationMs,result.validationMs,result.submissionMs])
      assert.ok(metric.every(n=>Number.isFinite(n) && n>=0));
    assert.equal(result.extraMeshWrites,0);
    assert.ok(result.drawsPerFrame>0);
    assert.deepEqual(result.frameBytes,[128]);
    assert.equal(result.instanceBytes+result.geometryBytes,0);
    await page.close();
  }
} finally { await browser.close(); }
