// Render the reference intervention with a fixed test clock. No audio or
// timing claims. The released page contains none of the clock controls.
import {mkdirSync,renameSync} from 'node:fs';
import {fileURLToPath} from 'node:url';
import {join} from 'node:path';
import {withBrowser} from '../../../examples/web-graphics/test/launch.mjs';

const base = new URL('../../../dist/web-graphics/metropolis/',import.meta.url);
const dir = fileURLToPath(new URL('capture/',base));
mkdirSync(dir,{recursive:true});
await withBrowser(async browser=>{
  const viewport = {width:1440,height:900};
  const page = await browser.newPage({viewport,offline:true,recordVideo:{dir,size:viewport}});
  async function snap(name) {
    // Hold the still in the recording long enough to read the decision.
    await page.waitForTimeout(250);
    await page.screenshot({path:join(dir,name+'.jpg'),quality:92});
    await page.waitForTimeout(1000);
  }
  await page.goto(new URL('index-test.html?paused=1&stability=1',base).href);
  await page.waitForFunction(()=>document.documentElement.dataset.ready);
  const runTo = tick=>page.evaluate(async tick=>{
    const host = metro.host;
    const frame = ()=>new Promise(resolve=>requestAnimationFrame(resolve));
    while (host.stats.pendingCommands) await frame();
    document.querySelector('#pause').click();
    while (host.stats.summary.tick<tick) {
      await frame();
      if (host.stats.stopped) throw Error('Renderer stopped');
    }
    document.querySelector('#pause').click();
    if (host.stats.summary.tick!==tick) throw Error('Missed boundary '+tick);
  },tick);
  await snap('dusk');
  // Follow the same seed from the road through the park to the river.
  // The HUD is hidden only for these street-level views.
  const hud = await page.addStyleTag({content:'main>*:not(#city){display:none!important}'});
  await page.evaluate(()=>metro.host.focus([415,4,-225],[423,1.5,-214]));
  await snap('traffic');
  await page.evaluate(()=>metro.host.focus([11,4,-65],[0,1,-57]));
  await snap('crossing');
  await runTo(12);
  await page.evaluate(()=>metro.host.focus([101,3,39],[84,2,10]));
  await snap('park');
  await page.evaluate(()=>metro.host.focus([25,33,79],[-20,15,-55]));
  await snap('waterfront');
  await runTo(88);
  await hud.evaluate(node=>node.remove());
  await page.click('#home');
  await page.click('[data-speed="4"]');
  await runTo(300);
  await page.click('[data-road="166"]');
  await runTo(600);
  await page.click('#action');
  await page.waitForFunction(()=>metro.host.stats.summary.closed===166);
  await snap('closure');
  await runTo(900);
  await page.click('#overlay');
  await page.click('#home');
  await runTo(1200);
  await snap('queues');
  await page.click('#overlay');
  await runTo(1800);
  await page.click('#action');
  await page.waitForFunction(()=>metro.host.stats.summary.closed===0);
  await snap('noon');
  await page.click('[data-road="166"]');
  await runTo(2400);
  await snap('reopened');
  const video = page.video();
  await page.close();
  renameSync(await video.path(),join(dir,'intervention.webm'));
  console.log(dir);
});
