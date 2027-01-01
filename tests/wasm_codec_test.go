package tests

import "testing"

const wasmCodecLibrary = `module lib
import "std/base64"
import "std/hex"
func conv(op: u32, src: view[]u8, dst: edit[]u8) -> Option[usize] {
    if op == 0u32 { return base64.encode(src, dst) }
    if op == 1u32 { return base64.decode(src, dst) }
    if op == 2u32 { return hex.encode(src, dst) }
    if op == 3u32 { return hex.encode_upper(src, dst) }
    return hex.decode(src, dst)
}

contract { requires "src addresses n readable bytes and dst addresses cap writable bytes, disjoint, cap < usize max" }
func raw(op: u32, src: RawPtr[u8], n: usize, dst: RawPtr[u8], cap: usize) -> usize {
    unsafe {
        with s := ptr_view_seq(src, n) {
            with d := ptr_edit_seq(dst, cap) {
                match conv(op, s, d) {
                    Some(k) => return k + 1usize
                    None => return 0usize
                }
            }
        }
    }
}
extern "C" func run(op: u32, src: RawPtr[u8], n: usize, dst: RawPtr[u8], cap: usize) -> usize {
    return raw(op, src, n, dst, cap)
}
`

const wasmCodecHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";

const [path, arch] = process.argv.slice(1), word = arch === "wasm64" ? BigInt : Number;
const lib = openLibrary(new WebAssembly.Module(readFileSync(path)),
  {run: ["u32", "usize", "usize", "usize", "usize"]}, arch, {run: "usize"});
const B64 = 0, UNB64 = 1, HEX = 2, UPPER = 3, UNHEX = 4;
const size = 128, base = lib.reserve(size), mem = lib.view(base, size);
const src = base + word(1), dst = base + word(65);

function check(op, input, output) {
  const n = output ? output.length : 0;
  for (const cap of new Set([0, Math.max(0, n - 1), n, n + 5, 48])) {
    const ok = output !== null && cap >= n;
    mem.fill(0xee);
    mem.set(input, 1);
    const expected = mem.slice();
    if (ok) expected.set(output, 65);
    const got = lib.call("run", op, src, word(input.length), dst, word(cap));
    const label = [op, input.toString("hex"), cap].join("/");
    assert.equal(got, word(ok ? n + 1 : 0), label);
    assert.deepEqual(mem, expected, label);
  }
}

for (let n = 0; n <= 20; ++n) {
  const s = Buffer.from(Array.from({length: n}, (_, i) => (i * 97 + n * 41) & 255));
  check(B64, s, Buffer.from(s.toString("base64")));
  check(HEX, s, Buffer.from(s.toString("hex")));
  check(UPPER, s, Buffer.from(s.toString("hex").toUpperCase()));
}

// Node tolerates malformed inputs. Require exact re-encoding for Base64
// (including padding and unused bits), and complete byte pairs for hex.
function decode(s) {
  const text = s.toString("latin1");
  const decoded = Buffer.from(text, "base64");
  check(UNB64, s, decoded.toString("base64") === text ? decoded : null);
  check(UNHEX, s, /^(?:[0-9a-fA-F]{2})*$/.test(text) ? Buffer.from(text, "hex") : null);
}
for (let n = 0; n <= 8; ++n) decode(Buffer.alloc(n, 65));
for (const seed of ["Zg==", "Zm8=", "Zm9v", "Zm9vYg==", "Zm9vYmE=", "Zm9vYmFy", "0a", "0aF9"]) {
  for (let i = 0; i < seed.length; ++i) for (let b = 0; b < 256; ++b) {
    const s = Buffer.from(seed);
    s[i] = b;
    decode(s);
  }
}

// Reserve a real source range at the first overflowing length. Memory growth
// invalidates mem. Run last, and only on hosts with enough address space.
if (arch === "wasm32" && process.env.KERN_LARGE_CODEC === "1") {
  const limit = 3 * 2 ** 30 - 2;
  const large = lib.reserve(limit);
  const guard = lib.view(base, size);
  guard.fill(0xa5);
  const before = guard.slice();
  for (const [op, n] of [[HEX, 2 ** 31], [UPPER, 2 ** 31], [B64, limit]]) {
    assert.equal(lib.call("run", op, large, n, dst, 4), 0);
    assert.deepEqual(guard, before);
  }
}
`

func TestWasmCodec(t *testing.T) {
	testWasmStdLibrary(t, wasmCodecLibrary, wasmCodecHost)
}
