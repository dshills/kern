# Compile-Speed Stress Benchmark

- **Host**: `linux/amd64` (16 CPUs)
- **Workload (`scale=1`)**: 256 generic/specialized type pairs (`16×16`), 40 16-register 32-branch CFG blocks, 24 24-variant tagged-union evaluators, 120 dense call-DAG functions
- Each row reports the median of 7 application builds. Toolchains may reuse runtime or standard library artifacts.
- The last executable from each measured build mode returned `checksum=12749891652333117353`.
- **Toolchains**: c=Ubuntu clang version 18.1.3 (1ubuntu1), cpp=Ubuntu clang version 18.1.3 (1ubuntu1), rust=rustc 1.99.0 (b940084d7 2026-09-28), go=go version go1.27.3 linux/amd64, blood=blood 0.0.26 (#9278c48e, store vintage #33f2e756), rattle=checkout 3237c1496bb7 (--unproved, debug = dev, release = -O3)

## Debug Build Speed

| Rank | Language | LOC | Median Compile | Min / Max | Ratio vs Fastest | LOC/sec | Peak Compiler RSS | Binary Size | Exec Time |
|---:|---|---:|---:|---:|---:|---:|---:|---:|---:|
| 1 | **rattle** | 20280 | **22.3ms** | 22.0ms / 22.9ms | 1.00x | 908261 | 99.4 MiB | 1491.7 KiB | 379us |
| 2 | **kern** | 20304 | **126.9ms** | 126.0ms / 130.9ms | 5.69x | 159948 | 99.4 MiB | 775.5 KiB | 570us |

## Release Build Speed

| Rank | Language | LOC | Median Compile | Min / Max | Ratio vs Fastest | LOC/sec | Peak Compiler RSS | Binary Size | Exec Time |
|---:|---|---:|---:|---:|---:|---:|---:|---:|---:|
| 1 | **rattle** | 20280 | **166.2ms** | 165.5ms / 169.7ms | 1.00x | 121988 | 519.2 MiB | 1448.4 KiB | 523us |
| 2 | **kern** | 20304 | **338.4ms** | 334.5ms / 351.0ms | 2.04x | 60004 | 128.3 MiB | 593.0 KiB | 468us |

## Front-End Check Only (`check`: lex + parse + type/ownership check)

| Language | LOC | Median Check | Min / Max | LOC/sec | Peak Compiler RSS |
|---|---:|---:|---:|---:|---:|
| **kern** | 20304 | **35.5ms** | 34.6ms / 39.8ms | 571654 | 87.3 MiB |

## Kern Internal Phase Breakdown

| Mode | Lex+Parse+Resolve | Ownership Check | Lower (Mono+IR) | Kern IR Opt | Emit LLVM IR | LLVM IR Size | Clang Codegen+Link |
|---|---:|---:|---:|---:|---:|---:|---:|
| **debug** | 26.9ms | 4.9ms | 19.0ms | 595us | 9.6ms | 3.1 MiB | 59.7ms |
| **release** | 25.1ms | 5.0ms | 19.7ms | 47.2ms | 10.1ms | 4.7 MiB | 222.7ms |
