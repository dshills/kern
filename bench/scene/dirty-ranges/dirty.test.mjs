import assert from 'node:assert/strict';
import test from 'node:test';
import {batch, compile, editsFor, patterns} from './bench.mjs';

const module = compile();

// Reference applies every edit independently. Each receiver gets only the
// final word slices named by the plan and persists across frame boundaries.
function replay(n) {
  const producers = [false,true].map(scan => {
    const p = batch(module, n);
    return {...p, scan, received:p.words.slice()};
  });
  const expected = producers[0].words.slice();
  return changes => {
    for (const [at,bits] of changes) expected[at] = bits;
    return producers.map(({scan, words, prepare, ranges, received}) => {
      const count = prepare(0, changes, scan)();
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

  test(n + ' overflow sticks through later writes and resets next frame', () => {
    const step = replay(n), full = [[0,n]];
    assert.deepEqual(step(editsFor([0,2,4,6,8,10,12,14,16,1,n-1], 0)), [full,full]);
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
    assert.deepEqual(step([[1,0], [1,0x80000000], [16,0x3f800000]]), [[[0,2]],[]]);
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
