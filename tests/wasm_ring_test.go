package tests

import "testing"

// Focused Wasm regression for std/ring on wasm32 and wasm64: host-fed dynamic
// bytes with wraparound layout checks, direct front/back/commit span transfers
// and invalid commit traps, zero-capacity behavior, WrongSize state and buffer
// preservation, and oracle-checked streaming across unaligned buffers.
const wasmRingLibrary = `module lib
import "std/ring"

// ops: 3 usize slots per step:
//   [kind (0=write, 1=read, 2=peek, 3=discard, 4=direct_back, 5=direct_front, 6=commit),
//    store_len, io_len (<= 64 except discard/commit)].
// log: 7 initial usize slots [capacity, available, free, front_lo, front_hi, back_lo, back_hi],
// then 10 per step:
//   [status (0=Ok, 1=WrongSize), moved_or_want, have, capacity, available, free,
//    front_lo, front_hi, back_lo, back_hi].
contract { requires "p addresses n readable bytes" }
func make_ring(p: RawPtr[u8], n: usize) -> ring.Ring {
    unsafe {
        with s := ptr_view_seq(p, n) {
            return ring.Ring.new(s)
        }
    }
}

func copy_span(dst: edit[]u8, src: view[]u8) -> usize {
    n := len(src)
    if len(dst) < n { n = len(dst) }
    for k in 0usize..n { dst[k] = src[k] }
    return n
}

contract { requires "all slices are valid, usize slices aligned, io_len <= 64 for buffered ops, and buffers disjoint" }
func run_ops(
    storage_ptr: RawPtr[u8], storage_span: usize, cap: usize,
    src_ptr: RawPtr[u8], src_len: usize,
    dst_ptr: RawPtr[u8], dst_len: usize,
    ops_ptr: RawPtr[usize], n_ops: usize,
    log_ptr: RawPtr[usize],
) -> u32 {
    r := make_ring(storage_ptr, cap)
    unsafe {
        with log := ptr_edit_seq(log_ptr, 7usize) {
            f := r.front()
            b := r.back()
            log[0usize] = r.capacity()
            log[1usize] = r.available()
            log[2usize] = r.free()
            log[3usize] = f.lo
            log[4usize] = f.hi
            log[5usize] = b.lo
            log[6usize] = b.hi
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
        } else if kind == 6usize {
            r.commit(io_len)
            val = io_len
        } else if kind == 4usize {
            b := r.back()
            unsafe {
                with src := ptr_view_seq(src_ptr, src_len) {
                    for k in 0usize..io_len { tmp[off + k] = src[src_pos + k] }
                }
                with storage := ptr_edit_seq(storage_ptr, cap) {
                    val = copy_span(storage[b.lo:b.hi], tmp[off:off + io_len])
                }
            }
            r.commit(val)
            src_pos = src_pos + io_len
        } else if kind == 5usize {
            f := r.front()
            unsafe {
                with dst := ptr_view_seq(dst_ptr, dst_len) {
                    for k in 0usize..io_len { tmp[off + k] = dst[dst_pos + k] }
                }
                with storage := ptr_view_seq(storage_ptr, cap) {
                    val = copy_span(tmp[off:off + io_len], storage[f.lo:f.hi])
                }
                with dst := ptr_edit_seq(dst_ptr, dst_len) {
                    for k in 0usize..io_len { dst[dst_pos + k] = tmp[off + k] }
                }
            }
            gone := r.discard(val)
            if gone != val { return 1u32 }
            dst_pos = dst_pos + io_len + 1usize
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
            with log := ptr_edit_seq(log_ptr, 7usize + n_ops * 10usize) {
                f := r.front()
                b := r.back()
                base := 7usize + i * 10usize
                log[base] = status
                log[base + 1usize] = val
                log[base + 2usize] = have
                log[base + 3usize] = r.capacity()
                log[base + 4usize] = r.available()
                log[base + 5usize] = r.free()
                log[base + 6usize] = f.lo
                log[base + 7usize] = f.hi
                log[base + 8usize] = b.lo
                log[base + 9usize] = b.hi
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
const mod = new WebAssembly.Module(readFileSync(path));
const open = () => openLibrary(
  mod,
  {ring_run: Array(10).fill("usize")},
  arch,
  {ring_run: "u32"},
);
const lib = open();
const base = lib.reserve(131072);
const G = 8;
const utf8 = s => new TextEncoder().encode(s);
const sentinel = (n, seed) => Uint8Array.from({length: n}, (_, i) => (i * 37 + seed) & 0xff);
const w = (data, storeLen) => ({kind: 0, data: typeof data === "string" ? utf8(data) : data, storeLen});
const r = (len, storeLen) => ({kind: 1, len, storeLen});
const peek = (len, storeLen) => ({kind: 2, len, storeLen});
const discard = len => ({kind: 3, len});
const directBack = data => ({kind: 4, data: typeof data === "string" ? utf8(data) : data});
const directFront = len => ({kind: 5, len});
const commit = len => ({kind: 6, len});

const after = (head, i, cap) => cap === 0 ? 0 : (head + i) % cap;
const frontSpan = (head, count, cap) => {
  const n = Math.min(count, cap - head);
  return [head, head + n];
};
const backSpan = (head, count, cap) => {
  const lo = after(head, count, cap);
  const n = Math.min(cap - count, cap - lo);
  return [lo, lo + n];
};

const putWord = (dv, idx, v) => wide ? dv.setBigUint64(idx * 8, BigInt(v), true) : dv.setUint32(idx * 4, v, true);
const getWord = (dv, idx) => wide ? dv.getBigUint64(idx * 8, true) : dv.getUint32(idx * 4, true);

function prepareAndCall(label, {cap, align = 0, storageSpan = cap, ops, inst = lib, memBase = base}) {
  const opsPtr = memBase;
  const outPtr = memBase + word(24576);
  const storeBase = memBase + word(81920);
  const srcBase = memBase + word(86016);
  const dstBase = memBase + word(102400);
  const nOps = ops.length;
  const srcParts = [];
  let dstLen = 1;
  for (const op of ops) {
    if (op.kind === 0 || op.kind === 4) srcParts.push(op.data);
    else if (op.kind === 1 || op.kind === 2 || op.kind === 5) dstLen += op.len + 1;
  }
  const srcLen = srcParts.reduce((a, b) => a + b.length, 0);
  const srcData = new Uint8Array(srcLen);
  let off = 0;
  for (const part of srcParts) { srcData.set(part, off); off += part.length; }

  // Keep the host-provided slices disjoint within the reserved region.
  assert.ok(nOps * 3 * stride <= 24576 && (7 + nOps * 10) * stride <= 81920 - 24576);
  assert.ok(storageSpan >= cap && storageSpan + 23 <= 4096);
  assert.ok(srcLen + 23 <= 16384 && dstLen + 23 <= 131072 - 102400);
  assert.ok(ops.every(op => (op.storeLen ?? cap) <= storageSpan &&
    (op.kind === 3 || op.kind === 6 || (op.data?.length ?? op.len) <= 64)));
  const storeGuard = sentinel(G + storageSpan + G, 0x5a);
  const dstInit = sentinel(G + dstLen + G, 0xa5);

  const sOff = align & 7;
  const storePtr = storeBase + word(sOff + G);
  const srcPtr = srcBase + word(((align + 3) & 7) + G);
  const dstPtr = dstBase + word(((align + 5) & 7) + G);

  inst.view(storeBase + word(sOff), storeGuard.length).set(storeGuard);
  inst.view(srcBase + word((align + 3) & 7), G + srcLen + G).set(sentinel(G + srcLen + G, 0x33));
  inst.view(srcPtr, srcLen).set(srcData);
  inst.view(dstBase + word((align + 5) & 7), dstInit.length).set(dstInit);

  const opsBuf = inst.view(opsPtr, nOps * 3 * stride, stride);
  const opsDV = new DataView(opsBuf.buffer, opsBuf.byteOffset, opsBuf.byteLength);

  for (let i = 0; i < nOps; ++i) {
    const op = ops[i];
    putWord(opsDV, i * 3, op.kind);
    putWord(opsDV, i * 3 + 1, op.storeLen ?? cap);
    putWord(opsDV, i * 3 + 2, op.kind === 0 || op.kind === 4 ? op.data.length : op.len);
  }

  assert.equal(
    inst.call("ring_run", storePtr, word(storageSpan), word(cap), srcPtr, word(srcLen), dstPtr, word(dstLen), opsPtr, word(nOps), outPtr),
    0,
    label,
  );
  return {outPtr, storeBase, dstBase, sOff, storeGuard, dstInit, nOps, inst};
}

function runScenario(label, cfg) {
  const {cap, align = 0, ops} = cfg;
  const {outPtr, storeBase, dstBase, sOff, storeGuard, dstInit, nOps, inst} = prepareAndCall(label, cfg);
  const expectedDst = dstInit.slice();

  const outBuf = inst.view(outPtr, (7 + nOps * 10) * stride, stride);
  const outDV = new DataView(outBuf.buffer, outBuf.byteOffset, outBuf.byteLength);
  assert.deepEqual(
    [0, 1, 2, 3, 4, 5, 6].map(i => getWord(outDV, i)),
    [cap, 0, cap, ...frontSpan(0, 0, cap), ...backSpan(0, 0, cap)].map(word),
    label + " init",
  );

  const queue = [];
  let head = 0;
  let dstPos = 1;
  for (let i = 0; i < nOps; ++i) {
    const op = ops[i];
    const sl = op.storeLen ?? cap;
    let status = 0, val = 0, have = 0;
    if (op.kind < 3 && sl !== cap) {
      status = 1; val = cap; have = sl;
    } else if (op.kind === 0) {
      const took = Math.min(op.data.length, cap - queue.length);
      for (let k = 0; k < took; ++k) queue.push(op.data[k]);
      val = took;
    } else if (op.kind === 1 || op.kind === 2 || op.kind === 3) {
      const got = Math.min(op.len, queue.length);
      if (op.kind !== 3) expectedDst.set(queue.slice(0, got), G + dstPos);
      if (op.kind !== 2) {
        queue.splice(0, got);
        head = after(head, got, cap);
      }
      val = got;
    } else if (op.kind === 4) {
      const [blo, bhi] = backSpan(head, queue.length, cap);
      const took = Math.min(op.data.length, bhi - blo);
      for (let k = 0; k < took; ++k) queue.push(op.data[k]);
      val = took;
    } else if (op.kind === 5) {
      const [flo, fhi] = frontSpan(head, queue.length, cap);
      const got = Math.min(op.len, fhi - flo);
      expectedDst.set(queue.slice(0, got), G + dstPos);
      queue.splice(0, got);
      head = after(head, got, cap);
      val = got;
    } else if (op.kind === 6) {
      assert.equal(op.len, 0, label + " non-trapping raw commit must be 0");
      val = 0;
    }
    if (op.kind === 1 || op.kind === 2 || op.kind === 5) dstPos += op.len + 1;
    const want = [
      status, val, have, cap, queue.length, cap - queue.length,
      ...frontSpan(head, queue.length, cap),
      ...backSpan(head, queue.length, cap),
    ];
    const got = Array.from({length: 10}, (_, k) => getWord(outDV, 7 + i * 10 + k));
    assert.deepEqual(got, want.map(word), label + " step " + i);
  }

  assert.deepEqual([...inst.view(dstBase + word((align + 5) & 7), dstInit.length)], [...expectedDst], label + " dst");
  const gotStoreAll = inst.view(storeBase + word(sOff), storeGuard.length);
  assert.deepEqual([...gotStoreAll.subarray(0, G)], [...storeGuard.subarray(0, G)], label + " store head guard");
  assert.deepEqual([...gotStoreAll.subarray(G + cap)], [...storeGuard.subarray(G + cap)], label + " store tail/extra");
  return gotStoreAll.slice(G, G + cap);
}

function expectCommitTrap(label, cfg) {
  const inst = open();
  const memBase = inst.reserve(131072);
  assert.throws(
    () => prepareAndCall(label, {...cfg, inst, memBase}),
    err => {
      assert.equal(err.kind, "explicit", label);
      assert.match(err.file, /std\/ring\.kern$/, label);
      assert.ok(err.start < err.end, label + " trap span");
      return true;
    },
    label,
  );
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

// 6. Direct front/back/commit span transfers across wrap boundaries, partial
// transfers, zero-capacity rings, and interop with write/read/peek/discard.
for (const align of [0, 1, 3, 7]) {
  const afterDirectWrap = runScenario("direct-wrap-layout@" + align, {
    cap: 5, align,
    ops: [
      // Partial direct fills and drains before wrap.
      directBack("ab"), directBack(""), directBack("cd"),
      directFront(1), directFront(0), directFront(2), // head=3, count=1 ("d"), back=[4,5)
      // Oversized directBack clamps to pre-wrap back [4,5), then fills wrapped [0,3).
      directBack("efghij"), // takes "e" at [4,5), back wraps to [0,3)
      directBack("fghij"),  // takes "fgh" at [0,3), full: back=[3,3), front=[3,5)
      directBack("XYZ"), directBack(""), commit(0),
    ],
  });
  assert.deepEqual([...afterDirectWrap], [...utf8("fghde")], "direct wrapped storage bytes @" + align);

  runScenario("direct-wrap-partial-drain@" + align, {
    cap: 5, align,
    ops: [
      directBack("abcd"), directFront(3), // head=3, count=1 ("d")
      directBack("e"), directBack("f"), directBack("gh"), // partial + fill wrapped [0,3) -> "defgh"
      directFront(1), // partial pre-wrap front: "d", front=[4,5)
      directFront(0), // zero-byte sink write leaves "efgh" intact
      directFront(8), // clamps to pre-wrap [4,5): "e", front wraps to [0,3)
      directFront(1), // partial post-wrap front: "f", front=[1,3)
      directFront(8), // drains "gh", empty mid-buffer: head=3, front=[3,3), back=[3,5)
      directFront(4), // empty drain moves 0
      // Refill from empty mid-buffer where back wraps even though free()==cap.
      directBack("12345"), // clamps to [3,5): "12", back wraps to [0,3)
      directBack("34"),    // partial post-wrap fill: "34", back=[2,3)
      directBack("567"),   // fills [2,3): "5", full at head=3
      directFront(5),      // pre-wrap "12"
      directFront(5),      // post-wrap "345"
    ],
  });

  const interop = runScenario("direct-interop-wrongsize@" + align, {
    cap: 5, align, storageSpan: 7,
    ops: [
      w("abcd"), discard(3), // head=3, count=1 ("d"), back=[4,5)
      directBack("e"),       // wraps back to [0,3)
      w("ZZ", 4), r(2, 6), peek(2, 0), // WrongSize preserves spans and bytes
      directBack("fg"),      // wrapped partial fill -> "defg", back=[2,3)
      peek(5),               // peeks across wrap: "defg"
      directFront(1),        // drains "d" -> front=[4,5)
      r(2),                  // reads across wrap: "ef" -> front=[1,2)
      commit(0),
      directBack("hij"),     // clamps to [2,5): "hij", back wraps to [0,1)
      directBack("k"),       // fills [0,1): "k", full at head=1
      directFront(8),        // drains [1,5): "ghij"
      directFront(8),        // drains [0,1): "k"
    ],
  });
  assert.deepEqual([...interop], [...utf8("kghij")], "interop storage bytes @" + align);

  runScenario("direct-cap0@" + align, {
    cap: 0, align, storageSpan: 4,
    ops: [
      commit(0), directBack(""), directBack("ab"), directFront(0), directFront(3),
      w("z", 1), r(1, 2), peek(1, 4), commit(0),
    ],
  });
}

// 7. Exhaustive small-ring direct-span sweep: every cap 0..5, head, count, and
// valid commit n in 0..back_len, draining everything in at most two front spans.
for (let cap = 0; cap <= 5; ++cap) {
  const heads = cap === 0 ? 1 : cap;
  for (let head = 0; head < heads; ++head) {
    for (let count = 0; count <= cap; ++count) {
      const [blo, bhi] = backSpan(head, count, cap);
      const room = bhi - blo;
      for (let n = 0; n <= room; ++n) {
        const ops = [];
        for (let h = 0; h < head; ++h) {
          ops.push(directBack(Uint8Array.of(0x90 + h)), directFront(1));
        }
        if (count > 0) {
          const first = Math.min(count, cap - head);
          ops.push(directBack(Uint8Array.from({length: first}, (_, i) => (0x20 + head * 11 + i) & 0xff)));
          if (count > first) {
            ops.push(directBack(Uint8Array.from({length: count - first}, (_, i) => (0x60 + i * 7) & 0xff)));
          }
        }
        ops.push(
          directBack(Uint8Array.from({length: n}, (_, i) => (0xc0 + count * 13 + i) & 0xff)),
          directFront(cap + 1),
          directFront(cap + 1),
          directFront(2),
        );
        runScenario("direct-sweep-" + cap + "-" + head + "-" + count + "-" + n, {
          cap, align: (cap + head + count + n) & 7, ops,
        });
      }
    }
  }
}

// 8. Dynamic PRNG mixed copy + direct-span streaming with partial and wrapped transfers.
for (const cap of [1, 11]) {
  let seed = 0x2468ace1 ^ cap;
  const next = () => ((seed = (Math.imul(seed, 1664525) + 1013904223) >>> 0), seed);
  const ops = [];
  let head = 0, q = 0;
  let full = 0, empty = 0, wrong = 0, wrappedFront = 0, wrappedBack = 0, partialBack = 0, partialFront = 0;
  for (let i = 0; i < 400; ++i) {
    const [flo, fhi] = frontSpan(head, q, cap);
    const [blo, bhi] = backSpan(head, q, cap);
    const fRoom = fhi - flo;
    const bRoom = bhi - blo;
    if (fRoom < q) ++wrappedFront;
    if (bRoom < cap - q) ++wrappedBack;
    if (q === cap) ++full;
    if (q === 0) ++empty;

    const pick = next() % 12;
    const n = next() % (cap + 4);
    if (i % 31 === 0) {
      const bad = i % 2 === 0 ? cap + 2 : Math.max(0, cap - 1);
      ++wrong;
      ops.push(pick < 6 ? w(Uint8Array.from({length: n}, () => next() & 0xff), bad) : r(n, bad));
    } else if (pick < 4) {
      const len = pick === 0 && bRoom > 1 ? 1 + (next() % (bRoom - 1)) : n;
      if (len > 0 && len < bRoom) ++partialBack;
      const bytes = Uint8Array.from({length: len}, () => next() & 0xff);
      q += Math.min(len, bRoom);
      ops.push(directBack(bytes));
    } else if (pick < 8) {
      const len = pick === 4 && fRoom > 1 ? 1 + (next() % (fRoom - 1)) : n;
      if (len > 0 && len < fRoom) ++partialFront;
      const got = Math.min(len, fRoom);
      q -= got;
      head = after(head, got, cap);
      ops.push(directFront(len));
    } else if (pick === 8) {
      const bytes = Uint8Array.from({length: n}, () => next() & 0xff);
      q = Math.min(cap, q + n);
      ops.push(w(bytes));
    } else if (pick === 9) {
      const got = Math.min(n, q);
      q -= got;
      head = after(head, got, cap);
      ops.push(r(n));
    } else if (pick === 10) {
      ops.push(peek(n));
    } else {
      ops.push(commit(0));
    }
  }
  assert.ok(full > 0 && empty > 0 && wrong > 0, "direct mixed coverage cap=" + cap);
  if (cap > 1) {
    assert.ok(
      wrappedFront > 0 && wrappedBack > 0 && partialBack > 0 && partialFront > 0,
      "direct wrap/partial coverage cap=" + cap,
    );
  }
  ops.push(directFront(cap + 2), directFront(cap + 2));
  runScenario("direct-mixed-cap" + cap, {cap, align: (cap + 3) & 7, storageSpan: cap + 2, ops});
}

// 9. Invalid commit traps: exceeding back() (even when <= free()), full rings,
// zero-capacity rings, and width-specific extreme/high-bit usize values.
const maxUsize = wide ? 0xffffffffffffffffn : 0xffffffff;
const trapCases = [
  ["trap-cap0-commit1", {cap: 0, storageSpan: 0, ops: [commit(1)]}],
  ["trap-cap1-empty-over", {cap: 1, ops: [commit(2)]}],
  ["trap-cap1-full", {cap: 1, ops: [directBack("x"), commit(1)]}],
  ["trap-empty-over-cap", {cap: 5, ops: [commit(6)]}],
  // Empty mid-buffer: head=3, free=5, back=[3,5) len 2; n=3 and n=5 are <= free() but > back().
  ["trap-empty-wrapped-back+1", {cap: 5, ops: [w("abc"), discard(3), commit(3)]}],
  ["trap-empty-wrapped-eq-free", {cap: 5, ops: [w("abc"), discard(3), commit(5)]}],
  // Partial before wrap: head=3, count=1, free=4, back=[4,5) len 1; n=2 and n=4 are <= free() but > back().
  ["trap-partial-wrapped-back+1", {cap: 5, ops: [w("abcd"), discard(3), commit(2)]}],
  ["trap-partial-wrapped-eq-free", {cap: 5, ops: [w("abcd"), discard(3), commit(4)]}],
  ["trap-after-zero-commit", {cap: 5, ops: [w("abcd"), discard(3), commit(0), commit(2)]}],
  // Partial after wrap: head=3, count=3, free=2, back=[1,3) len 2; n=3 > back().
  ["trap-post-wrap-back+1", {cap: 5, ops: [w("abcd"), discard(3), directBack("e"), directBack("f"), commit(3)]}],
  // Full unwrapped and full wrapped: back len 0; n=1 traps.
  ["trap-full-unwrapped", {cap: 5, ops: [w("abcde"), commit(1)]}],
  ["trap-full-wrapped", {cap: 5, ops: [w("abcd"), discard(3), directBack("e"), directBack("fgh"), commit(1)]}],
  // Extreme usize values test unsigned comparison and absence of overflow.
  ["trap-max-usize-empty", {cap: 5, ops: [commit(maxUsize)]}],
  ["trap-max-usize-wrapped", {cap: 5, ops: [w("abcd"), discard(3), commit(maxUsize)]}],
];
if (wide) {
  // Catch any 32-bit truncation on wasm64: low 32 bits are 0 or 1 (both <= back len).
  trapCases.push(
    ["trap-wasm64-hi32-zero-lo", {cap: 5, ops: [commit(0x100000000n)]}],
    ["trap-wasm64-hi32-one-lo", {cap: 5, ops: [w("abcd"), discard(3), commit(0x100000001n)]}],
  );
}
for (let i = 0; i < trapCases.length; ++i) {
  const [label, cfg] = trapCases[i];
  expectCommitTrap(label, {align: (i * 3) & 7, ...cfg});
}
`

// std/ring has no host dependency, so it must work identically across wasm32
// and wasm64 in debug and release builds on dynamic host-fed buffers.
func TestWasmRing(t *testing.T) {
	testWasmStdLibrary(t, wasmRingLibrary, wasmRingHost)
}
