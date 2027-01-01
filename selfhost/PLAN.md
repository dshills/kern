# Compiling Kern with Kern

The compiler in this directory rebuilds itself. On Linux x86-64 and
macOS arm64, a Kern-built compiler produced the same LLVM as its parent
and child, and stages 2 and 3 produced identical binaries on each host.
The [native kit](PACKAGE.md) can check and interpret projects without Go.
Hosted builds use Clang and the C runtime. The Go implementation remains
the reference. See the [qualification results](../docs/reports/selfhost-correctness.md#native-release-candidate-assessment)
and [paired compiler measurements](../docs/reports/selfhost-benchmarks.md).
The [compile-speed plan](../docs/reports/selfhost-compile.md) tracks
changes since RC1 and the cost of the generated executables.

## Try it

Start with [the bootstrap walkthrough](../docs/self-hosting.md). It covers
the pinned Go inputs, including revisions where the working tree has
moved ahead of the pin, and the trusted native seed route. After a
Go bootstrap and native rebuild, try these from the repository root.
If you started with a native seed, use `kern-self` in place of `kern-front`.

```sh
dist/bootstrap/kern-self index selfhost/main.kern
dist/bootstrap/kern-front resolve selfhost/main.kern
dist/bootstrap/kern-front types selfhost/main.kern
(cd selfhost && ../dist/bootstrap/kern-front types --release --std ../std)
dist/bootstrap/kern-front syntax selfhost/main.kern selfhost/syntax/*.kern
dist/bootstrap/kern-front syntax --bodyless std/*.kern
printf 'module demo\nconst π: u64 = 3u64\n' | dist/bootstrap/kern-front lex -
printf 'module demo\nfunc f() {}\n' | dist/bootstrap/kern-front parse --spans -
```

| Command | Result |
| --- | --- |
| `lex FILE` | Token byte ranges and kinds followed by a tab and hex-encoded text. Strings are decoded. Includes implicit newlines and EOF. |
| `parse [--spans] [--bodyless] FILE` | The Go parser's tree dump, optionally with byte spans. |
| `index [--bodyless] FILE` | Module, import and declaration counts, then top-level entries and their byte ranges in source order. |
| `syntax [--bodyless] FILE...` | Parse each input independently. Silent on success. |
| `resolve [--release] [--bindings] [--std DIR] [FILE...]` | Load a project and print each file and module ID, followed by declaration and binding counts. |
| `types [--release] [--show-types] [--std DIR] [FILE...]` | Resolve the project and run the experimental type and ownership checks. Optional output includes source ranges, inferred types and deferred expressions. |
| `emit-ir [--release] [--stack-bytes=N] [--std DIR] [FILE...]` | Print the validated typed IR with source byte ranges. |
| `emit-llvm [--target=TRIPLE] [--release] [--backtrace] [--stack-bytes=N] [--std DIR] [FILE...]` | Render that IR as LLVM text for the hosted runtime. |
| `emit-tests [--target=TRIPLE] [--release] [--stack-bytes=N] [--std DIR] [FILE...]` | Discover test files in reachable project modules and emit a native test driver as LLVM text. |

The single-file commands and `syntax` accept `-` for stdin. Use `--bodyless`
for standalone standard library sources. Offsets count bytes from zero and
exclude the end. Diagnostics go to stderr. Exit status 1 means invalid
input or a project loading or resolution error. Status 2 means incorrect
usage or an unhandled I/O failure.

## Hosted commands

Both `kern debug` and `kern build --debug` enable [DWARF emission](ir/debug.kern).
The latter saves the executable without starting LLDB. Linux keeps
DWARF in the ELF image. On macOS the driver links under the requested
basename and publishes the matching `.dSYM` alongside the program.
Saved debug builds bypass the object cache and use Clang `-O0 -g`.
`--opt=release` still selects Kern's release semantics and inlining.
Bare-metal images also accept `--debug`. Wasm libraries reject it.
The emitter maps byte spans to source lines, retains the origin file of
inlined steps, and describes parameters, locals, fixed arrays and record
fields using the compiler's slot types and layout offsets. Union payloads
and runtime handles stay opaque. Locals have function scope in the debug
information, so shadowed names can be ambiguous. Ordinary builds omit the
metadata. The [session driver](resolve/debug.kern) saves the project graph
beside the LLDB helper so `kern-own` can inspect imported modules too.
See the [breakpoint example](../docs/self-hosting.md#use-the-compiler-you-just-built).

`kern profile` follows the native `run` path. The [LLVM emitter](ir/profile.kern)
uses one pair of counters per user function in the backtrace table.
An entry increments calls before branching to the first block. Each
Kern IR label increments visits, including when a loop returns to that
block. Atomic increments include concurrent workers. The synthetic entry
thunk, imported functions and standard library have no counters.

The [profile helper](profile.c) maps a private temporary file shared with
the driver. It records counters followed by names so the [driver](resolve/profile.kern)
can report after a normal return, explicit exit or trap. Rows sort by
descending visits with function name as the tie breaker. The driver
removes the file with its temporary executable. Ordinary builds omit
the helper and the counters.

[`kern bench`](resolve/bench.kern) runs external commands directly. Use
`kern bench [--runs=N] [--input=FILE] -- PROGRAM [ARGS] [--vs PROGRAM [ARGS]]`.
Each command gets one warmup and 1 to 1000 measured runs, default 10.
For a pair, the second command runs first in the first timed round.
Each following round reverses the order. A failed command or any change
in stdout, including during warmup, invalidates the comparison.

The driver reopens the input file before each timer starts. Without a
file it supplies null stdin. It discards stderr and [hashes stdout](resolve/bench_digest.kern)
as it arrives. The monotonic timer covers launch through EOF and exit.
Each command has a 60-second deadline. After exit, a descendant holding
the pipe open has one second to finish. JSON reports the shared
`stdout_sha256` and a row per command with `samples_ns` in execution
order and `median_ns`. The [CLI tests](../tests/selfhost_bench_test.go)
check the order, binary input, digests, medians and failure paths.

The native driver handles `new`, `guide` and `doctor` before loading a
project. The kit includes the same three starter files as the Go CLI and
all seven shared guide topics. `kern guide verification` covers virtual
time and finite-state exploration. `kern new DIR` reads the starter before creating
the directory and opens each destination exclusively. An existing directory
or symlink is an error. Guide searches fold ASCII case and match the topic
name or body. The native driver accepts `COMMAND --help` for all three.

`kern doctor --json` reports the host, tools and targets directly.
The tool search considers executable files in absolute PATH directories.
With both Clang and wasm-ld present, a three-second Clang probe checks for
wasm32 and wasm64. A missing requested toolchain gives exit status 2 and
the full report. These fields describe external tools. The native compiler
itself builds hosted Linux and macOS programs with Clang.

After bootstrap, `dist/bootstrap/kern-self` can format, preview edits, check, inspect,
build, run and test a project directly. The [driver](resolve/driver.kern) runs the compiler
passes in process and invokes Clang with an argument vector. It needs the
standard library, hosted C runtime and, for tests, the C test helper.
It locates them relative to the executable in `dist/bootstrap`. For a
copied compiler, point `--root DIR` or `KERN_ROOT` at the checkout.
An explicit `--std DIR` overrides the library directory.

```sh
compiler="$PWD/dist/bootstrap/kern-self"
"$compiler" check selfhost/main.kern
"$compiler" show-effects examples/selfhost_ir/main.kern
"$compiler" show-reach --opt=release --root=gate.checksum examples/gate/gate.kern
"$compiler" show-bounds-checks examples/selfhost_slices/main.kern
"$compiler" build --opt=release -o dist/bootstrap/kawk examples/kawk/kawk.kern
printf 'oak 7\nelm 5\n' | "$compiler" run examples/kawk/kawk.kern -- '{ print $2 }'
(cd examples/testing && "$compiler" test)
```

| Command | Behavior |
| --- | --- |
| `help [COMMAND]` | Print native commands or command options without loading the project. Also accepts `-h` and `--help` alone or after a command. |
| `version [--human]` | List the host and supported schema versions. `--version` prints the same single line as `version --human`. |
| `check [--cache=DIR] [FILE...]` | Check names, types, ownership, test declarations and declared budgets. Optionally reuse successful checks across processes. |
| `dev [--stdio \| --once] [--check-only \| --build -o PATH] [--affected [--explain]] [--backtrace] [--trim-paths] [FILE...]` | Watch a project, run one cycle or accept commands on stdin. |
| `format [-w \| --write] [--human] [FILE...]` | Preview formatted entry files as JSON or print source with `--human`. Add `-w` to write changes. |
| `apply-structured-edit` | Read one JSON request on stdin, apply all operations in memory and check the resulting project. |
| `explain-ownership [--line=N] [FILE...]` | Inspect declarations on a line or in a requested byte span. Report ownership, accesses, cleanup and contracts. |
| `show-layout [--target=TRIPLE] [FILE...]` | List concrete struct and union sizes, alignments, field offsets and sizes. |
| `show-effects [--target=TRIPLE] [FILE...]` | Report allocation, traps, spawning, unsafe operations and confidence for each function. Works without a main function. |
| `show-reach --root=NAME... [--opt=LEVEL] [FILE...]` | List the declarations and source costs reachable from each live root. Requires schema 0.6. |
| `gate [--target=TRIPLE] [--baseline=PATH] [--human] [--update] [FILE...]` | Check a cost baseline or record one using `--update`, `--root=NAME` and `--opt=LEVEL`. |
| `show-allocations [FILE...]` | Locate constructors and calls that can allocate. Show the payload size when known. |
| `show-copies [--target=TRIPLE] [FILE...]` | Report aggregate loads and explicit deep copies with type, byte size and heap flag. |
| `show-bounds-checks [FILE...]` | Locate bounds, overflow, generation and disjointness checks. Explain proofs and remaining bounds checks. |
| `emit-ir --json [FILE...]` | Return validated semantic IR in `result.ir`. Plain `emit-ir` retains the bootstrap text format and requires a main function. |
| `emit-asm [--target=TRIPLE] [--backtrace] [--human] [FILE...]` | Return `result.target` and `result.asm`. Use `--human` for assembly text suitable for Clang. |
| `build [--target=TRIPLE] [-o FILE] [--cache=DIR] [--emit-llvm=FILE] [--tests] [--debug] [--backtrace] [FILE...]` | Enforce budgets and link a hosted executable. Optionally cache LLVM and runtime objects, save the LLVM passed to Clang or build a test runner. |
| `run [--engine=native\|interp] [--target=TRIPLE] [--backtrace] [FILE...] [-- ARG...]` | Hosted programs compile in a temporary directory by default. Bare-metal programs use the interpreter. Return the child's exit code or 128 plus the signal number. [Interpret supported programs](#running-without-clang) in process with `--engine=interp`. |
| `debug [--opt=LEVEL] [FILE...] [-- ARG...]` | Build with source information and open LLDB with `kern-own`. Without LLDB, keep the files for a manual session. |
| `test [--target=TRIPLE] [--engine=native\|interp] [--clock-ns=N] [--det-sched] [--det-runs=N] [--det-seed=N] [--run=REGEXP] [--jobs=N] [--timeout=SECONDS] [--backtrace] [--trim-paths] [FILE...]` | Compare interpreter and native execution at both optimization levels. Select an engine and an optimization level independently. |

The hosted commands read `entry`, `output`, `opt`, `stack_bytes`, `target`, `caps` and
`env` from `kern.mod`. An empty manifest marks the project
root. If a field occurs more than once, only its last value counts.
An optional `schema_version` must be supported and does not set the
response version. Unsupported manifest fields are rejected.
A manifest output is relative to the project root and cannot
contain `..`. A command-line `-o` is relative to the working directory.
Use `--opt=debug` or `--opt=release` to override the manifest for builds
and runs. Ordinary tests cover both levels by default. The hosted commands
that link accept `--stack-bytes=N` and repeated `--c-source=FILE.c`.
Use `--test-hooks` with debug builds and runs. The test command rejects
that flag. A source or link error leaves an existing
binary in place. The compiler renames a completed file into place and
stages a sibling copy if the temporary directory is on a different mount.

Use `--backtrace` with `build`, `run`, `emit-llvm` or `emit-asm` to print a
second JSON record after a trap. The trap identifies the failing operation.
Each frame names a user function and its declaration line, innermost first.
Methods and generic instances use the source names from `show-effects`,
such as `Boxed.mark[T=u32,U=u8]`. Nested closures carry their enclosing
function's name. A destructor points to its own declaration, even when
the type is in another file. These display names leave the module-qualified
paths in incremental test explanations unchanged.
Use `--opt=debug --backtrace` with `build` or `run` to preserve calls that
release optimization can remove. At runtime, `KERN_BACKTRACE=0` suppresses
the trace and `KERN_BACKTRACE=1` enables it for the frames that remain.
`--trim-paths` applies to both records. The runtime prints up to 64 frames
and marks the trace as truncated if it omits further frames.

For `test` and `dev`, use `--backtrace` to include the runtime's optional
`backtrace` object alongside `trap` in each recorded run. A trace must
immediately follow its trap and match the trapping thread. Human test
failures list the frames beneath the failing test. Frames can differ
between optimization levels and do not affect the verdict. A `dev`
session applies both flags to its builds, tests and application runs.
The `--check-only` mode rejects these code generation flags.

### Hosted build targets

`build`, `emit-llvm` and `emit-tests` accept the same four
[hosted triples as assembly](#inspecting-generated-code). A command-line
`--target=TRIPLE` overrides the manifest. With neither setting, the driver
uses the running compiler's CPU. Linux reads the ELF machine type from
`/proc/self/exe` because a child `uname` can run outside user-mode emulation.
On macOS and Linux without procfs, the driver uses `uname -sm`.

The selected target determines the C calling convention and appears in each
LLVM module, including cached units. The driver also passes it to Clang
when probing the compiler, preprocessing the runtime, compiling objects
and linking. A cross-build needs headers, libraries and a linker for the
destination. Use `build --tests` to create a runner without executing it.
`run` and `test` require the host target. A `dev` session reads the target
from the manifest and rejects a foreign target until the manifest changes.

To compare compiler output across hosts, run the following from the same
source revision on both machines and compare the resulting files.

```sh
dist/bootstrap/kern-self emit-llvm --release --trim-paths --std "$PWD/std" \
    --target=x86_64-unknown-linux-gnu selfhost/main.kern > dist/bootstrap/program.ll
```

Repeat with `aarch64-apple-macosx` for Apple Silicon. Each destination can
link the other host's LLVM with its local runtime and rebuild the compiler.
For a binary comparison, use the same names as the rebuild script. Linux
records `program.ll` in the symbol table and macOS uses the output name
`program` in the linker signature.

To exercise a second CPU on the same OS, configure Clang on `PATH` with
the destination's sysroot and linker. Run one of these from the checkout
after a native rebuild. On Apple silicon the Intel example needs Rosetta.
On x86-64 Linux set `ARM64_ROOT` to the directory containing the guest
`lib/ld-linux-aarch64.so.1`.

```sh
scripts/selfhost-cross-test.sh x86_64-apple-macosx
scripts/selfhost-cross-test.sh aarch64-unknown-linux-gnu qemu-aarch64 -L "$ARM64_ROOT"
```

The [cross test](../scripts/selfhost-cross-test.sh) passes an explicit target
only to the initial compiler. It checks executable headers, compares LLVM
across the rebuild, exercises a narrow C callback at `-O2` and runs each
compiler test by ordinal. This avoids system-wide emulator registration.
The native rebuild separately tests the supervisor that launches children.

### Native editor support

`kern lsp` runs a [stdio language server](resolve/lsp.kern) in process.
It reads bounded Content-Length frames, negotiates UTF-16 or UTF-8
positions and handles full and ranged changes. A sequence of ranges
updates one private buffer. A reversed range rejects the entire change.
The latest open or changed URI supplies the contents of each file path.

Checks use the native project loader, resolver, type checker and ownership
checker. An entry may exist only in the editor. Directory listings and
manifests come from disk. Same-module siblings, test files and imported
modules use the open contents when available. The server publishes each
file once per refresh and clears diagnostics for files that leave all open
programs. It records the compiler's own suggestions alongside the published
diagnostics. Applying a quick fix or formatting remains the client's choice.
Outlines use syntax and survive a resolution error elsewhere in the program.

The server handles one notification at a time and rediscovers all open
programs. The four most recently edited roots can retain their last
successful syntax trees. A matching manifest, root and complete graph
allow a clean check to be reused. Body edits use the same eligibility
rules as `kern dev`. Changes to imports or signatures, budgets and module
permissions can require a full check. A failed edit preserves the last
successful baseline so a repair cannot hide errors in other changed bodies.

[Definitions and references](resolve/lsp_nav.kern) use declaration nodes,
including a separate identity for each binding of a loop. The checker
supplies [field and method targets](resolve/lsp_members.kern). Navigation
keeps a single additional program, revalidating source contents, load
order and manifest before reusing a typed index. It never takes types
from a partially checked diagnostics baseline. After a name error confined
to function bodies, unaffected bodies can still supply hover types.

[Hover](resolve/lsp_hover.kern) uses the type printer and the compiler's
ownership report. The first local hover lowers the program and retains
the requested file's ownership rows, indexed by declaration ID. Subsequent
hovers reuse these rows while the navigation snapshot is valid. The IR
is discarded. Only the command line sorts rows and serializes them to
JSON. Ownership details and member navigation require a clean check.
Embedded library declarations have no editor locations.

[Signature help](resolve/lsp_signature.kern) pairs the declaration's
parameter names with the specialized callee type. The checker preserves
known type arguments on an arity error. An incomplete call can retry
with [closing delimiters](resolve/lsp_call.kern) in a private overlay.
Synthetic input never enters the document or either cache. A call through
a function value has no target declaration and returns `null`.

[Completion](resolve/lsp_complete.kern) uses the same checked snapshot
for ordinary prefixes. For unfinished selections the lexer locates each
trailing dot and the server inserts temporary names into a private copy.
It adjusts the cursor for earlier insertions, reloads imports and reuses
byte-identical syntax trees from the last successful check. It resolves
the whole graph and checks declaration headers and initializers, but only
checks the body containing the cursor. The server restores the borrowed
trees even if loading fails. The private copy and its partial type facts
never enter the navigation cache. Suggestions follow lexical scope,
module visibility and the receiver's type or interface constraints.
Unrecoverable parse errors can still leave the list empty.

[Rename](resolve/lsp_rename.kern) finds a declaration by file and original
byte offset, including the second binding of a loop. The
[preview](resolve/lsp_rename_check.kern) reparses the in-memory sources
and compares both edited and untouched references with their shifted
declaration positions. A conflict in any affected program cancels the
whole request. The server merges repeated edits to shared files and
returns a workspace edit. [Discovery](resolve/lsp_workspace.kern) walks
the first local workspace folder or root URI on demand, with the same
200-entry limit as the Go server. No watcher is required.

The native server lacks the Go server's batching, per-module cache,
panic recovery and inferred outline types. The
[editor guide](../docs/editors.md) describes how to choose a server.

Run `python3 bench/dev/selfhost_lsp.py --rounds 7` from the checkout
root after rebuilding. The benchmark opens the compiler, introduces
and repairs an unresolved name, then changes and restores a valid
function body. Each sample includes publishing diagnostics and answering
a document symbol request. It checks the file inventory, diagnostic
codes and versions. Pass `--compiler PATH` to test an earlier native
server against the same sources. Add `--hover` to measure the first
ownership query and then alternate between two locals in the same file.
The benchmark verifies both types, ownership states and source positions
and checks that repeated responses agree. Use `--completion` to measure
member lookup in an unchanged buffer, after deleting the method name
and call, and after restoring them. The edit rounds include diagnostics
and verify that the member list stays the same.

### Checking module permissions

`check`, `build`, `run`, `test` and `dev` enforce the
[module policy](../docs/capabilities.md) in `kern.mod`. For example,
`"caps": {"app": ["io"], "dependencies": []}` allows the entry module
`app` to print and denies all listed capabilities to project dependencies.
An explicit module rule wins over `dependencies`, then `*` supplies the
fallback. An unmatched module or one granted `all` is unrestricted.

The [checker](resolve/policy.kern) checks production files separately
from test siblings. It examines unsafe blocks and foreign declarations
even in unused generic functions. The [IR analysis](ir/policy.kern)
follows calls, function values, closures and cleanup before inlining.
Violations report `CAP_DENIED` before linking or executing the program.
Structured edit previews report violations in the proposed source.
Restricted projects recheck all bodies on a changed snapshot in `dev`.
The session can still reuse unchanged objects and select affected tests.

### Reusing checks across processes

Use `kern check --cache=DIR` to reuse a successful check when a tool
starts a new compiler for each request. Choose a private directory you
trust. The Kern compiler uses `kern-check-v1` inside that directory.
Deleting it just makes the next check start from scratch.

The [inventory](resolve/check_inventory.kern) records each directory
scan and source file in discovery order. A fresh process reads the
manifest, selects the target and checks the compiler executable,
wire schema, configuration and entry paths. It repeats the directory
scans, including searches that previously found no tests, and compares
the source bytes by digest. An exact match skips parsing and semantic
work. Modification times alone never establish a hit.

On a changed hosted project, the [module cache](resolve/check_cache.kern)
can skip type and ownership checks of unchanged function bodies. The
compiler resolves the current files and checks declarations and
initializers again. A module depends on the interfaces of direct and
indirect imports, including private types, generic bodies, constants,
contracts and possible effects. Ordinary function bodies in an import
can change without invalidating callers when the interface stays the
same. Methods and destructors contribute their full text.

Budget checks, restricted capabilities, Wasm and freestanding projects
need the whole program after edits. A failed check never replaces a
successful inventory. Damaged entries or unavailable storage fall
back to checking. The cache stores file paths and digests. It never
restores syntax trees, diagnostics or machine code.

### Parallel native builds

For an ordinary hosted `build`, Kern checks and optimizes the whole
program before [partitioning the IR](ir/units.kern). Programs with
fewer than 32 live functions stay together, as do release programs
under 2,000 IR instructions and debug programs under 6,000. Above
that threshold Kern targets 2,500 instructions per release unit
and 6,000 per debug unit. Unit zero reserves space for the entry
point and C bridges. Kern then assigns the most expensive remaining
group of functions to the least loaded unit, breaking ties by source
order and unit number. In debug mode the estimate counts IR instructions.
Release estimates also account for basic blocks, possible inlining
of short direct callees and large aggregate returns. Each function
has one owning definition even when LLVM sees its body in other units.

In debug mode every function is its own group. A release build first
joins functions that LLVM would optimize together in a single module.
The strongest ties go first: a caller with the function it passes as
a callback, a sole reference inside a loop, any other sole reference,
then calls in loops to bodies too large to import from a single site.
A group stops growing at 4,000 estimated steps, or a quarter of
an average unit when that is larger.

After assignment the release planner decides which other units get
an `available_externally` copy for inlining. Eligible helpers up to 32
IR steps need one direct call. Larger eligible helpers up to 256 steps
need two call sites in that unit or one inside a loop. The planner
shares a bit mask per callee across all callers, so a site in a second
unit cannot promote the first. It skips sites marked `noinline`.
A reverse walk treats instructions between a back edge and its target
as potentially repeated. This is a cost estimate and leaves control
flow untouched. Calls that return a borrowed address follow the same
rules. An imported body also brings along the direct callees of up to
64 steps that are eligible for import, one level deep.

Below 24,000 instructions, a function whose references all fall in its
own unit keeps `internal` linkage, so LLVM can inline its last call and
drop the body. Eligible helpers of up to 64 steps also get `inlinehint`.
Larger programs skip both because they add more LLVM work than they save.
See the [import measurements](../docs/reports/selfhost-compile.md#limiting-imported-function-copies).

Once imports are fixed, a single pass over the IR records which units
need each function signature, host call, static table and source file.
Every body contributes references to its owner and to each unit that
imports it. The planner keeps the original file of inlined instructions
and includes destructor calls from generated drop code. A library
callback can cross units. Taking its address requires the adapter, while
dispatching it also needs the underlying function. Both cached and
load-balanced units use this [declaration plan](ir/units.kern).
Function IDs and frame slots remain global across units.

The [object workers](resolve/object_cache.kern) run up to 16 LLVM jobs,
limited by available CPUs and the number of units. Kern also emits LLVM
in parallel for at least four optimized units or eight debug units when
the job limit permits it. A separate worker
can compile the C runtime. Kern waits for every worker, then links in
unit order. Without `--cache`, application objects stay in the build's
temporary directory. The number of units can affect memory use, inlining and
binary layout. See the [measurements](../docs/reports/selfhost-compile.md#parallel-code-generation).

An ordinary debug build also [removes generated helpers](ir/llvm_prune.kern)
that a unit never uses, such as drops and constructors. An optimizer would
delete them, but `-O0` compiles every one. Source functions always stay.

On macOS and in split x86-64 Linux builds, Kern can overlap application
compilation, runtime preparation and a `clang -###` query for its jobs. The
[native linker](resolve/native_link.kern) then runs the link command directly.
Linux uses only a recognized `/usr/bin/ld` job with relocatable x86-64
ELF inputs. It keeps the driver's linker flags and object order. In
uncached Linux debug builds the compiler starts runtime preparation and
the query as soon as it knows the program will split, before writing LLVM.
macOS omits the LTO library only for the recognized Homebrew command with
native Mach-O inputs. Unfamiliar commands, bitcode or a failed link go
back to Clang. Adding C sources or requesting `--debug` also uses Clang.

macOS debug builds [start the runtime and the query](resolve/native_tools.kern) once
lowering and IR validation succeed, before LLVM emission. With Homebrew
Clang on Apple silicon they also compile LLVM IR with
[the `llc` next to Clang](resolve/native_codegen.kern), which skips loading the
C++ front end. Kern guesses the target version and CPU, then compares the
compile job that Clang reports. It accepts only options that `llc` received
or that cannot affect Kern's IR. After any other option, a failure or a
warning, Clang compiles the units instead. `TestSelfhostDebugBackend` requires
the same executable bytes from both paths.

Apple's tools have no `llc`. When `clang` is `/usr/bin/clang`, Kern reads
the selected developer directory (`DEVELOPER_DIR`, then `xcode-select`) and
starts that compiler's `-cc1` job itself. This skips the launcher's tool
lookup and the driver in every unit. The same comparison guards it,
including the compiler's path. Kern tries this only with Clang 21, whose
options it knows. For a new release, check its `clang -###` job and update
the lists and `apple_backend`. `TestSelfhostAppleDebugBackend` compares
executables without the linker's UUID and the signature that covers it.

Set `KERN_CODEGEN_JOBS` to a positive integer to lower the LLVM worker
limit. Invalid values and zero keep the default. For a single LLVM
module use `KERN_CODEGEN_JOBS=1` without `--cache`. Saving LLVM with
`--emit-llvm=FILE`, requesting debugger information with `--debug` or
adding C sources also keeps the module together. The automatic clean
build split does not apply to test runners, profiling, freestanding
images or WebAssembly.

### Large values in hosted LLVM

LLVM splits a first-class aggregate into scalar fields. A record holding
arrays can become thousands of values, and instruction selection slows
down sharply with their number. In both debug and release builds the
[bulk lowering](ir/llvm_bulk.kern) keeps values over 128 bytes in memory
when a single step consumes them. It writes zeros, constructed records
and copies straight into the destination. A read stays in place if any
step before its use might change memory.

A function referenced only by direct calls returns such a value through
`sret` storage and receives each large owned argument as the address
of a private copy. Calls within one frame reuse copy storage by type and
argument position. In optimized code a function with one return can
use the caller's private result buffer for the local it returns. This
requires a single-use load or move of the whole local with no intervening
writes. Parameters and locals already placed inside another value keep
their storage. A fallible return that controls cleanup of owning
output parameters still materializes the result for its tag check.
Functions whose address is taken, destructors, C
bridges, closures and the entry point keep the ordinary convention.
DWARF (`--debug`), profiling, freestanding and WebAssembly output does too, as does
any program with a packed layout.

To inspect individual Clang jobs on a split build, run this from the
checkout root with a Clang that supports `-ftime-trace`.

```sh
KERN_ROOT="$PWD" python3 bench/dev/llvm_units.py selfhost/main.kern \
  --selfhost dist/bootstrap/kern-self --rounds 3 > units.csv
```

The [profiler](../bench/dev/llvm_units.py) records each unit's LLVM
text size, definition and import counts, and Clang timings in microseconds.
Use `--reference PATH` to alternate between two compilers, or
`--opt debug` for debug builds. By default the profiler builds the
program without running it. Adding `--expect TEXT` runs each executable
and checks its output. Trace times overlap across workers and exclude
Kern's front end and final link. Measure whole builds without tracing.

For a ranked profile of the compiler's own functions use

```sh
KERN_ROOT="$PWD" python3 bench/dev/llvm_units.py selfhost/main.kern \
  --selfhost dist/bootstrap/kern-self --rounds 5 --functions functions.csv > units.csv
```

The optional [function profiler](../bench/dev/llvm_functions.py) requests
Clang's full trace, including very short passes. It reads the names,
source paths and line offsets already present in unit zero. Match the
`largest_symbol` in a slow unit to `symbol` in the same driver's
function CSV. Symbol IDs are local to a build. Use source locations to
compare revisions. Generated bodies without declarations have blank
source fields.

Each function row gives medians in microseconds after a warmup.
`unit` is the defining unit. `work_us` covers the definition and all
imported copies, with `owner_us` and `import_us` reporting those costs
separately. The profiler combines overlapping spans on a thread before
summing work across workers. Individual pass columns overlap the totals.
Medians are independent, so the columns need not add up. The unit CSV
keeps each round separate. Its `owner_work_us` and `import_work_us`
count only work performed in that unit.

The profiler tracks function pass managers, single-function inliner
groups, instruction combining, SLP, loop vectorization and machine
code generation. It attributes instruction selection and greedy
register allocation to the enclosing machine function on the same
thread. Zero can mean that Clang omitted a pass. Module passes,
multi-function inliner groups and LLVM helpers outside `@f.N` have no
individual Kern attribution. See the [self-build results](../docs/reports/selfhost-compile.md#profiling-the-compiler-by-function).

### Reusing objects across builds

Ordinary hosted `build`, native `run` and native `test` automatically
reuse C support objects across invocations and projects. This includes
the test runner when needed. Kern still compiles the application and
links a fresh executable. See the [cold and warm measurements](../docs/reports/selfhost-compile.md#automatic-runtime-reuse).

The compiler uses a private `kern-runtime-v1` directory under an
absolute `XDG_CACHE_HOME` on either platform. With that variable unset
or empty, the base is `$HOME/.cache` on Linux or `$HOME/Library/Caches`
on macOS. A relative cache location, missing home directory setting,
world-writable base or unusable directory disables automatic storage.
Use a trusted location. Deleting `kern-runtime-v1` clears the user cache.
Explicit `--cache=DIR` uses `DIR` for both kinds of objects instead.
Debugger builds, LLVM snapshots and builds with C companions bypass
object storage. The `dev` protocol retains its own in-memory objects.

`build --cache=DIR` rechecks the project, validates and optimizes its IR,
then emits [one to eight LLVM units](ir/units.kern). This works in debug
and release, including `build --tests`. The cache keeps its stable
function-ID partitioning across worker counts. Lowering the worker
limit serializes more jobs without changing the cache layout.

The [native cache](resolve/object_cache.kern) keys each object by the
emitted bytes, optimization and hook flags, Clang's reported compilation
job and metadata for the driver, frontend and reported configuration
files. It checks the object and its entry name together with SHA-256.
Unrecognized jobs, unavailable cache storage and damaged entries cause
recompilation. The linker reads a private copy of each object and builds
a fresh executable.

Kern probes Clang's compilation job while preprocessing the runtime.
On split builds this work also overlaps the LLVM jobs. Each build
runs the preprocessor again to pick up header changes, including files
that were absent on the previous build. A miss compiles the exact
preprocessed bytes used to select the entry. This keeps an edit made
after preprocessing from changing the object stored under the old key.

Hosted release builds define `KERN_RELEASE`, so the runtime omits the
debug allocation table and issues zero identity tags. In the separate
preprocessed C job, `-Os` limits the cost of expanding helpers into
diagnostics. Preprocessing and the probe use the same flags as compilation.
Application LLVM units retain the regular `-O2` pipeline.

On an automatic release cache miss Kern also checks the local compiler's
`dist/bootstrap/kern-runtime-release.obj`. The rebuild script saves this
object from the example it built and ran in a fresh explicit cache.
The object carries the same checksum as a user entry. Kern verifies it
against the expected entry name computed from the current job and
preprocessed source, then links a private copy. A hit leaves the user
cache empty. If validation fails Kern builds from source as usual.
Explicit caches remain independent of this installation.

Native packages include the same verified release object when available.
For the hosted release runtime Kern makes the kit's own source paths
relative in Clang line markers before hashing and compiling. System
header paths and flags, expanded C literals such as `__FILE__` and Clang
job and tool stamps still participate in validation. Packaging extracts
the archive at a different path and checks reuse with an empty cache.

If a different host requires a different object, the ordinary source
fallback still works. In a writable kit, `scripts/selfhost-rebuild.sh
--runtime-only` runs the existing compiler through the example check
and installs its runtime without rebuilding the compiler. Set
`KERN_NO_RUNTIME_CACHE=1` to bypass both runtime locations and compile
C directly while retaining LLVM object reuse.

Use a trusted private directory. The checksum detects accidental damage.
Anyone who can write to the cache can supply objects. Entries in
`DIR/kern-llvm-v1` and `DIR/kern-runtime-v1` are separate from the Go
driver's cache and remain until you clear them. The compiler computes
checksums in process with the [streaming digest](resolve/bench_digest.kern).

Use `--trim-paths` with `build`, `run`, `test`, `emit-asm`, `emit-llvm` or `emit-tests`
to record source files beneath the working directory as relative paths
in the runtime file table. Files outside the directory keep their paths.
The option preserves line numbers, byte spans, compiler diagnostics and
string literals. The default behavior is unchanged.

### Inspecting generated code

`emit-ir --json` and `emit-asm` work on programs and libraries. For a
library without `main`, the compiler keeps concrete definitions in release
and omits the startup wrapper. A project can exceed its declared budgets
and still use both commands to investigate the cost.

`emit-asm` sends the validated program's LLVM to Clang on stdin and captures
assembly separately from diagnostics. It uses the build's optimization
level. The host is the default. Pass `--target=TRIPLE`, set `target` in the
request or use a manifest default to select `aarch64-apple-macosx`,
`x86_64-apple-macosx`, `aarch64-unknown-linux-gnu` or
`x86_64-unknown-linux-gnu`. Clang needs the corresponding backend.
The target also selects the calling convention for narrow C arguments
and results. Cross-target assembly does not require a linker or target
runtime. Native execution remains host-only.

The [emission tests](../tests/selfhost_emission_test.go) compare text with
the decoded JSON, assemble and run the returned program, and check the
architecture of the Linux object files. A C program links the optimized
library and checks positive and negative 16-bit results. A failing Clang
process that produces partial assembly must yield a single diagnostic and
a null result.

### Inspecting ownership

Run `kern-self explain-ownership --line=13 examples/selfhost_ir/main.kern`
to inspect the declaration of `total`. Lines start at one in the first entry
file. To inspect an imported project file, pass its displayed path and
UTF-8 byte offsets on stdin. The end offset is exclusive.

```sh
printf '%s\n' '{"schema_version":"0.6","command":"explain-ownership","files":["examples/selfhost_ir/main.kern"],"span":{"file":"examples/selfhost_ir/main.kern","start":193,"end":198}}' |
  dist/bootstrap/kern-self explain-ownership
```

The query selects declarations that intersect the range. A line that
only uses a variable can return an empty `places` array. Each row lists
the declaration's state, borrows and moves across concrete instances,
the static drop point and any function contract. Accesses follow source
order, including moves. A consume entry still points to the declaration.
When several paths destroy a value, `drop_at` prefers the first explicit
drop or whole-value replacement in source order. An implicit cleanup
alone points to the declaration. Reinitializing a moved local does not
destroy the moved value.

The [report](resolve/explain.kern) records access modes during lowering
and reads cleanup from validated IR before inlining, even in release mode.
Both compilers use declaration IDs to keep shadowed locals distinct.
They omit synthetic cursor temporaries and report the edit access for a
destructor receiver once per instantiation. The
[tests](../tests/selfhost_explain_test.go) compare every reported field
across the single-file run, trap and concurrency fixtures. They also check
source declarations and states independently.

### Inspecting effects

All six `show-*` commands write schema 0.6 JSON by default. A command-line or
request target overrides the manifest's `target` field, which defaults
to the host. An explicit `--target=TRIPLE` and request target must agree.
Setting a label does not enable cross-compilation. Inspection excludes test files
and works on libraries and programs that exceed a declared budget.

The [analysis](ir/effects.kern) follows direct calls, release hooks and
destructors through nested owned values. An indirect call gets the
conservative `unknown` label. A foreign call is `assumed-unsafe`. A
`proven` summary can still include traps. As specified by the
[trap kinds schema](../specs/effect-trap-kinds/SPEC.md), `stack` is excluded
and `traps` is true exactly when `trap_kinds` is nonempty.

For inspection, the compiler lowers the prelude implementations of `Vec`
and `Box` and preserves source checks before execution-only loop changes.
Use debug mode to compare full function lists. The release inliners can
remove different functions.

### Inspecting reachable costs

Run `kern-self show-reach --opt=release --root=gate.checksum examples/gate/gate.kern`.
The report follows `gate.checksum` into `gate.fold`, locating the allocation at
`sums.push(s)` and the runtime bounds check at `xs[idx[i]]`. Each class counts
a source location once, including when multiple specializations reach it.

Repeat `--root=NAME` for more roots. The separate `--root DIR` option locates
the compiler installation. A schema 0.6 request can supply a `roots` array.
Request roots come first, followed by command-line roots, including duplicates.
A root must have a body outside the standard library and test files, and be
reachable from `main` or a C export. Any invalid roots produce diagnostics
in request order and no partial result.

The [call graph](ir/reach.kern) follows direct calls, implicit cleanup,
function references and compatible callbacks before inlining. The
[report](resolve/reach.kern) retains unsafe operations and foreign and
indirect calls from that program. It counts allocations, copies and remaining
bounds checks from the same optimized inventories as the other inspection
commands. The [tests](../tests/selfhost_reach_test.go) compare membership
and source obligations with Go, then check those three inventories against
Kern at each optimization level. Different proofs and inlining decisions
can change the reported sites.

### Checking a cost baseline

Run `dist/bootstrap/kern-self gate --human examples/gate/gate.kern` to check
the example's `kern.gate.json`. The [native driver](resolve/gate_driver.kern)
uses the manifest directory by default, accepts an explicit `--baseline=PATH`
and takes its arguments from the command line. It skips project test discovery
and source budgets. Use a separate baseline when changing compilers so a
different inliner or bounds proof cannot mask a change in the source.

```sh
compiler="$PWD/dist/bootstrap/kern-self"
"$compiler" gate --baseline=dist/bootstrap/demo.gate.json --update --opt=release --root=gate.checksum examples/gate/gate.kern
"$compiler" gate --baseline=dist/bootstrap/demo.gate.json examples/gate/gate.kern
```

Compare with the recorded roots and optimization level. Exit 2 reports
each increase in root and class order. The [comparison](resolve/gate_compare.kern)
pairs repeated expressions one at a time. It points to the first unmatched
site, lists up to ten new sites and preserves the other spans in that file.
A renamed or unreachable root fails the check.

An update inherits omitted roots and the optimization level. A new file
requires a root and defaults to debug. Providing both the roots and level
allows replacement of a damaged baseline. The [reader](resolve/gate_read.kern)
checks duplicate keys, structure, order, counts and labels. The writer
sorts the entries and renames a fully written sibling over the old file.
[Regression tests](../tests/selfhost_gate_test.go) cover all six classes,
including a cost in a helper whose caller is itself inlined away.

Run the same 21 edits through both drivers in debug and release. One
variant calls `hot` and `plain` again through function values, keeping
both roots callable. In the other, both inline into `main`.
The [property tests](../cmd/kern/gate_property_test.go)
check the counts, source locations and which functions remain after inlining.

```sh
KERN_FRONT="$PWD/dist/bootstrap/kern-self" go test -count=1 ./cmd/kern -run '^Test(Selfhost)?GateProperty$'
```

### Inspecting layouts

`show-layout` measures non-generic structs and unions with the native
[ABI rules](ir/abi.kern). Packed fields have no inter-field padding.
Union fields start after an aligned tag and share storage across variants.
The report lists concrete declarations in module-name order, including
visible non-opaque prelude types in each module. Within a module it sorts
by byte offset and keeps declaration order for ties across files.
Nested generic values contribute to their containing field's size.

### Inspecting source sites

The [site collector](ir/sites.kern) reads validated IR after any release
inlining. Each row includes a source file and a half-open byte span.
`show-allocations` attributes library allocations to their call site.
An `unknown` label means the operation may allocate, as when a vector
grows. A known size describes one payload. `show-copies` reports the
layout size of the value itself, excluding any additional heap storage.

`show-bounds-checks` groups checks by location and kind across generic
specializations and inlined calls. A single unproven occurrence keeps
the site `runtime-checked`. A proven site records the first proof.
Schemas 0.5 and 0.6 include a [reason and hint](resolve/bounds_reasons.kern)
for each remaining bounds check. A multibyte operation can have separate
overflow and bounds checks at the same span.

The native [proof engine](ir/bounds.kern) also drives code generation.
Its rules differ from Go's. For example, on a path where `n <= len(xs)`,
checked subtraction lets Kern bound the high end of `xs[:n - 1usize]`.
The subtraction can still trap when `n` is zero. Proofs describe this
inspection pass, before execution-only loop transformations.

### Structured output

`check` and `test` return a single schema 0.6 JSON object on stdout by default.
`build` and `run` also use JSON for compiler errors. A successful build
stays silent and a launched program owns its standard streams. Use
`--human` for text or `--json` for the default format. Inspection commands
such as `types` and `emit-llvm` retain their own formats.

Run `kern-self version` to read `result.schema_versions`. A native
development build reports `devel` and leaves `go` and `commit` empty.
It does not embed a Go runtime or the revision of the bootstrap compiler.

In JSON mode, `check`, `explain-ownership`, the six `show-*` commands, `emit-ir`, `emit-asm`,
`format` and `apply-structured-edit`
share a [request reader](resolve/edit_request.kern). With no filenames on
the command line, pipe one JSON document and close the input stream.
Named files take precedence over stdin. At a terminal or with empty input,
the compiler uses the manifest entry. A request can also omit `files` to
select that entry. With `--human`, `check` and the other inspection commands take
files from the command line or manifest. `show-reach` always uses JSON.

```sh
dist/bootstrap/kern-self version
printf '%s\n' '{"schema_version":"0.6","command":"check","files":["examples/testing/app.kern"]}' |
  dist/bootstrap/kern-self check
```

Responses to supported requests use the requested schema, including
diagnostics. Schema 0.2 omits diagnostic messages. Schemas 0.2 and 0.3
omit `trap_kinds` from effect summaries. Malformed input and unknown
schema versions receive a 0.6 error. A mismatched command is rejected
before the compiler opens the project.

The [diagnostic writer](resolve/diagnostic.kern) preserves the source path
and half-open byte range separately, escapes arbitrary text and sorts
findings by file, start and code. A failed check can still report which
files it read. Project and flag errors have a null result. JSON exits are
0 for success, 1 for failing tests, 2 for input diagnostics and 3 for an
internal failure. The rules in [rules.kern](resolve/rules.kern) ship with
the seed. After updating the Go registry, regenerate and verify them with

```sh
go run ./selfhost/tools/rules > selfhost/resolve/rules.kern
go test ./selfhost/tools/rules
```

### Running selected tests

```sh
dist/bootstrap/kern-self test --human --jobs=2 --run='^stack\.test_push_' examples/testing/app.kern
```

The [filter](resolve/filter.kern) matches qualified names such as
`stack.test_push_pop`. It searches by Unicode code point and supports
Unicode categories and scripts, scoped flags, named groups, quoted
literals, word boundaries and simple Unicode case folding. As in Go,
`\w` and `\b` use ASCII word characters even under `(?i)`.
For example, `(?i:stack)\.test_\p{Greek}+$` ignores case only in the
module name. Test discovery and saved regression replay use the same filter.

The [parser](resolve/filter_parse.kern) limits the expanded program to
100,000 instructions and nesting to 999 groups. These resource limits
can reject expressions accepted by Go. Invalid or oversized expressions
report `CLI_INVALID_FLAGS`. All test
signatures and directives are checked before selection. If nothing matches,
the hosted runner returns an empty suite without generating a test binary.

The [test runner](resolve/suite.kern) builds all selected configurations
before starting workers. Ordinary tests and properties run in interpreter
debug, interpreter release, native debug and native release order. Select
an engine with `--engine` or an optimization level with `--opt`. The
manifest's `opt` setting does not narrow the suite. With Clang missing,
the default reports a skipped native engine. An explicit native request
or a C companion requires Clang. Schedule replay and virtual clocks select
the interpreter. Guided search uses [one configuration](#native-property-tests).

`--jobs` accepts 1 through 256 and defaults to the available CPU count.
Workers finish a configuration before starting the next. Reports keep
file and declaration order regardless of completion order.
Each test has a fresh process. On Linux, supervised test children disable
core dumps to avoid delays from crash reporters. Run the test binary by
ordinal to debug with the system's normal core dump settings.

File-local `setup` and `teardown` share the test's thread-local state.
Tests and hooks can use `provide` to call helpers that need capabilities.
The runner cannot supply a `needs` clause on the test or hook itself. A trap or
exit ends that run immediately. Expected identity traps run only in debug.
The default deadline is 10 seconds per run. `--timeout` accepts 1 to 3600
seconds and expiry stops the test's process group.

The [report](resolve/report.kern) includes the first 65,536 stdout bytes
per run. The [interpreter](resolve/trial_io.kern) and [native](test_runner.c)
supervisors keep at least the final 65,536 stderr bytes for trap and assertion
records. When comparing configurations they store the first run's stdout
overflow in a private temporary file and compare later runs byte for byte
before cleanup. A timeout takes precedence over a mismatch, which takes
precedence over a failed expectation. An empty suite succeeds.

### Native property tests

```sh
compiler="$PWD/dist/bootstrap/kern-self"
(cd examples/properties && "$compiler" test --human --seed=42 --cases=100 --capture)
(cd examples/properties && "$compiler" test --human --run=round_trip --replay=ff,1,1)
(cd examples/property_lab && "$compiler" test --human --fuzz)
(cd examples/property_lab && "$compiler" test --engine=interp --fuzz --run=marker)
(cd examples/property_lab && "$compiler" dev --once --json --fuzz --run=marker)
```

Use `//! prop:` on an integer or boolean parameter list, or draw choices
inside a zero-argument test with `std/prop`. The [generator](resolve/property.kern)
accepts `cases=N`, `seed=N` and inclusive `range.NAME=LOW..=HIGH`.
Each trial starts a fresh process per selected mode with the same inputs.
Properties run in order after the ordinary parallel workers finish.
The [shrinker](resolve/trials.kern) tries up to 256 probes, retaining the
observed failure and its output. `--replay` runs one hexadecimal choice
tape exactly. Use `-` for the empty tape.

`test --fuzz` and `dev --fuzz` run one configuration. Kern defaults to
native execution. Use `--engine=interp` to search without Clang. The
`--clock-ns=N` flag also selects the interpreter. The default build mode
is debug unless the manifest or `--opt` selects release. Select at least
one runnable property. Use `--replay` separately to run a known input.
The [guide](resolve/guide.kern) keeps the first seven generated trials
and makes every fourth trial fresh thereafter. Other trials mutate a
choice from an input that reached a new edge. Each search retains up to
64 tapes of up to 256 words each. Saved cases and session retries can seed
the search. Shrink probes do not contribute to the coverage numbers.

[Instrumentation](ir/coverage.kern) assigns distinct IDs to user function
entries and control-flow edges after Kern optimization and before object
splitting. The [native runner](test_runner.c) and the
[interpreter](ir/interpret_coverage.kern) use the same numbering rules.
Each trial records hits from all threads in a fresh shared bitmap, so a
trap or timeout preserves the edges already executed. The limit
is 8 MiB per bitmap. Ordinary builds emit no instrumentation. The JSON
report includes `edges`, `corpus` and `mutations` in `tests[].prop.coverage`
or in `result.coverage` keyed by property name for `dev`. The Go and Kern compilers can produce different control-flow graphs. Use the saved tape to reproduce an input
across compilers or optimization levels.

[Saved inputs](resolve/regression.kern) run in filename order before new
cases. A changed argument name, type or range can invalidate a case.
The runner reports `TEST_REGRESSION` before starting tests when that happens.
[Capture](resolve/capture.kern) computes the same filenames as Go from
the JSON bytes and publishes with a hard link on the project filesystem. A failed
write returns exit 2 and retains the test report. Passing cases and timeouts
create no files. An explicit replay skips the corpus unless `--capture`
also needs to check for an existing file.

Persistent `dev` sessions [remember](resolve/dev_retry.kern) the last
minimized failure for each typed property. After saved cases, Kern retries
that input unless a saved case already covers it. A changed parameter name,
order or type discards the input, as does a range that excludes it.
If the retry passes, all scheduled cases still run with the same seed.
If it fails, Kern shrinks the new failure and stops that property early.
The response counts retries in `property_retries`, separately from
`property_cases` and `regression_cases`. A failing property's
`prop.previous` reports `pass` or `fail` when a retry ran.

### Native development sessions

Use the [native driver](resolve/dev.kern) in a hosted project. It runs
the tests immediately and watches for saves. Use `--check-only` to check
without executing code, or `--build -o PATH` to update an application.
`--once` runs one cycle. `--json` switches watch or single-cycle output
to one JSON object per cycle. Interrupt or terminate a watcher to stop it.
For [freestanding images](#freestanding-images) and
[Wasm libraries](#webassembly-libraries), select the environment or
target in `kern.mod` and use `--check-only` or send `check` over `--stdio`.

```sh
compiler="$PWD/dist/bootstrap/kern-self"
(cd examples/testing && "$compiler" dev --once --check-only)
(cd examples/testing && printf 'check\ncheck\ntest\ntest\nrun\n' | "$compiler" dev --stdio)
```

For an editor, keep `dev --stdio` open and send one command per line.
The driver flushes a schema 0.6 response before waiting for more input.
Close stdin to end the session. A bad command does not consume a sequence
number. Check `ok` and `diagnostics` on every response.

| Request | Work |
| --- | --- |
| `check` | Rediscover imports and test siblings. Check the current snapshot including tests. |
| `test` | Run tests in fresh processes. Use `--engine=interp` at startup for interpreted tests. Use startup flags such as `--run=REGEXP`, `--jobs=N`, `--cases=N`, `--seed=N`, `--replay=TAPE` and `--capture`. Read saved cases again on each request. |
| `capture` | Save the last failing property's minimized input without rerunning it. Send this before the next cycle. |
| `run` | Run the application in a new process. Use `run {"engine":"interp","args":["one"],"stdin":"two\n"}` to interpret it. All fields are optional. The engine defaults to `native` on each request. |
| `build` | Publish the application to the output set by `dev --stdio -o PATH`. A failed compile leaves the prior executable in place. |

`run` and `build` share an application snapshot that excludes automatically
discovered test files. `test` and `check` share a separate snapshot. The
default optimization mode is debug unless the manifest or `--opt` selects
release. Native execution and building need Clang. Use trusted code. A
program has the normal access of a local process. The run request returns
the first 64 KiB per stream after capture. It reads trap information
from the last 64 KiB of stderr, so a long log can have `stderr_truncated`
set while still identifying the failing call. An ordinary application
exit with code 134 reports `exit` even if the program printed JSON.
The timeout applies to the direct child. A descendant holding an output
pipe can delay completion.

The [incremental checker](resolve/dev_changes.kern) compares source bytes,
including standard library files, even when timestamps match. It reuses
syntax trees at matching discovery positions and rebuilds import edges.
On an unchanged successful snapshot, `check` skips semantic work. After
edits confined to bodies or initializers, it reruns resolution, checks
declarations and validates all constant and thread-local initializers
against their explicit types. It normally limits body typing and ownership
checks to changed functions, methods and destructors. Changing an access
constant can make two borrows in an unchanged caller overlap, even across
modules. That edit requires a full check. Replacing one string literal
with another keeps the selective path.

Generic copies and defaults can depend on concrete types supplied by
distant callers. In these projects the live checker can reuse the last
successful specialization check for numeric edits within bodies. It
compares both syntax trees and requires identical tokens outside
the numeric values, including signs, suffixes and array lengths. The
edited bodies still undergo type and ownership checks. Initializer edits
and other changes trigger full checking. The on-disk check cache lacks
the previous syntax trees and still requires a whole-project match.

Comments and spacing between tokens don't affect a check. Adding a note
above a function keeps every module result, including in projects with
generic copies. The new tree replaces the old one, so later errors use
current byte offsets. Text between bodies that contains `//!` must match
byte for byte because test directives depend on the lines around them.

If a single changed file fails to parse, a live `check` reports its syntax
errors without loading the project again. It counts that file's module as
rechecked. With several changed files it uses the ordinary loader.

A failed check preserves the last successful snapshot. The next
check compares every file against that snapshot, so a second edit cannot
hide an outstanding error in another function. Reverting exactly to the
snapshot reuses all module checks. Before the first success, or after a
change to headers, the manifest or the file inventory, the
checker runs a full check. Declared budgets can also require a full check.

`result.trees_reused` includes library trees. `hits` counts project modules
whose bodies were reused. `rechecked` lists the remaining modules.
`function` or `functions` names the edited bodies on the selective path.
`initializers` lists constants and thread-local variables whose values
changed. A `check` compares with the last successful check or compilation.
A `test` with `--affected` compares with the last completed test run.
`binary_reused` reports reuse of an in-memory program. Native runs check
the sources, manifest, runtime and, for tests, the native test helper.
For `dev --engine=interp`, the session keeps the compiled test IR while the
project and manifest match. Each request starts a fresh property search.
An interpreted `run` retains a separate application image. The worker
verifies the source inventory, reads only the image bytes from the pipe
and leaves the remaining input for the application. A test request
between two runs preserves both images. The startup test engine does
not change how applications run. A `build` always produces a native
executable. The session always executes the requested tests or
application again.

For isolated tests, use `dev --affected` or `dev --stdio --affected`.
The [session](resolve/dev_selection.kern) compares bodies and initializers
with the last completed test run. Interleaved checks never consume edits.
The [selector](resolve/affected.kern) traces calls before inlining and
follows callbacks, closures, worker functions, hooks, implicit cleanup
and resolved reads of folded constants and thread-local globals. It
keeps previous failures and tests that reach foreign code. The test
binary retains its original ordinals.

Add `--explain` for dependency paths and full-suite reasons. An unchanged
request, a changed declaration or regression corpus, or any edit without
a known caller runs the entire filtered suite. `omitted` counts tests
excluded by the selector. Use the default full suite when tests depend
on shared state or external data.

Persistent native sessions keep the last successfully linked
[objects](resolve/dev_objects.kern) in memory. After a source edit,
the compiler rechecks the program and emits LLVM again. For debug builds
it uses [one to eight LLVM modules](ir/units.kern) depending on program
size. Module zero owns the entry point, source file table, constant
storage, thread-local globals and C bridges. All modules agree on the
function signatures. Release sessions use one module so Clang can still
optimize across the whole program.

Each unchanged LLVM module skips object compilation. Runtime and
test-helper objects use a separate comparison of the support sources.
Switching optimization levels invalidates both. A failed link cannot
replace the prior objects or the published executable. Start a new
session after changing the toolchain or system headers.

When the optimization level, support sources and every LLVM module
match the last successful build byte for byte, the session reuses the
executable even after an intervening error or an edit to unused code.
It still runs the selected tests. An executable hit sets `binary_reused`
and omits the object counters.

On macOS, each persistent native debug session can retain the last two
[launched images](resolve/dev_launch.kern) up to 16 MiB each. Matching
the first page only selects a candidate. Kern creates a hard link in
the new request directory, checks the file type, mode, size and every
byte against the current in-memory executable, then uses that link for
the launch. Missing or changed files and unsupported filesystems fall
back to a fresh executable. Eviction and session teardown remove retained
files. This optimization never shares files with published builds.

For a fresh link, `result.objects` reports `units` and `hits` for LLVM
modules and `support_units` and `support_hits` for C inputs. In persistent
debug sessions, Kern asks Clang for a [linker command](resolve/dev_link.kern)
while compiling objects. It accepts one quoted job with a known absolute
linker path, the expected input marker and the expected output path.
On macOS it recognizes the standard Xcode and Command Line Tools paths.
If Clang names the `/usr/bin/ld` launcher, Kern asks `xcrun` for the
selected tool during the probe. On native Linux x86-64 it asks Clang to
prefer `/usr/bin/ld.lld`, then `/usr/bin/ld.gold`, when available.
Kern executes the validated command without a shell. A successful direct link sets `objects.planned_link`.
On supported macOS and Linux x86-64 setups the session retains that command
with empty slots for the input list and output. Before each relink it checks
the target, driver, linker, reported configuration files and platform-specific
SDK or tool search paths. A match skips the probe and sets
`objects.link_plan_reused` on success. The linker still receives fresh paths
and the Homebrew LTO check still runs against the current objects.
This metadata check cannot detect every in-place toolchain change. Restart
the session after changing the installed toolchain. No plan is saved to disk.
On Apple silicon, `run {"engine":"jit"}` hands the same objects to the
[optional in-memory runner](../docs/dev.md#optional-in-memory-runs-on-apple-silicon)
named by `KERN_DEV_JIT`. The [driver](resolve/dev_jit.kern) writes one
bundle to the request's private directory and starts the runner through a
symlink with the executable's usual name. The runner creates a marker
file just before `main`. Without the marker the request fails with a
diagnostic. With it the run is final, whatever its status. The driver
never retries or changes engines. Native and in-memory requests share
cached objects, so a later `build` only links.
`dev --engine=jit` runs a session's tests the same way. The driver starts
one runner per test and supervises it with the
[interpreter's trial code](resolve/trial_io.kern), which provides the
process group, deadline and bounded capture. A ready line on stderr
replaces the marker file, since tests run in parallel. A runner that fails
inside a test's own child leaves `suite.failed`, and the request then
reports a diagnostic instead of test results.

The [optional LLD worker](../docs/dev.md#optional-persistent-linker) accepts
the current arguments for a validated native link. It runs in a separate
process and uses the reentrant `lldMain` interface. Kern replaces the input
and output slots for each request, checks the result and reports
`objects.fast_link` only on success. The worker does a full link on each
request. It retains the linker libraries and has no incremental link state.
Script wrappers, unfamiliar commands and failed attempts use the ordinary
Clang driver. See the [paired timings](../docs/reports/dev.md#self-hosted-debug-linking).
The [Go driver](../docs/dev.md) runs guided searches in the interpreter.
See the [measured check times](../docs/reports/dev.md#self-hosted-compiler-checks)
for the compiler and stack projects.

### Suggested edits

`kern-self check` includes a schema 0.6 `fix` on diagnostics where the
compiler can suggest a local edit. It never modifies source files.
Each suggestion has one `insert` or `replace_span` operation. Coordinates
are UTF-8 byte offsets in the original file, with an exclusive end.
Use the reported `file` and the operation's own coordinates. For example,
a misspelled method can highlight `v.lenn` but replace only `lenn`.

The [resolver](resolve/suggest.kern) considers visible names and methods,
counts Unicode code point edits and breaks ties in lexical order. A numeric
suffix change preserves digit separators and must fit the destination type.
The checker can insert `own`, suggest `?` for compatible error types,
replace a bare atomic ordering or add a contract template. Fill in the
contract's assumptions before accepting it. The checker suppresses an
ordering suggestion when the replacement name is shadowed.

A null `fix` means no suggestion. To preview a suggestion, pass the
diagnostic's `fix` as `edit` along with the file list from the same check.
This example uses `jq`. The check exits with status 2 for the intentional typo.

```sh
compiler=dist/bootstrap/kern-self
"$compiler" check tests/negative/fix_method_typo.kern |
  jq '{schema_version, command:"apply-structured-edit", files:.result.files, edit:.diagnostics[0].fix}' |
  "$compiler" apply-structured-edit
"$compiler" format --human tests/negative/fix_method_typo.kern
```

`format` and `apply-structured-edit` accept a JSON request on stdin when
no paths are given. The example prints the original file in canonical form
after previewing the edit, so the original typo is still visible.
The [edit driver](resolve/edit_driver.kern) supports schemas 0.2 through
0.6 and falls back to the project manifest for omitted file lists.
Use the same paths and source revision throughout the request.
`insert`, `delete_span` and `replace_span` use the original byte offsets.
`rename_symbol` requires the name span of a declaration. It expands
resolved uses of local bindings, parameters, functions, structs and unions
across the original project. Inserts at one offset keep request order and
precede any replacement starting there.

Invalid ranges, overlaps and unresolved renames reject the whole request.
The diagnostic's `op_index` identifies the first failing operation, counting
from zero. On success, `result.applied` counts requested operations and
`result.files` includes each edited file's source and a `formatted` flag.
Inspect `diagnostics` even on success. The in-memory recheck can report
errors in the edited program. Structured edits always stay in memory.

Only `format -w` (or `format --write`) changes source files. It reads and
parses every entry before writing, skips unchanged files and leaves imports
alone. A missing file or syntax error prevents all writes. A disk error
can leave earlier files updated. With `--human`, successful writes are
silent. JSON still includes the formatted text of every requested entry.

The Go CLI provides the full request API. Both drivers support
`check --cache=DIR` with separate on-disk formats. For interactive
checks, keep a `dev --stdio` session open to reuse parsed files.
The Kern driver reports related locations for budget violations.
Diagnostic wording can differ from Go.

## Reading the resolver output

Run `resolve` without files to use the nearest enclosing `kern.mod` and
its string or array of entry paths. Explicit files replace those entries.
The loader looks for a manifest above the first file and otherwise roots
imports at the working directory. The loader reads `entry` and `stack_bytes`.
User imports name directories relative to that root.
The loader visits them breadth first in source order, reads each directory
in byte order and excludes `*_test.kern` unless explicitly named or using `check`, `test`,
`build --tests` or `emit-tests`.

`--std` selects a directory of library sources. By default, inspection
commands use the same `std` as `check`, from `KERN_ROOT` or the compiler's
installation. A standalone bootstrap tool with neither location available
can still use `std` in the working directory.
File zero is the implicit prelude. `--release` selects
the release prelude layout. Both layouts preserve the original byte offsets.
Files in the same module share the ID of the first file discovered for it.
IDs are local to one run.

Use `--bindings` to see `file:start:end name -> file:start:end` for each
resolved reference. The left range covers the use, including a qualifier
when present. The right range identifies the declaration's name. For example,
this shows where the driver gets its parser.

```sh
dist/bootstrap/kern-front resolve --bindings selfhost/main.kern | grep 'main.kern:.* ParseFile ->'
```

The [resolver](resolve/) collects module declarations before walking bodies.
It checks imports, top-level visibility, lexical scopes, type parameters
and named references. A successful run still leaves receiver fields and
methods, type-dependent variants, generic constraints, marker assertions,
ownership and type correctness for later passes. Intrinsics such as `len`
have no source declaration.

The prelude is available unqualified in every module. A module qualifier
selects that module's own declarations. For example, importing `std/time`
makes `time.nanos` available while the prelude clock remains `now_ns()`.
Interfaces and their implementations cannot impose extra `where` or
`needs` clauses on a method. The resolver diagnoses a forbidden clause
before looking up names inside it.

## Inspecting inferred types

`types` loads the project exactly as `resolve` does. It collects signatures
from **all** modules before checking bodies, so forward calls and
cross-module calls use the same rules. Every loaded standard library
function, method and destructor with a body goes through the same type and
ownership passes as user code. Runtime and interface declarations without
bodies contribute signatures only.

The `std_files` line counts loaded library files, checked bodies, calls and
generic calls. The final line counts signatures across the graph, calls in
project code and deferred expressions across the graph. `--show-types`
prints inferred types for project code and deferred ranges for every file.

```sh
dist/bootstrap/kern-front types --show-types selfhost/main.kern | grep 'main.kern:.* ParseFile :'
```

The caller sees `func(own Vec[u8], bool) -> File`. A generic declaration
can have many signatures at its use sites. For example, given
`func id[T: Copy](x: T) -> T { return x }`, the call `id(1)` in a
function returning that expression as `u8` infers `T = u8`. A call
`id(true)` in a different expression can infer `T = bool` independently.
Use `id[u8](1)` for explicit local instantiation. The seed accepts inferred
imported calls such as `lib.Id(1)` but treats `lib.Id[u8]` as indexing.
The Kern checker follows that behavior.

The [type arena](resolve/types.kern) gives each structural type a numeric
ID. Its [lookup index](resolve/intern.kern) stores IDs in a power-of-two
table with linear probing. A hit must match all four fields of the type.
Only the arena assigns new IDs, so rebuilding the index preserves the
order of specialization and emission. The [growth test](resolve/intern_test.kern)
forces a collision at the last slot and checks IDs after repeated expansion.
Named types and type parameters retain their declaration IDs. The
[call checker](resolve/instantiate.kern) substitutes type arguments in
a fresh environment for each call. It checks arity, argument types and
selected `Copy` requirements. The [expression pass](resolve/expressions.kern)
also checks literal ranges, primitive operators, conversions, conditions,
assignments and return values. It uses member signatures for fields,
receiver calls and variant payloads.

The [member index](resolve/members.kern) links each owner's fields, methods
and variants in declaration order. Separate `impl` blocks append to the
same list. Layout and pattern matching depend on that order, while
ownership tracking uses the original global member IDs for `out` fields.
The [member test](resolve/members_test.kern) checks both properties with
interleaved implementations and repeated names.

When several unions declare the same variant, the expected type selects
the constructor. In [this example](../tests/run/variant_by_expected_type.kern),
`return NotFound` constructs `A` in one function and `B` in another. With
no matching expected union, the checker reports `NAME_UNRESOLVED` and
asks for a qualified name. A constructor can also share a struct's name.
In [field_slots](../tests/run/field_slots.kern), `Box(2u64, 3u64)` builds
a `Shape` while the prelude's `Box[T]` remains available as a type.

The [SIMD checker](resolve/simd.kern) accepts numeric arrays of 2, 4, 8
or 16 lanes. Bitwise operations require integer lanes. A shuffle needs
one `u32` index per lane. A reduction returns the input's element type,
so summing two `i8` lanes yields an `i8`.

The [SIMD emitter](ir/simd.kern) preserves the normal array layout at
function boundaries. It uses LLVM vectors inside each operation and checks
every shuffle index before extracting any lane. Integer operations wrap
at the lane width. Floating reductions preserve lane order and the sign of
an all-negative-zero input. A generated test combines all 48 lane type
and width combinations in one module to check the results and exercise
shared LLVM reduction declarations.

```sh
dist/bootstrap/kern-front types --show-types tests/run/variant_by_expected_type.kern | grep ' NotFound : '
dist/bootstrap/kern-front types --show-types tests/run/simd_reduce_add.kern | grep ' simd_reduce_add : '
```

[Method selection](resolve/members.kern) binds the receiver's type
arguments first. In `Box[Page].new_with_ctx(init, s)`, the owner fixes
`T = Page`, then the callback and context determine the method's `C` and
`E`. With `Box.new(x)`, the caller leaves the owner type open too.
Writing `Box.new_with[E](init)` fixes only the method's error type.
The checker infers the element type from the initializer. The same
[call resolver](resolve/instantiate.kern) handles `b.read[Y](a)` through
an interface bound and qualified functions such as `lib.Id[u8](1)`.
It keeps value subscripts on callback fields for run-time evaluation.

Taking a [function value](resolve/expressions.kern) requires every type
argument up front. In `f := S[u8].make[u16]`, the compiler checks bounds
using both arguments and records the owner and method arguments separately.
The resulting callback can pass through another generic function. The
[callback tests](../tests/selfhost_qualified_values_test.go) exercise
this path with a renamed implementation parameter and a qualified import.
For `Box[u64].new_with[u8]` and other constructors with dedicated IR,
the [lowerer](resolve/lower_instances.kern) emits a callable function
only when the program takes its address.

Inspect these signatures with the following commands.

```sh
dist/bootstrap/kern-front types --show-types tests/run/box_new_with_ctx.kern | grep ' new_with_ctx : '
dist/bootstrap/kern-front types --show-types tests/run/iface_static_call.kern | grep ' both : '
```

The [constraint checker](resolve/constraints.kern) indexes declared
implementations across modules before reading signatures. A type needs
an explicit `impl` to satisfy an interface, even if its methods already
match. Inside a generic body, an interface bound supplies both receiver
methods and static functions. An owner bound such as `where K: Hashable`
applies only to that method and its calls. The
[implementation checker](resolve/interfaces.kern) substitutes `Self` and
interface arguments, pairs method type parameters by position and compares
their bounds, receiver conventions, parameter types and results.

For `U: Read[T]`, the checker retains the argument list with the bound.
It binds the receiver's parameters and the method's inferred arguments
before checking a condition such as `where C: Read[V]`. A generic
implementation may use different names for its parameters. The checker
substitutes the concrete owner's arguments into the implementation before
comparing it with the required interface. The [dispatch tests](../tests/selfhost_interface_args_test.go)
exercise two different result widths in the same program.

## Closures and threads

A [closure](resolve/closures.kern) gets its parameter and result types
from the call that accepts it. The checker follows nested captures by
declaration ID. A closure borrows a whole binding when the caller evaluates
the closure argument. The binding must already be fully initialized and
available, even if the callback immediately overwrites it. This includes
the `self` binding of a destructor. Replacing a captured owner destroys
the old value through the borrow. The caller owns the replacement.

The capture stays live while the caller evaluates later arguments. Those
arguments can read a shared capture, but cannot move it or edit it. A
mutable capture also excludes reads. An edit to an aliased match payload
counts as an edit to the captured subject. A read-only slice inside the
closure can coexist with a shared argument.

A plain function pointer can return one or more borrows tied to a single
borrowed input. A single address uses `IndirectAddr`. A slice travels as
a descriptor. For multiple results, `with` evaluates the callback once
and projects each address or descriptor from the returned `AccessGroup`
with `AccessPart`. The [validator](ir/validate_memory.kern) checks the
signature, field indices and types. It follows each projection back to
the original argument so a returned borrow cannot outlive a local.

Intrinsics and accessors with `release` cannot become plain function
pointers. An intrinsic has no address and a plain pointer has no place
to carry the cleanup hook. Call these functions directly. Closures
cannot return a borrow.

[Spawn checking](resolve/spawn.kern) uses the callback signature to type
the remaining arguments. A callback returning `bool` makes
`thread.spawn` return `Result[Thread[bool], SpawnErr]`. A scoped spawn
returns a `Join[bool]` inside that result. Scoped workers can borrow data
that lives through the join. Two workers can edit different fields of a
struct, but two simultaneous edits to the same field conflict.

[Native workers](ir/worker.kern) share one LLVM entry function per callback
signature. A spawn passes a copy of the callback and its arguments to
the runtime, with space reserved for the result. A scoped worker can
receive an address or slice. Independent workers require owned or copied
values. On failed spawn the caller destroys the owned arguments in source
order. On success the worker owns those arguments. The result moves to
the caller on `join` or `get`. Dropping an unused handle supplies the runtime
with the result destructor, and dropping the scope joins its workers.
A retained `Join` can still retrieve its result after the scope ends.

[Atomic operations](ir/llvm_atomic.kern) work on inline cells at their natural
alignment, including elements of arrays, boxes and vectors. Boolean cells
occupy a byte. The checker and [IR validator](ir/atomic.kern) share the
ordering rules. Compare-exchange returns the old value in both variants
of `Result[T,T]`. The success bit selects the tag. Parking uses the same
`Atomic[u32]` address as loads and stores.

[Shared owners and mutexes](ir/handles.kern) transfer their payload to the
hosted runtime. A clone increments the shared reference count. The final
drop supplies the payload destructor, as does a failed `try_new`. Taking a
lock creates an owning guard slot. Dropping that slot unlocks the mutex on
fallthrough, return, error propagation or loop exit. A wait requires a live
guard and resumes with the lock held. A temporary guard used as an assignment
or exchange target ends immediately after the write.

The [process ABI](ir/host.kern) maps ten arguments of `proc_spawn` to
seventeen C arguments. Each of the seven slices contributes a pointer and
a length. The validator distinguishes signed 32-bit descriptor and status
buffers from byte and 64-bit word slices. The ordinary
[`std/process` implementation](../std/process.kern) handles pipe ownership,
timeouts and concurrent reads. [Failure injection](../tests/run/std_process_output_faults.kern)
checks how it reports a failed reader, writer or worker startup.

```sh
dist/bootstrap/kern-front types --show-types tests/run/closure_basic.kern | grep ' : closure('
dist/bootstrap/kern-front types --show-types tests/run/thread_queries.kern | grep ' spawn : '
dist/bootstrap/kern-front types --show-types tests/run/scoped_sum.kern | grep ' spawn : '
```

The [marker checks](resolve/markers.kern) follow instantiated fields and
union payloads, apply the prelude's container rules and evaluate conditions
on explicit marker assertions. Spawn arguments transferred to a worker
and results sent back require `Send`. A scoped view requires `Share`.
Signature checks that depend on markers wait until all declarations are
available, including later destructors and assertions.

### Scoped worker lifetimes

A worker's borrow lasts until the enclosing `with s := thread.scope()`
exits. Getting a result or dropping a join handle leaves the borrow in
place. A parent may read alongside a worker's `view`. An `edit` excludes
overlapping reads and writes. Distinct fields and provably disjoint
constant indices remain available.

Each control path carries its own set of active worker borrows. A join
keeps the union from paths that reach it. If a new borrow can reach the
next loop iteration, the checker walks the body once more with that borrow
live. A scope inside the loop releases its borrows even on `continue`.
The checker follows projected storage through local aliases and keeps
separate slots from a multi-access binding distinct.

An alias of a scope can start a worker. Ending the alias leaves the worker
running until the original scope joins it. A callback can also start a
worker in a captured scope. The checker keeps those borrows on fallthrough,
`return` and `?` paths and checks whether the callback can safely run
again. A scope created inside the callback joins its workers on each exit.

The [lifetime tests](../tests/selfhost_types_test.go) check the same
programs against both compilers in debug and release. The
[Go checker](../compiler/check/workers.go) records the accesses in a loop
and checks them against workers that can reach the next iteration. Both
checkers require a lexical scope for worker borrows, reject temporaries
that would expire before the join and reject `out` arguments that would
require synchronous initialization. The
[developer session tests](../tests/selfhost_dev_test.go) compare incremental
diagnostics with clean checks after edits and repairs.

## Capability injection

The [capability checker](resolve/capabilities.kern) treats each entry in a
function's `needs` clause as an implicit parameter constrained by the
capability's interface. Explicit type arguments and ordinary call arguments
keep their original positions. A method or function can forward a requirement
through another call. A closure can capture it.

A plain function pointer cannot carry those providers. When a callback
requires capabilities, both compilers report `TYPE_MISMATCH` before
checking generic arity. Supplying a type argument cannot supply a provider.

`provide` checks every initializer in the enclosing scope, then makes the
new providers available together. Nested blocks can replace one provider
while leaving the others in place. The checker matches requirements by
declaration ID, checks the provider's interface and access permissions,
and checks for conflicting borrows at the call.

```sh
dist/bootstrap/kern-front types --show-types tests/run/capability_stdlib.kern | grep ' needs '
```

Each trace gives the call's byte range, the capability and the range of
the binding that supplies it. For example, the call to `save_stamp` uses
`time.clock` backed by `FakeClock` and `edit io.fs` backed by `MemFs`.
The final call to `elapsed_since` uses `SystemClock`.

The [Kern specializer](resolve/lower_instances.kern) includes the concrete
provider types in the key for each instance. Both clocks can implement the
same interface and still select different methods. Calls pass provider
addresses after the explicit arguments. A place keeps its original storage
and permissions. A value expression initializes a private local once per
block, even when it names a constant backed by a shared table. An edit
provider can change that local without changing the constant. Cleanup runs
when the block exits, including on early return. The [closure pass](resolve/lower_closure.kern) follows
implicit arguments even if the closure never names the provider itself.

## Multi-value `with` bindings

The [access checker](resolve/access.kern) types the subject once in the
outer scope. Each name takes the type and permission of the corresponding
result. For example, the [pool swap](../tests/run/poolin_get2.kern) edits
two cells without copying either cell.

```kern
with x, y := p.get2(ids[1], ids[10]) {
    t := x.v
    x.v = y.v
    y.v = t
}
```

```sh
dist/bootstrap/kern-front types --show-types tests/run/poolin_get2.kern | grep -E ' (get2|x|y) : '
```

The declaration ranges show `x : edit[C]` and `y : edit[C]`. Uses inside
the block have type `C`. A function can also return a mix of `view` and
`edit` results. A write through a view fails even if another result permits
edits. Each result needs its own name, and a plain `:=` cannot store the
tuple.

A multi-access producer must contain an `unsafe` block and carry a contract.
The producer is responsible for disjointness. The checker keeps separate
borrow identities for the results and checks direct uses of the original
place while the block is active. Both results still depend on the pool's
lifetime. Two scoped workers can edit different results, but the pool must
live through the join. Returning a slot derived from a local pool also fails.

## Ownership and initialization

The checker finishes typing the entire project before starting ownership.
A type error in the caller takes precedence over an ownership error in
a generic method, even across files. Once types are valid, each function,
method and destructor gets independent flow state.

A read of moved or uninitialized storage, an invalid capture or an
`out` argument that is already live marks the affected binding on that
path. The checker can still diagnose the other arm and unrelated locals.
It avoids deriving another move or initialization error from that binding
at the join. When the join itself finds inconsistent states, it reports
each affected binding once and continues checking unrelated uses. Multiple
diagnostics with the same file, start offset and code sort by message.
A whole assignment or fresh `out` initialization starts a new lifetime.
Other errors can still stop the current body.

After a bad read of an `out` parameter, the checker still tracks field
writes and intersects the initialized fields at joins. A successful return
requires every field on every path, whichever branch appears first.

The [flow tests](../tests/selfhost_flow_test.go) specify the ordered codes
and byte spans for 768 combinations of starting state, actions and control
flow. They cover `if`, `match`, two loop exits and a loop with a
`continue`. Separate checks cover multiple bindings at a join, short-circuit
evaluation, repeated continues, partial outputs and a five-step edit
sequence compared with fresh checks as individual errors are repaired.

During typing, record literals, match subjects and synchronization calls
check for errors produced by that operation. A diagnostic in a previous
statement cannot disable those checks or invalidate a later borrow.

When a write to a Copy payload makes a `match` arm borrow its subject,
an access conflict includes the earliest such write as a related byte
range. The [match tests](../tests/selfhost_match_edit_test.go) cover
nested arms, closures, projections, thread-local storage and moving that
write during a `dev` session. If a non-Copy payload already requires the
borrow, the diagnostic omits the related write.

Each call records the range of implicit capability arguments selected
during typing. The ownership pass, closure capture analysis and lowering
all use that range. Two files can assign the same syntax node number to
different calls without sharing a provider.

The checker walks each body in evaluation order. It uses instantiated
signatures to distinguish borrowing
from consuming a value. For example, `len(v)` leaves a vector live even
when its elements are move-only. Passing the vector to an `own` parameter
moves it. Assigning a new vector to the same variable makes it live again.

[Flow state](resolve/flow.kern) follows declaration IDs, so a shadowing
declaration cannot restore an outer variable. At a [control-flow
join](resolve/control.kern), only paths that reach the join count. A loop
checks its condition again on paths that reach the next iteration, including
`continue`. A short-circuit expression checks both the path that evaluates
the right operand and the one that skips it.

The [exit analysis](resolve/exits.kern) checks each function and closure
independently. A closure inside a loop cannot break out of its caller.
Value functions must return or stop on every path. A literal `while true`
has no path around its body, so a variable initialized on every reachable
`break` is ready to use after the loop. A worker spawned on an earlier
iteration can still hold a borrow on a later `break`.

The checker intersects the initialized fields of an `out` struct at each
join. If the branches write disjoint fields, no field is guaranteed.
Each path back to the head of a loop must preserve every field guaranteed
at entry. A failed call forwarding the same storage clears it, so writing
a different field before `continue` cannot restore the entry state.
Cleanup follows the actual writes on each path.

A successful return requires all fields. Parentheses around a core
`Result.Err` constructor preserve the failure path. A function or method
named `Err` can return success and must satisfy the normal output checks.
A fallible call with an `out` argument must itself be the operand of
`?` or the subject of a `match`. Parentheses preserve this relationship.
In `keep(fill(out p))?`, the `?` handles only `keep`. The checker flags
`fill(out p)` even inside a condition, return or callback. It suggests
inserting `?` only for a standalone call with a compatible error type.
The [output tests](../tests/selfhost_output_test.go) compare clean and
incremental diagnostics and trace destruction when the call is a loop
condition that can succeed, stop the loop or propagate an error.

[Borrow checks](resolve/loans.kern) distinguish disjoint fields, keep
arguments borrowed through a call and protect a `with` subject for the
duration of its block. Returning a reference through a helper still fails
if it depends on a mutex guard that will release at block exit.
A parent may lock a mutex while a scoped worker holds a shared view of
it. The guard freezes the mutex locally and borrows its contents separately.
The [scoped worker tests](../tests/selfhost_types_test.go) reject a parent
write while a worker borrows those contents, and a lock while a worker
has exclusive access to the mutex.
The [projection tests](../tests/selfhost_projection_ownership_test.go)
check that a returned access stays live while a subscript evaluates its
index or bounds. They also cover moves through borrowed fields and
elements, including inferred array initializers.

```sh
# Reports OWN_CONDITIONAL_MOVE for b, then accepts the matching drop.
dist/bootstrap/kern-front types tests/negative/conditional_move.kern
dist/bootstrap/kern-front types tests/negative/conditional_move_ok.kern
```

## Limits of type checking

**This is a partial check.** Status 0 means the implemented checks found
no errors. `deferred` counts visited expression nodes without a known type.
One missing type can affect several surrounding expressions. Use
`--show-types` to locate the corresponding ranges. A zero count still
leaves work for effects, control flow, layout and full ownership parity.
The Go implementation remains the reference for broader language coverage.

## Rebuilding without Go

`scripts/bootstrap.sh` builds stage 1 (`kern-front`) with the pinned
reference seed. Keep a trusted copy of the resulting `kern-self` after
the next step. Record its SHA-256 separately. A future checkout can start
from that compiler on the same host platform.

```sh
KERN_FRONT=/path/to/trusted/kern-self KERN_FRONT_SHA256="${TRUSTED_SHA256:?}" scripts/selfhost-rebuild.sh --keep-seed
export PATH="$PWD/dist/bootstrap:$PATH"
kern test --opt=release selfhost/main.kern
```

Use `--keep-seed` once on a fresh checkout with a seed that supports
`--trim-paths` and a filesystem supporting hard links. It saves the
verified input and digest only after the build and tests pass. It refuses
to replace an existing seed or digest. Omit the flag for a one-time build.

Run [the recovery check](../scripts/selfhost-recovery.sh) to rehearse a
clean rebuild in a temporary tree. It defaults to the current `kern-self`.
For an archived seed, provide the separately recorded digest.

```sh
KERN_FRONT=/path/to/trusted/kern-self KERN_FRONT_SHA256="$TRUSTED_SHA256" scripts/selfhost-recovery.sh
```

The check rejects a missing or incorrect digest and an invalid initial
build. It saves the verified seed, moves the checkout, removes the external
copy and rebuilds again. A broken update must leave the installed compiler
byte-identical. The moved checkout must run the build helper, the clock and
filesystem example, the C round trip and the stack tests. A `dev --stdio`
session also verifies test and application binary reuse.
The default digest checks the copy only. It cannot establish trust in an
unknown binary.

The [rebuild script](../scripts/selfhost-rebuild.sh) copies the input
compiler into a temporary directory and checks the supplied digest before
executing it. With no environment overrides it uses the retained or
packaged seed, checking `seed.sha256` on each rebuild. An incomplete
pair stops the build. If both are absent, it uses the local `kern-front`.
It blocks `go` on `PATH` and records attempted invocations.
The seed emits LLVM and the script links stage 2 so older seeds still work.
Stage 2 uses its own `build --emit-llvm=FILE` command to create stage 3.
Stage 3 emits the same module once more. The LLVM from stages 2 and 3 must
match exactly. The script reports
any difference from the input compiler, which may be an older release
with a different emitter. Each build
uses the same checkout path since file names are embedded in trap records.
The script also compares the two linked binaries and reports a match.
Both links use the same output basename, which the macOS linker embeds
in the ad hoc signature. Metadata can still differ across toolchains.

Before publishing `kern-self`, the script checks the project manifest,
executes the sum example and compiles and runs the compiler tests. The
[test driver](resolve/lower_tests.kern) runs zero-argument, unit-returning
`test_*` functions from `*_test.kern` in reachable project modules. It
prints one line per passing function. Each test runs in its own process,
so thread-local values start fresh and `exit(0)` ends only the current test.
`expect(false)` traps at the assertion's source span. A contiguous comment
block above a test may specify `//! expect: return` or `//! expect: trap KIND`.
For an expected trap, the [test helper](test_runner.c) checks the kind
reported by the child's runtime handler over a separate pipe. A different
trap, normal return or plain exit fails the test. The standalone binary
stops on the first failure. The hosted `test` command collects every
verdict and uses the runtime trap record on stderr, as the Go runner does.
Use `kern-self test` for filtering and [properties](#native-property-tests).
The standalone `build --tests` and `emit-tests` drivers reject properties.
Use [interpreted tests](#interpreted-tests-and-schedule-replay) to reproduce a thread schedule.

```sh
dist/bootstrap/kern-self build -o dist/bootstrap/stack-tests --tests examples/testing/app.kern
dist/bootstrap/stack-tests    # four passes including bounds and overflow
dist/bootstrap/stack-tests 1  # run just the second test
```

Invoking a test binary without arguments runs the suite. A single decimal
argument selects the zero-based test in discovery order and exposes the
raw outcome, including a trap if the test expects one. An invalid selector
returns status 2. The rebuild runs every compiler test in both modes.
It checks the debug runner's allocation report and one additional report
per compiler test. The release suite must produce no allocation reports.

### Interpreted tests and schedule replay

`kern-self test --engine=interp` runs the selected tests without Clang
or a linker. The supervisor compiles the selected suite once per build
mode. It keeps the validated IR in memory and sends it over a private
pipe to a fresh process for each test, property input or schedule seed.
The child reopens and parses the project, checks the ordered source
fingerprint and build mode, then validates the IR before selecting the
test. A source change aborts the run. The per-test timeout includes
transfer and startup. Test hooks, ordinary property
trials and saved cases use the same test report as native execution.
C companions still need native execution. Guided `--fuzz` searches cannot
be combined with schedule replay.

```sh
dist/bootstrap/kern-self test --engine=interp --human examples/testing/app.kern
dist/bootstrap/kern-self test --det-runs=8 --seed=3 --opt=debug examples/testing/app.kern
dist/bootstrap/kern-self test --det-seed=6 --run='test_push' examples/testing/app.kern
```

Use [virtual time](../docs/stdlib.md#deterministic-time-in-tests) with
`test --clock-ns=17`. This selects the interpreter and resets its clock
for each trial, including individual property inputs and schedule seeds.
Threads share one clock. Explicit sleeps advance it immediately. Host I/O
and the supervisor timeout still use real time.

For a concurrent test, put `//! det_sched: runs=25 seed=1` immediately
above its declaration. A selected directive switches the suite to the
interpreter unless you explicitly requested native execution, which
reports an error. The directive applies to that test only. A test cannot
combine `det_sched` and `prop`.

* `--det-sched` explores 16 schedules starting at seed 1 for ordinary
  tests. A directive supplies its own defaults.
* `--det-runs=N` sets the count from 1 to 10000. `--seed=N` sets the
  first seed. Each successful schedule advances the seed by one.
* `--det-seed=N` takes precedence and runs one schedule. The first
  failure stops the search for that test. The human report includes
  this replay flag. JSON includes `det_sched.failing_seed` and marks
  a detected deadlock with `det_sched.deadlock`.

The [scheduler](ir/interpret_schedule.kern) chooses among runnable guest
threads at synchronization points using their stable IDs. Seed zero
uses the same random sequence as seed one. A timed synchronization wait
can expire when there are no runnable threads. If only untimed waits
remain, the interpreter reports an explicit trap. Host I/O, real sleeps,
external signals and the wall clock can still vary across runs. A pure
spin loop without synchronization can reach the supervisor timeout.

### Native compiler kits

[Package a development kit](../scripts/selfhost-package.sh) from the
current working sources. A local `kern-self` that supports `--trim-paths`
is the default input. To use an archived seed, set `KERN_FRONT` and
`KERN_FRONT_SHA256` as above. Run the normal rebuild first for older
seeds that predate the flag.

```sh
scripts/selfhost-package.sh
scripts/selfhost-package-test.sh
```

The first command writes a host archive and its SHA-256 file to
`dist/seeds/`. Pass a different output directory as the sole argument
to archive them outside `dist`. The Go release script preserves the
bootstrap directory and native kits.
Keep a trusted copy of the digest separately. Verify it before extracting
into an empty directory. Read the [kit instructions](PACKAGE.md) for the
first build and recovery commands.

For a [versioned local release](../docs/releasing.md#local-native-release-rehearsal),
run `scripts/release.sh --selfhost v0.0.0-local.1`. This uses a snapshot
of the current commit and retains the archive after package testing.
The version command shows the first 12 characters of the source commit.
Development kits built directly from the working directory leave the
commit field empty.

The [staging script](../scripts/selfhost-stage.sh) copies only the source
groups needed for the hosted compiler, runtime, examples and recovery.
Packaging builds a fresh compiler in that tree. It checks consecutive
LLVM outputs and all compiler tests, normalizes archive metadata and
runs a program and the four stack tests from an extracted copy.
The package test also replaces the seed with a marker program to verify
that digest failure prevents execution. It rebuilds and repackages from
a different directory, compares both archives and tests a failed update.

In a kit, `bin/kern` resolves to `dist/bootstrap/kern-self`, initially
a link to `kern-seed`. The rebuild script verifies the seed against
`seed.sha256`, uses `--trim-paths` and replaces only the working compiler.
The seed remains available for recovery. The bundled checksum detects a
changed file after extraction. Trust in the archive comes from the
independently recorded digest.

The tested hosts are macOS arm64 and Linux x86-64. Building requires the
host Clang toolchain and system headers. The scripts use Bash, `shasum`,
tar and gzip. Reproducibility here means two builds on the same host
with the same sources and toolchain.

## WebAssembly libraries

The self-hosted driver accepts `--target=wasm32` and `--target=wasm64`,
including their full `-unknown-unknown` triples, for library checks,
assembly and builds. It selects
the entry module's C definitions before inlining. The reachability graph
includes indirect calls and destructors. Only live code can introduce an
unavailable operation or a conflicting external symbol. The compiler
checks the linked module's imports, exports, signatures and memory before
adding the ABI marker (2 for Wasm32, 1 for Wasm64). The kit ships the C arithmetic helpers.

Run `scripts/test-wasm64.sh --selfhost` to qualify a rebuilt compiler
with Go blocked. Set `KERN_FRONT` to test an unpacked kit. The
[release guide](../docs/releasing.md#wasm64-qualification) also describes
the browser tests. To separate compilation from execution, run
`tests/wasm64/build.sh "$PWD/dist/bootstrap/kern-self" /tmp/kern-wasm64`
and then `tests/wasm64/verify.sh /tmp/kern-wasm64` from the repository root.
The second step needs Memory64 support in Node, Chrome and Python Wasmtime.
The [Wasm library tests](../tests/selfhost_wasm_library_test.go) exercise
both targets and check target-dependent layout, literal limits, oversized
generic instantiations and stack guards. Wasm32 uses four-byte pointers,
`usize` and `isize`. Fixed-width 64-bit fields retain eight-byte alignment.
A Wasm32 library rejects live objects of 4 GiB or more. Before emitting
LLVM, the compiler rejects individual stack slots of 2 GiB or more.
Clang checks the final frame size after optimization and register spills.

Use `dev --check-only` with a Wasm target in `kern.mod` to validate
the library after each edit. The language server and structured edit
previews apply the target's word size before the first export exists.
The cost gate also accepts the target from the manifest or `--target`.
It still needs a live root.

## Running without Clang

Once you have built the compiler, run this from the checkout root.

```sh
KERN_ROOT="$PWD" dist/bootstrap/kern-self run --engine=interp tests/run/hello.kern
```

The program prints `hello, kern` and then `7`. The driver checks the source
and executes validated IR directly. It needs the standard library sources.
It skips LLVM generation, assembly and linking. Use `--` to pass arguments
and `--opt=debug` or `--opt=release` to select the optimization level.

The interpreter supports integer and floating-point arithmetic, SIMD,
control flow, slices, aggregates, closures, vectors, boxes, destructors
and in-place initializers. Copying an array of owned values runs the
element copier in index order, including for nested arrays.

Floating-point operations preserve the declared precision. Converting an
integer directly to `f32` rounds once. Converting a float to an integer
truncates toward zero and traps on NaN, infinity or an out-of-range result.

Raw pointers address guest allocations. The interpreter checks the size
and alignment on free and reallocation. A failed reallocation leaves the
old block live. To exercise an allocation failure in a debug program, try

```sh
KERN_ROOT="$PWD" dist/bootstrap/kern-self run --engine=interp --test-hooks tests/run/box_try_new_oom.kern
```

`testing.fail_next_alloc()` affects the next guest allocation. Calling
a function or appending within reserved capacity leaves the hook armed.
Debug programs can also simulate a failed spawn, random request or pipe
operation.

The interpreter schedules guest workers in round-robin order. A worker
can run for up to 128 IR steps before another runnable worker gets a
turn. Each has its own stack, cleanup actions, thread ID and thread-local
storage. Scoped workers can borrow their parent's data. Leaving the scope
waits for its workers in spawn order. Dropping an independent thread
handle detaches the worker.

Atomics, mutexes, condition variables and timed waits operate on guest
memory. When other workers are live, native helper threads handle blocking
pipe, file and socket operations with their own buffers. Use native builds
to measure parallel performance and the Go driver for schedule exploration.

Hosted programs can read and write files, use standard streams, query
the environment and clocks, launch child processes, and use sockets and
pollers. These operations have real effects on the host. The interpreter
keeps a table of files, pipes, sockets and child handles for each run.
For example, pipe compressed data into the system gzip reader.

```sh
printf 'hello from Kern\n' | KERN_ROOT="$PWD" dist/bootstrap/kern-self run --engine=interp examples/kzip/kzip.kern -- -c | gzip -dc
```

[Signals](ir/interpret_signal.kern) use the running process's dispositions.
A blocking signal wait can run on a helper thread so that another guest
worker can raise the signal. The runtime owns the signal pipe. A guest
can watch it with a poller without taking ownership of the descriptor.

[Page allocations and mapped files](ir/interpret_map.kern) use page-aligned
guest addresses. Anonymous pages start zeroed. File mappings use shared
OS memory and outlive the open file. A write through one mapping is visible
through the others before `sync()`. The interpreter reserves the length
of each mapping in its guest storage budget. It copies the affected bytes
between the file mapping and guest storage on access.

For hosted programs, `run --engine=interp --backtrace` prints a second
JSON record after the default trap diagnostic. Set `KERN_BACKTRACE=1`
to enable traces or `KERN_BACKTRACE=0` to suppress them even with the flag.
The trace includes up to 64 source frames from the trapping thread.
Release inlining can remove frames.

A [custom trap handler](ir/interpret_trap.kern) runs on the trapping
thread with its thread-local storage intact. It owns all output. Returning
or trapping again ends execution with status 134 without a default record,
backtrace or guest cleanup. Pass the original value from `trap.set_handler`
back to it to restore the default behavior. Follow the [handler safety
rules](../docs/decisions/ADR-012-trap-handler-obligation.md) for every
trap kind. Stick to unbuffered output, atomics and computation on existing
data. The interpreter does not enforce these restrictions.

The interpreter checks reachable functions before execution. Unsupported
IR operations produce `CLI_INVALID_FLAGS` with a source location. There
is no automatic fallback. An [inline assembly instruction](../docs/ownership.md)
or a call to an imported C function traps with kind `explicit` when
reached. Passing a foreign function as a value is allowed. Invoking it
or spawning it as a worker traps at that operation. Use native execution
to run assembly templates or link C companions.
The interpreter supports `run` and [hosted tests](#interpreted-tests-and-schedule-replay). See the [coverage report](../docs/reports/selfhost-correctness.md#interpreted-execution).

The interpreter limits guest storage for static data, frames and heap
objects to 256 MiB in total. The stack limit applies separately. The
interpreter calculates fixed slot and instruction offsets once per
function. Each call pays for its own frame, inline data and dynamic
addresses. Frame sizes can differ from native code. With `--env=freestanding`, trap and
halt records go to standard output. The interpreter also emulates the
PL011 console on QEMU virt. A volatile integer store to its data register
at `0x0900_0000` writes the low byte to standard output. A live guest
allocation at that address retains ordinary memory semantics.
Use QEMU to test actual image startup.

## Freestanding images

`check`, `build`, `run` and inspection commands accept `--env=freestanding`
or `"env":"freestanding"` in `kern.mod`. The default is
`aarch64-unknown-none-elf` on QEMU virt. Use `--target=x86_64-unknown-none-elf`
for q35. `run` selects the interpreter automatically. Inspection and
interpreted execution require no board files. Only an image build reads
the board, startup and linker inputs. Explicit native execution, `test`
and `dev` execution still require hosted programs. When `kern.mod` selects
freestanding, `dev --check-only` and the `check` request over `dev --stdio`
check production code for hosted calls. Unchanged sources can reuse a
successful check. Edits trigger a fresh availability check across the
program, including unchanged callers.

`build` accepts `--board=FILE`, `--startup=FILE`, `--linker-script=FILE`,
`--heap-bytes=N` and `--stack-bytes=N`. Manifest names are `board`,
`startup`, `linker_script`, `heap_bytes` and `stack_bytes`. CLI values override
the manifest. The heap must be a multiple of 16 bytes from 16 through
1073741824. Stack sizes round up to 16 bytes. Each function checks its
stack pointer against the startup limit unless the caller explicitly
passes `--unsafe-no-stack-check`. Hosted test runners, object caching,
C companion files and backtraces are unavailable in this mode.

The [availability pass](ir/availability.kern) checks production functions
before inlining. It follows library calls, references and automatic cleanup
and merges missing runtime entries at the source span. When the runtime
changes, regenerate its symbol list with
`go run ./selfhost/tools/provided > selfhost/ir/provided.kern`.
The generated table ships in the kit. Using it requires no Go toolchain.

The [recursive layout regression](../tests/selfhost_recursive_layout_test.go)
checks that generic records whose parameters only flow to the next boxed
or vector element can share a finite representation. Concrete method and
function specializations still use their original type arguments.

The [image builder](resolve/image.kern) links a static ELF with `ld.lld`
and uses `llvm-objcopy` for the 32-bit Multiboot container on x86-64.
Without `ld.lld` it produces an archive of five objects, including the
floating-point text implementation. See the [board guide](../docs/freestanding-porting.md).

## First native programs

After bootstrap, these commands use the selected compiler, Clang and
the existing C runtime. Run them from the repository root.

```sh
dist/bootstrap/kern-front emit-ir examples/selfhost_ir/main.kern
dist/bootstrap/kern-front emit-llvm examples/selfhost_ir/main.kern > dist/bootstrap/sum.ll
dist/bootstrap/kern-self build -o dist/bootstrap/sum --opt=release examples/selfhost_ir/main.kern
dist/bootstrap/sum
```

The [example](../examples/selfhost_ir/main.kern) prints `sum = 50`. The
[build script](../scripts/selfhost-build.sh) can also use a project's
`kern.mod` when run from the project directory with no named files.
It uses Clang at `-O0` by default. `--release` selects the release prelude
and `-O2`. Both modes keep arithmetic overflow checks and remove a bounds
check only when the compiler proves the access is in range.

For a configured stack, `--stack-bytes=N` overrides the manifest's
`stack_bytes`. Both accept integers from 65536 through 1073741824.
The hosted runtime reads `KERN_STACK_BYTES` at startup and gives it
precedence over the build setting.

Pass `--c-source=FILE.c` once per C companion, before the Kern files.
This [round trip](../tests/ffi/roundtrip.kern) prints `-41` and `60000`.

```sh
dist/bootstrap/kern-self build -o dist/bootstrap/roundtrip --opt=release \
  --c-source=tests/ffi/roundtrip.c tests/ffi/roundtrip.kern
dist/bootstrap/roundtrip
```

For a Clang installation with the corresponding runtime, pass
`--sanitize=address` or `--sanitize=thread` to the build script. The helper marks generated
LLVM functions for instrumentation and passes the same sanitizer flag
when compiling the C runtime and linking the executable.

```sh
scripts/selfhost-build.sh -o dist/bootstrap/counter --release --sanitize=thread tests/concurrency/atomic_counter.kern
dist/bootstrap/counter | diff -u tests/concurrency/atomic_counter.out -
```

The test runtime has a one-shot allocation failure hook. Enable it with
`--test-hooks` to check that the [fallible Box constructors](../tests/run/box_try_new_oom.kern)
return an allocation error without calling the initializer. The ordinary
runtime omits the hook, so this fixture fails to link without the flag.

```sh
KERN_FRONT="$PWD/dist/bootstrap/kern-self" scripts/selfhost-build.sh -o dist/bootstrap/oom --release --test-hooks tests/run/box_try_new_oom.kern
dist/bootstrap/oom | diff -u tests/run/box_try_new_oom.out -
```

The [job queue](../examples/selfhost_memory/main.kern) shows ownership transfer
in a boxed array. Job 1 leaves the array via `replace` and is destroyed at
the end of the `with` block. Dropping the queue destroys jobs 2 and 3 in
reverse index order and frees the allocation.

```sh
scripts/selfhost-build.sh -o dist/bootstrap/jobs examples/selfhost_memory/main.kern
KERN_ALLOC_REPORT=1 dist/bootstrap/jobs
```

The [generic buffer example](../examples/selfhost_slices/main.kern)
prints `KERN = 42`. The same `fill` loop edits two different element types.
Inspect the dump for exactly one definition each of `fill[u8]` and `fill[i32]`.

```sh
dist/bootstrap/kern-front emit-ir examples/selfhost_slices/main.kern | grep 'func @demo.fill'
scripts/selfhost-build.sh -o dist/bootstrap/buffers --release examples/selfhost_slices/main.kern
KERN_ALLOC_REPORT=1 dist/bootstrap/buffers
```

The [lowerer](resolve/lower.kern) registers declarations across the project
before walking bodies. The checker saves the selected method, receiver type
and inferred type arguments at each call. [Specialization](resolve/lower_instances.kern)
uses a work list keyed by declaration, concrete receiver type and interned
type argument list. Each function gets an index before its body is lowered,
so ordinary recursive calls reuse the same instance. Explicit and inferred
calls share code when their concrete arguments agree. A path that requests
a 33rd distinct instance of the same declaration fails with `IR_UNSUPPORTED`.

[Slice operations](ir/llvm_slice.kern) use a pointer and an element count.
Slicing checks `lo <= hi <= len` before computing the new pointer. Missing
endpoints default to zero and the source length. Array arguments can borrow
their full range without copying elements. [Iteration](resolve/lower_for.kern)
evaluates the source once and keeps a private cursor. Editing an element
binding writes through to the sequence. `swap_at` evaluates both indices,
checks both bounds, then exchanges the element bytes without dropping either
owner. Safe returned borrows must trace back to borrowed input storage or
a static byte literal.

Cursor loops specialize the receiver's methods through the same queue as
explicit calls. The loop tests `cursor_end` on each pass and advances the
private position before running the body so `continue` cannot repeat an
element. The getter runs once per iteration. A two-name getter returns a
record of typed pointers, the same representation used by multi-binding
`with`. Each binding keeps its own permissions. See
[editing a map and a custom collection](../tests/run/for_cursor.kern) and
[nested read-only loops](../tests/run/for_cursor_nested.kern).

The [IR](ir/model.kern) records typed mutable slots,
immutable instruction results, explicit block terminators and source
spans. Operands of a call are evaluated from left to right. Short-circuit
operators branch around the right operand when it must be skipped.

[Layout lowering](resolve/lower_types.kern) interns each concrete aggregate
by source type. Struct initializers evaluate in source order before their
values are arranged in declaration order. [Places](resolve/lower_places.kern)
represent addresses separately from values. Assignment evaluates the new
value, computes the destination once, destroys its previous owner if present
and stores the new value. `replace` returns the old value to the caller.

An explicit copy borrows the source once. For an owned array, the
lowerer specializes an element copier at the copy site. The validator
checks that it borrows one element and returns an owned element of the
same type. LLVM reserves the destination in the entry block, fills it in
index order and returns it after the loop. The 8,192-box regression checks
that the compiler emits a single clone call site. Union copies dispatch on
the borrowed tag and initialize one shared destination on each path.

The lowerer tracks live local owners through branches and loops. It emits
cleanup on fallthrough, return, break and continue. A move transfers that
responsibility. [Generated cleanup functions](ir/llvm_layout.kern) run a
record's destructor before its fields, visit fields and elements in reverse
order, and free boxes through the hosted allocator. `Box.into` transfers
the payload before freeing the storage. LLVM computes the target allocation
size and alignment from the payload type.

[Output parameters](ir/validate_output.kern) pass the caller's destination
directly. A successful call makes it live immediately, on the continuing
edge of `?`, or in the success arm of a `Result` match. This applies to
every destination in the call.

[Output lowering](ir/output.kern) records which fields each path initialized
and in what order. A worklist gives a block a separate version for each
distinct cleanup state and set of live input values. Paths share code again
when both agree. The compiler groups writes by destination because outputs
unwind in reverse parameter order. It preserves the order of field writes
within each destination. Independent conditional writes can still produce
many versions. The [Go lowerer](../compiler/lower/output.go) uses the same
strategy. Neither compiler keeps runtime flags for field initialization.

A replacement destroys the old owner after evaluating the new value.
Forwarding an output waits until every argument has succeeded. A failed
return unwinds local scopes first, then destroys partial fields in reverse
initialization order. A complete record runs its destructor followed by
its fields in reverse declaration order. The [LLVM emitter](ir/llvm_output.kern)
inspects the result tag when the outcome is only known at runtime.
The validator checks the rewritten body before optimization.

[Box initializers](ir/box_build.kern) use this same convention to construct
the payload directly in its final allocation.

The [validator](ir/validate.kern) checks call signatures, operands, block
targets and terminators. At each join it intersects the available values
and initialized slots from incoming paths. A back edge that removes a
definition causes the affected block to be checked again. [Owner state](ir/validate_memory.kern)
must match on all incoming edges. The validator rejects reused owners,
live owners left behind on return and mismatched projection types. Both renderers
run only after validation. The [LLVM emitter](ir/llvm.kern) uses checked
arithmetic intrinsics and passes the original file, span and line tables
to the hosted runtime for traps.

| Supported today | Boundary |
| --- | --- |
| Free functions, direct calls, recursion and imports | An executable needs a non-generic `main` with a body, no parameters or capability requirements, and an integer or unit result. Parameters may use value, `own`, `view`, `edit` or `out` conventions. |
| [Constants](resolve/lower_constants.kern) and thread-local storage | Fold Copy literals, references and projections when they require no run-time initialization or destruction. Share immutable Copy tables. Construct move-only values at each use and retain them through the last borrow. Thread-local storage still requires a static Copy initializer. |
| [Slice constants](resolve/lower_constants.kern) | String literals and their aliases use static storage. Other slice initializers evaluate at each use, including dynamic bounds, accessor calls and projections of temporary arrays or vectors. The declared `view` or `edit` permission must match the initializer. [Borrow checks](resolve/spawn.kern) follow aliases to their backing storage and distinguish disjoint literal ranges from overlapping ones. |
| [C interop](ir/ffi.kern) | Import and export `extern "C"` functions with scalars, `RawPtr[T]` and [`Copy` records passed by value](ir/ffi_record.kern). Fields can be integers, floats, booleans, raw pointers or nested records. Use matching packing on the C side. Empty structs follow Clang's C extension. |
| [Capabilities](#capability-injection) | Specialize functions and methods for concrete providers. Forward implicit borrows through calls, nested blocks and closures. |
| [Packed records](ir/abi.kern) | Use byte alignment and omit field padding. Owned fields support copying, replacement and destruction. Inline atomic cells require natural alignment and are rejected. |
| Inline assembly | Accept operand-free literal templates in `unsafe` blocks. Preserve side effects and the memory clobber. The assembler checks target-specific instructions. |
| Threads | Spawn a function with owned arguments or scoped borrows. Join a worker, retrieve a scoped result, yield, query the thread ID and parallelism, or change the stack size. |
| Atomics and parking | Integer and boolean cells, load, store, swap, integer fetch operations, strong and weak compare-exchange, fences, timed waits and wakes. |
| Shared ownership and synchronization | `Shared`, `Mutex` and `Condvar` constructors, including fallible forms. Clone, borrow, lock, try-acquire, unlock, wait and notify through the hosted ABI. Closure-based helpers include `Once` and `RwLock`. |
| Hosted services | Socket and poller operations, descriptor passing, signal handling, mapped memory and OS random fills through the [hosted ABI](ir/host.kern). |
| Child processes | Environment, working directory, spawning, pipes, signals, exit status and timeout handling through `std/process`. |
| Function values and indirect calls | Pass free functions, explicit generic specializations and static methods as callbacks. A record can contain callbacks that take or return that record, including arrays of handlers. [Closures](resolve/lower_closure.kern) borrow captures for the call. Plain callbacks can return multiple borrows tied to one input. |
| Generic functions, structs and inherent methods | Specialization supports concrete type arguments, inferred method arguments, static constructors, `view`, `edit` and `own` receivers and generic destructors. |
| Interface bounds | Resolve static functions and receiver methods to the implementation on the concrete type, including primitives and generic records. |
| Raw memory and `SystemAllocator` | Typed offsets, pointer conversions, loads, stores, volatile operations, move-out, overlapping copies, single and paired accesses, sequence accesses and initializer callbacks. Allocation, zeroed allocation, reallocation and free use the hosted runtime. |
| `view[]T` and `edit[]T` | Borrow array storage, take subslices, return a single borrow, read `len`, and iterate with one or two bindings. |
| Structs and fixed arrays | Literals, copies, moves, nested fields, checked indexing, `len`, `replace`, `zero` on zeroable types, and `take` with zero, empty vector or `None` defaults. |
| `with` | Bind a single projection or unpack multiple addresses or slice descriptors. A [release accessor](resolve/release.kern) schedules one cleanup per call, including for a pair. Kern has no literal for constructing a pair of slices. |
| Destructors, `drop` and `Box[T]` | Supports `get`, `at`, `into`, `new`, `new_with`, `new_with_ctx` and all three `try_new` forms. Recursive types may pass through a box or vector. Inline cycles are rejected. |
| `bool` and 8-, 16-, 32- and 64-bit integers | Scalar and array constants, bit counts, checked and wrapping arithmetic, saturating add/subtract/multiply, shifts, division, remainder, bitwise operators and integer conversions. |
| `f32` and `f64` | Decimal literals, scalar constants, arithmetic including remainder, comparisons, square root, conversion between widths and integer conversions. [Checked casts](ir/floating.kern) trap on NaN or a truncated result outside the target range. Text conversion through `std/str` supports `f64`. |
| SIMD | Add, subtract, multiply, bitwise AND, OR and XOR, shuffle and reduce-add on supported fixed arrays. |
| `load_be`, `load_le`, `store_be`, `store_le` | Unaligned integer access to byte slices. Overflow in the final byte index traps before bounds checking. |
| Unions, `Option`, `Result`, `match` and `?` | Borrow, edit or move payloads. Propagate errors of the same type and clean up earlier operands on the error path. |
| `Vec[T]` | Construct, reserve, push, pop, clear, remove a prefix, borrow and index. Fallible methods specialize their prelude bodies. Resize specializes the prelude loop for owned elements. Extend requires copyable elements. |
| [Explicit copies](resolve/lower_copy.kern) | Call the library clone methods for vectors, boxes and strings. Retain shared handles. Copy user records field by field, fixed arrays in a loop and only the active union payload. Check every payload and reject owning library types without clone support, including those introduced by specialization. |
| Structural equality | Compare copyable fields, array elements and active variant payloads. |
| `if`, `else`, `for` over ranges, arrays, slices and cursors, `while`, `break`, `continue`, `return`, `trap()` | Both checkers reject illegal loop jumps and reachable fallthrough in value functions before lowering. |
| `print_i64`, `print_u64`, `print_bool`, `println`, `print_str` on byte sequences | The [hosted ABI table](ir/host.kern) also covers process arguments, `exit`, file I/O, clock and sleep calls and float parsing. |

The checker visits all bodies. The emitter lowers concrete project
declarations eagerly and specializes generic and library bodies on demand.
A unit entry returns status zero. The hosted startup code converts an
integer result to `i32` by sign-extending signed narrow values, zero-extending
unsigned narrow values or retaining the low 32 bits of a wider value.
For example, [vector](../examples/vector/vector.kern) returns `21u64`.
Library checks and test discovery do not require a runnable `main`.

The prelude's ordinary Kern bodies enter the same specialization queue.
This includes allocation helpers, pools, arenas and fallible vector methods.
Common `Vec` operations and `Box` retain dedicated lowering. The resolver still uses an [insert-only name table](resolve/name_table.kern).

[Layout computation](ir/abi.kern) follows section 4.1 on little-endian
64-bit hosted platforms. [Unions](ir/tagged.kern) use a one-byte tag for
up to 256 variants and a two-byte tag beyond that. All alternatives share
one payload aligned for the most demanding variant. The validator checks
the layout and field offsets before LLVM emission. Only the active fields
participate in equality and destruction.

[Raw pointer operations](ir/llvm_raw.kern) use the same element sizes as
`size_of`. `ptr_copy` supports overlapping ranges. `ptr_take` transfers an
owner from raw storage, and `ptr_store` consumes it. The programmer must
uphold the contract on pointer validity, lifetime and alignment. When a
program contains a packed layout, accesses through potentially unaligned
borrows and cleanup of packed fields use byte alignment. A separately
allocated payload retains its own alignment. Layout nesting is limited
to 64 aggregate levels.

A [closure](ir/llvm_closure.kern) carries a code pointer and an environment
pointer. The compiler specializes its body with the enclosing function's
type arguments. Each literal reserves its environment once at function
entry, even when it appears in a loop. Captures use the original address
except for slices, which already carry a pointer and length. The validator
checks the captured places again at the call. Closures cannot escape.

A release target resolves in the accessor's module, preferring a method
over a free function. The target takes one borrowed receiver, returns unit
and has no type parameters of its own. A [guard](ir/release.kern) saves
the receiver address and uses normal slot cleanup so an early return
releases the borrow before dropping a temporary receiver.

Unsupported constructs fail before any IR is written. There is no automatic fallback
to the Go compiler. The textual dump is experimental and has its own
format.

## The bootstrap boundary

[The script](../scripts/bootstrap.sh) checks the local compiler sources,
embedded runtimes, standard library, Go module files and debugger helper
against [the stage 0 input digest](stage0.sha256). It builds `kern0` with
CGO and VCS stamping off and paths trimmed. That compiler builds the
[Kern driver](main.kern) and the [shared syntax module](../examples/selfhost_parser/syntax/)
in release mode. The script tests the candidate in a temporary directory
and runs `types` on the compiler project in both prelude modes. Each run
must report zero deferred expressions. Before replacing the local binaries
in `dist/bootstrap`, the candidate must reject a generic result mismatch,
a call that requires an undeclared interface implementation and an attempt
to spawn a closure. It must accept a worker receiving a value computed by
a closure. A clock probe must resolve `time.clock` to `FakeClock` inside
a `provide` block and report `CAP_MISSING` outside it. A multi-access probe
checks the inferred permissions of both bindings and requires
`ASSIGN_IMMUTABLE` for a write through the view. Another type probe
checks constructor selection and SIMD reduction, then removes the type
context from a repeated variant name and requires `NAME_UNRESOLVED`.
Ownership probes require a restored vector to pass, a conditional move to
fail with `OWN_CONDITIONAL_MOVE` and an incomplete `out` parameter to fail
with `INIT_OUT_NOT_SET`. Both errors must name the affected variable.
The worker probe drops a join handle and requires `ACC_CONFLICT` for
the parent's subsequent write. A generated import list brings every
standard library module into a separate check in both prelude modes.
The bootstrap also checks the demo's IR, builds and runs it, compares its
output and verifies that an ownership failure produces no LLVM text.
It runs the job queue and checks both the destructor trace and the runtime
report of one allocation with zero live bytes. It also checks the two
`fill` specializations and runs the generic buffer example in release mode.
The normal `kern` executable stays untouched.

The digest covers the working sources, including changes outside the last
commit. It does not pin the Go toolchain, Clang, linker or SDK. When the
reference compiler or runtime changes, review the diff and run the reference
tests before deliberately renewing the pin.

```sh
scripts/bootstrap.sh --input-hash > selfhost/stage0.sha256
```

For a rebuild without running Go, use an existing executable seed for the
same host. Supply its previously trusted SHA-256 from the initial build.
For example, with `SEED_SHA256` set to that value, run

```sh
KERN_STAGE0="$PWD/dist/bootstrap/kern0" KERN_STAGE0_SHA256="$SEED_SHA256" scripts/bootstrap.sh
```

That path checks the copied binary before executing it. The seed is still
a Go-built compiler with its runtime and standard library embedded. Keep
the seed and digest together when archiving a working bootstrap.

## Implementation plan

| Milestone | Work | Exit test |
| --- | --- | --- |
| **0. Seed and syntax** · implemented | Pin the reference inputs, build the Kern front end, expose the owned tree and handle Unicode identifiers. | Compare tokens, trees, spans and diagnostics with Go. Rebuild from a verified native seed with Go unavailable. |
| **1. Modules and names** · implemented | Load the entry file and imports, group files by module, assign file and declaration IDs, then resolve names. Start with duplicate declarations, missing imports, private names and unknown identifiers. | Resolve the compiler's own modules and library imports. Match Go diagnostic codes and byte ranges on positive and negative multi-file fixtures. |
| **2. Types and ownership** · hosted exit tests passing | The checker covers signatures, primitives, generics, interfaces, closures, scoped worker lifetimes, capabilities, multi-value `with`, moves, borrows, initialization and standard library bodies. The effect report follows calls and cleanup. See [limits of type checking](#limits-of-type-checking). | Check the front end and standard library. Compare accepted programs and rejected ownership fixtures with Go. |
| **3. First executable** · implemented | Generic functions and records, inherent methods, slices, borrowed results, loops, destructors, unions, boxes and vectors compile through validated IR and LLVM. | Compare output, exit status and traps with the reference on each supported fixture. Reject unsupported constructs explicitly. |
| **4. Compile the compiler** · implemented | Compile the compiler and its reachable library functions. Rebuild twice from the same source and run the resulting compiler tests. | Stage 1 builds stage 2 from the same sources. Stage 2 builds stage 3 with no Go invocation. Compare stage 2 and 3 output and explain any nondeterminism. |
| **5. Replace the build chain** · native kits qualified for local trials | Hosted `new`, `guide`, `doctor`, `lsp`, `dev`, `format`, `apply-structured-edit`, `check`, `explain-ownership`, six `show-*` commands, `gate`, `emit-ir`, `emit-asm`, `build`, `run`, `debug`, `profile`, `bench` and `test` work in Kern with structured diagnostics and native test reports. The driver also checks and builds ARM64 and x86-64 freestanding images and Wasm32 and Wasm64 libraries. Native kits include verified seeds and recovery instructions. | A clean checkout can build and test from a trusted Kern-built seed on supported hosts without Go. Retire the Go implementation only after parity and recovery checks pass. |

## Full compiler review after implementation

The [native kit assessment](../docs/reports/selfhost-correctness.md#native-release-candidate-assessment)
records the results for `f22314e`. Keep Go available as an independent
reference. Repeat these checks before changing the public release driver.

1. Trace valid programs and malformed inputs through lexing, parsing, imports,
   resolution, type inference, specialization, capabilities and ownership.
   Check rejected inputs for accurate spans and empty compiler output.
2. Review lowering and IR validation together. Exercise early exits, temporary
   borrows, partial initialization, destructor order, aliasing and loop joins.
   Feed malformed IR directly to the validator.
3. Compare native behavior with the interpreter and independent expected
   results on macOS arm64 and Linux x86-64. Cover debug and release builds,
   the runtime ABI, forced failures, concurrent workloads and sanitizer runs.
4. Compare clean builds with cached builds and incremental tests after edits.
   Verify the shipped CLI, seed recovery and a clean rebuild without Go.
5. Record reproducible findings by severity, fix confirmed defects, retain
   minimized regressions and list any unverified configurations in the
   [correctness report](../docs/reports/selfhost-correctness.md).

## Implementation notes

Keep the syntax tree in memory between passes. `syntax.ParseFile` returns
a file that owns the bytes, token stream and node arena. Test `valid()`
before walking its imports and declarations. Node indices are local to that
file. The `index` command demonstrates traversal, including source spellings
and spans. The resolver keys uses by file and node ID and assigns
one-based declaration IDs. This keeps the dumps available for comparison without making them a compiler
interface.

`selfhost/syntax` is a relative symlink to the existing parser module. Keep
it intact when copying the checkout. Both drivers exercise the same code.
The checked-in Unicode 17 table uses the reference toolchain's letter,
decimal digit and printable classes. Regenerate only when intentionally
updating the language's Unicode data. To check it with a matching Go
toolchain, run `go run ./selfhost/tools | cmp - selfhost/syntax/unicode.kern`.
The name filter also needs scripts, categories and simple case folding.
Check its table with `go run ./selfhost/tools/filterunicode | cmp - selfhost/resolve/filter_unicode.kern`.

Keep LLVM, Clang and the C runtime through the first self-build. Add a runtime
facility when a real compiler use case needs it, with matching interpreter
behavior and tests. This milestone needed no runtime changes.

## Verification

The [compiler correctness review](../docs/reports/selfhost-correctness.md)
records the bugs behind these checks and the remaining coverage gaps.

```sh
(cd selfhost && ../dist/bootstrap/kern0 test)
KERN_FRONT="$PWD/dist/bootstrap/kern-self" go test -count=1 -v ./tests -run '^Test(Selfhost|Wasm)'
scripts/selfhost-coverage.sh
scripts/selfhost-fixtures.sh
```

The coverage script checks LLVM emission and compilation. The
[fixture runner](../docs/self-hosting.md#run-the-compiler-fixtures-without-go)
also checks diagnostics and repairs, executes programs and compares their
output and trap locations without Go. Add `--qemu --tsan` for image boots
and the instrumented concurrency tests.

The [command comparison](../tests/selfhost_front_test.go) uses the exact
binary named by `KERN_FRONT`. Leave it unset to build the compiler from
source during a test run. The Go test process builds each compiler
project once per optimization level and removes those binaries at exit.
The [tree and span](../tests/selfhost_parser_test.go) and
[diagnostic](../tests/selfhost_diags_test.go) suites share a separate
build of the parser example. The corpus covers tests, standard library,
examples, Kern benchmarks and the compiler sources.

The [resolution tests](../tests/selfhost_resolve_test.go) compare the
primary diagnostic code, file and byte range with Go on 25 negative cases.
They also verify exact binding targets, shadowing, manifest and explicit
entry equivalence, escaped imports, shared dependencies and both prelude modes.
The [type tests](../tests/selfhost_types_test.go) compare the first
diagnostic code, file and byte range against Go for invalid programs.
The 28 control-flow cases cover legal and illegal exits, definite
initialization, moves and live worker borrows.
Both prelude modes also matched all 164 front-end rejections in the negative
and adversarial suites, including 77 ownership and initialization cases.
All 517 hosted acceptance fixtures passed with zero deferred expressions in both
modes. This includes 185 runtime fixtures and 332 other programs.

`types` validates budget syntax. For projects with declared budgets,
`check` and `build` count `bounds_checks`, `copies` and `allocations` on
validated IR. The analysis works on libraries without a `main` function.
An excess points to the first site beyond the limit and includes related
source ranges. Following [the command rules](../specs/declared-budgets/SPEC.md),
`run`, `test`, `emit-ir` and `emit-llvm` remain available to investigate a
budget failure.

The [bounds analysis](ir/bounds.kern) tracks inequalities between unsigned
values and lengths. It uses branch conditions, prior successful accesses,
fixed array lengths, masks, remainders and checked offsets. At a join it
keeps facts shared by incoming paths and revisits blocks when a loop back
edge weakens a proof. Stores invalidate old slot facts. Borrowed slots
and slots whose addresses escape the load/store operations get no such
facts. The search keeps at most 256 constraints, dropping 32 at a time
to make room for later guards. It explores paths of up to 12 edges
with a budget of 128 expansions per query. Inconclusive
queries leave the check in place. The same analysis drives budget counts,
the `proven.` prefix in `emit-ir` and branch removal in LLVM.

The [expression tracker](ir/bounds_terms.kern) remembers up to 24 pure
integer computations. A repeated index such as `i * stride + 5usize`
can use an earlier guard when both operands still have the same values.
Joins keep only shared expressions. Repeating an instruction invalidates
expressions that used its previous result. The arithmetic still runs with
its original overflow behavior. Checked unsigned addition also proves
`i <= i + width` on success. Wrapping addition gives no such guarantee.

The [budget analysis](resolve/lower_budget.kern) uses the same sorted,
merged [source sites](resolve/sites.kern) as `show-copies`, `show-allocations`
and `show-bounds-checks`. It computes each requested report once per
inventory. Only runtime bounds checks count, and the first ten sites in
an exceeded bounds budget include the same hints as the report. A build
with budgets runs this analysis before native lowering replaces source
operations. A potentially allocating library call counts at the caller's
location. User functions have their own budgets.
When `check` loads test files, it counts production costs without test
callers. If tests declare budgets it runs a separate pass with those
files included. A test can instantiate a generic without changing what
`check` reports for the application.
Repeated specializations share counts by source range, with distinct
copy types counted separately. The [map removal fixture](../tests/run/std_map_remove_borrow.kern)
requires zero allocation sites in `drop_by_bytes`.

In release builds the [inliner](ir/inline.kern) expands small direct
calls before budget analysis. It copies the callee’s original file and
byte range with each instruction. This lets the bounds pass use a
caller’s loop guard while still reporting any surviving check against
the helper’s declaration. The compiler validates the module before and
after rewriting. It walks the remaining call graph from the entry,
ABI symbols, library functions, closures and destructors. A native test
driver supplies references to its tests. The IR keeps indices stable,
and the validator rejects any live reference to an omitted body.

The pass walks a reverse call graph, processing each callee before its
callers. Recursive components and functions that depend on them can
absorb independent helpers but stay callable themselves. Library
boundaries remain intact in both directions. In particular, user
allocations in callbacks invoked by the prelude stay visible.

Ordinary candidates have at most 64 instructions. Each expansion costs
twice the current body size against a per-caller budget of 512. A helper
whose size times its original call count exceeds 4,096 stays a call.
A helper with one direct call and no other references can
exceed the ordinary limits if the estimated caller stays within 2,048
instructions. A caller without a back edge can also take a loop from
a single-use helper or a small scalar leaf with two to four direct
calls that accesses a vector through a view. The shared leaf still
counts against the ordinary size and growth limits. Helpers with more than
four call sites stay separate if they return aggregates or contain
direct calls. Scalar leaves can still expose bounds proofs at many sites.

LLVM can inline the remaining calls again. For optimized hosted native
code without debug information or profiling, the emitter limits expansion
at individual call sites in large functions with at least 32 labels.
The existing loop setup rule requires 1,024 instructions. Two rules
starting at 512 instructions cover a repeated integer helper in at least
16 match arms and small integer records of different types produced in
at least 16 blocks. The record rule skips loops containing those calls.
Each rule leaves a prefix eligible for LLVM inlining. See the
[compile measurements](../docs/reports/selfhost-compile.md) for the
build time and runtime tradeoff.

Single-use bodies can also create closures and read through raw pointer
offsets. The compiler remaps captures and pointer operands into the caller.
It names closures before expansion so `show-effects` retains their lexical
names. The [scalar tests](../tests/selfhost_scalar_inline_test.go) also
exercise `xs[len(idx)]` after two calls disappear. With two indices and
three elements the release build proves the access safe. With one or two
elements the check still traps at the helper's original source span.

The [inliner tests](../tests/selfhost_inline_test.go) exercise nested
calls, argument evaluation, recursion, cross-file traps and partial
expansion. Borrowed parameters keep their caller addresses. Value
aggregates get fresh slots, and unpacked fields retain their declaration
IDs. Multiple returns share a result slot. The join loads a Copy value
at the call span or moves an owner exactly once. A [native regression](ir/inline_test.kern)
checks that the validator rejects a load in place of that move.
Callees with output parameters, closure parameters or borrowed results
stay separate. A fallible caller with lowered output cleanup keeps its
calls so an inlined error cannot bypass a destructor.

The [loop pass](ir/hoist.kern) runs after budget accounting in release.
For a single-entry loop, it copies the pure header and a straight-line
prefix into two entry blocks. A false condition skips the copied checks.
The original back edge bypasses both blocks. A fresh proof compares
the copied instructions, branches and source locations with the expected
guard. Changing the guard or adding an unsafe update invalidates that
proof. The compiler revalidates each rewritten function.

This covers invariant indices, checked descending indices and bounded
updates such as an array cursor masked by a constant. Checked arithmetic
still executes in the loop. The pass stops at effects and branches,
skips unrecognized control flow and considers at most 48 instructions
per prefix and eight guards per function. In both modes a separate proof
can bound an unaliased local across joins when all assignments are
bounded or preserve an existing bound by checked subtraction.

Direct `Vec.get` and `Vec.at` checks belong to the prelude. An explicit
`xs.as_view()[i]` still counts in the caller, as does a copy of a record
returned by `get`. The IR validator checks the accessor marker against
its vector descriptor. A current length guard on the same vector slot
can prove an access safe. Calls and possible mutations invalidate that
length fact.

Release counts can still differ. Go can inline a loop at a call outside
another loop in the same caller. Kern checks the whole caller for back
edges before inlining a loop. Kern can also omit a chain of unreachable
helpers even when the Go pass keeps a reference from one unused body
to another.
See [freestanding images](#freestanding-images) for the separate
`ENV_HOSTED_ONLY` check.

Positive tests inspect inferred types
for forward calls, generic function values, imported types, method and
receiver inference, interface dispatch, variant payloads, integer limits,
nested closures, thread handles, capability providers and the exact byte
ranges and permissions of access bindings.

On Linux x86-64 and macOS arm64 the suite checked all 850 concrete bodies across 16 library
files in both prelude modes. The Go parser independently counted the
bodies. The debug library contained 3,678 calls and the release library
3,674, including 1,310 generic calls in each. Tests inject type and move
errors into temporary library copies to verify that failures reach the CLI.
The scoped worker tests include 35 parent-access cases compared with Go
and seven pairs of accepted and rejected lifetime examples.

The [IR tests](../tests/selfhost_ir_test.go) compare 194 native programs
at `-O0` and `-O2` with the Go interpreter, including trap kinds, files and
byte ranges. All 183 programs in the runtime corpus run against their
expected output at both optimization levels, including all three multi-file
projects. Both emitters must leave stdout empty on 40 inline rejection cases
and all 164 front-end rejection fixtures. The additional budget violation
is enforced by `check` and `build` in debug. Release drops that library's
unreferenced function. The budget tests also take function addresses
to keep all 225 generated access sites present in both modes.
A separate runtime hook forces `Box.new` to fail and checks the `oom` trap
against the call span. The harness checks allocation balance for all 179 runtime
fixtures that return normally. Four call `exit`, bypassing destruction.
Another 16 concurrency fixtures check expected output and heap balance in the
same bounded run. Six trap fixtures verify the exact file and call span for
allocation failures, recursive locking and waits with a different mutex.
The wildcard output test also checks the exact destructor trace. After an
explicit `Err` arm, the wildcard handles success. Only that path owns the
initialized output and runs its destructor. Two more tests compare both
native compilers with independently calculated destructor traces. They
cover 64 paths through conditional writes and 81 paths through a loop
that replaces fields in different orders.
On Linux, a 50,000-iteration run of the nested box test under AddressSanitizer
reported 200,000 allocations, 48 peak live payload bytes and zero live bytes
at exit. The regression suite runs 100 iterations of this case.
On Linux, the example also built and ran in both modes with a failing
`go` shim first on `PATH`. Neither build invoked it.

The [differential tests](../tests/selfhost_diff_test.go) generate arithmetic,
bounds-checking, loop, cursor and helper-call programs. Each runs through
the Go interpreter and the Kern compiler at both optimization levels.
For loops, the generator computes eight expected results independently.
For helper calls it checks each return value and how often arguments run.
The cursor cases check digit order across masked and remainder updates,
reverse scans and zero trips with an invalid initial index. This catches errors
shared by both compilers. Choose a starting seed and a count per generator
to reproduce a run. A failure logs the generated source.

```sh
KERN_FRONT="$PWD/dist/bootstrap/kern-self" KERN_DIFF_SEED=593 KERN_DIFF_PROGRAMS=32 \
  go test -count=1 ./tests -run '^TestSelfhostDifferential$'
```

The inspection milestone used the Go reference sources at `dddaf3c` on
Linux x86-64 and macOS arm64. Both runs checked 1,724 signatures and
17,434 calls in the compiler project, including 197 generic calls, with no deferred expressions
in either prelude mode. All 183 runtime fixtures reached zero deferred
expressions in both modes, including the 180 single files and three
multi-file projects. The regression test uses the execution harness's
`tests/run` inventory and reports source ranges for any deferred expressions.
The checker also accepted ten example projects with manifests and five
multi-file import fixtures. The Go reference harness passed all 712 fixtures
on each host, including 183 runtime, 293 negative and 19 adversarial cases.

For the bounds analysis changes, both hosts rebuilt from a verified native
seed using the compiler at `a15c2cb` plus the changes under test.
Stages 2 and 3 produced identical LLVM and byte-identical executables
on each host. The compiler checked 1,733 signatures and 17,537 calls,
including 202 generic calls, with zero deferred expressions.
During the earlier inliner work on macOS we rebuilt the front end against the pinned Go
inputs from `93435f2`. Its trimmed release LLVM for the compiler
matched the build made with the newer Go sources.

With single-use scalar inlining, stages 2 and 3 again produced identical
LLVM and matching binaries on each host. Both modes checked 1,805
signatures and 18,900 calls, including 228 generic calls, with no deferred
expressions. The suite compared 829,242 tokens on lexically valid inputs.
Both parsers accepted 935 of 937 files, rejected the same two and matched
every accepted tree and span. All 4,713 diagnostic comparisons passed,
including 3,740 seeded mutations. All 76 compiler tests passed through the
reference test runner and the stage 3 native test driver on Linux and
macOS. The native test programs finished with zero live allocations.
The [hosted type tests](../tests/selfhost_types_test.go) checked the
compiler, standard library and 515 accepted programs with zero deferred
expressions in both prelude modes. The front end rejected 77 ownership
fixtures and 87 other invalid programs. A separate debug rejection depends
on an IR budget. The [JSON comparison](../tests/selfhost_json_test.go)
matched ordered file lists for accepted programs and the full ordered
diagnostic lists for rejections, including related locations and fixes.
Message wording may differ. Both hosts matched on all 680 programs in
each mode. Debug accepted 515 and rejected 165. Release accepted 516 and
rejected 164.

The [effects comparison](../tests/selfhost_effects_test.go) covers the compiler,
ten example projects, 183 runtime fixtures and five C fixtures. On both
hosts, all 11,520 debug summaries matched Go. In release, all 10,263 common
functions matched, with identical inventories in 85 of 199 projects.

The [site tests](../tests/selfhost_sites_test.go) cover every accepted schema.
The [layout tests](../tests/selfhost_layout_test.go) cover packed records,
recursive pointers, parameterized fields and a 257-variant union.
The [reason tests](../tests/selfhost_reasons_test.go) check all nine
reason codes and their full hints.

For 180 single-file run fixtures, the two native hosts produced identical
report data with a common target label. The table counts fixtures matching
the Go reference. Layout comparisons ignore ordering ties between files.

| Report | Debug | Release |
| --- | ---: | ---: |
| Layout | 180 | 180 |
| Allocations | 180 | 177 |
| Copies | 180 | 162 |
| Bounds checks | 170 | 164 |

Compared with `a15c2cb`, Kern proved 80 additional bounds checks in debug
and 93 in release across those fixtures. All previously proven sites stayed
proven. The [correctness report](../docs/reports/selfhost-correctness.md)
breaks down the changes in the emitted LLVM.

Release copy reports previously matched on 110 fixtures. The new pass
matches 52 more. The remaining 18 differences include different choices
of which helpers to expand. A reported copy is an IR operation. LLVM
can still eliminate it. The proof engines also retain different checks.
The three allocation differences are user allocator and writer methods
called from standard-library specializations. Kern keeps their sites
visible in release, as in debug.

On both hosts [clean recovery](../scripts/selfhost-recovery.sh) rebuilt
from a local copy of `kern-self` without Go source, `kern0` or `kern-front`.
A wrong digest was rejected before the seed ran. After a deliberately
broken update the installed binary remained byte-identical and ran
the effects report, capability example, C round trip and stack tests. In a separate Linux run, changing the emitter
in a temporary copy produced different LLVM from the older seed. Stages 2
and 3 still agreed and both binaries matched.
On Linux, an AddressSanitizer build emitted its own LLVM with zero live
bytes at exit and passed the 74 native tests in both prelude modes.
A separate sanitized run covered 20 runtime fixtures and six memory checks, including a 257-variant union. A further 29 sanitized
fixtures exercised cursor loops, multi-access bindings, swaps, fallible
containers, file operations and clocks. A separate set of 22 process,
thread and map programs matched expected output under AddressSanitizer.
Each finished with zero live bytes.
For the synchronization milestone, 21 programs passed under AddressSanitizer
and eight passed under ThreadSanitizer on Linux. These runs instrumented
the generated LLVM and the runtime. The next runs added ten closure and
cleanup programs and 15 hosted-service programs under AddressSanitizer.
Both `sync_types` and `sync_basics` passed ThreadSanitizer. On both hosts,
a million loop iterations constructing a closure under a 1 MiB stack limit
returned 499,999,500,000 with zero heap allocations at both optimization levels.
A later AddressSanitizer run included `containers` and `vec_resize` alongside
six closure, synchronization and hosted-service programs. Nine more checks
covered constants, thread-local storage, packed records, inline assembly,
capabilities and map removal. ThreadSanitizer also passed `const_globals`
and `tls`.

The [coverage script](../scripts/selfhost-coverage.sh) checks release
emission and Clang compilation for every single-file runtime program.
The script fails on unsupported features, unexpected diagnostics, partial
output on error or malformed LLVM. Clang accepted all 182 single-file
fixtures on Linux x86-64. The native test harness separately discovers the complete
`tests/run` inventory and executes it, including all four multi-file
projects. The inventory is shared with the reference harness.

The harness also discovers and runs all ten example projects with a
`kern.mod` and five [C fixtures](../tests/ffi/) at both optimization levels.
It checks the error exits of [kawk](../examples/kawk/kawk.kern) and
[klisp](../examples/klisp/lisp/interp.kern). Release kawk matched all
556 [recorded cases](../examples/kawk/corpus/) on macOS. Linux matched
all 529 portable cases and skipped 27 tied to macOS command output.
The native test driver passed all 13 Lisp tests and four stack project
tests on both hosts in debug and release.

In the earlier syntax milestone, rebuilding with Go blocked and the verified
seed produced a byte-identical front end on Linux. A wrong seed digest,
a change to pinned inputs and a broken Kern source file were rejected in separate checks. The previous executable
remained intact.

The same host produced a byte-identical 3,310,325-byte tree with spans
for the [20,304-line stress program](../docs/reports/dev.md#reproduce).
On a Unicode 17 Go toolchain the command comparison also samples both
ends of each non-ASCII character range, including digits in both leading
and continuation positions.
