import assert from 'node:assert/strict';
import test from 'node:test';
import {batch, compile, editsFor, patterns} from './bench.mjs';

const module = compile();

// Reference applies every edit independently. Each receiver gets only the
// final word slices named by the plan and persists across frame boundaries.
function replay(n) {
  const producers = [false,true].map(merge => {
    const p = batch(module, n);
    return {...p, merge, received:p.words.slice()};
  });
  const expected = producers[0].words.slice();
  return changes => {
    for (const [at,bits] of changes) expected[at] = bits;
    return producers.map(({merge, words, prepare, ranges, received}) => {
      const count = prepare(0, changes, merge)();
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
  test(n + ' coalesces both directions and bridges at capacity', () => {
    const step = replay(n);
    const check = (indices, spans) =>
      assert.deepEqual(step(editsFor(indices, 0)), [spans, spans]);
    check([n-1, 4, 2, 1, 0, 3, 3, n-2], [[0,5],[n-2,n]]);
    check([10,12,14,16,18,20,22,24,11,26],
      [[10,13],[14,15],[16,17],[18,19],[20,21],[22,23],[24,25],[26,27]]);
    check([], []);
  });

  test(n + ' overflow, reset and density boundary', () => {
    const step = replay(n), full = [[0,n]];
    assert.deepEqual(step(editsFor([0,2,4,6,8,10,12,14,16,1,n-1], 0)), [full,
      [[0,5],[6,7],[8,9],[10,11],[12,13],[14,15],[16,17],[n-1,n]]]);
    assert.deepEqual(step([]), [[],[]]);
    const half = Array.from({length:n/2}, (_,i) => i);
    const block = [[0,n/2-1]];
    // Start with fresh identity matrices for the density boundary.
    const next = replay(n);
    assert.deepEqual(next(editsFor(half.slice(0,-1), 0)), [block,block]);
    assert.deepEqual(next(editsFor(half, 1)), [full,full]);
  });

  test(n + ' signed zero, last write wins, restore and identical writes', () => {
    const step = replay(n);
    assert.deepEqual(step([[1,0x80000000], [15,1], [15,0x3f800000]]), [[[0,1]],[[0,1]]]);
    assert.deepEqual(step([[1,0], [1,0x80000000], [16,0x3f800000]]), [[[0,2]],[[0,2]]]);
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
function reference(n, changes, merge) {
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
      if (!merge) return [[0,n]];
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
      assert.deepEqual(step(changes), [false,true].map(m => reference(n, changes, m)));
    };
    const p = patterns(n);
    for (const indices of [p.nine, p.clustered32, p.scattered32, p.repeatOverflow,
      p.earlyBridge, p.lateBridge, p.alternating.slice(0, 70)]) check(indices);
    const anchors = [0,11,21,31,41,51,61,71];
    for (const i of [2,9,13,49,69,73]) {
      check([...anchors, i]);
      check([...anchors, i].reverse());
    }
  });
}
