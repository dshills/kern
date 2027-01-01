import assert from 'node:assert/strict';
import test from 'node:test';
import {batch, budgets, compile, editsFor, patterns} from './bench.mjs';

const module = compile();

// Reference applies every edit independently. Each receiver gets only the
// final word slices named by the plan and persists across frame boundaries.
function replay(n) {
  const producers = budgets.map(budget => {
    const p = batch(module, n);
    return {...p, budget, received:p.words.slice()};
  });
  const expected = producers[0].words.slice();
  return changes => {
    for (const [at,bits] of changes) expected[at] = bits;
    return producers.map(({budget, words, prepare, ranges, received}) => {
      const count = prepare(0, changes, budget)();
      const spans = ranges();
      assert.equal(count, spans.length);
      assert.deepEqual(words, expected);
      for (const [lo,hi] of spans) received.set(words.subarray(lo*16, hi*16), lo*16);
      assert.deepEqual(received, expected);
      return spans;
    });
  };
}

for (const n of [256,4096]) {
  test(n + ' uses the last allowed merge, then falls back on the next overflow', () => {
    const step = replay(n);
    for (const k of [0,1,4,8]) {
      for (const extra of [0,1,0]) {
        const indices = Array.from({length:8+k+extra}, (_,i) => i*2);
        const plans = step(editsFor(indices, extra));
        const spans = [[0,2*(k+extra)+1], ...indices.slice(-7).map(i => [i,i+1])];
        assert.deepEqual(plans, budgets.map(b => b < k+extra ? [[0,n]] : spans));
      }
    }
    assert.deepEqual(step([]), budgets.map(() => []));
  });

  test(n + ' replay every timing pattern and mixed frames bit for bit', () => {
    const step = replay(n);
    for (const indices of Object.values(patterns(n))) {
      for (const phase of [0,1,0]) step(editsFor(indices, phase));
    }
    let seed = 23;
    const random = () => seed = (Math.imul(seed,1664525) + 1013904223) >>> 0;
    for (let frame = 0; frame < 300; frame++) {
      const start = random() % n;
      const width = frame % 3 ? 12 : n;
      const changes = Array.from({length:random()%25}, () => {
        const index = (start + (random() >>> 8)%width)%n;
        return [16*index + (random() >>> 28), random()];
      });
      step(changes);
    }
  });
}

// Rebuild exact runs from a set of covered matrices after each new mark.
// This deliberately avoids the producer's incremental insertion logic.
function reference(n, changes, budget) {
  const covered = new Set();
  let runs = [];
  for (const [at] of changes) {
    const index = Math.floor(at/16);
    if (covered.has(index)) continue;
    covered.add(index);
    runs = [];
    for (const i of [...covered].sort((a,b) => a-b)) {
      if (runs.at(-1)?.[1] === i) runs.at(-1)[1]++;
      else runs.push([i,i+1]);
    }
    if (runs.length > 8) {
      if (budget-- === 0) return [[0,n]];
      const gaps = runs.slice(1).map(([lo], i) => lo-runs[i][1]);
      const j = gaps.indexOf(Math.min(...gaps));
      for (let i = runs[j][1]; i < runs[j+1][0]; i++) covered.add(i);
      runs.splice(j, 2, [runs[j][0], runs[j+1][1]]);
    }
    if (covered.size >= n/2) return [[0,n]];
  }
  return runs;
}

for (const n of [256,4096]) {
  test(n + ' greedy choice agrees with a set model across insertion orders', () => {
    const step = replay(n);
    const check = indices => {
      const changes = editsFor(indices, 1);
      assert.deepEqual(step(changes), budgets.map(m => reference(n, changes, m)));
    };
    const p = patterns(n);
    for (const indices of Object.values(p)) check(indices.slice(0,70));
    // Repeated hits, a swallowed gap and a bridge cost no compactions.
    check([0,2,4,6,8,10,12,14,16,16,1,5,18]);
    const anchors = [0,11,21,31,41,51,61,71];
    for (const i of [2,9,13,49,69,73]) {
      check([...anchors, i]);
      check([...anchors, i].reverse());
    }
  });
}
