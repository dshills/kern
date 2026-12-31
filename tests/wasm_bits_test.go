package tests

import "testing"

// Dynamic Wasm qualification for std/bits: unaligned 64-bit spans across nine
// bytes, adjacent bit preservation, short buffers and invalid widths, and
// usize boundary arithmetic checked against an independent BigInt oracle.
const wasmBitsLibrary = `module lib
import "std/bits"

func err_code(e: bits.Error) -> u32 { match e { InvalidWidth => return 1u32; ShortBuffer => return 2u32 } }
func unit_code(r: Result[(), bits.Error]) -> u32 { match r { Ok(done) => return 0u32; Err(e) => return err_code(e) } }
func flag(b: bool) -> usize { if b { return 1usize }; return 0usize }

func write_op(op: u32, w: edit[bits.Writer], b: edit[]u8, at: usize, arg: usize, val: u64) -> Result[(), bits.Error] {
    if op == 0u32 { return w.write(b, truncate[u32](arg), val) }
    if op == 1u32 { return w.write_bit(b, val != 0u64) }
    if op == 2u32 { return w.skip(b, arg) }
    if op == 3u32 { return w.align_zero(b) }
    return bits.write_at(b, at, truncate[u32](arg), val)
}

func read_op(op: u32, r: edit[bits.Reader], b: view[]u8, at: usize, arg: usize) -> Result[u64, bits.Error] {
    if op == 0u32 { return r.read(b, truncate[u32](arg)) }
    if op == 1u32 { return r.peek(b, truncate[u32](arg)) }
    if op == 2u32 { if r.read_bit(b)? { return Ok(1u64) }; return Ok(0u64) }
    if op == 3u32 { r.skip(b, arg)?; return Ok(0u64) }
    if op == 4u32 { r.align_byte(b)?; return Ok(0u64) }
    return bits.read_at(b, at, truncate[u32](arg))
}

contract { requires "buf addresses n writable bytes and meta addresses 6 disjoint aligned usize slots" }
func do_write(op: u32, buf: RawPtr[u8], n: usize, at: usize, arg: usize, val: u64, meta: RawPtr[usize]) -> u32 {
    w := bits.Writer.new(); if at != 0usize { w.set_offset(at) }
    status := 0u32; rem := 0usize
    unsafe {
        with b := ptr_edit_seq(buf, n) { status = unit_code(write_op(op, w, b, at, arg, val)); rem = w.remaining(b) }
        with m := ptr_edit_seq(meta, 6usize) {
            m[0usize] = w.offset(); m[1usize] = rem; m[2usize] = w.byte_len()
            m[3usize] = w.byte_offset(); m[4usize] = usize(w.bit_in_byte()); m[5usize] = flag(w.is_aligned())
        }
    }
    return status
}

contract { requires "buf addresses n readable bytes, meta addresses 5 aligned usize slots, val addresses an aligned u64, all disjoint" }
func do_read(op: u32, buf: RawPtr[u8], n: usize, at: usize, arg: usize, meta: RawPtr[usize], val: RawPtr[u64]) -> u32 {
    r := bits.Reader.at(at); if at == 0usize { r.set_offset(0usize) }
    status := 0u32; got := 0u64; rem := 0usize
    unsafe {
        with b := ptr_view_seq(buf, n) {
            match read_op(op, r, b, at, arg) { Ok(v) => { got = v }; Err(e) => { status = err_code(e) } }
            rem = r.remaining(b)
        }
        with m := ptr_edit_seq(meta, 5usize) {
            m[0usize] = r.offset(); m[1usize] = rem; m[2usize] = r.byte_offset()
            m[3usize] = usize(r.bit_in_byte()); m[4usize] = flag(r.is_aligned())
        }
        ptr_store(val, got)
    }
    return status
}

contract { requires "dst addresses an aligned usize slot" }
func do_end_bit(buf_len: usize, bit_offset: usize, count: usize, dst: RawPtr[usize]) -> u32 {
    match bits.checked_end_bit(buf_len, bit_offset, count) {
        Some(end_bit) => { unsafe { ptr_store(dst, end_bit) }; return 1u32 }
        None => return 0u32
    }
}

extern "C" func bits_write(op: u32, buf: RawPtr[u8], n: usize, at: usize, arg: usize, val: u64, meta: RawPtr[usize]) -> u32 { return do_write(op, buf, n, at, arg, val, meta) }
extern "C" func bits_read(op: u32, buf: RawPtr[u8], n: usize, at: usize, arg: usize, meta: RawPtr[usize], val: RawPtr[u64]) -> u32 { return do_read(op, buf, n, at, arg, meta, val) }
extern "C" func bits_byte_len(bit_count: usize) -> usize { return bits.byte_len(bit_count) }
extern "C" func bits_remaining(buf_len: usize, bit_pos: usize) -> usize { return bits.remaining_bits(buf_len, bit_pos) }
extern "C" func bits_end_bit(buf_len: usize, bit_offset: usize, count: usize, dst: RawPtr[usize]) -> u32 { return do_end_bit(buf_len, bit_offset, count, dst) }
`

const wasmBitsHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";

const [path, arch] = process.argv.slice(1);
const wide = arch === "wasm64", word = wide ? BigInt : Number, stride = wide ? 8 : 4;
const umax = wide ? 0xffffffffffffffffn : 0xffffffffn;
const lib = openLibrary(new WebAssembly.Module(readFileSync(path)), {
  bits_write: ["u32", "usize", "usize", "usize", "usize", "u64", "usize"],
  bits_read: ["u32", "usize", "usize", "usize", "usize", "usize", "usize"],
  bits_byte_len: ["usize"], bits_remaining: ["usize", "usize"], bits_end_bit: ["usize", "usize", "usize", "usize"],
}, arch, {
  bits_write: "u32", bits_read: "u32", bits_byte_len: "usize", bits_remaining: "usize", bits_end_bit: "u32",
});

const base = lib.reserve(256);
const metaPtr = base, valPtr = base + word(64), endPtr = base + word(80), rawBuf = base + word(96), slicePtr = rawBuf + word(1);
const GUARD = 0xc3, OK = 0, INVALID = 1, SHORT = 2;
const W_WRITE = 0, W_BIT = 1, W_SKIP = 2, W_ALIGN = 3, W_AT = 4;
const R_READ = 0, R_PEEK = 1, R_BIT = 2, R_SKIP = 3, R_ALIGN = 4, R_AT = 5;

const viewOf = (ptr, n, align = 1) => { const b = lib.view(ptr, n, align); return new DataView(b.buffer, b.byteOffset, n); };
const readWords = (ptr, k) => {
  const dv = viewOf(ptr, k * stride, stride);
  return Array.from({length: k}, (_, i) => wide ? dv.getBigUint64(i * 8, true) : dv.getUint32(i * 4, true));
};
const readVal = () => viewOf(valPtr, 8, 8).getBigUint64(0, true);

// Independent whole-buffer BigInt oracles (no byte-chunking arithmetic).
const toBig = b => b.reduce((a, x) => (a << 8n) | BigInt(x), 0n);
const fromBig = (v, n) => Uint8Array.from({length: n}, (_, i) => Number((v >> BigInt(8 * (n - 1 - i))) & 0xffn));
const maskOf = w => (1n << BigInt(w)) - 1n;
const refRead = (b, off, w) => w === 0 ? 0n : (toBig(b) >> BigInt(b.length * 8 - off - w)) & maskOf(w);
const refWrite = (b, off, w, v) => {
  if (w === 0) return Uint8Array.from(b);
  const sh = BigInt(b.length * 8 - off - w), m = maskOf(w);
  return fromBig((toBig(b) & ~(m << sh)) | ((v & m) << sh), b.length);
};
const refByteLen = bits => bits === 0n ? 0n : (bits + 7n) / 8n;
const refRem = (n, off) => { const d = n * 8n - off; return d <= 0n ? 0n : (d > umax ? umax : d); };
const wMeta = (n, off) => [off, refRem(n, off), refByteLen(off), off >> 3n, off & 7n, (off & 7n) === 0n ? 1n : 0n].map(word);
const rMeta = (n, off) => [off, refRem(n, off), off >> 3n, off & 7n, (off & 7n) === 0n ? 1n : 0n].map(word);

const loadBuf = bytes => { const full = lib.view(rawBuf, bytes.length + 2); full.fill(GUARD); full.set(bytes, 1); };
const checkBuf = (want, label) => {
  const full = lib.view(rawBuf, want.length + 2);
  assert.equal(full[0], GUARD, label + " lead guard");
  assert.equal(full[want.length + 1], GUARD, label + " tail guard");
  assert.deepEqual([...full.subarray(1, want.length + 1)], [...want], label);
};

const vals64 = [
  0n, 0xffffffffffffffffn, 0x0123456789abcdefn, 0xfedcba9876543210n,
  0x8000000000000001n, 0xaaaaaaaaaaaaaaaan, 0x5555555555555555n,
];

// 1. Unaligned 64-bit spans across nine bytes (plus aligned 8-byte exact fit).
for (const fill of [0x00, 0xff, 0xa5]) for (const val of vals64)
  for (const [n, off] of [[8, 0], [9, 0], [9, 1], [9, 2], [9, 3], [9, 4], [9, 5], [9, 6], [9, 7]]) {
    const init = new Uint8Array(n).fill(fill), want = refWrite(init, off, 64, val);
    for (const wop of [W_WRITE, W_AT]) {
      loadBuf(init);
      assert.equal(lib.call("bits_write", wop, slicePtr, word(n), word(off), word(64), val, metaPtr), OK);
      assert.deepEqual(readWords(metaPtr, 6), wMeta(BigInt(n), BigInt(wop === W_WRITE ? off + 64 : off)));
      checkBuf(want, "64b n=" + n + " off=" + off);
    }
    for (const [rop, next] of [[R_PEEK, off], [R_AT, off], [R_READ, off + 64]]) {
      assert.equal(lib.call("bits_read", rop, slicePtr, word(n), word(off), word(64), metaPtr, valPtr), OK);
      assert.equal(readVal(), val); assert.deepEqual(readWords(metaPtr, 5), rMeta(BigInt(n), BigInt(next)));
    }
  }

// 2. Adjacent bit preservation: exhaustive sweep over offsets 0..=15 and widths 0..=64.
const fills = [0x00, 0xff, 0xa5, 0x5a];
for (let off = 0; off <= 15; ++off) for (let w = 0; w <= 64; ++w) {
  const fill = fills[(off + w) & 3], val = vals64[(off * 3 + w) % vals64.length];
  const init = new Uint8Array(12).fill(fill), want = refWrite(init, off, w, val);
  const wop = ((off + w) & 1) ? W_AT : W_WRITE;
  loadBuf(init);
  assert.equal(lib.call("bits_write", wop, slicePtr, word(12), word(off), word(w), val, metaPtr), OK);
  assert.deepEqual(readWords(metaPtr, 6), wMeta(12n, BigInt(wop === W_WRITE ? off + w : off)));
  checkBuf(want, "sweep off=" + off + " w=" + w);
  const wantVal = refRead(want, off, w);
  for (const [rop, next] of [[R_PEEK, off], [R_AT, off], [R_READ, off + w]]) {
    assert.equal(lib.call("bits_read", rop, slicePtr, word(12), word(off), word(w), metaPtr, valPtr), OK);
    assert.equal(readVal(), wantVal); assert.deepEqual(readWords(metaPtr, 5), rMeta(12n, BigInt(next)));
  }
}

// 3. Mixed stream: unaligned back-to-back 64-bit values, bit ops, align_zero/byte, skip.
{
  const n = 28;
  let oracle = new Uint8Array(n).fill(0xff), at = 3, rat = 3;
  loadBuf(oracle);
  const steps = [
    [W_WRITE, 5, 0x155n], [W_WRITE, 64, vals64[2]], [W_WRITE, 64, vals64[3]],
    [W_BIT, 1, 0n], [W_BIT, 1, 1n], [W_BIT, 1, 0n], [W_WRITE, 0, vals64[1]],
    [W_ALIGN, 0, 0n], [W_ALIGN, 0, 0n], [W_SKIP, 12, 0n], [W_WRITE, 4, 0xf5n], [W_WRITE, 13, 0x1abcn],
  ];
  for (const [op, arg, val] of steps) {
    assert.equal(lib.call("bits_write", op, slicePtr, word(n), word(at), word(arg), val, metaPtr), OK);
    if (op === W_WRITE) { oracle = refWrite(oracle, at, arg, val); at += arg; }
    else if (op === W_BIT) { oracle = refWrite(oracle, at, 1, val); at += 1; }
    else if (op === W_ALIGN) { const pad = (8 - (at & 7)) & 7; oracle = refWrite(oracle, at, pad, 0n); at += pad; }
    else if (op === W_SKIP) { at += arg; }
    assert.deepEqual(readWords(metaPtr, 6), wMeta(BigInt(n), BigInt(at)));
  }
  checkBuf(oracle, "mixed stream");
  for (const [op, arg] of steps) {
    if (op === W_WRITE) {
      const want = refRead(oracle, rat, arg);
      assert.equal(lib.call("bits_read", R_PEEK, slicePtr, word(n), word(rat), word(arg), metaPtr, valPtr), OK);
      assert.equal(readVal(), want);
      assert.equal(lib.call("bits_read", R_READ, slicePtr, word(n), word(rat), word(arg), metaPtr, valPtr), OK);
      assert.equal(readVal(), want); rat += arg;
    } else if (op === W_BIT) {
      assert.equal(lib.call("bits_read", R_BIT, slicePtr, word(n), word(rat), word(0), metaPtr, valPtr), OK);
      assert.equal(readVal(), refRead(oracle, rat, 1)); rat += 1;
    } else if (op === W_ALIGN) {
      assert.equal(lib.call("bits_read", R_ALIGN, slicePtr, word(n), word(rat), word(0), metaPtr, valPtr), OK);
      rat += (8 - (rat & 7)) & 7;
    } else if (op === W_SKIP) {
      assert.equal(lib.call("bits_read", R_AT, slicePtr, word(n), word(rat), word(arg), metaPtr, valPtr), OK);
      assert.equal(readVal(), 0xfffn, "skipped bits preserved");
      assert.equal(lib.call("bits_read", R_SKIP, slicePtr, word(n), word(rat), word(arg), metaPtr, valPtr), OK);
      rat += arg;
    }
    assert.deepEqual(readWords(metaPtr, 5), rMeta(BigInt(n), BigInt(rat)));
  }
}

// 4. Short buffers and invalid widths preserve buffer and cursor.
const expectFail = (n, at, status, wop, rop, arg) => {
  const init = Uint8Array.from({length: n}, (_, i) => (42 + i * 37) & 0xff);
  loadBuf(init);
  if (wop !== null) {
    assert.equal(lib.call("bits_write", wop, slicePtr, word(n), word(at), word(arg), vals64[1], metaPtr), status);
    assert.deepEqual(readWords(metaPtr, 6), wMeta(BigInt(n), BigInt(at))); checkBuf(init, "write fail intact");
  }
  if (rop !== null) {
    assert.equal(lib.call("bits_read", rop, slicePtr, word(n), word(at), word(arg), metaPtr, valPtr), status);
    assert.deepEqual(readWords(metaPtr, 5), rMeta(BigInt(n), BigInt(at))); checkBuf(init, "read fail intact");
  }
};
for (const badW of [65n, 128n, 0xffffffffn]) for (const [n, at] of [[8, 0n], [0, 0n], [8, umax]]) {
  expectFail(n, at, INVALID, W_WRITE, R_READ, badW);
  expectFail(n, at, INVALID, W_AT, R_PEEK, badW);
  expectFail(n, at, INVALID, null, R_AT, badW);
}
for (const [n, at, w] of [[8, 1n, 64n], [5, 3n, 38n], [5, 3n, 64n], [1, 5n, 4n], [0, 0n, 1n], [0, 1n, 0n], [8, 64n, 1n], [8, 65n, 0n], [8, 72n, 0n]]) {
  expectFail(n, at, SHORT, W_WRITE, R_READ, w);
  expectFail(n, at, SHORT, W_AT, R_PEEK, w);
  expectFail(n, at, SHORT, W_SKIP, R_SKIP, w);
  expectFail(n, at, SHORT, null, R_AT, w);
}
for (const [n, at] of [[0, 0n], [8, 64n]]) {
  const init = new Uint8Array(n).fill(0x7e); loadBuf(init);
  for (const [wop, rop] of [[W_WRITE, R_READ], [W_AT, R_PEEK], [W_SKIP, R_SKIP], [W_ALIGN, R_ALIGN], [W_AT, R_AT]]) {
    assert.equal(lib.call("bits_write", wop, slicePtr, word(n), word(at), word(0), vals64[1], metaPtr), OK);
    assert.equal(lib.call("bits_read", rop, slicePtr, word(n), word(at), word(0), metaPtr, valPtr), OK);
    if (rop === R_READ || rop === R_PEEK || rop === R_AT) assert.equal(readVal(), 0n);
  }
  checkBuf(init, "empty/eof zero-width");
  expectFail(n, at, SHORT, W_BIT, R_BIT, 0n);
}
for (const [n, at] of [[0, 1n], [8, 65n], [8, 72n]]) expectFail(n, at, SHORT, W_ALIGN, R_ALIGN, 0n);

// 5. usize limits: byte_len, remaining_bits, checked_end_bit, and live near-MAX cursors.
const halfCap = (umax >> 3n) + 1n;
for (const c of [0n, 1n, 7n, 8n, 9n, 64n, 65n, umax - 8n, umax - 7n, umax - 6n, umax - 1n, umax,
  ...(wide ? [0xfffffff8n, 0xfffffff9n, 0xffffffffn, 0x100000000n, 0x100000001n] : [])])
  assert.equal(lib.call("bits_byte_len", word(c)), word(refByteLen(c)), "byte_len " + c);

for (const n of [0n, 8n, halfCap - 1n, halfCap, halfCap + 1n, umax])
  for (const off of [0n, 1n, 7n, umax - 8n, umax - 7n, umax - 1n, umax, ...(wide ? [0xffffffffn, 0x100000000n] : [])]) {
    assert.equal(lib.call("bits_remaining", word(n), word(off)), word(refRem(n, off)), "rem " + n + " " + off);
    for (const c of [0n, 1n, 7n, 8n, 64n, umax]) {
      const sum = off + c, ok = sum <= umax && sum <= n * 8n;
      const got = lib.call("bits_end_bit", word(n), word(off), word(c), endPtr);
      assert.equal(got, ok ? 1 : 0, "end_bit " + n + " " + off + " " + c);
      if (ok) assert.equal(readWords(endPtr, 1)[0], word(sum));
    }
  }
for (const at of [umax - 64n, umax - 63n, umax - 8n, umax - 7n, umax - 3n, umax - 1n, umax, ...(wide ? [0xffffffffn, 0x100000000n] : [])]) {
  for (const w of [0n, 1n, 4n, 64n]) {
    expectFail(8, at, SHORT, W_WRITE, R_READ, w);
    expectFail(8, at, SHORT, W_AT, R_PEEK, w);
    expectFail(8, at, SHORT, W_SKIP, R_SKIP, w);
    expectFail(8, at, SHORT, null, R_AT, w);
  }
  expectFail(8, at, SHORT, W_BIT, R_BIT, 0n);
  expectFail(8, at, SHORT, W_ALIGN, R_ALIGN, 0n);
  expectFail(8, at, SHORT, W_SKIP, R_SKIP, umax);
}
for (const [at, c] of [[0n, umax], [5n, umax], [5n, umax - 4n]]) expectFail(8, at, SHORT, W_SKIP, R_SKIP, c);
`

// std/bits is allocation-free and checks bit offsets against usize limits, so
// unaligned 64-bit spans, bit preservation and boundary errors must agree on
// wasm32 and wasm64 in debug and release builds.
func TestWasmBits(t *testing.T) {
	testWasmStdLibrary(t, wasmBitsLibrary, wasmBitsHost)
}
