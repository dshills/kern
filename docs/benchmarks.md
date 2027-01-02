# Kern benchmarks

[Self-hosting](#kern-builds-kern) · [Compile times](#compile-times) · [Runtime](#runtime-benchmarks) · [Applications](#real-applications)

The compiler, machine and workload vary by study. Compare timings within
each study. Expand the tables beneath the charts for the individual results.

## Kern builds Kern

The [compiler](../selfhost/main.kern) is now one of the programs you can
build, edit and test in Kern. Give it its own source, then ask the new
compiler to do the same. On macOS arm64 and Linux x86-64, the two
generations produced [identical LLVM and identical binaries on each host](self-hosting.md).
The rebuild runs with Go blocked.

What happens when an AI coding agent changes the compiler itself?
We edited the [watch delay](../selfhost/resolve/dev.kern) 16 times on an
M4 Pro. Keeping `kern dev` open cut the median check from **120.43 ms
to 18.72 ms**. Each edit reused 246 syntax trees.

![Kern checking its own source. Median check time fell from 120.43 ms to 18.72 ms in a persistent session.](images/bench-selfhost.svg)

[Reproduce the measurements](reports/selfhost-benchmarks.md) ·
[Compare the two compilers](#comparing-the-compilers) ·
[See what passed on each platform](reports/selfhost-correctness.md#native-release-candidate-assessment)

## Measurements

### Comparing the compilers

**Which part of the build are you waiting for?** On the same 20,304
lines of Kern, a fresh self-hosted process checked the program in
**33.16 ms** against **45.97 ms** for the Go-built reference compiler.
The reference compiler built executables much faster. A clean release
build took **410 ms** with the reference compiler and **17.45 s**
with the self-hosted compiler.

For an agent making repeated edits, keep the compiler open for checks
and run a full build when you need the executable. Use the same compiler
for both sides of a cost comparison.

<details>
<summary>Self-hosted edits and paired compiler timings · M4 Pro, median milliseconds</summary>

| Project | Edits | Fresh CLI | Persistent session | Unchanged request |
| --- | ---: | ---: | ---: | ---: |
| Compiler | 16 | 120.43 | 18.72 | 5.70 |
| Stack tests | 16 | 6.21 | 0.64 | 0.21 |

These are **self-hosted checks**. Each edit changes one numeric literal.
The stack check includes the modified assertion without running it.

| 20,304-line stress program | Self-hosted | Go-built reference |
| --- | ---: | ---: |
| Check | **33.16** | 45.97 |
| Debug build | 1,447.85 | **222.00** |
| Release build | 17,452.85 | **409.87** |

Six pairs per task after one warmup pair. Every measured build printed
`checksum=12749891652333117353`. Both compilers came from `b6e2464`.

[Method and reproduction](reports/selfhost-benchmarks.md) ·
[Edit samples](reports/dev/m4pro-selfhost-rc1.csv) ·
[Compiler samples](reports/dev/m4pro-drivers.csv)

</details>

### Iterating with an AI coding agent

The following edit, six-language build and throughput studies used the
**Go-built reference compiler**. The [self-hosted study](#comparing-the-compilers)
uses different hardware and a newer revision.

A coding agent can keep [`kern dev`](dev.md) running between edits.
When one function changed in a 20,304-line program, the session checked
just that body. On Linux the median check time fell from **35.89 ms to 11.66 ms**.
Rebuilding the executable saved about 6 ms.

![Checking an edit took 3.08 times as long with a fresh Kern process as with a persistent session.](images/bench-edit.svg)

<details>
<summary>View the raw edit times for Linux and macOS</summary>

Median milliseconds from request to reply on the same 20,304-line program.
Each pair checked or built the same edit in alternating order. The timer
includes CLI startup or the session round trip and excludes the source
write and warmup. Both build paths had a warm LLVM object cache.

| Host | Task | Pairs | Fresh CLI (ms) | Persistent session (ms) |
| --- | --- | ---: | ---: | ---: |
| Ryzen 7 9800X3D · Linux | Check | 16 | 35.89 | 11.66 |
| Ryzen 7 9800X3D · Linux | Rebuild | 12 | 120.20 | 114.31 |
| M1 Pro · macOS | Check | 16 | 53.31 | 16.47 |
| M1 Pro · macOS | Rebuild | 12 | 210.52 | 205.01 |

[Method](reports/dev.md#original-agent-requests) ·
[Linux samples](reports/dev/linux.csv) · [macOS samples](reports/dev/m1-pro.csv)

</details>

### Compile times

On an Apple M1 Pro, **the Go-built Kern compiler led debug builds at 241.1 ms**. Go led
release builds at 630.2 ms, followed by Kern at 778.0 ms. All six
programs printed the same checksum. Each chart has its own time scale.

![Median clean build times for six languages, ranked separately for debug and release. Shorter bars are faster.](images/bench-compile.svg)

<details>
<summary>View raw compile times, source sizes and build settings</summary>

| Language | Source lines | Debug (ms) ↓ | Release (ms) ↓ |
| --- | ---: | ---: | ---: |
| Kern | 20,304 | **241.1** | 778.0 |
| C | 16,185 | 283.6 | 17,241 |
| Go | 12,792 | 340.3 | **630.2** |
| C++ | 16,554 | 703.5 | 17,703 |
| Blood | 20,485 | 805.2 | 3,110 |
| Rust | 20,279 | 915.7 | 8,916 |

The [M1 Pro study](reports/m1-pro-2026-12-29/README.md) used Kern
`00f6ab0` on December 29, 2026. Times are medians of three clean
application builds. Compilers could reuse runtime or standard library
artifacts. The [compile report](reports/m1-pro-2026-12-29/COMPILE_SPEED.md)
also records a 6,996 ms Rust release build with one code generation unit.

Only Kern and Blood had a check-only measurement. Without code generation,
Kern took **64.5 ms** and Blood took **237.0 ms**.

</details>

In a [later M1 Pro experiment](reports/llvm-switch.md#clean-release-builds),
Kern built the same release workload in **497.1 ms** after compiler
optimizations. The smaller `kdb` example saw little change on Linux.

### Runtime benchmarks

On the same M1 Pro, programs built by the Go reference compiler had the
highest mean throughput on **5 of 13 workloads**, including
the ring buffer and packet parser. C led on the vector test and C++ led on
the lock-free queue. Each row below sets its fastest implementation to
100%. Small differences can fall within measurement noise.

![Release throughput relative to the fastest language on each workload. Kern led on B-tree, ring buffer, packet parser, intrusive run queue and lock-protected map.](images/bench-runtime.svg)

<details>
<summary>View all 78 throughput measurements in millions of operations per second</summary>

The M1 Pro ran ten interleaved rounds. These are arithmetic means
for each language’s main release program. Bold marks the highest mean
in each row. The chart uses the rounded rates in this table.

| Workload | Kern | C | C++ | Rust | Go | Blood |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Vector | 768.5 | **972.2** | 710.2 | 520.1 | 420.4 | 652.4 |
| Hash table | 13.0 | 14.5 | **14.6** | 13.3 | 11.2 | 13.6 |
| B-tree | **4.1** | 3.9 | 3.8 | 3.9 | 3.4 | 3.6 |
| Arena AST | 110.1 | 96.7 | 82.3 | **112.4** | 50.6 | 97.1 |
| Ring buffer | **787.6** | 390.6 | 742.6 | 752.0 | 234.7 | 407.9 |
| Write-ahead log | 4.9 | 3.7 | 3.6 | **5.2** | 3.6 | 4.9 |
| Packet parser | **60.6** | 56.8 | 55.7 | 54.9 | 22.0 | 60.2 |
| Buffer pool | 18.3 | 18.1 | 18.2 | 18.7 | **22.7** | 17.3 |
| Page frame allocator | 128.6 | 125.2 | 127.0 | **136.2** | 100.5 | 124.5 |
| Intrusive run queue | **53.7** | 52.8 | 53.0 | 53.2 | 46.7 | 25.8 |
| Thread pool | 24.1 | **25.5** | 22.4 | 14.6 | 9.2 | 11.8 |
| Lock-protected map | **33.6** | 30.1 | 27.8 | 24.9 | 10.2 | 18.4 |
| Lock-free queue | 382.3 | 561.9 | **570.5** | 371.3 | 279.2 | 475.8 |

[Full results with 95% confidence intervals, latency and memory use](reports/m1-pro-2026-12-29/REPORT.md) ·
[Reproduce the study](reports/m1-pro-2026-12-29/README.md#reproduction)

</details>

Kern met the [throughput target](../bench/PROTOCOL.md) on **9 of 13**
workloads. The target is 90% of the faster C or Rust implementation,
accounting for uncertainty across rounds. Vector and lock-free queue
missed. Hash table and arena AST were inconclusive.

### Real applications

The **self-hosted compiler** built each Kern tool below. On this M4 Pro,
four of the five finished sooner than their counterparts. Every timed
pair produced identical stdout. The timer includes process startup and
hashing the output.

<details>
<summary>Five application comparisons · median of ten runs, lower is better</summary>

| Task | Self-hosted build | Comparison |
| --- | ---: | ---: |
| Sum a column in 100,000 rows | kawk 11.23 ms | awk 55.77 ms |
| Filter 50,000 JSON records | kq 10.45 ms | jq 35.80 ms |
| Print 885 numbered timeout lines | krg 2.79 ms | ripgrep 3.37 ms |
| Sort 100,000 log lines | ksort 18.52 ms | sort 21.89 ms |
| Decompress gzip | kzip 13.21 ms | gzip 8.21 ms |

[Raw samples](../bench/apps/m4-pro-selfhost.json) ·
[Earlier reference builds](../bench/apps/m4-pro.json) ·
[Reproduce with `kern bench`](../bench/apps/README.md#reproduce)

</details>

[Explore a finite model](stateful-testing.md#explore-every-reachable-state) ·
[Test with a virtual clock](stdlib.md#deterministic-time-in-tests)

### Sorting and gzip

[**Compare 11 workloads**](https://kernlang.org/#sort-gzip) ·
[Sorting study](../bench/apps/README.md#sorting-study) ·
[Gzip study](../bench/apps/README.md#gzip-study)

How much did the optimizations save? In separate 12-round M4 Pro studies
using the Go reference compiler,
`ksort` cut the median time to sort the log from **38.78 to 13.68 ms**.
It beat macOS `sort` on four of five inputs. Only `ksort` had a 256 KiB
budget in the fifth test, where writing temporary files put it behind.

`kzip` cut log compression from **36.91 to 16.83 ms** and decompression
from **14.75 to 8.70 ms**. Both Kern versions produced identical archives.
System `gzip` decompressed all three inputs faster.

<details>
<summary>Compare the previous and optimized builds with macOS tools · median milliseconds</summary>

| Workload | Previous Kern | Updated Kern | macOS |
| --- | ---: | ---: | ---: |
| Sort 100,000 log lines | 38.78 | 13.68 | 19.24 |
| Sort random keys | 27.73 | 12.32 | 17.97 |
| Sort ordered keys | 17.61 | 6.70 | 12.49 |
| Sort keys with a shared 96-byte prefix | 29.11 | 7.28 | 12.85 |
| Sort log with a 256 KiB limit on ksort | 49.02 | 33.37 | 19.40 |
| Compress log | 36.91 | 16.83 | 17.26 |
| Decompress log | 14.75 | 8.70 | 4.13 |
| Compress random bytes | 23.31 | 20.84 | 17.95 |
| Decompress random bytes | 8.53 | 4.55 | 3.09 |
| Compress repeated text | 17.03 | 12.45 | 11.98 |
| Decompress repeated text | 13.69 | 7.15 | 4.41 |

The [driver](../bench/apps/compare.py) rotates launch order after two warmups.
Times include startup and stdout capture. It checks output after timing.
The log compressed to 389,712 bytes with `kzip` and 392,955 with `gzip`.
Repeated text compressed to 7,035 and 2,944 bytes respectively.

[Sort samples](../bench/apps/ksort-m4-pro.json) · [Gzip samples](../bench/apps/kzip-m4-pro.json)

</details>

### krg and ripgrep

[**Explore all 12 searches**](https://kernlang.org/#krg) ·
[Reproduce the study](../bench/apps/krg.md) ·
[Raw samples](../bench/apps/krg-phases/5-three-way.json)

The pattern changes the result. In a separate 21-round M4 Pro study
using the Go reference compiler,
`krg` matched a full-line regex on all 100,000 rows in **7.39 ms**,
down from **24.09 ms** before Kern’s [anchored regex optimization](../std/regex.kern).
Rust’s `rg` took **10.09 ms**. For a sparse regex on 1.6 million rows,
`rg` led at **9.89 ms** against **12.01 ms** for `krg`.

<details>
<summary>Search medians in milliseconds · 21 rounds, lower is better</summary>

| Workload | Previous krg | krg | rg 16.0.0 |
| --- | ---: | ---: | ---: |
| Print numbered matches | 4.11 | 4.08 | 4.71 |
| Rare literal | 10.07 | 10.17 | 9.28 |
| Missing literal | 9.55 | 9.74 | 9.12 |
| Common literal | 36.54 | 36.71 | 35.96 |
| Ignore ASCII case | 11.11 | 11.05 | 13.34 |
| Sparse regex | 11.91 | 12.01 | 9.89 |
| Full-line regex | 24.09 | 7.39 | 10.09 |
| List files | 14.22 | 14.23 | 14.23 |
| Source literal, 1 worker | 49.29 | 47.14 | 38.06 |
| Source literal, 8 workers | 27.57 | 25.52 | 28.18 |
| Source regex, 1 worker | 48.58 | 47.73 | 38.80 |
| Source regex, 8 workers | 25.48 | 27.32 | 28.81 |

The harness rotated launch order after two warmups. Times include startup
and stdout capture. It checked output and exit status after timing, sorting
recursive output by line. Count queries compare counts only. Small gaps
can reflect host load.

</details>

### Kern and Rattle on Linux

[Rattle](../bench/rattle/README.md) targets x86-64 Linux. On a Ryzen 7
9800X3D, it built the stress program faster than Kern's Go reference
compiler in both modes. In the
[seven-language Linux runtime study](reports/mutex-contention.md#scaling-and-verification),
Kern averaged **0.991× Rattle's throughput** across 13 workloads by
geometric mean. Rattle led on eight. Kern reached 71.7% of Rattle's
throughput on the thread pool and 69.2% on the lock-protected map.

<details>
<summary>View the Linux compile times for Kern and Rattle</summary>

| Language | Debug (ms) ↓ | Release (ms) ↓ |
| --- | ---: | ---: |
| Kern | 126.0 | 295.2 |
| Rattle | **22.1** | **166.4** |

These are [medians of 21 builds](reports/llvm-switch/linux-21.md)
with a later Kern compiler. Rattle used `--unproved` to skip proof checking.
Kern ran ownership checks and validated its intermediate representation.

</details>

### Compiler queries and AI agents

**When do compiler queries help agents?** The biggest gains came when
a task depended on knowing which checks the compiler could prove.
In a [bounds-check study](reports/agent-four-arms.md),
three models passed **120 of 150** trials with structured diagnostics
and queries, versus **16 of 150** with text diagnostics alone. Two models
also tried a tailored written guide without queries. Both matched or
beat their results with structured tools. In a
[broader experiment](../bench/agent/REPORT.md), structured tools won only **1 of 10** tasks under the study's scoring rule.
