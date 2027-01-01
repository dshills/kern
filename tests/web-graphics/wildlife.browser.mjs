import assert from 'node:assert/strict';
import {withBrowser} from '../../examples/web-graphics/test/launch.mjs';

await withBrowser(async browser => {
  for (const mode of ['auto','webgpu','webgl2']) {
    const page = await browser.newPage({viewport:{width:1200,height:780},offline:true});
    const errors = [];
    page.on('pageerror',e=>errors.push(e.message));
    try {
      const url = new URL('../../dist/web-graphics/wildlife/scene-test.html',import.meta.url);
      if (mode !== 'auto') url.searchParams.set('renderer',mode);
      await page.goto(url.href);
      await page.waitForFunction(()=>globalThis.host?.stats.frameCount > 0, null, {timeout:10000});
      const header = await page.locator('#status').textContent();
      assert.match(header,mode==='auto' ? /WEBGPU|WEBGL2/ : new RegExp(mode.toUpperCase()));
      const canvas = page.locator('#stage canvas');
      await page.waitForFunction(()=>host.view.get(1).position.z < -0.6);
      await page.evaluate(()=>host.pause(true));
      const z = await page.evaluate(()=>host.view.get(1).position.z);
      if (process.env.CAPTURES) await canvas.screenshot({path:process.env.CAPTURES+'/'+mode+'.png'});
      assert.equal(await page.evaluate(()=>host.view.get(1).position.z),z);
      const {x,y,width,height} = await canvas.boundingBox();
      await page.mouse.click(x+width*0.5,y+height*0.45);
      await page.waitForFunction(()=>host.view.get(1).position.z === 0,null,{timeout:3000});
      assert.deepEqual(errors,[]);
      console.log(mode,header,z);
    } finally { await page.close(); }
  }
});
