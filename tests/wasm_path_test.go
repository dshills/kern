package tests

import "testing"

// Paths cross linear memory dynamically so release builds cannot fold the
// helpers away. The wrapper copies out the part of the path each one returns.
const wasmPathLibrary = `module lib
import "std/path"

func pick(op: u32, p: view[]u8) -> view[]u8 {
    if op == 0u32 { return path.basename(p) }
    if op == 1u32 { return path.dirname(p) }
    return path.extension(p)
}

contract { requires "src addresses n readable bytes and dst n writable bytes; the ranges are disjoint" }
func copy_part(op: u32, src: RawPtr[u8], n: usize, dst: RawPtr[u8]) -> usize {
    unsafe {
        with p := ptr_view_seq(src, n) {
            ptr_store_seq(dst, pick(op, p))
            return len(pick(op, p))
        }
    }
}

extern "C" func part(op: u32, src: RawPtr[u8], n: usize, dst: RawPtr[u8]) -> usize { return copy_part(op, src, n, dst) }
`

const wasmPathHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";

const [module, arch] = process.argv.slice(1), word = arch === "wasm64" ? BigInt : Number;
const lib = openLibrary(new WebAssembly.Module(readFileSync(module)),
  {part: ["u32", "usize", "usize", "usize"]}, arch, {part: "usize"});
const base = lib.reserve(256), mem = lib.view(base, 256);
const SRC = 33, DST = 129; // unaligned

// Each character is one raw byte. \xae and \xaf are "." and "/" with the high
// bit set, and must not be taken for them.
const cases = [
  // path, basename, dirname, extension
  ["", "", "", ""],
  ["/", "/", "/", ""],
  ["///", "/", "/", ""],
  ["a", "a", "", ""],
  ["/a", "a", "/", ""],
  ["//a.b", "a.b", "/", ".b"],
  ["/a/b/c", "c", "/a/b", ""],
  ["/a/b//c.d//", "c.d", "/a/b", ".d"],
  ["x.y/z", "z", "x.y", ""],
  ["a.tar.gz/", "a.tar.gz", "", ".gz"],
  ["a.", "a.", "", "."],
  [".", ".", "", ""],
  ["..", "..", "", ""],
  ["a/..", "..", "a", ""],
  ["a/...", "...", "a", "."],
  ["a/.profile", ".profile", "a", ""],
  [".profile.bak", ".profile.bak", "", ".bak"],
  ["..a", "..a", "", ".a"],
  ["\xff\x00/\x80\xfe.\xc3\x00", "\x80\xfe.\xc3\x00", "\xff\x00", ".\xc3\x00"],
  ["d/a\xafb\xaec", "a\xafb\xaec", "d", ""],
];
const names = ["basename", "dirname", "extension"];
const raw = s => Buffer.from(s, "latin1");

// Separators, dots and ordinary bytes around the path would each change a
// result that depended on a byte outside it.
for (const guard of raw("/.x")) for (const [path, ...wants] of cases) wants.forEach((want, op) => {
  const src = raw(path), label = names[op] + " " + JSON.stringify(path) + " guard " + guard;
  mem.fill(guard);
  mem.set(src, SRC);
  const expected = mem.slice();
  expected.set(raw(want), DST);
  const n = lib.call("part", op, base + word(SRC), word(src.length), base + word(DST));
  assert.equal(n, word(want.length), label + " length");
  assert.deepEqual(mem, expected, label);
});
`

// std/path's basename, dirname and extension borrow from their argument and
// need no allocator, so raw path bytes must split alike on both Wasm widths.
func TestWasmPath(t *testing.T) {
	testWasmStdLibrary(t, wasmPathLibrary, wasmPathHost)
}
