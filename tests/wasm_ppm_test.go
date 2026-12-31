package tests

import "testing"

// Thin extern "C" wrappers keep every width, height, and buffer length dynamic
// across wasm32 and wasm64 while letting the host inspect exact output bytes
// and verify untouched destination buffers on failing calls.
const wasmPPMLibrary = `module lib
import "std/ppm"

contract { requires "slot addresses a writable aligned usize" }
func store_result(r: Result[usize, ppm.Error], slot: RawPtr[usize]) -> u32 {
    match r {
        Ok(n) => {
            unsafe { ptr_store(slot, n) }
            return 0u32
        }
        Err(e) => {
            match e {
                InvalidDimensions => return 1u32
                Overflow => return 2u32
                InvalidRgbLen => return 3u32
                ShortBuffer(need) => {
                    unsafe { ptr_store(slot, need) }
                    return 4u32
                }
            }
        }
    }
}

contract { requires "dst addresses dst_len writable bytes and slot addresses a disjoint aligned usize" }
func write_header(w: usize, h: usize, dst: RawPtr[u8], dst_len: usize, slot: RawPtr[usize]) -> u32 {
    var r: Result[usize, ppm.Error] = Err(ppm.Error.InvalidDimensions)
    unsafe {
        with buf := ptr_edit_seq(dst, dst_len) {
            r = ppm.encode_header(w, h, buf)
        }
    }
    return store_result(r, slot)
}

contract { requires "rgb addresses rgb_len readable bytes (rgb_len <= 64), dst addresses dst_len writable bytes, slot addresses a writable aligned usize, all disjoint" }
func write_ppm(w: usize, h: usize, rgb: RawPtr[u8], rgb_len: usize, dst: RawPtr[u8], dst_len: usize, slot: RawPtr[usize]) -> u32 {
    var local_rgb: [64]u8 = zero()
    unsafe {
        with src := ptr_view_seq(rgb, rgb_len) {
            for i in 0usize..rgb_len {
                local_rgb[i] = src[i]
            }
        }
    }
    var r: Result[usize, ppm.Error] = Err(ppm.Error.InvalidDimensions)
    unsafe {
        with buf := ptr_edit_seq(dst, dst_len) {
            r = ppm.encode(w, h, local_rgb[0usize:rgb_len], buf)
        }
    }
    return store_result(r, slot)
}

extern "C" func rgb_len(w: usize, h: usize, slot: RawPtr[usize]) -> u32 {
    return store_result(ppm.rgb_len(w, h), slot)
}

extern "C" func header_len(w: usize, h: usize, slot: RawPtr[usize]) -> u32 {
    return store_result(ppm.header_len(w, h), slot)
}

extern "C" func encoded_len(w: usize, h: usize, slot: RawPtr[usize]) -> u32 {
    return store_result(ppm.encoded_len(w, h), slot)
}

extern "C" func encode_header(w: usize, h: usize, dst: RawPtr[u8], dst_len: usize, slot: RawPtr[usize]) -> u32 {
    return write_header(w, h, dst, dst_len, slot)
}

extern "C" func encode(w: usize, h: usize, rgb: RawPtr[u8], rgb_len: usize, dst: RawPtr[u8], dst_len: usize, slot: RawPtr[usize]) -> u32 {
    return write_ppm(w, h, rgb, rgb_len, dst, dst_len, slot)
}
`

const wasmPPMHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";

const [path, arch] = process.argv.slice(1);
const wide = arch === "wasm64";
const word = wide ? BigInt : Number;
const mod = new WebAssembly.Module(readFileSync(path));
const lib = openLibrary(
  mod,
  {
    rgb_len: ["usize", "usize", "usize"],
    header_len: ["usize", "usize", "usize"],
    encoded_len: ["usize", "usize", "usize"],
    encode_header: ["usize", "usize", "usize", "usize", "usize"],
    encode: ["usize", "usize", "usize", "usize", "usize", "usize", "usize"],
  },
  arch,
  {
    rgb_len: "u32",
    header_len: "u32",
    encoded_len: "u32",
    encode_header: "u32",
    encode: "u32",
  },
);

const OK = 0, INVALID_DIMS = 1, OVERFLOW = 2, INVALID_RGB = 3, SHORT = 4;
const SENTINEL = 0xa5;
const DST_CAP = 64;
const base = lib.reserve(256);
const outPtr = base;
const rgbPtr = base + word(16);
const dstPtr = base + word(128);
const utf8 = s => new TextEncoder().encode(s);
const header = (w, h) => utf8("P6\n" + w + " " + h + "\n255\n");
const concat = (a, b) => Uint8Array.of(...a, ...b);

function resetOut() {
  lib.view(outPtr, 8, 8).fill(0x5a);
}

function readOut() {
  const bytes = lib.view(outPtr, 8, 8);
  const view = new DataView(bytes.buffer, bytes.byteOffset, 8);
  return wide ? view.getBigUint64(0, true) : view.getUint32(0, true);
}

function resetDst(fill = SENTINEL) {
  lib.view(dstPtr, DST_CAP).fill(fill);
}

function assertDstUnchanged(fill = SENTINEL, label = "") {
  assert.deepEqual([...lib.view(dstPtr, DST_CAP)], Array(DST_CAP).fill(fill), label);
}

function assertOk(fn, args, want, label) {
  resetOut();
  assert.equal(lib.call(fn, ...args, outPtr), OK, label + " status");
  assert.equal(readOut(), word(want), label + " value");
}

function assertErr(fn, args, code, label, wantNeed = null) {
  resetOut();
  assert.equal(lib.call(fn, ...args, outPtr), code, label + " status");
  if (wantNeed !== null) assert.equal(readOut(), word(wantNeed), label + " need");
}

// Exact P6 output bytes, trailing sentinels untouched, and short-buffer no-mutation.
const cases = [
  ["1x1", 1, 1, Uint8Array.of(0xff, 0x00, 0x00)],
  ["2x2", 2, 2, Uint8Array.of(0x00, 0x0a, 0x0d, 0x20, 0x23, 0x50, 0x7f, 0x80, 0xfe, 0xff, 0x36, 0x09)],
  ["12x1", 12, 1, Uint8Array.from({length: 36}, (_, i) => (i * 17 + 3) & 0xff)],
];
for (const [name, w, h, rgb] of cases) {
  const hdr = header(w, h);
  const want = concat(hdr, rgb);
  assertOk("rgb_len", [word(w), word(h)], rgb.length, name + " rgb_len");
  assertOk("header_len", [word(w), word(h)], hdr.length, name + " header_len");
  assertOk("encoded_len", [word(w), word(h)], want.length, name + " encoded_len");

  lib.view(rgbPtr, rgb.length).set(rgb);
  for (const cap of [want.length, DST_CAP]) {
    resetDst();
    assertOk("encode", [word(w), word(h), rgbPtr, word(rgb.length), dstPtr, word(cap)], want.length, name + " encode cap=" + cap);
    const got = lib.view(dstPtr, DST_CAP);
    assert.deepEqual([...got.subarray(0, want.length)], [...want], name + " bytes cap=" + cap);
    assert.deepEqual([...got.subarray(want.length)], Array(DST_CAP - want.length).fill(SENTINEL), name + " tail cap=" + cap);
  }
  for (const cap of [0, 1, hdr.length - 1, hdr.length, want.length - 1]) {
    resetDst();
    assertErr("encode", [word(w), word(h), rgbPtr, word(rgb.length), dstPtr, word(cap)], SHORT, name + " short cap=" + cap, want.length);
    assertDstUnchanged(SENTINEL, name + " short untouched cap=" + cap);
  }
}

// Header encoding at usize::MAX differs by width (29 bytes on wasm32, 49 on wasm64).
const umax = wide ? 0xffffffffffffffffn : 0xffffffff;
const maxHdr = header(umax, umax);
assert.equal(maxHdr.length, wide ? 49 : 29, "max header byte length");
assertOk("header_len", [umax, umax], maxHdr.length, "max header_len");
resetDst();
assertOk("encode_header", [umax, umax, dstPtr, word(maxHdr.length)], maxHdr.length, "max encode_header");
assert.deepEqual([...lib.view(dstPtr, maxHdr.length)], [...maxHdr], "max header bytes");
assert.deepEqual([...lib.view(dstPtr, DST_CAP).subarray(maxHdr.length)], Array(DST_CAP - maxHdr.length).fill(SENTINEL), "max header tail");
resetDst();
assertErr("encode_header", [umax, umax, dstPtr, word(maxHdr.length - 1)], SHORT, "max header short", maxHdr.length);
assertDstUnchanged(SENTINEL, "max header short untouched");

// Bad dimensions and bad RGB length leave dst untouched (and beat ShortBuffer).
for (const [w, h] of [[0, 0], [0, 1], [1, 0]]) {
  assertErr("rgb_len", [word(w), word(h)], INVALID_DIMS, w + "x" + h + " rgb_len");
  assertErr("header_len", [word(w), word(h)], INVALID_DIMS, w + "x" + h + " header_len");
  assertErr("encoded_len", [word(w), word(h)], INVALID_DIMS, w + "x" + h + " encoded_len");
  resetDst();
  assertErr("encode_header", [word(w), word(h), dstPtr, word(DST_CAP)], INVALID_DIMS, w + "x" + h + " encode_header");
  assertDstUnchanged(SENTINEL, w + "x" + h + " encode_header untouched");
  assertErr("encode", [word(w), word(h), rgbPtr, word(0), dstPtr, word(DST_CAP)], INVALID_DIMS, w + "x" + h + " encode");
  assertDstUnchanged(SENTINEL, w + "x" + h + " encode untouched");
}
for (const badLen of [0, 11, 13]) {
  for (const cap of [5, DST_CAP]) {
    resetDst();
    assertErr("encode", [word(2), word(2), rgbPtr, word(badLen), dstPtr, word(cap)], INVALID_RGB, "bad rgb len=" + badLen + " cap=" + cap);
    assertDstUnchanged(SENTINEL, "bad rgb untouched len=" + badLen + " cap=" + cap);
  }
}

// Calculate expected sizes with unbounded integers. Replay the 32-bit
// boundaries on wasm64 too, where the same dimensions fit.
for (const bits of wide ? [32n, 64n] : [32n]) {
  const limit = (1n << bits) - 1n;
  const side = 1n << (bits / 2n);
  const third = limit / 3n;
  const last = (limit - BigInt(header(third, 1).length)) / 3n;
  for (const [w, h] of [[side, side], [third + 1n, 1n], [last, 1n], [last + 1n, 1n], [1n, third]]) {
    const dims = [word(w), word(h)];
    const label = w + "x" + h;
    const rgb = w * h * 3n;
    const total = rgb + BigInt(header(w, h).length);
    for (const [fn, n] of [["rgb_len", rgb], ["encoded_len", total]]) {
      if (n > umax) assertErr(fn, dims, OVERFLOW, label + " " + fn);
      else assertOk(fn, dims, n, label + " " + fn);
    }
    resetDst();
    assertErr("encode", [...dims, rgbPtr, word(0), dstPtr, word(DST_CAP)],
              total > umax ? OVERFLOW : INVALID_RGB, label);
    assertDstUnchanged(SENTINEL, label);
  }
}
`

// std/ppm has no host dependency and allocates nothing, so its dynamic-width
// usize overflow boundaries, exact P6 byte output, and unchanged short buffers
// must hold on both wasm32 and wasm64 in debug and release builds.
func TestWasmPPM(t *testing.T) {
	testWasmStdLibrary(t, wasmPPMLibrary, wasmPPMHost)
}
