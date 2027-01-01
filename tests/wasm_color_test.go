package tests

import "testing"

const wasmColorLibrary = `module lib
import "std/color"

extern "C" func blend(src: u32, dst: u32) -> u32 {
    return color.pack_rgba(color.over(color.unpack_rgba(src), color.unpack_rgba(dst)))
}

// Return the packed color plus one so transparent black differs from None.
contract { requires "p addresses n readable bytes" }
func parse_text(p: RawPtr[u8], n: usize) -> u64 {
    unsafe {
        with s := ptr_view_seq(p, n) {
            match color.parse_hex(s) {
                Some(c) => return u64(color.pack_rgba(c)) + 1u64
                None => return 0u64
            }
        }
    }
}
extern "C" func parse(p: RawPtr[u8], n: usize) -> u64 { return parse_text(p, n) }

contract { requires "p addresses 20 writable bytes" }
func write_color(p: RawPtr[u8], value: u32) -> u32 {
    c := color.unpack_rgba(value)
    channels := color.to_bytes(c)
    rgb := color.format_hex_rgb(c)
    rgba := color.format_hex_rgba(c)
    unsafe {
        with buf := ptr_edit_seq(p, 20usize) {
            for i in 0usize..4usize { buf[i] = channels[i] }
            for i in 0usize..7usize { buf[4usize + i] = rgb[i] }
            for i in 0usize..9usize { buf[11usize + i] = rgba[i] }
        }
    }
    return color.pack_rgba(color.from_bytes(channels))
}
extern "C" func encode(p: RawPtr[u8], value: u32) -> u32 { return write_color(p, value) }
`

const wasmColorHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";

const [path, arch] = process.argv.slice(1), word = arch === "wasm64" ? BigInt : Number;
const lib = openLibrary(new WebAssembly.Module(readFileSync(path)), {
  blend: ["u32", "u32"], parse: ["usize", "usize"], encode: ["usize", "u32"]
}, arch, {blend: "u32", parse: "u64", encode: "u32"});

// All alpha pairs, including zero weight, both rounding boundaries and
// equal weights at (102, 170). The red channel then rounds 0.5 up to 1.
for (let a = 0; a < 256; ++a) for (let b = 0; b < 256; ++b) {
  const x = a * 255, y = b * (255 - a);
  const channel = (s, d) => x + y ? Math.round((s*x + d*y) / (x+y)) : 0;
  const expected = channel(1, 0) * 2**24 + channel(254, 3) * 65536 +
                   channel(27, 240) * 256 + Math.round((x+y) / 255);
  assert.equal(lib.call("blend", 0x01fe1b00 + a, 0x0003f000 + b), expected, a + "/" + b);
}

const base = lib.reserve(32), mem = lib.view(base, 32);
for (const hex of ["00000000", "12345678", "fE80aB01", "FFFFFFFF"]) {
  const value = parseInt(hex, 16), lower = hex.toLowerCase();
  assert.equal(lib.call("encode", base, value), value);
  assert.deepEqual(Buffer.from(mem.slice(0, 4)), Buffer.from(hex, "hex"));
  assert.equal(Buffer.from(mem.slice(4, 20)).toString(), "#" + lower.slice(0, 6) + "#" + lower);
  for (const n of [6, 8]) {
    mem.set(Buffer.from("#" + hex.slice(0, n)));
    const packed = n === 6 ? value - value % 256 + 255 : value;
    assert.equal(lib.call("parse", base, word(n + 1)), BigInt(packed) + 1n);
  }
}
for (const text of ["", "#abc", "0123456", "#1234567", "#1234567z", "#12345\x00", "#12345\xff"]) {
  mem.set(Buffer.from(text, "latin1"));
  assert.equal(lib.call("parse", base, word(text.length)), 0n, text);
}
`

func TestWasmColor(t *testing.T) {
	testWasmStdLibrary(t, wasmColorLibrary, wasmColorHost)
}
