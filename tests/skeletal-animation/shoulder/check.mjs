// Checks that the forelegs stay joined to the doe through the whole walk.
//
//     node tests/skeletal-animation/shoulder/check.mjs
//
// It poses the wildlife scene's own rig and plan at 60 frames a second: four
// strides, the stop, the rest and four strides more. The shoulder blade stands
// proud of the ribs in the bind mesh. That ridge is styling and not a gap, so
// it is measured against the bind mesh: it may not grow. Folds lower on the
// leg open and close as it swings and are not held.
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {cpSync, mkdtempSync, readFileSync, rmSync, writeFileSync} from 'node:fs';
import {availableParallelism, tmpdir} from 'node:os';
import {join, resolve} from 'node:path';
import {Worker, isMainThread, parentPort, workerData} from 'node:worker_threads';
import {openDoe} from '../attachments/doe.mjs';
import {at, solid} from '../attachments/solid.mjs';
import {loops} from './loops.mjs';

const frames = 781, blade = 0.73, growth = 3;  // m above the soles, mm

if (isMainThread) await run(); else parentPort.postMessage(await inspect(workerData));

function build() {
  const here = import.meta.dirname, root = resolve(here, '../../..');
  const dir = mkdtempSync(join(tmpdir(), 'kern-shoulder-'));
  try {
    const kern = process.env.KERN || join(dir, 'kern');
    if (!process.env.KERN) execFileSync('go', ['build', '-o', kern, './cmd/kern'], {cwd: root, stdio: 'inherit'});
    for (const name of ['anatomy', 'attention', 'binding', 'gait', 'rig']) {
      cpSync(join(root, 'examples/web-graphics/wildlife', name), join(dir, name), {recursive: true});
    }
    cpSync(join(here, 'probe.kern'), join(dir, 'probe.kern'));
    writeFileSync(join(dir, 'kern.mod'), JSON.stringify({entry: 'probe.kern', target: 'wasm32', stack_bytes: 2097152,
      caps: {probe: ['unsafe', 'ffi'], scene: ['unsafe']}}));
    execFileSync(kern, ['build', '--opt=release', '-o', 'doe.wasm'],
      {cwd: dir, env: {...process.env, KERN_ROOT: root}, stdio: ['ignore', 'ignore', 'inherit']});
    return readFileSync(join(dir, 'doe.wasm'));
  } finally { rmSync(dir, {recursive: true, force: true}); }
}

async function inspect({probe, first, step}) {
  const doe = await openDoe(probe);
  const main = region => doe.shells.filter(s => s.region === region).reduce((a, b) => b.vertices.size > a.vertices.size ? b : a);
  const trunk = main(1), neck = main(3);
  const legs = [['left', main(9), -1], ['right', main(14), 1]].map(([name, shell, out]) => {
    const upper = [...new Set([...shell.vertices].map(i => doe.group[i]))].filter(i => at(doe.bind, i)[1] > blade);
    assert(upper.length > 50, `${name} shoulder: no blade`);
    return {name, shell, out, upper};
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
  for (const leg of legs) {
    joined(leg, doe.bind, 'in the bind mesh');
    leg.rest = ridge(leg, doe.bind);
    leg.worst = leg.rest;
  }

  for (let frame = first; frame < frames; frame += step) {
    const v = doe.at(frame / 60), where = `at frame ${frame}`;
    assert.equal(loops(neck, trunk, v, doe.group), 1, `neck and trunk ${where}`);
    for (const leg of legs) {
      joined(leg, v, where);
      for (const {v: abc} of leg.shell.triangles) {
        const [a, b, c] = abc.map(i => at(v, i)), e = b.map((x, k) => x - a[k]), f = c.map((x, k) => x - a[k]);
        const n = [e[1]*f[2]-e[2]*f[1], e[2]*f[0]-e[0]*f[2], e[0]*f[1]-e[1]*f[0]];
        assert(abc.reduce((s, i) => s + n[0]*v[i*6+3] + n[1]*v[i*6+4] + n[2]*v[i*6+5], 0) > 0, `${leg.name} triangle ${abc} turned over ${where}`);
      }
      // The ridge moves slowly and costs more to measure.
      if (frame % 5 === 0) leg.worst = Math.max(leg.worst, held(leg, v, where));
    }
  }

  // The checks must be able to fail: move a leg off its shoulder.
  if (first === 0) for (const leg of legs) {
    const moved = (x, y) => {
      const v = doe.at(0.5);
      for (const i of leg.shell.vertices) { v[i*6] += x * leg.out; v[i*6+1] += y; }
      return v;
    };
    assert.throws(() => joined(leg, moved(0.3, 0), ''), /in 0 loops/, `${leg.name}: a lost leg went unnoticed`);
    assert.throws(() => held(leg, moved(0.01, 0), ''), /stands out/, `${leg.name}: a loose blade went unnoticed`);
    if (leg.name === 'left') assert.throws(() => joined(leg, moved(0, -0.015), ''), /in 2 loops/, 'a second opening went unnoticed');
  }
  return legs.map(({name, rest, worst}) => ({name, rest, worst}));
}

async function run() {
  const probe = build(), step = Math.min(4, Math.max(1, availableParallelism() - 1));
  const results = await Promise.all(Array.from({length: step}, (_, first) => new Promise((done, fail) => {
    const worker = new Worker(new URL(import.meta.url), {workerData: {probe, first, step}});
    worker.once('message', done).once('error', fail).once('exit', code => fail(Error(`worker ${first} ended early with ${code}`)));
  })));
  for (const i of [0, 1]) {
    const {name, rest} = results[0][i], worst = Math.max(...results.map(r => r[i].worst));
    console.log(`${name} blade stands out ${rest.toFixed(1)} mm at rest and at most ${worst.toFixed(1)} mm walking`);
  }
  console.log(`PASS ${frames} frames, each foreleg joined in one loop to trunk and neck`);
}
