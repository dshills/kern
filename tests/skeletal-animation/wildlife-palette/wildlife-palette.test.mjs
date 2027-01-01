// Compares the PAL1 wildlife build (examples/web-graphics/wildlife/palette)
// with the CPU build, frame by frame, on wasm32.
//
//     node --test tests/skeletal-animation/wildlife-palette/wildlife-palette.test.mjs
//
// Needs Go, Node, clang and wasm-ld. KERN names the compiler to test instead
// of one built from this checkout, and Go is then not needed. The compiler's
// std/scene must have the PAL1 writer. Nothing here draws: a pass says both
// builds describe the same picture, not that a renderer shows it.
import test from 'node:test';
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {mkdtempSync, readFileSync, rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join, resolve} from 'node:path';
import {encodeInput, SceneRegistry} from '../../../examples/web-graphics/scene-protocol.mjs';
import {openScene} from '../../../examples/web-graphics/scene-session.mjs';
import {posedBounds} from '../../../examples/web-graphics/direct/palette-bounds.mjs';

const root = resolve(import.meta.dirname, '../../..');
const PARTS = [0, 1, 2, 3, 4];
const ACTOR = 1, CAMERA = 5, GEOMETRY = 10, MATERIAL = 20, MESH = 30, SKIN = 40, PALETTE = 50;
const JOINTS = 29, VERTICES = 6510;
const POSE_BYTES = 20 + 48*JOINTS;
const MOVING = 16 + POSE_BYTES + 56 + 52, RESTING = MOVING - 52;
// rig.State ends with Weights, Vertices, then Seconds (f64) and Actor (three f64).
// rig.PaletteState omits Weights and Vertices, ending directly with Seconds and Actor.
const CLOCK = 32, WEIGHTS = 16000*24, DEFORMED = 16000*24;
const STACK = 524288; // kern.mod

// Rows are rounded to f32, at most 2^-25 each on entries up to 1. Vertices
// lie within 1.3 m and translations within 2 m, so three products and a
// translation move a point by less than 1.8e-7 m. Rounding the CPU vertex
// and the weights adds less than 1e-7. Normals see less, over a blend length
// kept above 0.5 below.
const TOLERANCE = 3e-7;
// A shader also rounds every product and sum: eight more steps at 2^-24.
const SHADER_TOLERANCE = 1e-6;

const dir = mkdtempSync(join(tmpdir(), 'kern-wildlife-palette-'));
test.after(() => rmSync(dir, {recursive: true, force: true}));
const kern = process.env.KERN || join(dir, 'kern');
if (!process.env.KERN) execFileSync('go', ['build', '-o', kern, './cmd/kern'], {cwd: root, stdio: 'inherit'});

function compile(level, entry) {
  const out = join(dir, level + (entry ? '-palette' : '-cpu') + '.wasm');
  try {
    execFileSync(kern, ['build', '--target=wasm32', '--opt=' + level, '-o', out, ...(entry ? [entry] : [])],
      {cwd: join(root, 'examples/web-graphics/wildlife'), env: {...process.env, KERN_ROOT: root}, encoding: 'utf8'});
  } catch (error) {
    throw Error('kern build failed\n' + error.stdout + error.stderr);
  }
  return new WebAssembly.Module(readFileSync(out));
}
const builds = ['debug', 'release'].map(level =>
  ({level, cpu: compile(level), palette: compile(level, 'palette/main.kern')}));

// Runs a module without a session, to keep the raw frame, state and stack.
function open(module, profile) {
  const {exports: e} = new WebAssembly.Instance(module, {env: {kern_trap(...args) {
    throw Error('Unexpected Kern trap ' + args);
  }}});
  const size = e.scene_state_bytes(), capacity = e.scene_output_bytes();
  const state = e.memory.grow(Math.ceil((size + 96 + capacity) / 65536) + 1) * 65536;
  const input = Math.ceil((state + size) / 16) * 16, output = input + 80;
  const memory = new Uint8Array(e.memory.buffer);
  // --stack-first puts the stack at the bottom, above 16 reserved bytes.
  memory.fill(0xa5, 16, STACK);
  const registry = new SceneRegistry({profile});
  let tick = 0;
  return {
    version: e.scene_version(), registry,
    state: () => memory.slice(state, state + size),
    stack: () => STACK - memory.subarray(0, STACK).findIndex((x, i) => i >= 16 && x !== 0xa5),
    step(frame) {
      const {camera} = registry;
      encodeInput(memory.subarray(input, input + 80), {width: 1200, height: 780,
        eye: camera?.eye, target: camera?.target, ...frame, tick, setup: tick === 0});
      tick++;
      const n = e.scene_step(state, input, output, capacity);
      assert.ok(n >= 16, 'scene_step returned ' + n);
      const bytes = Buffer.from(memory.slice(output, output + n));
      registry.stage(bytes).commit();
      return bytes;
    },
  };
}

function records(bytes) {
  const out = [];
  for (let at = 16; at < bytes.length; at += bytes.readUInt32LE(at + 4)) {
    out.push({op: bytes.readUInt32LE(at), id: bytes.readUInt32LE(at + 8),
      bytes: bytes.subarray(at, at + bytes.readUInt32LE(at + 4))});
  }
  assert.equal(out.length, bytes.readUInt32LE(12));
  return out;
}

const bound = id => id >= GEOMETRY && id < GEOMETRY + 5 || id >= MESH && id < MESH + 5;
// Everything but the deer's surface must be the same records, in order.
function compareRecords(cpu, palette) {
  assert.equal(cpu.readUInt32LE(4), 1);
  assert.equal(palette.readUInt32LE(4), 4);
  const a = records(cpu).filter(r => !(bound(r.id) && [2, 4].includes(r.op)));
  const b = records(palette).filter(r => !(r.op >= 18 || bound(r.id) && r.op === 2));
  assert.deepEqual(b.map(r => [r.op, r.id]), a.map(r => [r.op, r.id]));
  for (const [i, r] of a.entries()) assert.ok(r.bytes.equals(b[i].bytes), 'record ' + r.op + ' of ID ' + r.id);
}

// Blends as specs/skeletal-animation/palette describes, from the registry
// alone, and returns the largest difference from the CPU's vertices.
function surfaceError(cpu, palette, round = x => x) {
  let worst = 0, shortest = 1, count = 0;
  for (const i of PARTS) {
    const leaf = palette.objects.get(MESH + i), mesh = cpu.objects.get(MESH + i);
    const {joints, weights, geometry} = palette.objects.get(leaf.skin);
    const {rows} = palette.objects.get(leaf.palette);
    const rest = palette.objects.get(geometry), posed = cpu.objects.get(mesh.geometry);
    assert.equal(rest.vertices.length, posed.vertices.length);
    assert.deepEqual(rest.indices, posed.indices);
    assert.deepEqual([leaf.parent, leaf.material], [mesh.parent, mesh.material]);
    count += rest.vertices.length / 6;
    for (let v = 0, k = 0; v < rest.vertices.length; v += 6, k += 4) {
      const out = [0, 0, 0, 0, 0, 0];
      for (let j = k; j < k + 4 && weights[j] > 0; j++) {
        for (let c = 0; c < 3; c++) {
          const r = 12*joints[j] + 4*c;
          const dot = at => round(round(round(rows[r]*rest.vertices[at]) +
            round(rows[r+1]*rest.vertices[at+1])) + round(rows[r+2]*rest.vertices[at+2]));
          out[c] = round(out[c] + round(weights[j]*round(dot(v) + rows[r+3])));
          out[c+3] = round(out[c+3] + round(weights[j]*dot(v + 3)));
        }
      }
      const length = Math.hypot(out[3], out[4], out[5]);
      shortest = Math.min(shortest, length);
      for (let c = 0; c < 6; c++) {
        worst = Math.max(worst, Math.abs((c < 3 ? out[c] : out[c]/length) - posed.vertices[v+c]));
      }
    }
  }
  assert.equal(count, VERTICES);
  assert.ok(shortest > 0.5, 'a normal nearly cancelled: ' + shortest);
  return worst;
}

function pair(build) {
  const cpu = open(build.cpu), palette = open(build.palette, 'PAL1');
  let worst = 0;
  return {
    cpu, palette,
    get worst() { return worst; },
    step(frame = {}) {
      const a = cpu.step(frame), b = palette.step(frame);
      compareRecords(a, b);
      const error = surfaceError(cpu.registry, palette.registry);
      assert.ok(error <= TOLERANCE, 'surface differs by ' + error);
      worst = Math.max(worst, error);
      return [a, b];
    },
  };
}

for (const build of builds) {
  test('setup sends one palette, five skins and the rest mesh (' + build.level + ')', t => {
    const p = pair(build);
    assert.deepEqual([p.cpu.version, p.palette.version], [1, 4]);
    const [cpu, bytes] = p.step();
    const {objects} = p.palette.registry;
    const added = records(bytes).filter(r => r.op >= 18);
    assert.deepEqual(added.map(r => [r.op, r.id]),
      [[19, PALETTE], ...PARTS.flatMap(i => [[18, SKIN + i], [20, MESH + i]])]);
    assert.deepEqual(PARTS.map(i => objects.get(MESH + i).palette), Array(5).fill(PALETTE));
    assert.equal(objects.get(PALETTE).owner, ACTOR);
    assert.equal(objects.get(PALETTE).jointCount, JOINTS);
    assert.equal(objects.size, p.cpu.registry.objects.size + 6);
    assert.equal(p.palette.registry.retainedBytes - p.cpu.registry.retainedBytes, 24*VERTICES + 48*JOINTS);
    t.diagnostic(JSON.stringify({cpuSetup: cpu.length, paletteSetup: bytes.length,
      cpuState: p.cpu.state().length, paletteState: p.palette.state().length,
      cpuStack: p.cpu.stack(), paletteStack: p.palette.stack()}));
  });

  test('every 60 Hz frame matches through walk, listen and restart (' + build.level + ')', t => {
    const p = pair(build);
    p.step();
    const skins = PARTS.map(i => p.palette.registry.objects.get(GEOMETRY + i));
    let shader = 0, cpuBytes = 0;
    for (let tick = 1; tick <= 780; tick++) {
      const [a, b] = p.step({delta: 1/60});
      cpuBytes = a.length;
      const ops = records(b).map(r => r.op);
      assert.deepEqual(ops, ops.length === 3 ? [21, 6, 9] : [21, 6]);
      assert.equal(b.length, ops.length === 3 ? MOVING : RESTING);
      if (tick % 30 === 0) shader = Math.max(shader, surfaceError(p.cpu.registry, p.palette.registry, Math.fround));
    }
    assert.ok(shader <= SHADER_TOLERANCE, 'f32 blend differs by ' + shader);
    assert.ok(p.cpu.registry.objects.get(ACTOR).transform.translation[2] < -5.5);
    PARTS.forEach(i => assert.equal(p.palette.registry.objects.get(GEOMETRY + i), skins[i]));
    t.diagnostic(JSON.stringify({worst: p.worst, shader, cpuBytes, paletteBytes: MOVING}));
  });

  test('uneven clocks, pauses, orbits and picks match (' + build.level + ')', () => {
    const p = pair(build);
    p.step();
    const actorZ = () => p.palette.registry.objects.get(ACTOR).transform.translation[2];
    for (const id of PARTS.map(i => MESH + i)) {
      for (const delta of [0.1, 1/120, 0.05, 1/30, 0.1, 0.1, 0.1, 0.1, 1/60, 0.1]) p.step({delta});
      // The next camera starts from wherever the user has dragged it.
      p.step({delta: 0.1, eye: [1, 2, -4 + id/10], target: [0.3, 0.5, -1]});
      const far = actorZ();
      assert.ok(far < -0.1);
      assert.deepEqual(p.step({delta: 0}).map(x => x.length), [16, 16]);
      // Picks beside the deer do not restart it, whether paused or not.
      for (const other of [MESH - 1, MESH + 5, PALETTE]) {
        assert.equal(p.step({delta: 0, pick: {id: other}})[1].length, 16);
        p.step({delta: 0.01, pick: {id: other}});
      }
      assert.ok(actorZ() < far);
      // A pick on the deer restarts it, even with time passing.
      p.step({delta: id % 2 ? 0.1 : 0, pick: {id}});
      assert.ok(Math.abs(actorZ()) < 1e-6);
    }
  });

  test('no vertex is deformed in Wasm and PAL1 omits CPU deformation scratch (' + build.level + ')', () => {
    const p = pair(build);
    const buffer = state => state.subarray(state.length - CLOCK - DEFORMED, state.length - CLOCK);
    p.step();
    const before = [p.cpu, p.palette].map(x => x.state());
    assert.equal(before[0].length - before[1].length, WEIGHTS + DEFORMED);
    for (let i = 0; i < 30; i++) p.step({delta: 0.1});
    const after = [p.cpu, p.palette].map(x => x.state());
    // The CPU build shows that this is where deformed vertices live and change.
    assert.ok(buffer(after[0]).some(x => x !== 0));
    assert.ok(!Buffer.from(buffer(after[0])).equals(buffer(before[0])));
    // The PAL1 build omits Weights and Vertices and leaves everything before CLOCK immutable after setup.
    const end = before[1].length - CLOCK;
    assert.ok(Buffer.from(after[1].subarray(0, end)).equals(before[1].subarray(0, end)));
  });

  test('a PAL1 session admits each pose and replays a skinned pick (' + build.level + ')', t => {
    const size = {width: 1200, height: 780};
    assert.throws(() => openScene(build.palette), /version/);
    let admitted = 0;
    const session = openScene(build.palette, {profile: 'PAL1', preflight({objects}) {
      for (const i of PARTS) {
        const leaf = objects.get(MESH + i), skin = objects.get(leaf.skin);
        const box = posedBounds(skin, objects.get(skin.geometry), objects.get(leaf.palette));
        assert.ok(box.min.every(x => x > -2) && box.max.every(x => x < 2));
      }
      admitted++;
      return true;
    }});
    const step = frame => { const s = session.step({...size, ...frame}); s.commit(); return s; };
    const {registry} = session;
    step({});
    const rest = registry.objects.get(PALETTE), retained = registry.retainedBytes, {memoryBytes} = session;
    for (let i = 0; i < 400; i++) {
      step({delta: 1/30});
      assert.equal(registry.retainedBytes, retained);
    }
    const moved = registry.objects.get(PALETTE);
    assert.notDeepEqual(moved.rows, rest.rows);
    for (const i of PARTS) {
      step({delta: 0.1});
      step({pick: {id: MESH + i, instance: 0xffffffff}});
      assert.deepEqual(registry.objects.get(PALETTE).rows, rest.rows);
    }
    assert.equal(admitted, 411);
    assert.equal(session.memoryBytes, memoryBytes);
    const cpuSession = openScene(build.cpu);
    t.diagnostic(JSON.stringify({cpuMemory: cpuSession.memoryBytes, paletteMemory: memoryBytes}));
    assert.ok(memoryBytes < cpuSession.memoryBytes);
    cpuSession.dispose();
    session.dispose();
  });
}
