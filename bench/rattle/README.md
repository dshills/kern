# Rattle benchmarks (`anthropics/rattle`)

These 13 self-contained `#![dialect(Rust)]` Rattle crates implement the exact
same workloads and checksums defined in `bench/PROTOCOL.md` and
`bench/CHECKSUMS.md`.

## Running on `x86_64` Linux

Upstream `anthropics/rattle` targets `x86_64` Linux (ELF + AVX2 + formal
`x86-model`). On macOS or `arm64`, `bench/harness` and `bench/compile_stress`
automatically detect the host platform and skip Rattle cleanly.

On an `x86_64` Linux host, follow the [upstream bootstrap instructions](https://github.com/anthropics/rattle/blob/main/rattle/README.md#building-from-source).
Set `RATTLE_ROOT` to the `rattle` subdirectory containing `bootstrap.sh`.
Build the library code once before timing either benchmark.

```bash
export RATTLE_ROOT=/path/to/checkout/rattle
export RATTLE_BIN="$RATTLE_ROOT/build/rattle"
(cd "$RATTLE_ROOT" && bazel build --output_groups=code //library/{core,os,access,heap,global,alloc,std})
go run ./bench/compile_stress -scale=1 -runs=3 -langs=c,cpp,rust,go,kern,blood,rattle
go run ./bench/harness -runs=5 -lang=c,cpp,rust,go,kern,blood,rattle
```

Both drivers use `build --unproved` to skip proof checking. The compile
benchmark records Rattle's default development build in the debug table
and `-O3` in the release table. The runtime suite uses `-O3` for every
Rattle row. The older harness omitted `-O3` and labeled the development
build as release.
