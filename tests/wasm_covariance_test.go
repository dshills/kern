package tests

import "testing"

// Focused Wasm regression for stats.Covariance on wasm32 and wasm64. Pairs
// and split points come from the host, and an exact BigInt reference checks
// every prefix and every merge.
const wasmCovarianceLibrary = `module lib
import "std/stats"

// Each record is [count, flags] in meta and [population, sample] in vals.
// Flags: 1 = is_empty, 2 = has population, 4 = has sample.
contract { requires "meta and vals each address 2*(at+1) aligned slots" }
func record(c: stats.Covariance, at: usize, meta: RawPtr[u64], vals: RawPtr[f64]) {
    flags := 0u64; pop := 0.0f64; sam := 0.0f64
    if c.is_empty() { flags = 1u64 }
    match c.population_covariance() {
        Some(v) => { flags = flags | 2u64; pop = v }
        None => {}
    }
    match c.sample_covariance() {
        Some(v) => { flags = flags | 4u64; sam = v }
        None => {}
    }
    unsafe {
        with m := ptr_edit_seq(meta, at * 2usize + 2usize) {
            m[at * 2usize] = c.count()
            m[at * 2usize + 1usize] = flags
        }
        with v := ptr_edit_seq(vals, at * 2usize + 2usize) {
            v[at * 2usize] = pop
            v[at * 2usize + 1usize] = sam
        }
    }
}

contract { requires "pairs addresses 2*(at+1) aligned f64s" }
func push_pair(c: edit[stats.Covariance], pairs: RawPtr[f64], at: usize) {
    unsafe {
        with p := ptr_view_seq(pairs, at * 2usize + 2usize) { c.push(p[at * 2usize], p[at * 2usize + 1usize]) }
    }
}

contract { requires "ends addresses at+1 aligned usizes" }
func end_at(ends: RawPtr[usize], at: usize) -> usize {
    unsafe {
        with e := ptr_view_seq(ends, at + 1usize) { return e[at] }
    }
}

// Records the empty accumulator, then the state after every push.
extern "C" func cov_stream(pairs: RawPtr[f64], n: usize, meta: RawPtr[u64], vals: RawPtr[f64]) {
    c := stats.Covariance.new()
    record(c, 0usize, meta, vals)
    for i in 0usize..n {
        push_pair(c, pairs, i)
        record(c, i + 1usize, meta, vals)
    }
}

// Accumulates [ends[k-1], ends[k]) separately for every k and folds the parts.
// A nonzero swap merges the running total into each part instead.
extern "C" func cov_split(pairs: RawPtr[f64], ends: RawPtr[usize], parts: usize, swap: u32, meta: RawPtr[u64], vals: RawPtr[f64]) {
    total := stats.Covariance.new()
    at := 0usize
    for k in 0usize..parts {
        end := end_at(ends, k)
        part := stats.Covariance.new()
        while at < end {
            push_pair(part, pairs, at)
            at = at + 1usize
        }
        if swap == 0u32 {
            total.merge(part)
        } else {
            part.merge(total)
            total = part
        }
    }
    record(total, 0usize, meta, vals)
}

// Doubles two single pairs separately by merging copies, then merges the two,
// so the last step weighs different means by a large count.
extern "C" func cov_double(pairs: RawPtr[f64], times: u32, meta: RawPtr[u64], vals: RawPtr[f64]) {
    a := stats.Covariance.new()
    b := stats.Covariance.new()
    push_pair(a, pairs, 0usize)
    push_pair(b, pairs, 1usize)
    for i in 0u32..times {
        a2 := a
        b2 := b
        a.merge(a2)
        b.merge(b2)
    }
    a.merge(b)
    record(a, 0usize, meta, vals)
}
`

const wasmCovarianceHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";

const [path, arch] = process.argv.slice(1);
const wide = arch === "wasm64";
const word = wide ? BigInt : Number;
const lib = openLibrary(readFileSync(path), {
  cov_stream: ["usize", "usize", "usize", "usize"],
  cov_split: ["usize", "usize", "usize", "u32", "usize", "usize"],
  cov_double: ["usize", "u32", "usize", "usize"],
}, arch, {cov_stream: null, cov_split: null, cov_double: null});

const MAX = 96, SLOTS = 16 * (MAX + 1);
const pairsPtr = lib.reserve(4 * SLOTS);
const endsPtr = pairsPtr + word(SLOTS), metaPtr = endsPtr + word(SLOTS), valsPtr = metaPtr + word(SLOTS);
const memory = ptr => {
  const v = lib.view(ptr, SLOTS, 8);
  return new DataView(v.buffer, v.byteOffset, SLOTS);
};
function load(pairs) {
  assert.ok(pairs.length <= MAX);
  const dv = memory(pairsPtr);
  pairs.flat().forEach((v, i) => dv.setFloat64(i * 8, v, true));
  for (const ptr of [metaPtr, valsPtr]) lib.view(ptr, SLOTS, 8).fill(0xa5);
}
function read(at = 0) {
  const meta = memory(metaPtr), vals = memory(valsPtr), o = at * 16;
  return {
    count: meta.getBigUint64(o, true), flags: Number(meta.getBigUint64(o + 8, true)),
    pop: vals.getFloat64(o, true), sample: vals.getFloat64(o + 8, true),
  };
}
function split(pairs, ends, swap) {
  load(pairs);
  const dv = memory(endsPtr);
  ends.forEach((e, i) => wide ? dv.setBigUint64(i * 8, BigInt(e), true) : dv.setUint32(i * 4, e, true));
  lib.call("cov_split", pairsPtr, endsPtr, word(ends.length), swap, metaPtr, valsPtr);
  return read();
}

// The reference is exact: every finite f64 is an integer multiple of 2^-1074,
// so n*sum(xy) - sum(x)*sum(y) has no rounding until the final division.
const bits = new DataView(new ArrayBuffer(8));
function exact(v) {
  assert.ok(Number.isFinite(v));
  bits.setFloat64(0, v);
  const raw = bits.getBigUint64(0), e = (raw >> 52n) & 2047n, f = raw & ((1n << 52n) - 1n);
  const m = e ? (f | (1n << 52n)) << (e - 1n) : f;
  return raw >> 63n ? -m : m;
}
// num / den * 2^-2148, by way of a quotient of at least 64 bits.
function ratio(num, den) {
  if (num === 0n) return 0;
  const size = v => v.toString(2).length;
  const up = Math.max(0, 66 + size(den) - size(num < 0n ? -num : num));
  const down = Math.max(0, size(num < 0n ? -num : num) - size(den) - 66);
  const q = (num << BigInt(up)) / (den << BigInt(down));
  const exponent = down - up - 2148;
  // Apply the small factor in two steps so it cannot round to zero before
  // multiplication by the large quotient restores a representable result.
  if (exponent < -1022) return (Number(q) * 2 ** -1022) * 2 ** (exponent + 1022);
  return Number(q) * 2 ** exponent;
}
// Rounding a mean costs up to about n*u*|x|, and that error is multiplied by
// the spread of the other variable. A constant variable allows no error.
function references(pairs) {
  let sx = 0n, sy = 0n, sxy = 0n;
  const lo = [Infinity, Infinity], hi = [-Infinity, -Infinity];
  return [{n: 0}, ...pairs.map((pair, i) => {
    const n = i + 1, big = BigInt(n), [x, y] = pair.map(exact);
    sx += x; sy += y; sxy += x * y;
    pair.forEach((v, k) => { lo[k] = Math.min(lo[k], v); hi[k] = Math.max(hi[k], v); });
    const [wx, wy] = [hi[0] - lo[0], hi[1] - lo[1]];
    const [mx, my] = [0, 1].map(k => Math.max(Math.abs(lo[k]), Math.abs(hi[k])));
    const co = big * sxy - sx * sy;
    return {
      n, pop: ratio(co, big * big), sample: n > 1 ? ratio(co, big * (big - 1n)) : 0,
      tol: wx && wy ? 4 * n * 2 ** -53 * (wx * wy + mx * wy + my * wx) : 0,
    };
  })];
}
const near = (got, want, tol) => Math.abs(got - want) <= tol;
function matches(got, want, label) {
  const {n} = want;
  assert.equal(got.count, BigInt(n), label + " count");
  assert.equal(got.flags, n === 0 ? 1 : n === 1 ? 2 : 6, label + " flags");
  if (n > 0) assert.ok(near(got.pop, want.pop, want.tol), label + " population " + got.pop + " want " + want.pop + " +/- " + want.tol);
  if (n > 1) {
    const tol = want.tol * n / (n - 1);
    assert.ok(near(got.sample, want.sample, tol), label + " sample " + got.sample + " want " + want.sample + " +/- " + tol);
  }
}

let seed = 0x9e3779b97f4a7c15n;
const nextU64 = () => (seed = (seed * 6364136223846793005n + 1442695040888963407n) & 0xffffffffffffffffn);
const unit = () => Number(nextU64() >> 11n) * 2 ** -53;
const noise = () => unit() * 2 - 1;
const below = n => Math.floor(unit() * n);

function check(label, pairs) {
  const want = references(pairs), n = pairs.length;
  load(pairs);
  lib.call("cov_stream", pairsPtr, word(n), metaPtr, valsPtr);
  want.forEach((w, i) => matches(read(i), w, label + " prefix " + i));

  // Every two-way split, then random partitions. Repeated ends are empty parts.
  const plans = Array.from({length: n + 1}, (_, i) => [i, n]);
  plans.push([], [0, 0, n, n], pairs.map((_, i) => i + 1));
  for (let i = 0; i < 12; ++i) {
    plans.push([...Array.from({length: 1 + below(8)}, () => below(n + 1)).sort((a, b) => a - b), n]);
  }
  for (const ends of plans) for (const swap of [0, 1]) {
    matches(split(pairs, ends, swap), want[ends.at(-1) ?? 0], label + " split " + ends + " swap " + swap);
  }
  return want[n];
}

// Known answers that do not depend on the reference above.
for (const [pairs, pop, sample] of [
  [[[1, 2], [2, 4], [3, 6]], 4 / 3, 2],
  [[[1, 8], [2, 6], [3, 4], [4, 2]], -2.5, -10 / 3],
  [[[-1, -5], [-3, -9]], 2, 4],
  [[[-1, 1], [0, -2], [1, 1]], 0, 0],
]) {
  const want = check("anchor " + JSON.stringify(pairs), pairs);
  assert.ok(near(want.pop, pop, 1e-15) && near(want.sample, sample, 1e-15), JSON.stringify([want, pop, sample]));
}

// The population covariance here is the smallest normal binary64 value.
const tiny = 2 ** -510;
const low = check("small normal", [[0, 0], [tiny, tiny]]);
assert.equal(low.pop, 2 ** -1022);
assert.equal(low.sample, 2 ** -1021);

check("empty", []);
for (const pair of [[0, 0], [-3.5, 7.25], [1e300, -1e300], [Number.MIN_VALUE, -Number.MAX_VALUE]]) check("single " + pair, [pair]);

const make = (n, f) => Array.from({length: n}, (_, i) => f(noise(), noise(), i));
for (const n of [2, 3, 17, MAX]) {
  assert.ok(check("positive " + n, make(n, (a, b) => [a, 3 * a + b / 8])).pop > 0);
  assert.ok(check("negative " + n, make(n, (a, b) => [a, -3 * a + b / 8])).pop < 0);
  check("both below zero " + n, make(n, (a, b) => [a * 10 - 50, b * 1000 - 4000]));
  check("uncorrelated " + n, make(n, (a, b) => [a, b]));
  check("mixed scales " + n, make(n, (a, b, i) => [a * 2 ** (i % 40 - 20), b * 2 ** (20 - i % 40)]));
  check("opposite exponents " + n, make(n, (a, b) => [a * 2 ** 400, (a + b) * 2 ** -400]));

  // A constant variable gives exactly zero, even beside huge deviations.
  for (const c of [0, -0.1, 1e17 / 3, -Number.MAX_VALUE]) {
    for (const spread of [1, 2 ** 1023]) {
      for (const pairs of [make(n, a => [c, a * spread]), make(n, a => [a * spread, c])]) {
        const want = check("constant " + c + " spread " + spread + " of " + n, pairs);
        assert.ok(want.pop === 0 && want.tol === 0);
      }
    }
  }
  check("both constant " + n, make(n, () => [0.1, -1e9 / 7]));
}

// Large offsets of either sign. The tolerance must stay far below the answer
// and must reject the cancelling formula mean(xy) - mean(x)*mean(y).
for (const [ox, oy] of [[1e9, 1e9], [-1e9, 3e9], [2 ** 32, -(2 ** 31)]]) {
  for (const sign of [1, -1]) {
    const label = "offset " + [ox, oy, sign];
    const pairs = make(MAX, (a, b) => [ox + a, oy + sign * a + b / 8]);
    const want = check(label, pairs);
    assert.ok(Math.sign(want.pop) === sign && want.tol < Math.abs(want.pop) / 100, label + " tolerance " + want.tol);
    const mean = f => pairs.reduce((sum, p) => sum + f(p), 0) / MAX;
    const naive = mean(p => p[0] * p[1]) - mean(p => p[0]) * mean(p => p[1]);
    assert.ok(!near(naive, want.pop, want.tol), label + " accepts the naive formula");
  }
}

// The difference of the means overflows here, but the covariance does not.
const top = Number.MAX_VALUE;
for (const [pairs, pop] of [
  [[[top, 0.25], [-top, -0.25]], top / 4], [[[0.25, -top], [-0.25, top]], -top / 4],
]) {
  assert.equal(references(pairs)[2].pop, pop);
  for (const ends of [[2], [1, 2]]) for (const swap of [0, 1]) {
    const got = split(pairs, ends, swap);
    assert.ok(got.count === 2n && near(got.pop / pop, 1, 1e-15) && near(got.sample / pop, 2, 2e-15), JSON.stringify([pop, got.pop, got.sample]));
  }
}

// Counts are u64 on both targets. Repeating a sample keeps its population
// covariance; the first count past u64 traps.
const twice = [[1, 8], [3, 2]];
for (const times of [0, 1, 31, 32, 62]) {
  load(twice);
  lib.call("cov_double", pairsPtr, times, metaPtr, valsPtr);
  const got = read(), n = 2n ** BigInt(times + 1);
  assert.deepEqual(got, {count: n, flags: 6, pop: -3, sample: -3 * Number(n) / Number(n - 1n)}, "doubled " + times);
}
load(twice);
assert.throws(() => lib.call("cov_double", pairsPtr, 63, metaPtr, valsPtr), {kind: "overflow"});
`

func TestWasmCovariance(t *testing.T) {
	testWasmStdLibrary(t, wasmCovarianceLibrary, wasmCovarianceHost)
}
