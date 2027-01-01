// The raw WebGL 2 diagnostic in Chrome, from its offline file. Build first:
// node examples/web-graphics/orbital/diagnostic/build.mjs
import test, {before, after} from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync, writeFileSync, mkdirSync} from 'node:fs';
import {openScene} from '../../../examples/web-graphics/scene-session.mjs';
import {openChrome} from '../../../examples/web-graphics/test/launch.mjs';
import {createOracle, compare} from './diagnostic-oracle.mjs';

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

// Count at the WebGL prototype, so the renderer cannot misreport its work.
function instrument() {
  const calls = window.calls = {draws:0,instances:0,triangles:0,uploads:0,bytes:0,buffers:0};
  const gl = WebGL2RenderingContext.prototype;
  function watch(name, note) {
    const original = gl[name];
    gl[name] = function(...args) { note(...args); return original.apply(this,args); };
  }
  watch('drawElementsInstanced',(mode,count,type,offset,instances) => {
    calls.draws++;
    calls.instances += instances;
    calls.triangles += count/3*instances;
  });
  for (const name of ['drawElements','drawArrays','drawArraysInstanced','drawRangeElements']) watch(name,() => { calls.draws++; });
  watch('bufferData',(target,data) => { calls.uploads++; calls.bytes += data.byteLength; });
  watch('bufferSubData',(target,offset,data) => { calls.uploads++; calls.bytes += data.byteLength; });
  watch('createBuffer',() => { calls.buffers++; });
}

// Point samples can be compared exactly. Release pages keep antialiasing.
function pointSample() {
  const original = HTMLCanvasElement.prototype.getContext;
  HTMLCanvasElement.prototype.getContext = function(type, options) {
    return original.call(this,type,{...options,antialias:false});
  };
}

async function open(t, width, height, ...scripts) {
  const page = await browser.newPage({viewport:{width,height}});
  const problems = [];
  page.on('pageerror',e => problems.push(e.message));
  page.on('console',m => { if (['error','warning'].includes(m.type())) problems.push(m.text()); });
  page.on('request',r => { if (!/^(file|data|blob):/.test(r.url())) problems.push(r.url()); });
  t.after(async () => { await page.close(); });
  for (const script of [instrument,...scripts]) await page.addInitScript(script);
  await page.goto(new URL('index.html',dist).href);
  await page.waitForFunction(() => window.diagnostic?.asleep || !document.querySelector('#failure').hidden,null,{timeout:15000});
  assert.equal(await page.textContent('#failure'),'');
  return {page,problems};
}

// Step and read in one task, before the browser may discard the image.
async function advance(page, steps) {
  const {data,summary} = await page.evaluate(steps => {
    let summary;
    for (const [delta,controls] of steps) summary = diagnostic.advance(delta,controls);
    const {gl} = diagnostic.renderer, {drawingBufferWidth:w,drawingBufferHeight:h} = gl;
    const pixels = new Uint8Array(w*h*4);
    gl.readPixels(0,0,w,h,gl.RGBA,gl.UNSIGNED_BYTE,pixels);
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
function mirror(width, height) {
  const session = openScene(wasm,{profile:'ORB1'}), oracle = createOracle(width,height);
  const step = (delta,controls) => {
    const staged = session.step({width,height,delta,controls});
    oracle.apply(staged.records);
    staged.commit();
    return staged.records;
  };
  return {session,oracle,step,setup:step(0)};
}

for (const [width,height] of [[640,400],[300,480]]) test('silhouettes, depth and shading match the host scene at '+width+'x'+height,async t => {
  const {page,problems} = await open(t,width,height,pointSample);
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

test('the comparison notices a missing depth test',async t => {
  const {page} = await open(t,640,400,pointSample,() => {
    const gl = WebGL2RenderingContext.prototype, enable = gl.enable;
    gl.enable = function(flag) { if (flag !== this.DEPTH_TEST) enable.call(this,flag); };
  });
  const {session,oracle,step} = mirror(640,400);
  const {pixels} = await advance(page,views.chase);
  for (const args of views.chase) step(...args);
  const r = compare(oracle.render(),pixels);
  assert.ok(r.shade > .05*r.covered,JSON.stringify(r));
  oracle.dispose();
  session.dispose();
});

test('draws every node once per frame from buffers uploaded once',async t => {
  const {page,problems} = await open(t,640,400);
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
  const before = await page.evaluate(() => ({...calls}));
  assert.equal(before.bytes,bytes);
  assert.equal(before.uploads,buffers);
  assert.equal(before.buffers,buffers);
  const steps = [command(3),...burn(0,60),command(7),...burn(32|4,19)];
  const {summary} = await advance(page,steps);
  assert.ok(summary.ticks > 200);
  const now = await page.evaluate(() => ({...calls,reported:diagnostic.stats}));
  for (const key of Object.keys(expected)) assert.equal(now[key]-before[key],steps.length*expected[key],key);
  for (const key of ['uploads','bytes','buffers']) assert.equal(now[key],before[key],key);
  assert.deepEqual(now.reported,expected);
  t.diagnostic(JSON.stringify({...expected,bytes,buffers}));
  assert.deepEqual(problems,[]);
  oracle.dispose();
  session.dispose();
});

test('flies from the keyboard, sleeps when paused and survives context loss',async t => {
  const {page,problems} = await open(t,1000,640);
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
  writeFileSync(new URL('paused.png',captures),paused);

  const first = await advance(page,views.chase);
  await page.evaluate(() => new Promise(done => {
    const {gl} = diagnostic.renderer, extension = gl.getExtension('WEBGL_lose_context');
    gl.canvas.addEventListener('webglcontextlost',() => setTimeout(() => extension.restoreContext()));
    gl.canvas.addEventListener('webglcontextrestored',() => done());
    extension.loseContext();
  }));
  const second = await advance(page,views.chase);
  assert.ok(second.pixels.equals(first.pixels),'the restored image is identical');
  await page.setViewportSize({width:420,height:700});
  await wait(() => diagnostic.renderer.gl.canvas.width === 420);
  await page.getByRole('button',{name:'Scope'}).click();
  await wait(() => diagnostic.session.summary.camera === 1);
  assert.deepEqual(problems,[]);
});

test('the page holds no Three.js and refers to nothing external',() => {
  const html = readFileSync(new URL('index.html',dist),'utf8');
  assert.doesNotMatch(html,/three|https?:|<link|<script src/i);
});
