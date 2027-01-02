// Run with Node and a compiled ring.wasm. See README.md.
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {openLibrary} from '../../../examples/wasm64/host.mjs';

const wasm = readFileSync(process.argv[2]);
const lib = openLibrary(wasm,
  {simulate: ['usize', 'usize', 'f64', 'u64']}, 'wasm32', {simulate: null});
const stride = 194, count = 64, seed = 42n;
const base = lib.reserve(8 * stride * 12801);

function simulate(strength, steps) {
  const size = (steps + 1) * stride;
  const bytes = lib.view(base, 8 * size, 8);
  const frames = new Float64Array(bytes.buffer, bytes.byteOffset, size);
  frames.fill(NaN);
  lib.call('simulate', base, steps, strength, seed);
  assert(frames.every(Number.isFinite));
  return frames;
}

function measure(strength, steps) {
  const frames = simulate(strength, steps);
  const dt = 0.4 / steps, w = 200 * Math.sin(Math.PI / count);
  let mask = 0n, first, energy = 0, momentum = 0, position = 0;
  for (let tick = 0; tick <= steps; tick++) {
    const at = tick * stride;
    let next = 0n;
    for (let i = 0; i < count; i++) {
      const flag = frames[at + 3 * i + 2];
      assert(flag === 0 || flag === 1);
      if (flag) next |= 1n << BigInt(i);
    }
    assert.equal(next & mask, mask, 'a broken link healed');
    mask = next;
    if (mask) first ??= tick * dt;
    energy = Math.max(energy, Math.abs(frames[at + 192] / 32 - 1));
    momentum = Math.max(momentum, frames[at + 193]);
    if (!mask) {
      const x = 1 + Math.sin(w * tick * dt) / w;
      position = Math.max(position, Math.abs(frames[at] - x));
    }
  }
  // Each gap starts a chain. A closed ring and a single chain both count as one.
  const links = mask.toString(2).padStart(count, '0');
  const pieces = Math.max(1, links.split('1').length - 1);
  const runs = (links + links).split('1').map(run => run.length + 1);
  const largest = Math.min(count, Math.max(...runs));
  console.log(strength, steps, first === undefined ? '-' : (first * 1000).toFixed(4),
    pieces, largest, energy.toExponential(3), momentum.toExponential(3), position.toExponential(3));
  assert(momentum < 1e-10 && energy < 0.005 && position < 3e-6);
  return {mask, pieces, largest, position};
}

console.log('strength steps first_ms pieces largest_nodes energy_rel momentum_SI intact_x_error_m');
for (const [strength, pieces, largest] of [[1, 21, 5], [2, 12, 12], [3, 1, 64]]) {
  let previous;
  for (const steps of [400, 800, 1600, 3200]) {
    const run = measure(strength, steps);
    assert.equal(run.pieces, pieces);
    assert.equal(run.largest, largest);
    if (previous) assert.equal(run.mask, previous.mask);
    if (strength === 3) {
      assert.equal(run.mask, 0n);
      if (previous) assert(run.position < 0.26 * previous.position);
    }
    previous = run;
  }
}
// A deliberately sensitive case. Report differences instead of assuming
// fragment identity is invariant under changes in the time step.
for (const steps of [400, 800, 1600, 3200, 6400, 12800]) measure(1.75, steps);
const saved = simulate(1, 1600).slice();
simulate(2, 1600);
assert.deepEqual(simulate(1, 1600), saved);
