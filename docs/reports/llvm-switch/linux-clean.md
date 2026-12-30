# Compile-Speed Stress Benchmark

- **Host**: `linux/amd64` (16 CPUs)
- **Workload (`scale=1`)**: 256 generic/specialized type pairs (`16×16`), 40 16-register 32-branch CFG blocks, 24 24-variant tagged-union evaluators, 120 dense call-DAG functions
- Each row reports the median of 7 application builds. Toolchains may reuse runtime or standard library artifacts.
- The last executable from each measured build mode returned `checksum=12749891652333117353`.
- **Toolchains**: c=Ubuntu clang version 18.1.3 (1ubuntu1), cpp=Ubuntu clang version 18.1.3 (1ubuntu1), rust=rustc 1.99.0 (b940084d7 2026-09-28), go=go version go1.27.3 linux/amd64, blood=blood 0.0.26 (#9278c48e, store vintage #33f2e756), rattle=checkout 3237c1496bb7 (--unproved, debug = dev, release = -O3)

## Debug Build Speed

| Rank | Language | LOC | Median Compile | Min / Max | Ratio vs Fastest | LOC/sec | Peak Compiler RSS | Binary Size | Exec Time |
|---:|---|---:|---:|---:|---:|---:|---:|---:|---:|
| 1 | **rattle** | 20280 | **22.3ms** | 22.0ms / 22.9ms | 1.00x | 909753 | 100.1 MiB | 1491.7 KiB | 389us |
| 2 | **kern** | 20304 | **126.5ms** | 123.9ms / 130.5ms | 5.67x | 160552 | 102.5 MiB | 775.5 KiB | 587us |

## Release Build Speed

| Rank | Language | LOC | Median Compile | Min / Max | Ratio vs Fastest | LOC/sec | Peak Compiler RSS | Binary Size | Exec Time |
|---:|---|---:|---:|---:|---:|---:|---:|---:|---:|
| 1 | **rattle** | 20280 | **166.0ms** | 163.9ms / 169.2ms | 1.00x | 122203 | 520.3 MiB | 1448.4 KiB | 553us |
| 2 | **kern** | 20304 | **301.7ms** | 291.8ms / 306.3ms | 1.82x | 67300 | 110.4 MiB | 589.0 KiB | 448us |

## Front-End Check Only (`check`: lex + parse + type/ownership check)

| Language | LOC | Median Check | Min / Max | LOC/sec | Peak Compiler RSS |
|---|---:|---:|---:|---:|---:|
| **kern** | 20304 | **36.0ms** | 35.1ms / 37.7ms | 563745 | 86.6 MiB |

## Kern Internal Phase Breakdown

| Mode | Lex+Parse+Resolve | Ownership Check | Lower (Mono+IR) | Kern IR Opt | Emit LLVM IR | LLVM IR Size | Clang Codegen+Link |
|---|---:|---:|---:|---:|---:|---:|---:|
| **debug** | 25.9ms | 5.1ms | 18.9ms | 474us | 8.3ms | 3.1 MiB | 63.3ms |
| **release** | 26.6ms | 4.9ms | 18.0ms | 27.7ms | 10.1ms | 4.2 MiB | 199.8ms |
