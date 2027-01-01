// Checks std/skeleton and std/pose against explicit 4x4 matrices computed
// here, which share no code or formula with the Kern side: rotations come
// from axes and angles, and inverses from elimination. The same requests go
// to native programs and wasm32 libraries, in debug and release.
//
//     node --test tests/skeletal-animation/hierarchy/hierarchy.test.mjs
//
// Needs Go, Node, clang and wasm-ld. KERN names the compiler to test instead
// of one built from this checkout, and Go is then not needed. Either way the
// standard library is the checkout's: a Kern-built compiler reads it through
// KERN_ROOT, and a Go-built one must be built from this checkout.
import test from 'node:test';
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {mkdtempSync, readFileSync, rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join, resolve} from 'node:path';
import {openLibrary} from '../../../examples/wasm64/host.mjs';

const here = import.meta.dirname, root = resolve(here, '../../..');
const dir = mkdtempSync(join(tmpdir(), 'kern-hierarchy-'));
test.after(() => rmSync(dir, {recursive: true, force: true}));
const env = {...process.env, KERN_ROOT: root};
const kern = process.env.KERN || join(dir, 'kern');
if (!process.env.KERN) execFileSync('go', ['build', '-o', kern, './cmd/kern'], {cwd: root, stdio: 'inherit'});

function compile(...args) {
  try { return execFileSync(kern, args, {cwd: here, env, encoding: 'utf8'}); }
  catch (error) { throw Error(`kern ${args.join(' ')}\n${error.stdout}${error.stderr}`, {cause: error}); }
}

// ---- Reference. Matrices are rows; rotations are {axis, angle}. ----

const IDENTITY = [[1,0,0,0], [0,1,0,0], [0,0,1,0], [0,0,0,1]];
const mul = (a, b) => a.map(row => [0,1,2,3].map(c => row.reduce((sum, x, k) => sum + x * b[k][c], 0)));
const apply = (m, p) => m.slice(0, 3).map(r => r[0]*p[0] + r[1]*p[1] + r[2]*p[2] + r[3]);
const unit = v => v.map(x => x / Math.hypot(...v));

// Rodrigues' formula.
function rotation({axis, angle}) {
  const [x, y, z] = unit(axis), c = Math.cos(angle), s = Math.sin(angle), d = 1 - c;
  return [[c + x*x*d, x*y*d - z*s, x*z*d + y*s, 0],
          [y*x*d + z*s, c + y*y*d, y*z*d - x*s, 0],
          [z*x*d - y*s, z*y*d + x*s, c + z*z*d, 0], [0,0,0,1]];
}
const translation = ([x, y, z]) => [[1,0,0,x], [0,1,0,y], [0,0,1,z], [0,0,0,1]];
const matrix = ({move, turn}) => mul(translation(move), rotation(turn));

// Gauss-Jordan elimination with row exchanges.
function inverse(m) {
  const a = m.map((row, i) => [...row, ...IDENTITY[i]]);
  for (let c = 0; c < 4; c++) {
    const best = [0,1,2,3].slice(c).reduce((p, r) => Math.abs(a[r][c]) > Math.abs(a[p][c]) ? r : p, c);
    [a[c], a[best]] = [a[best], a[c]];
    a[c] = a[c].map((x, _, row) => x / row[c]);
    for (let r = 0; r < 4; r++) if (r !== c) { const k = a[r][c]; a[r] = a[r].map((x, i) => x - k * a[c][i]); }
  }
  return a.map(row => row.slice(4));
}

function globals(parents, locals) {
  const world = [];
  locals.forEach((l, j) => world.push(j ? mul(world[parents[j]], matrix(l)) : matrix(l)));
  return world;
}

// The turn from a to b is one rotation. Do part t of it after a.
function between(a, b, t) {
  const A = rotation(a), B = rotation(b), R = mul(B, A[0].map((_, c) => A.map(row => row[c])));
  const twice = [R[2][1] - R[1][2], R[0][2] - R[2][0], R[1][0] - R[0][1]];
  const size = Math.hypot(...twice);
  if (size === 0) return A;
  return mul(rotation({axis: twice, angle: t * Math.atan2(size, R[0][0] + R[1][1] + R[2][2] - 1)}), A);
}

// ---- Requests and replies, as bridge.kern describes them. ----

const GLOBALS = 0, INVERSE = 1, REST = 2, BLEND = 3, MASKED = 4;
const STORAGE = 260, SENTINEL = -12345.5, REQUEST = 5987, REPLY = 3122;

// scale makes a quaternion of another length, or with a negative scale the
// other one for the same rotation.
function numbers({move, turn, scale = 1, raw}) {
  const [x, y, z] = unit(turn.axis), s = Math.sin(turn.angle / 2);
  return [...move, ...(raw ?? [x*s, y*s, z*s, Math.cos(turn.angle / 2)].map(c => c * scale))];
}
function request({op, parents = [], bind = [], from = [], to = [], mask = [], room = STORAGE, factor = 0}) {
  const list = [op, bind.length, from.length, to.length, mask.length, room, factor,
    ...bind.flatMap((l, j) => [parents[j], ...numbers(l)]), ...from.flatMap(numbers), ...to.flatMap(numbers), ...mask];
  assert.ok(list.length <= REQUEST);
  const out = new Float64Array(REQUEST);
  out.set(list);
  return out;
}

function native(opt) {
  const exe = join(dir, `native-${opt}`);
  compile('build', `--opt=${opt}`, '-o', exe, 'native.kern', 'bridge.kern');
  return requests => {
    const input = Buffer.concat(requests.map(r => Buffer.from(r.buffer)));
    const bytes = execFileSync(exe, {input, maxBuffer: 1 << 30});
    assert.equal(bytes.length, requests.length * REPLY * 8);
    const all = new Float64Array(new Uint8Array(bytes).buffer);
    return requests.map((_, i) => all.slice(i * REPLY, (i + 1) * REPLY));
  };
}
function wasm(opt) {
  const file = join(dir, `${opt}.wasm`);
  compile('build', '--target=wasm32', `--opt=${opt}`, '--stack-bytes=524288', '-o', file, 'wasm.kern', 'bridge.kern');
  const lib = openLibrary(readFileSync(file), {request_numbers: [], reply_numbers: [], run: ['usize', 'usize']}, 'wasm32');
  assert.equal(lib.call('request_numbers'), REQUEST);
  assert.equal(lib.call('reply_numbers'), REPLY);
  const base = lib.reserve((REQUEST + REPLY) * 8), reply = base + REQUEST * 8;
  const view = (at, n) => { const b = lib.view(at, n * 8, 8); return new Float64Array(b.buffer, b.byteOffset, n); };
  const size = view(base, 1).buffer.byteLength;
  return requests => requests.map(r => {
    view(base, REQUEST).set(r);
    lib.call('run', base, reply);
    assert.deepEqual(new Uint8Array(view(base, REQUEST).slice().buffer), new Uint8Array(r.buffer), 'input changed');
    assert.equal(view(base, 1).buffer.byteLength, size, 'memory grew');
    return view(reply, REPLY).slice();
  });
}
const targets = [];
for (const opt of ['debug', 'release']) targets.push([`native ${opt}`, native(opt)], [`wasm32 ${opt}`, wasm(opt)]);

const ok = reply => assert.deepEqual([...reply.slice(0, 2)], [0, -1]);
const transform = (reply, j) => {
  const t = reply.slice(2 + 12*j, 14 + 12*j);
  return [0,1,2].map(r => [t[r], t[3 + r], t[6 + r], t[9 + r]]).concat([[0,0,0,1]]);
};
// Back to a matrix by turning the axes, not by the formula in std/linalg.
function posed(reply, j) {
  const [tx, ty, tz, x, y, z, w] = reply.slice(2 + 7*j, 9 + 7*j);
  assert.ok(Math.abs(Math.hypot(x, y, z, w) - 1) < 1e-12, 'unit quaternion');
  const s = Math.hypot(x, y, z);
  return mul(translation([tx, ty, tz]), s ? rotation({axis: [x, y, z], angle: 2 * Math.atan2(s, w)}) : IDENTITY);
}
const untouched = (reply, from) => assert.ok(reply.slice(from).every(x => x === SENTINEL), 'wrote too much');
const distance = (a, b) => Math.max(...a.flatMap((row, r) => row.map((x, c) => Math.abs(x - b[r][c]))));

// ---- Rigs ----

let seed = 1;
const random = () => (seed = seed * 48271 % 2147483647) / 2147483647;
const signed = k => k * (2 * random() - 1);
const any = (reach = 1) => ({move: [signed(reach), signed(reach), signed(reach)],
  turn: {axis: [signed(1), signed(1), signed(1) + 2], angle: signed(3)}});
const plain = (...move) => ({move, turn: {axis: [0, 0, 1], angle: 0}});
const turned = (move, axis, degrees) => ({move, turn: {axis, angle: degrees * Math.PI / 180}});

const rigs = {
  'one joint': {parents: [-1], bind: [turned([3, -2, 5], [1, 2, 3], 50)]},
  elbow: {parents: [-1, 0], bind: [plain(0, 0, 0), plain(1, 0, 0)]},
  'rotated parent away from the origin': {parents: [-1, 0, 1],
    bind: [turned([10, 20, 30], [1, 1, 0], 70), turned([1, 2, 3], [0, 1, 1], -40), turned([0, 2, 0], [1, 0, 0], 100)]},
  siblings: {parents: [-1, 0, 0, 1, 2, 1, 0], bind: Array.from({length: 7}, () => any())},
  'chain of 256': {parents: Array.from({length: 256}, (_, j) => j - 1), bind: Array.from({length: 256}, () => any(0.1))},
  'tree of 256': {parents: Array.from({length: 256}, (_, j) => j ? Math.floor(random() * j) : -1), bind: Array.from({length: 256}, () => any())},
};
for (const rig of Object.values(rigs)) rig.now = rig.bind.map(l => ({move: l.move.map(x => x + signed(0.5)), turn: any().turn, scale: signed(5) || 1}));

test('hand-calculated cases', t => {
  t.diagnostic(compile('test', '--human', 'hierarchy_test.kern').trim().split('\n').at(-1));
});

for (const [name, run] of targets) {
  test(`${name}: transforms`, t => {
    let worst = 0, rest = 0;
    for (const [rigName, {parents, bind, now}] of Object.entries(rigs)) {
      const n = bind.length;
      const [current, inverses, bound] = run([
        request({op: GLOBALS, parents, bind, from: now, room: n}),
        request({op: INVERSE, parents, bind, room: n + 1}),
        request({op: GLOBALS, parents, bind, from: bind})]);
      const world = globals(parents, now), before = globals(parents, bind);
      for (const reply of [current, inverses, bound]) { ok(reply); untouched(reply, 2 + 12 * n); }
      for (let j = 0; j < n; j++) {
        worst = Math.max(worst, distance(transform(current, j), world[j]), distance(transform(inverses, j), inverse(before[j])));
        rest = Math.max(rest, distance(mul(transform(bound, j), transform(inverses, j)), IDENTITY));
      }
      assert.ok(worst < 1e-9 && rest < 1e-9, `${rigName}: ${worst}, ${rest}`);
    }
    t.diagnostic(`largest error ${worst.toExponential(2)}, palette at rest ${rest.toExponential(2)}`);
  });

  test(`${name}: wrong conventions are detected`, () => {
    const {parents, bind, now} = rigs['rotated parent away from the origin'], last = 2;
    const [current, inverses] = run([request({op: GLOBALS, parents, bind, from: now}), request({op: INVERSE, parents, bind})]);
    const G = transform(current, last), palette = mul(G, transform(inverses, last));
    const world = globals(parents, now)[last], truth = mul(world, inverse(globals(parents, bind)[last]));
    assert.ok(distance(palette, truth) < 1e-9);
    const reversed = now.map(matrix).reduce((a, m) => mul(m, a));
    const transposed = now.map(matrix).map(m => m.map((row, r) => row.map((x, c) => r === 3 || c === 3 ? m[c][r] : x))).reduce(mul);
    for (const [wrong, got] of [[reversed, G], [transposed, G], [world, palette]]) assert.ok(distance(wrong, got) > 0.1);
  });

  test(`${name}: poses`, t => {
    let worst = 0;
    const near = (a, b) => { worst = Math.max(worst, distance(a, b)); assert.ok(worst < 1e-9, `${worst}`); };
    const lerp = (a, b, k) => a.map((x, i) => x + k * (b[i] - x));
    for (const {parents, bind, now} of Object.values(rigs)) {
      const n = bind.length, end = 2 + 7 * n;
      const mask = bind.map((_, j) => [0, 1, 0.5, random()][j % 4]);
      const both = {from: bind, to: now, room: n};
      const factors = [0, 1, 1e-9, 0.25, 0.5, random()];
      const replies = run([request({op: REST, parents, bind, room: n}),
        ...factors.flatMap(factor => [request({op: BLEND, ...both, factor}), request({op: MASKED, ...both, factor, mask})])]);
      for (const reply of replies) { ok(reply); untouched(reply, end); }
      const exact = poses => poses.flatMap(numbers);
      assert.deepEqual([...replies[0].slice(2, end)], exact(bind));
      assert.deepEqual([...replies[1].slice(2, end)], exact(bind));
      assert.deepEqual([...replies[3].slice(2, end)], exact(now));
      factors.forEach((factor, f) => [() => 1, j => mask[j]].forEach((weight, masked) => {
        for (let j = 0; j < n; j++) {
          const k = factor * weight(j), at = replies[1 + 2*f + masked];
          if (k === 0 || k === 1) {
            assert.deepEqual([...at.slice(2 + 7*j, 9 + 7*j)], numbers((k ? now : bind)[j]));
          } else {
            near(posed(at, j), mul(translation(lerp(bind[j].move, now[j].move, k)), between(bind[j].turn, now[j].turn, k)));
          }
        }
      }));
    }
    // Opposite quaternions are one rotation, and tiny turns stay accurate.
    for (const angle of [0, 1e-12, 1e-8, 1e-7, 1e-4, 3.1]) for (const scale of [1, -1]) {
      const a = turned([0, 0, 0], [1, 2, -1], 40), b = {...a, turn: {...a.turn, angle: a.turn.angle + angle}, scale};
      const [reply] = run([request({op: BLEND, from: [a], to: [b], factor: 0.5})]);
      ok(reply);
      const want = rotation({...a.turn, angle: a.turn.angle + angle / 2});
      assert.ok(distance(posed(reply, 0), want) < 1e-15 * 4, `${angle} ${scale}`);
    }
    t.diagnostic(`largest error ${worst.toExponential(2)}`);
  });

  test(`${name}: errors leave the destination alone`, () => {
    const E = {empty: 1, many: 2, length: 3, capacity: 4, parent: 5, translation: 6, rotation: 7};
    const P = {length: 13, capacity: 14, factor: 15, mask: 16}, BIND = 100, FROM = 200, TO = 300;
    const {bind} = rigs.siblings, parents = [-1, 0, 0, 1, 2, 1, 0], good = {parents, bind};
    const swap = (list, j, x) => list.map((old, i) => i === j ? x : old);
    const raw = (...q) => ({...bind[3], raw: q}), move = (...v) => ({...bind[3], move: v});
    const cases = [];
    const add = (fields, code, joint = -1) => cases.push([fields, code, joint]);
    const skeletons = [
      [{parents: [], bind: []}, E.empty],
      [{parents: Array.from({length: 257}, (_, j) => j - 1), bind: Array(257).fill(bind[0])}, E.many],
      [{parents: swap(parents, 0, 0), bind}, E.parent, 0],       // no root, and its own parent
      [{parents: swap(parents, 0, 3), bind}, E.parent, 0],       // a cycle through joint 0
      [{parents: swap(parents, 3, -1), bind}, E.parent, 3],      // a second root
      [{parents: swap(parents, 3, -2), bind}, E.parent, 3],
      [{parents: swap(parents, 3, 3), bind}, E.parent, 3],       // its own parent
      [{parents: swap(parents, 3, 5), bind}, E.parent, 3],       // a later joint, and a cycle
      [{parents: swap(parents, 3, 7), bind}, E.parent, 3],       // no such joint
      [{parents: swap(parents, 3, 2147483647), bind}, E.parent, 3],
    ];
    const locals = [
      [move(NaN, 0, 0), E.translation], [move(0, Infinity, 0), E.translation], [move(0, 0, -Infinity), E.translation],
      [move(0, 1.01e30, 0), E.translation], [raw(0, 0, 0, 0), E.rotation], [raw(-0, 0, -0, 0), E.rotation],
      [raw(NaN, 0, 0, 1), E.rotation], [raw(0, 0, 0, Infinity), E.rotation], [raw(0, -Infinity, 0, 1), E.rotation],
    ];
    for (const [l, code] of locals) skeletons.push([{parents, bind: swap(bind, 3, l)}, code, 3]);
    for (const [s, code, joint] of skeletons) {
      add({op: INVERSE, ...s}, code, joint);
      add({op: GLOBALS, ...s, from: s.bind}, code, joint);
      add({op: REST, ...s}, BIND + code, joint);
    }
    for (const op of [GLOBALS, INVERSE]) for (const room of [0, 6]) add({op, ...good, from: bind, room}, E.capacity);
    for (const from of [[], bind.slice(1), [...bind, bind[0]]]) add({op: GLOBALS, ...good, from}, E.length);
    for (const [l, code] of locals) {
      const bad = swap(bind, 6, l);
      add({op: GLOBALS, ...good, from: bad}, code, 6);
      for (const factor of [0, 0.5, 1]) {
        add({op: BLEND, from: bad, to: bind, factor}, FROM + code, 6);
        add({op: BLEND, from: bind, to: bad, factor}, TO + code, 6);
      }
    }
    for (const op of [BLEND, MASKED]) {
      const both = {op, from: bind, to: bind, mask: bind.map(() => 1), factor: 0.5};
      add({...both, to: bind.slice(1)}, P.length);
      add({...both, room: 6}, P.capacity);
      for (const factor of [NaN, -1e-300, 1 + 2**-52, Infinity]) add({...both, factor}, P.factor);
      add({op, from: [], to: []}, FROM + E.empty);
      const many = Array(257).fill(bind[0]);
      add({op, from: many, to: many, mask: many.map(() => 1)}, FROM + E.many);
    }
    add({op: REST, ...good, room: 6}, P.capacity);
    const both = {op: MASKED, from: bind, to: bind, factor: 0.5}, ones = bind.map(() => 1);
    for (const mask of [[], ones.slice(1), [...ones, 1]]) add({...both, mask}, P.length);
    for (const weight of [NaN, -1e-300, 1 + 2**-52, Infinity]) add({...both, mask: swap(ones, 6, weight)}, P.mask, 6);
    run(cases.map(([fields]) => request(fields))).forEach((reply, i) => {
      assert.deepEqual([...reply.slice(0, 2)], cases[i].slice(1), `case ${i}`);
      untouched(reply, 2);
    });
  });

  test(`${name}: extreme but valid numbers stay finite`, () => {
    const parents = rigs['chain of 256'].parents, limit = 1e30;
    const chain = scale => parents.map((_, j) => ({...any(), move: [limit, -limit, limit], scale}));
    for (const scale of [1e-310, 1e-160, 1e160, 1e307]) {
      const bind = chain(scale);
      const replies = run([request({op: GLOBALS, parents, bind, from: bind}), request({op: INVERSE, parents, bind}),
        request({op: BLEND, from: bind, to: chain(-scale), factor: 0.3})]);
      for (const reply of replies) { ok(reply); assert.ok(reply.every(Number.isFinite)); }
    }
  });
}

test('wasm32 release: 10,000 steps in the same memory', () => {
  const run = targets.find(([name]) => name === 'wasm32 release')[1];
  const {parents, bind, now} = rigs.siblings, r = request({op: GLOBALS, parents, bind, from: now});
  const [first] = run([r]);
  for (let i = 0; i < 10000; i++) assert.deepEqual(run([r])[0].slice(0, 86), first.slice(0, 86));
});

test('rig examples agree with the written formula', () => {
  // The worked example of SPEC.md, so that the reference has a reference.
  const {parents, bind} = rigs.elbow, bent = [bind[0], turned([1, 0, 0], [0, 0, 1], 90)];
  const tip = apply(mul(globals(parents, bent)[1], inverse(globals(parents, bind)[1])), [2, 0, 0]);
  [1, 1, 0].forEach((x, i) => assert.ok(Math.abs(tip[i] - x) < 1e-15));
});
