package tests

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The host packs at most sixteen bytes of text into two words, so the
// library needs no allocator and the calls are the same at both widths.
// A step packs its outcome in the top byte (0 end, 1 scalar, 2 malformed),
// then the cursor after the call and the fields of the result.
const wasmUTF8Source = `module text
import "std/utf8"

func step(r: Result[Option[utf8.Scalar], utf8.Malformed], at: usize) -> u64 {
    after := u64(at) << 48u32
    match r {
        Ok(found) => {
            match found {
                Some(c) => return (1u64 << 56u32) | after | (u64(c.code) << 16u32) | (u64(c.lo) << 8u32) | u64(c.hi)
                None => return after
            }
        }
        Err(e) => return (2u64 << 56u32) | after | u64(e.at)
    }
}

extern "C" func next(a: u64, b: u64, n: usize, at: usize) -> u64 {
    text := zero[[16]u8]()
    store_le[u64](text, 0usize, a)
    store_le[u64](text, 8usize, b)
    cur := utf8.Cursor.new(at)
    r := cur.next(text[0usize:n])
    return step(r, cur.at)
}

extern "C" func prev(a: u64, b: u64, n: usize, at: usize) -> u64 {
    text := zero[[16]u8]()
    store_le[u64](text, 0usize, a)
    store_le[u64](text, 8usize, b)
    cur := utf8.Cursor.new(at)
    r := cur.prev(text[0usize:n])
    return step(r, cur.at)
}

extern "C" func count(a: u64, b: u64, n: usize) -> u64 {
    text := zero[[16]u8]()
    store_le[u64](text, 0usize, a)
    store_le[u64](text, 8usize, b)
    match utf8.count(text[0usize:n]) {
        Ok(total) => return (1u64 << 56u32) | u64(total)
        Err(e) => return (2u64 << 56u32) | u64(e.at)
    }
}

extern "C" func offset(a: u64, b: u64, n: usize, index: usize) -> u64 {
    text := zero[[16]u8]()
    store_le[u64](text, 0usize, a)
    store_le[u64](text, 8usize, b)
    match utf8.offset(text[0usize:n], index) {
        Ok(found) => {
            match found {
                Some(at) => return (1u64 << 56u32) | u64(at)
                None => return 0u64
            }
        }
        Err(e) => return (2u64 << 56u32) | u64(e.at)
    }
}
`

const wasmUTF8Host = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
const word = process.argv[2] === "wasm64" ? BigInt : Number;
const mod = new WebAssembly.Module(readFileSync(process.argv[1]));
const load = trap => new WebAssembly.Instance(mod, {env: {kern_trap: trap}}).exports;
const e = load(kind => { throw Error("unexpected trap " + kind); });
const pack = bytes => {
  const v = new DataView(new ArrayBuffer(16));
  bytes.forEach((b, i) => v.setUint8(i, b));
  return [v.getBigUint64(0, true), v.getBigUint64(8, true), word(bytes.length)];
};
const end = at => BigInt(at) << 48n;
const scalar = (after, code, lo, hi) => 1n << 56n | end(after) | BigInt(code) << 16n | BigInt(lo) << 8n | BigInt(hi);
const some = n => 1n << 56n | BigInt(n);
const bad = (at, after = 0) => 2n << 56n | end(after) | BigInt(at);

// One scalar of each encoded length, in both directions.
const text = pack([...new TextEncoder().encode("aé€😀")]);
const scalars = [[0x61, 0, 1], [0xe9, 1, 3], [0x20ac, 3, 6], [0x1f600, 6, 10]];
for (const [code, lo, hi] of scalars) {
  assert.equal(e.next(...text, word(lo)), scalar(hi, code, lo, hi), "next at " + lo);
  assert.equal(e.prev(...text, word(hi)), scalar(lo, code, lo, hi), "prev at " + hi);
}
assert.equal(e.next(...text, word(10)), end(10), "next at the end");
assert.equal(e.prev(...text, word(0)), end(0), "prev at the start");
assert.equal(e.count(...text), some(4), "count");
[0, 1, 3, 6, 10].forEach((at, i) => assert.equal(e.offset(...text, word(i)), some(at), "offset " + i));
assert.equal(e.offset(...text, word(5)), 0n, "offset beyond the end");
assert.equal(e.count(...pack([])), some(0), "empty count");
assert.equal(e.offset(...pack([]), word(0)), some(0), "empty offset");

// An error names its byte and leaves the cursor where it was.
for (const [name, bytes, last] of [
  ["overlong", [0x61, 0xc0, 0x80], 2],
  ["surrogate", [0x61, 0xed, 0xa0, 0x80], 3],
  ["too large", [0x61, 0xf4, 0x90, 0x80, 0x80], 4],
  ["truncated", [0x61, 0xe2, 0x82], 2],
  ["stray", [0x61, 0x80], 1],
]) {
  const s = pack(bytes), n = bytes.length;
  assert.equal(e.next(...s, word(1)), bad(1, 1), name + " next");
  assert.equal(e.prev(...s, word(n)), bad(last, n), name + " prev");
  assert.equal(e.count(...s), bad(1), name + " count");
  assert.equal(e.offset(...s, word(1)), some(1), name + " offset before the error");
  assert.equal(e.offset(...s, word(2)), bad(1), name + " offset");
}

// A cursor beyond the text traps once, in the library.
for (const name of ["next", "prev"]) {
  const traps = [];
  const x = load((...record) => { traps.push(record); });
  assert.throws(() => x[name](...text, word(11)), WebAssembly.RuntimeError, name + " beyond the end");
  assert.equal(traps.length, 1, name + " trap count");
  const data = new Uint8Array(x.memory.buffer), file = Number(traps[0][3]);
  const path = new TextDecoder().decode(data.subarray(file, data.indexOf(0, file)));
  assert.ok(path.endsWith("std/utf8.kern"), name + " trapped in " + path);
}
`

// std/utf8 allocates nothing and must stay usable where there is no hosted
// runtime, including its check for a cursor beyond the end of the text.
func TestSelfhostWasmUTF8(t *testing.T) {
	for _, arch := range []string{"wasm32", "wasm64"} {
		t.Run(arch, func(t *testing.T) { testWasmUTF8(t, arch) })
	}
}

func testWasmUTF8(t *testing.T, arch string) {
	targets, err := exec.CommandContext(t.Context(), "clang", "--print-targets").Output()
	_, ld := exec.LookPath("wasm-ld")
	if err != nil || !bytes.Contains(targets, []byte(arch)) || ld != nil {
		if os.Getenv("KERN_REQUIRE_"+strings.ToUpper(arch)) == "1" {
			t.Fatalf("missing %s Clang or wasm-ld", arch)
		}
		t.Skipf("requires %s Clang and wasm-ld", arch)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "text.kern"), []byte(wasmUTF8Source), 0600); err != nil {
		t.Fatal(err)
	}
	node, err := exec.LookPath("node")
	engine := err == nil
	if engine && arch == "wasm64" {
		// The library uses no JavaScript memory API, so accepting a module
		// with a 64-bit memory is enough.
		const probe = `process.exit(WebAssembly.validate(Uint8Array.of(0,97,115,109,1,0,0,0,5,3,1,4,1)) ? 0 : 1)`
		engine = exec.CommandContext(t.Context(), node, "-e", probe).Run() == nil
	}
	for _, opt := range []string{"debug", "release"} {
		module := filepath.Join(dir, opt+".wasm")
		sourceCommand(t, dir, nil, 0, "build", "--target="+arch, "--opt="+opt, "-o", module, "text.kern")
		if !engine {
			t.Logf("%s %s: built but not run, no engine", arch, opt)
			continue
		}
		if out, err := exec.CommandContext(t.Context(), node, "--input-type=module", "-e", wasmUTF8Host, module, arch).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", opt, err, out)
		}
	}
}
