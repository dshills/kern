package tests

import "testing"

// The library exports a Writer to Reader round trip and both constructors.
// round_trip returns 0, or the number of the step that went wrong.
const wasmCSVLibrary = `module lib
import "std/csv"
import "std/str"

func emit(w: edit[csv.Writer], buf: edit[]u8) -> Result[(), csv.Full] {
    w.field(buf, "id")?
    w.field(buf, "say \"hi\"")?
    w.end_record(buf)?
    w.field(buf, "")?
    w.field(buf, "x,\r\ny")?
    w.end_record(buf)?
    w.field(buf, "")?
    return w.end_record(buf)
}

// matches reports whether got is field i and ends its record as written.
func matches(i: u32, got: view[]u8, last: bool) -> bool {
    if i == 0u32 { return str.equal(got, "id") && !last }
    if i == 1u32 { return str.equal(got, "say \"hi\"") && last }
    if i == 2u32 { return len(got) == 0usize && !last }
    if i == 3u32 { return str.equal(got, "x,\r\ny") && last }
    return i == 4u32 && len(got) == 0usize && last
}

extern "C" func round_trip() -> u32 {
    buf := zero[[64]u8]()
    w := csv.Writer.new(44u8, true)
    match emit(w, buf) {
        Ok(done) => {}
        Err(full) => return 1u32
    }
    n := w.written()
    if !str.equal(buf[0usize:n], "id,\"say \"\"hi\"\"\"\r\n,\"x,\r\ny\"\r\n\"\"\r\n") { return 2u32 }
    scratch := zero[[64]u8]()
    r := csv.Reader.new(44u8)
    seen := 0u32
    while true {
        match r.next(buf[0usize:n]) {
            Ok(found) => match found {
                Some(f) => {
                    match csv.unescape(csv.text(buf[0usize:n], f), scratch) {
                        Some(size) => { if !matches(seen, scratch[0usize:size], f.last) { return 10u32 + seen } }
                        None => return 3u32
                    }
                    seen = seen + 1u32
                }
                None => break
            }
            Err(e) => return 4u32
        }
    }
    if seen != 5u32 { return 5u32 }
    return 0u32
}

extern "C" func reader(delimiter: u32) { r := csv.Reader.new(u8(delimiter)) }
extern "C" func writer(delimiter: u32) { w := csv.Writer.new(u8(delimiter), false) }

func err_code(k: csv.ErrKind) -> u32 {
    match k {
        StrayQuote => return 1u32
        AfterQuote => return 2u32
        Unterminated => return 3u32
        BareReturn => return 4u32
    }
}

func field_flags(f: csv.Field) -> u32 {
    flags := 0u32
    if f.quoted { flags = flags | 1u32 }
    if f.escaped { flags = flags | 2u32 }
    if f.last { flags = flags | 4u32 }
    return flags
}

func step_reader(r: edit[csv.Reader], win: view[]u8, kind: u32, arg: u32) -> Result[Option[csv.Field], csv.Error] {
    if kind == 1u32 { return r.next_part(win, arg != 0u32) }
    return r.next(win)
}

// ops: [kind, arg] pairs: 0=append, 1=next_part(ended=arg!=0), 2=discard(arg),
// 3=shrink window to arg, 4=next() handover.
// out: [status, a, b, flags, consumed, text_len] per op (status: 0=None, 1=Field, 2=Err, 3=op).
contract { requires "slices are valid, u32 slices aligned, and buffers disjoint" }
func run_stream(
    delimiter: u32,
    src_ptr: RawPtr[u8], src_len: usize,
    win_ptr: RawPtr[u8], win_cap: usize,
    ops_ptr: RawPtr[u32], n_ops: usize,
    out_ptr: RawPtr[u32],
    text_ptr: RawPtr[u8], text_cap: usize,
) -> u32 {
    r := csv.Reader.new(u8(delimiter))
    var tmp: [256]u8 = zero()
    src_pos := 0usize
    win_len := 0usize
    text_pos := 0usize
    for i in 0usize..n_ops {
        kind := 0u32
        arg := 0u32
        unsafe {
            with ops := ptr_view_seq(ops_ptr, n_ops * 2usize) {
                kind = ops[i * 2usize]
                arg = ops[i * 2usize + 1usize]
            }
        }
        status := 3u32
        a := 0u32
        b := 0u32
        flags := 0u32
        tlen := 0u32
        if kind == 0u32 {
            rem := usize(arg)
            if src_pos + rem > src_len || win_len + rem > win_cap { return 1u32 }
            while rem > 0usize {
                step := rem
                if step > 256usize { step = 256usize }
                unsafe {
                    with src := ptr_view_seq(src_ptr, src_len) {
                        for k in 0usize..step { tmp[k] = src[src_pos + k] }
                    }
                    with win := ptr_edit_seq(win_ptr, win_cap) {
                        for k in 0usize..step { win[win_len + k] = tmp[k] }
                    }
                }
                src_pos = src_pos + step
                win_len = win_len + step
                rem = rem - step
            }
        } else if kind == 2u32 {
            n := usize(arg)
            r.discard(n)
            if n > win_len { return 2u32 }
            unsafe {
                with win := ptr_edit_seq(win_ptr, win_cap) {
                    for k in n..win_len { win[k - n] = win[k] }
                    for k in win_len - n..win_len { win[k] = 34u8 }
                }
            }
            win_len = win_len - n
        } else if kind == 3u32 {
            n := usize(arg)
            if n > win_len { return 3u32 }
            win_len = n
        } else {
            status = 0u32
            unsafe {
                with win := ptr_view_seq(win_ptr, win_len) {
                    match step_reader(r, win, kind, arg) {
                        Ok(found) => match found {
                            Some(f) => {
                                status = 1u32
                                a = u32(f.lo)
                                b = u32(f.hi)
                                flags = field_flags(f)
                                with raw := csv.text(win, f) {
                                    want := csv.unescaped_len(raw)
                                    match csv.unescape(raw, tmp) {
                                        Some(n) => {
                                            if n != want { return 4u32 }
                                            tlen = u32(n)
                                        }
                                        None => return 5u32
                                    }
                                }
                            }
                            None => {}
                        }
                        Err(e) => {
                            status = 2u32
                            a = err_code(e.kind)
                            b = u32(e.at)
                        }
                    }
                }
            }
            if status == 1u32 {
                n := usize(tlen)
                if text_pos + n > text_cap { return 6u32 }
                unsafe {
                    with text := ptr_edit_seq(text_ptr, text_cap) {
                        for k in 0usize..n { text[text_pos + k] = tmp[k] }
                    }
                }
                text_pos = text_pos + n
            }
        }
        unsafe {
            with log := ptr_edit_seq(out_ptr, n_ops * 6usize) {
                base := i * 6usize
                log[base] = status
                log[base + 1usize] = a
                log[base + 2usize] = b
                log[base + 3usize] = flags
                log[base + 4usize] = u32(r.consumed())
                log[base + 5usize] = tlen
            }
        }
    }
    return 0u32
}

extern "C" func stream(
    delimiter: u32,
    src_ptr: RawPtr[u8], src_len: usize,
    win_ptr: RawPtr[u8], win_cap: usize,
    ops_ptr: RawPtr[u32], n_ops: usize,
    out_ptr: RawPtr[u32],
    text_ptr: RawPtr[u8], text_cap: usize,
) -> u32 {
    return run_stream(delimiter, src_ptr, src_len, win_ptr, win_cap, ops_ptr, n_ops, out_ptr, text_ptr, text_cap)
}
`

const wasmCSVHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";
const [path, arch] = process.argv.slice(1);
const word = arch === "wasm64" ? BigInt : Number;
const mod = new WebAssembly.Module(readFileSync(path));
const sigs = {
  round_trip: [],
  reader: ["u32"],
  writer: ["u32"],
  stream: ["u32", "usize", "usize", "usize", "usize", "usize", "usize", "usize", "usize", "usize"],
};
const open = () => openLibrary(mod, sigs, arch, {round_trip: "u32", reader: null, writer: null, stream: "u32"});
assert.equal(open().call("round_trip"), 0);
for (const name of ["reader", "writer"]) {
  for (const delimiter of [0, 9, 44, 255]) open().call(name, delimiter);
  for (const delimiter of [10, 13, 34]) {
    assert.throws(() => open().call(name, delimiter), err => {
      assert.equal(err.kind, "explicit", name + " " + delimiter);
      assert.match(err.file, /std\/csv\.kern$/);
      return true;
    });
  }
}

const utf8 = s => typeof s === "string" ? new TextEncoder().encode(s) : s;
const sentinel = (n, seed) => Uint8Array.from({length: n}, (_, i) => (i * 41 + seed) & 0xff);
const AP = n => [0, n], NP = (ended = false) => [1, ended ? 1 : 0], DIS = n => [2, n], SHRINK = n => [3, n], NEXT = () => [4, 0];
const ERR = {stray: 1, after: 2, unterminated: 3, bareCR: 4};

const lib = open();
const base = lib.reserve(131072);
const G = 8;

function runStream(label, {delimiter = 44, input, ops, align = 0, inst = lib, memBase = base}) {
  const bytes = utf8(input), nOps = ops.length;
  const winCap = Math.max(bytes.length, 64), textCap = Math.max(bytes.length * 2, 64);
  // Keep the operation log and all guarded buffers disjoint.
  assert.ok(nOps * 8 <= 16384 && nOps * 24 <= 65536 - 16384);
  assert.ok(winCap + 2 * G + 7 <= 16384 && textCap + 2 * G + 7 <= 32768);
  const oPtr = memBase, rPtr = memBase + word(16384);
  const sBase = memBase + word(65536), wBase = memBase + word(81920), tBase = memBase + word(98304);
  const sOff = align & 7, wOff = (align + 3) & 7, tOff = (align + 5) & 7;
  const sPtr = sBase + word(sOff + G), wPtr = wBase + word(wOff + G), tPtr = tBase + word(tOff + G);
  const winGuard = sentinel(G + winCap + G, 0x5a), textGuard = sentinel(G + textCap + G, 0xa5);
  inst.view(sBase + word(sOff), G + bytes.length + G).set(sentinel(G + bytes.length + G, 0x33));
  inst.view(sPtr, bytes.length).set(bytes);
  inst.view(wBase + word(wOff), winGuard.length).set(winGuard);
  inst.view(tBase + word(tOff), textGuard.length).set(textGuard);

  const opsBuf = inst.view(oPtr, nOps * 8, 4);
  const opsDV = new DataView(opsBuf.buffer, opsBuf.byteOffset, opsBuf.byteLength);
  for (let i = 0; i < nOps; ++i) {
    opsDV.setUint32(i * 8, ops[i][0], true);
    opsDV.setUint32(i * 8 + 4, ops[i][1], true);
  }
  assert.equal(inst.call("stream", delimiter, sPtr, word(bytes.length), wPtr, word(winCap), oPtr, word(nOps), rPtr, tPtr, word(textCap)), 0, label);

  const wAll = inst.view(wBase + word(wOff), winGuard.length);
  const tAll = inst.view(tBase + word(tOff), textGuard.length);
  assert.deepEqual([...wAll.subarray(0, G)], [...winGuard.subarray(0, G)], label + " win head");
  assert.deepEqual([...wAll.subarray(G + winCap)], [...winGuard.subarray(G + winCap)], label + " win tail");
  assert.deepEqual([...tAll.subarray(0, G)], [...textGuard.subarray(0, G)], label + " text head");
  assert.deepEqual([...tAll.subarray(G + textCap)], [...textGuard.subarray(G + textCap)], label + " text tail");

  const outBuf = inst.view(rPtr, nOps * 24, 4);
  const outDV = new DataView(outBuf.buffer, outBuf.byteOffset, outBuf.byteLength);
  const res = [];
  let tPos = 0;
  for (let i = 0; i < nOps; ++i) {
    const status = outDV.getUint32(i * 24, true), a = outDV.getUint32(i * 24 + 4, true);
    const b = outDV.getUint32(i * 24 + 8, true), flags = outDV.getUint32(i * 24 + 12, true);
    const consumed = outDV.getUint32(i * 24 + 16, true), tlen = outDV.getUint32(i * 24 + 20, true);
    if (status === 0) res.push({kind: "none", consumed});
    else if (status === 1) {
      res.push({
        kind: "field", lo: a, hi: b,
        quoted: (flags & 1) !== 0, escaped: (flags & 2) !== 0, last: (flags & 4) !== 0,
        consumed, text: tAll.slice(G + tPos, G + tPos + tlen),
      });
      tPos += tlen;
    } else if (status === 2) res.push({kind: "err", err: a, at: b, consumed});
    else res.push({kind: "op", consumed});
  }
  return res;
}

// Reference parser returning expected fields (or terminal error) with exact arrival byte (due) and consumed offset.
function refParse(bytes, delimiter = 44) {
  const items = [];
  let at = 0, open = false;
  while (true) {
    const start = at;
    if (start >= bytes.length) {
      if (!open) break;
      open = false;
      items.push({kind: "field", lo: start, hi: start, quoted: false, escaped: false, last: true, text: new Uint8Array(0), due: bytes.length + 1, consumed: start});
      break;
    }
    let lo = start, hi = start, quoted = false, escaped = false, last = true, end = start;
    const out = [];
    if (bytes[start] === 34) {
      quoted = true; lo = start + 1; end = lo;
      while (true) {
        let q = bytes.indexOf(34, end);
        if (q < 0) { items.push({kind: "err", err: ERR.unterminated, at: start, due: bytes.length + 1, consumed: start}); return items; }
        for (let k = end; k < q; ++k) out.push(bytes[k]);
        end = q + 1;
        if (end >= bytes.length || bytes[end] !== 34) break;
        escaped = true; out.push(34); end += 1;
      }
      hi = end - 1;
    } else {
      while (end < bytes.length) {
        const b = bytes[end];
        if (b === delimiter || b === 10 || b === 13) break;
        if (b === 34) { items.push({kind: "err", err: ERR.stray, at: end, due: end + 1, consumed: start}); return items; }
        out.push(b); end += 1;
      }
      hi = end;
    }
    let due = bytes.length + 1;
    if (end < bytes.length) {
      const b = bytes[end];
      if (b === delimiter) { last = false; due = end + 1; end += 1; }
      else if (b === 13) {
        if (end + 1 >= bytes.length || bytes[end + 1] !== 10) {
          items.push({kind: "err", err: ERR.bareCR, at: end, due: end + 2, consumed: start});
          return items;
        }
        due = end + 2; end += 2;
      } else if (b === 10) { due = end + 1; end += 1; }
      else { items.push({kind: "err", err: ERR.after, at: end, due: end + 1, consumed: start}); return items; }
    }
    at = end; open = !last;
    items.push({kind: "field", lo, hi, quoted, escaped, last, text: Uint8Array.from(out), due, consumed: at});
  }
  return items;
}

// Feed bytes along chunk sizes with discard mode ("none", "half", "all") and assert every step against refParse.
function verifyStreaming(label, input, chunks, {delimiter = 44, discardMode = "all", lateEnd = true, align = 0} = {}) {
  const bytes = utf8(input), want = refParse(bytes, delimiter);
  const ops = [], expected = [];
  let have = 0, idx = 0, dropped = 0, consumed = 0, errored = false;
  const emitStep = ended => {
    while (idx < want.length && (ended || want[idx].due <= have)) {
      const item = want[idx++];
      ops.push(NP(ended));
      if (item.kind === "field") {
        consumed = item.consumed;
        expected.push({kind: "field", lo: item.lo - dropped, hi: item.hi - dropped, quoted: item.quoted, escaped: item.escaped, last: item.last, consumed: consumed - dropped, text: item.text});
      } else {
        errored = true;
        expected.push({kind: "err", err: item.err, at: item.at - dropped, consumed: consumed - dropped});
        return;
      }
    }
    ops.push(NP(ended));
    expected.push({kind: "none", consumed: consumed - dropped});
  };
  for (let c = 0; c < chunks.length && !errored; ++c) {
    const n = Math.min(chunks[c], bytes.length - have);
    if (n > 0) { ops.push(AP(n)); have += n; expected.push({kind: "op", consumed: consumed - dropped}); }
    const lastChunk = have === bytes.length && c === chunks.length - 1;
    emitStep(lastChunk && !lateEnd);
    if (!errored && !(lastChunk && !lateEnd)) {
      const avail = consumed - dropped;
      const drop = discardMode === "all" ? avail : discardMode === "half" ? avail >> 1 : 0;
      if (drop > 0) { dropped += drop; ops.push(DIS(drop)); expected.push({kind: "op", consumed: consumed - dropped}); }
    }
  }
  if (!errored && (lateEnd || have < bytes.length)) {
    if (have < bytes.length) { ops.push(AP(bytes.length - have)); have = bytes.length; expected.push({kind: "op", consumed: consumed - dropped}); }
    emitStep(true);
  }
  const got = runStream(label, {delimiter, input: bytes, ops, align});
  assert.deepEqual(got, expected, label);
}

// 1. Targeted anchors: split quoted escapes, split CRLF (bare, quoted, embedded), final empty field, empty input.
const anchors = [
  ["empty", ""],
  ["stray", 'ok,a"b'],
  ["after", 'ok,"a"b'],
  ["bare-cr", "ok,a\rb"],
  ["unterminated", 'ok,"a'],
  ["split-escapes", "\"a\"\"b\",\"\"\"\",\"a\"\"\"\"b\",\"\"\r\n"],
  ["split-crlf", "bare\r\n\"q\r\n\"\"r\"\r\n\r\nz"],
  ["final-empty", "a,"],
  ["trailing-empty-lines", ",\r\na\r\n,"],
  ["mixed-endings", "x,y\nz,\"1\"\"2\"\r\n\"3\"\r\n"],
];
for (const [name, text] of anchors) {
  const ones = Array(Math.max(1, text.length)).fill(1);
  for (const discardMode of ["none", "half", "all"]) {
    verifyStreaming(name + "/1/" + discardMode, text, ones, {discardMode, lateEnd: true, align: discardMode.length});
    verifyStreaming(name + "/2/" + discardMode, text, Array(Math.ceil((text.length + 1) / 2)).fill(2), {discardMode, lateEnd: false, align: 1});
  }
}

// 2. Final empty field after full discard onto empty window: none while !ended, then empty field at 0..0 on ended.
{
  const got = runStream("final-empty-after-discard", {
    input: "a,",
    ops: [DIS(0), AP(2), NP(false), NP(false), DIS(2), DIS(0), NP(false), NP(true), NP(true)],
  });
  assert.deepEqual(got, [
    {kind: "op", consumed: 0},
    {kind: "op", consumed: 0},
    {kind: "field", lo: 0, hi: 1, quoted: false, escaped: false, last: false, consumed: 2, text: utf8("a")},
    {kind: "none", consumed: 2},
    {kind: "op", consumed: 0},
    {kind: "op", consumed: 0},
    {kind: "none", consumed: 0},
    {kind: "field", lo: 0, hi: 0, quoted: false, escaped: false, last: true, consumed: 0, text: new Uint8Array(0)},
    {kind: "none", consumed: 0},
  ]);
}

// 3. Window-relative error offsets (all 4 kinds) across partial/full discard, finality, and post-error discard shift.
{
  // StrayQuote: ok,ab"c -> discard 3 ("ok,") -> at 2; repeat stays at 2.
  const stray = runStream("err-stray", {
    input: "ok,ab\"c",
    ops: [AP(5), NP(false), NP(false), DIS(3), AP(2), NP(false), NP(true)],
  });
  assert.deepEqual(stray.slice(4), [
    {kind: "op", consumed: 0},
    {kind: "err", err: ERR.stray, at: 2, consumed: 0},
    {kind: "err", err: ERR.stray, at: 2, consumed: 0},
  ]);

  // AfterQuote after split escape: ok,"a""b"x -> discard 3 -> at 6; repeat stays at 6.
  const after = runStream("err-after", {
    input: "ok,\"a\"\"b\"x",
    ops: [AP(6), NP(false), NP(false), DIS(3), AP(3), NP(false), AP(1), NP(false), NP(true)],
  });
  assert.deepEqual(after.slice(5), [
    {kind: "none", consumed: 0},
    {kind: "op", consumed: 0},
    {kind: "err", err: ERR.after, at: 6, consumed: 0},
    {kind: "err", err: ERR.after, at: 6, consumed: 0},
  ]);

  // Unterminated after partial discard then further discard: ok,"a""b -> drop 2 -> at 1; drop 1 more -> at 0.
  const unterm = runStream("err-unterm", {
    input: "ok,\"a\"\"b",
    ops: [AP(6), NP(false), NP(false), DIS(2), AP(2), NP(false), NP(true), DIS(1), NP(true)],
  });
  assert.deepEqual(unterm.slice(5), [
    {kind: "none", consumed: 1},
    {kind: "err", err: ERR.unterminated, at: 1, consumed: 1},
    {kind: "op", consumed: 0},
    {kind: "err", err: ERR.unterminated, at: 0, consumed: 0},
  ]);

  // BareReturn mid-stream (CR split from non-LF) and at EOF, with partial then full discard.
  const bareMid = runStream("err-bare-mid", {
    input: "ok,a\rb",
    ops: [AP(5), NP(false), NP(false), DIS(2), AP(1), NP(false), DIS(1), NP(false)],
  });
  assert.deepEqual(bareMid.slice(5), [
    {kind: "err", err: ERR.bareCR, at: 2, consumed: 1},
    {kind: "op", consumed: 0},
    {kind: "err", err: ERR.bareCR, at: 1, consumed: 0},
  ]);
  const bareEOF = runStream("err-bare-eof", {
    input: "ok,\"a\"\r",
    ops: [AP(7), NP(false), NP(false), DIS(3), NP(false), NP(true), NP(true)],
  });
  assert.deepEqual(bareEOF.slice(4), [
    {kind: "none", consumed: 0},
    {kind: "err", err: ERR.bareCR, at: 3, consumed: 0},
    {kind: "err", err: ERR.bareCR, at: 3, consumed: 0},
  ]);
}

// 4. Handover from next_part to next() in the middle of a split escaped field after discard.
{
  const got = runStream("handover", {
    input: "ok,\"a\"\"b\",c\r\n",
    ops: [AP(6), NP(false), NP(false), DIS(3), AP(7), NEXT(), NEXT(), NEXT()],
  });
  assert.deepEqual(got.slice(5), [
    {kind: "field", lo: 1, hi: 5, quoted: true, escaped: true, last: false, consumed: 7, text: utf8("a\"b")},
    {kind: "field", lo: 7, hi: 8, quoted: false, escaped: false, last: true, consumed: 10, text: utf8("c")},
    {kind: "none", consumed: 10},
  ]);
}

// 5. Long quoted spans force word-sized searches to miss and resume.
// Split the doubled quote and the CRLF, with high bytes and a trailing field.
for (const delimiter of [44, 9, 0, 255]) {
  const bytes = Uint8Array.of(97, delimiter, 34, ...Array(32).fill(128), 34,
    34, ...Array(17).fill(254), delimiter, 10, 34, 13, 10, 98, delimiter);
  for (const discardMode of ["all", "half", "none"]) {
    for (const lateEnd of [true, false]) {
      verifyStreaming("long-" + delimiter + "-" + discardMode, bytes, [19, 17, 22, 3], {
        delimiter, discardMode, lateEnd, align: lateEnd ? 1 : 7,
      });
    }
  }
}

// 6. Contract traps: discard past consumed() and shrinking window below searched bytes.
for (const [label, input, ops] of [
  ["discard-empty", "a,b", [DIS(1)]],
  ["discard-over", "ok,z", [AP(4), NP(false), DIS(4)]],
  ["shrink-seen", "abcdef", [AP(6), NP(false), SHRINK(5), NP(false)]],
]) {
  const inst = open(), memBase = inst.reserve(131072);
  assert.throws(() => runStream(label, {input, ops, inst, memBase}), err => {
    assert.equal(err.kind, "explicit", label);
    assert.match(err.file, /std\/csv\.kern$/, label);
    return true;
  });
}
`

// std/csv has no host dependency, so Reader (including incremental next_part
// and discard) and Writer must be available to Wasm libraries of both widths.
func TestWasmCSV(t *testing.T) {
	testWasmStdLibrary(t, wasmCSVLibrary, wasmCSVHost)
}
