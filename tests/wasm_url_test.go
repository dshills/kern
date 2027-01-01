package tests

import "testing"

// Sources, destinations and capacities are chosen by Node, so release builds
// cannot fold std/url away. A status of 2 or 3 is NoSpace or BadEscape.
const wasmURLLibrary = `module lib
import "std/url"

func status(r: Result[usize, url.Error], meta: edit[]usize) -> u32 {
    match r {
        Ok(n) => { meta[0usize] = n; return 1u32 }
        Err(e) => match e {
            NoSpace => return 2u32
            BadEscape(at) => { meta[0usize] = at; return 3u32 }
        }
    }
}

func convert(op: u32, src: view[]u8, dst: edit[]u8) -> Result[usize, url.Error] {
    if op == 0u32 { return url.encoded_len(src) }
    if op == 1u32 { return url.encode(src, dst) }
    if op == 2u32 { return url.decoded_len(src) }
    return url.decode(src, dst)
}

func pick(op: u32, p: url.Parts) -> Option[url.Span] {
    if op == 0u32 { return p.scheme }
    if op == 1u32 { return p.authority }
    if op == 2u32 { return Some(p.path) }
    if op == 3u32 { return p.query }
    return p.fragment
}

contract { requires "src addresses n readable bytes, dst cap writable bytes and meta one writable usize; the ranges are disjoint" }
func convert_raw(op: u32, src: RawPtr[u8], n: usize, dst: RawPtr[u8], cap: usize, meta: RawPtr[usize]) -> u32 {
    unsafe {
        with s := ptr_view_seq(src, n) {
            with d := ptr_edit_seq(dst, cap) {
                with o := ptr_edit_seq(meta, 1usize) { return status(convert(op, s, d), o) }
            }
        }
    }
}

contract { requires "src addresses n readable bytes and meta two writable usizes; the ranges are disjoint" }
func part_raw(op: u32, src: RawPtr[u8], n: usize, meta: RawPtr[usize]) -> u32 {
    unsafe {
        with s := ptr_view_seq(src, n) {
            match pick(op, url.split(s)) {
                Some(at) => {
                    with o := ptr_edit_seq(meta, 2usize) { o[0usize] = at.lo; o[1usize] = at.hi }
                    return 1u32
                }
                None => return 0u32
            }
        }
    }
}

extern "C" func run(op: u32, src: RawPtr[u8], n: usize, dst: RawPtr[u8], cap: usize, meta: RawPtr[usize]) -> u32 {
    return convert_raw(op, src, n, dst, cap, meta)
}
extern "C" func part(op: u32, src: RawPtr[u8], n: usize, meta: RawPtr[usize]) -> u32 { return part_raw(op, src, n, meta) }
`

const wasmURLHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";

const [module, arch] = process.argv.slice(1), word = arch === "wasm64" ? BigInt : Number;
const lib = openLibrary(new WebAssembly.Module(readFileSync(module)), {
  run: ["u32", "usize", "usize", "usize", "usize", "usize"], part: ["u32", "usize", "usize", "usize"],
}, arch, {run: "u32", part: "u32"});
const OUT = 0, SRC = 33, DST = 1025, SIZE = 2048; // src and dst unaligned
const base = lib.reserve(SIZE), mem = lib.view(base, SIZE), at = n => base + word(n);
const raw = s => Buffer.from(s, "latin1"); // each character is one raw byte
const ENCODED_LEN = 0, ENCODE = 1, DECODED_LEN = 2, DECODE = 3;
const OK = 1, NO_SPACE = 2, BAD_ESCAPE = 3, width = arch === "wasm64" ? 8 : 4;

function setWord(bytes, offset, value) {
  for (let i = 0; i < width; ++i) bytes[offset + i] = Number(BigInt(value) >> BigInt(8 * i) & 0xffn);
}

// expect runs one operation and compares all of memory: the source, the bytes
// around and past the result, and the whole destination after an error. The
// guard continues the source, so reading past its end would change a result.
function expect(op, src, cap, status, value, written = raw("")) {
  for (const guard of raw("4%\xee")) {
    const label = [op, src.toString("latin1"), cap, guard].map(x => JSON.stringify(x)).join(" ");
    mem.fill(guard);
    mem.set(src, SRC);
    const want = mem.slice();
    want.set(written, DST);
    if (value !== null) setWord(want, OUT, value);
    assert.equal(lib.call("run", op, at(SRC), word(src.length), at(DST), word(cap), at(OUT)), status, label);
    assert.deepEqual(mem, want, label);
  }
}

function good(size, op, src, want) {
  expect(size, src, 0, OK, want.length);
  for (const cap of [want.length, want.length + 3]) expect(op, src, cap, OK, want.length, want);
  for (const cap of new Set([0, 1, want.length - 1])) // too short: nothing written
    if (0 <= cap && cap < want.length) expect(op, src, cap, NO_SPACE, null);
}
const encodes = (src, want) => good(ENCODED_LEN, ENCODE, src, want);
const decodes = (src, want) => good(DECODED_LEN, DECODE, src, want);

const plain = raw("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-._~");
const escape = b => plain.includes(b) ? String.fromCharCode(b) : "%" + b.toString(16).toUpperCase().padStart(2, "0");

// Every byte value, alone and together, in both directions.
const all = Buffer.from(Array.from({length: 256}, (_, b) => b));
const text = raw([...all].map(escape).join(""));
encodes(all, text);
decodes(text, all);
for (const b of all) {
  const one = Buffer.of(b), hex = b.toString(16).padStart(2, "0");
  encodes(one, raw(escape(b)));
  decodes(raw("%" + hex), one);
  decodes(raw("%" + hex.toUpperCase()), one);
  if (b !== 0x25) decodes(one, one);
}

for (const [src, want] of [
  ["", ""],
  ["a/b?c#d", "a%2Fb%3Fc%23d"],
  ["50% +\x00\xff", "50%25%20%2B%00%FF"],
]) encodes(raw(src), raw(want));

for (const [src, want] of [
  ["a%2Fb%2fc", "a/b/c"],
  ["%3A%3f%23%40", ":?#@"],
  ["%2541", "%41"], // decoded once
  ["a+b/\x80%c3%28", "a+b/\x80\xc3("],
]) decodes(raw(src), raw(want));

// The first malformed escape is reported, before a short destination, and
// neither a short nor an ample destination is written.
for (const [src, index] of [
  ["%", 0], ["%4", 0], ["ab%", 2], ["ab%4", 2], ["%%41", 0], ["%4%41", 0],
  ["%g0", 0], ["%0g", 0], ["%/0", 0], ["%:0", 0], ["%@0", 0], ["%0\x60", 0],
  ["%\xb41", 0], ["%4\x00", 0], ["a/%2F%2x%zz", 5],
]) {
  expect(DECODED_LEN, raw(src), 0, BAD_ESCAPE, index);
  for (const cap of [0, 1, 32]) expect(DECODE, raw(src), cap, BAD_ESCAPE, index);
}

// Escaped delimiters are data. Split the raw reference before decoding.
function splits(ref, wants) {
  const src = raw(ref);
  for (const guard of raw("/?#:a")) wants.forEach((want, op) => {
    const label = ref + " part " + op + " guard " + guard;
    mem.fill(guard);
    mem.set(src, SRC);
    const expected = mem.slice();
    if (want) want.forEach((v, i) => setWord(expected, OUT + i * width, v));
    assert.equal(lib.call("part", op, at(SRC), word(src.length), at(OUT)), want ? 1 : 0, label);
    assert.deepEqual(mem, expected, label);
  });
}
splits("", [null, null, [0, 0], null, null]);
splits("a%3Ab%2F%2Fc%3Fd%23e", [null, null, [0, 20], null, null]);
splits("s://h%2Fi/a%2Fb?q%3F%23?#f%23#", [[0, 1], [4, 9], [9, 15], [16, 24], [25, 30]]);
splits("//\x00\xff/\x80%zz?#", [null, [2, 4], [4, 9], [10, 10], [11, 11]]);
decodes(raw("a%2Fb"), raw("a/b"));
`

// std/url works on raw bytes and allocates nothing, so splitting and
// percent-encoding must agree on both Wasm widths, and a failed conversion
// must leave the caller's buffer as it was.
func TestWasmURL(t *testing.T) {
	testWasmStdLibrary(t, wasmURLLibrary, wasmURLHost)
}
