# How much time does Kern spend compiling shared loops?

29 December 2026

On a Ryzen 7 9800X3D, Kern's median release build for the 20,304-line
stress program fell from **517.0 to 374.6 ms**. The executable shrank
from 720.6 to 618.3 KiB. The main saving came from compiling a loop once
when many specialized functions call it. The effect depends on the code.
The 1,305-line `kdb` example showed no clear build-time change.

## How far ahead is Rattle?

These are separate cross-language runs on Linux. The programs implement
the same workload and print the same checksum. The compilers provide
different guarantees. Rattle ran with `--unproved` in both modes, using
dev defaults and `-O3` respectively. Kern ran its usual debug and release
pipelines, including ownership checks and IR validation. The ratios use
unrounded times.

| Workload | Mode | Kern | Rattle | Kern / Rattle |
| --- | --- | ---: | ---: | ---: |
| [Scale 1, seven runs](compile-time/linux-scale1.md) | Debug | 142.3 ms | 22.1 ms | 6.43× |
| Scale 1 | Release | 373.3 ms | 167.1 ms | 2.23× |
| [Scale 2, three runs](compile-time/linux-scale2.md) | Debug | 226.3 ms | 28.5 ms | 7.93× |
| Scale 2 | Release | 632.1 ms | 240.3 ms | 2.63× |

The scale 1 phase measurements put Clang code generation and linking
at 257 ms for release and 78 ms for debug. Each exceeds Rattle's entire
build in the corresponding mode. Even Kern's 36 ms standalone check
exceeds Rattle's dev build. Closing the remaining gap calls for work on
both ends of the pipeline. These phase measurements come from separate
runs and need not sum to the CLI medians.

Five additional scale 1 builds per mode timed the Clang processes
individually. Linking alone took about 20 ms in each mode. The seven
debug compilation jobs ran in parallel and their medians ranged from
47 to 51 ms. Fifteen of the sixteen release jobs took 207–235 ms, with
the remaining job at 125 ms. Reducing the work per job offers more room
for improvement than redistributing the same work across those cores.

## Paired measurements

Each cell gives median milliseconds before → after. Each pair used the
same source and a fresh output, alternating which compiler went first.
The driver was built ahead of time. Runtime artifacts were warm. Every
timed executable ran outside the build timer and matched the expected
checksum or `kdb.out`.

| Linux input | Pairs per mode | Check | Debug | Release |
| --- | ---: | ---: | ---: | ---: |
| 20,304 lines | 16 | 49.0 → 36.5 | 155.7 → 140.5 | 517.0 → 374.6 |
| 40,018 lines | 8 | 88.4 → 64.9 | 249.7 → 227.7 | 881.6 → 632.1 |
| [kdb](../../examples/kdb/kdb.kern) | 10 | 10.2 → 9.2 | 141.9 → 141.1 | 213.3 → 213.7 |

[Linux measurements](compile-time/linux-builds.csv) include per-build
peak RSS reported by `wait4`. On scale 1, median peak RSS fell from
147.8 to 123.2 MiB for release and rose from 95.7 to 99.9 MiB for debug.
These figures do not sum memory across concurrent Clang processes.

### M1 Pro

The [12 M1 Pro pairs per mode](compile-time/m1-pro.csv) used the same
20,304-line input. Release build time fell **16.6%** and the executable
shrank from 587,040 to 501,936 bytes.

| Mode | Original | Updated | Median time change |
| --- | ---: | ---: | ---: |
| Check | 64.69 ms | 51.44 ms | −20.5% |
| Debug | 247.71 ms | 234.42 ms | −5.4% |
| Release | 773.45 ms | 645.21 ms | −16.6% |

Both Mac drivers used an offline archive of `6b0955b` on Darwin 27.2.0
arm64 with Go 1.27.5 and Apple Clang 21.0.0. Only the compiler changes
measured here were applied to the second driver. The run paused after
five debug pairs when load exceeded 2.50. After a process check found
no competing benchmark, timing resumed with the existing pairs retained
and no load gate. Load at the start of resumed pairs ranged from 3.44
to 5.19. The Rattle comparison ran on x86-64 Linux only.

## What changed

* The driver only reparses files for budget declarations when they contain
  the literal spelling `budget`. The parser still decides whether a match
  is a declaration. The resolver reserves space for its busiest expression
  tables with a capped estimate based on input size.
* The release inliner counts distinct direct callers before rewriting. At
  16 or more callers it keeps a loop out of line, including a loop that
  arrived through an earlier inline. A helper used 16 times by one caller
  still gets the usual per-caller budget. Small straight-line methods
  inside the loop remain eligible for inlining.
* Large modules can use up to eight parallel Clang jobs in debug and
  sixteen in release. CPU count, instruction count and the number of
  emitted functions still limit the actual concurrency.

To isolate the savings, [eight more rounds](compile-time/linux-stages.csv)
rotated the order of four drivers on scale 1. Each row adds one change
to the row above. Times are medians in milliseconds. The differences
depend on the order in which the changes are applied.

| Driver | Check | Debug | Release |
| --- | ---: | ---: | ---: |
| Original | 49.3 | 155.9 | 515.8 |
| Budget scan and resolver reservations | 37.1 | 146.4 | 506.9 |
| Shared-loop rule | 36.5 | 145.9 | 417.8 |
| Higher parallelism limits | 37.0 | 141.6 | 374.4 |

Keeping loops separate can change which facts propagate across a call.
On scale 1, `show-bounds-checks --opt=release` produced identical JSON
with both drivers, including 5,080 proven bounds checks and 124 runtime
overflow checks. On Linux, all 13 standard benchmark programs produced
byte-identical executables before and after in both modes.

## The runtime tradeoff

An initial rule limiting duplication of all widely shared bodies reached
about 290 ms for release. It increased scale 1 execution time by 26% in
a longer test. Restricting the rule to loops recovered that loss.

For this check, a copy of the generated Kern program runs the sequence
from `run_generics` through the final checksum 512 times inside `main`.
Each checksum becomes the next seed. The depth stays fixed and the
program prints the last seed once. The compile-time comparison always
uses the unmodified generator output.

| Linux release, [24 paired runs](compile-time/linux-execution.csv) | Before | After | Checksum |
| --- | ---: | ---: | ---: |
| Scale 1 | 40.40 ms | 38.50 ms | `7807622276071176027` |
| Scale 2 | 93.17 ms | 78.32 ms | `15430258389802925265` |

On the M1 Pro the same scale 1 execution test took **0.75% longer** by
the medians, 56.70 → 57.13 ms. Across 12 pairs the geometric mean
slowdown was 0.8% (95% Student interval of 0.4–1.2% on paired log
ratios, transformed back to percentages). Every run matched the scale 1
checksum above. The Linux runtime improvement did not carry over to Mac.

## Reproduction

Linux used Ubuntu 24.04, 16 logical CPUs, Go 1.27.3 and Ubuntu Clang
18.1.3, which differs from the repository pin of 23.1.4. Both drivers
included the same local packet-loop and mutex changes. The Rattle checkout
was `3237c1496bb7`. Set `RATTLE_ROOT` and `RATTLE_BIN` as described in the
[Rattle notes](../../bench/rattle/README.md).

```sh
go run ./bench/compile_stress -scale=1 -runs=7 -langs=kern,blood,rattle
go run ./bench/compile_stress -scale=2 -runs=3 -langs=kern,rattle
```

To compare Kern drivers, retain the sources with `-keep` and time each
driver's `check`, `build --opt=debug` and `build --opt=release` on
`kern/stress.kern` in the retained directory. Give each build a fresh
output with `-o` and run one warmup pair per mode before timing.
