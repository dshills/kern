// Starts the picking tree while the City Block Study itself starts, and notes
// what the page's main thread does from the first line of the demo's script on.
//
// bundle.mjs puts this right before that script. The arrangements are
//
//     baseline  the city alone
//     at_once   start the worker before the demo's script; collect the mesh
//               and post it inside the first frame, before its first draw
//     after     do all of that in the first task after the first draw
//     next      do it in the first task after the second draw
//
// window.startup is a promise of the record. Only then does chrome.mjs touch
// the page again: it fills the two file inputs and calls window.verify, which
// leaves the bytes that ../worker/worker.py compares in window.output.
//
// All times are ms since the page was opened.
import {Picker, encode} from '../worker/picker.mjs';
import {now as clock} from '../browser/clock.mjs';
// bundle.mjs adds these exports to the unchanged file
import {capture, countTriangles, device, leastTriangles, picks, seen} from '../rendered/city.mjs';
import {collect, owner} from './collect.mjs';
import {depth} from './depth.mjs';

const SPAN = 1000, IDLE = 30; // ms after the first draw, and frames after that
const PLACE = [0, 0]; // of the first pick, in the picture
const TIE = 1e-9; // difference in depth, as in ../block/raycaster.py
const {arrangement} = document.currentScript.dataset;
const textOf = id => document.getElementById(id).textContent;
const now = () => clock() - performance.timeOrigin;

const marks = {}, report = {arrangement, marks};
let worker, records, mesh, picker, pose, answer, stop;
const failed = new Promise((_, reject) => { stop = reject; });
function timed(name, work) {
  const begun = now(), result = work();
  marks[name] = [begun, now()];
  return result;
}

// ---- the frames ----

// This callback is asked for before the demo's and so stays ahead of it. A gap
// between two of them holds one whole step and draw of the demo.
const frames = [], waiting = [];
let drawn = 0, missed = 0, first = -1;
function look() {
  requestAnimationFrame(look);
  frames.push(now());
  const count = window.host?.stats.frameCount ?? 0;
  if (drawn ? count !== drawn + 1 : count > 1) missed++;
  if (!drawn && count) first = frames.length - 2;
  drawn = count;
  for (const w of waiting.splice(0)) w();
}
const nextLook = () => new Promise(resolve => waiting.push(resolve));

// ---- the worker ----

function spawn() {
  const url = URL.createObjectURL(new Blob([textOf('worker')], {type: 'text/javascript'}));
  worker = new Worker(url);
  worker.onerror = event => stop(Error('the worker failed: ' + event.message));
  worker.onmessageerror = () => stop(Error('a message was unreadable'));
  worker.onmessage = ({data}) => { try { take(data); } catch (error) { stop(error); } };
}
const moduleBytes = () => Uint8Array.from(atob(textOf('pick-module')), c => c.charCodeAt(0));
let module;
function send() {
  report.draws_before = host.stats.frameCount;
  mesh = timed('collect', () => collect(records));
  timed('post', () => {
    module = moduleBytes();
    const {positions, indices} = mesh;
    // nobody else needs these buffers, so they are given away
    worker.postMessage({kind: 'build', module, positions, indices, handBack: true}, [positions.buffer, indices.buffer]);
  });
}
// As ../rendered/city.mjs aims, through what the last frame showed.
function rayAt(x, y) {
  const {camera} = host.view;
  camera.updateMatrixWorld();
  const at = camera.position.clone().set(x, y, 0.5).unproject(camera).sub(camera.position).normalize();
  return [...camera.position.toArray(), ...at.toArray()];
}
function take({listening, received, times, answered, tree}) {
  const heard = now();
  timed('adopt', () => { picker = new Picker(module, mesh.triangles); picker.adopt(tree); });
  timed('pick', () => {
    answer = owner(mesh, picker.pick(rayAt(...PLACE), 1));
  });
  pose = {position: host.view.camera.position.clone(), quaternion: host.view.camera.quaternion.clone()};
  worker.terminate();
  const there = t => t - performance.timeOrigin;
  report.worker = {listening: there(listening), received: there(received), times: times.map(there), answered: there(answered), heard};
}

// ---- the demo's first frame ----

// A task of its own, behind a callback of the frame that may be running.
function task(work) {
  const {port1, port2} = new MessageChannel();
  port1.onmessage = () => { port1.close(); try { work(); } catch (error) { stop(error); } };
  port2.postMessage(null);
}
function drew(n) {
  if (host.stats.frameCount !== n) throw Error(`draw ${n} did not come: ` + document.querySelector('#error').textContent);
}
// What is drawn is on its way; this is when the graphics processor is done.
function watchGraphics() {
  const renderer = host.renderer(), {device: gpu} = renderer.backend;
  if (gpu) { gpu.queue.onSubmittedWorkDone().then(() => { report.graphics_done = now(); }, stop); return; }
  const gl = renderer.getContext(), fence = gl.fenceSync(gl.SYNC_GPU_COMMANDS_COMPLETE, 0);
  gl.flush();
  const poll = () => {
    if (gl.getSyncParameter(fence, gl.SYNC_STATUS) === gl.SIGNALED) { report.graphics_done = now(); gl.deleteSync(fence); }
    else setTimeout(poll, 1);
  };
  poll();
}
function afterFirst() {
  drew(1);
  countTriangles();
  watchGraphics();
  const begin = () => { timed('spawn', spawn); send(); };
  if (arrangement === 'after') begin();
  // the look comes before the second draw, and its task after it
  if (arrangement === 'next') waiting.push(() => task(() => { drew(2); begin(); }));
}
function hook(host) {
  const {view} = host, {apply} = view;
  report.mounted = now();
  view.apply = list => {
    view.apply = apply;
    const changed = apply(list);
    records = list;
    samples.push = sample => { // the last thing that a frame of the demo does
      delete samples.push;
      report.first_draw = now();
      return samples.push(sample);
    };
    task(afterFirst);
    if (arrangement === 'at_once') send();
    return changed;
  };
}
Object.defineProperty(window, 'host', {configurable: true, set(value) {
  Object.defineProperty(window, 'host', {value, writable: true, configurable: true});
  hook(value);
}});

const problem = () => document.querySelector('#error')?.textContent || (window.host?.stats.stopped ? 'it stopped' : '');
async function run() {
  const done = () => report.first_draw !== undefined && report.graphics_done !== undefined && (arrangement === 'baseline' || answer);
  const end = now() + 60000;
  while (!done() || now() < report.first_draw + SPAN) {
    await nextLook();
    if (problem()) throw Error('the city: ' + problem());
    if (now() > end) throw Error('the city or the tree did not come');
  }
  await nextLook();
  await nextLook(); // so that the gap with the answer is over
  const window_ = frames.length - 1;
  while (frames.length - 1 < window_ + IDLE) await nextLook();
  const least = leastTriangles, draws = samples.slice(1).map(s => s.cpu + s.submit).sort((a, b) => a - b);
  report.visible = document.visibilityState;
  report.first_look = first;
  report.frames = frames.slice(0, window_ + 1);
  report.idle_frames = frames.slice(window_, window_ + IDLE + 1);
  const {generation, validation, cpu, submit} = samples[0];
  report.first = {generation, validation, cpu, submit};
  report.triangles = mesh?.triangles ?? null;
  report.city = {frames: drawn, missed, least_triangles: least, draw: draws[draws.length >> 1]};
  return report;
}

// ---- afterwards, when no time is taken ----

// capture must ask for its frame after the demo has, or the canvas is empty.
const afterDraw = () => new Promise(resolve => waiting.push(() => task(resolve)));
window.verify = async singles => {
  await afterDraw();
  const before = await capture();
  for (let i = 0; i < 20; i++) await nextLook();
  await afterDraw();
  const city = {...device(), header: document.querySelector('#status').textContent.trim(), ...seen(before, await capture())};
  const {view} = host;
  host.pause(true);
  for (let i = 0; i < 5; i++) await nextLook();
  const still = host.stats.frameCount, {camera} = view;
  // the demo's own pick, called for the first time in this page
  if (pose) { camera.position.copy(pose.position); camera.quaternion.copy(pose.quaternion); }
  const begun = now(), want = view.pick(...PLACE);
  const result = {own_pick: now() - begun, want}, again = [];
  for (let i = 0; i < 9; i++) { const t = now(); view.pick(...PLACE); again.push(now() - t); }
  result.own_pick_again = again.sort((a, b) => a - b)[4];
  window.output = new Blob([]);
  if (arrangement !== 'baseline') {
    const file = await document.querySelector('#input').files[0].arrayBuffer();
    const [, positionCount, total] = Array.from(new BigUint64Array(file, 0, 3), Number);
    const raysAt = 24 + 24 * positionCount, rays = new Float64Array(file, raysAt, 6 * total), ray = i => Array.from(rays.subarray(6 * i, 6 * i + 6));
    const asked = [];
    for (const fronts of [0, 1]) for (let i = 0; i < singles; i++) asked.push(encode(picker.pick(ray(i), fronts)));
    const {nodes, triangles} = picker.tree(), everything = picker.pickAll(rays);
    window.output = new Blob([nodes, triangles, everything, ...asked, asked[singles + 1024]]);
    result.got = answer;
    city.picks = await picks(mesh.triangles); // all over the picture of the first pick
    // Some surfaces of the city coincide, and rounding picks one of them. That
    // is a tie only if both nodes are as near as the tree says, by a test that
    // is neither's. Another instance of the same node is never one.
    const whole = {...mesh, positions: new Float64Array(file, 24, 3 * positionCount), indices: new Uint32Array(file, raysAt + 48 * total)};
    const differ = answer.id === want.id && answer.instance === want.instance ? [] : [[...PLACE, want.id, answer.id]];
    const apart = ([x, y, ...ids]) => {
      const r = rayAt(x, y), t = picker.pick(r, 1)?.t ?? -1;
      return ids[0] === ids[1] ? Infinity : Math.max(...ids.map(id => Math.abs(depth(whole, id, r) - t)));
    };
    const tie = wrong => apart(wrong) <= TIE;
    result.ties = [...differ, ...city.picks.wrong].filter(tie).map(w => [...w, apart(w)]);
    city.picks.wrong = city.picks.wrong.filter(w => !tie(w));
  }
  if (host.stats.frameCount !== still) throw Error('the camera did not stay');
  if (problem()) throw Error('the city: ' + problem());
  return {...result, city};
};

requestAnimationFrame(look);
if (arrangement === 'at_once') timed('spawn', spawn);
window.startup = Promise.race([run(), failed]);
window.startup.catch(() => {}); // chrome.mjs asks for it later
