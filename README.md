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
  <a href="examples/README.md">Examples</a> ·
  <a href="#benchmarks">Benchmarks</a> ·
  <a href="docs/INDEX.md">Documentation</a>
</p>

kern is an experimental systems language with Go-inspired syntax, no garbage
collector, and no lifetime annotations. Run a program in the interpreter,
compile a native executable, or build a [WebAssembly library](#webassembly-libraries)
through LLVM. Ask the compiler where a value moves, which lines can allocate,
and why a bounds check survived optimization.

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

For repeated hosted builds, opt into LLVM object reuse with `--cache=DIR`.
Kern still checks the program and links a fresh executable on every build.

```bash
kern build --cache="$HOME/.cache/kern" --opt=release -o kray examples/kray/kray.kern
```

Use a private directory you trust. The cache contains native code and grows
until you clear it. You can delete its `llvm-v1` subdirectory between builds.
See [clean builds and rebuilds on Linux and M1 Pro](docs/reports/llvm-codegen.md).

**Bare metal** builds also need `ld.lld`. The supplied boards target QEMU's
AArch64 `virt` and x86-64 `q35` machines. Use `qemu-system-aarch64` or
`qemu-system-x86_64` to run the images. See the [porting guide](docs/freestanding-porting.md).

### Interactive browser graphics

Build the [Three.js examples](examples/web-graphics/README.md) with
`npm --prefix examples/web-graphics ci` and
`npm --prefix examples/web-graphics run scenes`. Open
`dist/web-graphics/sculpture.html` to orbit the knot, change its finish
and lift individual pins. The experimental [scene library](std/scene.kern)
runs on wasm32 by default in these examples, including desktop Safari.
The browser selects WebGPU or WebGL 2 independently of the Wasm target.

### WebAssembly libraries

With the Go compiler built from this checkout, compile the
[packet parser](examples/packet_parser/parser.kern) and its
[buffer adapter](examples/wasm64/src/packet.kern) into a single Memory64 module.
Checking needs only kern. Building requires a Wasm64-capable `clang` and
`wasm-ld` on `PATH`.

```bash
kern check --target=wasm64 examples/packet_parser/parser.kern examples/wasm64/src/packet.kern
kern build --target=wasm64 --opt=release --stack-bytes=65536 -o packet.wasm \
  examples/packet_parser/parser.kern examples/wasm64/src/packet.kern
```

A host calls the entry module's `extern "C"` definitions directly. Omit
`main`. To try the result in a Memory64-capable Node, run this from the
repository root. The six-byte header declares one byte of payload.

```bash
node --input-type=module <<'JS'
import {readFileSync} from "node:fs";
import {openLibrary} from "./examples/wasm64/host.mjs";
const lib = openLibrary(readFileSync("packet.wasm"), {packet_sum: ["usize", "u32"]});
const p = lib.reserve(7);
lib.view(p, 7).set([0, 1, 0, 2, 0, 1, 42]);
console.log(lib.call("packet_sum", p, 7)); // 42n
JS
```

Set `"target":"wasm64"` in `kern.mod` to select the library environment
by default. Use `kern check` or `kern dev --check-only` during development.
The host owns the buffers and must discard an instance after a failed call.
See the [example](examples/wasm64/README.md), [ABI and memory rules](docs/runtime.md#14-wasm64-libraries)
and [qualification results](docs/reports/wasm64.md).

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
| [`dev`](docs/dev.md) | Watch saves and run debug interpreter tests, check an edit, or rebuild a hosted application. |
| `explain-ownership --line=N` | Ownership state, accesses, and drop points at a line. |
| `show-layout`, `show-copies`, `show-allocations` | Field offsets and sizes, deep copies, and allocation sites. |
| `show-bounds-checks`, `show-effects` | Proofs, reasons checks remain, side effects, and possible traps. |
| `show-reach`, `gate` | Inspect a function and its callees or compare their costs with a baseline. |
| `format`, `apply-structured-edit` | Format source (`-w` to write) or apply a semantic edit from a JSON request. |
| `run`, `build`, `debug` | Interpret, compile, or launch LLDB with the `kern-own` ownership command. |
| `emit-ir`, `emit-asm` | Inspect kern's semantic IR or target assembly. |
| `test` | Compare tests across the interpreter and native builds. |
| `lsp` | Start the [language server](docs/editors.md) for diagnostics, hover, navigation, and refactoring. |
| `version`, `help` | Inspect the compiler version and supported schemas or list commands. |

### Tests

With a compiler built from this checkout, try the edit loop in one terminal.

```bash
(cd examples/testing && kern dev)
```

Change `12u64` to `13u64` in [the product test](examples/testing/app_test.kern).
Save to see it fail, then undo and save to see all four tests pass.
Kern [reuses compiled test code](docs/reports/dev.md#incremental-test-execution)
and runs each test in a fresh interpreter. Try `kern dev --affected` to
rerun tests that reach an edited function or initializer, plus previous failures.
Add `--explain` to see the path from each selected test to the change.
You can [edit several functions across modules](docs/reports/dev.md#multi-function-edits)
and check or test them in one request. Editing a
[generic method](docs/reports/dev.md#methods-and-generic-specializations)
updates every type that uses it. Kern also tracks
[constants and thread-local globals](docs/reports/dev.md#constants-and-thread-locals),
even when one constant is folded into another.
Use `kern dev --check-only` for incremental checks or keep
[`kern dev --stdio`](docs/dev.md) open for one JSON reply per editor or agent request.
Send `run` to execute `main` with a fresh interpreter. Send `build` when
you need a [native executable](docs/reports/dev.md#native-debug-linking).

```bash
(cd examples/testing && printf 'test\nrun\n' | kern dev --stdio --affected --explain)
```

Press Ctrl-C to stop watching. For the full test matrix, run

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

**Let Kern pick the inputs.** Give a property integer or boolean parameters
and write the rule you expect to hold. Kern tries boundary values first,
then seeded cases. If it finds a failure, it shrinks the inputs, prints
their names and values, and gives you a replay command.

```kern
//! prop: cases=100 seed=42
func test_low_byte(first: u8, second: u8) {
    expect(truncate[u8](pack(first, second, true)) == first)
}
```

Try the [byte-packing example](examples/properties/bytes_test.kern) with
`(cd examples/properties && kern dev --capture)`. [Change one shift](docs/dev.md#property-tests)
and Kern finds a failing input, shrinks it and saves it in `kern.regressions/`.
Keep that file with your tests. Even after a restart, `kern test` and
`kern dev` check the [saved case](docs/dev.md#keeping-a-regression) before
generating new inputs.

**Try coverage-guided testing.** In the [property lab](examples/property_lab/),
Kern finds a four-byte marker by retaining inputs that reach new branches.
It also checks a stack against a reference model and builds vectors of
records with Unicode names.

```sh
(cd examples/property_lab && kern dev --fuzz --capture)
```

[Introduce two bugs](docs/dev.md#coverage-guided-testing) to see the exact
bytes and the three operations that trigger them. The [lab report](docs/reports/dev.md#property-lab)
shows what ordinary and guided trials found with the same seed.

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

**Kern can rebuild its own compiler.** On Linux x86-64 and Apple Silicon,
the second and third generations produced byte-identical executables on
each machine. The [rebuild check](scripts/selfhost-rebuild.sh) compares
LLVM output across three generations, runs the compiler's own tests and
checks for live allocations before installing `dist/bootstrap/kern-self`.

```sh
scripts/bootstrap.sh          # start from the Go reference compiler
scripts/selfhost-rebuild.sh   # rebuild in Kern with Go blocked on PATH
export KERN_FRONT="$PWD/dist/bootstrap/kern-self"
"$KERN_FRONT" check selfhost/main.kern
"$KERN_FRONT" show-effects examples/selfhost_ir/main.kern
"$KERN_FRONT" run examples/selfhost_ir/main.kern  # sum = 50
"$KERN_FRONT" test --human --opt=release selfhost/main.kern
```

With a [trusted Kern-built compiler](selfhost/PLAN.md#rebuilding-without-go),
you can skip the Go bootstrap entirely. Clang and the hosted C runtime
remain in the build. The [Kern driver](selfhost/PLAN.md#hosted-commands)
invokes Clang directly, including when building the next compiler.

**Take the compiler with you.** Run `scripts/selfhost-package.sh` after
the rebuild to create a [native development kit](selfhost/PACKAGE.md)
for the current host in `dist/seeds/`. It includes the executable, sources,
standard library, native test runner and C runtime. Verify the archive
against a trusted digest, unpack it and add its `bin` directory to `PATH`.
You can build, test and rebuild Kern without Go. The
[packaging notes](selfhost/PLAN.md#native-compiler-kits) cover recovery,
host requirements and the commands that still require the reference CLI.

**Which functions can allocate, trap or start a thread?**
`kern-self show-effects` returns a sorted JSON report, including unsafe
operations and the kinds of traps that can reach each caller. It follows
destructors, too. You can inspect a library without writing a `main`.

**Where does the work happen?** Use `kern-self show-allocations` and
`kern-self show-copies` to find the source expressions and see known
sizes in bytes. `kern-self show-layout` shows field offsets and alignment.
`kern-self show-bounds-checks` explains which checks Kern proved and
suggests guards for the ones that remain. The native
and Go compilers can [prove different checks](selfhost/PLAN.md#inspecting-source-sites).

**The compiler can report its own test results to an editor or agent.**
`kern-self check` and `kern-self test` write schema 0.6 JSON by default.
Use `--human` for a readable summary. An agent can query supported
versions and send a [JSON request](selfhost/PLAN.md#structured-output)
to select the files to check.

```sh
dist/bootstrap/kern-self version
printf '%s\n' '{"schema_version":"0.6","command":"check","files":["examples/testing/app.kern"]}' |
  dist/bootstrap/kern-self check
dist/bootstrap/kern-self test --human examples/testing/app.kern
dist/bootstrap/kern-self test --human --jobs=2 --run='^stack\.test_push_' examples/testing/app.kern
```

The last test command runs just the two stack push tests. Tests run in parallel
in fresh processes and appear in source order in the report. See the
[supported name filters](selfhost/PLAN.md#running-selected-tests).
The runner compares debug and release
outcomes, trap locations and the full output, even when the report shows
only the first 64 KiB.

**Keep the Kern-built compiler open.** Send a command per line and get
one JSON reply per command. Try two checks and two test runs.

```sh
(cd examples/testing && printf 'check\ncheck\ntest\ntest\n' | ../../dist/bootstrap/kern-self dev --stdio)
```

The second check reuses both modules. The second test run reuses the
executable and runs all four tests again. Edit a function between checks
and the [native session](selfhost/PLAN.md#native-development-sessions)
reports which bodies it checked. Use `dev --check-only` to watch for saves.

For isolated tests, try `kern-self dev --affected --explain`. Edit a
function and the next run shows which tests reached it and how. The
session keeps previous failures in the run. If even one edit has no
known test caller, it runs the whole filtered suite. Native dev sessions
[reuse unchanged objects in memory](docs/reports/dev.md#native-object-reuse).
If every link input matches the last successful build, Kern skips the
link and runs the tests again. Otherwise, debug sessions can
[prepare the link while compiling](docs/reports/dev.md#self-hosted-debug-linking).

**Try a fix without touching the file.** The native compiler flags
`v.lenn`, suggests replacing just `lenn` with `len` and can recheck its
own [suggested edit](selfhost/PLAN.md#suggested-edits) in memory.
This example uses `jq` to pass the suggestion between commands.

```sh
compiler=dist/bootstrap/kern-self
"$compiler" check tests/negative/fix_method_typo.kern |
  jq '{schema_version, command:"apply-structured-edit", files:.result.files, edit:.diagnostics[0].fix}' |
  "$compiler" apply-structured-edit
```

The first command intentionally reports an error. The final response
contains the corrected source and an empty `diagnostics` array. Check
both fields before accepting a change. An edit can apply cleanly and
still leave a compiler error.

**Keep a failing input as a regression test.** The native compiler can
generate inputs, shrink a failure, and save it for both compilers to replay.
Try the [byte-packing property](examples/properties/bytes_test.kern).

```sh
(cd examples/properties && ../../dist/bootstrap/kern-self test --human --seed=42 --cases=100 --capture)
```

A passing run writes nothing to the project. On failure, `--capture` uses
`shasum` to name a JSON file in `kern.regressions/`. Commit that file with
the fix. Both compilers run the saved input before generating fresh cases.
The shipping Go CLI still supplies the interpreter,
persistent on-disk object caches, coverage-guided search and deterministic scheduling.

Try compiling [kawk](examples/kawk/), an AWK interpreter written in Kern.
The following pipeline adds up the second column and prints `12`.

```sh
dist/bootstrap/kern-self build -o dist/bootstrap/kawk --release examples/kawk/kawk.kern
printf 'oak 7\nelm 5\n' | dist/bootstrap/kawk '{ total += $2 } END { print total }'
```

The Kern-built interpreter matched all **556 recorded AWK cases** on
macOS and all **529 portable cases** on Linux. The other 27 depend on
output from macOS commands. The [corpus](examples/kawk/corpus/) checks
both output and exit status.

The [job queue example](examples/selfhost_memory/main.kern) puts two jobs in a
heap-allocated array. Replacing the first job transfers it to a local. Watch
its destructor run when the block ends, then the remaining jobs finish in
reverse order as the box is freed.

```sh
dist/bootstrap/kern-self build -o dist/bootstrap/jobs examples/selfhost_memory/main.kern
KERN_ALLOC_REPORT=1 dist/bootstrap/jobs
```

The allocation report should show one allocation and zero live bytes.
Try the [generic buffer example](examples/selfhost_slices/main.kern) to see
the compiler specialize one `fill` loop for both bytes and integers. The
`window` method lends a mutable slice of each buffer to the loop. Both
edits happen in place without a heap allocation.

```sh
dist/bootstrap/kern-self emit-ir examples/selfhost_slices/main.kern | grep 'func @demo.fill'
dist/bootstrap/kern-self build -o dist/bootstrap/buffers --release examples/selfhost_slices/main.kern
dist/bootstrap/buffers  # KERN = 42
```

The [experimental backend](selfhost/PLAN.md#first-native-programs) supports
tagged unions, `match`, `?`, recursive containers and the vector, string,
JSON and file operations used by the compiler. It can pass a specialized
function as a callback and initialize a [boxed page](tests/run/box_new_with.kern)
directly in heap storage. If the initializer fails halfway through, Kern
destroys just the fields it built and frees the allocation.

The compiler also builds [hash maps](tests/run/std_map.kern), pools and arenas
from their Kern source. It resolves interface methods when specializing
generic code, so a map with string keys calls the string implementation of
`hash` directly. Try the [cursor example](tests/run/for_cursor.kern) to
see a loop edit string values in place while keeping keys read-only.
The same mechanism lets [a pool lend two elements](tests/run/pool_handles.kern)
for a swap.

Kern now compiles [scoped threads](tests/run/scoped_sum.kern) and
[child processes](tests/run/std_process_output.kern). Try a pipe test
where the child writes 1 MiB to stderr before reading 1 MiB from stdin.
The parent drains both output streams concurrently so neither side gets
stuck waiting for the other.

```sh
dist/bootstrap/kern-self run --opt=release tests/run/std_process_output.kern
```

The Kern-built compiler also runs [atomic counters](tests/concurrency/atomic_counter.kern),
[shared mutexes](tests/concurrency/shared_handoff.kern) and
[a bounded queue](tests/concurrency/condvar_handoff.kern) that passes 1,000
values between two threads. [Captured closures](tests/run/closure_basic.kern)
and [release accessors](tests/run/release_accessor.kern) now work together
in [a concurrent test](tests/concurrency/sync_types.kern) that checks for
torn reads and verifies that a one-time initializer runs exactly once.

The [clock and filesystem example](tests/run/capability_stdlib.kern) runs
the same function with a fake clock and the system clock. Kern specializes
the function for each provider. The [map example](tests/run/std_map_remove_borrow.kern)
checks a different promise. Removing a key by its bytes has an allocation
budget of zero, enforced by the Kern compiler.

Copy a [record containing a vector](tests/run/containers.kern), then edit
the copy. The original keeps its own storage. Resize a
[vector of owners](tests/run/vec_resize.kern) and you can see exactly when
each element's destructor runs.

The same compiler can [map a file](tests/run/mem_map_shared.kern) and
[serve three clients on one thread](tests/run/net_poller.kern). Try it locally.

```sh
dist/bootstrap/kern-self run --opt=release tests/run/net_poller.kern
```

Use Kern to check its own source and inspect a call from the driver to the parser.

```sh
dist/bootstrap/kern-self types selfhost/main.kern
dist/bootstrap/kern-self resolve --bindings selfhost/main.kern | grep 'main.kern:.* ParseFile ->'
dist/bootstrap/kern-self types --show-types selfhost/main.kern | grep 'main.kern:.* ParseFile :'
```

The experimental `types` command checks signatures, primitive expressions,
generic functions and methods, interface implementations, closures,
thread spawning, [capability injection](selfhost/PLAN.md#capability-injection)
and [multi-value `with` bindings](selfhost/PLAN.md#multi-value-with-bindings).
Try
[`Box[Page].new_with_ctx`](tests/run/box_new_with_ctx.kern) to see Kern infer
the initializer’s context and error types from a callback.

```sh
dist/bootstrap/kern-self types --show-types tests/run/box_new_with_ctx.kern | grep ' new_with_ctx : '
```

You can also trace each call to the clock or filesystem that supplies its
capabilities. Watch the clock switch from `FakeClock` to `SystemClock`.

```sh
dist/bootstrap/kern-self types --show-types tests/run/capability_stdlib.kern | grep ' needs '
```

The [ownership pass](selfhost/PLAN.md#ownership-and-initialization) tracks
moves, conflicting borrows and initialization across branches and loops.
Try moving a box on just one branch. The first command reports
`OWN_CONDITIONAL_MOVE` for `b`. The second accepts a matching `drop(b)` on
the other branch.

```sh
dist/bootstrap/kern-self types tests/negative/conditional_move.kern
dist/bootstrap/kern-self types tests/negative/conditional_move_ok.kern
```

On Linux, the [regression suite](tests/selfhost_types_test.go) matched Go’s
first diagnostic code, file and byte range on **162 front-end rejections**,
including 75 ownership and initialization errors.
The front end tracked [scoped worker borrows](selfhost/PLAN.md#scoped-worker-lifetimes)
through parent accesses and loop iterations. It checked **all 795 function,
method and destructor bodies** across 15 standard library files and
**505 valid fixtures**, including all 183 runtime programs, with zero
deferred expressions in both debug and release prelude modes.
The Kern-built compiler enforces `bounds_checks`, `copies` and `allocations`
budgets in `check` and `build`. Release can prove a helper’s index safe
using a guard in its caller. Across **668 programs** on Linux and macOS,
`check` matched Go’s verdict and first error location in each mode.
Debug rejected 163 programs and release rejected 162 because it removed
an unused function that exceeded its budget.
The [native IR tests](tests/selfhost_ir_test.go) compile and run
**all 183 runtime fixtures** at both `-O0` and `-O2` on Linux x86-64 and
Apple Silicon. The suite discovers new fixtures automatically. It also
compares 189 programs with the Go interpreter and checks output and
allocation balance for 16 concurrency programs. Another
[145 cases](tests/selfhost_diff_test.go) check both compilers against
independently calculated destructor traces for partially written outputs.
All ten example projects with manifests and five [C interop fixtures](tests/ffi/) also run in both
build modes. The [verification report](selfhost/PLAN.md#verification)
explains where release optimization still changes budget counts between compilers.
Tests also force allocation failure and check the source location
of the `oom` trap.

| Start with | What to look for |
| --- | --- |
| [Example programs](examples/README.md) | A [Lisp interpreter](examples/klisp/), a [disk-backed B+ tree](examples/kdb/), an [AWK implementation](examples/kawk/), and a [kern parser written in kern](examples/selfhost_parser/). |
| [Standard library](docs/stdlib.md) | UTF-8 and formatting in `std/str`, borrowed lookups and iteration in `std/map`, plus `std/io`, `std/json`, `std/process`, `std/time`, `std/sync`, `std/mem`, `std/net`, `std/signal`, `std/rand`, `std/regex`, `std/prop`, and `std/stateful`. |
| [Compiler](compiler/) and [runtime](docs/runtime.md) | The Go implementation, reference interpreter, LLVM backend, and hosted and freestanding C runtimes. |
| [Capabilities](docs/capabilities.md) | Supply a fake clock for tests or restrict a module's access to host facilities and `unsafe`. |
| [Documentation index](docs/INDEX.md) | The language specification, ownership reference, 18 architecture decisions, and engineering reports. |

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
