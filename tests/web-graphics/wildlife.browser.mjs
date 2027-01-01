import assert from 'node:assert/strict';
import {pictures} from '../skeletal-animation/wildlife-demo/pixels.mjs';
import {withBrowser} from '../../examples/web-graphics/test/launch.mjs';

async function verifyBackend(page,expected) {
  const info = await page.evaluate(() => {
    const {backend,stopped} = host.stats;
    const ctx = document.querySelector('#stage canvas').getContext(backend);
    const gpu = backend === 'webgpu';
    const adapter = gpu ? host.renderer().backend.device.adapterInfo : null;
    return {backend,stopped,context:ctx?.constructor.name,
      gpu:gpu ? [adapter.vendor,adapter.architecture,adapter.isFallbackAdapter] :
        ctx.getParameter(ctx.getExtension('WEBGL_debug_renderer_info').UNMASKED_RENDERER_WEBGL)};
  });
  assert.equal(info.stopped,false);
  assert.equal(info.backend,expected);
  assert.equal(info.context,expected==='webgpu' ? 'GPUCanvasContext' : 'WebGL2RenderingContext');
  assert.match(await page.locator('#status').textContent(),new RegExp(expected.toUpperCase()));
  console.log(info.backend,info.gpu);
}

async function recover(page,paused=false,fallback=false) {
  if (fallback) await page.evaluate(() => {
    navigator.gpu.requestAdapter = async () => { window.retried = true; return null; };
  });
  const before = await page.evaluate(() => {
    const renderer = host.renderer();
    const {backend,frameCount} = host.stats;
    window.previousCanvas = renderer.domElement;
    window.previousActor = host.view.get(1);
    const z = previousActor.position.z;
    if (backend === 'webgpu') renderer.backend.device.destroy();
    else {
      const loss = renderer.getContext().getExtension('WEBGL_lose_context');
      if (!loss) throw Error('WEBGL_lose_context unavailable');
      loss.loseContext();
    }
    return {backend,frameCount,z,updates:host.stats.geometryUpdates};
  });
  await page.waitForFunction(n => host.stats.stopped ||
    (!previousCanvas.isConnected && host.renderer()?.domElement === document.querySelector('#stage canvas') &&
      host.stats.frameCount > n), before.frameCount, {timeout:10000});
  assert.equal(await page.locator('#error').textContent(),'');
  assert.equal(await page.locator('#stage canvas').count(),1);
  await verifyBackend(page,fallback ? 'webgl2' : before.backend);
  if (fallback) assert.ok(await page.evaluate(()=>window.retried));
  if (paused) {
    assert.deepEqual(await page.evaluate(()=>[host.stats.frameCount,host.stats.geometryUpdates]),
      [before.frameCount+1,before.updates]);
  }
  assert.ok(await page.evaluate(()=>host.view.get(1) === previousActor),'Recovery replaced the actor');
  assert.ok(await page.evaluate(z=>host.view.get(1).position.z <= z,before.z),'Recovery rewound the walk');
  return page.evaluate(()=>host.view.get(1).position.z);
}

// Give an accidentally running simulation several opportunities to advance.
async function still(page,z) {
  const stable = await page.evaluate(async () => {
    await new Promise(requestAnimationFrame);
    const {frameCount,geometryUpdates} = host.stats;
    for (let i=0;i<5;i++) await new Promise(requestAnimationFrame);
    return host.stats.frameCount === frameCount && host.stats.geometryUpdates === geometryUpdates;
  });
  assert.ok(stable,'Paused scene kept updating');
  assert.equal(await page.locator('#play').textContent(),'Play');
  assert.equal(await page.evaluate(()=>host.view.get(1).position.z),z);
}

// Decode only on failure. Keep the original pair, since repainting can
// erase a difference on the first frame after device recovery.
async function compareRecovery(browser,before,after,z) {
  if (before.equals(after)) return;
  const decode = await pictures(browser);
  const a = await decode(before), b = await decode(after);
  assert.deepEqual([b.width,b.height],[a.width,a.height],'Recovered canvas resized');
  let pixels = 0, max = 0, worst;
  for (let i=0;i<a.data.length;i+=4) {
    let delta = 0;
    for (let j=i;j<i+4;j++) delta = Math.max(delta,Math.abs(a.data[j]-b.data[j]));
    if (delta) pixels++;
    if (delta > max) {
      max = delta;
      worst = [i/4 % a.width,Math.floor(i/4/a.width)];
    }
  }
  assert.fail(`Paused pose changed on recovery at z=${z}: ${pixels} differing pixels, max ${max}/255` +
    (worst ? ` at (${worst})` : ' (PNG bytes differ with identical decoded pixels)'));
}

async function check(browser,mode,reducedMotion,fallback) {
  const page = await browser.newPage({viewport:{width:1200,height:780},offline:true,reducedMotion});
  console.log('Checking',mode,reducedMotion);
  const errors = [];
  page.on('console',m=>{ if (m.type()==='error') errors.push(m.text()); });
  if (fallback==='startup') await page.addInitScript(()=>Object.defineProperty(navigator,'gpu',{value:undefined}));
  page.on('pageerror',e=>errors.push(e.message));
  try {
    const url = new URL('../../dist/web-graphics/wildlife/scene-test.html',import.meta.url);
    if (mode !== 'auto' || fallback) url.searchParams.set('renderer',mode);
    await page.goto(url.href);
    await page.waitForFunction(()=>globalThis.host?.stats.frameCount || globalThis.host?.stats.stopped,
      null,{timeout:10000});
    assert.equal(await page.locator('#error').textContent(),'');
    const header = await page.locator('#status').textContent();
    await verifyBackend(page,mode==='webgl2' || fallback==='startup' ? 'webgl2' : 'webgpu');
    if (fallback==='startup') assert.ok(await page.locator('#status').getAttribute('title'));
    const canvas = page.locator('#stage canvas');
    const play = page.locator('#play');
    let rest;
    if (reducedMotion === 'reduce') {
      await still(page,0);
      // ResizeObserver may request a second paint while the canvas settles.
      assert.ok(await page.evaluate(()=>host.stats.frameCount > 0));
      rest = await canvas.screenshot();
      await play.click();
    }
    assert.equal(await play.textContent(),'Pause');
    await page.waitForFunction(()=>host.view.get(1).position.z < -0.6);
    const moving = await recover(page);
    await page.waitForFunction(z=>host.view.get(1).position.z < z,moving,{timeout:5000});
    await play.click();
    const z = await page.evaluate(()=>host.view.get(1).position.z);
    await still(page,z);
    assert.equal(await page.evaluate(()=>host.stats.lastBytes),16);
    const pose = await canvas.screenshot();
    if (rest) assert.ok(!rest.equals(pose),'Walk stayed at rest');
    assert.equal(await recover(page,true,fallback==='recovery'),z);
    await still(page,z);
    if (fallback!=='recovery') await compareRecovery(browser,pose,await canvas.screenshot(),z);
    if (process.env.CAPTURES && !rest) await canvas.screenshot({path:process.env.CAPTURES+'/'+mode+'.png'});
    await play.click();
    await page.waitForFunction(z=>host.view.get(1).position.z < z,z,{timeout:5000});
    await play.click();
    const resumed = await page.evaluate(()=>host.view.get(1).position.z);
    const {x,y,width,height} = await canvas.boundingBox();
    await page.mouse.click(x+width*.03,y+height*.03);
    await still(page,resumed);
    assert.equal(await page.evaluate(()=>host.stats.lastBytes),16);
    await page.mouse.click(x+width*0.5,y+height*0.45);
    await page.waitForFunction(()=>host.view.get(1).position.z === 0,null,{timeout:3000});
    await still(page,0);
    assert.match(await page.locator('#selection').textContent(),/^Node 3[0-4]$/);
    await play.click();
    await page.waitForFunction(()=>host.view.get(1).position.z < 0,null,{timeout:5000});
    assert.equal(await page.locator('#error').textContent(),'');
    assert.equal(await page.evaluate(()=>{ host.dispose(); return host.stats.liveObjects; }),0);
    assert.equal(await canvas.count(),0);
    assert.deepEqual(errors,[]);
    console.log(mode,header,reducedMotion,'recovered',z);
  } finally { await page.close(); }
}

await withBrowser(async browser => {
  console.log(process.platform,process.arch,browser.version(),'1200x780');
  for (const mode of ['auto','webgpu','webgl2']) {
    for (const motion of ['no-preference','reduce']) await check(browser,mode,motion);
  }
  for (const fallback of ['startup','recovery']) await check(browser,'auto','reduce',fallback);
});
