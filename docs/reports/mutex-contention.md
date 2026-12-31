# One retry before parking a contended mutex

29 December 2026. The largest Linux gaps to Rattle in the previous
seven-language comparison were the thread pool and the lock-protected
map. Both workloads take the same mutex repeatedly from four workers.
On these workloads a short delay saved enough trips into the kernel to
reduce total CPU time and increase throughput. The map paid for some
of that improvement in tail latency.

On 31 December the [Linux x86-64 retry policy changed](optimization-journal.md#space-linux-x86-64-mutex-probes--2026-12-31). The measurements below describe the original single delay.

## Release results

Mean throughput in millions of operations per second. Speedups are paired
geometric means with 95% Student intervals on log ratios. The last column
shows the median of the 24 per-run p99 measurements in microseconds.

| Host | Workload | Original | Updated | Speedup [95% interval] | p99 before → after |
| --- | --- | ---: | ---: | ---: | ---: |
| Ryzen 7 9800X3D | Thread pool | 23.46 | 60.93 | 2.598× [2.568, 2.628] | 2.320 → 2.315 |
| Ryzen 7 9800X3D | Locked map | 31.30 | 79.85 | 2.551× [2.519, 2.583] | 1.535 → 2.055 |
| M1 Pro | Thread pool | 24.20 | 30.61 | 1.266× [1.239, 1.294] | 13.771 → 11.917 |
| M1 Pro | Locked map | 35.72 | 41.67 | 1.166× [1.130, 1.204] | 1.855 → 2.000 |

On Linux the new thread pool reached 72.6% of Rattle's throughput and
the locked map reached 70.1%. The C references averaged 20.64 and 24.87
million operations/s respectively. On M1 Pro, Kern reached 1.195× and
1.425× C. Rattle targets Linux x86-64.

### Where time went

Median user and system CPU milliseconds per process and median voluntary
context switches, measured with child resource usage. Each column is
summarized independently. The M1 Pro reported zero voluntary switches
even for the baseline, so the table omits its switch counts.

| Host | Workload | User ms before → after | System ms before → after | Voluntary switches before → after |
| --- | --- | ---: | ---: | ---: |
| Ryzen 7 9800X3D | Thread pool | 71.58 → 58.68 | 74.75 → 5.42 | 31,293.5 → 4,377 |
| Ryzen 7 9800X3D | Locked map | 248.75 → 176.72 | 221.32 → 9.00 | 50,395 → 729 |
| M1 Pro | Thread pool | 58.72 → 56.70 | 69.02 → 46.07 | — |
| M1 Pro | Locked map | 150.26 → 165.29 | 100.84 → 60.52 | — |

## Waiting policy

The [runtime](../../runtime/hosted/src/rt_sync.c) still attempts the
uncontended acquisition first. After a failed runtime compare-and-swap
it checks for recursive locking. If the failed operation observed
state 1, the arriving thread executes a fixed batch of processor hints
without polling the lock, then tries once to acquire from 0 to 1. The
batch is 160 PAUSE instructions on Linux x86-64 or 2,048 YIELD instructions
on macOS arm64. These are CPU instructions. They do not yield to the OS
scheduler. Other targets keep the original path.

If the retry fails or the first failure observed state 2, the contender
exchanges the state to 2 and parks as before. A returning waiter must
acquire as 2 even when the word is free. Otherwise its release could
leave another waiter asleep. Both condition-variable wait forms enter
this path directly. The layout, owner check, acquire/release ordering,
inline fast path and nonblocking try-lock are unchanged.

The [handoff test](../../runtime/hosted/mutex_test.go) forces a waiter to
register before release, checks the wake obligation and owner, and then
has eight workers increment the protected value 80,000 times in total.

## Measurement

Each host ran 24 rounds per workload after warmup, rotating executable
order and reversing the order of the two Kern builds. The
[Linux timings](mutex-contention/linux.csv) include C and Rattle.
The [M1 Pro timings](mutex-contention/m1-pro.csv) include C.
Columns ending in `_ns` contain elapsed time and `_p99` columns contain
sampled latency, both in nanoseconds. Each round checked 1,000,000 pool
jobs with checksum `14753395421204281632` and 4,000,000 map operations
with checksum `1619761243042050329`. The programs and latency sampling
are unchanged. The load gate was 2.50. Observed round-start loads were
0.89–1.58 on Linux and 1.63–1.99 on the laptop.

Linux used Ubuntu Clang 18.1.3 and Go 1.27.3 with the local loop changes
on top of `617bb9a`. The M1 Pro used Apple Clang 21.0.0 and Go 1.27.5
on `6b0955b`. Each host compared its own baseline with the same runtime
patch. The patched `rt_sync.c` SHA-256 was
`001ce54fa773e71f9778c9c17c4d23f0c1e14fba299092e9656b218e005d71ac`.
The Clang versions differ from the repository pin of 23.1.4. The delay
per instruction depends on the CPU, and the lock offers no fairness
guarantee. These two machines do not establish a universal delay budget.

## Scaling and verification

A separate Linux counter test had each worker increment one protected
integer in a tight loop. Several shorter delays hurt throughput at
16 and 32 workers. With the final runtime, the ratios of median elapsed
times (original / updated) over six alternating pairs were 1.00, 2.07,
2.70, 1.96, 1.03 and 1.02 at 1, 2, 4, 8, 16 and 32 workers respectively.
Holding the lock for a 500 µs sleep gave 1.00× at eight workers. These
short controls check the extremes of contention. Small differences in
them are inconclusive.

The full Linux comparison used ten interleaved rounds across seven
languages. Round-start load was 1.12–1.42. All 13 workload checksums and
three failure paths agreed. Across workloads the equal-weight geometric
mean of the reported Kern/Rattle ratios was 0.991, up from 0.857 in the
earlier suite. Rattle led on eight workloads. The thread pool reached
71.7% of Rattle's throughput and the map reached 69.2% in this run.
The separate 24-round comparison above isolates the runtime change.

The full local Go suite, runtime ABI checks, vet and lint passed. On
Linux, `mutex_counter`, `mutex_parked`, `condvar_handoff` and
`shared_handoff` each passed 30 release runs, three ThreadSanitizer runs
and an AddressSanitizer/UndefinedBehaviorSanitizer run. The M1 Pro
passed all 14 selected fixtures, including the recursive-lock and
condition-variable mismatch traps.
