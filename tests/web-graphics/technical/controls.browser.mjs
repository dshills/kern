// node tests/web-graphics/technical/controls.browser.mjs path/to/scene-test.html [auto webgpu webgl2]
import assert from 'node:assert/strict';
import {pathToFileURL} from 'node:url';
import {withBrowser} from '../../../examples/web-graphics/test/launch.mjs';

// Observe what reaches Kern after coalescing, independent of mesh IDs and shape.
// Leave the ordinary-motion run untouched for native Wasm signature checks.
function traceCuts() {
  window.cuts = [];
  WebAssembly.Instance = class extends WebAssembly.Instance {
    get exports() {
      const api = super.exports;
      if (!api.flange_cutaway) return api;
      return {...api, flange_cutaway(state, angle) {
        window.cuts.push(angle);
        return api.flange_cutaway(state, angle);
      }};
    }
  };
}

async function paused(page) {
  assert.equal(await page.locator('#play').textContent(), 'Play');
  const steps = await page.evaluate(async () => {
    const tick = () => new Promise(resolve => requestAnimationFrame(resolve));
    await tick();
    const start = samples.length;
    await tick();
    await tick();
    return samples.length - start;
  });
  assert.equal(steps, 0, 'paused scene kept stepping');
}

async function controls(page) {
  const toggle = page.getByRole('checkbox', {name: 'Cutaway'});
  const range = page.getByRole('slider', {name: 'Cut angle'});
  const key = key => page.keyboard.press(key);
  async function angle(value, enabled = true) {
    assert.equal(await toggle.isChecked(), enabled);
    assert.equal(await range.isEnabled(), enabled);
    assert.equal(await range.inputValue(), String(value));
    assert.equal(await range.getAttribute('aria-valuetext'), value + (value === 1 ? ' degree' : ' degrees'));
    assert.ok(await page.getByText(value + '°', {exact: true}).isVisible());
    await paused(page);
    assert.deepEqual(await page.evaluate(() => cuts.splice(0)), [enabled ? value : 360]);
  }

  assert.equal(await toggle.isChecked(), false);
  assert.ok(await range.isDisabled());
  await page.locator('#reset').focus();
  await key('Tab');
  assert.ok(await toggle.evaluate(el => el === document.activeElement));
  await key('Space');
  await angle(135);
  await key('Tab');
  assert.ok(await range.evaluate(el => el === document.activeElement));
  await key('Home');
  await angle(0);
  await key('ArrowRight');
  await angle(1);
  await key('End');
  await angle(359);
  await key('Home');
  await angle(0);

  // One task, so there cannot be a frame between these input events.
  const before = await range.evaluate(el => {
    const count = samples.length;
    for (const value of [12, 200, 87]) {
      el.valueAsNumber = value;
      el.dispatchEvent(new Event('input', {bubbles: true}));
    }
    return count;
  });
  await angle(87);
  assert.equal(await page.evaluate(() => samples.length), before + 1);

  assert.ok(await page.evaluate(async () => {
    const canvas = host.renderer().domElement;
    await host.recover();
    return !canvas.isConnected && document.querySelector('#stage canvas') === host.renderer().domElement;
  }), 'renderer did not replace the canvas');
  await paused(page);
  assert.deepEqual(await page.evaluate(() => cuts), [], 'recovery replayed a cut');
  assert.equal(await range.inputValue(), '87');
  await key('ArrowLeft');
  await angle(86);
  await key('Shift+Tab');
  await key('Space');
  await angle(86, false);
  await key('Space');
  await angle(86);
}

async function run(browser, url, mode, reducedMotion) {
  const narrow = reducedMotion === 'reduce';
  const viewport = narrow ? {width: 320, height: 740} : {width: 1280, height: 800};
  const page = await browser.newPage({offline: true, reducedMotion, viewport});
  const errors = [];
  page.on('pageerror', e => errors.push(e.message));
  page.on('console', m => { if (m.type() === 'error') errors.push(m.text()); });
  if (narrow) await page.addInitScript(traceCuts);
  await page.goto(url.href);
  await page.waitForFunction(() => window.host?.stats.frameCount || document.querySelector('#error').textContent);
  const healthy = async () => {
    assert.equal(await page.locator('#error').textContent(), '');
    assert.deepEqual(errors, []);
    const {backend, stopped} = await page.evaluate(() => host.stats);
    assert.equal(stopped, false);
    assert.ok(['webgpu', 'webgl2'].includes(backend));
    if (mode !== 'auto') assert.equal(backend, mode);
    assert.equal(await page.locator('#status').textContent(), '● ' + backend.toUpperCase() + '  /  wasm32');
    return backend;
  };
  const backend = await healthy();
  if (narrow) {
    await paused(page);
    await controls(page);
    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth &&
      [...document.querySelectorAll('article input, nav button, #stage canvas')].every(el => {
        const r = el.getBoundingClientRect();
        return r.left >= 0 && r.right <= innerWidth && r.width > 0 && r.height > 0;
      })), 'narrow layout clips the scene or controls');
  } else {
    const play = page.locator('#play');
    assert.equal(await play.textContent(), 'Pause');
    await page.waitForFunction(() => samples.length >= 3);
    await play.click();
    await paused(page);
    const before = await page.evaluate(() => samples.length);
    await page.getByRole('checkbox', {name: 'Cutaway'}).press('Space');
    await paused(page);
    assert.equal(await page.evaluate(() => samples.length), before + 1);
    const count = await page.evaluate(() => samples.length);
    await play.click();
    await page.waitForFunction(n => samples.length > n + 2, count);
    // Just above the stacked layout, the article margin can push the slider
    // into the orbit area even when the page itself has no overflow.
    await page.setViewportSize({width: 880, height: 650});
    const slider = await page.getByRole('slider', {name: 'Cut angle'}).boundingBox();
    const canvas = await page.locator('#stage canvas').boundingBox();
    assert.ok(slider.x + slider.width <= canvas.x + 0.5, 'cut angle overlaps the canvas');
  }
  await healthy();
  console.log(mode, backend, reducedMotion, viewport.width, 'OK');
  await page.close();
}

export async function check(browser, [file, ...modes]) {
  assert.ok(file, 'Pass the path to the built scene-test.html');
  for (const mode of modes.length ? modes : ['auto']) {
    const url = pathToFileURL(file);
    if (mode !== 'auto') url.searchParams.set('renderer', mode);
    for (const motion of ['no-preference', 'reduce']) await run(browser, url, mode, motion);
  }
}

if (import.meta.main) await withBrowser(check);
