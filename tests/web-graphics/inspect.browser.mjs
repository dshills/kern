import assert from 'node:assert/strict';
import {withBrowser} from '../../examples/web-graphics/test/launch.mjs';

await withBrowser(async browser => {
  for (const mode of ['auto','webgpu','webgl2']) {
    const page = await browser.newPage({viewport:{width:1200,height:780},offline:true});
    try {
      const url = new URL('../../dist/web-graphics/inspect/scene-test.html',import.meta.url);
      url.searchParams.set('renderer',mode);
      await page.goto(url.href);
      await page.waitForFunction(()=>globalThis.host?.stats.frameCount || globalThis.host?.stats.stopped);
      const status = await page.locator('#status').textContent();
      assert.match(status,mode==='auto' ? /WEBGPU|WEBGL2/ : new RegExp(mode.toUpperCase()));
      const canvas = page.locator('#stage canvas');
      assert.equal(await page.getByRole('slider',{name:'Pose',exact:true}).count(),1);
      async function change(fn) {
        const n = await page.evaluate(()=>host.stats.frameCount);
        await fn();
        await page.waitForFunction(n=>host.stats.frameCount>n || host.stats.stopped,n,{timeout:3000});
        assert.equal(await page.locator('#error').textContent(),'');
        return canvas.screenshot();
      }
      const click = name=>change(()=>page.getByRole('button',{name,exact:true}).click());
      const select = index=>change(()=>page.locator('select').selectOption({index}));
      const walk = await click('Walk');
      assert.ok(!walk.equals(await click('+1')));
      assert.ok(walk.equals(await click('−1')));
      const neck = await select(4);
      const skeleton = page.getByRole('checkbox',{name:'Skeleton'});
      const position = await skeleton.boundingBox();
      await skeleton.check();
      await page.waitForFunction(()=>document.querySelector('select').disabled);
      assert.deepEqual(await skeleton.boundingBox(),position);
      await skeleton.uncheck();
      await page.waitForFunction(()=>!document.querySelector('select').disabled);
      assert.ok(!walk.equals(neck));
      if (process.env.CAPTURES) await page.screenshot({path:process.env.CAPTURES+'/'+mode+'.png'});
      assert.ok(!neck.equals(await select(1)));
      assert.ok(walk.equals(await select(0)));
      assert.ok(!(await click('Listen')).equals(await click('Restart')));
      const toggle = name=>change(()=>page.getByRole('checkbox',{name}).click());
      const grid = await toggle('Grid');
      const targets = await toggle('Targets');
      assert.ok(!grid.equals(targets));
      const bones = await toggle('Skeleton');
      assert.ok(!targets.equals(bones));
      assert.ok(await page.locator('select').isDisabled());
      if (process.env.CAPTURES) await page.screenshot({path:process.env.CAPTURES+'/'+mode+'-bones.png'});
      assert.ok(targets.equals(await toggle('Skeleton')));
      assert.ok(bones.equals(await toggle('Skeleton')));
      assert.ok(!bones.equals(await click('Listen')));
      await toggle('Skeleton');
      await toggle('Targets');
      await toggle('Grid');
      assert.ok(await page.locator('select').isEnabled());
      console.log(mode,status);
    } finally { await page.close(); }
  }
});
