# Sharing match arms in LLVM code generation

29 December 2026

Kern built the 20,304-line stress program in **295.1 ms** by the median
of 40 clean release builds on Linux. **28 of 40** finished below 300 ms.
Individual builds ranged from 289.1 to 320.6 ms. On the M1 Pro the median
fell to **497.1 ms**. The benefit depends on repeated work in large
`match` expressions. The smaller `kdb` program barely changed.

## Clean release builds

The baseline includes the [bounds proof and IR validation changes](proof-validation.md).
Each pair used the same input and a fresh output, alternating which driver
ran first after a warmup pair. Runtime artifacts were warm. Application
object caching was off. Each executable ran outside the timer and passed
its output check. Both drivers used Clang `-O2` with vectorization and
loop unrolling enabled.

| Host and workload | Pairs | Before | After | Median change |
| --- | ---: | ---: | ---: | ---: |
| [Linux, 20,304 lines](llvm-switch/linux-paired.csv) | 16 | 317.54 ms | 295.09 ms | −7.1% |
| [Linux, 20,304 lines, repeat](llvm-switch/linux-repeat.csv) | 24 | 317.96 ms | 295.48 ms | −7.1% |
| Linux, 40,018 lines | 12 | 536.09 ms | 502.23 ms | −6.3% |
| Linux, kdb | 10 | 206.04 ms | 205.60 ms | −0.2% |
| [M1 Pro, 20,304 lines](llvm-switch/m1-paired.csv) | 16 | 565.68 ms | 497.07 ms | −12.1% |

In the first Linux run, median peak compiler RSS at scale 1 fell from
111.2 to 106.6 MiB. The binary shrank from 607,192 to 603,096 bytes.
The M1 Pro stress binary stayed close to 502 kB.

### Comparison with Rattle

In separate Linux runs of the compile stress harness, the shorter sample
landed above 300 ms. Both languages printed `checksum=12749891652333117353`.
Rattle used checkout `3237c1496bb7` with `--unproved -O3`. Kern kept
ownership checks and IR validation. The safety guarantees differ.

| Runs | Kern median | Kern range | Rattle median | Kern / Rattle |
| ---: | ---: | ---: | ---: | ---: |
| [7](llvm-switch/linux-clean.md) | 301.7 ms | 291.8–306.3 ms | 166.0 ms | 1.82× |
| [21](llvm-switch/linux-21.md) | 295.2 ms | 288.6–325.7 ms | 166.4 ms | 1.77× |

## Why the work decreased

The stress program has 40 dispatch functions. In each, 16 pairs of cases
perform the same computation with different integer constants. The
[LLVM emitter](../../compiler/backend/llvm/switch.go) sends both case
labels to one body and selects the constant using the original tag.
LLVM now sees 640 fewer copies of those bodies. The semantic IR stays
intact. The emitter leaves debug, DWARF, recording and freestanding
builds alone.

The matcher considers switches with at least eight cases. It compares
one earlier candidate with the same leading local load. It accepts
straight-line code or an if/else with a private join, checks incoming
edges and requires a shared continuation. Any renamed integer temporary
must be initialized in the arm and used only there. Unproved bounds
checks, overflow checks and calls that carry a source span prevent
sharing. This keeps trap locations tied to the original case.

Across 16 Linux code generation units emitted LLVM text fell from
4,930,058 to 4,413,550 bytes (−10.5%). Across 10 on the M1 Pro it fell
from 4,921,175 to 4,404,667 bytes. Both targets emitted 640 new selects.
In [eight Linux profiling pairs](llvm-switch/linux-passes.csv), summed
LLVM IR optimization CPU time fell from 1,270 to 1,086 ms (−14.5%).
The SLP vectorizer alone used 230 → 158 ms of user CPU time. These are
sums across parallel jobs. The 21-run harness measured 206.8 ms of
wall time for code generation and linking in its separate phase run.

## Execution and correctness

The runtime control feeds each checksum into the next iteration 512
times. Each row gives medians over 24 alternating pairs after warmup.

| Release execution | Before | After |
| --- | ---: | ---: |
| [Linux, scale 1](llvm-switch/linux-execution.csv) | 38.13 ms | 37.75 ms |
| Linux, scale 2 | 78.43 ms | 76.54 ms |
| [M1 Pro, scale 1](llvm-switch/m1-paired.csv) | 57.25 ms | 56.95 ms |

The M1 Pro runtime control executable grew from 502,168 to 518,680
bytes. Both scale 1 controls returned `7807622276071176027`.
On Linux, the old and new drivers produced matching stress outputs
for 32 argument counts at each scale. A separate generated program
compared 32 switches with 16 cases each across 64 inputs. All 2,048
results agreed, including cases with different writes and array
updates. A deliberate out-of-bounds access in the stress program
gave identical trap spans and backtraces. All 13 regular Linux
benchmark binaries and kdb were byte-identical. All three injected
failure checks passed.

## Reproduction

Linux used a Ryzen 7 9800X3D, Ubuntu 24.04.4, Go 1.27.3 and Clang
18.1.3. The M1 Pro used Darwin 27.2.0 arm64, Go 1.27.5 and Apple Clang
21.0.0. Both Clang versions differ from the repository pin of 23.1.4.
The laptop showed background activity including `coresymbolicationd`.
Both laptop drivers used the same offline source snapshot with the
switch patch applied only to the second driver.

Follow the [Rattle setup](../../bench/rattle/README.md) for the Linux
comparison. Use `-langs=kern` to measure Kern alone.

```sh
go test -race ./compiler/backend/llvm ./compiler/backend/native
go run ./bench/compile_stress -scale=1 -runs=21 -langs=kern,rattle
```

For paired runs, retain the source with `-keep`, build the two Kern
drivers ahead of time and alternate `build --opt=release -o OUTPUT SOURCE`.
For the profile, capture the individual `cgu_*.ll` files and Clang
arguments with a wrapper during a separate build. Replay each job with
`-ftime-report` and sum the first IR pass report across units. Using
`--emit-llvm` directly forces a single unit and changes the workload.
