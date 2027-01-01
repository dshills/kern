// Loses the GPU under Spline Flight in desktop Chrome, offline, and checks that
// the scene host brings its HDR studio back. environment.browser.mjs replaces a
// renderer by hand. Here the host notices the loss and recovers by itself.
//
//   npm --prefix examples/web-graphics ci
//   npm --prefix examples/web-graphics run spline-flight
//   node tests/web-graphics/environment-recovery.browser.mjs [webgpu] [webgl2] [fallback]
//
// CHROME_BIN or CHROME_CHANNEL chooses a browser.
import assert from 'node:assert/strict';
import {withBrowser} from '../../examples/web-graphics/test/launch.mjs';

const built = new URL('../../dist/web-graphics/spline-flight/scene-test.html', import.meta.url);
const PALETTES = 3;

// Mean difference of a color channel, out of 255.
function difference(page, a, b) {
  return page.evaluate(async shots => {
    const [a, b] = await Promise.all(shots.map(async shot => {
      const image = new Image();
      image.src = 'data:image/png;base64,' + shot;
      await image.decode();
      const context = new OffscreenCanvas(image.width, image.height).getContext('2d');
      context.drawImage(image, 0, 0);
      return context.getImageData(0, 0, image.width, image.height).data;
    }));
    if (a.length !== b.length) throw Error('The canvas changed size');
    let sum = 0;
    for (let i = 0; i < a.length; i++) sum += Math.abs(a[i] - b[i]); // alpha is always 255
    return sum / (a.length * 3 / 4);
  }, [a, b].map(shot => shot.toString('base64')));
}

async function check(browser, mode, reference) {
  // Reduced motion starts the page paused, so every picture has the same pose.
  const page = await browser.newPage({viewport: {width: 1200, height: 780}, deviceScaleFactor: 1,
    reducedMotion: 'reduce', offline: true});
  const errors = [];
  page.on('pageerror', e => errors.push(e.message));
  page.on('console', m => { if (m.type() === 'error') errors.push(m.text()); });
  const url = new URL(built);
  const fallback = mode === 'fallback';
  let backend = fallback ? 'webgpu' : mode;
  if (!fallback) url.searchParams.set('renderer', mode);
  await page.goto(url.href);

  const stats = () => page.evaluate(() => host.stats);
  async function healthy() {
    assert.equal(await page.locator('#error').textContent(), '');
    assert.deepEqual(errors, []);
    assert.equal(await page.locator('#status').textContent(), `● ${backend.toUpperCase()}  /  wasm32`);
    assert.equal((await stats()).backend, backend);
  }
  async function picture() {
    await page.evaluate(() => new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done))));
    return page.locator('canvas').screenshot();
  }
  const texels = () => page.evaluate(() => [...host.view.scene.environment.image.data]);
  // A real click. The host picks, Kern answers, and a new studio is drawn.
  async function repaint([x, y, id]) {
    const before = await stats(), sky = await texels();
    await page.mouse.click(x, y);
    await page.waitForFunction(n => host.stats.materialUpdates > n || host.stats.stopped,
      before.materialUpdates, {timeout: 5000});
    await healthy();
    assert.match(await page.locator('#selection').textContent(), new RegExp(`^Node ${id}\\b`));
    assert.notDeepEqual(await texels(), sky, 'a pick replaces the studio');
    return picture();
  }

  await page.waitForFunction(() => window.host?.stats.frameCount || document.querySelector('#error').textContent);
  await healthy();
  const point = await page.evaluate(() => {
    const b = host.renderer().domElement.getBoundingClientRect();
    for (let y = .2; y < .8; y += .04) for (let x = .3; x < .8; x += .04) {
      const px = Math.floor(b.x + x*b.width), py = Math.floor(b.y + y*b.height);
      const {id} = host.view.pick((px-b.x)*2/b.width-1, 1-(py-b.y)*2/b.height);
      if (id) return [px, py, id];
    }
  });
  assert.ok(point, 'nothing to pick');

  const first = await picture();
  const before = await repaint(point);
  const palette = await difference(page, first, before);
  assert.ok(palette > 1, `the palette changes the picture by only ${palette}`);

  const sky = await texels(), start = await stats();
  // Only after the first WebGPU draw, make the next adapter unavailable.
  // Auto mode should retry WebGPU and then switch to WebGL 2.
  await page.evaluate(fallback => {
    if (fallback) navigator.gpu.requestAdapter = async () => {
      window.retried = true;
      return null;
    };
    const renderer = host.renderer(), {device} = renderer.backend;
    window.lost = {renderer, environment: host.view.scene.environment};
    if (device) {
      device.lost.then(() => { lost.confirmed = true; });
      device.destroy();
    } else {
      const gl = renderer.getContext();
      gl.canvas.addEventListener('webglcontextlost', () => { lost.confirmed = gl.isContextLost(); });
      gl.getExtension('WEBGL_lose_context').loseContext();
    }
  }, fallback);
  await page.waitForFunction(() => host.stats.stopped ||
    lost.confirmed && host.renderer() && host.renderer() !== lost.renderer, null, {timeout: 10000});
  if (fallback) {
    assert.ok(await page.evaluate(() => window.retried), 'WebGPU recovery was never attempted');
    backend = 'webgl2';
  }
  await healthy();
  assert.equal(await page.locator('canvas').count(), 1);

  // The paused host draws one frame on its new device. Nothing here asks for another.
  const after = await picture();
  // Compare like with like. The two backends rasterize edges differently.
  const restored = await difference(page, reference ?? before, after);
  assert.ok(restored < .05, `recovery changes the picture by ${restored}`);
  assert.ok(await page.evaluate(() => host.view.scene.environment === lost.environment), 'the studio was replaced');
  assert.deepEqual(await texels(), sky);
  const end = await stats();
  assert.equal(end.frameCount, start.frameCount + 1);
  for (const key of ['geometryUpdates', 'materialUpdates', 'instanceUpdates', 'liveObjects']) {
    assert.equal(end[key], start[key], `recovery repeated ${key}`);
  }

  // The same pixel still picks. Each click filters a new studio on the new
  // device, and a full cycle returns to the restored picture.
  let cycled;
  for (let i = 0; i < PALETTES; i++) {
    cycled = await repaint(point);
    if (i < PALETTES - 1) assert.ok(await difference(page, after, cycled) > 1, 'a pick after recovery changes the picture');
  }
  const cycle = await difference(page, after, cycled);
  assert.ok(cycle < .05, `a palette cycle after recovery changes the picture by ${cycle}`);

  // Without the studio the picture is plainly different, so the checks above see it.
  const {frameCount} = await stats();
  await page.evaluate(() => { host.view.scene.environment = null; host.pause(true); });
  await page.waitForFunction(n => host.stats.frameCount > n, frameCount);
  const unlit = await difference(page, after, await picture());
  assert.ok(unlit > 1, `the studio adds only ${unlit}`);

  await page.evaluate(() => host.dispose());
  await healthy();
  await page.close();
  console.log(browser.version(), mode, {node: point[2], palette, restored, cycle, unlit});
  return before;
}

await withBrowser(async (browser, modes) => {
  const requested = modes.length ? modes : ['webgpu', 'webgl2', 'fallback'];
  if (requested.includes('webgpu')) await check(browser, 'webgpu');
  if (requested.includes('webgl2') || requested.includes('fallback')) {
    const reference = await check(browser, 'webgl2');
    if (requested.includes('fallback')) await check(browser, 'fallback', reference);
  }
  for (const mode of requested) assert.ok(['webgpu', 'webgl2', 'fallback'].includes(mode), mode);
});
