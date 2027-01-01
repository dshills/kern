import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {mkdtempSync, readFileSync, rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';

export function compile() {
  const cwd = import.meta.dirname;
  const dir = mkdtempSync(join(tmpdir(), 'dirty-budget-'));
  try {
    const kern = process.env.KERN || join(dir, 'kern');
    const wasm = join(dir, 'dirty.wasm');
    if (!process.env.KERN) execFileSync('go', ['build', '-o', kern, './cmd/kern'],
      {cwd: join(cwd, '../../..'), stdio: 'inherit'});
    execFileSync(kern, ['build', '--target=wasm32', '--opt=release', '-o', wasm],
      {cwd, stdio: 'inherit'});
    return new WebAssembly.Module(readFileSync(wasm));
  } finally {
    rmSync(dir, {recursive: true, force: true});
  }
}

export function batch(module, n) {
  const {memory, frame, plan_bytes} = new WebAssembly.Instance(module, {
    env: {kern_trap() { throw Error('Kern trap'); }}
  }).exports;
  assert.equal(plan_bytes(), 72);
  // Reserve all views before use. Two input slots allow alternating hot frames.
  const base = memory.grow(Math.ceil((72 + n*64 + 2*n*8) / 65536)) * 65536;
  const plan = new Uint32Array(memory.buffer, base, 18);
  const words = new Uint32Array(memory.buffer, base + 72, n*16);
  for (let i = 0; i < words.length; i += 16)
    for (let j = 0; j < 16; j += 5) words[i+j] = 0x3f800000;
  function prepare(slot, changes, budget) {
    assert.ok(changes.length <= n);
    const edits = new Uint32Array(memory.buffer, base + 72 + n*64 + slot*n*8, n*2);
    changes.forEach(([at, bits], j) => {
      assert.ok(Number.isInteger(at) && at >= 0 && at < words.length);
      edits[2*j] = at;
      edits[2*j+1] = bits;
    });
    const count = changes.length, limit = Math.min(count, budget);
    return () => frame(base, words.byteOffset, n, edits.byteOffset, count, limit);
  }
  function ranges() {
    assert.ok(plan[0] <= 8);
    const spans = [];
    let covered = 0, end = -1;
    for (let j = 0; j < plan[0]; j++) {
      const lo = plan[2+j*2], hi = plan[3+j*2];
      assert.ok(end < lo && lo < hi && hi <= n);
      spans.push([lo, hi]);
      covered += hi-lo;
      end = hi;
    }
    assert.equal(covered, plan[1]);
    return spans;
  }
  return {words, prepare, ranges};
}

export function patterns(n) {
  const list = (k, f) => Array.from({length:k}, (_, i) => f(i));
  const clustered = list(32, i => (i*13%32)*2);
  return {
    clustered9: clustered.slice(0,9),
    clustered12: clustered.slice(0,12),
    clustered16: clustered.slice(0,16),
    clustered32: clustered,
    scattered32: list(32, i => (i*13%32)*(n/32)),
    alternating: list(n/2, i => 2*i)
  };
}

// At most one compaction per edit, so the edit count is unrestricted.
export const budgets = [0, 1, 4, 8, Infinity];

export const editsFor = (indices, phase) =>
  indices.map((i,j) => [16*i+12, 0x3f800000 + phase*65536 + j]);

function timedPair(module, n, indices, budget) {
  const {prepare, ranges} = batch(module, n);
  const a = prepare(0, editsFor(indices, 0), budget);
  const b = prepare(1, editsFor(indices, 1), budget);
  const runs = a(), spans = ranges();
  assert.equal(b(), runs);
  assert.deepEqual(ranges(), spans);
  return {spans, sample(pairs) {
    let sum = 0;
    const start = performance.now();
    for (let i = 0; i < pairs; i++) sum += a() + b();
    const elapsed = performance.now() - start;
    assert.equal(sum, pairs*2*runs);
    return elapsed*1000/(2*pairs);
  }};
}

if (import.meta.main) {
  const module = compile();
  console.log('matrices pattern policy us bytes runs');
  for (const n of [256, 4096]) {
    for (const [name, indices] of Object.entries(patterns(n))) {
      const methods = budgets.map(limit => timedPair(module, n, indices, limit));
      const samples = methods.map(() => []);
      for (let round = 0; round < 20; round++) {
        for (let j = 0; j < methods.length; j++) {
          const i = (round+j) % methods.length;
          const us = methods[i].sample(name === 'alternating' && n === 4096 ? 256 : 4096);
          if (round >= 5) samples[i].push(us);
        }
      }
      methods.forEach(({spans}, i) => {
        const bytes = spans.reduce((sum,[a,b]) => sum + 64*(b-a), 0);
        const policy = budgets[i] === Infinity ? 'unlimited' : budgets[i] || 'full';
        console.log(n, name, policy, samples[i].sort((a,b) => a-b)[7].toFixed(3), bytes, spans.length);
      });
    }
  }
}
