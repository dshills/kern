// The opt-in of ambient openness and its WebGL 2 state, without a browser.
// Pixels are in direct-openness.browser.mjs.
import test from 'node:test';
import assert from 'node:assert/strict';
import {directFrame} from '../../examples/web-graphics/direct/frame.mjs';
import {createRenderer} from '../../examples/web-graphics/direct/webgl2.mjs';
import {SceneRegistry} from '../../examples/web-graphics/scene-protocol.mjs';
import {camera, floats, frame, material, record, triangle, words} from './protocol-fixtures.mjs';

const uvTriangle = (id, op = 13) => record(op,id,words(3,3),floats(...[[0,0],[1,0],[0,1]].flatMap(([x,y],i) =>
  [x,y,0, 0,0,1, i/2,.5, ...op === 14 ? [1,0,0,1] : []])),words(0,1,2));
const mesh = (id, geometry) => record(4,id,words(0,geometry,3));

function scene(...records) {
  const registry = new SceneRegistry();
  const step = (...more) => registry.stage(frame(...more)).commit();
  step(camera,material,record(7,6,floats(1,1,1,1)),record(8,7,floats(1,1,1,1,0,0,-1)),...records);
  return {step,read:options => directFrame(registry,64,64,'webgl2',options)};
}

// Follows the state that decides what each draw reads.
function context() {
  const live = new Set(), sources = [], draws = [];
  let program, array, buffer;
  const gl = new Proxy({},{get(_,name) {
    if (/^[A-Z_0-9]+$/.test(name)) return name;
    return (...args) => {
      if (name.startsWith('create')) { const made = {name,sources:[],set:new Map(),pointers:new Map()}; live.add(made); return made; }
      if (name.startsWith('delete') && args[0]) assert(live.delete(args[0]),'Deleted twice');
      if (name === 'shaderSource') { args[0].source = args[1]; sources.push(args[1]); }
      if (name === 'attachShader') args[0].sources.push(args[1].source);
      if (name === 'useProgram') program = args[0];
      if (name === 'bindVertexArray') array = args[0];
      if (name === 'bindBuffer' && args[0] === 'ARRAY_BUFFER') buffer = args[1];
      if (name === 'vertexAttribPointer') array.pointers.set(args[0],{buffer,size:args[1],stride:args[4],offset:args[5]});
      if (name === 'disableVertexAttribArray') array.pointers.delete(args[0]);
      if (name === 'getUniformLocation') return {owner:args[0],name:args[1]};
      if (name.startsWith('uniform')) {
        assert.equal(args[0]?.owner,program,'A uniform of another program');
        program.set.set(args[0].name,args.at(-1));
      }
      if (name === 'drawElementsInstanced') {
        draws.push({program,open:program.sources[0].includes('vertexOpenness'),openness:array.pointers.get(6),vertices:array.pointers.get(0).buffer});
      }
      return {getError:0,isContextLost:false,getProgramParameter:true,checkFramebufferStatus:'FRAMEBUFFER_COMPLETE',getParameter:8192}[name];
    };
  }});
  return {gl,live,sources,take:() => draws.splice(0),
    open:() => createRenderer(Object.assign(new EventTarget(),{getContext:() => gl}))};
}

test('a frame asks for openness, and a default frame does not mention it', () => {
  const {read} = scene(uvTriangle(2),mesh(4,2));
  for (const options of [undefined,{},{openness:false},{shading:'pbr',toneMapping:'neutral'}]) assert.ok(!('openness' in read(options)));
  assert.deepEqual(read({openness:false}),read());
  assert.deepEqual(read({openness:true}),{...read(),openness:true});
  for (const openness of [1,0,null,'x',{}]) assert.throws(() => read({openness}),/openness option is true or false/);
});

test('WebGL 2 reads openness from coordinates and keeps the shader of other meshes', async () => {
  const gpu = context(), renderer = await gpu.open();
  const {read} = scene(triangle,uvTriangle(20),uvTriangle(21,14),mesh(4,2),mesh(40,20),mesh(41,2),mesh(42,21));
  for (const shading of ['diffuse','pbr']) for (const toneMapping of ['none','neutral']) for (const shadow of [undefined,true,{softness:.2}]) {
    const options = {shading,toneMapping,shadow};
    renderer.draw(read(options));
    const plain = gpu.take().slice(-4), before = gpu.sources.length;
    assert.ok(plain.every(d => !d.open && d.program === plain[0].program));
    renderer.draw(read({...options,openness:true}));
    const open = gpu.take().slice(-4);
    assert.deepEqual(open.map(d => d.open),[false,true,false,true]);
    assert.equal(gpu.sources.length,before+2,'One new program');
    assert.ok(open[0].program === plain[0].program && open[2].program === plain[0].program);
    for (const [at,stride] of [[1,32],[3,48]]) {
      const {openness,vertices} = open[at];
      assert.deepEqual({...openness,buffer:undefined},{buffer:undefined,size:1,stride,offset:24});
      assert.equal(openness.buffer,vertices);
    }
    // Uniforms belong to one program, so both need the whole frame.
    const [a,b] = [open[0].program.set,open[1].program.set];
    assert.deepEqual([...a.keys()].sort(),[...b.keys()].sort());
    for (const name of a.keys()) assert.deepEqual(a.get(name),b.get(name),name);
    renderer.draw(read(options));
    assert.ok(gpu.take().slice(-4).every(d => d.program === plain[0].program));
    renderer.draw(read({...options,openness:true}));
    gpu.take();
    assert.equal(gpu.sources.length,before+2,'Compiled again');
  }
  renderer.dispose();
  assert.equal(gpu.live.size,0);
});

test('WebGL 2 follows geometry that gains, moves and loses its coordinates', async () => {
  const gpu = context(), renderer = await gpu.open(), {step,read} = scene(triangle,mesh(4,2));
  const draw = openness => { renderer.draw(read({openness})); return gpu.take()[0]; };
  assert.ok(!draw(true).open);
  step(uvTriangle(2));
  assert.equal(draw(false).openness,undefined);
  assert.equal(draw(true).openness.stride,32);
  step(uvTriangle(2,14));
  assert.equal(draw(true).openness.stride,48);
  step(triangle);
  const last = draw(true);
  assert.ok(!last.open && last.openness === undefined,'A stale attribute');
  step(record(11,4));
  draw(true); // An empty scene.
  renderer.dispose();
  assert.equal(gpu.live.size,0);
});
