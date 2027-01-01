// Desktop offline browser verification and screenshot capture for spline-flight.
// Opens the built standalone scene-test.html directly via file:// (offline: true,
// no server) in Chrome across auto, webgpu, and webgl2, checks the actual
// reported backend in the page header, verifies animation, zero geometry
// uploads and a round trip through the picked palettes, and saves captures for
// visual inspection.
import assert from 'node:assert/strict';
import {mkdirSync} from 'node:fs';
import {fileURLToPath} from 'node:url';
import {resolve} from 'node:path';
import {withBrowser} from '../../examples/web-graphics/test/launch.mjs';
import {trackUploads} from '../../examples/web-graphics/test/uploads.mjs';

const distDir = new URL('../../dist/web-graphics/spline-flight/', import.meta.url);
const captureDir = resolve(fileURLToPath(distDir), 'captures');
mkdirSync(captureDir, {recursive: true});

// A palette that comes back must match its first frame. Allow a GPU some rounding:
// a small mean (in 8-bit levels), and few pixels with a channel further off.
const SAME_MEAN = 0.05;
const SAME_LEVELS = 4;
const SAME_OUTLIERS = 1e-4;

// The mean difference per channel, and the share of pixels beyond SAME_LEVELS.
async function pixelDiff(page, aBuf, bBuf) {
  return page.evaluate(async ([a64, b64, levels]) => {
    const load = async src => {
      const img = new Image();
      img.src = 'data:image/png;base64,' + src;
      await img.decode();
      const c = document.createElement('canvas');
      c.width = img.width;
      c.height = img.height;
      const ctx = c.getContext('2d');
      ctx.drawImage(img, 0, 0);
      return ctx.getImageData(0, 0, c.width, c.height);
    };
    const [first, second] = await Promise.all([load(a64), load(b64)]);
    if (first.width !== second.width || first.height !== second.height) throw Error('Screenshot sizes differ');
    const a = first.data, b = second.data;
    let sum = 0, outliers = 0;
    for (let i = 0; i < a.length; i += 4) {
      const r = Math.abs(a[i] - b[i]);
      const g = Math.abs(a[i + 1] - b[i + 1]);
      const blue = Math.abs(a[i + 2] - b[i + 2]);
      sum += r + g + blue;
      if (Math.max(r, g, blue) > levels) outliers++;
    }
    return {mean: sum / ((a.length / 4) * 3), outliers: outliers / (a.length / 4)};
  }, [aBuf.toString('base64'), bBuf.toString('base64'), SAME_LEVELS]);
}

async function verifyMode(browser, mode) {
  const page = await browser.newPage({
    viewport: {width: 1440, height: 900},
    reducedMotion: 'reduce',
    offline: true,
  });
  const errors = [];
  page.on('pageerror', e => {
    console.error(e);
    errors.push(e.message);
  });
  page.on('console', msg => {
    if (msg.type() === 'error') {
      console.error(msg.text());
      errors.push(msg.text());
    }
  });

  const url = new URL('scene-test.html', distDir);
  const fallback = mode === 'fallback';
  if (!fallback && mode !== 'auto') url.searchParams.set('renderer', mode);
  url.searchParams.set('benchmark', '');

  await page.addInitScript(trackUploads, fallback);
  await page.goto(url.href);
  await page.waitForFunction(() => window.host?.stats.frameCount || document.querySelector('#error').textContent);

  const healthy = async () => {
    assert.equal(await page.locator('#error').textContent(), '');
    assert.deepEqual(errors, []);
  };
  await healthy();

  const stats = () => page.evaluate(() => host.stats);
  const start = await stats();
  const header = (await page.locator('#status').textContent()).trim();
  if (fallback) {
    assert.equal(start.backend, 'webgl2', 'Auto must fall back to WebGL 2 without WebGPU');
  } else if (mode === 'auto') {
    assert.ok(['webgpu', 'webgl2'].includes(start.backend), `Unexpected auto backend: ${start.backend}`);
  } else {
    assert.equal(start.backend, mode, `Expected forced backend ${mode}, got ${start.backend}`);
  }
  assert.equal(header, '● ' + start.backend.toUpperCase() + '  /  wasm32', `Header mismatch: ${header}`);

  const initialUploads = await page.evaluate(() => window.uploads);
  const startShot = await page.screenshot({path: resolve(captureDir, `${mode}-start.png`)});

  // Unpause and fly for ~45 frames (0.75s at fixed 1/60s benchmark delta) to verify motion + zero uploads.
  await page.evaluate(() => host.pause(false));
  await page.waitForFunction(n => host.stats.frameCount >= n + 45, start.frameCount, {timeout: 10000});
  await page.evaluate(() => host.pause(true));
  await healthy();

  const afterFlight = await stats();
  assert.equal(afterFlight.geometryUpdates, start.geometryUpdates, 'Flight must not re-upload geometry');
  assert.equal(afterFlight.instanceUpdates, start.instanceUpdates, 'Flight must not re-upload instances');
  assert.equal(await page.evaluate(() => window.uploads), initialUploads, 'Flight must not transfer GPU buffers');

  const midShot = await page.screenshot({path: resolve(captureDir, `${mode}-flight.png`)});
  const flightDiff = (await pixelDiff(page, startShot, midShot)).mean;
  assert.ok(flightDiff > 1.5, `Expected visible camera flight movement in ${mode}, diff=${flightDiff.toFixed(2)}`);

  // In auto mode, capture additional phases along the loop (crest, valley, palette switch, and elevated overview).
  if (mode === 'auto') {
    // Advance ~300 more frames (~5.75s total -> rising over first elevation crest)
    await page.evaluate(() => host.pause(false));
    await page.waitForFunction(n => host.stats.frameCount >= n + 300, afterFlight.frameCount, {timeout: 15000});
    await page.evaluate(() => host.pause(true));
    await page.screenshot({path: resolve(captureDir, 'auto-crest.png')});

    // Advance ~360 more frames (~11.75s total -> sweeping through valley)
    const crestStats = await stats();
    await page.evaluate(() => host.pause(false));
    await page.waitForFunction(n => host.stats.frameCount >= n + 360, crestStats.frameCount, {timeout: 15000});
    await page.evaluate(() => host.pause(true));
    await page.screenshot({path: resolve(captureDir, 'auto-valley.png')});
  }

  // Cycle the palettes with real clicks while paused. None may touch geometry, and
  // each palette must look the same when it returns.
  const pickPoint = await page.evaluate(() => {
    const b = host.renderer().domElement.getBoundingClientRect();
    for (let y = 0.15; y <= 0.85; y += 0.04) {
      for (let x = 0.15; x <= 0.85; x += 0.04) {
        const px = Math.floor(b.x + x * b.width);
        const py = Math.floor(b.y + y * b.height);
        const hit = host.view.pick((px - b.x) * 2 / b.width - 1, 1 - (py - b.y) * 2 / b.height);
        if (hit.id !== 0) return [px, py, hit.id];
      }
    }
    return null;
  });
  assert.ok(pickPoint, `Expected pickable architectural surface in ${mode}`);

  // The host renders on demand while paused. Let the last frame reach the screen,
  // and compare the canvas alone: the footer names the picked node.
  const capture = async () => {
    await page.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))));
    return page.locator('canvas').screenshot();
  };
  const pose = () => page.evaluate(() => {
    const {camera} = host.view;
    return [...camera.matrixWorld.elements, ...camera.projectionMatrix.elements];
  });
  const cycleStart = await stats();
  const cyclePose = await pose();
  const shots = [await capture()];
  // Three picks return to the first palette. A fourth also checks the second one,
  // which shows that the cycle repeats.
  for (let pick = 1; pick <= 4; pick++) {
    const before = await stats();
    await page.mouse.click(pickPoint[0], pickPoint[1]);
    await page.waitForFunction(n => host.stats.frameCount > n || host.stats.stopped, before.frameCount, {timeout: 5000});
    shots.push(await capture());
    await healthy();
    assert.match(await page.locator('#selection').textContent(), new RegExp(`^Node ${pickPoint[2]}\\b`));

    const after = await stats();
    assert.ok(after.materialUpdates > before.materialUpdates, `Pick ${pick} should update palette materials`);
    assert.equal(after.geometryUpdates, cycleStart.geometryUpdates, `Pick ${pick} must not re-upload geometry`);
    assert.equal(after.instanceUpdates, cycleStart.instanceUpdates, `Pick ${pick} must not re-upload instances`);
    assert.equal(await page.evaluate(() => window.uploads), initialUploads, `Pick ${pick} must not transfer GPU buffers`);
    assert.deepEqual(await pose(), cyclePose, `Pick ${pick} must not move the paused camera`);
    if (pick === 1) await page.screenshot({path: resolve(captureDir, `${mode}-palette.png`)});
  }

  // The palettes must differ from each other, or returning to one proves nothing.
  const paletteDiffs = [];
  for (const [i, j] of [[0, 1], [1, 2], [0, 2]]) {
    const {mean} = await pixelDiff(page, shots[i], shots[j]);
    assert.ok(mean > 1.0, `Expected palettes ${i} and ${j} to differ in ${mode}, diff=${mean.toFixed(2)}`);
    paletteDiffs.push(mean.toFixed(2));
  }
  const returnDiffs = [];
  for (const [i, j] of [[0, 3], [1, 4]]) {
    const {mean, outliers} = await pixelDiff(page, shots[i], shots[j]);
    assert.ok(mean <= SAME_MEAN && outliers <= SAME_OUTLIERS,
      `Palette ${i} changed after a full cycle in ${mode}: diff=${mean.toFixed(4)}, outliers=${(outliers * 100).toFixed(3)}%`);
    returnDiffs.push(mean.toFixed(4));
  }

  if (mode === 'auto') {
    // Capture an elevated external overview of the entire 3D sculptural loop while paused.
    await page.evaluate(() => host.focus([0, 34, 48], [0, 0, 0]));
    await page.waitForFunction(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(() => r(true)))));
    await page.screenshot({path: resolve(captureDir, 'auto-overview.png')});
  }

  // Clean disposal.
  await page.evaluate(() => {
    host.dispose();
    host.dispose();
  });
  assert.equal((await stats()).liveObjects, 0);
  assert.equal(await page.locator('canvas').count(), 0);
  await healthy();
  await page.close();

  console.log(`${mode}: verified backend=${start.backend} header="${header}" flightDiff=${flightDiff.toFixed(2)} paletteDiffs=${paletteDiffs} returnDiffs=${returnDiffs}`);
}

const requested = process.argv.slice(2);
const modes = requested.length ? requested : ['auto', 'webgpu', 'webgl2'];

async function verifyProductionOffline(browser) {
  const page = await browser.newPage({
    viewport: {width: 1440, height: 900},
    offline: true,
  });
  const errors = [];
  page.on('pageerror', e => errors.push(e.message));
  page.on('console', msg => { if (msg.type() === 'error') errors.push(msg.text()); });

  const url = new URL('scene.html', distDir);
  await page.goto(url.href);
  await page.waitForFunction(() => !document.querySelector('#status').textContent.startsWith('Loading'));
  const header = (await page.locator('#status').textContent()).trim();
  assert.equal(await page.locator('h1').textContent(), 'Spline Flight');
  assert.match(await page.locator('p').first().textContent(), /change the lighting/);
  assert.match(header, /^● (WEBGPU|WEBGL2)  \/  wasm32$/, `Unexpected production header: ${header}`);
  assert.equal(await page.locator('#error').textContent(), '');
  assert.equal(await page.locator('#play').textContent(), 'Pause');
  await page.locator('#play').click();
  assert.equal(await page.locator('#play').textContent(), 'Play');
  assert.deepEqual(errors, []);
  await page.close();
  console.log(`production scene.html (offline): verified header="${header}"`);
}

await withBrowser(async browser => {
  for (const mode of modes) {
    await verifyMode(browser, mode);
  }
  await verifyProductionOffline(browser);
});
