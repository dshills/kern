# Time from an edit to a result

For the **31 December 2026** self-hosted run, see [Kern checking its
own source](selfhost-benchmarks.md). The studies below use different
compiler revisions and machines. The original 29 December results used
the Go reference driver.

On a Ryzen 7 9800X3D running Linux, [`kern dev`](../dev.md) checked a change
inside one function of the 20,304-line stress program in **11.66 ms**,
down from **35.89 ms** for a fresh process. Rebuilding the native executable
saved only about 6 ms. Both builds already had a warm LLVM object cache.

## Repeated checks from separate processes

With the Kern-built driver, an unchanged check of the compiler took
**19.0 ms on macOS** and **14.4 ms on Linux** using
[`check --cache=DIR`](../../selfhost/PLAN.md#reusing-checks-across-processes).
Each check started a new process. Verifying the executable, directory
scans and source bytes cost more than a fresh check of the small example.
The cache also slowed the first check after each edit in both examples.
For an editor, I recommend [keeping a session open](../dev.md).

| Host and raw samples | Project | Fresh (ms) | Cached after edit (ms) | Cached unchanged (ms) |
| --- | --- | ---: | ---: | ---: |
| [macOS arm64](dev/macos-check-cache.csv) | `selfhost` | 110.304 | 123.567 | 19.040 |
| [Linux x86-64](dev/linux-check-cache.csv) | `selfhost` | 137.870 | 145.513 | 14.357 |
| [macOS arm64](dev/macos-check-cache.csv) | `examples/testing` | 5.883 | 11.389 | 8.146 |
| [Linux x86-64](dev/linux-check-cache.csv) | `examples/testing` | 3.541 | 10.672 | 6.903 |

The [benchmark](../../bench/dev/selfhost_check_cache.py) reports medians
of 16 rounds after priming a private cache. Each round changes a literal
in a disposable copy, checks with the cache twice and compares both JSON
responses with a fresh check. The fresh check alternates between first
and last. The edit to the compiler is in `resolve/dev.kern`, so the
changed module includes most of the checker. These times exclude editing,
code generation and linking.

```sh
python3 -B bench/dev/selfhost_check_cache.py --rounds 16 > samples.csv
```

## Member lookup in fresh compiler processes

The native checker now looks up fields, methods and variants in
[declaration order for each owner](../../selfhost/resolve/members.kern).
It used to scan every member in the project. On 30 December 2026 this
cut the median time to check Kern's own source by **20.3% on macOS**
and **14.3% on Linux** in a repeat run of 30 paired rounds.

| Host and raw samples | Compiler check (ms) | Release LLVM emission (ms) | Small example check (ms) |
| --- | ---: | ---: | ---: |
| [M4 Pro, macOS](dev/macos-member-index.csv) | 120.94 → 96.44 | 314.33 → 280.67 | 5.75 → 5.81 |
| [Ryzen 7 9800X3D, Linux](dev/linux-member-index.csv) | 113.32 → 97.08 | 287.96 → 290.32 | 3.23 → 3.20 |

The initial 15 pairs also showed faster compiler checks on both hosts.
Linux release emission was slightly slower in both runs, by 1.7% and
0.8% respectively. Emission ends at LLVM text and excludes Clang and
linking. Debug and release LLVM for the compiler matched byte for byte
before and after the change on each host.

Both trials used the [same workloads and alternating order](#type-lookup-in-fresh-compiler-processes)
as the type lookup comparison below. Keep a release build from `bb36331`
as `BEFORE` and rebuild the new compiler in `dist/bootstrap`. The linked
CSVs label the two runs `initial` and `repeat`.

```sh
python3 bench/dev/selfhost_frontend.py --before "$BEFORE" --rounds 15 > initial.csv
python3 bench/dev/selfhost_frontend.py --before "$BEFORE" --rounds 30 > repeat.csv
```

## Type lookup in fresh compiler processes

The native profiler identified a linear search in `Typing.intern` when
Kern checked its own source. A [lookup table](../../selfhost/resolve/intern.kern)
now indexes composite types by tag, declaration or length, and both child
IDs. The original arena still assigns IDs in insertion order.

Measured on 30 December 2026, each cell gives the median before and after
indexing in milliseconds. Both compilers processed the same source tree.

| Host and raw samples | Compiler check | Release LLVM emission | Small example check |
| --- | ---: | ---: | ---: |
| [M4 Pro, macOS](dev/macos-type-index.csv) | 229.46 → 112.33 | 426.43 → 309.77 | 7.41 → 5.64 |
| [Ryzen 7 9800X3D, Linux](dev/linux-type-index.csv) | 187.24 → 110.21 | 365.70 → 288.56 | 4.52 → 3.23 |

The [comparison](../../bench/dev/selfhost_frontend.py) starts a new process
for each measurement. One warmup per compiler precedes 15 paired rounds
with alternating order. The check and LLVM workloads use `selfhost/main.kern`.
The small example uses `examples/selfhost_ir/main.kern`. LLVM emission
includes Kern's release passes and writing the IR to the null device.
Clang optimization, machine code generation and linking are excluded.
Both hosts produced identical LLVM before and after indexing on the compiler
in debug and release. A separate comparison of 12 generated cases per host
checked type reports, emitted LLVM and diagnostics after a broken return.

To reproduce, keep a release build of `kern-self` from `2037890` as
`BEFORE` and rebuild the indexed compiler in `dist/bootstrap`. Run from
the checkout root on each host.

```sh
python3 bench/dev/selfhost_frontend.py --before "$BEFORE" --rounds 15 > samples.csv
```

## Self-hosted compiler checks

On 30 December 2026, the Kern-built driver checked an edit to its own
`resolve.run_dev` function about seven times faster in a persistent
session than in a new process on both hosts. Each edited check reused
123 syntax trees. This measures checking only. Later versions can [reuse native objects](#native-object-reuse)
or [run with the interpreter](../dev.md) after an edit.

| Host and raw samples | Project | Fresh check (ms) | Body edit (ms) | Unchanged (ms) |
| --- | --- | ---: | ---: | ---: |
| [M4 Pro, macOS](dev/m4pro-selfhost.csv) | `selfhost` | 154.062 | 21.134 | 2.741 |
| [M4 Pro, macOS](dev/m4pro-selfhost.csv) | `examples/testing` | 8.315 | 1.061 | 0.210 |
| [Ryzen 7 9800X3D, Linux](dev/linux-selfhost.csv) | `selfhost` | 138.720 | 19.406 | 0.764 |
| [Ryzen 7 9800X3D, Linux](dev/linux-selfhost.csv) | `examples/testing` | 6.183 | 1.229 | 0.099 |

The [benchmark](../../bench/dev/selfhost.py) makes disposable copies of
the compiler and stack projects. It changes the watch delay in the
compiler and the expected product in the stack test. It checks the code
without running the changed assertion. After one warmup per mode, it
alternates the order of the fresh process and persistent session across
16 edits. Each persistent edit is followed by a repeat with no change.
The table gives medians from request to reply including process startup
for fresh checks. The source write, initial session startup and JSON
decoding are outside the timed intervals. Both runs used the local
stage 3 compiler after the other Kern verification jobs finished.

```sh
python3 bench/dev/selfhost.py --rounds 16
```

## Native object reuse

An edit to one helper used to send the runtime and the test runner through
Clang on every test request. The native session now keeps their object
bytes in memory. For larger debug programs, it also compiles separate
LLVM modules and reuses the objects for any unchanged modules. The four-test
benchmark used one LLVM module. In the 64-test project the driver compiled
one of two modules after each edit.

| Host | Suite | Before (ms) | After (ms) | Reduction |
| --- | --- | ---: | ---: | ---: |
| Linux | 4 tiny tests | 107.00 | 26.37 | 75.4% |
| Linux | 64 tiny tests | 111.23 | 27.94 | 74.9% |
| Linux | 4 properties, 25 cases each | 121.45 | 37.81 | 68.9% |
| macOS | 4 tiny tests | 292.15 | 155.99 | 46.6% |
| macOS | 64 tiny tests | 293.83 | 155.22 | 47.2% |
| macOS | 4 properties, 25 cases each | 385.09 | 253.27 | 34.2% |

The [Linux samples](dev/linux-selfhost-objects.csv) and
[macOS samples](dev/m4pro-selfhost-objects.csv) compare the compiler from
`c3502e9` with the first native object cache on a Ryzen 7 9800X3D and an
M4 Pro. Both drivers used `dev --stdio --affected`, the same support tree
and the same edit to a helper used by one test. The
[benchmark](../../bench/dev/selfhost_tests.py) alternates request order
over ten edits after warming each session. The numbers are medians from
request to reply. Every edit linked a new binary and ran the selected
test. Both support objects were reused on all measured edits.

These measurements exclude the first build. Splitting a program can add
startup work. Changes to signatures, source locations or shared layouts
can invalidate several objects. Release mode keeps all Kern code in one
LLVM module for optimization.

```sh
python3 bench/dev/selfhost_tests.py --before /path/to/previous/kern-self --rounds 10
```

## Self-hosted debug linking

### macOS executable startup

On an M4 Pro, a new executable took about 64 ms to launch in a small
standalone probe. A new copy of that executable took about 32 ms.
Relaunching the same file through a hard link took about 3 ms. A separate
launcher loading a newly built dynamic library saw a similar first-use
delay to the executable. We did not establish the OS-level cause.

We compared `3834857` with private executable reuse in native debug
sessions. Each cell shows median request-to-result time in milliseconds
before and after the change. The [default toolchain](dev/m4pro-launch-default.csv)
used Homebrew Clang and Xcode's linker. The [worker runs](dev/m4pro-launch-workers.csv)
enabled both the LLVM and LLD helpers.

| Request | New executable | Unchanged rerun | Revert after an edit |
| --- | ---: | ---: | ---: |
| Default run | 131.11 → 135.44 | 43.11 → 5.63 | 105.92 → 66.85 |
| Default test | 127.37 → 128.51 | 38.95 → 6.50 | 101.72 → 65.88 |
| Workers run | 88.17 → 93.09 | 45.71 → 6.03 | 61.99 → 24.58 |
| Workers test | 87.98 → 87.34 | 40.22 → 7.21 | 56.26 → 23.88 |

The [benchmark](../../bench/dev/startup.py) alternated driver order
over 12 pairs after a warmup. Each session ran a new program, repeated
it, changed the return value and restored the previous source. The two
drivers used distinct constants to avoid launching each other's binaries.
All 48 reruns and all 48 reversions improved. Fresh executable launches
were mixed, with 23 of 48 faster and three of four medians slower.
The optimization helps only when executable bytes recur. A revert still
compiles and links the changed code before checking the result.

```sh
python3 bench/dev/startup.py --before /path/to/previous/kern-self --seed 672000
KERN_LLVM_WORKER="$PWD/dist/bootstrap/kern-llvm-worker" \
KERN_DEV_LINKER="$PWD/dist/bootstrap/kern-lld-worker" \
  python3 bench/dev/startup.py --before /path/to/previous/kern-self --seed 567000
```

### In-memory runs on macOS

On 31 December 2026 we compared the native engine with the
[in-memory engine](../dev.md#optional-in-memory-runs-on-apple-silicon) on
an M4 Pro. Both sessions used the same compiler and the same objects.
Each cell shows median request-to-result time in milliseconds for native
and in-memory runs. The [worker runs](dev/m4pro-jit-workers.csv) enabled
the LLVM and LLD helpers for both. The [default runs](dev/m4pro-jit-default.csv)
used Homebrew Clang and Xcode's linker.

| Program | Edit, workers | Edit, default | Rerun, workers |
| --- | ---: | ---: | ---: |
| Three lines | 82.25 → 9.49 | 147.78 → 55.19 | 5.36 → 4.75 |
| [klisp](../../examples/klisp/) | 118.59 → 48.64 | 196.87 → 110.81 | 30.73 → 30.25 |
| [kawk](../../examples/kawk/) | 116.83 → 35.28 | 223.25 → 106.82 | 5.90 → 5.72 |
| [krg](../../tools/krg/) | 102.29 → 20.65 | 199.30 → 92.87 | 5.72 → 5.31 |

All 64 worker edits and all 48 default edits finished sooner in memory.
So did 53 of the 64 worker reruns, mostly by less than a millisecond. The
host was very busy, with a load average between 50 and 70 on 14 cores. The
[benchmark](../../bench/dev/jit.py) alternates the engines within each
pair, uses distinct constants so that neither launches the other's
program, and compares their output.

The first helper used LLVM's JITLink, which lost almost every rerun. For
each process it built a general link graph, resolved every symbol through
ORC and then applied the relocations. Kern's objects need eight simple
relocation kinds in fourteen sections, so the helper now lays out, copies
and patches them itself. We alternated 150 direct launches of one test
from the same objects. Instructions vary little with the load.

| Program | JITLink | Direct | Native file |
| --- | ---: | ---: | ---: |
| krg, 704 KB bundle | 7.87 ms, 75.2 M | 2.39 ms, 18.5 M | 2.29 ms, 20.1 M |
| 64 tiny tests, 165 KB | 4.99 ms, 47.4 M | 2.18 ms, 16.6 M | 2.20 ms, 19.9 M |

Smaller steps were not enough. Linking zstd statically instead of loading
Homebrew's library saved 0.2 ms. We did not build a cache of linked
images. It would leave executable state on disk and could not help edits.

The rerun column also includes waiting. `Child.wait_timeout` checks for an
exit after sleeps of 1, 2, 4, 8 and then 10 ms, so a process that ends just
after a check is noticed late. That is why many samples fall near 10 and
20 ms. It affects both engines.

One plain design does not work. Linking each object separately gives every
object its own text range, but the fault handler scans a single
`__kern_text` to name the function that trapped. The helper places equal
sections of all objects together, as the system linker would, so the runtime
needs no changes. We also considered forking a warmed process. We rejected
it, since macOS libraries do not promise to work after a fork without exec
and every run would share one address layout.

We ran 332 programs from `tests` and `examples` natively and with both
helpers, with backtraces and allocation reports on. Status, output and
error text matched, including 74 programs that abort. For 20 programs only
the allocation report differed, and it also differed between two native
runs. Another 39 programs need test hooks, and both helpers rejected them.
Two C files with other instruction forms matched `ld` in 48 builds from two
compilers. 3,000 damaged bundles under address and undefined behavior
sanitizers either linked or failed with a message.

```sh
KERN_LLVM_WORKER="$PWD/dist/bootstrap/kern-llvm-worker" \
KERN_DEV_LINKER="$PWD/dist/bootstrap/kern-lld-worker" \
  python3 bench/dev/jit.py --rounds 16 > jit.csv
```

### In-memory tests on macOS

On 31 December 2026 we ran the same comparison for tests on the M4 Pro.
This table uses the native supervisor from `fd4d070`, before supervisor
reuse in `e8656114`. See the [journal](optimization-journal.md) for a
repeat with supervisor reuse and the revised loader.
Each cell shows median request-to-result time in milliseconds for native
and in-memory tests. The [worker runs](dev/m4pro-jit-tests-workers.csv)
have 16 pairs and the [default runs](dev/m4pro-jit-tests-default.csv) 12.

| Suite | Tests run | Edit, workers | Edit, default | Rerun, workers |
| --- | ---: | ---: | ---: | ---: |
| krg, affected, broken | 4 | 110.05 → 30.68 | 185.23 → 80.76 | |
| krg, affected, repaired | 4 | 106.89 → 30.57 | 168.06 → 80.66 | |
| krg, all | 12 | 170.58 → 57.94 | 174.03 → 79.89 | 22.20 → 16.66 |
| Tiny | 4 | 106.28 → 16.09 | 128.34 → 43.16 | 13.92 → 10.29 |
| Tiny | 64 | 165.90 → 42.64 | 168.75 → 62.40 | 57.33 → 38.48 |
| Expected traps | 16 | 101.41 → 20.57 | 137.52 → 53.73 | 30.32 → 16.85 |
| Properties, 25 cases each | 4 | 535.46 → 455.56 | 427.24 → 313.24 | 348.66 → 350.84 |

Without the properties, 167 of 168 edits and 128 of 140 reruns finished
sooner in memory. A native test launches the executable twice, for the
supervisor and for the test. In memory there is one launch. Properties
finished sooner in 26 of 28 edits and 19 of 28 reruns. Their trials run one
after another, and the native engine keeps one supervisor per property.

The host was very busy, with a one-minute load average between 29 and 70 on
14 cores. Compare within a row and column, not across the two runs.
The [benchmark](../../bench/dev/jit_tests.py) alternates the engines, gives
each different constants and requires equal results apart from engine and
time.

A native test starts two processes from the test executable. The first
supervises the second. In memory that would link the program twice, so
the driver supervises the test directly, as it does for interpreted tests.
Each watched process writes a line to stderr just before `main`. Without
that line there is no result to report. A test can start another copy of itself
through argument zero. If that copy cannot link, it leaves a file and
Kern reports the link error. The runner watches the driver for exit and
terminates its test group if the driver dies.

```sh
KERN_LLVM_WORKER="$PWD/dist/bootstrap/kern-llvm-worker" \
KERN_DEV_LINKER="$PWD/dist/bootstrap/kern-lld-worker" \
  python3 bench/dev/jit_tests.py --rounds 16 > jit-tests.csv
```

### Persistent LLD

On 31 December 2026 we compared the default linker with the
[persistent LLD helper](../dev.md#optional-persistent-linker) in the same
self-hosted compiler. Both sides reused Clang's link plan. Each cell
shows median milliseconds from edit request to test result, default → LLD.
The IR compiler column identifies how both sides compiled changed objects.

| Host and driver | IR compiler | 4 tests | 64 tests | 25 property cases | krg repair |
| --- | --- | ---: | ---: | ---: | ---: |
| Linux x86-64, Clang 18 | LLVM worker | 7.617 → 4.825 | 9.103 → 6.461 | 19.178 → 16.700 | 68.414 → 64.979 |
| M4 Pro, Apple Clang 21 | LLVM worker | 103.743 → 96.170 | 104.339 → 94.951 | 184.188 → 177.270 | 134.553 → 120.509 |
| M4 Pro, Homebrew Clang 23 | LLVM worker | 103.507 → 94.346 | 104.495 → 92.147 | 188.537 → 174.829 | 134.653 → 124.368 |
| Linux x86-64, Clang 18 | Clang | 13.999 → 11.324 | 15.538 → 12.913 | 25.936 → 23.266 | 78.418 → 74.336 |
| M4 Pro, Apple Clang 21 | Clang | 114.896 → 104.534 | 114.735 → 102.288 | 197.953 → 187.968 | 157.493 → 135.057 |
| M4 Pro, Homebrew Clang 23 | Clang | 135.617 → 125.083 | 137.748 → 126.944 | 228.241 → 218.909 | 171.555 → 153.536 |

The [small suites](dev/lld-worker.csv) used
`python3 bench/dev/selfhost_tests.py --linker "$PWD/dist/bootstrap/kern-lld-worker" --rounds 12`.
We set `KERN_LLVM_WORKER` for both sides of the LLVM worker runs.
Request order alternated and each round changed the return value so the
executable varied. LLD finished first in 203 of 216 pairs. The
[krg workload](dev/lld-worker-krg.csv) alternated six pairs of sessions
with two measured failure and repair cycles each. All three expected
failures appeared and all four selected tests passed after every repair.
All 360 measured LLD edits reported `fast_link`.

These are warm session results. They exclude startup and the periodic
restart. Linux used Gold and LLD 18, macOS used Xcode ld and LLD 23.
In a separate 200-build run, the Linux helper's resident memory rose
from about 53 to 63 MiB over the first 128 links. Kern restarted it on
link 129 and memory returned to about 54 MiB. The Mac helper stayed
around 36–39 MiB. Both sessions closed their helpers at EOF.

### Reusing Clang's linker command

On 31 December 2026 we compared the compiler from `461240b` with session
link plan reuse. Each cell gives median warm edit-to-result milliseconds
before and after. Both sides used the same object compiler in each row.

| Host and driver | IR compiler | 4 tests | 64 tests | 25 property cases | krg repair |
| --- | --- | ---: | ---: | ---: | ---: |
| Linux x86-64, Clang 18 | Worker | 12.06 → 7.66 | 12.71 → 9.47 | 23.81 → 19.31 | 66.81 → 67.60 |
| M4 Pro, Apple Clang 21 | Worker | 104.13 → 96.72 | 110.53 → 105.54 | 193.59 → 187.46 | 129.24 → 132.08 |
| M4 Pro, Homebrew Clang 23 | Worker | 96.49 → 67.49 | 96.50 → 69.15 | 187.07 → 155.39 | 156.57 → 130.04 |
| Linux x86-64, Clang 18 | Clang | 14.26 → 13.86 | 16.22 → 15.95 | 25.67 → 26.26 | 76.33 → 76.96 |
| M4 Pro, Apple Clang 21 | Clang | 106.27 → 108.88 | 107.15 → 106.99 | 201.12 → 208.52 | 152.78 → 155.18 |
| M4 Pro, Homebrew Clang 23 | Clang | 96.10 → 98.57 | 98.40 → 98.84 | 213.35 → 211.40 | 165.03 → 165.47 |

The [small suites](dev/link-plan.csv) alternated request order over
12 pairs per suite using `selfhost_tests.py --before OLD --compiler NEW --rounds 12`.
For the worker rows we exported `KERN_LLVM_WORKER` for both compilers.
The [krg runs](dev/link-plan-krg.csv) alternated six pairs of sessions
with two measured failure and repair cycles per session. Each broken
edit failed three selected tests and each repair passed all four.
All 360 measured candidate relinks reported `link_plan_reused`.
A separate Linux trace of three changing runs showed one Clang probe
instead of three, with three linker invocations in both cases.

The largest savings came with the [persistent worker](#persistent-llvm-worker).
The old driver already ran its probe in parallel with compilation, so
removing it saves little when object generation takes longer. With Clang
compiling objects there was no consistent latency win. Several medians
increased, including the Apple Clang property suite. These warm timings
exclude the initial probe and say nothing about release builds.

### System linker selection

On 31 December 2026 we compared `9baee32` with the new self-hosted
debug linker selection. The numbers below are median milliseconds
from an edit request to a test result. They include compilation and
test execution. Release builds keep their previous linker.

| Host and toolchain | 4 tests | 64 tests | 25 property cases |
| --- | ---: | ---: | ---: |
| [M4 Pro, Apple Clang 21](dev/m4pro-xcode-link.csv) | 120.98 → 107.57 | 128.04 → 116.92 | 214.69 → 204.71 |
| [M4 Pro, Homebrew Clang 23](dev/m4pro-homebrew-link.csv) | 120.82 → 117.96 | 123.60 → 120.09 | 210.33 → 207.14 |
| [Ryzen 7 9800X3D, Ubuntu Clang 18 and Gold](dev/linux-gold-link.csv) | 18.58 → 14.71 | 20.78 → 16.16 | 31.25 → 26.15 |

The [benchmark](../../bench/dev/selfhost_tests.py) alternated two warm
sessions over 12 edits per workload. Each edit selected one test and
recompiled one object. All 108 candidate requests used the prepared
linker command. Apple Clang names Xcode's linker directly. Homebrew
Clang already used the prepared command, so resolving the macOS
launcher saved less time.

For [krg](../../bench/dev/realworld.md), we alternated six pairs of
sessions with one warmup and two measured failure and repair cycles
each. Every edit shifted line numbers. All three expected failures
appeared and all four selected tests passed after repair.
Median repair time fell from 168.47 to 151.47 ms on the
[M4 Pro with Apple Clang](dev/m4pro-krg-link.csv) and from 84.10 to
77.18 ms on [Linux with Gold](dev/linux-krg-link.csv).

### Homebrew LLVM loading on macOS

A follow-up on the M4 Pro with Homebrew Clang 23 compared `1d9358e`
with a narrower change to the direct debug link. The default Homebrew
command asks Apple's linker to load Homebrew's LTO library even for
native objects. Kern omits that option only for a recognized arm64
job after checking every new and reused input for a Mach-O object
header. Unrecognized commands and bitcode keep the library option.

In [12 paired edits per suite](dev/m4pro-brew-native-link.csv) the median
fell from 121.90 to 102.84 ms for four tests, from 121.33 to 101.84 ms
for 64 tests, and from 202.71 to 184.44 ms for 25 property cases.
[The krg benchmark](dev/m4pro-brew-native-krg.csv) used six alternating
session pairs with two measured cycles each. Median failure time fell
from 192.43 to 171.39 ms and repair time from 191.50 to 165.71 ms.
A small program built with both drivers at the same output path produced
byte-identical executables that passed strict code signature verification.

### Clang startup in macOS debug sessions

On the M4 Pro, system Clang 21 starts a separate compiler process for a
single LLVM file by default. For that driver, Kern tries
`-fintegrated-cc1` for changed debug LLVM objects and retries the ordinary
command on failure or diagnostics. The two modes produced byte-identical
objects from the same debug `ksort` IR. Homebrew Clang 23 already runs cc1
in process. For a driver under `/opt/homebrew/`, Kern now asks `xcrun` to
locate the linker concurrently with Clang's link probe. There is no
persistent toolchain cache. Release builds and C compilation are unchanged.

Median edit-to-result times in ms, comparing `53407fd` with this change.
The [test benchmark](../../bench/dev/selfhost_tests.py) alternated request
order over 12 warm edits per suite. The [krg benchmark](../../bench/dev/realworld.md)
alternated six pairs of sessions, with two measured repairs in each.

| Compiler | 4 tests | 64 tests | 25 property cases | krg repair |
| --- | ---: | ---: | ---: | ---: |
| [Apple Clang](dev/m4pro-startup-usr.csv) | 104.22 → 97.85 | 103.98 → 100.51 | 207.85 → 203.99 | [153.94 → 150.60](dev/m4pro-startup-usr-krg.csv) |
| [Homebrew Clang](dev/m4pro-startup-llvm.csv) | 100.82 → 98.85 | 105.43 → 101.85 | 190.89 → 186.72 | [159.70 → 158.29](dev/m4pro-startup-llvm-krg.csv) |

The improvement is small on `krg`, where four units compile in parallel.
The sub-100 ms medians apply only to the four-test workload.

### Persistent LLVM worker

The [optional worker](../dev.md#optional-persistent-llvm-worker) keeps
LLVM loaded across native debug requests. Each cell shows median warm
edit-to-result time in milliseconds with the same self-hosted compiler,
first using Clang for changed IR and then using the worker.

| Host and driver | 4 tests | 64 tests | 25 property cases | krg repair |
| --- | ---: | ---: | ---: | ---: |
| [Linux x86-64, Clang 18](dev/linux-worker.csv) | 14.27 → 12.24 | 15.99 → 12.19 | 25.98 → 23.51 | [76.23 → 66.92](dev/linux-worker-krg.csv) |
| [M4 Pro, Apple Clang 21](dev/m4pro-apple-worker.csv) | 117.62 → 110.61 | 115.77 → 112.25 | 194.63 → 192.55 | [152.72 → 127.87](dev/m4pro-apple-worker-krg.csv) |
| [M4 Pro, Homebrew Clang 23](dev/m4pro-brew-worker.csv) | 98.03 → 94.01 | 99.07 → 95.73 | 182.92 → 180.87 | [170.22 → 150.48](dev/m4pro-brew-worker-krg.csv) |

The [small suites](../../bench/dev/selfhost_tests.py) used `--worker PATH`
and alternated request order over 12 pairs on Linux and 10 on macOS.
Each edit compiled one IR unit. For [krg](../../bench/dev/realworld.md),
we alternated six pairs of `--workloads krg-edit-test --warmups 1 --rounds 2`
sessions with `KERN_LLVM_WORKER` unset or set to the helper. Each edit
changed four of eight units. Three selected tests failed on the broken
edit and all four passed after repair. Eight unrelated tests were omitted.
The worker handled every changed IR unit in the enabled runs.

The Linux worker used LLVM 18 and both Mac runs used LLVM 23. The Apple
Clang comparison therefore also changes the code generator version.
These measurements exclude worker startup and do not cover clean or
release builds. Small differences on the single-unit suites may be noise.

### Initial direct linking measurements

In a persistent debug session the Kern-built compiler asks Clang for
the system linker command while compiling changed objects. That hides
most of the time Clang spends preparing the link. If it cannot use the
command or the link fails, Kern retries through the Clang driver.

| Host | Suite | Before (ms) | After (ms) | Reduction |
| --- | --- | ---: | ---: | ---: |
| Linux | 4 tiny tests | 24.84 | 19.60 | 21.1% |
| Linux | 64 tiny tests | 26.63 | 21.45 | 19.4% |
| Linux | 4 properties, 25 cases each | 37.37 | 32.65 | 12.6% |
| macOS | 4 tiny tests | 151.88 | 122.11 | 19.6% |
| macOS | 64 tiny tests | 155.97 | 122.66 | 21.4% |
| macOS | 4 properties, 25 cases each | 241.81 | 209.06 | 13.5% |

The [Linux samples](dev/linux-selfhost-link.csv) and
[macOS samples](dev/m4pro-selfhost-link.csv) compare `a3788b0` with
`ad22925` on a Ryzen 7 9800X3D and an M4 Pro. The
[benchmark](../../bench/dev/selfhost_tests.py) used two warm
`dev --stdio --affected` sessions and alternated request order over
ten edits per suite. The table shows median time from request to reply,
including one selected test or 25 generated cases. Every edit changed
one LLVM module. Both support objects were reused, and the new compiler
reported `planned_link` on all 60 measured edits.

The table excludes initial builds and edits that preserve all link
inputs. The latter can skip the link altogether. For example, replacing
a comment with another of equal length preserved the executable in the
[regression test](../../tests/selfhost_objects_test.go). The current compiler
also reuses the executable after trailing newlines beyond the last
emitted span. Moving a trap still updates its source location.

```sh
python3 bench/dev/selfhost_tests.py --before /path/to/a3788b0/kern-self --rounds 10
```

## Native test selection

Before object reuse, when only one of four properties depended on an edit, the Kern-built
compiler ran 25 of 100 generated cases. That reduced median time from
**159 to 121 ms on Linux** and **727 to 394 ms on macOS**. The savings
were smaller for trivial tests. Both sessions rebuilt and linked the
entire test executable on every edit.

| Host | Suite | Full run (ms) | `--affected` (ms) |
| --- | --- | ---: | ---: |
| Linux | 4 tiny tests | 107.42 | 107.36 |
| Linux | 64 tiny tests | 115.67 | 111.11 |
| Linux | 4 properties, 25 cases each | 158.61 | 121.13 |
| macOS | 4 tiny tests | 289.61 | 279.70 |
| macOS | 64 tiny tests | 319.84 | 301.51 |
| macOS | 4 properties, 25 cases each | 727.00 | 394.04 |

The [Linux samples](dev/linux-selfhost-selection.csv) are from a Ryzen 7
9800X3D and the [macOS samples](dev/m4pro-selfhost-selection.csv) are
from an M4 Pro. The [benchmark](../../bench/dev/selfhost_tests.py) runs two
persistent sessions against the same disposable project. After a warmup
it alternates which session goes first across ten body edits. The table
shows median request-to-reply time, including compilation, linking and
test execution. Each run checks the pass, omission and case counts and
verifies that the session rebuilt the executable. These are synthetic
tests with one caller of the edited helper. Shared helpers can select
more tests and save less time.

```sh
python3 bench/dev/selfhost_tests.py --rounds 10
```

## Native debug linking

Preparing the linker command during code generation saved **5–6 ms**
per `kern dev` rebuild on the Ryzen 7 9800X3D. On a 100-helper project
that cut the median from **25.67 to 20.31 ms**. Even when every object
was reused, Kern linked a new executable and the benchmark ran it to
check the result.

| Workload | Linux before → after | Saved | M4 Pro before → after | Saved | Objects reused |
| --- | ---: | ---: | ---: | ---: | ---: |
| 100 helpers, unchanged | 25.45 → 20.26 ms | 20.4% | 139.83 → 105.63 ms | 24.5% | 4/4 |
| 1 helper, edited | 24.95 → 20.09 ms | 19.5% | 155.55 → 121.76 ms | 21.7% | 0/1 |
| 100 helpers, edited | 25.67 → 20.31 ms | 20.9% | 184.63 → 143.14 ms | 22.5% | 3/4 |
| 1,000 helpers, edited | 31.44 → 26.18 ms | 16.7% | 160.33 → 127.55 ms | 20.4% | 7/8 |
| kzip demo banner | 56.78 → 50.80 ms | 10.5% | 176.30 → 145.54 ms | 17.4% | 3/4 |
| 20,304-line stress program | 68.91 → 63.18 ms | 8.3% | 179.96 → 148.42 ms | 17.5% | 7/8 |

The [Linux run](dev/linux-link.csv) used Clang 18 and gold.
The [M4 Pro run](dev/m4pro-link.csv) used Homebrew Clang 23 and the
system linker on the development Mac. The new driver finished first
in 120 of 120 Linux pairs and 112 of 120 Mac pairs. The Mac timings
varied more, particularly for the 100-helper edit.

Both runs compare the driver with incremental initializer support
to the same code with parallel link preparation. The [benchmark](../../bench/dev/native.py)
alternates driver order, drops two warmups and reports medians of 20
pairs per row. Timing covers the stdio request through the JSON reply.
Each round checks both executables and the interpreter result separately.
All measured builds of the new driver used the planned command.
In a separate Linux check, the two drivers produced byte-identical
executables for kzip, the stress program and a parent/child thread-local
example.

Clang still chooses the startup files, flags and libraries for every
build. Kern overlaps that decision with compiling the application and
checking the runtime object. If the command is ambiguous or fails, Kern
retries through Clang. Release builds and ordinary `kern build` keep
their existing link path.

To reproduce with the previous and current drivers, generate the stress
input under [Reproduce](#reproduce) and use a warm runtime cache.

```sh
python3 bench/dev/native.py "$BEFORE" "$AFTER" > edits.csv
python3 bench/dev/native.py "$BEFORE" "$AFTER" "$work/kern/stress.kern" > stress.csv
```

## Constants and thread-locals

Changing an imported constant and a thread-local initializer together
took **0.146 ms** to check and **0.230 ms** to run affected tests on
Linux. The native rebuild still took **25.7 ms**, including linking.

| Edit on Ryzen 7 9800X3D | Before | After | Functions reused | Objects reused |
| --- | ---: | ---: | ---: | ---: |
| Two initializers, check | 5.342 ms | 0.146 ms | — | — |
| Two initializers, test | 5.900 ms | 0.230 ms | 117/119 | — |
| Two initializers, interpreted run | 2.750 ms | 0.169 ms | 102/104 | — |
| Two initializers, native build | 29.278 ms | 25.727 ms | 102/104 | 3/4 |
| kzip demo banner, native build | 62.577 ms | 54.683 ms | 232/233 | 3/4 |

The first four rows use a synthetic project with 100 helpers. The
[benchmark](../../bench/dev/values.py) changes `lib.Base`, folded into
`lib.Table`, and `app.total`, a mutable thread-local. Each edit keeps
source offsets fixed. Both drivers use `--affected`. The earlier driver
ran all 14 tests. The new one ran the two that read the changed values.
The last row edits a function in [kzip](../../examples/kzip/kzip.kern)
that reads module constants, leaving their initializers unchanged.

These are [medians of 20 paired requests](dev/linux-values.csv) per row
after two warmups, alternating driver order. Timing starts at the stdio
request and ends at the JSON reply. The benchmark checks interpreted
output and runs both native executables outside the build timer on every
round. Both drivers include the same Linux fix for thread-local declarations
in LLVM units, since the earlier driver otherwise failed to link this case.

```sh
python3 bench/dev/values.py "$BEFORE" "$AFTER" > values.csv
```

## Native edits and interpreted runs

On Linux, the new `kern dev` cut a warm debug rebuild of
[the kzip example](../../examples/kzip/kzip.kern) from **95.0 to 64.0 ms**.
In this earlier comparison, changing the demo banner still required
a fresh lowering because the function uses a module constant.
Splitting the application into stable units
let Kern keep three of four native objects even in that case.

| Edit on Ryzen 7 9800X3D | Previous build | New build | LLVM units reused | Objects reused | New `run` |
| --- | ---: | ---: | ---: | ---: | ---: |
| 1 helper | 30.34 ms | 25.27 ms | 0/1 | 0/1 | 0.15 ms |
| 100 helpers | 32.51 ms | 25.71 ms | 3/4 | 3/4 | 0.27 ms |
| 1,000 helpers | 73.47 ms | 31.66 ms | 7/8 | 7/8 | 1.16 ms |
| kzip | 94.97 ms | 63.97 ms | 0/4 | 3/4 | 191.51 ms |
| 20,304-line stress program | 75.04 ms | 69.08 ms | 7/8 | 7/8 | 33.72 ms |

The two build columns measure edit to executable. The last column
measures edit through completed execution in a separate interpreter
session, including output capture. Use `run` for quick feedback on small
inputs. The kzip demo compresses and restores several datasets and
spends more time executing in the interpreter than a native build takes.

Each value is a [median of 20 paired edits](dev/linux-native.csv) after
two warmups per workload. Both drivers already supported generic edits.
The [benchmark](../../bench/dev/native.py) alternates which driver builds
first, timing from the stdio request through the JSON reply. It runs both
executables outside that timer and checks their outputs and the interpreter
result every round. The synthetic cases edit one expression at fixed
offsets and leave all but one helper uncalled. The stress edit changes a
DAG function argument and checks that the checksum changes every round.
The Linux host had Clang 18 and gold available. The small single-unit
build uses the faster linker path without any LLVM or object reuse.

To reproduce, use the driver immediately before these changes as
`BEFORE` and the current one as `AFTER`. The stress input is generated
by the scale-1 command under [Reproduce](#reproduce).

```sh
python3 bench/dev/native.py "$BEFORE" "$AFTER" > native.csv
python3 bench/dev/native.py "$BEFORE" "$AFTER" "$work/kern/stress.kern" > stress.csv
```

## Methods and generic specializations

The [specialization driver](../../bench/dev/specialization.py) edits
`Cell.score` and the generic `width` function it calls. Both have
`u32` and `u64` callers. Kern recompiles four functions and keeps the
100 unrelated helpers. With `--affected`, it runs the two tests that
use those methods. The previous driver ran all 14.

| Warm request | [Linux Ryzen 7 9800X3D](dev/linux-specialization.csv) | [M1 Pro](dev/m1-specialization.csv) |
| --- | ---: | ---: |
| Check both edits | 3.845 → 0.152 ms | 5.604 → 0.396 ms |
| Test with `--affected` | 4.530 → 0.236 ms | 6.598 → 0.530 ms |
| Build debug executable | 36.824 → 33.028 ms | 95.626 → 90.259 ms |
| Build after switching one caller’s type | 30.778 → 30.972 ms | 87.766 → 87.665 ms |

The last row measures a different edit. One caller alternates between
`u32` and `u64` while the other keeps using `u64`. Each time, Kern
reuses 105 functions. Adding the second type grows the program from
106 to 109 functions, and dropping it returns the count to 106.
Native build time barely changed. Both drivers still emit LLVM code
and link the executable.

Each arrow compares the multi-function driver before generic support
with the new driver. Values are medians of 20 paired edits after two
warmups, alternating which driver goes first. Timing starts at the
`kern dev --stdio` request and ends at the JSON response. It excludes
startup, edits and execution of the resulting binaries. The driver
checks the exit status of all 88 native runs per machine.

```sh
python3 bench/dev/specialization.py "$BEFORE" "$AFTER" > specialization.csv
```

## Multi-function edits

The [batch driver](../../bench/dev/batch.py) changes three functions in
two libraries before each request. One edited function calls another.
The project contains 13 modules. In both test modes Kern reused 36 of 39
compiled functions and rechecked the two libraries. With `--affected`,
three tests ran, including one that depends on both libraries.

| Warm request | [Linux Ryzen 7 9800X3D](dev/linux-batch.csv) | [M1 Pro](dev/m1-batch.csv) |
| --- | ---: | ---: |
| Check | 5.328 → 0.152 ms | 7.901 → 0.767 ms |
| Run all 13 tests | 5.737 → 0.251 ms | 8.641 → 1.007 ms |
| Test with `--affected` | 5.694 → 0.245 ms | 8.553 → 0.998 ms |
| Build debug executable | 34.315 → 30.575 ms | 92.665 → 87.328 ms |

Each arrow compares the previous single-body implementation with batch
compilation. The old driver fell back to the full test suite on every
multi-function edit. The new driver saved almost as much time when
running all 13 tests. These assertions are cheap, so skipping ten of
them made little difference.

Each cell gives medians for 20 paired edits after two warmups. The driver
alternates which binary runs first. Timing starts with a command sent
to a persistent `kern dev --stdio` process and ends at the JSON reply.
It includes rereading files and excludes file writes, startup and polling.
The edits keep source offsets fixed. Both test modes alternate between
a passing suite and a failure in the shared test.

For the native measurement the driver changes the application entry
point once before warmup to return a value derived from both libraries.
Each measured edit rebuilds three of five IR functions. Both versions
still generate LLVM code and link an executable. All 44 executables
per host returned the expected status when run outside the timer.

To reproduce with the two binaries and a working Clang installation, run

```sh
python3 bench/dev/batch.py "$BEFORE" "$AFTER" > batch.csv
```

## Callback selection

In the [property lab](../../examples/property_lab/), changing `marker`
used to rerun the record generator and stack model because both use
callbacks. With `kern dev --affected --fuzz`, only the marker property
now runs. The 250 marker trials are unchanged. Skipping 50 more expensive
trials accounts for most of the difference.

| Edited function | Properties run before → after | [Linux Ryzen 7 9800X3D](dev/linux-callbacks.csv) | [M1 Pro](dev/m1-callbacks.csv) |
| --- | ---: | ---: | ---: |
| `marker` | 3 → 1 | 27.787 → 2.153 ms | 52.070 → 3.455 ms |
| `record` generator | 2 → 1 | 25.313 → 14.570 ms | 49.303 → 29.368 ms |
| `valid` stack invariant | 2 → 1 | 25.679 → 10.980 ms | 49.293 → 20.650 ms |

The [driver](../../bench/dev/callbacks.py) alternates which binary goes
first on identical passing edits in a disposable project. Each cell shows
the median of 20 paired edits after two warmups. The timer covers a
`test` request through the JSON reply in a warm `--stdio` session,
excluding the file write, startup and polling. The driver checks the
selected property names, case counts, omitted tests and IR reuse on
each edit. An unchanged final request must run all four properties again.
Suites with cheaper callbacks will save less time.

To reproduce, set `BEFORE` and `AFTER` to drivers built with the old
and new selectors and run

```sh
python3 bench/dev/callbacks.py "$BEFORE" "$AFTER" > callbacks.csv
```

## Property lab

The [lab driver](../../bench/dev/lab.py) plants two bugs in a disposable
[example](../../examples/property_lab/). With seed 42 and a 500-trial
limit, ordinary generation missed a four-byte marker on both hosts.
The guided search found `1,2,3,4` on trial **94**. It had observed eight
edges, retained four inputs and tried 65 mutations. This is one example
with nested branches. Other properties and seeds can favor fresh inputs.

The second bug returned the oldest item from a stack. Kern reduced the
failure to `push(0), push(1), pop(0)`. Fresh processes running with a
different seed and one scheduled trial reproduced both saved failures.
After repair, all four configurations passed 400 generated cases and
the two regressions.

| Host and raw samples | Report saved marker failure | Pass saved input and 250 guided trials |
| --- | ---: | ---: |
| [Linux, Ryzen 7 9800X3D](dev/linux-lab.csv) | 0.183 ms | 1.812 ms |
| [Apple M1 Pro](dev/m1-lab.csv) | 0.443 ms | 3.408 ms |

The timing loop filters to the marker property and alternates one
function between a wrong and correct final byte. Each cell is the median
of 20 edits after a warmup pair. The timer covers sending `test` to a
warm `kern dev --stdio --fuzz` process through receiving its JSON reply.
It includes reading the project, updating one IR function and running
the property. File writes, polling, startup, initial discovery of the bug
and native verification are outside the timer.

## Automatic regression capture

On the [byte-packing example](../../examples/properties/bytes_test.kern),
`kern dev --capture` saved the first minimized failure. Both hosts
produced byte-identical JSON for `first=0 second=1 little=true`.
After restarting with `--cases=1 --seed=111`, Kern caught the bug
on the saved input before generation. A repaired build passed the saved case and 100 generated
trials across all four engine and optimization configurations.

| Host and raw samples | Report saved failure | Pass saved case and 100 generated trials |
| --- | ---: | ---: |
| [Linux, Ryzen 7 9800X3D](dev/linux-regressions.csv) | 0.133 ms | 0.913 ms |
| [Apple M1 Pro](dev/m1-regressions.csv) | 0.316 ms | 1.549 ms |

The [benchmark](../../bench/dev/properties.py) alternates the same
shift edit and repair described below. Medians cover 20 pairs in one
`kern dev --stdio --capture` process. Each request includes reading
the saved file and updating one function. The warmup pair includes
the initial shrink and file write and is excluded. File edits, polling,
process startup and the separate native checks are outside the timer.
These measurements cover one saved case and one small property.

## Automated property testing

The [byte-packing property](../../examples/properties/bytes_test.kern)
checks that two bytes survive a round trip in either byte order. The
[driver](../../bench/dev/properties.py) alternates between shifting the
second byte by seven bits and restoring the correct shift of eight.
Every broken edit failed on trial two and shrank to
`first=0 second=1 little=true`. On each repair, `kern dev` retried
that input first and then ran all 100 scheduled cases.

| Host and raw samples | Retry and run 100 cases | Find and shrink failure |
| --- | ---: | ---: |
| [Linux, Ryzen 7 9800X3D](dev/linux-properties.csv) | 0.820 ms | 0.148 ms |
| [Apple M1 Pro](dev/m1-properties.csv) | 1.600 ms | 0.369 ms |

Each cell is the median of 20 edits after one warmup pair. Timing starts
when the driver sends `test` to a persistent `kern dev --stdio` process
and ends when it receives the complete JSON reply. This includes rereading
the project and updating one function. It excludes writes, watch polling,
startup and native builds. These are tiny interpreter tests. More expensive
properties pay for every trial and shrink attempt.

Outside the timer, both hosts reproduced the failure with
`--replay=0,1,1`, passed that input after repair and passed 100 trials
in debug and release on the interpreter and native engines. The M1 Pro
scratch checkout omitted an unrelated x86-64-only loop optimization.

## Incremental test execution

On Linux a one-function edit in a library followed by all 12 tests took
**0.21 ms** at the median. Both drivers used persistent `kern dev --stdio`
sessions. The earlier driver reused diagnostics and rebuilt the test
program. The new driver reused validated functions. **Every selected test
ran on every request.** The optional `--affected` flag was off.

| Host | Edited file | Pairs | Before (ms) | After (ms) | Reused functions |
| --- | --- | ---: | ---: | ---: | ---: |
| [Linux](dev/linux-tests.csv) | Library in 13-module project | 24 | 4.57 | 0.21 | 25/26 |
| Linux | Large application | 12 | 68.25 | 9.02 | 615/616 |
| Linux | Test beside large application | 12 | 64.50 | 0.70 | 615/616 |
| [M1 Pro](dev/m1-tests.csv) | Library in 13-module project | 24 | 6.87 | 0.94 | 25/26 |
| M1 Pro | Large application | 12 | 101.65 | 12.52 | 615/616 |
| M1 Pro | Test beside large application | 12 | 98.07 | 1.29 | 615/616 |

The [benchmark](../../bench/dev/tests.py) alternates driver order and
excludes one warmup pair per workload. It measures from writing the
request to reading the complete response, including reading the project
from disk. File writes and watch polling are outside the timer. Each
edit changes a number and alternates the expected result between pass
and fail. The driver checks the failure name, counts and reuse. The
M1 Pro had routine background activity during the run.

The small workload changes one of 12 libraries. The large workload
appends a small function to the 20,304-line stress program and tests it.
The final workload edits the assertion in a separate small test file
beside that same application. Each large workload runs one short test.
These examples measure compilation and dispatch overhead. Long-running
tests still pay their full execution cost. Signature changes, new generic
specializations and edits that shift later declarations can rebuild the
whole test program.

## Original agent requests

Median wall time in milliseconds after a source edit. The fresh CLI and
persistent session used the same Kern binary on each host. Each pair
saw the same edited file, alternating which ran first. The timer includes
process startup for the CLI and the pipe round trip for the session.
It excludes the file write and the first warmup pair. Both paths read
the project from disk.

| Host | Work after each edit | Pairs | Fresh CLI | `dev --stdio` | Reuse in dev |
| --- | --- | ---: | ---: | ---: | --- |
| [Linux](dev/linux.csv) | Check 13 modules | 24 | 5.12 | 2.30 | 12/13 module checks |
| Linux | Run 12 interpreter tests | 24 | 5.35 | 4.39 | 12/13 module checks |
| Linux | Check 20,304 lines | 16 | 35.89 | 11.66 | Single body in one module |
| Linux | Rebuild 20,304 lines | 12 | 120.20 | 114.31 | 6/7 LLVM objects |
| [M1 Pro](dev/m1-pro.csv) | Check 13 modules | 24 | 11.83 | 3.95 | 12/13 module checks |
| M1 Pro | Run 12 interpreter tests | 24 | 12.28 | 6.91 | 12/13 module checks |
| M1 Pro | Check 20,304 lines | 16 | 53.31 | 16.47 | Single body in one module |
| M1 Pro | Rebuild 20,304 lines | 12 | 210.52 | 205.01 | 6/7 LLVM objects |

The Linux host used Go 1.27.3 and Clang 18. The M1 Pro used Go 1.27.5
and Apple Clang 21 with routine desktop activity. Both sets measure the
request protocol, which bypasses watcher timers.

The small project imports 12 libraries of 21 functions each. Each edit
changes the value returned by one library. Both test commands ran all
12 tests in the debug interpreter. Module hits count reused diagnostics.
These earlier measurements predate reuse of lowered test code.

The large project changes a call argument in one function of the scale-1
compile stress program. Checks refresh declarations and check one body.
Debug builds use `kern build --cache=objects` and `kern dev --stdio -o dev-app`.
Both executables ran outside the timer. Their checksums matched in every
pair and changed with every edit. The session still pays for lowering,
code generation and linking.

The separate M1 Pro regression run exposed an existing ARM64 crash in
the native release test dispatcher. All six failing cases also failed
on the pre-dev baseline. Apple Clang 21 generated a stack probe with a
misaligned stack pointer for the dispatcher's eight-byte temporary.
Allocating it in the entry block keeps it in the fixed frame. The timed
tests used the interpreter, and the native rebuilds used the application
entry point. Neither invokes the native test dispatcher.

## Testing on save

With incremental test execution, the Linux median was
[19.62 ms for 30 saves](dev/linux-watch-tests.csv), including polling,
running all four example tests and reading the JSON response. Timing
depends on when each save lands relative to the polling interval.

In a separate Linux run before incremental test execution, the watcher
took **24.45 ms** from atomic file
replacement to a complete JSON reply, including time waiting for the
filesystem poll. The benchmark alternated failure and recovery on 30
saves of [the product test](../../examples/testing/app_test.kern). It
verified the outcome and sequence of every reply. The median fell from
[43.32 ms with two regular polls](dev/linux-watch-before.csv) to
[24.45 ms with a 5 ms confirmation poll](dev/linux-watch.csv). Both used
the same 25 ms idle interval.

## Reproduce

Use Python 3, Go and Clang. From the repository root run

```sh
work=$(mktemp -d)
go run ./bench/compile_stress -langs=kern -scale=1 -runs=1 -keep="$work"
python3 bench/dev/measure.py "$work/kern-cli" "$work/kern/stress.kern" > "$work/pairs.csv"
python3 bench/dev/watch.py "$work/kern-cli" > "$work/watch.csv"
python3 bench/dev/properties.py "$work/kern-cli" > "$work/properties.csv"
python3 bench/dev/properties.py "$work/kern-cli" --capture > "$work/regressions.csv"
python3 bench/dev/lab.py "$work/kern-cli" > "$work/lab.log"
```

To measure incremental test execution, set `BEFORE` to a driver built
with the original `dev --stdio` command before the test program cache.

```sh
python3 bench/dev/tests.py "$BEFORE" "$work/kern-cli" "$work/kern/stress.kern" > "$work/tests.csv"
```

The [paired driver](../../bench/dev/measure.py) writes nanosecond timings
with module or object counts. The [watch driver](../../bench/dev/watch.py)
edits a disposable copy of the example. Run each on an idle machine.
These workloads measure edits to function bodies. Signature changes and
project-wide edits can invalidate more work.
