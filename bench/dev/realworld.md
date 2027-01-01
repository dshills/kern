# Real-World Kern Dev Benchmark Suite

`bench/dev/realworld.py` runs four practical, end-to-end compiler and developer-loop workloads in disposable scratch directories using Python 3.9+ (standard library only, Linux and macOS).

## Workloads

| Workload | What it measures | Verification on every build / cycle |
|---|---|---|
| `selfhost` | Kern compiling itself (`selfhost/main.kern`) in `check`, `debug`, and `release` modes | `check` JSON `ok` with zero diagnostics; every built `debug`/`release` compiler executes `--version` and `check` on a scratch `.kern` probe; asserts no `kern-llvm-v1` cache leak |
| `krg-release` | Clean `--opt=release` build of real `tools/krg` in a disposable copy | Executes every built `krg` binary across 6 deterministic search queries (literal, case-folded, regex, `.gitignore` tree search, positive/negative `-g` glob search, absent-pattern exit `1`) and asserts identical combined SHA-256 across all builds |
| `krg-edit-test` | Persistent `kern dev --stdio --affected` fail/repair cycle (native by default) on real `tools/krg/literal.kern` (`krg.ascii_lower`) with varying **newline shifts** on every edit | Verifies cold initial full run, clean compile + selected engine failure + affected omission on fail edits, clean pass + affected omission on repair edits, `binary_reused == false`, nonzero `line_delta` on every transition, and object/support cache counts |
| `go-kern` | Matched Go and Kern generated compile-stress programs (`bench/dev/realworld_gen.py`, ported from `bench/compile_stress/gen.go`) in paired alternating `debug` and `release` rounds | Uses isolated pre-warmed stdlib/runtime caches (`GOCACHE` for Go with a unique module per build; `XDG_CACHE_HOME` for Kern with no `--cache`); executes **every** Go and Kern binary and checks the exact runtime checksum (`checksum=12749891652333117353` at `--scale 1`) |

## Quick Usage

List workloads:

```sh
python3 bench/dev/realworld.py --list
```

Full suite (default: 1 warmup, 5 measured rounds) saving reusable raw JSON, flat CSV, and Markdown summary to a private scratch path:

```sh
python3 bench/dev/realworld.py \
  --compiler /abs/path/to/dist/bootstrap/kern-self \
  --label m4-pro-main \
  --json /tmp/kern-bench/m4-pro.json \
  --csv /tmp/kern-bench/m4-pro.csv \
  --markdown /tmp/kern-bench/m4-pro.md
```

Fast per-workload quick smoke runs (`--quick` sets `--rounds 1 --warmups 1`):

```sh
python3 bench/dev/realworld.py --workloads selfhost --quick
python3 bench/dev/realworld.py --workloads krg-release,krg-edit-test --quick
python3 bench/dev/realworld.py --workloads go-kern --quick --go /abs/path/to/go
```

Explicit compiler, Clang, Go, and `KERN_ROOT` paths (useful for transferred kits or relocated binaries):

```sh
python3 bench/dev/realworld.py \
  --compiler /abs/path/to/kit/bin/kern \
  --clang /abs/path/to/clang \
  --go /abs/path/to/go \
  --scratch /tmp/kern-bench-scratch \
  --json /tmp/kern-bench/linux.json
```

Compare or summarize previously saved raw JSON reports without re-running benchmarks:

```sh
python3 bench/dev/realworld.py --summary /tmp/kern-bench/linux.json /tmp/kern-bench/m1.json
```

## Raw Report Format

Reports written with `--json` use `schema_version: 1` and include:

- Host metadata (`system`, `release`, `machine`, `cpu`, `cpu_count`, `python_version`) and repo `git_rev` / `git_dirty`
- Exact resolved toolchain paths, versions, Kern compiler SHA-256, effective `kern_root`, and whether `dist/bootstrap/kern-runtime-release.obj` is present
- Every warmup and measured sample in nanoseconds (`elapsed_ns` / `compile_ns`, `verify_ns` / `exec_ns`), binary size, SHA-256 / checksum, runtime cache entry counts, and `krg-edit-test` object hits, units, omitted test counts, and line deltas
- Precomputed min/median/max summaries

Use `--csv PATH` for one flat row per measured sample across all selected workloads.

## Methodology & Limitations

- **Runtime cache state**: By default, `selfhost` and `krg-release` use an isolated `XDG_CACHE_HOME` inside scratch (populated on warmup if the shipped `kern-runtime-release.obj` does not match the active Clang) while never passing `--cache`, so 100% of Kern source compiles fresh every run. Pass `--fresh-runtime-cache` to measure an empty `XDG_CACHE_HOME` on every measured build.
- **Worker verification**. Set `KERN_LLVM_WORKER` to the absolute path of the matching helper and pass `--require-llvm-worker` with `krg-edit-test`. The initial build, warmups and measured edits must each compile at least one program unit and the worker must emit every changed program unit. C runtime support is counted separately. The default permits Clang fallback.
- **Newline-shifted incremental edits**: `krg-edit-test` applies body-local edits inside `krg.ascii_lower` in `tools/krg/literal.kern` with strictly different line counts on fail (`+4..+6` lines) vs repair (`+1..+3` lines). This intentionally shifts line tables and downstream spans in `literal.kern`, so object reuse reflects realistic editing rather than fixed-offset literal swaps. Top-level edits outside function bodies are not covered by this workload.
- **Go/Kern matching**: `go-kern` isolates `GOCACHE`, `GOPATH`, `GOMODCACHE`, and `GOENV` inside scratch with `GOTOOLCHAIN=local` (zero network access). Go stdlib (`fmt`, `os`) and Kern C runtime (`std/io`) are pre-warmed once before paired alternating builds. It measures single-package cold builds; multi-module incremental Go vs Kern builds are out of scope.
- **Single-host timing noise**: Wall-clock timings use `time.perf_counter_ns()` and are sensitive to thermal state, background load, and Clang version/SDK differences across hosts. Prefer `--rounds 5` (or higher) on quiet machines for published comparisons.
- **Python 3.9 & OS scope**: Tested with standard-library Python 3.9+ constructs on macOS; Linux and M1 runs should be verified on their target hosts.

## Clean compiler rebuild comparison

Run `python3 -B bench/dev/compiler_rebuild.py --compiler dist/bootstrap/kern-self`
from the repository root. This separate benchmark pairs the Go bootstrap
compiler in `cmd/kern` with a self-build of `selfhost/main.kern`. The
implementations differ in scope and code size. For a matched application
use `realworld.py --workloads go-kern`.

The benchmark precompiles the Go standard dependencies into an isolated
cache. Each Go build gets an independent copy of that cache and uses
the seed flags from `scripts/bootstrap.sh`. Kern shares a private runtime
cache and builds release code without application object caching. After
one warmup pair, build order alternates for five pairs by default.
Cache preparation, digest checks, version checks and compiling a small
probe with each new compiler are outside the timed interval. Unstable
binary digests within either series fail the run.

## Testing in memory on Apple silicon

Build the [optional runner](../../docs/dev.md#in-memory-tests) and set
`KERN_DEV_JIT` to its absolute path. Add `--test-engine jit` to
`realworld.py --workloads krg-edit-test` to repeat the same shifted-line
edit protocol with in-memory linking. JSON records the engine and CSV
uses `dev-affected-jit`. Older reports without this field describe the
native engine. The harness verifies the engine of every failed run.
Use `jit_tests.py` to interleave the two engines and check parity across
different suite sizes, unchanged reruns, expected traps and properties.
