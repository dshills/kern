# Clean release builds and repeated records

29 December 2026

The [follow-up on bounds proofs and validation](proof-validation.md)
measures further improvements before LLVM code generation.

Kern can now express an array of repeated integer records as one LLVM
vector shuffle. Clean release builds of the 20,304-line stress program
took **7.9% less time on Linux** and **8.2% less on the M1 Pro**.
The program contains 512 instances of this pattern after specialization
and inlining. Workloads without it should see little change.

## Clean release measurements

The baseline includes the [previous LLVM and linker changes](llvm-codegen.md).
Both compilers used the same release pipeline and Clang `-O2`. Each pair
alternated which compiler ran first. Each build used a fresh output and
a warm runtime, with application object reuse disabled. Times below are
medians in milliseconds. Every executable ran outside the build timer
and passed its output check.

| Host and input | Pairs | Before | After | Change in time |
| --- | ---: | ---: | ---: | ---: |
| [Linux, 20,304 lines](llvm-release/linux-paired.csv) | 16 | 366.52 | 337.56 | −7.9% |
| Linux, 40,018 lines | 12 | 620.59 | 574.02 | −7.5% |
| Linux, kdb | 10 | 207.66 | 207.68 | +0.01% |
| [M1 Pro, 20,304 lines](llvm-release/m1-paired.csv) | 16 | 657.65 | 603.55 | −8.2% |

The smaller `kdb` example produced identical Linux binaries. Its median
build time changed by 0.02 ms. Peak compiler RSS on Linux rose from 120.3
to 123.5 MiB at scale 1 and from 183.0 to 185.6 MiB at scale 2.

Kern took **about twice as long as Rattle** on Linux, down from
[2.22×](llvm-codegen.md#clean-builds) in the preceding comparison.
Two separate seven-run comparisons put the ratio on either side of 2×.

| Scale 1 release | Kern | Rattle | Kern / Rattle |
| --- | ---: | ---: | ---: |
| [Initial run](llvm-release/linux-clean.md) | 333.8 ms | 167.5 ms | 1.99× |
| [Reproduction](llvm-release/linux-rerun.md) | 338.4 ms | 166.2 ms | 2.04× |

Both programs printed `checksum=12749891652333117353`.
Rattle used checkout `3237c1496bb7` with `--unproved -O3`. Kern retained
ownership checks and IR validation. The guarantees differ.

## Where the time went

For an array such as `[x, x, x, x, x, x, x, x]`, the old lowering
emitted a sequence of aggregate inserts or stores. After inlining, LLVM
split those records into individual fields and analyzed long chains of
stores. Kern now constructs the lanes of one record, repeats them with
`shufflevector`, and stores the result in private array storage. For
even lengths the two halves share a single shuffle result. LLVM chooses
the target instructions. This preserves the existing ABI.

The emitter checks that every element resolves to the same SSA operand
and that the record is a padding-free, unpacked Copy struct with two to
eight 64-bit integer fields. It limits the shuffle to 16–64 lanes and
requires at least four copies. Other layouts, debug, DWARF and
freestanding builds keep their existing lowering.

The Linux scale 1 program's LLVM text shrank only 1%, from 4,981,254
to 4,930,058 bytes. LLVM spent **24.0% less CPU time** optimizing that
IR. Dead store elimination accounted for the largest
saving. In [eight paired profiling rounds](llvm-release/linux-passes.csv)
we recompiled the captured units with Clang's `-ftime-report`. The table
shows median milliseconds summed across all 16 units per round. The
total includes user and system CPU time. The individual rows show user
CPU time for selected passes.

| LLVM IR optimization | Before | After |
| --- | ---: | ---: |
| All IR passes | 1,676 | 1,274 |
| Dead store elimination | 272 | 53 |
| Scalar replacement of aggregates | 157 | 91 |
| Instruction combining | 323 | 289 |
| SLP vectorization | 261 | 230 |

Parallel jobs overlap. These CPU totals exceed elapsed build time.
The separate Linux phase measurement put Clang compilation and linking
together at 224.4 ms.

On the M1 Pro, the 10 units went from 4,972,421 to 4,921,225 bytes and
from zero to 512 shuffles. Summed LLVM IR pass CPU time fell **14.5%**,
from 1,516 to 1,297 ms in a separate profiling run. Apple Clang includes
machine passes in its object compilation report, so we used Clang's
`-emit-llvm` flag when profiling the captured IR on this host.

## Runtime and correctness

The [execution control](compile-time.md#the-runtime-tradeoff) runs the
stress computation 512 times per process. Each checksum seeds the next
iteration. All 24 pairs per row returned the expected final checksums.

| Release execution | Before | After | Change in time |
| --- | ---: | ---: | ---: |
| [Linux, scale 1](llvm-release/linux-execution.csv) | 38.61 ms | 38.04 ms | −1.5% |
| Linux, scale 2 | 78.75 ms | 78.66 ms | −0.1% |
| [M1 Pro, scale 1](llvm-release/m1-paired.csv) | 57.19 ms | 57.25 ms | +0.1% |

The M1 Pro runtime difference was within measurement noise. The 95%
Student interval on paired log time ratios runs from −0.1% to +0.4%
after conversion to percentages. A first version stored the whole
array at once and grew the M1 Pro executable by 16,512 bytes. Reusing
the half-array pattern brought both builds to 501,936–501,944 bytes.
The Linux executable shrank from 631,768 to 607,192 bytes.

All 13 standard Linux benchmarks produced byte-identical executables and
the three injected-failure cases passed. A separate generated program
exercised all 81 eligible combinations of record width and array length.
The baseline and new executables agreed for four input seeds on Linux
and a local Apple Silicon Mac. The [regression tests](../../compiler/backend/llvm/repeat_test.go)
cover both sides of the aggregate return boundary, an odd number of
lanes, mutation of one copy and ineligible records.

## Reproduction

Linux used a Ryzen 7 9800X3D, Ubuntu 24.04.4, Go 1.27.3 and Ubuntu Clang
18.1.3. The M1 Pro used Darwin 27.2.0 arm64, Go 1.27.5 and Apple Clang
21.0.0. Both differ from the repository's Clang pin of 23.1.4. The
laptop had desktop and indexing activity during the run. Both laptop
drivers used the same source snapshot, which omits a separate x86-only
loop hint. Only the repeated-array lowering changed within each pair.

Follow the [Rattle setup](../../bench/rattle/README.md) for the Linux
comparison. Use `-langs=kern` for a Kern-only run.

```sh
work=$(mktemp -d)
go run ./bench/compile_stress -scale=1 -runs=7 -langs=kern,rattle -keep="$work"
go build -o "$work/driver" ./cmd/kern
"$work/driver" build --opt=release -o "$work/app" "$work/kern/stress.kern"
"$work/app"
```

For the paired comparison, build each driver once, discard a warmup
pair and alternate the order of the drivers on the retained input.
Use a fresh output path for every build. For the profile, capture
`cgu_*.ll` and the associated flags using a Clang wrapper during a
separate build. Kern's own `--emit-llvm` flag forces a single unit and
changes this workload. Recompile the captured files with the recorded
flags and `-ftime-report`, summing the first IR pass report across units.
