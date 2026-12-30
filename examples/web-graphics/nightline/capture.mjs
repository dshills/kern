import assert from 'node:assert/strict';
import {mkdirSync, writeFileSync} from 'node:fs';
import {resolve} from 'node:path';
import {withBrowser} from '../test/launch.mjs';

const dir = resolve(import.meta.dirname, '../../../dist/nightline');

async function load(browser, mode, capture) {
  const page = await browser.newPage({
    viewport: capture ? {width: 1920, height: 800} : {width: 1200, height: 720},
    reducedMotion: 'reduce'
  });
  page.on('pageerror', error => console.error(error));
  page.on('console', msg => {
    if (msg.type() === 'error') console.error(msg.text());
  });
  const url = new URL('../../../dist/nightline/index.html', import.meta.url);
  url.searchParams.set('renderer', mode);
  if (capture) url.searchParams.set('capture', '');
  await page.goto(url.href);
  const status = page.locator('#status');
  await page.waitForFunction(() => !document.querySelector('#status').textContent.startsWith('Loading'));
  const header = await status.textContent();
  console.log(mode, header);
  assert.match(header, /^(WEBGPU|WEBGL2) \/ wasm32$/);
  if (mode !== 'auto') assert.equal(header, mode.toUpperCase() + ' / wasm32');
  return page;
}

// Compare the coupe region, allowing small differences between GPU passes.
async function difference(page, left, right) {
  return page.evaluate(async images => {
    const pixels = await Promise.all(images.map(async src => {
      const img = new Image();
      img.src = 'data:image/png;base64,' + src;
      await img.decode();
      const c = document.createElement('canvas');
      c.width = 400;
      c.height = 160;
      const ctx = c.getContext('2d');
      ctx.drawImage(img, -300, -300);
      return ctx.getImageData(0, 0, c.width, c.height).data;
    }));
    return pixels[0].reduce((sum, v, i) => sum + Math.abs(v - pixels[1][i]), 0) / pixels[0].length;
  }, [left.toString('base64'), right.toString('base64')]);
}

async function verify(browser, mode) {
  const page = await load(browser, mode, false);
  const canvas = page.locator('canvas');
  const play = page.locator('#play');
  assert.equal(await play.textContent(), 'Play');
  const before = await canvas.screenshot({path: resolve(dir, mode + '.png')});
  const click = () => canvas.click({position: {x: 480, y: 354}});
  await click();
  const after = await canvas.screenshot({path: resolve(dir, mode + '-paint.png')});
  assert(await difference(page, before, after) > 2, 'Expected the car to change finish');
  await click();
  assert(
      await difference(page, before, await canvas.screenshot()) < 0.5,
      'Expected the original finish to return');
  await play.click();
  assert.equal(await play.textContent(), 'Pause');
  await page.waitForFunction(
      () => new Promise(done => requestAnimationFrame(() => requestAnimationFrame(() => done(true)))));
  await play.click();
  assert.equal(await play.textContent(), 'Play');
  assert(await difference(page, before, await canvas.screenshot()) > 2, 'Expected the camera to move');
  await page.close();
  console.log(mode, 'paint, play and pause passed');
}

await withBrowser(async (browser, [mode = 'auto']) => {
  if (mode === 'verify') {
    for (const backend of ['auto', 'webgpu', 'webgl2']) await verify(browser, backend);
    return;
  }
  const page = await load(browser, mode, true);
  mkdirSync(resolve(dir, 'frames'), {recursive: true});
  for (let i = 0; i < 240; i++) {
    const data = await page.evaluate(dt => window.shoot(dt), i ? 1 / 30 : 0);
    writeFileSync(
        resolve(dir, 'frames', String(i).padStart(4, '0') + '.png'), Buffer.from(data, 'base64'));
    if (i % 30 === 0) console.log('Second', i / 30 + 1, 'of 8');
  }
});
