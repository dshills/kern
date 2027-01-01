// CPU recovery contract only. This test host simulates failed presentation.
// No GPU device, cache invalidation or actual device loss is exercised here.
import assert from 'node:assert/strict';
import test from 'node:test';
import {openScene} from '../../examples/web-graphics/scene-session.mjs';
import {directFrame} from '../../examples/web-graphics/direct/frame.mjs';
import {pick} from '../../examples/web-graphics/direct/pick.mjs';
import {golden, paletteProbe} from './palette-probe.mjs';

const viewport = {width:640, height:480};
const hit = {id:12, instance:0xffffffff}, miss = {...hit,id:0};

// Rays through points exclusive to setup and single, respectively.
function probes(snapshot) {
  const {width,height} = viewport;
  const h = snapshot.camera.eye[2]*Math.tan(snapshot.camera.fov/2);
  const ray = (x,y)=>pick(snapshot,width,height,x*height/(width*h),y/h);
  return [ray(1.5,.3),ray(.2,.8)];
}

function start(t, backend, rejectSingle = false) {
  const prepare = snapshot=>directFrame(snapshot,viewport.width,viewport.height,backend,{profile:'PAL1'});
  let calls, prepared, displayed, pending;
  const session = openScene(paletteProbe,{
    profile:'PAL1',
    createExtension(library) {
      calls = t.mock.method(library,'call').mock;
    },
    preflight(candidate) {
      prepared = prepare(candidate);
      if (rejectSingle && displayed) throw Error('Simulated allocation failure');
      return true;
    },
  });
  t.after(()=>session.dispose());
  const steps = ()=>calls.calls.filter(c=>c.arguments[0] === 'scene_step').length;
  // Presentation and input gating belong to this test host, outside openScene.
  function present(frame,submit) {
    pending = displayed = undefined;
    submit(frame);
    const {objects,camera} = session.registry;
    displayed = {objects,camera};
  }
  function queue(ray) {
    if (!displayed) throw Error('Picking suspended');
    pending = probes(displayed)[ray];
    return pending;
  }
  function advance() {
    if (!displayed) throw Error('Stepping suspended');
    const pick = pending;
    pending = undefined;
    return session.step({...viewport,pick});
  }
  const setup = session.step(viewport);
  setup.commit();
  present(prepared,()=>{});
  const shown = displayed;
  assert.deepEqual(queue(0),hit);
  const first = prepared;
  const rows = first.draws[0].palette.rows.slice();
  function checkSetup() {
    assert.deepEqual(first.draws[0].palette.rows,rows);
    assert.deepEqual(probes(shown),[hit,miss]);
    assert.equal(shown.objects.get(11),first.draws[0].palette);
  }
  return {session,prepare,steps,advance,first,checkSetup,present,queue,
    get prepared() { return prepared; }, get pending() { return pending; }};
}

for (const backend of ['webgpu','webgl2']) {
  for (const stale of [false,true]) {
    test(backend+' PAL1 '+(stale?'stale commit':'failed preparation')+' retains setup and stops Wasm',t=>{
      const host = start(t,backend,!stale);
      const {session,first} = host, {registry} = session;
      const original = registry.objects;
      let failure;
      if (stale) {
        const next = host.advance();
        // A competing publication adds a part without changing either pose.
        registry.stage(golden('share')).commit();
        const winner = registry.objects;
        assert.throws(()=>next.commit(),error=>{
          failure = error;
          return error.offset === 0 && /Stale scene transaction/.test(error.message);
        });
        assert.equal(registry.objects,winner);
        assert.throws(()=>next.commit(),error=>error === failure);
      } else {
        assert.throws(host.advance,error=>{
          failure = error;
          return error.message === 'Simulated allocation failure';
        });
        assert.equal(registry.objects,original);
      }
      assert.equal(failure.code,'FRAME');
      assert.throws(host.advance,error=>error === failure);
      assert.notEqual(host.prepared.draws[0].palette.revision,first.draws[0].palette.revision);
      host.checkSetup();
      const redraw = host.prepare(registry);
      assert.equal(redraw.draws[0].palette,first.draws[0].palette);
      assert.equal(redraw.draws[1].palette,first.draws[1].palette);
      if (stale) assert.equal(redraw.draws[2].palette,first.draws[0].palette);
      assert.deepEqual(probes(registry),[hit,miss]);
      assert.equal(host.steps(),2);
    });
  }

  test(backend+' PAL1 simulated loss after commit rebuilds single before picking resumes',t=>{
    const host = start(t,backend);
    const {session,first} = host, {registry} = session;
    const next = host.advance();
    const [a,b] = host.prepared.draws;
    assert.notEqual(a.palette.revision,first.draws[0].palette.revision);
    assert.equal(b.palette,first.draws[1].palette);
    assert.deepEqual(probes(registry),[hit,miss]);
    assert.deepEqual(probes(next.candidate),[miss,hit]);
    next.commit();

    // Simulate losing the submission. Keep the old frame alive, but discard
    // queued input and withhold the new pick snapshot until redraw succeeds.
    assert.deepEqual(host.queue(0),hit);
    assert.throws(()=>host.present(host.prepared,()=>{ throw Error('Simulated loss'); }),/Simulated loss/);
    assert.equal(host.pending,undefined);
    assert.throws(()=>host.queue(1),/Picking suspended/);
    assert.throws(host.advance,/Stepping suspended/);
    host.checkSetup();
    assert.equal(registry.objects.get(11),a.palette);
    const redraw = host.prepare(registry);
    assert.notEqual(redraw,host.prepared);
    const [left,right] = redraw.draws;
    assert.equal(left.palette,a.palette);
    assert.equal(right.palette,b.palette);
    assert.equal(left.skin,right.skin);
    assert.equal(left.geometry,right.geometry);
    host.present(redraw,frame=>assert.equal(frame.draws[0].palette,a.palette));
    assert.deepEqual(host.queue(0),miss);
    assert.deepEqual(host.queue(1),hit);
    host.checkSetup();
    assert.equal(host.steps(),2);
    // The probe traps unless the resumed step receives leaf 12, uninstanced.
    host.advance().commit();
    assert.equal(host.steps(),3);
    host.checkSetup();
  });
}
