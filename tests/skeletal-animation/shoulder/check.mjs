// Checks that the forelegs stay joined to the doe and never fold through
// themselves, and that all posed normals stay finite and unit length through
// the whole walk.
//
//     node tests/skeletal-animation/shoulder/check.mjs
//
// It poses the wildlife scene's own rig and plan at 60 frames a second: four
// strides, the stop, the rest and four strides more. The shoulder blade stands
// proud of the ribs in the bind mesh. That ridge is styling and not a gap, so
// it is measured against the bind mesh: it may not grow. Folds lower on the
// leg may open and close as it swings, but the skin may not pass through
// itself. The elbow once did so for a few frames in mid swing, so every frame
// is checked.
import assert from 'node:assert/strict';
import {availableParallelism} from 'node:os';
import {Worker, isMainThread, parentPort, workerData} from 'node:worker_threads';
import {openDoe} from '../attachments/doe.mjs';
import {at, solid} from '../attachments/solid.mjs';
import {loops, selfCrossings} from './loops.mjs';
import {build, checkNormalControls, checkNormals, checkOrientation, frames, normalTolerance} from './probe.mjs';

const blade = 0.73, elbow = 0.531, growth = 3;  // m above the soles, and mm

if (isMainThread) await run(); else parentPort.postMessage(await inspect(workerData));

async function inspect({probe, first, step}) {
  const doe = await openDoe(probe);
  const main = region => doe.shells.filter(s => s.region === region).reduce((a, b) => b.vertices.size > a.vertices.size ? b : a);
  const trunk = main(1), neck = main(3);
  const legs = [['left', main(9), -1], ['right', main(14), 1]].map(([name, shell, out]) => {
    const upper = [...new Set([...shell.vertices].map(i => doe.group[i]))].filter(i => at(doe.bind, i)[1] > blade);
    assert(upper.length > 50, `${name} shoulder: no blade`);
    return {name, shell, out, upper, folded: []};
  });
  const ridge = ({upper}, v) => {
    const hosts = [solid(trunk, v), solid(neck, v)];
    return 1000 * Math.max(...upper.map(i => Math.min(...hosts.map(outside => outside(at(v, i))))));
  };
  const joined = ({name, shell}, v, where) => {
    for (const [host, other] of [['trunk', trunk], ['neck', neck]]) {
      const n = loops(shell, other, v, doe.group);
      assert.equal(n, 1, `${name} leg and ${host} cross in ${n} loops ${where}`);
    }
  };
  const held = (leg, v, where) => {
    const now = ridge(leg, v);
    assert(now - leg.rest < growth, `${leg.name} blade stands out ${now.toFixed(1)} mm, ${leg.rest.toFixed(1)} at rest, ${where}`);
    return now;
  };

  const crossings = ({shell}, v) => selfCrossings(shell.triangles, v, doe.group);

  const bindNormal = checkNormals(doe, doe.bind, 'in the bind mesh');
  let posedNormal = 0, checked = 0;
  for (const leg of legs) {
    joined(leg, doe.bind, 'in the bind mesh');
    checkOrientation(leg.shell.triangles, doe.bind, leg.name, 'in the bind mesh');
    assert.equal(crossings(leg, doe.bind), 0, `${leg.name} leg passes through itself in the bind mesh`);
    leg.rest = ridge(leg, doe.bind);
    leg.worst = leg.rest;
  }

  for (let frame = first; frame < frames; frame += step) {
    const v = doe.at(frame / 60), where = `at frame ${frame}`;
    posedNormal = Math.max(posedNormal, checkNormals(doe, v, where));
    assert.equal(loops(neck, trunk, v, doe.group), 1, `neck and trunk ${where}`);
    for (const leg of legs) {
      joined(leg, v, where);
      checkOrientation(leg.shell.triangles, v, leg.name, where);
      if (crossings(leg, v)) leg.folded.push(frame);
      // The ridge moves slowly and costs more to measure.
      if (frame % 5 === 0) leg.worst = Math.max(leg.worst, held(leg, v, where));
    }
    checked++;
  }

  // The checks must be able to fail: move a leg off its shoulder or corrupt normals.
  if (first === 0) {
    const sample = doe.at(0.5);
    checkNormalControls(doe, sample);
    for (const leg of legs) {
      const moved = (x, y) => {
        const v = sample.slice();
        for (const i of leg.shell.vertices) { v[i*6] += x * leg.out; v[i*6+1] += y; }
        return v;
      };
      assert.throws(() => joined(leg, moved(0.3, 0), ''), /in 0 loops/, `${leg.name}: a lost leg went unnoticed`);
      assert.throws(() => held(leg, moved(0.01, 0), ''), /stands out/, `${leg.name}: a loose blade went unnoticed`);
      if (leg.name === 'left') assert.throws(() => joined(leg, moved(0, -0.015), ''), /in 2 loops/, 'a second opening went unnoticed');
      // Push the front of the elbow out through the back of the leg.
      const front = [...leg.shell.vertices].filter(i => Math.abs(at(doe.bind, i)[1] - elbow) < 0.03)
        .reduce((a, b) => at(doe.bind, b)[2] < at(doe.bind, a)[2] ? b : a);
      const pushed = sample.slice();
      for (const i of leg.shell.vertices) if (doe.group[i] === doe.group[front]) pushed[i*6+2] += 0.3;
      assert.equal(crossings(leg, sample), 0, `${leg.name}: the sample is already folded`);
      assert(crossings(leg, pushed) > 0, `${leg.name}: a fold through the elbow went unnoticed`);
      const flipped = sample.slice();
      for (const i of leg.shell.triangles[0].v) { flipped[i*6+3] = -flipped[i*6+3]; flipped[i*6+4] = -flipped[i*6+4]; flipped[i*6+5] = -flipped[i*6+5]; }
      assert.throws(() => checkOrientation(leg.shell.triangles, flipped, leg.name, 'control'), /turned over/, `${leg.name}: a flipped triangle went unnoticed`);
    }
  }
  return {legs: legs.map(({name, rest, worst, folded}) => ({name, rest, worst, folded})), bindNormal, posedNormal, checked};
}

async function run() {
  const probe = build('kern-shoulder-'), step = Math.min(4, Math.max(1, availableParallelism() - 1));
  const results = await Promise.all(Array.from({length: step}, (_, first) => new Promise((done, fail) => {
    const worker = new Worker(new URL(import.meta.url), {workerData: {probe, first, step}});
    worker.once('message', done).once('error', fail).once('exit', code => fail(Error(`worker ${first} ended early with ${code}`)));
  })));
  assert.equal(results.reduce((s, r) => s + r.checked, 0), frames, 'did not check every frame');
  for (const i of [0, 1]) {
    const {name, rest} = results[0].legs[i], worst = Math.max(...results.map(r => r.legs[i].worst));
    console.log(`${name} blade stands out ${rest.toFixed(1)} mm at rest and at most ${worst.toFixed(1)} mm walking`);
  }
  const folded = [0, 1].map(i => [results[0].legs[i].name, results.flatMap(r => r.legs[i].folded).sort((a, b) => a - b)])
    .filter(([, at]) => at.length).map(([name, at]) => `${name} leg passes through itself at frames ${at.join(', ')}`);
  assert(!folded.length, folded.join('; '));
  const posedNormal = Math.max(...results.map(r => r.posedNormal));
  const bindNormal = Math.max(...results.map(r => r.bindNormal));
  console.log(`PASS ${frames} frames, each foreleg joined in one loop to trunk and neck and clear of itself, all 5 parts normals unit within ${posedNormal.toExponential(2)} posed / ${bindNormal.toExponential(2)} bind (limit ${normalTolerance})`);
}
