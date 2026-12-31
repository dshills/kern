package tests

import "testing"

// Focused Wasm regression for std/window across wasm32 and wasm64:
// empty/partial/full sliding sums and means, i32 extremes, clear/reset,
// WrongSize preservation, guard integrity, and the max_capacity boundary,
// checked step by step against a dynamic JS BigInt reference.
const wasmWindowLibrary = `module lib
import "std/window"

contract { requires "buf addresses cap readable aligned i32s" }
func make_window(buf: RawPtr[i32], cap: usize) -> Result[window.Mean, window.TooLarge] {
    unsafe {
        with s := ptr_view_seq(buf, cap) { return window.Mean.new(s) }
    }
}

contract { requires "buf addresses cap readable aligned i32s and info addresses 2 aligned usize slots" }
func do_new(buf: RawPtr[i32], cap: usize, info: RawPtr[usize]) -> u32 {
    status := 0u32; a := 0usize; b := 0usize
    match make_window(buf, cap) {
        Ok(w) => { a = w.capacity(); b = w.count() }
        Err(e) => { status = 1u32; a = e.max; b = e.have }
    }
    unsafe { with o := ptr_edit_seq(info, 2usize) { o[0usize] = a; o[1usize] = b } }
    return status
}

contract { requires "buf addresses backing aligned i32s with cap <= backing; ops addresses 2*n_ops i32s; meta addresses 2*n_ops u64s; sums addresses n_ops i64s; means addresses n_ops f64s; all disjoint" }
func do_ops(buf: RawPtr[i32], backing: usize, cap: usize, ops: RawPtr[i32], n_ops: usize, meta: RawPtr[u64], sums: RawPtr[i64], means: RawPtr[f64]) -> u32 {
    match make_window(buf, cap) {
        Err(e) => return 1u32
        Ok(w) => {
            for i in 0usize..n_ops {
                kind := 0i32; arg := 0i32
                unsafe {
                    with op_seq := ptr_view_seq(ops, n_ops * 2usize) {
                        kind = op_seq[i * 2usize]
                        arg = op_seq[i * 2usize + 1usize]
                    }
                }
                status := 0u64; err_info := 0u64
                if kind == 0i32 {
                    unsafe {
                        with storage := ptr_edit_seq(buf, backing) {
                            match w.push(storage[0usize:cap], arg) {
                                Ok(u) => {}
                                Err(e) => { status = 1u64; err_info = (u64(e.want) << 32u32) | u64(e.have) }
                            }
                        }
                    }
                } else if kind == 1i32 {
                    w.clear()
                } else if kind == 2i32 {
                    unsafe {
                        with storage := ptr_edit_seq(buf, backing) {
                            match w.push(storage[0usize:usize(arg)], -1234567i32) {
                                Ok(u) => {}
                                Err(e) => { status = 1u64; err_info = (u64(e.want) << 32u32) | u64(e.have) }
                            }
                        }
                    }
                }
                full := 0u64
                if w.is_full() { full = 4u64 }
                has_mean := 0u64; mean_val := 0.0f64
                match w.mean() {
                    Some(m) => { has_mean = 8u64; mean_val = m }
                    None => {}
                }
                packed := status | full | has_mean | (u64(w.count()) << 8u32) | (u64(w.capacity()) << 32u32)
                total := w.sum()
                unsafe {
                    with meta_seq := ptr_edit_seq(meta, n_ops * 2usize) {
                        meta_seq[i * 2usize] = packed
                        meta_seq[i * 2usize + 1usize] = err_info
                    }
                    with sum_seq := ptr_edit_seq(sums, n_ops) { sum_seq[i] = total }
                    with mean_seq := ptr_edit_seq(means, n_ops) { mean_seq[i] = mean_val }
                }
            }
        }
    }
    return 0u32
}

extern "C" func win_new(buf: RawPtr[i32], cap: usize, info: RawPtr[usize]) -> u32 { return do_new(buf, cap, info) }
extern "C" func win_ops(buf: RawPtr[i32], backing: usize, cap: usize, ops: RawPtr[i32], n_ops: usize, meta: RawPtr[u64], sums: RawPtr[i64], means: RawPtr[f64]) -> u32 {
    return do_ops(buf, backing, cap, ops, n_ops, meta, sums, means)
}
`

const wasmWindowHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";

const [path, arch] = process.argv.slice(1);
const wide = arch === "wasm64";
const word = wide ? BigInt : Number;
const mod = new WebAssembly.Module(readFileSync(path));
const open = () => openLibrary(
  mod,
  {win_new: ["usize", "usize", "usize"], win_ops: Array(8).fill("usize")},
  arch,
  {win_new: "u32", win_ops: "u32"},
);

const LOW = -2147483648, HIGH = 2147483647, GUARD = 0x5a5a5a5a, DIRTY = 99;
const MAX_CAP = 4194304;
const [PUSH, CLEAR, WRONG, INSPECT] = [0, 1, 2, 3];

const lib = open();
const MAX_BACKING = 64, MAX_OPS = 512;
const base = lib.reserve(4 * (MAX_BACKING + 2) + 8 * MAX_OPS + 16 * MAX_OPS + 8 * MAX_OPS + 8 * MAX_OPS + 64);
const guardBeforePtr = base;
const bufPtr = base + word(4);
const opsPtr = base + word(4 * (MAX_BACKING + 2) + 8); // 8-byte aligned (66*4+8=272)
const metaPtr = opsPtr + word(8 * MAX_OPS);
const sumsPtr = metaPtr + word(16 * MAX_OPS);
const meansPtr = sumsPtr + word(8 * MAX_OPS);
const dvAt = (ptr, bytes, align = 1) => {
  const v = lib.view(ptr, bytes, align);
  return new DataView(v.buffer, v.byteOffset, bytes);
};

// Dynamic independent reference: recomputes sum afresh from the retained tail.
function check(label, cap, ops) {
  assert.ok(ops.length <= MAX_OPS);
  const backing = Math.max(cap + 4, 8);
  assert.ok(backing <= MAX_BACKING);

  // Fill guards before/after backing, sentinel beyond cap, and dirty values inside cap.
  const stor = dvAt(guardBeforePtr, 4 * (backing + 2), 4);
  stor.setInt32(0, GUARD, true);
  for (let i = 0; i < cap; ++i) stor.setInt32((i + 1) * 4, DIRTY, true);
  for (let i = cap; i < backing; ++i) stor.setInt32((i + 1) * 4, GUARD, true);
  stor.setInt32((backing + 1) * 4, GUARD, true);

  const opDV = dvAt(opsPtr, ops.length * 8, 4);
  ops.forEach(([kind, arg = 0], i) => {
    opDV.setInt32(i * 8, kind, true);
    opDV.setInt32(i * 8 + 4, arg, true);
  });

  assert.equal(lib.call("win_ops", bufPtr, word(backing), word(cap), opsPtr, word(ops.length), metaPtr, sumsPtr, meansPtr), 0, label);

  const metaDV = dvAt(metaPtr, ops.length * 16, 8);
  const sumDV = dvAt(sumsPtr, ops.length * 8, 8);
  const meanDV = dvAt(meansPtr, ops.length * 8, 8);

  const held = [];
  for (let i = 0; i < ops.length; ++i) {
    const [kind, arg = 0] = ops[i];
    let wantStatus = 0, wantErr = 0n;
    if (kind === PUSH) {
      if (cap > 0) {
        held.push(BigInt(arg));
        if (held.length > cap) held.shift();
      }
    } else if (kind === CLEAR) {
      held.length = 0;
    } else if (kind === WRONG) {
      assert.ok(arg !== cap && arg >= 0 && arg <= backing);
      wantStatus = 1;
      wantErr = (BigInt(cap) << 32n) | BigInt(arg);
    }

    const wantSum = held.reduce((a, b) => a + b, 0n);
    const wantCount = held.length;
    const wantFull = wantCount === cap;
    const wantHasMean = wantCount > 0;
    const wantMean = wantHasMean ? Number(wantSum) / wantCount : 0.0;

    const m = metaDV.getBigUint64(i * 16, true);
    const errInfo = metaDV.getBigUint64(i * 16 + 8, true);
    const gotStatus = Number(m & 3n);
    const gotFull = ((m >> 2n) & 1n) === 1n;
    const gotHasMean = ((m >> 3n) & 1n) === 1n;
    const gotCount = Number((m >> 8n) & 0xffffffn);
    const gotCap = Number((m >> 32n) & 0xffffffn);
    const gotSum = sumDV.getBigInt64(i * 8, true);
    const gotMean = meanDV.getFloat64(i * 8, true);

    const step = label + "[" + i + "] op=" + kind + "(" + arg + ")";
    assert.equal(gotStatus, wantStatus, step + " status");
    assert.equal(errInfo, wantErr, step + " errInfo");
    assert.equal(gotCount, wantCount, step + " count");
    assert.equal(gotCap, cap, step + " cap");
    assert.equal(gotFull, wantFull, step + " is_full");
    assert.equal(gotSum, wantSum, step + " sum");
    assert.equal(gotHasMean, wantHasMean, step + " has_mean");
    if (wantHasMean) assert.ok(Object.is(gotMean, wantMean), step + " mean got=" + gotMean + " want=" + wantMean);
  }

  // Guards before, beyond cap, and after backing must remain untouched.
  const after = dvAt(guardBeforePtr, 4 * (backing + 2), 4);
  assert.equal(after.getInt32(0, true), GUARD, label + " guard before");
  for (let i = cap; i < backing; ++i) assert.equal(after.getInt32((i + 1) * 4, true), GUARD, label + " tail[" + i + "]");
  assert.equal(after.getInt32((backing + 1) * 4, true), GUARD, label + " guard after");
}

// Capacity 0: always full, empty mean, pushes dropped, wrong size refused.
check("cap0", 0, [
  [INSPECT], [PUSH, 5], [PUSH, LOW], [PUSH, HIGH], [WRONG, 1], [CLEAR], [INSPECT], [PUSH, -1],
]);

// Capacity 1: single-sample replacement, extremes, wrong size, clear/reset.
check("cap1", 1, [
  [INSPECT], [PUSH, HIGH], [PUSH, LOW], [PUSH, 0], [WRONG, 0], [WRONG, 2], [CLEAR], [INSPECT], [PUSH, -7], [PUSH, LOW],
]);

// Partial, full, wrap-around, wrong size (followed by full eviction), and multiple resets.
check("partial-reset", 3, [
  [INSPECT], [PUSH, 1], [PUSH, 2], [PUSH, 6], [PUSH, -9], [PUSH, 4], [PUSH, 4], [PUSH, 5],
  [WRONG, 0], [WRONG, 2], [WRONG, 4],
  [PUSH, 11], [PUSH, -2], [PUSH, 3],
  [CLEAR], [INSPECT], [PUSH, -7], [PUSH, LOW], [PUSH, HIGH], [PUSH, 1], [PUSH, -1], [PUSH, 0],
  [CLEAR], [INSPECT], [PUSH, 42],
]);

// i32 extremes exceeding i32/u32 range, exact cancellation to +0.0, fractional means.
check("extremes-4", 4, [
  [INSPECT],
  [PUSH, LOW], [PUSH, LOW], [PUSH, LOW], [PUSH, LOW],
  [PUSH, HIGH], [PUSH, HIGH], [PUSH, HIGH], [PUSH, HIGH],
  [PUSH, LOW], [PUSH, HIGH], [PUSH, 1], [PUSH, 0],
  [CLEAR], [INSPECT], [PUSH, LOW], [PUSH, HIGH],
]);

// Odd capacity (17) saturating with LOW then HIGH, clearing, alternating, wrong size.
check("extremes-17", 17, [
  [INSPECT],
  ...Array.from({length: 20}, () => [PUSH, LOW]),
  ...Array.from({length: 20}, () => [PUSH, HIGH]),
  [WRONG, 16], [WRONG, 18], [CLEAR], [INSPECT],
  ...Array.from({length: 25}, (_, i) => [PUSH, i % 2 === 0 ? LOW : HIGH]),
]);

// Seeded dynamic sweep across capacities 0..9 and 16 with extremes, wrong-size pushes, and resets.
let seed = 0x123456789abcdef1n;
const nextU64 = () => (seed = (seed * 6364136223846793005n + 1442695040888963407n) & 0xffffffffffffffffn);
for (const cap of [0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 16]) {
  const ops = [[INSPECT]];
  for (let i = 0; i < 120; ++i) {
    const r = nextU64();
    const kindPick = Number(r & 31n);
    if (kindPick === 0) {
      ops.push([CLEAR]);
    } else if (kindPick === 1) {
      ops.push([WRONG, cap === 0 ? 1 : (i % 2 === 0 ? cap - 1 : cap + 1)]);
    } else {
      let x = Number(BigInt.asIntN(32, r >> 32n));
      const ext = Number((r >> 16n) & 7n);
      if (ext === 0) x = LOW;
      else if (ext === 1) x = HIGH;
      else if (ext === 2) x = 0;
      ops.push([PUSH, x]);
    }
  }
  check("sweep-" + cap, cap, ops);
}

// Capacity limit: max_capacity succeeds; max_capacity + 1 returns TooLarge.
const lim = open();
const limOut = lim.reserve(16 + (MAX_CAP + 1) * 4);
const limBuf = limOut + word(16);
const readOut = () => {
  const v = lim.view(limOut, wide ? 16 : 8, wide ? 8 : 4);
  const dv = new DataView(v.buffer, v.byteOffset, v.byteLength);
  return wide ? [Number(dv.getBigUint64(0, true)), Number(dv.getBigUint64(8, true))] : [dv.getUint32(0, true), dv.getUint32(4, true)];
};
assert.equal(lim.call("win_new", limBuf, word(MAX_CAP), limOut), 0);
assert.deepEqual(readOut(), [MAX_CAP, 0]);
assert.equal(lim.call("win_new", limBuf, word(MAX_CAP + 1), limOut), 1);
assert.deepEqual(readOut(), [MAX_CAP, MAX_CAP + 1]);
`

func TestWasmWindow(t *testing.T) {
	testWasmStdLibrary(t, wasmWindowLibrary, wasmWindowHost)
}
