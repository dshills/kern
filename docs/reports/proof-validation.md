# Bounds proofs and IR validation

29 December 2026

The [follow-up on LLVM switch lowering](llvm-switch.md) measures
clean release builds with equivalent match arms sharing code.

Clean release builds of the 20,304-line stress program took **6.1%
less time on Linux** and **7.6% less on the M1 Pro**. The speedup
depends on the program. In this input
many array indices have a constant upper bound after inlining. The
proof pass can now settle those functions without iterating over loops.
Release builds of the smaller `kdb` example barely changed.

## Clean builds

Both drivers include the [repeated-record optimization](llvm-release.md).
All pairs alternate driver order after warmup, with fresh output paths,
a warm runtime and no application object cache. Times are medians in
milliseconds before → after. Each executable ran outside the timer.

| Host and input | Debug | Release | Release change |
| --- | ---: | ---: | ---: |
| [Linux, 20,304 lines](proof-validation/linux-paired.csv) | 126.64 → 126.33 | 337.98 → 317.43 | −6.1% |
| Linux, 40,018 lines | 205.62 → 206.13 | 573.51 → 539.73 | −5.9% |
| Linux, kdb | 140.64 → 140.58 | 207.58 → 206.66 | −0.4% |
| [M1 Pro, 20,304 lines](proof-validation/m1-paired.csv) | 222.92 → 225.60 | 603.96 → 557.85 | −7.6% |
| M1 Pro, kdb | — | 261.63 → 259.67 | −0.75% |

Linux used 16, 12 and 14 pairs per mode respectively. Median peak
compiler RSS in release dropped from 123.2 to 110.6 MiB at scale 1 and
from 180.9 to 170.5 MiB at scale 2. Debug builds already skip the proof
pass. Linux debug medians changed by less than 1%.

The M1 Pro used 16 stress release pairs, 10 stress debug pairs and
10 kdb release pairs. Debug took 1.2% longer by the medians. The 95%
interval for the paired debug change spans −0.9% to +2.2%, so the
direction is uncertain. The release intervals for the stress program
were −7.4% to −5.7% on Linux and −8.6% to −6.2% on the M1 Pro.
These are Student intervals on paired log time ratios, converted back
to percentages. Spotlight was indexing on the laptop at preflight.

In a [separate seven-run Linux comparison](proof-validation/linux-clean.md),
Kern took **317.2 ms** versus Rattle's **167.0 ms** in release, a
**1.90×** ratio. Debug was 126.3 versus 22.3 ms, or 5.67×. Both programs
returned `checksum=12749891652333117353`. Rattle used checkout
`3237c1496bb7` with `--unproved` and either dev defaults or `-O3`.
Kern retained ownership checks, all six release validation passes and
Clang `-O2`. The guarantees differ.

## Inside the release pipeline

[Linux phase samples](proof-validation/linux-phases.csv) give 16 pairs
per workload. Each process lowered a fresh module before timing the
release optimization pipeline. Validation sums all six calls per sample.
Proof includes loop alignment. The pipeline includes both of these
along with return merging, inlining and hoisting. Allocation is cumulative
Go heap allocation during that pipeline, in decimal MB.

| Input | Proof (ms) | Validation (ms) | Pipeline (ms) | Allocated (MB) |
| --- | ---: | ---: | ---: | ---: |
| Scale 1 | 18.16 → 0.65 | 7.59 → 4.39 | 49.56 → 27.57 | 201.8 → 71.0 |
| Scale 2 | 30.71 → 2.58 | 10.54 → 6.46 | 80.44 → 45.05 | 345.3 → 114.6 |
| kdb | 2.42 → 2.17 | 7.96 → 5.65 | 16.86 → 14.89 | 43.4 → 27.6 |
| Self-hosted lexer | 1.51 → 1.61 | 1.82 → 0.79 | 4.31 → 3.41 | 5.6 → 3.1 |

The lexer proof phase was 0.10 ms slower in this run. In the
[isolated proof benchmarks](proof-validation/linux-micro.csv), the lexer
took 458 → 453 µs and 200 sequential guards took 852 → 845 µs
(eight paired batches of 20 iterations). Those benchmarks run the proof
pass directly on lowered IR. They show little change for workloads that
still need the general solver.

## What changed

* [Bounds proofs](../../compiler/opt/prove.go) first try the existing
  unsigned upper-bound rules with no branch assumptions. For example,
  `i & 7usize` always fits an eight-element array. The shortcut commits
  labels only when every reachable bounds check qualifies. Slices,
  unknown bounds and possible length-class merges take the full path.
  Straight-line forward branches can transfer facts directly. Forks
  and loop back edges preserve separate states.
* [IR validation](../../compiler/ir/validate.go) builds a constant table
  only when needed. Along paths that can execute only once during
  validation, it updates ownership state in place. Other blocks keep
  snapshots. Open access tables are shared until a write, including
  reparenting a reborrow when its parent closes.

## Correctness checks

* On the development Mac, release `show-bounds-checks` returned matching
  stdout, stderr and status for 575 individual source files from tests,
  examples and benchmark inputs. There were 386 successful comparisons
  and 189 comparisons of rejected inputs. Individual files can lack
  the rest of their project.
* On Linux, release bounds reports and LLVM dumps matched byte for byte
  for both stress scales, kdb and the lexer. Both stress programs and
  kdb produced identical executables in debug and release. All 13
  regular release benchmark binaries were byte-identical and the
  three injected-failure cases passed.
* The M1 Pro stress bounds report and emitted release IR matched byte
  for byte. Both drivers used the same loop alignment logic. The proof,
  validation, pipeline and loop alignment source hashes matched the
  development checkout in the final run.
* Linux compared interpreter and native execution on 200 generated
  programs starting at seed 147. The [proof tests](../../compiler/opt/static_indices_test.go)
  cover aliases, fallback, array lengths and loop alignment. The
  [validator tests](../../compiler/ir/validate_state_test.go) cover
  sibling access lifetimes, loop entry snapshots and index overlap.

## Reproduction

Linux used a Ryzen 7 9800X3D with Ubuntu 24.04.4, Go 1.27.3 and Ubuntu
Clang 18.1.3. The M1 Pro used Darwin 27.2.0 arm64, Go 1.27.5 and Apple
Clang 21.0.0. Both Clang builds differ from the repository pin of 23.1.4.
Use the [Rattle setup](../../bench/rattle/README.md) for the comparison.

```sh
go test -race ./compiler/ir ./compiler/opt
KERN_DIFF_PROGRAMS=200 KERN_DIFF_SEED=147 go test -count=1 ./tests -run '^TestProvenChecksDifferential$'
go test ./compiler/opt -run '^$' -bench '^BenchmarkProve(Lexer|SequentialGuards)$' -benchtime=20x -benchmem
go run ./bench/compile_stress -scale=1 -runs=7 -langs=kern,rattle
```
