// Exercise the same application in both widths and optimization modes.
import {test} from 'node:test';
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {mkdtempSync, readFileSync, rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {fileURLToPath} from 'node:url';
import {encodeInput, SceneRegistry} from '../../examples/web-graphics/scene-protocol.mjs';
import {openScene} from '../../examples/web-graphics/scene-session.mjs';
import {writerFrame} from './protocol-fixtures.mjs';

const cwd = fileURLToPath(new URL('../../', import.meta.url));
const size = {width: 960, height: 540};

// Use the raw exports too, so host and writer bugs cannot mask one another.
function verifyWire(module, target) {
  const {exports: e} = new WebAssembly.Instance(module, {env: {kern_trap(...args) {
    throw Error('Unexpected Kern trap ' + args);
  }}});
  const word = target === 'wasm32' ? Number : BigInt;
  assert.equal(e.scene_version(), 1);
  assert.equal(e.scene_state_bytes(), 4);
  const capacity = e.scene_output_bytes() >>> 0;
  assert.equal(capacity, 131072);
  const ptr = Number(e.memory.grow(word(3))) * 65536;
  const state = new DataView(e.memory.buffer, ptr, 4);
  const input = new Uint8Array(e.memory.buffer, ptr + 16, 80);
  const output = new Uint8Array(e.memory.buffer, ptr + 96, capacity);
  const step = cap => e.scene_step(word(ptr), word(ptr+16), word(ptr+96), cap);
  const registry = new SceneRegistry({assets: [1]});
  let seed = 0x1ab4d9f2;
  function random() {
    seed = (Math.imul(seed, 1664525) + 1013904223) >>> 0;
    return seed / 2**32;
  }
  for (let tick = 0; tick < 256; tick++) {
    const pick = tick < 5 ? null : tick === 5 ? {id: 4} :
      [null, {id: 0}, {id: 4}, {id: 5, instance: Math.floor(1024*random())}][Math.floor(4*random())];
    encodeInput(input, {...size, tick, setup: !tick, pick, delta: random(),
      pointer: [2*random()-1, 2*random()-1], resize: random() < .5});
    const saved = input.slice();
    const expected = writerFrame(tick, pick?.id);
    assert.equal(state.getUint32(0, true), tick);
    const n = step(capacity);
    const msg = 'tick ' + tick + ', seed ' + seed;
    assert.equal(n, expected.length, msg);
    assert.deepEqual(input, saved, msg);
    assert.equal(state.getUint32(0, true), tick + 1, msg);
    const actual = output.subarray(0, n);
    assert.ok(expected.equals(actual), 'wire mismatch at ' + msg);
    registry.stage(actual).commit();
  }
  // Probe an unsupported input flag without involving the session wrapper.
  input[8] |= 16;
  assert.equal(step(capacity), -2);
  assert.equal(state.getUint32(0, true), 256);
}

function verifySession(module, target) {
  const {registry, step, dispose} = openScene(module, {target, assets: [1]});
  const lengths = [65928, 72, 65572, 32, 16, 52, 148, 196];
  for (const [tick, length] of lengths.entries()) {
    const txn = step({...size, pick: tick === 5 ? {id: 4} : null});
    assert.equal(txn.bytes, length);
    assert.throws(() => step(size), /pending/);
    if (!tick) assert.equal(registry.objects.size, 0);
    txn.commit();
    if (tick === 2) assert.equal(registry.objects.get(5).matrices[13], 2);
  }
  assert.equal(registry.objects.size, 8);
  assert.equal(registry.objects.has(9), false);
  assert.deepEqual(registry.objects.get(1).transform.translation, [1,2,3]);
  assert.deepEqual(registry.objects.get(3).color, [0,0.5,1]);
  assert.deepEqual([...registry.objects.get(2).indices], [0,1,2]);
  assert.equal(registry.objects.get(2).stride, 12);
  assert.equal(registry.retainedBytes, 156 + 1024*64);
  const prior = registry.objects;
  assert.throws(() => step({...size, pick: {id: 5, instance: 1024}}), /Invalid pick/);
  assert.throws(() => step(size), /Invalid pick/);
  assert.equal(registry.objects, prior);
  dispose();
  dispose();

  const missing = openScene(module, {target});
  assert.throws(() => missing.step(size), /Unknown model asset/);
  assert.throws(() => missing.step(size), /Unknown model asset/);
  assert.equal(missing.registry.objects.size, 0);

  const fresh = openScene(module, {target, assets: [1]});
  const setup = fresh.step(size);
  fresh.dispose();
  assert.throws(() => setup.commit(), /Disposed/);
  assert.throws(() => fresh.step(size), /Disposed/);
}

test('std/scene bytes and state agree with the independent writer', async t => {
  const dir = mkdtempSync(join(tmpdir(), 'kern-scene-'));
  t.after(() => rmSync(dir, {recursive: true, force: true}));
  const kern = process.env.KERN || join(dir, 'kern');
  if (!process.env.KERN) execFileSync('go', ['build', '-o', kern, './cmd/kern'], {cwd});
  for (const target of ['wasm32', 'wasm64']) {
    for (const level of ['debug', 'release']) {
      await t.test(target + ' ' + level, () => {
        const out = join(dir, 'scene.wasm');
        execFileSync(kern, ['build', '--target=' + target, '--opt=' + level,
          '-o', out, 'tests/web-graphics/writer/main.kern'], {cwd, stdio:'inherit'});
        const module = new WebAssembly.Module(readFileSync(out));
        verifyWire(module, target);
        verifySession(module, target);
      });
    }
  }
});
