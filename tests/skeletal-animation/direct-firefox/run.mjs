// Optional, after npm --prefix examples/web-graphics ci and installing Firefox with
// examples/web-graphics/node_modules/.bin/playwright install firefox
// node examples/web-graphics/direct/wildlife-demo/build.mjs
// node tests/skeletal-animation/direct-firefox/run.mjs
import assert from 'node:assert/strict';
import {createRequire} from 'node:module';

const {firefox} = createRequire(new URL('../../../examples/web-graphics/package.json',import.meta.url))('playwright');
const demo = new URL('../../../dist/web-graphics/direct/wildlife.html',import.meta.url);
const browser = await firefox.launch();
console.log('Firefox',browser.version());

let webgpu;
async function run(mode,profile) {
  const page = await browser.newPage({offline:true,viewport:{width:960,height:640}});
  const errors = [];
  page.on('pageerror',e => errors.push(e.message));
  page.on('console',m => { if (m.type() === 'error') errors.push(m.text()); });
  try {
    const url = new URL(demo);
    if (mode !== 'auto') url.searchParams.set('renderer',mode);
    if (profile === 'PAL1') url.searchParams.set('profile',profile);
    await page.goto(url.href);
    await page.waitForSelector('html[data-motion=walking],html[data-state=stopped]',{state:'attached'});
    if (mode === 'auto' && profile === 'CPU')
      webgpu = await page.evaluate(async () => !!await navigator.gpu?.requestAdapter());
    const state = () => page.evaluate(() => ({...document.documentElement.dataset}));
    const start = await state();
    assert.equal(start.state,'playing',await page.innerText('#error'));
    console.log(mode,profile,'→',start.backend,start.profile,await page.innerText('#fallback'));
    assert.equal(start.profile,profile,await page.innerText('#reason'));
    if (mode !== 'auto') assert.equal(start.backend,mode);
    else assert.ok(['webgpu','webgl2'].includes(start.backend));

    // Compare the composited picture of the doe, away from the controls.
    const shot = () => page.screenshot({clip:{x:300,y:150,width:360,height:240}});
    // Firefox can still show the previous WebGPU frame after submission.
    // Require a new picture and a stable follow-up before the next input.
    async function settled(previous) {
      let last, since;
      const deadline = performance.now()+5000;
      while (performance.now() < deadline) {
        const image = await shot();
        if (!last?.equals(image)) since = performance.now();
        if (performance.now()-since >= 200 && !previous?.equals(image)) return image;
        last = image;
      }
      assert.fail('paused picture did not change and settle');
    }
    async function redraw(previous,action) {
      const before = +(await state()).frames;
      await action();
      await page.waitForFunction(n => +document.documentElement.dataset.frames > n,before);
      assert.equal((await state()).state,'paused');
      return settled(previous);
    }
    await page.click('#play');
    const walk = await settled();
    const home = await redraw(walk,() => page.click('#replay'));
    const orbit = await redraw(home,async () => {
      await page.mouse.move(480,320);
      await page.mouse.down();
      await page.mouse.move(620,350,{steps:8});
      await page.mouse.up();
    });
    assert.equal((await state()).pick,undefined,'drag counted as a tap');
    const reset = await redraw(orbit,() => page.click('#reset'));
    assert.ok(reset.equals(home),'reset did not restore the paused picture');
    await page.click('#play');
    await page.waitForFunction(n => +document.documentElement.dataset.frames > n+3,+(await state()).frames);
    assert.equal((await state()).state,'playing');
    await page.click('#play');
    const resumed = await settled(home);
    const tapped = await redraw(resumed,() => page.mouse.click(480,210));
    assert.match((await state()).pick,/^3[0-4]$/);
    assert.ok(tapped.equals(home),'tap did not replay the walk');
    assert.deepEqual(errors,[]);
  } finally { await page.close(); }
}

try {
  for (const mode of ['auto','webgl2','webgpu']) {
    if (mode === 'webgpu' && !webgpu) {
      console.log('Skipping forced WebGPU, no adapter');
      continue;
    }
    for (const profile of ['CPU','PAL1']) await run(mode,profile);
  }
} finally { await browser.close(); }
