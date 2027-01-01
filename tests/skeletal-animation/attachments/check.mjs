// Checks that the doe's parts stay attached through the whole gesture.
//
//     node tests/skeletal-animation/attachments/check.mjs
//
// The doe is overlapping closed shells. A gap would open where the root of
// one comes out of its neighbour, and clipping shows as skin that was outside
// at rest and has sunk in. Both are signed distances between posed shells.
// The gesture is checked alone, and then over the walk, stop and idle clips.
import assert from 'node:assert/strict';
import {availableParallelism} from 'node:os';
import {Worker, isMainThread, parentPort, workerData} from 'node:worker_threads';
import {buildProbe, openDoe} from './doe.mjs';
import {at, reaches, solid} from './solid.mjs';

// The main thread builds the probe once. Each worker checks some of the
// poses, and the first also proves that the checks can fail.
const probe = isMainThread ? buildProbe() : workerData.probe;
const doe = await openDoe(probe);
const inspected = [0, 0.4, 1, 1.8, 2.95];
const times = [...new Set([...inspected, ...Array.from({length: 31}, (_, i) => i / 10)])].sort((a, b) => a - b);
// On the scene's clock: a stride, the stop, listening, the restart, and the
// twitch of ears and tail while the doe stands at the end.
const every = (from, to, step) => Array.from({length: Math.round((to - from) / step) + 1}, (_, i) => +(from + i * step).toFixed(4));
const clipTimes = [...every(2.28, 3.2775, 0.1425), ...every(3.8, 5.6, 0.15), 5.7, 6.1, 6.6, 7.8, 8.1, 14.7, ...every(15.7, 16.4, 0.1)];
const poses = [...times.map(t => ({t, clips: false})), ...clipTimes.map(t => ({t, clips: true}))];
const mm = x => x * 1000;

// The largest shell of a region is the body part. The rest are details.
const main = region => doe.shells.filter(s => s.region === region).reduce((a, b) => b.vertices.size > a.vertices.size ? b : a);
const trunk = main(1), neck = main(3), skull = main(4), left = main(6), right = main(7), tail = main(8);
const details = doe.shells.filter(s => s.region === 4 && s !== skull);
assert.equal(details.length, 9, 'two orbits, eyes, lips and nostrils, and a nose');

const once = shell => [...new Set([...shell.vertices].map(i => doe.group[i]))];
const measure = (part, host, vertices) => {
  const outside = solid(host, vertices);
  return once(part).map(i => mm(outside(at(vertices, i))));
};

// slip is how far a vertex of the root may come out, sink how far one
// that was outside may go in, all in mm. Under the tail only the root is held:
// the rest of it lies against the rump and is meant to lift.
const joints = [
  {name: 'left ear in skull', part: left, host: skull, slip: 0.01, sink: 1, deep: 20},
  {name: 'right ear in skull', part: right, host: skull, slip: 0.01, sink: 1, deep: 20},
  {name: 'neck in skull', part: neck, host: skull, slip: 0.01, sink: 4, deep: 50},
  {name: 'skull in neck', part: skull, host: neck, slip: 2, sink: 2, deep: 55},
  {name: 'neck in trunk', part: neck, host: trunk, slip: 0.01, sink: 0.01, deep: 140},
  {name: 'tail in trunk', part: tail, host: trunk, slip: 0.01, sink: 1, deep: 30, root: p => p[1] > 0.88 && p[2] < 0.495},
];
// Nothing here touches at rest, and nothing may come to.
const apart = [
  ['left ear and neck', left, neck], ['right ear and neck', right, neck], ['ears', left, right],
  ['skull and trunk', skull, trunk], ['left ear and trunk', left, trunk], ['right ear and trunk', right, trunk],
  ['tail and left leg', tail, main(19)], ['tail and right leg', tail, main(24)],
  ...details.flatMap((d, i) => [[`detail ${i} and neck`, d, neck], [`detail ${i} and left ear`, d, left], [`detail ${i} and right ear`, d, right]]),
];

if (isMainThread) await run(); else inspect();

function inspect() {
  for (const j of joints) {
    j.rest = measure(j.part, j.host, doe.bind);
    j.held = once(j.part).map((i, n) => j.rest[n] < 0 && (!j.root || j.root(at(doe.bind, i))));
    assert(j.held.filter(Boolean).length >= 8, `${j.name}: no root at rest`);
  }

  // state returns the numbers of one pose, and check refuses a loose one.
  const state = (j, vertices) => {
    const now = measure(j.part, j.host, vertices);
    const worst = keep => now.reduce((w, d, i) => Math.max(w, keep(d, i)), 0);
    return {out: worst((d, i) => j.held[i] ? d : 0), in: worst((d, i) => j.rest[i] > 0 ? -d : 0),
      deep: -now.reduce((w, d, i) => j.held[i] ? Math.min(w, d) : w, 0)};
  };
  const check = (j, vertices, t) => {
    const s = state(j, vertices), where = `${j.name} at ${t} s`;
    assert(s.out <= j.slip, `${where}: root came out ${s.out.toFixed(2)} mm`);
    assert(s.in <= j.sink, `${where}: skin sank in ${s.in.toFixed(2)} mm`);
    assert(s.deep >= j.deep, `${where}: root only ${s.deep.toFixed(2)} mm deep`);
    return s;
  };

  const report = [];
  const restDetails = details.map(d => measure(d, skull, doe.bind));
  let worstSeam = 0, worstStretch = 1;
  for (const {t, clips} of workerData.poses) {
    const v = doe.at(t, clips);
    for (const j of joints) {
      const s = check(j, v, t);
      if (!clips && inspected.includes(t)) report.push({joint: j.name, seconds: t, 'root out mm': +s.out.toFixed(2), 'sunk mm': +s.in.toFixed(2), 'depth mm': +s.deep.toFixed(1)});
    }
    for (const [name, a, b] of apart) {
      assert(!reaches(a, b, v) && !reaches(b, a, v), `${name} touch at ${t} s`);
    }
    // Eyes, orbits, lips, nose and nostrils ride on the skull.
    details.forEach((d, n) => measure(d, skull, v).forEach((x, i) =>
      assert(Math.abs(x - restDetails[n][i]) < 0.01, `detail ${n} moved on the skull at ${t} s`)));
    // The two colours of a shell share an edge, which must not split.
    for (let i = 0; i < doe.count; i++) worstSeam = Math.max(worstSeam, mm(Math.hypot(...at(v, i).map((x, k) => x - at(v, doe.group[i])[k]))));
    assert(worstSeam < 0.001, `colour seam open by ${worstSeam} mm at ${t} s`);
    // No triangle turns over against its normals, and no skin tears or pinches.
    for (const {v: abc} of doe.triangles) {
      const [a, b, c] = abc.map(i => at(v, i)), e = b.map((x, k) => x - a[k]), f = c.map((x, k) => x - a[k]);
      const n = [e[1]*f[2]-e[2]*f[1], e[2]*f[0]-e[0]*f[2], e[0]*f[1]-e[1]*f[0]];
      assert(abc.reduce((s, i) => s + n[0]*v[i*6+3] + n[1]*v[i*6+4] + n[2]*v[i*6+5], 0) > 0, `triangle ${abc} turned over at ${t} s`);
      for (const [p, q] of [[0, 1], [1, 2], [2, 0]]) {
        const length = x => Math.hypot(...at(x, abc[p]).map((y, k) => y - at(x, abc[q])[k]));
        const ratio = length(v) / length(doe.bind);
        worstStretch = Math.max(worstStretch, ratio, 1 / ratio);
      }
    }
  }
  assert(worstStretch < 1.5, `an edge changed length by ${worstStretch}`);

  // The checks must be able to fail: pull each part away from its host.
  if (workerData.controls) {
  const pulled = (shell, offset) => {
    const v = doe.at(1);
    for (const i of shell.vertices) for (let k = 0; k < 3; k++) v[i*6+k] += offset[k];
    return v;
  };
  for (const [j, offset] of [[joints[0], [-0.01, 0.01, 0]], [joints[1], [0.01, 0.01, 0]], [joints[2], [0, -0.01, 0]],
    [joints[3], [0, 0.01, -0.01]], [joints[4], [0, 0.01, 0]], [joints[5], [0, 0, 0.02]]])
    assert.throws(() => check(j, pulled(j.part, offset), 1), /came out|sank in|deep/, `${j.name}: pulling it off went unnoticed`);
  }
  parentPort.postMessage({report, worstSeam, worstStretch});
}

async function run() {
  const workers = Math.min(4, Math.max(1, availableParallelism() - 1));
  const results = await Promise.all(Array.from({length: workers}, (_, n) => new Promise((done, fail) => {
    const worker = new Worker(new URL(import.meta.url), {workerData: {probe, controls: n === 0, poses: poses.filter((_, i) => i % workers === n)}});
    worker.once('message', done).once('error', fail).once('exit', code => fail(Error(`worker ${n} ended early with ${code}`)));
  })));
  const order = joints.map(j => j.name);
  console.table(results.flatMap(r => r.report).sort((a, b) => order.indexOf(a.joint) - order.indexOf(b.joint) || a.seconds - b.seconds));
  const worst = key => Math.max(...results.map(r => r[key]));
  console.log(`PASS ${times.length} poses of the gesture and ${clipTimes.length} over the clips, seams within ${worst('worstSeam').toFixed(4)} mm, edge length ratio at most ${worst('worstStretch').toFixed(3)}`);
}
