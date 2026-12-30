# Compile-Speed Stress Benchmark

- **Host**: `linux/amd64` (16 CPUs)
- **Workload (`scale=1`)**: 256 generic/specialized type pairs (`16×16`), 40 16-register 32-branch CFG blocks, 24 24-variant tagged-union evaluators, 120 dense call-DAG functions
- Each row reports the median of 7 application builds. Toolchains may reuse runtime or standard library artifacts.
- The last executable from each measured build mode returned `checksum=12749891652333117353`.
- **Toolchains**: c=Ubuntu clang version 18.1.3 (1ubuntu1), cpp=Ubuntu clang version 18.1.3 (1ubuntu1), rust=rustc 1.99.0 (b940084d7 2026-09-28), go=go version go1.27.3 linux/amd64, blood=blood 0.0.26 (#9278c48e, store vintage #33f2e756), rattle=checkout 3237c1496bb7 (--unproved, debug = dev, release = -O3)

## Debug Build Speed

| Rank | Language | LOC | Median Compile | Min / Max | Ratio vs Fastest | LOC/sec | Peak Compiler RSS | Binary Size | Exec Time |
|---:|---|---:|---:|---:|---:|---:|---:|---:|---:|
| 1 | **rattle** | 20280 | **22.1ms** | 21.7ms / 23.3ms | 1.00x | 916923 | 99.1 MiB | 1491.7 KiB | 393us |
| 2 | **kern** | 20304 | **142.3ms** | 139.5ms / 142.6ms | 6.43x | 142696 | 102.5 MiB | 1064.8 KiB | 604us |
| 3 | **blood** | 20485 | **380.2ms** | 377.3ms / 391.6ms | 17.19x | 53887 | 272.9 MiB | 1789.6 KiB | 607us |

## Release Build Speed

| Rank | Language | LOC | Median Compile | Min / Max | Ratio vs Fastest | LOC/sec | Peak Compiler RSS | Binary Size | Exec Time |
|---:|---|---:|---:|---:|---:|---:|---:|---:|---:|
| 1 | **rattle** | 20280 | **167.1ms** | 165.0ms / 168.8ms | 1.00x | 121360 | 517.6 MiB | 1448.4 KiB | 523us |
| 2 | **kern** | 20304 | **373.3ms** | 367.4ms / 381.3ms | 2.23x | 54389 | 130.2 MiB | 618.3 KiB | 483us |
| 3 | **blood** | 20485 | **1.526s** | 1.505s / 1.550s | 9.13x | 13428 | 328.0 MiB | 618.3 KiB | 529us |

## Front-End Check Only (`check`: lex + parse + type/ownership check)

| Language | LOC | Median Check | Min / Max | LOC/sec | Peak Compiler RSS |
|---|---:|---:|---:|---:|---:|
| **kern** | 20304 | **36.1ms** | 35.4ms / 39.0ms | 562160 | 86.8 MiB |
| **blood** | 20485 | **129.9ms** | 128.6ms / 162.7ms | 157702 | 142.7 MiB |

## Kern Internal Phase Breakdown

| Mode | Lex+Parse+Resolve | Ownership Check | Lower (Mono+IR) | Kern IR Opt | Emit LLVM IR | LLVM IR Size | Clang Codegen+Link |
|---|---:|---:|---:|---:|---:|---:|---:|
| **debug** | 25.8ms | 4.5ms | 18.7ms | 681us | 10.4ms | 3.8 MiB | 78.2ms |
| **release** | 26.7ms | 4.9ms | 19.5ms | 45.9ms | 11.2ms | 5.1 MiB | 257.3ms |
