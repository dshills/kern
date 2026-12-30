# LLVM code generation and linking

29 December 2026

The [follow-up on clean release builds](llvm-release.md) measures the
effect of lowering repeated records with an LLVM vector shuffle.

On the 20,304-line compile stress workload, clean debug builds took **8.6%
less time on Linux** and **5.6% less on the M1 Pro**. Clean release times
were within 1% of baseline on both. The bigger win was reusing unchanged
objects. With the cache enabled, an unchanged release rebuild took **141 ms
on Linux** and **262 ms on the M1 Pro**, including checking and linking.

## Clean builds

Each cell shows median milliseconds before → after. Both drivers included
the [shared-loop and parallelism changes](compile-time.md). Each pair used
the same input and fresh outputs, alternating which driver ran first. The
runtime was warm and the application object cache was off. Executables
were checked against their expected output outside the timed interval.

| Host and input | Pairs per mode | Debug | Release |
| --- | ---: | ---: | ---: |
| [Linux, scale 1](llvm-codegen/linux-paired.csv) | 16 | 141.76 → 129.56 | 374.06 → 371.54 |
| Linux, scale 2 | 8 | 226.48 → 208.95 | 628.11 → 628.06 |
| Linux, kdb | 10 | 139.73 → 140.70 | 214.09 → 207.95 |
| [M1 Pro, scale 1](llvm-codegen/m1-clean.csv) | 12 | 237.44 → 224.21 | 645.25 → 650.08 |

The smaller `kdb` example was slightly slower in debug and faster in
release. For scale 1 release, the 95% intervals for paired time changes
ranged from −1.9% to +1.8% on Linux and −2.7% to +1.2% on Mac. These use
Student intervals on log time ratios, transformed back to percentages.
Neither run establishes a clean release improvement.

In a [separate seven-run Linux comparison](llvm-codegen/linux-clean.md),
Kern took 127.8 ms versus Rattle's 22.5 ms in debug (**5.67×**) and
373.1 ms versus 167.8 ms in release (**2.22×**). Both produced checksum
`12749891652333117353`. Rattle used `--unproved` with dev defaults or
`-O3`. Kern retained ownership checks, IR validation and its usual
optimization levels. The compilers offer different guarantees. Clang
code generation and linking still accounted for about 247 ms in Kern's
separate release phase measurement.

## Rebuilding with `kern build --cache=DIR`

Each round started with an empty application cache. We rebuilt the same
file unchanged, then changed one argument from `120u64` to `121u64` in
the call to `dag_fn_119`. The edit preserved source positions and changed
the checksum to `12560506064267145550`. Each edit added one object in
every round. Edits that shift source spans, change callers or redistribute
functions can invalidate many more units.

| Host and mode | Rounds | Units | Empty cache | Unchanged | One edit |
| --- | ---: | ---: | ---: | ---: | ---: |
| [Linux debug](llvm-codegen/linux-cache.csv) | 12 | 7 | 134.63 ms | 92.22 ms | 124.11 ms |
| Linux release | 12 | 16 | 376.87 ms | 140.57 ms | 274.25 ms |
| [M1 Pro debug](llvm-codegen/m1-cache.csv) | 8 | 7 | 226.45 ms | 180.42 ms | 204.35 ms |
| M1 Pro release | 8 | 10 | 657.63 ms | 262.09 ms | 541.77 ms |

The cache is opt-in. Kern still checks the program, emits LLVM IR and
links every time. It can skip Clang compilation for a unit with identical
IR, compiler flags and driver job details. A cold build pays for the
driver probe and object writes. An unusable cache or a damaged entry
falls back to compilation. Freestanding builds, LLVM dumps, DWARF builds,
sanitizers and extra C sources bypass this cache.

Use a trusted private directory. Checksums detect accidental damage but
anyone who can write the cache can supply native code. There is no
automatic eviction. Delete the `llvm-v1` subdirectory between builds to
reclaim space.

## What changed

* Each LLVM unit declares the functions it references in other units.
  On Linux scale 1, hidden declarations fell from 3,522 to 1,139 in
  debug and from 5,610 to 794 in release.
* Kern folds a successful unsigned bounds comparison when both operands
  are literals. Failing or dynamic checks keep their trap path. Total
  LLVM text fell from 4.03 to 3.20 MB in debug and 5.31 to 4.98 MB in
  release. The M1 Pro debug executable shrank from 939,904 to 642,688 bytes.
* Ordinary hosted multi-unit builds on x86-64 Linux try LLD, then Gold
  if LLD is absent. A failed link retries with Clang's default. This
  Linux host selected Gold. Repeated links of the same scale 1 objects
  took about 18–19 ms with the default linker and 11–13 ms with Gold
  (13 trials per mode). macOS keeps its system linker.

## Runtime checks

Using Gold for every Linux build made the lock-free queue **35.5% slower**
in [24 paired runs](llvm-codegen/linux-repeat.csv). Single-unit builds
therefore keep Clang's default linker. The [retest](llvm-codegen/linux-post-queue.csv)
compared baseline with a cache-enabled build and measured 7.52 → 7.47 ms.

All 13 Linux benchmark executables built without the application cache
matched the baseline byte for byte. Cached builds had identical `.text`
and `kern_text` sections. All checksums and three injected-failure cases
passed with the cache off, cold and warm. A dynamic bounds trap added to
the scale 1 program reported the same file, span, line, column and
backtrace in debug and release with the default linker, Gold and LLD.
After inserting two blank lines before `main`, a cached rebuild and the
next cache hit both reported the new trap line, 20,306, matching a fresh
baseline build.

For a longer execution check, the [512-iteration control](compile-time.md#the-runtime-tradeoff)
fed each checksum into the next iteration. All outputs matched.

| Release execution | Pairs | Median before → after |
| --- | ---: | ---: |
| [Linux, scale 1](llvm-codegen/linux-execution.csv) | 24 | 38.50 → 38.56 ms |
| Linux, scale 2 | 24 | 78.67 → 78.60 ms |
| [M1 Pro, scale 1](llvm-codegen/m1-clean.csv) | 12 | 57.00 → 57.16 ms |

## Reproduction

Linux used a Ryzen 7 9800X3D, Ubuntu 24.04.4, Go 1.27.3 and Ubuntu Clang
18.1.3. The M1 Pro used Darwin 27.2.0 arm64, Go 1.27.5 and Apple Clang
21.0.0. Both Clang versions differ from the repository pin of 23.1.4.
The M1 Pro had normal desktop activity. The Rattle comparison ran only
on Linux, using checkout `3237c1496bb7` and the [Rattle setup](../../bench/rattle/README.md).

```sh
work=$(mktemp -d)
go build -o "$work/driver" ./cmd/kern
go run ./bench/compile_stress -scale=1 -runs=7 -langs=kern,rattle -keep="$work/input"
```

For a cache round, continue in the same shell.
Repeat with `--opt=debug` for debug timings. Time only each build.

```sh
trial=$(mktemp -d)
cd "$trial"
cp "$work/input/kern/stress.kern" edit.kern
for step in cold unchanged edit; do
    if [ "$step" = edit ]; then
        sed 's/dag_fn_119(acc, 120u64, depth)/dag_fn_119(acc, 121u64, depth)/' \
            "$work/input/kern/stress.kern" > edit.kern
    fi
    time "$work/driver" build --opt=release --cache="$trial/cache" \
        -o "$step" edit.kern
    "./$step"
done
```
