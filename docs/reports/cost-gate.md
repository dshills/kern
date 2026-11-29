# The cost gate (`kern gate`, `show-reach`)

**Date:** 2026-11-29. **Spec:** `specs/cost-gate/SPEC.md` v0.3.
**Plan:** `specs/cost-gate/PLAN.md`, phases 0 to 6. **Hosts:** macOS 27.2
on arm64, and Ubuntu 24.04 on arm64 in the `kern-linux-check` container.
**Reference:** `docs/cost-gate.md`.

A budget counts the places of one declaration, so a function passes
`budget { bounds_checks 0; allocations 0 }` while its callees hold a
check and an allocation, and a rewrite with raw pointers or a foreign
`malloc` takes the counts to zero. This work adds a count over everything
a function can reach, with the places the compiler cannot see into
counted too, and a command that compares it with a committed record.

## What was built

- **The reach of a root** (`compiler/analysis/reach.go`): on the program
  lowered at debug, statically resolved callees and release functions,
  the destructors of what is dropped (a value's own and those of what it
  holds inline), the functions whose value is created, and for a call
  through a function value every function the program creates a value of
  with that signature.
- **`show-reach`**, schema version 0.6: for each root the declarations in
  its reach, six counts, a label and the entries.
- **`kern gate`** and **`kern gate --update`**, with `kern.gate.json`.
- **`examples/gate`**, whose baseline the test suite checks on every
  system it runs on.

## The spec's own example (§1), as run

`cmd/kern/testdata/reach/hot.kern`, the same work three ways. `main`
calls all three, and at release all three are inlined into it, so no
other query can be asked about them by name.

| root | label | allocations | bounds checks | unsafe operations | foreign calls | calls through a function value |
|---|---|---|---|---|---|---|
| `p.hot_checked` | `proven` | 1 | 1 | 0 | 0 | 0 |
| `p.hot_raw` | `assumed-unsafe` | 0 | 0 | 4 | 1 | 0 |
| `p.hot_indirect` | `unknown` | 0 | 0 | 0 | 0 | 1 |

The numbers are the same at debug and at release. The three show queries
give `p.hot_raw` nothing at all, and a zero budget passes on each of the
three functions.

## R7 as run

`TestGateProperty` (`cmd/kern/gate_property_test.go`): 21 changes to one
program, on a variant whose roots the release build keeps and one whose
roots it inlines into `main`, at debug and at release: 84 subtests, all
passing, in about 4 s.

| change | reported |
|---|---|
| a `Vec.push` in the root, in a helper, in a helper's helper | `allocations` |
| the same in a closure passed to a user function, and to a library function | `allocations` |
| the same in the destructor of a type the root drops | `allocations` |
| the same in a function reached only through a function value made outside the reach | `allocations` |
| an unproven index in a helper | `bounds_checks` |
| an indexed read rewritten as `ptr_load(ptr_offset(...))` | `unsafe_ops` (two), with `bounds_checks` one lower |
| a `Vec` replaced by memory from a foreign `malloc` | `foreign_calls`, with `allocations` one lower |
| a call of a library function that calls a closure, in a root that had none | `indirect_calls`, and `allocations` |
| a helper's body behind a new call through a function value | `indirect_calls` |
| statements moved into a new helper; a helper renamed; comments and blank lines | nothing: every count as it was |
| a push, an unproven index, a raw load, a foreign call in a function outside the reach | nothing: every count as it was |
| an allocation removed; a `SystemAllocator.alloc` removed | nothing: the counts lower |

A guard on each release subtest reads `show-effects` on the changed
program and requires the inlining the row is about: the root absent on
the one variant, the root present and an edited helper absent on the
other. With the destructor rule switched off in the analysis, 16 subtests
fail; with the function-value rule switched off, 16.

The row for a library function that calls a closure reports two classes.
A call of such a function is a possible allocation as far as the
allocation query can tell (anything may happen behind a function value),
and so is the `Map.new()` the row adds.

## On real programs

`examples/kawk` (6,200 lines; `Interp.eval` and `Interp.exec` as roots,
which reach each other):

| | |
|---|---|
| declarations in the reach | 190 |
| label | `proven` |
| allocation sites, runtime bounds checks, copies at release | 178, 51, 124 |
| the same at debug | 178, 53, 109 |
| `kern check` | 0.03 s |
| `kern show-reach --opt=debug`, one root | 0.08 s |
| `kern show-reach --opt=release`, one root | 0.19 s |
| `kern gate`, two roots at release | 0.25 s |
| the baseline for the two roots | 65,771 bytes |

The times are the median of five runs each on a host that was doing
other work; they say the gate costs about a release build of the
analysis, not more. The baseline is large because it lists every entry
of both roots, and the two share all of them.

How coarse is the rule for calls through a function value? `kawk` has no
such call, so the rule adds nothing there. On two examples that have:

| root | declarations with the rule | without it | allocation sites with | without |
|---|---|---|---|---|
| `ksim.run` | 54 | 41 | 14 | 4 |
| `ksim.drain` | 5 | 3 | 2 | 0 |
| `httpd.serve` | 27 | 24 | 77 | 77 |

Without the rule, ten of `ksim.run`'s fourteen allocation sites would not
be counted: they are in functions it only reaches through a value.

## Decisions taken while building

- **Roots are found in the source, not in the lowered module**, so that a
  declaration nothing was lowered from is told from a name that does not
  exist (an imported foreign function has no body; a generic nothing
  instantiates is not live).
- **A runtime operation that is given a function value** (`ptr_init`'s
  initializer, a spawned function) reaches what that value may be, as a
  call in kern code does. `ptr_init` in user code also counts as a call
  through a function value, as `show-effects` treats it.
- **A release function** of an accessor is reached where the accessor is
  called: it runs when the access ends.
- **An imported foreign function taken as a value** is an unsafe
  operation since c947051, and is counted as one.
- **The property suite is in `cmd/kern`**, not in `tests/` as the plan
  wrote, because it drives the command in process.
- **The language specification's §16** was still headed schema version
  0.3 and lacked `trap_kinds`, `reason` and `hint`; it is brought up to
  0.6 with the new row.
- **§3's example** in the spec wrote a root's counts on two lines where
  its text says one; the example was corrected (spec 0.3).

## For the owner

- **A root that uses a callback is `unknown`**, whatever the callback
  is, as `show-effects` has it. The counts still include every function
  the program could have put in the value. A finer label (`estimated`)
  for a root whose every function value is created inside its reach
  would be a spec change.
- **A call of a library function that calls a closure is also an
  allocation site**, because the allocation query takes the callee's
  effect summary, and a call through a function value may do anything.
  `m.each(...)` in a hot function therefore counts in two classes.
- **The baseline lists every entry.** For `kawk`'s two roots that is 65
  KB. Counts alone would be a few lines and would lose the names of what
  is new in a message; a middle form (entries only for the roots asked)
  is possible.
- **The example's foreign call is to `getpid`**, on a path the
  demonstration does not take, since the interpreter traps on a foreign
  call.
- **CI.** The x86-64 Ubuntu jobs have failed since c947051 in "Install
  toolchain": the runner image named `ubuntu-latest` is now a release
  for which apt.llvm.org has no LLVM 20 repository. It is not a test
  failure and not caused by this work, and the workflow is unchanged
  here; pinning those jobs to `ubuntu-24.04`, as the arm64 job is, would
  be the smallest remedy.
- The spec's open questions stand: an exact mode, loop depth, counting
  only the occurrences of a check inside the reach, a budget over a
  reach, and a workflow step.

## Not done

No language change; no step in the CI workflow (the example is gated
through `go test`); no language-server support; classes other than the
six.
