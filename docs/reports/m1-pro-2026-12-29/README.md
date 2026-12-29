# kern on Apple M1 Pro · 29 December 2026

Revision `00f6ab080b913b446796210d61560da0b955114d`, AC power, 10 cores,
32 GiB. The [execution report](REPORT.md) and [compile report](COMPILE_SPEED.md)
are the original harness output from the six-language run. All 13 workload
checksums and three failure paths matched [the protocol](../../../bench/CHECKSUMS.md).
Round-start load ranged from 2.39 to 3.38. Apple Clang 21.0.0 and Go 1.27.5
differ from the pinned 23.1.4 and 1.27.3. Rust was 1.99.0 and Blood was
0.0.26. The harness skipped [Rattle](../../../bench/rattle/README.md) on macOS arm64.

## Compilation

Median of three builds of a generated program at scale 1 (20,304 lines of
kern and 20,485 lines of Blood). The same workload produced the same checksum.
The harness uses fresh Blood packages with the object cache disabled. kern
can reuse its compiled C runtime. These are clean application builds.
Incremental edits and large multi-module projects remain unmeasured.

| Task | kern | Blood | Blood time / kern time |
| --- | ---: | ---: | ---: |
| Check | 64.5 ms | 237.0 ms | 3.67× |
| Debug build | 241.1 ms | 805.2 ms | 3.34× |
| Release build | 778.0 ms | 3,110 ms | 4.00× |

## Release throughput

Across the 13 workloads kern averaged **1.26×** Blood's throughput by
equal-weight geometric mean. The median ratio was **1.13×**. Nine individual
intervals were above parity and two below. The write-ahead log and packet
parser intervals crossed parity. To match Blood's point estimates kern would
need about 23% more queue throughput and 4% more hash-table throughput.

These ratios use the main release implementation per language and ten
[paired rounds](throughput.csv) from the execution log. The log rounds rates to 0.1 Mops/s,
so the estimates are approximate. The interval uses Student's t on the
log ratios with nine degrees of freedom, calculated separately per workload.
The implementations differ in layout, arithmetic and sampling. Results
describe these programs on this host.

| Workload | kern / Blood | 95% interval |
| --- | ---: | ---: |
| `lock_free_queue` | 0.811× | 0.730–0.900 |
| `hash_table` | 0.959× | 0.938–0.980 |
| `wal` | 0.994× | 0.987–1.001 |
| `packet_parser` | 1.006× | 0.983–1.029 |
| `page_frame_allocator` | 1.032× | 1.023–1.042 |
| `buffer_pool` | 1.054× | 1.024–1.084 |
| `arena_ast` | 1.134× | 1.032–1.247 |
| `btree` | 1.151× | 1.128–1.176 |
| `vector` | 1.168× | 1.048–1.301 |
| `lock_protected_map` | 1.818× | 1.658–1.993 |
| `ring_buffer` | 1.930× | 1.906–1.955 |
| `thread_pool` | 2.038× | 2.006–2.070 |
| `intrusive_run_queue` | 2.082× | 2.067–2.098 |

## C and Rust targets

The harness picks the faster C or Rust row for throughput and the smaller
one for peak RSS separately. The 90% throughput target was met by nine
workloads. `vector` and `lock_free_queue` missed. `hash_table` and `arena_ast`
were inconclusive. Twelve workloads met the 110% memory target. The B-tree
used 1.23× C's peak RSS.

## Reproduction

Run sequentially in a checkout at the revision above with the compilers on
`PATH`. Each command writes a new report in the temporary directory.

```bash
out=$(mktemp -d)
go run ./bench/harness -runs 10 -max-load 3.5 -load-wait 5m -out "$out/REPORT.md"
go run ./bench/compile_stress -scale=1 -runs=3 -out "$out/COMPILE_SPEED.md"
```

## Queue follow-up

The results above describe the unmodified revision. The following tests
compare a change to kern's **benchmark instrumentation**. The compiler,
queue algorithm, atomic orderings, and timing window all stayed the same.

Originally each pop decremented a sample counter. The revised sampler
compares the operation index with the next sample position and advances
that position only when recording a latency. An instrumented local check
confirmed that both versions timed the same 4,096 operations, from index
0 through 7,997,535 in steps of 1,953, for both normal and failure-path
programs in debug and release. The timer still includes the wait for data.

In an initial 72-round comparison, switching the sampler improved measured
throughput by 26.8%. Polling for progress in the retry loops gave no clear
gain, so those loops stayed unchanged.

A [separate 64-round comparison](queue.csv) rotated the four binaries through
each position 16 times and reversed direction after each rotation. Load
ranged from 2.34 to 2.47. All 256 observations matched the expected checksum
for eight million operations. The median of per-run p99 latencies was 42 ns
for every variant.

| Binary | Mean Mops/s | Revised kern throughput divided by this row, paired 95% interval |
| --- | ---: | ---: |
| Original kern (`base`) | 396.49 | 1.325× [1.248, 1.407] |
| Revised kern (`sample`) | 528.68 | 1.000× |
| Blood | 435.13 | 1.224× [1.136, 1.319] |
| C | 554.84 | 0.968× [0.889, 1.054] |

The revised result exceeds Blood on this workload. The interval against C
still crosses the project's 90% threshold. The ratios use the geometric
mean of the 64 per-round ratios, which can differ from dividing the two
arithmetic means. The normal and failure-path checksums remain
`9933137394116826624` and `16524715534916428288` with 1,024 failed pushes
in the latter.

## Hash-table follow-up

In the original benchmark each entry moved during a resize called the full
insert operation, which checked whether to grow again. A doubled table
cannot reach the 75% growth threshold during that transfer. The revised
implementation splits out the slot write and probe so the transfer bypasses
the redundant growth check. Ordinary insertions still check capacity. The
layout, probe order, resize threshold, and latency sampler are unchanged.

In [24 balanced rounds](hash.csv) the revised program (`split`) delivered
13.47 Mops/s, up from 12.85 Mops/s (`base`). Blood also averaged 13.47 Mops/s,
and C averaged 14.32 Mops/s. Load ranged from 1.88 to 2.13. All 144 runs
processed five million operations with checksum `2076684288481931776`.

| Revised throughput divided by | Paired ratio | 95% interval |
| --- | ---: | ---: |
| Original kern | 1.049× | 1.036–1.062 |
| Blood | 1.000× | 0.991–1.009 |
| C | 0.941× | 0.928–0.954 |

The two other candidates used the next-index sampler alone (`sample`) or
together with the resize change (`split-sample`). Combining them gave no
measurable advantage over the resize change alone. These figures measure
the benchmark implementations. The compiler and standard library were
unchanged in both follow-ups.
