// Desktop Chrome device emulation, not a physical phone.
// node --test tests/skeletal-animation/wildlife-touch/touch.test.mjs
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {mkdtempSync,readFileSync,rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {resolve} from 'node:path';
import {after, before, test} from 'node:test';
import {pathToFileURL} from 'node:url';
import {openChrome} from '../../../examples/web-graphics/test/launch.mjs';
import {openScene} from '../../../examples/web-graphics/scene-session.mjs';
import {instrument} from '../wildlife-demo/instrument.mjs';
import {changed, find, pictures} from '../wildlife-demo/pixels.mjs';

const root = resolve(import.meta.dirname,'../../..');
// The desktop suite builds its own pair concurrently.
const dist = mkdtempSync(resolve(tmpdir(),'kern-wildlife-touch-'));
let browser, decode, bodyIndices;
before(async () => {
  // --out isolates the page and modules, but build-scenes defaults to dist/kern-scenes.
  const kern = process.env.KERN || resolve(dist,'kern-scenes');
  if (!process.env.KERN) execFileSync('go',['build','-o',kern,'./cmd/kern'],{cwd:root,stdio:'inherit'});
  execFileSync(process.execPath,[resolve(root,'examples/web-graphics/direct/wildlife-demo/build.mjs'),'--out',dist],
    {stdio:'inherit',env:{...process.env,KERN:kern}});
  const {cpu} = JSON.parse(readFileSync(resolve(dist,'wildlife/wildlife-pair.json'),'utf8'));
  const scene = openScene(readFileSync(resolve(dist,'wildlife',cpu.path)));
  scene.step({width:780,height:946}).commit();
  const objects = scene.registry.objects;
  bodyIndices = objects.get(objects.get(30).geometry).indices.length;
  assert.equal([...objects.values()].filter(o => o.geometry !== undefined &&
    objects.get(o.geometry).indices.length === bodyIndices).length,1);
  scene.dispose();
  browser = await openChrome();
  decode = await pictures(browser);
});
after(async () => {
  try { await browser?.close(); }
  finally { rmSync(dist,{recursive:true,force:true}); }
});

// Chrome performs hit testing, pointer capture and gesture arbitration. Each
// move carries the same contact IDs as the start, in viewport CSS pixels.
async function gesture(cdp, from, to) {
  const send = (type,touchPoints) => cdp.send('Input.dispatchTouchEvent',{type,touchPoints});
  for (let i = 0; i <= 6; i++) {
    await send(i ? 'touchMove' : 'touchStart',from.map(([x,y],id) =>
      ({id,x:x+(to[id][0]-x)*i/6,y:y+(to[id][1]-y)*i/6})));
  }
  await send('touchEnd',[]);
}

for (const profile of ['CPU','PAL1']) for (const renderer of ['auto','webgpu','webgl2']) {
  const dpr = renderer === 'webgpu' ? 2 : 3;
  test(profile+' '+renderer+' touch at '+dpr+'x',async t => {
    const context = await browser.newContext({offline:true,isMobile:true,hasTouch:true,
      viewport:{width:390,height:844},deviceScaleFactor:dpr,reducedMotion:'reduce'});
    t.after(() => context.close());
    await context.addInitScript(instrument,{});
    const page = await context.newPage(), cdp = await context.newCDPSession(page);
    page.setDefaultTimeout(10000);
    const url = pathToFileURL(resolve(dist,'wildlife.html'));
    url.searchParams.set('renderer',renderer);
    if (profile === 'PAL1') url.searchParams.set('profile',profile);
    const errors = [];
    page.on('request',r => { if (r.url() !== url.href) errors.push(r.url()); });
    page.on('pageerror',e => errors.push(e.message));
    page.on('console',m => { if (m.type() === 'error') errors.push(m.text()); });
    await page.goto(url.href);
    const canvas = page.locator('#stage canvas');
    await canvas.waitFor();
    const backend = renderer === 'auto' ? 'webgpu' : renderer;
    const actual = await page.evaluate(() => wildlifeTest.actual());
    assert.equal(actual.backend,backend);
    assert.equal(actual.software,false);
    const data = () => page.evaluate(() => ({...document.documentElement.dataset}));
    const start = await data();
    assert.deepEqual([start.profile,start.backend,start.state],[profile,backend,'paused']);
    assert.deepEqual(await canvas.evaluate(c => {
      window.contacts = [];
      document.addEventListener('touchstart',e => {
        if (e.isTrusted) contacts.push([e.target.localName === 'canvas' ? 'canvas' : e.target.id,e.touches.length]);
      },{passive:true});
      return [innerWidth,document.documentElement.scrollWidth,devicePixelRatio,
        c.width/c.clientWidth,c.height/c.clientHeight];
    }),[390,390,dpr,2,2]);

    const picture = async () => decode(await canvas.screenshot({scale:'css'}));
    const past = n => page.waitForFunction(n => +document.documentElement.dataset.frames > n,n);
    // Locate the visible body independently of picking by omitting its draw.
    async function body() {
      const full = await picture();
      async function redraw(hidden) {
        const n = +(await data()).frames;
        await page.evaluate(hidden => {
          wildlifeTest.hidden = hidden;
          dispatchEvent(new Event('resize'));
        },hidden);
        await past(n);
      }
      await redraw(bodyIndices);
      const mask = changed(full,await picture(),8);
      await redraw(null);
      assert.ok(mask.count > 500,'body missing');
      assert.ok(changed(full,await picture(),8).count < 20,'body did not return');
      return mask;
    }
    async function tapAndDraw(id) {
      const n = +(await data()).frames;
      await page.locator(id).tap();
      await past(n);
    }
    const play = page.locator('#play');
    async function walk() {
      await play.tap();
      await page.waitForFunction(() => document.documentElement.dataset.motion === 'walking');
      await past(+(await data()).frames+12);
      await play.tap();
      assert.equal((await data()).state,'paused');
    }
    const initial = await picture();
    await walk();
    const walked = await picture();
    assert.ok(changed(initial,walked,8).count > 2000);
    await gesture(cdp,[[230,230]],[[170,218]]);
    assert.ok(changed(walked,await picture(),8).count > 2000,'orbit');
    const turned = await body();
    await gesture(cdp,[[145,230],[245,230]],[[120,230],[270,230]]);
    const zoomed = await body();
    assert.ok(zoomed.count > 1.4*turned.count,'spreading fingers should enlarge the doe');
    assert.deepEqual(await page.evaluate(() => [scrollX,scrollY,visualViewport.scale]),[0,0,1]);
    assert.equal((await data()).pick,undefined,'gesture picked');
    const target = find({...zoomed,inside:[zoomed],outside:[turned],radius:6});
    assert.ok(target,'no safe tap unique to zoomed view');
    const beforeTap = await picture();
    const n = +(await data()).frames;
    await page.touchscreen.tap(...target);
    await past(n);
    assert.equal((await data()).pick,'30');
    assert.ok(changed(beforeTap,await picture(),8).count > 2000,'tap replays the walk');
    await tapAndDraw('#reset');
    assert.ok(changed(initial,await picture(),8).count < 20,'reset after tap');
    await walk();
    assert.ok(changed(initial,await picture(),8).count > 2000);
    await tapAndDraw('#replay');
    assert.ok(changed(initial,await picture(),8).count < 20,'Replay button');
    assert.equal((await data()).state,'paused');
    assert.deepEqual(await page.evaluate(() => contacts),[
      ['play',1],['play',1],['canvas',1],['canvas',1],['canvas',2],['canvas',1],
      ['reset',1],['play',1],['play',1],['replay',1],
    ]);
    assert.deepEqual(errors,[]);
    t.diagnostic('Body area in CSS pixels '+turned.count+' → '+zoomed.count+', tap '+target);
  });
}
