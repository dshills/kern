package tests

import "testing"

// Wasm libraries have no heap. The host supplies the labels and workspace.
const wasmGraphComponentsLibrary = `module lib
import "std/graph"

// Returns 0 with the number of components in info[0], 1..4 with the required
// length of b, labels, parent or size, or 5 or 6 with a bad edge in a or b.
func label(nodes: usize, a: view[]usize, b: view[]usize, labels: edit[]usize, parent: edit[]usize, size: edit[]usize, info: edit[]usize) -> u32 {
    match graph.components_into(nodes, a, b, labels, parent, size) {
        Ok(count) => { info[0usize] = count; return 0u32 }
        Err(e) => {
            match e {
                EdgeCount(n) => { info[0usize] = n; return 1u32 }
                ShortLabels(n) => { info[0usize] = n; return 2u32 }
                ShortParent(n) => { info[0usize] = n; return 3u32 }
                ShortSize(n) => { info[0usize] = n; return 4u32 }
                BadA(at) => { info[0usize] = at; return 5u32 }
                BadB(at) => { info[0usize] = at; return 6u32 }
            }
        }
    }
}

contract { requires "a, b, labels, parent and size address na, nb, nl, np and ns usizes; info addresses 1 usize; all are aligned and disjoint" }
func label_raw(nodes: usize, a: RawPtr[usize], na: usize, b: RawPtr[usize], nb: usize, labels: RawPtr[usize], nl: usize, parent: RawPtr[usize], np: usize, size: RawPtr[usize], ns: usize, info: RawPtr[usize]) -> u32 {
    unsafe {
        with av := ptr_view_seq(a, na) {
        with bv := ptr_view_seq(b, nb) {
        with la := ptr_edit_seq(labels, nl) {
        with pa := ptr_edit_seq(parent, np) {
        with si := ptr_edit_seq(size, ns) {
        with ou := ptr_edit_seq(info, 1usize) {
            return label(nodes, av, bv, la, pa, si, ou)
        } } } } } }
    }
}

extern "C" func graph_components(nodes: usize, a: RawPtr[usize], na: usize, b: RawPtr[usize], nb: usize, labels: RawPtr[usize], nl: usize, parent: RawPtr[usize], np: usize, size: RawPtr[usize], ns: usize, info: RawPtr[usize]) -> u32 {
    return label_raw(nodes, a, na, b, nb, labels, nl, parent, np, size, ns, info)
}
`

const wasmGraphComponentsHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";

const [path, arch] = process.argv.slice(1);
const wide = arch === "wasm64", word = wide ? BigInt : Number;
const Words = wide ? BigUint64Array : Uint32Array;
const SLOTS = 512, REGION = SLOTS * 8;
const names = ["a", "b", "labels", "parent", "size", "info"];
const lib = openLibrary(readFileSync(path), {graph_components: Array(12).fill("usize")}, arch, {graph_components: "u32"});
const base = lib.reserve(names.length * REGION);
const at = Object.fromEntries(names.map((name, i) => [name, base + word(i * REGION)]));
// A view is kept until the memory grows, which detaches it.
const views = {};
const words = name => {
  if (!views[name]?.length) {
    const b = lib.view(at[name], REGION, 8);
    views[name] = new Words(b.buffer, b.byteOffset, SLOTS);
  }
  return views[name];
};
// The workspace is not cleared between calls: every call reuses it.
for (const name of names) words(name).fill(word(77777));

// Lengths default to exactly what is needed. What lies past them, and on
// refusal everything, must not change.
function run(nodes, a, b, [nl, np, ns] = [nodes, nodes, nodes]) {
  words("a").set(a.map(word));
  words("b").set(b.map(word));
  const work = ["labels", "parent", "size"];
  // Bytes, because comparing that many BigInts is slow.
  const bytes = (name, from) => Buffer.from(words(name).slice(from).buffer);
  const before = work.map(name => bytes(name, 0));
  const status = lib.call("graph_components", word(nodes), at.a, word(a.length), at.b, word(b.length),
    at.labels, word(nl), at.parent, word(np), at.size, word(ns), at.info);
  const used = status ? 0 : Number(nodes);
  work.forEach((name, i) =>
    assert.ok(bytes(name, used).equals(before[i].subarray(used * Words.BYTES_PER_ELEMENT)), name));
  const info = Number(words("info")[0]);
  return status ? {status, info} : {count: info, labels: Array.from(words("labels").subarray(0, used), Number)};
}

// Breadth-first search from each unseen node, in ascending order.
function reference(nodes, edges) {
  const near = Array.from({length: nodes}, () => []);
  for (const [a, b] of edges) { near[a].push(b); near[b].push(a); }
  const labels = Array(nodes).fill(-1);
  let count = 0;
  for (let start = 0; start < nodes; ++start) {
    if (labels[start] >= 0) continue;
    ++count;
    labels[start] = start;
    for (const queue = [start]; queue.length;)
      for (const w of near[queue.shift()])
        if (labels[w] < 0) { labels[w] = start; queue.push(w); }
  }
  return {count, labels};
}

function check(nodes, edges) {
  const want = reference(nodes, edges);
  assert.deepEqual(run(nodes, edges.map(e => e[0]), edges.map(e => e[1])), want, JSON.stringify({nodes, edges}));
  return want;
}

// Every simple graph of up to five nodes, then with its edges turned around.
let graphs = 0;
for (let nodes = 0; nodes <= 5; ++nodes) {
  const pairs = [];
  for (let a = 0; a < nodes; ++a) for (let b = a + 1; b < nodes; ++b) pairs.push([a, b]);
  for (let mask = 0; mask < 1 << pairs.length; ++mask, ++graphs) {
    const edges = pairs.filter((_, k) => mask >> k & 1);
    check(nodes, edges);
    check(nodes, edges.toReversed().map(([a, b]) => [b, a]));
  }
}
assert.equal(graphs, 1 + 1 + 2 + 8 + 64 + 1024);

// Larger multigraphs, with loops, of sizes that go up and down.
let seed = 7n;
const below = n => {
  seed = BigInt.asUintN(64, seed * 6364136223846793005n + 1442695040888963407n);
  return Number((seed >> 33n) % BigInt(n));
};
const counts = new Set;
for (let round = 0; round < 400; ++round) {
  const n = 1 + below(80);
  counts.add(check(n, Array.from({length: below(2 * n)}, () => [below(n), below(n)])).count);
}
assert.ok(counts.size > 20, "the generated graphs are too alike");

// The panel with its middle seam cut, and the ring with two links cut.
const panel = [];
for (let y = 0; y < 3; ++y) for (let x = 0; x < 4; ++x) {
  const v = 4 * y + x;
  if (x < 3) panel.push([v, v + 1]);
  if (y < 2) panel.push([v, v + 4]);
  if (x < 3 && y < 2) panel.push([v, v + 5]);
}
assert.equal(panel.length, 23);
const ends = edges => [edges.map(e => e[0]), edges.map(e => e[1])];
assert.deepEqual(run(12, ...ends(panel)), {count: 1, labels: Array(12).fill(0)});
const parted = panel.filter(([a, b]) => !(a % 4 === 1 && b % 4 === 2));
assert.equal(parted.length, 18);
assert.deepEqual(run(12, ...ends(parted)), {count: 2, labels: [0, 0, 2, 2, 0, 0, 2, 2, 0, 0, 2, 2]});
const ring = Array.from({length: 64}, (_, v) => [v, (v + 1) % 64]);
assert.equal(run(64, ...ends(ring.filter((_, i) => i !== 9))).count, 1);
assert.deepEqual(run(64, ...ends(ring.filter((_, i) => i !== 9 && i !== 40))),
  {count: 2, labels: ring.map((_, v) => v > 9 && v <= 40 ? 10 : 0)});

// A chain as long as the workspace, found from its far end.
const chain = Array.from({length: SLOTS - 1}, (_, i) => [SLOTS - 1 - i, SLOTS - 2 - i]);
assert.deepEqual(run(SLOTS, ...ends(chain)), {count: 1, labels: Array(SLOTS).fill(0)});

// Refusals: lengths, then space, then the first bad edge.
const most = wide ? 2n ** 64n - 1n : 2 ** 32 - 1;
assert.deepEqual(run(6, [0, 9], [1], [0, 0, 0]), {status: 1, info: 2});
assert.deepEqual(run(6, [0, 9], [1, 1], [5, 0, 0]), {status: 2, info: 6});
assert.deepEqual(run(6, [0, 9], [1, 1], [6, 5, 0]), {status: 3, info: 6});
assert.deepEqual(run(6, [0, 9], [1, 1], [6, 6, 5]), {status: 4, info: 6});
assert.deepEqual(run(most, [0], [1], [6, 6, 6]), {status: 2, info: Number(most)});
assert.deepEqual(run(6, [0, 6, 7], [1, 6, 1]), {status: 5, info: 1});
assert.deepEqual(run(6, [0, 5, 7], [1, most, 1]), {status: 6, info: 1});
assert.deepEqual(run(0, [], []), {count: 0, labels: []});
assert.deepEqual(run(0, [0], [0]), {status: 5, info: 0});
`

func TestWasmGraphComponents(t *testing.T) {
	testWasmStdLibrary(t, wasmGraphComponentsLibrary, wasmGraphComponentsHost)
}
