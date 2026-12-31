# Self-hosted compiler correctness review

The [compiler review](../../selfhost/PLAN.md#full-compiler-review-after-implementation)
covers the native compiler and the development tools shipped in its kit.
The [Go compiler](../decisions/ADR-013-self-hosting.md) remains the reference
implementation. See the [paired compiler study](selfhost-benchmarks.md)
for edit, build and application timings.

This review followed source programs through parsing, module loading, name
resolution, type and ownership checks, specialization, IR validation, LLVM
emission and execution. It also checked the Go seed against the same examples.
The most useful counterexample was a write through `Vec.get`. Both compilers
accepted it. Agreement alone would have missed the bug.

## Native release candidate assessment

Revision `f22314ef3fa1e145279915a0c347e0b19aa5ec27` passed the native kit
checks on macOS arm64 and Linux x86-64. The [release rehearsal](../releasing.md#local-native-release-rehearsal)
used `v0.0.0-local.1` and a verified seed from `9520200`. Each host rebuilt
the compiler without Go, relocated the kit, reproduced the archive byte
for byte and recovered from an invalid update. The checksums below identify
the two local archives. No release tag was created.

| Platform | Archive SHA-256 |
| --- | --- |
| macOS arm64 | `3fc2e92f9b5b28dc5694a22ade8ecd9108a9316b79af7b02df2db538ba4fe6fe` |
| Linux x86-64 | `4b99d85f07f1fa039dab3f59d8287a08e23077ae36795f2475a2aac170918a89` |

**Everyday development.** In a copy of the bundled stack project,
seven successive versions changed the caller, a generic identity function's
input and a method in the imported module. A persistent `kern dev` session,
the interpreter, builds sharing a cache and builds with fresh cache
directories all produced the expected series `12, 54, 88, 44, 44, 49, 12`.
The cached and clean builds covered debug and release. In a second session
we broke and repaired `Stack.Len`, then broke and repaired the product
assertion. Across six requests, `--affected` and fresh full interpreter
runs identified the same failures, including both returns to green.

**Applications.** The installed compilers built all six programs in the
[README](../../README.md). The five demos matched their expected output.
The search tool passed 12 tests and its CLI checks. The AWK executable
built with its project's stack setting matched all 556 recorded cases on
macOS and all 529 portable cases on Linux. The other 27 depend on macOS
command output.

**Other targets.** The [cross-host test](../../scripts/selfhost-cross-test.sh)
used Rosetta for macOS x86-64 and QEMU user mode for Linux arm64. Each
reproduced LLVM and compiler binaries, passed the C callback and ran all
132 compiler tests with zero live allocations. These checks cover emulation.
The two native archives above are the only packaged hosts in this rehearsal.

**Regression suite.** We split the Go test harness across processes on
each host. The self-hosting groups used the development compiler built
from the same sources. The CLI cost-gate property test used the installed
kit. All 35 packages with tests passed. The two opt-in sanitizer tests
passed separately with `KERN_SANITIZE=1`. Three Linux-only tests covering
linker fallback and unavailable stack space skipped on macOS and passed
on Linux. The [reproduction commands](#reproduce) run the same groups
without splitting them.

**Scope.** The kits are ready for native release-candidate testing.
Keep driver-specific cost baselines because [bounds proofs can differ](#capability-callbacks-and-diagnostic-replay).
Linux Chrome could not start its sandbox. Node and Wasmtime ran on both
hosts, and Mac Chrome ran both sets of Wasm64 modules. Mac Chrome and
Firefox checked both graphics builds. Linux browser execution, Safari
and physical iOS remain unqualified for this revision.

## Testing the installed compiler without Go

The [fixture runner](../../tools/kern-fixtures/main.kern) is written in
Kern. The [script](../../scripts/selfhost-fixtures.sh) builds it with the
compiler under test. Run it from a checkout with `KERN_FRONT` pointing
to an unpacked kit.

```sh
KERN_JOBS=6 scripts/selfhost-fixtures.sh --qemu --tsan
```

On macOS arm64 and Linux x86-64 each kit passed all 686 fixtures in the
nine test directories with Go blocked. Each run covered 1,346 program
executions, 66 QEMU boots, 29 ThreadSanitizer runs, 654 source checks,
18 in-memory repairs and 656 rejected IR emissions. The runner checked
that rejected programs left stdout empty and named the expected error.
The deliberate race produced the expected report. The other 28
instrumented programs ran cleanly. These counts exclude examples and
the separate browser and Wasm engine suites.

Two gaps showed up outside the checkout. At `cbadebc` the installed
`emit-llvm` looked for the prelude in the working directory while
`check` found it in the kit. The [relocation test](../../scripts/selfhost-package-test.sh)
now runs the inspection commands with an empty local `std` directory
and verifies that an explicit override takes precedence. The other
gap was [console emulation](#freestanding-images).

On each host, stages 2 and 3 produced the same compiler binary, 132
native compiler tests finished with zero live allocations, and all
267 top-level self-hosting groups in `./tests` passed without skips.
The release coverage check also compiled all 183 single-file runtime
fixtures with Clang. The separate Go reference suite ran 242 fixtures
under AddressSanitizer and UndefinedBehaviorSanitizer on each host.

## Selecting tests by name

At `9520200`, `--run='(?i)test_σ$'` selected neither `test_Σ` nor
`test_ς`. The command succeeded with an empty selection. The old filter
translated patterns into byte expressions and folded ASCII letters only.
The [matcher](../../selfhost/resolve/filter.kern) now consumes complete
code points and visits each instruction at most once per input position.
This also bounds work for expressions with empty loops such as `(a?)*`.

The [comparison tests](../../tests/selfhost_filter_test.go) check CLI
selection and error codes, then compare a seeded set of expressions with
Go's `regexp` package. On macOS arm64 and Linux x86-64, 68,892 patterns
agreed on acceptance and on membership for 20 names. These include invalid
patterns, nested repeats, script and category names, and flag changes before
a quantifier. Large expressions can still hit different resource limits.

## Comparing test engines by default

At `ee8bb99` the Kern-built driver ran ordinary tests in native debug
and release. Both could pass despite an interpreter disagreement. The
[runner](../../selfhost/resolve/suite.kern) now compares both engines at
both optimization levels, including the final input after shrinking a
property failure. The [matrix tests](../../tests/selfhost_matrix_test.go)
change a single byte after the 64 KiB report limit on the third run.
They also exercise shorter and longer output while both pipes are busy.

That change exposed a second defect. A one-second interpreted test
printed a line and started a shell that waited two seconds before writing
a file. The old supervisor lost the line and allowed the shell to finish.
The [interpreter supervisor](../../selfhost/resolve/trial_io.kern) now
keeps partial output and ends the test process group on timeout. The
[regression](../../tests/selfhost_json_test.go) checks the line in both
engines and verifies the file never appears.

To repeat the comparison with a rebuilt compiler and Clang on PATH, run

```sh
dist/bootstrap/kern-self test --jobs=4 selfhost/main.kern
```

On macOS arm64 and Linux x86-64 all 130 compiler tests passed in each
configuration. With Clang removed from PATH the default reports a
skipped native engine. An explicit native request fails. The supervisors
compare overflow bytes directly using a temporary file. This bounds
memory but uses disk space proportional to the first run's excess output.

## Native trap locations through library calls

At `1b051d9`, the [hosted runner](../../scripts/selfhost-fixtures.sh)
found 42 failures on each host. Ten came from running multi-file projects
outside their import root. The runner now copies the project into a private
directory. In the other 32, native code blamed a standard library helper
while the interpreter identified the user's call. For example,
[`small.get(id)`](../../tests/trap/arena_foreign_bounds.kern) raised a
bounds trap inside the arena implementation.

The native emitter now passes a pointer to the source location through
nested library calls. A function value keeps its original calling convention.
For callback signatures that include a library target, generated code checks
which function the caller selected and forwards the location to the library.
User callbacks report their own failing instruction. A library callback
entered without a Kern call site, such as a new worker, uses the library
declaration as a fallback. This change leaves the C and Wasm interfaces intact.

The [regression tests](../../tests/selfhost_trap_sites_test.go) check the
exact source expression for a direct call, an indirect call and a user
callback with the same signature. They cover both engines in debug and
release and a native debug build split into cached objects.

On macOS arm64 and Linux x86-64, each unpacked test kit passed 338 hosted
fixtures across 1,278 executions with Go blocked. The runner skipped the
deliberate race. In separate runs, ThreadSanitizer detected that race on
both hosts and the atomic counter produced its expected output without
a race report. A deliberately incorrect output file failed on both hosts.

Each host passed 252 top-level self-hosting tests, including 66 QEMU boot
cases. Stages 2 and 3 produced identical binaries on each host, and the
127 native compiler tests finished with zero live allocations. Both
relocated kits reproduced their archives byte for byte and passed the
failed-update recovery test. The version label `v0.0.0-rc.1` was local
to the packaging tests.

## Enforcing declared budgets

At `286a92f`, `show-copies` counted two named bindings in a match on a
`Result[Pair, Pair]`. The self-hosted checker accepted a limit of zero.
Its separate counter missed both bindings. Bounds budget messages also
omitted the hints shown by `show-bounds-checks`.

The [regression](../../tests/selfhost_budget_test.go) sets the copy limit
to one so the error must point to the second binding. It checks the
allocation and bounds budgets in the same program. In debug and release,
`check` and `build` now agree with all three inspection reports and with
the Go reference on the messages and related spans. A separate case with
11 bounds checks verifies that the message stops after ten hints while
the related spans still cover every other check.

On macOS arm64 and Linux x86-64 a two-file program exercised the disk
cache. With a copy limit of two the program printed 42. Lowering the
limit to one failed both checks and builds twice in succession. The
previous executable still printed 42. Restoring the original limit
allowed both commands to succeed again in debug and release.

## Recovering from unfinished calls

At `768216f`, a missing argument hid mistakes in arguments already present.
For example, given `union Pair { Both(u8, u8) }`, the call `Both(false)`
requires a second field and a correction to the first. The checker now
reports both. It also avoids using the incomplete constructor as a value
when checking the enclosing return type. A complete `Err(false)` in a
function returning `bool` is different. The checker knows the union is
`Result` even though it cannot infer its success type.

The [call matrix](../../tests/selfhost_recovery_test.go) combines 14
callees, 13 argument lists and three contexts. In a Linux replay of the
546 individual functions, agreement with Go on status, ordered diagnostic
codes and byte ranges rose from 290 to 546. All acceptance decisions
already agreed. The regression test groups functions by callee and checks
both debug and release. Separate examples assert the expected errors
independently of either compiler.

The [editor test](../../tests/selfhost_lsp_signature_test.go) checks that
`first(42u16)` can offer the missing second parameter as `u16`. A separate
repair test applies an `own` insertion and a numeric literal correction
together. Parameter diagnostics survive unrelated type errors, while
ownership analysis of expressions still requires a typed body.

An exploratory Linux replay also checked 1,094 source strings extracted
from Go tests. The two compilers agreed on every acceptance decision.
Codes and spans matched on 1,065 inputs. The other 29 include diagnostic
ordering, missing imports in partial examples and differences in how many
follow-on errors each compiler reports. These strings include fragments
of larger projects and do not establish whole-project parity.

### Capability callbacks and diagnostic replay

The Go checker counted a function's hidden provider among its generic
parameters. Passing that function as a callback could produce two errors,
one asking for type arguments that could never fix the call. Kern could
omit the capability diagnostic entirely. Both now report one
`TYPE_MISMATCH` at the function value. [Seven cases](../../tests/selfhost_recovery_test.go)
cover local and imported functions, explicit specialization and a static
method.

Replaying the same 1,094 inputs on Linux after this change gave 1,066
exact matches on status, diagnostic codes and spans. All acceptance
decisions still matched on those inputs. Of the 28 differences, 11
involved missing modules and 14 involved unresolved names in isolated
snippets. The other three were the order of invalid budget items, an
additional invalid atomic ordering found during error recovery, and
the bounds proof in the [rank example](../../compiler/analysis/budget_test.go).

Changing the rank budget from zero to **one** exposes an acceptance
difference outside that sample. With the function retained in the program,
Go counts two bounds checks and rejects it. Kern proves the last-element
access after the empty-slice test and accepts it. On both hosts the Kern
LLVM contained one runtime bounds branch in debug and release. For an
empty slice and four searches of `[1, 3, 5]`, the executables returned
the expected insertion positions 0, 0, 1, 2 and 3. A project with a tight
budget can therefore pass in Kern and still fail in the shipping Go CLI.

The [last-element regression](../../tests/selfhost_bounds_terms_test.go)
checks why the stronger proof is valid. On an empty slice, checked
`len(xs) - 1usize` traps on subtraction before the index is used.
Wrapping subtraction and indexing with the length of a different slice
both retain the bounds check. The test checks the report and the precise
trap location in both engines at both optimization levels.

## Compiler review after Wasm32 support

The review started at `b535eb5`. Severity here reflects the consequence
of each finding. The two IR cases were reproduced with constructed
instructions. They do not establish that a source program could emit
those invalid instructions.

| Priority | Finding | Regression |
| --- | --- | --- |
| High | The validator accepted an endian store through an immutable byte sequence. | [Both store orders](../../selfhost/ir/validate_storage_test.kern) reject literals and nested views of constant tables. A mutable thread-local table remains writable. |
| High | After output specialization, a join could lose track of an owned field initialized by one predecessor. Overwriting the field would skip its destructor. | [Both branch orders](../../selfhost/ir/validate_storage_test.kern) fail validation until the output pass specializes the join. |
| Medium | Inference lost the receiver type in a generic interface method bound such as `Source[Self, K]`. | [Static and instance calls](../../tests/selfhost_interface_self_test.go) return 70009 and 70007 respectively. Invalid caller bounds fail at the call site. |
| Medium | Both drivers checked edited source using the host word size. Editor caches could also reuse results for a different target. | [Edit previews and live diagnostics](../../tests/selfhost_wasm_editor_test.go) reject `4294967296usize` on Wasm32 and accept it on Wasm64. [Go editor tests](../../compiler/lsp/cache_test.go) exercise cache hits, fallback, hover and navigation. |
| Medium | The native development session rejected a Wasm manifest before checking the library, and the cost gate rejected the same target. | [Session checks](../../tests/selfhost_dev_wasm_library_test.go) follow a changed helper from an unchanged export. The [gate](../../tests/selfhost_wasm_editor_test.go) checks the selected word size. |
| Low | An identity trap test skipped in release reappeared as a previous failure. | [Affected test selection](../../tests/selfhost_affected_skip_test.go) distinguishes a skipped test from a real failure on both engines. |

On macOS arm64 and Linux x86-64, the parser comparison covered 1,063
files. The hosted JSON comparison covered 685 fixtures per mode. In
debug, 520 passed and 165 were rejected. In release, 521 passed and 164
were rejected. The comparison checks the accepted file lists and the
ordered diagnostics, including spans and fixes, excluding message text.

Both hosts passed all 239 top-level self-hosting tests in the review
snapshot, including 649 IR subtests and 66 QEMU boots per host. Each
host also passed 480 differential comparisons using seeds 1501 through
1548 at both `-O0` and `-O2`.

Each host reproduced the compiler from a previously verified Kern seed
and from the pinned Go bootstrap. The resulting executables matched on
the same host. All 126 compiler tests ran natively and in the interpreter
in debug and release. AddressSanitizer covered the condition-variable
handoff and ThreadSanitizer covered message passing. Both programs
reported zero live allocations at exit.

The private release rehearsal used the shipping Go driver at `d0ef0ab`.
Linux built reproducible binaries for all four release targets. The
unpacked Linux x86-64 and macOS arm64 archives created a project, ran
its tests, printed 42 through both execution paths and diagnosed the
Wasm32 edit. Linux arm64 and macOS x86-64 binaries were cross-built only.
This rehearsal did not publish a tag or replace the release driver.

## Wasm32 object sizes

The [width regressions](../../tests/selfhost_wasm_library_test.go) cover
two distinct limits. A generic record containing 2³⁰ elements of type
`u32` takes 4 GiB. A reachable use of that layout must fail with
`WASM_ABI`, even when the compiler folds a query such as `needs_drop`.
An unused helper containing the same query must leave the library buildable.

A 4,294,967,295-byte array has a representable length but cannot fit on
the Wasm32 stack. On Linux, Clang 18 at `-O2` removed the local array
before checking the frame size. The exported function wrote 42 to one
index, then read another. The generated code returned zero even when
the indices matched. Debug compilation rejected the same frame.
The self-hosted emitter now rejects stack slots larger than 2,147,483,647
bytes before invoking LLVM. The test checks for `WASM_TOOLCHAIN` in both
modes and verifies that a failed build preserves the previous module.

The Nightline example exposed a separate failure. LLVM expanded a large
zero-initialized record element by element and crashed on Linux. Kern
now clears the destination in memory for large whole-record stores.
The [emission tests](../../selfhost/ir/llvm_wasm_test.kern) also check
that the zero value stays available when another instruction needs it.

## Ownership reports

The [ownership tests](../../tests/selfhost_explain_test.go) compare all
fields returned by `explain-ownership` on 183 run, 115 trap and 28 concurrency
fixtures plus 31 example entry files. Each file is checked in its own
directory so local imports resolve. The tests also check declarations and
byte ranges against the source.
The Go reference used to assign an inner variable's drop to a shadowed
outer variable. The Kern report could miss the assignment that destroyed
a previous value. Both reports now use declaration identity and prefer the
first explicit drop or replacement in source order over an implicit cleanup.
The [hover test](../../compiler/lsp/features_test.go) checks that the editor
distinguishes a replacement from a nested drop after an early return.

The concurrency corpus exposed a lowering failure on an accepted
`unsafe assert Send` declaration. Marker assertions are checked when the
compiler reads type signatures and produce no executable instructions.
The [IR tests](../../tests/selfhost_ir_test.go) compile the marker fixture
without running it and check both accepting and rejecting conditional
`Send` and `Share` examples through IR and LLVM emission.

Four examples exposed problems that the smaller fixtures missed. On
macOS arm64 and Linux x86-64, each printed its expected output in both
debug and release builds.

| Example | What changed |
| --- | --- |
| `ksum` | The Go compiler now uses the resolved slice permission. Slicing an array passed by value creates a view even though the parameter occupies a local slot. |
| `kdb` | Kern records the consume in `match move` when a generic specialization uses a Copy type and needs only a load. |
| `ksearch` | A scoped worker can share a mutex with a parent that locks it. The guard gives exclusive access to the protected value. Borrowing that value across unlock still fails. |
| `ksim` | Kern defers record references in callback signatures until the containing layout is complete. The simulator can store a table of handlers that take the simulator's state. |

The [native comparisons](../../tests/selfhost_diff_test.go) check the
counter after a scoped join and call through a table whose record also
has a callback returning that record. Both programs must print `42`.
The [validator tests](../../selfhost/ir/validate_test.kern) reject
out-of-range references and cycles between callback signatures.

## Defaults after generic specialization

Both compilers used to accept `take(x)` when the type of `x` had no
default. A later build could fail with an internal error. The checker now
points to the call and suggests `replace` for types such as `Box[u8]`.
The [execution tests](../../tests/selfhost_take_test.go) verify what
remains in the slot after a successful generic `take`. An `Option[u8]`
holds `Some(0)`, an `Option[func()]` holds `None`, and a vector is empty.

The related case `zero[T]()` can fail even with a `T: Copy` constraint.
A callback can be copied, but all-zero bits cannot initialize it. The
[Go reference](../../cmd/kern/take_test.go) and Kern now check the concrete
type after substitution. The [Kern IR validator](../../selfhost/ir/constants.kern)
also checks inline fields, array elements and every union variant. A raw
pointer to a record containing a callback can still be zeroed because
the pointer stores no part of the record.

Changing only a caller can invalidate an unchanged generic body. The
regressions change a valid type argument to an invalid one and back again
in a single `kern dev` session and with the on-disk check cache. When a
generic body may require a default, Kern conservatively rechecks the
specializations after edits. This can add work to an incremental check.

## Deep copies of library owners

Both checkers accepted `copy` on a mutex. Kern failed during lowering,
and the Go backend could reach its unsupported intrinsic or load a
library record's backing pointers as a plain value. Both compilers now
diagnose unsupported copies at the user expression before emitting IR.
The check follows user fields, variants and array elements. For
`Vec.clone`, `Box.clone` and `Vec.resize` the diagnostic points to the
method call even when the element becomes concrete only after specialization.

The [native regressions](../../tests/selfhost_take_test.go) change a
generic caller between a vector of shared mutexes and a vector of
mutexes in the same development session. The [Go checks](../../cmd/kern/take_test.go)
also exercise cached requests. In the execution test, one shared handle
writes 42 through a lock and the other reads it after the writer drops.
Copying a recursive tree with a boxed 5 leaves the original at 5 when
the copy changes to 6. Both execution engines must print `4256`.

For a timing check, a single file contained 200 functions returning
their argument plus a literal. Each request changed one literal in
`main` and sent `check` to the same native `dev --stdio` process.
After five warmups, the median of 30 requests in milliseconds was

| Program | macOS arm64 before / after | Linux x86-64 before / after |
| --- | ---: | ---: |
| Ordinary integer local | 0.62 / 0.57 | 0.79 / 0.78 |
| Generic `copy` of a box | 0.58 / 1.16 | 0.78 / 1.72 |

At `7278da9`, the second program rechecked specializations even when
only an unrelated literal changed. The live checker now reuses the last
successful specialization check for edits confined to numeric values in
function bodies. It compares the syntax and the bytes around each number.
Changing a suffix, an array length, an initializer or a call still requires
a full check in this program.

We repeated the experiment for five rounds, alternating which compiler ran
first. Each cell shows the median of the five per-round medians in milliseconds.
Timing starts after the file write and includes the request and response over
stdio. These numbers describe one small project.

| Program | macOS arm64 at `7278da9` / now | Linux x86-64 at `7278da9` / now |
| --- | ---: | ---: |
| Ordinary integer local | 0.55 / 0.55 | 0.79 / 0.77 |
| Generic `copy` of a box | 1.14 / 0.57 | 1.37 / 0.79 |

The [cross-module regression](../../tests/selfhost_dev_instances_test.go)
compares each edit with a fresh compiler. It checks an out-of-range integer,
a change from a box to a mutex, a second edit while each error is outstanding,
and the output after repair.

## Interpreted execution

On macOS arm64 and Linux x86-64, the [Kern interpreter](../../selfhost/ir/interpret.kern)
matched the Go interpreter's exit status, stdout and stderr for every
eligible single-file hosted fixture in `tests/run` and `tests/trap`.

| Mode | Matches on each host | Excluded |
| --- | ---: | --- |
| Debug | 298 of 298 | None |
| Release | 269 of 269 | 29 fixtures requiring debug test hooks |

These counts cover interpreted execution. For example, the [inline assembly
fixture](../../tests/run/asm_nop.kern) prints a line when compiled natively.
Both interpreters report an `explicit` trap at the assembly instruction.
The tests also check that a branch can skip that instruction, earlier
output is preserved and a custom handler sees the trap.

The [regression tests](../../tests/selfhost_interpreter_test.go) pin the
183 run and 115 trap fixtures, 17 freestanding examples and 48 generated
arithmetic programs. They use the suite's build modes for each fixture.
The identity trap, for example, is a debug check. The tests compare exit
status and both output streams, including trap locations. The compiler
runs with an empty `PATH` except for process fixtures that need a private
directory of command links.

The Kern-built [development session](../dev.md) also ran 269 single-file
fixtures in debug and 263 in release on each host. For each configuration
we compared a first and a cached `run {"engine":"interp"}` with standalone
`run --engine=interp`. All 1,064 responses per host matched the exit status
and the first 64 KiB of each output stream. The worker had access to the
guest command links above. We excluded 29 fixtures requiring test hooks
and omitted the identity check and five debug-only allocator checks in
release. This comparison checks consistency between the two entry points.
They share the same interpreter.

The [session regression](../../tests/selfhost_dev_test.go) also interleaves
tests and application runs, checks a trap against a normal exit of 134,
recovers from a timeout and switches between interpretation and native
builds. The [relocated kit test](../../scripts/selfhost-package-test.sh)
repeats a check, run, test and cached run with only the kit on `PATH`.

On the same hosts, the Kern interpreter also matched recorded stdout
and exited successfully for all 26 top-level example programs with an
output fixture, in both debug and release. Two of them exposed gaps.

- [gate](../../examples/gate/gate.kern) only calls `getpid` on a branch
  the demonstration skips. Preflight used to reject the whole program.
  Both interpreters now trap at an executed foreign call. The tests
  compare prior output and the exact trap location for direct calls,
  function values and both forms of worker spawn.
- [klisp](../../examples/klisp/klisp.kern) evaluates a deliberately deep
  expression. The interpreter used to exhaust its default 8 MiB stack
  before Lisp could report its own recursion error. Each call had stored
  an address for every instruction, including branches. The [frame
  layout](../../selfhost/ir/interpret_memory.kern) now stores fixed offsets
  once per function. Recursive calls keep independent local values and
  aliases. A [budget test](../../selfhost/ir/interpret_test.kern) checks
  that two frames fit exactly, a third is refused and returning restores
  the caller's aliases and stack budget.

The [handler tests](../../tests/selfhost_handler_test.go) caught a panic in
the Go interpreter when a program restored the default handler and then
trapped. Both interpreters now restore the default diagnostic. A separate
worker test checks the handler's thread-local storage, thread ID, filename
and source span. The [backtrace tests](../../tests/selfhost_backtrace_test.go)
check source names for generic methods, nested closures, imported code
and destructors against explicit expectations. Deep recursion keeps the
64 most recent source frames and sets the truncation flag.

Separate checks pin integer-to-float rounding just past a midpoint,
signed zero in SIMD reductions, NaN comparisons and the source line of
failed conversions. The [floating-point implementation](../../selfhost/ir/interpret_float.kern)
also has bit-level round-trip tests for negative zero, subnormal values
and NaN payloads. The array copy test repeatedly clones nested arrays of
boxes, mutates one copy and checks the original and its siblings.

The [mapping tests](../../tests/run/mem_map_shared.kern) check visibility
between shared mappings and ordinary file reads before sync. Other cases
cover page alignment and reuse, permissions, empty files, and access after
closing a file. The interpreter regression also reads a single byte from
a socket into an eight-byte mapping. A second worker changes the last
byte through a separate mapping before sending. The test checks that both
writes reach a read-only mapping and the file on disk.

The [synchronization tests](../../tests/run/sync_basics.kern) cover one
guest thread. They exercise timed waits, lock guards, channels, and
release on early return. [Atomic tests](../../tests/run/atomic_widths.kern)
check wrapping integer updates and compare-exchange results. A guard
can remain in scope after another shared owner unlocks the mutex. Both
wait operations must trap before parking in that case. Additional cases
check that the interpreter rejects a new mutex after the old one is
dropped and that the last shared owner destroys a nested value exactly once.

Each [signal test](../../tests/run/signal_basics.kern) uses a separate
process to isolate signal dispositions. The tests check delivery order,
coalescing, timeouts, restoration and child process behavior. They also
check that a guest worker can [wake a blocked poller](../../tests/concurrency/signal_poller_wakes.kern)
and a blocked `Signals.wait`. The interpreter exposes the runtime's signal
pipe to the poller while keeping it out of the table of guest-owned files.

The [process tests](../../tests/signal_test.go) cover a race in the Go
interpreter. Two subscriptions could deliver one `User2` to a waiter and
then terminate the program after the catch closed. The interpreter now
handles each external delivery on one channel and records a self-raise
under the current disposition. The regression checks that closing a catch
discards pending signals and that resetting an ignored signal cannot
revive an earlier raise.

The [worker tests](../../tests/selfhost_interpreter_test.go) also compare
29 programs from [tests/concurrency](../../tests/concurrency) against
their expected output in both modes. They cover scoped handles that move
between workers, detached result destruction, shared counters, timed
waits, channels, file locks, sockets and two memory-ordering tests.
A separate trap case checks
that reusing a worker slot preserves distinct thread IDs. The
[process output fixture](../../tests/run/std_process_output.kern) makes
a child write 1 MiB to stderr before reading 1 MiB from its parent.
A blocking write on the scheduler thread would deadlock that test.
These worker fixtures exercise the default round-robin scheduler.
They do not establish race freedom or explore all possible interleavings.

The [seeded tests](../../tests/selfhost_schedule_test.go) compare the
Kern and Go interpreters on a lost update, opposing mutex acquisition
orders and an atomic counter trace. They check each test's status,
stdout, trap location, first failing seed and deadlock classification
in debug and release. A separate case verifies that a timed condition
wait reacquires its lock without sleeping for the requested duration.

Interpreted trials reuse the supervisor's compiled program. The
[IR round-trip test](../../selfhost/ir/trial_test.kern) checks the full
width of integer literals and rejects each truncated prefix of a sample
program, trailing data, an invalid entry point and mismatched source
and build tags. The suite sends a program with a 128 KiB literal through
the pipe and checks that guest stdin starts at EOF in both modes. A trial
that changes the test source must stop the next seed before it runs.
See [schedule replay](../../selfhost/PLAN.md#interpreted-tests-and-schedule-replay)
for the limits of reproducibility.

The [virtual clock tests](../../tests/selfhost_clock_test.go) give a guest
worker a 30-second sleep and the supervisor a three-second deadline. A
second thread advances the same clock by three nanoseconds. After the
join, both clocks must report the exact sum plus the initial offset.
Each property input and schedule replay starts from the original time.
Advancing past the largest unsigned 64-bit value traps with overflow.
A guest polling a frozen clock still reaches its real timeout.

The [native runtime](../../runtime/hosted/src/rt_sync.c) used a mutex address
to identify the lock bound to a condition variable. On both hosts, dropping
the lock and allocating another at the same address let a second timed wait
return normally. The runtime now assigns an identity on the first wait
under the lock. The [regression test](../../runtime/hosted/mutex_test.go)
reinitializes the same storage to exercise reuse independently of the
allocator. In debug and release, the Go and Kern interpreters and both
native builds now report the same explicit trap at the second wait.

The stream tests check binary stdin and stdout, separate stderr, and
descriptor ownership. They cross-read gzip streams between interpreted
[`kzip`](../../examples/kzip/kzip.kern) and Go's `compress/gzip` in both
directions. Networking tests use loopback and Unix sockets, including
descriptor passing and a [poller with 100 sockets](../../tests/run/net_poller_many.kern).

The [heap tests](../../selfhost/ir/interpret_test.kern) exercise alignment,
adjacent blocks, zero-size allocations, and reclamation of split ranges.
The [fallible vector tests](../../tests/run/vec_try_oom.kern) also check
that failed growth preserves the old contents and drops a moved argument
exactly once.

```sh
KERN_FRONT="$PWD/dist/bootstrap/kern-self" go test -count=1 ./tests -run '^TestSelfhost(Interpreter|Schedules)'
```

## Freestanding images

The [console fixture](../../tests/freestanding/mmio.kern) booted under
QEMU but trapped in the Kern interpreter on both hosts. The interpreter
treated a write to the PL011 data register as a store outside a live
allocation. The fix forwards the low byte of volatile integer stores
to the emulated console in freestanding mode. The [interpreter tests](../../tests/selfhost_interpreter_test.go)
cover byte and word stores, a neighboring address, an ordinary store,
a volatile load and hosted execution.

The [boot tests](../../tests/selfhost_freestanding_test.go) compare the
whole console transcript and halt status. Both macOS arm64 and Linux
x86-64 passed 66 boots each. The 17 ARM64 programs and 16 x86-64 programs
ran under QEMU in debug and release. Only ARM64 uses the MMIO fixture.
A custom board also booted on each host. Physical boards were not tested.

The first Rule 6.8 comparison missed three implicit drops. Reusing the
cleanup graph and locating each drop at its binding brought all nine
messages and byte spans in the mixed clock, I/O and handle case into
agreement. A wider Linux comparison checked 323 individual files from
`tests/run`, `tests/trap`, `tests/positive` and `tests/freestanding`,
excluding test files, with `check --env=freestanding`. In the first run,
322 accept/reject decisions agreed. Only 239 files matched on every
code, span and message. Differences include intrinsic names and additional
cleanup diagnostics. The remaining acceptance mismatch was
`tests/positive/expanding_generic.kern`, which reached the layout depth
guard while checking a recursive generic behind a box.

The [recursive layout fix](../../tests/selfhost_recursive_layout_test.go)
shares storage only when the parameter passes through a box or vector
to another node of the same record, possibly through `Option`. It keeps
the concrete types for generic function calls. A test reads both nodes
and adds the sizes of two different type arguments. A type-dependent
field or custom destructor still prevents this shortcut.

The recursive layout fix brought all 323 accept/reject decisions into
agreement. Only 240 debug and 239 release files matched on every diagnostic.
The follow-up exposed mistakes in **both** compilers.

- Go missed the implicit close of an owned `io.File`. It also missed a
  second owner when two functions shared the same generated drop code.
  [Recording cleanup dependencies](../../compiler/backend/llvm/types.go)
  now associates nested runtime calls and library destructors with each
  use. The [ownership regression](../../compiler/analysis/hosted_test.go)
  includes a borrowed file that must stay open.
- Go's release inliner copied a generated unlock to another function.
  It then reported the unlock against the caller's declaration. The
  [driver](../../cmd/kern/hosted.go) now checks original bodies before
  inlining, with the requested optimization level for resolution.
- Kern now uses the binding name for an implicit drop in a match arm,
  the call for an explicit `drop` and the function for a generated unlock.
  It reports source method names and combines entries from specializations.
  The immediate mutex guard projection uses the data pointer returned by
  `kern_mutex_lock`. A later projection still reads the guard.

The repeat comparison used the rebuilt native compiler and the Go reference
on macOS arm64 and Linux x86-64. Each host checked the same 323 files for
each combination of ARM64 and x86-64 freestanding targets and debug and
release modes. **All 2,584 comparisons matched** on exit status and the
ordered list of codes, byte ranges and messages. Each combination rejected
94 files with 1,333 Rule 6.8 diagnostics. This covers the JSON output of
`check` for the single-file corpus. It does not cover all projects or
human-readable output.

With both `ld.lld` and `llvm-ar` hidden, Darwin's `ar rcs` returned success
and left a 96-byte archive with no ELF members. Disabling its Mach-O
indexing step preserves all five objects. The archive regression reads
each object and checks the machine and file type. On both hosts we also
linked each target's archive separately with `ld.lld` and booted it under
QEMU. A custom startup, board and script passed the stack probe on both
architectures. A 65,537-byte request trapped and 1 MiB produced 501.
Invalid board source left the previous image intact.

### Freestanding project commands

At `a3bba02`, `run`, `test` and several inspection commands reported
`PROJECT_INVALID` for valid freestanding manifests. The driver checked
whether a command allowed board options while parsing the manifest.
It now validates the manifest first and selects the execution engine
after applying command-line overrides. A hosted-only test request gets
`CLI_INVALID_FLAGS` even with an empty filter selection.

The [project regression](../../tests/selfhost_freestanding_test.go)
uses valid board paths with no files behind them. Both bare-metal
targets support inspection and interpreted execution in that project.
The test checks the halt record and exit status with an empty `PATH`.
An image build still needs the named files. Invalid heap sizes remain
manifest errors.

On macOS arm64 and Linux x86-64, both drivers matched on 72 combinations
of eight manifest variants and nine commands or flag selections. This
comparison checked exit status, diagnostic codes and test configurations.
Across the 18 freestanding source fixtures at both optimization levels,
all 36 runs also agreed on exit status and stderr. Successful and trapped
runs matched stdout exactly. For rejected inputs the comparison used
diagnostic codes, paths and spans.

## Source debugging in the native driver

The first implementation of `kern debug` lost all Kern line information
in 95 of 183 optimized single-file programs on Linux and 94 on macOS.
LLVM had inlined the program into the runtime entry thunk. Marking just
that call `noinline` fixed the corpus. A smaller program returning a
constant still lost its call entirely. An LLVM side-effect intrinsic at
the start of the optimized debug entry keeps a breakpoint there.

With the fix, each host passed 366 line-table checks across debug and
release builds of those programs, using a precompiled runtime without
debug symbols. Ordinary `emit-llvm` output for those same inputs was
byte-identical to `2b87e9c` on each host. The [regression test](../../tests/selfhost_debug_test.go)
reads linked DWARF, checks an imported function's parameter and a padded
record's field offsets, and requires both small optimized entries to survive.

In live macOS LLDB sessions, `lib.Plus` stopped at line 5, column 15 of
the imported file. The parameter and the second field of the record
both held 40, `kern-own` reported the line's binding as owned, and the
program printed 42. The optimized constant case stopped on
`return 7i32` and exited with status 7. Linux exercised the saved session
and debugger argument forwarding without an installed LLDB.

### Saved debug builds

At `62d4a4a` the native driver rejected `build --debug`. The saved build
now uses the same DWARF emitter as the interactive debugger. The
[linked-image tests](../../tests/selfhost_debug_test.go) read the result
after temporary files have been removed. On macOS they check that the
executable and dSYM have matching UUIDs after a release rebuild under
the same filename. An invalid bundle destination leaves the previous
executable in place.

On macOS arm64 a separate LLDB session stopped at line 13 of
[the sum example](../../examples/selfhost_ir/main.kern), reported
`n = 10` and continued to `sum = 50`. Linux x86-64 passed the ELF
symbol, source line and execution checks. Both hosts also booted
[debug images](../../tests/selfhost_freestanding_test.go) under QEMU
for ARM64 and x86-64 after confirming `fs.main` in the linked DWARF.

## Linux test outcomes under load

At `f90cac7`, three concurrent copies of the Go CLI's
`TestKernTestMixed` each failed all four repetitions on Ubuntu. One
response recorded a bounds trap after 7,143 ms. The repeat reported a
timeout at 10,000 ms. The kernel was piping core dumps to Apport, and
multiple crash reporters were running while the tests waited for exit.

The Go driver's native test children now request the same process-local
core dump setting as the self-hosted runner. All 12 repetitions passed.
A second run alongside the compiler suite passed all 12 again, taking
0.45 to 0.50 seconds per repetition. The deadline and host configuration
were unchanged.

The [Linux regression](../../compiler/testrun/observed_linux_test.go)
reads the setting inside the child and compares it with a direct run.
The [dispatch test](../../compiler/testrun/testrun_test.go) checks the
actual `SIGABRT`, the trap record, property input positions and rejection
of an incomplete input list.

## Ownership at binding boundaries

At `c8a0bd2`, adding parentheses to `match one()` could make Go reject
an arm that consumed the returned union's payload. It also treated
`match copy(x)` as a borrow. Resolution now recognizes these owned
subjects before assigning arm bindings or checking for a destructor.
An arm still borrows a field of a temporary record.

Both checkers also accepted `with x := make().item {}` for a move-only
field. This left the Go compiler with an internal error during the
build. Both now report `TYPE_MISMATCH` at the subject. A whole value
constant or payload-free variant can supply a fresh owner to the block.

The [binding regressions](../../tests/selfhost_projection_ownership_test.go)
verify the diagnostics and trace cleanup on early return, mutation and
normal exit. A separate 80-edit session on each host varied the subject
and added up to four pairs of parentheses. Incremental diagnostics matched
clean Kern checks, and the Go checker agreed on the diagnostic codes.

## Fields and elements of temporary owners

At `054cfb9`, both checkers accepted `x := make().item` for a move-only
field. The Go compiler produced an executable and the Kern compiler
reported an internal error. This was a high-severity ownership error.
The temporary still owns the field and will destroy it. The review
compiled the invalid cases without running them.

Both checkers now diagnose `OWN_PARTIAL_MOVE` before lowering. The
Kern checker also consumes the source of `(move rows)[i].n` before
checking `i`, even when `n` is copyable. The [diagnostic tests](../../tests/selfhost_projection_ownership_test.go)
exercise imported records, subslices, moved sources and owned receivers.

Discarding a field or element still evaluates the expression. The
[destructor trace](../../tests/run/temp_member_drop.kern) checks the
index runs once, the array drops in reverse order and an explicit copy
outlives the original. The interpreter and both compilers produced
the expected trace on macOS arm64 and Linux x86-64.

## Borrowed elements and subscript evaluation

At `989f71f`, the Kern checker accepted `v.as_view()[bump(v)]` even
when `bump` appended to the vector and could relocate its storage.
The view already exists when the index runs. Both compilers also
accepted moving a `Box` out of `boxes.as_view()[0usize]`, leaving the
vector responsible for the same box. These are high-severity ownership
errors. The review checked the invalid programs without running them.

The Kern checker now keeps the source borrowed through the index or
both slice bounds, including stores and constant aliases of thread-local
storage. Both checkers require a copyable value for an implicit read
through a borrowed field or element. The [projection tests](../../tests/selfhost_projection_ownership_test.go)
check diagnostic codes and source ranges, verify that rejected builds
leave no LLVM or executable, and compare incremental checks with clean ones.

A valid case also exposed a disagreement between the Go checker and
its IR validator. The validator rejected simultaneous edits to adjacent
literal slices. It now compares half-open ranges and distinguishes
fields at the same literal index. The [IR tests](../../compiler/ir/validate_state_test.go)
cover dynamic bounds, reversed ranges and overflow. In debug and release,
both compilers print `55033434667` for the positive case covering disjoint
edits, explicit copying and replacement.

On macOS arm64 and Linux x86-64, all 200 self-hosting test groups
passed, including 647 IR cases. Each host also passed 17 related
runtime fixtures under AddressSanitizer and UndefinedBehaviorSanitizer.
The native seed and the updated Go bootstrap produced identical final
compilers on each host. The relocated kits rebuilt and recovered from
a failed update without invoking Go.

## Copying shared atomic cells

At `fc4cf4d`, both native backends emitted ordinary loads for an explicit
`copy` of a borrowed atomic cell. This was a high-severity error because
another thread could store to the cell through a shared view. Sequential
output alone hid the problem.

The prelude now initializes each copy with a `seq_cst` load. The Kern IR
validator rejects ordinary reads of atomic cells and checks ownership
through enclosing layouts. The checker also lets a library method such as
`clone()` supply its own ordering. During development, calling it directly
made the checker look for the last argument of an empty list and trap.

The [snapshot regression](../../tests/selfhost_atomic_snapshot_test.go)
checks independent values in the interpreter and both native compilers.
It also inspects debug and release LLVM for atomic loads at four widths,
including cells nested in an array of records inside a union.
The [concurrency fixture](../../tests/concurrency/atomic_snapshot.kern)
checks monotonic observations and writes to the copy while a second thread
increments the original. A longer run with 50,000 increments and 50,000
copies passed ThreadSanitizer and AddressSanitizer in both modes on macOS
arm64 and Linux x86-64 with zero live allocations at exit.

## Front-end review of atomics and external declarations

The review reproduced these failures on `590186f`.

| Severity | Failure | Regression |
| --- | --- | --- |
| High | The Kern checker derived `Copy` for an atomic cell and allowed a read after transfer. The same error affected enclosing records, generic constraints and C parameters. | [Ownership tests](../../tests/selfhost_atomic_ownership_test.go) check implicit moves, borrowed cells, generic records imported from a second module and transfer by `own`. |
| High | Both front ends accepted ordinary field access to `Atomic.inner`. The Kern emitter failed IR validation on the resulting program. | The shared prelude declares the cell `nocopy`, which also makes its storage private. Reads, writes and struct literals now report `NAME_PRIVATE` at the source expression. |
| Medium | Unknown ABI strings silently selected the C convention. An empty string could lose the external declaration in Go. Only Kern rejected multiple C results. | [External declaration tests](../../tests/selfhost_ffi_test.go) check the quoted ABI span, an escaped spelling of C, and the full declaration span for multiple results. |

On macOS arm64 and Linux x86-64, 5,081 parser inputs included 4,032
mutations and covered all 20 diagnostic forms. A separate matrix covered
11 atomic element types and 12 valid and invalid uses in each mode.
All 264 checks on each host matched the expected acceptance or diagnostic
code. The two compilers agreed on byte ranges. Rejected builds in the
focused tests produced neither LLVM nor an executable.

Each native `dev --stdio --affected` session processed eight revisions
and 23 actions per mode. These included a move error, private storage
access, invalid ABI names and a repaired program with changed output.
Diagnostics matched fresh checks on both hosts, and the repaired
program printed the new value.

On Linux, three Go property tests timed out while running alongside the
native IR suite. All three passed separately with their original deadlines.
All 26 Go compiler and CLI packages passed with `go test -p 1 -count=1
-timeout=15m ./compiler/... ./cmd/kern/...`. The cause of the parallel
timeouts remains unconfirmed.

## Review of literals, ownership and declarations

These cases were reproduced on the development compiler at `bc81bfc`.
The severity reflects the effect on a user program. Each row has a focused
regression with an independent expectation.

| Severity | Reproducer and failure | Required result |
| --- | --- | --- |
| High | [Integer literals in floating contexts](../../tests/selfhost_numeric_literals_test.go) such as `var x: f32 = 42` became zero in Go lowering. The native compiler could round large integers twice. | Preserve the value in locals, arguments, constant arrays and thread-local storage. Round directly to the destination width, including one integer beyond an exact midpoint. Reject decimal tokens such as `1.25u8` at their full byte span. |
| High | [Projected assignment](../../tests/selfhost_projection_cleanup_test.go) with `xs[index(fail)?] = make()` reached IR validation with an unaccounted owner. | Evaluate the replacement first. Destroy it before the old element on propagation. Verify the exact success and failure traces for assignment, `replace` and `take`. |
| High | [Duplicate declarations](../../tests/selfhost_impl_scope_test.go) could silently replace a destructor within one block. An empty interface could be implemented twice. | Reject the second destructor in either the same or a different block. Check interface identity even with no methods. Reject foreign inherent methods while allowing interface implementations. |
| Medium | [An explicit drop](../../tests/selfhost_drop_target_test.go) could treat an initialized output parameter as a local. | Reject the drop, even after a return, while preserving legal moves and reinitialization. |

The numeric and cleanup tests check the interpreter and both native
compilers in debug and release builds. Run the focused checks with a
freshly rebuilt compiler.

```sh
KERN_FRONT="$PWD/dist/bootstrap/kern-self" go test -count=1 ./tests \
  -run '^TestSelfhost(IntegerFloatLiterals|FloatSuffix|ProjectionCleanup|DropTarget|ImplScope|DuplicateImpl)$'
```

## Review of parameterized interfaces

**High severity.** Both checkers could accept an implementation of
`A[u32]` where a caller required `A[u8]`. The check lost the interface
arguments. A valid call through `U: A[T]` could also leave the interface
parameter unresolved. These errors affect ordinary calls, static
functions, method conditions and capability providers.

The [resolver tests](../../compiler/resolve/interface_args_test.go) cover
nested arguments, forward declarations and method signatures. The
[cross-compiler tests](../../tests/selfhost_interface_args_test.go) require
the correct diagnostic and byte range even if the constrained function
has an empty body. Positive cases run through the interpreter and both
compilers. One program uses both `u8` and `u32` results and must preserve
the wide values `65537`, `70000` and `65539`.

The incremental test starts with a passing application and test, changes
only the implementation from `A[u16]` to `A[u32]`, then repairs the caller
and test separately. The application must print `70123` as soon as the
caller is fixed. Fixing the test must rerun it while preserving the
application binary. The development session uses a debug compiler to
check for live allocations at shutdown and exercises both build modes.

```sh
go test -count=1 ./compiler/resolve -run '^TestParameterizedBounds$'
KERN_FRONT="$PWD/dist/bootstrap/kern-self" go test -count=1 ./tests \
  -run '^TestSelfhostInterfaceArg(s|Errors)$'
env -u KERN_FRONT go test -count=1 ./tests -run '^TestSelfhostDevInterfaceArgs$'
```

## Explicit method calls and indexed callbacks

At `2838deb`, both compilers interpreted `b.read[Y](a)` as an array
subscript and rejected a valid interface call. The checker now resolves
the bracketed argument before choosing a method or an indexed call.
The [execution tests](../../tests/selfhost_explicit_methods_test.go)
use a field and method with the same name. They verify that a callback
index with a side effect runs once, an editable receiver still refers
to the original storage, and a moved receiver cannot be read again.

In a development session, changing just `width[u16]()` to `width[u32]()`
must select the one affected test even though the signature stays the
same. A change to the method body must select both specializations.
The [editor tests](../../tests/selfhost_lsp_signature_test.go) check the
two definitions and recover the specialized signature inside an
unfinished call.

```sh
env -u KERN_FRONT go test -count=1 ./tests \
  -run '^TestSelfhost(Dev|LSP)?ExplicitMethod'
```

## Qualified function values

At `4fd3742`, both compilers could call `map.with_bits[u64, u32](3u32)`
directly but rejected the same specialization saved in a variable.
The [regressions](../../tests/selfhost_qualified_values_test.go) pass the
factory through another function, insert a value and read back `70000`.
They also check two static callbacks with identical signatures whose
method type arguments produce different results.

The native compiler lowered direct `Box` and `Vec` construction to
special instructions. Taking the address of a constructor left no
callable function. The compiler now emits a function with the prelude
signature on demand. Its body uses the same operations as a direct call.
The tests cover all six `Box` constructors plus `Vec.new` and
`Vec.with_capacity`. An initializer writes a token before returning
an error. Its destructor must run exactly once before the error handler.
On Linux, the debug and release programs each reported seven allocations
and zero live bytes at exit under AddressSanitizer.

The checker validates dependent bounds when taking the callback. If
the owner has a missing type or the wrong arity, it reports the error
on that owner before trying to check the method. A development session
changes one callback's type argument, restores it and edits the imported
method body. Only the last edit must rerun both users.

```sh
env -u KERN_FRONT go test -count=1 ./tests \
  -run '^TestSelfhost((Dev)?QualifiedValue|LSPExplicitMethod)'
```

## Empty values in generated LLVM

**Medium severity.** At `2d2a9a0`, Linux AddressSanitizer reported a
zero-byte access in debug builds of `vec_remove_prefix`, `vec_try_size`
and `map_order_kept`. Clang instrumented loads and stores of empty
aggregate types. The same problem reproduced with `Box[Token].new`
when `Token` had a destructor and no fields.

The emitter now skips the empty payload transfers in these paths.
It still evaluates arguments, reserves capacity, tracks the element
count and calls destructors. The [regression](../../tests/selfhost_empty_values_test.go)
checks the LLVM before optimization and the order of moves, drops
and error handling during execution. The test also covers a unit error
payload returned by a failed initializer.

On Linux x86-64, the regression reported eight allocations and zero
live bytes at exit under AddressSanitizer in both debug and release.
All 16 additional vector, box, map and callback fixtures matched their
expected output at both levels. The 30 runs with normal shutdown
reported zero live bytes. Both `vec_try_size` runs intentionally exit
before cleanup and were checked for output and address errors only.

As a separate cross-host check, Linux x86-64 and macOS arm64 produced
identical path-trimmed LLVM for each of 182 single-file runtime programs
at each optimization level. Compared with `2d2a9a0`, 81 programs changed
at each level. The other 101 were byte-identical.

```sh
go test -count=1 ./tests -run '^TestSelfhostEmptyValues$'
scripts/selfhost-build.sh -o dist/bootstrap/empty-vector --sanitize=address tests/run/vec_remove_prefix.kern
KERN_ALLOC_REPORT=1 dist/bootstrap/empty-vector
```

## Slice constants and scoped cleanup

At `795e38b`, the Kern compiler accepted a literal string constant but
rejected a slice of the same string during lowering. It also discarded
the distinction between `view` and `edit` when checking the initializer.
The Go compiler accepted the slice, but its IR validator rejected a
`with` binding that left an access open at a loop join.

The [Kern lowering](../../selfhost/resolve/lower_constants.kern) now
prepares the initializer in the declaring module. Each use gets its own
instructions and temporary storage, so a slice can safely point into an
array produced by a call. A plain alias shares the initializer description.
Reading it twice evaluates the bounds twice. A failed bound still points
to the expression in the declaring file.

The [reference checker](../../compiler/check/stmts.go) records the binding
on scope exits even when the slice has no named local backing it. Literal
strings get a separate access for the duration of the binding. The
[execution tests](../../tests/selfhost_const_slice_test.go) check distinct
temporaries, evaluation order, permissions, trap locations and release
before destruction. The [IR regression](../../compiler/lower/slice_release_test.go)
also checks `break`, `continue` and early return.

On Linux x86-64, each compiler passed 336 generated cases covering all
21 valid ranges of a five-byte sequence, eight backing expressions and
both optimization levels. The checks compared output after printing,
binding, iterating and measuring each slice. A separate 22 executions
of Kern-generated programs under AddressSanitizer finished with zero
live allocations.

```sh
go test -count=1 ./compiler/lower -run '^TestWithConstantSliceExits$'
go test -count=1 ./tests -run '^TestSelfhostConstSlice'
```

## Borrowing through a named slice

At `c338435`, both compilers rejected a conflicting edit to a thread-local
buffer when the first argument was an inline slice. Naming that slice
allowed the same edit. This example must fail at the call under Rule 5.4.4.

```kern
module app
thread_local data: [8]u8 = zero()
const Head: edit[]u8 = data[0usize:4usize]
const Alias: edit[]u8 = Head
func update(a: edit[]u8, b: edit[]u8) { a[0usize] = b[0usize] }
func main() { update(Alias, data[3usize:8usize]) }
```

Changing the second range to `[4usize:8usize]` makes the call valid.
Both [Go](../../compiler/check/const_access.go) and
[Kern](../../selfhost/resolve/spawn.kern) follow the declaration through
imports and aliases. A projected access can borrow anywhere within its
source. A fresh vector or copied array gives each evaluation separate
storage. The [regressions](../../tests/selfhost_const_loans_test.go)
exercise these distinctions and compare a running `kern dev` session
with a clean check after an imported initializer changes and reverts.

On Linux x86-64 each checker passed 500 generated cases. Pairing the ten
nonempty ranges in a four-byte array in five call, read and write forms
gave 330 expected conflicts and 170 valid programs. The expected result
was computed from the ranges independently of both checkers.

A separate execution check split an imported eight-byte buffer at each
of the seven internal boundaries. Both compilers wrote to the expected
bytes in debug and release builds across all 28 runs. Moving the second
slice back one byte produced `ACC_CONFLICT` in all 28 corresponding builds.

```sh
go test -count=1 ./compiler/check -run '^Test(ConstantAccessRoots|ImportedConstantAccessEdits)$'
go test -count=1 ./tests -run '^TestSelfhostConstLoans'
```

## Native backtraces

At `ee52cd3`, a hosted program built by the Kern compiler could report a
trap but returned no frames with `KERN_BACKTRACE=1`. The emitter now
records user function names and declaration spans. Cached LLVM units use
the same location indices as a single module. The
[native regressions](../../tests/selfhost_backtrace_test.go) check these
indices after a rename, a failing test with hooks, recursion on a worker
thread and a stack overflow with and without a backtrace.

Both native compilers also reported a truncated trace at exactly 64 user
frames. The runtime counted the entry wrapper before hiding it. The
[boundary regression](../../tests/backtrace_limit_test.go) checks the
interpreter and both native compilers at 63, 64 and 65 frames. Only the
last case should report truncation.

At `9f2487d`, the native compiler accepted the type of `trap.set_handler`
but failed to lower the call. The hosted ABI now exchanges the callback
pointer and checks the borrowed `TrapInfo` layout. The [handler tests](../../tests/selfhost_handler_test.go)
cover replacement, restoring the default, and a second trap inside a
handler. Custom handlers own the output, including when backtraces are
enabled.

At `c32d50e`, the native compiler printed `app.inner[u32]` for a generic
call and used internal names for methods and closures. The compiler now
uses the same source names as `show-effects`, including named type
arguments such as `app.inner[T=u32]`. It numbers nested closures before
inlining and visits unused imported bodies last. Incremental test selection
keeps its module-qualified paths.

The Go interpreter and Go native compiler also paired a destructor's
implementation file with the type declaration's line. Lowering now takes
both from the destructor. [TestSelfhostBacktraceSymbols](../../tests/selfhost_backtrace_test.go)
checks all three engines against expected source frames, including a
destructor in another file and an imported method whose type name also
occurs in the main module. [TestReachDestructorInSeparateFile](../../compiler/analysis/reach_test.go)
checks that the body still belongs to the destructor in reachability reports.

At `f7959a9`, the development driver could report a crash for an ordinary
exit with status 134, an abort after a partial line on stderr, or a trap
after 64 KiB of logs. It now checks the child's exit reason and reads
runtime records from the end of stderr while returning the start of the
log. The [application and test regressions](../../tests/selfhost_observation_test.go)
compare cold and cached traces, repair an invalid edit, rename a function
and check the frames reported by an affected test. Supervised tests
retain the [test command's complete-line rule](../../specs/test-command/SPEC.md).
The [record tests](../../selfhost/resolve/backtrace_test.kern) cover
malformed frames, truncation and a trace from a different thread.

## Large stack frames and shared ownership

The [bounded recursion example](../../tests/trap/stack_big_frame_ok.kern)
needs two 1 MiB arrays. Storing each array as a single LLVM value led to
a stack trap on macOS in debug and a Clang failure on Linux. Release
compilation exceeded the 18-second probe timeout. Kern now emits
`llvm.memset` for direct zero initialization of fixed arrays. Bounded
recursion prints `2` and unbounded recursion still triggers a stack trap.
The [regressions](../../tests/selfhost_trap_fixtures_test.go) also check
the bytes adjacent to an unaligned array and a whole `out` parameter.
Both the packed record and bounded recursion passed AddressSanitizer
in debug and release on macOS arm64 and Linux x86-64.

The same fixture sweep exposed a missing debug hook. The compiler now
passes a borrowed `Shared` handle to `testing.seed_shared_count`. With
the count at its maximum, the overflow record must point to the call
to `clone`. IR validation rejects a handle value in place of the borrow.

## Findings and regressions

| Area | Failure | What the tests now require |
| --- | --- | --- |
| Machine requests | A valid manifest could hide a type error. Kern ignored a piped request and checked the default entry instead. | Use the requested files and schema for checks and effect reports. Check the file list, diagnostic location and repair preview with a different manifest entry. |
| Diagnostic recovery | A previous type error caused a false place error for a valid borrow and suppressed later checks. | [Verify four independent diagnostics](../../tests/selfhost_recovery_test.go) and their exact spans across a return, match arm, field initializer and fence. |
| Array literals | An untyped `[]` surfaced as an internal error. Kern inferred later elements from a rejected sequence. Go reported some length and element errors twice. | [Check typed and inferred arrays](../../tests/selfhost_recovery_test.go), including nested lengths, unusable elements and an independent call error. |
| Match bindings | Kern omitted the write that made a Copy binding borrow its subject and could miss an overwrite of a borrowed thread-local. Go rejected a valid edit, then lost the global root of the payload during lowering. | [Check the first write and run both native compilers and the interpreter](../../tests/selfhost_match_edit_test.go). Require `42\|43` after editing one field and writing its sibling. [Reject malformed IR](../../compiler/ir/validate_state_test.go) before emitting LLVM. |
| Ownership recovery | Go reported a failed `drop` twice and could report an extra conflict at the join. Kern stopped before checking the sibling arm. | [Compare both drivers with explicit expectations](../../tests/selfhost_flow_test.go) in debug and release. Keep separate failures in sibling arms and other bindings visible. Check that a fresh initialization allows a later move error to be reported. |
| Control-flow joins | Kern stopped at the first inconsistent loop binding. Go could repeat a conditional move on a later read. After a failed read of an output, swapping the branches could change whether Go reported a missing field. | Check each inconsistent binding once, retain independent diagnostics in stable order and track output writes through recovery. [Test both branch orders](../../tests/selfhost_flow_test.go) and [repair a partial output in a live session](../../tests/selfhost_output_test.go). |
| Place permissions | `take` and `replace` skipped checks on projections returned by calls. | A view from `get` stays read-only, including a field reached through it. A writable `at` projection works. A literal cannot be a target. |
| Generic borrows | Specializing an unconstrained type to a Copy type could turn a borrowed match payload or loop element into a snapshot. | Preserve the binding mode established in the generic body. Check successful borrowed returns and reject escapes from temporaries and owned payloads. |
| Go lowering | Slicing an `edit self` field lost edit permission. Inlining exposed the mismatch. | Execute the [generic buffer example](../../examples/selfhost_slices/main.kern) in both modes. Check both editable and read-only receivers in lowered IR. |
| Output fields in loops | Both checkers accepted a loop that replaced one partially initialized set of fields with another and lost data required at the next iteration. Kern also rejected disjoint writes that left no fields guaranteed. | Preserve every field guaranteed at loop entry. Intersect fields at joins and follow actual writes during cleanup. |
| Error returns | Kern treated a method named `Err` as failure even if it returned success. Parentheses around a genuine constructor hid failure. | Use the resolved core `Result` constructor and check grouped and qualified returns. |
| Fallible output | The Go checker knew that a wildcard after `Err` means success, but the lowerer omitted initialization. | Both compilers must produce `7drop72` for the two paths combined. Only success runs the output destructor. |
| Unhandled output | Go accepted a fallible `out` call in a return, condition or nested match subject. Both drivers could suggest a `?` that changed a required argument type. | [Check the call span and suggested edit](../../tests/selfhost_output_test.go) in both modes. Apply standalone fixes, verify five incremental edits and require the exact destruction order on both exits from a fallible loop condition. |
| Data and control flow | Private fields, malformed records, incomplete matches, incompatible error propagation and invalid indices could pass the Kern checker. | Match the first Go diagnostic, file and byte range. Reject bad inputs before either emitter writes a module. |
| Loop jumps and missing returns | Both checkers accepted jumps outside loops and value functions that could fall through. Lowering a stray `break` panicked in Go. | Reject invalid paths during checking, including closures and unused generics. Recheck edits that remove and restore a return in the same session. |
| Unconditional loops | Treating `while true` as a loop that might never run lost definite initialization on `break`. | Merge only reachable exits from that loop. Preserve earlier worker borrows, check destructor order and compare native results with the interpreter. |
| Trap locations | The Go seed included surrounding parentheses in the reported span of a trap statement. | Compare the file and byte range against the interpreter and check the exact call range independently for `((trap()))` and `(trap_kind(overflow))`. |
| Budget enforcement | The hosted checker accepted excess costs. Inspection could instead fail during emission. | Check library bodies without requiring `main`. Refuse an over-budget build before publishing an executable or LLVM. Keep inspection, execution and tests available. |
| Copy locations | Copying an aggregate place attributed the cost to the argument alone. | Report the entire `copy(p)` expression, including both parentheses. |
| Inlined closures | Naming a closure after its creation moved into the caller could change its reported owner and serial number. | Assign the name before expansion. [Check both closure names](../../tests/selfhost_scalar_inline_test.go) in debug and release and verify that the callback updates only the helper's captured local. |
| Bounds proofs | A guard can be true on the first loop iteration and stale on the next. | Revisit the loop after processing back edges. Check the output before the trap and its exact span. Also cover an index edited by a call, a disjunction and a short buffer for a wide load. |
| Vector budgets | Kern charged the caller for the prelude check in `get` and `at`. | Preserve the runtime trap. Charge the caller for explicit indexing through `as_view` and aggregate copies. A length guard applies to the same vector only until a possible mutation. |
| Cursor bounds | Joining a literal initializer and a masked update lost a valid upper bound in debug. | Accept a zero-check budget for safe initial values and updates. Keep a check for an out-of-range initializer or an assignment that can exceed the bound. |
| Declarations and core calls | The checker missed packed atomic fields, unsupported C signatures, invalid thread-local values, invalid orderings and condition-variable waits without a lock guard. | Exercise nested generic substitutions, pointer and container boundaries, valid counterparts and bad calls. |
| Cross-file ownership | A bad move in an early function could hide a type error in a later file. After fixing the type, only one bad move was reported. | Type all bodies first. Then report both independent moves in source order and accept the corrected program. |
| Capability arguments | The ownership walk depended on per-file scratch storage. Syntax node numbers repeat across files. | Keep a range of provider bindings per call. Two closures in separate files capture different gauges and print `42` together. |
| Executable entry | A capability-dependent `main` could reach the Go backend without a callable entry. Kern rejected integer results other than `i32`. | Diagnose an invalid signature before launch or publication. Test all ten integer types under both optimization levels and check the LLVM conversion as well as the observable exit status. |
| Project diagnostics | Syntax errors could lack a code, and later lexical errors could lack a file path. | Project diagnostics carry the path, range and code. Standalone lex and parse output retains its existing format. |
| Integer rounding | The interpreter converted large integers to `f64` before rounding to `f32`. An integer one past the midpoint could round back to the midpoint and produce the wrong result. | Convert directly to `f32`. Check exact ties and neighboring values in the interpreter. Compare signed and unsigned cases just past a midpoint at both native optimization levels. |
| Arithmetic | The interpreter lacked floating-point remainder. The Kern validator rejected unsigned negative zero for widths below 64 bits. | Match the Go backend's `frem` behavior on both float widths, including signed zero and NaN. Normalize integer zero for literals, constants and tables. |
| Comparisons | Both checkers accepted ordering on booleans and arrays, leaving the failure to the interpreter or backend. | Reject nonnumeric ordering with `TYPE_MISMATCH`. Retain equality on booleans and arrays. |
| Numeric IR | A decimal without a point or with a misplaced minus sign could pass validation. | Reject malformed literals before LLVM emission. Validate float widths, reduction result types, shuffle masks and lane counts. |
| Spawn failure | A failed spawn destroyed multiple owned arguments in reverse order. A single-argument test had missed the difference. | Check the exact destructor trace for scoped and independent workers. Also test early return during argument evaluation. |
| Scope aliases and callbacks | Ending an alias ended a worker borrow too soon. A callback could also leave a worker active on an early return or repeat an exclusive edit. | Follow the owning scope and check captures against workers from previous invocations. Compare five incremental edits with clean checks and run both shared and exclusive workers. |
| Worker flow in Go | A lexical list of workers mixed mutually exclusive branches and overlooked borrows carried into another iteration. | Compare both checkers with independent expected results in debug and release. Include a loop that breaks after an earlier spawn, a returning branch and a scope that joins before each continue. |
| Worker results | Storing a `join()` result of type `()` failed IR validation because a void call has no LLVM result. | Materialize a zero-sized value when the caller uses the result. Check a retained handle after its scope ends and reject repeated consumption. |
| Atomic element types | Checking memory orders alone allowed boolean arithmetic, floating-point loads and constructors with aggregate payloads. | Match the reference diagnostic and source span for explicit and inferred types. Verify LLVM orders and byte-wide boolean operations. |
| Temporary locks | Assignment and `replace` through `m.lock().n` held the mutex until block exit. | Immediately reacquire the mutex and read the new value. Verify unlock on `?`, return, break and continue. |
| Release accessors | A missing release function could pass name resolution. | Match the Go diagnostic and range. Check release once per pair, cleanup on a later argument's `?` and release before destruction of a temporary receiver. |
| Callback results | A valid callback returning a borrow failed during lowering. | Preserve the address or slice descriptor. Check editable array elements, a generic function in a field and a borrowed box. Reject a borrow that escapes local storage. |
| Multiple callback results | A plain callback returning two borrows failed during lowering. | Project each result from one call and preserve its source. Reject invalid indices, wrong types and attempts to return a borrow of a local. |
| Packed owners | The native compiler rejected packed records containing owned values. | Use byte alignment for packed storage through nested copies, vector operations and destruction. Keep inline atomics out of packed storage. |
| Callback cleanup | The Go seed dropped the release hook when an accessor became a plain function pointer. A counter printed `11` instead of `12`. | Both checkers reject the conversion with `TYPE_MISMATCH`. Calling the accessor directly prints `12`. Also reject generic, static and imported intrinsics as function values. |
| Captures | A later argument could move a captured variable or read an edited capture. A shared slice inside a closure could be rejected. | Keep each capture live through argument evaluation. Check the exact spans for moves and aliased match edits. Allow shared reads. Exercise shadowing, nested captures, generic bodies and a loop with zero heap allocations. |
| `take` defaults | Zeroing every replacement can leave a function-valued option holding an invalid function. | Leave `None` for a function-valued option, `Some(0)` for `Option[u64]` and an empty vector after transferring its contents. |
| Hosted calls | C pointers, signed descriptor slices and unsigned peer IDs need distinct validation. | Reject a non-byte mapping pointer, the wrong slice element type, missing arguments and a host name in the wrong module. |
| Record copies | In the Go compiler, copying a record containing a vector duplicated the backing pointer. An edit changed both records and destruction trapped. | The [container fixture](../../tests/run/containers.kern) mutates just the copy and checks both values. Both lowerers now rebuild user records field by field. |
| Array and union copies | Kern rejected owned arrays and unions. The Go native compiler shared storage between copies of boxed values and trapped on cleanup. | Copy each element in a loop and reconstruct only the active variant. The [container fixture](../../tests/run/containers.kern) prints `845` after editing one copy. The original printed `885` and trapped. |
| String copies | Copying a heap-backed string inside an array duplicated its backing pointer in the Go native build. | Both compilers call the standard library’s `String.clone`. The [string fixture](../../tests/run/string_sso.kern) checks that clearing and reusing the copy preserves the original bytes. |
| Shared copies | The Go lowerer omitted the type argument to the clone intrinsic. Native code loaded the handle without retaining it. The interpreter retained it. | Check for exactly one `kern_shared_clone` call on a nested shared field in both modes and check the payload after dropping the original. |
| Constant storage | A swap could modify a projected element of a read-only table even though an ordinary write was rejected. | Validate the same operations on immutable and thread-local arrays. Reject cycles, missing roots and roots of the wrong type. |
| Write permissions | A module qualifier or a temporary array could make a loop element or slice writable. Some edit methods accepted a receiver without storage. | [Check the code and byte span](../../tests/selfhost_place_test.go) for each rejected write, then verify that neither LLVM nor an executable was produced. A [constant provider](../../tests/run/capability_basic.kern) must get its own editable copy. |
| Move-only constants | Kern rejected owning constants. Go kept projected temporaries alive too long and lost owners on repeated evaluation. | [Trace destruction](../../tests/run/const_owners.kern) at expression and borrow boundaries. [Check an imported array](../../tests/run/const_owner_import/app.kern) on both exits from a fallible index. |
| Provider captures | A closure can depend on a provider solely through a nested call. | Keep the implicit argument through two nested closures. Two providers with identical layouts must still dispatch to distinct implementations. |
| Capture state | A callback that wrote first could capture an uninitialized or moved local. A destructor could lend a field and simultaneously capture `self`. | Check the whole binding at argument evaluation, including partial outputs and nested callbacks. Report an independent invalid `out` call inside the callback. |
| Replacing a capture | The Go checker scheduled a drop of the borrowed callback parameter, which failed IR validation. | Destroy the prior owner through the borrow. Verify the exact destructor order after a move, restoration, replacement and scope exit. |
| Parenthesized assignment | Assigning to `(x)` after a move or before the first initialization failed IR validation. | Recognize a grouped local before choosing between a local store and a write through a borrow. Verify the trace `123!4` with both forms in one program. |
| Trap reports | Both compilers reported `traps: true` and no listed kinds for `trap_kind(stack)`. Kern counted overflow on one-byte loads and stores. | Derive the flag from listed kinds. Check single-byte and wider operations separately. |
| Output cleanup | Effects included a destructor on a first write and a whole-record destructor on partial failure. | Track initialized fields across branches, replacements, forwarding and error returns. Check actual destructor order on both paths. |
| Test integration | Three bootstrap examples lacked fixture expectations. | The ordinary execution harness checks their output, including the order in which queued jobs are destroyed. |
| Native test discovery | The driver tried to call bodyless C declarations named `test_*`. It stopped at the first expected trap in the stack example. | Reject external test declarations. Check all 13 trap kinds in child processes. Reject mismatches, ordinary returns, explicit exits and malformed directives. |
| Module policy | The native driver rejected valid `caps` manifests. Its first implementation pointed implicit socket cleanup at an entire match. | [Compare denials](../../tests/selfhost_caps_test.go) against Go for all twelve categories in debug and release, including the socket binding span. Check transitive calls, callbacks, cleanup, edits and a policy change between cached builds. |
| Cleanup on failure | A module could invoke a dependency's printing destructor without `io` when returning a computed error after writing an output, or when a thread failed to start. | [Keep the destructor in a separate module](../../tests/selfhost_caps_test.go) and check the return, spawn and caller locations. Exercise multiple owners, forwarded outputs and successful transfers. |
| Test capabilities | Both checkers accepted a test with `needs { meter }`. Go then reported an internal lowering error and Kern reported a missing body. | Reject capabilities on tests and hooks with `TEST_SIGNATURE` at the declaration, even when filtered out. Exercise a working `provide` block that calls a helper with `needs`. |
| Test isolation | Two tests incremented the same thread-local counter and the second observed 2. An early `exit(0)` also skipped the remaining tests. | Start a fresh child for each test. Check the counter, output order after an early exit, single-test selection and invalid indices. |
| Test selection | A passing suite hid a different execution order. The entry module came before an imported file with an earlier name. | Sort by displayed file and byte position. Keep the binary ordinal with each declaration. Verify the actual output from each selected function and check that hooks run only for their own file. |
| Test output | A visible prefix can hide a debug and release disagreement. | Change one byte after 65,536 matching bytes and require a mismatch. Compare a second pair with identical overflow and require a pass. |
| Test timeout | A child can inherit the test’s pipes and outlive its parent. | Start a shell that tries to write a delayed marker. Stop the process group on timeout, keep the output prefix and run the following test. Verify the marker never appears. |
| Bootstrap reproducibility | The new linker driver and the bootstrap script chose different output basenames. The macOS linker embedded different ad hoc signature identifiers for identical LLVM. | Link both stages with the same basename and compare LLVM and executable bytes separately. |
| C symbols | Four hosted symbols were missing from the reserved names. An imported declaration could disagree with the runtime function at link time. | Check the `kern_*` prototypes and ABI symbol from the hosted header. Also cover duplicate imports, conflicting signatures and a matching export in a second module. |

## Evidence and limits

- On macOS and Linux, both drivers rejected a stray `break`, a `continue`
  crossing a closure boundary and a missing return through `check` and
  `build`. All 12 checks per host reported the expected byte ranges.
  The failed builds produced no executable. Both drivers also reported
  the exact inner call range for both grouped traps in debug and release.
- In the original 160 single-file rejection cases, the Kern type pass
  accepted 21. After the fixes, 159 report the expected code. The remaining
  program requires an IR bounds-check count and is rejected by debug `check`.
- Including multi-file projects, both prelude modes match Go's ordered
  diagnostic codes and ranges on all 164 front-end rejection fixtures. Both
  emitters leave stdout empty on those 164 fixtures.
  All 515 hosted acceptance fixtures type-check with no deferred
  expressions. The hosted comparison checks Wasm-only rejections as
  ordinary hosted source and excludes freestanding-only rejections.
- A separate replay of 133 closure programs on macOS arm64 and Linux
  x86-64 matched the Go driver on acceptance and every diagnostic code
  and byte range in debug and release. The comparison excluded message
  text and suggestions. Seven executable cases per compiler, host and
  mode checked destructor order for locals, nested calls, parameters
  and parenthesized stores. The [capture tests](../../tests/selfhost_types_test.go)
  preserve representative cases, including replacement after a move
  and conflicts with a destructor receiver.
- The [native tests](../../tests/selfhost_ir_test.go) compare 192 programs
  against the interpreter. A separate pass executes all 183 runtime
  fixtures at both optimization levels. The inventory includes three
  multi-file projects. Future additions to `tests/run` are discovered
  automatically. These fixtures cover a subset of the language.
- All ten [example projects](../../selfhost/PLAN.md#verification) with a
  manifest and all five C fixtures ran at both optimization levels on each
  host. Release kawk matched 556 records on macOS and 529 on Linux, where
  27 macOS-specific records were skipped. The native driver passed 13 Lisp
  tests and four stack project tests per mode. Native property tests also ran
  500 generated cases across the two property examples per host.
- The [effects tests](../../tests/selfhost_effects_test.go) compare the
  compiler, 183 runtime programs, five C fixtures and ten example projects
  on both hosts. Debug matched all 11,177 summaries. In release, the
  inliners kept 10,983 functions in Kern and 10,124 in Go. All 10,088
  shared names matched on every field. Only 49 projects had identical
  release inventories. Separate expectations cover recursive calls,
  indirect and foreign calls, output initialization and nested cleanup.
- **Conditional output cleanup fixed in both compilers.** The Go validator
  reported an internal error when only one branch wrote an owner before
  a second assignment. The [driver test](../../tests/selfhost_driver_test.go)
  checks the destructor sequence `1, 2, 2`. The [runtime fixture](../../tests/run/out_paths.kern)
  covers 14 paths, including reversed field writes, loop exits, forwarding
  and a returned call whose `Result` tag determines cleanup.
- The [loop tests](../../tests/selfhost_output_test.go) compare both
  checkers against an independent field-set calculation for 108 cases.
  They cover fallthrough and explicit `continue` paths. Incremental checks
  reported the same diagnostics as fresh checks after changing a restored
  field or substituting a method for the error constructor. Repairing
  either edit cleared the diagnostic. Both native compilers produced the
  destructor traces `1243E` and `1929|P43` in debug and release. The same
  Kern-built programs passed Linux AddressSanitizer in both modes.
- The relocated kits rejected both new invalid output fixtures in
  `check` and `build` on each host in both modes. A failed build left
  the previous executable byte-for-byte intact.
- Both resolvers accept `(Err(1u8))` in a matching result context.
  Grouping only the constructor as `(Err)(1u8)` produces a single
  `CALL_ARITY`. The Go resolver still checks supplied payloads for
  type errors when another field is missing.
- The [output matrix](../../tests/selfhost_diff_test.go) runs both native
  compilers in debug and release. It checks all 32 subsets of five fields
  for both explicit failure and `?` against independently calculated output.
  A second program tests all 81 ways of replacing one of three fields on
  each of four iterations. A rejected variant revealed that ownership
  diagnostics highlighted the loop index. They now cover the entire
  loop for both partial initialization and a moved variable.
  A [separate test](../../compiler/lower/output_test.go) bounds the Go
  block count for 16 consecutive joins where each overwrite makes the
  previous paths equivalent. Kern originally kept separate paths when
  two output parameters were initialized in opposite orders. Grouping
  fields by parameter reduced five independent pairs from 31 branches
  to five. Independent live fields can still multiply the number of
  blocks until the cleanup states agree.
- The [IR suite](../../tests/selfhost_ir_test.go) checks two other Go fixes.
  Success through `?` or `match` initializes both destinations in a paired
  call. On failure, locals unwind before the caller's output, including
  when a later argument fails before the callee runs. The exact traces
  are `21ES12` and `21E|251E|R21E|R1243|`.
- The [hosted driver tests](../../tests/selfhost_driver_test.go) use a
  temporary project with spaces in its paths. They check manifest defaults,
  overrides, literal arguments, inherited stdin, output, exit and trap status,
  cleanup and preservation of a previous build after type and link errors.
  On Linux, a separate run published an executable and LLVM across filesystems.
- The [schema 0.6 tests](../../tests/selfhost_json_test.go) decode reports
  using the Go reference types. They cover paths with quotes and newlines,
  sorted diagnostics, empty suites, invalid flags and signatures, all 13
  trap kinds, release skips, failing assertions and tests after a failure.
  In each mode the full list of suggested edits matched Go on every
  rejection, including nine with edits. A separate set of 29 cases
  covers file names containing quotes and newlines, UTF-8 identifiers,
  numeric limits, scope, atomic orderings and error propagation. The
  [tests](../../tests/selfhost_json_test.go) apply suggested edits to
  temporary copies and run both checkers again. A batch test applies
  three insertions across two files after the diagnostics change order.
  Linux AddressSanitizer passed the focused tests and reported zero
  live allocations on each of the nine fixtures with a suggested edit.
  Each unpacked kit produced the same six replacements and three
  insertions as Go. Each kit applied its own suggestions in memory and
  accepted all nine resulting sources in debug and release. The original
  fixture files stayed unchanged.
- The [formatter and edit tests](../../tests/selfhost_edit_test.go) compare
  native results to Go on both hosts. In ordinary source mode the formatters
  accepted 903 of 914 files and rejected the same 11. All 903 formatted
  outputs matched byte for byte and stayed unchanged on a second pass.
  In a separate batch test on copies of all 914 files, `format -w`
  rejected the batch without changing any file. With just the 903 valid
  files, it changed 392 and matched every preview. A second write pass
  preserved all 903 modification times. Both hosts also reported a write
  failure on a read-only file and left the next entry unchanged.
  The parser comparison separately allows bodyless library declarations.
  Edit tests include cross-module renames, shadowing, Unicode boundaries,
  insertion order, overlap priority, syntax repairs and successful edits
  with remaining errors. Linux AddressSanitizer passed the formatter,
  edit and suggestion tests. All nine fixture edits ended with zero live
  allocations.
- The [native session tests](../../tests/selfhost_dev_test.go) ran on both
  hosts and under Linux AddressSanitizer. They compared live diagnostics
  with clean checks after method and generic edits, a same-size edit with
  a restored timestamp, syntax repair, test discovery changes, ownership
  errors, constant changes and budget violations. A test that read an
  external file changed from failing to passing on the same executable.
  Changing the test helper or runtime header forced a new link. Both
  unpacked kits passed a six-request session covering checks, tests,
  running and building. The resulting program printed `12`.
- A failed edit used to discard the last successful check. The session
  now retains it across failed checks and test compilations. Regression
  tests cover edits to a caller while the callee is still broken, a
  module rename that rejects an unchanged test file, a broken manifest
  and a watcher recovering from an empty file. In a separate replay of
  85 scoped-worker edits on macOS arm64 and Linux x86-64, function-level
  checks increased from 29 to 80 in both debug and release. All 85
  responses matched a fresh check for success and diagnostics in each run.
- The [value edit tests](../../tests/selfhost_dev_test.go) compare mixed
  edits to constants, thread-local values, methods, functions and
  destructors with clean checks. They also exercise invalid initializers,
  moves inside destructors, changed declarations and budgets. A separate
  two-file replay on the same hosts matched all 120 clean checks per mode,
  including 72 rejections. The first check was full and the next 119
  were selective. The [selection tests](../../tests/selfhost_affected_test.go)
  verify that an intervening check preserves pending edits to a destructor
  or to initializers in two different modules.
- The [native selection tests](../../tests/selfhost_affected_test.go)
  exercise edits between checks, callbacks in release mode, closures,
  threads, two generic specializations, methods, hooks, destructors,
  foreign calls, folded constants, globals and saved regressions.
  On both hosts, eight successive requests against the stack example
  matched the Go driver on selection mode, reasons, edited function,
  omissions and verdict counts. Editing `Len` ran one of four tests.
  Editing either `Push` or `Pop` ran three. An unchanged request ran all four.
  The check watcher passed 25 repetitions on each host, including an
  empty file followed by a repair. Each save uses an atomic rename so
  the test controls exactly which snapshots the watcher can observe.
- The [retry tests](../../tests/selfhost_retry_test.go) cover watch and
  editor sessions, signature changes, saved cases and failed compilations.
  On both hosts a separate `u8` property with seed 1 and 105 cases first
  failed on `x != 96u8` at case 93. An unchanged request previously
  generated all 93 cases again. It now retries 96 and generates no cases.
  Changing the expectation to `x != 208u8` passed the retry and found
  the next failure at case 101, matching a fresh run. These counts exclude
  shrinking probes.
- The [object reuse tests](../../tests/selfhost_objects_test.go) count
  Clang invocations independently of the driver's counters. They check
  edits to a shared thread-local initializer and a separate function,
  unchanged LLVM, a failed link, a header change during linking, test
  helper edits and switching to release mode. The native driver also ran
  all 68 compiler tests in an eight-module debug build on both hosts.
  Both used the linker command prepared during compilation. A second
  request reused the executable and ran all 68 tests again. Restoring
  the original inputs after a failed link also ran the previous binary
  with zero Clang jobs. After a type error and repair, a test that
  reads an external file changed from failure to success on the same
  executable. Adding a newline changed the line table and forced a link.
  A [separate test](../../tests/selfhost_link_test.go)
  supplies an invalid linker option and checks that Clang retries once.
  In a separate check, appending 35 empty functions to each of 22 runtime
  fixtures forced split builds. Fresh and cached runs matched the expected
  output on both hosts. The reserved append fixture used its required
  `KERN_TEST_HOOKS` runtime.
- The [split TLS regression](../../tests/selfhost_objects_test.go) puts
  the only read of a thread-local in the entry unit. On Linux at `-O0`,
  an unused hidden declaration in another unit emitted an undefined
  non-TLS symbol. The ELF linker rejected the pair. Keeping visibility on
  the definition and using `dso_local` on external TLS declarations fixed
  the link. The original failure reproduced in a debug development session.
- The [persistent object tests](../../tests/selfhost_cache_test.go) count
  Clang jobs across separate builds. The two-unit project needed two LLVM
  compilations initially, zero on a repeat and one after changing the
  thread-local initializer. Both hosts also built the compiler's own test
  runner with cold and warm caches at each optimization level. Each run
  passed 76 tests with 77 zero-balance allocation reports. Compilers built
  from eight cached units produced the same trimmed release LLVM for their
  own sources as the ordinary whole-program compiler.
- The compiler’s own 68 tests matched Go in order, name, location,
  expectation and verdict on Linux and macOS. With timings removed and
  only native configurations selected, the complete reports matched Go
  for the compiler, stack and Lisp projects, covering 85 tests per host.
  Both hosts matched the first diagnostic code, file, rule, severity and
  span for 165 rejections in debug and 164 in release. The ordered file
  lists matched for 515 accepted fixtures in debug and 516 in release.
- Each host also sent 1,360 JSON requests to each command-line compiler,
  covering 680 fixtures in debug and release and rotating through schemas
  0.2 to 0.6. Both agreed on status, accepted file lists and every
  diagnostic except for message wording. The corpus has one finding per
  rejection. A separate two-error request checks that the second finding
  retains its related write location with a UTF-8 binding in every schema.
  The [request tests](../../tests/selfhost_request_test.go) check versioned
  diagnostic and effect fields, then pass a fix from `check` through
  `apply-structured-edit` and check the saved repair. A terminal with no
  input selected the manifest immediately. Explicit filenames also
  worked with a pipe whose writer remained open.
- The [native property tests](../../tests/selfhost_property_test.go) compare
  minimized inputs, hooks, spans and output with Go's interpreter. On
  Linux x86-64 and macOS arm64, the Go CLI saved a manual generator
  failure with tape `c`. Kern saved a typed failure with tape `3,fffb,1`.
  Both CLIs replayed both files with matching property reports. The tests
  also cover stale saved cases, overflow output during shrinking, timeouts
  and a write failure after the property ran. All five test groups passed
  with an AddressSanitizer build of the compiler on Linux.
- The native runner produced identical reports apart from timings with
  one worker, eight workers and the CPU default. Two tests waited for
  each other while a third checked that one had finished before it
  started. Eight filters matched Go's selections on names including
  `test_ππ` and `test_東京`. An empty selection succeeded with a missing
  C companion. A filtered run after clean recovery selected both stack
  push tests without Go.
- Moving discovery before IR generation reduced the median time for
  `kern-self test --run='^nothing$' selfhost/main.kern` on macOS arm64
  from 275 to 233 ms. Peak tracked payload fell from 101 to 72 MB.
  These were six runs per build with `KERN_ALLOC_REPORT=1`, alternating
  the two builds. A nonempty selection still needs compilation and linking.
- On Linux, AddressSanitizer ran the parallel driver on 40 IR tests in
  debug and release with eight workers. An earlier ThreadSanitizer run
  covered 37 IR tests in debug. Both drivers reported zero live allocations.
  The sanitized compiler reported its own effects with 365,888 allocations,
  zero live bytes and byte-identical output to the ordinary build.
- Linux sent concurrent trap core dumps to Apport. One of 13 supervised
  cases timed out after 10 seconds. With core dumps disabled in just the
  supervised children, all 13 finished in 1–2 ms each on that host.
  Direct execution by ordinal retains the normal core dump settings.
- When multiple Linux suites ran expected traps at once, a Go stack
  test timed out and an earlier JSON run exceeded its 90-second limit.
  During the callback work, `TestStatefulStack` also timed out while the
  suites overlapped. It passed in isolation and again in the full Go
  compiler suite with the original timeouts. The JSON suite passed in
  36.88 seconds. During output lowering work, `TestAutoPropertyShrink`
  timed out twice on Linux with the native suites running. It passed alone
  and again in `go test -p 1 -count=1 ./compiler/...` after those suites
  finished. All 23 packages passed with the original timeouts. Run the
  trap-heavy groups separately when measuring latency.
- A separate supervisor run under AddressSanitizer and UndefinedBehaviorSanitizer
  on both hosts compared 2 MiB of stdout, detected a last-byte difference,
  retained the assertion and trap after more than 128 KiB of stderr, and
  stopped a continuously printing test at its one-second deadline.
- The C round trip checks signed and unsigned narrow integers, boolean
  returns, an indirect function call and pointers passed in both directions.
  Stack checks cover invalid manifests and flags, both limits and startup
  precedence.
- The [C record tests](../../tests/selfhost_ffi_test.go) link Clang callers
  and callees with self-hosted assembly in debug and release. They exercise
  a three-byte result, nested records, pointer fields, indirect returns and
  the last available argument register. On x86-64 a two-word record that
  cannot fit goes entirely on the stack. The next integer can still use the
  free register. AArch64 uses a separate register for the result address.
- The same tests exercise packed and floating-point records, including
  nested fields, arguments following a spilled record, and zero-size
  parameters and results under Clang's empty-struct extension. The x86-64
  bridge checks each field's absolute offset for misalignment and reserves
  integer and floating-point registers together. The AArch64 bridge passes
  up to four homogeneous floating-point members in separate registers.
  Direct IR tests reject ownership, void fields, cycles and missing layouts.
- A generated C caller checked all fields after Kern changed them for
  564 combinations of packing, scalar types and register pressure. Debug
  and release passed on macOS arm64 and Linux x86-64, with the C caller
  and runtime under AddressSanitizer and UndefinedBehaviorSanitizer. GCC
  callers passed on Linux too. The same cases ran on macOS x86-64 under
  Rosetta and Linux arm64 under QEMU.
- Each emulated compiler also regenerated its own target's trimmed release
  LLVM byte for byte. Linking each pair in separate directories with the
  same input and output names (`program.ll` and `kern-self`) gave identical
  binaries. Different names changed the Mach-O UUID on macOS and the ELF
  file symbol and build ID on Linux. The emulation checks do not qualify
  a complete native distribution.
- A separate run generated records with 1 through 25 byte fields, preceded
  by 0, 4, 5, 6, 7 or 8 integer arguments and followed by another integer.
  All 150 combinations passed in each mode on macOS arm64 and Linux x86-64
  with AddressSanitizer and UndefinedBehaviorSanitizer on the C caller and
  runtime. A GCC-compiled caller also passed both modes on Linux.
- Eight allocation-budget cases check direct, nested, library, fallible
  and closure calls, two specializations of one allocation site, attribution
  to the user-defined callee and an empty vector. The first excess source
  range is checked through `check` and `build`.
- The [budget tests](../../tests/selfhost_budget_test.go) compare 26 cases
  against the Go debug checker in both Kern modes, including related
  locations. A separate matrix uses concrete index and length combinations
  to identify failing accesses for offsets from −2 through 2. In each mode,
  LLVM retained the trap at all 140 sites with a failing input and omitted
  it at the other 85. These cases cover indexing and slicing.
- On macOS, compiling the same compiler sources with the previous seed and
  the new compiler reduced the number of bounds-check blocks in release
  LLVM from 1,568 to 1,281. The IR marked 287 accesses as proven. These
  are static counts before Clang optimization. Runtime impact is unmeasured.
- The [recomputed index tests](../../tests/selfhost_bounds_terms_test.go)
  compare source reports, IR proof flags and LLVM trap spans for 24 cases
  in both modes. Cases include a guard after 160 literals, changes on just
  one branch, different operations and different truncation widths.
  A loop changes its index after the first access. The second iteration
  must trap at the original subscript in both modes. A separate
  [IR test](../../selfhost/ir/bounds_terms_test.kern) compares the same loop
  with and without the store. An access already known to fail cannot
  supply a successful check as evidence for later accesses.
- Against the Kern compiler at `a15c2cb`, the new solver proved 80 more
  source sites in debug and 93 more in release across the 180 single-file
  runtime fixtures. It retained every previous proof. The string search
  fixture accounted for 68 new sites in each mode. On both macOS arm64 and
  Linux x86-64, counting `^bounds[0-9]+:` in each fixture's `emit-llvm`
  output gave 1,539 → 1,398 blocks in debug and 1,552 → 1,391 in release.
  The number fell in 25 and 26 fixtures respectively and rose in none.
  Inlined copies can generate several blocks for one source location.
  These counts precede Clang optimization. Runtime impact is unmeasured.
- A separate cross-check paired 13 guard expressions with 13 subscripts.
  We tried `1 <= b <= i <= 11` with the length set to the subscript
  value. In 98 pairs at least one input passed the guard with an
  out-of-range index. Both hosts retained all 98 traps in debug and release
  and removed the check for all 13 identical pairs.
  Release inlining also exposed safe arguments in `prove_forms_not.kern`.
  Substituting `mask_len(mr, 8)`, `mask_past(mr, 3)`, `mask_var(mr, 11, 8)`
  and `join_wide(mr, 8, false)` in separate programs trapped at the correct
  subscript in both modes on each host.
- The [release inlining tests](../../tests/selfhost_inline_test.go) put
  two calls between a loop and a budgeted array access in an imported
  file. With `i`, release removes the check and computes 10. With
  `i + 1usize`, both modes report the budget error and trap at the
  original `xs[i]` in the imported file. A second cross-file case checks
  overflow attribution. An 80-call program exhausts the growth limit
  partway through a function. It keeps the remaining helper definition,
  reports one source site and prints 240. Other cases exercise multiple
  returns, evaluation order, callbacks, recursion and string literals.
  A separate packed-field test verifies byte alignment of both the load
  and store after the call disappears.
- The aggregate inliner test runs both return paths at one call site.
  The first passes a ticket to a tagged union. The second drops its
  ticket and constructs an empty variant. Each iteration frees exactly
  one box. A [Kern test](../../selfhost/ir/inline_test.kern) also changes
  the return join from a move to a load and requires validation to fail.
  The `held_values` regression checks the source span of an allocation
  in a user method reached only through prelude specializations.
  Both hosts passed the five differential generators for seeds 593
  through 624 at both optimization levels, 320 cases per host.
- On macOS arm64, we compared the inliner at `2caae33` and the new one
  on the same updated compiler sources with `emit-llvm --trim-paths --release`.
  Direct calls to Kern functions fell from 13,746 to 13,693 and function
  definitions from 1,263 to 1,160. LLVM text grew from 8,675,346 to
  8,889,820 bytes and bounds blocks from 1,991 to 1,997. An earlier
  experiment without the four-site limit produced 2,293 bounds blocks.
  These are static counts before Clang optimization. They do not
  measure runtime speed.
- On the compiler sources at the inlining milestone, the pre-inlining
  seed and new compiler emitted 10,371 and 10,266 direct calls to Kern
  functions respectively. Both emitted 1,334 bounds-check blocks on
  each host. The change in LLVM text size was under 0.2%. These counts
  use the same sources for both compilers and precede LLVM optimization.
- The corpus originally compared both modes with Go debug. Direct CLI
  comparisons found a release difference on `negative/budget_exceeded.kern`.
  Kern kept the unused body and Go removed it. The revised harness checks
  each mode independently. Five additional project cases separate test
  and production budgets, including an otherwise unused generic that only
  a test instantiates. In separate runs with 1, 2, 8 and 13 budgeted
  functions in each file, both CLIs matched on all 48 debug and 24
  release diagnostics per host, including related locations. A test
  executable using the generic passed in both modes.
- The [loop tests](../../tests/selfhost_budget_test.go) cover 15 ways to
  update or exit a loop. Every example with an unknown initial index
  retains a single check at the original source location. The
  [native cases](../../tests/selfhost_ir_test.go) compare output and
  traps for zero trips, descending indices, a masked cursor, a write
  preceded by a read and a cursor that grows on only one branch. An IR
  test changes the copied index and then the update operator separately.
  Both variants still validate and both lose the proof.
- The final cursor invariant changed four of the 182 runtime modules
  compared with the initial loop rewrite. The three network cases share
  a formatter whose group count is either six or eight. The fourth is
  `prove_forms`. Both hosts reran the four changed programs in both modes.
  All 336 LLVM comparisons for the 168 native cases were byte-identical
  across that revision.
- On the same compiler sources, the previous seed emitted 1,390 static
  bounds branches and the updated compiler emitted 1,377 on macOS.
  Revalidating only rewritten functions reduced allocations during
  release LLVM emission from 418,654 to 373,079 on that host. The
  previous seed used 371,432. These measurements do not establish
  a runtime speedup.
- In a macOS Clang `-O2` probe, an exported function iterated over
  `xs[k]` with an eight-element array, a runtime starting index and
  `k = (k + 3usize) & 7usize`. The bounds trap moved to entry and kept
  the same source range. Clang retained an overflow branch inside the
  loop for the addition. In the earlier version the in-loop bounds
  comparison let Clang prove that addition safe. Inspect both kinds
  of branches when measuring the effect of hoisting.
- On both hosts, a separate 512-element `f32` table matched the bit patterns
  from Python's `struct.pack` in debug and release builds. The inputs
  included both signs of zero, subnormals, rounding ties and 502 values
  generated with seed 3201.
- A separate 16 concurrency programs check output and zero live allocations
  in debug and release builds. These include release/acquire message passing,
  sequentially consistent store buffering and a 300-worker destruction test.
  Six trap cases check the exact constructor, lock or wait expression.
- The [ordering tests](../../tests/selfhost_types_test.go) cover all 25
  success and failure order pairs for each form of compare-exchange and
  all five orderings for load, store and fence. The 65 cases compare both
  compilers with explicit expectations, including the span of a bad order.
- On Linux, 21 synchronization and runtime programs passed AddressSanitizer.
  ThreadSanitizer passed eight programs covering atomic counters, mutexes,
  shared handoff, condition variables, a channel and both memory-order tests.
  Ten additional closure and cleanup programs and 15 hosted-service
  fixtures passed AddressSanitizer. Both `sync_types` and `sync_basics`
  passed ThreadSanitizer. The compiler tests also passed AddressSanitizer
  in both prelude modes. An additional eight-program AddressSanitizer run
  included owner copies and destructor-bearing vector elements.
  Nine additional programs covering constants, thread-local storage,
  packed records, assembly, capabilities and map removal passed
  AddressSanitizer. The shared-constant and thread-local fixtures also
  passed ThreadSanitizer.
  Generated LLVM functions carried the sanitizer attributes. Inspection of
  the instrumented counter confirmed both memory checks and atomic callbacks
  in the respective builds. These executions sample thread schedules.
- On macOS arm64 and Linux x86-64, denying every capability to the
  compiler's own modules produced the same 581 diagnostics in both
  checkers, including their order, messages and byte ranges. Both
  accepted the same source with the required permissions granted.
  Checking each of the 181 standalone `tests/run/*.kern` programs as
  the sole entry under `"caps": {"*": []}` produced identical sets of
  denied capabilities for every program. Of those, 173 matched exactly.
  In three programs the native compiler also points to the assignment
  that destroys a previous value. Two have additional closure sites, one
  attributes constant cleanup to its initializer and use, and two name
  the spawn operation where Go reports `an operation`.
- A per-program comparison can hide a missing requirement when another
  expression already requires the same permission. A three-module check
  put a printing destructor in a dependency, denied `io` to the module
  returning an initialized output and a thread handle, and allowed it
  in the driver. The driver exercised an error return and forced a spawn
  failure with `testing.fail_next_spawn()`. On both hosts the old compiler
  built the program, which printed `11` and `22` from the two destructors.
  The revised compiler reported both sites and produced no binary.
  Granting `io` to the middle module restored the same output.
- On macOS and Linux the two checkers agreed on the diagnostic code
  and span for nine invalid loop, slice and method calls in debug and
  release. In a live session, replacing `working` with `lib.TAB` kept
  the byte offsets unchanged and correctly invalidated a successful run.
  The write succeeded again after restoring the local or borrowing it
  through an edit result. A returned view rejected the same write.
  The capability fixture starts with a count of 3. Two calls within one
  block produce 13 and 23. A second block produces 13 and the original
  constant remains 3. The ownership report originally omitted both
  private copies because the resolver treated the constant's declaration
  as borrowed storage. The [report test](../../tests/selfhost_explain_test.go)
  compares the owner and edit locations with Go for a constant provider
  and an existing local.
- A loop that read a field of an owning constant five times left four
  boxes live in the original Go build. Matching a constant directly also
  leaked its payload. The extended fixture checks the destructor count
  inside and after a borrow, a loop with `break` and two matches. The
  imported array fixture expects reverse destruction on both success and
  early return through `?`. On both macOS and Linux the self-hosted
  compiler's output allocated 20 boxes in the first fixture and 4 in
  the imported fixture. Both finished with zero live allocations and
  passed AddressSanitizer at `-O2`. Both checkers [reject a write through
  a borrowed arm](../../tests/selfhost_match_edit_test.go) at the same
  byte in debug and release, including for an imported constant.
  [Incremental tests](../../tests/selfhost_affected_test.go) edit and
  restore an initializer, its helper and the destructor independently.
  Only the test that reads the derived constant reruns.
- A regression combines a packed constant table, a captured capability,
  recursive calls and 128 workers. Worker `k` must return
  `10 + 64*k + 16*(1+2+3+4)`. The sum was 541,952, and the parent retained
  its own thread-local value of 999. Both hosts matched in debug and
  release. Linux also passed AddressSanitizer and ThreadSanitizer.
- A loop created and called a closure one million times with a 1 MiB stack
  limit. The captured sum reached 499,999,500,000 with zero heap allocations
  in debug and release builds on both hosts.
- A separate rounding check covered 474 integers on macOS arm64 and Linux
  x86-64. For each exponent from 24 to 63, it tested both even and odd
  lower significands, at the midpoint and one integer on either side.
  Negative inputs covered exponents through 62. The interpreter and both
  native compilers matched integer-derived expectations in every case.
- The SIMD matrix exercises 12 numeric types at 2, 4, 8 and 16 lanes.
  Each case checks individual lane results. Additional programs check
  wrapping, reduction order, signed zero and the location of a shuffle trap.
- A separate stress test started 256 workers across 64 scopes. It dropped
  two handles per scope before the join and kept the other two in a vector.
  After all scopes ended it retrieved half the retained results and let the
  vector destroy the rest. On both hosts, debug and release runs matched
  the exact order of all 256 destructors and finished with zero live bytes.
- A stress variant of the [worker callback test](../../tests/selfhost_ir_test.go)
  started 128 writers through scope aliases, joining each before the next
  callback. Another 128 readers shared the outer scope. Each observed 128.
  On macOS arm64 and Linux x86-64 the release program passed AddressSanitizer
  and ThreadSanitizer separately, with 641 allocations and zero live bytes
  in each run.
- Six explicit copy programs ran through both native compilers in debug
  and release on both hosts. All 48 executions matched independently
  specified output. The two destructor traces were `132321` and `121`.
  The generic union covered both a pair of boxes and an empty alternative.
  All debug allocation reports showed zero live bytes. Linux AddressSanitizer
  also passed the container and string fixtures in both modes.
- The [seeded tests](../../tests/selfhost_diff_test.go) compare output,
  exit status and trap information on arithmetic, bounds and loop programs.
  Seeds 161 through 208 covered 96 generated programs at two optimization
  levels, for 192 native comparisons per host on Linux and macOS. The
  last 16 seeds ran after the fixes to owner copying. Seeds 209 through
  240 added another 128 comparisons per host after capability lowering.
  Seeds 241 through 272 added 128 per host after C interop and stack settings.
  Seeds 273 through 304 added another 128 per host for the hosted driver.
  Seeds 305 through 336 added 128 per host after structured output.
  Seeds 337 through 368 covered 192 comparisons per host, including
  64 loop runs. Each loop program checks eight independently computed
  decimal prefixes across nested breaks, continues and early returns.
  Seeds 369 through 432 added 384 comparisons per host across the bounds
  analysis and budget changes. Seeds 433 through 528 added 768 comparisons
  per host across three revisions, including 192 helper-chain runs with independently computed
  results and an argument evaluation counter. Seeds 529 through 560
  added 320 comparisons per host, including 64 cursor runs with independently
  calculated forward and reverse sequences. Seeds 561 through 592 added
  320 comparisons per host after the callback changes. Seeds 593 through
  624 repeated those 320 comparisons per host after splitting type and
  ownership checking. Seeds 625 through 656 added 320 comparisons per host
  after the effects work. Seeds 657 through 688 added 320 comparisons
  per host during output lowering work. Seeds 689 through 720 added
  another 320 comparisons per host after the property runner changes.
  Seeds 721 through 752 added 320 per host for the packed storage and
  callback changes. Seeds 753 through 784 added another 320 per host
  after the suggested edits work. Seeds 785 through 816 added 320 per
  host after native formatting and edit application. Seeds 817 through
  848 added 320 per host after adding native development sessions.
  Seeds 849 through 880 added 320 per host after native test selection.
  Seeds 881 through 912 added 320 per host after native object reuse.
  Seeds 913 through 976 added 640 per host during work on link planning
  and diagnostic recovery. Seeds 977 through 1008 added another 320
  per host after the output field checks. The bounds solver changes ran
  seeds 625 through 656 again and added seeds 1009 through 1040, for
  640 comparisons per host.
- On both macOS arm64 and Linux x86-64, all three stages emitted identical
  LLVM on the same host. Stage 2 and stage 3 binaries matched on each
  host. The compiler ran 68 native tests with zero live allocations.
  Both hosts also passed [clean recovery](../../scripts/selfhost-recovery.sh)
  without Go sources or the build wrapper. After a failed update, the recovered compiler still
  built and ran the clock and filesystem example, the C round trip and
  all four tests in the stack project.
- In a scratch copy of the [property lab](../../examples/property_lab/),
  the Go interpreter and native driver both found the broken marker on
  trial 94 with seed 42 and 65 mutations. Both minimized it to `1,2,3,4`
  and the incorrect stack pop to `1,3,2`. On macOS arm64 and Linux x86-64
  each compiler replayed the other compiler's saved cases, then passed
  both repaired properties in release. The failing marker covered ten
  edges in the native Kern build and eight in the Go debug interpreter.
  In a later run the Kern interpreter matched native Kern in debug
  and release, with ten edges, five retained inputs and 65 mutations.
  The [integration tests](../../tests/selfhost_guided_test.go) compare
  both Kern engines on the marker, worker threads, split objects, typed
  and generator inputs, library exclusion and unmodified test output.
  They also check coverage after timeout, retry and capture, and verify
  selection after interleaving interpreted tests with a native run.
- The [package test](../../scripts/selfhost-package-test.sh) ran on Apple
  Silicon and Linux x86-64. On each host an unpacked kit built the same
  executable and a byte-identical archive in a different directory with
  a different umask. A changed seed never ran. A broken source update
  left the working compiler and the previous archive intact. These checks
  used the same toolchain on each host throughout. In each unpacked kit,
  two simultaneous captures of the same input produced a single file.
  After the assertion was fixed, the runner passed the saved case and
  all three generated trials.
- [Path trimming](../../tests/selfhost_driver_test.go) produced identical
  release LLVM from projects at different absolute paths. A sibling with a
  shared name prefix kept its absolute path. A trap reported the relative
  file and exact byte span. An absolute path in a string literal and an
  absolute compiler diagnostic both stayed intact.
  On Linux, AddressSanitizer also passed the self-emission and native tests
  in both prelude modes. The stack test project passed under AddressSanitizer
  in both modes. Separate release runs covered kawk, klisp, gate and five
  C fixtures. All 22 process, worker and map fixtures in the
  additional sanitizer run produced their expected output with zero live bytes.
  Go race tests passed for the checker, resolver, lowerer, IR and optimizer.

Four packed-owner programs and a callback returning two addresses passed
at both optimization levels on both hosts. Linux AddressSanitizer confirmed
their expected output and zero live bytes in both modes. The [IR suite](../../tests/selfhost_ir_test.go)
also checks the alignment of the generated loads and stores directly. A packed box
pointer uses byte alignment while the separately allocated 32-bit atomic
keeps four-byte alignment.

Kern has no literal for creating a pair of slices. The callback test first
compares a trapping provider against the interpreter. It then replaces only
that provider's LLVM body with a split into one byte and three bytes.
Both compiled consumers ran at both optimization levels on each host.
The output `3AACDA` checks the second length, the write through the second
slice and the contents of the first slice returned by a forwarding function.

Seven additional callback programs passed on each host with both compilers
in debug and release. They read and wrote fields through a returned borrow,
sliced a returned slice, forwarded nested calls, indexed returned bytes,
shared one capture between two closures and used a capture after the call.

The four diagnostic differences from the callback work now have
[regression cases](../../tests/selfhost_types_test.go). Each compiler
reports the same code and byte range. The generic cases are also in
[resolve_test.go](../../compiler/resolve/resolve_test.go).

| Input | First diagnostic | Follow-up |
| --- | --- | --- |
| `now := time.now_ns` after importing `std/time` | `NAME_UNRESOLVED` | The prelude call `now_ns()` and the declared function `time.nanos` resolve. |
| `interface Reader { func run(view self) needs { unknown } }` | `TYPE_MISMATCH` | An ordinary function with the same requirement gets `NAME_UNRESOLVED`. |
| `renamed_impl_param_type_confusion` | `TYPE_MISMATCH` | Correcting the caller reveals `OWN_PARTIAL_MOVE`. A `Copy` bound makes the projection legal. |
| `permuted_impl_params_type_safety` | `TYPE_MISMATCH` | The same sequence holds when the implementation renames and swaps two parameters. |

The fixed point shows the compiler can rebuild one substantial program
consistently. The independent output and diagnostic checks are what caught
mistakes that survived a successful rebuild.

After tightening external test discovery and the runtime symbol checks,
we reran the affected suites on both hosts. We also compared the LLVM
before and after these changes for all 182 runtime fixtures. We repeated
the comparison when adding per-test process isolation. All 364 modules
per host matched byte for byte across debug and release in both checks.

## Nested sequence traversal

An editor test put a loop inside another loop over the same array.
The native checker
reported a conflict. The Go checker accepted it, but the Go lowerer
requested exclusive access to the mutable array even though both loops
copied their elements. IR validation then rejected the second access.

Both checkers now allow the implicit read-only traversal of the same
local or field path. An [ordinary read, direct write or edit through
either loop binding](../../tests/selfhost_nested_loops_test.go) still
conflicts. The Go lowerer and native ownership report use the element
binding to decide whether the loop needs an edit. The IR validator is
unchanged.

The [runtime regression](../../tests/run/for_nested_sequence.kern)
computes 36 for the full product sum and 11 for the pairs with `i < j`
on a sequence view. Both hosts produced those values. On Linux x86-64
the array, sequence and cursor regressions also passed AddressSanitizer
in debug and release.

## Native rename

The [rename tests](../../tests/selfhost_lsp_rename_test.go) use live
protocol frames and compare each edit with the original UTF-16 span.
Two proposals still type-check but change which declaration a use
refers to. One redirects a renamed reference to an inner local. The
other captures a previously unrelated reference to a global. Both must
fail with a request error and no edits.

The workspace test opens an importer, changes a second call without
saving and asks for edits in a shared library, two applications and a
manifest entry with no `main`. Renaming the exported function to a
private name works in the library alone. With the workspace open, a
caller would lose the function, so the entire request fails. Another
test supplies 201 candidate programs and checks the warning and the
boundary between the last included path and the first excluded one.
Discovery skips programs that cannot load. Renaming across those
programs, across multiple roots or beyond the first 200 candidates
requires a separate check.

To reproduce the protocol tests after rebuilding, run
`KERN_FRONT="$PWD/dist/bootstrap/kern-self" go test -count=1 ./tests -run '^TestSelfhostLSPRename'`.
They also run against the Go server with `KERN_FRONT="$PWD/dist/bootstrap/kern0"`.

A separate check opened the compiler itself (174 files) and requested
two renames of `show_help`, first to `display_command_help` and then
to `h`, restoring the original buffer between trials. Each proposal
covered the declaration and all three calls. Applying the edits in
memory produced clean diagnostics on macOS arm64 and Linux x86-64.
Both debug servers reported zero live allocations at shutdown.

## Native completion

The [protocol test](../../tests/selfhost_lsp_completion_test.go) checks
lexical scope, exported names, constrained methods, prefix filtering
and multiple unfinished selectors after multibyte text. A separate
stress run changed a field name on every edit and alternated between
a complete selector and a trailing dot. On each host, 250 edits per
position encoding (UTF-8 and UTF-16) produced 1,000 correct replies
and zero live allocations at shutdown.

The import regression changes an exported field on disk without touching
the open buffer, breaks the import, then repairs it. It also changes the
receiver at the same cursor offset and verifies definition lookup after
restoring the original call.

Run `python3 bench/dev/selfhost_lsp.py --completion --rounds 7` with
`--compiler PATH` for each release-mode binary on the same checkout.
The benchmark opens the compiler itself (174 files), requests members
at the dot in `args.len()`, filters by `le`, deletes `len()` and restores
the call. Both edits include publishing diagnostics. Each cell is a
median round trip in milliseconds with other tests running.

| Host | Edit to `args.` at `fe37041` | Same edit with body selection | Repeat on valid text | Prefix | Restore call |
| --- | ---: | ---: | ---: | ---: | ---: |
| macOS arm64 | 223.64 | 32.68 | 4.47 | 4.15 | 9.95 |
| Linux x86-64 | 202.53 | 26.02 | 1.28 | 1.28 | 3.44 |

Only the first two columns compare builds. These measurements cover a
warm editor session. The first valid lookup still builds a complete
navigation index. Unfinished selectors reuse unchanged syntax, resolve
current names and check the enclosing function against fresh signatures.
The server discards the partial analysis after answering.

## Native ownership hover and signature help

The [editor checks](../../tests/selfhost_lsp_nav_test.go) ask for two
different declarations named `v`, then return to the first. Changing a move
into a read after the declaration must replace its consume event with a
drop. An unrelated name error must suppress ownership information while
keeping the local's type. The [signature tests](../../tests/selfhost_lsp_signature_test.go)
exercise an unfinished nested call, a concrete generic receiver, an
explicit type argument and a subsequent edit at the original cursor.
A wrong argument count still fails checking.

The [hover benchmark](../../bench/dev/selfhost_lsp.py) opened the same
167-file compiler with the previous release-mode build from `bb53636`
and the new one. It alternated between `args` and `n` in the entry file.
The table gives median round-trip milliseconds over seven rounds with
other tests running. The first query includes resolution and lowering
and is a separate single observation.

| Host | First query, new | Repeated `args`, previous | Repeated `args`, new | Alternate `n`, new |
| --- | ---: | ---: | ---: | ---: |
| macOS arm64 | 443.68 | 386.74 | 5.03 | 4.68 |
| Linux x86-64 | 312.73 | 257.40 | 1.10 | 1.08 |

The speedup applies to an unchanged program. The server revalidates the
source graph before reusing the file's ownership rows. To reproduce,
run `python3 bench/dev/selfhost_lsp.py --hover --rounds 7` once per build
using `--compiler PATH` with the same checkout.

On both hosts, the new compiler passed 94 internal tests in debug and
release, compiled all 181 single-file runtime fixtures, and matched the
interpreter in 640 generated comparisons across both optimization modes
(seeds 689–720 and 1041–1072). AddressSanitizer on the condition-variable
handoff and ThreadSanitizer on the message-passing test produced the
expected output with zero live allocations at exit. The relocated native
kits reproduced their archives and recovered from failed updates. These
checks cover the hosted development compiler. The [release workflow](../releasing.md)
still builds the Go driver.

## Rebuilding the native compiler with cached objects

At the first native object-cache milestone, each trial ran
`kern-self build --opt=LEVEL --cache=DIR -o OUTPUT selfhost/main.kern`
twice with the same output and a fresh private directory per pair. Each
cell gives the median wall time in milliseconds, followed by the three
observations in run order. These measure an empty application cache and
an unchanged repeat. The file system and system toolchain were warm.

| Host | Mode | Empty cache (ms) | Repeat (ms) |
| --- | --- | ---: | ---: |
| Linux x86-64 | Debug | 1,935 (1993, 1932, 1935) | 407 (407, 407, 407) |
| Linux x86-64 | Release | 9,447 (9436, 9449, 9447) | 888 (885, 889, 888) |
| macOS arm64 | Debug | 1,794 (1656, 2128, 1794) | 796 (3474, 796, 693) |
| macOS arm64 | Release | 9,049 (26817, 9049, 7994) | 917 (3810, 917, 843) |

The Mac was a shared development machine. Its first repeated debug build
took longer than the empty-cache build. Treat these as local observations.
After each timed build the resulting compiler emitted trimmed release LLVM
for its own source. All 24 outputs matched the whole-program reference.

### Reusing the C runtime

The [runtime cache regression](../../tests/selfhost_cache_test.go) changes
an included header, adds a header tested by `__has_include` and checks
the executable's output. One edit lands after preprocessing. Returning
to that earlier input must restore the earlier behavior without compiling
it again. Changing the C test runner recompiles just that object. The test
also covers a truncated object, test hooks, a failed preprocessor probe,
and a failed LLVM job while a worker prepares the runtime.

For this milestone, both hosts repeated the 76 compiler tests with empty
and warm caches in debug and release. Every run produced 77 zero-balance
allocation reports. Four compiler processes built the sum example against
one empty cache, then repeated with the same cache. On each host the eight
executables printed `sum = 50`. Two entries remained, one for LLVM and
one for the runtime. We also rebuilt the compiler itself twice at each
level. Each cache held eight LLVM objects and one runtime object.
All eight compilers emitted the same trimmed release LLVM as the
whole-program build.

The following measurements isolate runtime reuse on that **small example**.
Each timed command was `kern-self build --cache=DIR --opt=LEVEL -o OUT examples/selfhost_ir/main.kern`.
LLVM objects were warm in both configurations. One configuration set
`KERN_NO_RUNTIME_CACHE=1`. The other set it to an empty string. After warming up
each configuration once, we alternated the order of five measured pairs.
Each cell shows the median wall time in milliseconds followed by the
individual runs. We ran and checked each executable outside the timer.

| Host | Mode | Recompile C (ms) | Reuse C (ms) |
| --- | --- | ---: | ---: |
| Linux x86-64 | Debug | 91 (100, 91, 92, 90, 91) | 41 (42, 40, 41, 41, 42) |
| Linux x86-64 | Release | 544 (544, 541, 543, 544, 544) | 41 (43, 41, 42, 40, 41) |
| macOS arm64 | Debug | 204 (209, 204, 204, 212, 202) | 172 (174, 170, 172, 169, 172) |
| macOS arm64 | Release | 425 (426, 423, 424, 426, 425) | 172 (170, 172, 171, 172, 173) |

## Reproducing the nested copy bug

The small [container regression](../../tests/run/containers.kern) checks
that an edit to a copy leaves the original vector unchanged. The
[LLVM test](../../compiler/backend/llvm/emit_test.go) checks the retain
call separately. A larger run combined both cases. On each iteration
the copy should contribute 11 + 2 + 7 + 9 to the sum. The original
values must still be 3, 5 and 7 after all copies have been destroyed.

<details>
<summary>Mixed ownership test program</summary>

```kern
module main
struct Batch[T] { id: u64; xs: Vec[T]; box: Box[T]; token: Shared[T] }
struct Envelope[T] { batch: Batch[T] }
func create() -> Envelope[u64] {
    xs := Vec[u64].new()
    xs.push(3u64)
    return Envelope[u64] { batch: Batch[u64] {
        id: 9u64, xs: xs, box: Box[u64].new(5u64), token: Shared[u64].new(7u64)
    } }
}
func main() {
    a := Box[Envelope[u64]].new(create())
    total := 0u64
    for i in 0u64..10000u64 {
        b := copy(a.get())
        with x := b.batch.xs.at(0usize) { x = 11u64 }
        with y := b.batch.box.at() { y = 2u64 }
        total = total + b.batch.xs.get(0usize) + b.batch.box.get() + b.batch.token.get() + b.batch.id
    }
    print_u64(total)
    println()
    print_u64(a.get().batch.xs.get(0usize))
    print_u64(a.get().batch.box.get())
    print_u64(a.get().batch.token.get())
    println()
}
```

</details>

Both compilers produced `290000` followed by `357` in debug and release
builds on macOS and Linux. On Linux, AddressSanitizer with allocation
reporting enabled counted 20,004 allocations, 128 peak live payload bytes
and zero live bytes at exit in all four builds. These measurements cover
the generated programs and exclude compiler memory usage.

## Reproduce

Run from the repository root with Go and Clang available.

```sh
scripts/bootstrap.sh
scripts/selfhost-rebuild.sh
scripts/selfhost-recovery.sh
scripts/selfhost-package-test.sh
export KERN_FRONT="$PWD/dist/bootstrap/kern-self"
go test -timeout 20m ./...
KERN_SANITIZE=1 go test -count=1 -timeout 15m ./tests -run '^Test(FixturesSanitized|SanitizerDetects)$'
scripts/selfhost-coverage.sh
go test -count=1 ./tests -run '^TestSelfhostProperties$'
KERN_DIFF_SEED=689 KERN_DIFF_PROGRAMS=32 go test -count=1 ./tests -run '^TestSelfhostDifferential$'
```

To instrument the generated code and hosted runtime, use a Clang installation
with the matching sanitizer runtimes. These examples exercise a condition
variable and a release/acquire handoff.

```sh
scripts/selfhost-build.sh -o dist/bootstrap/queue --release --sanitize=address tests/concurrency/condvar_handoff.kern
KERN_ALLOC_REPORT=1 dist/bootstrap/queue
scripts/selfhost-build.sh -o dist/bootstrap/message --release --sanitize=thread tests/concurrency/litmus/message_passing.kern
KERN_ALLOC_REPORT=1 dist/bootstrap/message
```

The [bootstrap plan](../../selfhost/PLAN.md#verification) describes the
seed boundary, stage comparisons and the distinction between compiling
LLVM and running the resulting programs.
