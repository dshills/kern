# The Kern edit loop

For focused compiler tests and CI timing, see [measuring the edit loop](reports/ci-velocity.md).

For a first run, [write a small project](getting-started.md). To connect a
coding agent, [try the complete edit and repair example](ai-coding.md)
or jump to the [stdin protocol](#editor-and-agent-requests).

Both compilers support watch mode, `--once` and `--stdio`. Both accept
`--affected --explain` in persistent test sessions. Check `kern --version`
before choosing an engine. The [self-hosted compiler](../selfhost/PLAN.md#native-development-sessions)
can check edits without Clang. A persistent session checked an edit to
[its own source](reports/selfhost-benchmarks.md) in 18.72 ms on an M4 Pro.

| Request | Self-hosted default | Go reference default |
| --- | --- | --- |
| `check` | Check without executing | Check without executing |
| `test` | Native with Clang | Interpreter |
| `run` for a hosted app | Native with Clang | Interpreter |
| `build` | Native with Clang | Native with Clang |

For native builds the self-hosted driver can avoid a full rebuild.
After source edits it rechecks the program, regenerates LLVM
and [reuses matching objects](reports/dev.md#native-object-reuse).
If all build inputs match, it can skip the link and rerun the executable.
On macOS, native debug sessions also keep up to two private executable
files each for applications and tests. This speeds up [reruns and
reversions](reports/dev.md#macos-executable-startup) when the executable
bytes match. Each application run and each ordinary native test still
starts a fresh process. In self-hosted native debug `dev --stdio` sessions
on macOS, Kern can keep idle test supervisors with each retained executable
(up to 16, limited by `--jobs`). Kern checks the file mode and executable
bytes before reuse. Supervisors exit on retirement or session shutdown.
Older runners can fall back to one-shot supervision before dispatch.
Kern never retries a submitted test to recover from a supervisor failure.
For debug builds it [prepares the link](reports/dev.md#self-hosted-debug-linking)
while compiling changed objects in parallel. On supported macOS and Linux
x86-64 toolchains, later edits reuse the validated linker command with
fresh paths. Restart the session after changing toolchains or SDKs.
Set `KERN_CODEGEN_JOBS=1`
to serialize object compilation. Trailing comments and blank lines beyond
the last emitted source location can reuse the binary. Moving a trap still
updates its location, and rerunning a test always executes it.
Its selector [can save time on test execution](reports/dev.md#native-test-selection).
It measures changes since the last completed test run, so intermediate
`check` commands preserve them.
The Kern-built driver also supports [guided property testing](../selfhost/PLAN.md#native-property-tests)
with `--fuzz`. It measures native control flow by default. Use
`dev --engine=interp --fuzz` to run the search without invoking Clang.
The test program stays in memory between unchanged requests. Each trial
runs in a separate process. The two drivers share replay tapes and saved
cases, though their coverage counts can differ.

With the Kern-built driver, request an interpreted application run by
sending `run {"engine":"interp"}`. The setting applies to one request.
Plain `run` and `run {"engine":"native"}` use the native toolchain, as does
`build`. The startup flag `--engine=interp` selects the test engine.
With self-hosted `kern` on PATH, try this from the checkout root without Clang.

```sh
printf '%s\n' check 'run {"engine":"interp"}' test 'run {"engine":"interp"}' |
    kern dev --stdio --engine=interp examples/testing/app.kern
```

The second run reuses compiled application code and starts a fresh
interpreter. Both runs print `12`. The Go driver already interprets
`run` and rejects the optional `engine` field.

With [either compiler](getting-started.md) on your PATH and Clang
available for self-hosted tests, start watch mode from the checkout root.

```sh
(cd examples/testing && kern dev)
```

Kern runs all four tests immediately. In [app_test.kern](../examples/testing/app_test.kern),
change the expected product from 12 to 13 and save. The next result names the
failing test. Undo the edit and save to see the suite recover. Ctrl-C ends
the session.

The table uses the Go reference defaults for tests and coverage. For
the equivalent interpreter session with self-hosted Kern, add `--engine=interp`.

| Command | Work after each save |
| --- | --- |
| `kern dev` | Check the project including tests and run the selected tests under the debug interpreter. |
| `kern dev --affected` | Start with all tests. After eligible edits, rerun tests that reach a changed function or initializer, plus previous failures. |
| `kern dev --affected --explain` | Show why each test ran, or why Kern selected the full suite. |
| `kern dev --run=product` | Filter tests by name using a regular expression. |
| `kern dev --cases=250 --seed=42` | Run up to 250 trials per selected property with a fixed seed. |
| `kern dev --fuzz` | Use interpreter coverage to guide property inputs. Combine with `--cases=N`, `--seed=N` and `--capture`. |
| `kern dev --capture` | Save new failing property inputs in the project's `kern.regressions/` directory. |
| `kern dev --check-only` | Diagnose edits without executing tests. Both drivers support hosted projects, freestanding images and Wasm libraries. |
| `kern dev --build -o ./app` | Build the hosted application, excluding automatically discovered tests. Requires Clang. |

Use `--once` to run one cycle and exit. Add `--json` for one compact response
per cycle. Pass source files after the options or use the project's
`kern.mod` entry. A successful check with zero selected tests is possible.
Read the test counts when a specific test must run.

For a WebAssembly library, set `"target":"wasm32"` or `"target":"wasm64"`
in `kern.mod`. Run `kern dev --check-only` or send `check` to
`kern dev --stdio`. After an edit, the Kern-built driver checks the full
graph reachable from exports, including unchanged callers. Repeating a
successful check with unchanged inputs can reuse it. Run the resulting
library in a WebAssembly host.

For a freestanding project, set `"env":"freestanding"` in `kern.mod`.
Use the same check commands to catch calls to hosted services before
linking. Test files may use those services. Use `kern build` to produce
the image.

### Checks from separate processes

If your tool launches a new process for every check, both drivers accept
`kern check --cache=DIR`. Use a private directory and keep using the
same path between calls. The [Kern-built driver](../selfhost/PLAN.md#reusing-checks-across-processes)
checks the current files and directory listings before reusing a result.
This works best on larger projects. On small ones, verifying the compiler
and inputs can take longer than a fresh check. For frequent edits, keep
`kern dev --stdio` open so it can reuse parsed files in memory.

### Choosing which tests run

By default, each request reruns every test matching `--run`, even when
all compiled code is reusable. Use this for tests that depend on files,
the clock, services or other inputs outside the source tree.

For a large suite of isolated tests, try `--affected` in watch or stdin
mode. The selector follows calls, function references, closures, setup,
teardown, release functions and destructors. If two tests pass different
callbacks to the same helper, editing one callback reruns its callers.
Editing the shared helper reruns both tests. Kern considers references
on every branch, even those the previous run missed. It also tracks
reads of thread-local globals and constants, including constants folded
into another value. The explanation path can end at the changed
initializer, for example `app.test_first → app.first → lib.Base`.

In self-hosted sessions, appending tests to one existing `_test.kern`
file can run just the new tests plus previous failures and tests that
reach foreign code. You can append helpers and structs with the tests.
Kern checks that the previous sources still match exactly, that the new
names were absent from user code, and that the selected tests reach
every added function. A new hook, a possible name conflict, removing
tests or adding more than 16 declarations triggers a full filtered run.

Kern keeps tests that reach foreign code and reruns previous failures
until they pass. An unchanged request, a broader edit or an edit with no
known test callers runs the whole filtered suite. This also applies when
just one edit in a batch has no known test callers. Selection uses source
dependencies and cannot detect a changed fixture or shared external state.

Add `--explain` to inspect the decision. In JSON, `result.selection.mode`
is `affected` when the dependency analysis selected tests. Each entry in
`selection.reasons` names a test. A `changed` or `foreign` reason gives
one possible dependency path. A path starting in a file hook also has
`hook` set to `setup` or `teardown`. A test kept solely because it failed
last time has reason `previous_failure`. For example, a method change
could yield this entry.

```json
{"app.test_total":{"reason":"changed","path":["app.test_total","app.total","app.Cell.score"]}}
```

When Kern keeps the full filtered suite, the mode explains the decision.
`full_compile` includes the first test run and broader edits.
`unknown_callers` means some edit could not be linked to a test.
`unchanged`, `single_test` and `corpus_changed` cover repeat requests,
a single available test and changed saved regression cases.

In the example, `kern dev --affected` runs four tests at startup. Editing
the product assertion reruns one test and reports three omitted. Omitted
tests never count as passes.

To try this with callbacks, run
`(cd examples/property_lab && ../../kern dev --affected --fuzz)`.
Change `99u64` to `98u64` in the [record generator](../examples/property_lab/lab_test.kern).
Only `test_records` reruns. The stack property uses its own callbacks
and can sit this one out. See [timings on Linux and Apple silicon](reports/dev.md#callback-selection).

The watcher polls every 25 ms when idle, comparing file contents even if
timestamps and sizes match. It waits for a quiet follow-up poll after 5 ms
to group nearby saves. It checks again as soon as each cycle finishes.
Watch mode's `elapsed_ms` starts at the poll that detected the last edit,
so it excludes the wait for that poll. See [measured save latency](reports/dev.md).

## Set up a fast development session

From a trusted Kern checkout with a rebuilt self-hosted compiler, install
the optional helpers and a launcher beside `dist/bootstrap/kern`.
In a native kit the same commands install into `bin`. Use the launcher's
absolute path or put that directory on your PATH.

| Platform | One-time setup | Start in your project |
| --- | --- | --- |
| Linux x86-64 or Apple silicon | `scripts/setup-dev.sh` | `kern-dev --stdio --affected` |
| Apple silicon, JIT tests | `scripts/setup-dev.sh --jit` | `kern-dev-jit --stdio --affected` |

The native launcher uses the LLVM and LLD workers. The JIT launcher uses
the LLVM worker and a prewarmed JIT runner for debug tests. Both require
LLVM development files and a C++20 compiler. Only native setup requires
LLD. See below for dependencies, engine limitations and individual setup.
Use `kern dev` for the ordinary session. No shell profile changes are needed.

## Optional persistent LLVM worker

In a self-hosted native debug session, you can keep LLVM loaded across
edits. This helps most when one edit changes several compilation units.
See the [timings and tradeoffs](reports/dev.md#persistent-llvm-worker).

From the Kern checkout, with a bootstrapped compiler and the LLVM development
headers and shared library installed (tested with LLVM 18 and 23), run

```sh
tools/kern-llvm-worker/build.sh "$PWD/dist/bootstrap/kern-llvm-worker"
cd tools/krg
KERN_LLVM_WORKER="$PWD/../../dist/bootstrap/kern-llvm-worker" \
  ../../dist/bootstrap/kern dev --stdio --affected
```

Send `test` on its own line, edit a file and send `test` again. The
`objects.worker_units` count reports newly compiled LLVM units when
the worker pool is active. Set `LLVM_CONFIG` when building the helper
if your `llvm-config` is outside the search path.

For CPU-heavy tests, try `KERN_LLVM_DEV_OPT=1` when starting a session
with the persistent LLVM worker. Restart the session to change modes.
The worker spends more time compiling each changed unit to reduce execution
time. Small tests may be slower. Modules with source-level debug information
keep the usual pipeline. This setting leaves batch and release builds alone.
Compare both modes on your own edits or use
`KERN_LLVM_DEV_OPT=1 python3 bench/dev/physics_edits.py dist/bootstrap/kern-dev-jit --rounds 5`
on Apple silicon after rebuilding the helper with `scripts/setup-dev.sh --jit`.

Enabling the worker normally divides debug code into 16 cache entries
for 32–191 functions and 32 entries for larger programs. Smaller programs
keep one entry. The initial build can take longer, but an edit generally
recompiles smaller objects. See the [measured tradeoffs](reports/optimization-journal.md).

Kern also uses 32 entries for medium programs when it separates support
code. Seven entries hold functions without an application source location,
such as library and generated helpers. Kern selects this layout when at
least 32 such bodies outnumber the remaining bodies and together contain
at most 14,000 IR instructions. This reduces
the amount of unrelated code compiled after a source edit. Kern keeps
that choice for the session so a small edit cannot change the layout
of all 32 entries.

Debug sessions can reuse objects across function, type and test additions,
removals and renames. Where possible, functions and types keep their previous
numbers so unrelated LLVM instructions stay identical. Some edits
still recompile every object. Examples are the first heap allocation in a
program, adding or removing a destructor, and changing what a closure
captures. Native debug builds with object caching still check unused
helpers. Kern can omit their bodies and any standard library functions
that only those helpers call. Calling a helper again brings its dependencies
back on the next build. Kern keeps exported functions, reachable callbacks
and destructors. It keeps all bodies for debugging with symbols,
profiling, guided tests and programs with C imports so that a missing
C symbol still produces a link error.
[structural_edits.py](../bench/dev/structural_edits.py) compares two
compilers on such edits and checks that their replies agree.

Worker sessions can reuse bounds proofs for large unchanged functions.
Kern validates the new IR first, then compares the instructions, slots,
parameters, labels, arguments and layout information used by the proof
engine. A mismatch triggers fresh analysis. Proofs stay in memory for
the session. Detailed bounds reports always run the analysis again.

Use an absolute path to a trusted worker. Each application or test session
starts helpers on demand and retains up to eight until the session closes.
To limit memory use, set `KERN_CODEGEN_JOBS=4` for the previous limit or
`KERN_CODEGEN_JOBS=1` to limit each pool to one. Clang still handles C
and link preparation. If a helper fails or takes over 15 seconds to reply,
Kern retries that unit with Clang and retires the failed helper.
Unset `KERN_LLVM_WORKER` to disable the feature. Release builds and
`dev --once` use the ordinary toolchain.

## Optional persistent linker

For repeated native debug edits on Apple silicon or Linux x86-64, a
separate helper can keep LLVM's LLD linker loaded. You can use it with
Clang or with the LLVM worker above. It still links all current objects
into a fresh executable on every relink. See the
[paired timings](reports/dev.md#persistent-lld).

Build the helper from the Kern checkout with a C++20 compiler and matching
LLVM and LLD development libraries. We tested Homebrew LLVM and LLD 23
on macOS and LLVM and LLD 18 on Ubuntu. Linux also needs the zlib and
Zstandard development libraries. Set `LLVM_CONFIG` to the desired
`llvm-config` and `LLD_PREFIX` to the directory containing LLD's
`include` and `lib` directories if the defaults don't match your installation.

```sh
tools/kern-lld-worker/build.sh "$PWD/dist/bootstrap/kern-lld-worker"
export KERN_DEV_LINKER="$PWD/dist/bootstrap/kern-lld-worker"
cd tools/krg
../../dist/bootstrap/kern dev --stdio --affected
```

Send `test` on its own line. A successful worker link reports
`objects.fast_link` as true. Set `KERN_DEV_LINKER` only to the absolute
path of a trusted Kern helper. A standalone `ld.lld` or `ld64.lld`
doesn't speak the worker protocol. Unset the variable to use the default
linker. Release builds and one-shot commands keep their usual behavior.

The helper starts alongside compilation and restarts after 128 successful
links to limit memory growth. If it exits, fails to reply within 15 seconds
or returns an invalid executable header, Kern retires it and retries with
the original linker command. An application and its tests may each keep
one helper while the session is open.

## Optional in-memory runs on Apple silicon

macOS spends about 60 ms on the first launch of each new executable. In a
self-hosted debug session, a helper can link the compiled objects in memory
instead. This works for `run` requests and for [tests](#in-memory-tests). In our
[paired runs](reports/dev.md#in-memory-runs-on-macos) an edit reached its
output 70 to 85 ms sooner. Plain reruns take about as long as native ones.

The helper needs macOS on arm64 and a C++ compiler such as Apple Clang.
From the Kern checkout, run

```sh
tools/kern-jit-runner/build.sh "$PWD/dist/bootstrap/kern-jit-runner"
export KERN_DEV_JIT="$PWD/dist/bootstrap/kern-jit-runner"
cd tools/krg
../../dist/bootstrap/kern dev --stdio
```

Then ask for the engine by name on each request.

```text
run {"engine":"jit","args":["func main","main.kern"]}
```

The reply has `run.engine` set to `jit`. Setting the variable alone changes
nothing for `run`, `test` or `build`. Use the absolute path of a trusted
helper. It combines well with the persistent LLVM worker above.

Every request starts a fresh process, which links the program and then
calls its `main`. Traps, source locations, backtraces, thread-locals,
arguments, standard streams and exit statuses match a native debug build.
A program can start itself again through argument zero. Kern never
switches engines for you. If the helper cannot load the program, the reply
is a diagnostic and no application code has run. Once `main` has started,
Kern reports whatever happens and never repeats the run.

Expect these differences from a native executable.

- Crash reports and debuggers name the process `kern-jit-runner`. LLDB
  has no symbols for the program. Use `kern debug` or a native run.
- `total` in a `KERN_ALLOC_REPORT` can differ slightly. It counts each
  reallocation that moved, which also varies between native runs.
- Release sessions, C companions and other hosts are unsupported.
- The helper rejects objects that need a loader, for example C constructors
  or Objective-C metadata. It also rejects any section or relocation kind
  it does not know. It supports up to 2 GiB of mapped image layout and
  16 KiB alignment. Branches must fit the ARM64 instruction range.
  Use native execution for programs outside these limits.

### In-memory tests

Choose the engine for a session's tests when you start it. This also works
in watch mode, without `--stdio`.

```sh
../../dist/bootstrap/kern dev --engine=jit --affected
```

In our [measurements](reports/dev.md#in-memory-tests-on-macos) an edit to
krg reached its test results in 31 ms instead of 107. Test records have
`engine` set to `jit`. Verdicts, trap locations, backtraces and captured
output match the native engine. Application requests in the same session
still choose their own engine.

For short edit loops on Apple silicon, you can opt into starting fresh
helpers ahead of time. Rebuild the runner alongside the compiler.

```sh
KERN_DEV_JIT_PREWARM=1 ../../dist/bootstrap/kern dev --stdio --engine=jit --affected
```

After a test reply the session can keep up to sixteen idle processes,
bounded by the job count. When four or more helpers need to start,
Kern can read the next command and check the project while they start.
They load no project code until the next validated test request.
Each then runs one test, or becomes a linked worker as described below.
If a helper fails before dispatch, the session disables prewarming and
starts the test normally. After dispatch it never retries. Closing the
session reaps idle helpers. Restart the session if you replace the runner.

With `--stdio`, a helper can link the program once and then fork a process
for each test. Kern uses these workers for generated properties and for
suites with enough tests to repay the link. That is at least two tests, or
twice the job limit (at most 32) with prewarming. An idle worker stays for
the next request and ends when the program or the helper changes. A worker
has one thread and never runs project code, so every test still starts with
its own copy of the linked program's initial data and thread-local state. A
worker that ends without a result fails the request with a diagnostic. No
test is repeated, and the next request starts new workers.

Runners without this protocol keep one link per test. For generated
properties, Kern can then start up to four runners within the
same job limit, including the current case. Each can link the current program
while earlier cases run. Only the next runner receives permission to
execute, preserving seed order. Older runners fall back to one process
at a time. Run `scripts/setup-dev.sh --jit` to update the helper. On the first failure, Kern discards unused runners before
shrinking. Without workers, saved cases, retries, explicit replays and shrinking
start one process at a time. Application runs are unchanged.

Each test gets a fresh process, linked by itself or forked from a linked
worker, so a crash, an exit or a leaked thread stays with its test. The `--timeout` deadline
includes any linking still outstanding at dispatch and ends the test's
whole process group. A monitor
thread checks every 100 ms for the exit of the driver or worker so an interrupted session
does not leave a running test behind. If any helper
process fails to load the program, the request reports a diagnostic and no
test results, even if other tests finished. Kern does not repeat them.

Repeated runs without an edit are usually faster too, since a native test
launches its executable twice. To compare property runs with and without
prewarming, run `python3 bench/dev/jit_standby.py --workloads properties property_lab`
from the repository root.

To measure consecutive requests against a fixed project, use
`python3 bench/dev/jit_standby.py --rerun-only --workloads tests-4 krg`.
The first request builds a passing suite. Each later request must reuse
the binary and execute tests. Add `--gap-ms 25` to leave time between
requests for idle helpers to start. The delay is outside the timer.

To see where launch time goes on Apple silicon, run
`python3 bench/dev/jit_phases.py --workload krg-all`. It builds a temporary
profiling runner, which declines to be a worker, and measures each step from opening the object bundle
to signaling test readiness. Compare `--cold` or `--gap-ms 25`. The
last-ready row follows the last helper to become ready in each request.
The per-request times show overlap between helpers. Use the uninstrumented
standby benchmark for performance comparisons because tracing adds a
file write to each test.

To compare two builds with prewarming enabled on both, supply
`--baseline-compiler PATH`, `--baseline-runner PATH`, or both. The
other build uses `--compiler` and `--runner` (defaulting to the local
bootstrap binaries). An unspecified baseline component uses the same
binary as the other build. Both use this checkout's library and runtime
sources unless you set `--root` or override the reference tree with
`--baseline-root`. The benchmark alternates session order and rejects
differences in normalized test replies.

`--fuzz`, `--clock-ns`, `--once`, `--opt=release` and `det_sched` tests are
rejected with `--engine=jit`. `kern test` does not accept it.

### Native property startup on Apple silicon

For a native debug session, try prestarting fresh processes for upcoming
property cases. From the repository root, run

```sh
cd examples/properties
KERN_DEV_NATIVE_PREWARM=1 ../../dist/bootstrap/kern dev --stdio --engine=native
```

Send `test` on its own line. Kern prepares up to four cases at a time,
including the current case, bounded by `--jobs`. Each child has its own
input tape. Only the next one receives permission to execute the test.
On failure, Kern discards the unused children before shrinking. The
timeout starts when the case reaches the front of the queue. Startup
can overlap the previous case, so the reported case time can decrease.

This is opt-in. Use `--jobs=1` or unset the variable to keep the serial
launcher. Release, companion C, guided, replay and mixed-engine requests
keep their existing paths. Saved inputs, retries and shrink attempts
also run without speculative launches. If a runner lacks the protocol,
Kern can fall back before submitting a case. It never retries a submitted
case due to a transport failure.

Compare both modes from the repository root with
`python3 bench/dev/jit_standby.py --engine native --native-prewarm --workloads properties property_lab props-4x25`.
Use `--compiler PATH` to select a compiler built with this feature.

## Property tests

Start `(cd examples/properties && ../../kern dev)` from the repository root.
The [round-trip test](../examples/properties/bytes_test.kern) asks Kern
for two bytes and a choice of byte order. It packs the bytes, unpacks
them and checks that both came back in the right order.

In [bytes.kern](../examples/properties/bytes.kern), change
`u16(second) << 8u32` to `u16(second) << 7u32` and save. Kern reduces
the failure to **`first=0 second=1 little=true`**. A single bit landed
in the wrong byte. From the example directory, replay that case across
the available engines and optimization levels with

```sh
../../kern test --run='^bytes\.test_round_trip$' --replay=0,1,1 --human
```

Restore the shift to 8 and save. The running session checks the previous
failure first. If it passes, all 100 scheduled cases still run. A repeat
failure stops the batch early. Kern remembers one failing input per typed
property in memory. Changing the parameter names, order or types discards
that input. Use the replay command to reproduce it after restarting.

Write `//! prop:` immediately above a `test_` function in a `*_test.kern`
file. Kern generates by-value integers and booleans. For custom domains
such as strings and vectors, use a parameterless property and `std/prop.Gen`.
The defaults are 100 cases and seed 1. Both `kern test` and `kern dev`
accept `--cases=1` through `--cases=100000` and `--seed=N` to override
the directive. Typed properties use fixed boundary patterns for the
first seven trials. Custom generators start with an all-zero tape.
Changing the seed affects later trials. Use `--replay` with `--run` to
isolate a failure. A replay replaces generation and cannot take `--cases`.

### Choosing valid inputs

An inclusive range on a named integer parameter keeps the generator,
guided mutations and shrinking inside the domain. Kern checks that both
bounds fit the parameter. For example, the divisor below can never be zero.

```kern
//! prop: range.dividend=-100..=100 range.divisor=1..=12
func test_division(dividend: i32, divisor: i32) {
    q := dividend / divisor
    r := dividend % divisor
    expect(q * divisor + r == dividend)
}
```

Use decimal bounds. Invalid ranges are diagnosed during checking. An
explicit replay or saved regression outside the new bounds produces a
diagnostic. An out-of-range session retry is dropped.

For structured values, pass one `prop.Gen` through a
[record generator](generators.md). For a collection or other mutable
object, define operations and check a [reference model](stateful-testing.md)
after each step. Both use the same replay and capture commands.

### Coverage-guided testing

From the repository root, run the [property lab](../examples/property_lab/).

```sh
(cd examples/property_lab && ../../kern dev --fuzz --capture)
```

Try these two edits individually, restoring each after the failure.

1. In [lab.kern](../examples/property_lab/lab.kern), replace
   `return d == 4u8` with `return false`. With seed 42, the guided
   search finds `a=1 b=2 c=3 d=4`. The reference property compares
   those bytes to the packed integer 16909060 (hex 01020304).
2. In [stack_test.kern](../examples/property_lab/stack_test.kern), replace
   `return self.slots[self.depth]` with `return self.slots[0usize]`.
   The shrunk trace is `push(0), push(1), pop(0)`. The stack returned
   the oldest value. The model expected the most recent one.

Each edit produces a portable regression file. From the example directory,
run `../../kern test --human` after the repairs to check the cases on
both engines in debug and release. See the [measured run](reports/dev.md#property-lab).

`--fuzz` uses the debug interpreter by default. Each property gets a
bounded search per request. After the first seven generated trials, Kern
mutates inputs that reached new edges, mixing in fresh trials every fourth
index. The search starts over on each edit, using saved inputs where
available. The seed reproduces the search for deterministic code with
the same program, configuration and saved cases. Use the exact replay
tape to isolate a failure after an edit. Replay and fuzzing are separate
modes. Fuzzing does not require Clang.

### Keeping a regression

While the shift is still wrong, run the following from `examples/properties`.

```sh
../../kern test --capture --human
../../kern test --cases=1 --seed=111 --human
```

Both commands should fail. The first saves the reduced input in a JSON
file under `kern.regressions/` at the project root. The second starts
fresh and catches the same bug even though its single generated trial
would pass. Restore the shift and repeat the second command. It now
checks the saved input **and** one generated case.

- For automatic capture on each save, start `kern dev --capture`.
  Ordinary runs read saved cases without writing any files.
- To keep one specific failure, add `--capture` to its printed
  `kern test --run=... --replay=...` command. This saves the exact
  input if it fails again. Explicit replay bypasses the saved cases.
- To keep a failure you already observed in `kern dev --stdio`, send
  `capture` directly after `test`. It saves the last failing inputs
  without rerunning the tests. A new check, test, run or build replaces that opportunity.
- Review and commit the files you want the project to keep. Each records
  the property name, replay tape and any named arguments. A saved input
  uses the current property code, including setup and teardown. For
  `std/prop.Gen`, keep the generator's choice order stable.

Passing cases stay in the directory. Remove a JSON file to retire its
case. A malformed file, missing property in a full suite or changed
parameter signature raises `TEST_REGRESSION` so coverage cannot silently
disappear. A change to the saved cases runs the full filtered suite even
with `--affected`. Capture applies to property failures and engine
disagreements. It skips timeouts and ordinary tests.

## Editor and agent requests

Keep one process open per project. Save all changed files, write one command
and a newline to stdin, flush and read one line of JSON from stdout. No
background polling occurs in this mode.

```sh
(cd examples/testing && printf 'check\ntest\nrun\nbuild\n' | ../../kern dev --stdio -o ./app)
```

Each request reads the current files. The optional startup argument `-o PATH`
enables `build`. Close stdin to end the session.

### Running the application

Send `run` for a hosted program with no extra arguments and empty stdin.
To supply arguments and text input, send one line like this.

```text
run {"args":["--format","short"],"stdin":"a line of input\n"}
```

Each request executes `main` in a fresh interpreter. The application sees
its filename as argument zero, followed by the supplied strings. Reads
reach EOF at the end of the input. The driver keeps its own stdin for the
next request. Keep the whole request line below 64 KiB.

`result.run` contains `status`, `outcome`, `stdout`, `stderr` and any
`trap` with a file and byte span. Each stream reports its first 65,536
bytes as text, with invalid UTF-8 replaced and a separate truncation flag.
A nonzero exit, trap or 10-second execution timeout sets `ok` to false.
The session stays open. This executes the program with normal host side
effects. Use trusted projects.

`run` and `build` share the application's checked debug code. They exclude
automatically discovered tests and enforce the project's budgets and
capability policy on each request. Only `build` writes an executable.
A program can run without Clang. The `--run=REGEX` flag still filters
tests only.

### Reading replies

A `check` after changing a single function can return the following
response. The timing here is illustrative.

```json
{"schema_version":"0.6","ok":true,"result":{"sequence":2,"function":"lib.Value","action":"check","elapsed_ms":2.3,"modules":2,"hits":1,"rechecked":["lib"]},"diagnostics":[]}
```

- Inspect `ok` and `diagnostics` on **every** line. Invalid requests can
  return a diagnostic without a cycle result.
- `sequence` counts cycles. `hits` counts reused module checks. A
  single body edit has a `function` name. For a batch, `functions` lists
  the edited names in sorted order, for example
  `["app.total","lib.Value"]`. Methods include the receiver, as in
  `app.Cell.score`. A generic function appears once under its source name,
  even when several concrete types need recompiling. `initializers` lists
  edited constants and thread-local globals separately in sorted order,
  for example `["app.total","lib.Base"]`. These fields are absent after
  a full rebuild or when the source is unchanged.
- `test` includes `tests` counts and details in `failures` when tests fail.
  A diagnostic can prevent test execution. `ir.hits` counts reused functions
  out of `ir.functions`, including library functions and intrinsics.
  `omitted`, when present, counts tests excluded by `--affected` after
  applying the name filter.
- `property_cases` counts generated or explicitly replayed cases attempted.
  `property_retries` counts automatic retries separately. Both omit zero
  and exclude shrink probes. For a failing typed property, read
  `failures[].prop.arguments` for named values as strings and `prop.replay`
  for the exact tape. When present, `prop.previous` reports `pass` or
  `fail` for the automatic retry.
- `regression_cases` counts saved cases attempted separately from generated
  cases and session retries. `captured` lists the saved paths. A failure's
  `prop.regression` identifies the saved case that failed. `prop.captured`
  identifies a case written during the test request.
- With `--fuzz`, `coverage` maps each executed property name to its
  distinct user-code edge count (`edges`), retained inputs (`corpus`)
  and mutation attempts (`mutations`). For `kern test`, these counters
  live at `tests[].prop.coverage`. They include function entries and
  exclude library code and shrink probes. They describe the observed
  paths of this run. They do not measure the percentage of code tested.
- Successful `build` responses include `output` and `objects` with `hits`
  and `units`. Optional `objects.llvm_hits` counts units whose LLVM text
  Kern reused. An absent count means zero. An object hit can also occur
  after fresh emission produces identical bytes. `objects.planned_link`
  is true when Kern invoked the linker directly. `objects.link_plan_reused`
  is true when it also skipped the Clang probe by reusing a session plan.
  Kern still links the current objects on each such request.
  Only run the output after a successful response. A failed
  build leaves the previous executable in place.
- On macOS, `result.image_reused` means a native `run` or `test` launched
  an existing file after verifying it against the expected executable.
  A revert can require a fresh link and still match a previously launched
  file. `binary_reused` reports whether Kern skipped compilation and linking.
  Published builds always get independent files.

Watch and stdin sessions continue through ordinary diagnostics and failing
tests. A normal session shutdown exits 0 even after a failed cycle. With
`--once`, exit 0 means success, 1 means a test failed, 2 means a diagnostic
or usage error, and 3 means an internal or tool error.

## What gets reused

Save all the files for one change, then send one `check`, `test`, `run` or
`build` request. Kern can update several function and method bodies
in one file or across modules, including generic definitions. You can
edit `const` and `thread_local` initializers in the same request.
In watch mode, writes that land in separate polling windows can still
trigger separate requests.

The compiler parses the edited files and compares every byte outside
the bodies and initializer expressions against a clean snapshot. When
declarations match, it reuses their resolved types and rechecks just
the edits. Debug sessions
register all replacements before compiling their bodies, so a caller
and its callee see the same update regardless of file order. A failed
batch never installs a subset of those changes.

An inline closure is rebuilt with its enclosing function. If a function
grows, Kern can also rebuild later functions to refresh trap locations.
Those extra bodies count toward compilation work but do not select extra
tests. With `--affected`, a test reached from several edited functions
runs once. An unchanged request reruns the full filtered suite with
fresh interpreters.

Suppose `Cell[u32]` and `Cell[u64]` both use `score`. Editing the body of
`Cell.score` updates both versions. Tests calling either version can run
under `--affected`. An unrelated type with its own `score` method does
not pull in extra tests. Change a caller to use `Cell[u16]` later and
Kern compiles that version from the latest checked body. It drops any
specialization once the last caller stops using it.

For example, if `lib.Table` contains `lib.Base`, changing `Base` rebuilds
functions that read `Table`, even when the compiler already folded the
array. Each new interpreter run and native process starts with the updated
thread-local initial values. Each thread gets its own copy.

Changing a declared name or type, signature, type parameter, directive or
destructor takes the general module path. Moving a type declaration or
destructor can also require a fresh lowering.
Module checks account for imported interfaces and inferred types.
Policies, budgets and test directives still apply.
See the [multi-function](reports/dev.md#multi-function-edits),
[generic method](reports/dev.md#methods-and-generic-specializations) and
[initializer](reports/dev.md#constants-and-thread-locals) benchmarks.

Use `kern test` to compare debug and release across the interpreter and
native code. In the Go reference compiler, `--opt=release` on `dev` applies
to budgets and application runs and builds. Its dev tests use the debug interpreter.

Native debug builds can reuse checked bodies as specializations appear
and disappear. In larger applications, Kern groups functions by name
so editing a function usually leaves unrelated LLVM units intact.
The entry unit owns the line tables. Changes to source locations can
rebuild it too.

On Linux and macOS, hosted debug sessions can ask Clang for the
[linker command](reports/dev.md#native-debug-linking) while compiling
the objects and validating the cached C runtime. Kern requests a fresh
command for every build. Once all objects are ready, it runs the linker
directly. If Clang returns an unfamiliar command, the runtime needs
compiling from source at link time, or the direct link fails, Kern
uses the ordinary Clang driver. On Linux x86-64, Kern prefers LLD or
gold when available and retries with Clang's default linker on failure.

Release builds repeat the front end and optimization passes because
inlining can change callers. Both modes link on each build request.
The `ir` counters describe debug function reuse, while `objects`
counts LLVM compilation units that can contain many functions. Kern reuses
unchanged LLVM objects in a private temporary directory for the lifetime
of the session and removes it on orderly exit. It links beside the chosen
output and replaces the executable only on success.
