// The offline Wildlife page in real Chrome, used through its controls. The
// README has the command and what this does and does not show.
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {readFileSync} from 'node:fs';
import {join, resolve} from 'node:path';
import {after, before, describe, test} from 'node:test';
import {pathToFileURL} from 'node:url';
import {openChrome} from '../../../examples/web-graphics/test/launch.mjs';
import {openScene} from '../../../examples/web-graphics/scene-session.mjs';
import {instrument} from './instrument.mjs';
import {changed, find, pictures} from './pixels.mjs';

const root = resolve(import.meta.dirname,'../../..'), dist = join(root,'dist/web-graphics/direct');
const file = pathToFileURL(join(dist,'wildlife.html')).href;
const PARTS = [30,31,32,33,34]; // The node IDs of the doe.
const PALETTE_BYTES = 29*48;
const builds = ['CPU','PAL1'].flatMap(profile => ['webgpu','webgl2'].map(backend => ({profile,backend})));
const words = {webgpu:'WebGPU',webgl2:'WebGL 2'};

let browser, decode, indexCounts;
before(async () => {
  execFileSync(process.execPath,[join(root,'examples/web-graphics/direct/wildlife-demo/build.mjs')],{stdio:'inherit'});
  // The number of indices tells the draws of the five parts apart.
  const {cpu} = JSON.parse(readFileSync(join(dist,'wildlife/wildlife-pair.json'),'utf8'));
  const session = openScene(readFileSync(join(dist,'wildlife',cpu.path)));
  session.step({width:1000,height:520}).commit();
  const objects = [...session.registry.objects.values()];
  const count = node => session.registry.objects.get(node.geometry).indices.length;
  const meshes = objects.filter(o => o.geometry !== undefined);
  indexCounts = new Map(PARTS.map(id => [id,count(session.registry.objects.get(id))]));
  for (const [id,n] of indexCounts) {
    assert.equal(meshes.filter(m => count(m) === n).length,1,'another mesh has as many indices as part '+id);
  }
  session.dispose();
  browser = await openChrome();
  decode = await pictures(browser);
});
after(() => browser?.close());

const query = ({profile,backend}) => '?renderer='+backend+(profile === 'PAL1' ? '&profile=PAL1' : '');

// Opens the page without a network. Every request but the file itself, and every
// error the test did not announce, fails the test.
async function demo(t, search, {reducedMotion = 'no-preference', block = {}, fails = false} = {}) {
  const context = await browser.newContext({offline:true,viewport:{width:1000,height:760},reducedMotion});
  t.after(() => context.close());
  await context.addInitScript(instrument,block);
  const page = await context.newPage(), requests = [], errors = [];
  page.setDefaultTimeout(20000);
  page.on('request',r => { if (r.url() !== file+search) requests.push(r.url()); });
  page.on('pageerror',e => errors.push(e.message));
  page.on('console',m => { if (m.type() === 'error') errors.push(m.text()); });
  await page.goto(file+search);

  const d = {
    page, errors,
    data:() => page.evaluate(() => ({...document.documentElement.dataset})),
    text:id => page.locator('#'+id).textContent(),
    until:(key,value) => page.waitForFunction(([key,value]) => document.documentElement.dataset[key] === value,[key,value]),
    frames:async () => +(await d.data()).frames,
    past:n => page.waitForFunction(n => +document.documentElement.dataset.frames > n,n),
    // A paused page comes to rest once it has drawn the last change.
    async rest() {
      let seen;
      const end = performance.now()+10000;
      for (let quiet = 0; quiet < 3;) {
        assert.ok(performance.now() < end,'a paused page keeps drawing');
        const now = await d.frames();
        quiet = now === seen ? quiet+1 : 0;
        seen = now;
        await page.waitForTimeout(60);
      }
      return seen;
    },
    async picture() {
      await d.rest();
      return decode(await page.locator('#stage').screenshot({style:'#recovery{visibility:hidden}'}));
    },
    // Draws the paused picture again without one part of the doe.
    async without(id) {
      await d.hide(indexCounts.get(id));
      const skipped = await page.evaluate(() => wildlifeTest.skipped);
      assert.ok(skipped > 0,'part '+id+' was not drawn');
      return d.picture();
    },
    async hide(count) {
      const n = await d.rest();
      await page.evaluate(count => {
        Object.assign(wildlifeTest,{hidden:count,skipped:0});
        dispatchEvent(new Event('resize'));
      },count);
      await d.past(n);
    },
    // The part that shows at each pixel: whatever changes without it.
    async parts() {
      const full = await d.picture(), masks = new Map();
      for (const id of PARTS) masks.set(id,changed(full,await d.without(id)));
      await d.hide(undefined);
      assert.ok(changed(full,await d.picture(),8).count < 20,'the picture did not come back');
      return masks;
    },
    async tap([x,y]) {
      await page.evaluate(() => { delete document.documentElement.dataset.pick; });
      await page.mouse.click(x,y);
      await page.waitForFunction(() => document.documentElement.dataset.pick !== undefined);
      return +(await d.data()).pick;
    },
    async drag(dx, dy) {
      await page.mouse.move(500,260);
      await page.mouse.down();
      await page.mouse.move(500+dx,260+dy,{steps:6});
      await page.mouse.up();
    },
    press:id => page.locator('#'+id).click(),
    // Pauses in the middle of a stride.
    async walkThenPause() {
      await d.until('motion','walking');
      await page.waitForTimeout(900);
      await d.press('play');
      await d.until('state','paused');
      await d.rest();
    },
    lose:backend => page.evaluate(backend => wildlifeTest.lose(backend),backend),
    // What the browser says, and not what the page says about itself.
    actual:() => page.evaluate(() => wildlifeTest.actual()),
  };
  if (!fails) {
    await page.waitForFunction(() => document.documentElement.dataset.frames);
    t.after(() => {
      assert.deepEqual(requests,[]);
      assert.deepEqual(errors,[]);
    });
  }
  return d;
}

const same = (a, b, what) => assert.ok(changed(a,b,8).count < 20,what+': '+changed(a,b,8).count+' pixels changed');
const differs = (a, b, what) => assert.ok(changed(a,b,8).count > 2000,what+': only '+changed(a,b,8).count+' pixels changed');

// Each test has a browser context of its own, and most of the time is waiting.
describe('offline Wildlife',{concurrency:6},() => {
  for (const profile of ['CPU','PAL1']) {
    for (const mode of [undefined,'auto','webgpu','webgl2']) {
      test(`${profile} with ${mode ? 'renderer='+mode : 'no renderer query'} runs offline`,async t => {
        const search = new URLSearchParams({...profile === 'PAL1' && {profile},...mode && {renderer:mode}});
        const d = await demo(t,search.size ? '?'+search : '',{reducedMotion:'reduce'});
        const backend = mode === 'webgl2' ? 'webgl2' : 'webgpu', data = await d.data();
        assert.deepEqual([data.profile,data.backend,data.reason],[profile,backend,profile === 'PAL1' ? 'requested' : 'default']);
        const actual = await d.actual();
        assert.equal(actual.backend,backend);
        assert.ok(!actual.software,'Hardware rendering required');
        // A forced WebGL 2 page must not even ask for WebGPU.
        assert.equal(actual.adapters > 0,backend === 'webgpu');
        assert.ok((await d.text('status')).startsWith(words[backend]+','));
        assert.equal(await d.text('fallback'),'');
        const current = await d.page.locator('nav a[aria-current]').evaluateAll(a => a.map(x => x.dataset.value));
        assert.deepEqual(current,[profile === 'PAL1' ? 'PAL1' : '',mode ?? 'auto']);
      });
    }
  }

  test('CPU and PAL1 show the same doe',async t => {
    for (const backend of ['webgpu','webgl2']) {
      const [cpu,pal1] = await Promise.all(['CPU','PAL1'].map(async profile =>
        (await demo(t,query({profile,backend}),{reducedMotion:'reduce'})).picture()));
      same(cpu,pal1,backend);
    }
  });

  for (const build of builds) {
    const name = build.profile+' on '+words[build.backend];

    test(name+' plays, pauses and orbits while paused',async t => {
      const d = await demo(t,query(build));
      assert.equal((await d.data()).state,'playing');
      await d.until('motion','walking');
      // The bytes sent for each frame show which build is running.
      const from = await d.frames();
      await d.page.evaluate(() => { wildlifeTest.largest = 0; });
      await d.past(from+10);
      const largest = await d.page.evaluate(() => wildlifeTest.largest);
      if (build.profile === 'PAL1') assert.equal(largest,PALETTE_BYTES);
      else assert.ok(largest > 50*PALETTE_BYTES,'largest upload '+largest);

      await d.walkThenPause();
      assert.equal(await d.text('play'),'Play');
      const held = await d.picture(), frames = await d.frames();
      await d.page.waitForTimeout(700);
      assert.equal(await d.frames(),frames,'a paused page keeps drawing');
      same(held,await d.picture(),'paused');

      await d.drag(160,30);
      const orbited = await d.picture();
      differs(held,orbited,'orbit');
      await d.page.mouse.wheel(0,-400);
      differs(orbited,await d.picture(),'zoom');
      assert.equal((await d.data()).state,'paused');
      assert.equal((await d.data()).pick,undefined,'a drag picked');
      await d.press('reset');
      same(held,await d.picture(),'reset view');

      const before = await d.frames();
      await d.press('play');
      await d.until('state','playing');
      assert.equal(await d.text('play'),'Pause');
      await d.past(before+20);
      await d.press('play');
      await d.until('state','paused');
      differs(held,await d.picture(),'resumed');

      await d.press('replay');
      const start = await d.picture();
      differs(held,start,'replay');
      await d.press('replay');
      same(start,await d.picture(),'second replay');
    });

    test(name+' follows reduced motion',async t => {
      const d = await demo(t,query(build),{reducedMotion:'reduce'});
      assert.equal((await d.data()).state,'paused');
      assert.equal(await d.text('play'),'Play');
      const start = await d.picture(), frames = await d.frames();
      await d.page.waitForTimeout(500);
      assert.equal(await d.frames(),frames,'the page moved by itself');
      assert.equal((await d.data()).motion,undefined);
      // Play is a choice of the reader and wins over the setting.
      await d.press('play');
      await d.until('motion','walking');
      await d.page.emulateMedia({reducedMotion:'no-preference'});
      await d.past(await d.frames()+15);
      assert.equal((await d.data()).state,'playing');
      await d.page.emulateMedia({reducedMotion:'reduce'});
      await d.until('state','paused');
      const held = await d.picture();
      differs(start,held,'walk');
      // Turning it off does not start motion again.
      await d.page.emulateMedia({reducedMotion:'no-preference'});
      await d.page.waitForTimeout(300);
      assert.equal((await d.data()).state,'paused');
      same(held,await d.picture(),'setting off');
    });

    test(name+' picks what the orbited picture shows',async t => {
      const d = await demo(t,query(build));
      await d.walkThenPause();
      const home = await d.parts(), walked = await d.picture();
      await d.drag(-230,40);
      await d.page.mouse.wheel(0,200);
      const turned = await d.parts();
      // Somewhere that only the turned view shows the doe, and the reverse. Picks
      // through the camera before the orbit would get both wrong.
      const gone = find({width:home.get(30).width,height:home.get(30).height,inside:[home.get(30)],outside:[...turned.values()]});
      const shown = find({width:home.get(30).width,height:home.get(30).height,inside:[turned.get(30)],outside:[...home.values()]});
      assert.ok(gone && shown,'the orbit did not move the doe enough');
      // A miss changes nothing, so the walked pose stays for the second tap.
      const before = await d.picture();
      assert.ok(!PARTS.includes(await d.tap(gone)),'picked the doe where she was before the orbit');
      same(before,await d.picture(),'a tap beside the doe');
      assert.equal(await d.tap(shown),30);
      const start = await d.picture();
      differs(before,start,'a tap on the doe replays the walk');

      // Each tap on her returns to this pose, so one set of masks serves them all.
      const masks = await d.parts();
      let hits = 0;
      for (const [id,mask] of masks) {
        const others = [...masks.values()].filter(m => m !== mask);
        const at = find({...mask,inside:[mask],outside:others,radius:id === 30 ? 4 : 1});
        if (!at) continue; // Hidden or only an edge from here.
        hits++;
        assert.equal(await d.tap(at),id,'part '+id+' at '+at);
      }
      assert.ok(hits >= 3,'only '+hits+' parts could be picked');
      // A grid over the picture, away from edges.
      let doe = 0, scenery = 0;
      const {width,height} = masks.get(30), all = [...masks.values()];
      for (let y = 24; y < height-8; y += 60) for (let x = 24; x < width-8; x += 60) {
        const id = PARTS.find(id => find({width,height,inside:[masks.get(id)],outside:[],radius:3,at:[x,y]}));
        if (!id && !find({width,height,inside:[],outside:all,radius:3,at:[x,y]})) continue;
        const picked = await d.tap([x,y]);
        if (id) { doe++; assert.equal(picked,id,'at '+[x,y]); }
        else { scenery++; assert.ok(!PARTS.includes(picked),'picked part '+picked+' beside the doe at '+[x,y]); }
      }
      assert.ok(doe >= 5 && scenery >= 40,`${doe} taps on the doe and ${scenery} beside her`);
      same(start,await d.picture(),'replays while paused');
      differs(walked,start,'orbit and replay');
    });

    test(name+' recovers from a loss while paused',async t => {
      const d = await demo(t,query(build));
      await d.walkThenPause();
      await d.drag(-230,40);
      const mask = (await d.parts()).get(30), held = await d.picture(), frames = await d.rest();
      const canvas = await d.page.locator('#stage canvas').elementHandle();
      await d.lose(build.backend);
      // Nothing touches the page here. It has to notice by itself.
      await d.until('recoveries','1');
      await d.past(frames);
      const data = await d.data();
      assert.deepEqual([data.state,data.recovered,data.profile,data.backend],['paused','resumed',build.profile,build.backend]);
      assert.equal((await d.actual()).backend,build.backend);
      assert.match(await d.text('recovery'),new RegExp('^'+words[build.backend]+' was lost\\.'));
      assert.equal(await canvas.evaluate(c => c.isConnected),false,'the lost canvas is still on show');
      assert.equal(await d.page.locator('#stage canvas').count(),1);
      same(held,await d.picture(),'the pose and the orbit after recovery');
      const rested = await d.rest();
      await d.page.waitForTimeout(700);
      assert.equal(await d.frames(),rested,'the recovered page keeps drawing');
      assert.equal((await d.data()).recoveries,'1');
      // The new canvas takes input, and the walk can go on.
      assert.equal(await d.tap(find({...mask,inside:[mask],outside:[]})),30);
      await d.drag(120,0);
      differs(held,await d.picture(),'input after recovery');
      await d.press('play');
      await d.past(await d.frames()+10);
      assert.equal((await d.data()).state,'playing');
    });
  }

  for (const profile of ['CPU','PAL1']) {
    const search = profile === 'PAL1' ? '?profile=PAL1' : '';

    test(profile+' in auto moves to WebGL 2 after two losses and stops after three',async t => {
      const d = await demo(t,search,{reducedMotion:'reduce'});
      // The two APIs smooth edges differently, so each has its own reference.
      const gl = await demo(t,query({profile,backend:'webgl2'}),{reducedMotion:'reduce'});
      const expected = {webgpu:await d.picture(),webgl2:await gl.picture()};
      for (const [i,[lost,next]] of [['webgpu','webgpu'],['webgpu','webgl2']].entries()) {
        await d.lose(lost);
        await d.until('recoveries',String(i+1));
        const data = await d.data();
        assert.deepEqual([data.state,data.recovered,data.profile,data.backend],['paused','resumed',profile,next]);
        assert.equal((await d.actual()).backend,next);
        same(expected[next],await d.picture(),'recovery '+(i+1));
      }
      await d.lose('webgl2');
      await d.until('state','stopped');
      assert.ok(await d.page.locator('#error').isVisible());
      assert.match(await d.text('error'),/WebGL 2 context was lost/);
      assert.equal(await d.page.locator('#stage canvas').count(),0);
      assert.equal(await d.page.locator('button:enabled').count(),0);
      assert.equal(d.errors.splice(0).length,1); // The page reports why it stopped.
    });

    test(profile+' in auto falls back to WebGL 2 without WebGPU',async t => {
      const d = await demo(t,search,{block:{webgpu:true}}), data = await d.data();
      assert.deepEqual([data.profile,data.backend,data.reason],[profile,'webgl2',profile === 'PAL1' ? 'requested' : 'default']);
      assert.equal((await d.actual()).backend,'webgl2');
      assert.equal(await d.text('fallback'),'WebGPU could not start, so this is WebGL 2. WebGPU is unavailable.');
      await d.until('motion','walking');
      await d.lose('webgl2');
      await d.until('recoveries','1');
      assert.equal((await d.data()).recovered,'resumed');
      assert.equal(await d.text('fallback'),'WebGPU could not start, so this is WebGL 2. WebGPU is unavailable.');
    });

    test(profile+' with a forced renderer does not switch to the other',async t => {
      for (const backend of ['webgpu','webgl2']) {
        const d = await demo(t,query({profile,backend}),{block:{[backend]:true},fails:true});
        await d.until('state','stopped');
        assert.ok(await d.page.locator('#error').isVisible());
        assert.match(await d.text('error'),new RegExp(words[backend]));
        assert.equal(await d.page.locator('#stage canvas').count(),0);
        assert.equal((await d.data()).frames,undefined);
      }
    });
  }

  test('PAL1 falls back to the CPU build when the GPU cannot run it',async t => {
    for (const mode of ['auto','webgpu','webgl2']) {
      const d = await demo(t,'?profile=PAL1&renderer='+mode,{block:{palette:true}}), data = await d.data();
      const backend = mode === 'webgl2' ? 'webgl2' : 'webgpu';
      assert.deepEqual([data.profile,data.backend,data.reason],['CPU',backend,'fallback'],mode);
      assert.equal((await d.actual()).backend,backend);
      assert.match(await d.text('reason'),/^You asked for PAL1, but it could not start\. .*limits for PAL1/);
      await d.until('motion','walking');
    }
  });

  test('unknown queries stop with a reason',async t => {
    for (const [search,reason] of [['?renderer=canvas',/Unknown renderer canvas/],['?profile=PAL2',/Unknown Wildlife profile PAL2/]]) {
      const d = await demo(t,search,{fails:true});
      await d.until('state','stopped');
      assert.match(await d.text('error'),reason);
      assert.equal((await d.data()).frames,undefined);
    }
  });
});
