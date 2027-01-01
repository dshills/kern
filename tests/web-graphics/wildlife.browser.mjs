import assert from 'node:assert/strict';
import {withBrowser} from '../../examples/web-graphics/test/launch.mjs';

async function recover(page) {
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
    return {backend,frameCount,z};
  });
  await page.waitForFunction(n => host.stats.stopped ||
    (!previousCanvas.isConnected && host.renderer()?.domElement === document.querySelector('#stage canvas') &&
      host.stats.frameCount > n), before.frameCount, {timeout:10000});
  assert.equal(await page.locator('#error').textContent(),'');
  assert.equal(await page.locator('#stage canvas').count(),1);
  assert.equal(await page.evaluate(()=>host.stats.backend),before.backend);
  assert.ok(await page.evaluate(()=>host.view.get(1) === previousActor),'Recovery replaced the actor');
  assert.ok(await page.evaluate(z=>host.view.get(1).position.z <= z,before.z),'Recovery rewound the walk');
  return before.z;
}

// Give an accidentally running simulation several opportunities to advance.
async function still(page,z) {
  await page.evaluate(async () => {
    for (let i=0;i<5;i++) await new Promise(requestAnimationFrame);
  });
  assert.equal(await page.locator('#play').textContent(),'Play');
  assert.equal(await page.evaluate(()=>host.view.get(1).position.z),z);
}

async function check(browser,mode,reducedMotion) {
  const page = await browser.newPage({viewport:{width:1200,height:780},offline:true,reducedMotion});
  console.log('Checking',mode,reducedMotion);
  const errors = [];
  page.on('pageerror',e=>errors.push(e.message));
  try {
    const url = new URL('../../dist/web-graphics/wildlife/scene-test.html',import.meta.url);
    if (mode !== 'auto') url.searchParams.set('renderer',mode);
    await page.goto(url.href);
    await page.waitForFunction(()=>globalThis.host?.stats.frameCount || globalThis.host?.stats.stopped,
      null,{timeout:10000});
    assert.equal(await page.locator('#error').textContent(),'');
    const header = await page.locator('#status').textContent();
    assert.match(header,mode==='auto' ? /WEBGPU|WEBGL2/ : new RegExp(mode.toUpperCase()));
    const canvas = page.locator('#stage canvas');
    const play = page.locator('#play');
    if (reducedMotion === 'reduce') {
      await still(page,0);
      await play.click();
    }
    assert.equal(await play.textContent(),'Pause');
    await page.waitForFunction(()=>host.view.get(1).position.z < -0.6);
    if (reducedMotion === 'no-preference') {
      await recover(page);
      const moving = await page.evaluate(()=>host.view.get(1).position.z);
      await page.waitForFunction(z=>host.view.get(1).position.z < z,moving,{timeout:5000});
    }
    await play.click();
    const z = await page.evaluate(()=>host.view.get(1).position.z);
    await still(page,z);
    if (reducedMotion === 'reduce') {
      // The replacement must repaint the current deformed meshes without a tick.
      const pose = await canvas.screenshot();
      assert.equal(await recover(page),z);
      await still(page,z);
      assert.ok(pose.equals(await canvas.screenshot()),'Paused pose changed on recovery');
    } else if (process.env.CAPTURES) {
      await canvas.screenshot({path:process.env.CAPTURES+'/'+mode+'.png'});
    }
    const {x,y,width,height} = await canvas.boundingBox();
    await page.mouse.click(x+width*0.5,y+height*0.45);
    await page.waitForFunction(()=>host.view.get(1).position.z === 0,null,{timeout:3000});
    await still(page,0);
    await play.click();
    await page.waitForFunction(()=>host.view.get(1).position.z < 0,null,{timeout:5000});
    assert.equal(await page.locator('#error').textContent(),'');
    assert.deepEqual(errors,[]);
    console.log(mode,header,reducedMotion,'recovered',z);
  } finally { await page.close(); }
}

await withBrowser(async browser => {
  for (const mode of ['auto','webgpu','webgl2']) {
    for (const motion of ['no-preference','reduce']) await check(browser,mode,motion);
  }
});
