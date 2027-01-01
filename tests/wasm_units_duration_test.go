package tests

import "testing"

// Texts and u64 values cross the boundary as words, so that Node can check
// every byte and release builds cannot fold the work away.
const wasmUnitsDurationLibrary = `module lib
import "std/duration"
import "std/fmt"
import "std/time"
import "std/units"

func unit(i: u32) -> units.Unit {
    all := [units.Unit.B, units.Unit.KiB, units.Unit.MiB, units.Unit.GiB, units.Unit.TiB, units.Unit.PiB, units.Unit.EiB, units.Unit.KB, units.Unit.MB, units.Unit.GB, units.Unit.TB, units.Unit.PB, units.Unit.EB]
    return all[usize(i)]
}

// is reports None as 0, Some(want) as 1 and any other value as 2.
func is(got: Option[u64], want: u64) -> u32 {
    match got {
        Some(n) => {
            if n == want { return 1u32 }
            return 2u32
        }
        None => return 0u32
    }
}

extern "C" func to_bytes(count: u64, i: u32, want: u64) -> u32 { return is(units.to_bytes(count, unit(i)), want) }
extern "C" func from_bytes(bytes: u64, i: u32, want: u64) -> u32 { return is(units.from_bytes(bytes, unit(i)), want) }

// parse reads the first n bytes of the words as a size (kind 0) or a duration
// (kind 1): 0 is Ok(want), 1 Number or Syntax, 2 Unit, 3 Overflow and 4 any
// other value.
extern "C" func parse(kind: u32, a: u64, b: u64, c: u64, d: u64, n: usize, want: u64) -> u32 {
    var text: [32]u8 = zero()
    store_le[u64](text, 0usize, a)
    store_le[u64](text, 8usize, b)
    store_le[u64](text, 16usize, c)
    store_le[u64](text, 24usize, d)
    got := 0u64
    if kind == 0u32 {
        match units.parse(text[0usize:n]) {
            Ok(bytes) => got = bytes
            Err(e) => {
                match e {
                    Number => return 1u32
                    Unit => return 2u32
                    Overflow => return 3u32
                }
            }
        }
    } else {
        match duration.parse(text[0usize:n]) {
            Ok(span) => got = span.as_nanos()
            Err(e) => {
                match e {
                    Syntax => return 1u32
                    Overflow => return 3u32
                }
            }
        }
    }
    if got != want { return 4u32 }
    return 0u32
}

func put(w: edit[fmt.Writer], buf: edit[]u8, kind: u32, v: u64) -> Result[(), fmt.Full] {
    if kind == 0u32 { return units.write_iec(w, buf, v, fmt.none()) }
    if kind == 1u32 { return units.write_si(w, buf, v, fmt.none()) }
    return duration.write(w, buf, time.nanos(v))
}

// write puts v after "=" in the first cap bytes of a dotted buffer. Words 0 to
// 4 are the buffer; word 5 is the writer's position, plus 256 * need if Full.
extern "C" func write(kind: u32, v: u64, cap: usize, word: usize) -> u64 {
    var buf: [40]u8 = zero()
    for i in 0usize..40usize { buf[i] = 46u8 }
    w := fmt.Writer.new()
    match w.text(buf, "=") {
        Ok(done) => {}
        Err(e) => return 0u64
    }
    need := 0u64
    match put(w, buf[0usize:cap], kind, v) {
        Ok(done) => {}
        Err(e) => need = u64(e.need)
    }
    if word == 5usize { return need * 256u64 + u64(w.written()) }
    return load_le[u64](buf, word * 8usize)
}
`

const wasmUnitsDurationHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";
const [path, arch] = process.argv.slice(1);
const word = arch === "wasm64" ? BigInt : Number;
const lib = openLibrary(new WebAssembly.Module(readFileSync(path)), {
  to_bytes: ["u64", "u32", "u64"],
  from_bytes: ["u64", "u32", "u64"],
  parse: ["u32", "u64", "u64", "u64", "u64", "usize", "u64"],
  write: ["u32", "u64", "usize", "usize"],
}, arch, {to_bytes: "u32", from_bytes: "u32", parse: "u32", write: "u64"});
const top = 2n ** 64n - 1n;
const [size, span] = [0, 1]; // parse kinds
const [iec, si, dur] = [0, 1, 2]; // write kinds

function parse(kind, text, want = 0n) {
  const bytes = Buffer.alloc(32);
  assert.equal(bytes.write(text), text.length);
  const words = [0, 8, 16, 24].map(at => bytes.readBigUInt64LE(at));
  return lib.call("parse", kind, ...words, word(text.length), want);
}
function write(kind, v, cap) {
  const bytes = Buffer.alloc(40);
  for (let i = 0; i < 5; ++i) bytes.writeBigUInt64LE(lib.call("write", kind, v, word(cap), word(i)), i * 8);
  const state = Number(lib.call("write", kind, v, word(cap), word(5)));
  return {text: bytes.toString("latin1"), at: state % 256, need: Math.floor(state / 256)};
}

// The expected texts, computed here with BigInt.
const symbols = ["B", "KiB", "MiB", "GiB", "TiB", "PiB", "EiB", "kB", "MB", "GB", "TB", "PB", "EB"];
const sizes = symbols.map((s, i) => i < 7 ? 1024n ** BigInt(i) : 1000n ** BigInt(i - 6));
function sizeText(v, first) {
  let i = first + 5;
  while (i >= first && sizes[i] > v) --i;
  if (i < first) i = 0;
  const rest = v % sizes[i];
  return v / sizes[i] + (rest ? "." + rest * 10n / sizes[i] : "") + " " + symbols[i];
}
const terms = [["h", 3600000000000n], ["m", 60000000000n], ["s", 1000000000n], ["ms", 1000000n], ["us", 1000n], ["ns", 1n]];
function spanText(v) {
  let text = "";
  for (const [name, by] of terms) {
    if (v / by) text += v / by + name;
    v %= by;
  }
  return text || "0s";
}

// Every short capacity is refused with nothing changed; an exact fit is not.
function check(kind, v, text) {
  const label = kind + "/" + v;
  for (let cap = 1; cap <= text.length; ++cap) {
    assert.deepEqual(write(kind, v, cap), {text: "=".padEnd(40, "."), at: 1, need: text.length}, label + " cap " + cap);
  }
  assert.deepEqual(write(kind, v, text.length + 1),
    {text: ("=" + text).padEnd(40, "."), at: text.length + 1, need: 0}, label);
}

// Anchors that do not depend on the oracle above.
for (const [kind, v, text] of [
  [iec, 0n, "0 B"], [iec, 1023n, "1023 B"], [iec, 1536n, "1.5 KiB"], [iec, 1600n, "1.5 KiB"],
  [iec, 1048575n, "1023.9 KiB"], [iec, top, "15.9 EiB"],
  [si, 999n, "999 B"], [si, 1500n, "1.5 kB"], [si, 1999n, "1.9 kB"], [si, 999999n, "999.9 kB"], [si, top, "18.4 EB"],
  [dur, 0n, "0s"], [dur, 5400000000000n, "1h30m"], [dur, top, "5124095h34m33s709ms551us615ns"],
]) check(kind, v, text);

const values = new Set([0n, 1n, 2n ** 32n - 1n, 2n ** 32n, 2n ** 63n - 1n, 2n ** 63n, top - 1n, top]);
for (const by of [...sizes, ...terms.map(t => t[1])]) for (const v of [by - 1n, by, by + 1n, by * 3n / 2n]) values.add(v);
for (const v of values) {
  for (const [kind, first] of [[iec, 1], [si, 7]]) {
    const text = sizeText(v, first);
    check(kind, v, text);
    // Whole sizes round-trip. The parser rejects all decimals, even exact ones.
    assert.equal(parse(size, text, v), text.includes(".") ? 2 : 0, text);
  }
  const text = spanText(v);
  check(dur, v, text);
  assert.equal(parse(span, text, v), 0, text);
}

// The largest count of each unit, and one more.
sizes.forEach((by, i) => {
  const most = top / by;
  assert.equal(lib.call("to_bytes", most, i, most * by), 1, symbols[i]);
  assert.equal(lib.call("from_bytes", most * by, i, most), 1, symbols[i]);
  assert.equal(parse(size, most + " " + symbols[i], most * by), 0, symbols[i]);
  assert.equal(parse(size, most + 1n + symbols[i]), 3, symbols[i]);
  // Unit symbols are case-sensitive at every letter, including the final B.
  const symbol = symbols[i];
  for (let j = 0; j < symbol.length; ++j) {
    const c = symbol[j];
    const flipped = c === c.toUpperCase() ? c.toLowerCase() : c.toUpperCase();
    const text = "1 " + symbol.slice(0, j) + flipped + symbol.slice(j + 1);
    assert.equal(parse(size, text), 2, text);
  }
  if (i === 0) return;
  assert.equal(lib.call("to_bytes", most + 1n, i, 0n), 0, symbols[i]);
  assert.equal(lib.call("from_bytes", most * by - 1n, i, 0n), 0, symbols[i]);
});
for (const [name, by] of terms) {
  const most = top / by;
  assert.equal(parse(span, most + name, most * by), 0, name);
  assert.equal(parse(span, most + 1n + name), 3, name);
}
// Overflow in the sum alone, then the other refusals.
assert.equal(parse(span, "5124095h34m33s709ms551us616ns"), 3);
for (const text of ["", "0", "30m1h", "1m1m", "1.5s"]) assert.equal(parse(span, text), 1, text);
for (const [text, code] of [["", 1], ["-1 B", 1], ["64", 2], ["64 KB", 2]]) assert.equal(parse(size, text), code, text);
`

// std/units and std/duration work in u64 whatever the width of usize, so both
// must give the same texts and overflows on wasm32 and wasm64.
func TestWasmUnitsDuration(t *testing.T) {
	testWasmStdLibrary(t, wasmUnitsDurationLibrary, wasmUnitsDurationHost)
}
