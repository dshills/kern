package tests

import "testing"

// Focused Wasm regression for std/ring on wasm32 and wasm64: host-fed dynamic
// bytes with wraparound layout checks, zero-capacity behavior, WrongSize state
// and buffer preservation, and oracle-checked streaming across unaligned buffers.
const wasmRingLibrary = `module lib
import "std/ring"

// ops: 3 usize slots per step [kind (0=write, 1=read, 2=peek, 3=discard), store_len, io_len (<= 64)].
// log: 3 initial usize slots [capacity, available, free], then 6 per step:
//   [status (0=Ok, 1=WrongSize), moved_or_want, have, capacity, available, free].
contract { requires "p addresses n readable bytes" }
func make_ring(p: RawPtr[u8], n: usize) -> ring.Ring {
    unsafe {
        with s := ptr_view_seq(p, n) {
            return ring.Ring.new(s)
        }
    }
}

contract { requires "all slices are valid, usize slices aligned, io_len <= 64, and buffers disjoint" }
func run_ops(
    storage_ptr: RawPtr[u8], storage_span: usize, cap: usize,
    src_ptr: RawPtr[u8], src_len: usize,
    dst_ptr: RawPtr[u8], dst_len: usize,
    ops_ptr: RawPtr[usize], n_ops: usize,
    log_ptr: RawPtr[usize],
) -> u32 {
    r := make_ring(storage_ptr, cap)
    unsafe {
        with log := ptr_edit_seq(log_ptr, 3usize) {
            log[0usize] = r.capacity()
            log[1usize] = r.available()
            log[2usize] = r.free()
        }
    }
    var tmp: [72]u8 = zero()
    src_pos := 0usize
    dst_pos := 1usize
    for i in 0usize..n_ops {
        kind := 0usize
        store_len := 0usize
        io_len := 0usize
        unsafe {
            with ops := ptr_view_seq(ops_ptr, n_ops * 3usize) {
                op_base := i * 3usize
                kind = ops[op_base]
                store_len = ops[op_base + 1usize]
                io_len = ops[op_base + 2usize]
            }
        }
        off := i & 7usize
        status := 0usize
        val := 0usize
        have := 0usize
        if kind == 3usize {
            val = r.discard(io_len)
        } else if kind == 0usize {
            unsafe {
                with src := ptr_view_seq(src_ptr, src_len) {
                    for k in 0usize..io_len { tmp[off + k] = src[src_pos + k] }
                }
                with storage := ptr_edit_seq(storage_ptr, storage_span) {
                    match r.write(storage[0usize:store_len], tmp[off:off + io_len]) {
                        Ok(n) => { val = n }
                        Err(e) => { status = 1usize; val = e.want; have = e.have }
                    }
                }
            }
            src_pos = src_pos + io_len
        } else {
            unsafe {
                with dst := ptr_view_seq(dst_ptr, dst_len) {
                    for k in 0usize..io_len { tmp[off + k] = dst[dst_pos + k] }
                }
                with storage := ptr_view_seq(storage_ptr, storage_span) {
                    if kind == 2usize {
                        match r.peek(storage[0usize:store_len], tmp[off:off + io_len]) {
                            Ok(n) => { val = n }
                            Err(e) => { status = 1usize; val = e.want; have = e.have }
                        }
                    } else {
                        match r.read(storage[0usize:store_len], tmp[off:off + io_len]) {
                            Ok(n) => { val = n }
                            Err(e) => { status = 1usize; val = e.want; have = e.have }
                        }
                    }
                }
                with dst := ptr_edit_seq(dst_ptr, dst_len) {
                    for k in 0usize..io_len { dst[dst_pos + k] = tmp[off + k] }
                }
            }
            dst_pos = dst_pos + io_len + 1usize
        }
        unsafe {
            with log := ptr_edit_seq(log_ptr, 3usize + n_ops * 6usize) {
                base := 3usize + i * 6usize
                log[base] = status
                log[base + 1usize] = val
                log[base + 2usize] = have
                log[base + 3usize] = r.capacity()
                log[base + 4usize] = r.available()
                log[base + 5usize] = r.free()
            }
        }
    }
    return 0u32
}

extern "C" func ring_run(
    storage_ptr: RawPtr[u8], storage_span: usize, cap: usize,
    src_ptr: RawPtr[u8], src_len: usize,
    dst_ptr: RawPtr[u8], dst_len: usize,
    ops_ptr: RawPtr[usize], n_ops: usize,
    log_ptr: RawPtr[usize],
) -> u32 {
    return run_ops(storage_ptr, storage_span, cap, src_ptr, src_len, dst_ptr, dst_len, ops_ptr, n_ops, log_ptr)
}
`

const wasmRingHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";

const [path, arch] = process.argv.slice(1);
const wide = arch === "wasm64";
const word = wide ? BigInt : Number;
const stride = wide ? 8 : 4;
const lib = openLibrary(
  new WebAssembly.Module(readFileSync(path)),
  {ring_run: Array(10).fill("usize")},
  arch,
  {ring_run: "u32"},
);

const base = lib.reserve(131072);
const opsPtr = base;
const outPtr = base + word(24576);
const storeBase = base + word(81920);
const srcBase = base + word(86016);
const dstBase = base + word(102400);
const G = 8;
const utf8 = s => new TextEncoder().encode(s);
const sentinel = (n, seed) => Uint8Array.from({length: n}, (_, i) => (i * 37 + seed) & 0xff);
const w = (data, storeLen) => ({kind: 0, data: typeof data === "string" ? utf8(data) : data, storeLen});
const r = (len, storeLen) => ({kind: 1, len, storeLen});

const peek = (len, storeLen) => ({kind: 2, len, storeLen});
const discard = len => ({kind: 3, len});

function runScenario(label, {cap, align = 0, storageSpan = cap, ops}) {
  const nOps = ops.length;
  const srcParts = [];
  let dstLen = 1;
  for (const op of ops) {
    if (op.kind === 0) srcParts.push(op.data);
    else if (op.kind !== 3) dstLen += op.len + 1;
  }
  const srcLen = srcParts.reduce((a, b) => a + b.length, 0);
  const srcData = new Uint8Array(srcLen);
  let off = 0;
  for (const part of srcParts) { srcData.set(part, off); off += part.length; }

  // Keep the host-provided slices disjoint within the reserved region.
  assert.ok(nOps * 3 * stride <= 24576 && (3 + nOps * 6) * stride <= 81920 - 24576);
  assert.ok(storageSpan >= cap && storageSpan + 23 <= 4096);
  assert.ok(srcLen + 23 <= 16384 && dstLen + 23 <= 131072 - 102400);
  assert.ok(ops.every(op => (op.storeLen ?? cap) <= storageSpan && (op.data?.length ?? op.len) <= 64));
  const storeGuard = sentinel(G + storageSpan + G, 0x5a);
  const dstInit = sentinel(G + dstLen + G, 0xa5);
  const expectedDst = dstInit.slice();

  const sOff = align & 7;
  const storePtr = storeBase + word(sOff + G);
  const srcPtr = srcBase + word(((align + 3) & 7) + G);
  const dstPtr = dstBase + word(((align + 5) & 7) + G);

  lib.view(storeBase + word(sOff), storeGuard.length).set(storeGuard);
  lib.view(srcBase + word((align + 3) & 7), G + srcLen + G).set(sentinel(G + srcLen + G, 0x33));
  lib.view(srcPtr, srcLen).set(srcData);
  lib.view(dstBase + word((align + 5) & 7), dstInit.length).set(dstInit);

  const opsBuf = lib.view(opsPtr, nOps * 3 * stride, stride);
  const opsDV = new DataView(opsBuf.buffer, opsBuf.byteOffset, opsBuf.byteLength);
  const putWord = (dv, idx, v) => wide ? dv.setBigUint64(idx * 8, BigInt(v), true) : dv.setUint32(idx * 4, v, true);
  const getWord = (dv, idx) => wide ? dv.getBigUint64(idx * 8, true) : dv.getUint32(idx * 4, true);

  for (let i = 0; i < nOps; ++i) {
    const op = ops[i];
    putWord(opsDV, i * 3, op.kind);
    putWord(opsDV, i * 3 + 1, op.storeLen ?? cap);
    putWord(opsDV, i * 3 + 2, op.kind === 0 ? op.data.length : op.len);
  }

  assert.equal(
    lib.call("ring_run", storePtr, word(storageSpan), word(cap), srcPtr, word(srcLen), dstPtr, word(dstLen), opsPtr, word(nOps), outPtr),
    0,
    label,
  );

  const outBuf = lib.view(outPtr, (3 + nOps * 6) * stride, stride);
  const outDV = new DataView(outBuf.buffer, outBuf.byteOffset, outBuf.byteLength);
  assert.deepEqual([0, 1, 2].map(i => getWord(outDV, i)), [word(cap), word(0), word(cap)], label + " init");

  const queue = [];
  let dstPos = 1;
  for (let i = 0; i < nOps; ++i) {
    const op = ops[i];
    const sl = op.storeLen ?? cap;
    let want;
    if (sl !== cap) {
      want = [1, cap, sl, cap, queue.length, cap - queue.length];
    } else if (op.kind === 0) {
      const took = Math.min(op.data.length, cap - queue.length);
      for (let k = 0; k < took; ++k) queue.push(op.data[k]);
      want = [0, took, 0, cap, queue.length, cap - queue.length];
    } else {
      const got = Math.min(op.len, queue.length);
      if (op.kind !== 3) expectedDst.set(queue.slice(0, got), G + dstPos);
      if (op.kind !== 2) queue.splice(0, got);
      want = [0, got, 0, cap, queue.length, cap - queue.length];
    }
    if (op.kind === 1 || op.kind === 2) dstPos += op.len + 1;
    const got = Array.from({length: 6}, (_, k) => getWord(outDV, 3 + i * 6 + k));
    assert.deepEqual(got, want.map(word), label + " step " + i);
  }

  assert.deepEqual([...lib.view(dstBase + word((align + 5) & 7), dstInit.length)], [...expectedDst], label + " dst");
  const gotStoreAll = lib.view(storeBase + word(sOff), storeGuard.length);
  assert.deepEqual([...gotStoreAll.subarray(0, G)], [...storeGuard.subarray(0, G)], label + " store head guard");
  assert.deepEqual([...gotStoreAll.subarray(G + cap)], [...storeGuard.subarray(G + cap)], label + " store tail/extra");
  return gotStoreAll.slice(G, G + cap);
}

// 1. Exact wraparound layout, full refusal, empty writes/reads, and unaligned buffers.
for (const align of [0, 1, 3, 7]) {
  const afterWrap = runScenario("wrap-layout@" + align, {
    cap: 5, align,
    ops: [w("abcd"), r(3), w("efghij"), w("XYZ"), w(""), r(0)],
  });
  assert.deepEqual([...afterWrap], [...utf8("fghde")], "wrapped storage bytes @" + align);

  runScenario("partial-sink@" + align, {
    cap: 5, align,
    ops: [w("abcd"), discard(3), w("efgh"), peek(5, 4), peek(5), discard(0),
          peek(5), discard(2), peek(8), discard(8), peek(1), w("i"), r(2)],
  });

  runScenario("wrap-drain@" + align, {
    cap: 5, align,
    ops: [w("abcd"), r(3), w("efghij"), w("XYZ"), r(8), r(4), w("12345"), r(5), w("67"), r(5)],
  });
}

// 2. Zero capacity: always empty and full, rejects any non-zero storage length.
for (const align of [0, 1, 7]) {
  runScenario("cap0-exact@" + align, {
    cap: 0, align, storageSpan: 0,
    ops: [w(""), w("ab"), r(0), r(3)],
  });
  runScenario("cap0-wrong@" + align, {
    cap: 0, align, storageSpan: 4,
    ops: [w("ab", 0), r(2, 0), w("ab", 1), w("", 1), r(2, 1), r(0, 4), w("z", 4), w("ok", 0), r(2, 0)],
  });
}

// 3. WrongSize handling: shorter, longer, and zero storage on empty, partial, wrapped, and full rings.
for (const align of [0, 1, 5]) {
  const untouched = runScenario("wrong-size-empty@" + align, {
    cap: 5, align, storageSpan: 7,
    ops: [r(5), w(""), w("bad", 4), w("bad", 6), r(3, 0), r(3, 7)],
  });
  assert.deepEqual([...untouched], [...sentinel(G + 7 + G, 0x5a).subarray(G, G + 5)]);

  const snap = runScenario("wrong-size-partial@" + align, {
    cap: 4, align, storageSpan: 6,
    ops: [
      w("abc"),
      w("XY", 6), w("XY", 3), w("XY", 0),
      r(4, 6), r(4, 3), r(4, 0),
      w("", 6), w("", 0), r(0, 6), r(0, 0),
      r(4),
    ],
  });
  assert.deepEqual([...snap], [...utf8("abc"), sentinel(G + 6 + G, 0x5a)[G + 3]]);

  runScenario("wrong-size-wrapped-full@" + align, {
    cap: 4, align, storageSpan: 7,
    ops: [
      w("ab"), r(1), w("cdef"), // wrapped and full: "bcde"
      w("ZZ", 3), w("ZZ", 5), w("", 7), r(2, 0), r(2, 5), r(0, 3),
      r(2), // drains "bc"
      w("gh", 7), r(2, 1), // still rejects while wrapped and partial
      w("fg"), r(6), // drains "defg"
    ],
  });
}

// 4. Exhaustive small-ring wrap sweep: every cap 1..5, head 0..cap-1, fill, wrapped write/read.
for (let cap = 1; cap <= 5; ++cap) {
  for (let head = 0; head < cap; ++head) {
    const ops = [];
    for (let h = 0; h < head; ++h) ops.push(w(Uint8Array.of(0x80 + h)), r(1));
    ops.push(
      w(Uint8Array.from({length: cap}, (_, i) => (0xc0 + head * 7 + i) & 0xff)),
      r(Math.max(1, cap - 1)),
      w(Uint8Array.from({length: cap + 2}, (_, i) => (0x10 + i * 19) & 0xff)),
      r(cap + 1),
      r(2),
    );
    runScenario("sweep-" + cap + "-" + head, {cap, align: (cap + head) & 7, ops});
  }
}

// 5. Dynamic PRNG mixed streaming (including cap=1 and cap=11) with high bytes and interspersed WrongSize.
for (const cap of [1, 11]) {
  let seed = 0x13579bdf ^ cap;
  const next = () => ((seed = (Math.imul(seed, 1664525) + 1013904223) >>> 0), seed);
  const ops = [];
  let q = 0, full = 0, empty = 0, wrong = 0;
  for (let i = 0; i < 400; ++i) {
    const n = next() % (cap + 5);
    const writeBias = ((i / 50) | 0) % 2 === 0 ? 7 : 3;
    const isWrite = (next() % 10) < writeBias;
    const bad = (i % 29 === 0) ? (i % 2 === 0 ? cap + 2 : Math.max(0, cap - 1)) : cap;
    if (bad !== cap) ++wrong;
    else if (isWrite) q = Math.min(cap, q + n);
    else q = Math.max(0, q - n);
    if (q === cap) ++full;
    if (q === 0) ++empty;
    if (isWrite) {
      const bytes = Uint8Array.from({length: n}, () => next() & 0xff);
      ops.push(w(bytes, bad));
    } else {
      ops.push(r(n, bad));
    }
  }
  assert.ok(full > 0 && empty > 0 && wrong > 0, "mixed coverage cap=" + cap);
  ops.push(r(cap + 2));
  runScenario("mixed-cap" + cap, {cap, align: cap & 7, storageSpan: cap + 2, ops});
}
`

// std/ring has no host dependency, so it must work identically across wasm32
// and wasm64 in debug and release builds on dynamic host-fed buffers.
func TestWasmRing(t *testing.T) {
	testWasmStdLibrary(t, wasmRingLibrary, wasmRingHost)
}
