// Run after build.mjs. Test the actual offline file, including its controls.
// Pass openness to test the page that build.mjs --openness makes.
import assert from 'node:assert/strict';
import {withBrowser} from '../test/launch.mjs';
const name = process.argv[2] ?? 'porcelain', prefix = name === 'porcelain' ? '' : name+'-';
const file = new URL(`../../../dist/web-graphics/porcelain/${name}.html`,import.meta.url);
await withBrowser(async browser => {
  for (const mode of ['auto','webgpu','webgl2']) {
    const page = await browser.newPage({offline:true,reducedMotion:'reduce',viewport:{width:1280,height:860}});
    const errors = [];
    page.on('pageerror', e => errors.push(e.message));
    page.setDefaultTimeout(10000);
    await page.goto(file.href+'?renderer='+mode);
    const canvas = page.locator('canvas');
    const picture = async () => {
      await page.evaluate(() => new Promise(done => requestAnimationFrame(() => requestAnimationFrame(() => done(true)))));
      return canvas.screenshot();
    };
    const first = await picture();
    const backend = await page.locator('#backend').innerText();
    console.log(mode,backend);
    if (mode !== 'auto') assert.equal(backend.replaceAll(' ','').toLowerCase(),mode);
    await page.screenshot({path:new URL(prefix+mode+'.png',file).pathname});
    await page.locator('#glaze').click();
    assert.ok(!(await picture()).equals(first));
    // The right-hand celadon vessel is Oculus at this viewport.
    const box = await canvas.boundingBox();
    await canvas.click({position:{x:box.width*.78,y:box.height*.44}});

    const second = await picture();
    assert.equal(await page.locator('[aria-pressed=true]').innerText(),'Oculus');
    await page.locator('#shadow').uncheck();
    assert.ok(!(await picture()).equals(second));
    await page.setViewportSize({width:390,height:844});
    await picture();
    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
    await page.getByRole('button',{name:'Sway'}).click();
    assert.equal(await page.locator('[aria-pressed=true]').innerText(),'Sway');
    await page.locator('#play').click();
    await page.screenshot({path:new URL(prefix+mode+'-phone.png',file).pathname});
    assert.equal(await page.locator('#play').innerText(),'Pause');
    assert.deepEqual(errors,[]);
    await page.close();
  }
});
