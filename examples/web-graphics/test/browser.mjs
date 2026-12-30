import assert from 'node:assert/strict';
import {chromium, firefox} from 'playwright';

const dir = new URL('../../../dist/web-graphics/', import.meta.url);
const browser = process.env.FIREFOX ? await firefox.launch({executablePath:process.env.FIREFOX})
  : await chromium.launch({channel: process.env.CHROME_CHANNEL || 'chrome'});
console.log(browser.version());
try {
  for (const mode of process.argv.length > 2 ? process.argv.slice(2) : ['auto','webgpu','webgl2','legacy','fallback']) {
    const page = await browser.newPage({viewport:{width:1200,height:780}, reducedMotion:'reduce'});
    const errors = [];
    page.on('pageerror', e => errors.push(e.message));
    page.on('console', msg => { if (msg.type() === 'error') errors.push(msg.text()); });
    await page.addInitScript(forceFallback => {
      if (forceFallback) Object.defineProperty(navigator, 'gpu', {value:undefined});
      window.uploads = 0;
      // Ignore uniform buffer writes. Count real vertex and index transfers.
      for (const name of ['bufferData', 'bufferSubData']) {
        const proto = WebGL2RenderingContext.prototype;
        const orig = proto[name];
        proto[name] = function(target,...args) {
          if (target === this.ARRAY_BUFFER || target === this.ELEMENT_ARRAY_BUFFER) window.uploads++;
          return orig.call(this,target,...args);
        };
      }
      if (window.GPUQueue) {
        const orig = GPUQueue.prototype.writeBuffer;
        GPUQueue.prototype.writeBuffer = function(buffer,...args) {
          if (buffer.usage & (GPUBufferUsage.VERTEX | GPUBufferUsage.INDEX)) window.uploads++;
          return orig.call(this,buffer,...args);
        };
      }
    }, mode === 'fallback');
    const url = new URL(process.env.WASM64 ? 'test64.html' : 'test.html',dir);
    url.searchParams.set('renderer',mode === 'fallback' ? 'auto' : mode);
    await page.goto(url.href);
    await page.waitForFunction(() => window.preview || document.querySelector('#error').textContent);
    assert.deepEqual(errors, []);
    const backend = await page.evaluate(() => preview.backend);
    console.log(mode, backend);
    if (mode !== 'auto') assert.equal(backend, mode === 'fallback' ? 'webgl2' : mode);
    const path = new URL(mode+'.png',dir).pathname;
    await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => { preview.draw(); requestAnimationFrame(() => resolve()); })));
    const png = await page.screenshot({path});
    // Find a visible jade pixel inside the canvas and confirm its ray hits the mesh.
    const point = await page.evaluate(async base64 => {
      const bitmap = await createImageBitmap(new Blob([Uint8Array.from(atob(base64), c=>c.charCodeAt(0))]));
      const b = document.querySelector('canvas').getBoundingClientRect();
      const c = document.createElement('canvas');
      c.width = b.width;
      c.height = b.height;
      const ctx = c.getContext('2d');
      ctx.drawImage(bitmap,-b.x,-b.y);
      const pixels = ctx.getImageData(0,0,c.width,c.height).data;
      let hit, visible = 0;
      for (let i=0; i<pixels.length; i+=4) {
        if (pixels[i+1] < 80 || pixels[i+1] - pixels[i] < 35) continue;
        visible++;
        const x = (i/4)%c.width, y = Math.floor(i/4/c.width);
        // Click in the interior. Browser input rounds fractional CSS coordinates differently.
        if (!hit && x%8===0 && y%8===0 && [[0,0],[-5,0],[5,0],[0,-5],[0,5]].every(
          ([dx,dy])=>preview.pick(2*(x+dx)/b.width-1,1-2*(y+dy)/b.height))) hit = [b.x+x,b.y+y];
      }
      return {visible,hit,miss:!preview.pick(-.99,.99)};
    }, png.toString('base64'));
    assert.ok(point.visible > 10000 && point.hit && point.miss, JSON.stringify(point));
    await page.mouse.click(...point.hit);
    assert.equal(await page.locator('#finish').inputValue(), 'Copper');
    for (const [q,r] of [[5,4],[7,24]]) {
      await page.click('[data-q="'+q+'"]');
      await page.locator('#radius').evaluate((el,r) => {el.value=r;el.dispatchEvent(new Event('input'));},r);
      await page.evaluate(() => preview.draw());
    }
    const [before,after] = await page.evaluate(() => {
      const read = () => ({...preview.stats(),uploads:window.uploads});
      const before = read();
      preview.orbit();
      const after = read();
      preview.dispose();
      preview.dispose();
      return [before,after];
    });
    assert.equal(before.count,73728);
    assert.equal(before.meshCalls,5);
    assert.equal(before.copiedBytes,5*294912);
    assert.equal(before.indexUpdates,1);
    assert.deepEqual(after,{...before,frames:before.frames+120});
    assert.deepEqual(errors, []);
    console.log('pixels', point.visible, 'orbit',after.frames-before.frames,'extra uploads',after.uploads-before.uploads);
    await page.close();
  }
} finally { await browser.close(); }
