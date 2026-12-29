# Compile-Speed Stress Benchmark

- **Host**: `darwin/arm64` (14 CPUs)
- **Workload (`scale=1`)**: 256 generic/specialized type pairs (`16×16`), 40 16-register 32-branch CFG blocks, 24 24-variant tagged-union evaluators, 120 dense call-DAG functions
- **Runs**: 3 cold-cache compiles per row (median reported)
- **Verified Checksum**: `checksum=12749891652333117353` (identical across all languages & build modes)
- **Toolchains**: c=Homebrew clang version 23.1.8, cpp=Homebrew clang version 23.1.8, rust=rustc 1.99.0 (b940084d7 2026-09-28), go=go version go1.27.5 darwin/arm64, kern=HEAD@b4c1fb2, blood=blood 0.0.26 (#26b18274, store vintage #33f2e756)

## Debug Build Speed

| Rank | Language | LOC | Median Compile | Min / Max | Ratio vs Fastest | LOC/sec | Peak Compiler RSS | Binary Size | Exec Time |
|---:|---|---:|---:|---:|---:|---:|---:|---:|---:|
| 1 | **c** | 16185 | **301.2ms** | 298.6ms / 386.4ms | 1.00x | 53726 | 83.0 MiB | 439.3 KiB | 62.0ms |
| 2 | **go** | 12792 | **449.1ms** | 440.8ms / 880.5ms | 1.49x | 28485 | 140.9 MiB | 3274.2 KiB | 107.5ms |
| 3 | **kern** | 20304 | **594.0ms** | 517.7ms / 683.9ms | 1.97x | 34183 | 103.5 MiB | 933.8 KiB | 71.9ms |
| 4 | **cpp** | 16554 | **860.9ms** | 766.0ms / 903.2ms | 2.86x | 19228 | 139.4 MiB | 1056.9 KiB | 82.8ms |
| 5 | **rust** | 20279 | **1.265s** | 1.038s / 1.503s | 4.20x | 16029 | 182.1 MiB | 1426.1 KiB | 129.4ms |
| 6 | **blood** | 20485 | **1.762s** | 1.728s / 1.801s | 5.85x | 11628 | 253.5 MiB | 1029.5 KiB | 80.1ms |

## Release Build Speed

| Rank | Language | LOC | Median Compile | Min / Max | Ratio vs Fastest | LOC/sec | Peak Compiler RSS | Binary Size | Exec Time |
|---:|---|---:|---:|---:|---:|---:|---:|---:|---:|
| 1 | **go** | 12792 | **1.017s** | 872.7ms / 1.018s | 1.00x | 12582 | 252.8 MiB | 4122.5 KiB | 103.9ms |
| 2 | **kern** | 20304 | **1.263s** | 1.206s / 1.379s | 1.24x | 16072 | 174.9 MiB | 570.6 KiB | 74.9ms |
| 3 | **blood** | 20485 | **4.369s** | 4.089s / 4.514s | 4.30x | 4689 | 375.4 MiB | 487.6 KiB | 69.8ms |
| 4 | **rust (1-cgu)** | 20279 | **8.336s** | 8.155s / 8.414s | 8.20x | 2433 | 324.5 MiB | 956.0 KiB | 107.1ms |
| 5 | **rust** | 20279 | **10.823s** | 10.240s / 11.525s | 10.65x | 1874 | 327.8 MiB | 956.0 KiB | 76.7ms |
| 6 | **c** | 16185 | **22.045s** | 20.855s / 22.773s | 21.68x | 734 | 265.4 MiB | 489.6 KiB | 71.9ms |
| 7 | **cpp** | 16554 | **22.286s** | 20.374s / 26.547s | 21.92x | 743 | 307.3 MiB | 512.4 KiB | 67.3ms |

## Front-End Check Only (`check`: lex + parse + type/ownership check)

| Language | LOC | Median Check | Min / Max | LOC/sec | Peak Compiler RSS |
|---|---:|---:|---:|---:|---:|
| **kern** | 20304 | **100.4ms** | 96.6ms / 378.6ms | 202332 | 96.6 MiB |
| **blood** | 20485 | **260.9ms** | 255.6ms / 645.6ms | 78505 | 151.6 MiB |

## Kern Internal Phase Breakdown

| Mode | Lex+Parse+Resolve | Ownership Check | Lower (Mono+IR) | Kern IR Opt | Emit LLVM IR | LLVM IR Size | Clang Codegen+Link |
|---|---:|---:|---:|---:|---:|---:|---:|
| **debug** | 42.3ms | 20.9ms | 39.6ms | 2.9ms | 28.7ms | 3.8 MiB | 272.8ms |
| **release** | 65.1ms | 14.9ms | 28.7ms | 172.4ms | 80.2ms | 6.5 MiB | 686.5ms |

