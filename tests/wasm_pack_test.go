package tests

import "testing"

// Focused Wasm regression for std/pack: unaligned signed extremes in both
// endians against a Node DataView oracle, plus Short cursor and buffer
// preservation at partial-fit and usize::MAX boundaries on wasm32 and wasm64.
const wasmPackLibrary = `module lib
import "std/pack"

func write_one(kind: u32, w: edit[pack.Writer], buf: edit[]u8, v: i64) -> Result[(), pack.Short] {
    if kind == 0u32 { return w.i8(buf, truncate[i8](v)) }
    if kind == 1u32 { return w.i16_be(buf, truncate[i16](v)) }
    if kind == 2u32 { return w.i16_le(buf, truncate[i16](v)) }
    if kind == 3u32 { return w.i32_be(buf, truncate[i32](v)) }
    if kind == 4u32 { return w.i32_le(buf, truncate[i32](v)) }
    if kind == 5u32 { return w.i64_be(buf, v) }
    return w.i64_le(buf, v)
}

func read_one(kind: u32, r: edit[pack.Reader], buf: view[]u8) -> Result[i64, pack.Short] {
    if kind == 0u32 { return Ok(i64(r.i8(buf)?)) }
    if kind == 1u32 { return Ok(i64(r.i16_be(buf)?)) }
    if kind == 2u32 { return Ok(i64(r.i16_le(buf)?)) }
    if kind == 3u32 { return Ok(i64(r.i32_be(buf)?)) }
    if kind == 4u32 { return Ok(i64(r.i32_le(buf)?)) }
    if kind == 5u32 { return Ok(r.i64_be(buf)?) }
    return Ok(r.i64_le(buf)?)
}

contract { requires "buf addresses n writable bytes and meta addresses 3 disjoint aligned usize slots" }
func do_write(kind: u32, buf: RawPtr[u8], n: usize, at: usize, v: i64, meta: RawPtr[usize]) -> u32 {
    w := pack.Writer.new(); w.at = at
    status := 0u32; need := 0usize; have := 0usize
    unsafe {
        with b := ptr_edit_seq(buf, n) {
            match write_one(kind, w, b, v) {
                Ok(done) => {}
                Err(e) => { status = 1u32; need = e.need; have = e.have }
            }
        }
        with m := ptr_edit_seq(meta, 3usize) { m[0usize] = w.at; m[1usize] = need; m[2usize] = have }
    }
    return status
}

contract { requires "buf addresses n readable bytes, meta addresses 3 aligned usize slots, val addresses an aligned i64, all disjoint" }
func do_read(kind: u32, buf: RawPtr[u8], n: usize, at: usize, meta: RawPtr[usize], val: RawPtr[i64]) -> u32 {
    r := pack.Reader.new(); r.at = at
    status := 0u32; need := 0usize; have := 0usize; got := 0i64
    unsafe {
        with b := ptr_view_seq(buf, n) {
            match read_one(kind, r, b) {
                Ok(x) => { got = x }
                Err(e) => { status = 1u32; need = e.need; have = e.have }
            }
        }
        with m := ptr_edit_seq(meta, 3usize) { m[0usize] = r.at; m[1usize] = need; m[2usize] = have }
        ptr_store(val, got)
    }
    return status
}

extern "C" func pack_write(kind: u32, buf: RawPtr[u8], n: usize, at: usize, v: i64, meta: RawPtr[usize]) -> u32 { return do_write(kind, buf, n, at, v, meta) }
extern "C" func pack_read(kind: u32, buf: RawPtr[u8], n: usize, at: usize, meta: RawPtr[usize], val: RawPtr[i64]) -> u32 { return do_read(kind, buf, n, at, meta, val) }
`

const wasmPackHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";

const [path, arch] = process.argv.slice(1);
const wide = arch === "wasm64";
const word = wide ? BigInt : Number;
const lib = openLibrary(
  new WebAssembly.Module(readFileSync(path)),
  {pack_write: ["u32", "usize", "usize", "usize", "i64", "usize"], pack_read: ["u32", "usize", "usize", "usize", "usize", "usize"]},
  arch,
  {pack_write: "u32", pack_read: "u32"},
);

const base = lib.reserve(256);
const metaPtr = base, valPtr = base + word(32), bufPtr = base + word(64);
const CAP = 32, SENTINEL = 0xa5;
const viewOf = (ptr, n, align = 1) => { const b = lib.view(ptr, n, align); return new DataView(b.buffer, b.byteOffset, n); };
const readMeta = () => { const dv = viewOf(metaPtr, wide ? 24 : 12, wide ? 8 : 4); return [0, 1, 2].map(i => wide ? dv.getBigUint64(i * 8, true) : dv.getUint32(i * 4, true)); };
const readVal = () => viewOf(valPtr, 8, 8).getBigInt64(0, true);

// Kinds 0..6: i8, i16_be, i16_le, i32_be, i32_le, i64_be, i64_le.
// Writing i8 at 0 puts every multi-byte access at an odd offset (1,3,5,9,13,21).
const fields = [
  [0, 1, (dv, o, v) => dv.setInt8(o, Number(v))],
  [1, 2, (dv, o, v) => dv.setInt16(o, Number(v), false)],
  [2, 2, (dv, o, v) => dv.setInt16(o, Number(v), true)],
  [3, 4, (dv, o, v) => dv.setInt32(o, Number(v), false)],
  [4, 4, (dv, o, v) => dv.setInt32(o, Number(v), true)],
  [5, 8, (dv, o, v) => dv.setBigInt64(o, v, false)],
  [6, 8, (dv, o, v) => dv.setBigInt64(o, v, true)],
];
const vectors = [
  [-128n, -32768n, -32768n, -2147483648n, -2147483648n, -9223372036854775808n, -9223372036854775808n],
  [127n, 32767n, 32767n, 2147483647n, 2147483647n, 9223372036854775807n, 9223372036854775807n],
  [-2n, -0x0103n, -0x0103n, -0x01020305n, -0x01020305n, -0x0102030405060709n, -0x0102030405060709n],
];

for (const vals of vectors) {
  const oracle = new Uint8Array(CAP).fill(SENTINEL);
  const dv = new DataView(oracle.buffer);
  lib.view(bufPtr, CAP).fill(SENTINEL);
  let at = 0;
  for (const [i, [kind, size, put]] of fields.entries()) {
    put(dv, at, vals[i]);
    assert.equal(lib.call("pack_write", kind, bufPtr, word(CAP), word(at), vals[i], metaPtr), 0);
    assert.equal(readMeta()[0], word(at += size));
  }
  assert.deepEqual([...lib.view(bufPtr, CAP)], [...oracle], "writer vs DataView");

  lib.view(bufPtr, CAP).set(oracle);
  at = 0;
  for (const [i, [kind, size]] of fields.entries()) {
    assert.equal(lib.call("pack_read", kind, bufPtr, word(CAP), word(at), metaPtr, valPtr), 0);
    assert.equal(readVal(), vals[i], "reader kind=" + kind);
    assert.equal(readMeta()[0], word(at += size));
  }
}

// Short preserves exact cursor position and buffer at partial-fit and usize::MAX boundaries.
const umax = wide ? 0xffffffffffffffffn : 0xffffffffn;
const bufLen = 10n;
for (const [kind, size] of fields) {
  const need = BigInt(size);
  const positions = [bufLen - need + 1n, bufLen, umax - need + 1n, umax, ...(wide ? [0xffffffffn] : [])];
  for (const at of new Set(positions)) {
    const have = at < bufLen ? bufLen - at : 0n;
    lib.view(bufPtr, CAP).fill(SENTINEL);
    assert.equal(lib.call("pack_write", kind, bufPtr, word(bufLen), word(at), -1n, metaPtr), 1);
    assert.deepEqual(readMeta(), [word(at), word(need), word(have)], "write short kind=" + kind + " at=" + at);
    assert.deepEqual([...lib.view(bufPtr, CAP)], Array(CAP).fill(SENTINEL), "write short untouched");

    assert.equal(lib.call("pack_read", kind, bufPtr, word(bufLen), word(at), metaPtr, valPtr), 1);
    assert.deepEqual(readMeta(), [word(at), word(need), word(have)], "read short kind=" + kind + " at=" + at);
  }
}
`

func TestWasmPack(t *testing.T) {
	testWasmStdLibrary(t, wasmPackLibrary, wasmPackHost)
}
