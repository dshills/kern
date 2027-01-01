// Both raw diagnostic backends in Chrome, from the offline file. Build first:
// node examples/web-graphics/orbital/diagnostic/build.mjs
import test, {before, after} from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync, writeFileSync, mkdirSync} from 'node:fs';
import {openScene} from '../../../examples/web-graphics/scene-session.mjs';
import {openChrome} from '../../../examples/web-graphics/test/launch.mjs';
import {createOracle, compare} from './diagnostic-oracle.mjs';
import {shade} from './diagnostic-pbr-oracle.mjs';

const dist = new URL('../../../dist/web-graphics/orbital/diagnostic/',import.meta.url);
const captures = new URL('captures/',dist);
const wasm = readFileSync(new URL('orbital.wasm',dist));
let browser;
before(async () => {
  mkdirSync(captures,{recursive:true});
  browser = await openChrome();
  console.log('Chrome',browser.version());
});
after(() => browser?.close());

// Count at the browser's prototypes, so a renderer cannot misreport its work.
// Uploads are geometry and instances. Uniforms count separately in WebGPU.
function instrument() {
  const calls = window.calls = {draws:0,instances:0,triangles:0,uploads:0,bytes:0,buffers:0,
    uniformWrites:0,uniformBytes:0,uniformBuffers:0,textures:0,pipelines:0,submits:0,wasmGrows:0,contexts:[]};
  function watch(prototype, name, note) {
    const original = prototype[name];
    prototype[name] = function(...args) { note(...args); return original.apply(this,args); };
  }
  watch(WebAssembly.Memory.prototype,'grow',pages => { if (Number(pages) > 0) calls.wasmGrows++; });
  function drawn(count, instances) {
    calls.draws++;
    calls.instances += instances;
    calls.triangles += count/3*instances;
  }
  watch(HTMLCanvasElement.prototype,'getContext',type => { calls.contexts.push(type); });
  const gl = WebGL2RenderingContext.prototype;
  watch(gl,'drawElementsInstanced',(mode,count,type,offset,instances) => drawn(count,instances));
  for (const name of ['drawElements','drawArrays','drawArraysInstanced','drawRangeElements']) watch(gl,name,() => { calls.draws++; });
  watch(gl,'bufferData',(target,data) => { calls.uploads++; calls.bytes += data.byteLength; });
  watch(gl,'bufferSubData',(target,offset,data) => { calls.uploads++; calls.bytes += data.byteLength; });
  watch(gl,'createBuffer',() => { calls.buffers++; });
  if (!window.GPUDevice) return;
  const pass = GPURenderPassEncoder.prototype;
  watch(pass,'drawIndexed',(count,instances = 1) => drawn(count,instances));
  for (const name of ['draw','drawIndirect','drawIndexedIndirect','executeBundles']) watch(pass,name,() => { calls.draws++; });
  watch(GPUQueue.prototype,'writeBuffer',(buffer,offset,data,from = 0,size) => {
    // Typed arrays count in elements.
    const bytes = size === undefined ? data.byteLength-from*(data.BYTES_PER_ELEMENT ?? 1) : size*(data.BYTES_PER_ELEMENT ?? 1);
    const uniform = buffer.usage & GPUBufferUsage.UNIFORM;
    calls[uniform ? 'uniformWrites' : 'uploads']++;
    calls[uniform ? 'uniformBytes' : 'bytes'] += bytes;
  });
  watch(GPUQueue.prototype,'submit',() => { calls.submits++; });
  for (const name of ['mapAsync','getMappedRange']) watch(GPUBuffer.prototype,name,() => { calls.uploads++; });
  const device = GPUDevice.prototype;
  watch(device,'createBuffer',d => { calls[d.usage & GPUBufferUsage.UNIFORM ? 'uniformBuffers' : 'buffers']++; });
  watch(device,'createTexture',() => { calls.textures++; });
  watch(device,'createRenderPipeline',() => { calls.pipelines++; });
}

// Point samples can be compared exactly. Release pages keep antialiasing.
function pointSample() {
  const original = HTMLCanvasElement.prototype.getContext;
  HTMLCanvasElement.prototype.getContext = function(type, options) {
    return original.call(this,type,type === 'webgl2' ? {...options,antialias:false} : options);
  };
  if (!window.GPUDevice) return;
  // Draw straight to the canvas in place of resolving four samples.
  const device = GPUDevice.prototype, {createTexture,createRenderPipeline} = device;
  device.createTexture = function(d) { return createTexture.call(this,{...d,sampleCount:1}); };
  device.createRenderPipeline = function(d) { return createRenderPipeline.call(this,{...d,multisample:{count:1}}); };
  const encoder = GPUCommandEncoder.prototype, {beginRenderPass} = encoder;
  encoder.beginRenderPass = function(d) {
    const colorAttachments = d.colorAttachments.map(({resolveTarget,...a}) => ({...a,view:resolveTarget,storeOp:'store'}));
    return beginRenderPass.call(this,{...d,colorAttachments});
  };
}

function open(t, backend, width, height, ...scripts) {
  // WebGL 2 is the default, so open it as a visitor would.
  return openQuery(t,backend === 'webgpu' ? '?renderer=webgpu' : '',backend,width,height,...scripts);
}
async function openQuery(t, query, backend, width, height, ...scripts) {
  const page = await browser.newPage({viewport:{width,height}});
  const problems = [];
  page.on('pageerror',e => problems.push(e.message));
  page.on('console',m => { if (['error','warning'].includes(m.type())) problems.push(m.text()); });
  page.on('request',r => { if (!/^(file|data|blob):/.test(r.url())) problems.push(r.url()); });
  t.after(async () => { await page.close(); });
  for (const script of [instrument,...scripts]) await page.addInitScript(script);
  await page.goto(new URL('index.html'+query,dist).href);
  await page.waitForFunction(() => window.diagnostic?.asleep || !document.querySelector('#failure').hidden,null,{timeout:15000});
  assert.equal(await page.textContent('#failure'),'');
  assert.equal(await page.textContent('#backend'),{webgl2:'WebGL 2',webgpu:'WebGPU'}[backend]);
  assert.deepEqual(await page.evaluate(() => calls.contexts),[backend]);
  return {page,problems};
}

// Step and read in one task, before the browser may discard the image.
async function advance(page, steps) {
  const {data,summary} = await page.evaluate(steps => {
    let summary;
    for (const [delta,controls] of steps) summary = diagnostic.advance(delta,controls);
    const canvas = document.querySelector('canvas'), {width:w,height:h} = canvas, {gl} = diagnostic.renderer;
    const pixels = new Uint8Array(w*h*4);
    if (gl) gl.readPixels(0,0,w,h,gl.RGBA,gl.UNSIGNED_BYTE,pixels);
    else {
      // Copy what the canvas shows, bottom row first like readPixels.
      const copy = new OffscreenCanvas(w,h).getContext('2d',{willReadFrequently:true});
      copy.drawImage(canvas,0,0);
      const {data} = copy.getImageData(0,0,w,h);
      for (let y = 0; y < h; y++) pixels.set(data.subarray(4*w*y,4*w*(y+1)),4*w*(h-1-y));
    }
    let text = '';
    for (let i = 0; i < pixels.length; i += 8192) text += String.fromCharCode(...pixels.subarray(i,i+8192));
    return {data:btoa(text),summary};
  },steps);
  return {pixels:Buffer.from(data,'base64'),summary};
}

const command = cmd => [0,{cmd,jet:0}];
const burn = (jet,frames) => Array.from({length:frames},() => [.05,{cmd:0,jet}]);
const views = {
  chase:[[0,{cmd:0,jet:0}]],
  burn:burn(32|1|4,8),
  scope:[command(2),command(6)],
  trajectory:[command(7)],
  ellipse:[command(13),command(7)],
  contact:[command(10),command(5),command(3),...burn(0,600)],
};

// Mirror the page in Node with the same module, then render with the oracle.
function mirror(width, height, shade) {
  const session = openScene(wasm,{profile:'ORB1'}), oracle = createOracle(width,height,shade);
  const step = (delta,controls) => {
    const staged = session.step({width,height,delta,controls});
    oracle.apply(staged.records);
    staged.commit();
    return staged.records;
  };
  return {session,oracle,step,setup:step(0)};
}

for (const backend of ['webgl2','webgpu']) {
  for (const [width,height] of [[640,400],[300,480]]) test(backend+' silhouettes, depth and shading match the host scene at '+width+'x'+height,async t => {
    const {page,problems} = await open(t,backend,width,height,pointSample);
    const {session,oracle,step} = mirror(width,height);
    for (const [name,steps] of Object.entries(views)) {
      const {pixels,summary} = await advance(page,steps);
      for (const [delta,controls] of steps) step(delta,controls);
      assert.deepEqual(summary,JSON.parse(JSON.stringify(session.summary)),name+' telemetry');
      if (name === 'burn') assert.ok(summary.ax && summary.ay && summary.az,'thrusters fire');
      if (name === 'contact') assert.equal(summary.status,1);
      const r = compare(oracle.render(),pixels);
      t.diagnostic(name+' '+JSON.stringify(r));
      assert.ok(r.covered > 250,name+' shows hardware');
      assert.ok(r.outline <= Math.max(8,.001*r.covered),name+' outline');
      assert.ok(r.shade <= Math.max(8,.005*r.covered),name+' depth and shading');
    }
    assert.deepEqual(problems,[]);
    oracle.dispose();
    session.dispose();
  });

  test(backend+' comparison notices a missing depth test',async t => {
    const {page} = await open(t,backend,640,400,pointSample,() => {
      const gl = WebGL2RenderingContext.prototype, enable = gl.enable;
      gl.enable = function(flag) { if (flag !== this.DEPTH_TEST) enable.call(this,flag); };
      if (!window.GPUDevice) return;
      const device = GPUDevice.prototype, {createRenderPipeline} = device;
      device.createRenderPipeline = function(d) {
        return createRenderPipeline.call(this,{...d,depthStencil:{...d.depthStencil,depthCompare:'always'}});
      };
    });
    const {session,oracle,step} = mirror(640,400);
    const {pixels} = await advance(page,views.chase);
    for (const args of views.chase) step(...args);
    const r = compare(oracle.render(),pixels);
    assert.ok(r.shade > .05*r.covered,JSON.stringify(r));
    oracle.dispose();
    session.dispose();
  });

  test(backend+' draws every node once per frame from buffers uploaded once',async t => {
    const {page,problems} = await open(t,backend,640,400);
    const {session,oracle,setup} = mirror(640,400);
    const expected = {draws:0,instances:0,triangles:0};
    let bytes = 64, buffers = 1; // One identity matrix serves every plain mesh.
    const indices = new Map();
    for (const r of setup) {
      if (r.op === 2) {
        indices.set(r.id,r.indices.length);
        bytes += r.vertices.byteLength+r.indices.byteLength;
        buffers += 2;
      }
      if (r.op === 4 || r.op === 5) {
        const count = r.op === 5 ? r.matrices.length/16 : 1;
        expected.draws++;
        expected.instances += count;
        expected.triangles += count*indices.get(r.geometry)/3;
        if (r.op === 5) { bytes += r.matrices.byteLength; buffers++; }
      }
    }
    const before = await page.evaluate(() => {
      const vpCalls = window.vpCalls = [];
      const ext = diagnostic.session.extension;
      const original = ext.viewProjection;
      ext.viewProjection = function(camera, viewport, options) {
        vpCalls.push(options?.ndcMode);
        return original.call(this,camera,viewport,options);
      };
      return {...calls,memoryBytes:diagnostic.session.memoryBytes};
    });
    assert.equal(before.bytes,bytes);
    assert.equal(before.uploads,buffers);
    assert.equal(before.buffers,buffers);
    assert.equal(before.wasmGrows,2,'single flight session grows once for extension and once for scene storage');
    const steps = [command(3),...burn(0,60),command(7),...burn(32|4,19)];
    const {summary} = await advance(page,steps);
    assert.ok(summary.ticks > 200);
    const now = await page.evaluate(() => ({...calls,memoryBytes:diagnostic.session.memoryBytes,
      vpCalls:window.vpCalls,reported:diagnostic.stats,own:{...diagnostic.renderer.uploads}}));
    for (const key of Object.keys(expected)) assert.equal(now[key]-before[key],steps.length*expected[key],key);
    for (const key of ['uploads','bytes','buffers','uniformBuffers','textures','pipelines','wasmGrows','memoryBytes']) {
      assert.equal(now[key],before[key],key);
    }
    const expectedNdc = backend === 'webgpu' ? 0 : 1;
    assert.equal(now.vpCalls.length,steps.length,'Kern viewProjection runs once per rendered frame');
    assert.ok(now.vpCalls.every(mode => mode === expectedNdc),'expected NDC mode '+expectedNdc);
    assert.deepEqual(now.own,{count:now.uploads,bytes:now.bytes});
    const gpu = backend === 'webgpu', uniforms = gpu ? 256*(1+expected.draws) : 0;
    assert.equal(now.uniformWrites-before.uniformWrites,gpu ? steps.length : 0);
    assert.equal(now.uniformBytes-before.uniformBytes,steps.length*uniforms);
    assert.equal(now.submits-before.submits,gpu ? steps.length : 0);
    assert.equal(now.uniformBuffers,gpu ? 1 : 0);
    assert.deepEqual(now.reported,expected);
    t.diagnostic(JSON.stringify({...expected,bytes,buffers,uniformBytesPerFrame:uniforms,pipelines:now.pipelines}));
    assert.deepEqual(problems,[]);
    oracle.dispose();
    session.dispose();
  });

  test(backend+' flies from the keyboard, sleeps when paused and survives a lost '+(backend === 'webgpu' ? 'device' : 'context'),async t => {
    const {page,problems} = await open(t,backend,1000,640);
    const wait = fn => page.waitForFunction(fn,null,{timeout:15000});
    const asleep = async () => {
      await wait(() => diagnostic.asleep);
      const draws = await page.evaluate(() => calls.draws);
      await page.evaluate(() => new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done))));
      assert.equal(await page.evaluate(() => calls.draws),draws);
    };
    await asleep();
    const standby = await page.screenshot();
    await page.keyboard.press('w'); // A tap between ticks still counts.
    await wait(() => diagnostic.session.summary.reserve < 12);
    await page.keyboard.press('g');
    await wait(() => diagnostic.session.summary.pilot === 1 && diagnostic.session.summary.ticks > 20);
    await page.keyboard.press('Space');
    await wait(() => diagnostic.session.summary.pause);
    await asleep();
    const paused = await page.screenshot();
    assert.ok(!paused.equals(standby),'the visible page changed');
    writeFileSync(new URL('paused-'+backend+'.png',captures),paused);

    const first = await advance(page,views.chase);
    const lost = await page.evaluate(() => calls.uploads);
    if (backend === 'webgpu') {
      await page.evaluate(() => { window.old = diagnostic.renderer.device; old.destroy(); });
      await wait(() => diagnostic.renderer.device && diagnostic.renderer.device !== old && diagnostic.stats.draws);
    } else await page.evaluate(() => new Promise(done => {
      const {gl} = diagnostic.renderer, extension = gl.getExtension('WEBGL_lose_context');
      gl.canvas.addEventListener('webglcontextlost',() => setTimeout(() => extension.restoreContext()));
      gl.canvas.addEventListener('webglcontextrestored',() => done());
      extension.loseContext();
    }));
    assert.equal(await page.evaluate(() => calls.uploads),2*lost,'everything uploads again');
    const second = await advance(page,views.chase);
    // On Metal the first frames of a new device differ by up to 3 levels in
    // about 20 pixels of 640,000, then match. WebGL has no such difference.
    let changed = 0, largest = 0;
    for (let i = 0; i < first.pixels.length; i += 4) {
      const off = Math.max(...[0,1,2].map(k => Math.abs(first.pixels[i+k]-second.pixels[i+k])));
      if (off) changed++;
      largest = Math.max(largest,off);
    }
    t.diagnostic('restored '+JSON.stringify({changed,largest}));
    assert.ok(backend === 'webgpu' ? changed <= 100 && largest <= 4 : !changed,'the restored image matches');
    await page.setViewportSize({width:420,height:700});
    await wait(() => document.querySelector('canvas').width === 420);
    await page.getByRole('button',{name:'Scope'}).click();
    await wait(() => diagnostic.session.summary.camera === 1);
    assert.deepEqual(problems,[]);
  });
}

test('the header switches APIs in both directions from the offline file',async t => {
  const {page,problems} = await open(t,'webgl2',1000,640);
  for (const [mode,name] of [['webgpu','WebGPU'],['webgl2','WebGL 2']]) {
    await page.getByRole('button',{name:'Use '+name}).click();
    await page.waitForURL('**/index.html?renderer='+mode);
    await page.waitForFunction(() => window.diagnostic?.asleep,null,{timeout:15000});
    assert.equal(await page.textContent('#backend'),name);
    assert.deepEqual(await page.evaluate(() => calls.contexts),[mode]);
  }
  assert.deepEqual(problems,[]);
});

// Open a page that should fail. Report its message and the contexts it made.
async function refused(t, query, script = () => {}) {
  const page = await browser.newPage();
  t.after(() => page.close());
  for (const each of [instrument,script]) await page.addInitScript(each);
  await page.goto(new URL('index.html'+query,dist).href);
  await page.waitForFunction(() => !document.querySelector('#failure').hidden,null,{timeout:15000});
  return {message:await page.textContent('#failure'),contexts:await page.evaluate(() => calls.contexts)};
}

test('a WebGPU request never falls back, and unknown backends are refused',async t => {
  const noAdapter = () => { GPU.prototype.requestAdapter = async () => null; };
  const noGPU = () => { Object.defineProperty(Navigator.prototype,'gpu',{value:undefined}); };
  for (const script of [noAdapter,noGPU]) {
    assert.deepEqual(await refused(t,'?renderer=webgpu',script),{message:'WebGPU is unavailable',contexts:[]});
  }
  assert.deepEqual(await refused(t,'?renderer=metal'),{message:'Unknown rendering mode',contexts:[]});
});

test('a WebGPU validation error reaches the page',async t => {
  const {message,contexts} = await refused(t,'?renderer=webgpu',() => {
    const device = GPUDevice.prototype, {createShaderModule} = device;
    device.createShaderModule = function(d) { return createShaderModule.call(this,{code:d.code+'nonsense'}); };
  });
  assert.match(message,/shader|nonsense/i);
  assert.deepEqual(contexts,['webgpu']);
});

test('the page holds no Three.js and refers to nothing external',() => {
  const html = readFileSync(new URL('index.html',dist),'utf8');
  assert.doesNotMatch(html,/three|https?:|<link|<script src/i);
});

// The opt-in physically based shading.
const openPBR = (t,backend,...rest) => openQuery(t,'?renderer='+backend+'&shading=pbr',backend,...rest);

// Largest channel difference at a pixel of two images.
function apart(a, b, i) {
  return Math.max(Math.abs(a[i]-b[i]),Math.abs(a[i+1]-b[i+1]),Math.abs(a[i+2]-b[i+2]));
}

for (const [width,height] of [[640,400],[300,480]]) test('pbr matches the reference lighting and the other API at '+width+'x'+height,async t => {
  const pages = await Promise.all(['webgl2','webgpu'].map(backend => openPBR(t,backend,width,height,pointSample)));
  const {session,oracle,step} = mirror(width,height,shade);
  for (const [name,steps] of Object.entries(views)) {
    const images = await Promise.all(pages.map(({page}) => advance(page,steps)));
    for (const [delta,controls] of steps) step(delta,controls);
    const {owner,color} = oracle.render(), [gl,gpu] = images.map(image => image.pixels);
    const r = {covered:0,webgl2:0,webgpu:0,apis:0};
    for (let y = 0; y < height; y++) for (let x = 0; x < width; x++) {
      const i = y*width+x, j = 4*((height-1-y)*width+x);
      if (apart(gl,gpu,j) > 3) r.apis++; // Includes the sky.
      if (!owner[i]) continue;
      r.covered++;
      const expected = color.subarray(3*i,3*i+3);
      for (const [key,pixels] of [['webgl2',gl],['webgpu',gpu]]) {
        if (apart(pixels.subarray(j,j+3),expected,0) > 3) r[key]++;
      }
    }
    t.diagnostic(name+' '+JSON.stringify(r));
    assert.ok(r.covered > 250,name+' shows hardware');
    for (const key of ['webgl2','webgpu']) assert.ok(r[key] <= Math.max(8,.005*r.covered),name+' '+key+' lighting');
    assert.ok(r.apis <= .002*width*height,name+' APIs agree');
  }
  for (const {problems} of pages) assert.deepEqual(problems,[]);
  oracle.dispose();
  session.dispose();
});

for (const backend of ['webgl2','webgpu']) {
  test(backend+' pbr adds one sky draw and no uploads, and survives a loss',async t => {
    const {page,problems} = await openPBR(t,backend,640,400);
    const before = await page.evaluate(() => ({...calls}));
    const steps = burn(32|4,20), first = await advance(page,steps);
    const now = await page.evaluate(() => ({...calls,reported:diagnostic.stats}));
    assert.equal(now.draws-before.draws,20*now.reported.draws);
    assert.equal(now.reported.draws,51);
    for (const key of ['uploads','bytes','buffers','uniformBuffers','textures','pipelines','wasmGrows']) {
      assert.equal(now[key],before[key],key);
    }
    assert.ok(first.summary.ticks);
    const image = (await advance(page,views.chase)).pixels;
    if (backend === 'webgpu') {
      await page.evaluate(() => { window.old = diagnostic.renderer.device; old.destroy(); });
      await page.waitForFunction(() => diagnostic.renderer.device && diagnostic.renderer.device !== old && diagnostic.stats.draws);
    } else await page.evaluate(() => new Promise(done => {
      const {gl} = diagnostic.renderer, extension = gl.getExtension('WEBGL_lose_context');
      gl.canvas.addEventListener('webglcontextlost',() => setTimeout(() => extension.restoreContext()));
      gl.canvas.addEventListener('webglcontextrestored',() => done());
      extension.loseContext();
    }));
    const again = (await advance(page,views.chase)).pixels;
    let changed = 0;
    for (let i = 0; i < image.length; i += 4) if (apart(image,again,i) > 4) changed++;
    assert.ok(changed <= 100,changed+' pixels changed');
    assert.deepEqual(problems,[]);
  });
}

test('pbr is opt-in, survives an API switch and refuses unknown shading',async t => {
  const {page,problems} = await open(t,'webgl2',1440,900);
  const press = async (name, query) => {
    await page.getByRole('button',{name}).click();
    await page.waitForURL('**/index.html'+query);
    await page.waitForFunction(() => window.diagnostic?.asleep,null,{timeout:15000});
  };
  const flat = await page.screenshot();
  await press('PBR shading','?renderer=webgl2&shading=pbr');
  for (const [backend,name,other] of [['webgl2','chase','WebGPU'],['webgpu','chase','WebGL 2']]) {
    const image = await page.screenshot();
    assert.ok(!image.equals(flat));
    writeFileSync(new URL('pbr-'+name+'-'+backend+'.png',captures),image);
    await advance(page,views.contact);
    writeFileSync(new URL('pbr-contact-'+backend+'.png',captures),await page.screenshot());
    await press('Use '+other,'?renderer='+(backend === 'webgl2' ? 'webgpu' : 'webgl2')+'&shading=pbr');
  }
  await press('Flat shading','?renderer=webgl2');
  assert.deepEqual(problems,[]);
  assert.deepEqual(await refused(t,'?shading=toon'),{message:'Unknown shading mode',contexts:[]});
});
