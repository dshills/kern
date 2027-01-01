package tests

import "testing"

// Patterns and paths are chosen by Node, so release builds cannot fold
// std/glob away. Statuses 0 and 1 are a valid pattern's answer; the others are
// the cases of glob.Error, with the index in meta.
const wasmGlobLibrary = `module lib
import "std/glob"

func failed(e: glob.Error, meta: edit[]usize) -> u32 {
    match e {
        TrailingEscape(at) => { meta[0usize] = at; return 2u32 }
        UnclosedClass(at) => { meta[0usize] = at; return 3u32 }
        ReversedRange(at) => { meta[0usize] = at; return 4u32 }
        NamedClass(at) => { meta[0usize] = at; return 5u32 }
    }
}

func check(pattern: view[]u8, meta: edit[]usize) -> u32 {
    match glob.check(pattern) {
        Ok(u) => return 1u32
        Err(e) => return failed(e, meta)
    }
}

func matches(pattern: view[]u8, path: view[]u8, meta: edit[]usize) -> u32 {
    match glob.matches(pattern, path) {
        Ok(hit) => { if hit { return 1u32 } return 0u32 }
        Err(e) => return failed(e, meta)
    }
}

contract { requires "pattern addresses n readable bytes, path m readable bytes and meta one writable usize; meta is disjoint from both" }
func run_raw(op: u32, pattern: RawPtr[u8], n: usize, path: RawPtr[u8], m: usize, meta: RawPtr[usize]) -> u32 {
    unsafe {
        with p := ptr_view_seq(pattern, n) {
            with s := ptr_view_seq(path, m) {
                with o := ptr_edit_seq(meta, 1usize) {
                    if op == 0u32 { return check(p, o) }
                    return matches(p, s, o)
                }
            }
        }
    }
}

extern "C" func run(op: u32, pattern: RawPtr[u8], n: usize, path: RawPtr[u8], m: usize, meta: RawPtr[usize]) -> u32 {
    return run_raw(op, pattern, n, path, m, meta)
}
`

const wasmGlobHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";

const [module, arch] = process.argv.slice(1), word = arch === "wasm64" ? BigInt : Number;
const lib = openLibrary(new WebAssembly.Module(readFileSync(module)), {
  run: ["u32", "usize", "usize", "usize", "usize", "usize"],
}, arch, {run: "u32"});
const META = 0, PATTERN = 33, PATH = 385, SIZE = 640; // both texts unaligned
const base = lib.reserve(SIZE), mem = lib.view(base, SIZE), at = n => base + word(n);
const raw = s => Buffer.from(s, "latin1"); // each character is one raw byte
const CHECK = 0, MATCHES = 1, width = arch === "wasm64" ? 8 : 4;
const ESCAPE = 2, UNCLOSED = 3, REVERSED = 4, NAMED = 5;

// The guard continues both texts, so reading past an end would change a
// result. All of memory is compared: only an error writes, and only its index.
function expect(op, pattern, path, status, index = null) {
  const p = raw(pattern), s = raw(path);
  assert.ok(PATTERN + p.length < PATH && PATH + s.length < SIZE);
  for (const guard of raw("/*]a")) {
    const label = [op, pattern, path, guard].map(x => JSON.stringify(x)).join(" ");
    mem.fill(guard);
    mem.set(p, PATTERN);
    mem.set(s, PATH);
    const want = mem.slice();
    if (index !== null) {
      const view = new DataView(want.buffer, want.byteOffset, width);
      if (width === 8) view.setBigUint64(META, BigInt(index), true);
      else view.setUint32(META, index, true);
    }
    assert.equal(lib.call("run", op, at(PATTERN), word(p.length), at(PATH), word(s.length), at(META)), status, label);
    assert.deepEqual(mem, want, label);
  }
}

function glob(pattern, yes, no) {
  expect(CHECK, pattern, "", 1);
  for (const path of yes) expect(MATCHES, pattern, path, 1);
  for (const path of no) expect(MATCHES, pattern, path, 0);
}

// Separators: components are matched one to one and never tidied.
glob("", [""], ["a", "/"]);
glob("*", ["a", ".git", "\x00\xff"], ["", "/", "a/", "/a", "a/b"]);
glob("a/?", ["a/b", "a/\xff"], ["a", "a/", "a/bc", "a//", "a/b/"]);
glob("a/*/b", ["a//b", "a/x/b"], ["a/b", "a/x/y/b"]);
glob("/a/", ["/a/"], ["a", "/a", "a/", "//a/"]);
glob("*a*b", ["ab", "aab", "xaybzb"], ["ba", "aba", "a/b"]);

// Globstars take whole components; other runs of stars stay in one.
glob("**", ["", "/", "a", "a//b/"], []);
glob("**/**", ["", "a", "a/b/c"], []);
glob("**/a", ["a", "/a", "x/y/a", "a/a"], ["", "xa", "a/", "a/b"]);
glob("a/**", ["a", "a/", "a/x/y"], ["", "ab", "x/a"]);
glob("a**", ["a", "abc"], ["a/b", "ba"]);
glob("***", ["a"], ["", "a/b"]);
glob("a/**/b/**/c", ["a/b/c", "a/b/b/c", "a/x/b/y/z/c", "a/c/b/c/c"], ["a/c", "a/c/b", "a/b/xc", "b/a/b/c"]);
glob("**/a/*/**/b?/**", ["a/x/b1", "q/a/a/x/b1/r/s", "a/b1/b2"], ["a/b1", "a/x/b", "x/b1/a"]);
const many = "**/a/".repeat(12) + "**/b";
glob(many, ["a/".repeat(60) + "b", "a/".repeat(12) + "x/b"], ["a/".repeat(60) + "c", "a/".repeat(11) + "b"]);

// Every byte value against literals, escapes and classes. "/" is never one.
const lowerOrUnderscore = c => /^[a-z_]$/.test(c);
for (const [pattern, has] of [
  ["?", () => true],
  ["[a-z_]", lowerOrUnderscore],
  ["[!a-z_]", c => !lowerOrUnderscore(c)],
  ["[^a-z_]", c => !lowerOrUnderscore(c)],
  ["[]-]", c => c === "]" || c === "-"],
  ["[!]]", c => c !== "]"],
  ["[a-c-e]", c => "abc-e".includes(c)],
  ["[\\]\\--0]", c => "]-.0".includes(c)],
  ["[\x80-\xff]", c => c >= "\x80"],
  ["[\x00-\xff]", () => true],
  ["\\*", c => c === "*"],
  ["]", c => c === "]"],
  ["\xc3", c => c === "\xc3"],
]) {
  expect(CHECK, pattern, "", 1);
  for (let b = 0; b < 256; ++b) {
    const c = String.fromCharCode(b);
    expect(MATCHES, pattern, c, c !== "/" && has(c) ? 1 : 0);
  }
}
glob("**/[!.]*.[ch]", ["a.c", "src/x/b.h"], [".c", "src/.a.c", "a.cc", "a.c/b"]);

// The first error is reported with its index, whatever the path and even
// where matching would have stopped before reaching it.
for (const [pattern, status, index] of [
  ["\\", ESCAPE, 0], ["ab\\", ESCAPE, 2], ["a\\/b", ESCAPE, 1], ["\\\\\\", ESCAPE, 2],
  ["[\\/]", ESCAPE, 1], ["[a-\\", ESCAPE, 3],
  ["a".repeat(257) + "[", UNCLOSED, 257], ["[z-a", REVERSED, 1],
  ["[", UNCLOSED, 0], ["a[]", UNCLOSED, 1], ["[!]", UNCLOSED, 0], ["[a-", UNCLOSED, 0],
  ["x/[a/b]", UNCLOSED, 2], ["[a-/]", UNCLOSED, 0], ["[\\]", UNCLOSED, 0],
  ["x[b-a]", REVERSED, 2], ["**/x/**/[z_-Z]", REVERSED, 10], ["[\xff-\x80]", REVERSED, 1], ["[b-a]\\", REVERSED, 1],
  ["[[:alpha:]]", NAMED, 1], ["[a[.b.]]", NAMED, 2], ["[a-[=b=]]", NAMED, 3],
]) {
  expect(CHECK, pattern, "", status, index);
  for (const path of ["", "x/a", "zzz"]) expect(MATCHES, pattern, path, status, index);
}
`

// std/glob walks raw bytes by index and allocates nothing, so matching and
// the indices of malformed patterns must agree on both Wasm widths.
func TestWasmGlob(t *testing.T) {
	testWasmStdLibrary(t, wasmGlobLibrary, wasmGlobHost)
}
