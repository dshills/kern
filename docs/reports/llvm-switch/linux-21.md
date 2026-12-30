# Compile-Speed Stress Benchmark

- **Host**: `linux/amd64` (16 CPUs)
- **Workload (`scale=1`)**: 256 generic/specialized type pairs (`16×16`), 40 16-register 32-branch CFG blocks, 24 24-variant tagged-union evaluators, 120 dense call-DAG functions
- Each row reports the median of 21 application builds. Toolchains may reuse runtime or standard library artifacts.
- The last executable from each measured build mode returned `checksum=12749891652333117353`.
- **Toolchains**: c=Ubuntu clang version 18.1.3 (1ubuntu1), cpp=Ubuntu clang version 18.1.3 (1ubuntu1), rust=rustc 1.99.0 (b940084d7 2026-09-28), go=go version go1.27.3 linux/amd64, blood=blood 0.0.26 (#9278c48e, store vintage #33f2e756), rattle=checkout 3237c1496bb7 (--unproved, debug = dev, release = -O3)

## Debug Build Speed

| Rank | Language | LOC | Median Compile | Min / Max | Ratio vs Fastest | LOC/sec | Peak Compiler RSS | Binary Size | Exec Time |
|---:|---|---:|---:|---:|---:|---:|---:|---:|---:|
| 1 | **rattle** | 20280 | **22.1ms** | 21.5ms / 25.8ms | 1.00x | 916866 | 99.9 MiB | 1491.7 KiB | 373us |
| 2 | **kern** | 20304 | **126.0ms** | 124.7ms / 130.4ms | 5.70x | 161166 | 103.0 MiB | 775.5 KiB | 577us |

## Release Build Speed

| Rank | Language | LOC | Median Compile | Min / Max | Ratio vs Fastest | LOC/sec | Peak Compiler RSS | Binary Size | Exec Time |
|---:|---|---:|---:|---:|---:|---:|---:|---:|---:|
| 1 | **rattle** | 20280 | **166.4ms** | 164.4ms / 168.9ms | 1.00x | 121852 | 517.9 MiB | 1448.4 KiB | 510us |
| 2 | **kern** | 20304 | **295.2ms** | 288.6ms / 325.7ms | 1.77x | 68774 | 117.3 MiB | 589.0 KiB | 458us |

## Front-End Check Only (`check`: lex + parse + type/ownership check)

| Language | LOC | Median Check | Min / Max | LOC/sec | Peak Compiler RSS |
|---|---:|---:|---:|---:|---:|
| **kern** | 20304 | **36.2ms** | 35.1ms / 39.0ms | 560213 | 86.9 MiB |

## Kern Internal Phase Breakdown

| Mode | Lex+Parse+Resolve | Ownership Check | Lower (Mono+IR) | Kern IR Opt | Emit LLVM IR | LLVM IR Size | Clang Codegen+Link |
|---|---:|---:|---:|---:|---:|---:|---:|
| **debug** | 25.8ms | 4.8ms | 18.8ms | 390us | 9.6ms | 3.1 MiB | 61.5ms |
| **release** | 24.4ms | 5.0ms | 19.8ms | 27.2ms | 10.1ms | 4.2 MiB | 206.8ms |
