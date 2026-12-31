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
