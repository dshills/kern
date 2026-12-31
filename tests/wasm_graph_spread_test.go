package tests

import "testing"

// distances_into computes shortest paths without allocating. The host
// owns the distances and the queue, and reuses both without clearing them.
const wasmGraphSpreadLibrary = `module lib
import "std/graph"

// Status 1..3 reports a bad offset, target or source index. Status 4
// reports the number of entries required in each buffer.
func measure(offsets: view[]usize, targets: view[]usize, sources: view[]usize, dist: edit[]usize, queue: edit[]usize, info: edit[]usize) -> u32 {
    match graph.distances_into(offsets, targets, sources, dist, queue) {
        Ok(u) => { info[0usize] = len(offsets) - 1usize; return 0u32 }
        Err(e) => {
            match e {
                Short(n) => { info[0usize] = n; return 4u32 }
                Invalid(why) => {
                    match why {
                        BadOffset(at) => { info[0usize] = at; return 1u32 }
                        BadPrereq(at) => { info[0usize] = at; return 2u32 }
                        BadRoot(at) => { info[0usize] = at; return 3u32 }
                        Cycle => return 5u32
                        NoMemory => return 6u32
                    }
                }
            }
        }
    }
}

contract { requires "offsets, targets and sources address entries, edges and count usizes; dist and queue address nodes usizes each; info addresses 1 usize; all are aligned and disjoint" }
func measure_raw(offsets: RawPtr[usize], entries: usize, targets: RawPtr[usize], edges: usize, sources: RawPtr[usize], count: usize, nodes: usize, dist: RawPtr[usize], queue: RawPtr[usize], info: RawPtr[usize]) -> u32 {
    unsafe {
        with o := ptr_view_seq(offsets, entries) {
        with t := ptr_view_seq(targets, edges) {
        with src := ptr_view_seq(sources, count) {
        with d := ptr_edit_seq(dist, nodes) {
        with q := ptr_edit_seq(queue, nodes) {
        with ou := ptr_edit_seq(info, 1usize) {
            return measure(o, t, src, d, q, ou)
        } } } } } }
    }
}

extern "C" func graph_spread(offsets: RawPtr[usize], entries: usize, targets: RawPtr[usize], edges: usize, sources: RawPtr[usize], count: usize, nodes: usize, dist: RawPtr[usize], queue: RawPtr[usize], info: RawPtr[usize]) -> u32 {
    return measure_raw(offsets, entries, targets, edges, sources, count, nodes, dist, queue, info)
}
`

const wasmGraphSpreadHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";

const [path, arch] = process.argv.slice(1);
const wide = arch === "wasm64", word = wide ? BigInt : Number;
const Words = wide ? BigUint64Array : Uint32Array;
const SLOTS = 256, REGION = SLOTS * 8, NONE = wide ? 2n ** 64n - 1n : 2 ** 32 - 1;
const names = ["offsets", "targets", "sources", "dist", "queue", "info"];

const lib = openLibrary(readFileSync(path), {graph_spread: Array(10).fill("usize")}, arch, {graph_spread: "u32"});
const base = lib.reserve(names.length * REGION);
const at = Object.fromEntries(names.map((name, i) => [name, base + word(i * REGION)]));
const words = name => { const b = lib.view(at[name], REGION, 8); return new Words(b.buffer, b.byteOffset, SLOTS); };
for (const name of names) words(name).fill(word(0xa5a5a5a5));

// Calls share dist and queue, which keep whatever the last call left there.
function run(offsets, targets, source, capacity) {
  const sources = [source].flat();
  words("sources").set(sources.map(word));
  words("offsets").set(offsets.map(word));
  words("targets").set(targets.map(word));
  const nodes = Math.max(offsets.length - 1, 0);
  const before = names.map(name => words(name).slice());
  const status = lib.call("graph_spread", at.offsets, word(offsets.length), at.targets, word(targets.length),
    at.sources, word(sources.length), word(capacity ?? nodes), at.dist, at.queue, at.info);
  // Only the graph's own slots may change, and none of them after an error.
  const used = status === 0 ? nodes : 0;
  [0, 0, 0, used, used, 1].forEach((from, i) =>
    assert.deepEqual(words(names[i]).slice(from), before[i].slice(from), names[i]));
  const info = Number(words("info")[0]);
  if (status !== 0) return {status, at: info};
  assert.equal(info, nodes);
  return Array.from(words("dist").subarray(0, nodes), d => d === NONE ? null : Number(d));
}

const csr = edges => {
  const offsets = [0];
  for (const list of edges) offsets.push(offsets.at(-1) + list.length);
  return [offsets, edges.flat()];
};

// Relaxes every edge until nothing improves: no queue and no visiting order.
function reference(edges, source) {
  const dist = edges.map((_, v) => [source].flat().includes(v) ? 0 : Infinity);
  for (let changed = true; changed;) {
    changed = false;
    edges.forEach((list, v) => list.forEach(w => {
      if (dist[v] + 1 < dist[w]) { dist[w] = dist[v] + 1; changed = true; }
    }));
  }
  return dist.map(d => d === Infinity ? null : d);
}
const check = (edges, source, want = reference(edges, source)) =>
  assert.deepEqual(run(...csr(edges), source), want, JSON.stringify({edges, source}));

// Repeated edges, a self-edge, a shortcut, a cycle, and nodes 5 and 6 apart.
const plain = [[1, 1, 2], [3, 3], [2, 3, 4], [4, 0], [], [6, 5, 6], []];
check(plain, 0, [0, 1, 1, 2, 2, null, null]);
check(plain, 5, [null, null, null, null, null, 0, 1]);
check(plain, 4, [null, null, null, null, 0, null, null]);
check(plain, 3, [1, 2, 2, 0, 1, null, null]);
check(plain, 0, [0, 1, 1, 2, 2, null, null]);
check([[]], 0, [0]);
check([[0, 0]], 0, [0]);

// Refused before dist or queue is written; the next call is unaffected.
for (const [offsets, targets, source, want] of [
  [[], [], 0, {status: 1, at: 0}],
  [[1, 1], [0], 0, {status: 1, at: 0}],
  [[0, 2, 1, 2], [0, 1], 0, {status: 1, at: 2}],
  [[0, 1, 1], [0, 1], 0, {status: 1, at: 2}],
  [[0, 1, 2], [1, 2], 0, {status: 2, at: 1}],
  [[0], [], 0, {status: 3, at: 0}],
  [[0, 1, 1], [1], 2, {status: 3, at: 0}],
]) assert.deepEqual(run(offsets, targets, source), want, JSON.stringify([offsets, targets, source]));
check(plain, 3, [1, 2, 2, 0, 1, null, null]);

// Empty sources reset the previous distances. Validation precedes writes.
check(plain, [5, 0, 5], [0, 1, 1, 2, 2, 0, 1]);
check(plain, [], Array(7).fill(null));
check([], [], []);
assert.deepEqual(run(...csr(plain), [1, NONE], 0), {status: 3, at: 1});
assert.deepEqual(run(...csr(plain), [], 6), {status: 4, at: 7});
assert.deepEqual(run(...csr(plain), [0], 9), reference(plain, 0));

// Every graph on three nodes, from every source.
for (let bits = 0; bits < 512; ++bits) {
  const edges = [0, 1, 2].map(v => [0, 1, 2].filter(w => bits >> (3 * v + w) & 1));
  for (let source = 0; source < 3; ++source) check(edges, source);
  check(edges, [0, 2]);
}

// Larger sparse multigraphs of changing size, each from every source.
let seed = 11n;
const below = n => {
  seed = BigInt.asUintN(64, seed * 6364136223846793005n + 1442695040888963407n);
  return Number((seed >> 33n) % BigInt(n));
};
for (let round = 0; round < 60; ++round) {
  const n = 1 + below(16);
  const edges = Array.from({length: n}, () => Array.from({length: below(4)}, () => below(n)));
  for (let source = 0; source < n; ++source) check(edges, source);
}

// A chain that fills every slot offsets allows, from both ends.
const chain = Array.from({length: SLOTS - 1}, (_, v) => v + 2 < SLOTS ? [v + 1] : []);
check(chain, 0, chain.map((_, v) => v));
check(chain, SLOTS - 2, chain.map((_, v) => v === SLOTS - 2 ? 0 : null));
`

func TestWasmGraphSpread(t *testing.T) {
	testWasmStdLibrary(t, wasmGraphSpreadLibrary, wasmGraphSpreadHost)
}
