# Compile-Speed Stress Benchmark

- **Host**: `linux/amd64` (16 CPUs)
- **Workload (`scale=2`)**: 400 generic/specialized type pairs (`20×20`), 80 16-register 32-branch CFG blocks, 48 24-variant tagged-union evaluators, 240 dense call-DAG functions
- Each row reports the median of 3 application builds. Toolchains may reuse runtime or standard library artifacts.
- The last executable from each measured build mode returned `checksum=323428515729256825`.
- **Toolchains**: c=Ubuntu clang version 18.1.3 (1ubuntu1), cpp=Ubuntu clang version 18.1.3 (1ubuntu1), rust=rustc 1.99.0 (b940084d7 2026-09-28), go=go version go1.27.3 linux/amd64, blood=blood 0.0.26 (#9278c48e, store vintage #33f2e756), rattle=checkout 3237c1496bb7 (--unproved, debug = dev, release = -O3)

## Debug Build Speed

| Rank | Language | LOC | Median Compile | Min / Max | Ratio vs Fastest | LOC/sec | Peak Compiler RSS | Binary Size | Exec Time |
|---:|---|---:|---:|---:|---:|---:|---:|---:|---:|
| 1 | **rattle** | 39958 | **28.5ms** | 28.4ms / 28.5ms | 1.00x | 1400844 | 111.9 MiB | 2546.0 KiB | 624us |
| 2 | **kern** | 40018 | **226.3ms** | 225.6ms / 228.0ms | 7.93x | 176830 | 145.0 MiB | 1941.2 KiB | 783us |

## Release Build Speed

| Rank | Language | LOC | Median Compile | Min / Max | Ratio vs Fastest | LOC/sec | Peak Compiler RSS | Binary Size | Exec Time |
|---:|---|---:|---:|---:|---:|---:|---:|---:|---:|
| 1 | **rattle** | 39958 | **240.3ms** | 237.0ms / 241.7ms | 1.00x | 166294 | 600.0 MiB | 2355.8 KiB | 739us |
| 2 | **kern** | 40018 | **632.1ms** | 628.8ms / 646.8ms | 2.63x | 63305 | 200.7 MiB | 1060.2 KiB | 607us |

## Front-End Check Only (`check`: lex + parse + type/ownership check)

| Language | LOC | Median Check | Min / Max | LOC/sec | Peak Compiler RSS |
|---|---:|---:|---:|---:|---:|
| **kern** | 40018 | **66.2ms** | 64.3ms / 67.1ms | 604380 | 116.6 MiB |

## Kern Internal Phase Breakdown

| Mode | Lex+Parse+Resolve | Ownership Check | Lower (Mono+IR) | Kern IR Opt | Emit LLVM IR | LLVM IR Size | Clang Codegen+Link |
|---|---:|---:|---:|---:|---:|---:|---:|
| **debug** | 46.1ms | 8.5ms | 38.1ms | 1.2ms | 18.2ms | 7.3 MiB | 108.5ms |
| **release** | 42.3ms | 9.0ms | 38.1ms | 79.0ms | 17.9ms | 8.9 MiB | 422.0ms |
