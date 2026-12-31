package tests

import "testing"

// Thin extern "C" wrapper scans dynamic linear-memory views in place across
// wasm32/64 (mode: 0/1 step RunCursor/lines.Cursor, 2/3 loop-count each).
const wasmCursorsLibrary = `module lib
import "std/bytes"
import "std/lines"

func pack(at: usize, lo: usize, hi: usize, tag: u64) -> u64 { return (1u64 << 56u32) | (u64(at) << 40u32) | (u64(lo) << 24u32) | (u64(hi) << 8u32) | tag }

contract { requires "ptr addresses n readable bytes" }
func scan_buf(mode: u32, ptr: RawPtr[u8], n: usize, at: usize) -> u64 {
    unsafe {
        with s := ptr_view_seq(ptr, n) {
            if mode == 0u32 || mode == 2u32 {
                cur := bytes.RunCursor.new(); if at != 0usize { cur.at = at }
                if mode == 0u32 { match cur.next(s) { Some(r) => return pack(cur.at, r.lo, r.hi, u64(r.value)); None => return u64(cur.at) << 40u32 } }
                total := 0u64
                while true { match cur.next(s) { Some(r) => total = total + 1u64; None => break } }
                expect(cur.at == n); match cur.next(s) { Some(r) => expect(false); None => expect(cur.at == n) }
                return total
            }
            cur := lines.Cursor.new(); if at != 0usize { cur.at = at }
            if mode == 1u32 { match cur.next(s) { Some(l) => return pack(cur.at, l.lo, l.hi, u64(l.terminator)); None => return u64(cur.at) << 40u32 } }
            total := 0u64
            while true { match cur.next(s) { Some(l) => total = total + 1u64; None => break } }
            expect(cur.at == n); match cur.next(s) { Some(l) => expect(false); None => expect(cur.at == n) }
            return total
        }
    }
}

extern "C" func scan(mode: u32, ptr: RawPtr[u8], n: usize, at: usize) -> u64 { return scan_buf(mode, ptr, n, at) }
`

const wasmCursorsHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";

const [path, arch] = process.argv.slice(1), word = arch === "wasm64" ? BigInt : Number;
const mod = new WebAssembly.Module(readFileSync(path));
const open = () => openLibrary(mod, {scan: ["u32", "usize", "usize", "usize"]}, arch, {scan: "u64"});
const lib = open(), base = lib.reserve(1024), RUNS = 0, LINES = 1, utf8 = s => new TextEncoder().encode(s);

function walk(kind, data, align = 0, at = 0, guard = 0x0a) {
  const buf = lib.view(base, data.length + 16); buf.fill(guard); buf.set(data, 1 + align);
  const ptr = base + word(1 + align), res = [];
  for (let pos = at; ; ) {
    const v = lib.call("scan", kind, ptr, word(data.length), word(pos)), after = Number((v >> 40n) & 0xffffn);
    if ((v >> 56n) === 0n) {
      assert.equal(after, data.length);
      assert.equal(lib.call("scan", kind, ptr, word(data.length), word(after)), BigInt(data.length) << 40n);
      assert.equal(Number(lib.call("scan", kind + 2, ptr, word(data.length), word(at))), res.length);
      return res;
    }
    assert.ok(after > pos && after <= data.length, "cursor must advance within the input");
    res.push([after, Number((v >> 24n) & 0xffffn), Number((v >> 8n) & 0xffffn), Number(v & 0xffn)]);
    pos = after;
  }
}
function refRuns(b, at = 0) {
  const r = [];
  for (let i = at, j; i < b.length; i = j) { for (j = i + 1; j < b.length && b[j] === b[i]; ++j) {} r.push([j, i, j, b[i]]); }
  return r;
}
function refLines(b, at = 0) {
  const r = [];
  for (let i = at, j; i < b.length; i = j + 1) {
    for (j = i; j < b.length && b[j] !== 10; ++j) {}
    if (j === b.length) { r.push([j, i, j, 0]); break; }
    const cr = j > i && b[j - 1] === 13; r.push([j + 1, i, cr ? j - 1 : j, cr ? 2 : 1]);
  }
  return r;
}

// Zero-length inputs at unaligned pointers and beyond-end traps.
for (const align of [0, 1, 7]) {
  assert.deepEqual(walk(RUNS, new Uint8Array(0), align, 0, 0xff), []);
  assert.deepEqual(walk(LINES, new Uint8Array(0), align, 0, 0x0a), []);
}
for (const [kind, file] of [[RUNS, /std\/bytes\.kern$/], [LINES, /std\/lines\.kern$/]]) for (const n of [0, 5]) {
  const inst = open(), p = inst.reserve(64);
  assert.throws(() => inst.call("scan", kind, p + word(1), word(n), word(n + 1)),
    err => err.kind === "explicit" && file.test(err.file));
}

// Hand-checked anchors: unaligned high-byte word runs and mixed line endings.
const runAnchor = Uint8Array.of(...Array(11).fill(0x80), 0x7f, ...Array(19).fill(0xff), 0xfe, 0xfe, ...Array(10).fill(0), ...Array(9).fill(1), 0x80);
const wantRuns = [[11, 0, 11, 0x80], [12, 11, 12, 0x7f], [31, 12, 31, 0xff], [33, 31, 33, 0xfe], [43, 33, 43, 0], [52, 43, 52, 1], [53, 52, 53, 0x80]];
for (const align of [0, 1, 3, 7]) {
  assert.deepEqual(walk(RUNS, runAnchor, align, 0, 0x80), wantRuns);
  assert.deepEqual(walk(RUNS, runAnchor, align, 17, 0x80), [[31, 17, 31, 0xff], ...wantRuns.slice(3)]);
}
for (const [text, guard, want] of [
  ["\n", 0x0d, [[1, 0, 0, 1]]], ["\r\n", 0x0a, [[2, 0, 0, 2]]], ["\r", 0x0a, [[1, 0, 1, 0]]],
  ["a\r\n\nb\rc\r\r\n\r\n\r", 0x0a, [[3, 0, 1, 2], [4, 3, 3, 1], [10, 4, 8, 2], [12, 10, 10, 2], [13, 12, 13, 0]]],
]) for (const align of [0, 1, 5]) assert.deepEqual(walk(LINES, utf8(text), align, 0, guard), want);
assert.deepEqual(walk(LINES, utf8("a\r\nb"), 3, 2, 0x0a), [[3, 2, 2, 1], [4, 3, 4, 0]]);

// Dynamic unaligned high-byte word boundaries (runs) and near-LF spans (lines).
for (const v of [0x00, 0x7f, 0x80, 0xfe, 0xff]) for (const d of [v ^ 1, v ^ 0x80])
  for (let len = 1; len <= 19; ++len) for (const tail of [0, 1, 7, 8, 9]) {
    const b = new Uint8Array(len + tail); b.fill(v, 0, len);
    for (let i = 0; i < tail; ++i) b[len + i] = i % 3 === 0 ? d : v;
    assert.deepEqual(walk(RUNS, b, (v + len + tail) & 7, 0, v), refRuns(b));
  }
const near = [0x8a, 0x0b, 0x0d, 0x00, 0xff, 0x09, 0x8d, 0x7f], lineBuf = [];
for (let len = 0; len <= 25; ++len) {
  for (let i = 0; i < len; ++i) lineBuf.push(near[(i * 5 + len) & 7]);
  if (len % 3 === 0) lineBuf.push(13); if (len < 25) lineBuf.push(10);
}
const lineBytes = Uint8Array.from(lineBuf);
for (const align of [0, 1, 4, 7]) assert.deepEqual(walk(LINES, lineBytes, align, 0, 0x0a), refLines(lineBytes));
for (const at of [0, 1, 2, 7, 15, lineBytes.length - 3, lineBytes.length])
  assert.deepEqual(walk(LINES, lineBytes, at & 7, at, 0x0a), refLines(lineBytes, at));
`

// std/bytes RunCursor and std/lines Cursor must produce exact offsets on
// dynamic unaligned inputs across both Wasm widths in debug and release builds.
func TestWasmCursors(t *testing.T) {
	testWasmStdLibrary(t, wasmCursorsLibrary, wasmCursorsHost)
}
