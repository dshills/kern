import test from 'node:test';
import assert from 'node:assert/strict';
import {palettePlayer} from '../../examples/web-graphics/direct/palette-player.mjs';
import {paletteProbe} from './palette-probe.mjs';

const input = {width:640,height:480};
function device(backend) {
  return {backend, frames:[], disposed:0, discarded:0,
    dispose() { this.disposed++; },
    async prepare(frame) {
      this.frames.push(frame);
      await this.alloc?.();
      return {validate:()=>this.validate?.(), submit:async()=>this.send?.(), discard:()=>this.discarded++};
    }};
}
for (const backend of ['webgpu','webgl2']) {
  test(backend+' serializes preparation, presentation and posed picking', async t=>{
    const gpu = device(backend), player = palettePlayer(paletteProbe,gpu);
    t.after(()=>player.dispose());
    const gate = Promise.withResolvers();
    gpu.send = ()=>gate.promise;
    const setup = player.step(input);
    assert.equal(player.phase,'preparing');
    assert.throws(()=>player.step(input),/suspended/);
    await new Promise(resolve=>setImmediate(resolve));
    assert.equal(player.phase,'submitting');
    assert.throws(()=>player.pick(0,0),/suspended/);
    gate.resolve();
    await setup;
    assert.equal(player.phase,'ready');
    assert.ok(player.pick(0,0));
    gpu.alloc = ()=>{ throw Error('allocation'); };
    await assert.rejects(player.step({...input,pick:{id:12,instance:0xffffffff}}),/allocation/);
    assert.equal(player.phase,'stopped');
    assert.throws(()=>player.step(input),/suspended/);
    assert.throws(()=>player.recover(device(backend)),/Cannot recover/);
  });
  test(backend+' restores committed single after submission loss without stepping',async t=>{
    const gpu = device(backend), player = palettePlayer(paletteProbe,gpu);
    t.after(()=>player.dispose());
    await player.step(input);
    gpu.send = ()=>{ throw Error('lost'); };
    await assert.rejects(player.step({...input,pick:{id:12,instance:0xffffffff}}),/lost/);
    assert.equal(gpu.disposed,1);
    assert.throws(()=>player.pick(0,0),/suspended/);
    assert.throws(()=>player.step(input),/suspended/);
    const other = device(backend);
    await player.recover(other);
    assert.notEqual(gpu.frames[0].draws[0].palette,gpu.frames[1].draws[0].palette);
    assert.equal(other.frames[0].draws[0].palette,gpu.frames[1].draws[0].palette);
    assert.equal(player.phase,'ready');
  });
  test(backend+' invalidation before commit discards the ticket and stops playback',async t=>{
    const gpu = device(backend), player = palettePlayer(paletteProbe,gpu);
    t.after(()=>player.dispose());
    await player.step(input);
    gpu.validate = ()=>{ throw Error('stale'); };
    await assert.rejects(player.step({...input,pick:{id:12}}),/stale/);
    assert.equal(player.phase,'stopped');
    assert.equal(gpu.discarded,1);
    assert.equal(gpu.disposed,1);
    assert.throws(()=>player.recover(device(backend)),/Cannot recover/);
  });
  test(backend+' disposal cancels a pending preparation',async()=>{
    const gpu = device(backend), player = palettePlayer(paletteProbe,gpu);
    const setup = player.step(input);
    player.dispose();
    await assert.rejects(setup,/Disposed/);
    assert.equal(gpu.discarded,1);
    assert.equal(gpu.disposed,1);
    assert.equal(player.phase,'disposed');
  });
}
