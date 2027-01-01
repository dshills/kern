package tests

import "testing"

// Wasm regression for std/wav: fixed nonmusical i16 boundary vectors, runtime
// i16 boundary pairs, short-buffer sentinel checks, validation precedence, and
// width-sensitive checked length limits on both wasm32 and wasm64.
const wasmWAVLibrary = `module lib
import "std/wav"

func sentinel(i: usize) -> u8 {
    return truncate[u8](u64(i) * 73u64 + 165u64)
}

func fill(buf: edit[]u8) {
    for i in 0usize..len(buf) {
        buf[i] = sentinel(i)
    }
}

func untouched(buf: view[]u8, lo: usize, hi: usize) -> bool {
    for i in lo..hi {
        if buf[i] != sentinel(i) { return false }
    }
    return true
}

// Pack a wav Result[usize, wav.Error] into one u64:
//   top byte: 1 Ok(n), 2 InvalidRate, 3 UnalignedSamples, 4 LengthOverflow,
//             5 BufferTooSmall(need), 6 invalid channel, 9 sentinel mutated.
func pack_result(r: Result[usize, wav.Error]) -> u64 {
    match r {
        Ok(n) => return (1u64 << 56u32) | u64(n)
        Err(e) => {
            match e {
                InvalidRate => return 2u64 << 56u32
                UnalignedSamples => return 3u64 << 56u32
                LengthOverflow => return 4u64 << 56u32
                BufferTooSmall(need) => return (5u64 << 56u32) | u64(need)
            }
        }
    }
}

func run_encode(mode: u32, rate: u32, samples: view[]i16, buf: edit[]u8, cap: usize) -> Result[usize, wav.Error] {
    with dst := buf[0usize:cap] {
        if mode == 0u32 { return wav.encode(wav.Channels.Mono, rate, samples, dst) }
        if mode == 1u32 { return wav.encode(wav.Channels.Stereo, rate, samples, dst) }
        if mode == 2u32 { return wav.encode_mono(rate, samples, dst) }
        return wav.encode_stereo(rate, samples, dst)
    }
}

func encode_vec(mode: u32, vec_id: u32, rate: u32, buf: edit[]u8, cap: usize) -> Result[usize, wav.Error] {
    if vec_id == 0u32 {
        var empty: [1]i16 = [0i16]
        with s := empty[0usize:0usize] { return run_encode(mode, rate, s, buf, cap) }
    }
    if vec_id == 1u32 {
        var s: [6]i16 = [0i16, 1i16, -1i16, 4660i16, 32767i16, -32768i16]
        return run_encode(mode, rate, s, buf, cap)
    }
    if vec_id == 2u32 {
        var s: [8]i16 = [-32768i16, 32767i16, -1i16, 0i16, 258i16, -258i16, 1000i16, -2000i16]
        return run_encode(mode, rate, s, buf, cap)
    }
    if vec_id == 3u32 {
        var s: [1]i16 = [-12345i16]
        return run_encode(mode, rate, s, buf, cap)
    }
    var s: [3]i16 = [-32768i16, 0i16, 32767i16]
    return run_encode(mode, rate, s, buf, cap)
}

extern "C" func channel_info(n: u32) -> u32 {
    match wav.Channels.from_count(u16(n)) {
        Some(c) => return (u32(c.count()) << 16u32) | u32(c.block_align())
        None => return 0u32
    }
}

extern "C" func encoded_len(channels: u32, samples: usize) -> u64 {
    if wav.header_len != 44usize { return 9u64 << 56u32 }
    match wav.Channels.from_count(u16(channels)) {
        Some(c) => return pack_result(wav.encoded_len(c, samples))
        None => return 6u64 << 56u32
    }
}

extern "C" func encode_check(mode: u32, vec_id: u32, rate: u32, cap: usize) -> u64 {
    var buf: [72]u8 = zero()
    fill(buf)
    r := encode_vec(mode, vec_id, rate, buf, cap)
    match r {
        Ok(n) => {
            if !untouched(buf, n, len(buf)) { return 9u64 << 56u32 }
        }
        Err(e) => {
            if !untouched(buf, 0usize, len(buf)) { return 9u64 << 56u32 }
        }
    }
    return pack_result(r)
}

extern "C" func encode_byte(mode: u32, vec_id: u32, rate: u32, cap: usize, at: usize) -> u32 {
    var buf: [72]u8 = zero()
    fill(buf)
    match encode_vec(mode, vec_id, rate, buf, cap) {
        Ok(n) => {
            if at >= n { return 256u32 }
            return u32(buf[at])
        }
        Err(e) => return 257u32
    }
}

contract { requires "src addresses n aligned i16 samples and dst addresses 44 + 2*n disjoint writable bytes" }
func write_stereo(src: RawPtr[i16], n: usize, dst: RawPtr[u8]) -> u64 {
    unsafe {
        with samples := ptr_view_seq(src, n) {
            with buf := ptr_edit_seq(dst, 44usize + 2usize * n) {
                return pack_result(wav.encode_stereo(48000u32, samples, buf))
            }
        }
    }
}

extern "C" func encode_large(src: RawPtr[i16], n: usize, dst: RawPtr[u8]) -> u64 {
    return write_stereo(src, n, dst)
}

extern "C" func encode_pair(channels: u32, rate: u32, a: i32, b: i32, cap: usize, at: usize) -> u64 {
    match wav.Channels.from_count(u16(channels)) {
        None => return 6u64 << 56u32
        Some(ch) => {
            var samples: [2]i16 = [i16(a), i16(b)]
            var buf: [64]u8 = zero()
            fill(buf)
            var r: Result[usize, wav.Error] = Err(wav.Error.InvalidRate)
            with dst := buf[0usize:cap] {
                r = wav.encode(ch, rate, samples, dst)
            }
            match r {
                Ok(n) => {
                    if !untouched(buf, n, len(buf)) { return 9u64 << 56u32 }
                    if at < n { return (1u64 << 56u32) | (u64(buf[at]) << 32u32) | u64(n) }
                    return (1u64 << 56u32) | u64(n)
                }
                Err(e) => {
                    if !untouched(buf, 0usize, len(buf)) { return 9u64 << 56u32 }
                    return pack_result(r)
                }
            }
        }
    }
}
`

const wasmWAVHost = `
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
    channel_info: ["u32"],
    encoded_len: ["u32", "usize"],
    encode_check: ["u32", "u32", "u32", "usize"],
    encode_byte: ["u32", "u32", "u32", "usize", "usize"],
    encode_large: ["usize", "usize", "usize"],
    encode_pair: ["u32", "u32", "i32", "i32", "usize", "usize"],
  },
  arch,
  {
    channel_info: "u32",
    encoded_len: "u64",
    encode_check: "u64",
    encode_byte: "u32",
    encode_large: "u64",
    encode_pair: "u64",
  },
);

const ok = n => (1n << 56n) | BigInt(n);
const invalidRate = 2n << 56n;
const unaligned = 3n << 56n;
const lengthOverflow = 4n << 56n;
const tooSmall = need => (5n << 56n) | BigInt(need);

// Channels.from_count, count and block_align.
assert.equal(lib.call("channel_info", 0), 0);
assert.equal(lib.call("channel_info", 1), (1 << 16) | 2);
assert.equal(lib.call("channel_info", 2), (2 << 16) | 4);
assert.equal(lib.call("channel_info", 3), 0);
assert.equal(lib.call("channel_info", 65535), 0);

function readVec(mode, vecId, rate, cap, wantLen) {
  assert.equal(lib.call("encode_check", mode, vecId, rate, word(cap)), ok(wantLen), "encode_check " + mode + "/" + vecId);
  const bytes = new Uint8Array(wantLen);
  for (let i = 0; i < wantLen; ++i) {
    const b = lib.call("encode_byte", mode, vecId, rate, word(cap), word(i));
    assert.ok(b < 256, "encode_byte " + i);
    bytes[i] = b;
  }
  return bytes;
}

function readPair(channels, rate, a, b, cap, wantLen) {
  const bytes = new Uint8Array(wantLen);
  for (let i = 0; i < wantLen; ++i) {
    const packed = lib.call("encode_pair", channels, rate, a, b, word(cap), word(i));
    assert.equal(packed >> 56n, 1n, "encode_pair ok");
    assert.equal(packed & 0xffffffffn, BigInt(wantLen), "encode_pair len");
    bytes[i] = Number((packed >> 32n) & 0xffn);
  }
  return bytes;
}

function verifyWav(bytes, channels, rate, samples) {
  const dataSize = samples.length * 2;
  assert.equal(bytes.length, 44 + dataSize);
  const v = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength);
  const ascii = (o, n) => String.fromCharCode(...bytes.subarray(o, o + n));
  const align = channels * 2;
  assert.equal(ascii(0, 4), "RIFF");
  assert.equal(v.getUint32(4, true), 36 + dataSize);
  assert.equal(ascii(8, 4), "WAVE");
  assert.equal(ascii(12, 4), "fmt ");
  assert.equal(v.getUint32(16, true), 16);
  assert.equal(v.getUint16(20, true), 1);
  assert.equal(v.getUint16(22, true), channels);
  assert.equal(v.getUint32(24, true), rate);
  assert.equal(v.getUint32(28, true), rate * align);
  assert.equal(v.getUint16(32, true), align);
  assert.equal(v.getUint16(34, true), 16);
  assert.equal(ascii(36, 4), "data");
  assert.equal(v.getUint32(40, true), dataSize);
  for (let i = 0; i < samples.length; ++i) {
    assert.equal(v.getInt16(44 + i * 2, true), samples[i], "sample " + i);
  }
}

const toHex = bytes => [...bytes].map(b => b.toString(16).padStart(2, "0")).join("");

// Match the native fixture's pinned vectors bit for bit across encode and helpers.
const golden = readFileSync("run/wav_pcm.out", "utf8").trim().split("\n");
const goldenHex = label => golden.find(l => l.startsWith(label + " ")).split(" ")[1];

for (const [label, modes, vecId, channels, rate, samples] of [
  ["empty_mono", [0, 2], 0, 1, 8000, []],
  ["empty_stereo", [1, 3], 0, 2, 44100, []],
  ["mono_vec", [0, 2], 1, 1, 8000, [0, 1, -1, 4660, 32767, -32768]],
  ["stereo_vec", [1, 3], 2, 2, 48000, [-32768, 32767, -1, 0, 258, -258, 1000, -2000]],
]) {
  const wantLen = 44 + samples.length * 2;
  const wantHex = goldenHex(label);
  for (const mode of modes) {
    for (const cap of [wantLen, 72]) {
      const got = readVec(mode, vecId, rate, cap, wantLen);
      verifyWav(got, channels, rate, samples);
      assert.equal(toHex(got), wantHex, label + " mode=" + mode + " cap=" + cap);
    }
  }
}

// Odd sample counts are valid for mono and rejected as unaligned for stereo.
verifyWav(readVec(2, 3, 16000, 46, 46), 1, 16000, [-12345]);
verifyWav(readVec(0, 4, 22050, 72, 50), 1, 22050, [-32768, 0, 32767]);
assert.equal(lib.call("encode_check", 3, 3, 44100, word(72)), unaligned);
assert.equal(lib.call("encode_check", 3, 4, 44100, word(72)), unaligned);

// Runtime i16 boundary pairs and exact max ByteRate sample-rate boundaries.
verifyWav(readPair(1, 2147483647, -32768, 32767, 48, 48), 1, 2147483647, [-32768, 32767]);
verifyWav(readPair(2, 1073741823, -1, 1, 64, 48), 2, 1073741823, [-1, 1]);
verifyWav(readPair(2, 48000, -128, 127, 48, 48), 2, 48000, [-128, 127]);
verifyWav(readPair(1, 48000, -256, 255, 48, 48), 1, 48000, [-256, 255]);
verifyWav(readPair(2, 48000, 258, -258, 48, 48), 2, 48000, [258, -258]);
assert.equal(lib.call("encode_pair", 1, 2147483648, -32768, 32767, word(48), word(0)), invalidRate);
assert.equal(lib.call("encode_pair", 2, 1073741824, -1, 1, word(48), word(0)), invalidRate);
assert.equal(lib.call("encode_pair", 2, 48000, 258, -258, word(47), word(0)), tooSmall(48));

// Short buffer sweep: every capacity below need returns BufferTooSmall(need)
// and leaves every sentinel byte untouched.
for (const [mode, vecId, rate, need] of [[2, 0, 8000, 44], [2, 1, 8000, 56], [3, 2, 48000, 60]]) {
  for (let cap = 0; cap < need; ++cap) {
    assert.equal(lib.call("encode_check", mode, vecId, rate, word(cap)), tooSmall(need), "short " + mode + "/" + cap);
  }
}

// Rate rejection and validation precedence: InvalidRate > UnalignedSamples > BufferTooSmall.
for (const [mode, rate] of [[2, 0], [3, 0], [2, 2147483648], [2, 4294967295], [3, 1073741824], [3, 4294967295]]) {
  assert.equal(lib.call("encode_check", mode, 1, rate, word(72)), invalidRate, "rate " + mode + "/" + rate);
}
assert.equal(lib.call("encode_check", 3, 3, 0, word(0)), invalidRate);
assert.equal(lib.call("encode_check", 3, 4, 1073741824, word(0)), invalidRate);
assert.equal(lib.call("encode_check", 3, 3, 44100, word(0)), unaligned);
assert.equal(lib.call("encode_check", 3, 2, 44100, word(0)), tooSmall(60));

// Distinct nonzero bytes in both little-endian size fields. Use host memory
// for the silent frames so neither buffer consumes the Wasm stack.
const dataSize = 0x01020304;
const src = lib.reserve(dataSize);
const dst = lib.reserve(44 + dataSize);
const input = lib.view(src, dataSize);
input.set([0x34, 0x12, 0xfe, 0xff], dataSize - 4);
assert.equal(lib.call("encode_large", src, word(dataSize / 2), dst), ok(44 + dataSize));
const file = lib.view(dst, 44 + dataSize);
const header = new DataView(file.buffer, file.byteOffset, 44);
assert.equal(header.getUint32(4, true), 36 + dataSize);
assert.equal(header.getUint32(40, true), dataSize);
assert.deepEqual(file.subarray(-4), input.subarray(-4));

// On wasm32 the whole file must fit usize. On wasm64 only the RIFF
// chunk size (file length minus eight) must fit a 32-bit field.
const maxWord = (1n << (wide ? 64n : 32n)) - 1n;
const maxFile = wide ? 0xffffffffn + 8n : maxWord;
for (const channels of [1, 2]) {
  const last = (maxFile - 44n) / 2n;
  const counts = [0n, 1n, 2n, 3n, last - 1n, last, last + 1n, last + 2n,
                  2147483626n, (maxWord + 1n) / 2n, maxWord - 1n, maxWord];
  for (const count of counts) {
    const size = 44n + 2n * count;
    const want = count % BigInt(channels) !== 0n ? unaligned :
                 size > maxFile ? lengthOverflow : ok(size);
    assert.equal(lib.call("encoded_len", channels, word(count)), want,
                 "channels=" + channels + " samples=" + count);
  }
}
`

// std/wav allocates nothing and has no host dependency, so canonical PCM
// encoding and checked length limits must compile and pass on wasm32 and
// wasm64 in both debug and release builds.
func TestWasmWAV(t *testing.T) {
	testWasmStdLibrary(t, wasmWAVLibrary, wasmWAVHost)
}
