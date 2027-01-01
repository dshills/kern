// Headless checks of examples/web-graphics/technical: closed parts, lines
// against an independent edge finder, widths, motion and picks.
import test from 'node:test';
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {mkdtempSync, readFileSync, rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {fileURLToPath} from 'node:url';
import {openScene} from '../../examples/web-graphics/scene-session.mjs';
import {createSceneView} from '../../examples/web-graphics/scene-view.mjs';

const root = fileURLToPath(new URL('../../', import.meta.url));
const project = join(root, 'examples/web-graphics/technical');
const dir = mkdtempSync(join(tmpdir(), 'kern-technical-'));
test.after(() => rmSync(dir, {recursive: true, force: true}));
const kern = process.env.KERN || join(dir, 'kern');
if (!process.env.KERN) execFileSync('go', ['build', '-o', kern, './cmd/kern'], {cwd: root, stdio: 'inherit'});
execFileSync(kern, ['build', '--target=wasm32', '--opt=release', '-o', join(dir, 'scene.wasm')], {cwd: project, stdio: 'inherit'});
const wasm = new WebAssembly.Module(readFileSync(join(dir, 'scene.wasm')));

const PARTS = 6, [FLANGE, , SHAFT, , BOLT, WASHER] = [30, 31, 32, 33, 34, 35];
const CONTOURS = 100, CREASES = 200, AXES = 300;
const OPEN_SECONDS = 3.2, CREASE = Math.cos(24 * Math.PI / 180), FOV = 0.5;
const sub = (a, b) => a.map((x, i) => x - b[i]);
const add = (a, b, k = 1) => a.map((x, i) => x + k * b[i]);
const dot = (a, b) => a[0]*b[0] + a[1]*b[1] + a[2]*b[2];
const cross = (a, b) => [a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]];
const size = v => Math.hypot(...v);
const unit = v => v.map(x => x / size(v));
const column = (m, i, k) => [...m.subarray(16*i + 4*k, 16*i + 4*k + 3)];
const carry = (m, i, p) => [0, 1, 2].map(r => m[16*i + r]*p[0] + m[16*i + 4 + r]*p[1] + m[16*i + 8 + r]*p[2] + m[16*i + 12 + r]);

// Plays the host: keeps the camera and feeds it back with every frame.
function open(shape = {width: 1020, height: 770}) {
  const session = openScene(wasm, {target: 'wasm32', controlExport: 'flange_cutaway'}), view = createSceneView();
  const host = {view, objects: session.registry, eye: undefined, target: undefined, step(frame = {}) {
    const {records, bytes, commit} = session.step({...shape, eye: host.eye, target: host.target, ...frame});
    view.apply(records);
    commit();
    const camera = records.find(r => r.op === 9);
    if (camera) { host.eye = camera.eye; host.target = camera.target; }
    return {records, bytes};
  }};
  host.setup = host.step();
  host.tap = id => host.step({delta: 0, pick: {id, instance: 0}});
  return host;
}
const matrices = (host, id) => host.view.get(id).instanceMatrix.array;

// The ribbons of a layer that show anything, as their frames.
function ribbons(host, first) {
  const found = [];
  for (let id = first; host.view.get(id)?.isInstancedMesh; id++) {
    const m = matrices(host, id);
    for (let i = 0; i < m.length / 16; i++) {
      const x = column(m, i, 0);
      if (size(x) > 1e-5) found.push({id, instance: i, x, y: column(m, i, 1), z: column(m, i, 2), at: column(m, i, 3)});
    }
  }
  return found;
}

// Every part's triangles and edges, from the geometry the host received.
function parts(host) {
  return Array.from({length: PARTS}, (_, p) => {
    const {data} = host.view.get(10 + p).geometry?.attributes.position ?? host.view.get(10 + p).attributes.position;
    const points = Array.from({length: data.count}, (_, i) => [...data.array.subarray(i*data.stride, i*data.stride + 3)]);
    const faces = [], edges = new Map();
    for (let i = 0; i < points.length; i += 3) {
      const corners = points.slice(i, i + 3);
      const normal = unit(cross(sub(corners[1], corners[0]), sub(corners[2], corners[0])));
      const face = {corners, normal};
      faces.push(face);
      for (let j = 0; j < 3; j++) {
        const a = corners[j], b = corners[(j + 1) % 3], ka = a.join(), kb = b.join();
        const key = ka < kb ? ka + ';' + kb : kb + ';' + ka;
        if (!edges.has(key)) edges.set(key, {a, b, uses: []});
        edges.get(key).uses.push({face, forward: ka < kb});
      }
    }
    return {points, faces, edges: [...edges.values()]};
  });
}

test('every part is a closed solid whose flat faces do not fold over', t => {
  const host = open();
  const all = parts(host);
  for (const [p, {points, faces, edges}] of all.entries()) {
    for (const {uses} of edges) assert.ok(uses.length === 2 && uses[0].forward !== uses[1].forward, `part ${p} is closed`);
    const volume = faces.reduce((v, {corners: [a, b, c]}) => v + dot(a, cross(b, c)) / 6, 0);
    assert.ok(volume > 0, `part ${p} is the right way out`);
    // All level triangles of one part at one height look the same way.
    const level = new Map();
    for (const {corners: [a, b, c], normal} of faces) {
      if (a[2] !== b[2] || b[2] !== c[2]) continue;
      const side = Math.sign(normal[2]);
      assert.equal(level.get(a[2]) ?? side, side, `part ${p} at z = ${a[2]}`);
      level.set(a[2], side);
    }
    assert.ok(points.length > 100);
  }
  // The plate loses six 24-sided holes: compare the flat face with its area.
  const plate = all[0].faces.filter(f => f.normal[2] > 0.999 && Math.abs(f.corners[0][2] - 0.42) < 1e-6);
  const area = plate.reduce((s, {corners: [a, b, c]}) => s + size(cross(sub(b, a), sub(c, a))) / 2, 0);
  const polygon = (n, r) => n / 2 * r * r * Math.sin(2 * Math.PI / n);
  assert.ok(Math.abs(area - (polygon(96, 1.94) - polygon(96, 1.11) - 6 * polygon(24, 0.17))) < 1e-4, `${area}`);
  t.diagnostic(`${all.reduce((n, p) => n + p.faces.length, 0)} triangles, setup ${host.setup.bytes} bytes`);
});

test('corner normals blend by angle across fillets and stop at creases', () => {
  const host = open();
  for (const [p, {faces}] of parts(host).entries()) {
    const normals = host.view.get(10 + p).attributes.normal;
    const groups = new Map();
    for (const {corners, normal} of faces) {
      corners.forEach((point, i) => {
        const a = sub(corners[(i+1)%3], point), b = sub(corners[(i+2)%3], point);
        const angle = Math.atan2(size(cross(a, b)), dot(a, b));
        const key = point.join();
        if (!groups.has(key)) groups.set(key, []);
        groups.get(key).push({normal, angle});
      });
    }
    let index = 0;
    for (const {corners, normal} of faces) {
      for (const point of corners) {
        let sum = [0,0,0];
        for (const other of groups.get(point.join())) {
          if (dot(normal, other.normal) > CREASE) sum = add(sum, other.normal, other.angle);
        }
        const actual = [normals.getX(index), normals.getY(index), normals.getZ(index)];
        assert.ok(size(sub(actual, unit(sum))) < 1e-6, `part ${p}, corner ${index}`);
        index++;
      }
    }
  }
});

// What should be drawn: contours where the surface turns away from the eye,
// and creases between two faces that can both be seen.
function expected(host, all) {
  const contours = [], creases = [];
  all.forEach(({edges}, p) => {
    const m = matrices(host, 30 + p);
    for (let i = 0; i < m.length / 16; i++) {
      for (const {a, b, uses: [s, t]} of edges) {
        const sharp = dot(s.face.normal, t.face.normal) <= CREASE;
        const sees = ({face}) => {
          const n = [0, 1, 2].map(r => m[16*i + r]*face.normal[0] + m[16*i + 4 + r]*face.normal[1] + m[16*i + 8 + r]*face.normal[2]);
          return dot(n, sub(host.eye, carry(m, i, face.corners[0]))) > 0;
        };
        const u = sees(s), v = sees(t);
        if (u !== v || sharp && u) (u !== v ? contours : creases).push([carry(m, i, a), carry(m, i, b)]);
      }
    }
  });
  return {contours, creases};
}

test('contours and creases agree with an independent edge finder', t => {
  const host = open(), all = parts(host);
  const views = [host.eye, [-9, 2, 6], [3, -8, 7], [0.5, 11, 1], [6, 1, -10], [-15, 12, 28]];
  const pixel = 2 * Math.tan(FOV / 2) / 770;
  let worst = 0, drawn = 0;
  for (const [n, eye] of views.entries()) {
    host.eye = eye;
    if (n === 2) host.tap(BOLT); else host.step({delta: 0});
    const want = expected(host, all), forward = unit(sub(host.target, eye));
    for (const [kind, first, width] of [['contours', CONTOURS, 3.0], ['creases', CREASES, 1.1]]) {
      const got = ribbons(host, first);
      // An edge exactly toward the eye has no side, and the faces of one that
      // is nearly edge-on may round either way.
      assert.ok(Math.abs(got.length - want[kind].length) <= 4, `view ${n}: ${got.length} ${kind}, not ${want[kind].length}`);
      // Put each ribbon back on its edge, and compare directions from the eye.
      const grid = new Map(), cell = 0.02;
      const at = v => v.map(x => Math.floor(x / cell));
      for (const [a, b] of want[kind]) {
        const middle = add(a, b).map(x => x / 2), look = unit(sub(middle, eye));
        const key = at(look).join();
        if (!grid.has(key)) grid.set(key, []);
        grid.get(key).push({look, along: unit(sub(b, a)), distance: size(sub(middle, eye))});
      }
      let missed = 0;
      for (const r of got) {
        const look = unit(sub(r.at, eye)), along = unit(r.x), [i, j, k] = at(look);
        // Lines at different depths can share a picture. Take the one that
        // this ribbon was lifted from, by 0.35% of its distance, or 0.08 if
        // that is less: far away, more would pass through thin parts.
        let best = Infinity;
        for (let a = i - 1; a <= i + 1; a++) for (let b = j - 1; b <= j + 1; b++) for (let c = k - 1; c <= k + 1; c++) {
          for (const e of grid.get([a, b, c].join()) ?? []) {
            const lifted = size(sub(r.at, eye)) / e.distance;
            const near = 1 - Math.min(0.0035, 0.08 / (e.distance * dot(e.look, forward)));
            if (Math.abs(lifted - near) < 2e-4 && Math.abs(dot(e.along, along)) > 0.9999) best = Math.min(best, size(sub(e.look, look)));
          }
        }
        // in pixels of the picture, beside the edge by half its width
        const off = best / pixel;
        if (off > width * 0.7) { missed++; continue; }
        worst = Math.max(worst, off);
        const across = size(r.y) / (dot(sub(r.at, eye), forward) * pixel);
        assert.ok(Math.abs(across - width) < 0.01, `${across} pixels wide`);
        assert.ok(dot(unit(r.z), look) < 0, 'faces the eye');
      }
      assert.ok(missed <= 4, `view ${n}: ${missed} ${kind} where no edge is`);
      drawn += got.length;
    }
  }
  t.diagnostic(`${drawn} lines in ${views.length} views, at most ${worst.toFixed(2)} pixels beside their edge`);
});

test('contours lie outside the solid they outline', () => {
  const host = open(), all = parts(host);
  // The plane through the eye and a flange rim contour has the axis on the
  // other side from the ribbon.
  host.eye = [0, 0.5, 14];
  host.step({delta: 0});
  const m = matrices(host, FLANGE), axis = carry(m, 0, [0, 0, 0.2]);
  let rim = 0;
  const pixel = 2 * Math.tan(FOV / 2) / 770;
  const edges = all[0].edges.filter(({a, b}) => [a, b].every(p => Math.hypot(p[0], p[1]) > 1.99)).map(e => [carry(m, 0, e.a), carry(m, 0, e.b)]);
  for (const r of ribbons(host, CONTOURS)) {
    let beside = [Infinity, 0, 0], middle;
    for (const [a, b] of edges) {
      const m = add(a, b).map(x => x / 2), d = sub(r.at, add(host.eye, sub(m, host.eye), 0.9965));
      if (size(d) < size(beside)) { beside = d; middle = m; }
    }
    if (size(beside) > 2 * pixel * size(sub(middle, host.eye))) continue;
    assert.ok(dot(beside, sub(middle, axis)) > 0);
    rim++;
  }
  assert.ok(rim > 60, `${rim} rim lines`);
});

test('a tap on the part moves through four line styles, a tap on a fastener does not', () => {
  const host = open();
  const ink = () => [6, 7, 8, 20, 21, 24].flatMap(id => host.view.get(id).color.toArray());
  const width = first => { const r = ribbons(host, first)[0]; return r && size(r.y); };
  const count = first => ribbons(host, first).length;
  const first = ink(), before = host.view.stats, plain = [count(CONTOURS), count(CREASES)];
  const styles = [first.join()];
  // flange, shaft, and the lines themselves
  host.tap(FLANGE);
  styles.push(ink().join());
  assert.ok(count(CONTOURS) > 1.5 * plain[0] && count(CREASES) > 1.5 * plain[1], 'hidden lines appear');
  host.tap(SHAFT);
  styles.push(ink().join());
  assert.deepEqual([count(CONTOURS), count(CREASES)], plain);
  host.tap(AXES);
  styles.push(ink().join());
  assert.equal(count(CREASES), 0, 'contours alone');
  assert.equal(count(CONTOURS), plain[0]);
  assert.equal(new Set(styles).size, 4);
  host.tap(CONTOURS);   // the first contour belongs to the flange
  assert.ok(first.every((v, i) => Math.abs(v - ink()[i]) < 1e-6), 'the first style again');

  // Nothing under the pointer changes nothing.
  assert.equal(host.step({delta: 0, pick: {id: 0}}).records.length, 0);
  // Any bolt, any washer, and the last contour, which is a washer's.
  const closed = [...matrices(host, BOLT)];
  const last = () => { const {id, instance} = ribbons(host, CONTOURS).at(-1); return {id, instance}; };
  for (const choice of [{id: BOLT, instance: 5}, {id: WASHER, instance: 2}, last, last]) {
    const pick = typeof choice === 'function' ? choice() : choice;
    const was = [...matrices(host, BOLT)];
    host.step({delta: 0, pick});
    assert.ok(was.some((v, i) => Math.abs(v - matrices(host, BOLT)[i]) > 0.5), JSON.stringify(pick));
    assert.ok(first.every((v, i) => Math.abs(v - ink()[i]) < 1e-6), 'and no change of style');
  }
  assert.deepEqual([...matrices(host, BOLT)], closed);
  const {geometryUpdates, liveObjects} = host.view.stats;
  assert.deepEqual([geometryUpdates, liveObjects], [before.geometryUpdates, before.liveObjects]);
  assert.ok(width(CONTOURS) > 2 * width(CREASES));
});

test('a tap on a dash goes to the part under it', () => {
  let plate = 0, bolts = 0;
  const host = open(), {camera} = host.view;
  host.tap(FLANGE);
  camera.aspect = 1020 / 770;
  camera.updateProjectionMatrix();
  const dashes = ribbons(host, CONTOURS).filter(r => size(sub(r.at, host.eye)) < 0.6 * size(host.eye));
  assert.ok(dashes.length > 500);
  const solids = host.view.scene.children.filter(c => c.isInstancedMesh);
  const isPart = new Set([30, 31, 32, 33, 34, 35].map(id => host.view.get(id)));
  for (const r of dashes.filter((_, i) => i % 97 === 0)) {
    const p = camera.position.clone().fromArray(r.at).project(camera);
    solids.forEach(m => { m.visible = isPart.has(m); });
    const under = host.view.pick(p.x, p.y).id;
    solids.forEach(m => { m.visible = true; });
    if (!under) continue;
    // Look at a fresh scene in the same style each time.
    const other = open();
    other.tap(FLANGE);
    const was = other.view.get(6).color.getHex(), {records} = other.step({delta: 0, pointer: [p.x, p.y], pick: {id: r.id, instance: r.instance}});
    const restyled = records.some(x => x.op === 3), fastener = under === BOLT || under === WASHER;
    assert.equal(restyled, !fastener, `line ${r.id}/${r.instance} over ${under}`);
    assert.equal(other.view.get(6).color.getHex() !== was, !fastener);
    if (fastener) bolts++; else plate++;
  }
  assert.ok(plate > 5 && bolts > 1, `${plate} on the parts, ${bolts} on fasteners`);
});

test('styles slide with time', () => {
  const host = open(), dt = 1/60;
  host.step({delta: dt, pick: {id: FLANGE, instance: 0}});
  let last = host.view.get(6).color.toArray(), frames = 1, records;
  while ((records = host.step({delta: dt}).records).some(r => r.op === 3)) {
    const now = host.view.get(6).color.toArray();
    assert.ok(size(sub(now, last)) < 0.05);
    last = now;
    frames++;
  }
  assert.ok(frames >= 32 && frames <= 35, `${frames} frames`);
  assert.ok(records.every(r => r.op === 12));
});

test('axis ribbons fit during travel and clear when the assembly closes', () => {
  const host = open();
  assert.equal(matrices(host, AXES).length, 112 * 16);
  const active = () => ribbons(host, AXES).length;
  assert.equal(active(), 38);
  for (const opening of [true, false]) {
    let peak = 0;
    for (let frame = 0; frame < 210; frame++) {
      host.step({delta: 1/60, pick: frame === 0 ? {id: BOLT, instance: 0} : undefined});
      peak = Math.max(peak, active());
    }
    assert.equal(peak, 78, opening ? 'opening' : 'closing');
  }
  assert.equal(active(), 38, 'no stale bolt axes after closing');
});

test('motion is smooth, also when it is turned back halfway', t => {
  const host = open(), dt = 1/60;
  const places = () => [30, 31, 32, 33, 34, 35].flatMap(id => {
    const m = matrices(host, id);
    return Array.from({length: m.length / 16}, (_, i) => column(m, i, 3));
  });
  const step = pick => { host.step({delta: dt, pick}); return places(); };
  let was = places(), speed, fastest = 0, jolt = 0;
  const bolt = {id: BOLT, instance: 0};
  for (let i = 0; i < 900; i++) {
    const now = step(i === 30 || i === 400 || i === 480 ? bolt : undefined);
    const next = now.map((p, k) => size(sub(p, was[k])) / dt);
    fastest = Math.max(fastest, ...next);
    // A tap halfway turns the parts around at once, by design.
    if (speed && i !== 480) jolt = Math.max(jolt, ...next.map((v, k) => Math.abs(v - speed[k])));
    speed = next;
    was = now;
  }
  assert.ok(fastest < 5, `at most ${fastest} a second`);
  assert.ok(jolt < 0.4, `speed changes by ${jolt} in a frame`);
  t.diagnostic(`fastest ${fastest.toFixed(2)} a second, largest change of speed in a frame ${jolt.toFixed(3)}`);
});

test('the exploded parts are clear of each other', () => {
  const host = open(), all = parts(host);
  const span = (p, i) => {
    const m = matrices(host, 30 + p), f = matrices(host, FLANGE), axis = unit(column(f, 0, 2)), scale = size(column(f, 0, 2));
    const z = all[p].points.map(q => dot(sub(carry(m, i, q), column(f, 0, 3)), axis) / scale);
    return [Math.min(...z), Math.max(...z)];
  };
  // assembled: the bolt head sits on its washer, the washer on the plate
  assert.ok(Math.abs(span(5, 0)[0] - 0.42) < 0.01 && Math.abs(span(4, 0)[1] - 0.74) < 0.01);
  host.tap(BOLT);
  const flange = span(0, 0), gasket = span(1, 0), shaft = span(2, 0);
  assert.ok(shaft[1] < gasket[0] && gasket[1] < flange[0]);
  for (let i = 0; i < 6; i++) {
    const washer = span(5, i), bolt = span(4, i);
    assert.ok(washer[0] > 0.42 && bolt[0] > washer[1]);
  }
  // six bolts on a circle of 1.5, 60 degrees apart
  const f = matrices(host, FLANGE), b = matrices(host, BOLT), axis = unit(column(f, 0, 2)), scale = size(column(f, 0, 2));
  const spokes = Array.from({length: 6}, (_, i) => { const d = sub(column(b, i, 3), column(f, 0, 3)); return add(d, axis, -dot(d, axis)); });
  spokes.forEach((s, i) => {
    assert.ok(Math.abs(size(s) / scale - 1.5) < 1e-5);
    assert.ok(Math.abs(dot(unit(s), unit(spokes[(i + 1) % 6])) - 0.5) < 1e-5);
  });
});

test('a still picture sends nothing, and a turned camera redraws while paused', () => {
  const host = open();
  for (let i = 0; i < 3; i++) assert.equal(host.step({delta: 0}).records.length, 0);
  host.eye = [5, 2, 11];
  const {records} = host.step({delta: 0});
  assert.ok(records.length && records.every(r => r.op === 12 || r.op === 8));
  assert.ok(records.every(r => r.op !== 12 || r.id >= CONTOURS), 'the parts stay where they are');
  assert.equal(host.step({delta: 0}).records.length, 0);
  assert.ok(host.step({delta: 0, width: 400, height: 700, resize: true}).records.length, 'a new size needs new widths');
});

test('hidden lines fit from every side, and odd cameras do no harm', t => {
  const host = open();
  let seed = 20261231, most = [0, 0], bytes = 0;
  const random = () => (seed = Math.imul(seed, 1664525) + 1013904223 >>> 0) / 2**32;
  host.tap(FLANGE);
  for (const pick of [undefined, {id: BOLT, instance: 0}]) {
    for (let i = 0; i < 240; i++) {
      const z = 2*random() - 1, a = 2*Math.PI*random(), r = Math.sqrt(1 - z*z), d = [0.01, 1, 4, 13, 60, 1e4][i % 6];
      host.eye = [d*r*Math.cos(a), d*z, d*r*Math.sin(a)];
      bytes = Math.max(bytes, host.step({delta: 0, pick: i ? undefined : pick}).bytes);
      if (i % 5 === 4) most = [CONTOURS, CREASES].map((l, k) => Math.max(most[k], ribbons(host, l).length));
    }
  }
  assert.ok(most[0] < 0.75 * 48 * 256 && most[1] < 0.75 * 64 * 256, `${most}`);
  t.diagnostic(`at most ${most[0]} and ${most[1]} ribbons, ${bytes} bytes in a frame`);
});

test('cutaway uses an explicit export and redraws once per paused change', () => {
  assert.throws(() => openScene(wasm), {code: 'MODULE'});
  const host = open();
  assert.equal(host.step({pointer: [0.5, -16]}).bytes, 16);
  assert.ok(host.step({control: 0}).records.length);
  assert.equal(host.step({control: 0}).bytes, 16);
  const closed = matrices(host, BOLT).slice();
  host.step({control: 359, pick: {id: BOLT, instance: 0}, delta: 0});
  assert.notDeepEqual(matrices(host, BOLT), closed);
  assert.equal(host.step().bytes, 16);
  assert.ok(host.step({control: 360}).records.length);
  assert.equal(host.step().bytes, 16);
  assert.throws(() => host.step({control: 361}), {code: 'FRAME'});
});

test('turning the cut replaces both plates with capped halves and preserves the shaft', () => {
  const host = open();
  const geometry = id => host.objects.objects.get(id).vertices;
  const originals = [10, 11, 12].map(id => geometry(id).slice());
  for (const axis of [0, 1]) {
    host.step({control: axis * 90});
    for (const id of [10, 11]) {
      const v = geometry(id);
      let cap = 0, body = 0;
      for (let i = axis; i < v.length; i += 6) {
        assert.ok(v[i] <= 1e-6);
        if (Math.abs(v[i]) < 1e-6 && v[i + 3] > 0.99999) cap++;
        if (v[i] < -0.1) body++;
      }
      assert.ok(cap >= 3 && body >= 3, 'expected a cap and retained body');
    }
    assert.deepEqual(geometry(12), originals[2]);
  }
  host.step({control: 360});
  originals.forEach((v, i) => assert.deepEqual(geometry(10 + i), v));
});
