// Build both cities first. Compare the same paused shots with culling off and on.
// Run with node tests/web-graphics/city-cull.browser.mjs [auto] [webgl2] [webgpu]
// Add --gpu to compare Metropolis indirect rendering or its WebGL fallback against the original.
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

// Observe actual draw commands. Three's triangle statistics cannot tell how
// many instances the compute pass wrote to an indirect argument buffer.
function observeIndirectDraws() {
  if (!window.GPURenderPassEncoder) return;
  const request = GPUAdapter.prototype.requestDevice;
  window.deviceErrors = [];
  GPUAdapter.prototype.requestDevice = async function(...args) {
    const device = await request.apply(this, args);
    device.addEventListener('uncapturederror', event => window.deviceErrors.push(event.error.message));
    return device;
  };
  const proto = GPURenderPassEncoder.prototype;
  const draw = proto.drawIndexedIndirect;
  const draws = [];
  proto.drawIndexedIndirect = function(buffer, offset) {
    draws.push({buffer, offset});
    return draw.call(this, buffer, offset);
  };
  window.indirect = {
    reset() { draws.length = 0; },
    async counts(device) {
      if (!draws.length) throw Error('no indexed indirect draws submitted');
      // Only the browser test reads counts back. Use a separate staging
      // buffer, once per sampled view and outside any measured replay.
      const staging = device.createBuffer({
        size: draws.length * 4, usage: GPUBufferUsage.COPY_DST | GPUBufferUsage.MAP_READ,
      });
      try {
        const encoder = device.createCommandEncoder();
        draws.forEach(({buffer, offset}, i) =>
          encoder.copyBufferToBuffer(buffer, offset + 4, staging, i * 4, 4));
        device.queue.submit([encoder.finish()]);
        await staging.mapAsync(GPUMapMode.READ);
        return Array.from(new Uint32Array(staging.getMappedRange()));
      } finally {
        staging.destroy();
      }
    },
  };
}

async function verifyCompaction(page) {
  const {counts, report} = await page.evaluate(async () => ({
    counts: await indirect.counts(metro.host.renderer().backend.device),
    report: await metro.cullRead(),
  }));
  assert.equal(report.mode, 'gpu');
  const expectedDraws = [];
  for (const pass of [report.main, report.reflection].filter(Boolean)) {
    for (const batch of pass.batches) {
      assert.equal(batch.visible, batch.expected, 'GPU count differs from Kern for ' + batch.ids);
      assert.equal(batch.plants.length, batch.visible);
      assert.ok(batch.plants.every((id,i,ids) => id < batch.count && (!i || id > ids[i-1])),
        'compacted plants lost their original order in ' + batch.ids);
      for (const draw of batch.draws) {
        assert.equal(draw.instanceCount, batch.visible, 'inconsistent layer ' + draw.id);
        expectedDraws.push(draw.instanceCount);
      }
    }
  }
  // Three can reorder draws by material. Compare the complete multiset.
  const byCount = (a,b) => a-b;
  assert.deepEqual(counts.sort(byCount), expectedDraws.sort(byCount));
  return counts.reduce((sum, n) => sum + n, 0);
}

async function capture(browser, city, mode, enabled) {
  const {path, shots} = cities[city];
  const page = await browser.newPage({viewport:{width:640,height:360}, deviceScaleFactor:1});
  const errors = [];
  page.on('pageerror', e => errors.push(e.message));
  try {
    const url = new URL('../../dist/'+path, import.meta.url);
    url.searchParams.set('renderer', mode);
    url.searchParams.set('cull', enabled);
    // Isolate culling from the intentionally different distant tree meshes.
    if (city === 'des-moines') url.searchParams.set('lod', '0');
    if (enabled === 'gpu') await page.addInitScript(observeIndirectDraws);
    await page.goto(url.href);
    const metro = city === 'metropolis';
    await page.waitForFunction(m => m ? window.metro?.host.stats.frameCount : !!window.shoot, metro, {timeout:90000});
    const backend = await page.evaluate(m => m ? window.metro.host.stats.backend :
      document.getElementById('status').textContent.toLowerCase(), metro);
    assert.ok(['webgpu','webgl2'].includes(backend));
    if (mode !== 'auto') assert.equal(backend, mode);
    const active = await page.evaluate(m => m ? window.metro.cull : window.cityStats().cull, metro);
    assert.equal(active, Boolean(enabled), 'requested culling mode did not take effect');
    const images = [], triangles = [], totals = [];
    const gpu = enabled === 'gpu' && backend === 'webgpu';
    if (enabled === 'gpu') {
      assert.equal(await page.evaluate(() => metro.cullStats().mode), gpu ? 'gpu' : 'chunks');
    }
    if (metro) {
      await page.addStyleTag({content:'body * { visibility:hidden } #city canvas { visibility:visible }'});
      // Settle resize and prime the shadow map from a fixed camera, so both
      // pages enter the first measured shot from the same renderer state.
      await page.evaluate(async () => {
        await new Promise(requestAnimationFrame);
        await new Promise(requestAnimationFrame);
        const host = window.metro.host;
        host.focus([0,220,240], [0,0,0]);
        await new Promise(requestAnimationFrame);
        await host.renderer().backend.device?.queue.onSubmittedWorkDone();
        await new Promise(requestAnimationFrame);
      });
    }
    for (const shot of shots) {
      if (metro) {
        await page.evaluate(async pose => {
          const host = window.metro.host;
          window.indirect?.reset();
          const frame = host.stats.frameCount;
          host.focus(pose.slice(0,3),pose.slice(3));
          await new Promise(requestAnimationFrame);
          if (host.stats.frameCount === frame) throw Error("camera move did not render");
          const renderer = host.renderer();
          if (renderer.backend.device) await renderer.backend.device.queue.onSubmittedWorkDone();
          else renderer.getContext().finish();
          await new Promise(requestAnimationFrame);
        }, shot);
        if (gpu) {
          const total = await verifyCompaction(page);
          assert.ok(total > 0, 'empty indirect draws');
          totals.push(total);
        }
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
    if (gpu) {
      assert.ok(new Set(totals).size > 1, 'indirect counts stayed fixed as the camera moved');
      console.log('Metropolis indirect instance totals across all passes', totals);
      // Restore while paused. All indirect buffers belong to the old device.
      await page.evaluate(async () => {
        const host = metro.host;
        const device = host.renderer().backend.device;
        const previous = host.stats.summary;
        indirect.reset();
        await host.recover();
        const next = host.renderer().backend.device;
        if (device === next || host.stats.summary !== previous || metro.cullStats().mode !== 'gpu') {
          throw Error('renderer recovery changed simulation or failed to replace the device');
        }
      });
      assert.equal(await verifyCompaction(page), totals.at(-1), 'recovery changed draw counts');
    }
    if (gpu) assert.deepEqual(await page.evaluate(() => window.deviceErrors), []);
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
  const gpu = modes.includes('--gpu');
  modes = modes.filter(m => m !== '--gpu');
  const decoder = await browser.newPage();
  for (const mode of modes.length ? modes : ['auto','webgl2']) {
    for (const city of gpu ? ['metropolis'] : process.env.CITY ? [process.env.CITY] : Object.keys(cities)) {
      const baseline = await capture(browser,city,mode,0);
      const culled = await capture(browser,city,mode,gpu ? 'gpu' : 1);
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
