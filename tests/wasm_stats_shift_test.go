package tests

import "testing"

// Wasm regression for stats.Summary and stats.Covariance on streams whose mean
// moves by less than half an ulp per observation. A mean rounded to one f64
// then stays put, and every later deviation is measured from the wrong place.
// Both accumulators must stay accurate pushed one at a time and merged in
// chunks, on wasm32 and wasm64.
const wasmStatsShiftLibrary = `module lib
import "std/stats"

func or_nan(v: Option[f64]) -> f64 {
    match v {
        Some(x) => return x
        None => return 0.0f64 / 0.0f64
    }
}

// Each record is eight f64s: Summary count, mean, m2, population and sample
// variance of xs, then Covariance count, population and sample of (xs, ys).
// An absent result is NaN.
contract { requires "recs addresses 8*(at+1) aligned f64s" }
func record(s: stats.Summary, c: stats.Covariance, at: usize, recs: RawPtr[f64]) {
    base := at * 8usize
    unsafe {
        with o := ptr_edit_seq(recs, base + 8usize) {
            o[base] = f64(s.count())
            o[base + 1usize] = or_nan(s.mean())
            o[base + 2usize] = s.m2()
            o[base + 3usize] = or_nan(s.population_variance())
            o[base + 4usize] = or_nan(s.sample_variance())
            o[base + 5usize] = f64(c.count())
            o[base + 6usize] = or_nan(c.population_covariance())
            o[base + 7usize] = or_nan(c.sample_covariance())
        }
    }
}

// Records the state after every push.
contract { requires "xs and ys each address n aligned f64s, recs addresses 8*n, and none overlap" }
func do_stream(xs: RawPtr[f64], ys: RawPtr[f64], n: usize, recs: RawPtr[f64]) {
    s := stats.Summary.new()
    c := stats.Covariance.new()
    unsafe {
        with x := ptr_view_seq(xs, n) {
            with y := ptr_view_seq(ys, n) {
                for i in 0usize..n {
                    s.push(x[i])
                    c.push(x[i], y[i])
                    record(s, c, i, recs)
                }
            }
        }
    }
}

// Summarizes chunks of the given size separately (the last may be short) and
// folds them, recording the total after every merge. A nonzero swap merges the
// running total into each chunk instead.
contract { requires "size > 0, xs and ys each address n aligned f64s, recs addresses eight per chunk, and none overlap" }
func do_chunks(xs: RawPtr[f64], ys: RawPtr[f64], n: usize, size: usize, swap: u32, recs: RawPtr[f64]) {
    s := stats.Summary.new()
    c := stats.Covariance.new()
    at := 0usize
    k := 0usize
    unsafe {
        with x := ptr_view_seq(xs, n) {
            with y := ptr_view_seq(ys, n) {
                while at < n {
                    end := n
                    if n - at > size { end = at + size }
                    part := stats.Summary.from_slice(x[at:end])
                    pairs := stats.Covariance.new()
                    for i in at..end { pairs.push(x[i], y[i]) }
                    if swap == 0u32 {
                        s.merge(part)
                        c.merge(pairs)
                    } else {
                        s = stats.merge(part, s)
                        pairs.merge(c)
                        c = pairs
                    }
                    record(s, c, k, recs)
                    at = end
                    k = k + 1usize
                }
            }
        }
    }
}

extern "C" func shift_stream(xs: RawPtr[f64], ys: RawPtr[f64], n: usize, recs: RawPtr[f64]) {
    do_stream(xs, ys, n, recs)
}
extern "C" func shift_chunks(xs: RawPtr[f64], ys: RawPtr[f64], n: usize, size: usize, swap: u32, recs: RawPtr[f64]) {
    do_chunks(xs, ys, n, size, swap, recs)
}
`

const wasmStatsShiftHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";

const [path, arch] = process.argv.slice(1);
const word = arch === "wasm64" ? BigInt : Number;
const lib = openLibrary(readFileSync(path), {
  shift_stream: ["usize", "usize", "usize", "usize"],
  shift_chunks: ["usize", "usize", "usize", "usize", "u32", "usize"],
}, arch, {shift_stream: null, shift_chunks: null});

const MAX = 32768, FIELDS = 8;
const xsPtr = lib.reserve(8 * MAX * (2 + FIELDS));
const ysPtr = xsPtr + word(8 * MAX), outPtr = ysPtr + word(8 * MAX);
const memory = (ptr, count) => {
  const v = lib.view(ptr, 8 * count, 8);
  return new DataView(v.buffer, v.byteOffset, 8 * count);
};

// Observations are offset + k for small integers k, and adding a constant
// changes neither a variance nor a covariance. So the exact answers are
//   mean = offset + sum(k)/n,  co-moment = (n*sum(kx*ky) - sum(kx)*sum(ky))/n
// where every sum and product is an integer below 2^53: only the divisions
// round, and the offset never enters a second moment.
const int = v => (assert.ok(Number.isSafeInteger(v)), v);
function references(kx, ky) {
  let sx = 0, sy = 0, sxx = 0, sxy = 0;
  const lo = [Infinity, Infinity], hi = [-Infinity, -Infinity];
  return kx.map((a, i) => {
    const b = ky[i], n = i + 1;
    sx += a; sy += b; sxx += a * a; sxy += a * b;
    [a, b].forEach((v, j) => { lo[j] = Math.min(lo[j], v); hi[j] = Math.max(hi[j], v); });
    const wx = hi[0] - lo[0], wy = hi[1] - lo[1];
    return {
      n, shift: sx / n, wxx: wx * wx, wxy: wx * wy,
      xx: int(int(n * sxx) - int(sx * sx)) / n, xy: int(int(n * sxy) - int(sx * sy)) / n,
    };
  });
}

// The mean may be off by one ulp of the offset. A second moment sums n products
// no larger than the product of the spreads; allow each eight roundings of that
// size. Nothing here grows with the offset, which is the point of the test.
function problem(o, at, want, offset, ulp) {
  const got = Array.from({length: FIELDS}, (_, i) => o.getFloat64(8 * (at * FIELDS + i), true));
  const {n, shift, xx, xy, wxx, wxy} = want, sum = 8 * n * n * 2 ** -53;
  const checks = [
    ["count", got[0], n, 0], ["mean - offset", got[1] - offset, shift, ulp],
    ["m2", got[2], xx, sum * wxx], ["population variance", got[3], xx / n, sum * wxx / n],
    ["sample variance", got[4], n > 1 ? xx / (n - 1) : NaN, sum * wxx / (n - 1)],
    ["pair count", got[5], n, 0], ["population covariance", got[6], xy / n, sum * wxy / n],
    ["sample covariance", got[7], n > 1 ? xy / (n - 1) : NaN, sum * wxy / (n - 1)],
  ];
  const bad = checks.filter(([, g, w, tol]) => Number.isNaN(w) ? !Number.isNaN(g) : !(Math.abs(g - w) <= tol));
  return bad.map(([name, g, w, tol]) => name + " " + g + " want " + w + " +/- " + tol).join("; ");
}

// Every case runs, so the count shows how many paths lose precision. Each path
// reports its first bad record.
const failures = [];
function check(label, offsets, ulp, kx, ky, sizes) {
  const n = kx.length, want = references(kx, ky);
  assert.ok(n <= MAX);
  [[xsPtr, kx, offsets[0]], [ysPtr, ky, offsets[1]]].forEach(([ptr, ks, offset]) => {
    const dv = memory(ptr, n);
    ks.forEach((k, i) => {
      // The input itself must be exact, or the reference describes other data.
      assert.equal(BigInt(offset + k), BigInt(offset) + BigInt(k));
      dv.setFloat64(8 * i, offset + k, true);
    });
  });
  const run = (path, count, last, call) => {
    lib.view(outPtr, 8 * FIELDS * count, 8).fill(0xa5);
    call();
    const o = memory(outPtr, FIELDS * count);
    for (let i = 0; i < count; ++i) {
      const bad = problem(o, i, want[last(i)], offsets[0], ulp);
      if (bad) { failures.push(label + ", " + path + ", n=" + (last(i) + 1) + ": " + bad); return; }
    }
  };
  run("push", n, i => i, () => lib.call("shift_stream", xsPtr, ysPtr, word(n), outPtr));
  for (const size of sizes) for (const swap of [0, 1]) {
    run("chunks of " + size + (swap ? " swapped" : ""), Math.ceil(n / size), i => Math.min(n, (i + 1) * size) - 1,
      () => lib.call("shift_chunks", xsPtr, ysPtr, word(n), word(size), swap, outPtr));
  }
  return want[n - 1];
}

// 16384 copies of the offset, then 16384 copies of the offset plus one. At 1e12
// an ulp is 2^-13, so each step of at most 1/16385 is under half an ulp.
const HALF = 16384;
const step = d => Array.from({length: 2 * HALF}, (_, i) => i < HALF ? 0 : d);
for (const [ox, oy, dx, dy] of [
  [1e12, 1e12, 1, 1], [1e12, -1e12, -1, 1], [-1e12, 1e12, 1, -3], [1e12, 0, 1, 2], [0, 1e12, 2, 1],
]) {
  const label = "step " + [ox, oy, dx, dy];
  const last = check(label, [ox, oy], 2 ** -13, step(dx), step(dy), [1, 7, 1024, HALF, 2 * HALF]);
  // By hand: M2 = d^2 * a*b/(a+b) with a = b = 16384.
  assert.deepEqual([last.shift, last.xx, last.xy], [dx / 2, dx * dx * 8192, dx * dy * 8192], label);
}

// At 1e16 an ulp is 2, so the mean 1e16+1 of this pair is not an f64 at all.
for (const sign of [1, -1]) {
  const pair = [0, 2 * sign], label = "pair " + pair;
  const last = check(label, [sign * 1e16, sign * 1e16], 2, pair, pair, [1, 2]);
  assert.deepEqual([last.shift, last.xx, last.xy], [sign, 2, 2], label);
}
check("reversed pair", [1e16, 1e16], 2, [2, 0], [2, 0], [1, 2]);

// Longer streams at 1e16, where the exact mean is almost never an f64.
const make = (n, f) => Array.from({length: n}, (_, i) => f(i));
for (const n of [3, 64, 1000]) {
  const wave = make(n, i => 2 * (i % 2)), ramp = make(n, i => 2 * (i % 7)), fall = ramp.map(k => 12 - k);
  check("alternating " + n, [1e16, 1e16], 2, wave, wave, [1, 2, 3, 32]);
  check("ramps " + n, [1e16, -1e16], 2, ramp, fall, [1, 2, 5, 32]);
}

assert.ok(failures.length === 0, failures.length + " paths lose precision, first 20:\n" + failures.slice(0, 20).join("\n"));
`

func TestWasmStatsShift(t *testing.T) {
	testWasmStdLibrary(t, wasmStatsShiftLibrary, wasmStatsShiftHost)
}
