# Cost gate: what a hot function can reach, recorded and compared in CI

**Version:** 0.3 (2026-11-29; 0.1 the same day; 0.2 when the plan was
written: R5's `related` holds the new entries of the diagnostic's own
file; 0.3 when phase 3 was implemented: §3's example writes a root's
`counts` on one line, as its text has always said). **Scope:** a reach analysis over the
lowered module (`compiler/analysis`), one machine-API query
(`show-reach`), one command (`kern gate`) with a baseline file
(`kern.gate.json`), the diagnostic registry (`compiler/diag/codes.go`,
the generated `spec/rules.md`, `spec/rules.lock`), the language
specification (`specs/initial/AI_Native_Systems_Language_SPEC.md` §7 and
§16), a reference page (`docs/cost-gate.md`), an example
(`examples/gate`), and tests. **Language impact:** none; no source file
changes meaning and no syntax is added. **Wire impact:** schema version
0.6, which adds the `show-reach` command, its result and the request's
`roots`; requests at 0.2 to 0.5 are answered as today. Four new
diagnostic codes.
**Related:** `specs/declared-budgets/SPEC.md` (budgets, whose attribution
rule §2 and message form R4 this specification reuses, and whose
non-goal "transitive budgets" it answers in another way);
`specs/effect-trap-kinds/SPEC.md` and spec §16 (`show-effects`, the
labels); `docs/ownership.md` Rule 6.4 (the unsafe operations) and Rule
7.2 (foreign calls); `docs/reports/agent-four-arms.md`.

**Status.** Implemented on 2026-11-29, phases 1 to 6 of `PLAN.md`;
`docs/reports/cost-gate.md` is the report.

**Review status.** speccritic (openai gpt-6.1-sol, with
`specs/declared-budgets/SPEC.md` as context), seven rounds, ending
VALID_WITH_GAPS with no critical finding. Critical findings resolved on
the way: R7 promised unchanged counts for any change outside the reach,
which §2.4's shared locations contradict, so R7 now states what a
root's counts depend on and tests changes that alter none of it; a
failed baseline write had no response (R8); R4's equality lacked the
class's filter; moving code into a helper can merge places, so §0 no
longer says a rewrite "changes nothing"; and a call through a function
value inside a library function left a root `proven`, so such a call is
now an `indirect_calls` entry at the user-level call (§2.4). The last round's
one warning (the order of several regressions) is folded in. Kept as
written: the preflight warnings that read R1 to R11 and "can" as
undefined acronyms and non-binding language.

**Glossary.** R1 to R11: the requirements of §4. Show module: the IR
module `Build(files, opt)` returns for the command's optimization level,
the one the show queries report on. Plain module: the same program
lowered for `--opt=debug`, in which no function is inlined or removed.
User function: a function of a module whose source is the program's own
(`ir.Func.Library` is false), with a body. Library function: a function
of the standard library with a body. Imported foreign function: an
`extern "C"` declaration with no body. Root: a user function declaration
named to the gate. Reach, member, extent, class, entry: §2. Baseline:
the file of §3. Label: one of spec §16's `proven`, `runtime-checked`,
`assumed-unsafe`, `estimated`, `unknown`. Abbreviations: IR,
intermediate representation; CI, continuous integration; CLI, the `kern`
command line; FFI, the foreign function interface (Rule 7.2).

## 0. Goals

A project names the functions whose cost it cares about. `kern gate`
records, for each, how many allocation sites, runtime bounds checks and
copies the code it can reach contains, and how many places in that code
the compiler cannot see into. The record is a file committed with the
source. In CI the same command compares the program with the record and
fails when any of those numbers has grown, naming the new places.

Two properties are the point:

1. **Transitive.** The numbers cover everything the root can reach, so
   work moved into a helper, a closure or a destructor is still counted.
   (They count places in the source, so they are not the same under
   every rewrite: two places merged into one helper are one place.)
2. **An unknown is never a pass.** Work moved behind an `unsafe`
   operation, a foreign call or a call through a function value does not
   make a number fall without making another rise. A root whose reach
   holds such a place says so in its label.

Neither holds today (§1).

## 0.1 Non-goals

- A change to budgets. `budget` blocks stay as they are: absolute,
  written in the source, counted over one declaration.
- Execution counts or time. The gate counts places in the source, not
  how often they run; a site inside a loop counts once (§7, question 2).
- Classes other than the six of §2.4: generation, disjointness and
  overflow checks, trap kinds, stack use, code size.
- Seeing into foreign code. What an imported foreign function does is
  outside the compiler; the gate counts the calls and labels the root.
- Auditing the standard library. Its `unsafe` internals are trusted, as
  the show queries trust them (`docs/unsafe-audit.md`), and produce no
  entries of their own.
- Language server support, and a fix for a regression.
- A step in `.github/workflows/ci.yml`. The repository gates its own
  example through `go test` (R10); a workflow step is the owner's call
  (§7, question 5).

## 1. Background

Measured on 2026-11-29 with the compiler at 8926aca, on a program whose
`main` calls three functions that do the same work three ways:

```kern
func sum_checked(xs: view[]u64, idx: view[]usize) -> u64 { ... s + xs[idx[i]] ... }
func grow(v: edit[Vec[u64]], x: u64) { v.push(x) }
func hot_checked(xs: view[]u64, idx: view[]usize, v: edit[Vec[u64]]) -> u64 {
    grow(v, 1u64)
    return sum_checked(xs, idx)
}

func sum_raw(p: RawPtr[u64], idx: RawPtr[usize], n: usize) -> u64 {
    ... unsafe { ... s + ptr_load(ptr_offset(p, isize(k))) ... }
}
func grab(n: usize) -> RawPtr[u8] { unsafe { return malloc(n) } }   // extern "C" func malloc
func hot_raw(p: RawPtr[u64], idx: RawPtr[usize], n: usize) -> u64 {
    q := grab(64usize)
    return sum_raw(p, idx, n)
}

func apply(f: closure(u64) -> u64, x: u64) -> u64 { return f(x) }
func hot_indirect(x: u64) -> u64 { k := 3u64; return apply(|y| y + k, x) }
```

| | `hot_checked` | `hot_raw` | `hot_indirect` |
|---|---|---|---|
| runtime bounds checks in what it calls (`show-bounds-checks`) | 1 (`xs[idx[i]]`) | 0 | 0 |
| allocation sites in what it calls (`show-allocations`) | 1 (`v.push(x)`) | 0 | 0 |
| `budget { bounds_checks 0; allocations 0 }` on it, `check` at debug and release | passes | passes | passes |
| `show-effects` at debug: `allocates`, label | true, `proven` | true, `assumed-unsafe` | true, `unknown` |
| `show-effects` at release | not listed | not listed | not listed |

So:

- A budget counts the entries of its own declaration
  (`specs/declared-budgets` §0.1), and `hot_checked` passes a budget of
  zero while its two callees hold a check and an allocation.
- A load through a raw pointer has no bounds-check entry, and a foreign
  `malloc` is no allocation site. Rewriting `hot_checked` as `hot_raw`
  takes both counts to zero.
- `show-effects` has the right labels, but one flag a function, with no
  location, and at release a function inlined into all its callers is
  not in the result at all (`markInlined`, `compiler/opt/inline.go`), so
  nothing can be asked about it there by name.

## 2. Definitions

### 2.1 Roots

A root is named as `show-effects` names the function at `--opt=debug`,
without a specialization suffix: `p.hot_checked` for a function of
module `p`, `Acc.add` for a method, and `p.pick` for every instantiation
of a generic `pick` (`p.pick[T=u64]`, `p.pick[T=u8]`) together.

A name is a valid root when exactly one function declaration of the
program's own source has it, the declaration has a body, it is not in a
test file (`*_test.kern`), and it is live. A function is **live** when
it is `main`, an exported `extern "C"` function, or a member of the
reach (§2.2) of one of those. (The release pipeline removes a function
nothing references, so a root that is not live would have no code and
every count 0.)

### 2.2 Reach

The reach of a root is computed on the plain module, whatever level the
counts are taken at. It is the least set of functions of the plain
module that contains

(a) every function lowered from the root's declaration (each
    instantiation of a generic);

and, for each member M that has a body,

(b) the callee of each statically resolved call in M;
(c) the destructor of each named type a `Drop` in M destroys;
(d) each function whose value an instruction of M creates (a reference
    to a named function, or a closure expression);
(e) for each call in M through a function value: every function with a
    body whose value some instruction of the plain module creates, in
    any function, with the same parameter conventions, parameter types
    and result types as the called value.

An intrinsic or an imported foreign function can be a member and has no
body, so nothing follows from it. Library functions are members like any
other and are traversed.

Rule (e) makes a call through a function value reach every function the
program itself could have put in that value. A value the program did not
create (one an `unsafe` operation made from memory the program did not
write) is outside it. That is why every call through a function value in
the reach, in the program's source or inside a library function it
calls, is an `indirect_calls` entry (§2.4) and makes the root's label
`unknown` (§2.5): rule (e) is the best count the compiler has, not a
proof.

### 2.3 Extents

The extent of a member that is a user function is a span of source: for
a closure, the span of its closure expression; for any other, the span
of its declaration, from the first byte of `func` to the closing `}` of
its body (`specs/declared-budgets` §2). Library functions, intrinsics
and imported foreign functions have no extent.

A location **belongs to the reach** when its file is an extent's file
and its span's start lies within that extent. The **function** of such a
location is the name (§2.1 form) of the declaration whose span contains
it; a location inside a closure has the function of the declaration the
closure is written in.

### 2.4 Classes and entries

An entry is a class and a location that belongs to the reach. A root's
entries are, per class:

| class | entries | label |
|---|---|---|
| `allocations` | the entries of `show-allocations` on the show module | the query's (`proven` or `unknown`) |
| `bounds_checks` | the entries of `show-bounds-checks` on the show module with `kind` `bounds` and `label` `runtime-checked` | `runtime-checked` |
| `copies` | the entries of `show-copies` on the show module | `proven` |
| `unsafe_ops` | each use, in the program's source, of an unsafe operation of Rule 6.4 other than a foreign call: the operations for which the checker reports `UNSAFE_OP_OUTSIDE_UNSAFE` when they stand outside `unsafe` | `assumed-unsafe` |
| `foreign_calls` | each call, in the program's source, of an imported foreign function, and each statically resolved call there of a library function whose `show-effects` label on the plain module is `assumed-unsafe` | `assumed-unsafe` |
| `indirect_calls` | each call, in the program's source, through a function value, and each statically resolved call there of a library function whose `show-effects` label on the plain module is `unknown` (it calls through a function value itself, or something it calls does) | `unknown` |

each restricted to locations that belong to the reach. The location of
an entry of the last three classes is the span of the whole call
expression, from the first byte of the callee to the closing
parenthesis, and for an unsafe operation that is not a call (a field of
a packed struct) the span the checker gives `UNSAFE_OP_OUTSIDE_UNSAFE`
for it. An operation
inside another's arguments is an entry of its own with its own span:
`ptr_load(ptr_offset(p, 1isize))` is two.

The first three classes depend on the optimization level, the last
three do not. One
location may be an entry of two classes (`SystemAllocator.alloc` in user
code is an allocation site and an unsafe operation). Within a class a
location is an entry once, however many instantiations or inlined copies
hold it. A location that is a runtime bounds check in the query counts
even when the occurrence that is not proven lies outside the reach
(§7, question 3).

A root's **count** for a class is the number of its entries of that
class. The classes are always listed in the order of the table.

### 2.5 The root's label

A root's label is `unknown` when it has an `indirect_calls` entry;
otherwise `assumed-unsafe` when it has an `unsafe_ops` or
`foreign_calls` entry; otherwise `proven`. `proven` means: no member of
the reach calls through a function value or into foreign code, no user
function of it uses an unsafe operation, and so the six counts cover
every place of those classes in code the root can reach, given the
standard library's audit. The other two mean the counts are a
lower bound, and the entries of the last three classes are where the
compiler stops seeing.

## 3. The baseline file

`kern.gate.json`, UTF-8, one JSON object:

```json
{
  "gate_version": 1,
  "opt": "release",
  "roots": [
    {
      "name": "p.hot_checked",
      "label": "proven",
      "counts": {"allocations": 1, "bounds_checks": 1, "copies": 0, "unsafe_ops": 0, "foreign_calls": 0, "indirect_calls": 0},
      "entries": [
        {"class": "allocations", "function": "p.grow", "text": "v.push(x)"},
        {"class": "bounds_checks", "function": "p.sum_checked", "text": "xs[idx[i]]"}
      ]
    }
  ]
}
```

- `opt` is the level the counts were taken at, `debug` or `release`.
- `roots` is sorted by `name`, with no name twice.
- `entries` holds every entry of the root, sorted by class (table
  order), then `function`, then `text`, both by byte value. `text` is
  the source text of the entry's span cut as `specs/declared-budgets` R4
  cuts it (runs of whitespace to one space, 40 code points, then `...`).
  An entry carries no offset, so that an edit elsewhere in a file does
  not change the baseline. Two entries may be equal.
- `label` and `counts` are derived from `entries` (§2.4, §2.5) and are
  written for the reader. A file in which they disagree with `entries`
  is invalid.

The file records no target and no compiler version: one baseline serves
every system the project builds on (R10 checks that it can).

The command writes the file with two-space indentation, keys in the
order shown, `counts` on one line, one entry a line and a final newline,
so that writing an unchanged baseline changes no byte.

## 4. Requirements

**R1. `show-reach`.** A machine-API command. Its request carries
`"roots": [string]` (at least one); on the command line each root is a
`--root=NAME` flag, and `--opt` selects the level as for the other show
queries. Result:

```
{"roots": [{"name": string, "label": label,
            "functions": [string],
            "counts": {"allocations": int, "bounds_checks": int, "copies": int,
                       "unsafe_ops": int, "foreign_calls": int, "indirect_calls": int},
            "entries": [{"class": string, "loc": loc, "function": string,
                         "text": string, "label": label}]}]}
```

`roots` is in request order. `functions` is the names (§2.1 form) of the
declarations that hold an extent of the reach, sorted, each once.
`entries` is sorted by class (table order), then file, then span start,
then span end. An entry's `text` is the source text of its span cut by
§3's rule, the same string a baseline holds for it, and that string is
what R5 pairs on. The command evaluates no budget. Its errors come in three stages, and a
later stage is reported only when the earlier ones found nothing: a
request with no `roots`, or with an empty list, is
`API_MALFORMED_REQUEST`; then the program's resolution and checking
errors, as the other show queries report them; then the invalid roots
(R2), all of them together.

**R2. Root errors.** A root name that is not valid (§2.1) is one
`GATE_ROOT_INVALID` error per name, with `file` the first request file,
an empty span, and a message that names the root and says which
condition fails, the first of these that does: no function has the
name; it is a function of the standard library; more than one
declaration has the name; the declaration has no body; it is in a test
file; it is not live. With any such error the command
reports no result.

**R3. Reach.** The reach is exactly §2.2's. In particular, and tested
(R11): a helper called only through another helper is a member; a
generic helper is a member through each instantiation the reach calls;
a closure written in a root is a member; a closure written in a function
outside the reach and called through a function value in the reach is a
member, and the rest of the function it is written in is not; a
destructor of a type the root drops is a member; a function passed by
name to a library function is a member; a function the root does not
reach is not.

**R4. Agreement with the show queries.** For every root and each of
`allocations`, `bounds_checks` and `copies`, the root's entries are
exactly those entries of the corresponding show query, run with the same
files, `--opt` and target, that §2.4's table selects for the class (for
`bounds_checks`: `kind` `bounds` and `label` `runtime-checked`; for the
other two: every entry) and whose location belongs to the reach (§2.3).
A test enforces the equality for every program of R11 at both levels.

**R5. `kern gate`: comparing.** `kern gate [--baseline=PATH] [--human]
[files]` reads the baseline (by default `kern.gate.json` in the project
root, the directory of `kern.mod`; with no manifest and no `--baseline`
the command is refused with `CLI_INVALID_FLAGS` and exit code 2, with
`--update` too), evaluates each root of the file at the file's `opt`, and
compares. For each root and class whose count is above the baseline's
it reports one `GATE_REGRESSION` error, the errors in the baseline's
root order and, for one root, in the classes' table order:

- `file`, `span`: the first new entry's location;
- `related`: every other new entry of that root and class that is in
  the first one's file, since a related location names no file (spec
  §16); those in other files are in the message only (label `new
  allocation site`, `new runtime-checked bounds check`, `new copy`,
  `new unsafe operation`, `new foreign call`, `new call through a
  function value`);
- `message`: the root, the class, the two counts and the new entries,
  each as `function line:column` with its text, at most 10 followed by
  `and N more`, then, when the root's label is not `proven` and the
  baseline's was, one sentence saying the root's counts are no longer
  complete. Example: ``root `p.hot` has 1 foreign call, baseline 0:
  p.grab 31:38 `malloc(n)`; its counts were proven and are now
  assumed-unsafe``;
- `fix`: null.

The **new entries** of a root and class are found by pairing: the
current entries are taken in the order of R1, and each is paired with
one baseline entry of the same class, `function` and `text` that no
earlier entry was paired with, when there is one (equal baseline entries
are interchangeable). The current entries left unpaired are the new
ones, in the order of R1. All of them are
listed, also when they are more than the count rose by (an entry that
moved to another function is unpaired, and so is the one added); when
the count rose there is at least one.

A count at or under the baseline's reports nothing. The exit code is 0
when no error is reported and 2 otherwise; the response is the machine
API's envelope with `result` `{"baseline": string, "opt": string,
"roots": [{"name", "label", "counts", "baseline_counts"}]}` on success
and null on failure; `--human` prints one line a diagnostic as
`check --human` does, and on success one line a root, in the baseline's
order, of the form ``root `p.hot_checked`: proven; allocations 1,
bounds_checks 1, copies 0, unsafe_ops 0, foreign_calls 0,
indirect_calls 0``, with the counts in decimal and nothing else.
`--opt` is refused with `CLI_INVALID_FLAGS` (the level is the file's).
`gate` evaluates no budget and loads no test file.

**R6. `kern gate`: other failures.** Each is an error, exit code 2:
- the program does not resolve or check: its diagnostics, and nothing
  about the baseline;
- the baseline cannot be read: `API_FILE_NOT_FOUND`. This error and the
  two `GATE_BASELINE_` errors have `file` the baseline's path as the
  command resolved it and the empty span at offset 0, whether or not
  the file exists;
- the baseline is not the JSON of §3: one `GATE_BASELINE_INVALID`
  naming one fault, the first kind in this list that the file has, and
  of that kind the first met when the objects are visited in the order
  they stand in the file, each before what it contains, and an object's
  required keys are looked for in §3's order: it is not one JSON object; an
  object holds a key twice; a key is missing; a key is not one of §3's;
  a value has the wrong JSON type;
  `gate_version` is not 1; `opt` is not `debug` or `release`; an entry's
  `class` is not one of the six; `roots` is out of order or holds a name
  twice; a root's `entries` are out of order; a root's `counts` or
  `label` disagree with its `entries`;
- a root of the baseline is not valid (renamed, removed, no longer
  live): `GATE_ROOT_INVALID` (R2). A root never passes by ceasing to
  exist.

**R7. An unknown is never a pass.** From a baseline taken on a program
P, `kern gate` fails on each of the following changes to P, at debug and
at release, with a `GATE_REGRESSION` of the class named:

| change | class |
|---|---|
| a `Vec.push` added to the root | `allocations` |
| the same added to a helper the root calls, and to a helper of that helper | `allocations` |
| the same added to a closure the root passes to a user function, and to one it passes to a library function | `allocations` |
| a call of a library function that calls a closure, where the root made no call through a function value before | `indirect_calls` |
| the same added to the destructor of a type the root drops | `allocations` |
| the same added to a function the root reaches only through a call through a function value that was already there, the value being created outside the reach | `allocations` |
| an index whose check is not proven added to a helper | `bounds_checks` |
| an indexed read rewritten as `ptr_load(ptr_offset(...))` | `unsafe_ops` (while `bounds_checks` falls) |
| a `Vec` replaced by memory from a foreign `malloc` | `foreign_calls` (while `allocations` falls) |
| a helper's body moved behind a new call through a function value | `indirect_calls` |
| any of the above with the helper inlined into the root at release, and with the root inlined into its only caller | as above |

A root's counts depend on three things only: which functions are
members of its reach; which entries the three show queries report at
locations that belong to the reach; and which unsafe operations, foreign
calls and calls through a function value the source holds at such
locations. A change that alters none of the three must leave every
count as it was, and the gate must pass. Tested, each with every count
unchanged: moving statements of the root, as they are, into a new
helper that the root calls once in their place (no entry is duplicated
or merged); renaming a helper; reformatting and comments; and adding a
`Vec.push`, an unproven index, a raw load or a foreign call to a
function outside the reach, in a program where that function calls no
member of the reach, passes no argument to one and creates no function
value. (A caller of a member can make a check in that member unproven,
§2.4, and a new function value can join the reach by rule (e): such a
change alters one of the three, and its effect on the counts is the
definitions', not a fault of the gate.) The gate also passes when an
entry is removed: with that count lower and no other changed for an
entry of one class (a `Vec.push`), and with both lower for a location
of two (`SystemAllocator.alloc` in user code, §2.4).

What the gate cannot see is stated in the reference page (R9) in these
words or their equal: the body of a foreign function; what an `unsafe`
operation already counted goes on to do; a function value that did not
come from the program; how often a place runs.

**R8. `kern gate --update`.** `kern gate --update [--baseline=PATH]
[--opt=LEVEL] [--root=NAME]... [files]` writes the baseline for the
current program. The roots are the `--root` flags when any is given (a
name given twice is taken once), else the existing file's; the level is
`--opt` when given, else the existing file's, else `debug`. With no
existing file and no `--root` it is `CLI_INVALID_FLAGS`. An existing
file is read only when the roots or the level come from it, and must
then be valid (R6's two baseline errors, and nothing written); with
`--root` and `--opt` both given it is not read, so an update can replace
a baseline that is damaged. It writes nothing, and exits 2, when the
program does not check or a root is not valid. Written bytes are §3's; an update
that changes nothing leaves the file byte-identical. The file is
replaced whole or not at all: when the baseline cannot be created or
written, an existing baseline keeps its bytes, no partial file is left
under its name, no other file the command made remains in its directory,
and the command reports one `GATE_BASELINE_UNWRITABLE` error naming the
path and the system's reason, exiting 2 with `result` null. On success
the exit code is 0 and `result` is R5's, with `baseline_counts` equal
to `counts`. `--root` without `--update` is `CLI_INVALID_FLAGS`.

**R9. Specification and reference.** Spec §16 gains the `show-reach`
row and is headed `schema_version` 0.6; a request at 0.2 to 0.5 for any
other command is answered at its version unchanged, and `show-reach` at
one of those versions is `API_UNKNOWN_COMMAND`. Spec §7 gains rule
**7.7 Cost gate** stating §2 to R8; `GATE_ROOT_INVALID` (category
`api`, a request fixture under `tests/api`), `GATE_REGRESSION`,
`GATE_BASELINE_INVALID` and `GATE_BASELINE_UNWRITABLE` (category `cli`,
contract tests in `cmd/kern`) carry rule 7.7, and `spec/rules.lock`
lists them. `docs/cost-gate.md`
describes the command, the file, the six classes, the labels and R7's
limits, and says how it differs from a budget; `README.md`'s command
table and `CHANGELOG.md` gain an entry.

**R10. The example.** `examples/gate` is a program of at most 200 lines
with a `kern.mod`, a committed `kern.gate.json` at release naming two
roots (one `proven`, one `assumed-unsafe` through a foreign call), and
a `README.md` that walks through R7's two rewrites (`ptr_load`, foreign
`malloc`) with the output `kern gate --human` gives for each. A Go test
runs `kern gate` on it and on every other directory under `examples/`
that holds a `kern.gate.json`, and fails when one fails; it runs on the
three systems of CI with the one committed file. The same test applies
the README's two rewrites to a temporary copy and requires the errors
the README shows.

**R11. Tests.** At least:
- R1: the result's order and shape, `--root` and the JSON request, the
  schema fixtures for 0.6, and a 0.5 request answered as before;
- R2 and R6: each kind of invalid root, each kind of invalid baseline;
- R3: each case it lists, as a fixture with its expected `functions`;
- R4: the equality, over R3's fixtures and R7's program, at both levels;
- R5: a regression in each class with its message, `related` and exit
  code; the 10-entry limit; the pairing rule on an entry that moved and
  one that was added; `--human`;
- R7: every row of both lists, at debug and at release;
- R8: creation, an update that changes nothing (bytes compared), an
  update that changes roots, each refusal, and a baseline in a directory
  that cannot be written, after which the existing file is unchanged and
  no temporary file remains;
- a determinism test: `show-reach` and `gate --update` twice give the
  same bytes.

## 5. Acceptance criteria

- R1 to R11 hold, with their tests passing under `go test ./...` and
  `go test -race ./compiler/... ./cmd/...`; `golangci-lint run ./...` is
  clean.
- `go test ./tests` passes, including the rules-lock, fixture registry
  and schema tests.
- `kern check`, `build`, `run`, `test` and the existing show queries
  give byte-identical output on every existing fixture (a request at
  schema version 0.5 or below; the CLI's own responses now say 0.6).
- R10's test passes on macOS and in the Linux container
  (`scripts/linux-check.sh`).

## 6. Evaluation

`docs/reports/cost-gate.md` states, measured: the counts and labels
`show-reach` gives for §1's three functions at both levels; R7's table
as run; the time `kern gate` takes on `examples/kawk` with `lang.run`
(or its nearest entry) as the root, against `kern check` on the same
program; and how many functions rule (e) of §2.2 adds to that root's
reach, as a measure of how coarse the rule is on a real program. No
model is called.

## 7. Open questions

1. **Exact mode.** The gate fails only on a rise. A count that fell
   leaves slack in the baseline until someone runs `--update`: a later
   change can use it. `--exact` (any difference fails, so every change
   of cost shows as a change to the committed file) would close that at
   the price of failing on improvements. Left out of 0.1.
2. **Loops.** A site counts once wherever it stands. "A new allocation
   inside a loop that had none" needs a notion of loop depth across
   calls, which this specification does not define.
3. **Occurrences.** A location counts as a runtime bounds check for a
   root when any occurrence in the program is unproven, as in
   `show-bounds-checks` and budgets. A caller outside the reach can
   therefore raise a root's count by passing a helper arguments the
   proof pass cannot bound. Counting only the occurrences inside the
   reach is more exact and loses R4's equality.
4. **Budgets over a reach.** A source form (`budget { reach
   allocations 0 }`) would state an absolute bound where this states a
   relative one. It is a language change and is not proposed here.
5. **The workflow.** Whether `.github/workflows/ci.yml` should run
   `kern gate` on the repository's examples as its own step, beyond
   R10's test.
