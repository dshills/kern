// Spline Flight's deck relief, read straight from the bytes of the wasm32
// module by specs/web-graphics/PROTOCOL.md. This shares no code with the
// JavaScript scene host, so it holds whether or not the host knows ops 15, 16.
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
const DECK = 13, MATERIAL = 23, TEXTURE = 50, SIZE = 512, RING = 12, STATIONS = 144;

const sub = (a, b) => a.map((x, k) => x - b[k]);
const scale = (a, s) => a.map(x => x * s);
const dot = (a, b) => a[0] * b[0] + a[1] * b[1] + a[2] * b[2];
const cross = (a, b) => [a[1] * b[2] - a[2] * b[1], a[2] * b[0] - a[0] * b[2], a[0] * b[1] - a[1] * b[0]];
const unit = a => scale(a, 1 / Math.hypot(...a));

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

test('spline-flight deck relief, mip chain, tangents and palettes', t => {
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
  for (const v of vertices) {
    assert.ok(Math.abs(Math.hypot(...v.t) - 1) < 1e-4 && Math.abs(dot(v.t, v.n)) < 1e-4);
    assert.equal(v.w, 1);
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
      worst = Math.min(worst, dot(unit(du), x.t), dot(unit(dv), cross(x.n, x.t)));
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
  }
  // A lane seam runs down the middle of the top, and a cross seam under each arch.
  const top = [0, 1].map(j => vertices[j].uv[1]);
  assert.ok(Math.abs(top[0] + top[1]) < 1e-5 && top[1] > 1.2 && top[1] < 1.4, `top covers ${top}`);
  for (let arch = 0; arch < 36; arch++) {
    assert.ok(Math.abs(vertices[RING * 4 * arch].uv[0] - 2 * arch) < 0.02, `seam leaves arch ${arch}`);
  }

  // Flight sends the camera only. Palettes recolor the deck and keep the map.
  const flight = scene.step({delta: 0.016});
  assert.deepEqual([flight.length, flight.records.map(r => r.op)], [68, [9]]);
  const finish = r => [4, 5, 6, 7, 8].map(r.float);
  const seen = [finish(setup.records[index(16, MATERIAL)])];
  for (let p = 1; p <= 3; p++) {
    const {records} = scene.step({pick: 30});
    assert.ok(records.every(r => [3, 7, 8, 16].includes(r.op)), 'a palette uploads no geometry or texture');
    const metal = records.filter(r => r.id === MATERIAL);
    assert.deepEqual(metal.map(r => [r.op, r.word(9)]), [[16, TEXTURE]]);
    seen.push(finish(metal[0]));
  }
  assert.deepEqual(seen[3], seen[0]);
  assert.equal(new Set(seen.map(String)).size, 3);

  t.diagnostic(`setup ${setup.length} of ${scene.capacity} bytes in ${elapsed.toFixed(0)} ms, texture ${map.bytes}, ` +
    `deck ${deck.bytes}; ${(100 * flat / SIZE / SIZE).toFixed(0)}% flat, steepest ${(Math.acos(steepest) * 180 / Math.PI).toFixed(0)} degrees; ` +
    `tangent cosine ${worst.toFixed(5)}, texel aspect ${Math.min(...ratios).toFixed(2)}..${Math.max(...ratios).toFixed(2)}`);
});
