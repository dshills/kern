// The page's main thread in one measurement. chrome.mjs fills the two file
// inputs and calls measure once in a fresh browser. The arrangements are
// those of ../worker/bench.mjs:
//
//     same      build and pick on this thread
//     clone     a worker builds and picks; it gets a copy of the mesh
//     transfer  the same, but this thread gives its mesh away
//     handback  a worker builds from a copy and transfers the tree back;
//               this thread copies it into a module of its own and picks
//
// measure returns times in ms of wall clock. It leaves the same bytes as
// bench.mjs in window.output: the tree, the answers to all rays (both sides,
// then fronts), the answers to the first SINGLES rays asked one at a time
// (same order), and the first answer.
import {Picker, encode} from '../worker/picker.mjs';
import {now} from './clock.mjs';

const ROUNDS = 4, PASSES = 8, WARM = 30, IDLE = 60, SKEW = 1, SIDE = 1;
const mark = document.querySelector('#mark');
const bytesOf = id => document.querySelector(id).files[0].arrayBuffer();

// Notes the start of every animation frame. Each frame also moves the mark,
// so that there is something to present.
const frames = [];
let wanted = null;
function frame() {
  frames.push(now());
  mark.style.transform = `translateX(${frames.length % 200}px)`;
  if (wanted && frames.length >= wanted.count) { wanted.resolve(); wanted = null; }
  requestAnimationFrame(frame);
}
const moreFrames = n => new Promise(resolve => { wanted = {count: frames.length + n, resolve}; });

// A turn of the event loop of its own.
function turn() {
  return new Promise(resolve => {
    const {port1, port2} = new MessageChannel();
    port1.onmessage = () => { port1.close(); resolve(); };
    port2.postMessage(null);
  });
}

// The smallest step of the clock that shows within 20 ms.
function clockStep() {
  const end = performance.now() + 20;
  let last = performance.now(), least = Infinity;
  while (last < end) {
    const t = performance.now();
    if (t > last) least = Math.min(least, t - last);
    last = t;
  }
  return least;
}

let worker, picker, waiting, failure;
function start() {
  const url = URL.createObjectURL(new Blob([document.querySelector('#worker').textContent], {type: 'text/javascript'}));
  worker = new Worker(url);
  const fail = message => { failure = Error('the worker failed: ' + message); waiting?.reject(failure); };
  worker.onmessage = ({data}) => { const w = waiting; waiting = null; w.resolve(data); };
  worker.onerror = event => fail(event.message);
  worker.onmessageerror = () => fail('a message was unreadable');
}
function ask(message, transfer = []) {
  if (failure) throw failure;
  if (waiting) throw Error('one question at a time');
  return new Promise((resolve, reject) => { waiting = {resolve, reject}; worker.postMessage(message, transfer); });
}

window.measure = async (arrangement, pointerFirst, pointerCount, singles) => {
  if (!['same', 'clone', 'transfer', 'handback'].includes(arrangement) || !(pointerCount > 0) || !(singles >= pointerFirst + pointerCount))
    throw Error('measure: bad arguments');
  // What a page would hold: the module, and the mesh in two plain buffers.
  const module = new Uint8Array(await bytesOf('#module')), file = await bytesOf('#input');
  const [count, positionCount, total] = Array.from(new BigUint64Array(file, 0, 3), Number);
  const raysAt = 24 + 24 * positionCount, indicesAt = raysAt + 48 * total;
  if (file.byteLength !== indicesAt + 12 * count || singles > total) throw Error('not an input file');
  const positions = new Float64Array(file.slice(24, raysAt)), rays = new Float64Array(file.slice(raysAt, indicesAt)), indices = new Uint32Array(file.slice(indicesAt));
  const ray = i => Array.from(rays.subarray(6 * i, 6 * i + 6));
  const report = {arrangement, triangles: count, mesh_bytes: positions.byteLength + indices.byteLength,
    clock_step: clockStep(), isolated: crossOriginIsolated, visible: document.visibilityState};

  // The control: the frames of this page when it does nothing else.
  requestAnimationFrame(frame);
  await moreFrames(WARM);
  const idle = frames.length - 1;
  await moreFrames(IDLE);
  report.idle_frames = frames.slice(idle).map(t => t - frames[idle]);

  // ---- from a mesh to the first answer ----

  const first = ray(pointerFirst), phases = {};
  await moreFrames(1);
  await turn(); // the work starts in a task of its own, just after a frame
  const before = frames.length - 1, begun = now();
  let last = begun;
  const phase = (name, t = now()) => { phases[name] = t - last; last = t; };
  if (arrangement === 'same') {
    picker = new Picker(module, count);
    phase('open');
    const mesh = picker.load(positions, indices);
    phase('load');
    picker.build(mesh);
    phase('build');
  } else {
    start();
    phase('spawn');
    const transfer = arrangement === 'transfer' ? [positions.buffer, indices.buffer] : [];
    const asked = ask({kind: 'build', module, positions, indices, handBack: arrangement === 'handback'}, transfer);
    const posted = now();
    phase('post', posted);
    const reply = await asked, heard = now();
    // The two clocks may be a step or two apart. A time of the worker that
    // seems out of order is moved to its neighbour; more is an error.
    const there = (name, t) => {
      const fixed = Math.min(Math.max(t, last), heard);
      if (Math.abs(t - fixed) > SKEW && !(name === 'start' && t < posted)) throw Error(`the clocks are ${Math.abs(t - fixed)} ms apart at ${name}`);
      phase(name, fixed);
    };
    // the message waits for the worker to listen; only then does it travel
    there('start', reply.listening);
    there('deliver', reply.received);
    ['open', 'load', 'build', 'copy_out'].forEach((name, i) => there(name, reply.times[i + 1]));
    phase('notify', heard);
    if ((positions.length === 0) !== (arrangement === 'transfer')) throw Error('the mesh did not go as asked');
    if (arrangement === 'handback') {
      picker = new Picker(module, count);
      picker.adopt(reply.tree);
      phase('adopt');
    }
  }
  report.ready = last - begun;
  const off = !picker;
  const query = (r, fronts) => off ? ask({kind: 'pick', ray: r, fronts}).then(reply => reply.answer) : picker.pick(r, fronts);
  const firstAnswer = await query(first, SIDE);
  report.first_answer = now() - begun;
  await moreFrames(2);
  report.phases = phases;
  // from the last frame before the work to the first after the answer
  const after = frames.findIndex(t => t >= begun + report.first_answer);
  report.frames = frames.slice(before, after + 1).map(t => t - begun);

  // ---- every answer, and the tree ----

  const everything = off ? (await ask({kind: 'all', rays})).answers : picker.pickAll(rays);
  const tree = off ? (await ask({kind: 'tree'})).tree : picker.tree();
  if (arrangement === 'handback') worker.terminate(); // its work is done
  const asked = [];
  for (const fronts of [0, 1]) for (let i = 0; i < singles; i++) asked.push(encode(await query(ray(i), fronts)));
  window.output = new Blob([tree.nodes, tree.triangles, everything, ...asked, encode(firstAnswer)]);

  // ---- single queries, one at a time and back to back ----

  // The clock is too coarse for one of them, so a round is timed whole.
  const pointer = Array.from({length: pointerCount}, (_, i) => ray(pointerFirst + i));
  const expected = asked.slice(SIDE * singles + pointerFirst, SIDE * singles + pointerFirst + pointerCount);
  async function round() {
    const answers = [], n = PASSES * pointerCount, begun = now();
    if (off) for (let i = 0; i < n; i++) answers.push((await ask({kind: 'pick', ray: pointer[i % pointerCount], fronts: SIDE})).answer);
    else for (let i = 0; i < n; i++) answers.push(picker.pick(pointer[i % pointerCount], SIDE));
    const time = now() - begun;
    answers.forEach((a, i) => { if (encode(a).some((x, k) => x !== expected[i % pointerCount][k])) throw Error(`timed ray ${i} was answered differently`); });
    return time / n;
  }
  await round(); // lets the engine hand over its better code
  report.query = [];
  for (let i = 0; i < ROUNDS; i++) { await moreFrames(2); report.query.push(await round()); }
  if (off) worker.terminate();
  return report;
};
