# Compile-Speed Stress Benchmark

- **Host**: `linux/amd64` (16 CPUs)
- **Workload (`scale=1`)**: 256 generic/specialized type pairs (`16×16`), 40 16-register 32-branch CFG blocks, 24 24-variant tagged-union evaluators, 120 dense call-DAG functions
- Each row reports the median of 7 application builds. Toolchains may reuse runtime or standard library artifacts.
- The last executable from each measured build mode returned `checksum=12749891652333117353`.
- **Toolchains**: c=Ubuntu clang version 18.1.3 (1ubuntu1), cpp=Ubuntu clang version 18.1.3 (1ubuntu1), rust=rustc 1.99.0 (b940084d7 2026-09-28), go=go version go1.27.3 linux/amd64, blood=blood 0.0.26 (#9278c48e, store vintage #33f2e756), rattle=checkout 3237c1496bb7 (--unproved, debug = dev, release = -O3)

## Debug Build Speed

| Rank | Language | LOC | Median Compile | Min / Max | Ratio vs Fastest | LOC/sec | Peak Compiler RSS | Binary Size | Exec Time |
|---:|---|---:|---:|---:|---:|---:|---:|---:|---:|
| 1 | **rattle** | 20280 | **22.0ms** | 21.9ms / 22.7ms | 1.00x | 920960 | 99.7 MiB | 1491.7 KiB | 380us |
| 2 | **kern** | 20304 | **128.9ms** | 125.5ms / 138.5ms | 5.85x | 157530 | 99.7 MiB | 775.5 KiB | 575us |

## Release Build Speed

| Rank | Language | LOC | Median Compile | Min / Max | Ratio vs Fastest | LOC/sec | Peak Compiler RSS | Binary Size | Exec Time |
|---:|---|---:|---:|---:|---:|---:|---:|---:|---:|
| 1 | **rattle** | 20280 | **167.5ms** | 165.8ms / 169.3ms | 1.00x | 121109 | 518.8 MiB | 1448.4 KiB | 528us |
| 2 | **kern** | 20304 | **333.8ms** | 332.0ms / 347.3ms | 1.99x | 60834 | 130.5 MiB | 593.0 KiB | 470us |

## Front-End Check Only (`check`: lex + parse + type/ownership check)

| Language | LOC | Median Check | Min / Max | LOC/sec | Peak Compiler RSS |
|---|---:|---:|---:|---:|---:|
| **kern** | 20304 | **36.3ms** | 35.5ms / 39.5ms | 559533 | 87.5 MiB |

## Kern Internal Phase Breakdown

| Mode | Lex+Parse+Resolve | Ownership Check | Lower (Mono+IR) | Kern IR Opt | Emit LLVM IR | LLVM IR Size | Clang Codegen+Link |
|---|---:|---:|---:|---:|---:|---:|---:|
| **debug** | 26.1ms | 4.7ms | 18.7ms | 682us | 9.2ms | 3.1 MiB | 61.1ms |
| **release** | 25.5ms | 5.0ms | 20.8ms | 46.3ms | 10.4ms | 4.7 MiB | 224.4ms |
