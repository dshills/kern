# Merging dirty instance ranges on overflow

I'd use this for batches known to have localized edits. At 4,096 matrices,
32 clustered edits saved 258,560 bytes for 0.574 µs extra producer time.
Spread the same edit count evenly and both policies sent everything.
Alternating edits cost an extra 24 µs with no savings. For a general default
I'd test a small limit on merges per frame and measure actual upload costs
before adopting it. Eight writes may cost more than one even with fewer bytes.

## Experiment

Adapted from bench/scene/dirty-ranges at 81a31b8f. From the repository root
with Go, recent Node and the wasm32 toolchain, run

~~~sh
node --test bench/scene/dirty-merge/dirty.test.mjs
node bench/scene/dirty-merge/bench.mjs
~~~

Both commands build the checkout's compiler unless KERN points to a binary.
Both policies share the same release wasm32 producer and 72-byte output.
Each store marks a matrix in up to eight sorted half-open spans. Full switches
to a full write on a ninth disjoint span. Merge sorts the new singleton into
nine temporary spans (72 bytes), then joins the pair separated by the fewest
untouched matrices, breaking ties to the left. This minimizes immediate added
bytes. It cannot undo earlier choices. Marks inside a swallowed gap cost no
additional coverage. Both policies switch permanently for the frame to a
full write at half the batch covered, counting gaps. Later stores still land.

## Measurements

Scratch checkout 81a31b8f, Node 26.15.1. Median µs per frame over 11 rounds
after three warmups, reversing policy order each round. Each sample alternates
two prepared sets of word-12 edits for 8,192 calls at 256 or 512 at 4,096.
Timing includes JS/Wasm calls, stores, planning and publication. Tiny differences
near idle are noise. Bytes count final matrix slices at 64 bytes each. Runs
count those slices. Input preparation, headers, replay and GPU work are excluded.

| Matrices | Pattern | Full µs | Merge µs | Full bytes | Merge bytes | Full runs | Merge runs |
| ---: | --- | ---: | ---: | ---: | ---: | ---: | ---: |
| 256 | idle | 0.017 | 0.017 | 0 | 0 | 0 | 0 |
| 256 | one | 0.014 | 0.014 | 64 | 64 | 1 | 1 |
| 256 | repeated | 0.038 | 0.038 | 64 | 64 | 1 | 1 |
| 256 | eight | 0.039 | 0.039 | 512 | 512 | 8 | 8 |
| 256 | nine | 0.035 | 0.063 | 16384 | 2304 | 1 | 8 |
| 256 | lateBridge | 0.050 | 0.094 | 16384 | 2496 | 1 | 7 |
| 256 | earlyBridge | 0.073 | 0.072 | 1536 | 1536 | 8 | 8 |
| 256 | repeatOverflow | 0.133 | 0.321 | 16384 | 1536 | 1 | 8 |
| 256 | clustered32 | 0.063 | 0.632 | 16384 | 3584 | 1 | 8 |
| 256 | scattered32 | 0.062 | 0.429 | 16384 | 16384 | 1 | 1 |
| 256 | alternating | 0.131 | 1.533 | 16384 | 16384 | 1 | 1 |
| 256 | quarter | 0.143 | 0.143 | 4096 | 4096 | 1 | 1 |
| 256 | all | 0.377 | 0.382 | 16384 | 16384 | 1 | 1 |
| 4096 | idle | 0.011 | 0.011 | 0 | 0 | 0 | 0 |
| 4096 | one | 0.014 | 0.014 | 64 | 64 | 1 | 1 |
| 4096 | repeated | 0.032 | 0.032 | 64 | 64 | 1 | 1 |
| 4096 | eight | 0.041 | 0.041 | 512 | 512 | 8 | 8 |
| 4096 | nine | 0.034 | 0.060 | 262144 | 29632 | 1 | 8 |
| 4096 | lateBridge | 0.236 | 0.599 | 262144 | 33216 | 1 | 7 |
| 4096 | earlyBridge | 0.633 | 0.633 | 16896 | 16896 | 8 | 8 |
| 4096 | repeatOverflow | 0.138 | 0.360 | 262144 | 16896 | 1 | 8 |
| 4096 | clustered32 | 0.066 | 0.640 | 262144 | 3584 | 1 | 8 |
| 4096 | scattered32 | 0.085 | 0.449 | 262144 | 262144 | 1 | 1 |
| 4096 | alternating | 2.168 | 26.237 | 262144 | 262144 | 1 | 1 |
| 4096 | quarter | 2.048 | 2.049 | 65536 | 65536 | 1 | 1 |
| 4096 | all | 6.554 | 6.558 | 262144 | 262144 | 1 | 1 |

One and repeated hit the last matrix once or 16 times. Eight runs arrive
in reverse order. Nine are evenly spaced. The bridge cases place nine anchors
one sixteenth of a batch apart and fill the second gap before or after the
last anchor arrives. With late arrival of the fill, Merge has already paid
for the first gap. At 4,096 that leaves 16,320 redundant bytes even though
the final touched set fits in eight runs. RepeatOverflow cycles through the
nine anchors for 128 stores. The two 32-edit cases use the same permutation
with spacing two or one thirty-second of the batch. Alternating visits every
other matrix in order, repeatedly forcing compaction. Quarter and all are
contiguous.

Tests start with synchronized identity matrices. Each persistent receiver
copies only published slices from the final producer array. Every word of
both producer and receiver must match a separate full reference after every
frame, including reversions, signed zero, repeated writes, all timing patterns
and 300 seeded mixed frames per size. A separate set model checks gap choices
and coverage on selected insertion orders. Tracking requires all stores to
pass through the producer and frames to arrive in order.
