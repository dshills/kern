package tests

import (
	"encoding/json"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"testing"
)

// Slices, keys and comparator modes cross linear memory dynamically so release
// builds cannot constant-fold std/search and Node checks both Wasm widths
// against a Go reference with no heap allocation.
const wasmSearchLibrary = `module lib
import "std/search"

func less_asc(a: i64, b: i64) -> bool { return a < b }
func less_desc(a: i64, b: i64) -> bool { return a > b }
func less_bucket(a: i64, b: i64) -> bool { return a / 16i64 < b / 16i64 }

contract { requires "ptr addresses n readable aligned i64s" }
func run_search(op: u32, ptr: RawPtr[i64], n: usize, key: i64, mode: u32) -> usize {
    var less: func(i64, i64) -> bool = less_asc
    if mode == 1u32 { less = less_desc }
    if mode == 2u32 { less = less_bucket }
    unsafe {
        with xs := ptr_view_seq(ptr, n) {
            if op == 0u32 { return search.lower_bound[i64](xs, key, less) }
            if op == 1u32 { return search.upper_bound[i64](xs, key, less) }
            if op >= 3u32 {
                r := search.equal_range[i64](xs, key, less)
                if op == 3u32 { return r.lo }
                return r.hi
            }
            match search.binary_search[i64](xs, key, less) { Some(i) => return i + 1usize; None => return 0usize }
        }
    }
}

extern "C" func query(op: u32, ptr: RawPtr[i64], n: usize, key: i64, mode: u32) -> usize { return run_search(op, ptr, n, key, mode) }
`

const wasmSearchHostBody = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";

const [path, arch] = process.argv.slice(1), word = arch === "wasm64" ? BigInt : Number;
const lib = openLibrary(new WebAssembly.Module(readFileSync(path)),
  {query: ["u32", "usize", "usize", "i64", "u32"]}, arch, {query: "usize"});
const MAX_LEN = 96, base = lib.reserve((MAX_LEN + 2) * 8), ptr = base + word(8);

for (const tc of CASES) {
  const xs = tc.xs.map(BigInt);
  assert.ok(xs.length <= MAX_LEN);
  const v = lib.view(base, (xs.length + 2) * 8, 8);
  const dv = new DataView(v.buffer, v.byteOffset, v.byteLength);
  xs.forEach((x, i) => dv.setBigInt64((i + 1) * 8, x, true));
  for (const q of tc.qs) {
    const key = BigInt(q.k), tag = tc.m + ":" + xs.length + ":" + q.k;
    // Guard slots hold key itself so an out-of-bounds read would see a match.
    dv.setBigInt64(0, key, true);
    dv.setBigInt64((xs.length + 1) * 8, key, true);
    assert.equal(lib.call("query", 0, ptr, word(xs.length), key, tc.m), word(q.L), "lb " + tag);
    assert.equal(lib.call("query", 1, ptr, word(xs.length), key, tc.m), word(q.U), "ub " + tag);
    assert.equal(lib.call("query", 3, ptr, word(xs.length), key, tc.m), word(q.L), "range.lo " + tag);
    assert.equal(lib.call("query", 4, ptr, word(xs.length), key, tc.m), word(q.U), "range.hi " + tag);
    assert.equal(lib.call("query", 2, ptr, word(xs.length), key, tc.m), word(q.B + 1), "bs " + tag);
  }
}
`

type searchProbe struct {
	K       string `json:"k"`
	L, U, B int
}
type searchCase struct {
	M  uint32        `json:"m"`
	XS []string      `json:"xs"`
	QS []searchProbe `json:"qs"`
}

func refSearch(xs []int64, key int64, mode uint32) (int, int, int) {
	less := [3]func(int64, int64) bool{
		func(a, b int64) bool { return a < b },
		func(a, b int64) bool { return a > b },
		func(a, b int64) bool { return a/16 < b/16 },
	}[mode]
	lb := sort.Search(len(xs), func(i int) bool { return !less(xs[i], key) })
	ub := sort.Search(len(xs), func(i int) bool { return less(key, xs[i]) })
	if lb < ub {
		return lb, ub, lb
	}
	return lb, ub, -1
}

func TestWasmSearch(t *testing.T) {
	var cases []searchCase
	add := func(mode uint32, xs, keys []int64) {
		c := searchCase{M: mode, XS: make([]string, len(xs)), QS: make([]searchProbe, len(keys))}
		for i, x := range xs {
			c.XS[i] = strconv.FormatInt(x, 10)
		}
		for i, k := range keys {
			lb, ub, bs := refSearch(xs, k, mode)
			c.QS[i] = searchProbe{strconv.FormatInt(k, 10), lb, ub, bs}
		}
		cases = append(cases, c)
	}
	addBoth := func(xs, keys []int64) {
		add(0, xs, keys)
		rev := slices.Clone(xs)
		slices.Reverse(rev)
		add(1, rev, keys)
	}

	minI, maxI := int64(math.MinInt64), int64(math.MaxInt64)
	addBoth(nil, []int64{minI, -1, 0, 1, maxI})
	addBoth([]int64{10}, []int64{5, 10, 15})
	addBoth([]int64{7, 7, 7, 7}, []int64{6, 7, 8})
	addBoth([]int64{7, 7, 7, 7, 7}, []int64{6, 7, 8})
	addBoth([]int64{10, 20, 20, 20, 30, 30, 40}, []int64{5, 10, 15, 20, 25, 30, 35, 40, 50})
	addBoth([]int64{minI, minI, -1, 0, 0, 1, maxI, maxI}, []int64{minI, minI + 1, -2, -1, 0, 1, 2, maxI - 1, maxI})
	add(2, []int64{-33, -32, -17, -16, -15, 0, 15, 16, 17, 31, 32}, []int64{-48, -32, -20, -1, 5, 16, 20, 48})

	rng := rand.New(rand.NewSource(42))
	sweepKeys := []int64{-9, -8, -7, -6, -5, -4, -3, -2, -1, 0, 1, 2, 3, 4, 5, 6, 7, 8, 9}
	for n := 0; n <= 64; n++ {
		xs := make([]int64, n)
		for i := range xs {
			xs[i] = int64(rng.Intn(17) - 8)
		}
		slices.Sort(xs)
		addBoth(xs, sweepKeys)
	}

	raw, err := json.Marshal(cases)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "cases.json")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	testWasmStdLibrary(t, wasmSearchLibrary, "const CASES = JSON.parse(readFileSync("+strconv.Quote(path)+", 'utf8'));\n"+wasmSearchHostBody)
}
