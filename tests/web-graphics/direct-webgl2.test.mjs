// Resource lifetime and failures of the direct WebGL 2 backend, on a recording
// context. Pixels need a real browser and are not covered here.
import test from 'node:test';
import assert from 'node:assert/strict';
import {createRenderer} from '../../examples/web-graphics/direct/webgl2.mjs';
import {SceneRegistry} from '../../examples/web-graphics/scene-protocol.mjs';
import {collectDraws, collectLights, identity} from '../../examples/web-graphics/orbital/diagnostic/scene.mjs';
import {camera, floats, frame, material, matrices, record, triangle, words} from './protocol-fixtures.mjs';

function fakeCanvas() {
  const canvas = new EventTarget(), live = new Set(), calls = [];
  const state = {calls,live,lost:false,errors:[],linked:true};
  const special = {
    isContextLost:() => state.lost,
    getError:() => state.errors.shift() ?? 0,
    getProgramParameter:() => state.linked,
    getProgramInfoLog:() => 'bad link',
    getShaderInfoLog:() => '',
    getUniformLocation:(program,name) => name,
  };
  const gl = new Proxy({drawingBufferWidth:640,drawingBufferHeight:480},{get(target, name) {
    if (name in target) return target[name];
    if (/^[A-Z_0-9]+$/.test(name)) return name;
    return (...args) => {
      calls.push([name,...args]);
      if (special[name]) return special[name](...args);
      if (name.startsWith('create')) {
        if (state.refuse === name) return null;
        const object = {name};
        live.add(object);
        return object;
      }
      if (name.startsWith('delete') && args[0]) assert(live.delete(args[0]),'Deleted twice');
    };
  }});
  canvas.getContext = (type, options) => {
    assert.equal(type,'webgl2');
    assert.deepEqual(options,{alpha:false,antialias:true});
    return state.missing ? null : gl;
  };
  return {canvas,state,
    count:name => calls.filter(call => call[0] === name).length,
    uploads:() => calls.filter(([name]) => /^buffer(Sub)?Data$/.test(name)).length,
  };
}

function scene() {
  const registry = new SceneRegistry();
  const step = (...records) => registry.stage(new Uint8Array(frame(...records))).commit();
  step(camera,triangle,material,record(1,1,words(0)),
    record(4,4,words(1,2,3)),record(5,5,words(1,2,3,2),matrices(2,0)),
    record(7,6,floats(1,1,1,1)),record(8,7,floats(1,1,1,1,0,0,-1)));
  return {step,frame:() => ({...collectDraws(registry.objects),...collectLights(registry.objects),
    viewProjection:new Float32Array(identity),eye:[0,0,5],background:[.1,.2,.3]})};
}
const uvTriangle = record(13,2,words(3,3),floats(
  0,0,0, 0,0,1, 0,0, 1,0,0, 0,0,1, 1,0, 0,1,0, 0,0,1, 0,1),words(0,1,2));

test('uploads only what changed and deletes what disappeared', async () => {
  const {canvas,state,count,uploads} = fakeCanvas(), {step,frame} = scene();
  const renderer = await createRenderer(canvas);
  assert.equal(renderer.backend,'webgl2');
  function draw() {
    const before = uploads();
    renderer.draw(frame());
    return uploads()-before;
  }
  assert.equal(draw(),3); // vertices, indices, instances
  const full = state.live.size, errors = count('getError');
  assert.deepEqual(state.calls.findLast(c => c[0] === 'drawElementsInstanced').slice(1),['TRIANGLES',3,'UNSIGNED_INT',0,2]);
  assert.equal(draw(),0);
  step(record(12,5,words(2),matrices(2,1)));
  assert.equal(draw(),1);
  assert.equal(state.calls.findLast(c => /^buffer(Sub)?Data$/.test(c[0]))[0],'bufferSubData');
  assert.equal(count('getError'),errors,'Steady frames must not wait for the GPU process');
  step(record(3,3,floats(0,0,1,1,0)));
  assert.equal(draw(),0);

  // A different stride must repoint both vertex arrays.
  const pointers = count('vertexAttribPointer');
  step(uvTriangle);
  assert.equal(draw(),2);
  assert.equal(count('vertexAttribPointer')-pointers,12);
  assert.equal(state.calls.filter(c => c[0] === 'vertexAttribPointer' && c[1] === 0).at(-1)[5],32);
  assert.equal(state.live.size,full);

  step(record(11,5));
  draw();
  assert.equal(state.live.size,full-2); // a vertex array and its instances
  step(record(11,4),record(11,2));
  draw();
  assert.equal(state.live.size,2); // the program and the identity instance
  renderer.dispose();
  renderer.dispose();
  assert.equal(state.live.size,0);
  assert.throws(() => renderer.draw(frame()),/disposed/);
});

test('failures release everything and stay final', async () => {
  const missing = fakeCanvas();
  missing.state.missing = true;
  await assert.rejects(createRenderer(missing.canvas),/unavailable/);

  const unlinked = fakeCanvas();
  unlinked.state.linked = false;
  await assert.rejects(createRenderer(unlinked.canvas),/bad link/);
  assert.equal(unlinked.state.live.size,0);

  for (const [message,cause] of [
    [/error 0x505/,(state) => state.errors.push(0x505)],
    [/could not create/,(state) => { state.refuse = 'createVertexArray'; }],
    [/Unknown vertex stride 7/,(state,frame) => { frame.draws[0].geometry = {...frame.draws[0].geometry,stride:7}; }],
    [/directional lights/,(state,frame) => { frame.sun = new Float32Array(15); }],
  ]) {
    const {canvas,state} = fakeCanvas(), renderer = await createRenderer(canvas), input = scene().frame();
    cause(state,input);
    assert.throws(() => renderer.draw(input),message);
    assert.equal(state.live.size,0);
    assert.throws(() => renderer.draw(scene().frame()),message);
  }
});

test('a lost context fails the renderer and a new one waits for it', async () => {
  const {canvas,state} = fakeCanvas(), {frame} = scene(), old = await createRenderer(canvas);
  old.draw(frame());
  const event = new Event('webglcontextlost',{cancelable:true});
  state.lost = true;
  canvas.dispatchEvent(event);
  assert(event.defaultPrevented,'Otherwise the browser never restores the context');
  assert.throws(() => old.draw(frame()),/context was lost/);
  let ready = false;
  const next = createRenderer(canvas).then(renderer => { ready = true; return renderer; });
  await new Promise(setImmediate);
  assert(!ready);
  state.lost = false;
  canvas.dispatchEvent(new Event('webglcontextrestored'));
  const renderer = await next;
  renderer.draw(frame());
  assert.throws(() => old.draw(frame()),/context was lost/);
  renderer.dispose();
  assert.equal(state.live.size,0);
});
