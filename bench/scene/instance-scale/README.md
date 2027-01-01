# WebGPU instance upload crossover

Run from the repository root with recent Node, Chrome and the existing
web-graphics Playwright dependencies. Set WEB_DEPS to an absolute path to
another examples/web-graphics directory if needed. The benchmark loads the
[local planner](../instances/partial.mjs) and records its SHA-256 digest.
The browser runs offline on a temporary file page.

```sh
node --test bench/scene/instance-scale/scale.test.mjs
node bench/scene/instance-scale/bench.mjs > /tmp/scale.json
node bench/scene/instance-scale/report.mjs /tmp/scale.json
```

Omit the report argument for the [recorded samples](results.json). Tested
with Node 26.15.1, Apple M4 Pro, macOS 27.2.1 and Chrome 159.0.8154.113
(Apple Metal 3, non-fallback adapter).

## Method

Adapted from the experiment's submission harness. Alternate two hot arrays
of identity matrices with one translation word toggled per selected matrix.
Center a single block or space runs evenly. Compare one full write against
the original planner with 11 runs allowed (fall back on run 12 or at 50%
changed) and the same planner without limits. All writes target an allocated
vertex buffer. The uncapped path shows the alternative after choosing to
scan. Always-full skips the scan entirely.

Node independently counts actual changes and contiguous runs and replays
writes. Before timing each variant, check submitted bytes and call count in
both directions and copy the entire GPU buffer back for bitwise comparison.
The timed loop has no counters or readbacks. Each sample includes comparison
where applicable, view creation, queue.writeBuffer and any in-call stalls.
Drain between samples outside timing. No draws, scene construction or frame
timing. These numbers measure elapsed CPU submission time, not GPU execution
or physical bus traffic.

Two warmups then 12 paired rounds per case, with each of six method orders
used twice. Each sample averages 512, 128, 32 or 32 updates respectively
as batch size increases. A 0.1 ms clock tick corresponds to 0.20, 0.78,
3.13 or 3.13 µs/update. Report columns give method medians, median of
within-round policy minus full differences, lower and upper half medians
of those differences, strict policy wins, and policy bytes and calls per
update. Quartiles describe spread within one browser session. They are
not confidence intervals. Small differences can reflect clock precision,
GC or queue pressure. Cases run in fixed order on one machine.

## Findings

All 83 cases passed traffic and GPU readback checks (498 comparisons).
**Keep always-full for known dense updates. Avoid a universal 12-run cap.**
The scan is already nearly complete when the twelfth evenly spaced edit
triggers fallback. Paying for both scan and full write lost every paired
round at that boundary, even at 256 where uncapped was close to full.

Median µs/update for 12 separated translation edits. Uncapped issued 12
writes totaling 768 bytes. Policy and full each issued one full write.

| Matrices | Full bytes | Full | Policy | Uncapped | Paired policy overhead [Q1, Q3] |
| ---: | ---: | ---: | ---: | ---: | ---: |
| 256 | 16,384 | 4.88 | 7.81 | 4.88 | +2.83 [2.44, 3.03] |
| 1,024 | 65,536 | 18.75 | 30.86 | 14.84 | +12.11 [10.16, 13.67] |
| 4,096 | 262,144 | 75.00 | 117.19 | 43.75 | +40.63 [39.06, 46.88] |
| 16,384 | 1,048,576 | 356.25 | 537.50 | 171.88 | +189.06 [146.88, 203.13] |

At 11 separated edits policy sent 704 bytes and won 8/12 rounds at 256
and 12/12 at each larger size. Uncapped wins against full for selected
singleton counts show how the crossover moves. These are sampled points,
and increasing the singleton count also increases changed bytes.

| Matrices | Runs (wins out of 12) |
| ---: | --- |
| 256 | 8 (11), 12 (6), 16 (0) |
| 1,024 | 32 (11), 64 (2), 128 (0) |
| 4,096 | 128 (12), 256 (2), 512 (0) |
| 16,384 | 512 (12), 1,024 (12), 2,048 (5) |

Holding changed bytes at 25% isolates fragmentation. At 256, one block
won 12/12 and 11 blocks lost 12/12. At 4,096, one and 11 blocks won
11/12 and 10/12. Splitting into 12 blocks took policy to 118.75 µs
versus 59.38 uncapped and 75.00 full.

For one centered block, policy wins at 37.5% were 1, 6, 9 and 12 of 12
in increasing size order. At one matrix below half, policy sent half the
buffer minus 64 bytes and won 0, 0, 5 and 8 rounds. Both larger sizes'
paired interquartile ranges spanned zero. At exactly half and one above,
policy sent the entire buffer and lost every round at every size. At half
the median paired penalties were 2.34, 8.59, 31.25 and 134.38 µs.

I'd test a size-dependent run budget on sparse batches and use producer
knowledge to skip scanning dense ones. The 50% rule limits partial traffic
but cannot recover scan cost. Retain a fragmentation guard given the losses
at high run counts. Recheck with real draws and other devices before tuning.
