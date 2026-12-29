# Compile-Speed Stress Benchmark

- **Host**: `darwin/arm64` (10 CPUs)
- **Workload (`scale=1`)**: 256 generic/specialized type pairs (`16×16`), 40 16-register 32-branch CFG blocks, 24 24-variant tagged-union evaluators, 120 dense call-DAG functions
- **Runs**: 3 cold-cache compiles per row (median reported)
- **Verified Checksum**: `checksum=12749891652333117353` (identical across all languages & build modes)
- **Toolchains**: c=Apple clang version 21.0.0 (clang-2100.5.3.3), cpp=Apple clang version 21.0.0 (clang-2100.5.3.3), rust=rustc 1.99.0 (b940084d7 2026-09-28), go=go version go1.27.5 darwin/arm64, blood=blood 0.0.26 (#26b18274, store vintage #33f2e756)

## Debug Build Speed

| Rank | Language | LOC | Median Compile | Min / Max | Ratio vs Fastest | LOC/sec | Peak Compiler RSS | Binary Size | Exec Time |
|---:|---|---:|---:|---:|---:|---:|---:|---:|---:|
| 1 | **kern** | 20304 | **241.1ms** | 240.9ms / 241.7ms | 1.00x | 84227 | 97.6 MiB | 917.8 KiB | 85.3ms |
| 2 | **c** | 16185 | **283.6ms** | 283.6ms / 289.9ms | 1.18x | 57062 | 71.6 MiB | 439.4 KiB | 132.1ms |
| 3 | **go** | 12792 | **340.3ms** | 337.9ms / 344.8ms | 1.41x | 37590 | 123.0 MiB | 3274.2 KiB | 129.3ms |
| 4 | **cpp** | 16554 | **703.5ms** | 697.1ms / 733.8ms | 2.92x | 23530 | 148.1 MiB | 1041.2 KiB | 86.8ms |
| 5 | **blood** | 20485 | **805.2ms** | 793.1ms / 824.8ms | 3.34x | 25442 | 248.3 MiB | 6406.0 KiB | 370.2ms |
| 6 | **rust** | 20279 | **915.7ms** | 908.9ms / 916.9ms | 3.80x | 22145 | 181.9 MiB | 1426.0 KiB | 111.2ms |

## Release Build Speed

| Rank | Language | LOC | Median Compile | Min / Max | Ratio vs Fastest | LOC/sec | Peak Compiler RSS | Binary Size | Exec Time |
|---:|---|---:|---:|---:|---:|---:|---:|---:|---:|
| 1 | **go** | 12792 | **630.2ms** | 622.6ms / 631.0ms | 1.00x | 20300 | 233.7 MiB | 4122.5 KiB | 134.7ms |
| 2 | **kern** | 20304 | **778.0ms** | 766.9ms / 785.8ms | 1.23x | 26098 | 145.8 MiB | 573.3 KiB | 216.7ms |
| 3 | **blood** | 20485 | **3.110s** | 3.032s / 3.193s | 4.94x | 6587 | 273.2 MiB | 520.2 KiB | 82.9ms |
| 4 | **rust (1-cgu)** | 20279 | **6.996s** | 6.930s / 7.051s | 11.10x | 2899 | 323.2 MiB | 955.9 KiB | 88.7ms |
| 5 | **rust** | 20279 | **8.916s** | 8.896s / 9.057s | 14.15x | 2274 | 320.2 MiB | 955.9 KiB | 103.7ms |
| 6 | **c** | 16185 | **17.241s** | 17.076s / 17.274s | 27.36x | 939 | 240.1 MiB | 489.6 KiB | 79.3ms |
| 7 | **cpp** | 16554 | **17.703s** | 17.682s / 17.707s | 28.09x | 935 | 299.7 MiB | 512.1 KiB | 78.5ms |

## Front-End Check Only (`check`: lex + parse + type/ownership check)

| Language | LOC | Median Check | Min / Max | LOC/sec | Peak Compiler RSS |
|---|---:|---:|---:|---:|---:|
| **kern** | 20304 | **64.5ms** | 64.2ms / 258.0ms | 314846 | 96.4 MiB |
| **blood** | 20485 | **237.0ms** | 235.1ms / 278.7ms | 86424 | 146.0 MiB |

## Kern Internal Phase Breakdown

| Mode | Lex+Parse+Resolve | Ownership Check | Lower (Mono+IR) | Kern IR Opt | Emit LLVM IR | LLVM IR Size | Clang Codegen+Link |
|---|---:|---:|---:|---:|---:|---:|---:|
| **debug** | 42.8ms | 9.5ms | 31.3ms | 2.5ms | 16.4ms | 3.8 MiB | 136.5ms |
| **release** | 41.4ms | 9.4ms | 34.0ms | 119.4ms | 23.1ms | 6.4 MiB | 543.3ms |

