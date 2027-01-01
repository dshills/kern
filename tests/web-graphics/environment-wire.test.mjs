// Environment lighting (op 17) as compiled Kern writes it, read straight from
// the wasm exports so that no host code can hide a writer bug. The expected
// bytes and directions follow PROTOCOL.md and never come from Kern.
import test from 'node:test';
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {mkdtempSync, readFileSync, rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {fileURLToPath} from 'node:url';
import {record, frame, words, floats} from './protocol-fixtures.mjs';

const cwd = fileURLToPath(new URL('../../', import.meta.url));
const MAX = {width: 256, height: 128}, LARGEST = 16 + 28 + 12*256*128;
const NONE = 0xffffffff, GUARD = 0xa5;

// ---- Oracle ----

// The direction toward the light at a texel center, as PROTOCOL.md states it.
function direction(column, row, {width, height}) {
  const a = 2*Math.PI*((column + .5)/width - .5), b = Math.PI*(.5 - (row + .5)/height);
  return [Math.cos(b)*Math.cos(a), Math.sin(b), Math.cos(b)*Math.sin(a)];
}
// Radiance steps are far coarser than any error in a sine. Insist on that, so
// exact bytes do not depend on which library computed it.
function sky([x, y, z]) {
  const glow = .6*y + .8*z;
  assert.ok(Math.abs(glow - .95) > 1e-9, 'Texel on the edge of the sun');
  return [x, y, z].map(d => {
    const level = (1 + d)*32768 + .5;
    assert.ok(Math.abs(level - Math.round(level)) > 1e-9, 'Component on a rounding tie');
    return Math.floor(level)/32768 * (glow > .95 ? 16384 : 1);
  });
}
const turn = ([x, y, z]) => [-z, y, x];
function texels(size, map = d => d) {
  return Array.from({length: size.width*size.height}, (_, i) =>
    sky(map(direction(i % size.width, Math.floor(i/size.width), size))));
}
const environment = (id, {width, height}, pixels) =>
  record(17, id, words(width, height, 1), floats(...pixels.flat()));

const small = {width: 16, height: 8};
const plain = texels(small), turned = texels(small, turn), large = texels(MAX);
const frames = [
  frame(record(9, 1, floats(0,0,5, 0,0,0, 1,.125,256)), environment(5, small, plain)),
  frame(environment(5, small, turned)),
  frame(record(11, 5)),
  frame(environment(6, MAX, large)),
  frame(record(11, 6)),
  frame(),
];

test('the oracle puts known directions at known texels', () => {
  const at = (pixels, column, row) => pixels[row*16 + column];
  const lit = pixels => pixels.flatMap((p, i) => Math.max(...p) > 2 ? [[i % 16, i >> 4]] : []);
  // The sun is 37 degrees up, in the third row. +Z is at u = 3/4, +X at 1/2.
  assert.deepEqual(lit(plain), [[11,2], [12,2]]);
  assert.deepEqual(lit(turned), [[7,2], [8,2]]);
  // A quarter turn is four of the sixteen columns, and wraps.
  plain.forEach((_, i) => assert.deepEqual(at(turned, i % 16, i >> 4), at(plain, (i + 4) % 16, i >> 4)));
  for (let column = 0; column < 16; column++) {
    assert.ok(at(plain, column, 0)[1] > 1.98 && at(plain, column, 7)[1] < .02, 'north first');
  }
  assert.ok(at(plain, 8, 4)[0] > 1.96 && at(plain, 0, 4)[0] < .04, '+X at the center, -X at the seam');
  assert.ok(at(plain, 12, 4)[2] > 1.96 && at(plain, 4, 4)[2] < .04, '+Z right of center');
  assert.equal(new Set(plain.map(String)).size, 128, 'no two texels agree');
  assert.equal(frames[3].length, LARGEST);
});

// ---- Raw exports ----

function open(module, target) {
  const {exports: e} = new WebAssembly.Instance(module, {env: {kern_trap(...args) {
    throw Error('Unexpected Kern trap ' + args);
  }}});
  const word = target === 'wasm32' ? Number : BigInt;
  assert.equal(e.scene_output_bytes(), LARGEST);
  const stateBytes = e.scene_state_bytes();
  const outputAt = 96 + Math.ceil(stateBytes/16)*16;
  // Zeroed state, input and output, then a guard past the output.
  const pages = Math.ceil((outputAt + LARGEST + 64)/65536);
  const ptr = Number(e.memory.grow(word(pages)))*65536;
  const {buffer} = e.memory;
  const input = new DataView(buffer, ptr, 80);
  const state = new DataView(buffer, ptr + 96, stateBytes);
  const output = new Uint8Array(buffer, ptr + outputAt, LARGEST + 64);
  return {
    // Returns the result and every output byte, guard included.
    step(tick, capacity = LARGEST) {
      input.setUint32(0, 1, true);
      input.setUint32(4, tick, true);
      input.setUint32(8, tick ? 0 : 1, true); // setup
      input.setUint32(16, 960, true);
      input.setUint32(20, 540, true);
      input.setUint32(36, NONE, true);
      input.setFloat32(48, 5, true); // eye z
      output.fill(GUARD);
      const result = e.scene_step(word(ptr + 96), word(ptr), word(ptr + outputAt), capacity);
      assert.equal(e.memory.buffer, buffer, 'memory grew during a step');
      return {result, output};
    },
    // The fields before the pixels: one environment call of the test's choice.
    probe(mode, {width, height}, {count = width*height, at = NONE, bits = 0} = {}) {
      [mode, width, height, count, at, bits].forEach((x, i) => state.setUint32(4*i, x, true));
    },
  };
}
const untouched = (bytes, from, name) => {
  const i = bytes.subarray(from).findIndex(b => b !== GUARD);
  assert.equal(i, -1, `${name}: wrote output byte ${from + i}`);
};
function expectFrame({result, output}, expected, name) {
  assert.equal(result, expected.length, `${name}: length`);
  // A full diff of the largest frame would be unreadable.
  const i = expected.findIndex((b, i) => b !== output[i]);
  assert.equal(i, -1, `${name}: output byte ${i} is ${output[i]}, not ${expected[i]}`);
  untouched(output, expected.length, name);
}

function verifySession(module, target) {
  const scene = open(module, target);
  for (const [tick, expected] of frames.entries()) expectFrame(scene.step(tick), expected, 'frame ' + tick);
}

function verifyValues(module, target) {
  const scene = open(module, target), last = 3*256*128 - 1;
  const bad = {
    'quiet NaN': 0x7fc00000, 'negative NaN': 0xffc00000, 'signaling NaN': 0x7f800001,
    '+Infinity': 0x7f800000, '-Infinity': 0xff800000, 'largest f32': 0x7f7fffff,
    'next above 65504': 0x477fe001, 'smallest negative': 0x80000001,
  };
  for (const [name, bits] of Object.entries(bad)) {
    // Every channel of the first and the last texel. At the last one, all the
    // other 98,303 components are good and must still not be written.
    for (const at of [0, 1, 2, last - 2, last - 1, last]) {
      const label = `${name} in component ${at}`;
      scene.probe(1, MAX, {at, bits});
      const {result, output} = scene.step(1);
      assert.equal(result, -3, label);
      untouched(output, 0, label);
    }
    scene.probe(2, MAX, {at: last, bits});
    expectFrame(scene.step(1), frame(record(11, 41)), name + ', then a removal');
  }
  // The edges of the range survive bit for bit, in the last component too.
  for (const bits of [0x477fe000, 0x00000001, 0x80000000, 0x00000000]) {
    scene.probe(1, MAX, {at: last, bits});
    const expected = frame(environment(40, MAX, large));
    expected.writeUInt32LE(bits, LARGEST - 4);
    expectFrame(scene.step(1), expected, 'accepted 0x' + bits.toString(16));
  }
}

function verifySizes(module, target) {
  const scene = open(module, target), full = 256*128;
  const cases = [
    ['one texel short', MAX, full - 1],
    ['one texel long', MAX, full + 1],
    ['no texels', MAX, 0],
    ['one row past the limit', {width: 258, height: 129}],
    ['tall', {width: 128, height: 256}],
    ['square', {width: 128, height: 128}],
    ['one column short', {width: 255, height: 128}],
    ['one column long', {width: 257, height: 128}],
    ['twice the height wraps to zero', {width: 0, height: 0x80000000}, 0],
    ['twice the height wraps to two', {width: 2, height: 0x80000001}, 2],
  ];
  for (const [name, size, count] of cases) {
    scene.probe(1, size, {count});
    const {result, output} = scene.step(1);
    assert.equal(result, -3, name);
    untouched(output, 0, name);
    scene.probe(2, size, {count});
    expectFrame(scene.step(1), frame(record(11, 41)), name + ', then a removal');
  }
  // The largest map needs the whole output. One word less writes none of it.
  scene.probe(1, MAX);
  const {result, output} = scene.step(1, LARGEST - 4);
  assert.equal(result, -1);
  untouched(output, 0, 'one word too small');
  expectFrame(scene.step(1), frame(environment(40, MAX, large)), 'exact fit');
}

// Node 22 has an older memory64 proposal, which cannot run Kern modules.
const memory64 = WebAssembly.validate(Uint8Array.of(0,97,115,109, 1,0,0,0, 4,4,1,0x70,4,1, 5,3,1,4,1));

test('Kern writes environment lighting to the wire', async t => {
  const dir = mkdtempSync(join(tmpdir(), 'kern-environment-wire-'));
  t.after(() => rmSync(dir, {recursive: true, force: true}));
  const kern = process.env.KERN || join(dir, 'kern');
  if (!process.env.KERN) execFileSync('go', ['build', '-o', kern, './cmd/kern'], {cwd, stdio: 'inherit'});
  for (const target of ['wasm32', 'wasm64']) {
    const skip = target === 'wasm64' && !memory64 && !process.env.KERN_REQUIRE_WASM64 && 'This Node lacks the finished memory64 proposal';
    for (const level of ['debug', 'release']) {
      await t.test(`${target} ${level}`, {skip}, async t => {
        const out = join(dir, `${target}-${level}.wasm`);
        execFileSync(kern, ['build', '--target=' + target, '--opt=' + level,
          '-o', out, 'tests/web-graphics/environment-wire/main.kern'], {cwd, stdio: 'inherit'});
        const module = new WebAssembly.Module(readFileSync(out));
        await t.test('layout, directions, replacement and removal', () => verifySession(module, target));
        await t.test('radiance outside the range', () => verifyValues(module, target));
        await t.test('wrong and largest dimensions', () => verifySizes(module, target));
      });
    }
  }
});
