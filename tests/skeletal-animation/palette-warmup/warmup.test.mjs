// The README has the command and what this does and does not show.
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {mkdtempSync, readFileSync, rmSync} from 'node:fs';
import {createRequire} from 'node:module';
import {tmpdir} from 'node:os';
import {join, resolve} from 'node:path';
import test from 'node:test';
import {warmPalette} from '../../../examples/web-graphics/direct/palette-warmup.mjs';

const root = resolve(import.meta.dirname,'../../..'), examples = join(root,'examples');
const {chromium} = createRequire(join(examples,'web-graphics/package.json'))('playwright');

for (const backend of ['webgpu','webgl2']) {
  test(backend+' warmup prepares one frame with Wildlife layouts, then submits it',async () => {
    const calls = [], gate = Promise.withResolvers();
    let frame;
    const done = warmPalette({backend,draw() { calls.push('draw'); },async prepare(f) {
      calls.push('prepare');
      frame = f;
      return {discard() { calls.push('discard'); },submit() { calls.push('submit'); return gate.promise; }};
    }}).then(() => calls.push('done'));
    await new Promise(setImmediate);
    assert.deepEqual(calls,['prepare','submit']);
    gate.resolve();
    await done;
    assert.deepEqual(calls,['prepare','submit','done']);
    assert.deepEqual(frame.draws.map(d => [d.node.op,d.geometry.stride,d.instances]),[[4,6,1],[5,6,2],[20,6,1]]);
    const {skin,palette} = frame.draws[2];
    assert.deepEqual([skin.jointCount,palette.rows.length],[29,12*29]);
    assert.ok(skin.joints instanceof Uint16Array && skin.weights instanceof Float32Array);
    assert.deepEqual([frame.shading,frame.toneMapping,frame.openness],['diffuse','none',undefined]);
    assert.deepEqual([frame.shadow.size,frame.shadow.softness,frame.shadow.casters],[2048,undefined,undefined]);
  });
}

test('warmup fails closed without a working transaction',async () => {
  let draws = 0;
  const renderer = prepare => ({backend:'webgpu',draw() { draws++; },prepare});
  await assert.rejects(warmPalette(undefined),/transactional/);
  await assert.rejects(warmPalette(renderer(undefined)),/transactional/);
  for (const ticket of [undefined,{},{submit() { draws++; }},{discard() {}}]) {
    await assert.rejects(warmPalette(renderer(async () => ticket)),/Invalid PAL1 preparation/);
  }
  await assert.rejects(warmPalette(renderer(async () => { throw Error('memory'); })),/memory/);
  await assert.rejects(warmPalette(renderer(async () => ({discard() {},async submit() { throw Error('lost'); }}))),/lost/);
  await assert.rejects(warmPalette({...renderer(async () => assert.fail()),backend:'other'}),/Unknown direct renderer/);
  assert.equal(draws,0);
});

// Runs in the page. Draws the first Wildlife frames on a cold renderer and on
// a warmed one, and counts what each had to compile.
async function compare({backend,wasm}) {
  const {createRenderer} = await import('/web-graphics/direct/'+backend+'.mjs');
  const {warmPalette} = await import('/web-graphics/direct/palette-warmup.mjs');
  const {directFrame} = await import('/web-graphics/direct/frame.mjs');
  const {openScene} = await import('/web-graphics/scene-session.mjs');
  const width = 960, height = 540, errors = [], compiled = {}, drawn = {};
  const live = new Map(); // GPU resource to its kind and size
  let device, gl, hardware, stream = 0;
  // A running FNV-1a hash of what WebGPU is told to upload and draw.
  function note(bytes) { for (const x of bytes) stream = Math.imul(stream^x,16777619); }
  const say = (...x) => note(new Uint8Array(new Float64Array(x).buffer));
  const count = (counts,name) => { counts[name] = (counts[name] ?? 0)+1; };
  function hook(type, name, after) {
    const call = type.prototype[name];
    type.prototype[name] = function(...args) {
      const result = call.apply(this,args);
      after(result,args,this);
      return result;
    };
  }
  if (backend === 'webgpu') {
    const request = GPUAdapter.prototype.requestDevice;
    GPUAdapter.prototype.requestDevice = async function(options) {
      if (this.info.isFallbackAdapter) throw Error('Hardware WebGPU required');
      hardware = [this.info.vendor,this.info.architecture].join(' ');
      device = await request.call(this,options);
      device.addEventListener('uncapturederror',e => errors.push(e.error.message));
      return device;
    };
    for (const name of ['createShaderModule','createRenderPipeline','createRenderPipelineAsync']) {
      hook(GPUDevice,name,() => count(compiled,name));
    }
    hook(GPUDevice,'createBuffer',(x,[{size}]) => live.set(x,'buffer '+size));
    hook(GPUDevice,'createTexture',(x,[{size,format}]) => live.set(x,['texture',...size,format].join(' ')));
    for (const type of [GPUBuffer,GPUTexture]) hook(type,'destroy',(_,args,x) => live.delete(x));
    hook(GPUQueue,'writeBuffer',(_,[buffer,at,data,from = 0,length = data.length-from]) => {
      say(buffer.size,at);
      note(new Uint8Array(data.buffer,data.byteOffset+from*data.BYTES_PER_ELEMENT,length*data.BYTES_PER_ELEMENT));
    });
    hook(GPURenderPassEncoder,'setVertexBuffer',(_,[slot,{size}]) => say(slot,size));
    hook(GPURenderPassEncoder,'setBindGroup',(_,[group,,offsets = []]) => say(group,...offsets));
    hook(GPURenderPassEncoder,'drawIndexed',(_,args) => { say(...args); count(drawn,'draws'); });
    hook(GPUCommandEncoder,'beginRenderPass',(_,[{colorAttachments}]) =>
      count(drawn,colorAttachments.length ? 'color passes' : 'shadow passes'));
  } else {
    const GL = WebGL2RenderingContext;
    hook(GL,'linkProgram',() => count(compiled,'linkProgram'));
    hook(GL,'compileShader',() => count(compiled,'compileShader'));
    for (const kind of ['Buffer','Texture','VertexArray','Framebuffer']) {
      hook(GL,'create'+kind,x => live.set(x,kind));
      hook(GL,'delete'+kind,(_,[x]) => live.delete(x));
    }
    hook(GL,'drawElementsInstanced',(_,args,gl) =>
      count(drawn,gl.getParameter(gl.FRAMEBUFFER_BINDING) ? 'shadow draws' : 'color draws'));
  }
  function take(counts) {
    const result = {...counts};
    for (const name in counts) delete counts[name];
    return result;
  }
  const resources = () => [...live.values()].sort();

  async function open() {
    live.clear();
    const canvas = document.createElement('canvas');
    const renderer = await createRenderer(canvas,backend === 'webgpu' ? {profile:'PAL1'} : undefined);
    if (backend === 'webgl2') {
      gl = canvas.getContext('webgl2');
      hardware = gl.getParameter(gl.getExtension('WEBGL_debug_renderer_info')?.UNMASKED_RENDERER_WEBGL ?? gl.RENDERER);
      if (/swiftshader|llvmpipe|software/i.test(hardware)) throw Error('Hardware WebGL 2 required');
    }
    const copy = new OffscreenCanvas(1,1).getContext('2d',{willReadFrequently:true});
    let image;
    function capture() {
      Object.assign(copy.canvas,{width:canvas.width,height:canvas.height});
      copy.drawImage(canvas,0,0);
      image = copy.getImageData(0,0,canvas.width,canvas.height).data;
    }
    async function finish() {
      capture();
      if (gl?.getError()) errors.push('WebGL error');
      const colors = new Set(new Uint32Array(image.buffer));
      const result = {image,stream,colors:colors.size,compiled:take(compiled),drawn:take(drawn),resources:resources()};
      stream = 0;
      return result;
    }
    take(compiled);
    stream = 0;
    return {canvas,renderer,
      async warm() { await warmPalette(renderer); return finish(); },
      async draw(frame) { await (await renderer.prepare(frame)).submit(); return finish(); }};
  }
  async function wildlife(opened) {
    Object.assign(opened.canvas,{width,height});
    const session = openScene(Uint8Array.from(wasm),{profile:'PAL1',preflight:() => true}), results = [];
    for (let tick = 0; tick < 3; tick++) {
      const {camera} = session.registry;
      session.step({width,height,delta:tick ? .1 : 0,eye:camera?.eye,target:camera?.target}).commit();
      results.push(await opened.draw(directFrame(session.registry,width,height,backend,{profile:'PAL1',shadow:true})));
    }
    session.dispose();
    return results;
  }

  const first = await open(), cold = await wildlife(first);
  first.renderer.dispose();
  const second = await open(), wasmApi = globalThis.WebAssembly;
  // The warmup must not need Wasm, nor a canvas in the document.
  delete globalThis.WebAssembly;
  let warmup;
  try { warmup = await second.warm(); }
  finally { globalThis.WebAssembly = wasmApi; }
  const attached = second.canvas.isConnected, warm = await wildlife(second);
  second.renderer.dispose();
  const different = warm.map(({image},i) => image.reduce(([n,most],x,j) => {
    const d = Math.abs(x-cold[i].image[j]);
    return [n+(d > 0),Math.max(most,d)];
  },[0,0]));
  const strip = ({image,...rest}) => rest;
  return {hardware,attached,errors,different,
    warmup:strip(warmup),cold:cold.map(strip),warm:warm.map(strip)};
}

test('Wildlife compiles nothing more after warmup on hardware',{timeout:180000},async t => {
  const dir = mkdtempSync(join(tmpdir(),'kern-palette-warmup-'));
  t.after(() => rmSync(dir,{recursive:true,force:true}));
  const kern = process.env.KERN || join(dir,'kern'), file = join(dir,'scene.wasm');
  if (!process.env.KERN) execFileSync('go',['build','-o',kern,'./cmd/kern'],{cwd:root,stdio:'inherit'});
  execFileSync(kern,['build','--target=wasm32','--opt=release','-o',file,'palette/main.kern'],
    {cwd:join(examples,'web-graphics/wildlife'),env:{...process.env,KERN_ROOT:root},stdio:'inherit'});
  const wasm = [...readFileSync(file)];
  const browser = await chromium.launch({channel:'chrome',chromiumSandbox:true,args:['--disable-updater-scheduler']});
  t.after(() => browser.close());
  t.diagnostic('Chrome '+browser.version());

  for (const backend of ['webgpu','webgl2']) await t.test(backend,async t => {
    const page = await browser.newPage();
    t.after(() => page.close());
    await page.route('https://warmup.test/**',route => {
      const path = new URL(route.request().url()).pathname.slice(1);
      if (!path) return route.fulfill({contentType:'text/html',body:'<!doctype html>'});
      if (!/^(web-graphics\/(direct\/)?|wasm64\/)[a-z0-9-]+\.mjs$/.test(path)) return route.abort();
      return route.fulfill({contentType:'text/javascript',body:readFileSync(join(examples,path))});
    });
    await page.goto('https://warmup.test/');
    const selected = await page.evaluate(async ({backend,wasm})=>{
      const {selectWildlife} = await import('/web-graphics/direct/wildlife-selection.mjs');
      const {palettePlayer} = await import('/web-graphics/direct/palette-player.mjs');
      const choice = await selectWildlife({
        target:'wasm32',rigLow:21319492,rigHigh:0,cpu:new Uint8Array(),palette:Uint8Array.from(wasm),
      },{profile:'PAL1',mode:backend});
      if (!choice.profile) throw choice.reason;
      const player = palettePlayer(choice.bytes,choice.renderer,{shadow:true});
      try {
        const {width,height} = choice.canvas;
        await player.step({width,height});
        await player.step({width,height,delta:1/60});
        return [choice.renderer.backend,player.phase];
      } finally { player.dispose(); }
    },{backend,wasm});
    assert.deepEqual(selected,[backend,'ready']);
    const {cold,warm,warmup,...result} = await page.evaluate(compare,{backend,wasm});
    t.diagnostic(JSON.stringify({...result,warmup:{...warmup,resources:warmup.resources.length},
      coldCompiled:cold.map(r => r.compiled),warmCompiled:warm.map(r => r.compiled),colors:warm.map(r => r.colors)}));
    assert.deepEqual(result.errors,[]);
    assert.equal(result.attached,false);
    // Without this the zeros below would prove nothing.
    assert.ok(Object.values(cold[0].compiled).length,'a cold renderer compiled nothing');
    assert.deepEqual(warmup.compiled,cold[0].compiled);
    assert.deepEqual(warm.map(r => r.compiled),[{},{},{}]);
    // Three meshes in the depth pass, then in the color pass.
    assert.deepEqual(warmup.drawn,backend === 'webgpu' ? {'shadow passes':1,draws:6,'color passes':1}
      : {'shadow draws':3,'color draws':3});
    assert.ok(warmup.colors > 3,'the warmup frame is blank');
    assert.ok(cold.every(r => r.colors > 100),'Wildlife is blank');
    // The synthetic scene leaves no pixel and no GPU resource behind.
    assert.deepEqual(warm.map(r => r.resources),cold.map(r => r.resources));
    assert.deepEqual(warm.map(r => [r.stream,r.drawn]),cold.map(r => [r.stream,r.drawn]));
    // Metal moves a few edge pixels for the same commands. See the README.
    const [few,slightly] = backend === 'webgpu' ? [200,8] : [0,0];
    for (const [n,most] of result.different) assert.ok(n <= few && most <= slightly,n+' values differ by up to '+most);
  });
});
