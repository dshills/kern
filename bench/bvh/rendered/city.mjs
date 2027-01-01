// Wraps the measure of ../browser/page.mjs in the page of the City Block
// Study. weave.mjs puts both there, and ../browser/chrome.mjs calls measure.
//
// It waits until the demo draws steadily, then lets measure do its work, and
// adds to its report, as city, what shows that the demo was drawing all that
// time. A further arrangement, baseline, draws and does nothing else.
import {Picker} from '../worker/picker.mjs';

const STEADY = 120, WARM = 30, IDLE = 60; // frames; the last two as in page.mjs
const SPAN = 300; // ms of the baseline's window, about what a build takes
const COLUMNS = 24, ROWS = 15; // picks over the picture
const NODE = 56, TRIANGLE = 80, ANSWER = 40; // bytes, as in ../wasm/wasm.py
const SMALL = [360, 225]; // pixels of a capture
const inner = window.measure;

const problem = () => document.querySelector('#error').textContent || (host.stats.stopped ? 'it stopped' : '');
const healthy = () => { if (problem()) throw Error('the city: ' + problem()); };

// Looks at the demo once in every frame, after it has drawn: its callback was
// asked for first, and stays first. times has the start of each look.
const times = [];
let drawn = 0, missed = 0, leastTriangles = Infinity, looking = true, then = null;
function look() {
  times.push(performance.now());
  const {frameCount} = host.stats;
  if (frameCount !== drawn + 1) missed++;
  drawn = frameCount;
  if (then && times.length >= then.count) { then.resolve(); then = null; }
  if (looking) requestAnimationFrame(look);
}
// Three.js counts the triangles of a frame, and starts again in a callback of
// its own before the look. So this reads the count when it is reset.
function countTriangles() {
  const {info} = host.renderer(), reset = info.reset;
  info.reset = () => { if (looking) leastTriangles = Math.min(leastTriangles, info.render.triangles); reset.call(info); };
}
const looks = n => new Promise(resolve => { then = {count: times.length + n, resolve}; });

// What the demo's canvas holds just after it was drawn, made smaller.
function capture() {
  return new Promise(resolve => requestAnimationFrame(() => {
    const c = Object.assign(document.createElement('canvas'), {width: SMALL[0], height: SMALL[1]}).getContext('2d', {willReadFrequently: true});
    c.drawImage(host.renderer().domElement, 0, 0, ...SMALL);
    resolve(c.getImageData(0, 0, ...SMALL).data);
  }));
}
// covered is the share of opaque pixels, colors the number of different ones,
// and changed the mean difference of two captures, 0 to 255.
function seen(a, b) {
  let covered = 0, sum = 0;
  const colors = new Set();
  for (let i = 0; i < b.length; i += 4) {
    if (b[i + 3] > 250) covered++;
    colors.add(b[i] << 16 | b[i + 1] << 8 | b[i + 2]);
    for (let k = 0; k < 3; k++) sum += Math.abs(a[i + k] - b[i + k]);
  }
  return {covered: 4 * covered / b.length, colors: colors.size, changed: sum / (b.length * 0.75)};
}

// The context and the device that really draw, not what was asked for.
function device() {
  const renderer = host.renderer(), context = renderer.getContext();
  if (context instanceof GPUCanvasContext) {
    const {vendor, architecture, description, isFallbackAdapter} = renderer.backend.device.adapterInfo;
    return {backend: 'webgpu', device: [vendor, architecture, description].filter(Boolean).join(' '), fallback: isFallbackAdapter};
  }
  if (!(context instanceof WebGL2RenderingContext)) throw Error('no context that draws');
  const info = context.getExtension('WEBGL_debug_renderer_info');
  return {backend: 'webgl2', device: context.getParameter(info.UNMASKED_RENDERER_WEBGL), fallback: false};
}

// Picks all over the picture as the camera stands now, by the tree that
// measure left in window.output and by the demo's own pick in what it draws.
async function picks(triangles) {
  const bytesOf = id => document.querySelector(id).files[0];
  const [, , rays] = Array.from(new BigUint64Array(await bytesOf('#input').slice(0, 24).arrayBuffer()), Number);
  const module = new Uint8Array(await bytesOf('#module').arrayBuffer());
  const output = new Uint8Array(await window.output.arrayBuffer());
  // the nodes come first, and only their number is not known here
  const singles = 4096, rest = TRIANGLE * triangles + ANSWER * (2 * rays + 2 * singles + 1), nodes = output.length - rest;
  const picker = new Picker(module, triangles);
  if (nodes % NODE) throw Error('no tree in the output');
  picker.adopt({nodes: output.subarray(0, nodes), triangles: output.subarray(nodes, nodes + TRIANGLE * triangles)});

  // ../block/extract.mjs numbers triangles node by node, as the demo sends them
  const {scene, camera} = host.view, names = new Map(), owners = [];
  for (let id = 1; id < 1000; id++) if (host.view.get(id)?.isMesh) names.set(host.view.get(id), id);
  let count = 0;
  for (const mesh of scene.children.filter(x => x.isMesh)) {
    const each = mesh.geometry.index.count / 3, n = mesh.isInstancedMesh ? mesh.count : 1;
    for (let i = 0; i < n; i++) { owners.push({from: count, id: names.get(mesh), instance: mesh.isInstancedMesh ? i : 0xffffffff}); count += each; }
  }
  if (count !== triangles) throw Error(`the city drawn has ${count} triangles, not ${triangles}`);
  const Vector3 = camera.position.constructor, at = new Vector3();
  const result = {asked: 0, hits: 0, nodes: 0, wrong: []}, found = new Set();
  for (let row = 0; row < ROWS; row++) for (let column = 0; column < COLUMNS; column++) {
    const x = (2 * column + 1) / COLUMNS - 1, y = 1 - (2 * row + 1) / ROWS;
    const want = host.view.pick(x, y); // also brings the camera's matrices up to date
    at.set(x, y, 0.5).unproject(camera).sub(camera.position).normalize();
    const hit = picker.pick([...camera.position.toArray(), ...at.toArray()], 1);
    const got = hit ? owners.findLast(o => o.from <= hit.triangle) : {id: 0, instance: 0xffffffff};
    result.asked++;
    if (want.id) { result.hits++; found.add(want.id); }
    if (got.id !== want.id || got.instance !== want.instance) result.wrong.push([x, y, want.id, got.id]);
  }
  result.nodes = found.size;
  return result;
}

async function baseline() {
  await looks(WARM);
  const idle = times.length - 1;
  await looks(IDLE);
  const idle_frames = times.slice(idle).map(t => t - times[idle]);
  await looks(1);
  const before = times.length - 1, begun = performance.now();
  while (times.at(-1) < begun + SPAN) await looks(1);
  window.output = new Blob([]);
  return {arrangement: 'baseline', visible: document.visibilityState, idle_frames, frames: times.slice(before).map(t => t - begun)};
}

window.measure = async (arrangement, ...numbers) => {
  for (const end = performance.now() + 30000; !(host.stats.frameCount >= STEADY); await new Promise(r => setTimeout(r, 20))) {
    healthy();
    if (performance.now() > end) throw Error('the city does not draw');
  }
  const first = await capture();
  await new Promise(resolve => requestAnimationFrame(() => { drawn = host.stats.frameCount; resolve(); }));
  requestAnimationFrame(look);
  await looks(1);
  missed = 0; // the first look had nothing to compare with
  countTriangles();
  samples.length = 0;
  const from = times.length;
  const report = arrangement === 'baseline' ? await baseline() : await inner(arrangement, ...numbers);
  looking = false;
  const draws = samples.map(s => s.cpu + s.submit).sort((a, b) => a - b);
  const city = {...device(), header: document.querySelector('#status').textContent.trim(), frames: times.length - from, missed,
    least_triangles: leastTriangles, draw: draws[draws.length >> 1], ...seen(first, await capture())};
  if (arrangement !== 'baseline') city.picks = await picks(report.triangles);
  healthy();
  return {...report, city};
};
