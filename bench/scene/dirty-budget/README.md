# How many dirty range merges are worth trying?

Follow-up to dirty-merge at 33e42dba. From the repository root run

```sh
node --test bench/scene/dirty-budget/dirty.test.mjs
node bench/scene/dirty-budget/bench.mjs
```

Both build the checkout's compiler (or use KERN) and a release wasm32 module.
All policies track eight sorted spans in the same 72-byte plan. On overflow,
join the closest pair among nine spans, breaking ties to the left. Once the
frame's budget is spent, the next overflow triggers a full write. Full starts
with zero merges. Unlimited allows one per edit. Covering half the batch,
including gaps, always triggers a full write. Stores continue after fallback.

## Local measurements

Base 0d716eba, Node 26.15.1, 4,096 matrices. Median µs/frame over 15 rounds
after five warmups, rotating policy order. Each sample alternates prepared
word-12 edits for 8,192 calls (512 for alternating at 4,096). Includes JS/Wasm
calls, stores and planning through publication. Excludes replay and GPU work.

| Pattern | Full | 1 | 4 | 8 | Unlimited | Smallest successful budget and payload |
| --- | ---: | ---: | ---: | ---: | ---: | --- |
| Clustered 9 | 0.040 | 0.061 | 0.062 | 0.061 | 0.062 | 1 → 640 B |
| Clustered 12 | 0.045 | 0.070 | 0.149 | 0.150 | 0.150 | 4 → 1,024 B |
| Clustered 16 | 0.049 | 0.072 | 0.156 | 0.246 | 0.243 | 8 → 1,536 B |
| Clustered 32 | 0.061 | 0.084 | 0.171 | 0.267 | 0.638 | Unlimited → 3,584 B |
| Scattered 32 | 0.085 | 0.110 | 0.202 | 0.307 | 0.515 | All full |
| Alternating | 2.783 | 2.823 | 2.875 | 2.955 | 23.046 | All full |

Clustered uses prefixes of a permutation of every other matrix in the first
64. Scattered spreads the same permutation across the batch. Alternating
visits every other matrix in order. Successful policies all publish the same
eight slices per row. Fallback sends one 262,144-byte slice.

I'd try eight merges for mixed workloads. It costs 0.172 µs over Full on
alternating and saves 260,608 bytes on clustered 16. Clustered 32 needs 24
merges, so even eight loses all savings. Measure actual upload costs before
choosing a default.

The runner prints timings, bytes and runs at 256 and 4,096 matrices. Tests
compare persistent slice-only receivers and producers against full replay
after every pattern and 300 seeded frames per size. A separate set model
checks span choices, alongside explicit budget boundary and reset tests.
