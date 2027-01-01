// The main thread of one measurement, in a fresh process.
//
//     node bench.mjs MODULE INPUT OUTPUT ARRANGEMENT POINTER_FIRST POINTER_COUNT SINGLES
//
// MODULE is ../wasm/pick.kern for wasm32, INPUT the file of ../wasm/rays.mjs.
//
//     same      build and pick on this thread
//     clone     a worker builds and picks; it gets a copy of the mesh
//     transfer  the same, but this thread gives its mesh away
//     handback  a worker builds from a copy and transfers the tree back;
//               this thread copies it into a module of its own and picks
//
// It prints one line of JSON, with times in ms of wall clock. OUTPUT gets the
// tree, the answers to all rays (both sides, then fronts), the answers to the
// first SINGLES rays asked one at a time (same order), and the first answer.
import {readFileSync, writeFileSync} from 'node:fs';
import {setTimeout as sleep} from 'node:timers/promises';
import {Worker} from 'node:worker_threads';
import {now} from './clock.mjs';
import {Picker, encode} from './picker.mjs';

const ROUNDS = 4, PACED = 128, PACE = 8, IDLE = 300, SIDE = 1;
const [modulePath, input, output, arrangement, ...numbers] = process.argv.slice(2);
const [pointerFirst, pointerCount, singles] = numbers.map(Number);
if (!['same', 'clone', 'transfer', 'handback'].includes(arrangement) || !(pointerCount >= PACED) || !(singles >= pointerFirst + pointerCount))
  throw Error('usage: bench.mjs MODULE INPUT OUTPUT ARRANGEMENT POINTER_FIRST POINTER_COUNT SINGLES');

// What a page would hold: the module, and the mesh in two plain buffers.
const module = new Uint8Array(readFileSync(modulePath));
const file = new Uint8Array(readFileSync(input)).buffer;
const [count, positionCount, total] = Array.from(new BigUint64Array(file, 0, 3), Number);
const raysAt = 24 + 24 * positionCount, indicesAt = raysAt + 48 * total;
if (file.byteLength !== indicesAt + 12 * count || singles > total) throw Error('not an input file');
const positions = new Float64Array(file.slice(24, raysAt)), rays = new Float64Array(file.slice(raysAt, indicesAt)), indices = new Uint32Array(file.slice(indicesAt));
const meshBytes = positions.byteLength + indices.byteLength;
const ray = i => Array.from(rays.subarray(6 * i, 6 * i + 6));

// The heart beats once in every turn of the event loop, without a pause. The
// longest time between two beats is the longest that a click or a frame
// could have had to wait. It keeps the thread busy, so it runs only here and
// not while queries are timed.
function heart() {
  let last = now(), longest = 0, beating = true;
  const mark = () => { const t = now(); longest = Math.max(longest, t - last); last = t; };
  const beat = () => { mark(); if (beating) setImmediate(beat); };
  setImmediate(beat);
  return () => { mark(); beating = false; return longest; };
}

let worker, picker, waiting;
function start() {
  worker = new Worker(new URL('./worker.mjs', import.meta.url));
  const fail = error => { if (waiting) waiting.reject(error); else throw error; };
  worker.on('message', reply => { const w = waiting; waiting = null; w.resolve(reply); });
  worker.on('error', fail);
  worker.on('exit', code => { if (waiting) fail(Error(`the worker stopped with ${code}`)); });
}
function ask(message, transfer = []) {
  if (waiting) throw Error('one question at a time');
  return new Promise((resolve, reject) => { waiting = {resolve, reject}; worker.postMessage(message, transfer); });
}

const report = {arrangement, triangles: count, mesh_bytes: meshBytes};

// The control: how long the system alone keeps this thread from a beat.
let stop = heart();
await sleep(IDLE);
report.idle_gap = stop();

// ---- from a mesh to the first answer ----

const first = ray(pointerFirst), phases = {};
stop = heart();
await sleep(20); // the heart is warm, and the work starts in a turn of its own
stop();
stop = heart();
const begun = now();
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
  // the message waits for the worker to listen; only then does it travel
  phase('start', Math.max(posted, reply.listening));
  phase('deliver', reply.received);
  ['open', 'load', 'build', 'copy_out'].forEach((name, i) => phase(name, reply.times[i + 1]));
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
report.longest_gap = stop();
report.phases = phases;

// ---- every answer, and the tree ----

const everything = off ? (await ask({kind: 'all', rays})).answers : picker.pickAll(rays);
const tree = off ? (await ask({kind: 'tree'})).tree : picker.tree();
if (arrangement === 'handback') await worker.terminate(); // its work is done
const asked = [];
for (const fronts of [0, 1]) for (let i = 0; i < singles; i++) asked.push(encode(await query(ray(i), fronts)));
writeFileSync(output, Buffer.concat([tree.nodes, tree.triangles, everything, ...asked, encode(firstAnswer)]));

// ---- single queries, one at a time, with this thread free in between ----

const pointer = Array.from({length: pointerCount}, (_, i) => ray(pointerFirst + i));
const expected = asked.slice(SIDE * singles + pointerFirst, SIDE * singles + pointerFirst + pointerCount);
function summary(samples) {
  const s = Float64Array.from(samples).sort(), at = q => s[Math.ceil(q * s.length) - 1];
  return [at(0.5), at(0.95), at(0.99), s[s.length - 1]];
}
// Asks n rays and returns the latencies. Off this thread it splits them in
// posting, which blocks this thread, the way there, the pick and the way back.
async function series(n, pace) {
  const out = {latency: []}, answers = [];
  if (off) Object.assign(out, {post: [], there: [], pick: [], back: []});
  for (let i = 0; i < n; i++) {
    if (pace) await sleep(pace);
    const begun = now();
    if (off) {
      const reply = ask({kind: 'pick', ray: pointer[i], fronts: SIDE}), posted = now();
      const {answer, received, answered} = await reply, heard = now();
      out.latency.push(heard - begun);
      out.post.push(posted - begun);
      out.there.push(received - begun); // posting is part of it
      out.pick.push(answered - received);
      out.back.push(heard - answered);
      answers.push(answer);
    } else {
      const answer = picker.pick(pointer[i], SIDE);
      out.latency.push(now() - begun);
      answers.push(answer);
    }
  }
  answers.forEach((a, i) => { if (Buffer.compare(encode(a), expected[i])) throw Error(`timed ray ${i} was answered differently`); });
  return out;
}
const merge = parts => Object.fromEntries(Object.keys(parts[0]).map(k => [k, summary(parts.flatMap(p => p[k]))]));

await sleep(300); // let the engine hand over its better code
await series(pointerCount, 0);
const rounds = [];
for (let i = 0; i < ROUNDS; i++) rounds.push(await series(pointerCount, 0));
report.steady = merge(rounds);
report.paced = merge([await series(PACED, PACE)]);

// Processor time of this thread for each query, in ms, without the clocks.
const cpu = process.threadCpuUsage();
for (let i = 0; i < ROUNDS * pointerCount; i++) {
  if (off) await ask({kind: 'pick', ray: pointer[i % pointerCount], fronts: SIDE});
  else picker.pick(pointer[i % pointerCount], SIDE);
}
const {user, system} = process.threadCpuUsage(cpu);
report.main_cpu = (user + system) / 1000 / (ROUNDS * pointerCount);

if (off) { waiting = null; await worker.terminate(); }
console.log(JSON.stringify(report));
