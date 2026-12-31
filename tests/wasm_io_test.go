package tests

import (
	"strings"
	"testing"
)

// Thin extern "C" wrappers exercise std/io.write_to, std/io.FixedWriter and
// std/io.FixedReader over a non-allocating in-memory Writer and Reader across
// wasm32 and wasm64. Every parameter and buffer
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

// put writes data[off:] in pieces of at most chunk bytes. After a failure
// data[off:] is what the buffer did not take. A write that goes straight to
// the writer returns its count, so taking nothing is refused here, as in
// io.write_to.
func put(b: edit[io.FixedWriter], storage: edit[]u8, m: edit[Mem], data: view[]u8, chunk: usize, off: edit[usize]) -> Result[(), io.IoErr] {
    while off < len(data) {
        var n: usize = len(data) - off
        if n > chunk { n = chunk }
        took := b.write(storage, m, data[off : off + n])?
        if took == 0usize { return Err(io.IoErr.Other(0i32)) }
        off = off + took
    }
    return Ok(())
}

// run_fixed writes src through a FixedWriter over the caller's storage and
// flushes it. With retry it then writes what was not taken and flushes again.
// src is copied first, so that storage is the only raw borrow held.
// stats[19]: [tag, code, buffered, written] after each of the four steps,
// then [taken by the first step, calls, flushes].
contract { requires "src holds at most 64 bytes, out has 64 bytes, and src, storage, out and stats are valid and disjoint, with stats 4-byte aligned for 19 i32 slots" }
func run_fixed(
    src_ptr: RawPtr[u8], src_len: usize,
    storage_ptr: RawPtr[u8], storage_len: usize,
    out_ptr: RawPtr[u8], stats_ptr: RawPtr[i32],
    chunk: usize, step: usize, bad_call: u32, fault: u32, bad_count: usize, retry: u32,
) {
    var m: Mem = Mem {
        got: zero(), written: 0usize, step: step,
        bad_call: bad_call, fault: fault, bad_count: bad_count, err_code: 77i32,
        calls: 0u32, flushes: 0u32,
    }
    var data: [64]u8 = zero()
    var stats: [19]i32 = zero()
    var off: usize = 0usize
    unsafe {
        with src := ptr_view_seq(src_ptr, src_len) {
            for i in 0usize..len(src) { data[i] = src[i] }
        }
        with storage := ptr_edit_seq(storage_ptr, storage_len) {
            b := io.FixedWriter.new(storage)
            var steps: usize = 2usize
            if retry != 0u32 { steps = 4usize }
            for i in 0usize..steps {
                var res: Result[(), io.IoErr] = Ok(())
                if i % 2usize == 0usize {
                    res = put(b, storage, m, data[0usize : src_len], chunk, off)
                } else {
                    res = b.flush(storage, m)
                }
                record_res(res, stats, i * 4usize)
                stats[i * 4usize + 2usize] = truncate[i32](b.buffered())
                stats[i * 4usize + 3usize] = truncate[i32](m.written)
                if i == 0usize { stats[16usize] = truncate[i32](off) }
            }
        }
        stats[17usize] = truncate[i32](m.calls)
        stats[18usize] = truncate[i32](m.flushes)
        with got := ptr_edit_seq(out_ptr, 64usize) {
            for i in 0usize..m.written { got[i] = m.got[i] }
        }
        with dst := ptr_edit_seq(stats_ptr, 19usize) {
            for i in 0usize..19usize { dst[i] = stats[i] }
        }
    }
}

extern "C" func fixed_case(
    src_ptr: RawPtr[u8], src_len: usize,
    storage_ptr: RawPtr[u8], storage_len: usize,
    out_ptr: RawPtr[u8], stats_ptr: RawPtr[i32],
    chunk: usize, step: usize, bad_call: u32, fault: u32, bad_count: usize, retry: u32,
) {
    run_fixed(src_ptr, src_len, storage_ptr, storage_len, out_ptr, stats_ptr, chunk, step, bad_call, fault, bad_count, retry)
}

// Src reads data[pos:size] at most step bytes at a time. Its faults are Mem's;
// a faulty call consumes nothing but first overwrites the room it was given.
struct Src {
    data: [64]u8
    size: usize
    pos: usize
    step: usize
    bad_call: u32
    fault: u32
    bad_count: usize
    calls: u32
    asked: usize
}

impl io.Reader for Src {
    func read(edit self, buf: edit[]u8) -> Result[usize, io.IoErr] {
        self.calls = self.calls + 1u32
        self.asked = len(buf)
        if self.calls == self.bad_call {
            for i in 0usize..len(buf) { buf[i] = 33u8 }
            if self.fault == 2u32 { return Ok(len(buf) + 1usize) }
            if self.fault == 3u32 { return Ok(self.bad_count) }
            if self.fault == 5u32 { return Err(io.IoErr.Permission) }
            return Err(io.IoErr.Other(77i32))
        }
        var n: usize = self.size - self.pos
        if n > self.step { n = self.step }
        if n > len(buf) { n = len(buf) }
        for i in 0usize..n { buf[i] = self.data[self.pos + i] }
        self.pos = self.pos + n
        return Ok(n)
    }
}

// run_reads makes one FixedReader over storage[0:size] and one read per op.
// An op is [bytes wanted, storage length passed]. Bytes read are joined in out.
// stats has 6 slots per op: [tag, code, count, buffered, calls, last asked].
contract { requires "src holds at most 64 bytes, storage and out have 64 bytes, ops has 2 * op_count u32 slots, stats has 6 * op_count i32 slots, op_count is at most 8, and all are valid, disjoint and aligned" }
func run_reads(
    src_ptr: RawPtr[u8], src_len: usize,
    storage_ptr: RawPtr[u8], size: usize,
    ops_ptr: RawPtr[u32], op_count: usize,
    out_ptr: RawPtr[u8], stats_ptr: RawPtr[i32],
    step: usize, bad_call: u32, fault: u32, bad_count: usize,
) {
    var r: Src = Src {
        data: zero(), size: src_len, pos: 0usize, step: step,
        bad_call: bad_call, fault: fault, bad_count: bad_count,
        calls: 0u32, asked: 0usize,
    }
    var ops: [16]u32 = zero()
    var stats: [48]i32 = zero()
    var got: [64]u8 = zero()
    var off: usize = 0usize
    unsafe {
        with src := ptr_view_seq(src_ptr, src_len) {
            for i in 0usize..len(src) { r.data[i] = src[i] }
        }
        with src := ptr_view_seq(ops_ptr, op_count * 2usize) {
            for i in 0usize..len(src) { ops[i] = src[i] }
        }
        with storage := ptr_edit_seq(storage_ptr, 64usize) {
            b := io.FixedReader.new(storage[0usize : size])
            for i in 0usize..op_count {
                want := truncate[usize](ops[i * 2usize])
                used := truncate[usize](ops[i * 2usize + 1usize])
                base := i * 6usize
                match b.read(storage[0usize : used], r, got[off : off + want]) {
                    Ok(n) => {
                        stats[base + 2usize] = truncate[i32](n)
                        off = off + n
                    }
                    Err(e) => { record_res(Err(e), stats, base) }
                }
                stats[base + 3usize] = truncate[i32](b.buffered())
                stats[base + 4usize] = truncate[i32](r.calls)
                stats[base + 5usize] = truncate[i32](r.asked)
            }
        }
        with dst := ptr_edit_seq(out_ptr, 64usize) {
            for i in 0usize..off { dst[i] = got[i] }
        }
        with dst := ptr_edit_seq(stats_ptr, op_count * 6usize) {
            for i in 0usize..len(dst) { dst[i] = stats[i] }
        }
    }
}

extern "C" func read_case(
    src_ptr: RawPtr[u8], src_len: usize,
    storage_ptr: RawPtr[u8], size: usize,
    ops_ptr: RawPtr[u32], op_count: usize,
    out_ptr: RawPtr[u8], stats_ptr: RawPtr[i32],
    step: usize, bad_call: u32, fault: u32, bad_count: usize,
) {
    run_reads(src_ptr, src_len, storage_ptr, size, ops_ptr, op_count, out_ptr, stats_ptr, step, bad_call, fault, bad_count)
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
  fixed_case: ["usize", "usize", "usize", "usize", "usize", "usize", "usize", "usize", "u32", "u32", "usize", "u32"],
  read_case: ["usize", "usize", "usize", "usize", "usize", "usize", "usize", "usize", "usize", "u32", "u32", "usize"],
}, arch, {write_case: null, fixed_case: null, read_case: null});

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

// FixedWriter keeps its waiting bytes in the first cap bytes of host memory
// at storageOff; the bytes around them must stay 0xa5.
const storageOff = 385; // unaligned
function fixed(text, {cap, chunk = 64, step = 64, badCall = 0, fault = 0, badCount = 0, retry = 0}) {
  const bytes = enc.encode(text);
  const mem = lib.view(base, 512);
  mem.fill(0xa5);
  mem.set(bytes, srcOff);
  lib.call(
    "fixed_case",
    base + word(srcOff), word(bytes.length),
    base + word(storageOff), word(cap),
    base + word(outOff), base + word(statsOff),
    word(chunk), word(step), badCall, fault, word(badCount), retry,
  );
  const view = lib.view(base, 512);
  const dv = new DataView(view.buffer, view.byteOffset + statsOff, 76);
  const s = Array.from({length: 19}, (_, i) => dv.getInt32(i * 4, true));
  const steps = [0, 4, 8, 12].slice(0, retry ? 4 : 2).map(i => s.slice(i, i + 4));
  const [, , buffered, written] = steps.at(-1);
  assert.equal(view[storageOff - 1], 0xa5);
  for (let i = storageOff + cap; i < 512; ++i) assert.equal(view[i], 0xa5);
  for (let i = written; i < 64; ++i) assert.equal(view[outOff + i], 0xa5);
  return {
    steps, taken: s[16], calls: s[17], flushes: s[18],
    waiting: dec.decode(view.subarray(storageOff, storageOff + buffered)),
    text: dec.decode(view.subarray(outOff, outOff + written)),
  };
}

// Pieces of 3 bytes through 4 bytes of storage: one spill, then the flush.
assert.deepEqual(fixed("abcdefg", {cap: 4, chunk: 3, step: 2}),
  {steps: [[TAG.Ok, 0, 4, 3], [TAG.Ok, 0, 0, 7]], taken: 7, calls: 4, flushes: 1, waiting: "", text: "abcdefg"});

for (const [fault, badCount, tag, code] of [
  [FAULT.Zero, 0, TAG.Other, 0],
  [FAULT.PlusOne, 0, TAG.Other, 0],
  ...bigCounts.map(n => [FAULT.Count, n, TAG.Other, 0]),
  [FAULT.Permission, 0, TAG.Permission, 0],
  [FAULT.Other, 0, TAG.Other, 77],
]) {
  const bad = {step: 2, badCall: 2, fault, badCount};
  // A flush that fails after two bytes moves the rest to the front of the
  // storage and does not flush the writer; the next flush finishes the job.
  assert.deepEqual(fixed("abcde", {cap: 8, ...bad}),
    {steps: [[TAG.Ok, 0, 5, 0], [tag, code, 3, 2]], taken: 5, calls: 2, flushes: 0, waiting: "cde", text: "ab"});
  assert.deepEqual(fixed("abcde", {cap: 8, ...bad, retry: 1}),
    {steps: [[TAG.Ok, 0, 5, 0], [tag, code, 3, 2], [TAG.Ok, 0, 3, 2], [TAG.Ok, 0, 0, 5]],
     taken: 5, calls: 4, flushes: 1, waiting: "", text: "abcde"});
  // A write whose spill fails takes none of its own bytes, so it can be retried.
  assert.deepEqual(fixed("abcdefgh", {cap: 6, chunk: 4, ...bad, retry: 1}),
    {steps: [[tag, code, 2, 2], [TAG.Ok, 0, 0, 4], [TAG.Ok, 0, 4, 4], [TAG.Ok, 0, 0, 8]],
     taken: 4, calls: 5, flushes: 2, waiting: "", text: "abcdefgh"});
  // Without storage each write goes straight to the writer and nothing waits.
  assert.deepEqual(fixed("abcde", {cap: 0, ...bad, retry: 1}),
    {steps: [[tag, code, 0, 2], [TAG.Ok, 0, 0, 2], [TAG.Ok, 0, 0, 5], [TAG.Ok, 0, 0, 5]],
     taken: 2, calls: 4, flushes: 2, waiting: "", text: "abcde"});
}
assert.deepEqual(fixed("", {cap: 0, badCall: 1, fault: FAULT.Zero}),
  {steps: [[TAG.Ok, 0, 0, 0], [TAG.Ok, 0, 0, 0]], taken: 0, calls: 0, flushes: 1, waiting: "", text: ""});

// reads runs one FixedReader of size bytes. An op is a byte count to ask for,
// or [count, storage length] to pass storage of another length than new had.
// Each step is [tag, code, count, buffered, reader calls, last room offered].
const opsOff = 448, readStorageOff = 577; // unaligned storage
function reads(text, size, ops, {step = 64, badCall = 0, fault = 0, badCount = 0} = {}) {
  const bytes = enc.encode(text);
  const mem = lib.view(base, 1024);
  mem.fill(0xa5);
  mem.set(bytes, srcOff);
  const opView = new DataView(mem.buffer, mem.byteOffset + opsOff, ops.length * 8);
  ops.forEach((op, i) => {
    const [want, used] = Array.isArray(op) ? op : [op, size];
    opView.setUint32(i * 8, want, true);
    opView.setUint32(i * 8 + 4, used, true);
  });
  lib.call(
    "read_case",
    base + word(srcOff), word(bytes.length),
    base + word(readStorageOff), word(size),
    base + word(opsOff), word(ops.length),
    base + word(outOff), base + word(statsOff),
    word(step), badCall, fault, word(badCount),
  );
  const view = lib.view(base, 1024);
  const dv = new DataView(view.buffer, view.byteOffset + statsOff, ops.length * 24);
  const steps = ops.map((_, i) => Array.from({length: 6}, (_, j) => dv.getInt32(i * 24 + j * 4, true)));
  const total = steps.reduce((n, s) => n + s[2], 0);
  assert.equal(view[readStorageOff - 1], 0xa5);
  for (let i = readStorageOff + size; i < 1024; ++i) assert.equal(view[i], 0xa5);
  for (let i = total; i < 64; ++i) assert.equal(view[outOff + i], 0xa5);
  return {
    steps,
    storage: String.fromCharCode(...view.subarray(readStorageOff, readStorageOff + size)),
    text: dec.decode(view.subarray(outOff, outOff + total)),
  };
}
const untouched = n => String.fromCharCode(0xa5).repeat(n);

// Read ahead: a refill offers the whole storage, and the bytes left over are
// served without the reader, even when fewer than wanted. An empty buf never
// reaches the reader; the end does, each time.
assert.deepEqual(reads("abcdef", 4, [0, 1, 0, 8, 3, 1, 1]), {steps: [
  [TAG.Ok, 0, 0, 0, 0, 0], [TAG.Ok, 0, 1, 3, 1, 4], [TAG.Ok, 0, 0, 3, 1, 4], [TAG.Ok, 0, 3, 0, 1, 4],
  [TAG.Ok, 0, 2, 0, 2, 4], [TAG.Ok, 0, 0, 0, 3, 4], [TAG.Ok, 0, 0, 0, 4, 4],
], storage: "efcd", text: "abcdef"});

// A buf as large as the storage bypasses it, as every read does without storage.
assert.deepEqual(reads("abcdef", 4, [4, 5]),
  {steps: [[TAG.Ok, 0, 4, 0, 1, 4], [TAG.Ok, 0, 2, 0, 2, 5]], storage: untouched(4), text: "abcdef"});
assert.deepEqual(reads("abcd", 0, [0, 1, 2, 8, 1], {step: 2}), {steps: [
  [TAG.Ok, 0, 0, 0, 0, 0], [TAG.Ok, 0, 1, 0, 1, 1], [TAG.Ok, 0, 2, 0, 2, 2], [TAG.Ok, 0, 1, 0, 3, 8], [TAG.Ok, 0, 0, 0, 4, 1],
], storage: "", text: "abcd"});

// Storage of the wrong length is refused before anything else, for an empty
// buf and for one that would bypass it too, and the unread bytes survive.
assert.deepEqual(reads("abcdef", 4, [[1, 3], 1, [1, 3], [0, 5], [8, 0], 3, [8, 5], 2]), {steps: [
  [TAG.Other, 0, 0, 0, 0, 0], [TAG.Ok, 0, 1, 3, 1, 4], [TAG.Other, 0, 0, 3, 1, 4], [TAG.Other, 0, 0, 3, 1, 4],
  [TAG.Other, 0, 0, 3, 1, 4], [TAG.Ok, 0, 3, 0, 1, 4], [TAG.Other, 0, 0, 0, 1, 4], [TAG.Ok, 0, 2, 0, 2, 4],
], storage: "efcd", text: "abcdef"});
assert.deepEqual(reads("ab", 0, [[1, 1], 2]),
  {steps: [[TAG.Other, 0, 0, 0, 0, 0], [TAG.Ok, 0, 2, 0, 1, 2]], storage: "", text: "ab"});

// The reader's errors pass through and counts above the room offered become
// Other(0). Nothing is buffered or lost, so the same read succeeds next time.
for (const [fault, badCount, tag, code] of [
  [FAULT.PlusOne, 0, TAG.Other, 0],
  ...bigCounts.map(n => [FAULT.Count, n, TAG.Other, 0]),
  [FAULT.Permission, 0, TAG.Permission, 0],
  [FAULT.Other, 0, TAG.Other, 77],
]) {
  const bad = {badCall: 2, fault, badCount};
  assert.deepEqual(reads("abcdef", 4, [3, 1, 1, 1, 1], bad), {steps: [ // refill
    [TAG.Ok, 0, 3, 1, 1, 4], [TAG.Ok, 0, 1, 0, 1, 4], [tag, code, 0, 0, 2, 4], [TAG.Ok, 0, 1, 1, 3, 4], [TAG.Ok, 0, 1, 0, 3, 4],
  ], storage: "ef!!", text: "abcdef"});
  for (const size of [0, 2]) { // bypass
    assert.deepEqual(reads("abcdef", size, [3, 3, 3], bad),
      {steps: [[TAG.Ok, 0, 3, 0, 1, 3], [tag, code, 0, 0, 2, 3], [TAG.Ok, 0, 3, 0, 3, 3]], storage: untouched(size), text: "abcdef"});
  }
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
