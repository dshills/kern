// Checks the walk, stop and idle clips of the deer in examples/web-graphics/
// wildlife/carriage: what they move, how they fade and that they reach both
// wildlife builds. The same requests go to native programs and wasm32
// libraries, in debug and release.
//
//     node --test tests/skeletal-animation/carriage/carriage.test.mjs
//
// Needs Go, Node, clang and wasm-ld. KERN names the compiler to test instead
// of one built from this checkout, and Go is then not needed.
import test from 'node:test';
import assert from 'node:assert/strict';
import {execFileSync, spawnSync} from 'node:child_process';
import {cpSync, mkdtempSync, readFileSync, rmSync, writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join, resolve} from 'node:path';
import {openLibrary} from '../../../examples/wasm64/host.mjs';
import {openScene} from '../../../examples/web-graphics/scene-session.mjs';

const here = import.meta.dirname, root = resolve(here, '../../..');
const wildlife = join(root, 'examples/web-graphics/wildlife');
const dir = mkdtempSync(join(tmpdir(), 'kern-carriage-'));
test.after(() => rmSync(dir, {recursive: true, force: true}));
const env = {...process.env, KERN_ROOT: root};
const kern = process.env.KERN || join(dir, 'kern');
if (!process.env.KERN) execFileSync('go', ['build', '-o', kern, './cmd/kern'], {cwd: root, stdio: 'inherit'});

for (const name of ['carriage', 'gait']) cpSync(join(wildlife, name), join(dir, name), {recursive: true});
cpSync(join(here, 'inside.kern'), join(dir, 'carriage/inside.kern'));
for (const name of ['bridge.kern', 'native.kern', 'wasm.kern']) cpSync(join(here, name), join(dir, name));
// The clips themselves get no capability at all.
writeFileSync(join(dir, 'kern.mod'), '{"entry":["native.kern","bridge.kern"],"caps":{"probe":["ffi","unsafe"],"carriage":[],"gait":[]}}');
function compile(cwd, ...args) {
  try { return execFileSync(kern, args, {cwd, env, encoding: 'utf8'}); }
  catch (error) { throw Error(`kern ${args.join(' ')}\n${error.stdout}${error.stderr}`, {cause: error}); }
}

// ---- Quaternions [x, y, z, w], written out here. ----

const mul = ([a,b,c,d], [x,y,z,w]) => [d*x + a*w + b*z - c*y, d*y - a*z + b*w + c*x, d*z + a*y - b*x + c*w, d*w - a*x - b*y - c*z];
const conj = ([x,y,z,w]) => [-x, -y, -z, w];
const rotate = (q, v) => mul(mul(q, [...v, 0]), conj(q)).slice(0, 3);
const angle = ([x,y,z,w]) => 2 * Math.atan2(Math.hypot(x, y, z), Math.abs(w)) * 180 / Math.PI;
const apart = (a, b) => angle(mul(conj(a), b));
const dot = (a, b) => a.reduce((s, x, i) => s + x * b[i], 0);
const turn = (x, y, z) => {
  const d = Math.hypot(x, y, z), s = d ? Math.sin(d * Math.PI / 360) / d : 0;
  return [x * s, y * s, z * s, Math.cos(d * Math.PI / 360)];
};
function slerp(a, b, t) {
  const c = dot(a, b), e = c < 0 ? b.map(x => -x) : b, half = Math.acos(Math.min(1, Math.abs(c)));
  if (half < 1e-9) return a;
  return a.map((x, i) => (Math.sin((1 - t) * half) * x + Math.sin(t * half) * e[i]) / Math.sin(half));
}

// ---- The deer, its joints and its plans. ----

const [WALK, STOP, IDLE] = [0, 1, 2], DURATION = [1, 1.8, 4];
const [NECK, HEAD, LEFT, RIGHT, TAIL] = [3, 4, 6, 7, 8], MOVING = [NECK, HEAD, LEFT, RIGHT, TAIL];
const fore = x => [[x,730,-380], [x,531,-278], [x,304,-354], [x,92,-340], [x,0,-406]];
const hind = x => [[x,810,340], [x,572,211], [x,349,430], [x,94,380], [x,0,314]];
const landmarks = [[0,810,340], [0,807,35], [0,812,-285], [0,936,-425], [0,1180,-594], [0,1080,-826],
  [-47,1220,-590], [47,1220,-590], [0,878,495], ...fore(-104), ...fore(104), ...hind(-108), ...hind(108)];
const leg = (top, first) => [top, first, first + 1, first + 2, first + 3];
const PARENTS = [-1, 0, 1, 2, 3, 4, 4, 4, 0, ...leg(2, 9), ...leg(2, 14), ...leg(0, 19), ...leg(0, 24)];
const STILL = [0, 0, 0, 1];
const joints = landmarks.map((p, j) => ({parent: PARENTS[j],
  move: p.map((x, i) => (j ? x - landmarks[PARENTS[j]][i] : x) / 1000), turn: STILL}));

// SCENE is the plan of wildlife/main.kern.
const SCENE = {grade: 0.08, first: 4, rest: 3, second: 4, start: 0, period: 0};
const PLANS = {scene: SCENE, 'one bout': {...SCENE, second: 0, start: 1.5}, 'no rest': {...SCENE, rest: 0},
  'short rest': {...SCENE, rest: 0.3, first: 2, second: 2}, quick: {...SCENE, period: 0.5, rest: 0.5}, slow: {...SCENE, period: 4, rest: 1}};
// The schedule as gait/README.md gives it.
function schedule({grade, first, rest, second, start, period}) {
  const P = period || 1.1 + 0.5 * grade, stops = start + (first + 0.08) * P, resumes = stops + rest;
  return {P, bouts: [[start, stops], ...(second ? [[resumes, resumes + (second + 0.08) * P]] : [])]};
}
const {bouts: [[, STOPS], [RESUMES, ENDS]]} = schedule(SCENE);

const REQUEST = 253, REPLY = 422, SENTINEL = -12345.5;
function request({op = 0, seconds = 0, counts = [29, 29, 29], clip = 0, plan = SCENE, spoil = -1, rig = joints}) {
  const list = [...rig, ...Array(30 - rig.length).fill({parent: 0, move: [0, 0, 0], turn: STILL})];
  const {grade, first, rest, second, start, period} = plan;
  const n = [op, seconds, ...counts, clip, grade, first, rest, second, start, period, spoil,
    ...list.flatMap(j => [j.parent, ...j.move, ...j.turn])];
  assert.equal(n.length, REQUEST);
  return new Float64Array(n);
}

function native(opt) {
  const exe = join(dir, `native-${opt}`);
  compile(dir, 'build', `--opt=${opt}`, '-o', exe, 'native.kern', 'bridge.kern');
  return requests => {
    const input = Buffer.concat(requests.map(r => Buffer.from(r.buffer)));
    const {status, stdout: bytes, stderr} = spawnSync(exe, {input, maxBuffer: 1 << 30, env: {...env, KERN_ALLOC_REPORT: '1'}});
    assert.equal(status, 0, String(stderr));
    if (opt === 'debug') assert.match(String(stderr), /"alloc":\{"total":0,/);
    assert.equal(bytes.length, requests.length * REPLY * 8);
    const all = new Float64Array(new Uint8Array(bytes).buffer);
    return requests.map((_, i) => all.subarray(i * REPLY, (i + 1) * REPLY));
  };
}
function wasm(opt) {
  const file = join(dir, `${opt}.wasm`);
  compile(dir, 'build', '--target=wasm32', `--opt=${opt}`, '--stack-bytes=131072', '-o', file, 'wasm.kern', 'bridge.kern');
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

const same = (a, b) => a.length === b.length && a.every((x, i) => Object.is(x, b[i]));
const walked = (reply, j) => reply.subarray(2 + 7*j, 9 + 7*j);
const posed = (reply, j) => reply.subarray(205 + 7*j, 212 + 7*j);
const quat = (reply, j) => [...posed(reply, j).subarray(3)];
function ask(run, requests) {
  const replies = run(requests.map(request));
  for (const r of replies) assert.deepEqual([...r.subarray(0, 2)], [0, -1]);
  return replies;
}
const play = (run, times, plan = SCENE) => ask(run, times.map(seconds => ({seconds, plan})));
const grid = (from, to, rate) => Array.from({length: Math.round((to - from) * rate) + 1}, (_, i) => from + i / rate);
const end = plan => schedule(plan).bouts.at(-1)[1];

// ---- What a pose should be: cues, fades and blends, apart from Kern. ----

const ease = (t, start, length) => {
  const u = Math.min(1, Math.max(0, (t - start) / length));
  return u ** 3 * (u * (6 * u - 15) + 10);
};
// Clips over each other, bottom first: [clip, time on its clock, weight].
function layers(plan, t) {
  const {P, bouts} = schedule(plan), settle = 0.8 * P;
  return [[IDLE, t - plan.start, 1], ...bouts.flatMap(([begins, stops]) => {
    const brake = stops - settle, rate = 0.9 / settle, hand = brake + 1.3 / rate;
    return [[WALK, 0.11 + (t - begins) / P, ease(t, begins, settle)],
      [STOP, (t - brake) * rate, ease(t, brake, 0.35 / rate)], [IDLE, t - hand, ease(t, hand, 0.5 / rate)]];
  })].filter(([, , weight]) => weight > 0);
}

each('each clip passes motion.validate_clip', run => {
  for (const clip of [WALK, STOP, IDLE]) assert.equal(run([request({op: 1, clip})])[0][0], 0, `clip ${clip}`);
});

each('the clips hold their keys, close their loops and are distinct', run => {
  const at = (clip, seconds) => ask(run, [{op: 2, clip, seconds}])[0];
  for (const [clip, time, joint, x, y, z] of [[WALK, 0, NECK, -6, 0, 0], [WALK, 0.25, NECK, -3, -1.2, 0], [WALK, 0.75, TAIL, -2, 0, -4],
    [STOP, 0.45, NECK, -9, 0, 0], [STOP, 1.25, NECK, 3, 0, 0], [STOP, 0.75, LEFT, -5, 0, 0], [IDLE, 1, NECK, 1.2, -0.8, 0], [IDLE, 3.25, LEFT, 7, 3, 1.5]]) {
    assert.ok(apart(quat(at(clip, time), joint), turn(x, y, z)) < 1e-5, `clip ${clip} joint ${joint} at ${time}`);
  }
  for (const clip of [WALK, IDLE]) for (const j of MOVING) {
    const d = DURATION[clip];
    assert.ok(apart(quat(at(clip, d - 1e-9), j), quat(at(clip, d), j)) < 1e-5, `seam of clip ${clip} joint ${j}`);
    assert.ok(apart(quat(at(clip, 0.3 * d), j), quat(at(clip, 5.3 * d), j)) < 1e-5);
  }
  // At every moment of a clip, no moment of another has the same pose.
  const poses = [WALK, STOP, IDLE].map(clip => ask(run, grid(0, 1, 40).map(u => ({op: 2, clip, seconds: u * DURATION[clip]}))));
  const gap = (a, b) => Math.max(...MOVING.map(j => apart(quat(a, j), quat(b, j))));
  assert.ok(Math.min(...poses[WALK].flatMap(a => poses[IDLE].map(b => gap(a, b)))) > 3, 'walk and idle');
  for (const other of [WALK, IDLE]) {
    const nearest = poses[STOP].map(a => Math.min(...poses[other].map(b => gap(a, b))));
    assert.ok(Math.max(...nearest) > 3, `stop and ${other}`);
  }
});

each('only five rotations change, so legs and root are the gait', run => {
  for (const [name, plan] of Object.entries(PLANS)) {
    const times = grid(-0.5, end(plan) + 1, 30), replies = play(run, times, plan), most = MOVING.map(() => 0);
    times.forEach((t, i) => {
      for (let j = 0; j < 29; j++) {
        const before = walked(replies[i], j), after = posed(replies[i], j), k = MOVING.indexOf(j);
        if (k < 0) { assert.ok(same(after, before), `${name}: joint ${j} at ${t}`); continue; }
        assert.ok(same(after.subarray(0, 3), before.subarray(0, 3)), `${name}: translation ${j} at ${t}`);
        assert.ok(Math.abs(Math.hypot(...quat(replies[i], j)) - 1) < 1e-12);
        most[k] = Math.max(most[k], angle(mul(quat(replies[i], j), conj([...before.subarray(3)]))));
      }
    });
    most.forEach((x, k) => assert.ok(x > 3 && x < 12, `${name}: joint ${MOVING[k]} turns ${x} degrees`));
  }
});

each('walk, stop and idle fade on the clock of the gait', run => {
  let blends = 0;
  for (const [name, plan] of Object.entries(PLANS)) {
    const times = grid(-0.5, end(plan) + 5, 20), replies = play(run, times, plan);
    const wanted = times.map(t => layers(plan, t));
    const clips = ask(run, wanted.flat().map(([clip, seconds]) => ({op: 2, clip, seconds})));
    let next = 0;
    times.forEach((t, i) => {
      const samples = wanted[i].map(([, , weight]) => [clips[next++], weight]);
      if (samples.at(-1)[1] < 1) blends++;
      for (const j of MOVING) {
        const pose = samples.reduce((under, [clip, weight]) => slerp(under, quat(clip, j), weight), STILL);
        const expected = mul(pose, [...walked(replies[i], j).subarray(3)]);
        assert.ok(apart(quat(replies[i], j), expected) < 1e-5, `${name}: joint ${j} at ${t}`);
      }
    });
  }
  assert.ok(blends > 100, 'the times include fades');
});

each('the scene stands, walks, stops, stands and walks again', run => {
  // The names of the clips that make up the pose, bottom first.
  const playing = t => {
    const list = layers(SCENE, t);
    return list.slice(list.findLastIndex(([, , weight]) => weight === 1)).map(([clip]) => ['walk', 'stop', 'idle'][clip]).join(' ');
  };
  const told = grid(-0.5, ENDS + 2, 100).map(playing);
  assert.deepEqual(told.filter((x, i) => x !== told[i - 1]), ['idle', 'idle walk', 'walk', 'walk stop', 'stop', 'stop idle',
    'idle', 'idle walk', 'walk', 'walk stop', 'stop', 'stop idle', 'idle']);

  const pitch = t => Math.asin(rotate(quat(play(run, [t])[0], NECK), [0, 0, -1])[1]) * 180 / Math.PI;
  // At full speed the neck repeats each stride, and nods twice in it.
  const P = 1.14, stride = grid(0, 1, 40).map(u => pitch(1.4 + u * P));
  assert.ok(Math.abs(stride[0] - pitch(1.4 + 2 * P)) < 1e-5);
  const turns = stride.slice(1, -1).filter((x, i) => (x - stride[i]) * (stride[i + 2] - x) < 0).length;
  assert.equal(turns, 4, 'two nods');
  assert.ok(Math.max(...stride) < -2.5, 'a low neck');
  // It dips while the trunk brakes and rises once the last hoof is down.
  assert.ok(pitch(STOPS - 0.45) < Math.min(...stride) - 2);
  assert.ok(pitch(STOPS + 0.35) > 2);
  assert.ok(Math.abs(pitch(STOPS + 1.5)) < 1.5 && Math.abs(pitch(RESUMES)) < 1.5, 'then rests');
  assert.ok(pitch(RESUMES + 1) < -2.5, 'and walks on');
});

each('continuous in angle and speed through every transition', run => {
  // Degrees per second, and per second squared. Ears and tail are light.
  const limit = {[NECK]: [60, 600], [HEAD]: [60, 600], [LEFT]: [180, 4000], [RIGHT]: [180, 4000], [TAIL]: [180, 4000]};
  const rate = 480, frame = rate / 60;
  for (const name of ['scene', 'no rest', 'short rest']) {
    const plan = PLANS[name], replies = play(run, grid(-0.2, end(plan) + 4.5, rate), plan);
    for (const j of MOVING) {
      const q = replies.map(r => quat(r, j));
      const speed = q.slice(1).map((b, i) => {
        const d = mul(b, conj(q[i])), sign = d[3] < 0 ? -1 : 1;
        return d.slice(0, 3).map(x => sign * x * 2 * 180 / Math.PI * rate);
      });
      // Linear keys bend at a key. Judge the change over a frame of 1/60 s.
      let fastest = 0, force = 0;
      speed.forEach((v, i) => {
        fastest = Math.max(fastest, Math.hypot(...v));
        if (i >= frame) force = Math.max(force, Math.hypot(...v.map((x, k) => x - speed[i - frame][k])) * 60);
      });
      assert.ok(fastest < limit[j][0], `${name}: joint ${j}: ${fastest} deg/s`);
      assert.ok(force < limit[j][1], `${name}: joint ${j}: ${force} deg/s2`);
    }
  }
});

each('a seek gives what playing gives', run => {
  const times = grid(-0.2, 17, 20), forward = play(run, times);
  // 7 has no common factor with the 345 samples, so this visits each once.
  const order = times.map((_, i) => (i * 7 + 90) % times.length);
  assert.equal(new Set(order).size, times.length);
  play(run, order.map(i => times[i])).forEach((r, k) => assert.ok(same(r, forward[order[k]]), `time ${times[order[k]]}`));
});

each('an error leaves the destination alone', run => {
  const rig = (j, part) => joints.map((joint, i) => i === j ? {...joint, ...part} : joint);
  const cases = [
    [{counts: [28, 29, 29]}, 1, -1], [{counts: [30, 29, 30]}, 1, -1], [{counts: [29, 28, 29]}, 1, -1], [{counts: [29, 29, 28]}, 1, -1],
    [{plan: {...SCENE, first: 1}}, 2, -1], [{plan: {...SCENE, rest: -1}}, 2, -1], [{plan: {...SCENE, period: 5}}, 2, -1],
    [{seconds: NaN}, 3, -1], [{seconds: Infinity}, 3, -1], [{rig: rig(5, {parent: 5})}, 4, -1],
    [{rig: rig(12, {turn: turn(5, 0, 0)})}, 5, 12], [{spoil: 20}, 7, -1], [{spoil: NECK}, 7, -1],
  ];
  const replies = run(cases.map(([c]) => request({seconds: 1, ...c})));
  cases.forEach(([, code, joint], i) => {
    assert.deepEqual([...replies[i].subarray(0, 2)], [code, joint], `case ${i}`);
    assert.ok(replies[i].subarray(205).every(x => x === SENTINEL), `case ${i} wrote`);
  });
  const [r] = run([request({seconds: 1, counts: [29, 29, 31]})]);
  assert.ok(r[0] === 0 && r.subarray(205 + 29 * 7).every(x => x === SENTINEL), 'wrote past joint 28');
});

test('all targets agree', () => {
  const times = grid(-0.1, 17, 60), all = targets.map(([, run]) => play(run, times));
  let worst = 0;
  for (const other of all.slice(1)) other.forEach((r, i) => r.forEach((x, k) => { worst = Math.max(worst, Math.abs(x - all[0][i][k])); }));
  assert.ok(worst < 1e-12, `differ by ${worst}`);
});

test('both wildlife builds carry the neck, head and tail by the clips', () => {
  const build = (name, entry) => {
    compile(wildlife, 'build', '--target=wasm32', '--opt=release', '-o', join(dir, name), entry);
    return readFileSync(join(dir, name));
  };
  const cpu = openScene(build('cpu.wasm', 'main.kern'));
  const pal = openScene(build('pal1.wasm', 'palette/main.kern'), {profile: 'PAL1', preflight: () => true});
  const step = delta => { for (const s of [cpu, pal]) s.step({width: 1200, height: 780, delta, eye: s.registry.camera?.eye, target: s.registry.camera?.target}).commit(); };
  step(0);
  // The bind rotations are identities, so a palette holds model rotations.
  const row = (rows, j, c) => [...rows.subarray(12*j + 4*c, 12*j + 4*c + 3)];
  const turned = (rows, j, v) => [0, 1, 2].map(c => dot(row(rows, j, c), v));
  const far = (a, b) => Math.hypot(...a.map((x, i) => x - b[i]));
  // One vertex on the head alone, with its normal in the bind mesh.
  let skin;
  for (let i = 0; i < 5 && !skin; i++) {
    const {joints: js, weights, geometry} = pal.registry.objects.get(40 + i);
    for (let v = 0; 4 * v < weights.length && !skin; v++) {
      if (js[4 * v] === HEAD && weights[4 * v] === 1) skin = {part: i, normal: [...pal.registry.objects.get(geometry).vertices.subarray(6 * v + 3, 6 * v + 6)], v};
    }
  }
  assert.ok(skin, 'no vertex rides on the head alone');
  const run = targets.at(-1)[1], stops = {40: 'walk', 68: 'stop', 144: 'walk again', 255: 'idle twitch'};
  // Sixteenths of a second are exact in f32, so the clocks are equal.
  for (let tick = 1; tick <= 255; tick++) {
    step(0.0625);
    if (!stops[tick]) continue;
    // None of these times is within the 3 s of listening.
    const [reply] = play(run, [tick / 16]), {rows} = pal.registry.objects.get(50);
    for (const [j, parent] of [[NECK, 2], [HEAD, NECK], [TAIL, 0]]) for (const axis of [[1, 0, 0], [0, 1, 0], [0, 0, 1]]) {
      const expected = turned(rows, parent, rotate(quat(reply, j), axis));
      assert.ok(far(turned(rows, j, axis), expected) < 1e-6, `${stops[tick]}: joint ${j} in PAL1`);
    }
    const {vertices} = cpu.registry.objects.get(10 + skin.part), at = 6 * skin.v + 3;
    const carried = rotate(quat(reply, NECK), rotate(quat(reply, HEAD), skin.normal));
    assert.ok(far([...vertices.subarray(at, at + 3)], turned(rows, 2, carried)) < 1e-6, `${stops[tick]}: head in the CPU build`);
    assert.ok(Math.max(...MOVING.map(j => angle(quat(reply, j)))) > 3, `${stops[tick]}: the clips show`);
  }
  cpu.dispose();
  pal.dispose();
});
