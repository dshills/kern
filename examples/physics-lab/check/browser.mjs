// Exercise the built standalone pages from file:// with real pointer input.
//   node examples/physics-lab/check/browser.mjs [webgpu|webgl2|auto ...]
import assert from 'node:assert/strict';
import {withBrowser} from '../../web-graphics/test/launch.mjs';

const lab = new URL('../../../dist/physics-lab/index.html', import.meta.url);
const direct = new URL('../../../dist/physics-study/direct/scene-test.html', import.meta.url);

// Ring node 0 rests at (1,0,0). Mirror draw_emit_camera for a unit ring at the
// origin and the host's min(1, aspect) zoom.
function nodeZero({x, y, width, height}) {
  const eye = [.352, .616, 4.4], norm = v => v.map(n => n / Math.hypot(...v));
  const back = norm(eye), right = norm([back[2], 0, -back[0]]);
  const up = [back[1]*right[2] - back[2]*right[1], back[2]*right[0] - back[0]*right[2], back[0]*right[1] - back[1]*right[0]];
  const depth = Math.hypot(...eye) - back[0];
  const scale = height/2 * Math.min(1, width/height) / Math.tan(.36) / depth;
  return [x + width/2 + right[0]*scale, y + height/2 - up[0]*scale];
}

async function open(browser, url) {
  const context = await browser.newContext({viewport:{width:1200,height:800}});
  const page = await context.newPage(), problems = [];
  page.on('pageerror', e => problems.push(e.message));
  page.on('console', m => { if (m.type() === 'error') problems.push(m.text()); });
  await page.goto(url);
  return {context, page, problems};
}

async function checkLab(browser, mode) {
  const {context, page, problems} = await open(browser, lab.href + '?test-lab&renderer=' + mode);
  try {
    const $ = id => page.locator('#' + id), state = () => page.evaluate(() => [...labState]);
    const settle = () => page.evaluate(async () => {
      for (let i = 0; i < 4; i++) await new Promise(requestAnimationFrame);
    });
    const seek = async tick => { await $('timeline').fill(String(tick)); await settle(); return state(); };
    const shot = () => page.locator('canvas').screenshot();
    const clickNode = async () => {
      await page.mouse.click(...nodeZero(await page.locator('canvas').boundingBox()));
      await settle();
      return (await state())[9];
    };
    await page.waitForFunction(() => !document.querySelector('#controls').disabled ||
      document.querySelector('#error').textContent, null, {timeout:15000});
    assert.equal(await $('error').textContent(), '');
    const status = await $('status').textContent();
    assert.match(status, mode === 'auto' ? /^WEB(GPU|GL2) / : RegExp('^' + mode.toUpperCase() + ' '));

    // Playback advances, and pause holds both the tick and the picture.
    await page.waitForFunction(() => labState[1] > 10);
    await $('play').click();
    await settle();
    const held = (await state())[1], picture = await shot();
    await page.waitForTimeout(200);
    assert.equal((await state())[1], held);
    assert((await shot()).equals(picture), 'paused picture changed');
    await $('step').click();
    await settle();
    assert.equal((await state())[1], held + 1);

    // Pick on the strongest ring, which stays whole without input.
    await $('mode').selectOption('3');
    await $('reset').click();
    await settle();
    assert.deepEqual((await state()).slice(1, 4), [0, 0, 1]);
    const initial = await shot(), plain = await seek(200), plainPicture = await shot();
    assert(!plainPicture.equals(initial), 'seek did not redraw');
    await seek(0);
    assert.equal(await clickNode(), 1, 'click on node 0 did not add an impulse');
    const kicked = await seek(200), kickedPicture = await shot();
    assert.notDeepEqual(kicked, plain);
    assert(!kickedPicture.equals(plainPicture), 'impulse did not move the picture');
    await seek(700);
    assert.deepEqual(await seek(200), kicked, 'seek back did not replay the impulse');
    assert.equal(await $('tick').textContent(), '200 / 1600');

    // Reset drops the input. A drag orbits without picking and reset undoes it.
    await $('reset').click();
    await settle();
    assert.equal((await state())[9], 0);
    assert((await shot()).equals(initial), 'reset did not restore the first picture');
    const at = nodeZero(await page.locator('canvas').boundingBox());
    await page.mouse.move(...at);
    await page.mouse.down();
    await page.mouse.move(at[0] - 120, at[1] + 40, {steps:5});
    await page.mouse.up();
    await settle();
    assert.equal((await state())[9], 0, 'drag was taken as a pick');
    assert(!(await shot()).equals(initial), 'drag did not orbit');
    await $('reset').click();
    await settle();

    // Both layouts must redraw at the new size and keep picking accurate.
    for (const size of [{width:390,height:844}, {width:1000,height:700}]) {
      await page.setViewportSize(size);
      await settle();
      const box = await page.evaluate(() => {
        const c = document.querySelector('canvas'), s = document.querySelector('#stage');
        return [c.width, c.height, s.clientWidth, s.clientHeight, document.documentElement.scrollWidth - innerWidth];
      });
      assert.deepEqual(box.slice(0, 2), box.slice(2, 4), 'canvas does not match the stage');
      assert(box[4] <= 0, size.width + ' px layout overflows by ' + box[4]);
      await page.locator('canvas').scrollIntoViewIfNeeded();
      assert.equal(await clickNode(), 1, 'pick missed at ' + size.width + ' px');
      await $('reset').click();
      await settle();
    }

    // Playback stops at the end, then Play starts again from zero.
    await seek(1590);
    await $('play').click();
    await page.waitForFunction(() => labState[1] === 1600 && document.querySelector('#play').textContent === 'Play');
    await $('play').click();
    await page.waitForFunction(() => labState[1] > 0 && labState[1] < 800);
    assert.equal(await $('error').textContent(), '');
    assert.deepEqual(problems, []);
    console.log('lab', mode, '->', status);
  } finally { await context.close(); }
}

// Kern Render draws the same scene through its generic page, without lab controls.
async function checkDirect(browser, mode) {
  const {context, page, problems} = await open(browser, direct.href + '?renderer=' + mode);
  try {
    await page.waitForFunction(() => window.kr?.info().presented > 2 ||
      document.querySelector('#error').textContent, null, {timeout:15000});
    assert.equal(await page.locator('#error').textContent(), '');
    const info = () => page.evaluate(() => kr.info());
    const {backend} = await info();
    if (mode !== 'auto') assert.equal(backend, mode);
    const before = await page.locator('canvas').screenshot();
    await page.waitForTimeout(500);
    assert(!(await page.locator('canvas').screenshot()).equals(before), 'animation did not move');
    await page.locator('#play').click();
    assert.equal((await info()).paused, true);
    await page.setViewportSize({width:390,height:844});
    await page.waitForFunction(() => {
      const c = document.querySelector('canvas'), s = document.querySelector('#stage');
      return c.width === s.clientWidth && c.height === s.clientHeight;
    });
    assert.equal(await page.locator('#error').textContent(), '');
    assert.deepEqual(problems, []);
    console.log('direct', mode, '->', backend);
  } finally { await context.close(); }
}

await withBrowser(async (browser, args) => {
  const failures = [];
  for (const mode of args.length ? args : ['auto', 'webgpu', 'webgl2']) {
    for (const check of [checkLab, checkDirect]) {
      try { await check(browser, mode); }
      catch (e) { failures.push(mode); console.error('FAIL', check.name, mode, e.stack); }
    }
  }
  if (failures.length) process.exitCode = 1;
});
