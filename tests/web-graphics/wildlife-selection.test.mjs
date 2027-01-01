// Selection between the CPU and PAL1 builds of Wildlife, on the real PAL1 module
// and a stub WebGPU device. Nothing is drawn. Needs clang, wasm-ld and Go, or
// KERN to name a compiler.
import test from 'node:test';
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {mkdtempSync, readFileSync, rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join, resolve} from 'node:path';
import {checkWildlife, openWildlifeRenderer, selectWildlife} from '../../examples/web-graphics/direct/wildlife-selection.mjs';
import {palettePlayer} from '../../examples/web-graphics/direct/palette-player.mjs';
import {directFrame} from '../../examples/web-graphics/direct/frame.mjs';
import {openScene} from '../../examples/web-graphics/scene-session.mjs';

const root = resolve(import.meta.dirname,'../..'), dir = mkdtempSync(join(tmpdir(),'kern-wildlife-selection-'));
test.after(() => rmSync(dir,{recursive:true,force:true}));
const kern = process.env.KERN || join(dir,'kern');
if (!process.env.KERN) execFileSync('go',['build','-o',kern,'./cmd/kern'],{cwd:root,stdio:'inherit'});
const path = join(dir,'palette.wasm');
execFileSync(kern,['build','--target=wasm32','--opt=release','-o',path,'palette/main.kern'],
  {cwd:join(root,'examples/web-graphics/wildlife'),env:{...process.env,KERN_ROOT:root}});
const palette = new Uint8Array(readFileSync(path));

const cpu = Uint8Array.of(0,97,115,109,1,0,0,0); // Selection never looks inside.
const pair = {target:'wasm32',rigLow:21319492,rigHigh:0,cpu,palette};
const size = {width:640,height:480};

// Answers every call the renderer makes. fail(name) may throw for a device call.
function stubGpu(t, fail = () => {}) {
  const log = {canvases:0,submits:0,destroyed:0};
  const object = (fields = {}) => new Proxy(fields,{get:(o,name) => name === 'then' ? undefined : o[name] ?? (() => object())});
  // Alignment sets the stride of every draw in the real CPU staging array.
  const limits = {
    minUniformBufferOffsetAlignment:256, maxTextureDimension2D:8192,
    maxBindGroups:4, maxVertexBuffers:8, maxVertexAttributes:16,
    maxStorageBuffersPerShaderStage:8, maxStorageBuffersInVertexStage:8,
    maxStorageBufferBindingSize:128*1024*1024, maxBufferSize:256*1024*1024,
  };
  const queue = {onSubmittedWorkDone:async () => {},writeBuffer() {},submit() { fail('submit'); log.submits++; }};
  const device = new Proxy({limits,queue,lost:new Promise(() => {}),popErrorScope:async () => null,
    destroy() { log.destroyed++; }},{get:(o,name) => name === 'then' ? undefined : o[name] ?? (({size} = {}) => {
      fail(name);
      return object(Array.isArray(size) ? {width:size[0],height:size[1]} : {});
    })});
  const gpu = {requestAdapter:async () => ({limits,requestDevice:async () => device}),
    getPreferredCanvasFormat:() => 'bgra8unorm'};
  const globals = {navigator:{gpu}};
  for (const name of ['GPUBufferUsage','GPUTextureUsage','GPUShaderStage']) globals[name] = new Proxy({},{get:() => 1});
  for (const [name,value] of Object.entries(globals)) {
    const old = Object.getOwnPropertyDescriptor(globalThis,name);
    Object.defineProperty(globalThis,name,{value,configurable:true,writable:true});
    t.after(() => old ? Object.defineProperty(globalThis,name,old) : delete globalThis[name]);
  }
  log.makeCanvas = () => {
    log.canvases++;
    return Object.assign(new EventTarget(),{width:300,height:150,getContext:type => type === 'webgpu' ? object() : null});
  };
  return log;
}
// Any use of Wasm during a selection is a failure.
async function select(t, ...args) {
  const {Instance, Module} = WebAssembly;
  const spies = [t.mock.method(WebAssembly,'instantiate'),t.mock.method(WebAssembly,'compile')];
  WebAssembly.Instance = function() { assert.fail('Selection started Wasm'); };
  try { return await selectWildlife(...args); }
  finally {
    Object.assign(WebAssembly,{Instance,Module});
    for (const {mock} of spies) { assert.equal(mock.callCount(),0); mock.restore(); }
  }
}

test('without an opt-in the CPU build is chosen and no renderer opens', async t => {
  const gpu = stubGpu(t);
  assert.deepEqual(await select(t,pair,{makeCanvas:gpu.makeCanvas}),{bytes:cpu});
  assert.equal(gpu.canvases,0);
  await assert.rejects(select(t,pair,{profile:'MET1'}),/Unknown Wildlife profile/);
  await assert.rejects(select(t,{...pair,cpu:undefined},{profile:'PAL1'}),/needs its CPU build/);
});

test('a pair that does not match selects the CPU build before opening a renderer', async t => {
  const gpu = stubGpu(t), options = {profile:'PAL1',makeCanvas:gpu.makeCanvas};
  for (const [change,reason] of [[{target:'wasm64'},/wasm32/],[{target:undefined},/wasm32/],
    [{palette:undefined},/matching/],[{rigLow:1},/matching/],[{rigHigh:1},/matching/]]) {
    const choice = await select(t,{...pair,...change},options);
    assert.equal(choice.bytes,cpu);
    assert.equal(choice.profile,undefined);
    assert.match(choice.reason.message,reason);
  }
  assert.equal(gpu.canvases,0);
});

test('failed qualification disposes of the device and selects the CPU build', async t => {
  let armed = true;
  // The warmup frame is the first to encode commands.
  const gpu = stubGpu(t,name => { if (armed && name === 'createCommandEncoder') throw Error('warmup'); });
  const options = {profile:'PAL1',makeCanvas:gpu.makeCanvas};
  const choice = await select(t,pair,options);
  assert.equal(choice.bytes,cpu);
  assert.equal(choice.renderer,undefined);
  assert.match(choice.reason.errors[0].message,/warmup/);
  assert.match(choice.reason.errors[1].message,/WebGL 2/);
  assert.equal(gpu.destroyed,1);
  assert.equal(gpu.canvases,2,'WebGL 2 gets a canvas of its own');
  armed = false;
  assert.match((await select(t,pair,{...options,mode:'webgl2'})).reason.message,/WebGL 2/);
});

test('WebGL 2 requires attribute location 8 for skin weights', async t => {
  stubGpu(t);
  navigator.gpu = undefined;
  const gl = new Proxy({drawingBufferWidth:300,drawingBufferHeight:150},{get(o,name) {
    if (name in o) return o[name];
    if (/^[A-Z_0-9]+$/.test(name)) return name;
    return () => name === 'getParameter' ? 8 : name === 'getError' ? 0 : name === 'isContextLost' ? false : name === 'getProgramParameter' ? true : {};
  }});
  const choice = await select(t,pair,{profile:'PAL1',makeCanvas:() => Object.assign(new EventTarget(),{getContext:() => gl})});
  assert.equal(choice.bytes,cpu);
  assert.match(choice.reason.message,/Insufficient WebGL 2 limits/);
});

test('the PAL1 build plays through the walk, a replay and a recovery', async t => {
  let lose = false;
  const gpu = stubGpu(t,name => { if (lose && name === 'submit') throw Error('lost'); });
  const choice = await select(t,pair,{profile:'PAL1',makeCanvas:gpu.makeCanvas});
  assert.equal(choice.reason,undefined);
  assert.equal(choice.profile,'PAL1');
  assert.equal(choice.bytes,palette);
  assert.ok(choice.canvas);
  assert.equal(gpu.submits,1,'the warmup');
  assert.equal(choice.renderer.draw,undefined);
  const player = palettePlayer(choice.bytes,choice.renderer,{shadow:true});
  t.after(() => player.dispose());
  await player.step(size);
  for (let i = 0; i < 130; i++) await player.step({...size,delta:.1});
  await player.step({...size,pick:{id:30,instance:0xffffffff}});
  assert.equal(gpu.submits,133);
  lose = true;
  await assert.rejects(player.step({...size,delta:.1}),/lost/);
  assert.equal(player.phase,'lost');
  lose = false;
  const next = await openWildlifeRenderer('auto',gpu.makeCanvas);
  assert.notEqual(next.canvas,choice.canvas);
  await player.recover(next.renderer);
  await player.step({...size,delta:.1});
  assert.equal(player.phase,'ready');
});

test('a frame outside the descriptor is rejected before it is prepared', async t => {
  const gpu = stubGpu(t), {renderer} = await openWildlifeRenderer('webgpu',gpu.makeCanvas);
  t.after(() => renderer.dispose());
  const session = openScene(palette,{profile:'PAL1',preflight:() => true});
  t.after(() => session.dispose());
  session.step(size).commit();
  const plan = options => directFrame(session.registry,640,480,'webgpu',{profile:'PAL1',shadow:true,...options});
  const frame = plan(), first = frame.draws.findIndex(d => d.node.op === 20);
  checkWildlife(frame);
  const edit = change => ({...frame,draws:frame.draws.map((d,i) => i === first ? {...d,...change(d)} : d)});
  const part = (name,change) => edit(d => ({[name]:{...d[name],...change}}));
  const ghost = {...frame.draws.find(d => d.node.op === 4)};
  ghost.node = {...ghost.node,parent:1};
  for (const [bad,reason] of [
    [plan({shading:'pbr'}),/shading/], [plan({toneMapping:'neutral'}),/shading/], [plan({openness:true}),/shading/],
    [plan({shadow:false}),/shadow/], [plan({shadow:{softness:.5}}),/shadow/],
    [plan({shadow:{casters:[30]}}),/shadow/], [plan({shadow:[{light:3},{light:4}]}),/shadow/],
    [{...frame,draws:frame.draws.filter((_,i) => i !== first)},/parts/],
    [{...frame,draws:[...frame.draws,frame.draws[first]]},/parts/],
    [{...frame,draws:[...frame.draws,ghost]},/unskinned/],
    [part('geometry',{stride:8}),/vertex layout/],
    [part('node',{id:31}),/part 0/], [part('node',{material:21}),/part 0/], [part('geometry',{id:11}),/part 0/],
    [part('skin',{rigLow:1}),/rig/], [part('palette',{rigHigh:1}),/rig/], [part('palette',{jointCount:28}),/rig/],
  ]) await assert.rejects(renderer.prepare(bad),reason);
  assert.equal(gpu.submits,1,'only the warmup');
});

test('a player with an unqualified mode stops before its first commit', async t => {
  const gpu = stubGpu(t), {renderer, bytes} = await select(t,pair,{profile:'PAL1',makeCanvas:gpu.makeCanvas});
  const player = palettePlayer(bytes,renderer); // No shadow.
  t.after(() => player.dispose());
  await assert.rejects(player.step(size),/shadow/);
  assert.equal(player.phase,'stopped');
  assert.equal(gpu.submits,1);
});
