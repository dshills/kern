package tests

import "testing"

// Operands cross the boundary as words, so release builds cannot fold the
// work away. Only scale_const has a factor the compiler can see.
const wasmDurationArithmeticLibrary = `module lib
import "std/duration"
import "std/time"

// part 0 is 1 for Some and 0 for None; part 1 is the nanoseconds, or 0.
func show(got: Option[time.Duration], part: u32) -> u64 {
    match got {
        Some(d) => {
            if part == 0u32 { return 1u64 }
            return d.as_nanos()
        }
        None => return 0u64
    }
}

extern "C" func add(a: u64, b: u64, part: u32) -> u64 { return show(duration.add(time.nanos(a), time.nanos(b)), part) }
extern "C" func subtract(a: u64, b: u64, part: u32) -> u64 { return show(duration.subtract(time.nanos(a), time.nanos(b)), part) }
extern "C" func scale(a: u64, by: u64, part: u32) -> u64 { return show(duration.scale(time.nanos(a), by), part) }

// A constant factor lets release builds replace the overflow check.
extern "C" func scale_const(a: u64, i: u32, part: u32) -> u64 {
    d := time.nanos(a)
    if i == 0u32 { return show(duration.scale(d, 0u64), part) }
    if i == 1u32 { return show(duration.scale(d, 1u64), part) }
    if i == 2u32 { return show(duration.scale(d, 2u64), part) }
    if i == 3u32 { return show(duration.scale(d, 1000u64), part) }
    if i == 4u32 { return show(duration.scale(d, 4294967296u64), part) }
    return show(duration.scale(d, 18446744073709551615u64), part)
}

// (a + b) * by - c, stopping at the first None.
func chained(a: u64, b: u64, by: u64, c: u64) -> Option[time.Duration] {
    match duration.add(time.nanos(a), time.nanos(b)) {
        Some(sum) => {
            match duration.scale(sum, by) {
                Some(product) => return duration.subtract(product, time.nanos(c))
                None => return None
            }
        }
        None => return None
    }
}
extern "C" func chain(a: u64, b: u64, by: u64, c: u64, part: u32) -> u64 { return show(chained(a, b, by, c), part) }
`

const wasmDurationArithmeticHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";
const [path, arch] = process.argv.slice(1);
const lib = openLibrary(readFileSync(path), {
  add: ["u64", "u64", "u32"],
  subtract: ["u64", "u64", "u32"],
  scale: ["u64", "u64", "u32"],
  scale_const: ["u64", "u32", "u32"],
  chain: ["u64", "u64", "u64", "u64", "u32"],
}, arch, {add: "u64", subtract: "u64", scale: "u64", scale_const: "u64", chain: "u64"});
const top = 2n ** 64n - 1n;

// null is None. A refusal traps nowhere: a trap would throw out of call.
function same(name, args, want) {
  const [some, ns] = [0, 1].map(part => lib.call(name, ...args, part));
  assert.deepEqual([some, ns], want === null ? [0n, 0n] : [1n, want], name + "(" + args + ")");
}

// The reference: unbounded BigInt results, kept only when they fit in u64.
const fit = n => n >= 0n && n <= top ? n : null;
const reference = {add: (a, b) => a + b, subtract: (a, b) => a - b, scale: (a, b) => a * b};
const outcomes = {};
function check(a, b) {
  for (const [name, f] of Object.entries(reference)) {
    const want = fit(f(a, b));
    same(name, [a, b], want);
    const key = name + (want === null ? " none" : " some");
    outcomes[key] = (outcomes[key] ?? 0) + 1;
  }
}

// Anchors written out by hand, independent of the reference.
for (const [name, a, b, want] of [
  ["add", 0n, 0n, 0n],
  ["add", 4294967295n, 1n, 4294967296n],
  ["add", 18446744073709551614n, 1n, 18446744073709551615n],
  ["add", 18446744073709551615n, 1n, null],
  ["add", 9223372036854775808n, 9223372036854775808n, null],
  ["add", 18446744073709551615n, 18446744073709551615n, null],
  ["subtract", 0n, 0n, 0n],
  ["subtract", 0n, 1n, null],
  ["subtract", 4294967296n, 1n, 4294967295n],
  ["subtract", 4294967296n, 4294967297n, null],
  ["subtract", 18446744073709551615n, 18446744073709551615n, 0n],
  ["subtract", 18446744073709551614n, 18446744073709551615n, null],
  ["scale", 18446744073709551615n, 0n, 0n],
  ["scale", 0n, 18446744073709551615n, 0n],
  ["scale", 1500000000n, 2n, 3000000000n],
  ["scale", 4294967295n, 4294967297n, 18446744073709551615n],
  ["scale", 4294967296n, 4294967296n, null],
  ["scale", 9223372036854775808n, 2n, null],
  ["scale", 6148914691236517205n, 3n, 18446744073709551615n],
  ["scale", 6148914691236517206n, 3n, null],
]) same(name, [a, b], want);

// Every ordered pair of values around the powers of two, the time units and
// the ends of the range.
const edges = new Set();
const near = v => { for (const n of [v - 1n, v, v + 1n]) if (fit(n) !== null) edges.add(n); };
for (const bit of [0n, 1n, 8n, 16n, 31n, 32n, 33n, 48n, 63n, 64n]) near(2n ** bit);
for (const unit of [1000n, 1000000n, 1000000000n, 60000000000n, 3600000000000n]) near(unit);
near(top / 3n);
for (const a of edges) for (const b of edges) check(a, b);

// Both sides of each limit, found from the first operand: the last sum and
// product that fit, the first that do not, and equal or nearly equal pairs.
function limits(a) {
  const most = a ? top / a : 0n;
  for (const b of [top - a, top - a + 1n, a, a - 1n, a + 1n, most, most + 1n]) {
    if (fit(b) !== null) { check(a, b); check(b, a); }
  }
}
edges.forEach(limits);

// Random operands of every width, so products fall on both sides of 2^64.
let seed = 0x9e3779b97f4a7c15n;
function next() {
  seed = (seed * 6364136223846793005n + 1442695040888963407n) & top;
  return seed ^ (seed >> 32n);
}
const random = () => { const width = next() % 65n; return next() & (2n ** width - 1n); };
for (let i = 0; i < 4000; ++i) check(random(), random());
for (let i = 0; i < 500; ++i) limits(random());
for (const name in reference) for (const kind of [" some", " none"]) {
  assert.ok(outcomes[name + kind] > 1000, "too few cases of " + name + kind + ": " + outcomes[name + kind]);
}

[0n, 1n, 2n, 1000n, 4294967296n, top].forEach((by, i) => {
  const most = by ? top / by : top;
  for (const a of [...edges, most, most + 1n]) {
    if (fit(a) !== null) same("scale_const", [a, i], fit(a * by));
  }
});

// Each step can be the one that refuses, and a refusal is never undone.
function chain(a, b, by, c) {
  let want = fit(a + b);
  if (want !== null) want = fit(want * by);
  if (want !== null) want = fit(want - c);
  same("chain", [a, b, by, c], want);
}
same("chain", [1000n, 500n, 2n, 1n], 2999n);
same("chain", [top, 1n, 0n, 0n], null);
same("chain", [top, 0n, 2n, top], null);
same("chain", [1n, 1n, 1n, 3n], null);
same("chain", [top - 1n, 1n, 1n, top], 0n);
for (let i = 0; i < 1000; ++i) {
  const [a, b] = [random(), random()];
  const by = a + b ? random() % (top / (a + b) + 2n) : random();
  const product = (a + b) * by;
  for (const c of [0n, random(), product, product + 1n]) if (fit(c) !== null) chain(a, b, by, c);
}
`

// A duration is u64 nanoseconds whatever the width of usize, so both targets
// must accept and refuse the same operands.
func TestWasmDurationArithmetic(t *testing.T) {
	testWasmStdLibrary(t, wasmDurationArithmeticLibrary, wasmDurationArithmeticHost)
}
