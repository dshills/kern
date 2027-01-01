package tests

import "testing"

// Timestamps and texts cross the Wasm boundary dynamically so release builds
// cannot constant-fold std/calendar and Node checks both widths against UTC.
const wasmCalendarLibrary = `module lib
import "std/calendar"

func err_code(e: calendar.Error) -> u64 { match e { Syntax => return 1u64; Invalid => return 2u64; Range => return 3u64 } }
func pack(r: Result[calendar.DateTime, calendar.Error]) -> u64 {
    match r {
        Ok(t) => return (u64(t.year) << 40u32) | (u64(t.month) << 32u32) | (u64(t.day) << 24u32) | (u64(t.hour) << 16u32) | (u64(t.minute) << 8u32) | u64(t.second)
        Err(e) => return err_code(e) << 56u32
    }
}

extern "C" func bound(hi: u32) -> i64 { if hi != 0u32 { return calendar.max_unix }; return calendar.min_unix }
extern "C" func leap(y: u32) -> u32 { if calendar.is_leap_year(y) { return 1u32 }; return 0u32 }
extern "C" func dim(y: u32, m: u32) -> u32 { return calendar.days_in_month(y, m) }
extern "C" func from_unix(sec: i64) -> u64 { return pack(calendar.from_unix(sec)) }
extern "C" func to_unix(y: u32, m: u32, d: u32, h: u32, mi: u32, s: u32, want_err: u32) -> i64 {
    match (calendar.DateTime { year: y, month: m, day: d, hour: h, minute: mi, second: s }).to_unix() {
        Ok(n) => { if want_err != 0u32 { return 0i64 }; return n }
        Err(e) => return i64(err_code(e))
    }
}
extern "C" func format(y: u32, m: u32, d: u32, h: u32, mi: u32, s: u32, word: u32) -> u64 {
    match (calendar.DateTime { year: y, month: m, day: d, hour: h, minute: mi, second: s }).format() {
        Ok(b) => {
            if word == 3u32 { return 0u64 }
            var buf: [24]u8 = zero(); for i in 0usize..20usize { buf[i] = b[i] }
            return load_le[u64](buf, usize(word) * 8usize)
        }
        Err(e) => return err_code(e)
    }
}
extern "C" func parse(a: u64, b: u64, c: u64, n: usize) -> u64 {
    var buf: [24]u8 = zero()
    store_le[u64](buf, 0usize, a); store_le[u64](buf, 8usize, b); store_le[u64](buf, 16usize, c)
    return pack(calendar.parse(buf[0usize:n]))
}
`

const wasmCalendarHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";
const [path, arch] = process.argv.slice(1);
const word = arch === "wasm64" ? BigInt : Number, u6 = Array(6).fill("u32");
const lib = openLibrary(new WebAssembly.Module(readFileSync(path)), {
  bound: ["u32"], leap: ["u32"], dim: ["u32", "u32"], from_unix: ["i64"],
  to_unix: [...u6, "u32"], format: [...u6, "u32"], parse: ["u64", "u64", "u64", "usize"],
}, arch, {bound: "i64", leap: "u32", dim: "u32", from_unix: "u64", to_unix: "i64", format: "u64", parse: "u64"});
const pack = (y, m, d, h, mi, s) =>
  (BigInt(y) << 40n) | (BigInt(m) << 32n) | (BigInt(d) << 24n) | (BigInt(h) << 16n) | (BigInt(mi) << 8n) | BigInt(s);
const err = code => BigInt(code) << 56n;
// Independent JS UTC oracle; setUTCFullYear avoids Date.UTC's 0..99 -> 1900..1999 quirk.
const utcUnix = (y, m, d, h = 0, mi = 0, s = 0) => {
  const dt = new Date(0); dt.setUTCFullYear(y, m - 1, d); dt.setUTCHours(h, mi, s, 0);
  return BigInt(dt.getTime()) / 1000n;
};
const parseText = s => {
  const b = Buffer.alloc(24), n = b.write(s, "latin1");
  return lib.call("parse", b.readBigUInt64LE(0), b.readBigUInt64LE(8), b.readBigUInt64LE(16), word(n));
};
const formatDT = parts => {
  const st = Number(lib.call("format", ...parts, 3));
  if (st) return st;
  const b = Buffer.alloc(24);
  for (let i = 0; i < 3; ++i) b.writeBigUInt64LE(lib.call("format", ...parts, i), i * 8);
  return b.subarray(0, 20).toString("latin1");
};
const minUnix = utcUnix(1, 1, 1), maxUnix = utcUnix(9999, 12, 31, 23, 59, 59);
assert.equal(minUnix, -62135596800n); assert.equal(maxUnix, 253402300799n);
assert.equal(lib.call("bound", 0), minUnix); assert.equal(lib.call("bound", 1), maxUnix);

const secs = new Set([minUnix, minUnix + 1n, maxUnix - 1n, maxUnix, -86401n, -86400n, -86399n, -1n, 0n, 1n, 86399n, 86400n,
  -(1n << 31n) - 1n, -(1n << 31n), (1n << 31n) - 1n, 1n << 31n, -(1n << 32n) - 1n, -(1n << 32n), (1n << 32n) - 1n, 1n << 32n]);
for (const edge of [[2, 1, 1], [4, 2, 29], [5, 1, 1], [99, 12, 31, 23, 59, 59], [100, 3, 1], [101, 1, 1],
  [400, 2, 29], [401, 1, 1], [1600, 2, 29], [1601, 1, 1], [1900, 3, 1], [1901, 1, 1], [1968, 2, 29],
  [1969, 1, 1], [1972, 2, 29], [2000, 2, 29], [2000, 3, 1], [2001, 1, 1], [2024, 2, 29], [2100, 3, 1], [2401, 1, 1], [9601, 1, 1]]) {
  const u = utcUnix(...edge);
  for (const d of [-1n, 0n, 1n]) if (u + d >= minUnix && u + d <= maxUnix) secs.add(u + d);
}
for (let s = minUnix; s <= maxUnix; s += 504003661n) secs.add(s);
for (const sec of secs) {
  const dt = new Date(Number(sec) * 1000);
  const parts = [dt.getUTCFullYear(), dt.getUTCMonth() + 1, dt.getUTCDate(), dt.getUTCHours(), dt.getUTCMinutes(), dt.getUTCSeconds()];
  const want = pack(...parts), iso = dt.toISOString().slice(0, 19) + "Z";
  assert.equal(lib.call("from_unix", sec), want, "from_unix " + sec);
  assert.equal(lib.call("to_unix", ...parts, 1), 0n, "to_unix ok " + iso);
  assert.equal(lib.call("to_unix", ...parts, 0), sec, "to_unix " + iso);
  assert.equal(formatDT(parts), iso, "format " + iso);
  assert.equal(parseText(iso), want, "parse " + iso);
}
for (const bad of [minUnix - 1n, maxUnix + 1n, minUnix - 86400n, maxUnix + 86400n, -(1n << 63n), -(1n << 63n) + 1n, (1n << 63n) - 1n, -(1n << 40n), 1n << 40n])
  assert.equal(lib.call("from_unix", bad), err(3), "range " + bad);
for (const [parts, code] of [[[0, 1, 1, 0, 0, 0], 3], [[0, 2, 30, 24, 60, 60], 3], [[10000, 1, 1, 0, 0, 0], 3], [[0xffffffff, 13, 32, 24, 60, 60], 3],
  [[1900, 2, 29, 0, 0, 0], 2], [[2100, 2, 29, 0, 0, 0], 2], [[2023, 2, 29, 0, 0, 0], 2], [[2000, 2, 30, 0, 0, 0], 2], [[2024, 4, 31, 0, 0, 0], 2],
  [[2024, 0, 1, 0, 0, 0], 2], [[2024, 13, 1, 0, 0, 0], 2], [[2024, 1, 0, 0, 0, 0], 2], [[2024, 1, 1, 24, 0, 0], 2], [[2024, 1, 1, 0, 60, 0], 2], [[2016, 12, 31, 23, 59, 60], 2]]) {
  assert.equal(lib.call("to_unix", ...parts, 1), BigInt(code), "to_unix err " + parts);
  assert.equal(formatDT(parts), code, "format err " + parts);
}
for (const [text, code] of [["", 1], ["2024-01-01T00:00:00", 1], ["2024-01-01T00:00:00z", 1], ["2024-01-01 00:00:00Z", 1],
  ["2024-01-01T00:00:0\x00Z", 1], ["10000-01-01T00:00:00Z", 1], ["0000-01-01T00:00:00Z", 3], ["0000-13-32T24:60:60Z", 3],
  ["1900-02-29T00:00:00Z", 2], ["2100-02-29T00:00:00Z", 2], ["2024-04-31T00:00:00Z", 2], ["2016-12-31T23:59:60Z", 2]])
  assert.equal(parseText(text), err(code), "parse err " + JSON.stringify(text));
for (const y of [0, 1, 4, 99, 100, 400, 1900, 2000, 2023, 2024, 2100, 9999, 10000, 10100]) {
  const feb = new Date(0); feb.setUTCFullYear(y, 2, 0);
  assert.equal(lib.call("leap", y), feb.getUTCDate() === 29 ? 1 : 0, "leap " + y);
  assert.equal(lib.call("dim", y, 2), feb.getUTCDate(), "dim feb " + y);
  assert.equal(lib.call("dim", y, 0), 0); assert.equal(lib.call("dim", y, 13), 0);
}
`

func TestWasmCalendar(t *testing.T) { testWasmStdLibrary(t, wasmCalendarLibrary, wasmCalendarHost) }
