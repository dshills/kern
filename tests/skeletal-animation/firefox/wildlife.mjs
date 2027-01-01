import assert from 'node:assert/strict';
import {access, constants} from 'node:fs/promises';
import {createRequire} from 'node:module';
import {withBrowser} from '../../../examples/web-graphics/test/launch.mjs';

const [mode='auto',...extra] = process.argv.slice(2);
if (extra.length || !['auto','webgpu','webgl2'].includes(mode))
  throw Error('Usage: node tests/skeletal-animation/firefox/wildlife.mjs [auto|webgpu|webgl2]');

const require = createRequire(new URL('../../../examples/web-graphics/package.json',import.meta.url));
process.env.FIREFOX ||= require('playwright').firefox.executablePath();
await access(process.env.FIREFOX,constants.X_OK).catch(() => {
  throw Error('Missing Playwright Firefox at '+process.env.FIREFOX+
    '. Run npx playwright install firefox in examples/web-graphics or set FIREFOX.');
});

await withBrowser(async browser => {
  console.log('Firefox',browser.version(),process.platform,process.arch,
    process.env.FIREFOX_HEADED ? 'headed' : 'headless','requested',mode);
  const page = await browser.newPage({viewport:{width:1200,height:780},reducedMotion:'reduce'});
  page.setDefaultTimeout(15000);
  const errors = [];
  page.on('pageerror',e=>errors.push(e.message));
  page.on('console',m=>{ if (m.type()==='error') errors.push(m.text()); });
  const play = page.locator('#play');
  const canvas = page.locator('#stage canvas');
  async function still(z) {
    assert.equal(await play.textContent(),'Play');
    const stable = await page.evaluate(async z => {
      // Allow a queued resize paint, then check several browser frames.
      await new Promise(requestAnimationFrame);
      const {frameCount,geometryUpdates} = host.stats;
      for (let i=0;i<5;i++) await new Promise(requestAnimationFrame);
      return !host.stats.stopped && host.stats.frameCount===frameCount &&
        host.stats.geometryUpdates===geometryUpdates && host.view.get(1).position.z===z;
    },z);
    assert.ok(stable,'Expected a stationary, paused doe at z='+z);
  }

  try {
    const url = new URL('../../../dist/web-graphics/wildlife/scene-test.html',import.meta.url);
    if (mode !== 'auto') url.searchParams.set('renderer',mode);
    await page.goto(url.href);
    await page.waitForFunction(()=>window.host?.stats.frameCount || document.querySelector('#error').textContent);
    assert.equal(await page.locator('#error').textContent(),'');
    const backend = await page.evaluate(()=>host.stats.backend);
    if (mode === 'auto') assert.ok(['webgpu','webgl2'].includes(backend));
    else assert.equal(backend,mode);
    const context = await canvas.evaluate((c,b)=>c.getContext(b)?.constructor.name,backend);
    assert.equal(context,backend==='webgpu' ? 'GPUCanvasContext' : 'WebGL2RenderingContext');
    const status = page.locator('#status');
    assert.equal((await status.textContent()).replace(/\s+/g,' '),'● '+backend.toUpperCase()+' / wasm32');
    console.log('actual',backend,context,await page.evaluate(()=>navigator.gpu ? 'navigator.gpu exposed' : 'navigator.gpu unavailable'),
      await status.getAttribute('title'));
    await still(0);

    await play.click();
    assert.equal(await play.textContent(),'Pause');
    await page.waitForFunction(()=>host.view.get(1).position.z < -0.6);
    await play.click();
    const z = await page.evaluate(()=>host.view.get(1).position.z);
    await still(z);
    const {x,y,width,height} = await canvas.boundingBox();
    await page.mouse.click(x+width*.5,y+height*.45);
    await page.waitForFunction(()=>host.view.get(1).position.z===0);
    assert.match(await page.locator('#selection').textContent(),/^Node 3[0-4]$/);
    await still(0);

    const before = await page.evaluate(()=>({eye:host.view.camera.position.toArray(),frame:host.stats.frameCount}));
    await page.mouse.move(x+width*.6,y+height*.6);
    await page.mouse.down();
    await page.mouse.move(x+width*.75,y+height*.6,{steps:8});
    await page.mouse.up();
    await page.waitForFunction(({eye,frame})=>host.stats.frameCount>frame &&
      host.view.camera.position.toArray().some((v,i)=>Math.abs(v-eye[i])>.01),before);
    await still(0);
    assert.equal(await page.locator('#error').textContent(),'');
    assert.deepEqual(errors,[]);
    console.log('PASS reduced motion, play, pause at z='+z+', deer replay, paused orbit');
  } catch (error) {
    console.error('Wildlife Firefox failure',errors,await page.evaluate(async ()=>{
      let webgpu = 'navigator.gpu unavailable';
      try {
        if (navigator.gpu) webgpu = await navigator.gpu.requestAdapter() ? 'adapter available' : 'no adapter';
      } catch (e) { webgpu = e.message; }
      return {webgpu,webgl2:!!document.createElement('canvas').getContext('webgl2'),
        error:document.querySelector('#error')?.textContent,stats:window.host?.stats};
    }).catch(e=>e.message));
    throw error;
  } finally { await page.close(); }
});
