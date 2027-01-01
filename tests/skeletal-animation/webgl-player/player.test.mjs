// The real PAL1 player, Wasm session and WebGL 2 renderer through real context
// losses. Run with node --test, hardware Chrome and examples/web-graphics
// dependencies.
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {createRequire} from 'node:module';
import test from 'node:test';
import {paletteProbe} from '../../web-graphics/palette-probe.mjs';

const root = new URL('../../../examples/web-graphics/',import.meta.url);
const {chromium} = createRequire(new URL('package.json',root))('playwright');

async function exercise(probe) {
  // Record the tick of every scene_step call the session makes.
  const ticks = [], Instance = WebAssembly.Instance;
  WebAssembly.Instance = function(module,imports) {
    const {exports} = new Instance(module,imports);
    if (!exports.scene_step) return {exports};
    return {exports:{...exports,scene_step(state,input,output,capacity) {
      ticks.push(new DataView(exports.memory.buffer).getUint32(input+4,true));
      return exports.scene_step(state,input,output,capacity);
    }}};
  };
  const {palettePlayer} = await import('/direct/palette-player.mjs');
  const {createRenderer} = await import('/direct/renderer.mjs');
  const canvas = document.querySelector('canvas'), {width,height} = canvas;
  const frames = [];
  async function create() {
    const {renderer} = await createRenderer('webgl2',()=>canvas,{profile:'PAL1'});
    const {prepare} = renderer;
    renderer.prepare = frame => { frames.push(frame); return prepare(frame); };
    return renderer;
  }
  const first = await create(), gl = canvas.getContext('webgl2');
  const debug = gl.getExtension('WEBGL_debug_renderer_info');
  const device = gl.getParameter(debug?.UNMASKED_RENDERER_WEBGL ?? gl.RENDERER);
  const loss = gl.getExtension('WEBGL_lose_context');
  const event = name => new Promise(resolve => canvas.addEventListener(name,resolve,{once:true}));
  const player = palettePlayer(new Uint8Array(probe),first);

  // Points covered only by setup's pose and only by single's, for both actors.
  // The unlit triangles are black on a lighter background.
  const points = [[1.5,.3],[.2,.8],[3.5,.3],[3.2,.8]];
  function ndc([x,y]) {
    const m = frames[0].viewProjection, w = m[3]*x+m[7]*y+m[15];
    return [(m[0]*x+m[4]*y+m[12])/w,(m[1]*x+m[5]*y+m[13])/w];
  }
  const picks = () => points.map(p => player.pick(...ndc(p)).id);
  function pixels() {
    return points.map(p => {
      // An off-screen read leaves the fill, which matches no expected color.
      const [x,y] = ndc(p), rgba = new Uint8Array(4).fill(1);
      gl.readPixels((x+1)*width/2,(y+1)*height/2,1,1,gl.RGBA,gl.UNSIGNED_BYTE,rgba);
      return [...rgba.subarray(0,3)].join();
    });
  }
  // Read pixels before yielding to the compositor, which may clear them.
  const shown = () => ({pixels:pixels(),picks:picks(),phase:player.phase,ticks:[...ticks]});
  async function message(action) {
    try { await action(); } catch (error) { return error.message; }
    return 'no error';
  }
  const input = {width,height}, log = {device};
  // Pick first, so that picking itself has to notice an idle loss.
  const suspended = async () => ({pick:await message(()=>player.pick(0,0)),
    step:await message(()=>player.step(input)),phase:player.phase,ticks:[...ticks]});
  async function recover(stale) {
    // Restoring is only allowed once the loss event has been dispatched.
    if (gl.isContextLost()) setTimeout(()=>loss.restoreContext(),0);
    const fresh = await create();
    const reuse = await message(()=>player.recover(stale));
    const blank = pixels(), before = await suspended();
    await player.recover(fresh);
    return {fresh,log:{...shown(),reuse,blank,before,
      committed:frames.at(-1).draws.every((d,i)=>d.palette === frames[1].draws[i].palette)}};
  }

  try {
    await player.step(input);
    log.setup = shown();
    const pick = player.pick(...ndc(points[0]));

    // Lose the context inside the first draw, after the CPU commit.
    const draw = gl.drawElementsInstanced;
    gl.drawElementsInstanced = function(...args) {
      delete gl.drawElementsInstanced;
      draw.apply(gl,args);
      log.during = player.phase;
      loss.loseContext();
    };
    let lost = event('webglcontextlost');
    log.submission = await message(()=>player.step({...input,pick}));
    log.submitting = await suspended();
    await lost;
    const second = await recover(first);
    log.resubmitted = second.log;

    // Idle, caught by the next pick before the loss event arrives.
    await new Promise(requestAnimationFrame);
    let dispatched = false;
    lost = event('webglcontextlost').then(()=>{ dispatched = true; });
    loss.loseContext();
    log.idle = {...await suspended(),dispatched};
    await lost;
    const third = await recover(second.fresh);
    log.idleRecovered = third.log;

    // Idle, lost and restored before anyone asks. The context works again,
    // but the resources are gone, so the player must still be suspended.
    lost = event('webglcontextlost');
    loss.loseContext();
    await lost;
    await new Promise(resolve => setTimeout(resolve,0));
    const back = event('webglcontextrestored');
    loss.restoreContext();
    await back;
    log.healthy = !gl.isContextLost();
    log.missed = await suspended();
    log.missedRecovered = (await recover(third.fresh)).log;

    // The probe traps unless the next step gets the recovered actor's pick.
    await player.step({...input,pick:player.pick(...ndc(points[1]))});
    log.resumed = shown();
    log.error = gl.getError();
    log.prepared = frames.length;
  } finally { player.dispose(); }
  return log;
}

test('Chrome WebGL 2 player recovers the committed PAL1 pose after context loss',{timeout:60000},async t => {
  const browser = await chromium.launch({channel:'chrome'});
  t.after(()=>browser.close());
  const page = await browser.newPage();
  await page.route('https://fixture.test/**',route => {
    const path = new URL(route.request().url()).pathname.slice(1);
    if (!path) return route.fulfill({contentType:'text/html',body:'<canvas width="640" height="480"></canvas>'});
    const file = path === 'wasm64/host.mjs' ? '../'+path : path;
    return route.fulfill({contentType:'text/javascript',body:readFileSync(new URL(file,root))});
  });
  await page.goto('https://fixture.test/');
  const log = await page.evaluate(exercise,[...paletteProbe]);
  t.diagnostic(log.device);
  assert.doesNotMatch(log.device,/swiftshader|llvmpipe|software|basic render/i,'hardware WebGL 2 required');

  const on = '0,0,0', off = '33,43,59';
  const setup = {pixels:[on,off,on,off],picks:[12,0,22,0]};
  const single = {pixels:[off,on,on,off],picks:[0,12,22,0]};
  const stopped = {pick:'PAL1 picking suspended',step:'PAL1 stepping suspended',phase:'lost',ticks:[0,1]};
  // A restored drawing buffer is cleared, so the pose has to be drawn again.
  const recovered = {...single,phase:'ready',ticks:[0,1],reuse:'Cannot recover PAL1 player',
    blank:[on,on,on,on],before:stopped,committed:true};
  assert.deepEqual(log.setup,{...setup,phase:'ready',ticks:[0]});
  assert.equal(log.during,'submitting');
  assert.equal(log.submission,'The WebGL 2 context was lost');
  assert.deepEqual(log.submitting,stopped);
  assert.deepEqual(log.resubmitted,recovered);
  assert.deepEqual(log.idle,{...stopped,dispatched:false});
  assert.deepEqual(log.idleRecovered,recovered);
  assert.equal(log.healthy,true);
  assert.deepEqual(log.missed,stopped);
  assert.deepEqual(log.missedRecovered,recovered);
  assert.deepEqual(log.resumed,{...single,phase:'ready',ticks:[0,1,2]});
  assert.equal(log.error,0);
  assert.equal(log.prepared,6); // Two steps, three recoveries, one resumed step.
});
