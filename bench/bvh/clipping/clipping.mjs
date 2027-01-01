// Picks with the web graphics host and with Kern, and compares them.
//
//     node clipping.mjs THREE LIBRARY.WASM [SCENE.WASM]
//
// THREE is the directory of an installed three package, LIBRARY.WASM is
// clip.kern with pick.kern, and SCENE.WASM is City Block Study. The host is
// its own createSceneView().pick() from examples/web-graphics, unchanged.
// Prints one JSON report. Any answer other than the expected one is listed in
// its "wrong".
import {readFileSync} from 'node:fs';
import {registerHooks} from 'node:module';
import {join, resolve} from 'node:path';
import {pathToFileURL} from 'node:url';
import {openLibrary} from '../../../examples/wasm64/host.mjs';
import {SceneRegistry} from '../../../examples/web-graphics/scene-protocol.mjs';
import {openScene} from '../../../examples/web-graphics/scene-session.mjs';
import {CASES, LENS, MIRRORED, frame, square} from './cases.mjs';

const [three, library, demo] = process.argv.slice(2);
if (!library) throw Error('usage: clipping.mjs THREE LIBRARY.WASM [SCENE.WASM]');
const parentURL = pathToFileURL(join(resolve(three), 'package.json')).href;
registerHooks({resolve(specifier, context, next) {
  return next(specifier, /^three(\/|$)/.test(specifier) ? {...context, parentURL} : context);
}});
const T = await import('three/webgpu');
const {createSceneView} = await import('../../../examples/web-graphics/scene-view.mjs');

// ---- Kern's side ----

const MISS = 0xffffffff, NODE = 56, TRIANGLE = 80, ANSWER = 40, MOST = 4096; // most points in a call
const words = n => Array(n).fill('usize');
const module = new WebAssembly.Module(readFileSync(library));

// The triangles of every mesh in world space, and whose each one is.
function gather(view, registry) {
  const positions = [], indices = [], owners = [], p = new T.Vector3(), m = new T.Matrix4();
  view.scene.updateMatrixWorld();
  for (const r of registry.objects.values()) {
    if (r.op !== 4 && r.op !== 5) continue;
    const mesh = view.get(r.id), {index, attributes: {position}} = mesh.geometry;
    for (let k = 0; k < (mesh.isInstancedMesh ? mesh.count : 1); k++) {
      if (mesh.isInstancedMesh) { mesh.getMatrixAt(k, m); m.premultiply(mesh.matrixWorld); } else m.copy(mesh.matrixWorld);
      const first = positions.length / 3;
      owners.push({first: indices.length / 3, id: r.id, instance: mesh.isInstancedMesh ? k : MISS});
      for (let i = 0; i < position.count; i++) positions.push(...p.fromBufferAttribute(position, i).applyMatrix4(m));
      for (let i = 0; i < index.count; i++) indices.push(first + index.getX(i));
    }
  }
  return {positions, indices, owners};
}

function kernPicker({positions, indices, owners}) {
  const lib = openLibrary(module, {
    city_build: words(6), city_pick: [...words(6), 'u32', 'usize'],
    clip_rays: ['usize', 'usize', 'usize', 'f64', 'usize'], clip_pick: [...words(6), 'f64', 'f64', 'usize'],
  }, 'wasm32', {city_build: 'i32', city_pick: 'u32', clip_rays: 'u32', clip_pick: 'u32'});
  const count = indices.length / 3;
  const sizes = [8*positions.length, 12*count, NODE*count, TRIANGLE*count, 88, 16*MOST, 48*MOST, ANSWER*MOST].map(n => Math.ceil(n / 8) * 8);
  const base = lib.reserve(sizes.reduce((a, b) => a + b));
  const [P, I, N, TR, C, AT, R, A] = sizes.map((_, i) => sizes.slice(0, i).reduce((a, b) => a + b, base));
  const put = (at, data) => lib.view(at, data.byteLength, 8).set(new Uint8Array(data.buffer));
  put(P, Float64Array.from(positions));
  put(I, Uint32Array.from(indices));
  const used = lib.call('city_build', P, positions.length / 3, I, count, N, TR);
  if (used < 1) throw Error('the build failed');

  const owner = triangle => {
    let low = 0, high = owners.length;
    while (high - low > 1) { const mid = low + high >> 1; if (owners[mid].first <= triangle) low = mid; else high = mid; }
    return owners[low];
  };
  const nothing = {id: 0, instance: MISS};
  // Answers as the host's pick gives them, with t. keep may drop a hit.
  function answers(n, keep = () => true) {
    const v = new DataView(lib.view(A, ANSWER*n, 8).slice().buffer);
    return Array.from({length: n}, (_, i) => {
      const triangle = v.getUint32(ANSWER*i, true), t = v.getFloat64(ANSWER*i + 8, true);
      if (triangle === MISS || !keep(t)) return nothing;
      const {id, instance} = owner(triangle);
      return {id, instance, t};
    });
  }
  return ({eye, target, fov, near, far, aspect, zoom}, points) => {
    const n = points.length;
    put(C, Float64Array.of(...eye, ...target, fov, near, far, aspect, zoom));
    put(AT, Float64Array.from(points.flat()));
    const aim = depth => { if (lib.call('clip_rays', C, AT, n, depth, R) !== 1) throw Error('no rays'); };
    const tree = [N, used, TR, count, R];
    aim(near);
    lib.call('city_pick', ...tree, n, 1, A);
    const moved = answers(n, t => t <= far - near);
    lib.call('city_pick', ...tree, n, 0, A);
    const both = answers(n, t => t <= far - near);
    aim(0);
    const lengths = Array.from(new Float64Array(lib.view(R, 48*n, 8).slice().buffer)).reduce((all, x, i, r) =>
      i % 6 === 3 ? [...all, Math.hypot(x, r[i+1], r[i+2])] : all, []);
    lib.call('clip_pick', ...tree, n, near, far, A);
    const clip = answers(n);
    lib.call('city_pick', ...tree, n, 1, A);
    const forward = answers(n), dropped = answers(n, t => t >= near && t <= far);
    // its limits differ from ray to ray, so a call for each
    const radial = points.map((_, i) => {
      lib.call('clip_pick', N, used, TR, count, R + 48*i, 1, near / lengths[i], far / lengths[i], A);
      return answers(1)[0];
    });
    return {clip, moved, forward, dropped, radial, both, lengths};
  };
}

// ---- both sides of a scene ----

function open(bytes, {aspect, zoom}) {
  const registry = new SceneRegistry(), staged = registry.stage(bytes), view = createSceneView();
  view.apply(staged.records);
  staged.commit();
  return {registry, view, ...lens(view, registry.camera, aspect, zoom), kern: kernPicker(gather(view, registry))};
}
// as scene-host.mjs does when it sizes the canvas
function lens(view, camera, aspect, zoom) {
  Object.assign(view.camera, {aspect, zoom});
  view.camera.updateProjectionMatrix();
  return {camera: {...camera, aspect, zoom}};
}
const same = (a, b) => a.id === b.id && a.instance === b.instance;
const wrong = [];
function expect(what, got, want) {
  if (!same(got, want)) wrong.push(`${what}: ${got.id}/${got.instance}, not ${want.id}/${want.instance}`);
}

function cases() {
  const rows = CASES.map(c => {
    const {view, camera, kern} = open(frame(c.meshes), c.lens), all = kern(camera, [c.at]);
    const got = {host: view.pick(...c.at)};
    for (const name of ['clip', 'moved', 'forward', 'dropped', 'radial', 'both']) got[name] = all[name][0];
    for (const [name, answer] of Object.entries(got)) {
      const id = c[name] ?? c.see;
      // rounding decides for the others: planes() counts them
      if (c.edge && name !== 'clip' && name !== 'host') continue;
      expect(`${c.name}, ${name}`, answer, {id, instance: id && c.instance !== undefined ? c[name + 'Instance'] ?? c.instance : MISS});
    }
    view.dispose();
    return {name: c.name, ...Object.fromEntries(Object.entries(got).map(([k, a]) => [k, a.instance === MISS || !a.id ? a.id : `${a.id}#${a.instance}`]))};
  });
  let refused = '';
  try { new SceneRegistry().stage(MIRRORED); } catch (e) { refused = e.message; }
  if (!/Invalid instance matrix/.test(refused)) wrong.push('the decoder took a mirrored instance: ' + refused);
  return rows;
}

// Squares on a plane, and one f32 to either side of it, over the picture.
function planes() {
  const points = [];
  for (let y = -24; y <= 24; y++) for (let x = -40; x <= 40; x++) points.push([x / 41 + 0.001, y / 25 + 0.002]);
  const step = (x, n) => { const f = Float32Array.of(x); new Uint32Array(f.buffer)[0] += n; return f[0]; };
  return [LENS.near, LENS.far].flatMap(plane => [-1, 0, 1].map(n => {
    const depth = step(plane, n), {view, camera, kern} = open(frame([square(depth)]), {aspect: 1.6, zoom: 1});
    const {clip, moved} = kern(camera, points), host = points.map(p => view.pick(...p));
    const inside = depth >= LENS.near && depth <= LENS.far, row = {plane, offset: depth - plane, picks: points.length};
    for (const [name, list] of Object.entries({host, clip, moved})) {
      row[name] = list.filter(a => a.id).length;
      if ((n || name !== 'moved') && row[name] !== (inside ? points.length : 0)) wrong.push(`depth ${depth}: ${name} has ${row[name]} of ${points.length}`);
    }
    view.dispose();
    return row;
  }));
}

function random(seed) {
  return () => {
    seed = seed + 0x6d2b79f5 | 0;
    let t = Math.imul(seed ^ seed >>> 15, 1 | seed);
    t = t + Math.imul(t ^ t >>> 7, 61 | t) ^ t;
    return ((t ^ t >>> 14) >>> 0) / 4294967296;
  };
}

// Compares the host with every way for some picks, and counts.
const WAYS = ['clip', 'moved', 'forward', 'dropped', 'radial'];
function tally(name, row, view, points, all) {
  points.forEach((p, i) => {
    const host = view.pick(...p);
    row.picks++;
    row.hits += host.id !== 0;
    for (const way of WAYS) row[way] += !same(host, all[way][i]);
    for (const way of ['clip', 'moved']) expect(`${name} at ${p}, ${way}`, all[way][i], host);
  });
}
const counts = () => ({picks: 0, hits: 0, ...Object.fromEntries(WAYS.map(w => [w, 0]))});

// Loose triangles all around and across both planes, from eyes among them.
function soup() {
  const next = random(1), spread = k => (2*next() - 1) * k, row = counts();
  for (let scene = 0; scene < 12; scene++) {
    const meshes = Array.from({length: 150}, () => {
      const c = [spread(4), spread(4), spread(4)];
      return {vertices: Array.from({length: 9}, (_, i) => c[i % 3] + spread(1.5)), indices: [0, 1, 2]};
    });
    const pose = {eye: [spread(2), spread(2), spread(2)], target: [spread(4), spread(4), spread(4)]};
    const {view, camera, kern} = open(frame(meshes, pose, {fov: 1, near: 0.5, far: 3}), {aspect: 1.6, zoom: 1});
    const points = Array.from({length: 250}, () => [spread(1), spread(1)]);
    tally('soup ' + scene, row, view, points, kern(camera, points));
    view.dispose();
  }
  return row;
}

// City Block Study: from its flight, from eyes with the near plane through a
// wall, and from as far as puts the far plane through the block.
function city() {
  const WIDTH = 1440, HEIGHT = 900, VIEWS = 16, LOOP = 64, DELTA = 0.1, aspect = WIDTH / HEIGHT;
  const session = openScene(readFileSync(demo), {target: 'wasm32'}), view = createSceneView();
  const step = f => {
    const staged = session.step({width: WIDTH, height: HEIGHT, ...f});
    view.apply(staged.records);
    staged.commit();
  };
  step({});
  const flight = [];
  for (let v = 0; v < VIEWS; v++) {
    flight.push(session.registry.camera);
    for (let i = 0; i < LOOP / DELTA / VIEWS; i++) { const {eye, target} = session.registry.camera; step({delta: DELTA, eye, target}); }
  }
  const mesh = gather(view, session.registry), kern = kernPicker(mesh);
  const along = (camera, k) => ({...camera, eye: camera.eye.map((x, i) => x + k * (camera.target[i] - x))});
  const poses = {
    flight,
    'against a wall': flight.map(camera => {
      // t measures units of the axis, and along() its whole length
      const t = kern({...camera, aspect, zoom: 1}, [[0, 0]]).forward[0].t;
      return along(camera, (t - 0.3) / Math.hypot(...camera.eye.map((x, i) => x - camera.target[i])));
    }),
    'far away': flight.map(camera => along(camera, 1 - camera.far / Math.hypot(...camera.eye.map((x, i) => x - camera.target[i])))),
  };
  // the middle of every 20th pixel, both ways
  const points = [];
  for (let y = 10.5; y < HEIGHT; y += 20) for (let x = 10.5; x < WIDTH; x += 20) points.push([2*x/WIDTH - 1, 1 - 2*y/HEIGHT]);
  const rows = {};
  for (const [name, cameras] of Object.entries(poses)) {
    const row = rows[name] = {pixels: 0, changed: 0, ...counts()};
    cameras.forEach((pose, v) => {
      const eye = pose.eye.map(Math.fround); // as the protocol would send it
      view.apply([{...pose, eye}]);
      const {camera} = lens(view, {...pose, eye}, aspect, 1), all = kern(camera, points);
      const changed = points.map((_, i) => i).filter(i => !same(all.forward[i], all.clip[i]));
      row.pixels += points.length;
      row.changed += changed.length;
      // The host tests every triangle. Ask it for some of all pixels, and for
      // more of those where the planes matter.
      const chosen = [...new Set([...points.keys()].filter(i => i % 41 === v).concat(
        changed.filter((_, i) => i % Math.ceil(changed.length / 40) === 0)))];
      const pick = Object.fromEntries(WAYS.map(w => [w, chosen.map(i => all[w][i])]));
      tally(`${name} ${v}`, row, view, chosen.map(i => points[i]), pick);
    });
  }
  session.dispose();
  view.dispose();
  return {triangles: mesh.indices.length / 3, near: flight[0].near, far: flight[0].far, rows};
}

const report = {three: T.REVISION, cases: cases(), planes: planes(), soup: soup()};
if (demo) report.city = city();
// Agreement means little where the wrong ways agree as well.
for (const way of ['forward', 'dropped', 'radial']) {
  if (!report.soup[way] || demo && !report.city.rows['against a wall'][way]) wrong.push(`no pick tells ${way} from the host`);
}
console.log(JSON.stringify({...report, wrong}));
