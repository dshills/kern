// Checks that the coat and the hooves of the walking doe stay together. The
// hoof test shows that the soles are still. This one follows the skin from
// mid cannon to sole through the whole walk, swing included, because a hoof
// can be perfectly still and have come off the leg.
//
//     node --test tests/skeletal-animation/attachment/attachment.test.mjs
//
// Needs Go, Node, clang and wasm-ld. KERN names the compiler to test instead
// of one built from this checkout.
import test from 'node:test';
import assert from 'node:assert/strict';
import {execFileSync, spawnSync} from 'node:child_process';
import {cpSync, mkdtempSync, readFileSync, rmSync, writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join, resolve} from 'node:path';
import {openLibrary} from '../../../examples/wasm64/host.mjs';

const here = import.meta.dirname, root = resolve(here, '../../..');
const dir = mkdtempSync(join(tmpdir(), 'kern-attachment-'));
process.on('exit', () => rmSync(dir, {recursive: true, force: true}));
for (const name of ['anatomy', 'binding', 'gait']) {
  cpSync(join(root, 'examples/web-graphics/wildlife', name), join(dir, name), {recursive: true});
}
cpSync(join(here, 'bridge.kern'), join(dir, 'bridge.kern'));
for (const file of ['native.kern', 'wasm.kern']) cpSync(join(here, '../hoof', file), join(dir, file));
writeFileSync(join(dir, 'kern.mod'), '{"entry":["native.kern","bridge.kern"],"caps":{"hoofcheck":["ffi","unsafe"]}}\n');
const env = {...process.env, KERN_ROOT: root}, kern = process.env.KERN || join(dir, 'kern');
if (!process.env.KERN) execFileSync('go', ['build', '-o', kern, './cmd/kern'], {cwd: root, stdio: 'inherit'});
const build = (...args) => execFileSync(kern, ['build', '--opt=release', ...args, 'bridge.kern'], {cwd: dir, env, stdio: 'inherit'});

const REQUEST = 4, FIRST = 8, VERTICES = 1652, REPLY = FIRST + 5 * VERTICES;
const REAL = 0, TORN = 1, BIND = 2; // modes of bridge.kern

// Each runner takes requests of [ground, grade, time, mode].
function native() {
  build('-o', 'native', 'native.kern');
  return requests => {
    const input = Buffer.from(Float64Array.from(requests.flat()).buffer), replies = [];
    // In pieces, to stay below the largest buffer of Node.
    for (let at = 0; at < input.length; at += 2000 * REQUEST * 8) {
      const {status, stdout, stderr} = spawnSync(join(dir, 'native'), {input: input.subarray(at, at + 2000 * REQUEST * 8), maxBuffer: 1 << 30, env});
      assert.equal(status, 0, String(stderr));
      const all = new Float64Array(new Uint8Array(stdout).buffer);
      for (let i = 0; i < all.length; i += REPLY) replies.push(all.subarray(i, i + REPLY));
    }
    assert.equal(replies.length, requests.length);
    return replies;
  };
}
function wasm() {
  build('--target=wasm32', '--stack-bytes=2097152', '-o', 'legs.wasm', 'wasm.kern');
  const lib = openLibrary(readFileSync(join(dir, 'legs.wasm')), {request_numbers: [], reply_numbers: [], mesh_bytes: [],
    build: ['usize'], run: ['usize', 'usize', 'usize']}, 'wasm32');
  const numbers = (REQUEST + REPLY) * 8, bytes = lib.call('mesh_bytes');
  const request = lib.reserve(numbers + bytes), reply = request + REQUEST * 8, mesh = request + numbers;
  lib.view(mesh, bytes, 8).fill(0);
  lib.call('build', mesh);
  const floats = (at, n) => { const b = lib.view(at, n * 8, 8); return new Float64Array(b.buffer, b.byteOffset, n); };
  return requests => requests.map(r => {
    floats(request, REQUEST).set(r);
    lib.call('run', mesh, request, reply);
    return floats(reply, REPLY).slice();
  });
}
const targets = {native: native(), wasm32: wasm()};

const NAME = {9: 'fore left', 14: 'fore right', 19: 'hind left', 24: 'hind right'};
const at = (r, i) => { const k = FIRST + 5 * i + 2; return [r[k], r[k + 1], r[k + 2]]; };
const sub = (a, b) => a.map((x, k) => x - b[k]), size = v => Math.hypot(...v), far = (r, i, j) => size(sub(at(r, i), at(r, j)));
const bind = targets.native([[0, 0, 0, BIND]])[0];
assert.equal(bind[0], 0);
const legs = [9, 14, 19, 24].map(joint => {
  const ids = part => Array.from({length: VERTICES}, (_, i) => i).filter(i => bind[FIRST + 5 * i] === joint && bind[FIRST + 5 * i + 1] === part);
  return {name: NAME[joint], coat: ids(0), hoof: ids(2)};
});

// The seam: each vertex of the upper hoof, with the coat vertex nearest it.
const seam = legs.flatMap(({name, coat, hoof}) => hoof.filter(i => at(bind, i)[1] > 0.04).map(i => {
  const j = coat.reduce((best, c) => far(bind, i, c) < far(bind, i, best) ? c : best);
  return {name, i, j, offset: far(bind, i, j)};
}));
// Skin down the leg: rings of 24 vertices, and then the pole at the end.
const strips = legs.flatMap(({name, coat}) => coat.slice(0, -25).map((i, k) => ({name, i, j: coat[k + 24], offset: far(bind, i, coat[k + 24])})));
// Each ring of coat, from side to side.
const girths = legs.flatMap(({coat}) => coat.slice(0, -1).flatMap((i, k) => k % 24 < 12 ? [{i, j: coat[k + 12], offset: far(bind, i, coat[k + 12])}] : []));

const courses = {flat: [0, 0], 'ramp 0.08': [0, 0.08], 'ramp 0.3': [0, 0.3], 'ramp -0.3': [0, -0.3], 'hill 0.25': [1, 0.25]};
const period = grade => 1.1 + 0.5 * Math.abs(grade);
const play = (run, [ground, grade], mode, rate) => {
  const replies = run(Array.from({length: Math.ceil((2 * 4.08 * period(grade) + 3) * rate)}, (_, i) => [ground, grade, i / rate, mode]));
  for (const r of replies) assert.equal(r[0], 0, `bridge.kern failed at step ${r[0]}`);
  return replies;
};

// parted is the largest change in distance between the two sides of the seam,
// in mm. Both sides are unmoved relative to each other when it is 0.
function parted(replies) {
  let worst = {mm: 0};
  replies.forEach((r, frame) => { for (const {name, i, j, offset} of seam) {
    const mm = 1000 * Math.abs(far(r, i, j) - offset);
    if (mm > worst.mm) worst = {mm, name, frame};
  } });
  return worst;
}

test('each hoof is set into the coat in the bind pose', t => {
  for (const {name, coat, hoof} of legs) assert.deepEqual([coat.length, hoof.length], [169, 244], name);
  assert.equal(seam.length, 4 * 2 * (1 + 24 + 24));
  // The coat ends inside the hoof, so the two shells overlap in height.
  for (const {coat, hoof} of legs) {
    assert.ok(Math.min(...coat.map(i => at(bind, i)[1])) < Math.max(...hoof.map(i => at(bind, i)[1])) - 0.04);
  }
  t.diagnostic(`largest distance across the seam ${(1000 * Math.max(...seam.map(s => s.offset))).toFixed(1)} mm`);
});

for (const [target, run] of Object.entries(targets)) for (const [course, ground] of Object.entries(courses)) {
  test(`${target}, ${course}: hoof and coat stay together`, t => {
    const replies = play(run, ground, REAL, 120), worst = parted(replies);
    t.diagnostic(`seam moves ${worst.mm.toExponential(2)} mm (${worst.name}, frame ${worst.frame})`);
    assert.ok(worst.mm < 0.01);

    // The skin bends at the fetlock. It must not fold flat or stretch out.
    let least = Infinity, most = 0, girth = Infinity;
    for (const r of replies) for (const {i, j, offset} of strips) {
      const ratio = far(r, i, j) / offset;
      least = Math.min(least, ratio);
      most = Math.max(most, ratio);
    }
    for (const r of replies) for (const {i, j, offset} of girths) girth = Math.min(girth, far(r, i, j) / offset);
    t.diagnostic(`skin down the leg is ${least.toFixed(3)} to ${most.toFixed(3)} of its bind length, and the leg ${girth.toFixed(3)} as thick`);
    assert.ok(least > 0.5 && most < 1.5 && girth > 0.85);
  });
}

test('no vertex of a lower leg jumps', t => {
  const rate = 960;
  for (const [course, ground] of Object.entries(courses)) {
    const replies = play(targets.native, ground, REAL, rate);
    let jump = 0, frame = 0;
    for (let f = 2; f < replies.length; f++) for (let i = 0; i < VERTICES; i += 3) {
      const [a, b, c] = [at(replies[f - 2], i), at(replies[f - 1], i), at(replies[f], i)];
      const change = size(c.map((x, k) => x - 2 * b[k] + a[k])) * rate;
      if (change > jump) { jump = change; frame = f; }
    }
    t.diagnostic(`${course}: largest change ${jump.toFixed(3)} m/s in 1/960 s at ${(frame / rate).toFixed(3)} s`);
    assert.ok(jump < 0.25, course);
  }
});

test('control: a hoof bound to the tip under a pitched pastern is caught', t => {
  const worst = parted(play(targets.native, courses.flat, TORN, 120));
  t.diagnostic(`seam moves ${worst.mm.toFixed(1)} mm`);
  assert.ok(worst.mm > 20);
});

test('native and wasm32 agree to 1e-5 m', () => {
  const [a, b] = Object.values(targets).map(run => play(run, courses['hill 0.25'], REAL, 30));
  a.forEach((r, f) => r.forEach((x, k) => assert.ok(Math.abs(x - b[f][k]) <= 1e-5)));
});
