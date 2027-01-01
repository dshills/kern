# Dirty instance ranges at the Kern producer

For a persistent batch with sparse edits, I'd track writes where the producer
makes them. A single edit at 4,096 matrices took about 0.03 µs to apply and
plan, compared with 13.5 µs when scanning. The decision still depends on
locality. Nine scattered writes triggered a 256 KiB payload for just 576
bytes of matrices. Treat the cap as an experimental parameter.

Run from the repository root with recent Node, Go and the wasm32 build tools.
Both commands build the checkout's compiler unless KERN names another binary.

```sh
node --test bench/scene/dirty-ranges/dirty.test.mjs
node bench/scene/dirty-ranges/bench.mjs
```

## What changes hands

[main.kern](main.kern) models one fixed-size batch after an initial full sync.
Each matrix occupies 16 raw 32-bit words. The benchmark feeds the producer
word offsets and replacement bits. In the tracked path every store marks its
matrix. In the scan path the same stores precede a comparison with the last
frame, stopping at the first different word per matrix. Both use the
[eight-run and half-batch policy](../instances/README.md).

The tracker keeps sorted half-open matrix ranges. A mark can extend, bridge,
insert or do nothing. Repeated writes count once. Search and shifting each
touch at most eight runs. A ninth disjoint run or at least half the batch
covered switches to one full range for the rest of the frame. Later edits
still land. Only the final plan is published. The receiver copies each
range from the final array at byte offset 64 × start.

The two plans can differ. Writing a value back to its original bits leaves
the matrix marked. Even a temporary ninth run can force a full update before
later edits bridge the gaps. Scanning only sees final differences.
[Tests](dirty.test.mjs) replay just the published slices onto persistent
receivers and compare every word with an independent full reference after
each frame. They include signed zero, reversions, boundary edits, overflow,
reset, the timing workloads and 300 seeded mixed frames per size.

This assumes every edit passes through the producer and the receiver applies
each frame in order. Initialization, resizing or losing that synchronization
would require a full refresh. No scene protocol or renderer changes.

## Producer CPU

Apple M4 Pro, Node 26.15.1, release wasm32, checkout 03a9006e. Median µs
per frame. Bytes are planned matrix payloads for either method on these
inputs, excluding headers.

| Matrices | Edits | Tracked µs | Scan µs | Bytes | Runs |
| ---: | --- | ---: | ---: | ---: | ---: |
| 256 | Idle | 0.031 | 0.826 | 0 | 0 |
| 256 | One | 0.027 | 0.846 | 64 | 1 |
| 256 | Repeated | 0.033 | 0.846 | 64 | 1 |
| 256 | Eight | 0.040 | 0.837 | 512 | 8 |
| 256 | Nine | 0.037 | 0.775 | 16,384 | 1 |
| 256 | Quarter | 0.149 | 0.858 | 4,096 | 1 |
| 256 | All | 0.394 | 0.531 | 16,384 | 1 |
| 4,096 | Idle | 0.028 | 13.407 | 0 | 0 |
| 4,096 | One | 0.027 | 13.493 | 64 | 1 |
| 4,096 | Repeated | 0.034 | 13.467 | 64 | 1 |
| 4,096 | Eight | 0.045 | 13.820 | 512 | 8 |
| 4,096 | Nine | 0.035 | 12.053 | 262,144 | 1 |
| 4,096 | Quarter | 2.164 | 13.968 | 65,536 | 1 |
| 4,096 | All | 6.179 | 9.589 | 262,144 | 1 |

[Harness](bench.mjs) alternates two prepared sets of translation values
(word 12). One and repeated target the last matrix once or 16 times.
Eight and nine are scattered, eight in descending order. Quarter and all
are contiguous. The scanner gets precomputed previous snapshots for free.
Each sample times 8,192 calls at 256 matrices or 512 at 4,096. Reverse
method order each round, discard three warmups and take eleven samples.
Times include the JS/Wasm call, edits and plan publication. Small differences
near the idle cost are noise. Input preparation, replay, serialization and
GPU work are excluded. Known idle or fully animated batches could bypass
planning altogether.

## Storage in bytes

| Matrices | Shared current array | Tracked plan | Scan plan + previous array |
| ---: | ---: | ---: | ---: |
| 256 | 16,384 | 72 | 16,456 |
| 4,096 | 262,144 | 72 | 262,216 |

The wasm32 plan has two counters and eight pairs of 32-bit endpoints.
Both paths also use a temporary local plan during the call. The table counts
logical data needed across the producer and output, excluding stack, receiver
and harness fixtures (two 8-byte-per-edit input slots and two alternating
snapshot slots reserved for either mode). A host already retaining an immutable
previous array can reuse it, eliminating the scanner's incremental snapshot
allocation. An in-place producer must otherwise preserve the old bits.
