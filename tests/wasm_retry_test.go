package tests

import "testing"

// Every number crosses the boundary as an argument, so that release builds
// cannot fold the work away. Node works out each answer again with BigInt.
const wasmRetryLibrary = `module lib
import "std/backoff"
import "std/rand"
import "std/ratelimit"
import "std/time"

// jittered is the delay after skip others. Seed 0 instead starts the generator
// from a chosen state, which reaches the ends of the widest range.
extern "C" func jittered(seed: u64, state: u64, first: u64, limit: u64, skip: u32) -> u64 {
    r := rand.Rng.seeded(seed)
    if seed == 0u64 { r = rand.Rng.from_state([1u64, state, 0u64, 0u64]) }
    match backoff.Backoff.new(time.nanos(first), time.nanos(limit)) {
        Ok(b) => {
            for i in 0u32..skip { discard := b.next_jittered(r) }
            return b.next_jittered(r).as_nanos()
        }
        Err(e) => trap_kind(explicit)
    }
}

func at(ns: u64) -> time.Instant { return time.Instant { ns: ns } }

// grab is 0 for refused, 1 for taken and 2 for a backward timestamp.
func grab(b: edit[ratelimit.Bucket], now: u64, n: u64) -> u64 {
    match b.try_take(at(now), n) {
        Ok(taken) => { if taken { return 1u64 } }
        Err(e) => return 2u64
    }
    return 0u64
}

// bucket takes na at a and nb at b, then looks at now. Word 0 is both takes, 16
// if now is backward and 32 if n never come; 1 is the tokens and 2 the wait.
extern "C" func bucket(rate: u64, period: u64, cap: u64, start: u64, a: u64, na: u64, b: u64, nb: u64, now: u64, n: u64, word: u32) -> u64 {
    match ratelimit.Bucket.new(rate, time.nanos(period), cap, at(start)) {
        Ok(q) => {
            first := grab(q, a, na)
            words := [first + grab(q, b, nb) * 4u64, 0u64, 0u64]
            match q.available(at(now)) {
                Ok(tokens) => words[1usize] = tokens
                Err(e) => words[0usize] = words[0usize] + 16u64
            }
            match q.wait(at(now), n) {
                Ok(found) => {
                    match found {
                        Some(d) => words[2usize] = d.as_nanos()
                        None => words[0usize] = words[0usize] + 32u64
                    }
                }
                Err(e) => {}
            }
            return words[usize(word)]
        }
        Err(e) => trap_kind(explicit)
    }
}
`

const wasmRetryHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";
const [path, arch] = process.argv.slice(1);
const lib = openLibrary(new WebAssembly.Module(readFileSync(path)), {
  jittered: [...Array(4).fill("u64"), "u32"], bucket: [...Array(10).fill("u64"), "u32"],
}, arch, {jittered: "u64", bucket: "u64"});
const top = 2n ** 64n - 1n;
// Credit is counted in 1/period of a token, without reducing the rate.
function check(rate, period, cap, start, a, na, b, nb, now, n) {
  let credit = cap * period, last = start, state = 0n;
  const level = t => { const c = credit + (t - last) * rate; return c < cap * period ? c : cap * period; };
  for (const [t, want, unit] of [[a, na, 1n], [b, nb, 4n]]) {
    if (t < last) { state += 2n * unit; continue; }
    [credit, last] = [level(t), t];
    if (want * period <= credit) { credit -= want * period; state += unit; }
  }
  let have = 0n, wait = 0n;
  if (now < last) state += 16n;
  else {
    have = level(now) / period;
    const owed = n * period - level(now);
    if (owed > 0n) wait = (owed + rate - 1n) / rate;
    if (n > cap || now + wait > top) { wait = 0n; state += 32n; }
  }
  const args = [rate, period, cap, start, a, na, b, nb, now, n];
  const got = [0, 1, 2].map(word => lib.call("bucket", ...args, word));
  assert.deepEqual(got, [state, have, wait], "bucket " + args);
  return got;
}
// 3 tokens per 7 ns, ending on the last Instant: 9/7 refuses 2 and keeps the 2/7.
assert.deepEqual(check(3n, 7n, 5n, top - 5n, top - 5n, 5n, top - 2n, 2n, top - 1n, 2n), [1n, 1n, 1n]);
// Drain the bucket and request a full period of tokens after spending
// the whole tokens earned in 1 ns. At 7/3 the remaining 1/3 token saves
// no whole nanoseconds. At 3/7 the remaining 3/7 token saves exactly one.
assert.deepEqual(check(7n, 3n, 7n, 0n, 0n, 7n, 1n, 2n, 1n, 7n), [5n, 0n, 3n]);
assert.deepEqual(check(3n, 7n, 3n, 0n, 0n, 3n, 1n, 0n, 1n, 3n), [5n, 0n, 6n]);
// A token due on the last Instant comes; one due 1 ns later never does.
assert.deepEqual(check(1n, 10n, 1n, top - 10n, top - 10n, 1n, top - 10n, 1n, top - 10n, 1n), [1n, 0n, 10n]);
assert.deepEqual(check(1n, 10n, 1n, top - 9n, top - 9n, 1n, top - 9n, 1n, top - 9n, 1n), [33n, 0n, 0n]);
// The whole range of time passes, at once or nearly.
assert.deepEqual(check(1n, 1n, top, 0n, 0n, top, 0n, 1n, top - 1n, top), [1n, top - 1n, 1n]);
check(1n, top / 2n, 3n, 0n, 0n, 3n, 1n, 1n, top, 3n);
for (const [rate, period] of [[3n, 7n], [7n, 3n], [6n, 14n]])
  for (let i = 0n; i < 1296n; ++i) {
    const [a, b, now, n] = [i / 216n, i / 36n % 6n, i / 6n % 6n, i % 6n].map((x, k) => k < 3 ? top - 2n * x : x);
    check(rate, period, 4n, top - 9n, a, 4n, b, 2n, now, n);
  }

// The native fixture backoff_delay has the same delays for seed 1.
[37889253n, 196735090n, 245738668n, 766122182n, 135008560n].forEach((want, skip) => assert.equal(lib.call("jittered", 1n, 0n, 100000000n, 1000000000n, skip), want));
// Every seeded delay is in range, and seeds reach both ends of each range.
const ends = new Set();
for (let seed = top; seed > top - 64n; --seed)
  [1n, 2n, 4n, 5n].forEach((most, skip) => {
    const got = lib.call("jittered", seed, 0n, 1n, 5n, skip);
    assert.ok(got <= most, "jittered " + [seed, skip, got]);
    if (got === 0n || got === most) ends.add(most + ":" + got);
  });
assert.equal(ends.size, 8);
// States worked back from the draws 0 and top.
for (const [state, limit, want] of [[0n, top, 0n], [5748594724359139783n, top, top], [5748594724359139783n, top - 1n, 0n]])
  assert.equal(lib.call("jittered", 0n, state, limit, limit, 0), want);
`

func TestWasmRetry(t *testing.T) {
	testWasmStdLibrary(t, wasmRetryLibrary, wasmRetryHost)
}
