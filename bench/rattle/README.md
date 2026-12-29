# Rattle benchmarks (`anthropics/rattle`)

These 13 self-contained `#![dialect(Rust)]` Rattle crates implement the exact
same workloads and checksums defined in `bench/PROTOCOL.md` and
`bench/CHECKSUMS.md`.

## Running on `x86_64` Linux

Upstream `anthropics/rattle` targets `x86_64` Linux (ELF + AVX2 + formal
`x86-model`). On macOS or `arm64`, `bench/harness` and `bench/compile_stress`
automatically detect the host platform and skip Rattle cleanly.

On an `x86_64` Linux host with a built `anthropics/rattle` checkout:

```bash
export RATTLE_ROOT=/path/to/rattle
export RATTLE_BIN="$RATTLE_ROOT/build/rattle"
go run ./bench/compile_stress -scale=1 -runs=3 -langs=c,cpp,rust,go,kern,blood,rattle
go run ./bench/harness -runs=5 -lang=c,cpp,rust,go,kern,blood,rattle
```
