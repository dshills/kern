# Compile-Speed Stress Benchmark

- **Host**: `linux/amd64` (16 CPUs)
- **Workload (`scale=1`)**: 256 generic/specialized type pairs (`16×16`), 40 16-register 32-branch CFG blocks, 24 24-variant tagged-union evaluators, 120 dense call-DAG functions
- Each row reports the median of 7 application builds. Toolchains may reuse runtime or standard library artifacts.
- The last executable from each measured build mode returned `checksum=12749891652333117353`.
- **Toolchains**: c=Ubuntu clang version 18.1.3 (1ubuntu1), cpp=Ubuntu clang version 18.1.3 (1ubuntu1), rust=rustc 1.99.0 (b940084d7 2026-09-28), go=go version go1.27.3 linux/amd64, blood=blood 0.0.26 (#9278c48e, store vintage #33f2e756), rattle=checkout 3237c1496bb7 (--unproved, debug = dev, release = -O3)

## Debug Build Speed

| Rank | Language | LOC | Median Compile | Min / Max | Ratio vs Fastest | LOC/sec | Peak Compiler RSS | Binary Size | Exec Time |
|---:|---|---:|---:|---:|---:|---:|---:|---:|---:|
| 1 | **rattle** | 20280 | **22.5ms** | 22.3ms / 23.5ms | 1.00x | 899471 | 99.3 MiB | 1491.7 KiB | 387us |
| 2 | **kern** | 20304 | **127.8ms** | 126.8ms / 128.1ms | 5.67x | 158920 | 100.0 MiB | 775.5 KiB | 578us |

## Release Build Speed

| Rank | Language | LOC | Median Compile | Min / Max | Ratio vs Fastest | LOC/sec | Peak Compiler RSS | Binary Size | Exec Time |
|---:|---|---:|---:|---:|---:|---:|---:|---:|---:|
| 1 | **rattle** | 20280 | **167.8ms** | 167.8ms / 168.7ms | 1.00x | 120832 | 516.6 MiB | 1448.4 KiB | 528us |
| 2 | **kern** | 20304 | **373.1ms** | 364.4ms / 381.0ms | 2.22x | 54414 | 131.2 MiB | 621.0 KiB | 449us |

## Front-End Check Only (`check`: lex + parse + type/ownership check)

| Language | LOC | Median Check | Min / Max | LOC/sec | Peak Compiler RSS |
|---|---:|---:|---:|---:|---:|
| **kern** | 20304 | **36.6ms** | 35.3ms / 39.4ms | 555465 | 86.9 MiB |

## Kern Internal Phase Breakdown

| Mode | Lex+Parse+Resolve | Ownership Check | Lower (Mono+IR) | Kern IR Opt | Emit LLVM IR | LLVM IR Size | Clang Codegen+Link |
|---|---:|---:|---:|---:|---:|---:|---:|
| **debug** | 25.8ms | 4.9ms | 18.7ms | 558us | 9.4ms | 3.1 MiB | 61.2ms |
| **release** | 25.4ms | 5.0ms | 20.3ms | 46.1ms | 10.4ms | 4.8 MiB | 246.7ms |
