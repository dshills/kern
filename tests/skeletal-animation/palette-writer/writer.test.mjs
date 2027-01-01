// node --test tests/skeletal-animation/palette-writer/writer.test.mjs
import {test} from 'node:test';
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {mkdtempSync, readFileSync, rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {fileURLToPath} from 'node:url';
import {encodeInput, SceneRegistry} from '../../../examples/web-graphics/scene-protocol.mjs';

const cwd = fileURLToPath(new URL('../../../', import.meta.url));
const frames = ['setup','single','swap','retire','release','share','unshare',
  'lit','lit-pose','lit-parent','lit-map'];
const invalid = ['unused index out of range','weight sum','reversed tie','duplicate joint',
  'nonzero padding','NaN weight','zero key','reflection','NaN translation',
  'translation overflows f32','shear','scale after narrowing','duplicate update',
  'create then update','root actor','zero skin','empty pose','257 joints'];

function verify(module) {
  const {exports: e} = new WebAssembly.Instance(module, {env: {kern_trap(...args) {
    throw Error('Unexpected Kern trap ' + args);
  }}});
  assert.equal(e.scene_version(), 4);
  const ptr = e.memory.grow(1) * 65536;
  const input = new Uint8Array(e.memory.buffer, ptr + 16, 80);
  const output = Buffer.from(e.memory.buffer, ptr + 96, e.scene_output_bytes());
  function step(tick, capacity = output.length, fn = e.scene_step) {
    output.fill(0xa5);
    encodeInput(input, {tick, setup: tick === 0, width: 640, height: 480});
    return fn(ptr, ptr + 16, ptr + 96, capacity);
  }
  const registry = new SceneRegistry({profile:'PAL1'});
  const charges = [6300,6300,6300,3228,0];
  for (const [tick, name] of frames.entries()) {
    const bytes = readFileSync(join(cwd, 'specs/skeletal-animation/palette/golden', name+'.bin'));
    assert.equal(step(tick, bytes.length), bytes.length, name);
    assert.deepEqual(output.subarray(0, bytes.length), bytes, name);
    // The first five outputs form one continuous session, from setup to teardown.
    if (tick < charges.length) {
      registry.stage(output.subarray(0,bytes.length)).commit();
      assert.equal(registry.retainedBytes,charges[tick],name);
    }
    assert.equal(step(tick, bytes.length - 1), -1, name);
    let last = 16;
    for (let off = 16; off < bytes.length; off += bytes.readUInt32LE(off + 4)) last = off;
    assert.ok(output.subarray(last).every(x => x === 0xa5), name + ' partial record');
    assert.ok(output.subarray(0,16).every(x => x === 0xa5), name + ' published header');
  }
  // High-only key, four packed lanes, maximum J and a lower second ID.
  assert.equal(step(30), 16 + 108 + 32 + 48*256 + 3092);
  assert.equal(output.readUInt32LE(16+32), 0xffffffff);
  const lane = 16 + 36 + 2*24;
  assert.deepEqual([0,1,2,3].map(i => output.readUInt16LE(lane+2*i)), [7,2,1,255]);
  assert.deepEqual([0,1,2,3].map(i => output.readFloatLE(lane+8+4*i)), [.5,.25,.125,.125]);
  assert.equal(output.readUInt32LE(16+108+20), 256);
  assert.equal(step(11, 16), 16);
  assert.equal(output.readUInt32LE(4), 4);
  assert.equal(step(11, 16, e.v1_step), 16);
  assert.equal(output.readUInt32LE(4), 1);
  for (const tick of [1,5,6,10]) assert.equal(step(tick, output.length, e.v1_step), -3);
  for (const [i, reason] of invalid.entries()) {
    const tick = 12 + i;
    assert.equal(step(tick), -3, reason);
    assert.ok(output.subarray(0,16).every(x => x === 0xa5), reason);
    const end = tick === 24 ? 3108 : tick === 25 ? 3120 : 16;
    assert.ok(output.subarray(end).every(x => x === 0xa5), reason);
  }
}

test('PAL1 scene writer', async t => {
  const dir = mkdtempSync(join(tmpdir(), 'kern-pal1-'));
  t.after(() => rmSync(dir, {recursive: true, force: true}));
  const kern = process.env.KERN || join(dir, 'kern');
  if (!process.env.KERN) execFileSync('go', ['build', '-o', kern, './cmd/kern'], {cwd});
  for (const level of ['debug','release']) {
    await t.test('wasm32 ' + level, () => {
      const out = join(dir, 'writer.wasm');
      execFileSync(kern, ['build','--target=wasm32','--opt='+level,'-o',out,
        'tests/skeletal-animation/palette-writer/main.kern'], {cwd, stdio:'inherit'});
      verify(new WebAssembly.Module(readFileSync(out)));
    });
  }
});
