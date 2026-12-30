// Operate the real controls offline. The private bundle adds a checked
// summary and camera probe, never a raw view of the Wasm state.
import assert from 'node:assert/strict';
import {withBrowser} from '../../../examples/web-graphics/test/launch.mjs';

const dir = new URL('../../../dist/web-graphics/metropolis/',import.meta.url);
const desktop = {width:1440,height:900}, phone = {width:390,height:844};
async function test(browser, mode, suffix, touch, release) {
  const page = await browser.newPage({viewport:touch ? phone : desktop,hasTouch:touch,
    reducedMotion:'reduce',offline:true});
  const url = new URL('index'+suffix+(release?'':'-test')+'.html',dir);
  const errors = [];
  page.on('pageerror',e=>errors.push(e.message));
  page.on('request',r=>{if(/^https?:/.test(r.url())) errors.push(r.url());});
  const click = selector=>touch ? page.tap(selector) : page.click(selector);
  const ready = async()=>{
    await page.waitForFunction(()=>document.documentElement.dataset.ready || !document.querySelector('#failure').hidden);
    assert.equal(await page.locator('#failure p').textContent(),'');
    return page.getAttribute('html','data-ready');
  };
  const wait = (key,value)=>page.waitForFunction(([key,value])=>metro.host.stats.summary[key]===value,[key,value]);
  try {
    await page.goto(url.href+'?renderer='+mode);
    const backend = await ready();
    assert.ok(mode==='auto' ? ['webgpu','webgl2'].includes(backend) : backend===mode);
    assert.equal(await page.getAttribute('#pause','aria-label'),'Resume');
    assert.equal(await page.inputValue('#road'),'166');
    assert.equal(await page.evaluate(()=>!!window.metro),!release);
    assert.ok(await page.evaluate(()=>{
      const rect = s=>document.querySelector(s).getBoundingClientRect();
      const bounds = [...document.querySelectorAll('nav button,.panel button,select,summary')].map(e=>e.getBoundingClientRect());
      return bounds.every(b=>b.width>=44 && b.height>=44 && b.left>=0 && b.right<=innerWidth) &&
        (innerWidth>780 || (rect('.measures').bottom<=rect('#overlay').top &&
         rect('.stats').bottom<=rect('.panel').top && rect('#road').right<=rect('.measures').left));
    }),'Controls overlap or undersized');
    if (touch) await click('#action');
    else await page.press('#action','Enter');
    await page.waitForFunction(()=>document.querySelector('#state').textContent==='Closed');
    await click('#step');
    await click('[data-road="75"]');
    await page.waitForFunction(()=>document.querySelector('#road').value==='75');
    assert.equal(await page.textContent('#action'),'Reopen current road');
    await click('#action');
    await page.waitForFunction(()=>document.querySelector('#action').textContent==='Close road');
    if (!release) {
      await wait('tick',1);
      await wait('closed',0);
      await click('#home');
      await page.selectOption('#road','347');
      await wait('selected',347);
      await page.setViewportSize(desktop);
      await page.waitForFunction(()=>document.querySelector('canvas').width===1440);
      // Project the bridge centers through the displayed camera. Pick all
      // three without relying on the host's own raycast to find a point.
      for (const [z,road] of [[-420,75],[-60,166],[420,287]]) {
        const [x,y] = await page.evaluate(z=>{
          const c = metro.host.view.camera;
          const p = c.position.clone().set(0,0,z).project(c);
          return [(1+p.x)*720,(1-p.y)*450];
        },z);
        await page.mouse.click(x,y);
        await wait('selected',road);
      }
      await click('[data-road="166"]');
      await wait('selected',166);
      await page.mouse.move(650,440);
      await page.mouse.down();
      await page.mouse.move(780,460,{steps:6});
      await page.mouse.up();
      await click('#overlay');
      await wait('overlay',1);
      await click('#action');
      await wait('closed',166);
      await page.evaluate(()=>metro.host.recover());
      await wait('tick',1);
      await wait('closed',166);
      for (const speed of [2,4,1]) {
        await click('[data-speed="'+speed+'"]');
        await wait('speed',speed);
      }
      await page.evaluate(()=>metro.host.command(2,348));
      await wait('result',1);
      await page.evaluate(()=>{
        for(let i=0;i<16;i++) metro.host.command(7);
        document.querySelector('#reset').click();
      });
      await ready();
      await wait('tick',0);
      await wait('closed',0);
      await wait('seq',1);
      await click('#pause');
      await page.waitForFunction(()=>metro.host.stats.summary.tick>=2);
      await click('#pause');
      const tick = await page.evaluate(()=>metro.host.stats.summary.tick);
      await click('#step');
      await wait('tick',tick+1);
    }
    assert.deepEqual(errors,[]);
    console.log(browser.browserType().name(),browser.version(),url.pathname.split('/').pop(),mode,backend,touch?'touch':'keyboard','passed');
  } finally { await page.close(); }
}

await withBrowser(async (browser,args)=>{
  const quick = args.includes('--quick');
  for (const suffix of quick ? [''] : ['','64']) {
    for (const mode of quick ? ['auto'] : ['auto','webgpu','webgl2']) {
      await test(browser,mode,suffix,false,false);
      if (!quick) await test(browser,mode,suffix,true,true);
    }
  }
});
