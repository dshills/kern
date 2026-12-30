// After building Metropolis, run from the repository root:
// node tests/web-graphics/metropolis/perf.mjs [--quick] [--timing|--stability] [auto|webgpu|webgl2 ...]
// One JSON line per result. Supply METRO_MACHINE and METRO_POWER for a reference run.
// CPU submission and animation intervals do not measure physical presentation.
import assert from 'node:assert/strict';
import {createHash} from 'node:crypto';
import {readFileSync} from 'node:fs';
import {arch,cpus,platform,release} from 'node:os';
import {parseArgs} from 'node:util';
import {openBrowser} from '../../../examples/web-graphics/test/launch.mjs';
import {trackUploads} from '../../../examples/web-graphics/test/uploads.mjs';

const {values,positionals:modes} = parseArgs({allowPositionals:true, options:{
  quick:{type:'boolean'}, timing:{type:'boolean'}, stability:{type:'boolean'},
}});
const quick = !!values.quick;
const timing = values.timing || !values.stability;
const stability = values.stability || !values.timing;
if (!modes.length) modes.push('auto');
const folder = new URL('../../../dist/web-graphics/metropolis/',import.meta.url);
const app = new URL('index.html',folder), test = new URL('index-test.html',folder);
const releasePage = readFileSync(app);
const viewport = {width:1440,height:900};
const settings = {viewport,deviceScaleFactor:1,reducedMotion:'no-preference'};
const env = {
  quick, os:[platform(),release(),arch()].join(' '), cpu:cpus()[0].model,
  machine:process.env.METRO_MACHINE || 'unspecified', power:process.env.METRO_POWER || 'unspecified',
  releaseBytes:releasePage.length, sha256:createHash('sha256').update(releasePage).digest('hex'),
  testSHA256:createHash('sha256').update(readFileSync(test)).digest('hex'),
};
const print = data => console.log(JSON.stringify({...env,...data}));
function recordBrowser(browser) {
  env.browser = browser.browserType().name();
  env.version = browser.version();
}

// A fresh browser process and profile for every release-page cold load.
// Measure from navigation start through the first committed interactive frame.
async function cold(mode) {
  const samples = [];
  let backend;
  for (let i=0; i<(quick ? 1 : 5); i++) {
    const browser = await openBrowser();
    try {
      recordBrowser(browser);
      const page = await browser.newPage(settings);
      await page.addInitScript(()=>{
        new MutationObserver((_,observer)=>{
          if (document.documentElement?.dataset.ready) {
            window.firstInteractive = performance.now();
            observer.disconnect();
          }
        }).observe(document,{subtree:true,attributes:true,attributeFilter:['data-ready']});
      });
      await page.goto(app.href+'?renderer='+mode);
      await page.waitForFunction(()=>window.firstInteractive !== undefined);
      const [ms,actual] = await page.evaluate(()=>[window.firstInteractive,document.documentElement.dataset.ready]);
      backend ??= actual;
      assert.equal(actual,mode==='auto' ? backend : mode);
      samples.push(+ms.toFixed(3));
    } finally { await browser.close(); }
  }
  const medianMs = [...samples].sort((a,b)=>a-b)[samples.length>>1];
  print({section:'startup',mode,backend,samples,medianMs,
    budgets:{firstFrame:medianMs<=3000,size:releasePage.length<=5*1024*1024}});
}

// Keep the timing run free of upload and disposal instrumentation.
async function benchmark(quick) {
  const {host,timings} = window.metro;
  const renderer = host.renderer(), info = renderer.info;
  const {width,height} = renderer.domElement;
  const warmupMs = quick ? 500 : 10000, duration = quick ? 2000 : 60000;
  const next = () => new Promise(resolve=>requestAnimationFrame(resolve));
  host.pause(false);
  const start = await next();
  while ((await next())-start<warmupMs) {
    if (host.stats.stopped) throw Error('Stopped during warmup');
  }
  info.autoReset = false;
  info.reset();
  const before = host.stats;
  const samples = [];
  const events = [];
  const first = timings.at(-1).now;
  let previous = first, lastFrame = before.frameCount;
  timings.length = 0;
  while (previous-first < duration || events.length < 2) {
    await next();
    const stats = host.stats;
    if (stats.stopped || performance.now()-first>duration+15000) throw Error('Benchmark stalled');
    if (stats.frameCount===lastFrame) continue;
    if (stats.frameCount!==lastFrame+1) throw Error('Missed render sample');
    if (stats.summary.cars!==2048 || stats.memoryBytes!==before.memoryBytes ||
        stats.geometryUpdates!==before.geometryUpdates || stats.liveObjects!==before.liveObjects) {
      throw Error('Fleet, memory or geometry changed during benchmark');
    }
    const sample = timings.at(-1);
    const {now,input,validation,cpu,submit,bytes} = sample;
    samples.push({interval:now-previous,input,validation,cpu,submit,bytes,step:stats.stepMs,closed:stats.summary.closed});
    previous = now;
    lastFrame = stats.frameCount;
    if (events.length<2 && previous-first >= duration*(events.length+1)/3 && !stats.pendingCommands) {
      if (!host.command(events.length ? 4 : 3,166)) throw Error('Command rejected');
      events.push(samples.length);
    }
    if (events.length && samples.length===events.at(-1)+1 &&
        (stats.summary.result || stats.summary.closed!==(events.length===1 ? 166 : 0))) {
      throw Error('Closure or reopening failed');
    }
  }
  host.pause(true);
  const end = host.stats;
  if (!samples.some(s=>s.closed===166) || end.summary.closed || end.summary.tick<=before.summary.tick) {
    throw Error('Intervention did not run');
  }
  const round = x=>+x.toFixed(3);
  function percentiles(field) {
    const values = samples.map(s=>s[field]).sort((a,b)=>a-b);
    if (!values.every(Number.isFinite)) throw Error('Missing '+field+' measurement');
    const at = p=>round(values[Math.ceil(values.length*p)-1]);
    return {median:at(.5),p95:at(.95),max:at(1)};
  }
  const ms = Object.fromEntries(['interval','input','step','validation','cpu','submit'].map(k=>[k,percentiles(k)]));
  const medianFPS = round(1000/ms.interval.median);
  let adapter;
  if (renderer.backend.device) {
    const gpu = renderer.backend.device.adapterInfo;
    if (gpu) adapter = [gpu.vendor,gpu.architecture,gpu.description].filter(Boolean).join(' ');
  } else {
    const gl = renderer.getContext(), ext = gl.getExtension('WEBGL_debug_renderer_info');
    if (ext) adapter = gl.getParameter(ext.UNMASKED_RENDERER_WEBGL);
  }
  return {
    backend:end.backend,adapter,width,height,dpr:devicePixelRatio,warmupMs,durationMs:round(previous-first),
    frames:samples.length,medianFPS,averageFPS:round(1000*samples.length/(previous-first)),ms,
    budgets:{medianFPS:medianFPS>=55,interval:ms.interval.p95<=25,step:ms.step.p95<=8},
    missed25ms:samples.filter(s=>s.interval>25).length,clampedSeconds:round(end.clampedSeconds-before.clampedSeconds),
    ticks:end.summary.tick-before.summary.tick,frameBytes:percentiles('bytes'),
    drawCallsPerFrame:round(info.render.drawCalls/samples.length),resources:{...info.memory},
    memoryBytes:end.memoryBytes,liveObjects:end.liveObjects,
    intervention:events.map(i=>samples.slice(i-1,i+2).map(({interval,step,validation,submit,closed})=>
      ({interval:round(interval),step:round(step),validation:round(validation),submit:round(submit),closed}))),
  };
}

// Count the scene host's listeners, observers and both animation loops.
// Use the original RAF for the driver so it never counts its own callbacks.
function instrument() {
  const listeners = new Set(), observers = new Set(), frames = new Set();
  // The dashboard owns a document visibility handler for the lifetime of
  // the page. Start counting at the first scene host's ResizeObserver.
  let mounted = false;
  const proto = EventTarget.prototype, add = proto.addEventListener, remove = proto.removeEventListener;
  function forget(target,type,callback) {
    for (const h of listeners) {
      if (h.target===target && h.type===type && h.callback===callback) listeners.delete(h);
    }
  }
  proto.addEventListener = function(type,callback,options) {
    if (mounted && (this instanceof HTMLCanvasElement || this===window && type==='resize' ||
        this===document && /^(visibilitychange|pointer|key)/.test(type))) {
      forget(this,type,callback);
      listeners.add({target:this,type,callback});
      if (options?.signal) add.call(options.signal,'abort',()=>forget(this,type,callback),{once:true});
    }
    return add.call(this,type,callback,options);
  };
  proto.removeEventListener = function(type,callback,options) {
    forget(this,type,callback);
    return remove.call(this,type,callback,options);
  };
  window.ResizeObserver = class extends ResizeObserver {
    constructor(fn) { super(fn); mounted = true; }
    observe(el) { observers.add(this); super.observe(el); }
    disconnect() { observers.delete(this); super.disconnect(); }
  };
  const schedule = requestAnimationFrame.bind(window), cancel = cancelAnimationFrame.bind(window);
  window.requestAnimationFrame = fn=>{
    const id = schedule(now=>{ frames.delete(id); fn(now); });
    frames.add(id);
    return id;
  };
  window.cancelAnimationFrame = id=>{ frames.delete(id); cancel(id); };
  window.probe = {
    next:()=>new Promise(resolve=>schedule(resolve)),
    retained:()=>({listeners:[...listeners].map(l=>l.type), observers:observers.size, frames:frames.size}),
  };
}

async function soak(quick) {
  const {next,retained} = window.probe;
  const {host} = window.metro;
  const ticks = quick ? 120 : 18000, cycles = quick ? 2 : 20, mounts = quick ? 2 : 25;
  function check(ok,message) { if (!ok) throw Error(message); }
  async function until(ready,label) {
    const start = performance.now();
    while (!ready()) {
      check(performance.now()-start<15000 && !metro.host.stats.stopped,'Stopped waiting for '+label);
      await next();
    }
  }
  await next();
  const initial = host.stats;
  const {backend,liveObjects,memoryBytes} = initial;
  const {width,height} = host.renderer().domElement;
  check(initial.summary.tick===0 && initial.summary.cars===2048,'Expected full, paused fleet');
  check(retained().listeners.length>=8 && retained().observers>=1,'Missing lifecycle instrumentation');

  // Static geometry must never be replaced. Observe the actual IDs as equal
  // before/after object counts alone cannot detect removal and replacement.
  const apply = host.view.apply;
  const streamBytes = {bodies:0,trim:0,lights:0,signals:0,overlay:0,other:0};
  let measuring = false;
  host.view.apply = records=>{
    for (const {op,id,matrices} of records) {
      check(host.view.get(id) && ![1,2,4,5,10,11].includes(op),'Unexpected scene churn on '+id);
      if (measuring && op===12) {
        const stream = id>=60 && id<=63 ? 'bodies' : id===64 ? 'trim' : id===65 ? 'lights'
          : id>=70 && id<=72 ? 'signals' : id===90 ? 'overlay' : 'other';
        streamBytes[stream] += matrices.byteLength;
      }
    }
    return apply(records);
  };
  window.uploads = 0;
  const eye = host.view.camera.position.toArray();
  eye[0] += 2;
  host.focus(eye,host.view.target.toArray());
  await next();
  host.home();
  await next();
  const cameraWrites = window.uploads;
  check(host.stats.frameCount>=initial.frameCount+2 && host.stats.lastBytes===112 && !cameraWrites,
    'Camera motion caused uploads or failed to render');
  const sequence = initial.summary.seq;
  check(host.command(5,4) && host.command(6,1),'Could not set speed and overlay');
  await until(()=>host.stats.summary.seq===sequence+2,'overlay');
  check(host.stats.summary.speed===4 && host.stats.summary.overlay===1,'Speed or overlay rejected');
  const start = performance.now();
  let sent = 0, maxBytes = 0, frames = 0, expected = 0;
  const before = host.stats;
  window.uploads = 0;
  measuring = true;
  host.pause(false);
  while (host.stats.summary.tick<ticks) {
    const tick = host.stats.summary.tick;
    if (sent<2*cycles && tick>=(sent+.5)*ticks/(cycles*2)) {
      expected = sent%2 ? 0 : 166;
      check(host.command(expected ? 3 : 4,166),'Intervention rejected');
      sent++;
    }
    await next();
    const {summary,lastBytes,stopped,geometryUpdates,...stats} = host.stats;
    check(!stopped && performance.now()-start<1800000,'Stalled simulation');
    check(summary.seq===sequence+2+sent && !summary.result && summary.closed===expected,'Intervention mismatch');
    check(summary.tick===tick+4 && summary.cars===2048,'Expected four ticks and full fleet');
    check(stats.memoryBytes===memoryBytes && stats.liveObjects===liveObjects &&
      geometryUpdates===initial.geometryUpdates,'Unexpected growth');
    maxBytes = Math.max(maxBytes,lastBytes);
    frames++;
  }
  check(sent===cycles*2 && maxBytes<=512*1024,'Missing intervention or update over budget');
  const elapsedMs = performance.now()-start;
  const meshWrites = window.uploads, instanceUpdates = host.stats.instanceUpdates-before.instanceUpdates;
  check(meshWrites>0 && meshWrites<=instanceUpdates,'Unexpected mesh uploads');
  check(Object.values(streamBytes).reduce((a,b)=>a+b,0)===host.stats.instanceBytes-before.instanceBytes,
    'Instance byte accounting mismatch');
  measuring = false;
  host.pause(true);
  await next();

  // Force actual device/context loss while parked. State and resources
  // survive, the device changes, and paused recovery consumes no tick.
  const old = host.renderer(), prior = host.stats, mesh = host.view.get(60);
  if (backend==='webgpu') old.backend.device.destroy();
  else old.getContext().getExtension('WEBGL_lose_context').loseContext();
  await until(()=>host.renderer() && host.renderer()!==old && host.stats.frameCount>prior.frameCount,'recovery');
  check(host.stats.backend===backend && host.stats.summary===prior.summary &&
    host.view.get(60)===mesh && host.stats.memoryBytes===memoryBytes,'Recovery changed simulation');
  check(host.command(7),'Step after recovery rejected');
  await until(()=>host.stats.summary.tick===ticks+1,'step after recovery');

  let disposedResources = 0;
  for (let i=0;i<mounts;i++) {
    if (i) {
      await metro.reset();
      await until(()=>metro.host.stats.frameCount>0,'remount');
    }
    const current = metro.host, resources = new Set();
    check(current.stats.liveObjects===liveObjects && current.stats.memoryBytes===memoryBytes,'Remount changed size');
    current.view.scene.traverse(node=>{
      if (node.geometry) resources.add(node.geometry);
      if (node.material) resources.add(node.material);
      if (node.isInstancedMesh) resources.add(node);
    });
    check(resources.size>0,'Missing GPU resources');
    disposedResources += resources.size;
    for (const item of resources) item.addEventListener('dispose',()=>resources.delete(item));
    current.dispose();
    await next();
    const remaining = retained();
    check(current.stats.stopped && !current.stats.liveObjects && !current.renderer() &&
      !resources.size && !document.querySelector('canvas'),'Retained application resources');
    check(!remaining.listeners.length && !remaining.observers && !remaining.frames,
      'Leaked after disposal '+JSON.stringify(remaining));
  }
  return {backend,width,height,dpr:devicePixelRatio,ticks,cycles,mounts,frames,elapsedMs,liveObjects,
    memoryBytes,maxBytes,cameraWrites,meshWrites,instanceUpdates,streamBytes,disposedResources,remaining:retained()};
}

for (const mode of modes) {
  assert.ok(['auto','webgl2','webgpu'].includes(mode),'Unknown renderer '+mode);
  if (timing) await cold(mode);
  const browser = await openBrowser();
  try {
    recordBrowser(browser);
    for (const section of [timing && 'timing',stability && 'stability'].filter(Boolean)) {
      const page = await browser.newPage(settings);
      const errors = [];
      page.on('pageerror',e=>errors.push(e.message));
      const url = new URL(test);
      url.searchParams.set('renderer',mode);
      url.searchParams.set('benchmark','1');
      if (section==='stability') {
        url.searchParams.set('stability','1');
        url.searchParams.set('paused','1');
        await page.addInitScript(instrument);
        await page.addInitScript(trackUploads,false);
      }
      await page.goto(url.href);
      await page.waitForFunction(()=>window.metro?.host?.stats.frameCount || window.metro?.host?.stats.stopped);
      const result = await page.evaluate(section==='timing' ? benchmark : soak,quick);
      await page.close();
      print({section,mode,...result});
      assert.deepEqual(errors,[]);
      assert.ok(['webgpu','webgl2'].includes(result.backend));
      if (mode!=='auto') assert.equal(result.backend,mode);
      assert.deepEqual([result.width,result.height,result.dpr],[1440,900,1]);
      if (section==='timing') assert.ok(result.drawCallsPerFrame>0 && result.frameBytes.max<=512*1024);
    }
  } finally { await browser.close(); }
}
