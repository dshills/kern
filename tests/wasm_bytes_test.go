package tests

import "testing"

// Both views arrive as pointers and lengths, so release builds cannot fold the
// scans and the host decides alignment, overlap and what lies outside a view.
const wasmBytesLibrary = `module lib
import "std/bytes"

func position(o: Option[usize]) -> usize {
    match o {
        Some(i) => return i + 1usize
        None => return 0usize
    }
}

contract { requires "a addresses an readable bytes and b addresses bn readable bytes" }
func scan(op: u32, a: RawPtr[u8], an: usize, b: RawPtr[u8], bn: usize) -> usize {
    unsafe {
        with x := ptr_view_seq(a, an) {
            with y := ptr_view_seq(b, bn) {
                if op == 0u32 { return bytes.common_prefix_len(x, y) }
                if op == 1u32 { return bytes.common_suffix_len(x, y) }
                if op == 2u32 { return position(bytes.reverse_find(x, y)) }
                if op == 3u32 { return bytes.count(x, y) }
                if op == 4u32 { return usize(bytes.compare(x, y) + 1i32) }
                if op == 5u32 {
                    if bytes.equal_fold_ascii(x, y) { return 1usize }
                    return 0usize
                }
                if len(y) == 0usize { return 0usize }
                return position(bytes.reverse_find_byte(x, y[0usize]))
            }
        }
    }
}

extern "C" func query(op: u32, a: RawPtr[u8], an: usize, b: RawPtr[u8], bn: usize) -> usize { return scan(op, a, an, b, bn) }
`

const wasmBytesHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";

const [path, arch] = process.argv.slice(1), word = arch === "wasm64" ? BigInt : Number;
const lib = openLibrary(new WebAssembly.Module(readFileSync(path)),
  {query: ["u32", "usize", "usize", "usize", "usize"]}, arch, {query: "usize"});
// SIZE is one whole page, so the buffer ends exactly where linear memory does.
const SIZE = 65536, base = lib.reserve(SIZE), mem = lib.view(base, SIZE);
const PREFIX = 0, SUFFIX = 1, LAST = 2, COUNT = 3, COMPARE = 4, FOLD = 5, LAST_BYTE = 6;

// The reference walks one byte at a time from either end.
function refPrefix(a, b) {
  let n = 0;
  while (n < a.length && n < b.length && a[n] === b[n]) ++n;
  return n;
}
function refSuffix(a, b) {
  let n = 0;
  while (n < a.length && n < b.length && a[a.length - 1 - n] === b[b.length - 1 - n]) ++n;
  return n;
}

const query = (op, a, an, b, bn) => Number(lib.call("query", op, base + word(a), word(an), base + word(b), word(bn)));

const fold = c => c >= 65 && c <= 90 ? c + 32 : c;
function search(a, an, b, bn) {
  const x = Buffer.from(mem.subarray(a, a + an)), y = Buffer.from(mem.subarray(b, b + bn));
  // Reverse search includes overlaps. Count consumes each match and skips empty needles.
  let count = 0;
  if (bn) for (let i = x.indexOf(y); i >= 0; i = x.indexOf(y, i + bn)) ++count;
  const equal = an === bn && x.every((c, i) => fold(c) === fold(y[i]));
  const want = [];
  want[LAST] = x.lastIndexOf(y) + 1;
  want[COUNT] = count;
  want[COMPARE] = x.compare(y) + 1;
  want[FOLD] = Number(equal);
  want[LAST_BYTE] = bn ? x.lastIndexOf(y[0]) + 1 : 0;
  for (let op = LAST; op <= LAST_BYTE; ++op) {
    const got = query(op, a, an, b, bn);
    if (got !== want[op]) assert.equal(got, want[op], "op " + op + " " + x.toString("hex") + "/" + y.toString("hex"));
  }
}

// check compares mem[a, a+an) with mem[b, b+bn) in both argument orders.
function check(a, an, b, bn, want) {
  const x = mem.subarray(a, a + an), y = mem.subarray(b, b + bn);
  search(a, an, b, bn);
  search(b, bn, a, an);
  const got = [query(PREFIX, a, an, b, bn), query(SUFFIX, a, an, b, bn), query(PREFIX, b, bn, a, an), query(SUFFIX, b, bn, a, an)];
  const p = refPrefix(x, y), s = refSuffix(x, y);
  const label = () => "a@" + a + " [" + x + "] b@" + b + " [" + y + "]";
  if (want) assert.deepEqual([p, s], want, "reference " + label());
  if (got[0] !== p || got[1] !== s || got[2] !== p || got[3] !== s) assert.deepEqual(got, [p, s, p, s], label());
}

// Exhaust all single-byte folds, including bytes outside ASCII.
for (let i = 0; i < 256; ++i) for (let j = 0; j < 256; ++j) {
  mem[0] = i;
  mem[1] = j;
  if (query(FOLD, 0, 1, 1, 1) !== Number(fold(i) === fold(j))) assert.fail("fold " + i + "/" + j);
}

// Enumerate short binary strings including all leading zeroes and empty views.
function binary(start, bits) {
  let n = 0;
  for (; bits > 1; bits >>= 1) mem[start + n++] = (bits & 1) * 128;
  return n;
}
for (let i = 1; i < 256; ++i) {
  const an = binary(0, i);
  for (let j = 1; j < 32; ++j) search(0, an, 16, binary(16, j));
}

// place writes a and b at separate starts amid equal guard bytes, so a read
// past either end of both views finds a match and lengthens the result.
const A = 64, B = 192;
function place(a, b, alignA, alignB, guard, want) {
  mem.fill(guard, 0, 320);
  mem.set(a, A + alignA);
  mem.set(b, B + alignB);
  check(A + alignA, a.length, B + alignB, b.length, want);
}

// Hand-checked anchors keep the reference honest.
const utf8 = s => new TextEncoder().encode(s);
for (const [a, b, want] of [
  [[], [], [0, 0]],
  [[], [0], [0, 0]],
  [utf8("aaa"), utf8("aa"), [2, 2]],
  [utf8("left-old-right"), utf8("left-newer-right"), [5, 6]],
  [utf8("0123456789abcdefXYZ"), utf8("0123456789abcdefXYZ"), [19, 19]],
  [utf8("Abc"), utf8("abC"), [0, 0]],
  [[97, 0, 98, 0, 99], [97, 0, 120, 0, 99], [2, 2]],
  [[0, 0], [0, 0, 0], [2, 2]],
  [utf8("é"), utf8("è"), [1, 0]],
  [[0xc3, 0xa9], [0xc4, 0xa9], [0, 1]],
  [[0xff, 0x80, 0x7f], [0xff, 0x00, 0x7f], [1, 1]],
]) for (const align of [0, 1, 7]) place(a, b, align, 7 - align, 0, want);

// Raw bytes with NUL, high-bit and invalid UTF-8 values.
const raw = n => Uint8Array.from({length: n}, (_, i) => i * 37 + 128);
const flips = [0x01, 0x80, 0xff];

// Every length through three words and every pair of first and last differing
// bytes. When both fall in one word the scans must pick opposite ends of it.
for (let n = 0; n <= 25; ++n) {
  const a = raw(n);
  place(a, a, n & 7, n * 3 + 1 & 7, 0xaa);
  for (let i = 0; i < n; ++i) for (let j = i; j < n; ++j) {
    const b = a.slice();
    b[i] ^= flips[(i + j) % 3];
    if (j !== i) b[j] ^= flips[(i + 2 * j) % 3];
    place(a, b, n + i & 7, j * 3 + 1 & 7, 0xaa, [i, n - 1 - j]);
  }
}

// Every pair of alignments, equal and differing on each side of a boundary.
for (let alignA = 0; alignA < 8; ++alignA) for (let alignB = 0; alignB < 8; ++alignB) {
  const a = raw(19);
  place(a, a, alignA, alignB, 0xff, [19, 19]);
  for (const at of [0, 2, 3, 7, 8, 10, 11, 15, 16, 18]) {
    const b = a.slice();
    b[at] ^= 0x80;
    place(a, b, alignA, alignB, 0xff, [at, 18 - at]);
  }
}

// Unequal lengths: b is the front of a, the back of a, or one repeated byte
// with a difference, where the prefix and the suffix cover the same bytes.
for (let an = 0; an <= 18; ++an) for (let bn = 0; bn <= an; ++bn) {
  const a = raw(an), same = new Uint8Array(an).fill(0xfe), odd = same.slice(0, bn);
  place(a, a.slice(0, bn), an & 7, bn + 3 & 7, 0x55);
  place(a, a.slice(an - bn), an & 7, bn + 3 & 7, 0x55);
  place(same, odd, bn & 7, an + 5 & 7, 0xfe, [bn, bn]);
  if (bn > 0) {
    const at = (an * 5 + bn * 3) % bn;
    odd[at] = 0x7e;
    place(same, odd, bn & 7, an + 5 & 7, 0xfe, [at, bn - 1 - at]);
  }
}

// Overlapping views of one buffer whose bytes repeat every shift bytes. They
// agree until one byte breaks the pattern, which both views may contain.
for (let shift = 0; shift <= 17; ++shift) for (const start of [64, 67, 71]) {
  for (const [an, bn] of [[24, 24], [17, 24], [24, 9], [8, 8]]) for (const at of [-1, 0, 7, 8, 15, 16, 23]) {
    for (let i = 0; i < 160; ++i) mem[i] = shift ? i % shift * 91 + 0x80 : i * 91;
    if (at >= 0) mem[start + at] ^= 0x80;
    check(start, an, start + shift, bn);
  }
}

// Views that end with linear memory: reading one byte past them traps.
for (let n = 0; n <= 17; ++n) for (let gap = 0; gap <= 17; ++gap) {
  mem.fill(0x80, SIZE - 64);
  check(SIZE - n, n, SIZE - 40, gap, [Math.min(n, gap), Math.min(n, gap)]);
  check(SIZE - n, n, SIZE - gap, gap, [Math.min(n, gap), Math.min(n, gap)]);
  if (n > 0) {
    mem[SIZE - 1] = 0;
    check(SIZE - n, n, SIZE - 40, n, [n - 1, 0]);
  }
}
`

// Check byte scans against host references on both Wasm widths in debug and release.
func TestWasmBytes(t *testing.T) {
	testWasmStdLibrary(t, wasmBytesLibrary, wasmBytesHost)
}
