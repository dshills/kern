// Checks the skinned hooves of the walking doe against
// specs/skeletal-animation R5 and R7: at most 10 mm of horizontal drift and
// 5 mm of penetration in full stance, with the hoof flat on the ground.
//
//     node --test tests/skeletal-animation/hoof/hoof.test.mjs
//
// The gait has its own test, which places a stand-in sole on the last joint
// of each leg. This one follows the 244 vertices of each hoof through the
// real mesh, weights, gait, skeleton and skin. A joint can be perfectly still
// while the hoof drawn around it turns.
//
// Needs Go, Node, clang and wasm-ld. See harness.mjs for KERN.
import test from 'node:test';
import assert from 'node:assert/strict';
import {decode, native, wasm} from './harness.mjs';

const RATE = 120, NAME = ['fore left', 'fore right', 'hind left', 'hind right'];
const DRIFT = 10, PENETRATION = 5, GAP = 5, TOUCH = 1; // mm
const ACTUAL = 0, CONTROL = 1, BIND = 2; // bindings of bridge.kern

// gait.Walk(ground, 7, 4, 3, 4): two bouts of 4 strides about 3 s of rest.
// The timing is written out again here so that it does not rest on Planted.
const LEAD = [0.2, 0.7, 0, 0.5], SWING = 0.38, STRIDES = 4, REST = 3;
const courses = {flat: 0, 'ramp 0.08': 0.08};
const timing = grade => {
  const period = 1.1 + 0.5 * grade, stop = period * (STRIDES - 1 + 0.7 + SWING);
  return {period, stop, resume: stop + REST, end: 2 * stop + REST};
};
const times = grade => Array.from({length: Math.ceil((timing(grade).end + 1) * RATE)}, (_, i) => i / RATE);
function stance(grade, t, foot, early = 0) {
  const {period, resume} = timing(grade);
  const since = (t >= resume ? t - resume : t) / period - LEAD[foot] + early;
  return since < 0 || since - Math.min(Math.floor(since), STRIDES - 1) >= SWING;
}

const targets = {'native': native(), 'wasm32': wasm()};
const bind = decode(targets.native([[0, 0, BIND]])[0]).hooves.map(h => h.points);
const sole = bind.map(points => points.flatMap((p, i) => Math.abs(p[1]) < 1e-6 ? [i] : []));
const play = (run, grade, binding) => run(times(grade).map(t => [grade, t, binding])).map(decode);

// measure follows each hoof through full stances and returns the worst of
// each quantity in mm, with the hoof and frame it was found at.
//   drift        a sole vertex, horizontally, from where it landed
//   slip         the same, for a vertex only while it touches the ground
//   penetration  any hoof vertex below the ground
//   gap          a sole vertex above the ground
//   float        the lowest vertex above the ground: the whole hoof is off it
//   joint        the tip joint, horizontally, from where it landed
// move changes a vertex before it is measured, to show that faults are caught.
function measure(grade, moments, {move = p => p, from = 0, to = Infinity} = {}) {
  const worst = Object.fromEntries(['drift', 'slip', 'penetration', 'gap', 'float', 'joint'].map(k => [k, {mm: 0}]));
  const far = (p, q) => 1000 * Math.hypot(p[0] - q[0], p[2] - q[2]);
  for (let foot = 0; foot < 4; foot++) {
    let landed = null, touched = new Map();
    moments.forEach((m, frame) => {
      const t = frame / RATE, note = (key, mm) => { if (mm > worst[key].mm) worst[key] = {mm, foot, frame}; };
      if (!stance(grade, t, foot) || t < from || t > to) { landed = null; touched.clear(); return; }
      const points = m.hooves[foot].points.map(p => move(p, frame)), tip = m.hooves[foot].tip;
      landed ??= {points, tip};
      const over = points.map(p => 1000 * (p[1] + grade * p[2]));
      for (const h of over) note('penetration', -h);
      note('float', Math.min(...over));
      note('joint', far(tip, landed.tip));
      for (const i of sole[foot]) {
        note('drift', far(points[i], landed.points[i]));
        note('gap', over[i]);
        if (over[i] > TOUCH) { touched.delete(i); continue; }
        if (!touched.has(i)) touched.set(i, points[i]);
        note('slip', far(points[i], touched.get(i)));
      }
    });
  }
  return worst;
}
const shown = ({mm, foot, frame}) => foot === undefined ? '0 mm'
  : `${mm.toFixed(3)} mm (${NAME[foot]}, frame ${frame}, ${(frame / RATE).toFixed(3)} s)`;
const within = (worst, key, limit) => assert.ok(worst[key].mm <= limit, `${key} ${shown(worst[key])}, limit ${limit} mm`);

test('the bind mesh has four hooves with flat soles on the ground', () => {
  bind.forEach((points, foot) => {
    assert.equal(points.length, 244);
    assert.equal(sole[foot].length, 50); // two digits, each a ring of 24 and its pole
    assert.ok(points.every(p => p[1] > -1e-6));
  });
});

const played = {};
for (const [target, run] of Object.entries(targets)) for (const [course, grade] of Object.entries(courses)) {
  test(`${target}, ${course}`, async t => {
    const moments = play(run, grade, ACTUAL), worst = measure(grade, moments);
    (played[course] ??= {})[target] = moments;
    for (const [key, value] of Object.entries(worst)) t.diagnostic(`${key} ${shown(value)}`);

    await t.test('every planted hoof is reached, on schedule', () => {
      moments.forEach((m, frame) => m.hooves.forEach((h, foot) => {
        const either = [-1e-9, 1e-9].map(early => stance(grade, frame / RATE, foot, early));
        assert.ok(either.includes(h.planted), `${NAME[foot]} at frame ${frame}`);
        assert.ok(h.reached, `${NAME[foot]} unreachable at frame ${frame}, residual ${h.residual} m`);
      }));
    });
    await t.test('R7: the tip joint stays put', () => within(worst, 'joint', DRIFT));
    await t.test('R7: no penetration over 5 mm', () => within(worst, 'penetration', PENETRATION));
    await t.test('some part of a planted hoof touches the ground', () => within(worst, 'float', TOUCH));
    await t.test('R7: no slip over 10 mm where the hoof touches', () => within(worst, 'slip', DRIFT));
    await t.test('R7: no sole vertex drifts over 10 mm in full stance', () => within(worst, 'drift', DRIFT));
    await t.test('R5: the sole lies on the ground in full stance', () => within(worst, 'gap', GAP));
    await t.test('R5: the sole lies on the ground at rest', t => {
      const {stop, resume} = timing(grade), rest = measure(grade, moments, {from: stop, to: resume});
      t.diagnostic(`gap ${shown(rest.gap)}`);
      within(rest, 'gap', GAP);
    });
  });
}

// The same poses with hooves rigid on the joint that the gait levels. This
// shows what the limits ask for and that the measurements can meet them. It
// is not a fix: the hoof then comes away from the pastern above it.
test('control: hooves that follow the sole joint meet every limit', () => {
  for (const grade of Object.values(courses)) {
    const worst = measure(grade, play(targets.native, grade, CONTROL));
    for (const value of Object.values(worst)) assert.ok(value.mm < 0.01, JSON.stringify(worst));
  }
});

test('control: a sliding and a sunken hoof are caught', () => {
  const grade = courses['ramp 0.08'], moments = play(targets.native, grade, CONTROL);
  const slid = measure(grade, moments, {move: ([x, y, z], frame) => [x + 0.0005 * frame, y, z]});
  assert.ok(slid.drift.mm > DRIFT && slid.slip.mm > DRIFT);
  const sunk = measure(grade, moments, {move: ([x, y, z]) => [x, y - 0.006, z]});
  assert.ok(sunk.penetration.mm > PENETRATION && sunk.drift.mm < 0.01);
});

test('native and wasm32 agree to 1e-5 m', t => {
  let most = 0;
  for (const by of Object.values(played)) by.native.forEach((m, i) => m.raw.forEach((x, k) => {
    most = Math.max(most, Math.abs(x - by.wasm32[i].raw[k]));
  }));
  t.diagnostic(`largest difference ${most.toExponential(2)}`);
  assert.ok(Object.keys(played).length === 2 && most <= 1e-5);
});
