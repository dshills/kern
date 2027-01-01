package tests

import "testing"

const wasmSortLibrary = `module lib
import "std/sort"

struct Item { tag: usize; state: RawPtr[usize] }

// State holds comparison count, next rank, pivot candidate, then ranks by tag.
// Zero ranks sort after assigned ones. When two unranked items meet, give
// the likely pivot a low rank. Each decision preserves all prior comparisons.
contract { requires "items share a live state with one rank per tag" }
func less(a: Item, b: Item) -> bool {
    unsafe {
        p := a.state
        ptr_store[usize](p, ptr_load[usize](p) + 1usize)
        next := ptr_offset[usize](p, 1isize)
        candidate := ptr_offset[usize](p, 2isize)
        x := ptr_offset[usize](p, isize(3usize + a.tag))
        y := ptr_offset[usize](p, isize(3usize + b.tag))
        if ptr_load[usize](x) == 0usize && ptr_load[usize](y) == 0usize {
            rank := ptr_load[usize](next)
            if a.tag == ptr_load[usize](candidate) {
                ptr_store[usize](x, rank)
            } else {
                ptr_store[usize](y, rank)
            }
            ptr_store[usize](next, rank + 1usize)
        }
        if ptr_load[usize](x) == 0usize {
            ptr_store[usize](candidate, a.tag)
            return false
        }
        if ptr_load[usize](y) == 0usize {
            ptr_store[usize](candidate, b.tag)
            return true
        }
        return ptr_load[usize](x) < ptr_load[usize](y)
    }
}

contract { requires "p addresses 3+n initialized state words followed by n aligned Item slots and n output words" }
func run(p: RawPtr[usize], n: usize) -> usize {
    unsafe {
        data := ptr_offset[usize](p, isize(3usize + n))
        with xs := ptr_edit_seq(ptr_cast[Item, usize](data), n) {
            for i in 0usize..n { xs[i] = Item { tag: i, state: p } }
            sort.by[Item](xs, less)
            with tags := ptr_edit_seq(ptr_offset[usize](data, isize(2usize * n)), n) {
                for i in 0usize..n { tags[i] = xs[i].tag }
            }
        }
        return ptr_load[usize](p)
    }
}

extern "C" func order(p: RawPtr[usize], n: usize) -> usize { return run(p, n) }
`

const wasmSortHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";
const [path, arch] = process.argv.slice(1);
const wide = arch === "wasm64", word = wide ? BigInt : Number;
const Words = wide ? BigUint64Array : Uint32Array;
const lib = openLibrary(new WebAssembly.Module(readFileSync(path)),
  {order: ["usize", "usize"]}, arch, {order: "usize"});
const size = (3 + 4 * 4096) * Words.BYTES_PER_ELEMENT;
const base = lib.reserve(size), view = lib.view(base, size);
const mem = new Words(view.buffer, view.byteOffset, size / Words.BYTES_PER_ELEMENT);

for (const n of [0, 1, 24, 25, 128, 129, 4096]) {
  // Fixed duplicate keys, then an adaptive ordering that induces bad partitions.
  for (const adaptive of [false, true]) {
    mem.fill(word(0));
    mem[1] = word(1);
    const ranks = mem.subarray(3, 3 + n);
    if (!adaptive) for (let i = 0; i < n; ++i) ranks[i] = word(1 + (i * 37) % 17);
    const count = Number(lib.call("order", base, word(n)));
    const tags = Array.from(mem.subarray(3 + 3*n, 3 + 4*n), Number);
    assert.deepEqual(tags.slice().sort((a,b) => a-b), Array.from({length:n}, (_,i) => i));
    const keys = tags.map(i => Number(ranks[i]) || n + 1);
    assert.deepEqual(keys, keys.slice().sort((a,b) => a-b));
    // Allow ample headroom for pivot changes while catching a disabled fallback.
    assert.ok(count <= 6 * n * (32 - Math.clz32(n)), n + " items took " + count + " comparisons");
  }
}
`

func TestWasmSort(t *testing.T) {
	testWasmStdLibrary(t, wasmSortLibrary, wasmSortHost)
}
