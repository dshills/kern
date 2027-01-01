# Kern native compiler kit

This development build contains a hosted Kern compiler, its source,
standard library, C runtime and native test runner. Use it on the same
operating system and architecture as the package. Native builds require
Clang, a linker and system headers. Checking a project and running the
starter with the interpreter work without those tools. Go is unnecessary.

Verify the archive against a digest from a trusted source before extracting
it into an empty directory. A checksum bundled with an untrusted download
cannot establish its origin. Keep the archive for recovery.

`kern version` reports the kit version and, for a snapshot of a Git
commit, its first 12 hexadecimal characters. The `go` field is empty.
Rebuilding the bundled sources retains the original kit identity, even
after local edits.

## Try it

From the extracted directory, run these commands in a fresh shell.

```sh
unset KERN_ROOT KERN_FRONT KERN_FRONT_SHA256
export PATH="$PWD/bin:$PATH"
kern --version
kern --help
kern help dev
kern check selfhost/main.kern
kern run examples/selfhost_ir/main.kern
kern profile examples/selfhost_ir/main.kern
kern build --opt=release -o demo examples/selfhost_ir/main.kern
kern bench --runs=5 -- ./demo
kern test --human examples/testing/app.kern
(cd examples/properties && kern test --human --cases=8 --seed=0)
(cd examples/testing && printf 'check\ntest\ntest\n' | kern dev --stdio --affected --explain)
```

Expect `sum = 50`, four passing stack project tests and eight passing
byte-packing trials. The profile repeats the sum and writes a JSON array
to stderr. Look for `demo.sum` near the top. Each row counts calls and
visits to Kern IR blocks across threads. Try `--opt=release` to see work
move into the caller when the compiler inlines a function. These counts
measure work and the instrumentation itself slows down the program.

For ordinary tests and properties, `kern test` compares interpreter and
native execution in debug and release. Without Clang it runs both
interpreter configurations and reports that native tests were skipped.
Use `--engine=native` to require Clang. Use `kern dev` for quick checks
between edits and `kern test` to compare results before handoff.

To keep a debuggable executable without starting a debugger, use
`kern build --debug -o demo examples/selfhost_ir/main.kern`. On macOS
keep `demo.dSYM` beside `demo`. Linux stores the symbols in the executable.
`--opt=debug` selects language checks. Add `--debug` for source symbols.

To step through the example, run `kern debug --opt=debug examples/selfhost_ir/main.kern`.
In LLDB, enter `breakpoint set -f main.kern -l 13`, then `run`, `frame variable n`
and `kern-own`. Expect `n = 10` and an owned binding for `total`.
Use `continue` and `quit` to finish. The ownership command uses LLDB's
Python support and this kit's compiler. If LLDB is missing, Kern prints
the paths of the saved executable and LLDB command file.

The benchmark runs the release executable once to warm up and then
reports five timings and their median in nanoseconds. Use
`kern guide performance` to compare two commands with matching stdout.

Add `--capture` to keep minimized failures under
`kern.regressions/` in your project. Capture needs a filesystem that
supports hard links. Both compilers read these saved inputs.
The last command checks the stack project and runs its tests twice.
Look for `"binary_reused":true` in the second test response.

Keep `kern dev` running while fixing a typed property. After saved cases,
it retries the last compatible failing input before generating new ones.
A passing retry leaves the full set of scheduled cases intact. The session
reports retries separately in `property_retries`.

For guided trials, try `(cd examples/property_lab && kern test --fuzz --human)`.
Add `--engine=interp` to `test` or `dev` for a search without Clang.
The compiler instruments user functions and follows new paths by changing
one input at a time. To try a failing case, make a copy of that directory
and change `return d == 4u8` to `return false` in its `lab.kern`. Run
`kern test --run=marker --fuzz --capture` in the copy. With seed 42 it
finds `1,2,3,4`. Restore the line and run `kern test` to exercise the saved
input in both build modes. `kern dev --fuzz` restarts the search on edits.

Use `caps` in `kern.mod` to restrict production modules. For example,
`"caps": {"app": ["io"], "dependencies": []}` permits printing in
`app` and denies restricted operations in imported project modules.
`kern check` reports violations as `CAP_DENIED`. The same checks run
before building, running or testing, including in `kern dev`.
Test files are exempt. These compile-time checks do not isolate a process.

Ordinary release builds can use the bundled runtime immediately, even
with an empty user cache. Kern checks the Clang job, tool metadata,
preprocessed sources and object checksum. If your toolchain or headers
differ, Kern builds the runtime from source and caches it automatically.

To prepare a writable kit for repeated builds with empty caches on a
different toolchain, run `scripts/selfhost-rebuild.sh --runtime-only`
from the kit directory. It verifies the packaged seed, builds and runs
the sum example, then replaces only the release runtime. The compiler
and its source are unchanged.

To reuse LLVM and C runtime objects between builds, pass `--cache=DIR` to
`kern build`. Choose a private directory you trust. The compiler checks
each object in process and recompiles on a miss. It always rechecks the
source, preprocesses runtime inputs and links again. Set
`KERN_NO_RUNTIME_CACHE=1` to bypass C object reuse. Entries remain
until you clear the directory.
Omit the option for whole-program LLVM optimization.

For an editor or agent, `kern version` lists supported response schemas.
With no filenames on the command line, `check`, `explain-ownership`, `show-layout`, `show-effects`, `show-reach`,
`show-allocations`, `show-copies`, `show-bounds-checks`, `format` and
`apply-structured-edit` accept one JSON request on standard input.
For `show-reach`, use schema 0.6 and supply `roots` or repeat `--root=NAME`.
For example, run these commands in the extracted directory.

```sh
printf '%s\n' '{"schema_version":"0.6","command":"check","files":["examples/testing/app.kern"]}' | kern check
kern show-reach --root=app.main examples/testing/app.kern
```

To track costs across edits, start with a fresh baseline in the example.
The first command records the current costs. The second checks for increases.

```sh
kern gate --update --opt=release --root=app.main examples/testing/app.kern
kern gate --human examples/testing/app.kern
```

`kern --version`, `kern version` and `kern doctor` report the kit label,
which defaults to `devel`. A kit built directly from a working directory
has an empty `commit` field unless its sources already carry a snapshot
revision. Use the trusted archive digest to identify an exact build.

Preview a file with `kern format --human app.kern`. Use
`kern format --human -w app.kern` to rewrite it quietly. The formatter
reads and parses every entry before writing any changes. A read or syntax
error leaves all files untouched. A write error can leave earlier entries
updated.

Keep the directory together.
The relative link in `bin` lets you move it and add its new location to
`PATH`. The compiler locates the standard library and runtime beside its
own executable. Use `--root DIR` to choose a different support tree.

## Start your own project

With the kit’s `bin` directory on `PATH`, change to
your usual projects directory. Choose a directory name that is still free.

```sh
kern doctor --target=native
kern guide start
kern new hello
cd hello
kern dev --once
kern run
kern guide --search bounds
```

The starter has one test and prints `42`. The test supplies its own input,
so editing the readings in `main` changes the output independently.
Use `kern guide costs` to inspect the zero-allocation budget on `total`.
Without Clang, use `kern doctor` for tool discovery, then run the starter
from the `hello` directory with the interpreter.

```sh
kern dev --once --engine=interp
kern run --engine=interp
```

## Check unsaved edits

Configure your editor's language server command with the absolute path to
this kit's `bin/kern` and the single argument `lsp`. Keep the rest of the
kit beside the executable. The server provides live diagnostics, compiler
quick fixes, formatting, document symbols, go-to-definition, references,
rename, hover, signature help and completion. It never writes your edits.

Try misspelling `readings` at the call to `total` in the starter project.
The editor should flag the unresolved name before you save. Undo the
change and the diagnostic should clear. Jump from the call to the
definition of `total`, then hover over `readings` to inspect its type and
ownership. Place the cursor just inside the call to see the signature.
Type the first few letters of `readings` and request completion to see
the local binding. Try renaming it to `samples`. Review the proposed
edits in your editor before applying them. With a workspace folder open,
the server also checks other programs that import a renamed declaration.
It considers up to 200 sorted entry paths and skips programs that fail
to load. Check the editor log for discovery warnings.

## Optional parallel debug builds on Linux x86-64

With LLVM 18 or newer development files installed, you can compile the
LLVM units of a clean debug build in one process. From the kit root, run

```sh
tools/kern-llvm-worker/build.sh "$PWD/bin/kern-llvm-worker"
KERN_LLVM_BATCH="$PWD/bin/kern-llvm-worker" bin/kern build --opt=debug -o ./kern-debug selfhost/main.kern
```

Set `LLVM_CONFIG` when building the helper to select the LLVM installation
matching your Clang. Use an absolute path to a trusted worker. Each build
starts a fresh process. There is no background service. The helper uses
one LLVM context per unit and respects `KERN_CODEGEN_JOBS`. Clang still
handles single-unit builds, release builds, `--debug` with DWARF, C
companions, explicit object caches and retries after helper failures.
Omit `KERN_LLVM_BATCH` to use the default Clang path.

## Optional parallel release builds

For Homebrew LLVM 23.1.8 on arm64 macOS, try the one-shot release worker
from the kit root. Put the matching Clang on your path first.

```sh
export PATH="/opt/homebrew/opt/llvm/bin:$PATH"
tools/kern-llvm-worker/build.sh "$PWD/bin/kern-llvm-worker"
KERN_LLVM_RELEASE_BATCH="$PWD/bin/kern-llvm-worker" bin/kern build --opt=release -o ./kern-release selfhost/main.kern
```

On x86-64 Ubuntu with glibc and Clang 18.1.3, use matching LLVM 18.1.3
headers and shared library. This build requires C++17 to enable the ELF
address significance table that Clang emits. The default worker build
still needs only C. From the kit root with the matching clang on PATH, run

```sh
KERN_LLVM_LINUX_RELEASE=1 LLVM_CONFIG=llvm-config-18 tools/kern-llvm-worker/build.sh "$PWD/bin/kern-llvm-worker"
KERN_LLVM_RELEASE_BATCH="$PWD/bin/kern-llvm-worker" bin/kern build --opt=release -o ./kern-release selfhost/main.kern
```

To link the required LLVM components into the Ubuntu worker, add
`KERN_LLVM_STATIC=1` to the worker build command. This needs the matching
LLVM component archives and the development libraries listed by
`llvm-config-18 --link-static --system-libs core native irreader passes`.
The worker remains dynamically linked to system libraries. Rebuild it to
pick up LLVM updates.

To use jemalloc for LLVM allocations on this Ubuntu configuration, install
`libjemalloc2` and add `KERN_LLVM_JEMALLOC=1` to the worker build command.
The resulting worker needs `libjemalloc.so.2` wherever it runs. This option
does not change the allocator in Kern applications. Omit it when building
the worker to keep the default system allocator.

Use an absolute path to a trusted worker. It loads LLVM once and forks
one child per unit. A batch requires 2–16 units within the
`KERN_CODEGEN_JOBS` limit. The driver checks the Clang job and direct
link plan before accepting the objects. Unsupported jobs, explicit
object caches, DWARF, profiling and worker failures use Clang.
Unset `KERN_LLVM_RELEASE_BATCH` to return to the default.

For an eligible Ubuntu release batch, you can also start LLD while LLVM
compiles the objects. Build the helper with matching LLD development files
and set `KERN_RELEASE_LINKER` to its absolute path for the build.

```sh
LLVM_CONFIG=llvm-config-18 tools/kern-lld-worker/build.sh "$PWD/bin/kern-lld-worker"
KERN_LLVM_RELEASE_BATCH="$PWD/bin/kern-llvm-worker" \
KERN_RELEASE_LINKER="$PWD/bin/kern-lld-worker" \
bin/kern build --opt=release -o ./kern-release selfhost/main.kern
```

LLD can change executable layout. This option is independent of
`KERN_DEV_LINKER`. Only a validated native x86-64 ELF batch with a
`/usr/bin/ld` job can use it. The driver retries the system linker on
LLD warnings, failure or an invalid executable header.

## Faster edit and test sessions

From the verified kit directory, run one setup command for the launcher
you want. Both launchers take the same arguments as `kern dev`, use
the compiler beside them and keep their settings local to the session.
They work after moving the kit. Keep using `kern dev` for the defaults.

For native development on Linux x86-64 or Apple silicon, keep LLVM and
LLD loaded between edits. With the kit's `bin` on your PATH, try

```sh
scripts/setup-dev.sh
(cd examples/testing && printf 'test\ntest\n' | kern-dev --stdio --affected)
```

For faster debug tests on Apple silicon, you can instead use LLVM and a
prewarmed in-memory linker. This selects `--engine=jit` for tests.
Use native sessions for release builds or projects with C companions.

```sh
scripts/setup-dev.sh --jit
(cd examples/testing && printf 'test\ntest\n' | kern-dev-jit --stdio --affected)
```

Both setups require C and C++20 compilers, LLVM 18 or newer with
development headers, shared libraries and `llvm-config`. Native setup
also requires matching LLD development libraries and, on Linux, zlib
and Zstandard development libraries. Set `LLVM_CONFIG` or `LLD_PREFIX`
for nonstandard locations. Rerun setup after upgrading those libraries.
You can install both launchers. To avoid extra idle processes, set
`KERN_DEV_JIT_PREWARM=0` when launching `kern-dev-jit`.

## Rebuild

```sh
scripts/selfhost-rebuild.sh
kern test --human selfhost/main.kern
scripts/selfhost-recovery.sh
```

The script checks the archived seed against `dist/bootstrap/seed.sha256`
before use. It builds two generations, compares their LLVM and runs the
compiler tests before replacing `dist/bootstrap/kern-self`. The original
`kern-seed` stays in place. Rebuilds use `--trim-paths` to keep the
working directory out of compiler trap locations. To make a new kit from
the working compiler and sources, run `scripts/selfhost-package.sh`.

For sanitizer builds the kit includes `scripts/selfhost-build.sh`.
It defaults to the working compiler. For example, run
`scripts/selfhost-build.sh -o /tmp/kern-sum --sanitize=address examples/selfhost_ir/main.kern`.

The native driver supports hosted `dev`, `format`, `apply-structured-edit`,
`check`, `explain-ownership`, `show-layout`, `show-effects`, `show-reach`, `show-allocations`, `show-copies`,
`show-bounds-checks`, `gate`, `build`, `run` and `test`.
For a quick bare-metal run use `bin/kern run --env=freestanding app.kern`.
This uses the interpreter and prints a halt record on exit. A freestanding
manifest also selects the interpreter. To exercise board startup, build
an image and boot it on hardware or in QEMU.

For a bare-metal image use `bin/kern build --env=freestanding -o image app.kern`.
The kit includes the ARM64 and x86-64 board sources. Install Clang and
`ld.lld` for a linked image, plus `llvm-objcopy` for x86-64. Without
`ld.lld`, the compiler creates an object archive.
For interpreted tests, try `bin/kern test --engine=interp examples/testing/app.kern`.
Use `--det-seed=N` to replay a thread schedule and `--clock-ns=N` to start
each trial with a virtual clock.

For a WebAssembly library, define an `extern "C"` function in the entry module
and omit `main`. Run `bin/kern check --target=wasm32 lib.kern` to check the
exports and their dependencies without external tools. Run
`bin/kern build --target=wasm32 -o lib.wasm lib.kern` with Wasm-capable
Clang and `wasm-ld` on PATH. The kit includes the arithmetic helpers.
The host supplies `env.kern_trap` and calls the exports. Wasm32 uses
four-byte pointers and ABI version 2. For a Memory64 host, select
`--target=wasm64` for eight-byte pointers and ABI version 1.

For portable Wasm trap locations, build from the project directory with
a manifest or relative input paths. The compiler strips the working
directory from those source names and records standard modules as
`std/NAME.kern`. Use `--trim-paths` to shorten absolute inputs under the
working directory too. Files outside that directory can keep absolute
paths.

This kit is a development snapshot and does not replace the official
distribution.
