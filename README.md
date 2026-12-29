# kern

kern is an experimental, AI-first systems programming language with a Go-inspired
surface, Rust-class memory and concurrency safety for safe code, no garbage
collector and a runtime small enough for freestanding targets. The compiler is
written in Go and emits LLVM IR; programs run natively through clang, or in a
reference interpreter that serves as the behavioural oracle for the backend.

The central design decision: **safe code has no first-class references.**
Temporary access to a value is second-class (a parameter convention or a
lexically scoped `with` binding) and can never be stored, captured or returned.
That removes lifetime annotations by removing the values that would need them.
Arenas, pools, handles and synchronisation are library types built on one
ownership mechanism, not type-system features.

This repository is a research implementation. The specification is a v1.0
candidate; the standard library covers the thirteen benchmark workloads plus
strings, hash maps, file I/O, JSON and child processes, every library
prerequisite of self-hosting (`docs/decisions/ADR-013-self-hosting.md`).

## A taste

```text
module vector

struct Stats { count: usize; total: u64; max: u64 }

func stats(v: view[Vec[u64]]) -> Stats {
    s := Stats { count: v.len(), total: 0u64, max: 0u64 }
    for x in v.as_view() {
        s.total = s.total + x
        if x > s.max { s.max = x }
    }
    return s
}

func double_all(v: edit[Vec[u64]]) {
    n := v.len()
    i := 0usize
    while i < n {
        with e := v.at(i) { e = e * 2u64 }
        i = i + 1usize
    }
}

func main() -> u64 {
    v := Vec[u64].new()
    v.push(1u64)
    v.push(2u64)
    double_all(v)
    s := stats(v)
    return s.total + u64(s.count) + s.max
}
```

`view` and `edit` are the two access conventions; `own` moves. Integer
arithmetic traps on overflow in every build, every index is bounds-checked
unless the compiler records a proof that removes the check, and a trap is
observable only as termination with a structured `TrapInfo` record. Errors a
program is expected to handle are values instead: running out of memory is
`Err(OutOfMemory)` from the allocator, from `Pool` and `Arena`, and from the
`try_` forms of `Box`, `Vec` and `String` (`try_new`, `try_reserve`,
`try_push`, `try_extend`, ...), and an append into reserved capacity never
allocates, so code that must survive allocation failure has no trap path for
it (`docs/ownership.md` rule 5.6.4).

## What is here

| Area | Where | Notes |
|---|---|---|
| Documentation | `docs/INDEX.md` | Map of authoritative specifications, ADRs, guides, and historical reports |
| Specification | `specs/initial/AI_Native_Systems_Language_SPEC.md`, `spec/` | Grammar (`grammar.ebnf`), type system, memory model, formatting, and `rules.lock` freezing every diagnostic code to its rule number |
| Language reference | `docs/ownership.md` | Normative restatement of the ownership rules, one rule per diagnostic code |
| Decisions | `docs/decisions/ADR-*.md` | Seventeen architecture decision records with the alternatives considered |
| Compiler | `compiler/` | Lexer and parser, resolver, parallel ownership/type checker, lowering to semantic IR, parallel IR validation and optimizer passes (inliner, loop bounds-check hoisting, proof pass), analyses behind `show-*` commands, declared budgets and per-module capabilities, parallel-CGU / SSA LLVM text backend, interpreter (with deterministic concurrency scheduler), formatter, incremental driver, language server |
| Capabilities | [docs/capabilities.md](docs/capabilities.md) | Compile-time capability injection (`capability`/`needs`/`provide`, Rule 6.10) and per-module `kern.mod` capability & `unsafe` restrictions (`caps`, Rule 6.9) |
| Standard library | `std/` ([docs/stdlib.md](docs/stdlib.md)) | Implicitly imported prelude (`Box`, `Vec`, `Pool`, `Arena`, `Shared`, `Mutex`, `Condvar`, `Atomic`, scoped threads, fallible `try_*` allocation, raw pointers, numeric/SIMD intrinsics) and 13 modules (`str`, `map`, `io`, `json`, `process`, `time`, `sync`, `mem`, `net`, `signal`, `rand`, `regex`, `prop`), written in kern over audited `unsafe` blocks (`docs/unsafe-audit.md`) |
| Runtimes | `runtime/hosted/`, `runtime/freestanding/` | A small C runtime for Linux/macOS, and a freestanding one for bare-metal x86-64 and AArch64 images that boot under QEMU |
| Machine API | `tools/agent-api/schema.{json,md}` | JSON request/response schema for every command, with stable diagnostic codes and machine-applicable fixes |
| Tests | `tests/` | Positive, negative and adversarial fixtures (one rejecting fixture and one accepting twin per rule), trap fixtures, concurrency and FFI fixtures, freestanding images |
| Benchmarks | `bench/` | Thirteen execution workloads in C, C++20, Rust, Go, kern, Blood and Rattle (`bench/PROTOCOL.md`, `bench/REPORT.md`), plus the synthetic compile-speed stress suite (`bench/compile_stress`, `bench/COMPILE_SPEED.md`) |
| Examples | `examples/` ([examples/README.md](examples/README.md)) | 26 programs: core data structures, self-hosting lexer and parser, runtime apps (`kq`, `kvstore`, `ksearch`, `supervise`, `httpd`), showcases (`klisp`, `ksort`, `kzip`, `kcache`, `kray`), and extended stress tests (`kdb`, `kvm`, `kpass`, `ksim`, `ksum`, `kawk`, `gate`) |
| Reports | `docs/reports/`, `docs/security-review.md` | One engineering report per phase and per change since, with its measurements; the security review |
| Runtime reference | `docs/runtime.md`, `docs/freestanding-porting.md`, `docs/decisions/ADR-017-runtime-architecture.md` | What runs under a program: startup and exit, the standard streams, traps and backtraces, threads, memory checks, every environment variable and build option, and every runtime entry (generated from the headers); how to bring the freestanding runtime to a board; why the runtime has the shape it has (`docs/reports/runtime-summary.md`) |
| Releases | `CHANGELOG.md`, `docs/releasing.md` | What each release contains and how one is made |

## Installing

The current release is **v0.3.0** (`CHANGELOG.md`). The `kern` binary is
self-contained: the standard library and both runtimes are built into it.
Native builds need `clang` (the hosted runtime is compiled and linked with
it; the compiled runtime is kept under the user cache directory,
`kern/runtime`, one object per configuration, and `KERN_NO_RUNTIME_CACHE=1`
turns that off) and, on Linux, glibc 2.34 or newer (`std/process` starts
children with its `posix_spawn_file_actions_addclosefrom_np`); freestanding
images need `ld.lld`, and running them needs `qemu-system-x86_64` /
`qemu-system-aarch64`. The interpreter needs nothing else. Linux and macOS
are supported, on x86-64 and arm64; Windows is not.

**From a release archive.** Download the archive for your platform and
`SHA256SUMS` from the
[releases page](https://github.com/dshills/kern/releases), check it, unpack
it, and put `kern` on your `PATH`:

```bash
shasum -a 256 -c SHA256SUMS --ignore-missing
```

```bash
tar -xzf kern-v0.3.0-darwin-arm64.tar.gz && sudo install kern-v0.3.0-darwin-arm64/kern /usr/local/bin/
```

**With Go** (1.25 or newer):

```bash
go install github.com/dshills/kern/cmd/kern@latest
```

**From source**, in a clone of this repository:

```bash
go build ./cmd/kern
```

`kern --version` prints the version, commit, Go toolchain and platform;
`kern version` gives the same as one JSON response, with the machine-API
schema versions the binary answers.

## Building

The examples below run in a clone of this repository, with `kern` on your
`PATH` (or as `./kern` after building from source). Run a program in the
interpreter (the debug configuration by default):

```bash
kern run examples/hello/hello.kern
```

which prints `hello, kern`. A program's `main` may return an integer, which
becomes the exit status: `kern run examples/vector/vector.kern` prints
nothing and exits with its result, 21.

Build a release binary:

```bash
kern build --opt=release -o vector examples/vector/vector.kern
```

Name only the entry file: the modules it imports are found under the project
root. `import "lib"` is the `.kern` files of `<root>/lib/`, each declaring
`module lib`; the root is the nearest ancestor directory of the entry file
holding a file named `kern.mod`, else the working directory. `kern.mod` may be
empty, or hold a JSON object with `entry` (the file or files to start from),
`opt`, `env`, `target`, `output`, and `caps` (per-module `unsafe` and host
capability restrictions; [docs/capabilities.md](docs/capabilities.md)), so
that a project runs and builds with no arguments; a flag always overrides the
manifest. For a two-module program:

```text
proj/kern.mod            {"entry": "app.kern", "output": "app"}
proj/app.kern            module app  /  import "lib"  /  ... lib.Twice(21u64) ...
proj/lib/lib.kern        module lib  /  func Twice(x: u64) -> u64 { return x * 2u64 }
```

```bash
cd proj && kern run && kern build
```

Check a file and read the diagnostics as text rather than JSON:

```bash
kern check --human examples/btree/btree.kern
```

## Commands

Every command other than `run`, `build`, `debug`, `test`, `gate`, `lsp` and `version` reads one JSON request on
standard input (or takes files on the command line) and writes one JSON response
on standard output; `--human` renders the response as text. The schema is in
`tools/agent-api/schema.md`. A request names its `schema_version`: 0.6, the
current one, which adds `show-reach`; 0.5, whose `show-bounds-checks` entries
say why each runtime-checked bounds check is not proven (`reason`, and a
`hint` naming a rewrite the proof rules accept); 0.4, answered without
`reason` and `hint`, whose `show-effects`
entries list the trap kinds a function may raise (`trap_kinds`, so a caller
can check that code cannot trap `oom`); 0.3, answered also without
`trap_kinds`; or 0.2, answered also without the diagnostics' `message`.
Files on the command line get 0.6.

| Command | What it does |
|---|---|
| `check` | Parse, resolve, type-check and ownership-check, the program's test files (`*_test.kern`) included; diagnostics carry a code, a rule number, a one-sentence message and, where one exists, a machine-applicable fix |
| `format` | Canonical formatting (`spec/format.md`): idempotent and diagnostic-preserving; `-w`/`--write` formats files in place |
| `emit-ir`, `emit-asm` | The semantic IR, or the LLVM IR the backend produces |
| `explain-ownership` | For a span or `--line=N`: each place's ownership state, drop point and accesses |
| `show-layout` | Exact sizes, alignments and field offsets for the target |
| `show-copies`, `show-allocations`, `show-bounds-checks`, `show-effects` | Where deep copies, heap allocations, runtime bounds checks and side effects occur, each labelled `proven`, `runtime-checked`, `assumed-unsafe`, `estimated` or `unknown` |
| `show-reach` | For each `--root=NAME`: what the function can reach, and the allocation sites, runtime bounds checks, copies, unsafe operations, foreign calls and calls through a function value in that code, with a label that says whether the counts are complete ([docs/cost-gate.md](docs/cost-gate.md)) |
| `gate` | Compare the program with `kern.gate.json`, the committed record of what its roots cost, and fail when a count has grown; `--update` writes the record, `--opt=`, `--root=NAME`, `--baseline=PATH`, `--human` ([docs/cost-gate.md](docs/cost-gate.md)) |
| `apply-structured-edit` | Apply a semantic edit from the machine API and return the new source |
| `run` | Execute in the reference interpreter; `--opt=debug\|release`, `--env=hosted\|freestanding`, `--stack-bytes=N` (65,536 to 1,073,741,824), `--backtrace`, `--test-hooks` |
| `build` | Produce an executable or freestanding image; `--debug` emits DWARF line tables and local/parameter variable debug info; `--stack-bytes=N` (or `stack_bytes` in `kern.mod`) gives spawned threads and `main` a stack of N bytes, which `KERN_STACK_BYTES` overrides when the program runs; `--backtrace` makes a trap list the functions on the stack after its record (`KERN_BACKTRACE=1` or `0` decides it at run time); a debug build checks every `free` and `realloc` of the system allocator against its table of live blocks, and run with `KERN_ALLOC_REPORT=1` it reports its allocations when the program ends; a freestanding build takes `--board=<file.c>` (a board file in place of the QEMU default), `--linker-script=<file.ld>`, `--startup=<file.S>`, `--heap-bytes=N` and `--stack-bytes=N` for its one stack (also the `kern.mod` keys `board`, `linker_script`, `startup`, `heap_bytes`, `stack_bytes`) |
| `debug` | Build with debug info and launch lldb with a `kern-own` command that shows ownership state at the current line |
| `test` | Run the program's tests in the interpreter and natively, in debug and release, and compare the runs, including shrinking property tests (`//! prop:`, `std/prop`) and deterministic concurrency scheduling (`//! det_sched:`); `--opt=`, `--engine=interp\|native`, `--run=<regexp>`, `--timeout=<seconds>`, `--jobs=<n>`, `--seed=<u64>`, `--replay=<tape>`, `--det-sched`, `--det-runs=<n>`, `--det-seed=<u64>`, `--human` |
| `lsp` | A language server on standard input and output: diagnostics as you type, formatting, the compiler's fixes as quick fixes, ownership facts on hover, go to definition, find references, rename, completion, an outline and signature help; setup for Neovim, Helix and Emacs is in [docs/editors.md](docs/editors.md) |
| `version` | The version, commit, Go toolchain, platform and the machine-API schema versions this binary answers, as one JSON response; `--human` (or `kern --version`) prints one line |
| `help` | Print command summary (`help`, `--help`, `-h`) |

### Tests

A test is a `test_` function in a file named `*_test.kern`, in the module it
tests; `expect(cond)` traps `explicit` when `cond` is false (`expect_msg(cond,
"why")` also reports the message), a `//! expect: trap <kind>` line above a
test says it must trap with that kind, and a test file's `setup` and
`teardown` functions run before each of its tests and after each one that
returns:

```kern
// stack/stack_test.kern
module stack
func test_push_pop() {
    s := New()
    s.Push(7u64)
    expect(s.Pop() == 7u64)
}
//! expect: trap bounds
func test_push_full() {
    s := New()
    var i: u64 = 0u64
    while i < 5u64 { s.Push(i); i = i + 1u64 }
}
```

`kern test` (from `examples/testing`, or with the entry file named) runs each
test in four configurations, each run from a fresh program state, and
writes one JSON response: per test its status (`pass`, `fail`, `mismatch`
when two configurations disagree, `timeout`, `skipped`) and every run's
outcome, trap record and output. It exits 0 when every test passes and 1
otherwise. Runs proceed in parallel, `--jobs` at a time, and a run that
exceeds `--timeout` is stopped, threads blocked in locks included. `kern check` loads the test files too and reports their
errors; the other commands leave `*_test.kern` files out of a module.
`specs/test-command/SPEC.md` is the full contract.

Property tests and deterministic concurrency testing build on the same runner:

- **Shrinking property tests:** place `//! prop: cases=N seed=S` above a
  `test_` function and draw inputs from `std/prop`'s `prop.Gen.new()`. On a
  failure, `kern test` automatically shrinks the choice tape toward minimal
  inputs and prints a `--replay=<tape>` flag to reproduce the exact shrunk
  failure (`--seed=<u64>` overrides the seed).
- **Deterministic concurrency scheduling:** place `//! det_sched: runs=N seed=S`
  above a concurrent `test_` function (or pass `--det-sched`, `--det-runs=N`,
  `--det-seed=S`) to explore deterministic thread interleavings in the
  interpreter and reproduce schedule-dependent bugs from a seed.

## Testing and benchmarks

```bash
go test ./...
```

The fixture suite runs every program in both the interpreter and the native
backend and requires them to agree; three differential tests generate
random programs (indexing under the proof pass's guards, integer
arithmetic near the type limits, and a mix of the whole language with the
`std/str` and `std/map` code) and require the same agreement, and two more
compare `std/json` with Go's `encoding/json` and `std/str`'s UTF-8
functions with Go's `unicode/utf8` over generated inputs. Freestanding fixtures run under QEMU when it
is installed and are skipped otherwise; `KERN_REQUIRE_QEMU=1` (set in CI) turns
the skip into a failure. `golangci-lint run ./...` is part of CI, which runs on
Ubuntu x86-64, Ubuntu arm64 and macOS (`.github/workflows/ci.yml`); its
toolchain install steps stop after fifteen minutes, so that an unreachable
package mirror fails a run quickly.

```bash
go run ./bench/harness
```

regenerates `bench/REPORT.md` and checks that all seven language
implementations — C, C++20, Rust, Go, kern, Blood and Rattle (with Rattle
auto-skipped on non-`linux/amd64` hosts; see
[bench/rattle/README.md](bench/rattle/README.md)) — agree on their checksums
and failure-path counts. It measures each row in interleaved rounds and
compares kern with its C/Rust reference row as a paired ratio with a 95%
interval; `-max-load` waits for a quiet host before each round.

```bash
go run ./bench/compile_stress -scale=1 -runs=3 -out=bench/COMPILE_SPEED.md
```

runs the synthetic ~20k-LOC compile-speed stress benchmark across all seven
languages (front-end `check`, debug, and release cold-cache builds) and checks
that every generated binary produces the same runtime checksum.

In quiet-host measurements (`docs/reports/quiet-host-2026-10-31.md`),
user-level kern code meets the 10% throughput target vs. C/Rust on all thirteen
workloads (four rows needed 30 rounds, and `btree` 60, to settle), meets the
10% peak-RSS target on twelve of thirteen (`btree` is 1.23× C due to checked
8-byte handles, ADR-014), and stays within the p99 latency interval of the
better of C and Rust on every workload.

In the latest 7-language runs on Apple M4 Pro (`darwin/arm64`):

- **Execution ([bench/REPORT.md](bench/REPORT.md)):** across 13 workloads
  (5 interleaved rounds), kern places #1 (or tied #1) on 5 workloads
  (`vector`, `hash_table`, `arena_ast`, `ring_buffer`, `thread_pool`), vs.
  Rust (4), C (3), Blood (2), and C++/Go (0), beats Blood on 10 of 13
  workloads, compiles 3–6× faster per workload than Blood, and emits 12–19 KiB
  `.text` sections (vs. ~223–245 KiB for Rust and ~92–279 KiB for Blood).
- **Compile speed ([bench/COMPILE_SPEED.md](bench/COMPILE_SPEED.md)):** on the
  ~20k-LOC stress workload (3 cold-cache runs), kern `check` runs in **100.4ms**
  (`202k LOC/s`, 2.6× faster than Blood), debug builds in **594.0ms** (2.1×
  faster than Rust, 3.0× faster than Blood), and release builds in **1.263s**
  (#1 in `LOC/s` at `16.1k LOC/s`, lowest compiler RSS at `174.9 MiB`, 3.5×
  faster than Blood, 8.6× faster than Rust, and 17.5× faster than C/C++).

## Status

v0.3.0 packages the state described here: v0.1.0, the first release, the
runtime work of v0.2.0 (`specs/runtime`,
`docs/reports/runtime-summary.md`), the v0.2.x conformance and binding fixes
(`docs/reports/reference-conformance.md`, `docs/reports/std-streams.md`,
`docs/reports/match-bindings.md`, `docs/reports/for-bindings.md`), and the
v0.3.0 additions (compile-time capability injection, `kern.mod` capability
restrictions, `std/regex`, `std/prop`, shrinking property tests and
deterministic concurrency scheduling, `kern gate`, `std/str` SSO, parallel
compiler/CGU/SSA compilation, and the 7-language benchmark suites). Each release's changelog entry
(`CHANGELOG.md`) summarizes it by area, and v0.1.0's lists the known
limitations. The implementation went through five planned phases (`specs/initial/PLAN.md`,
reports in `docs/reports/`): workload design, the core language and
interpreter, the native backend and ownership checker, concurrency and
freestanding targets, tooling and the machine API, and hardening (frozen
rules, DWARF, reproducible releases, security review), then a sixth of
performance work and language additions (kern-level inlining, condition
variables, byte-order reads and writes, `where` clauses, non-escaping
closures, `std/str`, `std/map` and `std/io`; `docs/reports/`). The agent
experiment's full matrix has been run on two task suites. On the first
(`bench/agent/tasks-v1/`) every trial succeeds in both arms and the tasks
do not separate them. On the second (`bench/agent/tasks-v2/`,
`docs/reports/agent-tasks-v2.md`, results in `bench/agent/REPORT.md`),
whose requirements are stated in terms of what the compiler's analyses
report, the structured arm succeeds in all 100 trials and the plain arm in
90, failing where a requirement needs a count the text diagnostics do not
carry; the queries cost iterations elsewhere. The primary metric, revised
on 2026-10-28 to weigh successes before median iterations
(`docs/reports/agent-metric-revision.md`), records 0 wins of 10 on the
first suite and 1 on the second, below its threshold of 8. A third suite
(`bench/agent/tasks-v3/`, `docs/reports/agent-tasks-v3.md`), built entirely on
the one requirement the plain arm failed, a bound on runtime-checked bounds
checks, was written but never run, and the proof pass has since proved most
of its idioms. A fourth suite (`bench/agent/tasks/`,
`docs/reports/agent-tasks-v4.md`) is built on the indexing idioms the proof
pass still leaves checked; it is written and validated offline, each task
against a natural solution that must fail on the budget alone, and has not
been run. Open items are
recorded in the reports and ADRs rather than in an issue tracker.

Specification documents, the language reference and the ADRs are the
authority; where the code disagrees with them, the code is wrong.

## Versioning and stability

Releases are tagged `vMAJOR.MINOR.PATCH` and follow
[Semantic Versioning](https://semver.org/spec/v2.0.0.html) in its 0.x form:

- A minor version (0.1 → 0.2) may change the language, the standard
  library, the CLI and the machine API. A patch version (0.1.0 → 0.1.1)
  does not intend to. `CHANGELOG.md` lists what changed.
- Diagnostic codes are frozen to rule numbers in `spec/rules.lock` (checked
  by `tests/rules_lock_test.go`). A code is never reused for another rule,
  and any change to the file is listed in the changelog.
- The machine-API versions a release answers are the `schema_versions` list
  in the `kern version` result; a request at any of them is answered in
  that version's shape. A release that drops one says so in the changelog.
- The language specification is a v1.0 candidate and may still change.

Making a release is described in `docs/releasing.md`.

## License

MIT. See [LICENSE](LICENSE).
