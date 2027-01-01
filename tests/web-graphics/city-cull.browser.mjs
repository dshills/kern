// Build both cities first. Compare the same paused shots with culling off and on.
// Run with node tests/web-graphics/city-cull.browser.mjs [auto] [webgl2] [webgpu]
import assert from 'node:assert/strict';
import {withBrowser} from '../../examples/web-graphics/test/launch.mjs';

const cities = {
  metropolis: {
    path: 'web-graphics/metropolis/index-test.html?paused=1',
    shots: [[68,99,85,0,1.5,-60], [5,12,-40,0,4,-120], [-290,88,315,0,1,420]],
  },
  'des-moines': {
    path: 'des-moines/index.html?capture',
    shots: [4, 16.5, 31.5, 43, 56],
  },
};

async function capture(browser, city, mode, enabled) {
  const {path, shots} = cities[city];
  const page = await browser.newPage({viewport:{width:640,height:360}, deviceScaleFactor:1});
  const errors = [];
  page.on('pageerror', e => errors.push(e.message));
  try {
    const url = new URL('../../dist/'+path, import.meta.url);
    url.searchParams.set('renderer', mode);
    url.searchParams.set('cull', enabled);
    await page.goto(url.href);
    const metro = city === 'metropolis';
    await page.waitForFunction(m => m ? window.metro?.host.stats.frameCount : !!window.shoot, metro, {timeout:90000});
    const backend = await page.evaluate(m => m ? window.metro.host.stats.backend :
      document.getElementById('status').textContent.toLowerCase(), metro);
    assert.ok(['webgpu','webgl2'].includes(backend));
    if (mode !== 'auto') assert.equal(backend, mode);
    const active = await page.evaluate(m => m ? window.metro.cull : window.cityStats().cull, metro);
    assert.equal(active, Boolean(enabled), 'requested culling mode did not take effect');
    const images = [], triangles = [];
    if (metro) {
      await page.addStyleTag({content:'body * { visibility:hidden } #city canvas { visibility:visible }'});
      // Let setup and ResizeObserver finish before moving the paused camera.
      await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
    }
    for (const shot of shots) {
      if (metro) {
        await page.evaluate(async pose => {
          const host = window.metro.host;
          const frame = host.stats.frameCount;
          host.focus(pose.slice(0,3),pose.slice(3));
          await new Promise(requestAnimationFrame);
          if (host.stats.frameCount === frame) throw Error("camera move did not render");
          const renderer = host.renderer();
          if (renderer.backend.device) await renderer.backend.device.queue.onSubmittedWorkDone();
          else renderer.getContext().finish();
          await new Promise(requestAnimationFrame);
        }, shot);
        images.push('data:image/png;base64,'+(await page.screenshot()).toString('base64'));
      } else {
        images.push(await page.evaluate(async t => {
          await new Promise(requestAnimationFrame);
          return window.shoot(t,true).toDataURL();
        }, shot));
        const stats = await page.evaluate(() => window.cityStats());
        if (enabled) {
          assert.equal(stats.view.fallbacks, 0);
          assert.equal(stats.mirror.fallbacks, 0);
          assert.ok(stats.view.count < stats.trees && stats.view.count > 0);
        }
        triangles.push(stats.render.triangles);
      }
    }
    assert.deepEqual(errors, []);
    assert.equal(new Set(images).size, shots.length, "camera did not advance");
    return {backend, images, triangles};
  } finally {
    await page.close();
  }
}

async function compare([a,b]) {
  const canvas = document.createElement('canvas');
  canvas.width = 640;
  canvas.height = 360;
  const ctx = canvas.getContext('2d', {willReadFrequently:true});
  async function pixels(src) {
    const image = new Image();
    image.src = src;
    await image.decode();
    ctx.drawImage(image,0,0);
    return ctx.getImageData(0,0,640,360).data;
  }
  const left = await pixels(a), right = await pixels(b);
  let changed = 0, min = 255, max = 0;
  for (let i=0;i<left.length;i+=4) {
    min = Math.min(min,left[i]);
    max = Math.max(max,left[i]);
    if (Math.abs(left[i]-right[i]) > 8 || Math.abs(left[i+1]-right[i+1]) > 8 ||
        Math.abs(left[i+2]-right[i+2]) > 8) changed++;
  }
  return {changed, contrast:max-min};
}

await withBrowser(async (browser,modes) => {
  const decoder = await browser.newPage();
  for (const mode of modes.length ? modes : ['auto','webgl2']) {
    for (const city of process.env.CITY ? [process.env.CITY] : Object.keys(cities)) {
      const baseline = await capture(browser,city,mode,0);
      const culled = await capture(browser,city,mode,1);
      assert.equal(culled.backend,baseline.backend);
      for (const [i,frame] of baseline.images.entries()) {
        const {changed,contrast} = await decoder.evaluate(compare,[frame,culled.images[i]]);
        console.log(city,mode,culled.backend,cities[city].shots[i],changed,'changed pixels');
        if (city === 'des-moines') assert.ok(culled.triangles[i] < baseline.triangles[i],
          'expected forest culling to reduce submitted triangles');
        assert.ok(contrast>30,'blank frame');
        assert.ok(changed<=23,'over 0.01% of pixels changed by more than eight levels');
      }
    }
  }
  await decoder.close();
});
