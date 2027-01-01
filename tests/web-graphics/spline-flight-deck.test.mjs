// Spline Flight's deck relief, studio lighting and plinth finish, read straight from the bytes of the wasm32
// module by specs/web-graphics/PROTOCOL.md. This shares no code with the
// JavaScript scene host, so it holds whether or not the host knows ops 15 to 17.
import test from 'node:test';
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {createHash} from 'node:crypto';
import {mkdtempSync, readFileSync, rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {fileURLToPath} from 'node:url';

const root = fileURLToPath(new URL('../../', import.meta.url));
const project = join(root, 'examples/web-graphics/spline-flight');
const DECK = 13, MATERIAL = 23, TEXTURE = 50, STUDIO = 40, SIZE = 512, RING = 12, STATIONS = 144;
const ACCENT = {geometry: 12, material: 22, node: 32}, PLINTH = {geometry: 27, material: 26, node: 44};

const sub = (a, b) => a.map((x, k) => x - b[k]);
const scale = (a, s) => a.map(x => x * s);
const dot = (a, b) => a[0] * b[0] + a[1] * b[1] + a[2] * b[2];
const cross = (a, b) => [a[1] * b[2] - a[2] * b[1], a[2] * b[0] - a[0] * b[2], a[0] * b[1] - a[1] * b[0]];
const unit = a => scale(a, 1 / Math.hypot(...a));

// One op 17 record, looked up by direction as PROTOCOL.md maps its texels.
function checkStudio(records) {
  const found = records.filter(r => r.op === 17);
  assert.deepEqual(found.map(r => r.id), [STUDIO], 'one environment, always under the same ID');
  assert.ok(records.every(r => r.op !== 7), 'the studio replaces the ambient light');
  const [map] = found, W = 64, H = 32;
  assert.deepEqual([map.bytes, map.word(4), map.word(5), map.word(6)], [28 + 12 * W * H, W, H, 1]);
  const texel = (col, row) => [0, 1, 2].map(k => map.float(7 + 3 * (W * row + (col + W) % W) + k));
  const peak = c => Math.max(...c);
  // The texel that looks along (x, y, z).
  const toward = (x, y, z) => texel(
    Math.floor(W * (Math.atan2(z, x) / (2 * Math.PI) + 0.5)),
    Math.min(H - 1, Math.floor(H * (0.5 - Math.asin(y / Math.hypot(x, y, z)) / Math.PI))));

  const all = [];
  for (let row = 0; row < H; row++) for (let col = 0; col < W; col++) all.push(texel(col, row));
  assert.ok(all.flat().every(x => Number.isFinite(x) && x > 0 && x < 8), 'radiance is positive and bounded');

  // Dark floor, brighter horizon between the strips, and brighter softbox.
  const gap = 94 * Math.PI / 180; // midway between two strips
  const floor = peak(toward(0, -1, 0)), horizon = peak(toward(Math.cos(gap), 0.1, Math.sin(gap)));
  const softbox = peak(toward(0, 1, 0));
  assert.ok(floor < 0.03 && horizon > 5 * floor && softbox > 3 * horizon, `floor ${floor}, horizon ${horizon}, softbox ${softbox}`);
  // The softbox is broad, and longer along x than along z.
  assert.ok(peak(toward(0.8, 1, 0)) > 0.9 * softbox && peak(toward(0, 1, 1)) < 0.2 * softbox, 'softbox shape');

  // Bright strips stand towards the key and rim lights, with fainter ones
  // between. Each is above 1, which only HDR can hold, and narrow.
  const row = 13; // about 14 degrees up
  const strips = [];
  for (let col = 0; col < W; col++) {
    const here = peak(texel(col, row));
    if (here > 1 && here >= peak(texel(col - 1, row)) && here > peak(texel(col + 1, row))) strips.push({col, here});
  }
  assert.equal(strips.length, 4, `strips at ${strips.map(x => x.col)}`);
  const lit = Array.from({length: W}, (_, col) => peak(texel(col, row))).filter(x => x > 1).length;
  assert.ok(lit <= 16, `strips cover ${lit} of ${W} columns`);
  for (const id of [41, 42]) {
    const light = records.find(r => r.op === 8 && r.id === id);
    const away = [8, 9, 10].map(i => -light.float(i));
    const strip = peak(toward(away[0], 0.25 * Math.hypot(away[0], away[2]), away[2]));
    assert.ok(strip > 3 && strip > 4 * softbox, `strip at light ${id}: ${strip}`);
  }
  return Buffer.from(map.raw(28)).toString('base64');
}

// The plinth bars have their own mesh, so that their finish can differ from that
// of the lantern fins. They must stand where the arches do, as two whole boxes.
function checkPlinths(records) {
  const find = (op, id) => records.find(r => r.op === op && r.id === id);
  const [bars, fins] = [find(5, PLINTH.node), find(5, ACCENT.node)];
  assert.deepEqual([5, 6].map(bars.word), [PLINTH.geometry, PLINTH.material]);
  assert.deepEqual([5, 6].map(fins.word), [ACCENT.geometry, ACCENT.material]);
  assert.equal(bars.word(7), 36);
  assert.deepEqual(bars.raw(32), fins.raw(32), 'plinths and fins share the placement of the arches');

  const shape = find(2, PLINTH.geometry);
  assert.deepEqual([shape.word(4), shape.word(5)], [48, 72]);
  const at = i => [0, 1, 2].map(k => shape.float(6 + 6 * i + k));
  for (const [bar, x] of [[0, -3.02], [1, 3.02]]) {
    const corners = Array.from({length: 24}, (_, i) => at(24 * bar + i));
    const range = k => [Math.min, Math.max].map(f => f(...corners.map(c => c[k])));
    [[x - 0.51, x + 0.51], [-2.34, -2.02], [-0.43, 0.43]].forEach((want, k) =>
      range(k).forEach((v, i) => assert.ok(Math.abs(v - want[i]) < 1e-5, `plinth ${bar} axis ${k}: ${range(k)}`)));
  }
}

// Glossy tops mirror the key strip as pure white in the two cool palettes, so
// there the bars are satin and darker. The warm one keeps the fins' finish.
function checkPlinthFinish(records, palette) {
  const finish = ({material}) => {
    const found = records.filter(r => r.id === material);
    assert.deepEqual(found.map(r => r.op), [3]);
    return [4, 5, 6, 7, 8].map(found[0].float);
  };
  const fins = finish(ACCENT), bars = finish(PLINTH);
  assert.ok(Math.abs(fins[3] - 0.2) < 1e-6, `palette ${palette} keeps glossy fins`);
  if (palette === 1) return assert.deepEqual(bars, fins);
  assert.ok(bars[3] >= 0.6, `palette ${palette} plinth roughness ${bars[3]}`);
  for (let k = 0; k < 3; k++) assert.ok(Math.abs(bars[k] / fins[k] - 0.85) < 1e-3, `palette ${palette} plinth color ${bars}`);
}

function open(path) {
  const trap = (kind, start, end) => { throw Error(`trap ${kind} at ${start}..${end}`); };
  const {exports: x} = new WebAssembly.Instance(new WebAssembly.Module(readFileSync(path)), {env: {kern_trap: trap}});
  const capacity = x.scene_output_bytes();
  const stateBytes = Math.ceil(x.scene_state_bytes() / 16) * 16;
  assert.ok(capacity <= 2 ** 24 && stateBytes <= 2 ** 24);
  const state = x.memory.grow(Math.ceil((stateBytes + 80 + capacity) / 65536)) * 65536;
  const input = state + stateBytes, output = input + 80;
  let tick = 0;
  return {capacity, stateBytes, step({delta = 0, pick = 0} = {}) {
    const f = new DataView(x.memory.buffer, input, 80);
    [1, tick, tick ? (pick ? 4 : 0) : 1].forEach((v, i) => f.setUint32(4 * i, v, true));
    f.setFloat32(12, delta, true);
    [1280, 720].forEach((v, i) => f.setUint32(16 + 4 * i, v, true));
    f.setUint32(32, pick, true);
    f.setUint32(36, pick ? 0 : 0xffffffff, true);
    [0, 0, 5, 0, 0, 0].forEach((v, i) => f.setFloat32(40 + 4 * i, v, true));
    tick++;
    const length = x.scene_step(state, input, output, capacity);
    assert.ok(length >= 16, `scene_step returned ${length}`);
    const data = new DataView(x.memory.buffer.slice(output, output + length));
    const word = at => data.getUint32(at, true);
    assert.deepEqual([word(0), word(4), word(8)], [0x4e43534b, 1, length]);
    const records = [];
    for (let at = 16; at < length;) {
      const base = at, bytes = word(at + 4);
      assert.ok(bytes >= 16 && bytes % 4 === 0 && at + bytes <= length);
      records.push({op: word(at), id: word(at + 8), bytes, word: i => word(base + 4 * i),
        float: i => data.getFloat32(base + 4 * i, true), raw: i => new Uint8Array(data.buffer, base + i, bytes - i)});
      at += bytes;
    }
    assert.equal(records.length, word(12));
    return {length, records};
  }};
}

test('spline-flight deck relief, mip chain, tangents, studio, plinths and palettes', t => {
  const dir = mkdtempSync(join(tmpdir(), 'kern-spline-deck-'));
  t.after(() => rmSync(dir, {recursive: true, force: true}));
  const kern = process.env.KERN || join(dir, 'kern');
  if (!process.env.KERN) execFileSync('go', ['build', '-o', kern, './cmd/kern'], {cwd: root, stdio: 'inherit'});
  const path = join(dir, 'scene.wasm');
  execFileSync(kern, ['build', '--target=wasm32', '--opt=release', '-o', path], {cwd: project, stdio: 'inherit'});
  const scene = open(path);
  const start = performance.now();
  const setup = scene.step();
  const elapsed = performance.now() - start;
  const index = (op, id) => setup.records.findIndex(r => r.op === op && r.id === id);

  // One texture, defined before the one material that uses it.
  assert.equal(setup.records.filter(r => r.op === 15).length, 1);
  const at = index(15, TEXTURE);
  assert.ok(at >= 0 && at < index(16, MATERIAL), 'texture comes before its material');
  const map = setup.records[at];
  assert.deepEqual([map.word(4), map.word(5), map.word(6)], [SIZE, SIZE, 1]);
  let chainBytes = 0;
  for (let d = SIZE; d; d >>= 1) chainBytes += 4 * d * d;
  assert.equal(map.bytes, 28 + chainBytes);

  // The state holds the finished chain, but no second image to draw it from.
  assert.ok(scene.stateBytes < chainBytes + 65536, `state takes ${scene.stateBytes} bytes`);

  // Level 0: unit normals out of the surface, mostly flat but not blank.
  const chain = map.raw(28);
  // The relief is drawn in bands. These are the bytes of the whole tile drawn at
  // once, so a wrong row where two bands meet shows here. Update the digest only
  // when the design of the relief changes.
  assert.equal(createHash('sha256').update(chain).digest('hex'), '02e6a2994635f669856ad063d9da13d9a904c2a2b9488562422c16fd4dd4aa8d');
  const decode = o => [0, 1, 2].map(k => 2 * chain[o + k] / 255 - 1);
  const texel = (col, row) => decode(4 * (SIZE * ((row + SIZE) % SIZE) + (col + SIZE) % SIZE));
  let steepest = 1, flat = 0, sum = [0, 0, 0];
  for (let i = 0; i < SIZE * SIZE; i++) {
    const n = decode(4 * i);
    assert.ok(Math.abs(Math.hypot(...n) - 1) < 0.01 && n[2] > 0.5, `texel ${i}: ${n}`);
    assert.equal(chain[4 * i + 3], 255);
    steepest = Math.min(steepest, n[2]);
    if (n[2] > 0.995) flat++;
    sum = sum.map((x, k) => x + n[k] / (SIZE * SIZE));
  }
  assert.ok(steepest < 0.9, `relief is too faint: ${steepest}`);
  assert.ok(flat / SIZE / SIZE > 0.5, `relief is not subtle: ${flat / SIZE / SIZE} flat`);
  assert.ok(Math.abs(sum[0]) < 0.005 && Math.abs(sum[1]) < 0.005, `tile leans: ${sum}`);

  // Panels rise away from their seams, on both sides of the tile's borders.
  // Green points to row 0 and red to higher columns, so away from the panel.
  for (const col of [100, 200, 400]) {
    assert.ok(texel(col, 5)[1] > 0.3 && texel(col, -6)[1] < -0.3, `seam along the track at column ${col}`);
  }
  for (const row of [50, 100, 200]) {
    assert.ok(texel(5, row)[0] < -0.3 && texel(-6, row)[0] > 0.3, `seam across lane 0 at row ${row}`);
    assert.ok(texel(261, row + 256)[0] < -0.3 && texel(250, row + 256)[0] > 0.3, `seam across lane 1 at row ${row}`);
  }

  // Every other level is the renormalized average of the one before.
  for (let d = SIZE, from = 0; d > 1; d /= 2) {
    const to = from + 4 * d * d, half = d / 2;
    for (let y = 0; y < half; y++) for (let x = 0; x < half; x++) {
      const n = [0, 0, 0];
      for (const [i, j] of [[0, 0], [1, 0], [0, 1], [1, 1]]) {
        decode(from + 4 * (d * (2 * y + j) + 2 * x + i)).forEach((v, k) => { n[k] += v; });
      }
      const o = to + 4 * (half * y + x);
      unit(n).forEach((v, k) => assert.ok(Math.abs(chain[o + k] - 127.5 * (v + 1)) < 1.01, `level ${half} texel ${x},${y}`));
    }
    from = to;
  }

  // The deck is op 14, and its frame is that of its texture coordinates.
  const deck = setup.records[index(14, DECK)];
  const [V, I] = [deck.word(4), deck.word(5)];
  assert.deepEqual([V, I], [RING * (STATIONS + 1), 36 * STATIONS]);
  const vertex = i => {
    const f = Array.from({length: 12}, (_, k) => deck.float(6 + 12 * i + k));
    return {p: f.slice(0, 3), n: f.slice(3, 6), uv: f.slice(6, 8), t: f.slice(8, 11), w: f[11]};
  };
  const vertices = Array.from({length: V}, (_, i) => vertex(i));
  const bitangent = v => scale(cross(v.n, v.t), v.w);
  for (const [i, v] of vertices.entries()) {
    assert.ok(Math.abs(Math.hypot(...v.t) - 1) < 1e-4 && Math.abs(dot(v.t, v.n)) < 1e-4);
    assert.equal(v.w, 1, `deck handedness at vertex ${i}`);
  }
  let worst = 1, ratios = [];
  for (let i = 0; i < I; i += 3) {
    const [a, b, c] = [0, 1, 2].map(k => vertices[deck.word(6 + 12 * V + i + k)]);
    const [p, q] = [sub(b.p, a.p), sub(c.p, a.p)];
    const [[u1, v1], [u2, v2]] = [[b.uv[0] - a.uv[0], b.uv[1] - a.uv[1]], [c.uv[0] - a.uv[0], c.uv[1] - a.uv[1]]];
    const area = u1 * v2 - u2 * v1;
    assert.ok(area > 0, 'texture is not mirrored');
    const du = scale(sub(scale(p, v2), scale(q, v1)), 1 / area);
    const dv = scale(sub(scale(q, u1), scale(p, u2)), 1 / area);
    for (const x of [a, b, c]) {
      worst = Math.min(worst, dot(unit(du), x.t), dot(unit(dv), bitangent(x)));
    }
    if (a.n[1] > 0.5 && Math.abs(a.uv[1]) < 1.4) ratios.push(Math.hypot(...du) / Math.hypot(...dv));
  }
  assert.ok(worst > 0.98, `tangent frame leaves the texture: ${worst}`);
  // Bends stretch the outer edge and squeeze the inner one, by design of any
  // swept strip. On average a texel is square.
  const aspect = ratios.reduce((x, y) => x + y) / ratios.length;
  assert.ok(Math.abs(aspect - 1) < 0.1, `texels are not square: ${aspect}`);

  // The loop closes on a whole tile, with the same shading on both sides.
  for (let j = 0; j < RING; j++) {
    const [a, b] = [vertices[j], vertices[RING * STATIONS + j]];
    assert.deepEqual([b.p, b.n, b.t], [a.p, a.n, a.t]);
    assert.deepEqual([b.uv[0] - a.uv[0], b.uv[1]], [72, a.uv[1]]);

    // Matching endpoints can hide a kink or a stretched half-tile on either side.
    for (const station of [STATIONS - 1, 0]) {
      const i = RING * station + j, from = vertices[i], to = vertices[i + RING];
      const edge = `station ${station} to ${station + 1}, profile vertex ${j}`;
      assert.ok(Math.abs(to.uv[0] - from.uv[0] - 72 / STATIONS) < 0.01, `texture repeat at ${edge}`);
      assert.equal(to.uv[1], from.uv[1], `texture drift at ${edge}`);
      assert.ok(dot(from.t, to.t) > 0.995, `tangent kink at ${edge}`);
      assert.ok(dot(bitangent(from), bitangent(to)) > 0.995, `bitangent kink at ${edge}`);
    }
  }
  // A lane seam runs down the middle of the top, and a cross seam under each arch.
  const top = [0, 1].map(j => vertices[j].uv[1]);
  assert.ok(Math.abs(top[0] + top[1]) < 1e-5 && top[1] > 1.2 && top[1] < 1.4, `top covers ${top}`);
  for (let arch = 0; arch < 36; arch++) {
    assert.ok(Math.abs(vertices[RING * 4 * arch].uv[0] - 2 * arch) < 0.02, `seam leaves arch ${arch}`);
  }

  checkPlinths(setup.records);
  checkPlinthFinish(setup.records, 0);

  // Flight sends the camera only. Palettes recolor the deck and keep the map.
  const flight = scene.step({delta: 0.016});
  assert.deepEqual([flight.length, flight.records.map(r => r.op)], [68, [9]]);
  const finish = r => [4, 5, 6, 7, 8].map(r.float);
  const seen = [finish(setup.records[index(16, MATERIAL)])];
  const studios = [checkStudio(setup.records)];
  let paletteBytes = 0;
  for (let p = 1; p <= 3; p++) {
    const {records, length} = scene.step({pick: 30});
    paletteBytes = length;
    assert.ok(records.every(r => [3, 8, 16, 17].includes(r.op)), 'a palette uploads no geometry or texture');
    const metal = records.filter(r => r.id === MATERIAL);
    assert.deepEqual(metal.map(r => [r.op, r.word(9)]), [[16, TEXTURE]]);
    seen.push(finish(metal[0]));
    studios.push(checkStudio(records));
    checkPlinthFinish(records, p % 3);
  }
  assert.deepEqual(seen[3], seen[0]);
  assert.equal(new Set(seen.map(String)).size, 3);
  assert.equal(studios[3], studios[0], 'the third palette change restores the studio');
  assert.equal(new Set(studios).size, 3, 'every palette colors its studio');
  // Room for a second copy of everything but the texture, which is sent once.
  assert.ok(2 * setup.length - map.bytes < scene.capacity, `setup of ${setup.length} bytes in ${scene.capacity}`);
  assert.ok(paletteBytes < 26000, `palette change takes ${paletteBytes} bytes`);

  t.diagnostic(`setup ${setup.length} of ${scene.capacity} bytes in ${elapsed.toFixed(0)} ms, texture ${map.bytes}, palette ${paletteBytes}, ` +
    `deck ${deck.bytes}; ${(100 * flat / SIZE / SIZE).toFixed(0)}% flat, steepest ${(Math.acos(steepest) * 180 / Math.PI).toFixed(0)} degrees; ` +
    `tangent cosine ${worst.toFixed(5)}, texel aspect ${Math.min(...ratios).toFixed(2)}..${Math.max(...ratios).toFixed(2)}`);
});
