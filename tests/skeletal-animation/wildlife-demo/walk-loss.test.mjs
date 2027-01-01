// Losses while the doe of the offline Wildlife page walks. From the repository
// root, with what the README asks for:
//
//   node --test tests/skeletal-animation/wildlife-demo/walk-loss.test.mjs
//
// The test owns requestAnimationFrame, so a pose depends only on the number of
// frames and not on the host. A page that loses its device must show the same
// pixels as one that does not, at the loss and after walking on. GPU calls mark
// the moment of a loss, on a known side of the commit of a step:
//
//   between  No frame is in progress.
//   before   PAL1 prepares a frame that it has not committed: when WebGPU finishes
//            the commands, or when WebGL 2 has uploaded the palette. Kern has moved
//            on, but the page never accepted the step, so the walk starts over.
//   after    The step is committed but never confirmed: when WebGPU submits, or at
//            the first WebGL 2 draw. The walk goes on from that step.
//
// The CPU build commits before it touches the GPU, so it has no "before".
// Losses are simulated, as in demo.test.mjs. A driver reset may behave differently.
import assert from 'node:assert/strict';
import {buildScratch} from './scratch.mjs';
import {rmSync} from 'node:fs';
import {join} from 'node:path';
import {after, before, describe, test} from 'node:test';
import {pathToFileURL} from 'node:url';
import {openChrome} from '../../../examples/web-graphics/test/launch.mjs';
import {changed, pictures} from './pixels.mjs';

const words = {webgpu:'WebGPU',webgl2:'WebGL 2'};
const LOSS = 60, MORE = 20; // Steps of the walk up to the loss, and after it.

let browser, decode, dist, file;
before(async () => {
  dist = buildScratch('kern-wildlife-loss-');
  file = pathToFileURL(join(dist,'wildlife.html')).href;
  browser = await openChrome();
  decode = await pictures(browser);
});
after(async () => {
  try { await browser?.close(); }
  finally { if (dist) rmSync(dist,{recursive:true,force:true}); }
});

// Runs in the page before its own script.
function control() {
  const STEP_MS = 31.25; // Exact in binary, so equal steps add up to equal times.
  const PALETTE_BYTES = 29*48;
  const native = requestAnimationFrame.bind(globalThis), queue = new Map();
  let now = 0, id = 0, device, doomed, armed, seen;
  globalThis.requestAnimationFrame = callback => { queue.set(++id,callback); return id; };
  globalThis.cancelAnimationFrame = id => { queue.delete(id); };
  const wrap = (type, name, make) => { type.prototype[name] = make(type.prototype[name]); };
  const sleep = ms => new Promise(done => setTimeout(done,ms));

  // Seen resolves once the browser has told the page about the loss. The page
  // listened first, so it knows by then.
  function lose(gl) {
    armed = undefined;
    if (gl) {
      seen = new Promise(done => gl.canvas.addEventListener('webglcontextlost',done,{once:true}));
      gl.getExtension('WEBGL_lose_context').loseContext();
    } else {
      doomed = device;
      seen = doomed.lost;
      doomed.destroy();
    }
    return seen;
  }
  function reach(moment, gl) { if (armed === moment) lose(gl); }

  wrap(GPUAdapter,'requestDevice',call => async function(...args) {
    return device = await call.apply(this,args);
  });
  // Only the encoder of a whole frame has a pass with a color attachment.
  const colored = new WeakSet();
  wrap(GPUCommandEncoder,'beginRenderPass',call => function(options) {
    if ([...options.colorAttachments].length) colored.add(this);
    return call.call(this,options);
  });
  wrap(GPUCommandEncoder,'finish',call => function(...args) {
    const commands = call.apply(this,args);
    if (colored.has(this)) reach('before');
    return commands;
  });
  wrap(GPUQueue,'submit',call => function(commands) {
    call.call(this,commands);
    reach('after');
  });
  // The scopes of a lost device could resolve before the loss is known, and a
  // prepared frame would then be committed after all. Fix the order.
  wrap(GPUDevice,'popErrorScope',call => function() {
    const result = call.call(this);
    if (this !== doomed) return result;
    result.catch(() => {});
    return seen.then(() => result);
  });
  wrap(WebGL2RenderingContext,'texSubImage2D',call => function(...args) {
    call.apply(this,args);
    if (args.at(-1)?.byteLength === PALETTE_BYTES) reach('before',this);
  });
  wrap(WebGL2RenderingContext,'drawElementsInstanced',call => function(...args) {
    call.apply(this,args);
    reach('after',this);
  });

  const canvas = () => document.querySelector('#stage canvas');
  // A playing page asks for the next frame when it is done with one.
  async function ready() {
    while (!queue.size) {
      if (document.documentElement.dataset.state === 'stopped') throw Error(document.getElementById('error').textContent);
      await sleep(1);
    }
    await seen;
  }
  globalThis.walkTest = {
    ready,
    get pending() { return queue.size; },
    tick() {
      const due = [...queue.values()];
      queue.clear();
      for (const callback of due) callback(now);
    },
    arm(moment) { armed = moment; },
    get armed() { return armed; },
    lose:() => lose(canvas().getContext('webgl2')),
    actual:() => canvas().getContext('webgl2') ? 'webgl2' : canvas().getContext('webgpu') ? 'webgpu' : undefined,
    async frames(count, ms = STEP_MS) {
      for (; count; count--) {
        now += ms;
        this.tick();
        await ready();
      }
    },
    shown:() => new Promise(done => native(() => native(done))),
  };
}

// Opens a playing page that stands at the first pose, seen from an orbited view.
async function open(t, {profile,backend}) {
  const context = await browser.newContext({offline:true,viewport:{width:1000,height:760}});
  t.after(() => context.close());
  await context.addInitScript(control);
  const page = await context.newPage(), errors = [];
  page.setDefaultTimeout(20000);
  page.on('pageerror',e => errors.push(e.message));
  page.on('console',m => { if (m.type() === 'error') errors.push(m.text()); });
  await page.goto(file+'?renderer='+backend+(profile === 'PAL1' ? '&profile=PAL1' : ''));
  const d = {
    page, errors,
    data:() => page.evaluate(() => ({...document.documentElement.dataset})),
    walk:steps => page.evaluate(n => walkTest.frames(n),steps),
    redraw:() => page.evaluate(() => walkTest.frames(1,0)), // No time passes.
    async picture() {
      await page.evaluate(() => walkTest.shown());
      return decode(await page.locator('#stage').screenshot({style:'#recovery{visibility:hidden}'}));
    },
  };
  await page.evaluate(() => walkTest.ready());
  await d.redraw();
  await page.mouse.move(500,260);
  await page.mouse.down();
  await page.mouse.move(270,300,{steps:6});
  await page.mouse.up();
  await d.redraw();
  const data = await d.data();
  assert.deepEqual([data.state,data.profile,data.backend,data.frames],['playing',profile,backend,'2']);
  return d;
}

const count = (a, b) => changed(a,b,8).count;
const same = (a, b, what) => assert.ok(count(a,b) < 20,what+': '+count(a,b)+' pixels changed');

describe('offline Wildlife loses its device while walking',{concurrency:4,timeout:120000},() => {
  for (const profile of ['CPU','PAL1']) for (const backend of ['webgpu','webgl2']) {
    test(profile+' on '+words[backend],async t => {
      // The walk without a loss, by steps taken.
      const undisturbed = await open(t,{profile,backend}), poses = new Map();
      let at = 0;
      for (const step of [0,MORE,LOSS-1,LOSS,LOSS+MORE]) {
        await undisturbed.walk(step-at);
        at = step;
        poses.set(step,await undisturbed.picture());
      }
      assert.equal((await undisturbed.data()).recoveries,undefined);
      assert.deepEqual(undisturbed.errors,[]);
      // Even one step must show, or the comparisons below would prove nothing.
      const list = [...poses];
      for (const [i,[a,x]] of list.entries()) for (const [b,y] of list.slice(i+1)) {
        assert.ok(count(x,y) > 500,`steps ${a} and ${b} differ in only ${count(x,y)} pixels`);
      }

      for (const moment of profile === 'PAL1' ? ['between','before','after'] : ['between','after']) {
        await t.test(moment === 'between' ? 'between frames' : moment+' the commit',async t => {
          const d = await open(t,{profile,backend}), {page} = d;
          await d.walk(LOSS-1);
          assert.deepEqual([(await d.data()).state,(await d.data()).motion],['playing','walking']);
          same(poses.get(LOSS-1),await d.picture(),'before the loss');
          const lost = await page.locator('#stage canvas').elementHandle();
          if (moment === 'between') {
            await d.walk(1);
            await page.evaluate(() => walkTest.lose());
          } else {
            await page.evaluate(moment => walkTest.arm(moment),moment);
            await d.walk(1);
            assert.equal(await page.evaluate(() => walkTest.armed),undefined,'the frame never reached the moment of the loss');
          }
          // A loss that did not interrupt the frame is found by the next one.
          if (!(await d.data()).recoveries) await d.walk(1);

          const restarted = moment === 'before', from = restarted ? 0 : LOSS;
          const data = await d.data();
          assert.deepEqual([data.recoveries,data.recovered,data.state,data.profile,data.backend],
            ['1',restarted ? 'restarted' : 'resumed','playing',profile,backend]);
          assert.match(await page.locator('#recovery').textContent(),
            new RegExp('^'+words[backend]+' was lost\\. The walk '+(restarted ? 'had to start over' : 'went on from the last frame')));
          // A resumed walk shows the committed step before Kern runs again. A new
          // walk needs its first frame. Neither counts the time of the recovery.
          if (!restarted) same(poses.get(from),await d.picture(),'the recovered pose');
          await d.walk(1);
          same(poses.get(from),await d.picture(),'the first frame after the recovery');
          assert.equal(await lost.evaluate(c => c.isConnected),false,'the lost canvas is still on show');
          assert.equal(await page.locator('#stage canvas').count(),1);
          assert.equal(await page.evaluate(() => walkTest.actual()),backend);

          await d.walk(MORE);
          same(poses.get(from+MORE),await d.picture(),'the walk after the recovery');
          assert.deepEqual([(await d.data()).state,(await d.data()).motion,(await d.data()).recoveries],['playing','walking','1']);
          assert.deepEqual(d.errors,[]);
        });
      }
    });
  }
});

for (const profile of ['CPU','PAL1']) {
  test(profile+' releases a replacement device that arrives after pagehide',{timeout:20000},async t => {
    const {page,errors} = await open(t,{profile,backend:'webgpu'});
    const released = await page.evaluate(async () => {
      await walkTest.lose();
      const request = GPUAdapter.prototype.requestDevice;
      const replacement = new Promise(resolve => {
        GPUAdapter.prototype.requestDevice = async function(...args) {
          const device = await request.apply(this,args);
          dispatchEvent(new PageTransitionEvent('pagehide',{persisted:false}));
          resolve(device);
          return device;
        };
      });
      walkTest.tick();
      const device = await replacement;
      return Promise.race([device.lost.then(info => info.reason),
        new Promise(resolve => setTimeout(() => resolve('still live'),3000))]);
    });
    assert.equal(released,'destroyed');
    assert.deepEqual(errors,[]);
  });

  test(profile+' parks a paused replay until the stage has size again',async t => {
    const d = await open(t,{profile,backend:'webgl2'}), {page} = d;
    const start = await d.picture();
    await d.walk(MORE);
    assert.ok(count(start,await d.picture()) > 500);
    const pending = await page.evaluate(async () => {
      document.getElementById('play').click();
      document.getElementById('stage').style.display = 'none';
      document.getElementById('replay').click();
      await walkTest.shown(); // Deliver the resize observer before draining the queue.
      walkTest.tick();
      return walkTest.pending;
    });
    assert.equal(pending,0);
    await page.evaluate(async () => {
      document.getElementById('stage').style.display = '';
      await walkTest.shown();
      if (!walkTest.pending) throw Error('resize did not wake playback');
      walkTest.tick();
      await walkTest.shown();
    });
    same(start,await d.picture(),'replay after resize');
    assert.equal((await d.data()).state,'paused');
    assert.deepEqual(d.errors,[]);
  });
}
