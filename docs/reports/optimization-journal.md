# Kern performance journal

## 2026-12-31 · Debug object generation

Baseline `0b4ddc0`. Linux x86-64 Ryzen 7 9800X3D, Ubuntu Clang and LLVM 18,
persistent LLVM and LLD helpers enabled. All durations below are wall-clock
medians in milliseconds. The helpers are optional. These are development
results and don't describe default clean builds.

### Starting point

Five measured rounds of [realworld.py](../../bench/dev/realworld.py), one
warmup, scale 1. Clean krg release took 986.91 ms. The generated matched
workload took 154.41 debug and 360.19 release in Kern, 210.35 and 410.34
in Go. Each build used isolated caches and checked program output. This
workload cannot establish compiler self-build parity.

### Rejected partition experiments

The newline-shifting krg edit reused four of eight objects and repaired in
63.12 ms. Grouping by source file with separate shards for caller locations
reused six, but repair took 73.61 ms. The two outstanding jobs were about
19 and 52 ms. Spreading ordinary functions over seven shards left five
dirty units for four workers and repair rose to 84.98 ms. Both experiments
were discarded. The slowest concurrent job matters more than the hit count.

### Remove unreachable helpers before native debug code generation

Each partition includes internal aggregate constructors, drop glue and
vector helpers. Verify the whole module first, then run LLVM globaldce in
the optional debug worker. Preserve external symbols, the existing debug
codegen level and the Clang fallback. Release compilation is unchanged.

Run the krg-edit-test workload six times per worker in alternating order,
three rounds and one warmup per invocation, with the same compiler and LLD
worker. All 18 samples per phase and worker verified four LLVM jobs, four
cache hits, fast linking, eight omitted tests and the expected fail/repair
results. The small [test benchmark](../../bench/dev/selfhost_tests.py)
alternated the two workers for 20 edits per case.

| Linux workload | Original | With globaldce |
| --- | ---: | ---: |
| krg failing edit | 63.74 | 51.36 |
| krg repair | 62.94 | 50.41 |
| 4 tests | 5.294 | 5.179 |
| 64 tests | 6.315 | 6.365 |
| 4 properties, 25 cases each | 16.418 | 15.945 |

The small changes include a 0.05 ms slowdown and need more data to
distinguish them from noise. Focused self-hosted dev tests passed on
Linux and macOS arm64 (M4 Pro, LLVM 23). A three-round Mac smoke run
verified krg edits with a 114.47 ms median repair under concurrent work.
No isolated Mac speedup is claimed. M1 Pro verification is pending.

Remaining work includes cutting the cost of emitting and parsing unused
IR, reducing the number of units affected by source shifts, and measuring
first launch separately from code generation. The krg target is 25 ms
end to end with correct test selection and source locations.

### Skip unrelated tagged constructors in partitioned IR

Extend the declaration pass to mark aggregate step result types for both
local and imported functions. Fallible box initialization also constructs
the nested error. Keep single-unit and WebAssembly emission unchanged.

Linux default Clang path, no persistent helpers, identical sources and
toolchains. Four alternating pairs of krg-edit-test runs with three measured
edits each and one warmup per run. All samples verified the expected tests
and four cache hits. Median failure fell from 76.58 to 69.89 ms and repair
from 76.59 to 68.72 ms. A separate six-round smoke run with globaldce
measured 50.77 ms repair, giving no evidence of an additional worker win.

The new parallel-codegen assertion failed on the original compiler and
passed on Linux and the M4 Pro with the change. Linux dev tests passed.
Trimmed bootstrap emitted identical LLVM across all three compilers,
identical stage 2 and 3 binaries, and passed 158 tests with zero live
allocations. Drop and vector helpers still duplicate across units.

### Smaller debug objects

For native incremental debug builds with an absolute LLVM worker path,
split the existing largest class (192+ functions) into 32 units. The
concurrency cap stays at four. Clang alone retains eight units. The 16,
24, 32 and 48 unit prototypes repaired in roughly 40, 44, 32 and 38 ms.
Both 24 and 48 dirtied five units and required a second wave of work.
Separating library bodies from user code at eight units took 57 ms.

Final Linux comparison against `2390a0c`, both workers enabled. Six
alternating pairs, three measured rounds per session after one warmup.
Median initial krg test time rose from 109.86 to 122.46 ms. Failure
fell from 52.08 to 34.25 ms and repair from 50.92 to 33.14 ms. The
first changed request recovers the startup cost on this workload.
All edits compiled four units with the worker, reused the rest, used
the persistent linker and verified the expected test outcomes. The
absolute 25 ms target remains open. The first M4 Pro smoke run still
exceeded 100 ms for repairs. Larger partitions may be preferable for
workloads with widespread invalidation or repeated helper failures.

Linux dev and parallel tests passed. A new 200-function regression test
on Linux and the M4 Pro checks that a change to one leaf produces the
new result with one new object and no additional worker processes.

### Parallel LLVM text emission

Instrumented Linux repairs spent about 10.7 ms emitting LLVM text,
2.4 ms checking semantics and 12.6 ms compiling and linking objects.
The partition plan is now immutable during emission. Scoped threads claim
indices and publish independent buffers in index order. Thread creation
failure leaves work for the caller. The configured job limit applies.

Against `46c179d` with both helpers, six alternating pairs and 18 measured
edits per phase, median initial krg tests took 112.03 ms (previously
123.92), failure 26.21 (34.20), repair 25.19 (33.43). Both edit phases
remain above 25 ms. Capturing all 32 modules from a common project
path gave byte-identical IR with 1, 2 and 16 jobs. Distinct temporary
project paths correctly change the embedded file names in unit zero.

Linux dev and parallel tests, M4 Pro worker and parallel tests, and
Linux bootstrap passed (identical LLVM, matching stage 2/3, 158 tests
with zero live allocations). Clean release trial medians overlapped
at 989–994 ms, so the change is confined to persistent debug workers.
Separating library units at 32 partitions (29.20 ms repair) and adding
mem2reg after globaldce (26.02 ms) did not improve the result.

### Scheduling and instruction selection trials

On Linux, reassignment by exact body size caused a small edit to invalidate
16 of 32 units (51.19 ms repair). Rounding body sizes to powers of two
reduced invalidation to five units but still cost 30.28 ms. Striping
bodies by source file measured 36.66 ms. Explicit FastISel settings
measured 25.41–25.53 ms and GlobalISel fell back to Clang on all four
changed objects. None was retained.

### Vector growth in release code

The harness previously always built its Go driver. Commit `5e5851d`
adds an explicit compiler path and records its version and digest.
Initial baseline runs used a scratch harness selecting the self-hosted
compiler. Linux has Clang 18, while the repository lock specifies 23.

On x86-64, an ordinary vector append called the whole reservation routine
even when there was space. Forcing all capacity checks inline helped the
vector loop but slowed the ring buffer from about 990 to 708 Mops/s.
Its latency sampler pushes infrequently. Splitting out a cold helper
or adding branch weights failed to recover the loss. Instead request
inlining only for a push immediately preceding an unconditional loop
back edge in optimized native code. The same capacity, overflow and
allocation checks execute. The regression test forces allocation failure
and checks the exact trap kind, path and source span.

Six rotated Linux rounds per workload, using the unmodified benchmark
sources and checking operation counts and checksums in each round.
The figures are median release throughput in millions of operations per
second. The C column uses the harness's Clang build.

| Workload | Before | Loop call site | C |
| --- | ---: | ---: | ---: |
| arena_ast | 103.87 | 107.11 | 80.22 |
| btree | 8.47 | 8.42 | 8.92 |
| buffer_pool | 31.72 | 31.72 | 45.34 |
| hash_table | 16.45 | 16.37 | 22.02 |
| intrusive_run_queue | 70.22 | 70.15 | 70.59 |
| lock_free_queue | 976.82 | 956.17 | 771.49 |
| lock_protected_map | 82.04 | 82.36 | 24.89 |
| packet_parser | 41.51 | 42.48 | 76.35 |
| page_frame_allocator | 169.73 | 169.85 | 166.22 |
| ring_buffer | 990.55 | 989.98 | 685.03 |
| thread_pool | 62.92 | 63.32 | 20.92 |
| vector | 465.09 | 1663.67 | 683.48 |
| wal | 5.40 | 5.40 | 5.61 |

The geometric mean of these median throughput ratios is 1.235 relative
to C. Concurrency dominates the aggregate. Packet parsing, buffer pools
and hash tables remain well behind. The lock-free queue was 2.1% lower
in this run. The vector programs use different sampling loops in C and
Kern, so the before/after Kern comparison is the strongest evidence for
the compiler change. This is a local measurement, not a cross-host claim.

Linux and M4 Pro release ksort and kzip passed the spill, byte-order,
gzip round-trip, member boundary and corruption checks. Focused native
vector and forced allocation failure tests passed on both. The old
compiler emitted different LLVM as expected. Bootstrapping again with
the updated compiler produced identical LLVM at all three stages,
matching stage 2/3 binaries and 158 passing tests with no live allocations.

### Checked unsigned addition and LLVM vectorization

The packet parser's inner loop carried a pair of the index and overflow
bit across the back edge. LLVM 18 left it scalar. An ordinary unsigned
add followed by a comparison of the sum against the left operand detects
exactly the same carry. Keep the trap and location, and never mark the
add as no-wrap. This only changes optimized native emission. The same
source then produced a vector loop in the optimized Linux IR.

Six rotated rounds across all 13 Linux workloads measured 42.50 to
123.49 M packets/s against C at 76.28. The geometric mean of the 13
median throughput ratios against C was 1.337. All operation counts and
checksums matched. The vector result initially appeared 13% slower.
An additional 30 alternating pairs measured 1,544 and 1,542 M pushes/s,
so the apparent slowdown did not repeat. The buffer pool and hash table
still reached only 69% and 75% of C throughput.

The M4 Pro packet smoke test measured 36 to 139 M packets/s in nine
alternating pairs with other work active. Both hosts exercised max plus
zero, zero plus max, and max plus one for u8/u16/u32/u64, checking the
exact overflow diagnostic. Release ksort and kzip passed the application
oracles on both systems.
The Linux rebuild matched all three LLVM outputs and stage 2/3 binaries.
All 158 compiler tests passed with zero live allocations.

### First sub-25 ms Linux krg edit run

After rebuilding from `cd924cb`, eight measured rounds following two
warmups with both persistent helpers gave 24.68 ms failing and 23.64 ms
repaired. Four of 32 units compiled per request and eight tests were
omitted. This clears the median target on this machine with the helpers.
Initial dev tests took 111.97 ms and clean krg release 980.54 ms. The
scale-1 synthetic build measured 153.66 ms debug and 362.77 ms release.
Clean builds remain above target.

### Isolated Apple silicon JIT for application runs

Integrated the opt-in ORC runner with the 32-unit emitter. A separate
process links debug objects in memory and runs once. The entry marker
distinguishes loader failures from program exits. A runner that could
not be executed originally ended the development session. A regression
test now checks that a missing interpreter reports a diagnostic and a
subsequent native request succeeds.

M4 Pro with LLVM and LLD workers, five paired edits per application.
Median native and JIT times in milliseconds were 84.43 and 14.48 for
the small fixture, 122.14 and 49.72 for klisp, 123.27 and 45.71 for
kawk, 110.63 and 26.03 for krg. All 20 edits favored the JIT.
Unchanged krg reruns favored native (5.51 vs 10.40 ms). Keep native
as the default. The JIT does not apply to tests or release builds.
Mac JIT, worker, guided and capture tests and Linux dev tests passed.

### Sorting, gzip and standard library fast paths

Neon's iterative pattern-defeating sort retains a heap fallback. The
insertion shortcut counts shifts to limit wasted work on distant keys.
The independent review caught a valid gzip stream where the final fast
match exhausted input and output slack together. Rechecking capacity
before the tail fixes the trap. Added the reproducer to check_zip.py.
Returning the expanded 20 KiB CRC tables by value made LLVM 23 take
over a minute under concurrent local load. Initializing them in place
built in 0.87 s on M4 Pro and 0.45 s on Linux. These are individual
observations. Investigate large aggregate lowering separately.

Linux release executables, eight alternating pairs after one warmup on
120,000 generated server log lines. Median wall times in ms, old to new,
including pipes and startup. In-memory ksort 12.28 to 10.03, 1 MiB
spill 19.94 to 13.57, kzip compress 49.98 to 40.86, decompress 12.32
to 8.99. Outputs matched the old binaries, Python sorting and gzip
round trips. Discarded an earlier no-argument sort run that invoked the
demo. The spill budget covers chunks, with larger fixed I/O buffers
outside it. Both application oracle suites passed on Linux and macOS.
Other changes include ASCII JSON scanning and decimal conversions.
The delegate ran fixture, differential and sanitizer checks. No overall
runtime claim follows from these application measurements.

### macOS supervisor reuse and M1 Pro baseline

With concurrent tests on the external T9, macOS killed two supervisors
with signal 9. Kernel logs identified signature validation at the new
hard-link path. Using the verified original supervisor path while keeping
fresh observation files passed 30 repetitions of TestSelfhostDevObjects.
The Mac dev, guided and JIT test selection passed. Added a parallel
rerun test including a mode change. No test retries or validation bypass.

M1 Pro 59b60f6 without LLVM or LLD workers, eight rounds. Clean krg
release median 946.32 ms. Failing edits 186.93 ms, repairs 186.26 ms.
All selected test results and binary checksums matched expectations.
Selfhost check fresh 116.854 ms, edited 24.449 ms, unchanged 6.436 ms.

### Incremental type checking

The cached checker verifies the source bytes, directory contents and
manifest before reusing the graph. Dirty bodies use a temporary tail of
the symbol table. Structural changes and uncertain generic dependencies
fall back to a full cycle. Both check paths share type and ownership
checking and rollback.

Independent review found that appending locals shifted primitive method
keys. A single local could make a u16 pass a constraint implemented only
for u32. Reproduced the false acceptance before fixing the index to use
the stable member table extent. The regression compares fresh and
session diagnostics for repeated errors, repairs, Map and missing members.
The reviewer reported zero differences in 17,100 edits with that fix.

Eight rounds of bench/dev/selfhost.py on compiler sources. M4 Pro fresh,
edited, unchanged medians 87.622, 1.559, 1.062 ms. Linux 105.236, 1.029,
0.401 ms. Both meet the edited check target. The selected dev, LSP,
JIT, guided, capture and reach test groups passed on both hosts.
These check measurements exclude object generation and execution.

### Cross-machine qualification and native reruns

Linux 9adc651 produced identical LLVM in all three stages, identical
stage 2/3 binaries and 158 passing compiler tests with zero live allocations.
On M1 Pro an eight-round check measured 113.393 ms fresh, 2.323 edited,
1.650 unchanged. With private relocatable LLVM/LLD helpers the laptop
krg edit and repair measured 92.06 and 93.40 ms. All 20 operations,
including warmups, verified selection, 28/32 hits and four worker units.
Two JIT tests failed on the laptop. Reproduced with Apple Clang 21
locally. Accept JITLink's synthetic common section only for writable,
non-executable zero-fill blocks. A two-object fixture checks alignment,
initial contents and writes. Mac JIT suite passed with Apple Clang 21
and twice with Homebrew Clang 23.

Linux native rerun medians for 1/4/16/64 tests were 0.94/0.86/1.58/4.58
ms over 12 samples. With workers the affected edit was 5.21 ms for
4 tests, 6.74 for 64, 17.81 for four properties with 25 cases each.
Mac reruns miss the 3 ms target even for a single test. Tried waiting
on EVFILT_PROC after pipe EOF. Over 32 alternating pairs the 1/4/16/64
medians moved from 5.23/5.85/11.13/32.97 to 5.19/5.69/11.06/32.23 ms.
The 64-test p95 worsened from 38.79 to 39.78. Discarded the experiment.

### Reuse one supervisor per native dev property

Each property case still starts a child process and has its own process
group, input, output capture and timeout. The compiler keeps the supervisor
for one property. A handshake permits older test runners to fall back
before execution. Never retry a submitted trial on transport failure.
Guided, replay, companion C, dual-engine and interpreted tests continue
to use their existing paths. Give idle workers a 100 microsecond wait
before std/process's usual millisecond backoff at shutdown.

The first Linux experiment regressed 100 cases from 63.94 to 131.77 ms.
With a fast supervisor the pipes often closed just before waitpid could
reap the child. Polling a Linux pidfd alongside the pipes removed the
sleep. Platforms without pidfd keep bounded polling. A second experiment
compared the new supervisor with and without the short shutdown wait,
32 pairs of 25-case edits. Medians were 10.48 and 9.66 ms. The 100-case
median was 23.66 ms across 12 pairs. Both used LLVM and LLD helpers.

Use bench/dev/property_pairs.py with --before and --before-root pointing
to the original compiler and its source tree, and --compiler pointing to
the candidate. This matters because the runner lives in the source tree.
Two warmups and eight alternating pairs edit examples/properties. Every
repair ran 100 cases and replayed the previous counterexample. Every
failure shrank to 0,1,1 with matching reports.

| Host | Repair before / after (ms) | Failure before / after (ms) |
| --- | ---: | ---: |
| Linux | 51.33 / 24.05 | 11.68 / 6.82 |
| M4 Pro | 566.73 / 324.50 | 59.34 / 44.61 |
| M1 Pro prototype | 498.17 / 274.10 | 61.26 / 44.60 |

The M1 Pro ran the earlier prototype. Review and local testing found
that sharing an empty pipe allowed file flags to persist between cases.
The final version opens a fresh EOF pipe per trial and passes a private
environment to spawn, avoiding retention of prior tapes. Both Linux and
M4 passed the isolation and protocol tests, including nonblocking flags,
explicit exit, output overflow, timeout after EOF, and supervisor counts.
The M1 Pro passed four focused tests on the prototype. A clean Go
bootstrap also verified the refreshed pin for the standard library.

## 2026-12-31 · Release partitioning and aggregate lowering

Integrated the [prototype experiments](selfhost-compile.md#release-builds-of-real-applications)
with the parallel emitter. Smaller release programs now split work across
LLVM processes, while grouping closely related functions and keeping
large direct-call values in memory. macOS can prepare a native link
while compilation runs. Unknown commands still go through Clang.

### Isolating the parallel emitter

Alternated serial and parallel LLVM text emission on the integrated
prototype, with identical trimmed binaries at the same output path.
These medians in ms precede the two correctness repairs below. Two
warmups, then 12 pairs for krg, ten for Forge and three for the compiler.

| Application | M4 Pro serial → parallel | Linux serial → parallel |
| --- | ---: | ---: |
| krg | 216.65 → 207.72 | 230.81 → 224.95 |
| Forge | 201.06 → 198.76 | 244.86 → 241.47 |
| Kern compiler | 2129 → 1981 | 2969 → 2810 |

The small krg gain was noisy (8/12 and 7/12 wins respectively).
Optimized builds now emit concurrently starting at four units. Debug
retains the eight-unit threshold. Both respect the job limit.

### Correctness findings

A returned large Result still needs a tag when it controls owning
output cleanup. Forwarding it without materializing the value produced
an undefined LLVM reference. A new run fixture covers that path.
Allocating large argument copies per call site also exhausted a recursive
program's stack. Reusing storage by type and argument position within a
frame passed the 6,000-level reproducer on Linux and macOS. A compiler
test checks allocation count across 13 calls.

### Integrated validation

Both Linux and the M4 Pro passed 688 fixtures (1,358 executions each,
one TSan-only skip, no QEMU or TSan coverage in these runs) and focused
cache, parallel codegen, worker, link and property tests. Linux produced
identical LLVM at all three stages and identical stage 2 and 3 binaries,
with 168 compiler tests passing and zero live allocations. A separate
Mac bootstrap from the Go seed and ksort and kzip oracle checks passed.

[realworld.py](../../bench/dev/realworld.py) ran two warmups and eight
measured rounds with a warm runtime cache and no application build cache.
Each release verified the search output. Each development edit reused
28/32 objects and omitted eight unaffected tests with the optional LLVM
and LLD workers enabled. Wall-clock milliseconds, median and release range.

| Machine | krg clean release | Failing edit | Repair |
| --- | ---: | ---: | ---: |
| Ryzen 7 9800X3D, Clang 18 | 219.91 (205.48–234.36) | 23.67 | 23.76 |
| M4 Pro, Homebrew Clang 23 | 234.75 (217.01–251.29) | 105.05 | 107.20 |

Both release medians meet 250 ms on this workload. The Mac still
misses 25 ms for edits. An earlier M1 Pro prototype measured 258.19 ms
release and 93.51/92.54 ms for edits before the final repairs.

### Cross-platform follow-up on 202c09f

The M1 Pro repeated the eight-round protocol. Clean krg release reached
245.57 ms (236.84–261.15), with identical binaries and correct search
checksums across all ten builds including warmups. The median meets
250 ms with little margin. Fail and repair took 93.10 and 86.90 ms,
with all selection checks passing. The large Result fixture passed too.

On Linux we rotated the order of the previous compiler, 202c09f and C
across nine rounds on 13 native workloads. Every operation count and
checksum matched. Median throughput in millions of operations per second
for selected workloads follows.

| Workload | Prior Kern | 202c09f | C |
| --- | ---: | ---: | ---: |
| Buffer pool | 31.34 | 43.49 | 45.65 |
| Standalone hash table | 16.50 | 16.45 | 21.92 |
| Vector | 1634.83 | 1648.04 | 684.50 |
| Lock-free queue | 978.61 | 965.09 | 773.45 |
| WAL | 5.42 | 5.40 | 5.60 |

The geometric mean of the 13 throughput ratios to C was 1.383.
The lock-protected map and thread pool both exceeded 3× C, so this
aggregate obscures a persistent 25% deficit on the standalone hash
table. That benchmark implements its own table, independent of std/map.

## 2026-12-31 · Map probes and rebuilds

Reworked prototype `7bedb16` against `81a89fa`. Keep seven hash bits in
each occupied state byte and check the full key for matching tags.
Rebuilds read eight state bytes at once, moving entries in ascending
slot order. The helper ends the raw borrow before any writes. Recompute
the tag using the same hash that selected the new slot. Hashable keys
must hash equally when equal and stay stable while in the table.

The first prototype failed six self-hosted borrow checks despite passing
the Go checker. Independent review also found a full-table text miss
could loop forever and a dense cursor loop took nearly twice the cycles.
Retained the bounded text search and scalar cursor. The repaired dense
loop measured 19.19 vs 19.55 ms in a local probe. Word-at-a-time lookup
also regressed misses from 10.28 to 13.79 ms in one M4 run. A smaller
scalar lookup reduced that case to 7.69 vs 10.44 ms in a separate pair.
The wide insertion prototype was faster on Linux (193 ms), but repeated
the same slot writes in five branches. We kept one write path.

### Five million inserts and lookups

A scratch variant of the standalone hash-table workload used
`map.with_bits[u64, u64](4u32)`, insert, find and value_at, retaining
the original generator, sampling, operation count and checksum
2076684288481931776. Release builds with the same self-hosted compiler,
one warmup pair and nine alternating measured pairs, median internal ms.

| Host | Baseline | Revised |
| --- | ---: | ---: |
| M4 Pro | 298.50 | 219.09 |
| Linux 9800X3D | 246.59 | 217.75 |

A busy Mac run spanned 282–1100 ms for the baseline and 230–844 ms for
the candidate. The table uses the subsequent quieter run. This is a
library measurement and leaves the independent C comparison unchanged.

Both hosts passed the map and cursor fixture and interpreter groups,
kload (seven tests and 107 groups per native mode) and kroute (eight
tests). Linux additionally passed 31 map, cursor and string fixtures
with 116 executions. Mac bootstrap passed with the refreshed seed pin.
The new regression covers wrapped clusters, tombstones, small tables,
sparse cursors and the full-table text miss.

## 2026-12-31 · Rebuilding the compilers

[compiler_rebuild.py](../../bench/dev/compiler_rebuild.py) compared
clean compiler builds with warm standard dependencies at 8fe5bde, using
the 202c09f self-hosted driver. The Go seed and self-hosted compiler
are different programs. The second measurement uses matching generated
programs from realworld.py at scale 1. Each row gives medians of five
alternating pairs after one warmup, in milliseconds.

| Workload | M4 Go | M4 Kern | Linux Go | Linux Kern |
| --- | ---: | ---: | ---: | ---: |
| Compiler rebuild | 1654.72 | 1981.39 | 1310.72 | 2916.07 |
| Matched debug | 280.89 | 206.55 | 210.32 | 145.23 |
| Matched release | 495.55 | 510.21 | 408.06 | 359.77 |

Compiler rebuild ratios were 1.20 on M4 and 2.22 on Linux. Linux needs
roughly 295 ms less to reach twice the seed time at this baseline.
The matched application misses the absolute 100/250 ms thresholds on
both hosts. The krg result does not generalize to every program.

A second aggregate lowering experiment (e02fd00) independently traced
the old by-value kzip compilation delay to LLVM instruction selection.
We kept the implementation from 202c09f. The historical be95950 source
trapped in both debug and release on an external gzip stream. Applying
only the existing final-match slack fix, retaining the large return by
value, passed check_zip.py in both modes. No historical application
source or second lowering was added to main.

## 2026-12-31 · Borrow the incremental checker in place

Two Linux function traces put DevSession.try_fast_check at 790.13 ms
of work, including 588.06 ms of instruction selection. This one function
was on the slowest unit. Moving the full checker out of its option meant
every fallback and success path moved it back. Matching the option in
place removes 17 restores and leaves the same edits in the cached value.
A separate helper with explicit edit parameters also worked but needed
a much larger diff. The smaller change took 58.44 ms in the new traces,
including 9.90 ms of instruction selection. Slowest unit times fell
from 2406/2495 to 1898/1913 ms. Tracing is excluded from wall timings.

Six alternating clean release pairs after a warmup, with the candidate
JIT test support present on both sides. All binaries checked the compiler
source and had stable digests per variant. Linux median fell from
2748.36 to 2138.48 ms and M4 Pro from 2312.33 to 1920.20 ms. Both won
all six pairs. The Mac had other builds running. Linux repeated the
independent compiler rebuild benchmark with the rebuilt compiler itself,
2137.60 ms Kern vs 1310.18 ms Go, or 1.63×. Focused Mac cache tests and
Linux dev, property and observation tests passed. Program.dump_function
is now the largest individual LLVM cost in the Linux trace.

## 2026-12-31 · Opt-in JIT tests on Apple silicon

Integrated the isolated ORC test path from bae84c7, including the fix
that keeps JIT properties out of the native property supervisor. The
default remains native. Each trial links in a fresh process. A missing
startup marker rejects the request, and a deadline before startup now
identifies --timeout. The benchmark accepts --test-engine jit and
distinguishes JIT results in JSON, CSV and rendered summaries.

The first integrated run of the shifted-line krg protocol took
29.29 ms for a failure and 29.18 for a repair (10 rounds, two warmups).
Review then reproduced an orphaned looping test when an editor killed
the driver. Monitoring the parent with kqueue passed that regression
but exposed an eighth descriptor instead of seven to the guest. The
final monitor uses a detached thread checking the parent every 100 ms,
and terminates the isolated test group if the driver exits. The parity
suite passed with the original descriptor count. Skipping the empty
stdin writer thread had no consistent benefit and was discarded.

Six alternating pairs on a heavily loaded M4 Pro after that repair,
both workers enabled, medians in ms. All application results matched
after excluding engine, timing and cache details.

| Workload | Native | JIT |
| --- | ---: | ---: |
| krg failing edit | 120.44 | 42.57 |
| krg repair | 125.99 | 44.96 |
| krg unchanged, 12 tests | 16.18 | 25.81 |
| Four small tests, edit | 87.88 | 16.07 |
| 16 expected traps, edit | 105.23 | 31.38 |
| Four properties × 25 cases, edit | 632.34 | 963.58 |

The one-minute load average exceeded 30 on 14 CPUs. The shifted-line
recheck measured 45.96/41.30 ms across eight rounds. These runs cannot
isolate the cost of monitoring. The 25 ms edit goal is still open.
Each property case pays for linking again. Prefer native for that use.

The Mac JIT tests passed, including driver exit, timeout reporting and
native parity. Four object-count tests expected ordinary Clang jobs
and failed when run with the optional LLVM worker exported. The broad
Mac dev suite passed with those optional workers unset. Linux verified
all three LLVM outputs, matching stage 2 and 3 binaries and 168 compiler
tests with zero live allocations. Linux does not run the Apple JIT.

The Clang job-count fixture now explicitly selects ordinary Clang in
its subprocess. That group and the separate LLVM worker and fast linker
groups passed together with both helpers exported in the parent. Linux
dev, JIT flag rejection, observation and property tests also passed.

### M1 Pro verification

With the parent monitor from 28aca5b on 9345896, all 11 JIT tests
passed. Forced driver exit stopped the running suite and shell within
500 ms. With LLVM and LLD helpers enabled, test counts agreed in all
56 pairs over eight rounds. JIT won all 32 edits. Native won the
median for each unchanged rerun.

| Workload | Native median ms | JIT median ms |
| --- | ---: | ---: |
| krg failing edit | 130.67 | 37.17 |
| krg repair | 124.72 | 38.91 |
| krg unchanged | 16.53 | 26.17 |
| Four tiny tests edited | 100.86 | 13.31 |
| Four tiny tests unchanged | 8.89 | 10.12 |
| Sixteen expected traps edited | 107.52 | 23.02 |
| Sixteen expected traps unchanged | 17.72 | 18.48 |

Five alternating clean compiler rebuild pairs after one warmup took
1911.78 ms for the Go seed and 2488.62 ms for Kern (1.30×).
Repeated binaries were stable within each compiler and both passed
the version and program probes.

## 2026-12-31 · End IR printer dispatch at the matched opcode

The printer kept checking unrelated opcodes after rendering an operation.
Returning immediately also lets LLVM optimize the dispatch separately.
On Linux, traces from two different driver snapshots put dump_function
at 337.79 ms before and 24.51 ms plus 61.99 ms for dump_operation
after. Treat these as clues. The paired wall times below isolate the edit.

Clean compiler rebuilds after a warmup, alternating the order each pair,
with stable binaries per variant and checks against the compiler source:

| Host | Pairs | Before median ms | After median ms | Wins |
| --- | ---: | ---: | ---: | ---: |
| Linux | 8 | 2344.93 | 2186.85 | 8 |
| Local Mac under load | 8 | 3643.11 | 3200.18 | 4 |

An initial four pairs gave 2346.45 to 2180.50 ms on Linux and a regression
from 1741.00 to 2040.26 ms on the busy Mac. No reliable Mac gain.
Emitting the compiler IR itself barely moved on Linux (263.15 to
261.21 ms) and slowed on the Mac (304.76 to 312.29 ms). Keep this
for the consistent Linux rebuild benefit. Linux produced identical
IR for 211 run fixtures, krg and the compiler in debug and release
(426 comparisons, including 11,654,947 bytes for the compiler).
The non-native self-hosted IR suite passed on both hosts.

A separate parity fix in 052d4a3 allows overlapping read-only slice
arguments in the Go seed. A checker-only experiment still failed IR
validation. Recording shared access during resolution fixed lowering
as well. Both compilers accepted five legal cases in debug and release
and rejected three conflicting edits including mutation in a bound.

## 2026-12-31 · Rejected large-result experiments

On Linux, after one warmup, keeping frequently used constructors of
records larger than 128 bytes out of crowded callers brought clean
release builds of the generated matched workload from 353.60 to
318.92 ms (10/10 pairs). Repeating the workload 2,000 times with
varying input slowed from 129.49 to 136.30 ms (9/9 regressions).
Limiting the rule to results above 256 bytes gave 359.77 to 325.01 ms
and 129.49 to 132.75 ms, again with every execution slower. Sharing
temporary return storage for immediate stores moved build time from
359.92 to 359.66 ms (4/10 wins) and execution from 129.83 to 129.93 ms.
All variants matched checksums. None landed.

## 2026-12-31 · Clean debug builds

Integrated the work from 3f8fe05 and d646194. Prune unreachable generated
helpers in native debug units and parallelize smaller programs and
large IR validation jobs. On macOS overlap tool preparation and emission,
reuse Clang's link command and try llc for recognized Homebrew LLVM jobs.
See [the initial measurements](selfhost-compile.md#debug-builds-of-real-applications).
They predate the final diagnostic and option checks.

Review reproduced a missing-main program that started Clang and could
print unrelated C errors. A shell wrapper hid the problem by disabling
the fast path. An executable logging proxy reproduced it. Start only
after lowering and validation. Verify distinct required options and
fall back for unexpected PIC levels and stack protector settings.
The proxy now observes Clang on a valid build and no calls for either
a type error or a missing entry point.

Nine alternating pairs after warmup, warm runtime cache, no application
cache or DWARF. Each application won all nine pairs. Linux and local
Mac ran a version check and search with krg, and checked kload output
against its fixture. Timings include the build only, in milliseconds.

| Host | Application | Before | Candidate |
| --- | --- | ---: | ---: |
| Linux x86-64 | krg | 225.54 | 94.25 |
| Linux x86-64 | kload | 94.44 | 60.60 |
| M4 Pro, shared, external temporary directory | krg | 297.29 | 183.76 |
| M4 Pro, shared, external temporary directory | kload | 218.19 | 138.49 |
| M1 Pro, Apple Clang 21 | krg | 234.56 | 118.22 |
| M1 Pro, Apple Clang 21 | kroute | 146.80 | 108.46 |

The M1 Pro used the earlier candidate and verified all 40 executions.
It lacks Homebrew LLVM and skipped the llc test. Apple Clang fallback
worked. Linux reached the 100 ms target on these apps. Both Macs
need further work to reach it consistently.

The first integrated snapshot passed 729 fixtures and 1,498 executions
on each of Linux and macOS, one TSan skip per host and no QEMU runs.
Linux reproduced identical LLVM in three stages and identical stage 2
and 3 binaries. All 174 compiler tests passed with zero live allocations.
After the review corrections the local backend test and Linux compiler
tests passed again. During qualification, 97cc1dc isolated two live dev
sessions' scratch checks. The ownership corpus caught shared slice
arguments reported as edits and missing cleanup on forwarded Results.
19fc88d fixed both, verified on Linux and macOS.

A separate M4 Pro run using /tmp gave 270.38 to 153.02 ms for krg
and 234.78 to 152.89 ms for kload, also 9/9 wins each. The differing
load between runs prevents attributing the difference to storage.

## 2026-12-31 · One supervisor per native test worker

For single-mode native dev runs with more tests than jobs, keep one
supervisor per worker for that run. Each ordinary test still starts a
fresh process with its own process group, timeout, EOF on stdin and
bounded stdout and stderr. No pass results are cached. A versioned
handshake allows fallback to an older runner before submitting a test.
A failed exchange after submission is an error. Retrying could execute
a test's side effects twice. Properties retain their separate protocol.

Alternating warm reruns of the compiler's 174 tests after an initial
build, with binary reuse and all 174 passes checked on every response.
Nine pairs per row, all 36 pairs faster. Median wall-clock milliseconds.

| Host | Workers | Before | Reused supervisor |
| --- | --- | ---: | ---: |
| Linux | Default | 20.56 | 12.89 |
| Linux | 4 | 35.65 | 19.63 |
| M4 Pro | Default | 100.97 | 61.08 |
| M4 Pro | 4 | 236.98 | 139.76 |

Synthetic suites with a thread-local isolation assertion, 16 pairs
after two warmups, default workers. Linux 16/64/128 tests went from
1.57/4.53/8.31 to 1.59/2.38/3.80 ms. The 16-test suite fits the Linux
worker count and stays on the original path. The Mac moved from
16.39/39.03/67.50 to 14.13/24.55/39.25 ms. Both hosts won 16/16
pairs for each of the two larger sizes. Process startup remains the
floor. The 3 ms rerun goal depends strongly on suite size and host.

Tests exercised isolated state, stdin EOF, ordinal assignment,
failure attribution, fallback to one-shot runners and a broken
supervisor after submission. The Mac focused tests and Linux dev,
guided and property protocol groups passed.

### M1 Pro confirmation at e8656114

On Apple Clang the landed debug build took 119.11 ms for krg against
235.38 ms on 3dcdb330. The 174-test rerun took 81.50 ms against
135.54 ms on 1a057d96. Both won nine of nine pairs. Every test ran
on every request and all three supervisor compatibility cases passed.

## 2026-12-31 · Inline small vector search loops

Starting with the experiments in 3c71dbe, measured the changes separately.
The full prototype took 241.31 ms for the Linux standalone hash table
and 237.56 ms without new parameter attributes. The extra aliasing
assumptions were unnecessary. Cold outlining alone took 288.83 ms
and inlining alone 237.49 ms in a second rotation. Keeping the existing
size limits and allowing only loops still recovered most of the gain.

A broader rule for loop bodies increased Linux compiler rebuild time
from 2176 to 2280 ms across six alternating pairs. Restricting this to
scalar leaves removed almost all the extra calls expanded in the compiler.
The repeat measured 2324 to 2117 ms with stable binaries for each version.
The differing baselines warrant caution. Keep the narrower rule.
Only a caller without a back edge can take the loop. Tests cover two
sites, five sites, function references, nested loops and trap spans.

Median times in ms, after one warmup with rotating order, Clang -O2.
Each hash-table execution returned checksum 2076684288481931776.
The final restriction produced identical Linux benchmark binaries
and identical local Mac hash-table LLVM to the timed candidate.

| Host | Workload | Before | After | C | Wins |
| --- | --- | ---: | ---: | ---: | ---: |
| Linux | hash_table | 303.49 | 250.98 | 230.01 | 12/12 |
| Linux | lock_protected_map | 48.80 | 47.38 | 161.35 | 9/9 |
| M1 Pro | hash_table | 396.48 | 358.93 | 326.77 | 12/12 |
| M4 Pro under load | hash_table | 435.84 | 491.80 | 369.14 | 7/12 |

The local Mac regressed by median in this run, with individual baseline
times between 350 and 849 ms. An earlier nine-round comparison there
went from 319.44 to 301.35 ms. Linux and M1 Pro results are more
consistent. Of 17 Linux benchmark sources, only those two maps changed
LLVM. krg, kawk, kload, kroute, ksort and kzip retained identical LLVM.
Linux passed 730 fixtures with one TSan skip before narrowing the rule.
The final inline tests passed on Linux and the local Mac.

### Apple silicon in-memory test linking · 2026-12-31

The optional runner now links supported Mach-O objects directly inside
each fresh test process. Native remains the default. The old LLVM JITLink
helper lost most launch comparisons. Direct loading still lost on a
standalone kawk launch (4.50 ms vs 4.05 native, 12.29 JITLink). The main
gain is avoiding a fresh executable link after an edit.

[Local M4 Pro recheck](dev/m4pro-jit-tests-recheck.csv), nine paired
rounds with LLVM and linker workers and supervisor reuse, median ms
(native / direct). Tests required matching pass and failure counts.

| Workload | Edited | Unchanged |
| --- | ---: | ---: |
| krg broken / repaired, four selected | 105.03 / 26.70 and 108.89 / 27.60 | 10.89 / 8.44 (all 12) |
| Four small tests | 82.17 / 6.99 | 6.39 / 3.99 |
| 64 small tests | 101.98 / 26.97 | 25.69 / 22.33 |
| 16 expected traps | 88.25 / 13.36 | 14.12 / 9.24 |

Every edit won, but a krg rerun reached 52.84 ms. The 25 ms krg and
3 ms unchanged goals remain open. On M1 Pro before final loader review,
krg edits took 32.82 and 32.83 ms, four-test edits 9.21 ms and unchanged
four-test runs 5.36 ms. All 45 M1 pairs favored direct loading.

Review caught a valid 70 MB thread-local rejected by a 64 MiB cutoff.
Raised the layout ceiling to 2 GiB, checked paired relocation offsets and
added coverage for large TLS and multiple unresolved symbols. The local
JIT, inline, series, debug backend, ownership, guided and inventory tests
passed after review. The earlier M1 suite passed before these corrections.
The independent 332-program comparison included 74 aborts and found 20
allocation-counter differences, also variable between native runs.

### Test builds and runtime recheck · 2026-12-31

Preprocess the independent test runner or profiler alongside the runtime
and Clang job probe. Keep each input's own header validation, cache key,
fallback and link order. Added a test for failure of only the runner probe.
Cache, runtime, object reuse and profile selections passed on Linux and Mac.

Twelve alternating pairs after two warmups, debug `build --tests`, warm
runtime cache, no project cache. Executed every result and compared sorted
PASS lines (4, 12 and 7 respectively). Median wall time in ms.

| Suite | Linux before / after | M4 Pro before / after |
| --- | ---: | ---: |
| examples/testing | 53.52 / 43.12 | 160.29 / 118.11 |
| tools/krg | 252.98 / 243.84 | 255.87 / 251.27 |
| examples/kload | 109.86 / 101.07 | 203.88 / 159.89 |

Linux won 36/36, Mac 33/36. This affects full test builds. A warm dev
session already holds the support objects. M1 Pro retested the final
runner at 25de1b8 with Apple Clang 21. All 11 JIT and 10 formatter tests
passed. JIT won 45/45 pairs with workers. Medians were 34.24/32.25 ms for
krg break/repair and 9.09/5.44 ms for four-test edits/reruns.

Linux x86-64, Clang 18 (lock specifies 23), self-hosted 61f39b2 compiler.
The harness checked all 13 workloads in both runs. Geometric means below
use the printed release throughput of each primary implementation, excluding
alternate SIMD and intentional failure rows. Nine interleaved rounds gave
1.409× C, 1.690× Go and 1.489× Blood. Rattle was missing from PATH. Seven
fresh rounds with its built compiler and library paths gave 1.413× C and
0.967× Rattle. Every workload's checksums agreed. The aggregate hides
packet parsing at 0.65× Blood, arena AST at 0.77× Rattle and the three
concurrency rows at 0.76–0.88× Rattle. The lock-free queue took 940 and
941 ms to compile in debug, despite LLVM emission taking only 5 ms.

### Debug compilation of large records · 2026-12-31

The lock-free queue carries a 4,096-element array. LLVM instruction
selection at -O0 spent most of a second expanding its scalar components
on Linux. Reuse the hosted release lowering for ordinary debug builds.
Keep the original conventions for DWARF, profiling, packed layouts,
freestanding, Wasm and indirect interfaces. Skip the pass altogether
when no aggregate exceeds 128 bytes.

Nine measured pairs after warmup, alternating compiler order, warm
runtime, no project cache. All executables ran and matched checksums.
Median debug build ms, followed by median in-program ms on Linux.

| Workload | Linux build | Linux execution | M4 Pro build |
| --- | ---: | ---: | ---: |
| Lock-free queue | 954.89 → 95.57 | 38.66 → 39.13 | 249.44 → 201.78 |
| Buffer pool | 153.26 → 79.81 | 436.98 → 327.38 | 170.18 → 176.70 |
| Page frame allocator | 117.38 → 46.76 | 150.72 → 150.49 | 153.09 → 152.85 |
| Thread pool | 98.72 → 95.04 | 70.68 → 69.89 | 183.69 → 158.65 |
| Vector | 46.74 → 46.57 | 91.56 → 91.65 | 125.35 → 126.44 |

Linux won every build pair for the first four workloads. Shared Mac
results were mixed, including two median regressions. The final early
exit preserved identical Linux LLVM for all five workloads. Both hosts
passed 175 compiler tests and targeted debug, backtrace, inline and dev
object checks. Linux snapshot (25de1b8 plus compiler changes) passed
739 fixtures with 1,536 executions. Mac included the new ratelimit case
and passed 740 with 1,540 executions. One TSan-only skip each, no QEMU.

### Rejected shared trap block · 2026-12-31

Tested a narrower version of the trap-merging proposal from ff82065d
on top of the current inliner. Emit branches and source-location phi
nodes directly for small optimized functions, keeping existing alias
and inlining rules. Linux hash table went from 251.30 to 262.04 ms
(C 232.37), losing all 12 pairs. The loaded Mac won 8/12, 403.06 to
350.15 ms, but individual baseline runs varied from 313 to 798 ms.
Discarded the prototype. The full proposal used an older baseline and
also changed pointer assumptions and regressed the AST workload.

### M1 Pro recheck of f4d7e6f · 2026-12-31

Fresh release compilers from 25de1b8 and f4d7e6f, same f4d7e6f sources,
Apple Clang 21, warm runtime and no project cache or helpers. All 80
benchmark executions matched checksums and operation counts. All 40
test binaries passed (220 test executions). Nine alternating measured
pairs after warmup. Debug build medians in ms.

| Program | Before | After | Wins |
| --- | ---: | ---: | ---: |
| Lock-free queue | 109.88 | 89.46 | 9 |
| Buffer pool | 85.98 | 81.99 | 8 |
| Page frame allocator | 81.79 | 80.95 | 6 |
| Vector | 81.05 | 81.68 | 3 |
| Testing suite | 115.16 | 85.64 | 9 |
| kload suite | 132.46 | 116.43 | 9 |

Vector's small regression needs more samples. Test builds won every pair.

### LLVM worker and test observation · 2026-12-31

Reuse the configured target machine across requests. Discard it on error,
verify each module in a new context, and reply after the object is written
but before tearing down that context. In 200 paired M4 Pro rounds the
slowest of four edited krg units fell from 6.28 to 5.82 ms. Earlier static
LLVM, priority and instruction selector experiments showed no benefit.
The new session test passed with Linux LLVM 18 and Apple silicon LLVM 23.
It checks object bytes after changing modules, diagnostics and recovery
after invalid input, assembly failure and an unwritable destination.

JIT observations now send EOF without starting a writer thread for an
empty input. Wait for the worker's stderr marker or pipe closure instead
of sleeping a full millisecond, with a bounded short retry after EOF.
Keep the writer for interpreter images. Local JIT and both hosts'
interpreter, guided, backtrace and dev object selections passed.

Combined changes, 25 alternating pairs after two warmups, LLVM and LLD
workers, matching normalized responses. Median request latency in ms.

| Request | Linux native before / after | M4 Pro JIT before / after |
| --- | ---: | ---: |
| Edit affecting four tests | 4.89 / 4.77 | 7.32 / 6.56 |
| Four tests unchanged | 0.89 / 0.89 | 4.16 / 3.75 |
| krg break | 25.23 / 24.76 | 23.99 / 23.43 |
| krg repair | 24.93 / 24.21 | 23.88 / 23.42 |
| krg rerun | 1.65 / 1.62 | 7.62 / 6.42 |
| 64 tests edit | 8.58 / 8.44 | 29.11 / 27.78 |
| 64 tests rerun | 2.50 / 2.49 | 23.52 / 22.06 |

A second 20-pair run explicitly required worker activity on every edit.
Linux krg remained under 25 ms at 24.71 and 24.60 ms. The shared M4 Pro
rose to 28.04 and 26.72 ms (baseline 28.65 and 28.99), with 3.62 ms for
four unchanged tests. Both measurements overlapped other local work.
The Mac targets remain open.

### M1 Pro JIT observation recheck · 2026-12-31

Fresh f4d7e6f and f22d5d3 builds with identical portable LLVM and LLD
helpers. The laptop lacked llvm-config, so this isolates the observer
change. The stock worker session test skipped, its protocol checks passed
with the existing binary via a temporary Go overlay, and all 11 JIT tests
and both dev worker regressions passed. Normalized replies matched for
all 225 pairs and 205 improved. After two warmups, 25 alternating pairs per
phase gave four-test edits 8.40 → 8.05 ms, reruns 4.97 → 4.44 ms, krg
break/repair 32.29/32.45 → 30.80/30.68 ms, krg reruns 10.77 → 9.91 ms
and 64-test reruns 27.80 → 23.95 ms.

### Remove unreachable generated helpers in split dev units · 2026-12-31

Use the clean build's helper pruning before caching partitioned debug IR.
Retain every user function. Scanning single units lost all 20 small Linux
edit pairs (4.58 → 4.72 ms), so keep the original path there. An alternative
that pruned only on cache misses added another emission path for little
gain (Linux krg 24.45 → 24.05 / 24.05 → 23.93 ms). Discarded it.

Linux native krg without optional workers won every edit in 12 alternating
pairs, fail 69.29 → 65.70 and repair 69.19 → 65.25 ms. Four of eight
objects reused. With LLVM and LLD helpers (28/32 reused), 20 pairs gave
24.58 → 24.66 and 24.63 → 24.21 ms, essentially flat. The loaded Mac
JIT run gave 44.18 → 40.20 and 44.98 → 41.40 ms (13 and 12 wins in 20).
Both hosts passed the 175 compiler tests and focused dev object, cache,
worker and backtrace checks. Mac JIT tests passed.

### Split units and worker recheck · 2026-12-31

M1 Pro, 20 alternating pairs after two warmups. Holding f22d5d3 fixed,
the updated LLVM worker reduced four-test JIT edit time from 7.96 to
7.51 ms (20 wins), rerun 4.40 → 4.39. krg failure/repair went from
31.43/30.63 to 30.40/29.96 ms, rerun 10.02 → 10.15. With that worker
fixed, f22d5d3 → 3af3781 gave 30.79/30.88 → 29.97/29.48 ms (16 wins
each), rerun 9.70 → 9.72. All 200 normalized replies agreed.

Linux 3af3781, seven rounds after warmup with LLVM and LLD workers.
krg release median 213.73 ms, dev failure/repair 22.59/22.67 ms
(28/32 objects reused). Compiler check/debug/release 100/473/2239 ms.
The generated project still took 128/358 ms debug/release, versus Go
215/409. Rebuild produced identical stage IR and identical stage 2/3
executables. All 175 compiler tests passed.

### Space Linux x86-64 mutex probes · 2026-12-31

Keep one acquisition retry. After seeing a held lock without waiters,
pause in batches of 160, up to four batches while state remains 1.
Skip further delay on observing contention. Parked waiters still acquire
as state 2 to preserve the wake chain. No change on ARM.

Linux self-hosted release binaries, one warmup and 40 alternating
pairs per workload. Checksums matched throughout. Medians in ms except
the final column, which is the median of per-run p99s in ns.

| Workload | Elapsed | Process CPU | p99 |
| --- | ---: | ---: | ---: |
| Thread pool | 15.621 → 14.565 | 61.23 → 58.34 | 2245 → 2190 |
| Locked map | 47.122 → 45.469 | 186.73 → 181.22 | 2100 → 2100 |

Both won every pair. In a separate million-increment experiment
(9 pairs), one worker was flat and 32 workers went 25.86 → 15.83 ms.
These results are specific to the Ryzen host. Longer critical sections
and other x86 CPUs may pay more for extra pauses. Rejected a fixed
320-pause delay (pool p99 2180 → 4120 ns), an extra initial load and
inlining both fast paths in LLVM (pool 15.56 → 15.86 ms, map 47.11 →
51.93 ms). Unlock-only helped the map but hurt the pool. Hosted tests
passed locally and on Linux, including 12 Linux handoff repetitions
and eight checked mutex fixture executions.

### Apple Clang 21 debug jobs · 2026-12-31

Start the selected compiler's frontend while the driver describes its
job. Require matching compiler, target, features, frame and stack options
and warning settings. Reject unrecognized link reports. Remove speculative
objects before fallback. The prototype missed driver warnings from an
unused include path. Reproduced and added a direct versus wrapped Clang
warning comparison, warming both runtime caches to avoid counting a
separate C compilation. The stricter local build passed backend, cache,
dev object and 177 compiler tests. Local M4 Pro krg debug build median
130.13 → 118.41 ms, 16 wins in 20 alternating pairs, output verified.

M1 Pro prior to the warning fallback change, Apple Clang 21.0.0 and Xcode
27.3 SDK, 16 alternating pairs per project after two warmups, warm runtime
cache, no project cache or workers. krg 117.95 → 106.87, kload 98.07 →
93.52, kawk 130.99 → 118.83 ms. All 108 outputs agreed, 47 of 48 pairs
improved. Process traces confirmed direct frontend jobs. The 100 ms
debug goal remains open. Linux before that adjustment reproduced all
three IR stages and stages 2/3 binaries, passing 177 compiler tests.

### M1 Pro final driver recheck · 2026-12-31

With cef6f3ed, same protocol as above and identical app sources for each
pair, krg debug 116.92 → 106.19 ms, kload 96.41 → 91.64, kawk 132.43 →
121.09. All 108 outputs agreed, 47/48 wins, including 15/16 for kawk.
The new warning check passed and process traces confirmed frontend jobs.

### Byte-slice reductions · 2026-12-31

Isolated the reduction pass from e7e0a90f. The larger experimental bundle
took Linux packet_parser from 81.49 to 45.14 ms and packet_parser_simd
from 75.09 to 46.96, but miscompiled loops that advanced the cursor before
reading. One such loop returned 263136 instead of 279584 and missed a
bounds trap on a shorter slice. Rejected that version. Reject any loop
that reloads the cursor after updating it. Keep the original loop for
short tails and traps. Deferred unrelated tagged joins and arithmetic
changes. The final matching pass skips analysis without byte loads and
consumes plans in instruction order.

16 alternating release pairs after two warmups. Both parsers returned
9459311143157445824 throughout. Median elapsed ms and candidate wins:

| Host | packet_parser | packet_parser_simd |
| --- | ---: | ---: |
| Linux x86-64 | 81.26 → 52.91 (16) | 75.10 → 54.64 (16) |
| M4 Pro | 74.89 → 71.15 (16) | 81.95 → 71.66 (15) |

Linux timed the corrected version before the matcher cleanup. On Mac,
that cleanup produced byte-identical release IR for both parsers, the
three new fixtures and Kern itself. All 280 scalar and SIMD loop cases
matched debug output. Both machines passed the three new fixtures in
four modes and 178 compiler tests. Linux reproduced the stage 2 and 3
compiler binary. Mac kzip passed gzip interoperability, corruption and
multi-member tests with identical compressed output to the baseline.
These checks do not establish an overall runtime ratio against C.

### M1 Pro reductions and rejected shift experiment · 2026-12-31

M1 Pro, Apple Clang 21, cef6f3ed → 8a31d4a, two warmups then 16 pairs.
Scalar packet_parser 305.90 → 159.50 ms (16 wins), explicit SIMD
156.08 → 173.11 ms (one win). All 72 checksums and all 12 fixture
executions agreed. Investigating the SIMD regression. The Linux pass
before matcher cleanup passed 750 fixtures (1,580 executions, 1 skipped,
no QEMU or TSan). A separate M4 experiment removing redundant literal
shift and widened bit-loss checks saved only 7,939 bytes of 17.37 MB
of self-build IR. Scalar 66.76 → 68.08 ms and SIMD 69.38 → 69.33 ms.
Set that experiment aside.

### Interpreted trial startup · 2026-12-31

Parse only the import prefix when a trial reloads its sources, retaining
the full source for locations and hashing. Derive paths from the ordinary
project loader. Compare the resulting inventory against the trial image
instead of copying the image and using its paths as read hints. Validate
the IR as before. A changed application prelude now invalidates a trial.

Medians in ms from 20 alternating pairs after two warmups. Compared
the compiler with reductions against the new compiler, normalizing
responses and requiring equality in every round. Interpreter only.

| Workload | Linux | M4 Pro |
| --- | ---: | ---: |
| Four tests, edit | 3.16 → 1.97 | 5.37 → 4.26 |
| Four tests, rerun | 2.14 → 0.93 | 4.37 → 3.32 |
| 64 tests, edit | 14.37 → 5.95 | 27.30 → 20.32 |
| 64 tests, rerun | 13.16 → 4.70 | 26.58 → 19.11 |
| krg failure | 19.07 → 13.49 | 20.79 → 16.07 |
| krg repair | 32.97 → 27.33 | 36.56 → 31.63 |
| krg rerun | 28.35 → 20.40 | 30.23 → 25.10 |

Trial inventory, application, guided tests, schedules and types passed
on both hosts. Mac also passed 179 compiler tests without live allocations.

### Reuse code after line shifts · 2026-12-31

Group debug call sites in the first object and make trap offsets
relative to function starts in the remaining objects. The array declarations
and definitions use identical types across objects. This applies only to
split hosted debug builds without profiling or DWARF. New live functions
can still renumber subsequent units. A call-site change in another unit
can now require rebuilding the first unit too.

krg edits with 32 units and LLVM workers now reuse 31 instead of 28.
Twenty alternating pairs after two warmups, all normalized replies matched.
Linux native with LLD failure/repair 26.53/26.40 → 20.66/20.20 ms (all
pairs won), rerun 1.59 → 1.57. M4 Pro JIT 23.80/23.07 → 21.41/21.40 ms
(18 and 14 wins), rerun 6.94 → 6.84. Four-test edits essentially flat
on both hosts. The Mac was busy and an earlier pass took 29 ms per edit.
Both passed exact trap spans, backtraces, cache reuse and worker tests.
Mac passed JIT and 180 compiler tests. Linux skipped macOS JIT cases.

### Follow-up on packet reductions and split debug objects

The M1 Pro exposed a regression hidden by the other machines. Comparing
cef6f3ed and 8a31d4a with Apple Clang 21, the scalar packet parser took
305.9 → 159.5 ms, but explicit SIMD took 156.08 → 173.11 ms (15 of 16
pairs slower). Both produced 9459311143157445824. This remains open.

* Preventing inlining for all reduced functions cost 18% on scalar and
  also slowed SIMD. Combining that change with disabling the SIMD rewrite
  restored SIMD to 154.6 ms but kept the scalar loss. Removing the 8-byte
  cleanup cost 162.58 → 224.74 ms on scalar. Dropping inlinehint alone
  produced the same binary.
* On the M4 Pro, suppressing inlining only on short constant input calls
  still hurt scalar with both Apple Clang and Homebrew LLVM. Two simpler
  SIMD loops also lost. One vector per iteration took 87.44 vs 78.96 ms,
  and a guarded 32-bit partial sum took 90.98 vs 78.62 ms (16 alternating
  pairs each after two warmups, all checksums matched). The Mac was shared,
  so compare only within each pair series. None of these experiments landed.

Linux qualification at 4be6cff1 produced identical LLVM across all three
stages and identical stage 2 and 3 binaries. All 182 compiler tests passed
with zero live allocations, as did the targeted diagnostic, span, trial,
object reuse, analysis, LLVM, checker, resolver and hosted runtime tests.

### Mac JIT startup experiments and M1 Pro follow-up

Twenty alternating pairs on the M4 Pro after two warmups, output and
test results checked on every request. Trying eight immediate status
checks before the first post-EOF sleep moved four-test reruns 3.62 →
3.49 ms, winning only 9 pairs, and edits 6.26 → 6.45. Forcing the test
scratch directory to /tmp instead of the external drive gave mixed
results too, including krg repairs 25.54 → 27.43. Keep honoring TMPDIR.

In a separate instrumented JIT runner, median symbol resolution took
about 160 µs of 276 µs inside the runner for four tests, and 161 µs of
446 µs for krg. An experimental prebound table of libSystem symbols
moved work to dyld. Four-test reruns slowed 3.28 → 3.45 ms and 64 tests
18.50 → 20.12. Reversing the variants over 30 pairs reproduced the loss
(3.41 → 3.77 and 17.48 → 18.76 ms). Discarded all three experiments.

M1 Pro, Apple Clang 21, 16 measured rounds after two warmups. Applying
noinline separately at each short call and disabling the SIMD rewrite
recovered SIMD 174.41 → 156.60 ms but hurt scalar 161.89 → 177.97.
An emitted-IR experiment restricted to functions with only short callers
and no SIMD rewrite took 156.07 SIMD and 161.06 scalar vs 178.74 and
159.72. A constant-width clone with no SIMD rewrite took 151.57 and
158.71. All 216 runs in the latter series verified the operation count
and checksum. These last two prototypes are hypotheses for compiler
testing, not results for a shipped compiler.

### Fixed-input inlining policy on the M4 Pro

A scratch implementation kept short reductions out of line when every
direct call supplied a constant slice of at most 32 bytes. Mixed callers
retained the normal inlining policy. Sixteen rotating rounds after two
warmups, identical packet parser checksums throughout. With Apple Clang,
scalar was nearly flat (74.95 → 75.69 ms), but SIMD slowed 70.29 → 79.39
and disabling the SIMD rewrite as well cost 81.42. With Homebrew LLVM,
scalar was 67.49 → 67.02 and SIMD 71.51 → 79.54, or 83.04 with the
rewrite disabled. The M1 Pro result does not generalize. No policy change.
A clone for a known input width remains a separate experiment.

The separate clone did not transfer either. In scratch LLVM IR both
callers had a proven 32-byte extent. A noinline clone with that constant
substituted at entry slowed M4 Pro SIMD from 69.32 to 72.09 ms with
Apple Clang, and 69.55 to 76.14 with Homebrew. Combining the clone with
the disabled SIMD rewrite took 76.48 and 80.81 ms respectively. Sixteen
rotating rounds per toolchain, two warmups, checksums verified. Clang
used its host target for these IR experiments. Retain the current compiler
and keep the M1 SIMD regression open.

### Qualification after macOS pipe and Wasm caller-location fixes

At 4ab1a0ce the Linux rebuild had identical LLVM from all stages,
identical stage 2/3 executables and 182 passing tests with no live
allocations. The 22 top-level Wasm test groups passed on Linux and the
M4 Pro using Node 26.15.1 and requiring Wasm64. Linux Node 18 with
experimental memory64 could not run the full memory API tests.
The macOS closed-pipe tests also passed with a configured stack and a
worker thread, including ignored, blocked, caught and suppressed signals.
The kawk integration run matched all 562 cases and both closed-pipe tests.

### Full Linux comparison at 4ab1a0ce

Ryzen 7 9800X3D, Ubuntu Clang 18.1.3 (the lock specifies 23.1.4),
Go 1.27.3. The self-hosted compiler SHA-256 starts with 747df310e06f.
Ten interleaved rounds of bench/harness with -lang c,go,kern. Checksums
matched across all 13 main programs. Geometric mean of the 13 ratios
of mean release throughput was 1.45× C, computed from the displayed
Mops/s, with one main implementation per language. Every paired
throughput interval met the harness's 10% target. This does not imply
parity on every application, memory metric, or tail latency.

| Main program | Kern / C throughput | Kern / Go throughput |
| --- | ---: | ---: |
| vector | 1.93 | 3.46 |
| hash_table | 0.91 | 1.14 |
| btree | 0.97 | 1.26 |
| arena_ast | 1.39 | 2.98 |
| ring_buffer | 1.45 | 1.42 |
| wal | 0.96 | 1.20 |
| packet_parser | 2.46 | 6.24 |
| buffer_pool | 0.96 | 1.18 |
| page_frame_allocator | 1.03 | 1.14 |
| intrusive_run_queue | 0.99 | 1.14 |
| thread_pool | 3.27 | 1.61 |
| lock_protected_map | 3.56 | 2.08 |
| lock_free_queue | 1.31 | 1.78 |

The pool and locked map p99s were 2,172 and 2,098 ns vs Go's 879 and
1,639 ns. In a separate ten-round comparison using the same compiler,
Blood 0.0.26 and Rattle 3237c1496bb7 (--unproved -O3), checksums agreed.

| Mops/s | Kern | Blood | Rattle |
| --- | ---: | ---: | ---: |
| thread_pool | 68.2 | 10.9 | 84.7 |
| lock_protected_map | 91.5 | 11.0 | 113.2 |
| lock_free_queue | 1,034.5 | 911.6 | 1,169.1 |

### M1 Pro at 0eb2bfc3

Fresh bootstrap and the broken pipe and kawk suites passed. Nine measured
pairs after warmup with portable helpers. JIT won all 45 pairs, with
matching normalized results. Native → JIT in ms, krg break 130.35 → 28.53,
repair 121.66 → 27.72, rerun 15.21 → 11.40. Four tests edited 102.46 →
8.79 and unchanged 8.47 → 5.17. The edit target for small tests holds.
The 25 ms krg and 3 ms rerun goals remain open here.

### Fresh vector storage for zero literals

For optimized hosted native code, use the zeroed allocator for a first
resize with an unsigned integer zero literal. Only skip initialization
when capacity was zero. Nonempty vectors preserve their old prefixes,
and previously cleared storage must still be overwritten. The final
version preserves the debug helper ABI. Compared with the trial version,
release IR matched for vec_resize, hash_table and kzip. Debug IR matched
the original for all three.

Twelve alternating pairs after two warmups, all operations and checksums
matched. Linux hash_table 251.34 → 244.63 ms (12/12 wins), M4 Pro
348.12 → 352.69 (5/12). No clear Mac gain. On Linux vector 14.82 → 14.36,
buffer_pool 114.04 → 114.19, wal 369.41 → 369.58, packet_parser
52.91 → 52.91 and arena_ast 9.13 → 9.25. Mac wal moved 295.75 → 304.29
(5/12). kzip matched exact compressed bytes and passed gzip interoperability,
concatenation and malformed data checks on both machines. Ten paired runs
of mixed and random input showed no consistent compression or decompression
gain across hosts. Linux passed all 183 compiler tests with final emission.

### Linux x86-64 mutex handoff

Against 0731568e on the Ryzen, cache pthread_self per thread and keep
first use and contention out of the common path. Disassembly confirms
the steady uncontended path has no calls. Preserve the single extra CAS
for fresh contenders and the existing wake chain for parked waiters.

Four equal 144-pause intervals won the pool and map benchmarks but lost
all 12 pairs at 16 and 32 workers on 1,048,576 locked increments (16.09
→ 19.17 and 16.37 → 19.96 ms). Four intervals of 192 recovered throughput
but pushed pool p99 from 2.17 to 2.57 µs. Use 144 then up to three
intervals of 224. This trades a longer maximum spin for an earlier first
probe. Other CPUs may have different PAUSE costs.

Release builds, 40 alternating pairs after two warmups, matching operation
counts and checksums. Medians in ms except p99 in µs.

| Workload | Elapsed | Process CPU | p99 | Wins |
| --- | --- | --- | --- | --- |
| thread_pool | 14.589 → 14.266 | 58.271 → 56.547 | 2.18 → 1.98 | 40 |
| lock_protected_map | 43.540 → 41.115 | 162.793 → 151.722 | 2.10 → 1.90 | 40 |
| lock_free_queue control | 7.668 → 7.587 | 15.583 → 15.458 | 0.03 → 0.02 | 20 |

Pool voluntary context switches rose from 2,765 to 3,070. In 12 pairs the
increment driver won every pair at 1, 2, 4, 8, 16 and 32 workers, including
15.923 → 14.519 and 15.917 → 15.040 ms at 16 and 32. ksearch over selfhost
and std returned identical 450,142 bytes. End-to-end medians with 1, 4
and 16 workers were 12.267 → 11.916, 3.836 → 3.717 and 2.689 → 2.665 ms.
Linux and M4 Pro passed hosted tests, 12 handoff repetitions, scoped
mutex and stack trap tests and 132 fixture executions each. The TSan-only
fixture was skipped. No speed claim for macOS.

Ten harness rounds with matching checksums (Clang 18.1.3, lock specifies
23.1.4). Pool, map and queue respectively in Mops/s for release builds:
Kern 69.7 / 97.5 / 1046.3, Rattle 85.0 / 113.2 / 1186.8, Blood
11.2 / 11.1 / 907.5, Go 42.9 / 42.4 / 594.0, C 20.6 / 24.9 / 800.6.
Rattle still leads all three. The queue does not exercise the mutex.

### Assembly inspection in the Go bootstrap compiler

A recording Clang driver confirmed that both debug and release emit-asm
used -O1. Release inspection also missed release prelude selection and
optimization passes. Share native program preparation and optimization
level selection with build, retaining inspection without a main function.
The self-hosted compiler already selected its native flags. Real Clang
produced distinct debug and release assembly for tests/run/bitset_ops.kern
on Linux x86-64 and macOS arm64. Both cmd/kern and compiler/backend/native
test suites passed on both hosts. This improves profiling accuracy.
Single-module assembly can still differ from a partitioned executable.

### Ordered slice lengths in bootstrap analysis

After a short-destination return, an index below the source length also
fits the destination. The self-hosted compiler already proved this.
Go's show-bounds-checks suggested an unnecessary second guard. Compose
two facts about the same length value only at final marking, with a
bounded search and no new dataflow state. Reversed, bypassed and
one-short guards, changed indices and out-of-range offsets remain checked.

A 1,024-round dot product of shrinking byte slices changed the second
read from runtime-checked to proven. Checksum 1081709352704 throughout.
The initial 24 alternating pairs won only 9 on M4 Pro and 13 on Linux.
LLVM already removed the extra check. Linux executable disassembly matched
exactly, including after restricting the rule to nonnegative offsets.
No measured runtime win. Release ksearch over selfhost and std matched
all 409,767 output bytes before and after on both hosts.

Linux and M4 Pro passed the optimizer, analysis and CLI packages and
the native/interpreter differential tests for random programs, non-strict
boundaries and ordered lengths in debug and release.

### Read runtime inputs alongside project discovery

On repeat native and JIT test requests in a stdio session, start a scoped
reader while loading the project. Join before checking the cache. Frame
all runtime and runner bytes exactly as before. Retry serially on a failed
read or spawn. Every requested test still executes. The runtime-input test
now changes a header without changing its size or modification time.

Four-test M4 Pro instrumentation put runtime discovery around 0.44 ms.
Reusing a scratch key, streaming files through one vector and packing the
inherited process environment without per-entry vectors each produced
mixed end-to-end results. Discarded all three. Concurrent discovery also
had a noisy first M4 run under load (four-test reruns 10.22 → 11.31 ms).
Reversing order on a quieter host gave 3.98 → 3.69 ms.

Alternating pairs using bench/dev/jit_tests.py workloads with identical
edits in two persistent sessions, two warmups, normalized replies compared
on every request. Medians in ms. Linux native (30 pairs) and M4 Pro JIT
(36 pairs) used the final scoped join. M1 Pro JIT used the first version
with project loading inside the spawn result branches, 30 pairs per order.

| Workload | Linux | M4 Pro | M1 Pro forward | M1 Pro reverse |
| --- | --- | --- | --- | --- |
| Four tests, edit | 4.81 → 4.79 | 6.55 → 6.19 | 7.51 → 7.23 | 7.51 → 7.23 |
| Four tests, rerun | 0.87 → 0.83 | 3.65 → 3.39 | 4.41 → 4.10 | 4.41 → 4.09 |
| krg break | 21.21 → 21.03 | 20.96 → 20.50 | 26.62 → 26.49 | 26.52 → 25.66 |
| krg repair | 20.77 → 20.57 | 20.70 → 20.34 | 26.41 → 25.83 | 25.87 → 26.06 |
| krg rerun | 1.57 → 1.52 | 6.40 → 6.09 | 9.94 → 9.60 | 10.22 → 9.62 |
| 64 tests, edit | 8.57 → 8.53 | 26.43 → 24.54 | 28.96 → 28.71 | 28.89 → 28.71 |
| 64 tests, rerun | 2.39 → 2.37 | 20.97 → 20.69 | 23.93 → 23.77 | 23.88 → 23.67 |

Four-test reruns won 29/30, 31/36 and 60/60 respectively. Both Macs
still miss 3 ms and M1 krg repair remains mixed. M4 instrumentation put
roughly 2.5 ms inside observation alone for four tests. Linux and M4
passed the dev, guided and applicable JIT tests. Linux passed all 183
compiler tests in each mode, all 184 debug allocation reports balanced,
no release reports.

### Process startup and empty test directories

M4 Pro, four JIT tests. Parent instrumentation (136 observations after
the first edit/rerun) gave median 176 µs in spawn, 1,630 µs to the ready
marker and 382 µs from marker to collected status. A separate instrumented
runner across 256 trials put about 1.50 ms between spawn return and main,
24 µs reading the bundle and 215 µs linking. Parallel trials were paired
by start order, so these splits are approximate.

Launching by the stable helper name instead of the suite symlink lost
17/30 four-test reruns and 22/30 at 64 tests. Compiling C support at -Os
moved four-test reruns 3.25 → 3.14 ms but krg reruns 5.72 → 5.94 ms.
Varying worker counts from 6 to 64 found no consistent improvement across
krg and 64 tests. A smaller inherited environment improved timings in
an exploratory run but changes observable process behavior. Retain the
whole environment and the existing launcher.

Instead remove empty test directories directly, falling back to known
spill paths on DirectoryNotEmpty. Retained launch images keep their
cleanup. Linux strace across six 64-test requests counted 384 attempted
suite.N unlinks before and zero after. Property capture with oversized
output exercised both successful removal and ENOTEMPTY followed by
probe cleanup and successful retry.

Alternating native Linux pairs, two warmups, normalized replies matched.
At 64 tests reruns moved 2.356 → 2.284 ms (22/24 wins), then 2.382 → 2.299
with order reversed (24/32). At 256 tests 6.558 → 6.335 (20/24) and
6.560 → 6.345 (25/32). Four tests 0.837 → 0.829 and krg 1.534 → 1.525
showed little change. No clear M4 Pro JIT win in 30 pairs, 64 tests
19.10 → 19.23 ms, four 3.69 → 3.66 and krg 6.61 → 6.20. Both hosts passed
test driver, dev tests, watch, capture, properties, interpreted suite,
guided and applicable JIT test cases. The Mac startup target remains open.

## 2026-12-31 · Starting single-use macOS test runners between edits

Opt in with `KERN_DEV_JIT_PREWARM=1` in JIT stdio sessions. The savings
come from moving process startup outside the request. Every test still
links and runs in a fresh process. The session can retain up to eight
idle runners (about 1.7 MB resident each in a review sample, including
shared pages). A final batch may start and never be used. No clean build
or runtime speedup is implied.

Discarding unclaimed runners on each request made a narrow failing krg
edit slower in the first pilot (22.87 → 32.45 ms). Keep the unused
processes. A killed runner or an older helper also broke the next request.
Require a greeting before sending the test, disable speculation if the
handoff fails and never retry a submitted test. The final defensive change
caps the greeting wait at 50 ms for helpers waiting on stdin.

Medians in ms, two warmups per session, four blocks with alternating
session order, persistent LLVM worker, baseline compiler versus handshake
candidate using the same rebuilt helper. These measurements precede the
50 ms cap. Compared normalized replies including expected failures and
repairs. Neither session ran alongside its competitor.

| Request | M4 Pro continuous (40) | M1 Pro continuous (24) | M1 Pro 25 ms pause (24) |
| --- | ---: | ---: | ---: |
| Four edit | 5.87 → 4.81 | 7.21 → 6.00 | 12.47 → 8.67 |
| Four rerun | 3.14 → 2.54 | 4.14 → 3.33 | 7.26 → 3.59 |
| krg fail | 18.86 → 19.02 | 25.94 → 25.16 | 26.08 → 24.05 |
| krg repair | 19.01 → 17.94 | 26.52 → 23.39 | 26.24 → 24.23 |
| krg rerun | 5.47 → 5.25 | 9.41 → 8.12 | 10.26 → 7.41 |
| 64 edit | 20.23 → 20.31 | 28.72 → 28.10 | 30.59 → 28.13 |
| 64 rerun | 15.86 → 16.09 | 23.71 → 23.18 | 25.24 → 22.88 |

For same-compiler off/on comparisons run `python3 bench/dev/jit_standby.py`
with `--compiler` and `--runner`, then repeat with `--gap-ms 25`. Under
concurrent regression suites on the M4 Pro, the capped version moved
continuous four-test reruns 3.32 → 2.86 but krg repairs 23.34 → 37.92
and 64 reruns 26.25 → 26.94. Load varied substantially between blocks.
Keep this opt-in. The 3 ms target remains open on M1 Pro. Larger suites
still pay for every launch beyond the first eight.

M1 Pro passed the JIT suite including loss before and after handoff.
M4 Pro passed focused JIT, dev, guided, property and test driver gates
and JIT with the option unset. Linux passed the applicable focused tests
and 183 compiler tests in both debug and release, zero live debug
allocations. Linux does not use the macOS runner.

### JIT bundle staging during runtime validation

M4 Pro, opt-in prewarmed sessions. An independent instrumented run
measured about 0.54 ms for input validation, 0.48 for staging and
cleanup, and 0.98 for four parallel trials. Capturing a finished child
added only about 4 µs after reaping. Concentrate on staging.

Tried three other approaches in scratch.

- Parallel runner startup improved a first four-test burst (2.77 → 2.56
  ms rerun), then 2.71 → 2.75. A background refill thread helped some
  bursts but not consistently. In a reversed-order repeat four-test
  reruns moved 5.38 → 5.55 and krg repairs 20.93 → 21.65. Neither landed.
- Writing the next bundle and prelinking guests between requests reached
  1.45 ms instead of 2.38 on four tests with a pause in the independent
  prototype. Bursts went 2.70 → 2.97. Rejected keeping mutable artifacts
  across idle periods and doing link work before a request.
- Staging every request on an additional thread improved paused reruns
  (2.54 → 2.09, 36/42), but paid to stage stale objects on edits
  (5.34 → 6.00 ms). Dropped the extra thread and the work on source edits.

Instead build a fresh private bundle once the project and manifest match,
while the existing runtime reader finishes. Use it only after the same
complete byte checks as before. Drop it on any invalidation or early
return. A test changes the C test runner to reverse a verdict with the
project unchanged, repeats the request, restores the runner and repeats
again. It also changes a same-length header while preserving mtime.

Compared against d7268d8d, with the persistent LLVM worker, two warmups
per session and matching normalized replies. Medians in ms. Alternating
session order in four blocks, then repeating with compiler order reversed.
Measured before extracting the shared eligibility predicate.

| Continuous requests | 48 samples | 40 samples, reversed |
| --- | ---: | ---: |
| Four edit | 4.91 → 4.65 | 4.90 → 4.69 |
| Four rerun | 2.65 → 2.54 | 2.60 → 2.52 |
| krg fail | 19.92 → 20.09 | 19.60 → 19.32 |
| krg repair | 18.97 → 18.99 | 18.43 → 18.31 |
| krg rerun | 6.03 → 5.76 | 5.83 → 5.44 |

Four-test reruns won 34/48 and 30/40. With 25 ms pauses the same
comparison was flat (2.73 → 2.73, 12/24), and krg reruns went 5.25 →
5.46. A separate alternating-request run with pauses gave four-test
reruns 2.20 → 2.00 and krg 5.55 → 5.73. Host load fluctuated. Source
edits skip staging so don't attribute shorter edit times to this change.
No M1 Pro timing for this refinement. Linux has no macOS JIT path.

The final version passed the local JIT suite, targeted development and
diagnostic checks, and Go tests lint. Linux passed the applicable focused
tests plus 183 compiler tests each in debug and release. A debug Mac
compiler also passed JIT session, runtime mutation and helper loss tests
with the allocation-report checks enabled.

### Native and JIT smoke comparison at 4615b8d8

M4 Pro, prewarming enabled, LLVM and LLD workers configured, four
measured rounds of bench/dev/jit_tests.py. The benchmark compares
normalized results and alternates the engine tested first. Median ms,
native → JIT. This compares engines, not the staging change alone.

| Workload | Edit | Unchanged |
| --- | ---: | ---: |
| Four ordinary tests | 87.46 → 4.93 | 5.61 → 2.35 |
| krg repair | 99.82 → 18.59 | 8.62 → 5.03 |
| 16 expected traps | 92.73 → 8.08 | 10.63 → 4.90 |
| Four properties, 25 cases each | 312.60 → 192.22 | 269.71 → 184.47 |

All replies agreed. This short run identifies the next bottleneck.
Property cases still launch one runner at a time. Explore preparing
single-use processes ahead of dispatch, keeping test execution ordered,
including the first failure, saved cases and shrinking.

### Ordered property cases with overlapping runner startup

With `KERN_DEV_JIT_PREWARM=1`, generate a bounded queue of deterministic
inputs and start a fresh helper for each. A helper gets its own input
through the same environment entry as a cold start. Only the oldest
helper receives the program. Drop the rest at the first failure, before
shrinking. Saved inputs, retries, replay, guided cases and shrink probes
keep the existing path. A failed handshake can fall back before dispatch.
A submitted case is never repeated to recover from a runner failure.

On M4 Pro the byte-packing example took 177.58 ms on af7c8eb1, then
91.44, 67.54 and 66.52 ms with two, three and four slots respectively
(nine rotating rounds, prototype). Use at most four slots including the
active case and count ordinary idle runners against the job limit.
Extra starts are wasted on early failures. No change to the default.

Same release compiler and runner with prewarming off and on, M4 Pro,
LLVM worker enabled, four alternating blocks, two warmup rounds and
three measured rounds per block. Median request time in ms. Reproduce
with `python3 bench/dev/jit_standby.py --workloads props-4x25 properties property_lab --rounds 3`
and the built compiler and runner paths. The examples are unmodified
and the benchmark checks case counts and normalized replies.

| Request | Off | On | Faster |
| --- | ---: | ---: | ---: |
| Four properties × 25 cases, edit | 182.46 | 72.55 | 12/12 |
| Four properties × 25 cases, rerun | 180.17 | 68.62 | 12/12 |
| Byte packing, 100 cases, rerun | 178.37 | 67.07 | 12/12 |
| Property lab, 400 cases, rerun | 821.75 | 286.24 | 12/12 |

The 400-case example also exercises manual generators and a stateful
stack. A separate cold/warm test compares the actual sequence of file
writes through a failure, shrinking, retry, capture, saved input and
repair. It requires fresh thread-local state and EOF on stdin. Tested
dead and incompatible helpers as well as death after accepting a frame.
A first test inferred dispatch from process startup and failed once.
It now inspects what the helper actually received, since the greeting
can time out before the driver sends any input.

Focused M4 Pro tests passed with release and debug compilers, including
debug allocation checks. Linux passed applicable regression tests plus
183 self-hosted tests in each mode. The Linux path does not run this JIT.
No laptop timing for this change. The remaining cost includes a separate
link, guest execution, process exit and collection per generated case.

### M1 Pro property retest at 4262286d

All 15 JIT tests passed. Standby off/on medians in ms, 12 pairs each,
with matching normalized replies. Four properties of 25 cases each went
from 218.18 to 101.83 on edit and 213.79 to 98.10 on rerun. The 100-
and 400-case examples went from 214.46 to 95.49 and 875.71 to 396.85
on rerun. Standby won all 48 property pairs. Four ordinary tests took
6.03 on edit and 3.32 on rerun with standby. The krg failing edit
regressed from 26.54 to 26.79, repair improved from 25.97 to 24.31
and rerun improved from 9.64 to 8.77. Standby remains opt-in.

### Reuse matching positions in bounds joins

Sampling krg repairs on M4 Pro identified send_bounds as the hottest
Kern leaf. A fork preserves the order of its parent's facts. Check
the same position before scanning the incoming set. Still search on
a miss, including after a swap, to preserve the exact order used by
the fuel-limited proof search. The worst case remains quadratic.

Release compilers based on 0d39dd7e, identical candidate sources as
input. Median wall ms for emit-llvm --release including process startup
and stdout capture, two warmup pairs then ten alternating pairs. Every
pair emitted identical bytes and the candidate won all ten in each row.

| Host | Input | Before | After |
| --- | --- | ---: | ---: |
| M4 Pro | tools/krg | 31.93 | 28.70 |
| M4 Pro | selfhost/main.kern | 305.38 | 255.11 |
| Linux x86-64 | tools/krg | 26.64 | 23.80 |
| Linux x86-64 | selfhost/main.kern | 304.02 | 269.48 |

These exclude native optimization and linking. M4 Pro prewarmed JIT,
four alternating blocks of 12 edits per compiler after two warmups
per block, matching normalized responses. Affected krg failure went
from 19.20 to 18.39 ms and repair from 18.05 to 17.31. Rerun stayed
at 5.31. Full krg repair went from 19.83 to 19.30 and rerun slipped
from 5.47 to 5.56. Another sample still shows join, add and path
search costs. Unchanged reruns need a separate improvement.

Linux passed the focused bounds and budget suite and all 184 self-host
tests in debug and release. M4 Pro passed all 184 in debug. The new
test covers reordered, shortened and empty incoming sets.

### Bounds join follow-up on M1 Pro and local experiments

The laptop compared the bounds patch against the same sources without
the IR changes, including the same CSV library update. Release LLVM
emission fell from 40.71 to 35.57 ms on krg and 408.22 to 328.65 ms on
selfhost (ten alternating pairs after two warmups, all outputs identical).
The reordered-facts test passed in both interpreter and native modes,
debug and release. Prewarmed krg JIT medians in 20 pairs with matching
replies were 24.54 to 23.27 ms on failure, 23.23 to 22.34 on repair
and 8.61 to 8.17 on rerun. The worker ran on every measured edit.
The rerun target remains open.

Two M4 Pro scratch experiments stayed out of main.

* Transferring buffers to the first incoming block instead of copying
  them left the krg cycle essentially flat (41.26 to 41.23 ms) and
  selfhost IR emission went from 253.81 to 255.18 ms. An initial parity
  run overlapped a source edit and failed. With fixed inputs the IR
  matched across all ten measured pairs. Keep the simpler borrowed API.
* A dev test prototype retained std ownership results after successful
  analysis with unchanged configuration, retained library trees and
  project body edits only. Four blocks of 12 prewarmed JIT iterations
  matched normalized replies. Affected krg repair went from 17.62 to
  16.98 ms and four-test edits from 4.63 to 4.38, but full krg repair
  went from 19.53 to 20.31. The affected cycle was flat at 42.54 vs
  42.52. Require repeatable cycle savings and invalidation tests for
  library edits, new imports, manifest changes and failed checks before
  shipping any reuse of ownership results.

### Consecutive reruns and first access to the Mach-O bundle

M4 Pro, release compiler from e7827ec1, JIT debug guests. Instrumented
the runner in scratch with CLOCK_UPTIME_RAW and logged timestamps just
before entering the guest. Across 26 krg requests (312 processes), the
first eight prewarmed helpers often finished mapping the same 641,945
byte file within a few microseconds of one another. The median mmap call
took 454–557 µs across two samples. The four later helpers in a typical
request took about 2 µs each. These waits overlap. Adding them would
greatly overstate the opportunity. The cause of the shared delay is
unknown. Symbol resolution took about 150 µs per process.

Trials below used uninstrumented builds, alternating order, two warmups
per session and matching normalized results. No production changes.

* Reading up to 4 MiB into a private buffer instead of mapping it left
  the affected krg rerun flat (6.62 to 6.60 ms), and 64 tests slowed
  from 14.77 to 15.72 ms in 40 pairs. Host load varied.
* Raising the standby cap from 8 to 16 helped the affected krg rerun
  (5.14 to 4.72 ms) but slowed the whole failure, repair and rerun
  cycle (41.06 to 41.97 ms, 18 wins in 40). Starting cold processes
  first instead slowed the 64-test cycle from 31.95 to 33.37 ms.
* Combining the whole bundle into a single write initially improved
  affected krg reruns from 5.28 to 5.01 ms (38/48), but a separate
  fixed-source run reversed the result (6.18 to 6.36 ms). A bounded
  BufWriter of 256 KiB or 1 MiB failed to show a consistent benefit
  across edits and reruns. Keep the streaming writer.

Run from the repository root with the same LLVM worker for both sessions:

    python3 bench/dev/jit_standby.py --rerun-only --workloads tests-4 krg krg-all tests-64 properties --rounds 5

The new mode builds once per session, then checks binary reuse and a
nonempty test result on every request. In 20 pairs, prewarming off/on
medians in ms were 3.16/2.47 for four tests, 5.27/5.52 for affected krg,
5.84/5.82 for all krg, 28.92/19.88 for 64 tests and 209.86/86.90 for
the 100-case property example. Work after a reply can delay the next
request. Keep measuring bursts alongside requests with a pause.

Use --baseline-compiler and/or --baseline-runner for paired builds with
prewarming on both sides. Exercised each option alone and together on
macOS. On Linux a synthetic stdio peer confirmed rejection of changed
test counts and unexpected rebuilds. Linux does not run the macOS JIT.

### Share LLVM helpers when writers process multiple units

First tried reducing the work done by each isolated JIT process. A
scratch runtime omitting rt_net, rt_rand and rt_signal on workloads
that don't call them moved consecutive krg reruns from 5.530 to 5.528
ms and four tests from 2.456 to 2.409 (96 pairs on M4 Pro). Affected
krg repair went from 17.41 to 17.32 ms in 40 pairs. This was a cost
estimate only. Kept the complete runtime and fresh per-test links.

The compiler profile showed repeated scans of every function for worker
thunks, equality and reductions in each LLVM unit. Generate two shared
text blocks once per partition when serial emission or more units than
writers would repeat that work. The two insertion points preserve exact
declaration order. The storage dies with the partition.

Always sharing on split builds hurt Linux compiler rebuilds in a small
trial (debug 489 to 495 ms, release 2269 to 2318, four pairs). M4 Pro
went 449 to 417 and 1587 to 1558 in three pairs. That experiment
captured every unit using a Clang wrapper, matching all bytes on both
hosts. Keep fully parallel units independent to avoid serializing their
setup. These clean build timings describe the discarded version.

Final change, affected krg with a persistent LLVM worker. Wall medians
in ms, four alternating blocks after two warmups per session. Apple
uses prewarmed JIT and Linux uses native tests. Local and Linux base
compiler sources precede the laptop's intervening library updates.
Within each comparison the two builds used matching project inputs.

| Host | Pairs | Fail before / after | Repair before / after |
| --- | ---: | ---: | ---: |
| M4 Pro | 64 | 18.40 / 18.03 | 17.27 / 17.08 |
| M1 Pro | 40 | 24.93 / 23.88 | 23.21 / 22.21 |
| Linux | 36 | 22.59 / 22.65 | 22.50 / 22.53 |
| M4 Pro, KERN_CODEGEN_JOBS=1 | 40 | 27.49 / 25.90 | 26.45 / 24.85 |
| Linux, KERN_CODEGEN_JOBS=1 | 36 | 31.21 / 29.83 | 31.08 / 29.60 |

At default parallelism full krg repair moved 19.36 to 19.14 on M4,
25.07 to 25.16 on M1 and 22.85 to 22.82 on Linux. Four-test edits
moved 4.77 to 4.66 on M4 and 5.91 to 5.97 on M1. Unchanged reruns
skip this code. M1 four-test reruns still took 3.34 ms. To reproduce
use bench/dev/jit_standby.py with --baseline-compiler, --compiler,
--runner, --workloads krg krg-all tests-4 and --rounds 10 on Apple.

On M4 and Linux a forwarding worker compared the actual LLVM inputs
byte for byte for krg. Both versions emitted 32 initial units, then
one per break and repair and zero on rerun. An older Linux worker
fell back to Clang, so we discarded that run and rebuilt the worker
from source. The reduction test compares all four units from serial
and parallel writers, including the vector intrinsic declarations.
It passed on M1 Pro under native and interpreter, debug and release.
Linux passed 184 tests in both modes and the focused parallel, object
cache and worker suites. M4 passed 184 in both modes and focused JIT
and development tests. Debug allocation reports had no live allocations.

## 2026-12-31 · Clean builds and packed IR validation

Baseline `824ffe42`. Five rounds after one warmup of
`bench/dev/realworld.py -w krg-release,go-kern` and compiler_rebuild.py.
Wall medians in ms, Kern / Go where paired. M4 Pro used Clang 23.1.8 and
Go 1.27.5. Linux 9800X3D used Clang 18.1.3 (lock specifies 23.1.4) and
Go 1.27.3. Local Clang tracing may overlap the final Mac rebuild pair.

| Machine | krg release | Matched debug | Matched release | Compiler rebuild |
| --- | ---: | ---: | ---: | ---: |
| M4 Pro | 209.18 | 199.80 / 259.27 | 391.96 / 444.24 | 1616 / 1488 |
| Linux | 244.65 | 127.71 / 210.81 | 357.70 / 406.27 | 2245 / 1310 |

Both rebuild medians are under twice Go. The generated workload still
misses 100/250 ms. Linux krg ranged from 240.39 to 273.24 ms.

Linux harness, seven runs per language, all 13 checksums agreed in both
groups. Geometric mean of the 13 ratios from printed release throughput
was 1.462× C and 1.766× Go. Vector reached 1.96× C. Btree RSS was 1.23× C.
Pool and locked map throughput beat Go, but p99 took 1977 vs 587 ns and
1910 vs 1550 ns. Queue p99 took 29 vs 40 ns. In the separate Blood and
Rattle run Kern reached 1.558× Blood and 1.005× Rattle (3237c1496bb7,
--unproved -O3). That average hides eight losses to Rattle, including
arena_ast at 0.802× and pool, locked map and queue at 0.818/0.854/0.883×.

### Rejected LLVM experiments

On the generated scale-1 build, limiting inlining of loop callees to one
or four per caller cost 420/435 ms vs 382 on M4. Size hints on large
loop-heavy functions cut 395 to 343/329 ms but slowed a 2,000-iteration
varying-seed execution from 124.42 to 132.64/132.47 ms. Linux went from
361 to 345/336 ms and 129.69 to 131.16/132.10 ms respectively. Disabling
unrolling gave 358 to 353 ms on Linux. An initial 395 to 376 ms on Mac
reversed to 420 to 430 ms with identical generated LLVM and reversed
build order (five wins in ten). Kept the original settings.

### Packed joins

Sampling the generated build pointed to propagate. Skipping equal
entries and reusing the per-block buffer cut debug LLVM emission from
52.91 to 49.88 ms on M4. Packing snapshots lets one intersection handle
64 definitions. A masked XOR rejects ownership differences in either
direction. A new test exercises both directions and requeue behavior
across word boundaries, including a one-bit final word.

Release emit-llvm, ten alternating pairs after two warmups on the same
patched inputs. Each pair produced byte-identical LLVM. Times include
writing the IR to a pipe and exclude LLVM optimization and linking.

| Machine | Generated | krg | Kern itself |
| --- | ---: | ---: | ---: |
| M4 Pro | 63.39 → 51.53 | 27.11 → 25.79 | 243.15 → 232.14 |
| Linux | 64.48 → 54.81 | 23.80 → 23.34 | 269.40 → 261.36 |

All ten pairs improved in each cell except Linux krg (eight). Both
machines passed 185 native compiler tests in each of debug and release,
zero live allocations reported in debug, plus focused Go integration
tests for validation, ownership, outputs, budgets and bounds.

Full generated release builds, alternating order with output checks,
one warmup pair. Linux improved 358.60 → 348.15 ms (11 of 12).
M4 moved 460.62 → 470.76 ms (6 of 12) then 439.40 → 429.31 ms
(11 of 16) starting with the candidate. Spotlight indexing was active
between runs. Mac end-to-end impact is inconclusive. Repeated execution
checksums agreed throughout. No runtime speedup attributed to validation.

M1 Pro independently reversed just the 13 packed validation files.
Release emission fell 35.304 → 33.671 ms for krg and 329.609 → 313.589
for Kern, ten wins each and identical LLVM. The join test passed under
native and interpreter in both modes. Linux also passed TestSelfhostIR.

A separate scratch trial kept Arena.grow cold and out of line. Across 60
alternating pairs arena_ast moved 9.063 → 9.047 ms on M4, 8.968 → 8.973
on Linux with the IR tests running. No compelling gain, discarded.

### Scheduling validation by IR volume

Compared with packed joins (`558c092b`). Functions vary widely in size.
For 128–1023 functions, parallelize at 16,384 steps and give each
worker 16 functions at a time. Retain 64 per batch for 1024+ functions.
Using 16 everywhere gave no consistent benefit on the compiler.
The smaller inputs still run serially.

Release LLVM emission in ms, same two warmups and ten alternating pairs.
All outputs matched byte for byte.

| Machine | Generated | krg | kawk | Forge | kzip | Compiler |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| M4 Pro | 52.55 → 48.38 | 26.34 → 25.43 | 36.58 → 34.78 | 19.39 → 18.76 | 25.76 → 25.59 | 242.41 → 247.47 |
| Linux | 54.45 → 50.64 | 23.29 → 21.65 | 34.36 → 31.90 | 16.41 → 15.88 | 20.23 → 20.51 | 262.98 → 261.05 |
| M1 Pro | — | 33.74 → 32.80 | 47.32 → 45.13 | — | — | — |

krg and kawk won 59 of 60 pairs across the three machines. No consistent
change on kzip or the compiler, which retain their previous scheduling.
Full generated release builds moved 390.34 → 393.33 ms on M4 (5/12)
and 349.13 → 347.87 on Linux (8/12). LLVM and linking still dominate.

Both M4 and Linux passed 186 native tests in debug and release, no live
debug allocations, plus bounds, budget and proof integration tests.
M1 Pro passed the new partial-batch rejection test on both engines and
optimization modes. M4 passed the interpreter check too.

### Profiling private functions in split builds

The old Clang profiler counted hidden definitions but missed private
Kern bodies with internal linkage. In a release trace of krg that hid
51 of 198 bodies, including work accounting for 183 of 650 ms of
attributed function time on M4 and 341 of 1,186 ms on Linux. Forge
lost 39 of 180 bodies, 132 of 365 ms and 178 of 708 ms respectively.
These are sums of trace intervals across parallel jobs, not elapsed
build times. The updated definitions and imports columns count numbered
Kern functions only. Generated helpers stay in Clang unit durations.

With compiler sources through `46e19137`, two detailed rounds placed
krg.main at 84 ms on M4 and 119 ms on Linux. Forge.execute and
Forge.run_build shared unit 1 on both hosts. The following experiments
stayed in scratch. Timings below exclude tracing.

* Holding mutating scalar calls out of line in large callers cut the
  generated M4 build from 381 to 338 ms but slowed 2,000 executions
  from 126 to 136 ms. Six alternating rounds, verified checksums.
* Taking a snapshot before importing nested helpers removed 50 LLVM
  copies from kawk and ten from Forge on each machine. In 12 pairs kawk
  built in 334 → 328 ms on Linux and 251 → 253 ms on M4. Processing
  500,000 records matched system awk but took slightly longer on both
  machines (39 and 44 ms workloads, about 0.3 ms slower each, 40 pairs).
* Separating callees above 512 steps from their sole callers moved
  Forge.execute to another unit but increased median builds on both
  machines. kzip improved 148 → 145 ms on M4 and 154 → 146 ms on
  Linux. krg regressed 207 → 239 and 245 → 342 ms respectively.
* Lowering the bulk ABI threshold to 32 bytes for owning types made
  krg substantially worse on both machines (207 → 309 and 241 → 325 ms,
  zero wins in ten pairs on each). Holding calls returning owned records
  out of line in large functions improved M4 krg and Forge by about
  8 ms but lost 5 ms on kawk. Linux was mixed. Neither policy landed.

Verified all 13 bench/dev test_*.py tests on M4 and Linux. Project
builds on each machine reported 198 krg and 180 Forge functions in
nine and five units respectively. The Linux single-file stress run
checked the executable checksum and reported 300 functions.

### macOS debug compilation fallback

Instrumented scratch builds through `46e19137` timed entry into native
object generation and completion of the first object pass. On Linux
Clang 18.1.3 the remaining time to process exit was 17–24 ms across
krg, Forge, kawk and the generated program in debug and release.
On M4 Pro with Homebrew Clang 23.1.8 the release tail was 24–27 ms.
Debug took 91–98 ms after object generation. Further timestamps showed
a second compilation before the linker started. Eight measured builds
per combination with a warm runtime cache.

Clang's printed job contained `-fno-color-diagnostics`. Accept precisely
that diagnostic formatting switch. Other unknown options and mismatches
still discard speculative objects. A regression test combines the new
flag with an optimization override and checks a longer lookalike too.

Uninstrumented M4 Pro, fresh application builds with warm runtime cache,
alternating order, one warmup pair. Same output path and sources for both
drivers. Wall medians in ms. Every measured pair produced byte-identical
executables and the candidate won all 66 pairs.

| Debug application | Before | After | Pairs |
| --- | ---: | ---: | ---: |
| krg | 150.30 | 91.32 | 12 |
| Forge | 141.00 | 87.80 | 12 |
| kawk | 154.46 | 99.32 | 12 |
| kzip | 134.52 | 87.05 | 12 |
| Generated scale 1 | 193.16 | 121.53 | 12 |
| Compiler | 474.81 | 313.75 | 6 |

Checked the generated checksum, kawk sum and rebuilt compiler checking
itself. Both M4 and Linux passed 186 native tests per mode with zero
live debug allocations and the backend job test across both engines.
M4 passed Homebrew and Apple backend comparisons, parallel codegen,
target checks, and LLD, fallback and system linker tests. This change
only affects matching macOS debug jobs. The generated debug benchmark
still misses 100 ms.

### Fresh compiler and native kit qualification

From a clean archive of `66c8291e`, successive release compilers matched
byte for byte and checked their own source on both machines. Five rounds
of realworld.py, one warmup. Times in ms. Both generated workloads still
miss the 100/250 ms clean targets even though they finished ahead of Go.

| Machine | Generated debug Kern / Go | Generated release Kern / Go | krg release | Compiler debug / release |
| --- | ---: | ---: | ---: | ---: |
| M4 Pro | 121.42 / 265.67 | 415.15 / 459.50 | 212.04 | 343.28 / 1467.78 |
| Linux | 120.70 / 210.83 | 343.06 / 410.12 | 240.48 | 489.31 / 2209.41 |

The source checkout had optional helpers that a native kit user could
not build from the kit. Include their sources and builders, keep all
three opt-in and document the required libraries. No automatic discovery
of executables in a project directory.

Relocated development kits built with the same source and the updated
staging scripts. Used the kit compiler and standard library with
`realworld.py -w krg-edit-test --rounds 12 --warmups 2`. Each setting
used a separate session, measured sequentially. Each edit shifted lines
and omitted eight unaffected tests. The default reused seven of eight
objects and the worker configurations reused 31 of 32. Medians in ms.

| Machine | Engine and helpers | Failure | Repair |
| --- | --- | ---: | ---: |
| M4 Pro | Native default | 144.43 | 146.13 |
| M4 Pro | Native LLVM and LLD workers | 82.12 | 80.23 |
| M4 Pro | LLVM worker and prewarmed JIT | 17.72 | 19.00 |
| Linux | Native default | 62.92 | 62.89 |
| Linux | Native LLVM and LLD workers | 17.82 | 17.89 |

Both hosts rebuilt and repacked after relocation with identical archives,
passed failed-update recovery without Go and ran address and thread
sanitizer checks. Built the workers using only the extracted sources
and local development libraries. Two successive example test requests
passed on each platform, with worker activity and native fast linking
confirmed. Apple silicon also passed both JIT requests. These optional
configurations meet 25 ms for krg. Default native sessions still miss it.

### One-command development setup

Added optional `scripts/setup-dev.sh` for the native LLVM and LLD
launcher and `scripts/setup-dev.sh --jit` for prewarmed Apple silicon
tests. The launchers resolve the compiler and helpers from their own
directory. No exported shell settings or system installation needed.
The compiler and test selection policies are unchanged.

Both hosts produced byte-identical development archives after relocation
and passed failed-update recovery and sanitizer checks. Built helpers
from the extracted archives, moved the installations to paths with spaces
and invoked the launchers by name from a separate project. A forced C++
build failure preserved existing binaries in the checkout tests.

Twenty measured cycles after two warmups per session. Each cycle broke
and repaired krg.ascii_lower with line shifts or changed the expected
product in the stack example, then requested a rerun and check with no
added delay. Checked test counts, actual engine on failures, worker
activity and fast linking for native edits. Wall-clock medians in ms.
These measure the new launchers directly, without a comparison to the
same settings selected by hand.

| Machine and launcher | Workload | Failure | Repair | Rerun | Check |
| --- | --- | ---: | ---: | ---: | ---: |
| Linux kern-dev | krg | 18.03 | 17.83 | 1.44 | 0.14 |
| Linux kern-dev | stack | 5.26 | 5.21 | 0.85 | 0.09 |
| M4 Pro kern-dev | krg | 73.46 | 75.38 | 11.05 | 0.56 |
| M4 Pro kern-dev | stack | 20.39 | 21.16 | 8.44 | 0.28 |
| M4 Pro kern-dev-jit | krg | 15.97 | 16.40 | 7.60 | 1.71 |
| M4 Pro kern-dev-jit | stack | 4.87 | 4.56 | 3.17 | 0.79 |

Mac reruns still exceed 3 ms. The JIT runner starts fresh isolated
processes after each reply, so the next request can wait on replenishment.

### Parallel refill of idle JIT test helpers

After flushing a reply, split four or more missing helpers between the
caller and one scoped thread. Keep the same demand, job limit and cap
of eight. On thread creation failure the caller handles the entire
refill. Each child still accepts one test only.

M4 Pro, compiler sources at 688efd10 with and without the refill change.
Ran bench/dev/jit_standby.py with --baseline-compiler, --compiler,
--runner, --rounds 24 and --workloads tests-4 krg krg-all tests-64
with the LLVM worker enabled. Four alternating blocks, two warmups per
session, no artificial gap. Normalized replies agreed. Median ms and
candidate wins in 96 pairs follow.

| Workload | Request | Serial | Parallel | Wins |
| --- | --- | ---: | ---: | ---: |
| Four tests | Edit | 4.789 | 4.614 | 73 |
| Four tests | Rerun | 2.571 | 2.535 | 59 |
| krg affected | Fail | 17.483 | 17.003 | 71 |
| krg affected | Repair | 16.432 | 16.364 | 52 |
| krg affected | Rerun | 5.578 | 5.212 | 74 |
| krg all | Repair | 20.611 | 19.689 | 60 |
| krg all | Rerun | 6.423 | 5.928 | 60 |
| 64 tests | Edit | 21.332 | 21.612 | 53 |
| 64 tests | Rerun | 16.846 | 16.976 | 52 |

The 64-test medians also slipped in an earlier 56-pair run. Continuous
reruns alone were mixed, including four tests at 2.882 → 2.996 ms and
64 at 18.107 → 17.615 ms in 48 pairs. Keep the opt-in change for the
small edit loop and krg. Large suites still pay for fresh launches
beyond the cap. The 3 ms krg rerun target remains open.

M4 JIT suite passed including standby loss and ten separate repetitions
of the odd job budget test. Linux dev suite passed. Both machines
passed 186 compiler tests in debug and release with zero live allocations
reported in debug. Linux does not exercise the Apple silicon JIT.

### M1 Pro profiler cross-check

The laptop agent used the packed and validation batches release build.
Six profiler tests passed. Two rounds counted 198 owned functions across
nine krg units and 180 across five Forge units. Median attributed LLVM
work including imports was 149.93 ms for krg.main and 66.24 ms for
Forge.main. These totals can overlap across units.

On M4 a separate whole-module Clang -O2 -Rpass=inline inspection of
tools/krg showed three helpers inlined 50, 36 and 14 times into main.
Its body grew from 1,037 to 5,224 textual IR lines measured from define
to the closing brace. This suggests measuring repeated aggregate calls
in split builds before changing the inlining policy.

Rejected an M4 scratch policy keeping long entry-block runs of calls
returning the same aggregate out of line. It marked all 50 option
constructors in krg. Whole-module optimized main grew to 5,424 IR lines.
In three detailed split rounds its median function work went from 90.85
to 99.17 ms, including 54.96 to 55.04 ms of code generation. Twelve
alternating pairs after warmup moved release build medians from 211.03
to 207.30 ms for krg (only four wins) and 200.43 to 199.17 ms for Forge
(nine wins). Help output and status matched. The trial did not reduce
the targeted work, so it stopped before runtime qualification. Inspect
aggregate construction and cleanup costs next.

### Scalar freezes for small tagged payloads on Apple silicon

The option constructors in krg.main exposed a repeated aggregate freeze
that survived LLVM optimization even on constant strings. Keep the tag
constant and freeze each integer payload word loaded from storage.
This still covers padding inside active fields. Apply only to optimized
Apple arm64 code with two through four payload words.

Compared the self-hosted compiler through 1d71b4a with the same compiler
and the new emission path, using the same release seed. Warm runtime,
no project object cache, one warmup pair then 16 alternating pairs of
build --opt=release on each project. Medians in ms.

| Host | Application | Before | Trial | Faster pairs |
| --- | --- | ---: | ---: | ---: |
| M4 Pro | krg | 205.29 | 196.94 | 16 |
| M4 Pro | Forge | 194.21 | 187.37 | 15 |
| Linux x86-64 | krg | 240.68 | 241.36 | 6 |
| Linux x86-64 | Forge | 238.31 | 236.10 | 14 |

In 32 alternating pairs on each of the twelve bench/apps/krg.py cases,
all status and output comparisons matched. Used generated logs and a
copy of std, selfhost, tools and tests for directory cases. M4 dense
search moved 34.94 → 34.68 ms, sparse 9.73 → 9.82, parallel regex
14.07 → 14.37. On Linux ignore-case slipped 5.72 → 6.01 ms after
5.52 → 5.80 in the first run. Rejected the Linux change. Final guarded
compiler reproduced both measured Mac binaries and both original Linux
binaries byte for byte. No M1 Pro timing for this change yet.

Earlier trials with 12 build pairs each included extracting words from
a whole aggregate load (Linux krg 240 → 246 ms), and returning constants
for empty cases alone (little change). Scalar loads including single
words slowed M4 dense search in all 16 pairs, 34.94 → 35.77 ms.
Restricting the range recovered that loss.

Both hosts passed krg checks, all nine Forge checks, targeted layout,
ownership and variant tests and 186 compiler tests in each mode. Debug
reports showed no live allocations. Successive release rebuilds matched
byte for byte on each machine. Cross-target IR tests verify the final
word of a padded four-word payload and the platform guard.

### Provider evaluation and ownership parity

The Go seed replayed each indexed provider expression for every implicit
call. An index with a visible effect ran zero or three times in two
blocks where the self-hosted compiler ran it once each. Changing the
index between edits produced counters 1 and 1 instead of 2 and 0.
Use a scoped borrow at block entry, including when the provider goes
unused. Both compilers now reject replacement of an owner while its
projection is borrowed and diagnose reads of a moved named provider.
This is a correctness change. No timing improvement is claimed.

Mac and Linux passed the native capability comparisons, type suite,
callback checks and 186 internal release tests. The Mac also passed
bootstrap, interpreter tests, lint on touched packages and hosted inventory.

### Clean debug unit sizing on Linux x86-64

Clean debug builds on Linux x86-64 now aim for 2,000 IR steps per unit
up to eight units. Larger programs retain the previous scaling of one
unit per 6,000 steps once that exceeds eight. Keep the existing minimum
program size, job cap, release policy and stable cache partitions.

Release compilers with sources through 2f0985e9, warm runtime cache,
no project cache. One warmup and 16 alternating pairs per application
on the Ryzen 7 9800X3D. Wall medians in ms for build --opt=debug.
Counted Clang jobs separately. Ran each output, checking the six
examples against their .out files with the supplied input for kload.
Compared help status and both streams for the tools, then ran their
application checks, including all nine Forge tests.

| Project | Units before → after | Before | After | Faster pairs |
| --- | --- | ---: | ---: | ---: |
| kload | 2 → 4 | 59.76 | 52.17 | 16 |
| ksort | 2 → 6 | 81.33 | 55.80 | 16 |
| kzip | 2 → 5 | 62.18 | 51.73 | 16 |
| kq | 2 → 4 | 59.84 | 48.98 | 16 |
| klisp | 2 → 5 | 80.03 | 61.56 | 16 |
| kawk | 7 → 8 | 94.11 | 97.07 | 6 |
| krg | 4 → 8 | 97.99 | 83.13 | 16 |
| Forge | 2 → 6 | 84.64 | 59.76 | 16 |

A second 32-pair kawk run gave 95.20 → 96.05 ms with 15 wins.
Uncapped splitting sent kawk to 16 units and took 96.27 → 98.73 ms.
On M4 Pro even 3,000 steps per unit hurt kawk (98.60 → 108.22 ms)
without a consistent benefit elsewhere, so Mac scheduling stays unchanged.
Both hosts passed 187 internal tests per mode with zero live debug
allocations, parallel and trap tests and identical successive release
rebuilds. Release krg and Forge binaries matched the reference byte for
byte on each host.

The generated scale-one program still used 16 units on Linux, with
identical debug binaries and the expected checksum. Ten pairs gave
119.43 → 118.69 ms, five wins. The debug compiler rebuild was also
essentially unchanged (494.94 → 493.53 ms, four pairs). For the next
investigation, separate stress commands after warmup gave 44.85 ms
for emit-llvm and 120.01 ms for build on M4, 43.86 and 119.76 on Linux.
The standalone emitter produces a single module, so these timings
cannot isolate the link or code generation cost by subtraction.

Also rejected applying debug helper pruning to split release builds.
M4 krg LLVM input shrank from 2,088,500 to 1,785,411 bytes across nine
units. The executable matched, but builds moved 198.55 → 197.28 ms
with five wins in ten pairs. Linux krg also won five of ten. Forge
changed by less than a millisecond on both hosts.

### Keyword lookup during checking and clean builds

On dfbb72cf, temporary timestamps inside the compiler showed that the
scale-one debug build spent 56.8 ms on M4 and 61.8 ms on Linux compiling
objects. From the end of those jobs through linking took another 32.4
and 19.5 ms respectively. Release object compilation took 359.7 and
288.7 ms. Medians of eight runs after two warmups, with checksum checks.
The temporary probes were removed before comparing candidates.

Charging unit zero extra for its source line tables did not help.
Linux krg debug builds went from 82.89 to 88.04 ms. Emitting a shorter
address calculation for proven fixed array indices also gave mixed
results. Dropped both. Reserving token and parser node vectors saved
about half a millisecond on the generated check but had little effect
on the two tools, so left allocation policy alone.

The self-hosted lexer used to walk up to 43 spellings per word. Now it
selects by byte length and compares the whole word with str.equal.
Completion uses the same lookup. The regression test round-trips all
42 keyword spellings, checks suffixed identifiers, case and underscore.

Wall time in ms for separate check --human processes, one warmup and
16 alternating pairs per workload. Each pair compared status and output.
The baseline and candidate checked the same sources.

| Workload | M4 before → after | Linux x86-64 before → after |
| --- | ---: | ---: |
| Scale one | 24.54 → 21.56 | 24.16 → 23.18 |
| krg | 12.01 → 10.91 | 10.89 → 10.14 |
| Forge | 11.02 → 10.14 | 9.40 → 8.72 |
| Compiler | 90.44 → 80.38 | 110.10 → 101.38 |

Clean debug builds with warm runtime support were less consistent.
In 12 alternating pairs, scale one went 118.66 → 121.84 ms on M4
(four wins) and 119.64 → 117.94 on Linux (eight). M4 krg and Forge
went 90.53 → 89.17 and 86.69 → 86.50 ms. Linux went 82.13 → 82.04
and 59.20 → 58.25 ms. All three executables matched byte for byte
on each machine. The debug compiler rebuild had just four pairs,
362.42 → 329.62 ms on M4 (two wins) and 505.56 → 496.50 on Linux
(three). The evidence supports faster checking. Object generation
remains the largest obstacle to the clean build targets.

Both machines passed 188 compiler tests in debug and release, with no
live allocations reported in debug. Successive release rebuilds matched
on each host. The Go integration tests for parser parity, spans,
diagnostic recovery and LSP completion passed on both.

### Large constructor results in split release builds

Clang time traces on separate scale-one units showed a different
generic caller dominating function optimization in almost every unit.
These callers initialize large records repeatedly. A constructor that
looks tiny in Kern IR can turn into dozens of stores when inlined.

Tested several policies against d6470455 on Linux x86-64 and M4 Pro.
The scale-one generated program came from bench/dev/realworld_gen.py.
The execution check wrapped its existing computation in 2,000 iterations
with varying seeds at fixed depth and summed the results with wrapping
addition. Expected checksums were 12749891652333117353 (original) and
2668303414855674891 (repeated). Timings include process startup.

* Forcing all calls returning more than 128 bytes out of line in large
  callers saved 44 ms Linux and 35 ms M4 over eight build pairs. Rejected
  it because execution rose from 130.11 to 137.85 ms and 124.87 to
  129.74 ms respectively, losing every pair.
* Passing a local as the return buffer recovered most of that loss.
  Only a constructor that reads value parameters and builds a result
  qualifies. The call has a single use in the immediately following
  local store. Borrowed parameters, projected writes and side effects
  keep their private temporary. A debug packet example returned 42 in
  both builds and no longer allocated or copied an extra 4,104 bytes
  of stack storage in the emitted LLVM.
* Dropping all imports of large results outside loops still cost about
  1–2% at runtime. Requiring a second site in the unit for results over
  128 bytes saved 31 ms on Linux but just 4 ms on M4 in 12 pairs.
  Restricting it to the 129–256 byte range alone saved under 4 ms on
  both hosts and cost 1.53 ms of execution on Linux.

Kept direct local construction and the second-site rule only for calls
returning more than 256 bytes in callers with at least 512 IR steps.
Loop sites remain eligible immediately. LLVM retains its normal choice
for calls to bodies in the same unit.

First 12 alternating pairs after warmup gave Linux 344.04 → 326.48 ms
and M4 430.49 → 410.20 ms for a clean release with warm runtime support.
Execution went 129.86 → 130.07 and 127.69 → 130.07 ms. A local formatter
test overlapped part of the first Mac measurements, so repeated both
machines separately from the test suite. Twenty alternating pairs after
one warmup, median wall time in ms, wins out of 20 for the candidate.

| Machine | Build before → after | Wins | Execution before → after | Wins |
| --- | ---: | ---: | ---: | ---: |
| M4 Pro | 405.12 → 391.01 | 17 | 124.96 → 125.57 | 6 |
| Linux x86-64 | 342.67 → 328.68 | 18 | 129.85 → 130.12 | 5 |

This trades about 0.2–0.5% execution time on the repeated workload
for 3.5–4.1% less build time. The generated workload is still above
250 ms. Release executables for kload, ksort, kzip, kq, klisp, kawk,
krg and Forge matched the baseline byte for byte on each machine.
The application smoke runs matched too. Two timing pairs per application
were used for verification only and do not establish a general speedup.

Both hosts passed 190 tests in each mode with zero live allocations
reported in debug, aggregate inlining, parallel code generation, applicable
backend, backtrace, trap and object cache checks. Successive release
compiler rebuilds matched on each host. The M4 also passed the formatter
corpus and bootstrap from Go.

### Limit vectorizer search at wide control flow joins

On ec2798f9, saved the compiler's split LLVM units and recompiled them
in parallel with Clang -O2 and frame pointers. Time traces used 100 µs
granularity. Summed backend durations on scale one were 3,729 ms on
Linux x86-64 (Clang 18) and 2,776 ms on M4 Pro (Homebrew LLVM 23.1.8).
These durations overlap across units and are not wall times. Instruction
selection accounted for 622 and 233 ms, greedy register allocation 137
and 88 ms. The LLVM optimizer took 2,258 and 1,871 ms respectively.

Rejected three backend overrides. Four alternating pairs after warmup
timed just object generation from saved inputs. The execution column
uses the 2,000-iteration workload from the preceding experiment.

| Override | Linux objects / execution (ms) | M4 objects / execution (ms) |
| --- | ---: | ---: |
| Default | 263.11 / 130.32 | 326.68 / 127.17 |
| Disable machine scheduling | 255.28 / 135.68 | 291.71 / 133.81 |
| Basic register allocator | 258.07 / 133.97 | 308.95 / 127.92 |
| Fast instruction selection | 222.67 / 132.58 | 284.37 / 142.07 |

Fast instruction selection also slowed Linux krg object generation
from 202.18 to 212.25 ms. Rewriting 64 tag dispatch chains to LLVM
switch instructions in scratch IR gave no clear release win on either
machine. M4 debug objects went 80.23 → 76.15 ms but krg was unchanged.

The M4 superword-level parallelism (SLP) vectorizer took 710 ms summed
across the generated units. Turning it off entirely reduced object wall
time from 315.46 to 268.73 ms but changed krg machine code. Instead
limit the product of PHI bundle width and incoming edge count from
1,024 to 128. One costly unit spent 11 ms in SLP instead of 40 ms.
This leaves loop vectorization and ordinary SLP opportunities available.
Only uncached split release IR jobs targeting Apple silicon with the
recognized Homebrew Clang 23 binary try the internal LLVM option.
Any tool error, output or missing object triggers the ordinary command.

M4 clean release builds with warm runtime support went 412.55 → 363.25
ms (16 alternating pairs after warmup, 15 wins). Original and repeated
workloads produced byte-identical binaries, as did all eight applications
from the previous section. The M4 was busy during an earlier option
sweep, so discarded those timings. Four application pairs initially
showed slower kload, klisp and Forge builds. A 12-pair repeat gave
164.62 → 167.12 ms for kload (three wins), 165.63 → 165.14 ms for
klisp, 186.63 → 186.99 ms for Forge and 196.51 → 195.03 ms for krg.
The gain is specific to wide joins. Watch the small kload regression.

An instrumented build with a deliberately unsupported LLVM option
retried all 14 jobs and produced the identical scale-one executable.
Linux and M4 passed 191 tests in each mode without live debug allocations,
the applicable aggregate, parallel, backend, trap, backtrace and object
cache integration tests, and identical successive release rebuilds.
Linux keeps its existing command. No M1 Pro measurement for this change.

### Repeated aggregate array elements

Compared with c8cd02a8. LLVM 18 on Linux scalarized repeated record
initializers into hundreds of stores in large generic callers. A dump of
f.52 in scale-one unit 1 showed 1,161 stores going into dead-store
elimination. Only 16 stores disappeared. Lowering LLVM's per-block
definition limit from 5,000 to 64 reduced parallel compilation of saved
objects from 263.08 to 245.38 ms over five pairs, but changed the krg
binary too. Left LLVM's optimization limits alone.

Kern now recognizes a fixed array initialized by consecutive loads from
one local. It requires at least four elements, non-owning aggregates of
16–128 bytes, and an array already being constructed in memory. It
writes the first two values and copies the initialized prefix, doubling
until only a possibly shorter tail remains. A copy never overlaps its
source. The first experiment started with one value. That cost 0.54 ms
on Linux in the 2,000-iteration check. Starting with two beat four for
Linux compilation (311.97 vs 317.28 ms) and execution (129.32 vs 130.22
ms) in the follow-up. The initial M4 run with one value overlapped
heavy background testing and was discarded.

With the final change, f.52 entered DSE with 579 stores. Seven serial
Clang traces of that unit gave median DSE time 14.95 → 4.45 ms and
backend time 111.58 → 97.31 ms. End-to-end clean release medians in ms
with warm runtime support, 12 alternating pairs after one warmup, the
same scale-one and varying-seed checksums as above.

| Host | Build | Wins | Execution | Wins |
| --- | ---: | ---: | ---: | ---: |
| Linux x86-64 | 328.26 → 310.35 | 9 | 130.47 → 129.34 | 12 |
| M4 Pro | 388.14 → 362.82 | 12 | 137.58 → 138.03 | 7 |

The M4 still had concurrent background tests. Treat the absolute times
as loaded measurements. There is no clear M4 execution win.

All eight application binaries matched on each host. Two initial Linux
krg pairs looked slower (238.89 → 255.27 ms), but 12 more gave 248.44
→ 240.76 ms with eight wins. No general application speedup claimed.
Both hosts passed 191 compiler tests in both modes, zero live debug
allocations, identical successive release rebuilds and focused integration
checks including the new odd-tail and mixed-source cases in debug,
release and interpreter modes. M4 passed the Go bootstrap and formatter
corpus. The M1 Pro was not measured for this change.

### Container diagnostics and a four-way JIT refill trial

At 1954d7d the Go and self-hosted compilers diagnose explicit access
and unsized slice elements during resolution. Previously some programs
passed checking and failed in IR validation or Clang. Nine negative
cases cover both compilers and native build diagnostics, including
Vec, Deque and Map. Borrowed parameters and stored callback signatures
remain valid. Linux x86-64 and M4 Pro passed 191 compiler tests in each
mode, zero live allocations in debug and identical consecutive release
rebuilds in the isolated trial. The integrated Mac bootstrap, inventory
and focused test passed after the concurrent std/map update.

On M4 Pro I compared the two-way refill to recursively splitting batches
of four or more launches, up to four threads for eight helpers. Same
process cap, single-use runners and LLVM worker. Ran bench/dev/jit_standby.py
with --rounds 12 --workloads tests-4 krg krg-all tests-64 and no gap.
Normalized responses matched. Medians in ms over 48 pairs follow.

| Workload | Request | Two-way | Recursive | Recursive wins |
| --- | --- | ---: | ---: | ---: |
| Four tests | Edit | 4.904 | 4.661 | 28 |
| Four tests | Rerun | 2.663 | 2.594 | 26 |
| krg affected | Fail | 17.313 | 17.558 | 24 |
| krg affected | Repair | 16.540 | 17.298 | 19 |
| krg affected | Rerun | 5.440 | 5.622 | 20 |
| krg all | Repair | 18.094 | 17.900 | 23 |
| krg all | Rerun | 5.274 | 5.184 | 32 |
| 64 tests | Edit | 21.300 | 20.260 | 29 |
| 64 tests | Rerun | 16.696 | 16.282 | 24 |

Rejected. Four tests use the same launch count and parallelism in
both variants, so small differences deserve caution. The affected
krg edit loop regressed and remains above the 3 ms rerun target.
This Apple silicon JIT trial ran only on M4 Pro.

### Counting ordinary workers before running properties

The trial capped the worker count at the number of ordinary tests
eligible in each mode. Property and schedule workers run later.
Linux strace on the dev parent counted 45 → 29 CLONE_THREAD calls over
eight property_lab requests. All eight passed five tests and ran 400
cases on both compilers. The trial passed the matrix, schedules,
interpreter, property and series checks on Linux and M4, JIT checks
on M4, and 191 debug and release compiler tests with matching successive
release rebuilds on both.

Native dev sessions without a configured LLVM worker, 32 pairs across
four alternating blocks. Reproduce with bench/dev/jit_standby.py
--engine native --baseline-compiler BASE --compiler TRIAL --rounds 8
--workloads props-4x25 property_lab properties tests-4. The first run
used a scratch adaptation of the JIT harness. The checked-in switch
also verifies test and property case counts against known totals.

| Native median ms | Linux x86-64 | M4 Pro |
| --- | ---: | ---: |
| Four properties, edit | 34.582 → 34.647 | 349.377 → 351.834 |
| Four properties, rerun | 20.373 → 20.328 | 215.579 → 216.715 |
| property_lab, rerun | 76.568 → 76.531 | 748.145 → 907.671 |
| properties, rerun | 19.002 → 19.006 | 206.257 → 210.804 |
| Four ordinary tests, edit | 14.154 → 14.407 | 132.009 → 131.100 |
| Four ordinary tests, rerun | 0.853 → 0.854 | 5.877 → 5.963 |

Rejected. Other tests overlapped the first M4 run, where the trial
won only 2/32 property_lab pairs. Swapping the compiler arguments and
running 16 more pairs without the concurrent checks gave 745.228 ms
original versus 819.716 ms trial, again just 2 trial wins. The cause
of the macOS regression is unresolved. Keep the original scheduling.
The native comparison option passed a second Linux run with all four
workloads. No M1 Pro data for this experiment.

### Waking the macOS test supervisor at process exit

A native child can close stdout and stderr before waitpid can reap it.
In a 500-case empty test series on M4 Pro, 18 polls expired while the
child was still outstanding. A separate timestamped 250-case run put
median spawn at 117 µs, return from spawn to test entry at 1,529 µs,
and entry to pipe closure or completion at 203 µs. The last wait had
a median of 1 µs but a mean of 227 µs. Instrumentation adds work.
The new path addresses only that last wait.

On macOS only, after both pipes close and a nonblocking waitpid has
found no exit, try one EVFILT_PROC NOTE_EXIT wait bounded to 1 ms.
Always recheck waitpid and the original deadline. Keep bounded polling
for long waits or registration failures. Linux keeps its pidfd path.
A new protocol case closes both streams, sleeps 20 ms and exits 43.
The existing timeout case closes both streams and sleeps five seconds.

M4 Pro native dev, same compiler and application inputs, separate
support trees. The initial prototype kept the queue open through cleanup.
It took 230.089 → 187.502 ms on 100 cases, winning 17/20 pairs.
The final version closes the queue immediately. In a fresh comparison
with compiler order reversed, results in ms reoriented as old → new were

| Workload | Request | Median ms | New wins |
| --- | --- | ---: | ---: |
| properties, 100 cases | Rerun | 194.353 → 184.041 | 14/16 |
| property_lab, 400 cases | Rerun | 824.132 → 781.563 | 10/16 |
| Four tests | Edit | 125.968 → 125.581 | 10/16 |
| Four tests | Rerun | 6.222 → 5.315 | 13/16 |

An earlier experiment with exit notifications regressed the 64-test
p95. A separate unchanged-only check this time gave 19.219 → 18.378 ms
for 64 tests (52/64 wins) and 6.255 → 5.218 ms for four (50/64).
Nearest-rank p95 moved 37.795 → 19.707 and 12.646 → 6.997 respectively.
The high baseline tails were noisy. Do not extrapolate those ratios.

Reproduce with bench/dev/jit_standby.py --engine native --compiler BIN
--baseline-root OLD --root NEW --rounds 4 --workloads properties
property_lab tests-4. For continuous requests use --rerun-only --rounds
16 --workloads tests-64 tests-4. The first runs selected KERN_ROOT with
wrappers. A final run using the new root flags directly confirmed 100
cases at 192.435 → 187.227 ms (13/16) and 64-test reruns at 19.241 →
18.860 ms (11/16). Replies and expected case counts matched.

Mac and Linux passed focused property, series, matrix, guided and
schedule tests. The Mac also passed repeated protocol checks and a
JIT harness smoke test. No M1 Pro measurements for this change.

### Overlap native property startup on Apple silicon

A scratch build timestamped the supervisor before and after spawn, a C
constructor in the child, the native test entry, and the end of capture.
Across 300 empty cases the median intervals were 101, 1,311, 73 and
174 µs on M4 Pro. Optimizing initialization after the constructor would
leave most of the delay intact.

With `KERN_DEV_NATIVE_PREWARM=1`, the self-hosted native debug stdio
session uses the ordered property queue already used by JIT. It starts
up to four fresh processes, bounded by the job count. Each receives its
own tape at startup. The supervisor sends a complete frame only to the
oldest child. The native frame carries the ordinal and zero bundle bytes.
Closing an unused pipe cancels the child. Every case still runs alone,
with its own process group and EOF on stdin. Only startup overlaps.
The switch is opt-in because it increases simultaneous process use.

The first prototype reused the JIT helper's 50 ms greeting cutoff.
Newly linked executables silently took the fallback path on the first
request in five of five isolation tests. Giving native greetings the
remaining case deadline fixed all five. Keep the short probe for
external JIT helpers. Failure to receive a valid greeting permits
fallback. No submitted case is retried after a transport failure.

M4 Pro, same compiler, same source tree, LLVM worker enabled, no gap,
two warmups per session. Four alternating blocks of five pairs.
Run `python3 bench/dev/jit_standby.py --engine native --native-prewarm
--rounds 5 --workloads props-4x25 properties property_lab` with
`KERN_LLVM_WORKER` pointing to the local worker. Medians in ms follow.

| Workload | Request | Off | On | Wins |
| --- | --- | ---: | ---: | ---: |
| Four properties, 25 cases each | Edit | 281.909 | 149.135 | 20/20 |
| Four properties, 25 cases each | Rerun | 176.720 | 52.285 | 20/20 |
| properties, 100 cases | Rerun | 169.862 | 47.831 | 20/20 |
| property_lab, 400 cases | Rerun | 726.130 | 199.981 | 20/20 |

Normalized replies and expected test and case totals matched. The local
bootstrap started during the last workload, so its absolute timing may
include contention. A separate prototype run had 697.969 → 194.006 ms
for property_lab, winning 12/12. This improves property execution only.
Ordinary test startup and the cost of linking a fresh debug executable
remain open. No M1 Pro measurements for this change.

Mac and Linux passed 191 compiler tests per mode, zero live debug
allocations and identical successive release builds. Both exercised
the C frame protocol and series tests. Only the M4 ran speculative
native sessions, including cancellation, partial output at timeout,
descendant cleanup, stale runner fallback, shrinking and retries.
The Mac JIT and matrix tests passed. The rebuilt local compiler ran
both requests in the documented example with 100 cases each.

### Overlap linking for queued JIT property cases on Apple silicon

The M4 dev comparison showed that starting helpers early still left JIT
property reruns behind prewarmed native execution (66.42 vs 52.76 ms
for four 25-case properties). An opt-in JIT standby can now link its
bundle within the current request, then wait for explicit dispatch.
An unused helper cannot execute a case or publish a suite failure.
Each case still has its own process. The queue stays bounded at four.

The first 16 pairs cut property_lab from 298.057 to 189.607 ms.
For the final run I reversed the compiler and helper arguments in
`bench/dev/jit_standby.py` with the LLVM worker, five rounds and the
workloads below. Medians in ms, shown in chronological implementation
order. Replies and case counts matched.

| Workload | Action | Previous | Prelink | Prelink wins |
| --- | --- | ---: | ---: | ---: |
| properties, 100 cases | Rerun | 64.819 | 46.714 | 15/20 |
| property_lab, 400 cases | Rerun | 267.996 | 191.600 | 20/20 |
| Four properties, 25 cases each | Edit | 72.876 | 54.635 | 20/20 |
| Four properties, 25 cases each | Rerun | 69.825 | 50.864 | 20/20 |
| krg | Repair | 16.239 | 16.062 | 16/20 |
| krg | Rerun | 5.085 | 5.046 | 12/20 |
| Four ordinary tests | Edit | 4.486 | 4.546 | 10/20 |
| Four ordinary tests | Rerun | 2.467 | 2.457 | 10/20 |

Ordinary edits were slightly slower with evenly split wins. No reliable
improvement there. krg reruns remain above 3 ms. Old/new driver and
helper combinations both completed two 100-case runs. The older helper
cannot acknowledge a prepared link, so the session disables prewarming.
Mac protocol, order, fallback, isolation and matrix tests passed.
Mac and Linux produced identical successive stages on each host and
passed 191 compiler tests. Linux exercised shared driver paths only.
The rebuilt Mac launcher ran both 100-case requests. No M1 Pro run.

### Keep entry test discovery consistent across warm checks

A separate program's test file could invalidate an explicit entry even
when Go ignored it. Filter by the entry module after lexing and checking
the prologue, retaining diagnostics for invalid prologues, lexical errors
and imported directories. The first disk cache experiment revalidated
the skipped bytes but accidentally returned the extra path on cache
hits. A separate inventory tag fixes that. Directories containing skipped
tests use full discovery on warm checks because names alone cannot
establish membership. This trades some speed for correct invalidation.
Tests with an unchanged prior tree reuse its module name.

Mac and Linux passed sibling selection, cache edits, dev recovery and
the focused tests. Both produced matching consecutive release compilers
in the isolated checkout. No timing claim for this correctness fix.

### Separate JIT protocol detection from link time

The 50 ms compatibility probe was also limiting how long a busy runner
could spend linking. The runner now acknowledges protocol support before
linking. The driver uses the remaining case deadline for readiness and
still requires a separate dispatch byte. A simulated 120 ms link tests
this path. A fresh helper can miss the initial greeting under load, so
the test permits two new sessions and requires a committed request.
Guest execution is never retried after dispatch.

The M4 comparison against the original compiler and runner used
three rounds per block of jit_standby.py. In ms, 100 cases fell from
68.913 to 53.205 (12/12), 400 from 276.246 to 189.853 (11/12).
Four 25-case properties fell from 72.967 to 54.028 on edits and
68.580 to 50.407 on reruns (12/12 each). This measures the combined
changes including discovery, not the cost of the acknowledgment alone.

The first combined Mac run missed a slow-link dispatch and reported
two native status 137 exits in TestSelfhostJITMatchesNative. Cause
unconfirmed. Both tests passed twice in isolation, five times in the
main checkout and on the full focused rerun. The revised handoff test
passed five additional runs. Linux passed the shared driver checks.

### Rejected extra helpers during staging

In scratch, start additional ordinary helpers only during unchanged
suite staging up to the last demand and job count. Keep idle refill
at eight. Five rounds per block on the M4 with the same JIT runner
gave krg-all reruns of 5.764 → 5.032 ms (20/20), but krg with affected
selection went 5.401 → 5.330 (9/20), and repairs 16.365 → 16.781.
Rerun-only krg improved 5.411 → 4.998 (14/20), while 64 ordinary tests
regressed 13.975 → 14.813 (4/20). The first small workload overlapped
the end of local testing. Results do not justify the extra processes.

### Overlap ordinary JIT helper refill with the next command

Kern used to flush a reply and finish starting fresh runners before
reading the next command. On Apple silicon with prewarming enabled, hand
a refill of four or more missing processes to one background thread.
It owns the same bounded pool and splits the work as before. Join it
before checking the runner identity and dispatching, or at session exit.
No extra idle processes or project code in the refill. An intervening
invalid request or check leaves the pending pool available.

Two experiments informed the change. Rechecking cold-first scheduling
confirmed the earlier rejection. The 64-test rerun went 13.362 → 14.260
ms, winning only 1/20. Moving even tiny refills off the caller helped
krg-all, but the initial affected krg rerun went 5.331 → 7.226 and the
reverse run went 5.628 → 5.178. Keep small refills synchronous.

M4 Pro, 7effe48b vs the final release compiler, same JIT runner and LLVM
worker, bench/dev/jit_standby.py, seven rounds in four alternating blocks
after two warmups. Continuous requests, matching normalized replies,
median wall ms. Both versions prewarm.

| Workload | Phase | Before | After | Wins |
| --- | --- | ---: | ---: | ---: |
| krg affected | Fail | 16.503 | 16.240 | 19/28 |
| krg affected | Repair | 15.982 | 16.035 | 13/28 |
| krg affected | Rerun | 4.966 | 4.642 | 20/28 |
| krg full | Repair | 17.622 | 17.234 | 19/28 |
| krg full | Rerun | 5.085 | 4.551 | 26/28 |
| 64 tests | Edit | 18.765 | 18.416 | 16/28 |
| 64 tests | Rerun | 14.675 | 14.528 | 13/28 |
| Four tests | Edit | 4.476 | 4.308 | 21/28 |
| Four tests | Rerun | 2.534 | 2.441 | 18/28 |

The best evidence is for full krg reruns. In a separate reversed-order
comparison using the isolated compiler build, 5.181 → 4.525 (31/36).
Affected reruns were noisier, 6.522 → 6.323 (21/36). Both are still
above 3 ms. For 64 reruns the final comparison was essentially flat.

With a 25 ms pause there is little work to overlap. Four-test edits
slowed 4.698 → 5.026 and 4.986 → 5.401 across both argument orders.
Four-test reruns slowed 1.872 → 2.074 and 1.918 → 1.985. Full krg
reruns were mixed (4.557 → 4.621 and 5.012 → 4.833), as were affected
reruns (4.687 → 4.699 and 5.197 → 5.557). Keep the change for bursty
clients using the optional prewarm mode. Do not generalize the speedup
to interactive sessions with time between commands.

Debug and release Mac drivers each passed the focused JIT sessions,
property order and handoff, standby budget and loss tests twice. An
invalid test request, a check and a repair now exercise the pool across
early returns. The debug session checks zero live allocations on EOF.
Linux passed the development, check cache and sibling discovery suite
and successive release compilers matched. Only the M4 ran JIT sessions.
The Mac rebuild matched LLVM across all three stages and produced
identical stage 2 and 3 binaries. All 191 compiler tests passed with
zero live allocations. The installed compiler passed the JIT suite,
dev checks, test series and native prewarm tests.

### JIT linker phases and the idle process cap after asynchronous refill

The previous eight-helper limit was based on synchronous refill cost.
After b0136573, repeated the cap comparison on the M4 Pro with 14
available jobs. Raise the ceiling to 16 for opt-in prewarming. Actual
starts still respect the job count and previous ordinary test demand.
A full krg request now uses 12 fresh standbys instead of eight standbys
and four cold launches. This spends up to eight more idle process slots
per session. No tests or project code run between requests.

The new bench/dev/jit_phases.py builds a temporary instrumented runner.
For 30 unchanged krg-all requests per compiler, the median spread from
first to last start of bundle mapping fell from 1.940 to 1.428 ms. First
map to last ready fell from 2.361 to 1.851 ms. The last-ready runner's
own total time was 403 → 416 µs, including 145 → 162 µs in resolution.
The remaining delay is mostly outside that runner's link. Per-process
times overlap and cannot be summed. Ordinary builds omit tracing.

Uninstrumented jit_standby.py with the LLVM worker, matching compiler
builds from the same source snapshot except for the cap, two warmups,
ten measured rounds in four alternating blocks. Normalized replies
matched. Median wall ms for back-to-back requests.

| Workload | Phase | Cap 8 | Cap 16 | Cap 16 wins |
| --- | --- | ---: | ---: | ---: |
| krg affected | Fail | 16.519 | 16.757 | 17/40 |
| krg affected | Repair | 16.346 | 16.370 | 18/40 |
| krg affected | Rerun | 5.286 | 4.915 | 25/40 |
| krg full | Repair | 17.354 | 16.525 | 39/40 |
| krg full | Rerun | 4.548 | 4.153 | 29/40 |
| 64 tests | Edit | 17.678 | 17.608 | 22/40 |
| 64 tests | Rerun | 13.735 | 13.755 | 19/40 |
| Four tests | Edit | 4.092 | 4.080 | 23/40 |
| Four tests | Rerun | 2.372 | 2.385 | 17/40 |

An earlier reversed comparison with 25 ms pauses gave full krg reruns
of 4.876 → 4.051 ms (20/20) but affected reruns of 5.132 → 5.293.
A separate rerun-only burst gave full krg 4.327 → 3.953 and affected
krg 4.412 → 3.936. The 3 ms goal remains open. A scratch variant that
sent speculative links for ordinary tests before starting observation
threads regressed four-test reruns from 2.838 to 5.405 ms in a noisy
run. Dropped that variant.

The budget fixture first raced a shell wrapper's initial launch.
It now waits for the expected standby starts and separately checks
on-demand starts under the job and idle limits. Ten repetitions passed,
as did Mac JIT, series and native prewarm tests, Go vet, the bootstrap
with matching stages and 191 compiler tests, and focused Linux shared
driver checks. Only the M4 measured this Apple silicon change.

### Property coverage per run and JIT observation costs

On the M4, 50 instrumented krg reruns after five warmups took a median
5.077 ms end to end. Separate phase medians were 798 µs reading the
project, 456 staging, 258 waiting for refill, 2886 observing and 111
cleaning up. A second probe saw only 91 µs between first and last
observer starts and 115 µs outside the observer interval in that phase.
Further launch tuning looks less promising than avoiding redundant work.
Neither timing probe ships in the driver.

With seed 1, 83 of 97 noninitial manual tapes repeated with an offset
of one to four words in the next four trials. The trial counter and
draws used the same increment. Mixing the counter first reduced shifted
matches for seeds 0, 1, 2, 9 and 42 from 97, 83, 93, 56 and 39 to one
each. The remaining pair deliberately alternates zero and maximum words.
Across 20,000 seed 1 trials the fraction with at least 64 initial nonzero
choices rose from zero to 6.335%. This measures potential stateful depth,
not executed operations. Periodic 240-word tapes stay within the native
series frame. Small-value probes before binary search also shrink sparse
modulo failures within the existing evaluation limit.

M4 jit_standby.py, four rounds and 16 paired observations per row, ms.
Generated inputs changed, so these quantify the cost of the new policy.

| Workload | Before | After | Faster pairs |
| --- | ---: | ---: | ---: |
| properties rerun | 46.648 | 49.238 | 6 |
| property_lab rerun | 204.876 | 201.883 | 10 |
| props-4x25 edit | 76.798 | 68.812 | 9 |
| props-4x25 rerun | 66.074 | 64.023 | 8 |

Accepted the small-suite regression for broader coverage. Mac and Linux
passed focused property, replay, guided and series checks including
cross-engine deep draws and modulo shrinking. Mac bootstrap reproduced
stages 2 and 3 and passed 191 compiler tests. No new M1 timings.

### Reducing false trap reports

Both compilers flagged noise.mix64 and noise.unit_from_u64. Their right
shift counts fit the operand widths and integer-to-float rounding cannot
trap. Both now report empty trap sets. Runtime checks are unchanged.
The first release comparison disagreed on std_process_first_err because
inlining substituted literal arguments for a dynamic shift count in the
self-hosted IR. Retaining the source effect for dynamic counts restored
agreement. The 304-project effects corpus passed in debug and release
on Mac and Linux. Mac gate and reach tests passed, stages 2 and 3 matched,
and 191 compiler tests passed. No speedup attributed to this change.

### Reuse the source snapshot on unchanged affected test runs

First tried resolving 163 common libSystem symbols in idle JIT helpers
on the M4 Pro. This scratch build still looked up misses normally.
Four-test bursts improved from 3.207 to 2.674 ms but full krg reruns
slowed from 4.841 to 18.057 ms and 64 tests from 16.462 to 34.560 ms
(40 pairs each). With a 50 ms pause and reversed order, krg still took
6.577 instead of 4.370 ms. Discarded the prototype.

The independent selection baseline in dev --affected copied source gaps,
bodies and the runtime key again after the executable had already passed
byte validation. Retain those fields only for a completed suite attached
to that exact image. Later object reuse is insufficient evidence. Read
the regression corpus and collect failures anew on every run.

Native dev --stdio --affected, one filtered lexer test in the compiler.
Run bench/dev/jit_standby.py with --engine native --workloads selfhost
--rounds 8 and both --baseline-compiler and --compiler. Four alternating
blocks with two warmups each, normalized responses and one pass required.

| Machine | Before ms | After ms | Faster pairs |
| --- | ---: | ---: | ---: |
| M4 Pro | 11.542 | 10.022 | 29/32 |
| Linux x86-64 | 2.875 | 2.264 | 32/32 |

An independent run alternating requests between two resident sessions
won 40/40 pairs on both hosts (11.068 to 10.201 and 2.841 to 2.257 ms).
On krg, 48 failure/repair/rerun cycles gave Linux native reruns 1.514 to
1.466 ms and Mac JIT 5.030 to 4.805 ms. The Mac unchanged-only repeat
was flat (4.178 to 4.194 ms, 56/96 wins). No claim of faster edits.
Mac and Linux passed affected selection and runtime input tests, including
fresh failures with unchanged source and deleting a saved regression.
No new M1 measurements.

### Parallel validation for large imported modules

An instrumented M4 Pro native session on d7135852 reran test_bad_lexeme
in the compiler 24 times including startup. After warmup, project reading
took 5.10 ms and test observation 4.06 ms (separate phase medians). The
runtime reader overlapped the source reads and added only 11 µs at join.

Reuse the warm checker's four-way byte comparison for imported directories
with at least 48 matching discovery slots. Workers return changed bytes.
The main thread still resolves membership, parses edits and reports errors
in order. New paths, watch snapshots, overlays and read errors use the
ordinary loader. A rejected file returns the remaining suffix to that
loader because the discovery positions can now differ.

Native jit_standby.py --workloads selfhost --rounds 10, one passing test
per request with --affected, paired medians in milliseconds.

| Host | Before | After | Faster pairs |
| --- | ---: | ---: | ---: |
| M4 Pro | 10.698 | 8.667 | 39/40 |
| Linux x86-64 | 2.214 | 2.127 | 36/40 |

Alternating resident sessions on the M4 also improved from 11.280 to
9.044 ms (40/40). This targets large imports. Small modules retain serial
reads. Both machines passed dev, LSP, resolution and affected krg checks.
A 53-file regression exercises same-size edits with restored timestamps
in all four partitions, diagnostic parity after a rejected module,
repair and new files. Mac stages 2 and 3 matched and 191 compiler tests
passed. No new M1 timings.

### Reusing macOS test supervisors across native dev requests

On the M4 Pro, timing the compiler suite's first test from Python gave
4.873 ms for one-shot observation and 1.872 ms through an open KTS1
supervisor (40 alternating pairs after four warmups, checked replies).
This includes launcher overhead. Only the supervisor stays alive. Each
test still runs in a fresh child with its own output and deadline.

Native debug `dev --stdio` can park up to 16 supervisors per retained
macOS test executable. Reuse requires the existing mode and full byte
checks. A failed response after submission never triggers a retry.
A regression logs supervisor and guest starts across failure, a filesystem
change, an edit and a revert, while checking thread-local isolation.

M4 Pro medians in ms against the prior native driver, using the same LLVM
worker and `bench/dev/jit_standby.py --engine native --rerun-only --rounds 8`
with alternating compiler order and checked responses.

| Workload | Before | After | Faster pairs |
| --- | ---: | ---: | ---: |
| Selfhost lexer test | 8.225 | 6.527 | 30/32 |
| Four tests | 4.968 | 2.730 | 32/32 |
| krg-all | 7.291 | 4.411 | 32/32 |
| 16 traps | 10.735 | 6.108 | 32/32 |
| 64 tests | 20.009 | 16.890 | 32/32 |

Serial shutdown on eviction regressed the 64-test edit from 109.665 to
140.265 ms over 16 pairs. Closing the active image's pipes together
before linking and reaping afterward removed that large penalty. In 12
new pairs, four-test edits went from 101.048 to 97.046 ms (7 wins),
64-test edits from 113.483 to 108.456 (8 wins), and krg repairs from
113.796 to 114.634 (6 wins). No reliable edit speedup. Fresh guest
startup and linking remain costly. No new M1 Pro timings.

Targeted dev, property and affected krg tests passed on macOS and Linux
x86-64. Linux retains the existing request-scoped behavior. The Mac also
passed the debug driver lifetime checks and self-host rebuild with identical
stage 2 and 3 binaries and 191 compiler tests with zero live allocations.

### Overlap edited JIT test bundles with runtime validation

M4 Pro, `bench/dev/jit_tests.py --workloads krg krg-all tests-4 --rounds 8`
with the LLVM worker and JIT prewarming enabled. Before changing staging,
median affected krg repair took 121.45 ms with the system linker and
17.07 ms with the JIT. Repeating with the LLD worker gave 102.78 and
17.33 ms. JIT won all eight repairs in both comparisons. The 25 ms
target is attainable here with the optional JIT. Native remains the default.

After compiling objects, the driver can now write the test bundle while
a scoped worker rereads runtime inputs. Until validation succeeds the
previous cache owns all hits. No guest starts on either failure. A new
test changes a runtime header during compilation and separately blocks
symlink creation. The old and new drivers agree on both diagnostics,
exit behavior and the repaired test's output.

Matched release drivers, `bench/dev/jit_standby.py --workloads krg krg-all
tests-4`, four alternating blocks with 12 rounds each and a second run
with compiler roles reversed and 16 rounds. Old → new medians in ms.
Both runs shared the machine with other work. The noisy magnitudes
should not be extrapolated.

| Edit | First run | Faster | Reversed | Faster |
| --- | ---: | ---: | ---: | ---: |
| krg failure | 19.454 → 18.358 | 27/48 | 19.881 → 17.467 | 47/64 |
| krg repair | 18.698 → 18.380 | 27/48 | 19.366 → 17.158 | 47/64 |
| krg full repair | 23.836 → 19.273 | 36/48 | 19.256 → 18.230 | 40/64 |
| Four tests | 5.991 → 5.414 | 26/48 | 4.297 → 4.223 | 40/64 |

The earlier prototype before separating staging errors reduced affected
repair from 16.362 to 15.842 ms (37/48). Unchanged requests bypass the
new path. Their four-test medians varied from 4.225 → 3.196 to
2.501 → 2.619 ms. Mac JIT, native object, affected krg and debug driver
checks passed. Linux x86-64 bootstrap and targeted regressions passed,
with no Linux JIT execution. No fresh M1 Pro measurement.
Mac stages 2 and 3 matched and 191 compiler tests passed with zero live allocations.

### M1 Pro follow-up on diagnostic flags in Clang debug jobs

The laptop run used Apple Clang 21.0.0 (clang-2100.5.3.3). Its printed
backend job omitted `-fno-color-diagnostics` even with piped stderr.
Unlike the M4 Pro Homebrew Clang 23.1.8 run, this toolchain did not
exercise the changed match. Clean debug medians in ms from the first
ten pairs per application, as reported by the M1 Pro worker.

| Application | Before | After | Faster pairs |
| --- | ---: | ---: | ---: |
| krg | 104.04 | 102.53 | 7/10 |
| Forge | 94.16 | 93.76 | 7/10 |
| kawk | 111.06 | 111.69 | 4/10 |

A second ten-pair run also gave mixed results. The raw Mach-O files
differed even on repeat builds by the same compiler. Excluding only
UUIDs and code signatures left identical bytes on all three workloads.
The backend job test passed under the interpreter and in native debug
and release. No consistent speedup on this configuration.

### Reproducing the release vectorizer settings in Clang profiles

The profiler's Clang wrapper obscured the canonical Homebrew 23 path.
The driver therefore skipped its PHI search budget on Apple silicon.
On M4 Pro, a saved generated unit (unit 4) took 48.03 ms in SLP with
Clang defaults and 13.19 ms at the driver's budget of 128. Unit 1 took
27.33 and 9.33 ms respectively. Six serial traces per setting after
warmup. Both produced identical objects. The corresponding krg unit 0
spent about 2 ms in SLP either way. Use `llvm_units.py --slp-phi-budget
128` to profile the current release policy on this toolchain.

Tried a tighter budget of 32. Full clean releases, warm runtime cache,
alternating drivers with one warmup pair. Each generated executable
printed checksum=12749891652333117353. Each pair produced identical
binary bytes. These are wall medians in ms, 128 → 32.

| Series | Generated | Faster | krg | Faster |
| --- | ---: | ---: | ---: | ---: |
| Initial | 319.08 → 305.58 | 11/12 | 201.72 → 198.66 | 8/12 |
| Reversed | 343.01 → 341.46 | 6/12 | 211.22 → 216.82 | 5/12 |
| Longer | 337.67 → 332.59 | 13/24 | 213.88 → 213.29 | 10/24 |

Kload, ksort, kzip, kq, klisp, kawk, krg and Forge also matched byte
for byte across five pairs each. Retained 128. The initial benefit did
not repeat reliably and does not close the generated workload's gap to
250 ms. The new profiler option affects only the requested measurement.

### Scoped worker guard parity

The first self-hosted candidate allowed a worker viewing a field inside
a user-defined lock to coexist with a parent editing through the lock.
Restricted the shared-worker exception to views matching the receiver
or a container on its projection path. Exclusive worker loans and local
freezes still apply. This is a correctness prerequisite for measuring
concurrent workloads. No speedup is claimed.

All 66 guard cases matched the Go reference on the local Mac and Linux.
The focused ownership and type suites passed on both. On the Mac, 26
worker programs built in debug and release and passed three executions
per build. Stages 2 and 3 matched byte for byte and 191 compiler tests
passed with zero live allocations. M1 Pro verification remains open.

### Private loop counter increments

Lowering advances its private index only on the true edge of a strict
comparison against an end of the same integer type. Even when the end is
the largest representable value, the successor fits. Mark that Add during
lowering so LLVM can emit a single signed or unsigned no-wrap increment.
Leave ordinary additions checked and keep the semantic Add for loop and
bounds analysis. Custom cursors still call their own advance method.

On the local M4 Pro this removed 312 overflow trap sites from scale one,
37 from krg and 1,180 from the compiler's unsplit release LLVM. Linux
debug text shrank from 897,580 to 876,684 bytes on scale one and from
483,616 to 481,176 on krg. Over 12 alternating pairs after warmup,
400 chained iterations in debug took 76.90 → 75.81 ms on Linux (11 wins)
and 187.07 → 182.39 ms locally (9 wins, concurrent test load). Both
reported checksum 16542970744914649908.

The release result was mixed. Linux clean scale-one builds went from
322.45 to 316.23 ms in 12 pairs, then 317.61 to 319.04 ms with the
starting order reversed in 24 pairs (12 wins). The reversed krg series
went from 242.40 to 243.11 ms. Local builds were noisy with concurrent
work, including a slowdown on kawk. The Linux debug build medians were
120.04 → 117.76 ms on scale one and 80.33 → 81.62 ms on krg.
Keep the change for smaller IR and debug code. The clean release target
remains open.

Across 12 alternating release execution pairs, Linux medians in ms
were 129.49 → 129.68 for 2,000 chained iterations, 29.66 → 29.68 for
ksort on 600,000 lines and 50.93 → 51.49 for krg on 600,000 lines.
Local medians were 131.59 → 130.65, 56.93 → 54.31 and 128.18 → 126.30.
Outputs matched in every pair. Used file-backed stdin and an explicit
64 MiB sort budget after discovering that no arguments run the ksort demo.
The first pipe-based krg trial had high variance. The ksort and kzip
correctness suites passed on both hosts.

Checked all 65,536 pairs of bounds for each of i8 and u8 against an
independent sum formula on both hosts in debug and release. Regression
tests also cover assigning to the visible index, continue, empty ranges
and preserving overflow checks on source additions.

The local native IR suite passed. Both hosts rebuilt to identical stage
2 and 3 binaries on each host, with 191 compiler tests passing and no
live allocations. The local bootstrap needed a second generation using
the updated compiler because the original seed emitted the older LLVM.

### Forwarding single-store stack slots and literal operands

Using split LLVM units from 7b372ac3, tried two independent offline
rewrites. The first forwarded a stored value to later loads in the same
basic block only when those instructions accounted for all references
to the slot. The second replaced references to constant integer adds
of zero with literal operands. Neither rewrite is in the compiler.
These are object-generation wall times only, excluding the cost of
the rewrite. Linux x86-64, Clang 18, 12 alternating pairs after warmup,
one compiler process per unit.

| Input | Slot forwarding, ms | Wins | Literal operands, ms | Wins |
| --- | ---: | ---: | ---: | ---: |
| Generated debug | 52.34 → 51.71 | 9 | 53.62 → 50.40 | 10 |
| Generated release | 246.37 → 247.37 | 7 | 247.74 → 247.19 | 9 |
| krg debug | 44.46 → 41.06 | 9 | 44.26 → 44.31 | 7 |
| krg release | 207.22 → 200.53 | 11 | 202.22 → 203.22 | 5 |

Generated release input fell from 5,659,668 bytes to 5,376,185 with
forwarding and 5,214,519 with literal operands. The extra analysis
would have to cost less than the small and inconsistent object savings.
On a busy M4 Pro, slot forwarding lost seven of twelve generated release
pairs and split krg release evenly. The local load average exceeded 70
during testing, so these Mac measurements carry little weight. These
experiments establish neither runtime equivalence nor end-to-end gains.

### Release pipeline tradeoffs and entry-block validation

Linux Clang 18 on 7b372ac3. A temporary Clang wrapper added flags only
to split application IR jobs. Each series used eight rounds after warmup,
reversing order every round. Medians in ms for clean release build /
execution. The generated workload chained 2,000 iterations. Krg searched
600,000 lines for `[0-9]+ab`. Ksort used a 64 MiB budget for 600,000
lines. Each execution matched the baseline output for its workload.

| Setting | Generated | krg | ksort |
| --- | ---: | ---: | ---: |
| O2 | 311.29 / 129.81 | 248.53 / 52.06 | 212.11 / 30.27 |
| O1 plus loop and SLP vectorization | 290.94 / 129.72 | 198.82 / 58.22 | 181.57 / 30.88 |
| Os | 272.69 / 149.30 | 224.48 / 60.48 | 186.57 / 30.51 |
| O2 without unrolling | 307.61 / 129.37 | 238.04 / 51.48 | 207.26 / 30.60 |
| O2 with inline threshold 60 | 289.07 / 147.31 | 228.96 / 61.22 | 193.09 / 30.13 |
| O2 without machine scheduling | 307.14 / 134.50 | 238.96 / 52.71 | 208.57 / 30.01 |

With the O1 vectorization flags and inline threshold 225, krg still lost
every execution pair, 51.86 → 56.39 ms. Thresholds 150 and 180 at O2
slowed the generated program from 129.73 to 142.43 and 134.29 ms.
Keep O2. The small unrolling differences are consistent with the earlier
inconclusive results.

Also tested validating the entry block directly to avoid allocating its
incoming snapshot and, for single-block functions, the join mask.
The generated LLVM matched in every pair for debug and release. Linux
krg debug emission slowed 18.95 → 19.81 ms and won only 3/24. Linux
compiler release emission won 1/12, 254.97 → 257.94 ms. Local debug
emission also lost on all three medians. Discarded the prototype.

### Sharing work across split LLVM units

Collect helper requirements during declaration planning. Each eligible
imported function is rendered once behind a per-body mutex. The owner
and importers share the text after the linkage prefix. No cache survives
the build. Debug and Wasm builds retain their existing linkage rules.

In the isolated M4 Pro profile on 529a63af, the compiler imported 602
distinct bodies 2,060 times. Retired instructions during release emission
fell by 28.3% for the generated workload, 14.6% for krg, 16.5% for Kern
and 1% for kzip. Wall-time measurements were noisy. Integrated on
7b372ac3, 12 Linux release pairs produced identical executables each
time. Generated builds took 312.85 → 314.30 ms (6 wins) and krg took
241.46 → 240.37 ms (8 wins). These measurements support less work in
emission. They do not establish a reduction in total build time.

Compared all 103 LLVM units byte for byte on M4 Pro across debug and
release builds of the generated program, krg, Forge, kawk, kzip and
the compiler. Both hosts passed the object reuse, worker, parallel
code generation and trap location tests, plus 193 compiler tests with
zero live allocations. Linux stages 2 and 3 matched byte for byte.

M1 Pro follow-up on 7b372ac3 to 81bedd57, ten paired release builds
after two warmups with shared runtime cache. krg took 291.01 → 287.36 ms
(9 wins), generated took 583.73 → 585.54 ms (5 wins). Both bootstrapped.
The candidate passed 193 compiler tests and the bounds and parallel tests.

### Warm checks for comments and syntax errors

Thirty paired edits per case with bench/dev/selfhost_check_edits.py.
On M4 Pro, krg comment edits took 4.360 → 0.439 ms and a syntax
error took 2.309 → 0.309 ms. For the compiler these were 48.678 → 2.722
and 30.220 → 2.551 ms. Linux krg took 4.788 → 0.388 and 2.227 → 0.102 ms,
the compiler 55.193 → 0.876 and 27.645 → 0.449 ms. Each won 30/30.
Both hosts passed TestSelfhostDev including cold diagnostic comparison.
Function edits remain expensive on the compiler (M4 Pro 52.641 → 53.744,
Linux 62.973 → 61.673 ms, both 15/30). Reusing a successful check for
unchanged tokens cannot solve invalidation after a declaration changes.

M1 Pro follow-up for b62f77e8. All 480 paired diagnostic comparisons
matched. All 240 comment and syntax-error pairs improved across krg,
Forge, kcache and selfhost. Compiler comment checks took 62.152 → 2.128 ms,
syntax errors 39.203 → 2.005 ms and function edits 62.204 → 62.468 ms.

### Darwin arm64 debug stack argument correctness

Homebrew LLVM 23.1.8 produced 0 for port 777 in a nested address passed
by value. An atomic store made only the caller fall back to SelectionDAG.
It stored the port at stack offset 36 while GlobalISel read offset 10.
Use SelectionDAG consistently for Darwin arm64 unoptimized IR, including
the optional LLVM worker. The new worker header makes older workers fall
back to Clang. Raw LLVM compiled outside Kern still needs the same flag.

Cost on M4 Pro with concurrent testing, twelve alternating pairs after
two warmups on the same saved krg IR, Clang -O0 object generation only.
Median 119.99 → 134.36 ms, one win. Keep correctness first. Look for a
narrower fix before treating this as an acceptable long-term cost.
Both drivers and the worker returned 777 on Mac. All 194 compiler tests
passed, as did the development tests. Linux passed the native backend
and focused driver tests. The real worker tests skipped there because
llvm-config was unavailable.

### WaitGroup contention and wakeups

Neon's contention experiment isolated the retry loops in WaitGroup.
Use a wider counter so crossing the u32 limit cannot publish a false
zero, and a separate park flag. The last worker skips the wake if no
waiter registered. Keep sequential consistency for both count checks.
Claude's review found a shutdown ordering regression in an earlier
acquire-load version. The acquire-only Once experiment was inconclusive
and the more invasive Channel prototypes regressed some ksearch runs.
Neither change landed.

Four threads each adding and completing 500,000 jobs with one outstanding
job held until all joins, release, two warmups then 16 alternating pairs.
All checksums matched. M4 Pro took 167.45 → 35.45 ms, Linux x86-64
72.98 → 28.40 ms, each winning 16/16. WaitGroup storage grows from
4 to 16 bytes on these platforms. This is a contention result only.

krg -n -F -g '*.kern' io. over selfhost, tools and examples produced
1,125 identical sorted lines. Two short -j8 runs favored baseline (6/16
wins for the candidate in each). A 40-pair M4 Pro follow-up gave -j1
15.99 → 16.95 ms (17 wins), -j4 11.24 → 11.32 (15), -j8 12.84 → 12.41
(21). No consistent application speedup. Watch the single-worker result.

Debug and release on Mac and Linux passed 50 repeats each of sync_types,
including nested work and reused waits, plus both explicit trap checks.
Mac also passed ThreadSanitizer, interpreter checks, krg CLI checks,
bootstrap and hosted inventory. A separate test correction builds the
Go driver's native executable explicitly because its run command interprets.

M1 Pro follow-up on the earlier WaitGroup prototype, before restoring
the first load to seq_cst. It took 128.85 → 92.13 ms with 12/12 wins.
Both native modes and explicit traps passed. This timing does not cover
the final ordering change.

### Keep vector growth scratch space static

Isolated Neon's entry-block alloca from 04ccc443 on 6bbbfd23. This removed
the optimized vector loop's stacksave/restore pair. Moving it alone also
made LLVM inline both cold reservations in the Linux ring buffer. That
regressed 50.49 → 65.60 ms (0/12 wins). Keep the existing alwaysinline
rule at push back edges and request noinline elsewhere in optimized native
code. This restored Linux ring performance to 50.59 → 50.56 ms (6/12).
M4 Pro ring took 53.33 → 54.30 ms (6/12).

For eight rounds of clearing a preallocated Vec[u64], pushing four
million consecutive values offset by the round, then summing through
as_view, checksum 64000096000000, M4 Pro took 13.96 → 13.22 ms (11/12)
and Linux 13.57 → 12.35 ms (12/12). The full vector benchmark with growth
and latency sampling was mixed. M4 Pro took 16.33 → 15.79 ms (13/21)
and Linux 11.21 → 11.47 ms (12/21). kzip compressed the selfhost sources
to identical bytes and passed external gzip and corruption tests on both
hosts. Mac took 55.08 → 53.48 ms (8/12), Linux 23.88 → 23.53 ms (6/12).

Four exploratory release rebuild pairs took 1.80 → 1.71 s on M4 Pro
and 2.32 → 2.34 s on Linux. Shared load and coarse subprocess timing
limit interpretation. Both hosts passed 195 compiler tests with empty
allocation reports, debug and optimized allocation failure fixtures and
the exact out-of-memory trap location check. Checked SIMD remains separate.

### Checked integer vector loops

Adapted the checked arithmetic portion of Neon's 04ccc443. Plan matches
once per native release build and share them with all unit writers.
Check an elementwise chunk before storing. On overflow, aliasing hazards
or insufficient lengths the original scalar path retains trap ordering
and spans. Signed sums require a bound for every prefix. An unsigned
64-bit sum regressed on Linux x86-64 from 12.90 to 18.84 ms (0/12),
so only arm64 gets that reduction. Scalar Linux retest 12.93 → 12.93 ms.

Two matcher bugs blocked the original prototype. Reusing one temporary
could mask a second, unrelated bounds check. A scalar slot could also
be mistaken for a slice and produce invalid LLVM. Reject ambiguous reads,
distinguish aggregate operands and cover both examples with native tests.

64 sums of 1,048,576 numbers initialized to index modulo 251, setting
one more element to one per round. Checksum 8388080064, two warmups and
12 alternating pairs. M4 Pro exploratory medians in ms before the final
planning refactor were i32 19.78 → 4.18, u32 20.84 → 3.65, i64 20.11 →
6.83 and u64 17.78 → 7.18. Final Linux medians i32 12.87 → 4.63, u32
12.87 → 4.29, i64 12.94 → 9.97. Each enabled case won 12/12. These
compare the scalar and vectorizing Kern compilers, not C.

Both hosts matched 88,000 generated comparisons each (55,865 normal
returns, 36,135 traps) across 176 kernels including overlapping buffers,
prefix writes and trap spans. Both passed 196 compiler tests, 28 native
comparisons, the matcher regressions and prefix overflow cases. kray
images, latency-buckets, selfhost_slices and scoped_sum matched on both.
Mac stages 2 and 3 matched byte for byte. krg, kzip and ksort passed
application checks. These three emitted identical LLVM. M4 Pro emission
grew by 0.20, 0.35 and 0.23 ms respectively in 30 paired runs. ksort
release builds took 200 → 218 ms (0/8 wins) and 357 → 398 ms (8/16)
in a repeat under variable load. Keep tracking full build costs.

### Defer checked-loop analysis until a plausible header

Against the planner in `32f5c57c`, remove the separate index/arithmetic
scan and wait for a candidate header before testing operand order and
computing exposed slots. The body matcher already requires both operations.
Alternating release LLVM emission for ksort, krg and kzip produced identical
bytes. M4 Pro repeat (60 pairs) median milliseconds respectively 18.56 →
18.36, 28.84 → 27.79 and 28.60 → 27.76. Linux (30 pairs) was mixed at
14.13 → 13.94, 22.58 → 22.67 and 21.41 → 21.60. Keep the simpler pass,
with no claim of a full-build speedup. Native checked-loop and sum tests
passed on both hosts. Mac also matched LLVM for kray and the 176-kernel
comparison module and passed 196 selfhost tests across four configurations.

### M1 Pro checked-loop verification

The M1 Pro tested the vectorizer patch before the deferred analysis in
`639db4da`. Patched source hashes matched. The journal was excluded because
the laptop's documentation differed. Bootstrap, four checked-loop cases
and all 196 release compiler tests passed. All 16 independent i32, u32,
i64 and u64 sum cases emitted vector loops and matched native debug results,
including exact overflow spans for scalar tails and signed cancellation.
This run measured correctness only.

### Linux release partition trial rejected

On 0597c0c, three Linux x86-64 Clang traces showed krg's slowest of nine
units taking 199 ms each time. Detailed tracing attributed about 119 ms
of work to krg.main. Reducing the target from 2,500 to 1,800 IR steps
per unit took krg to 12 units with maxima of 210, 184 and 215 ms.
Uncapped splitting also raised ksim build time from 179.71 to 192.76 ms.

Tried finer splitting only on Linux x86-64 release programs already
using two through seven units, capped at eight and respecting job limits.
Twelve alternating clean build pairs after two warmups, warm runtime
cache, no program cache. Median ms and candidate wins.

| Program | Current | Trial | Wins |
| --- | ---: | ---: | ---: |
| ksort | 227.51 | 211.50 | 12 |
| kvm | 202.71 | 189.14 | 12 |
| kq | 165.64 | 161.45 | 12 |
| ksim | 180.02 | 179.40 | 6 |
| kzip | 155.70 | 157.19 | 3 |
| ksearch | 161.07 | 161.66 | 3 |

An initial sort execution accidentally ran the demo. The oracle rejected
its output. Discarded that sample and passed a file for the repeat.
With execution pinned to CPU 2 for 40 alternating pairs, ksearch improved
21.90 → 20.57 ms on 250,000 lines. Sorting that file regressed 16.21 →
16.42 ms (one win), kq filtering 200,000 records regressed 23.29 →
24.04 ms and ksim 4.83 → 4.93 ms (both zero wins). A two-million-step
VM loop took 59.67 → 59.78 ms. Outputs matched. Both hosts passed 196
compiler tests and parallel codegen checks. Linux also passed cache,
trap location, external sort and gzip checks. Retain existing partitioning.
Changing unit boundaries changes LLVM inlining opportunities. Investigate
ways to reduce the largest individual function costs instead.

Five realworld.py rounds after one warmup with the capped trial on the
Ryzen 7 9800X3D (Clang 18.1.3, Go 1.27.3) measured krg release at 250.63 ms.
Scale one debug took 120.41 ms in Kern and 211.36 ms in Go, release
313.89 and 408.93 ms. These larger workloads fall outside the changed
release partitions. This is a target check, not evidence for the policy.

### Hide Linux Clang link preparation behind object generation

On x86-64 Linux, a process trace of the scale-one debug build showed a
fresh Clang invocation between the final object and GNU ld. For split
builds, ask Clang for its link command concurrently with object compilation.
Keep its default system linker, arguments and object order. Require a
recognized /usr/bin/ld invocation and relocatable x86-64 ELF objects.
Clang still handles script wrappers, unfamiliar jobs and retries.

Ryzen 7 9800X3D, Ubuntu Clang 18.1.3. Baseline self-hosted compiler from
0597c0c, candidate with the linker changes against the same application
sources. Two warmups and 12 alternating pairs per row, fresh program
objects and warm runtime support. Wall medians in ms. Every executable
matched byte for byte, including warmups.

| Program | Debug before → after | Wins | Release before → after | Wins |
| --- | ---: | ---: | ---: | ---: |
| Generated scale one | 119.91 → 111.67 | 12 | 316.93 → 310.95 | 11 |
| krg | 83.07 → 76.73 | 10 | 251.99 → 240.73 | 8 |
| ksort | 57.08 → 52.14 | 7 | 228.08 → 221.27 | 12 |
| kawk | 100.15 → 92.61 | 12 | 334.22 → 330.56 | 8 |

The generated checksum was 12749891652333117353 in each build and in
separate runs with a spaced temporary directory, a single worker and
runtime caching disabled. Linux debug remains above 100 ms on scale one.
Baseline Clang time traces put the slowest of 16 units at 43–45 ms,
with instruction selection and other code generation still prominent.

Both Linux and M4 Pro passed 196 release compiler tests, parallel code
generation, build and runtime cache, and shifted trap/backtrace checks.
The M4 Pro exercises the existing Mach-O probe. The Linux path was
confirmed with a process trace showing the driver query and direct ld.

### Linux debug startup and alternate linker trial

Replayed the 16 scale-one debug LLVM units on the Ryzen 7 9800X3D with
Clang 18.1.3. Two warmups then 15 rounds with reversed order on alternate
rounds. A batch of minimal IR files took 16.93 ms including process launch,
IR reading, trivial code generation and object writes. The real units took
52.38 ms through Clang and 51.71 ms replaying the exact cc1 jobs. All
corresponding objects matched. Rejected direct cc1 invocation on Linux.
It still loads the same LLVM libraries in every process.

In scratch, extended the dev linker preference to split debug builds.
Gold was available on this host, LLD was not. Twelve alternating pairs
after two warmups against the direct GNU ld path in fdddca6, median ms.
Generated 112.77 → 106.10 (12 wins), krg 76.53 → 71.43 (9),
ksort 51.52 → 46.39 (12), kawk 91.80 → 90.08 (7). Generated checksums,
tool help output and statuses, krg search results, ksort spill checks
and gzip round trips matched. Both products retained PIE, non-executable
stack, RELRO and the x86-64 baseline note. Gold differed in segment
layout including no separate GNU_PROPERTY program header. Keep the
system linker for ordinary builds pending broader compatibility testing.
The existing dev preference is unchanged.

### Darwin debug fallback parity

Empty CCC_OVERRIDE_OPTIONS still prints a Clang diagnostic. That prevents
preprocessed runtime reuse and can put C and Kern IR together in one
Clang job, passing the IR selector flag to C. Applying the flag to the
cached C job did not fix this fallback. Instead compile the single IR
module separately when the normal debug runtime path has raw C. Both
Homebrew and Apple Clang parity checks now pass, including overrides,
along with build cache, runtime cache and parallel compilation tests.
Verified narrow stack arguments with a relocated self-hosted compiler,
Go seed and LLVM worker. The test now supplies its own runtime root.

### Start Linux debug preparation at the split decision

The self-hosted compiler now computes its existing unit count and small
program policy before emitting LLVM. On Linux x86-64 this lets ordinary
uncached split debug builds prepare the runtime and Clang link job during
emission. Preserve the single-module path and the Mac's earlier start.
The split decision still excludes omitted bodies and imports and respects
the requested concurrency limit.

Ubuntu Clang 18 on the 9800X3D against 3659123. Two warmups and 14
alternating pairs per clean debug build with runtime support warm.
Every executable matched byte for byte. The generated workload also
printed checksum 12749891652333117353 after every build.

| Application | Median ms before → after | Faster pairs |
| --- | ---: | ---: |
| Generated scale one | 111.50 → 107.90 | 12 |
| krg | 76.33 → 73.98 | 10 |
| ksort | 51.82 → 49.92 | 11 |
| kawk | 93.07 → 90.81 | 9 |

A separate offline replay started 16 Clang processes before supplying
LLVM on stdin. Starting all at once with files took 52.52 ms, pipes
55.83 ms, and pipes after a simulated 6 ms head start took another
45.83 ms. That last figure excludes startup and the 6 ms, so it cannot
predict the end-to-end gain. The default stdin filename also changed ELF
symbols. Setting source_filename to the original basename restored exact
object bytes in a one-unit check. No piped compilation in this change.

Both hosts passed 197 compiler tests plus parallel code generation and
runtime/build cache checks. Mac passed Apple and Homebrew backend parity.
Linux passed shifted trap/backtrace checks and produced identical stage
two and three release compilers.

### Piped Clang prelaunch in complete debug builds

Rejected both Linux prototypes based on 0469fe79 (Ryzen 7 9800X3D,
LLVM 18). Once the split count was known, one worker or two concurrent
workers started Clang processes during IR emission. Each received IR on
stdin with the original source_filename. A trace confirmed 16 Clang
launches and direct linking of their outputs on the generated workload.

Clean debug builds with warm runtime support, two warmups, alternating
order. Each cell gives baseline → prototype median ms and faster pairs.
All executables matched byte for byte and every generated run printed
12749891652333117353.

| Application | One worker, 14 pairs | Two workers, 12 pairs |
| --- | ---: | ---: |
| Generated scale one | 108.52 → 108.76 (5) | 108.82 → 108.27 (7) |
| krg | 73.30 → 74.40 (2) | 74.34 → 75.49 (6) |
| ksort | 50.00 → 49.61 (7) | 50.37 → 49.77 (6) |
| kawk | 87.42 → 89.39 (6) | 87.93 → 90.73 (5) |

A separate 12-triplet run measured median child system CPU time of
161/181/188 ms for generated builds and 74/94/97 ms for krg (baseline,
one worker, two workers). Voluntary context switches for krg rose from
1,615 to 5,228 and 5,715. The offline head start yielded no consistent
end-to-end gain. Keep file inputs and avoid extra child cleanup paths.

### Linux feedback loop and cache granularity

Ryzen 7 9800X3D, Clang 18.1.3, Go 1.27.3, compiler 0469fe79.
Five measured realworld.py rounds after one warmup gave krg clean
release 243.55 ms (238.00–270.03). Generated scale one debug/release
took Kern 106.51/308.31 ms and Go 210.17/414.88 ms. Search output
and generated checksums passed. Plain native krg shifted failure/repair
took 64.53/64.77 ms. In a separate traced repair Clang ran for 45 ms
before linking. Correction: an older worker rejected KERNLLVM2. The prior 30.56/30.70
ms with that helper configured and 26.77/26.82 ms with LLD added both
used Clang fallback. A process trace showed four protocol errors. After
rebuilding the LLVM 18 helper from matching source, 12 rounds after two
warmups with only this helper gave 22.12/22.28 ms. The arm64 macOS JIT is unavailable here.

With both matching helpers, compared 32 and 56 units in four
alternating pairs of fresh sessions, two warmups and ten measured
failure/repair cycles per session. Median of session medians in ms.

| Units | Initial suite | Failure | Repair | Objects reused |
| --- | ---: | ---: | ---: | ---: |
| 32 | 119.78 | 18.97 | 18.99 | 31/32 |
| 56 | 118.09 | 21.98 | 22.02 | 54/56 |

Both omitted eight unaffected tests. More partitions made two objects
dirty and lost every pair. A 64-unit scratch variant trapped before
timing because the all-units destructor mask shifts 1usize by the unit
count. Keep 32. A future 64-unit experiment needs a full-width mask.
Every session required worker emission for all changed program units
including initial and warmup requests via --require-llvm-worker. The stale
worker failed this check at 0/32. Both variants cleared 25 ms on Linux.
The local Mac passed a strict smoke run but took 159/151 ms for one
native edit pair. That single sample warrants a separate investigation.

The local arm64 Mac follow-up used the installed compiler with strict
LLVM worker verification, two warmups and seven measured cycles. The
prewarmed JIT ran shifted failure/repair in 20.69/20.13 ms and native
took 66.86/66.31 ms. Both reused 31/32 and omitted eight tests.

### Local floating array templates

A triangulation report prompted a standalone probe with a local f64
array of 16,000 literals (0.5 through 15999.5). The reported multi-second
build did not reproduce here. Linux debug LLVM nevertheless took 3,346,221
bytes, largely scalar materialization and stores. Reusing constant data
and copying it into a writable local reduced that to 256,053 bytes.
Apply this to direct hosted local stores of at least 64 plain floating
elements. Keep ordinary lowering for dynamic expressions, debug info,
freestanding and Wasm. The cutoff is conservative and has not been tuned.

Clean builds with warm runtime support, two warmup pairs then six
alternating pairs. Each executable printed 15999. Median wall ms,
candidate faster in all six pairs per cell. Mac compilers built against
0e49e963 and Linux used the 0469fe79 scratch snapshot with the same
three lowering files overlaid for the candidate.

| Host | Debug before → after | Release before → after |
| --- | ---: | ---: |
| Linux x86-64 | 224.99 → 59.88 | 112.80 → 59.94 |
| Mac arm64 | 270.39 → 91.96 | 770.58 → 123.85 |

Both hosts passed 197 compiler tests. Mac also passed both triangulation
fixtures in debug and release, parallel code generation and focused
literal, aggregate and array tests. New coverage checks negative zero,
f32 rounding, mutation across calls, a dynamic tail and LLVM copy sizes.
These timings measure the array probe only.

### First native test launch on Apple silicon

The M4 Pro compiler built for 748d5fbc rejected the installed KERNLLVM1
helper under strict verification. Rebuilding the matching KERNLLVM2 worker
restored compilation. The native krg edits reused the link plan and ran
the fast linker, yet took 78.41/73.59 ms for failure/repair over seven
rounds after two warmups. In a scratch instrumented compiler, the largest
delay followed linking. Testing 1, 2, 4 and 8 jobs gave no configuration
near 25 ms. Preserve the default parallelism. The prewarmed JIT in that
instrumented session took 16.21/16.75 ms (four rounds after one warmup).

Run `python3 bench/dev/supervisor_startup.py --compiler PATH` to isolate
launch. Build the krg test suite once, then write identical bytes to a
new file per pair. Time process creation through the KTS1 greeting and
two separate guest trials. Relaunch the same file for the second sample.
All four guest trials must return success with empty output. These are
wall medians in ms for 20 pairs after four warmups, excluding file writes.

| Host and launch | Ready | First guest | Second guest |
| --- | ---: | ---: | ---: |
| M4 Pro fresh | 37.366 | 8.309 | 6.097 |
| M4 Pro repeat | 7.358 | 7.701 | 5.992 |
| Linux x86-64 fresh | 0.192 | 0.242 | 0.208 |
| Linux x86-64 repeat | 0.186 | 0.235 | 0.208 |

Fresh launch cost more in all 20 Mac pairs. The median paired difference
was 29.54 ms. This measures a new file with known contents, not a cold
filesystem or a build of changed code. Linux used the array optimization
on the earlier 0469fe79 snapshot. Host load and toolchains differ. The
Mac observation supports using the JIT for rapid edits while retaining
native testing for parity. It establishes no universal launch floor.

### Linux runtime baseline and release literal placement

Ran the self-hosted compiler at ae7c4eb on the Ryzen 7 9800X3D with
`go run ./bench/harness -kern-bin "$PWD/kern42" -lang c,kern,go -runs 5`.
One-minute load 0.16–0.71. Go 1.27.3, Clang 18.1.3 (the lock specifies
23.1.4). The geometric mean of Kern/C throughput was about 1.49 over
13 primary release rows using the rounded rates from all five interleaved
rounds. Excluded alternate SIMD and failure variants. The lowest ratios
were buffer pool 0.907 and hash table 0.934. Thread pool, lock-protected
map and lock-free queue were 1.63, 2.28 and 1.77 times Go throughput.
These are point estimates. This run did not include Blood or Rattle,
and none of the three concurrency rows exercises std/sync.Channel.

Integrated d7ca09e0 as ea42d929. Optimized builds can place elements
of a large aggregate directly into a single-store local as evaluation
proceeds. This shortens the lifetime of intermediate values in krg's
option table. Two warmup pairs and 14 alternating clean release pairs
on Linux, baseline ae7c4eb and the placement change. Each build ran
on the same input with matching exit status, output and diagnostics.

| Application | Median ms before → after | Faster pairs |
| --- | ---: | ---: |
| krg | 236.93 → 214.82 | 14/14 |
| kawk | 323.37 → 307.35 | 12/14 |

Both hosts passed 200 compiler tests, the literal fixture and trap
twin in debug and release, and reported overflow at bytes 387–394
for the failing fixture. Mac passed the isolated inventory (585/585)
and focused code generation tests. The application smoke runs verify
outputs, not a runtime speedup.

The proposed channel change at 640af851 remains separate. Its first
timed receive starts the clock after lock acquisition and registration,
so initial contention no longer counts against the requested timeout.
Preserve the original deadline before considering integration. The
proposed linked JIT supervisor also needs independent protocol and
isolation checks before it can replace any existing execution path.

### Channel notification experiments

Kept the current implementation and added coverage for expired timed
receivers alongside permanent receivers, mixed blocking and polling,
and the visibility of writes before close. The expanded fixture passed
three Mac harness runs and 100 debug plus 100 release runs on Linux.

In scratch, restored the timeout origin to function entry in 640af851.
Then compared six producers and six consumers (two timed) sending 48,000
values. Verified totals every time. With two warmups and 14 alternating
Linux pairs, limiting notifications by the queue contents improved a
64-slot queue from 8.13 to 6.66 ms but slowed a single slot from 104.95
to 126.91 ms. Allowing a notification for any unsignalled waiter took
8.56 → 6.74 ms at 64 and 98.78 → 88.01 ms at one. After consolidating
the wake paths, the same policy on a loaded M4 Pro took 54.33 → 14.77
ms at 64 but 53.95 → 125.92 ms at one (16 pairs, all one-slot pairs
slower). Special handling for one slot, moving the signal after unlock,
and simpler registration under lock failed to produce consistent wins.
An initial scratch registration edit missed the untimed receive path
and was excluded. The corrected version lost 10/14 Linux four-slot pairs.

On Linux, six-worker krg and ksearch searched 1,346 Kern files for
`func main` and returned all 666 matching paths checked against Python.
Over 32 alternating pairs the consolidated policy won 16 and 17 pairs
respectively. No application speedup established. The Mac results are
sensitive to scheduling under load and need quiet-host confirmation.

### Self-hosted guard release on Linux x86-64

At 8b29e333, ten rotating harness rounds on the Ryzen 9800X3D agreed on
checksums across all three concurrency workloads. Clang 18.1.3 differs
from the 23.1.4 lock. Blood 0.0.26, Go 1.27.3 and Rattle 3237c1496bb7
(--unproved -O3). Release throughput in Mops/s before the change.

| Workload | Kern | Go | Kern/Blood | Kern/Rattle (paired 95% CI) |
| --- | ---: | ---: | ---: | ---: |
| thread_pool | 68.8 | 43.0 | 6.192 | 0.807 (0.800–0.813) |
| lock_protected_map | 95.4 | 42.3 | 8.594 | 0.843 (0.836–0.849) |
| lock_free_queue | 1050.6 | 590.1 | 1.131 | 0.904 (0.864–0.945) |

Reading the lock before the initial CAS lost 22/24 pool pairs and 24/24
map pairs. Skipping the exchange when already marked contended won only
12 and 9. Neither runtime change survived. In an LLVM prototype, inlining
both acquisition and release raised map p99 from 1.91 to 4.76 µs. Keep
acquisition in the runtime. Guard drops can clear the owner and exchange
the state directly using the runtime's asserted layout, waking one waiter
on prior state 2. The queue does not use this path.

The first compiler version slowed ksearch across selfhost and std at
1, 4 and 16 workers in two runs. Marking the unpark call cold recovered
that loss. Two sets of 32 alternating pairs at each count returned the
same 548,427 bytes. Second set medians in ms were 14.98 → 15.01,
4.58 → 4.57 and 3.10 → 3.06. No application speedup claimed.

**Rejected after extended latency checks.** Over 100 alternating release
pairs after two warmups, median map elapsed fell 42.075 → 40.448 ms
(100 wins), p99 1.91 → 1.92 µs. Pool elapsed fell 14.425 → 14.203 ms
(88 wins) but median per-run p99 rose 2.345 → 2.495 µs. A further
200 pool pairs confirmed the cost. Elapsed fell 14.281 → 14.093 ms
(193 wins), median p99 rose 1.98 → 2.49 µs and the upper quartile of
per-run p99 rose 2.48 → 4.27 µs. All timings checked checksums.
The candidate passed Mac and Linux layout and scoped mutex tests and
20 Linux release runs each of mutex_parked, mutex_counter and
condvar_handoff. Keep the existing path. Future work should track
handoff latency alongside throughput from the first experiment.

### Limit repeated literal calls in x86-64 Linux release builds

The 8b29e333 Linux snapshot rebuilt the compiler in 2501 ms against
1310 ms for Go (five alternating clean rounds, Go 1.27.3, Ryzen 9800X3D,
Clang 18.1.3). Three LLVM traces gave a mean 2243 ms for unit 10 versus
1511 ms for unit 8. Two checked vector reduction emitters on unit 10
accounted for 304 and 267 ms of detailed function work. Tripling the
weight of steps above 256 in large bodies widened the spread. Blocking
inlining of every void call in large functions slowed LLVM emission by
3.5%. An initial output mismatch was a leftover guard-release source
in the scratch directory. Restored sources before the comparison.

Restricting only heavily repeated callees still prevented LLVM from
simplifying 256 conditional additions in a helper called in a loop.
100,000 iterations with checked output took 0.32 → 21.61 ms. Rejected.
The final rule only counts and retains direct void calls with literal
byte-string arguments. In callers with at least 512 steps, cancel
different callees in pairs and require at least 64 unmatched sites.
No per-function table. Dynamic arguments remain eligible even when
the same callee is selected. The arithmetic probe now compiles to
byte-identical executables. Other targets and debug builds are unchanged.

Eight alternating release pairs after warmup on identical candidate
sources, using the old compiler and one built with the change. Each
compiler produced stable binaries across all builds. Output checked on
every run. The compiler rebuild won 8/8 at 2448.69 → 2292.83 ms.
krg took 227.57 → 216.24 ms (6/8), generated stress 309.49 → 304.99
ms (5/8). Both application binaries were identical between compilers.
Treat those smaller timing differences as noise. Earlier directory
invocations failed before timing krg and were replaced with project
builds from its directory.

201 release tests passed on Linux and M4 Pro. Linux stages two and
three were identical. The M1 Pro was not rerun for this Linux-only rule.
On identical source, the new compiler built by the old and new policies
gave matching check output and LLVM in selfhost_frontend.py. Across 11
pairs self-check took 105.43 → 104.12 ms and emission 269.61 → 267.51.
A tiny check took 2.66 → 2.80 ms, then 2.58 → 2.51 over 100 pairs.
Five clean compiler_rebuild.py rounds using the fixed point gave
2265.57 ms Kern and 1318.02 ms Go (1.72×). These are different
implementations. The generated release workload still exceeds 250 ms.

### Link once per worker for Apple silicon JIT tests

Integrated the linked worker and the isolation fixes together. Each KJS1
worker remains single-threaded, links once and forks a fresh process for
each test. No verdict without the child marking entry. Closing the driver,
losing a worker, a deadline or a failed handshake each have separate tests.
Reject the original worker alone. It could report an unstarted test as a
result and leave a child running after its worker died. Older runners can
decline before dispatch. Never retry an entered test.

Compared with f8273dde on the M4 Pro using bench/dev/jit_standby.py
with both compiler/runner pairs prewarmed, the same KERNLLVM2 helper,
four alternating blocks of three measured requests and two warmups per
session. Normalized replies and property counts matched. The Mac was
busy (one-minute load roughly 33–46). Medians in ms and faster pairs.

| Workload | Previous | Linked worker | Wins |
| --- | ---: | ---: | ---: |
| properties, 100 cases, rerun | 80.11 | 36.84 | 12/12 |
| property_lab, 400 cases, rerun | 602.78 | 228.59 | 12/12 |
| Four properties, 25 cases each, edit | 72.90 | 52.92 | 8/12 |
| Same, rerun | 67.29 | 45.14 | 12/12 |
| 64 ordinary tests, edit | 22.61 | 14.74 | 12/12 |
| Same, rerun | 19.95 | 12.79 | 12/12 |
| krg fail | 20.18 | 21.93 | 6/12 |
| krg repair | 18.40 | 21.83 | 7/12 |
| krg rerun | 6.95 | 9.17 | 7/12 |

Small suites remain uncertain. A repeat with 32 pairs put krg fail and
repair at 20.22 and 20.82 ms. Four tests regressed on reruns (3.58 →
4.72 ms, 9/32 wins). A further 72 pairs gave four-test edits 9.25 →
8.95 and reruns 7.34 → 7.33 ms (38/72 each). krg fail, repair and
rerun took 27.58 → 28.26, 27.26 → 29.12 and 11.01 → 11.50 ms
(37, 32 and 34 wins). No reliable small-suite improvement. The 3 ms
rerun and 25 ms krg goals remain open under load. Recheck thresholds
on a quiet Apple silicon host. The M1 Pro was not measured in this round.

Mac and Linux stages two and three matched on their respective hosts,
201 compiler tests passed on each and the Mac debug allocation check
was clean. The dev/JIT filter passed 86 top-level tests on Mac and
64 on Linux with platform skips. The linked runner is Mac-only. Also
checked the series protocol, repeated the worker tests twice, ran
golangci-lint on tests, and verified 100 cases twice through the refreshed
local kern-dev-jit launcher with reuse only on the second request.

### Retain the prewarmed JIT threshold for small suites

Compared ed955a41's policy with linked workers starting at one ordinary
test, using the same installed runner and LLVM worker on a loaded M4 Pro.
Four alternating blocks of ten pairs, medians in ms. Two-test reruns
improved 3.17 → 2.21 (36/40). One test took 5.78 → 6.67 (19/40),
four took 5.87 → 6.31 (23/40) and eight took 5.73 → 7.96 (15/40).
At eight, edits took 7.40 → 11.60 (10/40). No consistent win at 16.
A separate 32-pair run with four tests gave 3.57 → 3.36 on reruns
but 5.44 → 5.67 on edits. These observations are load-sensitive.

A second scratch compiler started linking at two tests and capped
small suites below 16 jobs at half the requested parallelism, rounded
up. Four-test edits took 9.94 → 12.14 (13/32) and eight took 9.76 →
14.69 (7/32). Full krg repair took 29.46 → 44.32 (9/32). Excluded the
final affected-krg run because a separate smoke check overlapped it.
Discarded both policies. A quiet Apple silicon check is still needed.

Reproduce the size sweep with bench/dev/jit_standby.py and
`--workloads tests-1 tests-2 tests-4 tests-8 tests-16 tests-32 tests-64`.
The native/JIT and standby drivers now check expected counts as well as
comparing replies. The affected krg case includes omitted tests in its
total. A one-round Mac correctness run passed all seven sizes, krg,
krg-all, traps-16 and props-4x25. No timing claim from that smoke run.

### Defer speculative Clang startup for release builds

Tested e244d01f on 26815271. It starts Clang processes after parsing,
overlaps startup with checking and pipes LLVM IR to them. A failed check
can therefore start processes it never uses. Two warmup pairs per case,
then alternating order, warm runtime and fresh application outputs.
Medians in ms with candidate wins in parentheses.

| Workload | Ryzen 9800X3D Linux, 16 pairs | M4 Pro macOS, 12 pairs |
| --- | --- | --- |
| Generated scale 1 | 314.25 → 314.89 (4) | 615.01 → 611.17 (6) |
| krg | 213.78 → 213.74 (9) | 465.79 → 465.81 (7) |
| kawk | 314.41 → 314.81 (8) | 537.18 → 465.78 (10) |

Every timed build ran and passed its checksum, search or field extraction
check. Products matched byte for byte on Linux and after excluding Mach-O
UUID and signature on macOS. Excluded a preliminary Mac comparison with
different compiler build settings. Both measured Mac compilers used the
same seed and split build settings. The machine was heavily loaded.
Linux used Clang 18.1.3, so startup costs may differ on Clang 23.

A follow-up restricted prelaunch to Apple silicon. Driver, cache, target
and prelaunch checks and 202 compiler tests passed on Linux with this guard.
Mac prelaunch checks and Go test lint passed. Keep the existing driver.
Only kawk showed a convincing direction on this Mac. Repeat on quiet
Apple silicon before accepting the additional process lifecycle and
failure handling. The generated release build still exceeds 250 ms.

### Keep the Linux worker and partition limits

Ryzen 9800X3D, same three cases and toolchain as the startup trial.
One warmup per configuration followed by six rounds in rotating order.
Each of 210 builds ran with its corresponding output check. Warm runtime,
no application cache. Medians in ms.

| Stock worker cap | 8 | 10 | 12 | 14 | 16 |
| --- | ---: | ---: | ---: | ---: | ---: |
| Scale 1 debug | 107.53 | 104.18 | 104.10 | 103.07 | 103.04 |
| Scale 1 release | 522.38 | 518.85 | 366.51 | 400.06 | 312.98 |
| krg release | 214.02 | 222.61 | 223.07 | 229.90 | 218.16 |
| kawk release | 379.04 | 342.81 | 326.90 | 321.29 | 307.55 |

Tried twice as many partitions as workers in a scratch compiler. Scale 1
took 361.35 ms at 10 workers and 338.76 at 16 versus 307.87 on stock
16. To isolate partitioning, held the object queue at 16 workers and
varied the release plan ceiling independently in the same compiler.

| Partition ceiling | 16 | 20 | 24 | 28 | 32 |
| --- | ---: | ---: | ---: | ---: | ---: |
| Scale 1 release | 308.28 | 346.54 | 321.83 | 332.79 | 346.17 |
| krg release | 222.44 | 223.68 | 231.09 | 217.16 | 232.33 |
| kawk release | 312.28 | 313.64 | 313.67 | 318.02 | 318.79 |

Separate execve traces counted Clang IR invocations. Scale 1 reached
every ceiling. kawk stopped at 17 and krg always used nine. The krg
spread illustrates run variability. Neither sweep justifies a change.
Next investigate work inside the slowest unit before adding more jobs.

### Inliner trials and checked constant shifts

Ryzen 9800X3D, Linux Clang 18, eight alternating pairs after two warmups.
A wrapper added the LLVM flag only to IR jobs in both driver trials.
The generated scale-one program chained 2,000 iterations. krg searched
250,000 records for `[0-9]+333`, and ksort sorted the same records.
All outputs matched. Medians in ms, build / execution.

| Workload | Default | Module inliner | Default in second series | Inline deferral |
| --- | --- | --- | --- | --- |
| Chained | 314.31 / 129.84 | 332.22 / 129.37 | 310.07 / 129.46 | 316.80 / 129.94 |
| krg | 228.00 / 25.91 | 194.12 / 28.36 | 237.19 / 26.30 | 232.74 / 26.07 |
| ksort | 227.08 / 18.09 | 205.61 / 18.02 | 228.65 / 17.69 | 230.12 / 17.71 |

Reject both changes. The module inliner lost all eight krg execution
pairs and all eight generated builds. Deferral gave no consistent gain.

Instead share the existing literal shift proof between effect reporting
and LLVM emission. Only a nonnegative literal below the operand width
can bypass the count guard. A left shift still checks for lost bits.
The compiler still reports dynamic source effects after inlining.

On 7b69b095 with the same compiler seed, emitted release LLVM shrank by
5,349 bytes for Base64, 9,865 for decimal arithmetic, 8,727 for PNG and
8,653 for compression. These and decimal text and bit streams matched
golden output in debug and release. The original scale-one workload lost
only three guards (667 bytes). Eight paired chained, krg and ksort builds
took 301.59 → 304.83, 220.83 → 225.02 and 220.77 → 220.54 ms. All three
release executables matched their baselines byte for byte in a separate
check. No release speedup claimed. The compiler itself differed from the
old compiler's output, so stopped that timing series and verified the new
stage 2 and 3 executables matched. All 202 compiler tests passed on Mac
and Linux, plus native shift traps on both and the Linux effects corpus.

Twenty alternating debug pairs after two warmups produced matching
outputs for Base64 (55.31 → 55.46 ms), decimal arithmetic (46.21 →
46.04), PNG (44.69 → 44.81) and compression (42.09 → 42.69). Keep
the simpler generated control flow. These runs show no consistent
debug build improvement either.

### Full-suite throughput with paired rounds

The harness now computes one equal-weight geometric mean of the 13
primary release Kern/C ratios per round using raw times, then calculates
the interval across rounds. Incomplete pairs and inconsistent results
cannot silently improve the score. See [protocol](../../bench/PROTOCOL.md).

Linux Ryzen 9800X3D, Clang 18.1.3 (lock 23.1.4), self-hosted stage 3
from 7b69b095 plus the ab840fb4 compiler change. Seven rotating rounds
of `go run ./bench/harness -kern-bin "$PWD/stage3" -lang c,kern -runs 7`,
round-start one-minute load 1.09–1.31. Full-suite throughput was **1.492×
C** (95% CI 1.473–1.510). All 13 primary release workloads cleared the
0.90 throughput threshold. The lowest were buffer pool 0.92 (0.91–0.93)
and hash table 0.95 (0.94–0.97). A separate seven-round C/Go/Kern run
also cleared the throughput thresholds. Thread pool, lock-protected map
and lock-free queue averaged 70.1, 95.4 and 1047.1 Mops/s against Go
1.27.3 at 42.9, 42.5 and 593.6. Neither run included Blood or Rattle.

B-tree peak RSS missed the 1.10 limit at 1.24 (1.23–1.24). Release
layout probes on Linux and M4 Pro found a 312-byte C node and a 376-byte
Kern node plus 8-byte slot metadata. Sixteen generation-checked handles
add 64 bytes compared with C's plain indices. The resulting 384/312
ratio predicts much of the gap. Retain stale-handle detection.

### Tagged returns and the queue consumer

The Linux Clang 18 optimizer kept an aggregate phi and a branch on a
constant in the inlined consumer loop. In scratch LLVM, freezing the
payload separately left that branch in place. Returning the tag directly
and writing the aggregate through a separate pointer removed it but lost
67/100 rotating comparisons (7.59 → 7.72 ms). A plain result pointer
retained the branch and took 7.36 ms. These were isolated LLVM trials,
not default builds. Every timing checked 8,000,000 operations and checksum
9933137394116826624.

In the compiler's existing direct-call bulk pass, tried routing 16-byte
tagged returns through caller storage in optimized builds. Saving LLVM
with `--emit-llvm` disables the usual object path. Separate that result
(7.66 → 7.44 ms, 77/100) from ordinary release builds. On ordinary builds
the queue took 7.62 → 7.52 ms (19/30), its full-ring variant took 7.61 →
7.40 (25/30), and buffer pool took 119.64 → 117.67 (26/30). All other
primary benchmark binaries matched byte for byte.

Two independent 32-pair sweeps of all 12 krg cases verified status and
output against the original release executable. The corpus combined
generated logs and a copy of std, tools, tests and selfhost. Dense literal
search regressed in both sweeps (30.89 → 31.22 and 30.89 → 31.23 ms,
5 and 4 wins). Rejected the broad rule. The first eight krg build pairs
also looked slower but 30 more were inconclusive (220.47 → 222.45 ms,
14 wins).

Then restricted the trial to exactly one direct call site. On ordinary
release builds it produced the same queue binary as the broad rule
and the original buffer pool binary. Two sets of 100 alternating queue
pairs starting in opposite orders took 7.59 → 7.40 (75 wins) and 7.76 →
7.50 ms (75 wins). Neither showed a penalty in median per-run p99.
Two more 32-pair krg sweeps and an 80-pair follow-up did not reproduce
the earlier dense search loss. Chained generated output, krg search
and ksort results agreed. Thirty krg build pairs took 224.16 → 221.08 ms
(17 wins).

Additional checked application runs changed the decision. In 32 pairs
kq filtered 200,000 records in 23.93 → 25.29 ms and ksim ran the seeded
mmc simulation to time 10,000 in 5.07 → 5.23 ms. ksearch and kvm moved
by less than 1%. Reversing the starting order for 80 more pairs put kq
at 24.04 → 23.97 (42 wins) but confirmed the ksim regression at 4.86 →
5.01 (10 wins). Leave the existing return convention in place. A more
promising direction is to remove intermediate aggregate control flow
inside the caller without changing the calling convention.

## 2026-12-31 · One LLVM process for split Linux debug builds

Opt in with KERN_LLVM_BATCH pointing at the built worker. Each thread
owns its LLVM context and target machine. Keep Clang as the default and
retry through it on helper or direct-link failure. Release and persistent
cache builds stay on their existing paths.

Linux Ryzen 9800X3D, LLVM and Clang 18.1.3, sources based on 80e62c09.
Replaying 16 debug units alone took 51.70 → 43.90 ms (15/15 wins).
The first integration lost time on ksort (48 → 55 ms) and kawk
(86 → 91 ms). Driver timeout polling slept up to 10 ms. Moving the
15-second alarm into the one-shot worker lets pipe closure wake the
driver immediately.

Clean debug wall medians with a warm runtime, fresh output and no project
cache, two warmup pairs then 20 alternating pairs. Executed each output
outside the timed region and compared stdout.

| Input | Clang ms | Batch ms | Batch wins |
| --- | ---: | ---: | ---: |
| Generated scale 1 | 104.76 | 96.99 | 19 |
| krg | 72.50 | 69.77 | 19 |
| kawk | 86.22 | 82.68 | 13 |
| ksort demo | 48.35 | 46.73 | 17 |

A separate trace showed one batch and ld consuming all 16 batch objects.
The generated checksum matched, and an overflow variant produced identical
trap JSON and exit status 134. The unconfigured compiler preserved the
baseline executable byte for byte. Linux debug and release compiler suites
passed 202 tests each. The helper passed on macOS as well. Compiler
integration remains Linux x86-64 only. The debug median clears 100 ms
under these conditions with little headroom. Cold runtime, the locked
LLVM version and other architectures need separate measurements.

### Empty runtime cache and Darwin follow-up

Repeated the Linux comparison with a new XDG_CACHE_HOME per build,
checking for a runtime object and running each output. After two warmup
pairs, 12 alternating pairs gave generated 145.24 → 141.17 ms (12 wins),
krg 107.12 → 106.60 (8), kawk 115.88 → 113.91 (10), and ksort demo
100.16 → 97.49 (12). This empties the Kern cache only. Building runtime
support still keeps three cases over 100 ms.

Tried the same worker in an isolated M4 Pro build via the Mach-O link
path. Confirmed a 14-unit worker invocation on the generated input.
After two warmups, 14 alternating warm-runtime pairs with matching
stdout gave generated 132.52 → 124.64 ms (7 wins), krg 89.91 → 91.42
(3), kawk 118.19 → 115.11 (8) and ksort -r 91.63 → 86.25 (6).
The lower medians were inconsistent within pairs. Leave Darwin unchanged.

## 2026-12-31 · Compile Linux x86-64 debug runtime parts concurrently

An empty-cache process trace showed runtime compilation ending after
all application objects. Just enabling the existing release partitioner
had little effect. A second trace showed it still built one object because
debug preprocessing kept absolute markers. Normalize hosted markers
for non-DWARF Linux x86-64 debug builds too, keeping expanded literals
and system header paths intact. Pass the actual build mode to each
part and cache lookup. Reserve the LLVM queue when an early launch has
no final unit count yet so an explicit job cap can prevent extra jobs.

Ryzen 9800X3D, Clang 18.1.3, same Linux snapshot as the batch experiment.
Default compiler path with no worker, no project cache and fresh outputs.
Cold used a new XDG_CACHE_HOME per build and checked for a published
runtime entry. Two warmup pairs then 12 alternating cold pairs per input
except the tiny print program (32). Ran each binary and checked stdout
outside timing. Warm follow-up used 32 pairs starting in reverse order.

| Input | Empty runtime cache ms | Cold wins | Warm runtime ms |
| --- | ---: | ---: | ---: |
| Print 42 | 101.91 → 79.07 | 32/32 | 40.18 → 40.42 |
| Generated scale 1 | 146.35 → 126.79 | 12/12 | 105.05 → 105.20 |
| krg | 108.08 → 88.15 | 12/12 | 72.47 → 72.96 |
| kawk | 117.36 → 105.75 | 12/12 | 86.27 → 86.07 |
| ksort demo | 100.00 → 79.04 | 12/12 | 48.70 → 48.68 |

Warm medians moved by less than 0.5 ms in either direction. The first
warm sweep (12 pairs) had kawk up 1.57 ms. No consistent warm win.
The longer sweep completed remotely and wrote all five rows. The SSH
client stalled on exit, so the tiny cold comparison was rerun separately.

With the optional batch worker on both sides, another 12 cold pairs
each gave generated 140.94 → 120.86 ms, krg 104.76 → 86.95, kawk
114.52 → 100.69 and ksort 97.89 → 76.95. All 48 pairs improved.
Generated and kawk still miss the 100 ms target with cold support.

Linux passed 202 debug compiler tests with zero live allocations across
203 reports, identical overflow diagnostics and status, and correct output
under a four-job cap and DWARF. Cache and parallel codegen tests passed
on Linux and M4 Pro. Extended Linux debug coverage checks shared mutable
state, corruption recovery, job flags, warnings and whole-file fallback.

## 2026-12-31 · Store the first two syntax children inline

Temporary Linux timestamps put loading through the start of name
resolution at 10.64 ms for scale one, 4.20 for krg and 6.33 for kawk
(medians of nine after warmup). Each was the largest frontend interval.
Two children and a count fit in the space previously used by a vector.
A third child moves the second and subsequent indices into a parser-owned
vector. Keep nil slots. Group kind and flags to remove padding.
A flat arena with geometrically growing ranges lost all 16 compiler
check pairs against the initial inline version (89.86 → 92.30 ms).
Five Linux compiler checks gave median peak RSS 146604 → 127528 KiB
for baseline versus final.

Separate check --human processes, 20 alternating pairs after two warmups,
same inputs per host and identical status and output. Medians in ms.
Linux used the fixed point and M4 Pro used the first candidate build.

| Input | Ryzen 9800X3D | Wins | M4 Pro | Wins |
| --- | ---: | ---: | ---: | ---: |
| Scale one | 21.05 → 17.72 | 20 | 22.50 → 20.59 | 20 |
| krg | 9.84 → 8.45 | 19 | 11.69 → 11.13 | 20 |
| kawk | 14.16 → 12.38 | 20 | 17.99 → 16.81 | 20 |
| ksort | 6.07 → 5.38 | 19 | 8.61 → 8.33 | 16 |
| Compiler | 108.58 → 86.66 | 20 | 90.15 → 82.64 | 20 |

Clean debug builds with warm runtime, default Clang, no application
cache or optional worker. Ran every output. Linux 12 alternating pairs
after two warmups gave scale one 104.58 → 99.46 ms (12 wins), krg
72.77 → 71.57 (10), kawk 88.05 → 85.32 (6), ksort 48.77 → 47.84 (9).
M4 Pro 14 pairs in the same order gave 126.06 → 125.36 (6), 108.29 →
94.35 (10), 119.36 → 108.00 (9), 93.28 → 85.38 (12). Mac variance
was high. Only Linux crossed 100 ms on the generated median.

Linux release medians over eight pairs were 304.00 → 303.55, 210.81 →
223.69, 310.65 → 308.61 and 220.00 → 219.20 ms respectively. Another
32 krg pairs starting in reverse order gave 221.67 → 225.52, 16 wins.
A small release penalty remains possible. All four Linux applications
matched byte for byte in each mode. Keep this for the consistent check
and memory improvements. LLVM still dominates release builds.

Linux and Mac passed parser and span parity, recovery, LSP completion,
signature and recheck tests. Both reached identical stages two and
three and passed 203 debug compiler tests with 204 zero-live reports.
Linux passed 203 release tests. Local isolated bootstrap and hosted
inventory passed. The M1 Pro was not measured in this round.

## 2027-01-01 · Release object and repeated-copy experiments

Linux Ryzen 9800X3D, LLVM 18.1.3, parser fixed point from the previous
round. Detailed Clang traces for the 16 generated units ranged from 181
to 321 ms. Two units tied at 321 ms. Their optimizer spans were 231
and 220 ms, including InstCombine 67 and 44 ms and dead-store elimination
20 and 17 ms. These are overlapping work intervals in an instrumented
build. The longest krg and kawk units took 211 and 273 ms.

Replayed only the saved IR jobs in parallel. One warmup then 12 measured
rounds rotating the first configuration. Object wall medians in ms.

| LLVM 18 setting | Scale one | krg | kawk |
| --- | ---: | ---: | ---: |
| Default | 246.18 | 184.04 | 270.70 |
| DSE definitions per block 192 | 243.03 | 191.59 | 267.39 |
| DSE walk limit 25 | 247.44 | 191.74 | 270.30 |
| DSE scan limit 30 | 246.24 | 175.90 | 269.92 |

The definition cap won 11/12 generated pairs and changed all 16 objects.
All krg and kawk objects were byte-identical under that cap. Tried the
cap in a Clang wrapper for application IR only. Separately tried emitting
llvm.memcpy.inline for disjoint repeated-array prefix copies up to 128
bytes. Two warmup pairs then 12 alternating pairs per experiment, clean
release builds with warm support. Build / execution medians in ms.

| Input | Default | Definition cap | Default again | Inline copies |
| --- | ---: | ---: | ---: | ---: |
| Chained generated | 310.24 / 129.61 | 307.65 / 129.56 | 302.38 / 129.66 | 307.06 / 129.88 |
| krg | 221.19 / 25.66 | 227.48 / 26.13 | 222.86 / 26.33 | 212.59 / 26.28 |
| ksort | 226.46 / 17.74 | 226.02 / 17.43 | 220.30 / 17.37 | 219.85 / 17.89 |

Matched the 2,000-iteration chained checksum 5766898876780806889, regex
matches and sorted output on 250,000 records. The copy trial changed 20
calls in a separate whole-module IR check. All three ordinary split
executables matched byte for byte in follow-up comparisons, so the ksort
timing difference cannot establish slower generated code. Reject both
trials. The compiler and LLVM defaults stay unchanged. At 246 ms for
objects alone, the generated clean build needs a substantial reduction
in optimizer work to leave room for checking and linking under 250 ms.

## 2027-01-01 · Forwarding single definitions across blocks

Linux 9800X3D, Clang 18, parser fixed point. The earlier same-block
experiment missed many parameter uses. In saved split IR, tried replacing
loads directly with their input value when the only references were the
allocation, one store and later loads. This textual experiment is an
estimate of potential savings. It does not prove dominance or equivalence.

Object generation medians in ms, 12 alternating pairs after two warmups,
excluding rewriting. Generated debug IR shrank from 4,827,745 bytes to
4,254,734 and release from 5,649,000 to 5,007,192.

| Input | Debug | Wins | Release | Wins |
| --- | ---: | ---: | ---: | ---: |
| Generated | 52.95 → 49.17 | 12 | 248.56 → 244.04 | 11 |
| krg | 46.76 → 41.78 | 11 | 176.97 → 191.26 | 5 |
| kawk | 47.47 → 44.72 | 11 | 269.03 → 269.71 | 7 |

A separate debug compiler prototype retained instruction numbers via
freeze for simple scalar reads. Excluded borrowed and addressable
storage, DWARF, closures and functions unpacking variants. Generated
allocas dropped from 8,169 to 3,940. Across 12 alternating pairs after
two warmups, full debug builds with warm runtime took 100.07 → 100.67
ms generated, 71.34 → 73.79 krg, 84.86 → 84.00 kawk and 47.72 → 47.78
ksort. A 200-iteration varying-seed chain then ran in 31.50 → 33.43 ms,
losing eight of eight pairs. Reject this implementation.

Separated the effects by compiling once per variant with the direct
textual substitutions, then executing 24 alternating pairs after two
warmups. Compared the chained checksum (13770469575284931057), regex
results and sorted output against the expected records on 250,000 lines.
No freeze instructions were added in this series. Medians in ms.

| Forwarded values | Chained | krg | ksort |
| --- | ---: | ---: | ---: |
| All eligible | 32.46 → 32.66 | 78.82 → 76.30 | 29.86 → 28.24 |
| Parameters only | 31.72 → 33.80 | 79.74 → 72.67 | 29.90 → 28.95 |
| Locals only | 31.86 → 31.46 | 79.50 → 80.29 | 30.10 → 29.34 |

Parameters alone lost all 24 chained pairs, even with a three- or
six-load cap. Single-load parameters gave little benefit. The generated
slowdown can occur without freeze. Keep current storage and codegen.

## 2027-01-01 · Check isolated function additions and deletions

A top-level function insertion shifts later syntax nodes. Rebuild the
declaration index and type headers and check the entire edited file.
Skip other bodies only after a successful cached check, with one changed
file, an exact match outside the function and trailing whitespace, and
no mention of its name in any other file. Even a comment can cause a
conservative miss. Budget and instance-sensitive programs still fall
back. This does not reuse a stale declaration index or affect codegen.

Ran bench/dev/selfhost_check_edits.py for ten alternating pairs per
project against the prior release-mode stage 3. Median wall time in ms
for adding a function. Every edit and revert compared diagnostics.
Reverts are excluded from the timings.

| Project | Linux x86-64 | M4 |
| --- | ---: | ---: |
| krg | 4.04 → 1.36 | 4.32 → 1.69 |
| Forge | 3.41 → 1.13 | 3.69 → 1.43 |
| kcache | 3.55 → 3.48 | 3.73 → 3.74 |
| Compiler | 47.14 → 8.12 | 46.06 → 8.81 |

All pairs improved except on kcache, where timings were mixed. Compiler
body edits remained near 0.39 ms on Linux and 1.27 ms on M4. Rebuilding
headers still leaves compiler function additions above the 5 ms goal.

Both hosts passed the self-hosted debug suite (204 tests) and the Go
TestSelfhostDev group. A new differential case checks failed insertions,
repairs, edits after node renumbering and deletion of an imported function
against fresh checks.

Follow-up profile on 9ab84de0, with temporary timestamps in a scratch
compiler. Medians in ms over eight insertions and eight reversions.
These include timer and stderr overhead and come from a separate run.

| Phase | Linux x86-64 | M4 |
| --- | ---: | ---: |
| Request through graph preparation | 1.27 | 3.83 |
| Isolation proof including name search | 0.53 | 0.50 |
| Resolve graph | 1.31 | 1.87 |
| Initialize typing | 1.60 | 1.13 |
| Check typed program | 1.92 | 1.99 |
| Replace snapshot | 0.03 | 0.05 |

Even a free name lookup would save at most half a millisecond here.
Investigate reusing the initial file scan on fallback and retaining
unaffected module signatures across index changes.

## 2027-01-01 · Reuse verified source reads on dev check fallback

A structural edit could make the checker read the entire project twice
in one request. Pass the completed byte scan to the ordinary loader for
that request only. Mark all changed slots before comparing declarations.
Reuse an unchanged user tree only at the same position and path, with
the same sibling module filter. Rebuild the graph and check module IDs.
A failed scan, overlays and watch snapshots keep their existing paths.

Ran bench/dev/selfhost_check_edits.py for 24 alternating pairs against
9ab84de0, comparing replies on edits and reversions. Median function
insertion times in ms.

| Project | Linux x86-64 | M4 |
| --- | ---: | ---: |
| krg | 1.33 → 1.32 | 1.93 → 1.81 |
| Forge | 1.11 → 1.06 | 1.43 → 1.35 |
| kcache | 3.45 → 3.47 | 4.12 → 4.18 |
| Compiler | 6.57 → 6.44 | 9.36 → 7.81 |

Compiler insertions improved in 23/24 Mac pairs and 16/24 Linux pairs.
The Linux gain is small. Compiler body edits were essentially unchanged.
A second trial included standard library files outside the core prelude.
It gave similar paired compiler results (10.08 → 8.19 on Mac and
6.58 → 6.40 on Linux), with mixed small-project results. Kept the
simpler user-only version to avoid special cases for prelude filtering.

Both machines passed 204 debug tests with zero reported live allocations,
the TestSelfhostDev group and byte-identical compiler rebuilds. The new
53-file regression compares diagnostics against fresh checks after an
early structural edit plus a later type error, a rejected module paired
with a syntax error, and repairs.

## 2027-01-01 · Lazy zero initialization for aggregate vectors

First tried reserving symbols and labels for exactly the declaration
count plus the sentinel. Compiler function edits in 32 pairs moved from
6.465 to 6.477 ms on Linux and 8.482 to 8.348 ms on M4. Exact capacity
also leaves no room for the next edit's local symbols. Dropped it.

The checker resizes its call metadata vector to one record per syntax
node. Extend the hosted release allocator shortcut to an explicit IR
Zero for aggregate elements. The old capacity must be zero. A vector
that retained its storage after a clear or shrink still runs the fill
loop. Reallocation keeps the old prefix. Debug, Wasm and freestanding
generation stay unchanged.

Compared two builds from the same sources, one generated by the old
backend and one by the new backend. 32 alternating pairs from
bench/dev/selfhost_check_edits.py with matching diagnostics on all edits
and reversions. Function addition medians in ms.

| Project | Linux x86-64 | M4 |
| --- | ---: | ---: |
| krg | 1.305 → 1.309 | 1.792 → 1.744 |
| Forge | 1.066 → 1.134 | 1.537 → 1.405 |
| kcache | 3.506 → 3.459 | 3.961 → 3.999 |
| Compiler | 6.228 → 6.013 | 8.205 → 7.551 |

Compiler additions improved in 23/32 pairs on each host. Repeated the
Mac trial because an unrelated test suite saturated the first run.
Linux syntax-error replies on the compiler slowed from 0.288 to
0.307 ms (1/32 faster). A separate Linux check of selfhost/main.kern
in fresh processes took 86.10 → 86.17 ms in 24 pairs. Median peak RSS
fell from 127610 to 126240 KiB. Small programs showed no consistent win.

Built bench/bvh/traversal.kern with picking.kern's mesh generator using
the previous and updated release compilers. Compared all output bytes
on 30,000 triangles, 64 rays and one piece per triangle. Process wall
time includes building the BVH and validating picks. Linux improved in
36/36 pairs, then 46/48 on repetition. Repeat medians in ms for torus,
terrain and soup were 117.97 → 114.14, 123.37 → 120.24 and 206.37 →
202.71. Mac results were mixed in both runs (repeat 104.22 → 100.08,
118.56 → 120.81 and 207.60 → 207.75).

Both hosts rebuilt the compiler byte-identically and passed 204 compiler
tests in each of debug and release plus the Go dev, checked loop, checked
sum and zero resize tests. New coverage includes a mixed-field record,
shrink and regrowth, cleared storage and a nonzero fill.

## 2027-01-01 · Check a new helper and its callers together

Adding an isolated function already avoided checking unrelated bodies.
Putting a call in an existing function in the same edit lost that reuse.
Compare the unchanged bytes between body spans, allowing one added or
removed top-level function across the edited files. Rebuild the index
and check all edited files in full. An unchanged file mentioning the
helper, changed initializer or changed signature still forces the usual
fallback. Budget and generic specialization guards remain in place.

Added a helper-and-call case to bench/dev/selfhost_check_edits.py.
The first 16 alternating pairs against 5ac3049e took 46.02 → 7.91 ms
on Linux and 47.47 → 7.81 ms on M4 for the compiler. Linux kcache
slowed from 3.44 to 3.64 ms, and Mac timings varied under load.

Repeat with 32 alternating pairs, medians in ms for adding and calling
a helper. All edits and reversions matched the prior compiler's replies.

| Project | Linux x86-64 | M4 |
| --- | ---: | ---: |
| krg | 3.99 → 1.34 | 6.67 → 2.86 |
| Forge | 3.36 → 1.14 | 9.59 → 4.20 |
| kcache | 3.48 → 3.52 | 4.39 → 4.35 |
| Compiler | 46.85 → 8.00 | 49.38 → 8.91 |

Compiler helper edits improved in every pair. Single function additions
on Linux took 5.85 → 5.90 ms for the compiler. The instance-sensitive
kcache workload still needs a full check and remains slightly slower
on Linux (10/32 helper wins). Mac timings remain noisy.

Both hosts passed 205 debug and release compiler tests, byte-identical
self-rebuilds and the Go development, checked loops, checked sum and
zero resize groups. Cross-file tests compare incremental diagnostics
against clean checks on wrong arguments, repair and removal.

## 2027-01-01 · Use typed generic obligations for warm body checks

The previous kcache fallback came from syntax. Its generic functions
clone a Shared handle and zero a fixed byte buffer. Neither operation
requires checking concrete substitutions. Save the checker's actual
instance requirement in the development snapshot instead of tracking a
possible requirement per file. Preserve the conservative answer for
skipped bodies and numeric-only checks. If a changed body introduces
a new instance requirement, discard the scratch work and check again
with the complete graph. Structural edits keep the conservative path.

Compared against 04b8857d with 32 paired rounds in
bench/dev/selfhost_check_edits.py. Median body edit times in ms.

| Project | Linux x86-64 | M4 |
| --- | ---: | ---: |
| krg | 0.163 → 0.151 | 0.362 → 0.362 |
| Forge | 0.108 → 0.107 | 0.335 → 0.324 |
| kcache | 3.498 → 0.265 | 3.934 → 0.500 |
| Compiler | 0.434 → 0.405 | 1.316 → 1.317 |

All kcache body pairs improved on both hosts. A first version that
kept scanning generic bodies also won all 20 pairs but repeated work
already covered by the semantic check. Compiler helper additions still
cost 5.82 ms on Linux and 7.58 ms on M4. Forge helper additions moved
1.101 → 1.115 ms and 1.397 → 1.402 ms. All replies matched the prior
compiler on success and diagnostics.

Both hosts passed byte-identical compiler rebuilds, 205 debug and
release compiler tests and the development, checked loop, checked sum
and vector resize groups. Repeated the focused generic tests three times
on each host, including a fixed zero changing to zero[T] through a relay,
a new deep copy with an unchanged Mutex caller, errors and repairs.

## 2027-01-01 · Structural edits in generic code

Use the previous type check to qualify single-helper edits even when
a changed file contains generic code. Check every changed body. If a
new operation requires concrete specialization, restore full resolution
and typing before lowering any caller. Keep the conservative fallback
for a prior specialization requirement or a potentially dependent
operation in an unchanged file.

Ran bench/dev/selfhost_check_edits.py against 21ff9abb for 16 alternating
pairs per edit, checking diagnostics on every edit and revert. Median
times in ms for adding a helper and calling it in the same edit.

| Project | Linux x86-64 | M4 |
| --- | ---: | ---: |
| krg | 1.301 → 1.305 | 1.734 → 1.640 |
| Forge | 1.116 → 1.115 | 1.430 → 1.397 |
| kcache | 3.429 → 1.632 | 3.834 → 1.995 |
| Compiler | 5.829 → 5.813 | 7.335 → 7.299 |

kcache improved in all pairs on both hosts for helper edits and for
standalone additions (3.425 → 1.596 on Linux and 3.999 → 1.967 on M4).
The cheaper Linux kcache body edit moved from 0.217 to 0.225 ms with
eight wins. Compiler structural edits still exceed 5 ms.

A negative control disabled the retry in scratch builds on both hosts.
Extracting a deep copy of a generic argument with an unchanged Mutex
caller produced INTERNAL at the caller instead of CONSTRAINT_UNSATISFIED
at the copy. The regression compares against a fresh check on extraction,
repair, a valid Box instantiation and a later caller change.

The local Go checker accepted selfhost/main.kern. Both hosts passed
byte-identical compiler rebuilds, 205 debug and release compiler tests,
and the development, checked loop, checked sum and zero resize groups.

## 2027-01-01 · Roll back only temporary types

The development checker interns temporary types while checking a body.
It rebuilt the entire lookup table if the edit added even one type.
Remove the temporary entries in reverse order instead. Growth reinserts
in increasing ID order, so no older probe chain can depend on a later
entry. The arena and the original type IDs survive unchanged.

Added a local array type edit to bench/dev/selfhost_check_edits.py.
24 alternating pairs against f932bebb, medians in ms. All diagnostics
matched through edits and reversions.

| Project | Linux x86-64 | M4 |
| --- | ---: | ---: |
| krg | 0.151 → 0.142 | 0.378 → 0.368 |
| Forge | 0.111 → 0.109 | 0.324 → 0.314 |
| kcache | 0.228 → 0.224 | 0.407 → 0.405 |
| Compiler | 0.480 → 0.377 | 1.290 → 1.256 |

Compiler local types improved in 24/24 Linux and 14/24 Mac pairs.
This targets body edits. The Linux helper median stayed at 5.83 ms.
Mac standalone additions moved 7.09 → 7.22 ms (9/24 wins).

A separate trial sized the type arena and table from declaration counts.
In 24 pairs fresh compiler checks moved 88.57 → 87.56 ms on Linux
and 82.32 → 82.86 ms on M4. Peak RSS rose slightly on both. Rejected
the estimate. A scratch profile of 16 compiler additions and reversions
put the median resolution walk at 1.01 ms Linux and 1.57 ms M4, and
signature collection at 1.44 and 1.60 ms. Those are the larger remaining
costs of changing declarations.

Both machines passed byte-identical compiler rebuilds, 205 debug and
release compiler tests, and the Go dev, checked loops, checked sum and
vector resize groups. Added collision wraparound, growth, repeated ID
reuse and failed edits followed by repairs compared with fresh checks.

## 2027-01-01 · Reject unrelated locals before reading syntax

Compared with the compiler from `604f170a`. Keep the first and last
spelling bytes in the declaration's existing padding. Zero is an
unfiltered declaration. A tag match still requires exact comparison.
The regression test resolves both `start` and `short` in the same scope.

Two rejected trials informed this change. Pooling module name storage
moved fresh compiler check medians from 87.92 to 88.65 ms on Linux and
78.40 to 78.04 ms on M4 with little RSS change. Filtering locals by
first byte alone penalized common prefixes (14.24 → 15.02 ms on Linux,
18.50 → 20.10 on M4).

Fresh process medians in ms over 24 alternating pairs, with identical
exit status and output. The two stress cases each declare 32 functions
with 512 successive locals using the preceding value, either named
`local0` through `local511` or prefixed with cycling letters.

| Check | Linux x86-64 | M4 |
| --- | ---: | ---: |
| Common prefix | 14.49 → 11.51 | 17.05 → 13.54 |
| Varied prefix | 13.76 → 10.58 | 16.80 → 13.20 |
| Compiler | 89.29 → 86.65 | 77.61 → 76.58 |

Both stress cases improved in every pair. Compiler checks improved in
18/24 Linux and 23/24 Mac pairs. Warm compiler helper edits in
`bench/dev/selfhost_check_edits.py` moved 5.864 → 5.748 ms on Linux
and 6.804 → 6.724 ms on M4. Neither meets 5 ms.

The initial 24 Linux pairs had mixed results on smaller programs,
including kawk 12.36 → 12.71 ms. A separate 60-pair repeat showed
small differences for krg, kawk and ksort respectively. Linux medians
were 8.86 → 8.77, 12.56 → 12.45 and 5.38 → 5.27 ms. M4 medians were
10.42 → 10.37, 13.77 → 13.70 and 7.19 → 7.13 ms.

Both hosts reproduced their compiler binary byte for byte, passed
206 tests in each of debug and release with zero live debug allocations,
and passed focused resolver, diagnostic recovery, LSP, dev and checked
loop, sum and resize suites. Optional LLD tests skipped on both hosts,
link-plan recovery on Mac and Mac launch tests on Linux.

### Global name lookup follow-ups

Rejected two independent trials against `19e8dd08` (24 alternating
pairs each). Combining the duplicate probe and insertion moved compiler
helper edits from 5.902 to 5.794 ms Linux and 7.367 to 7.259 ms M4.
Linux fresh compiler checks moved 86.59 → 87.62 ms and local type edits
lost all 24 pairs (0.371 → 0.422 ms), even though the latter path does
not need a global insertion. Binary layout and host variance may matter.

Replacing remainder with a mask for power-of-two buckets left Linux
helper edits at 5.827 ms and fresh compiler checks lost 19/24 pairs
(85.47 → 87.69 ms). Mac fresh checks moved 76.70 → 76.49 ms. Keep
the simpler table. Signature collection costs more than the entire
global insertion phase and is a better next target.

## 2027-01-01 · Generic signature checks

A nominal type such as `Vec[T]` built a substitution vector and scanned
all global bounds for each argument, even when the vector's element
parameter had no constraints. Record global bounds as they are added,
including capability requirements. Method-specific clauses still go
through the separate scope check. Build the complete substitution on
the first constrained parameter, since it may reference earlier ones.
Check arity, storage and closures even without a substitution.

Against the compiler from `19e8dd08`, a flag alone moved fresh compiler
checks 85.81 → 88.86 ms Linux and 78.71 → 78.03 ms M4. A one-argument
shortcut helped generic-heavy inputs but only handled one arity.
An unconditional prepass penalized small Linux checks (kawk 12.71 →
13.37 ms). The final version stops at the first constrained parameter.

24 alternating pairs, median ms. Fresh checks matched status and output.
Warm edits used `bench/dev/selfhost_check_edits.py`.

| Workload | Linux x86-64 | M4 |
| --- | ---: | ---: |
| krg | 8.56 → 8.49 | 10.44 → 10.43 |
| kawk | 12.48 → 12.49 | 13.93 → 13.80 |
| ksort | 5.55 → 5.53 | 7.46 → 7.34 |
| Compiler | 85.90 → 86.45 | 78.40 → 78.70 |
| Warm compiler helper | 5.757 → 5.746 | 7.087 → 7.002 |
| 1,500 signatures with Vec[T] | 7.56 → 6.08 | 9.60 → 8.52 |
| 1,500 signatures with Vec[usize] | 7.43 → 6.11 | 9.57 → 8.50 |

The signature stress cases improved in 47/48 Linux and 48/48 Mac
pairs. Ordinary workloads show little change. Structural edits still
exceed 5 ms. Constrained parameters still scan all bounds.

Repeat with `bench/dev/selfhost_frontend.py --signatures 3000 --rounds 12`
and the two compiler paths. Generic and concrete checks improved 26.3%
and 25.0% on Linux, 21.9% and 23.6% on M4. Compiler checks were 0.7%
and 0.5% slower respectively. Emitting identical LLVM took 1.2% less
time on Linux and 1.0% more on M4. Retain the change for the scaling
improvement on unconstrained applications of generic types.

Both hosts passed byte-identical compiler rebuilds, 206 debug and
release tests with zero live debug allocations, and focused dev, LSP,
type corpus, resolver, access, capability, generic and interface groups.
Platform-specific skips matched the preceding run. The extra diagnostics
tests passed before and after. For a closure in a generic field, both
drivers report two storage errors. The self-hosted JSON orders them by
source position and Go reports the inner error first. This predates the
change. The Go parity helper stops at the first failing engine.

## 2027-01-01 · Check single-file helper extraction with cached signatures

The old declaration fallback rebuilt the index and type environment
even when adding a helper with a new name. For eligible `dev --stdio`
checks, place the new declaration in the temporary suffix and expose
it in its module during resolution. Remove the name before leaving
resolution. Check the new signature before any edited body, including
callers that precede the declaration. Roll back temporary symbols, loans
and types. Keep the indexed baseline intact and retain one additional
tree for exact repeats and to reuse the proof that the name was
absent. Any transition through the project loader invalidates it.

Require one changed source, matching headers and initializers, and no
occurrence of the name in any previous source. Decline test files,
entry points, generics on the helper, contracts, budgets, capabilities,
externs and releases. New specialization requirements, resolution and
signature errors retry through the graph path. A regression test found
that inserting a helper between a property directive and a test detached
the directive. The prototype missed both errors. Test files now always
go through test discovery for this change.

Compared with `b6bee79c` using `bench/dev/selfhost_check_edits.py`,
24 alternating pairs per workload. Median elapsed ms to add a function
and call it, then total ms for six requests measured separately with
`--helper-sequence` (extract, repeat, change body, type error, repair,
undo). Each request compares success and diagnostics across sessions.

| Project | Linux helper | M4 helper | Linux sequence | M4 sequence |
| --- | ---: | ---: | ---: | ---: |
| krg | 1.221 → 0.259 | 1.313 → 0.426 | 3.053 → 0.796 | 3.950 → 1.925 |
| Forge | 1.039 → 0.208 | 1.166 → 0.375 | 2.570 → 0.634 | 3.474 → 1.727 |
| kcache | 1.521 → 0.329 | 1.568 → 0.482 | 3.793 → 0.951 | 4.467 → 2.059 |
| Compiler | 5.601 → 1.026 | 7.104 → 2.010 | 14.548 → 2.787 | 17.958 → 8.109 |

The sequence improved in 96/96 Linux and 94/96 M4 pairs. Standalone
compiler additions moved 5.737 → 0.835 and 6.426 → 1.893 respectively.
A preliminary run showed slower M4 comment checks (1.886 → 2.226 ms)
during other test activity. The final run measured 1.239 → 1.244 ms.

Initially every error forced a rebuild. The compiler sequence exposed
a type error regression from 0.425 to 6.464 ms Linux and 1.477 to
7.443 ms M4. Keep body diagnostics on the incremental path and retain
the last successful tree for repair. Final error medians were 0.413 →
0.447 and 1.264 → 1.288 ms. M4 follow-up modifications still cost
1.356 vs 1.278 ms as the checker reconstructs the helper signature.

On each host a separate differential run compared 145 successive
session requests with fresh checks, including 88 rejected programs.
All matched. It varied declaration order, recursion, argument and
return types, unresolved names, removal and repair. Committed tests
also exercise stale names, repeated invalid bodies, exact repair,
test discovery and running the changed program's tests. Both hosts
reproduced the release compiler byte for byte and passed 206 compiler
tests in debug and release with no live debug allocations.
Focused dev, type corpus, LSP, resolver, generic, capability, access,
checked loop, sum and resize groups passed. Optional LLD cases skipped
on both hosts, link-plan recovery on Mac and Mac launch tests on Linux.

## 2027-01-01 · Checking a generic helper in a sibling file

Warm dev checks can temporarily install one new function before resolving
callers across files and modules. Unconstrained type parameters use the
temporary type arena. The index reverts after the check. Only a complete
match of file identities and bytes can repeat a successful edit. Keep
those bytes instead of retaining all the new syntax trees. Constraints,
changed initializers, possible shadowing and new instance obligations
still use the conservative path.

The first attempt missed a blank line before the inserted declaration
and still took about 47 ms on the compiler. Allow whitespace immediately
around the insertion while comparing surrounding declarations exactly.

Ran bench/dev/selfhost_check_edits.py --split-helper against the previous
single-file implementation, alternating order for 24 pairs per project.
Times are median wall milliseconds from request to reply. The sequence
sums extraction, repeat, modification, error, repair and undo per round.
Diagnostics and success matched throughout.

| Project | Linux extraction | M4 extraction | Linux sequence | M4 sequence |
| --- | ---: | ---: | ---: | ---: |
| krg | 4.925 → 0.351 | 4.504 → 0.625 | 10.229 → 1.127 | 10.535 → 2.540 |
| Forge | 3.312 → 0.301 | 3.974 → 0.564 | 6.994 → 0.889 | 9.347 → 2.323 |
| Compiler | 45.081 → 1.533 | 47.879 → 3.120 | 92.673 → 4.412 | 103.733 → 14.626 |

All 72 sequences improved on each host. Temporary signatures still cost
time on subsequent edits. Compiler modifications rose from 0.726 to
0.880 ms on Linux and 2.327 to 2.661 on M4. Errors rose from 0.511 to
0.723 and 2.335 to 2.541 respectively. In the single-file control,
kcache sequences rose from 0.757 to 0.802 and 2.210 to 2.251 ms.
These measurements cover checking only.

Both hosts reproduced the compiler byte for byte, passed 206 internal
tests in each build mode with zero live debug allocations, and passed
the focused dev, LSP, types, resolver, generic, access, capability,
diagnostic, loop, sum and resize groups. Optional LLD cases skipped
on both, launch-specific tests on Linux and link-plan recovery on Mac.
The new cross-module test compares fresh diagnostics after caller-only
edits, signature changes, deletion, repair and private access.

## 2027-01-01 · Stable debug objects across declaration edits

Integrated the numbering and differential tests from 9849a81e and
3bb9614e against 4d65166b. Before debug object emission, assign surviving
functions and layouts their old slots where possible. Retarget references
including callbacks, destructors, sizes and the entry point. Names are
placement hints. Reuse requires identical text outside type definitions
and unchanged definitions of all types reachable from that text.

Ran [structural_edits.py](../../bench/dev/structural_edits.py) with
six alternating pairs after warmup. Medians in ms cover a warm affected
test request including execution. Each edit was reverted between pairs.
Compared replies and checked each edit and revert against a fresh session
in the first measured round. Linux used native Clang with eight objects.
M4 used JIT with the LLVM worker and 32 objects. The compiler workload
filters to one test. The two host columns measure different configurations.

| Applied edit | Linux native | M4 JIT |
| --- | ---: | ---: |
| krg body | 63.25 → 36.67 | 17.45 → 16.83 |
| krg helper | 72.78 → 65.59 | 57.43 → 22.42 |
| krg delete | 73.94 → 60.61 | 60.91 → 19.59 |
| krg generic | 71.00 → 55.92 | 56.51 → 17.88 |
| krg record | 70.46 → 40.09 | 57.34 → 15.74 |
| krg field | 71.75 → 75.54 | 57.08 → 30.60 |
| krg new test | 70.48 → 66.11 | 53.41 → 21.27 |
| Forge helper and test | 582.86 → 583.73 | 789.33 → 768.00 |
| Forge record and test | 582.65 → 580.97 | 776.37 → 753.78 |
| Compiler body | 601.26 → 661.39 | 229.98 → 186.99 |
| Compiler helper | 626.49 → 341.25 | 503.33 → 141.59 |
| Compiler generic | 629.34 → 342.03 | 507.04 → 142.46 |

Discarded the first Forge timings. The new test was in graph.kern so
only the existing 19 ran. Moved both edits into graph_test.kern and
reran with 20 tests required on insertion and 19 on revert. The harness
now checks test accounting separately from agreement between compilers.
Other test activity overlapped part of the Forge rerun. Small differences
there are inconclusive.

A four-pair Linux trial removed preferential placement of small functions
in the object holding location tables. It recovered the compiler body edit
(663.20 → 599.21) but lost much of the helper gain (344.51 → 574.52)
despite the same seven cache hits. Two krg body edits also rose from
36 ms to 58–63 ms. Kept placement. The cost of the slowest dirty unit
still matters more than the raw number of hits.

Both hosts reproduced the compiler byte for byte and passed 212 tests in
debug and release with no live debug allocations. Dev, trap, backtrace,
checked loop, sum and object reuse tests passed, including nested layouts,
closures, ownership and callbacks compared to fresh runs. JIT tests ran on
the M4. Platform-specific tests and optional LLD cases skipped where
unavailable. Go seed checking and lint of the tests package passed.

### Correction and verified worker timings

The original Linux 32-object comparison (compiler helper 520.24 → 180.32
ms) used LLD but fell back to Clang for every object. The installed helper
spoke KERNLLVM1 and the compiler sent KERNLLVM2. Rebuilt the helper from
matching sources against LLVM 18.1.3. The structural edit benchmark now
requires configured workers to actually emit every missing unit and the
configured native link worker to report success. The old executable failed
this check with zero of 32 emitted. All 17 benchmark unit tests passed on
both hosts.

Repeated the comparison with six alternating pairs per edit, fresh checks
on the first measured pair and verified worker counts. Applied edit
medians in ms, before and after 600d50f4, with 32 objects.

| Edit | Linux LLVM + LLD | M4 LLVM + JIT |
| --- | ---: | ---: |
| krg body | 18.29 → 17.21 | 15.55 → 14.96 |
| krg helper | 83.47 → 28.41 | 51.10 → 20.07 |
| krg generic | 92.02 → 23.80 | 56.13 → 17.84 |
| krg record | 92.17 → 17.99 | 58.02 → 15.71 |
| krg field | 92.28 → 46.33 | 57.07 → 30.50 |
| Compiler body | 330.63 → 256.59 | 226.67 → 186.35 |
| Compiler helper | 901.08 → 167.00 | 521.93 → 143.34 |

A separate instrumented Linux run of ten krg helper additions spent
8.25 ms before object compilation, 15.71 ms through object generation
including comparison and staging, and 2.42 ms in linking. A trace of
the four concurrent LLVM jobs showed about 4, 5, 11 and 15 ms. The
slowest rebuilt because a new function with a source location displaced
the first function without one, changing two other units' references.

## 2027-01-01 · Avoid displacing unrelated generated functions

The trap table and every object count only functions with source locations.
A new row can therefore follow a generated function without evicting it.
Keep the original leading group of rows dense on deletion. Reserve enough
functions to fill holes in that group even when names repeat or change
location status. A simpler trial kept all surviving slots but could shift
later trap rows when a deletion left a hole.

Compared against the compiler from 600d50f4 using structural_edits.py
with worker verification, alternating order, one warmup and ten measured
pairs. Medians in ms for the complete krg edit and affected test request.
A new session checked the first measured edit and its revert in each case.

| Edit | Linux LLVM + LLD | M4 LLVM + JIT | Reused objects of 32 |
| --- | ---: | ---: | ---: |
| Extract helper | 28.09 → 24.20 | 20.27 → 18.42 | 28 → 29 |
| Add closure | 39.19 → 24.35 | 26.52 → 18.72 | 25 → 28 |
| Add test | 28.06 → 24.12 | 21.45 → 19.15 | 28 → 30 |
| Edit body | 17.00 → 16.96 | 14.96 → 14.93 | 30 → 30 |
| Delete helper | 23.10 → 23.28 | 17.90 → 17.92 | 29 → 29 |
| Change field | 45.85 → 46.18 | 30.46 → 30.53 | 19 → 19 |

Each of the first three improved in all ten pairs on both hosts. The
25 ms target still misses on field changes. Six native pairs without
workers gave 65.14 → 58.97 ms for Linux helper extraction and 95.44 →
91.92 on M4. On the compiler itself, six worker pairs with one filtered
test regressed slightly with unchanged hit counts. Body, helper and generic
edits moved from 260.45/227.92/228.68 to 266.69/232.35/234.05 on Linux
and 190.71/168.74/169.61 to 190.73/172.91/172.10 on M4.

Both hosts passed 213 internal tests in debug and release, reported no
live debug allocations and rebuilt the compiler byte for byte. Dev,
source shift, checked loop and sum tests passed. The new helper trap
matched a fresh build including the helper and caller frames. JIT tests
ran on the M4 and the optional LLD test passed separately on both hosts.
Go seed checking, bootstrap input hash and Go test package lint passed.

## 2027-01-01 · Eight persistent debug LLVM workers

A krg Page layout edit invalidated 13 units with compile times between
roughly 4 and 13 ms each on Linux. Giving each scheduling thread its
own lane for warm LLVM-only jobs helped only a little (45.81 → 44.94 ms,
ten of twelve pairs). Dropped that trial. Raising the optional LLVM
pool cap from four to eight permits more concurrent work without changing
the unit split. Available CPUs, KERN_CODEGEN_JOBS and outstanding jobs
still bound demand. Clang-only and release builds are unchanged.

Eight alternating structural_edits.py pairs after warmup, fresh checks
on the first measured apply and revert, verified LLVM worker counts.
Wall medians in ms. Linux native used LLD, M4 used JIT.

| Applied edit | Linux 4 → 8 | M4 4 → 8 |
| --- | ---: | ---: |
| krg body | 16.70 → 17.02 | 17.06 → 16.69 |
| krg helper | 23.70 → 24.14 | 19.46 → 18.94 |
| krg field | 45.93 → 33.72 | 30.35 → 23.71 |
| krg closure | 23.91 → 24.44 | 18.68 → 18.72 |
| krg new test | 23.79 → 24.01 | 19.36 → 18.63 |
| Compiler body | 265.93 → 240.83 | 196.28 → 185.10 |

The field edit improved in every pair on both hosts. Small Linux edits
were slightly slower in these samples. In four separate alternating
pairs of new sessions, the first compiler test request (one filtered
test) took 1017.32 → 642.22 ms Linux and 575.90 → 394.73 ms M4.
Initial krg took 107.99 → 102.26 and 98.86 → 99.58 respectively.

After one edit, summed Linux proportional set size from smaps_rollup for
LLVM children alone rose from 73 to 110 MiB on krg and 107 to 177 MiB
on the compiler. A second sweep of eight versus twelve workers improved
field edits 33.30 → 29.98 ms on Linux and 24.03 → 21.35 on M4, but barely
changed compiler body edits (241.13 → 240.47 and 175.65 → 175.37).
Twelve took 240 MiB on the compiler and 142 MiB on krg. Keep eight.
For memory-sensitive sessions set KERN_CODEGEN_JOBS=4.

Both hosts reproduced the release compiler byte for byte. LLVM worker,
LLD, object, source location, structural edit and warm versus fresh reuse
tests passed. The worker tests exercise the two-job override and the
eight-worker ceiling, including a one-unit follow-up with no new process.
Go seed checking and test package lint passed.

## 2027-01-01 · Keep unused user bodies out of dev objects

Baseline `e2d6a406`. Adding a field to krg's Page changed 13 of 32
objects. Several contained unused functions with absolute trap offsets
that moved when text above them changed. More workers could only hide
part of that cost. Instead reuse the existing live-function walk after
checking and IR validation, preserving function slots. Native debug dev
sessions omit unreachable bodies unless debugging with symbols, profiling,
running guided tests or importing C functions. Even an unused C caller
can be the only reference to a missing symbol. Keep that link error.

Twelve alternating pairs in bench/dev/structural_edits.py with --clean,
one warmup and a fresh session check on the first measured apply and
revert. Wall medians in ms for applied edits, persistent LLVM workers,
Linux x86-64 native with LLD and M4 Pro with JIT.

| krg edit | Linux | M4 |
| --- | ---: | ---: |
| Body | 16.87 → 15.37 | 15.19 → 13.97 |
| Helper | 23.68 → 18.56 | 18.56 → 15.69 |
| Page field | 33.36 → 16.14 | 24.51 → 14.74 |
| Pattern field | 29.07 → 22.33 | 22.34 → 18.41 |
| Closure | 24.27 → 19.02 | 18.62 → 15.67 |
| New test | 23.71 → 18.55 | 20.36 → 17.22 |
| Delete | 22.68 → 18.28 | 17.78 → 15.21 |
| Generic | 23.40 → 18.48 | 20.59 → 17.53 |
| Record | 17.47 → 16.07 | 17.80 → 16.64 |
| Failing test | 16.82 → 15.38 | 15.24 → 14.25 |
| Invalid helper (diagnostic only) | 3.14 → 3.11 | 3.61 → 3.51 |

Page is scanner code outside the tests. Its edit reused 31 objects
instead of 19. A first attempt at a live layout change used Hit, but
first() returns regex.Span. The new live-field case prepends a field to
Pattern, which the tests construct and read. This reused 27 objects
instead of 23 and improved in every pair on both machines. Both field
edits ran all 12 tests. All ten executable edits cleared 25 ms but
none reached 10 ms. A separate Linux Forge run with 20 tests showed
little movement (helper 544.56 → 544.14, record 544.16 → 544.06 ms).

Both hosts reproduced the compiler byte for byte, passed 213 compiler
tests each in debug and release, and passed focused dev, location,
worker and LLD checks. Regressions cover callbacks becoming reachable,
invalid unused helpers and missing C symbols. Local Go seed check,
test lint and 17 benchmark harness tests passed.

## 2027-01-01 · Appending isolated tests

Baseline `c2369eea`. Forge's process scheduling tests deliberately wait
for children. A new test invalidated the declaration comparison, running
all 19 existing tests even when the addition was independent. Keep
testing those process semantics. Narrow the work on eligible additions.

The self-hosted selector records the byte length of each file with the
last completed suite. When exactly one test file grows, compare the
original prefixes again, including the bodies, after checking for new
imports, hooks, foreign declarations and possible name collisions.
Require the usual IR dependency proof for every appended function.
Bound the extra source scans to 16 added declarations. A first prototype
looked for helper names in standard library comments too. The word
`spare` there forced a full run for the record edit. Standard modules
cannot resolve test module names, so only user sources need that scan.

Six alternating pairs per edit after warmup, wall medians in ms. Linux
x86-64 native LLD and M4 Pro JIT used persistent LLVM workers. Used the
Forge edits and Session from bench/dev/structural_edits.py with a separate
comparison because the usual harness requires identical selection.
Required 19 initial passes, 20 baseline passes after insertion, exactly
forge.test_spare selected and passing with 19 omissions on the candidate,
and 19 passes on both after removal. A fresh candidate session passed all
20 on the first measured insertion per edit and all 19 on removal.

| Forge request | Linux | M4 |
| --- | ---: | ---: |
| Append helper and test | 544.03 → 22.47 | 745.27 → 19.91 |
| Remove helper and test | 544.63 → 543.67 | 735.89 → 749.72 |
| Append struct, helper and test | 543.90 → 22.71 | 732.21 → 16.78 |
| Remove struct, helper and test | 545.33 → 545.01 | 731.00 → 723.19 |

The improvement is from avoiding unrelated tests. Full-suite runtime
is essentially unchanged. Removal still falls back, with a small M4
regression on the helper removal in this sample.

A 24-pair krg control with --clean kept the same selection and object
counts. Linux applied body edits slowed from 15.06 to 15.45 ms,
helper 18.12 to 18.42 and Page field 15.60 to 16.12. Linux reverts
also slowed by 0.10–0.21 ms. M4 body edits went from 14.06 to 14.34,
helper 15.75 to 15.68 and field 14.76 to 14.75. Keep the selection
improvement and track the small common-path regression.

Both hosts reproduced the compiler byte for byte, passed 213 internal
tests each in debug and release and passed focused dev, affected,
location, checked loop, guidance and regression tests. New cases cover
an intervening check, an unchanged run, previous failures, hidden
same-length changes, hooks and unknown callers. Seed check and lint
of the Go test package passed.

## 2027-01-01 · Library calls from unused helpers

The small krg regression after `27134f1b` prompted two experiments.
First, store each source and its body offsets in the last completed test
suite and reuse the whole entry on a byte match. This avoided allocating
a string per body, but had no consistent benefit for krg in 16 alternating
pairs. Linux helper edits went from 18.16 to 18.35 ms, M4 from 15.41 to
15.39. Six pairs on the compiler's own tests improved Linux body edits
241.91 → 240.17 ms and generic additions 230.51 → 226.28 ms. M4 moved
177.13 → 177.25 and 169.38 → 169.32. Set the extra cache machinery aside.

Second, the debug object writer still emitted library specializations
whose only caller was an omitted helper. Use the normal dependency walk
for imported standard modules when dead bodies can be omitted. Keep the
core slot, exports, closures and destructor roots. A separate ten-pair
trial removing the core root too showed no consistent further gain.
Keep the original library classification for caller locations, guidance
and release builds. The existing C import fallback still applies.

A separate Linux trace of the LLVM worker inputs for krg showed 569 → 429
definition lines across 32 units (including duplicated helpers), with
1,370,298 → 1,150,423 bytes submitted. Editing the live Pattern layout
recompiled five objects on both versions, with 301,613 → 267,990 bytes.
Worker timing comparisons below use the uninstrumented binaries.

Twelve alternating pairs against `27134f1b` after warmup using
bench/dev/structural_edits.py --clean on krg. Applied wall medians in ms,
Linux x86-64 native with LLD and M4 Pro JIT, persistent LLVM workers.

| Applied edit | Linux | M4 |
| --- | ---: | ---: |
| Helper | 18.11 → 17.28 | 15.70 → 14.84 |
| Body | 15.24 → 14.74 | 14.01 → 13.60 |
| Page field | 15.92 → 15.02 | 14.70 → 14.12 |
| Pattern field | 22.54 → 20.04 | 18.30 → 16.79 |
| New test | 18.43 → 17.52 | 16.87 → 16.34 |
| Generic | 18.39 → 16.43 | 15.76 → 14.65 |
| Record | 15.77 → 15.37 | 14.27 → 13.93 |
| Failing test | 15.31 → 14.91 | 14.07 → 13.69 |
| Delete | 18.36 → 16.09 | 15.45 → 14.13 |
| Closure | 18.73 → 17.71 | 16.09 → 15.35 |
| Invalid helper | 3.15 → 3.17 | 3.65 → 3.71 |

Another twelve pairs compared directly to pre-selection `c2369eea`.
The four executable edits improved on both machines (Linux body 15.07 →
14.80, helper 18.09 → 17.39, Page 15.64 → 14.99, new test 18.26 →
17.47). Invalid input took 3.11 → 3.13 on Linux and 3.60 → 3.58 on
M4. No evidence of faster diagnostics. The 10 ms edited-test target
remains open.

The new library reachability test failed on the prior compiler and passed
on both hosts. Both reproduced the compiler byte for byte and passed
213 internal tests per build mode, focused dev, callback, trap location,
backtrace, guided testing and cleanup tests. M4 also passed JIT parity.
The Go seed check, stage0 hash check and test package lint passed.

## 2027-01-01 · Separate support code in debug objects

A Linux trace of a live field edit in krg had five dirty objects. The
108,640-byte entry took 3.44 ms, while a 46,740-byte object containing
application and library code took 7.89 ms. Byte count alone was a poor
predictor. Keep the entry and 24 application objects separate from seven
support objects in eligible worker sessions. Choose once per numbering
session to avoid invalidating the cache when reachability changes.

A 16/15 split hurt Linux generic edits (16.38 → 17.56 ms) and deletion
(15.56 → 16.77). Unconditional 24/7 and 32/15 splits hurt a filtered
compiler test edit badly. Across four pairs Linux went from 255 to 591
or 362 ms and M4 from 184 to 361 or 244. Counting functions alone still
put 352,569 compiler IR steps into seven objects. Forge and krg had
8,164 and 8,013 support steps respectively. Limit grouping to at most
14,000 steps and at least 32 support bodies outnumbering located bodies.
Count only emitted definitions without a C name. Source location is a
proxy for edit frequency, so a specialization can still dirty support code.

Median wall ms against `c7f07029`, Linux 9800X3D with LLVM and LLD workers
and M4 Pro with LLVM worker and warmed JIT. Twelve alternating pairs
after warmup in `bench/dev/structural_edits.py --clean` on krg. Both
versions used 32 objects with matching hit counts and test outcomes.

| Apply edit | Linux | M4 Pro |
| --- | ---: | ---: |
| Helper | 17.18 → 14.10 | 14.52 → 12.77 |
| Body | 14.67 → 13.93 | 13.10 → 12.71 |
| Page field | 14.83 → 14.51 | 13.65 → 13.26 |
| Live Pattern field | 20.22 → 19.87 | 16.40 → 16.27 |
| New test | 17.26 → 14.33 | 15.71 → 13.89 |
| Generic | 16.27 → 15.41 | 14.30 → 13.81 |
| Record | 15.18 → 14.38 | 13.57 → 12.78 |
| Failing test | 14.79 → 13.86 | 13.44 → 12.77 |
| Delete | 15.67 → 14.85 | 13.81 → 13.25 |
| Closure | 17.62 → 15.40 | 14.64 → 13.40 |
| Invalid helper | 3.13 → 3.19 | 3.46 → 3.44 |

The live field won only 6/12 Linux and 8/12 Mac pairs. No clear gain
there or for diagnostics. Six fresh session pairs showed a cost on the
initial krg test request (Linux 103.02 → 106.29, M4 97.75 → 97.04).
The compiler's filtered front.test_bad_lexeme initial request was
631.99 → 627.32 and 386.24 → 383.94, then a body edit took
254.72 → 253.27 and 177.30 → 178.65.

Sixteen alternating warm assertion edits with one affected test and
matching normalized replies improved Forge test_graph_parse from
17.54 → 12.15 and 14.04 → 11.17. Two-object kload test_u128_arithmetic
was flat at 31.07 → 30.95 and 20.17 → 20.20. The 10 ms goal remains open.

Both hosts reproduced the compiler byte for byte, passed 214 internal
tests in each mode, focused dev and diagnostic tests and explicit LLD
checks. M4 also exercised JIT. Debug allocation reports showed zero live
allocations. Baseline and candidate krg binaries produced matching
fixture digests before, during and after the live field change on both
hosts. The bootstrap input hash matched.

## 2027-01-01 · Medium debug programs with persistent LLVM workers

Against `0473a501`, use 16 objects for 32–191 functions with a worker.
Keep the existing concurrency cap and the original partition sizes for
fresh Clang processes. A four-way trial using warm single-test edits in
stream-log took 35.92, 18.24, 13.04 and 14.22 ms on Linux with 2, 8,
16 and 32 objects. M4 took 22.07, 13.66, 10.92 and 11.47 ms. The 16
object variant also aligned function numbering to the partition stride.
Doubling to 32 had no benefit on either example.

Median wall ms from eight alternating pairs after warmup with
`bench/dev/structural_edits.py --clean --edits stream-limit kload-add`.
Linux 9800X3D used the LLVM and LLD workers. M4 Pro used the LLVM
worker and prewarmed JIT. The edits add a line length check and a
small-addend fast path. All six stream-log and seven kload tests ran.
Each edit reused 14/16 objects, up from 0/2 and 1/2 respectively.

| Request | Linux | M4 Pro |
| --- | ---: | ---: |
| stream-log apply | 37.10 → 12.34 | 23.39 → 11.27 |
| stream-log revert | 37.09 → 12.36 | 23.61 → 11.34 |
| kload apply | 34.70 → 16.46 | 22.57 → 13.88 |
| kload revert | 34.42 → 16.36 | 22.53 → 13.78 |

All eight pairs improved for each row and host. A six-pair repeat
also improved every time. The 10 ms target remains open. Eight separate
fresh-session pairs showed the cost on the first test request. Linux
stream-log rose from 279.54 to 284.73 ms and kload from 85.20 to 99.75.
M4 stream-log took 1208.17 → 1208.27 and kload 98.60 → 100.14.
The end of the M4 first-request run overlapped compiler checks, so
treat those small differences as inconclusive. These are dev session
requests, not clean build measurements.

Both hosts reproduced the compiler byte for byte and passed 215 tests
per mode with zero live debug allocations. Focused object, worker,
source location, diagnostic and callback checks passed, including JIT
on M4. The bootstrap hash matched and 17 Python harness tests passed.

## 2027-01-01 · Separate support objects in medium programs

Linux worker traces on `afa81b78` showed that the kload edit rebuilt a
60 KB entry in about 2 ms and a 41 KB object in 5.5 ms. The latter had
a 63-line addition routine sharing code generation with five other
functions, including two with 256 and 194 lines of LLVM. Separating
support code within 16 objects left only eight application objects.
That trial lost all ten Linux pairs for both edits (stream-log 12.38 →
13.33 ms, kload 16.32 → 16.89). Reuse the existing 24 application,
seven support and one entry layout for qualifying medium programs.
Keep the regular 16-object spread when the support heuristic declines.

Median wall ms from 12 alternating pairs against `afa81b78` using
`bench/dev/structural_edits.py --clean --edits stream-limit kload-add`.
Same LLVM worker setup as above, native LLD on Linux and JIT on M4.
Both versions rebuilt two objects. The candidate won all Linux pairs
and 45/48 on M4.

| Request | Linux | M4 Pro |
| --- | ---: | ---: |
| stream-log apply | 12.37 → 11.12 | 11.47 → 10.63 |
| stream-log revert | 12.33 → 11.05 | 11.48 → 10.64 |
| kload apply | 16.33 → 12.74 | 13.71 → 12.26 |
| kload revert | 16.22 → 12.63 | 13.85 → 12.17 |

Six paired initial test requests took 284.85 → 283.35 and 101.03 →
98.99 on Linux (stream-log and kload). M4 took 1190.63 → 1191.01
and 109.86 → 114.23. The last M4 samples overlapped a compiler rebuild.
Repeating kload after the checks finished gave 94.40 → 95.02 ms
over ten pairs on M4. No clear first-request improvement.

Both hosts passed 216 internal tests per mode with byte-identical
compiler rebuilds and zero live debug allocations. Focused worker,
object reuse, diagnostic, callback and trap checks passed, with JIT
also covered on M4. Native dev builds of both applications matched
the checked-in output bytes before, during and after each change on
both hosts. The bootstrap hash matched. The 10 ms target remains open.

## 2027-01-01 · Index repeated bounds searches and joins

Temporary phase timers on `c88e8340` measured 0.06 ms for the Linux
runtime recheck after linking and 0.36 ms for the M4 JIT recheck
including concurrent staging. Keep both checks. During repeated kload
edits the phase that emits LLVM objects took 3.24 ms on Linux and 3.54
on M4, versus 0.82 and 0.92 on stream-log. Bypassing glue pruning in
scratch did not help. Per-function timers attributed over 3 ms to bounds
analysis in one kload dependency on Linux. Timers were removed for the
paired experiments.

After eight expansions in a search with at least 32 constraints, index
outgoing edges by the low bits of the left vertex. Walk newest first
and compare full vertices so traversal and fuel consumption stay the
same. At a join with at least 48 incoming facts, index them after 12
position misses. Compare both endpoints and the gap, retaining the
existing swap removal order. Each temporary index uses 1 KiB of stack
and falls back to linear scans above the existing 256-edge cap.

A six-pair Linux release emit-llvm trial on kload took 12.85 ms with
neither index, 12.37 with just joins, 12.07 with just outgoing edges
and 11.24 with both. Both indexes also gave the lowest median for krg
and the compiler on both hosts in that trial.

Linux produced identical LLVM, exit status and stderr for all 326
tests/run inputs in both default and release modes against the baseline.
Both machines rebuilt the compiler byte for byte, passed 218 internal
tests per mode and reported zero live debug allocations. New tests cover
collisions, reordered joins, differing gaps, full capacity and a path
whose proof depends on traversal order.

Final median wall ms over 12 alternating pairs on Linux 9800X3D and
M4 Pro. Release emit-llvm includes startup and output capture after
two warmup pairs, with identical source inputs and output bytes. These
measurements exclude LLVM optimization and linking. Edited tests used
structural_edits.py --clean with LLVM workers, Linux LLD and M4 JIT.

| Workload | Linux | M4 Pro |
| --- | ---: | ---: |
| Emit kload | 12.65 → 11.63 | 16.78 → 15.35 |
| Emit krg | 20.34 → 19.50 | 24.53 → 23.50 |
| Emit compiler | 256.06 → 252.55 | 250.19 → 242.82 |
| kload-add | 12.69 → 11.68 | 12.53 → 11.12 |
| stream-limit | 11.13 → 11.04 | 10.77 → 10.70 |
| krg body | 13.60 → 13.55 | 12.69 → 12.44 |
| krg helper | 14.05 → 13.94 | 12.99 → 12.86 |

Every kload edit and revert won on both machines. Stream-limit and
Linux krg body edits were mixed. The 10 ms goal remains open.
Focused bounds, budget, worker, parallel, dev and trap checks passed
on both hosts, with JIT exercised on M4. The stage0 hash matched.

## 2027-01-01 · Reuse bounds proofs across worker edits

Baseline `5172f2c4`. A worker object hit still paid for proving bounds
while generating LLVM text for comparison. Keep the proof bits for large
validated bodies in the numbering session. Only consider bodies with
at least 256 steps and a bounds operation, up to 16,384 selected steps
per generation. Function position selects a candidate. No names, hashes,
file timestamps or test outcomes establish equality.

Compare all steps (including spans), slots, parameter count, labels and
argument indices exactly. Invalidate rows on a change to the sequence
of layout kinds, array counts, target widths or variant starts. Check
these inputs against solve_bounds, guarded_proofs and their callees when
extending the solver. Each parallel writer gets its own result vector.
The prototype stored cache slots on every IR function. Moving them into
the partition keeps the state local to emission. The cost is retained
IR copies and an extra comparison for eligible bodies.

Median wall ms, 16 alternating pairs after warmup, structural_edits.py
--clean, Linux 9800X3D native LLVM and LLD workers, M4 Pro LLVM worker
and prewarmed JIT. Candidate and reference used the same object counts.

| Edit | Linux | M4 Pro |
| --- | ---: | ---: |
| kload-add | 11.75 → 10.11 | 12.11 → 9.95 |
| stream-limit | 11.11 → 10.80 | 11.14 → 10.82 |
| krg body | 13.34 → 13.21 | 13.65 → 13.28 |
| krg helper | 13.97 → 13.87 | 13.55 → 13.43 |

All kload edits and reverts won on both machines. M4 kload revert
still took 10.05 ms. The krg helper comparison was mixed, including
a slower M4 revert (13.27 → 13.66). Six paired fresh sessions gave
stream-log 292.30 → 290.64 and kload 99.01 → 97.69 on Linux,
1221.56 → 1217.50 for stream-log and 101.49 →
100.55 for kload on M4. No clear first-request change.

Eight pairs of additional krg edits including a live layout, generic
specialization, deletion, failure and invalid syntax agreed on verdicts,
selection and diagnostics. Timing was mixed. Linux generic edits took
15.05 → 15.26 ms, M4 13.48 → 13.31. Six fresh sessions on the compiler
running front.test_bad_lexeme took 618.65 → 623.04 ms on Linux and
381.05 → 395.89 on M4. A subsequent test body edit took 257.51 →
258.30 and 180.90 → 180.99. A 12-pair M4 repeat gave 393.98 → 404.52
initial and 182.75 → 181.25 edited. This warrants watching first
requests in larger projects.

The layout and instruction regression checks exercise a proven fixed
array access, shorten the array or change the index, then revert each
edit. Both native workers reported the bounds trap at the expected
source span and line. The internal test also checks a cached row and
its removal. Both hosts reproduced the compiler byte for byte and
passed 219 internal tests per mode, focused bounds, budget, worker,
parallel, callback and trap tests. M4 covered JIT. Debug allocation
reports showed zero live allocations. Native kload and stream-log
binaries matched their fixture bytes before, during and after each edit.
Go seed check, bootstrap input hash and test package lint passed.

A nine-round rotation compared baseline, bounded reuse and disabling
reuse entirely if eligible bodies exceeded the budget. Compiler initial
requests measured 643.89 / 637.72 / 625.09 on Linux and 397.36 / 394.84 /
395.95 on M4. Edits measured 257.17 / 257.94 / 264.85 and 187.04 /
185.57 / 182.58. The earlier first-request regression did not repeat
consistently, and the all-or-nothing policy lost on Linux edits. Keep
bounded reuse. The broader 10 ms target remains open.

## 2027-01-01 · Cleanup helpers in parallel release builds

Compared with `67e17269` on Ryzen 9800X3D Linux and M4 Pro macOS.
Alternating pairs of fresh native release builds shared a warm runtime
object in an isolated cache. Each pair built the same source tree.
Times are median wall milliseconds. Checks outside the timer ran krg
against its search corpus, kawk and kload against their expected outputs,
the generated program against its scale-one checksum and the rebuilt
compiler against selfhost/main.kern.

LLVM deletes unreachable internal helpers after parsing. Running Kern's
existing debug reachability pass first reduced LLVM input on Linux.
The compiler's 16 units fell from 27,649,691 to 24,405,212 bytes and
13,075 to 4,144 helper definitions. But input size alone was a poor
predictor of build time. Six pairs after one warmup gave these results
with unconditional pruning.

| Program | Linux LLVM bytes saved | Linux ms | M4 ms |
| --- | ---: | ---: | ---: |
| krg | 260,578 | 222.21 → 208.18 | 177.01 → 181.38 |
| kawk | 807,322 | 314.98 → 302.52 | 256.19 → 248.75 |
| Generated | 172,056 | 300.81 → 306.80 | 329.04 → 333.80 |
| kload | 29,290 | 169.25 → 167.82 | 163.02 → 162.20 |

A threshold of 32 owned layouts skipped the generated case. After two
warmups, 14 pairs on krg measured 218.53 → 221.45 on Linux and
180.46 → 177.13 on M4. For kawk the corresponding medians were
308.38 → 302.30 and 233.39 → 237.78. Each app produced one executable
hash per host. Neither app showed a consistent win across hosts.

The compiler itself improved in 6/6 Linux pairs (2277.20 → 2244.37)
and 5/6 M4 pairs (1621.49 → 1585.62). Limiting the definition search
to the helper prefix added complexity and measured 2262.25 → 2257.47
and 1671.39 → 1695.01 respectively. Discarded that variant.

For parallel release builds, keep the full scan only at 128 or more
owned layouts. This is a conservative heuristic. It leaves LLVM input
byte counts and helper counts unchanged on both machines for krg, kawk,
generated, kload and stream-log. The normal release writer count is
unchanged. The M4 compiler's 14 units went from 27,269,523 to 24,336,367
bytes. Ten alternating compiler rebuild pairs after one warmup measured
2282.17 → 2253.33 ms on Linux (9/10 faster) and 1576.69 → 1562.74 on M4
(7/10). Each host produced byte-identical executables across both
compilers and all rounds.

Both hosts also reproduced the new compiler byte for byte, passed 220
internal tests each in debug and release, and passed the focused Go
suite covering parallel compilation, worker caching, drop targets,
callbacks, traps and backtraces. Debug allocation reports showed zero
live allocations. The bootstrap input hash matched. The new IR test
checks that unused cleanup is absent while a live cleanup call and
definition survive.

Separate compiler_rebuild.py runs (five measured rounds after warmup)
compared the candidate rebuilding its own source against Go rebuilding
the seed with a stdlib-only Go cache. Linux took 2326.65 vs 1323.38 ms
(1.76×) and M4 took 1656.97 vs 1474.97 ms (1.12×). Both meet the 2×
rebuild target. The two compilers implement different workloads. This
does not establish parity for matched programs or the 250 ms clean
application target. No M1 Pro rerun for this change.

## 2027-01-01 · Incremental native builds with C imports

On `0227086b`, temporary phase timers put about 126 ms of a 247 ms
Linux compiler test edit in object compilation and linking. A diff
of the five changed LLVM units showed that three just moved absolute
trap offsets in unreachable functions. The compiler imports setpgid
and kill. Even a single C import disabled dead function omission across
the entire application to preserve unresolved symbol diagnostics.

Keep the existing standard library roots in foreign builds. Determine
user frames first, then retain every otherwise unused body directly
referencing a C import and transitively follow its dependencies. Keep
omitting unrelated dead functions in ordinary native debug dev sessions.
Full type checking and IR validation still precede omission. This leaves
some dead code in linked programs deliberately. It also adds a walk of
unreachable code for foreign builds.

Six alternating pairs after warmup using structural_edits.py --clean,
the same candidate source tree for both compilers, persistent LLVM workers,
Linux 9800X3D with LLD and M4 Pro with prewarmed JIT. Wall medians in
milliseconds for the single selected front.test_bad_lexeme test.

| Edit | Linux | M4 Pro | Objects reused on both |
| --- | ---: | ---: | ---: |
| Selected test body | 235.50 → 122.68 | 171.30 → 119.19 | 29 → 30 of 32 |
| Unselected helper body | 246.28 → 123.16 | 176.14 → 119.50 | 27 → 31 |
| Add helper | 236.67 → 123.63 | 169.90 → 119.01 | 30 → 31 |
| Add generic use | 239.30 → 123.98 | 169.96 → 120.47 | 30 → 31 |

All measured applications and reverts won on both hosts. The new
self-live case adds an assertion to the selected test. A separate
intentional failure reported front.test_bad_lexeme at 606..902 in
main_test.kern on both versions and both hosts, and passed on revert.
With the filter removed, all 220 tests passed through both dev engines.

Twelve additional pairs with the same harness showed no consistent
improvement on smaller applications. Applied edits on Linux and M4
respectively measured 10.14 → 10.16 and 9.13 → 9.11 ms for kload,
10.84 → 10.87 and 10.11 → 10.18 for stream-log, 13.36 → 13.39 and
11.98 → 12.05 for krg body, 13.98 → 14.16 and 12.66 → 12.65 for krg
helper. All object hit counts stayed equal. The 10 ms goal remains open.

The new dead helper regression failed on the previous compiler and
passed on both hosts with the change. It also calls the foreign function
and the previously unused helper after an edit. The missing-symbol
regression still failed to link as expected. Both hosts reproduced
the compiler byte for byte, passed 220 internal tests in each mode
and reported no live debug allocations. The focused Go suite passed
59 top-level tests on M4 and 39 on Linux, where 20 JIT tests skipped.
Go seed check, bootstrap input hash and tests lint passed. No M1 rerun.

## 2027-01-01 · Index the specialization queue

On `d2655a46`, temporary phase timers on the self-live edit put about
41 ms on Linux and 37 ms on M4 inside the loop lowering functions and
building the test driver. Every call looked through all earlier requests
for an identical specialization. Ordinary functions also take this path.

Keep the append-only work queue in its original order. A per-lowering
index probes for the full scope, owner and interned argument list, and
stores one-based queue positions. No type IDs survive across builds.
Parent and capture metadata are outside the key. Hits still precede
the recursion limit check and errors do not populate a slot. The index
costs a vector of machine words, doubling at half occupancy.

With phase timers removed, 12 alternating pairs after two warmups
using emit-llvm --release on identical baseline sources, wall medians
in ms including startup and output capture. LLVM matched byte for byte.

| Program | Linux 9800X3D | M4 Pro |
| --- | ---: | ---: |
| kload | 13.01 → 12.46 | 14.98 → 14.94 |
| krg | 19.29 → 19.08 | 23.11 → 23.15 |
| Compiler | 258.46 → 243.73 | 243.07 → 224.76 |

Compiler emission improved in all 12 pairs on each host. For the
development loop, ten alternating pairs after warmup with
structural_edits.py --clean used LLVM workers, Linux LLD and M4 JIT.
The selected test edit took 123.49 → 108.28 ms on Linux and 119.48 →
90.53 on M4. The unselected body edit took 123.15 → 107.79 and
119.25 → 89.86. Both applied edits improved in all pairs. No change
in object counts or test selection. Smaller programs were mixed.
Applied krg helper edits took 13.95 → 13.90 and 12.98 → 13.01,
stream-log 10.89 → 10.91 and 10.20 → 10.13, kload 10.15 → 10.14 and
9.16 → 9.15. The general 10 ms target remains open.

Six pairs of complete clean release builds after warmup, isolated
warm runtime, identical sources. Outputs were checked by running the
scale-one checksum, krg search corpus and compiler self-check. Each
workload produced a single executable hash per host across all builds.
Linux measured 305.55 → 301.18, 207.32 → 217.24 and 2234.31 → 2228.75 ms
respectively. M4 measured 319.76 → 320.99, 178.52 → 177.97 and
1614.57 → 1581.10. Linux krg won only 1/6 and a 24-pair repeat took
218.26 → 223.54 (11/24). The median regression warrants monitoring.
The faster compiler frontend has no clear end-to-end release win.

All 326 Linux tests/run fixtures matched LLVM bytes, exit status and
stderr in debug and release. Both machines reproduced the compiler
byte for byte, passed 221 internal tests in each mode and 49 focused
Go tests including generic transitions, explicit methods, workers,
callbacks and backtraces. Debug allocation reports showed zero live
allocations. The new test exercises 2,048 distinct keys, reverse lookup,
recursive hits at the expansion limit, rejection and subsequent retry.
Go seed check and bootstrap hash passed. No M1 rerun.

### Sparse lowering templates, deferred

Scratch experiment against `d4ae61ba`. Replace the five-word template
per syntax node with a one-word index, a shared zero row for missing
scopes and dense rows for declarations and synthesized bodies. On the
compiler's release LLVM emission, median peak RSS over six alternating
pairs fell from 183.0 to 177.9 MiB on Linux and 204.6 to 193.1 on M4
(wait4 ru_maxrss converted from KiB and bytes respectively). Checking
alone showed no clear memory improvement. Linux LLVM output, status
and stderr matched for all 326 tests/run inputs in both modes.

Twelve paired compiler emissions measured 242.14 → 243.54 ms on Linux
and 229.32 → 224.99 on M4. Ten paired structural edits with the same
workers as above went the other way. The self-live edit took 109.04 →
107.95 on Linux and 93.10 → 94.08 on M4. Reverts took 108.64 → 107.62
and 92.33 → 94.45. On M4 just one revert won and all six applied edit
medians rose, including stream-log 10.33 → 10.46 and krg body 12.25 →
12.36. Keep the direct table for now. The memory saving could justify
revisiting this if larger projects become memory constrained.

## 2027-01-01 · Classify calls once for release partitioning

Rechecked the Linux krg regression from the specialization index.
A temporary Clang wrapper recorded monotonic start and finish times and
preserved the actual LLVM files. The driver probe runs concurrently
with compilation. The tail after the last IR job includes linking and
cleanup. The wrapper adds overhead, so these are diagnostic runs.

The old and indexed compiler produced identical nine-unit inputs and
executables for krg. Over 24 alternating pairs the median paired change
through first IR job launch was −0.29 ms. The Clang job window rose
4.72 ms and total rose 5.03 ms. In 40 further pairs with order reversed
in blocks (AB, BA, BA, AB), those changes were −0.18, +0.27 and +0.39 ms
respectively. The indexed build won 19/40. The earlier slowdown did not
repeat consistently. Unit zero took about 178 ms, versus 96 ms for
unit five. Keep monitoring the slowest job.

A rejected estimate charged 12 extra steps per Drop or DropField after
call groups were chosen. All four application binaries changed on both
machines. In ten alternating pairs krg lost every time, 211.85 → 251.21 ms
on Linux and 178.70 → 190.55 on M4. The generated build also slipped
301.06 → 302.16 and 321.43 → 323.57 respectively. kawk was mixed.

Instead, retain the original cost model, grouping limit and traversal
order. Record eligible calls and their priority during one reverse
instruction walk. Scan those edges in each priority pass. The temporary
vector costs three machine words per eligible edge before spare capacity.
The debug path still exits before constructing it.

Temporary timers around call_groups, median ms over two builds per
compiler with 16 measured repetitions each after one warmup per build.
These timings isolate grouping and do not measure a complete build.

| Workload | Linux 9800X3D | M4 Pro |
| --- | ---: | ---: |
| krg | 0.304 → 0.097 | 0.267 → 0.082 |
| kawk | 0.736 → 0.250 | 0.509 → 0.183 |
| Generated scale one | 1.524 → 0.495 | 1.041 → 0.333 |
| Compiler | 7.367 → 2.487 | 6.831 → 2.278 |

With timers removed, compared all Clang program inputs by unit number
and the resulting executables on krg, kawk, generated scale one, kload,
stream-log and the compiler. All 63 Linux units and 57 M4 units matched
byte for byte, as did all six executables on each machine.

Twelve paired full release builds after warmup with isolated warm
runtime support, rotating order in blocks, no Clang wrapper. Executed
the search fixture, kawk demo, scale-one checksum and kload input each
time. Median milliseconds and number of faster pairs below.

| Program | Linux | M4 Pro |
| --- | ---: | ---: |
| krg | 222.24 → 214.07 (8) | 186.84 → 185.26 (9) |
| kawk | 308.40 → 308.13 (6) | 258.49 → 255.27 (7) |
| Generated | 302.65 → 302.18 (5) | 324.19 → 329.35 (6) |
| kload | 169.39 → 170.28 (5) | 159.16 → 158.90 (6) |

These differences exceed the grouping savings in both directions.
No consistent overall speedup established. LLVM compilation remains
the larger cost. Both hosts reproduced the compiler byte for byte,
passed 222 internal tests per mode and passed 23 focused Go tests.
Debug allocation reports had zero live allocations. The priority test
forces a callback and a direct call to compete for the last space.
Go seed check and bootstrap hash passed. No M1 rerun.

## 2027-01-01 · Remove redundant array addresses and unused lengths

Traced three warm-support release builds after warmup on each host.
The slowest kawk unit took 263–270 ms on Linux and 146–166 ms on M4 Pro.
Generated scale one took 232–242 and 210–219 ms respectively. In the
Linux kawk unit InstCombine accounted for 39–41 ms within 180–185 ms
of optimization. The corresponding M4 generated unit spent 23–35 ms
in InstCombine within 113–124 ms of optimization.

Rejected a scratch rewrite replacing integer add-zero definitions with
immediate operands. Twelve alternating pairs of parallel Clang jobs
after two warmups, excluding rewrite time, took 246.53 → 243.76 ms
on Linux and 233.22 → 239.24 on Mac for generated code. No consistent
benefit on krg or kawk either. Many objects changed.

Instead the emitter now uses a fixed array's existing pointer directly
and skips length extraction when no consumer remains. Bounds decisions,
overflow checks, open-ended slice widths and printing are unchanged.
Single-module generated release IR shrank by 439,350 bytes (about 9.5%)
on each host. The reduction for kawk was 14,465 bytes. Debug and release
IR for 326 run fixtures on both hosts matched after normalizing zero-offset
array addresses, unused lengths and blank lines. The same comparison
passed for generated and kawk in both modes and release krg, kload and
the compiler.

Clean builds with warm runtime support, ten alternating pairs after
warmup, medians in ms. Baseline compiler from the grouping milestone.
Every build ran against its output oracle.

| Workload | Ryzen 9800X3D | M4 Pro |
| --- | ---: | ---: |
| Release krg | 223.66 → 229.30 | 189.76 → 189.18 |
| Release kawk | 308.24 → 305.47 | 262.77 → 258.88 |
| Release generated | 298.28 → 299.29 | 329.41 → 331.06 |
| Release kload | 169.69 → 169.44 | 163.62 → 163.44 |
| Debug krg | 72.05 → 71.11 | 89.44 → 89.49 |
| Debug generated | 98.26 → 98.61 | 112.36 → 114.12 |
| Debug kload | 40.42 → 39.94 | 83.19 → 84.18 |

A disk usage scan overlapped the first Mac run. A second release block
for krg and kawk gave 185.22 → 184.18 and 256.34 → 257.52 on Mac,
221.98 → 209.62 and 306.81 → 305.74 on Linux. No consistent build
latency win. All four release executables were byte-identical per host.
The Linux generated debug text shrank by 64 bytes and its checksum passed.
Both hosts reproduced the candidate compiler byte for byte, passed all
222 internal tests per mode with zero live debug allocations, 29 focused
Go tests and the Wasm widths and library tests. Bootstrap hash unchanged.
No M1 run. Keep the simpler IR for its smaller footprint. The next
release experiment should address work that survives LLVM simplification.

## 2027-01-01 · Render owner-only bodies directly

The import planner counts eligible calls even in a function's home unit.
Keep that information for nested imports and linkage. A home unit with no
other readers can emit directly, avoiding a mutex, an intermediate string
and a copy. Allocate the slot index only when a second reader exists.

Instrumented the planning step separately to count shared buffers. On
Linux and M4 Pro, krg went from 113 to 50, kload 46 to 21 and stream-log
50 to 27. Linux kawk went 233 → 162, generated 66 → 66 and the compiler
923 → 628. On M4 these were 234 → 161, 66 → 54 and 923 → 615.
Across those six programs the 63 Linux and 57 M4 split release modules
were identical byte for byte to the previous emitter. Linked executables
also matched on each machine.

Clean release medians in ms against 8ee1d813. Ten alternating pairs after
warmup, warm runtime support. Checked krg search results, kawk demo,
scale-one checksum and kload input on every build.

| Program | Linux (wins) | M4 Pro (wins) |
| --- | ---: | ---: |
| krg | 230.46 → 220.25 (7) | 180.60 → 179.48 (6) |
| kawk | 307.26 → 308.23 (4) | 251.49 → 248.54 (6) |
| Generated | 297.72 → 301.99 (4) | 328.64 → 325.71 (5) |
| kload | 169.16 → 169.99 (4) | 158.11 → 157.90 (8) |

Separate instrumented builds timed only parallel_units over 14 pairs.
In table order Linux medians were 2.43 → 2.52, 3.50 → 3.42, 3.81 → 3.81
and 4.03 → 3.93 ms. M4 medians were 2.21 → 2.20, 3.37 → 3.39,
3.54 → 3.60 and 4.04 → 4.02 ms. These changes cannot explain the
larger shifts in the end-to-end measurements. Keep the allocation savings
without claiming faster builds. LLVM optimization and machine code
generation still dominate the release workloads above 250 ms.

Both machines reproduced the compiler byte for byte and passed 223
internal tests in each mode, including owner-only and mixed import
masks. Debug reports showed zero live allocations. All 29 focused Go
tests passed per host. Stage0 input hash verified. No M1 Pro run.

## 2027-01-01 · Shuffle repeated word records in the self-hosted emitter

Instruction selection in a saved generated unit spent much of its time
combining DAG nodes. Replayed all saved release IR jobs from the grouping
baseline, eight rotating rounds after two warmups. Disabling store merging,
limiting token factor inlining to 64 or disabling the combiner's global
alias analysis moved generated object wall time from 249.32 to
247.01 / 246.75 / 247.42 ms on Linux and 254.95 to 258.31 / 259.17 /
256.46 ms on M4 Pro. No consistent improvement across krg and kawk.
Left LLVM settings unchanged.

Giving repeated prefix copies explicit alignment preserved generated
binaries on both hosts. Starting with one record instead of two changed
the code but did not reliably improve build or run time. Tried the
[Go emitter's shuffle](llvm-release.md) in scratch. Both a full-width
shuffle and a half-width shuffle stored twice cut Linux execution from
129.55 to 127.52 ms, winning 12/12 each. The full width version raised
the M4 chained build from 326.95 to 333.32 ms. Kept only the two-store
form for even arrays of identical, non-owning, padding-free records of
two to eight i64/u64 fields. The existing consecutive load check still
applies. Limit each vector to 8–32 lanes and keep debug emission unchanged.

Final comparison against e36c8c6d. Clean optimized builds with warm
runtime support and fresh application objects, alternating order after
two warmup pairs. Twelve pairs for generated inputs, six for each app.
Medians in ms with faster pairs in parentheses. Every binary ran.

| Workload | Linux Ryzen 9800X3D | M4 Pro |
| --- | ---: | ---: |
| Scale one build | 297.17 → 293.48 (11) | 307.63 → 309.34 (7) |
| Chained build | 301.56 → 289.08 (12) | 312.51 → 303.19 (10) |
| Chained execution | 129.51 → 127.55 (12) | 170.78 → 167.40 (7) |
| krg build | 219.34 → 225.00 (2) | 173.16 → 176.52 (1) |
| kawk build | 309.93 → 307.45 (4) | 236.14 → 235.17 (4) |

The chained version sums 2,000 results with wrapping arithmetic, varying
the input seed at fixed depth. With a zero initial sum, independent Go
and Kern implementations agreed on 2668303414855674890. This differs by
one from the earlier journal's checksum. Unmodified scale one still
printed 12749891652333117353. Timings include process startup. Both
real applications produced byte-identical binaries per host.

Followed up the krg slowdown. Two 20-pair blocks with opposite starting
orders gave 219.41 → 228.16 (7 wins) and 214.45 → 218.11 (11 wins) on
Linux, 174.27 → 172.03 (14) and 173.67 → 176.97 (9) on M4. All 48
split krg and kawk units matched byte for byte across the two hosts.
Forty alternating single-module release emission pairs for krg gave
19.11 → 19.12 ms Linux and 22.10 → 22.17 M4. The Linux wall medians
warrant watching. There is no clear effect in emission or consistent
pairwise slowdown in the reversed block. This optimization benefits
repeated records specifically. It does not establish a general speedup.

Both hosts matched the compiler fixed point, passed 223 internal tests
per mode with zero live debug allocations and passed 31 focused Go
tests plus both repeated-array tests. Linux skipped Wasm library runs
for missing target tools. M4 ran both widths. A scratch grid of 108
record and array shapes matched independently generated values in
debug, release and interpreter on both hosts. Each emitted 31 expected
shuffles. Go seed check and bootstrap hash passed. No M1 Pro rerun.

## 2027-01-01 · Release timing follow-up and vector cleanup

Instrumented the compiler before and after fc810607 with monotonic
timestamps at main entry, around program_objects and after link_units.
Rebuilt krg from the same source with warm runtime support and verified
output and binary identity, 32 pairs in alternating blocks after two
warmups. Linux total wall medians were 219.17 → 219.08 ms (16 wins).
Time before program_objects took 14.60 → 14.59 ms, objects 192.87 →
192.38 and linking including support wait 10.18 → 10.17. On M4 Pro
total wall was 172.67 → 171.92 (20), with the same stages at 14.05 →
14.20, 132.52 → 131.83 and 21.50 → 21.61 ms. Medians do not add and
total wall includes startup and cleanup. The previous Linux slowdown
did not reproduce in this experiment.

Two Linux kawk traces put the slowest unit at 273 and 269 ms against
medians of 197 and 196. The most expensive single function, Interp.builtin,
was in a different unit. Tried charging eight more steps for drops and
vector growth when assigning work. Linux kawk took 309.11 → 305.91 ms
but krg took 224.35 → 246.76 (one win in 12). Charging 24 steps pushed
Linux kawk to 316.72 and M4 kawk execution on 500,000 rows from 39.90
to 41.25 ms (one win in 30). Both policies discarded.

Instead simplify the generated cleanup itself. Native clear for elements
without ownership writes zero to the length and keeps capacity. Drop
can release the allocation directly since release only needs capacity
and data. Keep the original destruction path for owning elements and
the existing nested stack checks on Wasm. A clear-only variant lost
every Linux pinned kawk sum pair on three cores, so tested both changes
together.

Final release medians in ms against fc810607, warm runtime, fresh
application objects, two warmups then 12 pairs for applications. Six
alternating pairs for rebuilding the compiler after one warmup. Every
rebuilt compiler checked the compiler sources. Application outputs on
500,000 generated records matched system awk and grep.

| Build | Linux (wins) | M4 Pro (wins) |
| --- | ---: | ---: |
| Compiler | 2284.52 → 2208.66 (5) | 1741.65 → 1693.21 (5) |
| kawk | 304.47 → 293.98 (12) | 240.56 → 246.08 (6) |
| krg | 228.48 → 219.77 (7) | 177.96 → 181.84 (4) |

An earlier shared Mac trial had high variance, including krg at
279.59 → 370.91 ms (four wins in 12). Compiler executable bytes fell
from 3,949,224 to 3,911,816 on Linux and 3,325,976 to 3,292,664 on M4.

Debug builds, 12 pairs after two warmups, in krg / kawk / kload order
took 71.31 → 71.32, 84.64 → 83.14 and 40.38 → 40.09 ms on Linux,
87.08 → 86.88, 95.59 → 95.73 and 83.34 → 82.98 on M4. All six
binaries shrank. The largest saving was 18,496 bytes for Mac kawk.

Runtime caveat. The Linux kawk sum took 27.05 → 30.70 ms in one
unpinned block, losing all 30 pairs. Pinned to CPU 2, 4 and 6 in turn
the same binaries measured 26.65 → 26.66, 26.63 → 26.63 and 26.64 →
26.64 ms (16, 18 and 18 wins in 30). A further 32 pairs on CPU 2
gave 26.57 → 26.90 for the sum, 16.77 → 16.82 filtering timeout rows
and 31.71 → 31.90 summing field lengths. The M4 equivalents were
40.43 → 40.61, 25.70 → 26.20 and 43.50 → 43.45. Small execution
regressions remain possible. All 12 krg cases agreed on output and
status on each host over 16 pairs, including recursive searches on the
scratch source tree. Keep the change for smaller binaries and faster
self-builds. There is no general runtime speedup.

The first candidate was built with the old emitter. Stages 2 and 3
matched byte for byte on both hosts. Each passed 224 tests in debug
and release with zero live debug allocations, and 36 focused Go tests.
Linux skipped two Wasm library subtests for missing tools. M4 ran both.
Checked the container, prefix removal, resize, extend, string edges, CSV
fields and line streaming fixtures with native debug, release and the
interpreter. A separate case cleared and reused capacity 1,000 times
and checked reverse destructor order and exactly-once cleanup. The
small-string allocation fixture needed test hooks, which release rejects,
so ran that one in debug and interpreter only. Go seed check and
bootstrap hash passed. No M1 Pro rerun.

## 2027-01-01 · Reuse buffered kawk records

With a single-byte separator, even one buffered byte guarantees another
record. Clear and reuse $0 there, discarding capacity larger than the
input buffer. Keep the general reader at file boundaries, for paragraph
and regex separators, and for getline. This is an application speedup.
Both versions used the same self-hosted compiler from f1783824.

Median wall ms over 16 interleaved pairs after two warmups. Linux x86-64
runs pinned to CPU 2. Every output matched system awk. Columns are the
sum of field 2, count matching /timeout/, and sum of field 3 lengths.

| Host and input | Sum | Count | Length |
|---|---:|---:|---:|
| Linux log | 26.68 → 19.94 | 16.80 → 10.13 | 31.64 → 23.39 |
| M4 Pro log | 38.39 → 28.69 | 24.69 → 14.66 | 40.88 → 31.43 |
| Linux short | 18.34 → 17.13 | 8.43 → 6.93 | 21.80 → 19.91 |
| M4 Pro short | 22.96 → 21.42 | 11.11 → 9.99 | 25.53 → 23.85 |
| Linux mixed | 19.98 → 18.28 | 8.31 → 6.65 | 21.40 → 19.39 |
| M4 Pro mixed | 25.95 → 23.15 | 12.89 → 10.45 | 26.41 → 23.82 |

Log and inline short inputs had 500k rows. Mixed alternated empty and
300-byte suffixes over 200k rows. Release build medians over eight pairs
were 298.40 → 301.34 ms Linux and 240.99 → 227.36 M4. Linux remains over
the 250 ms goal. No M1 Pro rerun.

Self-hosted debug and release agreed with 562 recorded cases on Mac
and 535 on Linux (27 Mac-only skips). Go seed corpus passed too, including
I/O errors, closed pipes and a new regression spanning multiple fills,
an empty record, field mutation and END after an unterminated final line.

## 2027-01-01 · Emit constructors only for operations that use them

Four detailed Linux kawk release traces on 53b53bca found a slowest
unit at 256–263 ms against a median unit of 191–197 ms. Units 0 and 3
dominated. Unit 3 defined 64 tagged constructors and called eight.
The planner treated even a load of a union as construction. Track
Variant, VecPop, Optional and BoxBuild, retaining nested errors and
imported uses. Keep all variants of each constructed type together.

Linux kawk LLVM input fell from 4,303,489 to 4,111,645 bytes, with
949 → 415 constructor definitions. The executable matched. Fresh
release builds with a warm runtime, two warmups and 12 alternating
pairs per app, medians in ms. CPU includes child processes and is
summed across cores. Both drivers compiled the same sources.

| Host and app | Wall | Faster pairs | CPU |
|---|---:|---:|---:|
| Linux kawk | 298.98 → 298.35 | 6 | 3167 → 3148 |
| Linux krg | 217.96 → 220.79 | 5 | 1382 → 1380 |
| Linux generated | 293.45 → 290.40 | 8 | 3449 → 3466 |
| M4 Pro kawk | 249.37 → 238.75 | 8 | 2146 → 2133 |
| M4 Pro krg | 177.58 → 180.45 | 7 | 1281 → 1284 |
| M4 Pro generated | 330.03 → 325.33 | 6 | 3117 → 3136 |

In an earlier block Mac load varied sharply, kawk measured 337 → 352
and krg 380 → 505. The first harness stopped after kawk because it
looked for krg under examples. Corrected it to tools/krg and ran the
remaining apps, then repeated all three with CPU accounting. Linux
kawk in the first block was 296.15 → 296.00. Six compiler rebuild pairs
after two warmups gave 2140 → 2128 Linux and 1575 → 1533 Mac, four
wins on each. Keep for less redundant LLVM input. No reliable wall
time win. The slowest parallel jobs remain the priority.

In each block both compilers produced identical hashes per application
and host. Verified the kawk demo, krg search fixture, generated checksum
and rebuilt compiler check. With the new unit mask regression, stages
2 and 3 matched on both hosts and all 225 tests passed in debug and
release on each. Parallel codegen, constant slice, vector loop and large
parallel check passed on both. Parallel retests passed on macOS and
skipped by design on Linux. Go seed check and bootstrap hash passed.
No M1 Pro rerun.

## 2027-01-01 · Parallel scheduling and large return storage

Baseline bd246025. Over four Linux Clang traces, kawk's median job took
184–194 ms and its last job took 237–261 ms. The two slow units were
0 and 3. For krg the ranges were 122–147 and 165–195. For scale-one
generated code they were 204–233 and 224–246. On the M4 Pro the
tracing wrapper bypassed the usual Homebrew PHI limit. Use the regular
driver for comparisons.

Rejected adding 24 steps per live function after call grouping. Eight
alternating pairs after two warmups. Release build medians in ms with
warm runtime cache, no application cache. On Linux kawk 298.15 → 296.43,
krg 216.71 → 219.71, generated 285.92 → 292.22. On M4 Pro kawk 226.36 →
224.41, krg 168.65 → 172.35, generated 286.77 → 295.88. The trial changed
all six executables. Outputs passed the demo, search and checksum checks.

Unit 3 contains kawk's new_interp, which copied a 1,512-byte local to
private result storage just before returning. Let the returned local
use that storage from the start. The call still gets private storage
even when the callee has observable side effects. Only apply this to
optimized direct calls with one return and the existing proof that
the read can wait until that return. This leaves krg and scale-one
generated executables byte-identical in the initial experiment.

On Linux the stack reservation in new_interp went from 2,648 to 1,128
bytes and the last memcpy disappeared. A scratch program returning
80,000 blocks of 512 words plus a total exercised the new path in LLVM
on both hosts. Its checksum 9575354004255273983 matched an independent
C implementation. In the prototype, 16 pairs took 38.30 → 38.20 ms on
Linux and 51.70 → 50.96 on Mac. The final planner records the slot once
per function instead of scanning again at each return.

Initial compiler rebuilds on the baseline sources improved in six of
six Linux pairs (2131.93 → 2106.74) and five of six Mac pairs (1519.10 →
1497.65). This did not repeat on the final sources. Linux 2300.31 →
2298.94 (3/6), Mac 1539.14 → 1545.58 (1/6). Two warmups in each block,
each rebuilt compiler checked its source. In 14 final release build
pairs kawk measured 295.84 → 290.69 on Linux (7 wins) and 234.50 →
233.07 on Mac (8 wins). No reliable build speed claim.

Final kawk medians over 16 alternating pairs on the 500k log, verified
against system awk. Linux pinned to CPU 2. Same application binaries
as the prototype when built from the same paths.

| Host | Sum | Regex count | Field lengths |
|---|---:|---:|---:|
| Linux | 19.93 → 19.73 | 10.12 → 10.21 | 23.41 → 23.10 |
| M4 Pro | 28.54 → 28.57 | 14.40 → 14.60 | 31.24 → 31.04 |

The first Linux regex block lost 24/24 at 10.14 → 15.19. On repeating
the same binaries on CPUs 2, 4, 6 and 0, the loss was 0.06–0.07 ms
on each core. The larger excursion remains unexplained. The smaller
regression is repeatable. Keep the stack and copy saving, with no
claim of a general runtime speedup.

Stages 2 and 3 matched byte for byte per host. All 226 self-tests
passed in debug and release on both hosts. Six focused Go tests passed
on each. Both modes passed large_aggregates and out_large_result and
the kawk corpus including the buffered record and I/O checks (562 Mac,
535 Linux with 27 platform skips). The large_aggregates release IR
alone did not exercise the new placement, hence the separate block
test and the IR regression checking the overwrite fallback. Go seed
check and bootstrap hash passed. No M1 Pro rerun.

## 2027-01-01 · Move large union fields directly between slots

In hosted bulk lowering, unpack fields over 128 bytes with memcpy.
The validator requires non-borrowed slots. Literal placement excludes
unpack sources and destinations. Keep zero-sized fields skipped and the
same move and cleanup sequence. This leaves construction and the freeze
of payload words untouched.

Compared to 5d10338b, six alternating compiler rebuild pairs after two
warmups on identical baseline sources with a warm runtime cache. Each
rebuilt compiler checked selfhost/main.kern. Median release wall ms
Linux 2280.25 → 2247.46 (4 wins), M4 Pro 1479.33 → 1467.91 (3 wins).
Small differences with mixed pair counts. Keep for avoiding aggregate
scalarization, with no general speed claim.

Stages 2 and 3 matched on both hosts. All 227 self-tests passed in
debug and release, including the mixed scalar and large field IR test.
Both modes passed large_aggregates, out_large_result and the kawk corpus
(562 macOS, 535 Linux, 27 Mac-only skips) plus buffered input and error
cases. Go seed check and input hash passed. No M1 Pro run.

## 2027-01-01 · Library callback visibility in the Go seed

The mesh benchmark exposed a placement effect. Changing an untimed
remainder in turn shifted a comparison function across an LLVM unit
boundary. A library function value has a local adapter to supply source
location arguments. Give its unit an available_externally copy of the
short leaf body when necessary. Only its owner emits machine code for
the symbol. Keep normal declarations in dev, debug, frame-preserving
and source-debug builds. This change is specific to the Go backend.

Compared 4bb6149a and candidate on the original benchmark and the
equivalent turn rewrite documented in bench/mesh. Eight interleaved
runs per binary, reversing order on alternate runs. Six rounds each,
64 small and four large calls per sample, median thread CPU µs per
call. Pinned Linux to CPU 2. Checked equal mesh and normal records,
successful completion and the benchmark's internal checks.

| Host and workload | Original | Rewritten |
|---|---:|---:|
| M4 Pro small weld | 46.64 → 31.37 | 30.83 → 31.32 |
| M4 Pro large weld | 1313.94 → 1187.01 | 1177.19 → 1190.60 |
| M4 Pro small edges | 488.89 → 407.46 | 520.62 → 405.84 |
| M4 Pro large edges | 10472.11 → 8654.89 | 10485.05 → 8659.46 |
| Linux small weld | 57.87 → 32.25 | 33.14 → 33.36 |
| Linux large weld | 1818.30 → 1388.85 | 1391.28 → 1386.22 |
| Linux small edges | 837.78 → 580.14 | 830.84 → 578.65 |
| Linux large edges | 15292.65 → 10404.31 | 15194.98 → 10481.29 |

Welding on the rewrite was already fast and occasionally slowed
slightly. Smooth normals on the original moved 150.11 → 150.23 and
2363.69 → 2364.03 on Mac, 245.10 → 244.76 and 3914.26 → 3909.32
on Linux. Self-hosted normals remain a separate investigation.

There is a compile cost. In 12 pairs after two warmups, release mesh
builds rose 286.28 → 289.92 ms on Mac and 285.25 → 293.91 on Linux,
losing every pair. Each binary passed the benchmark parser. The first
krg attempt used a single source file and failed on missing project
types. Rebuilt from the project directory, compared output with grep
and got identical executable hashes across versions per host. Medians
were 279.87 → 280.38 and 281.54 → 284.42 ms across the two hosts.

Bootstrap with refreshed pin and the LLVM and native backend suites
passed on both machines. Mac LLVM lint and focused race tests passed.
No M1 Pro rerun.

## 2027-01-01 · Inline floating-point helpers across self-hosted release units

Decimal spellings share the IR string pool with text. The import planner
excluded even helpers using only 0.0. Their emitted private constants
also preceded the definition, breaking linkage rewriting if imported.
Skip unused storage and let floating-point results and predicates through
the existing import budget. Text, bytes and test references stay private.

Four alternating blocks of six welding rounds, median thread CPU µs per
call, 64 small or four large calls per sample. Linux pinned to CPU 2.
All non-timing records matched. Third column gives the original single
unit build for comparison.

| Host and operation | Split before → after | Single unit |
|---|---:|---:|
| M4 Pro small normals | 175.56 → 151.14 | 147.39 |
| M4 Pro large normals | 2766.38 → 2373.11 | 2316.39 |
| M4 Pro large edges | 9201.06 → 8772.42 | 8618.88 |
| M4 Pro large weld | 1202.37 → 1232.91 | 1179.24 |
| Linux small normals | 296.08 → 219.75 | 219.44 |
| Linux large normals | 4764.17 → 3517.83 | 3510.32 |
| Linux large edges | 11532.06 → 10591.60 | 10683.64 |
| Linux large weld | 1477.07 → 1480.66 | 1417.62 |

Small weld regressed 36.11 → 36.63 and 37.33 → 38.22. A 32-step cap
left Linux large normals at 4161 µs. Allowing all decimal helpers raised
kawk build CPU about 4% on both hosts. Excluding only aggregates still
cost 2% on Linux, so prefer the narrower rule.

Clean release wall ms, warm runtime, eight alternating pairs after two
warmups. Checked mesh completion, kawk output, krg matches and generated
checksum. krg and generated binaries remained byte-identical per host.

| Host | Mesh | kawk | krg | Generated scale one |
|---|---:|---:|---:|---:|
| M4 Pro | 155.92 → 155.96 | 235.02 → 242.04 | 176.97 → 179.88 | 324.79 → 323.19 |
| Linux | 155.36 → 155.51 | 299.76 → 305.38 | 225.50 → 216.72 | 294.80 → 290.58 |

kawk build CPU rose about 1.2% on both hosts. Keep the change for
smoothing. The 250 ms clean release goal remains open.

Both hosts reproduced stages 2 and 3 byte for byte and passed 228 debug
and release self-tests, aggregate fixtures, inlining, parallel emission,
library trap and dev rerun checks. The kawk corpus matched 562 cases on
Mac and 535 on Linux in both modes. Linux skipped 27 Mac-specific cases
and both Wasm library subtests. Mac passed both widths. No M1 Pro rerun.

## 2027-01-01 · Ask the runtime for the process ABI

Rejected an LLVM experiment on high fan-out arithmetic leaves. Adding
nounwind, willreturn and memory(none) to calls in a scratch scale-one
build gave 321.71 → 317.39 ms on M4 Pro and 289.83 → 289.87 on Linux.
Both checksums passed. There was no consistent win, and the prototype
did not account for trapping left shifts. No attribute changes landed.

A direct libc uname probe cut M4 Pro LLVM emission for a tiny program
from 5.85 to 4.71 ms and a clean release build from 78.97 to 77.71 ms.
Rejected it because the interpreter trapped on the foreign call in
test_linker_preference. The hosted runtime now identifies its own ABI
using C target macros. Both interpreters expose the same process query.
The old ELF and command probes remain fallbacks for unknown targets.

Paired wall medians in ms after four warmup pairs. Alternated order,
compared LLVM after removing the new declaration, and ran every binary.

| Host | Tiny emission (100 pairs) | Aggregate emission (60) | Tiny release (30) |
|---|---:|---:|---:|
| M4 Pro under load | 15.49 → 11.41 (83 wins) | 17.58 → 11.64 (52) | 126.75 → 123.68 (19) |
| Linux x86-64 | 2.43 → 2.51 (62) | 2.89 → 2.82 (42) | 41.49 → 41.47 (16) |

Linux release build medians over eight pairs with warm runtime support
and fresh application objects were 156.01 → 156.70 for mesh, 300.76 →
302.34 for kawk, 211.38 → 205.73 for krg and 287.29 → 288.64 for
generated scale one. No convincing Linux wall-time win. M4 Pro ran
concurrent test suites, so its timings do not establish quiet build
performance. A Mac generated run failed the stable binary hash check
during a runtime header update. Repeated with fixed inputs. Application
checks covered mesh completion, kawk demo output, krg search matches and
the scale-one checksum. No M1 Pro rerun.

Loaded Mac application medians in the same order were 283.71 → 286.94,
351.36 → 332.20, 733.06 → 776.10 and 964.17 → 860.90 ms. The last two
come from the repeat. These fluctuated too much to attribute to the patch.

Bootstrap, byte-identical second and third stages, 228 self-tests in both
modes, host target tests and the ABI table and corpus passed on both
machines after adding the missing header contract and process fixture.
The hosted inventory lowered 603/603. An x86-64 compiler under Rosetta
emitted the x86-64 triple and passed the interpreted linker preference test.
The full Mac Go interpreter suite had one timing mismatch in io_linebuf
under load (1.95 s vs its 1.72 s limit). Two focused repeats of compiled
vs generic interpretation of that fixture and process_target passed in
debug and release without changing the limit. LLVM, hosted runtime and
focused lint passed. The separate Linux target fixture adjustment checks
all three C jobs when splitting the debug runtime.

### One-shot release code generation on Apple silicon

Opt-in Homebrew LLVM 23.1.8 worker on M4 Pro. Eight alternating measured
pairs after two warmups, warm runtime, fresh executable and no application
object cache. Median full release build milliseconds and child CPU ms
include the driver and link. The host was shared.

| Workload | Clang wall → batch | Batch wins | Clang CPU → batch |
|---|---:|---:|---:|
| Mesh welding | 156.64 → 133.93 | 8/8 | 636 → 501 |
| kawk | 323.75 → 240.79 | 6/8 | 2155 → 1546 |
| krg | 210.72 → 183.27 | 8/8 | 1417 → 1062 |
| Generated scale 1 | 321.09 → 284.72 | 7/8 | 3002 → 2415 |

All executable digests agreed within each workload. Ran the mesh smoke
test, kawk golden output, krg search oracle and generated checksum on
every build. Scale 1 remains above 250 ms. M1 Pro still needs qualification.

A missing worker object initially consumed the direct link plan and
changed the fallback binary. Validate the objects before taking the plan.
A marker test distinguishes a successful batch from silent fallback.
The worker stays opt-in and rejects library version drift.

On the 6ce0ced3 snapshot plus the worker, compiler binaries agreed across
default and opted-in builds and the next rebuild on both hosts. Linux
x86-64 exercised the normal release fallback. Both hosts passed 229
self-tests in each mode. The kawk corpus matched 562 cases on macOS and
535 on Linux with 27 macOS-specific skips. The preceding host target
change also passed the full Linux Go interpreter suite.

### Keep a callback consumer with its only caller in seed releases

Unrelated source size changes moved the specialized sort out of the
welding unit. LLVM then lost the concrete comparator. Group bounded
chains of callback consumers before balancing Go seed release units.
Internal linkage applies only to those consumers. Multiple callers,
function references, pinned roots, frame tracking, debug and dev builds
retain their previous visibility.

Measured with the pending mesh and edges sources from a722c181 in scratch.
Four blocks with reversed order, six samples per block, thread CPU µs per
operation, identical non-timing records. Before → after, small / large.

| Machine | Weld | Edges | Normals |
|---|---|---|---|
| M4 Pro | 44.29 → 31.96 / 1253 → 1162 | 312 → 278 / 7182 → 6922 | 157 → 157 / 2470 → 2484 |
| Linux x86-64 | 62.70 → 32.23 / 1978 → 1381 | 549 → 427 / 10053 → 8040 | 260 → 260 / 4156 → 4146 |

Original library small weld was 31.19 and 32.36 respectively. Large
normals still lag the original 2340 and 3910. Investigate geometry
leaf placement separately. Both hosts passed LLVM, native, hosted
inventory and bootstrap on the main library. Local LLVM lint passed.

### Give LLVM bounded float leaf bodies across seed units

The independent quiet M4 rerun of the library change found no consistent
normals penalty (small/large ratios 0.986/0.989). Compare directly against
merged 26f66578 instead. An initial policy grouped single-caller library
float functions of weight up to 256 with the caller. It sped up normals
but BVH picking builds jumped from 249 to 623 ms and 353 to 621 ms.
Reject that policy. The timing parser also tried to sum the execution
order label, so no BVH runtime claim for that trial.

Instead import only bounded float leaf bodies as available_externally,
excluding calls and private strings. On the pending sources the BVH
build pairs were 249 → 250 and 306 → 302 ms. Five BVH shapes had
aggregate CPU ratios 0.95–1.04 and three sweep shapes 0.87–1.01.
All non-timing records matched using the benchmark parsers.

On merged sources, same four alternating blocks and CPU µs as above.

| Host | Small / large normals | Small / large weld | Small / large edges |
|---|---|---|---|
| M4 Pro | 159.74 → 150.85 / 2526 → 2366 | 32.35 → 32.12 / 1190 → 1203 | 282 → 274 / 7200 → 7118 |
| Linux | 261.31 → 229.64 / 4170 → 3672 | 32.33 → 33.06 / 1383 → 1407 | 430 → 418 / 8080 → 7939 |

Accept a 1–2% large weld cost for 6–12% faster large normals. Five
alternating clean release build pairs after two warmups verified all
outputs. Mesh build wall ms were 361 → 302 on a busy Mac and 238 → 240
on Linux. The kawk, krg and generated executables stayed byte-identical
per host. No general build speed claim. Both hosts passed backend tests,
hosted inventory and bootstrap. Local lint passed and bootstrap and
inventory passed again on f9c1bc7a with the updated pin.

### Linux release worker and job caps (experiments only)

Adapted the forked release helper to Ubuntu LLVM 18.1.3 in scratch.
Eight alternating pairs after warmup on saved IR, object generation
only. Median wall / aggregate CPU ms, Clang → worker.

| Workload | Units | Wall | CPU |
|---|---:|---:|---:|
| krg | 9 | 183 → 193 | 1291 → 1168 |
| kawk | 16 | 272 → 250 | 3125 → 2758 |
| Generated scale 1 | 16 | 249 → 227 | 3502 → 3168 |

All 41 disassemblies including relocations agreed. Objects differed.
The first krg object lacked Clang's .llvm_addrsig section and matched
only when Clang omitted it in a diagnostic comparison. Keep Clang's
normal metadata. No Linux release worker integration or runtime claim.

Also tested full release builds with the worker qualification snapshot,
warm runtime and no app cache. Four rotating rounds after two warmups.
All executable digests were stable per setting, and every generated
checksum, kawk demo and krg search oracle passed. Median wall ms.

| Host and job caps | Generated | kawk | krg |
|---|---|---|---|
| M4 worker 8/10/12/14 | 422/326/271/275 | 240/221/202/210 | 206/180/175/171 |
| Linux Clang 8/10/12/16 | 503/462/345/290 | 328/350/309/296 | 205/205/216/219 |

No default change. Reducing concurrency saved CPU but missed 250 ms
on the generated build. krg used identical binaries at 10 and above.

### Release stack reuse, machine code and linker trials

The scale-one release traces put 15 of the 16 most expensive Linux
machine functions in large callers with repeated aggregate setup.
In saved IR only, marked the start of each private result buffer and
the end after its final borrowed call in those generated rows. Across
512 buffers this cut Linux f.52's stack subtraction from 10,648 to
2,328 bytes. Mac executable size fell from 588,840 to 572,328 bytes.

Twelve alternating pairs after two warmups, with a Clang wrapper replaying
the same original or marked units. The execution workload is a chain
of 2,000 varying seeds with fixed depth and an accumulator starting at
zero. Every result matched 2668303414855674890, one less than the older
trial. Use this run’s baseline for comparison. Median build / run wall ms on Linux
300.16 → 297.84 / 127.81 → 127.87, and Mac 413.11 → 426.33 / 125.48 →
125.36. Do not ship lifetime annotations on that evidence. A general
implementation would also need proof of each borrow's last use.

With the same unmarked inputs, kept default O2 passes but switched
the LLVM machine from Default to Less in scratch helpers. Eight pairs
after two warmups, object generation / execution wall ms. Linux
216.56 → 215.46 / 129.32 → 128.28 and M4 Pro 190.41 → 198.80 /
125.56 → 125.65. No convincing compilation saving.

M4 worker timings with a timestamping launcher, eight samples after two
warmups. Corrected an initial clock mismatch before measuring. Median
before / during / after the worker, ms, with normal scale-one input
38 / 221 / 27, kawk 26 / 150 / 26 and krg 19 / 111 / 24. Replaying the
repeated workload link job ten pairs after warmup took 24.03 ms with
Xcode ld and 28.14 with ld64.lld. Omitting the outlining option on
Xcode ld gave identical executables in 23.28 vs 22.96 ms over 16 pairs.
Keep Xcode ld and its normal flags.

### Avoid scanning bounds facts for a newly defined value

In a Linux sampling build, 343 of 4,978 instruction samples during
compiler emission landed in send_bounds, 337 in solve_bounds and 159
in Bounds.add. The sampled compiler emitted identical LLVM to the
unmodified one on selfhost/main.kern.

An instruction's first incoming path cannot have evaluated that same
definition. Later joins only intersect the initial facts. Skip scanning
for the definition before each step. Insert both directions of simple
fresh equalities directly, preserving edge order and the 256-edge cap.
Stores still invalidate the slot before insertion. Keep vector alias
invalidation and expression recipe invalidation.

On 432474be, release LLVM emission wall medians in ms, twelve alternating
pairs after two warmups. Identical output in every pair. The initial krg
file-only invocation failed on unresolved names. Measured the full project.

| Input | M4 Pro | Linux x86-64 |
|---|---:|---:|
| Compiler | 233.33 → 219.20 | 241.28 → 227.52 |
| krg | 23.50 → 21.48 | 18.92 → 17.81 |
| kawk | 30.73 → 29.72 | 29.09 → 27.73 |
| Generated | 41.06 → 41.01 | 41.04 → 41.22 |

The compiler won 12/12 on both. Existing proof reuse limits the effect
on edited tests. Ten alternating structural edit pairs with clean checks,
LLVM workers and M4 JIT / Linux LLD gave self-live 92.75 → 92.60 /
108.66 → 108.14 ms and krg helper 12.84 → 12.71 / 13.71 → 13.68.
Self-body rose 93.10 → 93.41 / 108.61 → 108.90. Same tests and object hits.

An assertion build checked every skipped removal and fresh endpoint
during 611 corpus invocations plus the compiler, generated and mesh
inputs. That build and the final compiler matched baseline exit status,
stdout and stderr on both hosts. 595 produced LLVM, 16 lacked a main
and three had Wasm entry diagnostics. Two successive rebuilds matched
on each host. All 230 debug and release self-tests passed, as did
focused bounds, budgets, checked loops, inlining and trap tests. The
Mac-only JIT standby budget test passed separately with its runner.
No M1 Pro rerun.

### Reuse incoming buffers and matching prefixes at bounds joins

The first incoming path gives the join its two buffers. Later paths
skip the identical prefix when intersecting unique facts. Index the
remaining tail after four mismatches if at least 24 entries remain.
Changing the bucket coefficients spreads consecutive pairs across all
512 slots. Full equality, swap removal order and proof fuel are unchanged.
A separate dirty flag for duplicate queue entries gave mixed results
(M4 228.48 → 225.11 ms, Linux 226.83 → 227.24) and was dropped.

Against 498d0605, 12 alternating release LLVM emission pairs after two
warmups, median wall ms. Every pair produced identical output.

| Input | M4 Pro | Linux 9800X3D |
| --- | ---: | ---: |
| Compiler | 213.37 → 205.72 | 227.43 → 220.46 |
| krg | 20.82 → 20.31 | 17.86 → 17.71 |
| kawk | 29.85 → 29.47 | 27.46 → 27.18 |
| kload | 13.79 → 13.40 | 10.95 → 10.79 |
| Generated | 42.52 → 42.38 | 42.18 → 42.00 |

The compiler won all pairs on both hosts. An earlier busy M4 run of
the indexing change alone won 9/12 but regressed in median wall time
(363 → 412 ms). Ten alternating edit pairs with clean checks and LLVM
workers showed little consistent change. M4 JIT self-live apply fell
95.74 → 93.31 ms but revert rose 92.54 → 93.90. Linux LLD apply fell
109.18 → 107.96 and revert 108.62 → 108.31. krg helper apply measured
12.94 → 12.80 and 13.59 → 13.62 respectively. Same hits and selections.

Both machines matched the previous corpus comparison on all 614 inputs,
produced byte-identical successive compiler builds and passed 231 tests
in each of debug and release. Focused bounds, budget, trap and inlining
tests passed. The Mac JIT standby test skipped on Linux. No M1 rerun.

### Replay lexical bindings in dev after body edits

Linux CPU sampling across 44 warm self-live edits and reverts found
Index.walk the largest named sample group (288 samples). A scratch
leaf shortcut alone moved Linux self-live from 107.60 to 107.83 ms
and M4 from 91.63 to 91.05. Dropped that change.

Instead, keep one executable cycle's declaration and binding vectors.
Collect globals anew. Replay a file only for a retained tree with
matching module layout, visibility, imports and unchanged declarations
outside edited bodies. Rebase local IDs after earlier files gain or lose
locals. Type, access and lowering checks still run. Check-only cycles
and invalid graphs discard the cache. The extra retained index costs
memory proportional to declarations and references.

Against 49a1214a, 12 alternating pairs after warmup using
structural_edits.py --clean, LLVM workers, M4 JIT and Linux LLD.
Applied edit medians in ms, including the test response.

| Edit | M4 Pro | Linux 9800X3D |
| --- | ---: | ---: |
| Compiler selected test | 92.87 → 82.77 | 108.30 → 102.10 |
| Compiler unselected body | 92.63 → 83.11 | 108.01 → 102.19 |
| krg body | 11.93 → 11.17 | 12.88 → 12.21 |
| krg helper extraction | 12.56 → 12.67 | 13.49 → 13.79 |
| stream-log limit | 10.15 → 9.67 | 10.80 → 10.19 |
| kload addition | 9.17 → 8.59 | 10.01 → 9.47 |

The selected edit and revert won all pairs on both hosts. Adding a
helper changes declarations, so the walk is repeated. The helper revert
was mixed at 12.66 → 12.57 and 13.57 → 13.60. Hits and selection matched.
A separate instrumented build checked every declaration and binding
against fresh resolution across 20 structural edits and their reversions
on both hosts. The permanent tests shift local IDs in both directions
and rename a referenced global without changing declaration count.

Both machines reproduced compiler bytes across successive stages and
passed 232 self-tests in each mode. The same 614 corpus runs matched
exit status and both output streams. 30 focused Go tests passed on
Linux, 29 on Mac with the Linux linker test skipped. Go seed check
passed in the shared checkout. No M1 Pro rerun.

### Index member lookups and record field positions

The warm profile also showed repeated scans for field positions and
method selections. Keep ordered owner lists for iteration. Add a
separate bucket chain indexed by owner and spelling with full owner,
kind and spelling comparisons. The oldest matching entry still wins.
Store the field ordinal at collection and preserve the old field count
for unknown names. This adds three words per member and one bucket
per owner slot. The member test forces all owners into one bucket.

Against 40a9ec6e with the same 12-pair methodology as above, compiler
selected edits took 88.45 → 80.24 ms on M4 and 102.52 → 95.17 on Linux,
winning every pair. Unselected edits took 84.63 → 76.82 and 102.71 →
95.56. Small edits were mixed. The krg body took 12.37 → 12.52 and
12.17 → 12.16. Helper extraction took 13.20 → 13.13 and 13.48 → 13.67.

Twelve alternating pairs of release LLVM emission after two warmups
matched bytes. Compiler emission fell 209.27 → 204.66 ms on M4 (11/12)
and 224.21 → 217.24 on Linux (12/12). The krg medians rose 22.64 →
23.35 and 17.45 → 17.57. Generated rose 46.78 → 47.29 and 42.30 →
42.35. Both hosts matched all 614 corpus invocations, reproduced
compiler bytes and passed 232 internal tests in each mode plus 22
focused Go tests including type, ownership, generic and method cases.
Go seed check passed in the shared checkout.

### Combined release check from 432474be through the member index

Six alternating pairs after two warmups. Same final input sources in
the isolated benchmark tree, default clean release builds, isolated
warm runtime and no cached application objects. Each workload produced
one executable hash per host. Verified generated checksum, krg search
queries, kawk output, mesh completion and compiler self-check on each
build. Median wall ms, M4 Pro and Linux 9800X3D.

| Program | M4 Pro | Linux |
| --- | ---: | ---: |
| Generated scale one | 352.88 → 341.53 | 288.53 → 287.30 |
| krg | 196.60 → 192.12 | 205.64 → 216.20 |
| kawk | 310.54 → 304.54 | 304.68 → 299.39 |
| Mesh | 175.87 → 176.16 | 157.11 → 156.84 |
| Compiler | 1708.34 → 1710.87 | 2283.88 → 2293.29 |

A separate 24-pair krg release repeat against 40a9ec6e isolated the
member index. Medians rose 185.94 → 190.13 on M4 and 206.45 → 214.61
on Linux. The candidate won 12/24 and 13/24 respectively. Keep
monitoring this possible regression. No reliable clean build win.

The combined 12-pair dev comparison against the earlier compiler
was clearer. Same worker setup and clean checks as above, applied edits.

| Edit | M4 Pro | Linux |
| --- | ---: | ---: |
| Compiler selected test | 94.60 → 76.48 | 109.21 → 94.45 |
| Compiler unselected body | 92.45 → 75.87 | 108.98 → 94.59 |
| krg body | 13.06 → 11.99 | 12.98 → 12.19 |
| krg helper | 13.82 → 13.60 | 13.77 → 13.69 |
| stream-log limit | 10.39 → 9.82 | 10.83 → 10.19 |
| kload addition | 9.42 → 8.70 | 10.08 → 9.49 |

No change in hits or test counts. No M1 rerun. The general 10 ms
target remains open, as does the 250 ms scale-one release target.

### Carry forward ownership results for unchanged dev trees

After c0780a26, 44 warm Linux self-live requests still sampled
Typing.flow_call 147 times, flow_statement 88 and flow_expr 76.
Ownership flow reads local bodies and external declaration contracts.
Reuse a successful pass only for trees moved intact by the loader when
the manifest, module layout, imports and all bytes outside function
and destructor bodies still match. Recheck changed files, including
generic functions, and continue to type and lower the entire program.
A type error keeps the full parameter diagnostic pass. Failed checks
and switching to the separate check-only path clear the certificate.

Twelve alternating pairs after warmup with structural_edits.py --clean,
LLVM workers, Mac JIT and Linux LLD. Applied edit medians in ms against
c0780a26, using the same isolated sources on each side.

| Edit | M4 Pro | Linux 9800X3D |
| --- | ---: | ---: |
| Compiler selected test | 83.88 → 72.38 | 95.32 → 82.61 |
| Compiler other body | 83.84 → 71.07 | 95.53 → 82.64 |
| krg body | 11.32 → 10.40 | 12.03 → 11.36 |
| krg helper extraction | 13.25 → 13.12 | 13.58 → 13.76 |
| stream-log limit | 10.68 → 10.12 | 10.18 → 9.69 |
| kload addition | 9.19 → 8.71 | 9.46 → 8.97 |

Both compiler edits and the krg body won all 12 pairs on both hosts.
Helper extraction invalidates declarations and showed no consistent
win. The Mac prototype measured 77.55 → 66.06 on the compiler selected
edit. The final run with explicit validity and manifest guards took
longer on both sides. Selection and object hits agreed throughout.

A scratch compiler repeated the omitted ownership passes, trapping on
any finding. All 20 structural edit and revert scenarios passed on both
hosts. A permanent two-file test compares exact warm and fresh errors
when a changed body reads uninitialized storage and when a parameter
switches from view to own, invalidating an unchanged caller. Both hosts
passed 39 focused Go tests, 232 internal tests each in debug and release,
successive stage byte comparison and 614 LLVM or diagnostic comparisons.
Go seed check passed locally. No M1 run in this batch.

### Allocate call metadata on first use

Reserving the exact symbol and label counts was inconclusive. Twelve
pairs of compiler LLVM emission gave 204.73 → 199.99 ms on M4 (6 wins)
and 215.93 → 217.15 on Linux (2 wins). Linux self-live was effectively
flat at 82.64 → 82.59. Dropped this change.

Instead replace the full CallMode record per syntax node with a row
index. A read of an untouched node returns the shared zero row. The
first write gets a distinct row. Check-only edits roll back the node
and row counts together. The new regression covers sparse updates,
growth, repeated writes and reusing offsets after three rollbacks.

Against 37b24a66, 12 alternating pairs after two warmups compiling the
same selfhost tree. Median peak RSS from wait4 in MiB and wall ms,
stdout discarded.

| Operation | M4 Pro MiB | M4 ms | Linux 9800X3D MiB | Linux ms |
| --- | ---: | ---: | ---: | ---: |
| check | 131.48 → 112.56 | 75.76 → 73.18 | 127.57 → 108.11 | 86.91 → 79.13 |
| release LLVM | 208.24 → 190.93 | 204.34 → 200.66 | 184.48 → 167.29 | 207.61 → 201.88 |

The same 12-pair structural edit protocol with fresh verdict checks
gave Linux self-live 82.80 → 78.18 ms (12 wins), krg body 11.19 →
11.30, helper 13.41 → 13.60, stream-log 9.58 → 9.66 and kload 8.91 →
8.98. M4 self-live was 70.60 → 69.58, but self-body swung from
186.36 → 148.01 on apply to 69.23 → 82.42 on revert. A separate
20-pair M4 repeat gave self-live 76.66 → 76.34 (10 wins), self-body
72.29 → 73.06 (9 wins) and krg body 10.92 → 10.90 (9 wins).
No reliable M4 edit win. The memory reduction is the main reason to
retain the change.

Both hosts passed the independent, helper and split-helper check
sequences over 12 rounds. Selfhost split-helper total rose 2.989 →
3.137 ms on Linux and 12.836 → 13.406 on Mac across six requests.
Each individual selfhost request median stayed under 3 ms. Both
hosts passed 57 focused Go tests including language server, dev,
ownership and type checking, all 233 internal tests in each mode,
byte-identical stage rebuilds and 614 output comparisons. Local Go
seed check passed. No M1 run.

## 2027-01-01 · Linux throughput after sparse call metadata

Ran the harness with the self-hosted release compiler through dd274e0a
on the same isolated source snapshot used for the compiler comparisons
(432474be plus compiler updates). Ryzen 7 9800X3D, seven interleaved
rounds, load 1.45–2.43. All 13 checksum groups agreed. Clang 18.1.3
differs from the locked 23.1.4, so these results apply to this host
and toolchain. This measures current performance against other languages.
It does not attribute any runtime improvement to the compiler edits.

Equal-weight geometric mean Kern/C throughput was 1.472× (paired 95%
interval 1.463–1.482). The lowest two ratios were hash table 0.93
(0.92–0.95) and buffer pool 0.94 (0.93–0.95). All 13 lower bounds
exceeded 0.90. Concurrency contributes heavily to the mean.

| Release Mops/s | Kern | Go 1.27.3 | Blood 0.0.26 | Rattle 3237c1496bb7 | Paired Kern/Rattle (95% interval) |
| --- | ---: | ---: | ---: | ---: | ---: |
| Thread pool | 69.7 | 42.3 | 11.1 | 84.7 | 0.822 (0.811–0.834) |
| Locked map | 97.2 | 42.4 | 11.3 | 113.9 | 0.854 (0.849–0.859) |
| Lock-free queue | 988.6 | 589.7 | 918.4 | 1177.8 | 0.840 (0.795–0.887) |

Rattle leads throughput on all three. The pool and map have lower
reported p99 in Kern than in Rattle (2247 vs 4930 and 1409 vs 4953 ns),
but Go posted 783 and 1311 ns. Tail samples vary substantially. Preserve
latency and the mutex ownership checks in subsequent experiments.

### Keep the two terms of checked indices visible to LLVM

Linux pool disassembly showed a single bounds guard and vectorized
loads, but LLVM 18 generated separate OR instructions to calculate
the address of almost every vector in a masked block. In scratch IR,
disabling unrolling or specifying factors of four or eight slowed
100 rotating runs from 14.55 to 14.94, 15.59 and 14.99 ms. Adding
inbounds alone left the repeated address calculations intact. Discarded
those variants. A split address without any hints or barriers let the
loads use constant displacements. It won 100/100 against the original
(14.36 → 13.58 ms).

Hosted optimized native code now uses two plain GEPs for an index
computed by a checked U64 add. The sum still feeds the bounds check.
No operand is reevaluated, neither address adds an inbounds assertion,
and the trap sites and order stay intact. Debug, Wasm and freestanding
keep the original form.

Against dd274e0a on the same isolated inputs, alternating medians in
ms. First three rows use internal timings for 80 pairs, remaining rows
use process wall time for 20 pairs with 150,000 generated text records.
All outputs or checksums agreed, with independently sorted bytes and
100,000 matching lines checked as well.

| Workload | Linux before → after (wins) | M4 before → after (wins) |
| --- | --- | --- |
| Thread pool | 14.253 → 13.474 (80) | 26.023 → 26.045 (41) |
| Locked map | 42.085 → 42.131 (36) | 145.662 → 146.290 (38) |
| Lock-free queue | 8.053 → 8.062 (41) | 11.440 → 11.282 (44) |
| ksort | 7.325 → 6.869 (15) | 13.869 → 13.170 (16) |
| kawk sum | 6.179 → 6.148 (14) | 10.997 → 10.912 (9) |
| ksearch single worker | 13.961 → 13.633 (14) | 17.517 → 17.649 (8) |

Linux median pool p99 stayed at 1980 ns. M4 map median p99 moved
4292 → 4562.5 ns, with little change in throughput. No general
concurrency win claimed. The five-language comparison above predates
this change.

Both map and queue binaries were byte-identical on each host, as was
the M4 pool. Timing differences there are noise. Eight alternating
release build pairs with warm runtime inputs gave M4/Linux compiler
1669.36 → 1626.65 / 2176.83 → 2162.64 ms, generated scale one
322.41 → 323.59 / 287.41 → 289.55 and kawk 236.11 → 230.45 /
298.58 → 300.72. Only two of eight generated pairs improved on each
machine. Some Linux compiler builds overlapped trap tests. Treat these
as regression checks, with a possible small generated build cost.

Both hosts passed 233 internal tests in each mode, 22 focused Go tests
and byte-identical rebuilds with matching source paths. Of 614 release
comparisons, 396 LLVM outputs and 19 diagnostic results matched exactly.
In 199 outputs the only differences were split GEPs, checked against
the original base, element type and both operands of the original sum.
Local Go seed check and bootstrap input hash passed. No M1 measurement.

## 2027-01-01 · Release time by phase after checked index addressing

Profiled the same isolated inputs through 57aaa296 with an external
Clang launcher. Timed from client start to first application IR job,
from first start through last job exit, and from there to client exit.
These intervals include launcher cost. The last includes linking and
cleanup. Used CLOCK_MONOTONIC for both processes after discovering a
different Python time origin on macOS. The wrapper masked Homebrew
toolchain detection, so restored the normal 128 PHI budget explicitly
for Mac IR jobs. Excluded the initial traced builds. Eight samples per
configuration in rotating order, medians in ms, warm runtime support.

| Host and input | Before | IR jobs | After | Total |
| --- | ---: | ---: | ---: | ---: |
| M4 generated | 35.16 | 248.97 | 24.95 | 308.16 |
| M4 kawk | 25.08 | 186.96 | 25.04 | 237.75 |
| M4 krg | 18.74 | 141.94 | 23.71 | 184.13 |
| Linux generated | 32.32 | 241.73 | 13.38 | 287.21 |
| Linux kawk | 20.90 | 266.50 | 12.98 | 300.43 |
| Linux krg | 14.41 | 187.30 | 11.45 | 213.36 |

All checksums, field extraction and search smoke checks passed. An
initial krg invocation on main.kern alone omitted sibling sources and
failed resolution. Measured the full project in its module directory.
For a 250 ms total at these measured overheads, the generated program
needs roughly 190 ms in the 14 Mac jobs and 204 ms in the 16 Linux jobs.

On Linux LLVM 18, tried SLP scheduling budgets 500, 100 and 50.
Only 50 lowered both generated and kawk medians (283.81 and 293.32),
but krg rose to 224.61 and both application executables changed.
Discarded. With Homebrew LLVM 23 on M4, reducing the PHI budget from
128 to 16 gave 297.87, 241.21 and 186.11 ms for generated, kawk and
krg, all with identical executables. Intermediate 64 and 32 budgets
failed to improve the generated median materially.

Repeated on M4 without the profiling launcher, using two compiler
binaries differing in the PHI budget setting. Sixteen alternating pairs
after two warmups gave 334.11 → 324.41 ms generated (11 wins), 247.41
→ 247.36 kawk (8) and 187.60 → 187.25 krg (8). Reversed the starting
order for 24 further generated pairs and got 311.79 → 307.27 (14 wins).
Five compiler build pairs took 1571.47 → 1541.52 (4 wins). Only the
compiler executable changed. On identical compiler source, 16 pairs
of check took 71.80 → 71.71 and release LLVM emission 192.98 → 192.47,
each 9 wins with identical output.

Keep 128. The smaller budget won only 25 of 40 generated pairs, with
no consistent benefit to the two application builds, and risks losing
vectorization at ordinary joins. Next investigate repeated optimization
within large callers. Linux InstCombine alone accounted for 537 summed
ms in the traced generated build, compared with 217 for SLP. These are
overlapping worker times and cannot be subtracted from wall time.

## 2027-01-01 · Repeated arrays inside larger records

Inspected the large callers from the LLVM traces. In a scratch replay of
split IR, passed the address of an immediately loaded local to direct
procedures and copied the value at callee entry. Tried flat records of
two or more words (1,024 sites) and three or more (768). Neither
matched any sites in krg or kawk. Twelve rotating rounds after two
warmups, including the wrapper copying units. Linux generated wall ms
302.36 → 298.65 / 301.06, chained build 297.60 → 295.37 / 301.48.
M4 generated 446.63 → 457.17 / 450.68, chained build 446.60 → 464.67 /
457.68. Discarded. Too little benefit to justify changing how value
arguments are passed. On Mac the first scratch .app filenames exited
137. Verified the copied executable with an ordinary filename and used
ordinary output paths throughout the timed runs.

The existing shuffle optimization missed an array nested in a larger
record when the array itself fit exactly within the 128-byte cutoff.
The parent already has destination storage. Allow a single-use fixed
array in that parent to use the same two shuffle stores if all existing
eligibility checks pass, including consecutive reads of the same local,
no ownership, no padding and the lane limits. The first possible shape
has two 8-lane stores of 64-bit words. Standalone values, debug emission
and the calling convention are unchanged.

Alternating whole builds on the isolated 57aaa296 compiler inputs with
warm runtime support. The initial prototype allowed other small repeated
arrays too. The final version restricts the exception to shuffle-eligible
arrays in optimized builds. Both emitted identical generated LLVM.
Twelve pairs after two warmups in the first pass and 16 more starting
in reverse order on the final compiler. Verified 12749891652333117353
for scale one and 2668303414855674890 for the 2,000-seed chain each time.

| Median ms (wins) | Prototype | Final |
| --- | --- | --- |
| Linux scale one build | 288.29 → 280.42 (11) | 289.84 → 281.88 (14) |
| Linux chained build | 289.41 → 285.10 (8) | 285.09 → 283.32 (10) |
| Linux chained execution | 127.94 → 127.56 (9) | 127.64 → 127.87 (5) |
| M4 scale one build | 431.04 → 428.78 (5) | 384.77 → 370.44 (9) |
| M4 chained build | 464.11 → 449.25 (9) | 338.41 → 338.25 (10) |
| M4 chained execution | 197.29 → 195.03 (8) | 167.09 → 167.51 (9) |

Keep for the reproducible Linux scale-one build improvement. No
consistent runtime gain. Mac was busy (one-minute load 28.88 at the
start of the final run), so no Mac speed claim. No M1 run. On each host
kawk, ksort and krg produced byte-identical executables. Of the 614
emission comparisons only scale one changed, with four additional
shuffles. Both hosts passed byte-identical compiler rebuilds, 233 tests
in each mode and five targeted Go tests. Re-ran all three repeated
array tests after sharing the fixture checks. Local Go seed and input
hash passed.

## 2027-01-01 · Construct fieldless unions without helper calls

In the isolated release build through 3f12fddd, generated scale one
included 481 available_externally copies on Linux (615,933 LLVM bytes)
and 596 on the M4 (951,835). One branch-heavy function was imported
into every other unit. Its fieldless union also required 32 constructor
definitions per unit. Rather than changing inlining decisions for that
function, emit the tag into the union's zero initializer with insertvalue.
Keep the layout, including its empty payload array, and choose the same
i8 or i16 tag as a read. That removes 512 helper definitions on Linux
and 448 on Mac.

Initially tried this for every case with no arguments, even if another
case carries data. Dropped that version. Linux kawk summing the first
column of 180,000 generated records rose 7.27 → 7.53 ms (2/20 wins).
With 900,000 records and reversed starting order, 35.76 → 36.60 (3/20).
Mac compiler rebuilds also rose 2072 → 2203 (2/5) then 2135 → 2348
(3/8) under load. The Linux compiler rebuild improved 2190 → 2150
(5/5) then 2162 → 2161 (5/8). The first attempt at the reversed rebuild
had a missing reference variable and was discarded.

Limit the change to layouts with no fields at all. A zero-size field
still counts. On the 900,000 records the narrower implementation gave
Linux kawk 35.68 → 35.98 ms (10/20), krg search 29.04 → 29.23 (9/20).
M4 kawk 46.01 → 46.06 (11/20), krg 38.92 → 38.52 (15/20). Outputs
matched and each search returned 600,000 hits.

Final compiler, alternating clean release builds after two warmups,
runtime support warm. Wall medians in ms, wins out of ten except
compiler rebuilds (six). Checked generated checksums, kawk field
extraction, krg search and compiler self-check. Application binaries
matched the narrower runtime trial on each host.

| Workload | Linux (wins) | M4 Pro (wins) |
| --- | --- | --- |
| Generated | 280.82 → 278.49 (6) | 334.44 → 319.22 (7) |
| Chained build | 286.42 → 275.63 (9) | 289.66 → 293.45 (4) |
| Chained execution | 127.78 → 125.99 (10) | 167.96 → 164.66 (8) |
| kawk | 299.60 → 300.22 (6) | 219.24 → 229.69 (1) |
| krg | 211.09 → 210.30 (5) | 169.77 → 167.87 (8) |
| Compiler | 2183.21 → 2216.67 (3) | 1476.55 → 1643.35 (1) |

M4 load rose from 17 to 37. Reversing order gave kawk 225.74 →
226.06 (8/20) and compiler 1442.06 → 1397.57 (7/8). No reliable
compiler rebuild improvement. On Linux, 30 pairs of the resulting
compilers gave check 79.51 → 79.64 and emit-llvm 211.40 → 210.90.
Linux debug generated rose from 95.76 to 97.86 (1/10), then 97.79 →
98.05 (7/20) in reverse order. Watch that small cost. Reverse debug
kawk 81.92 → 81.06 (15/20), krg 71.40 → 68.96 (18/20).
Keep for simpler fieldless construction, fewer LLVM definitions and
lower generated release CPU time (3373 → 3285 Linux and 2908 → 2874
M4 summed ms, 10 and 9 wins).

Both hosts had byte-identical stage rebuilds and passed 233 internal
tests in debug and release. Focused tests covered 255 and 256 as final
tags and payload-bearing siblings separately. M4 ran both Wasm widths
and the freestanding boot test. Those subtests skipped on Linux. Of
614 release comparisons, 274 LLVM outputs and 19 diagnostics matched
exactly. The other 321 matched after replacing fieldless helpers and
calls with their original tag width and value. The first comparison
script confused eight zero-size payload cases with fieldless unions.
Checked for actual constructor parameters to distinguish them. Seed
check and input hash passed locally. No M1 measurement.

## 2027-01-01 · Dense enum decoder experiment

Tried replacing 31 consecutive equalities and a default returning
fieldless tags in all split copies with either a range select or a
switch. Similar patterns occur in std/io and std/signal. Scratch LLVM
only. Twelve rotating rounds after two warmups, including wrapper cost,
keeping the M4 SLP phi budget at 128. Scale-one checksum
12749891652333117353 and 2,000 varying-seed chain checksum
2668303414855674890 matched.

Median ms, baseline / select / switch, with pair wins in parentheses.

| Host | Generated release | Chain release | Chain execution |
| --- | --- | --- | --- |
| Linux | 283.00 / 285.74 (8) / 281.22 (8) | 285.27 / 281.06 (7) / 282.52 (8) | 126.08 / 126.35 (4) / 125.65 (10) |
| M4 | 361.47 / 360.89 (6) / 360.83 (6) | 478.89 / 494.29 (9) / 459.67 (7) | 166.44 / 165.91 (6) / 163.77 (7) |

Dropped both. Build improvements were inconsistent, especially on the
busy Mac. Even the most repeatable runtime gain was under half a ms.

## 2027-01-01 · First child lookup in the parser

P.kid accounted for about 68 of 3,500 samples across 44 Linux compiler
edits. An empty node already has a zero first child, and the parser only
appends children. Return that slot directly for index zero. Keep the
count check for other indices. Also tried moving child fields earlier
in Node and specializing File.child separately. Neither did as well on
both hosts. Over 12 rotating rounds, release LLVM emission for the
compiler fell from 211.83 to 209.19 ms on Linux and 192.55 to 191.41 ms
on M4, with identical output.

Twelve paired structural edits with clean comparisons, Linux native LLD
and Mac JIT. Linux self-live apply/revert medians went from 77.69/78.12
to 77.46/77.35 ms and self-body from 78.60/78.59 to 77.43/77.48.
M4 self-live went from 63.66/62.80 to 62.92/62.39 and self-body from
64.18/63.01 to 63.32/62.84. Cache hits and test counts matched.
Small edits were mixed. M4 kload-add revert rose from 8.09 to 8.22 ms
(3/12 faster), helper revert fell from 12.42 to 12.25 (10/12).

Both machines produced byte-identical successive release stages in
isolated snapshots. Each passed 233 debug and 233 release tests plus
26 focused Go tests. All 595 LLVM results and 19 diagnostics matched
the previous compiler byte for byte. Local Go seed check and bootstrap
hash passed. No new M1 run.

## 2027-01-01 · Eight-byte line indexing trial

Tried collecting LF positions in ir.Source eight bytes at a time with
a per-byte zero mask and a scalar tail. Compared against 27ee64a0 in
isolated snapshots. Output matched over 20 alternating compiler LLVM
emissions. Linux median 209.83 → 209.54 ms (12 wins), M4 191.45 →
190.97 (13). Twelve structural pairs with fresh comparisons gave
self-body apply 77.86 → 77.32 Linux and 63.26 → 62.62 M4, but M4
self-live apply 63.27 → 63.54. Linux helper apply rose 13.34 → 13.43
and M4 kload-add 7.93 → 8.04. Dropped the extra bit manipulation.
The larger opportunity is to stop rebuilding unchanged information
on every test edit. The check-only cache lacks the complete body
facts needed by lowering, so enabling it unmodified would be wrong.

## 2027-01-01 · Reuse complete body types in native debug test edits

The check-only snapshot lacks the complete facts needed by lowering.
Retain the previous successful test typing with the declaration spans
instead. Rebuild signatures, compare the interned type prefix and
per-file declaration boundaries, then copy facts only for syntax trees
moved intact by the loader. Changed files still undergo body and flow
checks. Keep the existing exact interface and configuration comparison.
Drop the snapshot after 16 reuses to bound obsolete type and call rows.

The first trial broke krg on both hosts. An inserted statement moved a
later method's absolute node offset, so an unchanged call to String.new
could no longer find its target. Storing a one-based member index lets
lowering and editor queries resolve the current scope. A second trial
excluded constant loans and missed both stream-log and the compiler
(two and 17 loans respectively). Preserve the loan paths keyed by
global declaration and field ordinal. Recheck changed initializers.

Compared with 27ee64a0 on fixed inputs, 12 alternating apply/revert
pairs with clean verdicts, same test counts and object hits. Medians
in milliseconds for applying an edit, wins out of 12 in parentheses.
Linux used native LLD and M4 Pro used JIT, both with LLVM workers.

| Edit | Linux | M4 Pro |
| --- | --- | --- |
| Compiler selected test | 78.18 → 63.04 (12) | 63.24 → 52.32 (10) |
| Compiler function | 78.08 → 63.42 (12) | 63.18 → 52.62 (11) |
| krg body | 11.19 → 10.19 (12) | 10.17 → 9.15 (12) |
| krg helper declaration | 13.45 → 13.75 (5) | 12.38 → 12.36 (4) |
| stream-log limit | 9.67 → 9.03 (11) | 9.19 → 8.68 (12) |
| kload | 8.92 → 8.23 (12) | 8.15 → 7.53 (11) |

Declaration changes still fall back. The Linux helper slowdown and
the cost of retaining a full typing snapshot deserve monitoring.
No M1 repeat. The next large remaining cost is lowering unchanged
callers even when the object worker can reuse their code.

In a separate self-live run, sampled compiler process RSS after 100
apply/revert requests rose 574 → 659 MiB on M4 and changed 297 → 294
on Linux. Reversing process order for 200 requests ended at 558 → 636
on M4 and 296 → 310 on Linux. The M4 candidate reached 652 by request
100 and stayed near that level through 150. These are resident pages,
not live allocation totals. The extra M4 memory is a real tradeoff.
Normalized replies agreed throughout.

Successive compiler builds matched byte for byte on each machine.
Both passed 233 internal tests per mode, 26 focused Go tests and
614 release output comparisons (595 LLVM, 19 diagnostics). The wider
dev suite passed 81 top-level cases on M4 and 80 on Linux, with one
and three skips respectively. The new repeated-edit regression passed
separately on both. Linux's older outer scratch test package lacked
object-count fields, so used the same consistent snapshot as the other
Linux tests. Two further paired rounds on 13 structural edit cases
matched, including a failed test and an invalid program. Clean checks
cover the first measured apply and revert of each case. Local seed
and input hash checks passed.

## 2027-01-01 · Guarded loops in small callers

Reconciled the older incremental review with the existing integration
of 9849a81e and 3bb9614e. Tested the other branch's 0b3c7f99 separately
against 47c097db, retaining the newer literal-call limits. Kept the
proposed borrowed-parameter attributes in bacd9ba3 out of this trial.
They need independent alias and Interior verification.

Two warmups and 24 alternating hash_table pairs, 5,000,000 operations
and checksum 2076684288481931776 throughout. Linux median 243.79 →
239.27 ms (22 wins), then 243.79 → 239.97 (31 of 32 in reverse order).
M4 314.66 → 325.10 (10 wins), then 308.80 → 304.49 (22 of 32).
Identical executables on each host for buffer_pool, btree, vector,
krg, kq, ksort and kdb. Two kawk queries on the 100,000-line log
matched system awk across 30 pairs. Linux sum 4.251 → 4.282 and
filter 2.339 → 2.333. M4 sum 9.093 → 9.169 and filter 6.097 → 6.197.

Eight release builds of the compiler gave Linux 2196 → 2209 ms
(4 wins) and M4 2174 → 2417 (3). Restricting the heuristic to void
callees left hash_table LLVM unchanged from the trial and restored
kawk to baseline. Nine new noinline targets remained in the compiler.
Ten pairs with that restriction gave Linux 2182 → 2177 (4 wins)
and M4 1869 → 1938 (4). Concurrent work makes the Mac timings noisy.
Hold both variants in scratch. A Linux runtime gain looks real, but
the general rule treats any bypassable call as cold. It needs stronger
evidence about the frequency of the slow path.

## 2027-01-01 · Order-independent constant loans after body replay

Independent review reproduced warm/cold disagreement at 47c097db.
Restoring all constant links made a later declaration visible earlier
than in a clean check. Both dev check and dev test changed the wording
of ACC_ESCAPE_RETURN. Closures borrowing disjoint global slices could
be rejected, while genuine overlaps could escape checking in a clean
build. Establish access constants during header checking, keep their
fresh links and preserve individual global projections through closure
and ownership checking. A second capture of the same global can touch
a different interval. Preserve whole-variable capture for locals.

Both hosts passed the repeated edit, disjoint and overlapping capture,
direct global and invalid return checks. On Linux the final candidate
reproduced its release stage byte for byte, passed 233 internal tests
in each mode and 28 focused Go cases, with identical output on 595
LLVM and 19 diagnostic comparisons. M4 checked 27 extra global cases
and ran the focused tests. The earlier order fix alone ran the broader
dev suite on both hosts. The original warm/cold diagnostic mismatch
was reproduced on both hosts before the fix. No M1 run.

Twelve paired Linux edits against 47c097db, with fresh verdicts on the
first pair, preserved the earlier speedup within a small cost. Compiler
test apply 62.88 → 63.33 ms, body 62.98 → 63.28, krg 10.22 → 10.16,
kload 8.24 → 8.38. Retain the correction for semantic consistency.

## 2027-01-01 · Reuse validated IR between large test edits

The typed body snapshot still rebuilt every function. Keep one compatible
lowering queue for split debug tests with at least 256 initial requests.
Restore function numbering before replay, replace every concrete body in
modified files, then validate and rebuild the test driver. Restart from
scratch on a changed specialization sequence, shifted array-copy symbol,
unstable layout numbering or unsupported projections. Keep the existing
16-edit expiry and limit the additional retained buffers to 64 MiB.
This limit excludes temporary memory and allocator overhead.

Against 21ba6cee on fixed inputs, twelve alternating paired edits using
bench/dev/structural_edits.py with fresh verdict checks on the first pair.
Linux x86-64 with LLVM and LLD workers, median apply in ms.

| Edit | Before | Replay | Faster pairs |
| --- | ---: | ---: | ---: |
| self-live | 63.16 | 40.03 | 12/12 |
| self-body | 62.98 | 40.47 | 11/12 |
| krg body | 10.21 | 10.18 | 5/12 |
| krg helper | 13.46 | 13.52 | 5/12 |
| stream-log limit | 8.92 | 8.98 | 5/12 |
| kload add | 8.28 | 8.32 | 6/12 |

The selfhost rows normally filter to one test. Removing both the filter
and affected selection ran all 233 tests. Six Linux pairs gave 151.03
→ 127.22 ms on self-live and 131.17 → 107.56 ms on self-body. Small
apps show no convincing gain. Under heavy M4 load, twelve filtered JIT
pairs gave 99.54 → 68.52 and 81.01 → 56.19 ms. Small edits were mixed,
including krg body 15.53 → 16.90. No quiet M4 or M1 claim.

The first prototype compared every layout request literally. One repeated
Vec acquisition caused a fallback and slowed self-live 63.18 → 72.03 ms
on Linux. Collapse only adjacent identical storage requests when comparing
traces. Preserve order and multiplicity of function requests. Thirteen
additional structural workloads passed fresh comparisons, including
invalid edits and generic changes. Linux and M4 reproduced release stages,
passed 235 internal tests in each mode and matched 595 LLVM outputs and
19 diagnostics. Both ran the warm/cold edit and fallback tests.

Two Linux sessions agreed on every reply over 200 edits. Final RSS rose
from 305 to 346 MiB. Instrumentation measured about 48 MiB of extra buffer
capacity for this project. Earlier reservation experiments without IR
reuse gave only 600 → 593 MiB on M4 and 311 → 306 on Linux after 200 edits,
despite a larger early change. Recycling node buffers retained another
15 MiB live on M4 to save 9 MiB in empty regions. Neither change landed.

## 2027-01-01 · Skip omitted bodies when trimming object source tables

An omitted trailing function kept its file's line table live and changed
object zero. Only scan emitted functions. A surviving inlined instruction
still contributes its original source. The regression requires a trailing
edit to reuse the image and an earlier insertion to move the trap from
line 3 to line 4. The structural harness separately reports binary reuse
and object hits, keeping selection and diagnostics in the comparison.

Against c66448aa, twelve paired Linux native runs with worker verification
and first-pair fresh checks. Filtered self-live went 39.68 → 31.79 ms and
self-body 40.26 → 23.26, each faster 12/12. The latter reused the binary
12/12. krg body 10.21 → 9.92, helper 13.52 → 13.32, stream-log 8.96 → 9.15,
kload 8.17 → 8.18. Filtering matters. With all 233 tests active neither
body was omitted and six pairs were flat (127.36 → 127.40 and 107.50
→ 108.04). Loaded M4 JIT filtered apply medians 40.53 → 38.02 and
41.14 → 30.40, also 12/12 image reuse for self-body. Full M4 timings
varied too much for a claim. Object reuse, omitted-line and backtrace tests
passed on both hosts. Linux passed 235 internal debug tests. All 18 Python
benchmark tests passed locally.

Separate memory experiment on c66448aa. Growing large instruction vectors
by half saved 4.87 MiB of retained capacity, and final RSS in one Linux
200-edit comparison fell 352 → 332 MiB. Twelve pairs showed no consistent
edit speed gain and cold compiler LLVM emission moved 183.39 → 184.80 ms
debug and 208.95 → 209.52 release. krg and forge cold changes were below
0.2 ms. LLVM outputs matched. Defer the extra reallocations. Packing flags
into source origins would lose full-width trial round trips, so reject it.

## 2027-01-01 · Separate automatic selection from focused runs

Skip allocation and effect summaries when building the test caller graph.
Keep cleanup, callback and ordinary call edges. Only add folded initializer
edges when a constant or global changed. A mixed-edit test checks both a
dynamic initializer and the exact explanation through a folded alias.
Affected and effect suites plus 235 internal debug tests passed on Linux
and M4. Twelve Linux pairs against 0e15aba5 reduced automatic selection
end-to-end times 128.71 → 122.72 ms (self-live) and 110.00 → 103.61
(self-body). Small apps were mixed. Under heavy M4 load self-live was
236.30 → 239.70 and self-body 162.10 → 147.15. No M4 speed claim.

bench/dev/structural_edits.py now accepts --suite focused (the historical
default), affected (no upfront filter), or full (no selection). All 19
benchmark unit tests passed. Six fresh-checked alternating Linux pairs
against 21ba6cee, applying all three optimizations, median apply in ms.

| Suite | self-live | tests | self-body | tests |
| --- | ---: | ---: | ---: | ---: |
| focused | 63.03 → 31.72 | 1 | 63.01 → 23.43 | 1 |
| affected | 153.61 → 122.36 | 1 | 133.15 → 103.63 | 20 |
| full | 151.06 → 127.88 | 233 | 131.51 → 109.90 | 233 |

Automatic selection still prepares an image covering every test, so even
one affected test costs substantially more than a prefiltered one. A Mac
trace showed 18.99 MB of LLVM versus 3.18 MB, with 1.56 MB in the first
changed unit alone. Investigate unit partitioning before narrowing the
image, since failures and retries can require additional tests.

## 2027-01-01 · Smaller debug objects for large worker sessions

On 64-bit hosts with a persistent worker and at least 1024 functions,
use 63 objects instead of 32 in the general debug partition. Keep the
highest bit spare for the destructor mask shift. Separate library plans
retain their existing 32 objects. Worker parallelism stays capped.

Against 47beb023 on Linux, first request in six alternating fresh sessions
464.04 → 474.50 ms. Sampled every ninth test from sorted compiler test
sources (26 functions), inserting expect(true) and reverting each one.
With automatic selection and matching normalized replies, median 114.07
→ 82.89 ms, 52/52 faster. On the two standard edits, six paired Linux
affected apply medians 121.46 → 75.69 and 103.94 → 75.84 ms. Running all
233 tests took 80.88 and 80.69 ms after edits. Focused runs stayed on the
32-object path. M4 JIT under load gave mixed affected applies (137.35 →
91.99 and 142.09 → 186.67) and faster full-suite medians. Worker, object,
affected, replay and backtrace tests passed on both hosts, along with 235
internal tests in each mode. Accept the small first-request cost for the
repeatable warm Linux gain.

Rejected a separate 33rd object for line and call-site data. It missed
three objects per edit instead of two and slowed both Linux affected
workloads in all six pairs, 122.27 → 123.65 and 103.11 → 105.19 ms.

## 2027-01-01 · Inline single-use atomic helpers and word variants

Allow single-use helpers containing atomic loads and stores through the
existing operand remapper. Preserve ordering. For inlined tagged returns
with one full-width integer payload, freeze the word before constructing
the aggregate. LLVM can then promote the two fields independently.
The layout and calling convention stay unchanged.

Linux Ryzen, release builds from the self-hosted driver before and after,
one warmup then 24 alternating pairs, median internal ms. The 8M queue
went from 8.15 to 6.63 and its failure twin from 8.19 to 6.58 (1,024
expected failures). The 50M ring went from 50.55 to 49.47. All 24 pairs
favored the candidate in each workload. Matching operation counts and
checksums throughout. Separate Clang 18 -O2 harness runs gave 7.70 to
6.94, 7.64 to 6.67 and 50.52 to 49.43. Loaded M4 driver medians moved
14.23 to 10.97, 12.70 to 11.11 and 55.53 to 54.59, with just 17, 16
and 14 wins. These are single-process workloads, not contention results.

Both hosts reproduced the compiler byte for byte across stages and passed
235 internal tests in debug and release, focused ordering and layout
checks and the six affected run fixtures. Of 614 LLVM comparisons, 576
matched exactly, 19 retained diagnostics and 19 changed IR. Rejected
a broader i128 return experiment despite Linux queue and B-tree gains.
It changed the ABI and Mac timings were inconsistent.

## 2027-01-01 · Remaining compile costs

Linux, fixed inputs and warm runtime, one warmup and five rounds.
krg release median 204.02 ms (198.37–221.00), six verified queries.
Worker first request 100.22 ms, failure and repair 9.19 and 9.26 ms.
Scale-one generated workload debug/release 94.89/275.07 ms versus
Go 1.27.3 at 210.60/410.74. Release still misses 250 ms.

Two rejected changes to 63-way debug partitioning on Linux. Grouping
by size improved first request 482.67 to 472.40 ms but slowed distributed
edits 82.72 to 94.08 (10/52 wins). Byte-based line tables moved 82.26
to 83.23 (18/52 wins) and first request 468.76 to 483.02.

LLVM 18 InstCombine experiments, eight rotating rounds after warmup.
Baseline, disabling sinking, disabling negator and limiting aggressive
scans to 16 respectively gave 276.89/271.87/277.42/273.76 ms generated,
297.96/297.50/299.85/300.96 kawk and 217.79/200.62/205.47/205.47 krg
(including its sibling sources). No general win worth changing emitted
code or depending on internal LLVM switches.

## 2027-01-01 · Sample distributed test edits and trim trial setup

Added bench/dev/distributed_edits.py to measure real source edits
spread across test files, validate selection and compare normalized
replies. With Linux LLVM and linker workers on the fixed 233-test tree,
the pre-partition build and the build including 169b1426 gave 113.91
to 84.38 ms combined, faster on 26/26 applies and 26/26 reversions.
Startup was 495.85 to 459.08 in this single pair. Prefer the six-pair
startup result above. The current Mac copy discovers 235 tests and
exercised 27 samples in JIT mode, plus a native full-suite smoke test.

The native property supervisor now initializes only the capture metadata.
It writes and reads only occupied output bytes. This saves clearing
128 KiB per trial, about 50 MiB for property_lab. Same compiler, two
support trees, native jit_standby.py with ten rounds per block on Linux.
property_lab rerun median 77.637 to 77.192 ms (31/40 faster), properties
19.168 to 19.117 (20/40). The protocol test passed on Mac and Linux.
Also waiting for pidfd readiness before waitpid gave 77.898 to 77.101
and 19.136 to 19.079 versus the original. Leave the wait logic alone
for now given the small incremental benefit and timing sensitivity.

## 2027-01-01 · Skip the redundant scan header on an empty loop

The copied guard can jump straight to a terminal local load and return.
Other exits still rejoin the original header to preserve SSA dominance.
The proof checker reconstructs the same branch. Added tests for returning
a header value, empty scans, successful early stops and checked failures.

Linux x86-64 B-tree, 2M operations, checksum 13433169380067381159.
Clang 18 -O2 on the two LLVM inputs gave 239.50 to 229.66 ms (16/16).
Actual release driver binaries gave a smaller improvement, 231.41 to
229.44 ms (12/16) and 232.17 to 229.45 ms (31/32) on repeat. Use the
driver results for expectations. All runs alternated order after warmup.

Linux stages reproduced byte for byte. Of 614 inputs, 591 emitted
identical LLVM and 19 retained diagnostics. Only B-tree, fs_walk,
path_ops and the compiler changed. Both affected run fixtures and
235 internal tests in each build mode passed. Mac checked-loop tests
passed, timings omitted under heavy load.

## 2027-01-01 · Account for transitive global access checks

26fa4a87 tracks calls and callbacks while a scoped worker or binding holds
a thread-local. The seed compiler invalidates more conservatively in a
program that declares thread-locals. Mac and Linux passed the two edit
fixtures including a change to a slice index in an imported function.
The self-hosted checker agreed with 83 Go case expectations, including a
call after return. Unresolved indirect calls can still be conservative.

Linux, kcache expiry predicate toggled between >= and >, with parsing
inputs preloaded for Go. Six alternating pairs of 40 warm requests per
binary, median of block medians. Go Session.Check went from 9.99 to
11.16 ms with effect analysis. In separate self-hosted dev sessions
(100 alternating check pairs including protocol), 0.254 to 0.261 ms.
Neither experiment executes kcache. No diagnostics in any timed run.

Walk now uses the reflected field value's accessibility directly rather
than reconstructing StructField metadata for every visited node. On
the same Go test, 11.20 to 10.38 ms with 6/6 faster blocks. The traversal
test covers private and embedded fields, sharing, cycles and early stop.

## 2027-01-01 · Reject splitting one-byte tagged results

Tried freezing the payload of a two-byte union with a unit arm separately
from its tag. The Linux page allocator (10M operations) improved 59.49 to
58.97 ms, 30/32 pairs. The failure twin regressed 57.30 to 58.48, 2/32
wins. Reversing workload order gave 59.40 to 69.17 on the failure twin
(4/24 wins) and 60.25 to 59.76 on success. Checksums and all 5,842
expected failures matched. Keep the original lowering. Widening the
empty-scan rule to literal or argument returns also found no additional
eligible loops across 31 programs.

## 2027-01-01 · Record named callbacks during resolution

The Go checker used to rediscover named function values by walking the
whole project AST again for thread-local access checks. Record them when
resolving the expression. Exclude the direct spawn target, including a
parenthesized one, while retaining callback values used to compute it.

Linux Ryzen, six alternating pairs of blocks of 40 kcache edits. Median
block time per Session.Check fell from 11.20 to 10.63 ms, winning all six
pairs. Both sides included the same in-progress destructor checks. This
measures the Go development path and does not establish a speedup for
the self-hosted driver. Tests cover edits switching an imported generic
callback between a pure function and one writing borrowed storage.

## 2027-01-01 · Destructor checks and interface invalidation

A destructor can name a thread-local borrowed by a worker even when the
call site mentions neither. Count drops on normal and early exits, in
temporary cleanup and failed spawns, and when initializing or forwarding
output storage. Definite assignment still intersects paths. Cleanup keeps
up to 64 maximal field sets and then conservatively combines alternatives.
The generic bound approximation can include unused interface methods.
Abandoned results at scope joins need a separate check.

Linux Ryzen, 12 alternating pairs of ten fresh native checks after two
warmups. Compared with the first implementation of drop recording, the
version with a guard for relevant destructor and bound-method accesses
and more precise output tracking reduced kcache from 12.61 to 8.73 ms
(12/12). The httpd control went from 6.19 to 6.20 ms (5/12). These
are process times against an intermediate build, not an improvement
over the version that omitted these checks. The initial guarded build
measured 8.77 ms on kcache. Linux internal suite passed 235/235.

In the Go seed, compacting the access records and moving release details
out of line saved memory in the scratch build but moved kcache edits
from 10.64 to 10.72 ms, only one win in six blocks. Left it out.
Interface format 2 includes capability declarations, interface parameters
and stable constraint names. Printing declaration pointers had forced
spurious rechecks while missing fields could hide use-after-move errors.

Linux realworld smoke, one warmup and five rounds with the intermediate
ownership build. krg release 225.11 ms, failing edit 9.34 ms, repair
9.21 ms. Generated debug/release 98.87/274.98 ms versus Go 211.00/410.78.
The generated release workload still exceeds 250 ms.

## 2027-01-01 · ARM64 import limits and scope order experiments

Limiting nested inlining in imported copies reduced build CPU in all
12 pairs for each of two synthetic workloads on a busy M4 Pro. Wall
time favored the change in 11/12 stress builds but only 4/12 chained
builds. The chained program used 0.77% more CPU at run time by median
paired change. kawk produced identical binaries, six build wins in 12,
and matched system awk on 100,000 records. High load makes the wall
results inconclusive. No change to the default, no M1 Pro rerun.

Rejected a runtime change to join every worker before destroying any
abandoned result. It prevents one ordering race but a valid program that
closes a channel in the first result's destructor timed out waiting for
the second worker. Keep the specified per-join destruction order.

## 2027-01-01 · Linux release batches on Ubuntu LLVM 18.1.3

On the Ryzen 9800X3D, one process loaded LLVM and forked once per IR
unit. The first version matched the disassembly but omitted .llvm_addrsig.
An opt-in C++17 adapter enables Clang's ELF address significance tables.
The 9 krg, 16 generated and 16 kawk objects then matched byte for byte.
A process trace confirmed that ld consumed the batch outputs. A marker
test checks this and confirms a noisy worker falls back to clean Clang IR.

Clean release builds with warm runtime cache, one warmup and 12 alternating
pairs per app, same compiler with and without KERN_LLVM_RELEASE_BATCH.
Median wall milliseconds with the worker rebuilt from staged kit sources:

| Program | Clang | Worker | Worker wins |
| --- | ---: | ---: | ---: |
| Generated | 277.56 | 263.60 | 11/12 |
| kawk | 300.96 | 278.37 | 11/12 |
| krg | 210.74 | 204.28 | 8/12 |

The preceding trial gave 272.81 to 264.88, 298.94 to 278.95 and 219.98
to 208.72 ms respectively. All executable comparisons matched and each
run checked the generated checksum, a field selection or a source search.
The generated workload still misses 250 ms. Keep this opt-in for the
qualified Ubuntu toolchain. No measurements here cover cold runtime
compilation or predict ARM performance.

## 2027-01-01 · Overlap split release preparation on Linux

Launch runtime work and the Clang probe after validation and split planning
while Kern emits IR. Use the actual release mode and split count. With the
optional worker, the generated workload moved from 264.92 to 255.81 ms
(11/12 wins) and 266.80 to 257.38 (11/14). kawk and krg were within
1.2 ms in both series. Without the worker the second series gave 275.41
to 271.14 ms generated, 300.23 to 297.31 kawk, 216.11 to 213.42 krg.
All binaries matched across these alternating pairs. Keep Linux overlap.
Leave Darwin alone. A separate M4 Pro trial at three jobs and heavy load
found no clear gain on krg, top-k or hello even with empty runtime caches.

Rejected discounting arithmetic leaf calls marked noinline after grouping.
Generated release regressed 258.51 to 260.72 ms (5/12 wins), with matching
checksum but changed executable. In seven additional instrumented builds,
median last minus mean object completion grew from 24.1 to 30.6 ms.
No convincing improvement for kawk or krg either.

## 2027-01-01 · Release copies of records with many scalar fields

A 72-byte flag record in krg fits below the 128-byte bulk threshold, but
LLVM scalarized it across calls. Use the existing private argument copy
path for non-owning records with at least 24 scalar fields. The result ABI
and address-taken function signatures stay unchanged. Keep the existing
guards for packed layouts, debug information and profiling.

Linux Ryzen, 800,000 rows repeating blocks of 1,000. Every third row
within each block contained timeout and the others success. All rows
contained status=200. In 18 alternating pairs, median wall ms for count
timeout 19.65 to 18.04, whole-word success 17.66 to 16.28 and status=200
19.56 to 17.96. Each won 18/18 and again 32/32 reversing the first order.
All checks compared output and exit status. Mac M4 Pro CPU medians for
the same searches improved in two trials under load. Skip wall claims there.

Regression: the absent literal rare-event-X cost 2.70 to 2.90 ms, then
3.07 to 3.29 ms on Linux. Across 23 absent literals in 14 alternating
pairs each, the geometric mean ratio was 1.003. Mixed results included
timed-out at 2.79 to 3.06 ms and unknown at 3.05 to 2.84 ms. Retain the
change for the consistent gains scanning matching lines. No evidence
of a general speedup for no-match inputs.

Eleven-round Linux realworld run with release batches and early preparation
before the record change: krg release 208.80 ms, shifted fail/repair
9.30/9.36 ms, 30 of 32 object hits. Matched generated debug/release
97.81/262.41 ms vs Go 212.24/407.37 ms. One warmup, warm runtime cache,
no application object cache for clean builds.

## 2027-01-01 · Linux release worker allocator

Ryzen 7 9800X3D, Ubuntu Clang/LLVM 18.1.3, release batch worker, warm
runtime cache, no application cache. Nine instrumented runs put generated
cleanup and file staging at 0.48 and 0.82 ms, with 227.79 ms from worker
invocation through link and exit. Dropped the cleanup overlap prototype.

Twelve rotating builds per allocator (one warmup) gave system / jemalloc /
mimalloc medians in ms of 261.27 / 254.84 / 257.74 generated, 277.47 /
269.69 / 268.15 kawk and 205.11 / 200.77 / 201.01 krg. Reversing the
first two for 20 pairs, jemalloc won 17, 19 and 17 pairs respectively.
Twelve more alternating pairs using build.sh gave 261.34 to 256.87,
278.10 to 269.28 and 205.46 to 204.41. The last won only 5/12 pairs.
Executables matched byte for byte and passed checksum, field extraction
and search checks. Keep jemalloc optional given the dependency and variance.

Independent realworld.py runs (11 rounds, one warmup) measured generated
release 261.49 to 253.83 ms, still above 250. Debug was 98.43 and 97.45.
krg release was 208.62 and 202.08. Shifted edit failure/repair was
9.20/9.23 and 9.42/9.36 ms. The release worker does not target edits.

Follow-up on the large-record change with aligned 64 KiB krg input and
-ac to remove carry and binary checks, 32 pairs on Linux. Absent
rare-event-X still regressed 1.843 to 1.930 ms, while zzzzzzzz went
1.505 to 1.471. Dense and all-match counts improved 18.72 to 17.15
and 18.75 to 17.26 ms in all pairs. The two absent patterns take
different search paths. The cause of the regression remains open.

### Stack limits and front-end work

Flange exposed two separate stack issues. The Go test runner lost the
manifest limit and the self-hosted interpreter initialized the next spawn
to 8 MiB regardless of the configured limit. Fixed at 16d70a2e. In the
Go LLVM backend, cleaning up a Box or Vec of trivial 5.6 MB records
reserved two whole stack copies. At 1a9013c5 the reproducer passed on Mac
and Linux in debug, DWARF debug and release, with 5.6 MB peak heap and
zero live allocations in debug. Passing the same record by value to
Vec.push can still exceed the default stack.

Skipped scope bookkeeping for leaves and plain operators. On M4, 16
alternating instrumented checks saved a median 0.25 ms of name resolution
on generated input and 0.98 ms on selfhost. Filtering loop bodies before
whole-function vectorization analysis avoided 73 analyses on generated
input and 54 on krg. All 23 emitted units matched. The full verifier
still decides whether a loop can vectorize.

Together on Linux, check medians in ms went from 8.88 to 8.86 kcache,
6.25 to 6.15 httpd, 12.50 to 12.21 kawk (16 pairs each), and 86.13 to
83.00 selfhost (6/6 faster). Sixteen alternating release builds with
the standard batch worker and byte-identical executables gave generated
260.36 to 261.39, kawk 277.98 to 278.64, krg 206.96 to 204.65.
No consistent full release win. Retain for reduced checking work.

### Release unit balancing trial

For the generated build on Linux, ten post-warm batches gave a median
202.55 ms final object finish and 181.93 ms mean finish. Equal work
distribution could recover at most about 21 ms at fixed total work.
Charging 32 extra cost units per definition after grouping improved a
local LLVM instruction-count estimate on all three programs.

Actual Linux release medians, 20 alternating pairs, standard worker
then 20 reversed with the optional jemalloc worker, in milliseconds:

| Workload | Standard, baseline → trial | jemalloc, baseline → trial |
| --- | ---: | ---: |
| Generated | 261.92 → 259.52 | 255.86 → 253.85 |
| kawk | 277.90 → 270.34 | 269.41 → 264.11 |
| krg | 204.32 → 208.65 | 201.64 → 204.97 |

Checks covered the generated checksum, field extraction and search.
Held out the cost change. Both worker configurations regressed on krg,
and generated remained above 250 ms. The instruction estimate was useful
for screening candidates but failed to predict the krg result.

### Linux LLVM linkage and line table experiments

Escaped byte strings for large line tables reduced isolated parsing time
in a Clang 23 proxy but failed to improve Ubuntu LLVM 18 clean builds.
Sixteen pairs with identical executables, baseline to trial, yielded
257.83 to 259.86 ms generated, 277.87 to 277.93 kawk and 205.91 to
204.27 krg. Kept the existing emission.

Linking native LLVM components into the worker is optional. The worker
grew to about 51 MiB. On this Ryzen machine the first 12 rotating rounds
gave an unusually low 181.03 ms krg median with static LLVM. A second
16-round four-way rotation produced the following release wall times,
with one warmup, warm runtime cache and no application cache. Each build
used the same compiler and inputs within the rotation. All executables
matched byte for byte and passed the checksum, extraction and search checks.

| Workload (ms) | Shared | Static LLVM | Shared + jemalloc | Static LLVM + jemalloc |
| --- | ---: | ---: | ---: | ---: |
| Generated | 262.75 | 261.90 | 256.01 | 256.19 |
| kawk | 278.00 | 273.98 | 270.74 | 265.45 |
| krg | 206.66 | 202.11 | 203.15 | 196.78 |

Using build.sh with both options, a direct 16-object batch matched all
ELF bytes and reduced median worker time from 210.80 to 197.20 ms
(12/12 pairs against shared system allocator). Missing-input cleanup
and driver acceptance passed. Static archives came from LLVM 18.1.3.
Private library links supplied the installed system dependencies on
this host without changing its packages.

Independent 11-round realworld.py run after the checker changes through
09f988f4 with both options measured krg release 196.99 ms and shifted
fail/repair 9.40/9.28 ms. Generated debug/release took 97.36/258.02 ms
vs Go 213.13/411.31. The direct batch result does not establish a
generated build below 250 ms.

### Large zeroed elements and Flange

The Go backend now forwards single-read immutable library arguments
and reuses storage for large zero arguments across calls. Simultaneous
arguments keep separate addresses. At e7496676 all eight original
Flange native tests from 9e628b2c passed on M4 and Linux without a stack
override. A whole element must still fit on the caller stack. Allocation
failure preserved length and the destructor probe returned 42/33/0/22/11
on both hosts with zero live allocations.

The self-hosted emitter now fills large zero values in place after
successful allocation or growth. Two Vec.push calls with a zeroed
4,096-word record previously emitted thousands of individual stores
at -O0. Eight alternating debug builds after one warmup, median ms,
went from 202.65 to 42.47 on Linux and 287.39 to 117.77 on M4.
All pairs favored the change and ran the executable. A separate
700,000-word element passed single and repeated pushes and Box.new in
debug, DWARF debug and release on both hosts. Both passed 238 internal
release tests. These are large-aggregate workloads only.

### Runtime recheck and experiments held out

Linux Ryzen 7 9800X3D with the self-hosted compiler through 09f988f4,
seven rotating rounds, Clang 18.1.3 vs the 23.1.4 lock. All 13 checksum
groups agreed. Equal-weight Kern/C throughput was 1.508× (paired 95%
interval 1.499–1.517). The lowest individual lower bound was 0.92.

| Release throughput, Mops/s | Kern | Go | Rattle | Paired Kern/Rattle 95% interval |
| --- | ---: | ---: | ---: | ---: |
| Thread pool | 72.8 | 43.1 | 83.8 | 0.856–0.883 |
| Locked map | 95.7 | 42.5 | 113.0 | 0.840–0.854 |
| Lock-free queue | 1205.7 | 594.7 | 1149.9 | 1.026–1.071 |

Rattle checkout 3237c1496bb7, --unproved -O3. Pool p99 was 2306 ns vs
Go 830 and Rattle 3873. Reusing the cached pthread identity on the
mutex slow path in scratch gave 13.668 to 13.661 ms pool (35/60) and
42.241 to 42.088 ms map (44/60). Too small to adopt.

An isolated Linux GNU ld trace measured 24.79 ms generated and 20.44 ms
krg from execve to exit_group, including tracing overhead. Both link
plans already overlap codegen. No new linker flags adopted.

### Overlap native cached object writes with compilation

With four jobs, LLVM worker and LLD, the caller writes hits while workers
compile misses in the same scoped group. Only use an additional worker
when a spare lane exists. JIT still consumes hits in memory.

Linux Ryzen, 16 paired structural edits followed by 32 with the compiler
arguments reversed. Second run medians in ms, baseline to candidate,
apply and revert respectively. Body 9.95 to 9.78 and 9.85 to 9.73,
failure 10.06 to 9.84 and 9.98 to 9.87, helper 13.70 to 13.38 and
13.60 to 13.38. Same test selection and 30/32 or 29/32 hits. All six
first-run medians also improved. On M4, 12 pairs gave noisy first applies
(body 77.27 to 85.89, failure 80.03 to 83.80, each won 6/12). Helper
reverts went from 38.86 to 36.29. In a separate Mac trace the interval
from plan ready to pre-link fell from 5.161 to 3.570 ms for body and
4.701 to 2.996 ms for helper, each winning 19/20 edits.

One- and two-job missing-output regression tests cover fallback and
subsequent reuse. Scratch fault injection across 1/2/4 jobs preserved
the prior binary and recovered on the next edit in all 18 cases.

### Copy large adjacent raw stores directly

For a single-use bulky Load immediately followed by a nonvolatile
PtrStore, emit memmove from the source slot. Intervening mutation,
multiple users and volatile stores retain the original value snapshot.
A 1024-u64 Vec.try_push debug fixture with forced allocation failure
built in 55.10 to 43.45 ms on Linux (ten paired samples) and 232.54 to
178.77 ms on a busy M4 (six pairs). The arm64 callee frame shrank
from 8128 to 64 bytes. The caller still makes a private argument copy.

At 700,000 u64 elements both baseline debug Clang invocations failed.
The new compiler built and ran both forced failure cases on both hosts.
Length stayed zero on first failure. After failed growth, length was one,
the old element retained 12 and a successful retry appended zero.
Allocation hooks require debug mode. Both release self-tests passed
239/239, including negative IR controls for the transformation. Current
Flange already uses boxed storage, so this change does not alter its IR.

### Linux release linker overlap

Ubuntu 18.1.3 toolchain on Ryzen 9800X3D. An isolated standalone LLD
replacement saved only 1.28 ms on generated code (16 pairs). Starting
the LLD helper before batch compilation hides most of its startup.
KERN_RELEASE_LINKER is opt-in, separate from KERN_DEV_LINKER. LLD
changes executable layout. Keep the default system linker unchanged.

Preliminary 24 alternating pairs on the same compiler with static LLVM
and jemalloc, warm runtime cache, no application cache. System to LLD
medians in ms were generated 254.08 to 248.00 (22 wins), kawk 265.95 to
260.00 (23), krg 198.28 to 192.54 (19). Verified generated checksum,
field extraction and search. An independent 15-round run measured
97.80/246.98 debug/release. A mislocated dev helper in that run gave
12.31/12.29 fail/repair. Correcting its path restored 9.15/9.16 ms.

Final code with private staging and ELF segment checks, 15 realworld.py
rounds after a warmup, same cache policy. Generated debug/release
98.30/248.31 ms vs Go 211.15/409.41. krg clean release 195.24 ms and
shifted fail/repair 9.15/9.12 ms, 30/32 hits. The 250 ms result has
little margin and depends on all three opt-ins. The default and
cold-runtime builds are separate measurements.

Linux release tests verified an LLD-only marker in a working welding
binary, truncated ELF and directory output recovery, reuse of accepted
batch objects on retry and launch exclusions. Linux and M4 self-hosted
suites passed 239/239. M1 Pro verified the preceding two milestones
through 14800954 with nine Flange tests, smoke and worker tests.

### Held out of main

Inline Linux acquisition improved thread pool 13.49 to 13.03 ms and
locked map 42.13 to 39.72 ms, winning all 60 alternating pairs each.
Pool median p99 worsened 1980 to 2225 ns, repeated 2285 to 2530 ns
over 100 reversed pairs. Map p99 was within 10 ns in both runs.

On M4 an archive of cached objects produced identical krg executables
in four captures. Body preparation through cleanup fell from 15.12 to
13.80 ms. Fresh apply times won just 4/8 pairs per edit type. Defer
the added format and fallback until a broader benefit is established.

## 2027-01-01 · Repeated generic bounds in the Go checker

Baseline `214b3fbf`. The call graph visits a type through its declared
constraints and again through the chosen methods' owner constraints.
Keep one visited set per expansion, with separate entries for a type's
arguments and each interface. The callers need the union of those effects.

`BenchmarkNestedBounds` measures checking a previously resolved program.
At depth 12, three batches of three checks each gave median times of
39.81 to 0.76 ms on M4 and 35.01 to 0.82 ms on Linux amd64. Allocations
fell from roughly 290,000 to 19,500 per check on both. These were separate
before and after runs with other tests active. The allocation change is
more reliable than the time ratio. Regression tests cover conflicts and
clean controls through depth 16 and compare allocations at depths 8 and 16.

Real applications showed no clear general speedup. On M4, 20 balanced
pairs after two warmups gave median standalone check times in ms of
24.05 to 22.03 for krg, 20.29 to 18.65 for kdb, and 274.52 to 278.65 for
the self-hosted compiler. The candidate won 12, 12 and 7 pairs respectively.
An earlier 11-pair krg sample went the other way (27.85 to 34.87 ms).
All completed pairs produced identical output. This change addresses the
deeply nested case in the reference compiler only.

An independent attempt to track abandoned scoped results remains outside
main. Both proposed checkers still disagree with parts of the shared
fixture set. Some expectations overlook destructor order on failed spawns.

## 2027-01-01 · Self-hosted bound traversal

The native checker revisits the same lists of method constraints during
destructor analysis. Remember up to 32 exact tuples of variables, actuals,
scope and depth within a walk. A full cache still visits every miss. A
34-argument test puts the only conflicting owner last and compares edited
and clean diagnostics. The existing depth policy is unchanged.

Release compilers built by the same RC2 kit checked a Watch containing
24 nested Wrap values. Across 12 alternating pairs after two warmups,
the conflicting and clean cases went from 7.75 to 7.17 ms and 7.03 to
6.53 ms on M4, and 4.33 to 3.90 ms and 4.59 to 3.77 ms on Linux amd64.
Each host won 23 of 24 pairs. Diagnostics matched byte for byte.
At depth four the M4 medians increased by about 0.1 ms.

Twenty balanced pairs on the M4 showed little difference on actual programs.
Median check times in ms were 11.45 to 11.25 for krg, 8.70 to 8.81 for
kdb and 82.81 to 82.44 for the compiler. Outputs matched. These timings
include process startup and exclude code generation.

### Independent M1 mini check

On an M1 Mac mini with macOS 27.3.1 and Xcode 27.3, the extracted
`214b3fbf` Mac kit compiled both that revision and `1109e7fa` in release
mode without Go installed. An independent program printed 42 outside the
checkout. Ten alternating pairs per workload gave median check times in
ms of 14.53 to 13.49 for krg, 10.00 to 10.35 for kdb and 98.11 to
94.79 for the compiler. All 60 processes succeeded with matching output.
These short runs exercise the kit on a fresh machine. They do not show
a consistent application speedup.

### Reuse dense body tables when syntax offsets stay fixed

When every file starts at its previous node offset and the total node
count matches, transfer the previous IDs, facts and argument modes.
Restore fresh header data for every reparsed file, even if the edit
preserves all node numbers. The regression alternates view and edit
calls across files and checks the expected pass and failure each time.
Shifted offsets still use the original per-node copy. A scratch attempt
to rebuild three temporary vectors failed conditional-move checks and
provided no timing evidence.

The new self-literal workload edits a parser test and its expected byte
span. Twenty paired apply/revert rounds against the 1109e7fa compiler,
with clean-session checks and the LLVM worker, gave these median ms.
Test verdicts and counts agreed. Both versions reused 30 of 32 objects
on the compiler edits.

| Host and edit | Apply before → after | Revert before → after |
| --- | --- | --- |
| M4 JIT, self-literal | 31.77 → 30.84 | 31.93 → 30.39 |
| M4 JIT, self-live | 31.63 → 31.65 | 31.50 → 31.39 |
| M4 JIT, krg body | 8.92 → 8.92 | 8.95 → 8.78 |
| Linux native, self-literal | 41.41 → 39.62 | 48.77 → 43.27 |
| Linux native, self-live | 40.62 → 41.29 | 43.48 → 53.53 |
| Linux native, krg body | 14.55 → 14.60 | 14.89 → 14.52 |

The large Linux self-live revert regression merited a repeat. Reversing
compiler and workload order for 32 pairs without interleaved clean checks
gave 38.77 → 38.74 apply and 38.72 → 39.42 revert. Literal edits still
improved, 37.94 → 36.79 and 38.26 → 37.02, winning 26 and 30 pairs.
The evidence supports a gain for aligned compiler edits only. Copying
unchanged data after a shift remains a separate opportunity.

### Bulk transfer after the last edited file

After a change in node counts, every file following the last reparsed
file has the same offset shift. Truncate the new tables at that boundary
and append the retained suffix into their existing capacity. Files between
edits keep the per-file path. A five-file regression compares incremental
and clean results through simultaneous changes, cancelling shifts, a type
error and repair.

Against the aligned version, the M4 self-live JIT edit took 36.26 → 35.26
ms to apply and 36.13 → 35.21 to revert in the reverse-order 20-pair run.
Including the initial 16 pairs the change won 33/36 in both directions.
Native Mac results were mixed (123.33 → 121.15 and 54.19 → 55.58 ms).
Linux native with an LLVM worker and a concurrent regression suite saw
36.34 → 36.14 and 36.46 → 35.89 ms (11/20 and 18/20 wins). The krg
control was mixed at 12.84 → 12.93 and 12.83 → 12.74. Clean comparisons
agreed, and self-live reused 30/32 objects throughout. The main evidence
is the repeatable JIT gain on edits early in a large module graph.

### Scoped-worker result checking in the self-hosted compiler

A dropped Join can leave a result for the scope to destroy in join order.
Its destructor can still overlap a later or outer worker's borrow. Keep
those checks across helpers, field and container storage, failed spawns,
scope replacement and branches. The new cases only check source. Programs
with conflicting accesses were never run.

The M4 ran 20 alternating check pairs after two warmups, comparing the
aligned-table compiler with the new native checker. All outputs matched.
Median ms and wins for the new checker were krg 10.30 → 10.31 (9/20),
kcache 11.57 → 11.77 (6/20), kdb 7.85 → 7.90 (7/20), and the compiler
80.67 → 81.45 (5/20). The small cost merits monitoring. A first attempt
passed only main.kern for krg and failed name resolution on both sides.
The measurements use all its module files.

Linux amd64 and macOS arm64 passed the native scope and drop tests and
independently rebuilt identical stage 2 and 3 binaries on each machine.
All 239 compiler tests passed with zero live allocations on both. This
milestone covers the self-hosted compiler. The separate Go checker work
and the exact release archives still need qualification together.

### Scoped result checks in the Go compiler

Both checkers now account for destruction in worker creation order. Track
direct moves and disjoint fields so retaining a handle while replacing an
unrelated scope stays legal. Bound recursive summaries and fall back to
conservative effects when a generic call graph keeps expanding. The
regressions compare diagnostics without running conflicting programs.

Linux amd64 native checks over 20 alternating pairs gave median ms for
krg 8.13 → 8.19, kcache 8.73 → 8.85, kdb 5.72 → 5.65 and the compiler
88.97 → 87.17. Wins were 8, 9, 9 and 9. An M4 sample of the Go checker
before the final ownership refinement gave 19.37 → 19.73, 28.57 → 29.08,
14.63 → 14.71 and 237.41 → 239.39 ms respectively. All outputs matched.
These are small mixed changes to check time. The reason to keep the work
is the additional diagnostics.
