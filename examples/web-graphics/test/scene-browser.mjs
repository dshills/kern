import {trackUploads} from './uploads.mjs';
import assert from 'node:assert/strict';
import {chromium,firefox} from 'playwright';

const dir = new URL('../../../dist/web-graphics/',import.meta.url);
const browser = process.env.FIREFOX ? await firefox.launch({executablePath:process.env.FIREFOX})
  : await chromium.launch({channel:process.env.CHROME_CHANNEL || 'chrome'});
console.log(browser.version());
const modes = process.argv.slice(2);
try {
  for (const mode of modes.length ? modes : ['webgpu','webgl2']) {
    for (const name of ['sculpture','box']) {
      const page = await browser.newPage({viewport:{width:1200,height:780},reducedMotion:'reduce',hasTouch:!process.env.FIREFOX || !!process.env.TOUCH});
      const errors = [];
      page.on('pageerror',e=>{ console.error(e); errors.push(e.message); });
      page.on('console',msg=>{ if (msg.type()==='error') console.error(msg.text()); });
      const file = name+(process.env.WASM64?'64':'');
      const url = new URL(file+'-test.html?renderer='+mode,process.env.SCENE_URL || dir);
      await page.addInitScript(trackUploads,false);
      await page.goto(url.href);
      const healthy = async () => {
        assert.equal(await page.locator('#error').textContent(),'');
        assert.deepEqual(errors,[]);
      };
      await page.waitForFunction(()=>window.host?.stats.frameCount || document.querySelector('#error').textContent);
      await healthy();
      const stats = () => page.evaluate(()=>host.stats);
      const start = await stats();
      assert.equal(start.backend,mode);
      console.log(file,mode,start);
      const click = async (id,touch=false) => {
        const point = await page.evaluate(id=>{
          const b = host.renderer().domElement.getBoundingClientRect();
          for (let y=0;y<1;y+=.02) for (let x=.24;x<.76;x+=.02) {
            const px=Math.floor(b.x+x*b.width), py=Math.floor(b.y+y*b.height);
            const hit=host.view.pick((px-b.x)*2/b.width-1,1-(py-b.y)*2/b.height);
            if (hit.id===id && [[-1,0],[1,0],[0,-1],[0,1]].every(([dx,dy])=>
              host.view.pick((px+dx-b.x)*2/b.width-1,1-(py+dy-b.y)*2/b.height).id===id)) return [px,py];
          }
        },id);
        assert.ok(point,'Missing pick for '+id);
        const before = await stats();
        if (process.env.TOUCH || touch && !process.env.FIREFOX) await page.touchscreen.tap(...point);
        else await page.mouse.click(...point);
        await page.waitForFunction(n=>host.stats.frameCount>n||host.stats.stopped,before.frameCount,{timeout:5000})
          .catch(async e=>{ console.error({id, point, selection:await page.locator('#selection').textContent(),stats:await stats()}); throw e; });
        await healthy();
        assert.match(await page.locator('#selection').textContent(),new RegExp('Node '+id+'\\b'));
      };
      await page.screenshot({path:new URL(file+'-'+mode+'.png',dir).pathname});
      const uploads = () => page.evaluate(()=>window.uploads);
      const initial = await uploads();
      await click(name==='box'?3:4);
      assert.equal((await stats()).materialUpdates,start.materialUpdates+1);
      assert.equal(await uploads(),initial,'Material edit transferred geometry');
      if (name==='sculpture') {
        await page.evaluate(()=>host.pause(false));
        await page.waitForFunction(n=>host.stats.frameCount>=n+12,start.frameCount);
        await page.evaluate(()=>host.pause(true));
        assert.equal((await stats()).instanceUpdates,start.instanceUpdates);
        assert.equal(await uploads(),initial,'Parent animation transferred geometry');
        await click(9);
        assert.equal(await uploads(),initial+1,'Pin edit should upload exactly one batch');
        assert.equal((await stats()).instanceUpdates,start.instanceUpdates+1);
        await click(1);
        assert.ok(await page.evaluate(()=>!host.view.get(9) && host.view.get(21).count===1024));
        await page.evaluate(()=>{
          window.original = host.renderer().domElement;
          window.batch = host.view.get(21);
          if (host.stats.backend==='webgpu') host.renderer().backend.device.destroy();
          else host.renderer().getContext().getExtension('WEBGL_lose_context').loseContext();
        });
        await page.waitForFunction(()=>host.stats.stopped || (host.renderer() && original!==host.renderer().domElement),null,{timeout:8000});
        await healthy();
        assert.equal((await stats()).backend,mode);
        assert.ok(await page.evaluate(()=>batch===host.view.get(21) && document.querySelectorAll('canvas').length===1));
        await page.setViewportSize({width:390,height:844});
        await page.waitForFunction(()=>host.renderer().domElement.width===390);
        await page.screenshot({path:new URL(file+'-'+mode+'-mobile.png',dir).pathname});
        assert.equal((await page.locator('canvas').boundingBox()).x,0);
        await click(4,true);
      }
      assert.equal((await stats()).geometryUpdates,start.geometryUpdates);
      assert.equal((await stats()).liveObjects,start.liveObjects);
      await page.evaluate(()=>{host.dispose();host.dispose();});
      assert.equal((await stats()).liveObjects,0);
      assert.equal(await page.locator('canvas').count(),0);
      await healthy();
      await page.close();
    }
  }
} finally { await browser.close(); }
