// Checks the deer's reaction to a sound in examples/web-graphics/wildlife/
// attention. The same requests go to native programs and wasm32 libraries,
// in debug and release.
//
//     node --test tests/skeletal-animation/attention/attention.test.mjs
//
// Needs Go, Node, clang and wasm-ld. KERN names the compiler to test instead
// of one built from this checkout, and Go is then not needed.
import test from 'node:test';
import assert from 'node:assert/strict';
import {execFileSync, spawnSync} from 'node:child_process';
import {copyFileSync, mkdtempSync, mkdirSync, readFileSync, rmSync, writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join, resolve} from 'node:path';
import {openLibrary} from '../../../examples/wasm64/host.mjs';

const here = import.meta.dirname, root = resolve(here, '../../..');
const dir = mkdtempSync(join(tmpdir(), 'kern-attention-'));
test.after(() => rmSync(dir, {recursive: true, force: true}));
const env = {...process.env, KERN_ROOT: root};
const kern = process.env.KERN || join(dir, 'kern');
if (!process.env.KERN) execFileSync('go', ['build', '-o', kern, './cmd/kern'], {cwd: root, stdio: 'inherit'});

// A project laid out as the wildlife demo is, with attention below its root.
mkdirSync(join(dir, 'attention'));
copyFileSync(join(root, 'examples/web-graphics/wildlife/attention/attention.kern'), join(dir, 'attention/attention.kern'));
copyFileSync(join(here, 'inside.kern'), join(dir, 'attention/inside.kern'));
for (const name of ['bridge.kern', 'native.kern', 'wasm.kern']) copyFileSync(join(here, name), join(dir, name));
// The gesture itself gets no capability at all.
writeFileSync(join(dir, 'kern.mod'), '{"entry":["native.kern","bridge.kern"],"caps":{"probe":["ffi","unsafe"],"attention":[]}}');
function compile(...args) {
  try { return execFileSync(kern, args, {cwd: dir, env, encoding: 'utf8'}); }
  catch (error) { throw Error(`kern ${args.join(' ')}\n${error.stdout}${error.stderr}`, {cause: error}); }
}

const REQUEST = 455, REPLY = 219, SENTINEL = -12345.5;
const NECK = 3, HEAD = 4, LEFT = 6, RIGHT = 7, TAIL = 8, MOVING = [NECK, HEAD, LEFT, RIGHT, TAIL];
const PARENTS = [-1,0,1,2,3,4,4,4,0, 2,9,10,11,12, 2,14,15,16,17, 0,19,20,21,22, 0,24,25,26,27];

// ---- Quaternions [x, y, z, w], written out here. ----

const mul = ([a,b,c,d], [x,y,z,w]) => [d*x + a*w + b*z - c*y, d*y - a*z + b*w + c*x, d*z + a*y - b*x + c*w, d*w - a*x - b*y - c*z];
const conj = ([x,y,z,w]) => [-x, -y, -z, w];
const rotate = (q, v) => mul(mul(q, [...v, 0]), conj(q)).slice(0, 3);
const angle = ([x,y,z,w]) => 2 * Math.atan2(Math.hypot(x, y, z), Math.abs(w)) * 180 / Math.PI;
const apart = (a, b) => angle(mul(conj(a), b));
const turn = (axis, degrees) => {
  const s = Math.sin(degrees * Math.PI / 360) / Math.hypot(...axis);
  return [...axis.map(x => x * s), Math.cos(degrees * Math.PI / 360)];
};

const STILL = [0, 0, 0, 1];
const offset = j => j ? [((j * 7) % 5 - 2) * 0.05, 0.1 + (j % 3) * 0.04, ((j * 3) % 7 - 3) * 0.06] : [0, 0.81, 0.34];
const joints = PARENTS.map((parent, j) => ({parent, move: offset(j), turn: STILL}));
const rest = joints.map(({move, turn}) => ({move, turn}));
// Every joint moves, each at its own rate, and the root travels.
const gait = t => joints.map(({move}, j) => ({
  move: j ? move : [0, 0.81 + 0.01 * Math.sin(9 * t), 0.34 - t],
  turn: turn([1 + j % 2, (j % 3) - 1, 0.3 * (j % 4)], 9 * Math.sin(6 * t + j)),
}));

function request({seconds = 0, rig = joints, walking = rest, counts = [29, 29, 29], op = 0}) {
  const pad = (list, last) => [...list, ...Array(30 - list.length).fill(last)];
  const n = [op, ...counts, seconds,
    ...pad(rig, {parent: 0, move: [0,0,0], turn: STILL}).flatMap(j => [j.parent, ...j.move, ...j.turn]),
    ...pad(walking, rest[1]).flatMap(l => [...l.move, ...l.turn])];
  assert.equal(n.length, REQUEST);
  return new Float64Array(n);
}

function native(opt) {
  const exe = join(dir, `native-${opt}`);
  compile('build', `--opt=${opt}`, '-o', exe, 'native.kern', 'bridge.kern');
  return requests => {
    const input = Buffer.concat(requests.map(r => Buffer.from(r.buffer)));
    const {status, stdout: bytes, stderr} = spawnSync(exe, {input, maxBuffer: 1 << 30, env: {...env, KERN_ALLOC_REPORT: '1'}});
    assert.equal(status, 0, String(stderr));
    if (opt === 'debug') assert.match(String(stderr), /"alloc":\{"total":0,/);
    assert.equal(bytes.length, requests.length * REPLY * 8);
    const all = new Float64Array(new Uint8Array(bytes).buffer);
    return requests.map((_, i) => all.slice(i * REPLY, (i + 1) * REPLY));
  };
}
function wasm(opt) {
  const file = join(dir, `${opt}.wasm`);
  compile('build', '--target=wasm32', `--opt=${opt}`, '--stack-bytes=131072', '-o', file, 'wasm.kern', 'bridge.kern');
  const lib = openLibrary(readFileSync(file), {run: ['usize', 'usize']}, 'wasm32');
  const base = lib.reserve((REQUEST + REPLY) * 8), reply = base + REQUEST * 8;
  const view = (at, n) => { const b = lib.view(at, n * 8, 8); return new Float64Array(b.buffer, b.byteOffset, n); };
  const size = view(base, 1).buffer.byteLength;
  return requests => requests.map(r => {
    view(base, REQUEST).set(r);
    lib.call('run', base, reply);
    assert.equal(view(base, 1).buffer.byteLength, size, 'memory grew');
    return view(reply, REPLY).slice();
  });
}
const targets = [];
for (const opt of ['debug', 'release']) targets.push([`native ${opt}`, native(opt)], [`wasm32 ${opt}`, wasm(opt)]);
const each = (name, body) => { for (const [target, run] of targets) test(`${name} (${target})`, () => body(run)); };

// Object.is tells -0 from 0, so equal means equal bits.
const same = (a, b) => a.length === b.length && a.every((x, i) => Object.is(x, b[i]));
const local = (reply, j) => [...reply.slice(2 + 7*j, 9 + 7*j)];
const quat = (reply, j) => local(reply, j).slice(3);
const flat = l => [...l.move, ...l.turn];
function play(run, times, walk = () => rest) {
  const replies = run(times.map(seconds => request({seconds, walking: walk(seconds)})));
  for (const r of replies) assert.deepEqual([...r.slice(0, 2)], [0, -1]);
  return replies;
}
const grid = (from, to, rate) => Array.from({length: Math.round((to - from) * rate) + 1}, (_, i) => from + i / rate);

each('the tracks pass motion.validate_clip', run => assert.equal(run([request({op: 1})])[0][0], 0));

each('neutral before, at both ends and after', run => {
  const times = [-Infinity, -5, -1e-9, -0, 0, 3, 3 + 1e-9, 60, 1e300, Infinity], walk = () => gait(0.37);
  for (const r of play(run, times, walk)) gait(0.37).forEach((l, j) => assert.ok(same(local(r, j), flat(l)), `joint ${j}`));
});

each('only five rotations change, and the gait shows through', run => {
  const times = grid(-0.25, 3.25, 120), moved = play(run, times, gait), still = play(run, times);
  times.forEach((t, i) => gait(t).forEach((l, j) => {
    const got = local(moved[i], j);
    assert.ok(same(got.slice(0, 3), l.move), `translation ${j} at ${t}`);
    if (!MOVING.includes(j)) return assert.ok(same(got, flat(l)), `joint ${j} at ${t}`);
    // The turn seen on a resting deer, applied in the frame of the parent.
    assert.ok(Math.abs(Math.hypot(...got.slice(3)) - 1) < 1e-12);
    assert.ok(apart(got.slice(3), mul(quat(still[i], j), l.turn)) < 1e-6, `gait of ${j} at ${t}`);
  }));
  for (const j of MOVING) assert.ok(Math.max(...still.map(r => angle(quat(r, j)))) > 8, `joint ${j} takes part`);
});

each('continuous in angle and speed', run => {
  // Degrees per second, and per second squared. An ear and a tail are light.
  // A track that jumped, or a window cut short, goes far past both.
  const limit = {[NECK]: [35, 250], [HEAD]: [45, 350], [LEFT]: [250, 4000], [RIGHT]: [250, 4000], [TAIL]: [600, 20000]};
  const rate = 960, replies = play(run, grid(-0.1, 3.1, rate));
  for (const j of MOVING) {
    const q = replies.map(r => quat(r, j));
    // Angular velocity as a vector, from the small turn between two samples.
    const speed = q.slice(1).map((b, i) => {
      const d = mul(b, conj(q[i])), sign = d[3] < 0 ? -1 : 1;
      return d.slice(0, 3).map(x => sign * x * 2 * 180 / Math.PI * rate);
    });
    const fastest = Math.max(...speed.map(v => Math.hypot(...v)));
    // Linear keys bend at a key. Judge the change over a frame of 1/60 s.
    const frame = rate / 60;
    const force = Math.max(...speed.slice(frame).map((v, i) => Math.hypot(...v.map((x, k) => x - speed[i][k])) * 60));
    assert.ok(fastest < limit[j][0], `joint ${j}: ${fastest} deg/s`);
    assert.ok(force < limit[j][1], `joint ${j}: ${force} deg/s2`);
  }
});

each('a seek gives what playing gives', run => {
  const times = grid(-0.2, 3.2, 60), forward = play(run, times, gait);
  // 7 has no common factor with the 205 samples, so this visits each once.
  const order = times.map((_, i) => (i * 7 + 90) % times.length);
  assert.equal(new Set(order).size, times.length);
  play(run, order.map(i => times[i]), gait).forEach((r, k) => assert.ok(same([...r], [...forward[order[k]]]), `time ${times[order[k]]}`));
  const held = play(run, [1, 1, 1], () => gait(0));
  for (const r of held) assert.ok(same([...r], [...held[0]]));
});

each('a deer hears something on its left', run => {
  const times = grid(0, 3, 240), replies = play(run, times);
  const at = (values, pick) => times[values.indexOf(pick(...values))];
  // Where the muzzle points: +X is right, +Y up, -Z ahead.
  const gaze = replies.map(r => rotate(mul(quat(r, NECK), quat(r, HEAD)), [0, 0, -1]));
  const left = gaze.map(([x, , z]) => Math.atan2(-x, -z) * 180 / Math.PI);
  const up = gaze.map(([, y]) => Math.asin(y) * 180 / Math.PI);
  const peak = at(left, Math.max);
  assert.ok(peak > 0.9 && peak < 1.1, `peak at ${peak}`);
  assert.ok(Math.max(...left) > 20 && Math.max(...left) < 35, `${Math.max(...left)} degrees left`);
  assert.ok(Math.min(...left) > -1e-9, 'never turns away');
  assert.ok(Math.min(...up) > -1 && Math.max(...up) < 10, 'a slightly raised gaze');
  const settled = left[times.indexOf(1.75)];
  assert.ok(settled > 0.75 * Math.max(...left) && settled < 0.95 * Math.max(...left), `settles at ${settled}`);

  // Ears lead the head, the left one first. Both open towards the left.
  const onset = j => times[replies.findIndex(r => angle(quat(r, j)) > 2)];
  assert.ok(onset(LEFT) + 0.05 < onset(RIGHT) && onset(RIGHT) < onset(HEAD) && onset(HEAD) < onset(NECK));
  const open = j => replies.map(r => -rotate(quat(r, j), [0, 0, -1])[0]);
  assert.ok(Math.max(...open(LEFT)) > 0.2 && Math.max(...open(RIGHT)) > 0.15);
  assert.ok(Math.min(...open(LEFT)) > -1e-9 && Math.min(...open(RIGHT)) < -0.05, 'the right ear listens behind');
  for (const j of MOVING) assert.ok(Math.max(...replies.map(r => angle(quat(r, j)))) < 30, `joint ${j} stays in range`);

  // The tail hangs along -Y. It rises rearwards and wags side to side.
  const tail = replies.map(r => rotate(quat(r, TAIL), [0, -1, 0]));
  assert.ok(Math.max(...tail.map(v => v[2])) > 0.3 && Math.min(...tail.map(v => v[2])) > -1e-9);
  const sides = tail.map(v => Math.abs(v[0]) > 0.03 ? Math.sign(v[0]) : 0).filter(Boolean);
  assert.equal(sides.filter((s, i) => i && s !== sides[i - 1]).length, 3, 'two wags');
});

each('an error leaves the destination alone', run => {
  const rig = (j, part) => joints.map((joint, i) => i === j ? {...joint, ...part} : joint);
  const pose = (j, part) => rest.map((l, i) => i === j ? {...l, ...part} : l);
  const cases = [
    [{counts: [28, 29, 29]}, 1, -1], [{counts: [30, 29, 30]}, 1, -1], [{counts: [29, 28, 29]}, 1, -1],
    [{counts: [29, 30, 30]}, 1, -1], [{counts: [29, 29, 28]}, 1, -1], [{counts: [0, 0, 0]}, 1, -1],
    [{seconds: NaN}, 2, -1], [{rig: rig(5, {parent: 5})}, 3, -1], [{rig: rig(12, {turn: turn([1, 0, 0], 5)})}, 4, 12],
    [{walking: pose(20, {turn: [0, 0, 0, 0]})}, 6, -1], [{walking: pose(4, {move: [NaN, 0, 0]})}, 6, -1],
  ];
  for (const seconds of [-1, 0, 3, 4]) {
    cases.push([{seconds, walking: pose(28, {turn: [0, 0, 0, 0]})}, 6, -1]);
  }
  const replies = run(cases.map(([c]) => request({seconds: 1, ...c})));
  cases.forEach(([, code, joint], i) => {
    assert.deepEqual([...replies[i].slice(0, 2)], [code, joint], `case ${i}`);
    assert.ok(replies[i].slice(2).every(x => x === SENTINEL), `case ${i} wrote`);
  });
  const [r] = run([request({seconds: 1, counts: [29, 29, 31]})]);
  assert.ok(r[0] === 0 && r.slice(2 + 29 * 7).every(x => x === SENTINEL), 'wrote past joint 28');
});

test('all targets agree', () => {
  const times = grid(-0.1, 3.1, 240), all = targets.map(([, run]) => play(run, times, gait));
  let worst = 0;
  for (const other of all.slice(1)) other.forEach((r, i) => r.forEach((x, k) => { worst = Math.max(worst, Math.abs(x - all[0][i][k])); }));
  assert.ok(worst < 1e-14, `differ by ${worst}`);
});
