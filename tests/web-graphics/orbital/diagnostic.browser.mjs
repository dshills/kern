// Both raw diagnostic backends in Chrome, from the offline file. Build first:
// node examples/web-graphics/orbital/diagnostic/build.mjs
import test, {before, after} from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync, writeFileSync, mkdirSync} from 'node:fs';
import {collectShadows, MAP_SIZE} from '../../../examples/web-graphics/orbital/diagnostic/shadow.mjs';
import {collectDraws, collectLights} from '../../../examples/web-graphics/orbital/diagnostic/scene.mjs';
import {createMaps, halve} from '../../../examples/web-graphics/orbital/diagnostic/surface.mjs';
import {openScene} from '../../../examples/web-graphics/scene-session.mjs';
import {openChrome} from '../../../examples/web-graphics/test/launch.mjs';
import {createOracle, compare} from './diagnostic-oracle.mjs';
import {shade} from './diagnostic-pbr-oracle.mjs';
import {createSunTracer} from './diagnostic-shadow-oracle.mjs';
import {createSurfaceReader, generate, place, variant, vary} from './diagnostic-surface-oracle.mjs';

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
    uniformWrites:0,uniformBytes:0,uniformBuffers:0,textures:0,texelWrites:0,texelBytes:0,pipelines:0,submits:0,wasmGrows:0,contexts:[]};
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
  watch(gl,'createTexture',() => { calls.textures++; });
  const texels = data => { calls.texelWrites++; calls.texelBytes += data.byteLength; };
  watch(gl,'texSubImage3D',(...args) => texels(args[10]));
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
  watch(GPUQueue.prototype,'writeTexture',(target,data) => texels(data));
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

// Step and read in one task, before the browser may discard the image. A pose
// redraws the last step with the tender and the camera somewhere else.
async function advance(page, steps, pose) {
  const {data,summary} = await page.evaluate(([steps,pose]) => {
    let summary;
    for (const [delta,controls] of steps) summary = diagnostic.advance(delta,controls);
    if (pose) {
      const {objects} = diagnostic.session.registry, tender = {...objects.get(1),transform:pose.transform};
      diagnostic.renderer.render({objects:new Map(objects).set(1,tender),camera:pose.camera});
    }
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
  },[steps,pose]);
  return {pixels:Buffer.from(data,'base64'),summary};
}

// Take the graphics device or context away and wait for the next frame.
async function lose(page, backend) {
  if (backend === 'webgpu') {
    await page.evaluate(() => { window.old = diagnostic.renderer.device; old.destroy(); });
    await page.waitForFunction(() => diagnostic.renderer.device && diagnostic.renderer.device !== old && diagnostic.stats.draws,
      null,{timeout:15000});
  } else await page.evaluate(() => new Promise(done => {
    const {gl} = diagnostic.renderer, extension = gl.getExtension('WEBGL_lose_context');
    gl.canvas.addEventListener('webglcontextlost',() => setTimeout(() => extension.restoreContext()));
    gl.canvas.addEventListener('webglcontextrestored',() => done());
    extension.loseContext();
  }));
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
    await lose(page,backend);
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
    await lose(page,backend);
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

// Shadows on top of that shading.
const openShadows = (t,backend,...rest) => openQuery(t,'?renderer='+backend+'&shading=pbr&shadows=1',backend,...rest);
const docking = {
  chase:views.chase,
  closing:[command(3),...burn(0,330)],
  scope:[command(6)],
  contact:[command(5),...burn(0,270)],
  trajectory:[command(7)],
};
// ORB1's sun is nearly square to the docking axis, so on a real approach the
// vehicles hardly shade each other. Hold the tender sunward of the station.
const crossing = {
  transform:{op:6,id:1,translation:[-24,12.5,-5],rotation:[0,0,0,1],scale:[1,1,1]},
  camera:{op:9,id:2,eye:[-34,10,26],target:[-2,1,-8],fov:.8,near:.5,far:2000},
};
const posed = registry => ({camera:crossing.camera,
  objects:new Map(registry.objects).set(1,{...registry.objects.get(1),transform:crossing.transform})});
function shadowsOf({objects}) {
  const {draws} = collectDraws(objects);
  return {draws,...collectShadows(objects,draws,collectLights(objects))};
}
const brightness = sun => sun.color.reduce((a,b) => a+b);

for (const [width,height] of [[640,400],[300,480]]) test('shadows match traced sunlight and the other API at '+width+'x'+height,async t => {
  const pages = await Promise.all([openShadows(t,'webgl2',width,height,pointSample),
    openShadows(t,'webgpu',width,height,pointSample),openPBR(t,'webgl2',width,height,pointSample)]);
  const {session,oracle,step} = mirror(width,height,shade);
  for (const [name,steps,pose] of [...Object.entries(docking),['crossing',[],crossing]]) {
    const images = await Promise.all(pages.map(({page}) => advance(page,steps,pose)));
    const [gl,gpu,plain] = images.map(image => image.pixels);
    for (const [delta,controls] of steps) step(delta,controls);
    if (name === 'contact') assert.equal(session.summary.status,1);
    if (pose) oracle.apply([pose.transform,pose.camera]);
    const {owner,color,inputs,surfaces} = oracle.render();
    const sun = inputs.find(Boolean).suns.reduce((a,b) => brightness(b) > brightness(a) ? b : a);
    const tracer = createSunTracer(surfaces.filter(surface => surface && !surface.plume),sun.to);
    const {draws,layers,layerOf} = shadowsOf(pose ? posed(session.registry) : session.registry);
    // Five texels cover the filter and the sideways part of the offset.
    const reach = new Map(layers.map(({texel},i) => [draws[layerOf.indexOf(i)].node.parent,5*texel]));
    const r = {covered:0,lit:0,dark:0,edge:0,between:0,webgl2:0,webgpu:0,outside:0,apis:0,plain:0};
    for (let y = 0; y < height; y++) for (let x = 0; x < width; x++) {
      const i = y*width+x, j = 4*((height-1-y)*width+x);
      if (apart(gl,gpu,j) > 3) r.apis++;
      if (!owner[i]) continue;
      r.covered++;
      const {world,...input} = inputs[i], surface = surfaces[owner[i]], lit = color.subarray(3*i,3*i+3);
      // Shadow removes the sun and nothing else. Ambient light, planetshine
      // and reflections stay, so every pixel lies between these two colors.
      const unlit = shade({...input,suns:input.suns.filter(each => brightness(each) !== brightness(sun))}).map(c => 255*c);
      if ([gl,gpu].some(pixels => unlit.some((low,k) => pixels[j+k] < low-4 || pixels[j+k] > lit[k]+4))) r.outside++;
      if (surface.plume || apart(lit,unlit,0) <= 12) continue;
      const {value,blocker} = tracer.visibility(world,input.normal,reach.get(surface.vehicle));
      if (value === undefined) { r.edge++; continue; }
      r[value ? 'lit' : 'dark']++;
      if (!value && blocker !== surface.vehicle) r.between++;
      const wrong = pixels => apart(pixels.subarray(j,j+3),value ? lit : unlit,0) > 4;
      if (wrong(gl)) r.webgl2++;
      if (wrong(gpu)) r.webgpu++;
      if (!value && wrong(plain)) r.plain++;
    }
    t.diagnostic(name+' '+JSON.stringify(r));
    assert.ok(r.lit > 200 && r.dark > 200,name+' has sun and shadow');
    for (const key of ['webgl2','webgpu']) assert.ok(r[key] <= Math.max(8,.004*(r.lit+r.dark)),name+' '+key+' shadows');
    assert.ok(r.outside <= Math.max(8,.005*r.covered),name+' keeps the other light');
    assert.ok(r.apis <= .002*width*height,name+' APIs agree');
    assert.ok(r.plain > .95*r.dark,name+' differs without shadows');
    if (pose) assert.ok(r.between > 200,'one vehicle shades the other');
  }
  for (const {problems} of pages) assert.deepEqual(problems,[]);
  oracle.dispose();
  session.dispose();
});

test('shadow texels stay put on each vehicle from 250 m to contact',t => {
  for (const mission of [0,2]) {
    const {session,oracle,step} = mirror(640,400);
    step(0,{cmd:10+mission,jet:0});
    step(0,{cmd:3,jet:0});
    const points = [[0,0,0],[-5.8,0,3.3],[1.7,1.7,1.7]];
    let first, drift = 0, frames = 0, counts = new Set();
    while (!session.summary.status && frames++ < 9000) {
      step(1/60,{cmd:0,jet:0});
      const {layers} = shadowsOf(session.registry);
      const at = session.registry.objects.get(1).transform.translation;
      const [tender,station] = layers, now = {
        texels:layers.map(({texel}) => texel),
        // Depth may rescale as casters come and go. Texel positions may not.
        station:[...station.matrix].filter((_,i) => i%4 < 2),
        tender:points.map(p => [0,1].map(r => MAP_SIZE*
          (p.reduce((sum,x,c) => sum+tender.matrix[4*c+r]*(x+at[c]),0)+tender.matrix[12+r]))),
      };
      first ??= now;
      assert.deepEqual(now.texels,first.texels);
      assert.deepEqual(now.station,first.station);
      now.tender.forEach((p,i) => p.forEach((x,k) => { drift = Math.max(drift,Math.abs(x-first.tender[i][k])); }));
      for (const {draws} of layers) counts.add(draws.length);
    }
    assert.equal(session.summary.status,1);
    t.diagnostic('mission '+mission+' '+JSON.stringify({frames,drift,texels:first.texels,casters:[...counts]}));
    assert.ok(drift < .02,drift+' texels');
    oracle.dispose();
    session.dispose();
  }
});

for (const backend of ['webgl2','webgpu']) test(backend+' shadows add only draws and survive a loss',async t => {
  const [{page,problems},plain] = await Promise.all([openShadows(t,backend,640,400),openPBR(t,backend,640,400)]);
  const read = page => page.evaluate(() => ({...calls,reported:{...diagnostic.stats}}));
  const cost = async (page, steps) => {
    const before = await read(page);
    await advance(page,steps);
    const now = await read(page);
    for (const key of ['uploads','bytes','buffers','uniformBuffers','textures','pipelines','wasmGrows']) assert.equal(now[key],before[key],key);
    for (const key of ['uniformWrites','submits']) assert.equal(now[key]-before[key],backend === 'webgpu' ? steps.length : 0,key);
    return {reported:now.reported,draws:(now.draws-before.draws)/steps.length,uniforms:(now.uniformBytes-before.uniformBytes)/steps.length};
  };
  const [with0,without0] = await Promise.all([page,plain.page].map(read));
  for (const key of ['uploads','bytes','buffers']) assert.equal(with0[key],without0[key],'setup '+key);
  assert.equal(with0.textures-without0.textures,1);
  const places = {};
  for (const [name,go,steps] of [['apart',[],burn(32|4,20)],['docked',docking.closing.concat(burn(0,270)),burn(0,20)]]) {
    if (go.length) await Promise.all([page,plain.page].map(page => advance(page,go)));
    const [shadowed,bare] = [await cost(page,steps),await cost(plain.page,steps)];
    assert.equal(shadowed.draws,shadowed.reported.draws);
    assert.equal(bare.draws,51);
    places[name] = {draws:shadowed.draws-bare.draws,triangles:shadowed.reported.triangles-bare.reported.triangles,
      uniformBytes:shadowed.uniforms-bare.uniforms};
  }
  t.diagnostic('added per frame '+JSON.stringify(places));
  // Apart, each vehicle draws into its own layer. Together, both draw into both.
  assert.equal(places.apart.draws,44);
  assert.equal(places.docked.draws,88);

  const image = (await advance(page,views.chase)).pixels, lit = (await advance(plain.page,views.chase)).pixels;
  const uploads = (await read(page)).uploads;
  await lose(page,backend);
  assert.equal((await read(page)).uploads,2*uploads,'everything uploads again');
  const again = (await advance(page,views.chase)).pixels;
  const differ = (a,b) => { let n = 0; for (let i = 0; i < a.length; i += 4) if (apart(a,b,i) > 4) n++; return n; };
  const changed = differ(image,again), shadowed = differ(again,lit);
  t.diagnostic(JSON.stringify({changed,shadowed}));
  assert.ok(changed <= 100,changed+' pixels changed');
  assert.ok(shadowed > 5000,'the restored image has shadows');
  for (const list of [problems,plain.problems]) assert.deepEqual(list,[]);
});

test('the header turns shadows on with PBR only, and bad requests are refused',async t => {
  const {page,problems} = await open(t,'webgl2',1440,900);
  const toggle = page.locator('#shadows');
  const press = async (name, query) => {
    await page.getByRole('button',{name}).click();
    await page.waitForURL('**/index.html'+query);
    await page.waitForFunction(() => window.diagnostic?.asleep,null,{timeout:15000});
  };
  assert.equal(await toggle.isVisible(),false);
  await press('PBR shading','?renderer=webgl2&shading=pbr');
  const plain = await page.screenshot();
  await press('Shadows on','?renderer=webgl2&shading=pbr&shadows=1');
  for (const [backend,other,name] of [['webgl2','webgpu','WebGPU'],['webgpu','webgl2','WebGL 2']]) {
    const image = await page.screenshot();
    assert.ok(!image.equals(plain));
    writeFileSync(new URL('shadows-chase-'+backend+'.png',captures),image);
    await advance(page,views.contact);
    writeFileSync(new URL('shadows-contact-'+backend+'.png',captures),await page.screenshot());
    await press('Use '+name,'?renderer='+other+'&shading=pbr&shadows=1');
  }
  await press('Shadows off','?renderer=webgl2&shading=pbr');
  await press('Shadows on','?renderer=webgl2&shading=pbr&shadows=1');
  await press('Flat shading','?renderer=webgl2');
  assert.equal(await toggle.isVisible(),false);
  assert.deepEqual(problems,[]);
  assert.deepEqual(await refused(t,'?shadows=1'),{message:'Shadows need PBR shading',contexts:[]});
  assert.deepEqual(await refused(t,'?shading=pbr&shadows=soft'),{message:'Unknown shadow mode',contexts:[]});
});

// Kern's surface maps on top of either kind of PBR shading.
const openSurfaces = (t,backend,shadows,...rest) =>
  openQuery(t,'?renderer='+backend+'&shading=pbr'+(shadows ? '&shadows=1' : '')+'&surfaces=1',backend,...rest);
const surfaceWasm = readFileSync(new URL('surfaces.wasm',dist));
// Close enough that the GPU reads the full-size maps. The tender is held
// 60 m out, clear of the station.
const aside = {op:6,id:1,translation:[0,0,60],rotation:[0,0,0,1],scale:[1,1,1]};
const near = (shows, eye, target) => ({shows,transform:aside,camera:{op:9,id:2,eye,target,fov:.5,near:.05,far:2000}});
const closeups = {
  cells:near(['solar'],[9.9,4.55,-9.3],[9.79,4.67,-9.84]),
  'panel edge':near(['solar','foil','plain'],[9.25,3.75,-9.25],[9.3,3.65,-9.84]),
  seam:near(['foil','plain','seam','dark'],[2.75,.4,-1.9],[1.72,.3,-2.02]),
  box:near(['foil','dark'],[6.3,1.3,-7.9],[6.57,1.156,-8.97]),
  cap:near(['foil','dark'],[9.1,1.75,-7.3],[9.16,1.61,-8.235]),
  rods:near(['foil','plain','small','dark'],[1.0,.1,65.6],[.75,0,64.8]),
  'sunlit panel':near(['solar','plain','lit'],[-5.1,.42,63.58],[-5.2,0,63.35]),
  'sunlit blanket':near(['foil','lit'],[-2.6,.42,-2.0],[-1.723,.304,-2.0]),
  // Parts whose tile is moved and mirrored, the first across its own seam.
  'varied seam':near(['foil','seam','dark'],[2.9,.45,-18.1],[1.88,.33,-18.2]),
  'varied box':near(['foil','lit'],[-11.07,-.33,-9.8],[-9.99,-.285,-9.96]),
};

for (const [name,pose] of Object.entries(closeups)) test('surface maps match Kern\'s tiles on both APIs: '+name,async t => {
  const width = 640, height = 400, tiles = generate(surfaceWasm);
  const names = ['webgl2','webgpu','webgl2 shadows','webgpu shadows'];
  const pages = await Promise.all(names.map(name => openSurfaces(t,name.split(' ')[0],name.includes('shadows'),width,height,pointSample)));
  const {session,oracle} = mirror(width,height,shade);
  const images = (await Promise.all(pages.map(({page}) => advance(page,[],pose)))).map(image => image.pixels);
  oracle.apply([pose.transform,pose.camera]);
  const view = oracle.render(), {owner,inputs,surfaces} = view, read = createSurfaceReader(tiles,view);
  const sun = inputs.find(Boolean).suns.reduce((a,b) => brightness(b) > brightness(a) ? b : a);
  const tracer = createSunTracer(surfaces.filter(surface => surface && !surface.plume),sun.to);
  const {draws,layers,layerOf} = shadowsOf({camera:pose.camera,
    objects:new Map(session.registry.objects).set(1,{...session.registry.objects.get(1),transform:pose.transform})});
  const reach = new Map(layers.map(({texel},i) => [draws[layerOf.indexOf(i)].node.parent,5*texel]));
  const r = {solar:0,foil:0,plain:0,small:0,seam:0,lit:0,dark:0,wrong:[0,0,0,0],worst:[0,0,0,0],unmapped:0};
  // Every second pixel each way.
  for (let y = 0; y < height; y += 2) for (let x = 0; x < width; x += 2) {
    const i = y*width+x, j = 4*((height-1-y)*width+x), surface = surfaces[owner[i]];
    if (!surface || surface.plume) continue;
    const input = read(i), names = {23:'foil',24:'solar'};
    if (input.mapped && !(input.texels <= 1)) continue; // An edge, or a smaller mip level.
    r[input.mapped ? names[surface.material] : 'plain']++;
    if (!input.mapped && names[surface.material]) r.small++;
    if (input.turn && Math.min(input.turn,1-input.turn) < .002) r.seam++;
    const lit = shade(input).map(c => 255*c);
    const unlit = shade({...input,suns:input.suns.filter(each => brightness(each) !== brightness(sun))}).map(c => 255*c);
    const toward = input.flat.reduce((sum,c,k) => sum+c*input.suns.find(each => brightness(each) === brightness(sun)).to[k],0);
    const {value} = toward <= 0 ? {value:0} : tracer.visibility(input.world,input.flat,reach.get(surface.vehicle));
    if (value !== undefined) r[value ? 'lit' : 'dark']++;
    images.forEach((pixels,k) => {
      if (k > 1 && value === undefined) return;
      const off = apart(pixels.subarray(j,j+3),k > 1 && !value ? unlit : lit,0);
      if (off > 4) r.wrong[k]++;
      r.worst[k] = Math.max(r.worst[k],Math.round(off));
    });
    // The comparison must be able to fail: without its map the pixel differs.
    if (input.mapped && apart(images[0].subarray(j,j+3),shade(inputs[i]).map(c => 255*c),0) > 4) r.unmapped++;
  }
  t.diagnostic(name+' '+JSON.stringify(r));
  const mapped = r.solar+r.foil;
  assert.ok(mapped > 10000,name+' shows maps');
  for (const key of pose.shows) assert.ok(r[key] > 500,name+' shows '+key);
  // Sampled slopes scatter by a percent or two either way, which puts some
  // pixels of glossy folds just over the limit.
  r.wrong.forEach((wrong,k) => assert.ok(wrong <= .01*mapped,name+' '+names[k]+' '+wrong));
  assert.ok(r.unmapped > .5*mapped,name+' differs without maps');
  for (const {problems} of pages) assert.deepEqual(problems,[]);
  oracle.dispose();
  session.dispose();
});

for (const shadows of [false,true]) test('surface maps change only solar and foil'+(shadows ? ' with shadows' : '')+', alike on both APIs',async t => {
  const width = 640, height = 400;
  const pages = await Promise.all([openSurfaces(t,'webgl2',shadows,width,height,pointSample),openSurfaces(t,'webgpu',shadows,width,height,pointSample),
    ...['webgl2','webgpu'].map(backend => (shadows ? openShadows : openPBR)(t,backend,width,height,pointSample))]);
  const {session,oracle,step} = mirror(width,height,shade);
  for (const [name,steps] of Object.entries(docking)) {
    const [gl,gpu,plainGL,plainGPU] = (await Promise.all(pages.map(({page}) => advance(page,steps)))).map(image => image.pixels);
    for (const args of steps) step(...args);
    const {owner,surfaces} = oracle.render(), r = {mapped:0,changed:0,apis:0,other:0,leaked:0};
    for (let y = 0; y < height; y++) for (let x = 0; x < width; x++) {
      const i = y*width+x, j = 4*((height-1-y)*width+x);
      if (apart(gl,gpu,j) > 3) r.apis++;
      if ([23,24].includes(surfaces[owner[i]]?.material)) {
        r.mapped++;
        if (apart(gl,plainGL,j) > 3) r.changed++;
      } else {
        r.other++;
        if (apart(gl,plainGL,j) || apart(gpu,plainGPU,j)) r.leaked++;
      }
    }
    t.diagnostic(name+' '+JSON.stringify(r));
    assert.ok(r.apis <= .002*width*height,name+' APIs agree');
    assert.ok(r.leaked <= .0005*r.other,name+' leaves other hardware and the sky alone');
    assert.ok(r.changed > .5*r.mapped,name+' shows the maps');
  }
  for (const {problems} of pages) assert.deepEqual(problems,[]);
  oracle.dispose();
  session.dispose();
});

test('maps keep their real size on every part',t => {
  const {session,oracle} = mirror(640,400), tally = {cells:0,tiles:0,plain:0}, cells = [], widths = [], ratios = [];
  for (const r of session.registry.objects.values()) {
    if (![23,24].includes(r.material)) continue;
    for (let i = 0; i < r.matrices.length; i += 16) {
      const size = [0,4,8].map(c => Math.hypot(...r.matrices.subarray(i+c,i+c+3)));
      const part = {material:r.material,geometry:r.geometry,size}, face = place(part,[.25,.25,.5],[0,0,1]);
      const lengths = ({U,V}) => [1/Math.hypot(...U),1/Math.hypot(...V)];
      if (r.material === 24) {
        cells.push(...lengths(face).map(x => x/4));
        for (const edge of [[1,0,0],[0,1,0]]) assert.equal(place(part,[.5,.5,0],edge),undefined,'no cells on a thin edge');
        for (const corner of [-.5,.5]) { // Cells start and end whole.
          const {u,v} = place(part,[corner,corner,.5],[0,0,1]);
          for (const x of [4*u,4*v]) assert.ok(Math.abs(x-Math.round(x)) < 1e-9);
        }
        tally.cells++;
      } else if (face) {
        // The inside of a rim is the tightest radius that wraps.
        const sides = r.geometry === 10 ? [face] : [face,...(r.geometry === 12 ? [.79,1] : [1]).map(x => place(part,[x,0,0],[1,0,0]))];
        for (const side of sides) { const [u,v] = lengths(side); widths.push(v); ratios.push(Math.max(u/v,v/u)); }
        tally.tiles++;
      } else tally.plain++;
    }
  }
  const range = list => [Math.min(...list),Math.max(...list)].map(x => +x.toFixed(4));
  t.diagnostic(JSON.stringify({...tally,cells:range(cells),tile:range(widths),stretch:range(ratios)}));
  assert.ok(range(cells)[0] > .14 && range(cells)[1] < .16,'solar cells');
  assert.ok(range(widths)[0] > 1.1 && range(widths)[1] < 1.55,'blanket tiles');
  assert.ok(range(ratios)[1] < 1.3,'stretch');
  assert.deepEqual([tally.cells,tally.plain],[126,8]);
  oracle.dispose();
  session.dispose();
});

// Foil parts that show a map, grouped by shape and size.
function foilTwins(registry) {
  const groups = new Map();
  for (const r of registry.objects.values()) {
    if (r.material !== 23) continue;
    for (let i = 0; i < r.matrices.length; i += 16) {
      const size = [0,4,8].map(c => Math.hypot(...r.matrices.subarray(i+c,i+c+3)));
      if (!place({material:23,geometry:r.geometry,size},[.25,.25,.5],[0,0,1])) continue;
      const key = r.geometry+': '+size.map(x => x.toFixed(3)).join(' x ');
      if (!groups.has(key)) groups.set(key,[]);
      groups.get(key).push({geometry:r.geometry,size,part:i/16});
    }
  }
  return groups;
}

test('equal foil parts never share folds, and every cylinder still closes',t => {
  const {session,oracle} = mirror(640,400), groups = foilTwins(session.registry);
  for (const [name,parts] of groups) {
    assert.equal(new Set(parts.map(({part}) => JSON.stringify(variant(part)))).size,parts.length,name);
    for (const {geometry,size,part} of parts) if (geometry !== 10) {
      const [a,b] = [1e-9,-1e-9].map(angle => vary(place({material:23,geometry,size},
        [Math.cos(angle),Math.sin(angle),.1],[1,0,0]),23,part));
      assert.ok(Math.abs(b.u-a.u) > .5 && Math.abs(b.u-a.u-Math.round(b.u-a.u)) < 1e-6,name+' seam');
      assert.equal(a.v,b.v);
    }
  }
  t.diagnostic(JSON.stringify([...groups].map(([name,parts]) => [name,parts.length])));
  assert.equal(Math.max(...[...groups.values()].map(parts => parts.length)),12,'more than the eight phases alone could tell apart');
  oracle.dispose();
  session.dispose();
});

test('all 32 foil variants keep Kern\'s seams and stitches but move the folds',t => {
  const size = 512, {albedo,relief} = generate(surfaceWasm)[23], variants = Array.from({length:32},(_,i) => i);
  // Where variant 'part' puts texel (x, y). Texel centers land on centers.
  const texel = (part, x, y) => {
    const {u,v} = vary({u:(x+.5)/size,v:(y+.5)/size,U:[],V:[]},23,part), at = [u,v].map(c => (c%1+1)%1*size-.5);
    for (const c of at) assert.equal(c,Math.round(c));
    return 4*(at[1]*size+at[0]);
  };
  const height = i => relief[i]*256+relief[i+2];
  let seam = 0, shape = 0, color = 0;
  // Kern's seams run along both texels beside each quarter of U and half of V.
  for (let a = 0; a < size; a++) for (const [x,y] of [...[0,127,128,255,256,383,384,511].map(x => [x,a]),...[0,255,256,511].map(y => [a,y])]) {
    const from = 4*(y*size+x);
    for (const part of variants) {
      const to = texel(part,x,y);
      seam++;
      shape = Math.max(shape,Math.abs(height(from)-height(to))/65535,Math.abs(relief[from+1]-relief[to+1])/255);
      color = Math.max(color,Math.abs(albedo[from]-albedo[to])/255);
    }
  }
  // The pockets' common shape is the mean of all variants. Folds are the rest.
  const grid = [];
  for (let y = 2; y < size; y += 5) for (let x = 2; x < size; x += 5) grid.push([x,y]);
  const maps = variants.map(part => grid.map(([x,y]) => height(texel(part,x,y))));
  const mean = grid.map((_,i) => maps.reduce((sum,map) => sum+map[i],0)/32);
  const folds = maps.map(map => map.map((h,i) => h-mean[i]));
  const product = (a,b) => a.reduce((sum,x,i) => sum+x*b[i],0);
  let alike = -1;
  for (const a of variants) for (let b = 0; b < a; b++) {
    alike = Math.max(alike,product(folds[a],folds[b])/Math.sqrt(product(folds[a],folds[a])*product(folds[b],folds[b])));
  }
  t.diagnostic(JSON.stringify({seam,shape,color,alike}));
  assert.ok(shape <= 1/255+1e-9,'seams and stitches stay put');
  assert.ok(color < .03,'a fifth of the folds\' color shows through a seam'); // 11% at most, before that.
  assert.ok(alike < .6,'no two variants share their folds');
});

for (const backend of ['webgl2','webgpu']) for (const shadows of [false,true]) {
  test(backend+(shadows ? ' shadows' : '')+' shows different folds on equal parts from the same angle',async t => {
    const width = 320, height = 240;
    const pages = await Promise.all([openSurfaces(t,backend,shadows,width,height,pointSample),
      (shadows ? openShadows : openPBR)(t,backend,width,height,pointSample)]);
    const {session,oracle} = mirror(width,height,() => [0,0,0]); // Only to find the parts.
    oracle.apply([aside]);
    const groups = new Map(), pairs = {compared:0,unlike:0};
    for (const surface of oracle.render().surfaces) {
      if (surface?.material !== 23) continue;
      const size = [0,4,8].map(c => Math.hypot(...surface.matrix.slice(c,c+3)));
      if (!place({material:23,geometry:surface.geometry,size},[.25,.25,.5],[0,0,1])) continue;
      const key = surface.geometry+': '+size.map(x => x.toFixed(3)).join(' x ');
      if (!groups.has(key)) groups.set(key,[]);
      groups.get(key).push({center:surface.matrix.slice(12,15),reach:Math.max(...size)});
    }
    for (const [name,parts] of groups) {
      if (parts.length < 2) continue;
      const shots = [];
      for (const {center:[x,y,z],reach} of parts) {
        const camera = {op:9,id:2,eye:[x+.5*reach,y+.3*reach,z+3*reach],target:[x,y,z],fov:.6,near:.05,far:2000};
        const images = await Promise.all(pages.map(({page}) => advance(page,[],{transform:aside,camera})));
        oracle.apply([camera]);
        const {owner,surfaces} = oracle.render();
        shots.push({mapped:images[0].pixels,plain:images[1].pixels,
          shows:i => { const s = surfaces[owner[i]]; return s?.material === 23 && Math.hypot(...s.matrix.slice(12,15).map((c,k) => c-[x,y,z][k])) < 1e-6; }});
      }
      // Count only pixels that look the same on both parts without the maps.
      let least = 1, common = width*height;
      for (let a = 0; a < shots.length; a++) for (let b = 0; b < a; b++) {
        let same = 0, differ = 0;
        for (let i = 0; i < width*height; i++) {
          const j = 4*((height-1-Math.floor(i/width))*width+i%width);
          if (!shots[a].shows(i) || !shots[b].shows(i) || apart(shots[a].plain,shots[b].plain,j) > 1) continue;
          same++;
          if (apart(shots[a].mapped,shots[b].mapped,j) > 4) differ++;
        }
        // Sun on one part and shade on the other leave nothing to compare.
        if (shadows && same <= 500) { pairs.unlike++; continue; }
        pairs.compared++;
        common = Math.min(common,same);
        least = Math.min(least,differ/same);
      }
      t.diagnostic(name+' '+JSON.stringify({parts:parts.length,common,least:+least.toFixed(3)}));
      assert.ok(common > 500,name+' compares enough of the parts');
      assert.ok(least > .3,name+' shows its own folds');
    }
    t.diagnostic(JSON.stringify(pairs));
    assert.ok(pairs.unlike < pairs.compared,'most pairs are lit alike');
    for (const {problems} of pages) assert.deepEqual(problems,[]);
    oracle.dispose();
    session.dispose();
  });
}

test('mip levels average light and 16-bit heights down to one texel',() => {
  const maps = createMaps(surfaceWasm), tiles = generate(surfaceWasm);
  for (const name of ['albedo','relief']) {
    assert.deepEqual(maps[name].map(level => level.size),[512,256,128,64,32,16,8,4,2,1]);
    [24,23].forEach((id,layer) => assert.deepEqual(maps[name][0].data.subarray(layer<<20,layer+1<<20),tiles[id][name]));
  }
  // Heights 0x00ff and 0x0100 must average to 0x0100, not to 0x0180 or 0x0080.
  const checker = Uint8Array.from([0,10,255,255, 1,20,0,255, 1,20,0,255, 0,10,255,255]);
  assert.deepEqual([...halve(checker,2,true)],[1,15,0,255]);
  // Half black and half white is half the light, which sRGB stores as 188.
  const light = Uint8Array.from([0,0,0,255, 255,255,255,255, 255,255,255,255, 0,0,0,255]);
  assert.deepEqual([...halve(light,2,false)],[188,188,188,255]);
  for (const layer of [0,1]) {
    const mean = ({size,data}) => {
      let sum = 0;
      for (let i = 0; i < size*size; i++) { const j = 4*(layer*size*size+i); sum += data[j]*256+data[j+2]; }
      return sum/(size*size);
    };
    assert.ok(Math.abs(mean(maps.relief[0])-mean(maps.relief[9])) < 2,'the mean height survives');
  }
});

for (const backend of ['webgl2','webgpu']) for (const shadows of [false,true]) {
  test(backend+(shadows ? ' shadows' : '')+' surface maps upload once and survive a loss',async t => {
    const [{page,problems},plain] = await Promise.all([openSurfaces(t,backend,shadows,640,400),
      (shadows ? openShadows : openPBR)(t,backend,640,400)]);
    const read = page => page.evaluate(() => ({...calls,reported:{...diagnostic.stats},own:{...diagnostic.renderer.uploads}}));
    const [before,bare] = [await read(page),await read(plain.page)];
    for (const key of ['uploads','bytes','buffers','uniformBuffers','pipelines','draws']) assert.equal(before[key],bare[key],'setup '+key);
    assert.deepEqual([bare.texelWrites,bare.texelBytes],[0,0]);
    assert.equal(before.textures-bare.textures,2);
    assert.deepEqual([before.texelWrites,before.texelBytes],[20,2*2*4*(4**10-1)/3]);
    assert.deepEqual(before.own,{count:before.uploads+20,bytes:before.bytes+before.texelBytes});
    await Promise.all([page,plain.page].map(page => advance(page,burn(32|4,20))));
    const [now,also] = [await read(page),await read(plain.page)];
    for (const key of ['uploads','bytes','buffers','uniformBuffers','textures','texelWrites','pipelines','wasmGrows']) assert.equal(now[key],before[key],key);
    for (const key of ['draws','instances','triangles','submits','uniformWrites','uniformBytes']) assert.equal(now[key]-before[key],also[key]-bare[key],key);

    const image = (await advance(page,[],closeups.seam)).pixels;
    await lose(page,backend);
    const restored = await read(page);
    assert.deepEqual([restored.texelWrites,restored.texelBytes,restored.uploads],[40,2*before.texelBytes,2*before.uploads],'everything uploads again');
    assert.equal(restored.wasmGrows,before.wasmGrows,'Kern does not generate the maps again');
    const again = (await advance(page,[],closeups.seam)).pixels;
    let changed = 0;
    for (let i = 0; i < image.length; i += 4) if (apart(image,again,i) > 4) changed++;
    t.diagnostic(JSON.stringify({changed,texelBytes:before.texelBytes}));
    assert.ok(changed <= 100,changed+' pixels changed');
    for (const list of [problems,plain.problems]) assert.deepEqual(list,[]);
  });
}

test('the header turns surface maps on with PBR only, and bad requests are refused',async t => {
  const {page,problems} = await open(t,'webgl2',1440,900);
  const press = async (name, query) => {
    await page.getByRole('button',{name}).click();
    await page.waitForURL('**/index.html'+query);
    await page.waitForFunction(() => window.diagnostic?.asleep,null,{timeout:15000});
  };
  assert.equal(await page.locator('#surfaces').isVisible(),false);
  await press('PBR shading','?renderer=webgl2&shading=pbr');
  const plain = await page.screenshot();
  await press('Surfaces on','?renderer=webgl2&shading=pbr&surfaces=1');
  assert.ok(!(await page.screenshot()).equals(plain));
  await press('Shadows on','?renderer=webgl2&shading=pbr&shadows=1&surfaces=1');
  for (const [backend,other,name] of [['webgl2','webgpu','WebGPU'],['webgpu','webgl2','WebGL 2']]) {
    writeFileSync(new URL('surfaces-chase-'+backend+'.png',captures),await page.screenshot());
    await advance(page,views.contact);
    writeFileSync(new URL('surfaces-contact-'+backend+'.png',captures),await page.screenshot());
    await press('Use '+name,'?renderer='+other+'&shading=pbr&shadows=1&surfaces=1');
  }
  await press('Shadows off','?renderer=webgl2&shading=pbr&surfaces=1');
  await press('Surfaces off','?renderer=webgl2&shading=pbr');
  await press('Surfaces on','?renderer=webgl2&shading=pbr&surfaces=1');
  await press('Flat shading','?renderer=webgl2');
  assert.deepEqual(problems,[]);
  assert.deepEqual(await refused(t,'?surfaces=1'),{message:'Surface maps need PBR shading',contexts:[]});
  assert.deepEqual(await refused(t,'?shading=pbr&surfaces=2'),{message:'Unknown surface mode',contexts:[]});
});
