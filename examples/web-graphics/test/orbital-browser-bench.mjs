// Time the offline test build only. CPU submission is not GPU completion.
import assert from 'node:assert/strict';
import {openChrome} from './launch.mjs';
import {trackUploads} from './uploads.mjs';

const url = new URL('../../../dist/web-graphics/orbital/index-test.html', import.meta.url);
const browser = await openChrome();
try {
  for (const backend of ['webgl2','webgpu']) {
    const page = await browser.newPage({viewport:{width:1440,height:900},deviceScaleFactor:1});
    try {
      await page.addInitScript(trackUploads, false);
      await page.addInitScript(() => {
        window.framesMeasured = [];
        window.orbitalMeasure = frame => {
          if (framesMeasured.length < 721) framesMeasured.push({...frame,uploads:window.uploads});
        };
        window.orbitalMeasure.fixedDelta = 1/60;
      });
      url.searchParams.set('renderer',backend);
      await page.goto(url.href);
      await page.waitForFunction(()=>document.documentElement.dataset.ready || !document.querySelector('#failure').hidden);
      assert.equal(await page.textContent('#failure'),'');
      assert.equal(await page.textContent('#backend'),backend+' · wasm32');
      await page.evaluate(()=>window.orb.command(3));
      await page.waitForFunction(()=>window.framesMeasured.length >= 721, null, {timeout:120000});
      const frames = await page.evaluate(()=>window.framesMeasured);
      const active = frames.slice(121);
      const summary = {backend,browser:browser.version(),frames:active.length,
        setupBytes:frames[0].bytes,bytes:active[0].bytes,uploads:active.at(-1).uploads-frames[120].uploads};
      for (const key of ['cpu','submit','interval']) {
        const times = active.map((f,i)=>key==='interval'?f.now-frames[i+120].now:f[key]).sort((a,b)=>a-b);
        summary[key+'MedianMs'] = +times[300].toFixed(3);
        summary[key+'P95Ms'] = +times[570].toFixed(3);
      }
      console.log(JSON.stringify(summary));
    } finally { await page.close(); }
  }
} finally { await browser.close(); }
