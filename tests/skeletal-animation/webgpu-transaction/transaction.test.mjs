// Run with node --test, Chrome hardware WebGPU and examples/web-graphics dependencies.
import {readFileSync} from 'node:fs';
import {createRequire} from 'node:module';
import test from 'node:test';
import {paletteProbe} from '../../web-graphics/palette-probe.mjs';

const root = new URL('../../../examples/web-graphics/',import.meta.url);
const {chromium} = createRequire(new URL('package.json',root))('playwright');
const golden = name => [...readFileSync(new URL(
  '../../../specs/skeletal-animation/palette/golden/'+name+'.bin',import.meta.url))];

async function exercise([setup,single,probe]) {
  const {SceneRegistry} = await import('/scene-protocol.mjs');
  const {createRenderer} = await import('/direct/webgpu.mjs');
  const {paletteDraws} = await import('/direct/palette-preflight.mjs');
  const {identity,collectLights} = await import('/direct/scene.mjs');
  const check = (ok,message) => { if (!ok) throw Error(message); };
  async function rejects(fn,pattern) {
    try { await fn(); } catch (e) {
      if (pattern.test(e.message)) return;
      throw e;
    }
    throw Error('Expected '+pattern);
  }
  const registry = new SceneRegistry({profile:'PAL1'});
  function frame(bytes) {
    registry.stage(new Uint8Array(bytes)).commit();
    const objects = new Map(registry.objects);
    const draws = paletteDraws(objects).map(d => ({...d,instances:1,albedo:[1,0,0]}));
    return {...collectLights(objects),ambient:[4,4,4],draws,background:[0,0,0],
      viewProjection:[.25,0,0,0, 0,.5,0,0, 0,0,-.1,0, -.5,0,.3,1],
      shadow:{matrix:identity,depth:[.5,.1],size:128,bias:.001,sun:0}};
  }
  const rest = frame(setup), pose = frame(single);
  const canvas = document.createElement('canvas');
  const copy = document.createElement('canvas').getContext('2d');
  let device, acquisitions = 0, submits = 0, passes = 0;
  const textures = new WeakMap(), depths = [], writes = [], destroyed = new Set();
  function observe(proto,key,fn) {
    const original = proto[key];
    proto[key] = function(...args) {
      fn(this,...args);
      return original.apply(this,args);
    };
  }
  observe(GPUCanvasContext.prototype,'configure',(_,desc) => { device = desc.device; });
  observe(GPUCanvasContext.prototype,'getCurrentTexture',() => acquisitions++);
  observe(GPUQueue.prototype,'submit',() => submits++);
  observe(GPUQueue.prototype,'writeBuffer',(_,buffer) => writes.push(buffer));
  const view = GPUTexture.prototype.createView;
  GPUTexture.prototype.createView = function(...args) {
    const result = view.apply(this,args);
    textures.set(result,this);
    return result;
  };
  observe(GPUCommandEncoder.prototype,'beginRenderPass',(_,desc) => {
    if (!desc.colorAttachments.length) {
      passes++;
      depths.push(textures.get(desc.depthStencilAttachment.view));
    }
  });
  for (const type of [GPUBuffer,GPUTexture]) observe(type.prototype,'destroy',r => destroyed.add(r));
  const create = () => createRenderer(canvas,{profile:'PAL1'});
  const renderer = await create();
  check(!device.adapterInfo.isFallbackAdapter,'hardware WebGPU required');
  const resized = await renderer.prepare(rest);
  canvas.width++;
  await rejects(()=>resized.validate(),/resized/);
  await rejects(()=>resized.submit(),/resized/);
  canvas.width--;
  passes = 0;
  depths.length = writes.length = 0;
  const first = await renderer.prepare(rest);
  check(!acquisitions && !submits && passes === 1,'prepare touched canvas or submitted');
  const presented = first.submit();
  copy.drawImage(canvas,0,0);
  await presented;
  check(copy.getImageData(90,65,1,1).data[0] > 100,'missing rendered triangle');
  const live = new Set(writes.splice(0));
  const stale = await renderer.prepare(pose);
  check(acquisitions === 1 && submits === 1 && passes === 2,'unexpected precommit work');
  check(depths[0] && depths[0] !== depths[1],'shared changed depth attachment');
  check(writes.every(buffer => !live.has(buffer)),'overwrote live resource');
  const payload = () => writes.filter(b => !(b.usage & GPUBufferUsage.UNIFORM));
  check(payload().length === 1 && payload()[0].size === 3072,'immutable payload uploaded again');
  await rejects(() => renderer.prepare(rest),/pending/);
  await rejects(() => renderer.draw(rest),/pending/);
  stale.discard();
  stale.discard();
  await rejects(() => stale.submit(),/consumed/);
  check(destroyed.has(depths[1]) && !destroyed.has(depths[0]),'discard depth ownership');
  check(writes.splice(0).every(b => destroyed.has(b)),'discard leaked uploads');
  check([...live].every(b => !destroyed.has(b)),'discard destroyed live buffers');

  // Real validation diagnostic delivered through popErrorScope after encoding.
  const createEncoder = device.createCommandEncoder;
  device.createCommandEncoder = function() {
    this.createBuffer({size:4,usage:0});
    return createEncoder.call(this);
  };
  await rejects(() => renderer.prepare(pose),/WebGPU:/);
  delete device.createCommandEncoder;
  check(writes.splice(0).every(b => destroyed.has(b)),'failed preparation leaked uploads');
  const before = passes;
  const unchanged = await renderer.prepare(rest);
  check(passes === before && !payload().length,'discard poisoned shadow or geometry cache');
  unchanged.discard();
  const next = await renderer.prepare(pose);
  const queue = device.queue, done = queue.onSubmittedWorkDone.bind(queue);
  let resume;
  const gate = new Promise(resolve => { resume = resolve; });
  queue.onSubmittedWorkDone = async () => { await done(); await gate; };
  const pending = next.submit();
  copy.drawImage(canvas,0,0);
  check(copy.getImageData(90,65,1,1).data[0] === 0,'stale triangle after pose');
  await done();
  check([...live].every(b => !destroyed.has(b)),'retired before completion');
  next.discard();
  await rejects(() => renderer.prepare(rest),/pending/);
  resume();
  await pending;
  await rejects(() => next.submit(),/consumed/);
  check([...live].filter(b => destroyed.has(b) && b.size === 3072).length === 1,'palette retirement');
  const failed = await renderer.prepare(rest);
  queue.onSubmittedWorkDone = () => Promise.reject(Error('completion failed'));
  await rejects(() => failed.submit(),/completion failed/);
  await rejects(() => renderer.prepare(rest),/completion failed/);

  const invalid = await create();
  const ticket = await invalid.prepare(rest);
  const submit = device.queue.submit.bind(device.queue);
  device.queue.submit = commands => {
    submit(commands);
    device.createBuffer({size:4,usage:0});
  };
  await rejects(() => ticket.submit(),/WebGPU:/);
  await rejects(() => invalid.draw(rest),/WebGPU:/);

  for (const submitting of [false,true]) {
    const fresh = await create();
    const ticket = submitting && await fresh.prepare(rest);
    device.queue.onSubmittedWorkDone = () => new Promise(() => {});
    const work = submitting ? ticket.submit() : fresh.prepare(rest);
    device.destroy();
    await rejects(() => work,/lost/);
    await rejects(() => fresh.draw(rest),/lost/);
  }

  // Use the real Wasm session, frame planner and posed pick path. Destroy the
  // device after CPU publication and recover the new pose on a fresh device.
  const {palettePlayer} = await import('/direct/palette-player.mjs');
  const gpu = await create();
  const player = palettePlayer(new Uint8Array(probe),gpu);
  const {width,height} = canvas;
  const h = registry.camera.eye[2]*Math.tan(registry.camera.fov/2);
  const hit = (x,y)=>player.pick(x*height/(width*h),y/h);
  try {
    await player.step({width,height});
    const pick = hit(1.5,.3);
    check(pick.id === 12 && !hit(.2,.8).id,'wrong setup picks');
    const send = device.queue.submit.bind(device.queue);
    device.queue.submit = commands => {
      send(commands);
      device.destroy();
    };
    // Only stall completion of the submission, never its preparation.
    const wait = GPUQueue.prototype.onSubmittedWorkDone.bind(device.queue);
    device.queue.onSubmittedWorkDone = () => player.phase === 'submitting' ? new Promise(()=>{}) : wait();
    await rejects(()=>player.step({width,height,pick}),/lost/);
    check(player.phase === 'lost','session advanced after device loss');
    await rejects(()=>player.pick(0,0),/suspended/);
    await player.recover(await create());
    check(!hit(1.5,.3).id && hit(.2,.8).id === 12,'wrong recovered picks');
    const idle = device;
    idle.destroy();
    await idle.lost;
    await rejects(()=>player.pick(0,0),/suspended/);
    await rejects(()=>player.step({width,height,pick}),/suspended/);
    check(player.phase === 'lost','idle loss retired Wasm');
    await player.recover(await create());
    check(hit(.2,.8).id === 12,'idle recovery changed pose');
  } finally { player.dispose(); }

  const old = await create();
  const stopped = palettePlayer(new Uint8Array(probe),old);
  await stopped.step({width,height});
  const replacement = await create();
  try {
    // Invalid pick fails before commit. Old cleanup must leave the canvas
    // configured for the newer device, even on delayed player disposal.
    await rejects(()=>stopped.step({width,height,pick:{id:999}}),/Invalid pick/);
    check(old.failure && stopped.phase === 'stopped','failed renderer still live');
    stopped.dispose();
    await (await replacement.prepare(rest)).submit();
  } finally { replacement.dispose(); }

}

test('PAL1 staged uploads, shadow reuse, completion and device loss', {timeout:60000}, async () => {
  const browser = await chromium.launch({channel:'chrome',chromiumSandbox:true,args:['--disable-updater-scheduler']});
  try {
    const page = await browser.newPage();
    await page.route('https://palette.test/**',route => {
      const path = new URL(route.request().url()).pathname.slice(1);
      if (!path) return route.fulfill({contentType:'text/html',body:'<!doctype html>'});
      if (path === 'wasm64/host.mjs') return route.fulfill({contentType:'text/javascript',
        body:readFileSync(new URL('../wasm64/host.mjs',root))});
      if (!/^(direct\/)?[a-z0-9-]+\.mjs$/.test(path)) return route.abort();
      return route.fulfill({contentType:'text/javascript',body:readFileSync(new URL(path,root))});
    });
    await page.goto('https://palette.test/');
    await page.evaluate(exercise,[golden('setup'),golden('single'),[...paletteProbe]]);
  } finally { await browser.close(); }
});
