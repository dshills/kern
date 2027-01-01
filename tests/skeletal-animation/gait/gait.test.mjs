// Checks the deer's walk against specs/skeletal-animation R5 and R7. Hooves
// are measured where forward kinematics puts them, over a ground formula
// written here, and never where the gait says they are. The same requests go
// to native programs and wasm32 libraries, in debug and release.
//
//     node --test tests/skeletal-animation/gait/gait.test.mjs
//
// Needs Go, Node, clang and wasm-ld. See harness.mjs for KERN.
import test from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync, writeFileSync} from 'node:fs';
import {join} from 'node:path';
import {SENTINEL, add, compile, decode, dir, joints, landmarks, native, request, root, size, sub, turn, wasm, world} from './harness.mjs';

const RATE = 120, LEAD = [0.2, 0.7, 0, 0.5], SWING = 0.38;
const TOP = [9, 14, 19, 24], TIP = [13, 18, 23, 28], NAME = ['fore left', 'fore right', 'hind left', 'hind right'];
const courses = {
  flat: {seed: 1},
  ramp: {kind: 'ramp', grade: 0.2, seed: 2},
  'steep ramp': {kind: 'ramp', grade: 0.3, seed: 3},
  'downhill ramp': {kind: 'ramp', grade: -0.2, seed: 4},
  hill: {kind: 'hill', grade: 0.25, from: 1, run: 2, seed: 5},
};

// When the two bouts of 4 strides run, from the documented timing.
const timing = ({grade = 0}) => {
  const period = 1.1 + 0.5 * Math.abs(grade), long = 3 + 0.7 + SWING;
  return {period, stop: period * long, resume: period * long + 2, end: 2 * period * long + 2};
};
const frames = course => Array.from({length: Math.ceil((timing(course).end + 1) * RATE)}, (_, i) => i / RATE);

// The hill by numerical integration of its slope.
function surface({kind, grade, from, run}) {
  if (!kind) return () => 0;
  if (kind === 'ramp') return z => -grade * z;
  const smooth = x => { const u = Math.min(Math.max(x / 1.2, 0), 1); return u * u * (3 - 2 * u); };
  const step = 1e-4, table = [0];
  for (let i = 0; i < 1e5; i++) {
    const d = (i + 0.5) * step;
    table.push(table[i] + step * grade * (smooth(d - from) - smooth(d - from - run)));
  }
  return z => { const x = Math.max(-z, 0) / step, i = Math.floor(x); return table[i] + (x - i) * (table[i + 1] - table[i]); };
}

const targets = [];
for (const opt of ['debug', 'release']) targets.push([`native ${opt}`, native(opt)], [`wasm32 ${opt}`, wasm(opt)]);
const play = (run, course, times, options) => run(times.map(t => request(course, t, options))).map(decode);
const good = m => assert.deepEqual([m.code, m.fault], [0, -1]);

// Whether a hoof is down, from the written timing and not from the reply.
// early moves the edges, for frames within rounding of a lift or a landing.
function stance(course, t, foot, early = 0) {
  const {period, resume} = timing(course);
  const since = (t >= resume ? t - resume : t) / period - LEAD[foot] + early;
  return since < 0 || since - Math.min(Math.floor(since), 3) >= SWING;
}

// contact follows each hoof through full stances. slide moves the measured
// hoof by so many metres per frame, to show that sliding is caught.
function contact(course, moments, slide = 0) {
  const height = surface(course), worst = {drift: [0, 0], penetration: [0, 0], gap: [0, 0]};
  const note = (key, value, frame) => { if (value > worst[key][0]) worst[key] = [value, frame]; };
  for (let foot = 0; foot < 4; foot++) {
    let lock = null, since = 0;
    moments.forEach((m, frame) => {
      const {at, axes} = m.world[TIP[foot]];
      if (!stance(course, frame / RATE, foot)) { lock = null; return; }
      if (!lock) { lock = at; since = frame; }
      note('drift', Math.hypot(at[0] - lock[0] + slide * (frame - since), at[2] - lock[2]), frame);
      // The tip and the outline of a flat sole around it.
      for (const p of [[0, 0, 0], [-0.02, 0, 0.05], [0.02, 0, 0.05], [0, 0, -0.012]]) {
        const q = add(at, turn(axes, p)), over = q[1] - height(q[2]);
        note('penetration', -over, frame);
        note('gap', over, frame);
      }
    });
  }
  return worst;
}

const shown = ([value, frame]) => `${(value * 1000).toExponential(2)} mm at frame ${frame}`;
const signed = (a, b, c) => { // the turn in the side view at b, in degrees
  const u = sub(b, a), v = sub(c, b);
  return Math.atan2(u[1] * v[2] - u[2] * v[1], u[1] * v[1] + u[2] * v[2]) * 180 / Math.PI;
};

const replies = {};
for (const [target, run] of targets) for (const [name, course] of Object.entries(courses)) {
  test(`${target}: ${name}`, t => {
    const times = frames(course), {stop, resume, end} = timing(course), height = surface(course);
    const moments = play(run, course, times);
    for (const m of moments) { good(m); m.world = world(m); }
    (replies[name] ??= {})[target] = moments;

    // Hooves.
    const worst = contact(course, moments);
    t.diagnostic(`drift ${shown(worst.drift)}, penetration ${shown(worst.penetration)}, gap ${shown(worst.gap)}`);
    assert.ok(worst.drift[0] <= 0.01 && worst.penetration[0] <= 0.005 && worst.gap[0] <= 0.005);
    moments.forEach((m, frame) => m.hooves.forEach((hoof, foot) => {
      assert.equal(hoof.joint, TIP[foot]);
      const either = [-1e-9, 1e-9].map(early => stance(course, times[frame], foot, early));
      assert.ok(either.includes(hoof.planted), `${NAME[foot]} at frame ${frame}`);
      assert.ok(hoof.reached && hoof.residual < 1e-12, `${NAME[foot]} unreachable at frame ${frame}`);
      const {at, axes} = m.world[TIP[foot]];
      assert.ok(size(sub(at, hoof.target)) < 1e-9);
      assert.ok(at[1] - height(at[2]) > -1e-6, `${NAME[foot]} below ground at frame ${frame}`);
      const rise = (height(at[2] - 1e-3) - height(at[2] + 1e-3)) / 2e-3, normal = [0, 1, rise].map(x => x / Math.hypot(1, rise));
      assert.ok(size(sub(hoof.normal, normal)) < 1e-3);
      if (hoof.planted) assert.ok(size(sub(turn(axes, [0, 1, 0]), normal)) < 1e-3, 'sole not on the ground');
    }));

    // The body goes forward only, stands through the rest and then goes on.
    const last = moments.at(-1);
    moments.forEach((m, i) => {
      const [x, y, z] = m.actor;
      assert.ok(x === 0 && Math.abs(y - height(z)) < 1e-6 && z === -m.distance);
      if (i) assert.ok(m.distance >= moments[i - 1].distance - 1e-12, `backwards at frame ${i}`);
    });
    const standing = moments.filter((_, i) => times[i] > stop && times[i] < resume);
    assert.ok(standing.length > 200);
    for (const m of standing) {
      assert.ok(Math.abs(m.distance - standing[0].distance) < 1e-12 && m.activity < 1e-12);
      for (const tip of TIP) assert.ok(size(sub(m.world[tip].at, standing[0].world[tip].at)) < 1e-9);
    }
    assert.ok(standing[0].distance > 2 && last.distance > 1.99 * standing[0].distance && times.at(-1) > end);

    // At least two hooves carry the animal, usually three.
    const down = moments.map(m => m.hooves.filter(h => h.planted).length);
    assert.ok(Math.min(...down) >= 2);

    // Bones keep their bind length. Joints 3 to 7 are the caller's.
    for (const m of moments) m.locals.forEach(({move, turn: q}, j) => {
      if (j) assert.deepEqual(move, joints[j].move);
      if (j >= 3 && j <= 7) assert.deepEqual(q, [0, 0, 0, 1]);
      assert.ok(Math.abs(size(q) - 1) < 1e-9);
    });

    // Elbows and hocks point back, knees and stifles forward, always.
    let least = Infinity;
    for (const m of moments) TOP.forEach((top, foot) => {
      const [a, b, c, d] = [0, 1, 2, 3].map(i => m.world[top + i].at);
      const bends = foot < 2 ? [signed(a, b, c), -signed(b, c, d)] : [-signed(a, b, c), signed(b, c, d)];
      least = Math.min(least, ...bends);
    });
    t.diagnostic(`smallest bend ${least.toFixed(1)}°`);
    assert.ok(least > 10);
  });
}

test('the contact check detects a sliding hoof', () => {
  const drift = contact(courses.ramp, replies.ramp['native debug'], 0.0005).drift[0];
  assert.ok(drift > 0.01, `${drift}`);
});

test('native and wasm32 agree', t => {
  let worst = 0;
  for (const by of Object.values(replies)) {
    const [first, ...others] = Object.values(by);
    assert.equal(others.length, 3);
    for (const other of others) other.forEach((m, i) => m.raw.forEach((x, k) => { worst = Math.max(worst, Math.abs(x - first[i].raw[k])); }));
  }
  t.diagnostic(`largest difference ${worst.toExponential(2)}`);
  assert.ok(worst < 1e-9);
});

test('hooves follow in the order of a walk, hind into fore print', t => {
  const moments = replies.flat['native debug'], lifts = [], prints = [[], [], [], []];
  moments.forEach((m, i) => m.hooves.forEach((h, foot) => {
    if (i && !h.planted && moments[i - 1].hooves[foot].planted) lifts.push(foot);
    if (i && h.planted && !moments[i - 1].hooves[foot].planted) prints[foot].push(m.world[TIP[foot]].at);
  }));
  // The very first lift is at time 0, before there is a frame to compare.
  assert.deepEqual([2, ...lifts], Array.from({length: 32}, (_, i) => [2, 0, 3, 1][i % 4]));
  const gaps = [0, 1].map(side => size(sub(prints[2 + side][2], prints[side][1])));
  t.diagnostic(`hind lands ${gaps.map(g => (g * 1000).toFixed(0)).join(' and ')} mm from the fore print`);
  assert.ok(Math.max(...gaps) < 0.035);
});

test('motion is smooth', t => {
  const rate = 960, run = targets[0][1];
  for (const [name, course] of Object.entries(courses)) {
    const ws = play(run, course, Array.from({length: Math.ceil(timing(course).end * rate)}, (_, i) => i / rate)).map(world);
    let speed = 0, jump = 0, frame = 0;
    for (let i = 2; i < ws.length; i++) for (let j = 0; j < 29; j++) {
      const [a, b, c] = [ws[i - 2][j].at, ws[i - 1][j].at, ws[i][j].at];
      speed = Math.max(speed, size(sub(c, b)) * rate);
      const change = size(c.map((x, k) => x - 2 * b[k] + a[k])) * rate;
      if (change > jump) { jump = change; frame = i; }
    }
    t.diagnostic(`${name}: fastest joint ${speed.toFixed(2)} m/s, largest change ${jump.toFixed(3)} m/s in 1/960 s at ${(frame / rate).toFixed(3)} s`);
    assert.ok(speed < 5 && jump < 0.25, name);
  }
});

// Hills put the prints of one animal on different slopes, so a leg can come
// to full stretch on a hill that has passed on every ramp. The gait limits
// the line from shoulder to fetlock without reporting it, and the elbow then
// snaps, so the slack left in that line is measured too.
test('no leg snaps on any hill or ramp', t => {
  const rate = 480, run = targets[2][1], ground = [];
  for (const grade of [-0.3, -0.2, -0.1, 0.1, 0.2, 0.3]) for (let i = 0; i < 20; i++) {
    ground.push({kind: 'hill', grade, from: 0.23 * i, run: [0.3, 1, 2, 3][i % 4], seed: 10 + i});
  }
  for (const grade of [-0.3, -0.15, 0, 0.08, 0.15, 0.3]) for (let i = 0; i < 8; i++) ground.push({kind: 'ramp', grade, seed: 100 + i});
  let jump = [0], slack = [Infinity];
  for (const course of ground) {
    const moments = play(run, course, Array.from({length: Math.ceil(timing(course).end * rate)}, (_, i) => i / rate));
    const ws = moments.map(world), name = JSON.stringify(course);
    assert.ok(moments.every(m => m.hooves.every(h => h.reached)), name);
    ws.forEach((w, i) => {
      if (i > 1) for (let j = 0; j < 29; j++) {
        const change = size(w[j].at.map((x, k) => x - 2 * ws[i - 1][j].at[k] + ws[i - 2][j].at[k])) * rate;
        if (change > jump[0]) jump = [change, name];
      }
      for (const top of [9, 14]) {
        const [shoulder, elbow, , fetlock] = [0, 1, 2, 3].map(k => w[top + k].at);
        const left = size(sub(elbow, shoulder)) + size(sub(fetlock, elbow)) - size(sub(fetlock, shoulder));
        if (left < slack[0]) slack = [left, name];
      }
    });
  }
  t.diagnostic(`${ground.length} courses: largest change ${jump[0].toFixed(3)} m/s in 1/480 s (${jump[1]})`);
  t.diagnostic(`least slack ${(1000 * slack[0]).toFixed(1)} mm (${slack[1]})`);
  assert.ok(jump[0] < 0.25 && slack[0] > 0.005);
});

test('a seek gives the same bytes in any order', () => {
  const course = courses.hill, times = frames(course);
  for (const [target, run] of targets) {
    const order = times.map((_, i) => i).sort((a, b) => a * 0.618 % 1 - b * 0.618 % 1);
    const replied = play(run, course, order.map(i => times[i]));
    order.forEach((i, k) => assert.deepEqual(replied[k].raw, replies.hill[target][i].raw));
  }
});

test('the seed changes steps and nothing else', () => {
  const run = targets[1][1], times = frames(courses.flat);
  const [a, b] = [courses.flat, {seed: 4294967296}].map(c => play(run, c, times));
  assert.ok(a.some((m, i) => size(sub(m.hooves[0].target, b[i].hooves[0].target)) > 0.002));
  a.forEach((m, i) => {
    assert.deepEqual([m.distance, m.phase, m.activity], [b[i].distance, b[i].phase, b[i].activity]);
    m.hooves.forEach((h, foot) => assert.ok(size(sub(h.target, b[i].hooves[foot].target)) < 0.05));
  });
  for (let seed = 10; seed < 40; seed++) for (const grade of [-0.3, 0, 0.3]) {
    for (const m of play(run, {kind: 'ramp', grade, seed}, times.filter((_, i) => i % 12 === 0))) assert.ok(m.hooves.every(h => h.reached));
  }
});

test('it stands in the bind pose before and after', () => {
  for (const [target, run] of targets) {
    for (const time of [-Number.MAX_VALUE, -1.5e308, -1e300, -5, 12, 1e9, 1e300, 1.5e308, Number.MAX_VALUE]) {
      const [m] = play(run, {seed: 9}, [time]);
      good(m);
      assert.equal(m.activity, 0, `${target} t=${time}`);
      assert.ok(m.hooves.every(h => h.planted && h.reached), `${target} t=${time}`);
      world(m).forEach(({at}, j) => assert.ok(size(sub(sub(at, m.actor), landmarks[j])) < 0.03, `${target} joint ${j}`));
    }
  }
  const run = targets[1][1];
  const [once] = play(run, {second: 0, start: 2}, [1e4]), [shifted] = play(run, {second: 0}, [1e4]);
  assert.equal(once.distance, shifted.distance);
});

test('transition boundaries and valid plan extremes', () => {
  const boutLen = n => n === 0 ? 0 : n - 1 + LEAD[1] + SWING;
  for (const [target, run] of targets) {
    // Pre-start has all four hooves planted; Start lifts hind left; stops and ends land square.
    for (const start of [-1000, 0, 5, 1000]) {
      for (const period of [0.5, 0.7, 1.1, 1.3, 4.0]) {
        for (const first of [2, 4, 17, 10000]) {
          const course = {kind: 'flat', seed: 1, start, period, first, rest: 2, second: first};
          const stops = start + period * boutLen(first);
          const resumes = stops + 2;
          const ends = resumes + period * boutLen(first);
          const [before, atStart, atStop, atResume, atEnd] = play(run, course, [start - 1e-6, start, stops, resumes, ends]);
          for (const m of [before, atStart, atStop, atResume, atEnd]) good(m);
          assert.deepEqual(before.hooves.map(h => h.planted), [true, true, true, true], `${target} before`);
          assert.deepEqual(atStart.hooves.map(h => h.planted), [true, true, false, true], `${target} start`);
          assert.deepEqual(atStop.hooves.map(h => h.planted), [true, true, true, true], `${target} stop`);
          assert.equal(atStop.activity, 0, `${target} stop activity`);
          assert.equal(atStop.phase, boutLen(first), `${target} stop phase`);
          assert.deepEqual(atResume.hooves.map(h => h.planted), [true, true, false, true], `${target} resume`);
          assert.deepEqual(atEnd.hooves.map(h => h.planted), [true, true, true, true], `${target} end`);
          assert.equal(atEnd.activity, 0, `${target} end activity`);
          assert.equal(atEnd.phase, boutLen(first), `${target} end phase`);
        }
      }
    }

    // Rest = 0 joins two bouts continuously with strictly non-decreasing distance.
    for (const course of [
      {kind: 'flat', first: 2, rest: 0, second: 2, stride: 0.9, seed: 7},
      {kind: 'ramp', grade: 0.3, first: 4, rest: 0, second: 4, period: 0.5, seed: 7},
      {kind: 'hill', grade: 0.25, from: 1, run: 2, first: 4, rest: 0, second: 4, seed: 7},
      {kind: 'flat', first: 10000, rest: 0, second: 10000, stride: 0.9, seed: 7},
    ]) {
      const period = course.period || (1.1 + 0.5 * Math.abs(course.grade ?? 0));
      const join = period * boutLen(course.first);
      const dt = 1e-6;
      const ms = play(run, course, [join - dt, join, join + dt]);
      for (const m of ms) good(m);
      const ws = ms.map(world);
      assert.ok(ms[1].distance >= ms[0].distance && ms[2].distance >= ms[1].distance, `${target} non-monotone distance`);
      for (let j = 0; j < 29; j++) {
        assert.ok(size(sub(ws[1][j].at, ws[0][j].at)) < 1e-5, `${target} jump before join joint ${j}`);
        assert.ok(size(sub(ws[2][j].at, ws[1][j].at)) < 1e-5, `${target} jump after join joint ${j}`);
      }
      assert.deepEqual(ms[1].hooves.map(h => h.planted), [true, true, false, true], `${target} join lift`);
    }

    // Hills with large negative start avoid cancellation and overflow.
    for (const from of [-1e20, -1e308, -Number.MAX_VALUE]) {
      const [m] = play(run, {kind: 'hill', grade: 0.25, from, run: 2, seed: 1}, [2]);
      good(m);
      assert.equal(m.actor[1], 0.5, `${target} hill from=${from}`);
      assert.ok(m.hooves.every(h => h.reached), `${target} hill from=${from}`);
    }

    // Single bout, zero-run hill, and tiny stride all succeed cleanly.
    for (const course of [
      {kind: 'ramp', grade: 0.3, first: 2, rest: 3, second: 0, seed: 7},
      {kind: 'hill', grade: 0.3, from: 0, run: 0, first: 2, rest: 0, second: 2, seed: 7},
      {kind: 'flat', stride: 1e-12, first: 2, rest: 0, second: 2, seed: 7},
    ]) {
      const [m] = play(run, course, [1.5]);
      good(m);
      assert.ok(m.hooves.every(h => h.reached), `${target} ${JSON.stringify(course)}`);
    }
  }
});

test('schedule methods and ground helpers handle boundary plans', () => {
  writeFileSync(join(dir, 'schedule_check.kern'), `module schedcheck
import "gait"
import "std/math"

func main() -> i32 {
    single := gait.Walk(gait.Flat(), 1u64, 4u32, 3.0f64, 0u32)
    if single.ends() != single.stops() { return 1i32 }
    if single.distance(single.stops()) != single.distance(single.ends() + 10.0f64) { return 2i32 }

    two := gait.Walk(gait.Flat(), 7u64, 2u32, 0.0f64, 2u32)
    if two.resumes() != two.stops() { return 3i32 }
    d0 := two.distance(two.stops() - 0.000001f64)
    d1 := two.distance(two.stops())
    d2 := two.distance(two.stops() + 0.000001f64)
    if d1 < d0 || d2 < d1 { return 4i32 }

    hill := gait.Hill(0.25f64, -100000000000000000000.0f64, 2.0f64)
    if math.abs(hill.height(-1.0f64) - 0.5f64) > 0.000000000001f64 { return 5i32 }
    if hill.grade_at(-1.0f64) != 0.0f64 { return 6i32 }
    return 0i32
}
`);
  compile('run', 'schedule_check.kern');
});

test('fore-leg IK handles coincident, collinear, unequal, and tiny-bone rigs', () => {
  const clone = fn => joints.map((j, i) => {
    const c = {parent: j.parent, move: [...j.move], turn: [...j.turn]};
    fn(c, i);
    return c;
  });
  const baseRig = clone((c, i) => {
    if (i === 0) c.move = [0, 0.25, 0];
    if (i === 1 || i === 2 || i === 9) c.move = [0, 0, 0];
    if (i === 10) c.move = [0, -0.2, 0];
    if (i === 11) c.move = [0, 0.1, 0];
    if (i === 12) c.move = [0, 0.1, 0];
    if (i === 13) c.move = [0, -0.25, 0];
    if (i === 19 || i === 24) c.move[2] = 0.5;
  });
  const [probe] = play(targets[0][1], {seed: 1}, [-10], {rig: baseRig});
  const exactWhereX = probe.hooves[0].target[0];
  const exactWhereZ = probe.hooves[0].target[2];
  const exactBreathY = world(probe)[0].at[1] - 0.25;

  // 1. Exact fetlock == shoulder, both a == reach and a != reach.
  const coincidentEqual = clone((c, i) => {
    c.move = [...baseRig[i].move];
    if (i === 10) c.move = [-exactWhereX / 2, -0.2, -exactWhereZ / 2];
    if (i === 11) c.move = [-exactWhereX / 4, 0.1, -exactWhereZ / 4];
    if (i === 12) c.move = [-exactWhereX / 4, 0.1, -exactWhereZ / 4];
    if (i === 13) c.move = [0, -(0.25 + exactBreathY), 0];
  });
  const coincidentUnequal = clone((c, i) => {
    c.move = [...baseRig[i].move];
    if (i === 10) c.move = [0, -0.3, 0];
    if (i === 11) c.move = [-exactWhereX, 0.15, 0];
    if (i === 12) c.move = [0, 0.15, -exactWhereZ];
    if (i === 13) c.move = [0, -(0.25 + exactBreathY), 0];
  });

  // 2. Collinear fetlock - shoulder purely along -Z (parallel to elbow pole).
  const [stdBase] = play(targets[0][1], {seed: 1}, [-10]);
  const scatterX = stdBase.hooves[0].target[0] - landmarks[13][0];
  const scatterZ = stdBase.hooves[0].target[2] - landmarks[13][2];
  const breathY = world(stdBase)[0].at[1] - joints[0].move[1];
  const curShY = joints[0].move[1] + breathY + joints[1].move[1] + joints[2].move[1] + joints[9].move[1];
  const collinearZ = clone((c, i) => {
    if (i === 9) c.move[1] += (-joints[13].move[1] - curShY);
    if (i === 10) c.move = [0, -0.25, 0];
    if (i === 11) c.move = [-scatterX / 2, 0.125, (-0.35 - scatterZ) / 2];
    if (i === 12) c.move = [-scatterX / 2, 0.125, (-0.35 - scatterZ) / 2];
  });

  // 3. Unequal forearm/cannon whose bind |b2+b3|*(1-0.14*fold) falls below |l2-l3|.
  const unequalFore = clone((c, i) => {
    if (i === 11) c.move = [0, -0.42, 0];
    if (i === 12) c.move = [0, -0.02, 0];
  });

  // 4. Folded bind (b2 + b3 == 0) and tiny/subnormal fore-leg bones.
  const foldedBind = clone((c, i) => {
    if (i === 11) c.move = [0, -0.2, 0];
    if (i === 12) c.move = [0, 0.2, 0];
  });
  const tinyFore = clone((c, i) => {
    if (i >= 10 && i <= 13) c.move = c.move.map(x => x * 1e-160);
  });
  const subnormalUpper = clone((c, i) => {
    if (i === 10) c.move = [0, -1e-320, 0];
  });

  for (const [target, run] of targets) {
    for (const [label, rig] of [
      ['coincident a==reach', coincidentEqual],
      ['coincident a!=reach', coincidentUnequal],
      ['collinear Z', collinearZ],
    ]) {
      const [m] = play(run, {seed: 1}, [-10], {rig});
      good(m);
      const w = world(m);
      assert.ok(m.hooves[0].reached && m.hooves[0].residual === 0, `${target} ${label}`);
      assert.ok(size(sub(w[13].at, m.hooves[0].target)) < 1e-12, `${target} ${label} tip error`);
    }

    const aLen = size(unequalFore[10].move), maxReach = aLen + 0.44;
    for (const m of play(run, {seed: 1}, Array.from({length: 60}, (_, i) => i / 30), {rig: unequalFore})) {
      good(m);
      const w = world(m), h = m.hooves[0];
      const sh = w[9].at, fe = w[12].at, tip = w[13].at;
      const goalDist = size(sub(sub(h.target, sub(tip, fe)), sh));
      if (goalDist < maxReach - 1e-9) {
        assert.ok(h.reached && h.residual === 0, `${target} unequalFore reachable frame`);
      }
      assert.ok(Math.abs(size(sub(tip, h.target)) - h.residual) < 1e-9, `${target} unequalFore residual`);
    }

    for (const [label, rig] of [['foldedBind', foldedBind], ['tinyFore', tinyFore], ['subnormalUpper', subnormalUpper]]) {
      const [m] = play(run, {seed: 1}, [1], {rig});
      good(m);
      const w = world(m), h = m.hooves[0];
      assert.ok(Math.abs(size(sub(w[13].at, h.target)) - h.residual) < 1e-9, `${target} ${label} residual`);
    }
  }
});

test('an unreachable hoof is reported, not hidden', () => {
  const tall = joints.map((j, i) => i ? j : {...j, move: [0, 1.8, 0.34]});
  for (const [target, run] of targets) for (const m of play(run, courses.ramp, frames(courses.ramp), {rig: tall})) {
    good(m);
    const w = world(m);
    for (const hoof of m.hooves) {
      assert.ok(!hoof.reached && hoof.residual > 0.5, target);
      assert.ok(Math.abs(size(sub(w[hoof.joint].at, hoof.target)) - hoof.residual) < 1e-9);
    }
  }
});

test('errors leave the destination alone', () => {
  const swap = (j, change) => joints.map((old, i) => i === j ? {...old, ...change} : old);
  const cases = [
    ...[{kind: 'ramp', grade: 0.31}, {kind: 'ramp', grade: NaN}, {kind: 'hill', grade: 0.1, run: -1}, {kind: 'hill', from: Infinity},
      {first: 0}, {first: 1}, {first: 10001}, {second: 1}, {second: 10001}, {rest: -1}, {rest: NaN}, {start: Infinity},
      {start: 1e308, rest: 1e308}, {period: 0.49}, {period: 5}, {period: NaN}, {stride: -1}, {stride: 0.91}, {stride: NaN}].map(course => [1, -1, course]),
    [2, -1, {}, NaN], [2, -1, {}, Infinity],
    [3, -1, {}, 1, {rig: []}], [3, -1, {}, 1, {rig: joints.slice(1)}], [3, -1, {}, 1, {rig: [...joints, joints[28]]}],
    [3, -1, {}, 1, {rig: swap(4, {move: [NaN, 0, 0]})}],
    [4, 5, {}, 1, {rig: swap(5, {parent: 3})}], [4, 7, {}, 1, {rig: swap(7, {turn: [0, 1, 0, 0]})}],
    [4, 21, {}, 1, {rig: swap(21, {move: [0, 0, 0]})}],
    [5, -1, {}, 1, {room: 28}], [5, -1, {}, 1, {room: 0}],
  ];
  for (const [target, run] of targets) for (const [code, fault, course, time = 1, options] of cases) {
    const [m] = play(run, course, [time], options);
    assert.deepEqual([m.code, m.fault], [code, fault], `${target} ${JSON.stringify([course, options?.room])}`);
    assert.ok(m.raw.slice(2).every(x => x === SENTINEL));
  }
});

test('10,000 steps in the same memory', () => {
  // harness.mjs checks the Wasm memory and the native allocation count.
  const times = Array.from({length: 10000}, (_, i) => i / 60), course = {...courses.ramp, first: 60, second: 60};
  for (const [, run] of targets) for (const m of play(run, course, times)) good(m);
});

test('the example in README.md compiles', () => {
  const text = readFileSync(join(root, 'examples/web-graphics/wildlife/gait/README.md'), 'utf8');
  const code = text.match(/```kern\n([^]*?)```/)[1];
  writeFileSync(join(dir, 'readme.kern'), `${code}\nfunc main() -> i32 { return 0i32 }\n`);
  compile('check', '--human', 'readme.kern');
});
