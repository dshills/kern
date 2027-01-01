package tests

import "testing"

const wasmMapLibrary = `module lib
import "std/map"

// A fresh host-provided page per call, reclaimed as a unit on return.
struct Bump nocopy { at: usize; end: usize }
impl Allocator for Bump {
    contract { requires "size and align meet the allocator obligations" }
    func alloc(edit self, size: usize, align: usize) -> Result[RawPtr[u8], AllocErr] {
        p := (self.at + align - 1usize) / align * align
        if p > self.end || size > self.end - p { return Err(OutOfMemory) }
        self.at = p + size
        unsafe { return Ok(ptr_from_addr[u8](p)) }
    }
    contract { requires "ptr names a live allocation of this size and alignment" }
    func free(edit self, ptr: RawPtr[u8], size: usize, align: usize) {}
}

extern "C" func reserve(base: usize, n: usize, count: usize) -> u32 {
    m := map.MapIn[u64, u64, Bump].new_in(Bump { at: base, end: base + 65536usize })
    if count == 1usize {
        match m.try_insert(1u64, 42u64) {
            Ok(old) => {}
            Err(e) => return 1u32
        }
    }
    match m.try_reserve(n) {
        Ok(u) => return 2u32
        Err(e) => {}
    }
    if m.len() != count { return 3u32 }
    if count == 1usize && m.get(1u64) != 42u64 { return 4u32 }
    return 0u32
}
`

const wasmMapHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";
const [path, arch] = process.argv.slice(1), word = arch === "wasm64" ? BigInt : Number;
const lib = openLibrary(new WebAssembly.Module(readFileSync(path)),
  {reserve: ["usize", "usize", "usize"]}, arch, {reserve: "u32"});
const base = lib.reserve(65536);
// At 3*2^28 entries the strict load threshold requires 2^31 slots.
// At 2^30 entries even four times the entry count no longer fits wasm32.
for (const boundary of [3 * 2**28, 2**30]) {
  for (const total of [boundary - 1, boundary, boundary + 1]) {
    for (const count of [0, 1]) {
      assert.equal(lib.call("reserve", base, word(total - count), word(count)), 0, {total, count});
    }
  }
}
`

func TestWasmMapReserve(t *testing.T) {
	testWasmStdLibrary(t, wasmMapLibrary, wasmMapHost)
}
