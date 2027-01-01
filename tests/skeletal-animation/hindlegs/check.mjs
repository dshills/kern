// Checks that the hind legs stay joined to the trunk, keep valid triangle
// orientation and all posed normals stay finite and unit length through the
// whole wildlife walk.
//
//     node tests/skeletal-animation/hindlegs/check.mjs
//
// It poses the wildlife scene's own rig and plan (rig.Pose) at 60 frames a
// second across all 781 frames: four strides, the stop, the rest and four
// strides more. The upper haunch stands slightly proud of the trunk in the
// bind mesh; measured against the bind mesh, that ridge must grow by less than 3 mm.
import assert from 'node:assert/strict';
import {availableParallelism} from 'node:os';
import {Worker, isMainThread, parentPort, workerData} from 'node:worker_threads';
import {openDoe} from '../attachments/doe.mjs';
import {at, solid} from '../attachments/solid.mjs';
import {loops} from '../shoulder/loops.mjs';
import {build, checkNormalControls, checkNormals, checkOrientation, frames, normalTolerance} from '../shoulder/probe.mjs';

const hip = 0.81, growth = 3;  // hip joint height (m above the soles), mm

if (isMainThread) await run(); else parentPort.postMessage(await inspect(workerData));

async function inspect({probe, first, step}) {
  const doe = await openDoe(probe);
  const main = region => doe.shells.filter(s => s.region === region).reduce((a, b) => b.vertices.size > a.vertices.size ? b : a);
  const trunk = main(1);
  const legs = [['left', 19, -1], ['right', 24, 1]].map(([name, region, out]) => {
    const shell = main(region);
    const hooves = doe.shells.filter(s => s.region === region && s !== shell);
    assert.equal(hooves.length, 1, `${name} hind leg: expected 1 hoof shell, got ${hooves.length}`);
    const upper = [...new Set([...shell.vertices].map(i => doe.group[i]))].filter(i => at(doe.bind, i)[1] > hip);
    assert(upper.length >= 40, `${name} hind leg: too few upper hip vertices (${upper.length})`);
    return {name, region, shell, hooves, out, upper, maxMove: 0};
  });
  const ridge = ({upper}, v) => {
    const outside = solid(trunk, v);
    return 1000 * Math.max(...upper.map(i => outside(at(v, i))));
  };
  const joined = ({name, shell}, v, where) => {
    const n = loops(shell, trunk, v, doe.group);
    assert.equal(n, 1, `${name} hind leg and trunk cross in ${n} loops ${where}`);
  };
  const held = (leg, v, where) => {
    const now = ridge(leg, v);
    assert(now - leg.rest < growth, `${leg.name} hip stands out ${now.toFixed(1)} mm, ${leg.rest.toFixed(1)} at rest, ${where}`);
    return now;
  };
  const checkLegTriangles = (leg, v, where) => {
    checkOrientation(leg.shell.triangles, v, `${leg.name} hind leg`, where);
    for (const hoof of leg.hooves) checkOrientation(hoof.triangles, v, `${leg.name} hind hoof`, where);
  };

  const bindNormal = checkNormals(doe, doe.bind, 'in the bind mesh');
  let posedNormal = 0, checked = 0;
  assert.equal(loops(legs[0].shell, legs[1].shell, doe.bind, doe.group), 0, 'hind legs cross in the bind mesh');
  for (const leg of legs) {
    joined(leg, doe.bind, 'in the bind mesh');
    checkLegTriangles(leg, doe.bind, 'in the bind mesh');
    leg.rest = ridge(leg, doe.bind);
    leg.worst = leg.rest;
  }

  for (let frame = first; frame < frames; frame += step) {
    const v = doe.at(frame / 60), where = `at frame ${frame}`;
    posedNormal = Math.max(posedNormal, checkNormals(doe, v, where));
    assert.equal(loops(legs[0].shell, legs[1].shell, v, doe.group), 0, `hind legs cross ${where}`);
    for (const leg of legs) {
      joined(leg, v, where);
      checkLegTriangles(leg, v, where);
      if (frame % 5 === 0) leg.worst = Math.max(leg.worst, held(leg, v, where));
      for (const i of leg.shell.vertices) {
        const k = i * 6;
        const move = Math.hypot(v[k] - doe.bind[k], v[k + 1] - doe.bind[k + 1], v[k + 2] - doe.bind[k + 2]);
        if (move > leg.maxMove) leg.maxMove = move;
      }
    }
    checked++;
  }

  // The checks must be able to fail: pull a hind leg off, flip or collapse a triangle, or corrupt normals.
  if (first === 0) {
    const sample = doe.at(0.5);
    checkNormalControls(doe, sample);
    for (const leg of legs) {
      const moved = (x, y) => {
        const v = sample.slice();
        for (const i of leg.shell.vertices) { v[i * 6] += x * leg.out; v[i * 6 + 1] += y; }
        return v;
      };
      assert.throws(() => joined(leg, moved(0.3, 0), ''), /in 0 loops/, `${leg.name}: a lost hind leg went unnoticed`);
      assert.throws(() => held(leg, moved(0.01, 0), ''), /stands out/, `${leg.name}: a loose hip went unnoticed`);
      if (leg.name === 'left') assert.throws(() => joined(leg, moved(0, -0.01), ''), /in [2-9]\d* loops/, 'extra hind leg opening went unnoticed');
      const [a, b] = leg.shell.triangles[0].v;
      const flipped = sample.slice();
      for (const i of leg.shell.triangles[0].v) {
        flipped[i * 6 + 3] = -flipped[i * 6 + 3];
        flipped[i * 6 + 4] = -flipped[i * 6 + 4];
        flipped[i * 6 + 5] = -flipped[i * 6 + 5];
      }
      assert.throws(() => checkLegTriangles(leg, flipped, 'control'), /turned over/, `${leg.name}: a flipped hind leg triangle went unnoticed`);
      const collapsed = sample.slice();
      collapsed[b * 6] = collapsed[a * 6]; collapsed[b * 6 + 1] = collapsed[a * 6 + 1]; collapsed[b * 6 + 2] = collapsed[a * 6 + 2];
      assert.throws(() => checkLegTriangles(leg, collapsed, 'control'), /collapsed/, `${leg.name}: a collapsed hind leg triangle went unnoticed`);
    }
  }
  return {legs: legs.map(({name, rest, worst, maxMove}) => ({name, rest, worst, maxMove})), bindNormal, posedNormal, checked};
}

async function run() {
  const probe = build('kern-hindlegs-'), step = Math.min(4, Math.max(1, availableParallelism() - 1));
  const results = await Promise.all(Array.from({length: step}, (_, first) => new Promise((done, fail) => {
    const worker = new Worker(new URL(import.meta.url), {workerData: {probe, first, step}});
    worker.once('message', done).once('error', fail).once('exit', code => fail(Error(`worker ${first} ended early with ${code}`)));
  })));
  assert.equal(results.reduce((s, r) => s + r.checked, 0), frames, 'did not check every frame');
  for (const i of [0, 1]) {
    const {name, rest} = results[0].legs[i];
    const worst = Math.max(...results.map(r => r.legs[i].worst));
    const maxMove = Math.max(...results.map(r => r.legs[i].maxMove));
    assert(maxMove > 0.1, `${name} hind leg barely moved (${maxMove.toFixed(3)} m)`);
    console.log(`${name} hip stands out ${rest.toFixed(1)} mm at rest and at most ${worst.toFixed(1)} mm walking (max excursion ${(maxMove * 1000).toFixed(0)} mm)`);
  }
  const posedNormal = Math.max(...results.map(r => r.posedNormal));
  const bindNormal = Math.max(...results.map(r => r.bindNormal));
  console.log(`PASS ${frames} frames, each hind leg joined in one loop to trunk with oriented triangles, all 5 parts normals unit within ${posedNormal.toExponential(2)} posed / ${bindNormal.toExponential(2)} bind (limit ${normalTolerance})`);
}
