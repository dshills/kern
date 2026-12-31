package tests

import (
	"strings"
	"testing"
)

// Sorter owns its workspace in Vecs and Wasm libraries have no heap, so
// Sorter.closure cannot be built for them (TestWasmGraphSorterUnavailable).
// This runs what closure is made of, graph.check and graph.walk, over a
// workspace the host owns. order_roots stands in for closure's own loop but
// leaves out its root validation: BadRoot is not covered here, only the
// bounds trap of a walk from a root that is not a node.
const wasmGraphLibrary = `module lib
import "std/graph"

// Returns 0 with the count in info[0], 1 with the cycle path[info[0]:info[1]],
// or 2 or 3 with the index of a bad offset or prerequisite in info[0].
func order_roots(offsets: view[]usize, prereqs: view[]usize, roots: view[]usize, state: edit[]u8, next: edit[]usize, path: edit[]usize, sorted: edit[]usize, info: edit[]usize) -> u32 {
    match graph.check(offsets, prereqs) {
        Ok(n) => {
            for v in 0usize..n {
                state[v] = 0u8
                next[v] = offsets[v]
            }
        }
        Err(e) => {
            match e {
                BadOffset(at) => { info[0usize] = at; return 2u32 }
                BadPrereq(at) => { info[0usize] = at; return 3u32 }
                BadRoot(at) => return 4u32
                Cycle => return 5u32
                NoMemory => return 6u32
            }
        }
    }
    var count: usize = 0usize
    for i in 0usize..len(roots) {
        match graph.walk(offsets, prereqs, roots[i], count, state, next, path, sorted) {
            Ok(done) => { count = done }
            Err(found) => {
                info[0usize] = found.from
                info[1usize] = found.to
                return 1u32
            }
        }
    }
    info[0usize] = count
    return 0u32
}

contract { requires "offsets, prereqs and roots address entries, edges and count usizes; state addresses nodes bytes; next, path and sorted address nodes usizes each; info addresses 2 usizes; all are aligned and disjoint" }
func order_raw(offsets: RawPtr[usize], entries: usize, prereqs: RawPtr[usize], edges: usize, roots: RawPtr[usize], count: usize, nodes: usize, state: RawPtr[u8], next: RawPtr[usize], path: RawPtr[usize], sorted: RawPtr[usize], info: RawPtr[usize]) -> u32 {
    unsafe {
        with o := ptr_view_seq(offsets, entries) {
        with p := ptr_view_seq(prereqs, edges) {
        with r := ptr_view_seq(roots, count) {
        with st := ptr_edit_seq(state, nodes) {
        with nx := ptr_edit_seq(next, nodes) {
        with pa := ptr_edit_seq(path, nodes) {
        with so := ptr_edit_seq(sorted, nodes) {
        with ou := ptr_edit_seq(info, 2usize) {
            return order_roots(o, p, r, st, nx, pa, so, ou)
        } } } } } } } }
    }
}

extern "C" func graph_order(offsets: RawPtr[usize], entries: usize, prereqs: RawPtr[usize], edges: usize, roots: RawPtr[usize], count: usize, nodes: usize, state: RawPtr[u8], next: RawPtr[usize], path: RawPtr[usize], sorted: RawPtr[usize], info: RawPtr[usize]) -> u32 {
    return order_raw(offsets, entries, prereqs, edges, roots, count, nodes, state, next, path, sorted, info)
}
`

const wasmGraphHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";

const [path, arch] = process.argv.slice(1);
const wide = arch === "wasm64", word = wide ? BigInt : Number, size = wide ? 8 : 4;
const Words = wide ? BigUint64Array : Uint32Array;
const SLOTS = 512, REGION = SLOTS * 8, STALE = 0xa5;
const names = ["offsets", "prereqs", "roots", "state", "next", "path", "sorted", "info"];

function open() {
  const lib = openLibrary(readFileSync(path), {
    graph_order: ["usize", "usize", "usize", "usize", "usize", "usize", "usize", "usize", "usize", "usize", "usize", "usize"],
  }, arch, {graph_order: "u32"});
  const base = lib.reserve(names.length * REGION);
  const at = Object.fromEntries(names.map((name, i) => [name, base + word(i * REGION)]));
  const bytes = name => lib.view(at[name], REGION, 8);
  const words = name => { const b = bytes(name); return new Words(b.buffer, b.byteOffset, SLOTS); };
  // The workspace is not cleared between calls: every call reuses it.
  for (const name of names) bytes(name).fill(STALE);

  return (offsets, prereqs, roots) => {
    Object.entries({offsets, prereqs, roots}).forEach(([name, list]) => words(name).set(list.map(word)));
    const nodes = Math.max(offsets.length - 1, 0);
    const spare = () => [["state", nodes], ["next", nodes * size], ["path", nodes * size], ["sorted", nodes * size], ["info", 2 * size]]
      .map(([name, used]) => bytes(name).slice(used));
    const before = spare();
    const status = lib.call("graph_order", at.offsets, word(offsets.length), at.prereqs, word(prereqs.length),
      at.roots, word(roots.length), word(nodes), at.state, at.next, at.path, at.sorted, at.info);
    assert.deepEqual(spare(), before, "written past the workspace");
    const [a, b] = Array.from(words("info").subarray(0, 2), Number);
    const list = (name, from, to) => Array.from(words(name).subarray(from, to), Number);
    if (status === 0) return {order: list("sorted", 0, a)};
    if (status === 1) return {cycle: list("path", a, b)};
    return {status, at: a};
  };
}

const csr = needs => {
  const offsets = [0];
  for (const list of needs) offsets.push(offsets.at(-1) + list.length);
  return [offsets, needs.flat()];
};

// The documented order, written recursively from the adjacency lists.
function reference(needs, roots) {
  const order = [], trail = [];
  function visit(v) {
    if (order.includes(v)) return null;
    if (trail.includes(v)) return trail.slice(trail.indexOf(v));
    trail.push(v);
    for (const w of needs[v]) {
      const cycle = visit(w);
      if (cycle) return cycle;
    }
    trail.pop();
    order.push(v);
    return null;
  }
  for (const root of roots) {
    const cycle = visit(root);
    if (cycle) return {cycle};
  }
  return {order};
}

const run = open();
const check = (needs, roots, want = reference(needs, roots)) =>
  assert.deepEqual(run(...csr(needs), roots), want, JSON.stringify({needs, roots}));

// Known answers: dependency order, repeated roots and edges, unneeded nodes.
const plain = [[3, 1], [3, 3, 2], [], [], [], [0]];
check(plain, [1], {order: [3, 2, 1]});
check(plain, [4, 1, 4], {order: [4, 3, 2, 1]});
check(plain, [5], {order: [3, 2, 1, 0, 5]});
check(plain, [], {order: []});
check([], [], {order: []});

// Only a cycle that the roots reach is an error; the workspace then recovers.
const looped = [[1], [2], [3], [1], [4], []];
check(looped, [5], {order: [5]});
check(looped, [], {order: []});
check(looped, [0], {cycle: [1, 2, 3]});
check(looped, [5, 3], {cycle: [3, 1, 2]});
check(looped, [4], {cycle: [4]});
check(looped, [5], {order: [5]});
check(plain, [1], {order: [3, 2, 1]});

// Malformed graphs are refused at the first bad index, whatever the roots.
for (const [offsets, prereqs, want] of [
  [[], [], {status: 2, at: 0}],
  [[1, 2], [0, 0], {status: 2, at: 0}],
  [[0, 2, 1, 2], [0, 1], {status: 2, at: 2}],
  [[0, 3, 2], [0, 1], {status: 2, at: 1}],
  [[0, 1, 1], [0, 1], {status: 2, at: 2}],
  [[0, 1, 2], [1, 2], {status: 3, at: 1}],
]) assert.deepEqual(run(offsets, prereqs, []), want, JSON.stringify([offsets, prereqs]));

let seed = 7n;
const below = n => {
  seed = BigInt.asUintN(64, seed * 6364136223846793005n + 1442695040888963407n);
  return Number((seed >> 33n) % BigInt(n));
};
const seen = {order: 0, cycle: 0};
for (let round = 0; round < 400; ++round) {
  const n = 1 + below(12);
  const needs = Array.from({length: n}, () => Array.from({length: below(3)}, () => below(n)));
  const roots = Array.from({length: below(4)}, () => below(n));
  const want = reference(needs, roots);
  ++seen[want.order ? "order" : "cycle"];
  check(needs, roots, want);
}
assert.ok(seen.order > 50 && seen.cycle > 50, JSON.stringify(seen));

// A chain as deep as the workspace, then closed into one cycle.
const chain = Array.from({length: SLOTS - 1}, (_, v) => v + 1 < SLOTS - 1 ? [v + 1] : []);
const ids = chain.map((_, v) => v);
check(chain, [0], {order: ids.toReversed()});
chain[SLOTS - 2] = [0];
check(chain, [0], {cycle: ids});

// walk leaves roots to its caller: one that is not a node traps. A trap
// retires the instance, so each case opens its own.
for (const root of [6, wide ? 2n ** 64n - 1n : 2 ** 32 - 1])
  assert.throws(() => open()(...csr(plain), [1, root]), {kind: "bounds"});
`

func TestWasmGraph(t *testing.T) {
	testWasmStdLibrary(t, wasmGraphLibrary, wasmGraphHost)
}

// Pins Rule 6.11 for Sorter. If Wasm libraries gain a heap this fails, and
// closure itself, BadRoot included, should then be run above.
func TestWasmGraphSorterUnavailable(t *testing.T) {
	const call = "s.closure(offsets, offsets[0usize:0usize], offsets[0usize:1usize])"
	const src = `module lib
import "std/graph"

extern "C" func closure() -> usize {
    s := graph.Sorter.new()
    offsets := [0usize, 0usize]
    match ` + call + ` {
        Ok(u) => return len(s.order())
        Err(e) => return len(s.cycle())
    }
}
`
	for _, arch := range []string{"wasm32", "wasm64"} {
		t.Run(arch, func(t *testing.T) {
			t.Parallel()
			_, write, run := selfhostJSONProject(t)
			write("lib.kern", src)
			write("kern.mod", `{"entry":"lib.kern","target":"`+arch+`"}`)
			for _, opt := range []string{"debug", "release"} {
				found := false
				for _, d := range run(2, new(any), "check", "--opt="+opt) {
					if d.Code != "WASM_UNAVAILABLE" || d.File != "lib.kern" || !strings.HasPrefix(d.Message, "operation requires kern_sysalloc") {
						t.Fatalf("%s: expected only kern_sysalloc unavailability, got %+v", opt, d)
					}
					found = found || src[d.Span.Start:d.Span.End] == call
				}
				if !found {
					t.Fatalf("%s: closure call was not reported", opt)
				}
			}
		})
	}
}
