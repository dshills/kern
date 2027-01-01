// Operate the real controls offline. The private bundle adds a checked
// summary and camera probe, never a raw view of the Wasm state.
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {fileURLToPath} from 'node:url';
import {withBrowser} from '../../../examples/web-graphics/test/launch.mjs';

const traces = JSON.parse(readFileSync(new URL('traffic.json',import.meta.url)));
const dir = new URL('../../../dist/web-graphics/metropolis/',import.meta.url);
const desktop = {width:1440,height:900}, phone = {width:390,height:844};
async function test(browser, mode, suffix, touch, release) {
  const page = await browser.newPage({viewport:touch ? phone : desktop,hasTouch:touch,
    reducedMotion:'reduce',offline:true});
  const url = new URL('index'+suffix+(release?'':'-test')+'.html',dir);
  const errors = [];
  page.on('pageerror',e=>errors.push(e.message));
  page.on('request',r=>{if(/^https?:/.test(r.url())) errors.push(r.url());});
  const click = (selector, options)=>touch ? page.tap(selector, options) : page.click(selector, options);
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
    const river = async ()=>{
      // frameCount tracks submission. Wait for the GPU and the browser
      // compositor before comparing pixels after a camera jump or a step.
      await page.evaluate(async ()=>{
        const renderer = metro.host.renderer();
        if (renderer.backend.device) await renderer.backend.device.queue.onSubmittedWorkDone();
        else renderer.getContext().finish();
        await new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve)));
      });
      return page.screenshot({clip:{x:550,y:525,width:400,height:150}});
    };
    let reflected;
    if (mode==='auto' && !release && !suffix) {
      const path = fileURLToPath(new URL(browser.browserType().name()+'-closure.png',dir));
      await page.screenshot({path});
      const focus = (eye=[10,18,70],target=[5,-6,-21])=>page.evaluate(async ([eye,target])=>{
        const host = metro.host, before = host.stats.frameCount;
        host.focus(eye,target);
        while (host.stats.frameCount===before && !host.stats.stopped) {
          await new Promise(resolve=>requestAnimationFrame(resolve));
        }
      },[eye,target]);
      const detail = ()=>page.evaluate(()=>{
        const {view,stats} = metro.host;
        const camera = view.get(1201).shadow.camera;
        return {grass:view.get(2654).visible,width:camera.right-camera.left,tick:stats.summary.tick};
      });
      const overview = await detail();
      assert.equal(overview.grass,false);
      await focus([101,3,39],[84,2,10]);
      const park = await detail();
      assert.ok(park.grass && park.width<overview.width && park.tick===overview.tick);
      await focus();
      // The river should stay still during a paused repaint and move on the next tick.
      reflected = await river();
      await focus();
      assert.ok(reflected.equals(await river()),'reflection changed while paused');
    }
    assert.ok(Number(await page.textContent('#reroutes'))>0,'Paused closure must refresh the counters');
    await click('#step');
    if (reflected) {
      await wait('tick',1);
      assert.ok(!reflected.equals(await river()),'river did not move with simulation');
    }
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
      // With software rendering, dispatching input during continuous
      // redraws can take longer than Playwright's default action timeout.
      await click('#pause',{timeout:90000});
      assert.equal(await page.getAttribute('#pause','aria-label'),'Resume');
      const tick = await page.evaluate(()=>metro.host.stats.summary.tick);
      await page.evaluate(()=>new Promise(done=>requestAnimationFrame(()=>requestAnimationFrame(done))));
      assert.equal(await page.evaluate(()=>metro.host.stats.summary.tick),tick,'simulation advanced while paused');
      await click('#step');
      await wait('tick',tick+1);
      if (mode==='auto') {
        // Dispatch the lifecycle event with a controlled visibility getter.
        // Keep RAF running so a host that forgets to suspend fails the test.
        const state = await page.evaluate(async ()=>{
          const {host} = metro;
          const frame = ()=>new Promise(resolve=>requestAnimationFrame(resolve));
          host.pause(false);
          Object.defineProperty(document,'hidden',{value:true,configurable:true});
          document.dispatchEvent(new Event('visibilitychange'));
          for (let i=0;i<8;i++) await frame();
          const suspended = host.stats.summary.tick;
          delete document.hidden;
          document.dispatchEvent(new Event('visibilitychange'));
          await frame();
          host.pause(true);
          return [suspended,host.stats.summary.tick];
        });
        assert.deepEqual(state,[tick+1,tick+1]);
      }
    }
    assert.deepEqual(errors,[]);
    console.log(browser.browserType().name(),browser.version(),url.pathname.split('/').pop(),mode,backend,touch?'touch':'keyboard','passed');
  } finally { await page.close(); }
}

async function checkpoints(browser) {
  const page = await browser.newPage({viewport:desktop,offline:true});
  try {
    await page.goto(new URL('index-test.html?paused=1&stability=1',dir).href);
    await page.waitForFunction(()=>document.documentElement.dataset.ready);
    for (const name of ['control','intervention']) {
      const samples = await page.evaluate(async intervene=>{
        const frame = ()=>new Promise(resolve=>requestAnimationFrame(resolve));
        metro.reset();
        const {host} = metro;
        while (!host.stats.summary && !host.stats.stopped) await frame();
        if (!host.command(5,4)) throw Error('Speed rejected');
        while (host.stats.pendingCommands) await frame();
        const rows = [host.stats.summary];
        for (const tick of [600,900,1800,3600]) {
          host.pause(false);
          while (host.stats.summary.tick<tick) {
            await frame();
            if (host.stats.stopped) throw Error('Clock stopped');
          }
          host.pause(true);
          rows.push(host.stats.summary);
          if (intervene && (tick===600 || tick===1800)) {
            document.querySelector('#action').click();
            while (host.stats.pendingCommands) await frame();
            if (host.stats.summary.closed!==(tick===600?166:0)) throw Error('Unexpected closure');
          }
        }
        return rows;
      },name==='intervention');
      assert.deepEqual(samples.map(s=>s.tick),[0,600,900,1800,3600]);
      for (const sample of samples) {
        const row = traces[name].find(r=>r.tick===sample.tick && !r.command);
        assert.equal(String(BigInt(sample.digest_hi)<<32n | BigInt(sample.digest_lo)),row.digest);
        for (const key of ['cars','queued','trips','reroutes','closed']) assert.equal(sample[key],row[key]);
      }
      console.log('Rendered',name,'matches native at all five checkpoints');
    }
  } finally { await page.close(); }
}

await withBrowser(async (browser,args)=>{
  const quick = args.includes('--quick');
  if (!quick) await checkpoints(browser);
  for (const suffix of quick ? [''] : ['','64']) {
    for (const mode of quick ? ['auto'] : ['auto','webgpu','webgl2']) {
      await test(browser,mode,suffix,false,false);
      if (!quick) await test(browser,mode,suffix,true,true);
    }
  }
});
