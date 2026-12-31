package tests

import "testing"

// Values and wire bytes cross the Wasm boundary dynamically so release builds
// cannot fold the codecs away and Node checks every byte against BigInt.
const wasmVarintLibrary = `module lib
import "std/varint"

const pad: u64 = 6510615555426900570u64 // 0x5a repeated 8 times

func fill(lo: u64, hi: u64) -> [16]u8 {
    var buf: [16]u8 = zero()
    store_le[u64](buf, 0usize, lo)
    store_le[u64](buf, 8usize, hi)
    return buf
}
func pack_enc(res: Option[usize], buf: view[]u8, word: u32) -> u64 {
    if word == 2u32 {
        match res {
            Some(n) => return u64(n) + 1u64
            None => return 0u64
        }
    }
    return load_le[u64](buf, usize(word) * 8usize)
}

extern "C" func max_len() -> usize { return varint.max_len }
extern "C" func zz_enc(v: i64) -> u64 { return varint.zigzag_encode(v) }
extern "C" func zz_dec(u: u64) -> i64 { return varint.zigzag_decode(u) }
extern "C" func len_u64(v: u64) -> usize { return varint.encoded_len_u64(v) }
extern "C" func len_i64(v: i64) -> usize { return varint.encoded_len_i64(v) }
extern "C" func enc_u64(v: u64, cap: usize, word: u32) -> u64 {
    var buf: [16]u8 = fill(pad, pad)
    return pack_enc(varint.encode_u64(v, buf[0usize:cap]), buf[0usize:16usize], word)
}
extern "C" func enc_i64(v: i64, cap: usize, word: u32) -> u64 {
    var buf: [16]u8 = fill(pad, pad)
    return pack_enc(varint.encode_i64(v, buf[0usize:cap]), buf[0usize:16usize], word)
}
extern "C" func dec_u64(lo: u64, hi: u64, n: usize, want_val: u32) -> u64 {
    buf := fill(lo, hi)
    match varint.decode_u64(buf[0usize:n]) {
        Some(d) => {
            if want_val != 0u32 { return d.value }
            return u64(d.len) + 1u64
        }
        None => return 0u64
    }
}
extern "C" func dec_i64(lo: u64, hi: u64, n: usize, want_val: u32) -> i64 {
    buf := fill(lo, hi)
    match varint.decode_i64(buf[0usize:n]) {
        Some(d) => {
            if want_val != 0u32 { return d.value }
            return truncate[i64](u64(d.len) + 1u64)
        }
        None => return 0i64
    }
}
`

const wasmVarintHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";
const [path, arch] = process.argv.slice(1);
const word = arch === "wasm64" ? BigInt : Number;
const lib = openLibrary(new WebAssembly.Module(readFileSync(path)), {
  max_len: [], zz_enc: ["i64"], zz_dec: ["u64"], len_u64: ["u64"], len_i64: ["i64"],
  enc_u64: ["u64", "usize", "u32"], enc_i64: ["i64", "usize", "u32"],
  dec_u64: ["u64", "u64", "usize", "u32"], dec_i64: ["u64", "u64", "usize", "u32"],
}, arch, {
  max_len: "usize", zz_enc: "u64", zz_dec: "i64", len_u64: "usize", len_i64: "usize",
  enc_u64: "u64", enc_i64: "u64", dec_u64: "u64", dec_i64: "i64",
});

// Independent BigInt ZigZag and canonical unsigned LEB128 oracles.
const zz = v => v >= 0n ? v * 2n : -v * 2n - 1n;
const unzz = u => (u & 1n) ? -((u + 1n) / 2n) : u / 2n;
const leb = u => {
  const out = [];
  for (let x = u; ; x >>= 7n) { out.push(Number(x & 0x7fn) | (x >= 128n ? 0x80 : 0)); if (x < 128n) return out; }
};
const enc = (fn, v, cap) => {
  const b = Buffer.alloc(16), tag = Number(lib.call(fn, v, word(cap), 2));
  b.writeBigUInt64LE(lib.call(fn, v, word(cap), 0), 0);
  b.writeBigUInt64LE(lib.call(fn, v, word(cap), 1), 8);
  return tag ? {len: tag - 1, bytes: [...b]} : null;
};
const dec = (fn, bytes) => {
  const b = Buffer.alloc(16);
  bytes.forEach((v, i) => { b[i] = v; });
  const args = [b.readBigUInt64LE(0), b.readBigUInt64LE(8), word(bytes.length)];
  const tag = Number(lib.call(fn, ...args, 0));
  return tag ? {len: tag - 1, value: lib.call(fn, ...args, 1)} : null;
};
const check = (kind, v, want) => {
  const padded = [...want, ...Array(16 - want.length).fill(0x5a)];
  assert.equal(lib.call("len_" + kind, v), word(want.length), "len_" + kind + " " + v);
  for (const cap of [want.length, 16])
    assert.deepEqual(enc("enc_" + kind, v, cap), {len: want.length, bytes: padded}, "enc_" + kind + " " + v);
  assert.deepEqual(dec("dec_" + kind, want), {len: want.length, value: v}, "dec_" + kind + " " + v);
  assert.deepEqual(dec("dec_" + kind, [...want, 0xaa, 0x55]), {len: want.length, value: v}, "tail_" + kind + " " + v);
};

assert.equal(lib.call("max_len"), word(10), "max_len");
const u64s = new Set([0n, 1n, 2n, 2n ** 31n - 1n, 2n ** 31n, 2n ** 32n - 1n, 2n ** 32n, 2n ** 32n + 1n,
  2n ** 63n - 1n, 2n ** 63n, 2n ** 63n + 1n, 2n ** 64n - 2n, 2n ** 64n - 1n,
  0x0123456789abcdefn, 0xfedcba9876543210n, 0xaaaaaaaaaaaaaaaan, 0x5555555555555555n]);
const i64s = new Set([0n, -1n, 1n, -2n, 2n, -(2n ** 31n), 2n ** 31n - 1n, 2n ** 31n, -(2n ** 32n), 2n ** 32n,
  -(2n ** 63n), -(2n ** 63n) + 1n, 2n ** 63n - 2n, 2n ** 63n - 1n, 0x0123456789abcdefn, -0x0123456789abcdefn]);
for (let k = 1; k <= 9; ++k) {
  for (const d of [-1n, 0n, 1n]) u64s.add((1n << BigInt(7 * k)) + d);
  const p = 1n << BigInt(7 * k - 1);
  for (const v of [p - 1n, p, -p, -p - 1n]) i64s.add(v);
}
for (const u of u64s) {
  const s = unzz(u);
  assert.equal(lib.call("zz_dec", u), s, "zz_dec " + u); assert.equal(lib.call("zz_enc", s), u, "zz_enc " + u);
  check("u64", u, leb(u));
}
for (const v of i64s) {
  const z = zz(v);
  assert.equal(lib.call("zz_enc", v), z, "zz_enc " + v); assert.equal(lib.call("zz_dec", z), v, "zz_dec " + v);
  check("i64", v, leb(z));
}
for (const bad of [[], [0x80, 0x00], [...Array(9).fill(0x80), 0x00], [...Array(9).fill(0x80), 0x02],
  [...Array(9).fill(0xff), 0x80, 0x01]]) {
  assert.equal(dec("dec_u64", bad), null, "bad u64 " + bad); assert.equal(dec("dec_i64", bad), null, "bad i64 " + bad);
}
`

// std/varint is allocation-free and works on u64/i64 regardless of usize width,
// so canonical LEB128 and ZigZag codecs must agree on wasm32 and wasm64.
func TestWasmVarint(t *testing.T) {
	testWasmStdLibrary(t, wasmVarintLibrary, wasmVarintHost)
}
