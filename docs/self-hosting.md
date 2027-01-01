# Build Kern with Kern

[Documentation](INDEX.md) · [Implementation and verification](../selfhost/PLAN.md) · [Native kit](../selfhost/PACKAGE.md)

The [Kern compiler](../selfhost/main.kern) can compile its own source.
On a new checkout, choose a [starting compiler](#choose-a-starting-compiler).
To write an application, you can [use the native kit](getting-started.md#install-a-release)
and skip the bootstrap.

| Stage | What happens |
| --- | --- |
| 0 → 1 | [Bootstrap](../scripts/bootstrap.sh) checks the pinned inputs, builds the Go reference compiler and uses it to compile `kern-front`. A trusted native seed can replace this step. |
| 1 → 2 → 3 | [Rebuild](../scripts/selfhost-rebuild.sh) blocks Go, builds two successive compilers and checks that they emit identical LLVM for the same source. |
| Install | Stage 3 runs a sample program and builds the compiler test suite in release and debug modes. Both must pass. Debug runs must report zero live allocations and release runs must omit allocation reports. |

The same source now doubles as a [benchmark](reports/selfhost-benchmarks.md).
On an M4 Pro, checking one edit to the compiler took **18.72 ms** with
the session open. Clean builds are a different workload. Compare the
two drivers on the same input before picking one for a build pipeline.

The Kern-built driver defaults to Clang for hosted programs.
For a quick run without a linker, try
[`run --engine=interp`](../selfhost/PLAN.md#running-without-clang).
The two interpreters agree on the [single-file hosted fixture suite](reports/selfhost-correctness.md#interpreted-execution).
Use [interpreted tests and schedule replay](../selfhost/PLAN.md#interpreted-tests-and-schedule-replay)
to reproduce a concurrent test failure with `test --det-seed=N`.
The [native kit assessment](reports/selfhost-correctness.md#native-release-candidate-assessment)
records the tested revision, archive checksums, edit and rebuild checks
and platform limits. The Go implementation remains the reference.
The Kern-built driver can check and build [Wasm32 and Wasm64 libraries](../selfhost/PLAN.md#webassembly-libraries).
Checking needs no external tools. Building a library requires Clang
with the selected WebAssembly target and `wasm-ld` on `PATH`.
Both drivers support
[editor diagnostics and formatting](editors.md#choose-a-server),
[development sessions](dev.md), [guided property tests](../selfhost/PLAN.md#native-property-tests), diagnostics,
[cost gates](cost-gate.md) and
[inspection commands](../selfhost/PLAN.md#hosted-commands).
Their release optimizers can [prove different checks](../selfhost/PLAN.md#verification).

Both drivers support `kern profile app.kern -- ARGS`. The native driver
counts entries into user functions and visits to their Kern IR blocks.
It preserves stdout and the exit status. The last JSON array on stderr
lists the busiest functions first. Compare counts within one driver and
optimization level because lowering and inlining change the block graph.

Both drivers also time existing programs with
`kern bench --runs=10 -- ./demo --vs ./baseline`. They warm up each
command once, alternate the order and refuse a comparison if stdout
changes. Add `--input=FILE` before `--` to reopen a file for each run.
See [how the measurements work](../selfhost/PLAN.md#hosted-commands).

## Choose a starting compiler

Run from the checkout root on macOS or Linux with Clang, system headers,
a linker and `shasum`. These commands update `dist/bootstrap`. The normal
`kern` executable stays in place.

**With a trusted native seed** for your host, use its previously recorded
digest. This route needs no Go toolchain. On a fresh checkout, keep a
verified copy so future rebuilds can run after you disconnect the original
drive or move the project.

```sh
KERN_FRONT=/path/to/trusted/kern-self KERN_FRONT_SHA256="${TRUSTED_SHA256:?Set the trusted digest}" \
  scripts/selfhost-rebuild.sh --keep-seed
export PATH="$PWD/dist/bootstrap:$PATH"
kern help dev
(cd examples/testing && printf 'check\ntest\ntest\n' | kern dev --stdio --affected --explain)
```

The first run tests the new compiler before saving the input compiler
as `dist/bootstrap/kern-seed` alongside `seed.sha256`. For later builds,
run `scripts/selfhost-rebuild.sh` with both environment variables unset.
It checks the saved copy every time and updates only the working compiler.
Keep your trusted digest separately. A local checksum alone cannot prove
the origin of the seed.

The optional `--keep-seed` flag requires hard links and a seed that supports
`--trim-paths`. It refuses to overwrite a seed or its checksum. Omit the
flag for a one-time build or an older seed. For an extracted native kit,
the seed is already installed.

**With Go 1.25 or newer**, compare the reference sources with the
[stage 0 pin](../selfhost/stage0.sha256) first.

```sh
scripts/bootstrap.sh --input-hash
cat selfhost/stage0.sha256
```

If the digests match, run `scripts/bootstrap.sh && scripts/selfhost-rebuild.sh`.
If they differ, the bootstrap deliberately stops. Try the last committed
pin below or use a trusted native seed. Changing the pin is a separate
[maintainer decision](../selfhost/PLAN.md#the-bootstrap-boundary).

## Bootstrap from the pinned sources

Use a Git checkout with history for `selfhost/stage0.sha256`. This recipe
builds only the initial Go compiler from the commit that last changed the
pin. For example, at `3332b29` that commit was `93435f2`. The Kern compiler
source under test comes from your working tree. The subshell stops on a
digest mismatch or build failure. If the pin has uncommitted changes,
resolve those with the maintainer before using this route.

```sh
(
  set -eu
  seed=$(mktemp -d)
  echo "Temporary seed directory: $seed"
  revision=$(git log -1 --format=%H -- selfhost/stage0.sha256)
  git archive --output="$seed/source.tar" "$revision"
  tar -xf "$seed/source.tar" -C "$seed"
  (cd "$seed" && scripts/bootstrap.sh --input-hash) > "$seed/inputs.sha256"
  diff selfhost/stage0.sha256 "$seed/inputs.sha256"
  (cd "$seed" && CGO_ENABLED=0 GOWORK=off go build -mod=readonly \
    -trimpath -buildvcs=false -ldflags=-buildid= -o ./kern0 ./cmd/kern)
  digest=$(shasum -a 256 < "$seed/kern0" | cut -d' ' -f1)
  KERN_STAGE0="$seed/kern0" KERN_STAGE0_SHA256="$digest" scripts/bootstrap.sh
  scripts/selfhost-rebuild.sh
)
```

The source comparison checks the inputs against the repository pin.
The second digest checks the copy of the compiler you just built.
Only use sources and toolchains you trust. You can remove the temporary
seed directory after the rebuild.

The rebuild blocks Go on `PATH`. It requires stages 2 and 3 to emit
identical LLVM. Binary equality is reported separately because linker
metadata can vary. Both stages produced byte-identical executables
on each of the [tested Linux x86-64 and macOS arm64 hosts](../selfhost/PLAN.md#verification).

## Use the compiler you just built

Use the path below directly, or add `$PWD/dist/bootstrap` to the front of
your shell's `PATH` and run `kern --help`. The relative link `kern` points
to `kern-self`. The rebuild leaves any existing `kern` entry untouched.

For a first project, try `kern doctor --target=native`, then
`kern new hello` in a directory where `hello` does not exist. From
`hello`, `kern dev --once` runs one test and `kern run` prints `42`.
Use `kern guide` for offline topics and `kern guide costs` to inspect
the example. Doctor checks for tools. Building the starter verifies that
the compiler and system linker actually work together.

Return to the checkout root to try the bundled examples.

```sh
compiler="$PWD/dist/bootstrap/kern-self"
"$compiler" run examples/selfhost_ir/main.kern
"$compiler" test --human --jobs=2 --run='^stack\.test_push_' examples/testing/app.kern
"$compiler" build --opt=release -o dist/bootstrap/kawk examples/kawk/kawk.kern
printf 'oak 7\nelm 5\n' | dist/bootstrap/kawk '{ total += $2 } END { print total }'
```

Look for `sum = 50`, two passing stack tests and `12` from the
[AWK interpreter](../examples/kawk/corpus/README.md). The sum loop skips
five. The test filter includes the case that pushes past capacity.

`--run` searches the qualified name, including the module. For
example, `--run='^stack\.(?i:test_push_)'` ignores case only in the test
prefix. Use `\p{L}` for Unicode letters. Word boundaries and `\w` follow
Go's ASCII word rules. See [test filters](../selfhost/resolve/filter.kern)
for the matcher used by both test discovery and regression replay.

The same AWK program also runs directly in the Kern interpreter.

```sh
printf 'oak 7\nelm 5\n' | "$compiler" run --engine=interp examples/kawk/kawk.kern -- '{ total += $2 } END { print total }'
```

To see a native backtrace, run this deliberately failing example.

```sh
"$compiler" run --opt=debug --backtrace --trim-paths tests/trap/bounds.kern
```

The program exits with status 134. The first JSON record points to the
out-of-bounds access on line 9. The second names `t.main` and points to
its declaration on line 6. For an existing binary, set `KERN_BACKTRACE=1`
to show the frames that survived optimization.

For the same information inside an edit loop, start a session with
`--backtrace`. Try this from the checkout root.

```sh
printf 'run\nrun\n' | "$compiler" dev --stdio --backtrace --trim-paths tests/trap/bounds.kern
```

Both replies include `result.run.backtrace.frames`. The second run reuses
the binary. For tests, use `test --human --backtrace` to print the call
stack under each failure, or read `runs[].backtrace` on a failing test
in the JSON report.

For all but small native programs, `kern build` automatically compiles
several LLVM units at once. This uses more memory and can change inlining.
Set `KERN_CODEGEN_JOBS=4` to cap LLVM jobs at four, or use
`KERN_CODEGEN_JOBS=1` without `--cache` for a whole-program build.
Saving IR with `--emit-llvm=FILE` also selects one module in both the
self-hosted compiler and the Go seed. This can change generated code
and runtime performance. Benchmark the ordinary build without that flag
and use its executable for disassembly or profiling.
See [parallel native builds](../selfhost/PLAN.md#parallel-native-builds)
for the limits and exceptions.

Ordinary native builds automatically reuse the compiled C runtime
across projects. Local rebuilds and new native kits include a tested
release runtime. With an empty user cache, release builds can use it
when the Clang job, tool metadata and preprocessed sources still match.
On a mismatch Kern compiles the runtime automatically. Release builds
and Linux x86-64 debug builds without DWARF can split the preprocessed
C into three jobs and cache the results as a single verified entry.
Debug jobs retain allocation tracking and identity checks. If the source
layout is unfamiliar or a job emits diagnostics, Kern retries the whole
file. To update the object in a writable kit, run
`scripts/selfhost-rebuild.sh --runtime-only`
in the extracted directory. This leaves the compiler intact.
Set `KERN_NO_RUNTIME_CACHE=1` to compile the C runtime directly.
See [runtime storage and validation](../selfhost/PLAN.md#reusing-objects-across-builds)
for the cache location and exceptions.

To reuse application objects across compiler invocations too, add
[`--cache=DIR`](../selfhost/PLAN.md#reusing-objects-across-builds).
Use a private directory you trust. For example, run this command twice.

```sh
"$compiler" build --cache=dist/bootstrap/objects -o dist/bootstrap/kawk examples/kawk/kawk.kern
```

Both builds check the source and link the executable. The second can skip
compiling unchanged LLVM units and the C runtime. For continuous edits,
`kern dev` also keeps the working executable in memory.

**Build for another machine.** Use `--target` to override the `target` in
`kern.mod`. For example, with a Clang toolchain set up for Linux ARM64,
build a program to copy to that machine.

```sh
"$compiler" build --target=aarch64-unknown-linux-gnu -o dist/bootstrap/sum-linux-arm64 examples/selfhost_ir/main.kern
```

Clang needs the destination's headers, libraries and linker. To generate
LLVM without linking, use `emit-llvm --target=aarch64-unknown-linux-gnu`.
The [hosted targets](../selfhost/PLAN.md#hosted-build-targets) cover
x86-64 and ARM64 on Linux and macOS. Use the host target for `run`,
`test` and `dev`. Without a target, hosted builds follow the running
compiler's CPU. For example, an Intel compiler running under Rosetta
produces an Intel executable even if Clang defaults to Apple silicon.

**Try a bare-metal program without a board.** From the checkout root,
run the example in the interpreter with Clang absent from `PATH`.

```sh
PATH='' "$compiler" run --env=freestanding tests/freestanding/hello.kern || test "$?" -eq 7
```

The program prints a greeting, 42 and a halt record with code 7.
A project with `"env":"freestanding"` in `kern.mod` selects the interpreter
automatically. This checks the program logic. Use QEMU or hardware for
the startup code, linker script and board.

**Boot an image without an OS.** The Kern-built driver checks calls against
the bare-metal runtime before linking. From the repository root, try

```sh
"$compiler" check --env=freestanding tests/freestanding/hello.kern
"$compiler" build --env=freestanding -o /tmp/kern-hello tests/freestanding/hello.kern
qemu-system-aarch64 -M virt -cpu cortex-a72 -serial stdio -display none -no-reboot -kernel /tmp/kern-hello
```

With `ld.lld`, the last command prints the greeting, 42 and a halt record
with code 7. Without `ld.lld`, the build produces an archive for a separate
link step. For x86-64 use `--target=x86_64-unknown-none-elf` with
`llvm-objcopy` and the [q35 board](freestanding-porting.md).
The [image options](../selfhost/PLAN.md#freestanding-images) also let you
replace the board, startup code and linker script.

**Watch a generic turn into concrete code.** The
[buffer example](../examples/selfhost_slices/main.kern) borrows a mutable
slice from two different types of buffer.

```sh
"$compiler" emit-ir examples/selfhost_slices/main.kern | grep 'func @demo.fill'
"$compiler" run --opt=release examples/selfhost_slices/main.kern
```

One source function becomes two specializations, for bytes and signed
integers. The program prints `KERN = 42`.

**Run the assembly yourself.** Ask Kern for the optimized assembly,
then let Clang assemble it and link the hosted runtime.

```sh
"$compiler" emit-asm --opt=release --human examples/selfhost_ir/main.kern > dist/bootstrap/sum.s
clang -O2 dist/bootstrap/sum.s runtime/hosted/src/kern_rt.c -lpthread -lm -o dist/bootstrap/sum-from-asm
dist/bootstrap/sum-from-asm
```

The executable prints `sum = 50`. For tools, omit `--human` to get the
target and assembly in JSON. Use `emit-ir --json` for the semantic IR.
Both support [library inspection](../selfhost/PLAN.md#inspecting-generated-code)
without a main function.

**Look inside the compiler.** Follow the driver's call to `ParseFile`
through name resolution and type checking, then ask which traps the
small sum program can trigger.

```sh
"$compiler" resolve --bindings selfhost/main.kern | grep 'main.kern:.* ParseFile ->'
"$compiler" types --show-types selfhost/main.kern | grep 'main.kern:.* ParseFile :'
"$compiler" show-effects examples/selfhost_ir/main.kern
"$compiler" show-reach --opt=release --root=gate.checksum examples/gate/gate.kern
"$compiler" gate --human examples/gate/gate.kern
"$compiler" explain-ownership --line=13 examples/selfhost_ir/main.kern
```

The [reach query](../selfhost/PLAN.md#inspecting-reachable-costs) follows
`gate.checksum` into `gate.fold` and points to the exact expressions that
allocate or still need a bounds check. Repeat `--root=NAME` to compare paths.
The gate checks the same counts against the example's committed baseline.
For your own project, use [separate baselines](../selfhost/PLAN.md#checking-a-cost-baseline)
when comparing builds from different optimizers.

The [ownership query](../selfhost/PLAN.md#inspecting-ownership) shows
what a line declares, where each value is borrowed or consumed, and
where the compiler schedules cleanup.

**Save a binary with source symbols.** Use `--debug` to inspect it later
with LLDB or GDB. This bypasses the object cache. Keep the matching
`sum.dSYM` directory with the executable on macOS. Linux embeds the
symbols in the executable.

```sh
"$compiler" build --debug -o dist/bootstrap/sum examples/selfhost_ir/main.kern
lldb dist/bootstrap/sum
```

In a standalone LLDB session, try the commands below without `kern-own`.
The `debug` command loads that helper automatically.

**Stop at a binding in LLDB.** Run
`"$compiler" debug --opt=debug examples/selfhost_ir/main.kern` and enter
these commands at the LLDB prompt.

```text
breakpoint set -f main.kern -l 13
run
frame variable n
kern-own
continue
quit
```

At the declaration of `total` in `demo.sum`, LLDB should show `n = 10`.
`kern-own` uses LLDB's Python support to ask the compiler about the
declarations on the stopped line. It reports `state=owned` for this one.
It reads the sources on disk, so rebuild after edits. Continuing prints
`sum = 50`. Optimized builds can inline calls and remove locals.

If LLDB is missing, the driver prints two paths. Run
`lldb -s COMMAND_FILE -- EXECUTABLE` once LLDB is available. Keep the
whole temporary directory together, including the Python module, project
map and any macOS debug symbols. Remove it after debugging. When Kern
starts LLDB itself, it cleans up after the session.

For a longer experiment, try the [native edit loop](../selfhost/PLAN.md#native-development-sessions),
[release inliner tests](../tests/selfhost_inline_test.go) or
[ownership checks](../selfhost/PLAN.md#ownership-and-initialization).

## Run the compiler fixtures without Go

From the checkout, point `KERN_FRONT` at a trusted unpacked kit or leave it
unset to test `dist/bootstrap/kern-self`. The selected compiler builds the
[fixture runner](../tools/kern-fixtures/main.kern) and runs the programs.

```sh
scripts/selfhost-fixtures.sh tests/trap/time_overflow.kern tests/trap/import_oom
scripts/selfhost-fixtures.sh --front-end
KERN_JOBS=6 scripts/selfhost-fixtures.sh
KERN_JOBS=6 scripts/selfhost-fixtures.sh --qemu --tsan
```

Use `--front-end` for the positive, negative and adversarial fixtures.
The runner checks expected diagnostic codes and rules in debug and release,
applies suggested fixes in memory and checks that rejected input produces
no partial IR. Wasm fixtures use both target widths. The six output cases
in the positive directory also run their programs.

With no paths, the script also runs hosted programs, trap cases, concurrency
and litmus tests, native C interop and interpreted freestanding programs.
The default is four parallel jobs. Each fixture runs in a temporary directory.
Use trusted inputs because the runner executes native programs.

The runner checks exit status and expected output, then compares trap kinds,
files and byte ranges across the interpreter and native code in debug and
release. Fixture headers can restrict the configurations. Stack exhaustion
can occur in different frames, so the runner checks only the trap kind
for stack faults. Any failure or missing result fails the script.

- `--qemu` also boots freestanding images in debug and release. Install
  `ld.lld`, `llvm-objcopy`, `qemu-system-aarch64` and `qemu-system-x86_64`
  alongside a Clang with both targets. The runner checks the full console
  transcript and the exit status for each [board](../tests/freestanding/README.md).
- `--tsan` uses the checkout's build helper and Clang's ThreadSanitizer
  runtime. Fixtures marked clean must run without reporting a race. The
  intentional race must produce a data race report. Without this flag,
  the intentional race appears as a skip.

## Keep a working seed

Run `scripts/selfhost-package.sh` to stage and rebuild a
[relocatable native kit](../selfhost/PACKAGE.md) under `dist/seeds`.
Keep a trusted digest separately. The kit includes sources, the standard
library, the hosted C runtime and the native test runner. Read the
[recovery procedure](../selfhost/PLAN.md#rebuilding-without-go) before
replacing your only working compiler.

For a local test build, give the kit a version label. On macOS,
[versioned kits use Xcode's SDK](releasing.md#local-native-release-rehearsal).
Unversioned development kits keep the current shell's toolchain.

```sh
scripts/selfhost-package.sh --version v0.0.0-rc.1
scripts/selfhost-package-test.sh --version v0.0.0-rc.1
```

The first command writes a separate archive such as
`kern-self-v0.0.0-rc.1-linux-amd64.tar.gz` and a checksum. It sets the
version in the staged sources only. The second command tests relocation,
rebuilding and byte-identical repacking in temporary directories with
Go blocked. Neither command creates a Git tag or publishes a release.

Labels take the form `vX.Y.Z` with an optional suffix such as `-rc.1`.
Use decimal numbers for the three components and groups of ASCII letters
or digits separated by dots or hyphens for the suffix. The whole label
may contain up to 48 characters. Use `--version devel` to return to the
unversioned archive name. Omitting the option preserves the source label,
which defaults to `devel` in a checkout.
