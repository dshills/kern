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
