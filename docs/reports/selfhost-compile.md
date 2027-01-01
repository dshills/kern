# Self-hosted compile speed after RC1

## Parallel development builds and runtime compilation

On 31 December 2026 we timed a real edit to `krg.ascii_lower` with
[`kern dev --stdio --affected`](../../bench/dev/realworld.md). Each edit
moved later source locations. Introducing the bug failed three tests,
repairing it passed all four selected tests, and both omitted eight.
These are median request times including compilation, linking and tests.

| Host | Introduce bug | Repair |
| --- | ---: | ---: |
| [Linux Ryzen 7 9800X3D, Clang 18](dev/linux-krg-edits.csv) | 170.46 → 84.31 ms | 169.21 → 83.54 ms |
| [M4 Pro, Apple Clang 21](dev/m4pro-krg-edits.csv) | 217.47 → 162.89 ms | 215.19 → 161.35 ms |

We alternated driver order across six pairs of sessions. Each session
ran one warmup cycle and two measured cycles. Both drivers used the same
runtime sources. The old driver compiled two of four units sequentially.
The new driver compiled four of eight concurrently. This edit still needs
new code. A comment after the final emitted source span can now reuse
the executable and run the tests again.

A separate [12-pair Linux run](dev/linux-runtime-parts.csv) compared the
`8e20c57` compiler and runtime with the parallel build on the 20,304-line
stress program. The median release build with a fresh runtime cache and
no installed object fell from **544.26 to 434.69 ms**. Every output ran
and printed the expected checksum. With matching bundled runtimes, a separate
[12-pair comparison](dev/linux-runtime-parts-installed.csv) of the previous
and new Linux test kits measured 363.93 and 364.00 ms respectively.
The M1 Pro numbers below predate these changes.

## Debug builds of real applications

On 31 December 2026 we compared `202c09f` with a compiler that applies the
direct macOS link to debug builds and compiles their LLVM IR with `llc`. The
host was an M4 Pro with Clang 23.1.8, shared with other work. Builds
alternated between compilers after a warmup, with a warm runtime cache and
no application cache. Median milliseconds over 11 pairs. All 77 improved.

| Program | Before | After | Change in time | CPU before → after | Executable |
| --- | ---: | ---: | ---: | ---: | ---: |
| hello | 181 | 84 | −53% | 237 → 201 | 133 → 133 KB |
| kload | 207 | 84 | −58% | 265 → 246 | 218 → 218 KB |
| Forge | 224 | 87 | −61% | 270 → 254 | 270 → 271 KB |
| krg | 263 | 94 | −63% | 320 → 351 | 402 → 421 KB |
| kawk | 206 | 104 | −54% | 462 → 470 | 652 → 628 KB |
| ksum | 346 | 126 | −64% | 373 → 390 | 805 → 840 KB |
| Kern itself | 522 | 353 | −33% | 2,669 → 2,110 | 5,466 → 4,473 KB |

The krg, Forge and kload medians fall below 100 ms. The compiler does not.
Each of its 14 LLVM jobs takes 76 to 99 ms on its own, after about
140 ms of checking, lowering and emission.

- **Direct link and overlap.** The link fell from 83 to 23 ms, and the runtime
  no longer delays the application. The runtime still costs about 50 ms of
  Clang on every build and sets the floor for small programs.
- **Compiling with llc.** Clang takes 37 ms to start and `llc` 17 ms. Given the
  same target version, the two wrote byte-identical objects for hello,
  krg, Forge, kload and the compiler.
- **Smaller units.** Splitting from 6,000 instructions took krg from about
  150 to 99 ms. Units of 3,000 or 4,000 used more CPU without finishing sooner.
- **Unused helpers.** Over half of the helpers in each krg unit were never
  called. Removing them cut the compiler's build CPU by 11% and its debug
  executable by 18%.
- **Parallel validation.** Checking the compiler's IR took 35 ms on one thread.
  Programs with at least 1,024 functions share that work. The validator
  also parallelizes programs with 128–1,023 functions when they contain
  at least 16,384 IR steps. See the [measurements](optimization-journal.md#scheduling-validation-by-ir-volume).

Without splitting and pruning, all six programs compared had byte-identical
executables. With them, 22 workloads ran in the same number of
instructions within 0.3%, a trap in ksort printed the same location and
backtrace, and allocation reports matched. `emit-llvm`, `--debug` and
`--cache` output did not change. We compiled split units of krg and ksum
for AArch64 and x86-64 Linux and found no missing or duplicate symbols,
but did not run them there. The direct link and `llc` apply only to macOS.

LLVM's older instruction selector (`-global-isel=0`) was slower, 123 ms
against 110 ms for krg. Skipping the link's UUID or signature saved nothing.

### With Apple Clang

Apple's tools include no `llc`. On the same day we compared `25de1b8` with a
compiler that starts Apple's `clang -cc1` itself for each debug LLVM unit.
The initial prototype ran on the same M4 Pro with Apple Clang 21.0.0 from Xcode, under
heavy load from other work (load average above 30). Treat the fastest
builds as lower bounds on that host. Builds alternated
after a warmup with a warm runtime cache.

| Program | Pairs | Median before → after | Fastest before → after | CPU before → after | Pairs improved |
| --- | ---: | ---: | ---: | ---: | ---: |
| hello | 81 | 72 → 73 ms | 64 → 62 ms | 139 → 130 ms | 52 |
| kload | 81 | 80 → 81 ms | 72 → 69 ms | 204 → 190 ms | 56 |
| krg | 81 | 110 → 92 ms | 86 → 75 ms | 315 → 275 ms | 71 |
| Forge | 31 | 105 → 99 ms | 78 → 70 ms | 221 → 204 ms | 23 |
| kawk | 31 | 135 → 116 ms | 101 → 86 ms | 480 → 377 ms | 26 |
| Kern itself | 11 | 381 → 365 ms | 364 → 340 ms | 2,208 → 2,030 ms | 7 |

For the largest krg unit, `/usr/bin/clang` took 47 ms, the compiler it
selects 39 ms and that compiler's own `-cc1` job 35 ms. All three wrote the
same object. Small programs gain little time because preprocessing the
runtime, which still goes through `/usr/bin/clang`, now finishes last.

Executables have the same size and, for 16 applications, the same bytes
apart from the linker's UUID and the signature of its page. Apple's linker
derives that UUID from temporary paths. For the compiler it also sometimes
orders import stubs differently under load, with either version of Kern.
Homebrew builds did not change in debug or release mode.

Units of 3,000 or 4,500 instructions used more CPU for kawk without a
consistent gain. Dropping the LTO library or the outlining option from the
link saved nothing, and `-global-isel=0` was slower here too.

## Release builds of real applications

On 31 December 2026 we compared `0b4ddc0` with prototype `cc4ddd9` on
the same application sources from that experiment. The prototype links
directly on macOS, splits smaller programs and keeps large values in
memory. The host was an M4 Pro with Clang 23.1.8. Builds alternated
between compilers after a warmup, with a warm runtime cache and no
application cache. Other work was running on the machine, so compare
within each row. Median milliseconds over seven pairs, or three for
the last three rows. Every pair improved except one compiler rebuild.

| Program | Before | After | Change in time | CPU before → after |
| --- | ---: | ---: | ---: | ---: |
| hello | 180 | 83 | −51% | 233 → 216 |
| krg | 797 | 207 | −74% | 840 → 1,289 |
| ksort | 511 | 212 | −58% | 566 → 773 |
| kawk | 464 | 294 | −35% | 1,633 → 2,011 |
| kdb | 473 | 169 | −65% | 519 → 726 |
| kload | 325 | 185 | −43% | 381 → 419 |
| kroute | 309 | 171 | −44% | 368 → 409 |
| klisp | 442 | 182 | −59% | 497 → 650 |
| ksearch | 327 | 153 | −52% | 375 → 461 |
| kray | 351 | 170 | −53% | 408 → 446 |
| kq | 351 | 154 | −57% | 400 → 497 |
| kvm | 587 | 186 | −68% | 640 → 950 |
| ksim | 568 | 183 | −67% | 619 → 923 |
| kzip | 5,514 | 161 | −97% | 5,380 → 506 |
| ksum | 2,244 | 555 | −76% | 2,245 → 1,949 |
| Kern itself | 1,693 | 1,652 | −4% | 12,544 → 12,033 |

CPU is the lowest total across a build. Most applications trade
extra CPU for the shorter wait. Kawk, ksum and the compiler still
miss a 250 ms target. In ksum one function inlines six
hashing pipelines, and that single Clang job sets the pace.

### What helped

- **Linking directly.** Starting Clang to link took 75 ms, against
  21 ms for its linker command without the unused LTO library. That
  command and the runtime now overlap application compilation. All
  ten applications compared had byte-identical executables, about
  100 ms sooner.
- **Splitting smaller programs.** Naive splitting ran 15% slower
  overall and up to 2.9 times slower on klisp and BLAKE2s. LLVM had
  lost private linkage, sole callers and callbacks. Grouping related
  functions and importing accessors that return borrowed addresses
  recovered that speed. The planner had overlooked those accessors
  before, even in large programs.
- **Keeping large values in memory.** Kzip returns an 11,652-byte
  record that LLVM expanded into scalar values. See
  [large values](../../selfhost/PLAN.md#large-values-in-hosted-llvm).

### Execution speed

Across 22 workloads from 13 applications, seven interleaved rounds gave
geometric means of −1.0% wall time, −1.3% cycles and −0.8% instructions.
All outputs matched. Cycles ranged from −12.3% (kload) to +4.2% (SHA-256
in ksum). The SHA-256 instruction count did not change. Relinking
the original objects in another order also cost 4.6%, and two of four
new link orders matched the original within 0.2%, so we attribute that
result to code layout. A dense krg regular expression stayed 1–2% slower
in cycles across four link orders while executing 1% fewer
instructions. Ksim's network workload ran 10.6% more instructions
for 1.5% more cycles.

Debug LLVM was byte-identical for the 15 applications and the compiler.
We compiled split units of four applications for AArch64 and x86-64
Linux and found no missing or duplicate symbols, but did not run
them there. The direct link applies only to macOS.

The integrated compiler also parallelizes LLVM emission and fixes large
argument storage and fallible output cleanup. The current kzip initializes
tables in place. See the [journal](optimization-journal.md) for subsequent
measurements.

### What did not help

- Sharing constant table initializers between units had no effect.
- Larger import limits and helper imports three levels deep matched
  the smaller settings.
- `inlinehint` and private linkage in the compiler build added 2.7 s
  and 0.8 s of CPU time. Both now apply only to small programs.
- Units of 1,000 or 1,500 instructions used more CPU without
  finishing sooner. Group limits of 2,000 and 2,500 steps gave up the
  klisp and BLAKE2s gains, and 8,000 did no better than 4,000.

## Release kits and first builds from source

On 31 December 2026 we compared the previous `5002781` kits with
`e98a3b3`. Both Mac kits were built on the M4 Pro with Xcode's SDK and
tested on the M1 Pro with its default Apple Clang 21.0.0. The previous
kit needed an explicit SDK selection during packaging. The versioned
kit selected Xcode automatically. Linux used Ubuntu 24.04 and Clang
18.1.3 for both packaging and testing.

| Median time, previous → new | Pairs | Linux | M1 Pro |
| --- | ---: | ---: | ---: |
| Build including runtime compilation | 12 | [739.50 → 542.65 ms](dev/linux-release-cold.csv) | [742.45 → 675.46 ms](dev/m1pro-release-cold.csv) |
| Build with bundled runtime | 12 | [377.56 → 361.50 ms](dev/linux-release-hot.csv) | [652.98 → 640.09 ms](dev/m1pro-release-hot.csv) |
| Check | 6 | [29.26 → 22.11 ms](dev/linux-release-run.csv) | [43.50 → 31.70 ms](dev/m1pro-release-run.csv) |
| Run 512 iterations | 24 | [34.07 → 33.99 ms](dev/linux-release-run.csv) | [48.90 → 48.94 ms](dev/m1pro-release-run.csv) |

The self-hosted driver now defines `KERN_RELEASE` like the Go driver.
This removes debug-only identity tags and allocation bookkeeping from
release programs, including the compiler itself. The separate C runtime
job uses `-Os` to reduce expansion of repeated helpers. Application LLVM
still uses `-O2`. We measured both changes together.

On Linux we also ran [12 pairs of four runtime workloads](dev/linux-release-workloads.csv).
Vector time changed by less than 0.1%. The buffer pool took 0.6% longer
and the thread pool took 1.2% longer. In a [72-pair repeat](dev/linux-release-repeat.csv)
the thread pool changed from 16.31 to 16.29 ms and the lock-protected
map from 50.08 to 49.53 ms. Every run matched the [expected checksum](../../bench/CHECKSUMS.md).

For each build pair we alternated order, used new output paths and
empty user caches, and checked output after timing. We discarded one
warmup pair. The bundled case wrote no runtime objects. For the source
case we removed only `dist/bootstrap/kern-runtime-release.obj` from
private copies of both kits and required one new runtime entry per
build. This isolates the cost of a miss on the same toolchain.
All 12 source pairs on each host improved. Only the bundled Linux
builds consistently finished under 400 ms.

To repeat, set `BEFORE` and `AFTER` to the two extracted `bin/kern`
paths and [generate the workload](#reproduce). Use `--both-installed`
for intact kits and `--both-source` for the private copies.

```sh
unset KERN_ROOT KERN_FRONT KERN_FRONT_SHA256 KERN_NO_RUNTIME_CACHE
python3 bench/dev/runtime_reuse.py "$work/generated/kern/stress.kern" \
  --reference "$BEFORE" --selfhost "$AFTER" --both-source
```

## Kits on independently provisioned machines

On 31 December 2026 we transferred native development kits from
`5002781` and verified the archives before extraction. No recipient
rebuilt the compiler. The first and repeat columns show individual
builds sharing an initially empty cache. The last two columns show
medians from 12 alternating pairs with a **new empty cache every time**.
The refresh runs `scripts/selfhost-rebuild.sh --runtime-only` once
outside the timer. Each row links to its raw measurements in nanoseconds.

| Kit producer → recipient | Bundled runtime | First | Repeat | As shipped | After refresh |
| --- | --- | ---: | ---: | ---: | ---: |
| [Debian 13 → Ubuntu 24.04](dev/linux-kit-debian.csv) | Miss | 750 ms | 372 ms | 729 ms | 375 ms |
| [Ubuntu 24.04 → same box](dev/linux-kit-ubuntu.csv) | Hit | 375 ms | 378 ms | 373 ms | 373 ms |
| [M4 Pro, Homebrew LLVM → M1 Pro](dev/m1pro-kit-brew.csv) | Miss | 788 ms | 703 ms | 754 ms | 659 ms |
| [M4 Pro, Command Line Tools SDK → M1 Pro](dev/m1pro-kit-apple.csv) | Miss | 966 ms | 679 ms | 757 ms | 657 ms |
| [M4 Pro, Xcode SDK → M1 Pro](dev/m1pro-kit-xcode.csv) | Hit | 661 ms | 688 ms | 648 ms | 662 ms |

The Ryzen 7 9800X3D ran Ubuntu with Clang 18.1.3. Debian used Clang
19.1.7 in an isolated x86-64 container on the M4 Pro. The reverse
[Ubuntu → Debian](dev/debian-translated-kit-ubuntu.csv) check missed
as expected and the [Debian control](dev/debian-translated-kit-debian.csv)
hit. Both passed under translation. We exclude those two-pair checks
from the native timings.

Both Macs ran macOS 27.2.1. The M1 Pro used Apple Clang 21.0.0 with
Xcode's SDK. The original M4 kit used Homebrew Clang 23.1.8. Switching
the producer to the exact same Apple Clang binaries still produced a
different Clang job and different preprocessed source because the M4
selected the Command Line Tools SDK. Packaging on the M4 with
`SDKROOT=/Applications/Xcode.app/Contents/Developer/Platforms/MacOSX.platform/Developer/SDKs/MacOSX.sdk`
matched the M1's defaults and yielded 12 hits in 12 fresh caches. On
the M4, changing only `SDKROOT` for that same archive produced a
[hit with Xcode](dev/m4pro-kit-sdk-xcode.csv) and a
[miss with Command Line Tools](dev/m4pro-kit-sdk-clt.csv).

All four example tests passed for each kit on its target machine.
Xcode warned about filesystem events and cache directories in the M1
sandbox. Repeating the mismatched SDK test outside the sandbox still
gave a miss. These cases establish compatibility for the configurations
tested. They cannot estimate a population-wide hit rate.

For persistent caches, ordinary builds handle a mismatch automatically.
The one-time refresh cost 571 ms on the Linux box and 743–761 ms on
the M1 Pro. It helps when successive builds start with empty caches.

### Repeating a transfer

Use the [generated stress source](#reproduce) and a verified, freshly
extracted kit with a bundled runtime. Copy the source and the two
benchmark scripts to the receiver. Only Python 3 and the native build
tools are needed there. Add `--expect hit` or `--expect miss` to turn
a known combination into a regression check.

```sh
python3 -B bench/dev/kit_transfer.py "$KIT" "$work/generated/kern/stress.kern" > transfer.csv
```

The [driver](../../bench/dev/kit_transfer.py) works in a private copy.
It checks the pinned seed, runs each executable outside the timer and
requires the expected checksum and byte-identical executables within
each run. A control build with the bundled object removed must populate
the cache. Its filename supplies the recipient's key for checking the
bundled and refreshed objects independently of their build times.

## First release build from an extracted kit

On 31 December 2026 we tested development kits built from `5002781`.
They include the release runtime checked during packaging. Moving the kit
no longer changes the runtime key just because Clang recorded the original
directory in line markers. The Clang job, tool metadata, preprocessed
sources and object checksum still have to match. Each kit was extracted
on its build host at a new path. See the [transfer tests](#kits-on-independently-provisioned-machines)
for the effect of different tools and SDKs.

| Median release build, 12 pairs each | Linux, Clang 18.1.3 | M4 Pro, Clang 23.1.8 |
| --- | ---: | ---: |
| Previous kit → extracted kit | [733.07 → 374.47 ms](dev/linux-relocated-kit.csv) | [583.26 → 450.14 ms](dev/m4pro-relocated-kit.csv) |
| Local rebuild → extracted kit | [382.58 → 376.33 ms](dev/linux-relocated-local.csv) | [662.07 → 674.90 ms](dev/m4pro-relocated-local.csv) |
| Changed driver, previous kit → refreshed runtime | [735.01 → 376.70 ms](dev/linux-relocated-driver.csv) | [577.98 → 474.76 ms](dev/m4pro-relocated-driver.csv) |

The first two comparisons required no setup after extraction. All 24
Linux kit builds finished in 371–393 ms. The Mac varied considerably
between series and stayed above 400 ms. Compare the two medians within
each cell. Every executable returned the
expected checksum. With the same `--std` path for embedded diagnostics,
the local and kit builds produced identical binaries on each host.

For the third comparison a forwarding wrapper changed the Clang driver
path while keeping the compiler version fixed. We observed one runtime
compilation on the first build. Running
`scripts/selfhost-rebuild.sh --runtime-only` once in the writable kit
took 0.57 s on Linux and 0.63 s on macOS, outside the build timings.
The next empty-cache build skipped C compilation and produced the same
executable. The compiler stayed untouched. Ordinary users with a
persistent cache can just let Kern compile and cache the runtime once.

We used the previous development kit and local rebuild from `0807f29`.
Each series alternated order, discarded one warmup pair and used fresh
processes, output paths and user caches. The benchmark checks output
outside the timer and counts runtime objects written by each build.
To repeat the direct comparison, generate the input [below](#reproduce)
and set `KIT` to the extracted kit directory and `LOCAL` to the locally
rebuilt compiler. For the previous kit comparison use its `bin/kern` as
the reference and replace `--both-installed` with `--installed`.

```sh
unset KERN_ROOT KERN_FRONT KERN_FRONT_SHA256
python3 bench/dev/runtime_reuse.py "$work/generated/kern/stress.kern" \
  --reference "$LOCAL" --selfhost "$KIT/bin/kern" --both-installed
```

## First release build after a local compiler rebuild

On 31 December 2026 we compared `c1a3fe6` with `0807f29`.
The [rebuild script](../../scripts/selfhost-rebuild.sh) saves the runtime
object from the example it compiles and executes before publishing the
compiler. Ordinary release builds can use it after checking the Clang
job, preprocessed source and object checksum. A mismatch falls back to
source compilation. At that revision the compiler kit omitted the
runtime object when packaged for distribution.

| Median time | Pairs | Linux, Clang 18.1.3 | M4 Pro, Clang 23.1.8 |
| --- | ---: | ---: | ---: |
| Empty cache, stress | 12 | [730.89 → 377.39 ms](dev/linux-installed-cold.csv) | [625.97 → 493.37 ms](dev/m4pro-installed-cold.csv) |
| Empty cache, repeat | 12 | [731.66 → 377.33 ms](dev/linux-installed-repeat.csv) | [652.37 → 519.19 ms](dev/m4pro-installed-repeat.csv) |
| Empty cache, sum example | 6 | [562.98 → 44.53 ms](dev/linux-installed-matrix.csv) | [462.49 → 170.07 ms](dev/m4pro-installed-matrix.csv) |
| Run 512 iterations | 24 | [33.86 → 33.86 ms](dev/linux-installed-runtime.csv) | [35.98 → 35.90 ms](dev/m4pro-installed-runtime.csv) |

Across both 12-pair series, Linux release builds took 373.2–391.7 ms
with the installed runtime. The Mac remained above 400 ms. On each
host the reference and new compilers produced byte-identical executables
in the stress and runtime controls.

Each stress pair used fresh processes, output paths and absolute
`XDG_CACHE_HOME` paths. We discarded one warmup pair, alternated launch
order and verified every program's output outside the timer. The reference
stored one new runtime object per build. The new compiler left each
runtime directory empty. Neither stored application objects. The sum
example used the [six-order comparison](#automatic-runtime-reuse).

To repeat the stress measurement, set `BEFORE` to a saved compiler from
`c1a3fe6`, generate the input as [below](#reproduce) and run the following
from the checkout root. Rebuild time is outside the measurement.

```sh
KERN_FRONT="$BEFORE" scripts/selfhost-rebuild.sh --trim-paths
KERN_ROOT="$PWD" python3 bench/dev/runtime_reuse.py \
  "$work/generated/kern/stress.kern" --reference "$BEFORE" \
  --selfhost "$PWD/dist/bootstrap/kern-self" --installed
```

## Unrolling short fixed-array loops

On 31 December 2026 we tested three self-hosted compilers on identical
source. The columns below correspond to the original compiler
(`65ee0a6`), the compiler with limited inlining (`f32d095`), and the
compiler with both changes (`568c8c8`). All use Clang `-O2`.

| Host and task | Original | Limited inlining | With loop hint |
| --- | ---: | ---: | ---: |
| [Linux release build](dev/linux-unroll-release.csv) | 604.59 ms | 387.39 ms | 376.91 ms |
| [Linux runtime](dev/linux-unroll-runtime.csv) | 34.05 ms | 35.12 ms | 33.80 ms |
| [M4 Pro release build](dev/m4pro-unroll-release.csv) | 564.45 ms | 502.78 ms | 479.55 ms |
| [M4 Pro runtime](dev/m4pro-unroll-runtime.csv) | 36.01 ms | 36.61 ms | 35.06 ms |

The new executable ran faster than the limited-inlining version in
all 30 rounds on each host. The median runtime fell 3.8% on Linux and
4.2% on the Mac. The Linux executable grew from 690,472 to 710,952
bytes. The Mac executable stayed at 621,112 bytes. Rebuilding the same
updated compiler source with the last two compilers produced identical
native binaries within each host using `--opt=release --trim-paths`.

The [loop recognizer](../../selfhost/ir/llvm_loop.kern) asks LLVM to
unroll by four in small integer-returning functions with a single
straight-line loop, fixed-array indexing and two or three direct calls.
It looks for a zero-based range of 8 to 32 iterations divisible by four.
The parallel build keeps these bodies in their owning compilation unit
so that LLVM only has to optimize them once. The hint leaves the checks
and the order of operations in Kern IR unchanged.

We used the [paired driver's](../../bench/dev/compile_drivers.py)
`measure`, `runtime_programs` and `execute` functions with three
compilers. After one warmup round we cycled through all six launch
orders twice for builds and five times for runtime. Each build started
a fresh process and used a new output path without an application
object cache. The C runtime was cached throughout. The driver checked
every checksum. The tables report medians on Linux with Clang 18.1.3
and macOS with Clang 23.1.8. Compare within this series because host
load varied between experiments.

## Limiting repeated arithmetic inlining

On 31 December 2026 we compared `65ee0a6` and `1f15c48`. Both
use Clang `-O2`. Each build starts a fresh compiler process with a new
output path and no application object cache. The first two rows reuse
the cached C runtime. The third gives each invocation an empty
`XDG_CACHE_HOME` so that it must also build the runtime.

| Median time in ms | Pairs | Linux, Clang 18.1.3 | M4 Pro, Clang 23.1.8 |
| --- | ---: | ---: | ---: |
| Stress release | 12 | [609.00 → 383.51](dev/linux-fanout-release.csv) | [659.98 → 571.18](dev/m4pro-fanout-release.csv) |
| Stress release, separate run | 6 | [607.89 → 391.00](dev/linux-fanout-paired.csv) | [648.98 → 580.01](dev/m4pro-fanout-paired.csv) |
| Stress release, empty runtime cache | 4 | [874.73 → 730.10](dev/linux-fanout-cold.csv) | [897.77 → 797.06](dev/m4pro-fanout-cold.csv) |
| Run the 512-iteration program | 24 | [33.89 → 35.08](dev/linux-fanout-paired.csv) | [36.40 → 37.06](dev/m4pro-fanout-paired.csv) |
| Build the compiler | 6 | [2,091.53 → 2,088.90](dev/linux-fanout-self-build.csv) | [2,198.58 → 2,163.07](dev/m4pro-fanout-self-build.csv) |

The main Linux series cut build time by **37%**. The tradeoff is
measurable. The 512-iteration executable took **3.5% longer on Linux**
and **1.8% longer on the Mac**. It ran slower in every Linux pair.
Rebuilding the compiler itself showed little change.

The [inlining policy](../../selfhost/ir/inline.kern) counts direct
calls after Kern inlining and before LLVM partitions import any bodies.
It targets single-block integer helpers with at least eight arithmetic
or bitwise operations and 1,024 live call sites. In functions with
six or more calls to such helpers, Kern keeps those calls out of line
and also limits further expansion of functions that call them repeatedly.
ARM64 keeps more small helpers eligible because retaining those calls
slowed the Mac runtime control. The import planner and the LLVM emitter
use the same decision. This policy only applies to automatic parallel
release builds.

We discarded a warmup pair and alternated order in each series.
The [paired driver](#reproduce) runs every program and checks its
checksum outside the build timer. The 12-pair and empty-cache runs use
the same `measure` function for release builds only. Each compiler
rebuild used `--opt=release --trim-paths` on the same updated sources.
We checked that every resulting compiler emitted identical trimmed
release LLVM for those sources.

## Cross-unit LLVM declarations

On 31 December 2026 we compared `ba265cb` and `910c7e6` on the same
updated source. The [planner](../../selfhost/ir/units.kern) records
references once after choosing imported bodies. Previously every unit
received every other function's signature. Changing a signature could
therefore invalidate objects that never used that function.

### Editing a return type

The [signature benchmark](../../bench/dev/signature.py) opens a new
`kern dev --stdio` session for each sample. It runs the program once,
changes a helper's return type and literal suffix from `u32` to `u16`,
then times the next `run` request through receipt of the reply. Both
runs must print `42`. The two signatures have equal source lengths,
so line offsets stay fixed. The program has 512 unused functions to
exercise the eight-unit cache. This isolates signature invalidation.

| Host | Median before | Median after | Time saved | Object hits |
| --- | ---: | ---: | ---: | ---: |
| [Linux Ryzen 7 9800X3D](dev/linux-decls-signature.csv) | 81.87 ms | 30.45 ms | 62.8% | 0 → 6 |
| [macOS M4 Pro](dev/m4pro-decls-signature.csv) | 401.19 ms | 187.18 ms | 53.3% | 0 → 6 |

Only the caller and callee units rebuilt. The new compiler won all
12 pairs on each host after one warmup pair, alternating order.
Edits to shared layouts, locations or widely used functions may
invalidate more units. To repeat, set the two absolute compiler paths
and run from the checkout root.

```sh
KERN_ROOT="$PWD" python3 bench/dev/signature.py "$BEFORE" "$AFTER"
```

### Size and clean builds

We captured the LLVM files passed to Clang for clean release builds.
The table counts `declare hidden` signatures for `@f.N`, excluding
definitions and imported bodies. No unreferenced `@f.N` declarations
remained in either workload. The fixed runtime and intrinsic prelude
still includes declarations shared across units.

| Host | Workload | Function declarations | Total LLVM bytes |
| --- | --- | ---: | ---: |
| [Linux, 16 units](dev/linux-decls-declarations.csv) | Compiler | 22,708 → 2,847 | 27,561,096 → 26,041,154 |
| Clang 18.1.3 | Stress | 3,615 → 736 | 6,656,451 → 6,447,065 |
| [Mac, 14 units](dev/m4pro-decls-declarations.csv) | Compiler | 19,434 → 2,690 | 26,636,820 → 25,326,110 |
| Clang 23.1.8 | Stress | 3,102 → 671 | 6,488,769 → 6,309,389 |

Clean build results were mixed. The Mac compiler rebuild took 2.6%
longer. Median milliseconds
below follow the [paired build and runtime procedures](#untraced-build-and-runtime-checks).

| Task | Pairs | Linux before → after | Mac before → after |
| --- | ---: | ---: | ---: |
| Build Kern | 6 | [2,102 → 2,091](dev/linux-decls-self-build.csv) | [1,860 → 1,908](dev/m4pro-decls-self-build.csv) |
| Stress release | 6 | [614 → 609](dev/linux-decls-paired.csv) | [736 → 791](dev/m4pro-decls-paired.csv) |
| Stress release repeat | 12 | [613 → 612](dev/linux-decls-release.csv) | [647 → 654](dev/m4pro-decls-release.csv) |
| Run 512 stress iterations | 24 | 33.98 → 34.02 | 38.65 → 38.91 |
| Rebuilt compiler checks itself | 12 | [151.75 → 151.75](dev/linux-decls-compiler-runtime.csv) | [127.55 → 127.35](dev/m4pro-decls-compiler-runtime.csv) |
| Rebuilt compiler emits LLVM | 12 | 417.01 → 416.98 | 391.75 → 392.25 |

In six additional pairs a Clang wrapper recorded the monotonic time
when the first program object job started. This includes parsing,
checking, LLVM emission and process launch. On [Linux](dev/linux-decls-stages.csv)
the median moved from 404 to 410 ms for Kern and 77 to 74 ms for
stress. On [Mac](dev/m4pro-decls-stages.csv) it moved from 434 to
419 ms for Kern and 85 to 83 ms for stress.

## Limiting imported function copies

On 31 December 2026 we compared the compiler at `32a60f3` with the
new [import planner](../../selfhost/ir/units.kern). Both compiled
the same updated source. For parallel release builds the planner
imports an eligible helper up to 32 IR steps at the first direct call.
Larger helpers need two eligible calls in the same unit or one in a
loop. Calls marked `noinline` never request a copy. The owning unit
still emits the function. Debug, explicit object cache and single-unit
builds keep their previous policies.

### How much work did we avoid?

| Host | Workload | Imported bodies | Copies without an inline remark | Clang work on imports |
| --- | --- | ---: | ---: | ---: |
| [Linux](dev/linux-imports-copies.csv) | Compiler | 3,148 → 2,626 | 1,137 → 758 | [2,957 → 1,958 ms](dev/linux-imports-self.csv) |
| Ryzen 7 9800X3D | Stress | 1,501 → 885 | 597 → 33 | — |
| [Mac](dev/m4pro-imports-copies.csv) | Compiler | 2,997 → 2,511 | 1,052 → 706 | [1,729 → 1,210 ms](dev/m4pro-imports-self.csv) |
| M4 Pro | Stress | 1,325 → 798 | 533 → 50 | — |

For each unit we matched `available_externally` definitions against
Clang's `-Rpass=inline` remarks for that unit. A body counts once even
when inlined at several sites. A missing remark does not rule out
other optimizations. For the compiler we also ran the
[function profiler](#reproduce-the-profile) with `--reference` and
`--rounds 3`. The last column shows the median sum of `import_work_us`
across parallel jobs. The sum fell **34% on Linux** and **30% on Mac**.

### Untraced build and runtime checks

Median milliseconds after one warmup, with alternating launch order,
fresh application objects and a warm runtime cache. We used Clang
18.1.3 on Linux and 23.1.8 on Mac. Both hosts passed the same
[stress checksums](#reproduce).

| Task | Pairs | Linux before → after | Mac before → after |
| --- | ---: | ---: | ---: |
| Build Kern | 6 | [2,186 → 2,094](dev/linux-imports-self-build.csv) | [2,698 → 2,606](dev/m4pro-imports-self-build.csv) |
| Stress release | 6 | [704 → 608](dev/linux-imports-paired.csv) | [885 → 1,046](dev/m4pro-imports-paired.csv) |
| Stress release repeat | 12 | [705 → 610](dev/linux-imports-release.csv) | [765 → 758](dev/m4pro-imports-release.csv) |
| Run 512 stress iterations | 24 | 34.04 → 33.93 | 38.31 → 38.50 |
| Rebuilt compiler checks itself | 12 | [154.1 → 154.5](dev/linux-imports-compiler-runtime.csv) | [131.4 → 132.5](dev/m4pro-imports-compiler-runtime.csv) |
| Rebuilt compiler emits LLVM | 12 | 388.2 → 390.9 | 397.8 → 395.6 |

The Linux compiler rebuild improved in all six pairs and the Linux
stress release improved in all 18. Mac stress timings varied widely.
The first six pairs showed an 18% slowdown and the repeat showed a
1% improvement. We cannot establish a Mac stress speedup. The first
series also showed a 6% slower Mac debug build.

For each compiler pair we timed `build --opt=release --trim-paths` on
`selfhost/main.kern`. Every resulting executable emitted identical
trimmed release LLVM for that source on its host. We timed the last
pair running `check` and `emit-llvm --release --trim-paths` on the
same source, capturing and comparing stdout. Linux LLVM emission took
0.7% longer, with a slowdown in ten of twelve pairs.

## Profiling the compiler by function

On 31 December 2026 we profiled the self-hosted compiler at `5239a91`
building `selfhost/main.kern` in release mode. The same Kern and standard
library sources ran on Linux (Ryzen 7 9800X3D, Clang 18.1.3, 16 units)
and macOS (M4 Pro, Clang 23.1.8, 14 units). We discarded one warmup and
recorded five builds per host.

**Parsing command-line flags cost the most on both hosts.** The
[flag parser](../../selfhost/resolve/driver.kern#L69) has a long
chain of branches. Machine code generation accounted for 111 ms on
Linux, including 36 ms in greedy register allocation. On the Mac those
figures were 127 and 66 ms. The [runtime dependency analysis](../../selfhost/ir/availability.kern#L118)
had the highest Linux instruction combining cost at 21 ms.

These are median milliseconds of attributed Clang work. Different
functions compile concurrently. Each column has its own median.

| Function | Linux optimization | Linux code generation | [Linux total](dev/linux-self-functions.csv) | [Mac total](dev/m4pro-self-functions.csv) |
| --- | ---: | ---: | ---: | ---: |
| `resolve.parse_flags` | 75.8 | 111.3 | 187.1 | 187.4 |
| `Program.runtime_uses` | 101.8 | 77.1 | 178.0 | 116.2 |
| `resolve.Run` | 84.3 | 87.8 | 171.7 | 128.3 |
| `Typing.emit_call` | 45.9 | 92.0 | 137.8 | 95.2 |
| `resolve.generate_into` | 53.1 | 68.7 | 121.7 | 82.5 |

### Which work delays the build?

The flag parser's unit never had the longest Clang duration in these
ten builds. On [Linux](dev/linux-self-function-units.csv), unit 0 took
longest three times, led by [DevSession.execute](../../selfhost/resolve/dev_tests.kern#L52).
Units 10 and 13 took longest once each, led by
[resolve.generate_into](../../selfhost/resolve/lower.kern#L58) and
[resolve.compile](../../selfhost/resolve/run.kern#L212) respectively.
On the [Mac](dev/m4pro-self-function-units.csv), unit 13 took longest
three times, led by `Program.runtime_uses`. Unit assignments vary by
host. Durations exclude queueing and the final link.

Across the 16 Linux jobs, Clang processed 3,109 imported function bodies
per build. The median share of attributed work spent on imported
copies was **14.6% on Linux** and **12.2% on Mac**. This motivated the
[import experiment](#limiting-imported-function-copies) above.

### Reproduce the profile

From the repository root, use a self-hosted compiler built from the
revision under test and leave `KERN_CODEGEN_JOBS` unset.

```sh
KERN_ROOT="$PWD" python3 bench/dev/llvm_units.py selfhost/main.kern \
  --selfhost "$PWD/dist/bootstrap/kern-self" --rounds 5 \
  --functions functions.csv > units.csv
```

The [profiler](../../selfhost/PLAN.md#parallel-native-builds)
requests full Clang traces. Tracing adds overhead, so use these numbers
for attribution and time clean builds separately. The function files
include 1,681 `@f.N` definitions per host, of which 1,492 have a source
location. Unit counts also include two generated `@ref.N` wrappers.
Earlier reports counted three definition strings and one import string
inside the compiler's own LLVM emitter. The profiler now counts only
definitions at the start of a line. Earlier timings remain valid.

## LLVM inlining and vectorization

On 31 December 2026 we compared `c8f492d` with `dc5def8` on the same
source tree. The stress release build finished sooner in all six pairs
on each host. The M4 Pro is still 169 ms above the 500 ms target.
The compiler itself showed no build speedup.

The [LLVM emitter](../../selfhost/ir/inline.kern) leaves some calls
out of line in large functions. It targets an integer helper repeated
across many arms of one match and calls returning different small
integer records across many blocks. These patterns create a lot of
work for LLVM's instruction combiner and its straight-line vectorizer
(SLP). The rules leave other callers eligible for inlining. Both SLP
and loop vectorization remain enabled.

### Build and runtime tradeoffs

Median milliseconds using the [paired procedure](#reproduce) with a
warm runtime cache, fresh application objects and tracing off. The
compiler rebuild follows the [same four-pair procedure](#end-to-end-measurements)
used for the scheduler comparison. Both drivers emitted identical
trimmed LLVM for the compiler source on each host.

| Host | Task | Before | After | Change in time |
| --- | --- | ---: | ---: | ---: |
| [Linux Ryzen 7 9800X3D](dev/linux-inline-paired.csv) | Stress release | 811.2 | 700.0 | −13.7% |
| Clang 18.1.3 | Execute 512 iterations | 33.71 | 34.00 | +0.9% |
| | Stress debug | 165.3 | 173.8 | +5.2% |
| | [Build Kern itself](dev/linux-inline-self-build.csv) | 2,180.5 | 2,182.5 | +0.1% |
| [macOS M4 Pro](dev/m4pro-inline-paired.csv) | Stress release | 751.3 | 669.0 | −11.0% |
| Clang 23.1.8 | Execute 512 iterations | 36.94 | 37.16 | +0.6% |
| | Stress debug | 229.8 | 231.6 | +0.8% |
| | [Build Kern itself](dev/m4pro-inline-self-build.csv) | 1,882.0 | 1,932.6 | +2.7% |

The runtime cost is small but consistent on Linux. The new executable
took longer in 23 of 24 pairs there. Stress release binaries shrank
from 1,046,856 to 952,648 bytes on Linux and 753,240 to 720,216 on Mac.
Debug LLVM was byte-identical. Repeating debug builds for 20 alternating
pairs after warmup gave [169.1 → 172.8 ms on Linux](dev/linux-inline-debug-repeat.csv)
and [244.0 → 242.4 ms on Mac](dev/m4pro-inline-debug-repeat.csv).
The possible Linux debug regression remains unexplained.

For a vectorization control, both drivers emitted identical release
LLVM for [the vector benchmark](../../bench/kern/vector/vector.kern)
on each host. Clang at `-O2` retained packed integer additions.
We alternated 16 pairs after warmup, checking 20 million pushes and
`checksum=599999970000000` every time. Median internal timings were
[44.81 → 43.34 ms on Linux](dev/linux-inline-vector.csv) and
[31.29 → 31.10 ms on Mac](dev/m4pro-inline-vector.csv).
Identical input to Clang gives us no reason to claim a vector speedup.

### Time inside LLVM

The [per-unit profiler](#individual-clang-jobs) now includes
`InlinerPass`, `InstCombinePass` and `LoopVectorizePass`. Each pass
column shows the median of the sum across simultaneous Clang jobs
over five builds, in milliseconds. Passes can nest. Only the last
column measures an individual job's elapsed time.

| Stress build | Inliner | Instruction combining | SLP | Loop vectorization | Slowest Clang job |
| --- | ---: | ---: | ---: | ---: | ---: |
| [Linux](dev/linux-inline-stress.csv) | 259 → 218 | 2,415 → 1,812 | 938 → 664 | 4.3 → 4.2 | 707 → 590 |
| [Mac](dev/m4pro-inline-stress.csv) | 171 → 145 | 994 → 747 | 2,275 → 1,639 | 2.7 → 2.4 | 565 → 459 |

The biggest savings came after inlining. The [Linux compiler traces](dev/linux-inline-self.csv)
and [Mac compiler traces](dev/m4pro-inline-self.csv) show much less SLP
work to begin with. The next experiment should target the compiler's
own slowest functions before expanding these rules.

## Balancing LLVM units

On 31 December 2026 we compared `95e0604` with `f09aca5` on the same
source tree. The [scheduler](../../selfhost/ir/units.kern) reserves the
entry point and C bridges first. It assigns remaining functions in
descending order of estimated work. Counting instructions alone missed
the cost of optimizing many short inlined calls with large return values.
Release estimates now include basic blocks, a bounded fraction of each
eligible callee and a capped allowance for large aggregate results.
The explicit application cache keeps its stable function-ID layout.

### End-to-end measurements

Median milliseconds with a warm C runtime cache, fresh application
builds and tracing disabled. The 20,304-line stress release build
improved in all six pairs on both hosts. Debug builds and compiler
rebuilds showed no speedup. The M4 Pro still exceeds the 500 ms target.

| Host | Task | Before | Balanced | Change in time |
| --- | --- | ---: | ---: | ---: |
| [Linux Ryzen 7 9800X3D](dev/linux-unit-paired.csv) | Stress debug | 168.3 | 169.4 | +0.6% |
| Clang 18.1.3 | Stress release | 874.7 | 814.5 | −6.9% |
| | Execute 512 iterations | 34.00 | 33.92 | −0.2% |
| | [Build Kern itself](dev/linux-unit-self-build.csv) | 2,166.8 | 2,175.6 | +0.4% |
| [macOS M4 Pro](dev/m4pro-unit-paired.csv) | Stress debug | 262.3 | 268.2 | +2.2% |
| Clang 23.1.8 | Stress release | 1,014.0 | 852.8 | −15.9% |
| | Execute 512 iterations | 38.29 | 38.38 | +0.3% |
| | [Build Kern itself](dev/m4pro-unit-self-build.csv) | 1,584.0 | 1,613.0 | +1.8% |

Use the [paired driver](#reproduce) with the two revisions above for
the stress program and runtime control. For the compiler we timed
`build --opt=release --trim-paths -o OUT selfhost/main.kern`, alternating
launch order over four pairs after one warmup pair. Outside the timer
each resulting compiler emitted identical trimmed release LLVM for the
compiler source on its host. Compare within each series because machine
load differed between experiments.

### Individual Clang jobs

The [profiler](../../bench/dev/llvm_units.py) wraps Clang only for LLVM
objects, capturing `-ftime-trace` data for each unit. The table shows
medians across five stress builds and three compiler builds per driver,
after a warmup. The gap is the slowest minus fastest Clang duration in
each build. A smaller gap can still leave the slowest job unchanged.
In particular, the Linux compiler rebuild distributed work more evenly
without finishing sooner.

| Host and workload | Units | Slowest before → after | Gap before → after |
| --- | ---: | ---: | ---: |
| [Linux stress](dev/linux-unit-stress.csv) | 16 | 767 → 698 ms | 413 → 83 ms |
| [Linux compiler](dev/linux-unit-self.csv) | 16 | 1,728 → 1,756 ms | 596 → 279 ms |
| [Mac stress](dev/m4pro-unit-stress.csv) | 14 | 758 → 563 ms | 294 → 143 ms |
| [Mac compiler](dev/m4pro-unit-self.csv) | 14 | 1,307 → 1,433 ms | 351 → 365 ms |

Set `BEFORE` and `AFTER` to absolute compiler paths and generate the
stress input as [below](#reproduce). Leave `KERN_CODEGEN_JOBS` unset
to use the host default.

```sh
export KERN_ROOT="$PWD"
python3 bench/dev/llvm_units.py "$work/generated/kern/stress.kern" \
  --reference "$BEFORE" --selfhost "$AFTER" --rounds 5 \
  --expect checksum=12749891652333117353 > "$work/stress-units.csv"
python3 bench/dev/llvm_units.py selfhost/main.kern \
  --reference "$BEFORE" --selfhost "$AFTER" --rounds 3 > "$work/compiler-units.csv"
```

The source can also be a project directory. The profiler runs the build
and optional output check there. To profile krg from the repository root,
use the following command.

```sh
KERN_ROOT="$PWD" python3 -B bench/dev/llvm_units.py tools/krg \
  --selfhost "$AFTER" --functions "$work/krg-functions.csv" > "$work/krg-units.csv"
```

On Apple silicon with Homebrew Clang 23, add `--slp-phi-budget 128`
to reproduce the current self-hosted driver's uncached split release
settings. The wrapper hides Clang's canonical path, so the driver skips
that option during profiling. The explicit budget applies to both drivers'
LLVM object jobs. Omit it to measure the toolchain defaults, including
when reproducing older builds or using other toolchains. Compare runs
with different settings separately.

The current definitions column counts numbered Kern bodies with hidden
or internal linkage. Older reports missed internal bodies and counted
hidden glue. Unit durations include all Clang work in either version.

## Automatic runtime reuse

On 31 December 2026 we compared `a91b7b4` with `e74543d` on the
[sum example](../../examples/selfhost_ir/main.kern) and the 20,304-line
stress program. Each invocation compiled the application from source
and linked a new executable. Only the runtime cache state varied
between the two new configurations.

The table gives median wall time in milliseconds across six rounds.
**Cold** starts each build with an empty runtime cache. **Warm** starts
with the C runtime object from a previous build with the same flags.
The last column compares warm builds with the previous compiler.

| Host | Program | Mode | Before | Cold | Warm | Warm change |
| --- | --- | --- | ---: | ---: | ---: | ---: |
| [Linux Ryzen 7 9800X3D](dev/linux-runtime-reuse.csv) | Sum | Debug | 91.8 | 102.3 | 42.4 | −53.8% |
| Clang 18.1.3 | Sum | Release | 548.8 | 560.5 | 46.1 | −91.6% |
| | Stress | Debug | 184.2 | 185.1 | 166.1 | −9.8% |
| | Stress | Release | 938.3 | 911.3 | 864.1 | −7.9% |
| [macOS M4 Pro](dev/m4pro-runtime-reuse.csv) | Sum | Debug | 211.8 | 250.7 | 173.1 | −18.3% |
| Clang 23.1.8 | Sum | Release | 432.8 | 495.2 | 173.7 | −59.9% |
| | Stress | Debug | 232.9 | 267.6 | 213.2 | −8.4% |
| | Stress | Release | 833.9 | 876.1 | 850.9 | +2.0% |

The small example benefits most because Clang previously spent much
of the build compiling the runtime. A cold build pays for validation
and storage. On the larger program, runtime compilation already overlaps
LLVM work. The warm Mac release build won only two of six rounds.
The other seven warm configurations won all six rounds each. Compare
within a series because host load changed between experiments.

The [driver](../../bench/dev/runtime_reuse.py) runs all six orderings
of the three configurations. It primes the warm cache separately,
checks each program's output outside the timer and verifies that only
the runtime has a cached object. The [regressions](../../tests/selfhost_cache_test.go)
count Clang compilations and exercise header edits, toolchain changes,
damaged entries and sharing across projects.

To reproduce, set `BEFORE` and `AFTER` to the absolute paths of the two
self-hosted compilers and generate the stress input as [below](#reproduce).

```sh
KERN_ROOT="$PWD" python3 bench/dev/runtime_reuse.py \
  "$work/generated/kern/stress.kern" --reference "$BEFORE" \
  --selfhost "$AFTER" > "$work/runtime-reuse.csv"
```

## Parallel code generation

On 31 December 2026 we compared the self-hosted compiler at `fe58a20`
with [parallel native builds](../../selfhost/PLAN.md#parallel-native-builds)
at `767a7ae` on the same 20,304-line program. Neither compiler used
an object cache.
The table gives median wall time in milliseconds, including the link
for both build modes. Each build mode improved in all six pairs on
each host. The M4 Pro remains above our 500 ms release target.

| Host | Task | Before | Parallel | Change in time |
| --- | --- | ---: | ---: | ---: |
| [Ryzen 7 9800X3D](dev/linux-parallel-codegen.csv) | Check | 29.41 | 31.11 | +5.8% |
| Linux x86-64, Clang 18.1.3 | Debug build | 558.73 | 184.38 | −67.0% |
| | Release build | 6,358.55 | 897.10 | −85.9% |
| | Execute 512 iterations | 33.39 | 33.63 | +0.7% |
| [M4 Pro](dev/m4pro-parallel-codegen.csv) | Check | 40.67 | 39.62 | −2.6% |
| macOS arm64, Clang 23.1.8 | Debug build | 567.17 | 319.58 | −43.7% |
| | Release build | 5,469.76 | 1,263.25 | −76.9% |
| | Execute 512 iterations | 36.15 | 36.00 | −0.4% |

The [partitioner](../../selfhost/ir/units.kern) balances work by IR
instruction count. It exposes eligible helper bodies of up to 256
instructions to LLVM in their direct callers' units using
`available_externally`. The linker still sees only one definition.
This matters for execution speed. An early split without enough
helper bodies slowed the Linux runtime control by about 28%.
The final Linux executable still took longer in 20 of 24 runtime
pairs. Checks skip code generation. Compare within each pair series
because host load varied between runs, especially on the Mac.

### Building Kern itself on Linux

The stage 3 compiler at `767a7ae` built `selfhost/main.kern` with
`build --opt=release --trim-paths` and a fresh output path for each
run. We alternated which worker count went first. Outside the timer
each new compiler emitted trimmed release LLVM for the compiler source.
All six outputs matched the stage 3 LLVM byte for byte.

| LLVM jobs | Three builds (seconds) | Median | Executable bytes |
| ---: | --- | ---: | ---: |
| 1 | 14.737, 14.703, 14.797 | 14.737 s | 2,888,488 |
| 16 | 2.358, 2.285, 2.205 | 2.285 s | 3,182,000 |

The median build was 6.45 times faster. The resulting compiler was
10.2% larger. The [bootstrap script](../../scripts/selfhost-rebuild.sh)
still saves a single LLVM module for comparison, so these times apply
to an ordinary native build of the compiler.

### Memory and executable size

One additional Linux release build per worker limit gave the following
results. We sampled proportional set size across the compiler and its
descendants from `/proc` roughly every 20 ms. This counts shared pages
proportionally and can miss brief peaks. The numbers include concurrent
C runtime compilation when enabled.

| `KERN_CODEGEN_JOBS` | Peak sampled memory | Executable bytes |
| ---: | ---: | ---: |
| 1 | 229 MiB | 1,005,880 |
| 4 | 263 MiB | 1,038,168 |
| 8 | 347 MiB | 1,042,424 |
| 16 | 461 MiB | 1,046,856 |

Use the [paired driver](#reproduce) with a compiler built from
`fe58a20` as `--reference`, `767a7ae` as `--selfhost` and leave
`KERN_CODEGEN_JOBS` unset.
For a local single-module control with the current compiler, set
`KERN_CODEGEN_JOBS=1` on an uncached build.

## Earlier paired results against RC1

31 December 2026. Each row compares the released self-hosted RC1 kit
(`081a466`) with the stage 3 self-hosted compiler at `120c007`. Both
drivers used the same standard library, runtime sources and native
toolchain on each machine. Times are medians in milliseconds.

| Host | Task | RC1 | After | Change in time |
| --- | --- | ---: | ---: | ---: |
| [M4 Pro](dev/m4pro-selfhost-compile.csv) | Check | 36.36 | 36.20 | −0.4% |
| macOS arm64, Clang 23.1.8 | Debug build | 1,548.16 | 468.72 | −69.7% |
| | Release build | 17,258.85 | 4,613.80 | −73.3% |
| | Execute 512 iterations | 36.48 | 36.61 | +0.4% |
| [Ryzen 7 9800X3D](dev/linux-selfhost-compile.csv) | Check | 32.93 | 32.59 | −1.0% |
| Linux x86-64, Clang 18.1.3 | Debug build | 1,372.24 | 586.58 | −57.3% |
| | Release build | 7,658.20 | 6,390.20 | −16.6% |
| | Execute 512 iterations | 33.41 | 33.52 | +0.3% |

The raw CSVs use `reference_ns` for RC1 and `selfhost_ns` for the new
compiler. Each build mode improved in all six measured pairs per host.
The new executable took longer in 17 of 24 runtime pairs on each host.
The small median slowdown deserves another look as we tune inlining.
Both hosts produced identical stage 2 and stage 3 compilers locally
and passed all 133 compiler tests with zero live allocations.

These are local measurements on one generated workload. The CPU, OS
and Clang version all differ across hosts. The [Go-built Kern driver](selfhost-benchmarks.md#build-the-same-20304-lines)
previously took about 410 ms on the M4 Pro. There is still a substantial
gap on clean release builds.

## What changed

1. **Bound repeated LLVM inlining in loop setup.** A Clang 23 time trace
   on the M4 Pro showed LLVM spending most of its optimization time in
   the SLP vectorizer, which tries to combine scalar instructions. In
   one diagnostic pair, disabling SLP reduced object compilation from
   15.64 s to 2.82 s and produced an identical object. Other programs
   can benefit from SLP, so it stays enabled.

   The [emitter](../../selfhost/ir/inline.kern) limits inlining only in
   the entry block of large functions with a back edge, at least 1,024
   instructions and at least 32 labels. When all calls there target
   the same integer-returning function and there are at least eight,
   LLVM may inline the first four. The remaining setup calls carry
   `noinline`. This setup rule stops at the first branch.
   Debug, profiling, freestanding and Wasm emission are unchanged.

2. **Prove fixed accesses before propagating bounds.** Sampling the
   59,764-line program identified repeated intersections of bounds at
   control-flow joins. When every access passes the existing literal
   and layout proof, the [solver](../../selfhost/ir/bounds.kern) can
   return those results directly. A single unresolved access sends the
   entire function through dataflow analysis. Detailed proof reports
   still use the full solver. On the M4 Pro, one release LLVM emission
   for this larger program went from 3.34 s to 0.21 s. The before and
   after LLVM matched byte for byte in both debug and release.

## Where the time went

We separately compiled each emitted release module once with
`clang -O2 -fno-omit-frame-pointer -c -ftime-report`. The wall times
below are individual LLVM passes. Object sizes exclude the C runtime.

| Host | SLP vectorization | Instruction combining | Object bytes |
| --- | ---: | ---: | ---: |
| M4 Pro | 12.600 → 1.320 s | 0.657 → 0.587 s | 634,064 → 667,888 |
| Ryzen 7 | 0.934 → 0.590 s | 1.305 → 1.239 s | 995,296 → 979,416 |

The Mac saved over 11 seconds in one pass, at the cost of a 5.3% larger
object. Linux spent less than a second in that pass to begin with.
Instruction combining remains a bigger cost there.

## Next experiments

1. **Measure remaining C compilation time.** Determine how much of
   the source build can overlap application compilation without
   starting external tools on invalid input.
2. **Profile repeated helper definitions.** Measure how much Clang work
   goes to generated drop and collection helpers in each unit before
   deciding whether to specialize their emission.
3. **Measure the remaining cost on real projects.** Repeat on the compiler
   itself, a small CLI and a vector-heavy application. Include a one-body
   edit with `kern dev` open. Check generated code, trap locations, bounds
   reports and execution speed before accepting a faster build.

## Reproduce

Use two native compilers on the same host. Set `RC1` to the absolute
path of the extracted [RC1 kit](https://github.com/dshills/kern/releases/tag/v0.4.0-rc.1)
executable. Run from the repository root. Go generates the workload
outside the timer. The two timed compilers are self-hosted.

```sh
work=$(mktemp -d)
KERN_FRONT="$RC1" scripts/selfhost-rebuild.sh --trim-paths
go run ./bench/compile_stress -langs kern -runs 1 -keep "$work/generated"
KERN_ROOT="$PWD" python3 bench/dev/compile_drivers.py \
  "$work/generated/kern/stress.kern" --reference "$RC1" \
  --selfhost "$PWD/dist/bootstrap/kern-self" --runtime > "$work/pairs.csv"
```

The [paired driver](../../bench/dev/compile_drivers.py) discards one
warmup pair per task and alternates launch order. Each timed build uses
a new output path without an application object cache. The driver runs
every executable outside the build timer and requires
`checksum=12749891652333117353`. The optional runtime control separately
builds a version that feeds the result of each iteration into the next
for 512 iterations. Timing includes process startup and output capture.
Every run must print `checksum=7807622276071176027`.
