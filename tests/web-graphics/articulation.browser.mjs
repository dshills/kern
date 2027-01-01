import assert from 'node:assert/strict';
import {withBrowser} from '../../examples/web-graphics/test/launch.mjs';

await withBrowser(async browser => {
  for (const mode of ['auto','webgpu','webgl2']) {
    const page = await browser.newPage({viewport:{width:1200,height:780},offline:true,reducedMotion:'reduce'});
    const errors = [];
    page.on('pageerror',e=>errors.push(e.message));
    try {
      const url = new URL('../../dist/web-graphics/articulation/scene-test.html',import.meta.url);
      if (mode !== 'auto') url.searchParams.set('renderer',mode);
      await page.goto(url.href);
      await page.waitForFunction(()=>globalThis.host?.stats.frameCount > 0, null, {timeout:10000});
      const header = await page.locator('#status').textContent();
      assert.match(header,mode==='auto' ? /WEBGPU|WEBGL2/ : new RegExp(mode.toUpperCase()));
      const canvas = page.locator('#stage canvas');
      const {x,y,width,height} = await canvas.boundingBox();
      const capture = async angle => {
        if (process.env.CAPTURES) await canvas.screenshot({path:process.env.CAPTURES+'/'+mode+'-'+angle+'.png'});
      };
      await capture(0);
      for (const angle of [45,90,135,0]) {
        // The upper arm remains fixed throughout the bend.
        await page.mouse.click(x+width*0.32,y+height*0.61);
        await page.waitForFunction(deg=>{
          const p = host.view.get(5).geometry.attributes.position;
          const i = p.count-1;
          const t = deg*Math.PI/180;
          return Math.abs(p.getX(i)-Math.cos(t))<1e-5 && Math.abs(p.getY(i)-Math.sin(t))<1e-5;
        },angle,{timeout:3000});
        await capture(angle);
      }
      assert.deepEqual(errors,[]);
      console.log(mode,header);
    } finally { await page.close(); }
  }
});
