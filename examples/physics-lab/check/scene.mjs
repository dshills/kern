import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {openLibrary} from '../../wasm64/host.mjs';
import {encodeInput, SceneRegistry} from '../../web-graphics/scene-protocol.mjs';

const wasmPath = process.argv[2];
assert(wasmPath, 'usage: node examples/physics-lab/check/scene.mjs <view.wasm>');

const lib = openLibrary(readFileSync(wasmPath), {
  scene_version: [], scene_state_bytes: [], scene_output_bytes: [],
  scene_step: ['usize', 'usize', 'usize', 'u32'],
}, 'wasm32', {
  scene_version: 'u32', scene_state_bytes: 'u32', scene_output_bytes: 'u32', scene_step: 'i32',
});

assert.equal(lib.call('scene_version'), 1);
const stateBytes = lib.call('scene_state_bytes'), outBytes = lib.call('scene_output_bytes');
assert(stateBytes >= 80 && outBytes >= 85436);

const aligned = Math.ceil(stateBytes / 16) * 16;
const state = lib.reserve(aligned + 80 + outBytes), input = state + aligned, output = input + 80;
const hdr = () => { const v = lib.view(state, 80, 8); return new Float64Array(v.buffer, v.byteOffset, 10); };
const outMagic = () => { const v = lib.view(output, 16, 16); return new DataView(v.buffer, v.byteOffset, 16).getUint32(0, true); };
const registry = new SceneRegistry();
let hostTick = 0;

function step({setup = false, delta = 0, action = 0, pick, cap = outBytes, commit = true} = {}) {
  hdr()[0] = action;
  encodeInput(lib.view(input, 80, 16), {setup, tick: setup ? 0 : hostTick, width: 640, height: 480, delta, pick});
  if (!commit) lib.view(output, 16, 16).fill(0);
  const len = lib.call('scene_step', state, input, output, cap);
  if (commit) {
    assert(len >= 16 && len <= cap, `unexpected scene_step length ${len}`);
    registry.stage(lib.view(output, len, 16)).commit();
    hostTick++;
  }
  return {len, h: Array.from(hdr())};
}

function nodePos(idx) {
  for (let id = 40; id < 48; id++) {
    const m = registry.objects.get(id)?.matrices, o = idx * 16;
    if (m && Math.hypot(m[o], m[o + 1], m[o + 2]) > 0.001) return {batch: id, x: m[o + 12], y: m[o + 13], z: m[o + 14]};
  }
  assert.fail(`node ${idx} not active in batches 40..47`);
}

function liveBatches() {
  const active = new Set();
  for (let id = 40; id < 48; id++) {
    const m = registry.objects.get(id)?.matrices;
    for (let o = 0; m && o < m.length; o += 16) if (Math.hypot(m[o], m[o + 1], m[o + 2]) > 0.001) { active.add(id); break; }
  }
  return active;
}
const snapNodes = n => Array.from({length: n}, (_, i) => nodePos(i));

// 1. One-short setup output fails cleanly; setup + live status header.
assert.equal(step({setup: true, cap: 85435, commit: false}).len, -1);
assert.equal(outMagic(), 0);
const s0 = step({setup: true});
assert.equal(s0.len, 85436);
assert.deepEqual(s0.h.slice(0, 5), [0, 0, 0, 1, 64]);
assert(Math.abs(s0.h[5]) < 1e-12);
assert.deepEqual(s0.h.slice(6, 10), [1, 64, 0, 0]);
step({delta: 0.05});
const live = step({delta: 0.05});
assert.deepEqual([live.h[0], live.h[1], live.h[8]], [0, 20, 0]);
assert(Math.abs(live.h[5]) < 0.16);

// 2. Picked free point injects Z impulse; wrong batch pick is ignored.
const p0 = nodePos(0);
assert.deepEqual([p0.batch, p0.z], [40, 0]);
const picked = step({delta: 0.05, pick: {id: p0.batch, instance: 0}});
assert.deepEqual([picked.h[1], picked.h[9]], [30, 1]);
const pos30 = nodePos(0);
assert(pos30.z > 0, `expected picked node Z > 0, got ${pos30.z}`);
assert.equal(step({delta: 0, pick: {id: 41, instance: 0}}).h[9], 1);

// 3. Pause holds state/pose; one-short update output fails cleanly and recovers.
const paused = step({delta: 0});
assert.equal(paused.h[1], 30);
assert.deepEqual(nodePos(0), pos30);
assert.equal(step({delta: 0, cap: paused.len - 1, commit: false}).len, -1);
assert.equal(outMagic(), 0);
const resumed = step({delta: 0});
assert.deepEqual([resumed.len, resumed.h[1]], [paused.len, 30]);

// 4. Single step advances one tick while staying paused.
const one = step({action: 6});
assert.deepEqual([one.h[0], one.h[1], one.h[8]], [0, 31, 0]);
assert.notEqual(nodePos(0).z, pos30.z);
assert.equal(step({delta: 0}).h[1], 31);

// 5. Backward seek replay preserves commands and reproduces state + live poses.
const at60 = step({action: 1060}), nodes60 = snapNodes(64);
assert.equal(at60.h[1], 60);
assert.equal(step({action: 1150}).h[1], 150);
assert.deepEqual(step({action: 1060}).h, at60.h);
assert.deepEqual(snapNodes(64), nodes60);
assert.equal(step({action: 1010}).h[9], 1);
assert.equal(nodePos(0).z, 0);
assert.deepEqual(step({action: 1060}).h, at60.h);
assert.deepEqual(snapNodes(64), nodes60);

// 6. Reset and strength presets (ring modes 3, 2, 1).
for (const [mode, pieces, largest, breaks] of [[3, 1, 64, false], [2, 12, 12, true], [1, 21, 5, true]]) {
  const r = step({action: mode});
  assert.deepEqual([r.h[1], r.h[6], r.h[9]], [0, mode, 0]);
  const end = step({action: 2600});
  assert.equal(end.h[2] > 0, breaks);
  assert.deepEqual([end.h[1], end.h[3], end.h[7], end.h[8]], [1600, pieces, largest, 0]);
}

// 7. Panel modes: mode 4 stays whole; mode 5 splits at 1600 and ignores fixed picks.
assert.equal(step({action: 4}).h[6], 4);
const p4 = step({action: 2600});
assert(p4.h[2] > 0 && p4.h[3] === 1 && p4.h[4] === 0);
const p5s = step({action: 5});
assert.deepEqual([...p5s.h.slice(1, 5), p5s.h[6], p5s.h[7], p5s.h[9]], [0, 0, 1, 0, 5, 12, 3]);
assert.equal(step({delta: 0, pick: {id: 48, instance: 0}}).h[9], 3);
const p5 = step({action: 2600});
assert(p5.h[2] > 0 && Math.abs(p5.h[5]) < 0.48);
assert.deepEqual([p5.h[1], p5.h[3], p5.h[4], p5.h[7], p5.h[8]], [1600, 2, 6, 6, 0]);
assert.equal(liveBatches().size, 2);

console.log(`scene ok: setup=${s0.len}B pick_z=${pos30.z.toFixed(4)} panel_split=${p5.h[3]}x${p5.h[7]}kg`);
