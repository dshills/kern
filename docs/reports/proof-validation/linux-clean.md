# Compile-Speed Stress Benchmark

- **Host**: `linux/amd64` (16 CPUs)
- **Workload (`scale=1`)**: 256 generic/specialized type pairs (`16×16`), 40 16-register 32-branch CFG blocks, 24 24-variant tagged-union evaluators, 120 dense call-DAG functions
- Each row reports the median of 7 application builds. Toolchains may reuse runtime or standard library artifacts.
- The last executable from each measured build mode returned `checksum=12749891652333117353`.
- **Toolchains**: c=Ubuntu clang version 18.1.3 (1ubuntu1), cpp=Ubuntu clang version 18.1.3 (1ubuntu1), rust=rustc 1.99.0 (b940084d7 2026-09-28), go=go version go1.27.3 linux/amd64, blood=blood 0.0.26 (#9278c48e, store vintage #33f2e756), rattle=checkout 3237c1496bb7 (--unproved, debug = dev, release = -O3)

## Debug Build Speed

| Rank | Language | LOC | Median Compile | Min / Max | Ratio vs Fastest | LOC/sec | Peak Compiler RSS | Binary Size | Exec Time |
|---:|---|---:|---:|---:|---:|---:|---:|---:|---:|
| 1 | **rattle** | 20280 | **22.3ms** | 22.1ms / 23.0ms | 1.00x | 910281 | 99.7 MiB | 1491.7 KiB | 385us |
| 2 | **kern** | 20304 | **126.3ms** | 125.1ms / 127.5ms | 5.67x | 160810 | 100.4 MiB | 775.5 KiB | 579us |

## Release Build Speed

| Rank | Language | LOC | Median Compile | Min / Max | Ratio vs Fastest | LOC/sec | Peak Compiler RSS | Binary Size | Exec Time |
|---:|---|---:|---:|---:|---:|---:|---:|---:|---:|
| 1 | **rattle** | 20280 | **167.0ms** | 164.7ms / 168.2ms | 1.00x | 121412 | 519.1 MiB | 1448.4 KiB | 533us |
| 2 | **kern** | 20304 | **317.2ms** | 315.1ms / 321.9ms | 1.90x | 64004 | 111.0 MiB | 593.0 KiB | 489us |

## Front-End Check Only (`check`: lex + parse + type/ownership check)

| Language | LOC | Median Check | Min / Max | LOC/sec | Peak Compiler RSS |
|---|---:|---:|---:|---:|---:|
| **kern** | 20304 | **36.1ms** | 35.4ms / 39.2ms | 563024 | 86.9 MiB |

## Kern Internal Phase Breakdown

| Mode | Lex+Parse+Resolve | Ownership Check | Lower (Mono+IR) | Kern IR Opt | Emit LLVM IR | LLVM IR Size | Clang Codegen+Link |
|---|---:|---:|---:|---:|---:|---:|---:|
| **debug** | 25.7ms | 4.8ms | 18.7ms | 372us | 8.9ms | 3.1 MiB | 85.3ms |
| **release** | 25.2ms | 5.0ms | 19.6ms | 25.7ms | 10.2ms | 4.7 MiB | 221.4ms |
