package tests

import (
	"strings"
	"testing"
)

// Thin extern "C" wrapper exercises std/io.write_to over a non-allocating
// in-memory Writer across wasm32 and wasm64. Every parameter and buffer
// crosses the Wasm boundary dynamically so release builds cannot fold work.
//
// fault: 0=none, 1=Ok(0), 2=Ok(len+1), 3=Ok(bad_count),
// 4=NotFound, 5=Permission, 6=Exists, 7=Other(err_code).
// stats[8]: [first_tag, first_code, first_written, retry_tag, retry_code,
// final_written, calls, flushes].
// tag: 0=Ok, 1=NotFound, 2=Permission, 3=Exists, 4=Other.
const wasmIOLibrary = `module lib
import "std/io"

struct Mem {
    got: [64]u8
    written: usize
    step: usize
    bad_call: u32
    fault: u32
    bad_count: usize
    err_code: i32
    calls: u32
    flushes: u32
}

impl io.Writer for Mem {
    func write(edit self, data: view[]u8) -> Result[usize, io.IoErr] {
        self.calls = self.calls + 1u32
        if self.calls == self.bad_call {
            if self.fault == 1u32 { return Ok(0usize) }
            if self.fault == 2u32 { return Ok(len(data) + 1usize) }
            if self.fault == 3u32 { return Ok(self.bad_count) }
            if self.fault == 4u32 { return Err(io.IoErr.NotFound) }
            if self.fault == 5u32 { return Err(io.IoErr.Permission) }
            if self.fault == 6u32 { return Err(io.IoErr.Exists) }
            if self.fault == 7u32 { return Err(io.IoErr.Other(self.err_code)) }
        }
        var n: usize = len(data)
        if n > self.step { n = self.step }
        if self.written + n > 64usize { return Err(io.IoErr.Other(28i32)) }
        for i in 0usize..n { self.got[self.written + i] = data[i] }
        self.written = self.written + n
        return Ok(n)
    }
    func flush(edit self) -> Result[(), io.IoErr] {
        self.flushes = self.flushes + 1u32
        return Ok(())
    }
}

func record_res(r: own Result[(), io.IoErr], stats: edit[]i32, base: usize) {
    match r {
        Ok(u) => { stats[base] = 0i32; stats[base + 1usize] = 0i32 }
        Err(e) => match e {
            NotFound => { stats[base] = 1i32; stats[base + 1usize] = 0i32 }
            Permission => { stats[base] = 2i32; stats[base + 1usize] = 0i32 }
            Exists => { stats[base] = 3i32; stats[base + 1usize] = 0i32 }
            Other(code) => { stats[base] = 4i32; stats[base + 1usize] = code }
        }
    }
}

contract { requires "src, out and stats are valid, disjoint, and stats is 4-byte aligned with 8 i32 slots" }
func run_write(
    src_ptr: RawPtr[u8], src_len: usize,
    out_ptr: RawPtr[u8], out_cap: usize,
    stats_ptr: RawPtr[i32],
    step: usize, bad_call: u32, fault: u32, bad_count: usize, err_code: i32, retry: u32,
) {
    var m: Mem = Mem {
        got: zero(), written: 0usize, step: step,
        bad_call: bad_call, fault: fault, bad_count: bad_count, err_code: err_code,
        calls: 0u32, flushes: 0u32,
    }
    var first_res: Result[(), io.IoErr] = Ok(())
    var retry_res: Result[(), io.IoErr] = Ok(())
    var first_written: usize = 0usize
    unsafe {
        with src := ptr_view_seq(src_ptr, src_len) {
            first_res = io.write_to(m, src)
            first_written = m.written
            if retry != 0u32 {
                retry_res = io.write_to(m, src[first_written : len(src)])
            }
        }
        with dst := ptr_edit_seq(out_ptr, out_cap) {
            var copy_n: usize = m.written
            if copy_n > len(dst) { copy_n = len(dst) }
            for i in 0usize..copy_n { dst[i] = m.got[i] }
        }
        with stats := ptr_edit_seq(stats_ptr, 8usize) {
            record_res(first_res, stats, 0usize)
            stats[2usize] = truncate[i32](first_written)
            record_res(retry_res, stats, 3usize)
            stats[5usize] = truncate[i32](m.written)
            stats[6usize] = truncate[i32](m.calls)
            stats[7usize] = truncate[i32](m.flushes)
        }
    }
}

extern "C" func write_case(
    src_ptr: RawPtr[u8], src_len: usize,
    out_ptr: RawPtr[u8], out_cap: usize,
    stats_ptr: RawPtr[i32],
    step: usize, bad_call: u32, fault: u32, bad_count: usize, err_code: i32, retry: u32,
) {
    run_write(src_ptr, src_len, out_ptr, out_cap, stats_ptr, step, bad_call, fault, bad_count, err_code, retry)
}
`

const wasmIOHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";

const [path, arch] = process.argv.slice(1);
const wide = arch === "wasm64", word = wide ? BigInt : Number;
const lib = openLibrary(new WebAssembly.Module(readFileSync(path)), {
  write_case: ["usize", "usize", "usize", "usize", "usize", "usize", "u32", "u32", "usize", "i32", "u32"],
}, arch, {write_case: null});

const base = lib.reserve(1024);
const srcOff = 1, outOff = 128, statsOff = 256; // unaligned src, 4-byte aligned stats
const enc = new TextEncoder(), dec = new TextDecoder();
const TAG = {Ok: 0, NotFound: 1, Permission: 2, Exists: 3, Other: 4};
const FAULT = {None: 0, Zero: 1, PlusOne: 2, Count: 3, NotFound: 4, Permission: 5, Exists: 6, Other: 7};
const maxUsize = wide ? (1n << 64n) - 1n : 0xffffffff;

function run(text, {step = 64, badCall = 0, fault = 0, badCount = 0, errCode = 0, retry = 0} = {}) {
  const bytes = enc.encode(text);
  const mem = lib.view(base, 512);
  mem.fill(0xa5);
  mem.set(bytes, srcOff);
  lib.call(
    "write_case",
    base + word(srcOff), word(bytes.length),
    base + word(outOff), word(64),
    base + word(statsOff),
    word(step), badCall, fault, word(badCount), errCode, retry,
  );
  const view = lib.view(base, 512);
  const dv = new DataView(view.buffer, view.byteOffset + statsOff, 32);
  const s = Array.from({length: 8}, (_, i) => dv.getInt32(i * 4, true));
  const finalWritten = s[5];
  // Guard bytes immediately past finalWritten stay untouched.
  for (let i = finalWritten; i < 64; ++i) assert.equal(view[outOff + i], 0xa5);
  return {
    tag: s[0], code: s[1], firstWritten: s[2],
    retryTag: s[3], retryCode: s[4],
    written: finalWritten, calls: s[6], flushes: s[7],
    text: dec.decode(view.subarray(outOff, outOff + finalWritten)),
  };
}

// Empty input succeeds without invoking write, even if call 1 would fault.
for (const fault of [FAULT.Zero, FAULT.PlusOne, FAULT.NotFound, FAULT.Other]) {
  const r = run("", {step: 2, badCall: 1, fault, errCode: 77});
  assert.deepEqual(r, {tag: TAG.Ok, code: 0, firstWritten: 0, retryTag: TAG.Ok, retryCode: 0, written: 0, calls: 0, flushes: 0, text: ""});
}

// Short writes: step 1, 2, 3, exact length, and larger than input.
for (const [text, step, calls] of [["abcdef", 1, 6], ["abcdef", 2, 3], ["abcdefg", 3, 3], ["abcdef", 6, 1], ["abcdef", 16, 1]]) {
  const r = run(text, {step});
  assert.deepEqual(r, {tag: TAG.Ok, code: 0, firstWritten: text.length, retryTag: TAG.Ok, retryCode: 0, written: text.length, calls, flushes: 0, text});
}

// Zero progress: on call 1 and after partial writes, returns Other(0).
assert.deepEqual(run("abcdef", {step: 2, badCall: 1, fault: FAULT.Zero}),
  {tag: TAG.Other, code: 0, firstWritten: 0, retryTag: TAG.Ok, retryCode: 0, written: 0, calls: 1, flushes: 0, text: ""});
assert.deepEqual(run("abcdef", {step: 2, badCall: 2, fault: FAULT.Zero, retry: 1}),
  {tag: TAG.Other, code: 0, firstWritten: 2, retryTag: TAG.Ok, retryCode: 0, written: 6, calls: 4, flushes: 0, text: "abcdef"});

// Oversized counts: len+1 (including call 2 where remaining+1=5 <= original len 6),
// width max, sign bit, and (on wasm64) >2^32 with small low 32 bits.
const bigCounts = wide ? [maxUsize, 1n << 63n, (1n << 32n) + 1n, 1n << 32n] : [maxUsize, 0x80000000];
assert.deepEqual(run("abcdef", {step: 2, badCall: 1, fault: FAULT.PlusOne}),
  {tag: TAG.Other, code: 0, firstWritten: 0, retryTag: TAG.Ok, retryCode: 0, written: 0, calls: 1, flushes: 0, text: ""});
assert.deepEqual(run("abcdef", {step: 2, badCall: 2, fault: FAULT.PlusOne, retry: 1}),
  {tag: TAG.Other, code: 0, firstWritten: 2, retryTag: TAG.Ok, retryCode: 0, written: 6, calls: 4, flushes: 0, text: "abcdef"});
for (const badCount of bigCounts) {
  assert.deepEqual(run("abcdef", {step: 2, badCall: 2, fault: FAULT.Count, badCount, retry: 1}),
    {tag: TAG.Other, code: 0, firstWritten: 2, retryTag: TAG.Ok, retryCode: 0, written: 6, calls: 4, flushes: 0, text: "abcdef"});
}

// Own writer errors pass through unchanged (distinct from Other(0)), and
// retrying after partial progress completes the remaining suffix cleanly.
for (const [fault, errCode, tag, code] of [
  [FAULT.NotFound, 0, TAG.NotFound, 0],
  [FAULT.Permission, 0, TAG.Permission, 0],
  [FAULT.Exists, 0, TAG.Exists, 0],
  [FAULT.Other, 77, TAG.Other, 77],
  [FAULT.Other, -13, TAG.Other, -13],
  [FAULT.Other, 2147483647, TAG.Other, 2147483647],
  [FAULT.Other, -2147483648, TAG.Other, -2147483648],
  [FAULT.Other, 0, TAG.Other, 0],
]) {
  assert.deepEqual(run("abcdef", {step: 2, badCall: 1, fault, errCode}),
    {tag, code, firstWritten: 0, retryTag: TAG.Ok, retryCode: 0, written: 0, calls: 1, flushes: 0, text: ""});
  assert.deepEqual(run("abcdef", {step: 2, badCall: 3, fault, errCode, retry: 1}),
    {tag, code, firstWritten: 4, retryTag: TAG.Ok, retryCode: 0, written: 6, calls: 4, flushes: 0, text: "abcdef"});
}
`

func TestWasmIO(t *testing.T) {
	testWasmStdLibrary(t, wasmIOLibrary, wasmIOHost)
}

// BufWriter owns a Vec[u8] and therefore requires kern_sysalloc_* (unavailable
// on Wasm libraries under Rule 6.11), while no longer requiring any hosted I/O
// symbol such as kern_io_err_code.
func TestWasmIOBufWriterUnavailable(t *testing.T) {
	const src = `module lib
import "std/io"

struct Sink { n: usize }
impl io.Writer for Sink {
    func write(edit self, data: view[]u8) -> Result[usize, io.IoErr] {
        self.n = self.n + len(data)
        return Ok(len(data))
    }
    func flush(edit self) -> Result[(), io.IoErr] { return Ok(()) }
}

extern "C" func buffered() -> usize {
    w := io.BufWriter[Sink].with_capacity(Sink { n: 0usize }, 8usize)
    discard := w.write("abc")
    held := w.buffered()
    flushed := w.flush()
    inner := w.into_inner()
    d := io.BufWriter[Sink].with_capacity(Sink { n: 0usize }, 4usize)
    discard2 := d.write("xy")
    return held
}
`
	for _, arch := range []string{"wasm32", "wasm64"} {
		t.Run(arch, func(t *testing.T) {
			t.Parallel()
			_, write, run := selfhostJSONProject(t)
			write("lib.kern", src)
			write("kern.mod", `{"entry":"lib.kern","target":"`+arch+`"}`)
			ds := run(2, new(any), "check")
			if len(ds) == 0 {
				t.Fatalf("%s: expected WASM_UNAVAILABLE for BufWriter", arch)
			}
			for _, d := range ds {
				if d.Code != "WASM_UNAVAILABLE" || d.File != "lib.kern" {
					t.Fatalf("%s: expected WASM_UNAVAILABLE in lib.kern, got %+v", arch, ds)
				}
				// Unavailable symbols are sorted alphabetically, so a kern_sysalloc*
				// prefix guarantees no hosted kern_io_* symbol is required either.
				if !strings.HasPrefix(d.Message, "operation requires kern_sysalloc") {
					t.Fatalf("%s: expected only kern_sysalloc unavailability, got %+v", arch, ds)
				}
			}
		})
	}
}
