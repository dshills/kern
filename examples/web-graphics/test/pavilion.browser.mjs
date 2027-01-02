// Run after npm run pavilion. The stage has no scene-specific renderer.
import assert from 'node:assert/strict';
import {withBrowser} from './launch.mjs';

const scene = new URL('../../../dist/web-graphics/pavilion/scene-test.html', import.meta.url);
await withBrowser(async browser => {
  for (const mode of ['auto', 'webgpu', 'webgl2']) {
    const page = await browser.newPage({viewport: {width: 1120, height: 800},
      deviceScaleFactor: 2, reducedMotion: 'reduce', offline: true});
    const errors = [];
    page.on('pageerror', e => errors.push(e.message));
    page.on('console', m => { if (m.type() === 'error') errors.push(m.text()); });
    try {
      await page.goto(scene.href + '?renderer=' + mode);
      await page.waitForFunction(() => window.host?.stats.frameCount || document.querySelector('#error').textContent);
      assert.equal(await page.textContent('#error'), '');
      const backend = await page.evaluate(() => host.stats.backend);
      if (mode !== 'auto') assert.equal(backend, mode);
      assert.ok((await page.textContent('#status')).includes(backend.toUpperCase()));
      assert.ok(await page.evaluate(() => {
        const canvas = host.renderer().domElement;
        return host.renderer().shadowMap.enabled &&
          canvas.width === Math.floor(canvas.clientWidth * 1.5) &&
          document.querySelector('article').getBoundingClientRect().right <= canvas.getBoundingClientRect().left;
      }));
      for (const id of [40, 30]) {
        const {x,y,prior} = await page.evaluate(id => {
          const rect = host.renderer().domElement.getBoundingClientRect();
          const object = host.view.get(id);
          for (let j = 30; j < 70; j++) for (let i = 36; i < 66; i++) {
            const x = rect.x + rect.width * i / 100, y = rect.y + rect.height * j / 100;
            if (host.view.pick(i / 50 - 1, 1 - j / 50).id === id)
              return {x, y, prior: id === 40 ? object.material.color.getHex() : object.instanceMatrix.version};
          }
          throw Error('No visible pick for ' + id);
        }, id);
        await page.mouse.click(x,y);
        await page.waitForFunction(({id,prior}) => {
          const object = host.view.get(id);
          return (id === 40 ? object.material.color.getHex() : object.instanceMatrix.version) !== prior;
        }, {id,prior}, {timeout: 5000});
      }
      await page.setViewportSize({width: 390, height: 844});
      await page.waitForFunction(() => host.renderer().domElement.width === 585);
      await page.evaluate(() => host.recover());
      assert.equal(await page.evaluate(() => host.stats.stopped), false);
      assert.deepEqual(errors, []);
      console.log(mode, backend, 'picks, resize and recovery passed');
    } finally { await page.close(); }
  }
});
