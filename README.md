<h1 align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/brand/kern-logo-dark.svg">
    <img src="docs/brand/kern-logo.svg" width="300" alt="kern">
  </picture>
</h1>

<p align="center">
  <strong>Systems programming with explicit ownership and compiler-checked cost budgets.</strong>
</p>

<p align="center">
  <a href="#installing">Install</a> ·
  <a href="#building">Build a ray tracer</a> ·
  <a href="examples/README.md">26 examples</a> ·
  <a href="#benchmarks">Benchmarks</a> ·
  <a href="docs/INDEX.md">Documentation</a>
</p>

kern is an experimental systems language with Go-inspired syntax, no garbage
collector, and no lifetime annotations. Run a program in the interpreter or
compile it to native code through LLVM. Ask the compiler where a value moves,
which lines can allocate, and why a bounds check survived optimization.

## Same output, one new allocation site

Pick a function you care about. Commit a [baseline](examples/gate/kern.gate.json)
for it and the code it calls. Now `kern gate` can fail CI when a change adds
an allocation site anywhere along that path.

The [checksum example](examples/gate/gate.kern) adds up selected samples and
saves each result in a vector. What happens if we reserve space up front?

```diff
 func checksum(xs: view[]u64, idx: view[]usize, sums: edit[Vec[u64]]) -> u64 {
     s := fold(xs, idx)
+    sums.reserve(8usize)
     sums.push(s)
     return s
 }
```

Both versions print the same two checksums, `16` and `2`. In the edited
project, `kern gate --human` exits with status 2 and points to the new line.

```text
gate.kern:1346-1366: error [GATE_REGRESSION rule 7.7]:
root `gate.checksum` has 2 allocation sites, baseline 1:
gate.checksum 36:5 `sums.reserve(8usize)`
```

**Did we make it slower?** Reserving space could reduce how often the vector
grows. The gate counts places that *can* allocate. You still need a benchmark
to measure speed.

The same baseline catches changes inside `fold`, the helper that reads
`xs[idx[i]]`. The loop proves `i` is in range for `idx`. The value it finds
there could still be out of range for `xs`, so kern keeps one
[runtime bounds check](docs/bounds-checks.md).

## Installing

The compiler includes the interpreter, standard library, and both runtimes.
The examples below assume a [checkout of this repository](https://github.com/dshills/kern)
with `kern` on your `PATH`.

**From source** with Go 1.25 or newer, run these commands from the repository root.

```bash
go build -o ./kern ./cmd/kern
export PATH="$PWD:$PATH"
kern run examples/hello/hello.kern
```

You should see `hello, kern`. The interpreter needs no external toolchain.

**With Go** you can also install the latest tagged compiler directly.

```bash
go install github.com/dshills/kern/cmd/kern@latest
```

**Prebuilt binaries** target macOS and Linux on arm64 and x86-64. Download your
archive and `SHA256SUMS` from [Releases](https://github.com/dshills/kern/releases).
For [v0.3.0](CHANGELOG.md) on Apple silicon, verify the archive before unpacking it.

```bash
grep '  kern-v0\.3\.0-darwin-arm64\.tar\.gz$' SHA256SUMS | shasum -a 256 -c - &&
  tar -xzf kern-v0.3.0-darwin-arm64.tar.gz &&
  export PATH="$PWD/kern-v0.3.0-darwin-arm64:$PATH" &&
  kern --version
```

## Building

Native builds require Clang and, on Linux, glibc 2.34 or newer. Try
[`kray`](examples/kray/kray.kern), a ray tracer written in kern. It uses SIMD
for vector math and an atomic counter to hand out rows to worker threads.

```bash
kern build --opt=release -o kray examples/kray/kray.kern
./kray -w 1080 -h 432 -s 3 scene.ppm
```

![Three reflective spheres on a checkerboard floor, rendered by kray](docs/images/kray.png)

The image above is the output of that command, converted to PNG. Run `./kray`
without arguments to compare the same small scene rendered with one thread
and four, then see it in your terminal.

For a multi-file project, pass the entry file. kern looks for the nearest
ancestor `kern.mod` and uses its directory as the project root, falling back
to the working directory. An `import "lib"` loads module `lib` from
`<root>/lib/`. The manifest can be empty or hold JSON such as
`{"entry":"app.kern","output":"app"}`. With an entry set, `kern run` and
`kern build` work without filenames. Flags override manifest settings.

**Bare metal** builds also need `ld.lld`. The supplied boards target QEMU's
AArch64 `virt` and x86-64 `q35` machines. Use `qemu-system-aarch64` or
`qemu-system-x86_64` to run the images. See the [porting guide](docs/freestanding-porting.md).

## Ownership you can read

In safe kern, a function can read a value with `view`, change it with `edit`,
or take ownership with `own`. The [vector example](examples/vector/vector.kern)
uses a `with` block to show exactly how long it can edit each element.

```kern
func double_all(v: edit[Vec[u64]]) {
    n := v.len()
    i := 0usize
    while i < n {
        with e := v.at(i) { e = e * 2u64 }
        i = i + 1usize
    }
}
```

The caller still owns the vector. The element access ends at the closing
brace. Safe code can't stash that access in a struct or return a view of a
local variable. The [projection rules](docs/ownership.md#rule-534--elision-permission-release-escape-and-multi-access-rules)
let `at` return access to an element because the vector is its only `view`
or `edit` parameter.

That choice shapes data structures. The [B-tree](examples/btree/) stores
checked handles to nodes in a pool. The [expression tree](examples/arena_ast/)
allocates nodes in an arena. Both use library types.

Ordinary integer addition, subtraction, and multiplication trap on overflow
even in release builds. For recoverable allocation failures, operations such
as `Vec.try_reserve` return `Err(OutOfMemory)`. Raw pointer operations and
foreign calls require `unsafe`. See the [standard library audit](docs/unsafe-audit.md)
for the assumptions those operations rely on.

## Put the compiler in code review

From the repository root, inspect the original checksum program and compare
it with the committed baseline.

```bash
(cd examples/gate && kern run && kern gate --human)
kern show-reach --opt=release --root=gate.checksum examples/gate/gate.kern
kern show-bounds-checks examples/gate/gate.kern
```

The first command passes on the original. Try the one-line change above in a
copy of [`examples/gate`](examples/gate/README.md) and run the gate there.
If you accept the change, `kern gate --update` writes a new baseline to review
alongside the code.

A function can declare `budget { allocations 0 }` directly, as the
[gzip codec](examples/kzip/kzip.kern) does. [`kern gate`](docs/cost-gate.md)
follows calls too. It tracks copies, unsafe operations, foreign calls, and
indirect calls alongside allocation sites and bounds checks. A call into C
counts as a foreign call. What happens inside C is outside the analysis.

### Commands

The compiler's [JSON API](tools/agent-api/schema.md) lets editors, scripts,
and coding agents use the same analysis. File arguments select schema `0.6`
in v0.3.0. JSON requests can select versions `0.2` through `0.6`. For readable
diagnostics, try `kern check --human examples/vector/vector.kern`.

| Command | What you get |
| --- | --- |
| `check` | Type and ownership checks including `*_test.kern` files. Diagnostics include a code, rule number, message, and a fix when available. |
| `explain-ownership --line=N` | Ownership state, accesses, and drop points at a line. |
| `show-layout`, `show-copies`, `show-allocations` | Field offsets and sizes, deep copies, and allocation sites. |
| `show-bounds-checks`, `show-effects` | Proofs, reasons checks remain, side effects, and possible traps. |
| `show-reach`, `gate` | Inspect a function and its callees or compare their costs with a baseline. |
| `format`, `apply-structured-edit` | Format source (`-w` to write) or apply a semantic edit from a JSON request. |
| `run`, `build`, `debug` | Interpret, compile, or launch LLDB with the `kern-own` ownership command. |
| `emit-ir`, `emit-asm` | Inspect kern's semantic IR or the LLVM IR emitted by the backend. |
| `test` | Compare tests across the interpreter and native builds. |
| `lsp` | Start the [language server](docs/editors.md) for diagnostics, hover, navigation, and refactoring. |
| `version`, `help` | Inspect the compiler version and supported schemas or list commands. |

### Tests

```bash
(cd examples/testing && kern test --human)
```

By default, `kern test` runs each test in debug and release on both engines.
The [stack tests](examples/testing/stack/stack_test.kern) check the values
that come back from a pop and the trap that occurs when the stack is empty.

```kern
//! expect: trap overflow
func test_pop_empty() {
    s := New()
    print_u64(s.Pop())
}
```

Put `test_` functions in `*_test.kern` files. Use `expect(condition)` for
assertions, `//! prop:` for property tests with shrinking and replay, and
`//! det_sched:` to explore repeatable thread schedules in the interpreter.
See the [test runner specification](specs/test-command/SPEC.md).

## Benchmarks

On an Apple M1 Pro, kern checked **20,304 generated lines in 64.5 ms**
and built a release binary in **778 ms**. The [December 2026 study](docs/reports/m1-pro-2026-12-29/)
compared six languages. All 13 runtime workloads agreed on checksums, and
all three failure cases matched. [Rattle](bench/rattle/README.md) requires
x86-64 Linux with AVX2, so this Mac run has no Rattle results.

### Compile time

| [Generated program](docs/reports/m1-pro-2026-12-29/COMPILE_SPEED.md) | kern | Blood |
| --- | ---: | ---: |
| Check | 64.5 ms | 237.0 ms |
| Debug build | 241.1 ms | 805.2 ms |
| Release build | 778 ms | 3,110 ms |

Each time is the median of three runs. These were clean application builds.
kern could reuse its compiled C runtime, and Blood's object cache was disabled.
kern's release build took about a quarter of Blood's time. In a single
checksum run of each release binary, Blood finished in **82.9 ms** and kern
in **216.7 ms**.

### Runtime throughput

Across [13 workloads in ten paired rounds](docs/reports/m1-pro-2026-12-29/REPORT.md),
kern delivered about **1.26× Blood's throughput** by geometric mean. The
[95% confidence intervals](docs/reports/m1-pro-2026-12-29/README.md#release-throughput)
favored kern on nine workloads and Blood on two. The write-ahead log and
packet parser were too close to call.

Nine workloads reached at least 90% of the throughput of the faster C or Rust implementation.
The vector and lock-free queue missed that target. The hash table and arena
syntax tree were inconclusive. Twelve stayed within 10% of the smaller
C or Rust peak memory footprint. The B-tree
used **1.23×** C's peak memory with [checked handles](docs/decisions/ADR-014-release-handle-width.md).

**What changed in the two workloads where Blood led?** We revised the
benchmark programs and reran just those two workloads. The compiler and
standard library stayed the same. The average above excludes these reruns.

| Benchmark change | Throughput gain over original kern | Revised kern / Blood (95% interval) |
| --- | ---: | ---: |
| [Queue](docs/reports/m1-pro-2026-12-29/README.md#queue-follow-up) · time the same 4,096 pops with fewer counter writes | +32.5% | 1.224× (1.136–1.319) |
| [Hash table](docs/reports/m1-pro-2026-12-29/README.md#hash-table-follow-up) · skip redundant growth checks during resize | +4.9% | 1.000× (0.991–1.009) |

**How close is vector performance to C now?** In a separate
[M1 Pro follow-up](docs/reports/m1-pro-2026-12-29/README.md#vector-follow-up),
changing how `Vec` grows and how the benchmark samples pushes took kern
from **83% to 111% of C's throughput**. With per-push timing removed from
both programs, the library change alone took kern from **69% to 98%**.

### Other studies

- On an M4 Pro, [all 13 workloads met the throughput target](docs/reports/quiet-host-2026-10-31.md)
  after extra rounds on four workloads. A [busier five-round run](bench/REPORT.md)
  left 12 inconclusive. See also the [earlier compile results](bench/COMPILE_SPEED.md).
- In the [second coding-agent suite](bench/agent/REPORT.md), agents completed
  100/100 trials with structured tools and 90/100 with text diagnostics.
  Structured tools won **1 of 10 tasks** under the [revised scoring rule](docs/reports/agent-metric-revision.md),
  short of the required 8.

To run the current benchmarks, review the [protocol](bench/PROTOCOL.md) and
[toolchains](bench/toolchain.lock). These commands save both reports in a
fresh directory.

```bash
out=$(mktemp -d)
go run ./bench/harness -runs 10 -max-load 3.5 -load-wait 5m -out "$out/REPORT.md"
go run ./bench/compile_stress -scale=1 -runs=3 -out "$out/COMPILE_SPEED.md"
echo "$out"
```

## Explore the project

| Start with | What to look for |
| --- | --- |
| [Example programs](examples/README.md) | A [Lisp interpreter](examples/klisp/), a [disk-backed B+ tree](examples/kdb/), an [AWK implementation](examples/kawk/), and a [kern parser written in kern](examples/selfhost_parser/). |
| [Standard library](docs/stdlib.md) | UTF-8 and formatting in `std/str`, borrowed lookups and iteration in `std/map`, plus `std/io`, `std/json`, `std/process`, `std/time`, `std/sync`, `std/mem`, `std/net`, `std/signal`, `std/rand`, `std/regex`, and `std/prop`. |
| [Compiler](compiler/) and [runtime](docs/runtime.md) | The Go implementation, reference interpreter, LLVM backend, and hosted and freestanding C runtimes. |
| [Capabilities](docs/capabilities.md) | Supply a fake clock for tests or restrict a module's access to host facilities and `unsafe`. |
| [Documentation index](docs/INDEX.md) | The language specification, ownership reference, 17 architecture decisions, and engineering reports. |

To test the compiler itself, run `go test ./... -timeout 20m`. The suite
compares interpreter and native results. Freestanding tests can skip when
QEMU is missing. [Linux CI](.github/workflows/ci.yml) tests x86-64 and
arm64 and runs sanitizers on x86-64 for pull requests and pushes to `main`.
The separate [macOS workflow](.github/workflows/macos.yml) runs nightly,
on release-candidate tags and on demand. Both platforms set
`KERN_REQUIRE_QEMU=1` for the full suite.

## Versioning and stability

kern is a research implementation. The [language specification](specs/initial/AI_Native_Systems_Language_SPEC.md)
is a v1.0 candidate and may still change.

- Releases follow [Semantic Versioning](https://semver.org/spec/v2.0.0.html)
  in the 0.x series. Minor releases may change the language, standard library,
  CLI, or machine API. Patch releases aim to preserve compatibility.
- [Diagnostic codes](spec/rules.lock) are frozen to rule numbers. A code is
  never reused for a different rule. The [changelog](CHANGELOG.md) records
  every change to the lockfile and any dropped API versions.
- `kern version` lists the API versions the binary supports in
  `result.schema_versions`. Requests receive responses in the requested version.

[Release guide](docs/releasing.md) · [MIT license](LICENSE)
